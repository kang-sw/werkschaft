package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestOrderedAgentEntriesAndRelationsParity(t *testing.T) {
	// Empty topic.
	if got := orderedAgentEntries(TopicDoc{Name: "empty"}); got != nil {
		t.Fatalf("empty topic: got %v, want nil", got)
	}
	if got := topicAgentRelations(TopicDoc{Name: "empty"}); len(got) != 0 {
		t.Fatalf("empty agent relations: got %v, want empty", got)
	}
	if got := topicRelations(TopicDoc{Name: "empty"}); len(got) != 0 {
		t.Fatalf("empty topic relations: got %v, want empty", got)
	}

	// Log-only 500-entry topic allocates nothing.
	logOnly := TopicDoc{Name: "logs", Entries: make([]Entry, 500)}
	for i := range logOnly.Entries {
		kind := EntryAgent
		if i%2 == 0 {
			kind = EntrySystem
		}
		logOnly.Entries[i] = Entry{
			ID:   fmt.Sprintf("e%d", i+1),
			Kind: kind,
			Text: "plain log line",
		}
	}
	// Non-system entries carrying raw payloads must also be skipped.
	logOnly.Entries[10] = Entry{
		ID:            "e11",
		Kind:          EntryAgent,
		AgentEvent:    json.RawMessage(`{"v":1,"reply_id":"a1","kind":"add"}`),
		TopicRelation: json.RawMessage(`{"topic":"other","role":"ref"}`),
	}
	allocs := testing.AllocsPerRun(20, func() {
		if got := orderedAgentEntries(logOnly); got != nil {
			t.Fatalf("log-only topic: got %d entries, want nil", len(got))
		}
	})
	if allocs != 0 {
		t.Fatalf("log-only orderedAgentEntries allocated %v times, want 0", allocs)
	}

	// Sorted AgentEvent + TopicRelation entries preserve order without mutating doc.Entries.
	sortedDoc := TopicDoc{
		Name: "sorted",
		Entries: []Entry{
			{ID: "e1", Kind: EntrySystem, Text: "log 1"},
			{ID: "e2", Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"agentA","kind":"add","role":"worker"}`)},
			{ID: "e3", Kind: EntryAgent, Text: "agent line", AgentEvent: json.RawMessage(`{"v":1,"reply_id":"ignored","kind":"add"}`)},
			{ID: "e4", Kind: EntrySystem, TopicRelation: json.RawMessage(`{"topic":"topic-alpha","role":"source"}`)},
			{ID: "e4", Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"agentA","kind":"remove"}`)},
			{ID: "e7", Kind: EntrySystem, TopicRelation: json.RawMessage(`{"topic":"topic-beta","role":"dep"}`)},
			{ID: "e9", Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"agentB","kind":"add","role":"reviewer"}`)},
		},
	}
	sortedOrig := append([]Entry(nil), sortedDoc.Entries...)
	gotSorted := orderedAgentEntries(sortedDoc)
	if !reflect.DeepEqual(sortedDoc.Entries, sortedOrig) {
		t.Fatal("orderedAgentEntries mutated sorted doc.Entries")
	}
	wantSortedIDs := []string{"e2", "e4", "e4", "e7", "e9"}
	if len(gotSorted) != len(wantSortedIDs) {
		t.Fatalf("sorted len=%d, want %d", len(gotSorted), len(wantSortedIDs))
	}
	for i, id := range wantSortedIDs {
		if gotSorted[i].ID != id {
			t.Fatalf("sorted[%d].ID=%q, want %q", i, gotSorted[i].ID, id)
		}
	}
	if !bytesEqual(gotSorted[1].TopicRelation, sortedOrig[3].TopicRelation) ||
		!bytesEqual(gotSorted[2].AgentEvent, sortedOrig[4].AgentEvent) {
		t.Fatal("sorted equal-seq entries did not preserve input order")
	}
	if rel := topicAgentRelations(sortedDoc); !reflect.DeepEqual(rel, map[string]string{"agentB": "reviewer"}) {
		t.Fatalf("sorted topicAgentRelations=%v", rel)
	}
	if rels := topicRelations(sortedDoc); len(rels) != 2 || rels[0].Topic != "topic-alpha" || rels[1].Topic != "topic-beta" {
		t.Fatalf("sorted topicRelations=%+v", rels)
	}

	// Unsorted AgentEvent + TopicRelation entries with duplicate/equal seq stability.
	unsortedDoc := TopicDoc{
		Name: "unsorted",
		Entries: []Entry{
			{ID: "e10", Kind: EntrySystem, TopicRelation: json.RawMessage(`{"topic":"topic-a","role":"new"}`)},
			{ID: "e5", Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"agentX","kind":"add","role":"first"}`)},
			{ID: "e1", Kind: EntryAgent, Text: "ignored log"},
			{ID: "e5", Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"agentX","kind":"add","role":"second"}`)},
			{ID: "e2", Kind: EntrySystem, TopicRelation: json.RawMessage(`{"topic":"topic-a","role":"old"}`)},
			{ID: "e3", Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"agentY","kind":"add","role":"y"}`)},
			{ID: "bad", Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"agentZ","kind":"add","role":"z"}`)},
		},
	}
	unsortedOrig := append([]Entry(nil), unsortedDoc.Entries...)
	gotUnsorted := orderedAgentEntries(unsortedDoc)
	if !reflect.DeepEqual(unsortedDoc.Entries, unsortedOrig) {
		t.Fatal("orderedAgentEntries mutated unsorted doc.Entries")
	}
	wantUnsortedIDs := []string{"bad", "e2", "e3", "e5", "e5", "e10"}
	if len(gotUnsorted) != len(wantUnsortedIDs) {
		t.Fatalf("unsorted len=%d, want %d", len(gotUnsorted), len(wantUnsortedIDs))
	}
	for i, id := range wantUnsortedIDs {
		if gotUnsorted[i].ID != id {
			t.Fatalf("unsorted[%d].ID=%q, want %q", i, gotUnsorted[i].ID, id)
		}
	}
	// Duplicate e5 must keep "first" before "second", so final role is "second".
	if rel := topicAgentRelations(unsortedDoc); !reflect.DeepEqual(rel, map[string]string{
		"agentX": "second",
		"agentY": "y",
		"agentZ": "z",
	}) {
		t.Fatalf("unsorted topicAgentRelations=%v", rel)
	}
	// e2 ("old") must sort before e10 ("new"), so final role for topic-a is "new".
	if rels := topicRelations(unsortedDoc); len(rels) != 1 || rels[0].Topic != "topic-a" || rels[0].Role != "new" {
		t.Fatalf("unsorted topicRelations=%+v", rels)
	}
}

func bytesEqual(a, b []byte) bool {
	return string(a) == string(b)
}

func TestForEachTimelineEntryMatchesTimelineEntries(t *testing.T) {
	ev := func(id, kind string) EntryView {
		return EntryView{Entry: Entry{ID: id, Kind: kind, Text: id}}
	}
	tv := TopicView{
		Name: "iter",
		Older: []EntryPage{
			// Nearest older page first.
			{Count: 3, Runs: []EntryRun{
				{Entry: ev("e4", EntryPanel)},
				{Systems: []EntryView{ev("e5", EntrySystem), ev("e6", EntrySystem)}},
			}},
			// Oldest page last.
			{Count: 4, Runs: []EntryRun{
				{Entry: ev("item-1", "item")},
				{Systems: []EntryView{ev("e1", EntrySystem), ev("e2", EntrySystem)}},
				{Entry: ev("e3", EntryAgent)},
			}},
		},
		Stream: EntryPage{
			Count: 3,
			Runs: []EntryRun{
				{Systems: []EntryView{ev("e7", EntrySystem)}},
				{Entry: EntryView{Entry: Entry{ID: "e8", Kind: EntryAgent, Role: EntryRoleReply, Text: "e8"}}},
				{Entry: ev("e9", EntryAgent)},
			},
		},
	}

	var want []EntryView
	for i := len(tv.Older) - 1; i >= 0; i-- {
		want = append(want, timelineEntries(tv.Older[i])...)
	}
	want = append(want, timelineEntries(tv.Stream)...)

	var got []EntryView
	forEachTimelineEntry(tv, func(e EntryView) {
		got = append(got, e)
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("forEachTimelineEntry mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}

	// Empty TopicView yields zero entries.
	var empty []EntryView
	forEachTimelineEntry(TopicView{Name: "empty"}, func(e EntryView) {
		empty = append(empty, e)
	})
	if len(empty) != 0 {
		t.Fatalf("empty TopicView yielded %d entries", len(empty))
	}
}

func TestStreamAndTimelineViewFactsParity(t *testing.T) {
	base := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	ts := func(min int) string { return base.Add(time.Duration(min) * time.Minute).Format(time.RFC3339Nano) }

	// Log-only topic spanning multiple older pages: no latest panels, no items.
	logDoc := TopicDoc{Name: "log-topic"}
	totalLogs := HistoryWindow*2 + 12
	for i := 1; i <= totalLogs; i++ {
		kind := EntrySystem
		if i == totalLogs {
			kind = EntryAgent
		}
		logDoc.Entries = append(logDoc.Entries, Entry{
			ID:   fmt.Sprintf("e%d", i),
			Kind: kind,
			Text: fmt.Sprintf("line %d", i),
			At:   ts(i),
			Seq:  i,
		})
	}
	logFacts := collectStreamFacts(logDoc)
	latestLogs, streamLogs, olderLogs := streamViewFacts(logDoc, false, time.UTC, nil, logFacts)
	if latestLogs != nil {
		t.Fatalf("log-only latest panels: got %d, want nil", len(latestLogs))
	}
	if streamLogs.Count != HistoryWindow {
		t.Fatalf("stream count=%d, want %d", streamLogs.Count, HistoryWindow)
	}
	// Last entry is EntryAgent, preceded by 49 EntrySystem folded into one Systems run.
	if len(streamLogs.Runs) != 2 || len(streamLogs.Runs[0].Systems) != HistoryWindow-1 || streamLogs.Runs[1].Entry.Kind != EntryAgent {
		t.Fatalf("unexpected stream runs: len=%d firstSys=%d secondKind=%q", len(streamLogs.Runs), len(streamLogs.Runs[0].Systems), streamLogs.Runs[1].Entry.Kind)
	}
	wantOlder := (totalLogs - HistoryWindow + HistoryWindow - 1) / HistoryWindow
	if len(olderLogs) != wantOlder {
		t.Fatalf("older pages=%d, want %d", len(olderLogs), wantOlder)
	}
	if olderLogs[len(olderLogs)-1].Count != 12 {
		t.Fatalf("oldest page count=%d, want 12", olderLogs[len(olderLogs)-1].Count)
	}
	logTV := TopicView{Name: "log-topic", Stream: streamLogs, Older: olderLogs}
	parts, asks := timelineView(logTV, nil, nil, time.UTC, nil)
	if len(asks) != 0 || len(parts) == 0 {
		t.Fatalf("log-only timelineView: parts=%d asks=%d", len(parts), len(asks))
	}

	// Rich mixed topic: panel v1->v2->v3 (diffs on latest), embedded reply,
	// older pages, folded system events, eventless settled & open items, owner answer,
	// and an unrelated item from another topic.
	doc := TopicDoc{
		Name: "mixed",
		Entries: []Entry{
			{ID: "e1", Kind: EntrySystem, Text: "start", At: ts(1), Seq: 1},
			{ID: "e2", Kind: EntrySystem, Text: "step 2", At: ts(2), Seq: 1},
			{ID: "e3", Kind: EntryPanel, PanelID: "p1", PanelName: "plan", Text: "line one\nline two", At: ts(3), Seq: 1},
			{ID: "e4", Kind: EntrySystem, Text: "Item {{10}} added [policy]: Pick mode", ItemID: 10, At: ts(4), Seq: 2},
			{ID: "e5", Kind: EntrySystem, Text: "Item {{10}} answered [policy]: A", ItemID: 10, At: ts(5), Seq: 3},
			{ID: "e6", Kind: EntryPanel, PanelID: "p1", PanelName: "plan", Text: "line one\nline two v2", At: ts(6), Seq: 3},
			{ID: "e7", Kind: EntryAgent, Role: EntryRoleReply, ForPanel: "p1", ForEntry: "e6", Text: "reply to v2", At: ts(7), Seq: 3},
			{ID: "e8", Kind: EntryPanel, PanelID: "p1", PanelName: "plan", Text: "line one\nline three v3", At: ts(8), Seq: 4},
			{ID: "e9", Kind: EntryAgent, Role: EntryRoleReply, ForPanel: "p1", ForEntry: "e8", Text: "reply to v3", At: ts(9), Seq: 4},
			{ID: "e10", Kind: EntryAgent, Text: "final update", At: ts(10), Seq: 4},
		},
	}
	// Pad enough older system lines to force an older page.
	padded := make([]Entry, 0, HistoryWindow+len(doc.Entries))
	for i := 1; i <= HistoryWindow; i++ {
		padded = append(padded, Entry{
			ID:   fmt.Sprintf("e%d", i),
			Kind: EntrySystem,
			Text: fmt.Sprintf("pad %d", i),
			At:   ts(i),
			Seq:  1,
		})
	}
	offset := HistoryWindow
	for _, e := range doc.Entries {
		e.ID = fmt.Sprintf("e%d", offset+folderNumber(e.ID, "e"))
		if e.ForEntry != "" {
			e.ForEntry = fmt.Sprintf("e%d", offset+folderNumber(e.ForEntry, "e"))
		}
		padded = append(padded, e)
	}
	doc.Entries = padded

	items := []Item{
		{ID: 10, Topic: "mixed", Class: ClassPolicy, Title: "Pick mode", Status: StatusAnswered, Answer: "A", AnsweredAt: ts(offset + 5)},
		{ID: 11, Topic: "mixed", Class: ClassTechnical, Title: "Eventless settled", Status: StatusAnswered, Answer: "done"},
		{ID: 12, Topic: "mixed", Class: ClassPolicy, Title: "Eventless open", Status: StatusOpen},
		{ID: 99, Topic: "other", Class: ClassPolicy, Title: "Unrelated", Status: StatusOpen},
	}
	itemViews := []ItemView{
		{ID: 10, Class: ClassPolicy, Status: StatusAnswered, Title: "Pick mode", Answer: "A"},
		{ID: 11, Class: ClassTechnical, Status: StatusAnswered, Title: "Eventless settled", Answer: "done"},
	}
	facts := collectStreamFacts(doc)
	for _, iv := range itemViews {
		for _, e := range doc.Entries {
			if renderableEntry(e) && historyTransition(EntryView{Entry: e}, iv) {
				facts.Transitions[iv.ID] = e.ID
			}
		}
	}
	latest, stream, older := streamViewFacts(doc, false, time.UTC, itemViews, facts)
	if len(latest) != 1 {
		t.Fatalf("latest panels=%d, want 1", len(latest))
	}
	p := latest[0]
	if p.Version != 3 || p.Of != 3 || p.Historical || p.Open {
		t.Fatalf("unexpected latest panel metadata: %+v", p)
	}
	foundOpenInStream := false
	for _, e := range timelineEntries(stream) {
		if e.ID == p.ID && e.Open {
			foundOpenInStream = true
		}
	}
	if !foundOpenInStream {
		t.Fatalf("expected panel %s to be Open in stream", p.ID)
	}
	if p.Diff == nil {
		t.Fatal("expected latest panel diff from prior v2")
	}
	if p.PairedReply == nil || p.PairedReply.Text != "reply to v3" {
		t.Fatalf("unexpected PairedReply: %+v", p.PairedReply)
	}
	if len(older) == 0 {
		t.Fatal("expected at least one older page")
	}
	// Embedded replies must stay hidden from the top-level stream.
	for _, page := range append([]EntryPage{stream}, older...) {
		for _, e := range timelineEntries(page) {
			if e.IsReply() && (e.Text == "reply to v2" || e.Text == "reply to v3") {
				t.Fatalf("paired reply %q leaked into stream", e.Text)
			}
		}
	}

	tv := TopicView{Name: "mixed", Stream: stream, Older: older, PanelRecaps: latest}
	tlParts, tlAsks := timelineView(tv, items, nil, time.UTC, nil)
	if len(tlAsks) != 1 || len(tlAsks[0].Asks) != 1 || tlAsks[0].Asks[0].Item.ID != 12 {
		t.Fatalf("unexpected open asks: %+v", tlAsks)
	}
	foundSettledEventless := false
	foundAnswer := false
	for _, part := range tlParts {
		for _, row := range part.Rows {
			if row.Key == "item-11" && row.Item != nil && row.Item.ID == 11 {
				foundSettledEventless = true
			}
			for _, m := range row.Members {
				if m.Answer && m.Item != nil && m.Item.ID == 10 {
					foundAnswer = true
				}
			}
			if row.Answer && row.Item != nil && row.Item.ID == 10 {
				foundAnswer = true
			}
		}
	}
	if !foundSettledEventless {
		t.Fatal("missing eventless settled item-11 row")
	}
	if !foundAnswer {
		t.Fatal("missing owner answer row for item 10")
	}

	// Missing prior panel ID and missing embedded reply ID must not match zero-value entries.
	missingDoc := TopicDoc{
		Name: "missing",
		Entries: []Entry{
			{ID: "e2", Kind: EntryPanel, PanelID: "p1", PanelName: "plan", Text: "v2", At: ts(2), Seq: 1},
		},
	}
	missingFacts := streamFacts{
		Panels: map[string]panelFact{
			"p1": {Count: 2, Name: "plan", Latest: entryIdentity{ID: "e2", At: ts(2)}, Prior: entryIdentity{ID: "e1", At: ts(1)}},
		},
		Versions: map[string]panelVersionFact{
			"e2": {Version: 2, Prior: entryIdentity{ID: "e1", At: ts(1)}},
		},
		Embeds: map[string]string{
			"e2": "e99",
		},
	}
	missingLatest, _, _ := streamViewFacts(missingDoc, false, time.UTC, nil, missingFacts)
	if len(missingLatest) != 1 {
		t.Fatalf("missing facts latest=%d, want 1", len(missingLatest))
	}
	if missingLatest[0].Diff != nil {
		t.Fatalf("expected nil Diff when prior missing, got %+v", missingLatest[0].Diff)
	}
	if missingLatest[0].PairedReply != nil {
		t.Fatalf("expected nil PairedReply when embed missing, got %+v", missingLatest[0].PairedReply)
	}
}

func BenchmarkOrderedAgentEntries(b *testing.B) {
	doc := TopicDoc{Name: "bench-500", Entries: make([]Entry, 500)}
	for i := range doc.Entries {
		kind := EntryAgent
		if i%3 == 0 {
			kind = EntrySystem
		}
		doc.Entries[i] = Entry{
			ID:   fmt.Sprintf("e%d", i+1),
			Kind: kind,
			Text: "bench log entry payload text",
		}
	}
	doc.Entries[12] = Entry{ID: "e13", Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"a1","kind":"add","role":"worker"}`)}
	doc.Entries[140] = Entry{ID: "e141", Kind: EntrySystem, TopicRelation: json.RawMessage(`{"topic":"other-topic","role":"ref"}`)}
	doc.Entries[380] = Entry{ID: "e381", Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"a2","kind":"add","role":"reviewer"}`)}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := orderedAgentEntries(doc); len(got) != 3 {
			b.Fatalf("got %d entries, want 3", len(got))
		}
	}
}
