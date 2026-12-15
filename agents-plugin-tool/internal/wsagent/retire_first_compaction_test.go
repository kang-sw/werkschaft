package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// releaseSummaryOnce returns an idempotent release for a controlled pool, so a
// test can release explicitly and still register it as cleanup.
func releaseSummaryOnce(p *controlledSummaryPool) func() {
	var once sync.Once
	return func() { once.Do(func() { close(p.release) }) }
}

func retiredHolderClosed(p *wsCompactProc) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func joinedSends(p *wsCompactProc) string {
	sends, _ := p.sent()
	return strings.Join(sends, "\n")
}

// assertRetiredSummaryWindow pins the retire-first invariants while the
// separate summarizer is parked: the old holder is closed, no successor has
// started, the rotation stays active and busy, the retired handoff is on
// disk, and input that arrives meanwhile is held rather than delivered.
func assertRetiredSummaryWindow(t *testing.T, r *Runner, b *wsCompactBackend, id string, c *conv, old *wsCompactProc) {
	t.Helper()
	startsBefore, _, _ := b.snapshot()
	if !retiredHolderClosed(old) {
		t.Fatal("old holder still running while the summarizer runs")
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.proc != nil || !c.compactCommand || !c.cmpActive || c.summaryPending == nil || !c.summaryPending.retired {
			failf("retired window lost its rotation state: proc=%v compactCommand=%v cmpActive=%v pending=%+v", c.proc != nil, c.compactCommand, c.cmpActive, c.summaryPending)
		}
		if pc := c.rec.PendingCompaction; pc == nil || pc.Stage != compactStageRetired || pc.RotatedAfterSends != nil {
			failf("retired handoff not persisted: %+v", pc)
		}
	})
	if rec, err := ReadRecord(r.opts.Dir, id); err != nil || rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageRetired {
		t.Fatalf("retired handoff not on disk: rec=%+v err=%v", rec.PendingCompaction, err)
	}
	if _, err := r.Send(id, "held during summary"); err != nil {
		t.Fatal(err)
	}
	c.do(func() {}) // Join the send's kick on the conversation loop.
	if starts, _, _ := b.snapshot(); len(starts) != len(startsBefore) {
		t.Fatalf("held input started a holder during the summary: starts=%d want %d", len(starts), len(startsBefore))
	}
	if strings.Contains(joinedSends(old), "held during summary") {
		t.Fatal("retired holder received held input")
	}
	if st, err := r.Get(id); err != nil || !st.Compacting {
		t.Fatalf("status during the retired summary: %+v err=%v", st, err)
	}
}

// (b1) A ws-managed lead retires its holder before the separate summarizer
// starts; the rotation then respawns and delivers the held input.
func TestRetireFirstLeadRetiresBeforeSummary(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	release := releaseSummaryOnce(pool)
	t.Cleanup(release)
	old := b.latest()
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatalf("%+v", res)
	}
	awaitSummaryRequest(t, pool)
	starts, order, _ := b.snapshot()
	if len(starts) != 1 || !slices.Contains(order, "close:1") {
		t.Fatalf("holder did not retire before the summarizer: starts=%d order=%v", len(starts), order)
	}
	assertRetiredSummaryWindow(t, r, b, id, c, old)
	release()
	wstestutil.Wait(t, "replacement after the retired summary", func() (bool, string) {
		starts, _, _ := b.snapshot()
		return len(starts) == 2, strings.Join(order, ",")
	})
	replacement := b.latest()
	wstestutil.Wait(t, "replacement continuation", func() (bool, string) { s, _ := replacement.sent(); return len(s) > 0, "" })
	if _, audits := replacement.audits(); len(audits) != 1 || !strings.Contains(audits[0].Out, "pooled unique checkpoint") {
		t.Fatalf("summarizer handoff missing: %+v", audits)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if pc := c.rec.PendingCompaction; pc != nil && pc.Stage == compactStageRetired {
			failf("retired handoff survived the completed rotation: %+v", pc)
		}
	})
	replacement.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "held input delivered after rotation", func() (bool, string) {
		return strings.Contains(joinedSends(replacement), "held during summary"), joinedSends(replacement)
	})
}

