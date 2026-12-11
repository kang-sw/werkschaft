package wsdashboard

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func pairedReply(id, body, forPanel, forEntry string) wswhiteboard.Effect {
	e := replyEffect(id, body, "")
	e.ForPanel, e.ForEntry = forPanel, forEntry
	return e
}

func pairPanel(entry, panel, recap, payload string) []wswhiteboard.Effect {
	out := []wswhiteboard.Effect{{Kind: "panel", Topic: "plan", EntryID: entry, PanelID: panel, Field: "recap", After: recap}}
	if payload != "" {
		out = append(out, wswhiteboard.Effect{Kind: "panel", Topic: "plan", EntryID: entry, PanelID: panel, Field: "payload", After: payload})
	}
	return out
}

func rowShape(card conversationEffectCard) string {
	var kinds []string
	for _, row := range card.Topics[0].Rows {
		kinds = append(kinds, row.Kind+":"+row.Target)
	}
	return strings.Join(kinds, " ")
}

func TestConversationReplyPairMergesInBothOrders(t *testing.T) {
	panel := pairPanel("e2", "p1", "panel recap", "preview body text")
	log := wswhiteboard.Effect{Kind: "log", Topic: "plan", EntryID: "e1", Field: "text", After: "log one"}
	tail := wswhiteboard.Effect{Kind: "log", Topic: "plan", EntryID: "e9", Field: "text", After: "log two"}
	reply := pairedReply("e3", "answer-marker", "p1", "e2")
	for name, effects := range map[string][]wswhiteboard.Effect{
		"reply after panel":  append(append([]wswhiteboard.Effect{log}, panel...), reply, tail),
		"reply before panel": append(append([]wswhiteboard.Effect{log, reply}, panel...), tail),
	} {
		t.Run(name, func(t *testing.T) {
			card := effectPresentation(t, effects...).WhiteboardCard()
			if got, want := rowShape(card), "log:e1 panel:p1 log:e9"; got != want {
				t.Fatalf("merged card must sit at the panel row and the reply leave Rows: got %q want %q", got, want)
			}
			row := card.Topics[0].Rows[1]
			if row.Pair == nil || row.Pair.Target != "e3" || !row.Pair.Paired || row.Pair.ReChip() != "" {
				t.Fatalf("bad pair: %+v", row.Pair)
			}
			html := effectHTML(t, effects...)
			if n := strings.Count(html, `class="wbupdate-pair"`); n != 1 {
				t.Fatalf("expected one pair card, got %d: %s", n, html)
			}
			if n := len(replyBlocks(html)); n != 1 {
				t.Fatalf("the paired reply must render once, inside the card: got %d: %s", n, html)
			}
			bar := strings.Index(html, `<button type="button" class="wbupdate-row wbupdate-panel wbupdate-pair-bar" aria-expanded="true">`)
			band := strings.Index(html, `<div class="wbupdate-pair-band">`)
			body := strings.Index(html, `<div class="wbupdate-pair-body">`)
			if bar < 0 || band <= bar || body <= band {
				t.Fatalf("want bar, band, body in order (%d %d %d): %s", bar, band, body, html)
			}
			card0 := html[strings.Index(html, `<div class="wbupdate-pair"`):]
			card0 = card0[:strings.Index(card0, `<div class="wbupdate-pair-body">`)]
			for _, want := range []string{` data-open`, `data-wb-element="p1"`, "answer-marker", "panel recap", `#p1</span>`, `class="wbupdate-reply-jump" href="#e3"`} {
				if !strings.Contains(html, want) {
					t.Errorf("pair card missing %q: %s", want, html)
				}
			}
			if strings.Contains(card0, "wbupdate-rechip") {
				t.Errorf("the pair card is the pairing; its reply carries no chip: %s", card0)
			}
			if !strings.Contains(html, "preview body text") {
				t.Errorf("preview missing: %s", html)
			}
			// log one precedes the card, log two follows it.
			if a, b, c := strings.Index(html, ">log one<"), strings.Index(html, `class="wbupdate-pair"`), strings.Index(html, ">log two<"); !(a < b && b < c) {
				t.Errorf("card out of committed place (%d %d %d)", a, b, c)
			}
		})
	}
}

