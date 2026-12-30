package ops

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"quickinstaller/internal/gamespec"
	"quickinstaller/internal/win32"
)

const copyBufSize = 1024 * 1024 // 1 MiB streaming buffer

// FileItem describes a single file included in a clean export or install.
type FileItem struct {
	RelPath  string
	FullPath string
	Size     int64
}

// Plan holds the filtered list of files and total size to transfer cleanly.
type Plan struct {
	Files      []FileItem
	TotalBytes int64
}

// ProgressSnapshot captures live progress for UI polling.
type ProgressSnapshot struct {
	Running     bool   `json:"running"`
	Phase       string `json:"phase"`
	CurrentFile string `json:"currentFile"`
	DoneFiles   int    `json:"doneFiles"`
	TotalFiles  int    `json:"totalFiles"`
	DoneBytes   int64  `json:"doneBytes"`
	TotalBytes  int64  `json:"totalBytes"`
	ResultMsg   string `json:"resultMsg,omitempty"`
	ErrorMsg    string `json:"errorMsg,omitempty"`
	OutputPath  string `json:"outputPath,omitempty"`
}

// Progress tracks ongoing installation or ZIP packaging safely across goroutines.
type Progress struct {
	mu   sync.Mutex
	snap ProgressSnapshot
}

func NewProgress() *Progress {
	return &Progress{}
}

func (p *Progress) Start(phase string, totalFiles int, totalBytes int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.snap = ProgressSnapshot{
		Running:    true,
		Phase:      phase,
		TotalFiles: totalFiles,
		TotalBytes: totalBytes,
	}
	p.mu.Unlock()
}

func (p *Progress) Advance(file string, deltaBytes int64, fileDone bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if file != "" {
		p.snap.CurrentFile = file
	}
	p.snap.DoneBytes += deltaBytes
	if fileDone {
		p.snap.DoneFiles++
	}
	p.mu.Unlock()
}

func (p *Progress) SetPhase(phase string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.snap.Phase = phase
	p.mu.Unlock()
}

func (p *Progress) Finish(msg, outPath string, err error) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.snap.Running = false
	p.snap.OutputPath = outPath
	if err != nil {
		p.snap.ErrorMsg = err.Error()
		p.snap.Phase = "Error"
	} else {
		p.snap.ResultMsg = msg
		p.snap.Phase = "Completado"
		p.snap.DoneFiles = p.snap.TotalFiles
		if p.snap.TotalBytes > 0 {
			p.snap.DoneBytes = p.snap.TotalBytes
		}
	}
	p.mu.Unlock()
}

