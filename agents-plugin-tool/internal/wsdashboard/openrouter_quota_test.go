package wsdashboard

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Direct-adapter and admission tests for the OpenRouter weekly quota. The
// probe-publication paths live in openrouter_quota_probe_test.go and the
// SQLite/file persistence paths in openrouter_quota_history_test.go. All
// clocks are injected millisecond values; no live credential or network is
// involved. Fake key material below is used only to derive fingerprints.

const orQuotaFakeKeyA = "fixture-quota-key-alpha"
const orQuotaFakeKeyB = "fixture-quota-key-beta"
const orQuotaFakeKeyC = "fixture-quota-key-gamma"

// orQuotaBase is a fixed source-clock instant (2026-12-20T12:00:00Z).
func orQuotaBase() int64 {
	return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC).UnixMilli()
}

func orQuotaResetString(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func orQuotaF64(v float64) *float64 { return &v }

// orQuotaSnapshot builds a successful-probe snapshot whose weekly ratio is
// spend/limit. Lifetime usage, remaining limit, daily/monthly spend, and
// wallet credits are deliberately disagreeing distractors: the quota must
// use only limit, usage_weekly, limit_reset, and resets_at.
func orQuotaSnapshot(asOf int64, limit, spend float64, resetsAt string) wscred.OpenRouterUsageSnapshot {
	return wscred.OpenRouterUsageSnapshot{
		Credits: &wscred.OpenRouterCredits{TotalCredits: 1000, TotalUsage: 900},
		Key: &wscred.OpenRouterKeyLimits{
			Limit:          orQuotaF64(limit),
			LimitRemaining: orQuotaF64(0.001),
			LimitReset:     "weekly",
			ResetsAt:       resetsAt,
			Usage:          orQuotaF64(99999),
			UsageDaily:     orQuotaF64(8888),
			UsageWeekly:    orQuotaF64(spend),
			UsageMonthly:   orQuotaF64(7777),
		},
		AsOf: asOf,
	}
}

func orQuotaValidSnapshot(asOf int64, spend float64) wscred.OpenRouterUsageSnapshot {
	return orQuotaSnapshot(asOf, 50, spend, orQuotaResetString(asOf+int64(3*24*time.Hour/time.Millisecond)))
}

// orQuotaFileStore returns a file-mode (non-SQLite) store in a temp dir.
func orQuotaFileStore(t *testing.T) *planUsageStore {
	t.Helper()
	s := newPlanUsageStoreBase(t.TempDir(), t.TempDir(), func(string) string { return "" })
	t.Cleanup(func() { s.close(context.Background()) })
	return s
}

// orQuotaAcceptLocked folds one snapshot through the real admission path.
func orQuotaAcceptLocked(t *testing.T, s *planUsageStore, st *openRouterKeyState, fp string, snap wscred.OpenRouterUsageSnapshot, nowMs int64) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acceptOpenRouterQuotaLocked(fp, st, snap, nowMs)
}

