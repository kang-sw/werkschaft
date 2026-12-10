package wsagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Retain the real Claude transport and deletion implementation; only the
// discard boundary is instrumented to prove process-exit ordering.
type lifecycleDiscardBackend struct {
	ClaudeBackend
	mu     sync.Mutex
	calls  int
	before func() error
}

func (b *lifecycleDiscardBackend) DiscardNativeSession(ctx context.Context, spec DiscardSpec) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	if b.before != nil {
		if err := b.before(); err != nil {
			return err
		}
	}
	return b.ClaudeBackend.DiscardNativeSession(ctx, spec)
}
func (b *lifecycleDiscardBackend) count() int { b.mu.Lock(); defer b.mu.Unlock(); return b.calls }

func lifecycleFixture(t *testing.T) (*Runner, *lifecycleDiscardBackend, Record, string) {
	t.Helper()
	b := &lifecycleDiscardBackend{}
	r := NewRunner(Options{Dir: t.TempDir(), Log: &logBuffer{}, Backends: map[string]BackendRegistration{BackendClaude: {Backend: b}}})
	rec := Record{ReplyID: "discardchild", Backend: BackendClaude, Root: t.TempDir(), WSKey: "discard-key", Parent: &ParentRef{Kind: ParentLead, ReplyID: "external-parent"}, SessionID: "native-child", AccountSlotID: "slot-a", CreatedAt: r.opts.Now().Add(-72 * time.Hour).UTC().Format(time.RFC3339)}
	p := lifecycleArtifact(t, r, rec)
	return r, b, rec, p
}
func lifecycleArtifact(t *testing.T, r *Runner, rec Record) string {
	t.Helper()
	p := filepath.Join(r.managedSlotsRoot(), BackendClaude, "slot-a", "projects", "-repo", rec.SessionID+".jsonl")
	writeDiscardFile(t, p)
	return p
}
func lifecyclePersisted(t *testing.T, r *Runner, id string, want bool) Record {
	t.Helper()
	rec, err := readRecord(wsdashboard.SessionDir(r.opts.Dir, id))
	if err != nil {
		t.Fatal(err)
	}
	if (rec.NativeDiscardedAt != "") != want {
		t.Fatalf("persisted discard stamp=%q, want present=%v", rec.NativeDiscardedAt, want)
	}
	return rec
}

func TestNativeDiscardLifecycleHelperGuards(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"nil runner", "nil record", "lead", "holder", "stamped", "unsupported", "empty session", "empty root", "draining"} {
		t.Run(mode, func(t *testing.T) {
			r, b, rec, p := lifecycleFixture(t)
			now := r.opts.Now()
			var target *Record = &rec
			switch mode {
			case "nil runner":
				r = nil
			case "nil record":
				target = nil
			case "lead":
				rec.Lead = true
			case "holder":
				rec.HolderID = "still-running"
			case "stamped":
				rec.NativeDiscardedAt = now.UTC().Format(time.RFC3339)
			case "unsupported":
				rec.Backend = BackendPi
			case "empty session":
				rec.SessionID = ""
			case "empty root":
				r.opts.Dir = ""
			case "draining":
				r.rememberDeadBinding(rec, rec.Root, rec.Root, deadCheckoutRefusal(rec.Root), true)
			}
			got := r.discardChildNativeSession(target, now)
			if got != (mode == "empty session") {
				t.Fatalf("changed=%v", got)
			}
			if b.count() != 0 {
				t.Fatal("guard invoked backend")
			}
			assertDiscardPresent(t, p)
			if mode == "empty session" && rec.NativeDiscardedAt == "" {
				t.Fatal("empty session was not marked complete")
			}
		})
	}
}