func (p *Progress) Snapshot() ProgressSnapshot {
	if p == nil {
		return ProgressSnapshot{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snap
}

// PlanCleanFiles walks baseDir once and collects all files that belong in a clean transfer/install.
func PlanCleanFiles(baseDir string, spec gamespec.Spec, opts gamespec.Options) (Plan, error) {
	var plan Plan
	err := filepath.WalkDir(baseDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(baseDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if spec.ShouldExclude(rel, d.IsDir(), opts) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		plan.Files = append(plan.Files, FileItem{
			RelPath:  rel,
			FullPath: path,
			Size:     info.Size(),
		})
		plan.TotalBytes += info.Size()
		return nil
	})
	return plan, err
}

// ExportCleanZip writes a zero-progress portable ZIP containing the clean game and installer.
func ExportCleanZip(baseDir, zipPath string, spec gamespec.Spec, opts gamespec.Options, prog *Progress) error {
	opts.ResetProgress = true // exported shareable ZIP is always clean from 0
	plan, err := PlanCleanFiles(baseDir, spec, opts)
	if err != nil {
		prog.Finish("", "", err)
		return err
	}
	prog.Start("Empaquetando ZIP limpio...", len(plan.Files), plan.TotalBytes)

	if err := os.MkdirAll(filepath.Dir(zipPath), 0o755); err != nil {
		prog.Finish("", "", err)
		return err
	}
	tmpZip := zipPath + ".tmp"
	_ = os.Remove(tmpZip)

	outFile, err := os.Create(tmpZip)
	if err != nil {
		prog.Finish("", "", err)
		return err
	}
	bw := bufio.NewWriterSize(outFile, copyBufSize)
	zw := zip.NewWriter(bw)

	topFolder := spec.TopFolder()

	buf := make([]byte, copyBufSize)
	var writeErr error
	for _, item := range plan.Files {
		zipEntryName := filepath.ToSlash(filepath.Join(topFolder, item.RelPath))
		if err := writeZipEntry(zw, item, zipEntryName, buf, prog); err != nil {
			writeErr = err
			break
		}
	}

	closeZipErr := zw.Close()
	flushErr := bw.Flush()
	closeFileErr := outFile.Close()

	if writeErr != nil {
		_ = os.Remove(tmpZip)
		prog.Finish("", "", writeErr)
		return writeErr
	}
	if closeZipErr != nil || flushErr != nil || closeFileErr != nil {
		_ = os.Remove(tmpZip)
		firstErr := firstNonNil(closeZipErr, flushErr, closeFileErr)
		prog.Finish("", "", firstErr)
		return firstErr
	}

	if err := os.Rename(tmpZip, zipPath); err != nil {
		_ = os.Remove(zipPath)
		if err2 := os.Rename(tmpZip, zipPath); err2 != nil {
			_ = os.Remove(tmpZip)
			prog.Finish("", "", err2)
			return err2
		}
	}
	prog.Finish("Paquete ZIP limpio creado correctamente (progreso desde 0).", zipPath, nil)
	return nil
}

func writeZipEntry(zw *zip.Writer, item FileItem, zipName string, buf []byte, prog *Progress) error {
	info, err := os.Stat(item.FullPath)
	if err != nil {
		return err
	}
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name = zipName
	// Pre-compressed archives (.rcf, .wma, .mp3, .xmv, .cab) gain nothing from deflate; Store runs at disk speed.
	hdr.Method = zip.Store

	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	src, err := os.Open(item.FullPath)
	if err != nil {
		return err
	}
	defer src.Close()

	for {
		n, rErr := src.Read(buf)
		if n > 0 {
			if _, wErr := w.Write(buf[:n]); wErr != nil {
				return wErr
			}
			prog.Advance(item.RelPath, int64(n), false)
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return rErr
		}
	}
	prog.Advance(item.RelPath, 0, true)
	return nil
}

// InstallToDir copies the clean game into dstDir (starting from 0 progress), repairs paths, and creates shortcuts.
func InstallToDir(srcDir, dstDir string, spec gamespec.Spec, opts gamespec.Options, prog *Progress) error {
	srcAbs, err := filepath.Abs(srcDir)
	if err != nil {
		prog.Finish("", "", err)
		return err
	}
	dstAbs, err := filepath.Abs(dstDir)
	if err != nil {
		prog.Finish("", "", err)
		return err
	}
	if strings.EqualFold(filepath.Clean(srcAbs), filepath.Clean(dstAbs)) {
		return CleanInPlace(dstAbs, spec, opts, prog)
	}

	plan, err := PlanCleanFiles(srcAbs, spec, opts)
	if err != nil {
		prog.Finish("", "", err)
		return err
	}
	prog.Start("Copiando archivos del juego...", len(plan.Files), plan.TotalBytes)

	if opts.ResetProgress {
		removeTransientProgress(dstAbs, spec, opts)
	}

	buf := make([]byte, copyBufSize)
	for _, item := range plan.Files {
		target := filepath.Join(dstAbs, item.RelPath)
		if err := copyFileStream(item, target, buf, prog); err != nil {
			prog.Finish("", "", err)
			return err
		}
	}

	prog.SetPhase("Configurando rutas y accesos directos...")
	if err := ApplyPostInstall(dstAbs, spec, opts); err != nil {
		prog.Finish("", "", err)
		return err
	}
	prog.Finish("Instalación limpia completada (progreso desde 0).", dstAbs, nil)
	return nil
}

// CleanInPlace wipes saves, logs, and GPU shader caches in baseDir and re-applies clean configs & shortcuts.
func CleanInPlace(baseDir string, spec gamespec.Spec, opts gamespec.Options, prog *Progress) error {
	prog.Start("Limpiando partidas guardadas y configurando...", 1, 0)
	removeTransientProgress(baseDir, spec, opts)
	if err := ApplyPostInstall(baseDir, spec, opts); err != nil {
		prog.Finish("", "", err)
		return err
	}
	prog.Finish("Carpeta limpiada e instalada con progreso desde 0.", baseDir, nil)
	return nil
}

func copyFileStream(item FileItem, dst string, buf []byte, prog *Progress) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(item.FullPath)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}

	var copyErr error
	for {
		n, rErr := in.Read(buf)
		if n > 0 {
			if _, wErr := out.Write(buf[:n]); wErr != nil {
				copyErr = wErr
				break
			}
			prog.Advance(item.RelPath, int64(n), false)
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			copyErr = rErr
			break
		}
	}
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		return firstNonNil(copyErr, closeErr)
	}

	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(dst)
		if err2 := os.Rename(tmp, dst); err2 != nil {
			_ = os.Remove(tmp)
			return err2
		}
	}
	prog.Advance(item.RelPath, 0, true)
	return nil
}

