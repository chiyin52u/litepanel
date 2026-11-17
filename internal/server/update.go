package server

import (
	"net/http"

	"remotecontrol/internal/update"

	"github.com/gin-gonic/gin"
)

func (a *API) panelUpdate(c *gin.Context) {
	c.JSON(http.StatusOK, update.Check(c.Request.Context()))
}

func (a *API) panelUpdateApply(c *gin.Context) {
	if err := update.Start(c.Request.Context()); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
