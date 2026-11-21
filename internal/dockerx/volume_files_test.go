package dockerx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveVolumePath(t *testing.T) {
	root := t.TempDir()
	got, err := ResolveVolumePath(root, "")
	if err != nil || got != filepath.Clean(root) {
		t.Fatalf("root %q %v", got, err)
	}
	got, err = ResolveVolumePath(root, "a/b")
	if err != nil || got != filepath.Join(root, "a", "b") {
		t.Fatalf("nested %q %v", got, err)
	}
	if _, err := ResolveVolumePath(root, "../x"); err == nil {
		t.Fatal("expected escape rejection")
	}
	if _, err := ResolveVolumePath(root, "a/../../x"); err == nil {
		t.Fatal("expected nested escape rejection")
	}
}

func TestListVolumeDir(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	listing, err := ListVolumeDir(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if listing.Path != "" || listing.Parent != "" {
		t.Fatalf("path %#v", listing)
	}
	names := map[string]bool{}
	for _, item := range listing.Items {
		names[item.Name] = true
		if filepath.IsAbs(item.Path) {
			t.Fatalf("want relative path, got %s", item.Path)
		}
	}
	if !names["a.txt"] || !names["sub"] {
		t.Fatalf("items %#v", listing.Items)
	}
}

func TestExportVolumeTarGz(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "x.txt"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "vol.tar.gz")
	if err := ExportVolumeTarGz(root, dest, nil); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dest)
	if err != nil || st.Size() == 0 {
		t.Fatalf("dest %#v %v", st, err)
	}
}
