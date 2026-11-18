package server

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

const (
	settingPanelName = "panel_name"
	defaultPanelName = "LitePanel"
	maxPanelNameLen  = 32
)

func (a *API) panelName() string {
	name, err := a.store.GetSetting(settingPanelName)
	if err != nil {
		return defaultPanelName
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return defaultPanelName
	}
	return name
}

func normalizePanelName(name string) (string, string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "请输入面板名称"
	}
	if strings.ContainsAny(name, "\r\n\t") || strings.IndexFunc(name, func(r rune) bool {
		return r < 32
	}) >= 0 {
		return "", "面板名称不能包含控制字符"
	}
	if utf8.RuneCountInString(name) > maxPanelNameLen {
		return "", "面板名称最多 32 个字符"
	}
	return name, ""
}

func (a *API) getSettings(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"name": a.panelName()})
}

func (a *API) saveSettings(c *gin.Context) {
	var req struct {
		Name *string `json:"name"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	if req.Name == nil {
		bad(c, "缺少 name")
		return
	}
	name, msg := normalizePanelName(*req.Name)
	if msg != "" {
		bad(c, msg)
		return
	}
	if err := a.store.SetSetting(settingPanelName, name); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "name": name})
}
