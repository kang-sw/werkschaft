package wstasks

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

const (
	auxClockTicks = 17 // AT_CLKTCK in linux/auxvec.h, the value of USER_HZ

	minProcBuffer = 32 << 10
	maxProcBuffer = 4 << 20
)

// NUL-terminated names for openat and statx.
var (
	procStatName = []byte("stat\x00")
	procIOName   = []byte("io\x00")
	procFDName   = []byte("fd\x00")
	selfFDPath   = []byte("/proc/self/fd\x00")
)

// procHandle keeps one /proc file open between samples. A failed open is tried
// again on the next read.
type procHandle struct {
	path string
	file *os.File
}

func (h *procHandle) close() error {
	if h.file == nil {
		return nil
	}
	err := h.file.Close()
	h.file = nil
	return err
}

// linuxSource keeps a few /proc files open until Close. Descriptors of other
// processes are closed within the pass that opened them.
type linuxSource struct {
	sampler wsostelemetry.Sampler
	closed  bool

	pid      int
	hz       uint64 // zero disables CPU readings
	pageSize uint64
	fdSize   bool // the kernel reports descriptor counts as directory sizes

	stat, meminfo, netdev, self procHandle
	proc                        int // /proc directory, or -1

	sysNet string
	links  map[string]linkKind

	cores int // size of the last CPU list
	rows  int // size of the last process list

	// Shared by all reads. Every result is decoded before the next read.
	buf  []byte
	path []byte
	info unix.Statx_t
	sys  unix.Sysinfo_t
}

func newSource() source {
	s := &linuxSource{
		sampler:  wsostelemetry.NewHostSampler(),
		pid:      os.Getpid(),
		pageSize: uint64(os.Getpagesize()),
		stat:     procHandle{path: "/proc/stat"},
		meminfo:  procHandle{path: "/proc/meminfo"},
		netdev:   procHandle{path: "/proc/net/dev"},
		self:     procHandle{path: "/proc/self/stat"},
		proc:     -1,
		sysNet:   "/sys/class/net/",
		buf:      make([]byte, minProcBuffer),
	}
	if aux, err := unix.Auxv(); err == nil {
		for _, entry := range aux {
			if entry[0] == auxClockTicks {
				s.hz = uint64(entry[1])
			}
		}
	}
	// Linux 6.2 and later. We always have open descriptors, so older kernels
	// are the only ones that report zero here.
	n, ok := s.dirSize(unix.AT_FDCWD, selfFDPath)
	s.fdSize = ok && n > 0
	return s
}

func (s *linuxSource) host(now time.Time) hostReading {
	r := hostReading{aggregate: s.sampler.Sample(now, true)}
	if s.closed {
		return r
	}
	if b, ok := s.read(&s.stat); ok {
		r.cores = procCores(b, s.cores)
		s.cores = len(r.cores)
	}
	if b, ok := s.read(&s.meminfo); ok {
		r.swapTotal, r.swapUsed, r.swapOK = procSwap(b)
	}
	if b, ok := s.read(&s.netdev); ok {
		r.rx, r.tx, r.networkOK = s.readNetwork(b)
	}
	if unix.Sysinfo(&s.sys) == nil && s.sys.Uptime >= 0 {
		r.uptimeSeconds, r.uptimeOK = uint64(s.sys.Uptime), true
	}
	if b, ok := s.read(&s.self); ok {
		if st, ok := parseProcStat(b); ok {
			r.selfThreads, r.threadsOK = st.threads, true
		}
	}
	r.selfHandles, r.handlesOK = s.fdCount(unix.AT_FDCWD, selfFDPath, true)
	return r
}

// read returns the whole file, valid until the next read of any file.
func (s *linuxSource) read(h *procHandle) ([]byte, bool) {
	if h.file == nil {
		f, err := os.Open(h.path)
		if err != nil {
			return nil, false
		}
		h.file = f
	}
	for {
		n, err := h.file.ReadAt(s.buf, 0)
		if err != nil && err != io.EOF {
			return nil, false
		}
		if n < len(s.buf) {
			return s.buf[:n], true
		}
		if len(s.buf) >= maxProcBuffer {
			return nil, false
		}
		s.buf = make([]byte, 2*len(s.buf))
	}
}

func (s *linuxSource) readNetwork(b []byte) (rx, tx uint64, ok bool) {
	seen := 0
	rx, tx, ok = procNetwork(b, func(name []byte) linkKind {
		seen++
		kind, known := s.links[string(name)]
		if !known {
			if s.links == nil {
				s.links = make(map[string]linkKind)
			}
			kind = s.classifyLink(string(name))
			s.links[string(name)] = kind
		}
		return kind
	})
	// A link went away. Its name may come back for a different device.
	if seen != len(s.links) {
		s.links = nil
	}
	return rx, tx, ok
}

func (s *linuxSource) classifyLink(name string) linkKind {
	hardware := func(name string) bool {
		_, err := os.Readlink(s.sysNet + name + "/device")
		return err == nil
	}
	if !hardware(name) {
		return linkVirtual
	}
	// Some guests pair a passthrough link with a paravirtual one, which is its
	// master and counts the bytes of both. A bond is a master without a device.
	if master, err := os.Readlink(s.sysNet + name + "/master"); err == nil && hardware(filepath.Base(master)) {
		return linkCovered
	}
	return linkHardware
}

