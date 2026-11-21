package gateway

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Options are the per-site settings edited in the gateway dialog.
// Zero values are filled by normalize so a new site matches the previous built-in behavior.
type Options struct {
	Aliases       string `json:"aliases,omitempty"`
	BodySize      string `json:"bodySize,omitempty"`
	ConnectSec    int    `json:"connectSec,omitempty"`
	SendSec       int    `json:"sendSec,omitempty"`
	ReadSec       int    `json:"readSec,omitempty"`
	IdleSec       int    `json:"idleSec,omitempty"`
	Websocket     bool   `json:"websocket,omitempty"`
	Paths         string `json:"paths,omitempty"`
	ReqHeaders    string `json:"reqHeaders,omitempty"`
	RespHeaders   string `json:"respHeaders,omitempty"`
	AuthUser      string `json:"authUser,omitempty"`
	AuthPass      string `json:"authPass,omitempty"`
	AuthHash      string `json:"authHash,omitempty"`
	AuthOn        bool   `json:"authOn,omitempty"`
	Allow         string `json:"allow,omitempty"`
	SPA           bool   `json:"spa,omitempty"`
	AutoIndex     bool   `json:"autoIndex,omitempty"`
	ExpiresDays   int    `json:"expiresDays,omitempty"`
	Index         string `json:"index,omitempty"`
	BindLocal     bool   `json:"bindLocal,omitempty"`
	ProxyProtocol bool   `json:"proxyProtocol,omitempty"`
	HSTS          bool   `json:"hsts,omitempty"`
	Extra         string `json:"extra,omitempty"`
}

type route struct {
	mode     string // prefix (default), exact, regex, iregex
	path     string
	upstream string
}

const (
	pathModePrefix = "prefix"
	pathModeExact  = "exact"
	pathModeRegex  = "regex"
	pathModeIRegex = "iregex"
)

