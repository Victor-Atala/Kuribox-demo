package ops

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"quickinstaller/internal/plates"
	"quickinstaller/internal/win32"
)

type pgr2ControllerConfig struct {
	EnableHidapi      *bool `json:"enableHidapi"`
	EnablePs4         *bool `json:"enablePs4"`
	EnableXbox        *bool `json:"enableXbox"`
	EnableXinput      *bool `json:"enableXinput"`
	EnableDirectInput *bool `json:"enableDirectInput"`
	EnableWgi         *bool `json:"enableWgi"`
	EnableBackground  *bool `json:"enableBackground"`
}

type pgr2NativeConfig struct {
	RunnerPath  string               `json:"runnerPath"`
	Controllers pgr2ControllerConfig `json:"controllers"`
}

// LaunchSpec describes a direct process invocation with working directory, environment overrides, and args.
type LaunchSpec struct {
	ExePath string
	WorkDir string
	Env     map[string]string
	Args    []string
}

func boolFlag(ptr *bool, fallback bool) string {
	val := fallback
	if ptr != nil {
		val = *ptr
	}
	if val {
		return "1"
	}
	return "0"
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// BuildPGR2LaunchSpec prepares direct execution of PGR2\game\PGR2.exe with SDL controller env vars,
// avoiding PGR2Launcher.exe's Edge-based UI window completely.
func BuildPGR2LaunchSpec(baseDir string) (LaunchSpec, error) {
	if strings.TrimSpace(baseDir) == "" {
		return LaunchSpec{}, errors.New("falta la carpeta de Project Gotham Racing 2")
	}

	var cfg pgr2NativeConfig
	cfgPath := filepath.Join(baseDir, "PCApp", "pgr2native.config.json")
	if raw, err := os.ReadFile(cfgPath); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}

	exePath := filepath.Join(baseDir, "game", "PGR2.exe")
	if !fileExists(exePath) {
		if fileExists(cfg.RunnerPath) {
			exePath = cfg.RunnerPath
		} else {
			return LaunchSpec{}, errors.New("no se encontró game\\PGR2.exe en la carpeta de PGR2")
		}
	}

	workDir := filepath.Dir(exePath)
	assetsDir := filepath.Join(baseDir, "game", "assets")
	if info, err := os.Stat(assetsDir); err == nil && info.IsDir() {
		expected := strings.TrimSpace(assetsDir)
		currRaw, readErr := os.ReadFile(filepath.Join(baseDir, "pgr2_root.txt"))
		if readErr != nil || !strings.EqualFold(strings.TrimSpace(string(currRaw)), expected) {
			_ = RepairPGR2Root(baseDir)
		}
	}
	_ = plates.SyncCachedPlateXPR(baseDir)
	_ = SetPGR2ShowFPS(baseDir, true)

	hidapi := boolFlag(cfg.Controllers.EnableHidapi, true)
	ps4 := boolFlag(cfg.Controllers.EnablePs4, true)
	xbox := boolFlag(cfg.Controllers.EnableXbox, true)
	xinput := boolFlag(cfg.Controllers.EnableXinput, true)
	dinput := boolFlag(cfg.Controllers.EnableDirectInput, true)
	wgi := boolFlag(cfg.Controllers.EnableWgi, true)
	bg := boolFlag(cfg.Controllers.EnableBackground, true)

	env := map[string]string{
		"SDL_JOYSTICK_HIDAPI":                  hidapi,
		"SDL_JOYSTICK_HIDAPI_PS4":              ps4,
		"SDL_JOYSTICK_HIDAPI_PS5":              ps4,
		"SDL_JOYSTICK_HIDAPI_XBOX":             xbox,
		"SDL_JOYSTICK_HIDAPI_XBOX_360":         xbox,
		"SDL_JOYSTICK_HIDAPI_XBOX_ONE":         xbox,
		"SDL_JOYSTICK_HIDAPI_GIP":              xbox,
		"SDL_JOYSTICK_HIDAPI_SWITCH":           "1",
		"SDL_XINPUT_ENABLED":                   xinput,
		"SDL_JOYSTICK_DIRECTINPUT":             dinput,
		"SDL_JOYSTICK_WGI":                     wgi,
		"SDL_JOYSTICK_RAWINPUT":                "1",
		"SDL_JOYSTICK_ALLOW_BACKGROUND_EVENTS": bg,
	}
	dbPath := filepath.Join(workDir, "gamecontrollerdb.txt")
	if fileExists(dbPath) {
		env["SDL_GAMECONTROLLERCONFIG_FILE"] = dbPath
	}

	return LaunchSpec{
		ExePath: exePath,
		WorkDir: workDir,
		Env:     env,
	}, nil
}

