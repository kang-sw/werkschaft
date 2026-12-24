package wsholdergo

import (
	"reflect"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCPUWindowsJobLimitPreservation(t *testing.T) {
	for _, priority := range []uint32{0, windows.NORMAL_PRIORITY_CLASS, windows.IDLE_PRIORITY_CLASS, windows.BELOW_NORMAL_PRIORITY_CLASS} {
		t.Run(stringPriority(priority), func(t *testing.T) {
			job, err := windows.CreateJobObject(nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(job)
			limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
			limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS
			limits.BasicLimitInformation.ActiveProcessLimit = 7
			if priority != 0 {
				limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS
				limits.BasicLimitInformation.PriorityClass = priority
			}
			if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
				t.Fatal(err)
			}
			query := func() windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION {
				var v windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
				if err := windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&v)), uint32(unsafe.Sizeof(v)), nil); err != nil {
					t.Fatal(err)
				}
				return v
			}
			before := query()
			if !demoteWindowsJob(job) || !demoteWindowsJob(job) {
				t.Fatal("demotion failed")
			}
			after := query()
			want := windows.BELOW_NORMAL_PRIORITY_CLASS
			if priority == windows.IDLE_PRIORITY_CLASS {
				want = windows.IDLE_PRIORITY_CLASS
			}
			if after.BasicLimitInformation.PriorityClass != uint32(want) {
				t.Fatalf("priority=%x want=%x", after.BasicLimitInformation.PriorityClass, want)
			}
			if after.BasicLimitInformation.LimitFlags != before.BasicLimitInformation.LimitFlags|windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS {
				t.Fatalf("flags before=%x after=%x", before.BasicLimitInformation.LimitFlags, after.BasicLimitInformation.LimitFlags)
			}
			after.BasicLimitInformation.LimitFlags = before.BasicLimitInformation.LimitFlags
			after.BasicLimitInformation.PriorityClass = before.BasicLimitInformation.PriorityClass
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("unrelated limits changed: before=%+v after=%+v", before, after)
			}
		})
	}
}

func stringPriority(priority uint32) string {
	switch priority {
	case 0:
		return "unset"
	case windows.NORMAL_PRIORITY_CLASS:
		return "normal"
	case windows.IDLE_PRIORITY_CLASS:
		return "idle"
	default:
		return "below normal"
	}
}

func TestCPUWindowsJobFailOpenAndExitFence(t *testing.T) {
	if demoteWindowsJob(windows.InvalidHandle) {
		t.Fatal("invalid Job reported success")
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	for _, p := range []*windowsProcess{{job: job, waited: true}, {job: job, closed: true}, {job: job, pty: true}} {
		_, demote := p.CPUResources()
		if demote == nil || demote() {
			t.Fatal("closed/waited/PTY process demoted")
		}
	}
}
