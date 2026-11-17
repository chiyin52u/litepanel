package dockerx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	logSizePat  = regexp.MustCompile(`(?i)^[1-9][0-9]{0,3}[kmg]?$`)
	logFilePat  = regexp.MustCompile(`^[1-9][0-9]?$`)
	registryPat = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,253}$`)
)

// DaemonSettings are the safe subset of /etc/docker/daemon.json the panel edits.
type DaemonSettings struct {
	Path               string   `json:"path"`
	Exists             bool     `json:"exists"`
	RegistryMirrors    []string `json:"registryMirrors"`
	InsecureRegistries []string `json:"insecureRegistries"`
	LogMaxSize         string   `json:"logMaxSize"`
	LogMaxFile         string   `json:"logMaxFile"`
	LiveMirrors        []string `json:"liveMirrors,omitempty"`
	LiveVersion        string   `json:"liveVersion,omitempty"`
}

type DaemonUpdate struct {
	RegistryMirrors    []string `json:"registryMirrors"`
	InsecureRegistries []string `json:"insecureRegistries"`
	LogMaxSize         string   `json:"logMaxSize"`
	LogMaxFile         string   `json:"logMaxFile"`
	Restart            bool     `json:"restart"`
}

func DaemonJSONPath() string {
	if p := strings.TrimSpace(os.Getenv("DOCKER_DAEMON_JSON")); p != "" {
		return p
	}
	return "/etc/docker/daemon.json"
}

func (s *Service) LoadDaemonSettings(ctx context.Context) (DaemonSettings, error) {
	path := DaemonJSONPath()
	out := DaemonSettings{
		Path:               path,
		RegistryMirrors:    []string{},
		InsecureRegistries: []string{},
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return out, err
		}
	} else {
		out.Exists = true
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return out, fmt.Errorf("daemon.json 不是合法 JSON：%w", err)
		}
		out.RegistryMirrors = stringList(doc["registry-mirrors"])
		out.InsecureRegistries = stringList(doc["insecure-registries"])
		if opts, ok := doc["log-opts"].(map[string]any); ok {
			out.LogMaxSize = stringValue(opts["max-size"])
			out.LogMaxFile = stringValue(opts["max-file"])
		}
	}
	if cli, err := s.conn(ctx); err == nil {
		if info, err := cli.Info(ctx); err == nil {
			out.LiveVersion = info.ServerVersion
			if info.RegistryConfig != nil {
				out.LiveMirrors = append([]string{}, info.RegistryConfig.Mirrors...)
			}
		}
	}
	return out, nil
}

func SaveDaemonSettings(update DaemonUpdate) (DaemonSettings, error) {
	mirrors, err := cleanURLList(update.RegistryMirrors, "镜像源")
	if err != nil {
		return DaemonSettings{}, err
	}
	insecure, err := cleanRegistryList(update.InsecureRegistries)
	if err != nil {
		return DaemonSettings{}, err
	}
	logSize := strings.TrimSpace(update.LogMaxSize)
	logFile := strings.TrimSpace(update.LogMaxFile)
	if logSize != "" && !logSizePat.MatchString(logSize) {
		return DaemonSettings{}, errors.New("日志大小须形如 10m、100m")
	}
	if logFile != "" && !logFilePat.MatchString(logFile) {
		return DaemonSettings{}, errors.New("日志文件数须是 1 到 99")
	}

	path := DaemonJSONPath()
	doc := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return DaemonSettings{}, fmt.Errorf("现有 daemon.json 无法解析：%w", err)
		}
	} else if !os.IsNotExist(err) {
		return DaemonSettings{}, err
	}

	if len(mirrors) == 0 {
		delete(doc, "registry-mirrors")
	} else {
		doc["registry-mirrors"] = mirrors
	}
	if len(insecure) == 0 {
		delete(doc, "insecure-registries")
	} else {
		doc["insecure-registries"] = insecure
	}
	applyLogOpts(doc, logSize, logFile)

	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return DaemonSettings{}, err
	}
	body = append(body, '\n')

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return DaemonSettings{}, err
	}
	if _, err := os.Stat(path); err == nil {
		bak := path + ".bak"
		prev, err := os.ReadFile(path)
		if err != nil {
			return DaemonSettings{}, err
		}
		if err := os.WriteFile(bak, prev, 0o644); err != nil {
			return DaemonSettings{}, err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return DaemonSettings{}, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return DaemonSettings{}, err
	}

	return DaemonSettings{
		Path:               path,
		Exists:             true,
		RegistryMirrors:    mirrors,
		InsecureRegistries: insecure,
		LogMaxSize:         logSize,
		LogMaxFile:         logFile,
	}, nil
}

func RestartDocker(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	type attempt struct {
		name string
		args []string
	}
	attempts := []attempt{
		{"systemctl", []string{"restart", "docker"}},
		{"service", []string{"docker", "restart"}},
	}
	var last error
	for _, item := range attempts {
		cmd := exec.CommandContext(ctx, item.name, item.args...)
		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		last = fmt.Errorf("%s：%s", item.name, msg)
	}
	if last == nil {
		return errors.New("无法重启 Docker")
	}
	return fmt.Errorf("重启 Docker 失败：%v", last)
}

func applyLogOpts(doc map[string]any, maxSize, maxFile string) {
	if maxSize == "" && maxFile == "" {
		// Leave unrelated log settings alone; only clear opts we manage when both empty
		// and log-opts only contains our keys.
		opts, _ := doc["log-opts"].(map[string]any)
		if opts == nil {
			return
		}
		delete(opts, "max-size")
		delete(opts, "max-file")
		if len(opts) == 0 {
			delete(doc, "log-opts")
		} else {
			doc["log-opts"] = opts
		}
		return
	}
	opts, _ := doc["log-opts"].(map[string]any)
	if opts == nil {
		opts = map[string]any{}
	}
	if maxSize != "" {
		opts["max-size"] = maxSize
	} else {
		delete(opts, "max-size")
	}
	if maxFile != "" {
		opts["max-file"] = maxFile
	} else {
		delete(opts, "max-file")
	}
	doc["log-opts"] = opts
	if _, ok := doc["log-driver"]; !ok {
		doc["log-driver"] = "json-file"
	}
}

func cleanURLList(items []string, label string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range flattenLines(items) {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("%s须是 http(s):// 地址：%s", label, raw)
		}
		if strings.ContainsAny(raw, " \t\r\n;{}'\"`") {
			return nil, fmt.Errorf("%s不合法：%s", label, raw)
		}
		norm := strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
		if seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
		if len(out) > 16 {
			return nil, fmt.Errorf("%s过多", label)
		}
	}
	return out, nil
}