// LaunchPGR2Direct starts PGR2\game\PGR2.exe directly without invoking PGR2Launcher's Edge UI.
// If PGR2 is already running, it focuses the existing window instead of opening a duplicate.
func LaunchPGR2Direct(baseDir string) error {
	if win32.FocusProcessWindow("PGR2.exe") || win32.IsProcessRunning("PGR2.exe") {
		return nil
	}
	spec, err := BuildPGR2LaunchSpec(baseDir)
	if err != nil {
		return err
	}
	return win32.LaunchExecutableWithEnv(spec.ExePath, spec.WorkDir, spec.Env, spec.Args...)
}

// ResolveHulkExecutable picks the direct Hulk launcher/game binary inside baseDir.
func ResolveHulkExecutable(baseDir string) (LaunchSpec, error) {
	if strings.TrimSpace(baseDir) == "" {
		return LaunchSpec{}, errors.New("falta la carpeta de Hulk: Ultimate Destruction")
	}
	wrapper := filepath.Join(baseDir, "Hulk - Ultimate Destruction.exe")
	if fileExists(wrapper) {
		return LaunchSpec{ExePath: wrapper, WorkDir: baseDir}, nil
	}
	native := filepath.Join(baseDir, "game", "HulkRecompiled.exe")
	if fileExists(native) {
		return LaunchSpec{ExePath: native, WorkDir: filepath.Dir(native)}, nil
	}
	return LaunchSpec{}, errors.New("no se encontró el ejecutable de Hulk: Ultimate Destruction")
}

// LaunchHulkDirect launches Hulk without opening any browser window or duplicate instance.
func LaunchHulkDirect(baseDir string) error {
	if win32.FocusProcessWindow("HulkRecompiled.exe") || win32.IsProcessRunning("HulkRecompiled.exe") {
		return nil
	}
	spec, err := ResolveHulkExecutable(baseDir)
	if err != nil {
		return err
	}
	if err := win32.LaunchExecutableWithEnv(spec.ExePath, spec.WorkDir, map[string]string{"XBE_PERF": "1"}, spec.Args...); err != nil {
		return err
	}
	if selfExe, exeErr := os.Executable(); exeErr == nil && !strings.HasSuffix(strings.ToLower(selfExe), ".test.exe") {
		_ = win32.LaunchExecutableWithEnv(
			selfExe,
			filepath.Dir(selfExe),
			nil,
			"--fps-hud",
			"--proc", "HulkRecompiled.exe",
			"--log-dir", filepath.Join(baseDir, "game", "logs"),
		)
	}
	return nil
}

// ResolveSkylandersExecutable picks Skylanders' GPU-detecting launcher or native executable.
func ResolveSkylandersExecutable(baseDir string) (LaunchSpec, error) {
	if strings.TrimSpace(baseDir) == "" {
		return LaunchSpec{}, errors.New("falta la carpeta de Skylanders: Giants")
	}
	wrapper := filepath.Join(baseDir, "Skylanders - Giants.exe")
	if fileExists(wrapper) {
		return LaunchSpec{ExePath: wrapper, WorkDir: baseDir}, nil
	}
	native := filepath.Join(baseDir, "giantsrecompiled.exe")
	if fileExists(native) {
		return LaunchSpec{ExePath: native, WorkDir: baseDir}, nil
	}
	return LaunchSpec{}, errors.New("no se encontró el ejecutable de Skylanders: Giants")
}

// LaunchSkylandersDirect launches Skylanders: Giants without opening any browser window or duplicate instance.
func LaunchSkylandersDirect(baseDir string) error {
	if win32.FocusProcessWindow("giantsrecompiled.exe") || win32.IsProcessRunning("giantsrecompiled.exe") {
		return nil
	}
	spec, err := ResolveSkylandersExecutable(baseDir)
	if err != nil {
		return err
	}
	_ = EnsureSkylandersShowFPS(baseDir, true)
	return win32.LaunchExecutable(spec.ExePath, spec.WorkDir)
}

