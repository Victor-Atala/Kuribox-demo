package win32

import (
	"strings"
	"syscall"
	"unsafe"
)

var procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")

// PickOpenZip opens a Windows Open File dialog to choose an update .zip patch.
func PickOpenZip(initialDir string) (string, error) {
	return PickOpenFile(initialDir, "Seleccionar parche de actualización (.zip)", []string{"Parche ZIP (*.zip)", "*.zip"})
}

// PickOpenImage opens a Windows Open File dialog to choose an image for PGR2 plates.
func PickOpenImage(initialDir string) (string, error) {
	return PickOpenFile(initialDir, "Seleccionar imagen para la placa", []string{
		"Imágenes (*.png;*.jpg;*.jpeg;*.gif;*.bmp;*.webp)", "*.png;*.jpg;*.jpeg;*.gif;*.bmp;*.webp",
		"Todos los archivos (*.*)", "*.*",
	})
}

// PickOpenFile opens a Windows Open File dialog with custom filter label/pattern pairs.
func PickOpenFile(initialDir, title string, filterPairs []string) (string, error) {
	return withSTAThread(func() (string, error) {
		buf := make([]uint16, 1024)

		var filter []uint16
		for _, s := range filterPairs {
			u, _ := syscall.UTF16FromString(s)
			filter = append(filter, u...)
		}
		filter = append(filter, 0)

		titlePtr, _ := syscall.UTF16PtrFromString(title)
		initPtr, _ := syscall.UTF16PtrFromString(initialDir)

		ofn := openFileNameW{
			lStructSize:     uint32(unsafe.Sizeof(openFileNameW{})),
			hwndOwner:       currentOwnerHWND(),
			lpstrFilter:     &filter[0],
			nFilterIndex:    1,
			lpstrFile:       &buf[0],
			nMaxFile:        uint32(len(buf)),
			lpstrInitialDir: initPtr,
			lpstrTitle:      titlePtr,
			flags:           0x00001000 | 0x00000800 | 0x00000008, // OFN_FILEMUSTEXIST | OFN_PATHMUSTEXIST | OFN_NOCHANGEDIR
		}

		ok, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
		if ok == 0 {
			return "", nil
		}
		return strings.TrimSpace(syscall.UTF16ToString(buf)), nil
	})
}
