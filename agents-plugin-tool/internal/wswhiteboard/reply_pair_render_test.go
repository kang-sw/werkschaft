package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	xhtml "golang.org/x/net/html"
)

func pairMarkup(t *testing.T, entries []Entry, lang string) (View, string) {
	t.Helper()
	s := State{Topics: []TopicDoc{{Name: "pairs", Entries: entries}}}
	v := BuildView(&s, ViewInput{ReplyID: "fixture", Location: time.UTC})
	v.Lang = lang
	return v, eagerRangeOracle(t, v, "pairs", 0, 10000, true)
}

func pairNodes(t *testing.T, source, attr, value string) []*xhtml.Node {
	t.Helper()
	doc, err := xhtml.Parse(strings.NewReader(source))
	if err != nil {
		t.Fatal(err)
	}
	var found []*xhtml.Node
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		for _, a := range n.Attr {
			if a.Key == attr && (a.Val == value || attr == "class" && strings.Contains(" "+a.Val+" ", " "+value+" ")) {
				found = append(found, n)
				break
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return found
}

func TestReplyPairSSRGrouping(t *testing.T) {
	cases := []struct {
		name         string
		entries      []Entry
		panel, reply string
		paired       bool
	}{
		{"reply-before-panel", []Entry{pairingReply("e1", "p1", "e2", 1), pairingPanel("e2", "p1", "analysis", 1)}, "e2", "e1", true},
		{"panel-before-reply", []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingReply("e2", "p1", "e1", 1)}, "e1", "e2", true},
		{"adjacent-across-batches", []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingReply("e2", "p1", "e1", 2)}, "e1", "e2", true},
		{"hidden-panel-event", []Entry{pairingPanel("e1", "p1", "analysis", 1), {ID: "e2", Kind: EntrySystem, Text: "Panel [p1](#p1) added: hidden"}, pairingReply("e3", "p1", "e1", 2)}, "e1", "e3", true},
		{"same-batch-separated", []Entry{pairingReply("e1", "p1", "e3", 7), pairingEvent("e2", 7), pairingPanel("e3", "p1", "analysis", 7)}, "e3", "e1", true},
		{"later-turn", []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingEvent("e2", 2), pairingReply("e3", "p1", "e1", 3)}, "e1", "e3", false},
		{"zero-seq-not-same-batch", []Entry{pairingReply("e1", "p1", "e3", 0), pairingEvent("e2", 0), pairingPanel("e3", "p1", "analysis", 0)}, "e3", "e1", false},
		{"cross-topic-pin", []Entry{pairingReply("e1", "p9", "e99", 1)}, "e99", "e1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, out := pairMarkup(t, tc.entries, "en")
			cards := pairNodes(t, out, "class", "wb-paired-b")
			if len(cards) != map[bool]int{true: 1, false: 0}[tc.paired] {
				t.Fatalf("paired cards %d: %s", len(cards), out)
			}
			if len(pairNodes(t, out, "id", tc.reply)) != 1 {
				t.Fatalf("reply anchor missing or duplicated: %s", out)
			}
			if tc.paired {
				if len(pairNodes(t, out, "data-history-anchor", tc.reply)) != 0 || len(pairNodes(t, out, "data-row", tc.reply)) != 0 {
					t.Fatal("embedded reply became a history row")
				}
				if !strings.Contains(out, `data-reply-entry="`+tc.reply+`"`) || !strings.Contains(out, `class="wb-pair-reply" data-entry="`+tc.reply+`" id="`+tc.reply+`"`) {
					t.Fatal("pair identity lost")
				}
				if len(pairNodes(t, out, "class", "wb-reply")) != 0 {
					t.Fatal("standalone reply retained")
				}
			} else {
				if !strings.Contains(out, `class="wb-rechip" data-jump="`+tc.panel+`"`) || strings.Contains(out, `wb-rechip pending`) {
					t.Fatal("resolved chip missing")
				}
			}
			facts := collectStreamFacts(TopicDoc{Entries: tc.entries})
			visible := 0
			for _, e := range tc.entries {
				if renderableEntry(e) {
					visible++
				}
			}
			if tc.paired {
				visible--
			}
			if v.Topics[0].StreamTotal() != visible || facts.Total != visible {
				t.Fatalf("visible count %d, facts %+v", v.Topics[0].StreamTotal(), facts)
			}
			if tc.name == "same-batch-separated" && strings.Index(out, `data-row="e2"`) > strings.Index(out, `data-row="e3"`) {
				t.Fatal("panel moved away from its write position")
			}
		})
	}
}

