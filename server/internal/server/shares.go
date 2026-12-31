package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type shareRow struct {
	ID           int64  `json:"id"`
	Token        string `json:"token"`
	FileID       int64  `json:"file_id"`
	OwnerID      int64  `json:"-"`
	ExpiresAt    int64  `json:"expires_at"`
	HasPassword  bool   `json:"has_password"`
	PasswordHash string `json:"-"`
	CreatedAt    int64  `json:"created_at"`
	Visits       int64  `json:"visits"`
	Downloads    int64  `json:"downloads"`
	FileName     string `json:"file_name"`
	FileSize     int64  `json:"file_size"`
	FileMime     string `json:"file_mime"`
	FilePath     string `json:"-"`
	Expired      bool   `json:"expired"`
	Path         string `json:"path"`
}

func (s *Server) shareSecret() []byte {
	v, _ := s.st.GetMeta("share_secret")
	return []byte(v)
}

func (s *Server) shareGrant(token string, exp int64) string {
	mac := hmac.New(sha256.New, s.shareSecret())
	mac.Write([]byte(token + "|" + strconv.FormatInt(exp, 10)))
	return fmt.Sprintf("%d.%s", exp, hex.EncodeToString(mac.Sum(nil)))
}

func (s *Server) verifyShareGrant(token, value string) bool {
	parts := strings.SplitN(value, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || exp < time.Now().Unix() {
		return false
	}
	expected := s.shareGrant(token, exp)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(value)) == 1
}

func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	sid, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		FileID         int64  `json:"file_id"`
		ExpiresInHours int64  `json:"expires_in_hours"`
		Password       string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	f, err := s.loadFile(s.st.DB, req.FileID, uid)
	if err != nil {
		writeErr(w, 404, "not_found", "文件不存在")
		return
	}
	if f.IsDir {
		writeErr(w, 400, "is_dir", "首版仅支持分享单个文件，不支持文件夹")
		return
	}
	if f.Trashed {
		writeErr(w, 409, "trashed", "回收站中的文件不能分享")
		return
	}
	if f.Scope == scopeVault {
		writeErr(w, 400, "vault_not_shareable", "加密空间的文件不支持生成公开分享链接")
		return
	}
	if !s.checkAccess(w, sid, f) {
		return
	}
	if req.ExpiresInHours < 0 || req.ExpiresInHours > 24*365*5 {
		writeErr(w, 400, "bad_expiry", "有效期无效")
		return
	}
	if len(req.Password) > 72 {
		writeErr(w, 400, "bad_password", "分享密码最长 72 位")
		return
	}
	var hash string
	if req.Password != "" {
		b, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			writeErr(w, 500, "server_error", "设置密码失败")
			return
		}
		hash = string(b)
	}
	var expiresAt int64
	if req.ExpiresInHours > 0 {
		expiresAt = time.Now().Unix() + req.ExpiresInHours*3600
	}
	token := randomToken(18)
	now := time.Now().Unix()
	res, err := s.st.DB.Exec(`INSERT INTO shares(token, file_id, owner_id, expires_at, password_hash, created_at) VALUES(?,?,?,?,?,?)`, token, f.ID, uid, expiresAt, hash, now)
	if err != nil {
		writeErr(w, 500, "db_error", "创建分享失败")
		return
	}
	id, _ := res.LastInsertId()
	s.log.Printf("share created: user=%d file=%d share=%d expires=%d password=%v", uid, f.ID, id, expiresAt, hash != "")
	writeJSON(w, 201, map[string]any{"share": shareRow{
		ID: id, Token: token, FileID: f.ID, ExpiresAt: expiresAt, HasPassword: hash != "", CreatedAt: now,
		FileName: f.Name, FileSize: f.Size, FileMime: f.Mime, Path: "/s/" + token,
	}})
}