var (
	optsLine     = regexp.MustCompile(`(?m)^# litepanel-opts[ \t]+(\{.*\})[ \t]*$`)
	bodySizePat  = regexp.MustCompile(`(?i)^[1-9][0-9]{0,3}[kmg]?$`)
	headerName   = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	headerValue  = regexp.MustCompile(`^[A-Za-z0-9_ .:/$@%+=-]{1,200}$`)
	indexName    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	pathPat      = regexp.MustCompile(`^/[A-Za-z0-9._~/-]*$`)
	regexPathPat = regexp.MustCompile(`^[A-Za-z0-9._~/^$*+?|()[\]\\-]{1,128}$`)
	authUserPat  = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
	apr1Alphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

func prepareOptions(kind, primary string, next *Options, prev Options) (Options, error) {
	opt := prev
	if next != nil {
		opt = *next
		opt.AuthHash = ""
	}
	if err := opt.normalize(kind, primary); err != nil {
		return Options{}, err
	}
	if next != nil {
		if err := opt.applyAuth(prev, next.AuthPass); err != nil {
			return Options{}, err
		}
	}
	opt.AuthPass = ""
	opt.AuthOn = false
	return opt, nil
}

func (o *Options) normalize(kind, primary string) error {
	var err error
	if o.Aliases, err = cleanAliases(o.Aliases, primary); err != nil {
		return err
	}
	if o.Allow, err = cleanAllow(o.Allow); err != nil {
		return err
	}
	if o.Extra, err = cleanExtra(o.Extra); err != nil {
		return err
	}
	switch kind {
	case KindStatic:
		return o.normalizeStatic()
	case KindStream:
		return o.normalizeStream()
	default:
		return o.normalizeProxy()
	}
}

func (o *Options) normalizeProxy() error {
	o.SPA = false
	o.AutoIndex = false
	o.Index = ""
	o.BindLocal = false
	o.ProxyProtocol = false
	o.IdleSec = 0
	return o.normalizeHTTP(true)
}

func (o *Options) normalizeStatic() error {
	o.BindLocal = false
	o.ProxyProtocol = false
	o.IdleSec = 0
	if err := o.normalizeHTTP(false); err != nil {
		return err
	}
	paths, err := cleanPaths(o.Paths)
	if err != nil {
		return err
	}
	o.Paths = paths
	if o.Paths != "" {
		if o.ConnectSec, err = fillSec(o.ConnectSec, 60); err != nil {
			return err
		}
		if o.SendSec, err = fillSec(o.SendSec, 60); err != nil {
			return err
		}
		if o.ReadSec, err = fillSec(o.ReadSec, 3600); err != nil {
			return err
		}
		if o.ReqHeaders, err = cleanHeaders(o.ReqHeaders); err != nil {
			return err
		}
	} else {
		o.Websocket = false
		o.ReqHeaders = ""
		o.ConnectSec = 0
		o.SendSec = 0
		o.ReadSec = 0
	}
	index, err := cleanIndex(o.Index)
	if err != nil {
		return err
	}
	o.Index = index
	return nil
}

func (o *Options) normalizeStream() error {
	o.Aliases = ""
	o.BodySize = ""
	o.SendSec = 0
	o.ReadSec = 0
	o.Websocket = false
	o.Paths = ""
	o.ReqHeaders = ""
	o.RespHeaders = ""
	o.AuthUser = ""
	o.AuthPass = ""
	o.AuthHash = ""
	o.SPA = false
	o.AutoIndex = false
	o.ExpiresDays = 0
	o.Index = ""
	o.HSTS = false
	var err error
	if o.ConnectSec, err = fillSec(o.ConnectSec, 10); err != nil {
		return err
	}
	if o.IdleSec, err = fillSec(o.IdleSec, 3600); err != nil {
		return err
	}
	return nil
}

func (o *Options) normalizeHTTP(proxy bool) error {
	body, err := cleanBody(o.BodySize)
	if err != nil {
		return err
	}
	o.BodySize = body
	if o.ExpiresDays < 0 || o.ExpiresDays > 365 {
		return errors.New("缓存天数须在 0 到 365 之间")
	}
	if o.RespHeaders, err = cleanHeaders(o.RespHeaders); err != nil {
		return err
	}
	if !proxy {
		return nil
	}
	if o.ConnectSec, err = fillSec(o.ConnectSec, 60); err != nil {
		return err
	}
	if o.SendSec, err = fillSec(o.SendSec, 60); err != nil {
		return err
	}
	if o.ReadSec, err = fillSec(o.ReadSec, 3600); err != nil {
		return err
	}
	if o.Paths, err = cleanPaths(o.Paths); err != nil {
		return err
	}
	o.ReqHeaders, err = cleanHeaders(o.ReqHeaders)
	return err
}

func (o *Options) applyAuth(prev Options, password string) error {
	password = strings.TrimSpace(password)
	if o.AuthUser == "" {
		if password != "" {
			return errors.New("请填写登录用户名")
		}
		o.AuthHash = ""
		o.AuthPass = ""
		return nil
	}
	if !authUserPat.MatchString(o.AuthUser) {
		return errors.New("登录用户名不合法")
	}
	if password == "" {
		if prev.AuthUser == o.AuthUser && prev.AuthHash != "" {
			o.AuthHash = prev.AuthHash
			return nil
		}
		return errors.New("请填写登录密码")
	}
	if len(password) > 128 {
		return errors.New("登录密码过长")
	}
	hash, err := apr1Hash(password)
	if err != nil {
		return err
	}
	o.AuthHash = hash
	o.AuthPass = ""
	return nil
}

func (m *Manager) writeAuth(name string, opt Options) error {
	if m == nil || m.Dir == "" || name == "" {
		return nil
	}
	path := filepath.Join(m.Dir, name+".auth")
	if opt.AuthUser == "" || opt.AuthHash == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(path, []byte(opt.AuthUser+":"+opt.AuthHash+"\n"), 0o600)
}

func (m *Manager) removeAuth(name string) {
	if m == nil || m.Dir == "" || name == "" {
		return
	}
	_ = os.Remove(filepath.Join(m.Dir, name+".auth"))
}

func (m *Manager) SyncAuth(name string) error {
	site, err := m.Get(name)
	if err != nil {
		return err
	}
	if site.Kind == KindStream {
		m.removeAuth(site.Name)
		return nil
	}
	return m.writeAuth(site.Name, site.Options)
}

func (m *Manager) authFile(name string) string {
	return filepath.ToSlash(filepath.Join(m.ContainerDir, name+".auth"))
}

func parseOptions(body string) Options {
	match := optsLine.FindStringSubmatch(body)
	if len(match) != 2 {
		return Options{}
	}
	var opt Options
	if json.Unmarshal([]byte(match[1]), &opt) != nil {
		return Options{}
	}
	opt.AuthPass = ""
	opt.AuthOn = false
	return opt
}

func optsComment(opt Options) string {
	opt.AuthPass = ""
	opt.AuthOn = false
	raw, err := json.Marshal(opt)
	if err != nil || string(raw) == "{}" {
		return ""
	}
	return "# litepanel-opts " + string(raw) + "\n"
}

func cleanAliases(raw, primary string) (string, error) {
	raw = strings.ReplaceAll(raw, ",", " ")
	seen := map[string]bool{}
	if primary != "" {
		seen[primary] = true
	}
	var out []string
	for _, field := range strings.Fields(raw) {
		token := field
		if strings.HasPrefix(token, "*.") {
			token = token[2:]
		}
		if !namePattern.MatchString(token) || strings.Contains(field, "..") {
			return "", errors.New("域名别名不合法")
		}
		if seen[field] {
			continue
		}
		seen[field] = true
		out = append(out, field)
		if len(out) > 16 {
			return "", errors.New("域名别名过多")
		}
	}
	return strings.Join(out, " "), nil
}

func cleanAllow(raw string) (string, error) {
	fields := strings.Fields(raw)
	if len(fields) > 32 {
		return "", errors.New("来源地址过多")
	}
	for _, field := range fields {
		if net.ParseIP(field) != nil {
			continue
		}
		if _, _, err := net.ParseCIDR(field); err != nil {
			return "", errors.New("来源地址须是 IP 或网段")
		}
	}
	return strings.Join(fields, " "), nil
}

var (
	extraBannedExact = map[string]struct{}{
		"include": {}, "load_module": {}, "perl": {}, "perl_require": {}, "perl_modules": {},
		"ssl_password_file": {}, "auth_jwt": {}, "auth_jwt_key_file": {},
		"proxy_pass": {}, "grpc_pass": {}, "fastcgi_pass": {}, "uwsgi_pass": {}, "scgi_pass": {},
		"root": {}, "alias": {}, "try_files": {},
		"listen": {}, "server_name": {}, "ssl_certificate": {}, "ssl_certificate_key": {},
	}
	extraBannedPrefix = []string{"lua_", "js_", "wasm_", "content_by_", "access_by_", "rewrite_by_", "header_filter_by_", "body_filter_by_", "log_by_", "init_by_", "set_by_"}
)

func cleanExtra(raw string) (string, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 4000 || strings.ContainsRune(raw, 0) {
		return "", errors.New("附加配置过长")
	}
	if strings.Contains(raw, "litepanel-") {
		return "", errors.New("附加配置不合法")
	}
	depth := 0
	for _, line := range strings.Split(raw, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		plain := unquoted(trim)
		lower := strings.ToLower(plain)
		if (strings.Contains(lower, "server") || strings.Contains(lower, "http") || strings.Contains(lower, "stream") || strings.Contains(lower, "events") || strings.Contains(lower, "location")) && strings.Contains(plain, "{") {
			return "", errors.New("附加配置不能再写 server / location 等块")
		}
		if dir := extraDirective(plain); dir != "" {
			if _, bad := extraBannedExact[dir]; bad {
				return "", fmt.Errorf("附加配置不允许使用 %s", dir)
			}
			for _, prefix := range extraBannedPrefix {
				if strings.HasPrefix(dir, prefix) {
					return "", fmt.Errorf("附加配置不允许使用 %s", dir)
				}
			}
		}
		depth += braceDelta(plain)
		if depth < 0 {
			return "", errors.New("附加配置的括号不匹配")
		}
	}
	if depth != 0 {
		return "", errors.New("附加配置的括号不匹配")
	}
	return raw, nil
}

func extraDirective(plain string) string {
	fields := strings.Fields(strings.TrimSpace(plain))
	if len(fields) == 0 {
		return ""
	}
	name := strings.ToLower(fields[0])
	return strings.TrimSuffix(name, ";")
}

func unquoted(line string) string {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if c == quote && line[i-1] != '\\' {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func braceDelta(line string) int {
	delta := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '{':
			delta++
		case '}':
			delta--
		}
	}
	return delta
}

func cleanBody(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "50m", nil
	}
	if !bodySizePat.MatchString(raw) {
		return "", errors.New("上传大小不合法，例如 50m")
	}
	return strings.ToLower(raw), nil
}

