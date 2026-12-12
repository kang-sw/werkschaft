package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const auditTestSnapshot = `{"mode":"focused","topics":[{"name":"work","state_entry":"e1","items":[{"id":7}],"logs":[{"id":"e2"}]}]}`
const auditTestProposals = `{"status":"proposals","summary":"One stale item","proposals":[{"topic":"work","kind":"stale_item","item_id":7,"evidence_entries":["e2"],"reason":"A later log answers it","suggested_action":"Verify and settle item 7"}]}`

type auditFake struct {
	mu        sync.Mutex
	version   string
	output    string
	outputs   []string // per-call replies, consumed before output
	runErr    error
	notifyErr error
	calls     int
	prompts   []string
	mails     []string
	details   string
	detailErr error
	detailReq [][]wswhiteboard.AuditDetailRequest
	detailTop []string
	entered   chan struct{}
	release   chan struct{}
}

func newAuditFake() *auditFake {
	return &auditFake{version: "board:1", output: `{"status":"clean","summary":"Consistent","proposals":[]}`, entered: make(chan struct{}, 4), release: make(chan struct{}, 4)}
}
func (f *auditFake) Snapshot(_ Registration, topic string) ([]byte, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if topic == "missing" {
		return nil, "", wswhiteboard.ErrAuditTopicNotFound
	}
	if topic == "closed" {
		return nil, "", wswhiteboard.ErrAuditTopicClosed
	}
	return []byte(auditTestSnapshot), f.version, nil
}
func (f *auditFake) Run(ctx context.Context, _ Registration, prompt, system string, schema json.RawMessage) (string, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	f.entered <- struct{}{}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-f.release:
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, prompt)
	if !json.Valid([]byte(prompt)) || system != boardAuditSystem || !json.Valid(schema) {
		return "", errors.New("bad audit input")
	}
	if len(f.outputs) > 0 {
		out := f.outputs[0]
		f.outputs = f.outputs[1:]
		return out, f.runErr
	}
	return f.output, f.runErr
}
func (f *auditFake) Details(_ Registration, topic string, reqs []wswhiteboard.AuditDetailRequest) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detailTop = append(f.detailTop, topic)
	f.detailReq = append(f.detailReq, append([]wswhiteboard.AuditDetailRequest(nil), reqs...))
	return []byte(f.details), f.detailErr
}
func (f *auditFake) Notify(_ Registration, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mails = append(f.mails, text)
	return f.notifyErr
}

