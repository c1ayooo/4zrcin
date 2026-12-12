// Package hoststat samples the machine that runs the control plane: CPU, memory,
// disk and load. It backs the built-in `local` executor's resource dials.
//
// Why a separate package: the executor fleet ledger describes *remote* machines
// the operator onboards, while these numbers can only come from the local host.
// Keeping the sampling here means the API never fabricates a remote reading and
// the ledger never grows a field that is meaningless for remote rows.
//
// Platform note: sampling is implemented for Linux (/proc + statfs). On other
// platforms Sample reports Available=false with a reason instead of zeros that
// would read as "idle machine". This mirrors run.sh's supported deployment
// surface; a Windows control plane shows the local executor without dials.
package hoststat

import "sync"

// Stats is the wire shape consumed by the console's local executor card. Byte
// counts are raw bytes; the frontend formats them. A zero CPUPercent with
// Available=true is a real reading, so callers must branch on Available, never
// on zeros.
type Stats struct {
	Available  bool    `json:"available"`
	Reason     string  `json:"reason,omitempty"`
	CPUPercent float64 `json:"cpu_percent"`
	CPUs       int     `json:"cpus"`
	Load1      float64 `json:"load1"`
	MemUsed    uint64  `json:"mem_used"`
	MemTotal   uint64  `json:"mem_total"`
	DiskUsed   uint64  `json:"disk_used"`
	DiskTotal  uint64  `json:"disk_total"`
	SampledAt  string  `json:"sampled_at"`
}

// cpuTimes is a point sample of the aggregate CPU counters.
type cpuTimes struct {
	total uint64
	idle  uint64
}

// Sampler keeps one previous CPU sample so each poll reports the utilisation of
// the interval that just elapsed, not the average since boot (which hides a
// busy minute behind hours of idle time). The mutex serialises polls: two
// concurrent page loads share one baseline instead of corrupting the delta.
type Sampler struct {
	diskPath string

	mu      sync.Mutex
	last    cpuTimes
	lastSet bool
}

// NewSampler builds a sampler for the given disk. diskPath is the instance data
// directory (the volume whose capacity matters to the operator); an empty path
// disables the disk reading only.
func NewSampler(diskPath string) *Sampler { return &Sampler{diskPath: diskPath} }
