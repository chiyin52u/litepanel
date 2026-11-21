package gateway

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultImage  = "openresty/openresty:1.31.8.1-0-noble"
	nginxConfDest = "/usr/local/openresty/nginx/conf/nginx.conf"
	settingsFile  = "panel.json"
	confFileName  = "nginx.conf"
)

type Settings struct {
	Image                 string `json:"image"`
	Restart               string `json:"restart"`
	NetworkMode           string `json:"networkMode"`
	PublishPorts          string `json:"publishPorts"`
	WorkerProcesses       string `json:"workerProcesses"`
	WorkerConnections     int    `json:"workerConnections"`
	WorkerRlimitNofile    int    `json:"workerRlimitNofile"`
	ClientMaxBody         string `json:"clientMaxBody"`
	ClientHeaderBuffer    string `json:"clientHeaderBuffer"`
	KeepaliveTimeout      int    `json:"keepaliveTimeout"`
	KeepaliveRequests     int    `json:"keepaliveRequests"`
	ServerNamesHashBucket int    `json:"serverNamesHashBucket"`
	ServerTokens          bool   `json:"serverTokens"`
	Sendfile              bool   `json:"sendfile"`
	TCPNoPush             bool   `json:"tcpNoPush"`
	TCPNoDelay            bool   `json:"tcpNoDelay"`
	MultiAccept           bool   `json:"multiAccept"`
	Gzip                  bool   `json:"gzip"`
	GzipLevel             int    `json:"gzipLevel"`
	GzipMinLength         string `json:"gzipMinLength"`
}

func DefaultSettings() Settings {
	return Settings{
		Image: DefaultImage, Restart: "unless-stopped", NetworkMode: "litepanel",
		WorkerProcesses: "auto", WorkerConnections: 5120, WorkerRlimitNofile: 51200,
		ClientMaxBody: "50m", ClientHeaderBuffer: "32k",
		KeepaliveTimeout: 60, KeepaliveRequests: 5000, ServerNamesHashBucket: 512,
		Sendfile: true, TCPNoPush: true, TCPNoDelay: true, MultiAccept: true,
		Gzip: true, GzipLevel: 5, GzipMinLength: "1k",
	}
}

func (s *Settings) Normalize() {
	s.Image = strings.TrimSpace(s.Image)
	s.Restart = strings.TrimSpace(s.Restart)
	s.NetworkMode = strings.TrimSpace(s.NetworkMode)
	s.PublishPorts = NormalizePublishPorts(s.PublishPorts)
	s.WorkerProcesses = strings.TrimSpace(s.WorkerProcesses)
	s.ClientMaxBody = strings.ToLower(strings.TrimSpace(s.ClientMaxBody))
	s.ClientHeaderBuffer = strings.ToLower(strings.TrimSpace(s.ClientHeaderBuffer))
	s.GzipMinLength = strings.ToLower(strings.TrimSpace(s.GzipMinLength))
	if s.Image == "" {
		s.Image = DefaultImage
	}
	if s.Restart == "" {
		s.Restart = "unless-stopped"
	}
	switch s.NetworkMode {
	case "", "host", "bridge":
		s.NetworkMode = "litepanel"
	}
}

