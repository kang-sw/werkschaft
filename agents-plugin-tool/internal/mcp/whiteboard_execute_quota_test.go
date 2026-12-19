package mcp

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

// End-to-end strict quota-admission coverage through the real
// whiteboard.execute API and the runner's fake harness process. The strict
// cached evidence (QuotaAdmissionForSlot) and the legacy post-429 reset
// backfill (QuotaResetAtForSlot) are configured independently on the fixture
// control; a future legacy reset alone must never block admission.

func setExecuteQuotaTier(t *testing.T, f *executeRecovery, model, effort string) {
	t.Helper()
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(f.server.configOptions(), "medium", "", model, wsagent.BackendClaude, effort); err != nil {
		t.Fatal(err)
	}
}

func TestWhiteboardExecuteQuotaStrictAdmission94Versus100(t *testing.T) {
	reset := time.Date(2099, 1, 2, 3, 4, 5, 0, time.UTC)
	resetMs := reset.UnixMilli()
	resetText := "resets at " + reset.Format(time.RFC3339)

	t.Run("94pct_first_spawn_allowed_with_future_legacy_reset", func(t *testing.T) {
		f := newExecuteRecovery(t)
		const model = "quota-94-model"
		// Strict evidence: 94% used, confirmed not exhausted. The legacy
		// post-429 backfill independently returns a future reset.
		f.quota.setAdmission(wsagent.BackendClaude, "", model, wslive.QuotaAdmission{Percent: 94, PercentKnown: true, ResetsAt: resetMs})
		f.quota.setLegacyReset(wsagent.BackendClaude, "", model, resetMs)
		setExecuteQuotaTier(t, f, model, "low")

		call := f.execute(t, context.Background(), executeArgs())
		w := f.worker(t, call)
		completeRecoveryCall(t, w, call)
		rec := f.bound(t, w)
		if rec.Model != model || rec.BoardSidecarQuota || len(f.backend.snapshot()) != 1 {
			t.Fatalf("94pct first spawn: model=%q quota=%v starts=%d", rec.Model, rec.BoardSidecarQuota, len(f.backend.snapshot()))
		}
	})

	t.Run("100pct_first_spawn_rejected_cached_cause_no_process", func(t *testing.T) {
		f := newExecuteRecovery(t)
		const model = "quota-100-model"
		f.quota.setAdmission(wsagent.BackendClaude, "", model, wslive.QuotaAdmission{Exhausted: true, Percent: 100, PercentKnown: true, ResetsAt: resetMs})
		f.quota.setLegacyReset(wsagent.BackendClaude, "", model, resetMs)
		setExecuteQuotaTier(t, f, model, "low")

		got := executeResult(t, f.execute(t, context.Background(), executeArgs()).await(t), true)
		if got.Status != "failed" || !strings.Contains(got.Error, "cached quota exhaustion confirmed") ||
			!strings.Contains(got.Error, "observed usage 100%") || !strings.Contains(got.Error, resetText) {
			t.Fatalf("100pct first spawn error: %+v", got)
		}
		spawn := receiveMCPResearch(t, "100pct admission rejected before process start", f.host.spawned)
		if spawn.err == nil || spawn.res.Address != "" {
			t.Fatalf("100pct spawn: err=%v address=%q", spawn.err, spawn.res.Address)
		}
		if !strings.Contains(spawn.err.Error(), "cached quota exhaustion confirmed") || !strings.Contains(spawn.err.Error(), "observed usage 100%") || !strings.Contains(spawn.err.Error(), resetText) {
			t.Fatalf("100pct spawn error: %v", spawn.err)
		}
		if len(f.backend.snapshot()) != 0 {
			t.Fatalf("100pct rejection started %d fake processes, want 0", len(f.backend.snapshot()))
		}
	})
}

