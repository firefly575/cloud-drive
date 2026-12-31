package server

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	vaultMagic      = "FFLYENC1"
	vaultHeaderSize = 16
	vaultChunkSize  = 1 << 20
	gcmTagSize      = 16
	vaultUnlockTTL  = 30 * 60
)

func deriveVaultKey(username, token string) []byte {
	h := sha256.New()
	h.Write([]byte("firefly-vault-v1\x00"))
	h.Write([]byte(username))
	h.Write([]byte{0})
	h.Write([]byte(token))
	return h.Sum(nil)
}

// The vault key is normally derived from the login password. To keep encrypted
// files readable after a password reset (when the old password is unknown), the
// derived key is also stored wrapped with a server-side secret the first time it
// is available (login / register / unlock).
func (s *Server) vaultWrapSecret() ([]byte, error) {
	secret, err := s.st.GetMeta("vault_wrap_secret")
	if err != nil {
		return nil, err
	}
	if secret == "" {
		secret = randomToken(32)
		if err := s.st.SetMeta("vault_wrap_secret", secret); err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256([]byte("firefly-vault-wrap\x00" + secret))
	return sum[:], nil
}

func (s *Server) saveWrappedVaultKey(uid int64, key []byte) error {
	if len(key) != 32 {
		return errors.New("invalid vault key length")
	}
	wk, err := s.vaultWrapSecret()
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(wk)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := gcm.Seal(nil, nonce, key, nil)
	blob := base64.StdEncoding.EncodeToString(append(nonce, sealed...))
	// Keep the first key ever recorded for this account: later logins (for
	// example after a password reset) must not overwrite it, otherwise vault
	// files encrypted with the original key would become unreadable.
	_, err = s.st.DB.Exec(`UPDATE users SET vault_key=? WHERE id=? AND (vault_key IS NULL OR vault_key='')`, blob, uid)
	return err
}

func (s *Server) loadWrappedVaultKey(uid int64) ([]byte, error) {
	var blob string
	if err := s.st.DB.QueryRow(`SELECT COALESCE(vault_key,'') FROM users WHERE id=?`, uid).Scan(&blob); err != nil {
		return nil, err
	}
	if blob == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(blob)
	if err != nil {
		return nil, err
	}
	wk, err := s.vaultWrapSecret()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(wk)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return nil, errors.New("wrapped vault key too short")
	}
	return gcm.Open(nil, raw[:ns], raw[ns:], nil)
}

func vaultNonce(prefix []byte, idx int64) []byte {
	n := make([]byte, 12)
	copy(n[:8], prefix[:8])
	binary.BigEndian.PutUint32(n[8:], uint32(idx))
	return n
}

func encryptedChunkLen(plainChunkLen int) int { return plainChunkLen + gcmTagSize }

// encryptReaderToFile encrypts src into a random-access chunked AES-256-GCM file.
func encryptReaderToFile(src io.Reader, dstPath string, key []byte) (plainSize int64, err error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return 0, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return 0, err
	}
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() {
		if cerr := out.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	header := make([]byte, vaultHeaderSize)
	copy(header, vaultMagic)
	prefix := header[8:16]
	if _, err := rand.Read(prefix); err != nil {
		return 0, err
	}
	if _, err := out.Write(header); err != nil {
		return 0, err
	}
	buf := make([]byte, vaultChunkSize)
	var idx int64
	for {
		n, rerr := io.ReadFull(src, buf)
		if rerr == io.EOF {
			break
		}
		if rerr != nil && rerr != io.ErrUnexpectedEOF {
			return 0, rerr
		}
		if n > 0 {
			sealed := gcm.Seal(nil, vaultNonce(prefix, idx), buf[:n], nil)
			if _, werr := out.Write(sealed); werr != nil {
				return 0, werr
			}
			plainSize += int64(n)
			idx++
		}
		if rerr == io.ErrUnexpectedEOF {
			break
		}
	}
	return plainSize, nil
}

type vaultReader struct {
	f         *os.File
	gcm       cipher.AEAD
	prefix    []byte
	plainSize int64
}

func openVaultFile(path string, key []byte, plainSize int64) (*vaultReader, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	header := make([]byte, vaultHeaderSize)
	if _, err := io.ReadFull(f, header); err != nil {
		f.Close()
		return nil, errors.New("invalid encrypted file header")
	}
	if string(header[:8]) != vaultMagic {
		f.Close()
		return nil, errors.New("bad vault magic")
	}
	prefix := make([]byte, 8)
	copy(prefix, header[8:16])
	return &vaultReader{f: f, gcm: gcm, prefix: prefix, plainSize: plainSize}, nil
}

func (v *vaultReader) Close() error { return v.f.Close() }

