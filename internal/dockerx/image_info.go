package dockerx

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

// ImageDetail is a panel-facing view of docker image inspect.
type ImageDetail struct {
	ID           string   `json:"id"`
	Tags         []string `json:"tags"`
	Digests      []string `json:"digests"`
	Created      string   `json:"created"`
	Size         int64    `json:"size"`
	Architecture string   `json:"architecture"`
	OS           string   `json:"os"`
	Variant      string   `json:"variant,omitempty"`
	Author       string   `json:"author,omitempty"`
	Comment      string   `json:"comment,omitempty"`
	User         string   `json:"user,omitempty"`
	WorkingDir   string   `json:"workingDir,omitempty"`
	Entrypoint   []string `json:"entrypoint"`
	Cmd          []string `json:"cmd"`
	Env          []string `json:"env"`
	ExposedPorts []string `json:"exposedPorts"`
	Volumes      []string `json:"volumes"`
	Layers       int      `json:"layers"`
}

// ImageUser is a container that references an image.
type ImageUser struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Image  string `json:"image"`
	State  string `json:"state"`
	Status string `json:"status"`
}

func (s *Service) InspectImage(ctx context.Context, ref string) (ImageDetail, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ImageDetail{}, errEmpty("镜像")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return ImageDetail{}, err
	}
	ins, err := cli.ImageInspect(ctx, ref)
	if err != nil {
		if client.IsErrNotFound(err) || strings.Contains(err.Error(), "No such image") {
			return ImageDetail{}, fmt.Errorf("本地没有镜像")
		}
		return ImageDetail{}, s.wrap(err)
	}
	detail := ImageDetail{
		ID:           ins.ID,
		Tags:         append([]string{}, ins.RepoTags...),
		Digests:      append([]string{}, ins.RepoDigests...),
		Created:      ins.Created,
		Size:         ins.Size,
		Architecture: ins.Architecture,
		OS:           ins.Os,
		Variant:      ins.Variant,
		Author:       ins.Author,
		Comment:      ins.Comment,
		Layers:       len(ins.RootFS.Layers),
	}
	if len(detail.Tags) == 0 {
		detail.Tags = []string{"<none>"}
	}
	if ins.Config != nil {
		cfg := ins.Config
		detail.User = cfg.User
		detail.WorkingDir = cfg.WorkingDir
		detail.Entrypoint = append([]string{}, cfg.Entrypoint...)
		detail.Cmd = append([]string{}, cfg.Cmd...)
		detail.Env = append([]string{}, cfg.Env...)
		detail.ExposedPorts = mapKeys(cfg.ExposedPorts)
		detail.Volumes = mapKeys(cfg.Volumes)
	}
	if detail.Architecture != "" && detail.Variant != "" {
		detail.Architecture = detail.Architecture + "/" + detail.Variant
		detail.Variant = ""
	}
	return detail, nil
}

func (s *Service) ImageUsers(ctx context.Context, imageID string) ([]ImageUser, error) {
	imageID = strings.TrimSpace(imageID)
	if imageID == "" {
		return nil, errEmpty("镜像")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	items, err := cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return nil, s.wrap(err)
	}
	return matchImageUsers(items, imageID), nil
}

func matchImageUsers(items []container.Summary, imageID string) []ImageUser {
	out := make([]ImageUser, 0)
	for _, item := range items {
		if !sameImageID(item.ImageID, imageID) && !sameImageID(item.Image, imageID) {
			continue
		}
		name := ""
		if len(item.Names) > 0 {
			name = strings.TrimPrefix(item.Names[0], "/")
		}
		out = append(out, ImageUser{
			ID:     item.ID,
			Name:   name,
			Image:  item.Image,
			State:  string(item.State),
			Status: item.Status,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func mapKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
