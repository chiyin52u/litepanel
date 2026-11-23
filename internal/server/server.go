package server

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"remotecontrol/internal/auth"
	"remotecontrol/internal/compose"
	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/store"
	"remotecontrol/internal/version"
	"remotecontrol/internal/web"

	"github.com/gin-gonic/gin"
)

type API struct {
	store        *store.Store
	auth         *auth.Manager
	docker       *dockerx.Service
	compose      *compose.Manager
	dataDir      string
	attempts     map[string][]time.Time
	tasks        *taskHub
	terms        *termHub
	registryAuth map[string]dockerx.RegistryAuth
	mu           sync.Mutex
}

func New(st *store.Store, au *auth.Manager, dk *dockerx.Service, cp *compose.Manager, dataDir string) *gin.Engine {
	if os.Getenv("PANEL_DEBUG") != "1" {
		gin.SetMode(gin.ReleaseMode)
	}
	api := &API{
		store: st, auth: au, docker: dk, compose: cp, dataDir: dataDir,
		attempts: map[string][]time.Time{}, tasks: newTaskHub(), terms: &termHub{},
		registryAuth: map[string]dockerx.RegistryAuth{},
	}
	go api.renewCertificates()
	r := gin.New()
	r.MaxMultipartMemory = 32 << 20
	_ = r.SetTrustedProxies(nil)
	r.Use(gin.Recovery(), securityHeaders)
	r.GET("/api/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true, "version": version.Version, "name": api.panelName()})
	})
	r.POST("/api/login", api.login)
	r.GET("/api/files/raw", api.downloadRaw)
	r.GET("/api/images/raw", api.exportImageRaw)
	r.GET("/", serveFile("index.html"))
	r.GET("/index.html", serveFile("index.html"))
	r.GET("/app.js", serveFile("app.js"))
	r.GET("/style.css", serveFile("style.css"))
	r.GET("/vendor/*filepath", func(c *gin.Context) {
		name := strings.TrimPrefix(path.Clean("/"+c.Param("filepath")), "/")
		serveFile("vendor/" + name)(c)
	})

	authed := r.Group("/api", api.requireAuth)
	authed.GET("/tasks", api.listTasks)
	authed.GET("/tasks/events", api.taskEvents)
	authed.GET("/me", api.me)
	authed.PUT("/password", api.password)
	authed.GET("/settings", api.getSettings)
	authed.PUT("/settings", api.saveSettings)
	authed.GET("/overview", api.overview)
	authed.GET("/update", api.panelUpdate)
	authed.POST("/update", api.panelUpdateApply)
	authed.GET("/processes", api.processes)
	authed.GET("/cleanup", api.cleanupPreview)
	authed.POST("/cleanup", api.cleanupRun)
	authed.GET("/service-logs", api.serviceLogsList)
	authed.GET("/service-logs/:id", api.serviceLogsGet)
	authed.POST("/service-logs/:id/clear", api.serviceLogsClear)
	authed.GET("/docker/ping", api.ping)
	authed.GET("/docker/settings", api.getDockerSettings)
	authed.PUT("/docker/settings", api.saveDockerSettings)
	authed.POST("/docker/restart", api.restartDocker)

	authed.GET("/containers", api.listContainers)
	authed.POST("/containers", api.createContainer)
	authed.GET("/container-stats", api.containerStats)
	authed.GET("/containers/:id", api.inspectContainer)
	authed.GET("/containers/:id/logs", api.containerLogs)
	authed.GET("/containers/:id/logs/download", api.downloadContainerLogs)
	authed.POST("/containers/:id/logs/clear", api.clearContainerLogs)
	authed.GET("/containers/:id/terminal", api.containerTerminal)
	authed.POST("/containers/:id/update", api.updateContainer)
	authed.POST("/containers/:id/recreate", api.recreateContainer)
	authed.POST("/containers/:id/commit", api.commitContainer)
	authed.PUT("/containers/:id", api.editContainer)
	authed.POST("/containers/:id/:action", api.containerAction)
	authed.DELETE("/containers/:id", api.removeContainer)

	authed.GET("/host/terminal", api.hostTerminal)

	authed.GET("/images", api.listImages)
	authed.GET("/images/inspect", api.inspectImage)
	authed.GET("/images/users", api.imageUsers)
	authed.GET("/images/registries", api.listRegistries)
	authed.POST("/images/pull", api.pullImage)
	authed.POST("/images/prune", api.pruneImages)
	authed.POST("/images/remove", api.removeImage)
	authed.POST("/images/untag", api.untagImage)
	authed.POST("/images/export", api.exportImage)
	authed.POST("/images/export-local", api.exportImageLocal)
	authed.POST("/images/load", api.loadImage)
	authed.POST("/images/load-path", api.loadImagePath)
	authed.POST("/images/tag", api.tagImage)
	authed.POST("/images/login", api.registryLogin)
	authed.POST("/images/logout", api.registryLogout)
	authed.POST("/images/push", api.pushImage)

	authed.GET("/networks", api.listNetworks)
	authed.POST("/networks", api.createNetwork)
	authed.GET("/networks/:id", api.inspectNetwork)
	authed.POST("/networks/:id/connect", api.connectNetwork)
	authed.POST("/networks/:id/disconnect", api.disconnectNetwork)
	authed.DELETE("/networks/:id", api.removeNetwork)

	authed.GET("/databases", api.listDatabases)
	authed.POST("/databases", api.createDatabase)
	authed.POST("/databases/join", api.joinDatabases)
	authed.GET("/databases/:name", api.getDatabase)
	authed.PUT("/databases/:name", api.editDatabase)
	authed.POST("/databases/:name/join", api.joinDatabase)
	authed.POST("/databases/:name/:action", api.databaseAction)
	authed.DELETE("/databases/:name", api.deleteDatabase)

	authed.GET("/volumes", api.listVolumes)
	authed.POST("/volumes", api.createVolume)
	authed.GET("/volumes/:name", api.inspectVolume)
	authed.GET("/volumes/:name/files", api.listVolumeFiles)
	authed.POST("/volumes/:name/export", api.exportVolumeLocal)
	authed.DELETE("/volumes/:name", api.removeVolume)

	authed.GET("/compose", api.listCompose)
	authed.POST("/compose", api.saveCompose)
	authed.POST("/compose/export", api.exportCompose)
	authed.GET("/compose/:name", api.getCompose)
	authed.GET("/compose/:name/status", api.composeStatus)
	authed.GET("/compose/:name/logs", api.composeLogs)
	authed.POST("/compose/:name/config", api.composeConfig)
	authed.DELETE("/compose/:name", api.deleteCompose)
	authed.POST("/compose/:name/:action", api.runCompose)

	authed.GET("/files", api.listFiles)
	authed.GET("/files/download", api.downloadFile)
	authed.POST("/files/download-ticket", api.downloadTicket)
	authed.GET("/files/content", api.readFile)
	authed.PUT("/files/content", api.writeFile)
	authed.POST("/files/file", api.createFile)
	authed.POST("/files/mkdir", api.makeDir)
	authed.POST("/files/rename", api.renameFile)
	authed.POST("/files/upload", api.uploadFile)
	authed.POST("/files/upload/init", api.uploadInit)
	authed.POST("/files/upload/chunk", api.uploadChunk)
	authed.POST("/files/upload/complete", api.uploadComplete)
	authed.POST("/files/upload/abort", api.uploadAbort)
	authed.POST("/files/compress", api.compressFile)
	authed.POST("/files/extract", api.extractFile)
	authed.DELETE("/files", api.removeFile)

	authed.GET("/gateway", api.gatewayPage)
	authed.GET("/gateway/openresty", api.getOpenResty)
	authed.PUT("/gateway/openresty", api.saveOpenResty)
	authed.POST("/gateway/openresty/install", api.installOpenResty)
	authed.POST("/gateway/openresty/restart", api.restartOpenResty)
	authed.POST("/gateway/reload", api.gatewayReload)
	authed.POST("/gateway/sites", api.gatewayCreate)
	authed.GET("/gateway/sites/:name", api.gatewayGet)
	authed.POST("/gateway/sites/:name/pages", api.ensureSitePages)
	authed.POST("/gateway/sites/:name/content", api.gatewayReplaceContent)
	authed.PUT("/gateway/sites/:name", api.gatewaySave)
	authed.GET("/gateway/certificates", api.gatewayCertificates)
	authed.POST("/gateway/sites/:name/certificate", api.gatewayCertificate)
	authed.POST("/gateway/sites/:name/enable", api.gatewayEnable)
	authed.POST("/gateway/sites/:name/disable", api.gatewayDisable)
	authed.DELETE("/gateway/sites/:name", api.gatewayDelete)

	authed.GET("/backups", api.listBackups)
	authed.POST("/backups", api.createBackup)
	authed.POST("/backups/upload", api.uploadBackup)
	authed.GET("/backups/:id", api.getBackup)
	authed.POST("/backups/:id/restore", api.restoreBackup)
	authed.POST("/backups/:id/download", api.downloadBackup)
	authed.DELETE("/backups/:id", api.deleteBackup)
	return r
}

