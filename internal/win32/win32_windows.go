package win32

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	comdlg32             = syscall.NewLazyDLL("comdlg32.dll")
	shell32              = syscall.NewLazyDLL("shell32.dll")
	ole32                = syscall.NewLazyDLL("ole32.dll")
	user32               = syscall.NewLazyDLL("user32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procGetSaveFileNameW = comdlg32.NewProc("GetSaveFileNameW")
	procSHBrowseForFold  = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromID  = shell32.NewProc("SHGetPathFromIDListW")
	procSHGetFolderPathW = shell32.NewProc("SHGetFolderPathW")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
	procMessageBoxW      = user32.NewProc("MessageBoxW")
	procAllowSetFgWin    = user32.NewProc("AllowSetForegroundWindow")
	procGetLogicalDrives = kernel32.NewProc("GetLogicalDrives")
	procGetDriveTypeW    = kernel32.NewProc("GetDriveTypeW")
)

const createNoWindow = 0x08000000

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        unsafe.Pointer
	dwReserved        uint32
	flagsEx           uint32
}

type browseInfoW struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

// PickSaveZip opens a Windows Save File dialog for exporting a clean game ZIP.
func PickSaveZip(initialDir, defaultName string) (string, error) {
	return withSTAThread(func() (string, error) {
		buf := make([]uint16, 1024)
		defU16, _ := syscall.UTF16FromString(defaultName)
		copy(buf, defU16)

		var filter []uint16
		for _, s := range []string{"Archivo ZIP (*.zip)", "*.zip"} {
			u, _ := syscall.UTF16FromString(s)
			filter = append(filter, u...)
		}
		filter = append(filter, 0)

		title, _ := syscall.UTF16PtrFromString("Guardar paquete ZIP limpio")
		initPtr, _ := syscall.UTF16PtrFromString(initialDir)
		defExt, _ := syscall.UTF16PtrFromString("zip")

		ofn := openFileNameW{
			lStructSize:     uint32(unsafe.Sizeof(openFileNameW{})),
			hwndOwner:       currentOwnerHWND(),
			lpstrFilter:     &filter[0],
			nFilterIndex:    1,
			lpstrFile:       &buf[0],
			nMaxFile:        uint32(len(buf)),
			lpstrInitialDir: initPtr,
			lpstrTitle:      title,
			flags:           0x00000002 | 0x00000800 | 0x00000008, // OFN_OVERWRITEPROMPT | OFN_PATHMUSTEXIST | OFN_NOCHANGEDIR
			lpstrDefExt:     defExt,
		}

		ok, _, _ := procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
		if ok == 0 {
			return "", nil
		}
		return strings.TrimSpace(syscall.UTF16ToString(buf)), nil
	})
}

// PickFolder opens a native folder selection dialog.
func PickFolder(titleText string) (string, error) {
	return withSTAThread(func() (string, error) {
		disp := make([]uint16, 260)
		titlePtr, _ := syscall.UTF16PtrFromString(titleText)
		bi := browseInfoW{
			hwndOwner:      currentOwnerHWND(),
			pszDisplayName: &disp[0],
			lpszTitle:      titlePtr,
			ulFlags:        0x00000001 | 0x00000040, // BIF_RETURNONLYFSDIRS | BIF_NEWDIALOGSTYLE
		}
		pidl, _, _ := procSHBrowseForFold.Call(uintptr(unsafe.Pointer(&bi)))
		if pidl == 0 {
			return "", nil
		}
		defer procCoTaskMemFree.Call(pidl)

		out := make([]uint16, 1024)
		ok, _, _ := procSHGetPathFromID.Call(pidl, uintptr(unsafe.Pointer(&out[0])))
		if ok == 0 {
			return "", nil
		}
		return strings.TrimSpace(syscall.UTF16ToString(out)), nil
	})
}

// OpenAppWindow opens Microsoft Edge in standalone --app mode at default size.
func OpenAppWindow(url string) (*exec.Cmd, error) {
	return OpenAppWindowSized(url, 940, 700)
}

// OpenAppWindowSized opens Microsoft Edge in standalone --app mode with the requested window size.
func OpenAppWindowSized(url string, width, height int) (*exec.Cmd, error) {
	if width <= 0 {
		width = 940
	}
	if height <= 0 {
		height = 700
	}
	edge := findEdge()
	if edge != "" {
		baseCache := os.Getenv("LOCALAPPDATA")
		if baseCache == "" {
			if dir, err := os.UserCacheDir(); err == nil {
				baseCache = dir
			} else {
				baseCache = os.TempDir()
			}
		}
		profileDir := filepath.Join(baseCache, "GameQuickInstaller", "EdgeProfile")
		_ = os.MkdirAll(profileDir, 0o755)

		args := []string{
			"--app=" + url,
			"--user-data-dir=" + profileDir,
			fmt.Sprintf("--window-size=%d,%d", width, height),
			"--start-fullscreen",
			"--new-window",
			"--no-first-run",
			"--no-default-browser-check",
			"--disable-session-crashed-bubble",
			"--disable-features=msEdgeSidebarV2",
		}
		cmd := exec.Command(edge, args...)
		if err := cmd.Start(); err == nil {
			return cmd, nil
		}
	}

	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("no se pudo abrir la ventana gráfica: %w", err)
	}
	return nil, nil
}

