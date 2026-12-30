package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quickinstaller/internal/patch"
)

func makeFakePE(tag string) []byte {
	buf := make([]byte, 128)
	buf[0] = 'M'
	buf[1] = 'Z'
	copy(buf[64:], []byte(tag))
	return buf
}

func writeZipFiles(t *testing.T, zipPath string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTargetExeNamesForMode(t *testing.T) {
	userNames := targetExeNamesForMode("user", "Game Hub Custom.exe")
	if len(userNames) != 2 || userNames[0] != "Game Hub.exe" || userNames[1] != "Game Hub Custom.exe" {
		t.Fatalf("unexpected user target names: %v", userNames)
	}
	adminNames := targetExeNamesForMode("admin", "Game Hub Admin.exe")
	if len(adminNames) != 1 || adminNames[0] != "Game Hub Admin.exe" {
		t.Fatalf("unexpected admin target names: %v", adminNames)
	}
}

func TestExtractUpdatedExeFromZipRespectsModeAndSafety(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "hub.zip")
	metaRaw, _ := json.Marshal(patch.PatchMeta{GameID: "gamehub", Version: "1.3.0"})
	writeZipFiles(t, zipPath, map[string][]byte{
		"patch_meta.json":    metaRaw,
		"Game Hub.exe":       makeFakePE("USER_BIN"),
		"Game Hub Admin.exe": makeFakePE("ADMIN_BIN"),
	})

	outUser := filepath.Join(dir, "user.new.exe")
	if err := extractUpdatedExeFromZip(zipPath, outUser, "user", "Game Hub.exe"); err != nil {
		t.Fatalf("extract user failed: %v", err)
	}
	gotUser, _ := os.ReadFile(outUser)
	if !strings.Contains(string(gotUser), "USER_BIN") {
		t.Fatalf("expected user binary, got %q", string(gotUser))
	}

	outAdmin := filepath.Join(dir, "admin.new.exe")
	if err := extractUpdatedExeFromZip(zipPath, outAdmin, "admin", "Game Hub Admin.exe"); err != nil {
		t.Fatalf("extract admin failed: %v", err)
	}
	gotAdmin, _ := os.ReadFile(outAdmin)
	if !strings.Contains(string(gotAdmin), "ADMIN_BIN") {
		t.Fatalf("expected admin binary, got %q", string(gotAdmin))
	}

	// Admin mode must refuse a ZIP that only carries the user executable.
	userOnlyZip := filepath.Join(dir, "user_only.zip")
	writeZipFiles(t, userOnlyZip, map[string][]byte{"Game Hub.exe": makeFakePE("ONLY_USER")})
	if err := extractUpdatedExeFromZip(userOnlyZip, filepath.Join(dir, "fail.exe"), "admin", "Game Hub Admin.exe"); err == nil {
		t.Fatal("expected error when Game Hub Admin.exe missing from zip in admin mode")
	}

	// Wrong gameId in patch_meta.json must fail.
	wrongMetaZip := filepath.Join(dir, "wrong_game.zip")
	wrongMeta, _ := json.Marshal(patch.PatchMeta{GameID: "pgr2", Version: "1.3.0"})
	writeZipFiles(t, wrongMetaZip, map[string][]byte{
		"patch_meta.json": wrongMeta,
		"Game Hub.exe":    makeFakePE("WRONG"),
	})
	if err := extractUpdatedExeFromZip(wrongMetaZip, filepath.Join(dir, "wrong.exe"), "user", "Game Hub.exe"); err == nil {
		t.Fatal("expected mismatch gameId error")
	}

	// Non-MZ binary must fail.
	badExeZip := filepath.Join(dir, "bad_mz.zip")
	writeZipFiles(t, badExeZip, map[string][]byte{"Game Hub.exe": make([]byte, 128)})
	if err := extractUpdatedExeFromZip(badExeZip, filepath.Join(dir, "bad.exe"), "user", "Game Hub.exe"); err == nil {
		t.Fatal("expected non-MZ binary error")
	}
}

func TestReplaceExecutableOnDiskAndCleanup(t *testing.T) {
	dir := t.TempDir()
	curr := filepath.Join(dir, "Game Hub.exe")
	next := filepath.Join(dir, "Game Hub.exe.new")
	if err := os.WriteFile(curr, makeFakePE("OLD_120"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(next, makeFakePE("NEW_130"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := replaceExecutableOnDisk(curr, next); err != nil {
		t.Fatalf("replaceExecutableOnDisk failed: %v", err)
	}
	got, _ := os.ReadFile(curr)
	if !strings.Contains(string(got), "NEW_130") {
		t.Fatalf("expected replaced exe contents, got %q", string(got))
	}
	if _, err := os.Stat(curr + ".old"); err != nil {
		t.Fatalf("expected .old backup before startup cleanup: %v", err)
	}
	cleanupOldExecutable(curr)
	if _, err := os.Stat(curr + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected .old backup removed by cleanupOldExecutable")
	}
}

func TestBuildGameHubReleaseZip(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Game Hub.exe"), makeFakePE("HUB_U"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Game Hub Admin.exe"), makeFakePE("HUB_A"), 0o755); err != nil {
		t.Fatal(err)
	}
	outZip := filepath.Join(dir, "release.zip")
	if err := buildGameHubReleaseZip(dir, "1.3.0", "Incluye mejoras", outZip); err != nil {
		t.Fatalf("buildGameHubReleaseZip failed: %v", err)
	}

	extractedUser := filepath.Join(dir, "out_user.exe")
	if err := extractUpdatedExeFromZip(outZip, extractedUser, "user", "Game Hub.exe"); err != nil {
		t.Fatalf("extract user from built zip failed: %v", err)
	}
	extractedAdmin := filepath.Join(dir, "out_admin.exe")
	if err := extractUpdatedExeFromZip(outZip, extractedAdmin, "admin", "Game Hub Admin.exe"); err != nil {
		t.Fatalf("extract admin from built zip failed: %v", err)
	}
}
