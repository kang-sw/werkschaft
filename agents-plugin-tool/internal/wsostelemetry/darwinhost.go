package wsostelemetry

import (
	"sync"
	"time"
)

type darwinHostReading struct {
	ticks                                  [4]uint32
	total, pageSize                        uint64
	internal, purgeable, wired, compressed uint32
}
type darwinHostSampler struct {
	mu     sync.Mutex
	read   func() (darwinHostReading, error)
	cpu    cpuDelta
	closed bool
}

func (s *darwinHostSampler) Sample(now time.Time, disk bool) HostSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := HostSample{At: now, Status: StatusUnavailable, Disk: disk}
	if disk {
		p.DiskUnavailableReason = DiskUnsupported
	}
	if s.closed {
		return p
	}
	r, err := s.read()
	if err != nil || r.total == 0 || r.pageSize == 0 {
		return p
	}
	var total, busy uint64
	for i, ticks := range r.ticks {
		total += uint64(ticks)
		if i != 2 {
			busy += uint64(ticks)
		}
	}
	if total == 0 {
		return p
	}
	p.CPUPct = s.cpu.update(now, total, busy)
	// Inconsistent snapshots saturate app memory at zero.
	app := uint64(0)
	if r.internal >= r.purgeable {
		app = uint64(r.internal - r.purgeable)
	}
	pages := app + uint64(r.wired) + uint64(r.compressed)
	// Compare before multiplying to prevent overflow.
	used := r.total
	if pages <= r.total/r.pageSize {
		used = pages * r.pageSize
	}
	p.MemTotalBytes, p.MemUsedBytes = r.total, used
	p.MemPct = float64(used) / float64(r.total) * 100
	p.Status = StatusOK
	return p
}
func (s *darwinHostSampler) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}