// (b1) A worker whose harness has no turn interrupt stops at the completed
// tool batch carrying its self ws/compact, then retires before the
// summarizer starts instead of waiting for the harness to end its turn.
func TestRetireFirstNoInterruptWorkerStopsAtToolBoundary(t *testing.T) {
	got := &reports{}
	r, b, c := rotationWorkerWith(t, BackendCodex, wsconfig.CompactionModeWS, func(o *Options) {
		o.ChildMail = got.add
	})
	pool := newControlledSummaryPool()
	installPooledSummary(t, r, pool)
	release := releaseSummaryOnce(pool)
	t.Cleanup(release)
	old := b.latest()
	c.do(func() { c.setStatus(func() { c.caps = &Capabilities{} }) })
	res := r.Compact(c.record().WSKey, "", nil)
	if res.Status != "queued" || !strings.Contains(res.Reason, "stops once the current tool batch finishes") {
		t.Fatalf("self request on a no-interrupt harness: %+v", res)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn || c.compactPending == nil || !c.compactPending.selfQueued {
			failf("self request was not queued against the running turn")
		}
		nativeAutoBoundary(c)
		if c.turn {
			failf("turn still open after the tool-boundary stop")
		}
	})
	awaitSummaryRequest(t, pool)
	rec := c.record()
	id := rec.ReplyID
	parentID := rec.Parent.ReplyID
	startsBefore, _, _ := b.snapshot()
	if !retiredHolderClosed(old) {
		t.Fatal("old holder still running while the summarizer runs")
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.proc != nil || !c.compactCommand || !c.cmpActive || c.summaryPending == nil || !c.summaryPending.retired || !c.holding || c.rec.TurnOpen {
			failf("retired worker window lost its rotation state: proc=%v compactCommand=%v cmpActive=%v summaryPending=%+v holding=%v turnOpen=%v", c.proc != nil, c.compactCommand, c.cmpActive, c.summaryPending, c.holding, c.rec.TurnOpen)
		}
		if pc := c.rec.PendingCompaction; pc == nil || pc.Stage != compactStageRetired || !pc.Resume {
			failf("retired worker handoff: %+v", pc)
		}
		if c.rec.LastTurn != nil || c.rec.TurnMark == 0 || c.rec.Voided != c.rec.TurnMark || c.settled.Status != TurnDone {
			failf("retired worker interim settlement: record=%+v settled=%+v", c.rec, c.settled)
		}
	})
	if st, err := r.Get(id); err != nil || !st.Holding || !st.Compacting {
		t.Fatalf("status during retired worker summary: %+v err=%v", st, err)
	}
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("premature child mail while holding for retired summary: %+v", mails)
	}
	if _, err := r.Send(id, "held during summary"); err != nil {
		t.Fatal(err)
	}
	c.do(func() {})
	if starts, _, _ := b.snapshot(); len(starts) != len(startsBefore) {
		t.Fatal("held input started a holder during the summary")
	}
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("held input triggered premature child mail during summary: %+v", mails)
	}
	release()
	first := assertRotationLaunch(t, b, c, old, true)
	if !strings.Contains(first, "Continue the work that was pending.") {
		t.Fatalf("worker continuation lost across the retired summary: %s", first)
	}
	if _, commands := old.sent(); len(commands) != 0 {
		t.Fatalf("no-interrupt stop used native commands: %+v", commands)
	}
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("continuation launch sent premature child mail: %+v", mails)
	}
	replacement := b.latest()
	replacement.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "continuation reply"}}
	replacement.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "held input delivered after continuation", func() (bool, string) {
		sends, _ := replacement.sent()
		return len(sends) == 2 && strings.Contains(sends[1], "held during summary"), fmt.Sprintf("sends=%q", sends)
	})
	c.do(func() {})
	replacement.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "held input reply"}}
	replacement.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "continuation and held input child mail", func() (bool, string) {
		mails := got.forRecipient(parentID)
		return len(mails) == 2, fmt.Sprintf("mails=%+v", mails)
	})
	mails := got.forRecipient(parentID)
	wantContents := []string{
		childMailBody(TurnResult{Status: TurnDone, Message: "continuation reply"}),
		childMailBody(TurnResult{Status: TurnDone, Message: "held input reply"}),
	}
	for i, want := range wantContents {
		if mails[i].env.From != "" || mails[i].env.ReplyTo != wsmailbox.ReplyIDPrefix+id || mails[i].env.Content != want {
			t.Fatalf("child mail[%d] = %+v, want replyTo=%q content=%q", i, mails[i], wsmailbox.ReplyIDPrefix+id, want)
		}
	}
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	if res, err := r.Wait(waitCtx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "held input reply" {
		t.Fatalf("Wait after held input = %+v, err=%v", res, err)
	}
	if finalRec := c.record(); finalRec.TurnOpen || finalRec.LastTurn == nil || finalRec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("unexpected final worker record: %+v", finalRec)
	}
	if st, err := r.Get(id); err != nil || st.Holding {
		t.Fatalf("unexpected final worker holding state: %+v err=%v", st, err)
	}
}

