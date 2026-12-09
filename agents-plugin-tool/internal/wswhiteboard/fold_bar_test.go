package wswhiteboard

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// foldShape lists a topic's timeline rows in order: "[a b]" for one Fold Bar
// B range holding entries a and b, a bare id for a shown row.
func foldShape(tv TopicView) []string {
	var out []string
	for _, r := range allTimelineRows(tv) {
		for _, run := range r.Page.Runs {
			if len(run.Systems) == 0 {
				out = append(out, run.Entry.ID)
				continue
			}
			var ids []string
			for _, e := range run.Systems {
				ids = append(ids, e.ID)
			}
			out = append(out, "["+strings.Join(ids, " ")+"]")
		}
	}
	return out
}

// foldedIDs reports which entries sit inside a fold.
func foldedIDs(tv TopicView) map[string]bool {
	out := map[string]bool{}
	for _, r := range allTimelineRows(tv) {
		for _, run := range r.Page.Runs {
			for _, e := range run.Systems {
				out[e.ID] = true
			}
		}
	}
	return out
}

func logIDs(st *State, topic string) []string {
	var out []string
	for _, doc := range st.Topics {
		if doc.Name != topic {
			continue
		}
		for _, e := range doc.Entries {
			if e.IsLog() {
				out = append(out, e.ID)
			}
		}
	}
	return out
}

func logCommand(topic string, i int) string {
	return fmt.Sprintf(`<wb:topic name="%s"><wb:log>line %d</wb:log></wb:topic>`, topic, i)
}

// windowLine is line i of a long history-window fixture. Older logs fold
// into one row per contiguous range, so every tenth line is a reply, which
// never folds, to keep enough whole rows for a history gap to hold.
func windowLine(topic string, i int) string {
	kind := "log"
	if i%10 == 0 {
		kind = "reply"
	}
	return fmt.Sprintf(`<wb:topic name="%s"><wb:%s>%s %s %d: a reasonably long line of text for the history window</wb:%s></wb:topic>`, topic, kind, topic, kind, i, kind)
}

// Only the latest three logs per topic stay shown; every older log folds.
func TestFoldBarKeepsLatestThreeLogs(t *testing.T) {
	for _, n := range []int{0, 1, 3, 4, 7} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			st := &State{}
			mustApply(t, st, `<wb:topic name="t"><wb:body>b</wb:body><wb:state value="researching"/></wb:topic>`)
			for i := 1; i <= n; i++ {
				mustApply(t, st, logCommand("t", i))
			}
			folded := foldedIDs(topicView(t, st, LayoutFull, "t"))
			logs := logIDs(st, "t")
			for i, id := range logs {
				if want := i < len(logs)-keptLogs; folded[id] != want {
					t.Fatalf("log %d of %d folded=%v, shape %v", i+1, n, folded[id], foldShape(topicView(t, st, LayoutFull, "t")))
				}
			}
		})
	}
}

// Each topic counts its own latest three.
func TestFoldBarCountsLogsPerTopic(t *testing.T) {
	st := &State{}
	for i := 1; i <= 5; i++ {
		mustApply(t, st, logCommand("a", i))
		if i <= 2 {
			mustApply(t, st, logCommand("b", i))
		}
	}
	a, b := foldedIDs(topicView(t, st, LayoutFull, "a")), foldedIDs(topicView(t, st, LayoutFull, "b"))
	al, bl := logIDs(st, "a"), logIDs(st, "b")
	if !a[al[0]] || !a[al[1]] || a[al[2]] || a[al[4]] {
		t.Fatalf("topic a folds %v", foldShape(topicView(t, st, LayoutFull, "a")))
	}
	for _, id := range bl {
		if b[id] {
			t.Fatalf("topic b has two logs and folds %v", foldShape(topicView(t, st, LayoutFull, "b")))
		}
	}
}

