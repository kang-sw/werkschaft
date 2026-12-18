package wsagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func startWerkCostLoop(t *testing.T, spec StartSpec, model *werkModel, active func() string, onUsage func(wsdashboard.WerkUsageDelta)) *werkLoop {
	t.Helper()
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
	spec.MCPSession = &MCPSession{URL: srv.URL, Token: "fixture"}
	loop, err := startWerkLoopWithHooks(context.Background(), spec, model, active, onUsage)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loop.Close() })
	return loop
}

func werkCostMessageResponse(id, model string, usage werk.Usage) *werk.Response {
	item, _ := json.Marshal(map[string]any{"type": "message", "id": "msg_" + id, "role": "assistant",
		"content": []map[string]string{{"type": "output_text", "text": "done"}}})
	return &werk.Response{ID: id, Model: model, Output: []json.RawMessage{item}, Usage: usage}
}

func werkCostF(v float64) *float64 { return &v }

// nextWerkCostEvent asserts that emit delivered its event synchronously into
// the buffered channel instead of blocking on a raw receive.
func nextWerkCostEvent(t *testing.T, p *werkLoop) Event {
	t.Helper()
	select {
	case ev := <-p.events:
		return ev
	default:
		t.Fatal("emit did not deliver an event synchronously")
		return Event{}
	}
}

func newWerkCostManualLoop(root string, onUsage func(wsdashboard.WerkUsageDelta)) *werkLoop {
	p := &werkLoop{
		ctx:         context.Background(),
		events:      make(chan Event, 16),
		mapper:      newWerkMapper("werk-cost-session"),
		projectRoot: root,
		provider:    "openrouter",
		onUsage:     onUsage,
	}
	p.mapper.usageProvider = "openrouter"
	p.mapper.usageModel = "deepseek/deepseek-v4.1-flash-1214"
	p.setTurnAccount("client-pinned")
	return p
}

