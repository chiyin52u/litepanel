package gateway

import (
	"archive/zip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCreateListDisable(t *testing.T) {
	dir := t.TempDir()
	m := New(dir, "/conf.d", "")
	m.StreamDir = filepath.Join(dir, "stream.d")
	content, err := m.Create(Spec{ServerName: "app.example.com", Upstream: "http://10.0.0.8:8080"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "litepanel-gateway") || !strings.Contains(content, "proxy_pass http://10.0.0.8:8080;") || strings.Contains(content, "resolver ") {
		t.Fatalf("bad config:\n%s", content)
	}
	sites, err := m.List()
	if err != nil || len(sites) != 1 || !sites[0].Managed || sites[0].ProxyPass != "http://10.0.0.8:8080" {
		t.Fatalf("%+v %v", sites, err)
	}
	if err := m.SetEnabled("app.example.com", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "app.example.com.conf.disabled")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(Spec{ServerName: "../evil", Upstream: "http://10.0.0.1"}); err == nil {
		t.Fatal("bad name accepted")
	}
	if _, err := m.Create(Spec{ServerName: "ok.example", Upstream: "http://10.0.0.1; rm"}); err == nil {
		t.Fatal("bad upstream accepted")
	}
}

func TestNamedUpstreamResolvesOnRequest(t *testing.T) {
	dir := t.TempDir()
	m := New(dir, "/conf.d", "")
	m.StreamDir = filepath.Join(dir, "stream.d")
	content, err := m.Create(Spec{ServerName: "api.example.com", Upstream: "http://web-api:8080"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"resolver 127.0.0.11", "set $upstream_host web-api;", "proxy_pass http://$upstream_host:8080;"} {
		if !strings.Contains(content, want) {
			t.Fatalf("missing %s\n%s", want, content)
		}
	}
	site, err := m.Get("api.example.com")
	if err != nil || site.ProxyPass != "http://web-api:8080" {
		t.Fatalf("%+v %v", site, err)
	}
	if _, err := m.Create(Spec{Kind: KindStream, ServerName: "db", Listen: "13306", Protocol: "tcp", Upstream: "mysql:3306"}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(m.StreamDir, "db.conf"))
	if err != nil || !strings.Contains(string(body), "set $upstream_host mysql;") || !strings.Contains(string(body), "proxy_pass $upstream_host:3306;") {
		t.Fatalf("%s %v", body, err)
	}
	stream, err := m.Get("db")
	if err != nil || stream.ProxyPass != "mysql:3306" {
		t.Fatalf("%+v %v", stream, err)
	}
}

func TestIncludedProxy(t *testing.T) {
	dir := t.TempDir()
	www := t.TempDir()
	proxyDir := filepath.Join(www, "sites", "app.example", "proxy")
	if err := os.MkdirAll(proxyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proxyDir, "root.conf"), []byte("proxy_pass http://172.18.0.5:80;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	conf := "server {\n  server_name app.example;\n  listen 80;\n  include /www/sites/app.example/proxy/*.conf;\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "app.example.conf"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(dir, "/conf.d", www)
	m.StreamDir = filepath.Join(dir, "stream.d")
	sites, err := m.List()
	if err != nil || len(sites) != 1 || sites[0].ProxyPass != "http://172.18.0.5:80" {
		t.Fatalf("%+v %v", sites, err)
	}
	if got := m.hostInclude("/www/../etc/passwd"); got != "" {
		t.Fatal(got)
	}
}

func TestHTTPSAndRestore(t *testing.T) {
	dir := t.TempDir()
	m := New(dir, "/usr/local/openresty/nginx/conf/conf.d", "")
	m.StreamDir = filepath.Join(dir, "stream.d")
	if _, err := m.Create(Spec{
		ServerName: "secure.example.com",
		Upstream:   "https://10.1.0.9:443",
		HTTPS:      true,
		Cert:       "CERT",
		Key:        "KEY",
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := m.Backup("secure.example.com")
	if err != nil || !snap.Enabled || !strings.Contains(snap.Content, "/usr/local/openresty/nginx/conf/conf.d/secure.example.com.fullchain.pem") {
		t.Fatalf("backup %+v %v", snap, err)
	}
	key, err := os.ReadFile(filepath.Join(dir, "secure.example.com.privkey.pem"))
	if err != nil || string(key) != "KEY" {
		t.Fatalf("key %q %v", key, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "secure.example.com.privkey.pem"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("key mode %v %v", info, err)
		}
	}
	if err := m.SetEnabled("secure.example.com", false); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete("secure.example.com"); err != nil {
		t.Fatal(err)
	}
	snap.Enabled = false
	if err := m.Restore("secure.example.com", snap); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secure.example.com.conf.disabled")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secure.example.com.conf")); !os.IsNotExist(err) {
		t.Fatal("enabled file should stay absent")
	}
}

func TestStaticAndStream(t *testing.T) {
	dir := t.TempDir()
	www := t.TempDir()
	m := New(dir, "/conf.d", www)
	m.StreamDir = filepath.Join(dir, "stream.d")
	if _, err := m.Create(Spec{Kind: KindStatic, ServerName: "www.example.com"}); err != nil {
		t.Fatal(err)
	}
	index, err := os.ReadFile(filepath.Join(www, "sites", "www.example.com", "index", "index.html"))
	if err != nil || !strings.Contains(string(index), "www.example.com") {
		t.Fatalf("index %q %v", index, err)
	}
	sites, err := m.List()
	if err != nil || len(sites) != 1 || sites[0].Kind != KindStatic || sites[0].RootHost == "" {
		t.Fatalf("%+v %v", sites, err)
	}
	custom := filepath.Join(www, "apps", "vue-dist")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(Spec{Kind: KindStatic, ServerName: "app.custom.com", Root: custom}); err != nil {
		t.Fatal(err)
	}
	customSite, err := m.Get("app.custom.com")
	if err != nil || customSite.RootHost != custom || customSite.Target != "/www/apps/vue-dist" {
		t.Fatalf("custom root %+v %v", customSite, err)
	}
	if _, err := m.Create(Spec{Kind: KindStatic, ServerName: "bad.root.com", Root: filepath.Join(t.TempDir(), "outside")}); err == nil {
		t.Fatal("root outside www accepted")
	}
	if _, err := m.Create(Spec{Kind: KindStream, ServerName: "web", Listen: "80", Upstream: "10.0.0.1:80"}); err == nil {
		t.Fatal("port 80 accepted")
	}
	if _, err := m.Create(Spec{Kind: KindStream, ServerName: "db", Listen: "13306", Protocol: "tcp", Upstream: "172.18.0.2:3306"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(Spec{Kind: KindStream, ServerName: "dns", Listen: "1053", Protocol: "udp", Upstream: "127.0.0.1:53"}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(m.StreamDir, "dns.conf"))
	if err != nil || !strings.Contains(string(body), "listen 1053 udp;") || !strings.Contains(string(body), "proxy_pass 127.0.0.1:53;") {
		t.Fatalf("%s %v", body, err)
	}
	if _, err := m.Create(Spec{Kind: KindStream, ServerName: "db2", Listen: "13306", Upstream: "10.0.0.2:3306"}); err == nil {
		t.Fatal("duplicate port accepted")
	}
	snap, err := m.Backup("db")
	if err != nil || snap.Dir != m.StreamDir {
		t.Fatalf("%+v %v", snap, err)
	}
	if err := m.Delete("www.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(www, "sites", "www.example.com")); !os.IsNotExist(err) {
		t.Fatal("static dir should be removed")
	}
}

func TestVisualUpdate(t *testing.T) {
	dir := t.TempDir()
	www := t.TempDir()
	m := New(dir, "/conf.d", www)
	m.StreamDir = filepath.Join(dir, "stream.d")
	if _, err := m.Create(Spec{ServerName: "app.example.com", Upstream: "http://10.0.0.8:8080"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Update("app.example.com", Spec{Upstream: "http://10.0.0.9:8080"}); err != nil {
		t.Fatal(err)
	}
	site, err := m.Get("app.example.com")
	if err != nil || site.ProxyPass != "http://10.0.0.9:8080" || !strings.Contains(site.Content, marker) {
		t.Fatalf("%+v %v", site, err)
	}
	if _, err := m.Create(Spec{Kind: KindStream, ServerName: "db", Listen: "13306", Protocol: "tcp", Upstream: "172.18.0.2:3306"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Update("db", Spec{Listen: "13306", Protocol: "tcp", Upstream: "172.18.0.3:3306"}); err != nil {
		t.Fatal(err)
	}
	stream, err := m.Get("db")
	if err != nil || stream.ProxyPass != "172.18.0.3:3306" || stream.Listen != "13306" {
		t.Fatalf("%+v %v", stream, err)
	}

	proxyDir := filepath.Join(www, "sites", "www.example.com", "proxy")
	if err := os.MkdirAll(proxyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	include := "location / {\n  proxy_set_header Host $host;\n  proxy_pass http://172.18.0.5:80;\n}\n"
	if err := os.WriteFile(filepath.Join(proxyDir, "root.conf"), []byte(include), 0o644); err != nil {
		t.Fatal(err)
	}
	main := "server {\n  server_name www.example.com;\n  listen 80;\n  listen 443 ssl;\n  include /www/sites/www.example.com/proxy/*.conf;\n  ssl_certificate /www/sites/www.example.com/ssl/fullchain.pem;\n}\n"
	mainPath := filepath.Join(dir, "www.example.com.conf")
	if err := os.WriteFile(mainPath, []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.Update("www.example.com", Spec{Upstream: "http://172.18.0.5:80"}); err != nil {
		t.Fatal(err)
	}
	same, err := os.ReadFile(mainPath)
	if err != nil || string(same) != main {
		t.Fatalf("main config changed:\n%s", same)
	}
	if err := m.Update("www.example.com", Spec{Upstream: "http://172.18.0.6:80"}); err != nil {
		t.Fatal(err)
	}
	same, err = os.ReadFile(mainPath)
	if err != nil || string(same) != main {
		t.Fatalf("main config changed:\n%s", same)
	}
	got, err := os.ReadFile(filepath.Join(proxyDir, "root.conf"))
	if err != nil || !strings.Contains(string(got), "proxy_pass http://172.18.0.6:80;") || !strings.Contains(string(got), "proxy_set_header Host $host;") {
		t.Fatalf("%s %v", got, err)
	}
	if err := m.Update("custom.example", Spec{Upstream: "http://10.0.0.1:80"}); err == nil {
		t.Fatal("missing site updated")
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.example.conf"), []byte("server { server_name notes.example; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.Update("notes.example", Spec{}); err == nil {
		t.Fatal("custom site updated")
	}
}

func TestAdvancedProxy(t *testing.T) {
	dir := t.TempDir()
	m := New(dir, "/usr/local/openresty/nginx/conf/conf.d", "")
	opt := &Options{
		Aliases:     "www.example.com",
		BodySize:    "20m",
		ConnectSec:  15,
		SendSec:     30,
		ReadSec:     120,
		Websocket:   true,
		Paths:       "/api/ http://web-api:8080",
		ReqHeaders:  "X-App: litepanel",
		RespHeaders: "X-Frame-Options: SAMEORIGIN",
		AuthUser:    "admin",
		AuthPass:    "secret",
		Allow:       "10.0.0.0/8",
		ExpiresDays: 7,
		HSTS:        true,
		Extra:       "add_header X-Test \"ok\";",
	}
	content, err := m.Create(Spec{ServerName: "app.example.com", Upstream: "http://10.0.0.8:8080", HTTPS: true, Cert: "CERT", Key: "KEY", Options: opt})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"server_name app.example.com www.example.com;",
		"client_max_body_size 20m;",
		"proxy_pass http://10.0.0.8:8080;",
		"proxy_buffering off;",
		"proxy_connect_timeout 15s;",
		"proxy_read_timeout 120s;",
		"location ^~ /api/ {",
		"set $upstream_host web-api;",
		"proxy_set_header X-App \"litepanel\";",
		"add_header X-Frame-Options \"SAMEORIGIN\" always;",
		"auth_basic \"登录\";",
		"allow 10.0.0.0/8;",
		"deny all;",
		"expires 7d;",
		"Strict-Transport-Security",
		"add_header X-Test \"ok\";",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("missing %s\n%s", want, content)
		}
	}
	if strings.Count(content, "resolver ") != 1 {
		t.Fatalf("resolver leaked into the main location\n%s", content)
	}
	site, err := m.Get("app.example.com")
	if err != nil || site.ProxyPass != "http://10.0.0.8:8080" || site.Options.Aliases != "www.example.com" || site.Options.AuthUser != "admin" || site.Options.AuthHash == "" {
		t.Fatalf("%+v %v", site.Options, err)
	}
	auth, err := os.ReadFile(filepath.Join(dir, "app.example.com.auth"))
	if err != nil || !strings.Contains(string(auth), "admin:") {
		t.Fatalf("auth file %q %v", auth, err)
	}
	kept := site.Options
	kept.AuthPass = ""
	if err := m.Update("app.example.com", Spec{Upstream: "http://10.0.0.9:8080", HTTPS: true, Options: &kept}); err != nil {
		t.Fatal(err)
	}
	again, err := m.Get("app.example.com")
	if err != nil || again.ProxyPass != "http://10.0.0.9:8080" || again.Options.AuthHash != site.Options.AuthHash || again.Options.ReadSec != 120 {
		t.Fatalf("%+v %v", again, err)
	}
	if _, err := m.Create(Spec{ServerName: "bad.example", Upstream: "http://10.0.0.1:80", Options: &Options{Extra: "}"}}); err == nil {
		t.Fatal("broken snippet accepted")
	}
	info, err := os.Stat(filepath.Join(dir, "app.example.com.auth"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("auth file mode %#o", info.Mode().Perm())
	}
}

func TestCleanExtraRejectsDangerous(t *testing.T) {
	if _, err := cleanExtra(`add_header X-Test "ok";`); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`include /etc/nginx/evil.conf;`,
		`proxy_pass http://evil;`,
		`lua_shared_dict x 1m;`,
		`location / { return 200; }`,
		`root /tmp;`,
	} {
		if _, err := cleanExtra(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestAdvancedStaticAndStream(t *testing.T) {
	dir := t.TempDir()
	www := t.TempDir()
	m := New(dir, "/conf.d", www)
	m.StreamDir = filepath.Join(dir, "stream.d")
	if _, err := m.Create(Spec{Kind: KindStatic, ServerName: "www.example.com", Options: &Options{SPA: true, AutoIndex: true, Index: "index.html app.html", ExpiresDays: 30, Allow: "192.168.1.10"}}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "www.example.com.conf"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{"try_files $uri $uri/ /index.html;", "autoindex on;", "index index.html app.html;", "expires 30d;", "allow 192.168.1.10;"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s\n%s", want, text)
		}
	}
	if _, err := m.Create(Spec{Kind: KindStatic, ServerName: "vue.example.com", Options: &Options{
		SPA: true, Paths: "/api/ http://web-api:8080/\n/admin-api/ http://10.0.0.8:8081",
		Websocket: true, ConnectSec: 20, SendSec: 30, ReadSec: 120, ReqHeaders: "X-App: vue",
	}}); err != nil {
		t.Fatal(err)
	}
	vueBody, err := os.ReadFile(filepath.Join(dir, "vue.example.com.conf"))
	if err != nil {
		t.Fatal(err)
	}
	vue := string(vueBody)
	for _, want := range []string{
		"try_files $uri $uri/ /index.html;",
		"location = /index.html {",
		"Cache-Control \"no-cache, no-store, must-revalidate\"",
		"error_page 404 /index.html;",
		"location ^~ /api/ {",
		"rewrite ^/api(/.*)$ $1 break;",
		"set $upstream_host web-api;",
		"proxy_pass http://$upstream_host:8080;",
		"location ^~ /admin-api/ {",
		"proxy_pass http://10.0.0.8:8081;",
		"proxy_set_header Connection \"upgrade\";",
		"proxy_buffering off;",
		"proxy_connect_timeout 20s;",
		"proxy_set_header X-App \"vue\";",
	} {
		if !strings.Contains(vue, want) {
			t.Fatalf("missing %s\n%s", want, vue)
		}
	}
	if strings.Contains(vue, "proxy_pass http://$upstream_host:8080/;") {
		t.Fatal("strip should use rewrite, not URI in proxy_pass")
	}
	// Path proxy must use ^~ so /api/foo.png is not stolen by the asset-cache regex.
	if _, err := m.Create(Spec{Kind: KindStatic, ServerName: "assets.example.com", Options: &Options{
		SPA: true, ExpiresDays: 30, Paths: "/prod-api/ http://web-api:8080/",
	}}); err != nil {
		t.Fatal(err)
	}
	assetsBody, err := os.ReadFile(filepath.Join(dir, "assets.example.com.conf"))
	if err != nil {
		t.Fatal(err)
	}
	assets := string(assetsBody)
	apiAt := strings.Index(assets, "location ^~ /prod-api/ {")
	regexAt := strings.Index(assets, "location ~* \\.(?:css|js|mjs|png")
	if apiAt < 0 || regexAt < 0 || apiAt > regexAt {
		t.Fatalf("path proxy must precede asset regex and use ^~\n%s", assets)
	}
	if _, err := m.Create(Spec{Kind: KindStatic, ServerName: "modes.example.com", Options: &Options{
		SPA: true, Paths: "exact /health http://web-api:8080\nregex ^/api/v[0-9]+/ http://10.0.0.8:8081\niregex ^/Admin/ http://10.0.0.8:8081",
	}}); err != nil {
		t.Fatal(err)
	}
	modesBody, err := os.ReadFile(filepath.Join(dir, "modes.example.com.conf"))
	if err != nil {
		t.Fatal(err)
	}
	modes := string(modesBody)
	for _, want := range []string{
		"location = /health {",
		"location ~ ^/api/v[0-9]+/ {",
		"location ~* ^/Admin/ {",
	} {
		if !strings.Contains(modes, want) {
			t.Fatalf("missing %s\n%s", want, modes)
		}
	}
	if strings.Contains(modes, "rewrite ^/health") {
		t.Fatal("exact mode should not strip-rewrite")
	}
	if got := proxyPassTarget("http://api-box:9000/v1/"); got != "http://$upstream_host:9000/v1/" {
		t.Fatalf("proxyPassTarget path %s", got)
	}
	if got := proxyPassTarget("http://api-box:9000"); got != "http://$upstream_host:9000" {
		t.Fatalf("proxyPassTarget host %s", got)
	}
	vueSite, err := m.Get("vue.example.com")
	if err != nil || vueSite.Kind != KindStatic || vueSite.ProxyPass != "" || vueSite.Options.Paths == "" {
		t.Fatalf("static+paths misclassified: %+v %v", vueSite, err)
	}
	if err := m.Update("vue.example.com", Spec{HTTPS: false, Options: &Options{
		SPA: true, Paths: "/api/ http://web-api:8080/", ReadSec: 120, ConnectSec: 20, SendSec: 30,
	}}); err != nil {
		t.Fatal(err)
	}
	again, err := m.Get("vue.example.com")
	if err != nil || again.Kind != KindStatic || !strings.Contains(again.Options.Paths, "/api/") {
		t.Fatalf("update flipped kind: %+v %v", again, err)
	}
	updated, err := os.ReadFile(filepath.Join(dir, "vue.example.com.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated), "root ") || !strings.Contains(string(updated), "try_files") {
		t.Fatalf("static root lost after update\n%s", updated)
	}
	if _, err := m.Create(Spec{Kind: KindStream, ServerName: "db", Listen: "13306", Protocol: "tcp", Upstream: "172.18.0.2:3306", Options: &Options{BindLocal: true, ProxyProtocol: true, ConnectSec: 5, IdleSec: 90, Allow: "10.1.0.8"}}); err != nil {
		t.Fatal(err)
	}
	stream, err := os.ReadFile(filepath.Join(m.StreamDir, "db.conf"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(stream)
	for _, want := range []string{"listen 127.0.0.1:13306 proxy_protocol;", "listen [::1]:13306 proxy_protocol;", "allow 10.1.0.8;", "proxy_connect_timeout 5s;", "proxy_timeout 90s;", "proxy_pass 172.18.0.2:3306;"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s\n%s", want, got)
		}
	}
	if strings.Contains(got, "resolver ") {
		t.Fatalf("ip stream should not resolve\n%s", got)
	}
	site, err := m.Get("db")
	if err != nil || site.Listen != "13306" || !site.Options.BindLocal || site.Options.IdleSec != 90 {
		t.Fatalf("%+v %v", site, err)
	}
}

func TestReplaceStatic(t *testing.T) {
	dir := t.TempDir()
	www := t.TempDir()
	m := New(dir, "/conf.d", www)
	m.StreamDir = filepath.Join(dir, "stream.d")
	if _, err := m.Create(Spec{Kind: KindStatic, ServerName: "www.example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(Spec{ServerName: "api.example.com", Upstream: "http://10.0.0.8:8080"}); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "web.zip")
	out, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	writer, err := zw.Create("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("hello site")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.ReplaceStatic("www.example.com", archive); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(www, "sites", "www.example.com", "index")
	body, err := os.ReadFile(filepath.Join(root, "index.html"))
	if err != nil || string(body) != "hello site" {
		t.Fatalf("index %q %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(root, "404.html")); !os.IsNotExist(err) {
		t.Fatal("old static file remains")
	}
	if err := m.ReplaceStatic("api.example.com", archive); err == nil || !strings.Contains(err.Error(), "只能") {
		t.Fatalf("proxy: %v", err)
	}
}
