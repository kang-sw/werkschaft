package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type recoveryFixture struct {
	hub        *Hub
	client     *core.Client
	generation *generation
	process    *process
	entry      *entry
	id         string
	bound      atomic.Pointer[execjob.Hosted]
}

func newRecoveryFixture(t *testing.T) *recoveryFixture {
	t.Helper()
	f := &recoveryFixture{}
	exited := make(chan struct{}, 16)
	var processes chan *process
	f.hub, _, f.client, f.generation, processes, _ = fixture(t, func(d wsholder.Descriptor, e wsholder.Exit) error {
		if hosted := f.bound.Load(); hosted != nil {
			return hosted.HolderGoneDurable(d, e)
		}
		exited <- struct{}{}
		return errors.New("hosted exec store is not ready")
	})
	f.hub.AddSink(recoverySink{&f.bound})
	f.id = reserve(t, f.hub, f.generation, "exec")
	f.entry = entryOf(f.hub, f.id)
	f.hub.mu.Lock()
	f.client = f.entry.clientLocked()
	f.hub.mu.Unlock()
	f.hub.mu.Lock()
	f.entry.launch.Session = json.RawMessage(`{"kind":"exec","exec_id":"exec_recovery-retry-fixture"}`)
	f.hub.mu.Unlock()
	spawn(t, f.hub, f.id)
	f.process = <-processes
	for _, out := range []struct {
		stream string
		text   string
	}{{"stdout", "exact stdout\n"}, {"stderr", "exact stderr\n"}} {
		writer := f.process.write
		if out.stream == "stderr" {
			writer = f.process.errWrite
		}
		if _, err := writer.Write([]byte(out.text)); err != nil {
			t.Fatal(err)
		}
	}
	f.process.finish()
	wstestutil.WaitSignal(t, "initial exit refused before store", exited)
	// Discovery is not under test: this fixture uses a synthetic generation PID.
	f.hub.opts.Core = nil
	return f
}
func (f *recoveryFixture) open(t *testing.T, holders execjob.HostedHolders, onRunning func()) *execjob.Hosted {
	t.Helper()
	dir := t.TempDir()
	store, err := execjob.OpenHostedStore(filepath.Join(dir, "exec.db"))
	if err != nil {
		t.Fatal(err)
	}
	row := execjob.HostedJobRow{ID: "exec_recovery-retry-fixture", Owner: "lead", HolderID: f.id, State: execjob.HostedRunning}
	if err = store.Put(row); err != nil {
		t.Fatal(err)
	}
	h, err := execjob.NewHosted(execjob.HostedOptions{Holders: holders, Store: store, Sessions: recoverySessions{}, ExitDir: filepath.Join(dir, "exits"), RetireRetryMin: time.Millisecond, RetireRetryMax: 4 * time.Millisecond, OnRunning: onRunning})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	f.bound.Store(h)
	return h
}
func (f *recoveryFixture) requireRecovered(t *testing.T, h *execjob.Hosted) {
	t.Helper()
	wstestutil.WaitSignal(t, "recovered holder Ack worker joined", f.entry.workerDone)
	view, tail, err := h.Tail("lead", "exec_recovery-retry-fixture", 4096)
	if err != nil || view.State != execjob.HostedExited || view.ExitCode == nil || *view.ExitCode != 7 {
		t.Fatalf("terminal view=%+v err=%v", view, err)
	}
	for stream, want := range map[execjob.Stream]string{execjob.StreamStdout: "exact stdout\n", execjob.StreamStderr: "exact stderr\n"} {
		if string(view.Tails[stream]) != want || view.Written[stream] != int64(len(want)) {
			t.Fatalf("%s tail=%q written=%d want=%q", stream, view.Tails[stream], view.Written[stream], want)
		}
	}
	if tail.Written != int64(len("exact stdout\nexact stderr\n")) {
		t.Fatalf("combined=%+v", tail)
	}
	f.hub.mu.Lock()
	acked, retained := f.entry.status.Acked, f.hub.entries[f.id] != nil
	f.hub.mu.Unlock()
	if !acked || retained {
		t.Fatalf("acked=%v retained=%v", acked, retained)
	}
}

// This adapter injects failures at the HostedHolders recovery boundary and
// delegates successful calls to the real Core attachment and delivery worker.
type retryRecoveryHolders struct {
	*Hub
	recover func(context.Context, string) error
	scan    func()
}

func (h *retryRecoveryHolders) ReplayRestored(ctx context.Context, id string) error {
	return h.recover(ctx, id)
}
func (h *retryRecoveryHolders) Scan() {
	if h.scan != nil {
		h.scan()
	}
	h.Hub.Scan()
}

func TestRecoveryRetriesTransientAttachFailure(t *testing.T) {
	f := newRecoveryFixture(t)
	var calls atomic.Int32
	holder := &retryRecoveryHolders{Hub: f.hub}
	holder.recover = func(ctx context.Context, id string) error {
		if calls.Add(1) <= 2 {
			return errors.New("transient Core Attach failure")
		}
		return f.hub.ReplayRestored(ctx, id)
	}
	h := f.open(t, holder, nil)
	h.Start()
	f.requireRecovered(t, h)
	if calls.Load() != 3 {
		t.Fatalf("recovery calls=%d want 3 (startup, failed reconcile, successful reconcile)", calls.Load())
	}
}

