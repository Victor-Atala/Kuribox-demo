//go:build windows

package win32

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
	procSetFocusMenu     = user32.NewProc("SetFocus")
	procLoadCursorW      = user32.NewProc("LoadCursorW")
	procLoadImageW       = user32.NewProc("LoadImageW")
	procDrawIconEx       = user32.NewProc("DrawIconEx")
	procTerminateProcess = kernel32.NewProc("TerminateProcess")
	procCreatePen        = gdi32.NewProc("CreatePen")
	procRoundRect        = gdi32.NewProc("RoundRect")
)

// GameOverlayOptions configures Kuribox's corner FPS HUD plus its Back+Start / F1 in-game menu overlay.
type GameOverlayOptions struct {
	ProcName    string
	GameDir     string
	InitialText string
	ReadFPS     func(start time.Time) string
	LauncherExe string
	HubExe      string
}

type xinputGamepad struct {
	Buttons      uint16
	LeftTrigger  byte
	RightTrigger byte
	ThumbLX      int16
	ThumbLY      int16
	ThumbRX      int16
	ThumbRY      int16
}

type xinputState struct {
	PacketNumber uint32
	Gamepad      xinputGamepad
}

const (
	xbtnDPadUp    uint16 = 0x0001
	xbtnDPadDown  uint16 = 0x0002
	xbtnDPadLeft  uint16 = 0x0004
	xbtnDPadRight uint16 = 0x0008
	xbtnStart     uint16 = 0x0010
	xbtnBack      uint16 = 0x0020
	xbtnA         uint16 = 0x1000
	xbtnB         uint16 = 0x2000

	menuW      = 520
	menuH      = 448
	menuRowCnt = 6
)

