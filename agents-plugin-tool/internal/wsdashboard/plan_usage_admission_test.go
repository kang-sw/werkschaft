package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// TestPlanUsageStoreQuotaAdmissionStrict94VsBackfill pins the admission /
// post-429 split: a 94% bucket is allowed by strict admission while the
// reset-time lookup keeps its >=90% backfill, and only a live >=100% or
// disabled window exhausts admission (even with no known reset).
func TestPlanUsageStoreQuotaAdmissionStrict94VsBackfill(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	fiveH := now.Add(2 * time.Hour).UnixMilli()
	sevenD := now.Add(24 * time.Hour).UnixMilli()

	s := &planUsageStore{
		now: func() time.Time { return now },
		agyGroups: []planUsageEntry{
			{
				Harness: "agy",
				Group:   "gemini",
				Windows: []planUsageWindow{
					{Kind: "five_hour", Percent: 94, ResetsAt: fiveH},
					{Kind: "seven_day", Percent: 10, ResetsAt: sevenD},
				},
			},
			{
				Harness: "agy",
				Group:   "claude_gpt",
				Windows: []planUsageWindow{
					{Kind: "five_hour", Percent: 100, ResetsAt: fiveH},
					{Kind: "seven_day", Percent: 10, ResetsAt: sevenD},
				},
			},
		},
		agySlotGroups: map[string][]planUsageEntry{
			"work": {
				{
					Harness: "agy",
					Group:   "gemini",
					Windows: []planUsageWindow{
						{Kind: "five_hour", Percent: 100}, // no known reset
					},
				},
				{
					Harness: "agy",
					Group:   "claude_gpt",
					Windows: []planUsageWindow{
						{Kind: "five_hour", Percent: 40, ResetsAt: fiveH, Disabled: true},
						{Kind: "seven_day", Percent: 10, ResetsAt: sevenD},
					},
				},
			},
		},
		claude: planUsageEntry{
			Harness: "claude",
			Windows: []planUsageWindow{
				{Kind: "five_hour", Percent: 100, ResetsAt: fiveH},
			},
		},
		readFile: func(string) ([]byte, error) {
			t.Fatalf("quota admission must never perform disk reads")
			return nil, nil
		},
	}

	// 94%: strict admission allows it, post-429 backfill still reports reset.
	adm := s.quotaAdmissionForSlot("agy", "", "gemini-2.5-pro")
	if adm.Exhausted || !adm.PercentKnown || adm.Percent != 94 || adm.ResetsAt != 0 || adm.HealthyProbeAt != 0 {
		t.Fatalf("94%% admission = %+v, want allowed with percent 94 and no reset/health", adm)
	}
	if got := s.quotaResetAt("agy", "gemini-2.5-pro"); got != fiveH {
		t.Fatalf("post-429 backfill reset = %d, want %d", got, fiveH)
	}

	// 100% in the other group exhausts only that group, with diagnostics.
	adm = s.quotaAdmissionForSlot("agy", "", "claude-sonnet-4-6")
	if !adm.Exhausted || adm.Percent != 100 || adm.ResetsAt != fiveH {
		t.Fatalf("100%% admission = %+v, want exhausted percent 100 reset %d", adm, fiveH)
	}

	// Non-active slot isolation: work's cached 100% with no known reset
	// exhausts work only; an unknown slot reports nothing.
	adm = s.quotaAdmissionForSlot("agy", "work", "gemini-2.5-pro")
	if !adm.Exhausted || adm.Percent != 100 || adm.ResetsAt != 0 {
		t.Fatalf("work slot admission = %+v, want exhausted percent 100 reset unknown", adm)
	}
	adm = s.quotaAdmissionForSlot("agy", "work", "claude-sonnet-4-6")
	if !adm.Exhausted || adm.Percent != 40 || adm.ResetsAt != fiveH {
		t.Fatalf("disabled admission = %+v, want exhausted percent 40 reset %d", adm, fiveH)
	}
	if adm := s.quotaAdmissionForSlot("agy", "personal", "gemini-2.5-pro"); adm.Exhausted || adm.PercentKnown {
		t.Fatalf("unknown slot admission = %+v, want zero evidence", adm)
	}

	// Non-agy entries share the strict rule without any backfill.
	adm = s.quotaAdmissionForSlot("claude", "", "claude-opus-4-6")
	if !adm.Exhausted || adm.Percent != 100 || adm.ResetsAt != fiveH {
		t.Fatalf("claude admission = %+v, want exhausted percent 100 reset %d", adm, fiveH)
	}
	if adm := s.quotaAdmissionForSlot("werk", "", "gpt-5"); adm.Exhausted || adm.PercentKnown {
		t.Fatalf("unknown backend admission = %+v, want zero evidence", adm)
	}
}

