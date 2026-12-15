package wsagent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// cancelStartBackend wraps a non-durable backend. While block is set, its
// Start announces entry on entered and then waits for its context alone: it
// has no timeout of its own, so a return proves the runner cancelled it. The
// error it returns is sent on returned. abort fires only at test cleanup, so
// a regression fails the test instead of hanging the runner's Close.
type cancelStartBackend struct {
	Backend
	block    atomic.Bool
	starts   atomic.Int32
	entered  chan struct{}
	returned chan error
	abort    chan struct{}
}

func newCancelStartBackend(inner Backend) *cancelStartBackend {
	b := &cancelStartBackend{Backend: inner, entered: make(chan struct{}, 4), returned: make(chan error, 4), abort: make(chan struct{})}
	b.block.Store(true)
	return b
}

func (b *cancelStartBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	b.starts.Add(1)
	if !b.block.Load() {
		return b.Backend.Start(ctx, spec)
	}
	b.entered <- struct{}{}
	select {
	case <-ctx.Done():
	case <-b.abort:
	}
	err := ctx.Err()
	if err == nil {
		err = errors.New("test cleanup aborted a start the runner never cancelled")
	}
	b.returned <- err
	return nil, err
}

// awaitCancelled waits for the blocked Start to return and requires that it
// returned because its context was cancelled.
func (b *cancelStartBackend) awaitCancelled(t *testing.T) {
	t.Helper()
	var err error
	got := make(chan struct{})
	go func() { err = <-b.returned; close(got) }()
	wstestutil.WaitSignal(t, "the blocked start returned", got)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("the blocked start returned %v, want context.Canceled", err)
	}
}

// shutdownStartFixture is a Claude worker harness (fake holders, parent
// reports, worker and MCP tokens) whose backend start blocks until the runner
// cancels it.
type shutdownStartFixture struct {
	h        *leadHarness
	got      *reports
	backend  *cancelStartBackend
	original BackendRegistration
	id       string
	c        *conv
	before   Record
}

const shutdownDeferredPrompt = "deferred work"

// newShutdownStartFixture spawns a child whose first start is in flight in
// the blocking backend when it returns.
func newShutdownStartFixture(t *testing.T) *shutdownStartFixture {
	t.Helper()
	h, got := workerRecoveryHarness(t, BackendClaude)
	// Swap the registration while no runner reads the shared map.
	h.runner.Close()
	h.holders.restart()
	reg := h.opts.Backends[BackendClaude]
	f := &shutdownStartFixture{h: h, got: got, original: reg, backend: newCancelStartBackend(reg.Backend)}
	reg.Backend = f.backend
	h.opts.Backends[BackendClaude] = reg
	h.startAt("http://127.0.0.1:1")
	// Registered after startAt's Close cleanup, so it runs first.
	t.Cleanup(func() { close(f.backend.abort) })

	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: shutdownDeferredPrompt, Tier: BackendClaude + ".small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	f.id = agentID(res.Address)
	wstestutil.WaitSignal(t, "the child's start entered the backend", f.backend.entered)
	f.c = h.runner.resident(f.id)
	if f.c == nil {
		t.Fatal("the spawned child has no resident conversation")
	}
	worker, mcp := startTokens(h.runner, f.id)
	if !worker || !mcp {
		t.Fatalf("the in-flight start holds worker token=%v MCP token=%v, want both issued", worker, mcp)
	}
	f.before = h.record(f.id)
	return f
}

// startTokens reports whether the runner holds a worker capability token and
// a hosted MCP session token for conversation id.
func startTokens(r *Runner, id string) (worker, mcp bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, worker = r.tokenOf[id]
	_, mcp = r.mcpTokenOf[id]
	return worker, mcp
}

// heldPrompts are the conversation's held inbox entries' texts.
func (f *shutdownStartFixture) heldPrompts(t *testing.T) []string {
	t.Helper()
	held, err := wsinbox.Held(f.c.inbox)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, rec := range held {
		out = append(out, rec.Entry.Text())
	}
	return out
}