func fillSec(value, fallback int) (int, error) {
	if value == 0 {
		value = fallback
	}
	if value < 1 || value > 86400 {
		return 0, errors.New("超时须在 1 到 86400 秒之间")
	}
	return value, nil
}

func cleanIndex(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "index.html index.htm", nil
	}
	fields := strings.Fields(raw)
	if len(fields) > 8 {
		return "", errors.New("默认首页过多")
	}
	for _, field := range fields {
		if !indexName.MatchString(field) {
			return "", errors.New("默认首页名称不合法")
		}
	}
	return strings.Join(fields, " "), nil
}

func normalizePathMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", pathModePrefix:
		return pathModePrefix, true
	case pathModeExact, "=", "exact_match":
		return pathModeExact, true
	case pathModeRegex, "~":
		return pathModeRegex, true
	case pathModeIRegex, "~*":
		return pathModeIRegex, true
	default:
		return "", false
	}
}

func isPathModeToken(tok string) bool {
	_, ok := normalizePathMode(tok)
	if !ok {
		return false
	}
	// bare path "/api/" must not be treated as a mode token
	return !strings.HasPrefix(strings.TrimSpace(tok), "/")
}

func parsePathFields(fields []string) (mode, path, upstream string, strip bool, err error) {
	if len(fields) < 2 || len(fields) > 4 {
		return "", "", "", false, errors.New("路径转发须写成 [模式] /路径 http://主机:端口 ，可选 strip")
	}
	mode = pathModePrefix
	rest := fields
	if isPathModeToken(rest[0]) && !strings.HasPrefix(rest[0], "/") {
		if len(rest) < 3 {
			return "", "", "", false, errors.New("路径转发须写成 模式 /路径 http://主机:端口 ，可选 strip")
		}
		mode, _ = normalizePathMode(rest[0])
		rest = rest[1:]
	}
	if len(rest) != 2 && len(rest) != 3 {
		return "", "", "", false, errors.New("路径转发须写成 [模式] /路径 http://主机:端口 ，可选 strip")
	}
	path, upstream = rest[0], rest[1]
	if len(rest) == 3 {
		if !strings.EqualFold(rest[2], "strip") {
			return "", "", "", false, errors.New("路径转发最后一段只支持 strip")
		}
		strip = true
	}
	return mode, path, upstream, strip, nil
}

