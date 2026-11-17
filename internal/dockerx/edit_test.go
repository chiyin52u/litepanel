package dockerx

import (
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/go-connections/nat"
)

func TestFormatPortsAndMounts(t *testing.T) {
	lines := FormatPorts([]Port{
		{IP: "0.0.0.0", Private: 80, Public: 8088, Type: "tcp"},
		{IP: "::", Private: 80, Public: 8088, Type: "tcp"},
		{Private: 443, Type: "tcp"},
	})
	if len(lines) != 1 || lines[0] != "8088:80" {
		t.Fatalf("ports %#v", lines)
	}
	mounts := FormatMounts([]MountInfo{
		{Type: "bind", Source: "/data/www", Destination: "/usr/share/nginx/html", RW: true},
		{Type: "volume", Name: "pgdata", Source: "/var/lib/docker/volumes/pgdata/_data", Destination: "/var/lib/postgresql/data", RW: false},
	})
	if len(mounts) != 2 || mounts[0] != "/data/www:/usr/share/nginx/html" || mounts[1] != "pgdata:/var/lib/postgresql/data:ro" {
		t.Fatalf("mounts %#v", mounts)
	}
}

func TestPlanEditKeepsCustomAddress(t *testing.T) {
	spec, err := planEdit(container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{Name: "/web-ui"},
		Config:            &container.Config{Image: "registry.example/web:latest", Labels: map[string]string{"app": "web"}},
		NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{
			"litepanel": {IPAddress: "172.20.0.5", Aliases: []string{"web-ui"}},
		}},
	}, EditSpec{
		Name: "web-ui", Image: "registry.example/web:latest", Restart: "unless-stopped",
		Networks: []string{"litepanel"}, Start: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if spec.primary != "litepanel" {
		t.Fatalf("primary %s", spec.primary)
	}
	if spec.endpoints["litepanel"].IPAMConfig != nil {
		t.Fatalf("must not pin IP: %#v", spec.endpoints["litepanel"])
	}
	if spec.cfg.Labels["app"] != "web" || !spec.running || spec.previous != "web-ui" {
		t.Fatalf("spec labels or name")
	}
}

func TestPlanEditHostMode(t *testing.T) {
	spec, err := planEdit(container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{Name: "/tool"},
		Config:            &container.Config{Image: "alpine:3"},
	}, EditSpec{Name: "tool", Image: "alpine:3", Restart: "no", NetworkMode: "host"})
	if err != nil {
		t.Fatal(err)
	}
	if string(spec.host.NetworkMode) != "host" || len(spec.endpoints) != 0 {
		t.Fatalf("mode %s endpoints %d", spec.host.NetworkMode, len(spec.endpoints))
	}
}

func TestPlanEditResourcesAndHealth(t *testing.T) {
	spec, err := planEdit(container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{Name: "/app"},
		Config:            &container.Config{Image: "nginx:alpine"},
	}, EditSpec{
		Name: "app", Image: "nginx:alpine", Restart: "unless-stopped", NetworkMode: "host",
		MemoryMB: 512, CPUMillis: 1000,
		Health: HealthEdit{Test: "curl -f http://127.0.0.1/ || exit 1", IntervalSec: 20, TimeoutSec: 5, Retries: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if spec.host.Memory != 512*1024*1024 || spec.host.NanoCPUs != 1e9 {
		t.Fatalf("resources %+v", spec.host.Resources)
	}
	if spec.cfg.Healthcheck == nil || spec.cfg.Healthcheck.Test[0] != "CMD-SHELL" || spec.cfg.Healthcheck.Retries != 2 {
		t.Fatalf("health %+v", spec.cfg.Healthcheck)
	}
}

func TestEditNeedsRecreateAndSameHealth(t *testing.T) {
	snap := editSnapshot{
		Name: "web", Image: "nginx:alpine", Restart: "unless-stopped", NetworkMode: "networks",
		Networks: []string{"litepanel"}, Ports: []string{"8080:80"}, Env: []string{"TZ=Asia/Shanghai"},
	}
	edit := normalizeEditSpec(EditSpec{
		Name: "web", Image: "nginx:alpine", Restart: "always", NetworkMode: "networks",
		Networks: []string{"litepanel"}, Ports: []string{"8080:80"}, Env: []string{"TZ=Asia/Shanghai"},
		MemoryMB: 256, Start: true,
	}, snap)
	if editNeedsRecreate(snap, edit) {
		t.Fatal("resource-only change should not recreate")
	}
	edit.Ports = []string{"127.0.0.1:8080:80"}
	if !editNeedsRecreate(snap, edit) {
		t.Fatal("port change should recreate")
	}
	if !sameHealth(HealthEdit{}, HealthEdit{IntervalSec: 30}) {
		t.Fatal("empty health should match")
	}
}

func TestFormatPortBindingsAndRewrite(t *testing.T) {
	lines := FormatPortBindings(nat.PortMap{
		"80/tcp": {{HostIP: "127.0.0.1", HostPort: "8080"}},
		"53/udp": {{HostPort: "53"}},
	})
	if len(lines) != 2 || lines[0] != "53:53/udp" || lines[1] != "127.0.0.1:8080:80" {
		t.Fatalf("%#v", lines)
	}
}

func TestApplyDatabaseSecretAndPort(t *testing.T) {
	spec := recreateSpec{cfg: &container.Config{Env: []string{"MYSQL_ROOT_PASSWORD=old", "MYSQL_DATABASE=shop"}, Cmd: []string{"--character-set-server=utf8mb4"}}, host: &container.HostConfig{}}
	applyDatabaseSecret(&spec, "mysql", "new-pass")
	if spec.cfg.Env[0] != "MYSQL_ROOT_PASSWORD=new-pass" || spec.cfg.Env[1] != "MYSQL_DATABASE=shop" {
		t.Fatalf("env %#v", spec.cfg.Env)
	}
	if err := publishDatabasePort(&spec, 3306, 3307, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if got := spec.host.PortBindings["3306/tcp"]; len(got) != 1 || got[0].HostPort != "3307" || got[0].HostIP != "127.0.0.1" {
		t.Fatalf("ports %#v", spec.host.PortBindings)
	}
	unpublishDatabasePort(&spec, 3306)
	if _, ok := spec.host.PortBindings["3306/tcp"]; ok {
		t.Fatalf("port still published %#v", spec.host.PortBindings)
	}
	redis := recreateSpec{cfg: &container.Config{Cmd: []string{"redis-server", "--appendonly", "yes", "--requirepass", "old-pass"}}}
	applyDatabaseSecret(&redis, "redis", "new-pass")
	if redis.cfg.Cmd[len(redis.cfg.Cmd)-1] != "new-pass" {
		t.Fatalf("cmd %#v", redis.cfg.Cmd)
	}
}
