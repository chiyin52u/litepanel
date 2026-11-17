package server

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"remotecontrol/internal/files"

	"github.com/gin-gonic/gin"
)

func (a *API) listFiles(c *gin.Context) {
	listing, err := files.List(c.Query("path"))
	if err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, listing)
}

func (a *API) readFile(c *gin.Context) {
	content, err := files.ReadText(c.Query("path"))
	if err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"path": c.Query("path"), "content": content})
}

func (a *API) writeFile(c *gin.Context) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, files.MaxText+8192)
	if c.ShouldBindJSON(&req) != nil {
		bad(c, "请求格式不正确或内容超过 2MB")
		return
	}
	if err := files.WriteText(req.Path, req.Content); err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) createFile(c *gin.Context) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := files.Create(req.Path, req.Content); err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) makeDir(c *gin.Context) {
	var req struct {
		Path string `json:"path"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := files.Mkdir(req.Path); err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) renameFile(c *gin.Context) {
	var req struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := files.Rename(req.Path, req.Name); err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) compressFile(c *gin.Context) {
	var req struct {
		Path   string `json:"path"`
		Format string `json:"format"`
		Name   string `json:"name"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	src, _, _, err := files.PrepareCompress(req.Path, req.Format, req.Name)
	if err != nil {
		fileErr(c, err)
		return
	}
	title := "压缩 " + filepath.Base(src)
	view, err := a.tasks.Start("compress:"+src, title, "files", func(report func(string)) error {
		report("正在压缩")
		_, err := files.Compress(req.Path, req.Format, req.Name)
		if err != nil {
			return err
		}
		report("压缩完成")
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "已存在") {
			bad(c, err.Error())
			return
		}
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"task": view})
}

func (a *API) extractFile(c *gin.Context) {
	var req struct {
		Path string `json:"path"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	src, _, _, err := files.PrepareExtract(req.Path)
	if err != nil {
		fileErr(c, err)
		return
	}
	title := "解压 " + filepath.Base(src)
	view, err := a.tasks.Start("extract:"+src, title, "files", func(report func(string)) error {
		report("正在解压")
		if err := files.Extract(req.Path); err != nil {
			return err
		}
		report("解压完成")
		return nil
	})
	if err != nil {
		if strings.Contains(err.Error(), "已存在") {
			bad(c, err.Error())
			return
		}
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"task": view})
}

func (a *API) removeFile(c *gin.Context) {
	if err := files.Remove(c.Query("path")); err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) uploadFile(c *gin.Context) {
	header, err := c.FormFile("file")
	if err != nil {
		bad(c, "请选择要上传的文件")
		return
	}
	name := filepath.Base(header.Filename)
	src, err := header.Open()
	if err != nil {
		fileErr(c, err)
		return
	}
	defer src.Close()
	if err := files.SaveUpload(c.PostForm("path"), name, src, c.PostForm("overwrite") == "1"); err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) uploadInit(c *gin.Context) {
	var req struct {
		Path      string `json:"path"`
		Name      string `json:"name"`
		Size      int64  `json:"size"`
		Overwrite bool   `json:"overwrite"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	name := filepath.Base(strings.TrimSpace(req.Name))
	got, err := files.InitChunk(a.dataDir, req.Path, name, req.Size, req.Overwrite)
	if err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, got)
}

func (a *API) uploadChunk(c *gin.Context) {
	id := strings.TrimSpace(c.PostForm("id"))
	index, err := files.ParseChunkIndex(c.PostForm("index"))
	if err != nil {
		fileErr(c, err)
		return
	}
	header, err := c.FormFile("chunk")
	if err != nil {
		bad(c, "请提供分块数据")
		return
	}
	src, err := header.Open()
	if err != nil {
		fileErr(c, err)
		return
	}
	defer src.Close()
	if err := files.WriteChunk(a.dataDir, id, index, src, header.Size); err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "index": index})
}

func (a *API) uploadComplete(c *gin.Context) {
	var req struct {
		ID string `json:"id"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := files.CompleteChunk(a.dataDir, req.ID); err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) uploadAbort(c *gin.Context) {
	var req struct {
		ID string `json:"id"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := files.AbortChunk(a.dataDir, req.ID); err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) downloadTicket(c *gin.Context) {
	var req struct {
		Path string `json:"path"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	path, info, err := files.RegularFile(req.Path)
	if err != nil {
		fileErr(c, err)
		return
	}
	ticket, err := a.auth.SignDownload(path)
	if err != nil {
		fileErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"url":  "/api/files/raw?ticket=" + url.QueryEscape(ticket),
		"name": info.Name(),
		"size": info.Size(),
	})
}

func (a *API) downloadRaw(c *gin.Context) {
	path, err := a.auth.ParseDownload(c.Query("ticket"))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	path, info, err := files.RegularFile(path)
	if err != nil {
		fileErr(c, err)
		return
	}
	if c.Query("inline") == "1" {
		if !files.IsImageName(info.Name()) {
			bad(c, "仅支持预览图片文件")
			return
		}
		c.File(path)
		return
	}
	c.FileAttachment(path, info.Name())
}

func (a *API) downloadFile(c *gin.Context) {
	path, info, err := files.RegularFile(c.Query("path"))
	if err != nil {
		fileErr(c, err)
		return
	}
	c.FileAttachment(path, info.Name())
}

func fileErr(c *gin.Context, err error) {
	var input *files.InputError
	switch {
	case errors.As(err, &input):
		bad(c, err.Error())
	case errors.Is(err, files.ErrExists):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case os.IsNotExist(err):
		c.JSON(http.StatusNotFound, gin.H{"error": "路径不存在"})
	case os.IsPermission(err):
		c.JSON(http.StatusForbidden, gin.H{"error": "没有权限访问该路径"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}
