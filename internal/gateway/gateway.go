package gateway

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const marker = "litepanel-gateway"

var (
	namePattern        = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,188})$`)
	serverName         = regexp.MustCompile(`(?m)^\s*server_name\s+([^;]+);`)
	listenLine         = regexp.MustCompile(`(?m)^\s*listen\s+([^;]+);`)
	proxyLine          = regexp.MustCompile(`(?m)^\s*proxy_pass\s+([^;]+);`)
	setUpstreamHost    = regexp.MustCompile(`(?m)^[ \t]*set[ \t]+\$upstream_host[ \t]+(\S+)[ \t]*;`)
	passUpstreamHTTP   = regexp.MustCompile(`(?m)^[ \t]*proxy_pass[ \t]+(https?)://\$upstream_host:(\d+)[ \t]*;`)
	passUpstreamStream = regexp.MustCompile(`(?m)^[ \t]*proxy_pass[ \t]+\$upstream_host:(\d+)[ \t]*;`)
	includeLine        = regexp.MustCompile(`(?m)^\s*include\s+([^;]+);`)
	rootLine           = regexp.MustCompile(`(?m)^\s*root\s+([^;]+);`)
	sslCertLine        = regexp.MustCompile(`(?m)^\s*ssl_certificate\s+([^;]+);`)
)

const (
	KindProxy  = "proxy"
	KindStatic = "static"
	KindStream = "stream"
)

type Site struct {
	Name       string   `json:"name"`
	Enabled    bool     `json:"enabled"`
	Managed    bool     `json:"managed"`
	Kind       string   `json:"kind"`
	Protocol   string   `json:"protocol,omitempty"`
	ServerName string   `json:"serverName"`
	Listens    []string `json:"listens"`
	ProxyPass  string   `json:"proxyPass"`
	Target     string   `json:"target"`
	RootHost   string   `json:"rootHost,omitempty"`
	Listen     string   `json:"listen,omitempty"`
	HTTPS      bool     `json:"https,omitempty"`
	CertExpire string   `json:"certExpire,omitempty"`
	Content    string   `json:"content,omitempty"`
	Options    Options  `json:"options,omitempty"`
}

type Spec struct {
	Kind       string
	ServerName string
	Upstream   string
	Listen     string
	Protocol   string
	HTTPS      bool
	Cert       string
	Key        string
	Root       string // host path for static sites; empty = default under WWWDir
	Options    *Options
}

type Snapshot struct {
	Content string
	Enabled bool
	Dir     string
}

type Manager struct {
	Dir          string
	ContainerDir string
	WWWDir       string
	StreamDir    string
	AcmeRoot     string
}

func New(dir, containerDir, wwwDir string) *Manager {
	if dir == "" {
		dir = "/opt/litepanel/www/conf.d"
	}
	if containerDir == "" {
		containerDir = "/usr/local/openresty/nginx/conf/conf.d"
	}
	if wwwDir == "" {
		wwwDir = "/opt/litepanel/www"
	}
	return &Manager{
		Dir:          dir,
		ContainerDir: containerDir,
		WWWDir:       wwwDir,
		StreamDir:    filepath.Join(filepath.Dir(dir), "stream.d"),
		AcmeRoot:     "/usr/share/nginx/html",
	}
}

func (m *Manager) List() ([]Site, error) {
	sites, err := m.collect(m.Dir, false)
	if err != nil {
		return nil, err
	}
	streams, err := m.collect(m.StreamDir, true)
	if err != nil {
		return nil, err
	}
	sites = append(sites, streams...)
	sort.Slice(sites, func(i, j int) bool {
		if sites[i].Kind != sites[j].Kind {
			return sites[i].Kind < sites[j].Kind
		}
		return sites[i].Name < sites[j].Name
	})
	return sites, nil
}

func (m *Manager) collect(dir string, stream bool) ([]Site, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			if stream {
				return nil, nil
			}
			return nil, fmt.Errorf("网关配置目录不存在：%s", dir)
		}
		return nil, err
	}
	sites := make([]Site, 0)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name, enabled, ok := splitFile(entry.Name())
		if !ok {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		sites = append(sites, m.finish(parse(name, enabled, string(body)), string(body), stream))
	}
	return sites, nil
}

func (m *Manager) Get(name string) (Site, error) {
	file, enabled, err := m.resolve(name)
	if err != nil {
		return Site{}, err
	}
	body, err := os.ReadFile(file)
	if err != nil {
		return Site{}, err
	}
	site := m.finish(parse(name, enabled, string(body)), string(body), filepath.Dir(file) == m.StreamDir)
	site.Content = string(body)
	return site, nil
}

