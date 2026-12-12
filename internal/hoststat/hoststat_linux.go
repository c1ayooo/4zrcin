//go:build linux

package hoststat

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Sample reads one point-in-time snapshot. The first call on a Sampler sleeps
// briefly to establish a CPU baseline: /proc/stat only exposes cumulative
// counters, and reporting the since-boot average would label a freshly busy
// machine as idle for hours.
func (s *Sampler) Sample() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := Stats{CPUs: runtime.NumCPU()}

	cur, err := readCPUTimes()
	if err != nil {
		out.Reason = "读取 /proc/stat 失败：" + err.Error()
		return out
	}
	if !s.lastSet {
		s.last = cur
		time.Sleep(120 * time.Millisecond)
		if cur, err = readCPUTimes(); err != nil {
			out.Reason = "读取 /proc/stat 失败：" + err.Error()
			return out
		}
	}
	out.Available = true
	out.CPUPercent = cpuPercent(cur.total-s.last.total, cur.idle-s.last.idle)
	s.last, s.lastSet = cur, true

	if total, available, err := readMem(); err == nil {
		out.MemTotal = total
		if available <= total {
			out.MemUsed = total - available
		} else {
			out.MemUsed = total
		}
	}
	if used, total, err := diskUsage(s.diskPath); err == nil {
		out.DiskUsed, out.DiskTotal = used, total
	}
	out.Load1 = readLoad1()
	out.SampledAt = time.Now().UTC().Format(time.RFC3339)
	return out
}

// readCPUTimes reads the aggregate "cpu " line of /proc/stat.
func readCPUTimes() (cpuTimes, error) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}, err
	}
	t, ok := parseCPUStat(string(raw))
	if !ok {
		return cpuTimes{}, errors.New("没有 cpu 聚合行")
	}
	return t, nil
}

// parseCPUStat parses the aggregate line: cpu user nice system idle iowait irq
// softirq steal [guest guest_nice]. Idle time is idle+iowait; everything else
// counts as busy. Guest fields are excluded from total because Linux already
// accounts them inside user/nice.
func parseCPUStat(data string) (cpuTimes, bool) {
	for _, line := range strings.Split(data, "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return cpuTimes{}, false
		}
		var total, idle uint64
		for i, raw := range fields[1:] {
			n, err := strconv.ParseUint(raw, 10, 64)
			if err != nil {
				return cpuTimes{}, false
			}
			if i >= 8 { // guest / guest_nice are already inside user / nice
				break
			}
			total += n
			if i == 3 || i == 4 {
				idle += n
			}
		}
		return cpuTimes{total: total, idle: idle}, true
	}
	return cpuTimes{}, false
}

// cpuPercent turns a counter delta into a 0-100 utilisation, rounded to one
// decimal so the dial does not flicker on sub-percent noise.
func cpuPercent(dTotal, dIdle uint64) float64 {
	if dTotal == 0 {
		return 0
	}
	if dIdle > dTotal {
		dIdle = dTotal
	}
	p := float64(dTotal-dIdle) / float64(dTotal) * 100
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	return float64(int(p*10+0.5)) / 10
}

// readMem reads MemTotal/MemAvailable (kB) from /proc/meminfo. Kernels before
// 3.14 have no MemAvailable; the free+buffers+cached sum is the documented
// fallback.
func readMem() (total, available uint64, err error) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	total, available, ok := parseMemInfo(string(raw))
	if !ok {
		return 0, 0, errors.New("没有 MemTotal 行")
	}
	return total, available, nil
}

func parseMemInfo(data string) (total, available uint64, ok bool) {
	var free, buffers, cached uint64
	haveTotal, haveAvailable := false, false
	for _, line := range strings.Split(data, "\n") {
		key, rest, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "MemTotal":
			total, haveTotal = kb*1024, true
		case "MemAvailable":
			available, haveAvailable = kb*1024, true
		case "MemFree":
			free = kb * 1024
		case "Buffers":
			buffers = kb * 1024
		case "Cached":
			cached = kb * 1024
		}
	}
	if !haveTotal {
		return 0, 0, false
	}
	if !haveAvailable {
		available = free + buffers + cached
	}
	if available > total {
		available = total
	}
	return total, available, true
}

// diskUsage reports the filesystem holding path. Bavail (not Bfree) is the
// space non-root processes can use, which is the number that matters for the
// instance's data directory.
func diskUsage(path string) (used, total uint64, err error) {
	if strings.TrimSpace(path) == "" {
		return 0, 0, errors.New("未配置数据目录")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, fmt.Errorf("statfs %s: %w", path, err)
	}
	total = st.Blocks * uint64(st.Bsize)
	free := st.Bavail * uint64(st.Bsize)
	if free > total {
		free = total
	}
	return total - free, total, nil
}

func readLoad1() float64 {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return v
}
