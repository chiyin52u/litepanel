package dockerx

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/docker/docker/api/types/volume"
)

type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
	Created    string `json:"created"`
	Scope      string `json:"scope"`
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
	out := make([]Volume, 0, len(resp.Volumes))
	for _, item := range resp.Volumes {
		if item == nil {
			continue
		}
		out = append(out, Volume{
			Name:       item.Name,
			Driver:     item.Driver,
			Mountpoint: item.Mountpoint,
			Created:    item.CreatedAt,
			Scope:      item.Scope,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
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
