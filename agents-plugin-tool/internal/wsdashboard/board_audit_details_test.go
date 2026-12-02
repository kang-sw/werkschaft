package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const auditTestDetails = `{"trust":"Untrusted","revision":1,"details":[` +
	`{"kind":"entry","id":"e9","topic":"work","entries":[{"id":"e9","kind":"agent","text":"결정: 7번 항목은 A안으로 확정했습니다."}]},` +
	`{"kind":"panel","id":"p3","error":"not found"},` +
	`{"kind":"topic_logs","id":"work","topic":"work","entries":[{"id":"e1","kind":"agent","text":"older"}]},` +
	`{"kind":"entry","id":"e40","topic":"other","entries":[{"id":"e40","text":"elsewhere"}]}]}`

const auditTestFinal = `{"status":"proposals","summary":"7번은 이미 결정됨","proposals":[{"topic":"work","kind":"stale_item","item_id":7,"evidence_entries":["e9","e2"],"reason":"e9 확정","suggested_action":"7번 정리"}],"need_details":[{"kind":"entry","id":"e10"}]}`

// runAudit starts one audit with release tokens for every expected model call;
// a further call would block forever, so reaching status proves the count.
func runAudit(t *testing.T, f *auditFake, passes int, status string) (*Daemon, BoardAuditState) {
	t.Helper()
	d := auditTestDaemon(t, f)
	for i := 0; i < passes; i++ {
		f.release <- struct{}{}
	}
	if w := auditPost(d, "one", `{"topic":"work"}`); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	return d, waitAudit(t, d, "one", status)
}

func TestBoardAuditSinglePassFastPath(t *testing.T) {
	f := newAuditFake()
	f.output = auditTestProposals
	_, s := runAudit(t, f, 1, "proposals")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls != 1 || len(f.detailReq) != 0 || len(f.prompts) != 1 || f.prompts[0] != auditTestSnapshot || len(s.Proposals) != 1 {
		t.Fatalf("fast path: calls=%d details=%v prompts=%q state=%+v", f.calls, f.detailReq, f.prompts, s)
	}
}

func TestBoardAuditDrillDownFinalPass(t *testing.T) {
	f := newAuditFake()
	f.details = auditTestDetails
	f.outputs = []string{
		`{"status":"clean","summary":"근거 부족","proposals":[],"need_details":[{"kind":"entry","id":"e9"},{"kind":"panel","id":"p3"},{"kind":"topic_logs","id":"work"},{"kind":"entry","id":" e9 "}]}`,
		auditTestFinal,
	}
	d, s := runAudit(t, f, 2, "proposals")
	if len(s.Proposals) != 1 || s.Proposals[0].EvidenceEntries[0] != "e9" || s.Summary != "7번은 이미 결정됨" {
		t.Fatalf("final verdict: %+v", s)
	}
	_, raw, _ := d.boardAudits.current("one")
	f.mu.Lock()
	defer f.mu.Unlock()
	want := []wswhiteboard.AuditDetailRequest{{Kind: "entry", ID: "e9"}, {Kind: "panel", ID: "p3"}, {Kind: "topic_logs", ID: "work", Before: "e2"}}
	if f.calls != 2 || len(f.detailReq) != 1 || fmt.Sprint(f.detailReq[0]) != fmt.Sprint(want) || f.detailTop[0] != "work" {
		t.Fatalf("drill-down: calls=%d reqs=%v topics=%v", f.calls, f.detailReq, f.detailTop)
	}
	final := f.prompts[1]
	var input struct {
		FinalPass bool            `json:"final_pass"`
		Snapshot  json.RawMessage `json:"snapshot"`
		Details   json.RawMessage `json:"details"`
	}
	if err := json.Unmarshal([]byte(final), &input); err != nil || !input.FinalPass || string(input.Snapshot) != auditTestSnapshot || string(input.Details) != auditTestDetails {
		t.Fatalf("final prompt %q: %v", final, err)
	}
	// need_details is consumed server-side: neither the UI state nor lead mail carries it.
	if strings.Contains(string(raw), "need_details") || len(f.mails) != 1 || strings.Contains(f.mails[0], "need_details") {
		t.Fatalf("leaked need_details: %s %q", raw, f.mails)
	}
}

func TestBoardAuditDrillDownBoundsAndFallback(t *testing.T) {
	var many []string
	for i := 0; i < 12; i++ {
		many = append(many, fmt.Sprintf(`{"kind":"entry","id":"e%d"}`, 100+i))
	}
	ask := `{"status":"clean","summary":"Consistent","proposals":[],"need_details":[` + strings.Join(many, ",") + `]}`
	t.Run("cap and invalid final keeps first verdict", func(t *testing.T) {
		f := newAuditFake()
		f.details = auditTestDetails
		// e40 was fetched for another topic: not citable evidence for "work".
		f.outputs = []string{ask, strings.Replace(auditTestFinal, `"e9","e2"`, `"e40"`, 1)}
		runAudit(t, f, 2, "clean")
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.calls != 2 || len(f.detailReq) != 1 || len(f.detailReq[0]) != wswhiteboard.AuditDetailMaxRequests || f.detailReq[0][7].ID != "e107" {
			t.Fatalf("cap: calls=%d reqs=%v", f.calls, f.detailReq)
		}
	})
	t.Run("detail read failure keeps first verdict", func(t *testing.T) {
		f := newAuditFake()
		f.detailErr = errors.New("board is not loaded")
		f.outputs = []string{ask}
		runAudit(t, f, 1, "clean")
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.calls != 1 || len(f.detailReq) != 1 {
			t.Fatalf("calls=%d reqs=%v", f.calls, f.detailReq)
		}
	})
	t.Run("invalid first and failed final is an error", func(t *testing.T) {
		f := newAuditFake()
		f.details = auditTestDetails
		f.outputs = []string{strings.Replace(ask, `"summary":"Consistent"`, `"summary":""`, 1), "not JSON"}
		_, s := runAudit(t, f, 2, "error")
		if s.ErrorMessage == "" {
			t.Fatal(s)
		}
	})
}

func TestBoardAuditDetailEvidenceAndRequests(t *testing.T) {
	final := strings.Replace(auditTestFinal, `,"need_details":[{"kind":"entry","id":"e10"}]`, "", 1)
	if _, err := parseBoardAuditReply(final, []byte(auditTestSnapshot), nil); err == nil {
		t.Fatal("e9 accepted without fetched details")
	}
	if _, err := parseBoardAuditReply(final, []byte(auditTestSnapshot), []byte(auditTestDetails)); err != nil {
		t.Fatal(err)
	}
	if _, err := parseBoardAuditReply(strings.Replace(final, `"e9"`, `"e40"`, 1), []byte(auditTestSnapshot), []byte(auditTestDetails)); err == nil {
		t.Fatal("cross-topic fetched evidence accepted")
	}
	snapshot := []byte(`{"mode":"full","topics":[{"name":"work","label":"작업","logs":[{"id":"e5"},{"id":"e6"}]},{"name":"quiet"}]}`)
	got := boardAuditDetailRequests([]wswhiteboard.AuditDetailRequest{
		{Kind: "topic_logs", ID: "작업"}, {Kind: "topic_logs", ID: "quiet"}, {Kind: "entry", ID: " "}, {Kind: "topic_logs", ID: "work"},
	}, snapshot)
	want := []wswhiteboard.AuditDetailRequest{{Kind: "topic_logs", ID: "작업", Before: "e5"}, {Kind: "topic_logs", ID: "quiet"}, {Kind: "topic_logs", ID: "work", Before: "e5"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("requests: %v", got)
	}
}
