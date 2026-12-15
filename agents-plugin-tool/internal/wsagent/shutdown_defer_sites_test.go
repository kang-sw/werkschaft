package wsagent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestPrepareDrainedInputPersistsQueueWhileStopping: input drained from the
// inbox whose post-drain start is refused while the daemon shuts down is
// carried by the persisted record alone (Queued with the drain counters it
// came from), and no turn settles.
func TestPrepareDrainedInputPersistsQueueWhileStopping(t *testing.T) {
	t.Parallel()
	h, got := spawnHarness(t)
	h.runner.BeginShutdown()
	// No processless start is admitted while stopping: the prompt stays held.
	id := h.spawn("carry this across", leadParent).ID
	c := h.settledLoop(id)

	var processless, prepared bool
	var drained int
	var sendsDrained, sendsVoided uint64
	c.do(func() {
		processless = c.proc == nil
		c.beginInboxDrain()
		defer c.endInboxDrain()
		recs, covered := c.drainUnconfirmedInbox(false, nil)
		// As kickInput does for a non-durable drain before it prepares.
		c.drained = covered
		drained = len(recs)
		prepared = c.prepareDrainedInput(false, queuedFromRecords(recs, 0, true, false), nil)
		sendsDrained, sendsVoided = c.drained, c.voided
	})
	if !processless || prepared || drained != 1 {
		t.Fatalf("prepareDrainedInput while stopping: processless=%v prepared=%v drained=%d", processless, prepared, drained)
	}
	if n := h.backend.startCount(); n != 0 {
		t.Fatalf("Start calls while stopping = %d, want 0", n)
	}
	// Re-read from the session store: only the persisted record crosses the swap.
	rec := h.record(id)
	if len(rec.Queued) != 1 || !strings.Contains(rec.Queued[0].Text, "carry this across") {
		t.Fatalf("persisted queue = %+v", rec.Queued)
	}
	if rec.Drained != sendsDrained || rec.Voided != sendsVoided || rec.Drained == 0 {
		t.Fatalf("persisted drained=%d voided=%d, conversation drained=%d voided=%d", rec.Drained, rec.Voided, sendsDrained, sendsVoided)
	}
	if rec.LastTurn != nil || rec.TurnOpen {
		t.Fatalf("the deferred drain settled or opened a turn: last=%+v open=%v", rec.LastTurn, rec.TurnOpen)
	}
	if reps := got.list(); len(reps) != 0 || c.lastError() != "" {
		t.Fatalf("the deferred drain settled: reports %+v lastErr %q", reps, c.lastError())
	}
}

// TestSendFailureWhileStoppingKeepsQueue: a live process whose send fails
// after BeginShutdown keeps the drained turn in the persisted record for the
// next daemon; no retry starts and no TurnFailed settles.
func TestSendFailureWhileStoppingKeepsQueue(t *testing.T) {
	t.Parallel()
	h, got := spawnHarness(t)
	id := h.spawn("first", leadParent).ID
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("done")
	wstestutil.Wait(t, "the first turn to end", func() (bool, string) {
		st := h.state(id)
		return st.Status == StatusIdle && st.Process, "state " + st.Status
	})
	c := h.settledLoop(id)
	before := h.record(id)
	reportsBefore := got.list()
	var settledBefore uint64
	c.do(func() { settledBefore = c.settled.n })

	h.backend.setFailSends(1)
	h.runner.BeginShutdown()
	if _, err := h.runner.Send(id, "carry me"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "the failed send ended the process", func() (bool, string) {
		return p.isClosed() && !h.state(id).Process, "process still live, lastErr " + c.lastError()
	})
	// Causal barrier: the loop finished the step that handled the process end.
	h.settledLoop(id)

	var sendsDrained, sendsVoided, settledAfter uint64
	var retried bool
	c.do(func() {
		sendsDrained, sendsVoided, retried = c.drained, c.voided, c.sendRetried
		settledAfter = c.settled.n
	})
	rec := h.record(id)
	if len(rec.Queued) != 1 || !strings.Contains(rec.Queued[0].Text, "carry me") {
		t.Fatalf("persisted queue after the failed send = %+v", rec.Queued)
	}
	if rec.Drained != sendsDrained || rec.Voided != sendsVoided {
		t.Fatalf("persisted drained=%d voided=%d, conversation drained=%d voided=%d", rec.Drained, rec.Voided, sendsDrained, sendsVoided)
	}
	if rec.TurnOpen {
		t.Fatal("the failed send left the turn open")
	}
	if before.LastTurn == nil || rec.LastTurn == nil || rec.LastTurn.Mark != before.LastTurn.Mark || rec.LastTurn.Result.Status != before.LastTurn.Result.Status || rec.LastTurn.Result.Status == TurnFailed {
		t.Fatalf("the failed send settled a turn: before %+v, after %+v", before.LastTurn, rec.LastTurn)
	}
	reps := got.list()
	if len(reps) != len(reportsBefore) {
		t.Fatalf("the failed send reported to the parent: before %+v, after %+v", reportsBefore, reps)
	}
	if settledAfter != settledBefore {
		t.Fatalf("the failed send advanced local settlement: before %d, after %d", settledBefore, settledAfter)
	}
	if retried || h.backend.startCount() != 1 {
		t.Fatalf("the failed send retried while stopping: sendRetried=%v starts=%d", retried, h.backend.startCount())
	}
	// The send error itself is still the conversation's last error.
	if msg := c.lastError(); !strings.Contains(msg, "send turn:") {
		t.Fatalf("lastErr = %q, want the send error", msg)
	}
}

