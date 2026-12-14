package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newLeadQueueHarness(t *testing.T, native bool, probe *restoreProbe) *leadHarness {
	t.Helper()
	h := newLeadHarness(t)
	if native {
		setNativeLeadCompaction(t, h)
	}
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	if probe != nil {
		h.opts.RestoreBundle = probe.render
	}
	return h.start()
}

func startActiveLeadTurn(t *testing.T, h *leadHarness, prompt string) (string, string) {
	t.Helper()
	id, holder := h.runLead(prompt)
	h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"))
	wstestutil.Wait(t, "lead turn running", func() (bool, string) {
		return h.state(id).Status == StatusRunning, string(h.state(id).Status)
	})
	waitHolderSeqApplied(t, h, id, holder)
	return id, holder
}

func assertPersistedLeadQueued(t *testing.T, h *leadHarness, id string, wantResume bool, wantHint string) {
	t.Helper()
	pc := h.record(id).PendingCompaction
	if pc == nil || pc.Stage != compactStageQueued || pc.Note != "" || pc.RestoreBundle || pc.Resume != wantResume || pc.Hint != wantHint {
		t.Fatalf("persisted PendingCompaction = %+v, want stage=%q note=\"\" restore_bundle=false resume=%v hint=%q",
			pc, compactStageQueued, wantResume, wantHint)
	}
}

