//go:build windows

// Firefly 服务端安装器：双击后从 GitHub 下载服务端源代码，
// 并把「Firefly 服务器控制台」的启动方式（exe + 桌面快捷方式）放到桌面。
package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

//go:embed assets/firefly-console.exe
var consoleExeBytes []byte

//go:embed assets/firefly.exe
var serverExeBytes []byte

//go:embed assets/firefly-manager.exe
var managerExeBytes []byte

const (
	repoUser       = "firefly575"
	repoName       = "cloud-drive"
	repoURL        = "https://github.com/" + repoUser + "/" + repoName + ".git"
	repoBranch     = "main"
	repoZipURL     = "https://github.com/" + repoUser + "/" + repoName + "/archive/refs/heads/" + repoBranch + ".zip"
	consoleExeName = "firefly-console.exe"
	serverExeName  = "firefly.exe"
	managerExeName = "firefly-manager.exe"
	shortcutName   = "Firefly 服务器控制台.lnk"

	winW = 660
	winH = 390

	wsOverlappedWindow = 0x00CF0000
	wsVisible          = 0x10000000
	wsChild            = 0x40000000
	wsTabStop          = 0x00010000
	bsPushButton       = 0x00000000
	bsDefPushButton    = 0x00000001
	ssLeft             = 0x00000000
	ssNoPrefix         = 0x0080
	wmSetFont          = 0x0030
	wmCommand          = 0x0111
	wmDestroy          = 0x0002
	pbmSetPos          = 0x0402
	pbmSetRange32      = 0x0406
	swShow             = 5
)

const (
	idStatus = 301
	idDetail = 302
	idProgress = 303
	idBtnLaunch = 101
	idBtnRetry  = 102
	idBtnClose  = 103
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pRegisterClassExW = user32.NewProc("RegisterClassExW")
	pCreateWindowExW  = user32.NewProc("CreateWindowExW")
	pDefWindowProcW   = user32.NewProc("DefWindowProcW")
	pGetMessageW      = user32.NewProc("GetMessageW")
	pTranslateMessage = user32.NewProc("TranslateMessage")
	pDispatchMessageW = user32.NewProc("DispatchMessageW")
	pSendMessageW     = user32.NewProc("SendMessageW")
	pSetWindowTextW   = user32.NewProc("SetWindowTextW")
	pLoadCursorW      = user32.NewProc("LoadCursorW")
	pGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	pSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
	pGetDpiForSystem  = user32.NewProc("GetDpiForSystem")
	pMessageBoxW      = user32.NewProc("MessageBoxW")
	pCreateFontW      = gdi32.NewProc("CreateFontW")
	pShellExecuteW    = shell32.NewProc("ShellExecuteW")
	pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	pGetDlgItem       = user32.NewProc("GetDlgItem")
	pEnableWindow     = user32.NewProc("EnableWindow")

	appHWnd    syscall.Handle
	fontHandle syscall.Handle
	uiScale    = 1.0
	busyFlag   int32
)

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     syscall.Handle
	hIcon         syscall.Handle
	hCursor       syscall.Handle
	hbrBackground syscall.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       syscall.Handle
}

type w32msg struct {
	hwnd    syscall.Handle
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ X, Y int32 }
	private uint32
}

func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}
func u16Ptr(s string) uintptr { return uintptr(unsafe.Pointer(u16(s))) }

func sc(v int32) int32 { return int32(float64(v) * uiScale) }

