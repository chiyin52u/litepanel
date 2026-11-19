package dockerx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/registry"
)

// RegistryAuth is login material for a registry host.
type RegistryAuth struct {
	Registry string `json:"registry"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
}

func (s *Service) SaveImage(ctx context.Context, ref string) (io.ReadCloser, string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, "", errEmpty("镜像")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return nil, "", err
	}
	rc, err := cli.ImageSave(ctx, []string{ref})
	if err != nil {
		return nil, "", s.wrap(err)
	}
	return rc, exportFileName(ref), nil
}

func ExportFileName(ref string) string {
	return exportFileName(ref)
}

func exportFileName(ref string) string {
	name := strings.TrimSpace(ref)
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, ":", "_")
	name = strings.ReplaceAll(name, "@", "_")
	name = strings.Trim(name, "._-")
	if name == "" || name == "<none>" {
		name = "image"
	}
	if len(name) > 120 {
		name = name[:120]
	}
	return name + ".tar"
}

func (s *Service) LoadImage(ctx context.Context, r io.Reader, report func(string)) error {
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	resp, err := cli.ImageLoad(ctx, r)
	if err != nil {
		return s.wrap(err)
	}
	defer resp.Body.Close()
	if !resp.JSON {
		_, err := io.Copy(io.Discard, resp.Body)
		return s.wrap(err)
	}
	return consumeJSONStream(resp.Body, report)
}

func (s *Service) TagImage(ctx context.Context, source, target string) error {
	source = strings.TrimSpace(source)
	target, err := NormalizeImage(target)
	if err != nil {
		return err
	}
	if source == "" {
		return errEmpty("源镜像")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	if err := cli.ImageTag(ctx, source, target); err != nil {
		return s.wrap(err)
	}
	return nil
}

func (s *Service) RegistryLogin(ctx context.Context, auth RegistryAuth) (RegistryAuth, error) {
	auth.Registry = normalizeRegistryHost(auth.Registry)
	auth.Username = strings.TrimSpace(auth.Username)
	auth.Password = strings.TrimSpace(auth.Password)
	if auth.Username == "" || auth.Password == "" {
		return RegistryAuth{}, fmt.Errorf("请填写仓库用户名和密码")
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return RegistryAuth{}, err
	}
	cfg := registry.AuthConfig{
		Username:      auth.Username,
		Password:      auth.Password,
		ServerAddress: auth.Registry,
	}
	if _, err := cli.RegistryLogin(ctx, cfg); err != nil {
		return RegistryAuth{}, s.wrap(err)
	}
	return RegistryAuth{Registry: auth.Registry, Username: auth.Username}, nil
}

func (s *Service) Push(ctx context.Context, ref string, auth RegistryAuth, report func(string)) error {
	ref, err := NormalizeImage(ref)
	if err != nil {
		return err
	}
	cli, err := s.conn(ctx)
	if err != nil {
		return err
	}
	encoded, err := encodeRegistryAuth(auth)
	if err != nil {
		return err
	}
	rc, err := cli.ImagePush(ctx, ref, image.PushOptions{RegistryAuth: encoded})
	if err != nil {
		return s.wrap(err)
	}
	defer rc.Close()
	return consumeJSONStream(rc, report)
}

func encodeRegistryAuth(auth RegistryAuth) (string, error) {
	cfg := registry.AuthConfig{
		Username:      strings.TrimSpace(auth.Username),
		Password:      strings.TrimSpace(auth.Password),
		ServerAddress: normalizeRegistryHost(auth.Registry),
	}
	if cfg.ServerAddress == "" {
		cfg.ServerAddress = "https://index.docker.io/v1/"
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(raw), nil
}

func normalizeRegistryHost(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSuffix(raw, "/")
	if raw == "" || raw == "docker.io" || raw == "index.docker.io" || raw == "registry-1.docker.io" {
		return "https://index.docker.io/v1/"
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	return raw
}

// RegistryFromImage returns the registry host used for auth lookup.
func RegistryFromImage(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "https://index.docker.io/v1/"
	}
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	slash := strings.LastIndex(ref, "/")
	if colon := strings.LastIndex(ref, ":"); colon > slash {
		ref = ref[:colon]
	}
	parts := strings.Split(ref, "/")
	if len(parts) < 2 {
		return "https://index.docker.io/v1/"
	}
	host := parts[0]
	if strings.Contains(host, ".") || strings.Contains(host, ":") || host == "localhost" {
		return normalizeRegistryHost(host)
	}
	return "https://index.docker.io/v1/"
}

func consumeJSONStream(r io.Reader, report func(string)) error {
	dec := json.NewDecoder(r)
	var pending string
	var last time.Time
	flush := func(force bool) {
		if pending == "" {
			return
		}
		if !force && time.Since(last) < 700*time.Millisecond {
			return
		}
		if report != nil {
			report(pending)
		}
		pending = ""
		last = time.Now()
	}
	for {
		var msg pullMessage
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			flush(true)
			return err
		}
		text, fatal := formatPull(msg)
		if fatal {
			flush(true)
			return errors.New(text)
		}
		if text == "" {
			continue
		}
		if pullBusy(msg.Status) || strings.Contains(strings.ToLower(msg.Status), "push") || strings.Contains(strings.ToLower(msg.Status), "load") {
			pending = text
			flush(false)
			continue
		}
		flush(true)
		if report != nil {
			report(text)
		}
		last = time.Now()
	}
	flush(true)
	return nil
}
