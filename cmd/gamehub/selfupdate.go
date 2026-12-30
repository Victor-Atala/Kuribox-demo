package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"quickinstaller/internal/patch"
)

const gameHubID = "gamehub"

// targetExeNamesForMode returns preferred executable filenames inside a Game Hub update ZIP.
func targetExeNamesForMode(mode, currentExeBase string) []string {
	primary := "Game Hub.exe"
	if normalizedAppMode(mode) == "admin" {
		primary = "Game Hub Admin.exe"
	}
	names := []string{primary}
	base := strings.TrimSpace(filepath.Base(currentExeBase))
	if base != "" && base != "." && strings.EqualFold(filepath.Ext(base), ".exe") && !strings.EqualFold(base, primary) {
		names = append(names, base)
	}
	return names
}

func validateSafeZipEntry(rawName string) (string, bool) {
	norm := strings.ReplaceAll(rawName, "\\", "/")
	if norm == "" || strings.HasPrefix(norm, "/") || strings.Contains(norm, ":") {
		return "", false
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", false
		}
	}
	return strings.TrimPrefix(path.Clean(norm), "./"), true
}

func checkHubPatchMeta(f *zip.File) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, 1<<20))
	if err != nil {
		return err
	}
	var meta patch.PatchMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return fmt.Errorf("patch_meta.json inválido en el paquete de Game Hub: %w", err)
	}
	if meta.GameID != "" && !strings.EqualFold(meta.GameID, gameHubID) {
		return fmt.Errorf("el paquete pertenece a %q y no a Game Hub", meta.GameID)
	}
	return nil
}

// extractUpdatedExeFromZip extracts the mode-appropriate Windows PE executable from zipPath to outExePath.
func extractUpdatedExeFromZip(zipPath, outExePath, mode, currentExeBase string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("no se pudo abrir el paquete de actualización: %w", err)
	}
	defer zr.Close()

	var candidates []*zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		norm, ok := validateSafeZipEntry(f.Name)
		if !ok {
			return fmt.Errorf("ruta insegura dentro del .zip: %s", f.Name)
		}
		if strings.EqualFold(path.Base(norm), "patch_meta.json") {
			if err := checkHubPatchMeta(f); err != nil {
				return err
			}
			continue
		}
		candidates = append(candidates, f)
	}

	targets := targetExeNamesForMode(mode, currentExeBase)
	var chosen *zip.File
	chosenDepth := 1 << 30
	for _, target := range targets {
		for _, f := range candidates {
			norm, _ := validateSafeZipEntry(f.Name)
			if strings.EqualFold(path.Base(norm), target) {
				depth := strings.Count(norm, "/")
				if chosen == nil || depth < chosenDepth {
					chosen = f
					chosenDepth = depth
				}
			}
		}
		if chosen != nil {
			break
		}
	}
	if chosen == nil {
		return fmt.Errorf("el paquete no incluye %s", targets[0])
	}

	rc, err := chosen.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	if err := os.MkdirAll(filepath.Dir(outExePath), 0o755); err != nil {
		return err
	}
	partPath := outExePath + ".part"
	out, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}

	written, copyErr := io.Copy(out, rc)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(partPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(partPath)
		return closeErr
	}
	if written < 64 {
		_ = os.Remove(partPath)
		return errors.New("el ejecutable descargado está incompleto")
	}

	var hdr [2]byte
	fh, err := os.Open(partPath)
	if err != nil {
		_ = os.Remove(partPath)
		return err
	}
	_, readErr := io.ReadFull(fh, hdr[:])
	_ = fh.Close()
	if readErr != nil || hdr[0] != 'M' || hdr[1] != 'Z' {
		_ = os.Remove(partPath)
		return errors.New("el archivo extraído no es un ejecutable Windows válido")
	}

	if err := os.Rename(partPath, outExePath); err != nil {
		_ = os.Remove(partPath)
		return err
	}
	return os.Chmod(outExePath, 0o755)
}

