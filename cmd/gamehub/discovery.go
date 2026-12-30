package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"

	"quickinstaller/internal/gamespec"
	"quickinstaller/internal/ops"
	"quickinstaller/internal/win32"
)

var (
	lnkASCIIPathRe = regexp.MustCompile(`[A-Za-z]:\\[^\x00-\x1f"<>|]{2,220}`)
)

var skipScanDirs = map[string]bool{
	"windows":                   true,
	"program files":             true,
	"program files (x86)":       true,
	"programdata":               true,
	"recovery":                  true,
	"perflogs":                  true,
	"$recycle.bin":              true,
	"system volume information": true,
	"appdata":                   true,
	"node_modules":              true,
	".git":                      true,
	"msocache":                  true,
	"intel":                     true,
	"amd":                       true,
}

func isSkippableDirName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
		return true
	}
	return skipScanDirs[strings.ToLower(name)]
}

// normalizeGameDir resolves dir to the game's root folder even if the user selected
// a nested "game" folder or an outer wrapper folder produced by extracting a ZIP.
func normalizeGameDir(dir, gameID string) (string, bool) {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return "", false
	}
	clean = filepath.Clean(clean)
	if isGameInstalled(clean, gameID) {
		return clean, true
	}
	base := strings.ToLower(filepath.Base(clean))
	if base == "game" || base == "rom" || base == "hub" || base == "pcapp" || base == "runtime" {
		parent := filepath.Dir(clean)
		if isGameInstalled(parent, gameID) {
			return parent, true
		}
	}
	entries, err := os.ReadDir(clean)
	if err != nil {
		return "", false
	}
	for _, ent := range entries {
		if !ent.IsDir() || isSkippableDirName(ent.Name()) {
			continue
		}
		sub := filepath.Join(clean, ent.Name())
		if isGameInstalled(sub, gameID) {
			return sub, true
		}
	}
	return "", false
}

func gameNamedFolders(gameID string) []string {
	switch gameID {
	case "hulk":
		return []string{"hulk", "Hulk", "Hulk Ultimate Destruction", "HulkRecompiled"}
	case "skylanders":
		return []string{"skylanders", "Skylanders", "Skylanders Giants", "Skylanders - Giants"}
	case "gears3":
		return []string{"Gears of war 3", "Gears of War 3", "gears3", "gow3"}
	default:
		return []string{"PGR2", "pgr2", "Project Gotham Racing 2", "PGR 2"}
	}
}

func gameHintKeywords(gameID string) []string {
	switch gameID {
	case "hulk":
		return []string{"hulk", "juego", "game", "xbox"}
	case "skylanders":
		return []string{"skylander", "giant", "juego", "game"}
	case "gears3":
		return []string{"gears", "gow", "juego", "game", "xbox"}
	default:
		return []string{"pgr", "gotham", "juego", "game", "xbox", "limpio"}
	}
}

func hasAnyKeyword(name string, words []string) bool {
	low := strings.ToLower(name)
	for _, w := range words {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

func scanShallowAllForGame(root, gameID string, depth int, anySubfolder bool, add func(string)) {
	if found, ok := normalizeGameDir(root, gameID); ok {
		add(found)
		return
	}
	if depth <= 0 {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	keywords := gameHintKeywords(gameID)
	for _, ent := range entries {
		if !ent.IsDir() || isSkippableDirName(ent.Name()) {
			continue
		}
		sub := filepath.Join(root, ent.Name())
		if isGameInstalled(sub, gameID) {
			add(sub)
			continue
		}
		if depth > 1 && (anySubfolder || hasAnyKeyword(ent.Name(), keywords)) {
			scanShallowAllForGame(sub, gameID, depth-1, false, add)
		}
	}
}

func extractPathsFromLnk(raw []byte) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimRight(strings.TrimSpace(s), "\x00 ")
		if s != "" && !seen[s] {
			seen[s] = true
			paths = append(paths, s)
		}
	}
	for _, m := range lnkASCIIPathRe.FindAll(raw, -1) {
		add(string(m))
	}
	if len(raw) >= 4 {
		u16 := make([]uint16, len(raw)/2)
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
		}
		decoded := string(utf16.Decode(u16))
		for _, m := range lnkASCIIPathRe.FindAllString(decoded, -1) {
			add(m)
		}
	}
	return paths
}

func resolveShortcutDir(gameID string) string {
	desk, startMenu := win32.DesktopAndStartMenuDirs()
	home, _ := os.UserHomeDir()
	spec := gamespec.Detect("", gameID)
	shortcutNames := []string{spec.ShortcutName}
	if gameID == "pgr2" {
		shortcutNames = append(shortcutNames, "PGR2.lnk", "PGR2Launcher.lnk")
	}
	dirs := []string{
		desk,
		startMenu,
		filepath.Join(home, "OneDrive", "Desktop"),
		filepath.Join(home, "OneDrive", "Escritorio"),
		filepath.Join(os.Getenv("PUBLIC"), "Desktop"),
	}
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		for _, sc := range shortcutNames {
			if sc == "" {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(d, sc))
			if err != nil {
				continue
			}
			for _, target := range extractPathsFromLnk(raw) {
				cand := target
				if strings.Contains(strings.ToLower(filepath.Ext(cand)), ".exe") {
					cand = filepath.Dir(cand)
				}
				if found, ok := normalizeGameDir(cand, gameID); ok {
					return found
				}
				if found, ok := normalizeGameDir(filepath.Dir(cand), gameID); ok {
					return found
				}
			}
		}
	}
	return ""
}

