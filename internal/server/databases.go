package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remotecontrol/internal/databases"
	"remotecontrol/internal/dockerx"

	"github.com/gin-gonic/gin"
)

type databaseItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Engine   string `json:"engine"`
	Title    string `json:"title"`
	Image    string `json:"image"`
	State    string `json:"state"`
	Status   string `json:"status"`
	Managed  bool   `json:"managed"`
	Joined   bool   `json:"joined"`
	Port     int    `json:"port"`
	HostPort int    `json:"hostPort,omitempty"`
	Address  string `json:"address"`
}

func (a *API) listDatabases(c *gin.Context) {
	items, err := a.databaseItems(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"network": databases.Network, "engines": databases.Engines(), "items": items})
}

func (a *API) createDatabase(c *gin.Context) {
	var req struct {
		Engine   string `json:"engine"`
		Version  string `json:"version"`
		Name     string `json:"name"`
		Password string `json:"password"`
		Database string `json:"database"`
		Port     int    `json:"port"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	plan, err := databases.Prepare(databases.Request{
		Engine: req.Engine, Version: req.Version, Name: req.Name,
		Password: req.Password, Database: req.Database, Port: req.Port,
	})
	if err != nil {
		bad(c, err.Error())
		return
	}
	if _, err := a.docker.InspectContainer(c.Request.Context(), plan.Spec.Name); err == nil {
		bad(c, "同名容器已存在")
		return
	} else if !strings.Contains(err.Error(), "不存在") {
		fail(c, err)
		return
	}
	view, err := a.tasks.Start("database:"+plan.Spec.Name, "创建数据库 "+plan.Spec.Name, "databases", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		report("正在准备统一网络 " + databases.Network)
		if err := a.docker.EnsureNetwork(ctx, databases.Network); err != nil {
			return err
		}
		report("正在准备数据目录")
		if err := os.MkdirAll(plan.DataDir, 0o777); err != nil {
			return err
		}
		report("正在检查镜像")
		ok, err := a.docker.HasImage(ctx, plan.Image)
		if err != nil {
			return err
		}
		if !ok {
			report("正在拉取镜像")
			if err := a.docker.Pull(ctx, plan.Image, report); err != nil {
				return err
			}
		}
		report("正在创建并启动容器")
		result, err := a.docker.CreateContainer(ctx, plan.Spec)
		if err != nil {
			return err
		}
		if !result.Started {
			if result.Warning != "" {
				return fmt.Errorf("%s", result.Warning)
			}
			return fmt.Errorf("数据库容器没有启动")
		}
		report("数据库已加入统一网络 " + databases.Network)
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

func (a *API) joinDatabases(c *gin.Context) {
	items, err := a.databaseItems(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	if err := a.docker.EnsureNetwork(c.Request.Context(), databases.Network); err != nil {
		fail(c, err)
		return
	}
	joined := 0
	for _, item := range items {
		if item.Joined {
			continue
		}
		if err := a.docker.ConnectNetwork(c.Request.Context(), databases.Network, item.ID, ""); err != nil {
			fail(c, err)
			return
		}
		joined++
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "joined": joined})
}

func (a *API) getDatabase(c *gin.Context) {
	item, brief, ok, err := a.oneDatabase(c.Request.Context(), c.Param("name"))
	if err != nil {
		fail(c, err)
		return
	}
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "数据库不存在"})
		return
	}
	detail, err := a.docker.InspectContainer(c.Request.Context(), brief.ID)
	if err != nil {
		fail(c, err)
		return
	}
	user, database := databases.Account(item.Engine, detail.Env)
	engine, _ := databases.Find(item.Engine)
	runtime, err := a.docker.DatabaseRuntime(c.Request.Context(), brief.ID, engine.Port)
	if err != nil {
		fail(c, err)
		return
	}
	host := ""
	if runtime.HostPort > 0 {
		if runtime.PublishMode == "local" {
			host = fmt.Sprintf("127.0.0.1:%d", runtime.HostPort)
		} else {
			host = fmt.Sprintf("0.0.0.0:%d", runtime.HostPort)
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"name": item.Name, "engine": item.Engine, "title": item.Title, "image": item.Image,
		"user": user, "database": database, "password": databases.Password(item.Engine, detail.Env, detail.Cmd),
		"address": item.Address, "hostAddress": host, "joined": item.Joined, "managed": item.Managed,
		"network": databases.Network, "hostPort": runtime.HostPort, "port": item.Port,
		"version": databases.VersionOf(engine, item.Image),
		"restart": runtime.Restart, "memoryMB": runtime.MemoryMB, "cpuMillis": runtime.CPUMillis,
		"publishMode": runtime.PublishMode, "timezone": runtime.Timezone,
		"maxConnections": runtime.MaxConnections, "charset": runtime.Charset,
		"maxmemory": runtime.Maxmemory, "maxmemoryPolicy": runtime.MaxmemoryPolicy,
		"appendonly": runtime.Appendonly, "running": runtime.Running,
	})
}

func (a *API) editDatabase(c *gin.Context) {
	var req databases.EditRequest
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	item, brief, ok, err := a.oneDatabase(c.Request.Context(), c.Param("name"))
	if err != nil {
		fail(c, err)
		return
	}
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "数据库不存在"})
		return
	}
	detail, err := a.docker.InspectContainer(c.Request.Context(), brief.ID)
	if err != nil {
		fail(c, err)
		return
	}
	engine, found := databases.Find(item.Engine)
	if !found {
		bad(c, "数据库类型无法识别")
		return
	}
	req.Normalize()
	if err := req.Validate(engine); err != nil {
		bad(c, err.Error())
		return
	}
	port := req.Port
	if req.PublishMode == databases.PublishOff {
		port = 0
	}
	image, _, _, err := databases.ResolveEdit(engine, detail.Image, req.Version, req.Password, func() int {
		if port > 0 {
			return port
		}
		return engine.Port
	}())
	if err != nil {
		bad(c, err.Error())
		return
	}
	oldPassword := databases.Password(item.Engine, detail.Env, detail.Cmd)
	password := strings.TrimSpace(req.Password)
	if password == "" || password == oldPassword {
		password = ""
	}
	edit := dockerx.DatabaseEdit{
		Image: image, Kind: item.Engine, PrivatePort: engine.Port, HostPort: port,
		PublishMode: req.PublishMode, Password: password, OldPassword: oldPassword,
		Restart: req.Restart, MemoryMB: req.MemoryMB, CPUMillis: req.CPUMillis, Start: req.Start,
		Timezone: req.Timezone, MaxConnections: req.MaxConnections, Charset: req.Charset,
		Maxmemory: req.Maxmemory, MaxmemoryPolicy: req.MaxmemoryPolicy, Appendonly: req.Appendonly,
	}
	view, err := a.tasks.Start("database:"+item.Name, "编辑数据库 "+item.Name, "databases", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		return a.docker.RecreateDatabase(ctx, brief.ID, edit, report)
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

func (a *API) joinDatabase(c *gin.Context) {
	item, _, ok, err := a.oneDatabase(c.Request.Context(), c.Param("name"))
	if err != nil {
		fail(c, err)
		return
	}
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "数据库不存在"})
		return
	}
	if err := a.docker.EnsureNetwork(c.Request.Context(), databases.Network); err != nil {
		fail(c, err)
		return
	}
	if err := a.docker.ConnectNetwork(c.Request.Context(), databases.Network, item.ID, ""); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) databaseAction(c *gin.Context) {
	action := c.Param("action")
	switch action {
	case "start", "stop", "restart":
	default:
		bad(c, "不支持的操作")
		return
	}
	item, _, ok, err := a.oneDatabase(c.Request.Context(), c.Param("name"))
	if err != nil {
		fail(c, err)
		return
	}
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "数据库不存在"})
		return
	}
	if err := a.docker.ContainerAction(c.Request.Context(), item.ID, action); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) deleteDatabase(c *gin.Context) {
	item, _, ok, err := a.oneDatabase(c.Request.Context(), c.Param("name"))
	if err != nil {
		fail(c, err)
		return
	}
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "数据库不存在"})
		return
	}
	if !item.Managed {
		bad(c, "只能删除本面板创建的数据库")
		return
	}
	if err := a.docker.RemoveContainer(c.Request.Context(), item.ID, true); err != nil {
		fail(c, err)
		return
	}
	if queryBool(c, "data") {
		dir, err := databases.DataPath(item.Engine, item.Name)
		if err != nil {
			fail(c, err)
			return
		}
		if err := os.RemoveAll(filepath.Dir(dir)); err != nil {
			fail(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) databaseItems(ctx context.Context) ([]databaseItem, error) {
	briefs, err := a.docker.ListBriefs(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]databaseItem, 0)
	for _, brief := range briefs {
		engine, ok := databases.EngineOf(brief.Labels, brief.Image)
		if !ok {
			continue
		}
		joined := false
		for _, name := range brief.Networks {
			if name == databases.Network {
				joined = true
				break
			}
		}
		hostPort := 0
		for _, port := range brief.Ports {
			if int(port.Private) == engine.Port && port.Public > 0 {
				hostPort = int(port.Public)
				break
			}
		}
		address := ""
		if joined {
			address = fmt.Sprintf("%s:%d", brief.Name, engine.Port)
		}
		items = append(items, databaseItem{
			ID: brief.ID, Name: brief.Name, Engine: engine.ID, Title: engine.Title, Image: brief.Image,
			State: brief.State, Status: brief.Status, Managed: databases.Managed(brief.Labels), Joined: joined,
			Port: engine.Port, HostPort: hostPort, Address: address,
		})
	}
	return items, nil
}

func (a *API) oneDatabase(ctx context.Context, name string) (databaseItem, dockerx.ContainerBrief, bool, error) {
	briefs, err := a.docker.ListBriefs(ctx)
	if err != nil {
		return databaseItem{}, dockerx.ContainerBrief{}, false, err
	}
	for _, brief := range briefs {
		if brief.Name != name {
			continue
		}
		items, err := a.databaseItems(ctx)
		if err != nil {
			return databaseItem{}, dockerx.ContainerBrief{}, false, err
		}
		for _, item := range items {
			if item.Name == name {
				return item, brief, true, nil
			}
		}
		return databaseItem{}, brief, false, nil
	}
	return databaseItem{}, dockerx.ContainerBrief{}, false, nil
}
