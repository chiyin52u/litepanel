package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/files"
	"remotecontrol/internal/gateway"

	"github.com/gin-gonic/gin"
)

func noteGateway(c *gin.Context, action, name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "-"
	}
	log.Printf("网关: 用户 %s %s %s", username(c), action, name)
}

func (a *API) gatewayPage(c *gin.Context) {
	mgr := gatewayManager()
	_ = gateway.EnsureDefaultPages(gateway.OpenRestyRoot())
	sites, err := mgr.List()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"status": gatewayDown(err.Error()), "sites": []gateway.Site{}, "upstreams": []dockerx.Upstream{}})
		return
	}
	if sites == nil {
		sites = []gateway.Site{}
	}
	for i := range sites {
		sites[i] = presentSite(sites[i])
	}
	upstreams, upErr := a.docker.Upstreams(c.Request.Context())
	if upstreams == nil {
		upstreams = []dockerx.Upstream{}
	}
	status := a.gatewayStatus(c.Request.Context())
	if upErr != nil && status.Error == "" {
		status.Error = upErr.Error()
	}
	publishPorts := ""
	publishHint := gateway.PublishPortsHint("")
	if settings, err := gateway.LoadSettings(gateway.OpenRestyRoot()); err == nil {
		publishPorts = settings.PublishPorts
		publishHint = gateway.PublishPortsHint(settings.PublishPorts)
	}
	c.JSON(http.StatusOK, gin.H{
		"status": status, "sites": sites, "upstreams": upstreams,
		"confDir": mgr.Dir, "streamDir": mgr.StreamDir, "wwwDir": mgr.WWWDir,
		"publishPorts": publishPorts, "publishHint": publishHint,
		"acme": gin.H{"email": gateway.NewIssuer(a.dataDir, acmeWebRoot()).Email()},
	})
}

