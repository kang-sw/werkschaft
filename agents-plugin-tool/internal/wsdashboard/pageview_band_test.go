package wsdashboard

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func i64p(v int64) *int64     { return &v }
func f64p(v float64) *float64 { return &v }

// bandRegions renders the band's two regions for a snapshot carrying usage
// and repo.
func bandRegions(t *testing.T, usage *wslive.Usage, repo *wslive.Repo) (ctx, sline string) {
	t.Helper()
	now := testNow
	snap := liveSnap(now, wslive.Lead{})
	snap.Usage, snap.Repo = usage, repo
	set, err := renderSessionRegions(buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Snapshot: snap, Now: now}), nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(set[regionCtx].HTML), string(set[regionSLine].HTML)
}

func contains(t *testing.T, what, html string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(html, want) {
			t.Errorf("%s lacks %q:\n%s", what, want, html)
		}
	}
}

func lacks(t *testing.T, what, html string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(html, u) {
			t.Errorf("%s has %q:\n%s", what, u, html)
		}
	}
}

func mustAsset(t *testing.T, name string) string {
	t.Helper()
	raw, err := dashboardTestAsset(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestBandContextStates pins the redesigned context bar across native fallback
// and ws-compaction-scaled threshold states (normal, soft info, 1/3 bell,
// 2/3 bell-ring, overflow crit zap, hard==native, and unknown "?").
func TestBandContextStates(t *testing.T) {
	comp := &wslive.UsageCompaction{
		Soft:            110_000,
		Hard:            180_000,
		Milestones:      []int64{133_333, 156_667},
		AdvisoryEnabled: true,
	}

	// Normal (28%, no floating icon, soft marker present, native parenthetical shown).
	ctx, _ := bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(51_293), Window: 1_000_000, CacheHit: f64p(92.4), Compaction: comp,
	}}, nil)
	contains(t, "normal compaction", ctx,
		`class="sb-ctx"`, `<span class="sb-pct">28%</span>`, `width: 28.5%`, `aria-valuenow="28"`,
		"51,293 / 180K", `<span class="sb-native"> (1.0M)</span>`,
		`<u class="m-soft" style="left: 61.1%">`, `CH 92%`,
		`data-reply-id="`, `data-pct="28%"`, `data-used="51293"`, `data-track="180000"`, `data-soft="110000"`, `data-hard="180000"`, `data-window="1000000"`, `data-fill="28.5"`, `data-tokens="51,293 / 180K"`,
		`<span class="sb-th soft" style="left: calc(61.1% + 7px)">Soft <b>110K</b></span>`,
		`<span class="sb-th hard">Hard <b>180K</b> · window 1.0M</span>`,
		`<u class="m-hard"></u><span class="sb-ro"></span>`, `aria-describedby="sb-open-hint"`, `<div class="sb-reveal" aria-hidden="true">`)
	lacks(t, "normal compaction", ctx, "m-tick", "sb-float", "sb-flag", "t80", "t95", "warn", "d-hot", "crit", "ctx-tip", "Nudge", "ctx-bd-src")

	// Soft crossed (info icon over Soft).
	ctx, _ = bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(118_800), Window: 1_000_000, Compaction: comp,
	}}, nil)
	contains(t, "soft crossed", ctx, `class="sb-ctx warn"`, `<span class="sb-pct">66%</span>`, `#l-info`, `left:61.1%`)
	lacks(t, "soft crossed", ctx, "#l-bell", "#l-zap", "sb-cache")

	// Nudge 1/3 crossed (bell icon over 1/3 tick).
	ctx, _ = bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(140_400), Window: 1_000_000, Compaction: comp,
	}}, nil)
	contains(t, "m1 crossed", ctx, `class="sb-ctx warn"`, `<span class="sb-pct">78%</span>`, `#l-bell"`, `left:74.1%`)
	lacks(t, "m1 crossed", ctx, "#l-info", "#l-bell-ring", "#l-zap")

	// Nudge 2/3 crossed (bell-ring icon over 2/3 tick, hot tone).
	ctx, _ = bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(163_800), Window: 1_000_000, Compaction: comp,
	}}, nil)
	contains(t, "m2 crossed", ctx, `class="sb-ctx d-hot"`, `<span class="sb-pct">91%</span>`, `#l-bell-ring`, `left:87.0%`)

	// Overflow >= hard (unclamped %, 100% clamped fill, zap right-aligned).
	ctx, _ = bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(189_000), Window: 1_000_000, Compaction: comp,
	}}, nil)
	contains(t, "overflow", ctx, `class="sb-ctx crit"`, `<span class="sb-pct">105%</span>`, `width: 100.0%`, `class="sb-float at-hard"`, `#l-zap`)

	// Hard == Native omits parenthetical.
	sameComp := &wslive.UsageCompaction{Soft: 120_000, Hard: 200_000, Milestones: []int64{146_667, 173_333}, AdvisoryEnabled: true}
	ctx, _ = bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(90_000), Window: 200_000, Compaction: sameComp,
	}}, nil)
	contains(t, "hard==native", ctx, `<span class="sb-pct">45%</span>`, "90,000 / 200K")
	lacks(t, "hard==native", ctx, "sb-native")

	// Unknown context retains the soft marker when Compaction is present and shows no floating icon.
	ctx, _ = bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: nil, Window: 1_000_000, Compaction: comp,
	}}, nil)
	contains(t, "unknown compaction", ctx, `class="sb-ctx d-unknown"`, `<span class="sb-pct">?</span>`, `width: 0.0%`, "? / 180K", `<span class="sb-native"> (1.0M)</span>`, `m-soft`)
	lacks(t, "unknown compaction", ctx, "aria-valuenow", "sb-float")

	// Non-hosted / native fallback (Compaction == nil) shows no compaction ticks and no floating icon.
	ctx, _ = bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{
		Tokens: i64p(1_920_000), Window: 2_000_000, Percent: f64p(96),
	}}, nil)
	contains(t, "native fallback", ctx, `class="sb-ctx crit"`, `<span class="sb-pct">96%</span>`, "1,920,000 / 2.0M")
	lacks(t, "native fallback", ctx, "m-soft", "m-tick", "sb-float", "sb-native", "sb-flag")

	ctx, sline := bandRegions(t, nil, nil)
	if ctx != "" || sline != "" {
		t.Errorf("a band with no figures rendered:\nctx %q\nsline %q", ctx, sline)
	}
}

