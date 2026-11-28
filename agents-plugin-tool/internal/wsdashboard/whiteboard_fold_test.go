package wsdashboard

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestWhiteboardFoldMetadataOnReplyAndPlainTurns(t *testing.T) {
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Do it"}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 1, DurationMs: 1_000, Batches: []wslive.ToolBatch{{Names: []string{"Read"}, Calls: 1, DurationMs: 1_000, CallArgs: []wslive.ToolCallArgs{{Name: "Read", ArgsPreview: "a.go", ID: "c1"}}}}}}),
		ringRecord(3, wslive.RingEntry{Kind: wslive.RingReply, Text: "Tool turn reply"}),
		ringRecord(4, wslive.RingEntry{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, Done: 1, DurationMs: 2_000, Reason: "completed"}),
		ringRecord(5, wslive.RingEntry{Kind: wslive.RingUser, Origin: wslive.OriginWhiteboard, Text: "Just talk"}),
		ringRecord(6, wslive.RingEntry{Kind: wslive.RingReply, Text: "Plain turn reply"}),
		ringRecord(7, wslive.RingEntry{Kind: wslive.RingTurn, Origin: wslive.OriginWhiteboard, DurationMs: 3_000, Reason: "completed"}),
	}
	entries := string(renderIdleHistory(t, ring, "en")[regionEntries].HTML)

	toolKey := "turn-" + ring[1].Name
	if !strings.Contains(entries, `data-key="`+toolKey+`"`) || !strings.Contains(entries, `data-replies="`+ring[2].Name+`"`) {
		t.Errorf("tool-turn summary must name its reply:\n%s", entries)
	}
	plainKey := "turn-plain-" + ring[5].Name
	for _, want := range []string{
		`class="turn-plain-host" data-entry="` + ring[6].Name + `"`,
		`data-key="` + plainKey + `"`,
		`data-conv-turn-plain="1" hidden data-replies="` + ring[5].Name + `"`,
		`data-conv-turn-folded hidden`,
		`Plain replies folded`,
	} {
		if !strings.Contains(entries, want) {
			t.Errorf("zero-tool turn missing %q:\n%s", want, entries)
		}
	}
	if got := strings.Count(entries, `data-conv-turn-plain="1"`); got != 1 {
		t.Errorf("exactly one plain summary expected, got %d", got)
	}
	// Replies keep their own markup: no wrapper, no turn attribute, so the
	// entry cache never re-renders them when a turn completes.
	for _, name := range []string{ring[2].Name, ring[5].Name} {
		if !strings.Contains(entries, `<div class="msg fromlead" data-entry="`+name+`"`) {
			t.Errorf("reply %s must render as a plain top-level row", name)
		}
	}
}

func TestWhiteboardToggleRendersOnlyOnACapableSession(t *testing.T) {
	render := func(capable, wbOnly bool) (string, string) {
		now := testNow
		lead := wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}
		v := buildSessionView(pageInputs{
			Session:           liveSession("self", "/proj", now),
			Snapshot:          liveSnap(now, lead),
			Now:               now,
			WhiteboardCapable: capable,
			WhiteboardOnly:    wbOnly,
		})
		v.Hosted = true
		regions := mustRegions(t, v)
		page, err := renderSessionPage(v, regions, false, "")
		if err != nil {
			t.Fatal(err)
		}
		return page, string(regions[regionConvLive].HTML)
	}
	off, convOff := render(true, false)
	if !strings.Contains(off, `id="wbonly" aria-pressed="false"`) || !strings.Contains(convOff, `data-wbonly="0"`) {
		t.Errorf("capable session default OFF must render aria-pressed=false and data-wbonly=0")
	}
	if strings.Contains(off, "wbonly-hint") {
		t.Errorf("capable session must not render #wbonly-hint")
	}
	on, convOn := render(true, true)
	if !strings.Contains(on, `id="wbonly" aria-pressed="true"`) || !strings.Contains(convOn, `data-wbonly="1"`) {
		t.Errorf("capable session ON must render aria-pressed=true and data-wbonly=1")
	}
	if incap, convIncap := render(false, true); strings.Contains(incap, `id="wbonly"`) || strings.Contains(convIncap, `data-wbonly`) {
		t.Errorf("a session with no ambient must not render the toggle or data-wbonly")
	}
}

func mustRegions(t *testing.T, v SessionView) regionSet {
	t.Helper()
	set, err := renderSessionRegions(v, newEntryCache())
	if err != nil {
		t.Fatal(err)
	}
	return set
}