func TestReplyPairSSRSecondReplyAndPendingBinding(t *testing.T) {
	entries := []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingReply("e2", "p1", "e1", 1), pairingReply("e3", "p1", "e1", 1)}
	_, out := pairMarkup(t, entries, "en")
	if len(pairNodes(t, out, "class", "wb-paired-b")) != 1 || len(pairNodes(t, out, "class", "wb-reply")) != 1 || len(pairNodes(t, out, "data-row", "e3")) != 1 || !strings.Contains(out, `class="wb-rechip" data-jump="e1"`) {
		t.Fatal("second reply must remain standalone with a pinned chip")
	}
	dangling := pairingReply("e1", "analysis", "", 1)
	_, pending := pairMarkup(t, []Entry{dangling}, "ko")
	if !strings.Contains(pending, `class="wb-rechip pending" aria-disabled="true"`) || !strings.Contains(pending, "analysis · 대기 중") {
		t.Fatalf("pending chip: %s", pending)
	}
	_, bound := pairMarkup(t, []Entry{dangling, pairingEvent("e2", 2), pairingPanel("e3", "p1", "analysis", 3)}, "ko")
	if !strings.Contains(bound, `class="wb-rechip" data-jump="e3" data-panel="p1"`) || strings.Contains(bound, "wb-rechip pending") {
		t.Fatal("display-time binding did not resolve chip")
	}
	if dangling.ForEntry != "" || dangling.ForPanel != "analysis" {
		t.Fatal("display binding mutated history")
	}
	// Missing facts retain stored targets.
	doc := TopicDoc{Name: "pairs", Entries: []Entry{pairingReply("e1", "p9", "e99", 1)}}
	_, page, _ := streamViewFacts(doc, false, time.UTC, nil, streamFacts{})
	if got := timelineEntries(page)[0]; got.ReplyPanel != "p9" || got.ReplyEntry != "e99" {
		t.Fatal("stored target fallback lost")
	}
}

