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

func TestCPUWindowsJobMemberPriorityGuard(t *testing.T) {
	for _, tc := range []struct {
		name                                             string
		jobPriority                                      uint32
		assigned, listed                                 uint32
		queryErr, openErr, priorityErr, closeErr, setErr error
		idle                                             bool
		want                                             bool
		wantQueries, wantOpened, wantClosed, wantSets    int
	}{
		{name: "normal and below normal", assigned: 2, listed: 2, want: true, wantQueries: 1, wantOpened: 2, wantClosed: 2, wantSets: 1},
		{name: "empty job", want: true, wantQueries: 1, wantSets: 1},
		{name: "idle member", assigned: 2, listed: 2, idle: true, wantQueries: 1, wantOpened: 2, wantClosed: 2},
		{name: "query failure", queryErr: windows.ERROR_ACCESS_DENIED, wantQueries: 1},
		{name: "query overflow", queryErr: windows.ERROR_MORE_DATA, wantQueries: 1},
		{name: "incomplete list", assigned: 65, listed: 64, wantQueries: 1},
		{name: "oversized list", assigned: 65, listed: 65, wantQueries: 1},
		{name: "open failure", assigned: 2, listed: 2, openErr: windows.ERROR_ACCESS_DENIED, wantQueries: 1, wantOpened: 1},
		{name: "exited invalid parameter", assigned: 2, listed: 2, openErr: windows.ERROR_INVALID_PARAMETER, want: true, wantQueries: 1, wantOpened: 2, wantClosed: 1, wantSets: 1},
		{name: "exited not found", assigned: 2, listed: 2, openErr: windows.ERROR_NOT_FOUND, want: true, wantQueries: 1, wantOpened: 2, wantClosed: 1, wantSets: 1},
		{name: "priority failure", assigned: 2, listed: 2, priorityErr: windows.ERROR_ACCESS_DENIED, wantQueries: 1, wantOpened: 1, wantClosed: 1},
		{name: "priority error is not an exited open", assigned: 2, listed: 2, priorityErr: windows.ERROR_INVALID_PARAMETER, wantQueries: 1, wantOpened: 1, wantClosed: 1},
		{name: "close failure", assigned: 2, listed: 2, closeErr: windows.ERROR_INVALID_HANDLE, wantQueries: 1, wantOpened: 1, wantClosed: 1},
		{name: "set failure", assigned: 2, listed: 2, setErr: windows.ERROR_ACCESS_DENIED, wantQueries: 1, wantOpened: 2, wantClosed: 2, wantSets: 1},
		{name: "existing idle job", jobPriority: windows.IDLE_PRIORITY_CLASS, queryErr: windows.ERROR_ACCESS_DENIED, want: true},
		{name: "existing below normal job", jobPriority: windows.BELOW_NORMAL_PRIORITY_CLASS, queryErr: windows.ERROR_ACCESS_DENIED, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const job windows.Handle = 123
			before := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
			before.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS
			before.BasicLimitInformation.ActiveProcessLimit = 7
			if tc.jobPriority != 0 {
				before.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS
				before.BasicLimitInformation.PriorityClass = tc.jobPriority
			}
			queries, opened, closed, sets := 0, 0, 0, 0
			var outstanding windows.Handle
			api := cpuWindowsJobAPI{
				queryLimits: func(h windows.Handle, limits *windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
					if h != job {
						t.Fatal("unexpected limits query target")
					}
					*limits = before
					return nil
				},
				queryMembers: func(h windows.Handle, list *cpuWindowsJobMembers) error {
					if h != job {
						t.Fatal("unexpected membership query target")
					}
					queries++
					list.Assigned, list.Listed = tc.assigned, tc.listed
					list.IDs[0], list.IDs[1] = 41, 42
					return tc.queryErr
				},
				open: func(access uint32, inherit bool, pid uint32) (windows.Handle, error) {
					if outstanding != 0 || access != windows.PROCESS_QUERY_LIMITED_INFORMATION || inherit || pid != uint32(41+opened) {
						t.Fatal("invalid process query or previous handle still open")
					}
					opened++
					if pid == 41 && tc.openErr != nil {
						return 0, tc.openErr
					}
					outstanding = windows.Handle(pid)
					return outstanding, nil
				},
				priority: func(h windows.Handle) (uint32, error) {
					if h == 0 || h != outstanding {
						t.Fatal("priority query without an open handle")
					}
					if tc.priorityErr != nil {
						return 0, tc.priorityErr
					}
					if h == 42 {
						if tc.idle {
							return windows.IDLE_PRIORITY_CLASS, nil
						}
						return windows.BELOW_NORMAL_PRIORITY_CLASS, nil
					}
					return windows.NORMAL_PRIORITY_CLASS, nil
				},
				close: func(h windows.Handle) error {
					if h == 0 || h != outstanding {
						t.Fatal("close without an open handle")
					}
					outstanding = 0
					closed++
					return tc.closeErr
				},
				setLimits: func(h windows.Handle, limits *windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
					sets++
					if outstanding != 0 || h != job {
						t.Fatal("invalid limit update or outstanding process handle")
					}
					want := before
					want.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS
					want.BasicLimitInformation.PriorityClass = windows.BELOW_NORMAL_PRIORITY_CLASS
					if !reflect.DeepEqual(*limits, want) {
						t.Fatalf("limits = %+v, want %+v", *limits, want)
					}
					return tc.setErr
				},
			}
			if got := demoteWindowsJobWith(job, api); got != tc.want {
				t.Fatalf("demoted = %v, want %v", got, tc.want)
			}
			if queries != tc.wantQueries || opened != tc.wantOpened || closed != tc.wantClosed || sets != tc.wantSets || outstanding != 0 {
				t.Fatalf("queries/opened/closed/sets/outstanding = %d/%d/%d/%d/%d, want %d/%d/%d/%d/0", queries, opened, closed, sets, outstanding, tc.wantQueries, tc.wantOpened, tc.wantClosed, tc.wantSets)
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