func (m *Manager) Create(spec Spec) (string, error) {
	switch spec.Kind {
	case "", KindProxy:
		return m.createProxy(spec)
	case KindStatic:
		return m.createStatic(spec)
	case KindStream:
		return m.createStream(spec)
	default:
		return "", errors.New("类型不合法")
	}
}

func (m *Manager) createProxy(spec Spec) (string, error) {
	name, err := m.prepare(spec.ServerName)
	if err != nil {
		return "", err
	}
	upstream, err := normalizeUpstream(spec.Upstream)
	if err != nil {
		return "", err
	}
	opt, err := prepareOptions(KindProxy, name, spec.Options, Options{})
	if err != nil {
		return "", err
	}
	if err := m.writeCerts(name, spec); err != nil {
		return "", err
	}
	content := m.renderProxy(name, name, upstream, spec.HTTPS, opt)
	if err := os.WriteFile(m.confPath(name), []byte(content), 0o644); err != nil {
		return "", err
	}
	if err := m.writeAuth(name, opt); err != nil {
		return "", err
	}
	return content, nil
}

func (m *Manager) createStatic(spec Spec) (string, error) {
	name, err := m.prepare(spec.ServerName)
	if err != nil {
		return "", err
	}
	opt, err := prepareOptions(KindStatic, name, spec.Options, Options{})
	if err != nil {
		return "", err
	}
	host, container, err := m.resolveStaticRoot(name, spec.Root)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(host, 0o755); err != nil {
		return "", err
	}
	index := filepath.Join(host, "index.html")
	if _, err := os.Stat(index); os.IsNotExist(err) {
		page := fmt.Sprintf("<!DOCTYPE html>\n<html lang=\"zh-CN\">\n<head><meta charset=\"utf-8\"><title>%s</title></head>\n<body><h1>%s</h1><p>把网站文件放在这个目录。</p></body>\n</html>\n", name, name)
		if err := os.WriteFile(index, []byte(page), 0o644); err != nil {
			return "", err
		}
	}
	if err := m.writeCerts(name, spec); err != nil {
		return "", err
	}
	content := m.renderStatic(name, name, container, spec.HTTPS, opt)
	if err := os.WriteFile(m.confPath(name), []byte(content), 0o644); err != nil {
		return "", err
	}
	if err := m.writeAuth(name, opt); err != nil {
		return "", err
	}
	return content, nil
}

func (m *Manager) createStream(spec Spec) (string, error) {
	name, err := m.prepare(spec.ServerName)
	if err != nil {
		return "", err
	}
	proto := strings.ToLower(strings.TrimSpace(spec.Protocol))
	if proto == "" {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" {
		return "", errors.New("协议不合法")
	}
	port, err := normalizePort(spec.Listen)
	if err != nil {
		return "", err
	}
	if port == 22 || port == 80 || port == 443 || port == 8080 {
		return "", errors.New("监听端口已被占用")
	}
	upstream, err := normalizeAddr(spec.Upstream)
	if err != nil {
		return "", err
	}
	busy, err := m.portBusy(proto, port, "")
	if err != nil {
		return "", err
	}
	if busy {
		return "", errors.New("监听端口已被占用")
	}
	opt, err := prepareOptions(KindStream, name, spec.Options, Options{})
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(m.StreamDir, 0o755); err != nil {
		return "", err
	}
	content := renderStream(proto, port, upstream, opt)
	return content, os.WriteFile(filepath.Join(m.StreamDir, name+".conf"), []byte(content), 0o644)
}

func (m *Manager) Save(name, content string) error {
	if len(content) > 256*1024 {
		return errors.New("配置不能超过 256KB")
	}
	file, _, err := m.resolve(name)
	if err != nil {
		return err
	}
	return os.WriteFile(file, []byte(content), 0o644)
}

