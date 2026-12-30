package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quickinstaller/internal/gamespec"
	"quickinstaller/internal/ops"
)

func TestParseArgs(t *testing.T) {
	cfg, err := parseArgs([]string{"--export-zip", `D:\out.zip`, "--no-music", "--no-shortcuts"})
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if cfg.Mode != "export-zip" || cfg.Target != `D:\out.zip` || cfg.IncludeMusic || cfg.Shortcuts || !cfg.ResetProgress {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	cfg2, err := parseArgs([]string{"--create-patch", `D:\p.zip`, "--version", "1.2.0", "--notes", "DLC"})
	if err != nil {
		t.Fatalf("parseArgs patch: %v", err)
	}
	if cfg2.Mode != "create-patch" || cfg2.Target != `D:\p.zip` || cfg2.Version != "1.2.0" || cfg2.Notes != "DLC" {
		t.Fatalf("unexpected patch config: %+v", cfg2)
	}

	if _, err := parseArgs([]string{"--install"}); err == nil {
		t.Fatalf("expected error for missing --install path")
	}
}

func TestEmbeddedWebAssetsAndInfoAndOnlineAPI(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "game"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "PGR2Launcher.exe"), []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "pgr2.ico"), []byte("ico"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "game", "pgr2.toml"), []byte("language = 5\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	spec := gamespec.Detect(tmp, "")
	srv, err := newServer(tmp, spec)
	if err != nil {
		t.Fatalf("newServer: %v", err)
	}
	h := srv.handler()

	for _, tc := range []struct {
		path     string
		wantType string
		contains string
	}{
		{"/", "text/html", `href="styles.css"`},
		{"/styles.css", "text/css", "--accent: #C59B5F"},
		{"/app.js", "text/javascript", `window.location.protocol === "file:"`},
		{"/favicon.ico", "image/x-icon", "ico"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s returned status %d", tc.path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, tc.wantType) {
			t.Fatalf("%s Content-Type = %q, want %q", tc.path, ct, tc.wantType)
		}
		if !strings.Contains(rec.Body.String(), tc.contains) {
			t.Fatalf("%s body missing %q", tc.path, tc.contains)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/info?resetProgress=true&includeMusic=false", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/info status %d: %s", rec.Code, rec.Body.String())
	}
	var info struct {
		Spec      gamespec.Spec `json:"spec"`
		PlanFiles int           `json:"planFiles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Spec.ID != "pgr2" || info.PlanFiles < 2 {
		t.Fatalf("unexpected /api/info payload: %+v", info)
	}

	// Test join_ip set & clear endpoints
	reqJoin := httptest.NewRequest(http.MethodPost, "/api/online/join", bytes.NewBufferString(`{"joinIp":"100.64.0.9","launch":false}`))
	recJoin := httptest.NewRecorder()
	h.ServeHTTP(recJoin, reqJoin)
	if recJoin.Code != http.StatusOK {
		t.Fatalf("/api/online/join failed: %d %s", recJoin.Code, recJoin.Body.String())
	}
	if got := ops.ReadPGR2JoinIP(tmp); got != "100.64.0.9" {
		t.Fatalf("expected join_ip=100.64.0.9, got %q", got)
	}
	reqClear := httptest.NewRequest(http.MethodPost, "/api/online/clear-join", nil)
	recClear := httptest.NewRecorder()
	h.ServeHTTP(recClear, reqClear)
	if recClear.Code != http.StatusOK || ops.ReadPGR2JoinIP(tmp) != "" {
		t.Fatalf("expected join_ip cleared, got %q", ops.ReadPGR2JoinIP(tmp))
	}
}
