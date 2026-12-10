package wsdashboard

import (
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// A session whose ring is pinned but not loaded yet (idle after a daemon
// restart) shows a populated breakdown on its first render: the breakdown is
// attached after the page reader's own ring read seeds the accumulator, with no
// prior ReadRing call here.
func TestSessionFirstRenderSeedsColdPinnedRingBreakdown(t *testing.T) {
	f := startPageFixture(t)
	ringDir := wslive.RingDir(SessionDir(f.dir, "boardsession"))
	if err := wslive.AppendRing(ringDir, []wslive.RingEntry{{Kind: wslive.RingUser, Text: strings.Repeat("x", 400)}}); err != nil {
		t.Fatal(err)
	}
	unpin := wslive.PinRing(ringDir) // lazy: nothing loaded yet
	defer func() { _ = unpin() }()
	tok := int64(1000)
	snap := liveSnap(time.Now(), wslive.Lead{})
	snap.Usage = &wslive.Usage{Context: &wslive.UsageContext{Tokens: &tok}}
	writeSnapshot(t, f.dir, "boardsession", snap)
	view, _, _, ok, err := f.d.pages().readSessionWith("boardsession", nil, true, true)
	if err != nil || !ok {
		t.Fatalf("read: ok=%v err=%v", ok, err)
	}
	bar := view.Band.Context
	if bar == nil || bar.Breakdown == nil || !bar.Breakdown.Available {
		t.Fatalf("first render of a cold pinned ring has no breakdown: %+v", bar)
	}
	if got := bar.Breakdown.Rows[4]; got.Key != "agent" || got.Tokens != 100 {
		t.Fatalf("agent row = %+v, want 100 tokens", got)
	}
}

func TestWholePercentsSumTo100(t *testing.T) {
	for _, shares := range [][]int64{
		{1, 1, 1},
		{333, 333, 334},
		{1, 0, 999999},
		{50, 30, 20},
		{7},
		{0, 0, 5, 0},
	} {
		sum := 0
		for _, p := range wholePercents(shares) {
			sum += p
		}
		if sum != 100 {
			t.Errorf("wholePercents(%v) sums to %d, want 100", shares, sum)
		}
	}
	for _, p := range wholePercents([]int64{0, 0}) {
		if p != 0 {
			t.Errorf("all-zero shares must stay zero, got %d", p)
		}
	}
	if got := wholePercents([]int64{1, 0, 99}); got[1] != 0 {
		t.Errorf("a zero share must never gain a percent: %v", got)
	}
}

func TestCtxBreakdownViewAvailability(t *testing.T) {
	if ctxBreakdownView(nil) != nil {
		t.Fatal("nil breakdown must give no view")
	}
	if v := ctxBreakdownView(&wslive.ContextBreakdown{}); v == nil || v.Available {
		t.Fatalf("no byte telemetry must be unavailable, not a 100%% base donut: %+v", v)
	}
	if v := ctxBreakdownView(&wslive.ContextBreakdown{HasData: true}); v == nil || v.Available {
		t.Fatalf("an empty total must be unavailable: %+v", v)
	}
	v := ctxBreakdownView(&wslive.ContextBreakdown{HasData: true, WS: 600, File: 300, Base: 100})
	if !v.Available || v.Total != 1000 {
		t.Fatalf("view = %+v", v)
	}
	var keys []string
	pct := 0
	for _, r := range v.Rows {
		keys = append(keys, r.Key)
		pct += r.Pct
	}
	if strings.Contains(strings.Join(keys, ","), "other") {
		t.Errorf("an empty other category must be omitted: %v", keys)
	}
	if strings.Join(keys, ",") != "base,ws,file,exec,agent,mailbox" {
		t.Errorf("row order = %v, want [base ws file exec agent mailbox] (gray base first)", keys)
	}
	if pct != 100 {
		t.Errorf("legend percents sum to %d", pct)
	}
	v = ctxBreakdownView(&wslive.ContextBreakdown{HasData: true, Other: 5, Base: 95})
	found := false
	for _, r := range v.Rows {
		found = found || r.Key == "other"
	}
	if !found {
		t.Errorf("non-empty other must be listed: %+v", v.Rows)
	}
}

func TestApproxTokensAndPctText(t *testing.T) {
	for in, want := range map[int64]string{0: "~0", 842: "~842", 12_345: "~12.3K", 1_200_000: "~1.2M", -5: "~0"} {
		if got := approxTokens(in); got != want {
			t.Errorf("approxTokens(%d) = %q, want %q", in, got, want)
		}
	}
	if pctText(3, 0) != "<1%" || pctText(0, 0) != "0%" || pctText(900, 24) != "24%" {
		t.Error("pctText mismatch")
	}
}

func TestWithCtxBreakdownCopyOnWrite(t *testing.T) {
	if withCtxBreakdown(nil, t.TempDir(), 0) != nil {
		t.Fatal("nil snapshot passes through")
	}
	bare := &wslive.Snapshot{}
	if withCtxBreakdown(bare, t.TempDir(), 0) != bare {
		t.Fatal("a snapshot without context usage passes through")
	}
	tok := int64(1000)
	orig := &wslive.Snapshot{Usage: &wslive.Usage{Context: &wslive.UsageContext{Tokens: &tok}}}
	got := withCtxBreakdown(orig, t.TempDir(), 0)
	if got == orig || got.Usage == orig.Usage || got.Usage.Context == orig.Usage.Context {
		t.Fatal("the shared snapshot must be copied, not mutated")
	}
	if orig.Usage.Context.Breakdown != nil {
		t.Fatal("the original snapshot was mutated")
	}
	if b := got.Usage.Context.Breakdown; b == nil || b.HasData {
		t.Fatalf("an untracked ring attaches an empty breakdown: %+v", b)
	}
}

func TestWithCtxBreakdownCompactionCapOrder(t *testing.T) {
	// ws_prompt is capped first, then compaction, then base takes the rest;
	// ring-attributed categories (ws) stay outside the remainder.
	for _, tc := range []struct {
		name                     string
		total, ws, comp          int64
		promptBytes              int
		prompt, compaction, base int64
	}{
		{"all fit", 1000, 0, 200, 400, 100, 200, 700},
		{"prompt eats most", 1000, 0, 500, 3600, 900, 100, 0},
		{"prompt eats all", 1000, 0, 500, 8000, 1000, 0, 0},
		{"compaction capped to rem", 1000, 0, 5000, 0, 0, 1000, 0},
		{"ring categories shrink rem", 1000, 900, 500, 400, 100, 0, 0},
		{"ring exceeds total", 1000, 1500, 500, 400, 0, 0, 0},
		{"no carryover", 1000, 0, 0, 400, 100, 0, 900},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &wslive.ContextBreakdown{WS: tc.ws, Compaction: tc.comp}
			total := tc.total
			clampCtxBreakdown(b, &total, tc.promptBytes)
			if b.WSPrompt != tc.prompt || b.Compaction != tc.compaction || b.Base != tc.base {
				t.Fatalf("got prompt=%d compaction=%d base=%d, want %d/%d/%d", b.WSPrompt, b.Compaction, b.Base, tc.prompt, tc.compaction, tc.base)
			}
		})
	}
	// Unknown tokens keep the reported carryover untouched.
	b := &wslive.ContextBreakdown{Compaction: 70}
	clampCtxBreakdown(b, nil, 400)
	if b.Compaction != 70 || b.Base != 0 || !b.HasData {
		t.Fatalf("unknown total: %+v", b)
	}
}

