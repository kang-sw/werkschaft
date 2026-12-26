package wsdashboard

import (
	"math"
	"sort"
	"time"
)

// Burn-rate projection for seven_day (daily) and five_hour (hourly) windows on
// GET /rail/usage (tickets 261224-feat-weekly-usage-probe-daily-burn-rate and
// 261226-feat-quota-footer-single-bar-meter). The rate is computed from the
// already loaded history memos only and is set on response copies of the
// windows, never on stored windows (7322).
const (
	dailyBurnLookbackMs = int64(6 * time.Hour / time.Millisecond)
	dailyBurnFloorMs    = int64(time.Hour / time.Millisecond)
	dailyBurnDayMs      = float64(24 * time.Hour / time.Millisecond)

	hourlyBurnLookbackMs = int64(time.Hour / time.Millisecond)
	hourlyBurnFloorMs    = int64(10 * time.Minute / time.Millisecond)
	hourlyBurnHourMs     = float64(time.Hour / time.Millisecond)
)

// burnSpec parameterizes the continuous-segment rate: the interpolation
// lookback, the minimum denominator span, and the unit the rate is expressed
// per (percentage points per unitMs).
type burnSpec struct {
	lookbackMs, floorMs int64
	unitMs              float64
}

var (
	dailyBurnSpec  = burnSpec{lookbackMs: dailyBurnLookbackMs, floorMs: dailyBurnFloorMs, unitMs: dailyBurnDayMs}
	hourlyBurnSpec = burnSpec{lookbackMs: hourlyBurnLookbackMs, floorMs: hourlyBurnFloorMs, unitMs: hourlyBurnHourMs}
)

// burnSpecFor returns the rate spec of a window kind.
func burnSpecFor(kind string) (burnSpec, bool) {
	switch kind {
	case "seven_day":
		return dailyBurnSpec, true
	case "five_hour":
		return hourlyBurnSpec, true
	}
	return burnSpec{}, false
}

// dailyBurnRate returns the rolling daily burn rate (6h lookback, 1h floor, per
// day) for a seven_day window; see burnRate.
func dailyBurnRate(samples []planUsageSample, cur planUsageSample) (pct float64, windowMs int64, ok bool) {
	return burnRate(samples, cur, dailyBurnSpec)
}

// hourlyBurnRate returns the rolling hourly burn rate (1h lookback, 10min
// floor, per hour) for a five_hour window; see burnRate.
func hourlyBurnRate(samples []planUsageSample, cur planUsageSample) (pct float64, windowMs int64, ok bool) {
	return burnRate(samples, cur, hourlyBurnSpec)
}

// burnRate returns the rolling burn rate in percentage points per spec.unitMs
// for the displayed window cur (AsOf, Percent, ResetsAt), and the denominator
// span in milliseconds it used. samples are the slot-filtered rows of cur's
// (harness, group, kind) series, in any order.
//
// The rate reads the current continuous segment ending at cur: walking back,
// an older point joins only while its ResetsAt equals the next-newer point's
// and its Percent does not exceed it, so window resets and reset credits
// break the segment instead of producing negative or distorted rates. When
// the segment reaches cur.AsOf-lookback the percent there is interpolated
// between the bracketing points and the rate spans the lookback; otherwise it
// spans the observed time, floored at spec.floorMs. A segment of fewer than
// two points has no rate (ok is false).
func burnRate(samples []planUsageSample, cur planUsageSample, spec burnSpec) (pct float64, windowMs int64, ok bool) {
	if cur.AsOf <= 0 {
		return 0, 0, false
	}
	target := cur.AsOf - spec.lookbackMs
	var bracket planUsageSample
	hasBracket := false
	var recent []planUsageSample
	for _, v := range samples {
		switch {
		case v.AsOf >= cur.AsOf:
			// Later samples are ignored; one at cur.AsOf is replaced by cur.
		case v.AsOf > target:
			recent = append(recent, v)
		case !hasBracket || usageTrendBefore(bracket, v):
			bracket, hasBracket = v, true
		}
	}
	sort.Slice(recent, func(a, b int) bool { return usageTrendBefore(recent[a], recent[b]) })
	continues := func(older, newer planUsageSample) bool {
		return older.ResetsAt == newer.ResetsAt && older.Percent <= newer.Percent
	}
	oldest, points := cur, 1
	for i := len(recent) - 1; i >= 0; i-- {
		v := recent[i]
		if v.AsOf == oldest.AsOf {
			continue // collapsed: the last-sorting sample at this AsOf was already seen
		}
		if !continues(v, oldest) {
			hasBracket = false
			break
		}
		oldest, points = v, points+1
	}
	if hasBracket && continues(bracket, oldest) {
		// oldest.AsOf > target >= bracket.AsOf, so the span is positive.
		at := bracket.Percent + (oldest.Percent-bracket.Percent)*float64(target-bracket.AsOf)/float64(oldest.AsOf-bracket.AsOf)
		return roundBurnRate((cur.Percent - at) * spec.unitMs / float64(spec.lookbackMs)), spec.lookbackMs, true
	}
	if points < 2 {
		return 0, 0, false
	}
	denom := max(spec.floorMs, cur.AsOf-oldest.AsOf)
	return roundBurnRate((cur.Percent - oldest.Percent) * spec.unitMs / float64(denom)), denom, true
}

// roundBurnRate clamps a rate at zero (also mapping NaN and -0 to 0) and
// rounds it to one decimal place.
func roundBurnRate(rate float64) float64 {
	if !(rate > 0) {
		return 0
	}
	return math.Round(rate*10) / 10
}

