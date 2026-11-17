package dockerx

import (
	"testing"

	"github.com/docker/docker/api/types/image"
)

func TestPrunedImagesCountsDeletedIDsOnce(t *testing.T) {
	n := prunedImages([]image.DeleteResponse{
		{Untagged: "sha256:aaa"},
		{Deleted: "sha256:aaa"},
		{Untagged: "sha256:bbb"},
		{Deleted: "sha256:bbb"},
		{Deleted: "sha256:bbb"},
		{Untagged: "sha256:ccc"},
	})
	if n != 2 {
		t.Fatalf("deleted = %d", n)
	}
}
