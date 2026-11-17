package dockerx

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/client"
)

var errDockerDown = errors.New("无法连接 Docker，请确认服务已启动，并且当前用户可以访问")

type Service struct {
	mu  sync.Mutex
	cli *client.Client
}

func New() *Service { return &Service{} }

func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cli != nil {
		s.cli.Close()
		s.cli = nil
	}
}

func (s *Service) conn(ctx context.Context) (*client.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cli != nil {
		return s.cli, nil
	}
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, dockerDown(err)
	}
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := cli.Ping(pctx); err != nil {
		cli.Close()
		return nil, dockerDown(err)
	}
	s.cli = cli
	return s.cli, nil
}

func (s *Service) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cli != nil {
		s.cli.Close()
		s.cli = nil
	}
}

func (s *Service) wrap(err error) error {
	if err == nil {
		return nil
	}
	if isConnErr(err) {
		s.drop()
		return dockerDown(err)
	}
	msg := err.Error()
	if strings.Contains(msg, "No such container") {
		return fmt.Errorf("容器不存在")
	}
	if strings.Contains(msg, "No such image") {
		return fmt.Errorf("镜像不存在")
	}
	if strings.Contains(msg, "No such network") {
		return fmt.Errorf("网络不存在")
	}
	if strings.Contains(msg, "no such volume") {
		return fmt.Errorf("存储卷不存在")
	}
	if strings.Contains(strings.ToLower(msg), "bind source path does not exist") {
		return fmt.Errorf("本地挂载目录不存在，请使用绝对路径；保存时会自动创建缺失目录")
	}
	if strings.Contains(msg, "is restarting, wait until the container is running") {
		return fmt.Errorf("容器正在反复重启，暂时无法执行命令")
	}
	return err
}

func dockerDown(err error) error {
	log.Printf("docker: %v", err)
	return errDockerDown
}

func isConnErr(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "cannot connect") ||
		strings.Contains(m, "error during connect") ||
		strings.Contains(m, "dial unix") ||
		strings.Contains(m, "npipe") ||
		strings.Contains(m, "connection refused")
}
