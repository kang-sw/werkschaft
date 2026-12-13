package wsagent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// carryoverRotationWindow serves the latest compaction a hosted rotation loads
// as its prior summary. CurrentWindow stays unavailable, as it is for the
// wsCompact fixture without a window, so only the prior-summary load changes.
type carryoverRotationWindow struct {
	mu    sync.Mutex
	event wsaudit.Envelope
	set   bool
}

func (w *carryoverRotationWindow) CurrentWindow(context.Context, string, wsauditstore.WindowReadLimits) (wsauditstore.CompactionWindow, error) {
	return wsauditstore.CompactionWindow{}, ErrAuditUnavailable
}

func (w *carryoverRotationWindow) LatestCompaction(context.Context, string) (wsaudit.Envelope, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.event, w.set, nil
}

func (w *carryoverRotationWindow) serve(ev wsaudit.Envelope) {
	w.mu.Lock()
	w.event, w.set = ev, true
	w.mu.Unlock()
}

// storeTruncatedCheckpoint is a prior checkpoint the audit store kept only as
// head and tail under its body cap, without summary metadata, so the loader
// returns wscompact.CarryoverUnavailableSummary.
func storeTruncatedCheckpoint(session string) wsaudit.Envelope {
	out := wscompact.BuildCheckpoint(wscompact.CheckpointInput{Lead: true, Prose: carryoverProse("capped", 4<<10)})
	const keep = 256
	return wsaudit.Envelope{
		V: wsaudit.SchemaVersion, ID: "capped-1", Session: session, Kind: wsaudit.KindCompaction,
		Out:         out[:keep] + out[len(out)-keep:],
		StoredTrunc: &wsaudit.StoredTrunc{Out: &wsaudit.BodyTrunc{OriginalBytes: len(out), HeadBytes: keep, TailBytes: keep}},
	}
}

func leadSummaryWithResidual(residual string) *wscompact.LeadDraft {
	return wscompact.DraftFromSummary(&wscompact.LeadSummary{
		Prose: []string{"concise", "tdd", "T0 only", "implementing phase 1", "run tests", "calm", residual},
	})
}

// assertResidual checks the checkpoint's residual details: with the note, it
// leads exactly once ahead of the new residual; without it, the note is gone.
func assertResidual(t *testing.T, label, checkpoint, residual string, note bool) {
	t.Helper()
	parsed := wscompact.ParseCheckpointSummary(checkpoint)
	if parsed == nil || len(parsed.Prose) != len(wscompact.ProseFields()) {
		t.Fatalf("%s: checkpoint does not parse:\n%s", label, checkpoint)
	}
	got := parsed.Prose[len(parsed.Prose)-1]
	want := residual
	if note {
		want = wscompact.CarryoverUnavailableNote + "\n\n" + residual
	}
	if got != want {
		t.Fatalf("%s: residual details = %q, want %q\n%s", label, got, want, checkpoint)
	}
	if n := strings.Count(checkpoint, wscompact.CarryoverUnavailableNote); n != map[bool]int{true: 1, false: 0}[note] {
		t.Fatalf("%s: note appears %d times:\n%s", label, n, checkpoint)
	}
	if strings.Contains(checkpoint, "capped-HEAD") || strings.Contains(checkpoint, "capped-TAIL") {
		t.Fatalf("%s: partial prior prose carried:\n%s", label, checkpoint)
	}
}

// latestAudit waits for the n-th holder start and returns its single
// checkpoint audit.
func latestAudit(t *testing.T, b *wsCompactBackend, starts int) wsaudit.Envelope {
	t.Helper()
	wstestutil.Wait(t, "replacement holder with checkpoint audit", func() (bool, string) {
		s, _, _ := b.snapshot()
		if len(s) != starts {
			return false, fmt.Sprintf("starts=%d", len(s))
		}
		_, audits := b.latest().audits()
		return len(audits) == 1, "replacement audits pending"
	})
	_, audits := b.latest().audits()
	return audits[0]
}

