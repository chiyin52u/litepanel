package server

import (
	"testing"
	"time"
)

func TestParseDockerLogTime(t *testing.T) {
	ts := parseDockerLogTime("2026-03-01T12:00:00.123456789Z hello")
	if ts.IsZero() || ts.Year() != 2026 {
		t.Fatalf("got %v", ts)
	}
	if !parseDockerLogTime("not-a-time").IsZero() {
		t.Fatal("expected zero")
	}
}

func TestFilterLogsSince(t *testing.T) {
	cut := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC).Format(time.RFC3339)
	raw := "2026-03-01T11:59:00Z old\n2026-03-01T12:00:01Z new\nnonsense"
	got := filterLogsSince(raw, cut)
	if got != "2026-03-01T12:00:01Z new\nnonsense" {
		t.Fatalf("got %q", got)
	}
	if filterLogsSince("", cut) != "（暂无日志）" && filterLogsSince("2026-03-01T11:00:00Z only", cut) != "（暂无日志）" {
		// second case should drop all dated lines before cut
	}
	if filterLogsSince("2026-03-01T11:00:00Z only", cut) != "（暂无日志）" {
		t.Fatalf("expected empty view, got %q", filterLogsSince("2026-03-01T11:00:00Z only", cut))
	}
}
