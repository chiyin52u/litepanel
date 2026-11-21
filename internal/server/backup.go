package server

import (
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"remotecontrol/internal/backup"

	"github.com/gin-gonic/gin"
)

func (a *API) backupPaths() backup.Paths {
	return backup.DefaultPaths(a.dataDir)
}

func (a *API) listBackups(c *gin.Context) {
	items, err := backup.List(a.backupPaths())
	if err != nil {
		fail(c, err)
		return
	}
	if items == nil {
		items = []backup.Info{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "dir": a.backupPaths().BackupsDir})
}

func (a *API) getBackup(c *gin.Context) {
	item, err := backup.Inspect(a.backupPaths(), c.Param("id"))
	if err != nil {
		if strings.Contains(err.Error(), "不存在") || strings.Contains(err.Error(), "不合法") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (a *API) createBackup(c *gin.Context) {
	var req struct {
		Gateway    *bool `json:"gateway"`
		Databases  *bool `json:"databases"`
		Containers *bool `json:"containers"`
		Networks   *bool `json:"networks"`
		Compose    *bool `json:"compose"`
		Volumes    *bool `json:"volumes"`
	}
	_ = c.ShouldBindJSON(&req)
	flag := func(v *bool) bool {
		if v == nil {
			return true
		}
		return *v
	}
	view, err := a.tasks.Start("backup", "创建备份", "backup", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		_, err := backup.Create(ctx, backup.CreateOptions{
			Paths: a.backupPaths(), Docker: a.docker,
			IncludeGateway: flag(req.Gateway), IncludeDB: flag(req.Databases),
			IncludeCT: flag(req.Containers), IncludeNet: flag(req.Networks),
			IncludeCompose: flag(req.Compose), IncludeVol: flag(req.Volumes), Report: report,
		})
		return err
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

func (a *API) restoreBackup(c *gin.Context) {
	id := c.Param("id")
	path, err := backup.ResolveArchive(a.backupPaths(), id)
	if err != nil {
		bad(c, err.Error())
		return
	}
	view, err := a.tasks.Start("backup", "恢复备份 "+id, "backup", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		return backup.Restore(ctx, backup.RestoreOptions{
			Paths: a.backupPaths(), Docker: a.docker, Compose: a.compose,
			Archive: path, Report: report,
		})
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

func (a *API) deleteBackup(c *gin.Context) {
	if err := backup.Delete(a.backupPaths(), c.Param("id")); err != nil {
		if strings.Contains(err.Error(), "不存在") || strings.Contains(err.Error(), "不合法") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) downloadBackup(c *gin.Context) {
	path, err := backup.ResolveArchive(a.backupPaths(), c.Param("id"))
	if err != nil {
		bad(c, err.Error())
		return
	}
	ticket, err := a.auth.SignDownload(path)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"url":  "/api/files/raw?ticket=" + url.QueryEscape(ticket),
		"name": filepath.Base(path),
	})
}

func (a *API) uploadBackup(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		bad(c, "请选择备份文件")
		return
	}
	src, err := file.Open()
	if err != nil {
		fail(c, err)
		return
	}
	defer src.Close()
	item, err := backup.SaveUpload(a.backupPaths(), file.Filename, src)
	if err != nil {
		bad(c, err.Error())
		return
	}
	c.JSON(http.StatusOK, item)
}
