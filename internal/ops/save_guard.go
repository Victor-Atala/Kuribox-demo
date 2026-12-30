package ops

import (
	"archive/zip"
	"bytes"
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
	"quickinstaller/internal/win32"
)

const maxRollingBackups = 3

// BackupMeta describes a verified rolling snapshot saved outside the game directory.
type BackupMeta struct {
	GameID         string `json:"gameId"`
	SourceDir      string `json:"sourceDir"`
	Fingerprint    string `json:"fingerprint"`
	FileCount      int    `json:"fileCount"`
	TotalBytes     int64  `json:"totalBytes"`
	LatestSaveUnix int64  `json:"latestSaveUnix"`
	BackedUpAt     string `json:"backedUpAt"`
}

// BackupStatus summarizes the active local save vs the newest off-folder backup.
type BackupStatus struct {
	Exists         bool   `json:"exists"`
	BackedUpAt     string `json:"backedUpAt,omitempty"`
	FileCount      int    `json:"fileCount,omitempty"`
	LatestSaveUnix int64  `json:"latestSaveUnix,omitempty"`
	LocalSaveUnix  int64  `json:"localSaveUnix,omitempty"`
	BackupIsNewer  bool   `json:"backupIsNewer,omitempty"`
	AutoRestored   bool   `json:"autoRestored,omitempty"`
}

// DefaultBackupRoot returns the persistent Game Hub save backup folder under AppData,
// completely isolated from %TEMP% and individual game folders.
func DefaultBackupRoot() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "GameHub", "Backups")
}

type saveSourceFile struct {
	archiveRel string
	fullPath   string
	size       int64
	modUnix    int64
}

func candidateSkylandersDocsRoots() []string {
	var roots []string
	seen := map[string]bool{}
	add := func(docsBase string) {
		docsBase = strings.TrimSpace(docsBase)
		if docsBase == "" {
			return
		}
		p := filepath.Join(docsBase, "Skylanders")
		key := strings.ToLower(filepath.Clean(p))
		if !seen[key] {
			seen[key] = true
			roots = append(roots, p)
		}
	}
	add(win32.DocumentsDir())
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		add(filepath.Join(home, "Documents"))
		add(filepath.Join(home, "OneDrive", "Documents"))
		add(filepath.Join(home, "OneDrive", "Documentos"))
	}
	return roots
}

func skylandersDocsRoot() string {
	cands := candidateSkylandersDocsRoots()
	for _, root := range cands {
		if hasNonEmptyDir(filepath.Join(root, "Giants", "B13EBABEBABEBABE")) ||
			hasAnyExtensionFile(filepath.Join(root, "Figures"), ".dump") {
			return root
		}
	}
	for _, root := range cands {
		if hasNonEmptyDir(filepath.Join(root, "Giants")) || hasNonEmptyDir(filepath.Join(root, "Figures")) {
			return root
		}
	}
	if len(cands) > 0 {
		return cands[0]
	}
	return ""
}

