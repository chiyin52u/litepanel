package systemx

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/net"
)

type ratePoint struct {
	at              time.Time
	recv, sent      uint64
	read, write     uint64
	inRecv, inSent  float64
	inRead, inWrite float64
	ready           bool
}

var (
	rateMu   sync.Mutex
	ratePrev ratePoint
)

func takeRates(recv, sent, read, write uint64) (float64, float64, float64, float64, bool) {
	rateMu.Lock()
	defer rateMu.Unlock()
	now := time.Now()
	prev := ratePrev
	if prev.at.IsZero() {
		ratePrev = ratePoint{at: now, recv: recv, sent: sent, read: read, write: write}
		return 0, 0, 0, 0, false
	}
	dt := now.Sub(prev.at)
	if dt < 200*time.Millisecond {
		return prev.inRecv, prev.inSent, prev.inRead, prev.inWrite, prev.ready
	}
	inRecv := bytesPerSec(recv, prev.recv, dt)
	inSent := bytesPerSec(sent, prev.sent, dt)
	inRead := bytesPerSec(read, prev.read, dt)
	inWrite := bytesPerSec(write, prev.write, dt)
	ratePrev = ratePoint{
		at: now, recv: recv, sent: sent, read: read, write: write,
		inRecv: inRecv, inSent: inSent, inRead: inRead, inWrite: inWrite, ready: true,
	}
	return inRecv, inSent, inRead, inWrite, true
}

func bytesPerSec(cur, prev uint64, dt time.Duration) float64 {
	if dt <= 0 || cur < prev {
		return 0
	}
	return float64(cur-prev) / dt.Seconds()
}

func netBytes() (uint64, uint64) {
	stats, err := net.IOCounters(true)
	if err != nil || len(stats) == 0 {
		return 0, 0
	}
	var recv, sent uint64
	used := false
	for _, st := range stats {
		if skipNIC(st.Name) {
			continue
		}
		recv += st.BytesRecv
		sent += st.BytesSent
		used = true
	}
	if used {
		return recv, sent
	}
	for _, st := range stats {
		recv += st.BytesRecv
		sent += st.BytesSent
	}
	return recv, sent
}

func diskBytes() (uint64, uint64) {
	stats, err := disk.IOCounters()
	if err != nil {
		return 0, 0
	}
	var read, write uint64
	for name, st := range stats {
		if skipDisk(name) {
			continue
		}
		read += st.ReadBytes
		write += st.WriteBytes
	}
	return read, write
}

func skipNIC(name string) bool {
	switch {
	case name == "lo", name == "docker0":
		return true
	case strings.HasPrefix(name, "veth"), strings.HasPrefix(name, "br-"), strings.HasPrefix(name, "virbr"):
		return true
	default:
		return false
	}
}

func skipDisk(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, "loop") || strings.HasPrefix(n, "ram") || strings.HasPrefix(n, "fd") || strings.HasPrefix(n, "sr")
}

func listMounts() []Mount {
	parts, err := disk.Partitions(false)
	if err != nil {
		return []Mount{}
	}
	seen := map[string]bool{}
	out := make([]Mount, 0, len(parts))
	for _, part := range parts {
		if skipFS[part.Fstype] || skipMount(part.Mountpoint) || seen[part.Mountpoint] {
			continue
		}
		usage, err := disk.Usage(part.Mountpoint)
		if err != nil || usage == nil || usage.Total == 0 {
			continue
		}
		seen[part.Mountpoint] = true
		out = append(out, Mount{
			Path:    part.Mountpoint,
			FS:      part.Fstype,
			Total:   usage.Total,
			Used:    usage.Used,
			Percent: usage.UsedPercent,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

var skipFS = map[string]bool{
	"tmpfs": true, "devtmpfs": true, "overlay": true, "squashfs": true,
	"proc": true, "sysfs": true, "cgroup": true, "cgroup2": true,
	"devpts": true, "securityfs": true, "pstore": true, "bpf": true,
	"tracefs": true, "autofs": true, "mqueue": true, "hugetlbfs": true,
	"configfs": true, "debugfs": true, "fusectl": true, "ramfs": true,
	"nsfs": true, "rpc_pipefs": true, "binfmt_misc": true,
}

func skipMount(path string) bool {
	p := strings.ToLower(path)
	for _, prefix := range []string{"/proc", "/sys", "/dev", "/run", "/snap", "/var/lib/docker", "/var/lib/containerd"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}
