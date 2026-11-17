package dockerx

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/go-connections/nat"
)

type DatabaseEdit struct {
	Image           string
	Kind            string
	PrivatePort     int
	HostPort        int
	PublishMode     string // all | local | off
	Password        string
	OldPassword     string
	Restart         string
	MemoryMB        int64
	CPUMillis       int64
	Start           *bool
	Timezone        string
	MaxConnections  int
	Charset         string
	Maxmemory       string
	MaxmemoryPolicy string
	Appendonly      *bool
}

type DatabaseRuntime struct {
	Restart         string `json:"restart"`
	MemoryMB        int64  `json:"memoryMB"`
	CPUMillis       int64  `json:"cpuMillis"`
	HostPort        int    `json:"hostPort"`
	PublishMode     string `json:"publishMode"`
	Timezone        string `json:"timezone"`
	MaxConnections  int    `json:"maxConnections"`
	Charset         string `json:"charset"`
	Maxmemory       string `json:"maxmemory"`
	MaxmemoryPolicy string `json:"maxmemoryPolicy"`
	Appendonly      bool   `json:"appendonly"`
	Running         bool   `json:"running"`
}

func (s *Service) DatabaseRuntime(ctx context.Context, id string, privatePort int) (DatabaseRuntime, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return DatabaseRuntime{}, err
	}
	ins, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return DatabaseRuntime{}, s.wrap(err)
	}
	return ReadDatabaseRuntime(ins, privatePort), nil
}

func ReadDatabaseRuntime(ins container.InspectResponse, privatePort int) DatabaseRuntime {
	out := DatabaseRuntime{PublishMode: "off", Restart: "no"}
	if ins.State != nil {
		out.Running = ins.State.Running
	}
	if ins.HostConfig != nil {
		out.Restart = string(ins.HostConfig.RestartPolicy.Name)
		if out.Restart == "" {
			out.Restart = "no"
		}
		if ins.HostConfig.Memory > 0 {
			out.MemoryMB = ins.HostConfig.Memory / (1024 * 1024)
		}
		if ins.HostConfig.NanoCPUs > 0 {
			out.CPUMillis = ins.HostConfig.NanoCPUs / 1e6
		}
		if binding, ok := tcpBinding(ins.HostConfig.PortBindings, privatePort); ok {
			out.HostPort = binding.port
			if binding.hostIP == "127.0.0.1" {
				out.PublishMode = "local"
			} else {
				out.PublishMode = "all"
			}
		}
	}
	if out.HostPort == 0 {
		if port := publishedTCP(ins, privatePort); port > 0 {
			out.HostPort = port
			out.PublishMode = "all"
		}
	}
	env := []string{}
	cmd := []string{}
	if ins.Config != nil {
		env = ins.Config.Env
		cmd = append([]string{}, ins.Config.Cmd...)
	}
	out.Timezone = envValue(env, "TZ")
	out.MaxConnections = flagInt(cmd, "--max-connections", "max_connections")
	out.Charset = flagValue(cmd, "--character-set-server")
	out.Maxmemory = flagValue(cmd, "--maxmemory")
	out.MaxmemoryPolicy = flagValue(cmd, "--maxmemory-policy")
	if v := flagValue(cmd, "--appendonly"); v != "" {
		out.Appendonly = v == "yes" || v == "true" || v == "1"
	} else if hasFlag(cmd, "--appendonly") {
		out.Appendonly = true
	}
	if out.Charset == "" && containsArg(cmd, "utf8mb4") {
		out.Charset = "utf8mb4"
	}
	return out
}

