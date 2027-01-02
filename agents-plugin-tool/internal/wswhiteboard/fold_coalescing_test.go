package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"html"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestContiguousFoldableTailCoalescesSequentialBatches(t *testing.T) {
	st := &State{}
	mustApply(t, st, `<wb:topic name="t"><wb:panel title="anchor">body</wb:panel></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:state value="researching"/></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:relate topic="other" role="depends"/></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:log>progress update</wb:log></wb:topic>`)
	mustApply(t, st, `<wb:topic name="t"><wb:state value="waiting"/></wb:topic>`)

	eager := BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r", Location: time.UTC})
	tv := eager.Topics[0]
	live, held := timelineRows(tv)
	if len(held) != 1 || held[0].Page.Runs[0].Entry.Kind != EntryPanel {
		// Panel is in the older gap; all 4 trailing sequential batches stay live.
		t.Fatalf("unexpected held rows: %+v", held)
	}
	if len(live) != 5 {
		t.Fatalf("live rows = %d, want 5 coalesced sequential batches (creation state + 4 updates)", len(live))
	}
	liveRuns := 0
	var livePart timelinePart
	for _, p := range tv.Timeline {
		if !p.Gap {
			livePart = p
			liveRuns += len(p.Rows)
		}
	}
	if liveRuns != 1 || len(livePart.Rows) != 1 || len(livePart.Rows[0].Members) != 5 {
		t.Fatalf("live part did not coalesce into 1 fold of 5 members: %+v", livePart.Rows)
	}

	out := markup(render(t, eager))
	liveHTML := regexp.MustCompile(`(?s)<template data-history-gap>.*?</template>`).ReplaceAllString(out, "")
	firstID := livePart.Rows[0].Key
	wantAll(t, liveHTML,
		`data-row="`+firstID+`" data-count="5"`,
		`<details class="system-run wb-lfold" data-key="system:`+firstID+`" data-history-anchor="`+firstID+`">`,
		`<span class="lbl">5 events · `,
	)
	if strings.Count(liveHTML, `class="system-run wb-lfold"`) != 1 {
		t.Fatalf("expected 1 live fold, got %d", strings.Count(liveHTML, `class="system-run wb-lfold"`))
	}

	// BoardDB warm + cold reload must match eager SSR verbatim.
	dir := createDisplayDB(t, *st)
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	p, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, p, st, nil)
	projView := BuildProjectedView(p, ViewInput{Layout: LayoutFull, ReplyID: "r", Location: time.UTC, LazyHistory: true})
	projLive := render(t, projView)
	if strings.Count(projLive, `class="system-run wb-lfold"`) != 1 {
		t.Fatalf("cold projected reload split live fold: %d folds", strings.Count(projLive, `class="system-run wb-lfold"`))
	}
	wantAll(t, projLive, `data-key="system:`+firstID+`"`, `data-count="5"`)
}

