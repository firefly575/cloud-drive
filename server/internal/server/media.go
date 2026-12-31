package server

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/gif"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

var extMime = map[string]string{
	".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8", ".log": "text/plain; charset=utf-8",
	".py": "text/plain; charset=utf-8", ".c": "text/plain; charset=utf-8", ".h": "text/plain; charset=utf-8", ".cpp": "text/plain; charset=utf-8", ".hpp": "text/plain; charset=utf-8",
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".ts": "text/plain; charset=utf-8", ".go": "text/plain; charset=utf-8", ".java": "text/plain; charset=utf-8", ".rs": "text/plain; charset=utf-8",
	".json": "application/json; charset=utf-8", ".yml": "text/plain; charset=utf-8", ".yaml": "text/plain; charset=utf-8", ".toml": "text/plain; charset=utf-8", ".ini": "text/plain; charset=utf-8", ".conf": "text/plain; charset=utf-8", ".sh": "text/plain; charset=utf-8", ".bat": "text/plain; charset=utf-8", ".ps1": "text/plain; charset=utf-8", ".sql": "text/plain; charset=utf-8",
	".csv": "text/csv; charset=utf-8", ".xml": "application/xml; charset=utf-8", ".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp", ".ico": "image/x-icon", ".avif": "image/avif",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg", ".mov": "video/quicktime", ".mkv": "video/x-matroska", ".avi": "video/x-msvideo", ".m2ts": "video/mp2t",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".flac": "audio/flac", ".aac": "audio/aac", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".opus": "audio/opus",
	".pdf": "application/pdf", ".doc": "application/msword", ".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".ppt": "application/vnd.ms-powerpoint", ".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".xls": "application/vnd.ms-excel", ".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".zip": "application/zip", ".rar": "application/vnd.rar", ".7z": "application/x-7z-compressed", ".gz": "application/gzip", ".tar": "application/x-tar",
	".exe": "application/vnd.microsoft.portable-executable", ".apk": "application/vnd.android.package-archive", ".iso": "application/x-iso9660-image",
	".ttf": "font/ttf", ".otf": "font/otf", ".woff2": "font/woff2",
}

func detectMime(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if m, ok := extMime[ext]; ok {
		return m
	}
	return "application/octet-stream"
}

func isVaultScope(scope string) bool { return scope == scopeVault }

// inlineContentType returns a safe Content-Type for inline viewing, or "" if inline viewing is not allowed.
func inlineContentType(name, storedMime string) string {
	ext := strings.ToLower(path.Ext(name))
	m := strings.ToLower(strings.TrimSpace(strings.Split(storedMime, ";")[0]))
	switch {
	case m == "image/jpeg" || m == "image/png" || m == "image/gif" || m == "image/webp" || m == "image/bmp" || m == "image/avif":
		return m
	case strings.HasPrefix(m, "video/") || strings.HasPrefix(m, "audio/"):
		return m
	case m == "application/pdf":
		return "application/pdf"
	case m == "text/plain" || m == "text/markdown" || m == "text/csv" || m == "application/json" || m == "application/xml":
		return "text/plain; charset=utf-8"
	case ext == ".txt" || ext == ".md" || ext == ".log" || ext == ".csv" || ext == ".json" || ext == ".xml":
		return "text/plain; charset=utf-8"
	}
	// html/css/js/svg and everything else must be downloaded; the app previews text via fetch + textarea.
	return ""
}

func isEditableText(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".txt", ".md", ".log", ".py", ".c", ".h", ".cpp", ".hpp", ".js", ".mjs", ".jsx", ".ts", ".tsx", ".go", ".java", ".rs", ".json", ".yml", ".yaml", ".toml", ".ini", ".conf", ".sh", ".bat", ".ps1", ".sql", ".csv", ".xml", ".html", ".htm", ".css", ".svg", ".vue", ".env", ".gitignore":
		return true
	}
	return false
}

func isTextLike(name string) bool {
	if isEditableText(name) {
		return true
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".tsx", ".vue", ".rb", ".php", ".pl", ".lua", ".r", ".kt", ".swift", ".dart":
		return true
	}
	return false
}

