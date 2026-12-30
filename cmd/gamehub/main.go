package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"quickinstaller/internal/gamespec"
	"quickinstaller/internal/netclient"
	"quickinstaller/internal/ops"
	"quickinstaller/internal/patch"
	"quickinstaller/internal/plates"
	"quickinstaller/internal/win32"
)

// defaultServerURL, appMode, and hubVersion can be embedded at build time via ldflags.
var (
	defaultServerURL = "https://gamehub-odw3.onrender.com"
	appMode          = "user"
	hubVersion       = "1.6.0"
	hubPatchNotes    = "• Nuevo icono oficial de Kuribox (medallón de Kuriboh alado con Xbox).\n• Menú en juego 100% propio de Kuribox (Back+Start / F1) para Gears of War 3: Calidad gráfica, Límite de FPS (Auto / 30 / 60 / 120), Amigos, Reanudar y Salir — reemplaza por completo el menú de COGBox."
)

func normalizedAppMode(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "admin") {
		return "admin"
	}
	return "user"
}

//go:embed web/*
var webFS embed.FS

//go:embed assets/*
var assetsFS embed.FS

const vcRedistURL = "https://aka.ms/vs/17/release/vc_redist.x64.exe"

type GameState struct {
	InstallDir       string `json:"installDir"`
	InstalledVersion string `json:"installedVersion"`
}

type HubConfig struct {
	ServerURL   string                `json:"serverUrl"`
	HostName    string                `json:"hostName"`
	GamesRoot    string                `json:"gamesRoot,omitempty"`
	Gears3JoinIP string                `json:"gears3JoinIp,omitempty"`
	AuthToken    string                `json:"authToken,omitempty"`
	AutoSync    *bool                 `json:"autoSync,omitempty"`
	ProfileUser *netclient.PublicUser `json:"profileUser,omitempty"`
	Games       map[string]GameState  `json:"games"`
}

type cachedGameDir struct {
	dir        string
	duplicates []string
	checkedAt  time.Time
}

type hubServer struct {
	cfgPath   string
	exeDir    string
	backupDir string
	mode      string
	prog      *ops.Progress
	webSub    fs.FS
	iconSub   fs.FS

	cfgMu         sync.Mutex
	opMu          sync.Mutex
	opCtx         context.Context
	opCancel      context.CancelFunc
	dirCache      map[string]cachedGameDir
	saveGuardOnce sync.Map

	quitOnce sync.Once
	quitCh   chan struct{}
	lastBeat atomic.Int64
	seenBeat atomic.Bool

	closeMu sync.Mutex
	closeFn func()

	roomMu        sync.Mutex
	activeRoomID  string
	activeRoomSec string
	activeServer  string
}

func defaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return filepath.Join(os.TempDir(), "GameHub", "config.json")
	}
	return filepath.Join(dir, "GameHub", "config.json")
}

func isRetiredDefaultServer(raw string) bool {
	return strings.EqualFold(netclient.NormalizeServerURL(raw), "https://gamehub-atala.fly.dev")
}

func loadHubConfig(cfgPath, exeDir string) HubConfig {
	cfg := HubConfig{
		ServerURL: netclient.NormalizeServerURL(defaultServerURL),
		Games:     map[string]GameState{},
	}
	// Optional sidecar hub_server.json next to Game Hub.exe for zero-config sharing.
	if sidecar, err := os.ReadFile(filepath.Join(exeDir, "hub_server.json")); err == nil {
		var sc struct {
			ServerURL string `json:"serverUrl"`
		}
		if json.Unmarshal(sidecar, &sc) == nil && strings.TrimSpace(sc.ServerURL) != "" && !isRetiredDefaultServer(sc.ServerURL) {
			cfg.ServerURL = netclient.NormalizeServerURL(sc.ServerURL)
		}
	}
	if raw, err := os.ReadFile(cfgPath); err == nil {
		var saved HubConfig
		if json.Unmarshal(raw, &saved) == nil {
			if strings.TrimSpace(saved.ServerURL) != "" && !isRetiredDefaultServer(saved.ServerURL) {
				cfg.ServerURL = netclient.NormalizeServerURL(saved.ServerURL)
			}
			cfg.HostName = saved.HostName
			cfg.GamesRoot = strings.TrimSpace(saved.GamesRoot)
			cfg.Gears3JoinIP = strings.TrimSpace(saved.Gears3JoinIP)
			cfg.AuthToken = saved.AuthToken
			cfg.AutoSync = saved.AutoSync
			cfg.ProfileUser = saved.ProfileUser
			if saved.Games != nil {
				cfg.Games = saved.Games
			}
		}
	}
	return cfg
}

func saveHubConfig(cfgPath string, cfg HubConfig) error {
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return err
	}
	cfg.ServerURL = netclient.NormalizeServerURL(cfg.ServerURL)
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := cfgPath + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, cfgPath)
}

func isGameInstalled(dir, gameID string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	switch gameID {
	case "hulk":
		_, err := os.Stat(filepath.Join(dir, "game", "HulkRecompiled.exe"))
		return err == nil
	case "skylanders":
		if _, err := os.Stat(filepath.Join(dir, "giantsrecompiled.exe")); err != nil {
			return false
		}
		_, err := os.Stat(filepath.Join(dir, "rom", "default.xex"))
		return err == nil
	case "gears3":
		if _, err := os.Stat(filepath.Join(dir, "Gears of War 3.exe")); err != nil {
			if _, err2 := os.Stat(filepath.Join(dir, "native", "gow3.exe")); err2 != nil {
				if _, err3 := os.Stat(filepath.Join(dir, "engine", "xenia_canary.exe")); err3 != nil {
					if _, err4 := os.Stat(filepath.Join(dir, "port", "build", "release", "Gears3Native.exe")); err4 != nil {
						return false
					}
				}
			}
		}
		for _, cand := range []string{
			filepath.Join(dir, "Gears.of.War.3.USA.X360-ZTM", "default.xex"),
			filepath.Join(dir, "rom", "default.xex"),
		} {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return true
			}
		}
		return false
	default:
		_, err := os.Stat(filepath.Join(dir, "game", "PGR2.exe"))
		return err == nil
	}
}

func resolveGameDirWithDuplicates(exeDir, gameID, configured string) (string, []string) {
	return discoverGameDirWithDuplicates(exeDir, gameID, configured)
}

func resolveGameDir(exeDir, gameID, configured string) string {
	return discoverGameDir(exeDir, gameID, configured, nil)
}

func newHubServer(cfgPath, exeDir string) (*hubServer, error) {
	return newHubServerWithMode(cfgPath, exeDir, normalizedAppMode(appMode))
}

func newHubServerWithMode(cfgPath, exeDir, mode string) (*hubServer, error) {
	subWeb, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	subIcons, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		return nil, err
	}
	backupDir := ops.DefaultBackupRoot()
	if strings.TrimSpace(cfgPath) != "" {
		backupDir = filepath.Join(filepath.Dir(cfgPath), "Backups")
	}
	h := &hubServer{
		cfgPath:   cfgPath,
		exeDir:    exeDir,
		backupDir: backupDir,
		mode:      normalizedAppMode(mode),
		prog:      ops.NewProgress(),
		webSub:    subWeb,
		iconSub:   subIcons,
		dirCache:  map[string]cachedGameDir{},
		quitCh:    make(chan struct{}),
	}
	h.lastBeat.Store(time.Now().UnixNano())
	return h, nil
}

func (h *hubServer) isAdmin() bool {
	return h.mode == "admin"
}

func (h *hubServer) setCloseFunc(fn func()) {
	h.closeMu.Lock()
	h.closeFn = fn
	h.closeMu.Unlock()
}

func (h *hubServer) requestQuit() {
	h.roomMu.Lock()
	rID, rSec, rSrv := h.activeRoomID, h.activeRoomSec, h.activeServer
	h.activeRoomID = ""
	h.roomMu.Unlock()
	if rID != "" && rSrv != "" {
		_ = netclient.CloseRoom(rSrv, rID, rSec)
	}
	h.closeMu.Lock()
	fn := h.closeFn
	h.closeMu.Unlock()
	h.quitOnce.Do(func() {
		close(h.quitCh)
	})
	if fn != nil {
		fn()
	}
}

func (h *hubServer) touchHeartbeat(fromBrowser bool) {
	h.lastBeat.Store(time.Now().UnixNano())
	if fromBrowser {
		h.seenBeat.Store(true)
	}
}

