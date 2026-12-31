package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/net/webdav"
)

// WebDAV is an independent listener that exposes only each user's normal (non-vault) files.
// Basic auth uses the same username + login token as the web UI. Requests are mapped onto DB
// metadata so that WebDAV sees the same logical tree as the app (renames/moves, shares, dedup).

type webdavInfo struct {
	name    string
	size    int64
	modTime time.Time
	isDir   bool
}

func (i webdavInfo) Name() string       { return i.name }
func (i webdavInfo) Size() int64        { return i.size }
func (i webdavInfo) Mode() os.FileMode  { if i.isDir { return os.ModeDir | 0o755 }; return 0o644 }
func (i webdavInfo) ModTime() time.Time { return i.modTime }
func (i webdavInfo) IsDir() bool        { return i.isDir }
func (i webdavInfo) Sys() any           { return nil }

func fileRowInfo(f *FileRow) webdavInfo {
	name := f.Name
	return webdavInfo{name: name, size: f.Size, modTime: time.Unix(f.UpdatedAt, 0), isDir: f.IsDir}
}

type davUserFS struct {
	s        *Server
	uid      int64
	username string
}

func splitDavPath(name string) []string {
	clean := path.Clean("/" + strings.ReplaceAll(name, "\\", "/"))
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || clean == "." {
		return nil
	}
	return strings.Split(clean, "/")
}

func (f *davUserFS) child(parentID *int64, name string) (*FileRow, error) {
	cond, args := parentCond(parentID)
	q := `SELECT ` + fileCols + ` FROM files WHERE owner_id=? AND scope='normal' AND trashed=0 AND name=? AND ` + cond + ` ORDER BY id LIMIT 1`
	all := append([]any{f.uid, name}, args...)
	row, err := scanFile(f.s.st.DB.QueryRow(q, all...))
	if err != nil {
		return nil, os.ErrNotExist
	}
	return row, nil
}

// resolve walks path components in the user's normal tree. Returns (nil, true, nil) for root.
func (f *davUserFS) resolve(comps []string) (*FileRow, bool, error) {
	if len(comps) == 0 {
		return nil, true, nil
	}
	var parentID *int64
	var cur *FileRow
	for i, comp := range comps {
		if comp == "" || comp == "." || comp == ".." {
			return nil, false, os.ErrNotExist
		}
		if i > 0 && (cur == nil || !cur.IsDir) {
			return nil, false, os.ErrNotExist
		}
		row, err := f.child(parentID, comp)
		if err != nil {
			return nil, false, os.ErrNotExist
		}
		// Folders protected by an access password cannot be traversed over WebDAV.
		if row.IsDir && row.AccessHash != "" {
			return nil, false, os.ErrPermission
		}
		cur = row
		id := row.ID
		parentID = &id
	}
	return cur, false, nil
}

func (f *davUserFS) resolveParent(comps []string) (*int64, string, error) {
	if len(comps) == 0 {
		return nil, "", os.ErrInvalid
	}
	parentComps := comps[:len(comps)-1]
	if len(parentComps) == 0 {
		return nil, comps[len(comps)-1], nil
	}
	p, isRoot, err := f.resolve(parentComps)
	if err != nil || isRoot || p == nil || !p.IsDir {
		return nil, "", os.ErrNotExist
	}
	id := p.ID
	return &id, comps[len(comps)-1], nil
}

func (f *davUserFS) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	comps := splitDavPath(name)
	parentID, base, err := f.resolveParent(comps)
	if err != nil {
		return err
	}
	if sanitizeName(base) == "" || sanitizeName(base) != base {
		return os.ErrInvalid
	}
	f.s.storageMu.Lock()
	defer f.s.storageMu.Unlock()
	if _, err := f.child(parentID, base); err == nil {
		return os.ErrExist
	}
	now := time.Now().Unix()
	_, err = f.s.st.DB.Exec(`INSERT INTO files(owner_id, scope, parent_id, name, is_dir, mime, created_at, updated_at) VALUES(?, 'normal', ?, ?, 1, 'inode/directory', ?, ?)`,
		f.uid, nullableID(parentID), base, now, now)
	return err
}

