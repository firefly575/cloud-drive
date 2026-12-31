//go:build windows

// Firefly 服务器图形化控制台：本地 Win32 窗口程序，可启动/停止/重启服务端、
// 修改公网地址与 WebDAV 配置，即使服务端未运行也可打开并读取本地配置。
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"firefly/internal/config"
)

const (
	serviceName = "FireflyNetdisk"

	winW = 880
	winH = 860

	wsOverlappedWindow = 0x00CF0000
	wsVisible          = 0x10000000
	wsChild            = 0x40000000
	wsTabStop          = 0x00010000
	wsVScroll          = 0x00200000
	esAutoHScroll      = 0x0080
	esMultiline        = 0x0004
	esReadOnly         = 0x0800
	bsPushButton       = 0x00000000
	bsDefPushButton    = 0x00000001
	bsAutoCheckBox     = 0x00000003
	ssLeft             = 0x00000000
	ssNoPrefix         = 0x0080
	wmSetFont          = 0x0030
	wmCommand          = 0x0111
	wmTimer            = 0x0113
	wmDestroy          = 0x0002
	bmGetCheck         = 0x00F0
	bmSetCheck         = 0x00F1

	swShow     = 5
	cwUseDefault = 0x80000000

	idStatus      = 301
	idEditPublic  = 201
	idBtnSavePub  = 202
	idEditDav     = 203
	idBtnSaveDav  = 204
	idChkDav      = 205
	idEditNormal  = 206
	idEditVault   = 207
	idEditTrash   = 208
	idBtnSavePaths = 209
	idChkEmail    = 210
	idEditSmtpHost = 211
	idEditSmtpPort = 212
	idEditSmtpUser = 213
	idEditSmtpPass = 214
	idEditSmtpFrom = 215
	idBtnSaveEmail = 216
	idBtnStart    = 101
	idBtnStop     = 102
	idBtnRestart  = 103
	idBtnOpenWeb  = 104
	idBtnOpenMgr  = 105
	idCfgInfo     = 302

	colorBtnFace = 0x00F0F0F0
	defaultGUIFont = 17
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pRegisterClassExW    = user32.NewProc("RegisterClassExW")
	pCreateWindowExW     = user32.NewProc("CreateWindowExW")
	pDefWindowProcW      = user32.NewProc("DefWindowProcW")
	pGetMessageW         = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessageW    = user32.NewProc("DispatchMessageW")
	pSendMessageW        = user32.NewProc("SendMessageW")
	pSetWindowTextW      = user32.NewProc("SetWindowTextW")
	pGetWindowTextW      = user32.NewProc("GetWindowTextW")
	pGetWindowTextLength = user32.NewProc("GetWindowTextLengthW")
	pSetTimer            = user32.NewProc("SetTimer")
	pLoadCursorW         = user32.NewProc("LoadCursorW")
	pLoadIconW           = user32.NewProc("LoadIconW")
	pGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	pShowWindow          = user32.NewProc("ShowWindow")
	pUpdateWindow        = user32.NewProc("UpdateWindow")
	pDestroyWindow       = user32.NewProc("DestroyWindow")
	pPostQuitMessage     = user32.NewProc("PostQuitMessage")
	pGetDlgItem          = user32.NewProc("GetDlgItem")
	pSetProcessDPIAware  = user32.NewProc("SetProcessDPIAware")
	pGetDpiForSystem     = user32.NewProc("GetDpiForSystem")
	pMessageBoxW         = user32.NewProc("MessageBoxW")
	pCreateFontW         = gdi32.NewProc("CreateFontW")
	pShellExecuteW       = shell32.NewProc("ShellExecuteW")
	pGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
)

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

type w32msg struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ X, Y int32 }
	private uint32
}

var (
	appHWnd    windows.HWND
	fontHandle windows.Handle
	cfgPath    string
	busyFlag   int32
	uiScale    = 1.0
)

func sc(v int32) int32 {
	return int32(float64(v) * uiScale)
}

func shortDur(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	d := sec / 86400
	sec %= 86400
	h := sec / 3600
	sec %= 3600
	m := sec / 60
	s := sec % 60
	if d > 0 {
		return fmt.Sprintf("%d天%d小时%d分", d, h, m)
	}
	if h > 0 {
		return fmt.Sprintf("%d小时%d分", h, m)
	}
	if m > 0 {
		return fmt.Sprintf("%d分%d秒", m, s)
	}
	return fmt.Sprintf("%d秒", s)
}

func u16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func u16Ptr(s string) uintptr { return uintptr(unsafe.Pointer(u16(s))) }

// ---------------------------------------------------------------- config ----

