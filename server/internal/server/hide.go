package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// handleHideFile moves a normal-scope file or folder into the encrypted vault
// ("加密文件" / "隐藏"):
//
//   - metadata rows switch from scope=normal to scope=vault (root parent becomes NULL)
//   - file contents are encrypted with AES-256-GCM and written under
//     storage_root/encryption/<user>/...
//   - plaintext blobs under storage_root/<user>/... are dereferenced and removed
//     once no normal-scope file references them, and emptied folders are pruned
//
// The vault must be unlocked because the server needs the in-memory vault key.
//
// POST /api/files/{id}/hide
func (s *Server) handleHideFile(w http.ResponseWriter, r *http.Request) {
	sid, uid, username, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "无效的文件编号")
		return
	}
	if !validUsername(username) {
		writeErr(w, 400, "bad_username", "用户名无效")
		return
	}
	key, ok := s.vaultKeyOrFail(w, r, uid)
	if !ok {
		return
	}
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.Scope != scopeNormal {
		writeErr(w, 409, "already_hidden", "该项目已在加密文件夹中")
		return
	}
	if f.Trashed {
		writeErr(w, 409, "trashed", "回收站中的项目不能隐藏，请先还原")
		return
	}
	if !s.checkParentChainAccess(w, sid, f) {
		return
	}

	s.storageMu.Lock()
	defer s.storageMu.Unlock()

	// Re-check under the storage lock so a concurrent move/trash cannot slip in.
	f, err = s.loadFile(s.st.DB, id, uid)
	if err != nil || f.Scope != scopeNormal || f.Trashed {
		writeErr(w, 409, "conflict", "项目状态已变化，请刷新后重试")
		return
	}
	sub, err := s.subtreeWithRoot(f)
	if err != nil {
		writeErr(w, 500, "db_error", "隐藏失败")
		return
	}
	// Only active rows move; trashed children stay in the normal trash list.
	active := make([]*FileRow, 0, len(sub))
	for _, n := range sub {
		if !n.Trashed {
			active = append(active, n)
		}
	}

	// Plaintext copies that belong to the rows being hidden. Hide only deletes
	// the blob's canonical storage_path (and only once nothing in the normal
	// space references the blob any more). With content dedup a row's own
	// physical file may live at a different path (its storage_path, or its
	// logical path on disk when storage_path points at a shared blob). Such
	// leftover plaintext would be picked up by the next scan import and
	// reappear in 我的文件, so collect those paths now and clean them after
	// commit when nothing else references them.
	type plainCandidate struct {
		rel      string
		sha      string
		verified bool
	}
	var plainCandidates []plainCandidate
	seenPlain := map[string]bool{}
	addPlain := func(rel, sha string, verified bool) {
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" || seenPlain[rel] {
			return
		}
		seenPlain[rel] = true
		plainCandidates = append(plainCandidates, plainCandidate{rel: rel, sha: sha, verified: verified})
	}
	for _, n := range active {
		if n.IsDir {
			continue
		}
		sha := n.SHA256
		if sha == "" {
			sha = n.BlobID
		}
		// n.StoragePath was verified against sha while encrypting / deduping above.
		addPlain(n.StoragePath, sha, true)
		if comps, cerr := s.logicalDirComponents(uid, n.ParentID); cerr == nil {
			lp := path.Join(append(append([]string{username}, comps...), fsSafeName(n.Name))...)
			if lp != n.StoragePath {
				addPlain(lp, sha, false)
			}
		}
	}

	tx, err := s.st.DB.Begin()
	if err != nil {
		writeErr(w, 500, "db_error", "隐藏失败")
		return
	}
	now := time.Now().Unix()
	committed := false
	var createdVaultFiles []string
	var removeNormalFiles []string
	defer func() {
		if !committed {
			_ = tx.Rollback()
			for _, rel := range createdVaultFiles {
				_ = os.Remove(s.absStorage(rel))
			}
		}
	}()

	rootName, err := s.uniqueName(tx, uid, scopeVault, nil, f.Name, 0)
	if err != nil {
		writeErr(w, 500, "db_error", "隐藏失败")
		return
	}

	// dirComps[id] = folder components under encryption/<user>/ for each moved folder.
	// origDirComps[id] = folder components under <user>/ before the move (for cleanup).
	dirComps := map[int64][]string{}
	origDirComps := map[int64][]string{}
	if f.IsDir {
		dirComps[f.ID] = []string{fsSafeName(rootName)}
		origDirComps[f.ID] = []string{fsSafeName(f.Name)}
	}

	normalBlobs := map[string]bool{}
	movedFiles, movedDirs := 0, 0

	for _, n := range active {
		var newParent *int64
		newName := n.Name
		if n.ID == f.ID {
			newParent = nil
			newName = rootName
		} else {
			newParent = n.ParentID
		}
		if n.IsDir {
			if n.ID != f.ID && n.ParentID != nil {
				dirComps[n.ID] = append(append([]string{}, dirComps[*n.ParentID]...), fsSafeName(newName))
				origDirComps[n.ID] = append(append([]string{}, origDirComps[*n.ParentID]...), fsSafeName(n.Name))
			}
			if _, err := tx.Exec(`UPDATE files SET scope=?, parent_id=?, name=?, storage_path='', updated_at=? WHERE id=? AND owner_id=?`,
				scopeVault, nullableID(newParent), newName, now, n.ID, uid); err != nil {
				writeErr(w, 500, "db_error", "隐藏失败")
				return
			}
			movedDirs++
			continue
		}

		var comps []string
		if n.ParentID != nil {
			comps = dirComps[*n.ParentID]
		}
		srcAbs, err := s.safeStorage(n.StoragePath)
		if err != nil {
			writeErr(w, 500, "storage_error", "无法读取源文件")
			return
		}
		plainInfo, statErr := os.Stat(srcAbs)
		if statErr != nil || plainInfo.IsDir() {
			writeErr(w, 500, "file_missing", fmt.Sprintf("「%s」的磁盘文件缺失，无法隐藏", n.Name))
			return
		}

		sha := n.SHA256
		if sha == "" {
			sha = n.BlobID
		}
		if sha == "" {
			writeErr(w, 500, "storage_error", "文件缺少校验信息，无法隐藏")
			return
		}

		var blobPath string
		var blobSize int64
		blobErr := tx.QueryRow(`SELECT storage_path, size FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, scopeVault, sha).Scan(&blobPath, &blobSize)
		if blobErr == nil && blobSize == n.Size && blobPath != "" {
			// Dedup: identical plaintext already exists in the vault. Make sure
			// the plaintext source really has the recorded content before the
			// normal copy is dereferenced and deleted below.
			gotSHA, _, herr := hashFileSHA256(srcAbs)
			if herr != nil {
				writeErr(w, 500, "storage_error", fmt.Sprintf("无法读取「%s」的源文件", n.Name))
				return
			}
			if gotSHA != sha {
				writeErr(w, 409, "content_mismatch", fmt.Sprintf("「%s」的文件内容与记录不一致，无法隐藏，请重新扫描导入后再试", n.Name))
				return
			}
			abs := s.absStorage(blobPath)
			if _, serr := os.Stat(abs); serr != nil {
				// Existing vault blob lost its physical file: rebuild it in place.
				if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
					writeErr(w, 500, "storage_error", "写入加密文件失败")
					return
				}
				if _, err := encryptFileFromPathChecked(srcAbs, abs, key, sha); err != nil {
					_ = os.Remove(abs)
					if errors.Is(err, errContentMismatch) {
						writeErr(w, 409, "content_mismatch", fmt.Sprintf("「%s」的文件内容与记录不一致，无法隐藏，请重新扫描导入后再试", n.Name))
						return
					}
					writeErr(w, 500, "storage_error", "加密文件失败")
					return
				}
				createdVaultFiles = append(createdVaultFiles, blobPath)
			}
			if _, err := tx.Exec(`UPDATE blobs SET ref_count=ref_count+1 WHERE owner_id=? AND scope=? AND sha256=?`, uid, scopeVault, sha); err != nil {
				writeErr(w, 500, "db_error", "隐藏失败")
				return
			}
		} else {
			rel, err := s.vaultRelForNew(username, comps, newName)
			if err != nil {
				writeErr(w, 500, "storage_error", "无法确定加密存储位置")
				return
			}
			abs := s.absStorage(rel)
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				writeErr(w, 500, "storage_error", "创建加密目录失败")
				return
			}
			plainSize, err := encryptFileFromPathChecked(srcAbs, abs, key, sha)
			if err != nil {
				_ = os.Remove(abs)
				if errors.Is(err, errContentMismatch) {
					writeErr(w, 409, "content_mismatch", fmt.Sprintf("「%s」的文件内容与记录不一致，无法隐藏，请重新扫描导入后再试", n.Name))
					return
				}
				writeErr(w, 500, "storage_error", "加密文件失败")
				return
			}
			if plainSize != n.Size {
				_ = os.Remove(abs)
				writeErr(w, 409, "content_mismatch", fmt.Sprintf("「%s」的文件大小与记录不一致，无法隐藏，请重新扫描导入后再试", n.Name))
				return
			}
			createdVaultFiles = append(createdVaultFiles, rel)
			blobPath = rel
			if _, err := tx.Exec(`INSERT INTO blobs(owner_id,scope,sha256,size,ref_count,storage_path,encrypted,created_at) VALUES(?,?,?,?,1,?,1,?)
				ON CONFLICT(owner_id,scope,sha256) DO UPDATE SET ref_count=ref_count+1, storage_path=excluded.storage_path, encrypted=1, size=excluded.size`,
				uid, scopeVault, sha, n.Size, rel, now); err != nil {
				writeErr(w, 500, "db_error", "隐藏失败")
				return
			}
		}
		if _, err := tx.Exec(`UPDATE files SET scope=?, parent_id=?, name=?, storage_path=?, blob_id=?, updated_at=? WHERE id=? AND owner_id=?`,
			scopeVault, nullableID(newParent), newName, blobPath, sha, now, n.ID, uid); err != nil {
			writeErr(w, 500, "db_error", "隐藏失败")
			return
		}
		if n.BlobID != "" {
			normalBlobs[n.BlobID] = true
		}
		// Public share links must not come back to life if the file is unhidden later.
		if _, err := tx.Exec(`DELETE FROM shares WHERE owner_id=? AND file_id=?`, uid, n.ID); err != nil {
			writeErr(w, 500, "db_error", "隐藏失败")
			return
		}
		movedFiles++
	}

	// Dereference the plaintext blobs. When nothing references them any more the
	// plaintext copy under <storage>/<user>/ is deleted after commit.
	for sha := range normalBlobs {
		var remaining int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND blob_id=?`, uid, scopeNormal, sha).Scan(&remaining); err != nil {
			writeErr(w, 500, "db_error", "隐藏失败")
			return
		}
		if remaining == 0 {
			var sp string
			_ = tx.QueryRow(`SELECT storage_path FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, scopeNormal, sha).Scan(&sp)
			if sp != "" {
				removeNormalFiles = append(removeNormalFiles, sp)
			}
			if _, err := tx.Exec(`DELETE FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, scopeNormal, sha); err != nil {
				writeErr(w, 500, "db_error", "隐藏失败")
				return
			}
		} else {
			if _, err := tx.Exec(`UPDATE blobs SET ref_count=? WHERE owner_id=? AND scope=? AND sha256=?`, remaining, uid, scopeNormal, sha); err != nil {
				writeErr(w, 500, "db_error", "隐藏失败")
				return
			}
		}
	}

	if err := tx.Commit(); err != nil {
		writeErr(w, 500, "db_error", "隐藏失败")
		return
	}
	committed = true

	// A physical path is safe to unlink only when no remaining normal-scope
	// file row or normal-scope blob still uses it.
	normalPathInUse := func(rel string) bool {
		var refs int
		if err := s.st.DB.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND storage_path=?`, uid, scopeNormal, rel).Scan(&refs); err != nil || refs > 0 {
			return true
		}
		if err := s.st.DB.QueryRow(`SELECT COUNT(*) FROM blobs WHERE owner_id=? AND scope=? AND storage_path=?`, uid, scopeNormal, rel).Scan(&refs); err != nil || refs > 0 {
			return true
		}
		return false
	}
	for _, rel := range removeNormalFiles {
		if normalPathInUse(rel) {
			continue
		}
		if abs, err := s.safeStorage(rel); err == nil {
			_ = os.Remove(abs)
		}
	}
	for _, c := range plainCandidates {
		rel := c.rel
		if rel == "" || !hasPrefixPath(rel, username) {
			continue // never touch encrypted/ or shared storage areas
		}
		abs, jerr := s.safeStorage(rel)
		if jerr != nil {
			continue
		}
		fi, serr := os.Stat(abs)
		if serr != nil || fi.IsDir() {
			continue
		}
		if normalPathInUse(rel) {
			continue
		}
		if !c.verified && c.sha != "" {
			got, _, herr := hashFileSHA256(abs)
			if herr != nil || got != c.sha {
				continue
			}
		}
		_ = os.Remove(abs)
	}
	// Best-effort cleanup of now-empty plaintext folders (never deletes non-empty dirs).
	if f.IsDir {
		dirs := make([]*FileRow, 0, len(active))
		for _, n := range active {
			if n.IsDir {
				dirs = append(dirs, n)
			}
		}
		for i := len(dirs) - 1; i >= 0; i-- {
			oc := origDirComps[dirs[i].ID]
			if len(oc) == 0 {
				continue
			}
			rel := path.Join(append([]string{username}, oc...)...)
			if abs, err := s.safeStorage(rel); err == nil {
				_ = os.Remove(abs)
			}
		}
	}

	nf, _ := s.loadFile(s.st.DB, id, uid)
	s.log.Printf("hidden to vault: user=%d file=%d (%s) files=%d dirs=%d", uid, id, nf.Name, movedFiles, movedDirs)
	writeJSON(w, 200, map[string]any{"file": nf, "moved_files": movedFiles, "moved_dirs": movedDirs})
}

// vaultRelForNew picks a fresh physical path under encryption/<user>/ for a
// vault file that is being created from an existing plaintext file.
func (s *Server) vaultRelForNew(username string, comps []string, name string) (string, error) {
	base := path.Join("encryption", username)
	return s.relForNewIn(append([]string{base}, comps...), name)
}

// normalRelForNew picks a fresh physical path under <user>/ for a plaintext
// file that is being restored from the vault.
func (s *Server) normalRelForNew(username string, comps []string, name string) (string, error) {
	return s.relForNewIn(append([]string{username}, comps...), name)
}

func (s *Server) relForNewIn(dirComps []string, name string) (string, error) {
	dirRel := path.Join(dirComps...)
	fname := fsSafeName(name)
	stem, ext := splitNameExt(fname)
	rel := path.Join(dirRel, fname)
	for i := 2; i < 10000; i++ {
		if _, err := os.Stat(s.absStorage(rel)); os.IsNotExist(err) {
			break
		}
		rel = path.Join(dirRel, fmt.Sprintf("%s (%d)%s", stem, i, ext))
	}
	if _, err := s.safeStorage(dirRel); err != nil {
		return "", err
	}
	return rel, nil
}

// errContentMismatch reports that the plaintext file on disk does not match the
// SHA-256 recorded for the file row. Hiding such a file would encrypt the wrong
// content and silently leave the real file behind, so the operation is refused.
var errContentMismatch = errors.New("content mismatch")

// encryptFileFromPathChecked encrypts the plaintext file at src into a new
// AES-256-GCM vault container at dst, verifying that the plaintext SHA-256
// equals wantSHA. It returns the plaintext byte count.
func encryptFileFromPathChecked(src, dst string, key []byte, wantSHA string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	h := sha256.New()
	n, err := encryptReaderToFile(io.TeeReader(in, h), dst, key)
	if err != nil {
		return 0, err
	}
	if wantSHA != "" && hex.EncodeToString(h.Sum(nil)) != wantSHA {
		return 0, errContentMismatch
	}
	return n, nil
}

// hashFileSHA256 streams the file at p and returns its hex SHA-256 and size.
func hashFileSHA256(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// decryptFileToPlain decrypts a vault container at src into a plaintext file at
// dst, streaming chunk by chunk, and returns the SHA-256 of the plaintext.
func decryptFileToPlain(src, dst string, key []byte, plainSize int64) (string, error) {
	vr, err := openVaultFile(src, key, plainSize)
	if err != nil {
		return "", err
	}
	defer vr.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if plainSize > 0 {
		if err := vr.writeRange(io.MultiWriter(out, h), 0, plainSize-1); err != nil {
			_ = out.Close()
			_ = os.Remove(dst)
			return "", err
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// handleUnhideFile is the reverse of handleHideFile: it moves a vault file or
// folder back to the normal space root, decrypting each file into
// storage_root/<user>/... and removing the encrypted copies that are no longer
// referenced. The vault must be unlocked because decryption needs the key.
//
// POST /api/files/{id}/unhide
func (s *Server) handleUnhideFile(w http.ResponseWriter, r *http.Request) {
	sid, uid, username, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "无效的文件编号")
		return
	}
	if !validUsername(username) {
		writeErr(w, 400, "bad_username", "用户名无效")
		return
	}
	key, ok := s.vaultKeyOrFail(w, r, uid)
	if !ok {
		return
	}
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.Scope != scopeVault {
		writeErr(w, 409, "not_hidden", "该项目不在加密文件夹中")
		return
	}
	if f.Trashed {
		writeErr(w, 409, "trashed", "回收站中的项目不能解除隐藏，请先还原")
		return
	}
	if !s.checkParentChainAccess(w, sid, f) {
		return
	}

	s.storageMu.Lock()
	defer s.storageMu.Unlock()

	// Re-check under the storage lock so a concurrent move/trash cannot slip in.
	f, err = s.loadFile(s.st.DB, id, uid)
	if err != nil || f.Scope != scopeVault || f.Trashed {
		writeErr(w, 409, "conflict", "项目状态已变化，请刷新后重试")
		return
	}
	sub, err := s.subtreeWithRoot(f)
	if err != nil {
		writeErr(w, 500, "db_error", "解除隐藏失败")
		return
	}
	active := make([]*FileRow, 0, len(sub))
	for _, n := range sub {
		if !n.Trashed {
			active = append(active, n)
		}
	}

	tx, err := s.st.DB.Begin()
	if err != nil {
		writeErr(w, 500, "db_error", "解除隐藏失败")
		return
	}
	now := time.Now().Unix()
	committed := false
	var createdNormalFiles []string
	var removeVaultFiles []string
	defer func() {
		if !committed {
			_ = tx.Rollback()
			for _, rel := range createdNormalFiles {
				_ = os.Remove(s.absStorage(rel))
			}
		}
	}()

	rootName, err := s.uniqueName(tx, uid, scopeNormal, nil, f.Name, 0)
	if err != nil {
		writeErr(w, 500, "db_error", "解除隐藏失败")
		return
	}

	// dirComps[id] = folder components under <user>/ for each restored folder.
	// origDirComps[id] = folder components under encryption/<user>/ before the move (for cleanup).
	dirComps := map[int64][]string{}
	origDirComps := map[int64][]string{}
	if f.IsDir {
		dirComps[f.ID] = []string{fsSafeName(rootName)}
		origDirComps[f.ID] = []string{fsSafeName(f.Name)}
	}

	vaultBlobs := map[string]bool{}
	movedFiles, movedDirs := 0, 0

	for _, n := range active {
		var newParent *int64
		newName := n.Name
		if n.ID == f.ID {
			newParent = nil
			newName = rootName
		} else {
			newParent = n.ParentID
		}
		if n.IsDir {
			if n.ID != f.ID && n.ParentID != nil {
				dirComps[n.ID] = append(append([]string{}, dirComps[*n.ParentID]...), fsSafeName(newName))
				origDirComps[n.ID] = append(append([]string{}, origDirComps[*n.ParentID]...), fsSafeName(n.Name))
			}
			if _, err := tx.Exec(`UPDATE files SET scope=?, parent_id=?, name=?, storage_path='', updated_at=? WHERE id=? AND owner_id=?`,
				scopeNormal, nullableID(newParent), newName, now, n.ID, uid); err != nil {
				writeErr(w, 500, "db_error", "解除隐藏失败")
				return
			}
			movedDirs++
			continue
		}

		var comps []string
		if n.ParentID != nil {
			comps = dirComps[*n.ParentID]
		}
		srcAbs, err := s.safeStorage(n.StoragePath)
		if err != nil {
			writeErr(w, 500, "storage_error", "无法读取加密文件")
			return
		}
		cipherInfo, statErr := os.Stat(srcAbs)
		if statErr != nil || cipherInfo.IsDir() {
			writeErr(w, 500, "file_missing", fmt.Sprintf("「%s」的加密文件缺失，无法解除隐藏", n.Name))
			return
		}

		sha := n.SHA256
		if sha == "" {
			sha = n.BlobID
		}
		if sha == "" {
			writeErr(w, 500, "storage_error", "文件缺少校验信息，无法解除隐藏")
			return
		}

		var blobPath string
		var blobSize int64
		blobErr := tx.QueryRow(`SELECT storage_path, size FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, scopeNormal, sha).Scan(&blobPath, &blobSize)
		if blobErr == nil && blobSize == n.Size && blobPath != "" {
			// Dedup: identical plaintext already exists in the normal space.
			abs := s.absStorage(blobPath)
			if _, serr := os.Stat(abs); serr != nil {
				if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
					writeErr(w, 500, "storage_error", "写入普通文件失败")
					return
				}
				got, derr := decryptFileToPlain(srcAbs, abs, key, n.Size)
				if derr != nil || got != sha {
					_ = os.Remove(abs)
					writeErr(w, 500, "vault_error", "解密文件失败")
					return
				}
				createdNormalFiles = append(createdNormalFiles, blobPath)
			}
			if _, err := tx.Exec(`UPDATE blobs SET ref_count=ref_count+1 WHERE owner_id=? AND scope=? AND sha256=?`, uid, scopeNormal, sha); err != nil {
				writeErr(w, 500, "db_error", "解除隐藏失败")
				return
			}
		} else {
			rel, err := s.normalRelForNew(username, comps, newName)
			if err != nil {
				writeErr(w, 500, "storage_error", "无法确定存储位置")
				return
			}
			abs := s.absStorage(rel)
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				writeErr(w, 500, "storage_error", "创建目录失败")
				return
			}
			got, derr := decryptFileToPlain(srcAbs, abs, key, n.Size)
			if derr != nil || got != sha {
				_ = os.Remove(abs)
				writeErr(w, 500, "vault_error", "解密文件失败")
				return
			}
			createdNormalFiles = append(createdNormalFiles, rel)
			blobPath = rel
			if _, err := tx.Exec(`INSERT INTO blobs(owner_id,scope,sha256,size,ref_count,storage_path,encrypted,created_at) VALUES(?,?,?,?,1,?,0,?)
				ON CONFLICT(owner_id,scope,sha256) DO UPDATE SET ref_count=ref_count+1, storage_path=excluded.storage_path, encrypted=0, size=excluded.size`,
				uid, scopeNormal, sha, n.Size, rel, now); err != nil {
				writeErr(w, 500, "db_error", "解除隐藏失败")
				return
			}
		}
		if _, err := tx.Exec(`UPDATE files SET scope=?, parent_id=?, name=?, storage_path=?, blob_id=?, updated_at=? WHERE id=? AND owner_id=?`,
			scopeNormal, nullableID(newParent), newName, blobPath, sha, now, n.ID, uid); err != nil {
			writeErr(w, 500, "db_error", "解除隐藏失败")
			return
		}
		if n.BlobID != "" {
			vaultBlobs[n.BlobID] = true
		} else {
			vaultBlobs[sha] = true
		}
		movedFiles++
	}

	// Dereference the encrypted blobs; drop the ciphertext files nobody uses any more.
	for sha := range vaultBlobs {
		var remaining int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND blob_id=?`, uid, scopeVault, sha).Scan(&remaining); err != nil {
			writeErr(w, 500, "db_error", "解除隐藏失败")
			return
		}
		if remaining == 0 {
			var sp string
			_ = tx.QueryRow(`SELECT storage_path FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, scopeVault, sha).Scan(&sp)
			if sp != "" {
				removeVaultFiles = append(removeVaultFiles, sp)
			}
			if _, err := tx.Exec(`DELETE FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, scopeVault, sha); err != nil {
				writeErr(w, 500, "db_error", "解除隐藏失败")
				return
			}
		} else {
			if _, err := tx.Exec(`UPDATE blobs SET ref_count=? WHERE owner_id=? AND scope=? AND sha256=?`, remaining, uid, scopeVault, sha); err != nil {
				writeErr(w, 500, "db_error", "解除隐藏失败")
				return
			}
		}
	}

	if err := tx.Commit(); err != nil {
		writeErr(w, 500, "db_error", "解除隐藏失败")
		return
	}
	committed = true

	for _, rel := range removeVaultFiles {
		if abs, err := s.safeStorage(rel); err == nil {
			_ = os.Remove(abs)
		}
	}
	// Best-effort cleanup of now-empty encrypted folders (never deletes non-empty dirs).
	if f.IsDir {
		dirs := make([]*FileRow, 0, len(active))
		for _, n := range active {
			if n.IsDir {
				dirs = append(dirs, n)
			}
		}
		for i := len(dirs) - 1; i >= 0; i-- {
			oc := origDirComps[dirs[i].ID]
			if len(oc) == 0 {
				continue
			}
			rel := path.Join(append([]string{"encryption", username}, oc...)...)
			if abs, err := s.safeStorage(rel); err == nil {
				_ = os.Remove(abs)
			}
		}
	}

	nf, _ := s.loadFile(s.st.DB, id, uid)
	s.log.Printf("unhidden from vault: user=%d file=%d (%s) files=%d dirs=%d", uid, id, nf.Name, movedFiles, movedDirs)
	writeJSON(w, 200, map[string]any{"file": nf, "moved_files": movedFiles, "moved_dirs": movedDirs})
}
