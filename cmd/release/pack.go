package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"remotecontrol/internal/version"
)

var versionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func distDir(root string) string {
	return filepath.Join(root, "dist")
}

func pack(root, dist string) ([]string, error) {
	ver := version.Version
	if !versionRe.MatchString(ver) {
		return nil, fmt.Errorf("版本号不可用: %s", ver)
	}
	bootstrap := filepath.Join(root, "deploy", "bootstrap.sh")
	if _, err := os.Stat(bootstrap); err != nil {
		return nil, fmt.Errorf("缺少 %s", bootstrap)
	}
	if err := os.MkdirAll(dist, 0o755); err != nil {
		return nil, err
	}
	stage := filepath.Join(dist, ".stage")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)

	var archives []string
	for _, arch := range []string{"amd64", "arm64"} {
		bin := filepath.Join(stage, "litepanel-"+arch)
		fmt.Printf("编译 linux/%s\n", arch)
		if err := buildBinary(root, arch, bin); err != nil {
			return nil, err
		}
		name := fmt.Sprintf("litepanel-%s-linux-%s.tar.gz", ver, arch)
		dst := filepath.Join(dist, name)
		if err := writeArchive(dst, ver, arch, bin, bootstrap); err != nil {
			return nil, err
		}
		info, err := os.Stat(dst)
		if err != nil {
			return nil, err
		}
		fmt.Printf("已打包 %s（%s 字节）\n", name, formatInt(info.Size()))
		archives = append(archives, name)
	}
	if err := writeSums(dist, archives); err != nil {
		return nil, err
	}
	fmt.Println("已写入 SHA256SUMS")
	archives = append(archives, "SHA256SUMS")
	return archives, nil
}

func cleanDist(dist string) ([]string, error) {
	entries, err := os.ReadDir(dist)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, os.MkdirAll(dist, 0o755)
		}
		return nil, err
	}
	var removed []string
	for _, entry := range entries {
		if !isReleaseArtifact(entry.Name()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dist, entry.Name())); err != nil {
			return removed, err
		}
		removed = append(removed, entry.Name())
	}
	return removed, nil
}

func isReleaseArtifact(name string) bool {
	switch name {
	case "SHA256SUMS", ".stage", "bootstrap.sh":
		return true
	}
	if strings.HasPrefix(name, "litepanel-linux-") {
		return true
	}
	return strings.HasPrefix(name, "litepanel-") && strings.HasSuffix(name, ".tar.gz")
}

func buildBinary(root, arch, dest string) error {
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", dest, "./cmd/panel")
	cmd.Dir = root
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = withBuildEnv(os.Environ(), arch)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("编译 linux/%s 失败: %w", arch, err)
	}
	return nil
}

func withBuildEnv(base []string, arch string) []string {
	out := make([]string, 0, len(base)+3)
	for _, item := range base {
		upper := strings.ToUpper(item)
		if strings.HasPrefix(upper, "GOOS=") || strings.HasPrefix(upper, "GOARCH=") || strings.HasPrefix(upper, "CGO_ENABLED=") {
			continue
		}
		out = append(out, item)
	}
	return append(out, "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
}

func writeArchive(dst, version, arch, binaryPath, bootstrapPath string) error {
	file, err := os.Create(dst)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	base := fmt.Sprintf("litepanel-%s-linux-%s", version, arch)
	err = tw.WriteHeader(&tar.Header{Name: base + "/", Typeflag: tar.TypeDir, Mode: 0o755})
	if err == nil {
		err = addFile(tw, base+"/litepanel", binaryPath, 0o755)
	}
	if err == nil {
		err = addFile(tw, base+"/bootstrap.sh", bootstrapPath, 0o755)
	}
	if cerr := tw.Close(); err == nil {
		err = cerr
	}
	if cerr := gz.Close(); err == nil {
		err = cerr
	}
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}

func addFile(tw *tar.Writer, name, path string, mode int64) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	hdr := &tar.Header{
		Name: name,
		Mode: mode,
		Size: int64(len(body)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = tw.Write(body)
	return err
}

func writeSums(dir string, names []string) error {
	var b strings.Builder
	for _, name := range names {
		sum, err := fileSHA256(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s  %s\n", sum, name)
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(b.String()), 0o644)
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func findRepoRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := cwd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("找不到仓库根目录（需包含 go.mod）")
}

func formatInt(n int64) string {
	s := fmt.Sprintf("%d", n)
	if n < 1000 {
		return s
	}
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	parts = append([]string{s}, parts...)
	return strings.Join(parts, ",")
}
