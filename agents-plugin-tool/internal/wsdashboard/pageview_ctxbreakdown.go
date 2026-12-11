package wsdashboard

import (
	"sort"
	"strconv"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wslive"
)

// The context bar's segments: the estimated active context breakdown
// (wslive/ctxbreakdown.go) rendered as weighted .sb-segment spans in the r-ctx
// region, each carrying its label, share and approximate tokens as data
// attributes for the morphing bar (frontend/src/context-bar-morph.ts).

// ctxSliceKeys order the bar segments; the injected prompt precedes
// gray base. Prompt and other slices appear only when they have tokens.
var ctxSliceKeys = []string{"ws_prompt", "compaction", "base", "ws", "file", "exec", "agent", "mailbox", "other"}

// CtxBreakdownView is the bar's segment source: Available is false without
// byte telemetry, so the fill renders as one plain run.
type CtxBreakdownView struct {
	Available bool
	Total     int64
	Rows      []CtxRow
}

// CtxRow is one segment; Pct is its whole-percent share of the breakdown.
type CtxRow struct {
	Key    string
	Tokens int64
	Pct    int
}

// ctxBreakdownView is nil for no breakdown at all (a hover card, a status
// without ring telemetry), else the chart; shares are whole percents (largest
// remainder, summing to 100) so tiny jitter leaves the markup unchanged.
func ctxBreakdownView(b *wslive.ContextBreakdown) *CtxBreakdownView {
	if b == nil {
		return nil
	}
	v := &CtxBreakdownView{}
	vals := map[string]int64{"ws_prompt": b.WSPrompt, "compaction": b.Compaction, "ws": b.WS, "file": b.File, "exec": b.Exec, "agent": b.Agent, "mailbox": b.Mailbox, "other": b.Other, "base": b.Base}
	for _, k := range ctxSliceKeys {
		v.Total += max(vals[k], 0)
	}
	if !b.HasData || v.Total <= 0 {
		return v
	}
	v.Available = true
	for _, k := range ctxSliceKeys {
		if (k == "other" || k == "ws_prompt" || k == "compaction") && vals[k] <= 0 {
			continue
		}
		v.Rows = append(v.Rows, CtxRow{Key: k, Tokens: max(vals[k], 0)})
	}
	shares := make([]int64, len(v.Rows))
	for i, r := range v.Rows {
		shares[i] = r.Tokens
	}
	for i, p := range wholePercents(shares) {
		v.Rows[i].Pct = p
	}
	return v
}

// wholePercents rounds shares to integer percents summing to exactly 100
// (largest remainder); all zero in, all zero out.
func wholePercents(shares []int64) []int {
	out := make([]int, len(shares))
	var sum int64
	for _, s := range shares {
		sum += s
	}
	if sum <= 0 {
		return out
	}
	type rem struct {
		i    int
		frac int64
	}
	var rems []rem
	left := 100
	for i, s := range shares {
		out[i] = int(s * 100 / sum)
		left -= out[i]
		rems = append(rems, rem{i, s * 100 % sum})
	}
	sort.SliceStable(rems, func(a, b int) bool { return rems[a].frac > rems[b].frac })
	for k := 0; left > 0 && k < len(rems); k++ {
		if shares[rems[k].i] > 0 {
			out[rems[k].i]++
			left--
		}
	}
	return out
}

// approxTokens is a breakdown figure: "~842", "~12.3K", "~1.2M".
func approxTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return "~" + strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
	case n >= 1_000:
		return "~" + strconv.FormatFloat(float64(n)/1_000, 'f', 1, 64) + "K"
	}
	return "~" + strconv.FormatInt(max(n, 0), 10)
}

func ctxCategoryLabel(lang, key string) string {
	switch key {
	case "ws_prompt":
		return wsi18n.T(lang, "band.ctx.bd.ws_prompt")
	case "compaction":
		return wsi18n.T(lang, "band.ctx.bd.compaction")
	case "ws":
		return wsi18n.T(lang, "band.ctx.bd.ws")
	case "file":
		return wsi18n.T(lang, "band.ctx.bd.file")
	case "exec":
		return wsi18n.T(lang, "band.ctx.bd.exec")
	case "agent":
		return wsi18n.T(lang, "band.ctx.bd.agent")
	case "mailbox":
		return wsi18n.T(lang, "band.ctx.bd.mailbox")
	case "other":
		return wsi18n.T(lang, "band.ctx.bd.misc")
	}
	return wsi18n.T(lang, "band.ctx.bd.base")
}

// pctText is a segment share: "24%", or "<1%" for a non-empty slice that
// rounds to none.
func pctText(tokens int64, pct int) string {
	if pct == 0 && tokens > 0 {
		return "<1%"
	}
	return strconv.Itoa(pct) + "%"
}

// clampCtxBreakdown fits the injected prompt and the compaction carryover into
// the remainder the ring categories leave: ws_prompt is capped first, then
// compaction, and base takes what is left (never negative). Unknown tokens keep
// the reported figures.
func clampCtxBreakdown(b *wslive.ContextBreakdown, tokens *int64, injectedPromptBytes int) {
	if tokens != nil && *tokens > 0 {
		used := b.WS + b.File + b.Exec + b.Agent + b.Mailbox + b.Other
		rem := max(*tokens-used, 0)
		b.WSPrompt = 0
		if injectedPromptBytes > 0 {
			b.WSPrompt = min((int64(injectedPromptBytes)+2)/4, rem)
		}
		b.Compaction = max(min(b.Compaction, rem-b.WSPrompt), 0)
		b.Base = rem - b.WSPrompt - b.Compaction
	}
	b.HasData = b.HasData || b.WSPrompt > 0 || b.Compaction > 0
}

// withCtxBreakdown is snap with the daemon's active-window breakdown attached
// to its context usage. The snapshot may be shared and cached, so the change
// is made on copies. A ring with no tracked window (an external adapter's)
// is unavailable unless resident launch metadata supplies a prompt estimate.
func withCtxBreakdown(snap *wslive.Snapshot, ringDir string, injectedPromptBytes int) *wslive.Snapshot {
	if snap == nil || snap.Usage == nil || snap.Usage.Context == nil {
		return snap
	}
	b := wslive.ContextBreakdownFor(ringDir, snap.Usage.Context.Tokens)
	if b == nil {
		b = &wslive.ContextBreakdown{}
	}
	clampCtxBreakdown(b, snap.Usage.Context.Tokens, injectedPromptBytes)
	s, u, c := *snap, *snap.Usage, *snap.Usage.Context
	c.Breakdown = b
	u.Context = &c
	s.Usage = &u
	return &s
}
