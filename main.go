package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"quickinstaller/internal/gamespec"
	"quickinstaller/internal/netclient"
	"quickinstaller/internal/ops"
	"quickinstaller/internal/patch"
	"quickinstaller/internal/win32"
)

// defaultGame may be set at link time via -X main.defaultGame=pgr2 or hulk.
var defaultGame string

//go:embed web/*
var webFS embed.FS

const vcRedistURL = "https://aka.ms/vs/17/release/vc_redist.x64.exe"

type cliConfig struct {
	Mode          string // "", "dry-run", "export-zip", "install", "clean-here", "save-baseline", "create-patch", "apply-patch"
	Target        string
	Version       string
	Notes         string
	ResetProgress bool
	IncludeMusic  bool
	Shortcuts     bool
}

func parseArgs(args []string) (cliConfig, error) {
	cfg := cliConfig{
		Version:       "1.0.0",
		ResetProgress: true,
		IncludeMusic:  true,
		Shortcuts:     true,
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--dry-run":
			cfg.Mode = "dry-run"
		case arg == "--clean-here":
			cfg.Mode = "clean-here"
		case arg == "--save-baseline":
			cfg.Mode = "save-baseline"
		case arg == "--export-zip":
			if i+1 >= len(args) {
				return cfg, errors.New("--export-zip requiere ruta de archivo .zip")
			}
			i++
			cfg.Mode = "export-zip"
			cfg.Target = args[i]
		case strings.HasPrefix(arg, "--export-zip="):
			cfg.Mode = "export-zip"
			cfg.Target = strings.TrimPrefix(arg, "--export-zip=")
		case arg == "--install":
			if i+1 >= len(args) {
				return cfg, errors.New("--install requiere carpeta de destino")
			}
			i++
			cfg.Mode = "install"
			cfg.Target = args[i]
		case strings.HasPrefix(arg, "--install="):
			cfg.Mode = "install"
			cfg.Target = strings.TrimPrefix(arg, "--install=")
		case arg == "--create-patch":
			if i+1 >= len(args) {
				return cfg, errors.New("--create-patch requiere ruta del archivo .zip")
			}
			i++
			cfg.Mode = "create-patch"
			cfg.Target = args[i]
		case arg == "--apply-patch":
			if i+1 >= len(args) {
				return cfg, errors.New("--apply-patch requiere ruta del archivo .zip")
			}
			i++
			cfg.Mode = "apply-patch"
			cfg.Target = args[i]
		case arg == "--version":
			if i+1 >= len(args) {
				return cfg, errors.New("--version requiere valor")
			}
			i++
			cfg.Version = args[i]
		case arg == "--notes":
			if i+1 >= len(args) {
				return cfg, errors.New("--notes requiere texto")
			}
			i++
			cfg.Notes = args[i]
		case arg == "--keep-saves":
			cfg.ResetProgress = false
		case arg == "--no-music":
			cfg.IncludeMusic = false
		case arg == "--include-music":
			cfg.IncludeMusic = true
		case arg == "--no-shortcuts":
			cfg.Shortcuts = false
		default:
			return cfg, fmt.Errorf("opción desconocida: %s", arg)
		}
	}
	return cfg, nil
}

type server struct {
	baseDir string
	spec    gamespec.Spec
	prog    *ops.Progress
	webSub  fs.FS

	opMu     sync.Mutex
	quitOnce sync.Once
	quitCh   chan struct{}
	lastBeat atomic.Int64
	seenBeat atomic.Bool

	closeMu sync.Mutex
	closeFn func()

	roomMu         sync.Mutex
	activeRoomID   string
	activeRoomSec  string
	activeServer   string
}

func newServer(baseDir string, spec gamespec.Spec) (*server, error) {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	s := &server{
		baseDir: baseDir,
		spec:    spec,
		prog:    ops.NewProgress(),
		webSub:  sub,
		quitCh:  make(chan struct{}),
	}
	s.lastBeat.Store(time.Now().UnixNano())
	return s, nil
}

func (s *server) setCloseFunc(fn func()) {
	s.closeMu.Lock()
	s.closeFn = fn
	s.closeMu.Unlock()
}

