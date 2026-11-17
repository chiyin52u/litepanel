package compose

import (
	"strings"
	"testing"
)

func TestOmitImageDefaults(t *testing.T) {
	item := ExportContainer{
		Env:        []string{"PATH=/usr/bin", "MYSQL_ROOT_PASSWORD=secret"},
		Cmd:        []string{"mysqld"},
		Entrypoint: []string{"docker-entrypoint.sh"},
	}
	OmitImageDefaults(&item, ExportContainer{
		Env:        []string{"PATH=/usr/bin", "MYSQL_MAJOR=5.7"},
		Cmd:        []string{"mysqld"},
		Entrypoint: []string{"docker-entrypoint.sh"},
	})
	if len(item.Env) != 1 || item.Env[0] != "MYSQL_ROOT_PASSWORD=secret" {
		t.Fatalf("env = %#v", item.Env)
	}
	if item.Cmd != nil || item.Entrypoint != nil {
		t.Fatal("image command was kept")
	}
}

func TestRenderCompose(t *testing.T) {
	text, err := Render([]ExportContainer{
		{
			Name: "Web API", Image: "app:1.2", Restart: "unless-stopped",
			Env:   []string{"TZ=Asia/Shanghai", "MSG=a:b"},
			Ports: []ExportPort{{Public: 8088, Private: 8080, Type: "tcp"}},
			Mounts: []ExportMount{
				{Type: "bind", Source: "/data/app", Destination: "/app", RW: true},
				{Type: "volume", Name: "app_data", Destination: "/var/lib/app", RW: false},
			},
			Networks: []string{"bridge", "appnet"},
			Cmd:      []string{"server", "--port", "8080"},
		},
		{
			Name: "cache", Image: "redis:7", NetworkMode: "host",
		},
		{
			Name: "db", Image: "mysql:5.7", Networks: []string{"bridge"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"container_name: \"Web API\"",
		"image: \"app:1.2\"",
		`TZ: Asia/Shanghai`,
		`MSG: "a:b"`,
		`"8088:8080"`,
		`"/data/app:/app"`,
		`"app_data:/var/lib/app:ro"`,
		"appnet:\n    external: true",
		"network_mode: host",
		"- litepanel",
		"litepanel:\n    external: true",
		"- server",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q\n%s", want, text)
		}
	}
	cache := text[strings.Index(text, "\n  cache:"):strings.Index(text, "\nnetworks:")]
	if strings.Contains(cache, "ports:") {
		t.Fatal("host network should not publish ports")
	}
	if strings.Contains(text, "- bridge") || strings.Contains(text, "\n  bridge:") {
		t.Fatalf("builtin bridge was exported\n%s", text)
	}
	if _, err := Render(nil); err == nil {
		t.Fatal("empty export accepted")
	}
}