func (m *Manager) Update(name string, spec Spec) error {
	site, err := m.Get(name)
	if err != nil {
		return err
	}
	if !site.Managed {
		return m.updateUnmanaged(site, spec)
	}
	switch site.Kind {
	case KindProxy:
		upstream, err := normalizeUpstream(spec.Upstream)
		if err != nil {
			return err
		}
		if err := m.ensureCerts(site.Name, spec); err != nil {
			return err
		}
		opt, err := prepareOptions(KindProxy, displayName(site), spec.Options, site.Options)
		if err != nil {
			return err
		}
		if err := m.Save(site.Name, m.renderProxy(site.Name, displayName(site), upstream, spec.HTTPS, opt)); err != nil {
			return err
		}
		return m.writeAuth(site.Name, opt)
	case KindStatic:
		if err := m.ensureCerts(site.Name, spec); err != nil {
			return err
		}
		root := site.Target
		if strings.TrimSpace(spec.Root) != "" {
			host, container, err := m.resolveStaticRoot(site.Name, spec.Root)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(host, 0o755); err != nil {
				return err
			}
			root = container
		} else if root == "" {
			_, container, err := m.staticPaths(site.Name)
			if err != nil {
				return err
			}
			root = container
		}
		opt, err := prepareOptions(KindStatic, displayName(site), spec.Options, site.Options)
		if err != nil {
			return err
		}
		if err := m.Save(site.Name, m.renderStatic(site.Name, displayName(site), root, spec.HTTPS, opt)); err != nil {
			return err
		}
		return m.writeAuth(site.Name, opt)
	case KindStream:
		return m.updateStream(site, spec)
	default:
		return errors.New("这个站点包含自定义配置，只能查看")
	}
}

func (m *Manager) updateStream(site Site, spec Spec) error {
	proto := strings.ToLower(strings.TrimSpace(spec.Protocol))
	if proto == "" {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" {
		return errors.New("协议不合法")
	}
	port, err := normalizePort(spec.Listen)
	if err != nil {
		return err
	}
	if port == 22 || port == 80 || port == 443 || port == 8080 {
		return errors.New("监听端口已被占用")
	}
	upstream, err := normalizeAddr(spec.Upstream)
	if err != nil {
		return err
	}
	busy, err := m.portBusy(proto, port, site.Name)
	if err != nil {
		return err
	}
	if busy {
		return errors.New("监听端口已被占用")
	}
	opt, err := prepareOptions(KindStream, site.Name, spec.Options, site.Options)
	if err != nil {
		return err
	}
	return m.Save(site.Name, renderStream(proto, port, upstream, opt))
}

func (m *Manager) updateUnmanaged(site Site, spec Spec) error {
	if site.Kind != KindProxy || site.ProxyPass == "" {
		return errors.New("这个站点包含自定义配置，只能查看")
	}
	upstream, err := normalizeUpstream(spec.Upstream)
	if err != nil {
		return err
	}
	if upstream == site.ProxyPass {
		return nil
	}
	file, _, err := m.resolve(site.Name)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if updated, ok := swapProxy(string(body), site.ProxyPass, upstream); ok {
		return os.WriteFile(file, []byte(updated), 0o644)
	}
	for _, match := range includeLine.FindAllStringSubmatch(string(body), -1) {
		hostPattern := m.hostInclude(strings.Trim(strings.TrimSpace(match[1]), `"'`))
		if hostPattern == "" {
			continue
		}
		files, err := filepath.Glob(hostPattern)
		if err != nil {
			continue
		}
		sort.Strings(files)
		for _, inc := range files {
			raw, err := os.ReadFile(inc)
			if err != nil {
				continue
			}
			updated, ok := swapProxy(string(raw), site.ProxyPass, upstream)
			if !ok {
				continue
			}
			return os.WriteFile(inc, []byte(updated), 0o644)
		}
	}
	return errors.New("这个站点包含自定义配置，只能查看")
}

func displayName(site Site) string {
	if site.ServerName != "" {
		return site.ServerName
	}
	return site.Name
}

func swapProxy(body, old, next string) (string, bool) {
	if old == "" || strings.ContainsAny(old, "\r\n") {
		return body, false
	}
	re := regexp.MustCompile(`(?m)^([ \t]*proxy_pass[ \t]+)` + regexp.QuoteMeta(old) + `[ \t]*;`)
	loc := re.FindStringSubmatchIndex(body)
	if loc == nil {
		return body, false
	}
	prefix := body[loc[2]:loc[3]]
	return body[:loc[0]] + prefix + next + ";" + body[loc[1]:], true
}

func (m *Manager) SetEnabled(name string, enabled bool) error {
	file, current, err := m.resolve(name)
	if err != nil {
		return err
	}
	name, err = normalizeName(name)
	if err != nil {
		return err
	}
	if current == enabled {
		return nil
	}
	dir := filepath.Dir(file)
	dst := filepath.Join(dir, name+".conf")
	if !enabled {
		dst = filepath.Join(dir, name+".conf.disabled")
	}
	return os.Rename(file, dst)
}

func (m *Manager) Delete(name string) error {
	file, _, err := m.resolve(name)
	if err != nil {
		return err
	}
	body, readErr := os.ReadFile(file)
	if err := os.Remove(file); err != nil {
		return err
	}
	if filepath.Dir(file) != m.StreamDir {
		_ = os.Remove(m.certPath(name))
		_ = os.Remove(m.keyPath(name))
		base := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(file), ".disabled"), ".conf")
		m.removeAuth(base)
	}
	if readErr == nil {
		m.removeManagedStatic(name, string(body))
	}
	return nil
}

