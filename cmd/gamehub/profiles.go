package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"quickinstaller/internal/gamespec"
	"quickinstaller/internal/netclient"
	"quickinstaller/internal/ops"
	"quickinstaller/internal/win32"
)

func (h *hubServer) registerProfileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/hub/profile", h.handleProfileState)
	mux.HandleFunc("/api/hub/profile/register", h.handleProfileRegister)
	mux.HandleFunc("/api/hub/profile/login", h.handleProfileLogin)
	mux.HandleFunc("/api/hub/profile/logout", h.handleProfileLogout)
	mux.HandleFunc("/api/hub/profile/update", h.handleProfileUpdate)
	mux.HandleFunc("/api/hub/profile/avatar", h.handleProfileAvatarUpload)
	mux.HandleFunc("/api/hub/profile/pick-avatar", h.handleProfilePickAvatar)
	mux.HandleFunc("/api/hub/profile/sync-save", h.handleProfileSyncSave)
	mux.HandleFunc("/api/hub/profile/toggle-sync", h.handleProfileToggleSync)
	mux.HandleFunc("/api/hub/social", h.handleSocialGet)
	mux.HandleFunc("/api/hub/social/friends/request", h.handleSocialFriendRequest)
	mux.HandleFunc("/api/hub/social/friends/respond", h.handleSocialFriendRespond)
	mux.HandleFunc("/api/hub/social/friends/remove", h.handleSocialFriendRemove)
	mux.HandleFunc("/api/hub/social/invite", h.handleSocialSendInvite)
	mux.HandleFunc("/api/hub/social/invite/ack", h.handleSocialAckInvite)
	mux.HandleFunc("/api/hub/social/invite/accept", h.handleSocialAcceptInvite)
	mux.HandleFunc("/api/hub/social/join-gears3", h.handleSocialJoinGears3)
}

func (h *hubServer) saveAuthState(token string, user *netclient.PublicUser) {
	h.cfgMu.Lock()
	defer h.cfgMu.Unlock()
	cfg := loadHubConfig(h.cfgPath, h.exeDir)
	cfg.AuthToken = strings.TrimSpace(token)
	cfg.ProfileUser = user
	if strings.TrimSpace(token) != "" && cfg.AutoSync == nil {
		on := true
		cfg.AutoSync = &on
	}
	_ = saveHubConfig(h.cfgPath, cfg)
}

func (h *hubServer) activeAuth() (serverURL, token string, autoSync bool) {
	cfg := h.getConfigSnapshot()
	syncOn := true
	if cfg.AutoSync != nil {
		syncOn = *cfg.AutoSync
	}
	return cfg.ServerURL, strings.TrimSpace(cfg.AuthToken), syncOn
}

func (h *hubServer) detectActiveGame() string {
	for _, id := range gamespec.GameIDs() {
		proc := gameProcessExe(id)
		if proc != "" && win32.IsProcessRunning(proc) {
			return id
		}
	}
	return ""
}

func (h *hubServer) handleProfileState(w http.ResponseWriter, r *http.Request) {
	cfg := h.getConfigSnapshot()
	autoSync := true
	if cfg.AutoSync != nil {
		autoSync = *cfg.AutoSync
	}
	user := cfg.ProfileUser
	if cfg.AuthToken != "" && r.URL.Query().Get("refresh") == "1" {
		if fresh, err := netclient.GetMe(cfg.ServerURL, cfg.AuthToken); err == nil {
			user = &fresh
			h.saveAuthState(cfg.AuthToken, user)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"loggedIn":  cfg.AuthToken != "",
		"serverUrl": cfg.ServerURL,
		"autoSync":  autoSync,
		"user":      user,
	})
}

func (h *hubServer) handleProfileRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"displayName"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	user, token, err := netclient.AuthRegister(cfg.ServerURL, req.Username, req.Email, req.Password, req.DisplayName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	h.saveAuthState(token, &user)
	go h.pushAllLocalSavesAsync()
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "loggedIn": true})
}

func (h *hubServer) handleProfileLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Identifier string `json:"identifier"`
		Password   string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	cfg := h.getConfigSnapshot()
	user, token, err := netclient.AuthLogin(cfg.ServerURL, req.Identifier, req.Password)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	h.saveAuthState(token, &user)
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "loggedIn": true})
}

func (h *hubServer) handleProfileLogout(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token != "" {
		netclient.AuthLogout(srv, token)
	}
	h.saveAuthState("", nil)
	writeJSON(w, http.StatusOK, map[string]any{"loggedIn": false, "user": nil})
}