func makeFont() syscall.Handle {
	px := int32(15 * uiScale)
	if px < 12 {
		px = 12
	}
	h, _, _ := pCreateFontW.Call(uintptr(int32(-px)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 0, 0, u16Ptr("Microsoft YaHei UI"))
	return syscall.Handle(h)
}

func makeControl(parent syscall.Handle, class, text string, style uint32, x, y, w, h int32, id int) uintptr {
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

func ctrlHwnd(id int) uintptr {
	h, _, _ := pGetDlgItem.Call(uintptr(appHWnd), uintptr(id))
	return h
}

func setText(id int, text string) {
	if h := ctrlHwnd(id); h != 0 {
		pSetWindowTextW.Call(h, u16Ptr(text))
	}
}

func setProgress(pos int) {
	if h := ctrlHwnd(idProgress); h != 0 {
		pSendMessageW.Call(h, pbmSetPos, uintptr(pos), 0)
	}
}

func enable(id int, on bool) {
	if h := ctrlHwnd(id); h != 0 {
		v := uintptr(0)
		if on {
			v = 1
		}
		pEnableWindow.Call(h, v)
	}
}

// ------------------------------------------------------------- install ------

func installDir() (string, error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return "", errors.New("无法获取 LOCALAPPDATA 目录")
	}
	return filepath.Join(local, "FireflyServer"), nil
}

func desktopDir() (string, error) {
	home, err := os.UserHomeDir()
	if err == nil {
		p := filepath.Join(home, "Desktop")
		if st, err2 := os.Stat(p); err2 == nil && st.IsDir() {
			return p, nil
		}
	}
	if local := os.Getenv("USERPROFILE"); local != "" {
		p := filepath.Join(local, "Desktop")
		if st, err2 := os.Stat(p); err2 == nil && st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("找不到桌面目录")
}

func newDownloadClient() *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   7 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{Transport: tr, Timeout: 90 * time.Second}
}

func fetchURL(client *http.Client, u string, onBytes func(cur, total int64)) ([]byte, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "firefly-server-setup/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d (%s)", resp.StatusCode, u)
	}
	total := resp.ContentLength
	var buf bytes.Buffer
	chunk := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			if onBytes != nil {
				onBytes(int64(buf.Len()), total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}
	if buf.Len() == 0 {
		return nil, errors.New("下载内容为空")
	}
	return buf.Bytes(), nil
}