// OpenTarget opens a URL or folder in Windows Explorer / default browser.
func OpenTarget(target string) error {
	return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", target).Start()
}

// LaunchExecutable spawns an executable in its own folder cleanly.
func LaunchExecutable(exePath, workDir string) error {
	return LaunchExecutableWithEnv(exePath, workDir, nil)
}

// LaunchExecutableWithEnv spawns an executable with merged environment overrides and extra arguments.
func LaunchExecutableWithEnv(exePath, workDir string, extraEnv map[string]string, args ...string) error {
	_, _, _ = procAllowSetFgWin.Call(^uintptr(0))
	cmd := exec.Command(exePath, args...)
	cmd.Dir = workDir
	if len(extraEnv) > 0 {
		cmd.Env = mergeEnv(os.Environ(), extraEnv)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func mergeEnv(base []string, overrides map[string]string) []string {
	merged := make([]string, 0, len(base)+len(overrides))
	seen := make(map[string]bool, len(overrides))
	upperOverrides := make(map[string]string, len(overrides))
	upperKeys := make(map[string]string, len(overrides))
	for k, v := range overrides {
		up := strings.ToUpper(k)
		upperOverrides[up] = v
		upperKeys[up] = k
	}
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if ok {
			up := strings.ToUpper(k)
			if val, exists := upperOverrides[up]; exists {
				merged = append(merged, k+"="+val)
				seen[up] = true
				continue
			}
		}
		merged = append(merged, entry)
	}
	for up, val := range upperOverrides {
		if !seen[up] {
			merged = append(merged, upperKeys[up]+"="+val)
		}
	}
	return merged
}

// CreateShortcut creates a Windows .lnk shortcut silently without showing a console window.
func CreateShortcut(lnkPath, targetPath, workDir, iconPath string) error {
	if err := os.MkdirAll(filepath.Dir(lnkPath), 0o755); err != nil {
		return err
	}
	psScript := fmt.Sprintf(
		"$sh = New-Object -ComObject WScript.Shell; $s = $sh.CreateShortcut('%s'); $s.TargetPath = '%s'; $s.Arguments = ''; $s.WorkingDirectory = '%s'; $s.IconLocation = '%s,0'; $s.Save()",
		escapePS(lnkPath), escapePS(targetPath), escapePS(workDir), escapePS(iconPath),
	)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", psScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("error creando acceso directo %s: %w (%s)", filepath.Base(lnkPath), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// HasVCRedistX64 verifies whether Visual C++ 2015-2022 Runtime (including atomic wait DLL) is installed.
func HasVCRedistX64() bool {
	for _, dll := range []string{"MSVCP140.dll", "MSVCP140_ATOMIC_WAIT.dll", "VCRUNTIME140_1.dll"} {
		h, err := syscall.LoadLibrary(dll)
		if err != nil {
			return false
		}
		_ = syscall.FreeLibrary(h)
	}
	return true
}

// DesktopAndStartMenuDirs returns the user's Desktop and Programs Start Menu paths.
func DesktopAndStartMenuDirs() (string, string) {
	userProf := os.Getenv("USERPROFILE")
	appData := os.Getenv("APPDATA")
	desktop := filepath.Join(userProf, "Desktop")
	startMenu := filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs")
	return desktop, startMenu
}

// DocumentsDir returns the active Windows Documents directory (respecting OneDrive / folder redirection).
func DocumentsDir() string {
	const csidlPersonal = 0x0005
	buf := make([]uint16, 1024)
	r, _, _ := procSHGetFolderPathW.Call(0, csidlPersonal, 0, 0, uintptr(unsafe.Pointer(&buf[0])))
	if r == 0 {
		if p := strings.TrimSpace(syscall.UTF16ToString(buf)); p != "" {
			return p
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, "Documents")
	}
	return ""
}

// MountedDriveRoots returns local fixed and removable Windows drive roots (e.g. C:\, D:\),
// avoiding network and optical drives that could stall directory discovery.
func MountedDriveRoots() []string {
	mask, _, _ := procGetLogicalDrives.Call()
	const (
		driveRemovable = 2
		driveFixed     = 3
	)
	var roots []string
	for i := 2; i < 26; i++ { // skip A: and B:
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := fmt.Sprintf("%c:\\", 'A'+i)
		ptr, err := syscall.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		dt, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(ptr)))
		if dt == driveFixed || dt == driveRemovable {
			roots = append(roots, root)
		}
	}
	return roots
}

// ShowError displays a native Win32 error box.
func ShowError(title, msg string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(msg)
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10)
}

func escapePS(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func findEdge() string {
	candidates := []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Edge", "Application", "msedge.exe"),
	}
	for _, c := range candidates {
		if c != "" {
			if info, err := os.Stat(c); err == nil && !info.IsDir() {
				return c
			}
		}
	}
	return ""
}
