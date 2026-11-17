package dockerx

import (
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/go-connections/nat"
)

func TestReadDatabaseRuntime(t *testing.T) {
	ins := container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{
			State: &container.State{Running: true},
			HostConfig: &container.HostConfig{
				RestartPolicy: container.RestartPolicy{Name: "unless-stopped"},
				Resources: container.Resources{
					Memory:   512 * 1024 * 1024,
					NanoCPUs: 500 * 1e6,
				},
				PortBindings: nat.PortMap{
					"3306/tcp": []nat.PortBinding{{HostIP: "127.0.0.1", HostPort: "3307"}},
				},
			},
		},
		Config: &container.Config{
			Env: []string{"TZ=Asia/Shanghai"},
			Cmd: []string{"--character-set-server", "utf8mb4", "--max-connections", "200"},
		},
	}
	got := ReadDatabaseRuntime(ins, 3306)
	if !got.Running || got.Restart != "unless-stopped" || got.MemoryMB != 512 || got.CPUMillis != 500 {
		t.Fatalf("%+v", got)
	}
	if got.PublishMode != "local" || got.HostPort != 3307 || got.Timezone != "Asia/Shanghai" {
		t.Fatalf("%+v", got)
	}
	if got.Charset != "utf8mb4" || got.MaxConnections != 200 {
		t.Fatalf("%+v", got)
	}
}

func TestApplyDatabaseResourcesAndTuning(t *testing.T) {
	spec := recreateSpec{
		cfg:  &container.Config{Env: []string{"MYSQL_ROOT_PASSWORD=x"}, Cmd: []string{"--character-set-server=utf8"}},
		host: &container.HostConfig{},
	}
	applyDatabaseResources(&spec, DatabaseEdit{Restart: "always", MemoryMB: 256, CPUMillis: 1000})
	if string(spec.host.RestartPolicy.Name) != "always" || spec.host.Memory != 256*1024*1024 || spec.host.NanoCPUs != 1e9 {
		t.Fatalf("%+v", spec.host)
	}
	applyDatabasePublish(&spec, DatabaseEdit{PrivatePort: 3306, HostPort: 3310, PublishMode: "all"})
	if got := spec.host.PortBindings["3306/tcp"]; len(got) != 1 || got[0].HostPort != "3310" || got[0].HostIP != "" {
		t.Fatalf("%#v", spec.host.PortBindings)
	}
	applyDatabaseTuning(&spec, DatabaseEdit{Kind: "mysql", Timezone: "UTC", Charset: "utf8mb4", MaxConnections: 150})
	if envValue(spec.cfg.Env, "TZ") != "UTC" {
		t.Fatalf("env %#v", spec.cfg.Env)
	}
	if flagValue(spec.cfg.Cmd, "--character-set-server") != "utf8mb4" || flagValue(spec.cfg.Cmd, "--max-connections") != "150" {
		t.Fatalf("cmd %#v", spec.cfg.Cmd)
	}

	redis := recreateSpec{cfg: &container.Config{Cmd: []string{"redis-server", "--appendonly", "yes", "--requirepass", "p"}}}
	off := false
	applyDatabaseTuning(&redis, DatabaseEdit{Kind: "redis", Maxmemory: "128mb", MaxmemoryPolicy: "allkeys-lru", Appendonly: &off})
	joined := ""
	for _, item := range redis.cfg.Cmd {
		joined += " " + item
	}
	if flagValue(redis.cfg.Cmd, "--appendonly") != "no" || flagValue(redis.cfg.Cmd, "--maxmemory") != "128mb" {
		t.Fatalf("cmd %#v", redis.cfg.Cmd)
	}
}

func TestDatabaseEditChanged(t *testing.T) {
	runtime := DatabaseRuntime{Restart: "unless-stopped", PublishMode: "all", HostPort: 3307, MemoryMB: 0}
	edit := DatabaseEdit{Image: "mysql:8.0", Restart: "unless-stopped", PublishMode: "all", HostPort: 3307}
	if databaseEditChanged(edit, runtime, "mysql:8.0", false) {
		t.Fatal("expected no change")
	}
	edit.Restart = "always"
	if !databaseEditChanged(edit, runtime, "mysql:8.0", false) {
		t.Fatal("restart should change")
	}
	edit.Restart = "unless-stopped"
	edit.PublishMode = "off"
	if !databaseEditChanged(edit, runtime, "mysql:8.0", false) {
		t.Fatal("publish should change")
	}
}
