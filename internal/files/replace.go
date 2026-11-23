package files

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ReplaceDirFromZip replaces every entry inside dir with the contents of a zip file.
// The directory itself stays. An invalid archive leaves the original files in place.
func ReplaceDirFromZip(dir, zipPath string) error {
	dir = filepath.Clean(dir)
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return invalid("网站目录不合法")
	}
	parent := filepath.Dir(dir)
	staging, err := os.MkdirTemp(parent, ".litepanel-incoming-")
	if err != nil {
		return err
	}
	if err := extractZipInto(zipPath, staging); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	if err := os.Chmod(staging, 0o755); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	backup, err := os.MkdirTemp(parent, ".litepanel-backup-")
	if err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	if err := os.Remove(backup); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	if err := swapDir(dir, staging, backup); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	return nil
}

func swapDir(dir, staging, backup string) error {
	if err := os.Rename(dir, backup); err != nil {
		return err
	}
	if err := os.Rename(staging, dir); err != nil {
		if backErr := os.Rename(backup, dir); backErr != nil {
			return fmt.Errorf("%v（原目录保留在 %s）", err, backup)
		}
		return err
	}
	return os.RemoveAll(backup)
}

func extractZipInto(src, root string) error {
	reader, err := zip.OpenReader(src)
	if err != nil {
		return invalid("压缩包无法读取")
	}
	defer reader.Close()
	if len(reader.File) == 0 {
		return invalid("压缩包里没有文件")
	}
	if len(reader.File) > maxArchiveFiles {
		return invalid("文件数量过多")
	}
	remain := int64(maxArchiveBytes)
	files := 0
	for _, file := range reader.File {
		if skipZipEntry(file.Name) {
			continue
		}
		mode := file.Mode()
		if mode&os.ModeSymlink != 0 || mode&os.ModeDevice != 0 || mode&os.ModeNamedPipe != 0 || mode&os.ModeSocket != 0 {
			return invalid("压缩包包含不支持的内容")
		}
		target, err := safeArchivePath(root, file.Name)
		if err != nil {
			return err
		}
		if file.FileInfo().IsDir() || strings.HasSuffix(strings.ReplaceAll(file.Name, "\\", "/"), "/") {
			if info, err := os.Lstat(target); err == nil && !info.IsDir() {
				return invalid("压缩包内路径重复")
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if _, err := os.Lstat(target); err == nil {
			return invalid("压缩包内路径重复")
		} else if !os.IsNotExist(err) {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		in, err := file.Open()
		if err != nil {
			_ = out.Close()
			return err
		}
		err = copyLimited(out, in, &remain)
		_ = in.Close()
		closeErr := out.Close()
		if err != nil || closeErr != nil {
			if err != nil {
				return err
			}
			return closeErr
		}
		files++
		if files > maxArchiveFiles {
			return invalid("文件数量过多")
		}
	}
	if files == 0 {
		return invalid("压缩包里没有文件")
	}
	return nil
}

func skipZipEntry(name string) bool {
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.Trim(name, "/")
	if name == "" || name == "." {
		return true
	}
	parts := strings.Split(name, "/")
	if parts[0] == "__MACOSX" {
		return true
	}
	return parts[len(parts)-1] == ".DS_Store"
}
