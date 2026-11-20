package dockerx

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/strslice"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/docker/go-connections/nat"
)

type Port struct {
	IP      string `json:"ip,omitempty"`
	Private uint16 `json:"private"`
	Public  uint16 `json:"public,omitempty"`
	Type    string `json:"type"`
}

type Address struct {
	Network string `json:"network"`
	IP      string `json:"ip"`
}

type Container struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Image         string            `json:"image"`
	State         string            `json:"state"`
	Status        string            `json:"status"`
	Created       int64             `json:"created"`
	Ports         []Port            `json:"ports"`
	Networks      []string          `json:"networks"`
	Addresses     []Address         `json:"addresses"`
	Labels        map[string]string `json:"-"`
	Origin        string            `json:"origin,omitempty"`
	Command       string            `json:"command,omitempty"`
	RestartPolicy string            `json:"restartPolicy,omitempty"`
	RestartRetry  int               `json:"restartRetry,omitempty"`
	RestartCount  int               `json:"restartCount,omitempty"`
	RestartStorm  bool              `json:"restartStorm,omitempty"`
	HealthStatus  string            `json:"healthStatus,omitempty"`
}

type MountInfo struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	RW          bool   `json:"rw"`
}

type HealthDetail struct {
	Test           string `json:"test"`
	IntervalSec    int    `json:"intervalSec"`
	TimeoutSec     int    `json:"timeoutSec"`
	Retries        int    `json:"retries"`
	StartPeriodSec int    `json:"startPeriodSec"`
}

type ContainerDetail struct {
	Container
	PID           int          `json:"pid"`
	ExitCode      int          `json:"exitCode"`
	Error         string       `json:"error,omitempty"`
	StartedAt     string       `json:"startedAt"`
	FinishedAt    string       `json:"finishedAt"`
	RestartPolicy string       `json:"restartPolicy"`
	RestartRetry  int          `json:"restartRetry,omitempty"`
	RestartCount  int          `json:"restartCount"`
	NetworkMode   string       `json:"networkMode,omitempty"`
	User          string       `json:"user,omitempty"`
	WorkingDir    string       `json:"workingDir,omitempty"`
	Privileged    bool         `json:"privileged"`
	MemoryMB      int64        `json:"memoryMB"`
	CPUMillis     int64        `json:"cpuMillis"`
	Health        HealthDetail `json:"health"`
	Env           []string     `json:"env"`
	Cmd           []string     `json:"cmd"`
	Entrypoint    []string     `json:"entrypoint"`
	Mounts        []MountInfo  `json:"mounts"`
	PortLines     []string     `json:"portLines"`
	MountLines    []string     `json:"mountLines"`
}

type CreateSpec struct {
	Name           string
	Image          string
	Ports          []string
	Env            []string
	Volumes        []string
	Restart        string
	Command        string   // space-separated; ignored when Cmd is set
	Cmd            []string // preferred argv, preserves multi-word args
	Entrypoint     string   // space-separated; ignored when EntrypointArgs is set
	EntrypointArgs []string
	User           string
	WorkingDir     string
	NetworkMode    string // host | none | networks（空则兼容旧字段 Network）
	Network        string // 主网络；host/none 时即模式名
	Networks       []string
	Privileged     bool
	Start          bool
	MemoryMB       int64
	CPUMillis      int64
	Health         HealthEdit
	ClearHealth    bool
	Labels         map[string]string
}

type CreateResult struct {
	ID      string `json:"id"`
	Started bool   `json:"started"`
	Warning string `json:"warning,omitempty"`
}

type ExecResult struct {
	Output   string `json:"output"`
	ExitCode int    `json:"exitCode"`
}