func contentDisposition(kind, filename string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, filename)
	if strings.Trim(ascii, "_") == "" {
		ascii = "download"
	}
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, kind, ascii, url.PathEscape(filename))
}

func copyStream(dst io.Writer, src io.Reader) (int64, error) { return io.Copy(dst, src) }

// trackDownload counts bytes served and keeps the active-download gauge up to date.
type trackedWriter struct {
	http.ResponseWriter
	s           *Server
	state       *downloadState
	wroteHeader bool
}

func (t *trackedWriter) WriteHeader(code int) {
	t.wroteHeader = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackedWriter) Write(p []byte) (int, error) {
	n, err := t.ResponseWriter.Write(p)
	if n > 0 {
		s := t.s
		s.m.AddDownloadBytes(int64(n))
		s.dlMu.Lock()
		t.state.Transferred += int64(n)
		s.dlMu.Unlock()
	}
	return n, err
}

func (s *Server) beginDownload(uid int64, f *FileRow) *downloadState {
	seq := s.dlSeq.Add(1)
	st := &downloadState{Seq: seq, ID: f.ID, OwnerID: uid, Name: f.Name, Scope: f.Scope, Total: f.Size, StartAt: time.Now().Unix()}
	s.dlMu.Lock()
	s.downloads[seq] = st
	s.dlMu.Unlock()
	return st
}

func (s *Server) endDownload(st *downloadState) {
	s.dlMu.Lock()
	delete(s.downloads, st.Seq)
	s.dlMu.Unlock()
}

// handleDownload serves GET /api/files/{id}/download with Range support (also for encrypted files).
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	s.m.DownloadRequest()
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "无效的文件编号")
		return
	}
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.IsDir {
		writeErr(w, 400, "is_dir", "文件夹不能直接下载")
		return
	}
	if !s.checkAccess(w, sid, f) {
		return
	}
	var vaultKey []byte
	if f.Scope == scopeVault {
		vaultKey, ok = s.vaultKeyOrFail(w, r, uid)
		if !ok {
			return
		}
	}
	inline := r.URL.Query().Get("inline") == "1"
	disp := "attachment"
	ctype := f.Mime
	if ctype == "" {
		ctype = detectMime(f.Name)
	}
	if inline {
		if safe := inlineContentType(f.Name, ctype); safe != "" {
			disp = "inline"
			ctype = safe
		}
		// inline for html/svg is refused on purpose: served as attachment instead.
	}
	if r.URL.Query().Get("download") == "1" {
		inline = false
		disp = "attachment"
		ctype = f.Mime
		if ctype == "" {
			ctype = detectMime(f.Name)
		}
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", contentDisposition(disp, f.Name))
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", `"`+f.SHA256+`"`)

	abs, err := s.safeStorage(f.StoragePath)
	if err != nil {
		writeErr(w, 404, "not_found", "文件存储位置无效")
		return
	}
	if _, err := os.Stat(abs); err != nil {
		writeErr(w, 404, "file_missing", "存储中的文件已丢失")
		return
	}
	st := s.beginDownload(uid, f)
	defer s.endDownload(st)
	tw := &trackedWriter{ResponseWriter: w, s: s, state: st}

	if f.Scope != scopeVault {
		file, err := os.Open(abs)
		if err != nil {
			writeErr(w, 500, "storage_error", "无法读取文件")
			return
		}
		defer file.Close()
		http.ServeContent(tw, r, "", time.Unix(f.UpdatedAt, 0), file)
		return
	}

	vr, err := openVaultFile(abs, vaultKey, f.Size)
	if err != nil {
		s.log.Printf("vault open failed for file %d: %v", f.ID, err)
		writeErr(w, 500, "vault_error", "解密文件失败")
		return
	}
	defer vr.Close()

	size := f.Size
	rangeHeader := r.Header.Get("Range")
	start, end := int64(0), size-1
	partial := false
	if rangeHeader != "" && size > 0 {
		rs, re, rerr := parseSingleRange(rangeHeader, size)
		if rerr != nil {
			tw.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			writeErr(w, 416, "range_not_satisfiable", "Range 请求范围无效")
			return
		}
		start, end, partial = rs, re, true
	}
	length := int64(0)
	if size > 0 {
		length = end - start + 1
	}
	tw.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if partial {
		tw.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
		tw.WriteHeader(http.StatusPartialContent)
	} else {
		tw.WriteHeader(http.StatusOK)
	}
	if r.Method == http.MethodHead || length == 0 {
		return
	}
	if err := vr.writeRange(tw, start, end); err != nil {
		s.log.Printf("vault range stream failed for file %d: %v", f.ID, err)
	}
}