// (b2) The retired holder's own exit never aborts the summary; a later stop or
// interrupt cuts the summarizer short and still rotates on the deterministic
// fallback, never back onto the retired session.
func TestRetireFirstRetiredExitAndInterruptLandOnDeterministic(t *testing.T) {
	for _, kind := range []string{"interrupt", "stop"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			r, b, id, c := pooledTestRunner(t, pool)
			t.Cleanup(releaseSummaryOnce(pool))
			log := pooledSummaryLogs(t, c)
			if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
				t.Fatalf("%+v", res)
			}
			awaitSummaryRequest(t, pool)
			var future *pendingRotation
			c.doT(t, func(failf func(string, ...any)) {
				future = c.summaryPending
				c.processExitedWithoutRecovery()
				if c.summaryPending != future || !c.compactCommand || !c.cmpActive {
					failf("retired holder exit aborted the summary")
				}
			})
			select {
			case <-future.done:
				t.Fatal("retired holder exit finished the rotation")
			default:
			}
			switch kind {
			case "interrupt":
				if _, _, err := r.Interrupt(id); err != nil {
					t.Fatal(err)
				}
			case "stop":
				if _, err := r.Stop(id); err != nil {
					t.Fatal(err)
				}
			}
			wstestutil.WaitSignal(t, "summarizer canceled", pool.canceled)
			wstestutil.WaitSignal(t, "rotation settled", future.done)
			wstestutil.Wait(t, "deterministic respawn", func() (bool, string) {
				starts, _, _ := b.snapshot()
				return len(starts) == 2, ""
			})
			if err := awaitRotation(future); err != nil {
				t.Fatalf("post-retirement abort failed the rotation: %v", err)
			}
			assertSummaryLog(t, log, id, "outcome", "deterministic_after_retire")
			replacement := b.latest()
			if _, err := r.Send(id, "after the abort"); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "replacement restore", func() (bool, string) {
				return strings.Contains(joinedSends(replacement), "after the abort"), joinedSends(replacement)
			})
			if _, audits := replacement.audits(); len(audits) != 1 || strings.Contains(audits[0].Out, "pooled unique checkpoint") {
				t.Fatalf("interrupted summary leaked pooled prose: %+v", audits)
			}
			if strings.Contains(joinedSends(replacement), "Continue the work that was pending.") {
				t.Fatal("interrupted rotation continued the work")
			}
			if rec := c.record(); rec.SessionID != "" {
				t.Fatalf("respawn resumed the retired session %q", rec.SessionID)
			}
		})
	}
}