func removeTransientProgress(baseDir string, spec gamespec.Spec, opts gamespec.Options) {
	paths := []string{
		filepath.Join(baseDir, "game", "logs"),
		filepath.Join(baseDir, "logs"),
		filepath.Join(baseDir, "CrashDumps"),
	}
	if opts.ResetProgress {
		switch spec.ID {
		case "pgr2":
			paths = append(paths,
				filepath.Join(baseDir, "game", "hdd", "E", "UDATA"),
				filepath.Join(baseDir, "game", "achievements.toml"),
				filepath.Join(baseDir, "game", "pipelinecache.bin"),
				filepath.Join(baseDir, "game", "shadercache.bin"),
				filepath.Join(baseDir, "PCApp", "pgr2launcher.log"),
			)
			// Keep DLC packages in TDATA\4d53004b\$C; remove only non-$C entries inside 4d53004b.
			tdataTitleDir := filepath.Join(baseDir, "game", "hdd", "E", "TDATA", "4d53004b")
			if entries, err := os.ReadDir(tdataTitleDir); err == nil {
				for _, e := range entries {
					if !strings.EqualFold(e.Name(), "$C") {
						paths = append(paths, filepath.Join(tdataTitleDir, e.Name()))
					}
				}
			}
		case "hulk":
			paths = append(paths,
				filepath.Join(baseDir, "game", "hdd", "E", "UDATA"),
				filepath.Join(baseDir, "game", "hdd", "E", "TDATA"),
			)
		case "skylanders":
			// Only remove any accidental local save/figure folders inside baseDir; never touch user Documents\Skylanders.
			for _, sub := range []string{"save", "saves", "figures", "user_data", "hdd"} {
				paths = append(paths, filepath.Join(baseDir, sub))
			}
		case "gears3":
			paths = append(paths,
				filepath.Join(baseDir, "port", "work"),
				filepath.Join(baseDir, "4D5308AB", "saves"),
				filepath.Join(baseDir, "Gears.of.War.3.USA.X360-ZTM", "saves"),
				filepath.Join(baseDir, "saves"),
			)
		}
	}
	if spec.ID == "pgr2" && !opts.IncludeMusic {
		paths = append(paths,
			filepath.Join(baseDir, "musica"),
			filepath.Join(baseDir, "game", "hdd", "E", "TDATA", "FFFE0000"),
		)
	}
	for _, p := range paths {
		_ = os.RemoveAll(p)
	}
}

// ApplyPostInstall updates directory-dependent configuration files and creates Desktop/Start Menu shortcuts.
func ApplyPostInstall(targetDir string, spec gamespec.Spec, opts gamespec.Options) error {
	switch spec.ID {
	case "pgr2":
		if err := repairPGR2Config(targetDir, opts); err != nil {
			return err
		}
	case "hulk":
		if err := ensureHulkSettings(targetDir); err != nil {
			return err
		}
	case "skylanders":
		if err := ensureSkylandersSettings(targetDir); err != nil {
			return err
		}
	case "gears3":
		_ = os.MkdirAll(filepath.Join(targetDir, "hub"), 0o755)
	}

	if opts.CreateShortcuts {
		desk, startMenu := win32.DesktopAndStartMenuDirs()
		exePath := filepath.Join(targetDir, spec.ExecutableName)
		iconPath := filepath.Join(targetDir, spec.IconRelPath)
		for _, dir := range []string{desk, startMenu} {
			if strings.TrimSpace(dir) == "" {
				continue
			}
			lnk := filepath.Join(dir, spec.ShortcutName)
			if err := win32.CreateShortcut(lnk, exePath, targetDir, iconPath); err != nil {
				return err
			}
		}
	}
	return nil
}

// RepairPGR2Root ensures pgr2_root.txt points at <baseDir>\game\assets.
func RepairPGR2Root(baseDir string) error {
	assetsDir := filepath.Join(baseDir, "game", "assets")
	return os.WriteFile(filepath.Join(baseDir, "pgr2_root.txt"), []byte(assetsDir+"\r\n"), 0o644)
}

