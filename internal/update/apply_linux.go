//go:build linux

package update

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Start downloads the newer release outside this service and replaces the panel binary.
func Start(ctx context.Context) error {
	info := Check(ctx)
	if !info.Supported {
		if info.Error != "" {
			return errors.New(info.Error)
		}
		return errors.New("不能在线更新")
	}
	if info.Error != "" {
		return errors.New(info.Error)
	}
	if !info.Available {
		return errors.New("已是最新版本")
	}
	return apply(ctx, info)
}

func apply(ctx context.Context, info Info) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	service, err := detectService()
	if err != nil {
		return err
	}
	unit, err := exec.CommandContext(ctx, "systemctl", "cat", service+".service").Output()
	if err != nil {
		return errors.New("读不到面板服务配置")
	}
	remote, envFile, err := ParseUnit(string(unit))
	if err != nil {
		return err
	}
	if err := updateBusy(ctx); err != nil {
		return err
	}
	script, err := Script(info.Latest, info.Arch, remote, envFile, service)
	if err != nil {
		return err
	}
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		return errors.New("写更新脚本失败")
	}
	_ = exec.CommandContext(ctx, "systemctl", "reset-failed", updateUnit).Run()
	cmd := exec.CommandContext(ctx, "systemd-run", "--no-block", "--collect", "--unit="+updateUnit, "/bin/bash", scriptPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = "启动更新失败"
		}
		return errors.New(msg)
	}
	return nil
}

func detectService() (string, error) {
	text, _ := os.ReadFile("/proc/self/cgroup")
	if name := ServiceFromCgroup(string(text)); name != "" {
		if exec.Command("systemctl", "cat", name+".service").Run() == nil {
			return name, nil
		}
	}
	if exec.Command("systemctl", "cat", "litepanel.service").Run() == nil {
		return "litepanel", nil
	}
	return "", errors.New("没有找到面板的 systemd 服务，不能在线更新")
}

func updateBusy(ctx context.Context) error {
	out, _ := exec.CommandContext(ctx, "systemctl", "is-active", updateUnit).Output()
	switch strings.TrimSpace(string(out)) {
	case "active", "activating":
		return errors.New("更新已在进行")
	default:
		return nil
	}
}
