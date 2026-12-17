//go:build windows

package wsagent

import (
	"os"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A null job handle queries this process's immediate job. A runner's
// enclosing job would also contain the launcher, so require exactly
// the ephemeral root and this writer in the kill-on-close job.
func checkEphemeralWriterContainment(t *testing.T) {
	t.Helper()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(0, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil); err != nil {
		t.Fatalf("query writer job limits: %v", err)
	}
	if flags := limits.BasicLimitInformation.LimitFlags; flags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE == 0 {
		t.Fatalf("writer job lacks kill-on-close, flags %#x", flags)
	}
	var members struct {
		Assigned, Listed uint32
		PIDs             [2]uintptr
	}
	if err := windows.QueryInformationJobObject(0, windows.JobObjectBasicProcessIdList,
		uintptr(unsafe.Pointer(&members)), uint32(unsafe.Sizeof(members)), nil); err != nil {
		t.Fatalf("query writer job members: %v", err)
	}
	if members.Assigned != 2 || members.Listed != 2 ||
		!slices.Contains(members.PIDs[:], uintptr(os.Getppid())) ||
		!slices.Contains(members.PIDs[:], uintptr(os.Getpid())) {
		t.Fatalf("writer job = %+v, want only root %d and writer %d", members, os.Getppid(), os.Getpid())
	}
}

func TestEphemeralWindowsJobExplicitStop(t *testing.T) {
	t.Parallel()
	testEphemeralWindowsJob(t, true)
}

func TestEphemeralWindowsJobNaturalExit(t *testing.T) {
	t.Parallel()
	testEphemeralWindowsJob(t, false)
}

func testEphemeralWindowsJob(t *testing.T, explicitStop bool) {
	t.Helper()
	cmd := testEphemeralStreamTree(t, explicitStop)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_SUSPENDED == 0 {
		t.Fatal("root did not start suspended for job assignment")
	}
}
