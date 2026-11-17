package dockerx

import (
	"os"
	"strings"
	"testing"

	"github.com/docker/docker/api/types/mount"
)

func TestNormalizeImage(t *testing.T) {
	got, err := NormalizeImage("nginx")
	if err != nil || got != "nginx:latest" {
		t.Fatalf("got %q err %v", got, err)
	}
	got, err = NormalizeImage("ghcr.io/org/app")
	if err != nil || got != "ghcr.io/org/app:latest" {
		t.Fatalf("got %q err %v", got, err)
	}
	got, err = NormalizeImage("redis:7")
	if err != nil || got != "redis:7" {
		t.Fatalf("got %q err %v", got, err)
	}
	if _, err := NormalizeImage("  "); err == nil {
		t.Fatal("expected error")
	}
}

func TestParsePort(t *testing.T) {
	p, err := ParsePort("8080:80")
	if err != nil || p.hostPort != "8080" || string(p.port) != "80/tcp" {
		t.Fatalf("%+v %v", p, err)
	}
	p, err = ParsePort("127.0.0.1:53:53/udp")
	if err != nil || p.hostIP != "127.0.0.1" || string(p.port) != "53/udp" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := ParsePort("80"); err == nil {
		t.Fatal("expected error")
	}
}

func TestParseMount(t *testing.T) {
	m, err := ParseMount("/data/html:/usr/share/nginx/html:ro")
	if err != nil || m.Type != mount.TypeBind || !m.ReadOnly || m.Target != "/usr/share/nginx/html" {
		t.Fatalf("%+v %v", m, err)
	}
	if m.BindOptions == nil || !m.BindOptions.CreateMountpoint {
		t.Fatal("bind should request create mountpoint")
	}
	m, err = ParseMount("app_data:/var/lib/app")
	if err != nil || m.Type != mount.TypeVolume || m.Source != "app_data" {
		t.Fatalf("%+v %v", m, err)
	}
	if _, err := ParseMount("only-one"); err == nil {
		t.Fatal("expected error")
	}
}

func TestEnsureBindMountsCreatesMissingDir(t *testing.T) {
	root := t.TempDir()
	missing := root + "/new-data"
	mounts := []mount.Mount{{Type: mount.TypeBind, Source: missing, Target: "/app"}}
	if err := ensureBindMounts(mounts); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(missing)
	if err != nil || !info.IsDir() {
		t.Fatalf("dir not created: %v", err)
	}
	file := root + "/file.txt"
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureBindMounts([]mount.Mount{{Type: mount.TypeBind, Source: file, Target: "/etc/localtime", ReadOnly: true}}); err != nil {
		t.Fatalf("file bind should be allowed: %v", err)
	}
}

func TestParseEnvAndName(t *testing.T) {
	if _, err := ParseEnv("TZ=Asia/Shanghai"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseEnv("BAD"); err == nil {
		t.Fatal("expected error")
	}
	if !ValidName("web_1") || ValidName("-bad") || ValidName("") {
		t.Fatal("name check failed")
	}
	if err := ParseSubnet("172.20.0.0/16", "172.20.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := ParseSubnet("172.20.0.0/16", "10.0.0.1"); err == nil {
		t.Fatal("expected gateway error")
	}
	if !strings.Contains(strings.Join(Lines("a\n\n#c\nb"), ","), "a,b") {
		t.Fatal("lines")
	}
}
