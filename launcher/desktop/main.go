// Firefly desktop client: a self-contained native Windows application that hosts
// the Firefly web UI inside a WebView2 window. It behaves like real desktop software:
//   - own window with the Firefly icon and a dark native title bar (no browser chrome)
//   - system tray icon with menu (show / server manager / open in browser / quit)
//   - closing the window minimizes to tray; quitting from the tray exits
//   - single instance (a second launch brings the existing window to front)
//   - remembers window position, size and maximized state
//   - browser context menus and accelerator keys are disabled
//   - target=_blank links open in the system default browser
//   - WebView cache (not cookies / login) is cleared on exit
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"firefly-launcher/internal/edge"
	"firefly-launcher/internal/w32"
	"firefly-launcher/internal/webview2"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	appTitle      = "firefly网盘"
	windowClass   = "FireflyLauncherMainWnd"
	trayClass     = "FireflyLauncherTrayWnd"
	trayCallback  = w32.WMApp + 1
	swHide        = 0
	swShow        = 5
	swRestore     = 9
	swShowMax     = 3
	wmClose       = 0x0010
	wmQueryEnd    = 0x0011
	wmEndSession  = 0x0016
	wmSetIcon     = 0x0080
	wmXButtonUp   = 0x020C
	wmExitSize    = 0x0232
	wmNull        = 0x0000
	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	wmCtxMenu     = 0x007B
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
	iconBig       = 1
	iconSmall     = 0
	vkF5          = 0x74
	vkR           = 0x52
	vkControl     = 0x11
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	pGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	pSetWindowLongPtrW             = user32.NewProc("SetWindowLongPtrW")
	pCallWindowProcW               = user32.NewProc("CallWindowProcW")
	pSendMessageW                  = user32.NewProc("SendMessageW")
	pShowWindow                    = user32.NewProc("ShowWindow")
	pSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	pIsZoomed                      = user32.NewProc("IsZoomed")
	pIsIconic                      = user32.NewProc("IsIconic")
	pFindWindowW                   = user32.NewProc("FindWindowW")
	pGetWindowRect                 = user32.NewProc("GetWindowRect")
	pSetWindowPos                  = user32.NewProc("SetWindowPos")
	pGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	pCreateWindowExW               = user32.NewProc("CreateWindowExW")
	pRegisterClassExW              = user32.NewProc("RegisterClassExW")
	pDefWindowProcW                = user32.NewProc("DefWindowProcW")
	pGetMessageW                   = user32.NewProc("GetMessageW")
	pTranslateMessage              = user32.NewProc("TranslateMessage")
	pDispatchMessageW              = user32.NewProc("DispatchMessageW")
	pPostMessageW                  = user32.NewProc("PostMessageW")
	pCreatePopupMenu               = user32.NewProc("CreatePopupMenu")
	pAppendMenuW                   = user32.NewProc("AppendMenuW")
	pTrackPopupMenu                = user32.NewProc("TrackPopupMenu")
	pSetMenuDefaultItem            = user32.NewProc("SetMenuDefaultItem")
	pDestroyMenu                   = user32.NewProc("DestroyMenu")
	pGetCursorPos                  = user32.NewProc("GetCursorPos")
	pRegisterWindowMessageW        = user32.NewProc("RegisterWindowMessageW")
	pGetKeyState                   = user32.NewProc("GetKeyState")
	pLoadIconW                     = user32.NewProc("LoadIconW")
	pSetWindowTextW                = user32.NewProc("SetWindowTextW")
	pMessageBoxW                   = user32.NewProc("MessageBoxW")
	pExtractIconExW                = shell32.NewProc("ExtractIconExW")
	pShellNotifyIconW              = shell32.NewProc("Shell_NotifyIconW")
	pShellExecuteW                 = shell32.NewProc("ShellExecuteW")
	pCreateMutexW                  = kernel32.NewProc("CreateMutexW")
	pDwmSetWindowAttribute         = dwmapi.NewProc("DwmSetWindowAttribute")
)

type launcherConfig struct {
	URL        string `json:"url"`
	ManagerURL string `json:"manager_url"`
	Profile    string `json:"profile"`
	PublicURL  string `json:"public_url"`
}

type serverConfig struct {
	Listen  string `json:"listen"`
	Manager struct {
		Listen string `json:"listen"`
	} `json:"manager"`
}

