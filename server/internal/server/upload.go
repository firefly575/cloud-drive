package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	MB               = int64(1 << 20)
	smallThreshold   = 20 * MB
	mediumThreshold  = 500 * MB
	chunkMedium      = 4 * MB
	chunkLarge       = 8 * MB
	uploadConcurrent = 4
)

var hashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

type uploadSession struct {
	ID          string
	OwnerID     int64
	Scope       string
	FileHash    string
	Size        int64
	ChunkSize   int64
	TotalChunks int64
	ParentID    *int64
	Name        string
	Status      string
	FileID      *int64
	CreatedAt   int64
	UpdatedAt   int64
}

func chunkSizeFor(size int64) (chunkSize, totalChunks int64) {
	if size <= 0 {
		return 1, 0
	}
	switch {
	case size < smallThreshold:
		chunkSize = size
	case size <= mediumThreshold:
		chunkSize = chunkMedium
	default:
		chunkSize = chunkLarge
	}
	totalChunks = (size + chunkSize - 1) / chunkSize
	return
}

func (s *Server) uploadDir(id string) string {
	return filepath.Join(s.cfg.DataDir, "uploads", id)
}

func (s *Server) chunkPath(id string, idx int64) string {
	return filepath.Join(s.uploadDir(id), fmt.Sprintf("%06d.part", idx))
}

