package files

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZipRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "docs")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(src, "sub")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "b.txt"), []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive, err := Compress(src, "zip", "")
	if err != nil || filepath.Base(archive) != "docs.zip" {
		t.Fatalf("%s %v", archive, err)
	}
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	if err := Extract(archive); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(src, "sub", "b.txt"))
	if err != nil || string(body) != "world" {
		t.Fatalf("%q %v", body, err)
	}
	if _, err := Compress(src, "zip", ""); err != ErrExists {
		t.Fatalf("overwrite: %v", err)
	}
}

func TestTarGzRoundTrip(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive, err := Compress(file, "tar.gz", "note.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := Extract(archive); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(file)
	if err != nil || string(body) != "plain" {
		t.Fatalf("%q %v", body, err)
	}
}

func TestExtractRejectsZipSlip(t *testing.T) {
	dir := t.TempDir()
	inner := filepath.Join(dir, "box")
	if err := os.Mkdir(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(inner, "bad.zip")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	writer, err := zw.Create("../outside.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("nope")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Extract(archive); err == nil || !strings.Contains(err.Error(), "不合法") {
		t.Fatalf("slip: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "outside.txt")); !os.IsNotExist(err) {
		t.Fatal("file escaped the archive directory")
	}
}
