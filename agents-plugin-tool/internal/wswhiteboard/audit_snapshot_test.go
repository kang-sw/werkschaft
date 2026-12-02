package wswhiteboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func readAudit(t *testing.T, b *BoardDB, topic string) auditDocument {
	t.Helper()
	data, revision, err := b.AuditSnapshot(topic)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(data) {
		t.Fatal("invalid UTF-8")
	}
	var doc auditDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if revision != doc.Revision || revision != uint64(b.generation) {
		t.Fatalf("revision mismatch: %d %+v", revision, doc)
	}
	if !strings.Contains(doc.Trust, "Untrusted board content") {
		t.Fatal("missing trust boundary")
	}
	return doc
}

// A bare BoardDB has no SQL handle and no store to reopen: the snapshot must
// work solely from this memory authority, without initializing persistence.
func TestAuditSnapshotFullMemoryOnly(t *testing.T) {
	s := &State{Labels: map[string]string{"work": "Work"}, Topics: []TopicDoc{{Name: "work"}, {Name: "closed"}}, ClosedTopics: []string{"closed"}}
	for i := 1; i <= 40; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: "context"})
	}
	s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e41", Kind: EntrySystem, ItemID: 1, Text: "asked"}, Entry{ID: "e42", Kind: EntryPanel, PanelID: "p1", Recap: "recap", Text: "secret full panel body"})
	for i := 1; i <= 100; i++ {
		s.Items = append(s.Items, Item{ID: i, Topic: "work", Class: ClassPolicy, Title: "Choice", Status: StatusOpen, Rationale: "because", Recommendation: "a"})
	}
	b := &BoardDB{state: s, generation: 7}
	doc := readAudit(t, b, "")
	if doc.Mode != "full" || len(doc.Topics) != 1 || doc.Topics[0].Name != "work" || len(doc.Topics[0].Items) != 100 {
		t.Fatalf("lost topics/items: %+v", doc)
	}
	topic := doc.Topics[0]
	if len(topic.Logs) != 15 || topic.Logs[0].ID != "e27" || topic.OmittedLogs != 26 || !doc.Truncated {
		t.Fatalf("log window: %+v", topic.Logs)
	}
	if len(topic.Items[0].Evidence) != 1 || topic.Items[0].Evidence[0] != "e41" || topic.Items[0].Rationale != "because" {
		t.Fatal("lost causality")
	}
	if len(topic.Panels) != 1 || topic.Panels[0].Text != "recap" || topic.StatePanel != nil {
		t.Fatal("panel recap")
	}
	if s.Topics[0].Entries[0].ID != "e1" || len(s.Items) != 100 || b.generation != 7 {
		t.Fatal("mutated authority")
	}
}

func TestAuditSnapshotFocusedBoundsAndRecentAnswers(t *testing.T) {
	s := &State{Labels: map[string]string{"work": "Work"}, Topics: []TopicDoc{{Name: "work"}}}
	for i := 1; i <= 60; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: strings.Repeat("界", 300)})
	}
	s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e61", Kind: EntryPanel, PanelID: "p1", PanelName: "state", Text: "old"}, Entry{ID: "e62", Kind: EntryPanel, PanelID: "p1", PanelName: "state", Text: strings.Repeat("界", 3000), Recap: "latest"})
	s.Items = append(s.Items, Item{ID: 1, Topic: "work", Status: StatusOpen, Title: strings.Repeat("界", 300)})
	for i := 2; i <= 23; i++ {
		s.Items = append(s.Items, Item{ID: i, Topic: "work", Status: StatusAnswered, Settled: i, Answer: "yes"})
	}
	b := &BoardDB{state: s, generation: 9}
	doc := readAudit(t, b, "Work")
	topic := doc.Topics[0]
	if doc.Mode != "focused" || !doc.Truncated || len(topic.Logs) != 50 || topic.Logs[0].ID != "e11" || topic.OmittedLogs != 10 || len(topic.Items) != 21 || topic.OmittedAnswered != 2 {
		t.Fatalf("focused selection: %+v", doc)
	}
	if topic.Items[1].ID != 4 || topic.Items[0].Title != s.Items[0].Title || topic.Logs[0].Text != strings.Repeat("界", 300) {
		t.Fatal("focused item/log text clipped")
	}
	if topic.StatePanel == nil || topic.StatePanel.ID != "e62" || !strings.HasSuffix(topic.StatePanel.Text, "[truncated]") || len(topic.StatePanel.Text) > 8192+20 {
		t.Fatal("focused state panel bound")
	}
	if len(topic.Panels) != 1 || topic.Panels[0].Text != "latest" {
		t.Fatal("old panel version retained")
	}
}