func (s *Service) RecreateDatabase(ctx context.Context, id string, edit DatabaseEdit, report func(string)) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	ins, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return s.wrap(err)
	}
	runtime := ReadDatabaseRuntime(ins, edit.PrivatePort)
	currentImage := ""
	if ins.Config != nil {
		currentImage = ins.Config.Image
	}
	if edit.Image == "" {
		edit.Image = currentImage
	}
	if edit.PublishMode == "" {
		edit.PublishMode = runtime.PublishMode
	}
	if edit.PublishMode != "off" && edit.HostPort == 0 {
		edit.HostPort = runtime.HostPort
	}
	if edit.Restart == "" {
		edit.Restart = runtime.Restart
	}
	changePassword := edit.Password != "" && edit.Password != edit.OldPassword
	configChanged := databaseEditChanged(edit, runtime, currentImage, changePassword)
	startChanged := edit.Start != nil && *edit.Start != runtime.Running
	if !configChanged && !startChanged {
		if report != nil {
			report("没有需要保存的变更")
		}
		return nil
	}
	if !configChanged && startChanged {
		if *edit.Start {
			if report != nil {
				report("正在启动数据库")
			}
			return s.ContainerAction(ctx, id, "start")
		}
		if report != nil {
			report("正在停止数据库")
		}
		return s.ContainerAction(ctx, id, "stop")
	}
	ok, err := s.HasImage(ctx, edit.Image)
	if err != nil {
		return err
	}
	if !ok {
		if report != nil {
			report("正在拉取镜像")
		}
		if err := s.Pull(ctx, edit.Image, report); err != nil {
			return err
		}
	}
	spec, err := planRecreate(ins, edit.Image)
	if err != nil {
		return err
	}
	if changePassword {
		applyDatabaseSecret(&spec, edit.Kind, edit.Password)
	}
	applyDatabaseResources(&spec, edit)
	applyDatabasePublish(&spec, edit)
	applyDatabaseTuning(&spec, edit)
	if edit.Start != nil {
		spec.running = *edit.Start
	}
	if report != nil {
		report("正在按新配置重建，数据目录保持不变")
	}
	if err := s.swapContainer(ctx, cli, ins, spec); err != nil {
		return err
	}
	if !changePassword || edit.Kind == "redis" {
		if report != nil {
			report("数据库配置已保存")
		}
		return nil
	}
	if edit.OldPassword == "" {
		if report != nil {
			report("未能读取原来的密码，只更新了容器配置")
		}
		return nil
	}
	if report != nil {
		report("正在更新数据库内部密码")
	}
	name := spec.name
	started := false
	if !spec.running {
		if err := cli.ContainerStart(ctx, name, container.StartOptions{}); err != nil {
			return fmt.Errorf("容器已重建，但未能启动以更新密码")
		}
		started = true
	}
	err = s.alterDatabasePassword(ctx, name, edit.Kind, edit.OldPassword, edit.Password)
	if started {
		_ = cli.ContainerStop(ctx, name, container.StopOptions{})
	}
	if err != nil {
		return fmt.Errorf("容器已重建，数据目录中的密码没有改成功")
	}
	if report != nil {
		report("数据库配置已保存")
	}
	return nil
}

func databaseEditChanged(edit DatabaseEdit, runtime DatabaseRuntime, currentImage string, changePassword bool) bool {
	if edit.Image != currentImage || changePassword {
		return true
	}
	if edit.Restart != runtime.Restart {
		return true
	}
	if edit.MemoryMB != runtime.MemoryMB || edit.CPUMillis != runtime.CPUMillis {
		return true
	}
	if edit.PublishMode != runtime.PublishMode {
		return true
	}
	if edit.PublishMode != "off" && edit.HostPort != runtime.HostPort {
		return true
	}
	if edit.Timezone != runtime.Timezone {
		return true
	}
	if edit.MaxConnections != runtime.MaxConnections {
		return true
	}
	charset := edit.Charset
	if charset == "" {
		charset = runtime.Charset
	}
	if charset != runtime.Charset && !(charset == "" && runtime.Charset == "") {
		if !(charset == "utf8mb4" && (runtime.Charset == "" || runtime.Charset == "utf8mb4")) {
			return true
		}
	}
	if edit.Maxmemory != runtime.Maxmemory || edit.MaxmemoryPolicy != runtime.MaxmemoryPolicy {
		return true
	}
	if edit.Appendonly != nil && *edit.Appendonly != runtime.Appendonly {
		return true
	}
	return false
}

func applyDatabaseResources(spec *recreateSpec, edit DatabaseEdit) {
	if spec.host == nil {
		return
	}
	if edit.Restart != "" {
		if policy, err := ParseRestartPolicy(edit.Restart); err == nil {
			spec.host.RestartPolicy = policy
		} else {
			spec.host.RestartPolicy = container.RestartPolicy{Name: container.RestartPolicyMode(edit.Restart)}
		}
	}
	if edit.MemoryMB > 0 {
		spec.host.Memory = edit.MemoryMB * 1024 * 1024
	} else {
		spec.host.Memory = 0
	}
	if edit.CPUMillis > 0 {
		spec.host.NanoCPUs = edit.CPUMillis * 1e6
	} else {
		spec.host.NanoCPUs = 0
	}
}

func applyDatabasePublish(spec *recreateSpec, edit DatabaseEdit) {
	if edit.PrivatePort <= 0 {
		return
	}
	if edit.PublishMode == "off" {
		unpublishDatabasePort(spec, edit.PrivatePort)
		return
	}
	hostIP := ""
	if edit.PublishMode == "local" {
		hostIP = "127.0.0.1"
	}
	_ = publishDatabasePort(spec, edit.PrivatePort, edit.HostPort, hostIP)
}

