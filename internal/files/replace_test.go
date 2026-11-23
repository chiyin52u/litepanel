package files

import (
	"archive/zip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeTestZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	for name, body := range files {
		writer, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestReplaceDirFromZip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "site")
	if err := os.MkdirAll(filepath.Join(dir, "old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("gone"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "site.zip")
	writeTestZip(t, archive, map[string]string{
		"index.html":       "<h1>new</h1>",
		"assets/app.js":    "console.log(1)",
		"__MACOSX/._index": "junk",
		"assets/.DS_Store": "junk",
	})
	if err := ReplaceDirFromZip(dir, archive); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil || string(body) != "<h1>new</h1>" {
		t.Fatalf("index %q %v", body, err)
	}
	script, err := os.ReadFile(filepath.Join(dir, "assets", "app.js"))
	if err != nil || string(script) != "console.log(1)" {
		t.Fatalf("script %q %v", script, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); !os.IsNotExist(err) {
		t.Fatal("old file still present")
	}
	if _, err := os.Stat(filepath.Join(dir, "__MACOSX")); !os.IsNotExist(err) {
		t.Fatal("macos junk extracted")
	}
	if _, err := os.Stat(filepath.Join(dir, "assets", ".DS_Store")); !os.IsNotExist(err) {
		t.Fatal("ds_store extracted")
	}
	parent := filepath.Dir(dir)
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".litepanel-") {
			t.Fatalf("leftover %s", entry.Name())
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm()&0o755 != 0o755 {
			t.Fatalf("dir mode %v %v", info, err)
		}
	}
}

func TestReplaceDirFromZipKeepsOriginalOnBadArchive(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "site")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("stay"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(root, "bad.zip")
	out, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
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
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceDirFromZip(dir, archive); err == nil || !strings.Contains(err.Error(), "不合法") {
		t.Fatalf("slip: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "keep.txt"))
	if err != nil || string(body) != "stay" {
		t.Fatalf("original changed %q %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(root, "outside.txt")); !os.IsNotExist(err) {
		t.Fatal("zip escaped the site directory")
	}

	linkZip := filepath.Join(root, "link.zip")
	linkFile, err := os.Create(linkZip)
	if err != nil {
		t.Fatal(err)
	}
	linkWriter := zip.NewWriter(linkFile)
	header := &zip.FileHeader{Name: "link"}
	header.SetMode(os.ModeSymlink | 0o777)
	link, err := linkWriter.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := link.Write([]byte("keep.txt")); err != nil {
		t.Fatal(err)
	}
	if err := linkWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := linkFile.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceDirFromZip(dir, linkZip); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("symlink: %v", err)
	}

	empty := filepath.Join(root, "empty.zip")
	writeTestZip(t, empty, map[string]string{})
	if err := ReplaceDirFromZip(dir, empty); err == nil || !strings.Contains(err.Error(), "没有文件") {
		t.Fatalf("empty: %v", err)
	}
	plain := filepath.Join(root, "note.txt")
	if err := os.WriteFile(plain, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceDirFromZip(dir, plain); err == nil || !strings.Contains(err.Error(), "无法读取") {
		t.Fatalf("plain: %v", err)
	}
	body, err = os.ReadFile(filepath.Join(dir, "keep.txt"))
	if err != nil || string(body) != "stay" {
		t.Fatalf("original changed after bad files %q %v", body, err)
	}
}