func validateRoutePath(mode, path string) error {
	if path == "" || path == "/" || strings.Contains(path, "..") {
		return errors.New("转发路径不合法")
	}
	switch mode {
	case pathModeRegex, pathModeIRegex:
		if !regexPathPat.MatchString(path) || strings.ContainsAny(path, ";{}`'\"") {
			return errors.New("正则路径不合法")
		}
	default:
		if !pathPat.MatchString(path) {
			return errors.New("转发路径不合法")
		}
	}
	return nil
}

func cleanPaths(raw string) (string, error) {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		mode, path, upstream, strip, err := parsePathFields(strings.Fields(line))
		if err != nil {
			return "", err
		}
		if err := validateRoutePath(mode, path); err != nil {
			return "", err
		}
		if strip && mode != pathModePrefix {
			return "", errors.New("去前缀仅支持前缀模式")
		}
		normalized, err := normalizeUpstream(upstream)
		if err != nil {
			return "", err
		}
		if strip && !strings.HasSuffix(normalized, "/") {
			normalized += "/"
		}
		if mode == pathModePrefix {
			lines = append(lines, path+" "+normalized)
		} else {
			lines = append(lines, mode+" "+path+" "+normalized)
		}
		if len(lines) > 16 {
			return "", errors.New("路径转发过多")
		}
	}
	return strings.Join(lines, "\n"), nil
}

