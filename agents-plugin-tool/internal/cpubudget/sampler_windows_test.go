package cpubudget

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

var cpuBurnSink atomic.Uint64

func init() {
	if len(os.Args) < 3 || os.Args[1] != "cpubudget-burn" {
		return
	}
	switch os.Args[2] {
	case "parent":
		// Wait until the test assigns this process to the JobObject before
		// spawning the burning child so JobObject accounting owns both.
		_, _ = io.ReadAll(os.Stdin)
		child := exec.Command(os.Args[0], "cpubudget-burn", "child")
		if err := child.Start(); err != nil {
			os.Exit(91)
		}
		_ = child.Wait()
		os.Exit(92)
	case "child":
		for {
			cpuBurnSink.Add(1)
		}
	}
}

func TestJobObjectSampler(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer inR.Close()
	defer inW.Close()
	cmd := exec.Command(os.Args[0], "cpubudget-burn", "parent")
	cmd.Stdin = inR
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = inR.Close()
	defer func() {
		_ = inW.Close()
		_ = windows.TerminateJobObject(job, 1)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		t.Fatal(err)
	}
	if err := inW.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := NewJobObjectSampler(job)
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := s.CPUTime()
	if err != nil {
		t.Fatal(err)
	}
	var observed time.Duration
	wstestutil.Wait(t, "Windows JobObject sampler observes nonzero CPU", func() (bool, string) {
		cpu, err := s.CPUTime()
		if err != nil {
			return false, err.Error()
		}
		observed = cpu
		return cpu > baseline && cpu > 0, fmt.Sprintf("cpu=%v baseline=%v", cpu, baseline)
	})
	if observed <= 0 {
		t.Fatalf("observed=%v want > 0", observed)
	}
}