func (s *Service) ListContainers(ctx context.Context) ([]Container, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	items, err := cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return nil, s.wrap(err)
	}
	out := make([]Container, 0, len(items))
	for _, item := range items {
		out = append(out, summaryToContainer(item))
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := stateRank(out[i].State), stateRank(out[j].State)
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (s *Service) InspectContainer(ctx context.Context, id string) (ContainerDetail, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return ContainerDetail{}, err
	}
	ins, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return ContainerDetail{}, s.wrap(err)
	}
	d := ContainerDetail{
		Env:        []string{},
		Cmd:        []string{},
		Entrypoint: []string{},
		Mounts:     []MountInfo{},
		Container:  Container{Ports: []Port{}, Networks: []string{}, Addresses: []Address{}},
	}
	if base := ins.ContainerJSONBase; base != nil {
		d.ID = base.ID
		d.Name = strings.TrimPrefix(base.Name, "/")
		d.Image = base.Image
		d.RestartCount = base.RestartCount
		if base.State != nil {
			d.State = string(base.State.Status)
			d.Status = d.State
			d.PID = base.State.Pid
			d.ExitCode = base.State.ExitCode
			d.Error = strings.TrimSpace(base.State.Error)
			d.StartedAt = base.State.StartedAt
			d.FinishedAt = base.State.FinishedAt
			if d.Error != "" && d.State != "running" {
				d.Status = d.State + " · " + d.Error
			}
			if base.State.Health != nil && base.State.Health.Status != "" {
				d.HealthStatus = strings.ToLower(string(base.State.Health.Status))
			}
		}
		if base.HostConfig != nil {
			d.RestartPolicy = FormatRestartPolicy(base.HostConfig.RestartPolicy)
			d.RestartRetry = base.HostConfig.RestartPolicy.MaximumRetryCount
			d.Privileged = base.HostConfig.Privileged
			d.NetworkMode = string(base.HostConfig.NetworkMode)
			if d.RestartPolicy == "" {
				d.RestartPolicy = "no"
			}
			d.RestartStorm = observeRestartStorm(d.ID, d.RestartCount, d.State, d.RestartPolicy)
			if base.HostConfig.Memory > 0 {
				d.MemoryMB = base.HostConfig.Memory / (1024 * 1024)
			}
			if base.HostConfig.NanoCPUs > 0 {
				d.CPUMillis = base.HostConfig.NanoCPUs / 1e6
			}
			if lines := FormatPortBindings(base.HostConfig.PortBindings); len(lines) > 0 {
				d.PortLines = lines
			}
		}
	}
	if ins.Config != nil {
		if ins.Config.Image != "" {
			d.Image = ins.Config.Image
		}
		d.User = ins.Config.User
		d.WorkingDir = ins.Config.WorkingDir
		d.Env = append(d.Env, ins.Config.Env...)
		d.Cmd = append(d.Cmd, ins.Config.Cmd...)
		d.Entrypoint = append(d.Entrypoint, ins.Config.Entrypoint...)
		d.Command = strings.Join(d.Cmd, " ")
		d.Labels = ins.Config.Labels
		d.Health = readHealthDetail(ins.Config.Healthcheck)
	}
	for _, m := range ins.Mounts {
		d.Mounts = append(d.Mounts, MountInfo{
			Type: string(m.Type), Name: m.Name, Source: m.Source, Destination: m.Destination, RW: m.RW,
		})
	}
	if ins.NetworkSettings != nil {
		for name := range ins.NetworkSettings.Networks {
			d.Networks = append(d.Networks, name)
		}
		sort.Strings(d.Networks)
		d.Addresses = networkAddresses(ins.NetworkSettings.Networks)
		d.Ports = portsFromMap(ins.NetworkSettings.Ports)
	}
	if len(d.PortLines) == 0 {
		d.PortLines = FormatPorts(d.Ports)
	}
	d.MountLines = FormatMounts(d.Mounts)
	return d, nil
}