// TestSLineRetiresFolderLimitsAndCost pins that r-sline emits no folder,
// usage limit, or cost chips in the composer footer.
func TestSLineRetiresFolderLimitsAndCost(t *testing.T) {
	five := time.Date(2026, 11, 7, 18, 0, 0, 0, time.UTC).UnixMilli()
	week := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC).UnixMilli()
	snap := liveSnap(testNow, wslive.Lead{})
	snap.Repo = &wslive.Repo{Folder: "devenv", Branch: "develop"}
	snap.Usage = &wslive.Usage{
		Limits: []wslive.UsageLimit{{Kind: wslive.LimitFiveHour, Percent: 97, ResetsAt: five}, {Kind: wslive.LimitSevenDay, Percent: 81.4, ResetsAt: week}},
		Cost:   &wslive.UsageCost{USD: 1.84, Estimate: true},
	}
	_, sline := bandRegions(t, snap.Usage, snap.Repo)
	if sline != "" {
		t.Fatalf("r-sline should be empty, got %q", sline)
	}
}

// TestBandRegionsSitAroundTheMessageBox pins the placement of ctx above and
// sline below the message box on the live page, and the 2-control composer
// footer strip visibility across hosted lead, non-local, child, and external.
func TestBandRegionsSitAroundTheMessageBox(t *testing.T) {
	now := testNow
	snap := liveSnap(now, wslive.Lead{})
	snap.Usage = &wslive.Usage{Context: &wslive.UsageContext{Tokens: i64p(1), Window: 10}}

	render := func(hosted, isChild, canEdit bool, model, effort string) string {
		sess := liveSession("self", "/p", now)
		sess.Registration.Hosted = hosted
		view := buildSessionView(pageInputs{Session: sess, Snapshot: snap, Now: now, IsChild: isChild, Model: model, Effort: effort})
		view.CanEditSettings = canEdit
		regions, err := renderSessionRegions(view, nil)
		if err != nil {
			t.Fatal(err)
		}
		page, err := renderSessionPage(view, regions, false, "")
		if err != nil {
			t.Fatal(err)
		}
		return page
	}

	// Check only the rendered DOM markup: the inline <style> and <script> bundles
	// (in the head and trailing the body) are removed, since they carry
	// `[data-region="ctx"]` selectors and i18n strings of their own.
	inlineBundles := []*regexp.Regexp{regexp.MustCompile(`(?s)<script\b[^>]*>.*?</script>`), regexp.MustCompile(`(?s)<style\b[^>]*>.*?</style>`)}
	domOnly := func(page string) string {
		for _, re := range inlineBundles {
			page = re.ReplaceAllString(page, "")
		}
		return page
	}

	// External session omits #composer-harness while keeping ctx/sline anchors.
	extPage := render(false, false, false, "", "")
	extBody := domOnly(extPage)
	composer, ctx, text, sline := strings.Index(extBody, `id="composer"`), strings.Index(extBody, `data-region="ctx"`), strings.Index(extBody, `id="ctext"`), strings.Index(extBody, `data-region="sline"`)
	if composer < 0 || !(composer < ctx && ctx < text && text < sline) {
		t.Fatalf("band regions out of place: composer %d ctx %d textarea %d sline %d", composer, ctx, text, sline)
	}
	lacks(t, "external session", domOnly(extPage), `id="composer-harness"`, `data-pop="perm"`, `#l-shield`)

	// Hosted local lead shows the shared Harness / Model / Effort trigger (no Permission).
	leadDOM := domOnly(render(true, false, true, "opus-4.6", "high"))
	contains(t, "hosted local lead", leadDOM, `id="composer-harness"`, `aria-haspopup="dialog"`, `opus-4.6`, `high`, `harness-value`, `hud-emblem`, `#l-chevron-down`)
	lacks(t, "hosted local lead", leadDOM, `data-pop="perm"`, `#l-lock`, `#l-shield`)

	// Non-local hosted lead disables triggers with host-machine tooltip (no lock icon).
	remoteDOM := domOnly(render(true, false, false, "opus-4.6", "high"))
	contains(t, "non-local hosted lead", remoteDOM, `id="composer-harness"`, `Controls are available on the host machine`, `disabled`)
	lacks(t, "non-local hosted lead", remoteDOM, `#l-lock`, `fixed at spawn`)

	// Child session (both worker and card-bound) renders locked read-only with lock icon.
	for _, hosted := range []bool{false, true} {
		childDOM := domOnly(render(hosted, true, false, "sonnet", "medium"))
		contains(t, "child session", childDOM, `id="composer-harness"`, `data-child="1"`, `#l-lock`, `fixed at spawn`, `sonnet`, `medium`, `disabled`)
		lacks(t, "child session", childDOM, `#l-chevron-down`, `Controls are available on the host machine`)
	}

	board := buildSessionView(pageInputs{Session: liveSession("self", "/p", now), Now: now})
	if regions, err := renderSessionRegions(board, nil); err != nil {
		t.Fatal(err)
	} else if _, ok := regions[regionCtx]; ok {
		t.Error("board page rendered a context bar")
	} else if _, ok := regions[regionSLine]; ok {
		t.Error("board page rendered a status line")
	}
}

