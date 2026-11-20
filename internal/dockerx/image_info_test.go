package dockerx

import (
	"testing"

	"github.com/docker/docker/api/types/container"
)

func TestMatchImageUsers(t *testing.T) {
	items := []container.Summary{
		{ID: "c1", Names: []string{"/web"}, Image: "nginx:alpine", ImageID: "sha256:abc", State: "running", Status: "Up"},
		{ID: "c2", Names: []string{"/db"}, Image: "redis:7", ImageID: "sha256:def", State: "exited"},
		{ID: "c3", Names: []string{"/old"}, Image: "sha256:abc", ImageID: "", State: "created"},
	}
	got := matchImageUsers(items, "abc")
	if len(got) != 2 {
		t.Fatalf("users = %d", len(got))
	}
	if got[0].Name != "old" || got[1].Name != "web" {
		t.Fatalf("%+v", got)
	}
}