func (s *Service) ContainerAction(ctx context.Context, id, action string) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	var opErr error
	switch action {
	case "start":
		opErr = cli.ContainerStart(ctx, id, container.StartOptions{})
		if opErr != nil {
			return s.startFailure(ctx, id, opErr)
		}
		return nil
	case "stop":
		opErr = cli.ContainerStop(ctx, id, container.StopOptions{})
	case "restart":
		opErr = cli.ContainerRestart(ctx, id, container.StopOptions{})
		if opErr != nil {
			return s.startFailure(ctx, id, opErr)
		}
		return nil
	case "pause":
		opErr = cli.ContainerPause(ctx, id)
	case "unpause":
		opErr = cli.ContainerUnpause(ctx, id)
	default:
		return fmt.Errorf("不支持的操作")
	}
	return s.wrap(opErr)
}

func (s *Service) startFailure(ctx context.Context, id string, cause error) error {
	msg := strings.TrimSpace(cause.Error())
	if detail, err := s.InspectContainer(ctx, id); err == nil && detail.Error != "" {
		msg = detail.Error
	}
	return fmt.Errorf("启动失败：%s", friendlyStartError(msg))
}

func friendlyStartError(msg string) string {
	msg = strings.TrimSpace(msg)
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "address already in use"):
		return msg + "（通常是固定 IP 或宿主机端口被占用）"
	case strings.Contains(lower, "port is already allocated"):
		return msg + "（宿主机端口已被占用）"
	default:
		return msg
	}
}

func (s *Service) CommitContainer(ctx context.Context, id, ref, comment string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errEmpty("容器")
	}
	ref, err := NormalizeImage(ref)
	if err != nil {
		return "", err
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return "", err
	}
	resp, err := cli.ContainerCommit(ctx, id, container.CommitOptions{
		Reference: ref,
		Comment:   strings.TrimSpace(comment),
		Pause:     true,
	})
	if err != nil {
		return "", s.wrap(err)
	}
	if resp.ID == "" {
		return ref, nil
	}
	return resp.ID, nil
}

func (s *Service) RemoveContainer(ctx context.Context, id string, force bool) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	return s.wrap(cli.ContainerRemove(ctx, id, container.RemoveOptions{Force: force}))
}

func (s *Service) Logs(ctx context.Context, id, tail, since string) (string, error) {
	text, err := s.readLogs(ctx, id, tail, since)
	if err == nil {
		return text, nil
	}
	// Docker 读日志偶发 EOF / 超时，重试一次；仍失败则按空日志，避免前端一直加载中。
	if !isBenignLogErr(err) {
		return "", err
	}
	time.Sleep(200 * time.Millisecond)
	text, err = s.readLogs(ctx, id, tail, since)
	if err == nil {
		return text, nil
	}
	if isBenignLogErr(err) {
		return "", nil
	}
	return "", err
}

func (s *Service) readLogs(ctx context.Context, id, tail, since string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cli, err := s.conn(cctx)
	if err != nil {
		return "", err
	}
	ins, err := cli.ContainerInspect(cctx, id)
	if err != nil {
		return "", s.wrap(err)
	}
	rc, err := cli.ContainerLogs(cctx, id, container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Timestamps: true,
		Tail:       tail,
		Since:      strings.TrimSpace(since),
	})
	if err != nil {
		return "", s.wrap(err)
	}
	defer rc.Close()
	var buf strings.Builder
	if ins.Config != nil && ins.Config.Tty {
		_, err = io.Copy(&buf, rc)
	} else {
		_, err = stdcopy.StdCopy(&buf, &buf, rc)
	}
	if err != nil && err != io.EOF {
		if buf.Len() == 0 && isBenignLogErr(err) {
			return "", err
		}
		if buf.Len() > 0 && isBenignLogErr(err) {
			return formatContainerLogTimestamps(buf.String()), nil
		}
		return formatContainerLogTimestamps(buf.String()), s.wrap(err)
	}
	return formatContainerLogTimestamps(buf.String()), nil
}

