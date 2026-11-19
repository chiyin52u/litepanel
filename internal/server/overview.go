package server

import (
	"net/http"
	"strings"
	"time"

	"remotecontrol/internal/compose"
	"remotecontrol/internal/systemx"

	"github.com/gin-gonic/gin"
)

func (a *API) overview(c *gin.Context) {
	ctx := c.Request.Context()
	c.JSON(http.StatusOK, gin.H{
		"host":       systemx.Snapshot(),
		"docker":     a.docker.EngineInfo(ctx),
		"compose":    compose.Available(ctx),
		"certAlerts": gatewayCertAlerts(),
	})
}

func gatewayCertAlerts() []gin.H {
	sites, err := gatewayManager().List()
	if err != nil || len(sites) == 0 {
		return []gin.H{}
	}
	now := time.Now().UTC()
	limit := now.Add(30 * 24 * time.Hour)
	out := make([]gin.H, 0)
	for _, site := range sites {
		if !site.Enabled || strings.TrimSpace(site.CertExpire) == "" {
			continue
		}
		expires, err := time.Parse(time.RFC3339, site.CertExpire)
		if err != nil {
			continue
		}
		if expires.After(limit) {
			continue
		}
		name := site.ServerName
		if name == "" {
			name = site.Name
		}
		level := "warn"
		if !expires.After(now) {
			level = "expired"
		}
		out = append(out, gin.H{
			"name":    name,
			"kind":    site.Kind,
			"expire":  expires.UTC().Format(time.RFC3339),
			"level":   level,
			"managed": site.Managed,
		})
	}
	return out
}

func (a *API) processes(c *gin.Context) {
	items, listens, err := systemx.ProcessSnapshot(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取进程失败"})
		return
	}
	if items == nil {
		items = []systemx.Proc{}
	}
	if listens == nil {
		listens = []systemx.Listen{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "listens": listens})
}

func (a *API) ping(c *gin.Context) {
	info := a.docker.EngineInfo(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"ok": info.OK, "version": info.Version, "error": info.Error})
}
