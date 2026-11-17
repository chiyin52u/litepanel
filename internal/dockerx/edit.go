package dockerx

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
)

type HealthEdit struct {
	Test           string `json:"test"`
	IntervalSec    int    `json:"intervalSec"`
	TimeoutSec     int    `json:"timeoutSec"`
	Retries        int    `json:"retries"`
	StartPeriodSec int    `json:"startPeriodSec"`
}

type EditSpec struct {
	Name        string
	Image       string
	Ports       []string
	Env         []string
	Volumes     []string
	Restart     string
	Command     string
	Entrypoint  string
	User        string
	WorkingDir  string
	NetworkMode string
	Networks    []string
	Privileged  bool
	MemoryMB    int64
	CPUMillis   int64
	Health      HealthEdit
	Start       bool
}

type editSnapshot struct {
	Name        string
	Image       string
	Ports       []string
	Env         []string
	Volumes     []string
	Restart     string
	Command     string
	Entrypoint  string
	User        string
	WorkingDir  string
	NetworkMode string
	Networks    []string
	Privileged  bool
	MemoryMB    int64
	CPUMillis   int64
	Health      HealthEdit
	Running     bool
}

func (s *Service) ValidateEdit(ctx context.Context, id string, edit EditSpec) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	ins, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return s.wrap(err)
	}
	if err := validateEditFields(edit); err != nil {
		return err
	}
	_, err = planEdit(ins, edit)
	return err
}

func (s *Service) ApplyEdit(ctx context.Context, id string, edit EditSpec, report func(string)) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	ins, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return s.wrap(err)
	}
	if err := validateEditFields(edit); err != nil {
		return err
	}
	snap := readEditSnapshot(ins)
	edit = normalizeEditSpec(edit, snap)

	needsRecreate := editNeedsRecreate(snap, edit)
	resourcesChanged := snap.MemoryMB != edit.MemoryMB || snap.CPUMillis != edit.CPUMillis || snap.Restart != edit.Restart
	startChanged := edit.Start != snap.Running

	if !needsRecreate && !resourcesChanged && !startChanged {
		if report != nil {
			report("配置没有变化，且运行状态与「保存后启动」一致")
		}
		return nil
	}
	if !needsRecreate && resourcesChanged {
		if report != nil {
			report("正在更新资源与重启策略")
		}
		if err := s.updateContainerLive(ctx, id, edit); err != nil {
			return err
		}
		if startChanged {
			return s.applyEditStart(ctx, id, edit.Start, report)
		}
		if report != nil {
			report("容器配置已保存")
		}
		return nil
	}
	if !needsRecreate && startChanged {
		return s.applyEditStart(ctx, id, edit.Start, report)
	}

	spec, err := planEdit(ins, edit)
	if err != nil {
		return err
	}
	if report != nil {
		report("正在检查镜像")
	}
	ok, err := s.HasImage(ctx, spec.cfg.Image)
	if err != nil {
		return err
	}
	if !ok {
		if report != nil {
			report("正在拉取镜像")
		}
		if err := s.Pull(ctx, spec.cfg.Image, report); err != nil {
			return err
		}
	}
	if report != nil {
		if edit.Start {
			report("正在按新配置重建并启动容器")
		} else {
			report("正在按新配置重建容器（不启动）")
		}
	}
	if err := s.swapContainer(ctx, cli, ins, spec); err != nil {
		return err
	}
	if report != nil {
		if edit.Start {
			report("容器已按新配置重建并启动")
		} else {
			report("容器已按新配置重建，未启动")
		}
	}
	return nil
}

func (s *Service) applyEditStart(ctx context.Context, id string, start bool, report func(string)) error {
	if start {
		if report != nil {
			report("正在启动容器")
		}
		return s.ContainerAction(ctx, id, "start")
	}
	if report != nil {
		report("正在停止容器")
	}
	return s.ContainerAction(ctx, id, "stop")
}

func (s *Service) updateContainerLive(ctx context.Context, id string, edit EditSpec) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	policy, err := ParseRestartPolicy(edit.Restart)
	if err != nil {
		return err
	}
	update := container.UpdateConfig{RestartPolicy: policy}
	if edit.MemoryMB > 0 {
		update.Memory = edit.MemoryMB * 1024 * 1024
	}
	if edit.CPUMillis > 0 {
		update.NanoCPUs = edit.CPUMillis * 1e6
	}
	_, err = cli.ContainerUpdate(ctx, id, update)
	return s.wrap(err)
}

