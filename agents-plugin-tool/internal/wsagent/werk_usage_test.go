package wsagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func werkUsageTurn(t *testing.T, loop *werkLoop, prompt string) []TokenUsageDelta {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := loop.Send(prompt); err != nil {
		t.Fatal(err)
	}
	var usage []TokenUsageDelta
	for {
		select {
		case ev, ok := <-loop.Events():
			if !ok || ev.Fatal != nil || ev.TurnError != "" || ev.TurnErrorVal != nil || ev.ModelFailure != "" {
				t.Fatalf("Werk turn %q failed (open=%v): %+v", prompt, ok, ev)
			}
			usage = append(usage, ev.TokenUsages...)
			if ev.TurnEnd {
				return usage
			}
		case <-ctx.Done():
			t.Fatalf("waiting for Werk turn %q: %v", prompt, ctx.Err())
		}
	}
}

func TestWerkLoopReportsUsageWithTurnPinnedOpenAIAccount(t *testing.T) {
	t.Parallel()
	var active atomic.Pointer[string]
	acctA, acctB := "client-a", "client-b"
	active.Store(&acctA)

	var mu sync.Mutex
	var deltas []wsdashboard.WerkUsageDelta

	cost1, cost2 := 0.01, 0.02
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		func(_ context.Context, _ werk.Request) (*werk.Response, error) {
			// Simulate switching the active account mid-turn: the in-flight turn
			// must stay attributed to client-a.
			active.Store(&acctB)
			return &werk.Response{
				ID:     "r1",
				Model:  "gpt-5.4",
				Output: []json.RawMessage{json.RawMessage(`{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"turn 1"}]}`)},
				Usage:  werk.Usage{InputTokens: 300, OutputTokens: 50, CostUSD: &cost1},
			}, nil
		},
		func(_ context.Context, _ werk.Request) (*werk.Response, error) {
			return &werk.Response{
				ID:     "r2",
				Model:  "gpt-5.4",
				Output: []json.RawMessage{json.RawMessage(`{"type":"message","id":"m2","role":"assistant","content":[{"type":"output_text","text":"turn 2"}]}`)},
				Usage:  werk.Usage{InputTokens: 400, OutputTokens: 70, CostUSD: &cost2},
			}, nil
		},
	}}

	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Method string
			ID     json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		result := map[string]any{}
		switch call.Method {
		case "initialize":
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			result["tools"] = []any{}
		default:
			t.Errorf("unexpected MCP method %q", call.Method)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
	}))
	t.Cleanup(srv.Close)
	spec := StartSpec{
		Dir:             dir,
		Root:            dir,
		Env:             []string{"HOME=" + dir, "USERPROFILE=" + dir},
		MCPSession:      &MCPSession{URL: srv.URL, Token: "fixture"},
		Provider:        string(wscred.ProviderOpenAI),
		Model:           "gpt-5.4",
		PermissionLevel: PermissionReadOnly,
	}
	loop, err := startWerkLoopWithHooks(
		context.Background(),
		spec,
		model,
		func() string { return *active.Load() },
		func(d wsdashboard.WerkUsageDelta) {
			mu.Lock()
			deltas = append(deltas, d)
			mu.Unlock()
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loop.Close() })

	werkUsageTurn(t, loop, "first")
	werkUsageTurn(t, loop, "second")

	mu.Lock()
	defer mu.Unlock()
	if len(deltas) != 2 {
		t.Fatalf("deltas = %d, want 2: %+v", len(deltas), deltas)
	}
	if deltas[0].ProjectRoot != spec.Root || deltas[0].Provider != "openai" || deltas[0].AccountKey != "client-a" || deltas[0].Model != "gpt-5.4" || deltas[0].InputTokens != 300 || deltas[0].CostUSD != cost1 {
		t.Fatalf("turn 1 delta = %+v", deltas[0])
	}
	if deltas[1].ProjectRoot != spec.Root || deltas[1].Provider != "openai" || deltas[1].AccountKey != "client-b" || deltas[1].Model != "gpt-5.4" || deltas[1].InputTokens != 400 || deltas[1].CostUSD != cost2 {
		t.Fatalf("turn 2 delta = %+v", deltas[1])
	}
}

func TestWerkLoopEphemeralDeliversTokensWithoutCostCallback(t *testing.T) {
	t.Parallel()
	spec := StartSpec{
		Root: t.TempDir(), Ephemeral: true, Model: "gpt-5.4",
		Provider: string(wscred.ProviderOpenAI), PermissionLevel: PermissionReadOnly,
	}
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){werkMessage("done")}}
	var callbacks atomic.Int32
	loop, err := startWerkLoopWithHooks(context.Background(), spec, model, nil, func(wsdashboard.WerkUsageDelta) {
		callbacks.Add(1)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loop.Close() })

	// TurnEnd follows usage delivery and any synchronous cost callback.
	got := werkUsageTurn(t, loop, "ephemeral")
	if len(got) != 1 || got[0].Model != spec.Model || got[0].Input != 50 || got[0].CacheRead != 150 || got[0].Output != 20 {
		t.Fatalf("ephemeral mapper usage = %+v", got)
	}
	if n := callbacks.Load(); n != 0 {
		t.Fatalf("ephemeral cost callbacks = %d, want 0", n)
	}
}

func TestWerkMapperCompactionUsageAccumulatesCostWithoutClearingContext(t *testing.T) {
	t.Parallel()
	m := newWerkMapper("s1")
	c1, c2 := 0.25, 0.05
	evs := m.mapEvent(werk.Line{T: werk.LineUsage, Turn: 1, Model: "anthropic/claude-sonnet-4", InputTokens: 1000, OutputTokens: 100, Context: 1100, Window: 10000, CostUSD: &c1})
	if len(evs) != 1 || evs[0].Live == nil || evs[0].Live.Cost == nil || evs[0].Live.Cost.USD != 0.25 {
		t.Fatalf("unexpected regular usage events: %+v", evs)
	}
	// Compaction usage must not emit a zero-context KindStatus event,
	// yet its cost must accumulate for subsequent status lines.
	if compEvs := m.mapEvent(werk.Line{T: werk.LineUsage, Compaction: true, Model: "anthropic/claude-sonnet-4", InputTokens: 500, OutputTokens: 80, CostUSD: &c2}); len(compEvs) != 0 {
		t.Fatalf("compaction usage emitted unexpected live events: %+v", compEvs)
	}
	c3 := 0.10
	evs2 := m.mapEvent(werk.Line{T: werk.LineUsage, Turn: 2, Model: "anthropic/claude-sonnet-4", InputTokens: 200, OutputTokens: 40, Context: 240, Window: 10000, CostUSD: &c3})
	if len(evs2) != 1 || evs2[0].Live == nil || evs2[0].Live.Cost == nil || evs2[0].Live.Cost.USD < 0.399 || evs2[0].Live.Cost.USD > 0.401 {
		t.Fatalf("expected accumulated cost ~0.40 after compaction, got %+v", evs2)
	}
}
