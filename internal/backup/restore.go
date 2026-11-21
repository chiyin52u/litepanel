package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remotecontrol/internal/compose"
	"remotecontrol/internal/databases"
	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/gateway"
)

type RestoreOptions struct {
	Paths   Paths
	Docker  *dockerx.Service
	Compose *compose.Manager
	Archive string
	Report  func(string)
}

func (o RestoreOptions) report(msg string) {
	if o.Report != nil {
		o.Report(msg)
	}
}

func Restore(ctx context.Context, opts RestoreOptions) error {
	if opts.Docker == nil {
		return fmt.Errorf("Docker 未就绪")
	}
	paths := opts.Paths
	if paths.DataDir == "" {
		paths = DefaultPaths(paths.DataDir)
	}
	manifest, err := readManifest(opts.Archive)
	if err != nil {
		return err
	}
	if manifest.FormatVersion > FormatVersion {
		return fmt.Errorf("备份格式版本 %d 不受支持", manifest.FormatVersion)
	}

	work, err := os.MkdirTemp("", "litepanel-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	opts.report("正在解压备份")
	if err := extractArchive(opts.Archive, work); err != nil {
		return err
	}

	// 1. Networks
	if _, err := os.Stat(filepath.Join(work, "networks.json")); err == nil {
		opts.report("正在恢复网络")
		var nets []NetworkMeta
		if err := readJSONFile(filepath.Join(work, "networks.json"), &nets); err != nil {
			return err
		}
		for _, n := range nets {
			opts.report("网络 " + n.Name)
			if err := ensureNetworkMeta(ctx, opts.Docker, n); err != nil {
				return fmt.Errorf("网络 %s: %w", n.Name, err)
			}
		}
	}
	if err := opts.Docker.EnsureNetwork(ctx, dockerx.PanelNetwork); err != nil {
		return err
	}

	// 2. Gateway files
	if _, err := os.Stat(filepath.Join(work, "www")); err == nil {
		opts.report("正在恢复站点文件")
		if err := os.MkdirAll(paths.WWWDir, 0o755); err != nil {
			return err
		}
		if err := copyTree(filepath.Join(work, "www"), paths.WWWDir); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(work, "openresty")); err == nil {
		opts.report("正在恢复 OpenResty 配置")
		if err := os.MkdirAll(paths.OpenRestyRoot, 0o755); err != nil {
			return err
		}
		if err := copyTree(filepath.Join(work, "openresty"), paths.OpenRestyRoot); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(work, "acme")); err == nil {
		opts.report("正在恢复 ACME 数据")
		dest := paths.ACMEDir()
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return err
		}
		if err := copyTree(filepath.Join(work, "acme"), dest); err != nil {
			return err
		}
	}

	// 3. Recreate OpenResty container
	settingsPath := filepath.Join(work, "openresty-settings.json")
	if _, err := os.Stat(settingsPath); err == nil || fileExists(filepath.Join(paths.OpenRestyRoot, "panel.json")) {
		opts.report("正在重建 OpenResty")
		if err := recreateOpenResty(ctx, opts, paths); err != nil {
			return err
		}
	}

	// 4. Databases
	if _, err := os.Stat(filepath.Join(work, "databases.json")); err == nil {
		var metas []DatabaseMeta
		if err := readJSONFile(filepath.Join(work, "databases.json"), &metas); err != nil {
			return err
		}
		for _, meta := range metas {
			opts.report("正在恢复数据库 " + meta.Name)
			if err := restoreDatabase(ctx, opts, paths, work, meta); err != nil {
				return err
			}
		}
	}

	// 5. Named volumes (before containers so mounts have data)
	if err := restoreVolumes(ctx, opts, work); err != nil {
		return err
	}

	// 6. Bind mounts for containers
	bindsDir := filepath.Join(work, "binds")
	if st, err := os.Stat(bindsDir); err == nil && st.IsDir() {
		opts.report("正在恢复容器挂载目录")
	}

	// 7. Containers
	if _, err := os.Stat(filepath.Join(work, "containers.json")); err == nil {
		var specs []ContainerSpec
		if err := readJSONFile(filepath.Join(work, "containers.json"), &specs); err != nil {
			return err
		}
		for _, spec := range specs {
			opts.report("正在恢复容器 " + spec.Name)
			if err := restoreContainer(ctx, opts, work, spec); err != nil {
				return err
			}
		}
	}

	// 8. Compose
	if _, err := os.Stat(filepath.Join(work, "compose")); err == nil {
		opts.report("正在恢复 Compose 项目")
		entries, err := os.ReadDir(filepath.Join(work, "compose"))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			src := filepath.Join(work, "compose", name)
			dest := filepath.Join(paths.ComposeRoot(), name)
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			if err := copyTree(src, dest); err != nil {
				return err
			}
			if opts.Compose != nil {
				opts.report("正在启动 Compose " + name)
				if err := opts.Compose.RunStream(ctx, name, "up", opts.Report); err != nil {
					if composeNameConflict(err) {
						// 独立容器恢复阶段可能已建好同名容器（例如从容器页导出的编排）
						opts.report("Compose " + name + " 同名容器已存在，已跳过启动（编排文件已恢复）")
						continue
					}
					return fmt.Errorf("Compose %s 启动失败: %w", name, err)
				}
			}
		}
	}

	// 9. Gateway reload（配置已落盘且容器在跑时尽量重载）
	if err := reloadGatewayBestEffort(ctx, opts); err != nil {
		opts.report("网关重载跳过: " + err.Error())
	}

	opts.report("恢复完成")
	return nil
}