func (s *linuxSource) processes() ([]processReading, error) {
	if s.closed {
		return nil, os.ErrClosed
	}
	all, err := s.list()
	if err != nil {
		return nil, fmt.Errorf("process list: %w", err)
	}
	out := all[:0]
	for _, p := range all {
		exists, err := s.readProcess(&p)
		if err != nil {
			return nil, fmt.Errorf("process %d: %w", p.pid, err)
		}
		if exists {
			out = append(out, p)
		}
	}
	s.rows = len(out)
	return out, nil
}

// list returns rows that hold only a pid.
func (s *linuxSource) list() ([]processReading, error) {
	if s.proc < 0 {
		fd, err := unix.Open("/proc", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		s.proc = fd
	} else if _, err := unix.Seek(s.proc, 0, io.SeekStart); err != nil {
		return nil, err
	}
	out := make([]processReading, 0, s.rows+32)
	for {
		n, err := unix.Getdents(s.proc, s.buf)
		if err != nil {
			return nil, err
		}
		if n <= 0 {
			return out, nil
		}
		out = direntPIDs(out, s.buf[:n])
	}
}

// readProcess fills a row that holds only a pid. It reports false when the
// process has ended, and an error when the pass cannot be complete, for example
// because we ran out of descriptors.
func (s *linuxSource) readProcess(p *processReading) (bool, error) {
	s.path = append(strconv.AppendInt(s.path[:0], int64(p.pid), 10), 0)
	// This descriptor stays bound to the process. After it ends, lookups below
	// fail and never reach a new process that reused the pid.
	dir, err := openAt(s.proc, s.path, unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return unreadable(p, err)
	}
	defer unix.Close(dir)
	b, err := s.readAt(dir, procStatName)
	if err != nil {
		return unreadable(p, err)
	}
	st, ok := parseProcStat(b)
	if !ok {
		return true, nil
	}
	if st.released {
		return false, nil
	}
	p.ppid, p.sid, p.start = st.ppid, st.sid, st.start
	p.name, p.state = st.name, st.state
	p.cpu, p.cpuOK = procCPUTime(st.cpuTicks, s.hz)
	if st.rssPages <= math.MaxUint64/s.pageSize {
		p.rss, p.rssOK = st.rssPages*s.pageSize, true
	}
	// Other users' processes refuse this file, and older kernels also refuse
	// their descriptor list.
	if b, err := s.readAt(dir, procIOName); err == nil {
		p.read, p.write, p.ioOK = procIO(b)
	}
	self := p.pid == s.pid
	p.handles, p.handlesOK = s.fdCount(dir, procFDName, self)
	if self && p.handlesOK {
		p.handles-- // dir
	}
	return true, nil
}

// unreadable keeps the row of a process that /proc hides from us (hidepid=1).
func unreadable(p *processReading, err error) (bool, error) {
	switch {
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ESRCH):
		return false, nil
	case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		if sid, err := unix.Getsid(p.pid); err == nil {
			p.sid = sid
		}
		return true, nil
	}
	return false, err
}

// readAt reads a per-process file, which the kernel returns in a single read.
func (s *linuxSource) readAt(dir int, name []byte) ([]byte, error) {
	fd, err := openAt(dir, name, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	n, err := unix.Read(fd, s.buf)
	_ = unix.Close(fd)
	if err != nil {
		return nil, err
	}
	return s.buf[:n], nil
}

// fdCount counts the entries of an fd directory. For our own process it leaves
// out the descriptor that lists them.
func (s *linuxSource) fdCount(dir int, name []byte, self bool) (int, bool) {
	if s.fdSize {
		n, ok := s.dirSize(dir, name)
		return int(n), ok
	}
	fd, err := openAt(dir, name, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return 0, false
	}
	defer unix.Close(fd)
	count := 0
	for {
		n, err := unix.Getdents(fd, s.buf)
		if err != nil {
			return 0, false
		}
		if n <= 0 {
			break
		}
		count += direntCount(s.buf[:n])
	}
	if self {
		count--
	}
	return count, true
}

func (s *linuxSource) dirSize(dir int, name []byte) (uint64, bool) {
	_, _, e := unix.Syscall6(unix.SYS_STATX, uintptr(dir), uintptr(unsafe.Pointer(&name[0])), 0,
		unix.STATX_SIZE, uintptr(unsafe.Pointer(&s.info)), 0)
	return s.info.Size, e == 0
}

// openAt takes a NUL-terminated name. unix.Openat would copy it to the heap for
// each of the several opens per process.
func openAt(dir int, name []byte, flags int) (int, error) {
	fd, _, e := unix.Syscall6(unix.SYS_OPENAT, uintptr(dir), uintptr(unsafe.Pointer(&name[0])), uintptr(flags|unix.O_CLOEXEC), 0, 0, 0)
	if e != 0 {
		return -1, e
	}
	return int(fd), nil
}

func (s *linuxSource) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	err := errors.Join(s.sampler.Close(), s.stat.close(), s.meminfo.close(), s.netdev.close(), s.self.close())
	if s.proc >= 0 {
		err = errors.Join(err, unix.Close(s.proc))
		s.proc = -1
	}
	s.buf, s.path, s.links = nil, nil, nil
	return err
}
