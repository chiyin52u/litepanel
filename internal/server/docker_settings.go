package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"remotecontrol/internal/dockerx"

	"github.com/gin-gonic/gin"
)

func (a *API) getDockerSettings(c *gin.Context) {
	settings, err := a.docker.LoadDaemonSettings(c.Request.Context())
	if err != nil {
		if strings.Contains(err.Error(), "JSON") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"settings": settings})
}

func (a *API) saveDockerSettings(c *gin.Context) {
	var req dockerx.DaemonUpdate
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	settings, err := dockerx.SaveDaemonSettings(req)
	if err != nil {
		bad(c, err.Error())
		return
	}
	if !req.Restart {
		c.JSON(http.StatusOK, gin.H{"ok": true, "settings": settings})
		return
	}
	view, err := a.tasks.Start("docker:restart", "重启 Docker", "overview", func(report func(string)) error {
		report("正在重启 Docker 服务")
		if err := dockerx.RestartDocker(context.Background()); err != nil {
			return err
		}
		report("正在等待 Docker 就绪")
		if err := a.docker.WaitDockerReady(context.Background(), 90*time.Second); err != nil {
			return err
		}
		report("Docker 已就绪")
		return nil
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "settings": settings, "task": view})
}

func (a *API) restartDocker(c *gin.Context) {
	view, err := a.tasks.Start("docker:restart", "重启 Docker", "overview", func(report func(string)) error {
		report("正在重启 Docker 服务")
		if err := dockerx.RestartDocker(context.Background()); err != nil {
			return err
		}
		report("正在等待 Docker 就绪")
		if err := a.docker.WaitDockerReady(context.Background(), 90*time.Second); err != nil {
			return err
		}
		report("Docker 已就绪")
		return nil
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"task": view})
}
