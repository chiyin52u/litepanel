package dockerx

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
)

// DefaultBusinessRestartRetries 业务容器 on-failure 的默认最大重启次数。
const DefaultBusinessRestartRetries = 1

const (
	stormMinDelta        = 5
	stormWindow          = 2 * time.Minute
	stormRestartingCount = 3
)

type restartSample struct {
	count   int
	seenAt  time.Time
	baseAt  time.Time
	baseCnt int
	storm   bool
}

var restartWatch = struct {
	mu   sync.Mutex
	byID map[string]*restartSample
}{byID: map[string]*restartSample{}}

// ParseRestartPolicy 解析重启策略。on-failure 未写次数时默认 1；on-failure:0 表示不限制。
func ParseRestartPolicy(raw string) (container.RestartPolicy, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "no"
	}
	name := raw
	max := 0
	if i := strings.IndexByte(raw, ':'); i >= 0 {
		name = strings.TrimSpace(raw[:i])
		n, err := strconv.Atoi(strings.TrimSpace(raw[i+1:]))
		if err != nil || n < 0 {
			return container.RestartPolicy{}, fmt.Errorf("重启次数不合法")
		}
		max = n
	}
	switch name {
	case "no", "always", "unless-stopped":
		return container.RestartPolicy{Name: container.RestartPolicyMode(name)}, nil
	case "on-failure":
		if max == 0 && !strings.Contains(raw, ":") {
			max = DefaultBusinessRestartRetries
		}
		return container.RestartPolicy{
			Name:              container.RestartPolicyMode(name),
			MaximumRetryCount: max,
		}, nil
	default:
		return container.RestartPolicy{}, fmt.Errorf("重启策略不支持：%s", name)
	}
}

// FormatRestartPolicy 转成面板使用的策略字符串。
func FormatRestartPolicy(p container.RestartPolicy) string {
	name := string(p.Name)
	if name == "" {
		return "no"
	}
	if name == "on-failure" {
		return fmt.Sprintf("on-failure:%d", p.MaximumRetryCount)
	}
	return name
}

func autoRestartPolicy(name string) bool {
	switch strings.TrimSpace(name) {
	case "unless-stopped", "always", "on-failure":
		return true
	default:
		return strings.HasPrefix(strings.TrimSpace(name), "on-failure:")
	}
}

func observeRestartStorm(id string, count int, state, policy string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	restartWatch.mu.Lock()
	defer restartWatch.mu.Unlock()
	if !autoRestartPolicy(policy) {
		delete(restartWatch.byID, id)
		return false
	}
	now := time.Now()
	sample := restartWatch.byID[id]
	if sample == nil {
		sample = &restartSample{count: count, seenAt: now, baseAt: now, baseCnt: count}
		restartWatch.byID[id] = sample
	}
	if count < sample.count {
		// 重建后计数归零
		sample.baseCnt = count
		sample.baseAt = now
		sample.storm = false
	} else if count > sample.count {
		if now.Sub(sample.baseAt) > stormWindow {
			sample.baseCnt = sample.count
			sample.baseAt = now
		}
		if count-sample.baseCnt >= stormMinDelta && now.Sub(sample.baseAt) <= stormWindow {
			sample.storm = true
		}
	}
	sample.count = count
	sample.seenAt = now
	if strings.EqualFold(state, "restarting") && count >= stormRestartingCount {
		sample.storm = true
	}
	if !autoRestartPolicy(policy) {
		sample.storm = false
	}
	return sample.storm
}

func clearRestartStorm(id string) {
	restartWatch.mu.Lock()
	delete(restartWatch.byID, id)
	restartWatch.mu.Unlock()
}

// EnrichRestartInfo 补充重启次数/策略，并标记短时间频繁重启的风暴容器。
func (s *Service) EnrichRestartInfo(ctx context.Context, items []Container) error {
	if len(items) == 0 {
		return nil
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	for i := range items {
		ins, err := cli.ContainerInspect(ctx, items[i].ID)
		if err != nil {
			continue
		}
		items[i].RestartCount = ins.RestartCount
		if ins.HostConfig != nil {
			items[i].RestartPolicy = FormatRestartPolicy(ins.HostConfig.RestartPolicy)
			items[i].RestartRetry = ins.HostConfig.RestartPolicy.MaximumRetryCount
		}
		if items[i].RestartPolicy == "" {
			items[i].RestartPolicy = "no"
		}
		items[i].RestartStorm = observeRestartStorm(items[i].ID, items[i].RestartCount, items[i].State, items[i].RestartPolicy)
	}
	return nil
}

// QuellRestartStorm 关闭自动重启并强制停止，打断崩溃循环。
func (s *Service) QuellRestartStorm(ctx context.Context, id string) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	ins, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return s.wrap(err)
	}
	if _, err := cli.ContainerUpdate(ctx, id, container.UpdateConfig{
		RestartPolicy: container.RestartPolicy{Name: "no"},
	}); err != nil {
		return s.wrap(err)
	}
	if ins.State != nil && (ins.State.Running || ins.State.Restarting || string(ins.State.Status) == "restarting") {
		timeout := 5
		if err := cli.ContainerStop(ctx, id, container.StopOptions{Timeout: &timeout}); err != nil {
			_ = cli.ContainerKill(ctx, id, "SIGKILL")
		}
	}
	clearRestartStorm(id)
	return nil
}