// parseSingleRange parses "bytes=start-end", "bytes=start-" and "bytes=-suffix".
func parseSingleRange(header string, size int64) (start, end int64, err error) {
	h := strings.TrimSpace(header)
	if !strings.HasPrefix(strings.ToLower(h), "bytes=") {
		return 0, 0, errors.New("unsupported range unit")
	}
	spec := strings.TrimSpace(h[6:])
	if strings.Contains(spec, ",") {
		// Multi-range requests are not supported; serve only the first satisfiable range's start by rejecting.
		return 0, 0, errors.New("multiple ranges not supported")
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, errors.New("bad range")
	}
	a, b := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if a == "" {
		suffix, e := strconv.ParseInt(b, 10, 64)
		if e != nil || suffix <= 0 {
			return 0, 0, errors.New("bad suffix range")
		}
		if suffix > size {
			suffix = size
		}
		return size - suffix, size - 1, nil
	}
	s, e := strconv.ParseInt(a, 10, 64)
	if e != nil || s < 0 {
		return 0, 0, errors.New("bad range start")
	}
	if b == "" {
		if s >= size {
			return 0, 0, errors.New("range start beyond size")
		}
		return s, size - 1, nil
	}
	en, e := strconv.ParseInt(b, 10, 64)
	if e != nil || en < s {
		return 0, 0, errors.New("bad range end")
	}
	if s >= size {
		return 0, 0, errors.New("range start beyond size")
	}
	if en >= size {
		en = size - 1
	}
	return s, en, nil
}

// ---------- Thumbnails ----------

func (s *Server) handleThumbnail(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil || f.IsDir {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if !s.checkAccess(w, sid, f) {
		return
	}
	// Only raster image types get thumbnails (SVG is never decoded server-side).
	mimeType := strings.ToLower(strings.Split(f.Mime, ";")[0])
	if !strings.HasPrefix(mimeType, "image/") || strings.Contains(mimeType, "svg") {
		writeErr(w, 415, "unsupported_media", "该文件类型不支持缩略图")
		return
	}
	var vaultKey []byte
	if f.Scope == scopeVault {
		vaultKey, ok = s.vaultKeyOrFail(w, r, uid)
		if !ok {
			return
		}
	}
	thumbPath := filepath.Join(s.cfg.DataDir, "thumbs", f.SHA256+".jpg")
	if f.Scope != scopeVault {
		if data, err := os.ReadFile(thumbPath); err == nil {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write(data)
			return
		}
	}
	if f.Size > 64*MB {
		writeErr(w, 413, "too_large", "图片过大，无法生成缩略图")
		return
	}
	abs, err := s.safeStorage(f.StoragePath)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	var raw []byte
	if f.Scope == scopeVault {
		data, derr := decryptFileToBytes(abs, vaultKey, f.Size)
		if derr != nil {
			writeErr(w, 500, "vault_error", "解密图片失败")
			return
		}
		raw = data
	} else {
		data, rerr := os.ReadFile(abs)
		if rerr != nil {
			writeErr(w, 404, "file_missing", "文件已丢失")
			return
		}
		raw = data
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		writeErr(w, 415, "unsupported_media", "无法解码图片")
		return
	}
	thumb := makeThumbnail(img, 480, 360)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, thumb, &jpeg.Options{Quality: 80}); err != nil {
		writeErr(w, 500, "encode_error", "生成缩略图失败")
		return
	}
	if f.Scope != scopeVault {
		_ = os.WriteFile(thumbPath, buf.Bytes(), 0o600)
		w.Header().Set("Cache-Control", "private, max-age=86400")
	} else {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(buf.Bytes())
}

func makeThumbnail(src image.Image, maxW, maxH int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	scale := 1.0
	if sw > maxW {
		scale = float64(maxW) / float64(sw)
	}
	if float64(sh)*scale > float64(maxH) {
		scale = float64(maxH) / float64(sh)
	}
	if scale > 1 {
		scale = 1
	}
	dw, dh := int(float64(sw)*scale), int(float64(sh)*scale)
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	// Composite onto a dark background so transparent PNGs look good.
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.RGBA{18, 22, 30, 255}}, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}

