package dockerx

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/docker/docker/api/types/mount"
	"github.com/docker/go-connections/nat"
)

type published struct {
	hostIP   string
	hostPort string
	port     nat.Port
}

func Lines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func NormalizeImage(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("镜像名不能为空")
	}
	if strings.ContainsAny(ref, " \t\r\n") {
		return "", fmt.Errorf("镜像名不合法")
	}
	if strings.Contains(ref, "@") {
		return ref, nil
	}
	last := ref
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		last = ref[i+1:]
	}
	if !strings.Contains(last, ":") {
		ref += ":latest"
	}
	return ref, nil
}

func ParseEnv(line string) (string, error) {
	key, _, ok := strings.Cut(line, "=")
	if !ok || strings.TrimSpace(key) == "" || strings.ContainsAny(key, " \t") {
		return "", fmt.Errorf("环境变量格式应为 KEY=VALUE：%s", line)
	}
	return line, nil
}

func ParsePort(raw string) (published, error) {
	raw = strings.TrimSpace(raw)
	proto := "tcp"
	if i := strings.LastIndex(raw, "/"); i >= 0 {
		proto = strings.ToLower(raw[i+1:])
		raw = raw[:i]
		if proto != "tcp" && proto != "udp" {
			return published{}, fmt.Errorf("端口协议只支持 tcp 或 udp：%s", proto)
		}
	}
	parts := strings.Split(raw, ":")
	var hostIP, hostPort, containerPort string
	switch len(parts) {
	case 2:
		hostPort, containerPort = parts[0], parts[1]
	case 3:
		hostIP, hostPort, containerPort = parts[0], parts[1], parts[2]
	default:
		return published{}, fmt.Errorf("端口格式应为 主机端口:容器端口，例如 8080:80")
	}
	if _, err := strconv.Atoi(hostPort); err != nil {
		return published{}, fmt.Errorf("主机端口不是数字：%s", hostPort)
	}
	if _, err := strconv.Atoi(containerPort); err != nil {
		return published{}, fmt.Errorf("容器端口不是数字：%s", containerPort)
	}
	port, err := nat.NewPort(proto, containerPort)
	if err != nil {
		return published{}, fmt.Errorf("端口不合法：%s", raw)
	}
	return published{hostIP: hostIP, hostPort: hostPort, port: port}, nil
}

func ParseMount(raw string) (mount.Mount, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return mount.Mount{}, fmt.Errorf("挂载格式应为 源:容器路径[:ro]，例如 /data:/app")
	}
	mode := ""
	if len(parts) == 3 {
		mode = parts[2]
		if mode != "ro" && mode != "rw" {
			return mount.Mount{}, fmt.Errorf("挂载权限只支持 ro 或 rw：%s", raw)
		}
	}
	src, dst := parts[0], parts[1]
	if src == "" || !strings.HasPrefix(dst, "/") {
		return mount.Mount{}, fmt.Errorf("挂载路径不合法：%s", raw)
	}
	kind := mount.TypeVolume
	if strings.HasPrefix(src, "/") || strings.HasPrefix(src, ".") {
		kind = mount.TypeBind
	}
	item := mount.Mount{
		Type:     kind,
		Source:   src,
		Target:   dst,
		ReadOnly: mode == "ro",
	}
	if kind == mount.TypeBind {
		item.BindOptions = &mount.BindOptions{CreateMountpoint: true}
	}
	return item, nil
}

// ensureBindMounts 在创建/重建前确保本机绑定源存在。
// 已存在的目录或文件均可；缺失时按目录创建。
func ensureBindMounts(mounts []mount.Mount) error {
	for i := range mounts {
		item := &mounts[i]
		if item.Type != mount.TypeBind {
			continue
		}
		src := strings.TrimSpace(item.Source)
		if src == "" {
			return fmt.Errorf("挂载路径不合法：本机路径不能为空")
		}
		info, err := os.Stat(src)
		if err == nil {
			if info.IsDir() {
				if item.BindOptions == nil {
					item.BindOptions = &mount.BindOptions{}
				}
				item.BindOptions.CreateMountpoint = true
			}
			continue
		}
		if !os.IsNotExist(err) {
			return fmt.Errorf("无法访问本地挂载路径 %s：%v", src, err)
		}
		if item.BindOptions == nil {
			item.BindOptions = &mount.BindOptions{}
		}
		item.BindOptions.CreateMountpoint = true
		if err := os.MkdirAll(src, 0o755); err != nil {
			return fmt.Errorf("无法创建本地挂载目录 %s", src)
		}
	}
	return nil
}

func ValidName(name string) bool {
	if name == "" || len(name) > 63 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func ParseSubnet(subnet, gateway string) error {
	if subnet == "" && gateway != "" {
		return fmt.Errorf("填写网关时必须同时填写子网")
	}
	if subnet == "" {
		return nil
	}
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil || !prefix.IsValid() {
		return fmt.Errorf("子网不是合法的 CIDR：%s", subnet)
	}
	if gateway == "" {
		return nil
	}
	addr, err := netip.ParseAddr(gateway)
	if err != nil || !prefix.Contains(addr) {
		return fmt.Errorf("网关不在子网内：%s", gateway)
	}
	return nil
}
