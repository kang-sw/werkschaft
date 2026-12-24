package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

type tierRootBinding struct{ replyID string }

func (b tierRootBinding) CallerBackend(_, _ string) string         { return "" }
func (b tierRootBinding) CallerRefusal(_, _ string) string         { return "" }
func (b tierRootBinding) CallerRootLeadHarness(_, _ string) string { return "claude" }
func (b tierRootBinding) RootLeadHarness(c wsagent.AgentCaller) string {
	if c.Parent.ReplyID == b.replyID {
		return "claude"
	}
	return c.Harness
}

func TestResolveAgentTierDynamicLeadContext(t *testing.T) {
	f := roleRenderFixture(t)
	f.s.callerBinding = tierRootBinding{replyID: f.s.mailboxReplyID(f.leadKey)}
	setRouting(t, f.s, `{"nodes":{"implement":{"*":"@lead.*","small":"@caller.large"}}}`)
	for _, tc := range []struct{ token, caller, lead, want string }{
		{"implement:medium", "codex", "claude", "claude"},
		{"implement:small", "codex", "claude", "codex"},
		{"implement:medium", "codex", "codex", "codex"},
	} {
		got, err := f.s.resolveAgentTier(tc.token, tc.caller, "", tc.lead)
		if err != nil || got.Backend != tc.want {
			t.Fatalf("%+v: %+v %v", tc, got, err)
		}
	}
	for _, token := range []string{"@caller.large", "@lead.*", "@lead.haiku", "@lead"} {
		if _, err := f.s.resolveAgentTier(token, "codex", ""); err == nil || !strings.Contains(err.Error(), "pointer targets") {
			t.Fatalf("%s: %v", token, err)
		}
	}
	resp := callToolOnce(t, f.s, 7, "config.resolve_agent", map[string]any{"tier": "implement:medium", "harness": "codex", "session_key": f.leadKey, "format": "json"})
	if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), `"backend":"claude"`) {
		t.Fatalf("key discovery: %s", resp)
	}
	resp = callToolOnce(t, f.s, 8, "config.resolve_agent", map[string]any{"tier": "implement:medium", "harness": "codex", "session_key": f.leadKey, "lead_harness": "codex", "format": "json"})
	if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), `"backend":"codex"`) {
		t.Fatalf("explicit precedence: %s", resp)
	}
	// Without a discovery key, the simulation follows its caller harness even
	// when the server connection belongs to a different root harness.
	resp = callToolOnce(t, f.s, 9, "config.resolve_agent", map[string]any{"tier": "implement:medium", "harness": "codex", "format": "json"})
	if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), `"backend":"codex"`) {
		t.Fatalf("no-key caller fallback: %s", resp)
	}
	// Render metadata carries the actual root harness's binding.
	lines := renderResponse(t, f.s, f.leadKey, "role-pb", codexInitDaemon, nil)
	if got := metadata(lines); !strings.Contains(got, "recommended-tier: claude.medium") {
		t.Fatalf("render: %s", got)
	}
}

func TestDashboardTierRoutingDynamicTerminals(t *testing.T) {
	rsrc, opts := dashboardTierFixture(t)
	draft := json.RawMessage(`{"nodes":{"caller":{},"lead":{},"review":{"*":"@lead.*","small":"@caller.large"}},"bare":{"medium":"@lead.small"}}`)
	view, err := dashboardTierRoutingScopedViewForLead(rsrc, opts, wsconfig.ScopeProject, draft, "codex", "claude", nil)
	if err != nil || view.Error != "" || view.LeadHarness != "claude" {
		t.Fatalf("view: %+v %v", view, err)
	}
	node := tierViewNode(t, view, "review")
	if node.Edges[0].Kind != "@lead" || node.Edges[0].To != "claude" || node.Edges[0].Dangling {
		t.Fatalf("lead edge: %+v", node.Edges)
	}
	if node.Edges[1].Kind != "@caller" || node.Edges[1].To != "codex" {
		t.Fatalf("caller edge: %+v", node.Edges)
	}
	lead := tierViewRoute(t, node, "medium")
	caller := tierViewRoute(t, node, "small")
	if lead.Harness != "claude" || lead.CallerFallthrough || !strings.Contains(lead.Trace, "[@lead]") || caller.Harness != "codex" || caller.Resolved != "large" || !strings.Contains(caller.Trace, "[@caller]") {
		t.Fatalf("routes: %+v %+v", lead, caller)
	}
	if view.Bare[1].Dangling || view.Bare[1].Route.Harness != "claude" || view.Bare[1].Route.Resolved != "small" {
		t.Fatalf("bare: %+v", view.Bare)
	}
}

