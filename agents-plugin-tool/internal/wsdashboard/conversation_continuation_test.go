package wsdashboard

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestConversationWhiteboardContinuation(t *testing.T) {
	card := func(topics ...string) ConvEntry {
		var effects []wswhiteboard.Effect
		for _, topic := range topics {
			effects = append(effects, wswhiteboard.Effect{Kind: "log", Topic: topic, EntryID: "e1", Field: "text", After: "body"})
		}
		return effectPresentation(t, effects...)
	}
	for _, tc := range []struct {
		name         string
		rows         []ConvEntry
		continuation []int
	}{
		{"same topic", []ConvEntry{card("a"), card("a")}, []int{1}},
		{"topic changes", []ConvEntry{card("a"), card("b"), card("a")}, nil},
		{"last to first only", []ConvEntry{card("a", "b"), card("b", "a"), card("b")}, []int{1}},
		{"hidden mail", []ConvEntry{card("a"), {MailWakeSuppressed: true}, card("a")}, []int{2}},
		{"usage only", []ConvEntry{card("a"), {RingEntry: wslive.RingEntry{Kind: wslive.RingTools}}, card("a")}, []int{2}},
		{"empty card", []ConvEntry{card("a"), {RingEntry: wslive.RingEntry{Kind: wslive.RingWhiteboardEffects}}, card("a")}, nil},
		{"unavailable card", []ConvEntry{card("a"), {RingEntry: wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Text: `{"v":99,"effects":[{"kind":"future","topic":"a","after":"unsupported"}]}`}}, card("a")}, nil},
		{"nameless log", []ConvEntry{card("a", ""), card("a")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			linkWhiteboardContinuations(tc.rows)
			want := map[int]bool{}
			for _, i := range tc.continuation {
				want[i] = true
			}
			for i, row := range tc.rows {
				if row.WhiteboardContinuation != want[i] {
					t.Fatalf("row %d continuation=%v want %v", i, row.WhiteboardContinuation, want[i])
				}
			}
			before := entryCacheKey(tc.rows[0])
			changed := tc.rows[0]
			changed.WhiteboardContinuation = !changed.WhiteboardContinuation
			if before == entryCacheKey(changed) {
				t.Fatal("leading seam missing from cache identity")
			}
			changed = tc.rows[0]
			changed.WhiteboardContinues = !changed.WhiteboardContinues
			if before == entryCacheKey(changed) {
				t.Fatal("trailing seam missing from cache identity")
			}
			// Reprojection cannot preserve stale presentation flags.
			for i := range tc.rows {
				tc.rows[i].WhiteboardContinuation = true
				tc.rows[i].WhiteboardContinues = true
			}
			linkWhiteboardContinuations(tc.rows)
			for i, row := range tc.rows {
				if row.WhiteboardContinuation != want[i] {
					t.Fatalf("stale seam on row %d", i)
				}
			}
		})
	}
	for _, kind := range []string{wslive.RingUser, wslive.RingReply, wslive.RingMail, wslive.RingTurn, wslive.RingTools} {
		rows := []ConvEntry{card("a"), {RingEntry: wslive.RingEntry{Kind: kind}}, card("a")}
		// A nonempty tool batch is a visible breaker.
		if kind == wslive.RingTools {
			rows[1].Tools = &wslive.ToolSummary{Calls: 1}
		}
		linkWhiteboardContinuations(rows)
		if rows[2].WhiteboardContinuation {
			t.Fatalf("%s must break continuation", kind)
		}
	}
	renamed := card("a") // Display label never participates in topic identity.
	effects := []wswhiteboard.Effect{{Kind: "topic", Topic: "a", Field: "label", After: "Renamed"}}
	renamed = effectPresentation(t, effects...)
	rows := []ConvEntry{card("a"), renamed}
	linkWhiteboardContinuations(rows)
	if !rows[1].WhiteboardContinuation {
		t.Fatal("label rename broke internal topic identity")
	}
}

func TestConversationWhiteboardContinuationMarkup(t *testing.T) {
	effect := wswhiteboard.Effect{Kind: "log", Topic: "a", EntryID: "e1", Field: "text", After: "body"}
	e := effectPresentation(t, effect).RingEntry
	cache := newEntryCache()
	one := []wslive.RingRecord{ringRecord(1, e)}
	presentationHTML(t, one, PageContent{}, cache)
	two := append(one, ringRecord(2, e))
	html := presentationHTML(t, two, PageContent{}, cache)
	if strings.Count(html, ` data-wb-cont="1"`) != 1 || strings.Count(html, ` data-wb-cont-next="1"`) != 1 {
		t.Fatalf("both sides of the seam must render: %s", html)
	}
	if strings.Count(html, `class="wbeffects wbupdate"`) != 2 || strings.Count(html, `class="wbupdate-head"`) != 2 {
		t.Fatal("original cards and hidden clock metadata must remain")
	}
	if !strings.Contains(html, `data-wb-init="1"`) {
		t.Fatal("initial local-date reveal barrier missing")
	}
	// A page consisting only of the former successor cannot inherit its seam.
	page := presentationHTML(t, two[1:], PageContent{}, cache)
	if strings.Contains(page, `data-wb-cont=`) || strings.Contains(page, `data-wb-cont-next=`) {
		t.Fatal("page edge invented continuation")
	}
	// An unavailable/unsupported card breaks continuation and preserves its fallback notice.
	broken := wslive.RingEntry{Kind: wslive.RingWhiteboardEffects, Text: `{"v":99,"effects":[{"kind":"future","topic":"a","after":"unsupported"}]}`}
	withBroken := presentationHTML(t, []wslive.RingRecord{ringRecord(1, e), ringRecord(2, broken), ringRecord(3, e)}, PageContent{}, cache)
	if strings.Contains(withBroken, `data-wb-cont=`) || strings.Contains(withBroken, `data-wb-cont-next=`) {
		t.Fatalf("unavailable card must break continuation: %s", withBroken)
	}
	if !strings.Contains(withBroken, "Details unavailable or unsupported") || !strings.Contains(withBroken, `class="wbeffect-note"`) || !strings.Contains(withBroken, `class="wbeffect-fallback"`) {
		t.Fatalf("unavailable fallback notice must remain intact: %s", withBroken)
	}
}
