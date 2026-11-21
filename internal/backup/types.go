package backup

import (
	"strings"
	"time"

	"remotecontrol/internal/dockerx"
)

const FormatVersion = 1

type Manifest struct {
	FormatVersion int       `json:"formatVersion"`
	ID            string    `json:"id"`
	CreatedAt     time.Time `json:"createdAt"`
	PanelVersion  string    `json:"panelVersion"`
	Hostname      string    `json:"hostname,omitempty"`
	SizeBytes     int64     `json:"sizeBytes,omitempty"`
	Includes      Includes  `json:"includes"`
	Notes         []string  `json:"notes,omitempty"`
}

type Includes struct {
	Gateway    bool     `json:"gateway"`
	OpenResty  bool     `json:"openresty"`
	ACME       bool     `json:"acme"`
	Databases  []string `json:"databases"`
	Containers []string `json:"containers"`
	Networks   []string `json:"networks"`
	Compose    []string `json:"compose"`
	Volumes    []string `json:"volumes,omitempty"`
}

type VolumeMeta struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
}

type Info struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Path      string    `json:"path,omitempty"`
	SizeBytes int64     `json:"sizeBytes"`
	CreatedAt time.Time `json:"createdAt"`
	Manifest  Manifest  `json:"manifest"`
}

type ContainerSpec struct {
	Name           string             `json:"name"`
	Image          string             `json:"image"`
	Ports          []string           `json:"ports,omitempty"`
	Env            []string           `json:"env,omitempty"`
	Volumes        []string           `json:"volumes,omitempty"`
	Restart        string             `json:"restart,omitempty"`
	Command        string             `json:"command,omitempty"` // legacy flattened string
	Cmd            []string           `json:"cmd,omitempty"`
	Entrypoint     string             `json:"entrypoint,omitempty"` // legacy flattened string
	EntrypointArgs []string           `json:"entrypointArgs,omitempty"`
	User           string             `json:"user,omitempty"`
	WorkingDir     string             `json:"workingDir,omitempty"`
	NetworkMode    string             `json:"networkMode,omitempty"`
	Networks       []string           `json:"networks,omitempty"`
	Privileged     bool               `json:"privileged,omitempty"`
	MemoryMB       int64              `json:"memoryMB,omitempty"`
	CPUMillis      int64              `json:"cpuMillis,omitempty"`
	Health         dockerx.HealthEdit `json:"health,omitempty"`
	Labels         map[string]string  `json:"labels,omitempty"`
	BindKeys       []string           `json:"bindKeys,omitempty"`    // paths packed under containers/binds/
	VolumeNotes    []string           `json:"volumeNotes,omitempty"` // named volumes not packed
}

type DatabaseMeta struct {
	Name            string `json:"name"`
	Engine          string `json:"engine"`
	Image           string `json:"image"`
	Version         string `json:"version,omitempty"`
	Password        string `json:"password,omitempty"`
	Database        string `json:"database,omitempty"`
	User            string `json:"user,omitempty"`
	HostPort        int    `json:"hostPort,omitempty"`
	PublishMode     string `json:"publishMode,omitempty"`
	Restart         string `json:"restart,omitempty"`
	MemoryMB        int64  `json:"memoryMB,omitempty"`
	CPUMillis       int64  `json:"cpuMillis,omitempty"`
	Timezone        string `json:"timezone,omitempty"`
	MaxConnections  int    `json:"maxConnections,omitempty"`
	Charset         string `json:"charset,omitempty"`
	Maxmemory       string `json:"maxmemory,omitempty"`
	MaxmemoryPolicy string `json:"maxmemoryPolicy,omitempty"`
	Appendonly      *bool  `json:"appendonly,omitempty"`
	SkipData        bool   `json:"skipData,omitempty"` // Redis：只还原容器，不打包/不恢复数据目录内容
	DataPath        string `json:"dataPath"`
	PrivatePort     int    `json:"privatePort,omitempty"`
}

type NetworkMeta struct {
	Name    string `json:"name"`
	Driver  string `json:"driver"`
	Subnet  string `json:"subnet,omitempty"`
	Gateway string `json:"gateway,omitempty"`
}

func (s ContainerSpec) ToCreate() dockerx.CreateSpec {
	network := ""
	mode := strings.TrimSpace(s.NetworkMode)
	switch mode {
	case "host", "none":
		network = mode
	default:
		for _, n := range s.Networks {
			if n == dockerx.PanelNetwork {
				network = dockerx.PanelNetwork
				break
			}
		}
		if network == "" && len(s.Networks) > 0 {
			network = s.Networks[0]
		}
		if network == "" {
			if mode != "" && mode != "default" && mode != "bridge" {
				network = mode
			} else {
				network = dockerx.PanelNetwork
			}
		}
	}
	cmd := append([]string{}, s.Cmd...)
	entry := append([]string{}, s.EntrypointArgs...)
	command := s.Command
	entrypoint := s.Entrypoint
	cmd, command = fixFlattenedNginx(cmd, command)
	if len(cmd) > 0 {
		command = ""
	}
	if len(entry) > 0 {
		entrypoint = ""
	}
	nets := append([]string{}, s.Networks...)
	outMode := "networks"
	if network == "host" || network == "none" {
		outMode = network
		nets = nil
	}
	return dockerx.CreateSpec{
		Name: s.Name, Image: s.Image, Ports: s.Ports, Env: s.Env, Volumes: s.Volumes,
		Restart: s.Restart, Command: command, Cmd: cmd, Entrypoint: entrypoint, EntrypointArgs: entry,
		User: s.User, WorkingDir: s.WorkingDir, NetworkMode: outMode, Network: network, Networks: nets,
		Privileged: s.Privileged, MemoryMB: s.MemoryMB, CPUMillis: s.CPUMillis, Health: s.Health,
		Labels: s.Labels, Start: true,
	}
}

// fixFlattenedNginx clears broken "nginx -g daemon off" argv produced by space-splitting.
func fixFlattenedNginx(cmd []string, command string) ([]string, string) {
	if len(cmd) == 4 && cmd[0] == "nginx" && cmd[1] == "-g" && cmd[2] == "daemon" &&
		(cmd[3] == "off" || cmd[3] == "off;") {
		return nil, ""
	}
	switch strings.TrimSpace(command) {
	case "nginx -g daemon off", "nginx -g daemon off;":
		return nil, ""
	}
	return cmd, command
}