func hasAnyExtensionFile(dir, ext string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ext) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func collectSaveFiles(gameID, baseDir string) ([]saveSourceFile, int64) {
	var files []saveSourceFile
	var newest int64

	walkDir := func(root, prefix string, skipNames ...string) {
		if strings.TrimSpace(root) == "" {
			return
		}
		skip := map[string]bool{}
		for _, s := range skipNames {
			skip[strings.ToLower(s)] = true
		}
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != root && skip[strings.ToLower(d.Name())] {
					return filepath.SkipDir
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return nil
			}
			unix := info.ModTime().Unix()
			if unix > newest {
				newest = unix
			}
			files = append(files, saveSourceFile{
				archiveRel: filepath.ToSlash(filepath.Join(prefix, rel)),
				fullPath:   p,
				size:       info.Size(),
				modUnix:    unix,
			})
			return nil
		})
	}

	addSingle := func(fullPath, archiveRel string, trackTime bool) {
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() {
			return
		}
		unix := info.ModTime().Unix()
		if trackTime && unix > newest {
			newest = unix
		}
		files = append(files, saveSourceFile{
			archiveRel: filepath.ToSlash(archiveRel),
			fullPath:   fullPath,
			size:       info.Size(),
			modUnix:    unix,
		})
	}

	switch strings.ToLower(strings.TrimSpace(gameID)) {
	case "pgr2":
		if strings.TrimSpace(baseDir) != "" {
			walkDir(filepath.Join(baseDir, "game", "hdd", "E", "UDATA", "4d53004b"), "game/hdd/E/UDATA/4d53004b")
			addSingle(filepath.Join(baseDir, "game", "achievements.toml"), "game/achievements.toml", true)
			addSingle(filepath.Join(baseDir, "game", "pgr2.toml"), "game/pgr2.toml", false)
		}
	case "hulk":
		if strings.TrimSpace(baseDir) != "" {
			walkDir(filepath.Join(baseDir, "game", "hdd", "E", "UDATA", "56550039"), "game/hdd/E/UDATA/56550039")
			addSingle(filepath.Join(baseDir, "game", "settings.toml"), "game/settings.toml", false)
		}
	case "skylanders", "giants":
		if strings.TrimSpace(baseDir) != "" {
			for _, sub := range []string{"save", "saves", "user_data"} {
				walkDir(filepath.Join(baseDir, sub), sub)
			}
			addSingle(filepath.Join(baseDir, "giantsrecomp.toml"), "giantsrecomp.toml", false)
		}
		if root := skylandersDocsRoot(); root != "" {
			walkDir(filepath.Join(root, "Giants"), "docs", "cache")
			walkDir(filepath.Join(root, "Figures"), "docs_figures")
		}
	case "gears3", "gow3":
		if strings.TrimSpace(baseDir) != "" {
			// COGBox 0.7.5.2 active profile(s), achievements, and saves (never DLCs 00000002, logs, or shader cache).
			walkDir(filepath.Join(baseDir, "cogbox", "Gears3", "user", "4D5308AB", "profile"), "cogbox/Gears3/user/4D5308AB/profile")
			walkDir(filepath.Join(baseDir, "cogbox", "Gears3", "user", "achievements"), "cogbox/Gears3/user/achievements")
			walkDir(filepath.Join(baseDir, "cogbox", "Gears3", "user", "B13EBABEBABEBABE", "4D5308AB", "00000001"), "cogbox/Gears3/user/B13EBABEBABEBABE/4D5308AB/00000001")
			walkDir(filepath.Join(baseDir, "cogbox", "Gears3", "user", "B13EBABEBABEBABE", "4D5308AB", "Headers", "00000001"), "cogbox/Gears3/user/B13EBABEBABEBABE/4D5308AB/Headers/00000001")
			walkDir(filepath.Join(baseDir, "4D5308AB", "saves"), "4D5308AB/saves")
			walkDir(filepath.Join(baseDir, "Gears.of.War.3.USA.X360-ZTM", "saves"), "Gears.of.War.3.USA.X360-ZTM/saves")
			walkDir(filepath.Join(baseDir, "saves"), "saves")
		}
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].archiveRel < files[j].archiveRel
	})
	return files, newest
}

// LatestSaveModTime returns the newest actual save-data timestamp inside baseDir.
func LatestSaveModTime(baseDir string, spec gamespec.Spec) (time.Time, bool) {
	if strings.TrimSpace(baseDir) == "" {
		return time.Time{}, false
	}
	if !HasSavedProgress(baseDir, spec) {
		return time.Time{}, false
	}
	_, newest := collectSaveFiles(spec.ID, baseDir)
	if newest <= 0 {
		return time.Time{}, false
	}
	return time.Unix(newest, 0), true
}

func loadBackupMeta(dir string) (BackupMeta, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return BackupMeta{}, false
	}
	var m BackupMeta
	if json.Unmarshal(raw, &m) != nil || m.FileCount <= 0 {
		return BackupMeta{}, false
	}
	return m, true
}