func TestLeadCompactionRestartQueue_WSManaged(t *testing.T) {
	t.Parallel()

	t.Run("resume_true_with_coalesced_hint", func(t *testing.T) {
		t.Parallel()
		probe := &restoreProbe{state: "ws-resume-true"}
		h := newLeadQueueHarness(t, false, probe)
		id, h1 := startActiveLeadTurn(t, h, "initial task")
		key := h.record(id).WSKey

		resume := true
		const hint1 = "first queued hint"
		const hint2 = "second coalesced hint"
		if res := h.runner.CompactWithHint(key, "", &resume, hint1); res.Status != "queued" {
			t.Fatalf("first CompactWithHint = %+v, want queued", res)
		}
		if res := h.runner.CompactWithHint(key, "", nil, hint2); res.Status != "queued" || !strings.Contains(res.Reason, compactHintAppended) {
			t.Fatalf("coalesced CompactWithHint = %+v, want %q", res, compactHintAppended)
		}
		wantHint := hint1 + "\n\n" + hint2
		assertPersistedLeadQueued(t, h, id, true, wantHint)

		h.restart()
		c2 := waitReplaySettled(t, h, id)
		c2.doT(t, func(failf func(string, ...any)) {
			if c2.compactPending == nil || !c2.compactPending.resume || c2.compactPending.hint != wantHint {
				failf("restored compactPending = %+v, want resume=true hint=%q", c2.compactPending, wantHint)
				return
			}
			if c2.compactNote != "" {
				failf("unexpected compactNote before rotation: %q", c2.compactNote)
				return
			}
		})

		h.holders.out(h1, turnLines("sess-1", "u1", "pre-rotation turn done")...)
		var h2 string
		wstestutil.Wait(t, "ws-managed rotation started replacement holder", func() (bool, string) {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1 && len(h.userInputs(h2)) == 1, fmt.Sprintf("h2=%q", h2)
		})
		cont := h.userInputs(h2)[0]
		if !strings.Contains(cont, "restore[ws-resume-true]") || !strings.Contains(cont, "cause=compaction") ||
			!strings.Contains(cont, "Continue the work that was pending.") ||
			!strings.Contains(cont, hint1) || !strings.Contains(cont, hint2) {
			t.Fatalf("continuation input missing restore/continue/hints: %q", cont)
		}
		wstestutil.Wait(t, "PendingCompaction cleared after continuation", func() (bool, string) {
			return h.record(id).PendingCompaction == nil, fmt.Sprintf("pc=%+v", h.record(id).PendingCompaction)
		})
		h.holders.out(h2, turnLines("sess-2", "u2", "continued ok")...)
		h.idle(id)
	})

	t.Run("resume_false_retains_completed_until_next_real_input", func(t *testing.T) {
		t.Parallel()
		probe := &restoreProbe{state: "ws-resume-false"}
		h := newLeadQueueHarness(t, false, probe)
		id, h1 := startActiveLeadTurn(t, h, "initial task")
		key := h.record(id).WSKey

		resume := false
		const hint = "preserve completed note hint"
		if res := h.runner.CompactWithHint(key, "", &resume, hint); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}
		assertPersistedLeadQueued(t, h, id, false, hint)

		h.restart()
		c2 := waitReplaySettled(t, h, id)
		c2.doT(t, func(failf func(string, ...any)) {
			if c2.compactPending == nil || c2.compactPending.resume || c2.compactPending.hint != hint {
				failf("restored compactPending = %+v, want resume=false hint=%q", c2.compactPending, hint)
				return
			}
		})

		h.holders.out(h1, turnLines("sess-1", "u1", "pre-rotation turn done")...)
		var h2 string
		wstestutil.Wait(t, "ws-managed rotation completed onto replacement holder", func() (bool, string) {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1 && rec.HostPID != 0 && rec.PendingCompaction != nil && rec.PendingCompaction.Stage == compactStageCompleted,
				fmt.Sprintf("holder=%q pc=%+v", h2, rec.PendingCompaction)
		})
		h.quiesce(id)

		if got := h.userInputs(h2); len(got) != 0 {
			t.Fatalf("resume=false rotation sent premature continuation: %q", got)
		}
		pc := h.record(id).PendingCompaction
		if pc == nil || pc.Stage != compactStageCompleted || pc.Resume || !pc.RestoreBundle || !strings.Contains(pc.Note, "<compaction-checkpoint") || !strings.Contains(pc.Note, hint) {
			t.Fatalf("completed PendingCompaction = %+v, want stage=completed resume=false restore_bundle=true checkpoint+hint", pc)
		}

		// Completed handoff survives another daemon restart until real user input arrives.
		h.restart()
		c3 := waitReplaySettled(t, h, id)
		if got := h.userInputs(h2); len(got) != 0 {
			t.Fatalf("restart after completed resume=false sent premature input: %q", got)
		}
		if persisted := h.record(id).PendingCompaction; persisted == nil || persisted.Stage != compactStageCompleted {
			t.Fatalf("completed PendingCompaction lost across restart: %+v", persisted)
		}
		c3.doT(t, func(failf func(string, ...any)) {
			if c3.compactNote == "" || c3.compactResume {
				failf("restored completed note=%q resume=%v", c3.compactNote, c3.compactResume)
				return
			}
		})

		h.send(id, "next real input")
		wstestutil.Wait(t, "next real input delivered with retained compaction note", func() (bool, string) {
			return len(h.userInputs(h2)) == 1, fmt.Sprintf("inputs=%d", len(h.userInputs(h2)))
		})
		delivered := h.userInputs(h2)[0]
		if !strings.Contains(delivered, "restore[ws-resume-false]") || !strings.Contains(delivered, "cause=compaction") ||
			!strings.Contains(delivered, "<compaction-checkpoint") || !strings.Contains(delivered, hint) ||
			!strings.Contains(delivered, "next real input") || strings.Contains(delivered, "Continue the work that was pending.") {
			t.Fatalf("next real input = %q", delivered)
		}
		wstestutil.Wait(t, "completed PendingCompaction cleared on real input", func() (bool, string) {
			return h.record(id).PendingCompaction == nil, fmt.Sprintf("pc=%+v", h.record(id).PendingCompaction)
		})
		h.holders.out(h2, turnLines("sess-2", "u2", "done")...)
		h.idle(id)
	})
}

