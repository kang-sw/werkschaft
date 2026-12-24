package cpubudget

import (
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestProcessGroupSamplerSkipsUnreadableUnrelatedPID(t *testing.T) {
	root := t.TempDir()
	for _, pid := range []string{"42", "43", "44"} {
		if err := os.Mkdir(filepath.Join(root, pid), 0700); err != nil {
			t.Fatal(err)
		}
	}
	denied := false
	s := &ProcessGroupSampler{pgid: 42, ticks: 100, procRoot: root, readFile: func(path string) ([]byte, error) {
		switch filepath.Base(filepath.Dir(path)) {
		case "43":
			return nil, syscall.EACCES // An unrelated user's hidden stat.
		case "44":
			if denied {
				return nil, syscall.EPERM // A previously accounted tree member.
			}
		}
		return []byte("42 (member) S 1 42 0 0 0 0 0 0 0 0 10 20 30 40"), nil
	}}
	if cpu, err := s.CPUTime(); err != nil || cpu != 2*time.Second {
		t.Fatalf("cpu=%v err=%v", cpu, err)
	}
	denied = true
	if _, err := s.CPUTime(); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("lost own member accounting: %v", err)
	}
}

func TestProcessGroupSamplerGetpgidPrefilter(t *testing.T) {
	root := t.TempDir()
	for _, pid := range []string{"42", "43", "44", "45", "46", "47", "48", "49", "self"} {
		if err := os.Mkdir(filepath.Join(root, pid), 0700); err != nil {
			t.Fatal(err)
		}
	}
	statLine := func(pid, pgid int, utime, stime, cutime, cstime uint64) []byte {
		return []byte(fmt.Sprintf("%d (proc) S 1 %d 0 0 0 0 0 0 0 0 %d %d %d %d", pid, pgid, utime, stime, cutime, cstime))
	}

	reads := make(map[string]int)
	lookups := make(map[int]int)
	denyMember := false
	memberExited := false
	s := &ProcessGroupSampler{
		pgid:     42,
		ticks:    100,
		procRoot: root,
		getpgid: func(pid int) (int, error) {
			lookups[pid]++
			switch pid {
			case 42: // target group leader
				return 42, nil
			case 43: // unrelated process
				return 99, nil
			case 44: // exited unrelated process
				return 0, syscall.ESRCH
			case 45: // lookup denied (EPERM), stat reveals unrelated hidden entry
				return 0, syscall.EPERM
			case 46: // lookup unavailable (ENOSYS), stat reveals target member
				return 0, syscall.ENOSYS
			case 47: // getpgid matched target, stat reveals PID reuse
				return 42, nil
			case 48: // unrelated lookup error falls back to stat
				return 0, syscall.EACCES
			case 49: // known member after first sample
				if memberExited {
					return 0, syscall.ESRCH
				}
				if denyMember {
					return 0, syscall.EPERM
				}
				return 42, nil
			default:
				return 0, fmt.Errorf("unexpected pid %d", pid)
			}
		},
		readFile: func(path string) ([]byte, error) {
			name := filepath.Base(filepath.Dir(path))
			reads[name]++
			switch name {
			case "42":
				return statLine(42, 42, 10, 20, 30, 40), nil // 100 ticks = 1s
			case "43", "44":
				t.Fatalf("prefilter should have skipped stat read for pid %s", name)
				return nil, nil
			case "45":
				return nil, syscall.EACCES
			case "46":
				return statLine(46, 42, 25, 25, 0, 0), nil // 50 ticks = 0.5s
			case "47":
				return statLine(47, 99, 500, 500, 0, 0), nil // reused PID in another group
			case "48":
				return statLine(48, 88, 100, 100, 0, 0), nil // unrelated after fallback
			case "49":
				if memberExited {
					return nil, syscall.ESRCH
				}
				if denyMember {
					return nil, syscall.EPERM
				}
				return statLine(49, 42, 50, 0, 0, 0), nil // 50 ticks = 0.5s
			default:
				return nil, fmt.Errorf("unexpected stat read %s", name)
			}
		},
	}

	cpu, err := s.CPUTime()
	if err != nil || cpu != 2*time.Second {
		t.Fatalf("cpu=%v err=%v, want 2s nil", cpu, err)
	}
	wantReads := map[string]int{"42": 1, "45": 1, "46": 1, "47": 1, "48": 1, "49": 1}
	if len(reads) != len(wantReads) {
		t.Fatalf("reads=%v, want %v", reads, wantReads)
	}
	for pid, want := range wantReads {
		if reads[pid] != want {
			t.Fatalf("reads[%s]=%d, want %d (all=%v)", pid, reads[pid], want, reads)
		}
	}
	if lookups[43] != 1 || lookups[44] != 1 || len(lookups) != 8 {
		t.Fatalf("unexpected lookups=%v", lookups)
	}
	if !s.members[42] || !s.members[46] || !s.members[49] || s.members[47] || s.members[48] || s.members[43] || s.members[44] {
		t.Fatalf("unexpected members=%v", s.members)
	}

	// Known member lookup denial still falls back to stat and surfaces EPERM.
	denyMember = true
	if _, err := s.CPUTime(); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("lost known member EPERM: %v", err)
	}
	if reads["49"] != 2 {
		t.Fatalf("expected stat fallback for known member 49, reads=%v", reads)
	}

	// Known member ESRCH still falls back to stat and surfaces ESRCH.
	denyMember = false
	memberExited = true
	if _, err := s.CPUTime(); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("lost known member ESRCH: %v", err)
	}
	if reads["49"] != 3 {
		t.Fatalf("expected stat fallback for exited known member 49, reads=%v", reads)
	}
}

func TestParseStat(t *testing.T) {
	fields := strings.Fields("S 1 42 0 0 0 0 0 0 0 0 10 20 30 40")
	pg, n, err := parseStat("123 ((a b) c) " + strings.Join(fields, " "))
	if err != nil || pg != 42 || n != 100 {
		t.Fatalf("%d %d %v", pg, n, err)
	}
}
func TestCgroupHeldHandle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cpu.stat")
	if err := os.WriteFile(path, []byte("usage_usec 123\nuser_usec 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewCgroupSampler(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, n := range []int{123, 456} {
		if err := os.WriteFile(path, []byte(fmt.Sprintf("usage_usec %d\n", n)), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := s.CPUTime()
		if err != nil || got != time.Duration(n)*time.Microsecond {
			t.Fatalf("%v %v", got, err)
		}
	}
}
func TestProcessGroupTree(t *testing.T) {
	cmd := exec.Command("sh", "-c", "yes >/dev/null & yes >/dev/null")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() }()
	s, err := NewProcessGroupSampler(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	// Poll accounting until both busy descendants have accrued CPU. This is
	// correctness coverage, not a scheduler latency assertion.
	baseline, err := s.CPUTime()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	wstestutil.Wait(t, "two descendants accrue more than one core", func() (bool, string) {
		data, err := s.CPUTime()
		wall := time.Since(start)
		percent := float64(data-baseline) / float64(wall) * 100
		return err == nil && data-baseline >= 300*time.Millisecond && percent > 105, fmt.Sprintf("cpu=%v wall=%v percent=%.1f err=%v", data-baseline, wall, percent, err)
	})
	a, err := s.CPUTime()
	if err != nil || a <= 0 {
		t.Fatalf("%v %v", a, err)
	}
}