func TestDynamicTierClassifierUsesRootLeadHarness(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	f.server.callerBinding = tierRootBinding{}
	setRouting(t, f.server, `{"nodes":{"decision":{"*":"@lead.small"}}}`)
	spec, ok := f.server.resolveDynamicClassifier("codex", f.cfg)
	if !ok || spec.Harness != "claude" || spec.Model != "claude-haiku-test" {
		t.Fatalf("classifier: %+v %v", spec, ok)
	}
	if !f.server.validateDynamicTierChoice("explore:large", "codex", f.cfg) {
		t.Fatal("root route choice refused")
	}
	if !f.server.validateDynamicTierChoice("@lead.large", "codex", f.cfg) {
		t.Fatal("concrete direct lead target refused")
	}
}

func TestResolveAgentTierRefusesDynamicAliasAtResolution(t *testing.T) {
	f := roleRenderFixture(t)
	r := wsconfig.NewResolver(f.s.configOptions(), nil, nil, nil)
	if err := r.Set(wsconfig.ItemAgentTierAliases, "bad=@lead.large good=codex.large", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.resolveAgentTier("bad", "codex", ""); err == nil || !strings.Contains(err.Error(), "pointer targets") {
		t.Fatalf("bad alias: %v", err)
	}
	if _, err := f.s.resolveAgentTier("good", "codex", ""); err != nil {
		t.Fatalf("good alias: %v", err)
	}
}

func TestResolveAgentTierDynamicSymbolicCaller(t *testing.T) {
	f := roleRenderFixture(t)
	for _, target := range []string{"@caller.*", "@lead.small"} {
		setRouting(t, f.s, `{"nodes":{"implement":{"*":"`+target+`"}}}`)
		wantSize := "medium"
		if target == "@lead.small" {
			wantSize = "small"
		}
		// The unknown-caller preview retains the existing default-bucket
		// binding while its trace keeps the dynamic terminal symbolic.
		backend, model, effort, from, err := wsconfig.ResolveAgentTierForHarness(f.s.configOptions(), wantSize, "")
		if err != nil {
			t.Fatal(err)
		}
		want := resolveAgentTierResult{Backend: backend, Model: model, Effort: effort, ResolvedFrom: from}
		got, err := f.s.resolveAgentTier("implement:medium", "", "")
		if err != nil || !strings.Contains(got.Trace, "["+strings.Split(target, ".")[0]+"]") {
			t.Fatalf("%s: %+v %v", target, got, err)
		}
		got.Trace = ""
		if got != want {
			t.Fatalf("%s: got %+v want %+v", target, got, want)
		}
	}
}

// tierBundleBinding is a runner-memory fake that also reads tier bundles:
// the session key replyID's record runs on backend from callerBundle, under
// a root lead on leadHarness launched from leadBundle. The connection reads
// (CallerBackend/CallerTierBundles) answer the same record.
type tierBundleBinding struct {
	replyID, backend, leadHarness string
	callerBundle, leadBundle      string
}

func (b tierBundleBinding) CallerBackend(_, _ string) string         { return b.backend }
func (b tierBundleBinding) CallerRefusal(_, _ string) string         { return "" }
func (b tierBundleBinding) CallerRootLeadHarness(_, _ string) string { return b.leadHarness }
func (b tierBundleBinding) RootLeadHarness(c wsagent.AgentCaller) string {
	if c.Parent.ReplyID == b.replyID {
		return b.leadHarness
	}
	return c.Harness
}
func (b tierBundleBinding) TierBundles(c wsagent.AgentCaller) (string, string) {
	if c.Parent.ReplyID != b.replyID {
		return "", ""
	}
	callerBundle := b.callerBundle
	if c.Harness != b.backend {
		// The runner pairs a record's bundle with the harness it launched.
		callerBundle = ""
	}
	return callerBundle, b.leadBundle
}
func (b tierBundleBinding) CallerTierBundles(_, _ string) (string, string) {
	return b.callerBundle, b.leadBundle
}

const tierBundleContextRouting = `{"nodes":{"implement":{"*":"@caller.*","xlarge":"@lead.*"}},` +
	`"bundles":{"split":{"slots":{"medium":{"harness":"claude","model":"fast"},"xlarge":{"harness":"claude","model":"deep"}}},` +
	`"solo":{"harness":"codex","model":"solo-model"}}}`

func tierBundleContextFixture(t *testing.T, binding tierBundleBinding) *piRecordFixture {
	t.Helper()
	f := roleRenderFixture(t)
	binding.replyID = f.s.mailboxReplyID(f.leadKey)
	f.s.callerBinding = binding
	f.s.rootMu.Lock()
	f.s.sessionHarness = "codex"
	f.s.rootMu.Unlock()
	setRouting(t, f.s, tierBundleContextRouting)
	return f
}

func resolveAgentJSON(t *testing.T, s *Server, args map[string]any) resolveAgentTierResult {
	t.Helper()
	args["format"] = "json"
	resp := callToolOnce(t, s, 31, "config.resolve_agent", args)
	if toolIsError(t, resp) {
		t.Fatalf("%v: %s", args, toolText(t, resp))
	}
	var got resolveAgentTierResult
	if err := json.Unmarshal([]byte(toolText(t, resp)), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func isBundleHit(got resolveAgentTierResult, backend, model string) bool {
	return got.ResolvedFrom == "bundle" && got.Backend == backend && got.Model == model
}

func isHarnessOnly(got resolveAgentTierResult, backend string) bool {
	return got.ResolvedFrom != "bundle" && got.Backend == backend
}

// A session-discovered caller bundle is bundle-first for @caller: a defined
// slot hits, an empty slot falls back to the caller harness.
func TestConfigResolveAgentSessionCallerBundle(t *testing.T) {
	f := tierBundleContextFixture(t, tierBundleBinding{backend: "codex", leadHarness: "claude", callerBundle: "split"})
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:medium", "session_key": f.leadKey}); !isBundleHit(got, "claude", "fast") || !strings.Contains(got.Trace, "split:medium") {
		t.Fatalf("slot hit = %+v", got)
	}
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:large", "session_key": f.leadKey}); !isHarnessOnly(got, "codex") {
		t.Fatalf("empty slot = %+v", got)
	}
}

// A single-slot bundle stays on itself at every size, for either side.
func TestConfigResolveAgentSessionSingleSlotBundle(t *testing.T) {
	f := tierBundleContextFixture(t, tierBundleBinding{backend: "codex", leadHarness: "claude", callerBundle: "solo", leadBundle: "solo"})
	for _, token := range []string{"implement:small", "implement:large", "implement:xlarge"} {
		if got := resolveAgentJSON(t, f.s, map[string]any{"tier": token, "session_key": f.leadKey}); !isBundleHit(got, "codex", "solo-model") {
			t.Fatalf("%s = %+v", token, got)
		}
	}
}

// A bundle the graph no longer defines resolves harness-only, no error.
func TestConfigResolveAgentSessionDeletedBundle(t *testing.T) {
	f := tierBundleContextFixture(t, tierBundleBinding{backend: "codex", leadHarness: "claude", callerBundle: "gone", leadBundle: "gone"})
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:medium", "session_key": f.leadKey}); !isHarnessOnly(got, "codex") {
		t.Fatalf("caller = %+v", got)
	}
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:xlarge", "session_key": f.leadKey}); !isHarnessOnly(got, "claude") {
		t.Fatalf("lead = %+v", got)
	}
}