func TestLeadCompactionRestartQueue_NativeCompact(t *testing.T) {
	t.Parallel()

	for _, resume := range []bool{true, false} {
		t.Run(fmt.Sprintf("resume_%v", resume), func(t *testing.T) {
			t.Parallel()
			probe := &restoreProbe{state: fmt.Sprintf("native-%v", resume)}
			h := newLeadQueueHarness(t, true, probe)
			id, holder := startActiveLeadTurn(t, h, "native task")
			key := h.record(id).WSKey

			r := resume
			res := h.runner.CompactWithHint(key, "", &r, "dropped native hint")
			if res.Status != "queued" || !strings.Contains(res.Reason, compactHintNotAppliedNative) {
				t.Fatalf("CompactWithHint = %+v, want queued with %q", res, compactHintNotAppliedNative)
			}
			coalesced := h.runner.CompactWithHint(key, "", nil, "second dropped hint")
			if coalesced.Status != "queued" || !strings.Contains(coalesced.Reason, compactHintNotAppliedNative) {
				t.Fatalf("coalesced CompactWithHint = %+v, want %q", coalesced, compactHintNotAppliedNative)
			}
			assertPersistedLeadQueued(t, h, id, resume, "")

			h.restart()
			c2 := waitReplaySettled(t, h, id)
			c2.doT(t, func(failf func(string, ...any)) {
				if c2.compactPending == nil || c2.compactPending.resume != resume || c2.compactPending.hint != "" {
					failf("restored native compactPending = %+v, want resume=%v hint=\"\"", c2.compactPending, resume)
					return
				}
			})

			h.holders.out(holder, turnLines("sess-1", "u1", "turn done")...)
			wstestutil.Wait(t, "native /compact dispatched on surviving holder", func() (bool, string) {
				return countCompactInputs(h.userInputs(holder)) == 1, fmt.Sprintf("inputs=%q", h.userInputs(holder))
			})
			if gotHolder := h.record(id).HolderID; gotHolder != holder {
				t.Fatalf("native lead rotated holder from %q to %q", holder, gotHolder)
			}
			wstestutil.Wait(t, "queued PendingCompaction cleared on native /compact dispatch", func() (bool, string) {
				return h.record(id).PendingCompaction == nil, fmt.Sprintf("pc=%+v", h.record(id).PendingCompaction)
			})

			compactBoundary(h, id, holder)
			if resume {
				wstestutil.Wait(t, "native continuation sent", func() (bool, string) {
					return len(h.userInputs(holder)) == 3, fmt.Sprintf("inputs=%d", len(h.userInputs(holder)))
				})
				cont := h.userInputs(holder)[2]
				if !strings.Contains(cont, "restore[native-true]") || !strings.Contains(cont, "cause=compaction") ||
					!strings.Contains(cont, "Continue the work that was pending.") || strings.Contains(cont, "dropped") {
					t.Fatalf("native continuation = %q", cont)
				}
				h.holders.out(holder, turnLines("sess-1", "u2", "resumed")...)
				h.idle(id)
				return
			}

			h.idle(id)
			if got := h.userInputs(holder); len(got) != 2 {
				t.Fatalf("native resume=false sent premature continuation: %q", got)
			}
			h.send(id, "next input after native")
			wstestutil.Wait(t, "next input delivered with native restore", func() (bool, string) {
				return len(h.userInputs(holder)) == 3, fmt.Sprintf("inputs=%d", len(h.userInputs(holder)))
			})
			got := h.userInputs(holder)[2]
			if !strings.Contains(got, "restore[native-false]") || !strings.Contains(got, "cause=compaction") ||
				!strings.Contains(got, "next input after native") || strings.Contains(got, "Continue the work that was pending.") {
				t.Fatalf("next input after native resume=false = %q", got)
			}
			h.holders.out(holder, turnLines("sess-1", "u2", "done")...)
			h.idle(id)
		})
	}
}

