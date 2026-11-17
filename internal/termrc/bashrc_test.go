package termrc

import (
	"strings"
	"testing"
)

func TestShellStartupUsesSh(t *testing.T) {
	cmd := ShellStartup()
	if len(cmd) != 3 || cmd[0] != "sh" || cmd[1] != "-c" {
		t.Fatalf("unexpected cmd: %#v", cmd)
	}
	if !strings.Contains(cmd[2], "base64") || !strings.Contains(cmd[2], "litepanel_term.rc") {
		t.Fatalf("startup script missing bootstrap pieces: %s", cmd[2])
	}
	if !strings.Contains(cmd[2], "command -v bash") || !strings.Contains(cmd[2], "exec sh -i") {
		t.Fatalf("startup script missing bash fallback: %s", cmd[2])
	}
	abs := ShellStartupAbs()
	if len(abs) != 3 || abs[0] != "/bin/sh" {
		t.Fatalf("abs %#v", abs)
	}
	if !strings.Contains(BashRC, "LS_COLORS=") || !strings.Contains(BashRC, "alias ls=") {
		t.Fatal("BashRC missing color aliases")
	}
	// 兼容旧入口
	if BashStartup()[0] != "sh" || BashStartupAbs()[0] != "/bin/sh" {
		t.Fatal("legacy BashStartup should use sh outer")
	}
}