func (h *hubServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", h.handleStatic)
	mux.HandleFunc("/assets/", h.handleAsset)
	mux.HandleFunc("/api/hub/state", h.handleState)
	mux.HandleFunc("/api/hub/config", h.handleSaveConfig)
	mux.HandleFunc("/api/hub/catalog", h.handleCatalog)
	mux.HandleFunc("/api/hub/progress", h.handleProgress)
	mux.HandleFunc("/api/hub/cancel", h.handleCancelOp)
	mux.HandleFunc("/api/hub/pick-folder", h.handlePickFolder)
	mux.HandleFunc("/api/hub/pick-open-zip", h.handlePickOpenZip)
	mux.HandleFunc("/api/hub/install-remote", h.handleInstallRemote)
	mux.HandleFunc("/api/hub/install-local", h.handleInstallLocal)
	mux.HandleFunc("/api/hub/install-url", h.handleInstallURL)
	mux.HandleFunc("/api/hub/update-remote", h.handleUpdateRemote)
	mux.HandleFunc("/api/hub/update-local", h.handleUpdateLocal)
	mux.HandleFunc("/api/hub/launch", h.handleLaunch)
	mux.HandleFunc("/api/hub/backup-progress", h.handleBackupProgress)
	mux.HandleFunc("/api/hub/restore-progress", h.handleRestoreProgress)
	mux.HandleFunc("/api/hub/graphics", h.handleGraphicsProfile)
	mux.HandleFunc("/api/hub/open-target", h.handleOpenTarget)
	mux.HandleFunc("/api/hub/open-vcredist", h.handleOpenVCRedist)
	mux.HandleFunc("/api/hub/online/rooms", h.handleListRooms)
	mux.HandleFunc("/api/hub/online/publish", h.handlePublishRoom)
	mux.HandleFunc("/api/hub/online/close", h.handleCloseRoom)
	mux.HandleFunc("/api/hub/online/join", h.handleJoinRoom)
	mux.HandleFunc("/api/hub/online/clear-join", h.handleClearJoinIP)
	mux.HandleFunc("/api/hub/pgr2/plates", h.handleListPlates)
	mux.HandleFunc("/api/hub/pgr2/plates/image", h.handlePlateImage)
	mux.HandleFunc("/api/hub/pgr2/plates/pick-image", h.handlePickPlateImage)
	mux.HandleFunc("/api/hub/pgr2/plates/apply", h.handleApplyPlate)
	mux.HandleFunc("/api/hub/pgr2/plates/text", h.handleUpdatePlateText)
	mux.HandleFunc("/api/hub/pgr2/plates/style", h.handleUpdatePlateStyle)
	mux.HandleFunc("/api/hub/pgr2/plates/restore", h.handleRestorePlate)
	mux.HandleFunc("/api/hub/admin/save-baseline", h.handleSaveBaseline)
	mux.HandleFunc("/api/hub/admin/export-base-zip", h.handleAdminExportBaseZip)
	mux.HandleFunc("/api/hub/admin/upload", h.handleAdminUpload)
	mux.HandleFunc("/api/hub/self-update", h.handleSelfUpdate)
	h.registerProfileRoutes(mux)
	mux.HandleFunc("/api/app/heartbeat", h.handleHeartbeat)
	mux.HandleFunc("/api/app/quit", h.handleQuit)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (h *hubServer) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	var ct string
	switch filepath.Ext(name) {
	case ".html":
		ct = "text/html; charset=utf-8"
	case ".css":
		ct = "text/css; charset=utf-8"
	case ".js":
		ct = "text/javascript; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(h.webSub, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (h *hubServer) handleAsset(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/assets/")
	data, err := fs.ReadFile(h.iconSub, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".mp4"):
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
		return
	case strings.HasSuffix(lower, ".png"):
		w.Header().Set("Content-Type", "image/png")
	default:
		w.Header().Set("Content-Type", "image/x-icon")
	}
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (h *hubServer) getConfigSnapshotWithDuplicates() (HubConfig, map[string][]string) {
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	cfg := loadHubConfig(h.cfgPath, h.exeDir)
	dupsByID := make(map[string][]string, len(gamespec.GameIDs()))
	now := time.Now()
	if h.dirCache == nil {
		h.dirCache = map[string]cachedGameDir{}
	}
	cfgDirty := false
	for _, id := range gamespec.GameIDs() {
		gs := cfg.Games[id]
		prevConfigured := gs.InstallDir
		key := id + "|" + gs.InstallDir
		if c, ok := h.dirCache[key]; ok && now.Sub(c.checkedAt) < 5*time.Second && (c.dir == gs.InstallDir || isGameInstalled(c.dir, id)) {
			gs.InstallDir = c.dir
			dupsByID[id] = c.duplicates
		} else {
			best, dups := resolveGameDirWithDuplicates(h.exeDir, id, gs.InstallDir)
			gs.InstallDir = best
			dupsByID[id] = dups
			h.dirCache[key] = cachedGameDir{dir: best, duplicates: dups, checkedAt: now}
		}
		if isGameInstalled(gs.InstallDir, id) {
			if _, seen := h.saveGuardOnce.LoadOrStore(id+"|"+gs.InstallDir, true); !seen {
				_ = ops.EnsureProgressSafe(id, gs.InstallDir, h.backupDir)
			}
			// Persist recovered path if previous config pointed to an empty/deleted disk path.
			if prevConfigured != "" && !strings.EqualFold(filepath.Clean(prevConfigured), filepath.Clean(gs.InstallDir)) {
				cfgDirty = true
			}
		}
		spec := gamespec.Detect("", id)
		if gs.InstalledVersion == "" && isGameInstalled(gs.InstallDir, id) {
			if sc, err := netclient.LoadServerConfig(filepath.Join(gs.InstallDir, spec.ServerConfigPath())); err == nil && sc.InstalledVersion != "" {
				gs.InstalledVersion = sc.InstalledVersion
			} else if m, ok, _ := patch.LoadManifest(filepath.Join(gs.InstallDir, spec.ManifestPath())); ok && m.Version != "" {
				gs.InstalledVersion = m.Version
			}
		}
		cfg.Games[id] = gs
	}
	if cfgDirty {
		_ = saveHubConfig(h.cfgPath, cfg)
	}
	return cfg, dupsByID
}

func (h *hubServer) getConfigSnapshot() HubConfig {
	cfg, _ := h.getConfigSnapshotWithDuplicates()
	return cfg
}

func (h *hubServer) updateGameState(gameID, installDir, version string) {
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	cfg := loadHubConfig(h.cfgPath, h.exeDir)
	gs := cfg.Games[gameID]
	if strings.TrimSpace(installDir) != "" {
		gs.InstallDir = strings.TrimSpace(installDir)
		if norm, ok := normalizeGameDir(gs.InstallDir, gameID); ok {
			gs.InstallDir = norm
		}
	}
	if strings.TrimSpace(version) != "" {
		gs.InstalledVersion = version
	}
	cfg.Games[gameID] = gs
	h.dirCache = map[string]cachedGameDir{}
	_ = saveHubConfig(h.cfgPath, cfg)
}

