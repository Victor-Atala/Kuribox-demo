package patch

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"quickinstaller/internal/gamespec"
	"quickinstaller/internal/ops"
)

// FileEntry stores hash metadata for differential comparison without copying saved progress.
type FileEntry struct {
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ModTimeUnix int64  `json:"modTimeUnix"`
}

// Manifest captures a clean snapshot of all game/mod files at a baseline version.
type Manifest struct {
	GameID    string               `json:"gameId"`
	Version   string               `json:"version"`
	CreatedAt string               `json:"createdAt"`
	Files     map[string]FileEntry `json:"files"`
}

// PatchMeta is embedded as patch_meta.json inside generated delta update ZIPs.
type PatchMeta struct {
	GameID       string   `json:"gameId"`
	Version      string   `json:"version"`
	Notes        string   `json:"notes"`
	CreatedAt    string   `json:"createdAt"`
	FileCount    int      `json:"fileCount"`
	TotalBytes   int64    `json:"totalBytes"`
	DeletedFiles []string `json:"deletedFiles,omitempty"`
}

func LoadManifest(path string) (Manifest, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Manifest{}, false, nil
	}
	if err != nil {
		return Manifest{}, false, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, false, err
	}
	if m.Files == nil {
		m.Files = map[string]FileEntry{}
	}
	return m, true, nil
}

func SaveManifest(path string, m Manifest) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// BuildManifest scans clean game files (always excluding saves/logs/caches) and hashes them,
// reusing previous SHA256 hashes when file size and modtime match so baseline checks run fast.
func BuildManifest(baseDir, version string, spec gamespec.Spec, opts gamespec.Options, prev *Manifest, prog *ops.Progress) (Manifest, error) {
	opts.ResetProgress = true
	plan, err := ops.PlanCleanFiles(baseDir, spec, opts)
	if err != nil {
		return Manifest{}, err
	}
	prog.Start("Analizando archivos limpios...", len(plan.Files), plan.TotalBytes)

	manifestRelSlash := strings.ToLower(filepath.ToSlash(spec.ManifestPath()))
	serverCfgRelSlash := strings.ToLower(filepath.ToSlash(spec.ServerConfigPath()))

	out := Manifest{
		GameID:    spec.ID,
		Version:   strings.TrimSpace(version),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Files:     make(map[string]FileEntry, len(plan.Files)),
	}

	for _, item := range plan.Files {
		slash := filepath.ToSlash(item.RelPath)
		low := strings.ToLower(slash)
		// Never track the baseline manifest itself or per-machine server config in diff patches.
		if low == manifestRelSlash || low == serverCfgRelSlash {
			prog.Advance(slash, item.Size, true)
			continue
		}
		info, err := os.Stat(item.FullPath)
		if err != nil {
			prog.Finish("", "", err)
			return Manifest{}, err
		}
		mtime := info.ModTime().Unix()
		var sum string
		if prev != nil {
			if old, ok := prev.Files[slash]; ok && old.Size == info.Size() && old.ModTimeUnix == mtime && old.SHA256 != "" {
				sum = old.SHA256
			}
		}
		if sum == "" {
			sum, err = sha256File(item.FullPath)
			if err != nil {
				prog.Finish("", "", err)
				return Manifest{}, err
			}
		}
		out.Files[slash] = FileEntry{
			Size:        info.Size(),
			SHA256:      sum,
			ModTimeUnix: mtime,
		}
		prog.Advance(slash, info.Size(), true)
	}
	return out, nil
}

