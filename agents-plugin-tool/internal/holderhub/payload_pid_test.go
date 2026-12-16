package holderhub

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestPayloadPIDStatusMergeAndTranslation(t *testing.T) {
	e := &entry{status: core.Status{State: "running", PID: 4321, PayloadPID: 713}}
	e.updateStatusLocked(core.Status{State: "running", PID: 4321})
	if e.status.PayloadPID != 713 || e.status.PID != 4321 {
		t.Fatalf("refresh: %+v", e.status)
	}
	e.updateStatusLocked(core.Status{State: "exited", PayloadPID: 714})
	e.updateStatusLocked(core.Status{State: "running", PID: 4321})
	if e.status.PayloadPID != 714 || e.status.State != "exited" || e.status.PID != 0 {
		t.Fatalf("terminal: %+v", e.status)
	}
	ev := translate(core.Event{Op: "payload_pid", PayloadPID: 713})
	if ev.Event != "payload_pid" || ev.PayloadPID != 713 {
		t.Fatalf("translation: %+v", ev)
	}
}

func TestPayloadPIDOrdinaryReplayDoesNotCompleteRecovery(t *testing.T) {
	h, _, _, g, _, _ := fixture(t, nil)
	id := reserve(t, h, g, "exec")
	e := entryOf(h, id)
	s := &sink{}
	h.AddSink(s)
	h.mu.Lock()
	c := e.clientLocked()
	h.mu.Unlock()
	var epoch uint64
	h.deliverOne(id, e, delivery{client: c, event: core.Event{Op: "payload_pid", PayloadPID: 713}}, &epoch)
	h.deliverOne(id, e, delivery{client: c, event: core.Event{Op: "replay_done"}}, &epoch)
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, ev := range s.events {
		if ev.Event == "exec_replay_done" {
			t.Fatal("ordinary replay released recovery gate")
		}
		if ev.Event == "payload_pid" && ev.PayloadPID == 713 {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("live and replay identity events: %+v", s.events)
	}
}

func TestPayloadPIDAttachRecoveryWithExit(t *testing.T) {
	f := newRecoveryFixture(t)
	// Simulate a missed admission notification: the hub retains identity while Core replay has no PID event.
	f.hub.mu.Lock()
	f.entry.status.PayloadPID = 713
	f.hub.mu.Unlock()
	s := &sink{}
	f.hub.AddSink(s)
	if err := f.hub.ReplayRestored(context.Background(), f.id); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var exit, done bool
	for _, ev := range s.events {
		switch ev.Event {
		case "exit":
			exit = true
			if ev.PayloadPID != 713 {
				t.Fatalf("exit: %+v", ev)
			}
		case "exec_replay_done":
			done = true
			if !exit || ev.PayloadPID != 713 {
				t.Fatalf("recovery fence: %+v, exit=%v", ev, exit)
			}
		}
	}
	if !exit || !done {
		t.Fatalf("recovery events: %+v", s.events)
	}
}

// Inject admission at the real List/replay boundary without replacing either RPC.
type payloadPIDRecoveryHolders struct {
	*Hub
	beforeReplay func()
	afterList    func(wsholder.Listing)
}

func (h *payloadPIDRecoveryHolders) List() wsholder.Listing {
	listing := h.Hub.List()
	h.afterList(listing)
	return listing
}

func (h *payloadPIDRecoveryHolders) ListForStartup(shards bool) wsholder.Listing {
	listing := h.Hub.ListForStartup(shards)
	h.afterList(listing)
	return listing
}

func (h *payloadPIDRecoveryHolders) ReplayRestored(ctx context.Context, id string) error {
	h.beforeReplay()
	return h.Hub.ReplayRestored(ctx, id)
}

type payloadPIDProcess struct {
	core.Process
	admitted <-chan int
}

func (p payloadPIDProcess) PayloadPIDs() <-chan int { return p.admitted }

type payloadPIDRecoverySink struct {
	recoverySink
	oldDelivered chan struct{}
}

func (s payloadPIDRecoverySink) HolderEvent(id string, ev wsholder.Event) {
	s.recoverySink.HolderEvent(id, ev)
	if ev.Event == "payload_pid" {
		s.oldDelivered <- struct{}{}
	}
}

func TestPayloadPIDHostedFreshAttachAfterList(t *testing.T) {
	const payloadPID = 713
	admitted := make(chan int, 1)
	defer close(admitted)
	hub, _, _, g, _, _ := fixture(t, nil, func(o *core.Options) {
		starter := o.Starter
		o.Starter = core.StartFunc(func(ctx context.Context, spec core.SpawnSpec) (core.Process, error) {
			p, err := starter.Start(ctx, spec)
			return payloadPIDProcess{Process: p, admitted: admitted}, err
		})
	})
	id := reserve(t, hub, g, "exec")
	const jobID = "exec_payload-fresh-attach"
	hub.mu.Lock()
	e := hub.entries[id]
	e.launch.Session = json.RawMessage(`{"kind":"exec","exec_id":"exec_payload-fresh-attach"}`)
	hub.mu.Unlock()
	var bound atomic.Pointer[execjob.Hosted]
	oldDelivered := make(chan struct{}, 1)
	hub.AddSink(payloadPIDRecoverySink{recoverySink{&bound}, oldDelivered})
	events := &sink{}
	hub.AddSink(events)
	spawn(t, hub, id)
	// Avoid filesystem rediscovery of the fixture's synthetic generation PID.
	hub.scanMu.Lock()
	hub.opts.Core = nil
	hub.scanMu.Unlock()
	path := filepath.Join(t.TempDir(), "jobs.db")
	store, err := execjob.OpenHostedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	row := execjob.HostedJobRow{ID: jobID, Owner: "lead", Gen: 1, HolderID: id, State: execjob.HostedRunning, PID: 4321, LockDomain: "local"}
	if err := store.Put(row); err != nil {
		t.Fatal(err)
	}
	holders := &payloadPIDRecoveryHolders{Hub: hub}
	hosted, err := execjob.NewHosted(execjob.HostedOptions{Store: store, Holders: holders, Sessions: recoverySessions{}, ExitDir: filepath.Join(t.TempDir(), "exits")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bound.Store(nil); _ = hosted.Close() })
	listed := false
	holders.afterList = func(listing wsholder.Listing) {
		for _, info := range listing.Holders {
			if info.ID == id && info.Child != nil {
				if info.Child.PayloadPID != 0 {
					t.Fatalf("List already saw admission: %+v", info.Child)
				}
				listed = true
			}
		}
	}
	replayed := false
	holders.beforeReplay = func() {
		replayed = true
		if !listed {
			t.Fatal("replay preceded actual zero-PayloadPID List")
		}
		// Hosted.Start has consumed the actual zero-PayloadPID List snapshot.
		view, _, err := hosted.Tail("lead", jobID, 1)
		if err != nil || view.PayloadPID != 0 {
			t.Fatalf("before admission: %+v, %v", view, err)
		}
		admitted <- payloadPID
		// The old epoch's notification reaches the unbound sink before fresh attach.
		wstestutil.WaitSignal(t, "old admission delivered while unbound", oldDelivered)
		view, _, err = hosted.Tail("lead", jobID, 1)
		if err != nil || view.PayloadPID != 0 {
			t.Fatalf("old delivery populated Hosted: %+v, %v", view, err)
		}
		hub.mu.Lock()
		// Discard the old fast path. Only attachRPC merging fresh f.Status can
		// now give exec_replay_done a positive PID; Core does not replay admission.
		e.status.PayloadPID = 0
		hub.mu.Unlock()
		bound.Store(hosted)
	}
	hosted.Start()
	if !replayed {
		t.Fatal("Start did not request recovery replay")
	}
	events.mu.Lock()
	var done []wsholder.Event
	for _, ev := range events.events {
		if ev.Event == "exec_replay_done" {
			done = append(done, ev)
		}
	}
	events.mu.Unlock()
	if len(done) != 1 || done[0].PayloadPID != payloadPID {
		t.Fatalf("actual recovery fences: %+v", done)
	}
	view, _, err := hosted.Tail("lead", jobID, 1)
	if err != nil || view.PayloadPID != payloadPID || view.State != execjob.HostedRunning {
		t.Fatalf("recovered view: %+v, %v", view, err)
	}
	bound.Store(nil)
	if err := hosted.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := execjob.OpenHostedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	rows, err := reopened.Load()
	if err != nil || len(rows) != 1 {
		t.Fatalf("reopened rows: %+v, %v", rows, err)
	}
	if got := rows[0]; got.PayloadPID != payloadPID || got.State != execjob.HostedRunning || got.LockDomain != "local" || got.PID != row.PID {
		t.Fatalf("durable running lock: %+v", got)
	}
}