// ResolveGears3Executable picks the direct silent Gears of War 3 launcher or native binary.
func ResolveGears3Executable(baseDir string) (LaunchSpec, error) {
	if strings.TrimSpace(baseDir) == "" {
		return LaunchSpec{}, errors.New("falta la carpeta de Gears of War 3")
	}
	wrapper := filepath.Join(baseDir, "Gears of War 3.exe")
	if fileExists(wrapper) {
		return LaunchSpec{ExePath: wrapper, WorkDir: baseDir}, nil
	}
	rex := filepath.Join(baseDir, "native", "gow3.exe")
	gameRoot := filepath.Join(baseDir, "Gears.of.War.3.USA.X360-ZTM")
	if fileExists(rex) && fileExists(filepath.Join(gameRoot, "default.xex")) {
		return LaunchSpec{
			ExePath: rex,
			WorkDir: filepath.Dir(rex),
			Args:    []string{"--game_data_root=" + gameRoot},
		}, nil
	}
	xenia := filepath.Join(baseDir, "engine", "xenia_canary.exe")
	xex := filepath.Join(baseDir, "Gears.of.War.3.USA.X360-ZTM", "default.xex")
	if fileExists(xenia) && fileExists(xex) {
		return LaunchSpec{
			ExePath: xenia,
			WorkDir: filepath.Dir(xenia),
			Args:    []string{xex, "--fullscreen=true"},
		}, nil
	}
	native := filepath.Join(baseDir, "port", "build", "release", "Gears3Native.exe")
	if fileExists(native) {
		return LaunchSpec{ExePath: native, WorkDir: filepath.Join(baseDir, "port")}, nil
	}
	return LaunchSpec{}, errors.New("no se encontró Gears of War 3.exe ni port\\build\\release\\Gears3Native.exe")
}

// LaunchGears3Direct starts Gears of War 3 natively in borderless fullscreen with Game Hub's corner FPS HUD.
// If gow3.exe is already running, it focuses the existing window instead of opening a second instance.
func LaunchGears3Direct(baseDir string) error {
	return LaunchGears3WithJoin(baseDir, "")
}

// LaunchGears3WithJoin starts Gears of War 3 directly into a COG-XXXX lobby when roomCode is non-empty.
// If gow3.exe is already running, it focuses the existing window (the active bridge handles pending_join reloads).
func LaunchGears3WithJoin(baseDir, roomCode string) error {
	if win32.FocusProcessWindow("gow3.exe") || win32.IsProcessRunning("gow3.exe") {
		return nil
	}
	spec, err := ResolveGears3Executable(baseDir)
	if err != nil {
		return err
	}
	args := append([]string(nil), spec.Args...)
	if rc := strings.ToUpper(strings.TrimSpace(roomCode)); rc != "" {
		args = append(args, "--net_join_lobby="+rc)
	}
	if err := win32.LaunchExecutableWithEnv(spec.ExePath, spec.WorkDir, spec.Env, args...); err != nil {
		return err
	}
	logDir := filepath.Join(baseDir, "cogbox", "Gears3", "logs")
	if info, statErr := os.Stat(logDir); statErr != nil || !info.IsDir() {
		logDir = filepath.Join(baseDir, "native", "logs")
	}
	if info, statErr := os.Stat(logDir); statErr == nil && info.IsDir() {
		if selfExe, exeErr := os.Executable(); exeErr == nil && !strings.HasSuffix(strings.ToLower(selfExe), ".test.exe") {
			_ = win32.LaunchExecutableWithEnv(
				selfExe,
				filepath.Dir(selfExe),
				nil,
				"--fps-hud",
				"--proc", "gow3.exe",
				"--log-dir", logDir,
				"--game-dir", baseDir,
			)
		}
	}
	return nil
}

// LaunchGameDirect dispatches direct game startup without opening intermediate browser launchers.
func LaunchGameDirect(baseDir, gameID string) error {
	switch strings.ToLower(strings.TrimSpace(gameID)) {
	case "pgr2":
		return LaunchPGR2Direct(baseDir)
	case "hulk":
		return LaunchHulkDirect(baseDir)
	case "skylanders", "giants":
		return LaunchSkylandersDirect(baseDir)
	case "gears3", "gow3":
		return LaunchGears3Direct(baseDir)
	default:
		return errors.New("juego no soportado para lanzamiento directo")
	}
}
