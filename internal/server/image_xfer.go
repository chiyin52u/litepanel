package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/files"

	"github.com/gin-gonic/gin"
)

func (a *API) exportImage(c *gin.Context) {
	var req struct {
		Ref string `json:"ref"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	ref := strings.TrimSpace(req.Ref)
	if ref == "" {
		bad(c, "请选择镜像")
		return
	}
	ticket, err := a.auth.SignImageExport(ref)
	if err != nil {
		fail(c, err)
		return
	}
	name := strings.TrimSpace(req.Ref)
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ReplaceAll(name, ":", "_")
	if name == "" || name == "<none>" {
		name = "image"
	}
	c.JSON(http.StatusOK, gin.H{
		"url":  "/api/images/raw?ticket=" + url.QueryEscape(ticket),
		"name": name + ".tar",
	})
}

func (a *API) exportImageRaw(c *gin.Context) {
	ref, err := a.auth.ParseImageExport(c.Query("ticket"))
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	rc, name, err := a.docker.SaveImage(c.Request.Context(), ref)
	if err != nil {
		fail(c, err)
		return
	}
	defer rc.Close()
	c.Header("Content-Type", "application/x-tar")
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, rc)
}

func (a *API) loadImage(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		bad(c, "请选择镜像 tar 文件")
		return
	}
	if file.Size > files.MaxUpload {
		bad(c, "文件不能超过 10GB")
		return
	}
	name := filepath.Base(file.Filename)
	lower := strings.ToLower(name)
	if !strings.HasSuffix(lower, ".tar") && !strings.HasSuffix(lower, ".tar.gz") && !strings.HasSuffix(lower, ".tgz") {
		bad(c, "请上传 .tar / .tar.gz 镜像包")
		return
	}
	dir := filepath.Join(a.dataDir, "image-xfer")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fail(c, err)
		return
	}
	tmp := filepath.Join(dir, fmt.Sprintf("load-%d-%s", time.Now().UnixNano(), sanitizeUploadName(name)))
	src, err := file.Open()
	if err != nil {
		fail(c, err)
		return
	}
	defer src.Close()
	dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		fail(c, err)
		return
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		_ = os.Remove(tmp)
		fail(c, err)
		return
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(tmp)
		fail(c, err)
		return
	}
	key := "load:" + filepath.Base(tmp)
	view, err := a.tasks.Start(key, "导入镜像 "+name, "images", func(report func(string)) error {
		defer os.Remove(tmp)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		report("正在导入 " + name)
		f, err := os.Open(tmp)
		if err != nil {
			return err
		}
		defer f.Close()
		return a.docker.LoadImage(ctx, f, report)
	})
	if err != nil {
		_ = os.Remove(tmp)
		if strings.Contains(err.Error(), "已存在") {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"task": view})
}

func sanitizeUploadName(name string) string {
	name = filepath.Base(name)
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "image.tar"
	}
	return out
}

func (a *API) tagImage(c *gin.Context) {
	var req struct {
		Source string `json:"source"`
		Target string `json:"target"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if err := a.docker.TagImage(c.Request.Context(), req.Source, req.Target); err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) registryLogin(c *gin.Context) {
	var req struct {
		Registry string `json:"registry"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	auth := dockerx.RegistryAuth{
		Registry: req.Registry,
		Username: req.Username,
		Password: req.Password,
	}
	out, err := a.docker.RegistryLogin(c.Request.Context(), auth)
	if err != nil {
		if isInputErr(err.Error()) {
			bad(c, err.Error())
			return
		}
		fail(c, err)
		return
	}
	a.mu.Lock()
	a.registryAuth[out.Registry] = dockerx.RegistryAuth{
		Registry: out.Registry,
		Username: req.Username,
		Password: req.Password,
	}
	a.mu.Unlock()
	c.JSON(http.StatusOK, gin.H{"ok": true, "registry": out.Registry, "username": out.Username})
}

func (a *API) pushImage(c *gin.Context) {
	var req struct {
		Image    string `json:"image"`
		Source   string `json:"source"`
		Registry string `json:"registry"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	target := strings.TrimSpace(req.Image)
	source := strings.TrimSpace(req.Source)
	if target == "" {
		bad(c, "请填写推送目标镜像名")
		return
	}
	if source != "" && source != target {
		if err := a.docker.TagImage(c.Request.Context(), source, target); err != nil {
			if isInputErr(err.Error()) {
				bad(c, err.Error())
				return
			}
			fail(c, err)
			return
		}
	}
	auth := a.lookupRegistryAuth(req.Registry, target, req.Username, req.Password)
	if auth.Username == "" || auth.Password == "" {
		bad(c, "请先登录镜像仓库，或在推送时填写账号密码")
		return
	}
	ref, err := dockerx.NormalizeImage(target)
	if err != nil {
		bad(c, err.Error())
		return
	}
	view, err := a.tasks.Start("push:"+ref, "推送镜像 "+ref, "images", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		report("正在推送 " + ref)
		return a.docker.Push(ctx, ref, auth, report)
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

func (a *API) lookupRegistryAuth(registry, image, username, password string) dockerx.RegistryAuth {
	username = strings.TrimSpace(username)
	password = strings.TrimSpace(password)
	host := strings.TrimSpace(registry)
	if host == "" {
		host = dockerx.RegistryFromImage(image)
	}
	if username != "" && password != "" {
		return dockerx.RegistryAuth{Registry: host, Username: username, Password: password}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if got, ok := a.registryAuth[host]; ok {
		return got
	}
	// docker hub aliases
	if host == "https://index.docker.io/v1/" {
		for _, key := range []string{"docker.io", "https://index.docker.io/v1/"} {
			if got, ok := a.registryAuth[key]; ok {
				return got
			}
		}
	}
	return dockerx.RegistryAuth{Registry: host}
}
