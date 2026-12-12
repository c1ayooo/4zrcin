//go:build !linux

package hoststat

import (
	"runtime"
	"time"
)

// Sample on non-Linux hosts reports unavailable rather than zeros: a zero dial
// reads as "0% used", which is a lie on a machine we cannot measure. The local
// executor card still lists the machine and explains why dials are missing.
func (s *Sampler) Sample() Stats {
	return Stats{
		Available: false,
		Reason:    "本机资源采样当前只支持 Linux 控制面",
		CPUs:      runtime.NumCPU(),
		SampledAt: time.Now().UTC().Format(time.RFC3339),
	}
}
