package dockerx

import (
	"testing"
	"time"
)

func TestParseRestartPolicyDefaults(t *testing.T) {
	p, err := ParseRestartPolicy("on-failure")
	if err != nil {
		t.Fatal(err)
	}
	if string(p.Name) != "on-failure" || p.MaximumRetryCount != DefaultBusinessRestartRetries {
		t.Fatalf("%#v", p)
	}
	unlimited, err := ParseRestartPolicy("on-failure:0")
	if err != nil {
		t.Fatal(err)
	}
	if unlimited.MaximumRetryCount != 0 || FormatRestartPolicy(unlimited) != "on-failure:0" {
		t.Fatalf("%#v", unlimited)
	}
	limited, err := ParseRestartPolicy("on-failure:3")
	if err != nil {
		t.Fatal(err)
	}
	if FormatRestartPolicy(limited) != "on-failure:3" {
		t.Fatalf("%s", FormatRestartPolicy(limited))
	}
	keep, err := ParseRestartPolicy("unless-stopped")
	if err != nil || FormatRestartPolicy(keep) != "unless-stopped" {
		t.Fatalf("%v %#v", err, keep)
	}
}

func TestObserveRestartStorm(t *testing.T) {
	id := "storm-test-" + time.Now().Format("150405.000")
	clearRestartStorm(id)
	if observeRestartStorm(id, 1, "running", "unless-stopped") {
		t.Fatal("single restart should not storm")
	}
	for n := 2; n <= 6; n++ {
		observeRestartStorm(id, n, "running", "unless-stopped")
	}
	if !observeRestartStorm(id, 6, "running", "unless-stopped") {
		t.Fatal("expected storm after rapid restarts")
	}
	clearRestartStorm(id)
	if !observeRestartStorm(id, 3, "restarting", "always") {
		t.Fatal("restarting with count>=3 should storm")
	}
	if observeRestartStorm(id, 10, "exited", "no") {
		t.Fatal("policy no should clear storm")
	}
}
