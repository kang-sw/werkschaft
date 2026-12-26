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

func TestBurnRateRoundingClampsNegative(t *testing.T) {
	for _, in := range []float64{-3, -0.01, math.Copysign(0, -1), math.NaN()} {
		if got := roundBurnRate(in); got != 0 || math.Signbit(got) {
			t.Fatalf("roundBurnRate(%v) = %v, want +0", in, got)
		}
	}
	if got := roundBurnRate(21.333); got != 21.3 {
		t.Fatalf("roundBurnRate(21.333) = %v", got)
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
		out := s.withBurnRates(entries)
		if pct, win, ok := burnOf(t, out, 0); !ok || pct != 24 || win != 5*burnHourMs {
			t.Fatalf("claude slot a burn = (%v, %d, %v), want (24, 5h, true)", pct, win, ok)
		}
		if pct, win, ok := burnOf(t, out, 1); !ok || pct != c.agyPct || win != c.agyWin {
			t.Fatalf("agy slot %s burn = (%v, %d, %v), want (%v, %d)", c.agySlot, pct, win, ok, c.agyPct, c.agyWin)
		}
	}
}

func TestDailyBurnStoreCopiesEnabledWindowsOnly(t *testing.T) {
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
	out := s.withBurnRates(in)
	if !reflect.DeepEqual(in, before) || !reflect.DeepEqual(s.claude, before[0]) {
		t.Fatalf("withBurnRates mutated its input or the store: %+v / %+v", in, s.claude)
	}
	ws := out[0].Windows
	if ws[0].DailyBurnPct != nil || ws[0].HourlyBurnPct == nil || *ws[0].HourlyBurnPct != 1 || ws[0].HourlyBurnWindowMs != burnHourMs || ws[1].HourlyBurnPct != nil || ws[2].DailyBurnPct != nil || ws[2].HourlyBurnPct != nil || ws[1].DailyBurnPct == nil || *ws[1].DailyBurnPct != 72 || ws[1].DailyBurnWindowMs != 2*burnHourMs {
		t.Fatalf("burn fields = %+v", ws)
	}
	// No rate anywhere: the input slice itself comes back.
	none := []planUsageEntry{{Harness: "codex", Source: "via Pi", AsOf: burnNow, Windows: []planUsageWindow{{Kind: "seven_day", Percent: 1, AsOf: burnNow}}}}
	if got := s.withBurnRates(none); &got[0] != &none[0] {
		t.Fatal("withBurnRates copied entries without any rate")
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
	if _, _, ok := burnOf(t, s.withBurnRates(entries), 0); !ok {
		t.Fatal("loaded memo produced no rate")
	}
	s.hist = planUsageHistoryMemo{} // not loaded: no rate, still no I/O
	if _, _, ok := burnOf(t, s.withBurnRates(entries), 0); ok {
		t.Fatal("unloaded memo produced a rate")
	}
	if stats != 0 || reads != 0 {
		t.Fatalf("withBurnRates touched disk: stats=%d reads=%d", stats, reads)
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

func hourSample(ago time.Duration, pct float64) planUsageSample {
	v := burnSample(ago, pct)
	v.Kind = "five_hour"
	return v
}

func wantHourly(t *testing.T, samples []planUsageSample, cur planUsageSample, pct float64, windowMs int64) {
	t.Helper()
	got, gotWindow, ok := hourlyBurnRate(samples, cur)
	if !ok || got != pct || gotWindow != windowMs {
		t.Fatalf("hourlyBurnRate = (%v, %d, %v), want (%v, %d, true)", got, gotWindow, ok, pct, windowMs)
	}
}

func TestHourlyBurnRateOneHourInterpolation(t *testing.T) {
	// Bracket (-90m 10) and (-30m 18): 14 at -60m, so (20-14) per 1h.
	samples := []planUsageSample{hourSample(30*time.Minute, 18), hourSample(90*time.Minute, 10)}
	wantHourly(t, samples, hourSample(0, 20), 6, burnHourMs)
}

func TestHourlyBurnRateTenMinuteFloor(t *testing.T) {
	wantHourly(t, []planUsageSample{hourSample(5*time.Minute, 19)}, hourSample(0, 20), 6, burnHourMs/6)
}

func TestHourlyBurnRateCompressesToObservedSpan(t *testing.T) {
	wantHourly(t, []planUsageSample{hourSample(30*time.Minute, 18)}, hourSample(0, 20), 4, burnHourMs/2)
}

func TestHourlyBurnRateResetsAtChangeBreaksSegment(t *testing.T) {
	old := hourSample(30*time.Minute, 90)
	old.ResetsAt = burnNow - burnHourMs
	wantHourly(t, []planUsageSample{old, hourSample(20*time.Minute, 17)}, hourSample(0, 20), 9, burnHourMs/3)
	if _, _, ok := hourlyBurnRate([]planUsageSample{old}, hourSample(0, 20)); ok {
		t.Fatal("rate reported across a ResetsAt change")
	}
}

func burnStore3(t *testing.T, hist, codex, agy []planUsageSample) *planUsageStore {
	t.Helper()
	s := burnStore(t, hist, agy)
	s.codexHist.ok = true
	for _, v := range codex {
		s.codexHist.file.Records = append(s.codexHist.file.Records, historyRecord(v))
	}
	return s
}

func burnWindows(t *testing.T, entries []planUsageEntry, i int) (five, seven planUsageWindow) {
	t.Helper()
	for _, w := range entries[i].Windows {
		if w.Kind == "five_hour" {
			five = w
		} else {
			seven = w
		}
	}
	return
}

func wantWindowBurn(t *testing.T, label string, pct *float64, windowMs int64, wantPct float64, wantMs int64) {
	t.Helper()
	if pct == nil || *pct != wantPct || windowMs != wantMs {
		got := "nil"
		if pct != nil {
			got = strconvF(*pct)
		}
		t.Fatalf("%s burn = (%s, %d), want (%v, %d)", label, got, windowMs, wantPct, wantMs)
	}
}

func strconvF(f float64) string { b, _ := json.Marshal(f); return string(b) }

func burnWindowPair(five, seven float64) []planUsageWindow {
	return []planUsageWindow{{Kind: "five_hour", Percent: five, ResetsAt: burnResetAt, AsOf: burnNow}, {Kind: "seven_day", Percent: seven, ResetsAt: burnResetAt, AsOf: burnNow}}
}

func TestHourlyBurnClaudeFromHist(t *testing.T) {
	s := burnStore3(t, []planUsageSample{hourSample(30*time.Minute, 14), burnSample(2*time.Hour, 14)}, nil, nil)
	out := s.withBurnRates([]planUsageEntry{{Harness: "claude", Source: "Claude push", AsOf: burnNow, Windows: burnWindowPair(20, 20)}})
	five, seven := burnWindows(t, out, 0)
	wantWindowBurn(t, "claude 5h", five.HourlyBurnPct, five.HourlyBurnWindowMs, 12, burnHourMs/2)
	wantWindowBurn(t, "claude 7d", seven.DailyBurnPct, seven.DailyBurnWindowMs, 72, 2*burnHourMs)
	if five.DailyBurnPct != nil || seven.HourlyBurnPct != nil {
		t.Fatalf("burn fields crossed kinds: %+v", out[0].Windows)
	}
}

func TestHourlyBurnCodexSeriesIsolation(t *testing.T) {
	codex := func(v planUsageSample) planUsageSample { v.Harness, v.Source = "codex", "via Codex CLI"; return v }
	hist := []planUsageSample{
		codex(burnSample(2*time.Hour, 14)),    // Codex 7d
		codex(hourSample(10*time.Minute, 19)), // 5h row in the wrong memo: ignored
	}
	codexHist := []planUsageSample{
		codex(hourSample(30*time.Minute, 14)), // Codex 5h
		codex(burnSample(time.Hour, 19)),      // 7d row in the wrong memo: ignored
	}
	s := burnStore3(t, hist, codexHist, nil)
	out := s.withBurnRates([]planUsageEntry{
		{Harness: "codex", Source: "via Codex CLI", AsOf: burnNow, Windows: burnWindowPair(20, 20)},
		{Harness: codexOpenAIUnifiedHarness, Source: "via Codex CLI", AsOf: burnNow, Windows: burnWindowPair(20, 20)},
	})
	for i := range out {
		five, seven := burnWindows(t, out, i)
		wantWindowBurn(t, "codex 5h", five.HourlyBurnPct, five.HourlyBurnWindowMs, 12, burnHourMs/2)
		wantWindowBurn(t, "codex 7d", seven.DailyBurnPct, seven.DailyBurnWindowMs, 72, 2*burnHourMs)
	}
}

func TestHourlyBurnFiveHourMemoFollowsHarnessTrait(t *testing.T) {
	ext := HarnessTraitSet{"fixture": {SeparateFiveHourHistory: true}, "codex": {}}
	for _, c := range []struct {
		harness, kind string
		want          burnMemo
	}{
		{"fixture", "five_hour", burnMemoCodexHist},
		{"fixture", "seven_day", burnMemoHist},
		{"codex", "five_hour", burnMemoHist},
	} {
		if got := burnMemoFor(ext, c.harness, c.kind); got != c.want {
			t.Errorf("%s %s memo = %d, want %d", c.harness, c.kind, got, c.want)
		}
	}
}

func TestHourlyBurnAgySeriesIsolation(t *testing.T) {
	agy := func(v planUsageSample) planUsageSample {
		v.Harness, v.Group, v.Source = "agy", "gemini", "agy"
		return v
	}
	rows := []planUsageSample{agy(hourSample(30*time.Minute, 14)), agy(burnSample(2*time.Hour, 14))}
	s := burnStore3(t, nil, nil, rows)
	out := s.withBurnRates([]planUsageEntry{{Harness: "agy", Group: "gemini", Source: "agy", AsOf: burnNow, Windows: burnWindowPair(20, 20)}})
	five, seven := burnWindows(t, out, 0)
	wantWindowBurn(t, "agy 5h", five.HourlyBurnPct, five.HourlyBurnWindowMs, 12, burnHourMs/2)
	wantWindowBurn(t, "agy 7d", seven.DailyBurnPct, seven.DailyBurnWindowMs, 72, 2*burnHourMs)
}

func TestHourlyBurnStoreCopyOnly(t *testing.T) {
	s := burnStore3(t, []planUsageSample{hourSample(30*time.Minute, 14)}, nil, nil)
	in := []planUsageEntry{{Harness: "claude", Source: "Claude push", AsOf: burnNow, Windows: []planUsageWindow{{Kind: "five_hour", Percent: 20, ResetsAt: burnResetAt, AsOf: burnNow}}}}
	s.claude = clonePlanUsageEntry(in[0])
	before := clonePlanUsageEntries(in)
	out := s.withBurnRates(in)
	if !reflect.DeepEqual(in, before) || !reflect.DeepEqual(s.claude, before[0]) || out[0].Windows[0].HourlyBurnPct == nil {
		t.Fatalf("copy-only violated: in=%+v out=%+v", in, out)
	}
}

func TestHourlyBurnLegacyJSONStoreReadsNoFile(t *testing.T) {
	s := burnStore3(t, nil, []planUsageSample{{Harness: "codex", Kind: "five_hour", Source: "via Codex CLI", ResetsAt: burnResetAt, AsOf: burnNow - burnHourMs/2, Percent: 14}}, nil)
	var stats, reads int
	s.statFile = func(path string) (os.FileInfo, error) { stats++; return os.Stat(path) }
	s.readFile = func(path string) ([]byte, error) { reads++; return os.ReadFile(path) }
	entries := []planUsageEntry{{Harness: "codex", Source: "via Codex CLI", AsOf: burnNow, Windows: []planUsageWindow{{Kind: "five_hour", Percent: 20, ResetsAt: burnResetAt, AsOf: burnNow}}}}
	if out := s.withBurnRates(entries); out[0].Windows[0].HourlyBurnPct == nil {
		t.Fatal("loaded memo produced no rate")
	}
	s.codexHist = planUsageHistoryMemo{}
	if out := s.withBurnRates(entries); out[0].Windows[0].HourlyBurnPct != nil {
		t.Fatal("unloaded memo produced a rate")
	}
	if stats != 0 || reads != 0 {
		t.Fatalf("withBurnRates touched disk: stats=%d reads=%d", stats, reads)
	}
}

func TestPlanUsageHourlyBurnT0CompatResponseOnly(t *testing.T) {
	s := usageTestStore(t)
	now := time.Now().UnixMilli()
	reset := now + 3*burnHourMs
	for _, p := range []struct {
		at  int64
		pct float64
	}{{now - 3*burnHourMs, 10}, {now - burnHourMs, 12}, {now, 14}} {
		s.pushClaude(&wslive.Snapshot{Adapter: "claude", UpdatedAt: p.at, Usage: &wslive.Usage{LimitsAsOf: p.at, Limits: []wslive.UsageLimit{{Kind: "five_hour", Percent: p.pct, ResetsAt: reset}}}})
	}
	d := &Daemon{dir: s.dir, planUsage: s}
	for _, history := range []bool{false, true} {
		body := d.buildPlanUsagePayloadWithRefresh(history, false)
		raw, err := json.Marshal(body["entries"])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"hourlyBurnPct":2,"hourlyBurnWindowMs":3600000`) {
			t.Fatalf("history=%v response lacks the hourly burn rate: %s", history, raw)
		}
		if history && strings.Contains(string(body["history"].(json.RawMessage)), "ourlyBurn") {
			t.Fatal("history view carries burn fields")
		}
	}
	for _, name := range []string{planUsageCache, planUsageHistoryCache} {
		disk, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(disk), "ourlyBurn") {
			t.Fatalf("%s persisted hourly burn fields: %s", name, disk)
		}
	}
	if w := s.claude.Windows; len(w) != 1 || w[0].HourlyBurnPct != nil || w[0].HourlyBurnWindowMs != 0 {
		t.Fatalf("stored window gained hourly burn fields: %+v", w)
	}
}
