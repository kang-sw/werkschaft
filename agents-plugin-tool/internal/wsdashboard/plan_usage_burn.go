package wsdashboard

import (
	"math"
	"sort"
	"time"
)

// Daily burn projection for weekly (seven_day) windows on GET /rail/usage
// (ticket 261224-feat-weekly-usage-probe-daily-burn-rate). The rate is
// computed from the already loaded history memos only and is set on response
// copies of the windows, never on stored windows (7322).
const (
	dailyBurnLookbackMs = int64(6 * time.Hour / time.Millisecond)
	dailyBurnFloorMs    = int64(time.Hour / time.Millisecond)
	dailyBurnDayMs      = float64(24 * time.Hour / time.Millisecond)
)

// dailyBurnRate returns the rolling daily burn rate in percentage points per
// day for the displayed weekly window cur (AsOf, Percent, ResetsAt), and the
// denominator span in milliseconds it used. samples are the slot-filtered
// rows of cur's (harness, group, seven_day) series, in any order.
//
// The rate reads the current continuous segment ending at cur: walking back,
// an older point joins only while its ResetsAt equals the next-newer point's
// and its Percent does not exceed it, so weekly resets and reset credits
// break the segment instead of producing negative or distorted rates. When
// the segment reaches cur.AsOf-6h the percent there is interpolated between
// the bracketing points and the rate spans 6h; otherwise it spans the
// observed time, floored at 1h. A segment of fewer than two points has no
// rate (ok is false).
func dailyBurnRate(samples []planUsageSample, cur planUsageSample) (pct float64, windowMs int64, ok bool) {
	if cur.AsOf <= 0 {
		return 0, 0, false
	}
	target := cur.AsOf - dailyBurnLookbackMs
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
		return roundDailyBurn((cur.Percent - at) * dailyBurnDayMs / float64(dailyBurnLookbackMs)), dailyBurnLookbackMs, true
	}
	if points < 2 {
		return 0, 0, false
	}
	denom := max(dailyBurnFloorMs, cur.AsOf-oldest.AsOf)
	return roundDailyBurn((cur.Percent - oldest.Percent) * dailyBurnDayMs / float64(denom)), denom, true
}

// roundDailyBurn clamps a rate at zero (also mapping NaN and -0 to 0) and
// rounds it to one decimal place.
func roundDailyBurn(rate float64) float64 {
	if !(rate > 0) {
		return 0
	}
	return math.Round(rate*10) / 10
}

type dailyBurnSeriesKey struct {
	agy            bool
	harness, group string
}

// dailyBurnSeries collects, in one memo pass, the rows any of its windows can
// read: those in (lo, hi] plus the newest row at or before lo, where lo is the
// smallest window target and hi the largest window AsOf.
type dailyBurnSeries struct {
	slot       string
	lo, hi     int64
	bracket    planUsageSample
	hasBracket bool
	samples    []planUsageSample
}

func (b *dailyBurnSeries) add(v planUsageSample) {
	switch {
	case v.AsOf > b.hi:
	case v.AsOf > b.lo:
		b.samples = append(b.samples, v)
	case !b.hasBracket || usageTrendBefore(b.bracket, v):
		b.bracket, b.hasBracket = v, true
	}
}

// withDailyBurn returns entries with the daily burn fields set on enabled
// seven_day windows that have a rate. It returns entries itself when no window
// gets one, and otherwise a copy, so neither entries nor any stored window is
// modified. It reads only the in-memory history memos (s.hist for Claude and
// Codex, s.agyHist for AgY) and never touches disk: a memo that is not loaded
// or holds a content error yields no rate.
func (s *planUsageStore) withDailyBurn(entries []planUsageEntry) []planUsageEntry {
	if s == nil || len(entries) == 0 {
		return entries
	}
	type want struct {
		entry, window int
		key           dailyBurnSeriesKey
		cur           planUsageSample
	}
	var wants []want
	series := map[dailyBurnSeriesKey]*dailyBurnSeries{}
	for i, e := range entries {
		for j, w := range e.Windows {
			if w.Kind != "seven_day" || w.Disabled {
				continue
			}
			at := w.AsOf
			if at == 0 {
				at = e.AsOf
			}
			if at <= 0 {
				continue
			}
			key := dailyBurnSeriesKey{agy: isAgySlotHarness(e.Harness), harness: historyHarnessFor(e.Harness), group: e.Group}
			wants = append(wants, want{entry: i, window: j, key: key, cur: planUsageSample{Harness: key.harness, Group: e.Group, Kind: w.Kind, Source: e.Source, ResetsAt: w.ResetsAt, AsOf: at, Percent: w.Percent}})
			lo := at - dailyBurnLookbackMs
			if b := series[key]; b != nil {
				b.lo, b.hi = min(b.lo, lo), max(b.hi, at)
			} else {
				series[key] = &dailyBurnSeries{lo: lo, hi: at}
			}
		}
	}
	if len(wants) == 0 {
		return entries
	}
	s.mu.Lock()
	for key, b := range series {
		b.slot = s.activeSlotForHarnessLocked(key.harness)
	}
	for _, agy := range []bool{false, true} {
		memo := &s.hist
		if agy {
			memo = &s.agyHist
		}
		if !memo.ok || memo.err != nil {
			continue
		}
		for _, r := range memo.file.Records {
			v := r.Sample
			if v.Kind != "seven_day" {
				continue
			}
			b := series[dailyBurnSeriesKey{agy: agy, harness: v.Harness, group: v.Group}]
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
		pct, windowMs, ok := dailyBurnRate(series[w.key].samples, w.cur)
		if !ok {
			continue
		}
		if out == nil {
			out = clonePlanUsageEntries(entries)
		}
		win := &out[w.entry].Windows[w.window]
		win.DailyBurnPct, win.DailyBurnWindowMs = &pct, windowMs
	}
	if out == nil {
		return entries
	}
	return out
}
