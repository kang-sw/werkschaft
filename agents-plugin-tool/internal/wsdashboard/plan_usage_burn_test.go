package wsdashboard

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

const (
	burnHourMs  = int64(time.Hour / time.Millisecond)
	burnNow     = int64(1_800_000_000_000)
	burnResetAt = burnNow + 3*24*burnHourMs
)

func burnSample(ago time.Duration, pct float64) planUsageSample {
	return planUsageSample{Harness: "claude", Kind: "seven_day", Source: "Claude push", ResetsAt: burnResetAt, AsOf: burnNow - int64(ago/time.Millisecond), Percent: pct}
}

func burnCur(pct float64) planUsageSample { return burnSample(0, pct) }

func wantBurn(t *testing.T, samples []planUsageSample, cur planUsageSample, pct float64, windowMs int64) {
	t.Helper()
	got, gotWindow, ok := dailyBurnRate(samples, cur)
	if !ok || got != pct || gotWindow != windowMs {
		t.Fatalf("dailyBurnRate = (%v, %d, %v), want (%v, %d, true)", got, gotWindow, ok, pct, windowMs)
	}
}

func TestDailyBurnRateSixHourInterpolationAcrossIrregularGaps(t *testing.T) {
	// Bracket pair (-7h 12, -5.5h 13): 12 + 1*(1/1.5) at -6h, (20-12.667)*4.
	samples := []planUsageSample{burnSample(time.Hour, 19), burnSample(7*time.Hour, 12), burnSample(3*time.Hour, 15), burnSample(330*time.Minute, 13), burnSample(30*time.Hour, 2)}
	wantBurn(t, samples, burnCur(20), 29.3, 6*burnHourMs)
}

func TestDailyBurnRateSixHourInterpolationAcrossSleepGap(t *testing.T) {
	// The bracket sample sits 14h before the target: 10 + 6*(14/18) at -6h.
	samples := []planUsageSample{burnSample(20*time.Hour, 10), burnSample(2*time.Hour, 16), burnSample(30*time.Minute, 18)}
	wantBurn(t, samples, burnCur(20), 21.3, 6*burnHourMs)
}

func TestDailyBurnRateCompressesToObservedSpan(t *testing.T) {
	samples := []planUsageSample{burnSample(time.Hour, 14), burnSample(3*time.Hour, 11)}
	wantBurn(t, samples, burnCur(20), 72, 3*burnHourMs)
}

func TestDailyBurnRateShortSpanUsesOneHourFloor(t *testing.T) {
	wantBurn(t, []planUsageSample{burnSample(20*time.Minute, 19)}, burnCur(20), 24, burnHourMs)
}

func TestDailyBurnRateSingleSampleOmitted(t *testing.T) {
	if _, _, ok := dailyBurnRate(nil, burnCur(20)); ok {
		t.Fatal("rate reported without history")
	}
	// A stored sample at cur.AsOf is replaced by cur, leaving one point.
	if _, _, ok := dailyBurnRate([]planUsageSample{burnSample(0, 18)}, burnCur(20)); ok {
		t.Fatal("rate reported from a sample cur replaces")
	}
}

func TestDailyBurnRateUnchangedPercentIsZero(t *testing.T) {
	samples := []planUsageSample{burnSample(8*time.Hour, 20), burnSample(4*time.Hour, 20), burnSample(time.Hour, 20)}
	wantBurn(t, samples, burnCur(20), 0, 6*burnHourMs)
	zero := 0.0
	raw, err := json.Marshal(planUsageWindow{Kind: "seven_day", Percent: 20, AsOf: burnNow, DailyBurnPct: &zero, DailyBurnWindowMs: 6 * burnHourMs})
	if err != nil || !strings.Contains(string(raw), `"dailyBurnPct":0,`) {
		t.Fatalf("zero rate not emitted: %s %v", raw, err)
	}
}

func TestDailyBurnRateResetsAtChangeBreaksSegment(t *testing.T) {
	old := burnSample(8*time.Hour, 90)
	old.ResetsAt = burnNow - burnHourMs*3
	wantBurn(t, []planUsageSample{old, burnSample(2*time.Hour, 5)}, burnCur(8), 36, 2*burnHourMs)
}

func TestDailyBurnRateDropBreaksSegment(t *testing.T) {
	samples := []planUsageSample{burnSample(8*time.Hour, 30), burnSample(4*time.Hour, 40), burnSample(2*time.Hour, 25)}
	wantBurn(t, samples, burnCur(27), 24, 2*burnHourMs)
	// A drop at cur itself leaves a single point: omitted, never negative.
	if pct, _, ok := dailyBurnRate([]planUsageSample{burnSample(time.Hour, 40)}, burnCur(10)); ok {
		t.Fatalf("drop at cur reported %v", pct)
	}
}

func TestDailyBurnRateRoundingClampsNegative(t *testing.T) {
	for _, in := range []float64{-3, -0.01, math.Copysign(0, -1), math.NaN()} {
		if got := roundDailyBurn(in); got != 0 || math.Signbit(got) {
			t.Fatalf("roundDailyBurn(%v) = %v, want +0", in, got)
		}
	}
	if got := roundDailyBurn(21.333); got != 21.3 {
		t.Fatalf("roundDailyBurn(21.333) = %v", got)
	}
}