// formatContainerLogTimestamps turns Docker's UTC RFC3339 prefixes into Asia/Shanghai wall time.
func formatContainerLogTimestamps(text string) string {
	if text == "" {
		return text
	}
	loc := logTimezone()
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		ts, rest, ok := cutDockerLogTimestamp(line)
		if !ok {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			t, err = time.Parse(time.RFC3339, ts)
		}
		if err != nil {
			continue
		}
		lines[i] = t.In(loc).Format("2006-01-02 15:04:05") + " " + rest
	}
	return strings.Join(lines, "\n")
}

func cutDockerLogTimestamp(line string) (ts, rest string, ok bool) {
	if len(line) < 21 || line[4] != '-' || line[10] != 'T' {
		return "", line, false
	}
	sp := strings.IndexByte(line, ' ')
	if sp < 20 {
		return "", line, false
	}
	return line[:sp], line[sp+1:], true
}

func logTimezone() *time.Location {
	if loc, err := time.LoadLocation(DefaultTimezone); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*3600)
}

func (s *Service) ClearLogs(ctx context.Context, id string) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	ins, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return s.wrap(err)
	}
	path := ""
	if ins.ContainerJSONBase != nil {
		path = ins.LogPath
	}
	if err := truncateContainerLog(path); err != nil {
		return err
	}
	return nil
}

func truncateContainerLog(path string) error {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." || !filepath.IsAbs(clean) {
		return fmt.Errorf("这个容器的日志不能清理")
	}
	if !strings.HasSuffix(filepath.Base(clean), "-json.log") {
		return fmt.Errorf("这个容器的日志不能清理")
	}
	info, err := os.Stat(clean)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("日志文件不存在")
		}
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("日志路径不合法")
	}
	f, err := os.OpenFile(clean, os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	return f.Close()
}

func isBenignLogErr(err error) bool {
	if err == nil {
		return false
	}
	if cctx, ok := err.(interface{ Timeout() bool }); ok && cctx.Timeout() {
		return true
	}
	m := strings.ToLower(err.Error())
	for _, key := range []string{
		"unexpected eof",
		"file already closed",
		"has been rotated",
		"error grabbing logs",
		"no such file",
		"failed to get log",
		"context deadline exceeded",
		"deadline exceeded",
		"i/o timeout",
	} {
		if strings.Contains(m, key) {
			return true
		}
	}
	return false
}

func (s *Service) Exec(ctx context.Context, id, cmd string, raw bool) (ExecResult, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return ExecResult{}, err
	}
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ExecResult{}, fmt.Errorf("命令不能为空")
	}
	variants := execArgvVariants(cmd, raw)
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var createdID string
	var lastErr error
	for _, argv := range variants {
		created, err := cli.ContainerExecCreate(cctx, id, container.ExecOptions{
			AttachStdout: true,
			AttachStderr: true,
			Cmd:          argv,
			Env:          []string{"TERM=xterm-256color", "LANG=C.UTF-8"},
		})
		if err != nil {
			lastErr = err
			continue
		}
		createdID = created.ID
		lastErr = nil
		break
	}
	if createdID == "" {
		return ExecResult{}, s.wrap(lastErr)
	}
	attach, err := cli.ContainerExecAttach(cctx, createdID, container.ExecAttachOptions{})
	if err != nil {
		return ExecResult{}, s.wrap(err)
	}
	defer attach.Close()
	var buf strings.Builder
	if _, err := stdcopy.StdCopy(&buf, &buf, attach.Reader); err != nil && err != io.EOF {
		return ExecResult{}, s.wrap(err)
	}
	info, err := cli.ContainerExecInspect(cctx, createdID)
	if err != nil {
		return ExecResult{Output: limitText(buf.String())}, s.wrap(err)
	}
	return ExecResult{Output: limitText(buf.String()), ExitCode: info.ExitCode}, nil
}

