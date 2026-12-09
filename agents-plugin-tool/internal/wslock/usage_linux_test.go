//go:build linux

package wslock

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestReadUsageLinuxSupervisedAttempt(t *testing.T) {
	s := startSupervisor(t)
	l := testLock(t, t.TempDir(), Options{})
	lease, err := l.Acquire(testContext(t), s.domain)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.domain.Fence(testContext(t)); err != nil {
			t.Error(err)
		}
		if err := lease.Release(); err != nil {
			t.Error(err)
		}
	})
	snap, err := l.Snapshot(testContext(t))
	if err != nil || len(snap.Attempts) != 1 {
		t.Fatalf("snapshot %+v: %v", snap, err)
	}
	before := l.CountFileIO()
	got := ReadUsage([]*Lock{l})
	if len(got) != 1 {
		t.Fatalf("readings: %+v", got)
	}
	r := got[0]
	if r.Attempt != s.domain.Identity().Domain || r.Procs < 1 || r.CPU < 0 || r.MemBytes == 0 || r.Unavailable != "" || r.Breakaway {
		t.Fatalf("live supervised attempt: %+v", r)
	}
	if after := l.CountFileIO(); after != before {
		t.Fatalf("lock file IO: before=%+v after=%+v", before, after)
	}
}

func TestReadUsageLinuxConcurrentDomainClose(t *testing.T) {
	s := startSupervisor(t)
	for i := 0; i < 20; i++ {
		d, err := openDomain(s.domain.Identity())
		if err != nil {
			t.Fatal(err)
		}
		id := d.Identity().Domain
		l := &Lock{peers: map[string]*peer{id: {domain: d}}}
		entered, done := make(chan struct{}), make(chan struct{})
		go func() {
			close(entered)
			ReadUsage([]*Lock{l})
			close(done)
		}()
		wstestutil.WaitSignal(t, "usage started", entered)
		l.discardPeer(id)
		wstestutil.WaitSignal(t, "usage joined after domain close", done)
		if got := ReadUsage([]*Lock{l}); len(got) != 0 {
			t.Fatal(got)
		}
	}
}

func TestReadUsageLinuxRejectsReusedLeader(t *testing.T) {
	s := startSupervisor(t)
	id := s.domain.Identity()
	id.Start++
	d := &linuxDomain{identity: id, pidfd: -1}
	got := ReadUsage([]*Lock{{peers: map[string]*peer{"reused": {domain: d}}}})
	if len(got) != 1 || got[0].Unavailable != UsageNoHandle || got[0].Procs != 0 {
		t.Fatalf("reused session leader: %+v", got)
	}
}

func TestReadUsageLinuxClosedDomain(t *testing.T) {
	d := &linuxDomain{closed: true, pidfd: -1}
	got := ReadUsage([]*Lock{{peers: map[string]*peer{"closed": {domain: d}}}})
	if len(got) != 1 || got[0].Unavailable != UsageNoHandle {
		t.Fatalf("closed domain: %+v", got)
	}
}

func usageStatFixture(sid int, state string, rss int) []byte {
	// Fields 3..24: include spaces and parentheses in comm.
	f := strings.Fields("S 1 10 10 0 -1 0 0 0 0 0 10 20 30 40 20 0 1 0 123 4096 2")
	f[0], f[3], f[21] = state, fmt.Sprint(sid), fmt.Sprint(rss)
	return []byte("10 (worker (with spaces)) " + strings.Join(f, " "))
}

func TestReadUsageLinuxStatAndIO(t *testing.T) {
	st, cpu, rss, err := parseLinuxUsageStat(usageStatFixture(10, "S", 2), 100)
	if err != nil || st.sid != 10 || cpu != time.Second || rss != uint64(2*os.Getpagesize()) {
		t.Fatalf("stat=%+v cpu=%v rss=%d err=%v", st, cpu, rss, err)
	}
	_, _, rss, err = parseLinuxUsageStat(usageStatFixture(10, "S", -1), 100)
	if err != nil || rss != 0 {
		t.Fatalf("negative rss=%d err=%v", rss, err)
	}
	for _, data := range [][]byte{[]byte("bad"), []byte("1 (short) S 1")} {
		if _, _, _, err := parseLinuxUsageStat(data, 100); err == nil {
			t.Errorf("accepted malformed stat: %q", data)
		}
	}
	rb, wb := parseLinuxUsageIO([]byte("rchar: 1000\nwchar: 2000\nread_bytes: 123\nwrite_bytes: 456\ncancelled_write_bytes: 50\n"))
	if rb != 123 || wb != 456 {
		t.Fatal(rb, wb)
	}
}

func TestReadUsageLinuxBatchedSessions(t *testing.T) {
	readings := []UsageReading{{Attempt: "one", Unavailable: UsageNoHandle}, {Attempt: "two", Unavailable: UsageNoHandle}}
	calls := make(map[int]int)
	getsid := func(pid int) (int, error) {
		calls[pid]++
		if pid == 11 {
			return 10, nil
		}
		return 20, nil
	}
	read := func(path string) ([]byte, error) {
		switch path {
		case "/proc/11/stat":
			return usageStatFixture(10, "S", 2), nil
		case "/proc/22/stat":
			return usageStatFixture(20, "S", 3), nil
		case "/proc/23/stat": // Vanished between getsid and stat.
			return nil, os.ErrNotExist
		case "/proc/24/stat": // Zombie is not a live member.
			return usageStatFixture(20, "Z", 0), nil
		case "/proc/25/stat": // Changed sessions during scan.
			return usageStatFixture(30, "S", 9), nil
		case "/proc/11/io":
			return []byte("read_bytes: 12\nwrite_bytes: 34\n"), nil
		default: // Permission on io leaves CPU/RSS available.
			return nil, os.ErrPermission
		}
	}
	sampleLinuxUsage(map[int][]int{10: {0}, 20: {1}}, readings,
		[]string{"self", "11", "22", "23", "24", "25"}, 100, getsid, read)
	for i, r := range readings {
		if r.Unavailable != "" || r.Procs != 1 || r.CPU != time.Second || r.MemBytes != uint64((i+2)*os.Getpagesize()) {
			t.Fatalf("session %d: %+v", i, r)
		}
	}
	if readings[0].ReadBytes != 12 || readings[0].WriteBytes != 34 || readings[1].ReadBytes != 0 || readings[1].WriteBytes != 0 {
		t.Fatal(readings)
	}
	for _, pid := range []int{11, 22, 23, 24, 25} {
		if calls[pid] != 1 {
			t.Errorf("getsid(%d) called %d times", pid, calls[pid])
		}
	}
}
