package manager

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/natefinch/lumberjack.v2"

	"firefly/internal/config"
)

//go:embed web/index.html
var webFS embed.FS

type Manager struct {
	cfg       *config.Config
	cfgPath   string
	serverExe string
	serverURL string
	panelPort string
	pidFile   string
	procLog   string

	logger  *log.Logger
	logFile *lumberjack.Logger

	mu      sync.Mutex
	cmd     *exec.Cmd
	waitCh  chan struct{}
	logPath string

	rateMu      sync.Mutex
	prevUp      int64
	prevDown    int64
	prevAt      time.Time
	upBps       float64
	downBps     float64
	prevReq     int64
	prevReqAt   time.Time
	rps         float64

	tsMu    sync.Mutex
	tsCache *tailscaleInfo
	tsAt    time.Time
}

func extractPort(listen string) string {
	_, port, err := net.SplitHostPort(listen)
	if err == nil {
		return port
	}
	if strings.HasPrefix(listen, ":") {
		return strings.TrimPrefix(listen, ":")
	}
	return "8080"
}

func New(cfg *config.Config, cfgPath string) (*Manager, error) {
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	absCfg, _ := filepath.Abs(cfgPath)
	exe := cfg.Manager.ServerExe
	if exe == "" {
		if self, err := os.Executable(); err == nil {
			exe = filepath.Join(filepath.Dir(self), "firefly.exe")
		}
	}
	if exe != "" {
		if abs, err := filepath.Abs(exe); err == nil {
			exe = abs
		}
	}
	lj := &lumberjack.Logger{Filename: filepath.Join(cfg.DataDir, "logs", "manager.log"), MaxSize: 5, MaxBackups: 5, MaxAge: 14, Compress: true}
	serverPort := extractPort(cfg.Listen)
	if serverPort == "" {
		serverPort = "8080"
	}
	panelPort := extractPort(cfg.Manager.Listen)
	if panelPort == "" {
		panelPort = "8090"
	}
	m := &Manager{
		cfg:       cfg,
		cfgPath:   absCfg,
		serverExe: exe,
		panelPort: panelPort,
		logger:    log.New(io.MultiWriter(os.Stdout, lj), "", log.LstdFlags),
		logFile:   lj,
		procLog:   filepath.Join(cfg.DataDir, "logs", "process.log"),
	}
	m.serverURL = "http://127.0.0.1:" + serverPort
	m.pidFile = filepath.Join(cfg.DataDir, "server.pid")
	return m, nil
}

func (m *Manager) Close() {
	m.mu.Lock()
	cmd := m.cmd
	m.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if m.logFile != nil {
		_ = m.logFile.Close()
	}
}

func (m *Manager) readPid() int {
	b, err := os.ReadFile(m.pidFile)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid
}

func (m *Manager) health() (map[string]any, bool) {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(m.serverURL + "/healthz")
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
	return out, resp.StatusCode == 200
}

func (m *Manager) isServiceInstalled() bool {
	installed, err := serviceInstalled()
	return err == nil && installed
}

// startChildLocked launches firefly.exe serve as a supervised child. Caller holds m.mu.
func (m *Manager) startChildLocked() error {
	if _, ok := m.health(); ok {
		return nil
	}
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill()
		m.cmd = nil
	}
	if st, err := os.Stat(m.serverExe); err != nil || st.IsDir() {
		return fmt.Errorf("找不到服务端可执行文件：%s", m.serverExe)
	}
	if st, err := os.Stat(m.procLog); err == nil && st.Size() > 8<<20 {
		_ = os.Rename(m.procLog, m.procLog+".old")
	}
	lf, err := os.OpenFile(m.procLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("无法打开进程日志：%w", err)
	}
	cmd := exec.Command(m.serverExe, "-config", m.cfgPath)
	cmd.Stdout = lf
	cmd.Stderr = lf
	hideCmdWindow(cmd)
	if err := cmd.Start(); err != nil {
		lf.Close()
		return fmt.Errorf("启动服务端失败：%w", err)
	}
	_ = os.WriteFile(m.pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
	ch := make(chan struct{})
	m.cmd = cmd
	m.waitCh = ch
	m.logger.Printf("started server child pid=%d exe=%s config=%s", cmd.Process.Pid, m.serverExe, m.cfgPath)
	go func(c *exec.Cmd, ch chan struct{}) {
		err := c.Wait()
		_ = lf.Close()
		close(ch)
		m.mu.Lock()
		if m.cmd == c {
			m.cmd = nil
			if pid := m.readPid(); pid == c.Process.Pid {
				_ = os.Remove(m.pidFile)
			}
		}
		m.mu.Unlock()
		m.logger.Printf("server child pid=%d exited: %v", c.Process.Pid, err)
	}(cmd, ch)
	return nil
}