// Panels, replies, asks, owner answers and owner-settled cards interrupt a
// fold and are never inside one; assumed and withdrawn settlements fold.
func TestFoldBarProtectsOwnerFacingRows(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:log>l1</wb:log><wb:log>l2</wb:log>`+
		`<wb:add class="technical"><wb:title>Answered</wb:title></wb:add>`+
		`<wb:add class="technical"><wb:title>Commented</wb:title></wb:add>`+
		`<wb:add class="technical"><wb:title>Assumed</wb:title></wb:add>`+
		`<wb:add class="technical"><wb:title>Withdrawn</wb:title></wb:add>`+
		`<wb:add class="technical"><wb:title>Still open</wb:title></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:log>l3</wb:log></wb:topic>`)
	mustApply(t, st, `<wb:answer id="1" value="yes">owner words</wb:answer>`)
	mustApply(t, st, `<wb:topic name="t"><wb:log>l4</wb:log><wb:panel recap="ctx">body</wb:panel><wb:log>l5</wb:log></wb:topic>`)
	mustApply(t, st, `<wb:answer id="3" value="go" assumed="true">guess</wb:answer>`)
	mustApply(t, st, `<wb:topic name="t"><wb:reply about="Why?">Because.</wb:reply><wb:log>l6</wb:log></wb:topic>`)
	mustApply(t, st, `<wb:patch id="4" status="withdrawn"/>`)
	// An owner comment arrives through the dashboard; its event shape is
	// what the store keeps.
	doc := &st.Topics[0]
	st.EntrySeq++
	comment := Entry{ID: fmt.Sprintf("e%d", st.EntrySeq), Kind: EntrySystem, ItemID: 2, Text: "Item {{2}} user commented [needs detail]", At: doc.Entries[len(doc.Entries)-1].At}
	doc.Entries = append(doc.Entries, comment)
	for i := range st.Items {
		if st.Items[i].ID == 2 {
			st.Items[i].Status, st.Items[i].AnswerQuote = StatusCommented, "needs detail"
		}
	}
	mustApply(t, st, `<wb:topic name="t"><wb:log>l7</wb:log><wb:log>l8</wb:log><wb:log>l9</wb:log></wb:topic>`)

	tv := topicView(t, st, LayoutFull, "t")
	folded := foldedIDs(tv)
	find := func(match func(Entry) bool) string {
		for _, e := range st.Topics[0].Entries {
			if match(e) {
				return e.ID
			}
		}
		t.Fatal("fixture entry missing")
		return ""
	}
	text := func(prefix string) string {
		return find(func(e Entry) bool { return strings.HasPrefix(e.Text, prefix) })
	}
	answered := text("Item {{1}} answered [")
	assumed := find(func(e Entry) bool { return e.Kind == EntrySystem && e.ItemID == 3 && strings.Contains(e.Text, "assum") })
	withdrawn := find(func(e Entry) bool {
		return e.Kind == EntrySystem && e.ItemID == 4 && strings.Contains(e.Text, "withdrawn")
	})
	reply := find(func(e Entry) bool { return e.IsReply() })
	panel := find(func(e Entry) bool { return e.Kind == EntryPanel })
	shape := foldShape(tv)
	for name, id := range map[string]string{"answered": answered, "commented": comment.ID, "reply": reply, "panel": panel} {
		if folded[id] {
			t.Fatalf("%s %s folded: %v", name, id, shape)
		}
	}
	for name, id := range map[string]string{"assumed": assumed, "withdrawn": withdrawn} {
		if !folded[id] {
			t.Fatalf("%s %s shown: %v", name, id, shape)
		}
	}
	logs := logIDs(st, "t")
	for i, id := range logs {
		if folded[id] != (i < len(logs)-keptLogs) {
			t.Fatalf("log l%d folded=%v: %v", i+1, folded[id], shape)
		}
	}
	// Asks and their open cards are rows of their own, never fold members.
	for _, r := range allTimelineRows(tv) {
		if (r.Ask || r.Answer) && len(r.Page.Runs) > 0 && len(r.Page.Runs[0].Systems) > 0 {
			t.Fatalf("ask/answer row folded: %v", shape)
		}
	}
	// Protected rows interrupt ranges: l1..l5 cannot all share one fold.
	folds := 0
	for _, s := range shape {
		if strings.HasPrefix(s, "[") {
			folds++
		}
	}
	if folds < 3 {
		t.Fatalf("interrupted ranges merged: %v", shape)
	}
}

// A range of system events alone folds with the empty-log note; a range
// with logs previews the last folded log, bounded and escaped, and offers
// the system toggle only when it also holds system events.
func TestFoldBarMarkup(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="sys"><wb:body>b</wb:body><wb:state value="researching"/></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:log>first **bold**</wb:log></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:state value="researching"/></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:log>`+strings.Repeat("long 雪 ", 60)+`</wb:log><wb:log>l3</wb:log><wb:log>l4</wb:log><wb:log>l5</wb:log></wb:topic>`)
	out := markup(render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})))
	sys := out[strings.Index(out, `data-topic="sys"`):]
	if end := strings.Index(sys, `data-topic="t"`); end > 0 {
		sys = sys[:end]
	}
	topic := out[strings.Index(out, `data-topic="t"`):]
	wantAll(t, sys, `<details class="system-run wb-lfold" data-key="system:`, `<summary aria-expanded="false">`, `<span class="wb-fpv wb-fpv-none">System events only</span>`)
	wantNone(t, sys, `class="wb-fsys"`)
	wantAll(t, topic, `<span class="lbl">4 events · `, `<button type="button" class="wb-fsys" aria-expanded="false">Show 2 system events</button>`,
		`<span class="wb-fpv">long 雪 long 雪`, `…</span>`, `<button type="button" class="wb-fall" aria-expanded="false">Expand all</button>`)
	wantNone(t, out, `<span class="wb-fpv">first <b>`)
	pv := topic[strings.Index(topic, `<span class="wb-fpv">`)+len(`<span class="wb-fpv">`):]
	pv = pv[:strings.Index(pv, `</span>`)]
	if n := len([]rune(pv)); n != foldPreviewRunes+1 {
		t.Fatalf("preview not bounded to %d runes + ellipsis: %d %q", foldPreviewRunes, n, pv)
	}
	if got := foldText(`first <b>tag</b> &lt;i&gt; <a href="#x">link</a>`); got != "first tag <i> link" {
		t.Fatalf("foldText = %q", got)
	}
}

