package files

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDefaultRoot(t *testing.T) {
	root := DefaultRoot()
	if runtime.GOOS == "windows" {
		if root != `C:\` {
			t.Fatalf("windows root %q", root)
		}
		return
	}
	if root != "/opt" {
		t.Fatalf("linux root %q", root)
	}
}

func TestIsImageName(t *testing.T) {
	if !IsImageName("a.PNG") || !IsImageName("x.webp") || IsImageName("a.txt") || IsImageName("clip.mp4") {
		t.Fatal("image name detection failed")
	}
}

func TestCleanAndJoin(t *testing.T) {
	dir := t.TempDir()
	got, err := Clean(dir)
	if err != nil || got != filepath.Clean(dir) {
		t.Fatalf("clean %q %v", got, err)
	}
	if _, err := Clean("relative/path"); err == nil {
		t.Fatal("relative path should fail")
	}
	if err := ValidName(".."); err == nil || ValidName(`a/b`) == nil || ValidName(`a\b`) == nil {
		t.Fatal("bad names accepted")
	}
	dst, err := Join(dir, "note.txt")
	if err != nil || dst != filepath.Join(dir, "note.txt") {
		t.Fatalf("join %q %v", dst, err)
	}
	if _, err := Join(dir, "../secret"); err == nil {
		t.Fatal("traversal accepted")
	}
}

func TestListCreateAndRemove(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "docs")
	if err := Mkdir(sub); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "a.txt")
	if err := Create(file, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := Create(file, "x"); err != ErrExists {
		t.Fatalf("exists: %v", err)
	}
	text, err := ReadText(file)
	if err != nil || text != "hello" {
		t.Fatalf("read %q %v", text, err)
	}
	if err := WriteText(file, "world"); err != nil {
		t.Fatal(err)
	}
	list, err := List(sub)
	if err != nil || len(list.Items) != 1 || list.Items[0].Name != "a.txt" {
		t.Fatalf("%+v %v", list, err)
	}
	if err := Rename(file, "b.txt"); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(sub, "b.txt"))
	if err != nil || string(body) != "world" {
		t.Fatalf("renamed content %q %v", body, err)
	}
	if err := Remove(sub); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sub); !os.IsNotExist(err) {
		t.Fatal("dir still exists")
	}
}

func TestSaveUploadLimit(t *testing.T) {
	dir := t.TempDir()
	err := SaveUpload(dir, "big.bin", strings.NewReader(strings.Repeat("a", 8)), true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "big.bin"))
	if err != nil || string(got) != "aaaaaaaa" {
		t.Fatalf("%q %v", got, err)
	}
	if err := SaveUpload(dir, "big.bin", strings.NewReader("b"), false); err != ErrExists {
		t.Fatalf("overwrite guard: %v", err)
	}
}
