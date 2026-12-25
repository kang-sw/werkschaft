package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

// T0 directional fixtures for the additive report/board_index fields on
// boardExecuteResult: a current reader must decode a legacy payload that
// predates both fields, and a legacy-shaped reader must ignore both fields
// in a current payload without losing any pre-existing field. The fields
// stay optional on the wire (omitempty) and in the catalog return shape.

// legacyBoardExecuteResult mirrors the pre-report/board_index wire shape of
// boardExecuteResult. It is intentionally a separate fixture type, not the
// production struct, so unknown additive fields must be ignored by decoding.
type legacyBoardIntentResult struct {
	Status  string   `json:"status"`
	IDs     []int    `json:"ids,omitempty"`
	Panels  []string `json:"panels,omitempty"`
	Entries []string `json:"entries,omitempty"`
	Error   string   `json:"error,omitempty"`
}

type legacyBoardExecuteResult struct {
	Status    string                             `json:"status"`
	RequestID string                             `json:"request_id"`
	AgentID   string                             `json:"agent_id,omitempty"`
	Results   map[string]legacyBoardIntentResult `json:"results,omitempty"`
	Error     string                             `json:"error,omitempty"`
}

const legacyBoardExecutePayload = `{"status":"noop","request_id":"req-legacy","agent_id":"id:agent","results":{"plan":{"status":"noop"}},"error":""}`

const currentBoardExecutePayload = `{"status":"completed","request_id":"req-current","agent_id":"id:agent","results":{"plan":{"status":"completed","ids":[41],"panels":["p1"],"entries":["e9"]}},"report":"## Changes\n- Added the first check.","board_index":{"touched":[{"topic":"rollout","title":"Rollout","state":"open","panels":[{"id":"p1","title":"Plan"}],"open_items":[{"id":12,"kind":"ask","title":"Ship it?"}],"omitted_open_items":2}],"other_open":[{"topic":"misc","title":"Misc","state":"open","open_item_ids":[3]}],"omitted_topics":1}}`