func TestReplyPairSSRHeaderContract(t *testing.T) {
	reply := pairingReply("e1", "p1", "e2", 1)
	reply.About = "Why <b>this</b>?"
	reply.Text = "**Answer** <script>bad()</script>"
	panel := pairingPanel("e2", "p1", "analysis", 1)
	panel.Recap = "[link](https://example.com)"
	for _, historical := range []bool{false, true} {
		entries := []Entry{reply, panel}
		if historical {
			entries = append(entries, pairingPanel("e3", "p1", "analysis", 2))
		}
		_, out := pairMarkup(t, entries, "en")
		// The latest version of a historical pair renders as its own
		// standalone panel with the same head, so look inside the pair only.
		var heads []*xhtml.Node
		for _, h := range pairNodes(t, out, "class", "entry-panel-head") {
			for _, a := range h.Parent.Parent.Attr {
				if a.Key == "class" && strings.Contains(" "+a.Val+" ", " wb-paired-b ") {
					heads = append(heads, h)
				}
			}
		}
		if len(heads) != 1 {
			t.Fatal("missing paired disclosure")
		}
		head := heads[0]
		if head.Data != "button" || head.Parent.FirstChild != head || head.NextSibling == nil {
			t.Fatal("disclosure must lead the panel with tools as next sibling")
		}
		tools := head.NextSibling
		slot := tools.NextSibling
		if slot == nil || slot.NextSibling == nil {
			t.Fatal("paired note slot must sit between tools and reply band")
		}
		hasAttr := func(n *xhtml.Node, key, substr string) bool {
			for _, a := range n.Attr {
				if a.Key == key && (substr == "" || strings.Contains(" "+a.Val+" ", " "+substr+" ")) {
					return true
				}
			}
			return false
		}
		if !hasAttr(tools, "class", "entry-panel-tools") || !hasAttr(slot, "data-panel-note-slot", "") || !hasAttr(slot.NextSibling, "class", "wb-pair-reply") {
			t.Fatalf("unexpected paired header siblings: tools=%s slot=%s next=%s", tools.Data, slot.Data, slot.NextSibling.Data)
		}
		for c := tools.FirstChild; c != nil; c = c.NextSibling {
			if hasAttr(c, "data-panel-note-slot", "") {
				t.Fatal("note slot must not remain inside .entry-panel-tools")
			}
		}
		var walk func(*xhtml.Node)
		walk = func(n *xhtml.Node) {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Data == "button" || c.Data == "a" {
					t.Fatalf("interactive descendant %s in paired header", c.Data)
				}
				for _, a := range c.Attr {
					if a.Key == "tabindex" || a.Key == "role" && a.Val == "button" {
						t.Fatal("interactive header child")
					}
				}
				walk(c)
			}
		}
		walk(head)
		if !strings.Contains(out, `class="wb-rabout"`) || !strings.Contains(out, "Why &lt;b&gt;this&lt;/b&gt;?") || strings.Contains(out, "<script>bad()") || !strings.Contains(out, "<strong>Answer</strong>") {
			t.Fatal("reply sanitizer/quote contract changed")
		}
		if historical && (!strings.Contains(out, `class="wb-entry panel wb-paired-b historical"`) || !strings.Contains(out, `data-key="entry:e2:history"`) || !strings.Contains(out, `class="doc-body entry-body framed" hidden`)) {
			t.Fatal("historical pair body/identity missing")
		}
	}
	panel.Text = ""
	_, out := pairMarkup(t, []Entry{reply, panel}, "en")
	if !strings.Contains(out, `class="entry-panel msg"`) || !strings.Contains(out, `class="entry-panel-head" aria-expanded="false"`) || strings.Contains(out, "entry-body") || strings.Contains(out, " data-open") {
		t.Fatal("message-only pair exposes a disclosure body")
	}
	msgHeads := pairNodes(t, out, "class", "entry-panel-head")
	if len(msgHeads) != 1 || msgHeads[0].NextSibling == nil || msgHeads[0].NextSibling.NextSibling == nil {
		t.Fatal("message-only pair missing tools/note-slot siblings")
	}
	msgSlot := msgHeads[0].NextSibling.NextSibling
	hasSlot := false
	for _, a := range msgSlot.Attr {
		if a.Key == "data-panel-note-slot" {
			hasSlot = true
		}
	}
	if !hasSlot {
		t.Fatal("message-only pair missing sibling [data-panel-note-slot]")
	}
	_, plain := pairMarkup(t, []Entry{pairingPanel("e2", "p1", "analysis", 1)}, "en")
	if !strings.Contains(plain, `<div class="entry-panel" data-key="entry:e2" id="p1" data-open><button type="button" class="entry-panel-head" aria-expanded="true"`) || strings.Contains(plain, "wb-pair-reply") || strings.Contains(plain, "wb-paired-b") {
		t.Fatal("unpaired panel must share the paired card's disclosure markup without its reply band")
	}
	plainSlot := pairNodes(t, plain, "data-panel-note-slot", "")
	if len(plainSlot) != 1 || plainSlot[0].Parent == nil || plainSlot[0].Parent.Data != "div" || plainSlot[0].PrevSibling == nil {
		t.Fatal("unpaired panel must keep [data-panel-note-slot] as a direct child of div.entry-panel")
	}
	followsTools := false
	for _, a := range plainSlot[0].PrevSibling.Attr {
		followsTools = followsTools || a.Key == "class" && a.Val == "entry-panel-tools"
	}
	if !followsTools {
		t.Fatal("unpaired [data-panel-note-slot] must follow .entry-panel-tools")
	}
}