// ---------- Text content edit (copy-on-write, never mutates a shared blob) ----------

func (s *Server) handleSaveContent(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	if len(req.Content) > 8<<20 {
		writeErr(w, 413, "too_large", "文本内容超过 8MB 编辑上限")
		return
	}
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil || f.IsDir {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.Trashed {
		writeErr(w, 409, "trashed", "回收站中的文件不能编辑")
		return
	}
	if !s.checkAccess(w, sid, f) {
		return
	}
	if !isEditableText(f.Name) {
		writeErr(w, 415, "not_editable", "该文件类型不支持在线编辑")
		return
	}
	var vaultKey []byte
	if f.Scope == scopeVault {
		vaultKey, ok = s.vaultKeyOrFail(w, r, uid)
		if !ok {
			return
		}
	}
	content := []byte(req.Content)
	sum := sha256.Sum256(content)
	newHash := hex.EncodeToString(sum[:])
	newSize := int64(len(content))

	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	cur, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if cur.Trashed {
		writeErr(w, 409, "trashed", "回收站中的文件不能编辑")
		return
	}
	now := time.Now().Unix()
	if newHash == cur.SHA256 && newSize == cur.Size {
		_, _ = s.st.DB.Exec(`UPDATE files SET updated_at=? WHERE id=?`, now, id)
		nf, _ := s.loadFile(s.st.DB, id, uid)
		writeJSON(w, 200, map[string]any{"file": nf, "unchanged": true})
		return
	}

	tx, err := s.st.DB.Begin()
	if err != nil {
		writeErr(w, 500, "db_error", "保存失败")
		return
	}
	committed := false
	var writtenRel string
	var createdNewFile bool
	defer func() {
		if !committed {
			_ = tx.Rollback()
			if createdNewFile && writtenRel != "" {
				_ = os.Remove(s.absStorage(writtenRel))
			}
		}
	}()

	var newBlobPath string
	var existing int
	_ = tx.QueryRow(`SELECT COUNT(*) FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, cur.Scope, newHash).Scan(&existing)
	if existing > 0 {
		_ = tx.QueryRow(`SELECT storage_path FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, cur.Scope, newHash).Scan(&newBlobPath)
		if _, statErr := os.Stat(s.absStorage(newBlobPath)); statErr != nil {
			// heal missing blob content by writing the edited content there
			abs := s.absStorage(newBlobPath)
			_ = os.MkdirAll(filepath.Dir(abs), 0o755)
			if cur.Scope == scopeVault {
				if _, err := encryptReaderToFile(bytes.NewReader(content), abs, vaultKey); err != nil {
					writeErr(w, 500, "storage_error", "写入存储失败")
					return
				}
			} else if err := os.WriteFile(abs, content, 0o600); err != nil {
				writeErr(w, 500, "storage_error", "写入存储失败")
				return
			}
		}
		if _, err := tx.Exec(`UPDATE blobs SET ref_count=ref_count+1, size=? WHERE owner_id=? AND scope=? AND sha256=?`, newSize, uid, cur.Scope, newHash); err != nil {
			writeErr(w, 500, "db_error", "保存失败")
			return
		}
	} else {
		rel, err := s.physicalRelForNew(uid, cur.Scope, cur.ParentID, cur.Name)
		if err != nil {
			writeErr(w, 500, "storage_error", "无法确定存储位置")
			return
		}
		abs := s.absStorage(rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			writeErr(w, 500, "storage_error", "写入存储失败")
			return
		}
		if cur.Scope == scopeVault {
			if _, err := encryptReaderToFile(bytes.NewReader(content), abs, vaultKey); err != nil {
				writeErr(w, 500, "storage_error", "写入存储失败")
				return
			}
		} else if err := os.WriteFile(abs, content, 0o600); err != nil {
			writeErr(w, 500, "storage_error", "写入存储失败")
			return
		}
		writtenRel = rel
		createdNewFile = true
		newBlobPath = rel
		if _, err := tx.Exec(`INSERT INTO blobs(owner_id, scope, sha256, size, ref_count, storage_path, encrypted, created_at) VALUES(?,?,?,?,1,?,?,?)`, uid, cur.Scope, newHash, newSize, rel, boolInt(cur.Scope == scopeVault), now); err != nil {
			writeErr(w, 500, "db_error", "保存失败")
			return
		}
	}
	if _, err := tx.Exec(`UPDATE files SET blob_id=?, sha256=?, storage_path=?, size=?, updated_at=? WHERE id=? AND owner_id=?`, newHash, newHash, newBlobPath, newSize, now, id, uid); err != nil {
		writeErr(w, 500, "db_error", "保存失败")
		return
	}
	// Dereference the old blob. If it is still referenced by another file (including trash), keep it.
	var remaining int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND blob_id=?`, uid, cur.Scope, cur.BlobID).Scan(&remaining); err != nil {
		writeErr(w, 500, "db_error", "保存失败")
		return
	}
	var oldPath string
	oldRemove := false
	if remaining == 0 {
		_ = tx.QueryRow(`SELECT storage_path FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, cur.Scope, cur.BlobID).Scan(&oldPath)
		if _, err := tx.Exec(`DELETE FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, cur.Scope, cur.BlobID); err != nil {
			writeErr(w, 500, "db_error", "保存失败")
			return
		}
		oldRemove = true
	} else {
		if _, err := tx.Exec(`UPDATE blobs SET ref_count=? WHERE owner_id=? AND scope=? AND sha256=?`, remaining, uid, cur.Scope, cur.BlobID); err != nil {
			writeErr(w, 500, "db_error", "保存失败")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, 500, "db_error", "保存失败")
		return
	}
	committed = true
	if oldRemove && oldPath != "" && oldPath != newBlobPath {
		_ = os.Remove(s.absStorage(oldPath))
	}
	nf, _ := s.loadFile(s.st.DB, id, uid)
	s.log.Printf("content saved: user=%d file=%d (%s) new_size=%d", uid, id, nf.Name, newSize)
	writeJSON(w, 200, map[string]any{"file": nf, "unchanged": false})
}

// GET /api/files/{id}/content — returns raw text for the editor (always UTF-8, invalid bytes replaced).
func (s *Server) handleGetContent(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil || f.IsDir {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if !s.checkAccess(w, sid, f) {
		return
	}
	if !isTextLike(f.Name) {
		writeErr(w, 415, "not_text", "不是文本文件")
		return
	}
	if f.Size > 8<<20 {
		writeErr(w, 413, "too_large", "文本文件超过 8MB，无法在线查看")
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
	var raw []byte
	if f.Scope == scopeVault {
		raw, err = decryptFileToBytes(abs, vaultKey, f.Size)
		if err != nil {
			writeErr(w, 500, "vault_error", "解密文件失败")
			return
		}
	} else {
		raw, err = os.ReadFile(abs)
		if err != nil {
			writeErr(w, 404, "file_missing", "文件已丢失")
			return
		}
	}
	// strip UTF-8 BOM
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"content": string(raw), "editable": isEditableText(f.Name), "size": f.Size})
}

var _ = sql.ErrNoRows
