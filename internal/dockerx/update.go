package dockerx

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
)

func (s *Service) UpdateContainer(ctx context.Context, id string, report func(string)) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	ins, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return s.wrap(err)
	}
	ref, err := updateImageRef(ins)
	if err != nil {
		return err
	}
	if report != nil {
		report("正在拉取 " + ref)
	}
	if err := s.Pull(ctx, ref, report); err != nil {
		return err
	}
	img, err := cli.ImageInspect(ctx, ref)
	if err != nil {
		return s.wrap(err)
	}
	if sameImageID(ins.Image, img.ID) {
		if report != nil {
			report("镜像已是最新")
		}
		return nil
	}
	if report != nil {
		report("镜像有新版本，正在按原配置重建")
	}
	spec, err := planRecreate(ins, ref)
	if err != nil {
		return err
	}
	if err := s.swapContainer(ctx, cli, ins, spec); err != nil {
		return err
	}
	if report != nil {
		if containerRunning(ins) {
			report("容器已启动")
		} else {
			report("镜像已更新，容器保持停止")
		}
	}
	return nil
}

func updateImageRef(ins container.InspectResponse) (string, error) {
	ref := ""
	if ins.Config != nil {
		ref = strings.TrimSpace(ins.Config.Image)
	}
	if ref == "" || strings.HasPrefix(ref, "sha256:") || strings.Contains(ref, "@") {
		return "", fmt.Errorf("容器没有可用的镜像标签，无法拉取更新")
	}
	return NormalizeImage(ref)
}

func sameImageID(a, b string) bool {
	a = strings.TrimPrefix(strings.TrimSpace(a), "sha256:")
	b = strings.TrimPrefix(strings.TrimSpace(b), "sha256:")
	return a != "" && a == b
}

type recreateSpec struct {
	name      string
	previous  string
	cfg       *container.Config
	host      *container.HostConfig
	primary   string
	endpoints map[string]*network.EndpointSettings
	running   bool
}

func planRecreate(ins container.InspectResponse, image string) (recreateSpec, error) {
	if ins.Config == nil || ins.HostConfig == nil {
		return recreateSpec{}, fmt.Errorf("容器配置无法读取")
	}
	name := strings.TrimPrefix(ins.Name, "/")
	if name == "" {
		return recreateSpec{}, fmt.Errorf("容器名称无法读取")
	}
	cfg := *ins.Config
	cfg.Image = image
	host := *ins.HostConfig
	if len(host.Mounts) > 0 {
		cfg.Volumes = nil
		host.Binds = nil
	}
	spec := recreateSpec{
		name:      name,
		previous:  name,
		cfg:       &cfg,
		host:      &host,
		running:   containerRunning(ins),
		endpoints: map[string]*network.EndpointSettings{},
	}
	if isolatedNetwork(host.NetworkMode) {
		return spec, nil
	}
	nets := map[string]*network.EndpointSettings{}
	if ins.NetworkSettings != nil {
		for key, endpoint := range ins.NetworkSettings.Networks {
			nets[key] = endpoint
		}
	}
	primary := string(host.NetworkMode)
	if host.NetworkMode.IsDefault() {
		primary = ""
	}
	if _, ok := nets[primary]; primary != "" && !ok {
		primary = ""
	}
	if primary == "" {
		names := make([]string, 0, len(nets))
		for key := range nets {
			names = append(names, key)
		}
		sort.Strings(names)
		if len(names) > 0 {
			primary = names[0]
		}
	}
	spec.primary = primary
	for key, endpoint := range nets {
		spec.endpoints[key] = keepEndpoint(key, endpoint, name)
	}
	if primary != "" {
		if _, ok := spec.endpoints[primary]; !ok {
			spec.endpoints[primary] = &network.EndpointSettings{}
		}
		host.NetworkMode = container.NetworkMode(primary)
	}
	return spec, nil
}

func isolatedNetwork(mode container.NetworkMode) bool {
	switch strings.ToLower(string(mode)) {
	case "host", "none":
		return true
	default:
		return mode.IsContainer()
	}
}

func keepEndpoint(networkName string, endpoint *network.EndpointSettings, containerName string) *network.EndpointSettings {
	out := &network.EndpointSettings{}
	if endpoint == nil {
		return out
	}
	out.GwPriority = endpoint.GwPriority
	if len(endpoint.DriverOpts) > 0 {
		out.DriverOpts = map[string]string{}
		for key, value := range endpoint.DriverOpts {
			out.DriverOpts[key] = value
		}
	}
	for _, alias := range endpoint.Aliases {
		if alias == "" || alias == containerName {
			continue
		}
		out.Aliases = append(out.Aliases, alias)
	}
	// 不固定 IPv4：重建/恢复后易与其它容器冲突。统一网络用容器名解析即可。
	_ = networkName
	return out
}

