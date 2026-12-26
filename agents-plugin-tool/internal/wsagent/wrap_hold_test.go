package wsagent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func TestHolderIdleReplay(t *testing.T) {
	for _, tc := range []struct {
		name                string
		idle, first, target uint64
		lost                bool
	}{
		{"empty unknown", 0, 8, 7, true},
		{"empty idle", 7, 8, 7, false},
		{"retained suffix", 7, 8, 9, false},
		{"lost after idle", 7, 9, 9, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, h := claudeReplayInitFixture(t, false)
			h.resumeFrom(Record{HolderSeq: tc.target, HolderIdleSeq: tc.idle})
			h.replayUntil(tc.first, tc.target)
			for seq := tc.first; seq <= tc.target; seq++ {
				if len(p.events) != 0 {
					t.Fatal("replay ended before retained suffix")
				}
				h.event(wsholder.Event{Event: "output", Seq: seq, Stream: "stderr"})
			}
			if h.replaying || h.last != tc.target || len(p.events) != 1 {
				t.Fatalf("replaying=%v last=%d events=%d", h.replaying, h.last, len(p.events))
			}
			if e := <-p.events; !e.ReplayDone || e.ReplayLost != tc.lost {
				t.Fatalf("replay done=%v lost=%v", e.ReplayDone, e.ReplayLost)
			}
		})
	}
}

func TestHolderIdleGap(t *testing.T) {
	for _, tc := range []struct {
		name     string
		idle, to uint64
		gap      bool
	}{
		{"before idle", 7, 6, false},
		{"through idle", 7, 8, false},
		{"past idle", 7, 9, true},
		{"no proof", 0, 8, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, h := claudeReplayInitFixture(t, false)
			h.idleSeq = tc.idle
			h.replayUntil(1, tc.to-1)
			h.event(wsholder.Event{Event: "gap", From: 1, To: tc.to})
			if h.last != tc.to-1 || h.replaying {
				t.Fatalf("gap left replay at %d, replaying=%v", h.last, h.replaying)
			}
			if tc.gap && (len(p.events) == 0 || !(<-p.events).ReplayGap) {
				t.Fatal("missing loss notification")
			}
			if len(p.events) != 1 || !(<-p.events).ReplayDone {
				t.Fatal("expected only replay completion after gap handling")
			}
		})
	}
}

func TestHolderIdleOlderWriter(t *testing.T) {
	rec := Record{HolderID: "h1", HolderSeq: 17, HolderIdleSeq: 17, HolderIdleSends: 3, Sends: 3}
	var old preSidecarRecord
	if err := json.Unmarshal(mustJSON(t, rec), &old); err != nil {
		t.Fatal(err)
	}
	if string(old.unknown["holder_idle_seq"]) != "17" || string(old.unknown["holder_idle_sends"]) != "3" {
		t.Fatal("legacy codec dropped idle proof")
	}
	old.Label = "legacy edit"
	for _, sends := range []uint64{3, 4} {
		old.Sends = sends
		var next Record
		if err := json.Unmarshal(mustJSON(t, old), &next); err != nil {
			t.Fatal(err)
		}
		if next.HolderIdleSeq != 17 || next.HolderIdleSends != 3 || next.Sends != sends || next.Label != old.Label {
			t.Fatal("legacy rewrite lost record members")
		}
		p, h := claudeReplayInitFixture(t, false)
		h.resumeFrom(next)
		h.replayUntil(18, 17)
		if len(p.events) != 1 || (<-p.events).ReplayLost != (sends != 3) {
			t.Fatalf("wrong replay decision after legacy sends=%d", sends)
		}
	}
	rec.clearHolderIdle()
	if strings.Contains(string(mustJSON(t, rec)), "holder_idle_") {
		t.Fatal("cleared proof persisted")
	}
}

