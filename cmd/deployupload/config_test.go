package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadDotEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	content := "DEPLOY_HOST=1.2.3.4\n# comment\nDEPLOY_USER=\"ubuntu\"\nDEPLOY_PASSWORD='x'\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := readDotEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	if m["DEPLOY_HOST"] != "1.2.3.4" || m["DEPLOY_USER"] != "ubuntu" || m["DEPLOY_PASSWORD"] != "x" {
		t.Fatalf("unexpected map: %#v", m)
	}
}

func TestPickAndShellQuote(t *testing.T) {
	if got := pick("a", "b", "c"); got != "a" {
		t.Fatalf("cli: %q", got)
	}
	if got := pick("", "b", "c"); got != "b" {
		t.Fatalf("env: %q", got)
	}
	if got := pick("", "", "c"); got != "c" {
		t.Fatalf("fallback: %q", got)
	}
	if got := shellQuote("a'b"); got != `'a'"'"'b'` {
		t.Fatalf("quote: %q", got)
	}
}

func TestBytesToLF(t *testing.T) {
	got := string(bytesToLF([]byte("a\r\nb\rc\n")))
	if got != "a\nb\nc\n" {
		t.Fatalf("got %q", got)
	}
}
