package backup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func List(paths Paths) ([]Info, error) {
	if paths.BackupsDir == "" {
		paths = DefaultPaths(paths.DataDir)
	}
	if err := paths.EnsureBackups(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(paths.BackupsDir)
	if err != nil {
		return nil, err
	}
	out := make([]Info, 0)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".tar.gz") {
			continue
		}
		path := filepath.Join(paths.BackupsDir, name)
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(name, ".tar.gz")
		manifest, err := readManifest(path)
		if err != nil {
			manifest = Manifest{ID: id, CreatedAt: info.ModTime().UTC()}
		}
		if manifest.ID == "" {
			manifest.ID = id
		}
		out = append(out, Info{
			ID: id, Name: name, Path: path, SizeBytes: info.Size(),
			CreatedAt: preferTime(manifest.CreatedAt, info.ModTime()), Manifest: manifest,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func preferTime(a, b time.Time) time.Time {
	if !a.IsZero() {
		return a
	}
	return b.UTC()
}

func Delete(paths Paths, id string) error {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, `/\:`) || strings.Contains(id, "..") {
		return fmt.Errorf("备份 ID 不合法")
	}
	if paths.BackupsDir == "" {
		paths = DefaultPaths(paths.DataDir)
	}
	path := paths.ArchivePath(id)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("备份不存在")
		}
		return err
	}
	return os.Remove(path)
}

func ResolveArchive(paths Paths, id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, `/\:`) || strings.Contains(id, "..") {
		return "", fmt.Errorf("备份 ID 不合法")
	}
	if paths.BackupsDir == "" {
		paths = DefaultPaths(paths.DataDir)
	}
	path := paths.ArchivePath(id)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("备份不存在")
		}
		return "", err
	}
	return path, nil
}

func Inspect(paths Paths, id string) (Info, error) {
	path, err := ResolveArchive(paths, id)
	if err != nil {
		return Info{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return Info{}, err
	}
	manifest, err := readManifest(path)
	if err != nil {
		return Info{}, err
	}
	if manifest.ID == "" {
		manifest.ID = id
	}
	return Info{
		ID: id, Name: filepath.Base(path), Path: path, SizeBytes: st.Size(),
		CreatedAt: preferTime(manifest.CreatedAt, st.ModTime()), Manifest: manifest,
	}, nil
}

func SaveUpload(paths Paths, filename string, src io.Reader) (Info, error) {
	if paths.BackupsDir == "" {
		paths = DefaultPaths(paths.DataDir)
	}
	if err := paths.EnsureBackups(); err != nil {
		return Info{}, err
	}
	filename = filepath.Base(strings.TrimSpace(filename))
	if filename == "" || !strings.HasSuffix(strings.ToLower(filename), ".tar.gz") {
		return Info{}, fmt.Errorf("请上传 .tar.gz 备份文件")
	}
	id := strings.TrimSuffix(filename, ".tar.gz")
	id = strings.TrimSuffix(id, ".tar")
	if id == "" {
		id = time.Now().Format("20060102-150405") + "-upload"
	}
	finalID := id
	for i := 1; ; i++ {
		if _, err := os.Stat(paths.ArchivePath(finalID)); os.IsNotExist(err) {
			break
		}
		finalID = fmt.Sprintf("%s-%d", id, i)
		if i > 100 {
			return Info{}, fmt.Errorf("无法生成唯一备份名")
		}
	}
	tmp := filepath.Join(paths.BackupsDir, "."+finalID+".upload")
	f, err := os.Create(tmp)
	if err != nil {
		return Info{}, err
	}
	if _, err := io.Copy(f, src); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return Info{}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return Info{}, err
	}
	manifest, err := readManifest(tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return Info{}, fmt.Errorf("无效的备份文件: %w", err)
	}
	final := paths.ArchivePath(finalID)
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return Info{}, err
	}
	st, _ := os.Stat(final)
	size := int64(0)
	if st != nil {
		size = st.Size()
	}
	if manifest.ID == "" {
		manifest.ID = finalID
	}
	return Info{
		ID: finalID, Name: finalID + ".tar.gz", Path: final, SizeBytes: size,
		CreatedAt: preferTime(manifest.CreatedAt, time.Now().UTC()), Manifest: manifest,
	}, nil
}