func (f *davUserFS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	comps := splitDavPath(name)
	row, isRoot, err := f.resolve(comps)
	if err != nil {
		return nil, err
	}
	if isRoot {
		return webdavInfo{name: "/", modTime: time.Now(), isDir: true}, nil
	}
	return fileRowInfo(row), nil
}

func (f *davUserFS) RemoveAll(ctx context.Context, name string) error {
	comps := splitDavPath(name)
	row, isRoot, err := f.resolve(comps)
	if err != nil {
		return err
	}
	if isRoot {
		return os.ErrPermission
	}
	f.s.storageMu.Lock()
	defer f.s.storageMu.Unlock()
	return f.s.deletePermanentLocked(f.uid, row)
}

func (f *davUserFS) Rename(ctx context.Context, oldName, newName string) error {
	oldComps := splitDavPath(oldName)
	newComps := splitDavPath(newName)
	row, isRoot, err := f.resolve(oldComps)
	if err != nil {
		return err
	}
	if isRoot {
		return os.ErrPermission
	}
	newParentID, newBase, err := f.resolveParent(newComps)
	if err != nil {
		return err
	}
	if sanitizeName(newBase) == "" || sanitizeName(newBase) != newBase {
		return os.ErrInvalid
	}
	// Prevent moving a folder into itself/descendant.
	if row.IsDir && newParentID != nil {
		cur := newParentID
		for i := 0; cur != nil && i < 128; i++ {
			if *cur == row.ID {
				return errors.New("cannot move a folder into itself")
			}
			p, perr := f.s.loadFile(f.s.st.DB, *cur, f.uid)
			if perr != nil {
				break
			}
			cur = p.ParentID
		}
	}
	f.s.storageMu.Lock()
	defer f.s.storageMu.Unlock()
	// Destination must not already exist.
	if existing, err := f.child(newParentID, newBase); err == nil && existing.ID != row.ID {
		return os.ErrExist
	}
	if row.ParentID != nil && newParentID != nil && *row.ParentID == *newParentID && row.Name == newBase {
		return nil
	}
	_, err = f.s.st.DB.Exec(`UPDATE files SET parent_id=?, name=?, updated_at=? WHERE id=? AND owner_id=?`, nullableID(newParentID), newBase, time.Now().Unix(), row.ID, f.uid)
	return err
}

type davWriteState struct {
	tmpPath   string
	name      string
	parentID  *int64
	replaceID int64
	hasher    hash.Hash
	size      int64
}

type davHandle struct {
	fs      *davUserFS
	info    webdavInfo
	file    *os.File
	entries []os.FileInfo
	pos     int
	write   *davWriteState
	closed  bool
}

func (h *davHandle) Read(p []byte) (int, error) {
	if h.file == nil {
		return 0, io.EOF
	}
	return h.file.Read(p)
}

func (h *davHandle) Write(p []byte) (int, error) {
	if h.write == nil || h.file == nil {
		return 0, os.ErrPermission
	}
	n, err := h.file.Write(p)
	if n > 0 {
		h.write.hasher.Write(p[:n])
		h.write.size += int64(n)
		h.info.size = h.write.size
	}
	return n, err
}

func (h *davHandle) Seek(offset int64, whence int) (int64, error) {
	if h.file == nil {
		return 0, os.ErrInvalid
	}
	return h.file.Seek(offset, whence)
}

func (h *davHandle) Readdir(count int) ([]os.FileInfo, error) {
	if h.entries == nil {
		return nil, os.ErrInvalid
	}
	if count <= 0 {
		out := h.entries[h.pos:]
		h.pos = len(h.entries)
		return out, nil
	}
	if h.pos >= len(h.entries) {
		return nil, io.EOF
	}
	end := h.pos + count
	if end > len(h.entries) {
		end = len(h.entries)
	}
	out := h.entries[h.pos:end]
	h.pos = end
	return out, nil
}

func (h *davHandle) Stat() (os.FileInfo, error) { return h.info, nil }

func (h *davHandle) Close() error {
	if h.closed {
		return nil
	}
	h.closed = true
	if h.write == nil {
		if h.file != nil {
			return h.file.Close()
		}
		return nil
	}
	// Write handle: flush, close, then commit metadata atomically.
	if h.file != nil {
		_ = h.file.Sync()
		_ = h.file.Close()
	}
	err := h.fs.s.commitDavWrite(h.fs.uid, h.write)
	_ = os.Remove(h.write.tmpPath)
	return err
}

