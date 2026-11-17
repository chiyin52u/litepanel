package dockerx

import "testing"

func TestExecArgvVariants(t *testing.T) {
	got := execArgvVariants("ls -la | head", false)
	if len(got) < 2 || got[0][0] != "sh" || got[0][2] != "ls -la | head" {
		t.Fatalf("%#v", got)
	}
	raw := execArgvVariants("ls -la", true)
	if len(raw) != 1 || raw[0][0] != "ls" || raw[0][1] != "-la" {
		t.Fatalf("%#v", raw)
	}
}