func TestContiguousFoldableTailOwnerInputBeforeBoundary(t *testing.T) {
	t0 := stateNow
	mkAt := func(m int) string { return t0.Add(time.Duration(m) * time.Minute).Format(time.RFC3339Nano) }
	s := State{
		Seq:          6,
		EntrySeq:     6,
		PanelCounter: 1,
		Topics: []TopicDoc{{
			Name: "t",
			Entries: []Entry{
				{ID: "e1", Seq: 1, Kind: EntryPanel, PanelID: "p1", PanelName: "ctx", Text: "panel", At: mkAt(1)},
				{ID: "e2", Seq: 2, Kind: EntryAgent, Text: "before input", At: mkAt(2)},
				// Visible owner-input header: joins the tail as its oldest member, then stops before e2.
				{ID: "e3", Seq: 3, Kind: EntryAgent, Text: "with input", At: mkAt(3),
					Inputs: json.RawMessage(`[{"inbox_id":"in1","sent_at":1764288000000,"excerpt":"owner reply"}]`)},
				// Invisible owner-input header (unchanged system-only batch with excerpt only, no chip): must NOT split.
				{ID: "e4", Seq: 4, Kind: EntrySystem, Text: "quiet system", At: mkAt(4),
					Inputs: json.RawMessage(`[{"inbox_id":"in2","sent_at":1764288060000,"excerpt":"hidden on unchanged"}]`)},
				{ID: "e5", Seq: 5, Kind: EntrySystem, Text: "tail system", At: mkAt(5)},
			},
		}},
	}
	facts := collectTopicFacts(&s)["t"]
	for _, id := range []string{"e3", "e4", "e5"} {
		if !facts.Timeline.Anchors[id] {
			t.Fatalf("expected %s to be anchored in contiguous tail, got anchors %v", id, facts.Timeline.Anchors)
		}
	}
	if facts.Timeline.Anchors["e2"] {
		t.Fatalf("entry e2 before owner-input header e3 should stay in gap, got anchors %v", facts.Timeline.Anchors)
	}

	// Verify liveAnchors == retargetTimeline parity across caps.
	for _, cap := range []int{1, 2, 3, 4, 5, DisplayTail, RangeLimitMax} {
		p := ProjectState(s, cap)
		got := retargetTimeline(facts.Timeline, timelineShells(s.Topics[0].Entries), p.topics[0].Entries, cap, facts.Stream, facts.Inputs, topicItems(s.Items, "t"))
		want := collectTopicFactsTail(&s, cap)["t"].Timeline
		if !reflect.DeepEqual(got.Anchors, want.Anchors) || !reflect.DeepEqual(got.Spans, want.Spans) {
			t.Fatalf("cap %d: retargetTimeline != liveAnchors\ngot  %+v\nwant %+v", cap, got, want)
		}
	}

	// Rendered live part holds 1 fold [e3 e4 e5] with owner-input header above it.
	view := BuildView(&s, ViewInput{Layout: LayoutFull, ReplyID: "r", Location: time.UTC})
	live, held := timelineRows(view.Topics[0])
	if len(live) != 3 || live[0].Key != "e3" || live[2].Key != "e5" {
		t.Fatalf("live rows = %d (first=%q), want [e3 e4 e5]", len(live), live[0].Key)
	}
	if len(held) != 2 || held[0].Key != "e1" || held[1].Key != "e2" {
		t.Fatalf("held rows = %d, want [e1 e2]", len(held))
	}
	out := markup(render(t, view))
	liveHTML := regexp.MustCompile(`(?s)<template data-history-gap>.*?</template>`).ReplaceAllString(out, "")
	wantAll(t, liveHTML, `class="owner-input"`, `owner reply`, `data-key="system:e3"`, `data-count="3"`)
	wantNone(t, liveHTML, `hidden on unchanged`, `id="e2"`)
}