func TestCtxBreakdownCompactionSliceRendering(t *testing.T) {
	only := &wslive.ContextBreakdown{Compaction: 3000, Base: 1000}
	only.HasData = true
	v := ctxBreakdownView(only)
	if !v.Available || len(v.Rows) < 2 || v.Rows[0].Key != "compaction" || v.Rows[1].Key != "base" {
		t.Fatalf("compaction must lead base: %+v", v)
	}
	out, _ := bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{Tokens: i64p(100), Window: 1000,
		Breakdown: &wslive.ContextBreakdown{HasData: true, WSPrompt: 10, Compaction: 20, Base: 30, WS: 40}}}, nil)
	if !strings.Contains(out, `data-k="compaction"`) || !strings.Contains(out, `data-label="Compaction"`) {
		t.Errorf("compaction segment missing:\n%s", out)
	}
	if a, c, b := strings.Index(out, `sb-segment cbd-k-ws_prompt`), strings.Index(out, `sb-segment cbd-k-compaction`), strings.Index(out, `sb-segment cbd-k-base`); !(a >= 0 && a < c && c < b) {
		t.Errorf("segment order ws_prompt<compaction<base violated: %d %d %d", a, c, b)
	}
	zero, _ := bandRegions(t, &wslive.Usage{Context: &wslive.UsageContext{Tokens: i64p(70), Window: 1000,
		Breakdown: &wslive.ContextBreakdown{HasData: true, WS: 40, Base: 30}}}, nil)
	if strings.Contains(zero, "compaction") {
		t.Errorf("zero compaction must not render a segment:\n%s", zero)
	}
	// HasData flips on from carryover alone, with unknown or known totals.
	for _, tk := range []*int64{i64p(1000), nil} {
		b := &wslive.ContextBreakdown{Compaction: 50}
		clampCtxBreakdown(b, tk, 0)
		if !b.HasData {
			t.Errorf("tokens=%v: HasData must be true with only compaction", tk)
		}
	}
}