// assertDeferred checks a start cancelled by shutdown left the turn unstarted
// rather than failed. The caller has passed a causal barrier: the loop
// finished the kick (quiesce) or the runner's Close returned.
func (f *shutdownStartFixture) assertDeferred(t *testing.T) {
	t.Helper()
	if reps := f.got.list(); len(reps) != 0 {
		t.Fatalf("a deferred start reported to the parent: %+v", reps)
	}
	if msg := f.c.lastError(); msg != "" {
		t.Fatalf("a deferred start set lastErr %q", msg)
	}
	rec := f.h.record(f.id)
	if rec.LastTurn != nil || f.before.LastTurn != nil {
		t.Fatalf("a deferred start settled a turn: before %+v, after %+v", f.before.LastTurn, rec.LastTurn)
	}
	if rec.TurnOpen {
		t.Fatal("a deferred start left the turn open")
	}
	if rec.HolderID != "" || rec.HostPID != 0 || rec.MCPToken != "" {
		t.Fatalf("a deferred start kept holder=%q pid=%d mcp token set=%v", rec.HolderID, rec.HostPID, rec.MCPToken != "")
	}
	if worker, mcp := startTokens(f.h.runner, f.id); worker || mcp {
		t.Fatalf("a deferred start kept worker token=%v MCP token=%v", worker, mcp)
	}
	held := f.heldPrompts(t)
	if len(held) != 1 || !strings.Contains(held[0], shutdownDeferredPrompt) {
		t.Fatalf("held inbox = %q, want the one undrained prompt", held)
	}
}

// TestBeginShutdownCancelsInFlightChildStart: BeginShutdown (the daemon's
// pre-HTTP signal) cancels a child's in-flight non-durable start, and the
// turn is deferred, not failed. A later kick never reaches Start.
func TestBeginShutdownCancelsInFlightChildStart(t *testing.T) {
	t.Parallel()
	f := newShutdownStartFixture(t)
	f.h.runner.BeginShutdown()
	f.backend.awaitCancelled(t)
	f.h.quiesce(f.id)
	f.assertDeferred(t)

	// Send returns once the loop took the inbox change (h.send quiesces), so
	// the kick it caused has run when the count is read.
	f.h.send(f.id, "second")
	if n := f.backend.starts.Load(); n != 1 {
		t.Fatalf("Start calls after a kick while stopping = %d, want 1", n)
	}
	if reps := f.got.list(); len(reps) != 0 {
		t.Fatalf("a kick while stopping reported to the parent: %+v", reps)
	}
}

// TestRunnerCloseCancelsInFlightChildStart: a runner closed without a prior
// BeginShutdown still cancels the in-flight start, so Close's wait for the
// conversation loop never waits out a handshake timeout.
func TestRunnerCloseCancelsInFlightChildStart(t *testing.T) {
	t.Parallel()
	f := newShutdownStartFixture(t)
	closed := make(chan struct{})
	go func() { f.h.runner.Close(); close(closed) }()
	f.backend.awaitCancelled(t)
	wstestutil.WaitSignal(t, "the runner's Close returned", closed)
	f.assertDeferred(t)
}

