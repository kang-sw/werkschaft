package wsholdergo

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCPUDarwinSignedNiceAndMembers(t *testing.T) {
	for _, nice := range []int32{-20, -1, 0, 10, 19} {
		if got := cpuSignedNice(int(uint32(nice))); got != int(nice) {
			t.Fatalf("nice=%d want=%d", got, nice)
		}
	}
	pgid, err := unix.Getpgid(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	members, err := cpuGroupMembers(pgid)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, pid := range members {
		if pid == os.Getpid() {
			found = true
		}
	}
	if !found {
		t.Fatalf("own PID missing in group %d: %v", pgid, members)
	}
}
