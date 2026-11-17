package dockerx

import (
	"context"
	"fmt"
	"io"

	"remotecontrol/internal/termrc"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
)

// ShellSession is an interactive TTY exec attached to a running container.
type ShellSession struct {
	ExecID string
	attach types.HijackedResponse
}

func (s *ShellSession) Read(p []byte) (int, error) {
	return s.attach.Reader.Read(p)
}

func (s *ShellSession) Write(p []byte) (int, error) {
	return s.attach.Conn.Write(p)
}

func (s *ShellSession) Close() error {
	s.attach.Close()
	return nil
}

// AttachShell starts an interactive bash/sh session inside the container.
func (s *Service) AttachShell(ctx context.Context, id string, cols, rows uint) (*ShellSession, error) {
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	info, err := cli.ContainerInspect(ctx, id)
	if err != nil {
		return nil, s.wrap(err)
	}
	if info.State == nil || !info.State.Running {
		return nil, fmt.Errorf("容器未运行，无法打开终端")
	}
	if cols == 0 {
		cols = 120
	}
	if rows == 0 {
		rows = 40
	}
	size := [2]uint{rows, cols}
	// 外层必须是 sh/ash：ExecCreate 在 bash 不存在时仍会成功，失败发生在 Attach 后，
	// 那时已无法回退。alpine 等镜像通常只有 busybox sh。
	variants := [][]string{
		termrc.ShellStartup(),
		termrc.ShellStartupAbs(),
		{"sh", "-i"},
		{"/bin/sh", "-i"},
		{"ash", "-i"},
		{"/bin/ash", "-i"},
	}
	var execID string
	var lastErr error
	for _, argv := range variants {
		created, err := cli.ContainerExecCreate(ctx, id, container.ExecOptions{
			AttachStdin:  true,
			AttachStdout: true,
			AttachStderr: true,
			Tty:          true,
			Cmd:          argv,
			Env:          termrc.Env(),
			ConsoleSize:  &size,
		})
		if err != nil {
			lastErr = err
			continue
		}
		execID = created.ID
		lastErr = nil
		break
	}
	if execID == "" {
		if lastErr == nil {
			return nil, fmt.Errorf("容器内没有可用的 shell（bash/sh）")
		}
		return nil, s.wrap(lastErr)
	}
	attach, err := cli.ContainerExecAttach(ctx, execID, container.ExecAttachOptions{Tty: true})
	if err != nil {
		return nil, s.wrap(err)
	}
	_ = cli.ContainerExecResize(ctx, execID, container.ResizeOptions{Height: rows, Width: cols})
	return &ShellSession{ExecID: execID, attach: attach}, nil
}

// ResizeShell updates the TTY size for an active container exec.
func (s *Service) ResizeShell(ctx context.Context, execID string, cols, rows uint) error {
	if execID == "" {
		return fmt.Errorf("会话无效")
	}
	if cols == 0 || rows == 0 {
		return nil
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	if err := cli.ContainerExecResize(ctx, execID, container.ResizeOptions{Height: rows, Width: cols}); err != nil {
		return s.wrap(err)
	}
	return nil
}

// Ensure ShellSession implements io.ReadWriteCloser.
var _ io.ReadWriteCloser = (*ShellSession)(nil)
