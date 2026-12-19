package mcp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// splitReportSection separates a text result at its final report:
// section. The board_index: section renders between the per-key lines
// and report:, so callers must not assume the head ends at the per-key
// lines.
func splitReportSection(t *testing.T, text string) (head, report string) {
	t.Helper()
	head, report, ok := strings.Cut(text, "\nreport:\n")
	if !ok {
		t.Fatalf("missing report section: %q", text)
	}
	return head, report
}

func TestWhiteboardExecuteReportLooseProse(t *testing.T) {
	const prose = "Let me look at the board first.\n## Changes\n- Added the first check.\n\n## Editorial Notes\nNone."

	// JSON format: status derives from observed commits, prose is verbatim.
	p, _, _, err := parseBoardExecution("board-key", map[string]any{
		"intents": map[string]any{"plan": "Add a check.", "skip": "Leave it alone."}, "format": "json"})
	if err != nil {
		t.Fatal(err)
	}
	p.items["plan"].observe(wswhiteboard.Outcome{IDs: []int{41}}, true, nil, nil)
	turn := p.prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: prose})
	var got boardExecuteResult
	if err := json.Unmarshal([]byte(turn.Message), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "completed" || got.Results["plan"].Status != "completed" ||
		got.Results["skip"].Status != "noop" || got.Report != prose {
		t.Fatalf("loose prose settlement: %+v", got)
	}

	// Text format: report: stays the final section, after the per-key
	// lines and the board_index section.
	p, _, _, err = parseBoardExecution("board-key", map[string]any{
		"intents": map[string]any{"plan": "Add a check.", "skip": "Leave it alone."}})
	if err != nil {
		t.Fatal(err)
	}
	p.items["plan"].observe(wswhiteboard.Outcome{IDs: []int{41}}, true, nil, nil)
	turn = p.prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: prose})
	head, report := splitReportSection(t, turn.Message)
	if report != prose || !strings.Contains(head, "plan: completed (41)") ||
		!strings.Contains(head, "skip: noop") || strings.Contains(head, "## Changes") {
		t.Fatalf("text report placement: %q", turn.Message)
	}

	// A clean turn with zero commits is noop and still preserves the prose.
	p, _, _, err = parseBoardExecution("board-key", map[string]any{
		"intents": map[string]any{"plan": "Add a check."}, "format": "json"})
	if err != nil {
		t.Fatal(err)
	}
	turn = p.prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: "Nothing to change.\n## Issues\nBoard already correct."})
	if err := json.Unmarshal([]byte(turn.Message), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "noop" || got.Results["plan"].Status != "noop" ||
		!strings.Contains(got.Report, "Board already correct.") {
		t.Fatalf("clean zero-change settlement: %+v", got)
	}
}

func TestWhiteboardExecuteReportScrubAndBound(t *testing.T) {
	const boardKey = "board-secret-key-1234"
	const childKey = "child-secret-key-5678"
	newExec := func() *boardExecution {
		p, _, _, err := parseBoardExecution(boardKey, map[string]any{
			"intents": map[string]any{"plan": "Add a check."}, "format": "json"})
		if err != nil {
			t.Fatal(err)
		}
		p.childKey = childKey
		return p
	}
	reportOf := func(p *boardExecution, message string) boardExecuteResult {
		turn := p.prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: message})
		var got boardExecuteResult
		if err := json.Unmarshal([]byte(turn.Message), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	// Known session keys and bearer credentials never reach the lead.
	got := reportOf(newExec(), "Keys "+boardKey+" and "+childKey+" with Authorization: Bearer abcdef1234567890 done.")
	if strings.Contains(got.Report, boardKey) || strings.Contains(got.Report, childKey) ||
		strings.Contains(got.Report, "abcdef1234567890") || !strings.Contains(got.Report, "[redacted]") {
		t.Fatalf("unscrubbed report: %q", got.Report)
	}

	// Scrubbing runs before the byte bound: a key straddling the 4096-byte
	// cap is fully redacted, never leaked as a partial fragment.
	got = reportOf(newExec(), strings.Repeat("a", 4080)+boardKey+strings.Repeat("b", 200))
	if strings.Contains(got.Report, boardKey[:8]) || len(got.Report) > 4096 || !utf8.ValidString(got.Report) {
		t.Fatalf("boundary scrub lost: len=%d report=%.64q...%.64q", len(got.Report), got.Report, got.Report[max(0, len(got.Report)-64):])
	}

	// The bound truncates on a UTF-8 boundary at 4096 bytes.
	got = reportOf(newExec(), strings.Repeat("가", 2000)+"tail")
	if len(got.Report) > 4096 || !utf8.ValidString(got.Report) || !strings.HasSuffix(got.Report, "…") {
		t.Fatalf("UTF-8 bound: len=%d valid=%v", len(got.Report), utf8.ValidString(got.Report))
	}
}