// resumeOnSuccessor closes the fixture's runner and opens the next daemon's
// runner on the same directory, gated on serving like a daemon start. No
// start happens before serving opens; then the child launches on the
// ordinary backend, submits its deferred prompt, and completes the turn with
// exactly one attributed child mail.
func (f *shutdownStartFixture) resumeOnSuccessor(t *testing.T) {
	t.Helper()
	h := f.h
	h.runner.Close()
	h.holders.restart()
	h.opts.Backends[BackendClaude] = f.original
	launches := h.holders.opCount("launch")

	h.runner = NewRunner(h.opts)
	h.runner.SetEndpoint("http://127.0.0.1:1")
	t.Cleanup(h.runner.Close)
	serving := make(chan struct{})
	started := make(chan struct{})
	go func() { h.runner.StartForPublication(func(string, string) {}, serving); close(started) }()
	wstestutil.WaitSignal(t, "StartForPublication returned before serving", started)
	wait(t, "the successor's holder scan", h.runner.rejoined)
	h.quiesce(f.id)
	// Causal barrier: the holder scan finished (rejoined) and the loop ran a
	// step (quiesce), so the processless kick has either started or been
	// deferred to serving.
	if n := h.holders.opCount("launch"); n != launches {
		t.Fatalf("the successor launched %d holders before serving opened", n-launches)
	}

	close(serving)
	holder := h.holder(f.id)
	h.holders.out(holder, stateLine(HarnessRunning), initLine("claude-s1", "dontAsk"))
	wstestutil.Wait(t, "the deferred prompt submitted on the successor", func() (bool, string) {
		for _, line := range h.holders.inputs(holder, "user") {
			if strings.Contains(line, shutdownDeferredPrompt) {
				return true, ""
			}
		}
		return false, "inputs: " + strings.Join(h.holders.inputs(holder, ""), "\n")
	})
	wstestutil.Wait(t, "the successor's turn open", func() (bool, string) {
		rec, err := h.readRecord(f.id)
		return err == nil && rec.TurnOpen && len(rec.Queued) == 0, "record not yet turn-open with an empty queue"
	})
	c := h.runner.resident(f.id)
	if held, err := wsinbox.Held(c.inbox); err != nil || len(held) != 0 {
		t.Fatalf("held inbox after the successor's start = %d entries, %v", len(held), err)
	}

	completeRecoveryWorker(t, h, BackendClaude, holder)
	wstestutil.Wait(t, "the successor's turn report", func() (bool, string) {
		return len(f.got.list()) > 0, "no report yet"
	})
	h.quiesce(f.id)
	reps := f.got.list()
	if rec := h.record(f.id); rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("successor did not persist a done turn: %+v", rec.LastTurn)
	}
	if len(reps) != 1 || reps[0].recipient != leadParent.ReplyID || reps[0].env.From != "" || reps[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+f.id || reps[0].env.Content != "held result" || reps[0].hold != nil {
		t.Fatalf("parent mail = %+v, want exactly one attributed held result", reps)
	}
}

// TestShutdownDeferredSpawnResumesOnSuccessor: the held prompt a
// BeginShutdown-cancelled start left in the inbox (site 3) is the successor's
// first turn, started only once the successor serves.
func TestShutdownDeferredSpawnResumesOnSuccessor(t *testing.T) {
	t.Parallel()
	f := newShutdownStartFixture(t)
	f.h.runner.BeginShutdown()
	f.backend.awaitCancelled(t)
	f.h.quiesce(f.id)
	f.assertDeferred(t)
	f.resumeOnSuccessor(t)
}

// TestShutdownDeferredDrainedQueueResumesOnSuccessor: input drained from the
// inbox when the post-drain start is refused while stopping (site 4) is
// carried by Record.Queued alone, and the successor submits it.
func TestShutdownDeferredDrainedQueueResumesOnSuccessor(t *testing.T) {
	t.Parallel()
	f := newShutdownStartFixture(t)
	f.h.runner.BeginShutdown()
	f.backend.awaitCancelled(t)
	f.h.quiesce(f.id)
	f.assertDeferred(t)

	c := f.c
	var drained int
	var prepared bool
	var sendsDrained, sendsVoided uint64
	c.do(func() {
		c.beginInboxDrain()
		defer c.endInboxDrain()
		recs, covered := c.drainUnconfirmedInbox(false, nil)
		drained = len(recs)
		c.drained = covered // as kickInput does, so the Drained match below is not 0 == 0
		prepared = c.prepareDrainedInput(false, queuedFromRecords(recs, 0, true, false), nil)
		sendsDrained, sendsVoided = c.drained, c.voided
	})
	if prepared || drained != 1 {
		t.Fatalf("prepareDrainedInput while stopping: prepared=%v drained=%d", prepared, drained)
	}
	if n := f.backend.starts.Load(); n != 1 {
		t.Fatalf("Start calls after the post-drain start = %d, want 1", n)
	}
	// Re-read from the store: only the persisted record crosses the swap.
	rec := f.h.record(f.id)
	if len(rec.Queued) != 1 || !strings.Contains(rec.Queued[0].Text, shutdownDeferredPrompt) {
		t.Fatalf("persisted queue = %+v", rec.Queued)
	}
	if sendsDrained == 0 || rec.Drained != sendsDrained || rec.Voided != sendsVoided {
		t.Fatalf("persisted drained=%d voided=%d, conversation drained=%d voided=%d", rec.Drained, rec.Voided, sendsDrained, sendsVoided)
	}
	if held := f.heldPrompts(t); len(held) != 0 {
		t.Fatalf("held inbox after the drain = %q", held)
	}
	if reps := f.got.list(); len(reps) != 0 || c.lastError() != "" {
		t.Fatalf("the deferred drain settled: reports %+v lastErr %q", reps, c.lastError())
	}
	f.resumeOnSuccessor(t)
}

