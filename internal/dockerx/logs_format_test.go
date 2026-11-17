package dockerx

import (
	"strings"
	"testing"
)

func TestFormatContainerLogTimestamps(t *testing.T) {
	in := "2026-11-14T01:34:14.458544517Z /docker-entrypoint.sh: ready\n" +
		"2026-11-14T01:34:14.516210666Z 2026/11/14 09:34:14 [notice] nginx started\n" +
		"no-timestamp line\n"
	got := formatContainerLogTimestamps(in)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines %#v", lines)
	}
	if !strings.HasPrefix(lines[0], "2026-11-14 09:34:14 ") {
		t.Fatalf("line0 %q", lines[0])
	}
	if !strings.Contains(lines[0], "/docker-entrypoint.sh: ready") {
		t.Fatalf("line0 body %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "2026-11-14 09:34:14 ") {
		t.Fatalf("line1 %q", lines[1])
	}
	if lines[2] != "no-timestamp line" {
		t.Fatalf("line2 %q", lines[2])
	}
}