func TestNativeDiscardLifecycleStartupPaths(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"closeAtStart", "expiry", "dead"} {
		t.Run(mode, func(t *testing.T) {
			r, b, rec, p := lifecycleFixture(t)
			switch mode {
			case "closeAtStart":
				if !r.closeAtStart(rec) {
					t.Fatal("close failed")
				}
			case "expiry":
				r.opts.ChildWaitingDays = 2
				if open := r.expireBeforeServing([]Record{rec}, nil); len(open) != 0 {
					t.Fatalf("not expired: %+v", open)
				}
			case "dead":
				r.closeDeadAtStart(rec, deadCheckoutRefusal(rec.Root), resolvedAgentBinding{root: rec.Root, cwd: rec.Root})
			}
			assertDiscardMissing(t, p)
			got := lifecyclePersisted(t, r, rec.ReplyID, true)
			r.mu.Lock()
			summary := r.closedIndex[rec.ReplyID]
			r.mu.Unlock()
			if summary.nativeDiscardedAt != got.NativeDiscardedAt {
				t.Fatal("closed summary lost discard stamp")
			}
			if got.ClosedAt == "" || b.count() != 1 {
				t.Fatalf("not closed exactly once: %+v calls=%d", got, b.count())
			}
		})
	}
}

func TestNativeDiscardLifecycleDeferredStartupHolder(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"success", "failure", "incomplete"} {
		t.Run(mode, func(t *testing.T) {
			r, b, rec, p := lifecycleFixture(t)
			hosts := newFakeHolders(t)
			r.opts.Holders = hosts
			holder := hosts.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendClaude, ReplyID: rec.ReplyID})
			rec.HolderID = holder
			if mode != "success" {
				hosts.set(func() {
					hosts.stopErr = errors.New("busy")
					if mode == "incomplete" {
						hosts.stopErr = wsholder.ErrUnknownHolderIncomplete
					}
				})
			}
			b.before = func() error {
				hosts.mu.Lock()
				defer hosts.mu.Unlock()
				if hosts.holders[holder] != nil {
					return errors.New("discard before stop")
				}
				return nil
			}
			if !r.closeAtStart(rec) {
				t.Fatal("close failed")
			}
			assertDiscardPresent(t, p)
			lifecyclePersisted(t, r, rec.ReplyID, false)
			hosts.Scan()
			r.holdersScanned(nil)
			if mode != "success" {
				assertDiscardPresent(t, p)
				got := lifecyclePersisted(t, r, rec.ReplyID, false)
				if got.HolderID != holder || b.count() != 0 {
					t.Fatal("failed stop lost fence or discarded")
				}
			} else {
				assertDiscardMissing(t, p)
				if got := lifecyclePersisted(t, r, rec.ReplyID, true); got.HolderID != "" {
					t.Fatal("stopped holder retained")
				}
			}
		})
	}
}

// A failed stop leaves an intentionally live process, so its transcript must
// survive even though closing the conversation itself succeeds.
type lifecycleHeldProcess struct {
	Process
	stopped bool
	err     error
}

func (p *lifecycleHeldProcess) Close() error {
	if p.err == nil {
		p.stopped = true
	}
	return p.err
}
func (p *lifecycleHeldProcess) HolderInfo() (string, int, bool) { return "holder", 123, true }
func (p *lifecycleHeldProcess) HolderKilled() bool              { return false }
func (p *lifecycleHeldProcess) ReplayUntil(uint64, uint64)      {}
func (p *lifecycleHeldProcess) StopError() error                { return p.err }
func (p *lifecycleHeldProcess) Detach() bool                    { return false }

func TestNativeDiscardLifecycleStopDeadHolder(t *testing.T) {
	t.Parallel()
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			r, b, rec, path := lifecycleFixture(t)
			rec.HolderID, rec.HostPID, rec.HolderSeq = "holder", 123, 7
			stampClosed(&rec, r.opts.Now())
			c := &conv{r: r, rec: rec, dir: wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), closed: true}
			p := &lifecycleHeldProcess{}
			if fail {
				p.err = errors.New("stop refused")
			}
			b.before = func() error {
				if !p.stopped {
					return errors.New("process still running")
				}
				return nil
			}
			got, persisted := c.stopDeadHolder(p, p, rec)
			if !persisted {
				t.Fatal("closure not persisted")
			}
			if fail {
				assertDiscardPresent(t, path)
				lifecyclePersisted(t, r, rec.ReplyID, false)
				if got.HolderID != "holder" || b.count() != 0 {
					t.Fatal("failed stop discarded or forgot holder")
				}
			} else {
				assertDiscardMissing(t, path)
				lifecyclePersisted(t, r, rec.ReplyID, true)
				if got.HolderID != "" || got.HostPID != 0 || got.HolderSeq != 0 {
					t.Fatal("holder fence not cleared")
				}
			}
		})
	}
}