func securityHeaders(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Cache-Control", "no-cache")
	c.Next()
}

func (a *API) requireAuth(c *gin.Context) {
	raw := ""
	header := c.GetHeader("Authorization")
	if strings.HasPrefix(header, "Bearer ") {
		raw = strings.TrimPrefix(header, "Bearer ")
	}
	if raw == "" {
		// WebSocket 无法自定义 Authorization，允许 ?token=
		raw = strings.TrimSpace(c.Query("token"))
	}
	user, err := a.auth.Parse(raw)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "未登录或登录已过期"})
		return
	}
	c.Set("username", user)
	c.Next()
}

func fail(c *gin.Context, err error) {
	code := http.StatusBadGateway
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(msg, "无法连接 Docker"):
		code = http.StatusServiceUnavailable
	case strings.Contains(msg, "不存在"):
		code = http.StatusNotFound
	case strings.Contains(msg, "已存在") || strings.Contains(lower, "already"):
		code = http.StatusConflict
	case strings.Contains(msg, "不合法") || strings.Contains(msg, "不能") || strings.Contains(msg, "请") ||
		strings.Contains(msg, "只允许") || strings.Contains(msg, "只支持") || strings.Contains(msg, "必须"):
		code = http.StatusBadRequest
	case strings.Contains(msg, "任务已存在") || strings.Contains(msg, "备份或恢复"):
		code = http.StatusConflict
	}
	c.JSON(code, gin.H{"error": msg})
}

