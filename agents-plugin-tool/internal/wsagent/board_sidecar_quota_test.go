package wsagent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func quotaTestRunner(now *time.Time, adm *wslive.QuotaAdmission, legacy *int64) *Runner {
	return &Runner{opts: Options{
		Now: func() time.Time { return *now },
		QuotaAdmissionForSlot: func(backend, slotID, model string) wslive.QuotaAdmission {
			return *adm
		},
		QuotaResetAtForSlot: func(backend, slotID, model string) int64 {
			if legacy == nil {
				return 0
			}
			return *legacy
		},
	}}
}

func TestBoardSidecarUnknownResetCooldownFiniteExactAndProbe(t *testing.T) {
	anchor := time.Date(2026, 12, 19, 12, 0, 0, 123456789, time.UTC)
	now := anchor.Add(time.Minute)
	adm := wslive.QuotaAdmission{}
	legacy := anchor.Add(time.Hour).UnixMilli()
	r := quotaTestRunner(&now, &adm, &legacy)
	rec := Record{Backend: BackendClaude, Model: "m", AccountSlotID: "slot-a",
		BoardSidecarQuota: true, BoardSidecarResetAt: 0,
		LastActiveAt: anchor.Format(time.RFC3339Nano), CreatedAt: anchor.Add(-time.Hour).Format(time.RFC3339Nano)}

	// Missing admission evidence (zero HealthyProbeAt) never clears, and the
	// legacy >=90% reset lookup alone is not health evidence either.
	if !r.sidecarExhausted(rec) {
		t.Fatal("unknown-reset quarantine cleared on missing evidence at +1m")
	}
	// A probe completed at or before the failure does not qualify.
	adm.HealthyProbeAt = anchor.UnixMilli()
	if !r.sidecarExhausted(rec) {
		t.Fatal("probe at the failure instant cleared the cooldown")
	}
	adm.HealthyProbeAt = anchor.Add(-time.Millisecond).UnixMilli()
	if !r.sidecarExhausted(rec) {
		t.Fatal("older probe cleared the cooldown")
	}
	// A qualifying fresh probe (strictly after the failure) clears at once;
	// the producer guarantees same normalized slot/model group.
	adm.HealthyProbeAt = anchor.Add(time.Millisecond).UnixMilli()
	if r.sidecarExhausted(rec) {
		t.Fatal("fresh healthy probe did not clear the cooldown")
	}
	adm = wslive.QuotaAdmission{}

	// Finite exact expiry: still exhausted 1ms before anchor+5m, clear at it,
	// and repeated checks never slide it.
	now = anchor.Add(boardSidecarUnknownResetCooldown - time.Millisecond)
	for range 3 {
		if !r.sidecarExhausted(rec) {
			t.Fatalf("cooldown expired early at %v", now)
		}
	}
	now = anchor.Add(boardSidecarUnknownResetCooldown)
	if r.sidecarExhausted(rec) {
		t.Fatal("cooldown still active at anchor+5m")
	}

	// Legacy missing LastActiveAt falls back to CreatedAt (long past), so the
	// bound has already expired instead of locking forever.
	legacyRec := Record{Backend: BackendClaude, Model: "m", BoardSidecarQuota: true,
		CreatedAt: anchor.Add(-time.Hour).Format(time.RFC3339)}
	now = anchor
	if r.sidecarExhausted(legacyRec) {
		t.Fatal("legacy missing-anchor quarantine locked past its bound")
	}
	bare := Record{Backend: BackendClaude, Model: "m", BoardSidecarQuota: true}
	if r.sidecarExhausted(bare) {
		t.Fatal("anchorless legacy quarantine locked forever")
	}
}

func TestBoardSidecarKnownResetEnforcedDespiteProbe(t *testing.T) {
	anchor := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	now := anchor.Add(time.Minute)
	reset := anchor.Add(time.Hour)
	adm := wslive.QuotaAdmission{HealthyProbeAt: anchor.Add(time.Millisecond).UnixMilli()}
	r := quotaTestRunner(&now, &adm, nil)
	rec := Record{Backend: BackendClaude, Model: "m", BoardSidecarQuota: true,
		BoardSidecarResetAt: reset.UnixMilli(), LastActiveAt: anchor.Format(time.RFC3339Nano)}
	if !r.sidecarExhausted(rec) {
		t.Fatal("known future reset cleared by a healthy probe")
	}
	now = reset
	if r.sidecarExhausted(rec) {
		t.Fatal("known reset still enforced at the reset instant")
	}
}

