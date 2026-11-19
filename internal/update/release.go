package update

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"remotecontrol/internal/panelpath"
)

const (
	latestURL    = "https://gitee.com/api/v5/repos/vshang/litepanel/releases/latest"
	downloadBase = "https://gitee.com/vshang/litepanel/releases/download/"
	updateUnit   = "litepanel-self-update"
	scriptPath   = "/tmp/litepanel-self-update.sh"
)

var (
	versionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	absPathRe = regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`)
	nameRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// Release is the subset of a Gitee release used to decide an update.
type Release struct {
	Tag    string
	Assets []string
}

// Info is the update state shown in the panel.
type Info struct {
	Current   string `json:"current"`
	Latest    string `json:"latest,omitempty"`
	Available bool   `json:"available"`
	Arch      string `json:"arch"`
	Supported bool   `json:"supported"`
	Error     string `json:"error,omitempty"`
}

// ParseRelease reads a Gitee release document. Download URLs in the document are ignored.
func ParseRelease(body []byte) (Release, error) {
	var raw struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Release{}, err
	}
	rel := Release{Tag: strings.TrimSpace(raw.TagName)}
	for _, item := range raw.Assets {
		name := strings.TrimSpace(item.Name)
		if name != "" {
			rel.Assets = append(rel.Assets, name)
		}
	}
	if rel.Tag == "" {
		return Release{}, errors.New("发行标签为空")
	}
	return rel, nil
}

// ArchiveName is the Linux release archive for one architecture.
func ArchiveName(version, arch string) string {
	return "litepanel-" + version + "-linux-" + arch + ".tar.gz"
}

// Decide reports whether a release is a newer supported update.
func Decide(current, arch, goos string, rel Release) Info {
	info := Info{Current: current, Arch: arch, Latest: rel.Tag}
	if goos != "linux" || (arch != "amd64" && arch != "arm64") {
		info.Supported = false
		info.Error = "仅 Linux amd64 / arm64 上以 systemd 安装的面板可以在线更新"
		return info
	}
	info.Supported = true
	if !versionRe.MatchString(rel.Tag) {
		info.Error = "发行标签不可用"
		return info
	}
	if !hasAsset(rel, ArchiveName(rel.Tag, arch)) || !hasAsset(rel, "SHA256SUMS") {
		info.Error = "发行包里没有当前架构的压缩包"
		return info
	}
	if Compare(rel.Tag, current) > 0 {
		info.Available = true
	}
	return info
}

// Compare returns 1 when a is newer than b, -1 when older, and 0 when equal or unreadable.
func Compare(a, b string) int {
	av, aok := parseVer(a)
	bv, bok := parseVer(b)
	if !aok || !bok {
		return 0
	}
	for i := 0; i < 3; i++ {
		if av[i] > bv[i] {
			return 1
		}
		if av[i] < bv[i] {
			return -1
		}
	}
	return 0
}

// ServiceFromCgroup returns the systemd service name that owns a process.
func ServiceFromCgroup(text string) string {
	found := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		idx := strings.LastIndex(line, ":")
		if idx < 0 {
			continue
		}
		path := line[idx+1:]
		base := path
		if i := strings.LastIndex(path, "/"); i >= 0 {
			base = path[i+1:]
		}
		if !strings.HasSuffix(base, ".service") {
			continue
		}
		name := strings.TrimSuffix(base, ".service")
		if nameRe.MatchString(name) {
			found = name
		}
	}
	return found
}

// ParseUnit reads the panel binary path and environment file from a unit.
func ParseUnit(text string) (remote, envFile string, err error) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "ExecStart="):
			remote = strings.TrimSpace(strings.TrimPrefix(line, "ExecStart="))
		case strings.HasPrefix(line, "EnvironmentFile="):
			envFile = strings.TrimSpace(strings.TrimPrefix(line, "EnvironmentFile="))
			envFile = strings.TrimPrefix(envFile, "-")
		}
	}
	if err := validAbs(remote); err != nil {
		return "", "", errors.New("服务单元里的程序路径不可用")
	}
	if err := validAbs(envFile); err != nil {
		return "", "", errors.New("服务单元里的环境文件不可用")
	}
	return remote, envFile, nil
}

// Script is the detached upgrade script. It replaces the running binary only.
func Script(version, arch, remote, envFile, service string) (string, error) {
	if !versionRe.MatchString(version) {
		return "", errors.New("版本号不可用")
	}
	if arch != "amd64" && arch != "arm64" {
		return "", errors.New("架构不可用")
	}
	if err := validAbs(remote); err != nil || validAbs(envFile) != nil {
		return "", errors.New("路径不可用")
	}
	if !nameRe.MatchString(service) {
		return "", errors.New("服务名不可用")
	}
	name := ArchiveName(version, arch)
	dir := "litepanel-" + version + "-linux-" + arch
	var b strings.Builder
	b.WriteString("#!/bin/bash\n")
	b.WriteString("set -euo pipefail\n")
	b.WriteString("exec > >(tee -a /tmp/litepanel-self-update.log) 2>&1\n")
	b.WriteString("echo \"---- $(date -Is) update " + version + " ----\"\n")
	b.WriteString("WORKDIR=" + shellQuote("/tmp/litepanel-update-"+version) + "\n")
	b.WriteString("NAME=" + shellQuote(name) + "\n")
	b.WriteString("BASE=" + shellQuote(downloadBase+version) + "\n")
	b.WriteString("rm -rf \"$WORKDIR\"\n")
	b.WriteString("mkdir -p \"$WORKDIR\"\n")
	b.WriteString("cd \"$WORKDIR\"\n")
	b.WriteString("curl -fL --retry 3 --connect-timeout 20 --max-time 300 -o SHA256SUMS \"$BASE/SHA256SUMS\"\n")
	b.WriteString("curl -fL --retry 3 --connect-timeout 20 --max-time 300 -o \"$NAME\" \"$BASE/$NAME\"\n")
	b.WriteString("grep -F \"  $NAME\" SHA256SUMS | sha256sum -c -\n")
	b.WriteString("tar -xzf \"$NAME\"\n")
	b.WriteString("DIR=\"$WORKDIR\"/" + shellQuote(dir) + "\n")
	b.WriteString("test -x \"$DIR/litepanel\"\n")
	b.WriteString("test -f \"$DIR/bootstrap.sh\"\n")
	b.WriteString("LP_DATA=\"\"\n")
	b.WriteString("if [[ -f " + shellQuote(envFile) + " ]]; then\n")
	b.WriteString("  LP_DATA=\"$(grep -E '^PANEL_DATA=' " + shellQuote(envFile) + " | head -1 | cut -d= -f2- | tr -d '\"' | tr -d \"'\")\"\n")
	b.WriteString("fi\n")
	b.WriteString("LP_DATA=\"${LP_DATA:-" + panelpath.DataDir + "}\"\n")
	b.WriteString("export LP_REMOTE=" + shellQuote(remote) + "\n")
	b.WriteString("export LP_SERVICE=" + shellQuote(service) + "\n")
	b.WriteString("export LP_ENV=" + shellQuote(envFile) + "\n")
	b.WriteString("export LP_DATA\n")
	b.WriteString("export LP_ADDR=:5612\n")
	b.WriteString("export LP_HEALTH=http://127.0.0.1:5612/api/health\n")
	b.WriteString("export LP_MODE=upgrade\n")
	b.WriteString("export LP_MIRROR=tencent\n")
	b.WriteString("export LP_TMP=\"$DIR/litepanel\"\n")
	b.WriteString("bash \"$DIR/bootstrap.sh\" </dev/null\n")
	b.WriteString("rm -rf \"$WORKDIR\"\n")
	b.WriteString("rm -f " + shellQuote(scriptPath) + "\n")
	return b.String(), nil
}

func hasAsset(rel Release, name string) bool {
	for _, item := range rel.Assets {
		if item == name {
			return true
		}
	}
	return false
}

func parseVer(s string) ([3]int, bool) {
	var out [3]int
	if !versionRe.MatchString(s) {
		return out, false
	}
	parts := strings.Split(s, ".")
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func validAbs(path string) error {
	if !absPathRe.MatchString(path) || strings.Contains(path, "..") {
		return errors.New("bad path")
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
