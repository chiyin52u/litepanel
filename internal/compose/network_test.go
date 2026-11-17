package compose

import (
	"strings"
	"testing"
)

func TestFixBuiltinBridgeNetwork(t *testing.T) {
	in := "services:\n  mysql:\n    image: mysql:5.7.44\n    networks:\n      - bridge\nnetworks:\n  bridge:\n    external: true\n"
	out, changed, err := FixNetworks(in)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v\n%s", changed, err, out)
	}
	if strings.Contains(out, "bridge:") || strings.Contains(out, "- bridge") {
		t.Fatalf("builtin bridge kept\n%s", out)
	}
	for _, want := range []string{"- litepanel", "litepanel:", "external: true"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s\n%s", want, out)
		}
	}
}

func TestFixKeepsCustomNetwork(t *testing.T) {
	in := "services:\n  redis:\n    image: redis:8\n    networks:\n      - appnet\n      - bridge\nnetworks:\n  appnet:\n    external: true\n  bridge:\n    external: true\n"
	out, changed, err := FixNetworks(in)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v\n%s", changed, err, out)
	}
	if strings.Contains(out, "bridge") || strings.Contains(out, "\n  panel:") {
		t.Fatalf("custom network was rewritten\n%s", out)
	}
	if !strings.Contains(out, "external: true") || !strings.Contains(out, "- appnet") || !strings.Contains(out, "- litepanel") {
		t.Fatalf("%s", out)
	}
}

func TestFixLeavesHostMode(t *testing.T) {
	in := "services:\n  gateway:\n    image: openresty:latest\n    network_mode: host\n"
	out, changed, err := FixNetworks(in)
	if err != nil || changed || out != in {
		t.Fatalf("changed=%v err=%v\n%s", changed, err, out)
	}
}
