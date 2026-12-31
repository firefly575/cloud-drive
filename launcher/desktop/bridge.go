package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// defaultPublicFile stores the public URL entered by the user in the settings page.
// It lives beside the saved server address so it is available without any server connection.
func defaultPublicFile(profile string) string {
	return filepath.Join(filepath.Dir(defaultStateFile(profile)), "public_url.txt")
}

func defaultTailscaleFile(profile string) string {
	return filepath.Join(filepath.Dir(defaultStateFile(profile)), "tailscale_url.txt")
}

func readSavedTailscale(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	v, ok := normalizeServerURL(string(b))
	if !ok {
		return ""
	}
	return v
}

func isTailscaleURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	parts := strings.Split(host, ".")
	if len(parts) != 4 {
		return false
	}
	var a, b int
	if _, err := fmt.Sscanf(host, "%d.%d", &a, &b); err != nil {
		return false
	}
	return a == 100 && b >= 64 && b <= 127
}

func (a *appState) handleSetTailscaleURL(raw string) {
	target, ok := normalizeServerURL(raw)
	if !ok {
		return
	}
	a.tailscaleURL = target
	if a.tailscaleFile != "" {
		if err := os.MkdirAll(filepath.Dir(a.tailscaleFile), 0o755); err == nil {
			if werr := os.WriteFile(a.tailscaleFile, []byte(target+"\n"), 0o600); werr != nil {
				dbg("save tailscale url failed: %v", werr)
			}
		}
	}
}

func readSavedPublicURL(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	v, ok := normalizePublicURL(string(b))
	if !ok {
		return ""
	}
	return v
}

// normalizePublicURL accepts an empty string (clear) or an http/https address with optional
// path prefix (reverse proxy). Bare addresses default to http:// and port 8080.
func normalizePublicURL(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", true
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		if strings.Contains(s, "://") {
			return "", false
		}
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := u.Hostname()
	if host == "" {
		return "", false
	}
	if u.Port() == "" && scheme == "http" {
		host = host + ":8080"
	} else if p := u.Port(); p != "" {
		host = host + ":" + p
	}
	if strings.Contains(u.Hostname(), ":") && u.Port() == "" {
		host = "[" + u.Hostname() + "]"
	}
	path := strings.TrimRight(u.Path, "/")
	return scheme + "://" + host + path, true
}

// handleSetPublicURL persists the public address locally (no server needed).
func (a *appState) handleSetPublicURL(raw string) {
	v, ok := normalizePublicURL(raw)
	if !ok {
		a.dispatchPublicResult(false, "", "公网地址格式不正确，应为 http:// 或 https:// 开头的完整地址")
		return
	}
	a.publicURL = v
	if a.publicFile != "" {
		if err := os.MkdirAll(filepath.Dir(a.publicFile), 0o755); err == nil {
			if werr := os.WriteFile(a.publicFile, []byte(v+"\n"), 0o600); werr != nil {
				dbg("save public url failed: %v", werr)
				a.dispatchPublicResult(false, v, "写入本地文件失败："+werr.Error())
				return
			}
		}
	}
	a.dispatchPublicResult(true, v, "")
}

func (a *appState) dispatchPublicResult(ok bool, url, errMsg string) {
	payload, _ := json.Marshal(map[string]any{"ok": ok, "url": url, "error": errMsg})
	js := "window.dispatchEvent(new CustomEvent('firefly:public-result',{detail:" + string(payload) + "}));"
	a.wv.Dispatch(func() {
		a.wv.Eval(js)
	})
}

// showConnectPage displays the built-in local settings / connect page when the saved or
// default server cannot be reached (or when the user opens 设置 from the tray).
func (a *appState) showConnectPage(reason, defaultURL string) {
	if a == nil || a.wv == nil {
		return
	}
	ts := a.tailscaleURL
	if ts == "" && isTailscaleURL(defaultURL) {
		ts = defaultURL
	}
	pub := a.publicURL
	if pub == "" && defaultURL != "" && !isTailscaleURL(defaultURL) && !strings.HasPrefix(defaultURL, "http://127.0.0.1") {
		pub = defaultURL
	}
	a.wv.SetHtml(connectPageHTML(reason, ts, pub))
}

// handleDiscover runs LAN discovery off the UI thread and pushes the result back to the
// page as a 'firefly:discover' CustomEvent (detail = [{name, url}, ...]).
func (a *appState) handleDiscover() {
	go func() {
		servers := discoverLAN(1600 * time.Millisecond)
		if servers == nil {
			servers = []discoveredServer{}
		}
		payload, _ := json.Marshal(servers)
		js := "window.dispatchEvent(new CustomEvent('firefly:discover',{detail:" + string(payload) + "}));"
		a.wv.Dispatch(func() {
			a.wv.Eval(js)
		})
	}()
}

// handleSwitchServer validates + probes the requested address, persists it for the next
// launch and navigates there on success. On failure the page receives
// 'firefly:connect-result' with {error: "..."} so it can show a readable message.
func (a *appState) handleSwitchServer(raw string) {
	target, ok := normalizeServerURL(raw)
	if !ok {
		a.dispatchConnectError("服务器地址格式不正确，例如 203.0.113.5:8080 或 nas.example.com:8080")
		return
	}
	go func() {
		if !serverReachable(target) {
			a.dispatchConnectError("无法连接 " + target + "：请确认服务器正在运行、地址和端口正确，且防火墙已放行 8080 端口")
			return
		}
		if a.serverFile != "" {
			if err := os.MkdirAll(filepath.Dir(a.serverFile), 0o755); err == nil {
				if err := os.WriteFile(a.serverFile, []byte(target+"\n"), 0o600); err != nil {
					dbg("save server failed: %v", err)
				}
			}
		}
		if isTailscaleURL(target) {
			a.handleSetTailscaleURL(target)
		}
		a.wv.Dispatch(func() {
			a.baseURL = target
			a.wv.Navigate(target)
		})
	}()
}

func (a *appState) dispatchConnectError(text string) {
	js := "window.dispatchEvent(new CustomEvent('firefly:connect-result',{detail:{error:" + jsonQuote(text) + "}}));"
	a.wv.Dispatch(func() {
		a.wv.Eval(js)
	})
}