func (m *Manager) stopChildLocked() error {
	pid := 0
	if m.cmd != nil && m.cmd.Process != nil {
		pid = m.cmd.Process.Pid
	} else {
		pid = m.readPid()
	}
	if pid <= 0 {
		if _, ok := m.health(); ok {
			return errors.New("服务端正在运行但不是由管理器启动的，无法停止（未找到 PID 记录）")
		}
		return nil
	}
	proc, err := os.FindProcess(pid)
	if err == nil {
		_ = proc.Kill()
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := m.health(); !ok {
			break
		}
		time.Sleep(120 * time.Millisecond)
	}
	if m.cmd != nil {
		select {
		case <-m.waitCh:
		case <-time.After(2 * time.Second):
		}
	}
	_ = os.Remove(m.pidFile)
	m.logger.Printf("stopped server child pid=%d", pid)
	return nil
}

func (m *Manager) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.isServiceInstalled() {
		if _, ok := m.health(); ok {
			return nil
		}
		return serviceStart()
	}
	return m.startChildLocked()
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.isServiceInstalled() {
		return serviceStop()
	}
	return m.stopChildLocked()
}

func (m *Manager) Restart() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.isServiceInstalled() {
		if err := serviceStop(); err != nil {
			// If it was already stopped, still attempt start.
			m.logger.Printf("service stop before restart: %v", err)
		}
		// wait for health to go away briefly
		for i := 0; i < 30; i++ {
			if _, ok := m.health(); !ok {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		return serviceStart()
	}
	if err := m.stopChildLocked(); err != nil {
		return err
	}
	return m.startChildLocked()
}

func (m *Manager) autoStart() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.isServiceInstalled() {
		m.logger.Printf("auto-start: Windows service %s is installed; leaving its state under service control", "FireflyNetdisk")
		return
	}
	if _, ok := m.health(); ok {
		m.logger.Printf("auto-start: server already healthy on %s", m.serverURL)
		return
	}
	if err := m.startChildLocked(); err != nil {
		m.logger.Printf("auto-start failed: %v", err)
	}
}

func (m *Manager) overview() map[string]any {
	health, online := m.health()
	m.mu.Lock()
	childRunning := m.cmd != nil && m.cmd.Process != nil
	pid := 0
	if childRunning {
		pid = m.cmd.Process.Pid
	} else {
		pid = m.readPid()
	}
	m.mu.Unlock()
	installed := false
	running := false
	startType := ""
	svcState := ""
	if ok, err := serviceInstalled(); err == nil && ok {
		installed = true
		st, err := serviceQuery()
		if err == nil {
			running = st == "running"
			svcState = st
		}
		startType, _ = serviceStartType()
	} else {
		running = online || childRunning
		if running {
			svcState = "running"
		} else {
			svcState = "stopped"
		}
	}
	mode := "process"
	if installed {
		mode = "service"
	}
	status := "stopped"
	if online {
		status = "running"
	}
	if mode == "service" {
		if running && online {
			status = "running"
		} else if running {
			status = "starting"
		} else {
			status = "stopped"
		}
	}
	if pid == 0 && online {
		if p, ok := health["pid"]; ok {
			_ = p
		}
	}
	webdav := map[string]any{"enabled": m.cfg.WebDAV.Enabled, "listen": m.cfg.WebDAV.Listen}
	return map[string]any{
		"service": map[string]any{
			"mode": mode, "installed": installed, "running": running, "child_running": childRunning,
			"pid": pid, "status": status, "state": svcState, "online": online, "health": health,
			"server_exe": m.serverExe, "config_path": m.cfgPath, "server_url": m.serverURL,
			"autostart": installed && strings.EqualFold(startType, "automatic"),
			"start_type": startType,
		},
		"webdav":     webdav,
		"public_url": strings.TrimRight(strings.TrimSpace(m.cfg.Manager.PublicURL), "/"),
		"storage":    m.cfg.StorageRoot,
		"vault":      m.cfg.EffectiveVaultRoot(),
		"trash":      m.cfg.EffectiveTrashRoot(),
		"data_dir":   m.cfg.DataDir,
		"version":    config.Version,
		"time":       time.Now().Unix(),
	}
}

