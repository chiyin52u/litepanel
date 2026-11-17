package dockerx

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/go-connections/nat"
)

const nginxConfDest = "/usr/local/openresty/nginx/conf/nginx.conf"

type OpenRestyState struct {
	Installed   bool
	Running     bool
	Image       string
	Restart     string
	NetworkMode string
	ConfSource  string
	Binds       []string
}

type OpenRestySpec struct {
	Name         string
	Image        string
	Restart      string
	NetworkMode  string
	Binds        []string
	PublishPorts []string
}

func (s *Service) OpenRestyState(ctx context.Context, name string) (OpenRestyState, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return OpenRestyState{}, err
	}
	ins, err := cli.ContainerInspect(ctx, name)
	if err != nil {
		if client.IsErrNotFound(err) || strings.Contains(err.Error(), "No such container") {
			return OpenRestyState{}, nil
		}
		return OpenRestyState{}, s.wrap(err)
	}
	state := OpenRestyState{Installed: true}
	if ins.State != nil {
		state.Running = ins.State.Running
	}
	if ins.Config != nil {
		state.Image = ins.Config.Image
	}
	if ins.HostConfig != nil {
		state.Restart = string(ins.HostConfig.RestartPolicy.Name)
		if state.Restart == "" {
			state.Restart = "no"
		}
		state.NetworkMode = string(ins.HostConfig.NetworkMode)
		state.Binds = append([]string{}, ins.HostConfig.Binds...)
	}
	for _, bind := range state.Binds {
		src, dst := splitBind(bind)
		if dst == nginxConfDest {
			state.ConfSource = src
		}
	}
	return state, nil
}

func (s *Service) CreateOpenResty(ctx context.Context, spec OpenRestySpec) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	if _, err := cli.ContainerInspect(ctx, spec.Name); err == nil {
		return fmt.Errorf("容器已存在")
	} else if !client.IsErrNotFound(err) && !strings.Contains(err.Error(), "No such container") {
		return s.wrap(err)
	}
	mode := spec.NetworkMode
	if mode == "" || mode == "host" || mode == "bridge" {
		mode = PanelNetwork
	}
	if mode == PanelNetwork {
		if err := s.EnsureNetwork(ctx, PanelNetwork); err != nil {
			return err
		}
	}
	exposed, ports, err := openRestyPorts(mode, spec.PublishPorts)
	if err != nil {
		return err
	}
	cfg := &container.Config{
		Image: spec.Image,
		Cmd:   []string{"/usr/local/openresty/bin/openresty", "-g", "daemon off;"},
		Env:   EnsureTimezone(nil),
	}
	binds := append([]string{}, spec.Binds...)
	host := &container.HostConfig{
		Binds:         binds,
		NetworkMode:   container.NetworkMode(mode),
		RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyMode(spec.Restart)},
	}
	netCfg := &network.NetworkingConfig{}
	if mode != "host" && mode != "none" {
		netCfg.EndpointsConfig = map[string]*network.EndpointSettings{mode: {}}
	}
	if ports != nil {
		cfg.ExposedPorts = exposed
		host.PortBindings = ports
	}
	resp, err := cli.ContainerCreate(ctx, cfg, host, netCfg, nil, spec.Name)
	if err != nil {
		if strings.Contains(err.Error(), "No such image") {
			return fmt.Errorf("本地没有镜像 %s", spec.Image)
		}
		return s.wrap(err)
	}
	if err := cli.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		_ = cli.ContainerRemove(ctx, resp.ID, container.RemoveOptions{Force: true})
		return s.wrap(err)
	}
	return nil
}

func (s *Service) WaitRunning(ctx context.Context, name string, timeout time.Duration) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for {
		ins, err := cli.ContainerInspect(ctx, name)
		if err != nil {
			return s.wrap(err)
		}
		if ins.State != nil && ins.State.Running && !ins.State.Restarting {
			return nil
		}
		if time.Now().After(deadline) {
			status := "未运行"
			if ins.State != nil && ins.State.Error != "" {
				status = ins.State.Error
			} else if ins.State != nil && ins.State.Status != "" {
				status = ins.State.Status
			}
			return fmt.Errorf("OpenResty 未能启动（%s）", status)
		}
		timer := time.NewTimer(300 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func openRestyPorts(mode string, publish []string) (nat.PortSet, nat.PortMap, error) {
	if mode == "host" {
		return nil, nil, nil
	}
	if len(publish) == 0 {
		publish = []string{"80/tcp", "443/tcp"}
	}
	set := nat.PortSet{}
	bindings := nat.PortMap{}
	for _, item := range publish {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			item += "/tcp"
		}
		key := nat.Port(item)
		hostPort, err := nat.ParsePort(key.Port())
		if err != nil || hostPort < 1 || hostPort > 65535 {
			return nil, nil, fmt.Errorf("发布端口不合法：%s", item)
		}
		proto := key.Proto()
		if proto != "tcp" && proto != "udp" {
			return nil, nil, fmt.Errorf("发布端口协议只能是 tcp 或 udp：%s", item)
		}
		set[key] = struct{}{}
		bindings[key] = []nat.PortBinding{{HostPort: key.Port()}}
	}
	if len(bindings) == 0 {
		return openRestyPorts(mode, []string{"80/tcp", "443/tcp"})
	}
	return set, bindings, nil
}

func splitBind(bind string) (string, string) {
	if strings.HasSuffix(bind, ":ro") || strings.HasSuffix(bind, ":rw") {
		bind = bind[:strings.LastIndex(bind, ":")]
	}
	i := strings.LastIndex(bind, ":")
	if i < 0 {
		return bind, ""
	}
	return bind[:i], bind[i+1:]
}
