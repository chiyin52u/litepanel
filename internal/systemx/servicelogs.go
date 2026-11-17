package systemx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type ServiceLogInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Source      string `json:"source"` // journal | container
	Clearable   bool   `json:"clearable"`
}

type ServiceLogView struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Content string `json:"content"`
	Since   string `json:"since,omitempty"`
}

var serviceLogCatalog = []ServiceLogInfo{
	{ID: "litepanel", Label: "LitePanel", Description: "面板服务 journal 日志", Source: "journal", Clearable: true},
	{ID: "docker", Label: "Docker", Description: "Docker 引擎 journal 日志", Source: "journal", Clearable: true},
	{ID: "openresty", Label: "OpenResty", Description: "网关容器标准输出日志", Source: "container", Clearable: true},
}

func ServiceLogList() []ServiceLogInfo {
	out := make([]ServiceLogInfo, len(serviceLogCatalog))
	copy(out, serviceLogCatalog)
	return out
}

func FindServiceLog(id string) (ServiceLogInfo, bool) {
	id = strings.TrimSpace(id)
	for _, item := range serviceLogCatalog {
		if item.ID == id {
			return item, true
		}
	}
	return ServiceLogInfo{}, false
}

func ReadJournalLog(ctx context.Context, unit string, lines int, since string) (string, error) {
	if runtime.GOOS == "windows" {
		return "", errors.New("Windows 上不支持 journal 日志")
	}
	if _, err := exec.LookPath("journalctl"); err != nil {
		return "", errors.New("本机没有 journalctl")
	}
	unit = strings.TrimSpace(unit)
	if unit == "" || strings.ContainsAny(unit, " \t\r\n;/\\") {
		return "", errors.New("服务名不合法")
	}
	if lines < 50 {
		lines = 50
	}
	if lines > 2000 {
		lines = 2000
	}
	args := []string{"-u", unit, "-n", strconv.Itoa(lines), "--no-pager", "-o", "short-iso"}
	if since = strings.TrimSpace(since); since != "" {
		args = append(args, "--since", since)
	}
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil && text == "" {
		return "", fmt.Errorf("读取日志失败：%v", err)
	}
	if text == "" {
		text = "（暂无日志）"
	}
	return text, nil
}

func LogMarkPath(dataDir, id string) string {
	return filepath.Join(dataDir, "logmarks", id+".since")
}

func ReadLogMark(dataDir, id string) string {
	raw, err := os.ReadFile(LogMarkPath(dataDir, id))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func WriteLogMark(dataDir, id string, when time.Time) error {
	if err := os.MkdirAll(filepath.Join(dataDir, "logmarks"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(LogMarkPath(dataDir, id), []byte(when.UTC().Format(time.RFC3339)+"\n"), 0o644)
}

func ClearLogMark(dataDir, id string) error {
	err := os.Remove(LogMarkPath(dataDir, id))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func JournalUnit(id string) string {
	switch id {
	case "litepanel":
		if u := strings.TrimSpace(os.Getenv("PANEL_JOURNAL_UNIT")); u != "" {
			return u
		}
		return "litepanel"
	case "docker":
		return "docker"
	default:
		return ""
	}
}