func (f *davUserFS) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	comps := splitDavPath(name)
	row, isRoot, rerr := f.resolve(comps)
	writeMode := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0
	if writeMode {
		if isRoot || (row != nil && row.IsDir) {
			return nil, os.ErrInvalid
		}
		parentID, base, err := f.resolveParent(comps)
		if err != nil {
			return nil, err
		}
		if sanitizeName(base) == "" || sanitizeName(base) != base {
			return nil, os.ErrInvalid
		}
		tmpDir := filepath.Join(f.s.cfg.DataDir, "tmp")
		_ = os.MkdirAll(tmpDir, 0o755)
		tmp, err := os.CreateTemp(tmpDir, "dav-*.part")
		if err != nil {
			return nil, err
		}
		ws := &davWriteState{tmpPath: tmp.Name(), name: base, parentID: parentID, hasher: sha256.New()}
		if row != nil && !row.IsDir && row.Scope == scopeNormal {
			ws.replaceID = row.ID
		}
		return &davHandle{
			fs: f, file: tmp, write: ws,
			info: webdavInfo{name: base, modTime: time.Now(), isDir: false},
		}, nil
	}
	if rerr != nil {
		return nil, rerr
	}
	if isRoot {
		children, err := f.s.listChildren(f.s.st.DB, f.uid, scopeNormal, nil, false)
		if err != nil {
			return nil, err
		}
		entries := make([]os.FileInfo, 0, len(children))
		for _, c := range children {
			entries = append(entries, fileRowInfo(c))
		}
		return &davHandle{fs: f, info: webdavInfo{name: "/", modTime: time.Now(), isDir: true}, entries: entries}, nil
	}
	if row.IsDir {
		children, err := f.s.listChildren(f.s.st.DB, f.uid, scopeNormal, &row.ID, false)
		if err != nil {
			return nil, err
		}
		entries := make([]os.FileInfo, 0, len(children))
		for _, c := range children {
			entries = append(entries, fileRowInfo(c))
		}
		return &davHandle{fs: f, info: fileRowInfo(row), entries: entries}, nil
	}
	abs, err := f.s.safeStorage(row.StoragePath)
	if err != nil {
		return nil, os.ErrNotExist
	}
	file, err := os.Open(abs)
	if err != nil {
		return nil, os.ErrNotExist
	}
	return &davHandle{fs: f, file: file, info: fileRowInfo(row)}, nil
}

