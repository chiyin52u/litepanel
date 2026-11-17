package files

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestChunkUploadRoundTrip(t *testing.T) {
	dataDir := t.TempDir()
	dest := filepath.Join(dataDir, "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("abcdefgh"), 1024*200) // ~1.6MB
	init, err := InitChunk(dataDir, dest, "demo.bin", int64(len(payload)), false)
	if err != nil {
		t.Fatal(err)
	}
	if init.Chunks < 1 || init.ChunkSize <= 0 {
		t.Fatalf("%#v", init)
	}
	for i := 0; i < init.Chunks; i++ {
		start := i * int(init.ChunkSize)
		end := start + int(init.ChunkSize)
		if end > len(payload) {
			end = len(payload)
		}
		part := payload[start:end]
		if err := WriteChunk(dataDir, init.ID, i, bytes.NewReader(part), int64(len(part))); err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
	}
	if err := CompleteChunk(dataDir, init.ID); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "demo.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("size got %d want %d", len(got), len(payload))
	}
	if _, err := os.Stat(filepath.Join(UploadsRoot(dataDir), init.ID)); !os.IsNotExist(err) {
		t.Fatal("session should be removed")
	}
}

func TestChunkRejectExists(t *testing.T) {
	dataDir := t.TempDir()
	dest := filepath.Join(dataDir, "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InitChunk(dataDir, dest, "a.txt", 1, false); err != ErrExists {
		t.Fatalf("want ErrExists got %v", err)
	}
	init, err := InitChunk(dataDir, dest, "a.txt", 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteChunk(dataDir, init.ID, 0, bytes.NewReader([]byte("abc")), 3); err != nil {
		t.Fatal(err)
	}
	if err := CompleteChunk(dataDir, init.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dest, "a.txt"))
	if string(got) != "abc" {
		t.Fatalf("%q", got)
	}
}
