package compose

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// RunOptions selects compose action and optional service scope.
type RunOptions struct {
	Action   string
	Services []string
	Tail     int
}

func validService(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 63 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func normalizeServices(services []string) ([]string, error) {
	out := make([]string, 0, len(services))
	seen := map[string]bool{}
	for _, raw := range services {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if !validService(name) {
			return nil, fmt.Errorf("服务名不合法：%s", name)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) > 32 {
		return nil, fmt.Errorf("一次最多选择 32 个服务")
	}
	return out, nil
}

// ServiceNames returns service keys from `docker compose config --services`.
func (m *Manager) ServiceNames(ctx context.Context, name string) ([]string, error) {
	dir, err := m.dir(name)
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "docker-compose.yml")
	if _, err := os.Stat(file); err != nil {
		return nil, fmt.Errorf("编排文件不存在")
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "docker", "compose", "-p", name, "-f", file, "config", "--services")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		_, finErr := finishCompose(cctx, text, err)
		return nil, finErr
	}
	lines := strings.Split(text, "\n")
	names := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || !validService(line) {
			continue
		}
		names = append(names, line)
	}
	return names, nil
}

// Config validates compose YAML. If content is empty, validates the saved file.
func (m *Manager) Config(ctx context.Context, name, content string) (string, error) {
	dir, err := m.dir(name)
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, "docker-compose.yml")
	cleanup := ""
	if strings.TrimSpace(content) != "" {
		if len(content) > 512*1024 {
			return "", fmt.Errorf("编排文件不能超过 512KB")
		}
		fixed, _, err := FixNetworks(content)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		tmp, err := os.CreateTemp(dir, ".compose-config-*.yml")
		if err != nil {
			return "", err
		}
		cleanup = tmp.Name()
		file = cleanup
		if _, err := tmp.WriteString(fixed); err != nil {
			_ = tmp.Close()
			_ = os.Remove(cleanup)
			return "", err
		}
		_ = tmp.Close()
	} else if _, err := os.Stat(file); err != nil {
		return "", fmt.Errorf("编排文件不存在")
	}
	if cleanup != "" {
		defer os.Remove(cleanup)
	}

	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "docker", "compose", "-p", name, "-f", file, "config")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	text := limit(string(out))
	return finishCompose(cctx, text, err)
}

func (m *Manager) commandOpts(name string, opts RunOptions) (string, []string, time.Duration, error) {
	action := strings.TrimSpace(opts.Action)
	services, err := normalizeServices(opts.Services)
	if err != nil {
		return "", nil, 0, err
	}
	if action == "up" || action == "restart" {
		if _, err := m.normalizeFile(name); err != nil {
			return "", nil, 0, err
		}
	}
	dir, err := m.dir(name)
	if err != nil {
		return "", nil, 0, err
	}
	file := filepath.Join(dir, "docker-compose.yml")
	if _, err := os.Stat(file); err != nil {
		return "", nil, 0, fmt.Errorf("编排文件不存在")
	}
	if action == "up" || action == "restart" || action == "pull" {
		if _, err := m.Config(context.Background(), name, ""); err != nil {
			return "", nil, 0, fmt.Errorf("编排校验失败：%w", err)
		}
	}
	args := []string{"compose", "-p", name, "-f", file}
	timeout := 3 * time.Minute
	switch action {
	case "up":
		args = append(args, "up", "-d")
		args = append(args, services...)
		timeout = 10 * time.Minute
	case "down":
		if len(services) > 0 {
			return "", nil, 0, fmt.Errorf("停止并删除容器仅支持整项目")
		}
		args = append(args, "down")
	case "stop":
		args = append(args, "stop")
		args = append(args, services...)
	case "restart":
		args = append(args, "restart")
		args = append(args, services...)
	case "pull":
		args = append(args, "pull")
		args = append(args, services...)
		timeout = 15 * time.Minute
	case "logs":
		tail := opts.Tail
		if tail <= 0 {
			tail = 400
		}
		if tail < 50 {
			tail = 50
		}
		if tail > 2000 {
			tail = 2000
		}
		args = append(args, "logs", "--no-color", "--tail", fmt.Sprintf("%d", tail))
		args = append(args, services...)
		timeout = 30 * time.Second
	default:
		return "", nil, 0, fmt.Errorf("不支持的操作")
	}
	return dir, args, timeout, nil
}

func (m *Manager) RunOpts(ctx context.Context, name string, opts RunOptions) (string, error) {
	dir, args, timeout, err := m.commandOpts(name, opts)
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "docker", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return finishCompose(cctx, limit(string(out)), err)
}

func (m *Manager) RunStreamOpts(ctx context.Context, name string, opts RunOptions, report func(string)) error {
	if opts.Action == "logs" {
		return fmt.Errorf("不支持的操作")
	}
	dir, args, timeout, err := m.commandOpts(name, opts)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "docker", args...)
	cmd.Dir = dir
	return streamCmd(cctx, cmd, report)
}
