package wsdashboard

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

func TestSharedHostLivenessAndTakeover(t *testing.T) {
	now := testNow
	alive := func(pid int) bool { return pid == os.Getpid() }
	active := Registration{Hosted: true, HostPID: os.Getpid(), SharedHolderID: "gs-gen-1", HeartbeatAt: stampFor(now)}
	if !active.HostMayRun(alive) || !harnessRunning(active, now) {
		t.Fatal("running child lost its session")
	}
	if active.HostMayRun(func(int) bool { return false }) {
		t.Fatal("dead shard blocked terminal login")
	}
	if harnessRunning(active, now.Add(2*LiveWindow)) || !active.HostMayRun(alive) {
		t.Fatal("stale heartbeat must hide activity without authorizing takeover")
	}
	for _, ended := range []bool{false, true} {
		row := active
		row.SharedHolderID = "gs-gen-2"
		if ended {
			row.EndedAt = stampFor(now)
		} else {
			row.HostStopped = true
		}
		if row.HostMayRun(alive) || harnessRunning(row, now) || DeriveSessionLifecycle(row, false, now) == SessionActiveOn {
			t.Fatalf("sibling held inactive child live: %+v", row)
		}
		row.SharedHolderID = ""
		if !row.HostMayRun(alive) {
			t.Fatal("dedicated live PID lost its takeover fence")
		}
	}
	if closed := registrationClosedAt(active, stampFor(now)); closed.SharedHolderID != "" || closed.HostPID != 0 || !closed.HostStopped {
		t.Fatalf("closed projection retained a process: %+v", closed)
	}
}

func TestSharedHostPageProcessWatch(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	now := func() time.Time { return testNow }
	pages := newPageFake()
	for _, id := range []string{"shared", "dedicated"} {
		reg := Registration{ReplyID: id, Project: project, Harness: "pi", Hosted: true, HostPID: os.Getpid(),
			HeartbeatAt: stampFor(testNow.Add(-2 * LiveWindow))}
		if id == "shared" {
			reg.SharedHolderID = "gs-gen-1"
		}
		writeTestReg(t, dir, reg)
		pages.setPage(id, PageContent{WatchPIDs: []int{os.Getpid() + 1}})
	}
	index := NewIndex(IndexOptions{Dir: dir, Source: pages, Now: now, OwnedLive: func(string) bool { return true }})
	t.Cleanup(index.Close)
	index.Refresh()
	index.Settle()
	r := pageReader{dir: dir, index: index, source: pages, entries: newEntryFiles(), snapshots: &SnapshotCache{}, now: now}
	for _, id := range []string{"shared", "dedicated"} {
		view, inputs, ok := r.readSession(id)
		if !ok || !view.ProcessRunning || !slices.Contains(inputs.pids, os.Getpid()+1) ||
			slices.Contains(inputs.pids, os.Getpid()) != (id == "dedicated") {
			t.Fatalf("%s page ok=%v running=%v watched=%v", id, ok, view.ProcessRunning, inputs.pids)
		}
	}
}

func TestSharedHostMetrics(t *testing.T) {
	trace, table, _, list := traceFixture()
	// Two virtual children report the same shared process. The remaining
	// dedicated holder retains its own sample.
	rows := []wsholder.Info{
		{ID: "gs-gen-1", PID: 4301, Child: &wsholder.ChildStatus{PID: 4301}},
		{ID: "gs-gen-2", PID: 4301, Child: &wsholder.ChildStatus{PID: 4301}},
		list[1],
	}
	got := trace.sample(rows, 4300, 4301)
	if len(got.Holders) != 1 || got.Holders[list[1].ID].RSS == 0 || len(table.asks) != 1 ||
		!slices.Equal(table.asks[0], []int{4400}) {
		t.Fatalf("samples=%v roots=%v", got.Holders, table.asks)
	}
}
