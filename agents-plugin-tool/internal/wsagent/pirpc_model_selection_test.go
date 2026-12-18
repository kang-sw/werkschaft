package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The holder acknowledges model selection but leaves policy requests and
// turn settlement to the test, so each boundary can be inspected in order.
type piHostedFixture struct {
	*leadHarness
	host       *piFixtureHolders
	catalog    *piCatalogFixture
	id, holder string
	c          *conv
	proc       *pirpcProcess
	lead       bool
}

func newPiHostedFixture(t *testing.T, lead, managed, offline bool) *piHostedFixture {
	t.Helper()
	catalog := newPiCatalogFixture(t)
	catalog.offline.Store(offline)
	h, host := newPiRPCFixture(t, nil)
	// testConfig pins workers to native. Exercise the product defaults instead.
	h.opts.Config = wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	f := &piHostedFixture{leadHarness: h, host: host, catalog: catalog, lead: lead}
	reg := h.opts.Backends[BackendPiRPC]
	reg.Backend = catalog.backend
	h.opts.Backends[BackendPiRPC] = reg
	t.Setenv("PI_CODING_AGENT_DIR", catalog.backend.resolvedPiHome())
	if !managed {
		f.configure(t, false)
	}
	if !lead {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", piDeepSeekModel, BackendPiRPC, "low"); err != nil {
			t.Fatal(err)
		}
	}
	h.holders.onInput = f.input
	h.start()
	if lead {
		f.id = h.lead(BackendPiRPC, LeadOptions{Model: piDeepSeekModel, Effort: "low"}).ID
		h.send(f.id, "initial")
	} else {
		caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
		child, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "initial", Tier: BackendPiRPC + ".small", Authority: "workdir-write"})
		if err != nil {
			t.Fatal(err)
		}
		f.id = agentID(child.Address)
	}
	f.holder = h.holder(f.id)
	f.c = h.runner.conv(f.id)
	waitHolderSeqApplied(t, h, f.id, f.holder)
	f.c.do(func() { f.proc, _ = f.c.proc.(*pirpcProcess) })
	if f.proc == nil || host.managedCompaction(f.holder) != managed || f.proc.policy.managed.Load() != managed || len(h.holders.inputs(f.holder, "prompt")) != 1 {
		t.Fatal("Pi launch did not establish the requested owner before the first turn")
	}
	if home := f.proc.piHome; home != "" {
		t.Cleanup(func() { ClearPiRPCChoices(home) })
	}
	return f
}

