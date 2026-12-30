package gamespec

import (
	"os"
	"path/filepath"
	"strings"
)

// Options configures what clean install / export includes.
type Options struct {
	ResetProgress   bool `json:"resetProgress"`
	IncludeMusic    bool `json:"includeMusic"`
	CreateShortcuts bool `json:"createShortcuts"`
}

// Spec describes one game's paths, launch target, icon, and cleanup rules.
type Spec struct {
	ID                string `json:"id"`
	Title             string `json:"title"`
	ExecutableName    string `json:"executableName"`
	IconRelPath       string `json:"iconRelPath"`
	DefaultInstallDir string `json:"defaultInstallDir"`
	DefaultZipName    string `json:"defaultZipName"`
	ShortcutName      string `json:"shortcutName"`
	TopFolderName     string `json:"-"`
	SupportsMusicOpt  bool   `json:"supportsMusicOpt"`
	NeedsVCRedist     bool   `json:"needsVCRedist"`
}

var orderedGameIDs = []string{"pgr2", "hulk", "skylanders", "gears3"}

var wrapperPrefixes = []string{
	"project gotham racing 2/",
	"hulk ultimate destruction/",
	"skylanders giants/",
	"gears of war 3/",
	"gears3/",
}

var specsByID = map[string]Spec{
	"pgr2": {
		ID:                "pgr2",
		Title:             "Project Gotham Racing 2",
		ExecutableName:    "PGR2Launcher.exe",
		IconRelPath:       "pgr2.ico",
		DefaultInstallDir: `C:\Juegos\Project Gotham Racing 2`,
		DefaultZipName:    "Project_Gotham_Racing_2_Limpio.zip",
		ShortcutName:      "Project Gotham Racing 2.lnk",
		TopFolderName:     "Project Gotham Racing 2",
		SupportsMusicOpt:  true,
		NeedsVCRedist:     false,
	},
	"hulk": {
		ID:                "hulk",
		Title:             "The Incredible Hulk: Ultimate Destruction",
		ExecutableName:    "Hulk - Ultimate Destruction.exe",
		IconRelPath:       filepath.Join("game", "hulk.ico"),
		DefaultInstallDir: `C:\Juegos\Hulk Ultimate Destruction`,
		DefaultZipName:    "Hulk_Ultimate_Destruction_Limpio.zip",
		ShortcutName:      "The Incredible Hulk - Ultimate Destruction.lnk",
		TopFolderName:     "Hulk Ultimate Destruction",
		SupportsMusicOpt:  false,
		NeedsVCRedist:     true,
	},
	"skylanders": {
		ID:                "skylanders",
		Title:             "Skylanders: Giants",
		ExecutableName:    "Skylanders - Giants.exe",
		IconRelPath:       "skylanders.ico",
		DefaultInstallDir: `C:\Juegos\Skylanders Giants`,
		DefaultZipName:    "Skylanders_Giants_Limpio.zip",
		ShortcutName:      "Skylanders - Giants.lnk",
		TopFolderName:     "Skylanders Giants",
		SupportsMusicOpt:  false,
		NeedsVCRedist:     false,
	},
	"gears3": {
		ID:                "gears3",
		Title:             "Gears of War 3",
		ExecutableName:    "Gears of War 3.exe",
		IconRelPath:       "gears3.ico",
		DefaultInstallDir: `C:\Juegos\Gears of War 3`,
		DefaultZipName:    "Gears_of_War_3_Limpio.zip",
		ShortcutName:      "Gears of War 3.lnk",
		TopFolderName:     "Gears of War 3",
		SupportsMusicOpt:  false,
		NeedsVCRedist:     false,
	},
}

// GameIDs returns the ordered list of supported game identifiers.
func GameIDs() []string {
	out := make([]string, len(orderedGameIDs))
	copy(out, orderedGameIDs)
	return out
}