func repairPGR2Config(baseDir string, opts gamespec.Options) error {
	assetsDir := filepath.Join(baseDir, "game", "assets")
	if err := RepairPGR2Root(baseDir); err != nil {
		return err
	}
	if opts.IncludeMusic {
		_ = os.MkdirAll(filepath.Join(baseDir, "musica"), 0o755)
	}
	cfgPath := filepath.Join(baseDir, "PCApp", "pgr2native.config.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return err
	}
	doc := map[string]any{
		"runnerPath": filepath.Join(baseDir, "game", "PGR2.exe"),
		"runnerArgs": "",
		"runnerKind": "pgr2-recomp",
		"exportDir":  filepath.Join(assetsDir, "PCApp", "Exports"),
		"controllers": map[string]any{
			"preset":            "all",
			"enableHidapi":      true,
			"enablePs4":         true,
			"enableXbox":        true,
			"enableXinput":      true,
			"enableDirectInput": true,
			"enableWgi":         true,
			"enableBackground":  true,
			"leftDeadzone":      0.1,
			"rightDeadzone":     0.12,
			"leftSensitivity":   1,
			"rightSensitivity":  1,
		},
	}
	if raw, err := os.ReadFile(cfgPath); err == nil {
		var existing map[string]any
		if json.Unmarshal(raw, &existing) == nil && existing["controllers"] != nil {
			doc["controllers"] = existing["controllers"]
		}
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(cfgPath, append(out, '\n'), 0o644)
}

func ensureHulkSettings(baseDir string) error {
	tomlPath := filepath.Join(baseDir, "game", "settings.toml")
	if err := os.MkdirAll(filepath.Dir(tomlPath), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(tomlPath); os.IsNotExist(err) {
		content := "language = \"spanish\"\r\naspect = \"auto\"\r\nrenderer = \"auto\"\r\nbutton_prompts = \"controller\"\r\n"
		return os.WriteFile(tomlPath, []byte(content), 0o644)
	}
	return nil
}

func ensureSkylandersSettings(baseDir string) error {
	tomlPath := filepath.Join(baseDir, "giantsrecomp.toml")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(tomlPath); os.IsNotExist(err) {
		content := "# Configuración de Skylanders: Giants (Recompiled) - Español Latinoamericano\r\n" +
			"[\"Portal\"]\r\nportal_mode = \"hybrid\"\r\nportal_figures_dir = \"\"\r\n\r\n" +
			"[\"Graphics\"]\r\nresolution = \"\"\r\nresolution_scale = 1\r\nscene_size = \"\"\r\n" +
			"frame_rate_limit = 60\r\ngpu_allow_invalid_fetch_constants = true\r\n\r\n" +
			"[\"GPU\"]\r\ngpu_backend = \"vulkan\"\r\nanisotropic_override = 3\r\nvsync = false\r\n\r\n" +
			"[\"GPU/Vulkan\"]\r\nrender_target_path_vulkan = \"fbo\"\r\n\r\n" +
			"[\"UI\"]\r\nshow_fps = true\r\n\r\n" +
			"[\"UI/Window\"]\r\nfullscreen = true\r\n\r\n" +
			"[\"UI/Presenter\"]\r\npresent_effect = \"fsr\"\r\npresent_dither = true\r\n\r\n" +
			"[\"Audio\"]\r\naudio_channels = \"stereo\"\r\n\r\n" +
			"[\"Input\"]\r\nmnk_mode = true\r\n\r\n" +
			"[\"Game\"]\r\nlanguage = \"spanish_latam\"\r\nskip_intro = false\r\n"
		return os.WriteFile(tomlPath, []byte(content), 0o644)
	}
	return nil
}

func hasNonEmptyDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}

// HasSavedProgress reports true if any profile/save slot currently exists for the game.
func HasSavedProgress(baseDir string, spec gamespec.Spec) bool {
	switch spec.ID {
	case "pgr2":
		if _, err := os.Stat(filepath.Join(baseDir, "game", "achievements.toml")); err == nil {
			return true
		}
		entries, err := os.ReadDir(filepath.Join(baseDir, "game", "hdd", "E", "UDATA", "4d53004b"))
		if err == nil {
			for _, e := range entries {
				if e.IsDir() {
					return true
				}
			}
		}
		return false
	case "skylanders":
		for _, sub := range []string{"save", "saves", "user_data"} {
			if hasNonEmptyDir(filepath.Join(baseDir, sub)) {
				return true
			}
		}
		if root := skylandersDocsRoot(); root != "" {
			if hasNonEmptyDir(filepath.Join(root, "Giants", "B13EBABEBABEBABE")) ||
				hasNonEmptyDir(filepath.Join(root, "Giants", "save-backup")) ||
				hasAnyExtensionFile(filepath.Join(root, "Figures"), ".dump") {
				return true
			}
		}
		return false
	case "gears3":
		return hasNonEmptyDir(filepath.Join(baseDir, "4D5308AB", "saves")) ||
			hasNonEmptyDir(filepath.Join(baseDir, "Gears.of.War.3.USA.X360-ZTM", "saves")) ||
			hasNonEmptyDir(filepath.Join(baseDir, "saves"))
	default:
		entries, err := os.ReadDir(filepath.Join(baseDir, "game", "hdd", "E", "UDATA", "56550039"))
		if err == nil {
			for _, e := range entries {
				if e.IsDir() {
					return true
				}
			}
		}
		return false
	}
}

func firstNonNil(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// InspectZip returns entry names inside a ZIP file (used by tests and verification).
func InspectZip(zipPath string) ([]string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	names := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		names = append(names, fmt.Sprintf("%s", f.Name))
	}
	return names, nil
}
