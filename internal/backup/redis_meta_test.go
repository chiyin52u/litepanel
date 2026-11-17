package backup

import (
	"strings"
	"testing"
)

func TestDatabaseRestoreCommandRedis(t *testing.T) {
	off := false
	cmd := databaseRestoreCommand(DatabaseMeta{
		Engine: "redis", Password: "secret", Maxmemory: "256mb",
		MaxmemoryPolicy: "allkeys-lru", Appendonly: &off,
	})
	if !strings.Contains(cmd, "redis-server") || !strings.Contains(cmd, "--requirepass secret") {
		t.Fatalf("cmd %q", cmd)
	}
	if !strings.Contains(cmd, "--appendonly no") || !strings.Contains(cmd, "--maxmemory 256mb") {
		t.Fatalf("tuning %q", cmd)
	}
	cmd2 := databaseRestoreCommand(DatabaseMeta{Engine: "redis", Password: "p"})
	if !strings.Contains(cmd2, "--appendonly yes") {
		t.Fatalf("default aof %q", cmd2)
	}
}
