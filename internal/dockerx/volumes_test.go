package dockerx

import (
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
)

func TestMatchVolumeUsers(t *testing.T) {
	items := []container.Summary{
		{
			ID:     "c1",
			Names:  []string{"/web"},
			Image:  "nginx",
			State:  "running",
			Status: "Up",
			Mounts: []container.MountPoint{
				{Type: mount.TypeVolume, Name: "app_data", Destination: "/data", RW: true},
				{Type: mount.TypeBind, Source: "/opt/x", Destination: "/x", RW: true},
			},
		},
		{
			ID:    "c2",
			Names: []string{"/db"},
			Mounts: []container.MountPoint{
				{Type: mount.TypeVolume, Name: "other", Destination: "/var/lib", RW: false},
			},
		},
		{
			ID:    "c3",
			Names: []string{"/worker"},
			Mounts: []container.MountPoint{
				{Type: mount.TypeVolume, Name: "app_data", Destination: "/cache", RW: false},
			},
		},
	}
	got := matchVolumeUsers(items, "app_data")
	if len(got) != 2 {
		t.Fatalf("users %d", len(got))
	}
	if got[0].Name != "web" || got[0].Destination != "/data" || !got[0].RW {
		t.Fatalf("first %#v", got[0])
	}
	if got[1].Name != "worker" || got[1].RW {
		t.Fatalf("second %#v", got[1])
	}
	if n := volumeContainerCounts(items)["app_data"]; n != 2 {
		t.Fatalf("count %d", n)
	}
}