func candidateDirs() []string {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	out := []string{dir}
	d := dir
	for i := 0; i < 3; i++ {
		p := filepath.Dir(d)
		if p == d {
			break
		}
		out = append(out, p)
		d = p
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		out = append(out, filepath.Join(local, "FireflyServer"), filepath.Join(local, "FireflyServer", "source"))
	}
	return out
}

// findConfigFile prefers a config.json that carries the full server settings.
func findConfigFile() string {
	first := ""
	for _, dir := range candidateDirs() {
		p := filepath.Join(dir, "config.json")
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if first == "" {
			first = p
		}
		var probe struct {
			WebDir     string `json:"web_dir"`
			FFmpegPath string `json:"ffmpeg_path"`
			Manager    struct {
				ServerExe string `json:"server_exe"`
			} `json:"manager"`
		}
		if json.Unmarshal(b, &probe) == nil && (probe.WebDir != "" || probe.FFmpegPath != "" || probe.Manager.ServerExe != "") {
			return p
		}
	}
	return first
}

func loadCfg() (*config.Config, error) {
	return config.Load(cfgPath)
}

func serverExeFor(cfg *config.Config) string {
	exe := strings.TrimSpace(cfg.Manager.ServerExe)
	if exe != "" {
		return exe
	}
	for _, dir := range candidateDirs() {
		p := filepath.Join(dir, "firefly.exe")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func serverPort(cfg *config.Config) string {
	_, port, err := net.SplitHostPort(cfg.Listen)
	if err == nil && port != "" {
		return port
	}
	return "8080"
}

func normalizePublicURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		if strings.Contains(s, "://") {
			return "", errors.New("bad scheme")
		}
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("bad url")
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	return strings.TrimRight(u.String(), "/"), nil
}

// ------------------------------------------------------------ windows api ----

func ctrlText(id int) string {
	h, _, _ := pGetDlgItem.Call(uintptr(appHWnd), uintptr(id))
	if h == 0 {
		return ""
	}
	n, _, _ := pGetWindowTextLength.Call(h)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+2)
	pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf)
}

func setCtrlText(id int, text string) {
	h, _, _ := pGetDlgItem.Call(uintptr(appHWnd), uintptr(id))
	if h == 0 {
		return
	}
	pSetWindowTextW.Call(h, u16Ptr(text))
}

func setCtrlTextRaw(h uintptr, text string) {
	if h == 0 {
		return
	}
	pSetWindowTextW.Call(h, u16Ptr(text))
}

func makeFont() windows.Handle {
	// Microsoft YaHei UI, scaled with system DPI
	px := int32(15 * uiScale)
	if px < 12 {
		px = 12
	}
	h, _, _ := pCreateFontW.Call(
		uintptr(int32ToUintptr(-px)),
		0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 0, 0,
		u16Ptr("Microsoft YaHei UI"),
	)
	return windows.Handle(h)
}

func int32ToUintptr(v int32) uintptr {
	return uintptr(v)
}

func makeControl(parent windows.HWND, class, text string, style uint32, x, y, w, h int32, id int) uintptr {
	hwnd, _, _ := pCreateWindowExW.Call(
		0, u16Ptr(class), u16Ptr(text), uintptr(style),
		uintptr(sc(x)), uintptr(sc(y)), uintptr(sc(w)), uintptr(sc(h)),
		uintptr(parent), uintptr(id), 0, 0,
	)
	if fontHandle != 0 && hwnd != 0 {
		pSendMessageW.Call(hwnd, wmSetFont, uintptr(fontHandle), 1)
	}
	return hwnd
}

// ------------------------------------------------------------- service ops ----

func svcOpenRead() (windows.Handle, *mgr.Service, error) {
	mgrH, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, nil, err
	}
	h, err := windows.OpenService(mgrH, u16(serviceName), windows.SERVICE_QUERY_CONFIG|windows.SERVICE_QUERY_STATUS)
	if err != nil {
		_ = windows.CloseServiceHandle(mgrH)
		return 0, nil, err
	}
	return mgrH, &mgr.Service{Name: serviceName, Handle: h}, nil
}

func serviceInstalled() bool {
	m, s, err := svcOpenRead()
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return false
		}
		return false
	}
	_ = s.Close()
	_ = windows.CloseServiceHandle(m)
	return true
}

func serviceState() string {
	m, s, err := svcOpenRead()
	if err != nil {
		return ""
	}
	defer s.Close()
	defer windows.CloseServiceHandle(m)
	st, err := s.Query()
	if err != nil {
		return ""
	}
	switch st.State {
	case svc.Running:
		return "running"
	case svc.Stopped:
		return "stopped"
	case svc.StartPending:
		return "start_pending"
	case svc.StopPending:
		return "stop_pending"
	default:
		return "unknown"
	}
}

