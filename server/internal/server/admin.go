package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"firefly/internal/config"
	"firefly/internal/webui"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wrote {
		r.status = code
		r.wrote = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.wrote {
		r.status = 200
		r.wrote = true
	}
	return r.ResponseWriter.Write(p)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Printf("panic serving %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				// Headers may already be written; try to emit JSON only if nothing went out.
				func() {
					defer func() { _ = recover() }()
					writeErr(w, 500, "internal_error", "服务器内部错误")
				}()
			}
		}()
		p := r.URL.Path
		dynamic := strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/s/")
		trackMetrics := dynamic && !strings.HasPrefix(p, "/api/admin/") && p != "/healthz"
		quiet := !dynamic || p == "/api/admin/metrics" || p == "/api/admin/status" || p == "/api/vault/status"

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		if p == "/sw.js" {
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Header().Set("Service-Worker-Allowed", "/")
		}
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		if trackMetrics {
			s.m.InFlight(1)
		}
		defer func() {
			if trackMetrics {
				s.m.InFlight(-1)
				s.m.ObserveRequest(time.Since(start), rec.status)
			}
			if dynamic && !quiet {
				logIt := rec.status >= 400 || (r.Method != http.MethodGet && r.Method != http.MethodHead)
				if logIt {
					logPath := p
					if strings.HasPrefix(p, "/s/") {
						logPath = "/s/***"
					}
					s.log.Printf("%s %s -> %d (%s) from %s", r.Method, logPath, rec.status, time.Since(start).Round(time.Millisecond), clientIP(r))
				}
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

// handleSPA serves the embedded frontend. It is registered on "/" and only sees unmatched routes.
func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/s/") {
		writeErr(w, 404, "not_found", "接口不存在")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var dist fs.FS
	if s.cfg.WebDir != "" {
		if st, err := osStat(s.cfg.WebDir); err == nil && st.IsDir() {
			dist = os.DirFS(s.cfg.WebDir)
		}
	}
	if dist == nil {
		var err error
		dist, err = fs.Sub(webui.Files, "dist")
		if err != nil {
			http.Error(w, "frontend not built", 500)
			return
		}
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	// If the requested file exists, serve it; otherwise SPA fallback.
	if st, err := fs.Stat(dist, name); err != nil || st.IsDir() {
		if strings.HasPrefix(name, "assets/") || strings.Contains(path.Base(name), ".") {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}
	data, err := fs.ReadFile(dist, name)
	if err != nil {
		http.Error(w, "frontend not built", 500)
		return
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	switch {
	case name == "index.html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store, must-revalidate")
	case name == "sw.js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case strings.HasSuffix(name, ".webmanifest"):
		w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	case strings.HasSuffix(name, ".svg"):
		w.Header().Set("Content-Type", "image/svg+xml")
	case strings.HasSuffix(name, ".png"):
		w.Header().Set("Content-Type", "image/png")
	case strings.HasSuffix(name, ".ico"):
		w.Header().Set("Content-Type", "image/x-icon")
	case strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".mjs"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".map"):
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	case strings.HasSuffix(name, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case strings.HasSuffix(name, ".txt"):
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	case strings.HasSuffix(name, ".woff2"):
		w.Header().Set("Content-Type", "font/woff2")
	case strings.HasSuffix(name, ".woff"):
		w.Header().Set("Content-Type", "font/woff")
	case strings.HasSuffix(name, ".wasm"):
		w.Header().Set("Content-Type", "application/wasm")
	case strings.HasSuffix(name, ".jpg") || strings.HasSuffix(name, ".jpeg"):
		w.Header().Set("Content-Type", "image/jpeg")
	case strings.HasSuffix(name, ".webp"):
		w.Header().Set("Content-Type", "image/webp")
	case strings.HasSuffix(name, ".gif"):
		w.Header().Set("Content-Type", "image/gif")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	_, _ = w.Write(data)
}

// ---------- Admin metrics / health ----------

type uploadSessionView struct {
	ID          string `json:"id"`
	User        string `json:"user"`
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	Size        int64  `json:"size"`
	ChunkSize   int64  `json:"chunk_size"`
	TotalChunks int64  `json:"total_chunks"`
	DoneChunks  int64  `json:"done_chunks"`
	Uploaded    int64  `json:"uploaded"`
	Percent     float64 `json:"percent"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

func (s *Server) activeUploads() []uploadSessionView {
	rows, err := s.st.DB.Query(`SELECT us.id, u.username, us.name, us.scope, us.size, us.chunk_size, us.total_chunks,
		(SELECT COUNT(*) FROM upload_chunks c WHERE c.session_id=us.id),
		(SELECT COALESCE(SUM(c.size),0) FROM upload_chunks c WHERE c.session_id=us.id),
		us.created_at, us.updated_at
		FROM upload_sessions us JOIN users u ON u.id=us.owner_id WHERE us.status='active' ORDER BY us.updated_at DESC`)
	if err != nil {
		return []uploadSessionView{}
	}
	defer rows.Close()
	out := []uploadSessionView{}
	for rows.Next() {
		var v uploadSessionView
		if err := rows.Scan(&v.ID, &v.User, &v.Name, &v.Scope, &v.Size, &v.ChunkSize, &v.TotalChunks, &v.DoneChunks, &v.Uploaded, &v.CreatedAt, &v.UpdatedAt); err != nil {
			continue
		}
		if v.Size > 0 {
			v.Percent = float64(v.Uploaded) / float64(v.Size) * 100
		}
		out = append(out, v)
	}
	return out
}

func (s *Server) activeDownloadViews() []downloadState {
	s.dlMu.Lock()
	defer s.dlMu.Unlock()
	out := make([]downloadState, 0, len(s.downloads))
	for _, d := range s.downloads {
		out = append(out, *d)
	}
	return out
}

func (s *Server) adminMetrics() map[string]any {
	snap := s.m.Snapshot()
	total, used, free, _ := diskUsage(s.cfg.StorageRoot)
	ratio := 0.0
	if total > 0 {
		ratio = float64(used) / float64(total)
	}
	var activeFiles, activeUsers, totalBytes int64
	_ = s.st.DB.QueryRow(`SELECT COUNT(*) FROM files WHERE trashed=0 AND is_dir=0`).Scan(&activeFiles)
	_ = s.st.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&activeUsers)
	_ = s.st.DB.QueryRow(`SELECT COALESCE(SUM(size),0) FROM blobs WHERE ref_count>0`).Scan(&totalBytes)
	ups := s.activeUploads()
	dls := s.activeDownloadViews()
	return map[string]any{
		"timestamp":      time.Now().Unix(),
		"version":        config.Version,
		"uptime_seconds": snap.UptimeSeconds,
		"started_at":     s.startedAt.Unix(),
		"requests_total": snap.RequestsTotal, "requests_errors": snap.RequestsErrors, "requests_in_flight": snap.RequestsInFlight,
		"latency_avg_ms": snap.LatencyAvgMs, "latency_p50_ms": snap.LatencyP50Ms, "latency_p95_ms": snap.LatencyP95Ms, "latency_p99_ms": snap.LatencyP99Ms,
		"upload_bytes_total": snap.UploadBytes, "download_bytes_total": snap.DownloadBytes,
		"upload_chunk_requests_total": snap.UploadRequests, "download_requests_total": snap.DownloadReqs,
		"active_upload_sessions": len(ups), "active_downloads": len(dls),
		"active_uploads": ups, "downloads": dls,
		"disk": map[string]any{"total": total, "used": used, "free": free, "usage_ratio": ratio, "path": s.cfg.StorageRoot},
		"storage": map[string]any{"files": activeFiles, "users": activeUsers, "blob_bytes": totalBytes},
		"webdav":  map[string]any{"enabled": s.cfg.WebDAV.Enabled, "listen": s.cfg.WebDAV.Listen},
	}
}

func (s *Server) requireLocal(w http.ResponseWriter, r *http.Request) bool {
	if !isLoopback(r) {
		writeErr(w, 403, "forbidden", "指标接口仅允许本机访问")
		return false
	}
	return true
}

func (s *Server) handleAdminMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.requireLocal(w, r) {
		return
	}
	writeJSON(w, 200, s.adminMetrics())
}

func (s *Server) handlePrometheus(w http.ResponseWriter, r *http.Request) {
	if !s.requireLocal(w, r) {
		return
	}
	if r.URL.Query().Get("format") == "json" || strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, 200, s.adminMetrics())
		return
	}
	total, used, free, _ := diskUsage(s.cfg.StorageRoot)
	activeUp := len(s.activeUploads())
	activeDown := len(s.activeDownloadViews())
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(s.m.Prometheus(activeUp, activeDown, total, used, free)))
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	checks := map[string]string{"database": "ok", "storage": "ok"}
	status := "ok"
	code := 200
	if err := s.st.DB.Ping(); err != nil {
		checks["database"] = "error: " + err.Error()
		status = "degraded"
		code = 503
	}
	for _, root := range []string{s.cfg.StorageRoot, s.cfg.EffectiveVaultRoot(), s.cfg.EffectiveTrashRoot()} {
		if st, err := osStat(root); err != nil || !st.IsDir() {
			checks["storage"] = "error: storage path unavailable (" + root + ")"
			status = "degraded"
			code = 503
			break
		}
	}
	writeJSON(w, code, map[string]any{
		"status": status, "version": config.Version, "uptime_seconds": time.Since(s.startedAt).Seconds(),
		"time": time.Now().Format(time.RFC3339), "checks": checks,
		"webdav": map[string]any{"enabled": s.cfg.WebDAV.Enabled, "listen": s.cfg.WebDAV.Listen},
		"ffmpeg": s.ffmpegPath != "",
	})
}

func (s *Server) handleClientConfig(w http.ResponseWriter, r *http.Request) {
	// manager.public_url may be changed by the server console / manager while this
	// process is running, so read it from the config file when possible.
	publicURL := strings.TrimRight(strings.TrimSpace(s.cfg.Manager.PublicURL), "/")
	if s.cfgPath != "" {
		if c, err := config.Load(s.cfgPath); err == nil {
			publicURL = strings.TrimRight(strings.TrimSpace(c.Manager.PublicURL), "/")
		}
	}
	writeJSON(w, 200, map[string]any{
		"version":        config.Version,
		"webdav_enabled": s.cfg.WebDAV.Enabled,
		"public_url":     publicURL,
	})
}

var _ = json.Marshal
var _ = fmt.Sprintf
var _ = log.Printf
