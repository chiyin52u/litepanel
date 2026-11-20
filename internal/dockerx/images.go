package dockerx

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
)

type Image struct {
	ID         string   `json:"id"`
	Tags       []string `json:"tags"`
	Size       int64    `json:"size"`
	Created    int64    `json:"created"`
	Containers int64    `json:"containers"`
}

type Stat struct {
	CPU        float64 `json:"cpu"`
	MemUsed    uint64  `json:"memUsed"`
	MemLimit   uint64  `json:"memLimit"`
	MemPercent float64 `json:"memPercent"`
}

func (s *Service) ListImages(ctx context.Context) ([]Image, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	items, err := cli.ImageList(ctx, image.ListOptions{})
	if err != nil {
		return nil, s.wrap(err)
	}
	out := make([]Image, 0, len(items))
	for _, item := range items {
		tags := item.RepoTags
		if len(tags) == 0 {
			tags = []string{"<none>"}
		}
		out = append(out, Image{
			ID:         item.ID,
			Tags:       tags,
			Size:       item.Size,
			Created:    item.Created,
			Containers: item.Containers,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out, nil
}

func (s *Service) PullImage(ctx context.Context, ref string) (io.ReadCloser, error) {
	ref, err := NormalizeImage(ref)
	if err != nil {
		return nil, err
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	rc, err := cli.ImagePull(ctx, ref, image.PullOptions{})
	if err != nil {
		return nil, s.wrap(err)
	}
	return rc, nil
}

type ImagePrune struct {
	Deleted   int    `json:"deleted"`
	Reclaimed uint64 `json:"reclaimed"`
}

func (s *Service) PruneImages(ctx context.Context) (ImagePrune, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return ImagePrune{}, err
	}
	// dangling=false 会删除所有未被容器使用的镜像，包括没有标签的镜像。
	args := filters.NewArgs()
	args.Add("dangling", "false")
	report, err := cli.ImagesPrune(ctx, args)
	if err != nil {
		return ImagePrune{}, s.wrap(err)
	}
	return ImagePrune{Deleted: prunedImages(report.ImagesDeleted), Reclaimed: report.SpaceReclaimed}, nil
}

func prunedImages(items []image.DeleteResponse) int {
	seen := map[string]struct{}{}
	for _, item := range items {
		if item.Deleted == "" {
			continue
		}
		seen[item.Deleted] = struct{}{}
	}
	return len(seen)
}

func (s *Service) RemoveImage(ctx context.Context, ref string, force bool) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return errEmpty("镜像")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	_, err = cli.ImageRemove(ctx, ref, image.RemoveOptions{Force: force, PruneChildren: true})
	return s.wrap(err)
}

// UntagImage 删除指定标签。若还有其他标签，镜像本身保留；若是最后一个标签且未被使用，镜像会被删掉。
func (s *Service) UntagImage(ctx context.Context, tag string) error {
	tag = strings.TrimSpace(tag)
	if tag == "" || tag == "<none>" || strings.HasPrefix(tag, "sha256:") {
		return fmt.Errorf("请选择有效的镜像标签")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	_, err = cli.ImageRemove(ctx, tag, image.RemoveOptions{Force: false, PruneChildren: false})
	return s.wrap(err)
}

// ContainerStats returns CPU/memory for running containers.
// If ids is empty it lists containers first; pass ids from an existing list to avoid a second List.
func (s *Service) ContainerStats(ctx context.Context, ids []string) (map[string]Stat, error) {
	if len(ids) == 0 {
		list, err := s.ListContainers(ctx)
		if err != nil {
			return nil, err
		}
		ids = make([]string, 0, len(list))
		for _, item := range list {
			if item.State == "running" && item.ID != "" {
				ids = append(ids, item.ID)
			}
		}
	}
	out := map[string]Stat{}
	if len(ids) == 0 {
		return out, nil
	}
	seen := map[string]struct{}{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			st, err := s.oneStat(cctx, id)
			if err != nil {
				return
			}
			mu.Lock()
			out[id] = st
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	return out, nil
}

func (s *Service) oneStat(ctx context.Context, id string) (Stat, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return Stat{}, err
	}
	resp, err := cli.ContainerStats(ctx, id, false)
	if err != nil {
		return Stat{}, err
	}
	defer resp.Body.Close()
	var raw container.StatsResponse
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return Stat{}, err
	}
	used := memoryUsed(raw.MemoryStats)
	limit := raw.MemoryStats.Limit
	percent := 0.0
	if limit > 0 {
		percent = float64(used) / float64(limit) * 100
	}
	return Stat{CPU: cpuPercent(raw), MemUsed: used, MemLimit: limit, MemPercent: percent}, nil
}

func cpuPercent(stat container.StatsResponse) float64 {
	cpuDelta := float64(stat.CPUStats.CPUUsage.TotalUsage - stat.PreCPUStats.CPUUsage.TotalUsage)
	systemDelta := float64(stat.CPUStats.SystemUsage - stat.PreCPUStats.SystemUsage)
	if cpuDelta <= 0 {
		return 0
	}
	if systemDelta > 0 {
		online := stat.CPUStats.OnlineCPUs
		if online == 0 {
			online = uint32(len(stat.CPUStats.CPUUsage.PercpuUsage))
		}
		if online == 0 {
			online = 1
		}
		return cpuDelta / systemDelta * float64(online) * 100
	}
	window := stat.Read.Sub(stat.PreRead).Nanoseconds()
	if window <= 0 {
		return 0
	}
	// Windows 的 CPU 计数单位是 100 纳秒。
	return cpuDelta / (float64(window) / 100) * 100
}

func memoryUsed(m container.MemoryStats) uint64 {
	if m.Usage > 0 {
		if m.Stats != nil {
			if v, ok := m.Stats["inactive_file"]; ok && m.Usage > v {
				return m.Usage - v
			}
			if v, ok := m.Stats["cache"]; ok && m.Usage > v {
				return m.Usage - v
			}
		}
		return m.Usage
	}
	return m.PrivateWorkingSet
}

func errEmpty(what string) error {
	return &plainError{msg: what + "不能为空"}
}

type plainError struct{ msg string }

func (e *plainError) Error() string { return e.msg }
