package server

import (
	"database/sql"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const fileCols = `id, owner_id, scope, parent_id, name, is_dir, size, mime, sha256, blob_id, storage_path, trashed, trash_root, trashed_at, trashed_from_parent, created_at, updated_at, access_hash, is_ref`

type FileRow struct {
	ID                int64  `json:"id"`
	OwnerID           int64  `json:"-"`
	Scope             string `json:"scope"`
	ParentID          *int64 `json:"parent_id"`
	Name              string `json:"name"`
	IsDir             bool   `json:"is_dir"`
	Size              int64  `json:"size"`
	Mime              string `json:"mime"`
	SHA256            string `json:"sha256"`
	BlobID            string `json:"-"`
	StoragePath       string `json:"-"`
	Trashed           bool   `json:"trashed"`
	TrashRoot         bool   `json:"trash_root"`
	TrashedAt         int64  `json:"trashed_at"`
	TrashedFromParent *int64 `json:"-"`
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
	AccessHash        string `json:"-"`
	HasPassword       bool   `json:"has_access_password"`
	Locked            bool   `json:"locked"`
	// IsRef marks rows that are pure metadata references to another row's
	// physical file or logical folder (instant upload hits, UI copies, clones).
	// Such rows have no physical counterpart of their own and must never be
	// pruned just because their logical path is absent from disk.
	IsRef bool `json:"-"`
}

type dbtx interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
	Exec(query string, args ...any) (sql.Result, error)
}

type rowScanner interface{ Scan(dest ...any) error }

func scanFile(sc rowScanner) (*FileRow, error) {
	var f FileRow
	var parent, trashedFrom sql.NullInt64
	var isDir, trashed, trashRoot, isRef int
	err := sc.Scan(&f.ID, &f.OwnerID, &f.Scope, &parent, &f.Name, &isDir, &f.Size, &f.Mime, &f.SHA256, &f.BlobID, &f.StoragePath, &trashed, &trashRoot, &f.TrashedAt, &trashedFrom, &f.CreatedAt, &f.UpdatedAt, &f.AccessHash, &isRef)
	if err != nil {
		return nil, err
	}
	f.IsRef = isRef != 0
	if parent.Valid {
		v := parent.Int64
		f.ParentID = &v
	}
	if trashedFrom.Valid {
		v := trashedFrom.Int64
		f.TrashedFromParent = &v
	}
	f.IsDir = isDir != 0
	f.Trashed = trashed != 0
	f.TrashRoot = trashRoot != 0
	f.HasPassword = f.IsDir && f.AccessHash != ""
	return &f, nil
}

func parentCond(parentID *int64) (string, []any) {
	if parentID == nil {
		return "parent_id IS NULL", nil
	}
	return "parent_id = ?", []any{*parentID}
}

func nullableID(id *int64) any {
	if id == nil {
		return nil
	}
	return *id
}

func (s *Server) loadFile(db dbtx, id, owner int64) (*FileRow, error) {
	return scanFile(db.QueryRow(`SELECT `+fileCols+` FROM files WHERE id=? AND owner_id=?`, id, owner))
}

