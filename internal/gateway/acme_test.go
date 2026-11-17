package gateway

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHTTPConfigKeepsChallenge(t *testing.T) {
	dir := t.TempDir()
	m := New(dir, "/conf.d", dir)
	m.StreamDir = dir
	if _, err := m.Create(Spec{
		Kind:       KindProxy,
		ServerName: "app.example.com",
		Upstream:   "http://10.0.0.8:8080",
		HTTPS:      true,
		Cert:       "BEGIN CERTIFICATE",
		Key:        "PRIVATE KEY",
	}); err != nil {
		t.Fatal(err)
	}
	site, err := m.Get("app.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(site.Content, "if ($scheme") {
		t.Fatalf("redirect would swallow the challenge:\n%s", site.Content)
	}
	challenge := strings.Index(site.Content, "acme-challenge")
	redirect := strings.Index(site.Content, "return 301")
	if challenge < 0 || redirect < 0 || challenge > redirect {
		t.Fatalf("challenge location is not before the redirect:\n%s", site.Content)
	}
}

func TestExplainACME(t *testing.T) {
	err := explainACME(errors.New("DNS problem: NXDOMAIN looking up A for app.example.com"))
	if err == nil || !strings.Contains(err.Error(), "没有解析") {
		t.Fatal(err)
	}
	if _, err := normalizeEmail("not-an-email"); err == nil {
		t.Fatal("bad email accepted")
	}
}

func TestDueRecord(t *testing.T) {
	dir := t.TempDir()
	s := NewIssuer(dir, dir)
	if err := writeRecord(s, "app.example.com", time.Now().Add(10*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := writeRecord(s, "later.example.com", time.Now().Add(60*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	due, err := s.Due(time.Now())
	if err != nil || len(due) != 1 || due[0] != "app.example.com" {
		t.Fatalf("%v %v", due, err)
	}
}

func TestListAndCertCovers(t *testing.T) {
	dir := t.TempDir()
	s := NewIssuer(dir, dir)
	if err := writeRecord(s, "app.example.com", time.Now().Add(60*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Without crt/key files, List skips the record.
	list, err := s.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty list got %v %v", list, err)
	}
	if err := os.WriteFile(s.certCopy("app.example.com"), []byte("not-a-cert"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.keyCopy("app.example.com"), []byte("not-a-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err = s.List()
	if err != nil || len(list) != 1 || list[0].ID != "acme:app.example.com" {
		t.Fatalf("%+v %v", list, err)
	}
	if CertCovers([]byte("nope"), "app.example.com") {
		t.Fatal("invalid cert should not cover")
	}
}

func writeRecord(s *Issuer, domain string, when time.Time) error {
	if err := os.MkdirAll(s.recordDir(), 0o755); err != nil {
		return err
	}
	body, err := json.Marshal(certRecord{Domain: domain, NotAfter: when})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.recordDir(), domain+".json"), body, 0o600)
}