func TestWerkCostUsageLoopRegularCompactionThroughRegisteredRunner(t *testing.T) {
	t.Parallel()
	const sessionID = "0123456789abcdef"
	root, dir := t.TempDir(), t.TempDir()
	var active atomic.Pointer[string]
	acctA, acctB := "client-a", "client-b"
	active.Store(&acctA)

	var mu sync.Mutex
	var callbacks []wsdashboard.WerkUsageDelta
	recordCallback := func(d wsdashboard.WerkUsageDelta) {
		mu.Lock()
		callbacks = append(callbacks, d)
		mu.Unlock()
	}

	cost, costWrite := 0.00001126, int64(75)
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		func(_ context.Context, _ werk.Request) (*werk.Response, error) {
			active.Store(&acctB)
			return werkCostMessageResponse("resp-1", "deepseek/deepseek-v4.1-flash-1214", werk.Usage{
				InputTokens: 1200, OutputTokens: 60, CachedTokens: 900,
				CacheWriteTokens: &costWrite, ReasoningTokens: 15, CostUSD: &cost,
			}), nil
		},
	}}
	spec := StartSpec{
		Dir: dir, Root: root, Env: []string{"HOME=" + dir, "USERPROFILE=" + dir},
		SessionID: sessionID, Provider: string(wscred.ProviderOpenRouter),
		Model: "deepseek/deepseek-v4.1-flash-1214", PermissionLevel: PermissionReadOnly,
	}
	before := time.Now().UnixMilli()
	loop := startWerkCostLoop(t, spec, model, func() string { return *active.Load() }, recordCallback)
	deltas := werkUsageTurn(t, loop, "regular usage")
	after := time.Now().UnixMilli()

	if len(deltas) != 1 {
		t.Fatalf("regular loop emitted %d deltas, want 1: %+v", len(deltas), deltas)
	}
	regular := deltas[0]
	if regular.Harness != BackendWerk || regular.Provider != "openrouter" ||
		regular.Model != "openrouter/deepseek/deepseek-v4.1-flash-1214" ||
		regular.EventKind != werkUsageEventMessage || regular.EventID == "" || !strings.HasPrefix(regular.EventID, piUsageSourcePrefix) {
		t.Fatalf("regular delta identity = %+v", regular)
	}
	if regular.Input != 300 || regular.CacheRead != 900 || regular.CacheWrite != 75 || regular.Output != 60 {
		t.Fatalf("regular delta normalized tokens = %+v", regular)
	}
	if regular.ProjectRoot != root || regular.AccountKey != "client-a" || regular.Provider != "openrouter" {
		t.Fatalf("regular delta pinned attribution = %+v", regular)
	}
	if regular.Werk == nil || regular.Werk.Model != "deepseek/deepseek-v4.1-flash-1214" || regular.Werk.ReasoningTokens != 15 {
		t.Fatalf("regular delta werk detail = %+v", regular.Werk)
	}
	if regular.Cost.Total == nil || *regular.Cost.Total != cost ||
		regular.Cost.TotalFromProvider == nil || !*regular.Cost.TotalFromProvider ||
		regular.Cost.Input != nil || regular.Cost.Output != nil || regular.Cost.CacheRead != nil || regular.Cost.CacheWrite != nil {
		t.Fatalf("regular delta direct cost = %+v", regular.Cost)
	}
	atMs := regular.At.UnixMilli()
	if atMs < before || atMs > after {
		t.Fatalf("regular delta time %d outside observed [%d,%d]", atMs, before, after)
	}

	mu.Lock()
	if len(callbacks) != 1 {
		t.Fatalf("regular usage callbacks = %d, want 1: %+v", len(callbacks), callbacks)
	}
	cb := callbacks[0]
	mu.Unlock()
	if cb.ProjectRoot != root || cb.Provider != "openrouter" || cb.AccountKey != "client-a" ||
		cb.Model != "deepseek/deepseek-v4.1-flash-1214" || cb.InputTokens != 1200 || cb.CachedTokens != 900 ||
		cb.CacheWriteTokens != 75 || cb.OutputTokens != 60 || cb.ReasoningTokens != 15 ||
		cb.CostUSD != cost || cb.At != atMs {
		t.Fatalf("regular werk callback delta = %+v", cb)
	}

	// Feed the loop's delta through the registered runner policy.
	var got []TokenUsageDelta
	r := NewRunner(Options{Now: func() time.Time { return time.UnixMilli(atMs + 5000) },
		OnTokenUsage: func(d TokenUsageDelta) { got = append(got, d) }})
	if !r.lifecycleOrDefault(BackendWerk).SourceEventTokenUsage {
		t.Fatal("registered Werk lifecycle does not declare source-event usage")
	}
	c := &conv{r: r, rec: Record{
		Root: root, ReplyID: "werk-reply", HolderID: "holder", Backend: BackendWerk,
		AccountSlotID: "ignored-slot", Model: "ignored-model", Parent: &ParentRef{ReplyID: "parent-root"},
	}}
	c.handle(Event{TokenUsages: deltas})
	if len(got) != 1 {
		t.Fatalf("registered runner emitted %d regular deltas, want 1: %+v", len(got), got)
	}
	ran := got[0]
	if ran.ReplyID != "werk-reply" || ran.AgentID != "werk-reply" || ran.ParentID != "parent-root" || ran.RootReplyID != "parent-root" ||
		ran.ProjectRoot != root || !ran.SourceEventTokenUsage || ran.EventID != regular.EventID ||
		ran.Provider != regular.Provider || ran.Model != regular.Model || ran.AccountKey != "client-a" ||
		ran.EventKind != regular.EventKind || !ran.At.Equal(regular.At) ||
		ran.Input != 300 || ran.CacheRead != 900 || ran.CacheWrite != 75 || ran.Output != 60 ||
		ran.Werk == nil || ran.Werk.ReasoningTokens != 15 || ran.Cost.Total == nil || *ran.Cost.Total != cost ||
		ran.Cost.TotalFromProvider == nil || !*ran.Cost.TotalFromProvider {
		t.Fatalf("registered runner regular delta = %+v", ran)
	}
	c.handle(Event{Replay: true, TokenUsages: deltas})
	if len(got) != 1 {
		t.Fatalf("replayed regular usage emitted callbacks: %+v", got)
	}

	// Compaction usage through the loop emit path, with the same response id.
	compAt := time.Date(2026, 12, 17, 1, 2, 3, 456000000, time.UTC).UnixMilli()
	compCost, compCW := 0.42, int64(25)
	var compCallbacks []wsdashboard.WerkUsageDelta
	p := newWerkCostManualLoop(root, func(d wsdashboard.WerkUsageDelta) { compCallbacks = append(compCallbacks, d) })
	p.emit(werk.Line{
		T: werk.LineUsage, Compaction: true, Response: "resp-1", Model: "deepseek/deepseek-v4.1-flash-1214",
		InputTokens: 500, CachedTokens: 400, CacheWriteTokens: &compCW, OutputTokens: 80,
		ReasoningTokens: 9, CostUSD: &compCost, At: compAt,
	})
	compEvent := nextWerkCostEvent(t, p)
	if len(compEvent.TokenUsages) != 1 {
		t.Fatalf("compaction emit deltas = %+v", compEvent.TokenUsages)
	}
	comp := compEvent.TokenUsages[0]
	if comp.EventKind != werkUsageEventCompaction || comp.Model != "openrouter/deepseek/deepseek-v4.1-flash-1214" ||
		comp.Input != 100 || comp.CacheRead != 400 || comp.CacheWrite != 25 || comp.Output != 80 ||
		comp.ProjectRoot != root || comp.AccountKey != "client-pinned" ||
		!comp.At.Equal(time.UnixMilli(compAt)) || comp.EventID == "" || comp.EventID == regular.EventID ||
		comp.Werk == nil || comp.Werk.ReasoningTokens != 9 || comp.Cost.Total == nil || *comp.Cost.Total != compCost ||
		comp.Cost.TotalFromProvider == nil || !*comp.Cost.TotalFromProvider {
		t.Fatalf("compaction loop delta = %+v", comp)
	}
	if len(compCallbacks) != 1 || compCallbacks[0].InputTokens != 500 || compCallbacks[0].CachedTokens != 400 ||
		compCallbacks[0].ReasoningTokens != 9 || compCallbacks[0].At != compAt || compCallbacks[0].CostUSD != compCost ||
		compCallbacks[0].ProjectRoot != root || compCallbacks[0].AccountKey != "client-pinned" || compCallbacks[0].Provider != "openrouter" {
		t.Fatalf("compaction callback delta = %+v", compCallbacks)
	}

	c.handle(Event{TokenUsages: compEvent.TokenUsages})
	if len(got) != 2 {
		t.Fatalf("registered runner emitted %d total deltas, want 2: %+v", len(got), got)
	}
	ranComp := got[1]
	if !ranComp.SourceEventTokenUsage || ranComp.EventKind != werkUsageEventCompaction ||
		ranComp.EventID != comp.EventID || ranComp.EventID == ran.EventID ||
		ranComp.Input != 100 || ranComp.CacheRead != 400 || ranComp.CacheWrite != 25 || ranComp.Output != 80 ||
		ranComp.AccountKey != "client-pinned" || ranComp.ProjectRoot != root || !ranComp.At.Equal(time.UnixMilli(compAt)) ||
		ranComp.Werk == nil || ranComp.Werk.ReasoningTokens != 9 || ranComp.Cost.Total == nil || *ranComp.Cost.Total != compCost {
		t.Fatalf("registered runner compaction delta = %+v", ranComp)
	}
}

