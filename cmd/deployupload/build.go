package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func buildPanel(cfg config) error {
	if err := os.MkdirAll(filepath.Dir(cfg.LocalBinary), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(cfg.Bootstrap); err != nil {
		return fmt.Errorf("缺少 %s", cfg.Bootstrap)
	}

	fmt.Printf("编译 linux/%s -> %s\n", cfg.Arch, cfg.LocalBinary)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", cfg.LocalBinary, "./cmd/panel")
	cmd.Dir = cfg.Root
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = withBuildEnv(os.Environ(), cfg.Arch)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("编译失败: %w", err)
	}
	info, err := os.Stat(cfg.LocalBinary)
	if err != nil {
		return err
	}
	fmt.Printf("编译完成，%s 字节\n", formatInt(info.Size()))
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
	return append(out,
		"GOOS=linux",
		"GOARCH="+arch,
		"CGO_ENABLED=0",
	)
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
