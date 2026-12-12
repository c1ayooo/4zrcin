//go:build linux

package hoststat

import (
	"os"
	"strings"
	"testing"
)

// 复现：CPU 表盘必须来自两次采样的差值，而不是开机以来的均值；内存与磁盘的
// 解析必须拒绝缺字段的输入而不是折成 0（0 会被表盘读成「空闲」）。
// 边界：解析函数只吃 /proc 文本；真实 /proc 与 statfs 由 TestSamplerReadsHost 覆盖。

func TestParseCPUStatUsesIdleAndIowait(t *testing.T) {
	data := "cpu  100 20 30 400 50 5 5 0 0 0\ncpu0 1 2 3 4 5 6 7 8\n"
	got, ok := parseCPUStat(data)
	if !ok {
		t.Fatal("聚合行应可解析")
	}
	// total = 100+20+30+400+50+5+5+0 = 610; idle = 400+50 = 450.
	if got.total != 610 || got.idle != 450 {
		t.Fatalf("total/idle = %d/%d，期望 610/450", got.total, got.idle)
	}
}

func TestParseCPUStatRejectsMissingFields(t *testing.T) {
	if _, ok := parseCPUStat("cpu  1 2\n"); ok {
		t.Fatal("字段不足时不应当成有效样本")
	}
	if _, ok := parseCPUStat("cpu0 1 2 3 4\n"); ok {
		t.Fatal("没有聚合行时不应回退到 cpu0")
	}
}

func TestCPUPercentClampsAndRounds(t *testing.T) {
	cases := []struct {
		total, idle uint64
		want        float64
	}{
		{0, 0, 0},
		{1000, 1000, 0},
		{1000, 0, 100},
		{1000, 905, 9.5},
		{10, 20, 0}, // 读数异常时不得出现负占用
	}
	for _, c := range cases {
		if got := cpuPercent(c.total, c.idle); got != c.want {
			t.Fatalf("cpuPercent(%d,%d) = %v，期望 %v", c.total, c.idle, got, c.want)
		}
	}
}

func TestParseMemInfoPrefersMemAvailable(t *testing.T) {
	data := strings.Join([]string{
		"MemTotal:       16000000 kB",
		"MemFree:         2000000 kB",
		"MemAvailable:    6000000 kB",
		"Buffers:          100000 kB",
		"Cached:          3000000 kB",
	}, "\n")
	total, available, ok := parseMemInfo(data)
	if !ok {
		t.Fatal("应解析成功")
	}
	if total != 16000000*1024 || available != 6000000*1024 {
		t.Fatalf("total/available = %d/%d", total, available)
	}
}

func TestParseMemInfoFallsBackWithoutMemAvailable(t *testing.T) {
	data := "MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 50 kB\nCached: 200 kB\n"
	_, available, ok := parseMemInfo(data)
	if !ok || available != 350*1024 {
		t.Fatalf("fallback available = %d ok=%v，期望 350kB", available, ok)
	}
	if _, _, ok := parseMemInfo("MemFree: 1 kB\n"); ok {
		t.Fatal("缺 MemTotal 时应失败")
	}
}

func TestSamplerReadsHost(t *testing.T) {
	if _, err := os.Stat("/proc/stat"); err != nil {
		t.Skip("没有 /proc，跳过真实采样")
	}
	s := NewSampler(t.TempDir())
	st := s.Sample()
	if !st.Available {
		t.Fatalf("Linux 上应可用：%s", st.Reason)
	}
	if st.CPUPercent < 0 || st.CPUPercent > 100 {
		t.Fatalf("CPU%% 越界：%v", st.CPUPercent)
	}
	if st.MemTotal == 0 || st.MemUsed > st.MemTotal {
		t.Fatalf("内存读数异常：%d/%d", st.MemUsed, st.MemTotal)
	}
	if st.DiskTotal == 0 || st.DiskUsed > st.DiskTotal {
		t.Fatalf("磁盘读数异常：%d/%d", st.DiskUsed, st.DiskTotal)
	}
}
