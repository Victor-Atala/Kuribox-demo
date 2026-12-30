package patch

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"quickinstaller/internal/gamespec"
	"quickinstaller/internal/ops"
)

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCreateDeltaZipAndApplyPreservesReceiverSaves(t *testing.T) {
	adminDir := t.TempDir()
	clientDir := t.TempDir()
	patchZip := filepath.Join(t.TempDir(), "update_1.1.0.zip")

	// Setup baseline game on admin PC + existing admin save (must NOT leak!)
	for _, dir := range []string{adminDir, clientDir} {
		writeTestFile(t, filepath.Join(dir, "PGR2Launcher.exe"), "LAUNCHER")
		writeTestFile(t, filepath.Join(dir, "pgr2.ico"), "ICO")
		writeTestFile(t, filepath.Join(dir, "pgr2_root.txt"), filepath.Join(dir, "game", "assets"))
		writeTestFile(t, filepath.Join(dir, "game", "PGR2.exe"), "GAME_V1")
		writeTestFile(t, filepath.Join(dir, "game", "pgr2.toml"), "language = 1\n")
		writeTestFile(t, filepath.Join(dir, "game", "assets", "default.xbe"), "BIG_ASSET_UNCHANGED")
	}
	writeTestFile(t, filepath.Join(adminDir, "game", "hdd", "E", "UDATA", "4d53004b", "001", "Profile.Sav"), "ADMIN_SAVE")
	writeTestFile(t, filepath.Join(adminDir, "game", "achievements.toml"), "admin_ach=1")
	writeTestFile(t, filepath.Join(clientDir, "game", "hdd", "E", "UDATA", "4d53004b", "002", "Profile.Sav"), "FRIEND_PROGRESS")
	writeTestFile(t, filepath.Join(clientDir, "game", "achievements.toml"), "friend_ach=1")

	spec := gamespec.Detect(adminDir, "pgr2")
	opts := gamespec.Options{ResetProgress: true, IncludeMusic: true, CreateShortcuts: false}

	// 1. Capture baseline on admin PC
	baseManifest, err := BuildManifest(adminDir, "1.0.0", spec, opts, nil, ops.NewProgress())
	if err != nil {
		t.Fatal(err)
	}

	// 2. Admin applies updates (Spanish + DLC + custom plate + updated save that must NOT ship)
	writeTestFile(t, filepath.Join(adminDir, "game", "pgr2.toml"), "language = 5\ndlc = true\n")
	writeTestFile(t, filepath.Join(adminDir, "game", "hdd", "E", "TDATA", "4d53004b", "$C", "4d53004b00000001", "Paris.pak_day"), "PARIS_DLC")
	writeTestFile(t, filepath.Join(adminDir, "game", "hdd", "E", "UDATA", "4d53004b", "001", "Profile.Sav"), "ADMIN_NEW_SAVE")

	meta, _, err := CreateDeltaZip(adminDir, patchZip, spec, opts, baseManifest, "1.1.0", "Español + París", ops.NewProgress())
	if err != nil {
		t.Fatalf("CreateDeltaZip failed: %v", err)
	}
	if meta.FileCount != 2 {
		t.Fatalf("expected only 2 changed files (pgr2.toml + Paris.pak_day), got %d", meta.FileCount)
	}

	// 3. Apply patch on friend's PC and verify their save + achievements stayed untouched
	appliedMeta, err := ApplyPatchZip(clientDir, patchZip, spec, false, ops.NewProgress())
	if err != nil {
		t.Fatalf("ApplyPatchZip failed: %v", err)
	}
	if appliedMeta.Version != "1.1.0" {
		t.Fatalf("unexpected version %q", appliedMeta.Version)
	}

	friendSave, _ := os.ReadFile(filepath.Join(clientDir, "game", "hdd", "E", "UDATA", "4d53004b", "002", "Profile.Sav"))
	if string(friendSave) != "FRIEND_PROGRESS" {
		t.Fatalf("friend save altered: %q", string(friendSave))
	}
	friendAch, _ := os.ReadFile(filepath.Join(clientDir, "game", "achievements.toml"))
	if string(friendAch) != "friend_ach=1" {
		t.Fatalf("friend achievements altered: %q", string(friendAch))
	}
	dlcGot, err := os.ReadFile(filepath.Join(clientDir, "game", "hdd", "E", "TDATA", "4d53004b", "$C", "4d53004b00000001", "Paris.pak_day"))
	if err != nil || string(dlcGot) != "PARIS_DLC" {
		t.Fatalf("expected DLC copied, got err=%v val=%q", err, string(dlcGot))
	}

	// Verify patch containing UDATA is rejected on ApplyPatchZip
	var bad bytes.Buffer
	zw := zip.NewWriter(&bad)
	w, _ := zw.Create("game/hdd/E/UDATA/4d53004b/001/Profile.Sav")
	_, _ = w.Write([]byte("BAD"))
	_ = zw.Close()
	badZip := filepath.Join(t.TempDir(), "bad.zip")
	_ = os.WriteFile(badZip, bad.Bytes(), 0o644)
	if _, err := ApplyPatchZip(clientDir, badZip, spec, false, ops.NewProgress()); err == nil {
		t.Fatalf("expected ApplyPatchZip to reject UDATA entry")
	}

	// Verify Skylanders delta patch rejects save/figures/logs paths
	skySpec := gamespec.Detect("", "skylanders")
	skyDir := t.TempDir()
	for _, forbidden := range []string{"save/slot1.sav", "figures/spyro.sky", "logs/game.log"} {
		var b bytes.Buffer
		zw := zip.NewWriter(&b)
		w, _ := zw.Create("Skylanders Giants/" + forbidden)
		_, _ = w.Write([]byte("BAD"))
		_ = zw.Close()
		zPath := filepath.Join(t.TempDir(), "bad_sky.zip")
		_ = os.WriteFile(zPath, b.Bytes(), 0o644)
		if _, err := ApplyPatchZip(skyDir, zPath, skySpec, false, ops.NewProgress()); err == nil {
			t.Fatalf("expected ApplyPatchZip to reject skylanders forbidden path %s", forbidden)
		}
	}
}

