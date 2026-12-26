package wswhiteboard

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// foldShape lists a topic's timeline rows in order: "[a b]" for one Fold Bar
// B range holding entries a and b, a bare id for a shown row.
func foldShape(tv TopicView) []string {
	var out []string
	for _, r := range runTimelineRows(tv) {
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
	for _, r := range runTimelineRows(tv) {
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

// foldRows lists a topic's fold rows (one 1-line run row each).
func foldRows(tv TopicView) []timelineRow {
	var out []timelineRow
	for _, r := range runTimelineRows(tv) {
		if len(r.Members) > 0 {
			out = append(out, r)
		}
	}
	return out
}

// splitRuns reports a part holding two adjacent run rows: consecutive
// foldable events must share one run row. A run never crosses a timeline part
// boundary (older history above, the latest live batch below).
func splitRuns(tv TopicView) bool {
	for _, p := range tv.Timeline {
		for i := 1; i < len(p.Rows); i++ {
			if len(p.Rows[i].Members) > 0 && len(p.Rows[i-1].Members) > 0 {
				return true
			}
		}
	}
	return false
}

// Every log folds by default ((7595)=a, (8405)): the Current latest log
// included, with no latest-three exemption, and consecutive events share one
// run row.
func TestFoldBarFoldsEveryLog(t *testing.T) {
	for _, n := range []int{0, 1, 3, 4, 7} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			st := &State{}
			mustApply(t, st, `<wb:topic name="t"><wb:body>b</wb:body><wb:state value="researching"/></wb:topic>`)
			for i := 1; i <= n; i++ {
				mustApply(t, st, logCommand("t", i))
			}
			tv := topicView(t, st, LayoutFull, "t")
			folded := foldedIDs(tv)
			for i, id := range logIDs(st, "t") {
				if !folded[id] {
					t.Fatalf("log %d of %d shown, shape %v", i+1, n, foldShape(tv))
				}
			}
			if splitRuns(tv) {
				t.Fatalf("consecutive events not one run row: %v", foldShape(tv))
			}
		})
	}
}

