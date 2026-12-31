package server

import (
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	emailCodeTTL      = 10 * 60 // seconds a verification code stays valid
	emailCodeCooldown = 60      // seconds between two sends to the same address
	emailCodeMaxTries = 5       // wrong guesses allowed per code
	emailCodeLength   = 6
	emailPurposeReg   = "register"
	emailPurposeReset = "reset"
	emailPurposeBind  = "bind"
)

var emailRe = regexp.MustCompile(`^[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}$`)

func normalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func validEmail(s string) bool {
	if len(s) > 254 {
		return false
	}
	return emailRe.MatchString(s)
}

func maskEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at <= 0 {
		return email
	}
	name, domain := email[:at], email[at:]
	if len(name) <= 1 {
		return name + "***" + domain
	}
	if len(name) == 2 {
		return name[:1] + "***" + domain
	}
	return name[:1] + "***" + name[len(name)-1:] + domain
}

func generateEmailCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	}
	return fmt.Sprintf("%06d", n.Int64())
}

func emailCodeHash(email, purpose, code string) string {
	return sha256Hex([]byte("firefly-email-code\x00" + email + "\x00" + purpose + "\x00" + code))
}

func emailSettingConfigured(v string) bool {
	v = strings.TrimSpace(v)
	return v != "" && !strings.HasPrefix(v, "<") && !strings.HasSuffix(v, ">")
}

func (s *Server) emailConfigured() bool {
	e := s.cfg.Email
	return e.Enabled && emailSettingConfigured(e.SMTPHost) &&
		emailSettingConfigured(e.Username) && emailSettingConfigured(e.Password)
}