func (a *API) gatewayCreate(c *gin.Context) {
	var req struct {
		Kind       string           `json:"kind"`
		ServerName string           `json:"serverName"`
		Upstream   string           `json:"upstream"`
		Listen     string           `json:"listen"`
		Protocol   string           `json:"protocol"`
		HTTPS      bool             `json:"https"`
		ACME       bool             `json:"acme"`
		Email      string           `json:"email"`
		Cert       string           `json:"cert"`
		Key        string           `json:"key"`
		CertSource string           `json:"certSource"`
		Root       string           `json:"root"`
		Options    *gateway.Options `json:"options"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if req.ACME && (req.Kind == gateway.KindStream) {
		bad(c, "TCP/UDP 转发不能申请免费证书")
		return
	}
	if req.Kind == gateway.KindStream {
		if err := ensureStreamPortPublished(req.Listen, req.Protocol); err != nil {
			bad(c, err.Error())
			return
		}
	}
	mgr := gatewayManager()
	https := req.HTTPS && !req.ACME
	certPEM, keyPEM := req.Cert, req.Key
	if req.HTTPS && !req.ACME && strings.TrimSpace(req.CertSource) != "" {
		cert, key, err := a.loadCertSource(req.CertSource)
		if err != nil {
			gatewayErr(c, err)
			return
		}
		host := strings.TrimSpace(req.ServerName)
		if !gateway.CertCovers(cert, host) {
			bad(c, "所选证书不覆盖域名 "+host)
			return
		}
		certPEM, keyPEM = string(cert), string(key)
		https = true
	}
	if _, err := mgr.Create(gateway.Spec{
		Kind:       req.Kind,
		ServerName: req.ServerName,
		Upstream:   req.Upstream,
		Listen:     req.Listen,
		Protocol:   req.Protocol,
		HTTPS:      https,
		Cert:       certPEM,
		Key:        keyPEM,
		Root:       req.Root,
		Options:    req.Options,
	}); err != nil {
		gatewayErr(c, err)
		return
	}
	if out, status, err := a.reloadGateway(c.Request.Context()); err != nil {
		_ = mgr.Delete(strings.TrimSpace(req.ServerName))
		c.JSON(status, gin.H{"error": err.Error(), "output": out})
		return
	}
	noteGateway(c, "创建", req.ServerName)
	if !req.ACME {
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	view, err := a.startCertificateTask(strings.TrimSpace(req.ServerName), req.Email, "obtain")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "task": view})
}

func (a *API) gatewayGet(c *gin.Context) {
	site, err := gatewayManager().Get(c.Param("name"))
	if err != nil {
		gatewayErr(c, err)
		return
	}
	c.JSON(http.StatusOK, presentSite(site))
}

func (a *API) gatewayReplaceContent(c *gin.Context) {
	const maxZip int64 = 1 << 30
	name := strings.TrimSpace(c.Param("name"))
	header, err := c.FormFile("file")
	if err != nil {
		bad(c, "请上传 zip 压缩文件")
		return
	}
	filename := strings.ToLower(filepath.Base(header.Filename))
	if !strings.HasSuffix(filename, ".zip") {
		bad(c, "请上传 zip 压缩文件")
		return
	}
	if header.Size > maxZip {
		bad(c, "zip 不能超过 1GB")
		return
	}
	src, err := header.Open()
	if err != nil {
		gatewayErr(c, err)
		return
	}
	defer src.Close()
	tmp, err := os.CreateTemp("", "litepanel-site-*.zip")
	if err != nil {
		fail(c, err)
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	written, err := io.Copy(tmp, io.LimitReader(src, maxZip+1))
	closeErr := tmp.Close()
	if err != nil {
		fail(c, err)
		return
	}
	if closeErr != nil {
		fail(c, closeErr)
		return
	}
	if written == 0 {
		bad(c, "请上传 zip 压缩文件")
		return
	}
	if written > maxZip {
		bad(c, "zip 不能超过 1GB")
		return
	}
	if err := gatewayManager().ReplaceStatic(name, tmpName); err != nil {
		var input *files.InputError
		if errors.As(err, &input) {
			bad(c, err.Error())
			return
		}
		gatewayErr(c, err)
		return
	}
	noteGateway(c, "更新网站文件", name)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) ensureSitePages(c *gin.Context) {
	mgr := gatewayManager()
	pages, err := mgr.EnsureSitePages(c.Param("name"))
	if err != nil {
		if isInputErr(err.Error()) || strings.Contains(err.Error(), "只有静态") || strings.Contains(err.Error(), "不存在") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	if _, _, err := a.reloadGateway(c.Request.Context()); err != nil {
		c.JSON(http.StatusOK, gin.H{"pages": pages, "reloadError": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"pages": pages, "reloaded": true})
}

func (a *API) gatewaySave(c *gin.Context) {
	var req struct {
		Mode       string           `json:"mode"`
		Content    string           `json:"content"`
		Upstream   string           `json:"upstream"`
		Listen     string           `json:"listen"`
		Protocol   string           `json:"protocol"`
		HTTPS      bool             `json:"https"`
		ACME       bool             `json:"acme"`
		Email      string           `json:"email"`
		Cert       string           `json:"cert"`
		Key        string           `json:"key"`
		CertSource string           `json:"certSource"`
		Root       string           `json:"root"`
		Options    *gateway.Options `json:"options"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	name := c.Param("name")
	mgr := gatewayManager()
	if req.Mode != "form" {
		a.gatewaySaveRaw(c, mgr, name, req.Content)
		return
	}
	if req.ACME {
		site, err := mgr.Get(name)
		if err != nil {
			gatewayErr(c, err)
			return
		}
		if !site.Managed || (site.Kind != gateway.KindProxy && site.Kind != gateway.KindStatic) {
			bad(c, "只有本面板的静态网站和反向代理可以申请免费证书")
			return
		}
	}
	site, err := mgr.Get(name)
	if err != nil {
		gatewayErr(c, err)
		return
	}
	if site.Kind == gateway.KindStream {
		if err := ensureStreamPortPublished(req.Listen, req.Protocol); err != nil {
			bad(c, err.Error())
			return
		}
	}
	snap, err := mgr.Backup(name)
	if err != nil {
		gatewayErr(c, err)
		return
	}
	certs := mgr.SnapshotCerts(name)
	https := req.HTTPS && !req.ACME
	certPEM, keyPEM := req.Cert, req.Key
	if req.HTTPS && !req.ACME && strings.TrimSpace(req.CertSource) != "" {
		cert, key, err := a.loadCertSource(req.CertSource)
		if err != nil {
			gatewayErr(c, err)
			return
		}
		host := firstName(site)
		if !gateway.CertCovers(cert, host) {
			bad(c, "所选证书不覆盖域名 "+host)
			return
		}
		certPEM, keyPEM = string(cert), string(key)
		https = true
	}
	if err := mgr.Update(name, gateway.Spec{
		Upstream: req.Upstream,
		Listen:   req.Listen,
		Protocol: req.Protocol,
		HTTPS:    https,
		Cert:     certPEM,
		Key:      keyPEM,
		Root:     req.Root,
		Options:  req.Options,
	}); err != nil {
		gatewayErr(c, err)
		return
	}
	if out, err := a.gatewayCheck(c.Request.Context()); err != nil {
		_ = mgr.Restore(name, snap)
		_ = mgr.RestoreCerts(name, certs)
		_ = mgr.SyncAuth(name)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "output": out})
		return
	}
	noteGateway(c, "保存", name)
	if !req.ACME {
		a.gatewayFinish(c)
		return
	}
	if _, err := a.gatewaySignal(c.Request.Context(), "reload"); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	view, err := a.startCertificateTask(name, req.Email, "obtain")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "task": view})
}

