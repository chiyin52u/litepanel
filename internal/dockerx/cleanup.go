package dockerx

import (
	"context"
	"strings"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/build"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/network"
)

// CleanupItem is one reclaimable category shown in the overview cleaner.
type CleanupItem struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Count       int    `json:"count"`
	Bytes       int64  `json:"bytes"`
	Available   bool   `json:"available"`
	Group       string `json:"group"`
}

type CleanupResult struct {
	ID        string `json:"id"`
	Deleted   int    `json:"deleted"`
	Reclaimed uint64 `json:"reclaimed"`
	Detail    string `json:"detail,omitempty"`
}

type CleanupPlan struct {
	Items []CleanupItem `json:"items"`
}

func (s *Service) CleanupPreview(ctx context.Context) (CleanupPlan, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return CleanupPlan{}, err
	}
	du, err := cli.DiskUsage(ctx, types.DiskUsageOptions{})
	if err != nil {
		return CleanupPlan{}, s.wrap(err)
	}

	var imagesN int
	var imagesB int64
	for _, img := range du.Images {
		if img == nil || img.Containers > 0 {
			continue
		}
		imagesN++
		imagesB += img.Size
	}

	var containersN int
	var containersB int64
	for _, c := range du.Containers {
		if c == nil {
			continue
		}
		state := strings.ToLower(c.State)
		if state == "running" || state == "paused" || state == "restarting" {
			continue
		}
		containersN++
		containersB += c.SizeRw
	}

	var volumesN int
	var volumesB int64
	for _, v := range du.Volumes {
		if v == nil || v.UsageData == nil {
			continue
		}
		if v.UsageData.RefCount > 0 {
			continue
		}
		volumesN++
		volumesB += v.UsageData.Size
	}

	var cacheN int
	var cacheB int64
	for _, c := range du.BuildCache {
		if c == nil || c.InUse {
			continue
		}
		cacheN++
		cacheB += int64(c.Size)
	}

	nets, err := cli.NetworkList(ctx, network.ListOptions{})
	if err != nil {
		return CleanupPlan{}, s.wrap(err)
	}
	var networksN int
	for _, n := range nets {
		name := n.Name
		if name == "bridge" || name == "host" || name == "none" {
			continue
		}
		if len(n.Containers) > 0 {
			continue
		}
		networksN++
	}

	items := []CleanupItem{
		{
			ID: "docker-images", Label: "未使用镜像", Group: "docker",
			Description: "没有被任何容器使用的镜像（含无标签）",
			Count:       imagesN, Bytes: imagesB, Available: true,
		},
		{
			ID: "docker-containers", Label: "已停止容器", Group: "docker",
			Description: "非运行中的容器及其可写层",
			Count:       containersN, Bytes: containersB, Available: true,
		},
		{
			ID: "docker-volumes", Label: "未使用数据卷", Group: "docker",
			Description: "没有挂载引用的卷（可能含业务数据，请确认）",
			Count:       volumesN, Bytes: volumesB, Available: true,
		},
		{
			ID: "docker-networks", Label: "未使用网络", Group: "docker",
			Description: "没有容器接入的自定义网络（保留 bridge/host/none）",
			Count:       networksN, Bytes: 0, Available: true,
		},
		{
			ID: "docker-buildcache", Label: "构建缓存", Group: "docker",
			Description: "Docker 构建缓存中未在使用的层",
			Count:       cacheN, Bytes: cacheB, Available: true,
		},
	}
	return CleanupPlan{Items: items}, nil
}

func (s *Service) RunCleanup(ctx context.Context, ids []string, report func(string)) ([]CleanupResult, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[strings.TrimSpace(id)] = true
	}
	var out []CleanupResult
	step := func(msg string) {
		if report != nil {
			report(msg)
		}
	}

	if want["docker-containers"] {
		step("正在清理已停止容器")
		rep, err := cli.ContainersPrune(ctx, filters.NewArgs())
		if err != nil {
			return out, s.wrap(err)
		}
		out = append(out, CleanupResult{ID: "docker-containers", Deleted: len(rep.ContainersDeleted), Reclaimed: rep.SpaceReclaimed})
	}
	if want["docker-images"] {
		step("正在清理未使用镜像")
		args := filters.NewArgs()
		args.Add("dangling", "false")
		rep, err := cli.ImagesPrune(ctx, args)
		if err != nil {
			return out, s.wrap(err)
		}
		out = append(out, CleanupResult{ID: "docker-images", Deleted: prunedImages(rep.ImagesDeleted), Reclaimed: rep.SpaceReclaimed})
	}
	if want["docker-volumes"] {
		step("正在清理未使用数据卷")
		rep, err := cli.VolumesPrune(ctx, filters.NewArgs())
		if err != nil {
			return out, s.wrap(err)
		}
		out = append(out, CleanupResult{ID: "docker-volumes", Deleted: len(rep.VolumesDeleted), Reclaimed: rep.SpaceReclaimed})
	}
	if want["docker-networks"] {
		step("正在清理未使用网络")
		rep, err := cli.NetworksPrune(ctx, filters.NewArgs())
		if err != nil {
			return out, s.wrap(err)
		}
		out = append(out, CleanupResult{ID: "docker-networks", Deleted: len(rep.NetworksDeleted)})
	}
	if want["docker-buildcache"] {
		step("正在清理构建缓存")
		rep, err := cli.BuildCachePrune(ctx, build.CachePruneOptions{All: true})
		if err != nil {
			return out, s.wrap(err)
		}
		n := 0
		if rep != nil {
			n = len(rep.CachesDeleted)
			out = append(out, CleanupResult{ID: "docker-buildcache", Deleted: n, Reclaimed: rep.SpaceReclaimed})
		} else {
			out = append(out, CleanupResult{ID: "docker-buildcache"})
		}
	}
	return out, nil
}