func (s Settings) Validate() error {
	s.Normalize()
	switch s.Restart {
	case "always", "unless-stopped", "on-failure", "no":
	default:
		return fmt.Errorf("重启策略不合法")
	}
	if s.NetworkMode != "litepanel" {
		return fmt.Errorf("OpenResty 只能加入统一网络 litepanel")
	}
	if s.WorkerProcesses != "auto" {
		n, err := strconv.Atoi(s.WorkerProcesses)
		if err != nil || n < 1 || n > 128 {
			return fmt.Errorf("工作进程数须是 auto 或 1 到 128")
		}
	}
	if s.WorkerConnections < 128 || s.WorkerConnections > 65535 {
		return fmt.Errorf("工作连接数须在 128 到 65535 之间")
	}
	if s.WorkerRlimitNofile < 1024 || s.WorkerRlimitNofile > 1048576 {
		return fmt.Errorf("打开文件数须在 1024 到 1048576 之间")
	}
	if !validSize(s.ClientMaxBody) || !validSize(s.ClientHeaderBuffer) || !validSize(s.GzipMinLength) {
		return fmt.Errorf("容量格式应为数字加 k、m 或 g，例如 50m")
	}
	if s.KeepaliveTimeout < 1 || s.KeepaliveTimeout > 600 {
		return fmt.Errorf("保持连接时间须在 1 到 600 秒之间")
	}
	if s.KeepaliveRequests < 1 || s.KeepaliveRequests > 100000 {
		return fmt.Errorf("保持连接请求数须在 1 到 100000 之间")
	}
	if s.ServerNamesHashBucket < 32 || s.ServerNamesHashBucket > 1024 || s.ServerNamesHashBucket&(s.ServerNamesHashBucket-1) != 0 {
		return fmt.Errorf("域名哈希桶须是 32 到 1024 之间的 2 的幂")
	}
	if s.GzipLevel < 1 || s.GzipLevel > 9 {
		return fmt.Errorf("压缩级别须在 1 到 9 之间")
	}
	if _, err := s.ResolvedPublishPorts(); err != nil {
		return err
	}
	return nil
}

func validSize(v string) bool {
	if v == "" {
		return false
	}
	i := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
	}
	if i == 0 || i > 6 {
		return false
	}
	if _, err := strconv.Atoi(v[:i]); err != nil || v[0] == '0' {
		return false
	}
	switch v[i:] {
	case "", "k", "m", "g":
		return true
	default:
		return false
	}
}

func Render(s Settings) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	s.Normalize()
	on := func(v bool) string {
		if v {
			return "on"
		}
		return "off"
	}
	gzip := "    gzip off;\n"
	if s.Gzip {
		gzip = fmt.Sprintf(`    gzip on;
    gzip_min_length %s;
    gzip_buffers 4 16k;
    gzip_http_version 1.1;
    gzip_comp_level %d;
    gzip_types text/plain text/css text/xml text/javascript application/json application/javascript application/xml application/wasm image/svg+xml;
    gzip_vary on;
    gzip_proxied any;
`, s.GzipMinLength, s.GzipLevel)
	}
	multi := "off"
	if s.MultiAccept {
		multi = "on"
	}
	return fmt.Sprintf(`user root;
worker_processes %s;
error_log /var/log/nginx/error.log notice;
error_log /dev/stdout notice;
pid /var/run/nginx.pid;
worker_rlimit_nofile %d;

events {
    use epoll;
    worker_connections %d;
    multi_accept %s;
}

http {
    include mime.types;
    default_type application/octet-stream;
    log_format main '$remote_addr - $remote_user [$time_local] "$request" '
                    '$status $body_bytes_sent "$http_referer" '
                    '"$http_user_agent" "$http_x_forwarded_for"';
    access_log /var/log/nginx/access.log main;
    access_log /dev/stdout main;

    server_tokens %s;
    sendfile %s;
    tcp_nopush %s;
    tcp_nodelay %s;

    server_names_hash_bucket_size %d;
    client_header_buffer_size %s;
    client_max_body_size %s;
    keepalive_timeout %d;
    keepalive_requests %d;

%s
    include /usr/local/openresty/nginx/conf/conf.d/*.conf;
    include /usr/local/openresty/nginx/conf/default/*.conf;
}

stream {
    log_format streamlog '$remote_addr [$time_local] '
                         '$protocol $status $bytes_sent $bytes_received '
                         '$session_time';
    access_log /var/log/nginx/stream-access.log streamlog;
    access_log /dev/stdout streamlog;

    include /usr/local/openresty/nginx/conf/stream.d/*.conf;
}
`, s.WorkerProcesses, s.WorkerRlimitNofile, s.WorkerConnections, multi,
		on(s.ServerTokens), on(s.Sendfile), on(s.TCPNoPush), on(s.TCPNoDelay),
		s.ServerNamesHashBucket, s.ClientHeaderBuffer, s.ClientMaxBody,
		s.KeepaliveTimeout, s.KeepaliveRequests, gzip), nil
}