type windowState struct {
	X         int32 `json:"x"`
	Y         int32 `json:"y"`
	W         int32 `json:"w"`
	H         int32 `json:"h"`
	Maximized bool  `json:"maximized"`
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type notifyIconData struct {
	CbSize           uint32
	HWnd             windows.HWND
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            windows.Handle
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     windows.Handle
}

const (
	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 0x01
	nifIcon    = 0x02
	nifTip     = 0x04
	nifInfo    = 0x10
	niifInfo   = 0x01

	mfString    = 0x0000
	mfSeparator = 0x0800

	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	tpmNoNotify    = 0x0080
)

type appState struct {
	wv            webview2.WebView
	hwnd          windows.HWND
	origProc      uintptr
	quitting      bool
	baseURL       string
	managerURL    string
	managerExe    string
	managerCfg    string
	profileDir    string
	serverFile    string
	publicFile    string
	publicURL     string
	tailscaleFile string
	tailscaleURL  string
	keepCache     bool
	devtools      bool

	windowFile   string
	lastNormal   winRect
	maximized    bool
	balloonShown bool

	trayHwnd     windows.HWND
	largeIcon    windows.Handle
	smallIcon    windows.Handle
	taskbarMsg   uint32
	singleHandle windows.Handle
}

var app *appState
var debugLog *os.File

func dbg(format string, args ...interface{}) {
	if debugLog == nil {
		return
	}
	fmt.Fprintf(debugLog, format+"\n", args...)
}

func main() {
	runtime.LockOSThread()
	if os.Getenv("FFL_DEBUG") != "" {
		if f, err := os.OpenFile(filepath.Join(os.TempDir(), "ffl-debug.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			debugLog = f
		}
	}
	dbg("start")

	urlFlag := flag.String("url", "", "override web UI URL")
	managerFlag := flag.Bool("manager", false, "open the local server manager panel")
	keepCache := flag.Bool("keep-cache", false, "do not clear WebView cache on exit")
	profileFlag := flag.String("profile", "", "override WebView user data directory")
	devtools := flag.Bool("devtools", false, "enable DevTools and the default context menu")
	flag.Parse()

	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "locate executable:", err)
		os.Exit(1)
	}
	exeDir := filepath.Dir(exe)
	lc := loadLauncherConfig(exeDir)
	sc := loadServerConfig(exeDir)

	profile := lc.Profile
	if *profileFlag != "" {
		profile = *profileFlag
	}
	if profile == "" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			profile = filepath.Join(local, "FireflyLauncher", "profile")
		} else if home, _ := os.UserHomeDir(); home != "" {
			profile = filepath.Join(home, ".firefly", "launcher-profile")
		} else {
			profile = filepath.Join(os.TempDir(), "firefly-launcher-profile")
		}
	}
	_ = os.MkdirAll(profile, 0o755)
	stateFile := defaultStateFile(profile)
	serverFile := defaultServerFile(profile)
	publicFile := defaultPublicFile(profile)
	publicURL := readSavedPublicURL(publicFile)
	tailscaleFile := defaultTailscaleFile(profile)
	tailscaleURL := readSavedTailscale(tailscaleFile)
	if publicURL == "" {
		if v, ok := normalizePublicURL(lc.PublicURL); ok {
			publicURL = v
		}
	}

	// Server address priority: -url flag > address saved from the settings / connect page
	// (LAN discovery, LAN IP or public IP/domain) > launcher.json > local loopback.
	loopbackURL := "http://" + loopbackAddr(sc.Listen, "8080")
	baseURL := readSavedServer(serverFile)
	if baseURL != "" {
		dbg("using saved server %s", baseURL)
	} else {
		baseURL = lc.URL
	}
	if baseURL == "" {
		baseURL = loopbackURL
	}
	managerURL := lc.ManagerURL
	if managerURL == "" {
		managerURL = "http://" + loopbackAddr(sc.Manager.Listen, "8090")
	}
	target := baseURL
	if *managerFlag {
		target = managerURL
	}
	if *urlFlag != "" {
		target = *urlFlag
	}

	dbg("baseURL=%s managerURL=%s target=%s profile=%s", baseURL, managerURL, target, profile)

	// Single instance: bring the existing window to the front instead of opening a second one.
	if h, already := acquireSingleInstance(); already {
		dbg("already running, exiting")
		return
	} else {
		app = &appState{singleHandle: h}
	}

	// Finish any cache cleanup interrupted by a forced close last time.
	clearLauncherCache(profile)

	enableDPIAwareness()
	scale := systemScale()

	saved, hasSaved := loadWindowState(stateFile)
	width, height := int(1280*scale), int(860*scale)
	if hasSaved {
		width, height = int(saved.W), int(saved.H)
	}

	wv := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     *devtools,
		DataPath:  profile,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  appTitle,
			Width:  uint(width),
			Height: uint(height),
			Center: true,
		},
	})
	if wv == nil {
		dbg("NewWithOptions returned nil")
		showFatal("无法创建 firefly网盘 窗口。\n\n请确认系统已安装 Microsoft Edge WebView2 运行时后重试。")
		return
	}
	dbg("webview created")

	a := app
	a.wv = wv
	a.hwnd = windows.HWND(wv.Window())
	a.baseURL = baseURL
	a.managerURL = managerURL
	a.managerExe = findManagerExe(exeDir)
	a.managerCfg = findConfigFile(exeDir)
	a.profileDir = profile
	a.serverFile = serverFile
	a.publicFile = publicFile
	a.publicURL = publicURL
	a.tailscaleFile = tailscaleFile
	a.tailscaleURL = tailscaleURL
	a.keepCache = *keepCache
	a.devtools = *devtools
	a.windowFile = stateFile
	a.maximized = hasSaved && saved.Maximized
	if hasSaved {
		a.lastNormal = winRect{Left: saved.X, Top: saved.Y, Right: saved.X + saved.W, Bottom: saved.Y + saved.H}
	} else {
		var rc winRect
		pGetWindowRect.Call(uintptr(a.hwnd), uintptr(unsafe.Pointer(&rc)))
		a.lastNormal = rc
	}

	// Window icons taken from the exe's embedded icon resources.
	loadIcons(exe)
	if a.largeIcon != 0 {
		pSendMessageW.Call(uintptr(a.hwnd), wmSetIcon, iconBig, uintptr(a.largeIcon))
	}
	if a.smallIcon != 0 {
		pSendMessageW.Call(uintptr(a.hwnd), wmSetIcon, iconSmall, uintptr(a.smallIcon))
	}

	// Dark native title bar to match the app theme.
	dark := int32(1)
	pDwmSetWindowAttribute.Call(uintptr(a.hwnd), 20, uintptr(unsafe.Pointer(&dark)), 4)
	pDwmSetWindowAttribute.Call(uintptr(a.hwnd), 19, uintptr(unsafe.Pointer(&dark)), 4)

	configureWebView(a, wv, *devtools)

	// Restore saved window geometry.
	if hasSaved && rectVisible(a.lastNormal) {
		pSetWindowPos.Call(uintptr(a.hwnd), 0, uintptr(saved.X), uintptr(saved.Y), uintptr(saved.W), uintptr(saved.H), swpNoZOrder|swpNoActivate)
	}
	if a.maximized {
		pShowWindow.Call(uintptr(a.hwnd), swShowMax)
	}

	// Hook the window procedure so the close button minimizes to the tray.
	newProc := windows.NewCallback(mainWndProc)
	orig, _, _ := pSetWindowLongPtrW.Call(uintptr(a.hwnd), ^uintptr(3), newProc) // GWLP_WNDPROC = -4
	a.origProc = orig

	startTray()
	dbg("tray started hwnd=%d", a.trayHwnd)

	if *managerFlag {
		a.ensureManager()
	}
	if *managerFlag || *urlFlag != "" || serverReachable(baseURL) {
		wv.Navigate(target)
		dbg("navigate called")
	} else {
		dbg("server not reachable, showing connect page: %s", baseURL)
		a.showConnectPage("无法连接 "+baseURL+"，请确认服务器已启动，或在下方搜索 / 填写其它地址。", baseURL)
	}
	wv.Run()
	dbg("run loop exited")

	// Run() returns after the window is destroyed (quit from tray or session end).
	removeTrayIcon()
	a.saveWindowState()
	if !*keepCache {
		clearLauncherCache(profile)
	}
}