func TestBoardSidecarStrictAdmission94VersusLegacyBackfill(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour).UnixMilli()
	// Legacy post-429 backfill sees a future reset (the >=90% heuristic),
	// while strict admission reports 94% used, not exhausted.
	adm := wslive.QuotaAdmission{Percent: 94, PercentKnown: true, ResetsAt: future}
	r := quotaTestRunner(&now, &adm, &future)
	rec := Record{Backend: BackendClaude, Model: "m", AccountSlotID: "slot-a"}
	if r.sidecarExhausted(rec) {
		t.Fatal("94% cached usage exhausted the sidecar admission")
	}
	view := quotaView{backend: BackendClaude, model: "m", accountSlotID: "slot-a"}
	if r.quotaExhausted(view, now.UnixMilli()) {
		t.Fatal("94% cached usage marked an ancestor exhausted in quota hop")
	}
	// Confirmed exhaustion (100%) blocks both gates.
	adm = wslive.QuotaAdmission{Exhausted: true, Percent: 100, PercentKnown: true, ResetsAt: future}
	if !r.sidecarExhausted(rec) {
		t.Fatal("100% cached usage did not exhaust the sidecar admission")
	}
	if !r.quotaExhausted(view, now.UnixMilli()) {
		t.Fatal("100% cached usage did not mark an ancestor exhausted")
	}
	// Runtime 429 quarantine semantics in quota hop are retained verbatim:
	// a usage-limit failure with ResetsAt <= 0 still counts as exhausted.
	adm = wslive.QuotaAdmission{}
	runtimeView := view
	runtimeView.failure = &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "hit", ResetsAt: 0}
	if !r.quotaExhausted(runtimeView, now.UnixMilli()) {
		t.Fatal("runtime ResetsAt==0 failure no longer counts as exhausted in quota hop")
	}
}

func boardSidecarQuotaRecord(t *testing.T) Record {
	t.Helper()
	const board = "board-owner"
	const child = "board-child"
	return Record{Backend: BackendClaude, AccountSlotID: "slot-a", Model: "m", Provider: "p",
		WSKey: child, ReplyID: wsmailbox.ReplyID(child),
		Parent:              &ParentRef{Kind: ParentLead, ReplyID: wsmailbox.ReplyID(board)},
		Playbook:            "whiteboard-executor",
		PlaybookCredential:  &PlaybookCredential{Scope: "lead", Parented: true, SpawnerKey: board},
		BoardSidecarRequest: "req-1"}
}

func TestBoardSidecarCheckpointUnknownResetAnchorBackfillAndClear(t *testing.T) {
	settle := time.Date(2026, 12, 19, 12, 0, 0, 123456789, time.UTC)
	now := settle
	adm := wslive.QuotaAdmission{}
	legacy := int64(0)
	r := quotaTestRunner(&now, &adm, &legacy)
	failure := &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "hit", ResetsAt: 0}
	c := &conv{r: r, rec: boardSidecarQuotaRecord(t), usageLimitSettled: true, failure: failure}

	// Unknown reset: the anchor is restamped with subsecond precision over
	// stageTurnSettlement's plain RFC3339 stamp in the same checkpoint.
	next := c.record()
	next.LastActiveAt = settle.Format(time.RFC3339)
	c.checkpointBoardSidecar(&next, TurnResult{Status: TurnFailed}, false, "")
	if !next.BoardSidecarQuota || next.BoardSidecarResetAt != 0 {
		t.Fatalf("unknown-reset quarantine not staged: %+v", next.BoardSidecarQuota)
	}
	if next.LastActiveAt != settle.Format(time.RFC3339Nano) {
		t.Fatalf("anchor = %q, want RFC3339Nano settlement stamp %q", next.LastActiveAt, settle.Format(time.RFC3339Nano))
	}
	if failure.ResetsAt != 0 {
		t.Fatal("checkpoint mutated the in-memory Notice ResetsAt")
	}

	// Post-429 backfill enriches the persisted quarantine when the legacy
	// helper has a future reset; the Notice itself stays zero.
	backfill := settle.Add(time.Hour).UnixMilli()
	legacy = backfill
	next = c.record()
	next.LastActiveAt = settle.Format(time.RFC3339)
	c.checkpointBoardSidecar(&next, TurnResult{Status: TurnFailed}, false, "")
	if next.BoardSidecarResetAt != backfill {
		t.Fatalf("backfilled reset = %d, want %d", next.BoardSidecarResetAt, backfill)
	}
	if failure.ResetsAt != 0 {
		t.Fatal("backfill mutated the in-memory Notice ResetsAt")
	}
	legacy = 0

	// A repeated unknown-reset failure keeps the original anchor instead of
	// sliding the expiry.
	prior := boardSidecarQuotaRecord(t)
	prior.BoardSidecarQuota, prior.BoardSidecarResetAt = true, 0
	prior.LastActiveAt = settle.Format(time.RFC3339Nano)
	c.rec = prior
	now = settle.Add(2 * time.Minute)
	next = c.record()
	next.LastActiveAt = now.Format(time.RFC3339)
	c.checkpointBoardSidecar(&next, TurnResult{Status: TurnFailed}, false, "")
	if next.LastActiveAt != settle.Format(time.RFC3339Nano) {
		t.Fatalf("repeated failure slid the anchor to %q", next.LastActiveAt)
	}

	// A successful terminal settlement clears the quarantine in the staged
	// record; an interim settlement must not.
	c.usageLimitSettled = false
	next = prior
	c.checkpointBoardSidecar(&next, TurnResult{Status: TurnDone}, false, "")
	if next.BoardSidecarQuota || next.BoardSidecarResetAt != 0 {
		t.Fatal("successful settlement did not clear the quarantine")
	}
	next = prior
	c.checkpointBoardSidecar(&next, TurnResult{Status: TurnDone}, true, "")
	if !next.BoardSidecarQuota {
		t.Fatal("interim settlement cleared the quarantine")
	}
}

