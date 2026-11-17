package systemx

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseJournalSize(t *testing.T) {
	got := parseJournalSize("Archived and active journals take up 1.5G in the file system.")
	want := int64(1.5 * 1024 * 1024 * 1024)
	if got != want {
		t.Fatalf("got %d want %d", got, want)
	}
	if parseJournalSize("nope") != 0 {
		t.Fatal("expected 0")
	}
}

func TestHasKernelVersionSuffix(t *testing.T) {
	cases := map[string]bool{
		"linux-image-6.8.0-51-generic":         true,
		"linux-headers-6.8.0-51-generic":       true,
		"linux-modules-6.8.0-51-generic":       true,
		"linux-modules-extra-6.8.0-51-generic": true,
		"linux-image-amd64":                    false,
		"linux-headers-generic":                false,
		"linux-modules-extra":                  false,
		"curl":                                 false,
	}
	for pkg, want := range cases {
		if got := hasKernelVersionSuffix(pkg); got != want {
			t.Fatalf("%s: got %v want %v", pkg, got, want)
		}
	}
}

func TestKernelPackageMatchesRelease(t *testing.T) {
	rel := "6.8.0-51-generic"
	if !kernelPackageMatchesRelease("linux-image-6.8.0-51-generic", rel) {
		t.Fatal("should match running")
	}
	if kernelPackageMatchesRelease("linux-image-6.5.0-44-generic", rel) {
		t.Fatal("should not match other")
	}
}

func TestPanelUploadsAndBackupsCleanup(t *testing.T) {
	root := t.TempDir()
	uploads := filepath.Join(root, "uploads")
	backups := filepath.Join(root, "backups")
	if err := os.MkdirAll(filepath.Join(uploads, "old-session"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(uploads, "new-session"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldCut := time.Now().Add(-3 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(uploads, "old-session"), oldCut, oldCut); err != nil {
		t.Fatal(err)
	}
	oldBackup := filepath.Join(backups, "old.tar.gz")
	freshBackup := filepath.Join(backups, "fresh.tar.gz")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldBackup, []byte("old-backup-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshBackup, []byte("fresh"), 0o644); err != nil {
		t.Fatal(err)
	}
	veryOld := time.Now().Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(oldBackup, veryOld, veryOld); err != nil {
		t.Fatal(err)
	}

	upPrev, ok := panelUploadsPreview(root)
	if !ok || upPrev.Count != 1 {
		t.Fatalf("uploads preview count=%d ok=%v", upPrev.Count, ok)
	}
	upRes, err := cleanPanelUploads(root)
	if err != nil {
		t.Fatal(err)
	}
	if upRes.Deleted != 1 {
		t.Fatalf("uploads deleted=%d", upRes.Deleted)
	}
	if _, err := os.Stat(filepath.Join(uploads, "old-session")); !os.IsNotExist(err) {
		t.Fatal("old upload session should be gone")
	}
	if _, err := os.Stat(filepath.Join(uploads, "new-session")); err != nil {
		t.Fatal("fresh upload session should remain")
	}

	bkPrev, ok := panelBackupsPreview(root)
	if !ok || bkPrev.Count != 1 {
		t.Fatalf("backups preview count=%d ok=%v bytes=%d", bkPrev.Count, ok, bkPrev.Bytes)
	}
	bkRes, err := cleanPanelBackups(root)
	if err != nil {
		t.Fatal(err)
	}
	if bkRes.Deleted != 1 {
		t.Fatalf("backups deleted=%d", bkRes.Deleted)
	}
	if _, err := os.Stat(oldBackup); !os.IsNotExist(err) {
		t.Fatal("old backup should be gone")
	}
	if _, err := os.Stat(freshBackup); err != nil {
		t.Fatal("fresh backup should remain")
	}
}

func TestDeleteAgedFiles(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "stale.txt")
	newPath := filepath.Join(dir, "fresh.txt")
	if err := os.WriteFile(oldPath, []byte("aaaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte("bb"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(oldPath, old, old); err != nil {
		t.Fatal(err)
	}
	deleted, reclaimed, err := deleteAgedFiles([]string{dir}, 7*24*time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 || reclaimed != 4 {
		t.Fatalf("deleted=%d reclaimed=%d", deleted, reclaimed)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatal("old file should be removed")
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatal("new file should remain")
	}
}