func (m *Manager) Backup(name string) (Snapshot, error) {
	file, enabled, err := m.resolve(name)
	if err != nil {
		return Snapshot{}, err
	}
	body, err := os.ReadFile(file)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Content: string(body), Enabled: enabled, Dir: filepath.Dir(file)}, nil
}

func (m *Manager) Restore(name string, snap Snapshot) error {
	name, err := normalizeName(name)
	if err != nil {
		return err
	}
	dir := snap.Dir
	if dir != m.Dir && dir != m.StreamDir {
		return errors.New("站点不存在")
	}
	path := filepath.Join(dir, name+".conf.disabled")
	other := filepath.Join(dir, name+".conf")
	if snap.Enabled {
		path, other = other, path
	}
	_ = os.Remove(other)
	return os.WriteFile(path, []byte(snap.Content), 0o644)
}

func (m *Manager) renderProxy(certName, serverName, upstream string, https bool, opt Options) string {
	return m.renderSite(certName, serverName, https, m.proxyApp(certName, upstream, https, opt), opt)
}

func (m *Manager) renderStatic(certName, serverName, root string, https bool, opt Options) string {
	file := ""
	if opt.AuthUser != "" && opt.AuthHash != "" {
		file = m.authFile(certName)
	}
	return m.renderSite(certName, serverName, https, staticApp(root, https, opt, file), opt)
}

func dynamicHTTP(raw string) (host, port, scheme string, ok bool) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", "", "", false
	}
	host = parsed.Hostname()
	scheme = parsed.Scheme
	if host == "" || (scheme != "http" && scheme != "https") || net.ParseIP(host) != nil || !namePattern.MatchString(host) {
		return "", "", "", false
	}
	port = parsed.Port()
	if port == "" {
		port = "80"
		if scheme == "https" {
			port = "443"
		}
	}
	return host, port, scheme, true
}

func (m *Manager) renderSite(certName, serverName string, https bool, app string, opt Options) string {
	challenge := fmt.Sprintf(`    location ^~ /.well-known/acme-challenge/ {
        default_type text/plain;
        alias %s/.well-known/acme-challenge/;
    }
`, m.acmeRoot())
	names := serverName
	if opt.Aliases != "" {
		names += " " + opt.Aliases
	}
	bodySize := opt.BodySize
	if bodySize == "" {
		bodySize = "50m"
	}
	head := "# " + marker + "\n" + optsComment(opt)
	tail := responseHeaders(opt, https, "    ") + extraBlock(opt.Extra)
	if !https {
		return fmt.Sprintf(`%sserver {
    listen 80;
    listen [::]:80;
    server_name %s;
    client_max_body_size %s;
%s%s%s}
`, head, names, bodySize, challenge, app, tail)
	}
	cert := filepath.ToSlash(filepath.Join(m.ContainerDir, certName+".fullchain.pem"))
	key := filepath.ToSlash(filepath.Join(m.ContainerDir, certName+".privkey.pem"))
	return fmt.Sprintf(`%sserver {
    listen 80;
    listen [::]:80;
    server_name %s;
%s    location / {
        return 301 https://$host$request_uri;
    }
}
server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name %s;
    ssl_certificate %s;
    ssl_certificate_key %s;
    ssl_protocols TLSv1.2 TLSv1.3;
    client_max_body_size %s;
%s%s}
`, head, names, challenge, names, cert, key, bodySize, app, tail)
}

func (m *Manager) acmeRoot() string {
	root := strings.TrimSpace(m.AcmeRoot)
	if root == "" || strings.ContainsAny(root, " \t\r\n;{}'$`") {
		return "/usr/share/nginx/html"
	}
	return root
}

