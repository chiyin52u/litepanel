package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"remotecontrol/internal/panelpath"

	"golang.org/x/term"
)

type config struct {
	Root          string
	EnvPath       string
	EnvLoaded     bool
	Host          string
	Port          int
	User          string
	Password      string
	RemotePath    string
	DataDir       string
	EnvFile       string
	Service       string
	PanelPort     int
	PanelUser     string
	PanelPassword string
	Mode          string
	Arch          string
	DockerMirror  string
	LocalBinary   string
	Bootstrap     string
	HealthURL     string
	PanelAddr     string
}

func loadConfig(args []string) (config, error) {
	fs := flag.NewFlagSet("deployupload", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	host := fs.String("host", "", "服务器地址（覆盖 DEPLOY_HOST）")
	port := fs.Int("port", 0, "SSH 端口（覆盖 DEPLOY_PORT）")
	user := fs.String("user", "", "SSH 用户（覆盖 DEPLOY_USER）")
	password := fs.String("password", "", "SSH 密码（覆盖 DEPLOY_PASSWORD）")
	panelPort := fs.Int("panel-port", 0, "新装面板端口")
	panelUser := fs.String("panel-user", "", "新装面板用户")
	panelPassword := fs.String("panel-password", "", "新装面板密码")
	mode := fs.String("mode", "", "auto / install / upgrade")
	arch := fs.String("arch", "", "amd64 / arm64")
	mirror := fs.String("mirror", "", "tencent / aliyun / none")
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}

	root, err := findRepoRoot()
	if err != nil {
		return config{}, err
	}
	dotenvPath := filepath.Join(root, ".env")
	dotenv, err := readDotEnv(dotenvPath)
	if err != nil {
		return config{}, err
	}

	cfg := config{Root: root, EnvPath: dotenvPath, EnvLoaded: len(dotenv) > 0}
	cfg.Host = pick(*host, dotenv["DEPLOY_HOST"], "127.0.0.1")
	cfg.Port = pickInt(*port, dotenv["DEPLOY_PORT"], 22)
	cfg.User = pick(*user, dotenv["DEPLOY_USER"], "")
	cfg.Password = pick(*password, dotenv["DEPLOY_PASSWORD"], "")
	// 安装布局固定，不读 .env / 参数，避免多种发布方式路径漂移。
	cfg.RemotePath = panelpath.Binary
	cfg.DataDir = panelpath.DataDir
	cfg.EnvFile = panelpath.EnvFile
	cfg.Service = panelpath.Service
	cfg.PanelPort = pickInt(*panelPort, dotenv["DEPLOY_PANEL_PORT"], panelpath.DefaultPort)
	cfg.PanelUser = pick(*panelUser, dotenv["DEPLOY_PANEL_USER"], "admin")
	cfg.PanelPassword = pick(*panelPassword, dotenv["DEPLOY_PANEL_PASSWORD"], "")
	cfg.Mode = pick(*mode, dotenv["DEPLOY_MODE"], "auto")
	cfg.Arch = pick(*arch, dotenv["DEPLOY_ARCH"], "amd64")
	cfg.DockerMirror = pick(*mirror, dotenv["DEPLOY_DOCKER_MIRROR"], "tencent")

	if cfg.User == "" {
		cfg.User, err = readLine("SSH 用户名（也可写入 .env 的 DEPLOY_USER）: ")
		if err != nil {
			return config{}, err
		}
	}
	if cfg.User == "" {
		return config{}, fmt.Errorf("需要填写 SSH 用户名（.env 的 DEPLOY_USER 或 -user）")
	}
	if cfg.Password == "" {
		cfg.Password, err = readPassword("SSH 密码（也可写入 .env 的 DEPLOY_PASSWORD）: ")
		if err != nil {
			return config{}, err
		}
		fmt.Println()
	} else {
		fmt.Println("已使用 .env / 参数中的 SSH 密码")
	}
	if cfg.Password == "" {
		return config{}, fmt.Errorf("需要填写 SSH 密码（.env 的 DEPLOY_PASSWORD 或 -password）")
	}
	if cfg.PanelUser == "" {
		cfg.PanelUser = "admin"
	}
	if cfg.Mode == "install" && len(strings.TrimSpace(cfg.PanelPassword)) < 6 {
		return config{}, fmt.Errorf("新装需要至少 6 位面板密码（DEPLOY_PANEL_PASSWORD 或 -panel-password）")
	}

	switch cfg.DockerMirror {
	case "tencent", "aliyun", "none", "off", "official":
	default:
		return config{}, fmt.Errorf("DEPLOY_DOCKER_MIRROR 只能是 tencent / aliyun / none")
	}
	if cfg.Arch != "amd64" && cfg.Arch != "arm64" {
		return config{}, fmt.Errorf("Arch 只能是 amd64 或 arm64")
	}
	if cfg.Mode != "auto" && cfg.Mode != "install" && cfg.Mode != "upgrade" {
		return config{}, fmt.Errorf("Mode 只能是 auto / install / upgrade")
	}
	if cfg.PanelPort < 1 || cfg.PanelPort > 65535 {
		return config{}, fmt.Errorf("面板端口不合法")
	}
	if cfg.PanelPort == 22 || cfg.PanelPort == 80 || cfg.PanelPort == 443 {
		return config{}, fmt.Errorf("面板端口不能使用 22 / 80 / 443")
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return config{}, fmt.Errorf("SSH 端口不合法")
	}

	cfg.LocalBinary = filepath.Join(root, "bin", "litepanel")
	cfg.Bootstrap = filepath.Join(root, "deploy", "bootstrap.sh")
	cfg.PanelAddr = fmt.Sprintf(":%d", cfg.PanelPort)
	cfg.HealthURL = fmt.Sprintf("http://127.0.0.1:%d/api/health", cfg.PanelPort)
	return cfg, nil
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
	exe, err := os.Executable()
	if err == nil {
		dir = filepath.Dir(exe)
		for i := 0; i < 4; i++ {
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				return dir, nil
			}
			dir = filepath.Dir(dir)
		}
	}
	return "", fmt.Errorf("找不到仓库根目录（需包含 go.mod），请在项目根目录运行")
}

func readDotEnv(path string) (map[string]string, error) {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.IndexByte(line, '=')
		if i < 1 {
			continue
		}
		key := strings.TrimSpace(line[:i])
		val := strings.TrimSpace(line[i+1:])
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		out[key] = val
	}
	return out, nil
}

func pick(cli, env, fallback string) string {
	if strings.TrimSpace(cli) != "" {
		return strings.TrimSpace(cli)
	}
	if strings.TrimSpace(env) != "" {
		return strings.TrimSpace(env)
	}
	return fallback
}

func pickInt(cli int, env string, fallback int) int {
	if cli > 0 {
		return cli
	}
	if strings.TrimSpace(env) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(env))
		if err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func readLine(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	s, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(s), nil
}

func readPassword(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	s, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(s), nil
}