// cancelStartHarness is a chat harness whose backend Start blocks until the
// runner cancels it (cancelStartBackend).
func cancelStartHarness(t *testing.T) (*harness, *cancelStartBackend) {
	t.Helper()
	h := newHarness(t, map[string]string{"chat": chatProfile})
	// Swap the registration while no runner reads the shared map.
	h.runner.Close()
	reg := h.config.Backends[suiteBackend]
	b := newCancelStartBackend(reg.Backend)
	reg.Backend = b
	h.config.Backends[suiteBackend] = reg
	h.start()
	// Registered after start's Close cleanup, so it runs first.
	t.Cleanup(func() { close(b.abort) })
	return h, b
}

// TestStartBackendCancelledMidHandshakeIsRunnerStopping: a backend Start the
// shutdown cancelled mid-handshake returns context.Canceled, not the
// pre-check sentinel; startBackend still classifies it as errRunnerStopping,
// so no account-slot fallback is taken for it.
func TestStartBackendCancelledMidHandshakeIsRunnerStopping(t *testing.T) {
	t.Parallel()
	h, b := cancelStartHarness(t)
	c := h.runner.conv(h.create("chat").ID)
	var err error
	done := make(chan struct{})
	go func() {
		c.do(func() { _, err = c.startBackend(StartSpec{}) })
		close(done)
	}()
	wstestutil.WaitSignal(t, "the start entered the backend", b.entered)
	h.runner.BeginShutdown()
	b.awaitCancelled(t)
	wstestutil.WaitSignal(t, "startBackend returned", done)
	if !errors.Is(err, errRunnerStopping) || !errors.Is(err, context.Canceled) {
		t.Fatalf("startBackend after a mid-handshake cancel = %v, want errRunnerStopping wrapping context.Canceled", err)
	}
	if !isNonFallbackStartError(err) {
		t.Fatalf("isNonFallbackStartError(%v) = false, want no account-slot fallback", err)
	}
	if n := b.starts.Load(); n != 1 {
		t.Fatalf("Start calls = %d, want 1", n)
	}
}

// TestCompactionResumeHeldWhenStartCancelledByShutdown: a post-compaction
// resume whose start the shutdown cancelled mid-handshake keeps
// compactResume and the persisted PendingCompaction for the next daemon.
func TestCompactionResumeHeldWhenStartCancelledByShutdown(t *testing.T) {
	t.Parallel()
	h, b := cancelStartHarness(t)
	id := h.create("chat").ID
	c := h.runner.conv(id)
	var processless, resume bool
	var pending *PendingCompaction
	var lastErr string
	done := make(chan struct{})
	go func() {
		c.do(func() {
			processless = c.proc == nil
			c.update(func(rec *Record) {
				rec.PendingCompaction = &PendingCompaction{Note: "note", Resume: true, Stage: compactStageCompleted}
			})
			c.compactResume, c.compactNote = true, "note"
			c.compactIdle()
			resume, pending, lastErr = c.compactResume, c.rec.PendingCompaction, c.lastErr
		})
		close(done)
	}()
	wstestutil.WaitSignal(t, "the resume's start entered the backend", b.entered)
	h.runner.BeginShutdown()
	b.awaitCancelled(t)
	wstestutil.WaitSignal(t, "the post-compaction step returned", done)
	if !processless {
		t.Fatal("the conversation had a process before the resume")
	}
	if !resume || pending == nil || !pending.Resume {
		t.Fatalf("the resume was dropped by the shutdown: resume=%v pending=%+v", resume, pending)
	}
	if lastErr != "" {
		t.Fatalf("the deferred resume set lastErr %q", lastErr)
	}
	if rec := h.record(id); rec.PendingCompaction == nil || !rec.PendingCompaction.Resume {
		t.Fatalf("persisted PendingCompaction = %+v", rec.PendingCompaction)
	}
	if n := b.starts.Load(); n != 1 {
		t.Fatalf("Start calls = %d, want 1", n)
	}
}

// TestRestartAfterBeginShutdownKeepsLiveProcess: a lead restart requested
// after BeginShutdown is refused before it stops anything, so the live
// holder stays for the next daemon.
func TestRestartAfterBeginShutdownKeepsLiveProcess(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "default"})
	h.send(st.ID, "hi")
	holder := h.holder(st.ID)
	h.holders.out(holder, stateLine(HarnessRunning), replyLine("u1", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(st.ID)
	c := h.runner.conv(st.ID)
	var before Process
	c.do(func() { before = c.proc })
	if before == nil {
		t.Fatal("the lead has no live process")
	}

	h.runner.BeginShutdown()
	if _, err := h.runner.Restart(st.ID); !errors.Is(err, errRunnerStopping) {
		t.Fatalf("Restart after BeginShutdown = %v, want errRunnerStopping", err)
	}
	var after Process
	var lastErr string
	c.do(func() { after, lastErr = c.proc, c.lastErr })
	if after != before {
		t.Fatal("the refused restart replaced the process")
	}
	if lastErr != "" {
		t.Fatalf("the refused restart set lastErr %q", lastErr)
	}
	if n := h.holders.opCount("stop " + holder); n != 0 {
		t.Fatalf("the refused restart stopped the holder %d times: %v", n, h.holders.opList())
	}
	if rec := h.record(st.ID); rec.HolderID != holder {
		t.Fatalf("record holder = %q, want %q", rec.HolderID, holder)
	}
}