func systemUsesLightTheme() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 1
}

func configureWebView(a *appState, wv webview2.WebView, devtools bool) {
	if s, err := wv.Settings(); err == nil && s != nil {
		dbg("settings ok")
		_ = s.PutAreDefaultContextMenusEnabled(devtools)
		_ = s.PutAreDevToolsEnabled(devtools)
		_ = s.PutIsStatusBarEnabled(false)
		_ = s.PutIsZoomControlEnabled(false)
		_ = s.PutIsPinchZoomEnabled(false)
		_ = s.PutIsSwipeNavigationEnabled(false)
		_ = s.PutIsBuiltInErrorPageEnabled(true)
		_ = s.PutAreBrowserAcceleratorKeysEnabled(false)
		if ua, err := s.GetUserAgent(); err == nil && !strings.Contains(ua, "FireflyDesktop") {
			_ = s.PutUserAgent(ua + " FireflyDesktop/2.0")
		}
	} else {
		dbg("settings error: %v", err)
	}
	// Match the system theme background before first paint to avoid a flash.
	bg := byte(0)
	if systemUsesLightTheme() {
		bg = 255
	}
	dbg("SetBackgroundColor: %v", wv.SetBackgroundColor(bg, bg, bg))
	scale := systemScale()
	wv.SetSize(int(920*scale), int(620*scale), webview2.HintMin)
	dbg("configured")

	// F5 / Ctrl+R reload; everything else is up to the page.
	wv.SetAcceleratorKeyCallback(func(vkey uint) bool {
		if vkey == vkF5 {
			wv.Reload()
			return true
		}
		if vkey == vkR {
			if st, _, _ := pGetKeyState.Call(vkControl); st&0x8000 != 0 {
				wv.Reload()
				return true
			}
		}
		return false
	})

	// Keep our own window title instead of letting the page rename the window.
	wv.SetNavigationCompletedCallback(func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {
		ok, _ := args.GetIsSuccess()
		st, _ := args.GetWebErrorStatus()
		src, _ := sender.GetSource()
		dbg("navigation completed ok=%v errStatus=%d src=%q", ok, st, src)
		if a != nil && a.hwnd != 0 {
			title, _ := windows.UTF16PtrFromString(appTitle)
			pSetWindowTextW.Call(uintptr(a.hwnd), uintptr(unsafe.Pointer(title)))
		}
	})

	// External links (target=_blank) open in the system default browser.
	// Messages from the connect page / settings page drive LAN discovery and server switching.
	wv.OnWebMessage(func(msg string) {
		dbg("web message: %s", msg)
		switch {
		case strings.HasPrefix(msg, "open-external:"):
			openExternal(strings.TrimPrefix(msg, "open-external:"))
		case strings.HasPrefix(msg, "switch-server:"):
			a.handleSwitchServer(strings.TrimPrefix(msg, "switch-server:"))
		case strings.HasPrefix(msg, "set-public-url:"):
			a.handleSetPublicURL(strings.TrimPrefix(msg, "set-public-url:"))
		case strings.HasPrefix(msg, "set-tailscale-url:"):
			a.handleSetTailscaleURL(strings.TrimPrefix(msg, "set-tailscale-url:"))
		case msg == "discover":
			a.handleDiscover()
		case msg == "open-netdisk":
			a.wv.Dispatch(func() {
				if a.baseURL != "" {
					a.wv.Navigate(a.baseURL)
				}
			})
		}
	})
	wv.Init(`(function () {
  document.addEventListener('click', function (e) {
    var t = e.target;
    while (t && t.tagName !== 'A') t = t.parentElement;
    if (t && t.target === '_blank' && t.href) {
      e.preventDefault();
      e.stopPropagation();
      try {
        if (window.chrome && window.chrome.webview) window.chrome.webview.postMessage('open-external:' + t.href);
        else window.open(t.href, '_blank');
      } catch (err) {}
    }
  }, true);
})();`)
	// JS bridge for the web UI (settings page "更换连接方式"): same method names as the
	// Android launcher so Settings.vue works on both clients.
	wv.Init(`(function () {
  if (window.FireflyNative) return;
  var curPublic = ` + jsonQuote(a.publicURL) + `;
  var curTailscale = ` + jsonQuote(a.tailscaleURL) + `;
  window.FireflyNative = {
    platform: 'windows',
    serverOptions: function () {
      return JSON.stringify({ current: (window.location ? window.location.origin : ''), options: [] });
    },
    getPublicUrl: function () { return curPublic; },
    setPublicUrl: function (url) {
      curPublic = String(url || '');
      if (window.chrome && window.chrome.webview) window.chrome.webview.postMessage('set-public-url:' + curPublic);
    },
    getTailscaleUrl: function () { return curTailscale; },
    setTailscaleUrl: function (url) {
      curTailscale = String(url || '');
      if (window.chrome && window.chrome.webview) window.chrome.webview.postMessage('set-tailscale-url:' + curTailscale);
    },
    switchServer: function (url) {
      if (url && window.chrome && window.chrome.webview) window.chrome.webview.postMessage('switch-server:' + String(url));
    },
    discoverServers: function () {
      if (window.chrome && window.chrome.webview) window.chrome.webview.postMessage('discover');
      return '';
    }
  };
})();`)
}