func TestWhiteboardExecuteCompatLegacyDecoding(t *testing.T) {
	t.Parallel()

	var got boardExecuteResult
	if err := json.Unmarshal([]byte(legacyBoardExecutePayload), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "noop" || got.RequestID != "req-legacy" || got.AgentID != "id:agent" ||
		got.Results["plan"].Status != "noop" {
		t.Fatalf("legacy payload decoded differently: %+v", got)
	}
	if got.Report != "" || got.BoardIndex != nil {
		t.Fatalf("legacy payload invented additive fields: report=%q board_index=%+v", got.Report, got.BoardIndex)
	}
	if text := got.format(false); strings.Contains(text, "report:") || strings.Contains(text, "board_index") {
		t.Fatalf("legacy text rendering gained additive sections:\n%s", text)
	}
}

func TestWhiteboardExecuteCompatAdditiveFieldsIgnoredByLegacy(t *testing.T) {
	t.Parallel()

	// A legacy-shaped reader ignores report and board_index entirely.
	var legacy legacyBoardExecuteResult
	if err := json.Unmarshal([]byte(currentBoardExecutePayload), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Status != "completed" || legacy.RequestID != "req-current" || legacy.AgentID != "id:agent" ||
		legacy.Results["plan"].Status != "completed" || len(legacy.Results["plan"].IDs) != 1 ||
		legacy.Results["plan"].IDs[0] != 41 || legacy.Results["plan"].Panels[0] != "p1" ||
		legacy.Results["plan"].Entries[0] != "e9" {
		t.Fatalf("legacy reader lost pre-existing fields: %+v", legacy)
	}

	// The current reader decodes the same payload in full.
	var got boardExecuteResult
	if err := json.Unmarshal([]byte(currentBoardExecutePayload), &got); err != nil {
		t.Fatal(err)
	}
	if got.Report != "## Changes\n- Added the first check." {
		t.Fatalf("report decoded as %q", got.Report)
	}
	if got.BoardIndex == nil || len(got.BoardIndex.Touched) != 1 || got.BoardIndex.OmittedTopics != 1 ||
		len(got.BoardIndex.OtherOpen) != 1 {
		t.Fatalf("board_index decoded as %+v", got.BoardIndex)
	}
	touched := got.BoardIndex.Touched[0]
	if touched.Topic != "rollout" || touched.Title != "Rollout" || touched.State != "open" ||
		len(touched.Panels) != 1 || touched.Panels[0].ID != "p1" || touched.Panels[0].Title != "Plan" ||
		len(touched.OpenItems) != 1 || touched.OpenItems[0].ID != 12 || touched.OpenItems[0].Kind != "ask" ||
		touched.OpenItems[0].Title != "Ship it?" || touched.OmittedOpenItems != 2 {
		t.Fatalf("board_index touched topic decoded as %+v", touched)
	}
	other := got.BoardIndex.OtherOpen[0]
	if other.Topic != "misc" || len(other.OpenItemIDs) != 1 || other.OpenItemIDs[0] != 3 {
		t.Fatalf("board_index other_open decoded as %+v", other)
	}
}

func TestWhiteboardExecuteCompatOptionalFieldsVisibility(t *testing.T) {
	t.Parallel()

	detail, ok := ToolCatalogMetadata(whiteboardExecuteTool)
	if !ok {
		t.Fatal("missing whiteboard.execute catalog metadata")
	}
	for _, fragment := range []string{"report?: string", "board_index?: boardIndexSnapshot"} {
		if !strings.Contains(detail.ReturnShape, fragment) {
			t.Errorf("return shape missing optional %q:\n%s", fragment, detail.ReturnShape)
		}
	}
	for _, fragment := range []string{"report?: string", "board_index?: Record<string, unknown>"} {
		if !strings.Contains(detail.CatalogReturn, fragment) {
			t.Errorf("catalog return missing optional %q: %s", fragment, detail.CatalogReturn)
		}
	}

	// Absent optional fields stay off the wire in both formats.
	bare := boardExecuteResult{Status: "in_flight", RequestID: "req"}
	raw, err := json.Marshal(bare)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"report"`) || strings.Contains(string(raw), `"board_index"`) {
		t.Fatalf("empty optional fields leaked onto the wire: %s", raw)
	}
	if text := bare.format(false); strings.Contains(text, "report:") || strings.Contains(text, "board_index") {
		t.Fatalf("empty optional fields leaked into text: %s", text)
	}

	// Populated optional fields round-trip through the catalog shape check.
	assertReturnShapeValue(t, whiteboardExecuteTool, boardExecuteResult{
		Status:    "completed",
		RequestID: "req",
		Report:    "## Changes\n- Added.",
		BoardIndex: &boardIndexSnapshot{
			Touched: []boardIndexTopic{{
				Topic: "rollout", State: "open",
				Panels:    []boardIndexPanel{{ID: "p1", Title: "Plan"}},
				OpenItems: []boardIndexItem{{ID: 12, Kind: "ask", Title: "Ship it?"}},
			}},
		},
	})
}

// failure_reason (261225, T0): a dispatched public turn that committed
// nothing despite failure evidence settles failed with the optional field.
// A legacy reader sees the familiar failed status and error and ignores the
// field; a current reader tolerates its absence (an older server's noop or
// failed payload) without inventing it, and retryable stays absent.
const failureReasonBoardExecutePayload = `{"status":"failed","request_id":"req-zero","agent_id":"id:agent","results":{"plan":{"status":"failed","error":"executor made no board tool calls"}},"error":"executor made no board tool calls","failure_reason":"no_board_tool_calls","report":"Nothing applied."}`

func TestWhiteboardExecuteCompatFailureReason(t *testing.T) {
	t.Parallel()

	var legacy legacyBoardExecuteResult
	if err := json.Unmarshal([]byte(failureReasonBoardExecutePayload), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Status != "failed" || legacy.RequestID != "req-zero" || legacy.Error != "executor made no board tool calls" ||
		legacy.Results["plan"].Status != "failed" || legacy.Results["plan"].Error == "" {
		t.Fatalf("legacy reader lost the failed settlement: %+v", legacy)
	}

	var got boardExecuteResult
	if err := json.Unmarshal([]byte(failureReasonBoardExecutePayload), &got); err != nil {
		t.Fatal(err)
	}
	if got.FailureReason != "no_board_tool_calls" || got.Retryable {
		t.Fatalf("current reader decoded failure_reason=%q retryable=%v", got.FailureReason, got.Retryable)
	}

	// An older server omits the field on both noop and failed payloads.
	for _, payload := range []string{
		legacyBoardExecutePayload,
		`{"status":"failed","request_id":"req-old","results":{"plan":{"status":"failed","error":"executor turn failed"}},"error":"executor turn failed"}`,
	} {
		var old boardExecuteResult
		if err := json.Unmarshal([]byte(payload), &old); err != nil {
			t.Fatal(err)
		}
		if old.FailureReason != "" {
			t.Fatalf("absent failure_reason decoded as %q", old.FailureReason)
		}
		if text := old.format(false); strings.Contains(text, "failure_reason") {
			t.Fatalf("absent failure_reason rendered in text:\n%s", text)
		}
		raw, err := json.Marshal(old)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "failure_reason") {
			t.Fatalf("absent failure_reason re-encoded: %s", raw)
		}
	}

	detail, ok := ToolCatalogMetadata(whiteboardExecuteTool)
	if !ok {
		t.Fatal("missing whiteboard.execute catalog metadata")
	}
	if !strings.Contains(detail.ReturnShape, "failure_reason?: string") || !strings.Contains(detail.CatalogReturn, "failure_reason?: string") {
		t.Fatalf("failure_reason must stay optional in the return shape:\n%s\n%s", detail.ReturnShape, detail.CatalogReturn)
	}
}