func TestBandContextStatesSegments(t *testing.T) {
	for _, b := range []*wslive.ContextBreakdown{nil, {}, {HasData: true, WSPrompt: 8, Compaction: 9, WS: 1, File: 2, Exec: 3, Agent: 4, Mailbox: 5, Other: 6, Base: 7}, {HasData: true, Compaction: 4, WS: 1, Base: 3}, {HasData: true, WS: 1, Base: 3}} {
		html, _ := bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{Tokens: i64p(50), Window: 100, Breakdown: b}}, nil)
		contains(t, "fill width", html, `class="fill" style="width: 50.0%"`)
		if b == nil || !b.HasData {
			lacks(t, "fallback", html, "sb-segment")
			continue
		}
		v := ctxBreakdownView(b)
		count := 0
		for _, r := range v.Rows {
			if r.Tokens == 0 {
				continue
			}
			count++
			contains(t, "weighted segment", html, `class="sb-segment cbd-k-`+r.Key+`" style="flex: `+strconv.FormatInt(r.Tokens, 10)+` 0 0%"`)
		}
		if got := strings.Count(html, `class="sb-segment `); got != count {
			t.Fatalf("segments = %d, want %d", got, count)
		}
		var order []string
		for rest := html; ; {
			_, after, ok := strings.Cut(rest, `class="sb-segment cbd-k-`)
			if !ok {
				break
			}
			key, tail, ok := strings.Cut(after, `"`)
			if !ok {
				break
			}
			order = append(order, key)
			rest = tail
		}
		wantFirst := "base"
		if b.WSPrompt > 0 {
			wantFirst = "ws_prompt"
		} else if b.Compaction > 0 {
			wantFirst = "compaction"
		}
		if len(order) > 0 && order[0] != wantFirst {
			t.Fatalf("first segment = %q (order %v), want prompt before base", order[0], order)
		}
	}
}