type jsdFlat struct {
	Files []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"files"`
}

// downloadZipFromJsDelivr rebuilds the repository archive file by file through
// the jsDelivr CDN, which is reachable in mainland China when GitHub is not.
func downloadZipFromJsDelivr(client *http.Client, progress func(int)) ([]byte, error) {
	metaURL := "https://data.jsdelivr.com/v1/package/gh/" + repoUser + "/" + repoName + "@" + repoBranch + "/flat"
	metaBytes, err := fetchURL(client, metaURL, nil)
	if err != nil {
		return nil, err
	}
	var meta jsdFlat
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return nil, fmt.Errorf("jsDelivr 列表解析失败：%w", err)
	}
	var files []string
	var total int64
	for _, f := range meta.Files {
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/")
		if name == "" || strings.HasSuffix(name, "/") || strings.Contains(name, "..") {
			continue
		}
		files = append(files, name)
		total += f.Size
	}
	if len(files) == 0 {
		return nil, errors.New("jsDelivr 未返回文件列表")
	}

	type fetched struct {
		idx  int
		data []byte
		err  error
	}
	jobs := make(chan int)
	results := make(chan fetched, len(files))
	workers := 2
	if len(files) < workers {
		workers = len(files)
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				name := files[i]
				primary := "https://cdn.jsdelivr.net/gh/" + repoUser + "/" + repoName + "@" + repoBranch + "/" + name
				data, ferr := fetchURL(client, primary, nil)
				if ferr != nil {
					alt := "https://fastly.jsdelivr.net/gh/" + repoUser + "/" + repoName + "@" + repoBranch + "/" + name
					data, ferr = fetchURL(client, alt, nil)
				}
				if ferr != nil {
					raw := "https://raw.githubusercontent.com/" + repoUser + "/" + repoName + "/" + repoBranch + "/" + name
					for _, proxy := range []string{"https://gh-proxy.com/", "https://hk.gh-proxy.com/"} {
						data, ferr = fetchURL(client, proxy+raw, nil)
						if ferr == nil {
							break
						}
					}
				}
				results <- fetched{idx: i, data: data, err: ferr}
			}
		}()
	}
	go func() {
		for i := range files {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	downloaded := make([][]byte, len(files))
	var firstErr error
	var done int64
	for r := range results {
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		downloaded[r.idx] = r.data
		done += int64(len(r.data))
		if progress != nil && total > 0 {
			p := int(done * 70 / total)
			if p > 70 {
				p = 70
			}
			progress(p)
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}

	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	prefix := repoName + "-" + repoBranch + "/"
	for i, name := range files {
		w, werr := zw.Create(prefix + name)
		if werr != nil {
			zw.Close()
			return nil, werr
		}
		if _, werr := w.Write(downloaded[i]); werr != nil {
			zw.Close()
			return nil, werr
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if zbuf.Len() == 0 {
		return nil, errors.New("jsDelivr 下载内容为空")
	}
	return zbuf.Bytes(), nil
}

// downloadZip fetches the repository archive from GitHub with retries, then
// falls back to mainland-friendly mirrors and the jsDelivr CDN.
func downloadZip(progress func(int)) ([]byte, error) {
	urls := []string{
		repoZipURL,
		"https://codeload.github.com/" + repoUser + "/" + repoName + "/zip/refs/heads/" + repoBranch,
		"https://gh-proxy.com/" + repoZipURL,
		"https://hk.gh-proxy.com/" + repoZipURL,
		"https://gh-proxy.org/" + repoZipURL,
		"https://ghproxy.net/" + repoZipURL,
		"https://ghfast.top/" + repoZipURL,
		"https://github.moeyy.xyz/" + repoZipURL,
	}
	var lastErr error
	client := newDownloadClient()
	report := func(cur, total int64) {
		if total > 0 && progress != nil {
			p := int(cur * 70 / total)
			if p > 70 {
				p = 70
			}
			progress(p)
		}
	}
	for _, u := range urls {
		data, err := fetchURL(client, u, report)
		if err == nil && len(data) > 0 {
			return data, nil
		}
		lastErr = err
	}
	if data, err := downloadZipFromJsDelivr(client, progress); err == nil && len(data) > 0 {
		return data, nil
	} else if err != nil {
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("下载失败")
	}
	return nil, lastErr
}

// extractZip strips the single top-level folder (cloud-drive-main/) from the archive.
func extractZip(data []byte, dest string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("源代码压缩包损坏：%w", err)
	}
	cleanDest := filepath.Clean(dest)
	_ = os.RemoveAll(cleanDest)
	if err := os.MkdirAll(cleanDest, 0o755); err != nil {
		return err
	}
	count := 0
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		parts := strings.SplitN(name, "/", 2)
		if len(parts) < 2 || parts[1] == "" {
			continue
		}
		rel := parts[1]
		target := filepath.Join(cleanDest, filepath.FromSlash(rel))
		if !strings.HasPrefix(filepath.Clean(target), cleanDest+string(os.PathSeparator)) && filepath.Clean(target) != cleanDest {
			continue
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			rc.Close()
			return err
		}
		_, cerr := io.Copy(out, rc)
		rc.Close()
		ocerr := out.Close()
		if cerr != nil {
			return cerr
		}
		if ocerr != nil {
			return ocerr
		}
		count++
	}
	if count == 0 {
		return errors.New("压缩包内没有文件")
	}
	return nil
}

func createShortcut(exePath, workDir, shortcutPath string) error {
	script := `$w = New-Object -ComObject WScript.Shell
$s = $w.CreateShortcut('` + strings.ReplaceAll(shortcutPath, "'", "''") + `')
$s.TargetPath = '` + strings.ReplaceAll(exePath, "'", "''") + `'
$s.WorkingDirectory = '` + strings.ReplaceAll(workDir, "'", "''") + `'
$s.Description = 'Firefly 服务器图形化控制台'
$s.IconLocation = '` + strings.ReplaceAll(exePath, "'", "''") + `,0'
$s.Save()
`
	enc := base64.StdEncoding.EncodeToString(utf16Bytes(script))
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", enc)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("PowerShell 创建快捷方式失败：%v %s", err, strings.TrimSpace(string(out)))
	}
	if _, statErr := os.Stat(shortcutPath); statErr != nil {
		return errors.New("快捷方式未生成：" + statErr.Error())
	}
	return nil
}

func utf16Bytes(s string) []byte {
	u := utf16.Encode([]rune(s))
	buf := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(buf[i*2:], v)
	}
	return buf
}

func uiState(status, detail string, progress int) {
	setText(idStatus, status)
	setText(idDetail, detail)
	setProgress(progress)
}

func writeEmbedded(name string, data []byte, dir string) error {
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o755); err != nil {
		return fmt.Errorf("写入 %s 失败：%w（如文件正被占用，请先关闭控制台/服务端后重试）", name, err)
	}
	return nil
}

func runInstall() {
	dir, err := installDir()
	if err != nil {
		uiState("安装失败", err.Error(), 0)
		enable(idBtnRetry, true)
		return
	}
	srcDir := filepath.Join(dir, "source")
	conPath := filepath.Join(dir, consoleExeName)
	uiState("正在写入内置程序（开箱即用）…", dir, 10)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		uiState("安装失败", err.Error(), 0)
		enable(idBtnRetry, true)
		return
	}
	// 1) 内置的预编译程序：服务端 + 管理器 + 图形化控制台。
	steps := []struct {
		name string
		data []byte
		pct  int
	}{
		{serverExeName, serverExeBytes, 35},
		{managerExeName, managerExeBytes, 55},
		{consoleExeName, consoleExeBytes, 75},
	}
	for _, st := range steps {
		uiState("正在安装 "+st.name+"…", filepath.Join(dir, st.name), st.pct)
		if err := writeEmbedded(st.name, st.data, dir); err != nil {
			uiState("写入内置程序失败", err.Error(), 0)
			enable(idBtnRetry, true)
			return
		}
	}
	// 2) 源代码：从 GitHub main 下载，仅作为源码参考/自行构建用；下载失败不影响开箱即用。
	srcNote := "已下载到：" + srcDir
	uiState("正在下载服务端源代码（GitHub / 国内镜像）…", repoURL, 78)
	data, derr := downloadZip(func(p int) {
		setProgress(78 + p/7)
	})
	if derr == nil {
		uiState("正在解压服务端源代码…", srcDir, 90)
		if eerr := extractZip(data, srcDir); eerr != nil {
			srcNote = "源代码解压失败（不影响使用）：" + eerr.Error()
		}
	} else {
		srcNote = "源代码下载失败（不影响使用；内置程序已可正常运行）：" + derr.Error()
	}
	// 3) 使用说明
	note := "Firefly 服务端已安装完成（开箱即用，无需再编译或手动编辑配置）：\r\n\r\n" +
		"图形化控制台：" + conPath + "\r\n" +
		"服务端程序：" + filepath.Join(dir, serverExeName) + "\r\n" +
		"管理器程序：" + filepath.Join(dir, managerExeName) + "\r\n" +
		"桌面快捷方式：" + shortcutName + "\r\n" +
		"服务端源代码：" + srcNote + "\r\n" +
		"仓库：" + repoURL + "\r\n\r\n" +
		"使用方法：\r\n" +
		"1. 双击桌面「Firefly 服务器控制台」。\r\n" +
		"2. 点击「▶ 启动服务端」，服务端即可直接运行。\r\n" +
		"3. 默认储存路径位于 C 盘当前用户文件夹（C:\\Users\\<用户名>\\FireflyServer\\ 下的 files / encrypted / trash / data），\r\n" +
		"   可在控制台「用户文件储存路径」中分别修改普通文件、加密文件、回收站的储存路径并保存（保存后自动重启服务端生效）。\r\n" +
		"4. 首次打开控制台会在其所在目录自动生成 config.json（默认配置即可直接使用）。\r\n" +
		"5. 控制台还可修改公网地址、启用/配置 WebDAV；默认账号 1 / 1，登录后请立即修改密码。\r\n" +
		"6. 服务端监听 0.0.0.0:8080（WebDAV 8081，管理器 127.0.0.1:8090），局域网访问请放行 Windows 防火墙。\r\n"
	_ = os.WriteFile(filepath.Join(dir, "使用说明.txt"), []byte("\xEF\xBB\xBF"+note), 0o644)

	uiState("正在创建桌面快捷方式…", shortcutName, 96)
	desk, derr2 := desktopDir()
	if derr2 != nil {
		uiState("创建快捷方式失败", derr2.Error(), 92)
		enable(idBtnRetry, true)
		return
	}
	if cerr := createShortcut(conPath, dir, filepath.Join(desk, shortcutName)); cerr != nil {
		uiState("创建快捷方式失败", cerr.Error()+"。可手动双击 "+conPath, 92)
		enable(idBtnRetry, true)
		return
	}
	if derr != nil {
		uiState("安装完成（开箱即用）", "已安装服务端与图形化控制台；源代码下载失败（不影响使用）："+derr.Error(), 100)
	} else {
		uiState("安装完成（开箱即用）", "已安装服务端与图形化控制台；源代码："+srcDir+"；桌面已创建「Firefly 服务器控制台」快捷方式", 100)
	}
	enable(idBtnRetry, true)
	enable(idBtnLaunch, true)
}
func launchConsole() {
	dir, err := installDir()
	if err != nil {
		return
	}
	conPath := filepath.Join(dir, consoleExeName)
	pShellExecuteW.Call(0, u16Ptr("open"), u16Ptr(conPath), 0, u16Ptr(dir), 1)
}

func wndProc(hwnd syscall.Handle, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmCommand:
		switch int(wparam & 0xFFFF) {
		case idBtnLaunch:
			launchConsole()
		case idBtnRetry:
			enable(idBtnRetry, false)
			enable(idBtnLaunch, false)
			go runInstall()
		case idBtnClose:
			os.Exit(0)
		}
		return 0
	case wmDestroy:
		os.Exit(0)
	}
	r, _, _ := pDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wparam, lparam)
	return r
}

func main() {
	runtime.LockOSThread()

	// Headless helper: --elevated not used here, but keep single instance simple.
	pSetProcessDPIAware.Call()
	if dpi, _, _ := pGetDpiForSystem.Call(); dpi > 0 {
		uiScale = float64(dpi) / 96.0
		if uiScale < 1 {
			uiScale = 1
		}
	}
	hinst, _, _ := pGetModuleHandleW.Call(0)
	cb := syscall.NewCallback(wndProc)
	className := u16("FireflyServerSetupWnd")
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		lpfnWndProc:   cb,
		hInstance:     syscall.Handle(hinst),
		hCursor:       syscall.Handle(mustLoadCursor(32512)),
		hbrBackground: 6,
		lpszClassName: className,
	}
	if ic, _, _ := user32.NewProc("LoadIconW").Call(0, 32512); ic != 0 {
		wc.hIcon = syscall.Handle(ic)
		wc.hIconSm = syscall.Handle(ic)
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	ww, wh := sc(winW), sc(winH)
	sw, _, _ := pGetSystemMetrics.Call(0)
	sh, _, _ := pGetSystemMetrics.Call(1)
	hwnd, _, _ := pCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(className)), u16Ptr("Firefly 服务端安装"),
		uintptr(wsOverlappedWindow|wsVisible),
		uintptr((int(sw)-int(ww))/2), uintptr((int(sh)-int(wh))/2), uintptr(ww), uintptr(wh),
		0, 0, uintptr(hinst), 0,
	)
	if hwnd == 0 {
		return
	}
	appHWnd = syscall.Handle(hwnd)
	fontHandle = makeFont()

	makeControl(appHWnd, "STATIC", "Firefly 服务端安装", wsChild|wsVisible|ssLeft|ssNoPrefix, 20, 16, 590, 30, 0)
	makeControl(appHWnd, "STATIC", "安装开箱即用的服务端（内置服务端程序 + 图形化控制台），并下载服务端源代码；桌面会创建控制台快捷方式。", wsChild|wsVisible|ssLeft|ssNoPrefix, 20, 52, 590, 44, 0)
	makeControl(appHWnd, "STATIC", "准备中…", wsChild|wsVisible|ssLeft|ssNoPrefix, 20, 100, 590, 28, idStatus)
	makeControl(appHWnd, "msctls_progress32", "", wsChild|wsVisible, 20, 136, 590, 20, idProgress)
	makeControl(appHWnd, "STATIC", "", wsChild|wsVisible|ssLeft|ssNoPrefix, 20, 166, 590, 78, idDetail)
	makeControl(appHWnd, "BUTTON", "启动控制台", wsChild|wsVisible|wsTabStop|bsDefPushButton, 20, 264, 150, 40, idBtnLaunch)
	makeControl(appHWnd, "BUTTON", "重新安装", wsChild|wsVisible|wsTabStop|bsPushButton, 184, 264, 130, 40, idBtnRetry)
	makeControl(appHWnd, "BUTTON", "关闭", wsChild|wsVisible|wsTabStop|bsPushButton, 328, 264, 110, 40, idBtnClose)
	enable(idBtnLaunch, false)
	enable(idBtnRetry, false)
	prog := ctrlHwnd(idProgress)
	if prog != 0 {
		pSendMessageW.Call(prog, pbmSetRange32, 0, 100)
		pSendMessageW.Call(prog, pbmSetPos, 0, 0)
	}

	go runInstall()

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

var _ = swShow
