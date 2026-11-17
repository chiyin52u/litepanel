package systemx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

type CleanupItem struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Count       int    `json:"count"`
	Bytes       int64  `json:"bytes"`
	Available   bool   `json:"available"`
	Group       string `json:"group"`
	Hint        string `json:"hint,omitempty"`
}

type CleanupResult struct {
	ID        string `json:"id"`
	Deleted   int    `json:"deleted"`
	Reclaimed uint64 `json:"reclaimed"`
	Detail    string `json:"detail,omitempty"`
}

var journalSizeRe = regexp.MustCompile(`(?i)([0-9]+(?:\.[0-9]+)?)\s*([KMGT])(?:i?B)?`)

func SystemCleanupPreview(dataDir string) []CleanupItem {
	items := []CleanupItem{}
	if runtime.GOOS == "windows" {
		items = append(items, CleanupItem{
			ID: "system-unsupported", Label: "主机系统清理", Group: "system",
			Description: "journal / 软件包等主机清理仅支持 Linux", Available: false,
		})
	} else {
		if item, ok := journalPreview(); ok {
			items = append(items, item)
		}
		if item, ok := packageCachePreview(); ok {
			items = append(items, item)
		}
		if item, ok := tmpFilesPreview(); ok {
			items = append(items, item)
		}
		if item, ok := coredumpPreview(); ok {
			items = append(items, item)
		}
		if item, ok := oldKernelsPreview(); ok {
			items = append(items, item)
		}
	}
	if item, ok := panelUploadsPreview(dataDir); ok {
		items = append(items, item)
	}
	if item, ok := panelBackupsPreview(dataDir); ok {
		items = append(items, item)
	}
	return items
}

func RunSystemCleanup(ctx context.Context, ids []string, dataDir string, report func(string)) ([]CleanupResult, error) {
	want := map[string]bool{}
	for _, id := range ids {
		want[strings.TrimSpace(id)] = true
	}
	needHost := want["journal"] || want["package-cache"] || want["tmp-files"] || want["coredump"] || want["old-kernels"]
	if needHost && runtime.GOOS == "windows" {
		return nil, errors.New("系统清理仅支持 Linux 主机")
	}
	var out []CleanupResult
	step := func(msg string) {
		if report != nil {
			report(msg)
		}
	}
	if want["journal"] {
		step("正在清理系统日志（保留近 7 天）")
		before := dirSize("/var/log/journal")
		if before == 0 {
			before = dirSize("/run/log/journal")
		}
		cmd := exec.CommandContext(ctx, "journalctl", "--vacuum-time=7d")
		output, err := cmd.CombinedOutput()
		if err != nil {
			return out, fmt.Errorf("清理 journal 失败：%s", trimOut(output, err))
		}
		after := dirSize("/var/log/journal")
		if after == 0 {
			after = dirSize("/run/log/journal")
		}
		var reclaimed uint64
		if before > after {
			reclaimed = uint64(before - after)
		}
		out = append(out, CleanupResult{ID: "journal", Reclaimed: reclaimed, Detail: strings.TrimSpace(string(output))})
	}
	if want["package-cache"] {
		step("正在清理软件包缓存")
		before := packageCacheBytes()
		if err := cleanPackageCache(ctx); err != nil {
			return out, err
		}
		after := packageCacheBytes()
		var reclaimed uint64
		if before > after {
			reclaimed = uint64(before - after)
		}
		out = append(out, CleanupResult{ID: "package-cache", Reclaimed: reclaimed})
	}
	if want["tmp-files"] {
		step("正在清理临时文件（超过 7 天）")
		res, err := cleanTmpFiles(ctx)
		if err != nil {
			return out, err
		}
		out = append(out, res)
	}
	if want["coredump"] {
		step("正在清理崩溃转储（超过 3 天）")
		res, err := cleanCoredump(ctx)
		if err != nil {
			return out, err
		}
		out = append(out, res)
	}
	if want["old-kernels"] {
		step("正在卸载旧内核包")
		res, err := cleanOldKernels(ctx)
		if err != nil {
			return out, err
		}
		out = append(out, res)
	}
	if want["panel-uploads"] {
		step("正在清理面板上传残留")
		res, err := cleanPanelUploads(dataDir)
		if err != nil {
			return out, err
		}
		out = append(out, res)
	}
	if want["panel-backups"] {
		step("正在清理过期面板备份")
		res, err := cleanPanelBackups(dataDir)
		if err != nil {
			return out, err
		}
		out = append(out, res)
	}
	return out, nil
}

