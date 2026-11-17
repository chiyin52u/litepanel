package dockerx

import (
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/network"
)

func TestUpdateImageRefRejectsUntagged(t *testing.T) {
	_, err := updateImageRef(container.InspectResponse{Config: &container.Config{Image: "sha256:abc"}})
	if err == nil {
		t.Fatal("expected error")
	}
	ref, err := updateImageRef(container.InspectResponse{Config: &container.Config{Image: "redis"}})
	if err != nil || ref != "redis:latest" {
		t.Fatalf("ref=%s err=%v", ref, err)
	}
}

func TestSameImageID(t *testing.T) {
	if !sameImageID("sha256:abc", "abc") {
		t.Fatal("same id")
	}
	if sameImageID("sha256:abc", "sha256:def") {
		t.Fatal("different id")
	}
}

func TestPlanRecreateHostDropsDuplicateBinds(t *testing.T) {
	spec, err := planRecreate(container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{
			Name:  "/openresty",
			Image: "sha256:old",
			State: &container.State{Running: true},
			HostConfig: &container.HostConfig{
				NetworkMode: "host",
				Binds:       []string{"/opt/litepanel/apps/openresty:/usr/local/openresty/nginx/conf"},
				Mounts: []mount.Mount{{
					Type:   mount.TypeBind,
					Source: "/opt/litepanel/apps/openresty",
					Target: "/usr/local/openresty/nginx/conf",
				}},
			},
		},
		Config: &container.Config{Image: "openresty/openresty:1.31.8.1-0-noble", Volumes: map[string]struct{}{"/tmp": {}}},
	}, "openresty/openresty:1.31.8.1-0-noble")
	if err != nil {
		t.Fatal(err)
	}
	if spec.primary != "" || len(spec.endpoints) != 0 {
		t.Fatalf("host network got endpoints %#v %s", spec.endpoints, spec.primary)
	}
	if string(spec.host.NetworkMode) != "host" {
		t.Fatalf("mode %s", spec.host.NetworkMode)
	}
	if spec.host.Binds != nil || spec.cfg.Volumes != nil {
		t.Fatal("duplicate mounts kept")
	}
	if !spec.running || spec.name != "openresty" || spec.cfg.Image != "openresty/openresty:1.31.8.1-0-noble" {
		t.Fatalf("spec %+v", spec.name)
	}
}

func TestPlanRecreatePinsCustomNetwork(t *testing.T) {
	spec, err := planRecreate(container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{
			Name: "/mysql",
			HostConfig: &container.HostConfig{
				NetworkMode: "litepanel",
			},
		},
		Config: &container.Config{Image: "mysql:5.7"},
		NetworkSettings: &container.NetworkSettings{
			Networks: map[string]*network.EndpointSettings{
				"bridge":    {IPAddress: "172.17.0.2", Aliases: []string{"mysql"}},
				"litepanel": {IPAddress: "172.20.0.2", Aliases: []string{"mysql", "db"}, GwPriority: 1},
			},
		},
	}, "mysql:5.7")
	if err != nil {
		t.Fatal(err)
	}
	if spec.primary != "litepanel" {
		t.Fatalf("primary %s", spec.primary)
	}
	if spec.endpoints["litepanel"].IPAMConfig != nil {
		t.Fatalf("must not pin IP: %#v", spec.endpoints["litepanel"])
	}
	if len(spec.endpoints["litepanel"].Aliases) != 1 || spec.endpoints["litepanel"].Aliases[0] != "db" {
		t.Fatalf("aliases %#v", spec.endpoints["litepanel"].Aliases)
	}
	if spec.endpoints["bridge"].IPAMConfig != nil {
		t.Fatal("bridge address was pinned")
	}
	if spec.running {
		t.Fatal("stopped container marked running")
	}
}