func TestHolderIdleEmptyRingDrainsQueuedInput(t *testing.T) {
	h := newLeadHarness(t).start()
	id, holder := h.runLead("one")
	h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"))
	// Wait for the mapper's automatic requests so the idle line is last.
	eventually(t, "context request", func() bool {
		return strings.Contains(strings.Join(h.holders.inputs(holder, "control_request"), ""), "ws-context-1")
	})
	h.holders.out(holder, replyLine("u1", "done"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	waitHolderSeqApplied(t, h, id, holder)
	c := h.runner.conv(id)
	rec := h.record(id)
	n := h.holders.records(holder)
	if n == 0 || rec.HolderIdleSeq != uint64(n) || rec.HolderSeq < rec.HolderIdleSeq || rec.HolderIdleSends != rec.Sends {
		t.Fatalf("idle=%d/%d cursor=%d sends=%d records=%d", rec.HolderIdleSeq, rec.HolderIdleSends, rec.HolderSeq, rec.Sends, n)
	}
	h.runner.Close()
	h.holders.restart()
	h.holders.trim(holder, n)
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{"two"}, User: true}, h.opts.Now()); err != nil {
		t.Fatal(err)
	}
	h.start()
	c = waitReplaySettled(t, h, id)
	eventually(t, "prompt submitted on the same holder", func() bool {
		return slices.Equal(h.userInputs(holder), append(h.envelopes("one"), withRejoinPosture(h.envelope("two"))))
	})
	h.quiesce(id)
	if rec = h.record(id); rec.HolderIdleSeq != 0 || rec.HolderIdleSends != 0 || rec.HolderID != holder {
		t.Fatal("prompt retained idle proof or replaced the holder")
	}
	c.doT(t, func(failf func(string, ...any)) {
		if c.wrapHold || !c.turn {
			failf("queued prompt was not admitted")
		}
	})
}

func TestHolderIdleRevocation(t *testing.T) {
	for _, action := range []string{"prompt", "unsolicited", "release"} {
		t.Run(action, func(t *testing.T) {
			h := newLeadHarness(t).start()
			id, holder := h.runLead("one")
			h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
			h.idle(id)
			waitHolderSeqApplied(t, h, id, holder)
			if h.record(id).HolderIdleSeq == 0 {
				t.Fatal("missing idle marker")
			}
			switch action {
			case "prompt":
				written := make(chan Record, 1)
				h.holders.set(func() {
					h.holders.onInput = func(_ string, data []byte, _ bool) {
						if strings.Contains(string(data), `"type":"user"`) {
							rec, _ := h.readRecord(id)
							written <- rec
						}
					}
				})
				h.send(id, "next")
				if len(written) != 1 {
					t.Fatal("missing prompt write")
				}
				if rec := <-written; rec.HolderID != holder || rec.HolderIdleSeq != 0 || rec.HolderIdleSends != 0 || len(rec.Queued) == 0 {
					t.Fatal("idle proof was not cleared before submission")
				}
			case "unsolicited":
				h.holders.out(holder, stateLine(HarnessRunning))
				waitHolderSeqApplied(t, h, id, holder)
			case "release":
				if _, err := h.runner.Stop(id); err != nil {
					t.Fatal(err)
				}
			}
			if rec := h.record(id); rec.HolderIdleSeq != 0 || rec.HolderIdleSends != 0 {
				t.Fatal("stale idle proof")
			}
		})
	}
}

func wrappedLead(t *testing.T, backend string) (*leadHarness, *leverTimers, string, string) {
	t.Helper()
	timers := &leverTimers{}
	var h *leadHarness
	var id, holder string
	if backend == BackendAgy {
		var fake *agyFake
		h, fake = newAgyLeadHarness(t)
		h.endpoint = "http://127.0.0.1:1"
		h.opts.Timer = timers.start
		h.start()
		id = h.lead(BackendAgy, LeadOptions{}).ID
		fake.replyID = id
		h.send(id, "first")
		holder = h.holder(id)
		eventually(t, "first AGY prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 && h.record(id).SessionID == "agy-s1" })
	} else {
		h = newLeadHarness(t)
		h.opts.Timer = timers.start
		h.start()
		id, holder = h.runLead("first")
		h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"))
		h.sync(id, holder)
	}
	h.runner.Close()
	h.holders.restart()
	n := h.holders.records(holder)
	if n == 0 {
		t.Fatal("no ring to evict")
	}
	h.holders.trim(holder, n)
	h.start()
	c := waitReplaySettled(t, h, id)
	c.doT(t, func(failf func(string, ...any)) {
		if !c.wrapHold || !c.turn || c.wrapGraceC != nil {
			failf("lost replay did not hold without an interrupt")
		}
	})
	return h, timers, id, holder
}

func interruptWrappedLead(t *testing.T, h *leadHarness, id string, probed bool) {
	t.Helper()
	if _, _, err := h.runner.Interrupt(id); err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if !c.wrapHold || !c.interruptAsked || (c.wrapGraceC == nil) != probed || (c.wrapGraceStop == nil) != probed {
			failf("interrupt held=%v asked=%v armed=%v probed=%v", c.wrapHold, c.interruptAsked, c.wrapGraceC != nil, probed)
		}
	})
}

func wrapGraceIndex(t *testing.T, timers *leverTimers) int {
	t.Helper()
	timers.mu.Lock()
	defer timers.mu.Unlock()
	i := slices.Index(timers.durs, 8*time.Second)
	if i < 0 {
		t.Fatalf("no 8s timer in %v", timers.durs)
	}
	return i
}