func TestDailyBurnRateIgnoresSamplesAfterCur(t *testing.T) {
	samples := []planUsageSample{burnSample(-time.Hour, 50), burnSample(2*time.Hour, 14)}
	wantBurn(t, samples, burnCur(20), 72, 2*burnHourMs)
}

func TestDailyBurnRateCollapsesEqualAsOf(t *testing.T) {
	// Two rows at -2h: "via Pi" sorts after "via Codex CLI" and wins.
	a := burnSample(2*time.Hour, 30)
	a.Source = "via Codex CLI"
	b := burnSample(2*time.Hour, 14)
	b.Source = "via Pi"
	wantBurn(t, []planUsageSample{b, a}, burnCur(20), 72, 2*burnHourMs)
}

func TestHistorySampleFitsActiveSlot(t *testing.T) {
	stamp := func(h, slot string) planUsageSample { return planUsageSample{Harness: h, SlotID: slot} }
	cases := []struct {
		sample planUsageSample
		want   string
		fits   bool
	}{
		{stamp("claude", "b"), "", true},
		{stamp("claude", "a"), "a", true},
		{stamp("claude", "b"), "a", false},
		{stamp("claude", ""), "a", true},
		{stamp("agy", ""), "default", true},
		{stamp("agy", ""), "work", false},
		{stamp("agy", "work"), "work", true},
	}
	for _, c := range cases {
		if got := historySampleFitsActiveSlot(c.sample, c.want); got != c.fits {
			t.Fatalf("historySampleFitsActiveSlot(%+v, %q) = %v", c.sample, c.want, got)
		}
	}
}

func burnStore(t *testing.T, hist, agy []planUsageSample) *planUsageStore {
	t.Helper()
	s := usageTestStore(t)
	load := func(m *planUsageHistoryMemo, samples []planUsageSample) {
		m.ok = true
		for _, v := range samples {
			m.file.Records = append(m.file.Records, historyRecord(v))
		}
	}
	load(&s.hist, hist)
	load(&s.agyHist, agy)
	return s
}

func burnOf(t *testing.T, entries []planUsageEntry, i int) (float64, int64, bool) {
	t.Helper()
	w := entries[i].Windows[0]
	if w.DailyBurnPct == nil {
		return 0, w.DailyBurnWindowMs, false
	}
	return *w.DailyBurnPct, w.DailyBurnWindowMs, true
}

func TestDailyBurnFiltersInterleavedSlots(t *testing.T) {
	slotted := func(s planUsageSample, slot string) planUsageSample { s.SlotID = slot; return s }
	hist := []planUsageSample{
		burnSample(5*time.Hour, 9), // unstamped legacy row: belongs to the active slot
		slotted(burnSample(4*time.Hour, 10), "a"),
		slotted(burnSample(3*time.Hour, 60), "b"),
		slotted(burnSample(2*time.Hour, 12), "a"),
		slotted(burnSample(time.Hour, 70), "b"),
	}
	agySample := func(ago time.Duration, pct float64, slot string) planUsageSample {
		v := burnSample(ago, pct)
		v.Harness, v.Group, v.Source, v.SlotID = "agy", "gemini", "agy", slot
		return v
	}
	agy := []planUsageSample{agySample(4*time.Hour, 50, ""), agySample(2*time.Hour, 10, "work"), agySample(time.Hour, 55, "")}
	s := burnStore(t, hist, agy)
	s.claudeSlotID = "a"
	entries := []planUsageEntry{
		{Harness: "claude", Source: "Claude push", AsOf: burnNow, Windows: []planUsageWindow{{Kind: "seven_day", Percent: 14, ResetsAt: burnResetAt, AsOf: burnNow}}},
		{Harness: "agy", Group: "gemini", Source: "agy", AsOf: burnNow, Windows: []planUsageWindow{{Kind: "seven_day", Percent: 58, ResetsAt: burnResetAt, AsOf: burnNow}}},
	}
	for _, c := range []struct {
		agySlot string
		agyPct  float64
		agyWin  int64
	}{{"default", 48, 4 * burnHourMs}, {"work", 576, 2 * burnHourMs}} {
		s.agySlotID = c.agySlot
		out := s.withDailyBurn(entries)
		if pct, win, ok := burnOf(t, out, 0); !ok || pct != 24 || win != 5*burnHourMs {
			t.Fatalf("claude slot a burn = (%v, %d, %v), want (24, 5h, true)", pct, win, ok)
		}
		if pct, win, ok := burnOf(t, out, 1); !ok || pct != c.agyPct || win != c.agyWin {
			t.Fatalf("agy slot %s burn = (%v, %d, %v), want (%v, %d)", c.agySlot, pct, win, ok, c.agyPct, c.agyWin)
		}
	}
}