// An explicit harness or lead_harness argument is simulation context: that
// side resolves harness-only while the other keeps its discovered bundle.
func TestConfigResolveAgentExplicitContextHarnessOnly(t *testing.T) {
	f := tierBundleContextFixture(t, tierBundleBinding{backend: "codex", leadHarness: "claude", callerBundle: "split", leadBundle: "solo"})
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:xlarge", "session_key": f.leadKey}); !isBundleHit(got, "codex", "solo-model") {
		t.Fatalf("discovered lead = %+v", got)
	}
	explicitCaller := map[string]any{"harness": "codex", "session_key": f.leadKey}
	if got := resolveAgentJSON(t, f.s, withTier(explicitCaller, "implement:medium")); !isHarnessOnly(got, "codex") {
		t.Fatalf("explicit harness caller = %+v", got)
	}
	if got := resolveAgentJSON(t, f.s, withTier(explicitCaller, "implement:xlarge")); !isBundleHit(got, "codex", "solo-model") {
		t.Fatalf("explicit harness keeps lead bundle = %+v", got)
	}
	explicitLead := map[string]any{"lead_harness": "claude", "session_key": f.leadKey}
	if got := resolveAgentJSON(t, f.s, withTier(explicitLead, "implement:xlarge")); !isHarnessOnly(got, "claude") {
		t.Fatalf("explicit lead = %+v", got)
	}
	if got := resolveAgentJSON(t, f.s, withTier(explicitLead, "implement:medium")); !isBundleHit(got, "claude", "fast") {
		t.Fatalf("explicit lead keeps caller bundle = %+v", got)
	}
}