func (s *Server) listChildren(db dbtx, owner int64, scope string, parentID *int64, trashed bool) ([]*FileRow, error) {
	cond, args := parentCond(parentID)
	q := `SELECT ` + fileCols + ` FROM files WHERE owner_id=? AND scope=? AND ` + cond + ` AND trashed=?`
	allArgs := append([]any{owner, scope}, args...)
	allArgs = append(allArgs, boolInt(trashed))
	rows, err := db.Query(q, allArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*FileRow
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func splitNameExt(name string) (string, string) {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		return name, ""
	}
	return stem, ext
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// uniqueName returns desired, or "stem (2).ext", "stem (3).ext" ... if taken.
func (s *Server) uniqueName(db dbtx, owner int64, scope string, parentID *int64, desired string, excludeID int64) (string, error) {
	cond, pargs := parentCond(parentID)
	check := func(name string) (bool, error) {
		args := []any{owner, scope, name}
		args = append(args, pargs...)
		q := `SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND name=? AND ` + cond + ` AND trashed=0 AND id<>?`
		args = append(args, excludeID)
		var n int
		if err := db.QueryRow(q, args...).Scan(&n); err != nil {
			return false, err
		}
		return n == 0, nil
	}
	ok, err := check(desired)
	if err != nil || ok {
		return desired, err
	}
	stem, ext := splitNameExt(desired)
	for i := 2; i < 10000; i++ {
		suffix := fmt.Sprintf(" (%d)", i)
		candidate := stem + suffix + ext
		if len([]rune(candidate)) > 200 {
			candidate = truncRunes(stem, 200-len([]rune(suffix+ext))) + suffix + ext
		}
		ok, err := check(candidate)
		if err != nil {
			return "", err
		}
		if ok {
			return candidate, nil
		}
	}
	return "", errors.New("too many files with the same name")
}

func (s *Server) usernameByID(uid int64) (string, error) {
	var name string
	err := s.st.DB.QueryRow(`SELECT username FROM users WHERE id=?`, uid).Scan(&name)
	return name, err
}

// fsSafeName converts a logical name to a component that is valid on Windows and POSIX filesystems.
func fsSafeName(name string) string {
	repl := func(r rune) rune {
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			return '_'
		}
		if r < 0x20 {
			return -1
		}
		return r
	}
	out := strings.Map(repl, name)
	out = strings.TrimRight(out, ". ")
	if out == "" || out == "." || out == ".." {
		out = "_"
	}
	if reservedNames[strings.ToUpper(out)] {
		out = "_" + out
	}
	return out
}

// logicalDirComponents returns the fs-safe folder names from root to the parent folder (exclusive of the target).
func (s *Server) logicalDirComponents(owner int64, parentID *int64) ([]string, error) {
	var comps []string
	seen := 0
	for parentID != nil && seen < 128 {
		f, err := s.loadFile(s.st.DB, *parentID, owner)
		if err != nil {
			return nil, err
		}
		if !f.IsDir {
			return nil, errors.New("parent is not a folder")
		}
		comps = append([]string{fsSafeName(f.Name)}, comps...)
		parentID = f.ParentID
		seen++
	}
	return comps, nil
}

// physicalRelForNew chooses a new physical location inside the user's own folder (or encryption/<user> for vault).
// It never overwrites an existing file.
func (s *Server) physicalRelForNew(owner int64, scope string, parentID *int64, desiredName string) (string, error) {
	ownerName, err := s.usernameByID(owner)
	if err != nil {
		return "", err
	}
	comps, err := s.logicalDirComponents(owner, parentID)
	if err != nil {
		return "", err
	}
	base := ownerName
	if scope == scopeVault {
		base = path.Join("encryption", ownerName)
	}
	comps = append([]string{base}, comps...)
	dirRel := path.Join(comps...)
	fname := fsSafeName(desiredName)
	stem, ext := splitNameExt(fname)
	rel := path.Join(dirRel, fname)
	for i := 2; i < 10000; i++ {
		if _, err := os.Stat(s.absStorage(rel)); errors.Is(err, os.ErrNotExist) {
			break
		}
		rel = path.Join(dirRel, fmt.Sprintf("%s (%d)%s", stem, i, ext))
	}
	if _, err := s.safeStorage(dirRel); err != nil {
		return "", err
	}
	return rel, nil
}

const (
	scopeNormal = "normal"
	scopeVault  = "vault"
)

func validScope(scope string) bool { return scope == scopeNormal || scope == scopeVault }

func fileNameFromMime(name, mimeType string) string {
	if mimeType != "" {
		return mimeType
	}
	return detectMime(name)
}

// ---------- Handlers ----------

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	scope := q.Get("scope")
	if scope == "" {
		scope = scopeNormal
	}
	if !validScope(scope) {
		writeErr(w, 400, "bad_scope", "无效的空间")
		return
	}
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 0 {
			writeErr(w, 400, "bad_limit", "无效的分页参数")
			return
		}
		if n > 1000 {
			n = 1000
		}
		limit = n
	}
	offset := 0
	if raw := q.Get("offset"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 0 {
			writeErr(w, 400, "bad_offset", "无效的分页参数")
			return
		}
		offset = n
	}
	trashed := q.Get("trashed") == "1"
	if scope == scopeVault && !trashed {
		if !s.checkVaultAccess(w, r) {
			return
		}
	}
	sortKey := q.Get("sort")
	if sortKey == "" {
		sortKey = "name"
	}
	order := strings.ToLower(q.Get("order"))
	if order != "desc" {
		order = "asc"
	}
	dir := "ASC"
	if order == "desc" {
		dir = "DESC"
	}
	var orderExpr string
	switch sortKey {
	case "time":
		orderExpr = "updated_at " + dir + ", name COLLATE NOCASE ASC, id ASC"
	case "size":
		orderExpr = "size " + dir + ", name COLLATE NOCASE ASC, id ASC"
	default:
		sortKey = "name"
		orderExpr = "name COLLATE NOCASE " + dir + ", id " + dir
	}

	var items []*FileRow
	var total int
	var err error
	pageArgs := func(all []any) []any {
		if limit <= 0 {
			return all
		}
		return append(append([]any{}, all...), limit, offset)
	}
	if trashed {
		if e := s.st.DB.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND trashed=1 AND trash_root=1`, uid).Scan(&total); e != nil {
			writeErr(w, 500, "db_error", "读取回收站失败")
			return
		}
		query := `SELECT ` + fileCols + ` FROM files WHERE owner_id=? AND trashed=1 AND trash_root=1 ORDER BY trashed_at DESC, id DESC`
		if limit > 0 {
			query += ` LIMIT ? OFFSET ?`
		}
		rows, e := s.st.DB.Query(query, pageArgs([]any{uid})...)
		if e != nil {
			writeErr(w, 500, "db_error", "读取回收站失败")
			return
		}
		defer rows.Close()
		for rows.Next() {
			f, e := scanFile(rows)
			if e != nil {
				writeErr(w, 500, "db_error", "读取回收站失败")
				return
			}
			items = append(items, f)
		}
		err = rows.Err()
	} else {
		var parentID *int64
		if raw := q.Get("parent_id"); raw != "" && raw != "0" && raw != "null" {
			id, e := strconv.ParseInt(raw, 10, 64)
			if e != nil || id <= 0 {
				writeErr(w, 400, "bad_parent", "无效的目录")
				return
			}
			parent, e := s.loadFile(s.st.DB, id, uid)
			if e != nil || !parent.IsDir || parent.Trashed || parent.Scope != scope {
				writeErr(w, 404, "not_found", "目录不存在")
				return
			}
			if !s.checkAccess(w, sid, parent) {
				return
			}
			parentID = &id
		}
		cond, args := parentCond(parentID)
		countArgs := append([]any{uid, scope}, args...)
		if e := s.st.DB.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND `+cond+` AND trashed=0`, countArgs...).Scan(&total); e != nil {
			writeErr(w, 500, "db_error", "读取文件列表失败")
			return
		}
		query := `SELECT ` + fileCols + ` FROM files WHERE owner_id=? AND scope=? AND ` + cond + ` AND trashed=0 ORDER BY is_dir DESC, ` + orderExpr
		if limit > 0 {
			query += ` LIMIT ? OFFSET ?`
		}
		rows, e := s.st.DB.Query(query, pageArgs(countArgs)...)
		if e != nil {
			writeErr(w, 500, "db_error", "读取文件列表失败")
			return
		}
		defer rows.Close()
		for rows.Next() {
			f, e := scanFile(rows)
			if e != nil {
				writeErr(w, 500, "db_error", "读取文件列表失败")
				return
			}
			items = append(items, f)
		}
		err = rows.Err()
	}
	if err != nil {
		writeErr(w, 500, "db_error", "读取文件列表失败")
		return
	}
	if items == nil {
		items = []*FileRow{}
	}
	s.annotateFolderLocks(sid, items...)
	hasMore := limit > 0 && offset+len(items) < total
	writeJSON(w, 200, map[string]any{
		"items": items, "scope": scope, "sort": sortKey, "order": order,
		"total": total, "offset": offset, "limit": limit, "has_more": hasMore,
	})
}