func TestApplyBaseZipSkipsLogsAndPreservesExistingSaves(t *testing.T) {
	dstDir := t.TempDir()
	existingSave := filepath.Join(dstDir, "game", "hdd", "E", "UDATA", "4d53004b", "001", "Profile.Sav")
	writeTestFile(t, existingSave, "PLAYER_PROGRESS")

	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	entries := map[string]string{
		"Project Gotham Racing 2/game/PGR2.exe":                     "GAME_EXE",
		"Project Gotham Racing 2/game/pgr2.toml":                    "language = 5\n",
		"Project Gotham Racing 2/game/assets/PCApp/pgr2native.log":  "OLD_LOG",
		"Project Gotham Racing 2/game/hdd/E/UDATA/4d53004b/001/Profile.Sav": "OVERWRITE_ATTEMPT",
		"Project Gotham Racing 2/game/achievements.toml":            "EMPTY_ACH",
	}
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	baseZip := filepath.Join(t.TempDir(), "base.zip")
	if err := os.WriteFile(baseZip, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	spec := gamespec.Detect("", "pgr2")
	if _, err := ApplyBaseZip(dstDir, baseZip, spec, false, ops.NewProgress()); err != nil {
		t.Fatalf("ApplyBaseZip failed on base ZIP containing log/udata: %v", err)
	}

	gotExe, err := os.ReadFile(filepath.Join(dstDir, "game", "PGR2.exe"))
	if err != nil || string(gotExe) != "GAME_EXE" {
		t.Fatalf("expected PGR2.exe extracted, err=%v got=%q", err, string(gotExe))
	}
	if _, err := os.Stat(filepath.Join(dstDir, "game", "assets", "PCApp", "pgr2native.log")); !os.IsNotExist(err) {
		t.Fatalf("expected stray log to be skipped, stat err=%v", err)
	}
	gotSave, err := os.ReadFile(existingSave)
	if err != nil || string(gotSave) != "PLAYER_PROGRESS" {
		t.Fatalf("expected existing save preserved, err=%v val=%q", err, string(gotSave))
	}

	// Path traversal must still fail even on ApplyBaseZip.
	var bad bytes.Buffer
	bw := zip.NewWriter(&bad)
	w, _ := bw.Create("../escape.txt")
	_, _ = w.Write([]byte("NO"))
	_ = bw.Close()
	badZip := filepath.Join(t.TempDir(), "traversal.zip")
	_ = os.WriteFile(badZip, bad.Bytes(), 0o644)
	if _, err := ApplyBaseZip(clientDirFromScratch(t), badZip, spec, false, ops.NewProgress()); err == nil {
		t.Fatalf("expected ApplyBaseZip to reject path traversal")
	}
}

func clientDirFromScratch(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

func TestApplyZipPreservesExistingUserTomlConfig(t *testing.T) {
	dstDir := t.TempDir()
	userToml := filepath.Join(dstDir, "game", "pgr2.toml")
	writeTestFile(t, userToml, "language = 5\ndisplay_mode = 'fullscreen'\nwheel_lock = 540\n")

	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create("game/pgr2.toml")
	_, _ = w.Write([]byte("language = 1\ndisplay_mode = 'borderless'\n"))
	w2, _ := zw.Create("game/assets/data/audio/Paris_dry.xwb")
	_, _ = w2.Write([]byte("AUDIO_FIX"))
	_ = zw.Close()

	zPath := filepath.Join(t.TempDir(), "patch_with_toml.zip")
	if err := os.WriteFile(zPath, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	spec := gamespec.Detect("", "pgr2")
	if _, err := ApplyPatchZip(dstDir, zPath, spec, false, ops.NewProgress()); err != nil {
		t.Fatalf("ApplyPatchZip failed: %v", err)
	}

	gotToml, _ := os.ReadFile(userToml)
	if string(gotToml) != "language = 5\ndisplay_mode = 'fullscreen'\nwheel_lock = 540\n" {
		t.Fatalf("expected existing user pgr2.toml preserved verbatim, got %q", string(gotToml))
	}
	gotAudio, err := os.ReadFile(filepath.Join(dstDir, "game", "assets", "data", "audio", "Paris_dry.xwb"))
	if err != nil || string(gotAudio) != "AUDIO_FIX" {
		t.Fatalf("expected other patch files applied, err=%v got=%q", err, string(gotAudio))
	}
}