// A normal Korean topic arrives whole: no clipped log, item or panel, so the
// audit may draw closure conclusions from it.
func TestAuditSnapshotFocusedKoreanUntruncated(t *testing.T) {
	line := strings.Repeat("배포 파이프라인 수정 완료, 리뷰 반영 후 병합했습니다. ", 20) // ~1.4KB UTF-8
	s := &State{Topics: []TopicDoc{{Name: "배포"}}}
	for i := 1; i <= 30; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: line})
	}
	s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e31", Kind: EntryPanel, PanelID: "p1", PanelName: "state", Recap: "요약", Text: strings.Repeat("상태 본문 ", 400)})
	s.Items = []Item{{ID: 1, Topic: "배포", Status: StatusOpen, Title: "롤백 전략을 정할까요?", Rationale: strings.Repeat("근거 ", 140)}, {ID: 2, Topic: "배포", Status: StatusAnswered, Settled: 1, Answer: strings.Repeat("답변 ", 140)}}
	doc := readAudit(t, &BoardDB{state: s, generation: 2}, "배포")
	topic := doc.Topics[0]
	if doc.Truncated || topic.OmittedLogs != 0 || len(topic.Logs) != 30 || len(topic.Items) != 2 {
		t.Fatalf("focused topic marked truncated: %+v", doc)
	}
	for _, l := range topic.Logs {
		if l.Text != line {
			t.Fatalf("log %s clipped to %d bytes", l.ID, len(l.Text))
		}
	}
	if topic.Items[0].Rationale != s.Items[0].Rationale || topic.Items[1].Answer != s.Items[1].Answer || topic.StatePanel.Text != s.Topics[0].Entries[30].Text {
		t.Fatal("item or state panel clipped")
	}
}

// A pathological topic keeps its newest logs whole and drops the oldest.
func TestAuditSnapshotFocusedCeilingDropsOldestLogs(t *testing.T) {
	s := &State{Topics: []TopicDoc{{Name: "big"}}}
	for i := 1; i <= 60; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: strings.Repeat("가", 1300)})
	}
	b := &BoardDB{state: s, generation: 1}
	data, _, err := b.AuditSnapshot("big")
	if err != nil || len(data) > focusedAuditCeiling {
		t.Fatalf("ceiling: %d %v", len(data), err)
	}
	topic := readAudit(t, b, "big").Topics[0]
	if topic.Logs[len(topic.Logs)-1].ID != "e60" || topic.OmittedLogs != 60-len(topic.Logs) || len(topic.Logs) < 10 {
		t.Fatalf("window: %d logs, omitted %d", len(topic.Logs), topic.OmittedLogs)
	}
	for _, l := range topic.Logs {
		if l.Text != strings.Repeat("가", 1300) {
			t.Fatalf("retained log %s chopped to %d bytes", l.ID, len(l.Text))
		}
	}
}

func heavyAuditState(topic string, items, panels int) *State {
	s := &State{Topics: []TopicDoc{{Name: topic}}}
	for i := 1; i <= items; i++ {
		s.Items = append(s.Items, Item{ID: i, Topic: topic, Status: StatusOpen, Title: strings.Repeat("t", 1500), Rationale: strings.Repeat("r", 1500), Recommendation: strings.Repeat("c", 1500)})
	}
	for i := 1; i <= panels; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", 100+i), Kind: EntryPanel, PanelID: fmt.Sprintf("p%d", i), PanelName: fmt.Sprintf("panel%d", i), Recap: strings.Repeat("p", 1500)})
	}
	return s
}

