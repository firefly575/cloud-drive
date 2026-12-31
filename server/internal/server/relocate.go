package server

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
)

// relocateSubtree physically relocates the files (and physical folders) of f
// so that the storage layout on disk mirrors f's new logical location under
// newParent. It handles a single file or a whole folder subtree and works for
// both normal and vault scopes.
//
// The caller must hold s.storageMu. Blobs shared with files outside the moved
// subtree (content dedup) keep their canonical physical location so the other
// copies remain readable.
func (s *Server) relocateSubtree(uid int64, username string, f *FileRow, newParent *int64, newName string) error {
	if f.Trashed {
		return nil
	}
	baseComps, err := s.logicalDirComponents(uid, newParent)
	if err != nil {
		return err
	}
	basePrefix := username
	if f.Scope == scopeVault {
		basePrefix = path.Join("encryption", username)
	}

	// dirComps[id] = path components (below basePrefix) of each folder after move.
	dirComps := map[int64][]string{}
	if f.IsDir {
		dirComps[f.ID] = append(append([]string{}, baseComps...), fsSafeName(newName))
	}

	sub, err := s.subtreeWithRoot(f)
	if err != nil {
		return err
	}
	inSub := make(map[string]int, len(sub))
	for _, n := range sub {
		if !n.IsDir && !n.Trashed && n.BlobID != "" {
			inSub[n.BlobID]++
		}
	}
	for _, n := range sub {
		if n.ID == f.ID || !n.IsDir || n.ParentID == nil {
			continue
		}
		pc, ok := dirComps[*n.ParentID]
		if !ok {
			continue
		}
		dirComps[n.ID] = append(append([]string{}, pc...), fsSafeName(n.Name))
	}

	sharedBlob := func(sha string) bool {
		if sha == "" {
			return false
		}
		var cnt int
		if err := s.st.DB.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND blob_id=?`, uid, f.Scope, sha).Scan(&cnt); err != nil {
			return true
		}
		return cnt > inSub[sha]
	}

	destFor := func(n *FileRow) string {
		var comps []string
		if f.IsDir {
			if n.ID == f.ID {
				// A file cannot be the subtree root when f is a dir.
				comps = dirComps[f.ID]
			} else if n.ParentID != nil {
				comps = dirComps[*n.ParentID]
			}
		} else {
			comps = baseComps
		}
		full := append([]string{basePrefix}, comps...)
		full = append(full, fsSafeName(n.Name))
		return path.Join(full...)
	}

	reserved := map[string]bool{}
	uniqueDest := func(rel string, srcRel string) string {
		if rel == srcRel {
			reserved[rel] = true
			return rel
		}
		if !reserved[rel] {
			if _, err := os.Stat(s.absStorage(rel)); os.IsNotExist(err) {
				reserved[rel] = true
				return rel
			}
		}
		dir := path.Dir(rel)
		base := path.Base(rel)
		stem, ext := splitNameExt(base)
		for i := 2; i < 10000; i++ {
			cand := path.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
			if reserved[cand] {
				continue
			}
			if _, err := os.Stat(s.absStorage(cand)); os.IsNotExist(err) {
				reserved[cand] = true
				return cand
			}
		}
		reserved[rel] = true
		return rel
	}

	// 1. Move files.
	type movedFile struct {
		name   string
		oldRel string
		newRel string
		oldAbs string
		newAbs string
	}
	var moved []movedFile
	for _, n := range sub {
		if n.IsDir || n.Trashed || n.StoragePath == "" {
			continue
		}
		if sharedBlob(n.BlobID) {
			continue
		}
		srcRel := n.StoragePath
		destRel := uniqueDest(destFor(n), srcRel)
		if destRel == srcRel {
			continue
		}
		srcAbs, jerr := s.safeStorage(srcRel)
		if jerr != nil {
			continue
		}
		if fi, serr := os.Stat(srcAbs); serr != nil || fi.IsDir() {
			continue // source already gone: leave row as-is
		}
		destAbs, jerr := s.safeStorage(destRel)
		if jerr != nil {
			continue
		}
		if err := moveFileSafe(srcAbs, destAbs); err != nil {
			return fmt.Errorf("移动「%s」的存储文件失败: %w", n.Name, err)
		}
		if _, err := s.st.DB.Exec(`UPDATE files SET storage_path=? WHERE owner_id=? AND scope=? AND blob_id=?`, destRel, uid, f.Scope, n.BlobID); err != nil {
			return err
		}
		_, _ = s.st.DB.Exec(`UPDATE blobs SET storage_path=? WHERE owner_id=? AND scope=? AND sha256=?`, destRel, uid, f.Scope, n.BlobID)
		moved = append(moved, movedFile{name: n.Name, oldRel: srcRel, newRel: destRel, oldAbs: srcAbs, newAbs: destAbs})
	}

	// 2. Move/clean physical folders and refresh folder rows' storage_path.
	if f.IsDir {
		type dirItem struct {
			id     int64
			oldRel string
			newRel string
		}
		var dirs []dirItem
		for _, n := range sub {
			if !n.IsDir || n.Trashed {
				continue
			}
			dc, ok := dirComps[n.ID]
			if !ok {
				continue
			}
			newRel := path.Join(append([]string{basePrefix}, dc...)...)
			dirs = append(dirs, dirItem{id: n.ID, oldRel: n.StoragePath, newRel: newRel})
		}
		// Parents first so a whole physical folder can be renamed in one step.
		for _, d := range dirs {
			newAbs := s.absStorage(d.newRel)
			if d.oldRel == "" {
				continue // virtual folder: nothing physical to maintain
			}
			oldAbs := s.absStorage(d.oldRel)
			oldExists := false
			if fi, serr := os.Stat(oldAbs); serr == nil && fi.IsDir() {
				oldExists = true
			}
			newExists := false
			if fi, serr := os.Stat(newAbs); serr == nil && fi.IsDir() {
				newExists = true
			}
			if oldExists && !newExists && filepath.Clean(oldAbs) != filepath.Clean(newAbs) {
				if err := os.MkdirAll(filepath.Dir(newAbs), 0o755); err == nil {
					if err := os.Rename(oldAbs, newAbs); err == nil {
						newExists = true
					}
				}
			}
			if newExists {
				_, _ = s.st.DB.Exec(`UPDATE files SET storage_path=? WHERE id=? AND owner_id=?`, d.newRel, d.id, uid)
			} else if oldExists {
				// Destination not on disk: treat the folder as virtual.
				_, _ = s.st.DB.Exec(`UPDATE files SET storage_path='' WHERE id=? AND owner_id=?`, d.id, uid)
			}
		}
		// Remove old physical folders that became empty (deepest first).
		for i := len(dirs) - 1; i >= 0; i-- {
			d := dirs[i]
			if d.oldRel == "" || d.oldRel == d.newRel {
				continue
			}
			oldAbs := s.absStorage(d.oldRel)
			newAbs := s.absStorage(d.newRel)
			if filepath.Clean(oldAbs) == filepath.Clean(newAbs) {
				continue
			}
			if _, serr := os.Stat(oldAbs); serr != nil {
				continue
			}
			_ = os.Remove(oldAbs) // only succeeds when empty
		}
	}
	// 3. Remove old parent folders left empty by single-file moves.
	stop := username
	if f.Scope == scopeVault {
		stop = path.Join("encryption", username)
	}
	for _, m := range moved {
		for dir := path.Dir(m.oldRel); dir != "." && dir != stop && hasPrefixPath(dir, stop); dir = path.Dir(dir) {
			abs, jerr := s.safeStorage(dir)
			if jerr != nil {
				break
			}
			if err := os.Remove(abs); err != nil {
				break // non-empty or gone: stop walking up
			}
		}
	}
	return nil
}

func hasPrefixPath(p, prefix string) bool {
	return p == prefix || (len(p) > len(prefix) && p[:len(prefix)] == prefix && p[len(prefix)] == '/')
}
