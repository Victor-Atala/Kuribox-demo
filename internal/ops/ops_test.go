package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quickinstaller/internal/gamespec"
)

func createFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPGR2CleanInstallAndExportZipStripsSavesAndRepairsPaths(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "FreshPGR2")
	zipOut := filepath.Join(t.TempDir(), "PGR2_Limpio.zip")

	// Game files
	createFile(t, filepath.Join(src, "PGR2Launcher.exe"), "EXE")
	createFile(t, filepath.Join(src, "pgr2.ico"), "ICO")
	createFile(t, filepath.Join(src, "pgr2_root.txt"), `C:\Old\PGR2\game\assets`)
	createFile(t, filepath.Join(src, "game", "PGR2.exe"), "GAME")
	createFile(t, filepath.Join(src, "game", "assets", "default.xbe"), "XBE")
	createFile(t, filepath.Join(src, "game", "hdd", "Z", "Ambient.Ind"), "IND")
	// User saves, logs, caches, old exe & music
	createFile(t, filepath.Join(src, "PGR2NativeStudio.exe"), "OLD")
	createFile(t, filepath.Join(src, "game", "achievements.toml"), "ach=1")
	createFile(t, filepath.Join(src, "game", "pipelinecache.bin"), "CACHE")
	createFile(t, filepath.Join(src, "game", "shadercache.bin"), "CACHE")
	createFile(t, filepath.Join(src, "game", "logs", "pgr2.log"), "LOG")
	createFile(t, filepath.Join(src, "game", "hdd", "E", "UDATA", "4d53004b", "00610F671B1D", "Profile.Sav"), "SAVE")
	createFile(t, filepath.Join(src, "PCApp", "pgr2launcher.log"), "LOG")
	createFile(t, filepath.Join(src, "musica", "Tokyo Drift.mp3"), "MP3")
	createFile(t, filepath.Join(src, "game", "hdd", "E", "TDATA", "FFFE0000", "MUSIC", "ST.DB"), "STDB")
	// DLC under TDATA\4d53004b\$C must be preserved, while non-$C data under 4d53004b is stripped
	createFile(t, filepath.Join(src, "game", "hdd", "E", "TDATA", "4d53004b", "$C", "4d53004b00000001", "Paris.pak_day"), "DLC")
	createFile(t, filepath.Join(src, "game", "hdd", "E", "TDATA", "4d53004b", "temp_slot", "junk.bin"), "JUNK")

	spec := gamespec.Detect(src, "pgr2")
	optsNoMusic := gamespec.Options{ResetProgress: true, IncludeMusic: false, CreateShortcuts: false}

	if !HasSavedProgress(src, spec) {
		t.Fatalf("expected HasSavedProgress=true on src")
	}

	prog := NewProgress()
	if err := InstallToDir(src, dst, spec, optsNoMusic, prog); err != nil {
		t.Fatalf("InstallToDir failed: %v", err)
	}

	if HasSavedProgress(dst, spec) {
		t.Fatalf("expected zero saved progress in dst")
	}
	if _, err := os.Stat(filepath.Join(dst, "game", "hdd", "Z", "Ambient.Ind")); err != nil {
		t.Fatalf("expected game/hdd/Z cache to be kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "game", "hdd", "E", "TDATA", "4d53004b", "$C", "4d53004b00000001", "Paris.pak_day")); err != nil {
		t.Fatalf("expected DLC under TDATA/4d53004b/$C to be preserved: %v", err)
	}
	for _, mustNotExist := range []string{
		filepath.Join(dst, "game", "achievements.toml"),
		filepath.Join(dst, "game", "pipelinecache.bin"),
		filepath.Join(dst, "game", "shadercache.bin"),
		filepath.Join(dst, "game", "logs", "pgr2.log"),
		filepath.Join(dst, "game", "hdd", "E", "UDATA"),
		filepath.Join(dst, "game", "hdd", "E", "TDATA", "4d53004b", "temp_slot"),
		filepath.Join(dst, "musica", "Tokyo Drift.mp3"),
		filepath.Join(dst, "game", "hdd", "E", "TDATA", "FFFE0000"),
	} {
		if _, err := os.Stat(mustNotExist); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be excluded", mustNotExist)
		}
	}

	rootTxt, _ := os.ReadFile(filepath.Join(dst, "pgr2_root.txt"))
	if !strings.Contains(string(rootTxt), filepath.Join(dst, "game", "assets")) {
		t.Fatalf("pgr2_root.txt not updated: %q", string(rootTxt))
	}
	cfgRaw, _ := os.ReadFile(filepath.Join(dst, "PCApp", "pgr2native.config.json"))
	if !strings.Contains(strings.ReplaceAll(string(cfgRaw), `\\`, `\`), filepath.Join(dst, "game", "PGR2.exe")) {
		t.Fatalf("pgr2native.config.json not updated: %s", string(cfgRaw))
	}

	// Test ExportCleanZip with music included
	optsWithMusic := gamespec.Options{ResetProgress: true, IncludeMusic: true, CreateShortcuts: false}
	if err := ExportCleanZip(src, zipOut, spec, optsWithMusic, NewProgress()); err != nil {
		t.Fatalf("ExportCleanZip failed: %v", err)
	}
	entries, err := InspectZip(zipOut)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(entries, "\n")
	if strings.Contains(joined, "Profile.Sav") || strings.Contains(joined, "achievements.toml") || strings.Contains(joined, "pgr2.log") {
		t.Fatalf("clean ZIP must not contain saves or logs:\n%s", joined)
	}
	if !strings.Contains(joined, "musica/Tokyo Drift.mp3") || !strings.Contains(joined, "ST.DB") {
		t.Fatalf("expected music in ZIP when IncludeMusic=true:\n%s", joined)
	}
	if !strings.Contains(joined, "4d53004b00000001/Paris.pak_day") || strings.Contains(joined, "junk.bin") {
		t.Fatalf("expected $C DLC preserved and temp_slot excluded in ZIP:\n%s", joined)
	}
}

func TestHulkCleanInPlaceResetsProgressAndKeepsSpanishSettings(t *testing.T) {
	dir := t.TempDir()
	createFile(t, filepath.Join(dir, "Hulk - Ultimate Destruction.exe"), "EXE")
	createFile(t, filepath.Join(dir, "assets", "default.xbe"), "XBE")
	createFile(t, filepath.Join(dir, "game", "HulkRecompiled.exe"), "GAME")
	createFile(t, filepath.Join(dir, "game", "hulk.ico"), "ICO")
	createFile(t, filepath.Join(dir, "game", "logs", "hulk_001.log"), "LOG")
	createFile(t, filepath.Join(dir, "game", "hdd", "E", "UDATA", "56550039", "SLOT01", "Save.dat"), "SAVE")

	spec := gamespec.Detect(dir, "hulk")
	if !HasSavedProgress(dir, spec) {
		t.Fatalf("expected HasSavedProgress=true before CleanInPlace")
	}

	opts := gamespec.Options{ResetProgress: true, CreateShortcuts: false}
	if err := CleanInPlace(dir, spec, opts, NewProgress()); err != nil {
		t.Fatalf("CleanInPlace failed: %v", err)
	}
	if HasSavedProgress(dir, spec) {
		t.Fatalf("expected saves cleared after CleanInPlace")
	}
	if _, err := os.Stat(filepath.Join(dir, "game", "logs")); !os.IsNotExist(err) {
		t.Fatalf("expected logs cleared")
	}
	toml, err := os.ReadFile(filepath.Join(dir, "game", "settings.toml"))
	if err != nil || !strings.Contains(string(toml), `language = "spanish"`) || !strings.Contains(string(toml), `button_prompts = "controller"`) {
		t.Fatalf("expected Spanish controller settings.toml, got %v %q", err, string(toml))
	}
}

func TestSkylandersCleanInstallExportStripsSavesAndPreservesUserDocs(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("HOME", fakeHome)

	// User's own Documents\Skylanders\Giants save must be detected and NEVER deleted on install/clean.
	userSaveFile := filepath.Join(fakeHome, "Documents", "Skylanders", "Giants", "slot1.sav")
	createFile(t, userSaveFile, "USER_DOC_SAVE")

	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "FreshSkylanders")
	zipOut := filepath.Join(t.TempDir(), "Skylanders_Limpio.zip")

	createFile(t, filepath.Join(src, "Skylanders - Giants.exe"), "LAUNCHER")
	createFile(t, filepath.Join(src, "giantsrecompiled.exe"), "GAME")
	createFile(t, filepath.Join(src, "skylanders.ico"), "ICO")
	createFile(t, filepath.Join(src, "rom", "default.xex"), "XEX2")
	createFile(t, filepath.Join(src, "rom", "$SystemUpdate", "update.xex"), "UPD")
	createFile(t, filepath.Join(src, "logs", "run.log"), "LOG")
	createFile(t, filepath.Join(src, "CrashDumps", "crash.dmp"), "DMP")
	createFile(t, filepath.Join(src, "save", "local.sav"), "LOCAL_SAVE")
	createFile(t, filepath.Join(src, "figures", "spyro.sky"), "FIG")
	createFile(t, filepath.Join(src, "unins000.exe"), "UNINS")

	spec := gamespec.Detect(src, "")
	if spec.ID != "skylanders" {
		t.Fatalf("expected auto-detected skylanders spec, got %q", spec.ID)
	}
	if !HasSavedProgress(src, spec) {
		t.Fatalf("expected HasSavedProgress=true when Documents/local saves exist")
	}

	opts := gamespec.Options{ResetProgress: true, CreateShortcuts: false}
	if err := InstallToDir(src, dst, spec, opts, NewProgress()); err != nil {
		t.Fatalf("InstallToDir failed: %v", err)
	}

	// User's Documents save must remain untouched!
	if got, err := os.ReadFile(userSaveFile); err != nil || string(got) != "USER_DOC_SAVE" {
		t.Fatalf("user Documents save must stay untouched, got err=%v val=%q", err, string(got))
	}

	// Excluded dirs/files must not exist in dst, while rom/default.xex and generated giantsrecomp.toml must exist.
	for _, mustNotExist := range []string{
		filepath.Join(dst, "rom", "$SystemUpdate"),
		filepath.Join(dst, "logs"),
		filepath.Join(dst, "CrashDumps"),
		filepath.Join(dst, "save"),
		filepath.Join(dst, "figures"),
		filepath.Join(dst, "unins000.exe"),
	} {
		if _, err := os.Stat(mustNotExist); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be excluded", mustNotExist)
		}
	}
	toml, err := os.ReadFile(filepath.Join(dst, "giantsrecomp.toml"))
	if err != nil || !strings.Contains(string(toml), `language = "spanish_latam"`) || !strings.Contains(string(toml), `audio_channels = "stereo"`) || !strings.Contains(string(toml), `portal_mode = "hybrid"`) || !strings.Contains(string(toml), `gpu_backend = "vulkan"`) || !strings.Contains(string(toml), `render_target_path_vulkan = "fbo"`) || !strings.Contains(string(toml), `resolution_scale = 1`) {
		t.Fatalf("expected Spanish LatAm + Vulkan FBO 1x + stereo + hybrid giantsrecomp.toml, got %v %q", err, string(toml))
	}

	if err := ExportCleanZip(src, zipOut, spec, opts, NewProgress()); err != nil {
		t.Fatalf("ExportCleanZip failed: %v", err)
	}
	entries, err := InspectZip(zipOut)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(entries, "\n")
	if strings.Contains(joined, "local.sav") || strings.Contains(joined, "spyro.sky") || strings.Contains(joined, "$SystemUpdate") || strings.Contains(joined, "run.log") {
		t.Fatalf("clean Skylanders ZIP leaked forbidden paths:\n%s", joined)
	}
	if !strings.Contains(joined, "Skylanders Giants/rom/default.xex") {
		t.Fatalf("expected Skylanders Giants/rom/default.xex in ZIP:\n%s", joined)
	}
}

func TestGears3CleanExportExcludesBuildBloatAndSaves(t *testing.T) {
	src := t.TempDir()
	zipOut := filepath.Join(t.TempDir(), "Gears_of_War_3_Limpio.zip")

	createFile(t, filepath.Join(src, "Gears of War 3.exe"), "LAUNCHER")
	createFile(t, filepath.Join(src, "gears3.ico"), "ICO")
	createFile(t, filepath.Join(src, "Gears.of.War.3.USA.X360-ZTM", "default.xex"), "XEX2")
	createFile(t, filepath.Join(src, "4D5308AB", "00000002", "dlc_pack"), "DLC")
	createFile(t, filepath.Join(src, "port", "build", "release", "Gears3Native.exe"), "NATIVE")
	// Build bloat & saves that must be excluded:
	createFile(t, filepath.Join(src, "port", "build", "release", "Gears3Native.pdb"), "PDB")
	createFile(t, filepath.Join(src, "port", "build", "release", "gow3_recomp.lib"), "LIB")
	createFile(t, filepath.Join(src, "port", "work", "boot_trace.log"), "LOG")
	createFile(t, filepath.Join(src, "port", "third_party", "XenonRecomp", "README.md"), "TP")
	createFile(t, filepath.Join(src, "4D5308AB", "saves", "slot0.sav"), "SAVE")

	spec := gamespec.Detect(src, "")
	if spec.ID != "gears3" {
		t.Fatalf("expected auto-detected gears3 spec, got %q", spec.ID)
	}
	if !HasSavedProgress(src, spec) {
		t.Fatal("expected HasSavedProgress=true on src")
	}

	if err := ExportCleanZip(src, zipOut, spec, gamespec.Options{ResetProgress: true}, NewProgress()); err != nil {
		t.Fatalf("ExportCleanZip failed: %v", err)
	}
	entries, err := InspectZip(zipOut)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(entries, "\n")
	for _, banned := range []string{"Gears3Native.pdb", "gow3_recomp.lib", "boot_trace.log", "third_party", "slot0.sav"} {
		if strings.Contains(joined, banned) {
			t.Fatalf("clean Gears 3 ZIP leaked %q:\n%s", banned, joined)
		}
	}
	for _, want := range []string{
		"Gears of War 3/Gears of War 3.exe",
		"Gears of War 3/Gears.of.War.3.USA.X360-ZTM/default.xex",
		"Gears of War 3/4D5308AB/00000002/dlc_pack",
		"Gears of War 3/port/build/release/Gears3Native.exe",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q inside clean Gears 3 ZIP:\n%s", want, joined)
		}
	}
}