func TestNativeDiscardLifecycleFinalizeDeadHolders(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"present", "absent", "failed"} {
		t.Run(mode, func(t *testing.T) {
			r, b, rec, path := lifecycleFixture(t)
			hosts := newFakeHolders(t)
			r.opts.Holders = hosts
			rec.HolderID = hosts.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendClaude, ReplyID: rec.ReplyID})
			closeDeadRecord(&rec, r.opts.Now(), deadCheckoutRefusal(rec.Root))
			if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
				t.Fatal(err)
			}
			r.loadClosed(rec)
			r.rememberDeadBinding(rec, rec.Root, rec.Root, deadCheckoutRefusal(rec.Root), true)
			var listed []wsholder.Info
			if mode != "absent" {
				listed = []wsholder.Info{{ID: rec.HolderID}}
			} else {
				if err := hosts.Stop(rec.HolderID); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "failed" {
				hosts.set(func() { hosts.stopErr = errors.New("busy") })
			}
			b.before = func() error {
				hosts.mu.Lock()
				defer hosts.mu.Unlock()
				if hosts.holders[rec.HolderID] != nil {
					return errors.New("still running")
				}
				return nil
			}
			r.finalizeDeadHolders([]Record{rec}, listed)
			if mode == "failed" {
				assertDiscardPresent(t, path)
				lifecyclePersisted(t, r, rec.ReplyID, false)
				if b.count() != 0 {
					t.Fatal("failed stop discarded")
				}
			} else {
				assertDiscardMissing(t, path)
				got := lifecyclePersisted(t, r, rec.ReplyID, true)
				if got.HolderID != "" {
					t.Fatal("holder retained")
				}
			}
		})
	}
}

func TestNativeDiscardLifecycleUnattachedDeadHolder(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"success", "failure", "unknown before scan", "unknown after scan", "no manager"} {
		t.Run(mode, func(t *testing.T) {
			r, b, rec, path := lifecycleFixture(t)
			hosts := newFakeHolders(t)
			r.opts.Holders = hosts
			rec.HolderID = hosts.add(holderSession{Kind: holderKindAgentWorker, Backend: BackendClaude, ReplyID: rec.ReplyID})
			switch mode {
			case "failure":
				hosts.set(func() { hosts.stopErr = errors.New("busy") })
			case "unknown before scan", "unknown after scan":
				if err := hosts.Stop(rec.HolderID); err != nil {
					t.Fatal(err)
				}
			case "no manager":
				r.opts.Holders = nil
			}
			if mode == "unknown after scan" {
				r.markScanned()
			}
			c := &conv{r: r, rec: rec, closed: true}
			got := c.stopUnattachedDeadHolder(rec)
			cleared := mode == "success" || mode == "unknown after scan"
			if (got.HolderID == "") != cleared {
				t.Fatalf("holder=%q", got.HolderID)
			}
			// This primitive only clears the process fence; its caller performs discard.
			if b.count() != 0 {
				t.Fatal("primitive discarded before caller committed closure")
			}
			assertDiscardPresent(t, path)
		})
	}
}