func TestContiguousFoldableTailCrossTopicIncrementalParity(t *testing.T) {
	t0 := stateNow
	mkAt := func(m int) string { return t0.Add(time.Duration(m) * time.Minute).Format(time.RFC3339Nano) }
	initState := State{
		Seq:          4,
		EntrySeq:     6,
		PanelCounter: 1,
		LoadedAt:     "2027-01-02T00:00:00.000Z",
		Topics: []TopicDoc{
			{
				Name: "a",
				Entries: []Entry{
					{ID: "e1", Seq: 1, Kind: EntryPanel, PanelID: "p1", PanelName: "ctx", Text: "panel", At: mkAt(1)},
					{ID: "e2", Seq: 2, Kind: EntryAgent, Text: "log 2", At: mkAt(2)},
					{ID: "e3", Seq: 3, Kind: EntryAgent, Text: "log 3", At: mkAt(3)},
					{ID: "e4", Seq: 4, Kind: EntrySystem, Text: "sys 4", At: mkAt(4)},
				},
			},
			{
				Name: "c",
				Entries: []Entry{
					// Foreign-item-only chip header for Seq 3 (invisible on topic "a").
					{ID: "e5", Seq: 3, Kind: EntrySystem, Text: "topic c batch 3", At: mkAt(3),
						Inputs: json.RawMessage(`[{"inbox_id":"foreign3","chip_ids":["999"]}]`)},
				},
			},
			{
				Name: "b",
				Entries: []Entry{
					{ID: "e6", Seq: 1, Kind: EntrySystem, Text: "topic b init", At: mkAt(1)},
				},
			},
		},
	}

	assertParity := func(t *testing.T, label string, dir string, b **BoardDB, wantAnchored, wantGap []string) {
		t.Helper()
		p, _, held, err := (*b).DisplayProjectionErr()
		if err != nil {
			t.Fatal(err)
		}
		cur := (*b).State()
		assertDBProjection(t, p, cur, held)
		full := collectTopicFacts(cur)["a"].Timeline
		var got timelineFacts
		for _, dt := range p.topics {
			if dt.Metadata.Name == "a" {
				got = dt.Facts.Timeline
			}
		}
		if !reflect.DeepEqual(got.Anchors, full.Anchors) || !reflect.DeepEqual(got.Spans, full.Spans) {
			t.Fatalf("%s: incremental timeline != full rebuild\ngot  %+v\nwant %+v", label, got, full)
		}
		for _, id := range wantAnchored {
			if !got.Anchors[id] {
				t.Fatalf("%s: expected %s anchored, got %v", label, id, got.Anchors)
			}
		}
		for _, id := range wantGap {
			if got.Anchors[id] {
				t.Fatalf("%s: expected %s in gap, got %v", label, id, got.Anchors)
			}
		}
		// Close and reopen cold to verify persisted summary matches without rebuild.
		if err := (*b).Close(); err != nil {
			t.Fatal(err)
		}
		var obs displayObserver
		reopened := openTestBoardDB(t, dir, nil, obs.options())
		if reopened.full || obs.count("display-summary-rebuild") != 0 {
			t.Fatalf("%s: cold reopen rebuilt persisted summary", label)
		}
		cp, _, cheld, err := reopened.DisplayProjectionErr()
		if err != nil {
			t.Fatal(err)
		}
		assertDBProjection(t, cp, cur, cheld)
		var cold timelineFacts
		for _, dt := range cp.topics {
			if dt.Metadata.Name == "a" {
				cold = dt.Facts.Timeline
			}
		}
		if !reflect.DeepEqual(cold.Anchors, full.Anchors) || !reflect.DeepEqual(cold.Spans, full.Spans) {
			t.Fatalf("%s: cold reopen timeline != full rebuild\ngot  %+v\nwant %+v", label, cold, full)
		}
		*b = reopened
	}

	dir := createDisplayDB(t, initState)
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	// Initially no input header on Seq 3: e2, e3, e4 all coalesce live.
	assertParity(t, "initial", dir, &b, []string{"e2", "e3", "e4"}, []string{"e1"})

	// (a) Append cross-topic input header for Seq 3 on topic "b" -> refreshCrossDirtyLocked
	// must retarget untouched topic "a" so e2 drops to gap and [e3, e4] stays live.
	if err := b.Update(func(st *State) error {
		st.EntrySeq++
		doc := folderDoc(st, "b")
		doc.Entries = append(doc.Entries, Entry{
			ID:     fmt.Sprintf("e%d", st.EntrySeq),
			Seq:    3,
			Kind:   EntrySystem,
			Text:   "cross-topic batch 3",
			At:     mkAt(6),
			Inputs: json.RawMessage(`[{"inbox_id":"cross3","sent_at":1764288000000,"excerpt":"cross input"}]`),
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertParity(t, "cross-dirty-add", dir, &b, []string{"e3", "e4"}, []string{"e1", "e2"})

	// (b) Append a new entry to topic "a" (Seq 5) while cross-topic Seq 3 header
	// lives on topic "b" -> buildBoardDisplayWithFacts must thread inputs[0] before
	// computing anchors/spans for changed topic "a".
	if err := b.Update(func(st *State) error {
		st.Seq = 5
		st.EntrySeq++
		doc := folderDoc(st, "a")
		doc.Entries = append(doc.Entries, Entry{
			ID:   fmt.Sprintf("e%d", st.EntrySeq),
			Seq:  5,
			Kind: EntrySystem,
			Text: "sys 5",
			At:   mkAt(7),
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertParity(t, "changed-topic-with-cross-input", dir, &b, []string{"e3", "e4", "e8"}, []string{"e1", "e2"})

	// (c) Structural reorder moving "c" after "b" changes the Seq 3 winner from
	// "b"'s visible excerpt to "c"'s foreign-chip-only header ->
	// prepareRestructuredDisplayLocked + refreshCrossDirtyLocked must widen "a" back to [e2..e8].
	if err := b.Update(func(st *State) error {
		st.Topics[1], st.Topics[2] = st.Topics[2], st.Topics[1]
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	assertParity(t, "restructured-reorder-changes-cross-input", dir, &b, []string{"e2", "e3", "e4", "e8"}, []string{"e1"})

	// Cold-open cross-dirty assertion: refreshCrossDirtyLocked loads persisted
	// $tail:<dir> shells via tailShellsLocked once and caches TailRows so a
	// second cross-dirty batch performs 0 additional tail-shells-read calls.
	fullWork := b.State()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	var coldObs displayObserver
	coldDB := openTestBoardDB(t, dir, nil, coldObs.options())
	coldDB.mu.Lock()
	defer coldDB.mu.Unlock()
	if coldDB.display.Topics["a"].TailRows != nil {
		t.Fatal("cold-opened BoardDB unexpectedly preloaded TailRows")
	}
	if coldObs.count("tail-shells-read") != 0 {
		t.Fatalf("cold open tail-shells-read = %d, want 0", coldObs.count("tail-shells-read"))
	}
	priorA := coldDB.display.Topics["a"]
	next1 := &boardDisplayCache{Topics: map[string]*topicDisplaySummary{"a": priorA}}
	crossHeader := []inputHeader{{InboxID: "cold-cross3", SentAt: 1764288000000, Excerpt: "cold cross input"}}
	actual1 := coldDB.refreshCrossDirtyLocked(next1, fullWork, map[string]bool{"a": true}, func(seq int) ([]inputHeader, bool) {
		if seq == 3 {
			return crossHeader, true
		}
		return nil, false
	})
	if !actual1["a"] {
		t.Fatal("1st cold cross-dirty batch did not mark topic a dirty")
	}
	if coldObs.count("tail-shells-read") != 1 {
		t.Fatalf("1st cold cross-dirty tail-shells-read = %d, want 1", coldObs.count("tail-shells-read"))
	}
	if next1.Topics["a"].TailRows == nil || priorA.TailRows == nil {
		t.Fatal("refreshCrossDirtyLocked did not cache TailRows on summary and copy")
	}
	if !reflect.DeepEqual(next1.Topics["a"].TailRows, priorA.TailRows) {
		t.Fatal("copied TailRows differs from cached prior TailRows; writeBoardDisplay would rewrite $tail:<dir>")
	}
	if !next1.Topics["a"].Facts.Timeline.Anchors["e3"] || next1.Topics["a"].Facts.Timeline.Anchors["e2"] {
		t.Fatalf("1st cold cross-dirty anchors = %v, want e3 anchored and e2 in gap", next1.Topics["a"].Facts.Timeline.Anchors)
	}
	// 2nd cross-dirty batch on the same cached topic must do 0 additional tail-shells-read.
	next2 := &boardDisplayCache{Topics: map[string]*topicDisplaySummary{"a": next1.Topics["a"]}}
	actual2 := coldDB.refreshCrossDirtyLocked(next2, fullWork, map[string]bool{"a": true}, func(seq int) ([]inputHeader, bool) {
		return nil, false
	})
	if !actual2["a"] {
		t.Fatal("2nd cold cross-dirty batch did not mark topic a dirty")
	}
	if coldObs.count("tail-shells-read") != 1 {
		t.Fatalf("2nd cold cross-dirty tail-shells-read = %d, want 1 (0 additional)", coldObs.count("tail-shells-read"))
	}
	if !next2.Topics["a"].Facts.Timeline.Anchors["e2"] || !next2.Topics["a"].Facts.Timeline.Anchors["e3"] {
		t.Fatalf("2nd cold cross-dirty anchors = %v, want e2 and e3 anchored", next2.Topics["a"].Facts.Timeline.Anchors)
	}
}

func TestContiguousFoldableTailDisplayTailAndRangeCap(t *testing.T) {
	t0 := stateNow
	doc := TopicDoc{
		Name: "t",
		Entries: []Entry{
			{ID: "e1", Seq: 1, Kind: EntryPanel, PanelID: "p1", PanelName: "p", Text: "panel", At: t0.Format(time.RFC3339Nano)},
		},
	}
	for i := 2; i <= 261; i++ {
		kind := EntrySystem
		if i%5 == 0 {
			kind = EntryAgent
		}
		doc.Entries = append(doc.Entries, Entry{
			ID:   fmt.Sprintf("e%d", i),
			Seq:  i,
			Kind: kind,
			Text: fmt.Sprintf("event %d", i),
			At:   t0.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano),
		})
	}
	s := State{Seq: 261, EntrySeq: 261, PanelCounter: 1, Topics: []TopicDoc{doc}}
	view := BuildView(&s, ViewInput{Layout: LayoutFull, ReplyID: "r", Location: time.UTC})
	live, held := timelineRows(view.Topics[0])
	if len(live) != DisplayTail {
		t.Fatalf("live tail entries = %d, want DisplayTail (%d)", len(live), DisplayTail)
	}
	if len(held) != len(doc.Entries)-DisplayTail {
		t.Fatalf("held gap entries = %d, want %d", len(held), len(doc.Entries)-DisplayTail)
	}

	dir := createDisplayDB(t, s)
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	for _, req := range []int{RangeLimitMax, RangeLimitMax + 50} {
		tail, _, _, err := b.HistoryTopics([]string{"t"}, req)
		if err != nil {
			t.Fatal(err)
		}
		want := collectTopicFactsTail(&s, RangeLimitMax)["t"].Timeline
		got := tail.topics[0].Facts.Timeline
		if !reflect.DeepEqual(got.Anchors, want.Anchors) || !reflect.DeepEqual(got.Spans, want.Spans) {
			t.Fatalf("HistoryTopics(tail=%d) != collectTopicFactsTail(%d)", req, RangeLimitMax)
		}
		if len(got.Anchors) != RangeLimitMax {
			t.Fatalf("HistoryTopics(tail=%d) anchored %d entries, want cap %d", req, len(got.Anchors), RangeLimitMax)
		}
	}
}

func TestSingleEventSystemInlineSummaryAllKinds(t *testing.T) {
	t0 := stateNow
	mkAt := func(m int) string { return t0.Add(time.Duration(m) * time.Minute).Format(time.RFC3339Nano) }
	longText := strings.Repeat("summary 雪 ", 40)
	answeredAt := mkAt(50)

	items := []Item{
		{ID: 1, Topic: "t", Class: ClassPolicy, Status: StatusOpen, Title: "Choose <plan>", Options: []string{"Alpha", "Beta"}},
		{ID: 2, Topic: "t", Class: ClassPolicy, Status: StatusAnswered, Title: "Approved pick", Options: []string{"Alpha", "Beta"}, Answer: "a", AnswerQuote: "go alpha", AnsweredAt: answeredAt},
		{ID: 3, Topic: "t", Class: ClassTechnical, Status: StatusAssumed, Title: "Assumed rule", Answer: "use cache"},
		{ID: 4, Topic: "t", Class: ClassTechnical, Status: StatusWithdrawn, Title: "Dropped check"},
		{ID: 5, Topic: "t", Class: ClassPolicy, Status: StatusCommented, Title: "Commented item", AnswerQuote: "needs & detail"},
	}

	var entries []Entry
	seq := 0
	nextID := func() string {
		seq++
		return fmt.Sprintf("e%d", seq)
	}
	reply := func(label string) {
		id := nextID()
		entries = append(entries, Entry{ID: id, Seq: seq, Kind: EntryAgent, Role: EntryRoleReply, Text: "reply " + label, At: mkAt(seq)})
	}
	addSys := func(e Entry) string {
		id := nextID()
		e.ID, e.Seq, e.Kind, e.At = id, seq, EntrySystem, mkAt(seq)
		entries = append(entries, e)
		return id
	}

	reply("start")
	idState := addSys(Entry{Text: "State -> researching", TopicState: json.RawMessage(`{"value":"researching"}`)})
	reply("r1")
	idWaiting := addSys(Entry{Text: "Waiting on: owner", WaitingOn: json.RawMessage(`{"targets":["owner"]}`)})
	reply("r2")
	idAgentEv := addSys(Entry{Text: "Agent spawned: worker-1", AgentEvent: json.RawMessage(`{"kind":"spawn","reply_id":"abc"}`)})
	reply("r3")
	idRelation := addSys(Entry{Text: "Related topic: auth", TopicRelation: json.RawMessage(`{"topic":"auth","role":"depends"}`)})
	reply("r4")
	idNotice := addSys(Entry{Text: "Notice: mirror synced", BoardNotice: json.RawMessage(`{"kind":"sync"}`)})
	reply("r5")
	idUnblocked := addSys(Entry{Text: "Unblocked: ready to proceed", UnblockedReceipt: json.RawMessage(`{"from":"dep"}`)})
	reply("r6")
	idAsk := addSys(Entry{ItemID: 1, Text: "Item {{1}} added [policy]."})
	reply("r7")
	idAnswer := addSys(Entry{ItemID: 2, Text: "Item {{2}} answered [policy]: a", AnswerSentAt: t0.Add(50 * time.Minute).UnixMilli()})
	reply("r8")
	idAssumed := addSys(Entry{ItemID: 3, Text: "Item {{3}} assumed [technical]: use cache"})
	reply("r9")
	idWithdrawn := addSys(Entry{ItemID: 4, Text: "Item {{4}} withdrawn [technical]."})
	reply("r10")
	idCommented := addSys(Entry{ItemID: 5, Text: `Item {{5}} user commented [policy], lead's move; owner quote: "needs & detail"`})
	reply("r11")
	idPlainEscape := addSys(Entry{Text: `Plain <script>&"quote" ` + longText})
	reply("r12")
	idEmpty := addSys(Entry{Text: "   "})
	reply("r13")
	// 2-event system-only fold: must keep count prefix + empty-log note.
	idTwoSys := addSys(Entry{Text: "first of two"})
	addSys(Entry{Text: "second of two"})
	reply("r14")
	// 1-event log fold: must keep count prefix + log preview.
	idOneLog := nextID()
	entries = append(entries, Entry{ID: idOneLog, Seq: seq, Kind: EntryAgent, Text: "solo agent log", At: mkAt(seq)})

	s := State{Seq: seq, EntrySeq: seq, Counter: len(items), Topics: []TopicDoc{{Name: "t", Entries: entries}}, Items: items}

	foldSlice := func(t *testing.T, page, key string) string {
		t.Helper()
		marker := `<details class="system-run wb-lfold" data-key="system:` + key + `"`
		start := strings.Index(page, marker)
		if start < 0 {
			t.Fatalf("missing fold %s in page", key)
		}
		rest := page[start:]
		// Fold summary ends at </summary>; grab the whole <details>...</details> up to next timeline-row.
		end := strings.Index(rest, `</div><div class="timeline-row"`)
		if end < 0 {
			end = len(rest)
		}
		return rest[:end]
	}
	extractSpan := func(t *testing.T, frag, pattern string) string {
		t.Helper()
		m := regexp.MustCompile(pattern).FindStringSubmatch(frag)
		if m == nil {
			t.Fatalf("pattern %s not found in:\n%.500s", pattern, frag)
		}
		return html.UnescapeString(m[1])
	}

	view := BuildView(&s, ViewInput{Layout: LayoutFull, ReplyID: "r", Location: time.UTC})
	page := markup(render(t, view))

	// Check every 1-event system-only kind omits count prefix and renders its inline summary.
	singleTextCases := []struct {
		name, id, wantSubstr string
		checkDataFoldPreview bool
	}{
		{"TopicState", idState, "State -> researching", false},
		{"WaitingOn", idWaiting, "Waiting on: owner", false},
		{"AgentEvent", idAgentEv, "Agent spawned: worker-1", false},
		{"TopicRelation", idRelation, "Related topic: auth", false},
		{"BoardNotice", idNotice, "Notice: mirror synced", false},
		{"UnblockedReceipt", idUnblocked, "Unblocked: ready to proceed", false},
		{"ItemAsk", idAsk, "Item (01) added [policy].", true},
		{"OwnerAnswer", idAnswer, "Item (02) answered [policy]: a", true},
		{"AssumedCard", idAssumed, "Item (03) assumed [technical]: use cache", true},
		{"WithdrawnCard", idWithdrawn, "Item (04) withdrawn [technical].", true},
		{"CommentedCard", idCommented, "(05) · Commented: needs & detail", true},
		{"PlainEscapedLong", idPlainEscape, `Plain <script>&"quote" summary 雪 `, false},
	}
	for _, tc := range singleTextCases {
		t.Run(tc.name, func(t *testing.T) {
			frag := foldSlice(t, page, tc.id)
			wantAll(t, frag,
				`data-history-anchor="`+tc.id+`"`,
				`id="`+tc.id+`"`,
				`<span class="lbl"><span class="wb-range-at"`,
				`<span class="wb-fpv">`,
			)
			wantNone(t, frag, `1 events`, `wb-fpv-none`, `System events only`)
			pv := extractSpan(t, frag, `<span class="wb-fpv">([^<]*)</span>`)
			if !strings.Contains(pv, tc.wantSubstr) {
				t.Fatalf("preview = %q, want substring %q", pv, tc.wantSubstr)
			}
			if tc.name == "PlainEscapedLong" {
				if strings.Contains(frag, `<script>`) {
					t.Fatal("unescaped <script> leaked into fold markup")
				}
				if n := len([]rune(pv)); n != foldPreviewRunes+1 || !strings.HasSuffix(pv, "…") {
					t.Fatalf("long preview not bounded to %d runes + ellipsis: len=%d %q", foldPreviewRunes, n, pv)
				}
			}
			if tc.name == "CommentedCard" && strings.Contains(frag, "user commented [") {
				t.Fatal("raw comment event leaked into fold markup or data-fold-preview")
			}
			if tc.checkDataFoldPreview {
				attr := extractSpan(t, frag, `data-fold-preview="([^"]*)"`)
				if attr != pv {
					t.Fatalf("data-fold-preview = %q, want exact match with SSR Preview() %q", attr, pv)
				}
			}
		})
	}

	// Empty summary falls back to js.wb.fold.empty (never blank) in both en and ko.
	emptyEn := foldSlice(t, page, idEmpty)
	wantAll(t, emptyEn,
		`<span class="lbl"><span class="wb-range-at"`,
		`<span class="wb-fpv wb-fpv-none">System events only</span>`,
	)
	wantNone(t, emptyEn, `1 events`)

	koView := BuildView(&s, ViewInput{Layout: LayoutFull, ReplyID: "r", Location: time.UTC})
	koView.Lang = "ko"
	koPage := markup(render(t, koView))
	emptyKo := foldSlice(t, koPage, idEmpty)
	wantAll(t, emptyKo,
		`<span class="lbl"><span class="wb-range-at"`,
		`<span class="wb-fpv wb-fpv-none">시스템 이벤트만 있음</span>`,
	)
	wantNone(t, emptyKo, `이벤트 1건`)

	// 2-event system-only fold keeps count prefix and empty-log note.
	twoSys := foldSlice(t, page, idTwoSys)
	wantAll(t, twoSys,
		`<span class="lbl">2 events · <span class="wb-range-at"`,
		`<span class="wb-fpv wb-fpv-none">System events only</span>`,
	)

	// 1-event log fold keeps count prefix and log preview.
	oneLog := foldSlice(t, page, idOneLog)
	wantAll(t, oneLog,
		`<span class="lbl">1 events · <span class="wb-range-at"`,
		`<span class="wb-fpv">solo agent log</span>`,
	)

	// Board JSON legacy-template parity must pass on the same fixture.
	if _, _, err := ProjectBoard(view, BoardJSONReuse{}); err != nil {
		t.Fatalf("ProjectBoard failed: %v", err)
	}
}

func TestSingleEventSystemStubPreviewAndParity(t *testing.T) {
	t0 := stateNow
	mkAt := func(m int) string { return t0.Add(time.Duration(m) * time.Minute).Format(time.RFC3339Nano) }
	items := []Item{
		{ID: 1, Topic: "t", Class: ClassPolicy, Status: StatusAnswered, Title: "Stub pick", Options: []string{"Yes", "No"}, Answer: "a", AnsweredAt: mkAt(10)},
	}
	s := State{
		Seq:      12,
		EntrySeq: 12,
		Counter:  1,
		LoadedAt: "2027-01-02T00:00:00.000Z",
		Items:    items,
		Topics: []TopicDoc{{
			Name: "t",
			Entries: []Entry{
				{ID: "e1", Seq: 1, Kind: EntryAgent, Role: EntryRoleReply, Text: "r1", At: mkAt(1)},
				{ID: "e2", Seq: 2, Kind: EntrySystem, Text: "State -> researching", TopicState: json.RawMessage(`{"value":"researching"}`), At: mkAt(2)},
				{ID: "e3", Seq: 3, Kind: EntryAgent, Role: EntryRoleReply, Text: "r2", At: mkAt(3)},
				{ID: "e4", Seq: 4, Kind: EntrySystem, ItemID: 1, Text: "Item {{1}} answered [policy]: a", At: mkAt(4)},
				{ID: "e5", Seq: 5, Kind: EntryAgent, Role: EntryRoleReply, Text: "r3", At: mkAt(5)},
				{ID: "e6", Seq: 6, Kind: EntrySystem, Text: "   ", At: mkAt(6)},
				{ID: "e7", Seq: 7, Kind: EntryAgent, Role: EntryRoleReply, Text: "r4", At: mkAt(7)},
				{ID: "e8", Seq: 8, Kind: EntrySystem, Text: "two-a", At: mkAt(8)},
				{ID: "e9", Seq: 9, Kind: EntrySystem, Text: "two-b", At: mkAt(9)},
				{ID: "e10", Seq: 10, Kind: EntryAgent, Role: EntryRoleReply, Text: "r5", At: mkAt(10)},
			},
		}},
	}

	in := ViewInput{ReplyID: "fixture", Location: time.UTC}
	o := newStubOracle(t, &s, "t", in)
	b := openStubBoard(t, s, false, BoardDBOptions{})

	// Walk all stubs and prove every stub matches its eager SSR row (including
	// data-preview and omitted count prefix on 1-event system-only stubs).
	pages := o.walk(t, b, in, 0, 50, false)
	byFirst := map[string]stubPart{}
	for _, page := range pages {
		for _, part := range page {
			if first := part.attrs["data-first"]; first != "" {
				byFirst[first] = part
			}
		}
	}

	if got := byFirst["e2"].attrs["data-preview"]; got != "State -> researching" {
		t.Fatalf("e2 1-event system stub data-preview = %q, want %q", got, "State -> researching")
	}
	if got := byFirst["e4"].attrs["data-preview"]; got != "Item (01) answered [policy]: a" {
		t.Fatalf("e4 1-event answer stub data-preview = %q, want %q", got, "Item (01) answered [policy]: a")
	}
	if got := byFirst["e6"].attrs["data-preview"]; got != "" {
		t.Fatalf("e6 empty 1-event system stub data-preview = %q, want empty", got)
	}
	if got := byFirst["e8"].attrs["data-preview"]; got != "" {
		t.Fatalf("e8 2-event system stub data-preview = %q, want empty", got)
	}

	// Verify rendered stub HTML directly for count-prefix omission and empty fallback.
	rows, _, _, err := b.TopicRangeStubs("t", 0, 50, false)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := RenderRangeRows(rows, in, "en")
	if err != nil {
		t.Fatal(err)
	}
	htmlOut := string(rendered)
	wantAll(t, htmlOut,
		`data-first="e2" data-last="e2" data-count="1" data-log-count="0"`,
		`data-preview="State -&gt; researching"`,
		`<span class="wb-fpv">State -&gt; researching</span>`,
		`data-first="e4" data-last="e4" data-count="1" data-log-count="0"`,
		`data-preview="Item (01) answered [policy]: a"`,
		`data-first="e6" data-last="e6" data-count="1" data-log-count="0"`,
		`data-first="e8" data-last="e9" data-count="2" data-log-count="0"`,
		`<span class="lbl">2 events · <span class="wb-range-at"`,
	)
	wantNone(t, htmlOut, `<span class="lbl">1 events · `)
}
