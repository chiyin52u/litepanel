package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"remotecontrol/internal/auth"

	"github.com/gin-gonic/gin"
)

func (a *API) login(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		bad(c, "请输入用户名和密码")
		return
	}
	ip := c.ClientIP()
	if !a.allowLogin(ip) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "尝试次数过多，请 10 分钟后再试"})
		return
	}
	user, err := a.store.GetUser(req.Username)
	if err != nil || !auth.Check(user.Hash, req.Password) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户名或密码错误"})
		return
	}
	a.clearLogin(ip)
	token, err := a.auth.Sign(user.Username)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "username": user.Username})
}

func (a *API) me(c *gin.Context) {
	mustChange := false
	if _, err := os.Stat(filepath.Join(a.dataDir, "initial-password")); err == nil {
		mustChange = true
	}
	c.JSON(http.StatusOK, gin.H{
		"username":           username(c),
		"mustChangePassword": mustChange,
		"name":               a.panelName(),
	})
}

func (a *API) password(c *gin.Context) {
	var req struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if len(req.New) < 6 {
		bad(c, "新密码至少 6 位")
		return
	}
	name := username(c)
	user, err := a.store.GetUser(name)
	if err != nil || !auth.Check(user.Hash, req.Old) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "原密码不正确"})
		return
	}
	hash, err := auth.Hash(req.New)
	if err != nil {
		fail(c, err)
		return
	}
	if err := a.store.UpdatePassword(name, hash); err != nil {
		fail(c, err)
		return
	}
	_ = os.Remove(filepath.Join(a.dataDir, "initial-password"))
	_ = a.auth.BumpEpoch()
	c.JSON(http.StatusOK, gin.H{"ok": true, "relogin": true})
}
