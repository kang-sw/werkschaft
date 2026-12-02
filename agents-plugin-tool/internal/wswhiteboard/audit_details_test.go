package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

type auditDetailsView struct {
	Revision  uint64        `json:"revision"`
	Details   []auditDetail `json:"details"`
	Truncated bool          `json:"truncated"`
}

func readDetails(t *testing.T, b *BoardDB, topic string, reqs ...AuditDetailRequest) auditDetailsView {
	t.Helper()
	data, revision, err := b.AuditDetails(topic, reqs)
	if err != nil {
		t.Fatal(err)
	}
	var doc auditDetailsView
	if err := json.Unmarshal(data, &doc); err != nil || doc.Revision != revision || len(doc.Details) != len(reqs) {
		t.Fatalf("details %s: %v", data, err)
	}
	return doc
}

func auditDetailBoard() *BoardDB {
	s := &State{Labels: map[string]string{"work": "작업"}, Topics: []TopicDoc{{Name: "work"}, {Name: "other"}, {Name: "done"}}, ClosedTopics: []string{"done"}}
	for i := 1; i <= 30; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: fmt.Sprintf("로그 %d: %s", i, strings.Repeat("검증 ", 100))})
	}
	s.Topics[0].Entries = append(s.Topics[0].Entries,
		Entry{ID: "e31", Kind: EntryPanel, PanelID: "p1", PanelName: "plan", Recap: "v1", Text: "첫 버전"},
		Entry{ID: "e32", Kind: EntryPanel, PanelID: "p1", PanelName: "plan", Recap: "v2", Text: strings.Repeat("계획 본문 ", 2000)})
	s.Topics[1].Entries = []Entry{{ID: "e40", Kind: EntryAgent, Text: "다른 토픽"}}
	s.Topics[2].Entries = []Entry{{ID: "e50", Kind: EntryAgent, Text: "닫힌 토픽"}}
	return &BoardDB{state: s, generation: 5}
}

func TestAuditDetailsVerbatimAndReadOnly(t *testing.T) {
	b := auditDetailBoard()
	before, _ := json.Marshal(b.state)
	doc := readDetails(t, b, "",
		AuditDetailRequest{Kind: "entry", ID: "e3"},
		AuditDetailRequest{Kind: "panel", ID: "e31"},
		AuditDetailRequest{Kind: "panel", ID: "p1"},
		AuditDetailRequest{Kind: "topic_logs", ID: "작업", Before: "e26"},
	)
	d := doc.Details
	if d[0].Topic != "work" || d[0].Error != "" || d[0].Entries[0].Text != b.state.Topics[0].Entries[2].Text {
		t.Fatalf("entry: %+v", d[0])
	}
	if d[1].Entries[0].ID != "e31" || d[1].Entries[0].Text != "첫 버전" {
		t.Fatalf("exact panel version: %+v", d[1])
	}
	// The latest p1 body (~14KB) is capped at the per-record limit.
	if body := d[2].Entries[0]; body.ID != "e32" || len(body.Text) > auditDetailText+20 || !strings.HasSuffix(body.Text, "[truncated]") || !doc.Truncated {
		t.Fatalf("latest panel: %s %d", body.ID, len(body.Text))
	}
	logs := d[3].Entries
	if d[3].Topic != "work" || len(logs) != 25 || logs[0].ID != "e1" || logs[24].ID != "e25" || d[3].OmittedLogs != 0 || logs[0].Text != b.state.Topics[0].Entries[0].Text {
		t.Fatalf("topic logs: %d %+v", len(logs), d[3])
	}
	after, _ := json.Marshal(b.state)
	if string(before) != string(after) || b.generation != 5 {
		t.Fatal("audit details mutated the board")
	}
}

func TestAuditDetailsBoundsAndErrors(t *testing.T) {
	b := auditDetailBoard()
	doc := readDetails(t, b, "work",
		AuditDetailRequest{Kind: "entry", ID: "e999"},
		AuditDetailRequest{Kind: "entry", ID: "x1"},
		AuditDetailRequest{Kind: "panel", ID: "e3"},
		AuditDetailRequest{Kind: "entry", ID: "e40"},
		AuditDetailRequest{Kind: "topic_logs", ID: "done"},
		AuditDetailRequest{Kind: "body", ID: "work"},
		AuditDetailRequest{Kind: "topic_logs", ID: "missing"},
		AuditDetailRequest{Kind: "topic_logs", ID: "work"},
		AuditDetailRequest{Kind: "entry", ID: "e1"},
	)
	var errs []string
	for _, d := range doc.Details {
		errs = append(errs, d.Error)
	}
	want := []string{"not found", "invalid entry id", "not found", "outside the audited topic", "outside the audited topic", "unknown kind", "not found", "", "request limit reached"}
	if !reflect.DeepEqual(errs, want) {
		t.Fatalf("errors: %q", errs)
	}
	// Without a window anchor topic_logs walks back from the newest log until
	// the count or byte budget stops it; the rest is counted, never fetched.
	logs := doc.Details[7]
	if n := len(logs.Entries); n == 0 || n+logs.OmittedLogs != 30 || logs.Entries[n-1].ID != "e30" {
		t.Fatalf("topic logs window: %d omitted %d", n, logs.OmittedLogs)
	}
	data, _, _ := b.AuditDetails("", []AuditDetailRequest{{Kind: "panel", ID: "p1"}, {Kind: "panel", ID: "p1"}, {Kind: "panel", ID: "p1"}, {Kind: "panel", ID: "p1"}, {Kind: "topic_logs", ID: "work"}, {Kind: "panel", ID: "p1"}})
	if len(data) > auditDetailBudget+8<<10 {
		t.Fatalf("detail payload unbounded: %d", len(data))
	}
	b.closed = true
	if _, _, err := b.AuditDetails("", nil); err != ErrAuditBoardClosed {
		t.Fatal(err)
	}
}
