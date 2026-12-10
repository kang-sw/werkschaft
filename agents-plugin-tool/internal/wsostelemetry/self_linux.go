//go:build linux

package wsostelemetry

import (
	"bytes"
	"errors"
	"io"
	"os"
	"syscall"
	"time"
)

// selfProcFile retains both the descriptor and scratch space across samples.
// Unlike the host sampler's procFile, it returns bytes without copying to string.
type selfProcFile struct {
	file *os.File
	buf  []byte
}

func (p *selfProcFile) read() ([]byte, error) {
	for {
		n, err := p.file.ReadAt(p.buf, 0)
		if err != nil && err != io.EOF {
			return nil, err
		}
		if n == len(p.buf) {
			p.buf = make([]byte, len(p.buf)*2)
			continue
		}
		return p.buf[:n], nil
	}
}

func (p *selfProcFile) close() error {
	if p.file == nil {
		return nil
	}
	err := p.file.Close()
	p.file = nil
	return err
}

type linuxSelfCollector struct {
	stat, io selfProcFile
	caps     SelfCapabilities
	pageSize uint64
	closed   bool
}

// NewSelfCollector acquires the current process's proc descriptors once.
func NewSelfCollector() SelfCollector { return newLinuxSelfCollector(os.Open) }

func newLinuxSelfCollector(open func(string) (*os.File, error)) *linuxSelfCollector {
	s := &linuxSelfCollector{pageSize: uint64(os.Getpagesize())}
	stat, statErr := open("/proc/self/stat")
	ioFile, ioErr := open("/proc/self/io")
	s.stat = selfProcFile{file: stat, buf: make([]byte, 4096)}
	s.io = selfProcFile{file: ioFile, buf: make([]byte, 4096)}
	var usage syscall.Rusage
	s.caps.OSCPU = syscall.Getrusage(syscall.RUSAGE_SELF, &usage) == nil
	if statErr == nil {
		if data, err := s.stat.read(); err == nil {
			_, err = parseSelfRSS(data)
			s.caps.RSS = err == nil
		}
	}
	if ioErr == nil {
		if data, err := s.io.read(); err == nil {
			_, err = parseSelfIO(data)
			s.caps.OSIOOps, s.caps.OSIOBytes = err == nil, err == nil
			if err == nil {
				s.caps.IOBytesKind = IOBytesTransfer
			}
		}
	}
	return s
}

func (s *linuxSelfCollector) Capabilities() SelfCapabilities { return s.caps }

func (s *linuxSelfCollector) Read() (SelfReading, error) {
	if s.closed {
		return SelfReading{}, os.ErrClosed
	}
	var r SelfReading
	if s.caps.OSCPU {
		var usage syscall.Rusage
		if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
			return SelfReading{}, err
		}
		r.CPU = time.Duration(usage.Utime.Sec+usage.Stime.Sec)*time.Second +
			time.Duration(usage.Utime.Usec+usage.Stime.Usec)*time.Microsecond
	}
	if s.caps.RSS {
		data, err := s.stat.read()
		if err != nil {
			return SelfReading{}, err
		}
		pages, err := parseSelfRSS(data)
		if err != nil {
			return SelfReading{}, err
		}
		r.RSSBytes = pages * s.pageSize
	}
	if s.caps.OSIOOps {
		data, err := s.io.read()
		if err != nil {
			return SelfReading{}, err
		}
		counters, err := parseSelfIO(data)
		if err != nil {
			return SelfReading{}, err
		}
		r.ReadOps, r.WriteOps = counters.ReadOps, counters.WriteOps
		r.ReadBytes, r.WriteBytes = counters.ReadBytes, counters.WriteBytes
	}
	return r, nil
}

func (s *linuxSelfCollector) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return errors.Join(s.stat.close(), s.io.close())
}

var errSelfProcFormat = errors.New("invalid self proc counters")

func selfField(data []byte) (field, rest []byte) {
	data = bytes.TrimSpace(data)
	for i, c := range data {
		if c == ' ' || c == '\t' || c == '\n' {
			return data[:i], data[i+1:]
		}
	}
	return data, nil
}

func selfUint(data []byte) (uint64, error) {
	if len(data) == 0 {
		return 0, errSelfProcFormat
	}
	var n uint64
	for _, c := range data {
		if c < '0' || c > '9' || n > (^uint64(0)-uint64(c-'0'))/10 {
			return 0, errSelfProcFormat
		}
		n = n*10 + uint64(c-'0')
	}
	return n, nil
}

// comm (field 2) may contain spaces and parentheses; fields resume after its
// last closing parenthesis. RSS is field 24, independent of CPU tick units.
func parseSelfRSS(data []byte) (uint64, error) {
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return 0, errSelfProcFormat
	}
	data = data[end+1:]
	for field := 3; field <= 24; field++ {
		var value []byte
		value, data = selfField(data)
		if field == 24 {
			return selfUint(value)
		}
	}
	return 0, errSelfProcFormat
}

func parseSelfIO(data []byte) (SelfReading, error) {
	var r SelfReading
	var seen uint8
	for len(data) > 0 {
		line, rest, _ := bytes.Cut(data, []byte{'\n'})
		data = rest
		key, value, found := bytes.Cut(line, []byte{':'})
		if !found {
			continue
		}
		var target *uint64
		var bit uint8
		switch string(key) {
		case "rchar":
			target, bit = &r.ReadBytes, 1
		case "wchar":
			target, bit = &r.WriteBytes, 2
		case "syscr":
			target, bit = &r.ReadOps, 4
		case "syscw":
			target, bit = &r.WriteOps, 8
		default:
			continue
		}
		n, err := selfUint(bytes.TrimSpace(value))
		if err != nil {
			return SelfReading{}, err
		}
		*target = n
		seen |= bit
	}
	if seen != 15 {
		return SelfReading{}, errSelfProcFormat
	}
	return r, nil
}