func (v *vaultReader) chunkPlainLen(idx int64) int {
	start := idx * vaultChunkSize
	rem := v.plainSize - start
	if rem <= 0 {
		return 0
	}
	if rem > vaultChunkSize {
		return vaultChunkSize
	}
	return int(rem)
}

func (v *vaultReader) readChunk(idx int64) ([]byte, error) {
	plen := v.chunkPlainLen(idx)
	if plen == 0 {
		return nil, nil
	}
	off := int64(vaultHeaderSize) + idx*int64(vaultChunkSize+gcmTagSize)
	ct := make([]byte, plen+gcmTagSize)
	if _, err := v.f.ReadAt(ct, off); err != nil {
		return nil, err
	}
	return v.gcm.Open(nil, vaultNonce(v.prefix, idx), ct, nil)
}

// writeRange decrypts plaintext bytes [start, end] (inclusive) straight to w.
func (v *vaultReader) writeRange(w io.Writer, start, end int64) error {
	if start < 0 {
		start = 0
	}
	if end >= v.plainSize {
		end = v.plainSize - 1
	}
	if start > end {
		return nil
	}
	first := start / vaultChunkSize
	last := end / vaultChunkSize
	for idx := first; idx <= last; idx++ {
		plain, err := v.readChunk(idx)
		if err != nil {
			return err
		}
		lo := int64(0)
		hi := int64(len(plain))
		if idx == first {
			lo = start - idx*vaultChunkSize
		}
		if idx == last {
			hi = end - idx*vaultChunkSize + 1
		}
		if lo < 0 {
			lo = 0
		}
		if hi > int64(len(plain)) {
			hi = int64(len(plain))
		}
		if lo < hi {
			if _, err := w.Write(plain[lo:hi]); err != nil {
				return err
			}
		}
	}
	return nil
}

func decryptFileToBytes(path string, key []byte, plainSize int64) ([]byte, error) {
	vr, err := openVaultFile(path, key, plainSize)
	if err != nil {
		return nil, err
	}
	defer vr.Close()
	out := make([]byte, plainSize)
	if plainSize == 0 {
		return out, nil
	}
	var buf writeAtBuffer
	buf.b = out
	if err := vr.writeRange(&buf, 0, plainSize-1); err != nil {
		return nil, err
	}
	if int64(buf.off) != plainSize {
		return nil, fmt.Errorf("short decrypt: got %d want %d", buf.off, plainSize)
	}
	return out, nil
}

type writeAtBuffer struct {
	b   []byte
	off int64
}

func (w *writeAtBuffer) Write(p []byte) (int, error) {
	n := copy(w.b[w.off:], p)
	w.off += int64(n)
	if n != len(p) {
		return n, io.ErrShortWrite
	}
	return n, nil
}

// ---------- Vault session management ----------

func (s *Server) lockVaultSession(sessionID string) {
	s.vaultMu.Lock()
	delete(s.vaultKeys, sessionID)
	s.vaultMu.Unlock()
	_, _ = s.st.DB.Exec(`UPDATE sessions SET vault_until=0 WHERE id=?`, sessionID)
}

func (s *Server) vaultKeyForSession(sessionID string) ([]byte, bool) {
	s.vaultMu.RLock()
	vk, ok := s.vaultKeys[sessionID]
	s.vaultMu.RUnlock()
	if !ok || time.Now().After(vk.expires) {
		if ok {
			s.vaultMu.Lock()
			if cur, still := s.vaultKeys[sessionID]; still && time.Now().After(cur.expires) {
				delete(s.vaultKeys, sessionID)
			}
			s.vaultMu.Unlock()
		}
		return nil, false
	}
	return vk.key, true
}

// vaultUnlockedForRequest verifies the session's vault window and in-memory key.
func (s *Server) vaultUnlockedForRequest(r *http.Request, uid int64) bool {
	sid, sidUser, _, ok := s.currentSession(r)
	if !ok || sidUser != uid {
		return false
	}
	var until int64
	if err := s.st.DB.QueryRow(`SELECT vault_until FROM sessions WHERE id=?`, sid).Scan(&until); err != nil {
		return false
	}
	if until < time.Now().Unix() {
		return false
	}
	_, hasKey := s.vaultKeyForSession(sid)
	return hasKey
}

