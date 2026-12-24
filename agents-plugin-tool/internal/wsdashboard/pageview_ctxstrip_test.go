package wsdashboard

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// ctxRegionWith renders r-ctx after edit adjusts the projected bar (the
// self-only telemetry is attached by the hot cache, not the snapshot).
func ctxRegionWith(t *testing.T, usage *wslive.Usage, edit func(v *SessionView)) (string, *SessionView) {
	t.Helper()
	snap := liveSnap(testNow, wslive.Lead{})
	snap.Usage = usage
	v := buildSessionView(pageInputs{Session: liveSession("self", "/p", testNow), Snapshot: snap, Now: testNow})
	if edit != nil {
		edit(&v)
	}
	set, err := renderSessionRegions(v, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(set[regionCtx].HTML), &v
}

func TestCtxStripAbsentPlaceholders(t *testing.T) {
	var nilBar *ContextBar
	for _, s := range []CtxStrip{nilBar.Strip(), (&ContextBar{}).Strip()} {
		for _, h := range []CtxStripHalf{s.Cum, s.Rolling5h} {
			if h.Known || h.Priced || h.Unpriced || h.Coverage != "" || len(h.Comp) != 0 {
				t.Errorf("absent half carries state: %+v", h)
			}
			for _, f := range []string{h.USD, h.In, h.Out, h.CacheRead, h.CacheWrite, h.Total, h.Hit, h.Turns} {
				if f != ctxStripAbsent {
					t.Errorf("absent figure %q, want %q", f, ctxStripAbsent)
				}
			}
		}
		if len(s.Spark) != ctxSparkBars || !s.Spark[len(s.Spark)-1].Now {
			t.Fatalf("placeholder sparkline: %+v", s.Spark)
		}
		for _, b := range s.Spark {
			if b.Height != "2.0" {
				t.Errorf("placeholder bar height %q", b.Height)
			}
		}
	}

	html, _ := ctxRegionWith(t, &wslive.Usage{Context: &wslive.UsageContext{Tokens: i64p(50), Window: 100}}, nil)
	contains(t, "absent strip", html,
		`<div class="sb-half cum" data-absent="1">`, `<div class="sb-half r5h" data-absent="1">`,
		`<span class="sb-usd na">—</span>`, `This session only`, `This session · total`, `This session · last 5h`,
		`In <b>—</b>`, `Hit <b class="ok">—</b>`, `Turns <b>—</b>`, `Click → session telemetry ↗`)
	if n := strings.Count(html, `style="height: 2.0px"`); n != ctxSparkBars {
		t.Errorf("placeholder bars = %d, want %d", n, ctxSparkBars)
	}
	lacks(t, "absent strip", html, "$0.00", `class="c-in"`, "priced")
}

func TestCtxStripFigures(t *testing.T) {
	cum := &tokenMatrixTotals{PricedUSD: 4.8213, PricedTokens: 875, UnpricedTokens: 125, Input: 12_000, Output: 3_400, CacheRead: 1_820_000, CacheWrite: 64_000, Turns: 42}
	h := ctxStripHalf(cum)
	if !h.Known || !h.Priced || h.Unpriced || h.USD != "$4.82" || h.Coverage != "87.5%" {
		t.Fatalf("priced half: %+v", h)
	}
	if h.In != "12K" || h.Out != "3.4K" || h.CacheRead != "1.82M" || h.CacheWrite != "64K" || h.Total != "1.90M" || h.Turns != "42" || h.Hit != "96%" {
		t.Errorf("figures: %+v", h)
	}
	if len(h.Comp) != 4 || h.Comp[0].Key != "in" || h.Comp[3].Key != "cw" {
		t.Errorf("composition: %+v", h.Comp)
	}
	if u := ctxStripHalf(&tokenMatrixTotals{UnpricedTokens: 900, Input: 900}); u.Priced || !u.Unpriced || u.USD != ctxStripAbsent || u.Coverage != "" {
		t.Errorf("unpriced half must never fabricate a cost: %+v", u)
	}
	if tiny := ctxStripHalf(&tokenMatrixTotals{PricedUSD: 0.001, PricedTokens: 10, Input: 10}); tiny.USD != "<$0.01" || tiny.Coverage != "" {
		t.Errorf("sub-cent cost: %+v", tiny)
	}
	if got := ctxSpark([]int64{0, 5, 10}); got[0].Height != "2.0" || got[1].Height != "10.0" || got[2].Height != "20.0" || !got[2].Now || got[1].Now {
		t.Errorf("spark scaling: %+v", got)
	}

	html, _ := ctxRegionWith(t, &wslive.Usage{Context: &wslive.UsageContext{Tokens: i64p(50), Window: 100}}, func(v *SessionView) {
		v.Band.Context.SelfCumulative = cum
		v.Band.Context.SelfRolling5h = &tokenMatrixTotals{UnpricedTokens: 300, Input: 300, Turns: 3}
		v.Band.Context.SelfRolling5hBins = []int64{0, 100, 50}
	})
	contains(t, "strip", html,
		`<div class="sb-half cum">`, `<span class="sb-usd">$4.82</span>`, `This session only · 87.5% priced`,
		`Cache R <b>1.82M</b>`, `class="c-in" style="width: `, `class="c-cw" style="width: `,
		`<div class="sb-half r5h">`, `<span class="sb-usd na">—</span>`, `This session only · unpriced`, `Total <b>300</b>`, `Turns <b>3</b>`,
		`<i class="sb-now" style="height: 10.0px"></i>`)
	lacks(t, "strip", html, `data-absent`, "$0.00")
}

func TestCtxRegionSpineAndSegments(t *testing.T) {
	html, v := ctxRegionWith(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(10_000), Window: 100_000,
		Breakdown: &wslive.ContextBreakdown{HasData: true, WS: 6000, File: 3000, Base: 1000},
	}}, nil)
	if v.ReplyID == "" {
		t.Fatal("fixture session has no reply id")
	}
	contains(t, "spine", html,
		`<div class="sb sb-top" data-reply-id="`+v.ReplyID+`"`, `data-fill="10.0"`, `data-pct="10%"`,
		`data-l-free="Free"`, `data-l-to-soft="To soft"`,
		`tabindex="0" role="meter"`, `<span id="sb-open-hint" hidden>Click to open session telemetry</span>`,
		`<span class="sb-segment cbd-k-ws" style="flex: 6000 0 0%" data-k="ws" data-tokens="6000" data-label="ws tools" data-pct="60%" data-tok="~6.0K"><span class="sb-sl"></span></span>`,
		`data-k="file" data-tokens="3000" data-label="Files" data-pct="30%" data-tok="~3.0K"`,
		`<div class="sb-lane top"></div><div class="sb-lane bot"></div><i class="sb-lens"></i>`)

	bare, _ := ctxRegionWith(t, &wslive.Usage{Context: &wslive.UsageContext{Tokens: i64p(10_000), Window: 100_000}}, nil)
	contains(t, "no breakdown", bare, `<i class="fill" style="width: 10.0%"></i>`, `data-hard="0"`, `<span class="sb-th hard">window 100K</span>`)
	lacks(t, "no breakdown", bare, "sb-segment", "sb-th soft")
}

