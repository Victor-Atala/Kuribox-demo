package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDiscoverGameDirAcrossDrivesAndWrapperFolders(t *testing.T) {
	otherDrive := t.TempDir()
	fakeHome := t.TempDir()
	usbExeDir := t.TempDir()

	// Case 1: Game sits on a completely different drive/folder than Game Hub.exe, inside a ZIP wrapper folder.
	wrappedPGR := filepath.Join(otherDrive, "Project_Gotham_Racing_2_Limpio", "Project Gotham Racing 2")
	if err := os.MkdirAll(filepath.Join(wrappedPGR, "game"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wrappedPGR, "game", "PGR2.exe"), []byte("EXE"), 0o644); err != nil {
		t.Fatal(err)
	}

	found := discoverGameDirIn(usbExeDir, fakeHome, "pgr2", "", []string{otherDrive}, nil, false)
	if found != wrappedPGR {
		t.Fatalf("discoverGameDirIn = %q, want %q", found, wrappedPGR)
	}

	// Case 2: Nested folder inside Desktop\Nueva carpeta\PGR2 without keywords is still found.
	deskPGR := filepath.Join(fakeHome, "Desktop", "Mis Cosas", "PGR2")
	if err := os.MkdirAll(filepath.Join(deskPGR, "game"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deskPGR, "game", "PGR2.exe"), []byte("EXE"), 0o644); err != nil {
		t.Fatal(err)
	}
	foundDesk := discoverGameDirIn(usbExeDir, fakeHome, "pgr2", "", nil, nil, false)
	if foundDesk != deskPGR {
		t.Fatalf("discoverGameDirIn Desktop nested = %q, want %q", foundDesk, deskPGR)
	}

	// Case 3: normalizeGameDir fixes user accidentally picking ...\game instead of parent folder.
	if norm, ok := normalizeGameDir(filepath.Join(wrappedPGR, "game"), "pgr2"); !ok || norm != wrappedPGR {
		t.Fatalf("normalizeGameDir(game subdir) = (%q, %v), want (%q, true)", norm, ok, wrappedPGR)
	}

	// Case 4: normalizeGameDir fixes user picking outer ZIP extraction folder.
	if norm, ok := normalizeGameDir(filepath.Dir(wrappedPGR), "pgr2"); !ok || norm != wrappedPGR {
		t.Fatalf("normalizeGameDir(outer wrapper) = (%q, %v), want (%q, true)", norm, ok, wrappedPGR)
	}
}

func TestDiscoverPrefersCopyWithNewerSavedProgressAndReportsDuplicates(t *testing.T) {
	driveC := t.TempDir()
	driveD := t.TempDir()
	exeDir := t.TempDir()
	fakeHome := t.TempDir()

	// Older/empty install on drive C, newer saved progress on drive D
	oldCopy := filepath.Join(driveC, "Juegos", "PGR2")
	newCopy := filepath.Join(driveD, "Xbox", "PGR2")
	for _, d := range []string{oldCopy, newCopy} {
		if err := os.MkdirAll(filepath.Join(d, "game"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "game", "PGR2.exe"), []byte("EXE"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	profNew := filepath.Join(newCopy, "game", "hdd", "E", "UDATA", "4d53004b", "00610F671B1D", "Profile.Sav")
	if err := os.MkdirAll(filepath.Dir(profNew), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profNew, []byte("SAVED_DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	newer := time.Now().Add(1 * time.Minute)
	_ = os.Chtimes(profNew, newer, newer)

	// When previous configured path on a removed drive no longer exists (or is empty), discovery must pick newCopy (with saves) and report oldCopy as duplicate!
	deletedOldDrive := filepath.Join(t.TempDir(), "RemovedDisk", "PGR2")
	best, dups := discoverGameResolutionIn(exeDir, fakeHome, "pgr2", deletedOldDrive, []string{driveC, driveD}, nil, false)
	if best != newCopy {
		t.Fatalf("expected newest saved copy %q, got %q", newCopy, best)
	}
	if len(dups) != 1 || dups[0] != oldCopy {
		t.Fatalf("expected duplicate %q, got %v", oldCopy, dups)
	}

	// When user explicitly configures oldCopy, honor oldCopy and still warn about newCopy duplicate.
	explicitBest, explicitDups := discoverGameResolutionIn(exeDir, fakeHome, "pgr2", oldCopy, []string{driveC, driveD}, nil, false)
	if explicitBest != oldCopy || len(explicitDups) != 1 || explicitDups[0] != newCopy {
		t.Fatalf("expected explicit configured %q with dup [%q], got %q %v", oldCopy, newCopy, explicitBest, explicitDups)
	}
}