func TestWithCtxBreakdownPromptSurvivesCompaction(t *testing.T) {
	dir := t.TempDir()
	unpin := wslive.PinRing(dir)
	defer func() { _ = unpin() }()
	if _, err := wslive.ReadRing(dir); err != nil {
		t.Fatal(err)
	}
	total := int64(1000)
	snap := &wslive.Snapshot{Usage: &wslive.Usage{Context: &wslive.UsageContext{Tokens: &total}}}
	if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingReply, Text: strings.Repeat("x", 400)}}); err != nil {
		t.Fatal(err)
	}
	for _, compact := range []bool{false, true} {
		if compact {
			if err := wslive.AppendRing(dir, []wslive.RingEntry{{Kind: wslive.RingCompact}}); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct {
			bytes        int
			prompt, base int64
		}{{0, 0, 1000}, {400, 100, 900}, {8000, 1000, 0}} {
			before := wsstate.FileIOCounters()["file_io_total"]
			b := withCtxBreakdown(snap, dir, tc.bytes).Usage.Context.Breakdown
			if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
				t.Fatalf("render added %d file operations", delta)
			}
			if !compact {
				tc.base = max(tc.base-100, 0)
				tc.prompt = min(tc.prompt, 900)
			}
			if compact && b.Agent != 0 {
				t.Fatalf("ring categories survived compaction: %+v", b)
			}
			if b.WSPrompt != tc.prompt || b.Base != tc.base {
				t.Fatalf("compact=%v bytes=%d: %+v", compact, tc.bytes, b)
			}
			v := ctxBreakdownView(b)
			if tc.bytes == 0 {
				continue
			}
			if !v.Available || v.Rows[0].Key != "ws_prompt" || v.Rows[1].Key != "base" {
				t.Fatalf("order: %+v", v)
			}
		}
	}
	// Launch metadata alone works without any instruction or ring files.
	if b := withCtxBreakdown(snap, "", 400).Usage.Context.Breakdown; b.WSPrompt != 100 {
		t.Fatalf("resident render: %+v", b)
	}
	if v := ctxBreakdownView(&wslive.ContextBreakdown{HasData: true, Base: 100}); v.Rows[0].Key != "base" {
		t.Fatalf("zero prompt visible: %+v", v)
	}
}