func (h *hubServer) handleState(w http.ResponseWriter, r *http.Request) {
	h.touchHeartbeat(true)
	cfg, dupsByID := h.getConfigSnapshotWithDuplicates()
	type gameView struct {
		Spec             gamespec.Spec    `json:"spec"`
		InstallDir       string           `json:"installDir"`
		Installed        bool             `json:"installed"`
		InstalledVersion string           `json:"installedVersion"`
		HasSaves         bool             `json:"hasSaves"`
		HasManifest      bool             `json:"hasManifest"`
		ManifestVersion  string           `json:"manifestVersion"`
		ManifestFiles    int              `json:"manifestFiles"`
		JoinIP           string           `json:"joinIp,omitempty"`
		DuplicateDirs    []string         `json:"duplicateDirs,omitempty"`
		Backup           ops.BackupStatus `json:"backup"`
	}
	games := map[string]gameView{}
	for _, id := range gamespec.GameIDs() {
		spec := gamespec.Detect("", id)
		gs := cfg.Games[id]
		installed := isGameInstalled(gs.InstallDir, id)
		hasSaves := ops.HasSavedProgress(gs.InstallDir, spec)
		m, hasM, _ := patch.LoadManifest(filepath.Join(gs.InstallDir, spec.ManifestPath()))
		joinIP := ""
		if id == "pgr2" && installed {
			joinIP = ops.ReadPGR2JoinIP(gs.InstallDir)
		}
		games[id] = gameView{
			Spec:             spec,
			InstallDir:       gs.InstallDir,
			Installed:        installed,
			InstalledVersion: gs.InstalledVersion,
			HasSaves:         hasSaves,
			HasManifest:      hasM,
			ManifestVersion:  m.Version,
			ManifestFiles:    len(m.Files),
			JoinIP:           joinIP,
			DuplicateDirs:    dupsByID[id],
			Backup:           ops.GetBackupStatus(id, gs.InstallDir, h.backupDir),
		}
	}

	state := map[string]any{
		"appMode":         h.mode,
		"hubVersion":      hubVersion,
		"hubNotes":        hubPatchNotes,
		"serverConnected": cfg.ServerURL != "",
		"hostName":        cfg.HostName,
		"gamesRoot":       cfg.GamesRoot,
		"gears3JoinIp":    cfg.Gears3JoinIP,
		"hasVCRedist":     win32.HasVCRedistX64(),
		"ipHints":         ops.LocalIPv4Hints(),
		"games":           games,
	}
	if h.isAdmin() {
		state["serverUrl"] = cfg.ServerURL
	}
	writeJSON(w, http.StatusOK, state)
}