// execArgvVariants prefers bash -lc for pipes/redirects/globs, then POSIX sh -c.
func execArgvVariants(cmd string, raw bool) [][]string {
	if raw {
		argv := strings.Fields(cmd)
		if len(argv) == 0 {
			return nil
		}
		return [][]string{argv}
	}
	return [][]string{
		{"sh", "-c", cmd},
		{"/bin/sh", "-c", cmd},
		{"bash", "-lc", cmd},
		{"/bin/bash", "-lc", cmd},
	}
}

func ValidateCreate(spec CreateSpec) error {
	NormalizeCreateNetworks(&spec)
	_, _, _, err := buildCreate(spec)
	return err
}

// NormalizeCreateNetworks 与编辑一致：host/none 单模式；否则强制加入 litepanel，主网络优先 litepanel。
func NormalizeCreateNetworks(spec *CreateSpec) {
	if spec == nil {
		return
	}
	mode := strings.TrimSpace(spec.NetworkMode)
	legacy := strings.TrimSpace(spec.Network)
	if mode == "" {
		switch legacy {
		case "host", "none":
			mode = legacy
		default:
			mode = "networks"
		}
	}
	if mode == "host" || mode == "none" {
		spec.NetworkMode = mode
		spec.Network = mode
		spec.Networks = nil
		return
	}
	seen := map[string]bool{}
	nets := make([]string, 0, len(spec.Networks)+2)
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || name == "host" || name == "none" || name == "bridge" || seen[name] {
			return
		}
		seen[name] = true
		nets = append(nets, name)
	}
	for _, item := range spec.Networks {
		add(item)
	}
	if legacy != "" && legacy != "bridge" && legacy != PanelNetwork {
		add(legacy)
	}
	if !seen[PanelNetwork] {
		nets = append([]string{PanelNetwork}, nets...)
	} else {
		rest := make([]string, 0, len(nets))
		for _, item := range nets {
			if item != PanelNetwork {
				rest = append(rest, item)
			}
		}
		sort.Strings(rest)
		nets = append([]string{PanelNetwork}, rest...)
	}
	spec.NetworkMode = "networks"
	spec.Network = PanelNetwork
	spec.Networks = nets
}

