package compose

import (
	"fmt"
	"sort"
	"strings"
)

type ExportPort struct {
	IP      string
	Private uint16
	Public  uint16
	Type    string
}

type ExportMount struct {
	Type        string
	Name        string
	Source      string
	Destination string
	RW          bool
}

type ExportContainer struct {
	Name         string
	Image        string
	Restart      string
	RestartRetry int
	NetworkMode  string
	User         string
	WorkingDir   string
	Privileged   bool
	Env          []string
	Cmd          []string
	Entrypoint   []string
	Ports        []ExportPort
	Mounts       []ExportMount
	Networks     []string
}

func OmitImageDefaults(item *ExportContainer, image ExportContainer) {
	item.Env = omitEnv(item.Env, image.Env)
	if sameStrings(item.Cmd, image.Cmd) {
		item.Cmd = nil
	}
	if sameStrings(item.Entrypoint, image.Entrypoint) {
		item.Entrypoint = nil
	}
}

func omitEnv(env, defaults []string) []string {
	base := map[string]string{}
	for _, item := range defaults {
		key, value, ok := strings.Cut(item, "=")
		if ok && key != "" {
			base[key] = value
		}
	}
	out := make([]string, 0, len(env))
	for _, item := range env {
		key, value, ok := strings.Cut(item, "=")
		if ok {
			if baseValue, exists := base[key]; exists && baseValue == value {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func Render(items []ExportContainer) (string, error) {
	if len(items) == 0 {
		return "", fmt.Errorf("请选择容器")
	}
	if len(items) > 30 {
		return "", fmt.Errorf("一次最多导出 30 个容器")
	}
	used := map[string]int{}
	var services []string
	networks := map[string]struct{}{}
	order := append([]ExportContainer(nil), items...)
	sort.Slice(order, func(i, j int) bool { return order[i].Name < order[j].Name })
	for _, item := range order {
		if strings.TrimSpace(item.Image) == "" {
			return "", fmt.Errorf("容器 %s 缺少镜像", display(item.Name))
		}
		key := uniqueKey(serviceKey(item.Name), used)
		block, nets := renderService(key, item)
		services = append(services, block)
		for _, net := range nets {
			networks[net] = struct{}{}
		}
	}
	var b strings.Builder
	b.WriteString("# 由 LitePanel 从现有容器导出。\n")
	b.WriteString("# 容器都加入已有的统一网络 litepanel，用容器名互相访问。\n")
	b.WriteString("# 已经存在的自定义网络仍按外部网络引用。\n")
	b.WriteString("# 同名容器还在运行时，直接启动会因为名称冲突失败。\n")
	b.WriteString("services:\n")
	for _, block := range services {
		b.WriteString(block)
	}
	if len(networks) > 0 {
		b.WriteString("networks:\n")
		names := make([]string, 0, len(networks))
		for name := range networks {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			b.WriteString("  " + yamlPlainKey(name) + ":\n    external: true\n")
		}
	}
	return b.String(), nil
}

func renderService(key string, item ExportContainer) (string, []string) {
	var b strings.Builder
	b.WriteString("  " + key + ":\n")
	writeKV(&b, "    ", "image", item.Image)
	if item.Name != "" {
		writeKV(&b, "    ", "container_name", item.Name)
	}
	if policy := restartLine(item.Restart, item.RestartRetry); policy != "" {
		writeKV(&b, "    ", "restart", policy)
	}
	if item.Privileged {
		b.WriteString("    privileged: true\n")
	}
	if item.User != "" {
		writeKV(&b, "    ", "user", item.User)
	}
	if item.WorkingDir != "" {
		writeKV(&b, "    ", "working_dir", item.WorkingDir)
	}
	if len(item.Entrypoint) > 0 {
		writeList(&b, "entrypoint", item.Entrypoint)
	}
	if len(item.Cmd) > 0 {
		writeList(&b, "command", item.Cmd)
	}
	mode := strings.TrimSpace(item.NetworkMode)
	hostLike := mode == "host" || mode == "none" || strings.HasPrefix(mode, "container:")
	if hostLike {
		writeKV(&b, "    ", "network_mode", mode)
	}
	if !hostLike {
		if ports := portLines(item.Ports); len(ports) > 0 {
			b.WriteString("    ports:\n")
			for _, line := range ports {
				b.WriteString("      - " + yamlString(line) + "\n")
			}
		}
	}
	if envs := envLines(item.Env); len(envs) > 0 {
		b.WriteString("    environment:\n")
		for _, line := range envs {
			b.WriteString("      " + line + "\n")
		}
	}
	if mounts := mountLines(item.Mounts); len(mounts) > 0 {
		b.WriteString("    volumes:\n")
		for _, line := range mounts {
			b.WriteString("      - " + yamlString(line) + "\n")
		}
	}
	var nets []string
	if !hostLike {
		seen := map[string]bool{}
		for _, name := range item.Networks {
			name = strings.TrimSpace(name)
			if name == "" || builtinNetwork(name) || seen[name] {
				continue
			}
			seen[name] = true
			nets = append(nets, name)
		}
		if !seen[sharedNetwork] {
			nets = append([]string{sharedNetwork}, nets...)
		}
		sort.Strings(nets)
		b.WriteString("    networks:\n")
		for _, name := range nets {
			b.WriteString("      - " + yamlString(name) + "\n")
		}
	}
	return b.String(), nets
}

func restartLine(policy string, retry int) string {
	switch policy {
	case "", "no":
		return ""
	case "on-failure":
		if retry > 0 {
			return fmt.Sprintf("on-failure:%d", retry)
		}
		return "on-failure"
	default:
		return policy
	}
}

func portLines(ports []ExportPort) []string {
	lines := make([]string, 0, len(ports))
	seen := map[string]struct{}{}
	for _, port := range ports {
		if port.Private == 0 {
			continue
		}
		proto := strings.ToLower(port.Type)
		if proto == "" {
			proto = "tcp"
		}
		var line string
		if port.Public == 0 {
			line = fmt.Sprintf("%d", port.Private)
		} else {
			host := port.IP
			if host == "0.0.0.0" || host == "::" || host == "" {
				line = fmt.Sprintf("%d:%d", port.Public, port.Private)
			} else {
				line = fmt.Sprintf("%s:%d:%d", host, port.Public, port.Private)
			}
		}
		if proto != "tcp" {
			line += "/" + proto
		}
		if _, ok := seen[line]; ok {
			continue
		}
		seen[line] = struct{}{}
		lines = append(lines, line)
	}
	sort.Strings(lines)
	return lines
}

func envLines(env []string) []string {
	lines := make([]string, 0, len(env))
	for _, item := range env {
		key, value, ok := strings.Cut(item, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" || strings.ContainsAny(key, " \t:#") {
			continue
		}
		lines = append(lines, yamlPlainKey(key)+": "+yamlString(value))
	}
	sort.Strings(lines)
	return lines
}

func mountLines(mounts []ExportMount) []string {
	lines := make([]string, 0, len(mounts))
	for _, item := range mounts {
		if item.Destination == "" {
			continue
		}
		source := item.Source
		if item.Type == "volume" && item.Name != "" {
			source = item.Name
		}
		if item.Type == "tmpfs" || source == "" {
			continue
		}
		line := source + ":" + item.Destination
		if !item.RW {
			line += ":ro"
		}
		lines = append(lines, line)
	}
	sort.Strings(lines)
	return lines
}

func serviceKey(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	key := strings.Trim(b.String(), "-_")
	if key == "" {
		return "service"
	}
	if key[0] >= '0' && key[0] <= '9' {
		return "svc-" + key
	}
	return key
}

func uniqueKey(key string, used map[string]int) string {
	if _, ok := used[key]; !ok {
		used[key] = 1
		return key
	}
	used[key]++
	return fmt.Sprintf("%s-%d", key, used[key])
}

func display(name string) string {
	if strings.TrimSpace(name) == "" {
		return "未命名"
	}
	return name
}

func writeKV(b *strings.Builder, indent, key, value string) {
	b.WriteString(indent + key + ": " + yamlString(value) + "\n")
}

func writeList(b *strings.Builder, key string, values []string) {
	b.WriteString("    " + key + ":\n")
	for _, value := range values {
		b.WriteString("      - " + yamlString(value) + "\n")
	}
}

func yamlPlainKey(key string) string {
	if yamlIsPlain(key) {
		return key
	}
	return yamlString(key)
}

func yamlString(value string) string {
	if yamlIsPlain(value) {
		return value
	}
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return `"` + replacer.Replace(value) + `"`
}

func yamlIsPlain(value string) bool {
	if value == "" || strings.ContainsAny(value, ":#{}[],&*!|>'\"%@` \t\n\r") {
		return false
	}
	if strings.HasPrefix(value, "-") || strings.HasPrefix(value, "?") || strings.HasPrefix(value, "*") {
		return false
	}
	return true
}