func splitRoutes(raw string) []route {
	var routes []route
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		mode, path, upstream, _, err := parsePathFields(strings.Fields(line))
		if err != nil {
			continue
		}
		routes = append(routes, route{mode: mode, path: path, upstream: upstream})
	}
	return routes
}

func locationMatch(mode, path string) string {
	switch mode {
	case pathModeExact:
		return "= " + path
	case pathModeRegex:
		return "~ " + path
	case pathModeIRegex:
		return "~* " + path
	default:
		return "^~ " + path
	}
}

func cleanHeaders(raw string) (string, error) {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return "", errors.New("头信息须写成 名称: 值")
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if !headerName.MatchString(name) || !headerValue.MatchString(value) {
			return "", errors.New("头信息不合法")
		}
		lines = append(lines, name+": "+value)
		if len(lines) > 20 {
			return "", errors.New("请求头过多")
		}
	}
	return strings.Join(lines, "\n"), nil
}

func headerPairs(raw string) [][2]string {
	var pairs [][2]string
	for _, line := range strings.Split(raw, "\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name == "" || value == "" {
			continue
		}
		pairs = append(pairs, [2]string{name, value})
	}
	return pairs
}

func allowBlock(allow, indent string) string {
	if strings.TrimSpace(allow) == "" {
		return ""
	}
	var b strings.Builder
	for _, ip := range strings.Fields(allow) {
		fmt.Fprintf(&b, "%sallow %s;\n", indent, ip)
	}
	fmt.Fprintf(&b, "%sdeny all;\n", indent)
	return b.String()
}

func authBlock(opt Options, file, indent string) string {
	if opt.AuthUser == "" || opt.AuthHash == "" || file == "" {
		return ""
	}
	return fmt.Sprintf("%sauth_basic \"登录\";\n%sauth_basic_user_file %s;\n", indent, indent, file)
}

func responseHeaders(opt Options, https bool, indent string) string {
	var b strings.Builder
	for _, pair := range headerPairs(opt.RespHeaders) {
		fmt.Fprintf(&b, "%sadd_header %s \"%s\" always;\n", indent, pair[0], pair[1])
	}
	if https && opt.HSTS {
		fmt.Fprintf(&b, "%sadd_header Strict-Transport-Security \"max-age=15552000\" always;\n", indent)
	}
	return b.String()
}

func extraBlock(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(raw, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		b.WriteString("    " + trim + "\n")
	}
	return b.String()
}

func proxyPassTarget(upstream string) string {
	_, port, scheme, ok := dynamicHTTP(upstream)
	if !ok {
		return upstream
	}
	parsed, err := url.Parse(upstream)
	if err != nil {
		return scheme + "://$upstream_host:" + port
	}
	target := scheme + "://$upstream_host:" + port
	path := parsed.EscapedPath()
	switch {
	case path != "" && path != "/":
		target += path
	case strings.HasSuffix(strings.TrimSpace(upstream), "/"):
		target += "/"
	}
	return target
}

