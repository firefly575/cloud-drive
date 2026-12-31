package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Folder access passwords ("访问密码") protect entering a folder and reading
// anything inside it. The folder itself stays in its original location and the
// files inside are stored unencrypted. Unlock grants are kept in memory per
// login session + folder id and expire after a fixed TTL.
const folderUnlockTTL = 12 * 3600

func folderUnlockKey(sessionID string, folderID int64) string {
	return sessionID + ":" + strconv.FormatInt(folderID, 10)
}

func (s *Server) unlockFolder(sessionID string, folderID int64) int64 {
	now := time.Now().Unix()
	exp := now + folderUnlockTTL
	s.folderMu.Lock()
	if s.folderUnlocks == nil {
		s.folderUnlocks = make(map[string]int64)
	}
	for k, v := range s.folderUnlocks {
		if v <= now {
			delete(s.folderUnlocks, k)
		}
	}
	s.folderUnlocks[folderUnlockKey(sessionID, folderID)] = exp
	s.folderMu.Unlock()
	return exp
}

func (s *Server) folderUnlocked(sessionID string, folderID int64) bool {
	if sessionID == "" {
		return false
	}
	s.folderMu.Lock()
	exp := s.folderUnlocks[folderUnlockKey(sessionID, folderID)]
	s.folderMu.Unlock()
	return exp > time.Now().Unix()
}

func (s *Server) clearFolderUnlocks(folderID int64) {
	suffix := ":" + strconv.FormatInt(folderID, 10)
	s.folderMu.Lock()
	for k := range s.folderUnlocks {
		if strings.HasSuffix(k, suffix) {
			delete(s.folderUnlocks, k)
		}
	}
	s.folderMu.Unlock()
}

// lockedAncestor returns the nearest folder in f's ancestor chain (including f
// itself when it is a folder) that has an access password which has not been
// unlocked for the given session.
func (s *Server) lockedAncestor(sessionID string, f *FileRow) (*FileRow, error) {
	if f == nil {
		return nil, nil
	}
	cur := f
	for i := 0; cur != nil && i < 128; i++ {
		if cur.IsDir && cur.AccessHash != "" && !s.folderUnlocked(sessionID, cur.ID) {
			return cur, nil
		}
		if cur.ParentID == nil {
			break
		}
		p, err := s.loadFile(s.st.DB, *cur.ParentID, cur.OwnerID)
		if err != nil {
			return nil, nil
		}
		cur = p
	}
	return nil, nil
}

func (s *Server) vaultSessionUnlocked(sessionID string, uid int64) bool {
	if sessionID == "" {
		return false
	}
	var until int64
	if err := s.st.DB.QueryRow(`SELECT vault_until FROM sessions WHERE id=? AND user_id=?`, sessionID, uid).Scan(&until); err != nil || until < time.Now().Unix() {
		return false
	}
	_, ok := s.vaultKeyForSession(sessionID)
	return ok
}

func writeFolderLocked(w http.ResponseWriter, folder *FileRow) {
	writeJSON(w, http.StatusForbidden, map[string]any{
		"error":       "folder_locked",
		"message":     "文件夹「" + folder.Name + "」已设置访问密码，请输入访问密码",
		"folder_id":   folder.ID,
		"folder_name": folder.Name,
	})
}

// checkAccess writes a folder_locked response and returns false when the
// session may not access f because of an access password on it or an ancestor.
func (s *Server) checkAccess(w http.ResponseWriter, sessionID string, f *FileRow) bool {
	if f == nil {
		return true
	}
	if f.Scope == scopeVault && !s.vaultSessionUnlocked(sessionID, f.OwnerID) {
		writeErr(w, 423, "vault_locked", "加密空间已锁定，请输入密码解锁")
		return false
	}
	locked, err := s.lockedAncestor(sessionID, f)
	if err != nil {
		writeErr(w, 500, "db_error", "读取访问权限失败")
		return false
	}
	if locked != nil {
		writeFolderLocked(w, locked)
		return false
	}
	return true
}

// checkParentChainAccess checks only f's ancestors (excluding f itself). It is
// used for managing a password-protected folder from its parent list (rename,
// move, trash, delete) without having to enter/unlock the folder first.
func (s *Server) checkParentChainAccess(w http.ResponseWriter, sessionID string, f *FileRow) bool {
	if f == nil {
		return true
	}
	if f.Scope == scopeVault && !s.vaultSessionUnlocked(sessionID, f.OwnerID) {
		writeErr(w, 423, "vault_locked", "加密空间已锁定，请输入密码解锁")
		return false
	}
	if f.ParentID == nil {
		return true
	}
	p, err := s.loadFile(s.st.DB, *f.ParentID, f.OwnerID)
	if err != nil {
		return true
	}
	return s.checkAccess(w, sessionID, p)
}