func TestLeadCompactionRestartQueue_DeadHolderDropsQueuedToRestartRestore(t *testing.T) {
	t.Parallel()
	probe := &restoreProbe{state: "dead-holder-restart"}
	h := newLeadQueueHarness(t, false, probe)
	id, holder := startActiveLeadTurn(t, h, "initial task")
	key := h.record(id).WSKey

	resume := true
	if res := h.runner.CompactWithHint(key, "", &resume, "dead-holder-hint"); res.Status != "queued" {
		t.Fatalf("CompactWithHint = %+v, want queued", res)
	}
	assertPersistedLeadQueued(t, h, id, true, "dead-holder-hint")

	h.runner.Close()
	dir := wsdashboard.SessionDir(h.dir, id)
	rec, err := readRecord(dir)
	if err != nil {
		t.Fatalf("readRecord: %v", err)
	}
	rec.HolderID = ""
	rec.HostPID = 0
	rec.HolderSeq = 0
	if err := writeRecord(dir, rec); err != nil {
		t.Fatalf("writeRecord: %v", err)
	}
	h.holders.vanish(holder)

	h.start()
	wstestutil.WaitSignal(t, "runner rejoined", h.runner.rejoined)
	var c2 *conv
	wstestutil.Wait(t, "conversation loaded after boot", func() (bool, string) {
		c2 = h.runner.conv(id)
		return c2 != nil, "waiting for conv"
	})
	h.quiesce(id)

	c2.doT(t, func(failf func(string, ...any)) {
		if pc := c2.record().PendingCompaction; c2.compactPending != nil || pc != nil {
			failf("dead holder did not drop queued compaction: compactPending=%+v pc=%+v", c2.compactPending, pc)
			return
		}
		if c2.compactNote != restartRestoreMarker {
			failf("compactNote = %q, want %q", c2.compactNote, restartRestoreMarker)
			return
		}
	})
	if persisted := h.record(id).PendingCompaction; persisted != nil {
		t.Fatalf("dead holder left persisted PendingCompaction: %+v", persisted)
	}

	h.send(id, "fresh input after dead holder")
	h2 := h.holder(id)
	wstestutil.Wait(t, "fresh input delivered with restart restore", func() (bool, string) {
		return len(h.userInputs(h2)) == 1, fmt.Sprintf("inputs=%d", len(h.userInputs(h2)))
	})
	got := h.userInputs(h2)[0]
	if !strings.Contains(got, "restore[dead-holder-restart]") || !strings.Contains(got, "cause=restart") ||
		!strings.Contains(got, "fresh input after dead holder") || strings.Contains(got, "dead-holder-hint") || strings.Contains(got, "cause=compaction") {
		t.Fatalf("dead holder recovery input = %q", got)
	}
	h.holders.out(h2, turnLines("sess-2", "u2", "done")...)
	h.idle(id)
}

func TestLeadCompactionRestartQueue_LossyRestore(t *testing.T) {
	t.Parallel()

	t.Run("lead_draft_with_hint", func(t *testing.T) {
		t.Parallel()
		probe := &restoreProbe{state: "lossy-draft"}
		h := newLeadQueueHarness(t, false, probe)
		id, h1 := startActiveLeadTurn(t, h, "draft task")
		key := h.record(id).WSKey

		resume := true
		const draftSummary = "UNPERSISTED_LEAD_DRAFT_ONLY"
		const hint = "lossy draft kept hint"
		draft := &wscompact.LeadDraft{
			Prose: []string{draftSummary},
		}
		if res := h.runner.CompactWithSummary(key, "", &resume, draft); res.Status != "queued" {
			t.Fatalf("CompactWithSummary = %+v, want queued", res)
		}
		if res := h.runner.CompactWithHint(key, "", nil, hint); res.Status != "queued" || !strings.Contains(res.Reason, compactHintAppended) {
			t.Fatalf("CompactWithHint = %+v, want %q", res, compactHintAppended)
		}
		assertPersistedLeadQueued(t, h, id, true, hint)

		h.restart()
		c2 := waitReplaySettled(t, h, id)
		c2.doT(t, func(failf func(string, ...any)) {
			req := c2.compactPending
			if req == nil || req.lead != nil || req.forceRotate || req.rotate || !req.resume || req.hint != hint {
				failf("restored compactPending = %+v, want plain request with resume=true hint=%q", req, hint)
				return
			}
		})

		h.holders.out(h1, turnLines("sess-1", "u1", "draft turn end")...)
		var h2 string
		wstestutil.Wait(t, "lossy draft rotated via fallback summary", func() (bool, string) {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1 && len(h.userInputs(h2)) == 1, fmt.Sprintf("h2=%q", h2)
		})
		cont := h.userInputs(h2)[0]
		if !strings.Contains(cont, "Continue the work that was pending.") || !strings.Contains(cont, hint) || strings.Contains(cont, draftSummary) {
			t.Fatalf("lossy draft continuation = %q", cont)
		}
		h.holders.out(h2, turnLines("sess-2", "u2", "done")...)
		h.idle(id)
	})

	t.Run("force_rotate_on_native_lead", func(t *testing.T) {
		t.Parallel()
		probe := &restoreProbe{state: "lossy-force-rotate"}
		h := newLeadQueueHarness(t, true, probe)
		id, holder := startActiveLeadTurn(t, h, "force rotate task")
		key := h.record(id).WSKey

		resume := true
		const hint = "force rotate hint preserved on queued record"
		if res := h.runner.compactSession(key, "", &resume, nil, true, hint); res.Status != "queued" {
			t.Fatalf("compactSession(forceRotate=true) = %+v, want queued", res)
		}
		assertPersistedLeadQueued(t, h, id, true, hint)

		h.restart()
		c2 := waitReplaySettled(t, h, id)
		c2.doT(t, func(failf func(string, ...any)) {
			req := c2.compactPending
			if req == nil || req.forceRotate || req.rotate || req.lead != nil || !req.resume || req.hint != hint {
				failf("restored compactPending = %+v, want plain request with resume=true hint=%q", req, hint)
				return
			}
		})

		// Native-mode lead executes restored plain request as native /compact (not rotation).
		h.holders.out(holder, turnLines("sess-1", "u1", "turn done")...)
		wstestutil.Wait(t, "native /compact dispatched after lossy forceRotate restore", func() (bool, string) {
			return countCompactInputs(h.userInputs(holder)) == 1, fmt.Sprintf("inputs=%q", h.userInputs(holder))
		})
		if gotHolder := h.record(id).HolderID; gotHolder != holder {
			t.Fatalf("native lead rotated holder from %q to %q", holder, gotHolder)
		}
		compactBoundary(h, id, holder)
		wstestutil.Wait(t, "native continuation sent", func() (bool, string) {
			return len(h.userInputs(holder)) == 3, fmt.Sprintf("inputs=%d", len(h.userInputs(holder)))
		})
		h.holders.out(holder, turnLines("sess-1", "u2", "done")...)
		h.idle(id)
	})
}

