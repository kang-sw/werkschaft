package wsholdergo

import (
	"os"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCPULinuxSignedNice(t *testing.T) {
	for _, tc := range []struct{ raw, nice int }{{40, -20}, {20, 0}, {10, 10}, {1, 19}} {
		if got := cpuSignedNice(tc.raw); got != tc.nice {
			t.Fatalf("raw=%d nice=%d want=%d", tc.raw, got, tc.nice)
		}
	}
}

func TestCPULinuxGroupIncludesCurrentThread(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pgid, err := unix.Getpgid(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	tid := unix.Gettid()
	members, err := cpuGroupMembers(pgid)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{os.Getpid(), tid} {
		found := false
		for _, pid := range members {
			if pid == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("group=%d missing pid/tid=%d: %v", pgid, want, members)
		}
	}
}
