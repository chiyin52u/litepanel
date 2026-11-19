package auth

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

type Manager struct {
	secret    []byte
	epochPath string
	mu        sync.Mutex
	epoch     int64
}

type loginClaims struct {
	Epoch int64 `json:"epoch"`
	jwt.RegisteredClaims
}

func LoadSecret(path string) (*Manager, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		b = make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return nil, err
		}
	}
	if len(b) < 16 {
		return nil, errors.New("jwt 密钥文件无效")
	}
	m := &Manager{secret: b, epochPath: path + ".epoch"}
	m.epoch = m.readEpoch()
	return m, nil
}

func (m *Manager) readEpoch() int64 {
	body, err := os.ReadFile(m.epochPath)
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(body)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func (m *Manager) Epoch() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch
}

func (m *Manager) BumpEpoch() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.epoch = time.Now().Unix()
	return os.WriteFile(m.epochPath, []byte(strconv.FormatInt(m.epoch, 10)), 0o600)
}

func Hash(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func Check(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

func (m *Manager) Sign(username string) (string, error) {
	now := time.Now()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, loginClaims{
		Epoch: m.Epoch(),
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   username,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(24 * time.Hour)),
		},
	})
	signed, err := token.SignedString(m.secret)
	if err != nil {
		return "", fmt.Errorf("签发登录凭证失败: %w", err)
	}
	return signed, nil
}

type fileClaims struct {
	Use  string `json:"use"`
	Path string `json:"path"`
	jwt.RegisteredClaims
}

func (m *Manager) SignDownload(path string) (string, error) {
	return m.signFileClaim("file", path)
}

func (m *Manager) SignImageExport(ref string) (string, error) {
	return m.signFileClaim("image-export", ref)
}

func (m *Manager) signFileClaim(use, path string) (string, error) {
	now := time.Now()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, fileClaims{
		Use:  use,
		Path: path,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(10 * time.Minute)),
		},
	})
	signed, err := token.SignedString(m.secret)
	if err != nil {
		return "", fmt.Errorf("签发下载凭证失败: %w", err)
	}
	return signed, nil
}

func (m *Manager) ParseDownload(raw string) (string, error) {
	return m.parseFileClaim(raw, "file")
}

func (m *Manager) ParseImageExport(raw string) (string, error) {
	return m.parseFileClaim(raw, "image-export")
}

func (m *Manager) parseFileClaim(raw, use string) (string, error) {
	claims := &fileClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("签名算法不正确")
		}
		return m.secret, nil
	})
	if err != nil || !token.Valid || claims.Use != use || claims.Path == "" {
		return "", errors.New("下载链接已失效")
	}
	return claims.Path, nil
}

func (m *Manager) Parse(raw string) (string, error) {
	claims := &loginClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("签名算法不正确")
		}
		return m.secret, nil
	})
	if err != nil || !token.Valid {
		return "", errors.New("登录已过期")
	}
	if claims.Subject == "" {
		return "", errors.New("登录已过期")
	}
	if claims.Epoch != m.Epoch() {
		return "", errors.New("登录已过期，请重新登录")
	}
	return claims.Subject, nil
}

func RandomPassword(n int) (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	for i := range buf {
		buf[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(buf), nil
}
