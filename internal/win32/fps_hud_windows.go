package win32

import (
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	gdi32                        = syscall.NewLazyDLL("gdi32.dll")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
	procCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW          = kernel32.NewProc("Process32FirstW")
	procProcess32NextW           = kernel32.NewProc("Process32NextW")
	procOpenProcess              = kernel32.NewProc("OpenProcess")
	procCloseHandle              = kernel32.NewProc("CloseHandle")
	procQueryFullProcessImageW   = kernel32.NewProc("QueryFullProcessImageNameW")

	procRegisterClassExW          = user32.NewProc("RegisterClassExW")
	procCreateWindowExW           = user32.NewProc("CreateWindowExW")
	procDefWindowProcW            = user32.NewProc("DefWindowProcW")
	procShowWindow                = user32.NewProc("ShowWindow")
	procSetWindowPos              = user32.NewProc("SetWindowPos")
	procSetLayeredWindowAttrs     = user32.NewProc("SetLayeredWindowAttributes")
	procSetTimer                  = user32.NewProc("SetTimer")
	procInvalidateRect            = user32.NewProc("InvalidateRect")
	procBeginPaint                = user32.NewProc("BeginPaint")
	procEndPaint                  = user32.NewProc("EndPaint")
	procGetMessageW               = user32.NewProc("GetMessageW")
	procTranslateMessage          = user32.NewProc("TranslateMessage")
	procDispatchMessageW          = user32.NewProc("DispatchMessageW")
	procPostQuitMessage           = user32.NewProc("PostQuitMessage")
	procGetForegroundWindow       = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId  = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowRect             = user32.NewProc("GetWindowRect")
	procDrawTextW                 = user32.NewProc("DrawTextW")
	procFillRect                  = user32.NewProc("FillRect")
	procFrameRect                 = user32.NewProc("FrameRect")

	procCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
	procCreateFontW      = gdi32.NewProc("CreateFontW")
	procSelectObject     = gdi32.NewProc("SelectObject")
	procDeleteObject     = gdi32.NewProc("DeleteObject")
	procSetBkMode        = gdi32.NewProc("SetBkMode")
	procSetTextColor     = gdi32.NewProc("SetTextColor")
)

type processEntry32W struct {
	dwSize              uint32
	cntUsage            uint32
	th32ProcessID       uint32
	th32DefaultHeapID   uintptr
	th32ModuleID        uint32
	cntThreads          uint32
	th32ParentProcessID uint32
	pcPriClassBase      int32
	dwFlags             uint32
	szExeFile           [260]uint16
}

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winPoint struct {
	X, Y int32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type paintStruct struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     winRect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

// IsProcessRunning checks via Toolhelp32 whether any process matching exeName is active.
func IsProcessRunning(exeName string) bool {
	target := strings.ToLower(strings.TrimSpace(filepath.Base(exeName)))
	if target == "" {
		return false
	}
	snap, _, _ := procCreateToolhelp32Snapshot.Call(0x00000002, 0) // TH32CS_SNAPPROCESS
	if snap == 0 || snap == ^uintptr(0) {
		return false
	}
	defer procCloseHandle.Call(snap)

	var pe processEntry32W
	pe.dwSize = uint32(unsafe.Sizeof(pe))
	ok, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&pe)))
	for ok != 0 {
		name := strings.ToLower(syscall.UTF16ToString(pe.szExeFile[:]))
		if name == target {
			return true
		}
		ok, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&pe)))
	}
	return false
}

func foregroundProcessInfo() (hwnd uintptr, exeBase string) {
	hwnd, _, _ = procGetForegroundWindow.Call()
	if hwnd == 0 {
		return 0, ""
	}
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return hwnd, ""
	}
	hProc, _, _ := procOpenProcess.Call(0x1000, 0, uintptr(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if hProc == 0 {
		return hwnd, ""
	}
	defer procCloseHandle.Call(hProc)

	buf := make([]uint16, 512)
	sz := uint32(len(buf))
	ok, _, _ := procQueryFullProcessImageW.Call(hProc, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&sz)))
	if ok == 0 {
		return hwnd, ""
	}
	return hwnd, strings.ToLower(filepath.Base(syscall.UTF16ToString(buf[:sz])))
}

type fpsOverlayState struct {
	mu       sync.RWMutex
	text     string
	bgBrush  uintptr
	brdBrush uintptr
	font     uintptr
}

var activeOverlay *fpsOverlayState

func fpsOverlayWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	const (
		wmDestroy    = 0x0002
		wmPaint      = 0x000F
		wmEraseBkgnd = 0x0014
	)
	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		st := activeOverlay
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 && st != nil {
			rc := winRect{Left: 0, Top: 0, Right: 96, Bottom: 28}
			_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), st.bgBrush)
			_, _, _ = procFrameRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), st.brdBrush)
			oldFont, _, _ := procSelectObject.Call(hdc, st.font)
			_, _, _ = procSetBkMode.Call(hdc, 1) // TRANSPARENT
			// Dark theme crisp mint-lime text (#EAF4DE in COLORREF BGR = 0xDEF4EA)
			_, _, _ = procSetTextColor.Call(hdc, 0x00DEF4EA)
			st.mu.RLock()
			txt := st.text
			st.mu.RUnlock()
			u16, _ := syscall.UTF16FromString(txt)
			if len(u16) > 1 {
				// DT_CENTER (1) | DT_VCENTER (4) | DT_SINGLELINE (0x20)
				_, _, _ = procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&rc)), 0x25)
			}
			_, _, _ = procSelectObject.Call(hdc, oldFont)
			_, _, _ = procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			return 0
		}
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

// RunFPSOverlayHUD renders a click-through, non-activating corner FPS badge over procName
// while procName is alive, reading FPS samples from reader.
func RunFPSOverlayHUD(procName, initialText string, reader func(start time.Time) string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const (
		wsPopup          = 0x80000000
		wsExLayered      = 0x00080000
		wsExTransparent  = 0x00000020
		wsExTopmost      = 0x00000008
		wsExToolWindow   = 0x00000080
		wsExNoActivate   = 0x08000000
		lwaAlpha         = 0x00000002
		swHide           = 0
		swShowNoActivate = 4
		hwndTopmost      = ^uintptr(0)
		swpNoActivate    = 0x0010
		swpNoSize        = 0x0001
		wmTimer          = 0x0113
	)

	st := &fpsOverlayState{text: initialText}
	// COLORREF is 0x00BBGGRR: #0F1A0D -> 0x000D1A0F, #72AF3A -> 0x003AAF72
	st.bgBrush, _, _ = procCreateSolidBrush.Call(0x000D1A0F)
	st.brdBrush, _, _ = procCreateSolidBrush.Call(0x003AAF72)
	face, _ := syscall.UTF16PtrFromString("Consolas")
	st.font, _, _ = procCreateFontW.Call(
		uintptr(^uint32(15)+1), // -16 px height
		0, 0, 0, 700,           // FW_BOLD
		0, 0, 0, 1, 0, 0, 5, 0, // CLEARTYPE_QUALITY = 5
		uintptr(unsafe.Pointer(face)),
	)
	activeOverlay = st
	defer func() {
		activeOverlay = nil
		if st.bgBrush != 0 {
			_, _, _ = procDeleteObject.Call(st.bgBrush)
		}
		if st.brdBrush != 0 {
			_, _, _ = procDeleteObject.Call(st.brdBrush)
		}
		if st.font != 0 {
			_, _, _ = procDeleteObject.Call(st.font)
		}
	}()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("GameHubFPSOverlayClass")
	winTitle, _ := syscall.UTF16PtrFromString("Game Hub FPS")
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(fpsOverlayWndProc),
		hInstance:     hInst,
		lpszClassName: clsName,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	exStyle := uintptr(wsExLayered | wsExTransparent | wsExTopmost | wsExToolWindow | wsExNoActivate)
	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(winTitle)),
		wsPopup,
		16, 16, 96, 28,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return nil
	}
	_, _, _ = procSetLayeredWindowAttrs.Call(hwnd, 0, 222, lwaAlpha)
	_, _, _ = procSetTimer.Call(hwnd, 1, 350, 0)

	targetLower := strings.ToLower(strings.TrimSpace(filepath.Base(procName)))
	startTime := time.Now()
	seenProc := false
	visible := false

	var m winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		if m.Message == wmTimer {
			alive := IsProcessRunning(targetLower)
			if alive {
				seenProc = true
			} else if seenProc || time.Since(startTime) > 15*time.Second {
				_, _, _ = procPostQuitMessage.Call(0)
				continue
			}

			fgHwnd, fgExe := foregroundProcessInfo()
			if alive && fgExe == targetLower {
				var r winRect
				if ok, _, _ := procGetWindowRect.Call(fgHwnd, uintptr(unsafe.Pointer(&r))); ok != 0 {
					_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(r.Left+14), uintptr(r.Top+14), 0, 0, swpNoSize|swpNoActivate)
				}
				if !visible {
					_, _, _ = procShowWindow.Call(hwnd, swShowNoActivate)
					visible = true
					_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
				}
			} else if visible {
				_, _, _ = procShowWindow.Call(hwnd, swHide)
				visible = false
			}

			nextTxt := reader(startTime)
			st.mu.Lock()
			changed := nextTxt != st.text
			st.text = nextTxt
			st.mu.Unlock()
			if changed && visible {
				_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
			}
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}