func computeSaveFingerprint(files []saveSourceFile) (string, int64, error) {
	h := sha256.New()
	var totalBytes int64
	buf := make([]byte, 64*1024)
	for _, f := range files {
		_, _ = fmt.Fprintf(h, "%s|%d|", f.archiveRel, f.size)
		in, err := os.Open(f.fullPath)
		if err != nil {
			return "", 0, err
		}
		fh := sha256.New()
		n, copyErr := io.CopyBuffer(fh, in, buf)
		_ = in.Close()
		if copyErr != nil {
			return "", 0, copyErr
		}
		totalBytes += n
		_, _ = h.Write(fh.Sum(nil))
	}
	return hex.EncodeToString(h.Sum(nil)), totalBytes, nil
}

func copyFileAtomic(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".bkptmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmp)
		return firstNonNil(copyErr, closeErr)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// GetBackupStatus inspects backupRoot/<gameID>/latest compared to baseDir without mutating files.
func GetBackupStatus(gameID, baseDir, backupRoot string) BackupStatus {
	spec := gamespec.Detect("", gameID)
	_, localUnix := collectSaveFiles(spec.ID, baseDir)
	if strings.TrimSpace(backupRoot) == "" {
		return BackupStatus{LocalSaveUnix: localUnix}
	}
	latestDir := filepath.Join(backupRoot, spec.ID, "latest")
	meta, ok := loadBackupMeta(latestDir)
	if !ok {
		return BackupStatus{LocalSaveUnix: localUnix}
	}
	return BackupStatus{
		Exists:         true,
		BackedUpAt:     meta.BackedUpAt,
		FileCount:      meta.FileCount,
		LatestSaveUnix: meta.LatestSaveUnix,
		LocalSaveUnix:  localUnix,
		BackupIsNewer:  meta.LatestSaveUnix > localUnix+5,
	}
}

// BackupGameProgress writes a rolling snapshot of save/profile files to backupRoot/<gameID>
// whenever the fingerprint changes, never overwriting a valid backup with empty saves.
func BackupGameProgress(gameID, baseDir, backupRoot string) (BackupStatus, error) {
	if strings.TrimSpace(backupRoot) == "" || strings.TrimSpace(baseDir) == "" {
		return BackupStatus{}, nil
	}
	spec := gamespec.Detect("", gameID)
	if !HasSavedProgress(baseDir, spec) {
		return GetBackupStatus(spec.ID, baseDir, backupRoot), nil
	}

	files, newestUnix := collectSaveFiles(spec.ID, baseDir)
	if len(files) == 0 {
		return GetBackupStatus(spec.ID, baseDir, backupRoot), nil
	}
	fp, totalBytes, err := computeSaveFingerprint(files)
	if err != nil {
		return GetBackupStatus(spec.ID, baseDir, backupRoot), err
	}

	gameBackupDir := filepath.Join(backupRoot, spec.ID)
	latestDir := filepath.Join(gameBackupDir, "latest")
	if prev, ok := loadBackupMeta(latestDir); ok {
		if prev.Fingerprint == fp {
			return GetBackupStatus(spec.ID, baseDir, backupRoot), nil
		}
		// Never overwrite a newer existing backup with an older snapshot if someone wiped local saves.
		if prev.LatestSaveUnix > newestUnix+5 && !HasSavedProgress(baseDir, spec) {
			return GetBackupStatus(spec.ID, baseDir, backupRoot), nil
		}
	}

	tmpDir := filepath.Join(gameBackupDir, fmt.Sprintf("latest.tmp.%d", time.Now().UnixNano()))
	_ = os.RemoveAll(tmpDir)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return GetBackupStatus(spec.ID, baseDir, backupRoot), err
	}
	for _, f := range files {
		dst := filepath.Join(tmpDir, "files", filepath.FromSlash(f.archiveRel))
		if err := copyFileAtomic(f.fullPath, dst); err != nil {
			_ = os.RemoveAll(tmpDir)
			return GetBackupStatus(spec.ID, baseDir, backupRoot), err
		}
	}

	now := time.Now().UTC()
	meta := BackupMeta{
		GameID:         spec.ID,
		SourceDir:      baseDir,
		Fingerprint:    fp,
		FileCount:      len(files),
		TotalBytes:     totalBytes,
		LatestSaveUnix: newestUnix,
		BackedUpAt:     now.Format(time.RFC3339),
	}
	metaRaw, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(tmpDir, "meta.json"), append(metaRaw, '\n'), 0o644); err != nil {
		_ = os.RemoveAll(tmpDir)
		return GetBackupStatus(spec.ID, baseDir, backupRoot), err
	}

	if _, err := os.Stat(latestDir); err == nil {
		histDir := filepath.Join(gameBackupDir, "history")
		_ = os.MkdirAll(histDir, 0o755)
		histName := now.Format("20060102-150405.000")
		_ = os.Rename(latestDir, filepath.Join(histDir, histName))
		pruneRollingHistory(histDir, maxRollingBackups)
	}
	if err := os.Rename(tmpDir, latestDir); err != nil {
		_ = os.RemoveAll(tmpDir)
		return GetBackupStatus(spec.ID, baseDir, backupRoot), err
	}
	return GetBackupStatus(spec.ID, baseDir, backupRoot), nil
}

