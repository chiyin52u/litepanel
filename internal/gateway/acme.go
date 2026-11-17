package gateway

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-acme/lego/v4/certificate"
	"github.com/go-acme/lego/v4/lego"
	"github.com/go-acme/lego/v4/providers/http/webroot"
	"github.com/go-acme/lego/v4/registration"
)

const renewBefore = 30 * 24 * time.Hour

var (
	ErrManagedOnly = errors.New("只能为本面板创建的站点申请证书")
	ErrHTTPOnly    = errors.New("只有静态网站和反向代理可以申请证书")
)

type Issuer struct {
	DataDir   string
	WebRoot   string
	Directory string
	mu        sync.Mutex
}

type issued struct {
	Certificate string
	Key         string
	NotAfter    time.Time
}

type accountFile struct {
	Email string `json:"email"`
	Key   string `json:"key"`
	URI   string `json:"uri"`
}

type certRecord struct {
	Domain   string    `json:"domain"`
	NotAfter time.Time `json:"notAfter"`
}

// CertInfo is a reusable certificate known to the panel (ACME store or site install).
type CertInfo struct {
	ID       string `json:"id"`
	Domain   string `json:"domain"`
	NotAfter string `json:"notAfter,omitempty"`
	Source   string `json:"source"`
	Label    string `json:"label"`
}

type acmeUser struct {
	email string
	key   crypto.PrivateKey
	reg   *registration.Resource
}

func (u *acmeUser) GetEmail() string                        { return u.email }
func (u *acmeUser) GetRegistration() *registration.Resource { return u.reg }
func (u *acmeUser) GetPrivateKey() crypto.PrivateKey        { return u.key }

func NewIssuer(dataDir, webRoot string) *Issuer {
	if webRoot == "" {
		webRoot = "/opt/litepanel/apps/openresty/openresty/root"
	}
	return &Issuer{DataDir: dataDir, WebRoot: webRoot, Directory: os.Getenv("ACME_DIRECTORY")}
}

func (s *Issuer) Email() string {
	account, err := s.loadAccount()
	if err != nil || account == nil {
		return ""
	}
	return account.Email
}

func (s *Issuer) Obtain(domain, email string) (issued, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	domain = strings.TrimSpace(domain)
	if !strings.Contains(domain, ".") || strings.ContainsAny(domain, " \t\r\n;/\\") {
		return issued{}, errors.New("免费证书只能签发给公网域名")
	}
	user, err := s.user(email)
	if err != nil {
		return issued{}, err
	}
	if err := os.MkdirAll(s.WebRoot, 0o755); err != nil {
		return issued{}, err
	}
	client, err := s.client(user)
	if err != nil {
		return issued{}, explainACME(err)
	}
	provider, err := webroot.NewHTTPProvider(s.WebRoot)
	if err != nil {
		return issued{}, explainACME(err)
	}
	if err := client.Challenge.SetHTTP01Provider(provider); err != nil {
		return issued{}, explainACME(err)
	}
	resource, err := client.Certificate.Obtain(certificate.ObtainRequest{Domains: []string{domain}, Bundle: true})
	if err != nil {
		return issued{}, explainACME(err)
	}
	return s.finish(domain, resource)
}

func (s *Issuer) Renew(domain string) (issued, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, err := s.loadAccount()
	if err != nil || account == nil || account.URI == "" {
		return issued{}, errors.New("还没有 Let's Encrypt 账号")
	}
	user, err := account.user()
	if err != nil {
		return issued{}, err
	}
	client, err := s.client(user)
	if err != nil {
		return issued{}, explainACME(err)
	}
	provider, err := webroot.NewHTTPProvider(s.WebRoot)
	if err != nil {
		return issued{}, explainACME(err)
	}
	if err := client.Challenge.SetHTTP01Provider(provider); err != nil {
		return issued{}, explainACME(err)
	}
	certPEM, err := os.ReadFile(s.certCopy(domain))
	if err != nil {
		return issued{}, errors.New("没有找到可续期的证书")
	}
	keyPEM, err := os.ReadFile(s.keyCopy(domain))
	if err != nil {
		return issued{}, errors.New("没有找到可续期的私钥")
	}
	resource, err := client.Certificate.Renew(certificate.Resource{
		Domain:      domain,
		Certificate: certPEM,
		PrivateKey:  keyPEM,
	}, true, false, "")
	if err != nil {
		return issued{}, explainACME(err)
	}
	return s.finish(domain, resource)
}

