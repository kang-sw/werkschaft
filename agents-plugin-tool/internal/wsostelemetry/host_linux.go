package wsostelemetry

import (
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

type procFile struct {
	file *os.File
	buf  []byte
}

func openProc(path string) procFile {
	f, _ := os.Open(path)
	return procFile{file: f, buf: make([]byte, 4096)}
}

func (p *procFile) read() (string, error) {
	if p.file == nil {
		return "", os.ErrClosed
	}
	for {
		n, err := p.file.ReadAt(p.buf, 0)
		if err != nil && err != io.EOF {
			return "", err
		}
		if n == len(p.buf) {
			p.buf = make([]byte, len(p.buf)*2)
			continue
		}
		return string(p.buf[:n]), nil
	}
}
func (p *procFile) close() error {
	if p.file == nil {
		return nil
	}
	err := p.file.Close()
	p.file = nil
	return err
}

type hostSampler struct {
	mu               sync.Mutex
	stat, mem, disks procFile
	cpu              cpuDelta
	disk             diskDelta
	closed           bool
}

// NewHostSampler holds each proc handle until Close, including diskstats so a
// disk=false Sample never needs to touch a disk handle or open any file.
func NewHostSampler() Sampler {
	return &hostSampler{stat: openProc("/proc/stat"), mem: openProc("/proc/meminfo"), disks: openProc("/proc/diskstats")}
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
	cpuOK, memOK := false, false
	if data, err := s.stat.read(); err == nil {
		if total, busy, err := parseProcCPU(data); err == nil {
			p.CPUPct = s.cpu.update(now, total, busy)
			cpuOK = true
		}
	}
	if data, err := s.mem.read(); err == nil {
		if total, used, err := parseProcMemory(data); err == nil {
			p.MemTotalBytes, p.MemUsedBytes = total, used
			p.MemPct = float64(used) / float64(total) * 100
			memOK = true
		}
	}
	if cpuOK && memOK {
		p.Status = StatusOK
	}
	if disk {
		p.DiskUnavailableReason = DiskOpenFailed
		if data, err := s.disks.read(); err == nil {
			if read, write, err := parseProcDisks(data); err == nil {
				p.DiskReadBps, p.DiskWriteBps, p.DiskUnavailableReason = s.disk.update(now, read, write)
			}
		}
	}
	return p
}

func (s *hostSampler) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return errors.Join(s.stat.close(), s.mem.close(), s.disks.close())
}