func (s *Server) loadUploadSession(id string, uid int64) (*uploadSession, error) {
	var u uploadSession
	var parent, fileID *int64
	var p, fi sql.NullInt64
	err := s.st.DB.QueryRow(`SELECT id, owner_id, scope, file_hash, size, chunk_size, total_chunks, parent_id, name, status, file_id, created_at, updated_at FROM upload_sessions WHERE id=? AND owner_id=?`, id, uid).
		Scan(&u.ID, &u.OwnerID, &u.Scope, &u.FileHash, &u.Size, &u.ChunkSize, &u.TotalChunks, &p, &u.Name, &u.Status, &fi, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if p.Valid {
		v := p.Int64
		parent = &v
	}
	if fi.Valid {
		v := fi.Int64
		fileID = &v
	}
	u.ParentID = parent
	u.FileID = fileID
	return &u, nil
}

func (s *Server) uploadedIndices(sessionID string) ([]int64, error) {
	rows, err := s.st.DB.Query(`SELECT idx FROM upload_chunks WHERE session_id=? ORDER BY idx`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var i int64
		if err := rows.Scan(&i); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

type uploadTargetReq struct {
	Hash     string `json:"hash"`
	FileHash string `json:"file_hash"`
	Size     int64  `json:"size"`
	Name     string `json:"name"`
	ParentID *int64 `json:"parent_id"`
	Scope    string `json:"scope"`
}

func (req *uploadTargetReq) normalize() (hash, name, scope string, err error) {
	hash = strings.ToLower(strings.TrimSpace(req.Hash))
	if hash == "" {
		hash = strings.ToLower(strings.TrimSpace(req.FileHash))
	}
	if !hashRe.MatchString(hash) {
		return "", "", "", errors.New("hash 必须是 64 位十六进制 SHA256")
	}
	if req.Size < 0 {
		return "", "", "", errors.New("文件大小无效")
	}
	name = sanitizeName(req.Name)
	if name == "" {
		return "", "", "", errors.New("文件名无效")
	}
	scope = req.Scope
	if scope == "" {
		scope = scopeNormal
	}
	if !validScope(scope) {
		return "", "", "", errors.New("无效的存储空间")
	}
	return hash, name, scope, nil
}

// createFileFromBlobLocked creates a new metadata reference to an existing blob. Caller holds storageMu.
func (s *Server) createFileFromBlobLocked(uid int64, scope string, parentID *int64, desiredName, sha string, size int64) (*FileRow, error) {
	var blobSize int64
	var storagePath string
	err := s.st.DB.QueryRow(`SELECT size, storage_path FROM blobs WHERE owner_id=? AND scope=? AND sha256=? AND ref_count>0`, uid, scope, sha).Scan(&blobSize, &storagePath)
	if err != nil {
		return nil, err
	}
	if blobSize != size {
		return nil, errors.New("blob size mismatch")
	}
	if _, statErr := os.Stat(s.absStorage(storagePath)); statErr != nil {
		return nil, errors.New("blob file missing on disk")
	}
	if err := s.resolveParent(s.st.DB, uid, scope, parentID); err != nil {
		parentID = nil
	}
	tx, err := s.st.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	name, err := s.uniqueName(tx, uid, scope, parentID, desiredName, 0)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE blobs SET ref_count=ref_count+1 WHERE owner_id=? AND scope=? AND sha256=?`, uid, scope, sha); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	res, err := tx.Exec(`INSERT INTO files(owner_id, scope, parent_id, name, is_dir, size, mime, sha256, blob_id, storage_path, created_at, updated_at, is_ref) VALUES(?,?,?,?,0,?,?,?,?,?,?,?,1)`,
		uid, scope, nullableID(parentID), name, size, detectMime(name), sha, sha, storagePath, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.loadFile(s.st.DB, id, uid)
}

// POST /api/upload/check — instant upload (秒传) lookup and metadata creation.
func (s *Server) handleUploadCheck(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req uploadTargetReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	hash, name, scope, err := req.normalize()
	if err != nil {
		writeErr(w, 400, "bad_request", err.Error())
		return
	}
	if scope == scopeVault {
		if _, ok := s.vaultKeyOrFail(w, r, uid); !ok {
			return
		}
	}
	if !s.checkParentLocked(w, sid, uid, req.ParentID) {
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	var exists int
	_ = s.st.DB.QueryRow(`SELECT COUNT(*) FROM blobs b WHERE b.owner_id=? AND b.scope=? AND b.sha256=? AND b.size=? AND b.ref_count>0 AND EXISTS (SELECT 1 FROM files f WHERE f.owner_id=b.owner_id AND f.scope=b.scope AND f.blob_id=b.sha256 AND f.trashed=0)`, uid, scope, hash, req.Size).Scan(&exists)
	if exists == 0 {
		writeJSON(w, 200, map[string]any{"hit": false})
		return
	}
	f, err := s.createFileFromBlobLocked(uid, scope, req.ParentID, name, hash, req.Size)
	if err != nil {
		writeJSON(w, 200, map[string]any{"hit": false})
		return
	}
	s.log.Printf("instant upload hit: user=%d scope=%s name=%q size=%d sha=%s", uid, scope, f.Name, f.Size, hash[:12])
	writeJSON(w, 200, map[string]any{"hit": true, "file": f, "instant": true})
}

// POST /api/upload/init — create or resume a resumable upload session.
func (s *Server) handleUploadInit(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req uploadTargetReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	hash, name, scope, err := req.normalize()
	if err != nil {
		writeErr(w, 400, "bad_request", err.Error())
		return
	}
	if scope == scopeVault {
		if _, ok := s.vaultKeyOrFail(w, r, uid); !ok {
			return
		}
	}
	if !s.checkParentLocked(w, sid, uid, req.ParentID) {
		return
	}
	if err := s.resolveParent(s.st.DB, uid, scope, req.ParentID); err != nil {
		req.ParentID = nil
	}
	chunkSize, totalChunks := chunkSizeFor(req.Size)

	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	// Resume an unfinished session for the same owner/scope/hash/size when its temp directory is intact.
	var existingID string
	err = s.st.DB.QueryRow(`SELECT id FROM upload_sessions WHERE owner_id=? AND scope=? AND file_hash=? AND size=? AND status='active' ORDER BY updated_at DESC LIMIT 1`, uid, scope, hash, req.Size).Scan(&existingID)
	if err == nil {
		if st, serr := os.Stat(s.uploadDir(existingID)); serr == nil && st.IsDir() {
			now := time.Now().Unix()
			_, _ = s.st.DB.Exec(`UPDATE upload_sessions SET parent_id=?, name=?, updated_at=? WHERE id=?`, nullableID(req.ParentID), name, now, existingID)
			uploaded, _ := s.uploadedIndices(existingID)
			writeJSON(w, 200, map[string]any{
				"session_id": existingID, "chunk_size": chunkSize, "total_chunks": totalChunks,
				"uploaded": uploaded, "resumed": true, "size": req.Size, "name": name, "scope": scope,
			})
			return
		}
		_, _ = s.st.DB.Exec(`UPDATE upload_sessions SET status='aborted', updated_at=? WHERE id=?`, time.Now().Unix(), existingID)
	}
	id := randomToken(18)
	if err := os.MkdirAll(s.uploadDir(id), 0o700); err != nil {
		writeErr(w, 500, "storage_error", "无法创建上传临时目录")
		return
	}
	now := time.Now().Unix()
	if _, err := s.st.DB.Exec(`INSERT INTO upload_sessions(id, owner_id, scope, file_hash, size, chunk_size, total_chunks, parent_id, name, status, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?,'active',?,?)`,
		id, uid, scope, hash, req.Size, chunkSize, totalChunks, nullableID(req.ParentID), name, now, now); err != nil {
		_ = os.RemoveAll(s.uploadDir(id))
		writeErr(w, 500, "db_error", "创建上传会话失败")
		return
	}
	writeJSON(w, 201, map[string]any{
		"session_id": id, "chunk_size": chunkSize, "total_chunks": totalChunks,
		"uploaded": []int64{}, "resumed": false, "size": req.Size, "name": name, "scope": scope,
	})
}

// PUT /api/upload/{sid}/chunk/{index}
func (s *Server) handleUploadChunk(w http.ResponseWriter, r *http.Request) {
	_, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	idx, err := strconv.ParseInt(r.PathValue("index"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_index", "分块索引无效")
		return
	}
	u, err := s.loadUploadSession(sid, uid)
	if err != nil {
		writeErr(w, 404, "session_not_found", "上传会话不存在")
		return
	}
	if u.Scope == scopeVault {
		if _, ok := s.vaultKeyOrFail(w, r, uid); !ok {
			return
		}
	}
	if u.Status != "active" {
		writeErr(w, 409, "session_closed", "上传会话已结束")
		return
	}
	if idx < 0 || idx >= u.TotalChunks {
		writeErr(w, 400, "bad_index", "分块索引超出范围")
		return
	}
	expected := u.ChunkSize
	if idx == u.TotalChunks-1 {
		expected = u.Size - idx*u.ChunkSize
	}
	body := http.MaxBytesReader(w, r.Body, expected+1)
	tmpPath := s.chunkPath(sid, idx) + ".tmp"
	finalPath := s.chunkPath(sid, idx)
	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		writeErr(w, 500, "storage_error", "无法写入分块")
		return
	}
	n, copyErr := io.Copy(out, body)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if strings.Contains(strings.ToLower(copyErrOr(copyErr, closeErr).Error()), "request body too large") {
			writeErr(w, 400, "chunk_too_large", "分块大小超出预期")
			return
		}
		writeErr(w, 400, "upload_interrupted", "分块上传中断")
		return
	}
	if n != expected {
		_ = os.Remove(tmpPath)
		writeErr(w, 400, "chunk_size_mismatch", fmt.Sprintf("分块大小不正确：收到 %d 字节，期望 %d 字节", n, expected))
		return
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		writeErr(w, 500, "storage_error", "保存分块失败")
		return
	}
	now := time.Now().Unix()
	if _, err := s.st.DB.Exec(`INSERT INTO upload_chunks(session_id, idx, size, uploaded_at) VALUES(?,?,?,?) ON CONFLICT(session_id, idx) DO UPDATE SET size=excluded.size, uploaded_at=excluded.uploaded_at`, sid, idx, n, now); err != nil {
		writeErr(w, 500, "db_error", "记录分块失败")
		return
	}
	_, _ = s.st.DB.Exec(`UPDATE upload_sessions SET updated_at=? WHERE id=?`, now, sid)
	s.m.UploadRequest()
	s.m.AddUploadBytes(n)
	writeJSON(w, 200, map[string]any{"ok": true, "index": idx, "size": n})
}

func copyErrOr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// GET /api/upload/{sid}/chunk/{index} — used before a retry to see whether the chunk landed.
func (s *Server) handleUploadChunkStatus(w http.ResponseWriter, r *http.Request) {
	_, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	idx, err := strconv.ParseInt(r.PathValue("index"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_index", "分块索引无效")
		return
	}
	u, err := s.loadUploadSession(sid, uid)
	if err != nil {
		writeErr(w, 404, "session_not_found", "上传会话不存在")
		return
	}
	if idx < 0 || idx >= u.TotalChunks {
		writeErr(w, 400, "bad_index", "分块索引超出范围")
		return
	}
	var size int64
	err = s.st.DB.QueryRow(`SELECT size FROM upload_chunks WHERE session_id=? AND idx=?`, sid, idx).Scan(&size)
	onDisk := false
	if err == nil {
		if st, serr := os.Stat(s.chunkPath(sid, idx)); serr == nil && st.Size() == size {
			onDisk = true
		}
	}
	writeJSON(w, 200, map[string]any{"uploaded": onDisk, "index": idx, "size": size})
}

// POST /api/upload/{sid}/complete — merge chunks, verify hash, create metadata.
func (s *Server) handleUploadComplete(w http.ResponseWriter, r *http.Request) {
	_, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	var req struct {
		Hash     string `json:"hash"`
		FileHash string `json:"file_hash"`
		Name     string `json:"name"`
		ParentID *int64 `json:"parent_id"`
	}
	_ = decodeJSON(r, &req) // optional body
	u, err := s.loadUploadSession(sid, uid)
	if err != nil {
		writeErr(w, 404, "session_not_found", "上传会话不存在")
		return
	}
	var vaultKey []byte
	if u.Scope == scopeVault {
		vaultKey, ok = s.vaultKeyOrFail(w, r, uid)
		if !ok {
			return
		}
	}
	if u.Status == "completed" && u.FileID != nil {
		f, err := s.loadFile(s.st.DB, *u.FileID, uid)
		if err != nil {
			writeErr(w, 409, "already_completed", "上传已完成，但目标文件已被删除")
			return
		}
		writeJSON(w, 200, map[string]any{"file": f, "already_completed": true})
		return
	}
	if u.Status != "active" {
		writeErr(w, 409, "session_closed", "上传会话已关闭")
		return
	}
	if req.Name != "" {
		if n := sanitizeName(req.Name); n != "" {
			u.Name = n
		}
	}
	if req.ParentID != nil {
		u.ParentID = req.ParentID
	}
	declared := u.FileHash
	if h := strings.ToLower(strings.TrimSpace(req.Hash)); h != "" {
		declared = h
	} else if h := strings.ToLower(strings.TrimSpace(req.FileHash)); h != "" {
		declared = h
	}
	if declared != u.FileHash {
		writeErr(w, 400, "hash_mismatch_request", "提交的哈希与上传会话不一致")
		return
	}

	uploaded, _ := s.uploadedIndices(sid)
	have := make(map[int64]bool, len(uploaded))
	for _, i := range uploaded {
		have[i] = true
	}
	missing := []int64{}
	for i := int64(0); i < u.TotalChunks; i++ {
		if !have[i] {
			missing = append(missing, i)
			continue
		}
		st, serr := os.Stat(s.chunkPath(sid, i))
		expected := u.ChunkSize
		if i == u.TotalChunks-1 {
			expected = u.Size - i*u.ChunkSize
		}
		if serr != nil || st.Size() != expected {
			missing = append(missing, i)
		}
	}
	if len(missing) > 0 {
		writeJSON(w, 409, map[string]any{"error": "missing_chunks", "message": "仍有分块未上传", "missing": missing})
		return
	}

	mergePath := filepath.Join(s.uploadDir(sid), "merge.tmp")
	_ = os.Remove(mergePath)
	actualHash, mergeErr := s.mergeChunks(u, mergePath, vaultKey)
	if mergeErr != nil {
		_ = os.Remove(mergePath)
		s.log.Printf("merge failed for session %s: %v", sid, mergeErr)
		writeErr(w, 500, "merge_failed", "分块合并失败："+mergeErr.Error())
		return
	}
	if actualHash != declared {
		_ = os.Remove(mergePath)
		s.log.Printf("hash mismatch for session %s: declared=%s actual=%s", sid, declared, actualHash)
		writeJSON(w, 422, map[string]any{"error": "hash_mismatch", "message": "合并后文件哈希与声明不一致", "actual_hash": actualHash, "declared_hash": declared})
		return
	}

	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	// Re-check session state in case of concurrent completes.
	cur, err := s.loadUploadSession(sid, uid)
	if err != nil {
		writeErr(w, 404, "session_not_found", "上传会话不存在")
		return
	}
	if cur.Status == "completed" && cur.FileID != nil {
		_ = os.Remove(mergePath)
		f, _ := s.loadFile(s.st.DB, *cur.FileID, uid)
		writeJSON(w, 200, map[string]any{"file": f, "already_completed": true})
		return
	}
	if cur.Status != "active" {
		_ = os.Remove(mergePath)
		writeErr(w, 409, "session_closed", "上传会话已关闭")
		return
	}
	if err := s.resolveParent(s.st.DB, uid, u.Scope, u.ParentID); err != nil {
		u.ParentID = nil
	}
	if sanitizeName(u.Name) == "" {
		u.Name = "未命名文件"
	}
	now := time.Now().Unix()
	tx, err := s.st.DB.Begin()
	if err != nil {
		_ = os.Remove(mergePath)
		writeErr(w, 500, "db_error", "保存文件失败")
		return
	}
	committed := false
	var movedTo string
	var insertedNewBlob bool
	defer func() {
		if !committed {
			_ = tx.Rollback()
			_ = os.Remove(mergePath)
			if movedTo != "" && insertedNewBlob {
				_ = os.Remove(s.absStorage(movedTo))
			}
		}
	}()

	var blobPath string
	var blobRefs int64
	blobErr := tx.QueryRow(`SELECT storage_path, ref_count FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, u.Scope, actualHash).Scan(&blobPath, &blobRefs)
	if blobErr == nil {
		// Dedup: reuse existing blob. If its physical file went missing, place the merged file there.
		if _, statErr := os.Stat(s.absStorage(blobPath)); statErr != nil {
			if err := os.MkdirAll(filepath.Dir(s.absStorage(blobPath)), 0o755); err != nil {
				writeErr(w, 500, "storage_error", "写入存储失败")
				return
			}
			if err := moveFileSafe(mergePath, s.absStorage(blobPath)); err != nil {
				writeErr(w, 500, "storage_error", "写入存储失败")
				return
			}
			movedTo = blobPath
		}
		if _, err := tx.Exec(`UPDATE blobs SET ref_count=ref_count+1, size=? WHERE owner_id=? AND scope=? AND sha256=?`, u.Size, uid, u.Scope, actualHash); err != nil {
			writeErr(w, 500, "db_error", "保存文件失败")
			return
		}
	} else {
		rel, err := s.physicalRelForNew(uid, u.Scope, u.ParentID, u.Name)
		if err != nil {
			writeErr(w, 500, "storage_error", "无法确定存储位置")
			return
		}
		abs := s.absStorage(rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			writeErr(w, 500, "storage_error", "创建目录失败")
			return
		}
		if err := moveFileSafe(mergePath, abs); err != nil {
			writeErr(w, 500, "storage_error", "写入存储失败")
			return
		}
		movedTo = rel
		insertedNewBlob = true
		blobPath = rel
		if _, err := tx.Exec(`INSERT INTO blobs(owner_id, scope, sha256, size, ref_count, storage_path, encrypted, created_at) VALUES(?,?,?,?,1,?,?,?)`,
			uid, u.Scope, actualHash, u.Size, rel, boolInt(u.Scope == scopeVault), now); err != nil {
			writeErr(w, 500, "db_error", "保存文件元数据失败")
			return
		}
	}
	name, err := s.uniqueName(tx, uid, u.Scope, u.ParentID, u.Name, 0)
	if err != nil {
		writeErr(w, 500, "db_error", "保存文件失败")
		return
	}
	res, err := tx.Exec(`INSERT INTO files(owner_id, scope, parent_id, name, is_dir, size, mime, sha256, blob_id, storage_path, created_at, updated_at) VALUES(?,?,?,?,0,?,?,?,?,?,?,?)`,
		uid, u.Scope, nullableID(u.ParentID), name, u.Size, detectMime(name), actualHash, actualHash, blobPath, now, now)
	if err != nil {
		writeErr(w, 500, "db_error", "保存文件元数据失败")
		return
	}
	fileID, _ := res.LastInsertId()
	if _, err := tx.Exec(`UPDATE upload_sessions SET status='completed', file_id=?, name=?, parent_id=?, updated_at=? WHERE id=?`, fileID, name, nullableID(u.ParentID), now, sid); err != nil {
		writeErr(w, 500, "db_error", "更新上传状态失败")
		return
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, 500, "db_error", "保存文件失败")
		return
	}
	committed = true
	_ = os.RemoveAll(s.uploadDir(sid))
	_, _ = s.st.DB.Exec(`DELETE FROM upload_chunks WHERE session_id=?`, sid)
	f, _ := s.loadFile(s.st.DB, fileID, uid)
	s.log.Printf("upload completed: user=%d scope=%s name=%q size=%d sha=%s", uid, u.Scope, name, u.Size, actualHash[:12])
	writeJSON(w, 201, map[string]any{"file": f, "sha256": actualHash})
}

// mergeChunks concatenates chunks in order, hashing plaintext. For vault scope it encrypts while merging.
func (s *Server) mergeChunks(u *uploadSession, dst string, vaultKey []byte) (string, error) {
	// normal scope: stream chunks straight into dst + hasher
	if u.Scope != scopeVault {
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return "", err
		}
		h := sha256.New()
		mw := io.MultiWriter(out, h)
		for i := int64(0); i < u.TotalChunks; i++ {
			in, err := os.Open(s.chunkPath(u.ID, i))
			if err != nil {
				out.Close()
				return "", fmt.Errorf("open chunk %d: %w", i, err)
			}
			_, err = io.Copy(mw, in)
			in.Close()
			if err != nil {
				out.Close()
				return "", fmt.Errorf("copy chunk %d: %w", i, err)
			}
		}
		if err := out.Sync(); err != nil {
			out.Close()
			return "", err
		}
		if err := out.Close(); err != nil {
			return "", err
		}
		return hex.EncodeToString(h.Sum(nil)), nil
	}
	// vault scope: hash plaintext through a pipe while encrypting to dst.
	key := vaultKey
	if len(key) == 0 {
		return "", errors.New("vault key unavailable")
	}
	pr, pw := io.Pipe()
	go func() {
		for i := int64(0); i < u.TotalChunks; i++ {
			in, err := os.Open(s.chunkPath(u.ID, i))
			if err != nil {
				_ = pw.CloseWithError(fmt.Errorf("open chunk %d: %w", i, err))
				return
			}
			_, err = io.Copy(pw, in)
			in.Close()
			if err != nil {
				_ = pw.CloseWithError(fmt.Errorf("copy chunk %d: %w", i, err))
				return
			}
		}
		_ = pw.Close()
	}()
	h := sha256.New()
	tr := io.TeeReader(pr, h)
	plainSize, err := encryptReaderToFile(tr, dst, key)
	_ = pr.Close()
	if err != nil {
		return "", err
	}
	if plainSize != u.Size {
		return "", fmt.Errorf("merged size %d does not match declared size %d", plainSize, u.Size)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// DELETE /api/upload/{sid} — cancel an unfinished session.
func (s *Server) handleUploadAbort(w http.ResponseWriter, r *http.Request) {
	_, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	sid := r.PathValue("sid")
	u, err := s.loadUploadSession(sid, uid)
	if err != nil {
		writeErr(w, 404, "session_not_found", "上传会话不存在")
		return
	}
	if u.Scope == scopeVault && !s.vaultUnlockedForRequest(r, uid) {
		// Allow cancelling an unfinished session even if the vault locked again.
		if u.Status == "completed" {
			writeErr(w, 423, "vault_locked", "加密空间已锁定")
			return
		}
	}
	if u.Status == "active" {
		_, _ = s.st.DB.Exec(`UPDATE upload_sessions SET status='aborted', updated_at=? WHERE id=?`, time.Now().Unix(), sid)
		_, _ = s.st.DB.Exec(`DELETE FROM upload_chunks WHERE session_id=?`, sid)
		_ = os.RemoveAll(s.uploadDir(sid))
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// cleanupStaleUploads aborts sessions untouched for more than 24 hours.
func (s *Server) cleanupStaleUploads() {
	cutoff := time.Now().Add(-24 * time.Hour).Unix()
	rows, err := s.st.DB.Query(`SELECT id FROM upload_sessions WHERE status='active' AND updated_at < ?`, cutoff)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		_, _ = s.st.DB.Exec(`UPDATE upload_sessions SET status='aborted' WHERE id=? AND status='active'`, id)
		_, _ = s.st.DB.Exec(`DELETE FROM upload_chunks WHERE session_id=?`, id)
		_ = os.RemoveAll(s.uploadDir(id))
	}
}

// diagnostic helper used by the manager status endpoint
func sortedInt64(in []int64) []int64 {
	out := append([]int64(nil), in...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
