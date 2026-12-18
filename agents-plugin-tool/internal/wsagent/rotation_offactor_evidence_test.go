package wsagent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// offActorAuditWindow answers the rotation's three audit reads separately:
// the actor's bounded tool read, the actor's one-record boundary probe, and
// the summarizer's full-window read, which blocks until released. A full read
// whose context would expire within slowRead returns DeadlineExceeded, the way
// a read that outlasts its deadline would, without waiting in real time.
type offActorAuditWindow struct {
	prior      wsaudit.Envelope
	captured   []wsaudit.Envelope // retained when the actor captures
	late       wsaudit.Envelope   // appended after the capture boundary
	slowRead   time.Duration
	fullRead   chan struct{}
	release    chan struct{}
	once       sync.Once
	mu         sync.Mutex
	fullLimits []wsauditstore.WindowReadLimits
}

func (w *offActorAuditWindow) CurrentWindow(ctx context.Context, _ string, lim wsauditstore.WindowReadLimits) (wsauditstore.CompactionWindow, error) {
	prior := w.prior
	switch {
	case lim.MaxRecords == compactionToolEvidenceLimits().MaxRecords:
		return wsauditstore.CompactionWindow{Available: true, Compaction: &prior}, nil
	case lim.MaxRecords == 1:
		newest := w.captured[len(w.captured)-1]
		return wsauditstore.CompactionWindow{Available: true, Compaction: &prior, Events: []wsaudit.Envelope{newest}, Truncated: true}, nil
	}
	w.mu.Lock()
	w.fullLimits = append(w.fullLimits, lim)
	w.mu.Unlock()
	w.once.Do(func() { close(w.fullRead) })
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < w.slowRead {
		return wsauditstore.CompactionWindow{}, context.DeadlineExceeded
	}
	select {
	case <-w.release:
	case <-ctx.Done():
		return wsauditstore.CompactionWindow{}, ctx.Err()
	}
	events := append(append([]wsaudit.Envelope(nil), w.captured...), w.late)
	return wsauditstore.CompactionWindow{Available: true, Compaction: &prior, Events: events}, nil
}

func (*offActorAuditWindow) LatestCompaction(context.Context, string) (wsaudit.Envelope, bool, error) {
	return wsaudit.Envelope{}, false, nil
}

// The External rotation's full-window audit read and flatten run off the
// conversation actor: the session answers loop round trips and takes input
// while the read is blocked, the read is not bound by the 2 s drain budget,
// and the summarizer sees the whole captured span, unclipped and not partial,
// but nothing past the capture boundary.
func TestRotationEvidenceFullWindowReadRunsOffActor(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	t.Cleanup(releaseSummaryOnce(pool))
	at := time.Now()
	big := strings.Repeat("w", 96<<10) + "FULL-WINDOW-END"
	window := &offActorAuditWindow{
		prior: wsaudit.Envelope{ID: "cut-prev", Seq: 10, Kind: wsaudit.KindCompaction, At: at, Out: "prior cut output"},
		captured: []wsaudit.Envelope{
			{ID: "e11", Seq: 11, Kind: wsaudit.KindAssistantText, At: at.Add(time.Second), Out: "captured assistant body"},
			{ID: "e12", Seq: 12, Kind: wsaudit.KindToolResult, At: at.Add(2 * time.Second), Out: big},
			{ID: "e13", Seq: 13, Kind: wsaudit.KindHook, At: at.Add(3 * time.Second), Out: "hidden hook"},
		},
		late:     wsaudit.Envelope{ID: "e14", Seq: 14, Kind: wsaudit.KindAssistantText, At: at.Add(4 * time.Second), Out: "LATE-AFTER-CAPTURE"},
		slowRead: 3 * compactionCaptureDrainBudget,
		fullRead: make(chan struct{}),
		release:  make(chan struct{}),
	}
	var releaseRead sync.Once
	unblock := func() { releaseRead.Do(func() { close(window.release) }) }
	t.Cleanup(unblock)
	r.mu.Lock()
	r.opts.AuditWindow = window
	r.mu.Unlock()

	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatalf("%+v", res)
	}
	wstestutil.WaitSignal(t, "full-window read started", window.fullRead)
	// The read is blocked; the actor still serves round trips and input.
	c.doT(t, func(failf func(string, ...any)) {
		if c.summaryPending == nil || !c.compactCommand || !c.cmpActive {
			failf("rotation state lost while the read runs: pending=%v compactCommand=%v cmpActive=%v", c.summaryPending != nil, c.compactCommand, c.cmpActive)
		}
	})
	startsBefore, _, _ := b.snapshot()
	if _, err := r.Send(id, "held during the audit read"); err != nil {
		t.Fatal(err)
	}
	c.do(func() {})
	if starts, _, _ := b.snapshot(); len(starts) != len(startsBefore) {
		t.Fatal("input during the audit read started a holder")
	}
	select {
	case <-pool.called:
		t.Fatal("summarizer ran before the full-window read finished")
	default:
	}
	unblock()
	req := awaitSummaryRequest(t, pool)
	_, stream := summaryPromptParts(t, req.Prompt)
	for _, want := range []string{"prior cut output", "captured assistant body", big} {
		if !strings.Contains(stream, want) {
			t.Fatalf("summarizer span missing %.40q", want)
		}
	}
	if strings.Contains(stream, "hidden hook") {
		t.Fatal("hook reached the summarizer")
	}
	if strings.Contains(stream, "LATE-AFTER-CAPTURE") {
		t.Fatal("event past the capture boundary reached the summarizer")
	}
	if strings.Contains(stream, `"type":"evidence"`) {
		t.Fatalf("full-window read degraded to partial evidence: %.200s", stream)
	}
	window.mu.Lock()
	limits := append([]wsauditstore.WindowReadLimits(nil), window.fullLimits...)
	window.mu.Unlock()
	if len(limits) != 1 {
		t.Fatalf("full-window reads: %+v", limits)
	}
	assertRotationAuditLimits(t, limits[0])
}

