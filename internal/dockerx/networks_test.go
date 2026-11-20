package dockerx

import "testing"

func TestStripCIDR(t *testing.T) {
	if got := stripCIDR("172.18.0.5/16"); got != "172.18.0.5" {
		t.Fatalf("%q", got)
	}
	if got := stripCIDR("10.0.0.1"); got != "10.0.0.1" {
		t.Fatalf("%q", got)
	}
	if got := stripCIDR(""); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestShortID(t *testing.T) {
	if got := shortID("abcdef0123456789"); got != "abcdef012345" {
		t.Fatalf("%q", got)
	}
}
