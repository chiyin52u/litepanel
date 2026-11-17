package server

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"remotecontrol/internal/gateway"

	"github.com/gin-gonic/gin"
)

func (a *API) gatewayCertificates(c *gin.Context) {
	issuer := gateway.NewIssuer(a.dataDir, acmeWebRoot())
	acmeCerts, err := issuer.List()
	if err != nil {
		gatewayErr(c, err)
		return
	}
	siteCerts, err := gatewayManager().ListSiteCerts()
	if err != nil {
		gatewayErr(c, err)
		return
	}
	seen := map[string]bool{}
	var all []gateway.CertInfo
	for _, item := range acmeCerts {
		seen[item.Domain] = true
		all = append(all, item)
	}
	for _, item := range siteCerts {
		// Prefer ACME copy when both exist for the same domain id key.
		if item.Source == "site" && seen[item.Domain] && strings.HasPrefix(item.ID, "site:") {
			// still list site installs under different site names
		}
		all = append(all, item)
	}
	if all == nil {
		all = []gateway.CertInfo{}
	}
	c.JSON(http.StatusOK, gin.H{
		"certificates": all,
		"email":        issuer.Email(),
	})
}

func (a *API) gatewayCertificate(c *gin.Context) {
	var req struct {
		Action string `json:"action"`
		Email  string `json:"email"`
		Source string `json:"source"`
	}
	_ = c.ShouldBindJSON(&req)
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "obtain"
	}
	switch action {
	case "obtain", "issue", "reissue":
		view, err := a.startCertificateTask(c.Param("name"), req.Email, "obtain")
		if err != nil {
			gatewayErr(c, err)
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"task": view})
	case "renew":
		view, err := a.startCertificateTask(c.Param("name"), req.Email, "renew")
		if err != nil {
			gatewayErr(c, err)
			return
		}
		c.JSON(http.StatusAccepted, gin.H{"task": view})
	case "use", "select":
		if err := a.attachCertificate(c.Request.Context(), c.Param("name"), req.Source); err != nil {
			gatewayErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	default:
		bad(c, "不支持的证书操作")
	}
}

func (a *API) startCertificateTask(name, email, action string) (taskView, error) {
	mgr := gatewayManager()
	site, err := mgr.Get(name)
	if err != nil {
		return taskView{}, err
	}
	if !site.Managed {
		return taskView{}, gateway.ErrManagedOnly
	}
	if site.Kind != gateway.KindProxy && site.Kind != gateway.KindStatic {
		return taskView{}, gateway.ErrHTTPOnly
	}
	domain := firstName(site)
	title := "申请证书 " + domain
	if action == "renew" {
		title = "续签证书 " + domain
	}
	return a.tasks.Start("cert:"+site.Name, title, "gateway", func(report func(string)) error {
		if action == "renew" {
			return a.renewCertificate(context.Background(), mgr, site.Name, report)
		}
		return a.issueCertificate(context.Background(), mgr, site.Name, email, report)
	})
}

func (a *API) attachCertificate(ctx context.Context, name, source string) error {
	mgr := gatewayManager()
	site, err := mgr.Get(name)
	if err != nil {
		return err
	}
	if !site.Managed {
		return gateway.ErrManagedOnly
	}
	if site.Kind != gateway.KindProxy && site.Kind != gateway.KindStatic {
		return gateway.ErrHTTPOnly
	}
	cert, key, err := a.loadCertSource(source)
	if err != nil {
		return err
	}
	host := firstName(site)
	if !gateway.CertCovers(cert, host) {
		return badRequest("所选证书不覆盖域名 " + host)
	}
	if err := mgr.InstallCert(site.Name, string(cert), string(key)); err != nil {
		return err
	}
	if err := mgr.UseHTTPS(site.Name, true); err != nil {
		return err
	}
	_, _, err = a.reloadGateway(ctx)
	return err
}

func (a *API) loadCertSource(source string) (cert, key []byte, err error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, nil, badRequest("请选择已有证书")
	}
	issuer := gateway.NewIssuer(a.dataDir, acmeWebRoot())
	switch {
	case strings.HasPrefix(source, "acme:"):
		return issuer.Load(strings.TrimPrefix(source, "acme:"))
	case strings.HasPrefix(source, "site:"):
		return gatewayManager().LoadSiteCert(strings.TrimPrefix(source, "site:"))
	default:
		// bare domain → try ACME then site
		if cert, key, err = issuer.Load(source); err == nil {
			return cert, key, nil
		}
		return gatewayManager().LoadSiteCert(source)
	}
}

type badRequest string

func (e badRequest) Error() string { return string(e) }