func (s *Server) handleListShares(w http.ResponseWriter, r *http.Request) {
	_, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	rows, err := s.st.DB.Query(`SELECT sh.id, sh.token, sh.file_id, sh.owner_id, sh.expires_at, sh.password_hash, sh.created_at, sh.visits, sh.downloads,
		COALESCE(f.name,'(文件已删除)'), COALESCE(f.size,0), COALESCE(f.mime,''), COALESCE(f.trashed,0)
		FROM shares sh LEFT JOIN files f ON f.id=sh.file_id AND f.owner_id=sh.owner_id
		WHERE sh.owner_id=? ORDER BY sh.created_at DESC, sh.id DESC`, uid)
	if err != nil {
		writeErr(w, 500, "db_error", "读取分享列表失败")
		return
	}
	defer rows.Close()
	now := time.Now().Unix()
	out := []shareRow{}
	for rows.Next() {
		var sh shareRow
		var pw string
		var trashed int
		if err := rows.Scan(&sh.ID, &sh.Token, &sh.FileID, &sh.OwnerID, &sh.ExpiresAt, &pw, &sh.CreatedAt, &sh.Visits, &sh.Downloads, &sh.FileName, &sh.FileSize, &sh.FileMime, &trashed); err != nil {
			continue
		}
		sh.HasPassword = pw != ""
		sh.Expired = (sh.ExpiresAt > 0 && sh.ExpiresAt <= now) || trashed != 0
		sh.Path = "/s/" + sh.Token
		out = append(out, sh)
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

func (s *Server) handleDeleteShare(w http.ResponseWriter, r *http.Request) {
	_, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	res, err := s.st.DB.Exec(`DELETE FROM shares WHERE id=? AND owner_id=?`, id, uid)
	if err != nil {
		writeErr(w, 500, "db_error", "取消分享失败")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, 404, "not_found", "分享不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) loadShare(token string) (*shareRow, *FileRow, error) {
	var sh shareRow
	var pw string
	err := s.st.DB.QueryRow(`SELECT id, token, file_id, owner_id, expires_at, password_hash, created_at, visits, downloads FROM shares WHERE token=?`, token).
		Scan(&sh.ID, &sh.Token, &sh.FileID, &sh.OwnerID, &sh.ExpiresAt, &pw, &sh.CreatedAt, &sh.Visits, &sh.Downloads)
	if err != nil {
		return nil, nil, err
	}
	sh.HasPassword = pw != ""
	sh.PasswordHash = pw
	f, err := s.loadFile(s.st.DB, sh.FileID, sh.OwnerID)
	if err != nil {
		return &sh, nil, err
	}
	return &sh, f, nil
}

func shareCookieName(token string) string {
	if len(token) > 10 {
		token = token[:10]
	}
	return "ffshare_" + token
}

func shareStateReason(sh *shareRow, f *FileRow) (int, string) {
	now := time.Now().Unix()
	if sh.ExpiresAt > 0 && sh.ExpiresAt <= now {
		return http.StatusGone, "分享链接已过期"
	}
	if f == nil || f.Trashed || f.Scope != scopeNormal || f.IsDir {
		return http.StatusGone, "分享的文件不存在或已被删除"
	}
	return 0, ""
}

// GET /s/{token}
func (s *Server) handleShareGet(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	sh, f, err := s.loadShare(token)
	if err != nil {
		s.renderShareMessage(w, http.StatusNotFound, "链接不存在", "这个分享链接不存在或已被取消。")
		return
	}
	if code, reason := shareStateReason(sh, f); code != 0 {
		s.renderShareMessage(w, code, "无法访问", reason)
		return
	}
	if sh.PasswordHash != "" {
		granted := false
		if c, cerr := r.Cookie(shareCookieName(token)); cerr == nil && s.verifyShareGrant(token, c.Value) {
			granted = true
		}
		if !granted {
			s.renderSharePassword(w, sh, f, http.StatusOK, "")
			return
		}
	}
	if r.Method == http.MethodHead {
		r = r.Clone(r.Context())
	}
	download := r.URL.Query().Get("download") == "1"
	inline := !download
	ctype := f.Mime
	if ctype == "" {
		ctype = detectMime(f.Name)
	}
	disp := "attachment"
	if inline {
		if safe := inlineContentType(f.Name, ctype); safe != "" {
			ctype = safe
			disp = "inline"
		}
	}
	abs, aerr := s.safeStorage(f.StoragePath)
	if aerr != nil {
		s.renderShareMessage(w, http.StatusNotFound, "无法访问", "文件存储位置无效。")
		return
	}
	file, oerr := os.Open(abs)
	if oerr != nil {
		s.renderShareMessage(w, http.StatusNotFound, "文件丢失", "分享的文件内容已丢失。")
		return
	}
	defer file.Close()
	// Count visits once per page/stream opening, not for every Range request from a video player.
	if r.Header.Get("Range") == "" {
		_, _ = s.st.DB.Exec(`UPDATE shares SET visits=visits+1 WHERE id=?`, sh.ID)
		if download {
			_, _ = s.st.DB.Exec(`UPDATE shares SET downloads=downloads+1 WHERE id=?`, sh.ID)
		}
	}
	if cd := r.URL.Query().Get("dl"); cd == "1" {
		disp = "attachment"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", contentDisposition(disp, f.Name))
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'")
	http.ServeContent(w, r, "", time.Unix(f.UpdatedAt, 0), file)
}

// POST /s/{token}
func (s *Server) handleSharePost(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	sh, f, err := s.loadShare(token)
	if err != nil {
		s.renderShareMessage(w, http.StatusNotFound, "链接不存在", "这个分享链接不存在或已被取消。")
		return
	}
	if code, reason := shareStateReason(sh, f); code != 0 {
		s.renderShareMessage(w, code, "无法访问", reason)
		return
	}
	_ = r.ParseForm()
	pw := r.FormValue("password")
	if bcrypt.CompareHashAndPassword([]byte(sh.PasswordHash), []byte(pw)) != nil {
		time.Sleep(250 * time.Millisecond)
		s.renderSharePassword(w, sh, f, http.StatusUnauthorized, "密码错误，请重试")
		return
	}
	exp := time.Now().Add(time.Hour).Unix()
	http.SetCookie(w, &http.Cookie{
		Name: shareCookieName(token), Value: s.shareGrant(token, exp), Path: "/s/" + token,
		MaxAge: 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/s/"+url.PathEscape(token), http.StatusSeeOther)
}

func sharePageHTML(title, body string) string {
	return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + html.EscapeString(title) + ` · Firefly</title>
<style>
:root{color-scheme:dark}*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;color:#e8edf5;background:radial-gradient(1000px 600px at 15% 0%,rgba(255,176,32,.16),transparent 60%),radial-gradient(800px 500px at 100% 100%,rgba(90,140,255,.12),transparent 60%),#090d13}
.card{width:100%;max-width:460px;background:rgba(18,24,34,.88);border:1px solid rgba(255,255,255,.08);border-radius:22px;padding:34px 30px;box-shadow:0 30px 80px rgba(0,0,0,.45);backdrop-filter:blur(18px)}
.logo{display:flex;align-items:center;gap:10px;font-weight:700;letter-spacing:.5px;margin-bottom:22px}.dot{width:30px;height:30px;border-radius:50%;background:radial-gradient(circle at 35% 35%,#fff3c4,#ffb020 55%,#b96a00);box-shadow:0 0 24px rgba(255,176,32,.65)}
h1{font-size:21px;margin:0 0 8px}p{margin:0 0 16px;color:#9aa8bb;line-height:1.65;font-size:14px;word-break:break-all}
.meta{display:flex;gap:8px;flex-wrap:wrap;margin-bottom:20px}.chip{font-size:12px;color:#c7d2e2;background:rgba(255,255,255,.06);border:1px solid rgba(255,255,255,.07);padding:5px 10px;border-radius:99px}
label{display:block;font-size:12px;color:#9aa8bb;margin-bottom:7px}input{width:100%;padding:12px 14px;border-radius:12px;border:1px solid rgba(255,255,255,.12);background:#0c121b;color:#fff;font-size:15px;outline:none}input:focus{border-color:#ffb020;box-shadow:0 0 0 3px rgba(255,176,32,.18)}
button{width:100%;margin-top:14px;padding:12px;border:0;border-radius:12px;background:linear-gradient(135deg,#ffc24a,#ff9f1a);color:#1a1204;font-size:15px;font-weight:700;cursor:pointer}button:hover{filter:brightness(1.05)}
.error{margin:12px 0 0;padding:10px 12px;border-radius:10px;background:rgba(255,86,86,.12);border:1px solid rgba(255,86,86,.3);color:#ff9b9b;font-size:13px}
.foot{margin-top:22px;font-size:12px;color:#637187;text-align:center}
</style></head><body><div class="card"><div class="logo"><span class="dot"></span>Firefly 网盘</div>` + body + `<div class="foot">由 Firefly 自托管网盘安全分享</div></div></body></html>`
}

func (s *Server) renderShareMessage(w http.ResponseWriter, status int, title, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	body := `<h1>` + html.EscapeString(title) + `</h1><p>` + html.EscapeString(msg) + `</p>`
	_, _ = w.Write([]byte(sharePageHTML("Firefly 分享", body)))
}

func (s *Server) renderSharePassword(w http.ResponseWriter, sh *shareRow, f *FileRow, status int, errMsg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	action := "/s/" + url.PathEscape(sh.Token)
	expiry := "永久有效"
	if sh.ExpiresAt > 0 {
		expiry = "有效期至 " + time.Unix(sh.ExpiresAt, 0).Format("2006-01-02 15:04")
	}
	errHTML := ""
	if errMsg != "" {
		errHTML = `<div class="error">` + html.EscapeString(errMsg) + `</div>`
	}
	body := `<h1>此分享受密码保护</h1><p>` + html.EscapeString(f.Name) + `</p>
<div class="meta"><span class="chip">` + html.EscapeString(humanSize(f.Size)) + `</span><span class="chip">` + html.EscapeString(expiry) + `</span></div>
<form method="post" action="` + action + `"><label for="pw">请输入分享密码</label><input id="pw" name="password" type="password" autocomplete="off" autofocus placeholder="分享密码">` + errHTML + `<button type="submit">验证并查看文件</button></form>`
	_, _ = w.Write([]byte(sharePageHTML("Firefly 加密分享", body)))
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

var _ = mime.TypeByExtension
var _ = strings.TrimSpace