func bad(c *gin.Context, msg string) {
	c.JSON(http.StatusBadRequest, gin.H{"error": msg})
}

func (a *API) allowLogin(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	cut := now.Add(-10 * time.Minute)
	kept := a.attempts[ip][:0]
	for _, t := range a.attempts[ip] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= 8 {
		a.attempts[ip] = kept
		return false
	}
	a.attempts[ip] = append(kept, now)
	return true
}

func (a *API) clearLogin(ip string) {
	a.mu.Lock()
	delete(a.attempts, ip)
	a.mu.Unlock()
}

func serveFile(name string) gin.HandlerFunc {
	return func(c *gin.Context) {
		name = path.Clean("/" + name)
		if name == "/" || strings.Contains(name, "..") {
			c.Status(http.StatusNotFound)
			return
		}
		name = strings.TrimPrefix(name, "/")
		data, err := fs.ReadFile(web.Files, "static/"+name)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		ctype := "text/plain; charset=utf-8"
		switch {
		case strings.HasSuffix(name, ".html"):
			ctype = "text/html; charset=utf-8"
		case strings.HasSuffix(name, ".js"):
			ctype = "text/javascript; charset=utf-8"
		case strings.HasSuffix(name, ".css"):
			ctype = "text/css; charset=utf-8"
		case strings.HasSuffix(name, ".woff2"):
			ctype = "font/woff2"
		}
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, ctype, data)
	}
}

func username(c *gin.Context) string {
	v, _ := c.Get("username")
	s, _ := v.(string)
	return s
}

func queryBool(c *gin.Context, key string) bool {
	v := c.Query(key)
	return v == "1" || v == "true"
}

var errBadJSON = errors.New("请求格式不正确")
