package auth

import (
	"path/filepath"
	"testing"
)

func TestBumpEpochInvalidatesLogin(t *testing.T) {
	dir := t.TempDir()
	m, err := LoadSecret(filepath.Join(dir, "jwt.secret"))
	if err != nil {
		t.Fatal(err)
	}
	token, err := m.Sign("admin")
	if err != nil {
		t.Fatal(err)
	}
	if user, err := m.Parse(token); err != nil || user != "admin" {
		t.Fatalf("parse before bump: %q %v", user, err)
	}
	if err := m.BumpEpoch(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Parse(token); err == nil {
		t.Fatal("old token still valid after password change")
	}
	fresh, err := m.Sign("admin")
	if err != nil {
		t.Fatal(err)
	}
	if user, err := m.Parse(fresh); err != nil || user != "admin" {
		t.Fatalf("fresh token: %q %v", user, err)
	}
}
