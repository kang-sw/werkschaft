//go:build darwin || linux

package wsholdergo

import (
	"os"
	"os/exec"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCPUUnixGroupOneWay(t *testing.T) {
	for _, tc := range []struct {
		name        string
		nices       []int
		individuals []int
		group       bool
	}{
		{"normal", []int{0, 0}, nil, true},
		{"normal and background", []int{0, 10}, nil, true},
		{"mixed", []int{0, 15, 10, -5}, []int{1, 4}, false},
		{"already background", []int{10, 15}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pids := make([]int, len(tc.nices))
			for i := range pids {
				pids[i] = i + 1
			}
			var individual []int
			groups := 0
			ok := demoteUnixGroup(42, func(pgid int) ([]int, error) {
				if pgid != 42 {
					t.Fatal(pgid)
				}
				return pids, nil
			}, func(pid int) (int, error) { return tc.nices[pid-1], nil }, func(pid, nice int) error {
				if nice != 10 || tc.nices[pid-1] >= nice {
					t.Fatalf("priority raised or redundant set: pid=%d nice=%d", pid, nice)
				}
				individual = append(individual, pid)
				return nil
			}, func(pgid, nice int) error {
				if pgid != 42 || nice != 10 {
					t.Fatalf("group=%d nice=%d", pgid, nice)
				}
				groups++
				return nil
			})
			if !ok || !reflect.DeepEqual(individual, tc.individuals) || (groups == 1) != tc.group {
				t.Fatalf("ok=%v individuals=%v groups=%d", ok, individual, groups)
			}
		})
	}
}

func TestCPUUnixGroupFailOpen(t *testing.T) {
	for _, errno := range []error{unix.ESRCH, unix.EPERM, unix.EACCES} {
		for _, stage := range []string{"members", "empty", "get", "group set", "member set"} {
			t.Run(errno.Error()+"/"+stage, func(t *testing.T) {
				sets := 0
				ok := demoteUnixGroup(42, func(int) ([]int, error) {
					if stage == "members" {
						return nil, errno
					}
					if stage == "empty" {
						return nil, nil
					}
					return []int{1, 2, 3}, nil
				}, func(pid int) (int, error) {
					if stage == "get" && pid == 2 {
						return 0, errno
					}
					if stage == "member set" && pid == 2 {
						return 15, nil
					}
					return 0, nil
				}, func(pid, nice int) error {
					sets++
					if pid == 1 {
						return errno
					}
					return nil
				}, func(int, int) error { sets++; return errno })
				wantSets := 0
				if stage == "group set" {
					wantSets = 1
				}
				if stage == "member set" {
					wantSets = 2
				}
				if ok || sets != wantSets {
					t.Fatalf("ok=%v sets=%d want=%d", ok, sets, wantSets)
				}
			})
		}
	}
}

func TestCPUUnixProcessExitFencesDemotion(t *testing.T) {
	for _, closed := range []bool{false, true} {
		p := &unixProcess{cmd: &exec.Cmd{Process: &os.Process{Pid: os.Getpid()}}, waited: !closed, closed: closed}
		_, demote := p.CPUResources()
		if demote != nil && demote() {
			t.Fatal("exited process demoted")
		}
		if cpu := p.CPUTimeAfterWait(); cpu != 0 {
			t.Fatalf("missing ProcessState CPU=%v", cpu)
		}
	}
}
