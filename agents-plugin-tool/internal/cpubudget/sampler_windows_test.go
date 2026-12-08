package cpubudget

import (
	"golang.org/x/sys/windows"
	"os/exec"
	"testing"
	"time"
)

func TestJobObjectSampler(t *testing.T) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	cmd := exec.Command("cmd.exe", "/c", "ping -n 30 127.0.0.1 >nul")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		t.Fatal(err)
	}
	s, err := NewJobObjectSampler(job)
	if err != nil {
		t.Fatal(err)
	}
	cpu, err := s.CPUTime()
	if err != nil || cpu < time.Duration(0) {
		t.Fatalf("%v %v", cpu, err)
	}
}
