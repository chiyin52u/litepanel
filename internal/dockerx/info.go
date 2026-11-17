package dockerx

import "context"

type Engine struct {
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	Version    string `json:"version,omitempty"`
	Name       string `json:"name,omitempty"`
	OS         string `json:"os,omitempty"`
	RootDir    string `json:"rootDir,omitempty"`
	Containers int    `json:"containers"`
	Running    int    `json:"running"`
	Paused     int    `json:"paused"`
	Stopped    int    `json:"stopped"`
	Images     int    `json:"images"`
	NCPU       int    `json:"ncpu"`
	MemTotal   int64  `json:"memTotal"`
}

func (s *Service) EngineInfo(ctx context.Context) Engine {
	cli, err := s.conn(ctx)
	if err != nil {
		return Engine{Error: err.Error()}
	}
	info, err := cli.Info(ctx)
	if err != nil {
		err = s.wrap(err)
		return Engine{Error: err.Error()}
	}
	ver := info.ServerVersion
	if ver == "" {
		if v, err := cli.ServerVersion(ctx); err == nil {
			ver = v.Version
		}
	}
	return Engine{
		OK:         true,
		Version:    ver,
		Name:       info.Name,
		OS:         info.OperatingSystem,
		RootDir:    info.DockerRootDir,
		Containers: info.Containers,
		Running:    info.ContainersRunning,
		Paused:     info.ContainersPaused,
		Stopped:    info.ContainersStopped,
		Images:     info.Images,
		NCPU:       info.NCPU,
		MemTotal:   info.MemTotal,
	}
}
