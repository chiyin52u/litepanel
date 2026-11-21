package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/gateway"

	"github.com/gin-gonic/gin"
)

func (a *API) getOpenResty(c *gin.Context) {
	root := gateway.OpenRestyRoot()
	settings, err := gateway.LoadSettings(root)
	if err != nil {
		fail(c, err)
		return
	}
	_ = gateway.EnsureDefaultPages(root)
	state, err := a.docker.OpenRestyState(c.Request.Context(), gatewayContainer())
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"installed": false, "running": false, "error": err.Error(), "settings": settings,
			"htmlRoot": gateway.HTMLRoot(root), "pages": gateway.DefaultPagePaths(root),
		})
		return
	}
	if state.Installed {
		if state.Image != "" {
			settings.Image = state.Image
		}
		if state.Restart != "" {
			settings.Restart = state.Restart
		}
		if state.NetworkMode != "" {
			settings.NetworkMode = state.NetworkMode
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"installed": state.Installed, "running": state.Running, "settings": settings,
		"htmlRoot": gateway.HTMLRoot(root), "pages": gateway.DefaultPagePaths(root),
	})
}

func (a *API) installOpenResty(c *gin.Context) {
	name := gatewayContainer()
	state, err := a.docker.OpenRestyState(c.Request.Context(), name)
	if err != nil {
		fail(c, err)
		return
	}
	if state.Installed {
		bad(c, "OpenResty 已经安装")
		return
	}
	root := gateway.OpenRestyRoot()
	www := gatewayManager().WWWDir
	settings, err := gateway.LoadSettings(root)
	if err != nil {
		fail(c, err)
		return
	}
	settings.Image, err = dockerx.NormalizeImage(settings.Image)
	if err != nil {
		bad(c, err.Error())
		return
	}
	if err := settings.Validate(); err != nil {
		bad(c, err.Error())
		return
	}
	view, err := a.tasks.Start("openresty:install", "安装 OpenResty", "gateway", func(report func(string)) error {
		report("正在准备目录和默认配置")
		if err := gateway.EnsureLayout(root, www); err != nil {
			return err
		}
		conf, err := gateway.PrepareConf(root, settings)
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(root, "panel.json")); err != nil {
			if err := gateway.SaveSettings(root, settings); err != nil {
				return err
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		report("正在拉取镜像")
		if err := a.docker.Pull(ctx, settings.Image, report); err != nil {
			return err
		}
		publish, err := settings.ResolvedPublishPorts()
		if err != nil {
			return err
		}
		report("正在创建并启动容器")
		if err := a.docker.CreateOpenResty(ctx, dockerx.OpenRestySpec{
			Name: name, Image: settings.Image, Restart: settings.Restart,
			NetworkMode: settings.NetworkMode, Binds: gateway.Binds(root, www, conf),
			PublishPorts: publish,
		}); err != nil {
			return err
		}
		report("正在检查配置")
		if err := a.docker.WaitRunning(ctx, name, 15*time.Second); err != nil {
			startErr := a.openRestyStartError(context.Background(), name, err)
			_ = a.docker.RemoveContainer(context.Background(), name, true)
			return startErr
		}
		if _, err := a.gatewaySignal(context.Background(), "test"); err != nil {
			_ = a.docker.RemoveContainer(context.Background(), name, true)
			return err
		}
		report("OpenResty 已启动")
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "已存在") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"task": view})
}