func upstreamWantsStrip(upstream string) bool {
	parsed, err := url.Parse(strings.TrimSpace(upstream))
	if err != nil {
		return strings.HasSuffix(strings.TrimSpace(upstream), "/")
	}
	path := parsed.EscapedPath()
	if path == "" {
		return strings.HasSuffix(strings.TrimSpace(upstream), "/")
	}
	return path == "/" || strings.HasSuffix(path, "/")
}

func upstreamOrigin(upstream string) string {
	parsed, err := url.Parse(strings.TrimSpace(upstream))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimRight(strings.TrimSpace(upstream), "/")
	}
	host := parsed.Hostname()
	port := parsed.Port()
	if port == "" {
		port = "80"
		if parsed.Scheme == "https" {
			port = "443"
		}
	}
	if _, _, _, ok := dynamicHTTP(upstream); ok {
		return parsed.Scheme + "://$upstream_host:" + port
	}
	if strings.Contains(host, ":") {
		return parsed.Scheme + "://[" + host + "]:" + port
	}
	return parsed.Scheme + "://" + host + ":" + port
}

func proxyStripPrefix(loc string) string {
	loc = strings.TrimSpace(loc)
	if loc == "/" || loc == "" {
		return ""
	}
	return strings.TrimSuffix(loc, "/")
}

func proxyInner(upstream string, opt Options, authFile string) string {
	return proxyInnerAt("", upstream, opt, authFile)
}

func proxyInnerAt(loc, upstream string, opt Options, authFile string) string {
	var b strings.Builder
	strip := loc != "" && loc != "/" && upstreamWantsStrip(upstream)
	origin := upstreamOrigin(upstream)
	if name, _, _, ok := dynamicHTTP(upstream); ok {
		fmt.Fprintf(&b, "        resolver 127.0.0.11 valid=10s ipv6=off;\n        set $upstream_host %s;\n", name)
		if strip {
			prefix := proxyStripPrefix(loc)
			fmt.Fprintf(&b, "        rewrite ^%s(/.*)$ $1 break;\n", prefix)
			fmt.Fprintf(&b, "        proxy_pass %s;\n", origin)
		} else {
			fmt.Fprintf(&b, "        proxy_pass %s;\n", proxyPassTarget(upstream))
		}
	} else if strip {
		prefix := proxyStripPrefix(loc)
		fmt.Fprintf(&b, "        rewrite ^%s(/.*)$ $1 break;\n", prefix)
		fmt.Fprintf(&b, "        proxy_pass %s;\n", origin)
	} else {
		fmt.Fprintf(&b, "        proxy_pass %s;\n", upstream)
	}
	b.WriteString(`        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
`)
	if opt.Websocket {
		b.WriteString("        proxy_set_header Connection \"upgrade\";\n        proxy_buffering off;\n")
	} else {
		b.WriteString("        proxy_set_header Connection \"\";\n")
	}
	for _, pair := range headerPairs(opt.ReqHeaders) {
		fmt.Fprintf(&b, "        proxy_set_header %s \"%s\";\n", pair[0], pair[1])
	}
	b.WriteString(authBlock(opt, authFile, "        "))
	b.WriteString(allowBlock(opt.Allow, "        "))
	fmt.Fprintf(&b, "        proxy_connect_timeout %ds;\n        proxy_send_timeout %ds;\n        proxy_read_timeout %ds;\n", opt.ConnectSec, opt.SendSec, opt.ReadSec)
	return b.String()
}

