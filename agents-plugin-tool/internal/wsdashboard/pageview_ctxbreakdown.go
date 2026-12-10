package wsdashboard

import (
	"html/template"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wslive"
)

// The context meter's click popover (dashboard-ctx-breakdown.js): the numeric
// summary plus a server-rendered inline SVG donut of the estimated active
// context breakdown (wslive/ctxbreakdown.go). The markup rides in the r-ctx
// region as an inert <template>; the page script shows it in a popover that
// lives outside the swapped region. Everything dynamic is a number computed
// here or a table string, escaped by html/template; no raw HTML is injected.

// Donut geometry in the 120x120 viewBox.
const (
	donutR      = 44.0
	donutCenter = 60
)

// ctxSliceKeys order the bar, donut and legend; the injected prompt precedes
// gray base. Prompt and other slices appear only when they have tokens.
var ctxSliceKeys = []string{"ws_prompt", "compaction", "base", "ws", "file", "exec", "agent", "mailbox", "other"}

// CtxBreakdownView is the popover's chart: Available is false without byte
// telemetry, so only the numeric summary and a note show.
type CtxBreakdownView struct {
	Available bool
	Total     int64
	Rows      []CtxRow
}

// CtxRow is one legend row; Pct is the whole-percent share the arc draws.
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

// donutArc is one slice's stroke-dasharray/-dashoffset on a circle of
// circumference circ, drawn from 12 o'clock (the circle is rotated -90deg).
type donutArc struct {
	Key, Dash, Offset string
}

// donutArcs lays the non-zero percents end to end around the circle: each arc
// draws len = circ*pct/100 then gaps the rest, shifted back by the preceding
// share; the lengths sum to circ.
func donutArcs(keys []string, pcts []int, circ float64) []donutArc {
	var arcs []donutArc
	cum := 0
	for i, p := range pcts {
		if p <= 0 {
			continue
		}
		length := circ * float64(p) / 100
		arcs = append(arcs, donutArc{
			Key:    keys[i],
			Dash:   fmtF(length) + " " + fmtF(circ-length),
			Offset: fmtF(-circ * float64(cum) / 100),
		})
		cum += p
	}
	return arcs
}

func fmtF(f float64) string {
	s := strconv.FormatFloat(f, 'f', 2, 64)
	if s == "-0.00" {
		return "0"
	}
	return s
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

type ctxPopRow struct{ Key, Label, Tokens, Pct string }
type ctxPopKV struct{ K, V string }

type ctxPopData struct {
	Aria, Title, ChartAria, Note, Unavailable string
	Summary                                   []ctxPopKV
	Available                                 bool
	Center, R                                 string
	Total                                     string
	Arcs                                      []donutArc
	Rows                                      []ctxPopRow
}

var ctxPopTmpl = template.Must(template.New("ctxbd").Parse(
	`<template class="ctx-bd-src" data-label="{{.Aria}}"><div class="cbd-head">{{.Title}}</div>` +
		`<div class="cbd-grid">{{range .Summary}}<span>{{.K}}</span><span>{{.V}}</span>{{end}}</div>` +
		`{{if .Available}}<div class="cbd-chart"><svg class="cbd-donut" viewBox="0 0 120 120" role="img" aria-label="{{.ChartAria}}">` +
		`<circle class="cbd-track" cx="{{.Center}}" cy="{{.Center}}" r="{{.R}}"/>` +
		`{{range .Arcs}}<circle class="cbd-arc cbd-k-{{.Key}}" data-k="{{.Key}}" cx="{{$.Center}}" cy="{{$.Center}}" r="{{$.R}}" stroke-dasharray="{{.Dash}}" stroke-dashoffset="{{.Offset}}" transform="rotate(-90 {{$.Center}} {{$.Center}})"/>{{end}}` +
		`<text class="cbd-total" x="{{.Center}}" y="{{.Center}}" text-anchor="middle" dominant-baseline="central">{{.Total}}</text></svg>` +
		`<ul class="cbd-legend">{{range .Rows}}<li class="cbd-row cbd-k-{{.Key}}" data-k="{{.Key}}"><i class="cbd-sw"></i><span class="cbd-lbl">{{.Label}}</span><span class="cbd-tok">{{.Tokens}}</span><span class="cbd-pct">{{.Pct}}</span></li>{{end}}</ul></div>` +
		`<p class="cbd-note">{{.Note}}</p>{{else}}<p class="cbd-note cbd-na">{{.Unavailable}}</p>{{end}}</template>`))

// ctxBreakdownHTML is the r-ctx popover source: empty when the bar carries no
// breakdown (hover cards, which never open it).
func ctxBreakdownHTML(lang string, bar *ContextBar) (template.HTML, error) {
	if bar == nil || bar.Breakdown == nil {
		return "", nil
	}
	v := bar.Breakdown
	d := ctxPopData{
		Aria:        wsi18n.T(lang, "band.ctx.bd.aria"),
		Title:       wsi18n.T(lang, "band.ctx.bd.title"),
		ChartAria:   wsi18n.T(lang, "band.ctx.bd.chart"),
		Note:        wsi18n.T(lang, "band.ctx.bd.note"),
		Unavailable: wsi18n.T(lang, "band.ctx.bd.unavailable"),
		Available:   v.Available,
		Center:      strconv.Itoa(donutCenter),
		R:           strconv.FormatFloat(donutR, 'f', -1, 64),
	}
	cur := wsi18n.T(lang, "band.ctx.tip.unknown")
	if bar.Known {
		cur = bar.TipCurrent
	}
	d.Summary = append(d.Summary, ctxPopKV{wsi18n.T(lang, "band.ctx.tip.current"), cur})
	for _, kv := range []ctxPopKV{
		{wsi18n.T(lang, "band.ctx.tip.soft"), bar.TipSoft},
		{wsi18n.T(lang, "band.ctx.tip.m1"), bar.TipM1},
		{wsi18n.T(lang, "band.ctx.tip.m2"), bar.TipM2},
		{wsi18n.T(lang, "band.ctx.tip.hard"), bar.TipHard},
		{wsi18n.T(lang, "band.ctx.tip.native"), bar.TipNative},
		{wsi18n.T(lang, "band.cache.title"), bar.Cache},
	} {
		if kv.V != "" {
			d.Summary = append(d.Summary, kv)
		}
	}
	if v.Available {
		keys := make([]string, len(v.Rows))
		pcts := make([]int, len(v.Rows))
		for i, r := range v.Rows {
			keys[i], pcts[i] = r.Key, r.Pct
			d.Rows = append(d.Rows, ctxPopRow{r.Key, ctxCategoryLabel(lang, r.Key), approxTokens(r.Tokens), pctText(r.Tokens, r.Pct)})
		}
		d.Arcs = donutArcs(keys, pcts, 2*math.Pi*donutR)
		d.Total = approxTokens(v.Total)
	}
	var sb strings.Builder
	if err := ctxPopTmpl.Execute(&sb, d); err != nil {
		return "", err
	}
	return template.HTML(sb.String()), nil
}

// pctText is a legend share: "24%", or "<1%" for a non-empty slice that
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