func applyDatabaseTuning(spec *recreateSpec, edit DatabaseEdit) {
	if spec.cfg == nil {
		return
	}
	tz := strings.TrimSpace(edit.Timezone)
	if tz == "" {
		tz = DefaultTimezone
	}
	spec.cfg.Env = replaceEnv(spec.cfg.Env, "TZ", tz)
	switch edit.Kind {
	case "mysql", "mariadb":
		charset := edit.Charset
		if charset == "" {
			charset = "utf8mb4"
		}
		cmd := ensureArgCmd(spec.cfg.Cmd)
		cmd = setFlag(cmd, "--character-set-server", charset)
		cmd = setFlag(cmd, "--collation-server", collationFor(charset))
		if edit.MaxConnections > 0 {
			cmd = setFlag(cmd, "--max-connections", strconv.Itoa(edit.MaxConnections))
		} else {
			cmd = removeFlag(cmd, "--max-connections")
		}
		spec.cfg.Cmd = cmd
	case "postgres":
		cmd := []string{"postgres"}
		if edit.MaxConnections > 0 {
			cmd = append(cmd, "-c", "max_connections="+strconv.Itoa(edit.MaxConnections))
		}
		cmd = append(cmd, "-c", "timezone="+tz)
		spec.cfg.Cmd = cmd
	case "redis":
		pass := flagValue(spec.cfg.Cmd, "--requirepass")
		if pass == "" {
			pass = edit.Password
		}
		cmd := []string{"redis-server"}
		appendonly := true
		if edit.Appendonly != nil {
			appendonly = *edit.Appendonly
		} else if v := flagValue(spec.cfg.Cmd, "--appendonly"); v == "no" || v == "false" {
			appendonly = false
		}
		if appendonly {
			cmd = append(cmd, "--appendonly", "yes")
		} else {
			cmd = append(cmd, "--appendonly", "no")
		}
		if pass != "" {
			cmd = append(cmd, "--requirepass", pass)
		}
		if edit.Maxmemory != "" {
			cmd = append(cmd, "--maxmemory", edit.Maxmemory)
		}
		if edit.MaxmemoryPolicy != "" {
			cmd = append(cmd, "--maxmemory-policy", edit.MaxmemoryPolicy)
		}
		spec.cfg.Cmd = cmd
	}
}

func collationFor(charset string) string {
	if charset == "utf8" {
		return "utf8_general_ci"
	}
	return "utf8mb4_unicode_ci"
}

func applyDatabaseSecret(spec *recreateSpec, kind, password string) {
	if spec.cfg == nil {
		return
	}
	switch kind {
	case "mysql", "mariadb":
		spec.cfg.Env = replaceEnv(spec.cfg.Env, "MYSQL_ROOT_PASSWORD", password)
	case "postgres":
		spec.cfg.Env = replaceEnv(spec.cfg.Env, "POSTGRES_PASSWORD", password)
	case "redis":
		cmd := append([]string{}, spec.cfg.Cmd...)
		if len(cmd) == 0 || cmd[0] != "redis-server" {
			cmd = []string{"redis-server", "--appendonly", "yes"}
		}
		spec.cfg.Cmd = replaceFlag(cmd, "--requirepass", password)
	}
}

func publishDatabasePort(spec *recreateSpec, privatePort, hostPort int, hostIP string) error {
	port, err := nat.NewPort("tcp", strconv.Itoa(privatePort))
	if err != nil {
		return fmt.Errorf("端口不合法")
	}
	next := nat.PortMap{}
	if spec.host.PortBindings != nil {
		for key, bindings := range spec.host.PortBindings {
			if key.Proto() == "tcp" && key.Int() == privatePort {
				continue
			}
			copied := append([]nat.PortBinding{}, bindings...)
			next[key] = copied
		}
	}
	next[port] = []nat.PortBinding{{HostIP: hostIP, HostPort: strconv.Itoa(hostPort)}}
	spec.host.PortBindings = next
	if spec.cfg.ExposedPorts == nil {
		spec.cfg.ExposedPorts = nat.PortSet{}
	} else {
		exposed := nat.PortSet{}
		for key := range spec.cfg.ExposedPorts {
			exposed[key] = struct{}{}
		}
		spec.cfg.ExposedPorts = exposed
	}
	spec.cfg.ExposedPorts[port] = struct{}{}
	return nil
}

func unpublishDatabasePort(spec *recreateSpec, privatePort int) {
	if spec.host != nil && spec.host.PortBindings != nil {
		next := nat.PortMap{}
		for key, bindings := range spec.host.PortBindings {
			if key.Proto() == "tcp" && key.Int() == privatePort {
				continue
			}
			next[key] = append([]nat.PortBinding{}, bindings...)
		}
		spec.host.PortBindings = next
	}
	if spec.cfg != nil && spec.cfg.ExposedPorts != nil {
		next := nat.PortSet{}
		for key := range spec.cfg.ExposedPorts {
			if key.Proto() == "tcp" && key.Int() == privatePort {
				continue
			}
			next[key] = struct{}{}
		}
		spec.cfg.ExposedPorts = next
	}
}