func waitSvcState(want svc.State, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if st := serviceState(); st == "running" && want == svc.Running {
			return nil
		} else if st == "stopped" && want == svc.Stopped {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("等待服务状态超时")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func svcControl(action string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	switch action {
	case "start":
		st, err := s.Query()
		if err == nil && st.State == svc.Running {
			return nil
		}
		if err := s.Start(); err != nil && !strings.Contains(strings.ToLower(err.Error()), "already running") {
			return err
		}
		return waitSvcState(svc.Running, 12*time.Second)
	case "stop":
		st, err := s.Query()
		if err == nil && st.State == svc.Stopped {
			return nil
		}
		if _, err := s.Control(svc.Stop); err != nil && !strings.Contains(strings.ToLower(err.Error()), "not started") {
			return err
		}
		return waitSvcState(svc.Stopped, 12*time.Second)
	case "restart":
		if _, err := s.Control(svc.Stop); err == nil {
			_ = waitSvcState(svc.Stopped, 12*time.Second)
		}
		if err := s.Start(); err != nil && !strings.Contains(strings.ToLower(err.Error()), "already running") {
			return err
		}
		return waitSvcState(svc.Running, 12*time.Second)
	}
	return errors.New("未知操作")
}

func healthCheck(cfg *config.Config) (bool, string) {
	client := &http.Client{Timeout: 900 * time.Millisecond}
	resp, err := client.Get("http://127.0.0.1:" + serverPort(cfg) + "/healthz")
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode == 200, strings.TrimSpace(string(body))
}

func childPid(cfg *config.Config) int {
	b, err := os.ReadFile(filepath.Join(cfg.DataDir, "server.pid"))
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid
}

func startChild(cfg *config.Config) error {
	if ok, _ := healthCheck(cfg); ok {
		return nil
	}
	exe := serverExeFor(cfg)
	if exe == "" {
		return errors.New("找不到服务端程序 firefly.exe")
	}
	logPath := filepath.Join(cfg.DataDir, "logs", "process.log")
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		lf = nil
	}
	cmd := exec.Command(exe, "-config", cfgPath)
	cmd.Dir = filepath.Dir(exe)
	if lf != nil {
		cmd.Stdout = lf
		cmd.Stderr = lf
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := cmd.Start(); err != nil {
		if lf != nil {
			_ = lf.Close()
		}
		return fmt.Errorf("启动服务端失败：%w", err)
	}
	_ = os.WriteFile(filepath.Join(cfg.DataDir, "server.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
	go func() {
		_ = cmd.Wait()
		if lf != nil {
			_ = lf.Close()
		}
	}()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if ok, _ := healthCheck(cfg); ok {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}

func stopChild(cfg *config.Config) error {
	pid := childPid(cfg)
	if pid <= 0 {
		return nil
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok, _ := healthCheck(cfg); !ok {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	_ = os.Remove(filepath.Join(cfg.DataDir, "server.pid"))
	return nil
}

func isAccessDenied(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "access is denied") || strings.Contains(s, "拒绝访问")
}

// elevateSelf relaunches this console with UAC to run one privileged service action.
func elevateSelf(action string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := "--elevated " + action
	if cfgPath != "" {
		args += " --config " + syscall.EscapeArg(cfgPath)
	}
	r, _, _ := pShellExecuteW.Call(0, u16Ptr("runas"), u16Ptr(exe), u16Ptr(args), 0, 1)
	if r <= 32 {
		return errors.New("管理员权限请求被取消或失败")
	}
	return nil
}

func runElevated(action string) int {
	cfg, err := loadCfg()
	if err != nil {
		messageBox("读取配置失败：" + err.Error())
		return 1
	}
	if err := doServerAction(cfg, action); err != nil {
		messageBox("执行失败：" + err.Error())
		return 1
	}
	return 0
}

func doServerAction(cfg *config.Config, action string) error {
	if serviceInstalled() {
		return svcControl(action)
	}
	switch action {
	case "start":
		return startChild(cfg)
	case "stop":
		return stopChild(cfg)
	case "restart":
		if err := stopChild(cfg); err != nil {
			return err
		}
		return startChild(cfg)
	}
	return errors.New("未知操作")
}

// ------------------------------------------------------------ UI actions ----

func messageBox(text string) {
	pMessageBoxW.Call(0, u16Ptr(text), u16Ptr("Firefly 服务器控制台"), 0x10)
}

func uiMsg(text string) {
	setCtrlText(idCfgInfo, text)
}

func refreshStatus() {
	cfg, err := loadCfg()
	if err != nil {
		setCtrlText(idStatus, "读取配置失败："+err.Error())
		return
	}
	online, health := healthCheck(cfg)
	installed := serviceInstalled()
	st := serviceState()
	port := serverPort(cfg)
	var b strings.Builder
	if installed {
		switch st {
		case "running":
			b.WriteString("服务状态：运行中（Windows 服务 FireflyNetdisk）\n")
		case "stopped":
			b.WriteString("服务状态：已停止（Windows 服务 FireflyNetdisk）\n")
		case "start_pending":
			b.WriteString("服务状态：启动中…\n")
		case "stop_pending":
			b.WriteString("服务状态：停止中…\n")
		default:
			b.WriteString("服务状态：" + st + "\n")
		}
	} else if online {
		b.WriteString("服务状态：运行中（进程模式）\n")
	} else {
		b.WriteString("服务状态：已停止（未安装 Windows 服务）\n")
	}
	b.WriteString("服务地址：http://127.0.0.1:" + port + "    健康检查：" + map[bool]string{true: "正常", false: "未响应"}[online] + "\n")
	if online && health != "" {
		var hm map[string]any
		if json.Unmarshal([]byte(health), &hm) == nil {
			ver, _ := hm["version"].(string)
			if up, ok := hm["uptime_seconds"].(float64); ok {
				b.WriteString(fmt.Sprintf("服务版本：%s    运行时长：%s\n", ver, shortDur(int64(up))))
			}
		}
	}
	if installed {
		if pid := childPid(cfg); pid > 0 && !online {
			b.WriteString(fmt.Sprintf("子进程 PID：%d\n", pid))
		}
	}
	b.WriteString("公网地址：" + strings.TrimSpace(cfg.Manager.PublicURL))
	if strings.TrimSpace(cfg.Manager.PublicURL) == "" {
		b.WriteString("（未设置）")
	}
	b.WriteString("\nWebDAV：" + map[bool]string{true: "已启用 ", false: "未启用 "}[cfg.WebDAV.Enabled] + cfg.WebDAV.Listen + "\n")
	if emailReady(cfg.Email) {
		port := cfg.Email.SMTPPort
		if port == 0 {
			port = 465
		}
		b.WriteString(fmt.Sprintf("验证码发信邮箱：已配置（%s:%d，%s）\n", strings.TrimSpace(cfg.Email.SMTPHost), port, strings.TrimSpace(cfg.Email.Username)))
	} else if cfg.Email.Enabled {
		b.WriteString("验证码发信邮箱：启用但配置不完整（用户端会直接显示验证码）\n")
	} else {
		b.WriteString("验证码发信邮箱：未启用（用户端会直接显示验证码）\n")
	}
	b.WriteString("配置文件：" + cfgPath + "\n")
	b.WriteString("普通文件储存目录：" + cfg.StorageRoot + "\n")
	b.WriteString("加密文件储存目录：" + cfg.EffectiveVaultRoot() + "\n")
	b.WriteString("回收站储存目录：" + cfg.EffectiveTrashRoot() + "\n")
	b.WriteString("数据目录（数据库/日志/缓存）：" + cfg.DataDir)
	setCtrlText(idStatus, b.String())
}

func refreshAllUI() {	go refreshStatus()
	go func() {
		cfg, err := loadCfg()
		if err != nil {
			return
		}
		setCtrlText(idEditPublic, strings.TrimRight(strings.TrimSpace(cfg.Manager.PublicURL), "/"))
		setCtrlText(idEditNormal, cfg.StorageRoot)
		setCtrlText(idEditVault, cfg.EffectiveVaultRoot())
		setCtrlText(idEditTrash, cfg.EffectiveTrashRoot())
		setCtrlText(idEditDav, cfg.WebDAV.Listen)
		h, _, _ := pGetDlgItem.Call(uintptr(appHWnd), idChkDav)
		if h != 0 {
			v := uintptr(0)
			if cfg.WebDAV.Enabled {
				v = 1
			}
			pSendMessageW.Call(h, bmSetCheck, v, 0)
		}
		showSetting := func(s string) string {
			s = strings.TrimSpace(s)
			if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") {
				return ""
			}
			return s
		}
		setCtrlText(idEditSmtpHost, showSetting(cfg.Email.SMTPHost))
		port := cfg.Email.SMTPPort
		if port == 0 {
			port = 465
		}
		setCtrlText(idEditSmtpPort, strconv.Itoa(port))
		setCtrlText(idEditSmtpUser, showSetting(cfg.Email.Username))
		setCtrlText(idEditSmtpPass, showSetting(cfg.Email.Password))
		setCtrlText(idEditSmtpFrom, showSetting(cfg.Email.From))
		if eh, _, _ := pGetDlgItem.Call(uintptr(appHWnd), idChkEmail); eh != 0 {
			ev := uintptr(0)
			if emailReady(cfg.Email) {
				ev = 1
			}
			pSendMessageW.Call(eh, bmSetCheck, ev, 0)
		}
	}()
}

func emailReady(e config.EmailConfig) bool {
	ok := func(v string) bool {
		v = strings.TrimSpace(v)
		return v != "" && !strings.HasPrefix(v, "<") && !strings.HasSuffix(v, ">")
	}
	return e.Enabled && ok(e.SMTPHost) && ok(e.Username) && ok(e.Password)
}

func saveEmailAction() {
	cfg, err := loadCfg()
	if err != nil {
		uiMsg("读取配置失败：" + err.Error())
		return
	}
	enabled := false
	if h, _, _ := pGetDlgItem.Call(uintptr(appHWnd), idChkEmail); h != 0 {
		r, _, _ := pSendMessageW.Call(h, bmGetCheck, 0, 0)
		enabled = r == 1
	}
	host := strings.TrimSpace(ctrlText(idEditSmtpHost))
	portRaw := strings.TrimSpace(ctrlText(idEditSmtpPort))
	if portRaw == "" {
		portRaw = "465"
	}
	port, perr := strconv.Atoi(portRaw)
	if perr != nil || port < 1 || port > 65535 {
		uiMsg("SMTP 端口无效，常用 465（SSL）或 587（STARTTLS）")
		return
	}
	user := strings.TrimSpace(ctrlText(idEditSmtpUser))
	pass := strings.TrimSpace(ctrlText(idEditSmtpPass))
	from := strings.TrimSpace(ctrlText(idEditSmtpFrom))
	if enabled {
		if host == "" {
			uiMsg("请填写 SMTP 主机，例如 smtp.qq.com")
			return
		}
		if user == "" || pass == "" {
			uiMsg("请填写发信邮箱账号和 SMTP 授权码")
			return
		}
		if from == "" {
			from = user
		}
	}
	cfg.Email.Enabled = enabled
	cfg.Email.SMTPHost = host
	cfg.Email.SMTPPort = port
	cfg.Email.Username = user
	cfg.Email.Password = pass
	cfg.Email.From = from
	if strings.TrimSpace(cfg.Email.FromName) == "" || strings.HasPrefix(strings.TrimSpace(cfg.Email.FromName), "<") {
		cfg.Email.FromName = "firefly网盘"
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		uiMsg("保存配置失败：" + err.Error())
		return
	}
	if enabled {
		uiMsg("验证码发信邮箱已保存（重启服务端后生效）")
	} else {
		uiMsg("已关闭发信邮箱；未配置邮箱时验证码会直接显示在用户端（重启服务端后生效）")
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		startAction("restart", "重启服务端")
	}()
}

func startAction(action, label string) {
	if !atomic.CompareAndSwapInt32(&busyFlag, 0, 1) {
		return
	}
	go func() {
		defer atomic.StoreInt32(&busyFlag, 0)
		cfg, err := loadCfg()
		if err != nil {
			uiMsg("读取配置失败：" + err.Error())
			return
		}
		uiMsg(label + "中…")
		err = doServerAction(cfg, action)
		if err != nil && isAccessDenied(err) {
			// Need elevation; relaunch a privileged copy to perform the action.
			if eerr := elevateSelf(action); eerr != nil {
				uiMsg(label+"失败：" + eerr.Error())
				return
			}
			uiMsg("已请求管理员权限执行「" + label + "」，请在弹出窗口确认…")
			time.Sleep(3 * time.Second)
			refreshStatus()
			return
		}
		if err != nil {
			uiMsg(label + "失败：" + err.Error())
			return
		}
		time.Sleep(400 * time.Millisecond)
		refreshStatus()
		uiMsg(label + "完成")
	}()
}

func savePublicAction() {
	raw := ctrlText(idEditPublic)
	v, err := normalizePublicURL(raw)
	if err != nil {
		uiMsg("公网地址格式不正确：应为 http:// 或 https:// 开头的完整地址，例如 https://pan.example.com")
		return
	}
	cfg, err := loadCfg()
	if err != nil {
		uiMsg("读取配置失败：" + err.Error())
		return
	}
	cfg.Manager.PublicURL = v
	if err := config.Save(cfgPath, cfg); err != nil {
		uiMsg("保存配置失败：" + err.Error())
		return
	}
	setCtrlText(idEditPublic, v)
	if v == "" {
		uiMsg("公网地址已清除（已保存到 config.json）")
	} else {
		uiMsg("公网地址已保存：" + v + "（重启服务端后生效）")
	}
	// Restart server so the new public URL is served to clients via /api/config.
	go func() {
		time.Sleep(300 * time.Millisecond)
		startAction("restart", "重启服务端")
	}()
}

func saveDavAction() {
	listen := strings.TrimSpace(ctrlText(idEditDav))
	if listen == "" {
		uiMsg("WebDAV 监听地址不能为空，例如 0.0.0.0:8081")
		return
	}
	if _, port, err := net.SplitHostPort(listen); err != nil {
		uiMsg("WebDAV 监听地址格式不正确，例如 0.0.0.0:8081")
		return
	} else if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		uiMsg("WebDAV 端口无效")
		return
	}
	h, _, _ := pGetDlgItem.Call(uintptr(appHWnd), idChkDav)
	enabled := false
	if h != 0 {
		r, _, _ := pSendMessageW.Call(h, bmGetCheck, 0, 0)
		enabled = r == 1
	}
	cfg, err := loadCfg()
	if err != nil {
		uiMsg("读取配置失败：" + err.Error())
		return
	}
	cfg.WebDAV.Enabled = enabled
	cfg.WebDAV.Listen = listen
	if err := config.Save(cfgPath, cfg); err != nil {
		uiMsg("保存配置失败：" + err.Error())
		return
	}
	uiMsg("WebDAV 配置已保存（重启服务端后生效）")
	go func() {
		time.Sleep(300 * time.Millisecond)
		startAction("restart", "重启服务端")
	}()
}

func normalizeStoragePath(raw, dflt string) (string, error) {
	s := strings.TrimSpace(os.ExpandEnv(raw))
	if s == "" {
		s = dflt
	}
	if s == "" {
		return "", errors.New("路径不能为空")
	}
	if strings.ContainsAny(s, "<>|\"*?") {
		return "", errors.New("路径不能包含 < > | \" * ? 等字符")
	}
	abs, err := filepath.Abs(s)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if len(abs) <= 3 && strings.HasSuffix(abs, `:\`) {
		return "", errors.New("不能直接使用磁盘根目录，请指定一个文件夹，例如 D:\\FireflyFiles")
	}
	return abs, nil
}

func savePathsAction() {
	cfg, err := loadCfg()
	if err != nil {
		uiMsg("读取配置失败：" + err.Error())
		return
	}
	normal, err := normalizeStoragePath(ctrlText(idEditNormal), config.DefaultStorageRoot())
	if err != nil {
		uiMsg("普通文件储存路径无效：" + err.Error())
		return
	}
	vault, err := normalizeStoragePath(ctrlText(idEditVault), config.DefaultVaultRoot())
	if err != nil {
		uiMsg("加密文件储存路径无效：" + err.Error())
		return
	}
	trash, err := normalizeStoragePath(ctrlText(idEditTrash), config.DefaultTrashRoot())
	if err != nil {
		uiMsg("回收站储存路径无效：" + err.Error())
		return
	}
	if strings.EqualFold(normal, vault) || strings.EqualFold(normal, trash) || strings.EqualFold(vault, trash) {
		uiMsg("普通文件、加密文件、回收站储存路径不能相同，请分别填写不同的文件夹")
		return
	}
	for _, p := range []string{normal, vault, trash} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			uiMsg("无法创建储存目录：" + p + "（" + err.Error() + "）")
			return
		}
	}
	// Create the per-user folders in the new roots so they are visible right away.
	for _, uname := range []string{"1"} {
		for _, root := range []string{normal, vault, trash} {
			_ = os.MkdirAll(filepath.Join(root, uname), 0o755)
		}
	}
	cfg.StorageRoot = normal
	cfg.VaultRoot = vault
	cfg.TrashRoot = trash
	if err := config.Save(cfgPath, cfg); err != nil {
		uiMsg("保存配置失败：" + err.Error())
		return
	}
	setCtrlText(idEditNormal, normal)
	setCtrlText(idEditVault, vault)
	setCtrlText(idEditTrash, trash)
	uiMsg("储存路径已保存（重启服务端后生效）")
	go func() {
		time.Sleep(300 * time.Millisecond)
		startAction("restart", "重启服务端")
	}()
}

func openURL(raw string) {
	if raw == "" {
		return
	}
	pShellExecuteW.Call(0, u16Ptr("open"), u16Ptr(raw), 0, 0, 1)
}

func wndProc(hwnd windows.HWND, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmCommand:
		id := int(wparam & 0xFFFF)
		switch id {
		case idBtnStart:
			startAction("start", "启动服务端")
		case idBtnStop:
			startAction("stop", "停止服务端")
		case idBtnRestart:
			startAction("restart", "重启服务端")
		case idBtnOpenWeb:
			cfg, err := loadCfg()
			if err == nil {
				openURL("http://127.0.0.1:" + serverPort(cfg))
			}
		case idBtnOpenMgr:
			cfg, err := loadCfg()
			if err == nil {
				port := "8090"
				if _, p, e := net.SplitHostPort(cfg.Manager.Listen); e == nil && p != "" {
					port = p
				}
				openURL("http://127.0.0.1:" + port)
			}
		case idBtnSavePub:
			go savePublicAction()
		case idBtnSaveDav:
			go saveDavAction()
		case idBtnSavePaths:
			go savePathsAction()
		case idBtnSaveEmail:
			go saveEmailAction()
		}
		return 0
	case wmTimer:
		go refreshStatus()
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wparam, lparam)
	return r
}

func createUI(hwnd windows.HWND) {
	fontHandle = makeFont()

	// Top buttons
	makeControl(hwnd, "BUTTON", "▶ 启动服务端", wsChild|wsVisible|wsTabStop|bsPushButton, 16, 14, 124, 36, idBtnStart)
	makeControl(hwnd, "BUTTON", "■ 停止服务端", wsChild|wsVisible|wsTabStop|bsPushButton, 148, 14, 124, 36, idBtnStop)
	makeControl(hwnd, "BUTTON", "⟳ 重启服务端", wsChild|wsVisible|wsTabStop|bsPushButton, 280, 14, 124, 36, idBtnRestart)
	makeControl(hwnd, "BUTTON", "打开网盘", wsChild|wsVisible|wsTabStop|bsPushButton, 470, 14, 140, 36, idBtnOpenWeb)
	makeControl(hwnd, "BUTTON", "打开管理器面板", wsChild|wsVisible|wsTabStop|bsPushButton, 618, 14, 150, 36, idBtnOpenMgr)

	// Status block
	makeControl(hwnd, "STATIC", "正在读取服务状态…", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 62, 840, 170, idStatus)

	// Public URL section
	makeControl(hwnd, "STATIC", "公网地址（填写后分享链接优先使用该地址，客户端设置页也会读取；留空表示清除）", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 240, 840, 24, 0)
	makeControl(hwnd, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll, 18, 270, 640, 32, idEditPublic)
	makeControl(hwnd, "BUTTON", "保存公网地址", wsChild|wsVisible|wsTabStop|bsDefPushButton, 668, 268, 170, 36, idBtnSavePub)

	// Storage paths section (normal / vault / trash)
	makeControl(hwnd, "STATIC", "用户文件储存路径（默认在 C 盘用户文件夹；修改并保存后自动重启服务端生效；清空并保存可恢复默认路径）", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 318, 840, 24, 0)
	makeControl(hwnd, "STATIC", "普通文件：", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 352, 90, 24, 0)
	makeControl(hwnd, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll, 110, 348, 600, 30, idEditNormal)
	makeControl(hwnd, "STATIC", "加密文件：", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 392, 90, 24, 0)
	makeControl(hwnd, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll, 110, 388, 600, 30, idEditVault)
	makeControl(hwnd, "STATIC", "回收站：", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 432, 90, 24, 0)
	makeControl(hwnd, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll, 110, 428, 600, 30, idEditTrash)
	makeControl(hwnd, "BUTTON", "保存储存路径", wsChild|wsVisible|wsTabStop|bsPushButton, 724, 376, 140, 44, idBtnSavePaths)
	makeControl(hwnd, "STATIC", "说明：三个路径必须是不同文件夹；清空某个输入框后保存会恢复默认路径（C:\\Users\\<用户名>\\FireflyServer 下）。", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 470, 840, 24, 0)

	// WebDAV section
	makeControl(hwnd, "STATIC", "WebDAV 配置", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 506, 840, 24, 0)
	makeControl(hwnd, "BUTTON", "启用 WebDAV 服务", wsChild|wsVisible|wsTabStop|bsAutoCheckBox, 18, 536, 200, 26, idChkDav)
	makeControl(hwnd, "EDIT", "0.0.0.0:8081", wsChild|wsVisible|wsTabStop|esAutoHScroll, 18, 576, 280, 32, idEditDav)
	makeControl(hwnd, "BUTTON", "保存 WebDAV 配置", wsChild|wsVisible|wsTabStop|bsPushButton, 308, 574, 160, 36, idBtnSaveDav)

	// Verification email (SMTP) section
	makeControl(hwnd, "STATIC", "验证码发信邮箱（SMTP；不启用或未配置时，发送验证码会直接在用户端显示）", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 620, 660, 22, 0)
	makeControl(hwnd, "BUTTON", "启用发信邮箱", wsChild|wsVisible|wsTabStop|bsAutoCheckBox, 700, 618, 150, 24, idChkEmail)
	makeControl(hwnd, "STATIC", "SMTP 主机：", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 654, 78, 24, 0)
	makeControl(hwnd, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll, 96, 650, 260, 30, idEditSmtpHost)
	makeControl(hwnd, "STATIC", "端口：", wsChild|wsVisible|ssLeft|ssNoPrefix, 364, 654, 42, 24, 0)
	makeControl(hwnd, "EDIT", "465", wsChild|wsVisible|wsTabStop|esAutoHScroll, 410, 650, 70, 30, idEditSmtpPort)
	makeControl(hwnd, "STATIC", "用户名：", wsChild|wsVisible|ssLeft|ssNoPrefix, 488, 654, 58, 24, 0)
	makeControl(hwnd, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll, 548, 650, 284, 30, idEditSmtpUser)
	makeControl(hwnd, "STATIC", "授权码：", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 694, 60, 24, 0)
	makeControl(hwnd, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll, 82, 690, 280, 30, idEditSmtpPass)
	makeControl(hwnd, "STATIC", "发件人：", wsChild|wsVisible|ssLeft|ssNoPrefix, 370, 694, 58, 24, 0)
	makeControl(hwnd, "EDIT", "", wsChild|wsVisible|wsTabStop|esAutoHScroll, 430, 690, 270, 30, idEditSmtpFrom)
	makeControl(hwnd, "BUTTON", "保存邮箱配置", wsChild|wsVisible|wsTabStop|bsPushButton, 718, 686, 150, 38, idBtnSaveEmail)
	makeControl(hwnd, "STATIC", "提示：QQ/163 等邮箱请填写 SMTP 授权码而不是登录密码；发件人留空默认同用户名；保存后自动重启服务端生效。", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 726, 840, 22, 0)

	// Info / messages line
	makeControl(hwnd, "STATIC", "提示：修改配置（公网地址 / 储存路径 / WebDAV / 发信邮箱）后会自动重启服务端使其生效；启动/停止 Windows 服务需要管理员权限（会弹出 UAC 确认）。", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 752, 840, 32, 0)
	makeControl(hwnd, "STATIC", "", wsChild|wsVisible|ssLeft|ssNoPrefix, 18, 788, 840, 44, idCfgInfo)
}
var wndProcCB uintptr

func main() {
	// The window, its message loop and every control must live on one OS thread.
	runtime.LockOSThread()

	var elevatedAction string
	flag.StringVar(&cfgPath, "config", "", "path to config.json")
	flag.StringVar(&elevatedAction, "elevated", "", "internal: privileged service action")
	flag.Parse()

	if cfgPath == "" {
		if p := findConfigFile(); p != "" {
			cfgPath = p
		} else if exe, err := os.Executable(); err == nil {
			cfgPath = filepath.Join(filepath.Dir(exe), "config.json")
		} else {
			cfgPath = config.ResolvePath("")
		}
	}
	if abs, err := filepath.Abs(cfgPath); err == nil {
		cfgPath = abs
	}

	if elevatedAction != "" {
		os.Exit(runElevated(elevatedAction))
	}

	pSetProcessDPIAware.Call()
	if dpi, _, _ := pGetDpiForSystem.Call(); dpi > 0 {
		uiScale = float64(dpi) / 96.0
		if uiScale < 1 {
			uiScale = 1
		}
	}

	hinst, _, _ := pGetModuleHandleW.Call(0)
	wndProcCB = windows.NewCallback(wndProc)

	className := u16("FireflyServerConsoleWnd")
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		lpfnWndProc:   wndProcCB,
		hInstance:     windows.Handle(hinst),
		hIcon:         windows.Handle(32512), // IDI_APPLICATION placeholder; overwritten below
		hCursor:       windows.Handle(mustLoadCursor(32512)),
		hbrBackground: 6, // COLOR_WINDOW+1
		lpszClassName: className,
	}
	if ic, _, _ := pLoadIconW.Call(0, 32512); ic != 0 {
		wc.hIcon = windows.Handle(ic)
		wc.hIconSm = windows.Handle(ic)
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	ww, wh := sc(winW), sc(winH)
	hwnd, _, _ := pCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(className)), u16Ptr("Firefly 服务器控制台"),
		uintptr(wsOverlappedWindow|wsVisible),
		uintptr((mustScreenW()-int(ww))/2), uintptr((mustScreenH()-int(wh))/2), uintptr(ww), uintptr(wh),
		0, 0, uintptr(hinst), 0,
	)
	if hwnd == 0 {
		messageBox("无法创建控制台窗口")
		return
	}
	appHWnd = windows.HWND(hwnd)
	createUI(appHWnd)

	pSetTimer.Call(hwnd, 1, 2000, 0)
	refreshAllUI()

	var m w32msg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func mustLoadCursor(id uintptr) uintptr {
	r, _, _ := pLoadCursorW.Call(0, id)
	return r
}

func mustScreenW() int {
	r, _, _ := pGetSystemMetrics.Call(0)
	if r == 0 {
		return 1024
	}
	return int(r)
}

func mustScreenH() int {
	r, _, _ := pGetSystemMetrics.Call(1)
	if r == 0 {
		return 768
	}
	return int(r)
}

var _ = fmt.Sprintf
var _ = svc.Running
