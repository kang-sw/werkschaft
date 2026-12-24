package cpubudget

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type ProcessGroupSampler struct {
	pgid  int
	ticks uint64
	// Operation-local membership and injectable proc reads; no persistent index.
	members  map[int]bool
	procRoot string
	readFile func(string) ([]byte, error)
	// NewProcessGroupSampler wires syscall.Getpgid; nil leaves fake procRoot
	// fixtures without host PID lookups.
	getpgid func(int) (int, error)
}

func NewProcessGroupSampler(pgid int) (*ProcessGroupSampler, error) {
	if pgid <= 0 {
		return nil, fmt.Errorf("invalid process group")
	}
	// Linux exports sysconf(_SC_CLK_TCK) as AT_CLKTCK in the auxiliary vector.
	data, err := os.ReadFile("/proc/self/auxv")
	if err != nil {
		return nil, err
	}
	width := int(unsafe.Sizeof(uintptr(0)))
	for i := 0; i+2*width <= len(data); i += 2 * width {
		read := func(b []byte) uint64 {
			if width == 8 {
				return binary.NativeEndian.Uint64(b)
			}
			return uint64(binary.NativeEndian.Uint32(b))
		}
		if read(data[i:]) == 17 {
			hz := read(data[i+width:])
			if hz > 0 {
				return &ProcessGroupSampler{pgid: pgid, ticks: hz, getpgid: syscall.Getpgid}, nil
			}
		}
	}
	return nil, fmt.Errorf("AT_CLKTCK unavailable")
}

// parseStat uses the last closing parenthesis because comm may itself contain parentheses.
func parseStat(data string) (int, uint64, error) {
	end := strings.LastIndexByte(data, ')')
	if end < 0 {
		return 0, 0, fmt.Errorf("invalid proc stat")
	}
	f := strings.Fields(data[end+1:])
	if len(f) < 15 {
		return 0, 0, fmt.Errorf("short proc stat")
	}
	pg, err := strconv.Atoi(f[2])
	if err != nil {
		return 0, 0, err
	}
	var total uint64
	for _, i := range []int{11, 12, 13, 14} {
		v, e := strconv.ParseUint(f[i], 10, 64)
		if e != nil {
			return 0, 0, e
		}
		total += v
	}
	return pg, total, nil
}

// CPUTime scans only accounting sources. Reaped children remain in their
// parent's cutime/cstime while that parent exists; exiting/reparented trees
// can lose accounting, so Breaker restarts on a decreasing counter.
func (s *ProcessGroupSampler) CPUTime() (time.Duration, error) {
	root := s.procRoot
	if root == "" {
		root = "/proc"
	}
	read := s.readFile
	if read == nil {
		read = os.ReadFile
	}
	getpgid := s.getpgid
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	var ticks uint64
	found := false
	members := make(map[int]bool)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if getpgid != nil {
			if pg, pgErr := getpgid(pid); pgErr == nil {
				if pg != s.pgid {
					continue
				}
			} else if errors.Is(pgErr, syscall.ESRCH) && pid != s.pgid && !s.members[pid] {
				continue
			}
		}
		data, err := read(filepath.Join(root, e.Name(), "stat"))
		if err != nil {
			// hidepid and process exit races affect unrelated entries. Only a
			// known member (including the group leader) can break our accounting.
			if pid != s.pgid && !s.members[pid] && (errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)) {
				continue
			}
			return 0, err
		}
		pg, n, err := parseStat(string(data))
		if err != nil {
			return 0, err
		}
		if pg == s.pgid {
			members[pid] = true
			ticks += n
			found = true
		}
	}
	s.members = members
	if !found {
		return 0, ErrTreeGone
	}
	return time.Duration(ticks/s.ticks)*time.Second + time.Duration(ticks%s.ticks)*time.Second/time.Duration(s.ticks), nil
}

type CgroupSampler struct{ file *os.File }

func NewCgroupSampler(path string) (*CgroupSampler, error) {
	f, err := os.Open(filepath.Join(path, "cpu.stat"))
	if err != nil {
		return nil, err
	}
	return &CgroupSampler{f}, nil
}
func (s *CgroupSampler) Close() error { return s.file.Close() }
func (s *CgroupSampler) CPUTime() (time.Duration, error) {
	var buf [4096]byte
	n, err := s.file.ReadAt(buf[:], 0)
	if err != nil && err != io.EOF {
		return 0, err
	}
	for _, line := range strings.Split(string(buf[:n]), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "usage_usec" {
			v, err := strconv.ParseUint(f[1], 10, 63)
			if err != nil {
				return 0, err
			}
			return time.Duration(v) * time.Microsecond, nil
		}
	}
	return 0, fmt.Errorf("cpu.stat missing usage_usec")
}