func TestBoardSidecarReplacementManualRotationAndCandidateExhaustion(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	bySlot := map[string]wslive.QuotaAdmission{}
	r := &Runner{opts: Options{
		Now: func() time.Time { return now },
		QuotaAdmissionForSlot: func(backend, slotID, model string) wslive.QuotaAdmission {
			return bySlot[slotID]
		},
	}}
	dirA, dirB := t.TempDir(), t.TempDir()
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	for _, slot := range []struct{ id, dir string }{{"slot-a", dirA}, {"slot-b", dirB}} {
		if err := os.MkdirAll(slot.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: slot.id, Harness: BackendClaude, ConfigDir: slot.dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.SetActive(BackendClaude, "slot-a"); err != nil {
		t.Fatal(err)
	}
	r.opts.AccountSlots = reg

	old := Record{Backend: BackendClaude, Provider: "p", Model: "m", AccountSlotID: "slot-a",
		BoardSidecarQuota: true, BoardSidecarResetAt: reset.UnixMilli(),
		LastActiveAt: now.Format(time.RFC3339Nano)}

	// Unchanged exhausted tuple: rejected with the runtime-quarantine error.
	err := r.checkBoardSidecarReplacement(&old, BackendClaude, "p", "m", "slot-a")
	if err == nil || !strings.Contains(err.Error(), "runtime usage-limit quarantine") || !strings.Contains(err.Error(), "resets at "+reset.Format(time.RFC3339)) {
		t.Fatalf("unchanged exhausted replacement error: %v", err)
	}
	// Manual rotation to a different healthy slot, same model: allowed.
	if err := r.checkBoardSidecarReplacement(&old, BackendClaude, "p", "m", "slot-b"); err != nil {
		t.Fatalf("manual rotation to healthy slot rejected: %v", err)
	}
	// The rotated candidate itself confirmed-exhausted: rejected, cached cause
	// with observed percent and future reset.
	bySlot[wscred.NormalizeAccountSlotID("slot-b")] = wslive.QuotaAdmission{Exhausted: true, Percent: 100, PercentKnown: true, ResetsAt: reset.UnixMilli()}
	err = r.checkBoardSidecarReplacement(&old, BackendClaude, "p", "m", "slot-b")
	if err == nil || !strings.Contains(err.Error(), "cached quota exhaustion confirmed") || !strings.Contains(err.Error(), "observed usage 100%") || !strings.Contains(err.Error(), "resets at "+reset.Format(time.RFC3339)) {
		t.Fatalf("exhausted candidate error: %v", err)
	}
	delete(bySlot, wscred.NormalizeAccountSlotID("slot-b"))
	// Different model on the same slot is a different quota group: allowed.
	if err := r.checkBoardSidecarReplacement(&old, BackendClaude, "p", "other", "slot-a"); err != nil {
		t.Fatalf("different-model replacement on the slot rejected: %v", err)
	}
	// Routing never mutates the global active slot.
	if active, _ := reg.ActiveSlotState(BackendClaude); active != "slot-a" {
		t.Fatalf("active slot mutated to %q", active)
	}

	// Continue-side decision: unchanged route + same global slot keeps the
	// enriched conflict; a manually rotated global slot reaches replacement.
	if err := r.boardSidecarExhaustedAction(old, nil); err == nil || errors.Is(err, ErrBoardSidecarUnavailable) {
		t.Fatalf("unchanged continue = %v, want enriched conflict", err)
	} else if !strings.Contains(err.Error(), "runtime usage-limit quarantine") {
		t.Fatalf("continue error = %v", err)
	}
	sameTarget := &harnessTarget{backend: BackendClaude, provider: "p", model: "m"}
	if err := reg.SetActive(BackendClaude, "slot-b"); err != nil {
		t.Fatal(err)
	}
	if err := r.boardSidecarExhaustedAction(old, nil); !errors.Is(err, ErrBoardSidecarUnavailable) {
		t.Fatalf("rotated continue (nil target) = %v, want replacement", err)
	}
	if err := r.boardSidecarExhaustedAction(old, sameTarget); !errors.Is(err, ErrBoardSidecarUnavailable) {
		t.Fatalf("rotated continue (same route target) = %v, want replacement", err)
	}
	if active, _ := reg.ActiveSlotState(BackendClaude); active != "slot-b" {
		t.Fatalf("continue routing mutated the active slot to %q", active)
	}
	// A different-backend target always replaces; fresh creation re-checks
	// the candidate slot there too.
	otherTarget := &harnessTarget{backend: BackendCodex, provider: "p", model: "m"}
	if err := r.boardSidecarExhaustedAction(old, otherTarget); !errors.Is(err, ErrBoardSidecarUnavailable) {
		t.Fatalf("different-backend continue = %v, want replacement", err)
	}
}