func planEdit(ins container.InspectResponse, edit EditSpec) (recreateSpec, error) {
	if ins.Config == nil || ins.ContainerJSONBase == nil {
		return recreateSpec{}, fmt.Errorf("容器配置无法读取")
	}
	previous := strings.TrimPrefix(ins.Name, "/")
	name := strings.TrimSpace(edit.Name)
	if name == "" {
		name = previous
	}
	if !ValidName(name) {
		return recreateSpec{}, fmt.Errorf("容器名称只允许字母、数字、点、下划线和中横线，且不能以符号开头")
	}
	mode := strings.TrimSpace(edit.NetworkMode)
	chosen := ""
	networks := make([]string, 0, len(edit.Networks))
	switch mode {
	case "host", "none":
		chosen = mode
	default:
		seen := map[string]bool{}
		for _, item := range edit.Networks {
			item = strings.TrimSpace(item)
			if item == "" || item == "host" || item == "none" || seen[item] {
				continue
			}
			seen[item] = true
			networks = append(networks, item)
		}
		if !seen[PanelNetwork] {
			networks = append([]string{PanelNetwork}, networks...)
		}
		chosen = networks[0]
	}
	labels := map[string]string{}
	if ins.Config.Labels != nil {
		for key, value := range ins.Config.Labels {
			labels[key] = value
		}
	}
	cfg, host, _, err := buildCreate(CreateSpec{
		Name: name, Image: edit.Image, Ports: edit.Ports, Env: edit.Env, Volumes: edit.Volumes,
		Restart: edit.Restart, Command: edit.Command, Entrypoint: edit.Entrypoint,
		User: edit.User, WorkingDir: edit.WorkingDir, Network: chosen, Privileged: edit.Privileged,
		MemoryMB: edit.MemoryMB, CPUMillis: edit.CPUMillis, Health: edit.Health, ClearHealth: true, Labels: labels,
	})
	if err != nil {
		return recreateSpec{}, err
	}
	spec := recreateSpec{
		name: name, previous: previous, cfg: cfg, host: host, running: edit.Start,
		endpoints: map[string]*network.EndpointSettings{},
	}
	if mode == "host" || mode == "none" {
		return spec, nil
	}
	spec.primary = chosen
	var current map[string]*network.EndpointSettings
	if ins.NetworkSettings != nil {
		current = ins.NetworkSettings.Networks
	}
	for _, item := range networks {
		var endpoint *network.EndpointSettings
		if current != nil {
			endpoint = current[item]
		}
		spec.endpoints[item] = keepEndpoint(item, endpoint, name)
	}
	return spec, nil
}

func validateEditFields(edit EditSpec) error {
	if _, err := ParseRestartPolicy(edit.Restart); err != nil {
		return err
	}
	if err := validateResources(edit.MemoryMB, edit.CPUMillis); err != nil {
		return err
	}
	return validateHealth(edit.Health)
}

func validateResources(memoryMB, cpuMillis int64) error {
	if memoryMB < 0 || memoryMB > 1024*1024 {
		return fmt.Errorf("内存限制不合法")
	}
	if cpuMillis < 0 || cpuMillis > 256000 {
		return fmt.Errorf("CPU 限制不合法")
	}
	return nil
}

func validateHealth(h HealthEdit) error {
	if strings.TrimSpace(h.Test) == "" {
		return nil
	}
	if h.IntervalSec < 0 || h.IntervalSec > 86400 {
		return fmt.Errorf("健康检查间隔不合法")
	}
	if h.TimeoutSec < 0 || h.TimeoutSec > 3600 {
		return fmt.Errorf("健康检查超时不合法")
	}
	if h.Retries < 0 || h.Retries > 100 {
		return fmt.Errorf("健康检查重试次数不合法")
	}
	if h.StartPeriodSec < 0 || h.StartPeriodSec > 86400 {
		return fmt.Errorf("健康检查启动宽限期不合法")
	}
	if len(h.Test) > 512 || strings.ContainsAny(h.Test, "\r\n") {
		return fmt.Errorf("健康检查命令不合法")
	}
	return nil
}

