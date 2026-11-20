package dockerx

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
)

func TestHealthFromStatus(t *testing.T) {
	if got := healthFromStatus("Up 2 hours (healthy)"); got != "healthy" {
		t.Fatalf("%q", got)
	}
	if got := healthFromStatus("Up 3 minutes (unhealthy)"); got != "unhealthy" {
		t.Fatalf("%q", got)
	}
	if got := healthFromStatus("Up 1 second (health: starting)"); got != "starting" {
		t.Fatalf("%q", got)
	}
	if got := healthFromStatus("Exited (0) 1 minute ago"); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestNormalizeCreateNetworks(t *testing.T) {
	spec := CreateSpec{NetworkMode: "networks", Networks: []string{"appnet"}}
	NormalizeCreateNetworks(&spec)
	if spec.Network != PanelNetwork || len(spec.Networks) != 2 || spec.Networks[0] != PanelNetwork {
		t.Fatalf("got %#v", spec)
	}
	host := CreateSpec{NetworkMode: "host", Networks: []string{"litepanel"}}
	NormalizeCreateNetworks(&host)
	if host.Network != "host" || host.Networks != nil {
		t.Fatalf("host %#v", host)
	}
	legacy := CreateSpec{Network: "custom-net"}
	NormalizeCreateNetworks(&legacy)
	if legacy.NetworkMode != "networks" || legacy.Network != PanelNetwork {
		t.Fatalf("legacy %#v", legacy)
	}
	found := false
	for _, name := range legacy.Networks {
		if name == "custom-net" {
			found = true
		}
	}
	if !found {
		t.Fatalf("legacy nets %#v", legacy.Networks)
	}
}

func TestSummaryAddresses(t *testing.T) {
	got := summaryToContainer(container.Summary{
		ID:    "abc",
		Names: []string{"/mysql"},
		Image: "mysql:5.7",
		State: "running",
		NetworkSettings: &container.NetworkSettingsSummary{
			Networks: map[string]*network.EndpointSettings{
				"mysql_panel": {IPAddress: "172.18.0.2"},
				"litepanel":   {IPAddress: "172.20.0.2"},
				"host":        {},
			},
		},
	})
	if len(got.Addresses) != 2 {
		t.Fatalf("addresses = %#v", got.Addresses)
	}
	if got.Addresses[0].Network != "litepanel" || got.Addresses[0].IP != "172.20.0.2" {
		t.Fatalf("first = %#v", got.Addresses[0])
	}
	if got.Addresses[1].Network != "mysql_panel" || got.Addresses[1].IP != "172.18.0.2" {
		t.Fatalf("second = %#v", got.Addresses[1])
	}
	if len(got.Networks) != 3 {
		t.Fatalf("networks = %#v", got.Networks)
	}
}

func TestTruncateContainerLog(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "abc-json.log")
	if err := os.WriteFile(file, []byte("line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := truncateContainerLog(file); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Size() != 0 {
		t.Fatalf("size=%d err=%v", info.Size(), err)
	}
	if err := truncateContainerLog(filepath.Join(dir, "notes.txt")); err == nil {
		t.Fatal("non log file accepted")
	}
	if err := truncateContainerLog("abc-json.log"); err == nil {
		t.Fatal("relative path accepted")
	}
}