// Metadata pressure forces tier 2 but must not fragment retained logs.
func TestAuditSnapshotFocusedTier2KeepsLogWhole(t *testing.T) {
	s := heavyAuditState("w", 36, 0)
	log := strings.Repeat("a", 3000)
	s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e1", Kind: EntryAgent, Text: log})
	b := &BoardDB{state: s, generation: 1}
	data, _, err := b.AuditSnapshot("w")
	if err != nil || len(data) > focusedAuditCeiling {
		t.Fatalf("ceiling: %d %v", len(data), err)
	}
	topic := readAudit(t, b, "w").Topics[0]
	if len(topic.Logs) != 1 || topic.Logs[0].Text != log {
		t.Fatalf("log fragmented or dropped: %d logs", len(topic.Logs))
	}
}

func TestAuditSnapshotCeilingsEnforcedWithHeavyMetadata(t *testing.T) {
	for _, tc := range []struct {
		topic   string
		ceiling int
	}{{"w", focusedAuditCeiling}, {"", fullAuditBudget}} {
		s := heavyAuditState("w", 300, 40)
		for i := 1; i <= 30; i++ {
			s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: strings.Repeat("l", 3000)})
		}
		b := &BoardDB{state: s, generation: 1}
		data, _, err := b.AuditSnapshot(tc.topic)
		if err != nil || len(data) > tc.ceiling {
			t.Fatalf("%q: ceiling %d exceeded: %d %v", tc.topic, tc.ceiling, len(data), err)
		}
		doc := readAudit(t, b, tc.topic)
		if !doc.Truncated || len(doc.Topics) != 1 {
			t.Fatalf("%q: truncated=%v topics=%d", tc.topic, doc.Truncated, len(doc.Topics))
		}
	}
}

func TestAuditSnapshotTopicErrorsAndEmptyBoard(t *testing.T) {
	b := &BoardDB{generation: 3}
	if doc := readAudit(t, b, ""); len(doc.Topics) != 0 {
		t.Fatal("nonempty board")
	}
	if _, rev, err := b.AuditSnapshot("missing"); !errors.Is(err, ErrAuditTopicNotFound) || rev != 3 {
		t.Fatalf("missing: %d %v", rev, err)
	}
	b.state = &State{Topics: []TopicDoc{{Name: "closed"}}, ClosedTopics: []string{"closed"}}
	if _, _, err := b.AuditSnapshot("closed"); !errors.Is(err, ErrAuditTopicClosed) {
		t.Fatal(err)
	}
	b.closed = true
	if _, _, err := b.AuditSnapshot(""); !errors.Is(err, ErrAuditBoardClosed) {
		t.Fatal(err)
	}
}

func TestAuditSnapshotStateAndWaitingEvidence(t *testing.T) {
	s := &State{Topics: []TopicDoc{{Name: "work", Entries: []Entry{
		{ID: "e1", At: "2026-12-02T00:00:00Z", Kind: EntrySystem, TopicState: json.RawMessage(`{"v":1,"op":"set","value":"waiting"}`)},
		{ID: "e2", Kind: EntrySystem, WaitingOn: waitingPayload([]string{"owner"})},
	}}}}
	b := &BoardDB{state: s, generation: 1}
	doc := readAudit(t, b, "")
	topic := doc.Topics[0]
	if topic.State != StateWaiting || topic.StateEntry != "e1" || topic.OnEntry != "e2" || len(topic.On) != 1 || topic.On[0] != "owner" {
		t.Fatalf("state authority: %+v", topic)
	}
	if len(topic.Logs) != 2 || !strings.Contains(topic.Logs[0].TopicState, `"value":"waiting"`) || !strings.Contains(topic.Logs[1].WaitingOn, `"owner"`) {
		t.Fatalf("missing structural causality: %+v", topic.Logs)
	}

}