func pruneRollingHistory(histDir string, keep int) {
	entries, err := os.ReadDir(histDir)
	if err != nil {
		return
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	if len(dirs) <= keep {
		return
	}
	sort.Strings(dirs)
	for _, old := range dirs[:len(dirs)-keep] {
		_ = os.RemoveAll(filepath.Join(histDir, old))
	}
}

// RestoreGameProgress restores files from backupRoot/<gameID>/latest into baseDir (and Documents for Skylanders).
func RestoreGameProgress(gameID, baseDir, backupRoot string) (BackupMeta, error) {
	if strings.TrimSpace(backupRoot) == "" || strings.TrimSpace(baseDir) == "" {
		return BackupMeta{}, errors.New("falta la ruta del juego o de respaldos")
	}
	spec := gamespec.Detect("", gameID)
	latestDir := filepath.Join(backupRoot, spec.ID, "latest")
	meta, ok := loadBackupMeta(latestDir)
	if !ok {
		return BackupMeta{}, errors.New("aún no hay un respaldo guardado para este juego")
	}
	filesRoot := filepath.Join(latestDir, "files")
	err := filepath.WalkDir(filesRoot, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		rel, err := filepath.Rel(filesRoot, p)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		var dst string
		if strings.HasPrefix(slash, "docs/") && spec.ID == "skylanders" {
			root := skylandersDocsRoot()
			if root == "" {
				return nil
			}
			dst = filepath.Join(root, "Giants", filepath.FromSlash(strings.TrimPrefix(slash, "docs/")))
		} else if strings.HasPrefix(slash, "docs_figures/") && spec.ID == "skylanders" {
			root := skylandersDocsRoot()
			if root == "" {
				return nil
			}
			dst = filepath.Join(root, "Figures", filepath.FromSlash(strings.TrimPrefix(slash, "docs_figures/")))
		} else {
			dst = filepath.Join(baseDir, filepath.FromSlash(slash))
		}
		return copyFileAtomic(p, dst)
	})
	return meta, err
}

// EnsureProgressSafe restores a missing local save from AppData backups if available,
// otherwise snapshots current progress safely.
func EnsureProgressSafe(gameID, baseDir, backupRoot string) BackupStatus {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(backupRoot) == "" {
		return BackupStatus{}
	}
	spec := gamespec.Detect("", gameID)
	if !HasSavedProgress(baseDir, spec) {
		st := GetBackupStatus(spec.ID, baseDir, backupRoot)
		if st.Exists {
			if _, err := RestoreGameProgress(spec.ID, baseDir, backupRoot); err == nil {
				st = GetBackupStatus(spec.ID, baseDir, backupRoot)
				st.AutoRestored = true
				return st
			}
		}
		return st
	}
	st, _ := BackupGameProgress(spec.ID, baseDir, backupRoot)
	return st
}

// ExportSaveZip packs a game's save/profile files into an in-memory ZIP for cloud sync.
// Returns nil, "", 0, 0, nil when no save files exist yet.
func ExportSaveZip(gameID, baseDir string) (zipBytes []byte, shaHex string, fileCount int, newestUnix int64, err error) {
	files, newest := collectSaveFiles(gameID, baseDir)
	if len(files) == 0 {
		return nil, "", 0, 0, nil
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		in, openErr := os.Open(f.fullPath)
		if openErr != nil {
			continue
		}
		w, createErr := zw.Create(f.archiveRel)
		if createErr != nil {
			_ = in.Close()
			continue
		}
		_, _ = io.Copy(w, in)
		_ = in.Close()
		fileCount++
	}
	if err := zw.Close(); err != nil {
		return nil, "", 0, 0, err
	}
	if fileCount == 0 {
		return nil, "", 0, 0, nil
	}
	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), fileCount, newest, nil
}

