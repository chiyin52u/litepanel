package compose

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Project struct {
	Name      string         `json:"name"`
	Content   string         `json:"content,omitempty"`
	UpdatedAt string         `json:"updatedAt"`
	Status    *StatusSummary `json:"status,omitempty"`
}

type Manager struct {
	root string
}

func New(dataDir string) *Manager {
	return &Manager{root: filepath.Join(dataDir, "compose")}
}

func (m *Manager) List() ([]Project, error) {
	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return nil, err
	}
	out := make([]Project, 0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		file := filepath.Join(m.root, entry.Name(), "docker-compose.yml")
		info, err := os.Stat(file)
		if err != nil {
			continue
		}
		out = append(out, Project{Name: entry.Name(), UpdatedAt: info.ModTime().Format(time.RFC3339)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *Manager) Get(name string) (Project, error) {
	dir, err := m.dir(name)
	if err != nil {
		return Project{}, err
	}
	file := filepath.Join(dir, "docker-compose.yml")
	b, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Project{}, fmt.Errorf("编排项目不存在")
		}
		return Project{}, err
	}
	info, err := os.Stat(file)
	if err != nil {
		return Project{}, err
	}
	return Project{Name: name, Content: string(b), UpdatedAt: info.ModTime().Format(time.RFC3339)}, nil
}

func (m *Manager) Save(name, content string) (string, error) {
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("编排内容不能为空")
	}
	if len(content) > 512*1024 {
		return "", fmt.Errorf("编排文件不能超过 512KB")
	}
	fixed, _, err := FixNetworks(content)
	if err != nil {
		return "", err
	}
	if Available(context.Background()) {
		if _, err := m.Config(context.Background(), name, fixed); err != nil {
			return "", fmt.Errorf("编排校验失败：%w", err)
		}
	}
	dir, err := m.dir(name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(fixed), 0o644); err != nil {
		return "", err
	}
	return fixed, nil
}

func (m *Manager) normalizeFile(name string) (bool, error) {
	item, err := m.Get(name)
	if err != nil {
		return false, err
	}
	fixed, changed, err := FixNetworks(item.Content)
	if err != nil || !changed {
		return false, err
	}
	dir, err := m.dir(name)
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(fixed), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func (m *Manager) Delete(name string) error {
	dir, err := m.dir(name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("编排项目不存在")
		}
		return err
	}
	return os.RemoveAll(dir)
}

func (m *Manager) Run(ctx context.Context, name, action string) (string, error) {
	return m.RunOpts(ctx, name, RunOptions{Action: action})
}

func (m *Manager) RunStream(ctx context.Context, name, action string, report func(string)) error {
	return m.RunStreamOpts(ctx, name, RunOptions{Action: action}, report)
}

func streamCmd(ctx context.Context, cmd *exec.Cmd, report func(string)) error {
	pipeR, pipeW := io.Pipe()
	cmd.Stdout = pipeW
	cmd.Stderr = pipeW
	done := make(chan struct{})
	var tail []string
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(pipeR)
		scanner.Buffer(make([]byte, 64*1024), 256*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			tail = append(tail, line)
			if len(tail) > 8 {
				tail = tail[len(tail)-8:]
			}
			if report != nil {
				report(line)
			}
		}
	}()
	err := cmd.Run()
	_ = pipeW.Close()
	<-done
	_, err = finishCompose(ctx, strings.Join(tail, "\n"), err)
	return err
}

func finishCompose(ctx context.Context, text string, err error) (string, error) {
	if err == nil {
		return text, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return text, fmt.Errorf("操作超时")
	}
	var execErr *exec.Error
	if errors.As(err, &execErr) {
		return "", fmt.Errorf("未找到 docker 命令，请先安装 Docker")
	}
	msg := strings.TrimSpace(text)
	if strings.Contains(msg, "is not a docker command") {
		return text, fmt.Errorf("未安装 Docker Compose 插件，请安装 docker compose")
	}
	if msg == "" {
		msg = err.Error()
	}
	return text, errors.New(msg)
}

func Available(ctx context.Context) bool {
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	return exec.CommandContext(cctx, "docker", "compose", "version").Run() == nil
}

func (m *Manager) dir(name string) (string, error) {
	if !validName(name) {
		return "", fmt.Errorf("项目名称须为小写字母、数字、下划线或中横线，并以字母或数字开头")
	}
	return filepath.Join(m.root, name), nil
}

// validName matches docker compose -p project name rules (lowercase only).
func validName(name string) bool {
	if name == "" || len(name) > 63 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '_' || r == '-':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func limit(s string) string {
	const max = 200_000
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}