func TestLeadCompactionRestartQueue_T0DowngradeSafety(t *testing.T) {
	t.Parallel()
	probe := &restoreProbe{state: "t0-downgrade"}
	h := newLeadQueueHarness(t, false, probe)
	id, holder := startActiveLeadTurn(t, h, "t0 task")
	key := h.record(id).WSKey

	resume := true
	const hint = "t0-downgrade-hint"
	if res := h.runner.CompactWithHint(key, "", &resume, hint); res.Status != "queued" {
		t.Fatalf("CompactWithHint = %+v, want queued", res)
	}
	h.quiesce(id)
	h.runner.Close()
	h.holders.restart()

	dir := wsdashboard.SessionDir(h.dir, id)
	rec, err := readRecord(dir)
	if err != nil {
		t.Fatalf("readRecord: %v", err)
	}
	if rec.PendingCompaction == nil {
		t.Fatal("missing PendingCompaction on disk")
	}
	rawPC, err := json.Marshal(rec.PendingCompaction)
	if err != nil {
		t.Fatalf("json.Marshal(PendingCompaction): %v", err)
	}
	var pcFields map[string]any
	if err := json.Unmarshal(rawPC, &pcFields); err != nil {
		t.Fatalf("json.Unmarshal(map): %v", err)
	}
	allowed := []string{"note", "restore_bundle", "resume", "resume_internal", "origin", "rotated_after_sends", "stage", "after_seq", "hint"}
	for k := range pcFields {
		if !slices.Contains(allowed, k) {
			t.Fatalf("PendingCompaction emitted new JSON field %q not in v0.55.8 schema: %s", k, rawPC)
		}
	}
	if gotNote, _ := pcFields["note"].(string); gotNote != "" {
		t.Fatalf("PendingCompaction JSON note = %q, want empty for v0.55.8 T0 safety: %s", gotNote, rawPC)
	}
	if rb, _ := pcFields["restore_bundle"].(bool); rb {
		t.Fatalf("PendingCompaction JSON restore_bundle = true, want false/omitted for v0.55.8 T0 safety: %s", rawPC)
	}

	// Simulate v0.55.8's restorePendingCompaction fallthrough when pc.Stage=="queued"
	// is skipped for a lead (v0.55.8:compaction.go:130 -> :157-181) and verify
	// v0.55.8 record rewrite preserves all fields.
	type v0558PendingCompaction struct {
		Note              string  `json:"note"`
		RestoreBundle     bool    `json:"restore_bundle,omitempty"`
		Resume            bool    `json:"resume,omitempty"`
		ResumeInternal    bool    `json:"resume_internal,omitempty"`
		Origin            string  `json:"origin,omitempty"`
		RotatedAfterSends *uint64 `json:"rotated_after_sends,omitempty"`
		Stage             string  `json:"stage,omitempty"`
		AfterSeq          uint64  `json:"after_seq,omitempty"`
		Hint              string  `json:"hint,omitempty"`
	}
	var oldPC v0558PendingCompaction
	if err := json.Unmarshal(rawPC, &oldPC); err != nil {
		t.Fatalf("v0.55.8 unmarshal failed: %v", err)
	}
	if oldPC.Note != "" || oldPC.RestoreBundle || oldPC.Stage != compactStageQueued || !oldPC.Resume || oldPC.Hint != hint {
		t.Fatalf("v0.55.8 decoded PendingCompaction = %+v", oldPC)
	}
	rewrittenRaw, err := json.Marshal(oldPC)
	if err != nil {
		t.Fatalf("v0.55.8 re-marshal: %v", err)
	}
	var fallthroughPC PendingCompaction
	if err := json.Unmarshal(rewrittenRaw, &fallthroughPC); err != nil {
		t.Fatalf("unmarshal rewritten: %v", err)
	}
	// Trigger v0.55.8's fallthrough branch (Stage!="queued" skips lines 130-146 and
	// reaches lines 157-181 with RestoreBundle=false and Note="").
	fallthroughPC.Stage = ""
	sim := &conv{
		r:   &Runner{opts: Options{RestoreBundle: probe.render}},
		rec: Record{Lead: true, Backend: BackendClaude, WSKey: key},
	}
	sim.restorePendingCompaction(&fallthroughPC)
	if sim.compactNote != "" {
		t.Fatalf("v0.55.8 fallthrough produced non-empty compactNote %q (would send premature continuation)", sim.compactNote)
	}
	if len(probe.snapshot()) != 0 {
		t.Fatalf("v0.55.8 fallthrough invoked RestoreBundle: %+v", probe.snapshot())
	}

	// Re-write the v0.55.8 round-tripped PendingCompaction (with no new turn)
	// and verify reopening with the new daemon still executes the queued compaction.
	var roundTripped PendingCompaction
	if err := json.Unmarshal(rewrittenRaw, &roundTripped); err != nil {
		t.Fatalf("unmarshal roundTripped: %v", err)
	}
	rec.PendingCompaction = &roundTripped
	if err := writeRecord(dir, rec); err != nil {
		t.Fatalf("writeRecord: %v", err)
	}

	h.start()
	c2 := waitReplaySettled(t, h, id)
	c2.doT(t, func(failf func(string, ...any)) {
		if c2.compactPending == nil || !c2.compactPending.resume || c2.compactPending.hint != hint {
			failf("reopened compactPending = %+v, want resume=true hint=%q", c2.compactPending, hint)
			return
		}
	})
	h.holders.out(holder, turnLines("sess-1", "u1", "turn done")...)
	var h2 string
	wstestutil.Wait(t, "reopened lead executed queued compaction after v0.55.8 round-trip", func() (bool, string) {
		r := h.record(id)
		h2 = r.HolderID
		return h2 != "" && h2 != holder && len(h.userInputs(h2)) == 1, fmt.Sprintf("h2=%q", h2)
	})
	if !strings.Contains(h.userInputs(h2)[0], hint) || !strings.Contains(h.userInputs(h2)[0], "Continue the work that was pending.") {
		t.Fatalf("reopened continuation = %q", h.userInputs(h2)[0])
	}
	h.holders.out(h2, turnLines("sess-2", "u2", "done")...)
	h.idle(id)
}
