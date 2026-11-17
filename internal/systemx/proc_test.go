package systemx

import (
	"strings"
	"testing"
	"time"
)

func TestRedactCmdlineHidesSecrets(t *testing.T) {
	got := redactCmdline("redis-server --appendonly yes --requirepass S3cret")
	if strings.Contains(got, "S3cret") || !strings.Contains(got, "--requirepass ***") {
		t.Fatal(got)
	}
	got = redactCmdline("redis-server --requirepass=S3cret")
	if got != "redis-server --requirepass=***" {
		t.Fatal(got)
	}
	got = redactCmdline("mysqld --user=mysql MYSQL_ROOT_PASSWORD=S3cret")
	if strings.Contains(got, "S3cret") || !strings.Contains(got, "MYSQL_ROOT_PASSWORD=***") {
		t.Fatal(got)
	}
	got = redactCmdline("nginx -g daemon off;")
	if got != "nginx -g daemon off;" {
		t.Fatal(got)
	}
}

func TestCPUShareAndRate(t *testing.T) {
	if cpuShare(1, 1.5, time.Second) != 50 {
		t.Fatal(cpuShare(1, 1.5, time.Second))
	}
	if cpuShare(2, 1, time.Second) != 0 {
		t.Fatal("backwards")
	}
	if bytesPerSec(2500, 500, time.Second) != 2000 {
		t.Fatal(bytesPerSec(2500, 500, time.Second))
	}
}

func TestStatusAndSkip(t *testing.T) {
	if statusText([]string{"Z"}) != "僵尸" || statusText([]string{"running"}) != "运行" {
		t.Fatal(statusText([]string{"Z"}), statusText([]string{"running"}))
	}
	if !skipNIC("lo") || !skipNIC("veth123") || skipNIC("eth0") {
		t.Fatal("nic")
	}
	if !skipMount("/var/lib/docker/overlay2") || skipMount("/opt/litepanel") {
		t.Fatal("mount")
	}
}
