package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func uploadAndBootstrap(cfg config) error {
	bootRaw, err := os.ReadFile(cfg.Bootstrap)
	if err != nil {
		return fmt.Errorf("找不到 bootstrap %s", cfg.Bootstrap)
	}
	bootRaw = bytesToLF(bootRaw)

	tmp := "/tmp/litepanel.upload"
	tmpBoot := "/tmp/litepanel.bootstrap.sh"
	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	fmt.Printf("连接 %s@%s\n", cfg.User, addr)
	client, hostKey, err := dialSSH(addr, cfg.User, cfg.Password)
	if err != nil {
		return fmt.Errorf("发布失败: %w", err)
	}
	defer client.Close()
	fmt.Println("主机密钥 SHA256:" + hostKey)

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		return fmt.Errorf("打不开 SFTP: %w", err)
	}
	defer sftpClient.Close()

	fmt.Printf("上传二进制 %s -> %s\n", cfg.LocalBinary, tmp)
	if err := putFile(sftpClient, cfg.LocalBinary, tmp, 0o755); err != nil {
		return fmt.Errorf("上传二进制失败: %w", err)
	}
	fmt.Printf("上传安装脚本 -> %s\n", tmpBoot)
	if err := putBytes(sftpClient, bootRaw, tmpBoot, 0o755); err != nil {
		return fmt.Errorf("上传安装脚本失败: %w", err)
	}

	script := strings.Join([]string{
		"set -euo pipefail",
		"export LP_REMOTE=" + shellQuote(cfg.RemotePath),
		"export LP_SERVICE=" + shellQuote(cfg.Service),
		"export LP_HEALTH=" + shellQuote(cfg.HealthURL),
		"export LP_DATA=" + shellQuote(cfg.DataDir),
		"export LP_ENV=" + shellQuote(cfg.EnvFile),
		"export LP_ADDR=" + shellQuote(cfg.PanelAddr),
		"export LP_PANEL_USER=" + shellQuote(cfg.PanelUser),
		"export LP_PANEL_PASSWORD=" + shellQuote(cfg.PanelPassword),
		"export LP_MODE=" + shellQuote(cfg.Mode),
		"export LP_MIRROR=" + shellQuote(cfg.DockerMirror),
		"export LP_TMP=" + shellQuote(tmp),
		"bash " + shellQuote(tmpBoot),
	}, "\n")

	fmt.Println("执行远端安装/升级…")
	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("无法创建 SSH 会话: %w", err)
	}
	defer session.Close()

	stdin, err := session.StdinPipe()
	if err != nil {
		return fmt.Errorf("无法打开远端 stdin: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		return err
	}

	if err := session.Start(script); err != nil {
		return fmt.Errorf("无法启动远端脚本: %w", err)
	}
	_, _ = io.WriteString(stdin, cfg.Password+"\n")
	_ = stdin.Close()

	outBytes, _ := io.ReadAll(stdout)
	errBytes, _ := io.ReadAll(stderr)
	waitErr := session.Wait()
	if text := strings.TrimSpace(string(outBytes)); text != "" {
		fmt.Println(text)
	}
	if text := strings.TrimSpace(string(errBytes)); text != "" {
		fmt.Fprintln(os.Stderr, text)
	}
	if waitErr != nil {
		return fmt.Errorf("远端脚本失败: %w", waitErr)
	}

	fmt.Println("完成")
	fmt.Println("新装默认端口 5612；若是升级则沿用原端口。安全组需放行对应端口。")
	fmt.Printf("示例: http://%s:%s/\n", cfg.Host, strings.TrimPrefix(cfg.PanelAddr, ":"))
	return nil
}

func dialSSH(addr, user, password string) (*ssh.Client, string, error) {
	var fingerprint string
	cfg := &ssh.ClientConfig{
		User: user,
		Auth: []ssh.AuthMethod{
			ssh.Password(password),
			ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = password
				}
				return answers, nil
			}),
		},
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			sum := sha256.Sum256(key.Marshal())
			fingerprint = base64.RawStdEncoding.EncodeToString(sum[:])
			return nil
		},
		Timeout: 30 * time.Second,
	}
	client, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		return nil, "", err
	}
	return client, fingerprint, nil
}

func putFile(client *sftp.Client, local, remote string, mode os.FileMode) error {
	src, err := os.Open(local)
	if err != nil {
		return err
	}
	defer src.Close()
	return writeRemote(client, src, remote, mode)
}

func putBytes(client *sftp.Client, data []byte, remote string, mode os.FileMode) error {
	return writeRemote(client, bytes.NewReader(data), remote, mode)
}

func writeRemote(client *sftp.Client, r io.Reader, remote string, mode os.FileMode) error {
	_ = client.Remove(remote)
	if dir := path.Dir(remote); dir != "" && dir != "." {
		_ = client.MkdirAll(dir)
	}
	dst, err := client.OpenFile(remote, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	defer dst.Close()
	if _, err := io.Copy(dst, r); err != nil {
		return err
	}
	return dst.Chmod(mode)
}

func bytesToLF(raw []byte) []byte {
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return []byte(s)
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
