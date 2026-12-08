package cpubudget

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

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
	wstestutil.Wait(t, "Windows JobObject busy child accrues CPU", func() (bool, string) {
		cpu, err := s.CPUTime()
		if err != nil {
			return false, err.Error()
		}
		observed = cpu
		// Require meaningful accumulated work, not merely a positive tick.
		return cpu-baseline >= 100*time.Millisecond, fmt.Sprintf("cpu=%v baseline=%v", cpu, baseline)
	})
	if observed-baseline < 100*time.Millisecond {
		t.Fatalf("cpu delta=%v want >= 100ms", observed-baseline)
	}
	// Stop all members before comparing two independent reads so CPU cannot
	// advance between them. The bounded wait observes termination, not speed.
	if err := windows.TerminateJobObject(job, 1); err != nil {
		t.Fatal(err)
	}
	var accounting struct {
		TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
		TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
	}
	wstestutil.Wait(t, "JobObject members terminated for stable accounting", func() (bool, string) {
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
		return err == nil && accounting.ActiveProcesses == 0, fmt.Sprintf("active=%d err=%v", accounting.ActiveProcesses, err)
	})
	got, err := s.CPUTime()
	if err != nil {
		t.Fatal(err)
	}
	// Windows reports user and kernel CPU in 100ns units. Exact equality
	// catches both a missing scale and an accidental microsecond conversion.
	want := time.Duration(accounting.TotalUserTime+accounting.TotalKernelTime) * 100 * time.Nanosecond
	if got != want {
		t.Fatalf("cpu=%v want=%v (100ns accounting units)", got, want)
	}
}