func TestWerkUsageStableReplayIDsFallbackAndCostPresence(t *testing.T) {
	t.Parallel()
	m := newWerkMapper("werk-ids")
	m.usageProvider = "openrouter"
	m.usageModel = "deepseek/deepseek-v4.1-flash-1214"
	base := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC).UnixMilli()
	msgLine := werk.Line{T: werk.LineUsage, Response: "resp-same", Model: "deepseek/deepseek-v4.1-flash-1214", InputTokens: 10, OutputTokens: 5, At: base}
	compLine := werk.Line{T: werk.LineUsage, Compaction: true, Response: "resp-same", Model: "deepseek/deepseek-v4.1-flash-1214", InputTokens: 10, OutputTokens: 5, At: base}

	msg1 := collectTokenUsages(m.mapEvent(msgLine))
	msg2 := collectTokenUsages(m.mapEvent(msgLine))
	if len(msg1) != 1 || len(msg2) != 1 {
		t.Fatalf("mapper delta counts msg=%d/%d", len(msg1), len(msg2))
	}
	if msg1[0].EventID == "" || msg1[0].EventID != msg2[0].EventID || !strings.HasPrefix(msg1[0].EventID, piUsageSourcePrefix) {
		t.Fatalf("message id not replay stable: %q / %q", msg1[0].EventID, msg2[0].EventID)
	}
	// Compaction usage reaches the event stream from the loop's usage emit
	// path; the mapper itself keeps only its live cost accumulation.
	compLoop := newWerkCostManualLoop("/root", nil)
	compEmit := func(line werk.Line) []TokenUsageDelta {
		compLoop.emit(line)
		return collectTokenUsages([]Event{nextWerkCostEvent(t, compLoop)})
	}
	if legacy := collectTokenUsages(m.mapEvent(compLine)); len(legacy) != 0 {
		t.Fatalf("mapper compaction emitted token deltas: %+v", legacy)
	}
	comp1 := compEmit(compLine)
	comp2 := compEmit(compLine)
	compReplayLine := compLine
	compReplayLine.Replayed = true
	compReplay := compEmit(compReplayLine)
	if len(comp1) != 1 || len(comp2) != 1 || len(compReplay) != 1 {
		t.Fatalf("compaction delta counts %d/%d/%d", len(comp1), len(comp2), len(compReplay))
	}
	if comp1[0].EventKind != werkUsageEventCompaction || comp1[0].EventID == "" || comp1[0].EventID != comp2[0].EventID ||
		comp1[0].EventID != compReplay[0].EventID || comp1[0].EventID == msg1[0].EventID {
		t.Fatalf("compaction id not kind separated/stable: comp=%q/%q replay=%q msg=%q", comp1[0].EventID, comp2[0].EventID, compReplay[0].EventID, msg1[0].EventID)
	}
	replayLine := msgLine
	replayLine.Replayed = true
	if replayed := collectTokenUsages(m.mapEvent(replayLine)); len(replayed) != 1 || replayed[0].EventID != msg1[0].EventID {
		t.Fatalf("replayed response id changed: %+v vs %+v", replayed, msg1[0])
	}

	noIDLine := msgLine
	noIDLine.Response = ""
	noID1 := collectTokenUsages(m.mapEvent(noIDLine))
	noID2 := collectTokenUsages(m.mapEvent(noIDLine))
	if len(noID1) != 1 || len(noID2) != 1 || noID1[0].EventID == "" || noID2[0].EventID == "" ||
		noID1[0].EventID == noID2[0].EventID || !strings.HasPrefix(noID1[0].EventID, piUsageSourcePrefix) {
		t.Fatalf("live no-id fallback ids = %q / %q", noID1[0].EventID, noID2[0].EventID)
	}
	noIDReplayLine := noIDLine
	noIDReplayLine.Replayed = true
	noIDReplay := collectTokenUsages(m.mapEvent(noIDReplayLine))
	if len(noIDReplay) != 1 || noIDReplay[0].EventID != "" {
		t.Fatalf("replayed no-id minted an id: %+v", noIDReplay)
	}

	// Through the registered runner: source-event id preserved when present,
	// sequence fallback for replayed no-id at seq>0, no counter mint at seq0.
	var got []TokenUsageDelta
	r := NewRunner(Options{Now: func() time.Time { return time.UnixMilli(base + 1000) },
		OnTokenUsage: func(d TokenUsageDelta) { got = append(got, d) }})
	c := &conv{r: r, rec: Record{Root: "/root", ReplyID: "child", HolderID: "holder", Backend: BackendWerk, Model: "fallback"}}
	c.handle(Event{TokenUsages: append(msg1, comp1...)})
	if len(got) != 2 || !got[0].SourceEventTokenUsage || !got[1].SourceEventTokenUsage ||
		got[0].EventID != msg1[0].EventID || got[1].EventID != comp1[0].EventID || got[0].EventKind != werkUsageEventMessage ||
		got[1].EventKind != werkUsageEventCompaction {
		t.Fatalf("registered runner kind/id forwarding = %+v", got)
	}
	got = nil
	c.emitTokenUsages(7, noIDReplay)
	c.emitTokenUsages(0, noIDReplay)
	if len(got) != 2 || !got[0].SourceEventTokenUsage || got[0].EventID != "child:holder:7:0" ||
		got[1].EventID != "" || !got[1].SourceEventTokenUsage {
		t.Fatalf("registered runner no-id replay fallback = %+v", got)
	}

	// Cost presence: direct, explicit zero, missing, cost-only non-zero and zero.
	var costCallbacks []wsdashboard.WerkUsageDelta
	p := newWerkCostManualLoop("/root", func(d wsdashboard.WerkUsageDelta) { costCallbacks = append(costCallbacks, d) })
	lines := []werk.Line{
		{T: werk.LineUsage, Response: "c-direct", Model: "deepseek/deepseek-v4.1-flash-1214", InputTokens: 10, OutputTokens: 5, CostUSD: werkCostF(0.25), At: base},
		{T: werk.LineUsage, Response: "c-zero", Model: "deepseek/deepseek-v4.1-flash-1214", InputTokens: 10, OutputTokens: 5, CostUSD: werkCostF(0), At: base + 1},
		{T: werk.LineUsage, Response: "c-missing", Model: "deepseek/deepseek-v4.1-flash-1214", InputTokens: 10, OutputTokens: 5, At: base + 2},
		{T: werk.LineUsage, Response: "c-cost-only", Model: "deepseek/deepseek-v4.1-flash-1214", CostUSD: werkCostF(0.5), At: base + 3},
		{T: werk.LineUsage, Response: "c-cost-only-zero", Model: "deepseek/deepseek-v4.1-flash-1214", CostUSD: werkCostF(0), At: base + 4},
	}
	var collected []TokenUsageDelta
	for _, line := range lines {
		p.emit(line)
		ev := nextWerkCostEvent(t, p)
		if len(ev.TokenUsages) != 1 {
			t.Fatalf("cost presence line %q deltas = %+v", line.Response, ev.TokenUsages)
		}
		collected = append(collected, ev.TokenUsages[0])
	}
	if len(collected) != len(lines) {
		t.Fatalf("cost presence deltas = %d, want %d", len(collected), len(lines))
	}
	direct, zero, missing, costOnly, costOnlyZero := collected[0], collected[1], collected[2], collected[3], collected[4]
	if direct.Cost.Total == nil || *direct.Cost.Total != 0.25 || direct.Cost.TotalFromProvider == nil || !*direct.Cost.TotalFromProvider {
		t.Fatalf("direct cost = %+v", direct.Cost)
	}
	if zero.Cost.Total == nil || *zero.Cost.Total != 0 || zero.Cost.TotalFromProvider == nil || !*zero.Cost.TotalFromProvider {
		t.Fatalf("explicit zero cost = %+v", zero.Cost)
	}
	if missing.Cost.Total != nil || missing.Cost.TotalFromProvider != nil || missing.Cost.Input != nil || missing.Cost.Output != nil ||
		missing.Cost.CacheRead != nil || missing.Cost.CacheWrite != nil {
		t.Fatalf("missing cost became present: %+v", missing.Cost)
	}
	if costOnly.Input != 0 || costOnly.Output != 0 || costOnly.CacheRead != 0 || costOnly.CacheWrite != 0 ||
		costOnly.Cost.Total == nil || *costOnly.Cost.Total != 0.5 || costOnly.Cost.TotalFromProvider == nil || !*costOnly.Cost.TotalFromProvider ||
		costOnly.Werk == nil || costOnly.EventID == "" {
		t.Fatalf("cost-only delta = %+v", costOnly)
	}
	if costOnlyZero.Cost.Total == nil || *costOnlyZero.Cost.Total != 0 || costOnlyZero.Cost.TotalFromProvider == nil || !*costOnlyZero.Cost.TotalFromProvider ||
		costOnlyZero.Input+costOnlyZero.Output+costOnlyZero.CacheRead+costOnlyZero.CacheWrite != 0 {
		t.Fatalf("cost-only zero delta = %+v", costOnlyZero)
	}
	for i, d := range collected {
		if !d.At.Equal(time.UnixMilli(base + int64(i))) {
			t.Fatalf("line %d original time = %v, want %d", i, d.At, base+int64(i))
		}
	}
	if len(costCallbacks) != len(lines) {
		t.Fatalf("cost presence callbacks = %d, want %d", len(costCallbacks), len(lines))
	}

	// The collected cost deltas pass through the registered runner unchanged.
	got = nil
	c.handle(Event{TokenUsages: collected})
	if len(got) != len(collected) {
		t.Fatalf("registered runner cost deltas = %d, want %d", len(got), len(collected))
	}
	for i := range got {
		if got[i].EventID != collected[i].EventID || got[i].EventKind != collected[i].EventKind ||
			got[i].Input != collected[i].Input || got[i].Output != collected[i].Output ||
			!got[i].At.Equal(collected[i].At) {
			t.Fatalf("runner cost delta %d changed: %+v vs %+v", i, got[i], collected[i])
		}
	}
	if got[0].Cost.Total == nil || *got[0].Cost.Total != 0.25 || got[1].Cost.Total == nil || *got[1].Cost.Total != 0 ||
		got[2].Cost.Total != nil || got[3].Cost.Total == nil || *got[3].Cost.Total != 0.5 {
		t.Fatalf("runner cost presence changed = %+v", got)
	}
}