// IsValidID reports whether id matches a supported game.
func IsValidID(id string) bool {
	_, ok := specsByID[strings.ToLower(strings.TrimSpace(id))]
	return ok
}

// StripZipWrapper removes known top-level archive folder wrappers while preserving case.
func StripZipWrapper(normSlash string) string {
	low := strings.ToLower(normSlash)
	for _, prefix := range wrapperPrefixes {
		if strings.HasPrefix(low, prefix) {
			return normSlash[len(prefix):]
		}
	}
	return normSlash
}

// Detect picks PGR2, Hulk, or Skylanders automatically based on build hint or directory contents.
func Detect(baseDir, buildHint string) Spec {
	hint := strings.ToLower(strings.TrimSpace(buildHint))
	switch hint {
	case "giants":
		hint = "skylanders"
	case "gow3", "gears of war 3":
		hint = "gears3"
	}
	if hint == "" && baseDir != "" {
		if _, err := os.Stat(filepath.Join(baseDir, "PGR2Launcher.exe")); err == nil {
			hint = "pgr2"
		} else if _, err := os.Stat(filepath.Join(baseDir, "game", "HulkRecompiled.exe")); err == nil {
			hint = "hulk"
		} else if _, err := os.Stat(filepath.Join(baseDir, "giantsrecompiled.exe")); err == nil {
			hint = "skylanders"
		} else if _, err := os.Stat(filepath.Join(baseDir, "native", "gow3.exe")); err == nil {
			hint = "gears3"
		} else if _, err := os.Stat(filepath.Join(baseDir, "engine", "xenia_canary.exe")); err == nil {
			hint = "gears3"
		} else if _, err := os.Stat(filepath.Join(baseDir, "port", "build", "release", "Gears3Native.exe")); err == nil {
			hint = "gears3"
		} else if _, err := os.Stat(filepath.Join(baseDir, "Gears of War 3.exe")); err == nil {
			hint = "gears3"
		}
	}
	if sp, ok := specsByID[hint]; ok {
		return sp
	}
	return specsByID["pgr2"]
}

// TopFolder returns the top-level directory name used when creating portable ZIP archives.
func (s Spec) TopFolder() string {
	if s.TopFolderName != "" {
		return s.TopFolderName
	}
	return s.Title
}

// ManifestPath returns the relative path where the local baseline hash manifest is stored.
func (s Spec) ManifestPath() string {
	switch s.ID {
	case "hulk":
		return filepath.Join("game", "game_manifest.json")
	case "skylanders", "gears3":
		return filepath.Join("hub", "game_manifest.json")
	default:
		return filepath.Join("PCApp", "game_manifest.json")
	}
}

// ServerConfigPath returns the relative path where the configured miniserver URL and version live.
func (s Spec) ServerConfigPath() string {
	switch s.ID {
	case "hulk":
		return filepath.Join("game", "server_config.json")
	case "skylanders", "gears3":
		return filepath.Join("hub", "server_config.json")
	default:
		return filepath.Join("PCApp", "server_config.json")
	}
}