func idleLead(t *testing.T, r *Runner, b *wsCompactBackend, id, text string) {
	t.Helper()
	// The first Send spawns the holder lazily, so the process is only known
	// once the send reaches it.
	if _, err := r.Send(id, text); err != nil {
		t.Fatal(err)
	}
	var p *wsCompactProc
	wstestutil.Wait(t, "send reaches holder", func() (bool, string) {
		p = b.latest()
		if p == nil {
			return false, "no holder"
		}
		s, _ := p.sent()
		return len(s) == 1, fmt.Sprintf("sends=%d", len(s))
	})
	p.events <- Event{SessionID: "native-sid-1"}
	p.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "lead idle", func() (bool, string) {
		s, err := r.Get(id)
		return err == nil && s.Status == StatusIdle, string(s.Status)
	})
}

// A hosted lead's in-loop rotation (explicit summary) whose prior checkpoint
// was store-truncated leads the new residual details with the carryover note;
// the next rotation, whose prior was stored whole, drops it.
func TestHostedRotationCarryoverUnavailableNoteInLoop(t *testing.T) {
	r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendClaude, wsconfig.CompactionModeWS, nil)
	window := &carryoverRotationWindow{}
	r.mu.Lock()
	r.opts.AuditWindow = window
	r.mu.Unlock()
	idleLead(t, r, b, id, "original task")
	c, err := r.open(id)
	if err != nil {
		t.Fatal(err)
	}
	rotate := func(residual string) {
		t.Helper()
		var rotated bool
		var err error
		c.do(func() {
			rotated, err = c.rotateExternalSession(&compactRequest{rotate: true, lead: leadSummaryWithResidual(residual)}, wslive.TriggerManual)
		})
		if !rotated || err != nil {
			t.Fatalf("rotation=(%v, %v)", rotated, err)
		}
	}

	window.serve(storeTruncatedCheckpoint(id))
	rotate("first new residual")
	first := latestAudit(t, b, 2)
	assertResidual(t, "truncated prior", first.Out, "first new residual", true)
	if first.StoredTrunc != nil {
		t.Fatalf("fixture checkpoint should be whole: %+v", first.StoredTrunc)
	}

	window.serve(first)
	rotate("second new residual")
	second := latestAudit(t, b, 3)
	assertResidual(t, "whole prior", second.Out, "second new residual", false)
}

// The pooled (off-loop) summary rotation re-applies the note at render time
// too, after the summarizer replaced the residual details, and drops it on the
// next pooled rotation.
func TestHostedRotationCarryoverUnavailableNotePooled(t *testing.T) {
	pool := newControlledSummaryPool()
	pool.results = []summaryPoolResult{
		{raw: `{"current_work":"pooled first","next_step":"continue","residual_details":"pooled first residual"}`},
		{raw: `{"current_work":"pooled second","next_step":"continue","residual_details":"pooled second residual"}`},
	}
	window := &carryoverRotationWindow{}
	r, b, id, c := pooledTestRunner(t, pool)
	r.mu.Lock()
	r.opts.AuditWindow = window
	r.mu.Unlock()

	window.serve(storeTruncatedCheckpoint(id))
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatalf("%+v", res)
	}
	awaitSummaryRequest(t, pool)
	close(pool.release)
	first := latestAudit(t, b, 2)
	assertResidual(t, "pooled truncated prior", first.Out, "pooled first residual", true)

	// The replacement resumes with a continuation; a further user turn leaves
	// post-cut activity, so the next compaction summarizes through the pool
	// again instead of carrying the prior forward unchanged.
	replacement := b.latest()
	wstestutil.Wait(t, "replacement continuation", func() (bool, string) {
		s, _ := replacement.sent()
		return len(s) > 0, "no continuation"
	})
	replacement.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "lead idle after rotation", func() (bool, string) {
		s, err := r.Get(id)
		return err == nil && s.Status == StatusIdle, string(s.Status)
	})
	if _, err := r.Send(id, "follow-up work"); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "follow-up reaches replacement", func() (bool, string) {
		s, _ := replacement.sent()
		return len(s) == 2, fmt.Sprintf("sends=%d", len(s))
	})
	replacement.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "lead idle after follow-up", func() (bool, string) {
		s, err := r.Get(id)
		return err == nil && s.Status == StatusIdle, string(s.Status)
	})

	window.serve(first)
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatalf("%+v", res)
	}
	awaitSummaryRequest(t, pool)
	second := latestAudit(t, b, 3)
	assertResidual(t, "pooled whole prior", second.Out, "pooled second residual", false)
}