func (s *server) requestQuit() {
	s.roomMu.Lock()
	rID, rSec, rSrv := s.activeRoomID, s.activeRoomSec, s.activeServer
	s.activeRoomID = ""
	s.roomMu.Unlock()
	if rID != "" && rSrv != "" {
		_ = netclient.CloseRoom(rSrv, rID, rSec)
	}
	s.closeMu.Lock()
	fn := s.closeFn
	s.closeMu.Unlock()
	s.quitOnce.Do(func() {
		close(s.quitCh)
	})
	if fn != nil {
		fn()
	}
}

func (s *server) touchHeartbeat(fromBrowser bool) {
	s.lastBeat.Store(time.Now().UnixNano())
	if fromBrowser {
		s.seenBeat.Store(true)
	}
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleStatic)
	mux.HandleFunc("/favicon.ico", s.handleFavicon)
	mux.HandleFunc("/api/info", s.handleInfo)
	mux.HandleFunc("/api/progress", s.handleProgress)
	mux.HandleFunc("/api/pick-zip", s.handlePickZip)
	mux.HandleFunc("/api/pick-folder", s.handlePickFolder)
	mux.HandleFunc("/api/export-zip", s.handleExportZip)
	mux.HandleFunc("/api/install", s.handleInstall)
	mux.HandleFunc("/api/clean-here", s.handleCleanHere)
	mux.HandleFunc("/api/open-folder", s.handleOpenFolder)
	mux.HandleFunc("/api/open-vcredist", s.handleOpenVCRedist)
	mux.HandleFunc("/api/launch", s.handleLaunch)
	mux.HandleFunc("/api/server-config", s.handleServerConfig)
	mux.HandleFunc("/api/patch/save-baseline", s.handleSaveBaseline)
	mux.HandleFunc("/api/patch/create-delta", s.handleCreateDelta)
	mux.HandleFunc("/api/patch/upload", s.handleUploadPatch)
	mux.HandleFunc("/api/patch/pick-open-zip", s.handlePickOpenZip)
	mux.HandleFunc("/api/patch/apply-local", s.handleApplyLocalPatch)
	mux.HandleFunc("/api/update/check", s.handleCheckUpdate)
	mux.HandleFunc("/api/update/apply-remote", s.handleApplyRemoteUpdate)
	mux.HandleFunc("/api/online/rooms", s.handleListRooms)
	mux.HandleFunc("/api/online/publish", s.handlePublishRoom)
	mux.HandleFunc("/api/online/close", s.handleCloseRoom)
	mux.HandleFunc("/api/online/join", s.handleJoinRoom)
	mux.HandleFunc("/api/online/clear-join", s.handleClearJoinIP)
	mux.HandleFunc("/api/app/heartbeat", s.handleHeartbeat)
	mux.HandleFunc("/api/app/quit", s.handleQuit)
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

func (s *server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	var contentType string
	switch filepath.Ext(name) {
	case ".html":
		contentType = "text/html; charset=utf-8"
	case ".css":
		contentType = "text/css; charset=utf-8"
	case ".js":
		contentType = "text/javascript; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.webSub, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	iconPath := filepath.Join(s.baseDir, s.spec.IconRelPath)
	data, err := os.ReadFile(iconPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/x-icon")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func parseBoolQuery(q string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "true", "1":
		return true
	case "false", "0":
		return false
	default:
		return def
	}
}

func (s *server) serverCfgFile() string {
	return filepath.Join(s.baseDir, s.spec.ServerConfigPath())
}

func (s *server) manifestFile() string {
	return filepath.Join(s.baseDir, s.spec.ManifestPath())
}

func (s *server) handleInfo(w http.ResponseWriter, r *http.Request) {
	s.touchHeartbeat(true)
	q := r.URL.Query()
	opts := gamespec.Options{
		ResetProgress:   parseBoolQuery(q.Get("resetProgress"), true),
		IncludeMusic:    parseBoolQuery(q.Get("includeMusic"), s.spec.SupportsMusicOpt),
		CreateShortcuts: parseBoolQuery(q.Get("createShortcuts"), true),
	}
	plan, err := ops.PlanCleanFiles(s.baseDir, s.spec, opts)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	hasVC := true
	if s.spec.NeedsVCRedist {
		hasVC = win32.HasVCRedistX64()
	}
	srvCfg, _ := netclient.LoadServerConfig(s.serverCfgFile())
	manifest, hasManifest, _ := patch.LoadManifest(s.manifestFile())
	joinIP := ""
	var ipHints []string
	if s.spec.ID == "pgr2" {
		joinIP = ops.ReadPGR2JoinIP(s.baseDir)
		ipHints = ops.LocalIPv4Hints()
	}
	defaultZip := filepath.Join(filepath.Dir(s.baseDir), s.spec.DefaultZipName)
	defaultPatchZip := filepath.Join(filepath.Dir(s.baseDir), fmt.Sprintf("%s_Update.zip", s.spec.ID))
	writeJSON(w, http.StatusOK, map[string]any{
		"spec":            s.spec,
		"baseDir":         s.baseDir,
		"hasSaves":        ops.HasSavedProgress(s.baseDir, s.spec),
		"hasVCRedist":     hasVC,
		"defaultZipPath":  defaultZip,
		"defaultPatchZip": defaultPatchZip,
		"planFiles":       len(plan.Files),
		"planBytes":       plan.TotalBytes,
		"serverConfig":    srvCfg,
		"hasManifest":     hasManifest,
		"manifestVersion": manifest.Version,
		"manifestFiles":   len(manifest.Files),
		"joinIp":          joinIP,
		"ipHints":         ipHints,
	})
}

func (s *server) handleProgress(w http.ResponseWriter, r *http.Request) {
	s.touchHeartbeat(true)
	writeJSON(w, http.StatusOK, s.prog.Snapshot())
}

func (s *server) handlePickZip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	p, err := win32.PickSaveZip(filepath.Dir(s.baseDir), s.spec.DefaultZipName)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": p})
}