func TestDailyBurnStoreCopiesOnlySevenDayWindows(t *testing.T) {
	five := burnSample(2*time.Hour, 3)
	five.Kind = "five_hour"
	s := burnStore(t, []planUsageSample{burnSample(2*time.Hour, 14), five}, nil)
	in := []planUsageEntry{{Harness: "claude", Source: "Claude push", AsOf: burnNow, Windows: []planUsageWindow{
		{Kind: "five_hour", Percent: 5, ResetsAt: burnResetAt, AsOf: burnNow},
		{Kind: "seven_day", Percent: 20, ResetsAt: burnResetAt}, // AsOf falls back to the entry's
		{Kind: "seven_day", Percent: 20, ResetsAt: burnResetAt, AsOf: burnNow, Disabled: true},
	}}}
	s.claude = clonePlanUsageEntry(in[0])
	before := clonePlanUsageEntries(in)
	out := s.withDailyBurn(in)
	if !reflect.DeepEqual(in, before) || !reflect.DeepEqual(s.claude, before[0]) {
		t.Fatalf("withDailyBurn mutated its input or the store: %+v / %+v", in, s.claude)
	}
	ws := out[0].Windows
	if ws[0].DailyBurnPct != nil || ws[2].DailyBurnPct != nil || ws[1].DailyBurnPct == nil || *ws[1].DailyBurnPct != 72 || ws[1].DailyBurnWindowMs != 2*burnHourMs {
		t.Fatalf("burn fields = %+v", ws)
	}
	// No rate anywhere: the input slice itself comes back.
	none := []planUsageEntry{{Harness: "codex", Source: "via Pi", AsOf: burnNow, Windows: []planUsageWindow{{Kind: "seven_day", Percent: 1, AsOf: burnNow}}}}
	if got := s.withDailyBurn(none); &got[0] != &none[0] {
		t.Fatal("withDailyBurn copied entries without any rate")
	}
}

func TestDailyBurnLegacyJSONStoreReadsNoFile(t *testing.T) {
	s := burnStore(t, []planUsageSample{burnSample(2*time.Hour, 14)}, nil)
	if s.meta != nil {
		t.Fatal("fixture is not the legacy JSON store")
	}
	var stats, reads int
	s.statFile = func(path string) (os.FileInfo, error) { stats++; return os.Stat(path) }
	s.readFile = func(path string) ([]byte, error) { reads++; return os.ReadFile(path) }
	entries := []planUsageEntry{{Harness: "claude", Source: "Claude push", AsOf: burnNow, Windows: []planUsageWindow{{Kind: "seven_day", Percent: 20, ResetsAt: burnResetAt, AsOf: burnNow}}}}
	if _, _, ok := burnOf(t, s.withDailyBurn(entries), 0); !ok {
		t.Fatal("loaded memo produced no rate")
	}
	s.hist = planUsageHistoryMemo{} // not loaded: no rate, still no I/O
	if _, _, ok := burnOf(t, s.withDailyBurn(entries), 0); ok {
		t.Fatal("unloaded memo produced a rate")
	}
	if stats != 0 || reads != 0 {
		t.Fatalf("withDailyBurn touched disk: stats=%d reads=%d", stats, reads)
	}
}

func TestPlanUsageDailyBurnT0CompatResponseOnly(t *testing.T) {
	s := usageTestStore(t)
	now := time.Now().UnixMilli()
	reset := now + 3*24*burnHourMs
	for _, p := range []struct {
		at  int64
		pct float64
	}{{now - 3*burnHourMs, 10}, {now - burnHourMs, 12}, {now, 14}} {
		s.pushClaude(&wslive.Snapshot{Adapter: "claude", UpdatedAt: p.at, Usage: &wslive.Usage{LimitsAsOf: p.at, Limits: []wslive.UsageLimit{{Kind: "seven_day", Percent: p.pct, ResetsAt: reset}}}})
	}
	d := &Daemon{dir: s.dir, planUsage: s}
	for _, history := range []bool{false, true} {
		body := d.buildPlanUsagePayloadWithRefresh(history, false)
		raw, err := json.Marshal(body["entries"])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"dailyBurnPct":32,"dailyBurnWindowMs":10800000`) {
			t.Fatalf("history=%v response lacks the burn rate: %s", history, raw)
		}
		if history && strings.Contains(string(body["history"].(json.RawMessage)), "dailyBurn") {
			t.Fatal("history view carries burn fields")
		}
	}
	for _, name := range []string{planUsageCache, planUsageHistoryCache} {
		disk, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(disk), "dailyBurn") {
			t.Fatalf("%s persisted burn fields: %s", name, disk)
		}
	}
	if w := s.claude.Windows; len(w) != 1 || w[0].DailyBurnPct != nil || w[0].DailyBurnWindowMs != 0 {
		t.Fatalf("stored window gained burn fields: %+v", w)
	}
	// An older-shape window (no burn keys) still loads and re-encodes unchanged.
	const old = `{"kind":"seven_day","percent":3,"resetsAt":5,"asOf":1}`
	var w planUsageWindow
	if err := json.Unmarshal([]byte(old), &w); err != nil || w.DailyBurnPct != nil {
		t.Fatalf("older window: %+v %v", w, err)
	}
	if again, _ := json.Marshal(w); string(again) != old {
		t.Fatalf("older window re-encoded as %s", again)
	}
}
