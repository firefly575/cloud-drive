package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

type importNode struct {
	parentID *int64
	name     string
	isDir    bool
	relPath  string
	isRef    bool
}

// handleImportLocal imports files that were placed directly into the user's
// storage directory on disk (outside the web UI / WebDAV) into the SQLite
// metadata. Firefly is metadata-driven: files on disk are only visible after
// they are registered in the files/blobs tables.
//
// The scan is idempotent: both directory and file rows are matched by their
// full logical path (derived from parent_id + name) as well as storage_path,
// so repeated scans never create duplicate directories.
func (s *Server) handleImportLocal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "仅支持 POST")
		return
	}
	_, uid, username, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if !validUsername(username) {
		writeErr(w, 400, "bad_username", "用户名无效")
		return
	}
	root, err := s.safeStorage(username)
	if err != nil {
		writeErr(w, 500, "storage_error", "无法定位用户目录")
		return
	}
	if _, err := osStat(root); os.IsNotExist(err) {
		writeJSON(w, 200, map[string]any{"imported_files": 0, "imported_dirs": 0, "skipped": 0})
		return
	}

	// Prune metadata rows whose physical files/folders vanished BEFORE loading
	// the index below. Files/folders moved directly on disk would otherwise
	// leave stale rows behind at the old location; the walk would then either
	// skip the moved files or rewrite the stale rows while also creating brand
	// new folder/file rows for the same physical entries (duplicate listings).
	preFiles, preDirs, _ := s.pruneMissingNormal(uid, username)

	// Load all existing normal-scope rows. Physical paths (storage_path) and
	// logical paths are indexed separately: disk entries are matched against
	// rows by physical path only, while virtual folders (empty storage_path)
	// are recognized by their logical path.
	rows, err := s.st.DB.Query(`SELECT id, parent_id, name, is_dir, storage_path, is_ref FROM files WHERE owner_id=? AND scope='normal' AND trashed=0`, uid)
	if err != nil {
		writeErr(w, 500, "db_error", "读取文件元数据失败")
		return
	}
	nodes := map[int64]importNode{}
	for rows.Next() {
		var id int64
		var parent sql.NullInt64
		var name, storagePath string
		var isDir, isRef int
		if rows.Scan(&id, &parent, &name, &isDir, &storagePath, &isRef) != nil {
			continue
		}
		var pid *int64
		if parent.Valid {
			v := parent.Int64
			pid = &v
		}
		nodes[id] = importNode{parentID: pid, name: name, isDir: isDir != 0, relPath: storagePath, isRef: isRef != 0}
	}
	_ = rows.Close()

	var logicalPath func(id int64, depth int) string
	logicalPath = func(id int64, depth int) string {
		n, ok := nodes[id]
		if !ok || depth > 64 {
			return username
		}
		prefix := username
		if n.parentID != nil {
			prefix = logicalPath(*n.parentID, depth+1)
		}
		return prefix + "/" + n.name
	}
	logicalOf := func(parentID *int64, name string) string {
		prefix := username
		if parentID != nil {
			prefix = logicalPath(*parentID, 0)
		}
		return prefix + "/" + name
	}
	dirByPhysical := map[string]int64{}
	dirByLogical := map[string]int64{}
	fileByPhysical := map[string]int64{}
	for id, n := range nodes {
		if n.isDir {
			dirByLogical[logicalPath(id, 0)] = id
			if n.relPath != "" && !n.isRef {
				dirByPhysical[n.relPath] = id
			}
		} else if n.relPath != "" && !n.isRef {
			// Only rows that own a physical file anchor that path. Metadata
			// references (copies / instant uploads) share another row's path
			// and must not make the scan believe the path was already imported.
			fileByPhysical[n.relPath] = id
		}
	}

	var importedFiles, importedDirs, dedupedFiles, skipped int
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		relAbs, err := filepath.Rel(s.cfg.StorageRoot, p)
		if err != nil {
			return nil
		}
		rel := filepath.ToSlash(relAbs)
		if rel == username || rel == "" || strings.HasPrefix(rel, "../") {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".part") || d.Type()&os.ModeSymlink != 0 {
			skipped++
			return nil
		}
		if d.IsDir() {
			if _, seen := dirByPhysical[rel]; seen {
				return nil
			}
		} else if _, seen := fileByPhysical[rel]; seen {
			return nil
		}
		parentRel := path.Dir(rel)
		var parentID *int64
		if parentRel != username && parentRel != "." {
			id, ok := dirByPhysical[parentRel]
			if !ok {
				id, ok = dirByLogical[parentRel]
			}
			if !ok {
				skipped++
				return nil
			}
			v := id
			parentID = &v
		}
		if err := s.resolveParent(s.st.DB, uid, scopeNormal, parentID); err != nil {
			parentID = nil
		}
		now := time.Now().Unix()
		if d.IsDir() {
			// A virtual folder row at this exact logical path (e.g. one created
			// in the UI whose physical directory now exists on disk) is bound to
			// the physical folder instead of creating a duplicate row.
			if id, ok := dirByLogical[rel]; ok {
				if n, okn := nodes[id]; okn && n.relPath == "" {
					if _, err := s.st.DB.Exec(`UPDATE files SET storage_path=?, updated_at=? WHERE id=? AND owner_id=? AND storage_path=''`, rel, now, id, uid); err == nil {
						dirByPhysical[rel] = id
						n.relPath = rel
						nodes[id] = n
						return nil
					}
				}
			}
			res, err := s.st.DB.Exec(`INSERT INTO files(owner_id,scope,parent_id,name,is_dir,storage_path,created_at,updated_at) VALUES(?,?,?,?,1,?,?,?)`,
				uid, scopeNormal, nullableID(parentID), name, rel, now, now)
			if err != nil {
				skipped++
				return nil
			}
			id, _ := res.LastInsertId()
			dirByPhysical[rel] = id
			dirByLogical[logicalOf(parentID, name)] = id
			nodes[id] = importNode{parentID: parentID, name: name, isDir: true, relPath: rel}
			importedDirs++
			return nil
		}

		f, err := os.Open(p)
		if err != nil {
			skipped++
			return nil
		}
		h := sha256.New()
		size, err := io.Copy(h, f)
		_ = f.Close()
		if err != nil {
			skipped++
			return nil
		}
		sha := hex.EncodeToString(h.Sum(nil))

		tx, err := s.st.DB.Begin()
		if err != nil {
			skipped++
			return nil
		}
		committed := false
		dedupSkipped := false
		newRowID := int64(0)
		func() {
			defer func() { _ = tx.Rollback() }()
			var blobSize int64
			var blobPath string
			err := tx.QueryRow(`SELECT size, storage_path FROM blobs WHERE owner_id=? AND scope=? AND sha256=? AND ref_count>0`, uid, scopeNormal, sha).Scan(&blobSize, &blobPath)
			if err == nil && blobSize == size && blobPath != "" {
				if blobPath != rel {
					// Same content already exists at another (canonical) location.
					// If the canonical copy is intact this scanned file is a pure
					// duplicate: leave both the file and the metadata untouched —
					// never create another row (that is what produced duplicates
					// on every scan) and never delete the user's file.
					if fi, serr := os.Stat(s.absStorage(blobPath)); serr == nil && !fi.IsDir() && fi.Size() == size {
						dedupSkipped = true
						committed = true
						return
					}
					// The canonical copy is missing: this scanned file becomes the
					// canonical location for every row that shares this blob.
					if _, err = tx.Exec(`UPDATE blobs SET storage_path=?, size=? WHERE owner_id=? AND scope=? AND sha256=?`, rel, size, uid, scopeNormal, sha); err != nil {
						return
					}
					if _, err = tx.Exec(`UPDATE files SET storage_path=? WHERE owner_id=? AND scope=? AND blob_id=?`, rel, uid, scopeNormal, sha); err != nil {
						return
					}
					blobPath = rel
				}
			} else {
				_, err = tx.Exec(`INSERT INTO blobs(owner_id,scope,sha256,size,ref_count,storage_path,encrypted,created_at) VALUES(?,?,?,?,1,?,0,?)
					ON CONFLICT(owner_id,scope,sha256) DO UPDATE SET ref_count=ref_count+1, storage_path=excluded.storage_path`,
					uid, scopeNormal, sha, size, rel, now)
				blobPath = rel
			}
			if err != nil {
				return
			}
			nameResolved, err := s.uniqueName(tx, uid, scopeNormal, parentID, name, 0)
			if err != nil {
				return
			}
			res, err := tx.Exec(`INSERT INTO files(owner_id,scope,parent_id,name,is_dir,size,mime,sha256,blob_id,storage_path,created_at,updated_at) VALUES(?,?,?,?,0,?,?,?,?,?,?,?)`,
				uid, scopeNormal, nullableID(parentID), nameResolved, size, detectMime(nameResolved), sha, sha, blobPath, now, now)
			if err != nil {
				return
			}
			newRowID, _ = res.LastInsertId()
			// Keep ref_count in sync with the real number of rows sharing the blob.
			if _, err = tx.Exec(`UPDATE blobs SET ref_count=(SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND blob_id=?) WHERE owner_id=? AND scope=? AND sha256=?`, uid, scopeNormal, sha, uid, scopeNormal, sha); err != nil {
				return
			}
			if err := tx.Commit(); err == nil {
				committed = true
			}
		}()
		if committed {
			if dedupSkipped {
				dedupedFiles++
			} else {
				if newRowID > 0 {
					fileByPhysical[rel] = newRowID
					nodes[newRowID] = importNode{parentID: parentID, name: name, isDir: false, relPath: rel}
				}
				importedFiles++
			}
		} else {
			skipped++
		}
		return nil
	})
	if walkErr != nil {
		s.log.Printf("import local files failed for user %s: %v", username, walkErr)
		writeErr(w, 500, "import_failed", "扫描导入失败")
		return
	}
	postFiles, postDirs, _ := s.pruneMissingNormal(uid, username)
	removedFiles, removedDirs := preFiles+postFiles, preDirs+postDirs
	msg := fmt.Sprintf("已导入 %d 个文件、%d 个文件夹", importedFiles, importedDirs)
	if dedupedFiles > 0 {
		msg += fmt.Sprintf("，跳过 %d 个内容重复的文件", dedupedFiles)
	}
	if removedFiles+removedDirs > 0 {
		msg += fmt.Sprintf("，清理 %d 个已删除/失效项目", removedFiles+removedDirs)
	}
	writeJSON(w, 200, map[string]any{
		"imported_files": importedFiles,
		"imported_dirs":  importedDirs,
		"deduped_files":  dedupedFiles,
		"removed_files":  removedFiles,
		"removed_dirs":   removedDirs,
		"skipped":        skipped,
		"message":        msg,
	})
}

