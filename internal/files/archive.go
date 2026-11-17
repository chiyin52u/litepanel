package files

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxArchiveBytes = 1 << 30
	maxArchiveFiles = 20000
)

func Compress(src, format, name string) (string, error) {
	src, dest, format, err := PrepareCompress(src, format, name)
	if err != nil {
		return "", err
	}
	if err := writeArchive(src, dest, format); err != nil {
		return "", err
	}
	return dest, nil
}

func Extract(src string) error {
	src, root, format, err := PrepareExtract(src)
	if err != nil {
		return err
	}
	switch format {
	case "zip":
		return extractZip(src, root)
	default:
		return extractTarGz(src, root)
	}
}

func PrepareCompress(src, format, name string) (string, string, string, error) {
	src, err := Clean(src)
	if err != nil {
		return "", "", "", err
	}
	format, err = archiveFormat(format)
	if err != nil {
		return "", "", "", err
	}
	info, err := os.Lstat(src)
	if err != nil {
		return "", "", "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", "", invalid("不能压缩符号链接")
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return "", "", "", invalid("该文件不能压缩")
	}
	base := filepath.Base(src)
	if strings.TrimSpace(name) == "" {
		name = base + archiveExt(format)
	}
	if err := ValidName(name); err != nil {
		return "", "", "", err
	}
	if !strings.HasSuffix(strings.ToLower(name), archiveExt(format)) {
		name += archiveExt(format)
	}
	dest := filepath.Join(filepath.Dir(src), name)
	if _, err := os.Lstat(dest); err == nil {
		return "", "", "", ErrExists
	} else if !os.IsNotExist(err) {
		return "", "", "", err
	}
	return src, dest, format, nil
}

func PrepareExtract(src string) (string, string, string, error) {
	src, err := Clean(src)
	if err != nil {
		return "", "", "", err
	}
	info, err := os.Lstat(src)
	if err != nil {
		return "", "", "", err
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return "", "", "", invalid("不是可解压的压缩包")
	}
	format := sniffArchive(info.Name())
	if format == "" {
		return "", "", "", invalid("只支持解压 zip 和 tar.gz")
	}
	return src, filepath.Dir(src), format, nil
}

func archiveFormat(format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "zip":
		return "zip", nil
	case "tar.gz", "tgz":
		return "tar.gz", nil
	default:
		return "", invalid("只支持 zip 和 tar.gz")
	}
}

func archiveExt(format string) string {
	if format == "tar.gz" {
		return ".tar.gz"
	}
	return ".zip"
}

func sniffArchive(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "tar.gz"
	case strings.HasSuffix(lower, ".zip"):
		return "zip"
	default:
		return ""
	}
}

type archiveItem struct {
	path string
	name string
	dir  bool
}

func collectArchive(src string) ([]archiveItem, error) {
	parent := filepath.Dir(src)
	var items []archiveItem
	err := filepath.WalkDir(src, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if current == src {
				return invalid("不能压缩符号链接")
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(parent, current)
		if err != nil {
			return err
		}
		items = append(items, archiveItem{path: current, name: filepath.ToSlash(rel), dir: info.IsDir()})
		if len(items) > maxArchiveFiles {
			return invalid("文件数量过多")
		}
		return nil
	})
	return items, err
}