func (a *API) gatewaySaveRaw(c *gin.Context, mgr *gateway.Manager, name, content string) {
	snap, err := mgr.Backup(name)
	if err != nil {
		gatewayErr(c, err)
		return
	}
	if err := mgr.Save(name, content); err != nil {
		gatewayErr(c, err)
		return
	}
	if out, err := a.gatewayCheck(c.Request.Context()); err != nil {
		_ = mgr.Restore(name, snap)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "output": out})
		return
	}
	noteGateway(c, "保存原文", name)
	a.gatewayFinish(c)
}

func (a *API) gatewayEnable(c *gin.Context) {
	a.gatewayToggle(c, true)
}

func (a *API) gatewayDisable(c *gin.Context) {
	a.gatewayToggle(c, false)
}

func (a *API) gatewayToggle(c *gin.Context, enabled bool) {
	name := c.Param("name")
	mgr := gatewayManager()
	if err := mgr.SetEnabled(name, enabled); err != nil {
		gatewayErr(c, err)
		return
	}
	if out, err := a.gatewayCheck(c.Request.Context()); err != nil {
		_ = mgr.SetEnabled(name, !enabled)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "output": out})
		return
	}
	if enabled {
		noteGateway(c, "启用", name)
	} else {
		noteGateway(c, "停用", name)
	}
	a.gatewayFinish(c)
}

func (a *API) gatewayDelete(c *gin.Context) {
	name := c.Param("name")
	mgr := gatewayManager()
	snap, err := mgr.Backup(name)
	if err != nil {
		gatewayErr(c, err)
		return
	}
	if err := mgr.Delete(name); err != nil {
		gatewayErr(c, err)
		return
	}
	if out, err := a.gatewayCheck(c.Request.Context()); err != nil {
		_ = mgr.Restore(name, snap)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "output": out})
		return
	}
	noteGateway(c, "删除", name)
	a.gatewayFinish(c)
}

func (a *API) gatewayReload(c *gin.Context) {
	if out, err := a.gatewayCheck(c.Request.Context()); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "output": out})
		return
	}
	a.gatewayFinish(c)
}

func (a *API) gatewayApply(c *gin.Context) error {
	out, status, err := a.reloadGateway(c.Request.Context())
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error(), "output": out})
		return err
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "output": out})
	return nil
}

func (a *API) reloadGateway(ctx context.Context) (string, int, error) {
	out, err := a.gatewayCheck(ctx)
	if err != nil {
		return out, http.StatusBadRequest, err
	}
	out, err = a.gatewaySignal(ctx, "reload")
	if err != nil {
		return out, http.StatusBadGateway, err
	}
	return out, http.StatusOK, nil
}

func (a *API) gatewayFinish(c *gin.Context) {
	out, err := a.gatewaySignal(c.Request.Context(), "reload")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error(), "output": out})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "output": out})
}

func (a *API) gatewayCheck(ctx context.Context) (string, error) {
	return a.gatewaySignal(ctx, "test")
}

