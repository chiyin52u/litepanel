package main

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsReleaseArtifact(t *testing.T) {
	keep := []string{"notes.txt", "litepanel", "data.db"}
	drop := []string{
		"SHA256SUMS",
		".stage",
		"bootstrap.sh",
		"litepanel-linux-amd64",
		"litepanel-0.5.97-linux-arm64.tar.gz",
		"litepanel-0.5.98-linux-amd64.tar.gz",
	}
	for _, name := range keep {
		if isReleaseArtifact(name) {
			t.Fatalf("kept %s", name)
		}
	}
	for _, name := range drop {
		if !isReleaseArtifact(name) {
			t.Fatalf("kept artifact %s", name)
		}
	}
}

func TestCleanDist(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"SHA256SUMS", "litepanel-0.5.1-linux-amd64.tar.gz", "keep.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := cleanDist(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 2 {
		t.Fatalf("removed %#v", removed)
	}
	if _, err := os.Stat(filepath.Join(dir, "keep.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "SHA256SUMS")); !os.IsNotExist(err) {
		t.Fatal("checksum still present")
	}
}

func TestWriteArchiveAndSums(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	boot := filepath.Join(dir, "bootstrap.sh")
	if err := os.WriteFile(bin, []byte("panel-bytes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(boot, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	name := "litepanel-0.5.98-linux-amd64.tar.gz"
	dst := filepath.Join(dir, name)
	if err := writeArchive(dst, "0.5.98", "amd64", bin, boot); err != nil {
		t.Fatal(err)
	}
	got := archiveNames(t, dst)
	want := []string{
		"litepanel-0.5.98-linux-amd64/",
		"litepanel-0.5.98-linux-amd64/litepanel",
		"litepanel-0.5.98-linux-amd64/bootstrap.sh",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("names %#v", got)
	}
	if err := writeSums(dir, []string{name}); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(text))
	if !strings.HasSuffix(line, "  "+name) || len(strings.Fields(line)) != 2 {
		t.Fatalf("sum line %q", text)
	}
}

func archiveNames(t *testing.T, path string) []string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, hdr.Name)
	}
}