// blockingDurableStart is a durable loop backend whose startLoop announces
// the context it was handed and holds until released.
type blockingDurableStart struct {
	durableStartFixture
	entered chan context.Context
	release chan struct{}
}

func (b blockingDurableStart) startLoop(ctx context.Context, spec StartSpec) (Process, error) {
	b.entered <- ctx
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.durableStartFixture.startLoop(ctx, spec)
}

// TestBeginShutdownLeavesDurableStartContext: a durable loop's start context
// is its lifetime, so BeginShutdown does not cancel it; only the durable
// Full Quit fence may end that loop.
func TestBeginShutdownLeavesDurableStartContext(t *testing.T) {
	t.Parallel()
	h := newHarness(t, map[string]string{"chat": `{"backend":"claude","ws_tools":["tickets.query"]}`})
	h.runner.Close()
	backend := blockingDurableStart{durableStartFixture: durableStartFixture{fakeBackend: h.backend}, entered: make(chan context.Context, 1), release: make(chan struct{})}
	reg := h.config.Backends[suiteBackend]
	reg.Backend = backend
	reg.ProcessKind = ProcessDurable
	reg.Lifecycle.FileWriteTools = true
	h.config.Backends[suiteBackend] = reg
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	var released atomic.Bool
	release := func() {
		if released.CompareAndSwap(false, true) {
			close(backend.release)
		}
	}
	// Registered after start's Close cleanup, so it runs first.
	t.Cleanup(release)

	st := h.create("chat")
	if _, err := h.runner.Send(st.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	var ctx context.Context
	got := make(chan struct{})
	go func() { ctx = <-backend.entered; close(got) }()
	wstestutil.WaitSignal(t, "the durable start entered its loop", got)

	h.runner.BeginShutdown()
	// BeginShutdown cancelled the runner's start context before returning.
	if h.runner.startCtx == nil || h.runner.startCtx.Err() == nil {
		t.Fatal("BeginShutdown left the runner's start context live")
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("the durable start's context ended with BeginShutdown: %v", err)
	}
	release()
	h.backend.waitProc(t, 0)
	if err := ctx.Err(); err != nil {
		t.Fatalf("the durable loop's context ended after its start: %v", err)
	}
}

type capturedAttachStart struct {
	ctx      context.Context
	holderID string
	err      error
}

// captureStartBackend records every Start call's context, holder ID, and error
// while delegating to its wrapped Backend.
type captureStartBackend struct {
	Backend
	mu    sync.Mutex
	calls []capturedAttachStart
}

func (b *captureStartBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	holderID := ""
	if spec.Holder != nil {
		holderID = spec.Holder.id
	}
	proc, err := b.Backend.Start(ctx, spec)
	b.mu.Lock()
	b.calls = append(b.calls, capturedAttachStart{ctx: ctx, holderID: holderID, err: err})
	b.mu.Unlock()
	return proc, err
}

func (b *captureStartBackend) snapshot() []capturedAttachStart {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]capturedAttachStart, len(b.calls))
	copy(out, b.calls)
	return out
}