// CreateDeltaZip creates a lightweight update ZIP containing only files that were added or changed
// since prev, strictly excluding saved progress, logs, and GPU caches.
func CreateDeltaZip(baseDir, outZipPath string, spec gamespec.Spec, opts gamespec.Options, prev Manifest, version, notes string, prog *ops.Progress) (PatchMeta, Manifest, error) {
	if len(prev.Files) == 0 {
		err := errors.New("no hay punto base guardado todavía; primero pulsa 'Guardar punto base'")
		prog.Finish("", "", err)
		return PatchMeta{}, Manifest{}, err
	}
	curr, err := BuildManifest(baseDir, version, spec, opts, &prev, prog)
	if err != nil {
		return PatchMeta{}, Manifest{}, err
	}

	var changed []string
	var totalBytes int64
	for slash, entry := range curr.Files {
		old, existed := prev.Files[slash]
		if !existed || old.Size != entry.Size || old.SHA256 != entry.SHA256 {
			changed = append(changed, slash)
			totalBytes += entry.Size
		}
	}
	sort.Strings(changed)

	var deleted []string
	for oldSlash := range prev.Files {
		if _, stillThere := curr.Files[oldSlash]; !stillThere {
			if !isProtectedProgressPath(spec, oldSlash) {
				deleted = append(deleted, oldSlash)
			}
		}
	}
	sort.Strings(deleted)

	if len(changed) == 0 && len(deleted) == 0 {
		err := errors.New("no hay cambios respecto al punto base guardado")
		prog.Finish("", "", err)
		return PatchMeta{}, curr, err
	}

	meta := PatchMeta{
		GameID:       spec.ID,
		Version:      strings.TrimSpace(version),
		Notes:        strings.TrimSpace(notes),
		CreatedAt:    time.Now().UTC().Format(time.RFC3339),
		FileCount:    len(changed),
		TotalBytes:   totalBytes,
		DeletedFiles: deleted,
	}

	prog.Start("Empaquetando actualización ligera...", len(changed), totalBytes)
	if err := os.MkdirAll(filepath.Dir(outZipPath), 0o755); err != nil {
		prog.Finish("", "", err)
		return PatchMeta{}, curr, err
	}
	tmpZip := outZipPath + ".tmp"
	_ = os.Remove(tmpZip)
	zf, err := os.Create(tmpZip)
	if err != nil {
		prog.Finish("", "", err)
		return PatchMeta{}, curr, err
	}
	zw := zip.NewWriter(zf)

	// Write patch_meta.json first
	metaBytes, _ := json.MarshalIndent(meta, "", "  ")
	mw, err := zw.Create("patch_meta.json")
	if err != nil {
		_ = zw.Close()
		_ = zf.Close()
		_ = os.Remove(tmpZip)
		prog.Finish("", "", err)
		return PatchMeta{}, curr, err
	}
	if _, err := mw.Write(append(metaBytes, '\n')); err != nil {
		_ = zw.Close()
		_ = zf.Close()
		_ = os.Remove(tmpZip)
		prog.Finish("", "", err)
		return PatchMeta{}, curr, err
	}

	for _, slash := range changed {
		full := filepath.Join(baseDir, filepath.FromSlash(slash))
		info, err := os.Stat(full)
		if err != nil {
			_ = zw.Close()
			_ = zf.Close()
			_ = os.Remove(tmpZip)
			prog.Finish("", "", err)
			return PatchMeta{}, curr, err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			_ = zw.Close()
			_ = zf.Close()
			_ = os.Remove(tmpZip)
			prog.Finish("", "", err)
			return PatchMeta{}, curr, err
		}
		hdr.Name = slash
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			_ = zf.Close()
			_ = os.Remove(tmpZip)
			prog.Finish("", "", err)
			return PatchMeta{}, curr, err
		}
		in, err := os.Open(full)
		if err != nil {
			_ = zw.Close()
			_ = zf.Close()
			_ = os.Remove(tmpZip)
			prog.Finish("", "", err)
			return PatchMeta{}, curr, err
		}
		_, copyErr := io.Copy(w, in)
		_ = in.Close()
		if copyErr != nil {
			_ = zw.Close()
			_ = zf.Close()
			_ = os.Remove(tmpZip)
			prog.Finish("", "", copyErr)
			return PatchMeta{}, curr, copyErr
		}
		prog.Advance(slash, info.Size(), true)
	}

	if err := zw.Close(); err != nil {
		_ = zf.Close()
		_ = os.Remove(tmpZip)
		prog.Finish("", "", err)
		return PatchMeta{}, curr, err
	}
	if err := zf.Close(); err != nil {
		_ = os.Remove(tmpZip)
		prog.Finish("", "", err)
		return PatchMeta{}, curr, err
	}
	if err := os.Rename(tmpZip, outZipPath); err != nil {
		_ = os.Remove(outZipPath)
		if err2 := os.Rename(tmpZip, outZipPath); err2 != nil {
			_ = os.Remove(tmpZip)
			prog.Finish("", "", err2)
			return PatchMeta{}, curr, err2
		}
	}

	msg := fmt.Sprintf("Parche v%s creado (%d archivo(s) modificados).", meta.Version, meta.FileCount)
	prog.Finish(msg, outZipPath, nil)
	return meta, curr, nil
}

