package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildPGR2LaunchSpecUsesGameBinaryAndControllerEnv(t *testing.T) {
	dir := t.TempDir()
	createFile(t, filepath.Join(dir, "game", "PGR2.exe"), "EXE")
	createFile(t, filepath.Join(dir, "game", "gamecontrollerdb.txt"), "# db")
	if err := os.MkdirAll(filepath.Join(dir, "game", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	createFile(t, filepath.Join(dir, "PCApp", "pgr2native.config.json"), `{
  "runnerPath": "C:\\Old\\PGR2\\game\\PGR2.exe",
  "controllers": {
    "enableHidapi": true,
    "enablePs4": false,
    "enableXbox": true,
    "enableXinput": true,
    "enableDirectInput": true,
    "enableWgi": true,
    "enableBackground": true
  }
}`)

	spec, err := BuildPGR2LaunchSpec(dir)
	if err != nil {
		t.Fatalf("BuildPGR2LaunchSpec failed: %v", err)
	}
	wantExe := filepath.Join(dir, "game", "PGR2.exe")
	if !strings.EqualFold(spec.ExePath, wantExe) {
		t.Fatalf("ExePath = %q want %q (must bypass PGR2Launcher.exe browser UI)", spec.ExePath, wantExe)
	}
	if !strings.EqualFold(spec.WorkDir, filepath.Join(dir, "game")) {
		t.Fatalf("WorkDir = %q want game dir", spec.WorkDir)
	}
	if spec.Env["SDL_JOYSTICK_HIDAPI_PS4"] != "0" || spec.Env["SDL_JOYSTICK_HIDAPI_XBOX"] != "1" {
		t.Fatalf("unexpected controller env: %+v", spec.Env)
	}
	if spec.Env["SDL_GAMECONTROLLERCONFIG_FILE"] != filepath.Join(dir, "game", "gamecontrollerdb.txt") {
		t.Fatalf("missing SDL_GAMECONTROLLERCONFIG_FILE: %+v", spec.Env)
	}
	rootRaw, err := os.ReadFile(filepath.Join(dir, "pgr2_root.txt"))
	if err != nil {
		t.Fatalf("expected pgr2_root.txt repair: %v", err)
	}
	if strings.TrimSpace(string(rootRaw)) != filepath.Join(dir, "game", "assets") {
		t.Fatalf("pgr2_root.txt = %q", string(rootRaw))
	}
	pgrTomlRaw, err := os.ReadFile(filepath.Join(dir, "game", "pgr2.toml"))
	if err != nil || !strings.Contains(string(pgrTomlRaw), "show_fps = true") {
		t.Fatalf("expected show_fps = true in pgr2.toml, err=%v raw=%q", err, string(pgrTomlRaw))
	}
}

func TestResolveGears3ExecutablePrefersSilentWrapper(t *testing.T) {
	dir := t.TempDir()
	createFile(t, filepath.Join(dir, "Gears of War 3.exe"), "EXE")
	createFile(t, filepath.Join(dir, "port", "build", "release", "Gears3Native.exe"), "NATIVE")

	spec, err := ResolveGears3Executable(dir)
	if err != nil {
		t.Fatalf("ResolveGears3Executable failed: %v", err)
	}
	want := filepath.Join(dir, "Gears of War 3.exe")
	if !strings.EqualFold(spec.ExePath, want) {
		t.Fatalf("ExePath = %q, want %q", spec.ExePath, want)
	}
	if !strings.EqualFold(spec.WorkDir, dir) {
		t.Fatalf("WorkDir = %q, want %q", spec.WorkDir, dir)
	}
}
