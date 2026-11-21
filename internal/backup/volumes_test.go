package backup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreVolumesCopyTree(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(work, "volumes", "app_data")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "mount")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(src, dest); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dest, "a.txt"))
	if err != nil || string(body) != "hello" {
		t.Fatalf("body %q %v", body, err)
	}
}