func writeArchive(src, dest, format string) error {
	items, err := collectArchive(src)
	if err != nil {
		return err
	}
	tmp := dest + ".part"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	remain := int64(maxArchiveBytes)
	writeErr := writeArchiveBody(file, items, format, &remain)
	closeErr := file.Close()
	if writeErr != nil {
		_ = os.Remove(tmp)
		return writeErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeArchiveBody(file *os.File, items []archiveItem, format string, remain *int64) error {
	if format == "zip" {
		zw := zip.NewWriter(file)
		for _, item := range items {
			name := item.name
			if item.dir {
				name += "/"
			}
			header := &zip.FileHeader{Name: name, Method: zip.Deflate}
			if item.dir {
				header.SetMode(0o755)
			} else {
				header.SetMode(0o644)
			}
			writer, err := zw.CreateHeader(header)
			if err != nil {
				_ = zw.Close()
				return err
			}
			if item.dir {
				continue
			}
			if err := copyFileLimited(writer, item.path, remain); err != nil {
				_ = zw.Close()
				return err
			}
		}
		return zw.Close()
	}
	gzipWriter := gzip.NewWriter(file)
	tw := tar.NewWriter(gzipWriter)
	for _, item := range items {
		info, err := os.Lstat(item.path)
		if err != nil {
			_ = tw.Close()
			_ = gzipWriter.Close()
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			_ = tw.Close()
			_ = gzipWriter.Close()
			return err
		}
		header.Name = item.name
		if item.dir {
			header.Name += "/"
			header.Mode = 0o755
		} else {
			header.Mode = 0o644
		}
		if err := tw.WriteHeader(header); err != nil {
			_ = tw.Close()
			_ = gzipWriter.Close()
			return err
		}
		if item.dir {
			continue
		}
		if err := copyFileLimited(tw, item.path, remain); err != nil {
			_ = tw.Close()
			_ = gzipWriter.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gzipWriter.Close()
		return err
	}
	return gzipWriter.Close()
}

func copyFileLimited(dst io.Writer, src string, remain *int64) error {
	file, err := os.Open(src)
	if err != nil {
		return err
	}
	defer file.Close()
	return copyLimited(dst, file, remain)
}

func copyLimited(dst io.Writer, src io.Reader, remain *int64) error {
	read, err := io.Copy(dst, io.LimitReader(src, *remain+1))
	*remain -= read
	if *remain < 0 {
		return invalid("压缩内容超过 1GB")
	}
	if err != nil {
		return err
	}
	return nil
}

type madePaths struct {
	files []string
	dirs  []string
}

func (m *madePaths) rollback() {
	for i := len(m.files) - 1; i >= 0; i-- {
		_ = os.Remove(m.files[i])
	}
	for i := len(m.dirs) - 1; i >= 0; i-- {
		_ = os.Remove(m.dirs[i])
	}
}

func extractZip(src, root string) error {
	reader, err := zip.OpenReader(src)
	if err != nil {
		return invalid("压缩包无法读取")
	}
	defer reader.Close()
	if len(reader.File) > maxArchiveFiles {
		return invalid("文件数量过多")
	}
	var made madePaths
	remain := int64(maxArchiveBytes)
	for _, file := range reader.File {
		target, err := safeArchivePath(root, file.Name)
		if err != nil {
			made.rollback()
			return err
		}
		if file.FileInfo().IsDir() {
			if err := ensureArchiveDir(root, target, &made); err != nil {
				made.rollback()
				return err
			}
			continue
		}
		if err := ensureArchiveDir(root, filepath.Dir(target), &made); err != nil {
			made.rollback()
			return err
		}
		if _, err := os.Lstat(target); err == nil {
			made.rollback()
			return invalid("目标已存在：" + file.Name)
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			made.rollback()
			return err
		}
		in, err := file.Open()
		if err != nil {
			_ = out.Close()
			made.rollback()
			return err
		}
		err = copyLimited(out, in, &remain)
		_ = in.Close()
		closeErr := out.Close()
		if err != nil || closeErr != nil {
			_ = os.Remove(target)
			made.rollback()
			if err != nil {
				return err
			}
			return closeErr
		}
		made.files = append(made.files, target)
	}
	return nil
}

func extractTarGz(src, root string) error {
	file, err := os.Open(src)
	if err != nil {
		return err
	}
	defer file.Close()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return invalid("压缩包无法读取")
	}
	defer gzipReader.Close()
	reader := tar.NewReader(gzipReader)
	var made madePaths
	remain := int64(maxArchiveBytes)
	count := 0
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			made.rollback()
			return invalid("压缩包无法读取")
		}
		count++
		if count > maxArchiveFiles {
			made.rollback()
			return invalid("文件数量过多")
		}
		target, err := safeArchivePath(root, header.Name)
		if err != nil {
			made.rollback()
			return err
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := ensureArchiveDir(root, target, &made); err != nil {
				made.rollback()
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := ensureArchiveDir(root, filepath.Dir(target), &made); err != nil {
				made.rollback()
				return err
			}
			if _, err := os.Lstat(target); err == nil {
				made.rollback()
				return invalid("目标已存在：" + header.Name)
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err != nil {
				made.rollback()
				return err
			}
			err = copyLimited(out, reader, &remain)
			closeErr := out.Close()
			if err != nil || closeErr != nil {
				_ = os.Remove(out.Name())
				made.rollback()
				if err != nil {
					return err
				}
				return closeErr
			}
			made.files = append(made.files, target)
		default:
			made.rollback()
			return invalid("压缩包包含不支持的内容")
		}
	}
}

func ensureArchiveDir(root, dir string, made *madePaths) error {
	if dir == root {
		return nil
	}
	var missing []string
	current := dir
	for current != root {
		info, err := os.Lstat(current)
		if err == nil {
			if !info.IsDir() {
				return invalid("目标已存在：" + filepath.Base(current))
			}
			break
		}
		if !os.IsNotExist(err) {
			return err
		}
		missing = append(missing, current)
		current = filepath.Dir(current)
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], 0o755); err != nil {
			return err
		}
		made.dirs = append(made.dirs, missing[i])
	}
	return nil
}

func safeArchivePath(root, name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.TrimPrefix(name, "/")
	if name == "" || strings.ContainsRune(name, 0) {
		return "", invalid("压缩包内路径不合法")
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", invalid("压缩包内路径不合法")
	}
	full := filepath.Join(root, filepath.FromSlash(clean))
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", invalid("压缩包内路径不合法")
	}
	return full, nil
}