func cleanRegistryList(items []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range flattenLines(items) {
		raw = strings.TrimSpace(raw)
		raw = strings.TrimPrefix(raw, "http://")
		raw = strings.TrimPrefix(raw, "https://")
		raw = strings.TrimSuffix(raw, "/")
		if !registryPat.MatchString(raw) || strings.Contains(raw, "..") {
			return nil, fmt.Errorf("不安全仓库地址不合法：%s", raw)
		}
		if seen[raw] {
			continue
		}
		seen[raw] = true
		out = append(out, raw)
		if len(out) > 16 {
			return nil, errors.New("不安全仓库过多")
		}
	}
	return out, nil
}

func flattenLines(items []string) []string {
	var out []string
	for _, item := range items {
		for _, line := range strings.Split(strings.ReplaceAll(item, "\r\n", "\n"), "\n") {
			for _, part := range strings.Fields(line) {
				part = strings.TrimSpace(part)
				if part != "" {
					out = append(out, part)
				}
			}
		}
	}
	return out
}

func stringList(v any) []string {
	switch t := v.(type) {
	case []any:
		var out []string
		for _, item := range t {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" && s != "<nil>" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return append([]string{}, t...)
	default:
		return []string{}
	}
}

func stringValue(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "<nil>" {
		return ""
	}
	return s
}

// WaitDockerReady waits until the engine answers again after a restart.
func (s *Service) WaitDockerReady(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cli, err := s.conn(ctx)
		if err == nil {
			if _, err = cli.Ping(ctx); err == nil {
				return nil
			}
			last = err
		} else {
			last = err
		}
		time.Sleep(time.Second)
	}
	if last == nil {
		last = errors.New("超时")
	}
	return fmt.Errorf("Docker 重启后仍不可用：%v", last)
}