func restoreVolumes(ctx context.Context, opts RestoreOptions, work string) error {
	srcRoot := filepath.Join(work, "volumes")
	st, err := os.Stat(srcRoot)
	if err != nil || !st.IsDir() {
		return nil
	}
	metas := []VolumeMeta{}
	_ = readJSONFile(filepath.Join(work, "volumes.json"), &metas)
	byName := map[string]VolumeMeta{}
	for _, m := range metas {
		byName[m.Name] = m
	}
	entries, err := os.ReadDir(srcRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		driver := "local"
		if m, ok := byName[name]; ok && m.Driver != "" {
			driver = m.Driver
		}
		opts.report("正在恢复命名卷 " + name)
		if err := opts.Docker.CreateVolume(ctx, name, driver); err != nil {
			msg := err.Error()
			if !strings.Contains(msg, "already") && !strings.Contains(msg, "exists") && !strings.Contains(msg, "已存在") {
				return fmt.Errorf("创建卷 %s: %w", name, err)
			}
		}
		detail, err := opts.Docker.InspectVolume(ctx, name)
		if err != nil {
			return fmt.Errorf("检查卷 %s: %w", name, err)
		}
		mp := strings.TrimSpace(detail.Mountpoint)
		if mp == "" {
			return fmt.Errorf("卷 %s 没有挂载点", name)
		}
		src := filepath.Join(srcRoot, name)
		if err := os.MkdirAll(mp, 0o755); err != nil {
			return err
		}
		if err := copyTree(src, mp); err != nil {
			return fmt.Errorf("恢复卷 %s: %w", name, err)
		}
	}
	return nil
}

func reloadGatewayBestEffort(ctx context.Context, opts RestoreOptions) error {
	if opts.Docker == nil {
		return nil
	}
	name := gatewayContainerName()
	detail, err := opts.Docker.InspectContainer(ctx, name)
	if err != nil {
		return nil
	}
	if detail.State != "running" {
		return nil
	}
	opts.report("正在重载网关")
	testCmd := "if command -v openresty >/dev/null 2>&1; then openresty -t" +
		"; elif [ -x /usr/local/openresty/bin/openresty ]; then /usr/local/openresty/bin/openresty -t" +
		"; else nginx -t; fi"
	res, err := opts.Docker.Exec(ctx, name, testCmd, false)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Output)
		if msg == "" {
			msg = "OpenResty 配置检查失败"
		}
		return fmt.Errorf("%s", msg)
	}
	reloadCmd := "if command -v openresty >/dev/null 2>&1; then openresty -s reload" +
		"; elif [ -x /usr/local/openresty/bin/openresty ]; then /usr/local/openresty/bin/openresty -s reload" +
		"; else nginx -s reload; fi"
	res, err = opts.Docker.Exec(ctx, name, reloadCmd, false)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Output)
		if msg == "" {
			msg = "OpenResty 重载失败"
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func composeNameConflict(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "already in use") ||
		strings.Contains(msg, "Conflict") ||
		strings.Contains(msg, "已在使用")
}