func buildCreate(spec CreateSpec) (*container.Config, *container.HostConfig, *network.NetworkingConfig, error) {
	image, err := NormalizeImage(spec.Image)
	if err != nil {
		return nil, nil, nil, err
	}
	if spec.Name != "" && !ValidName(spec.Name) {
		return nil, nil, nil, fmt.Errorf("容器名称只允许字母、数字、点、下划线和中横线")
	}
	exposed := nat.PortSet{}
	binds := nat.PortMap{}
	for _, line := range spec.Ports {
		pub, err := ParsePort(line)
		if err != nil {
			return nil, nil, nil, err
		}
		exposed[pub.port] = struct{}{}
		binds[pub.port] = append(binds[pub.port], nat.PortBinding{HostIP: pub.hostIP, HostPort: pub.hostPort})
	}
	var env []string
	for _, line := range spec.Env {
		item, err := ParseEnv(line)
		if err != nil {
			return nil, nil, nil, err
		}
		env = append(env, item)
	}
	env = EnsureTimezone(env)
	mounts := make([]mount.Mount, 0, len(spec.Volumes))
	for _, line := range spec.Volumes {
		item, err := ParseMount(line)
		if err != nil {
			return nil, nil, nil, err
		}
		mounts = append(mounts, item)
	}
	if err := ensureBindMounts(mounts); err != nil {
		return nil, nil, nil, err
	}
	restartPolicy, err := ParseRestartPolicy(spec.Restart)
	if err != nil {
		return nil, nil, nil, err
	}
	if spec.Network != "" && spec.Network != "bridge" && spec.Network != "host" && spec.Network != "none" && !ValidName(spec.Network) {
		return nil, nil, nil, fmt.Errorf("网络名称不合法")
	}
	for _, name := range spec.Networks {
		name = strings.TrimSpace(name)
		if name == "" || name == "host" || name == "none" || name == "bridge" || name == PanelNetwork {
			continue
		}
		if !ValidName(name) {
			return nil, nil, nil, fmt.Errorf("网络名称不合法")
		}
	}
	cfg := &container.Config{Image: image, Env: env, ExposedPorts: exposed, Labels: spec.Labels}
	if strings.TrimSpace(spec.User) != "" {
		cfg.User = strings.TrimSpace(spec.User)
	}
	if dir := strings.TrimSpace(spec.WorkingDir); dir != "" {
		if !strings.HasPrefix(dir, "/") {
			return nil, nil, nil, fmt.Errorf("工作目录必须是绝对路径")
		}
		cfg.WorkingDir = dir
	}
	if len(spec.EntrypointArgs) > 0 {
		cfg.Entrypoint = strslice.StrSlice(append([]string{}, spec.EntrypointArgs...))
	} else if strings.TrimSpace(spec.Entrypoint) != "" {
		cfg.Entrypoint = strslice.StrSlice(strings.Fields(spec.Entrypoint))
	}
	if len(spec.Cmd) > 0 {
		cfg.Cmd = strslice.StrSlice(append([]string{}, spec.Cmd...))
	} else if strings.TrimSpace(spec.Command) != "" {
		cfg.Cmd = strslice.StrSlice(strings.Fields(spec.Command))
	}
	if err := validateResources(spec.MemoryMB, spec.CPUMillis); err != nil {
		return nil, nil, nil, err
	}
	if err := validateHealth(spec.Health); err != nil {
		return nil, nil, nil, err
	}
	hostCfg := &container.HostConfig{
		PortBindings:  binds,
		Mounts:        mounts,
		RestartPolicy: restartPolicy,
		Privileged:    spec.Privileged,
	}
	applyContainerResources(hostCfg, spec.MemoryMB, spec.CPUMillis)
	if strings.TrimSpace(spec.Health.Test) != "" || spec.ClearHealth {
		applyContainerHealth(cfg, spec.Health)
	}
	var netCfg *network.NetworkingConfig
	if spec.Network == "host" || spec.Network == "none" {
		hostCfg.NetworkMode = container.NetworkMode(spec.Network)
	} else if spec.Network != "" {
		hostCfg.NetworkMode = container.NetworkMode(spec.Network)
		netCfg = &network.NetworkingConfig{
			EndpointsConfig: map[string]*network.EndpointSettings{
				spec.Network: {},
			},
		}
	}
	return cfg, hostCfg, netCfg, nil
}

type ImageDefaults struct {
	Env        []string
	Cmd        []string
	Entrypoint []string
}

func (s *Service) ImageDefaults(ctx context.Context, ref string) (ImageDefaults, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return ImageDefaults{}, err
	}
	ins, err := cli.ImageInspect(ctx, ref)
	if err != nil {
		if client.IsErrNotFound(err) || strings.Contains(err.Error(), "No such image") {
			return ImageDefaults{}, nil
		}
		return ImageDefaults{}, s.wrap(err)
	}
	out := ImageDefaults{}
	if ins.Config != nil {
		out.Env = append([]string{}, ins.Config.Env...)
		out.Cmd = append([]string{}, ins.Config.Cmd...)
		out.Entrypoint = append([]string{}, ins.Config.Entrypoint...)
	}
	return out, nil
}

func (s *Service) HasImage(ctx context.Context, ref string) (bool, error) {
	ref, err := NormalizeImage(ref)
	if err != nil {
		return false, err
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return false, err
	}
	if _, err := cli.ImageInspect(ctx, ref); err != nil {
		if client.IsErrNotFound(err) || strings.Contains(err.Error(), "No such image") {
			return false, nil
		}
		return false, s.wrap(err)
	}
	return true, nil
}