func agyAdmissionBucket(window, frac, reset string, disabled bool) string {
	extra := ""
	if disabled {
		extra = `,"disabled":true`
	}
	return fmt.Sprintf(`{"window":%q,"remaining_fraction":%s,"reset_time":%q%s}`, window, frac, reset, extra)
}

func agyAdmissionGroup(name string, buckets ...string) string {
	return fmt.Sprintf(`{"name":%q,"buckets":[%s]}`, name, strings.Join(buckets, ","))
}

func agyAdmissionPayload(groups ...string) string {
	return fmt.Sprintf(`{"status":"SUCCESS","num_turns":0,"conversation_id":"","command":{"name":"usage","data":{"groups":[%s]}}}`, strings.Join(groups, ","))
}

// TestPlanUsageQuotaAdmissionHealthyParseStrictness pins the display/health
// split: the parser stays permissive for display (clamping, skipping), but
// only a complete, raw-valid, non-disabled, below-100% group proves health.
func TestPlanUsageQuotaAdmissionHealthyParseStrictness(t *testing.T) {
	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	at := base.UnixMilli()
	future5h := base.Add(3 * time.Hour).Format(time.RFC3339)
	futureWk := base.Add(4 * 24 * time.Hour).Format(time.RFC3339)
	past := base.Add(-time.Hour).Format(time.RFC3339)
	gemini := "Gemini Models"

	clean := []string{
		agyAdmissionBucket("5h", "0.5", future5h, false),
		agyAdmissionBucket("weekly", "0.4", futureWk, false),
	}
	cases := []struct {
		name       string
		groups     []string
		wantOK     bool
		wantHealth bool
	}{
		{"clean complete", []string{agyAdmissionGroup(gemini, clean...)}, true, true},
		{"clamped fraction above range", []string{agyAdmissionGroup(gemini,
			agyAdmissionBucket("5h", "0.5", future5h, false),
			agyAdmissionBucket("weekly", "1.40", futureWk, false))}, true, false},
		{"clamped fraction below range", []string{agyAdmissionGroup(gemini,
			agyAdmissionBucket("5h", "-0.25", future5h, false),
			agyAdmissionBucket("weekly", "0.4", futureWk, false))}, true, false},
		{"exhausted window", []string{agyAdmissionGroup(gemini,
			agyAdmissionBucket("5h", "0", future5h, false),
			agyAdmissionBucket("weekly", "0.4", futureWk, false))}, true, false},
		{"disabled window", []string{agyAdmissionGroup(gemini,
			agyAdmissionBucket("5h", "0.5", future5h, true),
			agyAdmissionBucket("weekly", "0.4", futureWk, false))}, true, false},
		{"partial one window", []string{agyAdmissionGroup(gemini,
			agyAdmissionBucket("5h", "0.5", future5h, false))}, true, false},
		{"duplicate window", []string{agyAdmissionGroup(gemini,
			agyAdmissionBucket("5h", "0.5", future5h, false),
			agyAdmissionBucket("5h", "0.6", future5h, false),
			agyAdmissionBucket("weekly", "0.4", futureWk, false))}, true, false},
		{"malformed extra bucket", []string{agyAdmissionGroup(gemini,
			clean[0], clean[1],
			`{"window":"5h","reset_time":"`+future5h+`"}`)}, true, false},
		{"bad reset bucket", []string{agyAdmissionGroup(gemini,
			clean[0], clean[1],
			agyAdmissionBucket("weekly", "0.5", "not-a-timestamp", false))}, true, false},
		{"past reset", []string{agyAdmissionGroup(gemini,
			agyAdmissionBucket("5h", "0.5", past, false),
			agyAdmissionBucket("weekly", "0.4", futureWk, false))}, true, false},
		{"duplicate group", []string{
			agyAdmissionGroup(gemini, clean...),
			agyAdmissionGroup(gemini, clean...)}, true, false},
		{"empty first duplicate group", []string{
			agyAdmissionGroup(gemini),
			agyAdmissionGroup(gemini, clean...)}, true, false},
		{"malformed first duplicate group", []string{
			agyAdmissionGroup(gemini, `{}`),
			agyAdmissionGroup(gemini, clean...)}, true, false},
		{"empty duplicate group", []string{
			agyAdmissionGroup(gemini, clean...),
			agyAdmissionGroup(gemini)}, true, false},
		{"malformed duplicate group", []string{
			agyAdmissionGroup(gemini, clean...),
			agyAdmissionGroup(gemini, `{}`)}, true, false},
		{"only other group", []string{agyAdmissionGroup("Claude and GPT models", clean...)}, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outcome, groups, healthy := parseAgyUsageOutputWithHealth([]byte(agyAdmissionPayload(tc.groups...)), nil, false, false, nil, at)
			if tc.wantOK && outcome != agyOutcomeOK {
				t.Fatalf("outcome = %v, want OK (display groups = %+v)", outcome, groups)
			}
			if strings.Contains(tc.name, "duplicate group") && len(groups) != 1 {
				t.Fatalf("display groups = %d, want 1 (groups = %+v)", len(groups), groups)
			}
			if got := healthy["gemini"]; got != tc.wantHealth {
				t.Fatalf("gemini healthy = %v, want %v (groups = %+v)", got, tc.wantHealth, groups)
			}
		})
	}

	// Malformed whole output proves nothing at all.
	outcome, _, healthy := parseAgyUsageOutputWithHealth([]byte("not json"), nil, false, false, nil, at)
	if outcome == agyOutcomeOK || healthy["gemini"] {
		t.Fatalf("malformed output outcome=%v healthy=%v, want non-OK and no health", outcome, healthy)
	}
}

