package wsmeta

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// The dashboard startup snapshot skips only the openrouter quota bodies:
// Load keeps its full semantics, LoadForDashboard preserves every other
// history and carries per-slot metadata instead of cold sample bodies, and
// the per-slot queries read one slot at a time under explicit limits.

func orQuotaTestStore(t *testing.T) *Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "dashboard")
	s := openTest(t, dir, testOpts())
	if _, err := s.Cutover(context.Background(), CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	return s
}

type orQuotaTestSample struct {
	Harness  string  `json:"harness"`
	Group    string  `json:"group,omitempty"`
	Kind     string  `json:"kind"`
	Source   string  `json:"source"`
	SlotID   string  `json:"slotId,omitempty"`
	ResetsAt int64   `json:"resetsAt"`
	AsOf     int64   `json:"asOf"`
	Percent  float64 `json:"percent"`
}

func orQuotaTestAppend(t *testing.T, s *Store, history string, samples []orQuotaTestSample) {
	t.Helper()
	var adds []UsageSample
	for _, v := range samples {
		body, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		adds = append(adds, UsageSample{
			Harness: v.Harness, Group: v.Group, Kind: v.Kind, Source: v.Source,
			ResetsAt: v.ResetsAt, AsOf: v.AsOf, Percent: v.Percent, Body: body,
		})
	}
	if _, err := s.MutateUsageHistory(context.Background(), history, adds, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func orQuotaTestRow(slot string, asOf, resetsAt int64, percent float64) orQuotaTestSample {
	return orQuotaTestSample{
		Harness: "openrouter", Group: slot, Kind: "seven_day", Source: "via OpenRouter",
		SlotID: slot, ResetsAt: resetsAt, AsOf: asOf, Percent: percent,
	}
}

func TestLoadForDashboardSkipsOpenRouterBodiesPreservesOthers(t *testing.T) {
	ctx := context.Background()
	s := orQuotaTestStore(t)
	slotA := strings.Repeat("a", 32)
	slotB := strings.Repeat("b", 32)
	const base = int64(1_700_000_000_000)
	orQuotaTestAppend(t, s, UsageHistoryOpenRouter, []orQuotaTestSample{
		orQuotaTestRow(slotA, base, base+100_000, 10),
		orQuotaTestRow(slotA, base+1_000, base+100_000, 20),
		orQuotaTestRow(slotA, base+2_000, base+200_000, 30),
		orQuotaTestRow(slotB, base+500, base+100_000, 40),
	})
	orQuotaTestAppend(t, s, UsageHistoryDefault, []orQuotaTestSample{{
		Harness: "codex", Kind: "seven_day", Source: "via Pi",
		ResetsAt: base + 100_000, AsOf: base, Percent: 55,
	}})

	full, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(full.UsageHistory[UsageHistoryOpenRouter].Samples); got != 4 {
		t.Fatalf("full Load openrouter samples = %d, want 4", got)
	}
	if len(full.OpenRouterQuotaSlots) != 0 {
		t.Fatalf("full Load must not populate quota slots: %+v", full.OpenRouterQuotaSlots)
	}
	if got := len(full.UsageHistory[UsageHistoryDefault].Samples); got != 1 {
		t.Fatalf("full Load default samples = %d, want 1", got)
	}

	dash, err := s.LoadForDashboard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(dash.UsageHistory[UsageHistoryOpenRouter].Samples); got != 0 {
		t.Fatalf("dashboard snapshot retained %d openrouter bodies, want 0", got)
	}
	def := dash.UsageHistory[UsageHistoryDefault].Samples
	if len(def) != 1 || def[0].Percent != 55 || def[0].Harness != "codex" {
		t.Fatalf("dashboard snapshot changed other histories: %+v", def)
	}
	if len(dash.OpenRouterQuotaSlots) != 2 {
		t.Fatalf("dashboard quota slots = %+v, want 2", dash.OpenRouterQuotaSlots)
	}
	bySlot := map[string]OpenRouterQuotaSlotMeta{}
	for _, m := range dash.OpenRouterQuotaSlots {
		bySlot[m.Group] = m
	}
	a, ok := bySlot[slotA]
	if !ok || a.Count != 3 || a.OldestAsOf != base || a.NewestAsOf != base+2_000 ||
		a.NewestResetsAt != base+200_000 || a.NewestPercent != 30 {
		t.Fatalf("slot A meta = %+v (held=%v)", a, ok)
	}
	b, ok := bySlot[slotB]
	if !ok || b.Count != 1 || b.OldestAsOf != base+500 || b.NewestAsOf != base+500 || b.NewestPercent != 40 {
		t.Fatalf("slot B meta = %+v (held=%v)", b, ok)
	}
}

func TestOpenRouterQuotaPerSlotQueriesBoundedAndIsolated(t *testing.T) {
	ctx := context.Background()
	s := orQuotaTestStore(t)
	slotA := strings.Repeat("a", 32)
	slotB := strings.Repeat("b", 32)
	const base = int64(1_700_000_000_000)
	orQuotaTestAppend(t, s, UsageHistoryOpenRouter, []orQuotaTestSample{
		orQuotaTestRow(slotA, base+1_000, base+100_000, 10),
		orQuotaTestRow(slotA, base+2_000, base+100_000, 20),
		orQuotaTestRow(slotA, base+3_000, base+100_000, 30),
		orQuotaTestRow(slotB, base+1_500, base+100_000, 40),
	})

	rows, err := s.OpenRouterQuotaSamples(ctx, slotA, base+2_000, true, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].AsOf != base+3_000 || rows[1].AsOf != base+2_000 {
		t.Fatalf("since-filtered slot A rows = %+v", rows)
	}
	for _, r := range rows {
		if r.Group != slotA || len(r.Body) == 0 {
			t.Fatalf("slot isolation breached: %+v", r)
		}
	}
	limited, err := s.OpenRouterQuotaSamples(ctx, slotA, 0, false, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 2 || limited[0].AsOf != base+3_000 {
		t.Fatalf("limited rows = %+v, want newest 2", limited)
	}
	if _, err := s.OpenRouterQuotaSamples(ctx, "", 0, false, 2); err == nil {
		t.Fatal("empty group accepted")
	}
	if _, err := s.OpenRouterQuotaSamples(ctx, slotA, 0, false, 0); err == nil {
		t.Fatal("non-positive limit accepted")
	}

	oldest, err := s.OpenRouterQuotaOldestSeqs(ctx, slotA, 0, false, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(oldest) != 2 || oldest[0].AsOf != base+1_000 || oldest[1].AsOf != base+2_000 {
		t.Fatalf("oldest seqs = %+v", oldest)
	}
	expired, err := s.OpenRouterQuotaExpiredSeqs(ctx, slotA, base+2_000)
	if err != nil {
		t.Fatal(err)
	}
	if len(expired) != 1 || expired[0].AsOf != base+1_000 {
		t.Fatalf("expired seqs = %+v, want only as_of < cutoff", expired)
	}
	metas, err := s.OpenRouterQuotaSlotMeta(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 2 {
		t.Fatalf("slot metas = %+v, want 2", metas)
	}
}
