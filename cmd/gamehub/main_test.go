package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"quickinstaller/internal/plates"
)

func TestGameHubStaticAssetsAndStateAPI(t *testing.T) {
	tmpHome := t.TempDir()
	cfgPath := filepath.Join(tmpHome, "config.json")
	exeDir := t.TempDir()

	// Seed a fake installed PGR2 next to exeDir
	pgrDir := filepath.Join(exeDir, "PGR2")
	if err := os.MkdirAll(filepath.Join(pgrDir, "game", "hdd", "E", "UDATA", "4d53004b", "001"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pgrDir, "game", "PGR2.exe"), []byte("EXE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pgrDir, "game", "pgr2.toml"), []byte("language = 5\njoin_ip = '100.64.0.8'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exeDir, "hub_server.json"), []byte(`{"serverUrl":"http://oracle-demo.local:8080"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := newHubServerWithMode(cfgPath, exeDir, "admin")
	if err != nil {
		t.Fatalf("newHubServer: %v", err)
	}
	handler := h.handler()

	for _, tc := range []struct {
		path string
		ct   string
		has  string
	}{
		{"/", "text/html", `tabs steam-nav`},
		{"/", "text/html", `id="heroBtnPlay"`},
		{"/", "text/html", `id="xboxIntroVideo"`},
		{"/styles.css", "text/css", "--accent: #6D9F4D"},
		{"/styles.css", "text/css", ".sidebar-search"},
		{"/app.js", "text/javascript", `window.location.protocol === "file:"`},
		{"/assets/hub.ico", "image/x-icon", ""},
		{"/assets/hub.png", "image/png", ""},
		{"/assets/xbox_intro.mp4", "video/mp4", ""},
		{"/assets/pgr2.ico", "image/x-icon", ""},
		{"/assets/hulk.ico", "image/x-icon", ""},
		{"/assets/skylanders.ico", "image/x-icon", ""},
		{"/assets/gears3.ico", "image/x-icon", ""},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s returned %d", tc.path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, tc.ct) {
			t.Fatalf("%s Content-Type=%q want %q", tc.path, ct, tc.ct)
		}
		if tc.has != "" && !strings.Contains(rec.Body.String(), tc.has) {
			t.Fatalf("%s missing %q", tc.path, tc.has)
		}
	}

	// Also seed fake installed Skylanders next to exeDir
	skyDir := filepath.Join(exeDir, "skylanders")
	if err := os.MkdirAll(filepath.Join(skyDir, "rom"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skyDir, "giantsrecompiled.exe"), []byte("EXE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skyDir, "rom", "default.xex"), []byte("XEX2"), 0o644); err != nil {
		t.Fatal(err)
	}

	reqState := httptest.NewRequest(http.MethodGet, "/api/hub/state", nil)
	recState := httptest.NewRecorder()
	handler.ServeHTTP(recState, reqState)
	if recState.Code != http.StatusOK {
		t.Fatalf("/api/hub/state failed: %d", recState.Code)
	}
	var st struct {
		AppMode         string `json:"appMode"`
		ServerConnected bool   `json:"serverConnected"`
		ServerURL       string `json:"serverUrl"`
		Games           map[string]struct {
			Installed bool   `json:"installed"`
			JoinIP    string `json:"joinIp"`
		} `json:"games"`
	}
	if err := json.Unmarshal(recState.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.AppMode != "admin" || !st.ServerConnected || st.ServerURL != "http://oracle-demo.local:8080" || !st.Games["pgr2"].Installed || st.Games["pgr2"].JoinIP != "100.64.0.8" || !st.Games["skylanders"].Installed {
		t.Fatalf("unexpected hub state: %+v", st)
	}
}

func TestGameHubUserModeHidesServerURLAndBlocksAdminRoutes(t *testing.T) {
	tmpHome := t.TempDir()
	cfgPath := filepath.Join(tmpHome, "config.json")
	exeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(exeDir, "hub_server.json"), []byte(`{"serverUrl":"https://secret-hub.example.com"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := newHubServerWithMode(cfgPath, exeDir, "user")
	if err != nil {
		t.Fatalf("newHubServerWithMode: %v", err)
	}
	handler := h.handler()

	reqState := httptest.NewRequest(http.MethodGet, "/api/hub/state", nil)
	recState := httptest.NewRecorder()
	handler.ServeHTTP(recState, reqState)
	if recState.Code != http.StatusOK {
		t.Fatalf("/api/hub/state failed: %d", recState.Code)
	}
	var st struct {
		AppMode         string `json:"appMode"`
		ServerConnected bool   `json:"serverConnected"`
		ServerURL       string `json:"serverUrl"`
	}
	if err := json.Unmarshal(recState.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.AppMode != "user" || !st.ServerConnected || st.ServerURL != "" {
		t.Fatalf("expected user mode connected with hidden serverUrl, got %+v", st)
	}

	for _, route := range []string{"/api/hub/admin/upload", "/api/hub/admin/save-baseline", "/api/hub/admin/export-base-zip", "/api/hub/install-url", "/api/hub/install-local", "/api/hub/update-local"} {
		req := httptest.NewRequest(http.MethodPost, route, strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s returned %d, want 403 Forbidden in user mode", route, rec.Code)
		}
	}

	// Ensure user config save cannot clobber the connected backend ServerURL.
	reqCfg := httptest.NewRequest(http.MethodPost, "/api/hub/config", strings.NewReader(`{"serverUrl":"https://evil.example","hostName":"Jugador1"}`))
	recCfg := httptest.NewRecorder()
	handler.ServeHTTP(recCfg, reqCfg)
	if recCfg.Code != http.StatusOK {
		t.Fatalf("/api/hub/config failed: %d", recCfg.Code)
	}
	snap := h.getConfigSnapshot()
	if snap.ServerURL != "https://secret-hub.example.com" || snap.HostName != "Jugador1" {
		t.Fatalf("user config mutated serverUrl: %+v", snap)
	}
}

func makeHubTestXPR(t *testing.T) []byte {
	t.Helper()
	hdrSize := 2048
	var buf bytes.Buffer
	buf.Write(make([]byte, hdrSize))
	copy(buf.Bytes()[:4], "XPR0")
	binary.LittleEndian.PutUint32(buf.Bytes()[8:12], uint32(hdrSize))
	dataOff := uint32(0)
	for _, spec := range plates.Catalog {
		pos := 12 + spec.TexIndex*20
		binary.LittleEndian.PutUint32(buf.Bytes()[pos:pos+4], 0x00040001)
		binary.LittleEndian.PutUint32(buf.Bytes()[pos+4:pos+8], dataOff)
		logH := uint32(5)
		if spec.Height == 64 {
			logH = 6
		}
		binary.LittleEndian.PutUint32(buf.Bytes()[pos+12:pos+16], (0x0f<<8)|(7<<20)|(logH<<24))
		sz := (spec.Width / 4) * (spec.Height / 4) * 16
		buf.Write(make([]byte, sz))
		dataOff += uint32(sz)
	}
	binary.LittleEndian.PutUint32(buf.Bytes()[4:8], uint32(buf.Len()))
	return buf.Bytes()
}

func TestGameHubPlatesHTTPFlow(t *testing.T) {
	tmpHome := t.TempDir()
	cfgPath := filepath.Join(tmpHome, "config.json")
	exeDir := t.TempDir()
	pgrDir := filepath.Join(exeDir, "PGR2")

	xprPath, citiesPath, _, _ := plates.GameFiles(pgrDir)
	if err := os.MkdirAll(filepath.Dir(xprPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(citiesPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pgrDir, "game", "PGR2.exe"), []byte("EXE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xprPath, makeHubTestXPR(t), 0o644); err != nil {
		t.Fatal(err)
	}
	iniText := "[CITY]\nLicencePlate = LicenceHongKong\nPlateCol = 0xff000000\n"
	enc := utf16.Encode([]rune(iniText))
	iniBytes := make([]byte, 2+len(enc)*2)
	iniBytes[0], iniBytes[1] = 0xFF, 0xFE
	for i, v := range enc {
		binary.LittleEndian.PutUint16(iniBytes[2+i*2:], v)
	}
	if err := os.WriteFile(citiesPath, iniBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := newHubServer(cfgPath, exeDir)
	if err != nil {
		t.Fatal(err)
	}
	handler := h.handler()

	// Encode tiny PNG into data URL
	img := image.NewNRGBA(image.Rect(0, 0, 128, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 128; x++ {
			img.SetNRGBA(x, y, color.NRGBA{200, 150, 40, 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{
		"plateId":     "hongkong",
		"imageBase64": "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes()),
		"fitMode":     "cover",
		"bgColor":     "#111317",
		"textColor":   "#EAD29B",
	})

	reqApply := httptest.NewRequest(http.MethodPost, "/api/hub/pgr2/plates/apply", bytes.NewReader(payload))
	recApply := httptest.NewRecorder()
	handler.ServeHTTP(recApply, reqApply)
	if recApply.Code != http.StatusOK {
		t.Fatalf("plates/apply failed: %d %s", recApply.Code, recApply.Body.String())
	}

	reqImg := httptest.NewRequest(http.MethodGet, "/api/hub/pgr2/plates/image?id=hongkong&source=current", nil)
	recImg := httptest.NewRecorder()
	handler.ServeHTTP(recImg, reqImg)
	if recImg.Code != http.StatusOK || recImg.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("plates/image failed: %d %s", recImg.Code, recImg.Header().Get("Content-Type"))
	}

	reqList := httptest.NewRequest(http.MethodGet, "/api/hub/pgr2/plates", nil)
	recList := httptest.NewRecorder()
	handler.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK || !strings.Contains(recList.Body.String(), `"customized":true`) {
		t.Fatalf("plates list missing customized=true: %d %s", recList.Code, recList.Body.String())
	}

	reqRestore := httptest.NewRequest(http.MethodPost, "/api/hub/pgr2/plates/restore", strings.NewReader(`{"plateId":"hongkong"}`))
	recRestore := httptest.NewRecorder()
	handler.ServeHTTP(recRestore, reqRestore)
	if recRestore.Code != http.StatusOK || strings.Contains(recRestore.Body.String(), `"customized":true`) {
		t.Fatalf("plates/restore failed: %d %s", recRestore.Code, recRestore.Body.String())
	}

	// Verify profile plate number read + update + HMAC re-signing via HTTP
	profID := "00610F671B1D"
	profDir := filepath.Join(pgrDir, "game", "hdd", "E", "UDATA", "4d53004b", profID)
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sav := make([]byte, 31908)
	binary.LittleEndian.PutUint32(sav[0x14:0x18], 5)
	for i, r := range utf16.Encode([]rune("PGR 2")) {
		binary.LittleEndian.PutUint16(sav[0x48+i*2:0x48+i*2+2], r)
	}
	mac := hmac.New(sha1.New, make([]byte, 16))
	_, _ = mac.Write(sav[20:])
	copy(sav[:20], mac.Sum(nil))
	if err := os.WriteFile(filepath.Join(profDir, "Profile.Sav"), sav, 0o644); err != nil {
		t.Fatal(err)
	}

	reqTxt := httptest.NewRequest(http.MethodPost, "/api/hub/pgr2/plates/text", strings.NewReader(`{"profileId":"00610F671B1D","plateText":"MEXICO 1"}`))
	recTxt := httptest.NewRecorder()
	handler.ServeHTTP(recTxt, reqTxt)
	if recTxt.Code != http.StatusOK || !strings.Contains(recTxt.Body.String(), `"plateText":"MEXICO 1"`) || !strings.Contains(recTxt.Body.String(), `"signatureOk":true`) {
		t.Fatalf("plates/text failed: %d %s", recTxt.Code, recTxt.Body.String())
	}
}

func TestHubStateVersionAndGameHubUploadValidation(t *testing.T) {
	dir := t.TempDir()
	h, err := newHubServer(filepath.Join(dir, "hub.json"), dir)
	if err != nil {
		t.Fatal(err)
	}
	h.mode = "admin"
	handler := h.handler()

	reqState := httptest.NewRequest(http.MethodGet, "/api/hub/state", nil)
	recState := httptest.NewRecorder()
	handler.ServeHTTP(recState, reqState)
	if recState.Code != http.StatusOK || !strings.Contains(recState.Body.String(), `"hubVersion":"`+hubVersion+`"`) || !strings.Contains(recState.Body.String(), `"hubNotes"`) {
		t.Fatalf("state missing hubVersion/hubNotes: %d %s", recState.Code, recState.Body.String())
	}

	reqUpload := httptest.NewRequest(http.MethodPost, "/api/hub/admin/upload", strings.NewReader(`{"gameId":"gamehub","kind":"base","version":"1.3.0","serverUrl":"https://gamehub-atala.fly.dev"}`))
	recUpload := httptest.NewRecorder()
	handler.ServeHTTP(recUpload, reqUpload)
	if recUpload.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when publishing base for gamehub, got %d %s", recUpload.Code, recUpload.Body.String())
	}

	reqUI := httptest.NewRequest(http.MethodGet, "/", nil)
	recUI := httptest.NewRecorder()
	handler.ServeHTTP(recUI, reqUI)
	body := recUI.Body.String()
	for _, needle := range []string{"welcomeFloatOverlay", "welcomePatchNotesBody", "btnOpenWelcomeFloat", "updateFloatOverlay", "updateFloatList", "assets/mascot.png", "btnOpenUpdatesFloat", `value="gamehub"`} {
		if !strings.Contains(body, needle) {
			t.Fatalf("embedded index.html missing %q", needle)
		}
	}

	reqMascot := httptest.NewRequest(http.MethodGet, "/assets/mascot.png", nil)
	recMascot := httptest.NewRecorder()
	handler.ServeHTTP(recMascot, reqMascot)
	if recMascot.Code != http.StatusOK || recMascot.Header().Get("Content-Type") != "image/png" || recMascot.Body.Len() < 10000 {
		t.Fatalf("mascot asset failed: code=%d ct=%q len=%d", recMascot.Code, recMascot.Header().Get("Content-Type"), recMascot.Body.Len())
	}

	// Retired Fly trial URL in saved config or sidecar must automatically migrate to defaultServerURL.
	retiredCfg := filepath.Join(dir, "retired_cfg.json")
	_ = saveHubConfig(retiredCfg, HubConfig{ServerURL: "https://gamehub-atala.fly.dev"})
	loaded := loadHubConfig(retiredCfg, dir)
	if loaded.ServerURL != "https://gamehub-odw3.onrender.com" {
		t.Fatalf("expected retired Fly URL to migrate to Render, got %q", loaded.ServerURL)
	}
}

func TestBackupAndRestoreProgressEndpoints(t *testing.T) {
	dir := t.TempDir()
	pgrDir := filepath.Join(dir, "PGR2")
	profPath := filepath.Join(pgrDir, "game", "hdd", "E", "UDATA", "4d53004b", "00610F671B1D", "Profile.Sav")
	if err := os.MkdirAll(filepath.Dir(profPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pgrDir, "game", "PGR2.exe"), []byte("EXE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profPath, []byte("SAVE_V1"), 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := newHubServer(filepath.Join(dir, "hub.json"), dir)
	if err != nil {
		t.Fatal(err)
	}
	h.backupDir = filepath.Join(dir, "Backups")
	handler := h.handler()

	reqSaveCfg := httptest.NewRequest(http.MethodPost, "/api/hub/config", strings.NewReader(`{"dirs":{"pgr2":`+`"`+strings.ReplaceAll(pgrDir, `\`, `\\`)+`"`+`}}`))
	recSaveCfg := httptest.NewRecorder()
	handler.ServeHTTP(recSaveCfg, reqSaveCfg)
	if recSaveCfg.Code != http.StatusOK {
		t.Fatalf("save config failed: %d %s", recSaveCfg.Code, recSaveCfg.Body.String())
	}

	reqBkp := httptest.NewRequest(http.MethodPost, "/api/hub/backup-progress", strings.NewReader(`{"gameId":"pgr2"}`))
	recBkp := httptest.NewRecorder()
	handler.ServeHTTP(recBkp, reqBkp)
	if recBkp.Code != http.StatusOK || !strings.Contains(recBkp.Body.String(), `"exists":true`) {
		t.Fatalf("backup-progress failed: %d %s", recBkp.Code, recBkp.Body.String())
	}

	_ = os.WriteFile(profPath, []byte("WIPED"), 0o644)
	reqRest := httptest.NewRequest(http.MethodPost, "/api/hub/restore-progress", strings.NewReader(`{"gameId":"pgr2"}`))
	recRest := httptest.NewRecorder()
	handler.ServeHTTP(recRest, reqRest)
	if recRest.Code != http.StatusOK {
		t.Fatalf("restore-progress failed: %d %s", recRest.Code, recRest.Body.String())
	}
	got, _ := os.ReadFile(profPath)
	if string(got) != "SAVE_V1" {
		t.Fatalf("expected restored save SAVE_V1, got %q", string(got))
	}
}
