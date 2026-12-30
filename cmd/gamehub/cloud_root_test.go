package main

import (
	"path/filepath"
	"testing"

	"quickinstaller/internal/gamespec"
)

func TestResolveCloudInstallDir(t *testing.T) {
	spec := gamespec.Detect("", "gears3")
	root := filepath.Join(`D:\`, "Juegos")

	// Picking the shared root places the game in its own subfolder inside GamesRoot.
	got := resolveCloudInstallDir(root, root, "", spec)
	want := filepath.Join(root, spec.TopFolder())
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Empty request falls back to GamesRoot/<TopFolder>.
	got2 := resolveCloudInstallDir(root, "", "", spec)
	if got2 != want {
		t.Fatalf("got %q, want %q", got2, want)
	}

	// Already pointing directly at the game subfolder preserves it without nesting twice.
	got3 := resolveCloudInstallDir(root, want, "", spec)
	if got3 != want {
		t.Fatalf("got %q, want %q", got3, want)
	}

	// Different game under same GamesRoot stays cleanly separated in its own folder.
	hulk := gamespec.Detect("", "hulk")
	gotHulk := resolveCloudInstallDir(root, "", "", hulk)
	wantHulk := filepath.Join(root, hulk.TopFolder())
	if gotHulk != wantHulk {
		t.Fatalf("got %q, want %q", gotHulk, wantHulk)
	}
}