func ensureNetworkMeta(ctx context.Context, dk *dockerx.Service, n NetworkMeta) error {
	items, err := dk.ListNetworks(ctx)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.Name != n.Name {
			continue
		}
		wantSubnet := strings.TrimSpace(n.Subnet)
		haveSubnet := strings.TrimSpace(item.Subnet)
		if wantSubnet != "" && haveSubnet != "" && wantSubnet != haveSubnet {
			return fmt.Errorf("网络 %s 已存在但网段不同（现有 %s，备份 %s）", n.Name, haveSubnet, wantSubnet)
		}
		return nil
	}
	driver := n.Driver
	if driver == "" {
		driver = "bridge"
	}
	_, err = dk.CreateNetwork(ctx, dockerx.NetworkSpec{
		Name: n.Name, Driver: driver, Subnet: n.Subnet, Gateway: n.Gateway,
	})
	if err != nil && (strings.Contains(err.Error(), "already") || strings.Contains(err.Error(), "exists")) {
		return nil
	}
	return err
}

func recreateOpenResty(ctx context.Context, opts RestoreOptions, paths Paths) error {
	name := gatewayContainerName()
	settings, err := gateway.LoadSettings(paths.OpenRestyRoot)
	if err != nil {
		settings = gateway.DefaultSettings()
	}
	if err := gateway.EnsureLayout(paths.OpenRestyRoot, paths.WWWDir); err != nil {
		return err
	}
	conf, err := gateway.PrepareConf(paths.OpenRestyRoot, settings)
	if err != nil {
		return err
	}
	_ = gateway.SaveSettings(paths.OpenRestyRoot, settings)

	state, err := opts.Docker.OpenRestyState(ctx, name)
	if err != nil {
		return err
	}
	if state.Installed {
		opts.report("正在移除旧 OpenResty 容器")
		_ = opts.Docker.RemoveContainer(ctx, name, true)
	}
	ok, err := opts.Docker.HasImage(ctx, settings.Image)
	if err != nil {
		return err
	}
	if !ok {
		opts.report("正在拉取镜像 " + settings.Image)
		if err := opts.Docker.Pull(ctx, settings.Image, opts.Report); err != nil {
			return err
		}
	}
	publish, err := settings.ResolvedPublishPorts()
	if err != nil {
		return err
	}
	if err := opts.Docker.CreateOpenResty(ctx, dockerx.OpenRestySpec{
		Name: name, Image: settings.Image, Restart: settings.Restart,
		NetworkMode: settings.NetworkMode, Binds: gateway.Binds(paths.OpenRestyRoot, paths.WWWDir, conf),
		PublishPorts: publish,
	}); err != nil {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return opts.Docker.WaitRunning(waitCtx, name, 20*time.Second)
}

func restoreDatabase(ctx context.Context, opts RestoreOptions, _ Paths, work string, meta DatabaseMeta) error {
	engine, ok := databases.Find(meta.Engine)
	if !ok {
		return fmt.Errorf("未知数据库类型 %s", meta.Engine)
	}
	dataPath := meta.DataPath
	if dataPath == "" {
		var err error
		dataPath, err = databases.DataPath(meta.Engine, meta.Name)
		if err != nil {
			return err
		}
	}
	skipData := meta.SkipData || meta.Engine == "redis"
	src := filepath.Join(work, "databases", meta.Engine, meta.Name)
	if !skipData {
		if _, err := os.Stat(src); err != nil {
			return fmt.Errorf("备份中缺少数据库 %s 数据", meta.Name)
		}
	}
	// stop/remove existing
	if _, err := opts.Docker.InspectContainer(ctx, meta.Name); err == nil {
		opts.report("正在替换已有数据库容器 " + meta.Name)
		_ = opts.Docker.ContainerAction(ctx, meta.Name, "stop")
		_ = opts.Docker.RemoveContainer(ctx, meta.Name, true)
	}
	parent := filepath.Dir(dataPath)
	if skipData {
		opts.report("Redis " + meta.Name + " 使用空数据目录")
		_ = os.RemoveAll(parent)
		if err := os.MkdirAll(dataPath, 0o777); err != nil {
			return err
		}
	} else {
		_ = os.RemoveAll(parent)
		if err := os.MkdirAll(parent, 0o777); err != nil {
			return err
		}
		if err := copyTree(src, parent); err != nil {
			return err
		}
	}
	image := meta.Image
	if image == "" {
		return fmt.Errorf("数据库 %s 缺少镜像", meta.Name)
	}
	okImg, err := opts.Docker.HasImage(ctx, image)
	if err != nil {
		return err
	}
	if !okImg {
		opts.report("正在拉取镜像 " + image)
		if err := opts.Docker.Pull(ctx, image, opts.Report); err != nil {
			return err
		}
	}
	port := meta.HostPort
	if port == 0 {
		port = engine.Port
	}
	var ports []string
	switch meta.PublishMode {
	case "off":
		ports = nil
	case "local":
		ports = []string{fmt.Sprintf("127.0.0.1:%d:%d", port, engine.Port)}
	default:
		ports = []string{fmt.Sprintf("%d:%d", port, engine.Port)}
	}
	restart := meta.Restart
	if restart == "" {
		restart = "unless-stopped"
	}
	env := dockerx.EnsureTimezone(engineEnvRestore(meta))
	if tz := strings.TrimSpace(meta.Timezone); tz != "" {
		env = setEnvValue(env, "TZ", tz)
	}
	cmd := databaseRestoreCommand(meta)
	spec := dockerx.CreateSpec{
		Name: meta.Name, Image: image,
		Ports:   ports,
		Env:     env,
		Volumes: []string{dataPath + ":" + engine.DataPath},
		Restart: restart, Command: cmd, Network: databases.Network, Start: true,
		MemoryMB: meta.MemoryMB, CPUMillis: meta.CPUMillis,
		Labels: map[string]string{
			"litepanel.role":   "database",
			"litepanel.engine": meta.Engine,
			"litepanel.port":   fmt.Sprintf("%d", engine.Port),
		},
	}
	result, err := opts.Docker.CreateContainer(ctx, spec)
	if err != nil {
		return err
	}
	if !result.Started {
		if result.Warning != "" {
			return fmt.Errorf("%s", result.Warning)
		}
		return fmt.Errorf("数据库容器没有启动")
	}
	return nil
}

func databaseRestoreCommand(meta DatabaseMeta) string {
	switch meta.Engine {
	case "mysql", "mariadb":
		parts := make([]string, 0, 4)
		if meta.Charset != "" {
			parts = append(parts, "--character-set-server="+meta.Charset)
		}
		if meta.MaxConnections > 0 {
			parts = append(parts, fmt.Sprintf("--max-connections=%d", meta.MaxConnections))
		}
		return strings.Join(parts, " ")
	case "postgres":
		tz := strings.TrimSpace(meta.Timezone)
		if tz == "" {
			tz = dockerx.DefaultTimezone
		}
		cmd := "postgres -c timezone=" + tz
		if meta.MaxConnections > 0 {
			cmd += fmt.Sprintf(" -c max_connections=%d", meta.MaxConnections)
		}
		return cmd
	case "redis":
		parts := []string{"redis-server"}
		appendonly := "yes"
		if meta.Appendonly != nil && !*meta.Appendonly {
			appendonly = "no"
		}
		parts = append(parts, "--appendonly", appendonly)
		if meta.Password != "" {
			parts = append(parts, "--requirepass", meta.Password)
		}
		if meta.Maxmemory != "" {
			parts = append(parts, "--maxmemory", meta.Maxmemory)
		}
		if meta.MaxmemoryPolicy != "" {
			parts = append(parts, "--maxmemory-policy", meta.MaxmemoryPolicy)
		}
		return strings.Join(parts, " ")
	default:
		return ""
	}
}

func setEnvValue(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	found := false
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			out = append(out, prefix+value)
			found = true
			continue
		}
		out = append(out, item)
	}
	if !found {
		out = append(out, prefix+value)
	}
	return out
}