func TestWhiteboardExecuteReportPrivateCheckpointLooseProse(t *testing.T) {
	const prose = "Working through it.\n## Changes\n- Recorded the answer."
	newRoute := func(checkpoint func(string) error, jsonFormat bool) *boardExecution {
		args := map[string]any{"intents": map[string]any{"board": "Record the answer."}}
		if jsonFormat {
			args["format"] = "json"
		}
		p, _, _, err := parseBoardExecution("board-key", args)
		if err != nil {
			t.Fatal(err)
		}
		route := &boardRouteExecution{stores: &WhiteboardStores{}, checkpoint: checkpoint}
		p.route = route
		route.p = p
		p.items["board"].observe(wswhiteboard.Outcome{IDs: []int{1}}, true, nil, nil)
		return p
	}

	// Checkpoint route: loose prose settles from observed commits, and the
	// durable private record keeps its fixed formatting with no report.
	turn := newRoute(func(string) error { return nil }, false).
		prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: prose})
	if !strings.Contains(turn.Message, "status: completed") || !strings.Contains(turn.Message, "board: completed (01)") ||
		strings.Contains(turn.Message, "report:") || strings.Contains(turn.Message, "## Changes") {
		t.Fatalf("private checkpoint record changed shape: %q", turn.Message)
	}
	turn = newRoute(func(string) error { return nil }, true).
		prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: prose})
	var got boardExecuteResult
	if err := json.Unmarshal([]byte(turn.Message), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "completed" || got.Report != "" || strings.Contains(turn.Message, `"report"`) {
		t.Fatalf("private checkpoint leaked a public report: %+v", got)
	}

	// Direct route: nonblank prose derives from commits; blank stays failed.
	turn = newRoute(nil, false).prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: prose})
	if !strings.Contains(turn.Message, "board: completed (01)") || strings.Contains(turn.Message, "report:") {
		t.Fatalf("direct settlement: %q", turn.Message)
	}
	// Direct route: blank prose fails the turn; the observed commit keeps
	// the key partial rather than completed.
	turn = newRoute(nil, false).prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: "  \n"})
	if !strings.Contains(turn.Message, "status: partial") || !strings.Contains(turn.Message, "board: partial (01)") ||
		!strings.Contains(turn.Message, "executor turn failed") {
		t.Fatalf("blank direct answer must fail: %q", turn.Message)
	}
}

func TestWhiteboardExecuteRefusedApplyBeforeAdmitCharging(t *testing.T) {
	newExec := func(caller string) (*boardExecution, *boardIntentUpdate) {
		p, _, _, err := parseBoardExecution("board-key", map[string]any{
			"intents": map[string]any{"plan": "Add a check."}, "format": "json"})
		if err != nil {
			t.Fatal(err)
		}
		p.childKey = caller
		return p, &boardIntentUpdate{execution: p, item: p.items["plan"], callerKey: caller, key: "plan"}
	}
	storageErr := errors.New("storage unavailable")

	// Apply failed before admission: the keyed error is charged, not lost.
	p, u := newExec("child-x")
	if err := u.finish(wswhiteboard.Outcome{}, false, nil, storageErr); !errors.Is(err, storageErr) {
		t.Fatalf("finish error = %v", err)
	}
	turn := p.prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: "## Changes\nTried."})
	var got boardExecuteResult
	if err := json.Unmarshal([]byte(turn.Message), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "failed" || !strings.Contains(got.Results["plan"].Error, "not confirmed") || got.Report == "" {
		t.Fatalf("pre-admit failure lost: %+v", got)
	}

	// A stale attempt by a replaced caller must not charge the live execution.
	p, u = newExec("child-y")
	u.callerKey = "child-x"
	if err := u.finish(wswhiteboard.Outcome{}, false, nil, storageErr); !errors.Is(err, storageErr) {
		t.Fatalf("finish error = %v", err)
	}
	if p.items["plan"].Error != "" {
		t.Fatalf("stale attempt charged: %+v", p.items["plan"])
	}

	// A sealed execution has already settled; late failures stay uncharged.
	p, u = newExec("child-x")
	p.mu.Lock()
	p.sealLocked()
	p.mu.Unlock()
	if err := u.finish(wswhiteboard.Outcome{}, false, nil, storageErr); !errors.Is(err, storageErr) {
		t.Fatalf("finish error = %v", err)
	}
	if p.items["plan"].Error != "" {
		t.Fatalf("sealed execution charged: %+v", p.items["plan"])
	}
}

func TestBoardIntentDuplicateIntentKeys(t *testing.T) {
	direct := func(body string) string {
		return `{"name":"whiteboard.execute","arguments":` + body + `}`
	}
	envelope := func(body string) string {
		return `{"arguments":{"arguments":` + body + `}}`
	}
	dup := `{"intents":{"plan":"one","plan":"two"}}`
	uniq := `{"intents":{"plan":"one","next":"two"}}`
	for _, tc := range []struct {
		name     string
		params   string
		envelope bool
		want     bool
	}{
		{"direct duplicate", direct(dup), false, false},
		{"direct unique", direct(uniq), false, true},
		{"envelope duplicate", envelope(dup), true, false},
		{"envelope unique", envelope(uniq), true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := uniqueBoardIntents(json.RawMessage(tc.params), tc.envelope); got != tc.want {
				t.Fatalf("uniqueBoardIntents = %v, want %v", got, tc.want)
			}
		})
	}
}
