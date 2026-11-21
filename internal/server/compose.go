package server

import (
	"context"
	"net/http"
	"strconv"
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
	items = a.compose.StatusForList(c.Request.Context(), items)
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
	services, sum, err := a.compose.Ps(c.Request.Context(), item.Name)
	if err == nil {
		item.Status = &sum
		c.JSON(http.StatusOK, gin.H{
			"name": item.Name, "content": item.Content, "updatedAt": item.UpdatedAt,
			"status": sum, "services": services,
		})
		return
	}
	c.JSON(http.StatusOK, item)
}

func (a *API) composeStatus(c *gin.Context) {
	name := c.Param("name")
	if _, err := a.compose.Get(name); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	services, sum, err := a.compose.Ps(c.Request.Context(), name)
	if err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"name": name, "status": sum, "services": services})
}

func (a *API) composeConfig(c *gin.Context) {
	name := c.Param("name")
	var req struct {
		Content string `json:"content"`
	}
	_ = c.ShouldBindJSON(&req)
	if strings.TrimSpace(req.Content) == "" {
		if _, err := a.compose.Get(name); err != nil {
			if isInputErr(err.Error()) {
				bad(c, err.Error())
				return
			}
			fail(c, err)
			return
		}
	} else if !composeNameOK(name) {
		bad(c, "项目名称须为小写字母、数字、下划线或中横线，并以字母或数字开头")
		return
	}
	output, err := a.compose.Config(c.Request.Context(), name, req.Content)
	if err != nil {
		code := http.StatusBadRequest
		c.JSON(code, gin.H{"error": err.Error(), "output": output})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "output": output})
}

func composeNameOK(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 63 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '_' || r == '-':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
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

func (a *API) composeLogs(c *gin.Context) {
	name := c.Param("name")
	if _, err := a.compose.Get(name); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	tail := 400
	if n, err := strconv.Atoi(c.DefaultQuery("tail", "400")); err == nil {
		tail = n
	}
	var services []string
	if svc := strings.TrimSpace(c.Query("service")); svc != "" {
		services = []string{svc}
	}
	output, err := a.compose.RunOpts(c.Request.Context(), name, compose.RunOptions{
		Action: "logs", Services: services, Tail: tail,
	})
	if err != nil {
		code := http.StatusBadGateway
		if isInputErr(err.Error()) {
			code = http.StatusBadRequest
		}
		c.JSON(code, gin.H{"error": err.Error(), "output": output})
		return
	}
	c.JSON(http.StatusOK, gin.H{"output": output})
}

func (a *API) runCompose(c *gin.Context) {
	action := c.Param("action")
	name := c.Param("name")
	var req struct {
		Services []string `json:"services"`
		Service  string   `json:"service"`
		Tail     int      `json:"tail"`
	}
	_ = c.ShouldBindJSON(&req)
	services := append([]string{}, req.Services...)
	if svc := strings.TrimSpace(req.Service); svc != "" {
		services = append(services, svc)
	}

	switch action {
	case "up", "down", "restart", "stop", "pull":
		if _, err := a.compose.Get(name); err != nil {
			if isInputErr(err.Error()) {
				bad(c, err.Error())
				return
			}
			fail(c, err)
			return
		}
		titles := map[string]string{
			"up": "启动", "down": "停止项目", "restart": "重启", "stop": "停止", "pull": "拉取镜像",
		}
		label := titles[action] + " " + name
		if len(services) == 1 {
			label = titles[action] + " " + name + "/" + services[0]
		} else if len(services) > 1 {
			label = titles[action] + " " + name + "（" + strconv.Itoa(len(services)) + " 个服务）"
		}
		taskKey := "compose:" + name + ":" + action
		if len(services) > 0 {
			taskKey += ":" + strings.Join(services, ",")
		}
		view, err := a.tasks.Start(taskKey, label, "compose", func(report func(string)) error {
			report("正在执行")
			return a.compose.RunStreamOpts(context.Background(), name, compose.RunOptions{
				Action: action, Services: services,
			}, report)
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
		output, err := a.compose.RunOpts(c.Request.Context(), name, compose.RunOptions{
			Action: "logs", Services: services, Tail: req.Tail,
		})
		if err != nil {
			code := http.StatusBadGateway
			if isInputErr(err.Error()) {
				code = http.StatusBadRequest
			}
			c.JSON(code, gin.H{"error": err.Error(), "output": output})
			return
		}
		c.JSON(http.StatusOK, gin.H{"output": output})
	case "config":
		output, err := a.compose.Config(c.Request.Context(), name, "")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "output": output})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "output": output})
	default:
		bad(c, "不支持的操作")
	}
}
