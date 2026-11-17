package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCertExpireReadsLeaf(t *testing.T) {
	dir := t.TempDir()
	www := t.TempDir()
	m := New(dir, "/usr/local/openresty/nginx/conf/conf.d", www)
	m.StreamDir = filepath.Join(dir, "stream.d")
	expires := time.Date(2027, 3, 1, 8, 30, 0, 0, time.UTC)
	raw := testCertificate(t, expires)

	panelCert := filepath.Join(dir, "app.example.com.fullchain.pem")
	if err := os.WriteFile(panelCert, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	panelConf := "server {\n  server_name app.example.com;\n  listen 443 ssl;\n  ssl_certificate /usr/local/openresty/nginx/conf/conf.d/app.example.com.fullchain.pem;\n  location / { proxy_pass http://10.0.0.8:80; }\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "app.example.com.conf"), []byte(panelConf), 0o644); err != nil {
		t.Fatal(err)
	}

	sslDir := filepath.Join(www, "sites", "www.example.com", "ssl")
	if err := os.MkdirAll(sslDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sslDir, "fullchain.pem"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	siteConf := "server {\n  server_name www.example.com;\n  listen 443 ssl;\n  ssl_certificate /www/sites/www.example.com/ssl/fullchain.pem;\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "www.example.com.conf"), []byte(siteConf), 0o644); err != nil {
		t.Fatal(err)
	}

	sites, err := m.List()
	if err != nil || len(sites) != 2 {
		t.Fatalf("%v %+v", err, sites)
	}
	for _, site := range sites {
		got, err := time.Parse(time.RFC3339, site.CertExpire)
		if err != nil || !got.Equal(expires) {
			t.Fatalf("%s expire %q %v", site.Name, site.CertExpire, err)
		}
	}
}

func testCertificate(t *testing.T, notAfter time.Time) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             notAfter.Add(-365 * 24 * time.Hour),
		NotAfter:              notAfter,
		DNSNames:              []string{"app.example.com"},
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