func (f *piHostedFixture) input(holder string, data []byte, eof bool) {
	var req struct {
		ID, Type, Provider, ModelID string
		ModelMetadata               *piModelMetadata
	}
	if json.Unmarshal(data, &req) != nil {
		return
	}
	var body any = struct{}{}
	reason := ""
	switch req.Type {
	case "get_state":
		switch pirpcIDKind(req.ID) {
		case "policyState", "reattachState":
			return
		}
		f.host.mu.Lock()
		open := f.host.opened[holder]
		f.host.mu.Unlock()
		body = map[string]any{"sessionId": "session-" + holder, "wsManagedCompaction": open.managed, "autoCompactionEnabled": !open.managed,
			"model": map[string]any{"provider": "openrouter", "id": piDeepSeek, "contextWindow": 262144, "maxTokens": 235929, "wsMetadata": open.metadata}}
	case "get_available_models":
		body = json.RawMessage(`{"models":[{"provider":"openrouter","id":"test/bundled","contextWindow":123456}]}`)
	case "set_model":
		model := map[string]any{"provider": req.Provider, "id": req.ModelID, "contextWindow": 262144}
		switch req.ModelID {
		case "test/refuse":
			reason = "Model unavailable"
		case "test/bundled":
			if req.ModelMetadata != nil {
				reason = "bundled replacement"
			}
			model["wsBundled"] = true
			model["contextWindow"] = 123456
		default:
			if req.ModelMetadata == nil || req.ModelMetadata.ID != req.ModelID {
				reason = "missing selection metadata"
			}
			model["wsMetadata"] = req.ModelMetadata
		}
		body = model
	case "ws_compaction_policy", "compact":
		return
	}
	raw, _ := json.Marshal(map[string]any{"id": req.ID, "type": "response", "command": req.Type, "success": reason == "", "error": reason, "data": body})
	f.holders.out(holder, string(raw))
	if req.Type == "prompt" {
		f.holders.out(holder, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
	}
}

func (f *piHostedFixture) finishTurn(t *testing.T) {
	t.Helper()
	f.holders.out(f.holder, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"complete"}]}}`, `{"type":"turn_end"}`, `{"type":"agent_end","messages":[]}`, `{"type":"agent_settled"}`)
	waitHolderSeqApplied(t, f.leadHarness, f.id, f.holder)
	f.quiesce(f.id)
}

func (f *piHostedFixture) checkSelection(t *testing.T, id string, window int64, warning *ModelMetadataWarning) {
	t.Helper()
	st := f.state(f.id)
	sel := f.proc.m.selection.Load()
	if sel == nil || sel.model != id || sel.window != window || st.ContextWindow != window || st.Error != "" || st.PluginWarning != "" || st.Compactions != 0 || st.Compacting || !st.Process {
		t.Fatalf("selection=%+v window=%d error=%q process=%v compactions=%d", sel, st.ContextWindow, st.Error, st.Process, st.Compactions)
	}
	if (warning == nil) != (st.ModelMetadataWarning == nil) || warning != nil && *warning != *st.ModelMetadataWarning {
		t.Fatalf("warning=%+v want %+v", st.ModelMetadataWarning, warning)
	}
	encoded, err := json.Marshal(st)
	if err != nil || strings.Contains(string(encoded), `"model_metadata_warning"`) != (warning != nil) {
		t.Fatalf("warning field presence, err=%v", err)
	}
	if len(f.holders.inputs(f.holder, "steer"))+len(f.holders.inputs(f.holder, "follow_up")) != 0 || st.Held != 0 {
		t.Fatal("metadata change delivered agent input")
	}
	if _, ok := bundledPiRPCModel(f.proc.piHome, piDeepSeekModel); ok {
		t.Fatal("injected model appeared in shared inventory")
	}
}

func TestPiRPCModelWarningRolesAndRecovery(t *testing.T) {
	for _, role := range []string{"lead", "worker"} {
		t.Run(role, func(t *testing.T) {
			f := newPiHostedFixture(t, role == "lead", true, true)
			warning := &ModelMetadataWarning{Model: piDeepSeekModel, Source: "provisional", ContextWindow: 128000, MaxTokens: 8192}
			f.checkSelection(t, piDeepSeek, 0, warning)
			if f.proc.matchesWindow(AcquireSpec{Model: piDeepSeekModel}, 128000) || f.proc.matchesWindow(AcquireSpec{Model: piDeepSeekModel}, 262144) {
				t.Fatal("unverified window admitted")
			}
			f.finishTurn(t)
			model := piDeepSeekModel
			retry := func() {
				if _, err := f.runner.SetSettings(f.id, &model, nil); err != nil {
					t.Fatal(err)
				}
				waitHolderSeqApplied(t, f.leadHarness, f.id, f.holder)
			}
			snapshot := f.proc.m.selection.Load()
			retry()
			if f.proc.m.selection.Load() != snapshot || f.catalog.calls.Load() != 1 {
				t.Fatal("duplicate fallback republished the warning or retried within backoff")
			}
			f.catalog.offline.Store(false)
			f.catalog.advance(choicesFailTTL)
			retry()
			f.checkSelection(t, piDeepSeek, 1_000_000, nil)
			retry()
			if n := len(f.holders.inputs(f.holder, "set_model")); n != 2 || f.catalog.calls.Load() != 2 {
				t.Fatalf("same-ID attempts=%d catalog=%d", n, f.catalog.calls.Load())
			}
		})
	}
}

func TestPiRPCModelSelectionSwitchAndReject(t *testing.T) {
	f := newPiHostedFixture(t, true, true, false)
	f.finishTurn(t)
	set := func(model string) {
		if _, err := f.runner.SetSettings(f.id, &model, nil); err != nil {
			t.Fatal(err)
		}
		waitHolderSeqApplied(t, f.leadHarness, f.id, f.holder)
	}
	f.checkSelection(t, piDeepSeek, 1_000_000, nil)
	set("openrouter/test/bundled")
	f.checkSelection(t, "test/bundled", 123456, nil)
	set("openrouter/test/second")
	f.checkSelection(t, "test/second", 512000, nil)
	f.catalog.offline.Store(true)
	f.catalog.advance(choicesTTL)
	set(piDeepSeekModel)
	f.checkSelection(t, piDeepSeek, 1_000_000, &ModelMetadataWarning{Model: piDeepSeekModel, Source: "stale", ContextWindow: 1_000_000, MaxTokens: 65536, PricingKnown: true})
	f.catalog.offline.Store(false)
	f.catalog.advance(choicesFailTTL)
	set(piDeepSeekModel)
	f.checkSelection(t, piDeepSeek, 1_000_000, nil)
	set("openrouter/test/unknown")
	warning := &ModelMetadataWarning{Model: "openrouter/test/unknown", Source: "provisional", ContextWindow: 128000, MaxTokens: 8192}
	f.checkSelection(t, "test/unknown", 0, warning)
	before := f.record(f.id)
	refused, effort := "openrouter/test/refuse", "high"
	for _, deferSelection := range []bool{false, true} {
		if deferSelection {
			f.send(f.id, "next turn")
		}
		n := len(f.holders.inputs(f.holder, "set_model"))
		_, err := f.runner.SetSettings(f.id, &refused, &effort)
		if deferSelection {
			if err != nil || len(f.holders.inputs(f.holder, "set_model")) != n {
				t.Fatalf("switch not deferred: %v", err)
			}
			f.finishTurn(t)
		} else if !errors.Is(err, errPiModelRejected) {
			t.Fatalf("rejection=%v", err)
		}
		after := f.record(f.id)
		if after.Model != before.Model || after.Effort != before.Effort || after.HolderID != before.HolderID || len(f.holders.inputs(f.holder, "set_model")) != n+1 || len(f.holders.inputs(f.holder, "set_thinking_level")) != 0 {
			t.Fatalf("partial refused update deferred=%v model=%s effort=%s holder=%s", deferSelection, after.Model, after.Effort, after.HolderID)
		}
		f.checkSelection(t, "test/unknown", 0, warning)
	}
}

type piStatsReplies struct {
	captureLineReplies
	last controlAnswer
}

func (r *piStatsReplies) answer(_ string, a controlAnswer) { r.last = a }

func TestPiRPCModelMetadataUsage(t *testing.T) {
	f := newPiCatalogFixture(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	known := f.backend.modelMetadata(ctx, "", "", piDeepSeekModel)
	if known == nil || known.Cost == nil {
		t.Fatal("missing rates")
	}
	stale, unpriced := *known, *known
	stale.Source = "stale"
	unpriced.Cost = nil
	for _, tc := range []struct {
		name         string
		launch, host *piModelMetadata
		window       int64
		priced       bool
	}{
		{"legacy clone", known, nil, 1_000_000, true},
		{"legacy unknown", nil, nil, 0, false},
		{"catalog", known, known, 1_000_000, true},
		{"stale", &stale, &stale, 1_000_000, true},
		{"unknown price", &unpriced, &unpriced, 1_000_000, false},
		{"host neutral", known, piProvisionalMetadata(piDeepSeek), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newPiRPCMapper("session", t.TempDir(), false)
			m.startSelection(StartSpec{Model: piDeepSeekModel}, tc.launch, false)
			model := map[string]any{"provider": "openrouter", "id": piDeepSeek, "contextWindow": 262144, "maxTokens": 235929}
			if tc.host != nil {
				model["wsMetadata"] = tc.host
			}
			raw, _ := json.Marshal(model)
			replies := &piStatsReplies{}
			m.mapLine([]byte(fmt.Sprintf(`{"type":"response","id":"wspi/getState/1","success":true,"command":"get_state","data":{"model":%s}}`, raw)), replies)
			if !replies.last.ok || m.contextWindow != tc.window {
				t.Fatalf("get_state window=%d err=%v", m.contextWindow, replies.last.errVal)
			}
			check := func(live *wslive.Event) {
				t.Helper()
				if live == nil || live.Context == nil || live.Context.Window != tc.window || live.Context.Tokens == nil || *live.Context.Tokens != 1750 {
					t.Fatalf("usage=%+v", live)
				}
				pct := live.Context.Percent
				if tc.window == 0 && pct != nil || tc.window != 0 && (pct == nil || *pct != 0.175) {
					t.Fatalf("wrong usage percentage %v", pct)
				}
				// 1000*.10 + 250*.50 + 400*.02 + 100*.25 USD per million.
				if tc.priced && (live.Cost == nil || !live.Cost.Estimate || math.Abs(live.Cost.USD-0.000258) > 1e-12) || !tc.priced && live.Cost != nil {
					t.Fatalf("cost=%+v", live.Cost)
				}
			}
			const tokens = `"input":1000,"output":250,"cacheRead":400,"cacheWrite":100`
			stats := m.mapLine([]byte(`{"type":"response","id":"wspi/stats/1","success":true,"command":"get_session_stats","data":{"sessionId":"session","tokens":{`+tokens+`},"cost":19,"contextUsage":{"tokens":1750,"contextWindow":262144,"percent":99}}}`), replies)
			if len(stats) != 1 {
				t.Fatalf("stats count=%d", len(stats))
			}
			check(stats[0].Live)
			var projected pirpcSessionStatsData
			if json.Unmarshal(replies.last.body, &projected) != nil || projected.SessionID != "session" || projected.ContextUsage == nil || projected.ContextUsage.ContextWindow != tc.window || strings.Contains(string(replies.last.body), `"cost"`) != tc.priced || tc.priced && projected.Cost != stats[0].Live.Cost.USD {
				t.Fatalf("unsafe session stats: %s", replies.last.body)
			}
			for _, who := range []struct {
				provider, id string
				match        bool
			}{{"other", piDeepSeek, false}, {"openrouter", "other/id", false}, {"openrouter", piDeepSeek, true}} {
				events := m.mapLine([]byte(fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","provider":%q,"model":%q,"usage":{`+tokens+`,"cost":{"total":19}}}}`, who.provider, who.id)), replies)
				saw, accounted := false, false
				for _, ev := range events {
					if len(ev.TokenUsages) > 0 {
						accounted = true
					}
					if ev.Live != nil && (ev.Live.Cost != nil || ev.Live.Context != nil) {
						saw = true
						check(ev.Live)
					}
				}
				if !accounted || saw != who.match || m.model != piDeepSeek {
					t.Fatalf("usage %+v accounted=%v status=%v model=%s", who, accounted, saw, m.model)
				}
			}
		})
	}
}