// ShouldExclude reports whether a relative path (slash or backslash separated) should be omitted
// when creating a clean, zero-progress transfer ZIP or fresh install.
func (s Spec) ShouldExclude(relPath string, isDir bool, opts Options) bool {
	norm := strings.ToLower(filepath.ToSlash(filepath.Clean(relPath)))
	norm = strings.TrimPrefix(norm, "./")
	norm = StripZipWrapper(norm)
	if norm == "" || norm == "." {
		return false
	}

	// Never copy any previously generated .zip archives, crash dumps, logs, or temporary partial files.
	if !isDir && (strings.HasSuffix(norm, ".zip") ||
		strings.HasSuffix(norm, ".tmp") ||
		strings.HasSuffix(norm, ".bak") ||
		strings.HasSuffix(norm, ".log") ||
		strings.HasSuffix(norm, ".dmp")) {
		return true
	}

	// Common log, cloud server, hub, git, installer uninstallers, and temporary compiler directories.
	if norm == "miniserver" || strings.HasPrefix(norm, "miniserver/") ||
		norm == "gamehub" || strings.HasPrefix(norm, "gamehub/") ||
		norm == ".git" || strings.HasPrefix(norm, ".git/") ||
		norm == "logs" || strings.HasPrefix(norm, "logs/") ||
		norm == "crashdumps" || strings.HasPrefix(norm, "crashdumps/") ||
		norm == "game/logs" || strings.HasPrefix(norm, "game/logs/") ||
		norm == "game/compiler" || strings.HasPrefix(norm, "game/compiler/") ||
		norm == "unins000.exe" || norm == "unins000.dat" {
		return true
	}

	switch s.ID {
	case "pgr2":
		if norm == "pcapp/pgr2launcher.log" || norm == "pgr2nativesudio.exe" || norm == "pgr2nativestudio.exe" {
			return true
		}
		if norm == "game/pipelinecache.bin" || norm == "game/shadercache.bin" {
			return true
		}
		if opts.ResetProgress {
			if norm == "game/achievements.toml" ||
				norm == "game/hdd/e/udata" || strings.HasPrefix(norm, "game/hdd/e/udata/") {
				return true
			}
			// Preserve Xbox Live DLC packs under TDATA/4d53004b/$C while excluding any non-DLC transient data there.
			if strings.HasPrefix(norm, "game/hdd/e/tdata/4d53004b/") &&
				norm != "game/hdd/e/tdata/4d53004b/$c" &&
				!strings.HasPrefix(norm, "game/hdd/e/tdata/4d53004b/$c/") {
				return true
			}
		}
		if !opts.IncludeMusic {
			if norm == "musica" || strings.HasPrefix(norm, "musica/") ||
				norm == "game/hdd/e/tdata/fffe0000" || strings.HasPrefix(norm, "game/hdd/e/tdata/fffe0000/") {
				return true
			}
		}
	case "hulk":
		if opts.ResetProgress {
			if norm == "game/hdd/e/udata" || strings.HasPrefix(norm, "game/hdd/e/udata/") ||
				norm == "game/hdd/e/tdata" || strings.HasPrefix(norm, "game/hdd/e/tdata/") {
				return true
			}
		}
	case "skylanders":
		if norm == "rom/$systemupdate" || strings.HasPrefix(norm, "rom/$systemupdate/") {
			return true
		}
		if opts.ResetProgress {
			for _, prefix := range []string{"save", "saves", "figures", "user_data", "hdd"} {
				if norm == prefix || strings.HasPrefix(norm, prefix+"/") {
					return true
				}
			}
		}
	case "gears3":
		for _, prefix := range []string{
			"native/dlc",
			"native/logs",
			"native/textures",
			"engine/content",
			"engine/cache",
			"engine/cache0",
			"engine/cache1",
			"port/work",
			"port/third_party",
			"port/build/release/cmakefiles",
			"port/build/release/third_party",
		} {
			if norm == prefix || strings.HasPrefix(norm, prefix+"/") {
				return true
			}
		}
		if !isDir && (strings.HasSuffix(norm, ".pdb") ||
			(strings.HasPrefix(norm, "port/build/release/") && strings.HasSuffix(norm, ".lib")) ||
			strings.HasPrefix(norm, "port/build/release/cmake") ||
			norm == "port/build/release/build.ninja" ||
			norm == "port/build/release/.ninja_deps" ||
			norm == "port/build/release/.ninja_log") {
			return true
		}
		if opts.ResetProgress {
			for _, prefix := range []string{
				"4d5308ab/saves",
				"gears.of.war.3.usa.x360-ztm/saves",
				"saves",
				"save",
			} {
				if norm == prefix || strings.HasPrefix(norm, prefix+"/") {
					return true
				}
			}
		}
	}
	return false
}