func applyContainerResources(host *container.HostConfig, memoryMB, cpuMillis int64) {
	if host == nil {
		return
	}
	if memoryMB > 0 {
		host.Memory = memoryMB * 1024 * 1024
	} else {
		host.Memory = 0
	}
	if cpuMillis > 0 {
		host.NanoCPUs = cpuMillis * 1e6
	} else {
		host.NanoCPUs = 0
	}
}

func applyContainerHealth(cfg *container.Config, h HealthEdit) {
	if cfg == nil {
		return
	}
	test := strings.TrimSpace(h.Test)
	if test == "" {
		cfg.Healthcheck = &container.HealthConfig{Test: []string{"NONE"}}
		return
	}
	interval := h.IntervalSec
	if interval <= 0 {
		interval = 30
	}
	timeout := h.TimeoutSec
	if timeout <= 0 {
		timeout = 10
	}
	retries := h.Retries
	if retries <= 0 {
		retries = 3
	}
	startPeriod := h.StartPeriodSec
	if startPeriod < 0 {
		startPeriod = 0
	}
	cfg.Healthcheck = &container.HealthConfig{
		Test:        []string{"CMD-SHELL", test},
		Interval:    time.Duration(interval) * time.Second,
		Timeout:     time.Duration(timeout) * time.Second,
		Retries:     retries,
		StartPeriod: time.Duration(startPeriod) * time.Second,
	}
}

func readHealthDetail(h *container.HealthConfig) HealthDetail {
	if h == nil || len(h.Test) == 0 || h.Test[0] == "NONE" {
		return HealthDetail{}
	}
	out := HealthDetail{
		IntervalSec:    int(h.Interval / time.Second),
		TimeoutSec:     int(h.Timeout / time.Second),
		Retries:        h.Retries,
		StartPeriodSec: int(h.StartPeriod / time.Second),
	}
	switch h.Test[0] {
	case "CMD-SHELL":
		if len(h.Test) > 1 {
			out.Test = h.Test[1]
		}
	case "CMD":
		out.Test = strings.Join(h.Test[1:], " ")
	default:
		out.Test = strings.Join(h.Test, " ")
	}
	return out
}

func readEditSnapshot(ins container.InspectResponse) editSnapshot {
	out := editSnapshot{Restart: "no", Ports: []string{}, Env: []string{}, Volumes: []string{}, Networks: []string{}}
	if ins.State != nil {
		out.Running = ins.State.Running
	}
	if ins.ContainerJSONBase != nil {
		out.Name = strings.TrimPrefix(ins.Name, "/")
		if ins.HostConfig != nil {
			out.Restart = FormatRestartPolicy(ins.HostConfig.RestartPolicy)
			if out.Restart == "" {
				out.Restart = "no"
			}
			out.Privileged = ins.HostConfig.Privileged
			out.NetworkMode = string(ins.HostConfig.NetworkMode)
			if ins.HostConfig.Memory > 0 {
				out.MemoryMB = ins.HostConfig.Memory / (1024 * 1024)
			}
			if ins.HostConfig.NanoCPUs > 0 {
				out.CPUMillis = ins.HostConfig.NanoCPUs / 1e6
			}
			out.Ports = FormatPortBindings(ins.HostConfig.PortBindings)
		}
	}
	if ins.Config != nil {
		if ins.Config.Image != "" {
			out.Image = ins.Config.Image
		}
		out.User = ins.Config.User
		out.WorkingDir = ins.Config.WorkingDir
		out.Env = append([]string{}, ins.Config.Env...)
		out.Command = strings.Join(ins.Config.Cmd, " ")
		out.Entrypoint = strings.Join(ins.Config.Entrypoint, " ")
		detail := readHealthDetail(ins.Config.Healthcheck)
		out.Health = HealthEdit{
			Test: detail.Test, IntervalSec: detail.IntervalSec, TimeoutSec: detail.TimeoutSec,
			Retries: detail.Retries, StartPeriodSec: detail.StartPeriodSec,
		}
	}
	if len(out.Ports) == 0 && ins.NetworkSettings != nil {
		out.Ports = FormatPorts(portsFromMap(ins.NetworkSettings.Ports))
	}
	for _, m := range ins.Mounts {
		out.Volumes = append(out.Volumes, FormatMounts([]MountInfo{{
			Type: string(m.Type), Name: m.Name, Source: m.Source, Destination: m.Destination, RW: m.RW,
		}})...)
	}
	if out.NetworkMode != "host" && out.NetworkMode != "none" {
		out.NetworkMode = "networks"
		if ins.NetworkSettings != nil {
			for name := range ins.NetworkSettings.Networks {
				out.Networks = append(out.Networks, name)
			}
			sort.Strings(out.Networks)
		}
	}
	return out
}

