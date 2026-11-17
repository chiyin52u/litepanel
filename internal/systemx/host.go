package systemx

import (
	"runtime"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
)

type Host struct {
	Hostname    string  `json:"hostname"`
	OS          string  `json:"os"`
	Platform    string  `json:"platform"`
	Kernel      string  `json:"kernel"`
	Uptime      uint64  `json:"uptime"`
	Time        string  `json:"time"`
	Timezone    string  `json:"timezone"`
	CPUPercent  float64 `json:"cpuPercent"`
	CPUCores    int     `json:"cpuCores"`
	MemTotal    uint64  `json:"memTotal"`
	MemUsed     uint64  `json:"memUsed"`
	MemPercent  float64 `json:"memPercent"`
	DiskPath    string  `json:"diskPath"`
	DiskTotal   uint64  `json:"diskTotal"`
	DiskUsed    uint64  `json:"diskUsed"`
	DiskPercent float64 `json:"diskPercent"`
	Load1       float64 `json:"load1"`
	Load5       float64 `json:"load5"`
	Load15      float64 `json:"load15"`
	SwapTotal   uint64  `json:"swapTotal"`
	SwapUsed    uint64  `json:"swapUsed"`
	SwapPercent float64 `json:"swapPercent"`
	Mounts      []Mount `json:"mounts"`
	NetRecv     float64 `json:"netRecv"`
	NetSent     float64 `json:"netSent"`
	DiskRead    float64 `json:"diskRead"`
	DiskWrite   float64 `json:"diskWrite"`
	RatesReady  bool    `json:"ratesReady"`
	ProcCount   int     `json:"procCount"`
}

// Mount 是一块实际文件系统的用量。
type Mount struct {
	Path    string  `json:"path"`
	FS      string  `json:"fs"`
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Percent float64 `json:"percent"`
}

func Snapshot() Host {
	h := Host{OS: runtime.GOOS, DiskPath: diskRoot()}
	h.Time, h.Timezone = NowClock()
	if info, err := host.Info(); err == nil && info != nil {
		h.Hostname = info.Hostname
		h.Platform = info.Platform + " " + info.PlatformVersion
		h.Kernel = info.KernelVersion
		h.Uptime = info.Uptime
		if info.OS != "" {
			h.OS = info.OS
		}
	}
	if cores, err := cpu.Counts(true); err == nil {
		h.CPUCores = cores
	}
	if pct, err := cpu.Percent(200*time.Millisecond, false); err == nil && len(pct) > 0 {
		h.CPUPercent = pct[0]
	}
	if vm, err := mem.VirtualMemory(); err == nil && vm != nil {
		h.MemTotal = vm.Total
		h.MemUsed = vm.Used
		h.MemPercent = vm.UsedPercent
	}
	if usage, err := disk.Usage(h.DiskPath); err == nil && usage != nil {
		h.DiskTotal = usage.Total
		h.DiskUsed = usage.Used
		h.DiskPercent = usage.UsedPercent
	}
	if avg, err := load.Avg(); err == nil && avg != nil {
		h.Load1 = avg.Load1
		h.Load5 = avg.Load5
		h.Load15 = avg.Load15
	}
	if sw, err := mem.SwapMemory(); err == nil && sw != nil {
		h.SwapTotal = sw.Total
		h.SwapUsed = sw.Used
		h.SwapPercent = sw.UsedPercent
	}
	h.Mounts = listMounts()
	h.ProcCount = countProcs()
	recv, sent := netBytes()
	read, write := diskBytes()
	h.NetRecv, h.NetSent, h.DiskRead, h.DiskWrite, h.RatesReady = takeRates(recv, sent, read, write)
	return h
}

func diskRoot() string {
	if runtime.GOOS == "windows" {
		return `C:\`
	}
	return "/"
}

func countProcs() int {
	pids, err := process.Pids()
	if err != nil {
		return 0
	}
	return len(pids)
}