func TestAuditSnapshotFullPerTopicHistoryAndBudget(t *testing.T) {
	s := &State{}
	// Both a quieter topic and the recently noisy topic keep their own history.
	for ti, name := range []string{"quiet", "busy"} {
		d := TopicDoc{Name: name}
		for i := 1; i <= 20; i++ {
			d.Entries = append(d.Entries, Entry{ID: fmt.Sprintf("e%d", ti*30+i), Kind: EntryAgent, At: "2026-12-02T00:00:00Z", Text: strings.Repeat("Useful context. ", 12)})
		}
		d.Entries = append(d.Entries, Entry{ID: fmt.Sprintf("e%d", ti*30+21), Kind: EntryPanel, PanelID: fmt.Sprintf("p%d", ti+1), PanelName: "state", Recap: "Current work recap", Text: "large payload excluded"})
		s.Topics = append(s.Topics, d)
		s.Items = append(s.Items, Item{ID: ti + 1, Topic: name, Class: ClassPolicy, Title: "Choose the implementation approach", Status: StatusOpen, Rationale: "The approaches have different costs.", Recommendation: "Use the smaller change."})
	}
	b := &BoardDB{state: s, generation: 4}
	data, _, err := b.AuditSnapshot("")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > fullAuditBudget {
		t.Fatalf("typical board exceeds budget: %d", len(data))
	}
	doc := readAudit(t, b, "")
	if len(doc.Topics) != 2 || !doc.Truncated {
		t.Fatalf("budget selection: %+v", doc)
	}
	for _, topic := range doc.Topics {
		if len(topic.Logs) != 15 || topic.OmittedLogs != 5 || len(topic.Items) != 1 || topic.Items[0].Title != "Choose the implementation approach" || topic.Logs[0].Text != strings.Repeat("Useful context. ", 12) {
			t.Fatalf("lost per-topic context: %+v", topic)
		}
	}
}

// Over budget, a full board keeps fewer logs per topic but each one readable;
// the former 24-byte shredding tier is gone.
func TestAuditSnapshotFullShrinksByLogCount(t *testing.T) {
	line := strings.Repeat("한", 300) // 900B Korean log, under the 1000B cap
	build := func(topics int, text string) *BoardDB {
		s := &State{}
		for ti := 0; ti < topics; ti++ {
			d := TopicDoc{Name: fmt.Sprintf("t%02d", ti)}
			for i := 1; i <= 20; i++ {
				d.Entries = append(d.Entries, Entry{ID: fmt.Sprintf("e%d", ti*100+i), Kind: EntryAgent, Text: text})
			}
			s.Topics = append(s.Topics, d)
		}
		return &BoardDB{state: s, generation: 1}
	}
	b := build(10, line)
	data, _, _ := b.AuditSnapshot("")
	doc := readAudit(t, b, "")
	if len(data) > fullAuditBudget || !doc.Truncated {
		t.Fatalf("budget: %d", len(data))
	}
	for _, topic := range doc.Topics {
		if len(topic.Logs) != 2 || topic.OmittedLogs != 18 || topic.Logs[0].Text != line || topic.Logs[1].Text != line {
			t.Fatalf("topic %s: %d logs, omitted %d", topic.Name, len(topic.Logs), topic.OmittedLogs)
		}
	}
	// Even a very large board keeps at least 400 bytes of every retained line.
	b = build(30, strings.Repeat("한", 500))
	for _, topic := range readAudit(t, b, "").Topics {
		for _, l := range topic.Logs {
			if len(l.Text) < 400 {
				t.Fatalf("log %s shredded to %d bytes", l.ID, len(l.Text))
			}
		}
	}
}

func TestAuditSnapshotFullSmallBoardIsComplete(t *testing.T) {
	s := &State{Topics: []TopicDoc{{Name: "work", Entries: []Entry{{ID: "e1", Kind: EntryAgent, Text: strings.Repeat("완료 ", 140)}, {ID: "e2", Kind: EntryPanel, PanelID: "p1", Recap: "요약", Text: "본문"}}}}}
	s.Items = []Item{{ID: 1, Topic: "work", Status: StatusOpen, Title: "확인", Rationale: strings.Repeat("이유 ", 100)}}
	if doc := readAudit(t, &BoardDB{state: s, generation: 1}, ""); doc.Truncated || doc.Topics[0].Logs[0].Text != s.Topics[0].Entries[0].Text {
		t.Fatalf("small board marked truncated: %+v", doc)
	}
}
