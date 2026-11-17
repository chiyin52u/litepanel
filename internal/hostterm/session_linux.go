//go:build linux

package hostterm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"remotecontrol/internal/termrc"

	"github.com/creack/pty"
)

// Session is an interactive host shell backed by a PTY.
type Session struct {
	cmd    *exec.Cmd
	ptmx   *os.File
	rcPath string
}

// Start launches a login shell on the host with the given TTY size.
func Start(ctx context.Context, cols, rows uint16) (*Session, error) {
	if cols == 0 {
		cols = 120
	}
	if rows == 0 {
		rows = 40
	}
	shell := "/bin/bash"
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}

	var rcPath string
	cmd := exec.CommandContext(ctx, shell)
	if shell == "/bin/bash" {
		f, err := os.CreateTemp("", "litepanel-term-*.rc")
		if err != nil {
			return nil, fmt.Errorf("创建终端配置失败: %w", err)
		}
		rcPath = f.Name()
		if _, err := f.WriteString(termrc.BashRC); err != nil {
			f.Close()
			_ = os.Remove(rcPath)
			return nil, fmt.Errorf("写入终端配置失败: %w", err)
		}
		_ = f.Close()
		cmd.Args = []string{shell, "--rcfile", rcPath, "-i"}
	}

	cmd.Env = append(os.Environ(), termrc.Env()...)
	cmd.Dir = workDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: rows, Cols: cols})
	if err != nil {
		if rcPath != "" {
			_ = os.Remove(rcPath)
		}
		return nil, fmt.Errorf("启动宿主机终端失败: %w", err)
	}
	return &Session{cmd: cmd, ptmx: ptmx, rcPath: rcPath}, nil
}

func (s *Session) Read(p []byte) (int, error)  { return s.ptmx.Read(p) }
func (s *Session) Write(p []byte) (int, error) { return s.ptmx.Write(p) }

func (s *Session) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return nil
	}
	return pty.Setsize(s.ptmx, &pty.Winsize{Rows: rows, Cols: cols})
}

func (s *Session) Close() error {
	if s.ptmx != nil {
		_ = s.ptmx.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Signal(syscall.SIGHUP)
		_ = s.cmd.Process.Kill()
		_, _ = s.cmd.Process.Wait()
	}
	if s.rcPath != "" {
		_ = os.Remove(s.rcPath)
	}
	return nil
}

func workDir() string {
	candidates := []string{"/home/cyAdmin", "/root", "/"}
	for _, dir := range candidates {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			if abs, err := filepath.Abs(dir); err == nil {
				return abs
			}
			return dir
		}
	}
	return "/"
}