func (a *API) issueCertificate(ctx context.Context, mgr *gateway.Manager, name, email string, report func(string)) error {
	step := func(msg string) {
		if report != nil {
			report(msg)
		}
	}
	step("正在检查站点")
	site, err := mgr.Get(name)
	if err != nil {
		return err
	}
	if !site.Managed {
		return gateway.ErrManagedOnly
	}
	if site.Kind != gateway.KindProxy && site.Kind != gateway.KindStatic {
		return gateway.ErrHTTPOnly
	}
	if !strings.Contains(site.Content, "/.well-known/acme-challenge/") || strings.Contains(site.Content, "if ($scheme") {
		https := strings.Contains(site.Content, "ssl_certificate ")
		step("正在准备域名校验")
		if err := mgr.UseHTTPS(site.Name, https); err != nil {
			return err
		}
		step("正在重载网关")
		if _, _, err := a.reloadGateway(ctx); err != nil {
			return err
		}
	}
	step("正在等待网关生效")
	time.Sleep(time.Second)
	step("正在向 Let's Encrypt 申请证书")
	issuer := gateway.NewIssuer(a.dataDir, acmeWebRoot())
	got, err := issuer.Obtain(firstName(site), email)
	if err != nil {
		return err
	}
	step("正在安装证书")
	if err := mgr.InstallCert(site.Name, got.Certificate, got.Key); err != nil {
		return err
	}
	step("正在启用 HTTPS")
	if err := mgr.UseHTTPS(site.Name, true); err != nil {
		return err
	}
	step("正在重载网关")
	if _, _, err = a.reloadGateway(ctx); err != nil {
		return err
	}
	step("证书已生效")
	return nil
}

func (a *API) renewCertificate(ctx context.Context, mgr *gateway.Manager, name string, report func(string)) error {
	step := func(msg string) {
		if report != nil {
			report(msg)
		}
	}
	site, err := mgr.Get(name)
	if err != nil {
		return err
	}
	domain := firstName(site)
	step("正在向 Let's Encrypt 续签")
	issuer := gateway.NewIssuer(a.dataDir, acmeWebRoot())
	got, err := issuer.Renew(domain)
	if err != nil {
		// fallback: site may use another domain's ACME id
		if site.Name != domain {
			got, err = issuer.Renew(site.Name)
		}
		if err != nil {
			return err
		}
	}
	step("正在安装证书")
	if err := mgr.InstallCert(site.Name, got.Certificate, got.Key); err != nil {
		return err
	}
	if !site.HTTPS {
		step("正在启用 HTTPS")
		if err := mgr.UseHTTPS(site.Name, true); err != nil {
			return err
		}
	}
	step("正在重载网关")
	if _, _, err = a.reloadGateway(ctx); err != nil {
		return err
	}
	step("证书已续签，有效期至 " + got.NotAfter.Format("2006-01-02"))
	return nil
}

func firstName(site gateway.Site) string {
	if site.ServerName != "" {
		return site.ServerName
	}
	return site.Name
}

func siteForCertificateDomain(mgr *gateway.Manager, domain string) (gateway.Site, bool) {
	domain = strings.TrimSpace(domain)
	if domain == "" {
		return gateway.Site{}, false
	}
	if site, err := mgr.Get(domain); err == nil {
		return site, true
	}
	sites, err := mgr.List()
	if err != nil {
		return gateway.Site{}, false
	}
	for _, site := range sites {
		if site.Name == domain || site.ServerName == domain {
			return site, true
		}
		for _, part := range strings.Fields(site.ServerName) {
			if part == domain {
				return site, true
			}
		}
	}
	return gateway.Site{}, false
}

func (a *API) renewCertificates() {
	time.Sleep(time.Minute)
	a.renewDue()
	ticker := time.NewTicker(12 * time.Hour)
	defer ticker.Stop()
	for range ticker.C {
		a.renewDue()
	}
}

func (a *API) renewDue() {
	issuer := gateway.NewIssuer(a.dataDir, acmeWebRoot())
	names, err := issuer.Due(time.Now())
	if err != nil || len(names) == 0 {
		return
	}
	mgr := gatewayManager()
	changed := false
	for _, domain := range names {
		site, ok := siteForCertificateDomain(mgr, domain)
		if !ok || !site.Enabled {
			log.Printf("跳过证书续期 %s", domain)
			continue
		}
		err = a.tasks.Run("cert:"+site.Name, "续期证书 "+domain, "gateway", func(report func(string)) error {
			report("正在向 Let's Encrypt 续期")
			got, err := issuer.Renew(domain)
			if err != nil {
				return err
			}
			report("正在安装证书")
			if err := mgr.InstallCert(site.Name, got.Certificate, got.Key); err != nil {
				return err
			}
			report("证书已续期，有效期至 " + got.NotAfter.Format("2006-01-02"))
			return nil
		})
		if err != nil {
			log.Printf("证书续期失败 %s: %v", domain, err)
			continue
		}
		changed = true
		log.Printf("证书已续期 %s", domain)
	}
	if !changed {
		return
	}
	if _, _, err := a.reloadGateway(context.Background()); err != nil {
		log.Printf("续期后重载 OpenResty 失败: %v", err)
	}
}
