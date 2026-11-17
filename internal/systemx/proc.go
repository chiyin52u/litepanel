package systemx

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

// Proc 是一条只读的进程记录。命令行已经去掉密码参数。
type Proc struct {
	PID     int32   `json:"pid"`
	PPID    int32   `json:"ppid"`
	User    string  `json:"user"`
	Name    string  `json:"name"`
	CPU     float64 `json:"cpu"`
	Mem     float64 `json:"mem"`
	RSS     uint64  `json:"rss"`
	Status  string  `json:"status"`
	Cmdline string  `json:"cmdline"`
	Running uint64  `json:"running"`
	Kernel  bool    `json:"kernel"`
}

// Listen 是一个 TCP 监听端口。
type Listen struct {
	Addr  string `json:"addr"`
	Port  uint32 `json:"port"`
	PID   int32  `json:"pid"`
	Name  string `json:"name"`
	Proto string `json:"proto"`
}

type cpuMark struct {
	total float64
	at    time.Time
}

var (
	procMu  sync.Mutex
	procCPU = map[int32]cpuMark{}
)

// ProcessSnapshot 读取全部进程和 TCP 监听。第一次调用会等待约 200ms，用来算出 CPU。
func ProcessSnapshot(ctx context.Context) ([]Proc, []Listen, error) {
	items, fresh, err := collectProcs(ctx)
	if err != nil {
		return nil, nil, err
	}
	if fresh > 0 && fresh*2 >= len(items) {
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil, ctx.Err()
		case <-timer.C:
		}
		items, _, err = collectProcs(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CPU == items[j].CPU {
			return items[i].RSS > items[j].RSS
		}
		return items[i].CPU > items[j].CPU
	})
	return items, listenPorts(ctx, items), nil
}

type cpuSample struct {
	proc  *process.Process
	total float64
	ok    bool
}

func collectProcs(ctx context.Context) ([]Proc, int, error) {
	list, err := process.ProcessesWithContext(ctx)
	if err != nil {
		return nil, 0, err
	}
	samples := make([]cpuSample, 0, len(list))
	for _, proc := range list {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		sample := cpuSample{proc: proc}
		if times, err := proc.TimesWithContext(ctx); err == nil && times != nil {
			sample.total = times.Total()
			sample.ok = true
		}
		samples = append(samples, sample)
	}
	now := time.Now()
	cpus := make([]float64, len(samples))
	fresh := 0
	procMu.Lock()
	for i, sample := range samples {
		prev, seen := procCPU[sample.proc.Pid]
		if !seen {
			fresh++
		} else if sample.ok {
			cpus[i] = cpuShare(prev.total, sample.total, now.Sub(prev.at))
		}
		if sample.ok {
			procCPU[sample.proc.Pid] = cpuMark{total: sample.total, at: now}
		}
	}
	if len(procCPU) > len(samples)*2+32 {
		keep := make(map[int32]cpuMark, len(samples))
		for _, sample := range samples {
			if mark, ok := procCPU[sample.proc.Pid]; ok {
				keep[sample.proc.Pid] = mark
			}
		}
		procCPU = keep
	}
	procMu.Unlock()

	items := make([]Proc, 0, len(samples))
	for i, sample := range samples {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		items = append(items, fillProc(ctx, sample.proc, cpus[i], now))
	}
	return items, fresh, nil
}

func fillProc(ctx context.Context, proc *process.Process, cpu float64, now time.Time) Proc {
	item := Proc{PID: proc.Pid, User: "—", Name: "—", CPU: cpu}
	if name, err := proc.NameWithContext(ctx); err == nil && name != "" {
		item.Name = name
	}
	if user, err := proc.UsernameWithContext(ctx); err == nil && user != "" {
		item.User = user
	} else if uids, err := proc.UidsWithContext(ctx); err == nil && len(uids) > 0 {
		item.User = strconv.FormatInt(int64(uids[0]), 10)
	}
	if ppid, err := proc.PpidWithContext(ctx); err == nil {
		item.PPID = ppid
	}
	if pct, err := proc.MemoryPercentWithContext(ctx); err == nil {
		item.Mem = float64(pct)
	}
	if info, err := proc.MemoryInfoWithContext(ctx); err == nil && info != nil {
		item.RSS = info.RSS
	}
	if status, err := proc.StatusWithContext(ctx); err == nil {
		item.Status = statusText(status)
	}
	if item.Status == "" {
		item.Status = "—"
	}
	if line, err := proc.CmdlineWithContext(ctx); err == nil {
		item.Cmdline = clip(redactCmdline(line), 400)
	}
	item.Kernel = strings.TrimSpace(item.Cmdline) == ""
	if created, err := proc.CreateTimeWithContext(ctx); err == nil && created > 0 {
		sec := now.UnixMilli() - created
		if sec > 0 {
			item.Running = uint64(sec / 1000)
		}
	}
	return item
}

func listenPorts(ctx context.Context, items []Proc) []Listen {
	names := make(map[int32]string, len(items))
	for _, item := range items {
		names[item.PID] = item.Name
	}
	conns, err := net.ConnectionsWithContext(ctx, "tcp")
	if err != nil {
		return []Listen{}
	}
	seen := map[string]bool{}
	out := make([]Listen, 0)
	for _, conn := range conns {
		if conn.Status != "LISTEN" {
			continue
		}
		key := conn.Laddr.IP + ":" + itoa(conn.Laddr.Port) + ":" + itoa(uint32(conn.Pid))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, Listen{
			Addr:  conn.Laddr.IP,
			Port:  conn.Laddr.Port,
			PID:   conn.Pid,
			Name:  names[conn.Pid],
			Proto: "tcp",
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port == out[j].Port {
			return out[i].PID < out[j].PID
		}
		return out[i].Port < out[j].Port
	})
	return out
}

func cpuShare(prev, cur float64, dt time.Duration) float64 {
	if dt <= 0 || cur < prev {
		return 0
	}
	return (cur - prev) / dt.Seconds() * 100
}

func statusText(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	switch strings.ToLower(parts[0]) {
	case "r", "running":
		return "运行"
	case "s", "sleep", "sleeping":
		return "睡眠"
	case "d", "disk-sleep":
		return "不可中断"
	case "z", "zombie":
		return "僵尸"
	case "t", "stop", "stopped", "tracing":
		return "停止"
	case "i", "idle":
		return "空闲"
	default:
		return parts[0]
	}
}

func redactCmdline(line string) string {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	out := make([]string, 0, len(fields))
	for i := 0; i < len(fields); i++ {
		field := fields[i]
		if redacted, ok := redactToken(field); ok {
			out = append(out, redacted)
			continue
		}
		if secretFlag(flagBare(field)) {
			out = append(out, field)
			if i+1 < len(fields) && !strings.HasPrefix(fields[i+1], "-") {
				out = append(out, "***")
				i++
			}
			continue
		}
		out = append(out, field)
	}
	return strings.Join(out, " ")
}

func redactToken(field string) (string, bool) {
	low := strings.ToLower(field)
	for _, key := range []string{"requirepass=", "password=", "passwd=", "pwd="} {
		if idx := strings.Index(low, key); idx >= 0 {
			return field[:idx+len(key)] + "***", true
		}
	}
	return "", false
}

func flagBare(field string) string {
	name := strings.TrimLeft(strings.ToLower(field), "-")
	if strings.Contains(name, "=") {
		return ""
	}
	return name
}

func secretFlag(name string) bool {
	switch name {
	case "requirepass", "masterauth", "password", "passwd":
		return true
	default:
		return false
	}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func itoa(n uint32) string {
	if n == 0 {
		return "0"
	}
	var buf [10]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