func (s *Service) CreateContainer(ctx context.Context, spec CreateSpec) (CreateResult, error) {
	NormalizeCreateNetworks(&spec)
	cfg, hostCfg, netCfg, err := buildCreate(spec)
	if err != nil {
		return CreateResult{}, err
	}
	image := cfg.Image
	cli, err := s.conn(ctx)
	if err != nil {
		return CreateResult{}, err
	}
	resp, err := cli.ContainerCreate(ctx, cfg, hostCfg, netCfg, nil, spec.Name)
	if err != nil {
		if strings.Contains(err.Error(), "No such image") {
			return CreateResult{}, fmt.Errorf("本地没有镜像 %s，请先在镜像页拉取", image)
		}
		return CreateResult{}, s.wrap(err)
	}
	primary := strings.TrimSpace(spec.Network)
	for _, name := range spec.Networks {
		name = strings.TrimSpace(name)
		if name == "" || name == primary || name == "host" || name == "none" || name == "bridge" {
			continue
		}
		if err := cli.NetworkConnect(ctx, name, resp.ID, &network.EndpointSettings{}); err != nil && !alreadyAttached(err) {
			_ = cli.ContainerRemove(ctx, resp.ID, container.RemoveOptions{Force: true})
			return CreateResult{}, s.wrap(err)
		}
	}
	result := CreateResult{ID: resp.ID, Warning: strings.Join(resp.Warnings, "；")}
	if !spec.Start {
		return result, nil
	}
	if err := cli.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		startErr := s.startFailure(ctx, resp.ID, err)
		result.Warning = strings.Trim(result.Warning+"；"+startErr.Error(), "；")
		return result, nil
	}
	result.Started = true
	return result, nil
}

func summaryToContainer(item container.Summary) Container {
	name := ""
	if len(item.Names) > 0 {
		name = strings.TrimPrefix(item.Names[0], "/")
	}
	ports := make([]Port, 0, len(item.Ports))
	for _, p := range item.Ports {
		ports = append(ports, Port{IP: p.IP, Private: p.PrivatePort, Public: p.PublicPort, Type: p.Type})
	}
	sort.Slice(ports, func(i, j int) bool {
		if ports[i].Private == ports[j].Private {
			return ports[i].Public < ports[j].Public
		}
		return ports[i].Private < ports[j].Private
	})
	nets := make([]string, 0)
	var settings map[string]*network.EndpointSettings
	if item.NetworkSettings != nil {
		settings = item.NetworkSettings.Networks
		for name := range settings {
			nets = append(nets, name)
		}
		sort.Strings(nets)
	}
	return Container{
		ID:           item.ID,
		Name:         name,
		Image:        item.Image,
		State:        string(item.State),
		Status:       item.Status,
		HealthStatus: healthFromStatus(item.Status),
		Created:      item.Created,
		Ports:        ports,
		Networks:     nets,
		Addresses:    networkAddresses(settings),
		Labels:       item.Labels,
		Command:      item.Command,
	}
}

func healthFromStatus(status string) string {
	s := strings.ToLower(status)
	switch {
	case strings.Contains(s, "unhealthy"):
		return "unhealthy"
	case strings.Contains(s, "healthy"):
		return "healthy"
	case strings.Contains(s, "health: starting"):
		return "starting"
	default:
		return ""
	}
}

func FormatPorts(ports []Port) []string {
	best := map[string]Port{}
	order := make([]string, 0)
	for _, port := range ports {
		if port.Public == 0 {
			continue
		}
		proto := port.Type
		if proto == "" {
			proto = "tcp"
		}
		key := fmt.Sprintf("%d/%d/%s", port.Public, port.Private, proto)
		current, ok := best[key]
		if !ok {
			order = append(order, key)
			best[key] = port
			continue
		}
		if preferPortIP(port.IP, current.IP) {
			best[key] = port
		}
	}
	out := make([]string, 0, len(order))
	for _, key := range order {
		port := best[key]
		proto := port.Type
		if proto == "" {
			proto = "tcp"
		}
		line := fmt.Sprintf("%d:%d", port.Public, port.Private)
		if port.IP != "" && port.IP != "0.0.0.0" && port.IP != "::" {
			line = port.IP + ":" + line
		}
		if proto != "tcp" {
			line += "/" + proto
		}
		out = append(out, line)
	}
	return out
}

