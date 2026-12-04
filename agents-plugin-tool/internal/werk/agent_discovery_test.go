package werk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type discoveryWS struct {
	fakeWS
	list func(context.Context) ([]MCPTool, error)
}

func (w *discoveryWS) ListTools(ctx context.Context) ([]MCPTool, error) { return w.list(ctx) }

func discoveryAgent(t *testing.T, ws *discoveryWS, model *scripted) *Agent {
	t.Helper()
	a, err := New(Config{Dir: t.TempDir(), Root: t.TempDir(), Model: "vendor/model", Authority: AuthorityFull, WS: ws, Endpoint: model})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}
func discoveryTurn(t *testing.T, a *Agent, n int) {
	t.Helper()
	end, err := a.loop(context.Background(), context.Background(), n, "", a.newTurnSearchBudget(0))
	if err != nil || end.Reason != ReasonDone {
		t.Fatalf("turn: %+v, %v", end, err)
	}
}

func TestWebResearchCallsRunConcurrently(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	ws := &discoveryWS{}
	ws.list = func(context.Context) ([]MCPTool, error) {
		return []MCPTool{{Name: "web.research", InputSchema: json.RawMessage(`{"type":"object"}`)}}, nil
	}
	ws.byName = map[string]func(context.Context, json.RawMessage) (CallResult, error){
		"web.research": func(ctx context.Context, _ json.RawMessage) (CallResult, error) {
			entered <- struct{}{}
			select {
			case <-release:
				return CallResult{Text: "cited answer"}, nil
			case <-ctx.Done():
				return CallResult{}, ctx.Err()
			}
		}}
	model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		reply(callOf("a", "web_research", "{}"), callOf("b", "web_research", "{}")), reply(msgItem("done")),
	}}
	a := discoveryAgent(t, ws, model)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() { defer close(done); a.loop(ctx, ctx, 1, "", a.newTurnSearchBudget(0)) }()
	// Neither call can finish until both have entered.
	wstestutil.WaitSignal(t, "first research admitted", entered)
	wstestutil.WaitSignal(t, "second research admitted", entered)
	close(release)
	wstestutil.WaitSignal(t, "research turn complete", done)
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.peak != 2 {
		t.Fatalf("peak concurrency = %d", ws.peak)
	}
}

func TestToolDiscoveryRefreshesEachTurnAtSameAuthority(t *testing.T) {
	lists := 0
	ws := &discoveryWS{}
	ws.list = func(context.Context) ([]MCPTool, error) {
		lists++
		if lists == 2 {
			return []MCPTool{{Name: "web.research", InputSchema: json.RawMessage(`{"type":"object"}`)}}, nil
		}
		return nil, nil
	}
	model := &scripted{}
	// Every turn has two model iterations; only the first may list tools.
	for turn := 1; turn <= 3; turn++ {
		expected := turn == 2
		for iteration := 0; iteration < 2; iteration++ {
			first := iteration == 0
			model.steps = append(model.steps, func(ctx context.Context, req Request, h StreamHandler) (*Response, error) {
				found := false
				for _, tool := range req.Tools {
					if tool.Name == "web_research" {
						found = true
					}
				}
				if found != expected {
					t.Errorf("web_research visible=%v, want %v", found, expected)
				}
				if first {
					return reply(callOf("probe", "missing_tool", "{}"))(ctx, req, h)
				}
				return reply(msgItem("done"))(ctx, req, h)
			})
		}
	}
	a := discoveryAgent(t, ws, model)
	for turn := 1; turn <= 3; turn++ {
		discoveryTurn(t, a, turn)
		if lists != turn {
			t.Fatalf("turn %d: %d listings", turn, lists)
		}
	}
}

func TestToolDiscoveryRetriesFailedListingWithinTurn(t *testing.T) {
	lists := 0
	ws := &discoveryWS{}
	ws.list = func(context.Context) ([]MCPTool, error) {
		lists++
		if lists == 1 {
			return nil, errors.New("temporary listing failure")
		}
		return []MCPTool{{Name: "web.research", InputSchema: json.RawMessage(`{"type":"object"}`)}}, nil
	}
	model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
		reply(callOf("probe", "missing_tool", "{}")),
		func(ctx context.Context, req Request, h StreamHandler) (*Response, error) {
			found := false
			for _, tool := range req.Tools {
				if tool.Name == "web_research" {
					found = true
				}
			}
			if !found {
				t.Error("listing did not recover")
			}
			return reply(msgItem("done"))(ctx, req, h)
		},
	}}
	discoveryTurn(t, discoveryAgent(t, ws, model), 1)
	if lists != 2 {
		t.Fatalf("listings=%d, want 2", lists)
	}
}