func TestConversationReplyPairSecondReplyStaysStandaloneWithChip(t *testing.T) {
	effects := append(pairPanel("e2", "p1", "recap", "body"),
		pairedReply("e3", "first-reply", "p1", "e2"),
		pairedReply("e4", "second-reply", "p1", "e2"))
	card := effectPresentation(t, effects...).WhiteboardCard()
	if got, want := rowShape(card), "panel:p1 reply:e4"; got != want {
		t.Fatalf("only the earliest reply merges: got %q want %q", got, want)
	}
	if pair := card.Topics[0].Rows[0].Pair; pair == nil || pair.Target != "e3" {
		t.Fatalf("earliest reply must be the embedded one: %+v", pair)
	}
	html := effectHTML(t, effects...)
	blocks := replyBlocks(html)
	if len(blocks) != 2 {
		t.Fatalf("want two reply blocks: %s", html)
	}
	if strings.Contains(blocks[0], "wbupdate-rechip") {
		t.Errorf("paired reply shows no chip: %s", blocks[0])
	}
	for _, want := range []string{`class="wbupdate-rechip" href="#e2" data-wb-jump="e2" data-wb-quiet="1"`, `<span class="pid">#p1</span>`, "second-reply"} {
		if !strings.Contains(blocks[1], want) {
			t.Errorf("standalone reply missing %q: %s", want, blocks[1])
		}
	}
}

func TestConversationReplyPairLaterTurnShowsResolvedChip(t *testing.T) {
	// The panel version was written by an earlier update: this card holds only
	// the reply, which therefore never groups.
	html := effectHTML(t, pairedReply("e7", "late answer", "p3", "e5"))
	if strings.Contains(html, "wbupdate-pair") {
		t.Fatalf("a reply alone must not group: %s", html)
	}
	blocks := replyBlocks(html)
	if len(blocks) != 1 || !strings.Contains(blocks[0], `<a class="wbupdate-rechip" href="#e5" data-wb-jump="e5"`) || !strings.Contains(blocks[0], `<span class="pid">#p3</span>`) {
		t.Fatalf("want a resolved chip pinned to the version: %v", blocks)
	}
	if strings.Contains(blocks[0], "aria-disabled") {
		t.Fatalf("resolved chip is not inert: %s", blocks[0])
	}
}

func TestConversationReplyPairPendingChipIsInert(t *testing.T) {
	html := effectHTML(t, pairedReply("e1", "waiting", "analysis", ""))
	blocks := replyBlocks(html)
	if len(blocks) != 1 {
		t.Fatalf("one reply expected: %s", html)
	}
	want := `<span class="wbupdate-rechip pending" aria-disabled="true"`
	if !strings.Contains(blocks[0], want) || !strings.Contains(blocks[0], `<span class="ttl">analysis · `) {
		t.Fatalf("pending chip missing %q: %s", want, blocks[0])
	}
	if strings.Contains(blocks[0], "data-wb-jump=\"p") || strings.Contains(blocks[0], `<a class="wbupdate-rechip"`) || strings.Contains(blocks[0], `href="#analysis"`) {
		t.Fatalf("pending chip must not navigate: %s", blocks[0])
	}
}

func TestConversationReplyPairNeverGroupsAcrossTopics(t *testing.T) {
	other := wswhiteboard.Effect{Kind: "panel", Topic: "design", EntryID: "e2", PanelID: "p1", Field: "recap", After: "design recap"}
	reply := pairedReply("e3", "cross-answer", "p1", "e2")
	card := effectPresentation(t, other, reply).WhiteboardCard()
	if len(card.Topics) != 2 {
		t.Fatalf("two topics expected: %+v", card)
	}
	for _, topic := range card.Topics {
		for _, row := range topic.Rows {
			if row.Pair != nil {
				t.Fatalf("pair crossed topics: %+v", row)
			}
		}
	}
	html := effectHTML(t, other, reply)
	if strings.Contains(html, "wbupdate-pair") {
		t.Fatalf("cross-topic reply must stay standalone: %s", html)
	}
	blocks := replyBlocks(html)
	if len(blocks) != 1 || !strings.Contains(blocks[0], `class="wbupdate-rechip" href="#e2" data-wb-jump="e2" data-wb-quiet="1"`) || !strings.Contains(blocks[0], `<span class="pid">#p1</span>`) {
		t.Fatalf("cross-topic reply keeps a quiet board-wide chip: %v", blocks)
	}
	if strings.Contains(blocks[0], `data-wb-jump="e2" data-wb-topic=`) {
		t.Fatalf("cross-topic chip must not pin its target to the reply topic: %s", blocks[0])
	}
}

