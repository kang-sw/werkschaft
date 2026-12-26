package wsagent

import (
	"encoding/json"
	"testing"
)

// Source: a successful Codex 0.180.0 worker-steer recording captured outside
// this test. Request, thread, turn, and item IDs were normalized; account,
// paths, timing, and unrelated fields were removed. The two user messages and
// final answer remain because they are the protocol evidence needed to match a
// recovered turn. No repository-only identifiers are present.
func TestCodexWorkerSteerFixture(t *testing.T) {
	t.Parallel()
	msgs := readCodexFixture(t, "codex-0.180.0-worker-steer.jsonl")
	if len(msgs) != 2 {
		t.Fatalf("fixture lines = %d, want request and response", len(msgs))
	}
	if !msgs[0].in || msgs[0].Method != "thread/read" || jsonAt(msgs[0].Params, "threadId") != "thread-a" || jsonAt(msgs[0].Params, "includeTurns") != true {
		t.Fatalf("thread/read request: in=%v method=%q params=%s", msgs[0].in, msgs[0].Method, msgs[0].Params)
	}
	response := responseTo(t, msgs, `"wsc/recover/probe/1"`)

	var typed struct {
		Thread codexThread `json:"thread"`
	}
	if err := json.Unmarshal(response.Result, &typed); err != nil {
		t.Fatalf("decode typed thread: %v", err)
	}
	if typed.Thread.ID != "thread-a" || typed.Thread.Status.Type != "idle" || len(typed.Thread.Turns) != 1 {
		t.Fatalf("thread = %+v, want one idle thread-a history", typed.Thread)
	}
	turn := typed.Thread.Turns[0]
	if turn.ID != "turn-a" || turn.Status != "completed" || len(turn.Items) != 3 {
		t.Fatalf("turn = %+v, want one completed turn with three items", turn)
	}
	if turn.Items[2].Type != "agentMessage" || turn.Items[2].Text != "CORAL" {
		t.Fatalf("typed final item = %+v", turn.Items[2])
	}

	// codexTurn intentionally contains only mapper fields. Decode the raw
	// response as well to pin the full history view and explicit null clientId
	// values that steer reconciliation needs to distinguish from a client id.
	var raw struct {
		Thread struct {
			Turns []struct {
				ID        string `json:"id"`
				ItemsView string `json:"itemsView"`
				Items     []struct {
					ID       string          `json:"id"`
					Type     string          `json:"type"`
					ClientID json.RawMessage `json:"clientId"`
					Text     string          `json:"text"`
					Phase    string          `json:"phase"`
				} `json:"items"`
			} `json:"turns"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(response.Result, &raw); err != nil {
		t.Fatalf("decode raw thread: %v", err)
	}
	if len(raw.Thread.Turns) != 1 || raw.Thread.Turns[0].ID != turn.ID || raw.Thread.Turns[0].ItemsView != "full" {
		t.Fatalf("raw turns = %+v, want matching full-view turn", raw.Thread.Turns)
	}
	items := raw.Thread.Turns[0].Items
	if len(items) != 3 {
		t.Fatalf("raw items = %d, want 3", len(items))
	}
	for i, wantID := range []string{"item-0", "item-1"} {
		item := items[i]
		if item.ID != wantID || item.Type != "userMessage" || string(item.ClientID) != "null" {
			t.Fatalf("user item %d = %+v, want ordered userMessage with null clientId", i, item)
		}
	}
	if items[0].ID == items[1].ID {
		t.Fatal("the two userMessage items are not distinct")
	}
	if items[2].Type != "agentMessage" || items[2].Text != "CORAL" || items[2].Phase != "final_answer" {
		t.Fatalf("raw final item = %+v, want separate CORAL final answer", items[2])
	}
}