type failAttachStartBackend struct {
	Backend
	err error
}

func (b failAttachStartBackend) Start(context.Context, StartSpec) (Process, error) {
	return nil, b.err
}

// TestBeginShutdownAllowsHolderAttachRejoin: a holder attach (rejoin of a
// live process across daemon restart) is never refused or cancelled by
// BeginShutdown, keeps its holder and MCP/worker tokens without settling
// TurnFailed, and does not normalize a real attach failure as errRunnerStopping.
func TestBeginShutdownAllowsHolderAttachRejoin(t *testing.T) {
	t.Parallel()
	t.Run("rejoin_after_begin_shutdown", func(t *testing.T) {
		t.Parallel()
		h, got := workerRecoveryHarness(t, BackendCodex, true)
		id, holder := spawnHeldRecoveryWorker(t, h, BackendCodex, "workdir-write")
		before := h.record(id)
		if before.HolderID != holder || !before.TurnOpen || before.MCPToken == "" {
			t.Fatalf("spawned worker missing live holder/turn/MCP state: %+v", before)
		}
		if workerBefore, mcpBefore := startTokens(h.runner, id); !workerBefore || !mcpBefore {
			t.Fatalf("launched worker tokens: worker=%v mcp=%v, want both", workerBefore, mcpBefore)
		}

		h.runner.Close()
		h.holders.restart()

		capture := &captureStartBackend{Backend: h.opts.Backends[BackendCodex].Backend}
		reg := h.opts.Backends[BackendCodex]
		reg.Backend = capture
		h.opts.Backends[BackendCodex] = reg

		h.runner = NewRunner(h.opts)
		h.runner.SetEndpoint("http://127.0.0.1:1")
		t.Cleanup(h.runner.Close)
		t.Cleanup(h.holders.drain)
		// Order BeginShutdown before Start so startConvWith -> reattach ->
		// startBackend runs with stopping=true and startCtx already cancelled.
		h.runner.BeginShutdown()
		h.runner.Start(func(string, string) { h.notes.Add(1) })
		wait(t, "the rejoin holder scan", h.runner.rejoined)
		h.quiesce(id)

		calls := capture.snapshot()
		if len(calls) != 1 {
			t.Fatalf("Start calls during attach rejoin = %d, want 1", len(calls))
		}
		if calls[0].holderID != holder {
			t.Fatalf("attach Start holderID = %q, want %q", calls[0].holderID, holder)
		}
		if calls[0].ctx == nil || calls[0].ctx.Err() != nil {
			t.Fatalf("attach Start received cancelled/nil ctx: %v", calls[0].ctx)
		}
		if calls[0].err != nil || errors.Is(calls[0].err, errRunnerStopping) {
			t.Fatalf("attach Start error = %v, want nil", calls[0].err)
		}

		wstestutil.Wait(t, "the mid-turn worker rejoined", func() (bool, string) {
			c := h.runner.conv(id)
			if c == nil {
				return false, "no resident conversation"
			}
			ready := false
			c.do(func() { ready = c.proc != nil && !c.replaying && c.turn })
			if !ready {
				return false, "still replaying or not in turn"
			}
			return true, ""
		})

		c := h.runner.conv(id)
		var rejoinErr string
		c.do(func() { rejoinErr = c.rejoinErr })
		if rejoinErr != "" || c.lastError() != "" {
			t.Fatalf("rejoin recorded error: rejoinErr=%q lastErr=%q", rejoinErr, c.lastError())
		}
		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("rejoin settled parent reports while live holder ran: %+v", reps)
		}
		rec := h.record(id)
		if rec.HolderID != holder || !rec.TurnOpen || rec.LastTurn != nil {
			t.Fatalf("rejoined record lost holder or settled turn: before %+v, after %+v", before, rec)
		}
		if rec.MCPToken != before.MCPToken || rec.MCPHolder != holder || rec.Capability != before.Capability {
			t.Fatalf("rejoined record lost credentials: before %+v, after %+v", before, rec)
		}
		if workerAfter, mcpAfter := startTokens(h.runner, id); !workerAfter || !mcpAfter {
			t.Fatalf("rejoined tokens revoked: worker=%v mcp=%v, want both", workerAfter, mcpAfter)
		}
		if _, _, ok := h.runner.ResolveMCPToken(before.MCPToken); !ok {
			t.Fatal("rejoined worker MCP token no longer resolves")
		}
		if n := h.holders.opCount("stop"); n != 0 {
			t.Fatalf("attach rejoin stopped %d holders: %v", n, h.holders.opList())
		}
	})

	t.Run("attach_error_not_normalized_as_stopping", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, map[string]string{"chat": chatProfile})
		h.runner.Close()
		reg := h.config.Backends[suiteBackend]
		sentinel := errors.New("holder attach boom")
		reg.Backend = failAttachStartBackend{Backend: reg.Backend, err: sentinel}
		h.config.Backends[suiteBackend] = reg
		h.start()

		c := h.runner.conv(h.create("chat").ID)
		h.runner.BeginShutdown()
		var err error
		c.do(func() {
			_, err = c.startBackend(StartSpec{Holder: &holderChild{id: "holder-live"}})
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("attach start error = %v, want %v", err, sentinel)
		}
		if errors.Is(err, errRunnerStopping) {
			t.Fatalf("attach start error was normalized as errRunnerStopping: %v", err)
		}
	})
}

