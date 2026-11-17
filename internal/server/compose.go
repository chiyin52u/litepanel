package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"remotecontrol/internal/compose"
)

func (a *API) listCompose(c *gin.Context) {
	items, err := a.compose.List()
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (a *API) getCompose(c *gin.Context) {
	item, err := a.compose.Get(c.Param("name"))
	if err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (a *API) exportCompose(c *gin.Context) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if len(req.IDs) == 0 {
		bad(c, "请选择容器")
		return
	}
	if len(req.IDs) > 30 {
		bad(c, "一次最多导出 30 个容器")
		return
	}
	items := make([]compose.ExportContainer, 0, len(req.IDs))
	for _, id := range req.IDs {
		detail, err := a.docker.InspectContainer(c.Request.Context(), id)
		if err != nil {
			fail(c, err)
			return
		}
		ports := make([]compose.ExportPort, 0, len(detail.Ports))
		for _, port := range detail.Ports {
			ports = append(ports, compose.ExportPort{IP: port.IP, Private: port.Private, Public: port.Public, Type: port.Type})
		}
		mounts := make([]compose.ExportMount, 0, len(detail.Mounts))
		for _, item := range detail.Mounts {
			mounts = append(mounts, compose.ExportMount{
				Type: item.Type, Name: item.Name, Source: item.Source, Destination: item.Destination, RW: item.RW,
			})
		}
		item := compose.ExportContainer{
			Name: detail.Name, Image: detail.Image, Restart: detail.RestartPolicy, RestartRetry: detail.RestartRetry,
			NetworkMode: detail.NetworkMode, User: detail.User, WorkingDir: detail.WorkingDir, Privileged: detail.Privileged,
			Env: detail.Env, Cmd: detail.Cmd, Entrypoint: detail.Entrypoint, Ports: ports, Mounts: mounts, Networks: detail.Networks,
		}
		if defaults, err := a.docker.ImageDefaults(c.Request.Context(), detail.Image); err == nil {
			compose.OmitImageDefaults(&item, compose.ExportContainer{Env: defaults.Env, Cmd: defaults.Cmd, Entrypoint: defaults.Entrypoint})
		}
		items = append(items, item)
	}
	content, err := compose.Render(items)
	if err != nil {
		bad(c, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"content": content})
}

func (a *API) saveCompose(c *gin.Context) {
	var req struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	content, err := a.compose.Save(req.Name, req.Content)
	if err != nil {
		bad(c, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "content": content, "networkFixed": content != req.Content})
}

func (a *API) deleteCompose(c *gin.Context) {
	name := c.Param("name")
	if !queryBool(c, "down") {
		if err := a.compose.Delete(name); err != nil {
			if isInputErr(err.Error()) {
				bad(c, err.Error())
				return
			}
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	if _, err := a.compose.Get(name); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	view, err := a.tasks.Start("compose:"+name, "停止并删除 "+name, "compose", func(report func(string)) error {
		report("正在停止容器")
		if err := a.compose.RunStream(context.Background(), name, "down", report); err != nil {
			return err
		}
		report("正在删除项目文件")
		return a.compose.Delete(name)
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

func (a *API) runCompose(c *gin.Context) {
	action := c.Param("action")
	name := c.Param("name")
	switch action {
	case "up", "down", "restart":
		if _, err := a.compose.Get(name); err != nil {
			if isInputErr(err.Error()) {
				bad(c, err.Error())
				return
			}
			fail(c, err)
			return
		}
		title := map[string]string{"up": "启动项目 ", "down": "停止项目 ", "restart": "重启项目 "}[action] + name
		view, err := a.tasks.Start("compose:"+name, title, "", func(report func(string)) error {
			report("正在执行")
			return a.compose.RunStream(context.Background(), name, action, report)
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
	case "logs":
		output, err := a.compose.Run(c.Request.Context(), name, action)
		if err != nil {
			code := http.StatusBadGateway
			if isInputErr(err.Error()) {
				code = http.StatusBadRequest
			}
			c.JSON(code, gin.H{"error": err.Error(), "output": output})
			return
		}
		c.JSON(http.StatusOK, gin.H{"output": output})
	default:
		bad(c, "不支持的操作")
	}
}