// (b3) A daemon restart mid-summary finds the retired handoff and completes
// the rotation from ring and audit evidence instead of resuming the old
// session.
func TestRetireFirstRestartCompletesFromPendingCompaction(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	t.Cleanup(releaseSummaryOnce(pool))
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatalf("%+v", res)
	}
	awaitSummaryRequest(t, pool)
	opts := r.opts
	r.Close()
	rec, err := ReadRecord(opts.Dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if pc := rec.PendingCompaction; pc == nil || pc.Stage != compactStageRetired || rec.HolderID != "" {
		t.Fatalf("quit lost the retired handoff: pending=%+v holder=%q", pc, rec.HolderID)
	}
	startsBefore, _, _ := b.snapshot()

	next := NewRunner(opts)
	pool2 := newRestartSummaryPool()
	installPooledSummary(t, next, pool2)
	release2 := releaseSummaryOnce(pool2)
	t.Cleanup(release2)
	next.Start(nil)
	t.Cleanup(next.Close)
	nc, err := next.open(id)
	if err != nil {
		t.Fatal(err)
	}
	// The startup holder scan kicks the processless conversation; kick once
	// more after it in case this open raced the scan listing.
	wstestutil.Wait(t, "startup holder scan", func() (bool, string) { return next.scanDone(), "" })
	nc.do(func() { nc.kick() })
	awaitSummaryRequest(t, pool2)
	if starts, _, _ := b.snapshot(); len(starts) != len(startsBefore) {
		t.Fatal("restart resumed the retired session before the summary")
	}
	release2()
	wstestutil.Wait(t, "restart rotation respawn", func() (bool, string) {
		starts, _, _ := b.snapshot()
		return len(starts) == len(startsBefore)+1, ""
	})
	starts, _, _ := b.snapshot()
	if starts[len(starts)-1].SessionID != "" {
		t.Fatalf("restart rotation resumed session %q", starts[len(starts)-1].SessionID)
	}
	replacement := b.latest()
	wstestutil.Wait(t, "restart rotation handoff", func() (bool, string) {
		_, audits := replacement.audits()
		return len(audits) == 1 && strings.Contains(audits[0].Out, "pooled unique checkpoint"), ""
	})
	nc.doT(t, func(failf func(string, ...any)) {
		if pc := nc.rec.PendingCompaction; pc != nil && pc.Stage == compactStageRetired {
			failf("retired handoff survived the restart rotation: %+v", pc)
		}
	})
}

// (a2) Lead successor of the worker coalesced-resume case: with Stage 1
// retired, an explicit resume carried on the accepted request still owns the
// continuation across a natural turn end.
func TestRetireFirstLeadExplicitResumeSurvivesNaturalTurnEnd(t *testing.T) {
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS,
		func(string, string, string, RestoreCause, []AgentChild) (string, error) {
			return "<ws-restore cause=\"compaction\">lead recovery</ws-restore>\n", nil
		})
	if _, err := r.Send(id, "lead task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "lead turn", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no holder"
		}
		s, _ := p.sent()
		return len(s) == 1, ""
	})
	old := b.latest()
	c := r.conv(id)
	resume := true
	if res := r.Compact(c.record().WSKey, "", &resume); res.Status != "queued" {
		t.Fatalf("%+v", res)
	}
	c.doT(t, func(failf func(string, ...any)) {
		req := c.compactPending
		if req == nil || !req.resume || req.reconcileOwnsResume {
			failf("explicit resume not carried on the request: %+v", req)
		}
		nativeAutoCompact(c)
		if c.compactPending != req || !req.resume || req.reconcileOwnsResume {
			failf("native reconciliation took over the explicit resume: %+v", req)
		}
	})
	old.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "lead rotation continuation", func() (bool, string) {
		starts, _, _ := b.snapshot()
		if len(starts) != 2 {
			return false, "no replacement"
		}
		return strings.Contains(joinedSends(b.latest()), "Continue the work that was pending."), joinedSends(b.latest())
	})
	if _, commands := old.sent(); len(commands) != 0 {
		t.Fatalf("ws-managed lead sent native commands: %+v", commands)
	}
}

// (a5) A native-mode lead still dispatches the harness-native /compact on
// its own holder rather than rotating.
func TestRetireFirstNativeLeadDispatchesHarnessCompact(t *testing.T) {
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeNative, nil)
	if _, err := r.Send(id, "native task"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "native lead turn", func() (bool, string) {
		p := b.latest()
		if p == nil {
			return false, "no holder"
		}
		s, _ := p.sent()
		return len(s) == 1, ""
	})
	holder := b.latest()
	holder.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "native lead idle", func() (bool, string) {
		st, err := r.Get(id)
		return err == nil && st.Status == StatusIdle, string(st.Status)
	})
	c := r.conv(id)
	if res := r.Compact(c.record().WSKey, "", nil); res.Status == "unsupported" || res.Status == "error" {
		t.Fatalf("%+v", res)
	}
	wstestutil.Wait(t, "native /compact dispatched", func() (bool, string) {
		_, commands := holder.sent()
		for _, cmd := range commands {
			if cmd.Name == "compact" {
				return true, ""
			}
		}
		return false, ""
	})
	if starts, _, _ := b.snapshot(); len(starts) != 1 || retiredHolderClosed(holder) {
		t.Fatalf("native lead rotated: starts=%d", len(starts))
	}
}