// commitDavWrite stores the temporary upload as a blob and updates/creates file metadata.
func (s *Server) commitDavWrite(uid int64, ws *davWriteState) error {
	hashHex := hex.EncodeToString(ws.hasher.Sum(nil))
	size := ws.size
	now := time.Now().Unix()

	s.storageMu.Lock()
	defer s.storageMu.Unlock()

	// Parent must still exist and be an active folder.
	if ws.parentID != nil {
		p, err := s.loadFile(s.st.DB, *ws.parentID, uid)
		if err != nil || !p.IsDir || p.Trashed || p.Scope != scopeNormal {
			return os.ErrNotExist
		}
	}

	tx, err := s.st.DB.Begin()
	if err != nil {
		return err
	}
	committed := false
	var newRel string
	var movedTmp bool
	var oldPathToRemove string
	defer func() {
		if !committed {
			_ = tx.Rollback()
			if movedTmp && newRel != "" {
				_ = os.Remove(s.absStorage(newRel))
			}
		}
	}()

	var blobPath string
	blobErr := tx.QueryRow(`SELECT storage_path FROM blobs WHERE owner_id=? AND scope='normal' AND sha256=?`, uid, hashHex).Scan(&blobPath)
	if blobErr == nil {
		if _, statErr := os.Stat(s.absStorage(blobPath)); statErr != nil {
			if err := os.MkdirAll(filepath.Dir(s.absStorage(blobPath)), 0o755); err != nil {
				return err
			}
			if err := moveFileSafe(ws.tmpPath, s.absStorage(blobPath)); err != nil {
				return err
			}
			movedTmp = true
		}
	} else {
		rel, err := s.physicalRelForNew(uid, scopeNormal, ws.parentID, ws.name)
		if err != nil {
			return err
		}
		abs := s.absStorage(rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return err
		}
		if err := moveFileSafe(ws.tmpPath, abs); err != nil {
			return err
		}
		newRel = rel
		movedTmp = true
		blobPath = rel
		if _, err := tx.Exec(`INSERT INTO blobs(owner_id, scope, sha256, size, ref_count, storage_path, encrypted, created_at) VALUES(?, 'normal', ?, ?, 0, ?, 0, ?)`, uid, hashHex, size, rel, now); err != nil {
			return err
		}
	}

	replaced := false
	oldHash := ""
	if ws.replaceID > 0 {
		old, err := s.loadFile(tx, ws.replaceID, uid)
		if err == nil && !old.IsDir && !old.Trashed && old.Scope == scopeNormal {
			oldHash = old.BlobID
			if _, err := tx.Exec(`UPDATE files SET blob_id=?, sha256=?, storage_path=?, size=?, mime=?, updated_at=? WHERE id=? AND owner_id=?`, hashHex, hashHex, blobPath, size, detectMime(ws.name), now, old.ID, uid); err != nil {
				return err
			}
			replaced = true
		}
	}
	if !replaced {
		name, err := s.uniqueName(tx, uid, scopeNormal, ws.parentID, ws.name, 0)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO files(owner_id, scope, parent_id, name, is_dir, size, mime, sha256, blob_id, storage_path, created_at, updated_at) VALUES(?, 'normal', ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`,
			uid, nullableID(ws.parentID), name, size, detectMime(name), hashHex, hashHex, blobPath, now, now); err != nil {
			return err
		}
	}
	// Recompute ref counts for the new blob and (if replaced by different content) the old blob.
	var newCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope='normal' AND blob_id=?`, uid, hashHex).Scan(&newCount); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE blobs SET ref_count=? WHERE owner_id=? AND scope='normal' AND sha256=?`, newCount, uid, hashHex); err != nil {
		return err
	}
	if replaced && oldHash != "" && oldHash != hashHex {
		var oldCount int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope='normal' AND blob_id=?`, uid, oldHash).Scan(&oldCount); err != nil {
			return err
		}
		if oldCount == 0 {
			_ = tx.QueryRow(`SELECT storage_path FROM blobs WHERE owner_id=? AND scope='normal' AND sha256=?`, uid, oldHash).Scan(&oldPathToRemove)
			if _, err := tx.Exec(`DELETE FROM blobs WHERE owner_id=? AND scope='normal' AND sha256=?`, uid, oldHash); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(`UPDATE blobs SET ref_count=? WHERE owner_id=? AND scope='normal' AND sha256=?`, oldCount, uid, oldHash); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	if oldPathToRemove != "" && oldPathToRemove != blobPath {
		_ = os.Remove(s.absStorage(oldPathToRemove))
	}
	return nil
}

// webdavHandler wraps the metadata filesystem with Basic auth and per-user lock systems.
func (s *Server) webdavHandler() http.Handler {
	var mu sync.Mutex
	locks := make(map[int64]webdav.LockSystem)
	getLockSystem := func(uid int64) webdav.LockSystem {
		mu.Lock()
		defer mu.Unlock()
		ls, ok := locks[uid]
		if !ok {
			ls = webdav.NewMemLS()
			locks[uid] = ls
		}
		return ls
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		username, token, ok := r.BasicAuth()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="Firefly WebDAV", charset="UTF-8"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		var uid int64
		var hash, name string
		err := s.st.DB.QueryRow(`SELECT id, username, token_hash FROM users WHERE username=?`, username).Scan(&uid, &name, &hash)
		if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(token)) != nil {
			time.Sleep(200 * time.Millisecond)
			w.Header().Set("WWW-Authenticate", `Basic realm="Firefly WebDAV", charset="UTF-8"`)
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
			return
		}
		fs := &davUserFS{s: s, uid: uid, username: name}
		h := &webdav.Handler{
			Prefix:     "/",
			FileSystem: fs,
			LockSystem: getLockSystem(uid),
		}
		h.ServeHTTP(w, r)
	})
}