func (m *Manager) UseHTTPS(name string, https bool) error {
	site, err := m.Get(name)
	if err != nil {
		return err
	}
	if !site.Managed {
		return errors.New("只能为本面板创建的站点申请证书")
	}
	if !site.Enabled {
		return errors.New("请先启用站点")
	}
	serverName := site.ServerName
	if serverName == "" {
		serverName = site.Name
	}
	if !strings.Contains(serverName, ".") {
		return errors.New("免费证书只能签发给公网域名")
	}
	var content string
	switch site.Kind {
	case KindProxy:
		if site.ProxyPass == "" {
			return errors.New("没有找到上游地址")
		}
		opt := site.Options
		if err := opt.normalize(KindProxy, serverName); err != nil {
			return err
		}
		content = m.renderProxy(site.Name, serverName, site.ProxyPass, https, opt)
	case KindStatic:
		root := site.Target
		if root == "" {
			_, container, err := m.staticPaths(serverName)
			if err != nil {
				return err
			}
			root = container
		}
		opt := site.Options
		if err := opt.normalize(KindStatic, serverName); err != nil {
			return err
		}
		content = m.renderStatic(site.Name, serverName, root, https, opt)
	default:
		return errors.New("只有静态网站和反向代理可以申请证书")
	}
	if https {
		if _, err := os.Stat(m.certPath(site.Name)); err != nil {
			return errors.New("证书文件不存在")
		}
	}
	return m.Save(name, content)
}

func (m *Manager) InstallCert(name, cert, key string) error {
	name, err := normalizeName(name)
	if err != nil {
		return err
	}
	if !strings.Contains(cert, "BEGIN CERTIFICATE") || !strings.Contains(key, "PRIVATE KEY") {
		return errors.New("证书内容不合法")
	}
	if err := os.WriteFile(m.certPath(name), []byte(cert), 0o644); err != nil {
		return err
	}
	return os.WriteFile(m.keyPath(name), []byte(key), 0o600)
}

func parse(name string, enabled bool, body string) Site {
	site := Site{Name: name, Enabled: enabled, Managed: strings.Contains(body, marker), Listens: []string{}, Options: parseOptions(body)}
	if match := serverName.FindStringSubmatch(body); len(match) == 2 {
		fields := strings.Fields(match[1])
		if len(fields) > 0 {
			site.ServerName = fields[0]
		}
	}
	for _, match := range listenLine.FindAllStringSubmatch(body, -1) {
		site.Listens = append(site.Listens, strings.TrimSpace(match[1]))
	}
	if logical := logicalUpstream(body); logical != "" {
		site.ProxyPass = logical
	}
	return site
}

func logicalUpstream(body string) string {
	rest := body
	for {
		block, next := nextLocationSlash(rest)
		if block == "" {
			break
		}
		if upstream := upstreamFrom(block); upstream != "" {
			return upstream
		}
		rest = next
	}
	// 整份配置里的 proxy_pass 可能来自静态站的路径转发，不能当作主上游。
	if rootLine.MatchString(body) {
		return ""
	}
	return upstreamFrom(body)
}

func nextLocationSlash(body string) (string, string) {
	offset := 0
	for offset < len(body) {
		i := strings.Index(body[offset:], "location")
		if i < 0 {
			return "", ""
		}
		at := offset + i
		after := strings.TrimSpace(body[at+len("location"):])
		if !strings.HasPrefix(after, "/{") && !strings.HasPrefix(after, "/ {") && !strings.HasPrefix(after, "/\n") && !strings.HasPrefix(after, "/\t") {
			offset = at + len("location")
			continue
		}
		brace := strings.Index(body[at:], "{")
		if brace < 0 {
			return "", ""
		}
		start := at + brace + 1
		depth := 1
		for j := start; j < len(body); j++ {
			switch body[j] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					return body[start:j], body[j+1:]
				}
			}
		}
		return "", ""
	}
	return "", ""
}

func upstreamFrom(body string) string {
	host := setUpstreamHost.FindStringSubmatch(body)
	if len(host) == 2 {
		if pass := passUpstreamHTTP.FindStringSubmatch(body); len(pass) == 3 {
			return pass[1] + "://" + host[1] + ":" + pass[2]
		}
		if pass := passUpstreamStream.FindStringSubmatch(body); len(pass) == 2 {
			return host[1] + ":" + pass[1]
		}
	}
	if match := proxyLine.FindStringSubmatch(body); len(match) == 2 {
		pass := strings.TrimSpace(match[1])
		if strings.Contains(pass, "$upstream_host") {
			return ""
		}
		return pass
	}
	return ""
}

func (m *Manager) finish(site Site, body string, stream bool) Site {
	site = m.decorate(site, body)
	if !stream {
		site.CertExpire = m.certExpire(body)
		site.HTTPS = hasHTTPS(body)
	}
	if stream {
		site.Kind = KindStream
		site.Target = site.ProxyPass
		site.Protocol = "tcp"
		for _, line := range site.Listens {
			if strings.Contains(line, "udp") {
				site.Protocol = "udp"
			}
		}
		site.Listen = firstListenPort(site.Listens)
		return site
	}
	// 静态站也可带路径反代，必须先认 root，否则会被 location 里的 proxy_pass 误判成反向代理。
	if match := rootLine.FindStringSubmatch(body); len(match) == 2 {
		site.Kind = KindStatic
		site.Target = strings.TrimSpace(match[1])
		site.ProxyPass = ""
		if host := m.hostInclude(site.Target); host != "" {
			site.RootHost = host
		}
		return site
	}
	if site.ProxyPass != "" {
		site.Kind = KindProxy
		site.Target = site.ProxyPass
		return site
	}
	site.Kind = "site"
	return site
}