// blockingLoopWithoutDurableKind implements durableStarter even when
// registered without ProcessKind=ProcessDurable (matching WerkBackend.Start ->
// startLoop). Its Start delegates to startLoop, announces ctx on entered, and
// waits for release or ctx cancellation.
type blockingLoopWithoutDurableKind struct {
	*fakeBackend
	entered chan context.Context
	release chan struct{}
}

func (b blockingLoopWithoutDurableKind) Start(ctx context.Context, spec StartSpec) (Process, error) {
	return b.startLoop(ctx, spec)
}

func (b blockingLoopWithoutDurableKind) startLoop(ctx context.Context, spec StartSpec) (Process, error) {
	b.entered <- ctx
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.fakeBackend.Start(ctx, spec)
}

// TestBeginShutdownLeavesNonDurableLoopStartContext: a backend implementing
// durableStarter keeps context.Background() even when registered without
// ProcessDurable, so BeginShutdown does not cancel the in-flight start's
// context.
func TestBeginShutdownLeavesNonDurableLoopStartContext(t *testing.T) {
	t.Parallel()
	h := newHarness(t, map[string]string{"chat": chatProfile})
	h.runner.Close()
	backend := blockingLoopWithoutDurableKind{
		fakeBackend: h.backend,
		entered:     make(chan context.Context, 1),
		release:     make(chan struct{}),
	}
	reg := h.config.Backends[suiteBackend]
	reg.Backend = backend
	reg.ProcessKind = ProcessExternal
	h.config.Backends[suiteBackend] = reg
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	var released atomic.Bool
	release := func() {
		if released.CompareAndSwap(false, true) {
			close(backend.release)
		}
	}
	// Registered after start's Close cleanup, so it runs first.
	t.Cleanup(release)

	st := h.create("chat")
	if _, err := h.runner.Send(st.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	var ctx context.Context
	got := make(chan struct{})
	go func() { ctx = <-backend.entered; close(got) }()
	wstestutil.WaitSignal(t, "the loop-capable start entered Start", got)

	h.runner.BeginShutdown()
	if h.runner.startCtx == nil || h.runner.startCtx.Err() == nil {
		t.Fatal("BeginShutdown left the runner's start context live")
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("the loop-capable non-durable start's context ended with BeginShutdown: %v", err)
	}
	release()
	h.backend.waitProc(t, 0)
	if err := ctx.Err(); err != nil {
		t.Fatalf("the loop-capable non-durable start's context ended after Start returned: %v", err)
	}
}
