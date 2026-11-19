package dockerx

import (
	"strings"
	"testing"
)

func TestRegistryFromImage(t *testing.T) {
	if got := RegistryFromImage("nginx:alpine"); got != "https://index.docker.io/v1/" {
		t.Fatalf("docker hub: %q", got)
	}
	if got := RegistryFromImage("ghcr.io/org/app:1"); got != "ghcr.io" {
		t.Fatalf("ghcr: %q", got)
	}
	if got := RegistryFromImage("registry.example.com:5000/app:1"); got != "registry.example.com:5000" {
		t.Fatalf("custom: %q", got)
	}
}

func TestExportFileName(t *testing.T) {
	if got := ExportFileName("ghcr.io/org/app:1.2"); got != "ghcr.io_org_app_1.2.tar" {
		t.Fatalf("%q", got)
	}
	if got := ExportFileName("<none>"); !strings.HasSuffix(got, ".tar") {
		t.Fatalf("%q", got)
	}
}