func auditTestDaemon(t *testing.T, f *auditFake) *Daemon {
	t.Helper()
	idx := NewIndex(IndexOptions{Now: time.Now})
	for _, rid := range []string{"one", "two"} {
		idx.sessions[rid] = &indexEntry{session: Session{Registration: Registration{ReplyID: rid, Project: "/memory-only"}}}
		idx.publishRowsForTest()
	}
	d := &Daemon{index: idx, boardAuditBackend: f}
	t.Cleanup(d.boardAudits.close)
	return d
}
func auditPost(d *Daemon, rid, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/s/"+rid+"/board/audit", strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Origin", "http://127.0.0.1")
	w := httptest.NewRecorder()
	d.handleBoardAudit(w, r, rid)
	return w
}
func readBoardAuditTestState(t *testing.T, d *Daemon, rid string) BoardAuditState {
	t.Helper()
	_, raw, _ := d.boardAudits.current(rid)
	var s BoardAuditState
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}
func waitAudit(t *testing.T, d *Daemon, rid, status string) BoardAuditState {
	t.Helper()
	for {
		_, raw, wake := d.boardAudits.current(rid)
		var s BoardAuditState
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		if s.Status == status {
			return s
		}
		wstestutil.WaitSignal(t, "audit state "+status+" (currently "+s.Status+")", wake)
	}
}
func TestBoardAuditDedupCleanAndSessionIsolation(t *testing.T) {
	f := newAuditFake()
	d := auditTestDaemon(t, f)
	if w := auditPost(d, "one", ""); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	wstestutil.WaitSignal(t, "first audit entered", f.entered)
	for i := 0; i < 12; i++ {
		if w := auditPost(d, "one", `{"topic":"work"}`); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if w := auditPost(d, "two", `{"topic":"work"}`); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	wstestutil.WaitSignal(t, "second session audit entered", f.entered)
	f.mu.Lock()
	calls := f.calls
	f.mu.Unlock()
	if calls != 2 {
		t.Fatal(calls)
	}
	f.release <- struct{}{}
	f.release <- struct{}{}
	for _, rid := range []string{"one", "two"} {
		s := waitAudit(t, d, rid, "clean")
		if s.StartedAt == "" || s.CompletedAt == "" {
			t.Fatal(s)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.mails) != 0 {
		t.Fatal("clean woke lead", f.mails)
	}
	t.Log("audit trigger/snapshot/status run against a RAM-only index and backend: zero file operations; timer polls=0")
}
func TestBoardAuditProposalDeliveryAndMutation(t *testing.T) {
	f := newAuditFake()
	f.output = auditTestProposals
	d := auditTestDaemon(t, f)
	auditPost(d, "one", `{"topic":"work"}`)
	wstestutil.WaitSignal(t, "audit entered", f.entered)
	f.release <- struct{}{}
	s := waitAudit(t, d, "one", "proposals")
	if len(s.Proposals) != 1 {
		t.Fatal(s)
	}
	f.mu.Lock()
	mails := append([]string(nil), f.mails...)
	f.mu.Unlock()
	if len(mails) != 1 || !strings.Contains(mails[0], "[whiteboard-audit]") || !strings.Contains(mails[0], `"evidence_entries":["e2"]`) {
		t.Fatal(mails)
	}
	_, _, wake := d.boardAudits.current("one")
	d.InvalidateBoardAudit("one")
	wstestutil.WaitSignal(t, "cleared audit transition", wake)
	if s := readBoardAuditTestState(t, d, "one"); s.Status != "idle" || len(s.Proposals) != 0 {
		t.Fatal(s)
	}
}
func TestBoardAuditDiscardsMutatedInFlightResults(t *testing.T) {
	for _, callback := range []bool{false, true} {
		t.Run(fmt.Sprint(callback), func(t *testing.T) {
			f := newAuditFake()
			f.output = auditTestProposals
			d := auditTestDaemon(t, f)
			auditPost(d, "one", "")
			wstestutil.WaitSignal(t, "audit entered", f.entered)
			if callback {
				d.InvalidateBoardAudit("one")
			} else {
				f.mu.Lock()
				f.version = "board:2"
				f.mu.Unlock()
			}
			// Remains running until the old job returns, so a second click cannot race it.
			if w := auditPost(d, "one", ""); w.Code != 200 {
				t.Fatal(w.Code)
			}
			f.release <- struct{}{}
			waitAudit(t, d, "one", "idle")
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.calls != 1 || len(f.mails) != 0 {
				t.Fatal(f.calls, f.mails)
			}
		})
	}
}
func TestBoardAuditErrorsAndInputValidation(t *testing.T) {
	f := newAuditFake()
	d := auditTestDaemon(t, f)
	for _, tc := range []struct {
		rid, body string
		code      int
	}{
		{"unknown", "", 404}, {"one", `{"topic":"missing"}`, 404}, {"one", `{"topic":"closed"}`, 400},
		{"one", `{"topic":7}`, 400}, {"one", `{"topic":" work"}`, 400}, {"one", `{"x":1}`, 400}, {"one", `{} {}`, 400},
	} {
		if w := auditPost(d, tc.rid, tc.body); w.Code != tc.code {
			t.Fatalf("%s: %d %s", tc.body, w.Code, w.Body)
		}
	}
	f.output = "not JSON"
	auditPost(d, "one", "")
	wstestutil.WaitSignal(t, "bad reply entered", f.entered)
	f.release <- struct{}{}
	if s := waitAudit(t, d, "one", "error"); s.ErrorMessage == "" {
		t.Fatal(s)
	}
	f.mu.Lock()
	f.output = auditTestProposals
	f.notifyErr = errors.New("mail unavailable")
	f.mu.Unlock()
	auditPost(d, "one", "")
	wstestutil.WaitSignal(t, "retry entered", f.entered)
	f.release <- struct{}{}
	waitAudit(t, d, "one", "error")
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/s/one/board/audit", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	w := httptest.NewRecorder()
	d.handleBoardAudit(w, r, "one")
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestBoardAuditReplyEvidenceValidation(t *testing.T) {
	if _, err := parseBoardAuditReply(auditTestProposals, []byte(auditTestSnapshot), nil); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		strings.Replace(auditTestProposals, `"proposals"`, `"clean"`, 1),
		strings.Replace(auditTestProposals, `"work"`, `"missing"`, 1),
		strings.Replace(auditTestProposals, `"e2"`, `"e99"`, 1),
		strings.Replace(auditTestProposals, `"item_id":7`, `"item_id":99`, 1),
		strings.Replace(auditTestProposals, `"stale_item"`, `"unknown"`, 1),
		`{"status":"clean","summary":"ok","proposals":null}`,
		`{"status":"proposals","summary":"ok","proposals":[]}`,
		auditTestProposals + ` {}`,
	} {
		if _, err := parseBoardAuditReply(raw, []byte(auditTestSnapshot), nil); err == nil {
			t.Fatal("accepted invalid result", raw)
		}
	}
}
func TestBoardAuditStreamHydratesAndPushes(t *testing.T) {
	f := newAuditFake()
	fixture := startPageFixture(t, func(o *DaemonOptions) { o.BoardAudit = f })
	events := openSSE(t, fixture.base+"/s/livesession/events?frame=1")
	next := func(status string) {
		t.Helper()
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
		defer timer.Stop()
		for {
			select {
			case ev := <-events:
				if ev.name != "board-audit" {
					continue
				}
				var state BoardAuditState
				if err := json.Unmarshal([]byte(ev.data), &state); err != nil {
					t.Fatal(err)
				}
				if state.RID != "livesession" || state.Status != status {
					t.Fatalf("wanted %s: %+v", status, state)
				}
				return
			case <-timer.C:
				t.Fatal("no audit transition", status)
			}
		}
	}
	next("idle")
	if w := auditPost(fixture.d, "livesession", ""); w.Code != 202 {
		t.Fatal(w.Code, w.Body)
	}
	next("running")
	wstestutil.WaitSignal(t, "stream audit entered", f.entered)
	f.release <- struct{}{}
	next("clean")
	// A newly connected client receives the latest state without an HTTP status poll.
	events = openSSE(t, fixture.base+"/s/livesession/events?frame=1")
	next("clean")
	fixture.d.InvalidateBoardAudit("livesession")
	next("idle")
}