func (s *server) handlePickOpenZip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	p, err := win32.PickOpenZip(filepath.Dir(s.baseDir))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": p})
}

func (s *server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	p, err := win32.PickFolder("Selecciona la carpeta donde instalar " + s.spec.Title)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": p})
}

func (s *server) startOperation(fn func()) bool {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.prog.Snapshot().Running {
		return false
	}
	go fn()
	return true
}

func (s *server) handleExportZip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		ZipPath string           `json:"zipPath"`
		Options gamespec.Options `json:"options"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	zipPath := strings.TrimSpace(req.ZipPath)
	if zipPath == "" {
		writeErr(w, http.StatusBadRequest, "Debes indicar la ruta del archivo ZIP")
		return
	}
	if !strings.EqualFold(filepath.Ext(zipPath), ".zip") {
		zipPath += ".zip"
	}
	if !s.startOperation(func() {
		_ = ops.ExportCleanZip(s.baseDir, zipPath, s.spec, req.Options, s.prog)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (s *server) handleInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		DstDir  string           `json:"dstDir"`
		Options gamespec.Options `json:"options"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	dstDir := strings.TrimSpace(req.DstDir)
	if dstDir == "" {
		writeErr(w, http.StatusBadRequest, "Debes elegir una carpeta de destino")
		return
	}
	if strings.EqualFold(filepath.Clean(dstDir), filepath.Clean(s.baseDir)) {
		writeErr(w, http.StatusBadRequest, "El destino es la misma carpeta actual; usa la opción 'Instalar aquí mismo'")
		return
	}
	if !s.startOperation(func() {
		_ = ops.InstallToDir(s.baseDir, dstDir, s.spec, req.Options, s.prog)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (s *server) handleCleanHere(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		Options gamespec.Options `json:"options"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if !s.startOperation(func() {
		_ = ops.CleanInPlace(s.baseDir, s.spec, req.Options, s.prog)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (s *server) handleServerConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req netclient.ServerConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	cfg, _ := netclient.LoadServerConfig(s.serverCfgFile())
	cfg.ServerURL = netclient.NormalizeServerURL(req.ServerURL)
	if strings.TrimSpace(req.HostName) != "" {
		cfg.HostName = strings.TrimSpace(req.HostName)
	}
	if err := netclient.SaveServerConfig(s.serverCfgFile(), cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *server) handleSaveBaseline(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		Version      string `json:"version"`
		IncludeMusic bool   `json:"includeMusic"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	ver := strings.TrimSpace(req.Version)
	if ver == "" {
		ver = "1.0.0"
	}
	if !s.startOperation(func() {
		prev, hasPrev, _ := patch.LoadManifest(s.manifestFile())
		var prevPtr *patch.Manifest
		if hasPrev {
			prevPtr = &prev
		}
		m, err := patch.BuildManifest(s.baseDir, ver, s.spec, gamespec.Options{
			ResetProgress: true,
			IncludeMusic:  req.IncludeMusic && s.spec.SupportsMusicOpt,
		}, prevPtr, s.prog)
		if err != nil {
			s.prog.Finish("", "", err)
			return
		}
		if err := patch.SaveManifest(s.manifestFile(), m); err != nil {
			s.prog.Finish("", "", err)
			return
		}
		cfg, _ := netclient.LoadServerConfig(s.serverCfgFile())
		cfg.InstalledVersion = ver
		_ = netclient.SaveServerConfig(s.serverCfgFile(), cfg)
		s.prog.Finish(fmt.Sprintf("Punto base v%s guardado (%d archivos indexados, sin partidas).", ver, len(m.Files)), s.manifestFile(), nil)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (s *server) handleCreateDelta(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		Version        string `json:"version"`
		Notes          string `json:"notes"`
		ZipPath        string `json:"zipPath"`
		IncludeMusic   bool   `json:"includeMusic"`
		UpdateBaseline bool   `json:"updateBaseline"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	zipPath := strings.TrimSpace(req.ZipPath)
	if zipPath == "" {
		zipPath = filepath.Join(filepath.Dir(s.baseDir), fmt.Sprintf("%s_Update_%s.zip", s.spec.ID, strings.TrimSpace(req.Version)))
	}
	if !strings.EqualFold(filepath.Ext(zipPath), ".zip") {
		zipPath += ".zip"
	}
	ver := strings.TrimSpace(req.Version)
	if ver == "" {
		writeErr(w, http.StatusBadRequest, "Indica la nueva versión (ej. 1.1.0)")
		return
	}
	if !s.startOperation(func() {
		prev, ok, err := patch.LoadManifest(s.manifestFile())
		if err != nil {
			s.prog.Finish("", "", err)
			return
		}
		if !ok {
			s.prog.Finish("", "", errors.New("primero guarda un punto base antes de generar un parche"))
			return
		}
		_, curr, err := patch.CreateDeltaZip(s.baseDir, zipPath, s.spec, gamespec.Options{
			ResetProgress: true,
			IncludeMusic:  req.IncludeMusic && s.spec.SupportsMusicOpt,
		}, prev, ver, req.Notes, s.prog)
		if err != nil {
			return
		}
		if req.UpdateBaseline {
			_ = patch.SaveManifest(s.manifestFile(), curr)
		}
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "zipPath": zipPath})
}

func (s *server) handleUploadPatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		ServerURL     string `json:"serverUrl"`
		AdminPassword string `json:"adminPassword"`
		Version       string `json:"version"`
		Notes         string `json:"notes"`
		ZipPath       string `json:"zipPath"`
		IncludeMusic  bool   `json:"includeMusic"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	cfg, _ := netclient.LoadServerConfig(s.serverCfgFile())
	srvURL := netclient.NormalizeServerURL(req.ServerURL)
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	if srvURL == "" {
		writeErr(w, http.StatusBadRequest, "Configura primero la URL de tu miniserver")
		return
	}
	ver := strings.TrimSpace(req.Version)
	if ver == "" {
		writeErr(w, http.StatusBadRequest, "Indica la versión (ej. 1.1.0)")
		return
	}

	if !s.startOperation(func() {
		zipPath := strings.TrimSpace(req.ZipPath)
		cleanupTemp := false
		if zipPath == "" {
			prev, ok, err := patch.LoadManifest(s.manifestFile())
			if err != nil {
				s.prog.Finish("", "", err)
				return
			}
			if !ok {
				s.prog.Finish("", "", errors.New("primero guarda un punto base o selecciona un .zip"))
				return
			}
			zipPath = filepath.Join(os.TempDir(), fmt.Sprintf("%s_update_%s.zip", s.spec.ID, ver))
			cleanupTemp = true
			_, curr, err := patch.CreateDeltaZip(s.baseDir, zipPath, s.spec, gamespec.Options{
				ResetProgress: true,
				IncludeMusic:  req.IncludeMusic && s.spec.SupportsMusicOpt,
			}, prev, ver, req.Notes, s.prog)
			if err != nil {
				return
			}
			_ = patch.SaveManifest(s.manifestFile(), curr)
		}
		if cleanupTemp {
			defer os.Remove(zipPath)
		}
		s.prog.Start("Subiendo actualización al miniserver...", 1, 0)
		rel, err := netclient.UploadPatch(srvURL, req.AdminPassword, s.spec.ID, ver, req.Notes, zipPath)
		if err != nil {
			s.prog.Finish("", "", err)
			return
		}
		cfg.ServerURL = srvURL
		cfg.InstalledVersion = rel.Version
		_ = netclient.SaveServerConfig(s.serverCfgFile(), cfg)
		s.prog.Finish(fmt.Sprintf("Subido al miniserver v%s (%d archivos • SHA256 OK).", rel.Version, rel.FileCount), srvURL, nil)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (s *server) handleApplyLocalPatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		ZipPath         string `json:"zipPath"`
		CreateShortcuts bool   `json:"createShortcuts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	zipPath := strings.TrimSpace(req.ZipPath)
	if zipPath == "" {
		writeErr(w, http.StatusBadRequest, "Selecciona un archivo .zip de parche")
		return
	}
	if !s.startOperation(func() {
		meta, err := patch.ApplyPatchZip(s.baseDir, zipPath, s.spec, req.CreateShortcuts, s.prog)
		if err != nil {
			return
		}
		if meta.Version != "" {
			cfg, _ := netclient.LoadServerConfig(s.serverCfgFile())
			cfg.InstalledVersion = meta.Version
			_ = netclient.SaveServerConfig(s.serverCfgFile(), cfg)
		}
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (s *server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	cfg, _ := netclient.LoadServerConfig(s.serverCfgFile())
	srvURL := netclient.NormalizeServerURL(r.URL.Query().Get("serverUrl"))
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	latest, err := netclient.CheckLatest(srvURL, s.spec.ID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"serverUrl":        srvURL,
		"installedVersion": cfg.InstalledVersion,
		"latest":           latest.Latest,
		"downloadPath":     latest.DownloadPath,
		"releases":         latest.Releases,
	})
}

func (s *server) handleApplyRemoteUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		ServerURL       string `json:"serverUrl"`
		CreateShortcuts bool   `json:"createShortcuts"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	cfg, _ := netclient.LoadServerConfig(s.serverCfgFile())
	srvURL := netclient.NormalizeServerURL(req.ServerURL)
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	if srvURL == "" {
		writeErr(w, http.StatusBadRequest, "Configura primero la URL del miniserver")
		return
	}

	if !s.startOperation(func() {
		latest, err := netclient.CheckLatest(srvURL, s.spec.ID)
		if err != nil {
			s.prog.Finish("", "", err)
			return
		}
		if latest.Latest == nil {
			s.prog.Finish("No hay actualizaciones publicadas en el servidor todavía.", s.baseDir, nil)
			return
		}
		dlURL := netclient.ResolveDownloadURL(srvURL, latest.DownloadPath)
		tmpZip := filepath.Join(os.TempDir(), latest.Latest.FileName)
		defer os.Remove(tmpZip)
		if err := netclient.DownloadFileVerified(dlURL, tmpZip, latest.Latest.SHA256, latest.Latest.SizeBytes, s.prog); err != nil {
			s.prog.Finish("", "", err)
			return
		}
		if _, err := patch.ApplyPatchZip(s.baseDir, tmpZip, s.spec, req.CreateShortcuts, s.prog); err != nil {
			return
		}
		cfg.ServerURL = srvURL
		cfg.InstalledVersion = latest.Latest.Version
		_ = netclient.SaveServerConfig(s.serverCfgFile(), cfg)
	}) {
		writeErr(w, http.StatusConflict, "Ya hay otra operación en curso")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (s *server) handleListRooms(w http.ResponseWriter, r *http.Request) {
	cfg, _ := netclient.LoadServerConfig(s.serverCfgFile())
	srvURL := netclient.NormalizeServerURL(r.URL.Query().Get("serverUrl"))
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	rooms, err := netclient.ListRooms(srvURL)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.roomMu.Lock()
	activeID := s.activeRoomID
	s.roomMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"rooms":        rooms,
		"activeRoomId": activeID,
		"joinIp":       ops.ReadPGR2JoinIP(s.baseDir),
	})
}

func (s *server) handlePublishRoom(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		ServerURL  string `json:"serverUrl"`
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
	cfg, _ := netclient.LoadServerConfig(s.serverCfgFile())
	srvURL := netclient.NormalizeServerURL(req.ServerURL)
	if srvURL == "" {
		srvURL = cfg.ServerURL
	}
	s.roomMu.Lock()
	rID, rSec := "", ""
	if req.Heartbeat {
		rID, rSec = s.activeRoomID, s.activeRoomSec
	}
	s.roomMu.Unlock()

	rm, sec, err := netclient.UpsertRoom(srvURL, rID, rSec, s.spec.ID, req.HostName, req.JoinIP, req.CityOrMode, req.Players, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.roomMu.Lock()
	s.activeRoomID = rm.ID
	s.activeRoomSec = sec
	s.activeServer = srvURL
	s.roomMu.Unlock()

	if !req.Heartbeat && s.spec.ID == "pgr2" {
		// Host clears join_ip locally so PGR2 acts as System Link host.
		_ = ops.SetPGR2JoinIP(s.baseDir, "")
	}
	writeJSON(w, http.StatusOK, map[string]any{"room": rm})
}

func (s *server) handleCloseRoom(w http.ResponseWriter, r *http.Request) {
	s.roomMu.Lock()
	rID, rSec, rSrv := s.activeRoomID, s.activeRoomSec, s.activeServer
	s.activeRoomID = ""
	s.activeRoomSec = ""
	s.roomMu.Unlock()
	if rID != "" && rSrv != "" {
		_ = netclient.CloseRoom(rSrv, rID, rSec)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) handleJoinRoom(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		JoinIP string `json:"joinIp"`
		Launch bool   `json:"launch"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	ip := strings.TrimSpace(req.JoinIP)
	if ip == "" {
		writeErr(w, http.StatusBadRequest, "Falta la IP del anfitrión")
		return
	}
	if err := ops.SetPGR2JoinIP(s.baseDir, ip); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Launch {
		if err := ops.LaunchGameDirect(s.baseDir, s.spec.ID); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "joinIp": ip})
}

func (s *server) handleClearJoinIP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	if err := ops.SetPGR2JoinIP(s.baseDir, ""); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) handleOpenFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	target := strings.TrimSpace(req.Path)
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		target = filepath.Dir(target)
	} else if strings.EqualFold(filepath.Ext(target), ".zip") {
		target = filepath.Dir(target)
	}
	if err := win32.OpenTarget(target); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) handleOpenVCRedist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	if err := win32.OpenTarget(vcRedistURL); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) handleLaunch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	var req struct {
		Dir string `json:"dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	dir := strings.TrimSpace(req.Dir)
	if dir == "" {
		dir = s.baseDir
	}
	if err := ops.LaunchGameDirect(dir, s.spec.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	s.touchHeartbeat(true)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) handleQuit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	s.requestQuit()
}

func resolveBaseDir() (string, error) {
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		if _, statErr := os.Stat(filepath.Join(dir, "game")); statErr == nil {
			return dir, nil
		}
		if _, statErr := os.Stat(filepath.Join(dir, "giantsrecompiled.exe")); statErr == nil {
			return dir, nil
		}
	}
	return os.Getwd()
}

func runCLI(cfg cliConfig, baseDir string, spec gamespec.Spec) error {
	opts := gamespec.Options{
		ResetProgress:   cfg.ResetProgress,
		IncludeMusic:    cfg.IncludeMusic && spec.SupportsMusicOpt,
		CreateShortcuts: cfg.Shortcuts,
	}
	manifestFile := filepath.Join(baseDir, spec.ManifestPath())
	switch cfg.Mode {
	case "dry-run":
		plan, err := ops.PlanCleanFiles(baseDir, spec, opts)
		if err != nil {
			return err
		}
		iconPath := filepath.Join(baseDir, spec.IconRelPath)
		_, iconErr := os.Stat(iconPath)
		hasVC := true
		if spec.NeedsVCRedist {
			hasVC = win32.HasVCRedistX64()
		}
		fmt.Printf("GameID=%s\nTitle=%s\nBaseDir=%s\nExecutable=%s\nIcon=%s (exists=%t)\nHasSaves=%t\nNeedsVCRedist=%t\nHasVCRedist=%t\nPlanFiles=%d\nPlanBytes=%d\n",
			spec.ID, spec.Title, baseDir, spec.ExecutableName, iconPath, iconErr == nil,
			ops.HasSavedProgress(baseDir, spec), spec.NeedsVCRedist, hasVC, len(plan.Files), plan.TotalBytes)
		return nil
	case "export-zip":
		prog := ops.NewProgress()
		return ops.ExportCleanZip(baseDir, cfg.Target, spec, opts, prog)
	case "install":
		prog := ops.NewProgress()
		return ops.InstallToDir(baseDir, cfg.Target, spec, opts, prog)
	case "clean-here":
		prog := ops.NewProgress()
		return ops.CleanInPlace(baseDir, spec, opts, prog)
	case "save-baseline":
		prev, hasPrev, _ := patch.LoadManifest(manifestFile)
		var prevPtr *patch.Manifest
		if hasPrev {
			prevPtr = &prev
		}
		m, err := patch.BuildManifest(baseDir, cfg.Version, spec, opts, prevPtr, ops.NewProgress())
		if err != nil {
			return err
		}
		if err := patch.SaveManifest(manifestFile, m); err != nil {
			return err
		}
		scPath := filepath.Join(baseDir, spec.ServerConfigPath())
		sc, _ := netclient.LoadServerConfig(scPath)
		sc.InstalledVersion = cfg.Version
		return netclient.SaveServerConfig(scPath, sc)
	case "create-patch":
		prev, ok, err := patch.LoadManifest(manifestFile)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("falta punto base; ejecuta --save-baseline primero")
		}
		_, curr, err := patch.CreateDeltaZip(baseDir, cfg.Target, spec, opts, prev, cfg.Version, cfg.Notes, ops.NewProgress())
		if err != nil {
			return err
		}
		return patch.SaveManifest(manifestFile, curr)
	case "apply-patch":
		_, err := patch.ApplyPatchZip(baseDir, cfg.Target, spec, cfg.Shortcuts, ops.NewProgress())
		return err
	default:
		return nil
	}
}

func runGUI(baseDir string, spec gamespec.Spec) error {
	srv, err := newServer(baseDir, spec)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	url := "http://" + ln.Addr().String()
	httpSrv := &http.Server{Handler: srv.handler()}

	go func() {
		_ = httpSrv.Serve(ln)
	}()

	defer func() {
		srv.requestQuit()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
	}()

	nativeErr := win32.RunNativeWindow(win32.NativeWindowOptions{
		Title:       spec.Title + " — Instalador y Lanzador",
		URL:         url,
		Width:       980,
		Height:      720,
		MinWidth:    820,
		MinHeight:   560,
		DataDirName: "GameQuickInstaller",
		OnReady: func(closeFn func()) {
			srv.setCloseFunc(closeFn)
		},
	})
	if nativeErr == nil {
		return nil
	}

	cmd, err := win32.OpenAppWindow(url)
	if err != nil {
		return err
	}
	if cmd != nil {
		go func() {
			_ = cmd.Wait()
			time.Sleep(1500 * time.Millisecond)
			if !srv.seenBeat.Load() {
				srv.requestQuit()
			}
		}()
	}

	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-srv.quitCh:
				return
			case <-ticker.C:
				if srv.prog.Snapshot().Running {
					srv.touchHeartbeat(false)
					continue
				}
				idle := time.Since(time.Unix(0, srv.lastBeat.Load()))
				if srv.seenBeat.Load() && idle > 12*time.Second {
					srv.requestQuit()
					return
				}
				if !srv.seenBeat.Load() && idle > 45*time.Second {
					srv.requestQuit()
					return
				}
			}
		}
	}()

	<-srv.quitCh
	return nil
}

func main() {
	cfg, err := parseArgs(os.Args[1:])
	if err != nil {
		win32.ShowError("Instalador Rápido", err.Error())
		os.Exit(2)
	}
	baseDir, err := resolveBaseDir()
	if err != nil {
		win32.ShowError("Instalador Rápido", err.Error())
		os.Exit(1)
	}
	spec := gamespec.Detect(baseDir, defaultGame)
	if cfg.Mode != "" {
		if err := runCLI(cfg, baseDir, spec); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := runGUI(baseDir, spec); err != nil {
		win32.ShowError("Error al iniciar "+spec.Title, err.Error())
		os.Exit(1)
	}
}
