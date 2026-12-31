package server

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var usernameRe = regexp.MustCompile(`^[\p{L}\p{N}_-]{1,32}$`)
var reservedNames = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true, "LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true, "ENCRYPTION": true, "LITTER": true}

func validUsername(name string) bool {
	if !usernameRe.MatchString(name) {
		return false
	}
	return !reservedNames[strings.ToUpper(name)]
}

func validToken(tok string) bool {
	if len(tok) < 1 || len(tok) > 72 {
		return false
	}
	for _, r := range tok {
		if r < 0x20 || r == 0x7f || r == ' ' {
			return false
		}
	}
	return strings.TrimSpace(tok) == tok
}

func (s *Server) seed() error {
	var n int
	if err := s.st.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		hash, err := bcrypt.GenerateFromPassword([]byte("1"), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		if _, err := s.st.DB.Exec(`INSERT INTO users(username, token_hash, created_at) VALUES(?,?,?)`, "1", string(hash), time.Now().Unix()); err != nil {
			return err
		}
		s.ensureUserDirs("1")
		s.log.Printf("seeded test account username=1 token=1 (please change it in production)")
	}
	// Persistent secret for signing share grants.
	if secret, _ := s.st.GetMeta("share_secret"); secret == "" {
		_ = s.st.SetMeta("share_secret", randomToken(32))
	}
	return nil
}

type authReq struct {
	Username string `json:"username"`
	Token    string `json:"token"`
	Token2   string `json:"token2"`
	Email    string `json:"email"`
	Code     string `json:"code"`
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request, userID int64, username string) (string, error) {
	raw := randomToken(32)
	id := sha256Hex([]byte(raw))
	now := time.Now().Unix()
	exp := now + 30*24*3600
	if _, err := s.st.DB.Exec(`INSERT INTO sessions(id, user_id, expires_at, vault_until, created_at) VALUES(?,?,?,?,?)`, id, userID, exp, 0, now); err != nil {
		return "", err
	}
	// opportunistically clean old sessions
	_, _ = s.st.DB.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    raw,
		Path:     "/",
		MaxAge:   30 * 24 * 3600,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	return raw, nil
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req authReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if !validUsername(req.Username) {
		writeErr(w, 400, "invalid_username", "用户名只能包含中英文、数字、下划线和短横线，长度 1-32 位")
		return
	}
	if !validToken(req.Token) {
		writeErr(w, 400, "invalid_token", "密码长度需为 1-72 位，且不能包含空格或控制字符")
		return
	}
	if req.Token != req.Token2 {
		writeErr(w, 400, "token_mismatch", "两次输入的密码不一致")
		return
	}
	email := normalizeEmail(req.Email)
	if !validEmail(email) {
		writeErr(w, 400, "invalid_email", "请输入正确的邮箱地址，用于找回密码")
		return
	}
	if uid, _ := s.emailOwner(email); uid != 0 {
		writeErr(w, 409, "email_taken", "该邮箱已被其他账号绑定")
		return
	}
	var existing int
	if err := s.st.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE username=?`, req.Username).Scan(&existing); err == nil && existing > 0 {
		writeErr(w, 409, "username_taken", "用户名已被注册")
		return
	}
	if code, msg := s.verifyEmailCode(email, emailPurposeReg, req.Code); code != "" {
		writeErr(w, 400, code, msg)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Token), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "server_error", "密码处理失败")
		return
	}
	res, err := s.st.DB.Exec(`INSERT INTO users(username, token_hash, email, created_at) VALUES(?,?,?,?)`, req.Username, string(hash), email, time.Now().Unix())
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeErr(w, 409, "username_taken", "用户名已被注册")
			return
		}
		writeErr(w, 500, "server_error", "注册失败")
		return
	}
	uid, _ := res.LastInsertId()
	// Remember the vault key derived from the current password so that a later
	// password reset does not make already-encrypted vault files unreadable.
	_ = s.saveWrappedVaultKey(uid, deriveVaultKey(req.Username, req.Token))
	s.ensureUserDirs(req.Username)
	if _, err := s.createSession(w, r, uid, req.Username); err != nil {
		writeErr(w, 500, "server_error", "创建会话失败")
		return
	}
	s.log.Printf("user registered: %s (id=%d email=%s) from %s", req.Username, uid, maskEmail(email), clientIP(r))
	writeJSON(w, 201, map[string]any{"user": map[string]any{"id": uid, "username": req.Username, "email": email}})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req authReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	var uid int64
	var hash, username, email string
	err := s.st.DB.QueryRow(`SELECT id, username, token_hash, COALESCE(email,'') FROM users WHERE username=?`, req.Username).Scan(&uid, &username, &hash, &email)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 401, "invalid_credentials", "用户名或密码错误")
			return
		}
		writeErr(w, 500, "server_error", "登录失败")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Token)) != nil {
		writeErr(w, 401, "invalid_credentials", "用户名或密码错误")
		return
	}
	_ = s.saveWrappedVaultKey(uid, deriveVaultKey(username, req.Token))
	if _, err := s.createSession(w, r, uid, username); err != nil {
		writeErr(w, 500, "server_error", "创建会话失败")
		return
	}
	s.log.Printf("user login: %s (id=%d) from %s", username, uid, clientIP(r))
	writeJSON(w, 200, map[string]any{"user": map[string]any{"id": uid, "username": username, "email": email}})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		id := sha256Hex([]byte(c.Value))
		_, _ = s.st.DB.Exec(`DELETE FROM sessions WHERE id=?`, id)
		s.lockVaultSession(id)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	_, uid, username, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	email, _ := s.userEmail(uid)
	writeJSON(w, 200, map[string]any{"user": map[string]any{"id": uid, "username": username, "email": email}})
}
