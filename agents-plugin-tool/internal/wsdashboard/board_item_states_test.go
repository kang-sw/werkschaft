package wsdashboard

import (
	"bufio"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestBoardItemStatesIncludesAllStatusesAndClosedTopics(t *testing.T) {
	board := &wswhiteboard.State{ClosedTopics: []string{"old"}}
	statuses := []string{wswhiteboard.StatusOpen, wswhiteboard.StatusAnswered, wswhiteboard.StatusAssumed, wswhiteboard.StatusCommented, wswhiteboard.StatusWithdrawn, wswhiteboard.StatusSuperseded}
	for i, status := range statuses {
		board.Items = append(board.Items, wswhiteboard.Item{ID: i + 1, Topic: "old", Class: "policy", Title: "Question", Status: status, Answer: "a", AnswerQuote: "because"})
	}
	got := BoardItemStates(board)
	if len(got) != len(statuses) || got["1"].State != "open" {
		t.Fatalf("states: %+v", got)
	}
	for id, state := range got {
		if id != "1" && state.State != "settled" {
			t.Errorf("%s: %+v", id, state)
		}
		if state.Answer != "a · because" || state.Class != "policy" || state.Title != "Question" {
			t.Errorf("%s metadata: %+v", id, state)
		}
	}
	if len(BoardItemStates(nil)) != 0 {
		t.Fatal("nil board must be empty")
	}
}

func TestBoardItemStreamResetDeltaAndRemoval(t *testing.T) {
	var stream boardItemStream
	next := map[string]BoardItemState{"1": {State: "open", Class: "check", Title: "one"}, "2": {State: "settled", Class: "policy", Title: "two"}}
	decode := func(raw []byte) map[string]any {
		t.Helper()
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := decode(stream.delta(next))
	if first["reset"] != true || len(first["items"].(map[string]any)) != 2 {
		t.Fatalf("reset: %v", first)
	}
	if raw := stream.delta(next); raw != nil {
		t.Fatalf("unchanged emitted %s", raw)
	}
	next["1"] = BoardItemState{State: "settled", Class: "check", Title: "one", Answer: "ok"}
	delete(next, "2")
	delta := decode(stream.delta(next))
	if delta["reset"] != false || len(delta["items"].(map[string]any)) != 1 || !reflect.DeepEqual(delta["removed"], []any{"2"}) {
		t.Fatalf("delta: %v", delta)
	}
	if raw := stream.delta(next); raw != nil {
		t.Fatalf("settled emitted again %s", raw)
	}
	var reconnect boardItemStream
	if decode(reconnect.delta(next))["reset"] != true {
		t.Fatal("reconnect must reset")
	}
}

func TestBoardItemStatesHydrationAndSSE(t *testing.T) {
	f := startPageFixture(t)
	initial := map[string]BoardItemState{"7": {State: "open", Class: "policy", Title: "</script><b>Question</b>"}}
	page := PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "same board"), BoardItemStates: initial}
	f.src.setPage("livesession", page)
	f.d.broker.wake("livesession")
	_, html := get(t, f.base+"/s/livesession?frame=1")
	if !strings.Contains(html, `id="wb-item-states"`) || !strings.Contains(html, `"state":"open"`) || strings.Contains(html, `</script><b>Question`) {
		t.Fatalf("missing or unsafe hydration: %.500s", html)
	}
	client := &http.Client{Transport: localhostTestHTTPTransport()}
	response, err := client.Get(f.base + "/s/livesession/events?frame=1&itemstates=1")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan sseEvent, 128)
	done := make(chan struct{})
	go func() { defer close(done); readEvents(t, bufio.NewReader(response.Body), events) }()
	t.Cleanup(func() { response.Body.Close(); wstestutil.WaitSignal(t, "item stream reader stopped", done) })
	next := func() string {
		t.Helper()
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
		defer timer.Stop()
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatal("stream ended")
				}
				if ev.name == "wb-items" {
					return ev.data
				}
			case <-timer.C:
				t.Fatal("no item state event")
			}
		}
	}
	if raw := next(); !strings.Contains(raw, `"reset":true`) {
		t.Fatal(raw)
	}
	// State changes while rendered board HTML stays byte-for-byte identical.
	page.BoardItemStates = map[string]BoardItemState{"7": {State: "settled", Class: "policy", Title: "Question", Answer: "a"}}
	f.src.setPage("livesession", page)
	f.d.broker.wake("livesession")
	if raw := next(); !strings.Contains(raw, `"reset":false`) || !strings.Contains(raw, `"state":"settled"`) {
		t.Fatal(raw)
	}
}

func TestBoardItemStatesEventsTouchNoFiles(t *testing.T) {
	board := &wswhiteboard.State{Items: []wswhiteboard.Item{{ID: 1, Class: "check", Title: "Verify", Status: wswhiteboard.StatusOpen}}}
	var stream boardItemStream
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 100; i++ {
		board.Items[0].Status = wswhiteboard.StatusOpen
		stream.delta(BoardItemStates(board))
		board.Items[0].Status = wswhiteboard.StatusAnswered
		stream.delta(BoardItemStates(board))
	}
	if ops := wsstate.FileIOCounters()["file_io_total"] - before; ops != 0 {
		t.Fatalf("projection/delta event file operations: %d", ops)
	}
	t.Log("200 projection/delta events: 0 instrumented file operations")
}