func TestConversationReplyPairWithoutPreviewUsesStaticBar(t *testing.T) {
	effects := append(pairPanel("e2", "p1", "recap only", ""), pairedReply("e3", "answer", "p1", "e2"))
	html := effectHTML(t, effects...)
	if !strings.Contains(html, `<div class="wbupdate-row wbupdate-panel wbupdate-pair-bar">`) || strings.Contains(html, "aria-expanded") || strings.Contains(html, `class="wbupdate-pair" data-wb-element="p1" data-open`) || strings.Contains(html, "wbupdate-pair-body") {
		t.Fatalf("a panel without a preview has nothing to fold: %s", html)
	}
}

func TestConversationReplyPairOldEffectsRenderAsBefore(t *testing.T) {
	effects := append(pairPanel("e2", "p1", "old recap", "old body"), replyEffect("e3", "old reply", "why?"))
	card := effectPresentation(t, effects...).WhiteboardCard()
	if got, want := rowShape(card), "panel:p1 reply:e3"; got != want {
		t.Fatalf("no pin, no pairing: got %q want %q", got, want)
	}
	html := effectHTML(t, effects...)
	for _, bad := range []string{"wbupdate-pair", "wbupdate-rechip"} {
		if strings.Contains(html, bad) {
			t.Errorf("old effects must not render %q: %s", bad, html)
		}
	}
}

func TestConversationReplyPairAssetsAndBudget(t *testing.T) {
	css, err := dashboardTestAsset("assets/dashboard-conv-turns.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".wbupdate-pair-bar", ".wbupdate-pair-band", ".wbupdate-pair:not([data-open]) > .wbupdate-pair-body", ".wbupdate-rechip.pending"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("pair CSS missing %q", want)
		}
	}
	// The dashboard must not borrow the board's chip class: the shared
	// whiteboard asset binds a document-level click handler to it.
	for _, name := range []string{"assets/dashboard-wbupdate.tmpl", "assets/dashboard-conv-turns.css"} {
		raw, err := dashboardTestAsset(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "wb-rechip") {
			t.Errorf("%s must not use the board .wb-rechip class", name)
		}
	}
	js, err := dashboardTestAsset("assets/dashboard-conv-navigation.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`link.hasAttribute("data-wb-quiet")`, `button.wbupdate-pair-bar`, `{ quiet: true }`} {
		if !strings.Contains(string(js), want) {
			t.Errorf("navigation asset missing %q", want)
		}
	}
}

func TestConversationReplyPairExpandBar(t *testing.T) {
	effects := append(pairPanel("e2", "p1", "panel recap", "preview body text"), pairedReply("e3", "answer", "p1", "e2"))
	html := effectHTML(t, effects...)
	band := strings.Index(html, `<div class="wbupdate-pair-band">`)
	bar := strings.Index(html, `<button type="button" class="wbupdate-pair-expand-bar" aria-expanded="true">`)
	body := strings.Index(html, `<div class="wbupdate-pair-body">`)
	if band < 0 || bar <= band || body <= bar || !strings.Contains(html, "Click to expand</button>") {
		t.Fatalf("want band, expand bar, body in order (%d %d %d): %s", band, bar, body, html)
	}
	// Nothing folds without a preview, so no bar is offered.
	plain := effectHTML(t, append(pairPanel("e2", "p1", "recap only", ""), pairedReply("e3", "answer", "p1", "e2"))...)
	if strings.Contains(plain, "wbupdate-pair-expand-bar\"") {
		t.Fatalf("a panel without a preview has nothing to expand: %s", plain)
	}
	css, err := os.ReadFile("assets/dashboard-conv-turns.css")
	if err != nil || !strings.Contains(string(css), ".wbupdate-pair[data-open] > .wbupdate-pair-expand-bar { display: none; }") {
		t.Fatalf("css must hide the bar while open: %v", err)
	}
}
