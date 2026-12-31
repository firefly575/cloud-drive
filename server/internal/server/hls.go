package server

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var hlsQualityHeights = map[string]int{"1080p": 1080, "720p": 720, "480p": 480, "360p": 360}

type hlsSession struct {
	ID         string
	OwnerID    int64
	FileID     int64
	Quality    string
	Dir        string
	StartedAt  time.Time
	LastAccess time.Time
	cmd        *exec.Cmd
	done       chan struct{}
	stderr     *lockedBuffer
	tempSource string
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.b.Len() > 4096 {
		// keep the tail only
		s := l.b.String()
		l.b.Reset()
		l.b.WriteString(s[len(s)-2048:])
	}
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type hlsManager struct {
	s      *Server
	mu     sync.Mutex
	rooms  map[string]*hlsSession
	stopCh chan struct{}
}

var hlsFileRe = regexp.MustCompile(`^(index\.m3u8|seg_\d{5}\.ts)$`)

func newHLSManager(s *Server) *hlsManager {
	m := &hlsManager{s: s, rooms: make(map[string]*hlsSession), stopCh: make(chan struct{})}
	// Clean leftover session dirs from previous runs.
	_ = os.RemoveAll(filepath.Join(s.cfg.DataDir, "hls"))
	_ = os.MkdirAll(filepath.Join(s.cfg.DataDir, "hls"), 0o755)
	go m.janitor()
	return m
}

func (m *hlsManager) janitor() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-t.C:
			m.mu.Lock()
			for id, r := range m.rooms {
				if time.Since(r.LastAccess) > 45*time.Minute {
					m.killLocked(r)
					delete(m.rooms, id)
				}
			}
			m.mu.Unlock()
		}
	}
}

func (m *hlsManager) killLocked(r *hlsSession) {
	if r.cmd != nil && r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
	if r.tempSource != "" {
		_ = os.Remove(r.tempSource)
	}
	_ = os.RemoveAll(r.Dir)
}

func (m *hlsManager) Close() {
	select {
	case <-m.stopCh:
	default:
		close(m.stopCh)
	}
	m.mu.Lock()
	for id, r := range m.rooms {
		m.killLocked(r)
		delete(m.rooms, id)
	}
	m.mu.Unlock()
	_ = os.RemoveAll(filepath.Join(m.s.cfg.DataDir, "hls"))
}