// setupExecuteQuotaUnknownReset drives a runtime usage-limit failure with no
// reset timestamp under the fixture fake clock and returns the settled
// fixture, its worker and the settlement anchor.
func setupExecuteQuotaUnknownReset(t *testing.T) (*executeRecovery, *executeWorker, time.Time) {
	t.Helper()
	anchor := time.Date(2026, 12, 19, 12, 0, 0, 123456789, time.UTC)
	f := newExecuteRecovery(t)
	f.quota.setNow(anchor)
	setExecuteQuotaTier(t, f, "unknown-reset-model", "low")

	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	w.proc.events <- wsagent.Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "quota", ResetsAt: 0}}
	w.proc.events <- wsagent.Event{TurnEnd: true, TurnError: "usage limit"}
	if got := executeResult(t, call.await(t), false); got.Status != "failed" || got.RequestID != w.request || got.Error == "" {
		t.Fatal(got)
	}
	f.awaitSettlement(t, w)
	rec := f.bound(t, w)
	if !rec.BoardSidecarQuota || rec.BoardSidecarResetAt != 0 || rec.Model != "unknown-reset-model" ||
		rec.LastActiveAt != anchor.Format(time.RFC3339Nano) {
		t.Fatalf("unknown-reset quarantine: quota=%v reset=%d model=%q lastActive=%q anchor=%q",
			rec.BoardSidecarQuota, rec.BoardSidecarResetAt, rec.Model, rec.LastActiveAt, anchor.Format(time.RFC3339Nano))
	}
	return f, w, anchor
}

func executeQuotaCooldownText(anchor time.Time) string {
	end := time.UnixMilli(anchor.UnixMilli() + (5 * time.Minute).Milliseconds()).UTC().Format(time.RFC3339)
	return "temporary cooldown ends at " + end
}

func TestWhiteboardExecuteQuotaUnknownResetFreshProbeClears(t *testing.T) {
	f, w, anchor := setupExecuteQuotaUnknownReset(t)
	ctx := context.Background()

	// The quarantine persists across a runner restart.
	f.restart(t)
	if rec := f.bound(t, w); !rec.BoardSidecarQuota || rec.BoardSidecarResetAt != 0 {
		t.Fatalf("quarantine lost across restart: %+v", rec)
	}
	cooldown := executeQuotaCooldownText(anchor)
	rejected := func(label string) {
		t.Helper()
		got := executeResult(t, f.execute(t, ctx, executeArgs()).await(t), true)
		if got.Status != "failed" || !strings.Contains(got.Error, "runtime usage-limit quarantine") || !strings.Contains(got.Error, cooldown) {
			t.Fatalf("%s: %+v", label, got)
		}
		if len(f.backend.snapshot()) != 1 || len(f.host.spawned) != 0 {
			t.Fatalf("%s: rejected dispatch started a process (starts=%d spawns=%d)", label, len(f.backend.snapshot()), len(f.host.spawned))
		}
	}

	// Zero evidence does not clear.
	rejected("zero healthy-probe evidence")
	// Evidence at the failure instant is not strictly after it.
	f.quota.setAdmission(wsagent.BackendClaude, "", "unknown-reset-model", wslive.QuotaAdmission{HealthyProbeAt: anchor.UnixMilli()})
	rejected("healthy probe at failure instant")
	// Fresh evidence for a different model group does not clear this route.
	f.quota.setAdmission(wsagent.BackendClaude, "", "other-model", wslive.QuotaAdmission{HealthyProbeAt: anchor.Add(time.Millisecond).UnixMilli()})
	rejected("fresh probe for other model")

	// A fresh probe for the same slot/model, strictly after the failure,
	// clears the cooldown immediately (still inside the five minutes).
	f.quota.setAdmission(wsagent.BackendClaude, "", "unknown-reset-model", wslive.QuotaAdmission{HealthyProbeAt: anchor.Add(time.Millisecond).UnixMilli()})
	call := f.execute(t, ctx, executeArgs())
	f.continued(t, w, call)
	completeRecoveryCall(t, w, call)
	if rec := f.bound(t, w); rec.BoardSidecarQuota || rec.BoardSidecarResetAt != 0 {
		t.Fatalf("successful settlement did not clear quarantine: quota=%v reset=%d", rec.BoardSidecarQuota, rec.BoardSidecarResetAt)
	}

	// With the probe evidence removed, a further dispatch is admitted on the
	// cleared record: the clear came from settlement, not the probe alone.
	f.quota.deleteAdmission(wsagent.BackendClaude, "", "unknown-reset-model")
	call = f.execute(t, ctx, executeArgs())
	w.next(t)
	completeRecoveryCall(t, w, call)
	if len(f.backend.snapshot()) != 2 {
		t.Fatalf("cleared quarantine spawned replacements: starts=%d", len(f.backend.snapshot()))
	}
}

