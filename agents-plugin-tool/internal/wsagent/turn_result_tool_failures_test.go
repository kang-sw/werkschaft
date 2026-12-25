package wsagent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// toolBatchEvent is one finished root tool batch as a mapped harness
// reports it to the conversation's live state before TurnEnd.
func toolBatchEvent(t *testing.T, seq, calls, failed int) Event {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"epoch": "tf", "seq": seq, "toolNames": []string{"mcp__ws__whiteboard_update"},
		"callCount": calls, "failed": failed, "startedAt": 1000 + seq, "endedAt": 2000 + seq})
	if err != nil {
		t.Fatal(err)
	}
	return Event{ToolBoundary: true, Live: &wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{raw}}}
}

// The settled TurnResult carries the turn's harness-observed failed tool
// calls from the conversation's live state (finishTurnSettlement), as the
// owned-turn caller receives it.
func TestOwnedTurnSettledToolFailures(t *testing.T) {
	for _, tc := range []struct {
		name    string
		batches [][2]int // calls, failed
		want    int
	}{
		{"none", nil, 0},
		{"clean batch", [][2]int{{2, 0}}, 0},
		{"failed calls across batches", [][2]int{{3, 2}, {1, 1}}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mail := &childMailRecorder{}
			h, _ := agentHarness(t, func(o *Options) {
				o.Keys = webResearchKeys{o.Keys.(*fakeKeys)}
				o.ChildMail = mail.add
			})
			owned := NewOwnedTurn(false)
			id := spawnOwnedTest(t, h, owned)
			p := h.backend.waitProc(t, 0)
			p.nextSent(t)
			for i, b := range tc.batches {
				p.events <- toolBatchEvent(t, i+1, b[0], b[1])
			}
			p.reply("board summary")
			res := ownedResult(t, owned)
			if res.ID != id || res.Status != TurnDone || res.Message != "board summary" || res.ToolFailures != tc.want {
				t.Fatalf("settled result = %+v, want ToolFailures %d", res, tc.want)
			}
			eventually(t, "owned child closes", func() bool { return h.state(id).Status == StatusClosed })
			h.runner.Close()
		})
	}
}

// The live tool-failure counters reset at each turn start: a failing tool
// batch in one turn never leaks into the next turn's TurnResult on the same
// conversation.
func TestTurnResultToolFailuresResetPerTurn(t *testing.T) {
	h, _ := spawnHarness(t)
	st := h.spawn("first", leadParent)
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	c := h.runner.conv(st.ID)
	if c == nil {
		t.Fatal("spawned child has no loop")
	}
	prepared := make(chan TurnResult, 2)
	arm := func() {
		c.do(func() {
			c.owned = NewPersistentTurn(false, func(res TurnResult) TurnResult {
				prepared <- res
				return res
			}, nil)
		})
	}

	arm()
	p.events <- toolBatchEvent(t, 1, 3, 2)
	p.reply("first done")
	if res := waitTurnResult(t, prepared, "failing turn"); res.Status != TurnDone || res.ToolFailures != 2 {
		t.Fatalf("failing turn result = %+v, want ToolFailures 2", res)
	}

	if _, err := h.runner.Send(st.ID, "second"); err != nil {
		t.Fatal(err)
	}
	p.nextSent(t)
	arm()
	p.reply("second done")
	if res := waitTurnResult(t, prepared, "clean turn"); res.Status != TurnDone || res.ToolFailures != 0 {
		t.Fatalf("clean turn result = %+v, want ToolFailures 0 (per-turn reset)", res)
	}
}

// ToolFailures is runtime-only: TurnResult is serialized into legacy
// child mail and records, which must not gain a tool-failure key.
func TestTurnResultToolFailuresNotSerialized(t *testing.T) {
	raw, err := json.Marshal(TurnResult{ID: "child", Status: TurnDone, ToolFailures: 3})
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(TurnResult{ID: "child", Status: TurnDone})
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(string(raw))
	if string(raw) != string(want) || strings.Contains(lower, "tool") || strings.Contains(lower, "fail") {
		t.Fatalf("TurnResult JSON = %s, want %s", raw, want)
	}
	var back TurnResult
	if err := json.Unmarshal([]byte(`{"id":"child","status":"done","ToolFailures":3,"tool_failures":3}`), &back); err != nil || back.ToolFailures != 0 {
		t.Fatalf("decoded ToolFailures = %d, err %v", back.ToolFailures, err)
	}
}