func (s *Server) handleFilePath(w http.ResponseWriter, r *http.Request) {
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
	if f.Scope == scopeVault && !s.vaultUnlockedForRequest(r, uid) {
		writeErr(w, 423, "vault_locked", "加密空间已锁定")
		return
	}
	if !f.Trashed && !s.checkAccess(w, sid, f) {
		return
	}
	s.annotateFolderLocks(sid, f)
	type crumb struct {
		ID   *int64 `json:"id"`
		Name string `json:"name"`
	}
	rootName := "我的文件"
	if f.Scope == scopeVault {
		rootName = "加密文件"
	}
	crumbs := []crumb{{ID: nil, Name: rootName}}
	if f.Trashed {
		writeJSON(w, 200, map[string]any{"items": crumbs, "scope": f.Scope})
		return
	}
	// Build chain from f up to root. For a file, its path is its parent folder chain + itself.
	var chain []*FileRow
	cur := f
	for i := 0; cur != nil && i < 128; i++ {
		chain = append([]*FileRow{cur}, chain...)
		if cur.ParentID == nil {
			break
		}
		p, e := s.loadFile(s.st.DB, *cur.ParentID, uid)
		if e != nil {
			break
		}
		cur = p
	}
	for _, c := range chain {
		if c.IsDir {
			cid := c.ID
			crumbs = append(crumbs, crumb{ID: &cid, Name: c.Name})
		}
	}
	// If target is a file, the last crumb is its parent folder. Include the file itself? Frontend uses folder crumbs.
	writeJSON(w, 200, map[string]any{"items": crumbs, "scope": f.Scope, "file": f})
}

