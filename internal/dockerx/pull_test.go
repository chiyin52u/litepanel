package dockerx

import "testing"

func TestFormatPull(t *testing.T) {
	text, fatal := formatPull(pullMessage{ID: "abc", Status: "Downloading", Progress: "1MB/10MB"})
	if fatal || text != "abc Downloading 1MB/10MB" {
		t.Fatalf("%q %v", text, fatal)
	}
	text, fatal = formatPull(pullMessage{Error: "拉取被拒绝"})
	if !fatal || text != "拉取被拒绝" {
		t.Fatalf("%q %v", text, fatal)
	}
	if !pullBusy("Extracting") || pullBusy("Pull complete") {
		t.Fatal("busy status")
	}
}