type tcpBind struct {
	hostIP string
	port   int
}

func tcpBinding(bindings nat.PortMap, privatePort int) (tcpBind, bool) {
	for key, items := range bindings {
		if key.Proto() != "tcp" || key.Int() != privatePort {
			continue
		}
		for _, item := range items {
			value, err := strconv.Atoi(item.HostPort)
			if err == nil && value > 0 {
				return tcpBind{hostIP: item.HostIP, port: value}, true
			}
		}
	}
	return tcpBind{}, false
}

func publishedTCP(ins container.InspectResponse, privatePort int) int {
	if ins.NetworkSettings == nil {
		return 0
	}
	for port, bindings := range ins.NetworkSettings.Ports {
		if port.Proto() != "tcp" || port.Int() != privatePort {
			continue
		}
		for _, binding := range bindings {
			value, err := strconv.Atoi(binding.HostPort)
			if err == nil && value > 0 {
				return value
			}
		}
	}
	return 0
}

func replaceEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	found := false
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			if !found {
				out = append(out, prefix+value)
				found = true
			}
			continue
		}
		out = append(out, item)
	}
	if !found {
		out = append(out, prefix+value)
	}
	return out
}

func removeEnv(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env))
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func replaceFlag(cmd []string, flag, value string) []string {
	out := append([]string{}, cmd...)
	for i, item := range out {
		if item == flag && i+1 < len(out) {
			out[i+1] = value
			return out
		}
		if strings.HasPrefix(item, flag+"=") {
			out[i] = flag + "=" + value
			return out
		}
	}
	return append(out, flag, value)
}

func setFlag(cmd []string, flag, value string) []string {
	return replaceFlag(cmd, flag, value)
}

func removeFlag(cmd []string, flag string) []string {
	out := make([]string, 0, len(cmd))
	for i := 0; i < len(cmd); i++ {
		item := cmd[i]
		if item == flag {
			if i+1 < len(cmd) && !strings.HasPrefix(cmd[i+1], "-") {
				i++
			}
			continue
		}
		if strings.HasPrefix(item, flag+"=") {
			continue
		}
		out = append(out, item)
	}
	return out
}

func flagValue(cmd []string, flag string) string {
	for i, item := range cmd {
		if item == flag && i+1 < len(cmd) {
			return cmd[i+1]
		}
		if strings.HasPrefix(item, flag+"=") {
			return strings.TrimPrefix(item, flag+"=")
		}
	}
	return ""
}

func flagInt(cmd []string, flags ...string) int {
	for _, flag := range flags {
		raw := flagValue(cmd, flag)
		if raw == "" {
			// postgres style -c max_connections=N
			for i, item := range cmd {
				if item == "-c" && i+1 < len(cmd) && strings.HasPrefix(cmd[i+1], flag+"=") {
					raw = strings.TrimPrefix(cmd[i+1], flag+"=")
					break
				}
			}
		}
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err == nil {
			return n
		}
	}
	return 0
}

func hasFlag(cmd []string, flag string) bool {
	for _, item := range cmd {
		if item == flag || strings.HasPrefix(item, flag+"=") {
			return true
		}
	}
	return false
}

func containsArg(cmd []string, part string) bool {
	for _, item := range cmd {
		if strings.Contains(item, part) {
			return true
		}
	}
	return false
}

func ensureArgCmd(cmd []string) []string {
	if len(cmd) == 0 {
		return nil
	}
	return append([]string{}, cmd...)
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			return strings.TrimPrefix(item, prefix)
		}
	}
	return ""
}

func (s *Service) alterDatabasePassword(ctx context.Context, name, kind, oldPassword, newPassword string) error {
	sql := ""
	cmd := ""
	switch kind {
	case "mysql", "mariadb":
		sql = "ALTER USER 'root'@'%' IDENTIFIED BY '" + newPassword + "'; ALTER USER 'root'@'localhost' IDENTIFIED BY '" + newPassword + "';"
		cmd = "mysql --user=root --password=" + oldPassword + " --execute=" + strconv.Quote(sql)
	case "postgres":
		sql = "ALTER USER postgres WITH PASSWORD '" + newPassword + "'"
		cmd = "psql -U postgres -v ON_ERROR_STOP=1 -c " + strconv.Quote(sql)
	default:
		return nil
	}
	deadline := time.Now().Add(40 * time.Second)
	var last error
	for {
		result, err := s.Exec(ctx, name, cmd, false)
		if err == nil && result.ExitCode == 0 {
			return nil
		}
		if err != nil {
			last = err
		} else {
			last = fmt.Errorf("数据库暂时不能接受连接")
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return last
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
