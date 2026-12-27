package wsdashboard

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstasks"
)

// The daemon's real holder manager has the optional capability.
var _ taskHolderHost = (*holderhub.Hub)(nil)

// taskListOnlyHolders fails the test when the snapshot route lists holders,
// because List can write.
type taskListOnlyHolders struct {
	HolderHost
	t *testing.T
}

func (h taskListOnlyHolders) List() wsholder.Listing {
	h.t.Error("the task manager called List")
	return wsholder.Listing{}
}

type taskFakeHolders struct {
	taskListOnlyHolders
	listing   wsholder.Listing
	shared    []int
	snapshots int
}

func (h *taskFakeHolders) Snapshot() wsholder.Listing { h.snapshots++; return h.listing }
func (h *taskFakeHolders) SharedProcessPIDs() []int   { return h.shared }

type taskFakeExec struct {
	ComposerExecService
	rows []execjob.HostedJobRow
}

func (e taskFakeExec) RunningRows() []execjob.HostedJobRow { return e.rows }

// bindTaskExec stores the service without the composer's background loop.
func bindTaskExec(d *Daemon, svc ComposerExecService) { d.composer.svc.Store(&svc) }

type taskLockService struct {
	wakeLockService
	projections int
}

func (s *taskLockService) LockProjection() *wslockview.Projector {
	s.projections++
	return s.p
}

func bindTaskLocks(d *Daemon, svc LockService) { d.lockService.Store(&svc) }

func taskSession(kind string) json.RawMessage {
	return json.RawMessage(`{"kind":"` + kind + `"}`)
}

func runningChild(pid, payload int) *wsholder.ChildStatus {
	return &wsholder.ChildStatus{State: "running", PID: pid, PayloadPID: payload}
}

func TestTaskAttributionAgents(t *testing.T) {
	listing := wsholder.Listing{Holders: []wsholder.Info{
		{ID: "lead", PID: 10, Session: taskSession("lead"), Child: runningChild(11, 0)},
		{ID: "worker", PID: 20, Session: taskSession("agent-worker"), Child: runningChild(20, 0)},
		{ID: "core", PID: 30, Session: taskSession("agent-worker"), Child: runningChild(30, 0)},
		{ID: "ended", Session: taskSession("pi-worker"), Child: &wsholder.ChildStatus{State: "exited"}},
		{ID: "job", PID: 40, Session: taskSession("exec"), Child: runningChild(40, 0)},
		{ID: "terminal", PID: 50, Session: taskSession("terminal"), Child: runningChild(50, 0)},
		{ID: "unnamed", PID: 60},
		{ID: "older", PID: 70, Session: taskSession("pi-worker"), Child: runningChild(71, 0)},
		{ID: "stale", PID: 80, Session: taskSession("pi-worker"), Child: &wsholder.ChildStatus{State: "exited", PID: 81}},
	}}
	pids, degraded := taskAgents(listing, []int{30})
	if want := []int{10, 11, 20, 70, 71, 80}; !reflect.DeepEqual(pids, want) || degraded {
		t.Fatalf("agents=%v degraded=%v, want %v", pids, degraded, want)
	}
	listing.Holders[0].Child = nil
	if pids, degraded = taskAgents(listing, []int{30}); !reflect.DeepEqual(pids, []int{10, 20, 70, 71, 80}) || !degraded {
		t.Fatalf("detached agent: %v degraded=%v", pids, degraded)
	}
	if _, degraded = taskAgents(wsholder.Listing{Incomplete: true}, nil); !degraded {
		t.Fatal("an incomplete listing reads as complete")
	}
}