func (m *Manager) fetchMetrics() map[string]any {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(m.serverURL + "/api/admin/metrics")
	if err != nil {
		return map[string]any{"online": false, "error": "无法连接服务端"}
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&out); err != nil {
		return map[string]any{"online": false, "error": "指标解析失败"}
	}
	out["online"] = true
	now := time.Now()
	up := asInt64(out["upload_bytes_total"])
	down := asInt64(out["download_bytes_total"])
	reqs := asInt64(out["requests_total"])
	m.rateMu.Lock()
	if !m.prevAt.IsZero() {
		dt := now.Sub(m.prevAt).Seconds()
		if dt > 0 {
			if du := up - m.prevUp; du >= 0 {
				m.upBps = float64(du) / dt
			} else {
				m.upBps = 0
			}
			if dd := down - m.prevDown; dd >= 0 {
				m.downBps = float64(dd) / dt
			} else {
				m.downBps = 0
			}
		}
	}
	m.prevUp, m.prevDown, m.prevAt = up, down, now
	if !m.prevReqAt.IsZero() {
		dt := now.Sub(m.prevReqAt).Seconds()
		if dt > 0 && reqs >= m.prevReq {
			m.rps = float64(reqs-m.prevReq) / dt
		}
	}
	m.prevReq, m.prevReqAt = reqs, now
	out["upload_bps"] = m.upBps
	out["download_bps"] = m.downBps
	out["requests_per_second"] = m.rps
	m.rateMu.Unlock()
	return out
}

func asInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	}
	return 0
}

func tailLines(path string, maxBytes int64, tail int) []string {
	f, err := os.Open(path)
	if err != nil {
		return []string{}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return []string{}
	}
	start := int64(0)
	if st.Size() > maxBytes {
		start = st.Size() - maxBytes
	}
	buf := make([]byte, st.Size()-start)
	_, _ = f.ReadAt(buf, start)
	text := strings.ReplaceAll(string(buf), "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if start > 0 && len(lines) > 1 {
		lines = lines[1:] // drop partial first line
	}
	if tail > 0 && len(lines) > tail {
		lines = lines[len(lines)-tail:]
	}
	if len(lines) == 1 && lines[0] == "" {
		return []string{}
	}
	return lines
}

func (m *Manager) handleOverview(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, m.overview())
}

func (m *Manager) handleAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, 405, "method_not_allowed", "仅支持 POST")
			return
		}
		var err error
		switch action {
		case "start":
			err = m.Start()
		case "stop":
			err = m.Stop()
		case "restart":
			err = m.Restart()
		default:
			writeErr(w, 400, "bad_action", "未知操作")
			return
		}
		if err != nil {
			m.logger.Printf("service action %s failed: %v", action, err)
			writeErr(w, 500, "action_failed", friendlyServiceError(err))
			return
		}
		m.logger.Printf("service action %s ok", action)
		// Give the server a moment to bind, then report current state.
		time.Sleep(350 * time.Millisecond)
		writeJSON(w, 200, m.overview())
	}
}

func friendlyServiceError(err error) string {
	msg := err.Error()
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "access is denied") || strings.Contains(lower, "拒绝访问") {
		return "权限不足：安装/启动 Windows 服务需要管理员权限。请右键以管理员身份运行 deploy\\install-service.bat，或继续使用管理器托管模式。"
	}
	return msg
}

func (m *Manager) handleMetrics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, m.fetchMetrics())
}

func (m *Manager) handleLogs(w http.ResponseWriter, r *http.Request) {
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	if tail <= 0 || tail > 1000 {
		tail = 300
	}
	writeJSON(w, 200, map[string]any{
		"server":  tailLines(filepath.Join(m.cfg.DataDir, "logs", "server.log"), 512*1024, tail),
		"manager": tailLines(filepath.Join(m.cfg.DataDir, "logs", "manager.log"), 256*1024, tail),
		"process": tailLines(m.procLog, 256*1024, tail),
	})
}