// TestContextBarRetiresTip pins decision 2698: the hover tooltip and the click
// popover are gone; the reveal replaces both.
func TestContextBarRetiresTip(t *testing.T) {
	typ := reflect.TypeOf(ContextBar{})
	for i := 0; i < typ.NumField(); i++ {
		if name := typ.Field(i).Name; strings.HasPrefix(name, "Tip") {
			t.Errorf("ContextBar still has %s", name)
		}
	}
	html, _ := bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(140_400), Window: 180_000,
		Breakdown: &wslive.ContextBreakdown{HasData: true, WS: 52_000, Base: 88_400},
	}}, nil)
	lacks(t, "retired tooltip", html, "ctx-tip", "ctx-bd-src", "cbd-donut", "<template")
	for _, name := range []string{"dashboard-conv-trace.css", "dashboard-conv-trace-grid.css", "dashboard-compact-composer.css", "dashboard-context-bar.css"} {
		if src := mustAsset(t, name); strings.Contains(src, "ctx-tip") || strings.Contains(src, ".ctx-bd") {
			t.Errorf("%s still styles the retired tooltip or popover", name)
		}
	}
	if _, err := dashboardTestAsset("dashboard-ctx-breakdown.js"); err == nil {
		t.Error("dashboard-ctx-breakdown.js must be retired")
	}
}