type createFolderReq struct {
	Name     string `json:"name"`
	ParentID *int64 `json:"parent_id"`
	Scope    string `json:"scope"`
}

func (s *Server) resolveParent(db dbtx, uid int64, scope string, parentID *int64) error {
	if parentID == nil {
		return nil
	}
	p, err := s.loadFile(db, *parentID, uid)
	if err != nil || !p.IsDir || p.Trashed || p.Scope != scope {
		return errors.New("目标目录不存在")
	}
	return nil
}

func (s *Server) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req createFolderReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	if req.Scope == "" {
		req.Scope = scopeNormal
	}
	if !validScope(req.Scope) {
		writeErr(w, 400, "bad_scope", "无效的空间")
		return
	}
	if req.Scope == scopeVault && !s.checkVaultAccess(w, r) {
		return
	}
	name := sanitizeName(req.Name)
	if name == "" {
		writeErr(w, 400, "invalid_name", "文件夹名称不能为空或包含非法字符")
		return
	}
	if err := s.resolveParent(s.st.DB, uid, req.Scope, req.ParentID); err != nil {
		writeErr(w, 404, "not_found", err.Error())
		return
	}
	if !s.checkParentLocked(w, sid, uid, req.ParentID) {
		return
	}
	s.storageMu.Lock()
	name, err := s.uniqueName(s.st.DB, uid, req.Scope, req.ParentID, name, 0)
	if err != nil {
		s.storageMu.Unlock()
		writeErr(w, 500, "db_error", "创建文件夹失败")
		return
	}
	now := time.Now().Unix()
	res, err := s.st.DB.Exec(`INSERT INTO files(owner_id, scope, parent_id, name, is_dir, mime, created_at, updated_at) VALUES(?,?,?,?,1,'inode/directory',?,?)`, uid, req.Scope, nullableID(req.ParentID), name, now, now)
	s.storageMu.Unlock()
	if err != nil {
		writeErr(w, 500, "db_error", "创建文件夹失败")
		return
	}
	id, _ := res.LastInsertId()
	f, _ := s.loadFile(s.st.DB, id, uid)
	writeJSON(w, 201, map[string]any{"file": f})
}

func (s *Server) handleRenameFile(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "bad_id", "无效的文件编号")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	name := sanitizeName(req.Name)
	if name == "" {
		writeErr(w, 400, "invalid_name", "名称不能为空或包含非法字符")
		return
	}
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.Scope == scopeVault && !s.checkVaultAccess(w, r) {
		return
	}
	if f.Trashed {
		writeErr(w, 409, "trashed", "回收站中的文件不能重命名，请先还原")
		return
	}
	if !s.checkParentChainAccess(w, sid, f) {
		return
	}
	if name == f.Name {
		writeJSON(w, 200, map[string]any{"file": f})
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	cond, args := parentCond(f.ParentID)
	var n int
	q := `SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND name=? AND ` + cond + ` AND trashed=0 AND id<>?`
	all := append([]any{uid, f.Scope, name}, args...)
	all = append(all, id)
	if err := s.st.DB.QueryRow(q, all...).Scan(&n); err != nil {
		writeErr(w, 500, "db_error", "重命名失败")
		return
	}
	if n > 0 {
		writeErr(w, 409, "name_conflict", "当前目录下已存在同名文件")
		return
	}
	if _, err := s.st.DB.Exec(`UPDATE files SET name=?, updated_at=? WHERE id=? AND owner_id=?`, name, time.Now().Unix(), id, uid); err != nil {
		writeErr(w, 500, "db_error", "重命名失败")
		return
	}
	f, _ = s.loadFile(s.st.DB, id, uid)
	writeJSON(w, 200, map[string]any{"file": f})
}

func (s *Server) isDescendant(candidateID, ancestorID int64) bool {
	// Owner-agnostic traversal by id alone.
	cur := candidateID
	for i := 0; i < 128; i++ {
		var parent sql.NullInt64
		err := s.st.DB.QueryRow(`SELECT parent_id FROM files WHERE id=?`, cur).Scan(&parent)
		if err != nil || !parent.Valid {
			return false
		}
		if parent.Int64 == ancestorID {
			return true
		}
		cur = parent.Int64
	}
	return false
}

