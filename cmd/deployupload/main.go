// Command deployupload builds the Linux panel binary and deploys it over SSH/SFTP.
//
//	go run ./cmd/deployupload
//	go build -o bin/deployupload.exe ./cmd/deployupload && .\bin\deployupload.exe
//
// Reads .env in the repo root (see .env.example). Flags override .env values.
// Install paths are fixed in internal/panelpath (not configurable via .env).
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	cfg, err := loadConfig(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	fmt.Println()
	fmt.Println(" LitePanel 发布到服务器")
	fmt.Println(" - 读取仓库根目录 .env（见 .env.example）")
	fmt.Println(" - 交叉编译 linux 面板二进制")
	fmt.Println(" - SSH/SFTP 上传并执行 deploy/bootstrap.sh")
	fmt.Println(" - 已装面板: 只升级二进制；新机器可装 Docker")
	fmt.Println()
	if cfg.EnvLoaded {
		fmt.Println("已加载", cfg.EnvPath)
	} else {
		fmt.Println("未找到 .env，将使用默认值或交互输入（可复制 .env.example 为 .env）")
	}

	fmt.Printf("目标 %s@%s:%d\n", cfg.User, cfg.Host, cfg.Port)
	fmt.Println("二进制", cfg.RemotePath)
	fmt.Println("数据  ", cfg.DataDir)
	fmt.Println("环境  ", cfg.EnvFile)
	fmt.Println("模式  ", cfg.Mode)
	fmt.Println("Docker镜像源", cfg.DockerMirror)
	if cfg.Host == "127.0.0.1" || cfg.Host == "localhost" {
		fmt.Println("警告: DEPLOY_HOST 仍是", cfg.Host, "。请改成云主机公网 IP，并确认安全组放行 22。")
	}
	switch cfg.Mode {
	case "upgrade":
		fmt.Println("升级只替换程序，不改端口/账号/密码/数据")
	case "install":
		fmt.Printf("新装监听 %s，账号 %s\n", cfg.PanelAddr, cfg.PanelUser)
	default:
		fmt.Println("auto：已有面板则只升级（保留端口账号）；否则新装")
		fmt.Printf("新装默认监听 %s，账号 %s\n", cfg.PanelAddr, cfg.PanelUser)
	}
	fmt.Println()

	if err := buildPanel(cfg); err != nil {
		return err
	}
	fmt.Println()
	return uploadAndBootstrap(cfg)
}