func containerRunning(ins container.InspectResponse) bool {
	if ins.State == nil {
		return false
	}
	return ins.State.Running || ins.State.Paused || ins.State.Status == container.StateRestarting
}

func (s *Service) swapContainer(ctx context.Context, cli *client.Client, ins container.InspectResponse, spec recreateSpec) error {
	id := ins.ID
	base := spec.previous
	if base == "" {
		base = spec.name
	}
	if spec.name != base {
		if _, err := cli.ContainerInspect(ctx, spec.name); err == nil {
			return fmt.Errorf("同名容器已存在")
		} else if !client.IsErrNotFound(err) && !strings.Contains(err.Error(), "No such container") {
			return s.wrap(err)
		}
	}
	if spec.running {
		if err := cli.ContainerStop(ctx, id, container.StopOptions{}); err != nil {
			return s.wrap(err)
		}
	}
	if err := cli.ContainerRename(ctx, id, base+"-old"); err != nil {
		if spec.running {
			_ = cli.ContainerStart(ctx, id, container.StartOptions{})
		}
		return s.wrap(err)
	}
	for name := range spec.endpoints {
		if err := cli.NetworkDisconnect(ctx, name, id, true); err != nil && !disconnectMissing(err) {
			s.restoreContainer(ctx, cli, id, spec)
			return s.wrap(err)
		}
	}
	var netCfg *network.NetworkingConfig
	if spec.primary != "" {
		spec.host.NetworkMode = container.NetworkMode(spec.primary)
		netCfg = &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
			spec.primary: spec.endpoints[spec.primary],
		}}
	}
	created, err := cli.ContainerCreate(ctx, spec.cfg, spec.host, netCfg, nil, spec.name)
	if err != nil {
		s.restoreContainer(ctx, cli, id, spec)
		return s.wrap(err)
	}
	for name, endpoint := range spec.endpoints {
		if name == spec.primary {
			continue
		}
		if err := cli.NetworkConnect(ctx, name, created.ID, endpoint); err != nil && !alreadyAttached(err) {
			_ = cli.ContainerRemove(ctx, created.ID, container.RemoveOptions{Force: true})
			s.restoreContainer(ctx, cli, id, spec)
			return s.wrap(err)
		}
	}
	if spec.running {
		if err := cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
			_ = cli.ContainerRemove(ctx, created.ID, container.RemoveOptions{Force: true})
			s.restoreContainer(ctx, cli, id, spec)
			return fmt.Errorf("新容器启动失败：%s", s.wrap(err).Error())
		}
	}
	if err := cli.ContainerRemove(ctx, id, container.RemoveOptions{Force: true}); err != nil {
		return fmt.Errorf("新容器已启动，旧容器 %s-old 未能删除：%s", base, s.wrap(err).Error())
	}
	return nil
}

func (s *Service) restoreContainer(ctx context.Context, cli *client.Client, id string, spec recreateSpec) {
	for name, endpoint := range spec.endpoints {
		_ = cli.NetworkConnect(ctx, name, id, endpoint)
	}
	base := spec.previous
	if base == "" {
		base = spec.name
	}
	_ = cli.ContainerRename(ctx, id, base)
	if spec.running {
		_ = cli.ContainerStart(ctx, id, container.StartOptions{})
	}
}

// RecreateContainer rebuilds a container from its current config and local image.
func (s *Service) RecreateContainer(ctx context.Context, id string, report func(string)) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	ins, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return s.wrap(err)
	}
	ref := ""
	if ins.Config != nil {
		ref = strings.TrimSpace(ins.Config.Image)
	}
	if ref == "" {
		ref = strings.TrimSpace(ins.Image)
	}
	if ref == "" {
		return fmt.Errorf("容器没有可用的镜像")
	}
	if report != nil {
		report("正在按当前配置重建，不拉取镜像")
	}
	spec, err := planRecreate(ins, ref)
	if err != nil {
		return err
	}
	if err := s.swapContainer(ctx, cli, ins, spec); err != nil {
		return err
	}
	if report != nil {
		if spec.running {
			report("容器已按原配置重新启动")
		} else {
			report("容器已重建，保持停止")
		}
	}
	return nil
}

func disconnectMissing(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "is not connected") || strings.Contains(msg, "not connected")
}

func alreadyAttached(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already exists") || strings.Contains(msg, "already attached")
}