func hasHTTPS(body string) bool {
	if sslCertLine.MatchString(body) {
		return true
	}
	for _, match := range listenLine.FindAllStringSubmatch(body, -1) {
		if strings.Contains(match[1], "ssl") {
			return true
		}
	}
	return false
}

func firstListenPort(lines []string) string {
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if port, ok := portToken(fields[0]); ok {
			return strconv.Itoa(port)
		}
	}
	return ""
}

func (m *Manager) certExpire(body string) string {
	match := sslCertLine.FindStringSubmatch(body)
	if len(match) != 2 {
		return ""
	}
	host := m.certHostPath(strings.Trim(strings.TrimSpace(match[1]), `"'`))
	if host == "" {
		return ""
	}
	raw, err := os.ReadFile(host)
	if err != nil {
		return ""
	}
	expires, err := certificateExpiry(raw)
	if err != nil {
		return ""
	}
	return expires.UTC().Format(time.RFC3339)
}

func (m *Manager) certHostPath(containerPath string) string {
	cleaned := filepath.ToSlash(filepath.Clean(containerPath))
	if cleaned == "/www" || strings.HasPrefix(cleaned, "/www/") {
		return m.hostInclude(cleaned)
	}
	containerDir := filepath.ToSlash(filepath.Clean(m.ContainerDir))
	if containerDir != "." && containerDir != "" && (cleaned == containerDir || strings.HasPrefix(cleaned, containerDir+"/")) {
		rel := strings.TrimPrefix(strings.TrimPrefix(cleaned, containerDir), "/")
		full := filepath.Join(m.Dir, filepath.FromSlash(rel))
		return insideRoot(m.Dir, full)
	}
	if filepath.IsAbs(containerPath) {
		full := filepath.Clean(containerPath)
		if kept := insideRoot(m.Dir, full); kept != "" {
			return kept
		}
		return insideRoot(m.WWWDir, full)
	}
	return ""
}

func insideRoot(root, full string) string {
	root = filepath.Clean(root)
	full = filepath.Clean(full)
	if root == "" || root == "." {
		return ""
	}
	if full == root || strings.HasPrefix(full, root+string(os.PathSeparator)) {
		return full
	}
	return ""
}

func certificateExpiry(raw []byte) (time.Time, error) {
	rest := raw
	var fallback time.Time
	var have bool
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return time.Time{}, err
		}
		if !have {
			fallback = cert.NotAfter
			have = true
		}
		if !cert.IsCA {
			return cert.NotAfter, nil
		}
	}
	if have {
		return fallback, nil
	}
	return time.Time{}, errors.New("证书内容不合法")
}

func (m *Manager) decorate(site Site, body string) Site {
	if site.ProxyPass != "" || m == nil || m.WWWDir == "" {
		return site
	}
	for _, match := range includeLine.FindAllStringSubmatch(body, -1) {
		pattern := strings.Trim(strings.TrimSpace(match[1]), `"'`)
		hostPattern := m.hostInclude(pattern)
		if hostPattern == "" {
			continue
		}
		files, err := filepath.Glob(hostPattern)
		if err != nil {
			continue
		}
		sort.Strings(files)
		for _, file := range files {
			included, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			if found := proxyLine.FindStringSubmatch(string(included)); len(found) == 2 {
				site.ProxyPass = strings.TrimSpace(found[1])
				return site
			}
		}
	}
	return site
}

func (m *Manager) hostInclude(containerPath string) string {
	cleaned := filepath.ToSlash(filepath.Clean(containerPath))
	if cleaned != "/www" && !strings.HasPrefix(cleaned, "/www/") {
		return ""
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(cleaned, "/www"), "/")
	full := filepath.Join(m.WWWDir, filepath.FromSlash(rel))
	root := filepath.Clean(m.WWWDir)
	if full != root && !strings.HasPrefix(full, root+string(os.PathSeparator)) {
		return ""
	}
	return full
}

func (m *Manager) prepare(name string) (string, error) {
	name, err := normalizeName(name)
	if err != nil {
		return "", err
	}
	if _, _, err := m.resolve(name); err == nil {
		return "", errors.New("站点已存在")
	} else if !strings.Contains(err.Error(), "站点不存在") {
		return "", err
	}
	return name, nil
}