func (h *hubServer) handleProfileUpdate(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "inicia sesión primero")
		return
	}
	var req struct {
		DisplayName string `json:"displayName"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	user, err := netclient.UpdateDisplayName(srv, token, req.DisplayName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	h.saveAuthState(token, &user)
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func (h *hubServer) handleProfilePickAvatar(w http.ResponseWriter, r *http.Request) {
	path, err := win32.PickOpenImage("")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if path == "" {
		writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "no se pudo leer la imagen")
		return
	}
	if len(data) > 12*1024*1024 {
		writeErr(w, http.StatusBadRequest, "la imagen es demasiado grande (máx 12 MB)")
		return
	}
	ct := http.DetectContentType(data)
	writeJSON(w, http.StatusOK, map[string]any{
		"cancelled": false,
		"name":      filepath.Base(path),
		"dataUrl":   "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(data),
	})
}

func (h *hubServer) handleProfileAvatarUpload(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "inicia sesión primero")
		return
	}
	var req struct {
		DataURL string `json:"dataUrl"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2*1024*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	raw, err := decodeDataURL(req.DataURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	user, err := netclient.UploadAvatar(srv, token, raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	h.saveAuthState(token, &user)
	writeJSON(w, http.StatusOK, map[string]any{"user": user})
}

func decodeDataURL(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	idx := strings.Index(s, ",")
	if !strings.HasPrefix(s, "data:") || idx < 0 {
		return nil, errors.New("imagen inválida")
	}
	return base64.StdEncoding.DecodeString(s[idx+1:])
}

func (h *hubServer) handleProfileToggleSync(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AutoSync bool `json:"autoSync"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	h.cfgMu.Lock()
	cfg := loadHubConfig(h.cfgPath, h.exeDir)
	val := req.AutoSync
	cfg.AutoSync = &val
	_ = saveHubConfig(h.cfgPath, cfg)
	h.cfgMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"autoSync": req.AutoSync})
}

func (h *hubServer) syncCloudSaveBeforeLaunch(gameID, installDir string) {
	srv, token, autoSync := h.activeAuth()
	if token == "" || !autoSync || strings.TrimSpace(installDir) == "" {
		return
	}
	exists, remoteMeta, err := netclient.GetSaveMeta(srv, token, gameID)
	if err != nil || !exists || remoteMeta == nil {
		return
	}
	_, localSHA, _, localUnix, _ := ops.ExportSaveZip(gameID, installDir)
	if localSHA != "" && strings.EqualFold(localSHA, remoteMeta.SHA256) {
		return
	}
	remoteTime, parseErr := time.Parse(time.RFC3339, remoteMeta.UpdatedAt)
	if localUnix > 0 && parseErr == nil && remoteTime.Unix() <= localUnix+5 {
		return
	}
	zipBytes, err := netclient.DownloadSave(srv, token, gameID)
	if err != nil || len(zipBytes) == 0 {
		return
	}
	_, _ = ops.ImportSaveZip(gameID, installDir, h.backupDir, zipBytes)
}

func (h *hubServer) syncCloudSaveAfterExit(gameID, installDir string) {
	srv, token, autoSync := h.activeAuth()
	if token == "" || !autoSync || strings.TrimSpace(installDir) == "" {
		return
	}
	data, _, fileCount, _, err := ops.ExportSaveZip(gameID, installDir)
	if err != nil || fileCount == 0 || len(data) == 0 {
		return
	}
	_, _ = netclient.UploadSave(srv, token, gameID, data)
}

func (h *hubServer) pushAllLocalSavesAsync() {
	cfg := h.getConfigSnapshot()
	if cfg.AuthToken == "" {
		return
	}
	for _, id := range gamespec.GameIDs() {
		dir := cfg.Games[id].InstallDir
		if !isGameInstalled(dir, id) {
			continue
		}
		h.syncCloudSaveAfterExit(id, dir)
	}
}

func (h *hubServer) handleProfileSyncSave(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "inicia sesión primero")
		return
	}
	var req struct {
		GameID    string `json:"gameId"`
		Direction string `json:"direction"` // "upload" or "download"
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	gid := strings.ToLower(strings.TrimSpace(req.GameID))
	cfg := h.getConfigSnapshot()
	dir := cfg.Games[gid].InstallDir
	if !isGameInstalled(dir, gid) {
		writeErr(w, http.StatusBadRequest, "el juego no está instalado en esta PC")
		return
	}
	if strings.EqualFold(req.Direction, "download") {
		zipBytes, err := netclient.DownloadSave(srv, token, gid)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		n, err := ops.ImportSaveZip(gid, dir, h.backupDir, zipBytes)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "files": n})
		return
	}
	data, _, fileCount, _, err := ops.ExportSaveZip(gid, dir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if fileCount == 0 {
		writeErr(w, http.StatusBadRequest, "aún no hay partidas guardadas para este juego")
		return
	}
	meta, err := netclient.UploadSave(srv, token, gid, data)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "save": meta})
}

func (h *hubServer) handleSocialGet(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeJSON(w, http.StatusOK, map[string]any{"loggedIn": false})
		return
	}
	activeGame := h.detectActiveGame()
	status := "online"
	joinIP := ""
	if activeGame != "" {
		status = "in-game"
		if activeGame == "pgr2" {
			cfg := h.getConfigSnapshot()
			joinIP = ops.ReadPGR2JoinIP(cfg.Games["pgr2"].InstallDir)
		}
	}
	_ = netclient.SetPresence(srv, token, status, activeGame, joinIP, "")
	snap, err := netclient.GetSocial(srv, token)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	h.saveAuthState(token, &snap.Me)
	writeJSON(w, http.StatusOK, map[string]any{
		"loggedIn":  true,
		"serverUrl": srv,
		"snapshot":  snap,
	})
}

func (h *hubServer) handleSocialFriendRequest(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "inicia sesión primero")
		return
	}
	var req struct {
		Target string `json:"target"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	st, err := netclient.SendFriendRequest(srv, token, req.Target)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"state": st})
}

