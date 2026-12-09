package wsostelemetry

import (
	"math"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	hostKernel           = windows.NewLazySystemDLL("kernel32.dll")
	getSystemTimes       = hostKernel.NewProc("GetSystemTimes")
	globalMemoryStatusEx = hostKernel.NewProc("GlobalMemoryStatusEx")
	hostPDH              = windows.NewLazySystemDLL("pdh.dll")
	pdhOpenQuery         = hostPDH.NewProc("PdhOpenQueryW")
	pdhAddCounter        = hostPDH.NewProc("PdhAddEnglishCounterW")
	pdhCollect           = hostPDH.NewProc("PdhCollectQueryData")
	pdhFormatted         = hostPDH.NewProc("PdhGetFormattedCounterValue")
	pdhCloseQuery        = hostPDH.NewProc("PdhCloseQuery")
)

const pdhFmtDouble = 0x00000200

type memoryStatus struct {
	Length, MemoryLoad                                 uint32
	TotalPhys, AvailPhys, TotalPageFile, AvailPageFile uint64
	TotalVirtual, AvailVirtual, AvailExtendedVirtual   uint64
}

type hostSampler struct {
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

func NewHostSampler() Sampler { return &hostSampler{} }

func filetimeTicks(f windows.Filetime) uint64 {
	return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime)
}

func (s *hostSampler) Sample(now time.Time, disk bool) HostSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := HostSample{At: now, Status: StatusUnavailable, Disk: disk}
	if s.closed {
		if disk {
			p.DiskUnavailableReason = DiskOpenFailed
		}
		return p
	}
	var idle, kernel, user windows.Filetime
	okCPU, _, _ := getSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if okCPU != 0 {
		k, u, i := filetimeTicks(kernel), filetimeTicks(user), filetimeTicks(idle)
		if k >= i {
			p.CPUPct = s.cpu.update(now, k+u, k-i+u)
		} else {
			okCPU = 0
		}
	}
	mem := memoryStatus{Length: uint32(unsafe.Sizeof(memoryStatus{}))}
	okMem, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&mem)))
	if okMem != 0 && mem.TotalPhys > 0 && mem.AvailPhys <= mem.TotalPhys {
		p.MemTotalBytes, p.MemUsedBytes = mem.TotalPhys, mem.TotalPhys-mem.AvailPhys
		p.MemPct = float64(p.MemUsedBytes) / float64(p.MemTotalBytes) * 100
		if okCPU != 0 {
			p.Status = StatusOK
		}
	}
	if disk {
		p.DiskReadBps, p.DiskWriteBps, p.DiskUnavailableReason = s.sampleDisk(now)
	}
	return p
}

func (s *hostSampler) openDisk(now time.Time) bool {
	if s.attempted && now.Sub(s.attemptAt) < 60*time.Second {
		return false
	}
	s.attempted, s.attemptAt = true, now
	for _, proc := range []*windows.LazyProc{pdhOpenQuery, pdhAddCounter, pdhCollect, pdhFormatted, pdhCloseQuery} {
		if proc.Find() != nil {
			return false
		}
	}
	status, _, _ := pdhOpenQuery.Call(0, 0, uintptr(unsafe.Pointer(&s.query)))
	if status != 0 {
		s.query = 0
		return false
	}
	add := func(path string, counter *uintptr) bool {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return false
		}
		status, _, _ := pdhAddCounter.Call(s.query, uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(counter)))
		return status == 0
	}
	if !add(`\PhysicalDisk(_Total)\Disk Read Bytes/sec`, &s.readCounter) || !add(`\PhysicalDisk(_Total)\Disk Write Bytes/sec`, &s.writeCounter) {
		s.closeDisk()
		return false
	}
	s.diskClock = rateClock{}
	return true
}

func (s *hostSampler) closeDisk() {
	if s.query != 0 {
		pdhCloseQuery.Call(s.query)
	}
	s.query, s.readCounter, s.writeCounter = 0, 0, 0
}

func (s *hostSampler) diskFailed(now time.Time) (float64, float64, string) {
	s.closeDisk()
	s.attempted, s.attemptAt = true, now
	s.readBps, s.writeBps, s.diskReason = 0, 0, DiskOpenFailed
	return 0, 0, DiskOpenFailed
}

func (s *hostSampler) sampleDisk(now time.Time) (float64, float64, string) {
	if s.query == 0 && !s.openDisk(now) {
		return 0, 0, DiskOpenFailed
	}
	if !s.diskClock.due(now) {
		return s.readBps, s.writeBps, s.diskReason
	}
	status, _, _ := pdhCollect.Call(s.query)
	if status != 0 {
		return s.diskFailed(now)
	}
	if !s.diskClock.seeded {
		// Rate counters require two collects; never format the first baseline.
		s.diskClock.seed(now)
		s.readBps, s.writeBps, s.diskReason = 0, 0, DiskWarmingUp
		return 0, 0, DiskWarmingUp
	}
	format := func(counter uintptr) (float64, bool) {
		var value struct {
			status  uint32
			padding uint32
			value   float64
		}
		status, _, _ := pdhFormatted.Call(counter, pdhFmtDouble, 0, uintptr(unsafe.Pointer(&value)))
		return value.value, status == 0 && value.status <= 1 && !math.IsNaN(value.value) && !math.IsInf(value.value, 0) && value.value >= 0
	}
	read, readOK := format(s.readCounter)
	write, writeOK := format(s.writeCounter)
	if !readOK || !writeOK {
		return s.diskFailed(now)
	}
	s.diskClock.seed(now)
	s.readBps, s.writeBps, s.diskReason = read, write, ""
	return read, write, ""
}

func (s *hostSampler) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.closeDisk()
	return nil
}
