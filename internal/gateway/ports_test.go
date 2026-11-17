package gateway

import (
	"strings"
	"testing"
)

func TestResolvedPublishPortsAlwaysHasHTTP(t *testing.T) {
	s := DefaultSettings()
	got, err := s.ResolvedPublishPorts()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "80/tcp,443/tcp" {
		t.Fatalf("got %v", got)
	}
}

func TestResolvedPublishPortsRangeAndUDP(t *testing.T) {
	s := DefaultSettings()
	s.PublishPorts = "10000-10002, 53/udp\n8443"
	got, err := s.ResolvedPublishPorts()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"53/udp", "80/tcp", "443/tcp", "8443/tcp", "10000/tcp", "10001/tcp", "10002/tcp"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestResolvedPublishPortsLargeRange(t *testing.T) {
	s := DefaultSettings()
	s.PublishPorts = "10000-20000"
	got, err := s.ResolvedPublishPorts()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10003 { // 10001 + 80 + 443
		t.Fatalf("len=%d", len(got))
	}
	if got[0] != "80/tcp" || got[1] != "443/tcp" || got[2] != "10000/tcp" || got[len(got)-1] != "20000/tcp" {
		t.Fatalf("edges %v ... %v", got[:3], got[len(got)-1])
	}
}

func TestPublishPortsValidation(t *testing.T) {
	s := DefaultSettings()
	s.PublishPorts = "0-10"
	if err := s.Validate(); err == nil {
		t.Fatal("expected invalid range")
	}
	s.PublishPorts = "10000-20000/udp"
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.PublishPorts = "abc"
	if err := s.Validate(); err == nil {
		t.Fatal("expected bad token")
	}
}

func TestPublishPortAllowed(t *testing.T) {
	if !PublishPortAllowed("10000-10010, 53/udp", 10005, "tcp") {
		t.Fatal("range tcp")
	}
	if PublishPortAllowed("10000-10010", 53, "udp") {
		t.Fatal("udp not published")
	}
	if !PublishPortAllowed("53/udp", 53, "udp") {
		t.Fatal("udp exact")
	}
	if !PublishPortAllowed("", 80, "tcp") || !PublishPortAllowed("", 443, "tcp") {
		t.Fatal("fixed ports")
	}
	if PublishPortAllowed("", 13306, "tcp") {
		t.Fatal("empty extras should reject stream ports")
	}
	hint := PublishPortsHint("10000-20000\n8443")
	if hint == "" || !strings.Contains(hint, "10000-20000") {
		t.Fatal(hint)
	}
}

func TestNormalizePublishPorts(t *testing.T) {
	got := NormalizePublishPorts(" 10000-20000, 8443;\n53/udp ")
	if got != "10000-20000\n8443\n53/udp" {
		t.Fatalf("%q", got)
	}
}