func (s *Server) vaultKeyForRequest(w http.ResponseWriter, r *http.Request, uid int64) ([]byte, bool) {
	sid, sidUser, _, ok := s.currentSession(r)
	if !ok || sidUser != uid {
		writeErr(w, 423, "vault_locked", "加密空间已锁定，请输入密码解锁")
		return nil, false
	}
	var until int64
	if err := s.st.DB.QueryRow(`SELECT vault_until FROM sessions WHERE id=?`, sid).Scan(&until); err != nil || until < time.Now().Unix() {
		writeErr(w, 423, "vault_locked", "加密空间已锁定，请输入密码解锁")
		return nil, false
	}
	key, has := s.vaultKeyForSession(sid)
	if !has {
		writeErr(w, 423, "vault_locked", "加密空间已锁定，请输入密码解锁")
		return nil, false
	}
	// sliding renewal
	_, _ = s.st.DB.Exec(`UPDATE sessions SET vault_until=? WHERE id=?`, time.Now().Unix()+vaultUnlockTTL, sid)
	s.vaultMu.Lock()
	if vk, ok := s.vaultKeys[sid]; ok {
		vk.expires = time.Now().Add(vaultUnlockTTL * time.Second)
		s.vaultKeys[sid] = vk
	}
	s.vaultMu.Unlock()
	return key, true
}

func (s *Server) checkVaultAccess(w http.ResponseWriter, r *http.Request) bool {
	sid, uid, _, ok := s.currentSession(r)
	if !ok {
		writeErr(w, 401, "unauthorized", "请先登录")
		return false
	}
	var until int64
	if err := s.st.DB.QueryRow(`SELECT vault_until FROM sessions WHERE id=?`, sid).Scan(&until); err != nil || until < time.Now().Unix() {
		writeErr(w, 423, "vault_locked", "加密空间已锁定，请输入密码解锁")
		return false
	}
	if _, has := s.vaultKeyForSession(sid); !has {
		writeErr(w, 423, "vault_locked", "加密空间已锁定，请输入密码解锁")
		return false
	}
	_ = uid
	return true
}

func (s *Server) handleVaultUnlock(w http.ResponseWriter, r *http.Request) {
	sid, uid, username, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	if req.Token == "" {
		writeErr(w, 401, "invalid_token", "密码不能为空")
		return
	}
	var hash string
	if err := s.st.DB.QueryRow(`SELECT token_hash FROM users WHERE id=?`, uid).Scan(&hash); err != nil {
		writeErr(w, 500, "server_error", "解锁失败")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Token)) != nil {
		time.Sleep(300 * time.Millisecond)
		s.log.Printf("vault unlock rejected for user %s from %s", username, clientIP(r))
		writeErr(w, 401, "invalid_token", "密码错误，无法进入加密空间")
		return
	}
	// Prefer the remembered vault key (saved at login) so the vault stays readable
	// after a password reset; legacy accounts fall back to the password-derived key.
	key, kerr := s.loadWrappedVaultKey(uid)
	if kerr != nil || len(key) == 0 {
		key = deriveVaultKey(username, req.Token)
		_ = s.saveWrappedVaultKey(uid, key)
	}
	exp := time.Now().Add(vaultUnlockTTL * time.Second)
	now := time.Now().Unix()
	if _, err := s.st.DB.Exec(`UPDATE sessions SET vault_until=? WHERE id=?`, exp.Unix(), sid); err != nil {
		writeErr(w, 500, "server_error", "解锁失败")
		return
	}
	s.vaultMu.Lock()
	// drop expired keys
	for k, v := range s.vaultKeys {
		if time.Now().After(v.expires) {
			delete(s.vaultKeys, k)
		}
	}
	s.vaultKeys[sid] = vaultKey{key: key, expires: exp}
	s.vaultMu.Unlock()
	s.log.Printf("vault unlocked for user %s (session expires %s)", username, exp.Format(time.RFC3339))
	writeJSON(w, 200, map[string]any{"unlocked": true, "expires_at": now + vaultUnlockTTL})
}

func (s *Server) handleVaultLock(w http.ResponseWriter, r *http.Request) {
	sid, _, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	s.lockVaultSession(sid)
	writeJSON(w, 200, map[string]any{"unlocked": false})
}

func (s *Server) handleVaultStatus(w http.ResponseWriter, r *http.Request) {
	_, uid, _, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	unlocked := s.vaultUnlockedForRequest(r, uid)
	var until int64
	if sid, _, _, ok := s.currentSession(r); ok {
		_ = s.st.DB.QueryRow(`SELECT vault_until FROM sessions WHERE id=?`, sid).Scan(&until)
	}
	writeJSON(w, 200, map[string]any{"unlocked": unlocked, "expires_at": until})
}

// vaultKeyOrFail loads the vault key for the authenticated owner of a vault file.
func (s *Server) vaultKeyOrFail(w http.ResponseWriter, r *http.Request, uid int64) ([]byte, bool) {
	return s.vaultKeyForRequest(w, r, uid)
}

var _ = json.Marshal