// POST /api/files/{id}/hls  {quality: "720p"|"480p"|"360p"|"1080p"}
func (s *Server) handleHLSCreate(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if s.ffmpegPath == "" {
		writeErr(w, 503, "transcode_unavailable", "服务器未配置 ffmpeg，无法转码，仅支持原画播放")
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Quality string `json:"quality"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	height, supported := hlsQualityHeights[req.Quality]
	if !supported {
		writeErr(w, 400, "bad_quality", "不支持的画质")
		return
	}
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil || f.IsDir {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.Trashed {
		writeErr(w, 409, "trashed", "回收站中的文件不能转码播放")
		return
	}
	if !s.checkAccess(w, sid, f) {
		return
	}
	mimeType := strings.ToLower(strings.Split(f.Mime, ";")[0])
	if !strings.HasPrefix(mimeType, "video/") {
		writeErr(w, 400, "not_video", "只有视频文件支持画质转码")
		return
	}
	var vaultKey []byte
	if f.Scope == scopeVault {
		vaultKey, ok = s.vaultKeyOrFail(w, r, uid)
		if !ok {
			return
		}
	}
	abs, err := s.safeStorage(f.StoragePath)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if _, err := os.Stat(abs); err != nil {
		writeErr(w, 404, "file_missing", "存储中的文件已丢失")
		return
	}

	sessionID := randomToken(12)
	dir := filepath.Join(s.cfg.DataDir, "hls", sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, 500, "storage_error", "无法创建转码目录")
		return
	}
	room := &hlsSession{ID: sessionID, OwnerID: uid, FileID: f.ID, Quality: req.Quality, Dir: dir, StartedAt: time.Now(), LastAccess: time.Now(), done: make(chan struct{}), stderr: &lockedBuffer{}}
	playlist := filepath.Join(dir, "index.m3u8")

	args := []string{"-hide_banner", "-loglevel", "error", "-y"}
	var stdinPipe *io.PipeReader
	var stdinWriter *io.PipeWriter
	if f.Scope == scopeVault {
		vr, verr := openVaultFile(abs, vaultKey, f.Size)
		if verr != nil {
			_ = os.RemoveAll(dir)
			writeErr(w, 500, "vault_error", "解密视频失败")
			return
		}
		pr, pw := io.Pipe()
		stdinPipe, stdinWriter = pr, pw
		go func() {
			defer vr.Close()
			err := vr.writeRange(pw, 0, f.Size-1)
			_ = pw.CloseWithError(err)
		}()
		args = append(args, "-i", "pipe:0")
	} else {
		args = append(args, "-i", abs)
	}
	scaleFilter := fmt.Sprintf("scale=w=-2:h=%d:force_original_aspect_ratio=decrease", height)
	args = append(args,
		"-map", "0:v:0", "-map", "0:a:0?",
		"-vf", scaleFilter,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "24", "-profile:v", "main", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "128k", "-ac", "2",
		"-hls_time", "4", "-hls_playlist_type", "event", "-hls_flags", "independent_segments",
		"-hls_segment_filename", filepath.Join(dir, "seg_%05d.ts"), playlist,
	)
	cmd := exec.Command(s.ffmpegPath, args...)
	cmd.Dir = dir
	cmd.Stderr = room.stderr
	if stdinPipe != nil {
		cmd.Stdin = stdinPipe
	}
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		if stdinPipe != nil {
			_ = stdinWriter.Close()
		}
		_ = os.RemoveAll(dir)
		writeErr(w, 500, "transcode_failed", "启动转码器失败: "+err.Error())
		return
	}
	room.cmd = cmd
	if stdinWriter != nil {
		// Once ffmpeg exits, unblock the decrypt goroutine if it is still writing.
		go func() {
			<-room.done
			_ = stdinWriter.Close()
		}()
	}
	go func() {
		werr := cmd.Wait()
		if stdinPipe != nil {
			_ = stdinWriter.Close()
			_ = stdinPipe.Close()
		}
		if werr != nil {
			s.log.Printf("hls transcode session %s ended with error: %v (%s)", sessionID, werr, strings.TrimSpace(room.stderr.String()))
		}
		close(room.done)
	}()

	s.hls.mu.Lock()
	s.hls.rooms[sessionID] = room
	s.hls.mu.Unlock()
	s.log.Printf("hls transcode started: user=%d file=%d quality=%s session=%s", uid, f.ID, req.Quality, sessionID)

	// Wait until the first segment is ready or ffmpeg fails.
	deadline := time.Now().Add(40 * time.Second)
	for {
		if hlsReady(dir) {
			break
		}
		select {
		case <-room.done:
			if !hlsReady(dir) {
				detail := strings.TrimSpace(room.stderr.String())
				if len(detail) > 400 {
					detail = detail[len(detail)-400:]
				}
				s.hls.mu.Lock()
				delete(s.hls.rooms, sessionID)
				s.hls.mu.Unlock()
				_ = os.RemoveAll(dir)
				msg := "视频转码失败，可能是编码格式不受支持"
				if detail != "" {
					msg += "：" + detail
				}
				writeErr(w, 500, "transcode_failed", msg)
				return
			}
		default:
		}
		if hlsReady(dir) {
			break
		}
		if time.Now().After(deadline) {
			writeErr(w, 504, "transcode_timeout", "转码启动超时，请稍后重试")
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	writeJSON(w, 200, map[string]any{
		"session_id": sessionID, "quality": req.Quality, "height": height,
		"playlist": "/api/hls/" + sessionID + "/index.m3u8",
	})
}

func hlsReady(dir string) bool {
	pl, err := os.ReadFile(filepath.Join(dir, "index.m3u8"))
	if err != nil {
		return false
	}
	text := string(pl)
	if strings.Contains(text, "#EXT-X-ENDLIST") {
		return true
	}
	return strings.Contains(text, ".ts")
}

// GET /api/hls/{sid}/{file}
func (s *Server) handleHLSGet(w http.ResponseWriter, r *http.Request) {
	sess, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	name := r.PathValue("file")
	if !hlsFileRe.MatchString(name) {
		writeErr(w, 400, "bad_name", "无效的文件名")
		return
	}
	s.hls.mu.Lock()
	room, ok := s.hls.rooms[sid]
	if ok {
		room.LastAccess = time.Now()
	}
	s.hls.mu.Unlock()
	if !ok || room.OwnerID != uid {
		writeErr(w, 404, "not_found", "转码会话不存在或已过期")
		return
	}
	if src, ferr := s.loadFile(s.st.DB, room.FileID, uid); ferr == nil {
		if !s.checkAccess(w, sess, src) {
			return
		}
	}
	path := filepath.Join(room.Dir, name)
	data, err := os.ReadFile(path)
	if err != nil {
		if name == "index.m3u8" {
			writeErr(w, 404, "not_ready", "播放列表尚未生成")
		} else {
			writeErr(w, 404, "not_found", "分片不存在")
		}
		return
	}
	if name == "index.m3u8" {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

var errNoFFmpeg = errors.New("ffmpeg unavailable")
