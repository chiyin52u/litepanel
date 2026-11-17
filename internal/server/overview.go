package server

import (
	"net/http"

	"remotecontrol/internal/compose"
	"remotecontrol/internal/systemx"

	"github.com/gin-gonic/gin"
)

func (a *API) overview(c *gin.Context) {
	ctx := c.Request.Context()
	c.JSON(http.StatusOK, gin.H{
		"host":    systemx.Snapshot(),
		"docker":  a.docker.EngineInfo(ctx),
		"compose": compose.Available(ctx),
	})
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

func (a *API) systemTime(c *gin.Context) {
	now, tz := systemx.NowClock()
	c.JSON(http.StatusOK, gin.H{"time": now, "timezone": tz})
}
