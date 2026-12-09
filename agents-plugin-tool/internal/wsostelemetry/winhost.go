package wsostelemetry

import (
	"math"
	"sync"
	"time"
)

const (
	pdhRetryInterval    = 60 * time.Second
	pdhDiskReadCounter  = `\PhysicalDisk(_Total)\Disk Read Bytes/sec`
	pdhDiskWriteCounter = `\PhysicalDisk(_Total)\Disk Write Bytes/sec`
)

// winHostOps isolates the Windows OS and PDH syscalls so the sampler's warm-up,
// rate reuse, error teardown, and 60s retry state machine can be tested
// deterministically on every host OS.
type winHostOps struct {
	systemTimes   func() (idle, kernel, user uint64, ok bool)
	memoryStatus  func() (total, avail uint64, ok bool)
	pdhAvailable  func() bool
	pdhOpen       func() (uintptr, bool)
	pdhAddCounter func(query uintptr, path string) (uintptr, bool)
	pdhCollect    func(query uintptr) bool
	pdhFormatted  func(counter uintptr) (float64, bool)
	pdhClose      func(query uintptr)
}

type winHostSampler struct {
	ops                              winHostOps
	mu                               sync.Mutex
	cpu                              cpuDelta
	closed                           bool
	query, readCounter, writeCounter uintptr
	attempted                        bool
	attemptAt                        time.Time
	diskClock                        rateClock
	readBps, writeBps                float64
	diskReason                       string
}

func newWinHostSampler(ops winHostOps) *winHostSampler {
	return &winHostSampler{ops: ops}
}

func (s *winHostSampler) Sample(now time.Time, disk bool) HostSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := HostSample{At: now, Status: StatusUnavailable, Disk: disk}
	if s.closed {
		if disk {
			p.DiskUnavailableReason = DiskOpenFailed
		}
		return p
	}
	cpuOK := false
	if s.ops.systemTimes != nil {
		if idle, kernel, user, ok := s.ops.systemTimes(); ok && kernel >= idle {
			p.CPUPct = s.cpu.update(now, kernel+user, kernel-idle+user)
			cpuOK = true
		}
	}
	if s.ops.memoryStatus != nil {
		if total, avail, ok := s.ops.memoryStatus(); ok && total > 0 && avail <= total {
			p.MemTotalBytes, p.MemUsedBytes = total, total-avail
			p.MemPct = float64(p.MemUsedBytes) / float64(p.MemTotalBytes) * 100
			if cpuOK {
				p.Status = StatusOK
			}
		}
	}
	if disk {
		p.DiskReadBps, p.DiskWriteBps, p.DiskUnavailableReason = s.sampleDisk(now)
	}
	return p
}

func (s *winHostSampler) openDisk(now time.Time) bool {
	if s.attempted && now.Sub(s.attemptAt) < pdhRetryInterval {
		return false
	}
	s.attempted, s.attemptAt = true, now
	if s.ops.pdhAvailable != nil && !s.ops.pdhAvailable() {
		return false
	}
	if s.ops.pdhOpen == nil || s.ops.pdhAddCounter == nil || s.ops.pdhCollect == nil || s.ops.pdhFormatted == nil {
		return false
	}
	query, ok := s.ops.pdhOpen()
	if !ok || query == 0 {
		return false
	}
	s.query = query
	readCounter, ok := s.ops.pdhAddCounter(query, pdhDiskReadCounter)
	if !ok {
		s.closeDisk()
		return false
	}
	s.readCounter = readCounter
	writeCounter, ok := s.ops.pdhAddCounter(query, pdhDiskWriteCounter)
	if !ok {
		s.closeDisk()
		return false
	}
	s.writeCounter = writeCounter
	s.diskClock = rateClock{}
	return true
}

func (s *winHostSampler) closeDisk() {
	if s.query != 0 && s.ops.pdhClose != nil {
		s.ops.pdhClose(s.query)
	}
	s.query, s.readCounter, s.writeCounter = 0, 0, 0
}

func (s *winHostSampler) diskFailed(now time.Time) (float64, float64, string) {
	s.closeDisk()
	s.attempted, s.attemptAt = true, now
	s.readBps, s.writeBps, s.diskReason = 0, 0, DiskOpenFailed
	return 0, 0, DiskOpenFailed
}

func validPDHRate(v float64, ok bool) bool {
	return ok && !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func (s *winHostSampler) sampleDisk(now time.Time) (float64, float64, string) {
	if s.query == 0 && !s.openDisk(now) {
		return 0, 0, DiskOpenFailed
	}
	if !s.diskClock.due(now) {
		return s.readBps, s.writeBps, s.diskReason
	}
	if !s.ops.pdhCollect(s.query) {
		return s.diskFailed(now)
	}
	if !s.diskClock.seeded {
		// Rate counters require two collects; never format the first baseline.
		s.diskClock.seed(now)
		s.readBps, s.writeBps, s.diskReason = 0, 0, DiskWarmingUp
		return 0, 0, DiskWarmingUp
	}
	read, readOK := s.ops.pdhFormatted(s.readCounter)
	write, writeOK := s.ops.pdhFormatted(s.writeCounter)
	if !validPDHRate(read, readOK) || !validPDHRate(write, writeOK) {
		return s.diskFailed(now)
	}
	s.diskClock.seed(now)
	s.readBps, s.writeBps, s.diskReason = read, write, ""
	return read, write, ""
}

func (s *winHostSampler) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.closeDisk()
	return nil
}