func (m *Manager) proxyApp(name, upstream string, https bool, opt Options) string {
	file := ""
	if opt.AuthUser != "" && opt.AuthHash != "" {
		file = m.authFile(name)
	}
	var b strings.Builder
	write := func(path, up string, expires int) {
		fmt.Fprintf(&b, "    location %s {\n", path)
		if expires > 0 {
			fmt.Fprintf(&b, "        expires %dd;\n", expires)
			b.WriteString(responseHeaders(opt, https, "        "))
		}
		b.WriteString(proxyInnerAt(path, up, opt, file))
		b.WriteString("    }\n")
	}
	write("/", upstream, 0)
	for _, item := range splitRoutes(opt.Paths) {
		fmt.Fprintf(&b, "    location %s {\n", locationMatch(item.mode, item.path))
		loc := item.path
		if item.mode != pathModePrefix {
			loc = "" // exact/regex 不做去前缀 rewrite
		}
		b.WriteString(proxyInnerAt(loc, item.upstream, opt, file))
		b.WriteString("    }\n")
	}
	if opt.ExpiresDays > 0 {
		b.WriteString("    location ~* \\.(?:css|js|mjs|png|jpg|jpeg|gif|svg|ico|webp|woff2)$ {\n")
		fmt.Fprintf(&b, "        expires %dd;\n", opt.ExpiresDays)
		b.WriteString(responseHeaders(opt, https, "        "))
		b.WriteString(proxyInnerAt("/", upstream, opt, file))
		b.WriteString("    }\n")
	}
	return b.String()
}

func spaNoCacheHeaders(indent string) string {
	return fmt.Sprintf(`%sadd_header Cache-Control "no-cache, no-store, must-revalidate";
%sadd_header Pragma "no-cache";
%sadd_header Expires "0";
`, indent, indent, indent)
}

func staticApp(root string, https bool, opt Options, authFile string) string {
	tryFiles := "$uri $uri/ =404"
	if opt.SPA {
		tryFiles = "$uri $uri/ /index.html"
	}
	index := opt.Index
	if index == "" {
		index = "index.html index.htm"
	}
	auto := ""
	if opt.AutoIndex {
		auto = "        autoindex on;\n"
	}
	guard := authBlock(opt, authFile, "        ") + allowBlock(opt.Allow, "        ")
	var b strings.Builder
	fmt.Fprintf(&b, "    root %s;\n    index %s;\n", root, index)
	// prefix 默认 ^~，避免 /prod-api/.../avatar.png 被静态资源正则抢走。
	for _, item := range splitRoutes(opt.Paths) {
		fmt.Fprintf(&b, "    location %s {\n", locationMatch(item.mode, item.path))
		loc := item.path
		if item.mode != pathModePrefix {
			loc = ""
		}
		b.WriteString(proxyInnerAt(loc, item.upstream, opt, authFile))
		b.WriteString("    }\n")
	}
	if opt.ExpiresDays > 0 {
		fmt.Fprintf(&b, "    location ~* \\.(?:css|js|mjs|png|jpg|jpeg|gif|svg|ico|webp|woff2|ttf|eot)$ {\n        expires %dd;\n        add_header Cache-Control \"public, immutable\";\n%s%s    }\n", opt.ExpiresDays, responseHeaders(opt, https, "        "), guard)
	}
	if opt.SPA {
		fmt.Fprintf(&b, "    location = /index.html {\n%s%s    }\n", guard, spaNoCacheHeaders("        "))
	}
	htmlHeaders := ""
	if opt.SPA {
		htmlHeaders = spaNoCacheHeaders("        ")
	}
	fmt.Fprintf(&b, "    location / {\n%s%s%s        try_files %s;\n    }\n", guard, auto, htmlHeaders, tryFiles)
	if opt.SPA {
		b.WriteString("    error_page 404 /index.html;\n")
	} else {
		b.WriteString("    error_page 404 /404.html;\n")
	}
	b.WriteString("    error_page 500 502 503 504 /50x.html;\n")
	b.WriteString("    location = /404.html {\n" + guard + "    }\n")
	b.WriteString("    location = /50x.html {\n" + guard + "    }\n")
	return b.String()
}

