//go:build windows

package win32

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
)

const (
	wmSetIcon                     = 0x0080
	iconSmall                     = 0
	iconBig                       = 1
	dwmwaUseImmersiveDarkModeWin10 = 19
	dwmwaUseImmersiveDarkMode      = 20
	dpiContextPerMonitorAwareV2   = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
)

var (
	dwmapi                         = syscall.NewLazyDLL("dwmapi.dll")
	procDwmSetWindowAttribute      = dwmapi.NewProc("DwmSetWindowAttribute")
	procExtractIconExW             = shell32.NewProc("ExtractIconExW")
	procSendMessageW               = user32.NewProc("SendMessageW")
	procDestroyIcon                = user32.NewProc("DestroyIcon")
	procGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW          = user32.NewProc("SetWindowLongPtrW")
	procMonitorFromWindow          = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW            = user32.NewProc("GetMonitorInfoW")
	procSetProcessDpiAwarenessCtx  = user32.NewProc("SetProcessDpiAwarenessContext")
	procCoInitializeEx             = ole32.NewProc("CoInitializeEx")
	procCoUninitialize             = ole32.NewProc("CoUninitialize")
	activeOwnerHWND                atomic.Uintptr
)

// NativeWindowOptions configures the embedded WebView2 desktop window.
type NativeWindowOptions struct {
	Title       string
	URL         string
	Width       int
	Height      int
	MinWidth    int
	MinHeight   int
	Fullscreen  bool
	DataDirName string
	Debug       bool
	OnReady     func(closeFn func())
}

type monitorInfo struct {
	cbSize    uint32
	rcMonitor winRect
	rcWork    winRect
	dwFlags   uint32
}

func applyFullscreenWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	const (
		wsBorder      = 0x00800000
		wsDlgFrame    = 0x00400000
		wsCaption     = wsBorder | wsDlgFrame
		wsThickFrame  = 0x00040000
		wsMinimizeBox = 0x00020000
		wsMaximizeBox = 0x00010000
		wsSysMenu     = 0x00080000
		wsPopup       = 0x80000000
		swpNoZOrder   = 0x0004
		swpFrameChg   = 0x0020
		swpShowWindow = 0x0040
		swMaximize    = 3
		monNearest    = 2
	)
	gwlStyle := ^uintptr(15) // -16
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlStyle)
	if style != 0 {
		newStyle := (style &^ uintptr(wsCaption|wsThickFrame|wsMinimizeBox|wsMaximizeBox|wsSysMenu)) | uintptr(wsPopup)
		_, _, _ = procSetWindowLongPtrW.Call(hwnd, gwlStyle, newStyle)
	}
	hMon, _, _ := procMonitorFromWindow.Call(hwnd, monNearest)
	var mi monitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if hMon != 0 {
		if ok, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			w := uintptr(mi.rcMonitor.Right - mi.rcMonitor.Left)
			h := uintptr(mi.rcMonitor.Bottom - mi.rcMonitor.Top)
			_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(mi.rcMonitor.Left), uintptr(mi.rcMonitor.Top), w, h, swpNoZOrder|swpFrameChg|swpShowWindow)
			return
		}
	}
	_, _, _ = procShowWindow.Call(hwnd, swMaximize)
}

func currentOwnerHWND() uintptr {
	return activeOwnerHWND.Load()
}

func enablePerMonitorDPI() {
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		_, _, _ = procSetProcessDpiAwarenessCtx.Call(dpiContextPerMonitorAwareV2)
	}
}

func applyDarkTitlebar(hwnd uintptr) {
	if hwnd == 0 || procDwmSetWindowAttribute.Find() != nil {
		return
	}
	var enabled int32 = 1
	r, _, _ := procDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&enabled)), unsafe.Sizeof(enabled))
	if r != 0 {
		_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkModeWin10, uintptr(unsafe.Pointer(&enabled)), unsafe.Sizeof(enabled))
	}
}

func applyExecutableIcons(hwnd uintptr) func() {
	exePath, err := os.Executable()
	if err != nil || hwnd == 0 || procExtractIconExW.Find() != nil {
		return func() {}
	}
	exePtr, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return func() {}
	}
	var largeIcon, smallIcon uintptr
	count, _, _ := procExtractIconExW.Call(
		uintptr(unsafe.Pointer(exePtr)),
		0,
		uintptr(unsafe.Pointer(&largeIcon)),
		uintptr(unsafe.Pointer(&smallIcon)),
		1,
	)
	if count == 0 {
		return func() {}
	}
	if largeIcon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconBig, largeIcon)
	}
	if smallIcon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, smallIcon)
	} else if largeIcon != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, largeIcon)
	}
	return func() {
		if largeIcon != 0 {
			_, _, _ = procDestroyIcon.Call(largeIcon)
		}
		if smallIcon != 0 {
			_, _, _ = procDestroyIcon.Call(smallIcon)
		}
	}
}

func webViewDataPath(dirName string) string {
	if dirName == "" {
		dirName = "GameHub"
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	p := filepath.Join(base, dirName, "WebView2")
	_ = os.MkdirAll(p, 0o755)
	return p
}

// RunNativeWindow hosts url inside a native Win32/WebView2 desktop window on the calling thread.
// It blocks until the user closes the window or the returned close callback is invoked.
func RunNativeWindow(opts NativeWindowOptions) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	enablePerMonitorDPI()

	const autoplayFlag = "--autoplay-policy=no-user-gesture-required"
	existingArgs := os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS")
	if !strings.Contains(existingArgs, "--autoplay-policy=") {
		if strings.TrimSpace(existingArgs) == "" {
			_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", autoplayFlag)
		} else {
			_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", existingArgs+" "+autoplayFlag)
		}
	}

	width := opts.Width
	if width <= 0 {
		width = 1200
	}
	height := opts.Height
	if height <= 0 {
		height = 780
	}

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     opts.Debug,
		DataPath:  webViewDataPath(opts.DataDirName),
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  opts.Title,
			Width:  uint(width),
			Height: uint(height),
			Center: true,
		},
	})
	if w == nil {
		return errors.New("WebView2 no disponible")
	}

	hwnd := uintptr(w.Window())
	activeOwnerHWND.Store(hwnd)
	defer activeOwnerHWND.Store(0)

	applyDarkTitlebar(hwnd)
	cleanupIcons := applyExecutableIcons(hwnd)
	defer cleanupIcons()

	if opts.MinWidth > 0 && opts.MinHeight > 0 {
		w.SetSize(opts.MinWidth, opts.MinHeight, webview2.HintMin)
	}
	if opts.Fullscreen {
		applyFullscreenWindow(hwnd)
	}

	var closeOnce sync.Once
	var closed atomic.Bool
	closeFn := func() {
		closeOnce.Do(func() {
			if closed.Load() {
				return
			}
			w.Dispatch(func() {
				if !closed.Load() {
					w.Destroy()
				}
			})
		})
	}
	if opts.OnReady != nil {
		opts.OnReady(closeFn)
	}

	w.Navigate(opts.URL)
	w.Run()
	closed.Store(true)
	return nil
}

// withSTAThread locks the current goroutine to an OS thread initialized for Windows STA COM dialogs.
func withSTAThread(fn func() (string, error)) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const coinitApartmentThreaded = 0x2
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	// S_OK (0) or S_FALSE (1) both require a balanced CoUninitialize.
	if hr == 0 || hr == 1 {
		defer procCoUninitialize.Call()
	}
	return fn()
}
