package dockerx

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/volume"
)

type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
	Created    string `json:"created"`
	Scope      string `json:"scope"`
	Size       int64  `json:"size"`
	RefCount   int    `json:"refCount"`
	Containers int    `json:"containers"`
}

type VolumeUser struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Destination string `json:"destination"`
	RW          bool   `json:"rw"`
	State       string `json:"state"`
	Status      string `json:"status"`
	Image       string `json:"image,omitempty"`
}

type VolumeDetail struct {
	Volume
	Labels  map[string]string `json:"labels,omitempty"`
	Options map[string]string `json:"options,omitempty"`
	Users   []VolumeUser      `json:"users"`
}

func (s *Service) ListVolumes(ctx context.Context) ([]Volume, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := cli.VolumeList(ctx, volume.ListOptions{})
	if err != nil {
		return nil, s.wrap(err)
	}
	usage := map[string]struct {
		Size     int64
		RefCount int
	}{}
	if du, err := cli.DiskUsage(ctx, types.DiskUsageOptions{}); err == nil {
		for _, item := range du.Volumes {
			if item == nil || item.Name == "" {
				continue
			}
			size, refs := int64(0), 0
			if item.UsageData != nil {
				size = item.UsageData.Size
				refs = int(item.UsageData.RefCount)
			}
			usage[item.Name] = struct {
				Size     int64
				RefCount int
			}{Size: size, RefCount: refs}
		}
	}
	counts := map[string]int{}
	if items, err := cli.ContainerList(ctx, container.ListOptions{All: true}); err == nil {
		counts = volumeContainerCounts(items)
	}
	out := make([]Volume, 0, len(resp.Volumes))
	for _, item := range resp.Volumes {
		if item == nil {
			continue
		}
		v := Volume{
			Name:       item.Name,
			Driver:     item.Driver,
			Mountpoint: item.Mountpoint,
			Created:    item.CreatedAt,
			Scope:      item.Scope,
			Containers: counts[item.Name],
		}
		if u, ok := usage[item.Name]; ok {
			v.Size = u.Size
			v.RefCount = u.RefCount
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Service) InspectVolume(ctx context.Context, name string) (VolumeDetail, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return VolumeDetail{}, fmt.Errorf("存储卷名称不能为空")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return VolumeDetail{}, err
	}
	item, err := cli.VolumeInspect(ctx, name)
	if err != nil {
		return VolumeDetail{}, s.wrap(err)
	}
	detail := VolumeDetail{
		Volume: Volume{
			Name:       item.Name,
			Driver:     item.Driver,
			Mountpoint: item.Mountpoint,
			Created:    item.CreatedAt,
			Scope:      item.Scope,
		},
		Labels:  item.Labels,
		Options: item.Options,
		Users:   []VolumeUser{},
	}
	if du, err := cli.DiskUsage(ctx, types.DiskUsageOptions{}); err == nil {
		for _, v := range du.Volumes {
			if v == nil || v.Name != item.Name || v.UsageData == nil {
				continue
			}
			detail.Size = v.UsageData.Size
			detail.RefCount = int(v.UsageData.RefCount)
			break
		}
	}
	items, err := cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return VolumeDetail{}, s.wrap(err)
	}
	detail.Users = matchVolumeUsers(items, item.Name)
	detail.Containers = len(detail.Users)
	return detail, nil
}

func (s *Service) CreateVolume(ctx context.Context, name, driver string) error {
	if !ValidName(name) {
		return fmt.Errorf("存储卷名称只允许字母、数字、点、下划线和中横线")
	}
	if driver == "" {
		driver = "local"
	}
	if driver != "local" {
		return fmt.Errorf("当前只支持 local 驱动")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	_, err = cli.VolumeCreate(ctx, volume.CreateOptions{Name: name, Driver: driver})
	return s.wrap(err)
}

func (s *Service) RemoveVolume(ctx context.Context, name string, force bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("存储卷名称不能为空")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	return s.wrap(cli.VolumeRemove(ctx, name, force))
}

func volumeContainerCounts(items []container.Summary) map[string]int {
	out := map[string]int{}
	for _, item := range items {
		seen := map[string]bool{}
		for _, m := range item.Mounts {
			if string(m.Type) != "volume" {
				continue
			}
			name := strings.TrimSpace(m.Name)
			if name == "" {
				continue
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			out[name]++
		}
	}
	return out
}

func matchVolumeUsers(items []container.Summary, volumeName string) []VolumeUser {
	volumeName = strings.TrimSpace(volumeName)
	out := make([]VolumeUser, 0)
	for _, item := range items {
		cname := ""
		if len(item.Names) > 0 {
			cname = strings.TrimPrefix(item.Names[0], "/")
		}
		for _, m := range item.Mounts {
			if string(m.Type) != "volume" {
				continue
			}
			name := strings.TrimSpace(m.Name)
			if name == "" || name != volumeName {
				continue
			}
			out = append(out, VolumeUser{
				ID:          item.ID,
				Name:        cname,
				Destination: m.Destination,
				RW:          m.RW,
				State:       string(item.State),
				Status:      item.Status,
				Image:       item.Image,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Destination < out[j].Destination
		}
		return out[i].Name < out[j].Name
	})
	return out
}
