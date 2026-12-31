package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const sessionCookie = "firefly_session"

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func sha256Hex(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": code, "message": message})
}

func decodeJSON(r *http.Request, v any) error {
	ct := r.Header.Get("Content-Type")
	if ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return errors.New("content-type must be application/json")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return errors.New("empty request body")
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid json: %w", err)
	}
	return nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isLoopback(r *http.Request) bool {
	ip := net.ParseIP(clientIP(r))
	return ip != nil && ip.IsLoopback()
}

// Request helpers

func (s *Server) currentSession(r *http.Request) (sessionID string, userID int64, username string, ok bool) {
	token := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		token = c.Value
	}
	if token == "" {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			token = strings.TrimSpace(auth[7:])
		}
	}
	if token == "" {
		return "", 0, "", false
	}
	id := sha256Hex([]byte(token))
	var exp int64
	err := s.st.DB.QueryRow(`SELECT s.user_id, s.expires_at, u.username FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.id=?`, id).Scan(&userID, &exp, &username)
	if err != nil {
		return "", 0, "", false
	}
	if exp < time.Now().Unix() {
		_, _ = s.st.DB.Exec(`DELETE FROM sessions WHERE id=?`, id)
		return "", 0, "", false
	}
	return id, userID, username, true
}

func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (sessionID string, userID int64, username string, ok bool) {
	sessionID, userID, username, ok = s.currentSession(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "请先登录")
		return "", 0, "", false
	}
	return
}

type ctxKey string

const ctxUserID ctxKey = "uid"

// withOptionalUser is used for public share pages that also want login awareness.
func withUser(ctx context.Context, uid int64) context.Context {
	return context.WithValue(ctx, ctxUserID, uid)
}

// Storage path helpers. All DB storage_path values are relative to the storage
// layout and use forward slashes: "<user>/..." for normal files,
// "encryption/<user>/..." for vault files and "litter/<user>/..." for files
// parked in the recycle bin. Each kind can live under its own configured root
// (config.storage_root / vault_root / trash_root); the "encryption/" and
// "litter/" prefixes are layout markers and are stripped when resolving.
func (s *Server) storageLocation(rel string) (root, sub string) {
	r := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if r == "encryption" || strings.HasPrefix(r, "encryption/") {
		return s.cfg.EffectiveVaultRoot(), strings.TrimPrefix(r, "encryption/")
	}
	if r == "litter" || strings.HasPrefix(r, "litter/") {
		return s.cfg.EffectiveTrashRoot(), strings.TrimPrefix(r, "litter/")
	}
	return s.cfg.StorageRoot, r
}

func (s *Server) absStorage(rel string) string {
	root, sub := s.storageLocation(rel)
	if sub == "" {
		return filepath.Clean(root)
	}
	return filepath.Join(root, filepath.FromSlash(sub))
}

// safeStorage resolves a layout-relative path under its configured root,
// refusing traversal outside that root.
func (s *Server) safeStorage(rel string) (string, error) {
	root, sub := s.storageLocation(rel)
	if sub == "" {
		return filepath.Abs(root)
	}
	return safeJoin(root, sub)
}

// ensureUserDirs creates the per-user folders in the normal, vault and trash roots.
func (s *Server) ensureUserDirs(username string) {
	if !validUsername(username) {
		return
	}
	for _, root := range []string{s.cfg.StorageRoot, s.cfg.EffectiveVaultRoot(), s.cfg.EffectiveTrashRoot()} {
		_ = os.MkdirAll(filepath.Join(root, username), 0o755)
	}
}

func (s *Server) safeRel(rel string) (string, error) {
	clean := path.Clean("/" + strings.ReplaceAll(rel, "\\", "/"))
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || clean == "." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "..") {
		return "", errors.New("invalid storage path")
	}
	return clean, nil
}

func sanitizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 || r < 0x20 {
			return -1
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if name == "" || name == "." || name == ".." {
		return ""
	}
	if len([]rune(name)) > 200 {
		r := []rune(name)
		name = string(r[:200])
	}
	return name
}

// safeJoin joins base and user-supplied relative path, refusing traversal.
func safeJoin(base, rel string) (string, error) {
	clean := path.Clean("/" + strings.ReplaceAll(rel, "\\", "/"))
	clean = strings.TrimPrefix(clean, "/")
	full := filepath.Join(base, filepath.FromSlash(clean))
	baseAbs, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	fullAbs, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	if fullAbs != baseAbs && !strings.HasPrefix(fullAbs, baseAbs+string(os.PathSeparator)) {
		return "", errors.New("path escapes base directory")
	}
	return fullAbs, nil
}

func diskUsage(path string) (total, used, free uint64, err error) {
	return diskUsageOS(path)
}
