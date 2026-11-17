package systemx

import (
	"runtime"
	"strings"
	"testing"
)

func TestDefaultTimezone(t *testing.T) {
	if DefaultTimezone != "Asia/Shanghai" {
		t.Fatal(DefaultTimezone)
	}
}

func TestEnsureHostClockNonLinux(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("linux host")
	}
	msg := EnsureHostClock("")
	if !strings.Contains(msg, "非 Linux") {
		t.Fatalf("got %q", msg)
	}
}