func (a *API) restartOpenResty(c *gin.Context) {
	name := gatewayContainer()
	state, err := a.docker.OpenRestyState(c.Request.Context(), name)
	if err != nil {
		fail(c, err)
		return
	}
	if !state.Installed {
		bad(c, "请先安装 OpenResty")
		return
	}
	if err := a.docker.ContainerAction(c.Request.Context(), name, "restart"); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) saveOpenResty(c *gin.Context) {
	var settings gateway.Settings
	if c.ShouldBindJSON(&settings) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	image, err := dockerx.NormalizeImage(settings.Image)
	if err != nil {
		bad(c, err.Error())
		return
	}
	settings.Image = image
	if err := settings.Validate(); err != nil {
		bad(c, err.Error())
		return
	}
	root := gateway.OpenRestyRoot()
	www := gatewayManager().WWWDir
	if err := gateway.EnsureLayout(root, www); err != nil {
		fail(c, err)
		return
	}
	prev, err := gateway.LoadSettings(root)
	if err != nil {
		fail(c, err)
		return
	}
	state, err := a.docker.OpenRestyState(c.Request.Context(), gatewayContainer())
	if err != nil {
		fail(c, err)
		return
	}
	confPath := state.ConfSource
	if confPath == "" {
		confPath = gateway.ConfPath(root)
	}
	backup, _ := os.ReadFile(confPath)
	if err := gateway.WriteConf(confPath, settings); err != nil {
		fail(c, err)
		return
	}
	restore := func() {
		if backup != nil {
			_ = os.WriteFile(confPath, backup, 0o644)
		}
	}
	if state.Running {
		if _, err := a.gatewaySignal(c.Request.Context(), "test"); err != nil {
			restore()
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
	}
	if err := gateway.SaveSettings(root, settings); err != nil {
		restore()
		fail(c, err)
		return
	}
	publishSame := gateway.NormalizePublishPorts(prev.PublishPorts) == settings.PublishPorts
	same := state.Installed && state.Image == settings.Image && state.Restart == settings.Restart && state.NetworkMode == settings.NetworkMode && publishSame
	if state.Running && same {
		if _, err := a.gatewaySignal(c.Request.Context(), "reload"); err != nil {
			restore()
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	if !state.Installed {
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	binds := state.Binds
	if len(binds) == 0 {
		conf, err := gateway.PrepareConf(root, settings)
		if err != nil {
			fail(c, err)
			return
		}
		binds = gateway.Binds(root, www, conf)
	}
	name := gatewayContainer()
	view, err := a.tasks.Start("openresty:apply", "应用 OpenResty 设置", "gateway", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if state.Image != settings.Image {
			report("正在拉取镜像")
			if err := a.docker.Pull(ctx, settings.Image, report); err != nil {
				return err
			}
		}
		publish, err := settings.ResolvedPublishPorts()
		if err != nil {
			return err
		}
		report("正在重建容器")
		if err := a.docker.RemoveContainer(ctx, name, true); err != nil {
			return err
		}
		if err := a.docker.CreateOpenResty(ctx, dockerx.OpenRestySpec{
			Name: name, Image: settings.Image, Restart: settings.Restart,
			NetworkMode: settings.NetworkMode, Binds: binds,
			PublishPorts: publish,
		}); err != nil {
			return err
		}
		report("正在检查配置")
		if err := a.docker.WaitRunning(ctx, name, 15*time.Second); err != nil {
			return a.openRestyStartError(context.Background(), name, err)
		}
		if _, err := a.gatewaySignal(context.Background(), "test"); err != nil {
			return err
		}
		report("设置已生效")
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "已存在") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"task": view})
}

func (a *API) openRestyStartError(ctx context.Context, name string, cause error) error {
	logs, _ := a.docker.Logs(ctx, name, "30", "")
	if line := lastLogLine(logs); line != "" {
		return fmt.Errorf("OpenResty 启动失败：%s", line)
	}
	if cause != nil {
		return cause
	}
	return fmt.Errorf("OpenResty 启动失败")
}

func lastLogLine(logs string) string {
	lines := strings.Split(logs, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		line = stripLogTimestampPrefix(line)
		if line == "" {
			continue
		}
		if len(line) > 240 {
			line = line[:240]
		}
		return line
	}
	return ""
}

func stripLogTimestampPrefix(line string) string {
	if len(line) > 30 && line[4] == '-' && line[10] == 'T' {
		if idx := strings.IndexByte(line, ' '); idx > 0 && idx < 40 {
			return strings.TrimSpace(line[idx+1:])
		}
	}
	// 2006-01-02 15:04:05 message
	if len(line) > 20 && line[4] == '-' && line[10] == ' ' && line[13] == ':' && line[16] == ':' && line[19] == ' ' {
		return strings.TrimSpace(line[20:])
	}
	return line
}
