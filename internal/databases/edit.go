package databases

import (
	"fmt"
	"strings"
)

const (
	PublishAll   = "all"
	PublishLocal = "local"
	PublishOff   = "off"
)

type EditRequest struct {
	Version         string `json:"version"`
	Port            int    `json:"port"`
	PublishMode     string `json:"publishMode"`
	Password        string `json:"password"`
	Restart         string `json:"restart"`
	MemoryMB        int64  `json:"memoryMB"`
	CPUMillis       int64  `json:"cpuMillis"`
	Start           *bool  `json:"start"`
	Timezone        string `json:"timezone"`
	MaxConnections  int    `json:"maxConnections"`
	Charset         string `json:"charset"`
	Maxmemory       string `json:"maxmemory"`
	MaxmemoryPolicy string `json:"maxmemoryPolicy"`
	Appendonly      *bool  `json:"appendonly"`
}

func (r *EditRequest) Normalize() {
	r.Version = strings.TrimSpace(r.Version)
	r.Password = strings.TrimSpace(r.Password)
	r.Restart = strings.TrimSpace(r.Restart)
	r.PublishMode = strings.ToLower(strings.TrimSpace(r.PublishMode))
	r.Timezone = strings.TrimSpace(r.Timezone)
	r.Charset = strings.ToLower(strings.TrimSpace(r.Charset))
	r.Maxmemory = strings.ToLower(strings.TrimSpace(r.Maxmemory))
	r.MaxmemoryPolicy = strings.ToLower(strings.TrimSpace(r.MaxmemoryPolicy))
	if r.PublishMode == "" {
		r.PublishMode = PublishAll
	}
	if r.Restart == "" {
		r.Restart = "unless-stopped"
	}
	if r.Charset == "utf8mb4" || r.Charset == "" {
		// keep empty as default utf8mb4 when applied for mysql
	}
}

func (r EditRequest) Validate(engine Engine) error {
	r.Normalize()
	switch r.PublishMode {
	case PublishAll, PublishLocal, PublishOff:
	default:
		return fmt.Errorf("本机端口发布方式不合法")
	}
	switch r.Restart {
	case "no", "always", "on-failure", "unless-stopped":
	default:
		return fmt.Errorf("重启策略不合法")
	}
	if r.MemoryMB < 0 || r.MemoryMB > 1024*1024 {
		return fmt.Errorf("内存限制不合法")
	}
	if r.CPUMillis < 0 || r.CPUMillis > 256000 {
		return fmt.Errorf("CPU 限制不合法")
	}
	if r.PublishMode != PublishOff {
		if r.Port < 1 || r.Port > 65535 {
			return fmt.Errorf("端口不合法")
		}
		switch r.Port {
		case 22, 80, 443, 8080:
			return fmt.Errorf("端口不能使用 22、80、443 或 8080")
		}
	}
	if r.Password != "" {
		if err := checkPassword(r.Password); err != nil {
			return err
		}
	}
	if r.Timezone != "" {
		if len(r.Timezone) > 64 || strings.ContainsAny(r.Timezone, " \t\r\n\"'`") {
			return fmt.Errorf("时区不合法")
		}
	}
	if r.MaxConnections < 0 || r.MaxConnections > 100000 {
		return fmt.Errorf("最大连接数不合法")
	}
	switch engine.ID {
	case "mysql", "mariadb":
		if r.Charset != "" && r.Charset != "utf8mb4" && r.Charset != "utf8" {
			return fmt.Errorf("字符集只支持 utf8mb4 或 utf8")
		}
	case "redis":
		if r.Maxmemory != "" && !validRedisSize(r.Maxmemory) {
			return fmt.Errorf("Redis 内存上限格式应为数字加 b、k、m 或 g，例如 256mb")
		}
		if r.MaxmemoryPolicy != "" {
			switch r.MaxmemoryPolicy {
			case "noeviction", "allkeys-lru", "volatile-lru", "allkeys-random", "volatile-random", "volatile-ttl", "allkeys-lfu", "volatile-lfu":
			default:
				return fmt.Errorf("Redis 淘汰策略不支持")
			}
		}
	case "postgres":
		// charset not used
	}
	return nil
}

func validRedisSize(v string) bool {
	if v == "" {
		return false
	}
	i := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
	}
	if i == 0 || i > 8 {
		return false
	}
	if v[0] == '0' {
		return false
	}
	switch v[i:] {
	case "b", "k", "kb", "m", "mb", "g", "gb":
		return true
	default:
		return false
	}
}

func CollationFor(charset string) string {
	switch charset {
	case "utf8":
		return "utf8_general_ci"
	default:
		return "utf8mb4_unicode_ci"
	}
}

func DefaultCharset(charset string) string {
	if charset == "utf8" {
		return "utf8"
	}
	return "utf8mb4"
}