// The Current latest agent log folds like any other log ((8405)).
func TestFoldBarFoldsCurrentLog(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:panel title="p">body</wb:panel><wb:log>only</wb:log></wb:topic>`)
	tv := topicView(t, st, LayoutFull, "t")
	current := ""
	for _, r := range runTimelineRows(tv) {
		for _, e := range timelineEntries(r.Page) {
			if e.Current {
				current = e.ID
			}
		}
	}
	if current == "" {
		t.Fatalf("fixture has no Current log: %v", foldShape(tv))
	}
	if !foldedIDs(tv)[current] {
		t.Fatalf("Current log %s shown: %v", current, foldShape(tv))
	}
}

// Each topic folds only its own events.
func TestFoldBarFoldsPerTopic(t *testing.T) {
	st := &State{}
	for i := 1; i <= 5; i++ {
		mustApply(t, st, logCommand("a", i))
		if i <= 2 {
			mustApply(t, st, logCommand("b", i))
		}
	}
	a, b := foldedIDs(topicView(t, st, LayoutFull, "a")), foldedIDs(topicView(t, st, LayoutFull, "b"))
	for _, id := range logIDs(st, "a") {
		if !a[id] || b[id] {
			t.Fatalf("topic a log %s: a=%v b=%v", id, a[id], b[id])
		}
	}
	for _, id := range logIDs(st, "b") {
		if !b[id] || a[id] {
			t.Fatalf("topic b log %s: a=%v b=%v", id, a[id], b[id])
		}
	}
}

// Owner answers, owner-settled (answered/commented) events, ask-time lines
// and every other system event fold ((8401) supersedes the owner-facing
// exclusions); only panels and replies stay shown and interrupt a run. Ask
// and answer rows keep their own templates as members of the run, and an
// open ask's card still stacks outside the history.
func TestFoldBarFoldsOwnerFacingEvents(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:log>l1</wb:log><wb:log>l2</wb:log>`+
		`<wb:add class="technical"><wb:title>Answered</wb:title></wb:add>`+
		`<wb:add class="technical"><wb:title>Commented</wb:title></wb:add>`+
		`<wb:add class="technical"><wb:title>Assumed</wb:title></wb:add>`+
		`<wb:add class="technical"><wb:title>Withdrawn</wb:title></wb:add>`+
		`<wb:add class="technical"><wb:title>Still open</wb:title></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:log>l3</wb:log></wb:topic>`)
	mustApply(t, st, `<wb:answer id="1" value="yes">owner words</wb:answer>`)
	mustApply(t, st, `<wb:topic name="t"><wb:log>l4</wb:log><wb:panel title="ctx">body</wb:panel><wb:log>l5</wb:log></wb:topic>`)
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
	answered := find(func(e Entry) bool { return strings.HasPrefix(e.Text, "Item {{1}} answered [") })
	assumed := find(func(e Entry) bool { return e.Kind == EntrySystem && e.ItemID == 3 && strings.Contains(e.Text, "assum") })
	withdrawn := find(func(e Entry) bool {
		return e.Kind == EntrySystem && e.ItemID == 4 && strings.Contains(e.Text, "withdrawn")
	})
	reply := find(func(e Entry) bool { return e.IsReply() })
	panel := find(func(e Entry) bool { return e.Kind == EntryPanel })
	shape := foldShape(tv)
	for name, id := range map[string]string{"answered": answered, "commented": comment.ID, "assumed": assumed, "withdrawn": withdrawn} {
		if !folded[id] {
			t.Fatalf("%s %s shown: %v", name, id, shape)
		}
	}
	for name, id := range map[string]string{"reply": reply, "panel": panel} {
		if folded[id] {
			t.Fatalf("%s %s folded: %v", name, id, shape)
		}
	}
	for i, id := range logIDs(st, "t") {
		if !folded[id] {
			t.Fatalf("log l%d shown: %v", i+1, shape)
		}
	}
	// The panel and the reply split the older history into three runs; the
	// latest live batch (l7..l9) is a run of its own part.
	if runs := foldRows(tv); len(runs) != 4 || len(shape) != 6 || splitRuns(tv) {
		t.Fatalf("runs %d, shape %v", len(runs), shape)
	}
	var asks, answers int
	for _, r := range runTimelineRows(tv) {
		if (r.Ask || r.Answer) && len(r.Members) == 0 {
			t.Fatalf("ask/answer row %s outside a run: %v", r.Key, shape)
		}
		// Members mirror the run's events, in order.
		var ids []string
		for _, m := range r.Members {
			ids = append(ids, m.Page.Runs[0].Entry.ID)
			if m.Ask {
				asks++
			}
			if m.Answer {
				answers++
			}
		}
		if len(r.Members) > 0 {
			var want []string
			for _, e := range r.Page.Runs[0].Systems {
				want = append(want, e.ID)
			}
			if !reflect.DeepEqual(ids, want) {
				t.Fatalf("members %v, systems %v", ids, want)
			}
		}
	}
	if asks == 0 || answers == 0 {
		t.Fatalf("ask/answer members %d/%d", asks, answers)
	}
	out := markup(render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})))
	// The open ask (item 5) keeps exactly one card owning its anchor, and the
	// settled original question keeps its own inside the run.
	for _, id := range []string{"item-5", "item-1"} {
		if n := strings.Count(out, `id="`+id+`"`); n != 1 {
			t.Fatalf("%s anchors %d", id, n)
		}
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
	mustApply(t, st, `<wb:topic name="t"><wb:log>l3</wb:log><wb:log>`+strings.Repeat("long 雪 ", 60)+`</wb:log></wb:topic>`)
	// The latest batch is the live part's own run, below the older run.
	mustApply(t, st, `<wb:topic name="t"><wb:log>l5</wb:log></wb:topic>`)
	out := markup(render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})))
	sys := out[strings.Index(out, `data-topic="sys"`):]
	if end := strings.Index(sys, `data-topic="t"`); end > 0 {
		sys = sys[:end]
	}
	topic := out[strings.Index(out, `data-topic="t"`):]
	wantAll(t, sys, `<details class="system-run wb-lfold" data-key="system:`, `<summary aria-expanded="false">`, `<span class="wb-fpv wb-fpv-none">System events only</span>`)
	wantNone(t, sys, `class="wb-fsys"`)
	wantAll(t, topic, `<span class="lbl">5 events · `, `<button type="button" class="wb-fsys" aria-expanded="false">Show 2 system events</button>`,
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

// A live log append only extends the older run: it keeps its
// system:<first entry> identity and gains the previous live batch, every
// member keeps one anchor, and the new log is the live part's run.
func TestFoldBarLiveAppendKeepsRunIdentity(t *testing.T) {
	st := &State{}
	for i := 1; i <= 3; i++ {
		mustApply(t, st, logCommand("t", i))
	}
	before := foldShape(topicView(t, st, LayoutFull, "t"))
	mustApply(t, st, logCommand("t", 4))
	tv := topicView(t, st, LayoutFull, "t")
	after := foldShape(tv)
	first := strings.Fields(strings.Trim(before[0], "[]"))[0]
	if len(before) != 2 || len(after) != 2 || !strings.HasPrefix(after[0], "["+first+" ") ||
		len(strings.Fields(after[0])) != len(strings.Fields(before[0]))+1 || !foldedIDs(tv)[logIDs(st, "t")[3]] {
		t.Fatalf("run identity moved: %v -> %v", before, after)
	}
	out := markup(render(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r"})))
	if !strings.Contains(out, `data-key="system:`+first+`"`) || strings.Count(out, `data-key="system:`) != 2 {
		t.Fatalf("run rows: %v", after)
	}
	for _, id := range logIDs(st, "t") {
		if strings.Count(out, `id="`+id+`"`) != 1 {
			t.Fatalf("folded log %s lost or duplicated its anchor", id)
		}
	}
}

// Folding is a whole-topic rule: across history pages and gaps no log stays
// outside a run.
func TestFoldBarFoldsAcrossPages(t *testing.T) {
	st := &State{}
	for i := 1; i <= 130; i++ {
		mustApply(t, st, logCommand("t", i))
	}
	tv := topicView(t, st, LayoutFull, "t")
	if len(tv.Older) == 0 {
		t.Fatal("fixture must span several history pages")
	}
	folded := foldedIDs(tv)
	for _, id := range logIDs(st, "t") {
		if !folded[id] {
			t.Fatalf("log %s shown: %v", id, foldShape(tv))
		}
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
		`<div class="wb-rabout"><svg class="wb-rqi"`, `<span class="wb-raq" title="Why &lt;b&gt;this&lt;/b&gt;?">Why &lt;b&gt;this&lt;/b&gt;?</span>`,
		`<div class="wb-rbody md"><p>First <strong>bold</strong> `, `data-kind="topic"`, `<li>one</li>`,
		`<div class="wb-reply wb-noabout">`)
	wantNone(t, out, `<script>x`, `<b>this`, "오너 질의")
	if folded := foldedIDs(topicView(t, st, LayoutFull, "a")); len(folded) > 0 && folded[lastReply(t, st).ID] {
		t.Fatal("reply folded")
	}
}

// The board JSON projection records a run row as one entry: every member it
// folds (several coalesced ask articles included) names the run, and none of
// them stays in the topic's entry order.
func TestFoldBarProjectionFactsCoverMembers(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:log>before</wb:log><wb:add class="technical"><wb:title>One</wb:title></wb:add><wb:add class="technical"><wb:title>Two</wb:title></wb:add></wb:topic>`)
	mustApply(t, st, `<wb:answer id="1" value="yes">owner words</wb:answer>`)
	mustApply(t, st, `<wb:topic name="t"><wb:log>after</wb:log></wb:topic>`)
	// One live batch, so every row is a projected node rather than a gap.
	for i := range st.Topics[0].Entries {
		st.Topics[0].Entries[i].Seq = st.Seq
	}
	_, b, err := ProjectBoard(BuildView(st, ViewInput{ReplyID: "fixture", Location: time.UTC}), BoardJSONReuse{})
	if err != nil {
		t.Fatal(err)
	}
	for _, topic := range b.Topics {
		order := map[string]bool{}
		for _, id := range topic.EntriesOrder {
			order[id] = true
			if topic.Entries[id].Fold != "" {
				t.Fatalf("folded member %s left in entry order %v", id, topic.EntriesOrder)
			}
		}
		asks := 0
		for id, fact := range topic.Entries {
			if fact.Fold == "" {
				continue
			}
			if !order[fact.Fold] || !strings.HasPrefix(fact.Fold, "system:") {
				t.Fatalf("member %s names unknown run %q", id, fact.Fold)
			}
			if fact.Item != "" {
				asks++
			}
		}
		if asks < 2 {
			t.Fatalf("ask members without run facts: %d, order %v", asks, topic.EntriesOrder)
		}
	}
}