// handleReconcileLocal removes metadata rows for files/folders that no longer
// exist in the user's storage directory on disk (for example after deleting a
// folder directly on the server). It is a lightweight sync: it never imports
// or hashes files, it only prunes stale entries.
//
// POST /api/system/reconcile
func (s *Server) handleReconcileLocal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "仅支持 POST")
		return
	}
	_, uid, username, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if !validUsername(username) {
		writeErr(w, 400, "bad_username", "用户名无效")
		return
	}
	removedFiles, removedDirs, err := s.pruneMissingNormal(uid, username)
	if err != nil {
		writeErr(w, 500, "db_error", "同步失败")
		return
	}
	if removedFiles+removedDirs > 0 {
		s.log.Printf("reconcile: user=%d removed %d files, %d dirs missing on disk", uid, removedFiles, removedDirs)
	}
	writeJSON(w, 200, map[string]any{
		"removed_files": removedFiles,
		"removed_dirs":  removedDirs,
		"removed":       removedFiles + removedDirs,
	})
}

// pruneMissingNormal deletes normal-scope rows whose physical file/folder no
// longer exists on disk, cascading to descendants of missing folders. Trashed
// rows are left untouched. Blob references/shares are maintained as well.
func (s *Server) pruneMissingNormal(uid int64, username string) (removedFiles, removedDirs int, err error) {
	if !validUsername(username) {
		return 0, 0, nil
	}
	root, err := s.safeStorage(username)
	if err != nil {
		return 0, 0, nil
	}
	// Never prune when the user's storage directory itself is unavailable
	// (for example an external drive that is temporarily disconnected).
	if fi, serr := os.Stat(root); serr != nil || !fi.IsDir() {
		return 0, 0, nil
	}

	rows, err := s.st.DB.Query(`SELECT id, parent_id, name, is_dir, storage_path, blob_id, trashed, is_ref FROM files WHERE owner_id=? AND scope='normal'`, uid)
	if err != nil {
		return 0, 0, err
	}
	var all []pruneRow
	for rows.Next() {
		var r pruneRow
		var parent sql.NullInt64
		var isDir, trashed, isRef int
		if serr := rows.Scan(&r.id, &parent, &r.name, &isDir, &r.storage, &r.blobID, &trashed, &isRef); serr != nil {
			continue
		}
		if parent.Valid {
			v := parent.Int64
			r.parentID = &v
		}
		r.isDir = isDir != 0
		r.trashed = trashed != 0
		r.isRef = isRef != 0
		all = append(all, r)
	}
	_ = rows.Close()
	if len(all) == 0 {
		return 0, 0, nil
	}

	byID := make(map[int64]*pruneRow, len(all))
	children := make(map[int64][]int64)
	for i := range all {
		r := &all[i]
		byID[r.id] = r
		if r.parentID != nil {
			children[*r.parentID] = append(children[*r.parentID], r.id)
		}
	}
	var logical func(id int64, depth int) string
	logical = func(id int64, depth int) string {
		r := byID[id]
		if r == nil || depth > 64 {
			return username
		}
		prefix := username
		if r.parentID != nil {
			prefix = logical(*r.parentID, depth+1)
		}
		return prefix + "/" + r.name
	}

	existsCache := map[string]bool{}
	// pathExists reports whether rel exists on disk with the requested type.
	// known=false means a non-"not exist" error occurred and we must not prune.
	pathExists := func(rel string, wantDir bool) (exists, known bool) {
		rel = strings.TrimPrefix(filepath.ToSlash(rel), "/")
		if rel == "" {
			return true, true
		}
		key := "f:" + rel
		if wantDir {
			key = "d:" + rel
		}
		if v, ok := existsCache[key]; ok {
			return v, true
		}
		abs, jerr := s.safeStorage(rel)
		if jerr != nil {
			existsCache[key] = false
			return false, true
		}
		fi, serr := os.Stat(abs)
		if serr != nil {
			if os.IsNotExist(serr) {
				existsCache[key] = false
				return false, true
			}
			return false, false
		}
		ok := true
		if wantDir && !fi.IsDir() {
			ok = false
		}
		if !wantDir && fi.IsDir() {
			ok = false
		}
		existsCache[key] = ok
		return ok, true
	}

	stale := map[int64]bool{}
	markSubtree := func(rootID int64) {
		queue := []int64{rootID}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			r := byID[id]
			if r == nil || r.trashed {
				continue
			}
			if !stale[id] {
				stale[id] = true
				queue = append(queue, children[id]...)
			}
		}
	}

	for i := range all {
		r := &all[i]
		if r.trashed || r.isRef {
			// Metadata reference rows (instant upload hits / UI copies) have no
			// physical counterpart of their own; they only disappear together
			// with a stale ancestor folder.
			continue
		}
		lp := logical(r.id, 0)
		if r.isDir {
			if r.storage == "" {
				// Virtual folder: keep it only when a physical directory exists
				// at the same logical path (the import walk binds it then).
				if exists, known := pathExists(lp, true); known && !exists {
					markSubtree(r.id)
				}
				continue
			}
			if exists, known := pathExists(r.storage, true); known && !exists {
				markSubtree(r.id)
			}
			continue
		}
		// Physical file row: its logical location must still exist on disk.
		// This also catches old dedup-style ghost rows (left behind by earlier
		// buggy imports) whose tracked storage_path points at a canonical blob
		// that is still alive elsewhere: their own logical file is gone.
		if exists, known := pathExists(lp, false); known && !exists {
			markSubtree(r.id)
		}
	}

	var deleteIDs []int64
	for id := range stale {
		if r := byID[id]; r != nil && !r.trashed {
			deleteIDs = append(deleteIDs, id)
		}
	}
	if len(deleteIDs) == 0 {
		return 0, 0, nil
	}

	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	// Re-verify quickly under the lock: a concurrent move/upload could have
	// restored a path. Only skip rows that reappeared on disk.
	tx, err := s.st.DB.Begin()
	if err != nil {
		return 0, 0, err
	}
	blobSet := map[string]bool{}
	for _, id := range deleteIDs {
		r := byID[id]
		if r == nil || r.trashed {
			continue
		}
		if r.isDir {
			removedDirs++
		} else {
			removedFiles++
			if r.blobID != "" {
				blobSet[r.blobID] = true
			}
		}
		if _, err := tx.Exec(`DELETE FROM shares WHERE owner_id=? AND file_id=?`, uid, id); err != nil {
			_ = tx.Rollback()
			return 0, 0, err
		}
		if _, err := tx.Exec(`DELETE FROM files WHERE id=? AND owner_id=? AND scope='normal'`, id, uid); err != nil {
			_ = tx.Rollback()
			return 0, 0, err
		}
	}
	var removePaths []string
	for sha := range blobSet {
		var remaining int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope='normal' AND blob_id=?`, uid, sha).Scan(&remaining); err != nil {
			_ = tx.Rollback()
			return 0, 0, err
		}
		if remaining == 0 {
			var sp string
			_ = tx.QueryRow(`SELECT storage_path FROM blobs WHERE owner_id=? AND scope='normal' AND sha256=?`, uid, sha).Scan(&sp)
			if sp != "" {
				removePaths = append(removePaths, sp)
			}
			if _, err := tx.Exec(`DELETE FROM blobs WHERE owner_id=? AND scope='normal' AND sha256=?`, uid, sha); err != nil {
				_ = tx.Rollback()
				return 0, 0, err
			}
		} else {
			if _, err := tx.Exec(`UPDATE blobs SET ref_count=? WHERE owner_id=? AND scope='normal' AND sha256=?`, remaining, uid, sha); err != nil {
				_ = tx.Rollback()
				return 0, 0, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	for _, rel := range removePaths {
		if abs, jerr := s.safeStorage(rel); jerr == nil {
			_ = os.Remove(abs)
		}
	}
	if removedFiles+removedDirs > 0 {
		s.log.Printf("pruned missing local files: user=%d files=%d dirs=%d", uid, removedFiles, removedDirs)
	}
	return removedFiles, removedDirs, nil
}

type pruneRow struct {
	id       int64
	parentID *int64
	name     string
	isDir    bool
	storage  string
	blobID   string
	trashed  bool
	isRef    bool
}