func discoverGameDir(exeDir, gameID, configured string, extraSearchRoots []string) string {
	home, _ := os.UserHomeDir()
	best, _ := discoverGameResolutionIn(exeDir, home, gameID, configured, win32.MountedDriveRoots(), extraSearchRoots, true)
	return best
}

func discoverGameDirWithDuplicates(exeDir, gameID, configured string) (string, []string) {
	home, _ := os.UserHomeDir()
	return discoverGameResolutionIn(exeDir, home, gameID, configured, win32.MountedDriveRoots(), nil, true)
}

func discoverGameDirIn(exeDir, home, gameID, configured string, driveRoots, extraSearchRoots []string, useShortcuts bool) string {
	best, _ := discoverGameResolutionIn(exeDir, home, gameID, configured, driveRoots, extraSearchRoots, useShortcuts)
	return best
}

func isUnderDir(path, parent string) bool {
	if strings.TrimSpace(parent) == "" || strings.TrimSpace(path) == "" {
		return false
	}
	p := strings.ToLower(filepath.Clean(path))
	par := strings.ToLower(filepath.Clean(parent))
	return p == par || strings.HasPrefix(p, par+string(filepath.Separator))
}

func discoverGameResolutionIn(exeDir, home, gameID, configured string, driveRoots, extraSearchRoots []string, useShortcuts bool) (string, []string) {
	var ordered []string
	seen := map[string]bool{}
	add := func(cand string) {
		if norm, ok := normalizeGameDir(cand, gameID); ok {
			key := strings.ToLower(filepath.Clean(norm))
			if !seen[key] {
				seen[key] = true
				ordered = append(ordered, norm)
			}
		}
	}

	configuredNorm, configuredValid := normalizeGameDir(configured, gameID)
	if configuredValid {
		add(configuredNorm)
	}

	names := gameNamedFolders(gameID)
	directBases := []string{}
	if strings.TrimSpace(exeDir) != "" {
		directBases = append(directBases, exeDir, filepath.Dir(exeDir))
	}

	userContainers := []string{}
	if home != "" {
		userContainers = append(userContainers,
			filepath.Join(home, "Downloads"),
			filepath.Join(home, "Downloads", "gamehub"),
			filepath.Join(home, "Desktop"),
			filepath.Join(home, "Documents"),
			filepath.Join(home, "OneDrive", "Desktop"),
			filepath.Join(home, "OneDrive", "Escritorio"),
			filepath.Join(home, "OneDrive", "Downloads"),
		)
	}

	allRoots := append([]string{}, driveRoots...)
	allRoots = append(allRoots, extraSearchRoots...)

	// 1. Direct exact checks next to executable, user folders, and common root folders on every local/USB drive.
	for _, base := range directBases {
		add(base)
		for _, n := range names {
			add(filepath.Join(base, n))
		}
	}

	containerDirs := append([]string{}, userContainers...)
	gameContainers := []string{}
	for _, root := range allRoots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		for _, folder := range []string{"Juegos", "Games", "Xbox", "gamehub"} {
			p := filepath.Join(root, folder)
			containerDirs = append(containerDirs, p)
			gameContainers = append(gameContainers, p)
		}
		containerDirs = append(containerDirs, root)
	}

	for _, dir := range containerDirs {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, n := range names {
			add(filepath.Join(dir, n))
		}
	}

	// 2. Shallow 1-2 hop scan of user folders & drive game folders.
	for _, dir := range userContainers {
		scanShallowAllForGame(dir, gameID, 2, true, add)
	}
	for _, dir := range gameContainers {
		scanShallowAllForGame(dir, gameID, 2, true, add)
	}
	for _, root := range allRoots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		scanShallowAllForGame(root, gameID, 2, false, add)
	}

	// 3. Fallback to Windows .lnk shortcuts created by previous installers.
	if useShortcuts {
		if scDir := resolveShortcutDir(gameID); scDir != "" {
			add(scDir)
		}
	}

	if len(ordered) == 0 {
		if strings.TrimSpace(configured) != "" {
			return configured, nil
		}
		return gamespec.Detect("", gameID).DefaultInstallDir, nil
	}

	spec := gamespec.Detect("", gameID)
	type scoredCand struct {
		dir      string
		hasSaves bool
		saveUnix int64
		nearExe  bool
		isCfg    bool
	}
	cands := make([]scoredCand, 0, len(ordered))
	for _, d := range ordered {
		tm, has := ops.LatestSaveModTime(d, spec)
		cands = append(cands, scoredCand{
			dir:      d,
			hasSaves: has,
			saveUnix: tm.Unix(),
			nearExe:  isUnderDir(d, exeDir),
			isCfg:    configuredValid && strings.EqualFold(filepath.Clean(d), filepath.Clean(configuredNorm)),
		})
	}

	best := cands[0]
	if !configuredValid {
		for _, c := range cands[1:] {
			// Portable mode: a copy sitting right beside Game Hub.exe always wins if no custom folder is configured.
			if c.nearExe != best.nearExe {
				if c.nearExe {
					best = c
				}
				continue
			}
			// Across drives/folders, prefer copies that actually have saved progress (newest first).
			if c.hasSaves != best.hasSaves {
				if c.hasSaves {
					best = c
				}
				continue
			}
			if c.hasSaves && best.hasSaves && c.saveUnix != best.saveUnix {
				if c.saveUnix > best.saveUnix {
					best = c
				}
			}
		}
	}

	var duplicates []string
	for _, c := range cands {
		if !strings.EqualFold(filepath.Clean(c.dir), filepath.Clean(best.dir)) {
			duplicates = append(duplicates, c.dir)
		}
	}
	return best.dir, duplicates
}
