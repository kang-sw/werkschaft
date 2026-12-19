//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
)

// directChildWait4Func mirrors syscall.Wait4 so the zombie audit drain can be
// exercised deterministically with an injected fake instead of an unscoped
// Wait4 racing live test children.
type directChildWait4Func func(pid int, wstatus *syscall.WaitStatus, options int, rusage *syscall.Rusage) (int, error)

// auditDirectChildZombies reaps any direct children that exited without an
// owner calling cmd.Wait, returning every leaked PID. It must only run after
// all expected waiters have been joined (see runTestMain), never concurrently
// with a legitimate cmd.Wait that could lose its child to this drain.
func auditDirectChildZombies() ([]int, error) {
	return drainLeakedDirectChildren(syscall.Wait4)
}

// drainLeakedDirectChildren loops Wait4(-1, WNOHANG) until no exited child
// remains. EINTR retries, ECHILD (no children at all) and a zero PID (children
// exist but none exited) are the clean terminations; any other error is
// unexpected and returned together with the PIDs collected so far.
func drainLeakedDirectChildren(wait4 directChildWait4Func) ([]int, error) {
	var leaked []int
	for {
		var wstatus syscall.WaitStatus
		pid, err := wait4(-1, &wstatus, syscall.WNOHANG, nil)
		switch {
		case err == syscall.EINTR:
			continue
		case err == syscall.ECHILD:
			return leaked, nil
		case err != nil:
			return leaked, err
		case pid == 0:
			return leaked, nil
		case pid < 0:
			return leaked, fmt.Errorf("direct-child Wait4 returned PID %d with no error", pid)
		default:
			leaked = append(leaked, pid)
		}
	}
}

type zombieWaitStep struct {
	pid int
	err error
}

func TestZombieDirectChildAuditDrainsInjectedWait4(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		steps   []zombieWaitStep
		want    []int
		wantErr bool
	}{
		{
			name: "retries EINTR and reports every leaked PID",
			steps: []zombieWaitStep{
				{err: syscall.EINTR},
				{pid: 4242},
				{err: syscall.EINTR},
				{pid: 4243},
				{pid: 0},
			},
			want: []int{4242, 4243},
		},
		{
			name:  "ECHILD means zero leaked children",
			steps: []zombieWaitStep{{err: syscall.ECHILD}},
			want:  nil,
		},
		{
			name: "unexpected error keeps collected PIDs",
			steps: []zombieWaitStep{
				{pid: 4244},
				{err: errors.New("boom")},
			},
			want:    []int{4244},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			fake := func(pid int, wstatus *syscall.WaitStatus, options int, rusage *syscall.Rusage) (int, error) {
				if pid != -1 || options != syscall.WNOHANG || rusage != nil {
					t.Errorf("Wait4 args = (%d, options %d, rusage %v), want (-1, WNOHANG, nil)", pid, options, rusage)
				}
				if calls >= len(tc.steps) {
					t.Fatalf("Wait4 called %d times, script has %d steps", calls+1, len(tc.steps))
				}
				step := tc.steps[calls]
				calls++
				return step.pid, step.err
			}
			got, err := drainLeakedDirectChildren(fake)
			if tc.wantErr && err == nil {
				t.Fatalf("drain error = nil, want unexpected error (leaked %v)", got)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("drain error = %v, want nil (leaked %v)", err, got)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("leaked PIDs = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("leaked PIDs = %v, want %v", got, tc.want)
				}
			}
			if calls != len(tc.steps) {
				t.Fatalf("Wait4 calls consumed = %d, want %d steps", calls, len(tc.steps))
			}
		})
	}
}

func TestZombieAuditExitCodePreservesRunStatus(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		runCode  int
		leaked   []int
		err      error
		wantCode int
		wantText []string
	}{
		{
			name:     "clean audit reports zero and preserves success",
			wantCode: 0,
			wantText: []string{"0 leaked"},
		},
		{
			name:     "leak fails suite and names every PID",
			leaked:   []int{4242, 4243},
			wantCode: 1,
			wantText: []string{"4242", "4243"},
		},
		{
			name:     "unexpected error fails suite",
			err:      errors.New("boom"),
			wantCode: 1,
			wantText: []string{"boom"},
		},
		{
			name:     "earlier m.Run failure is preserved",
			runCode:  1,
			leaked:   []int{4242},
			wantCode: 1,
			wantText: []string{"4242"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if got := zombieAuditExitCode(tc.runCode, tc.leaked, tc.err, &out); got != tc.wantCode {
				t.Fatalf("exit code = %d, want %d (report: %q)", got, tc.wantCode, out.String())
			}
			for _, want := range tc.wantText {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("report %q does not contain %q", out.String(), want)
				}
			}
		})
	}
}
