package gateway

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"remotecontrol/internal/files"
)

const defaultServerConf = `# litepanel-default
server {
    listen 80 default_server;
    listen [::]:80 default_server;
    server_name _;
    root /usr/share/nginx/html;
    index index.html;
    client_max_body_size 50m;

    location ^~ /.well-known/acme-challenge/ {
        default_type text/plain;
        alias /usr/share/nginx/html/.well-known/acme-challenge/;
    }

    error_page 404 /404.html;
    error_page 500 502 503 504 /50x.html;

    location = /404.html {
        internal;
    }
    location = /50x.html {
        internal;
    }

    location / {
        try_files $uri $uri/ =404;
    }
}
`

func defaultIndexHTML(title, body string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "LitePanel"
	}
	body = strings.TrimSpace(body)
	if body == "" {
		body = "服务已就绪。"
	}
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>%s</title>
  <style>
    :root { color-scheme: light dark; }
    body { margin: 0; min-height: 100vh; display: grid; place-items: center; font-family: "Segoe UI", system-ui, sans-serif; background: #f4f7f5; color: #143024; }
    main { max-width: 36rem; padding: 2rem; text-align: center; }
    h1 { margin: 0 0 .75rem; font-size: 1.75rem; }
    p { margin: 0; line-height: 1.6; color: #3d5a4a; }
    code { font-size: .9em; }
  </style>
</head>
<body>
  <main>
    <h1>%s</h1>
    <p>%s</p>
  </main>
</body>
</html>
`, title, title, body)
}

func defaultNotFoundHTML() string {
	return defaultIndexHTML("404", "页面不存在。")
}

func defaultErrorHTML() string {
	return defaultIndexHTML("出错了", "服务暂时不可用，请稍后再试。")
}

// HTMLRoot returns the host path mounted as OpenResty /usr/share/nginx/html.
func HTMLRoot(root string) string {
	return filepath.Join(root, "root")
}

// DefaultPagePaths returns editable default HTML paths under OpenResty root.
func DefaultPagePaths(root string) map[string]string {
	base := HTMLRoot(root)
	return map[string]string{
		"index":    filepath.Join(base, "index.html"),
		"notFound": filepath.Join(base, "404.html"),
		"error":    filepath.Join(base, "50x.html"),
	}
}

// StaticPagePaths returns editable pages for a static site document root.
func StaticPagePaths(hostRoot string) map[string]string {
	hostRoot = filepath.Clean(strings.TrimSpace(hostRoot))
	return map[string]string{
		"index":    filepath.Join(hostRoot, "index.html"),
		"notFound": filepath.Join(hostRoot, "404.html"),
		"error":    filepath.Join(hostRoot, "50x.html"),
	}
}

// EnsureDefaultPages seeds OpenResty default site HTML and catch-all server.
// Existing files are left untouched so user edits survive upgrades.
func EnsureDefaultPages(root string) error {
	htmlRoot := HTMLRoot(root)
	if err := os.MkdirAll(htmlRoot, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(htmlRoot, ".well-known", "acme-challenge"), 0o755); err != nil {
		return err
	}
	pages := map[string]string{
		filepath.Join(htmlRoot, "index.html"): defaultIndexHTML("LitePanel", "OpenResty 已就绪。未匹配到站点时会显示此页，可在网关设置中编辑。"),
		filepath.Join(htmlRoot, "404.html"):   defaultNotFoundHTML(),
		filepath.Join(htmlRoot, "50x.html"):   defaultErrorHTML(),
	}
	for path, body := range pages {
		if err := writeIfMissing(path, body); err != nil {
			return err
		}
	}
	confDir := filepath.Join(root, "conf", "default")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		return err
	}
	return writeIfMissing(filepath.Join(confDir, "00-default.conf"), defaultServerConf)
}

// EnsureStaticPages seeds index / 404 / 50x under a static site root.
func EnsureStaticPages(hostRoot, siteName string) error {
	hostRoot = filepath.Clean(strings.TrimSpace(hostRoot))
	if hostRoot == "" || hostRoot == "." {
		return fmt.Errorf("网站目录不合法")
	}
	if err := os.MkdirAll(hostRoot, 0o755); err != nil {
		return err
	}
	title := strings.TrimSpace(siteName)
	if title == "" {
		title = filepath.Base(hostRoot)
	}
	pages := map[string]string{
		filepath.Join(hostRoot, "index.html"): defaultIndexHTML(title, "把网站文件放在这个目录，或在网关中编辑本页。"),
		filepath.Join(hostRoot, "404.html"):   defaultNotFoundHTML(),
		filepath.Join(hostRoot, "50x.html"):   defaultErrorHTML(),
	}
	for path, body := range pages {
		if err := writeIfMissing(path, body); err != nil {
			return err
		}
	}
	return nil
}

func writeIfMissing(path, body string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o644)
}

// EnsureSitePages seeds static site HTML and refreshes managed nginx conf for error pages.
func (m *Manager) EnsureSitePages(name string) (map[string]string, error) {
	site, err := m.Get(name)
	if err != nil {
		return nil, err
	}
	if site.Kind != KindStatic {
		return nil, fmt.Errorf("只有静态网站支持页面编辑")
	}
	hostRoot := strings.TrimSpace(site.RootHost)
	root := site.Target
	if hostRoot == "" || root == "" {
		host, container, err := m.staticPaths(site.Name)
		if err != nil {
			return nil, err
		}
		if hostRoot == "" {
			hostRoot = host
		}
		if root == "" {
			root = container
		}
	}
	if err := EnsureStaticPages(hostRoot, displayName(site)); err != nil {
		return nil, err
	}
	if site.Managed && root != "" {
		opt := site.Options
		content := m.renderStatic(site.Name, displayName(site), root, site.HTTPS, opt)
		if err := m.Save(site.Name, content); err != nil {
			return nil, err
		}
	}
	return StaticPagePaths(hostRoot), nil
}

// ReplaceStatic clears a static site directory and extracts zipPath into it.
// A zip that cannot be read leaves the current files in place.
func (m *Manager) ReplaceStatic(name, zipPath string) error {
	site, err := m.Get(name)
	if err != nil {
		return err
	}
	if site.Kind != KindStatic {
		return errors.New("只能更新静态网站的文件")
	}
	host := strings.TrimSpace(site.RootHost)
	if host == "" {
		host, _, err = m.staticPaths(site.Name)
	} else {
		host, _, err = m.resolveStaticRoot(site.Name, host)
	}
	if err != nil {
		return err
	}
	info, err := os.Lstat(host)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		if err := os.MkdirAll(host, 0o755); err != nil {
			return err
		}
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("网站目录不合法")
	}
	return files.ReplaceDirFromZip(host, zipPath)
}
