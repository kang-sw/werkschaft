package wsostelemetry

import "time"

// SelfDeltas turns cumulative readings into rates. Not synchronized.
type SelfDeltas struct {
	at                   time.Time
	initialized, osValid bool
	os                   SelfReading
	c                    SelfCounters
	allocTotal           uint64
}

func (d *SelfDeltas) Reset() { *d = SelfDeltas{} }
func selfDelta(a, b uint64) uint64 {
	if a < b {
		return 0
	}
	return a - b
}

// Next returns false when establishing a baseline.
func (d *SelfDeltas) Next(now time.Time, os SelfReading, osOK bool, c SelfCounters, rt SelfRuntime) (s SelfSample, ok bool) {
	wall := now.Sub(d.at)
	defer func() {
		d.at, d.initialized, d.osValid, d.os, d.c, d.allocTotal = now, true, osOK, os, c, rt.AllocBytesTotal
	}()
	if !d.initialized || wall <= 0 {
		return s, false
	}
	s = SelfSample{TS: now.UnixMilli(), HeapAllocBytes: rt.HeapAllocBytes, Goroutines: rt.Goroutines}
	sec := wall.Seconds()
	s.WSFileIOOpsS = float64(selfDelta(c.FileIOTotal, d.c.FileIOTotal)) / sec
	s.AuditRetentionPasses = selfDelta(c.AuditRetentionPasses, d.c.AuditRetentionPasses)
	s.AuditRingReloads = selfDelta(c.AuditRingReloads, d.c.AuditRingReloads)
	// A zero total is an unsupported or missing reading, not a counter value.
	if d.allocTotal != 0 && rt.AllocBytesTotal != 0 {
		s.AllocBytesDelta = selfDelta(rt.AllocBytesTotal, d.allocTotal)
	}
	if osOK {
		s.RSSBytes = os.RSSBytes
		s.PhysFootprintBytes = os.PhysFootprintBytes
		if d.osValid {
			if os.CPU >= d.os.CPU {
				s.CPUPct = float64(os.CPU-d.os.CPU) / float64(wall) * 100
			}
			s.IOReadOpsS = float64(selfDelta(os.ReadOps, d.os.ReadOps)) / sec
			s.IOWriteOpsS = float64(selfDelta(os.WriteOps, d.os.WriteOps)) / sec
			s.IOOtherOpsS = float64(selfDelta(os.OtherOps, d.os.OtherOps)) / sec
			s.IOReadBytesS = float64(selfDelta(os.ReadBytes, d.os.ReadBytes)) / sec
			s.IOWriteBytesS = float64(selfDelta(os.WriteBytes, d.os.WriteBytes)) / sec
			s.IOOtherBytesS = float64(selfDelta(os.OtherBytes, d.os.OtherBytes)) / sec
		}
	}
	return s, true
}
