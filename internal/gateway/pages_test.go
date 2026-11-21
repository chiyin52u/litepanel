package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureDefaultPages(t *testing.T) {
	root := t.TempDir()
	if err := EnsureDefaultPages(root); err != nil {
		t.Fatal(err)
	}
	paths := DefaultPagePaths(root)
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(body), "<!DOCTYPE html>") {
			t.Fatalf("%s: %v %q", path, err, body)
		}
	}
	conf := filepath.Join(root, "conf", "default", "00-default.conf")
	body, err := os.ReadFile(conf)
	if err != nil || !strings.Contains(string(body), "default_server") {
		t.Fatalf("default conf: %v %q", err, body)
	}
	// second call must not overwrite edits
	if err := os.WriteFile(paths["index"], []byte("custom"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDefaultPages(root); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(paths["index"])
	if string(got) != "custom" {
		t.Fatalf("overwrote user page: %q", got)
	}
}

func TestEnsureStaticPages(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "site")
	if err := EnsureStaticPages(dir, "app.example.com"); err != nil {
		t.Fatal(err)
	}
	paths := StaticPagePaths(dir)
	index, err := os.ReadFile(paths["index"])
	if err != nil || !strings.Contains(string(index), "app.example.com") {
		t.Fatalf("index: %v %q", err, index)
	}
	if _, err := os.Stat(paths["notFound"]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths["error"]); err != nil {
		t.Fatal(err)
	}
}

func TestStaticAppErrorPages(t *testing.T) {
	plain := staticApp("/www/sites/a/index", false, Options{}, "")
	for _, want := range []string{"error_page 404 /404.html;", "error_page 500 502 503 504 /50x.html;", "location = /404.html"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in\n%s", want, plain)
		}
	}
	spa := staticApp("/www/sites/a/index", false, Options{SPA: true}, "")
	if !strings.Contains(spa, "error_page 404 /index.html;") || strings.Contains(spa, "error_page 404 /404.html;") {
		t.Fatalf("spa 404 wrong\n%s", spa)
	}
}
