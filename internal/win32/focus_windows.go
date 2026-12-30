//go:build windows

package win32

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	modUser32Focus          = syscall.NewLazyDLL("user32.dll")
	procEnumWindowsFocus    = modUser32Focus.NewProc("EnumWindows")
	procGetWinThreadPID     = modUser32Focus.NewProc("GetWindowThreadProcessId")
	procGetClassNameFocus   = modUser32Focus.NewProc("GetClassNameW")
	procIsWinVisibleFocus   = modUser32Focus.NewProc("IsWindowVisible")
	procIsIconicFocus       = modUser32Focus.NewProc("IsIconic")
	procGetWinRectFocus     = modUser32Focus.NewProc("GetWindowRect")
	procShowWindowFocus     = modUser32Focus.NewProc("ShowWindow")
	procSetFgWindowFocus    = modUser32Focus.NewProc("SetForegroundWindow")
	procGetFgWindowFocus    = modUser32Focus.NewProc("GetForegroundWindow")
	procAttachThreadInput   = modUser32Focus.NewProc("AttachThreadInput")
	procBringWinToTop       = modUser32Focus.NewProc("BringWindowToTop")
	modKernel32Focus        = syscall.NewLazyDLL("kernel32.dll")
	procCreateSnapshotFocus = modKernel32Focus.NewProc("CreateToolhelp32Snapshot")
	procProc32FirstFocus    = modKernel32Focus.NewProc("Process32FirstW")
	procProc32NextFocus     = modKernel32Focus.NewProc("Process32NextW")
	procCloseHandleFocus    = modKernel32Focus.NewProc("CloseHandle")
	procGetCurrThreadID     = modKernel32Focus.NewProc("GetCurrentThreadId")
)

const (
	th32csSnapProcess = 0x00000002
	swRestore         = 9
	swShowFocus       = 5
)

type focusRect struct {
	Left, Top, Right, Bottom int32
}

type focusProcEntry32 struct {
	Size              uint32
	CntUsage          uint32
	ProcessID         uint32
	DefaultHeapID     uintptr
	ModuleID          uint32
	CntThreads        uint32
	ParentProcessID   uint32
	PriClassBase      int32
	Flags             uint32
	ExeFile           [260]uint16
}

func findPIDsByName(exeName string) map[uint32]bool {
	target := strings.ToLower(strings.TrimSpace(exeName))
	if target == "" {
		return nil
	}
	snap, _, _ := procCreateSnapshotFocus.Call(th32csSnapProcess, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return nil
	}
	defer procCloseHandleFocus.Call(snap)

	pids := make(map[uint32]bool)
	var pe focusProcEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	r, _, _ := procProc32FirstFocus.Call(snap, uintptr(unsafe.Pointer(&pe)))
	for r != 0 {
		name := strings.ToLower(filepath.Base(syscall.UTF16ToString(pe.ExeFile[:])))
		if name == target {
			pids[pe.ProcessID] = true
		}
		pe.Size = uint32(unsafe.Sizeof(pe))
		r, _, _ = procProc32NextFocus.Call(snap, uintptr(unsafe.Pointer(&pe)))
	}
	return pids
}

// FocusProcessWindow brings an already-running game's main window to the foreground.
// Returns true if a matching process window was found and restored/focused.
func FocusProcessWindow(exeName string) bool {
	pids := findPIDsByName(exeName)
	if len(pids) == 0 {
		return false
	}
	var found uintptr
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var wpid uint32
		_, _, _ = procGetWinThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
		if !pids[wpid] {
			return 1
		}
		var clsBuf [64]uint16
		n, _, _ := procGetClassNameFocus.Call(hwnd, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
		if n > 0 && syscall.UTF16ToString(clsBuf[:n]) == "#32770" {
			return 1
		}
		vis, _, _ := procIsWinVisibleFocus.Call(hwnd)
		if vis == 0 {
			return 1
		}
		var rc focusRect
		_, _, _ = procGetWinRectFocus.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		if (rc.Right-rc.Left) < 200 || (rc.Bottom-rc.Top) < 150 {
			return 1
		}
		found = hwnd
		return 0
	})
	_, _, _ = procEnumWindowsFocus.Call(cb, 0)
	if found == 0 {
		return false
	}
	if iconic, _, _ := procIsIconicFocus.Call(found); iconic != 0 {
		_, _, _ = procShowWindowFocus.Call(found, swRestore)
	} else {
		_, _, _ = procShowWindowFocus.Call(found, swShowFocus)
	}
	fg, _, _ := procGetFgWindowFocus.Call()
	curTID, _, _ := procGetCurrThreadID.Call()
	var fgTID uintptr
	if fg != 0 {
		fgTID, _, _ = procGetWinThreadPID.Call(fg, 0)
	}
	if fgTID != 0 && fgTID != curTID {
		_, _, _ = procAttachThreadInput.Call(curTID, fgTID, 1)
		defer procAttachThreadInput.Call(curTID, fgTID, 0)
	}
	_, _, _ = procBringWinToTop.Call(found)
	_, _, _ = procSetFgWindowFocus.Call(found)
	return true
}