// mainWndProc intercepts close/session messages and forwards everything else to
// the original WebView2 window procedure.
func mainWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	a := app
	if a == nil || a.origProc == 0 {
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	switch msg {
	case wmClose:
		if a.quitting {
			return a.callOrig(hwnd, msg, wp, lp)
		}
		a.saveWindowState()
		pShowWindow.Call(hwnd, swHide)
		a.showTrayBalloonOnce()
		return 0
	case wmQueryEnd:
		a.quitting = true
		a.saveWindowState()
		return 1
	case wmEndSession:
		if wp != 0 {
			a.quitting = true
			a.saveWindowState()
		}
		return a.callOrig(hwnd, msg, wp, lp)
	case wmExitSize:
		a.recordNormalRect()
		return a.callOrig(hwnd, msg, wp, lp)
	case wmXButtonUp:
		switch wp >> 16 {
		case 1:
			a.wv.GoBack()
		case 2:
			a.wv.GoForward()
		}
		return 0
	}
	return a.callOrig(hwnd, msg, wp, lp)
}

func (a *appState) callOrig(hwnd, msg, wp, lp uintptr) uintptr {
	r, _, _ := pCallWindowProcW.Call(a.origProc, hwnd, msg, wp, lp)
	return r
}

// ---------------------------------------------------------------- tray ----