func TestWhiteboardExecuteQuotaUnknownResetFiniteCooldownExpires(t *testing.T) {
	f, w, anchor := setupExecuteQuotaUnknownReset(t)
	ctx := context.Background()
	f.restart(t)
	if rec := f.bound(t, w); !rec.BoardSidecarQuota || rec.BoardSidecarResetAt != 0 {
		t.Fatalf("quarantine lost across restart: %+v", rec)
	}

	// One millisecond before anchor+5m the bounded cooldown still blocks,
	// with no healthy-probe evidence at all.
	f.quota.setNow(anchor.Add(5*time.Minute - time.Millisecond))
	got := executeResult(t, f.execute(t, ctx, executeArgs()).await(t), true)
	if got.Status != "failed" || !strings.Contains(got.Error, "runtime usage-limit quarantine") || !strings.Contains(got.Error, executeQuotaCooldownText(anchor)) {
		t.Fatalf("before expiry: %+v", got)
	}
	if len(f.backend.snapshot()) != 1 {
		t.Fatalf("before expiry started a process: starts=%d", len(f.backend.snapshot()))
	}

	// At anchor+5m the finite cooldown has expired: dispatch continues the
	// same executor without any healthy-probe evidence.
	f.quota.setNow(anchor.Add(5 * time.Minute))
	call := f.execute(t, ctx, executeArgs())
	f.continued(t, w, call)
	completeRecoveryCall(t, w, call)
	if rec := f.bound(t, w); rec.BoardSidecarQuota || rec.BoardSidecarResetAt != 0 {
		t.Fatalf("expiry dispatch did not clear quarantine: quota=%v reset=%d", rec.BoardSidecarQuota, rec.BoardSidecarResetAt)
	}
}