func (s *Server) checkParentLocked(w http.ResponseWriter, sessionID string, uid int64, parentID *int64) bool {
	if parentID == nil {
		return true
	}
	p, err := s.loadFile(s.st.DB, *parentID, uid)
	if err != nil {
		return true
	}
	return s.checkAccess(w, sessionID, p)
}

func (s *Server) annotateFolderLocks(sessionID string, files ...*FileRow) {
	for _, f := range files {
		if f == nil {
			continue
		}
		if f.IsDir && f.AccessHash != "" {
			f.HasPassword = true
			f.Locked = !s.folderUnlocked(sessionID, f.ID)
		}
	}
}

func (s *Server) loadPasswordFolder(w http.ResponseWriter, r *http.Request, uid int64) (*FileRow, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "bad_id", "无效的文件编号")
		return nil, false
	}
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件夹不存在")
		return nil, false
	}
	if !f.IsDir {
		writeErr(w, 400, "not_dir", "访问密码只能用于文件夹")
		return nil, false
	}
	if f.Trashed {
		writeErr(w, 409, "trashed", "回收站中的文件夹不能设置访问密码")
		return nil, false
	}
	if f.Scope == scopeVault && !s.vaultUnlockedForRequest(r, uid) {
		writeErr(w, 423, "vault_locked", "加密空间已锁定，请输入密码解锁")
		return nil, false
	}
	return f, true
}

// folderAncestorsUnlocked verifies that no ancestor folder of f is locked.
func (s *Server) folderAncestorsUnlocked(w http.ResponseWriter, r *http.Request, sid string, f *FileRow) bool {
	if f.ParentID == nil {
		return true
	}
	p, err := s.loadFile(s.st.DB, *f.ParentID, f.OwnerID)
	if err != nil {
		return true
	}
	locked, err := s.lockedAncestor(sid, p)
	if err != nil {
		writeErr(w, 500, "db_error", "读取访问权限失败")
		return false
	}
	if locked != nil {
		writeFolderLocked(w, locked)
		return false
	}
	return true
}

// POST /api/files/{id}/access-password  {password}
func (s *Server) handleSetFolderPassword(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	f, ok := s.loadPasswordFolder(w, r, uid)
	if !ok {
		return
	}
	if !s.folderAncestorsUnlocked(w, r, sid, f) {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	pw := req.Password
	if strings.TrimSpace(pw) == "" {
		writeErr(w, 400, "bad_password", "访问密码不能为空")
		return
	}
	if len([]byte(pw)) > 72 {
		writeErr(w, 400, "bad_password", "访问密码最长 72 个字节")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "server_error", "设置访问密码失败")
		return
	}
	if _, err := s.st.DB.Exec(`UPDATE files SET access_hash=?, updated_at=? WHERE id=? AND owner_id=?`, string(hash), time.Now().Unix(), f.ID, uid); err != nil {
		writeErr(w, 500, "db_error", "设置访问密码失败")
		return
	}
	s.clearFolderUnlocks(f.ID)
	exp := s.unlockFolder(sid, f.ID)
	f.AccessHash = string(hash)
	f.HasPassword = true
	f.Locked = false
	s.log.Printf("folder access password set: user=%d folder=%d", uid, f.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "file": f, "has_access_password": true, "locked": false, "expires_at": exp})
}

// DELETE /api/files/{id}/access-password
func (s *Server) handleClearFolderPassword(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	f, ok := s.loadPasswordFolder(w, r, uid)
	if !ok {
		return
	}
	if !s.folderAncestorsUnlocked(w, r, sid, f) {
		return
	}
	if _, err := s.st.DB.Exec(`UPDATE files SET access_hash='', updated_at=? WHERE id=? AND owner_id=?`, time.Now().Unix(), f.ID, uid); err != nil {
		writeErr(w, 500, "db_error", "移除访问密码失败")
		return
	}
	s.clearFolderUnlocks(f.ID)
	f.AccessHash = ""
	f.HasPassword = false
	f.Locked = false
	s.log.Printf("folder access password cleared: user=%d folder=%d", uid, f.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "file": f, "has_access_password": false, "locked": false})
}

// POST /api/files/{id}/access-password/unlock  {password}
func (s *Server) handleUnlockFolder(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	f, ok := s.loadPasswordFolder(w, r, uid)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	if f.AccessHash == "" {
		writeJSON(w, 200, map[string]any{"ok": true, "expires_at": 0, "unlocked": true})
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(f.AccessHash), []byte(req.Password)) != nil {
		time.Sleep(250 * time.Millisecond)
		writeErr(w, http.StatusForbidden, "bad_access_password", "访问密码错误，请重试")
		return
	}
	exp := s.unlockFolder(sid, f.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "expires_at": exp, "unlocked": true})
}
