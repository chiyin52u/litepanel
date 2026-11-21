package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/files"

	"github.com/gin-gonic/gin"
)

func (a *API) inspectVolume(c *gin.Context) {
	detail, err := a.docker.InspectVolume(c.Request.Context(), c.Param("name"))
	if err != nil {
		if isInputErr(err.Error()) || strings.Contains(err.Error(), "No such") || strings.Contains(err.Error(), "不存在") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, detail)
}

func (a *API) listVolumeFiles(c *gin.Context) {
	name := c.Param("name")
	detail, err := a.docker.InspectVolume(c.Request.Context(), name)
	if err != nil {
		if isInputErr(err.Error()) || strings.Contains(err.Error(), "No such") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	if detail.Mountpoint == "" {
		bad(c, "卷没有可用挂载点")
		return
	}
	listing, err := dockerx.ListVolumeDir(detail.Mountpoint, c.Query("path"))
	if err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"volume":     detail.Name,
		"mountpoint": detail.Mountpoint,
		"path":       listing.Path,
		"parent":     listing.Parent,
		"sep":        listing.Sep,
		"crumbs":     listing.Crumbs,
		"items":      listing.Items,
	})
}

func (a *API) exportVolumeLocal(c *gin.Context) {
	var req struct {
		Dir   string `json:"dir"`
		Name  string `json:"name"`
		Force bool   `json:"force"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	volName := c.Param("name")
	detail, err := a.docker.InspectVolume(c.Request.Context(), volName)
	if err != nil {
		if isInputErr(err.Error()) || strings.Contains(err.Error(), "No such") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	if detail.Mountpoint == "" {
		bad(c, "卷没有可用挂载点")
		return
	}
	dir, err := files.Clean(req.Dir)
	if err != nil {
		bad(c, err.Error())
		return
	}
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			bad(c, "目录不存在")
			return
		}
		fail(c, err)
		return
	}
	if !info.IsDir() {
		bad(c, "请选择目录")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = volName + ".tar.gz"
	}
	if err := files.ValidName(name); err != nil {
		bad(c, err.Error())
		return
	}
	lower := strings.ToLower(name)
	if !strings.HasSuffix(lower, ".tar.gz") && !strings.HasSuffix(lower, ".tgz") {
		name += ".tar.gz"
	}
	dest := filepath.Join(dir, name)
	if _, err := os.Lstat(dest); err == nil {
		if !req.Force {
			bad(c, "文件已存在，请换文件名或勾选覆盖")
			return
		}
	} else if !os.IsNotExist(err) {
		fail(c, err)
		return
	}
	mountpoint := detail.Mountpoint
	view, err := a.tasks.Start("vol-export:"+dest, "导出卷 "+volName, "volumes", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		_ = ctx
		report("正在导出卷 " + volName)
		return dockerx.ExportVolumeTarGz(mountpoint, dest, report)
	})
	if err != nil {
		if strings.Contains(err.Error(), "已存在") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"task": view, "path": dest})
}
