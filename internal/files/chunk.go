package files

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type ChunkSession struct {
	ID        string    `json:"id"`
	Dir       string    `json:"dir"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	ChunkSize int64     `json:"chunkSize"`
	Chunks    int       `json:"chunks"`
	Overwrite bool      `json:"overwrite"`
	CreatedAt time.Time `json:"createdAt"`
}

type ChunkInitResult struct {
	ID        string `json:"id"`
	ChunkSize int64  `json:"chunkSize"`
	Chunks    int    `json:"chunks"`
}

func UploadsRoot(dataDir string) string {
	return filepath.Join(dataDir, "uploads")
}

func InitChunk(dataDir, destDir, name string, size int64, overwrite bool) (ChunkInitResult, error) {
	if size < 0 {
		return ChunkInitResult{}, invalid("文件大小不合法")
	}
	if size > MaxUpload {
		return ChunkInitResult{}, invalid("文件不能超过 10GB")
	}
	if err := ValidName(name); err != nil {
		return ChunkInitResult{}, err
	}
	dir, err := Clean(destDir)
	if err != nil {
		return ChunkInitResult{}, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return ChunkInitResult{}, err
	}
	if !info.IsDir() {
		return ChunkInitResult{}, invalid("目标路径不是目录")
	}
	dst, err := Join(dir, name)
	if err != nil {
		return ChunkInitResult{}, err
	}
	if st, err := os.Lstat(dst); err == nil {
		if st.IsDir() {
			return ChunkInitResult{}, invalid("已存在同名目录")
		}
		if !overwrite {
			return ChunkInitResult{}, ErrExists
		}
	} else if !os.IsNotExist(err) {
		return ChunkInitResult{}, err
	}

	_ = cleanupOldUploads(dataDir)

	chunkSize := int64(DefaultChunkSize)
	chunks := 1
	if size > 0 {
		chunks = int((size + chunkSize - 1) / chunkSize)
	}
	id, err := newUploadID()
	if err != nil {
		return ChunkInitResult{}, err
	}
	root := filepath.Join(UploadsRoot(dataDir), id)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return ChunkInitResult{}, err
	}
	meta := ChunkSession{
		ID: id, Dir: dir, Name: name, Size: size,
		ChunkSize: chunkSize, Chunks: chunks, Overwrite: overwrite,
		CreatedAt: time.Now().UTC(),
	}
	if err := writeChunkMeta(root, meta); err != nil {
		os.RemoveAll(root)
		return ChunkInitResult{}, err
	}
	return ChunkInitResult{ID: id, ChunkSize: chunkSize, Chunks: chunks}, nil
}

func WriteChunk(dataDir, id string, index int, src io.Reader, declared int64) error {
	meta, root, err := loadChunkSession(dataDir, id)
	if err != nil {
		return err
	}
	if index < 0 || index >= meta.Chunks {
		return invalid("分块序号不合法")
	}
	expect := meta.ChunkSize
	if index == meta.Chunks-1 {
		remain := meta.Size - int64(index)*meta.ChunkSize
		if remain < 0 {
			remain = 0
		}
		expect = remain
	}
	if declared >= 0 && declared != expect {
		return invalid("分块大小不正确")
	}
	part := partPath(root, index)
	tmp := part + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(src, expect+1))
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n != expect {
		os.Remove(tmp)
		if n != expect && copyErr == nil && closeErr == nil {
			return invalid("分块大小不正确")
		}
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if err := os.Rename(tmp, part); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func CompleteChunk(dataDir, id string) error {
	meta, root, err := loadChunkSession(dataDir, id)
	if err != nil {
		return err
	}
	for i := 0; i < meta.Chunks; i++ {
		st, err := os.Stat(partPath(root, i))
		if err != nil {
			return invalid(fmt.Sprintf("缺少分块 %d", i))
		}
		expect := meta.ChunkSize
		if i == meta.Chunks-1 {
			remain := meta.Size - int64(i)*meta.ChunkSize
			if remain < 0 {
				remain = 0
			}
			expect = remain
		}
		if st.Size() != expect {
			return invalid(fmt.Sprintf("分块 %d 大小不正确", i))
		}
	}
	dst, err := Join(meta.Dir, meta.Name)
	if err != nil {
		return err
	}
	if st, err := os.Lstat(dst); err == nil {
		if st.IsDir() {
			return invalid("已存在同名目录")
		}
		if !meta.Overwrite {
			return ErrExists
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	tmp := dst + ".uploading"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	var written int64
	for i := 0; i < meta.Chunks; i++ {
		part, err := os.Open(partPath(root, i))
		if err != nil {
			out.Close()
			os.Remove(tmp)
			return err
		}
		n, copyErr := io.Copy(out, part)
		part.Close()
		written += n
		if copyErr != nil {
			out.Close()
			os.Remove(tmp)
			return copyErr
		}
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if written != meta.Size {
		os.Remove(tmp)
		return invalid("合并后大小不正确")
	}
	if err := os.Rename(tmp, dst); err != nil {
		// Windows may need remove first when overwriting
		_ = os.Remove(dst)
		if err2 := os.Rename(tmp, dst); err2 != nil {
			os.Remove(tmp)
			return err2
		}
	}
	_ = os.RemoveAll(root)
	return nil
}

func AbortChunk(dataDir, id string) error {
	id = strings.TrimSpace(id)
	if !validUploadID(id) {
		return invalid("上传会话不合法")
	}
	root := filepath.Join(UploadsRoot(dataDir), id)
	return os.RemoveAll(root)
}

func newUploadID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func validUploadID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func partPath(root string, index int) string {
	return filepath.Join(root, fmt.Sprintf("part-%06d", index))
}

func writeChunkMeta(root string, meta ChunkSession) error {
	body, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, "meta.json"), body, 0o600)
}

func loadChunkSession(dataDir, id string) (ChunkSession, string, error) {
	id = strings.TrimSpace(id)
	if !validUploadID(id) {
		return ChunkSession{}, "", invalid("上传会话不合法")
	}
	root := filepath.Join(UploadsRoot(dataDir), id)
	body, err := os.ReadFile(filepath.Join(root, "meta.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return ChunkSession{}, "", invalid("上传会话不存在或已过期")
		}
		return ChunkSession{}, "", err
	}
	var meta ChunkSession
	if err := json.Unmarshal(body, &meta); err != nil {
		return ChunkSession{}, "", invalid("上传会话损坏")
	}
	if meta.ID != id || meta.Name == "" || meta.Dir == "" || meta.Chunks < 1 {
		return ChunkSession{}, "", invalid("上传会话损坏")
	}
	return meta, root, nil
}

func cleanupOldUploads(dataDir string) error {
	root := UploadsRoot(dataDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	cut := time.Now().Add(-24 * time.Hour)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		metaPath := filepath.Join(root, entry.Name(), "meta.json")
		body, err := os.ReadFile(metaPath)
		if err != nil {
			_ = os.RemoveAll(filepath.Join(root, entry.Name()))
			continue
		}
		var meta ChunkSession
		if json.Unmarshal(body, &meta) != nil || meta.CreatedAt.Before(cut) {
			_ = os.RemoveAll(filepath.Join(root, entry.Name()))
		}
	}
	return nil
}

// ParseChunkIndex converts form field to chunk index.
func ParseChunkIndex(raw string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return 0, invalid("分块序号不合法")
	}
	return n, nil
}
