package dockerx

import (
	"context"
	"strings"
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

func TestUntagImageRejectsBadTag(t *testing.T) {
	s := &Service{}
	for _, tag := range []string{"", "  ", "<none>", "sha256:abcdef"} {
		err := s.UntagImage(context.Background(), tag)
		if err == nil || !strings.Contains(err.Error(), "请选择有效的镜像标签") {
			t.Fatalf("tag %q: %v", tag, err)
		}
	}
}
