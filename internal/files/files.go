package files

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	MaxText          = 2 << 20
	MaxSimpleUpload  = 100 << 20 // 单次 multipart 上限
	MaxUpload        = 10 << 30  // 分块上传总上限 10GB
	DefaultChunkSize = 8 << 20   // 8MB
)

var ErrExists = errors.New("文件已存在")

type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func invalid(msg string) error { return &InputError{Msg: msg} }

type Entry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	IsLink  bool   `json:"isLink"`
	Link    string `json:"link,omitempty"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime string `json:"modTime"`
}

type Crumb struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type Listing struct {
	Path   string  `json:"path"`
	Parent string  `json:"parent"`
	Sep    string  `json:"sep"`
	Crumbs []Crumb `json:"crumbs"`
	Items  []Entry `json:"items"`
}

func DefaultRoot() string {
	if runtime.GOOS == "windows" {
		return `C:\`
	}
	return "/opt"
}

func Clean(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", invalid("路径不能为空")
	}
	if strings.ContainsRune(path, 0) {
		return "", invalid("路径不合法")
	}
	cleaned := filepath.Clean(path)
	if !filepath.IsAbs(cleaned) {
		return "", invalid("请使用绝对路径")
	}
	return cleaned, nil
}

func ValidName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return invalid("名称不合法")
	}
	return nil
}

func Join(dir, name string) (string, error) {
	dir, err := Clean(dir)
	if err != nil {
		return "", err
	}
	if err := ValidName(name); err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func List(path string) (Listing, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultRoot()
	}
	path, err := Clean(path)
	if err != nil {
		return Listing{}, err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return Listing{}, err
	}
	items := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(path, entry.Name())
		item := Entry{
			Name:    entry.Name(),
			Path:    full,
			IsDir:   entry.IsDir(),
			IsLink:  entry.Type()&os.ModeSymlink != 0,
			Size:    info.Size(),
			Mode:    info.Mode().String(),
			ModTime: info.ModTime().Format(time.RFC3339),
		}
		if item.IsLink {
			item.Link, _ = os.Readlink(full)
			if target, err := os.Stat(full); err == nil && target.IsDir() {
				item.IsDir = true
			}
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	return Listing{
		Path:   path,
		Parent: parent(path),
		Sep:    string(os.PathSeparator),
		Crumbs: crumbs(path),
		Items:  items,
	}, nil
}

func ReadText(path string) (string, error) {
	path, err := Clean(path)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", invalid("目录不能按文本打开")
	}
	if info.Mode()&os.ModeType != 0 && info.Mode()&os.ModeSymlink == 0 {
		return "", invalid("该文件不能按文本打开")
	}
	if info.Size() > MaxText {
		return "", invalid("文件超过 2MB，请下载后编辑")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if bytes.IndexByte(body, 0) >= 0 {
		return "", invalid("这是二进制文件，请下载")
	}
	return string(body), nil
}

func WriteText(path, content string) error {
	path, err := Clean(path)
	if err != nil {
		return err
	}
	if len(content) > MaxText {
		return invalid("文件内容不能超过 2MB")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return invalid("不能把目录写成文件")
	}
	return os.WriteFile(path, []byte(content), info.Mode().Perm())
}

func Create(path, content string) error {
	path, err := Clean(path)
	if err != nil {
		return err
	}
	if err := ValidName(filepath.Base(path)); err != nil {
		return err
	}
	if len(content) > MaxText {
		return invalid("文件内容不能超过 2MB")
	}
	if _, err := os.Lstat(path); err == nil {
		return ErrExists
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func Mkdir(path string) error {
	path, err := Clean(path)
	if err != nil {
		return err
	}
	if err := ValidName(filepath.Base(path)); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		if os.IsExist(err) {
			return ErrExists
		}
		return err
	}
	return nil
}

func Rename(path, name string) error {
	path, err := Clean(path)
	if err != nil {
		return err
	}
	if isRoot(path) {
		return invalid("不能重命名根目录")
	}
	dst, err := Join(filepath.Dir(path), name)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return ErrExists
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Rename(path, dst)
}

func Remove(path string) error {
	path, err := Clean(path)
	if err != nil {
		return err
	}
	if isRoot(path) {
		return invalid("不能删除根目录")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		return os.RemoveAll(path)
	}
	return os.Remove(path)
}

func SaveUpload(dir, name string, src io.Reader, overwrite bool) error {
	dst, err := Join(dir, name)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(dst); err == nil {
		if info.IsDir() {
			return invalid("已存在同名目录")
		}
		if !overwrite {
			return ErrExists
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	tmp := dst + ".uploading"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(file, io.LimitReader(src, MaxSimpleUpload+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil || n > MaxSimpleUpload {
		os.Remove(tmp)
		if n > MaxSimpleUpload {
			return invalid("单次上传不能超过 100MB，大文件请使用分块上传")
		}
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(dst)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func RegularFile(path string) (string, os.FileInfo, error) {
	path, err := Clean(path)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", nil, err
	}
	if info.IsDir() {
		return "", nil, invalid("不能下载目录")
	}
	if info.Mode()&os.ModeType != 0 && info.Mode()&os.ModeSymlink == 0 {
		return "", nil, invalid("该文件不能下载")
	}
	return path, info, nil
}

var imageExts = []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico"}

func IsImageName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, ext := range imageExts {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func parent(path string) string {
	if isRoot(path) {
		return ""
	}
	return filepath.Dir(path)
}

func isRoot(path string) bool {
	return path == filepath.VolumeName(path)+string(os.PathSeparator)
}

func crumbs(path string) []Crumb {
	root := filepath.VolumeName(path) + string(os.PathSeparator)
	out := []Crumb{{Name: root, Path: root}}
	rest := strings.TrimPrefix(path, root)
	cur := root
	for _, part := range strings.Split(rest, string(os.PathSeparator)) {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		out = append(out, Crumb{Name: part, Path: cur})
	}
	return out
}