func TestRecoverySettlesHolderVanishedAfterListing(t *testing.T) {
	f := newRecoveryFixture(t)
	terminal := make(chan struct{}, 1)
	holder := &retryRecoveryHolders{Hub: f.hub}
	holder.recover = func(context.Context, string) error {
		f.hub.mu.Lock()
		f.hub.retireEntryLocked(f.entry)
		f.hub.mu.Unlock()
		return wsholder.ErrDetached
	}
	h := f.open(t, holder, func() { terminal <- struct{}{} })
	h.Start()
	wstestutil.WaitSignal(t, "complete census settled vanished holder", terminal)
	view, _, err := h.Tail("lead", "exec_recovery-retry-fixture", 4096)
	if err != nil || view.State != execjob.HostedLost {
		t.Fatalf("vanished view=%+v err=%v", view, err)
	}
	// Gone rows have no remaining recovery gate, so a late durable callback
	// settles without an infinite retry even if its transport disappeared.
	if err = f.hub.opts.OnExit(wsholder.Descriptor{ID: f.id, Session: json.RawMessage(`{"kind":"exec","exec_id":"exec_recovery-retry-fixture"}`)}, wsholder.Exit{}); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryCloseCancelsPendingAttach(t *testing.T) {
	f := newRecoveryFixture(t)
	entered := make(chan struct{})
	holder := &retryRecoveryHolders{Hub: f.hub}
	var calls atomic.Int32
	holder.recover = func(ctx context.Context, _ string) error {
		if calls.Add(1) == 1 {
			return errors.New("first Attach failed")
		}
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	h := f.open(t, holder, nil)
	h.Start()
	wstestutil.WaitSignal(t, "retry Attach is waiting on Hosted context", entered)
	closed := make(chan struct{})
	go func() { defer close(closed); _ = h.Close() }()
	wstestutil.WaitSignal(t, "Hosted.Close canceled and joined pending recovery", closed)
	if calls.Load() != 2 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestReplayRestoredFirstFreshOverflowRetainsInitialCursor(t *testing.T) {
	f := newRecoveryFixture(t)
	gate := newGatedSink(f.id)
	gate.block.Store(true)
	f.hub.AddSink(gate)
	t.Cleanup(gate.release)
	f.hub.mu.Lock()
	oldEpoch := f.entry.status.AttachmentEpoch
	stale := delivery{client: f.client, event: core.Event{Op: "output", ChildID: f.entry.raw, Seq: f.entry.seq + 1, AttachmentEpoch: oldEpoch, Stream: "stdout", Data: []byte("stale")}}
	f.entry.enqueueLocked(stale)
	f.hub.mu.Unlock()
	wstestutil.WaitSignal(t, "old epoch delivery is blocked before fresh Attach", gate.blocked)
	// Fill the entire bounded queue with old-epoch frames. The first fresh
	// replay must overflow before any fresh frame can reach deliverOne.
	f.hub.mu.Lock()
	for i := 0; i < cap(f.entry.queue); i++ {
		if !f.entry.enqueueLocked(stale) {
			f.hub.mu.Unlock()
			t.Fatal("old queue overflowed before being filled")
		}
	}
	f.hub.mu.Unlock()
	overflowed := make(chan struct{})
	var once sync.Once
	f.client.SetEventHandler(func(ev core.Event) {
		f.hub.dispatchEvent(f.generation, f.client, ev)
		if ev.AttachmentEpoch > oldEpoch && ev.Op == "replay_done" {
			f.hub.mu.Lock()
			overflow := f.entry.resyncPending
			f.hub.mu.Unlock()
			if overflow {
				once.Do(func() { close(overflowed) })
			}
		}
	})
	h := f.open(t, f.hub, nil)
	started := make(chan struct{})
	go func() { defer close(started); h.Start() }()
	t.Cleanup(func() { gate.release(); wstestutil.WaitSignal(t, "overflow startup joined", started) })
	wstestutil.WaitSignal(t, "all fresh replay frames overflowed the full old queue", overflowed)
	// The reply reader may dispatch frames before Attach's caller has
	// published its barrier. Join that publication through transportMu.
	f.entry.transportMu.Lock()
	f.hub.mu.Lock()
	recovery := f.entry.recovery
	if recovery == nil || !recovery.reset {
		f.hub.mu.Unlock()
		f.entry.transportMu.Unlock()
		t.Fatal("fresh recovery was already delivered")
	}
	cursor := f.entry.seq
	f.hub.mu.Unlock()
	f.entry.transportMu.Unlock()
	if cursor == 0 {
		t.Fatal("fixture must retain a nonzero pre-store cursor")
	}
	gate.release()
	wstestutil.WaitSignal(t, "startup recovered after initial fresh overflow", started)
	f.requireRecovered(t, h)
}

// A blocked sink keeps replay_done pending after Attach has replied. Closing
// Hosted must cancel that fence wait even while Hub itself remains open.
func TestRecoveryCloseCancelsReplayFence(t *testing.T) {
	f := newRecoveryFixture(t)
	gate := newGatedSink(f.id)
	gate.block.Store(true)
	f.hub.AddSink(gate)
	t.Cleanup(gate.release)
	entered := make(chan struct{})
	holder := &retryRecoveryHolders{Hub: f.hub}
	var calls atomic.Int32
	holder.recover = func(ctx context.Context, id string) error {
		if calls.Add(1) == 1 {
			return fmt.Errorf("first Attach failed")
		}
		close(entered)
		return f.hub.ReplayRestored(ctx, id)
	}
	h := f.open(t, holder, nil)
	h.Start()
	wstestutil.WaitSignal(t, "background retry called real Core recovery", entered)
	wstestutil.WaitSignal(t, "recovery output sink is blocked", gate.blocked)
	closed := make(chan struct{})
	go func() { defer close(closed); _ = h.Close() }()
	wstestutil.WaitSignal(t, "Hosted.Close canceled replay fence without Hub.Close", closed)
	gate.release()
}