type gpuProfileJSON struct {
	Mode             string `json:"mode"`
	Profile          string `json:"profile"`
	MaxFPS           int    `json:"max_fps"`
	Backend          string `json:"backend"`
	GPUSignature     string `json:"gpu_signature,omitempty"`
	GPUName          string `json:"gpu_name,omitempty"`
	DedicatedVRAMMiB uint64 `json:"dedicated_vram_mib,omitempty"`
	RAMMiB           uint64 `json:"ram_mib,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

var (
	gfxChoices = []string{"auto", "lite", "balanced", "ultra"}
	fpsChoices = []int{0, 30, 60, 120}
)

func loadXInputGetState() *syscall.LazyProc {
	for _, dllName := range []string{"xinput1_4.dll", "xinput1_3.dll", "xinput9_1_0.dll"} {
		dll := syscall.NewLazyDLL(dllName)
		if dll.Load() == nil {
			p := dll.NewProc("XInputGetState")
			if p.Find() == nil {
				return p
			}
		}
	}
	return nil
}

func pollCombinedXInput(proc *syscall.LazyProc) (buttons uint16, lx, ly int16) {
	if proc == nil {
		return 0, 0, 0
	}
	var st xinputState
	for idx := uintptr(0); idx < 4; idx++ {
		st = xinputState{}
		ret, _, _ := proc.Call(idx, uintptr(unsafe.Pointer(&st)))
		if ret == 0 {
			buttons |= st.Gamepad.Buttons
			if absI16(st.Gamepad.ThumbLX) > absI16(lx) {
				lx = st.Gamepad.ThumbLX
			}
			if absI16(st.Gamepad.ThumbLY) > absI16(ly) {
				ly = st.Gamepad.ThumbLY
			}
		}
	}
	return buttons, lx, ly
}

func absI16(v int16) int {
	if v < 0 {
		return -int(v)
	}
	return int(v)
}

func terminateProcessByName(exeName string) {
	pids := findPIDsByName(exeName)
	for pid := range pids {
		hProc, _, _ := procOpenProcess.Call(0x0001, 0, uintptr(pid)) // PROCESS_TERMINATE
		if hProc != 0 {
			_, _, _ = procTerminateProcess.Call(hProc, 0)
			_, _, _ = procCloseHandle.Call(hProc)
		}
	}
}

func gfxChoiceLabel(v string) string {
	switch v {
	case "lite":
		return "Lite (720p fluida)"
	case "balanced":
		return "Balanceado (720p media)"
	case "ultra":
		return "Ultra (1440p alta)"
	default:
		return "Automático (GPU)"
	}
}

func fpsChoiceLabel(v int) string {
	switch v {
	case 30:
		return "30 FPS"
	case 60:
		return "60 FPS"
	case 120:
		return "120 FPS"
	default:
		return "Automático"
	}
}

func indexOfStr(list []string, v string) int {
	for i, item := range list {
		if strings.EqualFold(item, v) {
			return i
		}
	}
	return 0
}

func indexOfInt(list []int, v int) int {
	for i, item := range list {
		if item == v {
			return i
		}
	}
	return 0
}

func readGPUProfile(gameDir string) gpuProfileJSON {
	doc := gpuProfileJSON{Mode: "auto", Profile: "lite", Backend: "d3d12"}
	if raw, err := os.ReadFile(filepath.Join(gameDir, "logs", "gpu_profile.json")); err == nil {
		_ = json.Unmarshal(raw, &doc)
	}
	if !strings.EqualFold(doc.Mode, "manual") {
		doc.Mode = "auto"
	} else {
		doc.Mode = "manual"
	}
	switch strings.ToLower(strings.TrimSpace(doc.Profile)) {
	case "lite", "balanced", "ultra":
		doc.Profile = strings.ToLower(strings.TrimSpace(doc.Profile))
	default:
		doc.Profile = "lite"
	}
	switch doc.MaxFPS {
	case 30, 60, 120:
	default:
		doc.MaxFPS = 0
	}
	return doc
}

func saveGPUProfile(gameDir string, gfxSelection string, maxFPS int) error {
	logsDir := filepath.Join(gameDir, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return err
	}
	doc := readGPUProfile(gameDir)
	if gfxSelection == "auto" {
		doc.Mode = "auto"
	} else {
		doc.Mode = "manual"
		doc.Profile = gfxSelection
	}
	switch maxFPS {
	case 30, 60, 120:
		doc.MaxFPS = maxFPS
	default:
		doc.MaxFPS = 0
	}
	doc.UpdatedAt = time.Now().Format(time.RFC3339)
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(logsDir, "gpu_profile.json"), append(encoded, '\n'), 0o644)
}

func menuRowRect(idx int) winRect {
	switch idx {
	case 0:
		return winRect{Left: 24, Top: 96, Right: menuW - 24, Bottom: 146}
	case 1:
		return winRect{Left: 24, Top: 156, Right: menuW - 24, Bottom: 206}
	case 2:
		return winRect{Left: 24, Top: 222, Right: menuW - 24, Bottom: 264}
	case 3:
		return winRect{Left: 24, Top: 274, Right: menuW - 24, Bottom: 312}
	case 4:
		return winRect{Left: 24, Top: 322, Right: menuW - 24, Bottom: 360}
	default:
		return winRect{Left: 24, Top: 370, Right: menuW - 24, Bottom: 408}
	}
}

type kuriboxMenuState struct {
	mu              sync.RWMutex
	opts            GameOverlayOptions
	fpsText         string
	open            bool
	selected        int
	gfxIdx          int
	fpsIdx          int
	savedGfxIdx     int
	savedFpsIdx     int
	gpuName         string
	hwndMenu        uintptr
	targetLower     string
	restartingUntil time.Time
	statusLine      string

	// GDI handles
	bgBrush      uintptr
	rowBrush     uintptr
	selBrush     uintptr
	applyBrush   uintptr
	quitBrush    uintptr
	brdBrush     uintptr
	brdSelBrush  uintptr
	topBarBrush  uintptr
	penBorder    uintptr
	penRow       uintptr
	penSel       uintptr
	penApply     uintptr
	penQuit      uintptr
	fontTitle    uintptr
	fontSub      uintptr
	fontRow      uintptr
	fontVal      uintptr
	fontHint     uintptr
	hIcon        uintptr

	onAction func(action string)
}

var activeKuriboxMenu *kuriboxMenuState

func (m *kuriboxMenuState) loadFromDisk() {
	doc := readGPUProfile(m.opts.GameDir)
	gfxKey := "auto"
	if doc.Mode == "manual" {
		gfxKey = doc.Profile
	}
	gi := indexOfStr(gfxChoices, gfxKey)
	fi := indexOfInt(fpsChoices, doc.MaxFPS)
	m.mu.Lock()
	m.gfxIdx = gi
	m.savedGfxIdx = gi
	m.fpsIdx = fi
	m.savedFpsIdx = fi
	m.gpuName = doc.GPUName
	m.statusLine = ""
	m.mu.Unlock()
}

func (m *kuriboxMenuState) isDirtyLocked() bool {
	return m.gfxIdx != m.savedGfxIdx || m.fpsIdx != m.savedFpsIdx
}

func (m *kuriboxMenuState) shiftValue(row, delta int) {
	m.mu.Lock()
	if row == 0 {
		m.gfxIdx = (m.gfxIdx + delta + len(gfxChoices)) % len(gfxChoices)
	} else if row == 1 {
		m.fpsIdx = (m.fpsIdx + delta + len(fpsChoices)) % len(fpsChoices)
	}
	m.statusLine = ""
	m.mu.Unlock()
	if m.hwndMenu != 0 {
		_, _, _ = procInvalidateRect.Call(m.hwndMenu, 0, 0)
	}
}

func (m *kuriboxMenuState) moveSel(delta int) {
	m.mu.Lock()
	m.selected = (m.selected + delta + menuRowCnt) % menuRowCnt
	m.mu.Unlock()
	if m.hwndMenu != 0 {
		_, _, _ = procInvalidateRect.Call(m.hwndMenu, 0, 0)
	}
}

func (m *kuriboxMenuState) triggerSelected() {
	m.mu.RLock()
	sel := m.selected
	m.mu.RUnlock()
	switch sel {
	case 0:
		m.shiftValue(0, 1)
	case 1:
		m.shiftValue(1, 1)
	case 2:
		if m.onAction != nil {
			m.onAction("apply")
		}
	case 3:
		if m.onAction != nil {
			m.onAction("friends")
		}
	case 4:
		if m.onAction != nil {
			m.onAction("resume")
		}
	case 5:
		if m.onAction != nil {
			m.onAction("quit")
		}
	}
}

func drawRoundBox(hdc uintptr, rc winRect, brush, pen uintptr, radius uintptr) {
	oldB, _, _ := procSelectObject.Call(hdc, brush)
	oldP, _, _ := procSelectObject.Call(hdc, pen)
	_, _, _ = procRoundRect.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right), uintptr(rc.Bottom), radius, radius)
	_, _, _ = procSelectObject.Call(hdc, oldB)
	_, _, _ = procSelectObject.Call(hdc, oldP)
}

func drawTextRect(hdc uintptr, text string, rc winRect, colorRef uintptr, font uintptr, flags uintptr) {
	oldF, _, _ := procSelectObject.Call(hdc, font)
	_, _, _ = procSetTextColor.Call(hdc, colorRef)
	u16, _ := syscall.UTF16FromString(text)
	if len(u16) > 1 {
		_, _, _ = procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&rc)), flags)
	}
	_, _, _ = procSelectObject.Call(hdc, oldF)
}

func kuriboxMenuWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	const (
		wmDestroy     = 0x0002
		wmPaint       = 0x000F
		wmEraseBkgnd  = 0x0014
		wmKeyDown     = 0x0100
		wmMouseMove   = 0x0200
		wmLButtonDown = 0x0201
		vkReturn      = 0x0D
		vkEscape      = 0x1B
		vkSpace       = 0x20
		vkLeft        = 0x25
		vkUp          = 0x26
		vkRight       = 0x27
		vkDown        = 0x28
		vkF1          = 0x70
	)
	m := activeKuriboxMenu
	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmKeyDown:
		if m != nil {
			switch wParam {
			case vkUp:
				m.moveSel(-1)
			case vkDown:
				m.moveSel(1)
			case vkLeft:
				m.shiftValue(m.selected, -1)
			case vkRight:
				m.shiftValue(m.selected, 1)
			case vkReturn, vkSpace:
				m.triggerSelected()
			case vkEscape, vkF1:
				if m.onAction != nil {
					m.onAction("resume")
				}
			}
		}
		return 0
	case wmMouseMove:
		if m != nil {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			for i := 0; i < menuRowCnt; i++ {
				rc := menuRowRect(i)
				if x >= rc.Left && x <= rc.Right && y >= rc.Top && y <= rc.Bottom {
					m.mu.Lock()
					changed := m.selected != i
					m.selected = i
					m.mu.Unlock()
					if changed {
						_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
					}
					break
				}
			}
		}
		return 0
	case wmLButtonDown:
		if m != nil {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			for i := 0; i < menuRowCnt; i++ {
				rc := menuRowRect(i)
				if x >= rc.Left && x <= rc.Right && y >= rc.Top && y <= rc.Bottom {
					m.mu.Lock()
					m.selected = i
					m.mu.Unlock()
					if i == 0 || i == 1 {
						// Click left half of value pill decrements; right half increments.
						mid := rc.Left + (rc.Right-rc.Left)*2/3
						if x < mid {
							m.shiftValue(i, -1)
						} else {
							m.shiftValue(i, 1)
						}
					} else {
						m.triggerSelected()
					}
					break
				}
			}
		}
		return 0
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 && m != nil {
			_, _, _ = procSetBkMode.Call(hdc, 1) // TRANSPARENT
			full := winRect{Left: 0, Top: 0, Right: menuW, Bottom: menuH}
			_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&full)), m.bgBrush)
			_, _, _ = procFrameRect.Call(hdc, uintptr(unsafe.Pointer(&full)), m.brdBrush)
			topBar := winRect{Left: 1, Top: 1, Right: menuW - 1, Bottom: 5}
			_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&topBar)), m.topBarBrush)

			if m.hIcon != 0 {
				_, _, _ = procDrawIconEx.Call(hdc, 24, 22, m.hIcon, 46, 46, 0, 0, 3) // DI_NORMAL
			}

			m.mu.RLock()
			sel := m.selected
			gfxTxt := gfxChoiceLabel(gfxChoices[m.gfxIdx])
			fpsTxt := fpsChoiceLabel(fpsChoices[m.fpsIdx])
			fpsBadge := m.fpsText
			dirty := m.isDirtyLocked()
			status := m.statusLine
			gpuName := m.gpuName
			m.mu.RUnlock()

			// Sober Xbox palette (COLORREF = 0x00BBGGRR)
			const (
				colText      = 0x00DBEED6 // #D6EEDB
				colMuted     = 0x0082AA8E // #8EAA82
				colLime      = 0x0047C995 // #95C947
				colAmber     = 0x003A94C8 // #C8943A
				colDangerTxt = 0x00A9B3E8 // muted warm off-white
			)

			drawTextRect(hdc, "KURIBOX", winRect{Left: 82, Top: 22, Right: 360, Bottom: 50}, colLime, m.fontTitle, 0x20)
			sub := "GEARS OF WAR 3 • MENÚ DEL JUEGO"
			if gpuName != "" {
				sub = "GEARS OF WAR 3 • " + gpuName
			}
			drawTextRect(hdc, sub, winRect{Left: 82, Top: 49, Right: 390, Bottom: 68}, colMuted, m.fontSub, 0x20|0x8000)
			drawTextRect(hdc, fpsBadge, winRect{Left: menuW - 118, Top: 26, Right: menuW - 24, Bottom: 52}, colText, m.fontVal, 0x22)
			if dirty {
				drawTextRect(hdc, "Cambios pendientes", winRect{Left: menuW - 165, Top: 50, Right: menuW - 24, Bottom: 68}, colAmber, m.fontSub, 0x22)
			}

			div := winRect{Left: 24, Top: 80, Right: menuW - 24, Bottom: 81}
			_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&div)), m.brdBrush)

			drawSelectorRow := func(idx int, label, val string) {
				rc := menuRowRect(idx)
				brush, pen := m.rowBrush, m.penRow
				if sel == idx {
					brush, pen = m.selBrush, m.penSel
				}
				drawRoundBox(hdc, rc, brush, pen, 8)
				drawTextRect(hdc, label, winRect{Left: rc.Left + 16, Top: rc.Top, Right: rc.Left + 225, Bottom: rc.Bottom}, colText, m.fontRow, 0x24)
				valColor := uintptr(colLime)
				if sel != idx {
					valColor = colText
				}
				drawTextRect(hdc, "◀  "+val+"  ▶", winRect{Left: rc.Left + 220, Top: rc.Top, Right: rc.Right - 14, Bottom: rc.Bottom}, valColor, m.fontVal, 0x26)
			}
			drawSelectorRow(0, "Calidad gráfica", gfxTxt)
			drawSelectorRow(1, "Límite de FPS", fpsTxt)

			drawButtonRow := func(idx int, label string, primary, danger bool) {
				rc := menuRowRect(idx)
				brush, pen := m.rowBrush, m.penRow
				txtCol := uintptr(colText)
				if primary && dirty {
					brush, pen = m.applyBrush, m.penSel
				} else if danger {
					brush, pen = m.quitBrush, m.penQuit
					txtCol = colDangerTxt
				}
				if sel == idx {
					if !danger && !(primary && dirty) {
						brush = m.selBrush
					}
					pen = m.penSel
				}
				drawRoundBox(hdc, rc, brush, pen, 8)
				drawTextRect(hdc, label, rc, txtCol, m.fontRow, 0x25)
			}
			applyLabel := "Aplicar y reiniciar juego"
			if !dirty {
				applyLabel = "Aplicar y reiniciar (sin cambios)"
			}
			drawButtonRow(2, applyLabel, true, false)
			drawButtonRow(3, "Abrir Amigos / Kuribox", false, false)
			drawButtonRow(4, "Reanudar partida", false, false)
			drawButtonRow(5, "Salir del juego", false, true)

			footer := "D-pad / ↑↓ Mover  •  ←→ Cambiar  •  A / Enter Elegir  •  B / Esc / F1 Cerrar"
			if status != "" {
				footer = status
			}
			drawTextRect(hdc, footer, winRect{Left: 20, Top: menuH - 30, Right: menuW - 20, Bottom: menuH - 8}, colMuted, m.fontHint, 0x25)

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

// RunGameOverlayHUD runs both the corner FPS badge and Kuribox's own Back+Start / F1 in-game menu overlay.
func RunGameOverlayHUD(opts GameOverlayOptions) error {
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
		swShow           = 5
		swShowNoActivate = 4
		hwndTopmost      = ^uintptr(0)
		swpNoActivate    = 0x0010
		swpNoSize        = 0x0001
		wmTimer          = 0x0113
		vkF1             = 0x70
		idcArrow         = 32512
		imageIcon        = 1
		psSolid          = 0
	)

	fpsSt := &fpsOverlayState{text: opts.InitialText}
	fpsSt.bgBrush, _, _ = procCreateSolidBrush.Call(0x000D1A0F)
	fpsSt.brdBrush, _, _ = procCreateSolidBrush.Call(0x003AAF72)
	faceMono, _ := syscall.UTF16PtrFromString("Consolas")
	fpsSt.font, _, _ = procCreateFontW.Call(uintptr(^uint32(15)+1), 0, 0, 0, 700, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(faceMono)))
	activeOverlay = fpsSt

	m := &kuriboxMenuState{
		opts:        opts,
		fpsText:     opts.InitialText,
		selected:    0,
		targetLower: strings.ToLower(strings.TrimSpace(filepath.Base(opts.ProcName))),
	}
	m.bgBrush, _, _ = procCreateSolidBrush.Call(0x00071108)
	m.rowBrush, _, _ = procCreateSolidBrush.Call(0x000D1D0F)
	m.selBrush, _, _ = procCreateSolidBrush.Call(0x00153018)
	m.applyBrush, _, _ = procCreateSolidBrush.Call(0x00257B47)
	m.quitBrush, _, _ = procCreateSolidBrush.Call(0x0013141A)
	m.brdBrush, _, _ = procCreateSolidBrush.Call(0x00234E2B)
	m.brdSelBrush, _, _ = procCreateSolidBrush.Call(0x0042CB8F)
	m.topBarBrush, _, _ = procCreateSolidBrush.Call(0x0042B574)
	m.penBorder, _, _ = procCreatePen.Call(psSolid, 1, 0x003D9F66)
	m.penRow, _, _ = procCreatePen.Call(psSolid, 1, 0x00234E2B)
	m.penSel, _, _ = procCreatePen.Call(psSolid, 2, 0x0042CB8F)
	m.penApply, _, _ = procCreatePen.Call(psSolid, 1, 0x0068D09E)
	m.penQuit, _, _ = procCreatePen.Call(psSolid, 1, 0x003B458A)

	faceUI, _ := syscall.UTF16PtrFromString("Segoe UI")
	mkFont := func(px int32, weight uintptr, face *uint16) uintptr {
		h, _, _ := procCreateFontW.Call(uintptr(^uint32(-px)+1), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
		return h
	}
	m.fontTitle = mkFont(-22, 800, faceUI)
	m.fontSub = mkFont(-12, 400, faceUI)
	m.fontRow = mkFont(-15, 600, faceUI)
	m.fontVal = mkFont(-14, 700, faceMono)
	m.fontHint = mkFont(-12, 400, faceUI)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	hIcon, _, _ := procLoadImageW.Call(hInst, 1, imageIcon, 46, 46, 0)
	m.hIcon = hIcon
	activeKuriboxMenu = m
	m.loadFromDisk()

	defer func() {
		activeOverlay = nil
		activeKuriboxMenu = nil
		for _, h := range []uintptr{
			fpsSt.bgBrush, fpsSt.brdBrush, fpsSt.font,
			m.bgBrush, m.rowBrush, m.selBrush, m.applyBrush, m.quitBrush,
			m.brdBrush, m.brdSelBrush, m.topBarBrush,
			m.penBorder, m.penRow, m.penSel, m.penApply, m.penQuit,
			m.fontTitle, m.fontSub, m.fontRow, m.fontVal, m.fontHint,
		} {
			if h != 0 {
				_, _, _ = procDeleteObject.Call(h)
			}
		}
		if m.hIcon != 0 {
			_, _, _ = procDestroyIcon.Call(m.hIcon)
		}
	}()

	fpsCls, _ := syscall.UTF16PtrFromString("KuriboxFPSOverlayClass")
	fpsTitle, _ := syscall.UTF16PtrFromString("Kuribox FPS")
	wcFPS := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(fpsOverlayWndProc),
		hInstance:     hInst,
		lpszClassName: fpsCls,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcFPS)))
	hwndFPS, _, _ := procCreateWindowExW.Call(
		uintptr(wsExLayered|wsExTransparent|wsExTopmost|wsExToolWindow|wsExNoActivate),
		uintptr(unsafe.Pointer(fpsCls)), uintptr(unsafe.Pointer(fpsTitle)),
		wsPopup, 16, 16, 96, 28, 0, 0, hInst, 0,
	)
	if hwndFPS == 0 {
		return nil
	}
	_, _, _ = procSetLayeredWindowAttrs.Call(hwndFPS, 0, 222, lwaAlpha)

	arrow, _, _ := procLoadCursorW.Call(0, idcArrow)
	menuCls, _ := syscall.UTF16PtrFromString("KuriboxInGameMenuClass")
	menuTitle, _ := syscall.UTF16PtrFromString("Kuribox")
	wcMenu := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(kuriboxMenuWndProc),
		hInstance:     hInst,
		hCursor:       arrow,
		lpszClassName: menuCls,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wcMenu)))
	hwndMenu, _, _ := procCreateWindowExW.Call(
		uintptr(wsExLayered|wsExTopmost|wsExToolWindow),
		uintptr(unsafe.Pointer(menuCls)), uintptr(unsafe.Pointer(menuTitle)),
		wsPopup, 200, 120, menuW, menuH, 0, 0, hInst, 0,
	)
	if hwndMenu == 0 {
		return nil
	}
	_, _, _ = procSetLayeredWindowAttrs.Call(hwndMenu, 0, 242, lwaAlpha)
	m.hwndMenu = hwndMenu

	centerMenuOverGame := func(gameHwnd uintptr) {
		var r winRect
		if gameHwnd != 0 {
			if ok, _, _ := procGetWindowRect.Call(gameHwnd, uintptr(unsafe.Pointer(&r))); ok != 0 {
				x := r.Left + ((r.Right - r.Left) - menuW) / 2
				y := r.Top + ((r.Bottom - r.Top) - menuH) / 2
				_, _, _ = procSetWindowPos.Call(hwndMenu, hwndTopmost, uintptr(x), uintptr(y), 0, 0, swpNoSize)
			}
		}
	}

	hideMenu := func(refocusGame bool) {
		m.mu.Lock()
		wasOpen := m.open
		m.open = false
		m.mu.Unlock()
		if wasOpen {
			_, _, _ = procShowWindow.Call(hwndMenu, swHide)
			if refocusGame {
				_ = FocusProcessWindow(m.targetLower)
			}
		}
	}

	openMenu := func(gameHwnd uintptr) {
		m.loadFromDisk()
		m.mu.Lock()
		m.open = true
		m.selected = 0
		m.mu.Unlock()
		centerMenuOverGame(gameHwnd)
		_, _, _ = procShowWindow.Call(hwndMenu, swShow)
		_, _, _ = procSetFgWindowFocus.Call(hwndMenu)
		_, _, _ = procSetFocusMenu.Call(hwndMenu)
		_, _, _ = procInvalidateRect.Call(hwndMenu, 0, 0)
	}

	m.onAction = func(action string) {
		switch action {
		case "resume":
			hideMenu(true)
		case "friends":
			hideMenu(false)
			if !FocusProcessWindow("Kuribox.exe") && !FocusProcessWindow("Game Hub.exe") {
				if opts.HubExe != "" {
					_ = LaunchExecutable(opts.HubExe, filepath.Dir(opts.HubExe))
				}
			}
		case "quit":
			hideMenu(false)
			terminateProcessByName(m.targetLower)
			_, _, _ = procPostQuitMessage.Call(0)
		case "apply":
			m.mu.RLock()
			gfxVal := gfxChoices[m.gfxIdx]
			fpsVal := fpsChoices[m.fpsIdx]
			dirty := m.isDirtyLocked()
			m.mu.RUnlock()
			if err := saveGPUProfile(opts.GameDir, gfxVal, fpsVal); err != nil {
				m.mu.Lock()
				m.statusLine = "No se pudo guardar: " + err.Error()
				m.mu.Unlock()
				_, _, _ = procInvalidateRect.Call(hwndMenu, 0, 0)
				return
			}
			if !dirty {
				hideMenu(true)
				return
			}
			m.mu.Lock()
			m.restartingUntil = time.Now().Add(20 * time.Second)
			m.mu.Unlock()
			hideMenu(false)
			go func() {
				terminateProcessByName(m.targetLower)
				for i := 0; i < 20; i++ {
					if !IsProcessRunning(m.targetLower) {
						break
					}
					time.Sleep(150 * time.Millisecond)
				}
				time.Sleep(400 * time.Millisecond)
				if opts.LauncherExe != "" {
					_ = LaunchExecutable(opts.LauncherExe, opts.GameDir)
				}
			}()
		}
	}

	xiGetState := loadXInputGetState()
	const (
		wmHotKey    = 0x0312
		f1HotKeyID  = 1
		modNoRepeat = 0x4000
	)
	hotKeyActive := false
	setHotKey := func(want bool) {
		if want == hotKeyActive {
			return
		}
		if want {
			if ok, _, _ := procRegisterHotKey.Call(hwndFPS, f1HotKeyID, modNoRepeat, vkF1); ok != 0 {
				hotKeyActive = true
			}
		} else {
			_, _, _ = procUnregisterHotKey.Call(hwndFPS, f1HotKeyID)
			hotKeyActive = false
		}
	}
	defer setHotKey(false)
	_, _, _ = procSetTimer.Call(hwndFPS, 1, 70, 0)

	startTime := time.Now()
	lastFPSTick := time.Time{}
	seenProc := false
	fpsVisible := false
	var lastGameHwnd uintptr

	prevCombo := false
	prevPad := uint16(0)
	prevDirY := 0
	prevDirX := 0

	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		if msg.Message == wmHotKey && msg.WParam == f1HotKeyID {
			m.mu.RLock()
			menuOpen := m.open
			m.mu.RUnlock()
			if menuOpen {
				hideMenu(true)
			} else if IsProcessRunning(m.targetLower) {
				openMenu(lastGameHwnd)
			}
		}
		if msg.Message == wmTimer {
			now := time.Now()
			alive := IsProcessRunning(m.targetLower)
			if alive {
				seenProc = true
			} else {
				m.mu.RLock()
				restarting := now.Before(m.restartingUntil)
				m.mu.RUnlock()
				if !restarting && (seenProc || now.Sub(startTime) > 15*time.Second) {
					_, _, _ = procPostQuitMessage.Call(0)
					continue
				}
			}

			fgHwnd, fgExe := foregroundProcessInfo()
			isGameFg := alive && fgExe == m.targetLower
			isMenuFg := fgHwnd == hwndMenu
			setHotKey(isGameFg)
			if isGameFg {
				lastGameHwnd = fgHwnd
				var r winRect
				if ok, _, _ := procGetWindowRect.Call(fgHwnd, uintptr(unsafe.Pointer(&r))); ok != 0 {
					_, _, _ = procSetWindowPos.Call(hwndFPS, hwndTopmost, uintptr(r.Left+14), uintptr(r.Top+14), 0, 0, swpNoSize|swpNoActivate)
				}
				if !fpsVisible {
					_, _, _ = procShowWindow.Call(hwndFPS, swShowNoActivate)
					fpsVisible = true
					_, _, _ = procInvalidateRect.Call(hwndFPS, 0, 0)
				}
			} else if fpsVisible && !isMenuFg {
				_, _, _ = procShowWindow.Call(hwndFPS, swHide)
				fpsVisible = false
			}

			// Poll Xbox controller via XInput.
			btns, lx, ly := pollCombinedXInput(xiGetState)
			combo := (btns&xbtnBack) != 0 && (btns&xbtnStart) != 0
			comboEdge := combo && !prevCombo
			prevCombo = combo

			m.mu.RLock()
			menuOpen := m.open
			m.mu.RUnlock()

			if comboEdge && (isGameFg || isMenuFg) {
				if menuOpen {
					hideMenu(true)
				} else {
					openMenu(lastGameHwnd)
				}
			} else if menuOpen {
				dirY := 0
				if (btns&xbtnDPadUp) != 0 || ly > 16000 {
					dirY = -1
				} else if (btns&xbtnDPadDown) != 0 || ly < -16000 {
					dirY = 1
				}
				dirX := 0
				if (btns&xbtnDPadLeft) != 0 || lx < -16000 {
					dirX = -1
				} else if (btns&xbtnDPadRight) != 0 || lx > 16000 {
					dirX = 1
				}
				if dirY != 0 && dirY != prevDirY {
					m.moveSel(dirY)
				}
				if dirX != 0 && dirX != prevDirX {
					m.mu.RLock()
					sel := m.selected
					m.mu.RUnlock()
					m.shiftValue(sel, dirX)
				}
				prevDirY = dirY
				prevDirX = dirX

				if (btns&xbtnA) != 0 && (prevPad&xbtnA) == 0 {
					m.triggerSelected()
				}
				if (btns&xbtnB) != 0 && (prevPad&xbtnB) == 0 {
					hideMenu(true)
				}
			} else {
				prevDirY = 0
				prevDirX = 0
			}
			prevPad = btns

			if now.Sub(lastFPSTick) >= 350*time.Millisecond {
				lastFPSTick = now
				nextTxt := opts.ReadFPS(startTime)
				fpsSt.mu.Lock()
				changed := nextTxt != fpsSt.text
				fpsSt.text = nextTxt
				fpsSt.mu.Unlock()
				m.mu.Lock()
				m.fpsText = nextTxt
				m.mu.Unlock()
				if changed {
					if fpsVisible {
						_, _, _ = procInvalidateRect.Call(hwndFPS, 0, 0)
					}
					if menuOpen {
						_, _, _ = procInvalidateRect.Call(hwndMenu, 0, 0)
					}
				}
			}
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	return nil
}