func (h *hubServer) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ServerURL string            `json:"serverUrl"`
		HostName  string            `json:"hostName"`
		GamesRoot *string           `json:"gamesRoot"`
		Dirs      map[string]string `json:"dirs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	h.cfgMu.Lock()
	cfg := loadHubConfig(h.cfgPath, h.exeDir)
	if h.isAdmin() && (req.ServerURL != "" || (req.Dirs == nil && req.GamesRoot == nil)) {
		cfg.ServerURL = netclient.NormalizeServerURL(req.ServerURL)
	}
	if req.HostName != "" {
		cfg.HostName = strings.TrimSpace(req.HostName)
	}
	if req.GamesRoot != nil {
		cfg.GamesRoot = strings.TrimSpace(*req.GamesRoot)
	}
	for k, dir := range req.Dirs {
		if gamespec.IsValidID(k) {
			gs := cfg.Games[k]
			trimmed := strings.TrimSpace(dir)
			if trimmed != "" {
				if norm, ok := normalizeGameDir(trimmed, k); ok {
					trimmed = norm
				}
				gs.InstallDir = trimmed
			}
			cfg.Games[k] = gs
		}
	}
	h.dirCache = map[string]cachedGameDir{}
	err := saveHubConfig(h.cfgPath, cfg)
	h.cfgMu.Unlock()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (h *hubServer) handleCatalog(w http.ResponseWriter, r *http.Request) {
	cfg := h.getConfigSnapshot()
	srvURL := netclient.NormalizeServerURL(r.URL.Query().Get("serverUrl"))
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	if srvURL == "" {
		writeErr(w, http.StatusBadRequest, "Configura primero la URL de tu servidor Oracle")
		return
	}
	out := map[string]any{"serverUrl": srvURL}
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		firstErr error
		anyOK    bool
	)
	for _, id := range gamespec.GameIDs() {
		wg.Add(1)
		go func(gameID string) {
			defer wg.Done()
			res, err := netclient.CheckLatest(srvURL, gameID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			anyOK = true
			out[gameID] = res
		}(id)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		res, err := netclient.CheckLatest(srvURL, gameHubID)
		if err != nil {
			return
		}
		mu.Lock()
		anyOK = true
		out[gameHubID] = res
		mu.Unlock()
	}()
	wg.Wait()
	if !anyOK && firstErr != nil {
		writeErr(w, http.StatusBadGateway, firstErr.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *hubServer) handleProgress(w http.ResponseWriter, r *http.Request) {
	h.touchHeartbeat(true)
	writeJSON(w, http.StatusOK, h.prog.Snapshot())
}

func (h *hubServer) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	p, err := win32.PickFolder("Selecciona la carpeta donde instalar o buscar el juego")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": p})
}

func (h *hubServer) handlePickOpenZip(w http.ResponseWriter, r *http.Request) {
	p, err := win32.PickOpenZip(h.exeDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": p})
}

func (h *hubServer) startOperation(fn func()) bool {
	return h.startOperationWithPhase("Preparando operación...", fn)
}

func (h *hubServer) activeOpCtx() context.Context {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	if h.opCtx != nil {
		return h.opCtx
	}
	return context.Background()
}

func (h *hubServer) handleCancelOp(w http.ResponseWriter, r *http.Request) {
	h.opMu.Lock()
	cancel := h.opCancel
	h.opMu.Unlock()
	if cancel != nil {
		h.prog.SetPhase("Cancelando...")
		cancel()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "cancelled": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "cancelled": false})
}

func (h *hubServer) startOperationWithPhase(initialPhase string, fn func()) bool {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	if h.prog.Snapshot().Running {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.opCtx = ctx
	h.opCancel = cancel
	// Mark Running synchronously before returning 202 so immediate UI polls never abort early.
	h.prog.Start(initialPhase, 0, 0)
	go func() {
		defer func() {
			cancel()
			h.opMu.Lock()
			h.opCtx = nil
			h.opCancel = nil
			h.opMu.Unlock()
		}()
		fn()
	}()
	return true
}

// resolveCloudInstallDir ensures every cloud-downloaded game lands inside its own subfolder under gamesRoot.
func resolveCloudInstallDir(gamesRoot, requestedDir, existingDir string, spec gamespec.Spec) string {
	root := strings.TrimSpace(gamesRoot)
	req := strings.TrimSpace(requestedDir)
	top := spec.TopFolder()
	if req != "" {
		cleanReq := filepath.Clean(req)
		if root != "" && strings.EqualFold(cleanReq, filepath.Clean(root)) {
			return filepath.Join(root, top)
		}
		if strings.EqualFold(filepath.Base(cleanReq), top) {
			return cleanReq
		}
		return filepath.Join(cleanReq, top)
	}
	if root != "" {
		return filepath.Join(root, top)
	}
	return strings.TrimSpace(existingDir)
}

func stagingDownloadZipPath(dstDir, fileName string) string {
	safeName := filepath.Base(strings.TrimSpace(fileName))
	if safeName == "" || safeName == "." {
		safeName = fmt.Sprintf("gamehub_pkg_%d.zip", time.Now().UnixNano())
	}
	if strings.TrimSpace(dstDir) != "" {
		parent := filepath.Dir(filepath.Clean(dstDir))
		if err := os.MkdirAll(parent, 0o755); err == nil {
			probe := filepath.Join(parent, fmt.Sprintf(".gh_write_probe_%d", time.Now().UnixNano()))
			if f, err := os.Create(probe); err == nil {
				_ = f.Close()
				_ = os.Remove(probe)
				return filepath.Join(parent, ".gh_dl_"+safeName)
			}
		}
	}
	return filepath.Join(os.TempDir(), safeName)
}

func (h *hubServer) handleInstallRemote(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GameID          string `json:"gameId"`
		ServerURL       string `json:"serverUrl"`
		DstDir          string `json:"dstDir"`
		CreateShortcuts bool   `json:"createShortcuts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if !gamespec.IsValidID(req.GameID) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	srvURL := netclient.NormalizeServerURL(req.ServerURL)
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	if srvURL == "" {
		writeErr(w, http.StatusBadRequest, "Falta la URL de tu servidor")
		return
	}
	spec := gamespec.Detect("", req.GameID)
	dstDir := resolveCloudInstallDir(cfg.GamesRoot, strings.TrimSpace(req.DstDir), cfg.Games[req.GameID].InstallDir, spec)
	if dstDir == "" {
		writeErr(w, http.StatusBadRequest, "Elige primero la carpeta común de descargas")
		return
	}
	// Persist chosen GamesRoot automatically when missing so future downloads use the exact same folder.
	if cfg.GamesRoot == "" && strings.TrimSpace(req.DstDir) != "" {
		rootCandidate := filepath.Dir(dstDir)
		if rootCandidate != "" && rootCandidate != dstDir {
			h.cfgMu.Lock()
			updated := loadHubConfig(h.cfgPath, h.exeDir)
			if updated.GamesRoot == "" {
				updated.GamesRoot = rootCandidate
				_ = saveHubConfig(h.cfgPath, updated)
			}
			h.cfgMu.Unlock()
		}
	}

	if !h.startOperationWithPhase("Conectando con servidor...", func() {
		cat, err := netclient.CheckLatest(srvURL, req.GameID)
		if err != nil {
			h.prog.Finish("", "", err)
			return
		}
		if cat.Base == nil || cat.BaseDownloadPath == "" {
			h.prog.Finish("", "", errors.New("este juego aún no tiene paquete base completo subido en el servidor"))
			return
		}
		baseURL := netclient.ResolveDownloadURL(srvURL, cat.BaseDownloadPath)
		tmpBase := stagingDownloadZipPath(dstDir, cat.Base.FileName)
		defer os.Remove(tmpBase)
		if err := netclient.DownloadFileVerifiedCtx(h.activeOpCtx(), baseURL, tmpBase, cat.Base.SHA256, cat.Base.SizeBytes, h.prog); err != nil {
			h.prog.Finish("", "", err)
			return
		}
		hasPatch := cat.Latest != nil && cat.DownloadPath != "" && cat.Latest.Version != cat.Base.Version
		_, _ = ops.BackupGameProgress(req.GameID, dstDir, h.backupDir)
		if _, err := patch.ApplyZipWithOptions(dstDir, tmpBase, spec, patch.ZipApplyOptions{
			CreateShortcuts: req.CreateShortcuts,
			SkipProtected:   true,
			DeferFinish:     hasPatch,
		}, h.prog); err != nil {
			return
		}
		installedVer := cat.Base.Version

		// If newer patch(es) exist above base, pull one combined general update from the server when multiple exist.
		if hasPatch {
			patchURL := netclient.ResolveDownloadURL(srvURL, cat.DownloadPath)
			wantSHA := cat.Latest.SHA256
			wantSize := cat.Latest.SizeBytes
			patchFile := cat.Latest.FileName
			if req.GameID != "gamehub" && cat.BundlePath != "" {
				patchURL = netclient.ResolveDownloadURL(srvURL, cat.BundlePath+"?from="+cat.Base.Version)
				wantSHA = ""
				wantSize = 0
				patchFile = fmt.Sprintf("%s_general_%s.zip", req.GameID, cat.Latest.Version)
			}
			tmpPatch := filepath.Join(os.TempDir(), patchFile)
			defer os.Remove(tmpPatch)
			if err := netclient.DownloadFileVerifiedCtx(h.activeOpCtx(), patchURL, tmpPatch, wantSHA, wantSize, h.prog); err != nil {
				h.prog.Finish("", "", err)
				return
			}
			if _, err := patch.ApplyZipWithOptions(dstDir, tmpPatch, spec, patch.ZipApplyOptions{
				CreateShortcuts: false,
				DeferFinish:     true,
			}, h.prog); err != nil {
				return
			}
			installedVer = cat.Latest.Version
		}

		h.updateGameState(req.GameID, dstDir, installedVer)
		h.prog.Finish(fmt.Sprintf("%s instalado limpio en %s (v%s).", spec.Title, dstDir, installedVer), dstDir, nil)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (h *hubServer) handleInstallURL(w http.ResponseWriter, r *http.Request) {
	if !h.isAdmin() {
		writeErr(w, http.StatusForbidden, "Disponible solo en Kuribox Admin")
		return
	}
	var req struct {
		GameID          string `json:"gameId"`
		DstDir          string `json:"dstDir"`
		DownloadURL     string `json:"downloadUrl"`
		CreateShortcuts bool   `json:"createShortcuts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if !gamespec.IsValidID(req.GameID) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	rawURL := netclient.NormalizeExternalDownloadURL(req.DownloadURL)
	low := strings.ToLower(rawURL)
	if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
		writeErr(w, http.StatusBadRequest, "Indica un enlace válido de Google Drive o HTTPS")
		return
	}
	cfg := h.getConfigSnapshot()
	spec := gamespec.Detect("", req.GameID)
	dstDir := resolveCloudInstallDir(cfg.GamesRoot, strings.TrimSpace(req.DstDir), cfg.Games[req.GameID].InstallDir, spec)
	if dstDir == "" {
		writeErr(w, http.StatusBadRequest, "Elige primero la carpeta común de descargas")
		return
	}
	// Persist chosen GamesRoot automatically when missing so future downloads use the exact same folder.
	if cfg.GamesRoot == "" && strings.TrimSpace(req.DstDir) != "" {
		rootCandidate := filepath.Dir(dstDir)
		if rootCandidate != "" && rootCandidate != dstDir {
			h.cfgMu.Lock()
			updated := loadHubConfig(h.cfgPath, h.exeDir)
			if updated.GamesRoot == "" {
				updated.GamesRoot = rootCandidate
				_ = saveHubConfig(h.cfgPath, updated)
			}
			h.cfgMu.Unlock()
		}
	}

	if !h.startOperationWithPhase("Preparando descarga...", func() {
		tmpZip := stagingDownloadZipPath(dstDir, fmt.Sprintf("%s_drive_download.zip", req.GameID))
		defer os.Remove(tmpZip)
		if err := netclient.DownloadFileVerifiedCtx(h.activeOpCtx(), rawURL, tmpZip, "", 0, h.prog); err != nil {
			h.prog.Finish("", "", err)
			return
		}
		_, _ = ops.BackupGameProgress(req.GameID, dstDir, h.backupDir)
		meta, err := patch.ApplyBaseZip(dstDir, tmpZip, spec, req.CreateShortcuts, h.prog)
		if err != nil {
			return
		}
		ver := meta.Version
		if ver == "" {
			ver = "1.0.0"
		}
		h.updateGameState(req.GameID, dstDir, ver)
		h.prog.Finish(fmt.Sprintf("%s instalado desde enlace directo en %s.", spec.Title, dstDir), dstDir, nil)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (h *hubServer) handleInstallLocal(w http.ResponseWriter, r *http.Request) {
	if !h.isAdmin() {
		writeErr(w, http.StatusForbidden, "Disponible solo en Kuribox Admin")
		return
	}
	var req struct {
		GameID          string `json:"gameId"`
		DstDir          string `json:"dstDir"`
		ZipPath         string `json:"zipPath"`
		CreateShortcuts bool   `json:"createShortcuts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if !gamespec.IsValidID(req.GameID) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	dstDir := strings.TrimSpace(req.DstDir)
	if dstDir == "" {
		dstDir = cfg.Games[req.GameID].InstallDir
	}
	zipPath := strings.TrimSpace(req.ZipPath)
	if zipPath == "" {
		writeErr(w, http.StatusBadRequest, "Elige un archivo .zip")
		return
	}
	spec := gamespec.Detect("", req.GameID)
	if !h.startOperation(func() {
		_, _ = ops.BackupGameProgress(req.GameID, dstDir, h.backupDir)
		meta, err := patch.ApplyBaseZip(dstDir, zipPath, spec, req.CreateShortcuts, h.prog)
		if err != nil {
			return
		}
		ver := meta.Version
		if ver == "" {
			ver = "1.0.0"
		}
		h.updateGameState(req.GameID, dstDir, ver)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (h *hubServer) handleUpdateRemote(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GameID          string `json:"gameId"`
		ServerURL       string `json:"serverUrl"`
		CreateShortcuts bool   `json:"createShortcuts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if !gamespec.IsValidID(req.GameID) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	srvURL := netclient.NormalizeServerURL(req.ServerURL)
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	gs := cfg.Games[req.GameID]
	if !isGameInstalled(gs.InstallDir, req.GameID) {
		writeErr(w, http.StatusBadRequest, "Este juego aún no está instalado")
		return
	}
	spec := gamespec.Detect("", req.GameID)

	if !h.startOperationWithPhase("Buscando actualización...", func() {
		cat, err := netclient.CheckLatest(srvURL, req.GameID)
		if err != nil {
			h.prog.Finish("", "", err)
			return
		}
		if cat.Latest == nil || cat.DownloadPath == "" {
			h.prog.Finish("No hay actualizaciones publicadas todavía.", gs.InstallDir, nil)
			return
		}
		patchURL := netclient.ResolveDownloadURL(srvURL, cat.DownloadPath)
		wantSHA := cat.Latest.SHA256
		wantSize := cat.Latest.SizeBytes
		patchFile := cat.Latest.FileName
		if req.GameID != "gamehub" && cat.BundlePath != "" {
			fromVer := strings.TrimSpace(gs.InstalledVersion)
			patchURL = netclient.ResolveDownloadURL(srvURL, cat.BundlePath+"?from="+fromVer)
			wantSHA = ""
			wantSize = 0
			patchFile = fmt.Sprintf("%s_general_%s.zip", req.GameID, cat.Latest.Version)
		}
		tmpZip := filepath.Join(os.TempDir(), patchFile)
		defer os.Remove(tmpZip)
		if err := netclient.DownloadFileVerifiedCtx(h.activeOpCtx(), patchURL, tmpZip, wantSHA, wantSize, h.prog); err != nil {
			h.prog.Finish("", "", err)
			return
		}
		_, _ = ops.BackupGameProgress(req.GameID, gs.InstallDir, h.backupDir)
		// Never recreate desktop shortcuts on updates.
		if _, err := patch.ApplyPatchZip(gs.InstallDir, tmpZip, spec, false, h.prog); err != nil {
			return
		}
		h.updateGameState(req.GameID, gs.InstallDir, cat.Latest.Version)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (h *hubServer) handleUpdateLocal(w http.ResponseWriter, r *http.Request) {
	if !h.isAdmin() {
		writeErr(w, http.StatusForbidden, "Disponible solo en Kuribox Admin")
		return
	}
	var req struct {
		GameID          string `json:"gameId"`
		ZipPath         string `json:"zipPath"`
		CreateShortcuts bool   `json:"createShortcuts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if !gamespec.IsValidID(req.GameID) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	gs := cfg.Games[req.GameID]
	if !isGameInstalled(gs.InstallDir, req.GameID) {
		writeErr(w, http.StatusBadRequest, "Este juego aún no está instalado")
		return
	}
	spec := gamespec.Detect("", req.GameID)
	if !h.startOperation(func() {
		_, _ = ops.BackupGameProgress(req.GameID, gs.InstallDir, h.backupDir)
		// Never recreate desktop shortcuts on updates.
		meta, err := patch.ApplyPatchZip(gs.InstallDir, req.ZipPath, spec, false, h.prog)
		if err != nil {
			return
		}
		if meta.Version != "" {
			h.updateGameState(req.GameID, gs.InstallDir, meta.Version)
		}
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func gameProcessExe(gameID string) string {
	switch strings.ToLower(strings.TrimSpace(gameID)) {
	case "hulk":
		return "HulkRecompiled.exe"
	case "skylanders", "giants":
		return "giantsrecompiled.exe"
	case "gears3", "gow3":
		return "gow3.exe"
	default:
		return "PGR2.exe"
	}
}

func (h *hubServer) handleLaunch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GameID string `json:"gameId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.GameID))
	if !gamespec.IsValidID(id) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	installDir := cfg.Games[id].InstallDir
	procExe := gameProcessExe(id)
	alreadyRunning := win32.IsProcessRunning(procExe)
	if alreadyRunning {
		_ = win32.FocusProcessWindow(procExe)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alreadyRunning": true})
		return
	}
	h.syncCloudSaveBeforeLaunch(id, installDir)
	_ = ops.EnsureProgressSafe(id, installDir, h.backupDir)
	if err := ops.LaunchGameDirect(installDir, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	ops.StartPostExitBackupWatcherWithHook(id, procExe, installDir, h.backupDir, func() {
		h.syncCloudSaveAfterExit(id, installDir)
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alreadyRunning": false})
}

func (h *hubServer) handleGraphicsProfile(w http.ResponseWriter, r *http.Request) {
	type gpuProfileDoc struct {
		Mode             string `json:"mode"`
		Profile          string `json:"profile"`
		MaxFPS           int    `json:"max_fps"`
		Backend          string `json:"backend"`
		GPUSignature     string `json:"gpu_signature,omitempty"`
		GPUName          string `json:"gpu_name,omitempty"`
		DedicatedVRAMMiB uint64 `json:"dedicated_vram_mib,omitempty"`
		RAMMiB           uint64 `json:"ram_mib,omitempty"`
		UpdatedAt        string `json:"updated_at,omitempty"`
	}
	normalizeMaxFPS := func(v int) int {
		switch v {
		case 30, 60, 120:
			return v
		default:
			return 0
		}
	}
	normalizeMode := func(m string) string {
		if strings.EqualFold(strings.TrimSpace(m), "manual") {
			return "manual"
		}
		return "auto"
	}
	normalizeProf := func(p string) string {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "lite", "low":
			return "lite"
		case "balanced", "medium":
			return "balanced"
		case "ultra", "high":
			return "ultra"
		default:
			return "lite"
		}
	}

	if r.Method == http.MethodGet {
		id := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("gameId")))
		cfg := h.getConfigSnapshot()
		dir := cfg.Games[id].InstallDir
		profPath := filepath.Join(dir, "logs", "gpu_profile.json")
		doc := gpuProfileDoc{Mode: "auto", Profile: "lite", Backend: "d3d12"}
		if raw, err := os.ReadFile(profPath); err == nil {
			_ = json.Unmarshal(raw, &doc)
		}
		doc.Mode = normalizeMode(doc.Mode)
		doc.Profile = normalizeProf(doc.Profile)
		doc.MaxFPS = normalizeMaxFPS(doc.MaxFPS)
		writeJSON(w, http.StatusOK, doc)
		return
	}

	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		GameID  string `json:"gameId"`
		Mode    string `json:"mode"`
		Profile string `json:"profile"`
		MaxFPS  *int   `json:"max_fps"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.GameID))
	if !gamespec.IsValidID(id) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	dir := cfg.Games[id].InstallDir
	if strings.TrimSpace(dir) == "" {
		writeErr(w, http.StatusBadRequest, "Instala o ubica primero el juego")
		return
	}
	logsDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	profPath := filepath.Join(logsDir, "gpu_profile.json")
	doc := gpuProfileDoc{Mode: "auto", Profile: "lite", Backend: "d3d12"}
	if raw, err := os.ReadFile(profPath); err == nil {
		_ = json.Unmarshal(raw, &doc)
	}
	doc.Mode = normalizeMode(req.Mode)
	if doc.Mode == "manual" {
		doc.Profile = normalizeProf(req.Profile)
	}
	if req.MaxFPS != nil {
		doc.MaxFPS = normalizeMaxFPS(*req.MaxFPS)
	} else {
		doc.MaxFPS = normalizeMaxFPS(doc.MaxFPS)
	}
	doc.UpdatedAt = time.Now().Format(time.RFC3339)
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(profPath, append(encoded, '\n'), 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (h *hubServer) handleBackupProgress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GameID string `json:"gameId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.GameID))
	if !gamespec.IsValidID(id) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	st, err := ops.BackupGameProgress(id, cfg.Games[id].InstallDir, h.backupDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (h *hubServer) handleRestoreProgress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GameID string `json:"gameId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.GameID))
	if !gamespec.IsValidID(id) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	meta, err := ops.RestoreGameProgress(id, cfg.Games[id].InstallDir, h.backupDir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

func (h *hubServer) handleOpenTarget(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target string `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if err := win32.OpenTarget(strings.TrimSpace(req.Target)); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *hubServer) handleOpenVCRedist(w http.ResponseWriter, r *http.Request) {
	if err := win32.OpenTarget(vcRedistURL); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *hubServer) handleListRooms(w http.ResponseWriter, r *http.Request) {
	cfg := h.getConfigSnapshot()
	srvURL := netclient.NormalizeServerURL(r.URL.Query().Get("serverUrl"))
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	gameFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("game")))
	rooms, err := netclient.ListRooms(srvURL, gameFilter)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"rooms":        rooms,
		"joinIp":       ops.ReadPGR2JoinIP(cfg.Games["pgr2"].InstallDir),
		"gears3JoinIp": cfg.Gears3JoinIP,
	})
}

func (h *hubServer) handlePublishRoom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ServerURL  string `json:"serverUrl"`
		GameID     string `json:"gameId"`
		HostName   string `json:"hostName"`
		JoinIP     string `json:"joinIp"`
		CityOrMode string `json:"cityOrMode"`
		Players    string `json:"players"`
		Heartbeat  bool   `json:"heartbeat"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	gameID := strings.ToLower(strings.TrimSpace(req.GameID))
	if gameID == "" || gameID == "all" {
		gameID = "pgr2"
	}
	cfg := h.getConfigSnapshot()
	srvURL := netclient.NormalizeServerURL(req.ServerURL)
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	h.roomMu.Lock()
	rID, rSec := "", ""
	if req.Heartbeat {
		rID, rSec = h.activeRoomID, h.activeRoomSec
	}
	h.roomMu.Unlock()

	rm, sec, err := netclient.UpsertRoom(srvURL, rID, rSec, gameID, req.HostName, req.JoinIP, req.CityOrMode, req.Players, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	h.roomMu.Lock()
	h.activeRoomID = rm.ID
	h.activeRoomSec = sec
	h.activeServer = srvURL
	h.roomMu.Unlock()

	if !req.Heartbeat {
		if gameID == "pgr2" {
			if pgrDir := cfg.Games["pgr2"].InstallDir; isGameInstalled(pgrDir, "pgr2") {
				_ = ops.SetPGR2JoinIP(pgrDir, "")
			}
		} else if gameID == "gears3" {
			h.setGears3JoinIP("")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"room": rm})
}

func (h *hubServer) setGears3JoinIP(ip string) {
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	cfg := loadHubConfig(h.cfgPath, h.exeDir)
	cfg.Gears3JoinIP = strings.TrimSpace(ip)
	_ = saveHubConfig(h.cfgPath, cfg)
}

func (h *hubServer) handleCloseRoom(w http.ResponseWriter, r *http.Request) {
	h.roomMu.Lock()
	rID, rSec, rSrv := h.activeRoomID, h.activeRoomSec, h.activeServer
	h.activeRoomID = ""
	h.activeRoomSec = ""
	h.roomMu.Unlock()
	if rID != "" && rSrv != "" {
		_ = netclient.CloseRoom(rSrv, rID, rSec)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *hubServer) handleJoinRoom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GameID string `json:"gameId"`
		JoinIP string `json:"joinIp"`
		Launch bool   `json:"launch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	gameID := strings.ToLower(strings.TrimSpace(req.GameID))
	if gameID == "" {
		gameID = "pgr2"
	}
	cfg := h.getConfigSnapshot()
	if gameID == "gears3" {
		g3Dir := cfg.Games["gears3"].InstallDir
		if !isGameInstalled(g3Dir, "gears3") {
			writeErr(w, http.StatusBadRequest, "Instala primero Gears of War 3 para unirte a una sala")
			return
		}
		h.setGears3JoinIP(req.JoinIP)
		if req.Launch {
			if err := ops.LaunchGears3Direct(g3Dir); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gameId": "gears3", "joinIp": req.JoinIP})
		return
	}
	pgrDir := cfg.Games["pgr2"].InstallDir
	if !isGameInstalled(pgrDir, "pgr2") {
		writeErr(w, http.StatusBadRequest, "Instala primero Project Gotham Racing 2 para unirte a una sala")
		return
	}
	if err := ops.SetPGR2JoinIP(pgrDir, req.JoinIP); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Launch {
		if err := ops.LaunchPGR2Direct(pgrDir); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gameId": "pgr2", "joinIp": req.JoinIP})
}

func (h *hubServer) handleClearJoinIP(w http.ResponseWriter, r *http.Request) {
	cfg := h.getConfigSnapshot()
	if pgrDir := cfg.Games["pgr2"].InstallDir; isGameInstalled(pgrDir, "pgr2") {
		_ = ops.SetPGR2JoinIP(pgrDir, "")
	}
	h.setGears3JoinIP("")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *hubServer) pgr2InstallDir() (string, bool) {
	cfg := h.getConfigSnapshot()
	dir := cfg.Games["pgr2"].InstallDir
	return dir, isGameInstalled(dir, "pgr2")
}

func (h *hubServer) handleListPlates(w http.ResponseWriter, r *http.Request) {
	pgrDir, installed := h.pgr2InstallDir()
	if !installed {
		writeJSON(w, http.StatusOK, map[string]any{
			"installed": false,
			"gameDir":   pgrDir,
			"plates":    plates.Catalog,
			"profiles":  []plates.ProfilePlateView{},
		})
		return
	}
	list, err := plates.InspectPlates(pgrDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	profiles, _ := plates.ListProfilePlates(pgrDir)
	if profiles == nil {
		profiles = []plates.ProfilePlateView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"installed": true,
		"gameDir":   pgrDir,
		"plates":    list,
		"profiles":  profiles,
	})
}

func (h *hubServer) handlePlateImage(w http.ResponseWriter, r *http.Request) {
	pgrDir, installed := h.pgr2InstallDir()
	if !installed {
		http.NotFound(w, r)
		return
	}
	plateID := r.URL.Query().Get("id")
	fromBackup := r.URL.Query().Get("source") == "original"
	pngBytes, err := plates.DecodePlatePNG(pgrDir, plateID, fromBackup, true)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(pngBytes)
}

func (h *hubServer) handlePickPlateImage(w http.ResponseWriter, r *http.Request) {
	p, err := win32.PickOpenImage(h.exeDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": p})
}

func decodeBase64Payload(s string) ([]byte, error) {
	trimmed := strings.TrimSpace(s)
	if idx := strings.Index(trimmed, ","); idx >= 0 && strings.HasPrefix(trimmed[:idx], "data:") {
		trimmed = trimmed[idx+1:]
	}
	if trimmed == "" {
		return nil, errors.New("imagen vacía")
	}
	return base64.StdEncoding.DecodeString(trimmed)
}

func (h *hubServer) handleApplyPlate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlateID     string `json:"plateId"`
		ImageBase64 string `json:"imageBase64"`
		ImagePath   string `json:"imagePath"`
		FitMode     string `json:"fitMode"`
		BgColor     string `json:"bgColor"`
		TextColor   string `json:"textColor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 25<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON o imagen demasiado grande (máximo 25 MB)")
		return
	}
	pgrDir, installed := h.pgr2InstallDir()
	if !installed {
		writeErr(w, http.StatusBadRequest, "Instala primero Project Gotham Racing 2 para editar placas")
		return
	}

	var imgBytes []byte
	var err error
	if strings.TrimSpace(req.ImageBase64) != "" {
		imgBytes, err = decodeBase64Payload(req.ImageBase64)
	} else if strings.TrimSpace(req.ImagePath) != "" {
		imgBytes, err = os.ReadFile(strings.TrimSpace(req.ImagePath))
	} else {
		err = errors.New("elige una imagen primero")
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := plates.ApplyCustomPlate(pgrDir, req.PlateID, imgBytes, req.FitMode, req.BgColor, req.TextColor); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	list, err := plates.InspectPlates(pgrDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "plates": list})
}

func (h *hubServer) handleUpdatePlateStyle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProfileID string `json:"profileId"`
		PlateID   string `json:"plateId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	pgrDir, installed := h.pgr2InstallDir()
	if !installed {
		writeErr(w, http.StatusBadRequest, "Instala primero Project Gotham Racing 2")
		return
	}
	if err := plates.UpdateProfilePlateStyle(pgrDir, req.ProfileID, req.PlateID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	profiles, err := plates.ListProfilePlates(pgrDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profiles": profiles})
}

func (h *hubServer) handleUpdatePlateText(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProfileID string `json:"profileId"`
		PlateText string `json:"plateText"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	pgrDir, installed := h.pgr2InstallDir()
	if !installed {
		writeErr(w, http.StatusBadRequest, "Instala primero Project Gotham Racing 2")
		return
	}
	if err := plates.UpdateProfilePlateText(pgrDir, req.ProfileID, req.PlateText); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	profiles, err := plates.ListProfilePlates(pgrDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profiles": profiles})
}

func (h *hubServer) handleRestorePlate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlateID string `json:"plateId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	pgrDir, installed := h.pgr2InstallDir()
	if !installed {
		writeErr(w, http.StatusBadRequest, "Instala primero Project Gotham Racing 2")
		return
	}
	if err := plates.RestorePlate(pgrDir, req.PlateID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	list, err := plates.InspectPlates(pgrDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "plates": list})
}

func (h *hubServer) handleSaveBaseline(w http.ResponseWriter, r *http.Request) {
	if !h.isAdmin() {
		writeErr(w, http.StatusForbidden, "Disponible solo en Kuribox Admin")
		return
	}
	var req struct {
		GameID       string `json:"gameId"`
		Version      string `json:"version"`
		IncludeMusic bool   `json:"includeMusic"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if !gamespec.IsValidID(req.GameID) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	gs := cfg.Games[req.GameID]
	if !isGameInstalled(gs.InstallDir, req.GameID) {
		writeErr(w, http.StatusBadRequest, "Carpeta de juego no encontrada")
		return
	}
	ver := strings.TrimSpace(req.Version)
	if ver == "" {
		ver = "1.0.0"
	}
	spec := gamespec.Detect("", req.GameID)

	if !h.startOperation(func() {
		mPath := filepath.Join(gs.InstallDir, spec.ManifestPath())
		prev, hasPrev, _ := patch.LoadManifest(mPath)
		var prevPtr *patch.Manifest
		if hasPrev {
			prevPtr = &prev
		}
		m, err := patch.BuildManifest(gs.InstallDir, ver, spec, gamespec.Options{
			ResetProgress: true,
			IncludeMusic:  req.IncludeMusic && spec.SupportsMusicOpt,
		}, prevPtr, h.prog)
		if err != nil {
			h.prog.Finish("", "", err)
			return
		}
		if err := patch.SaveManifest(mPath, m); err != nil {
			h.prog.Finish("", "", err)
			return
		}
		h.updateGameState(req.GameID, gs.InstallDir, ver)
		h.prog.Finish(fmt.Sprintf("Punto base v%s guardado (%d archivos, sin partidas).", ver, len(m.Files)), mPath, nil)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (h *hubServer) handleAdminExportBaseZip(w http.ResponseWriter, r *http.Request) {
	if !h.isAdmin() {
		writeErr(w, http.StatusForbidden, "Disponible solo en Kuribox Admin")
		return
	}
	var req struct {
		GameID       string `json:"gameId"`
		IncludeMusic bool   `json:"includeMusic"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if !gamespec.IsValidID(req.GameID) {
		writeErr(w, http.StatusBadRequest, "Selecciona un juego válido para exportar su ZIP base")
		return
	}
	cfg := h.getConfigSnapshot()
	gs := cfg.Games[req.GameID]
	if !isGameInstalled(gs.InstallDir, req.GameID) {
		writeErr(w, http.StatusBadRequest, "El juego seleccionado no está instalado en esta PC")
		return
	}
	spec := gamespec.Detect("", req.GameID)
	outZip, err := win32.PickSaveZip(filepath.Dir(gs.InstallDir), spec.DefaultZipName)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if strings.TrimSpace(outZip) == "" {
		writeJSON(w, http.StatusOK, map[string]bool{"cancelled": true})
		return
	}
	if !strings.EqualFold(filepath.Ext(outZip), ".zip") {
		outZip += ".zip"
	}
	if !h.startOperation(func() {
		_ = ops.ExportCleanZip(gs.InstallDir, outZip, spec, gamespec.Options{
			ResetProgress: true,
			IncludeMusic:  req.IncludeMusic && spec.SupportsMusicOpt,
		}, h.prog)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "zipPath": outZip})
}

func (h *hubServer) handleAdminUpload(w http.ResponseWriter, r *http.Request) {
	if !h.isAdmin() {
		writeErr(w, http.StatusForbidden, "Disponible solo en Kuribox Admin")
		return
	}
	var req struct {
		Kind          string `json:"kind"` // "patch" or "base"
		GameID        string `json:"gameId"`
		ServerURL     string `json:"serverUrl"`
		AdminPassword string `json:"adminPassword"`
		Version       string `json:"version"`
		Notes         string `json:"notes"`
		ZipPath       string `json:"zipPath"`
		ExternalURL   string `json:"externalUrl"`
		IncludeMusic  bool   `json:"includeMusic"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	isHub := req.GameID == gameHubID
	if !isHub && !gamespec.IsValidID(req.GameID) {
		writeErr(w, http.StatusBadRequest, "Juego inválido")
		return
	}
	if isHub && req.Kind == "base" {
		writeErr(w, http.StatusBadRequest, "Kuribox solo publica actualizaciones ejecutables (elige Parche)")
		return
	}
	cfg := h.getConfigSnapshot()
	srvURL := netclient.NormalizeServerURL(req.ServerURL)
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	if srvURL == "" {
		writeErr(w, http.StatusBadRequest, "Falta la URL de tu servidor")
		return
	}
	ver := strings.TrimSpace(req.Version)
	if ver == "" {
		ver = "1.0.0"
	}
	var spec gamespec.Spec
	var gs GameState
	if !isHub {
		spec = gamespec.Detect("", req.GameID)
		gs = cfg.Games[req.GameID]
	}

	if !h.startOperation(func() {
		extURL := netclient.NormalizeExternalDownloadURL(req.ExternalURL)
		if extURL != "" {
			h.prog.Start("Verificando enlace externo (.zip)...", 1, 0)
			probe, err := netclient.ProbeDownload(extURL)
			if err != nil {
				h.prog.Finish("", "", err)
				return
			}
			if !probe.IsZip {
				h.prog.Finish("", "", errors.New("el enlace no apunta a un archivo .zip válido"))
				return
			}
			rel, err := netclient.PublishExternalRelease(srvURL, req.AdminPassword, req.Kind, req.GameID, ver, req.Notes, extURL, "", probe.SizeBytes)
			if err != nil {
				h.prog.Finish("", "", err)
				return
			}
			if !isHub {
				h.updateGameState(req.GameID, gs.InstallDir, rel.Version)
			}
			h.prog.Finish(fmt.Sprintf("Enlace publicado en el servidor v%s (%d bytes).", rel.Version, rel.SizeBytes), srvURL, nil)
			return
		}

		zipPath := strings.TrimSpace(req.ZipPath)
		cleanupTemp := false
		if zipPath == "" {
			if isHub {
				h.prog.Start("Empaquetando Kuribox v"+ver+"...", 1, 0)
				zipPath = filepath.Join(os.TempDir(), fmt.Sprintf("gamehub_release_%s.zip", ver))
				cleanupTemp = true
				if err := buildGameHubReleaseZip(h.exeDir, ver, req.Notes, zipPath); err != nil {
					h.prog.Finish("", "", err)
					return
				}
			} else {
				if !isGameInstalled(gs.InstallDir, req.GameID) {
					h.prog.Finish("", "", errors.New("elige un .zip o instala primero el juego en esta PC"))
					return
				}
				zipPath = filepath.Join(os.TempDir(), fmt.Sprintf("%s_%s_%s.zip", req.GameID, req.Kind, ver))
				cleanupTemp = true
				if req.Kind == "base" {
					if err := ops.ExportCleanZip(gs.InstallDir, zipPath, spec, gamespec.Options{
						ResetProgress: true,
						IncludeMusic:  req.IncludeMusic && spec.SupportsMusicOpt,
					}, h.prog); err != nil {
						return
					}
				} else {
					mPath := filepath.Join(gs.InstallDir, spec.ManifestPath())
					prev, ok, err := patch.LoadManifest(mPath)
					if err != nil {
						h.prog.Finish("", "", err)
						return
					}
					if !ok {
						h.prog.Finish("", "", errors.New("primero guarda un punto base o selecciona un .zip manual"))
						return
					}
					_, curr, err := patch.CreateDeltaZip(gs.InstallDir, zipPath, spec, gamespec.Options{
						ResetProgress: true,
						IncludeMusic:  req.IncludeMusic && spec.SupportsMusicOpt,
					}, prev, ver, req.Notes, h.prog)
					if err != nil {
						return
					}
					_ = patch.SaveManifest(mPath, curr)
				}
			}
		}
		if cleanupTemp {
			defer os.Remove(zipPath)
		}

		h.prog.Start("Subiendo paquete al servidor...", 1, 0)
		var rel netclient.ReleaseInfo
		var err error
		if req.Kind == "base" {
			rel, err = netclient.UploadBase(srvURL, req.AdminPassword, req.GameID, ver, req.Notes, zipPath)
		} else {
			rel, err = netclient.UploadPatch(srvURL, req.AdminPassword, req.GameID, ver, req.Notes, zipPath)
		}
		if err != nil {
			h.prog.Finish("", "", err)
			return
		}
		if !isHub {
			h.updateGameState(req.GameID, gs.InstallDir, rel.Version)
		}
		h.prog.Finish(fmt.Sprintf("Publicado en el servidor v%s (%d archivos • SHA256 OK).", rel.Version, rel.FileCount), srvURL, nil)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (h *hubServer) handleSelfUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		ServerURL string `json:"serverUrl"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	cfg := h.getConfigSnapshot()
	srvURL := cfg.ServerURL
	if h.isAdmin() {
		if norm := netclient.NormalizeServerURL(req.ServerURL); norm != "" {
			srvURL = norm
		}
	}
	if srvURL == "" {
		writeErr(w, http.StatusBadRequest, "No hay servidor configurado para actualizar Kuribox")
		return
	}
	exePath, err := os.Executable()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	if !h.startOperation(func() {
		for _, gid := range gamespec.GameIDs() {
			if gDir := cfg.Games[gid].InstallDir; isGameInstalled(gDir, gid) {
				_, _ = ops.BackupGameProgress(gid, gDir, h.backupDir)
			}
		}
		h.prog.Start("Buscando actualización de Kuribox...", 1, 0)
		cat, err := netclient.CheckLatest(srvURL, gameHubID)
		if err != nil {
			h.prog.Finish("", "", err)
			return
		}
		if cat.Latest == nil {
			h.prog.Finish("", "", errors.New("aún no hay una versión de Kuribox publicada en el servidor"))
			return
		}
		tmpZip := filepath.Join(os.TempDir(), fmt.Sprintf("gamehub_update_%d.zip", time.Now().UnixNano()))
		defer os.Remove(tmpZip)

		dlURL := netclient.ResolveDownloadURL(srvURL, cat.DownloadPath)
		h.prog.Start("Descargando Kuribox v"+cat.Latest.Version+"...", 1, cat.Latest.SizeBytes)
		if err := netclient.DownloadFileVerifiedCtx(h.activeOpCtx(), dlURL, tmpZip, cat.Latest.SHA256, cat.Latest.SizeBytes, h.prog); err != nil {
			h.prog.Finish("", "", err)
			return
		}

		h.prog.SetPhase("Instalando nueva versión...")
		stagedExe := filepath.Join(filepath.Dir(exePath), fmt.Sprintf(".%s.new.%d", filepath.Base(exePath), time.Now().UnixNano()))
		if err := extractUpdatedExeFromZip(tmpZip, stagedExe, h.mode, filepath.Base(exePath)); err != nil {
			_ = os.Remove(stagedExe)
			h.prog.Finish("", "", err)
			return
		}
		if err := replaceExecutableOnDisk(exePath, stagedExe); err != nil {
			_ = os.Remove(stagedExe)
			h.prog.Finish("", "", err)
			return
		}

		cmd := exec.Command(exePath)
		cmd.Dir = filepath.Dir(exePath)
		if err := cmd.Start(); err != nil {
			h.prog.Finish("", "", fmt.Errorf("actualizado a v%s, pero abre manualmente %s (%v)", cat.Latest.Version, filepath.Base(exePath), err))
			return
		}
		h.prog.Finish(fmt.Sprintf("Kuribox actualizado a v%s. Reiniciando...", cat.Latest.Version), exePath, nil)
		go func() {
			time.Sleep(650 * time.Millisecond)
			h.requestQuit()
		}()
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (h *hubServer) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	h.touchHeartbeat(true)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *hubServer) handleQuit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	h.requestQuit()
}

func runGUI(exeDir string) error {
	h, err := newHubServer(defaultConfigPath(), exeDir)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	url := "http://" + ln.Addr().String()
	httpSrv := &http.Server{Handler: h.handler()}
	go func() { _ = httpSrv.Serve(ln) }()

	defer func() {
		h.requestQuit()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
	}()

	winTitle := "Kuribox — Xbox Dashboard"
	if h.isAdmin() {
		winTitle = "Kuribox Admin — Centro de Control"
	}
	nativeErr := win32.RunNativeWindow(win32.NativeWindowOptions{
		Title:       winTitle,
		URL:         url,
		Width:       1220,
		Height:      800,
		MinWidth:    940,
		MinHeight:   620,
		Fullscreen:  true,
		DataDirName: "GameHub",
		OnReady: func(closeFn func()) {
			h.setCloseFunc(closeFn)
		},
	})
	if nativeErr == nil {
		return nil
	}

	// Fallback only when Edge WebView2 Runtime is unavailable on another PC.
	cmd, err := win32.OpenAppWindowSized(url, 1220, 800)
	if err != nil {
		return err
	}
	if cmd != nil {
		go func() {
			_ = cmd.Wait()
			time.Sleep(1500 * time.Millisecond)
			if !h.seenBeat.Load() {
				h.requestQuit()
			}
		}()
	}

	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-h.quitCh:
				return
			case <-ticker.C:
				if h.prog.Snapshot().Running {
					h.touchHeartbeat(false)
					continue
				}
				idle := time.Since(time.Unix(0, h.lastBeat.Load()))
				if h.seenBeat.Load() && idle > 12*time.Second {
					h.requestQuit()
					return
				}
				if !h.seenBeat.Load() && idle > 45*time.Second {
					h.requestQuit()
					return
				}
			}
		}
	}()

	<-h.quitCh
	return nil
}

func main() {
	exe, err := os.Executable()
	exeDir := "."
	if err == nil {
		exeDir = filepath.Dir(exe)
		cleanupOldExecutable(exe)
	}
	if len(os.Args) > 1 && os.Args[1] == "--fps-hud" {
		var procName, logDir, gameDir string
		for i := 2; i < len(os.Args); i++ {
			switch os.Args[i] {
			case "--proc":
				if i+1 < len(os.Args) {
					procName = os.Args[i+1]
					i++
				}
			case "--log-dir":
				if i+1 < len(os.Args) {
					logDir = os.Args[i+1]
					i++
				}
			case "--game-dir":
				if i+1 < len(os.Args) {
					gameDir = os.Args[i+1]
					i++
				}
			}
		}
		if strings.TrimSpace(procName) == "" {
			procName = "HulkRecompiled.exe"
		}
		readFPS := func(start time.Time) string {
			var fps float64
			var ok bool
			if strings.EqualFold(filepath.Base(procName), "gow3.exe") {
				fps, ok = ops.ReadLatestGears3FPS(logDir, start)
			} else {
				fps, ok = ops.ReadLatestHulkFPS(logDir, start)
			}
			return ops.FormatFPSBadgeText(fps, ok)
		}
		if strings.TrimSpace(gameDir) != "" && strings.EqualFold(filepath.Base(procName), "gow3.exe") {
			_ = win32.RunGameOverlayHUD(win32.GameOverlayOptions{
				ProcName:    procName,
				GameDir:     gameDir,
				InitialText: "FPS: --",
				ReadFPS:     readFPS,
				LauncherExe: filepath.Join(gameDir, "Gears of War 3.exe"),
				HubExe:      exe,
			})
			return
		}
		_ = win32.RunFPSOverlayHUD(procName, "FPS: --", readFPS)
		return
	}
	for _, arg := range os.Args[1:] {
		if arg == "--dry-run" {
			cfg := loadHubConfig(defaultConfigPath(), exeDir)
			pgrDir := resolveGameDir(exeDir, "pgr2", cfg.Games["pgr2"].InstallDir)
			hulkDir := resolveGameDir(exeDir, "hulk", cfg.Games["hulk"].InstallDir)
			skyDir := resolveGameDir(exeDir, "skylanders", cfg.Games["skylanders"].InstallDir)
			gow3Dir := resolveGameDir(exeDir, "gears3", cfg.Games["gears3"].InstallDir)
			fmt.Printf("App=GameHub\nVersion=%s\nMode=%s\nServerURL=%s\nHasVCRedist=%t\nPGR2Dir=%s (installed=%t)\nHulkDir=%s (installed=%t)\nSkylandersDir=%s (installed=%t)\nGears3Dir=%s (installed=%t)\n",
				hubVersion, normalizedAppMode(appMode), cfg.ServerURL, win32.HasVCRedistX64(),
				pgrDir, isGameInstalled(pgrDir, "pgr2"),
				hulkDir, isGameInstalled(hulkDir, "hulk"),
				skyDir, isGameInstalled(skyDir, "skylanders"),
				gow3Dir, isGameInstalled(gow3Dir, "gears3"))
			return
		}
	}
	if err := runGUI(exeDir); err != nil {
		win32.ShowError("Kuribox", err.Error())
		os.Exit(1)
	}
}
