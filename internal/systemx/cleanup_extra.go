package systemx

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	tmpCleanupAge    = 7 * 24 * time.Hour
	coredumpAge      = 3 * 24 * time.Hour
	uploadCleanupAge = 2 * 24 * time.Hour
	backupCleanupAge = 30 * 24 * time.Hour
)

var tmpCleanupRoots = []string{"/tmp", "/var/tmp"}

func tmpFilesPreview() (CleanupItem, bool) {
	count, bytes, _ := scanAgedFiles(tmpCleanupRoots, tmpCleanupAge, nil)
	if count == 0 && bytes == 0 {
		// 仍展示入口，方便用户知道可清；无文件时约 0 B
		return CleanupItem{
			ID: "tmp-files", Label: "临时文件", Group: "system",
			Description: "清理 /tmp、/var/tmp 中超过 7 天的普通文件",
			Bytes:       0, Available: true, Count: 0,
			Hint: "不删除目录本身；正在使用的文件可能跳过",
		}, true
	}
	return CleanupItem{
		ID: "tmp-files", Label: "临时文件", Group: "system",
		Description: "清理 /tmp、/var/tmp 中超过 7 天的普通文件",
		Bytes:       bytes, Available: true, Count: count,
		Hint: "不删除目录本身；正在使用的文件可能跳过",
	}, true
}

func cleanTmpFiles(_ context.Context) (CleanupResult, error) {
	deleted, reclaimed, err := deleteAgedFiles(tmpCleanupRoots, tmpCleanupAge, nil)
	return CleanupResult{ID: "tmp-files", Deleted: deleted, Reclaimed: reclaimed}, err
}

func coredumpPreview() (CleanupItem, bool) {
	root := "/var/lib/systemd/coredump"
	if _, err := os.Stat(root); err != nil {
		return CleanupItem{}, false
	}
	count, bytes, _ := scanAgedFiles([]string{root}, coredumpAge, nil)
	return CleanupItem{
		ID: "coredump", Label: "崩溃转储", Group: "system",
		Description: "清理 /var/lib/systemd/coredump 中超过 3 天的转储文件",
		Bytes:       bytes, Available: true, Count: count,
	}, true
}

func cleanCoredump(_ context.Context) (CleanupResult, error) {
	deleted, reclaimed, err := deleteAgedFiles([]string{"/var/lib/systemd/coredump"}, coredumpAge, nil)
	return CleanupResult{ID: "coredump", Deleted: deleted, Reclaimed: reclaimed}, err
}

func oldKernelsPreview() (CleanupItem, bool) {
	if detectPackageManager() != "apt" {
		return CleanupItem{}, false
	}
	pkgs := listRemovableKernelPackages()
	if len(pkgs) == 0 {
		return CleanupItem{
			ID: "old-kernels", Label: "旧内核包", Group: "system",
			Description: "卸载未在运行的 linux-image / headers / modules（apt）",
			Bytes:       0, Available: true, Count: 0,
			Hint: "默认不勾选；可能影响救援内核，请确认后再执行",
		}, true
	}
	return CleanupItem{
		ID: "old-kernels", Label: "旧内核包", Group: "system",
		Description: "卸载未在运行的 linux-image / headers / modules（apt）",
		Bytes:       0, Available: true, Count: len(pkgs),
		Hint: "默认不勾选；可能影响救援内核，请确认后再执行",
	}, true
}

func cleanOldKernels(ctx context.Context) (CleanupResult, error) {
	pkgs := listRemovableKernelPackages()
	if len(pkgs) == 0 {
		return CleanupResult{ID: "old-kernels", Detail: "没有可卸载的旧内核包"}, nil
	}
	args := append([]string{"-y", "purge", "--"}, pkgs...)
	cmd := exec.CommandContext(ctx, "apt-get", args...)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return CleanupResult{}, fmt.Errorf("卸载旧内核失败：%s", trimOut(out, err))
	}
	return CleanupResult{ID: "old-kernels", Deleted: len(pkgs), Detail: strings.TrimSpace(string(out))}, nil
}

func listRemovableKernelPackages() []string {
	running := runningKernelRelease()
	if running == "" {
		return nil
	}
	cmd := exec.Command("dpkg-query", "-W", "-f=${Package}\t${Status}\n", "linux-image-*", "linux-headers-*", "linux-modules-*", "linux-modules-extra-*")
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return nil
	}
	var pkgs []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pkg, status, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if strings.TrimSpace(status) != "install ok installed" {
			continue
		}
		pkg = strings.TrimSpace(pkg)
		if !isKernelPackage(pkg) || !hasKernelVersionSuffix(pkg) {
			continue
		}
		if kernelPackageMatchesRelease(pkg, running) {
			continue
		}
		pkgs = append(pkgs, pkg)
	}
	return uniqueStrings(pkgs)
}