func (m *Manager) ensureCerts(name string, spec Spec) error {
	if !spec.HTTPS {
		return nil
	}
	if strings.TrimSpace(spec.Cert) == "" && strings.TrimSpace(spec.Key) == "" {
		if _, err := os.Stat(m.certPath(name)); err != nil {
			return errors.New("开启 HTTPS 时必须填写证书和私钥")
		}
		if _, err := os.Stat(m.keyPath(name)); err != nil {
			return errors.New("开启 HTTPS 时必须填写证书和私钥")
		}
		return nil
	}
	return m.writeCerts(name, spec)
}

func (m *Manager) writeCerts(name string, spec Spec) error {
	if !spec.HTTPS {
		return nil
	}
	if strings.TrimSpace(spec.Cert) == "" || strings.TrimSpace(spec.Key) == "" {
		return errors.New("开启 HTTPS 时必须填写证书和私钥")
	}
	if err := os.WriteFile(m.certPath(name), []byte(spec.Cert), 0o644); err != nil {
		return err
	}
	return os.WriteFile(m.keyPath(name), []byte(spec.Key), 0o600)
}

func (m *Manager) staticPaths(name string) (string, string, error) {
	name, err := normalizeName(name)
	if err != nil {
		return "", "", err
	}
	return m.resolveStaticRoot(name, filepath.Join(m.WWWDir, "sites", name, "index"))
}

// resolveStaticRoot maps a host directory under WWWDir to the OpenResty /www path.
// Empty rootHost uses the default sites/<name>/index layout.
func (m *Manager) resolveStaticRoot(name, rootHost string) (string, string, error) {
	name, err := normalizeName(name)
	if err != nil {
		return "", "", err
	}
	www := filepath.Clean(m.WWWDir)
	if www == "" || www == "." {
		return "", "", errors.New("网站根目录未配置")
	}
	host := strings.TrimSpace(rootHost)
	if host == "" {
		host = filepath.Join(www, "sites", name, "index")
	} else {
		host = filepath.Clean(host)
		if !filepath.IsAbs(host) {
			host = filepath.Clean(filepath.Join(www, host))
		}
	}
	if host == www {
		return "", "", errors.New("网站目录不能是 www 根目录")
	}
	if !strings.HasPrefix(host, www+string(os.PathSeparator)) {
		return "", "", fmt.Errorf("网站目录必须在 %s 下", www)
	}
	rel, err := filepath.Rel(www, host)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", "", errors.New("网站目录不合法")
	}
	return host, "/www/" + filepath.ToSlash(rel), nil
}

func (m *Manager) removeManagedStatic(name, body string) {
	if !strings.Contains(body, marker) {
		return
	}
	host, container, err := m.staticPaths(name)
	if err != nil || !strings.Contains(body, "root "+container+";") {
		return
	}
	_ = os.RemoveAll(filepath.Dir(host))
}