func startTray() {
	a := app
	ready := make(chan windows.HWND, 1)
	go func() {
		runtime.LockOSThread()
		var hinst windows.Handle
		_ = windows.GetModuleHandleEx(0, nil, &hinst)
		cls, _ := windows.UTF16PtrFromString(trayClass)
		wc := w32.WndClassExW{
			CbSize:        uint32(unsafe.Sizeof(w32.WndClassExW{})),
			HInstance:     hinst,
			LpszClassName: cls,
			LpfnWndProc:   windows.NewCallback(trayWndProc),
		}
		pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		hwnd, _, _ := pCreateWindowExW.Call(
			0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(cls)),
			0, 0, 0, 0, 0, 0, 0, uintptr(hinst), 0,
		)
		ready <- windows.HWND(hwnd)
		var msg w32.Msg
		for {
			r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}()
	a.trayHwnd = <-ready
	m, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(m)))
	a.taskbarMsg = uint32(r)
	a.addTrayIcon()
}

func trayWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	a := app
	if a == nil {
		return 0
	}
	if a.taskbarMsg != 0 && uint32(msg) == a.taskbarMsg {
		a.addTrayIcon()
		return 0
	}
	if msg == trayCallback {
		switch lp & 0xFFFF {
		case wmLButtonUp, wmLButtonDbl:
			a.showMainWindow()
		case wmRButtonUp, wmCtxMenu:
			a.showTrayMenu()
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func (a *appState) trayIconData() notifyIconData {
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = a.trayHwnd
	nid.UID = 1
	return nid
}

func (a *appState) addTrayIcon() {
	if a.trayHwnd == 0 {
		return
	}
	nid := a.trayIconData()
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMessage = trayCallback
	nid.HIcon = a.smallIcon
	copy(nid.SzTip[:], windows.StringToUTF16(appTitle))
	r, _, _ := pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	dbg("tray icon add result=%d", r)
}

func removeTrayIcon() {
	a := app
	if a == nil || a.trayHwnd == 0 {
		return
	}
	nid := a.trayIconData()
	pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func (a *appState) showTrayBalloonOnce() {
	if a.balloonShown || a.trayHwnd == 0 {
		return
	}
	a.balloonShown = true
	nid := a.trayIconData()
	nid.UFlags = nifInfo
	nid.DwInfoFlags = niifInfo
	copy(nid.SzInfo[:], windows.StringToUTF16("firefly网盘仍在后台运行，点击托盘图标可重新打开。"))
	copy(nid.SzInfoTitle[:], windows.StringToUTF16(appTitle))
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func appendMenu(menu uintptr, flags uintptr, id uintptr, text string) {
	var p *uint16
	if text != "" {
		p, _ = windows.UTF16PtrFromString(text)
	}
	pAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(p)))
}

func (a *appState) showTrayMenu() {
	menu, _, _ := pCreatePopupMenu.Call()
	appendMenu(menu, mfString, 1, "打开 firefly网盘")
	appendMenu(menu, mfString, 5, "设置（服务器地址 / 公网地址）")
	appendMenu(menu, mfString, 2, "打开服务器管理器")
	appendMenu(menu, mfString, 3, "在浏览器中打开")
	appendMenu(menu, mfSeparator, 0, "")
	appendMenu(menu, mfString, 4, "退出 firefly网盘")
	pSetMenuDefaultItem.Call(menu, 1, 0)

	var pt w32.Point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForegroundWindow.Call(uintptr(a.trayHwnd))
	cmd, _, _ := pTrackPopupMenu.Call(menu,
		tpmRightButton|tpmReturnCmd|tpmNoNotify,
		uintptr(pt.X), uintptr(pt.Y), 0, uintptr(a.trayHwnd), 0)
	pPostMessageW.Call(uintptr(a.trayHwnd), wmNull, 0, 0)
	pDestroyMenu.Call(menu)

	switch cmd {
	case 1:
		a.showMainWindow()
	case 5:
		a.showLocalSettings()
	case 2:
		a.openManager()
	case 3:
		openExternal(a.baseURL)
	case 4:
		a.quit()
	}
}

// showLocalSettings opens the built-in local settings page (server address + public URL).
// It is rendered locally, so it works even when the server cannot be reached.
func (a *appState) showLocalSettings() {
	a.wv.Dispatch(func() {
		pShowWindow.Call(uintptr(a.hwnd), swShow)
		if r, _, _ := pIsIconic.Call(uintptr(a.hwnd)); r != 0 {
			pShowWindow.Call(uintptr(a.hwnd), swRestore)
		}
		pSetForegroundWindow.Call(uintptr(a.hwnd))
		reason := ""
		if a.baseURL != "" && !serverReachable(a.baseURL) {
			reason = "无法连接 " + a.baseURL + "，请确认服务器已启动，或在下方修改地址。"
		}
		a.showConnectPage(reason, a.baseURL)
	})
}

func (a *appState) showMainWindow() {
	a.wv.Dispatch(func() {
		pShowWindow.Call(uintptr(a.hwnd), swShow)
		if r, _, _ := pIsIconic.Call(uintptr(a.hwnd)); r != 0 {
			pShowWindow.Call(uintptr(a.hwnd), swRestore)
		}
		pSetForegroundWindow.Call(uintptr(a.hwnd))
	})
}

func (a *appState) openManager() {
	a.wv.Dispatch(func() {
		pShowWindow.Call(uintptr(a.hwnd), swShow)
		pSetForegroundWindow.Call(uintptr(a.hwnd))
		a.wv.Navigate(a.managerURL)
	})
	// If the manager panel is not running yet, start it in the background and
	// reload once it is ready (avoids showing "can't reach this page").
	go func() {
		addr := addrFromURL(a.managerURL)
		if addr == "" || dialOK(addr) {
			return
		}
		started := a.ensureManager()
		if started {
			a.wv.Dispatch(func() { a.wv.Navigate(a.managerURL) })
		}
	}()
}

// ensureManager makes sure the local manager panel (firefly-manager.exe) is
// listening. It starts the exe hidden when needed and waits briefly for the
// port to come up. Returns true when a new process was launched.
func (a *appState) ensureManager() bool {
	addr := addrFromURL(a.managerURL)
	if addr == "" || dialOK(addr) {
		return false
	}
	if a.managerExe == "" {
		dbg("manager exe not found")
		return false
	}
	args := []string{}
	if a.managerCfg != "" {
		args = append(args, "-config", a.managerCfg)
	}
	cmd := exec.Command(a.managerExe, args...)
	cmd.Dir = filepath.Dir(a.managerExe)
	// CREATE_NO_WINDOW keeps the console hidden; the manager keeps running
	// independently of the launcher window.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := cmd.Start(); err != nil {
		dbg("start manager failed: %v", err)
		return false
	}
	dbg("started manager pid=%d exe=%s cfg=%s", cmd.Process.Pid, a.managerExe, a.managerCfg)
	go func() { _ = cmd.Wait() }()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if dialOK(addr) {
			dbg("manager ready on %s", addr)
			return true
		}
		time.Sleep(120 * time.Millisecond)
	}
	dbg("manager did not become ready on %s", addr)
	return true
}

