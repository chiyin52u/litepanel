package compose

import "testing"

func TestValidName(t *testing.T) {
	ok := []string{"export", "export_test", "a1", "web-api", "x"}
	for _, name := range ok {
		if !validName(name) {
			t.Fatalf("expected ok: %q", name)
		}
	}
	bad := []string{"", "Export", "exportTest", "-bad", "_bad", "has space", "a/b", stringsRepeat("a", 64)}
	for _, name := range bad {
		if validName(name) {
			t.Fatalf("expected reject: %q", name)
		}
	}
}

func stringsRepeat(s string, n int) string {
	out := make([]byte, 0, n*len(s))
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}