// roundDailyBurn is the historical name of roundBurnRate.
func roundDailyBurn(rate float64) float64 { return roundBurnRate(rate) }

// burnMemo names the history memo a series is read from. Series never share
// rows across memos: Codex seven_day lives in s.hist while Codex five_hour
// lives in s.codexHist, and AgY keeps both kinds in s.agyHist.
type burnMemo uint8

const (
	burnMemoHist burnMemo = iota
	burnMemoCodexHist
	burnMemoAgyHist
)

// burnSeriesKey identifies one series. The window kind is part of the key so
// kinds that share a memo and (harness, group), such as AgY 5h and 7d, never
// mix rows.
type burnSeriesKey struct {
	memo           burnMemo
	kind           string
	harness, group string
}

// burnMemoFor selects the memo for a window kind of an entry harness
// (historyHarnessFor-normalized harness is codex for codex and codex_openai).
func burnMemoFor(entryHarness, kind string) burnMemo {
	switch {
	case isAgySlotHarness(entryHarness):
		return burnMemoAgyHist
	case kind == "five_hour" && historyHarnessFor(entryHarness) == "codex":
		return burnMemoCodexHist
	}
	return burnMemoHist
}

// burnSeries collects, in one memo pass, the rows any of its windows can
// read: those in (lo, hi] plus the newest row at or before lo, where lo is the
// smallest window target and hi the largest window AsOf.
type burnSeries struct {
	slot       string
	lo, hi     int64
	bracket    planUsageSample
	hasBracket bool
	samples    []planUsageSample
}

func (b *burnSeries) add(v planUsageSample) {
	switch {
	case v.AsOf > b.hi:
	case v.AsOf > b.lo:
		b.samples = append(b.samples, v)
	case !b.hasBracket || usageTrendBefore(b.bracket, v):
		b.bracket, b.hasBracket = v, true
	}
}

// withBurnRates returns entries with the burn fields set on enabled seven_day
// (daily) and five_hour (hourly) windows that have a rate. It returns entries
// itself when no window gets one, and otherwise a copy, so neither entries nor
// any stored window is modified. It reads only the in-memory history memos
// (s.hist for Claude five_hour and every seven_day, s.codexHist for Codex
// five_hour, s.agyHist for both AgY kinds) under one s.mu acquisition and never
// touches disk: a memo that is not loaded or holds a content error yields no
// rate.
func (s *planUsageStore) withBurnRates(entries []planUsageEntry) []planUsageEntry {
	if s == nil || len(entries) == 0 {
		return entries
	}
	type want struct {
		entry, window int
		key           burnSeriesKey
		spec          burnSpec
		cur           planUsageSample
	}
	var wants []want
	series := map[burnSeriesKey]*burnSeries{}
	slotHarness := map[burnSeriesKey]string{}
	for i, e := range entries {
		for j, w := range e.Windows {
			spec, ok := burnSpecFor(w.Kind)
			if !ok || w.Disabled {
				continue
			}
			at := w.AsOf
			if at == 0 {
				at = e.AsOf
			}
			if at <= 0 {
				continue
			}
			harness := historyHarnessFor(e.Harness)
			key := burnSeriesKey{memo: burnMemoFor(e.Harness, w.Kind), kind: w.Kind, harness: harness, group: e.Group}
			wants = append(wants, want{entry: i, window: j, key: key, spec: spec, cur: planUsageSample{Harness: harness, Group: e.Group, Kind: w.Kind, Source: e.Source, ResetsAt: w.ResetsAt, AsOf: at, Percent: w.Percent}})
			lo := at - spec.lookbackMs
			if b := series[key]; b != nil {
				b.lo, b.hi = min(b.lo, lo), max(b.hi, at)
			} else {
				series[key] = &burnSeries{lo: lo, hi: at}
				slotHarness[key] = harness
			}
		}
	}
	if len(wants) == 0 {
		return entries
	}
	s.mu.Lock()
	for key, b := range series {
		b.slot = s.activeSlotForHarnessLocked(slotHarness[key])
	}
	for _, m := range []struct {
		id   burnMemo
		memo *planUsageHistoryMemo
	}{{burnMemoHist, &s.hist}, {burnMemoCodexHist, &s.codexHist}, {burnMemoAgyHist, &s.agyHist}} {
		if !m.memo.ok || m.memo.err != nil {
			continue
		}
		for _, r := range m.memo.file.Records {
			v := r.Sample
			b := series[burnSeriesKey{memo: m.id, kind: v.Kind, harness: v.Harness, group: v.Group}]
			if b != nil && historySampleFitsActiveSlot(v, b.slot) {
				b.add(v)
			}
		}
	}
	s.mu.Unlock()
	for _, b := range series {
		if b.hasBracket {
			b.samples = append(b.samples, b.bracket)
		}
	}
	var out []planUsageEntry
	for _, w := range wants {
		pct, windowMs, ok := burnRate(series[w.key].samples, w.cur, w.spec)
		if !ok {
			continue
		}
		if out == nil {
			out = clonePlanUsageEntries(entries)
		}
		win := &out[w.entry].Windows[w.window]
		if w.key.kind == "five_hour" {
			win.HourlyBurnPct, win.HourlyBurnWindowMs = &pct, windowMs
		} else {
			win.DailyBurnPct, win.DailyBurnWindowMs = &pct, windowMs
		}
	}
	if out == nil {
		return entries
	}
	return out
}