// An explicit empty lead_harness makes the lead side the caller harness but
// never the caller bundle, and drops the discovered lead bundle, while the
// caller side keeps its discovered bundle.
func TestConfigResolveAgentExplicitEmptyLeadHarness(t *testing.T) {
	f := tierBundleContextFixture(t, tierBundleBinding{backend: "codex", leadHarness: "claude", callerBundle: "solo", leadBundle: "split"})
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:xlarge", "session_key": f.leadKey}); !isBundleHit(got, "claude", "deep") {
		t.Fatalf("discovered lead bundle = %+v", got)
	}
	emptyLead := map[string]any{"lead_harness": "", "session_key": f.leadKey}
	if got := resolveAgentJSON(t, f.s, withTier(emptyLead, "implement:xlarge")); !isHarnessOnly(got, "codex") {
		t.Fatalf("empty lead_harness lead side = %+v, want the codex harness without a bundle", got)
	}
	if got := resolveAgentJSON(t, f.s, withTier(emptyLead, "implement:medium")); !isBundleHit(got, "codex", "solo-model") {
		t.Fatalf("empty lead_harness keeps caller bundle = %+v", got)
	}
	// Without a session key the connection's caller bundle is not mirrored
	// onto the lead side either.
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:xlarge", "lead_harness": ""}); !isHarnessOnly(got, "codex") {
		t.Fatalf("keyless empty lead_harness = %+v", got)
	}
}

func withTier(args map[string]any, tier string) map[string]any {
	out := map[string]any{"tier": tier}
	for k, v := range args {
		out[k] = v
	}
	return out
}

// Without a session key the connection supplies the caller bundle (paired
// with its verified backend) and the lead side is the caller side; with no
// bundle reader the resolution is harness-only as before.
func TestConfigResolveAgentConnectionBundleContext(t *testing.T) {
	f := tierBundleContextFixture(t, tierBundleBinding{backend: "codex", leadHarness: "claude", callerBundle: "split", leadBundle: "solo"})
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:medium"}); !isBundleHit(got, "claude", "fast") {
		t.Fatalf("connection caller = %+v", got)
	}
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:xlarge"}); !isBundleHit(got, "claude", "deep") {
		t.Fatalf("lead side follows caller side = %+v", got)
	}
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:medium", "harness": "codex"}); !isHarnessOnly(got, "codex") {
		t.Fatalf("explicit harness = %+v", got)
	}
	f.s.callerBinding = tierBundleBinding{backend: "claude", leadHarness: "claude", callerBundle: "split"}
	if got := resolveAgentJSON(t, f.s, map[string]any{"tier": "implement:medium"}); !isHarnessOnly(got, "codex") {
		t.Fatalf("unpaired connection backend = %+v", got)
	}
	f.s.callerBinding = tierRootBinding{replyID: f.s.mailboxReplyID(f.leadKey)}
	for _, args := range []map[string]any{{"tier": "implement:medium"}, {"tier": "implement:medium", "session_key": f.leadKey}} {
		if got := resolveAgentJSON(t, f.s, args); !isHarnessOnly(got, "codex") {
			t.Fatalf("no bundle reader %v = %+v", args, got)
		}
	}
}

// playbook.render's recommended binding agrees with config.resolve_agent
// for the same bundle caller and token.
func TestPlaybookRenderRecommendedBindingSessionBundle(t *testing.T) {
	f := tierBundleContextFixture(t, tierBundleBinding{backend: "codex", leadHarness: "claude", callerBundle: "split"})
	lines := renderResponse(t, f.s, f.leadKey, "role-pb", codexInitDaemon, nil)
	meta := metadata(lines)
	want := resolveAgentJSON(t, f.s, map[string]any{"tier": "ticket-worker:medium", "session_key": f.leadKey})
	if !isBundleHit(want, "claude", "fast") {
		t.Fatalf("resolve_agent = %+v", want)
	}
	if !strings.Contains(meta, "recommended-tier: ticket-worker:medium") || !strings.Contains(meta, "recommended-model: "+want.Model) {
		t.Fatalf("render: %s", meta)
	}
}

// config.tune and config.list traces resolve in the session's discovered
// bundle context, as config.resolve_agent does.
func TestConfigTierRoutingTracesSessionBundle(t *testing.T) {
	f := tierBundleContextFixture(t, tierBundleBinding{backend: "codex", leadHarness: "claude", callerBundle: "split"})
	var value map[string]any
	if err := json.Unmarshal([]byte(tierBundleContextRouting), &value); err != nil {
		t.Fatal(err)
	}
	resp := callToolOnce(t, f.s, 32, "config.tune", map[string]any{"key": wsconfig.ItemAgentTierRouting, "value": value, "session_key": f.leadKey})
	if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "-> split:medium [@caller]") {
		t.Fatalf("config.tune traces: %s", toolText(t, resp))
	}
	resp = callToolOnce(t, f.s, 33, "config.list", map[string]any{"session_key": f.leadKey, "format": "json"})
	// JSON escapes the trace arrow, so match the bundle hop alone.
	if toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "split:medium [@caller]") {
		t.Fatalf("config.list traces missing split:medium")
	}
}