// A non-interrupt stopProcess during a retired summary (a cleanup path that
// only drops a process that no longer exists) leaves the summary, its LLM
// result and its continuation intact; an explicit stop request still cuts the
// summary short onto the deterministic fallback and respawns without
// continuation.
func TestRetiredSummaryIncidentalStopKeepsLadder(t *testing.T) {
	for _, kind := range []string{"incidental", "explicit"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			r, b, id, c := pooledTestRunner(t, pool)
			release := releaseSummaryOnce(pool)
			t.Cleanup(release)
			log := pooledSummaryLogs(t, c)
			resume := true
			if res := r.Compact(c.record().WSKey, "", &resume); res.Status != "queued" {
				t.Fatalf("%+v", res)
			}
			awaitSummaryRequest(t, pool)
			var future *pendingRotation
			c.doT(t, func(failf func(string, ...any)) {
				future = c.summaryPending
				if future == nil || !future.retired || !c.compactResume {
					failf("no retired summary with continuation: pending=%+v resume=%v", future, c.compactResume)
				}
			})
			switch kind {
			case "incidental":
				c.doT(t, func(failf func(string, ...any)) {
					c.stopProcess("")
					if c.summaryPending != future || !c.compactCommand || !c.cmpActive || !c.compactResume {
						failf("incidental stop disturbed the retired summary")
					}
					if pc := c.rec.PendingCompaction; pc == nil || pc.Stage != compactStageRetired || !pc.Resume {
						failf("incidental stop cleared the retired handoff's resume: %+v", pc)
					}
				})
				select {
				case <-pool.canceled:
					t.Fatal("incidental stop canceled the summarizer")
				default:
				}
				release()
			case "explicit":
				if _, err := r.Stop(id); err != nil {
					t.Fatal(err)
				}
				wstestutil.WaitSignal(t, "summarizer canceled", pool.canceled)
			}
			wstestutil.WaitSignal(t, "rotation settled", future.done)
			if err := awaitRotation(future); err != nil {
				t.Fatalf("rotation failed: %v", err)
			}
			wstestutil.Wait(t, "respawn", func() (bool, string) {
				starts, _, _ := b.snapshot()
				return len(starts) == 2, ""
			})
			replacement := b.latest()
			if kind == "incidental" {
				assertSummaryLog(t, log, id, "outcome", "pooled")
				wstestutil.Wait(t, "continuation delivered", func() (bool, string) {
					return strings.Contains(joinedSends(replacement), "Continue the work that was pending."), joinedSends(replacement)
				})
				if _, audits := replacement.audits(); len(audits) != 1 || !strings.Contains(audits[0].Out, "pooled unique checkpoint") {
					t.Fatalf("LLM summary lost after the incidental stop: %+v", audits)
				}
				return
			}
			assertSummaryLog(t, log, id, "outcome", "deterministic_after_retire")
			if _, audits := replacement.audits(); len(audits) != 1 || strings.Contains(audits[0].Out, "pooled unique checkpoint") {
				t.Fatalf("explicit stop kept pooled prose: %+v", audits)
			}
			if _, err := r.Send(id, "after the stop"); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "replacement takes input", func() (bool, string) {
				return strings.Contains(joinedSends(replacement), "after the stop"), joinedSends(replacement)
			})
			if strings.Contains(joinedSends(replacement), "Continue the work that was pending.") {
				t.Fatal("explicit stop kept the continuation")
			}
		})
	}
}