func TestNativeDiscardLifecycleDrainClosedProcess(t *testing.T) {
	t.Parallel()
	r, b, rec, path := lifecycleFixture(t)
	closeDeadRecord(&rec, r.opts.Now(), deadCheckoutRefusal(rec.Root))
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
		t.Fatal(err)
	}
	r.loadClosed(rec)
	r.rememberDeadBinding(rec, rec.Root, rec.Root, deadCheckoutRefusal(rec.Root), true)
	if err := wsdashboard.WriteRegistration(r.opts.Dir, registration(rec, r.opts.Now())); err != nil {
		t.Fatal(err)
	}
	regPath := filepath.Join(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), "registration.json")
	// Give a rewrite a deterministic observable mtime, independent of FS resolution.
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(regPath, old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(regPath)
	if err != nil {
		t.Fatal(err)
	}
	c := &conv{r: r, rec: rec, dir: wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), closed: true}
	events := make(chan Event)
	done := make(chan struct{})
	// An unbuffered send proves the drain consumed an event while the stream
	// remains open. Only closure of the producer stream permits deletion.
	go func() { c.drainClosedProcess(events); close(done) }()
	var once sync.Once
	finish := func() { once.Do(func() { close(events) }) }
	t.Cleanup(func() { finish(); wstestutil.WaitSignal(t, "drain joined", done) })
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer timer.Stop()
	select {
	case events <- Event{}:
	case <-timer.C:
		t.Fatal("drain did not receive event")
	}
	assertDiscardPresent(t, path)
	if b.count() != 0 {
		t.Fatal("open event stream discarded")
	}
	finish()
	wstestutil.WaitSignal(t, "closed process drained", done)
	assertDiscardMissing(t, path)
	lifecyclePersisted(t, r, rec.ReplyID, true)
	after, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(regPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || !beforeInfo.ModTime().Equal(afterInfo.ModTime()) {
		t.Fatal("drain rewrote registration")
	}
}

func TestNativeDiscardLifecycleHeldChildClose(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"closeOne", "closeCascade", "dead binding", "holderless dead binding", "transient", "failed holder stop"} {
		t.Run(mode, func(t *testing.T) {
			h, _ := configureHeldWorkerHarness(t)
			registration := h.opts.Backends[BackendClaude]
			original := registration.Backend.(ClaudeBackend)
			b := &lifecycleDiscardBackend{ClaudeBackend: original}
			registration.Backend = b
			h.opts.Backends[BackendClaude] = registration
			h.start()
			worker, holder := spawnRecoveryWorker(t, h)
			id := worker.ID
			eventually(t, "native child identity", func() bool { return h.record(id).SessionID != "" })
			rec := h.record(id)
			path := lifecycleArtifact(t, h.runner, rec)
			b.before = func() error {
				h.holders.mu.Lock()
				defer h.holders.mu.Unlock()
				if h.holders.holders[holder] != nil {
					return errors.New("discard before process stop")
				}
				if mode == "transient" {
					return errors.New("temporary file lock")
				}
				return nil
			}
			if mode == "failed holder stop" {
				h.holders.set(func() { h.holders.stopErr = errors.New("busy") })
				t.Cleanup(func() { h.holders.set(func() { h.holders.stopErr = nil }); _ = h.holders.Stop(holder) })
				_, err := h.runner.closeOne(id)
				if err != nil && !errors.Is(err, errHolderNotEnded) {
					t.Fatal(err)
				}
				assertDiscardPresent(t, path)
				got := lifecyclePersisted(t, h.runner, id, false)
				if got.HolderID == "" || b.count() != 0 {
					t.Fatal("failed stop discarded or lost holder fence")
				}
				return
			}
			switch mode {
			case "closeOne", "transient":
				if _, err := h.runner.closeOne(id); err != nil {
					t.Fatal(err)
				}
			case "closeCascade":
				if _, err := h.runner.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
			case "dead binding", "holderless dead binding":
				if mode == "holderless dead binding" {
					if _, err := h.runner.Stop(id); err != nil {
						t.Fatal(err)
					}
				}
				c := h.runner.conv(id)
				var closeErr error
				c.do(func() { closeErr = c.closeDeadBinding(deadCheckoutRefusal(h.root)) })
				if closeErr != nil {
					t.Fatal(closeErr)
				}
			}
			if mode == "transient" {
				assertDiscardPresent(t, path)
				lifecyclePersisted(t, h.runner, id, false)
				b.mu.Lock()
				b.before = nil
				b.mu.Unlock()
				// Retry proves that a transient lifecycle failure retains the native
				// identity needed by the periodic sweep backstop.
				if n := h.runner.SweepClosedNativeDiscards(context.Background()); n != 1 {
					t.Fatalf("retry discarded=%d", n)
				}
				if n := h.runner.SweepClosedNativeDiscards(context.Background()); n != 0 || b.count() != 2 {
					t.Fatalf("repeat discarded=%d calls=%d", n, b.count())
				}
			}
			assertDiscardMissing(t, path)
			lifecyclePersisted(t, h.runner, id, true)
			want := 1
			if mode == "transient" {
				want = 2
			}
			if b.count() != want {
				t.Fatalf("discard calls=%d want=%d", b.count(), want)
			}
		})
	}
}