func addrFromURL(raw string) string {
	s := strings.TrimSpace(raw)
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if !strings.Contains(s, ":") {
		return ""
	}
	return s
}

func dialOK(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 350*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func (a *appState) quit() {
	a.wv.Dispatch(func() {
		a.quitting = true
		a.saveWindowState()
		removeTrayIcon()
		a.wv.Destroy()
	})
}

// ---------------------------------------------------------- window state ----

func defaultStateFile(profile string) string {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "FireflyLauncher", "window.json")
	}
	return filepath.Join(filepath.Dir(profile), "window.json")
}

func loadWindowState(path string) (windowState, bool) {
	var st windowState
	b, err := os.ReadFile(path)
	if err != nil {
		return st, false
	}
	if json.Unmarshal(b, &st) != nil {
		return st, false
	}
	return st, st.W >= 320 && st.H >= 240
}

func (a *appState) recordNormalRect() {
	if r, _, _ := pIsZoomed.Call(uintptr(a.hwnd)); r != 0 {
		return
	}
	if r, _, _ := pIsIconic.Call(uintptr(a.hwnd)); r != 0 {
		return
	}
	var rc winRect
	pGetWindowRect.Call(uintptr(a.hwnd), uintptr(unsafe.Pointer(&rc)))
	if rc.Right-rc.Left >= 320 && rc.Bottom-rc.Top >= 240 {
		a.lastNormal = rc
	}
}