// TestPlanUsageAgyHealthyProbeEvidenceLifecycle drives real probes through
// the fake CLI: only a successful current-generation live probe stamps
// health, later exhausted/failed probes clear it, cache state never creates
// it, and a generation change (slot moved to a new home) invalidates it.
func TestPlanUsageAgyHealthyProbeEvidenceLifecycle(t *testing.T) {
	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	reset5h := base.Add(3 * time.Hour).Format(time.RFC3339)
	resetWk := base.Add(4 * 24 * time.Hour).Format(time.RFC3339)
	healthyPayload := agyAdmissionPayload(agyAdmissionGroup("Gemini Models",
		agyAdmissionBucket("5h", "0.5", reset5h, false),
		agyAdmissionBucket("weekly", "0.4", resetWk, false)))
	exhaustedPayload := agyAdmissionPayload(agyAdmissionGroup("Gemini Models",
		agyAdmissionBucket("5h", "0", reset5h, false),
		agyAdmissionBucket("weekly", "0.4", resetWk, false)))

	modeFile := filepath.Join(t.TempDir(), "mode.json")
	writeMode := func(body string) {
		t.Helper()
		if err := os.WriteFile(modeFile, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeMode(healthyPayload)

	s, _, _ := fakeAgyEnv(t, "cat "+shellQuote(modeFile))
	t.Cleanup(func() { s.close(context.Background()) })
	var clockMu sync.Mutex
	now := base
	s.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}
	probe := func() {
		t.Helper()
		s.refreshAgy()
		s.probes.Wait()
	}
	geminiAdm := func() (percent float64, exhausted bool, healthy int64) {
		adm := s.quotaAdmissionForSlot("agy", "", "gemini-2.5-pro")
		return adm.Percent, adm.Exhausted, adm.HealthyProbeAt
	}

	// Cached groups alone (loaded before any probe) prove no health.
	s.mu.Lock()
	s.agyGroups = []planUsageEntry{{
		Harness: "agy", Group: "gemini", AsOf: base.UnixMilli(),
		Windows: []planUsageWindow{{Kind: "five_hour", Percent: 50, ResetsAt: base.Add(time.Hour).UnixMilli(), AsOf: base.UnixMilli()}},
	}}
	s.mu.Unlock()
	if _, _, healthyAt := geminiAdm(); healthyAt != 0 {
		t.Fatalf("cache-loaded groups fabricated health %d, want 0", healthyAt)
	}

	probe()
	percent, exhausted, healthyAt := geminiAdm()
	if exhausted || percent != 60 || healthyAt != base.UnixMilli() {
		t.Fatalf("after healthy probe: percent=%v exhausted=%v healthyAt=%d, want 60/false/%d", percent, exhausted, healthyAt, base.UnixMilli())
	}
	// The absent claude_gpt group has no health evidence.
	if adm := s.quotaAdmissionForSlot("agy", "", "claude-sonnet-4-6"); adm.HealthyProbeAt != 0 || adm.PercentKnown {
		t.Fatalf("missing group admission = %+v, want zero evidence", adm)
	}

	// A later exhausted probe clears the older health.
	advance(11 * time.Minute)
	writeMode(exhaustedPayload)
	probe()
	if _, exhausted, healthyAt = geminiAdm(); !exhausted || healthyAt != 0 {
		t.Fatalf("after exhausted probe: exhausted=%v healthyAt=%d, want true/0", exhausted, healthyAt)
	}

	// A later failed (malformed) probe also clears health and proves none.
	advance(11 * time.Minute)
	writeMode("not json")
	probe()
	if _, _, healthyAt = geminiAdm(); healthyAt != 0 {
		t.Fatalf("after malformed probe: healthyAt=%d, want 0", healthyAt)
	}

	// A fresh healthy probe re-establishes health at its completion time.
	advance(11 * time.Minute)
	writeMode(healthyPayload)
	probe()
	clockMu.Lock()
	wantHealthy := now.UnixMilli()
	clockMu.Unlock()
	if _, exhausted, healthyAt = geminiAdm(); exhausted || healthyAt != wantHealthy {
		t.Fatalf("after second healthy probe: exhausted=%v healthyAt=%d, want false/%d", exhausted, healthyAt, wantHealthy)
	}

	// Evidence stamped with a stale generation never surfaces.
	s.mu.Lock()
	s.agyHealthyProbes[agyHealthyProbeKey{slotID: s.agySlotKeyLocked(), group: "gemini"}] =
		agyHealthyProbeEvidence{at: wantHealthy, gen: s.agyGen + 1}
	s.mu.Unlock()
	if _, _, healthyAt = geminiAdm(); healthyAt != 0 {
		t.Fatalf("stale-generation evidence surfaced healthyAt=%d, want 0", healthyAt)
	}

	// Moving the same slot ID to a different config dir bumps the account
	// generation and invalidates evidence even if it is re-stamped.
	s.mu.Lock()
	s.agyHealthyProbes[agyHealthyProbeKey{slotID: s.agySlotKeyLocked(), group: "gemini"}] =
		agyHealthyProbeEvidence{at: wantHealthy, gen: s.agyGen}
	s.syncAgySlotLocked(wscred.DefaultAccountSlotID, filepath.Join(t.TempDir(), "moved-home"))
	s.mu.Unlock()
	if _, _, healthyAt = geminiAdm(); healthyAt != 0 {
		t.Fatalf("evidence survived slot home move: healthyAt=%d, want 0", healthyAt)
	}
}

// TestPlanUsageAgyReverifyClearsActiveBilledLatch pins the explicit-reverify
// contract: the active slot is synchronized first, only its billed latch is
// cleared (other slots keep theirs), and a fresh probe runs despite the
// debounce that a passive refresh would honor.
func TestPlanUsageAgyReverifyClearsActiveBilledLatch(t *testing.T) {
	base := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	payload := agyAdmissionPayload(agyAdmissionGroup("Gemini Models",
		agyAdmissionBucket("5h", "0.5", base.Add(3*time.Hour).Format(time.RFC3339), false),
		agyAdmissionBucket("weekly", "0.4", base.Add(96*time.Hour).Format(time.RFC3339), false)))

	s, countFile, _ := fakeAgyEnv(t, "cat <<'EOF'\n"+payload+"\nEOF")
	t.Cleanup(func() { s.close(context.Background()) })
	s.now = func() time.Time { return base }
	wireAgySlots(t, s, "a", "b")

	s.refreshAgy()
	s.probes.Wait()
	if got := fakeAgyCallCount(countFile); got != 1 {
		t.Fatalf("initial probe count = %d, want 1", got)
	}

	// Both slots latched, active tracked slot is "a", debounce armed.
	s.mu.Lock()
	s.agyBilledLatch = map[string]bool{"a": true, "b": true}
	s.agyAuthHold = true
	s.agyStatus = agyStatusSignInRequired
	s.agyLastProbe = base
	s.mu.Unlock()

	// The user switches the active slot to "b" in the registry; the store
	// has not synced yet. Reverify must sync to "b" before clearing.
	if err := s.accountSlots.SetActive("agy", "b"); err != nil {
		t.Fatal(err)
	}
	if ok := s.clearAgyAuthHoldAndReverify(); !ok {
		t.Fatal("clearAgyAuthHoldAndReverify = false, want true")
	}
	s.probes.Wait()

	if got := fakeAgyCallCount(countFile); got != 2 {
		t.Fatalf("reverify probe count = %d, want 2 (active latch cleared)", got)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agySlotID != "b" {
		t.Fatalf("store did not sync to active slot: agySlotID = %q, want b", s.agySlotID)
	}
	if !s.agyBilledLatch["a"] {
		t.Fatalf("reverify cleared other slot's latch: %v", s.agyBilledLatch)
	}
	if s.agyBilledLatch["b"] {
		t.Fatalf("reverify preserved active slot's latch: %v", s.agyBilledLatch)
	}
	if s.agyAuthHold || s.agyStatus == agyStatusSignInRequired {
		t.Fatalf("reverify left auth hold state: hold=%v status=%q", s.agyAuthHold, s.agyStatus)
	}
}
