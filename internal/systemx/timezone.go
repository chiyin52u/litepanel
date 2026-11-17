package systemx

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// DefaultTimezone is the panel default for host and system containers.
const DefaultTimezone = "Asia/Shanghai"

// NowClock returns the host local time (RFC3339) and timezone name.
func NowClock() (string, string) {
	now := time.Now()
	name, off := now.Zone()
	tz := DefaultTimezone
	if loc := now.Location(); loc != nil && loc.String() != "" && loc.String() != "Local" {
		tz = loc.String()
	} else if name != "" {
		tz = fmt.Sprintf("%s (UTC%+d)", name, off/3600)
	}
	if raw, err := os.ReadFile("/etc/timezone"); err == nil {
		if v := strings.TrimSpace(string(raw)); v != "" {
			tz = v
		}
	}
	return now.Format(time.RFC3339), tz
}

// EnsureHostClock sets the host timezone and turns on NTP when possible.
// Best-effort: failures are returned as messages, not fatal for the panel process.
func EnsureHostClock(tz string) string {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = DefaultTimezone
	}
	if runtime.GOOS != "linux" {
		return "非 Linux，跳过主机时间校准"
	}
	var parts []string
	if msg := setHostTimezone(tz); msg != "" {
		parts = append(parts, msg)
	}
	if msg := enableHostNTP(); msg != "" {
		parts = append(parts, msg)
	}
	if len(parts) == 0 {
		return "主机时区与 NTP 已就绪（" + tz + "）"
	}
	return strings.Join(parts, "；")
}

func setHostTimezone(tz string) string {
	if _, err := exec.LookPath("timedatectl"); err == nil {
		out, err := exec.Command("timedatectl", "set-timezone", tz).CombinedOutput()
		if err != nil {
			return fmt.Sprintf("设置时区失败：%v %s", err, strings.TrimSpace(string(out)))
		}
		_ = os.WriteFile("/etc/timezone", []byte(tz+"\n"), 0o644)
		return "时区已设为 " + tz
	}
	zone := "/usr/share/zoneinfo/" + tz
	if _, err := os.Stat(zone); err != nil {
		return "本机没有 timedatectl，且缺少 zoneinfo " + tz
	}
	_ = os.Remove("/etc/localtime")
	if err := os.Symlink(zone, "/etc/localtime"); err != nil {
		return "链接 /etc/localtime 失败：" + err.Error()
	}
	_ = os.WriteFile("/etc/timezone", []byte(tz+"\n"), 0o644)
	return "时区已设为 " + tz + "（symlink）"
}

func enableHostNTP() string {
	if _, err := exec.LookPath("timedatectl"); err == nil {
		out, err := exec.Command("timedatectl", "set-ntp", "true").CombinedOutput()
		if err != nil {
			return fmt.Sprintf("开启 NTP 失败：%v %s", err, strings.TrimSpace(string(out)))
		}
		return "已开启 NTP"
	}
	return "未找到 timedatectl，请手动校准系统时间"
}