func (a *appState) saveWindowState() {
	if a.windowFile == "" || a.hwnd == 0 {
		return
	}
	st := windowState{
		X: a.lastNormal.Left, Y: a.lastNormal.Top,
		W: a.lastNormal.Right - a.lastNormal.Left,
		H: a.lastNormal.Bottom - a.lastNormal.Top,
	}
	if r, _, _ := pIsZoomed.Call(uintptr(a.hwnd)); r != 0 {
		st.Maximized = true
	} else if r, _, _ := pIsIconic.Call(uintptr(a.hwnd)); r == 0 {
		var rc winRect
		pGetWindowRect.Call(uintptr(a.hwnd), uintptr(unsafe.Pointer(&rc)))
		if rc.Right-rc.Left >= 320 && rc.Bottom-rc.Top >= 240 {
			st.X, st.Y = rc.Left, rc.Top
			st.W, st.H = rc.Right-rc.Left, rc.Bottom-rc.Top
			a.lastNormal = rc
		}
	}
	if st.W < 320 || st.H < 240 {
		return
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(a.windowFile, b, 0o644)
}

func rectVisible(r winRect) bool {
	sw, _, _ := pGetSystemMetrics.Call(78) // SM_CXVIRTUALSCREEN
	sh, _, _ := pGetSystemMetrics.Call(79) // SM_CYVIRTUALSCREEN
	ox, _, _ := pGetSystemMetrics.Call(76) // SM_XVIRTUALSCREEN
	oy, _, _ := pGetSystemMetrics.Call(77) // SM_YVIRTUALSCREEN
	if sw == 0 || sh == 0 {
		return true
	}
	vx1, vy1 := int32(ox), int32(oy)
	vx2, vy2 := vx1+int32(sw), vy1+int32(sh)
	ix1, iy1 := max32(r.Left, vx1), max32(r.Top, vy1)
	ix2, iy2 := min32(r.Right, vx2), min32(r.Bottom, vy2)
	return ix2-ix1 >= 120 && iy2-iy1 >= 80
}

func max32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}

func min32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

// ----------------------------------------------------------- single inst ----

func acquireSingleInstance() (windows.Handle, bool) {
	name, _ := windows.UTF16PtrFromString(`Local\FireflyNetdiskLauncherSingleton`)
	r, _, lastErr := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if r == 0 {
		return 0, false
	}
	h := windows.Handle(r)
	if lastErr == windows.ERROR_ALREADY_EXISTS {
		cls, _ := windows.UTF16PtrFromString(windowClass)
		hwnd, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
		if hwnd != 0 {
			pShowWindow.Call(hwnd, swShow)
			if r, _, _ := pIsIconic.Call(hwnd); r != 0 {
				pShowWindow.Call(hwnd, swRestore)
			}
			pSetForegroundWindow.Call(hwnd)
		}
		_ = windows.CloseHandle(h)
		return 0, true
	}
	return h, false
}