func OpenRestyRoot() string {
	if dir := strings.TrimSpace(os.Getenv("GATEWAY_OPENRESTY_DIR")); dir != "" {
		return filepath.Clean(dir)
	}
	return "/opt/litepanel/apps/openresty/openresty"
}

func ConfPath(root string) string {
	return filepath.Join(root, "conf", confFileName)
}

func usableConf(path string) bool {
	body, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	text := string(body)
	if strings.TrimSpace(text) == "" {
		return false
	}
	return !strings.Contains(text, "1pwaf")
}

// PrepareConf chooses the nginx.conf the container should mount.
// A clean file already on disk is kept. A file that still references the
// removed waf module is left in place and is not mounted.
func PrepareConf(root string, settings Settings) (string, error) {
	official := filepath.Join(root, "conf", "nginx.official.conf")
	plain := ConfPath(root)
	if usableConf(official) {
		return official, nil
	}
	if usableConf(plain) {
		return plain, nil
	}
	path := plain
	if _, err := os.Stat(plain); err == nil {
		path = filepath.Join(root, "conf", "nginx.panel.conf")
	}
	if err := WriteConf(path, settings); err != nil {
		return "", err
	}
	return path, nil
}

func LoadSettings(root string) (Settings, error) {
	settings := DefaultSettings()
	body, err := os.ReadFile(filepath.Join(root, settingsFile))
	if err != nil {
		if os.IsNotExist(err) {
			return settings, nil
		}
		return Settings{}, err
	}
	if err := json.Unmarshal(body, &settings); err != nil {
		return Settings{}, fmt.Errorf("OpenResty 设置无法读取")
	}
	settings.Normalize()
	return settings, nil
}

func SaveSettings(root string, settings Settings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	settings.Normalize()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	body, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	return os.WriteFile(filepath.Join(root, settingsFile), body, 0o644)
}

func EnsureLayout(root, www string) error {
	dirs := []string{
		www, filepath.Join(www, "conf.d"), filepath.Join(www, "stream.d"), filepath.Join(www, "sites"),
		filepath.Join(root, "log"), filepath.Join(root, "root"),
		filepath.Join(root, "conf", "default"), filepath.Join(root, "conf", "ssl"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return EnsureDefaultPages(root)
}

func WriteConf(path string, settings Settings) error {
	body, err := Render(settings)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".part"
	if err := os.WriteFile(tmp, []byte(body), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func Binds(root, www, conf string) []string {
	if strings.TrimSpace(conf) == "" {
		conf = ConfPath(root)
	}
	binds := []string{
		www + ":/www",
		filepath.Join(www, "conf.d") + ":/usr/local/openresty/nginx/conf/conf.d",
		filepath.Join(www, "stream.d") + ":/usr/local/openresty/nginx/conf/stream.d",
		filepath.Join(root, "log") + ":/var/log/nginx",
		filepath.Join(root, "root") + ":/usr/share/nginx/html",
		filepath.Join(root, "conf", "default") + ":/usr/local/openresty/nginx/conf/default",
		filepath.Join(root, "conf", "ssl") + ":/usr/local/openresty/nginx/conf/ssl",
		conf + ":" + nginxConfDest,
	}
	for _, name := range []string{"mime.types"} {
		path := filepath.Join(root, "conf", name)
		if _, err := os.Stat(path); err == nil {
			binds = append(binds, path+":/usr/local/openresty/nginx/conf/"+name)
		}
	}
	return binds
}
