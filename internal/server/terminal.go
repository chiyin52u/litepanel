package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"remotecontrol/internal/hostterm"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
)

const (
	termMaxSessions = 6
	termIdleTimeout = 30 * time.Minute
	termPingEvery   = 25 * time.Second
)

type termHub struct {
	mu sync.Mutex
	n  int
}

func (h *termHub) acquire() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.n >= termMaxSessions {
		return false
	}
	h.n++
	return true
}

func (h *termHub) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.n > 0 {
		h.n--
	}
}

func (a *API) containerTerminal(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		bad(c, "缺少容器 ID")
		return
	}
	if !a.terms.acquire() {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "终端会话过多，请先关闭其他会话"})
		return
	}
	defer a.terms.release()

	cols, rows := termSize(c)
	session, err := a.docker.AttachShell(c.Request.Context(), id, cols, rows)
	if err != nil {
		fail(c, err)
		return
	}
	conn, err := acceptTerminal(c.Writer, c.Request)
	if err != nil {
		_ = session.Close()
		return
	}
	bridgeTerminal(c.Request.Context(), conn, session, func(cols, rows uint16) error {
		return a.docker.ResizeShell(context.Background(), session.ExecID, uint(cols), uint(rows))
	})
}

func (a *API) hostTerminal(c *gin.Context) {
	if runtime.GOOS != "linux" {
		bad(c, "宿主机终端仅在 Linux 上可用")
		return
	}
	if !a.terms.acquire() {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "终端会话过多，请先关闭其他会话"})
		return
	}
	defer a.terms.release()

	cols, rows := termSize(c)
	session, err := hostterm.Start(c.Request.Context(), uint16(cols), uint16(rows))
	if err != nil {
		fail(c, err)
		return
	}
	conn, err := acceptTerminal(c.Writer, c.Request)
	if err != nil {
		_ = session.Close()
		return
	}
	bridgeTerminal(c.Request.Context(), conn, session, session.Resize)
}

func acceptTerminal(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{"*"},
	})
}

func termSize(c *gin.Context) (cols, rows uint) {
	cols = parseUintDefault(c.Query("cols"), 120)
	rows = parseUintDefault(c.Query("rows"), 40)
	if cols < 20 {
		cols = 20
	}
	if cols > 500 {
		cols = 500
	}
	if rows < 8 {
		rows = 8
	}
	if rows > 200 {
		rows = 200
	}
	return cols, rows
}

func parseUintDefault(raw string, fallback uint) uint {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return fallback
	}
	return uint(n)
}

type termResizeMsg struct {
	Type string `json:"type"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

func bridgeTerminal(parent context.Context, conn *websocket.Conn, rw io.ReadWriteCloser, onResize func(cols, rows uint16) error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer conn.Close(websocket.StatusNormalClosure, "")
	defer rw.Close()

	var mu sync.Mutex
	last := time.Now()
	touch := func() {
		mu.Lock()
		last = time.Now()
		mu.Unlock()
	}

	go func() {
		t := time.NewTicker(termPingEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				mu.Lock()
				idle := time.Since(last)
				mu.Unlock()
				if idle > termIdleTimeout {
					_ = conn.Close(websocket.StatusGoingAway, "空闲超时，已断开")
					cancel()
					return
				}
				pingCtx, pingCancel := context.WithTimeout(ctx, 5*time.Second)
				_ = conn.Ping(pingCtx)
				pingCancel()
			}
		}
	}()

	go func() {
		defer cancel()
		buf := make([]byte, 32*1024)
		for {
			n, err := rw.Read(buf)
			if n > 0 {
				touch()
				wctx, wcancel := context.WithTimeout(ctx, 15*time.Second)
				werr := conn.Write(wctx, websocket.MessageBinary, buf[:n])
				wcancel()
				if werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		touch()
		if typ == websocket.MessageText {
			var msg termResizeMsg
			if json.Unmarshal(data, &msg) == nil && msg.Type == "resize" && onResize != nil {
				_ = onResize(msg.Cols, msg.Rows)
			}
			continue
		}
		if _, err := rw.Write(data); err != nil {
			return
		}
	}
}
