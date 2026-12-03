package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Unscoped, a closed topic is still refused; scoped, a closed topic outside the
// scope answers the scope error so its name is never confirmed.
func TestAuditDetailsClosedTopicAfterScope(t *testing.T) {
	b := auditDetailBoard()
	req := AuditDetailRequest{Kind: "topic_logs", ID: "done"}
	if d := readDetails(t, b, "", req).Details[0]; d.Error != "topic is closed" {
		t.Fatalf("unscoped closed: %+v", d)
	}
	d := readDetails(t, b, "work", req, AuditDetailRequest{Kind: "entry", ID: "e50"}).Details
	for _, x := range d {
		if x.Error != "outside the audited topic" || x.Topic != "" || len(x.Entries) != 0 {
			t.Fatalf("scoped closed leaked: %+v", x)
		}
	}
}

func TestAuditDetailsTopicLogsCountCapAndBudgetExhausted(t *testing.T) {
	s := &State{Topics: []TopicDoc{{Name: "work"}}}
	for i := 1; i <= 60; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: "short"})
	}
	logs := readDetails(t, &BoardDB{state: s}, "", AuditDetailRequest{Kind: "topic_logs", ID: "work"})
	d := logs.Details[0]
	if len(d.Entries) != auditDetailTopicLogs || d.OmittedLogs != 20 || !logs.Truncated || d.Entries[len(d.Entries)-1].ID != "e60" || d.Entries[0].ID != "e21" {
		t.Fatalf("count cap: %d omitted %d truncated %v", len(d.Entries), d.OmittedLogs, logs.Truncated)
	}

	// Four near-8KB panel bodies leave less than the minimum text allowance.
	b := auditDetailBoard()
	p := AuditDetailRequest{Kind: "panel", ID: "p1"}
	doc := readDetails(t, b, "", p, p, p, p, AuditDetailRequest{Kind: "topic_logs", ID: "work"}, p)
	for _, i := range []int{4, 5} {
		if e := doc.Details[i]; e.Error != "detail budget exhausted" || len(e.Entries) != 0 {
			t.Fatalf("detail %d not refused: %+v", i, e)
		}
	}
	for i := 0; i < 4; i++ {
		if len(doc.Details[i].Entries) != 1 {
			t.Fatalf("detail %d: %+v", i, doc.Details[i])
		}
	}
}

// Structural fields count against the budget exactly like text.
func TestAuditDetailsChargesStructuralFields(t *testing.T) {
	notice := json.RawMessage(`"` + strings.Repeat("n", 4000) + `"`)
	s := &State{Topics: []TopicDoc{{Name: "work"}}}
	for i := 1; i <= 6; i++ {
		s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntrySystem, BoardNotice: notice, AgentEvent: notice, Text: strings.Repeat("x", 20000)})
	}
	var reqs []AuditDetailRequest
	for i := 1; i <= 6; i++ {
		reqs = append(reqs, AuditDetailRequest{Kind: "entry", ID: fmt.Sprintf("e%d", i)})
	}
	doc := readDetails(t, &BoardDB{state: s}, "", reqs...)
	total := 0
	for _, d := range doc.Details {
		for _, e := range d.Entries {
			raw, _ := json.Marshal(e)
			total += len(raw)
		}
	}
	if total > auditDetailBudget || !doc.Truncated {
		t.Fatalf("budget %d exceeded by %d entries bytes", auditDetailBudget, total)
	}
	if last := doc.Details[len(doc.Details)-1]; last.Error != "detail budget exhausted" {
		t.Fatalf("last: %+v", last)
	}
}