func TestReplyPairSSRBatchHeaderReanchor(t *testing.T) {
	entries := []Entry{pairingReply("e1", "p1", "e3", 7), pairingEvent("e2", 7), pairingPanel("e3", "p1", "analysis", 7)}
	entries[0].Inputs = json.RawMessage(`[{"excerpt":"owner input","sentAt":123}]`)
	s := State{Seq: 7, EntrySeq: 3, PanelCounter: 1, Topics: []TopicDoc{{Name: "pairs", Entries: entries}}}
	f := collectTopicFacts(&s)["pairs"]
	if f.Timeline.FirstBatch[7] != "e2" {
		t.Fatalf("first remaining row: %v", f.Timeline.FirstBatch)
	}
	v := BuildView(&s, ViewInput{ReplyID: "fixture", Location: time.UTC})
	var hosts []string
	for _, part := range v.Topics[0].Timeline {
		for _, row := range part.Rows {
			if len(row.Inputs) > 0 {
				hosts = append(hosts, row.Key)
			}
		}
	}
	if !reflect.DeepEqual(hosts, []string{"e2"}) {
		t.Fatalf("input hosts %v", hosts)
	}
	var observer displayObserver
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, observer.options())
	for _, before := range []bool{false, true} {
		cursor := 0
		if before {
			cursor = 4
		}
		rows, _, _, err := b.TopicRange("pairs", cursor, 1, before)
		if err != nil {
			t.Fatal(err)
		}
		got, err := RenderRangeRows(rows, ViewInput{ReplyID: "fixture", Location: time.UTC}, "en")
		if err != nil {
			t.Fatal(err)
		}
		want := eagerRangeOracle(t, v, "pairs", *rows.FirstSeq, *rows.LastSeq, rows.atStart)
		if string(got) != want {
			t.Fatalf("reanchored range differs before=%v", before)
		}
	}
	if observer.count("entries-full-load") != 0 {
		t.Fatal("header reanchor loaded history")
	}
}

func TestReplyPairSSRRangeWalk(t *testing.T) {
	s := replyPairingHistoryFixture()
	var observer displayObserver
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, observer.options())
	in := ViewInput{ReplyID: "fixture", Location: time.UTC}
	v := BuildView(&s, in)
	for _, before := range []bool{false, true} {
		for _, limit := range []int{1, 7, 50, 200} {
			t.Run(fmt.Sprintf("%v/%d", before, limit), func(t *testing.T) {
				cursor := 0
				if before {
					cursor = 521
				}
				var combined strings.Builder
				for walk := 0; walk < 600; walk++ {
					rows, _, _, err := b.TopicRange("pairs", cursor, limit, before)
					if err != nil {
						t.Fatal(err)
					}
					if rows.FirstSeq == nil {
						break
					}
					got, err := RenderRangeRows(rows, in, "en")
					if err != nil {
						t.Fatal(err)
					}
					want := eagerRangeOracle(t, v, "pairs", *rows.FirstSeq, *rows.LastSeq, rows.atStart)
					if string(got) != want {
						t.Fatalf("range %d..%d differs", *rows.FirstSeq, *rows.LastSeq)
					}
					combined.WriteString(string(got))
					_, tv := rows.rangeView(in)
					count := 0
					for _, part := range tv.Timeline {
						for _, row := range part.Rows {
							if !strings.HasPrefix(row.Key, "item-") {
								count += row.Count()
							}
						}
					}
					if count > limit {
						t.Fatalf("visible limit %d exceeded by %d", limit, count)
					}
					if before {
						cursor = *rows.FirstSeq
					} else {
						cursor = *rows.LastSeq
					}
					if rows.Remaining == 0 {
						break
					}
				}
				for _, reply := range []string{"e17", "e18"} {
					if len(pairNodes(t, combined.String(), "id", reply)) != 1 {
						t.Fatalf("pair anchor %s split or lost across ranges", reply)
					}
				}
			})
		}
	}
	if observer.count("entries-full-load") != 0 || b.full {
		t.Fatal("range walk loaded history")
	}
}