func TestWrapHoldCancelGraceResumesAGY(t *testing.T) {
	h, timers, id, holder := wrappedLead(t, BackendAgy)
	interruptWrappedLead(t, h, id, false)
	h.send(id, "queued")
	if h.state(id).Held != 1 || len(h.holders.acpInputs(holder, "session/cancel")) != 1 {
		t.Fatal("first interrupt must cancel and hold queued input")
	}
	timers.fire(t, wrapGraceIndex(t, timers))
	eventually(t, "cold resume and queued prompt", func() bool {
		fresh := h.record(id).HolderID
		return fresh != "" && fresh != holder && len(agyPromptIDs(h, fresh)) == 1
	})
	rec := h.record(id)
	resumes := h.holders.acpInputs(rec.HolderID, "session/resume")
	prompts := h.holders.acpInputs(rec.HolderID, "session/prompt")
	if rec.SessionID != "agy-s1" || len(resumes) != 1 || acpField(t, resumes[0], "sessionId") != "agy-s1" || len(prompts) != 1 || !strings.Contains(string(prompts[0]), "queued") {
		t.Fatal("wrong resume identity or queued input")
	}
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if c.wrapHold || c.interruptAsked || c.wrapGraceC != nil || c.wrapGraceStop != nil || !c.turn {
			failf("new turn inherited the interrupted hold")
		}
	})
}

func TestWrapHoldTurnEndDisarmsGrace(t *testing.T) {
	h, timers, id, holder := wrappedLead(t, BackendClaude)
	interruptWrappedLead(t, h, id, false)
	i := wrapGraceIndex(t, timers)
	_, before := timers.counts()
	h.holders.out(holder, stateLine(HarnessRunning), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	waitHolderSeqApplied(t, h, id, holder)
	if _, after := timers.counts(); after <= before {
		t.Fatal("grace timer not stopped")
	}
	timers.fire(t, i)
	h.send(id, "next")
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if c.wrapHold || c.wrapGraceC != nil || c.wrapGraceStop != nil || !c.turn || c.rec.HolderID != holder {
			failf("stale grace outlived the held turn")
		}
	})
}

func TestWrapHoldSecondInterrupt(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendAgy, BackendPiRPC, BackendCodex} {
		t.Run(backend, func(t *testing.T) {
			var h *leadHarness
			var id string
			probed := backend == BackendPiRPC || backend == BackendCodex
			switch backend {
			case BackendPiRPC:
				f := newPiHostedFixture(t, true, true, false)
				h, id = f.leadHarness, f.id
			case BackendCodex:
				var fake *codexFake
				h, fake = newCodexLeadHarness(t)
				h.startAt(codexSyntheticEndpoint)
				id = h.lead(BackendCodex, LeadOptions{}).ID
				fake.replyID = id
				h.send(id, "first")
				codexApplied(t, h, id, h.holder(id))
			default:
				h, _, id, _ = wrappedLead(t, backend)
			}
			c := h.runner.conv(id)
			if probed {
				// Model a running probe response without a subsequent TurnEnd.
				c.doT(t, func(failf func(string, ...any)) {
					if !c.turn || controlsFor(c.proc).turns == nil {
						failf("missing probed turn")
					}
					c.wrapHold = true
				})
			}
			session := h.record(id).SessionID
			interruptWrappedLead(t, h, id, probed)
			if _, _, err := h.runner.Interrupt(id); err != nil {
				t.Fatal(err)
			}
			c.doT(t, func(failf func(string, ...any)) {
				if c.wrapHold || c.interruptAsked || c.turn || c.proc != nil || c.wrapGraceC != nil || c.wrapGraceStop != nil || c.rec.HolderID != "" || c.rec.SessionID != session {
					failf("second interrupt did not retire the held process cleanly")
				}
			})
		})
	}
}

func TestWrapHoldPendingSummaryInterrupt(t *testing.T) {
	for _, retired := range []bool{false, true} {
		t.Run(map[bool]string{false: "pending", true: "retired"}[retired], func(t *testing.T) {
			h, _, id, _ := wrappedLead(t, BackendClaude)
			c := h.runner.conv(id)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			c.do(func() {
				c.summaryPending = &pendingRotation{retired: retired, cancel: cancel, done: make(chan struct{})}
			})
			interruptWrappedLead(t, h, id, false)
			if context.Cause(ctx) != errSummaryInterrupted {
				t.Fatal("summary cancellation was skipped")
			}
			if _, _, err := h.runner.Interrupt(id); err != nil {
				t.Fatal(err)
			}
			if h.state(id).Process {
				t.Fatal("summary masked second click")
			}
		})
	}
}
