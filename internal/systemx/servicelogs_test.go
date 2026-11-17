package systemx

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFindServiceLog(t *testing.T) {
	info, ok := FindServiceLog("litepanel")
	if !ok || info.Source != "journal" || !info.Clearable {
		t.Fatalf("litepanel: %+v ok=%v", info, ok)
	}
	if _, ok := FindServiceLog("nope"); ok {
		t.Fatal("expected missing")
	}
}

func TestJournalUnit(t *testing.T) {
	if got := JournalUnit("docker"); got != "docker" {
		t.Fatalf("docker unit: %q", got)
	}
	t.Setenv("PANEL_JOURNAL_UNIT", "custom-panel")
	if got := JournalUnit("litepanel"); got != "custom-panel" {
		t.Fatalf("env unit: %q", got)
	}
}

func TestLogMarkRoundTrip(t *testing.T) {
	dir := t.TempDir()
	when := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	if err := WriteLogMark(dir, "litepanel", when); err != nil {
		t.Fatal(err)
	}
	got := ReadLogMark(dir, "litepanel")
	if got != when.Format(time.RFC3339) {
		t.Fatalf("mark=%q", got)
	}
	path := LogMarkPath(dir, "litepanel")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := ClearLogMark(dir, "litepanel"); err != nil {
		t.Fatal(err)
	}
	if ReadLogMark(dir, "litepanel") != "" {
		t.Fatal("expected empty after clear")
	}
	if filepath.Base(path) != "litepanel.since" {
		t.Fatalf("path base=%s", filepath.Base(path))
	}
}