// orQuotaFileSamples decodes the fallback history file's samples.
func orQuotaFileSamples(t *testing.T, s *planUsageStore) []planUsageSample {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.dir, openRouterQuotaHistoryCache))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Samples []planUsageSample `json:"samples"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Samples
}

func orQuotaFileSamplesFor(t *testing.T, s *planUsageStore, slotID string) []planUsageSample {
	t.Helper()
	var out []planUsageSample
	for _, sample := range orQuotaFileSamples(t, s) {
		if sample.Group == slotID {
			out = append(out, sample)
		}
	}
	return out
}

func TestOpenRouterQuotaWindowPercentBoundaries(t *testing.T) {
	base := orQuotaBase()
	reset := orQuotaResetString(base + int64(3*24*time.Hour/time.Millisecond))
	cases := []struct {
		name  string
		limit float64
		spend float64
		want  float64
	}{
		{"owner example", 50, 38.6655, 77.331},
		{"explicit zero spend", 50, 0, 0},
		{"spend equals limit", 50, 50, 100},
		{"spend exceeds limit clamps", 50, 75, 100},
		{"tiny fraction", 3, 1, 100.0 / 3.0},
		{"huge values at cap", math.MaxFloat64, math.MaxFloat64, 100},
		{"huge values below cap", math.MaxFloat64, math.MaxFloat64 / 2, 50},
		{"subnormal limit", math.SmallestNonzeroFloat64, math.SmallestNonzeroFloat64, 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := orQuotaSnapshot(base, tc.limit, tc.spend, reset)
			window, ok := openRouterQuotaWindow(snap, base)
			if !ok {
				t.Fatalf("valid weekly snapshot rejected: %+v", snap.Key)
			}
			if math.Abs(window.Percent-tc.want) > 1e-9 {
				t.Fatalf("percent = %v, want %v", window.Percent, tc.want)
			}
			if window.Kind != "seven_day" || window.AsOf != base ||
				window.ResetsAt != base+int64(3*24*time.Hour/time.Millisecond) || window.Disabled {
				t.Fatalf("window identity = %+v", window)
			}
		})
	}
}

func TestOpenRouterQuotaWindowRejectsIneligibleInputs(t *testing.T) {
	base := orQuotaBase()
	reset := orQuotaResetString(base + int64(24*time.Hour/time.Millisecond))
	valid := func() wscred.OpenRouterUsageSnapshot {
		return orQuotaSnapshot(base, 50, 25, reset)
	}
	cases := []struct {
		name   string
		mutate func(*wscred.OpenRouterUsageSnapshot)
		nowMs  int64 // 0 means base
	}{
		{name: "nil key", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key = nil }},
		{name: "daily reset", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.LimitReset = "daily" }},
		{name: "monthly reset", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.LimitReset = "monthly" }},
		{name: "empty reset word", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.LimitReset = "" }},
		{name: "capital Weekly", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.LimitReset = "Weekly" }},
		{name: "nil limit", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.Limit = nil }},
		{name: "zero limit", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.Limit = orQuotaF64(0) }},
		{name: "negative limit", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.Limit = orQuotaF64(-1) }},
		{name: "NaN limit", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.Limit = orQuotaF64(math.NaN()) }},
		{name: "+Inf limit", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.Limit = orQuotaF64(math.Inf(1)) }},
		{name: "-Inf limit", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.Limit = orQuotaF64(math.Inf(-1)) }},
		{name: "nil weekly spend", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.UsageWeekly = nil }},
		{name: "negative spend", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.UsageWeekly = orQuotaF64(-0.01) }},
		{name: "NaN spend", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.UsageWeekly = orQuotaF64(math.NaN()) }},
		{name: "+Inf spend", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.UsageWeekly = orQuotaF64(math.Inf(1)) }},
		{name: "missing resets_at", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.ResetsAt = "" }},
		{name: "date only resets_at", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.ResetsAt = "2026-12-21" }},
		{name: "offset without colon", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.ResetsAt = "2026-12-21T00:00:00+0000" }},
		{name: "offset hour 24", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.ResetsAt = "2026-12-21T00:00:00+24:00" }},
		{name: "offset minute 60", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.ResetsAt = "2026-12-21T00:00:00+00:60" }},
		{name: "feb 30", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.ResetsAt = "2026-02-30T00:00:00Z" }},
		{name: "reset equals AsOf", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.ResetsAt = orQuotaResetString(base) }},
		{name: "reset before AsOf", mutate: func(s *wscred.OpenRouterUsageSnapshot) { s.Key.ResetsAt = orQuotaResetString(base - 1000) }},
		{name: "reset beyond AsOf+7d by 1ms", mutate: func(s *wscred.OpenRouterUsageSnapshot) {
			s.Key.ResetsAt = time.UnixMilli(base + int64(7*24*time.Hour/time.Millisecond) + 1).UTC().Format("2006-01-02T15:04:05.000Z")
		}},
		{name: "now equals reset", mutate: func(*wscred.OpenRouterUsageSnapshot) {}, nowMs: base + int64(24*time.Hour/time.Millisecond)},
		{name: "now after reset", mutate: func(*wscred.OpenRouterUsageSnapshot) {}, nowMs: base + int64(25*time.Hour/time.Millisecond)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := valid()
			tc.mutate(&snap)
			nowMs := tc.nowMs
			if nowMs == 0 {
				nowMs = base
			}
			window, ok := openRouterQuotaWindow(snap, nowMs)
			if ok {
				t.Fatalf("ineligible snapshot admitted: %+v", window)
			}
			if window.Kind != "" || window.AsOf != snap.AsOf {
				t.Fatalf("ineligible marker shape = %+v, want empty kind carrying AsOf", window)
			}
		})
	}
}

func TestOpenRouterQuotaWindowResetParsingExact(t *testing.T) {
	base := orQuotaBase()
	// One millisecond after AsOf and exactly AsOf+7d are both admitted.
	for _, tc := range []struct {
		name   string
		reset  string
		wantMs int64
	}{
		{"AsOf+1ms", time.UnixMilli(base + 1).UTC().Format("2006-01-02T15:04:05.000Z"), base + 1},
		{"AsOf+7d exact", orQuotaResetString(base + int64(7*24*time.Hour/time.Millisecond)), base + int64(7*24*time.Hour/time.Millisecond)},
		{"fractional", "2026-12-21T00:00:00.500Z", time.Date(2026, 12, 21, 0, 0, 0, 500_000_000, time.UTC).UnixMilli()},
		{"positive offset", "2026-12-21T02:00:00+02:00", time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC).UnixMilli()},
		{"negative offset", "2026-12-20T19:00:00-05:00", time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC).UnixMilli()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap := orQuotaSnapshot(base, 50, 5, tc.reset)
			window, ok := openRouterQuotaWindow(snap, base)
			if !ok || window.ResetsAt != tc.wantMs {
				t.Fatalf("reset %q -> %+v ok=%v, want resetsAt=%d", tc.reset, window, ok, tc.wantMs)
			}
		})
	}
	// Sub-millisecond fractions truncate to the same millisecond the
	// production parser reports, never rounding into the next one.
	snap := orQuotaSnapshot(base, 50, 5, "2026-12-21T00:00:00.0009Z")
	if window, ok := openRouterQuotaWindow(snap, base); !ok ||
		window.ResetsAt != time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("sub-ms reset -> %+v ok=%v", window, ok)
	}
}

func TestOpenRouterQuotaAdmissionFreshnessBoundaries(t *testing.T) {
	base := orQuotaBase()
	fp := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	slotID := openRouterSlotID(fp)
	maxAge := int64(openRouterQuotaMaxAgeMs)
	cases := []struct {
		name    string
		asOf    int64
		nowMs   int64
		admit   bool
		persist bool
	}{
		{name: "age zero", asOf: base, nowMs: base, admit: true, persist: true},
		{name: "age exactly 30m", asOf: base, nowMs: base + maxAge, admit: true, persist: true},
		{name: "age 30m plus 1ms", asOf: base, nowMs: base + maxAge + 1},
		{name: "future AsOf by 1ms", asOf: base + 1, nowMs: base},
		{name: "zero AsOf", asOf: 0, nowMs: base},
		{name: "zero now", asOf: base, nowMs: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := orQuotaFileStore(t)
			st := &openRouterKeyState{}
			snap := orQuotaValidSnapshot(tc.asOf, 25)
			orQuotaAcceptLocked(t, s, st, fp, snap, tc.nowMs)
			if tc.admit {
				if st.quota.Kind != "seven_day" || st.quota.Percent != 50 || st.quota.AsOf != tc.asOf {
					t.Fatalf("admitted window = %+v", st.quota)
				}
			} else if st.quota.Kind != "" {
				t.Fatalf("rejected observation set a window: %+v", st.quota)
			}
			if _, err := os.Stat(filepath.Join(s.dir, openRouterQuotaHistoryCache)); tc.persist {
				if err != nil {
					t.Fatalf("admitted observation was not persisted: %v", err)
				}
				if got := orQuotaFileSamplesFor(t, s, slotID); len(got) != 1 || got[0].Percent != 50 {
					t.Fatalf("persisted samples = %+v", got)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("rejected observation left a history file: %v", err)
			}
		})
	}
	// A stale or future completion never clears a newer accepted window.
	t.Run("stale completion keeps newer window", func(t *testing.T) {
		s := orQuotaFileStore(t)
		st := &openRouterKeyState{}
		orQuotaAcceptLocked(t, s, st, fp, orQuotaValidSnapshot(base, 25), base)
		// Older AsOf with an ineligible cadence, presented at a fresh now:
		// ignored wholesale, not treated as a clearing observation.
		stale := orQuotaValidSnapshot(base-1000, 40)
		stale.Key.LimitReset = "daily"
		orQuotaAcceptLocked(t, s, st, fp, stale, base)
		if st.quota.Kind != "seven_day" || st.quota.Percent != 50 {
			t.Fatalf("older completion replaced window: %+v", st.quota)
		}
		if got := orQuotaFileSamplesFor(t, s, slotID); len(got) != 1 {
			t.Fatalf("older completion appended: %+v", got)
		}
	})
}

func TestOpenRouterQuotaAdmissionOrderingTiesRolloverAndIneligible(t *testing.T) {
	base := orQuotaBase()
	fp := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	slotID := openRouterSlotID(fp)
	s := orQuotaFileStore(t)
	st := &openRouterKeyState{}
	minute := int64(time.Minute / time.Millisecond)
	reset1 := base + int64(3*24*time.Hour/time.Millisecond)
	reset2 := base + int64(5*24*time.Hour/time.Millisecond)

	accept := func(snap wscred.OpenRouterUsageSnapshot, nowMs int64) {
		t.Helper()
		orQuotaAcceptLocked(t, s, st, fp, snap, nowMs)
	}
	samples := func() []planUsageSample {
		t.Helper()
		if _, err := os.Stat(filepath.Join(s.dir, openRouterQuotaHistoryCache)); os.IsNotExist(err) {
			return nil
		}
		return orQuotaFileSamplesFor(t, s, slotID)
	}

	// Initial eligible observation.
	accept(orQuotaSnapshot(base, 50, 5, orQuotaResetString(reset1)), base)
	if st.quota.Percent != 10 || len(samples()) != 1 {
		t.Fatalf("initial = %+v samples=%+v", st.quota, samples())
	}
	// Equal identical observation: no-op, no second row.
	accept(orQuotaSnapshot(base, 50, 5, orQuotaResetString(reset1)), base+minute)
	if len(samples()) != 1 {
		t.Fatalf("identical tie appended: %+v", samples())
	}
	// Equal conflicting tie: rejected, window and samples unchanged.
	accept(orQuotaSnapshot(base, 50, 9, orQuotaResetString(reset1)), base+minute)
	if st.quota.Percent != 10 || len(samples()) != 1 {
		t.Fatalf("conflicting tie replaced window: %+v samples=%+v", st.quota, samples())
	}
	// Older eligible observation: ignored.
	accept(orQuotaSnapshot(base-minute, 50, 45, orQuotaResetString(reset1)), base)
	if st.quota.Percent != 10 || len(samples()) != 1 {
		t.Fatalf("older observation replaced window: %+v", st.quota)
	}
	// Reset rollover: newer AsOf with the next reset appends and re-windows.
	rollover := base + int64(2*24*time.Hour/time.Millisecond)
	accept(orQuotaSnapshot(rollover, 50, 20, orQuotaResetString(reset2)), rollover)
	if st.quota.ResetsAt != reset2 || st.quota.Percent != 40 || len(samples()) != 2 {
		t.Fatalf("rollover = %+v samples=%+v", st.quota, samples())
	}
	// Newer ineligible observation clears only the current window; the
	// retained samples below it stay.
	clearAt := rollover + minute
	ineligible := orQuotaSnapshot(clearAt, 50, 20, orQuotaResetString(reset2))
	ineligible.Key.LimitReset = "daily"
	accept(ineligible, clearAt)
	if st.quota.Kind != "" || st.quota.AsOf != clearAt || len(samples()) != 2 {
		t.Fatalf("ineligible clear = %+v samples=%+v", st.quota, samples())
	}
	// An equal-AsOf eligible observation cannot resurrect past the marker.
	accept(orQuotaSnapshot(clearAt, 50, 1, orQuotaResetString(reset2)), clearAt)
	if st.quota.Kind != "" || len(samples()) != 2 {
		t.Fatalf("tie past marker resurrected: %+v samples=%+v", st.quota, samples())
	}
	// An older eligible observation also stays ignored after the clear.
	accept(orQuotaSnapshot(rollover, 50, 1, orQuotaResetString(reset2)), rollover)
	if st.quota.Kind != "" || len(samples()) != 2 {
		t.Fatalf("older-after-clear resurrected: %+v", st.quota)
	}
	// A newer eligible observation supersedes the marker and appends.
	next := clearAt + minute
	accept(orQuotaSnapshot(next, 50, 2, orQuotaResetString(reset2)), next)
	if st.quota.Kind != "seven_day" || st.quota.Percent != 4 || len(samples()) != 3 {
		t.Fatalf("post-clear eligible = %+v samples=%+v", st.quota, samples())
	}
	// Persisted identity: every row is the opaque slot, never the fingerprint.
	for _, sample := range samples() {
		if sample.Harness != "openrouter" || sample.Kind != "seven_day" || sample.Source != "via OpenRouter" ||
			sample.Group != slotID || sample.SlotID != slotID {
			t.Fatalf("stored sample identity = %+v", sample)
		}
	}
}

func TestOpenRouterQuotaProjectionSourceClockAndEligibility(t *testing.T) {
	base := orQuotaBase()
	fp := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	s := orQuotaFileStore(t)
	s.mu.Lock()
	k := s.ensureOpenRouterKeyedLocked()
	st := s.ensureOpenRouterKeyStateLocked(k, fp)
	k.sharedFP = fp
	k.sharedConfig = true
	k.sharedGen = s.openRouterGen
	s.mu.Unlock()
	reset := base + int64(3*24*time.Hour/time.Millisecond)
	orQuotaAcceptLocked(t, s, st, fp, orQuotaSnapshot(base, 50, 25, orQuotaResetString(reset)), base)

	windowsAt := func(nowMs int64) []planUsageWindow {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.openRouterQuotaWindowsLocked(fp, nowMs)
	}
	if got := windowsAt(base); len(got) != 1 || got[0].Percent != 50 || got[0].AsOf != base {
		t.Fatalf("fresh source window hidden: %+v", got)
	}
	// A newer local/summary clock on the same state must not extend the
	// source window: st.snap/checkpoint move, the quota AsOf does not.
	s.mu.Lock()
	st.snap = &wscred.OpenRouterUsageSnapshot{AsOf: base + int64(29*time.Minute/time.Millisecond)}
	st.checkedAt = base + int64(29*time.Minute/time.Millisecond)
	s.mu.Unlock()
	if got := windowsAt(base + int64(openRouterQuotaMaxAgeMs)); len(got) != 1 {
		t.Fatalf("exactly-30m source window hidden: %+v", got)
	}
	if got := windowsAt(base + int64(openRouterQuotaMaxAgeMs) + 1); len(got) != 0 {
		t.Fatalf("local/summary freshness resurrected a stale source window: %+v", got)
	}
	// Reset expiry hides the window even inside the freshness bound.
	if got := windowsAt(reset); len(got) != 0 {
		t.Fatalf("expired-reset window projected: %+v", got)
	}
	// Losing shared eligibility (and having no Pi holder) hides it too.
	s.mu.Lock()
	k.sharedConfig = false
	s.mu.Unlock()
	if got := windowsAt(base); len(got) != 0 {
		t.Fatalf("ineligible credential projected a window: %+v", got)
	}
	// A rejected key state hides it even when the credential matches again.
	s.mu.Lock()
	k.sharedConfig = true
	st.rejected = true
	s.mu.Unlock()
	if got := windowsAt(base); len(got) != 0 {
		t.Fatalf("rejected key projected a window: %+v", got)
	}
}