func TestPiRPCModelMetadataRejectMalformedMarkers(t *testing.T) {
	m := newPiRPCMapper("", t.TempDir(), false)
	m.startSelection(StartSpec{Model: piDeepSeekModel}, nil, false)
	original := m.selection.Load()
	req := &piModelRequest{provider: "openrouter", model: "test/new"}
	for _, marker := range []string{
		`{"provider":"openrouter","id":"test/new","source":"catalog","contextWindow":100,"cost":{"input":1}}`,
		`{"provider":"openrouter","id":"test/new","source":"catalog","contextWindow":100,"compat":{}}`,
		`{"provider":"openrouter","id":"other/model","source":"catalog","contextWindow":100}`,
		strings.Repeat(" ", 4097) + `{"provider":"openrouter","id":"test/new","source":"catalog","contextWindow":100}`,
	} {
		if changed, err := m.selectModel(piSelectedModel{Provider: req.provider, ID: req.model, Metadata: json.RawMessage(marker)}, req); changed || !errors.Is(err, errPiModelRejected) || m.selection.Load() != original {
			t.Fatal("malformed host marker replaced active selection")
		}
	}
}

func TestPiRPCWindowIngress(t *testing.T) {
	for _, tc := range []struct {
		name, acquire string
		staleWindow   int64
		want          int
	}{
		{"provisional", piDeepSeekModel, 128000, 0},
		{"cloned", piDeepSeekModel, 262144, 0},
		{"other model", "openrouter/test/second", 1_000_000, 0},
		{"matching", piDeepSeekModel, 0, 1_000_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			fixture := newPiCatalogFixture(t)
			fixture.offline.Store(tc.staleWindow == 128000 || tc.staleWindow == 262144)
			meta := fixture.backend.modelMetadata(ctx, "", "", piDeepSeekModel)
			p := newPiAbortStub(func(p *pirpcProcess, req pirpcEnvelope) {
				p.feed([]byte(fmt.Sprintf(`{"type":"response","command":"prompt","id":%q,"success":true}`, req.ID)), 0, false)
				p.feed([]byte(`{"type":"message_end","message":{"role":"assistant","usage":{"input":5,"output":3}}}`), 0, false)
				// An already queued status may have been produced before a switch.
				if tc.staleWindow > 0 {
					p.emit(Event{Live: &wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Window: tc.staleWindow}}})
				}
				p.emit(Event{TurnEnd: true})
			})
			defer p.finish(nil)
			p.m.startSelection(StartSpec{Model: piDeepSeekModel}, meta, false)
			pool := newFoldPool(t, EphemeralPoolOptions{})
			slot := &ephemeralSlot{}
			slot.proc = p
			spec := AcquireSpec{Harness: BackendPiRPC, Model: tc.acquire}
			_, usage, _, _, err := pool.runTurn(ctx, slot, EphemeralRequest{Acquire: spec, Prompt: "local fixture"})
			if err != nil || usage == nil || usage.Input != 5 || usage.Output != 3 {
				t.Fatalf("turn usage=%+v err=%v", usage, err)
			}
			if got := pool.summaryWindowCache().ResolveWindow(ctx, summaryWindowKey(spec), nil); got.Observed != tc.want {
				t.Fatalf("observed=%d want %d", got.Observed, tc.want)
			}
		})
	}
}