func (m *Manager) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{
			"webdav_enabled": m.cfg.WebDAV.Enabled,
			"webdav_listen":  m.cfg.WebDAV.Listen,
			"public_url":     strings.TrimRight(strings.TrimSpace(m.cfg.Manager.PublicURL), "/"),
		})
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "仅支持 GET/POST")
		return
	}
	var req struct {
		WebDAVEnabled *bool  `json:"webdav_enabled"`
		WebDAVListen  string `json:"webdav_listen"`
		PublicURL     *string `json:"public_url"`
		Restart       *bool  `json:"restart"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	m.mu.Lock()
	if req.WebDAVEnabled != nil {
		m.cfg.WebDAV.Enabled = *req.WebDAVEnabled
	}
	if strings.TrimSpace(req.WebDAVListen) != "" {
		listen := strings.TrimSpace(req.WebDAVListen)
		if err := validateListen(listen); err != nil {
			m.mu.Unlock()
			writeErr(w, 400, "bad_listen", "WebDAV 监听地址无效，应类似 0.0.0.0:8081")
			return
		}
		if listen == m.cfg.WebDAV.Listen {
			// no change
		} else {
			m.cfg.WebDAV.Listen = listen
		}
	}
	if req.PublicURL != nil {
		u, err := normalizePublicURL(*req.PublicURL)
		if err != nil {
			m.mu.Unlock()
			writeErr(w, 400, "bad_public_url", "公网地址格式不正确，应为 http:// 或 https:// 开头的完整地址，例如 https://pan.example.com")
			return
		}
		m.cfg.Manager.PublicURL = u
	}
	if err := config.Save(m.cfgPath, m.cfg); err != nil {
		m.mu.Unlock()
		writeErr(w, 500, "save_failed", "保存配置失败："+err.Error())
		return
	}
	restart := true
	if req.Restart != nil {
		restart = *req.Restart
	}
	m.mu.Unlock()
	restarted := false
	var rerr error
	if restart {
		if rerr = m.Restart(); rerr == nil {
			restarted = true
		}
	}
	m.logger.Printf("config updated: webdav enabled=%v listen=%s restarted=%v", m.cfg.WebDAV.Enabled, m.cfg.WebDAV.Listen, restarted)
	writeJSON(w, 200, map[string]any{"ok": true, "restarted": restarted, "restart_error": errString(rerr), "overview": m.overview()})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return friendlyServiceError(err)
}

func validateListen(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	_ = host
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return errors.New("bad port")
	}
	return nil
}

// normalizePublicURL validates and canonicalizes the public address typed in the
// console. An empty string clears the setting.
func normalizePublicURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		if strings.Contains(s, "://") {
			return "", errors.New("unsupported scheme")
		}
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", errors.New("bad url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("bad scheme")
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/"), nil
}

func (m *Manager) handleAutostart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method_not_allowed", "仅支持 POST")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeErr(w, 400, "bad_request", "请求格式不正确")
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if req.Enabled {
		if m.isServiceInstalled() {
			// already installed; ensure Automatic and running
			if err := serviceEnsureAuto(); err != nil {
				writeErr(w, 500, "service_failed", friendlyServiceError(err))
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "message": "开机自启服务已启用", "overview": m.overview()})
			return
		}
		if err := m.stopChildLocked(); err != nil {
			writeErr(w, 500, "stop_failed", err.Error())
			return
		}
		if err := serviceInstall(m.serverExe, m.cfgPath); err != nil {
			m.logger.Printf("install service failed: %v", err)
			// restore child mode so the service stays available
			_ = m.startChildLocked()
			writeErr(w, 500, "install_failed", friendlyServiceError(err))
			return
		}
		m.logger.Printf("installed Windows service FireflyNetdisk (auto start) with %s -config %s", m.serverExe, m.cfgPath)
		writeJSON(w, 200, map[string]any{"ok": true, "message": "已安装并启用开机自启服务", "overview": m.overview()})
		return
	}
	// disable autostart
	if m.isServiceInstalled() {
		if err := serviceUninstall(); err != nil {
			writeErr(w, 500, "uninstall_failed", friendlyServiceError(err))
			return
		}
		m.logger.Printf("uninstalled Windows service FireflyNetdisk")
		if err := m.startChildLocked(); err != nil {
			m.logger.Printf("restart in child mode failed: %v", err)
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "已关闭开机自启（服务端改由管理器托管）", "overview": m.overview()})
}

func decodeJSONBody(r *http.Request, v any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return errors.New("content-type must be application/json")
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": code, "message": message})
}

func isLoopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (m *Manager) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/overview", m.handleOverview)
	mux.HandleFunc("/api/service/start", m.handleAction("start"))
	mux.HandleFunc("/api/service/stop", m.handleAction("stop"))
	mux.HandleFunc("/api/service/restart", m.handleAction("restart"))
	mux.HandleFunc("/api/metrics", m.handleMetrics)
	mux.HandleFunc("/api/logs", m.handleLogs)
	mux.HandleFunc("/api/config", m.handleConfig)
	mux.HandleFunc("/api/autostart", m.handleAutostart)
	mux.HandleFunc("/api/tailscale", m.handleTailscale)
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "service": "firefly-manager"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			http.NotFound(w, r)
			return
		}
		data, _ := webFS.ReadFile("web/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) {
			http.Error(w, "Firefly manager only accepts local connections", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		mux.ServeHTTP(w, r)
	})
}

// Run starts the local manager panel and blocks until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) error {
	m.autoStart()
	listen := "127.0.0.1:" + m.panelPort
	srv := &http.Server{Addr: listen, Handler: m.handler(), ReadHeaderTimeout: 10 * time.Second}
	errCh := make(chan error, 1)
	go func() {
		m.logger.Printf("Firefly manager panel listening on http://%s", listen)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	select {
	case <-ctx.Done():
		shCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
		return nil
	case err := <-errCh:
		return err
	}
}
