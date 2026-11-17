package gateway

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const maxPublishPorts = 20000

// NormalizePublishPorts cleans user input for storage and comparison.
func NormalizePublishPorts(raw string) string {
	items := splitPublishTokens(raw)
	if len(items) == 0 {
		return ""
	}
	return strings.Join(items, "\n")
}

// ResolvedPublishPorts always includes 80/tcp and 443/tcp, then expands extras.
func (s Settings) ResolvedPublishPorts() ([]string, error) {
	set := map[string]struct{}{
		"80/tcp":  {},
		"443/tcp": {},
	}
	if err := collectPublishPorts(s.PublishPorts, set); err != nil {
		return nil, err
	}
	if len(set) > maxPublishPorts {
		return nil, fmt.Errorf("发布端口总数不能超过 %d 个（含固定的 80 和 443）", maxPublishPorts)
	}
	out := make([]string, 0, len(set))
	for item := range set {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		pi, proi := splitPortProto(out[i])
		pj, proj := splitPortProto(out[j])
		if pi != pj {
			return pi < pj
		}
		return proi < proj
	})
	return out, nil
}

func collectPublishPorts(raw string, set map[string]struct{}) error {
	for _, token := range splitPublishTokens(raw) {
		from, to, proto, err := parsePublishToken(token)
		if err != nil {
			return err
		}
		for port := from; port <= to; port++ {
			set[fmt.Sprintf("%d/%s", port, proto)] = struct{}{}
			if len(set) > maxPublishPorts {
				return fmt.Errorf("发布端口总数不能超过 %d 个（含固定的 80 和 443）", maxPublishPorts)
			}
		}
	}
	return nil
}

func splitPublishTokens(raw string) []string {
	raw = strings.ReplaceAll(raw, ",", " ")
	raw = strings.ReplaceAll(raw, ";", " ")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ' ' || r == '\n' || r == '\t'
	})
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parsePublishToken(token string) (from, to int, proto string, err error) {
	token = strings.ToLower(strings.TrimSpace(token))
	proto = "tcp"
	if i := strings.LastIndexByte(token, '/'); i >= 0 {
		proto = token[i+1:]
		token = token[:i]
		switch proto {
		case "tcp", "udp":
		default:
			return 0, 0, "", fmt.Errorf("端口协议只能是 tcp 或 udp：%s", proto)
		}
	}
	if token == "" {
		return 0, 0, "", fmt.Errorf("端口不能为空")
	}
	if i := strings.IndexByte(token, '-'); i >= 0 {
		from, err = strconv.Atoi(token[:i])
		if err != nil {
			return 0, 0, "", fmt.Errorf("端口区间不合法：%s", token)
		}
		to, err = strconv.Atoi(token[i+1:])
		if err != nil {
			return 0, 0, "", fmt.Errorf("端口区间不合法：%s", token)
		}
	} else {
		from, err = strconv.Atoi(token)
		if err != nil {
			return 0, 0, "", fmt.Errorf("端口不合法：%s", token)
		}
		to = from
	}
	if from < 1 || to > 65535 || from > to {
		return 0, 0, "", fmt.Errorf("端口须在 1 到 65535 之间，且区间起点不能大于终点")
	}
	if to-from+1 > maxPublishPorts {
		return 0, 0, "", fmt.Errorf("单个端口区间不能超过 %d 个", maxPublishPorts)
	}
	return from, to, proto, nil
}

func splitPortProto(item string) (int, string) {
	parts := strings.SplitN(item, "/", 2)
	n, _ := strconv.Atoi(parts[0])
	proto := "tcp"
	if len(parts) == 2 {
		proto = parts[1]
	}
	return n, proto
}

// PublishPortAllowed reports whether port/proto is covered by OpenResty publishPorts
// (plus the fixed 80/tcp and 443/tcp).
func PublishPortAllowed(publishPorts string, port int, proto string) bool {
	proto = strings.ToLower(strings.TrimSpace(proto))
	if proto == "" {
		proto = "tcp"
	}
	if port < 1 || port > 65535 {
		return false
	}
	if proto == "tcp" && (port == 80 || port == 443) {
		return true
	}
	for _, token := range splitPublishTokens(publishPorts) {
		from, to, p, err := parsePublishToken(token)
		if err != nil {
			continue
		}
		if p == proto && port >= from && port <= to {
			return true
		}
	}
	return false
}

// PublishPortsHint returns a short user-facing summary of reserved host ports.
func PublishPortsHint(publishPorts string) string {
	raw := NormalizePublishPorts(publishPorts)
	if raw == "" {
		return "当前只固定发布了 80/tcp、443/tcp，还没有额外 TCP/UDP 端口。请先在 OpenResty 设置里配置「额外发布端口」。"
	}
	lines := strings.Split(raw, "\n")
	shown := strings.Join(lines, "、")
	if len(lines) > 6 {
		shown = strings.Join(lines[:6], "、") + "…"
	}
	return "须使用 OpenResty 已发布的端口（固定 80/443，以及：" + shown + "）。未发布的端口外网进不来。"
}