// sendMail delivers a plain-text UTF-8 message through the configured SMTP server.
func (s *Server) sendMail(to, subject, body string) error {
	e := s.cfg.Email
	if !s.emailConfigured() {
		return errors.New("email_not_configured")
	}
	host := strings.TrimSpace(e.SMTPHost)
	port := e.SMTPPort
	if port == 0 {
		port = 465
	}
	from := strings.TrimSpace(e.From)
	if !emailSettingConfigured(from) {
		from = strings.TrimSpace(e.Username)
	}
	fromName := strings.TrimSpace(e.FromName)
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))

	var conn net.Conn
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var err error
	if port == 465 {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: host})
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect smtp: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(25 * time.Second))
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp handshake: %w", err)
	}
	defer c.Close()
	if port != 465 {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: host}); err != nil {
				return fmt.Errorf("starttls: %w", err)
			}
		}
	}
	auth := smtp.PlainAuth("", strings.TrimSpace(e.Username), e.Password, host)
	if err := c.Auth(auth); err != nil {
		return fmt.Errorf("smtp auth: %w", err)
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("mail from: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("rcpt to: %w", err)
	}
	wc, err := c.Data()
	if err != nil {
		return fmt.Errorf("data: %w", err)
	}
	fromHeader := from
	if fromName != "" {
		fromHeader = fmt.Sprintf("%s <%s>", mime.QEncoding.Encode("utf-8", fromName), from)
	}
	var b strings.Builder
	b.WriteString("From: " + fromHeader + "\r\n")
	b.WriteString("To: <" + to + ">\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	if _, err := wc.Write([]byte(b.String())); err != nil {
		return fmt.Errorf("write message: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("finish message: %w", err)
	}
	_ = c.Quit()
	return nil
}

// issueEmailCode creates and stores a new verification code, enforcing the resend cooldown.
func (s *Server) issueEmailCode(email, purpose string, userID int64) (string, error) {
	now := time.Now().Unix()
	var last int64
	_ = s.st.DB.QueryRow(`SELECT COALESCE(MAX(created_at), 0) FROM email_codes WHERE email=? AND purpose=?`, email, purpose).Scan(&last)
	if last > 0 && now-last < emailCodeCooldown {
		return "", fmt.Errorf("cooldown:%d", emailCodeCooldown-(now-last))
	}
	code := generateEmailCode()
	_, err := s.st.DB.Exec(
		`INSERT INTO email_codes(email, purpose, code_hash, user_id, expires_at, attempts, used, created_at) VALUES(?,?,?,?,?,0,0,?)`,
		email, purpose, emailCodeHash(email, purpose, code), userID, now+emailCodeTTL, now)
	if err != nil {
		return "", err
	}
	// Opportunistically drop expired rows.
	_, _ = s.st.DB.Exec(`DELETE FROM email_codes WHERE expires_at < ?`, now-3600)
	return code, nil
}

// verifyEmailCode consumes a valid code. Returns an error code string on failure.
func (s *Server) verifyEmailCode(email, purpose, code string) (string, string) {
	code = strings.TrimSpace(code)
	if code == "" {
		return "code_required", "请输入邮箱验证码"
	}
	var id, expiresAt, attempts int64
	var hash string
	err := s.st.DB.QueryRow(
		`SELECT id, code_hash, expires_at, attempts FROM email_codes WHERE email=? AND purpose=? AND used=0 ORDER BY id DESC LIMIT 1`,
		email, purpose).Scan(&id, &hash, &expiresAt, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return "code_not_found", "请先获取邮箱验证码"
	}
	if err != nil {
		return "server_error", "验证码校验失败"
	}
	now := time.Now().Unix()
	if expiresAt < now {
		return "code_expired", "验证码已过期，请重新获取"
	}
	if attempts >= emailCodeMaxTries {
		return "code_too_many", "验证码错误次数过多，请重新获取"
	}
	if hash != emailCodeHash(email, purpose, code) {
		_, _ = s.st.DB.Exec(`UPDATE email_codes SET attempts=attempts+1 WHERE id=?`, id)
		return "code_invalid", "邮箱验证码不正确"
	}
	_, _ = s.st.DB.Exec(`UPDATE email_codes SET used=1 WHERE id=?`, id)
	return "", ""
}

func (s *Server) emailCodeBody(purpose, code, username string) string {
	action := map[string]string{
		emailPurposeReg:   "注册账号",
		emailPurposeReset: "重置登录密码",
		emailPurposeBind:  "绑定邮箱",
	}[purpose]
	if action == "" {
		action = "身份验证"
	}
	who := ""
	if username != "" {
		who = "，用户：" + username
	}
	return fmt.Sprintf("您好%s：\r\n\r\n您正在 firefly网盘 进行「%s」操作，邮箱验证码为：%s\r\n\r\n验证码 %d 分钟内有效，请勿泄露给他人。如非本人操作，请忽略本邮件。\r\n\r\n—— firefly网盘",
		who, action, code, emailCodeTTL/60)
}

func (s *Server) userEmail(uid int64) (string, error) {
	var email string
	err := s.st.DB.QueryRow(`SELECT COALESCE(email,'') FROM users WHERE id=?`, uid).Scan(&email)
	return email, err
}

func (s *Server) emailOwner(email string) (int64, string) {
	var uid int64
	var name string
	err := s.st.DB.QueryRow(`SELECT id, username FROM users WHERE lower(email)=? AND email<>''`, email).Scan(&uid, &name)
	if err != nil {
		return 0, ""
	}
	return uid, name
}

// handleSendEmailCode sends a 6-digit verification code for register / reset / bind.
func (s *Server) handleSendEmailCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Purpose  string `json:"purpose"`
		Username string `json:"username"`
		Email    string `json:"email"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	purpose := strings.ToLower(strings.TrimSpace(req.Purpose))
	var email string
	var userID int64
	var username string
	switch purpose {
	case emailPurposeReg:
		email = normalizeEmail(req.Email)
		if !validEmail(email) {
			writeErr(w, 400, "invalid_email", "请输入正确的邮箱地址")
			return
		}
		if uid, _ := s.emailOwner(email); uid != 0 {
			writeErr(w, 409, "email_taken", "该邮箱已被其他账号绑定")
			return
		}
	case emailPurposeReset:
		username = strings.TrimSpace(req.Username)
		if username == "" {
			writeErr(w, 400, "invalid_username", "请输入用户名")
			return
		}
		var uid int64
		var em string
		err := s.st.DB.QueryRow(`SELECT id, COALESCE(email,'') FROM users WHERE username=?`, username).Scan(&uid, &em)
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "user_not_found", "该用户名不存在")
			return
		}
		if err != nil {
			writeErr(w, 500, "server_error", "发送验证码失败")
			return
		}
		email = normalizeEmail(em)
		if email == "" || !validEmail(email) {
			writeErr(w, 400, "email_not_bound", "该账号尚未绑定邮箱，无法通过邮箱找回密码，请先登录后在设置页绑定邮箱或联系管理员")
			return
		}
		userID = uid
	case emailPurposeBind:
		_, uid, uname, ok := s.requireUser(w, r)
		if !ok {
			return
		}
		email = normalizeEmail(req.Email)
		if !validEmail(email) {
			writeErr(w, 400, "invalid_email", "请输入正确的邮箱地址")
			return
		}
		if owner, _ := s.emailOwner(email); owner != 0 && owner != uid {
			writeErr(w, 409, "email_taken", "该邮箱已被其他账号绑定")
			return
		}
		userID = uid
		username = uname
	default:
		writeErr(w, 400, "bad_request", "不支持的验证码用途")
		return
	}

	code, err := s.issueEmailCode(email, purpose, userID)
	if err != nil {
		if strings.HasPrefix(err.Error(), "cooldown:") {
			var secs int
			_, _ = fmt.Sscanf(err.Error(), "cooldown:%d", &secs)
			writeErr(w, 429, "code_cooldown", fmt.Sprintf("发送过于频繁，请 %d 秒后再试", secs))
			return
		}
		writeErr(w, 500, "server_error", "发送验证码失败")
		return
	}
	if !s.emailConfigured() {
		// No SMTP configured: show the code directly on the client instead of failing.
		s.log.Printf("email not configured; code for purpose=%s email=%s returned to client", purpose, maskEmail(email))
		writeJSON(w, 200, map[string]any{
			"ok":                true,
			"masked_email":      maskEmail(email),
			"expires_in":        emailCodeTTL,
			"cooldown":          emailCodeCooldown,
			"code":              code,
			"email_configured":  false,
		})
		return
	}
	if err := s.sendMail(email, "firefly网盘 邮箱验证码", s.emailCodeBody(purpose, code, username)); err != nil {
		s.log.Printf("send email code to %s failed: %v", maskEmail(email), err)
		writeErr(w, 502, "email_send_failed", "验证码邮件发送失败，请稍后再试或联系管理员检查发信邮箱配置")
		return
	}
	s.log.Printf("email code sent purpose=%s to=%s from %s", purpose, maskEmail(email), clientIP(r))
	writeJSON(w, 200, map[string]any{
		"ok":               true,
		"masked_email":     maskEmail(email),
		"expires_in":       emailCodeTTL,
		"cooldown":         emailCodeCooldown,
		"email_configured": true,
	})
}

// handleResetPassword resets the login password after email code verification.
func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username  string `json:"username"`
		Code      string `json:"code"`
		Password  string `json:"password"`
		Password2 string `json:"password2"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" {
		writeErr(w, 400, "invalid_username", "请输入用户名")
		return
	}
	if !validToken(req.Password) {
		writeErr(w, 400, "invalid_token", "密码长度需为 1-72 位，且不能包含空格或控制字符")
		return
	}
	if req.Password != req.Password2 {
		writeErr(w, 400, "token_mismatch", "两次输入的密码不一致")
		return
	}
	var uid int64
	var email string
	err := s.st.DB.QueryRow(`SELECT id, COALESCE(email,'') FROM users WHERE username=?`, req.Username).Scan(&uid, &email)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "user_not_found", "该用户名不存在")
		return
	}
	if err != nil {
		writeErr(w, 500, "server_error", "重置密码失败")
		return
	}
	email = normalizeEmail(email)
	if email == "" {
		writeErr(w, 400, "email_not_bound", "该账号尚未绑定邮箱，无法重置密码")
		return
	}
	if code, msg := s.verifyEmailCode(email, emailPurposeReset, req.Code); code != "" {
		writeErr(w, 400, code, msg)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "server_error", "密码处理失败")
		return
	}
	if _, err := s.st.DB.Exec(`UPDATE users SET token_hash=? WHERE id=?`, string(hash), uid); err != nil {
		writeErr(w, 500, "server_error", "重置密码失败")
		return
	}
	// Sign out all existing sessions for this account.
	_, _ = s.st.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, uid)
	s.log.Printf("password reset for user %s (id=%d) via email from %s", req.Username, uid, clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleBindEmail binds or changes the email address of the signed-in account.
func (s *Server) handleBindEmail(w http.ResponseWriter, r *http.Request) {
	_, uid, username, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	email := normalizeEmail(req.Email)
	if !validEmail(email) {
		writeErr(w, 400, "invalid_email", "请输入正确的邮箱地址")
		return
	}
	if owner, _ := s.emailOwner(email); owner != 0 && owner != uid {
		writeErr(w, 409, "email_taken", "该邮箱已被其他账号绑定")
		return
	}
	if code, msg := s.verifyEmailCode(email, emailPurposeBind, req.Code); code != "" {
		writeErr(w, 400, code, msg)
		return
	}
	if _, err := s.st.DB.Exec(`UPDATE users SET email=? WHERE id=?`, email, uid); err != nil {
		writeErr(w, 500, "server_error", "邮箱保存失败")
		return
	}
	s.log.Printf("user %s (id=%d) bound email %s", username, uid, maskEmail(email))
	writeJSON(w, 200, map[string]any{"ok": true, "user": map[string]any{"id": uid, "username": username, "email": email}})
}

// handleChangePassword changes the password of the signed-in account after
// verifying the current password. Other sessions are signed out.
func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	sid, uid, username, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		Password    string `json:"password"`
		Password2   string `json:"password2"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	if req.OldPassword == "" {
		writeErr(w, 400, "invalid_old_password", "请输入当前密码")
		return
	}
	if !validToken(req.Password) {
		writeErr(w, 400, "invalid_token", "密码长度需为 1-72 位，且不能包含空格或控制字符")
		return
	}
	if req.Password != req.Password2 {
		writeErr(w, 400, "token_mismatch", "两次输入的新密码不一致")
		return
	}
	if req.Password == req.OldPassword {
		writeErr(w, 400, "same_password", "新密码不能与当前密码相同")
		return
	}
	var hash string
	if err := s.st.DB.QueryRow(`SELECT token_hash FROM users WHERE id=?`, uid).Scan(&hash); err != nil {
		writeErr(w, 500, "server_error", "修改密码失败")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.OldPassword)) != nil {
		time.Sleep(300 * time.Millisecond)
		writeErr(w, 401, "invalid_old_password", "当前密码不正确")
		return
	}
	// Keep the vault key that matches the old password so encrypted files stay readable.
	_ = s.saveWrappedVaultKey(uid, deriveVaultKey(username, req.OldPassword))
	newHash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, 500, "server_error", "密码处理失败")
		return
	}
	if _, err := s.st.DB.Exec(`UPDATE users SET token_hash=? WHERE id=?`, string(newHash), uid); err != nil {
		writeErr(w, 500, "server_error", "修改密码失败")
		return
	}
	// Sign out every other session, keep the one that made the change.
	_, _ = s.st.DB.Exec(`DELETE FROM sessions WHERE user_id=? AND id<>?`, uid, sid)
	s.log.Printf("password changed for user %s (id=%d) from %s", username, uid, clientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true})
}