func engineEnvRestore(meta DatabaseMeta) []string {
	switch meta.Engine {
	case "mysql", "mariadb":
		env := []string{"MYSQL_ROOT_PASSWORD=" + meta.Password}
		if meta.Database != "" {
			env = append(env, "MYSQL_DATABASE="+meta.Database)
		}
		return env
	case "postgres":
		user := meta.User
		if user == "" {
			user = "postgres"
		}
		env := []string{"POSTGRES_PASSWORD=" + meta.Password, "POSTGRES_USER=" + user}
		if meta.Database != "" {
			env = append(env, "POSTGRES_DB="+meta.Database)
		}
		return env
	default:
		return nil
	}
}

func restoreContainer(ctx context.Context, opts RestoreOptions, work string, spec ContainerSpec) error {
	for _, keyLine := range spec.BindKeys {
		parts := strings.SplitN(keyLine, "|", 3)
		if len(parts) < 3 {
			continue
		}
		key, srcPath := parts[0], parts[1]
		src := filepath.Join(work, "binds", key)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		opts.report("恢复挂载 " + srcPath)
		if err := os.MkdirAll(filepath.Dir(srcPath), 0o755); err != nil {
			return err
		}
		info, err := os.Stat(src)
		if err != nil {
			continue
		}
		if info.IsDir() {
			if err := copyTree(src, srcPath); err != nil {
				return err
			}
		} else if info.Mode().IsRegular() {
			if err := copyFile(src, srcPath); err != nil {
				return err
			}
		}
	}
	if _, err := opts.Docker.InspectContainer(ctx, spec.Name); err == nil {
		opts.report("正在替换已有容器 " + spec.Name)
		_ = opts.Docker.ContainerAction(ctx, spec.Name, "stop")
		_ = opts.Docker.RemoveContainer(ctx, spec.Name, true)
	}
	ok, err := opts.Docker.HasImage(ctx, spec.Image)
	if err != nil {
		return err
	}
	if !ok {
		opts.report("正在拉取镜像 " + spec.Image)
		if err := opts.Docker.Pull(ctx, spec.Image, opts.Report); err != nil {
			return err
		}
	}
	create := spec.ToCreate()
	create.Start = true
	primary := create.Network
	result, err := opts.Docker.CreateContainer(ctx, create)
	if err != nil {
		return err
	}
	for _, netName := range spec.Networks {
		netName = strings.TrimSpace(netName)
		if netName == "" || netName == primary || netName == "bridge" || netName == "host" || netName == "none" {
			continue
		}
		if err := opts.Docker.EnsureNetwork(ctx, netName); err != nil {
			return fmt.Errorf("容器 %s 网络 %s: %w", spec.Name, netName, err)
		}
		if err := opts.Docker.ConnectNetwork(ctx, netName, result.ID, ""); err != nil {
			msg := err.Error()
			if strings.Contains(msg, "already") {
				continue
			}
			return fmt.Errorf("容器 %s 接入网络 %s: %w", spec.Name, netName, err)
		}
	}
	if !result.Started {
		msg := result.Warning
		if msg == "" {
			msg = "容器已创建但未能启动"
		}
		opts.report("容器 " + spec.Name + ": " + msg)
		return fmt.Errorf("%s: %s", spec.Name, msg)
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