func journalPreview() (CleanupItem, bool) {
	if _, err := exec.LookPath("journalctl"); err != nil {
		return CleanupItem{}, false
	}
	bytes := int64(0)
	cmd := exec.Command("journalctl", "--disk-usage")
	out, err := cmd.CombinedOutput()
	if err == nil {
		bytes = parseJournalSize(string(out))
	}
	if bytes == 0 {
		bytes = dirSize("/var/log/journal")
		if bytes == 0 {
			bytes = dirSize("/run/log/journal")
		}
	}
	return CleanupItem{
		ID: "journal", Label: "系统日志 journal", Group: "system",
		Description: "保留最近 7 天，清理更早的 systemd 日志",
		Bytes:       bytes, Available: true, Count: 1,
		Hint: "不会删除近 7 天内的日志",
	}, true
}

func packageCachePreview() (CleanupItem, bool) {
	kind := detectPackageManager()
	if kind == "" {
		return CleanupItem{}, false
	}
	bytes := packageCacheBytes()
	label := "软件包缓存"
	desc := "清理已下载的安装包缓存"
	switch kind {
	case "apt":
		label = "APT 缓存"
		desc = "清理 /var/cache/apt/archives 中的 .deb 包"
	case "dnf":
		label = "DNF 缓存"
		desc = "执行 dnf clean all"
	case "yum":
		label = "YUM 缓存"
		desc = "执行 yum clean all"
	}
	return CleanupItem{
		ID: "package-cache", Label: label, Group: "system",
		Description: desc, Bytes: bytes, Available: true, Count: 1,
	}, true
}

func detectPackageManager() string {
	switch {
	case binExists("apt-get"):
		return "apt"
	case binExists("dnf"):
		return "dnf"
	case binExists("yum"):
		return "yum"
	default:
		return ""
	}
}

func packageCacheBytes() int64 {
	switch detectPackageManager() {
	case "apt":
		return dirSize("/var/cache/apt/archives")
	case "dnf":
		return dirSize("/var/cache/dnf")
	case "yum":
		return dirSize("/var/cache/yum")
	default:
		return 0
	}
}

func cleanPackageCache(ctx context.Context) error {
	var cmd *exec.Cmd
	switch detectPackageManager() {
	case "apt":
		cmd = exec.CommandContext(ctx, "apt-get", "clean")
	case "dnf":
		cmd = exec.CommandContext(ctx, "dnf", "clean", "all")
	case "yum":
		cmd = exec.CommandContext(ctx, "yum", "clean", "all")
	default:
		return errors.New("未检测到 apt/dnf/yum")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("清理软件包缓存失败：%s", trimOut(out, err))
	}
	return nil
}

func binExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		// Skip partial apt downloads naming
		name := info.Name()
		if strings.HasSuffix(name, ".lock") || name == "lock" {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total
}

func parseJournalSize(text string) int64 {
	m := journalSizeRe.FindStringSubmatch(text)
	if len(m) != 3 {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	switch strings.ToUpper(m[2]) {
	case "K":
		return int64(n * 1024)
	case "M":
		return int64(n * 1024 * 1024)
	case "G":
		return int64(n * 1024 * 1024 * 1024)
	case "T":
		return int64(n * 1024 * 1024 * 1024 * 1024)
	default:
		return 0
	}
}

func trimOut(out []byte, err error) string {
	msg := strings.TrimSpace(string(out))
	if msg == "" && err != nil {
		return err.Error()
	}
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}