func (h *hubServer) handleSocialFriendRespond(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "inicia sesión primero")
		return
	}
	var req struct {
		FromID string `json:"fromId"`
		Accept bool   `json:"accept"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if err := netclient.RespondFriendRequest(srv, token, req.FromID, req.Accept); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *hubServer) handleSocialFriendRemove(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "inicia sesión primero")
		return
	}
	var req struct {
		FriendID string `json:"friendId"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	if err := netclient.RemoveFriend(srv, token, req.FriendID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *hubServer) handleSocialSendInvite(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "inicia sesión primero")
		return
	}
	var req struct {
		ToID   string `json:"toId"`
		GameID string `json:"gameId"`
		JoinIP string `json:"joinIp"`
		Note   string `json:"note"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	gid := strings.ToLower(strings.TrimSpace(req.GameID))
	if gid == "" {
		if ag := h.detectActiveGame(); ag != "" {
			gid = ag
		} else {
			gid = "pgr2"
		}
	}
	joinIP := strings.TrimSpace(req.JoinIP)
	if joinIP == "" && gid == "pgr2" {
		cfg := h.getConfigSnapshot()
		joinIP = ops.ReadPGR2JoinIP(cfg.Games["pgr2"].InstallDir)
	}
	inv, err := netclient.SendInvite(srv, token, req.ToID, gid, joinIP, req.Note)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invite": inv})
}

func (h *hubServer) handleSocialAckInvite(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	var req struct {
		InviteID string `json:"inviteId"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	_ = netclient.AckInvite(srv, token, req.InviteID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *hubServer) launchOrJoinGears3(roomCode string) error {
	cfg := h.getConfigSnapshot()
	installDir := cfg.Games["gears3"].InstallDir
	if !isGameInstalled(installDir, "gears3") {
		return errors.New("Gears of War 3 no está instalado en esta PC")
	}
	alreadyRunning := win32.IsProcessRunning("gow3.exe")
	if alreadyRunning {
		// Server queued pending_join; hub-bridge reloads into roomCode cleanly. Focus window now.
		_ = win32.FocusProcessWindow("gow3.exe")
		return nil
	}
	h.syncCloudSaveBeforeLaunch("gears3", installDir)
	_ = ops.EnsureProgressSafe("gears3", installDir, h.backupDir)
	if err := ops.LaunchGears3WithJoin(installDir, roomCode); err != nil {
		return err
	}
	ops.StartPostExitBackupWatcherWithHook("gears3", "gow3.exe", installDir, h.backupDir, func() {
		h.syncCloudSaveAfterExit("gears3", installDir)
	})
	return nil
}

func (h *hubServer) handleSocialAcceptInvite(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "inicia sesión primero")
		return
	}
	var req struct {
		InviteID string `json:"inviteId"`
		GameID   string `json:"gameId"`
		RoomCode string `json:"roomCode"`
		JoinIP   string `json:"joinIp"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	inv, err := netclient.AcceptInvite(srv, token, req.InviteID)
	if err != nil {
		// Fallback to client-supplied invite details if the invite just expired on server.
		inv = netclient.Invite{
			GameID:   strings.ToLower(strings.TrimSpace(req.GameID)),
			RoomCode: strings.ToUpper(strings.TrimSpace(req.RoomCode)),
			JoinIP:   strings.TrimSpace(req.JoinIP),
		}
		if inv.GameID == "" {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if strings.EqualFold(inv.GameID, "gears3") || strings.EqualFold(inv.GameID, "gow3") {
		rc := strings.ToUpper(strings.TrimSpace(inv.RoomCode))
		if rc == "" {
			rc = strings.ToUpper(strings.TrimSpace(req.RoomCode))
		}
		if err := h.launchOrJoinGears3(rc); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gameId": "gears3", "roomCode": rc})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "invite": inv})
}

func (h *hubServer) handleSocialJoinGears3(w http.ResponseWriter, r *http.Request) {
	srv, token, _ := h.activeAuth()
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "inicia sesión primero")
		return
	}
	var req struct {
		FriendID string `json:"friendId"`
		RoomCode string `json:"roomCode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON inválido")
		return
	}
	rc, err := netclient.JoinGears3Friend(srv, token, req.FriendID, req.RoomCode)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.launchOrJoinGears3(rc); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "roomCode": rc})
}

// Keep unused imports clean on all platforms.
var _ = bytes.NewReader