func (a *API) gatewaySignal(ctx context.Context, action string) (string, error) {
	flag := "-t"
	if action == "reload" {
		flag = "-s reload"
	}
	cmd := "if command -v openresty >/dev/null 2>&1; then openresty " + flag +
		"; elif [ -x /usr/local/openresty/bin/openresty ]; then /usr/local/openresty/bin/openresty " + flag +
		"; else nginx " + flag + "; fi"
	res, err := a.docker.Exec(ctx, gatewayContainer(), cmd, false)
	if err != nil {
		return res.Output, err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Output)
		if msg == "" {
			msg = "OpenResty 操作失败"
		}
		return res.Output, errors.New(msg)
	}
	return res.Output, nil
}

type gatewayState struct {
	Running   bool   `json:"running"`
	Installed bool   `json:"installed"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
}

func (a *API) gatewayStatus(ctx context.Context) gatewayState {
	name := gatewayContainer()
	state := gatewayState{Name: name}
	detail, err := a.docker.InspectContainer(ctx, name)
	if err != nil {
		if !strings.Contains(err.Error(), "不存在") {
			state.Error = err.Error()
		}
		return state
	}
	state.Installed = true
	state.Status = detail.State
	state.Running = detail.State == "running"
	if !state.Running {
		state.Error = "OpenResty 未在运行"
	}
	return state
}

func gatewayDown(msg string) gatewayState {
	return gatewayState{Name: gatewayContainer(), Error: msg}
}

func presentSite(site gateway.Site) gateway.Site {
	site.Options.AuthOn = site.Options.AuthUser != ""
	site.Options.AuthPass = ""
	site.Options.AuthHash = ""
	return site
}

func gatewayManager() *gateway.Manager {
	mgr := gateway.New(os.Getenv("GATEWAY_CONF_DIR"), os.Getenv("GATEWAY_CONTAINER_DIR"), os.Getenv("GATEWAY_WWW_DIR"))
	if dir := strings.TrimSpace(os.Getenv("GATEWAY_STREAM_DIR")); dir != "" {
		mgr.StreamDir = dir
	}
	if root := strings.TrimSpace(os.Getenv("GATEWAY_ACME_ROOT")); root != "" {
		mgr.AcmeRoot = root
	}
	return mgr
}

func acmeWebRoot() string {
	if root := strings.TrimSpace(os.Getenv("GATEWAY_ACME_WEBROOT")); root != "" {
		return root
	}
	return "/opt/litepanel/apps/openresty/openresty/root"
}

func gatewayContainer() string {
	if name := strings.TrimSpace(os.Getenv("GATEWAY_CONTAINER")); name != "" {
		return name
	}
	return "openresty"
}

func ensureStreamPortPublished(listen, protocol string) error {
	port, err := strconv.Atoi(strings.TrimSpace(listen))
	if err != nil || port < 1 || port > 65535 {
		return errors.New("监听端口不合法")
	}
	proto := strings.ToLower(strings.TrimSpace(protocol))
	if proto == "" {
		proto = "tcp"
	}
	settings, err := gateway.LoadSettings(gateway.OpenRestyRoot())
	publish := ""
	if err == nil {
		publish = settings.PublishPorts
	}
	if gateway.PublishPortAllowed(publish, port, proto) {
		return nil
	}
	if strings.TrimSpace(publish) == "" {
		return errors.New("监听端口未在 OpenResty 中发布。请先在 OpenResty 设置里配置「额外发布端口」，例如 10000-20000")
	}
	return fmt.Errorf("监听端口 %d/%s 不在 OpenResty 已发布端口内。%s", port, proto, gateway.PublishPortsHint(publish))
}

func gatewayErr(c *gin.Context, err error) {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "不存在"):
		c.JSON(http.StatusNotFound, gin.H{"error": msg})
	case strings.Contains(msg, "不合法"), strings.Contains(msg, "已存在"), strings.Contains(msg, "必须"), strings.Contains(msg, "端口"), strings.Contains(msg, "邮箱"), strings.Contains(msg, "只能"), strings.Contains(msg, "请先"), strings.Contains(msg, "须是"), strings.Contains(msg, "请选择"), strings.Contains(msg, "不覆盖"), strings.Contains(msg, "没有找到"), strings.Contains(msg, "未在 OpenResty"), strings.Contains(msg, "不在 OpenResty"):
		bad(c, msg)
	case os.IsPermission(err):
		c.JSON(http.StatusForbidden, gin.H{"error": "没有权限修改网关配置"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"error": msg})
	}
}