func FormatPortBindings(bindings nat.PortMap) []string {
	if len(bindings) == 0 {
		return nil
	}
	keys := make([]nat.Port, 0, len(bindings))
	for key := range bindings {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return string(keys[i]) < string(keys[j]) })
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		proto := key.Proto()
		if proto == "" {
			proto = "tcp"
		}
		for _, binding := range bindings[key] {
			hostPort := strings.TrimSpace(binding.HostPort)
			if hostPort == "" {
				continue
			}
			line := hostPort + ":" + strconv.Itoa(key.Int())
			if ip := strings.TrimSpace(binding.HostIP); ip != "" && ip != "0.0.0.0" && ip != "::" {
				line = ip + ":" + line
			}
			if proto != "tcp" {
				line += "/" + proto
			}
			out = append(out, line)
		}
	}
	return out
}

func preferPortIP(next, current string) bool {
	rank := func(ip string) int {
		switch ip {
		case "", "0.0.0.0":
			return 0
		case "::":
			return 2
		default:
			return 1
		}
	}
	return rank(next) < rank(current)
}

func FormatMounts(mounts []MountInfo) []string {
	out := make([]string, 0, len(mounts))
	for _, item := range mounts {
		if item.Destination == "" {
			continue
		}
		source := item.Source
		if item.Type == "volume" && item.Name != "" {
			source = item.Name
		}
		if source == "" {
			continue
		}
		line := source + ":" + item.Destination
		if !item.RW {
			line += ":ro"
		}
		out = append(out, line)
	}
	return out
}

func networkAddresses(nets map[string]*network.EndpointSettings) []Address {
	out := make([]Address, 0)
	for name, endpoint := range nets {
		if endpoint == nil || endpoint.IPAddress == "" {
			continue
		}
		out = append(out, Address{Network: name, IP: endpoint.IPAddress})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Network == out[j].Network {
			return out[i].IP < out[j].IP
		}
		return out[i].Network < out[j].Network
	})
	return out
}

type ContainerBrief struct {
	ID       string
	Name     string
	Image    string
	State    string
	Status   string
	Labels   map[string]string
	Networks []string
	Ports    []Port
}

func (s *Service) ListBriefs(ctx context.Context) ([]ContainerBrief, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	items, err := cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return nil, s.wrap(err)
	}
	out := make([]ContainerBrief, 0, len(items))
	for _, item := range items {
		base := summaryToContainer(item)
		labels := map[string]string{}
		for key, value := range item.Labels {
			labels[key] = value
		}
		out = append(out, ContainerBrief{
			ID: base.ID, Name: base.Name, Image: base.Image, State: base.State, Status: base.Status,
			Labels: labels, Networks: base.Networks, Ports: base.Ports,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func portsFromMap(pm nat.PortMap) []Port {
	out := make([]Port, 0)
	for port, bindings := range pm {
		if len(bindings) == 0 {
			out = append(out, Port{Private: uint16(port.Int()), Type: port.Proto()})
			continue
		}
		for _, b := range bindings {
			pub := 0
			fmt.Sscanf(b.HostPort, "%d", &pub)
			out = append(out, Port{IP: b.HostIP, Private: uint16(port.Int()), Public: uint16(pub), Type: port.Proto()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Private < out[j].Private })
	return out
}

func stateRank(state string) int {
	switch state {
	case "running":
		return 0
	case "restarting":
		return 1
	case "paused":
		return 2
	case "created":
		return 3
	default:
		return 4
	}
}

func limitText(s string) string {
	const max = 200_000
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}
