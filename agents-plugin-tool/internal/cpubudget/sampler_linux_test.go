package cpubudget

import (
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
