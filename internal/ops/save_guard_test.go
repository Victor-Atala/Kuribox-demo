package ops

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupAndRestorePGR2Progress(t *testing.T) {
	gameDir := t.TempDir()
	backupRoot := t.TempDir()

	profPath := filepath.Join(gameDir, "game", "hdd", "E", "UDATA", "4d53004b", "00610F671B1D", "Profile.Sav")
	achPath := filepath.Join(gameDir, "game", "achievements.toml")
	createFile(t, profPath, "PROFILE_PROGRESS_V1")
	createFile(t, achPath, "earned = [1,2]")

	st, err := BackupGameProgress("pgr2", gameDir, backupRoot)
	if err != nil || !st.Exists || st.FileCount < 2 {
		t.Fatalf("BackupGameProgress failed: st=%+v err=%v", st, err)
	}

	// Simulate newer progress after playing, triggering a rolling history snapshot.
	createFile(t, profPath, "PROFILE_PROGRESS_V2_NEWER")
	later := time.Now().Add(10 * time.Second)
	_ = os.Chtimes(profPath, later, later)
	st2, err := BackupGameProgress("pgr2", gameDir, backupRoot)
	if err != nil || st2.LatestSaveUnix < st.LatestSaveUnix {
		t.Fatalf("second backup failed: st2=%+v err=%v", st2, err)
	}
	if !hasNonEmptyDir(filepath.Join(backupRoot, "pgr2", "history")) {
		t.Fatal("expected previous snapshot rotated into rolling history")
	}

	// Simulate accidental deletion of UDATA + achievements: EnsureProgressSafe must auto-restore V2!
	_ = os.RemoveAll(filepath.Join(gameDir, "game", "hdd", "E", "UDATA", "4d53004b"))
	_ = os.Remove(achPath)

	restored := EnsureProgressSafe("pgr2", gameDir, backupRoot)
	if !restored.AutoRestored {
		t.Fatalf("expected AutoRestored=true when local progress was wiped, got %+v", restored)
	}
	gotProf, err := os.ReadFile(profPath)
	if err != nil || string(gotProf) != "PROFILE_PROGRESS_V2_NEWER" {
		t.Fatalf("expected V2 restored, got %q err=%v", string(gotProf), err)
	}
}

func TestBackupStatusFlagsNewerBackupWhenLocalRegressed(t *testing.T) {
	gameDir := t.TempDir()
	backupRoot := t.TempDir()

	profPath := filepath.Join(gameDir, "game", "hdd", "E", "UDATA", "4d53004b", "00610F671B1D", "Profile.Sav")
	createFile(t, profPath, "GOOD_NEW_SAVE")
	future := time.Now().Add(2 * time.Minute)
	_ = os.Chtimes(profPath, future, future)

	if _, err := BackupGameProgress("pgr2", gameDir, backupRoot); err != nil {
		t.Fatal(err)
	}

	// Simulate another older copy overwriting local Profile.Sav with an older timestamp.
	createFile(t, profPath, "OLD_REGRESSED_SAVE")
	past := time.Now().Add(-5 * time.Minute)
	_ = os.Chtimes(profPath, past, past)

	st := GetBackupStatus("pgr2", gameDir, backupRoot)
	if !st.Exists || !st.BackupIsNewer {
		t.Fatalf("expected BackupIsNewer=true when local save is older than backup: %+v", st)
	}

	if _, err := RestoreGameProgress("pgr2", gameDir, backupRoot); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(profPath)
	if string(got) != "GOOD_NEW_SAVE" {
		t.Fatalf("expected GOOD_NEW_SAVE after restore, got %q", string(got))
	}
}

func TestSkylandersDumpDetectionHelper(t *testing.T) {
	figDir := t.TempDir()
	if hasAnyExtensionFile(figDir, ".dump") {
		t.Fatal("expected empty dir to report no .dump files")
	}
	createFile(t, filepath.Join(figDir, "Giants", "Shroomboom.dump"), "TOY")
	if !hasAnyExtensionFile(figDir, ".dump") {
		t.Fatal("expected .dump detection in nested Figures dir")
	}
}