// replaceExecutableOnDisk atomically swaps currentExePath with newExePath on the same filesystem,
// keeping currentExePath.old as a rollback safeguard until next launch.
func replaceExecutableOnDisk(currentExePath, newExePath string) error {
	if _, err := os.Stat(currentExePath); err != nil {
		return fmt.Errorf("no se encontró el ejecutable actual: %w", err)
	}
	if _, err := os.Stat(newExePath); err != nil {
		return fmt.Errorf("no se encontró el nuevo ejecutable: %w", err)
	}
	backupPath := currentExePath + ".old"
	_ = os.Remove(backupPath)
	if err := os.Rename(currentExePath, backupPath); err != nil {
		return fmt.Errorf("no se pudo respaldar %s: %w", filepath.Base(currentExePath), err)
	}
	if err := os.Rename(newExePath, currentExePath); err != nil {
		_ = os.Rename(backupPath, currentExePath)
		return fmt.Errorf("no se pudo instalar el nuevo ejecutable (revertido): %w", err)
	}
	return nil
}

// buildGameHubReleaseZip packages Game Hub.exe (and Game Hub Admin.exe if present) from exeDir into outZipPath.
func buildGameHubReleaseZip(exeDir, version, notes, outZipPath string) error {
	mainExe := filepath.Join(exeDir, "Game Hub.exe")
	info, err := os.Stat(mainExe)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return errors.New("no se encontró Game Hub.exe junto al administrador; selecciona un .zip manual o coloca ambos .exe en la misma carpeta")
	}

	filesToPack := []string{"Game Hub.exe"}
	adminExe := filepath.Join(exeDir, "Game Hub Admin.exe")
	if aInfo, aErr := os.Stat(adminExe); aErr == nil && !aInfo.IsDir() && aInfo.Size() > 0 {
		filesToPack = append(filesToPack, "Game Hub Admin.exe")
	}

	if err := os.MkdirAll(filepath.Dir(outZipPath), 0o755); err != nil {
		return err
	}
	tmpPath := outZipPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}

	zw := zip.NewWriter(f)
	var totalBytes int64
	packErr := func() error {
		for _, name := range filesToPack {
			srcPath := filepath.Join(exeDir, name)
			st, err := os.Stat(srcPath)
			if err != nil {
				return err
			}
			hdr, err := zip.FileInfoHeader(st)
			if err != nil {
				return err
			}
			hdr.Name = name
			hdr.Method = zip.Deflate
			w, err := zw.CreateHeader(hdr)
			if err != nil {
				return err
			}
			in, err := os.Open(srcPath)
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(w, in)
			_ = in.Close()
			if copyErr != nil {
				return copyErr
			}
			totalBytes += n
		}

		metaRaw, err := json.MarshalIndent(patch.PatchMeta{
			GameID:     gameHubID,
			Version:    strings.TrimSpace(version),
			Notes:      strings.TrimSpace(notes),
			CreatedAt:  time.Now().UTC().Format(time.RFC3339),
			FileCount:  len(filesToPack),
			TotalBytes: totalBytes,
		}, "", "  ")
		if err != nil {
			return err
		}
		mw, err := zw.Create("patch_meta.json")
		if err != nil {
			return err
		}
		if _, err := mw.Write(append(metaRaw, '\n')); err != nil {
			return err
		}
		return nil
	}()
	closeZipErr := zw.Close()
	closeFileErr := f.Close()
	if packErr != nil {
		_ = os.Remove(tmpPath)
		return packErr
	}
	if closeZipErr != nil {
		_ = os.Remove(tmpPath)
		return closeZipErr
	}
	if closeFileErr != nil {
		_ = os.Remove(tmpPath)
		return closeFileErr
	}
	return os.Rename(tmpPath, outZipPath)
}

func cleanupOldExecutable(exePath string) {
	trimmed := strings.TrimSpace(exePath)
	if trimmed == "" {
		return
	}
	_ = os.Remove(trimmed + ".old")
}