// ImportSaveZip backs up local saves first and extracts a cloud save ZIP into baseDir (and Documents for Skylanders).
func ImportSaveZip(gameID, baseDir, backupRoot string, zipBytes []byte) (int, error) {
	if len(zipBytes) == 0 || strings.TrimSpace(baseDir) == "" {
		return 0, errors.New("datos de guardado vacíos")
	}
	spec := gamespec.Detect("", gameID)
	if backupRoot != "" {
		_, _ = BackupGameProgress(spec.ID, baseDir, backupRoot)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return 0, err
	}
	restored := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		slash := filepath.ToSlash(strings.ReplaceAll(f.Name, `\`, "/"))
		if strings.HasPrefix(slash, "/") || strings.Contains(slash, "..") || strings.Contains(slash, ":") {
			return restored, errors.New("ruta no permitida en el guardado de la nube")
		}
		var dst string
		if strings.HasPrefix(slash, "docs/") && spec.ID == "skylanders" {
			root := skylandersDocsRoot()
			if root == "" {
				continue
			}
			dst = filepath.Join(root, "Giants", filepath.FromSlash(strings.TrimPrefix(slash, "docs/")))
		} else if strings.HasPrefix(slash, "docs_figures/") && spec.ID == "skylanders" {
			root := skylandersDocsRoot()
			if root == "" {
				continue
			}
			dst = filepath.Join(root, "Figures", filepath.FromSlash(strings.TrimPrefix(slash, "docs_figures/")))
		} else {
			dst = filepath.Join(baseDir, filepath.FromSlash(slash))
		}
		rc, openErr := f.Open()
		if openErr != nil {
			return restored, openErr
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			_ = rc.Close()
			return restored, err
		}
		tmp := dst + ".cloudtmp"
		out, cErr := os.Create(tmp)
		if cErr != nil {
			_ = rc.Close()
			return restored, cErr
		}
		_, cpErr := io.Copy(out, rc)
		clErr := out.Close()
		_ = rc.Close()
		if cpErr != nil || clErr != nil {
			_ = os.Remove(tmp)
			return restored, firstNonNil(cpErr, clErr)
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return restored, err
		}
		restored++
	}
	return restored, nil
}

// StartPostExitBackupWatcher waits until the launched game process exits and snapshots updated saves.
func StartPostExitBackupWatcher(gameID, procName, baseDir, backupRoot string) {
	StartPostExitBackupWatcherWithHook(gameID, procName, baseDir, backupRoot, nil)
}

// StartPostExitBackupWatcherWithHook also invokes onExit after the game closes (used for cloud save upload).
func StartPostExitBackupWatcherWithHook(gameID, procName, baseDir, backupRoot string, onExit func()) {
	if strings.TrimSpace(procName) == "" || strings.TrimSpace(baseDir) == "" || strings.TrimSpace(backupRoot) == "" {
		return
	}
	go func() {
		deadline := time.Now().Add(45 * time.Second)
		seen := false
		for time.Now().Before(deadline) {
			if win32.IsProcessRunning(procName) {
				seen = true
				break
			}
			time.Sleep(1 * time.Second)
		}
		if !seen {
			return
		}
		lastPeriodic := time.Now()
		for win32.IsProcessRunning(procName) {
			if time.Since(lastPeriodic) >= 90*time.Second {
				_, _ = BackupGameProgress(gameID, baseDir, backupRoot)
				lastPeriodic = time.Now()
			}
			time.Sleep(2 * time.Second)
		}
		time.Sleep(500 * time.Millisecond)
		_, _ = BackupGameProgress(gameID, baseDir, backupRoot)
		if onExit != nil {
			onExit()
		}
	}()
}
