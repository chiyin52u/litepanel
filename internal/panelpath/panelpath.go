// Package panelpath 固定面板在 Linux 上的安装布局。
// 发行包、开发机推送、手工安装、在线自更新都必须使用同一套路径，禁止各写一套。
package panelpath

const (
	// Binary 面板程序路径（systemd ExecStart）。
	Binary = "/usr/local/bin/litepanel"
	// DataDir 面板数据目录（PANEL_DATA）：账号库、jwt、compose、备份等。
	DataDir = "/var/lib/litepanel"
	// EnvFile systemd EnvironmentFile。
	EnvFile = "/etc/litepanel.env"
	// Service systemd 单元名（不含 .service）。
	Service = "litepanel"
	// DefaultAddr 新装默认监听地址。
	DefaultAddr = ":5612"
	// DefaultPort 新装默认端口。
	DefaultPort = 5612
)
