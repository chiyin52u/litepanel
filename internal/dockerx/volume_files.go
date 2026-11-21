package dockerx

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remotecontrol/internal/files"
)

// ResolveVolumePath joins a relative path under the volume mountpoint.
// rel empty means the volume root. Returns absolute host path.
func ResolveVolumePath(mountpoint, rel string) (string, error) {
	root := filepath.Clean(strings.TrimSpace(mountpoint))
	if root == "" || root == "." {
		return "", fmt.Errorf("卷挂载点无效")
	}
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("卷挂载点必须是绝对路径")
	}
	rel = strings.TrimSpace(rel)
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" || rel == "." {
		return root, nil
	}
	if strings.Contains(rel, "..") || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("路径不合法")
	}
	parts := strings.Split(rel, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", fmt.Errorf("路径不合法")
		}
	}
	full := filepath.Join(append([]string{root}, parts...)...)
	full = filepath.Clean(full)
	sep := string(os.PathSeparator)
	rootWithSep := root
	if !strings.HasSuffix(rootWithSep, sep) {
		rootWithSep += sep
	}
	if full != root && !strings.HasPrefix(full, rootWithSep) {
		return "", fmt.Errorf("路径超出卷范围")
	}
	return full, nil
}

// ListVolumeDir lists files under a volume mountpoint using a relative path.
// Returned Entry.Path values are relative to the volume root (slash-separated).
func ListVolumeDir(mountpoint, rel string) (files.Listing, error) {
	abs, err := ResolveVolumePath(mountpoint, rel)
	if err != nil {
		return files.Listing{}, err
	}
	listing, err := files.List(abs)
	if err != nil {
		return files.Listing{}, err
	}
	root := filepath.Clean(mountpoint)
	relPath := strings.Trim(strings.ReplaceAll(rel, "\\", "/"), "/")
	listing.Path = relPath
	if relPath == "" {
		listing.Parent = ""
	} else {
		parent := pathDirSlash(relPath)
		listing.Parent = parent
	}
	listing.Sep = "/"
	listing.Crumbs = volumeCrumbs(relPath)
	for i := range listing.Items {
		itemRel, err := filepath.Rel(root, listing.Items[i].Path)
		if err != nil {
			continue
		}
		listing.Items[i].Path = filepath.ToSlash(itemRel)
	}
	return listing, nil
}

func pathDirSlash(p string) string {
	p = strings.Trim(p, "/")
	if p == "" {
		return ""
	}
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return ""
	}
	return p[:i]
}

func volumeCrumbs(rel string) []files.Crumb {
	out := []files.Crumb{{Name: "/", Path: ""}}
	rel = strings.Trim(rel, "/")
	if rel == "" {
		return out
	}
	parts := strings.Split(rel, "/")
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		out = append(out, files.Crumb{Name: part, Path: cur})
	}
	return out
}

// ExportVolumeTarGz packs the volume mountpoint directory into dest as tar.gz.
func ExportVolumeTarGz(mountpoint, dest string, report func(string)) error {
	root := filepath.Clean(strings.TrimSpace(mountpoint))
	if root == "" {
		return fmt.Errorf("卷挂载点无效")
	}
	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("卷挂载点不是目录")
	}
	dest = filepath.Clean(dest)
	tmp := dest + ".partial"
	_ = os.Remove(tmp)
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	count := 0
	err = filepath.Walk(root, func(path string, fi os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		name := rel
		if rel == "." {
			name = "./"
		}
		hdr, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return err
		}
		hdr.Name = name
		hdr.ModTime = fi.ModTime()
		if fi.IsDir() {
			if !strings.HasSuffix(hdr.Name, "/") {
				hdr.Name += "/"
			}
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		rf, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, rf)
		_ = rf.Close()
		if copyErr != nil {
			return copyErr
		}
		count++
		if report != nil && count%200 == 0 {
			report(fmt.Sprintf("已打包 %d 个文件…", count))
		}
		return nil
	})
	if err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return err
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return err
	}
	ok = true
	if report != nil {
		report(fmt.Sprintf("导出完成，共 %d 个文件 · %s", count, time.Now().Format("15:04:05")))
	}
	return nil
}
