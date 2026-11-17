package server

import "testing"

func TestLastLogLine(t *testing.T) {
	logs := "2026-11-08T04:28:10.000000000Z nginx: [emerg] open() \"/usr/local/openresty/1pwaf/data/conf/waf.conf\" failed\n"
	got := lastLogLine(logs)
	if got != `nginx: [emerg] open() "/usr/local/openresty/1pwaf/data/conf/waf.conf" failed` {
		t.Fatalf("%q", got)
	}
	if lastLogLine("\n\n") != "" {
		t.Fatal("empty log")
	}
}
