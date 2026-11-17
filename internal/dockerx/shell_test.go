package dockerx

import "testing"

func TestShellSessionImplementsCloser(t *testing.T) {
	var _ interface {
		Read([]byte) (int, error)
		Write([]byte) (int, error)
		Close() error
	} = &ShellSession{}
}
