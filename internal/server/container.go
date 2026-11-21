package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"remotecontrol/internal/databases"
	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/systemx"

	"github.com/gin-gonic/gin"
)

func (a *API) listContainers(c *gin.Context) {
	items, err := a.docker.ListContainers(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	if items == nil {
		items = []dockerx.Container{}
	}
	_ = a.docker.EnrichRestartInfo(c.Request.Context(), items)
	for i := range items {
		items[i].Origin = containerOrigin(items[i].Name, items[i].Image, items[i].Labels)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (a *API) containerStats(c *gin.Context) {
	var ids []string
	if raw := strings.TrimSpace(c.Query("ids")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				ids = append(ids, part)
			}
		}
	}
	items, err := a.docker.ContainerStats(c.Request.Context(), ids)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (a *API) inspectContainer(c *gin.Context) {
	item, err := a.docker.InspectContainer(c.Request.Context(), c.Param("id"))
	if err != nil {
		fail(c, err)
		return
	}
	item.Origin = containerOrigin(item.Name, item.Image, item.Labels)
	c.JSON(http.StatusOK, item)
}

func (a *API) editContainer(c *gin.Context) {
	id := c.Param("id")
	var req struct {
		Name        string             `json:"name"`
		Image       string             `json:"image"`
		Ports       string             `json:"ports"`
		Env         string             `json:"env"`
		Volumes     string             `json:"volumes"`
		Restart     string             `json:"restart"`
		Command     string             `json:"command"`
		Entrypoint  string             `json:"entrypoint"`
		User        string             `json:"user"`
		WorkingDir  string             `json:"workingDir"`
		NetworkMode string             `json:"networkMode"`
		Networks    []string           `json:"networks"`
		Privileged  bool               `json:"privileged"`
		MemoryMB    int64              `json:"memoryMB"`
		CPUMillis   int64              `json:"cpuMillis"`
		Health      dockerx.HealthEdit `json:"health"`
		Start       bool               `json:"start"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	edit := dockerx.EditSpec{
		Name: req.Name, Image: req.Image, Ports: dockerx.Lines(req.Ports), Env: dockerx.Lines(req.Env),
		Volumes: dockerx.Lines(req.Volumes), Restart: req.Restart, Command: req.Command, Entrypoint: req.Entrypoint,
		User: req.User, WorkingDir: req.WorkingDir, NetworkMode: req.NetworkMode, Networks: req.Networks,
		Privileged: req.Privileged, MemoryMB: req.MemoryMB, CPUMillis: req.CPUMillis, Health: req.Health, Start: req.Start,
	}
	current, err := a.docker.InspectContainer(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	if msg := originDenied(containerOrigin(current.Name, current.Image, current.Labels), "edit"); msg != "" {
		bad(c, msg)
		return
	}
	if err := a.docker.ValidateEdit(c.Request.Context(), id, edit); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = current.Name
	}
	view, err := a.tasks.Start("edit:"+name, "编辑容器 "+name, "containers", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if edit.NetworkMode != "host" && edit.NetworkMode != "none" {
			if err := a.docker.EnsureNetwork(ctx, dockerx.PanelNetwork); err != nil {
				return err
			}
		}
		return a.docker.ApplyEdit(ctx, id, edit, report)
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

func (a *API) updateContainer(c *gin.Context) {
	id := c.Param("id")
	item, err := a.docker.InspectContainer(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	if msg := originDenied(containerOrigin(item.Name, item.Image, item.Labels), "update"); msg != "" {
		bad(c, msg)
		return
	}
	name := item.Name
	if name == "" {
		name = id
	}
	if item.Image == "" || strings.HasPrefix(item.Image, "sha256:") || strings.Contains(item.Image, "@") {
		bad(c, "容器没有可用的镜像标签，无法拉取更新")
		return
	}
	view, err := a.tasks.Start("update:"+name, "更新容器 "+name, "containers", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		return a.docker.UpdateContainer(ctx, id, report)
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

func (a *API) containerAction(c *gin.Context) {
	action := c.Param("action")
	switch action {
	case "start", "stop", "restart", "pause", "unpause":
	case "quell-storm":
		if err := a.docker.QuellRestartStorm(c.Request.Context(), c.Param("id")); err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	default:
		bad(c, "不支持的操作")
		return
	}
	if err := a.docker.ContainerAction(c.Request.Context(), c.Param("id"), action); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) removeContainer(c *gin.Context) {
	current, err := a.docker.InspectContainer(c.Request.Context(), c.Param("id"))
	if err != nil {
		fail(c, err)
		return
	}
	if msg := originDenied(containerOrigin(current.Name, current.Image, current.Labels), "delete"); msg != "" {
		bad(c, msg)
		return
	}
	if err := a.docker.RemoveContainer(c.Request.Context(), c.Param("id"), queryBool(c, "force")); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) recreateContainer(c *gin.Context) {
	id := c.Param("id")
	item, err := a.docker.InspectContainer(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	if msg := originDenied(containerOrigin(item.Name, item.Image, item.Labels), "recreate"); msg != "" {
		bad(c, msg)
		return
	}
	name := item.Name
	if name == "" {
		name = id
	}
	view, err := a.tasks.Start("recreate:"+name, "重建容器 "+name, "containers", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		return a.docker.RecreateContainer(ctx, id, report)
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

func (a *API) commitContainer(c *gin.Context) {
	id := c.Param("id")
	var req struct {
		Tag     string `json:"tag"`
		Comment string `json:"comment"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	item, err := a.docker.InspectContainer(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	if msg := originDenied(containerOrigin(item.Name, item.Image, item.Labels), "commit"); msg != "" {
		bad(c, msg)
		return
	}
	tag, err := dockerx.NormalizeImage(req.Tag)
	if err != nil {
		bad(c, err.Error())
		return
	}
	name := item.Name
	if name == "" {
		name = id
	}
	view, err := a.tasks.Start("commit:"+name+":"+tag, "提交镜像 "+tag, "images", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		report("正在把 " + name + " 提交为 " + tag)
		imageID, err := a.docker.CommitContainer(ctx, id, tag, req.Comment)
		if err != nil {
			return err
		}
		report("已生成 " + tag + " " + imageID)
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
	c.JSON(http.StatusAccepted, gin.H{"task": view, "tag": tag})
}

func (a *API) downloadContainerLogs(c *gin.Context) {
	id := c.Param("id")
	logs, err := a.docker.Logs(c.Request.Context(), id, "5000", "")
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"logs": logs})
}

func (a *API) containerLogs(c *gin.Context) {
	tail := c.DefaultQuery("tail", "300")
	n, err := strconv.Atoi(tail)
	if err != nil || n < 1 || n > 5000 {
		tail = "300"
	}
	id := c.Param("id")
	detail, _ := a.docker.InspectContainer(c.Request.Context(), id)
	markID := containerLogMarkID(id, detail.ID)
	since := systemx.ReadLogMark(a.dataDir, markID)
	logs, err := a.docker.Logs(c.Request.Context(), id, tail, since)
	if err != nil {
		fail(c, err)
		return
	}
	if detail.Error != "" {
		head := "【启动失败】" + detail.Error + "\n【状态】" + detail.State
		if detail.ExitCode != 0 {
			head += " · 退出码 " + strconv.Itoa(detail.ExitCode)
		}
		head += "\n\n---- 容器日志 ----\n"
		logs = head + logs
	}
	c.JSON(http.StatusOK, gin.H{
		"logs": logs, "error": detail.Error, "state": detail.State, "exitCode": detail.ExitCode, "since": since,
	})
}

func (a *API) clearContainerLogs(c *gin.Context) {
	id := c.Param("id")
	detail, _ := a.docker.InspectContainer(c.Request.Context(), id)
	markID := containerLogMarkID(id, detail.ID)
	if err := systemx.WriteLogMark(a.dataDir, markID, time.Now()); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func containerLogMarkID(reqID, fullID string) string {
	id := strings.TrimSpace(fullID)
	if id == "" {
		id = strings.TrimSpace(reqID)
	}
	if id == "" {
		return "container.unknown"
	}
	if len(id) > 64 {
		id = id[:64]
	}
	return "container." + id
}

func (a *API) createContainer(c *gin.Context) {
	var req struct {
		Name        string             `json:"name"`
		Image       string             `json:"image"`
		Ports       string             `json:"ports"`
		Env         string             `json:"env"`
		Volumes     string             `json:"volumes"`
		Restart     string             `json:"restart"`
		Command     string             `json:"command"`
		NetworkMode string             `json:"networkMode"`
		Networks    []string           `json:"networks"`
		Network     string             `json:"network"` // 兼容旧客户端：单网络名
		Privileged  bool               `json:"privileged"`
		MemoryMB    int64              `json:"memoryMB"`
		CPUMillis   int64              `json:"cpuMillis"`
		Health      dockerx.HealthEdit `json:"health"`
		Start       *bool              `json:"start"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	start := true
	if req.Start != nil {
		start = *req.Start
	}
	spec := dockerx.CreateSpec{
		Name:        strings.TrimSpace(req.Name),
		Image:       req.Image,
		Ports:       dockerx.Lines(req.Ports),
		Env:         dockerx.Lines(req.Env),
		Volumes:     dockerx.Lines(req.Volumes),
		Restart:     req.Restart,
		Command:     req.Command,
		NetworkMode: req.NetworkMode,
		Networks:    req.Networks,
		Network:     req.Network,
		Privileged:  req.Privileged,
		MemoryMB:    req.MemoryMB,
		CPUMillis:   req.CPUMillis,
		Health:      req.Health,
		Start:       start,
	}
	dockerx.NormalizeCreateNetworks(&spec)
	if err := dockerx.ValidateCreate(spec); err != nil {
		bad(c, err.Error())
		return
	}
	image, _ := dockerx.NormalizeImage(spec.Image)
	title := "创建容器 " + image
	key := "container:" + image
	if spec.Name != "" {
		title = "创建容器 " + spec.Name
		key = "container:" + spec.Name
	}
	view, err := a.tasks.Start(key, title, "containers", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if spec.Network != "host" && spec.Network != "none" {
			report("正在准备统一网络 " + dockerx.PanelNetwork)
			if err := a.docker.EnsureNetwork(ctx, dockerx.PanelNetwork); err != nil {
				return err
			}
			for _, name := range spec.Networks {
				name = strings.TrimSpace(name)
				if name == "" || name == dockerx.PanelNetwork {
					continue
				}
				if err := a.docker.EnsureNetwork(ctx, name); err != nil {
					return err
				}
			}
		}
		report("正在检查镜像")
		ok, err := a.docker.HasImage(ctx, spec.Image)
		if err != nil {
			return err
		}
		if !ok {
			report("正在拉取镜像")
			if err := a.docker.Pull(ctx, spec.Image, report); err != nil {
				return err
			}
		}
		report("正在创建容器")
		result, err := a.docker.CreateContainer(ctx, spec)
		if err != nil {
			return err
		}
		if result.Warning != "" {
			report(result.Warning)
		}
		if result.Started {
			report("容器已启动")
		} else {
			report("容器已创建")
		}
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

func containerOrigin(name, image string, labels map[string]string) string {
	if name == gatewayContainer() {
		return "gateway"
	}
	if _, ok := databases.EngineOf(labels, image); ok {
		return "database"
	}
	return ""
}

func originDenied(origin, action string) string {
	switch origin {
	case "database":
		if action == "delete" {
			return "数据库请在数据库页面删除"
		}
		if action == "update" {
			return "数据库请在数据库页面编辑或更新"
		}
		return "数据库请在数据库页面编辑"
	case "gateway":
		if action == "delete" {
			return "网关不能在容器列表中删除"
		}
		if action == "update" {
			return "网关请在网关设置中更新"
		}
		return "网关请在网关设置中编辑"
	default:
		return ""
	}
}

func isInputErr(msg string) bool {
	for _, key := range []string{"不能为空", "不合法", "格式", "只允许", "只支持", "本地没有镜像", "请选择", "必须", "挂载", "本地挂载", "不能把", "不能从", "网络不存在", "编排校验失败", "须为小写", "服务名", "只有静态"} {
		if strings.Contains(msg, key) {
			return true
		}
	}
	return false
}
