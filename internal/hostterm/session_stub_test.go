//go:build !linux

package hostterm

import (
	"context"
	"testing"
)

func TestStartUnavailableOnNonLinux(t *testing.T) {
	_, err := Start(context.Background(), 80, 24)
	if err == nil {
		t.Fatal("expected error on non-linux")
	}
}
