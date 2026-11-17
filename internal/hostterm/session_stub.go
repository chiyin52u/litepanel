//go:build !linux

package hostterm

import (
	"context"
	"fmt"
	"io"
)

// Session is a placeholder on non-Linux builds.
type Session struct{}

// Start reports that host terminals are Linux-only.
func Start(ctx context.Context, cols, rows uint16) (*Session, error) {
	return nil, fmt.Errorf("宿主机终端仅在 Linux 上可用")
}

func (s *Session) Read(p []byte) (int, error)  { return 0, io.EOF }
func (s *Session) Write(p []byte) (int, error) { return 0, io.ErrClosedPipe }
func (s *Session) Resize(cols, rows uint16) error {
	return fmt.Errorf("宿主机终端仅在 Linux 上可用")
}
func (s *Session) Close() error { return nil }
