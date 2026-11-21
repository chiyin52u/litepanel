package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"remotecontrol/internal/databases"
	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/gateway"
	"remotecontrol/internal/version"
)

type CreateOptions struct {
	Paths          Paths
	Docker         *dockerx.Service
	IncludeGateway bool
	IncludeDB      bool
	IncludeCT      bool
	IncludeNet     bool
	IncludeCompose bool
	IncludeVol     bool
	Report         func(string)
}

func (o CreateOptions) report(msg string) {
	if o.Report != nil {
		o.Report(msg)
	}
}

func Create(ctx context.Context, opts CreateOptions) (Info, error) {
	if opts.Docker == nil {
		return Info{}, fmt.Errorf("Docker 未就绪")
	}
	paths := opts.Paths
	if paths.BackupsDir == "" {
		paths = DefaultPaths(paths.DataDir)
	}
	if err := paths.EnsureBackups(); err != nil {
		return Info{}, err
	}

	id := time.Now().Format("20060102-150405")
	tmp := filepath.Join(paths.BackupsDir, "."+id+".part.tar.gz")
	final := paths.ArchivePath(id)
	_ = os.Remove(tmp)

	f, err := os.Create(tmp)
	if err != nil {
		return Info{}, err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	cleanup := func() {
		tw.Close()
		gz.Close()
		f.Close()
		_ = os.Remove(tmp)
	}

	inc := Includes{}
	notes := []string{}
	host, _ := os.Hostname()

	if opts.IncludeNet {
		opts.report("正在备份网络")
		nets, err := collectNetworks(ctx, opts.Docker)
		if err != nil {
			cleanup()
			return Info{}, err
		}
		if err := writeJSON(tw, "networks.json", nets); err != nil {
			cleanup()
			return Info{}, err
		}
		for _, n := range nets {
			inc.Networks = append(inc.Networks, n.Name)
		}
	}

	if opts.IncludeGateway {
		opts.report("正在备份网关与站点文件")
		if err := addDir(tw, "www", paths.WWWDir, nil); err != nil {
			cleanup()
			return Info{}, err
		}
		if err := addDir(tw, "openresty", paths.OpenRestyRoot, skipOpenRestyLogs); err != nil {
			cleanup()
			return Info{}, err
		}
		inc.Gateway = true
		inc.OpenResty = true
		if settings, err := gateway.LoadSettings(paths.OpenRestyRoot); err == nil {
			if err := writeJSON(tw, "openresty-settings.json", settings); err != nil {
				cleanup()
				return Info{}, err
			}
		}
		acme := paths.ACMEDir()
		if st, err := os.Stat(acme); err == nil && st.IsDir() {
			opts.report("正在备份 ACME 证书")
			if err := addDir(tw, "acme", acme, skipACMERuntime); err != nil {
				cleanup()
				return Info{}, err
			}
			inc.ACME = true
		}
	}

	if opts.IncludeDB {
		dbs, stopped, err := collectAndPackDatabases(ctx, tw, opts)
		if err != nil {
			for _, name := range stopped {
				_ = opts.Docker.ContainerAction(context.Background(), name, "start")
			}
			cleanup()
			return Info{}, err
		}
		for _, name := range stopped {
			opts.report("正在启动数据库 " + name)
			if err := opts.Docker.ContainerAction(ctx, name, "start"); err != nil {
				notes = append(notes, "数据库 "+name+" 启动失败: "+err.Error())
			}
		}
		inc.Databases = dbs
	}

	if opts.IncludeCompose {
		opts.report("正在备份 Compose 项目")
		projects, err := packCompose(tw, paths.ComposeRoot())
		if err != nil {
			cleanup()
			return Info{}, err
		}
		inc.Compose = projects
	}

	packedVolumes := map[string]bool{}
	if opts.IncludeVol {
		opts.report("正在备份命名卷")
		vols, packed, err := packVolumes(ctx, tw, opts)
		if err != nil {
			cleanup()
			return Info{}, err
		}
		inc.Volumes = vols
		packedVolumes = packed
	}

	if opts.IncludeCT {
		opts.report("正在备份独立容器")
		names, err := packContainers(ctx, tw, opts, packedVolumes)
		if err != nil {
			cleanup()
			return Info{}, err
		}
		inc.Containers = names
	}

	manifest := Manifest{
		FormatVersion: FormatVersion,
		ID:            id,
		CreatedAt:     time.Now().UTC(),
		PanelVersion:  version.Version,
		Hostname:      host,
		Includes:      inc,
		Notes:         notes,
	}
	if err := writeJSON(tw, "manifest.json", manifest); err != nil {
		cleanup()
		return Info{}, err
	}

	if err := tw.Close(); err != nil {
		cleanup()
		return Info{}, err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return Info{}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return Info{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return Info{}, err
	}
	info, err := os.Stat(final)
	if err != nil {
		return Info{}, err
	}
	manifest.SizeBytes = info.Size()
	opts.report("备份完成")
	return Info{
		ID: id, Name: id + ".tar.gz", Path: final,
		SizeBytes: info.Size(), CreatedAt: manifest.CreatedAt, Manifest: manifest,
	}, nil
}

func collectNetworks(ctx context.Context, dk *dockerx.Service) ([]NetworkMeta, error) {
	items, err := dk.ListNetworks(ctx)
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{
		"bridge": true, "host": true, "none": true, "ingress": true,
	}
	out := make([]NetworkMeta, 0)
	for _, item := range items {
		if skip[item.Name] || strings.HasPrefix(item.Name, "docker_gwbridge") {
			continue
		}
		out = append(out, NetworkMeta{
			Name: item.Name, Driver: item.Driver, Subnet: item.Subnet, Gateway: item.Gateway,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func collectAndPackDatabases(ctx context.Context, tw *tar.Writer, opts CreateOptions) (names []string, stopped []string, err error) {
	items, err := opts.Docker.ListContainers(ctx)
	if err != nil {
		return nil, nil, err
	}
	metas := make([]DatabaseMeta, 0)
	for _, item := range items {
		engine, ok := databases.EngineOf(item.Labels, item.Image)
		if !ok {
			continue
		}
		// Redis：备份容器配置，不打包数据；其它库仍要求面板托管
		if engine.ID != "redis" && !databases.Managed(item.Labels) {
			continue
		}
		opts.report("正在备份数据库 " + item.Name)
		detail, err := opts.Docker.InspectContainer(ctx, item.ID)
		if err != nil {
			return nil, stopped, err
		}
		dataPath, err := databases.DataPath(engine.ID, item.Name)
		if err != nil {
			return nil, stopped, err
		}
		hostPort := 0
		publishMode := "all"
		timezone := ""
		maxConn := 0
		charset := ""
		maxmemory := ""
		maxmemoryPolicy := ""
		var appendonly *bool
		if runtime, err := opts.Docker.DatabaseRuntime(ctx, item.ID, engine.Port); err == nil {
			hostPort = runtime.HostPort
			if runtime.PublishMode != "" {
				publishMode = runtime.PublishMode
			}
			timezone = runtime.Timezone
			maxConn = runtime.MaxConnections
			charset = runtime.Charset
			maxmemory = runtime.Maxmemory
			maxmemoryPolicy = runtime.MaxmemoryPolicy
			if engine.ID == "redis" {
				v := runtime.Appendonly
				appendonly = &v
			}
		}
		skipData := engine.ID == "redis"
		if !skipData {
			wasRunning := strings.EqualFold(detail.State, "running")
			if wasRunning {
				opts.report("正在停止数据库 " + item.Name + " 以便一致拷贝")
				if err := opts.Docker.ContainerAction(ctx, item.ID, "stop"); err != nil {
					return nil, stopped, fmt.Errorf("停止数据库 %s: %w", item.Name, err)
				}
				stopped = append(stopped, item.Name)
			}
			archiveName := "databases/" + engine.ID + "/" + item.Name
			if err := addDir(tw, archiveName, filepath.Dir(dataPath), nil); err != nil {
				return nil, stopped, err
			}
		} else {
			opts.report("Redis " + item.Name + " 只备份配置，跳过数据目录")
		}
		user, database := databases.Account(engine.ID, detail.Env)
		restart := detail.RestartPolicy
		if restart == "" {
			restart = "unless-stopped"
		}
		metas = append(metas, DatabaseMeta{
			Name: item.Name, Engine: engine.ID, Image: detail.Image,
			Version:  databases.VersionOf(engine, detail.Image),
			Password: databases.Password(engine.ID, detail.Env, detail.Cmd),
			Database: database, User: user, HostPort: hostPort, PublishMode: publishMode,
			Restart: restart, MemoryMB: detail.MemoryMB, CPUMillis: detail.CPUMillis,
			Timezone: timezone, MaxConnections: maxConn, Charset: charset,
			Maxmemory: maxmemory, MaxmemoryPolicy: maxmemoryPolicy, Appendonly: appendonly,
			SkipData: skipData, DataPath: dataPath, PrivatePort: engine.Port,
		})
		names = append(names, item.Name)
	}
	if err := writeJSON(tw, "databases.json", metas); err != nil {
		return nil, stopped, err
	}
	return names, stopped, nil
}

func packCompose(tw *tar.Writer, root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, writeJSON(tw, "compose.json", []string{})
		}
		return nil, err
	}
	names := make([]string, 0)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		file := filepath.Join(root, name, "docker-compose.yml")
		if _, err := os.Stat(file); err != nil {
			continue
		}
		if err := addDir(tw, "compose/"+name, filepath.Join(root, name), nil); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if err := writeJSON(tw, "compose.json", names); err != nil {
		return nil, err
	}
	return names, nil
}

func packVolumes(ctx context.Context, tw *tar.Writer, opts CreateOptions) ([]string, map[string]bool, error) {
	items, err := opts.Docker.ListVolumes(ctx)
	if err != nil {
		return nil, nil, err
	}
	metas := make([]VolumeMeta, 0)
	packed := map[string]bool{}
	names := make([]string, 0)
	for _, item := range items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		if item.Driver != "" && item.Driver != "local" {
			continue
		}
		mp := strings.TrimSpace(item.Mountpoint)
		if mp == "" {
			continue
		}
		opts.report("正在打包命名卷 " + name)
		if err := addDir(tw, "volumes/"+name, mp, nil); err != nil {
			return nil, nil, err
		}
		metas = append(metas, VolumeMeta{Name: name, Driver: item.Driver})
		packed[name] = true
		names = append(names, name)
	}
	if err := writeJSON(tw, "volumes.json", metas); err != nil {
		return nil, nil, err
	}
	return names, packed, nil
}

func packContainers(ctx context.Context, tw *tar.Writer, opts CreateOptions, packedVolumes map[string]bool) ([]string, error) {
	items, err := opts.Docker.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	specs := make([]ContainerSpec, 0)
	names := make([]string, 0)
	gw := gatewayContainerName()
	for _, item := range items {
		if item.Name == gw {
			continue
		}
		if _, ok := databases.EngineOf(item.Labels, item.Image); ok {
			continue
		}
		if item.Labels["com.docker.compose.project"] != "" {
			continue
		}
		detail, err := opts.Docker.InspectContainer(ctx, item.ID)
		if err != nil {
			return nil, err
		}
		spec := detailToSpec(detail)
		bindKeys := make([]string, 0)
		notes := make([]string, 0)
		for i, m := range detail.Mounts {
			if m.Type == "volume" {
				name := m.Name
				if name == "" {
					name = m.Source
				}
				if name != "" && !packedVolumes[name] {
					notes = append(notes, "命名卷未打包: "+name+" -> "+m.Destination)
				}
				continue
			}
			if m.Type != "bind" || m.Source == "" || m.Destination == "" {
				continue
			}
			if m.Source == "/etc/localtime" || m.Destination == "/etc/localtime" {
				continue
			}
			if !filepath.IsAbs(m.Source) {
				continue
			}
			key := fmt.Sprintf("%s_%d", item.Name, i)
			opts.report("正在打包挂载 " + m.Source)
			if err := addDir(tw, "binds/"+key, m.Source, nil); err != nil {
				return nil, err
			}
			bindKeys = append(bindKeys, key+"|"+m.Source+"|"+m.Destination)
		}
		spec.BindKeys = bindKeys
		spec.VolumeNotes = notes
		specs = append(specs, spec)
		names = append(names, item.Name)
	}
	if err := writeJSON(tw, "containers.json", specs); err != nil {
		return nil, err
	}
	return names, nil
}

func detailToSpec(d dockerx.ContainerDetail) ContainerSpec {
	nets := append([]string{}, d.Networks...)
	mode := d.NetworkMode
	if mode == "" {
		mode = "bridge"
	}
	health := dockerx.HealthEdit{}
	if d.Health.Test != "" {
		health = dockerx.HealthEdit{
			Test: d.Health.Test, IntervalSec: d.Health.IntervalSec, TimeoutSec: d.Health.TimeoutSec,
			Retries: d.Health.Retries, StartPeriodSec: d.Health.StartPeriodSec,
		}
	}
	return ContainerSpec{
		Name: d.Name, Image: d.Image, Ports: append([]string{}, d.PortLines...),
		Env: append([]string{}, d.Env...), Volumes: withoutLocaltime(d.MountLines),
		Restart: d.RestartPolicy, Cmd: append([]string{}, d.Cmd...), EntrypointArgs: append([]string{}, d.Entrypoint...),
		User: d.User, WorkingDir: d.WorkingDir, NetworkMode: mode, Networks: nets,
		Privileged: d.Privileged, MemoryMB: d.MemoryMB, CPUMillis: d.CPUMillis, Health: health,
		Labels: d.Labels,
	}
}

func withoutLocaltime(mounts []string) []string {
	out := make([]string, 0, len(mounts))
	for _, line := range mounts {
		src, rest, ok := strings.Cut(line, ":")
		if ok && (src == "/etc/localtime" || strings.HasPrefix(rest, "/etc/localtime")) {
			continue
		}
		out = append(out, line)
	}
	return out
}

func gatewayContainerName() string {
	if name := strings.TrimSpace(os.Getenv("GATEWAY_CONTAINER")); name != "" {
		return name
	}
	return "openresty"
}