func isUnsafeZipPath(relSlash string) bool {
	norm := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(relSlash, `\`, "/"), "./"))
	norm = gamespec.StripZipWrapper(norm)
	if norm == "" || strings.HasPrefix(norm, "/") || strings.Contains(norm, ":") {
		return true
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." || seg == "." {
			return true
		}
	}
	return false
}

func isProtectedProgressPath(spec gamespec.Spec, relSlash string) bool {
	if isUnsafeZipPath(relSlash) {
		return true
	}
	norm := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(relSlash, `\`, "/"), "./"))
	norm = gamespec.StripZipWrapper(norm)
	return spec.ShouldExclude(norm, false, gamespec.Options{ResetProgress: true, IncludeMusic: true})
}

func isUserConfigPath(spec gamespec.Spec, relSlash string) bool {
	norm := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(relSlash, `\`, "/"), "./"))
	norm = gamespec.StripZipWrapper(norm)
	switch spec.ID {
	case "pgr2":
		return norm == "game/pgr2.toml"
	case "hulk":
		return norm == "game/settings.toml"
	case "skylanders":
		return norm == "giantsrecomp.toml"
	default:
		return false
	}
}

// ZipApplyOptions controls safety and progress reporting when applying a base or patch archive.
type ZipApplyOptions struct {
	CreateShortcuts bool
	SkipProtected   bool
	DeferFinish     bool
}

// ApplyBaseZip extracts a full base game ZIP into baseDir, skipping any stray logs, caches,
// or save-data entries bundled inside the archive while repairing local configs/shortcuts.
func ApplyBaseZip(baseDir, zipPath string, spec gamespec.Spec, createShortcuts bool, prog *ops.Progress) (PatchMeta, error) {
	return ApplyZipWithOptions(baseDir, zipPath, spec, ZipApplyOptions{
		CreateShortcuts: createShortcuts,
		SkipProtected:   true,
	}, prog)
}

// ApplyPatchZip extracts an update ZIP into baseDir without touching saves or achievements,
// applies any deletedFiles safely, and repairs local directory configs/shortcuts.
func ApplyPatchZip(baseDir, zipPath string, spec gamespec.Spec, createShortcuts bool, prog *ops.Progress) (PatchMeta, error) {
	return ApplyZipWithOptions(baseDir, zipPath, spec, ZipApplyOptions{
		CreateShortcuts: createShortcuts,
	}, prog)
}

// ApplyZipWithOptions extracts a game archive into baseDir with configurable protection and progress completion.
func ApplyZipWithOptions(baseDir, zipPath string, spec gamespec.Spec, opts ZipApplyOptions, prog *ops.Progress) (PatchMeta, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		prog.Finish("", "", err)
		return PatchMeta{}, err
	}
	defer zr.Close()

	var meta PatchMeta
	var items []*zip.File
	var totalBytes int64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		norm := gamespec.StripZipWrapper(strings.TrimPrefix(strings.ReplaceAll(f.Name, `\`, "/"), "./"))
		if strings.EqualFold(norm, "patch_meta.json") {
			rc, err := f.Open()
			if err == nil {
				_ = json.NewDecoder(rc).Decode(&meta)
				_ = rc.Close()
			}
			continue
		}
		if isUnsafeZipPath(norm) {
			err := fmt.Errorf("ruta inválida o insegura en el archivo ZIP: %s", f.Name)
			prog.Finish("", "", err)
			return PatchMeta{}, err
		}
		if isProtectedProgressPath(spec, norm) {
			if opts.SkipProtected {
				continue
			}
			err := fmt.Errorf("el parche intenta modificar una ruta protegida de progreso/sistema: %s", f.Name)
			prog.Finish("", "", err)
			return PatchMeta{}, err
		}
		items = append(items, f)
		totalBytes += int64(f.UncompressedSize64)
	}

	if meta.GameID != "" && meta.GameID != spec.ID {
		err := fmt.Errorf("este parche es para %q, no para %q", meta.GameID, spec.ID)
		prog.Finish("", "", err)
		return PatchMeta{}, err
	}

	phase := "Aplicando actualización (sin tocar partidas)..."
	if opts.SkipProtected {
		phase = "Instalando juego base (archivos limpios)..."
	}
	prog.Start(phase, len(items), totalBytes)

	// Reuse a single 1 MiB buffer across all entries to minimize GC allocations during large installs.
	copyBuf := make([]byte, 1024*1024)
	for _, f := range items {
		norm := gamespec.StripZipWrapper(strings.TrimPrefix(strings.ReplaceAll(f.Name, `\`, "/"), "./"))
		dst := filepath.Join(baseDir, filepath.FromSlash(norm))
		if isUserConfigPath(spec, norm) {
			if st, statErr := os.Stat(dst); statErr == nil && !st.IsDir() && st.Size() > 0 {
				prog.Advance(norm, int64(f.UncompressedSize64), true)
				continue
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			prog.Finish("", "", err)
			return PatchMeta{}, err
		}
		rc, err := f.Open()
		if err != nil {
			prog.Finish("", "", err)
			return PatchMeta{}, err
		}
		tmp := dst + ".patchtmp"
		out, err := os.Create(tmp)
		if err != nil {
			_ = rc.Close()
			prog.Finish("", "", err)
			return PatchMeta{}, err
		}
		var copyErr error
		var written int64
		for {
			n, rErr := rc.Read(copyBuf)
			if n > 0 {
				nw, wErr := out.Write(copyBuf[:n])
				written += int64(nw)
				if wErr != nil {
					copyErr = wErr
					break
				}
				prog.Advance(norm, int64(nw), false)
			}
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				copyErr = rErr
				break
			}
		}
		closeOut := out.Close()
		_ = rc.Close()
		if copyErr != nil || closeOut != nil {
			_ = os.Remove(tmp)
			if copyErr != nil {
				prog.Finish("", "", copyErr)
				return PatchMeta{}, copyErr
			}
			prog.Finish("", "", closeOut)
			return PatchMeta{}, closeOut
		}
		if err := os.Rename(tmp, dst); err != nil {
			// If destination is the currently running installer EXE itself, Windows prevents overwriting while running; replace via rename-aside.
			backupOld := dst + ".old"
			_ = os.Remove(backupOld)
			_ = os.Rename(dst, backupOld)
			if err2 := os.Rename(tmp, dst); err2 != nil {
				_ = os.Remove(tmp)
				prog.Finish("", "", err2)
				return PatchMeta{}, err2
			}
		}
		// Account for any tiny header/declared size delta without double-counting streamed bytes.
		delta := int64(f.UncompressedSize64) - written
		if delta < 0 {
			delta = 0
		}
		prog.Advance(norm, delta, true)
	}

	if meta.FileCount == 0 {
		meta.FileCount = len(items)
	}

	for _, del := range meta.DeletedFiles {
		if isProtectedProgressPath(spec, del) || isUserConfigPath(spec, del) {
			continue
		}
		_ = os.Remove(filepath.Join(baseDir, filepath.FromSlash(del)))
	}

	if err := ops.ApplyPostInstall(baseDir, spec, gamespec.Options{
		ResetProgress:   false,
		IncludeMusic:    true,
		CreateShortcuts: opts.CreateShortcuts,
	}); err != nil {
		prog.Finish("", "", err)
		return PatchMeta{}, err
	}

	if !opts.DeferFinish {
		msg := fmt.Sprintf("Actualización aplicada (%d archivo(s) actualizados, partidas intactas).", len(items))
		if meta.Version != "" {
			msg = fmt.Sprintf("Actualización v%s aplicada (%d archivo(s), tus partidas siguen intactas).", meta.Version, len(items))
		}
		prog.Finish(msg, baseDir, nil)
	}
	return meta, nil
}
