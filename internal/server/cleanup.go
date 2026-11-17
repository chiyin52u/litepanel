package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"remotecontrol/internal/dockerx"
	"remotecontrol/internal/systemx"

	"github.com/gin-gonic/gin"
)

func (a *API) cleanupPreview(c *gin.Context) {
	items := make([]any, 0, 8)
	dockerPlan, err := a.docker.CleanupPreview(c.Request.Context())
	dockerErr := ""
	if err != nil {
		dockerErr = err.Error()
	} else {
		for _, item := range dockerPlan.Items {
			items = append(items, item)
		}
	}
	for _, item := range systemx.SystemCleanupPreview(a.dataDir) {
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "dockerError": dockerErr})
}

func (a *API) cleanupRun(c *gin.Context) {
	var req struct {
		Items []string `json:"items"`
	}
	if c.ShouldBindJSON(&req) != nil {
		bad(c, errBadJSON.Error())
		return
	}
	ids := uniqueNonEmpty(req.Items)
	if len(ids) == 0 {
		bad(c, "请至少选择一项清理内容")
		return
	}
	allowed := map[string]bool{
		"docker-images": true, "docker-containers": true, "docker-volumes": true,
		"docker-networks": true, "docker-buildcache": true,
		"journal": true, "package-cache": true,
		"tmp-files": true, "coredump": true, "old-kernels": true,
		"panel-uploads": true, "panel-backups": true,
	}
	for _, id := range ids {
		if !allowed[id] {
			bad(c, "不支持的清理项："+id)
			return
		}
	}
	dataDir := a.dataDir
	view, err := a.tasks.Start("cleanup:"+strings.Join(ids, ","), "系统清理", "overview", func(report func(string)) error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		var dockerIDs, systemIDs []string
		for _, id := range ids {
			if strings.HasPrefix(id, "docker-") {
				dockerIDs = append(dockerIDs, id)
			} else {
				systemIDs = append(systemIDs, id)
			}
		}
		var total uint64
		if len(dockerIDs) > 0 {
			results, err := a.docker.RunCleanup(ctx, dockerIDs, report)
			if err != nil {
				return err
			}
			for _, r := range results {
				total += r.Reclaimed
				report(cleanupLine(r))
			}
		}
		if len(systemIDs) > 0 {
			results, err := systemx.RunSystemCleanup(ctx, systemIDs, dataDir, report)
			if err != nil {
				return err
			}
			for _, r := range results {
				total += r.Reclaimed
				report(cleanupLine(dockerx.CleanupResult{
					ID: r.ID, Deleted: r.Deleted, Reclaimed: r.Reclaimed, Detail: r.Detail,
				}))
			}
		}
		report("清理完成，约释放 " + formatBytes(total))
		return nil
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

func cleanupLine(r dockerx.CleanupResult) string {
	label := map[string]string{
		"docker-images": "未使用镜像", "docker-containers": "已停止容器",
		"docker-volumes": "未使用数据卷", "docker-networks": "未使用网络",
		"docker-buildcache": "构建缓存", "journal": "系统日志", "package-cache": "软件包缓存",
		"tmp-files": "临时文件", "coredump": "崩溃转储", "old-kernels": "旧内核包",
		"panel-uploads": "面板上传残留", "panel-backups": "过期面板备份",
	}[r.ID]
	if label == "" {
		label = r.ID
	}
	if r.Deleted > 0 {
		return fmt.Sprintf("%s：删除 %d，释放 %s", label, r.Deleted, formatBytes(r.Reclaimed))
	}
	return fmt.Sprintf("%s：释放 %s", label, formatBytes(r.Reclaimed))
}

func uniqueNonEmpty(items []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

func formatBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