func (m *Manager) portBusy(proto string, port int, except string) (bool, error) {
	want := fmt.Sprintf("%s:%d", proto, port)
	for _, dir := range []string{m.Dir, m.StreamDir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false, err
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".conf") {
				continue
			}
			if except != "" {
				if name, _, ok := splitFile(entry.Name()); ok && name == except {
					continue
				}
			}
			body, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				return false, err
			}
			for _, match := range listenLine.FindAllStringSubmatch(string(body), -1) {
				if listenKey(match[1]) == want {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func listenKey(line string) string {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	port, ok := portToken(fields[0])
	if !ok {
		return ""
	}
	proto := "tcp"
	for _, field := range fields[1:] {
		if field == "udp" {
			proto = "udp"
		}
	}
	return proto + ":" + strconv.Itoa(port)
}

func portToken(token string) (int, bool) {
	if strings.Contains(token, ":") {
		_, value, err := net.SplitHostPort(token)
		if err != nil {
			return 0, false
		}
		token = value
	}
	port, err := strconv.Atoi(token)
	if err != nil || port < 1 || port > 65535 {
		return 0, false
	}
	return port, true
}

func normalizePort(raw string) (int, error) {
	port, ok := portToken(strings.TrimSpace(raw))
	if !ok {
		return 0, errors.New("监听端口不合法")
	}
	return port, nil
}

func normalizeAddr(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	host, port, err := net.SplitHostPort(raw)
	if err != nil || host == "" || strings.ContainsAny(raw, " \t\r\n;{}$`") {
		return "", errors.New("上游地址须是 主机:端口")
	}
	if _, ok := portToken(port); !ok {
		return "", errors.New("上游地址须是 主机:端口")
	}
	return raw, nil
}

func normalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !namePattern.MatchString(name) || strings.Contains(name, "..") {
		return "", errors.New("域名不合法")
	}
	return name, nil
}

func normalizeUpstream(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("上游地址须是 http://主机:端口")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || strings.ContainsAny(raw, " \t\r\n;{}") {
		return "", errors.New("上游地址不合法")
	}
	return raw, nil
}

func splitFile(file string) (string, bool, bool) {
	switch {
	case strings.HasSuffix(file, ".conf.disabled"):
		return strings.TrimSuffix(file, ".conf.disabled"), false, true
	case strings.HasSuffix(file, ".conf"):
		return strings.TrimSuffix(file, ".conf"), true, true
	default:
		return "", false, false
	}
}

func (m *Manager) resolve(name string) (string, bool, error) {
	name, err := normalizeName(name)
	if err != nil {
		return "", false, err
	}
	for _, dir := range []string{m.Dir, m.StreamDir} {
		enabled := filepath.Join(dir, name+".conf")
		if _, err := os.Stat(enabled); err == nil {
			return enabled, true, nil
		}
		disabled := filepath.Join(dir, name+".conf.disabled")
		if _, err := os.Stat(disabled); err == nil {
			return disabled, false, nil
		}
	}
	return "", false, errors.New("站点不存在")
}

func (m *Manager) confPath(name string) string {
	return filepath.Join(m.Dir, name+".conf")
}

func (m *Manager) disabledPath(name string) string {
	return filepath.Join(m.Dir, name+".conf.disabled")
}

func (m *Manager) certPath(name string) string {
	return filepath.Join(m.Dir, name+".fullchain.pem")
}

func (m *Manager) keyPath(name string) string {
	return filepath.Join(m.Dir, name+".privkey.pem")
}

type CertSnapshot struct {
	Cert    []byte
	Key     []byte
	HasCert bool
	HasKey  bool
}

func (m *Manager) ListSiteCerts() ([]CertInfo, error) {
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []CertInfo
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".fullchain.pem") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".fullchain.pem")
		if name == "" {
			continue
		}
		if _, err := os.Stat(m.keyPath(name)); err != nil {
			continue
		}
		info := CertInfo{
			ID:     "site:" + name,
			Domain: name,
			Source: "site",
			Label:  name + "（站点证书）",
		}
		if raw, err := os.ReadFile(m.certPath(name)); err == nil {
			if expires, err := certificateExpiry(raw); err == nil {
				info.NotAfter = expires.UTC().Format(time.RFC3339)
			}
			if host := leafCommonName(raw); host != "" && host != name {
				info.Domain = host
				info.Label = host + "（站点 " + name + "）"
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out, nil
}

func (m *Manager) LoadSiteCert(name string) (cert, key []byte, err error) {
	name, err = normalizeName(name)
	if err != nil {
		return nil, nil, err
	}
	cert, err = os.ReadFile(m.certPath(name))
	if err != nil {
		return nil, nil, errors.New("没有找到该站点证书")
	}
	key, err = os.ReadFile(m.keyPath(name))
	if err != nil {
		return nil, nil, errors.New("没有找到该站点私钥")
	}
	return cert, key, nil
}

func leafCommonName(certPEM []byte) string {
	rest := certPEM
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return ""
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return ""
		}
		if cert.IsCA {
			continue
		}
		if len(cert.DNSNames) > 0 {
			return cert.DNSNames[0]
		}
		return cert.Subject.CommonName
	}
}

func (m *Manager) SnapshotCerts(name string) CertSnapshot {
	name, err := normalizeName(name)
	if err != nil {
		return CertSnapshot{}
	}
	snap := CertSnapshot{}
	if raw, err := os.ReadFile(m.certPath(name)); err == nil {
		snap.Cert = raw
		snap.HasCert = true
	}
	if raw, err := os.ReadFile(m.keyPath(name)); err == nil {
		snap.Key = raw
		snap.HasKey = true
	}
	return snap
}

func (m *Manager) RestoreCerts(name string, snap CertSnapshot) error {
	name, err := normalizeName(name)
	if err != nil {
		return err
	}
	if snap.HasCert {
		if err := os.WriteFile(m.certPath(name), snap.Cert, 0o644); err != nil {
			return err
		}
	} else {
		_ = os.Remove(m.certPath(name))
	}
	if snap.HasKey {
		if err := os.WriteFile(m.keyPath(name), snap.Key, 0o600); err != nil {
			return err
		}
	} else {
		_ = os.Remove(m.keyPath(name))
	}
	return nil
}