// Keep the direct fake backend's delivery protocol while adding the optional
// discard capability used by the production expiry and close paths.
type lifecycleDirectBackend struct {
	Backend
	discard *lifecycleDiscardBackend
}

func (b lifecycleDirectBackend) DiscardNativeSession(ctx context.Context, spec DiscardSpec) error {
	return b.discard.DiscardNativeSession(ctx, spec)
}

func TestNativeDiscardLifecycleRuntimeSubtree(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"expiry", "closeCascade"} {
		t.Run(mode, func(t *testing.T) {
			clk := newTestClock()
			b := &lifecycleDiscardBackend{}
			h, _ := agentHarness(t, func(o *Options) {
				o.Now = clk.Now
				o.ChildWaitingDays = 2
				o.heartbeat = time.Hour
				reg := o.Backends[suiteBackend]
				reg.Backend = lifecycleDirectBackend{Backend: reg.Backend, discard: b}
				o.Backends[suiteBackend] = reg
			})
			a, child := settledPair(t, h)
			paths := map[string]string{}
			for _, id := range []string{a, child} {
				c := h.runner.conv(id)
				c.do(func() { c.update(func(rec *Record) { rec.SessionID = "native-" + id }) })
				paths[id] = lifecycleArtifact(t, h.runner, h.record(id))
			}
			clk.advance(3 * day)
			if mode == "expiry" {
				if !h.runner.expire(a) {
					t.Fatal("quiet subtree was not retired")
				}
			} else {
				if _, err := h.runner.CloseConversation(a); err != nil {
					t.Fatal(err)
				}
			}
			for _, id := range []string{a, child} {
				assertDiscardMissing(t, paths[id])
				lifecyclePersisted(t, h.runner, id, true)
			}
			if b.count() != 2 {
				t.Fatalf("discard calls=%d", b.count())
			}

		})
	}
}

func TestNativeDiscardLifecycleSharedReferences(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"open other slot", "parked", "holder", "cold grace lead", "startup inventory", "expired lead", "own record", "other backend", "other session"} {
		t.Run(mode, func(t *testing.T) {
			r, b, rec, path := lifecycleFixture(t)
			other := rec
			other.ReplyID = "other"
			other.AccountSlotID = "slot-b"
			other.ClosedAt = r.opts.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
			switch mode {
			case "open other slot":
				r.convs[other.ReplyID] = &conv{rec: other}
			case "startup inventory":
				r.nativeDiscardStartup = []Record{other}
			default:
				switch mode {
				case "parked":
					r.parked = map[string]bool{other.ReplyID: true}
				case "holder":
					other.HolderID = "running-holder"
				case "cold grace lead", "expired lead":
					other.Lead = true
				case "own record":
					other.ReplyID = rec.ReplyID
					other.Lead = true
				case "other backend":
					other.Backend = BackendCodex
					other.Lead = true
				case "other session":
					other.SessionID = "unrelated"
					other.Lead = true
				}
				if mode == "expired lead" {
					other.ClosedAt = r.opts.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
				}
				if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, other.ReplyID), other); err != nil {
					t.Fatal(err)
				}
				r.loadClosed(other)
				if mode == "cold grace lead" {
					delete(r.closed, other.ReplyID)
				}
			}
			protected := mode == "open other slot" || mode == "parked" || mode == "holder" || mode == "cold grace lead" || mode == "startup inventory"
			if changed := r.discardChildNativeSession(&rec, r.opts.Now()); changed == protected {
				t.Fatalf("changed=%v protected=%v", changed, protected)
			}
			if protected {
				assertDiscardPresent(t, path)
				if b.count() != 0 {
					t.Fatal("protected reference reached backend")
				}
			} else {
				assertDiscardMissing(t, path)
			}
		})
	}
}