// ------------------------------------------------------------------ misc ----

func enableDPIAwareness() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	r, _, _ := pSetProcessDpiAwarenessContext.Call(^uintptr(3))
	if r == 0 {
		pSetProcessDPIAware.Call()
	}
}

func systemScale() float64 {
	dpi, _, _ := pGetDpiForSystem.Call()
	if dpi == 0 {
		return 1
	}
	s := float64(dpi) / 96.0
	if s < 1 {
		s = 1
	}
	return s
}

func loadIcons(exePath string) {
	a := app
	p, _ := windows.UTF16PtrFromString(exePath)
	var large, small windows.Handle
	n, _, _ := pExtractIconExW.Call(uintptr(unsafe.Pointer(p)), 0,
		uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1)
	if n > 0 {
		a.largeIcon = large
		a.smallIcon = small
	}
	if a.smallIcon == 0 {
		h, _, _ := pLoadIconW.Call(0, 32512) // IDI_APPLICATION
		a.smallIcon = windows.Handle(h)
	}
	if a.largeIcon == 0 {
		a.largeIcon = a.smallIcon
	}
}

func openExternal(url string) {
	lower := strings.ToLower(strings.TrimSpace(url))
	if !(strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:")) {
		return
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(url)
	pShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, 1)
}

func showFatal(text string) {
	title, _ := windows.UTF16PtrFromString(appTitle)
	msg, _ := windows.UTF16PtrFromString(text)
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(msg)), uintptr(unsafe.Pointer(title)), 0x10)
}

// ---------------------------------------------------------------- config ----

func loadLauncherConfig(exeDir string) launcherConfig {
	var lc launcherConfig
	for _, dir := range candidateDirs(exeDir) {
		b, err := os.ReadFile(filepath.Join(dir, "launcher.json"))
		if err != nil {
			continue
		}
		if json.Unmarshal(b, &lc) == nil {
			return lc
		}
	}
	return lc
}

func loadServerConfig(exeDir string) serverConfig {
	var sc serverConfig
	for _, dir := range candidateDirs(exeDir) {
		b, err := os.ReadFile(filepath.Join(dir, "config.json"))
		if err != nil {
			continue
		}
		if json.Unmarshal(b, &sc) == nil {
			return sc
		}
	}
	return sc
}

func findManagerExe(exeDir string) string {
	for _, dir := range candidateDirs(exeDir) {
		p := filepath.Join(dir, "firefly-manager.exe")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// findConfigFile locates the real server config. dist/config.json is only a
// minimal stub (no web_dir / server_exe / ffmpeg_path), so prefer a config
// that actually carries the full server settings, falling back to any config.
func findConfigFile(exeDir string) string {
	first := ""
	for _, dir := range candidateDirs(exeDir) {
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
		if json.Unmarshal(b, &probe) == nil {
			if probe.WebDir != "" || probe.FFmpegPath != "" || probe.Manager.ServerExe != "" {
				return p
			}
		}
	}
	return first
}

func candidateDirs(start string) []string {
	out := []string{start}
	d := start
	for i := 0; i < 3; i++ {
		p := filepath.Dir(d)
		if p == d {
			break
		}
		out = append(out, p)
		d = p
	}
	return out
}

func loopbackAddr(listen, fallback string) string {
	if listen != "" {
		if _, port, err := net.SplitHostPort(listen); err == nil && port != "" {
			return net.JoinHostPort("127.0.0.1", port)
		}
	}
	return "127.0.0.1:" + fallback
}

// clearLauncherCache removes only cache directories inside the dedicated
// Firefly launcher profile. Cookies and login state are kept.
func clearLauncherCache(profile string) {
	roots := []string{
		filepath.Join(profile, "EBWebView"),
		filepath.Join(profile, "EBWebView", "Default"),
		profile,
		filepath.Join(profile, "Default"),
	}
	names := []string{
		"Cache", "Code Cache", "GPUCache", "DawnCache", "DawnGraphiteCache", "DawnWebGPUCache",
		"GrShaderCache", "ShaderCache",
		filepath.Join("Service Worker", "CacheStorage"),
		filepath.Join("Service Worker", "ScriptCache"),
		"IndexedDB",
	}
	for _, root := range roots {
		for _, name := range names {
			p := filepath.Join(root, name)
			if _, err := os.Lstat(p); err == nil {
				_ = os.RemoveAll(p)
			}
		}
	}
}

var _ = kernel32
