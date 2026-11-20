package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"remotecontrol/internal/dockerx"

	"github.com/gin-gonic/gin"
)

func (a *API) inspectImage(c *gin.Context) {
	ref := strings.TrimSpace(c.Query("ref"))
	if ref == "" {
		bad(c, "请选择镜像")
		return
	}
	detail, err := a.docker.InspectImage(c.Request.Context(), ref)
	if err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, detail)
}

func (a *API) imageUsers(c *gin.Context) {
	id := strings.TrimSpace(c.Query("id"))
	if id == "" {
		id = strings.TrimSpace(c.Query("ref"))
	}
	if id == "" {
		bad(c, "请选择镜像")
		return
	}
	items, err := a.docker.ImageUsers(c.Request.Context(), id)
	if err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	if items == nil {
		items = []dockerx.ImageUser{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (a *API) listImages(c *gin.Context) {
	items, err := a.docker.ListImages(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	if items == nil {
		items = []dockerx.Image{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (a *API) pullImage(c *gin.Context) {
	var req struct {
		Image string `json:"image"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	ref, err := dockerx.NormalizeImage(req.Image)
	if err != nil {
		bad(c, err.Error())
		return
	}
	view, err := a.tasks.Start("pull:"+ref, "拉取镜像 "+ref, "images", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		report("正在拉取 " + ref)
		return a.docker.Pull(ctx, ref, report)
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

func (a *API) removeImage(c *gin.Context) {
	var req struct {
		Ref   string `json:"ref"`
		Force bool   `json:"force"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := a.docker.RemoveImage(c.Request.Context(), req.Ref, req.Force); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) untagImage(c *gin.Context) {
	var req struct {
		Tag string `json:"tag"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := a.docker.UntagImage(c.Request.Context(), req.Tag); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) pruneImages(c *gin.Context) {
	result, err := a.docker.PruneImages(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (a *API) listNetworks(c *gin.Context) {
	items, err := a.docker.ListNetworks(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	if items == nil {
		items = []dockerx.Network{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (a *API) inspectNetwork(c *gin.Context) {
	detail, err := a.docker.InspectNetwork(c.Request.Context(), c.Param("id"))
	if err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, detail)
}

func (a *API) createNetwork(c *gin.Context) {
	var req struct {
		Name    string `json:"name"`
		Driver  string `json:"driver"`
		Subnet  string `json:"subnet"`
		Gateway string `json:"gateway"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	id, err := a.docker.CreateNetwork(c.Request.Context(), dockerx.NetworkSpec{
		Name: req.Name, Driver: req.Driver, Subnet: req.Subnet, Gateway: req.Gateway,
	})
	if err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

func (a *API) connectNetwork(c *gin.Context) {
	var req struct {
		Container string `json:"container"`
		IPv4      string `json:"ipv4"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := a.docker.ConnectNetwork(c.Request.Context(), c.Param("id"), req.Container, req.IPv4); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) disconnectNetwork(c *gin.Context) {
	var req struct {
		Container string `json:"container"`
		Force     bool   `json:"force"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := a.docker.DisconnectNetwork(c.Request.Context(), c.Param("id"), req.Container, req.Force); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) removeNetwork(c *gin.Context) {
	if err := a.docker.RemoveNetwork(c.Request.Context(), c.Param("id")); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) listVolumes(c *gin.Context) {
	items, err := a.docker.ListVolumes(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	if items == nil {
		items = []dockerx.Volume{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (a *API) createVolume(c *gin.Context) {
	var req struct {
		Name   string `json:"name"`
		Driver string `json:"driver"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := a.docker.CreateVolume(c.Request.Context(), req.Name, req.Driver); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) removeVolume(c *gin.Context) {
	if err := a.docker.RemoveVolume(c.Request.Context(), c.Param("name"), queryBool(c, "force")); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
