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
	if len(topic.Logs) != 15 || topic.Logs[0].ID != "e27" || !doc.Truncated {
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
	for i := 1; i <= 40; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: strings.Repeat("界", 300)})
	}
	s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e41", Kind: EntryPanel, PanelID: "p1", PanelName: "state", Text: "old"}, Entry{ID: "e42", Kind: EntryPanel, PanelID: "p1", PanelName: "state", Text: strings.Repeat("界", 3000), Recap: "latest"})
	s.Items = append(s.Items, Item{ID: 1, Topic: "work", Status: StatusOpen, Title: strings.Repeat("界", 300)})
	for i := 2; i <= 13; i++ {
		s.Items = append(s.Items, Item{ID: i, Topic: "work", Status: StatusAnswered, Settled: i, Answer: "yes"})
	}
	b := &BoardDB{state: s, generation: 9}
	doc := readAudit(t, b, "Work")
	topic := doc.Topics[0]
	if doc.Mode != "focused" || !doc.Truncated || len(topic.Logs) != 30 || topic.Logs[0].ID != "e11" || len(topic.Items) != 11 {
		t.Fatalf("focused selection: %+v", doc)
	}
	if topic.Items[1].ID != 4 || topic.StatePanel == nil || topic.StatePanel.ID != "e42" || !strings.HasSuffix(topic.StatePanel.Text, "[truncated]") || len(topic.StatePanel.Text) > 4120 {
		t.Fatal("focused body/answer bounds")
	}
	if len(topic.Panels) != 1 || topic.Panels[0].Text != "latest" {
		t.Fatal("old panel version retained")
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
	if len(data) > 6000 {
		t.Fatalf("typical board exceeds 6KB: %d", len(data))
	}
	doc := readAudit(t, b, "")
	if len(doc.Topics) != 2 || !doc.Truncated {
		t.Fatalf("budget selection: %+v", doc)
	}
	for _, topic := range doc.Topics {
		if len(topic.Logs) != 15 || len(topic.Items) != 1 || topic.Items[0].Title != "Choose the implementation approach" {
			t.Fatalf("lost per-topic context: %+v", topic)
		}
	}
}
