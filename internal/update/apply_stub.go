//go:build !linux

package update

import (
	"context"
	"errors"
)

// Start reports that online update runs only under systemd on Linux.
func Start(ctx context.Context) error {
	info := Check(ctx)
	if info.Error != "" {
		return errors.New(info.Error)
	}
	return errors.New("仅 Linux 上以 systemd 安装的面板可以在线更新")
}