func (s *Server) handleMoveFile(w http.ResponseWriter, r *http.Request) {
	sid, uid, username, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		ParentID *int64 `json:"parent_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.Scope == scopeVault && !s.checkVaultAccess(w, r) {
		return
	}
	if f.Trashed {
		writeErr(w, 409, "trashed", "回收站中的文件不能移动")
		return
	}
	if !s.checkParentChainAccess(w, sid, f) {
		return
	}
	if req.ParentID != nil {
		if *req.ParentID == id || (*req.ParentID != 0 && s.isDescendant(*req.ParentID, id)) {
			writeErr(w, 400, "invalid_move", "不能把文件夹移动到它自己或子目录中")
			return
		}
	}
	if err := s.resolveParent(s.st.DB, uid, f.Scope, req.ParentID); err != nil {
		writeErr(w, 404, "not_found", err.Error())
		return
	}
	if !s.checkParentLocked(w, sid, uid, req.ParentID) {
		return
	}
	if req.ParentID == nil && f.ParentID == nil {
		writeJSON(w, 200, map[string]any{"file": f})
		return
	}
	if req.ParentID != nil && f.ParentID != nil && *req.ParentID == *f.ParentID {
		writeJSON(w, 200, map[string]any{"file": f})
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	cond, args := parentCond(req.ParentID)
	var n int
	q := `SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND name=? AND ` + cond + ` AND trashed=0 AND id<>?`
	all := append([]any{uid, f.Scope, f.Name}, args...)
	all = append(all, id)
	if err := s.st.DB.QueryRow(q, all...).Scan(&n); err != nil {
		writeErr(w, 500, "db_error", "移动失败")
		return
	}
	if n > 0 {
		writeErr(w, 409, "name_conflict", "目标目录下已存在同名文件")
		return
	}
	if !validUsername(username) {
		writeErr(w, 400, "bad_username", "用户名无效")
		return
	}
	// Keep the physical storage layout in sync with the logical move.
	if err := s.relocateSubtree(uid, username, f, req.ParentID, f.Name); err != nil {
		s.log.Printf("relocate on move failed: user=%d file=%d: %v", uid, id, err)
		writeErr(w, 500, "storage_error", "移动文件存储位置失败："+err.Error())
		return
	}
	if _, err := s.st.DB.Exec(`UPDATE files SET parent_id=?, updated_at=? WHERE id=? AND owner_id=?`, nullableID(req.ParentID), time.Now().Unix(), id, uid); err != nil {
		writeErr(w, 500, "db_error", "移动失败")
		return
	}
	f, _ = s.loadFile(s.st.DB, id, uid)
	writeJSON(w, 200, map[string]any{"file": f})
}

func (s *Server) cloneFile(tx *sql.Tx, src *FileRow, dstParent *int64, parentOwner int64, now int64) (int64, error) {
	name, err := s.uniqueName(tx, src.OwnerID, src.Scope, dstParent, src.Name, 0)
	if err != nil {
		return 0, err
	}
	if src.IsDir {
		res, err := tx.Exec(`INSERT INTO files(owner_id, scope, parent_id, name, is_dir, mime, created_at, updated_at, is_ref) VALUES(?,?,?,?,1,'inode/directory',?,?,1)`, src.OwnerID, src.Scope, nullableID(dstParent), name, now, now)
		if err != nil {
			return 0, err
		}
		newID, _ := res.LastInsertId()
		children, err := s.listChildren(tx, src.OwnerID, src.Scope, &src.ID, false)
		if err != nil {
			return 0, err
		}
		for _, c := range children {
			if _, err := s.cloneFile(tx, c, &newID, parentOwner, now); err != nil {
				return 0, err
			}
		}
		return newID, nil
	}
	if _, err := tx.Exec(`UPDATE blobs SET ref_count=ref_count+1 WHERE owner_id=? AND scope=? AND sha256=?`, src.OwnerID, src.Scope, src.BlobID); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO files(owner_id, scope, parent_id, name, is_dir, size, mime, sha256, blob_id, storage_path, created_at, updated_at, is_ref) VALUES(?,?,?,?,0,?,?,?,?,?,?,?,1)`,
		src.OwnerID, src.Scope, nullableID(dstParent), name, src.Size, src.Mime, src.SHA256, src.BlobID, src.StoragePath, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Server) handleCopyFile(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var req struct {
		ParentID *int64 `json:"parent_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.Scope == scopeVault && !s.checkVaultAccess(w, r) {
		return
	}
	if f.Trashed {
		writeErr(w, 409, "trashed", "回收站中的文件不能复制")
		return
	}
	if !s.checkAccess(w, sid, f) {
		return
	}
	if req.ParentID != nil {
		if *req.ParentID == id || s.isDescendant(*req.ParentID, id) {
			writeErr(w, 400, "invalid_copy", "不能把文件夹复制到它自己或子目录中")
			return
		}
	}
	if err := s.resolveParent(s.st.DB, uid, f.Scope, req.ParentID); err != nil {
		writeErr(w, 404, "not_found", err.Error())
		return
	}
	if !s.checkParentLocked(w, sid, uid, req.ParentID) {
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	tx, err := s.st.DB.Begin()
	if err != nil {
		writeErr(w, 500, "db_error", "复制失败")
		return
	}
	now := time.Now().Unix()
	newID, err := s.cloneFile(tx, f, req.ParentID, uid, now)
	if err != nil {
		_ = tx.Rollback()
		writeErr(w, 500, "db_error", "复制失败")
		return
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, 500, "db_error", "复制失败")
		return
	}
	nf, _ := s.loadFile(s.st.DB, newID, uid)
	writeJSON(w, 201, map[string]any{"file": nf})
}

// subtreeWithRoot collects f and all descendants (regardless of trash state).
func (s *Server) subtreeWithRoot(root *FileRow) ([]*FileRow, error) {
	out := []*FileRow{root}
	if !root.IsDir {
		return out, nil
	}
	queue := []*FileRow{root}
	seen := map[int64]bool{root.ID: true}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		rows, err := s.st.DB.Query(`SELECT `+fileCols+` FROM files WHERE owner_id=? AND parent_id=?`, root.OwnerID, cur.ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			c, err := scanFile(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if seen[c.ID] {
				continue
			}
			seen[c.ID] = true
			out = append(out, c)
			if c.IsDir {
				queue = append(queue, c)
			}
		}
		rows.Close()
	}
	return out, nil
}

// reconcileBlobLocked moves physical files between active folders and litter according to active references.
// Caller must hold storageMu. Blob rows are updated in place.
func (s *Server) reconcileBlobLocked(owner int64, scope, sha string) {
	var storagePath string
	err := s.st.DB.QueryRow(`SELECT storage_path FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, owner, scope, sha).Scan(&storagePath)
	if err != nil {
		return
	}
	var activeCount int
	var activeFileID int64
	err = s.st.DB.QueryRow(`SELECT COUNT(*), COALESCE(MIN(id),0) FROM files WHERE owner_id=? AND scope=? AND blob_id=? AND trashed=0`, owner, scope, sha).Scan(&activeCount, &activeFileID)
	if err != nil {
		return
	}
	inLitter := strings.HasPrefix(filepath.ToSlash(storagePath), "litter/")
	if activeCount == 0 && !inLitter {
		// No active references: park the physical file in the shared litter folder.
		userName, err := s.usernameByID(owner)
		if err != nil {
			return
		}
		destRel := path.Join("litter", userName, fmt.Sprintf("%s_%s", scope, sha))
		// make destination unique if a different file occupies it
		for i := 2; i < 1000; i++ {
			if _, err := os.Stat(s.absStorage(destRel)); errors.Is(err, os.ErrNotExist) {
				break
			}
			destRel = path.Join("litter", userName, fmt.Sprintf("%s_%s_%d", scope, sha, i))
		}
		if err := moveFileSafe(s.absStorage(storagePath), s.absStorage(destRel)); err == nil {
			_, _ = s.st.DB.Exec(`UPDATE blobs SET storage_path=? WHERE owner_id=? AND scope=? AND sha256=?`, destRel, owner, scope, sha)
			_, _ = s.st.DB.Exec(`UPDATE files SET storage_path=? WHERE owner_id=? AND scope=? AND blob_id=?`, destRel, owner, scope, sha)
		}
		return
	}
	if activeCount > 0 && inLitter {
		// Restore physical file back into the owner's active directory.
		f, err := s.loadFile(s.st.DB, activeFileID, owner)
		if err != nil {
			return
		}
		destRel, err := s.physicalRelForNew(owner, scope, f.ParentID, f.Name)
		if err != nil {
			return
		}
		if err := moveFileSafe(s.absStorage(storagePath), s.absStorage(destRel)); err != nil {
			s.log.Printf("restore physical file failed: %v", err)
			return
		}
		_, _ = s.st.DB.Exec(`UPDATE blobs SET storage_path=? WHERE owner_id=? AND scope=? AND sha256=?`, destRel, owner, scope, sha)
		_, _ = s.st.DB.Exec(`UPDATE files SET storage_path=? WHERE owner_id=? AND scope=? AND blob_id=?`, destRel, owner, scope, sha)
	}
}