func (s *Issuer) List() ([]CertInfo, error) {
	entries, err := os.ReadDir(s.recordDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []CertInfo
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		domain := strings.TrimSuffix(entry.Name(), ".json")
		if domain == "" {
			continue
		}
		if _, err := os.Stat(s.certCopy(domain)); err != nil {
			continue
		}
		if _, err := os.Stat(s.keyCopy(domain)); err != nil {
			continue
		}
		info := CertInfo{
			ID:     "acme:" + domain,
			Domain: domain,
			Source: "acme",
			Label:  domain + "（Let's Encrypt）",
		}
		body, err := os.ReadFile(filepath.Join(s.recordDir(), entry.Name()))
		if err == nil {
			var record certRecord
			if json.Unmarshal(body, &record) == nil && !record.NotAfter.IsZero() {
				info.NotAfter = record.NotAfter.UTC().Format(time.RFC3339)
			}
		}
		if info.NotAfter == "" {
			if raw, err := os.ReadFile(s.certCopy(domain)); err == nil {
				if expires, err := notAfter(raw); err == nil {
					info.NotAfter = expires.UTC().Format(time.RFC3339)
				}
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	return out, nil
}

func (s *Issuer) Load(domain string) (cert, key []byte, err error) {
	domain = strings.TrimSpace(domain)
	if domain == "" || strings.ContainsAny(domain, `/\`) {
		return nil, nil, errors.New("证书标识不合法")
	}
	cert, err = os.ReadFile(s.certCopy(domain))
	if err != nil {
		return nil, nil, errors.New("没有找到该证书")
	}
	key, err = os.ReadFile(s.keyCopy(domain))
	if err != nil {
		return nil, nil, errors.New("没有找到该证书私钥")
	}
	return cert, key, nil
}

func CertCovers(certPEM []byte, host string) bool {
	host = strings.TrimSpace(strings.ToLower(host))
	if host == "" || len(certPEM) == 0 {
		return false
	}
	rest := certPEM
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return false
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return false
		}
		if cert.IsCA {
			continue
		}
		if err := cert.VerifyHostname(host); err == nil {
			return true
		}
		return false
	}
}

func (s *Issuer) Due(now time.Time) ([]string, error) {
	entries, err := os.ReadDir(s.recordDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(s.recordDir(), entry.Name()))
		if err != nil {
			return nil, err
		}
		var record certRecord
		if json.Unmarshal(body, &record) != nil || record.Domain == "" {
			continue
		}
		if !record.NotAfter.After(now.Add(renewBefore)) {
			names = append(names, record.Domain)
		}
	}
	return names, nil
}

func (s *Issuer) finish(domain string, resource *certificate.Resource) (issued, error) {
	if resource == nil || !strings.Contains(string(resource.Certificate), "BEGIN CERTIFICATE") || !strings.Contains(string(resource.PrivateKey), "PRIVATE KEY") {
		return issued{}, errors.New("证书内容不合法")
	}
	expires, err := notAfter(resource.Certificate)
	if err != nil {
		return issued{}, err
	}
	if err := os.MkdirAll(s.recordDir(), 0o755); err != nil {
		return issued{}, err
	}
	if err := os.WriteFile(s.certCopy(domain), resource.Certificate, 0o644); err != nil {
		return issued{}, err
	}
	if err := os.WriteFile(s.keyCopy(domain), resource.PrivateKey, 0o600); err != nil {
		return issued{}, err
	}
	body, err := json.Marshal(certRecord{Domain: domain, NotAfter: expires.UTC()})
	if err != nil {
		return issued{}, err
	}
	if err := os.WriteFile(filepath.Join(s.recordDir(), domain+".json"), body, 0o600); err != nil {
		return issued{}, err
	}
	return issued{Certificate: string(resource.Certificate), Key: string(resource.PrivateKey), NotAfter: expires}, nil
}

func (s *Issuer) client(user *acmeUser) (*lego.Client, error) {
	config := lego.NewConfig(user)
	if s.Directory != "" {
		config.CADirURL = s.Directory
	}
	config.Certificate.Timeout = 90 * time.Second
	return lego.NewClient(config)
}

func (s *Issuer) user(email string) (*acmeUser, error) {
	account, err := s.loadAccount()
	if err != nil {
		return nil, err
	}
	if account != nil && account.URI != "" {
		return account.user()
	}
	email, err = normalizeEmail(email)
	if err != nil {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	user := &acmeUser{email: email, key: key}
	client, err := s.client(user)
	if err != nil {
		return nil, explainACME(err)
	}
	reg, err := client.Registration.Register(registration.RegisterOptions{TermsOfServiceAgreed: true})
	if err != nil {
		reg, err = client.Registration.ResolveAccountByKey()
		if err != nil {
			return nil, explainACME(err)
		}
	}
	user.reg = reg
	encoded, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: encoded})
	if err := s.saveAccount(accountFile{Email: email, Key: string(keyPEM), URI: reg.URI}); err != nil {
		return nil, err
	}
	return user, nil
}

func (account accountFile) user() (*acmeUser, error) {
	block, _ := pem.Decode([]byte(account.Key))
	if block == nil {
		return nil, errors.New("Let's Encrypt 账号无效")
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	user := &acmeUser{email: account.Email, key: key}
	if account.URI != "" {
		user.reg = &registration.Resource{URI: account.URI}
	}
	return user, nil
}

func (s *Issuer) loadAccount() (*accountFile, error) {
	body, err := os.ReadFile(s.accountPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var account accountFile
	if err := json.Unmarshal(body, &account); err != nil {
		return nil, err
	}
	if account.Key == "" {
		return nil, nil
	}
	return &account, nil
}

func (s *Issuer) saveAccount(account accountFile) error {
	if err := os.MkdirAll(filepath.Dir(s.accountPath()), 0o700); err != nil {
		return err
	}
	body, err := json.Marshal(account)
	if err != nil {
		return err
	}
	return os.WriteFile(s.accountPath(), body, 0o600)
}

func normalizeEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return "", errors.New("请填写邮箱，用于注册 Let's Encrypt 账号")
	}
	if len(email) > 254 || !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\r\n;/<>") {
		return "", errors.New("邮箱不合法")
	}
	return email, nil
}

func explainACME(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "NXDOMAIN"), strings.Contains(msg, "no such host"), strings.Contains(strings.ToLower(msg), "dns problem"):
		return errors.New("证书申请失败：域名没有解析到这台服务器")
	case strings.Contains(strings.ToLower(msg), "timeout"), strings.Contains(strings.ToLower(msg), "connection refused"):
		return errors.New("证书申请失败：Let's Encrypt 无法访问该域名的 80 端口")
	case strings.Contains(msg, "rateLimited"), strings.Contains(strings.ToLower(msg), "too many"):
		return errors.New("证书申请失败：申请过于频繁，请稍后再试")
	case strings.Contains(msg, "urn:ietf:params:acme:error:unauthorized"):
		return errors.New("证书申请失败：域名校验未通过，请确认解析和 80 端口")
	default:
		if len(msg) > 280 {
			msg = msg[:280]
		}
		return fmt.Errorf("证书申请失败：%s", msg)
	}
}

func notAfter(certPEM []byte) (time.Time, error) {
	rest := certPEM
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return time.Time{}, errors.New("证书内容不合法")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return time.Time{}, err
		}
		return cert.NotAfter, nil
	}
}

func (s *Issuer) accountPath() string {
	return filepath.Join(s.DataDir, "acme", "account.json")
}

func (s *Issuer) recordDir() string {
	return filepath.Join(s.DataDir, "acme", "certs")
}

func (s *Issuer) certCopy(domain string) string {
	return filepath.Join(s.recordDir(), domain+".crt")
}

func (s *Issuer) keyCopy(domain string) string {
	return filepath.Join(s.recordDir(), domain+".key")
}