func TestWhiteboardExecuteQuotaManualSlotRotation(t *testing.T) {
	const model = "rotation-model"
	knownReset := time.Date(2099, 1, 2, 3, 4, 5, 0, time.UTC)
	targetReset := time.Date(2099, 2, 3, 4, 5, 6, 0, time.UTC)

	var dirA, dirB string
	var reg *wscred.AccountSlotRegistry
	f := newExecuteRecoveryWithControl(t, func(c *executeQuotaControl) {
		dirA, dirB = t.TempDir(), t.TempDir()
		reg = wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
		t.Cleanup(reg.Close)
		for _, slot := range []struct{ id, dir string }{{"slot-a", dirA}, {"slot-b", dirB}} {
			if _, err := reg.AddSlot(wscred.AccountSlot{ID: slot.id, Harness: wsagent.BackendClaude, ConfigDir: slot.dir}); err != nil {
				t.Fatal(err)
			}
		}
		if err := reg.SetActive(wsagent.BackendClaude, "slot-a"); err != nil {
			t.Fatal(err)
		}
		c.slots = reg
		// Known-logged-in fixture: only the two registered slot dirs pass
		// the SlotAuthPreflight hook.
		c.authDirs = map[string]bool{dirA: true, dirB: true}
	})
	ctx := context.Background()
	setExecuteQuotaTier(t, f, model, "low")

	call := f.execute(t, ctx, executeArgs())
	w := f.worker(t, call)
	original := f.bound(t, w)
	if original.AccountSlotID != "slot-a" || original.Model != model {
		t.Fatalf("initial executor slot=%q model=%q", original.AccountSlotID, original.Model)
	}

	// Exhaust the original sidecar with a known-reset runtime quarantine.
	w.proc.events <- wsagent.Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "quota", ResetsAt: knownReset.UnixMilli()}}
	w.proc.events <- wsagent.Event{TurnEnd: true, TurnError: "usage limit"}
	if got := executeResult(t, call.await(t), false); got.Status != "failed" || got.RequestID != w.request || got.Error == "" {
		t.Fatal(got)
	}
	f.awaitSettlement(t, w)
	original = f.bound(t, w)
	if !original.BoardSidecarQuota || original.BoardSidecarResetAt != knownReset.UnixMilli() {
		t.Fatalf("exhausted original: quota=%v reset=%d", original.BoardSidecarQuota, original.BoardSidecarResetAt)
	}
	active, revBefore := reg.ActiveSlotState(wsagent.BackendClaude)
	if active != "slot-a" {
		t.Fatalf("active slot before rotation attempts = %q", active)
	}

	// Unchanged model/tier on the still-active exhausted slot is blocked and
	// starts no process.
	got := executeResult(t, f.execute(t, ctx, executeArgs()).await(t), true)
	if got.Status != "failed" || !strings.Contains(got.Error, "runtime usage-limit quarantine") ||
		!strings.Contains(got.Error, "resets at "+knownReset.Format(time.RFC3339)) {
		t.Fatalf("unchanged exhausted slot: %+v", got)
	}
	if len(f.backend.snapshot()) != 1 || len(f.host.spawned) != 0 {
		t.Fatalf("unchanged exhausted slot started a process: starts=%d spawns=%d", len(f.backend.snapshot()), len(f.host.spawned))
	}
	if active, rev := reg.ActiveSlotState(wsagent.BackendClaude); active != "slot-a" || rev != revBefore {
		t.Fatalf("routing mutated active slot: active=%q rev=%d want slot-a/%d", active, rev, revBefore)
	}

	// The user manually activates a different slot. Routing must only read
	// that choice, never mutate it.
	if err := reg.SetActive(wsagent.BackendClaude, "slot-b"); err != nil {
		t.Fatal(err)
	}
	active, revAfterManual := reg.ActiveSlotState(wsagent.BackendClaude)
	if active != "slot-b" {
		t.Fatalf("active slot after manual switch = %q", active)
	}

	// The manually selected target slot is itself confirmed-exhausted:
	// replacement is rejected with the cached cause and no process starts.
	f.quota.setAdmission(wsagent.BackendClaude, "slot-b", model, wslive.QuotaAdmission{Exhausted: true, Percent: 100, PercentKnown: true, ResetsAt: targetReset.UnixMilli()})
	got = executeResult(t, f.execute(t, ctx, executeArgs()).await(t), true)
	targetResetText := "resets at " + targetReset.Format(time.RFC3339)
	if got.Status != "failed" || !strings.Contains(got.Error, "cached quota exhaustion confirmed") ||
		!strings.Contains(got.Error, "observed usage 100%") || !strings.Contains(got.Error, targetResetText) {
		t.Fatalf("exhausted target slot: %+v", got)
	}
	spawn := receiveMCPResearch(t, "exhausted target admission rejected", f.host.spawned)
	if spawn.err == nil || spawn.res.Address != "" {
		t.Fatalf("exhausted target spawn: err=%v address=%q", spawn.err, spawn.res.Address)
	}
	if len(f.backend.snapshot()) != 1 {
		t.Fatalf("exhausted target started a process: starts=%d", len(f.backend.snapshot()))
	}
	if active, rev := reg.ActiveSlotState(wsagent.BackendClaude); active != "slot-b" || rev != revAfterManual {
		t.Fatalf("routing mutated active slot: active=%q rev=%d want slot-b/%d", active, rev, revAfterManual)
	}

	// The target slot becomes healthy: the same model/tier now replaces the
	// exhausted executor on the manually selected slot.
	f.quota.deleteAdmission(wsagent.BackendClaude, "slot-b", model)
	call = f.execute(t, ctx, executeArgs())
	next := f.worker(t, call)
	rec := f.bound(t, next)
	if rec.Model != model || rec.AccountSlotID != "slot-b" || rec.BoardSidecarQuota || next.id == w.id || len(f.backend.snapshot()) != 2 {
		t.Fatalf("manual rotation replacement: model=%q slot=%q quota=%v same=%v starts=%d",
			rec.Model, rec.AccountSlotID, rec.BoardSidecarQuota, next.id == w.id, len(f.backend.snapshot()))
	}
	for _, authCall := range f.quota.authCallSnapshot() {
		if authCall != wsagent.BackendClaude+"|"+dirA && authCall != wsagent.BackendClaude+"|"+dirB {
			t.Fatalf("slot auth preflight called with unknown dir: %q", authCall)
		}
	}
	t.Logf("slot auth preflight calls during rotation: %d", len(f.quota.authCallSnapshot()))
	completeRecoveryCall(t, next, call)
	if active, rev := reg.ActiveSlotState(wsagent.BackendClaude); active != "slot-b" || rev != revAfterManual {
		t.Fatalf("routing mutated active slot: active=%q rev=%d want slot-b/%d", active, rev, revAfterManual)
	}
}