func TestTaskAttributionJobs(t *testing.T) {
	identity := wslock.Identity{PID: 500, Start: 77, Domain: "domain-a"}
	members := map[int]uint64{501: 78}
	domains := []wslock.TaskDomain{
		{Attempt: "domain-a", Identity: identity, Members: members},
		{Attempt: "domain-remote", Identity: wslock.Identity{PID: 900, Start: 1}, Members: map[int]uint64{901: 1}, Degraded: true},
		{Attempt: "domain-a2", Identity: wslock.Identity{PID: 910, Start: 1}, Degraded: true},
	}
	for _, tc := range []struct {
		name  string
		row   execjob.HostedJobRow
		child *wsholder.ChildStatus
		want  wstasks.Job // on Unix
	}{
		{"plain", execjob.HostedJobRow{PID: 100}, runningChild(100, 0), wstasks.Job{PID: 100}},
		{"no holder", execjob.HostedJobRow{PID: 100, PayloadPID: 101}, nil, wstasks.Job{PID: 100, PayloadPID: 101}},
		{"holder knows first", execjob.HostedJobRow{LockDomain: "waiting"}, runningChild(100, 101), wstasks.Job{PID: 100, PayloadPID: 101}},
		{"holder saw the exit", execjob.HostedJobRow{PID: 100, PayloadPID: 101}, &wsholder.ChildStatus{State: "exited"}, wstasks.Job{}},
		{"shared controller", execjob.HostedJobRow{PID: 30, PayloadPID: 101}, runningChild(30, 101), wstasks.Job{PayloadPID: 101}},
		{"local lock", execjob.HostedJobRow{PID: 100, PayloadPID: 501, LockDomain: "domain-a"}, runningChild(100, 501),
			wstasks.Job{PID: 100, PayloadPID: 501, SessionID: 500, LeaderStart: 77}},
		{"remote lock", execjob.HostedJobRow{PID: 100, PayloadPID: 901, LockDomain: "domain-remote", LockProfile: "box"}, runningChild(100, 901), wstasks.Job{PID: 100}},
		{"remote probe", execjob.HostedJobRow{PID: 100, PayloadPID: 901, ProbeProfile: "box"}, nil, wstasks.Job{PID: 100}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.row.ID, tc.row.HolderID, tc.want.ID = "exec_a", "holder-a", "exec_a"
			var listing wsholder.Listing
			if tc.child != nil {
				listing.Holders = []wsholder.Info{{ID: "other", Child: runningChild(7, 8)}, {ID: "holder-a", Child: tc.child}}
			}
			jobs, degraded := taskJobs("linux", []execjob.HostedJobRow{tc.row}, listing, []int{30}, domains)
			if !reflect.DeepEqual(jobs, []wstasks.Job{tc.want}) || degraded {
				t.Fatalf("unix job=%+v degraded=%v, want %+v", jobs, degraded, tc.want)
			}
			// Windows proves membership by job object and never by session id.
			if tc.want.SessionID != 0 {
				tc.want.SessionID, tc.want.LeaderStart, tc.want.Members = 0, 0, members
			}
			jobs, _ = taskJobs("windows", []execjob.HostedJobRow{tc.row}, listing, []int{30}, domains)
			if !reflect.DeepEqual(jobs, []wstasks.Job{tc.want}) {
				t.Fatalf("windows job=%+v, want %+v", jobs, tc.want)
			}
		})
	}
	// Only a domain that a running job uses can degrade the answer.
	if _, degraded := taskJobs("linux", []execjob.HostedJobRow{{ID: "exec_a", LockDomain: "domain-a2"}}, wsholder.Listing{}, nil, domains); !degraded {
		t.Fatal("a degraded domain reads as complete")
	}
}

func TestTaskAttributionHooks(t *testing.T) {
	newHolders := func() *taskFakeHolders {
		return &taskFakeHolders{taskListOnlyHolders: taskListOnlyHolders{t: t}, shared: []int{30},
			listing: wsholder.Listing{Holders: []wsholder.Info{{ID: "lead", PID: 10, Session: taskSession("lead"), Child: runningChild(10, 0)}}}}
	}
	rows := []execjob.HostedJobRow{{ID: "exec_a", PID: 100}}

	t.Run("all", func(t *testing.T) {
		d, locks := &Daemon{holders: newHolders()}, &taskLockService{}
		bindTaskExec(d, taskFakeExec{rows: rows})
		bindTaskLocks(d, locks)
		want := wstasks.Attribution{Shared: []int{30}, Agents: []int{10}, Jobs: []wstasks.Job{{ID: "exec_a", PID: 100}}}
		if got := d.taskAttribution(); !reflect.DeepEqual(got, want) || locks.projections != 0 {
			t.Fatalf("got %+v with %d lock reads, want %+v", got, locks.projections, want)
		}
		// A local lock job asks for domains once, and a remote one never does.
		bindTaskExec(d, taskFakeExec{rows: []execjob.HostedJobRow{{ID: "a", LockDomain: "x", LockProfile: "box"}}})
		if d.taskAttribution(); locks.projections != 0 {
			t.Fatal("a remote job read the local locks")
		}
		p, err := wslockview.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		locks.p = p
		bindTaskExec(d, taskFakeExec{rows: []execjob.HostedJobRow{{ID: "a", LockDomain: "x"}, {ID: "b", LockDomain: "y"}}})
		if got := d.taskAttribution(); locks.projections != 1 || len(got.Jobs) != 2 {
			t.Fatalf("lock reads=%d attribution=%+v", locks.projections, got)
		}
	})
	t.Run("none", func(t *testing.T) {
		if got, want := (&Daemon{}).taskAttribution(), (wstasks.Attribution{Degraded: true}); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("holders without the capability", func(t *testing.T) {
		d := &Daemon{holders: taskListOnlyHolders{t: t}}
		bindTaskExec(d, taskFakeExec{rows: rows})
		if got := d.taskAttribution(); !got.Degraded || got.Agents != nil || len(got.Jobs) != 1 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("exec without the capability", func(t *testing.T) {
		d := &Daemon{holders: newHolders()}
		bindTaskExec(d, struct{ ComposerExecService }{})
		if got := d.taskAttribution(); !got.Degraded || len(got.Agents) != 1 || got.Jobs != nil {
			t.Fatalf("got %+v", got)
		}
	})
}