func moveFileSafe(src, dst string) error {
	if src == dst {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-device fallback: never expected on the same volume, but keep it robust.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	tmp := dst + ".moving"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := copyStream(out, in); err != nil {
		out.Close()
		in.Close()
		os.Remove(tmp)
		return err
	}
	// Close the source before deleting it: Windows refuses to unlink an open file.
	if err := in.Close(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Remove(src)
}

func (s *Server) handleTrashFile(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.Scope == scopeVault && !s.checkVaultAccess(w, r) {
		return
	}
	if f.Trashed {
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}
	if !s.checkParentChainAccess(w, sid, f) {
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	sub, err := s.subtreeWithRoot(f)
	if err != nil {
		writeErr(w, 500, "db_error", "移入回收站失败")
		return
	}
	now := time.Now().Unix()
	tx, err := s.st.DB.Begin()
	if err != nil {
		writeErr(w, 500, "db_error", "移入回收站失败")
		return
	}
	blobs := map[string]bool{}
	for _, n := range sub {
		if n.ID == f.ID {
			_, err = tx.Exec(`UPDATE files SET trashed=1, trash_root=1, trashed_at=?, trashed_from_parent=?, updated_at=? WHERE id=? AND owner_id=?`, now, nullableID(f.ParentID), now, n.ID, uid)
		} else {
			_, err = tx.Exec(`UPDATE files SET trashed=1, trash_root=0, trashed_at=?, trashed_from_parent=NULL, updated_at=? WHERE id=? AND owner_id=?`, now, now, n.ID, uid)
		}
		if err != nil {
			_ = tx.Rollback()
			writeErr(w, 500, "db_error", "移入回收站失败")
			return
		}
		if !n.IsDir && n.BlobID != "" {
			blobs[n.BlobID] = true
		}
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, 500, "db_error", "移入回收站失败")
		return
	}
	for sha := range blobs {
		s.reconcileBlobLocked(uid, f.Scope, sha)
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleRestoreFile(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil || !f.Trashed || !f.TrashRoot {
		writeErr(w, 404, "not_found", "回收站项目不存在")
		return
	}
	if f.Scope == scopeVault && !s.checkVaultAccess(w, r) {
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	dest := f.TrashedFromParent
	if dest != nil {
		if _, err := s.loadFile(s.st.DB, *dest, uid); err != nil {
			dest = nil
		}
	}
	// If original parent has been trashed itself, restore to root.
	if dest != nil {
		p, err := s.loadFile(s.st.DB, *dest, uid)
		if err != nil || p.Trashed || !p.IsDir || p.Scope != f.Scope {
			dest = nil
		} else if !s.checkAccess(w, sid, p) {
			return
		}
	}
	name, err := s.uniqueName(s.st.DB, uid, f.Scope, dest, f.Name, f.ID)
	if err != nil {
		writeErr(w, 500, "db_error", "还原失败")
		return
	}
	sub, err := s.subtreeWithRoot(f)
	if err != nil {
		writeErr(w, 500, "db_error", "还原失败")
		return
	}
	tx, err := s.st.DB.Begin()
	if err != nil {
		writeErr(w, 500, "db_error", "还原失败")
		return
	}
	now := time.Now().Unix()
	blobs := map[string]bool{}
	for _, n := range sub {
		if n.ID == f.ID {
			_, err = tx.Exec(`UPDATE files SET parent_id=?, name=?, trashed=0, trash_root=0, trashed_at=0, trashed_from_parent=NULL, updated_at=? WHERE id=? AND owner_id=?`, nullableID(dest), name, now, n.ID, uid)
		} else {
			_, err = tx.Exec(`UPDATE files SET trashed=0, trash_root=0, trashed_at=0, trashed_from_parent=NULL, updated_at=? WHERE id=? AND owner_id=?`, now, n.ID, uid)
		}
		if err != nil {
			_ = tx.Rollback()
			writeErr(w, 500, "db_error", "还原失败")
			return
		}
		if !n.IsDir && n.BlobID != "" {
			blobs[n.BlobID] = true
		}
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, 500, "db_error", "还原失败")
		return
	}
	for sha := range blobs {
		s.reconcileBlobLocked(uid, f.Scope, sha)
	}
	nf, _ := s.loadFile(s.st.DB, id, uid)
	writeJSON(w, 200, map[string]any{"file": nf})
}

// deletePermanentLocked removes a subtree from metadata and blob storage. Caller must hold storageMu.
func (s *Server) deletePermanentLocked(uid int64, f *FileRow) error {
	sub, err := s.subtreeWithRoot(f)
	if err != nil {
		return err
	}
	tx, err := s.st.DB.Begin()
	if err != nil {
		return err
	}
	ids := make(map[int64]bool, len(sub))
	blobSet := map[string]bool{}
	for _, n := range sub {
		ids[n.ID] = true
		if !n.IsDir && n.BlobID != "" {
			blobSet[n.BlobID] = true
		}
	}
	for id := range ids {
		if _, err := tx.Exec(`DELETE FROM files WHERE id=? AND owner_id=?`, id, uid); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	var removePaths []string
	for sha := range blobSet {
		var remaining int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND scope=? AND blob_id=?`, uid, f.Scope, sha).Scan(&remaining); err != nil {
			_ = tx.Rollback()
			return err
		}
		if remaining == 0 {
			var sp string
			_ = tx.QueryRow(`SELECT storage_path FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, f.Scope, sha).Scan(&sp)
			if sp != "" {
				removePaths = append(removePaths, sp)
			}
			if _, err := tx.Exec(`DELETE FROM blobs WHERE owner_id=? AND scope=? AND sha256=?`, uid, f.Scope, sha); err != nil {
				_ = tx.Rollback()
				return err
			}
		} else {
			if _, err := tx.Exec(`UPDATE blobs SET ref_count=? WHERE owner_id=? AND scope=? AND sha256=?`, remaining, uid, f.Scope, sha); err != nil {
				_ = tx.Rollback()
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, rel := range removePaths {
		if abs, err := s.safeStorage(rel); err == nil {
			_ = os.Remove(abs)
		}
	}
	// Remove now-empty physical folders lazily (never the root or user top folder).
	return nil
}

func (s *Server) handleDeletePermanent(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	f, err := s.loadFile(s.st.DB, id, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.Scope == scopeVault && !s.checkVaultAccess(w, r) {
		return
	}
	if !f.Trashed && !s.checkParentChainAccess(w, sid, f) {
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	if err := s.deletePermanentLocked(uid, f); err != nil {
		writeErr(w, 500, "db_error", "永久删除失败")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	_, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if !s.checkVaultAccess(w, r) {
		return
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	rows, err := s.st.DB.Query(`SELECT `+fileCols+` FROM files WHERE owner_id=? AND trashed=1 AND trash_root=1 ORDER BY trashed_at ASC`, uid)
	if err != nil {
		writeErr(w, 500, "db_error", "清空回收站失败")
		return
	}
	var roots []*FileRow
	for rows.Next() {
		f, e := scanFile(rows)
		if e == nil {
			roots = append(roots, f)
		}
	}
	rows.Close()
	// delete files before empty vault trash as well only when vault is unlocked; normal items always go.
	for _, f := range roots {
		if f.Scope == scopeVault && !s.vaultUnlockedForRequest(r, uid) {
			continue
		}
		_ = s.deletePermanentLocked(uid, f)
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleSystemStats(w http.ResponseWriter, r *http.Request) {
	_, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	total, used, free, err := diskUsage(s.cfg.StorageRoot)
	if err != nil {
		writeErr(w, 500, "disk_error", "无法读取磁盘空间")
		return
	}
	var userBytes, allBytes, fileCount, trashCount int64
	_ = s.st.DB.QueryRow(`SELECT COALESCE(SUM(size),0) FROM blobs WHERE owner_id=? AND ref_count>0`, uid).Scan(&userBytes)
	_ = s.st.DB.QueryRow(`SELECT COALESCE(SUM(size),0) FROM blobs WHERE ref_count>0`).Scan(&allBytes)
	_ = s.st.DB.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND is_dir=0 AND trashed=0`, uid).Scan(&fileCount)
	_ = s.st.DB.QueryRow(`SELECT COUNT(*) FROM files WHERE owner_id=? AND is_dir=0 AND trashed=1`, uid).Scan(&trashCount)
	ratio := 0.0
	if total > 0 {
		ratio = float64(used) / float64(total)
	}
	writeJSON(w, 200, map[string]any{
		"disk_total": total, "disk_used": used, "disk_free": free, "disk_usage_ratio": ratio,
		"user_bytes": userBytes, "firefly_bytes": allBytes, "file_count": fileCount, "trash_count": trashCount,
	})
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	if _, _, _, ok := s.requireUser(w, r); !ok {
		return
	}
	writeJSON(w, 200, map[string]any{
		"version": "1.0.0",
		"ffmpeg":  s.ffmpegPath != "",
		"hls":     s.ffmpegPath != "",
		"chunk_rules": map[string]any{
			"small_below": 20 << 20, "medium_below": 500 << 20,
			"small_chunk": "whole", "medium_chunk": 4 << 20, "large_chunk": 8 << 20,
			"concurrency": 4, "retries": 3,
		},
	})
}

// sortedStrings is used in tests and file listings.
func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

var _ = mime.TypeByExtension
