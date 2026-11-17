package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"remotecontrol/internal/systemx"
)

func (a *API) serviceLogsList(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": systemx.ServiceLogList()})
}

func (a *API) serviceLogsGet(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	info, ok := systemx.FindServiceLog(id)
	if !ok {
		bad(c, "未知的日志组件")
		return
	}
	tail := 400
	if n, err := strconv.Atoi(c.DefaultQuery("tail", "400")); err == nil && n >= 50 && n <= 2000 {
		tail = n
	}
	since := systemx.ReadLogMark(a.dataDir, id)
	var content string
	var err error
	switch info.Source {
	case "journal":
		unit := systemx.JournalUnit(id)
		if unit == "" {
			bad(c, "该组件没有 journal 单元")
			return
		}
		content, err = systemx.ReadJournalLog(c.Request.Context(), unit, tail, since)
	case "container":
		content, err = a.docker.Logs(c.Request.Context(), gatewayContainer(), strconv.Itoa(tail), since)
	default:
		bad(c, "不支持的日志来源")
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":      info.ID,
		"label":   info.Label,
		"content": content,
		"since":   since,
	})
}

func (a *API) serviceLogsClear(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	info, ok := systemx.FindServiceLog(id)
	if !ok {
		bad(c, "未知的日志组件")
		return
	}
	if !info.Clearable {
		bad(c, "该日志不支持清理")
		return
	}
	switch info.Source {
	case "journal":
		if err := systemx.WriteLogMark(a.dataDir, id, time.Now()); err != nil {
			fail(c, err)
			return
		}
	case "container":
		if err := systemx.WriteLogMark(a.dataDir, id, time.Now()); err != nil {
			fail(c, err)
			return
		}
	default:
		bad(c, "不支持的日志来源")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func filterLogsSince(raw, since string) string {
	since = strings.TrimSpace(since)
	if since == "" {
		return raw
	}
	cut, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return raw
	}
	lines := strings.Split(raw, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		ts := parseDockerLogTime(line)
		if ts.IsZero() || !ts.Before(cut) {
			kept = append(kept, line)
		}
	}
	if len(kept) == 0 {
		return "（暂无日志）"
	}
	return strings.Join(kept, "\n")
}

func parseDockerLogTime(line string) time.Time {
	line = strings.TrimSpace(line)
	if len(line) < 20 {
		return time.Time{}
	}
	// docker timestamps: 2006-01-02T15:04:05.999999999Z ...
	parts := strings.SplitN(line, " ", 2)
	if len(parts) == 0 {
		return time.Time{}
	}
	raw := parts[0]
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}