// The fourth log moves the previous third into the fold; the fold keeps the
// first member's identity, and the moved log keeps its anchor.
func TestFoldBarFourthLogMovesThird(t *testing.T) {
	st := &State{}
	for i := 1; i <= 3; i++ {
		mustApply(t, st, logCommand("t", i))
	}
	logs := logIDs(st, "t")
	if folded := foldedIDs(topicView(t, st, LayoutFull, "t")); folded[logs[0]] {
		t.Fatal("three logs must all stay shown")
	}
	mustApply(t, st, logCommand("t", 4))
	tv := topicView(t, st, LayoutFull, "t")
	if folded := foldedIDs(tv); !folded[logs[0]] || folded[logs[1]] {
		t.Fatalf("fourth log did not fold the oldest: %v", foldShape(tv))
	}
	out := markup(render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})))
	if strings.Count(out, `id="`+logs[0]+`"`) != 1 {
		t.Fatal("folded log lost or duplicated its anchor")
	}
}

// Latest-three is a whole-topic fact: across history pages and gaps only the
// topic's three newest logs stay shown.
func TestFoldBarLatestThreeAcrossPages(t *testing.T) {
	st := &State{}
	for i := 1; i <= 130; i++ {
		mustApply(t, st, logCommand("t", i))
	}
	tv := topicView(t, st, LayoutFull, "t")
	if len(tv.Older) == 0 {
		t.Fatal("fixture must span several history pages")
	}
	folded := foldedIDs(tv)
	logs := logIDs(st, "t")
	var shown []string
	for _, id := range logs {
		if !folded[id] {
			shown = append(shown, id)
		}
	}
	if !reflect.DeepEqual(shown, logs[len(logs)-keptLogs:]) {
		t.Fatalf("shown logs %v", shown)
	}
	facts := collectStreamFacts(st.Topics[0])
	if !reflect.DeepEqual(facts.LatestLogs, logs[len(logs)-keptLogs:]) {
		t.Fatalf("facts latest logs %v", facts.LatestLogs)
	}
}

// A reply renders as the R1-a card: escaped about in a recessed quote,
// compact block Markdown with live wrefs, and no raw markup.
func TestReplyCardMarkup(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="a"><wb:log>context</wb:log></wb:topic>`)
	mustApply(t, st, replyXML(` about="Why &lt;b&gt;this&lt;/b&gt;?"`, "First **bold** <ws:wref topic=\"a\"/>.\n\n- one\n- two\n\n&lt;script&gt;x&lt;/script&gt;"))
	mustApply(t, st, replyXML("", "plain"))
	out := markup(render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})))
	wantAll(t, out, `<div class="wb-reply"><span class="evi lead" title="Reply">L</span><span class="rat"><time class="entry-at"`,
		`<div class="wb-rabout"><svg class="wb-rqi"`, `<span class="wb-raq">Why &lt;b&gt;this&lt;/b&gt;?</span>`,
		`<div class="wb-rbody md"><p>First <strong>bold</strong> `, `data-kind="topic"`, `<li>one</li>`,
		`<div class="wb-reply wb-noabout">`)
	wantNone(t, out, `<script>x`, `<b>this`, "오너 질의")
	if folded := foldedIDs(topicView(t, st, LayoutFull, "a")); len(folded) > 0 && folded[lastReply(t, st).ID] {
		t.Fatal("reply folded")
	}
}
