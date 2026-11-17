package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultOpenRestyConfig(t *testing.T) {
	body, err := Render(DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"worker_processes auto;",
		"worker_connections 5120;",
		"client_max_body_size 50m;",
		"server_tokens off;",
		"gzip on;",
		"include /usr/local/openresty/nginx/conf/conf.d/*.conf;",
		"include /usr/local/openresty/nginx/conf/stream.d/*.conf;",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s\n%s", want, body)
		}
	}
	for _, gone := range []string{"1pwaf", "limit_conn_zone", "modules-enabled", "http.d", "fastcgi"} {
		if strings.Contains(body, gone) {
			t.Fatalf("unused config still present: %s", gone)
		}
	}
	bad := DefaultSettings()
	bad.ClientMaxBody = "big"
	if err := bad.Validate(); err == nil {
		t.Fatal("bad size accepted")
	}
}

func TestPrepareConfSkipsBrokenFile(t *testing.T) {
	root := t.TempDir()
	confDir := filepath.Join(root, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	broken := "include /usr/local/openresty/1pwaf/data/conf/waf.conf;\n"
	if err := os.WriteFile(filepath.Join(confDir, "nginx.conf"), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	official := "worker_processes auto;\ninclude /usr/local/openresty/nginx/conf/conf.d/*.conf;\n"
	if err := os.WriteFile(filepath.Join(confDir, "nginx.official.conf"), []byte(official), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := PrepareConf(root, DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(confDir, "nginx.official.conf") {
		t.Fatalf("got %s", got)
	}
	body, err := os.ReadFile(filepath.Join(confDir, "nginx.conf"))
	if err != nil || string(body) != broken {
		t.Fatalf("broken config was rewritten: %s", body)
	}
	binds := Binds(root, filepath.Join(root, "www"), got)
	mounted := false
	brokenMount := filepath.Join(confDir, "nginx.conf") + ":"
	for _, bind := range binds {
		if strings.HasPrefix(bind, got+":") {
			mounted = true
		}
		if strings.Contains(bind, brokenMount) {
			t.Fatalf("broken file is mounted: %s", bind)
		}
	}
	if !mounted {
		t.Fatal("official config is not mounted")
	}
}

func TestPrepareConfWritesDefault(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := PrepareConf(root, DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if got != ConfPath(root) {
		t.Fatalf("got %s", got)
	}
	body, err := os.ReadFile(got)
	if err != nil || strings.Contains(string(body), "1pwaf") || !strings.Contains(string(body), "worker_processes auto;") {
		t.Fatalf("%s", body)
	}
}

func TestOpenRestyLayout(t *testing.T) {
	root := t.TempDir()
	www := filepath.Join(root, "www")
	base := filepath.Join(root, "runtime")
	if err := EnsureLayout(base, www); err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	if err := SaveSettings(base, settings); err != nil {
		t.Fatal(err)
	}
	if err := WriteConf(ConfPath(base), settings); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadSettings(base)
	if err != nil || loaded.Image != DefaultImage || loaded.NetworkMode != "litepanel" {
		t.Fatalf("%+v %v", loaded, err)
	}
	if _, err := os.Stat(filepath.Join(www, "conf.d")); err != nil {
		t.Fatal(err)
	}
}
