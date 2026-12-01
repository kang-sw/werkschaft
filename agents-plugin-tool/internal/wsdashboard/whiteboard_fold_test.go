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

func TestWhiteboardFoldLiveRepliesAndSilentWake(t *testing.T) {
	for _, wake := range []bool{false, true} {
		t.Run(map[bool]string{false: "tools", true: "wake-mail"}[wake], func(t *testing.T) {
			ring := []wslive.RingRecord{
				ringRecord(1, wslive.RingEntry{Kind: wslive.RingReply, Text: "Previous final"}),
				ringRecord(2, wslive.RingEntry{Kind: wslive.RingTurn, Reason: "completed"}),
			}
			if wake {
				ring = append(ring, ringRecord(3, wslive.RingEntry{Kind: wslive.RingWake, Cause: "mail", Text: "background wake"}))
			} else {
				ring = append(ring, ringRecord(3, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 1}}))
			}
			render := func() regionSet {
				v := buildSessionView(pageInputs{
					Session: liveSession("self", "/proj", testNow),
					Snapshot: liveSnap(testNow, wslive.Lead{
						Activity: wslive.Activity{Phase: wslive.PhaseTool}, TurnStartedAt: testNow.UnixMilli(),
					}),
					Ring: ring, Now: testNow,
				})
				return mustRegions(t, v)
			}
			silent := render()
			entries, live := string(silent[regionEntries].HTML), string(silent[regionConvLive].HTML)
			if !strings.Contains(entries, `data-entry="`+ring[2].Name+`" data-turn-live-absorbed="1"`) {
				t.Fatalf("silent wake/tools must be absorbed:\n%s", entries)
			}
			if !strings.Contains(live, "d-turn-live") || strings.Contains(live, "streaming") || strings.Contains(live, "permwait") {
				t.Fatalf("silent live result must have only its tools/mail header:\n%s", live)
			}
			ring = append(ring,
				ringRecord(4, wslive.RingEntry{Kind: wslive.RingReply, Text: `Intermediate
<ws:split/>
More prose`}),
				ringRecord(5, dashboardEffect("mid-turn update")),
			)
			active := render()
			live = string(active[regionConvLive].HTML)
			if !strings.Contains(live, `data-replies="`+ring[3].Name+`"`) {
				t.Fatalf("live summary must name persisted intermediate replies only:\n%s", live)
			}
			if !strings.Contains(string(active[regionEntries].HTML), `class="reply-batch" data-entry="`+ring[3].Name+`"`) {
				t.Fatal("split reply must retain its atomic keyed batch outside the live region")
			}
			ring = append(ring,
				ringRecord(6, wslive.RingEntry{Kind: wslive.RingReply, Text: "Final answer"}),
				ringRecord(7, wslive.RingEntry{Kind: wslive.RingTurn, Done: 1, Reason: "completed"}),
			)
			closed := renderIdleHistory(t, ring, "en")
			entries = string(closed[regionEntries].HTML)
			if !strings.Contains(entries, `data-replies="`+ring[3].Name+` `+ring[5].Name+`"`) {
				t.Fatalf("completed owner must acquire both replies in stream order:\n%s", entries)
			}
			if strings.Contains(string(closed[regionConvLive].HTML), "d-turn-live") {
				t.Fatal("completed turn retained a live summary")
			}
		})
	}
}

func TestWhiteboardFoldCompletedReplyOrderingAroundBoardUpdates(t *testing.T) {
	for _, trailingReply := range []bool{false, true} {
		t.Run(map[bool]string{false: "board-is-tail", true: "reply-after-board"}[trailingReply], func(t *testing.T) {
			ring := []wslive.RingRecord{
				ringRecord(1, wslive.RingEntry{Kind: wslive.RingReply, Text: "Intermediate"}),
				ringRecord(2, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 1}}),
				ringRecord(3, dashboardEffect("board update")),
			}
			keys := ring[0].Name
			if trailingReply {
				ring = append(ring, ringRecord(4, wslive.RingEntry{Kind: wslive.RingReply, Text: "Final"}))
				keys += " " + ring[3].Name
			}
			ring = append(ring, ringRecord(5, wslive.RingEntry{Kind: wslive.RingTurn, Done: 1}))
			entries := string(renderIdleHistory(t, ring, "en")[regionEntries].HTML)
			if !strings.Contains(entries, `data-replies="`+keys+`"`) {
				t.Fatalf("completed summary reply ownership is incomplete:\n%s", entries)
			}
			if !strings.Contains(entries, "data-conv-turn-folded-count") {
				t.Fatal("missing client-populated count for actually folded replies")
			}
			first, board := strings.Index(entries, ">Intermediate<"), strings.Index(entries, `class="wbeffects wbupdate"`)
			if first < 0 || board <= first {
				t.Fatal("board update must remain after intermediate prose")
			}
			if trailingReply && strings.Index(entries, ">Final<") <= board {
				t.Fatal("final reply must remain after its board update")
			}
		})
	}
}

func TestWhiteboardFoldOwnReasoningClosingHostIdentity(t *testing.T) {
	ring := []wslive.RingRecord{
		ringRecord(1, wslive.RingEntry{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 1}}),
		ringRecord(2, wslive.RingEntry{Kind: wslive.RingReply, Text: "Final answer"}),
		ringRecord(3, wslive.RingEntry{
			Kind: wslive.RingTurn, Done: 1,
			SummaryHistory: &wslive.SummaryHistory{
				V: 1, Commit: strings.Repeat("b", 64),
				Requests: []wslive.SummaryAttempt{{
					Request: 1, Attempt: 1, Provider: "openai", API: "openai-responses", Model: "gpt-5", Status: wslive.SummaryComplete,
					Parts: []wslive.SummaryPart{{Output: 0, Part: 0, Status: wslive.SummaryComplete, Text: "Reasoned.", ObservedBytes: 9, RetainedBytes: 9}},
				}},
			},
		}),
	}
	entries := string(renderIdleHistory(t, ring, "en")[regionEntries].HTML)
	for _, want := range []string{
		`data-turn-key="` + ring[2].Name + `"`,
		`data-replies="` + ring[1].Name + `"`,
		`class="turn-with-summary" data-entry="` + ring[2].Name + `"`,
	} {
		if !strings.Contains(entries, want) {
			t.Fatalf("own reasoning closing row cannot be matched without %s:\n%s", want, entries)
		}
	}
	if strings.Index(entries, `class="turn-with-summary"`) <= strings.Index(entries, `>Final answer<`) {
		t.Fatal("own reasoning host must close after the final reply")
	}
}