func listenSuffix(proto string, proxyProtocol bool) string {
	var parts []string
	if proto == "udp" {
		parts = append(parts, "udp")
	}
	if proxyProtocol {
		parts = append(parts, "proxy_protocol")
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

func streamListen(proto string, port int, opt Options) string {
	suffix := listenSuffix(proto, opt.ProxyProtocol)
	if opt.BindLocal {
		return fmt.Sprintf("    listen 127.0.0.1:%d%s;\n    listen [::1]:%d%s;\n", port, suffix, port, suffix)
	}
	return fmt.Sprintf("    listen %d%s;\n    listen [::]:%d%s;\n", port, suffix, port, suffix)
}

func streamTarget(upstream string) string {
	if host, port, err := net.SplitHostPort(upstream); err == nil && net.ParseIP(host) == nil && namePattern.MatchString(host) {
		return fmt.Sprintf("    resolver 127.0.0.11 valid=10s ipv6=off;\n    set $upstream_host %s;\n    proxy_pass $upstream_host:%s;\n", host, port)
	}
	return "    proxy_pass " + upstream + ";\n"
}

func renderStream(proto string, port int, upstream string, opt Options) string {
	return fmt.Sprintf(`%sserver {
%s%s%s    proxy_connect_timeout %ds;
    proxy_timeout %ds;
%s}
`, "# "+marker+"\n"+optsComment(opt), streamListen(proto, port, opt), allowBlock(opt.Allow, "    "), streamTarget(upstream), opt.ConnectSec, opt.IdleSec, extraBlock(opt.Extra))
}

func apr1Hash(password string) (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	salt := make([]byte, 8)
	for i, b := range buf {
		salt[i] = apr1Alphabet[int(b)%len(apr1Alphabet)]
	}
	return apr1(password, string(salt)), nil
}

func apr1(password, salt string) string {
	if len(salt) > 8 {
		salt = salt[:8]
	}
	const magic = "$apr1$"
	mix := md5.Sum([]byte(password + salt + password))
	h := md5.New()
	h.Write([]byte(password))
	h.Write([]byte(magic))
	h.Write([]byte(salt))
	for n := len(password); n > 0; n -= 16 {
		if n > 16 {
			h.Write(mix[:])
		} else {
			h.Write(mix[:n])
		}
	}
	for i := len(password); i > 0; i >>= 1 {
		if i&1 == 1 {
			h.Write([]byte{0})
		} else {
			h.Write([]byte{password[0]})
		}
	}
	final := h.Sum(nil)
	pw := []byte(password)
	for i := 0; i < 1000; i++ {
		h.Reset()
		if i&1 == 1 {
			h.Write(pw)
		} else {
			h.Write(final)
		}
		if i%3 != 0 {
			h.Write([]byte(salt))
		}
		if i%7 != 0 {
			h.Write(pw)
		}
		if i&1 == 1 {
			h.Write(final)
		} else {
			h.Write(pw)
		}
		final = h.Sum(nil)
	}
	return magic + salt + "$" + apr1Encode(final)
}

func apr1Encode(final []byte) string {
	var out strings.Builder
	write := func(v uint32, n int) {
		for n > 0 {
			out.WriteByte(apr1Alphabet[v&0x3f])
			v >>= 6
			n--
		}
	}
	write(uint32(final[0])<<16|uint32(final[6])<<8|uint32(final[12]), 4)
	write(uint32(final[1])<<16|uint32(final[7])<<8|uint32(final[13]), 4)
	write(uint32(final[2])<<16|uint32(final[8])<<8|uint32(final[14]), 4)
	write(uint32(final[3])<<16|uint32(final[9])<<8|uint32(final[15]), 4)
	write(uint32(final[4])<<16|uint32(final[10])<<8|uint32(final[5]), 4)
	write(uint32(final[11]), 2)
	return out.String()
}