func normalizeEditSpec(edit EditSpec, snap editSnapshot) EditSpec {
	edit.Name = strings.TrimSpace(edit.Name)
	if edit.Name == "" {
		edit.Name = snap.Name
	}
	edit.Image = strings.TrimSpace(edit.Image)
	edit.Restart = strings.TrimSpace(edit.Restart)
	if edit.Restart == "" {
		edit.Restart = "no"
	}
	if policy, err := ParseRestartPolicy(edit.Restart); err == nil {
		edit.Restart = FormatRestartPolicy(policy)
	}
	edit.Command = strings.TrimSpace(edit.Command)
	edit.Entrypoint = strings.TrimSpace(edit.Entrypoint)
	edit.User = strings.TrimSpace(edit.User)
	edit.WorkingDir = strings.TrimSpace(edit.WorkingDir)
	edit.NetworkMode = strings.TrimSpace(edit.NetworkMode)
	if edit.NetworkMode != "host" && edit.NetworkMode != "none" {
		edit.NetworkMode = "networks"
		seen := map[string]bool{}
		nets := make([]string, 0, len(edit.Networks)+1)
		for _, item := range edit.Networks {
			item = strings.TrimSpace(item)
			if item == "" || item == "host" || item == "none" || seen[item] {
				continue
			}
			seen[item] = true
			nets = append(nets, item)
		}
		if !seen[PanelNetwork] {
			nets = append([]string{PanelNetwork}, nets...)
		}
		sort.Strings(nets)
		edit.Networks = nets
	} else {
		edit.Networks = nil
	}
	edit.Health.Test = strings.TrimSpace(edit.Health.Test)
	edit.Ports = normalizeLines(edit.Ports)
	edit.Env = normalizeLines(edit.Env)
	edit.Volumes = normalizeLines(edit.Volumes)
	return edit
}

func normalizeLines(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

func editNeedsRecreate(snap editSnapshot, edit EditSpec) bool {
	if edit.Name != snap.Name || edit.Image != snap.Image {
		return true
	}
	if edit.Command != strings.TrimSpace(snap.Command) || edit.Entrypoint != strings.TrimSpace(snap.Entrypoint) {
		return true
	}
	if edit.User != snap.User || edit.WorkingDir != snap.WorkingDir || edit.Privileged != snap.Privileged {
		return true
	}
	if edit.NetworkMode != snap.NetworkMode {
		return true
	}
	if edit.NetworkMode == "networks" && !sameStrings(edit.Networks, snap.Networks) {
		return true
	}
	if !sameStrings(edit.Ports, normalizeLines(snap.Ports)) {
		return true
	}
	if !sameStrings(edit.Env, normalizeLines(snap.Env)) {
		return true
	}
	if !sameStrings(edit.Volumes, normalizeLines(snap.Volumes)) {
		return true
	}
	return !sameHealth(snap.Health, edit.Health)
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameHealth(a, b HealthEdit) bool {
	if strings.TrimSpace(a.Test) == "" && strings.TrimSpace(b.Test) == "" {
		return true
	}
	if strings.TrimSpace(a.Test) != strings.TrimSpace(b.Test) {
		return false
	}
	ai, at, ar, as := healthDefaults(a)
	bi, bt, br, bs := healthDefaults(b)
	return ai == bi && at == bt && ar == br && as == bs
}

func healthDefaults(h HealthEdit) (interval, timeout, retries, start int) {
	interval = h.IntervalSec
	if interval <= 0 {
		interval = 30
	}
	timeout = h.TimeoutSec
	if timeout <= 0 {
		timeout = 10
	}
	retries = h.Retries
	if retries <= 0 {
		retries = 3
	}
	start = h.StartPeriodSec
	if start < 0 {
		start = 0
	}
	return
}