func runningKernelRelease() string {
	out, err := exec.Command("uname", "-r").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func isKernelPackage(pkg string) bool {
	return strings.HasPrefix(pkg, "linux-image-") ||
		strings.HasPrefix(pkg, "linux-headers-") ||
		strings.HasPrefix(pkg, "linux-modules-")
}

func hasKernelVersionSuffix(pkg string) bool {
	// linux-image-6.8.0-51-generic / linux-headers-6.8.0-51-generic
	rest := pkg
	for _, p := range []string{"linux-modules-extra-", "linux-image-", "linux-headers-", "linux-modules-"} {
		if strings.HasPrefix(pkg, p) {
			rest = strings.TrimPrefix(pkg, p)
			break
		}
	}
	if rest == "" || !strings.ContainsAny(rest, "0123456789") {
		return false
	}
	// skip linux-image-amd64, linux-headers-generic
	if !strings.Contains(rest, ".") && !strings.Contains(rest, "-") {
		return false
	}
	if rest == "amd64" || rest == "generic" || rest == "virtual" || rest == "cloud" {
		return false
	}
	return strings.Contains(rest, ".")
}

func kernelPackageMatchesRelease(pkg, release string) bool {
	return strings.Contains(pkg, release)
}

func panelUploadsPreview(dataDir string) (CleanupItem, bool) {
	root := filepath.Join(strings.TrimSpace(dataDir), "uploads")
	if strings.TrimSpace(dataDir) == "" {
		return CleanupItem{}, false
	}
	if _, err := os.Stat(root); err != nil {
		return CleanupItem{
			ID: "panel-uploads", Label: "面板上传残留", Group: "panel",
			Description: "清理未完成的分片上传会话（超过 2 天）",
			Bytes:       0, Available: true, Count: 0,
		}, true
	}
	count, bytes := scanAgedDirs(root, uploadCleanupAge)
	return CleanupItem{
		ID: "panel-uploads", Label: "面板上传残留", Group: "panel",
		Description: "清理未完成的分片上传会话（超过 2 天）",
		Bytes:       bytes, Available: true, Count: count,
	}, true
}

func cleanPanelUploads(dataDir string) (CleanupResult, error) {
	root := filepath.Join(strings.TrimSpace(dataDir), "uploads")
	deleted, reclaimed, err := deleteAgedDirs(root, uploadCleanupAge)
	return CleanupResult{ID: "panel-uploads", Deleted: deleted, Reclaimed: reclaimed}, err
}

func panelBackupsPreview(dataDir string) (CleanupItem, bool) {
	root := filepath.Join(strings.TrimSpace(dataDir), "backups")
	if strings.TrimSpace(dataDir) == "" {
		return CleanupItem{}, false
	}
	if _, err := os.Stat(root); err != nil {
		return CleanupItem{
			ID: "panel-backups", Label: "过期面板备份", Group: "panel",
			Description: "删除 data/backups 中超过 30 天的 .tar.gz 备份",
			Bytes:       0, Available: true, Count: 0,
			Hint: "默认不勾选；删除后无法恢复",
		}, true
	}
	count, bytes, _ := scanAgedFiles([]string{root}, backupCleanupAge, isPanelBackupFile)
	return CleanupItem{
		ID: "panel-backups", Label: "过期面板备份", Group: "panel",
		Description: "删除 data/backups 中超过 30 天的 .tar.gz 备份",
		Bytes:       bytes, Available: true, Count: count,
		Hint: "默认不勾选；删除后无法恢复",
	}, true
}

func cleanPanelBackups(dataDir string) (CleanupResult, error) {
	root := filepath.Join(strings.TrimSpace(dataDir), "backups")
	deleted, reclaimed, err := deleteAgedFiles([]string{root}, backupCleanupAge, isPanelBackupFile)
	return CleanupResult{ID: "panel-backups", Deleted: deleted, Reclaimed: reclaimed}, err
}

func isPanelBackupFile(name string, info os.FileInfo) bool {
	if info.IsDir() {
		return false
	}
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".tar.gz")
}

type fileFilter func(name string, info os.FileInfo) bool

func scanAgedFiles(roots []string, age time.Duration, filter fileFilter) (count int, bytes int64, paths []string) {
	cut := time.Now().Add(-age)
	for _, root := range roots {
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info == nil {
				return nil
			}
			if info.IsDir() {
				if path != root && (info.Mode()&os.ModeSticky) != 0 {
					// still walk into sticky dirs like /tmp
				}
				return nil
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			if filter != nil && !filter(info.Name(), info) {
				return nil
			}
			if !info.ModTime().Before(cut) {
				return nil
			}
			count++
			bytes += info.Size()
			paths = append(paths, path)
			return nil
		})
	}
	return count, bytes, paths
}

func deleteAgedFiles(roots []string, age time.Duration, filter fileFilter) (deleted int, reclaimed uint64, err error) {
	_, _, paths := scanAgedFiles(roots, age, filter)
	var first error
	for _, path := range paths {
		info, statErr := os.Stat(path)
		if statErr != nil {
			continue
		}
		size := info.Size()
		if removeErr := os.Remove(path); removeErr != nil {
			if first == nil {
				first = removeErr
			}
			continue
		}
		deleted++
		if size > 0 {
			reclaimed += uint64(size)
		}
	}
	if deleted == 0 && first != nil {
		return 0, 0, fmt.Errorf("清理文件失败：%v", first)
	}
	return deleted, reclaimed, nil
}

func scanAgedDirs(root string, age time.Duration) (count int, bytes int64) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, 0
	}
	cut := time.Now().Add(-age)
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		info, err := ent.Info()
		if err != nil || !info.ModTime().Before(cut) {
			continue
		}
		path := filepath.Join(root, ent.Name())
		count++
		bytes += dirSize(path)
	}
	return count, bytes
}

func deleteAgedDirs(root string, age time.Duration) (deleted int, reclaimed uint64, err error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	cut := time.Now().Add(-age)
	var first error
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		info, err := ent.Info()
		if err != nil || !info.ModTime().Before(cut) {
			continue
		}
		path := filepath.Join(root, ent.Name())
		size := dirSize(path)
		if removeErr := os.RemoveAll(path); removeErr != nil {
			if first == nil {
				first = removeErr
			}
			continue
		}
		deleted++
		if size > 0 {
			reclaimed += uint64(size)
		}
	}
	if deleted == 0 && first != nil {
		return 0, 0, fmt.Errorf("清理上传残留失败：%v", first)
	}
	return deleted, reclaimed, nil
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