func TestWerkUsageLoopEphemeralNoProjectLeakOrDuplicateCallback(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cost, cw := 0.125, int64(10)
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		func(context.Context, werk.Request) (*werk.Response, error) {
			return werkCostMessageResponse("ephemeral-resp", "deepseek/deepseek-v4.1-flash-1214", werk.Usage{
				InputTokens: 200, OutputTokens: 20, CachedTokens: 150,
				CacheWriteTokens: &cw, ReasoningTokens: 4, CostUSD: &cost,
			}), nil
		},
	}}
	var callbacks atomic.Int32
	spec := StartSpec{
		Root: root, Ephemeral: true, Model: "deepseek/deepseek-v4.1-flash-1214",
		Provider: string(wscred.ProviderOpenRouter), PermissionLevel: PermissionReadOnly,
	}
	loop, err := startWerkLoopWithHooks(context.Background(), spec, model, nil, func(wsdashboard.WerkUsageDelta) {
		callbacks.Add(1)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loop.Close() })
	deltas := werkUsageTurn(t, loop, "ephemeral")
	if len(deltas) != 1 {
		t.Fatalf("ephemeral deltas = %d, want 1: %+v", len(deltas), deltas)
	}
	d := deltas[0]
	if d.ProjectRoot != "" {
		t.Fatalf("ephemeral delta leaked project root: %+v", d)
	}
	if d.Harness != BackendWerk || d.Provider != "openrouter" || d.Model != "openrouter/deepseek/deepseek-v4.1-flash-1214" ||
		d.Input != 50 || d.CacheRead != 150 || d.CacheWrite != 10 || d.Output != 20 ||
		d.Cost.Total == nil || *d.Cost.Total != cost || d.Cost.TotalFromProvider == nil || !*d.Cost.TotalFromProvider ||
		d.Werk == nil || d.Werk.Model != "deepseek/deepseek-v4.1-flash-1214" || d.Werk.ReasoningTokens != 4 ||
		d.EventKind != werkUsageEventMessage || d.EventID == "" {
		t.Fatalf("ephemeral delta = %+v", d)
	}
	if n := callbacks.Load(); n != 0 {
		t.Fatalf("ephemeral loop invoked duplicate cost callbacks = %d", n)
	}
	var got []TokenUsageDelta
	r := NewRunner(Options{OnTokenUsage: func(d TokenUsageDelta) { got = append(got, d) }})
	c := &conv{r: r, rec: Record{Root: root, ReplyID: "ephemeral-reply", HolderID: "h", Backend: BackendWerk, Model: "fallback"}}
	c.handle(Event{Replay: true, TokenUsages: deltas})
	if len(got) != 0 {
		t.Fatalf("replayed ephemeral event emitted %+v", got)
	}
	if workCost := werkReportedCost(&cost); workCost.Total == nil || *workCost.Total != cost || workCost.TotalFromProvider == nil || !*workCost.TotalFromProvider {
		t.Fatalf("werkReportedCost direct = %+v", workCost)
	}
	if workZero := werkReportedCost(werkCostF(0)); workZero.Total == nil || *workZero.Total != 0 || workZero.TotalFromProvider == nil || !*workZero.TotalFromProvider {
		t.Fatalf("werkReportedCost zero = %+v", workZero)
	}
	if workMissing := werkReportedCost(nil); workMissing.Total != nil || workMissing.TotalFromProvider != nil {
		t.Fatalf("werkReportedCost missing = %+v", workMissing)
	}
	if workNeg := werkReportedCost(werkCostF(-1)); workNeg.Total != nil || workNeg.TotalFromProvider != nil {
		t.Fatalf("werkReportedCost negative = %+v", workNeg)
	}
}
