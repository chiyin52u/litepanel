package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaveUploadRejectsInvalidArchive(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{DataDir: dir, BackupsDir: filepath.Join(dir, "backups")}
	_, err := SaveUpload(paths, "bad.tar.gz", strings.NewReader("not-a-tar"))
	if err == nil {
		t.Fatal("expected invalid archive rejection")
	}
}

func TestSaveUploadAcceptsManifest(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{DataDir: dir, BackupsDir: filepath.Join(dir, "backups")}
	manifest := Manifest{
		FormatVersion: FormatVersion,
		ID:            "demo-backup",
		CreatedAt:     time.Now().UTC(),
		PanelVersion:  "test",
		Includes:      Includes{Gateway: true},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o644, Size: int64(len(raw))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := SaveUpload(paths, "demo-backup.tar.gz", bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "demo-backup" {
		t.Fatalf("id %q", info.ID)
	}
	if _, err := os.Stat(info.Path); err != nil {
		t.Fatal(err)
	}
	got, err := Inspect(paths, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Manifest.Includes.Gateway {
		t.Fatal("expected gateway include")
	}
}

func TestDeleteRejectsBadID(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{DataDir: dir, BackupsDir: filepath.Join(dir, "backups")}
	if err := Delete(paths, "../x"); err == nil {
		t.Fatal("expected bad id rejection")
	}
}
