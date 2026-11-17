package dockerx

import (
	"strings"
	"testing"
)

func TestEnsureTimezone(t *testing.T) {
	got := EnsureTimezone(nil)
	if len(got) != 1 || got[0] != "TZ=Asia/Shanghai" {
		t.Fatalf("%v", got)
	}
	keep := EnsureTimezone([]string{"FOO=1", "TZ=UTC"})
	if strings.Join(keep, ",") != "FOO=1,TZ=UTC" {
		t.Fatalf("%v", keep)
	}
}

func TestBuildCreateAddsTimezone(t *testing.T) {
	cfg, host, _, err := buildCreate(CreateSpec{
		Image:   "nginx:alpine",
		Network: "litepanel",
		Env:     []string{"FOO=1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if envValue(cfg.Env, "TZ") != "Asia/Shanghai" {
		t.Fatalf("env %#v", cfg.Env)
	}
	_ = host
}
