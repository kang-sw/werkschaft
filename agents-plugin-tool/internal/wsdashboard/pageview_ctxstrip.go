package wsdashboard

import (
	"math"
	"strconv"
)

// The context bar's reveal strip (the 64px band above the morphed bar):
// self-only session telemetry (decision 2696). The left half is this
// session's cumulative usage and the right half its trailing five hours with
// a 15-minute sparkline. Every figure is formatted here from the values the
// band projection already holds; absent telemetry renders the same markup
// with "—" placeholders so the strip never changes height.

// ctxStripAbsent is the placeholder for a figure the projection lacks.
const ctxStripAbsent = "—"

// ctxSparkBars is the placeholder sparkline length: 20 bins of 15 minutes.
const ctxSparkBars = 20

// ctxSparkMaxPx is the tallest sparkline bar; ctxSparkMinPx keeps an empty
// bin visible.
const (
	ctxSparkMaxPx = 20.0
	ctxSparkMinPx = 2.0
)

// CtxStripHalf is one half of the strip.
type CtxStripHalf struct {
	// Known is false when the projection carries no totals (cold cache).
	Known bool
	// USD is "$4.82", "<$0.01", or "—" when nothing is priced.
	USD string
	// Priced is true when USD is a priced figure.
	Priced bool
	// Coverage is the priced share ("87.5%") when only part of the tokens
	// is priced; empty when all or none are.
	Coverage string
	// Unpriced is true when tokens exist but none could be priced.
	Unpriced bool
	// Token and rate figures; "—" when absent.
	In, Out, CacheRead, CacheWrite, Total, Hit, Turns string
	// Comp is the input/output/cache composition bar; empty without tokens.
	Comp []CtxStripComp
}

// CtxStripComp is one composition slice: Key is in, out, cr, or cw and
// Width its percent of the total.
type CtxStripComp struct {
	Key, Width string
}

// CtxSparkBar is one sparkline bar; Height is in px and Now marks the
// current bin.
type CtxSparkBar struct {
	Height string
	Now    bool
}

// CtxStrip is the whole strip.
type CtxStrip struct {
	Cum, Rolling5h CtxStripHalf
	Spark          []CtxSparkBar
}

// Strip is the reveal strip for b; nil-safe so the template can call it on
// any bar.
func (b *ContextBar) Strip() CtxStrip {
	if b == nil {
		return CtxStrip{Cum: ctxStripHalf(nil), Rolling5h: ctxStripHalf(nil), Spark: ctxSpark(nil)}
	}
	return CtxStrip{Cum: ctxStripHalf(b.SelfCumulative), Rolling5h: ctxStripHalf(b.SelfRolling5h), Spark: ctxSpark(b.SelfRolling5hBins)}
}

func ctxStripHalf(t *tokenMatrixTotals) CtxStripHalf {
	h := CtxStripHalf{USD: ctxStripAbsent, In: ctxStripAbsent, Out: ctxStripAbsent, CacheRead: ctxStripAbsent,
		CacheWrite: ctxStripAbsent, Total: ctxStripAbsent, Hit: ctxStripAbsent, Turns: ctxStripAbsent}
	if t == nil {
		return h
	}
	h.Known = true
	total := t.Input + t.Output + t.CacheRead + t.CacheWrite
	h.In, h.Out, h.CacheRead, h.CacheWrite = ctxStripTokens(t.Input), ctxStripTokens(t.Output), ctxStripTokens(t.CacheRead), ctxStripTokens(t.CacheWrite)
	h.Total, h.Turns = ctxStripTokens(total), strconv.FormatInt(max(t.Turns, 0), 10)
	if den := t.CacheRead + t.CacheWrite + t.Input; den > 0 {
		h.Hit = strconv.Itoa(int(math.Round(float64(t.CacheRead)/float64(den)*100))) + "%"
	}
	pricedTokens := t.pricedTokenTotal()
	switch {
	case pricedTokens > 0 || t.hasReportedCost():
		h.Priced = true
		h.USD = ctxStripUSD(t.pricedUSDTotal())
		if t.UnpricedTokens > 0 {
			denom := pricedTokens + t.UnpricedTokens
			if denom > 0 {
				cov := math.Floor(float64(pricedTokens)/float64(denom)*1000) / 10
				h.Coverage = strconv.FormatFloat(cov, 'f', 1, 64) + "%"
			}
		}
	case t.UnpricedTokens > 0 || total > 0:
		h.Unpriced = true
	}
	if total > 0 {
		for _, c := range []struct {
			key string
			n   int64
		}{{"in", t.Input}, {"out", t.Output}, {"cr", t.CacheRead}, {"cw", t.CacheWrite}} {
			if c.n > 0 {
				h.Comp = append(h.Comp, CtxStripComp{Key: c.key, Width: strconv.FormatFloat(float64(c.n)/float64(total)*100, 'f', 2, 64)})
			}
		}
	}
	return h
}

// ctxSpark scales the bins to the sparkline; without bins it is a flat row
// of minimum-height placeholders.
func ctxSpark(bins []int64) []CtxSparkBar {
	n := len(bins)
	if n == 0 {
		n = ctxSparkBars
	}
	var peak int64
	for _, v := range bins {
		peak = max(peak, v)
	}
	out := make([]CtxSparkBar, n)
	for i := range out {
		h := ctxSparkMinPx
		if peak > 0 && i < len(bins) {
			h = max(ctxSparkMinPx, float64(max(bins[i], 0))/float64(peak)*ctxSparkMaxPx)
		}
		out[i] = CtxSparkBar{Height: strconv.FormatFloat(h, 'f', 1, 64), Now: i == n-1}
	}
	return out
}

// ctxStripTokens is the strip's compact count: 842, 9.7K, 97K, 1.82M, 10.8M.
func ctxStripTokens(n int64) string {
	v := float64(max(n, 0))
	switch {
	case v >= 1e7:
		return strconv.FormatFloat(v/1e6, 'f', 1, 64) + "M"
	case v >= 1e6:
		return strconv.FormatFloat(v/1e6, 'f', 2, 64) + "M"
	case v >= 1e4:
		return strconv.FormatFloat(math.Round(v/1e3), 'f', 0, 64) + "K"
	case v >= 1e3:
		return strconv.FormatFloat(v/1e3, 'f', 1, 64) + "K"
	}
	return strconv.FormatInt(max(n, 0), 10)
}

// ctxStripUSD is a priced figure: "$4.82", or "<$0.01" for a positive cost
// that rounds to zero.
func ctxStripUSD(v float64) string {
	if v > 0 && v < 0.005 {
		return "<$0.01"
	}
	return "$" + strconv.FormatFloat(math.Max(v, 0), 'f', 2, 64)
}
