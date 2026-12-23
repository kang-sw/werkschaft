package mcp

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// workflow_mode_tools_test.go is the strict enforcement leaf for vanilla
// mode: the gated inventory is derived independently from tools_golden.json
// (never from ModeSpec.HidesTool or hiddenSWTools), once per fixture, and
// every surface is compared against the same-credential wsflow baseline
// minus the gated intersection of that baseline. The verified baseline
// inventory (vanillaBaselineSWTools in workflow_mode_test.go) is required
// only as a subset of the derived gated set: future gated and non-gated
// additions are allowed, so inventory sizes are logged via t.Log and
// never asserted as frozen counts (ticket decision (5565)). Existing
// TestWorkflowMode* coverage (capture, samples, worker env) is reused,
// not duplicated.

// vanillaGatedIndependently classifies by the ticket's namespace contract.
func vanillaGatedIndependently(name string) bool {
	for _, prefix := range []string{"git.", "worktree.", "tickets.", "review."} {
		if strings.HasPrefix(name, prefix) && len(name) > len(prefix) {
			return true
		}
	}
	return name == "rationale.query" || name == "route.resolve_implement"
}

func vanillaGoldenNames(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(toolsGoldenFixture)
	if err != nil {
		t.Fatal(err)
	}
	var tools []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &tools); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names
}

// vanillaGatedFromNames derives the gated inventory from golden names
// already read once by the caller, classifying independently by the
// ticket's namespace contract. Counts are logged, not pinned: the
// verified baseline is required as a subset, and any additional current
// or future gated names flow through automatically.
func vanillaGatedFromNames(t *testing.T, names []string) []string {
	t.Helper()
	var gated []string
	gatedSet := make(map[string]bool)
	for _, name := range names {
		if vanillaGatedIndependently(name) {
			gated = append(gated, name)
			gatedSet[name] = true
		}
	}
	sort.Strings(gated)
	t.Logf("vanilla gated inventory derived independently from golden: %d golden tools, %d gated (verified baseline %d required as subset; future gated/non-gated additions allowed, counts not pinned)", len(names), len(gated), len(vanillaBaselineSWTools))
	requireVanillaBaselineSubset(t, gatedSet)
	return gated
}

// vanillaGatedFromGolden reads tools_golden.json once and derives the
// gated inventory from it (see vanillaGatedFromNames).
func vanillaGatedFromGolden(t *testing.T) []string {
	t.Helper()
	return vanillaGatedFromNames(t, vanillaGoldenNames(t))
}

func vanillaGatedSet(t *testing.T) map[string]bool {
	t.Helper()
	set := make(map[string]bool)
	for _, name := range vanillaGatedFromGolden(t) {
		set[name] = true
	}
	return set
}

// vanillaToolsServer is modeTestServer with extra env (the agentless leaf
// needs WS_MCP_NO_AGENT in the server snapshot).
func vanillaToolsServer(t *testing.T, mode wsflowmode.ModeID, extraEnv ...string) (*Server, string, string) {
	t.Helper()
	env, _, _ := workflowModeTestEnv(t, extraEnv...)
	root := t.TempDir()
	initGit(t, root)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, WorkflowMode: mode})
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(toolCatalog))
	for _, meta := range toolCatalog {
		names = append(names, meta.Name)
	}
	aliases, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, names)
	if err != nil {
		t.Fatal(err)
	}
	s.descriptor = connectionDescriptor{aliases: aliases, callFallback: true}
	s.descriptorResolved = true
	return s, key, root
}

func vanillaCanonicalNames(s *Server, advertised []string) map[string]bool {
	out := make(map[string]bool, len(advertised))
	for _, name := range advertised {
		out[s.connectionDescriptor().aliases.canonical(name)] = true
	}
	return out
}

func vanillaToolSet(s *Server, tools []map[string]any) map[string]bool {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		if name, ok := tool["name"].(string); ok {
			names = append(names, name)
		}
	}
	return vanillaCanonicalNames(s, names)
}

func vanillaListedSet(t *testing.T, s *Server) map[string]bool {
	t.Helper()
	names := make([]string, 0)
	for name := range listedToolNames(t, s) {
		names = append(names, name)
	}
	return vanillaCanonicalNames(s, names)
}

func vanillaTrunc(names []string) string {
	if len(names) > 40 {
		return strings.Join(names[:40], ",") + ",..."
	}
	return strings.Join(names, ",")
}

// vanillaAssertMinusGated proves vanilla == wsflow minus (gated ∩ wsflow)
// for one surface under identical credentials, product, role and authority.
func vanillaAssertMinusGated(t *testing.T, surface string, wsflowSet, vanillaSet, gated map[string]bool) {
	t.Helper()
	var missing, extra, wantMissing []string
	for name := range wsflowSet {
		if !vanillaSet[name] {
			missing = append(missing, name)
		}
		if gated[name] {
			wantMissing = append(wantMissing, name)
		}
	}
	for name := range vanillaSet {
		if !wsflowSet[name] {
			extra = append(extra, name)
		}
		if gated[name] {
			t.Errorf("%s: vanilla still advertises gated %s", surface, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	sort.Strings(wantMissing)
	if strings.Join(missing, ",") != strings.Join(wantMissing, ",") {
		t.Fatalf("%s: wsflow-vanilla = [%s], want gated∩wsflow = [%s]", surface, vanillaTrunc(missing), vanillaTrunc(wantMissing))
	}
	if len(extra) > 0 {
		t.Fatalf("%s: vanilla exposes tools wsflow did not: [%s]", surface, vanillaTrunc(extra))
	}
}

// TestVanillaGoldenInventoryAndServerPredicate: the golden-derived gated
// inventory (verified baseline as a subset, every other current gated
// name included, counts logged not pinned) matches the registry predicate
// and the live server refusal/toolAllowed wiring, including synthetic
// future namespace tools and near-miss spellings. Landing-order cases run
// synthetically on an independent copy of the derived list (filtering
// review.receipt out, then adding it back with synthetic future tools),
// while the real current review.receipt flows through the full-surface
// tests below via this same derived set.
func TestVanillaGoldenInventoryAndServerPredicate(t *testing.T) {
	t.Parallel()
	goldenNames := vanillaGoldenNames(t) // the single golden read for this fixture
	gated := vanillaGatedFromNames(t, goldenNames)
	gatedSet := make(map[string]bool, len(gated))
	for _, name := range gated {
		gatedSet[name] = true
	}
	// Real current receipt: pinned by name (not by count) so its
	// full-surface coverage cannot silently vanish with a golden edit.
	if !gatedSet["review.receipt"] {
		t.Fatalf("current golden gated inventory lost review.receipt: %v", gated)
	}
	vanillaSpec, ok := wsflowmode.Get(wsflowmode.ModeVanilla)
	if !ok {
		t.Fatal("vanilla spec missing")
	}
	wsflowSpec, ok := wsflowmode.Get(wsflowmode.ModeWSFlow)
	if !ok {
		t.Fatal("wsflow spec missing")
	}

	// Synthetic landing orders, independently on a copy: the pre-receipt
	// order still contains the verified baseline as a subset, and adding
	// review.receipt plus synthetic future namespace tools gates each of
	// them without mutating the real derived inventory. Subset checks
	// only — future names in either order must not break this test.
	realGatedLen := len(gated)
	preReceipt := make([]string, 0, len(gated))
	for _, name := range gated {
		if name != "review.receipt" {
			preReceipt = append(preReceipt, name)
		}
	}
	preReceiptSet := make(map[string]bool, len(preReceipt))
	for _, name := range preReceipt {
		preReceiptSet[name] = true
	}
	requireVanillaBaselineSubset(t, preReceiptSet)
	// Synthetic future gated names plus the real receipt; the same list
	// drives the registry/refusal synthetic loops below.
	futureSynthetic := []string{"review.receipt", "git.future_tool", "worktree.future_tool", "tickets.future_tool", "review.future_tool"}
	postReceipt := append(append([]string(nil), preReceipt...), futureSynthetic...)
	sort.Strings(postReceipt)
	postReceiptSet := make(map[string]bool, len(postReceipt))
	for _, name := range postReceipt {
		postReceiptSet[name] = true
	}
	requireVanillaBaselineSubset(t, postReceiptSet)
	future := futureSynthetic
	for _, name := range futureSynthetic {
		if !postReceiptSet[name] || !vanillaGatedIndependently(name) {
			t.Fatalf("synthetic post-receipt inventory mishandles %q: inCopy=%v independentlyGated=%v", name, postReceiptSet[name], vanillaGatedIndependently(name))
		}
		if !vanillaSpec.HidesTool(name) || wsflowSpec.HidesTool(name) {
			t.Fatalf("registry predicate mishandles synthetic %q: vanilla=%v wsflow=%v", name, vanillaSpec.HidesTool(name), wsflowSpec.HidesTool(name))
		}
	}
	if len(gated) != realGatedLen || !gatedSet["review.receipt"] {
		t.Fatalf("synthetic copy mutated the real derived inventory: %v", gated)
	}
	t.Logf("synthetic landing orders: real gated=%d pre-receipt copy=%d post-receipt+future copy=%d (counts logged, not pinned)", len(gated), len(preReceipt), len(postReceipt))
	nearMiss := []string{
		"", "git", "worktree", "tickets", "review", "gitx.status", "xgit.status",
		"Git.status", "ticketsx.query", "worktrees.list", "rationale.queryx",
		"rationale.other", "route.resolve", "route.resolve_implementx", "fs.read", "exec.shell",
	}
	for _, name := range future {
		if !vanillaSpec.HidesTool(name) || wsflowSpec.HidesTool(name) {
			t.Fatalf("registry predicate mishandles future %q: vanilla=%v wsflow=%v", name, vanillaSpec.HidesTool(name), wsflowSpec.HidesTool(name))
		}
	}
	for _, name := range nearMiss {
		if vanillaSpec.HidesTool(name) || wsflowSpec.HidesTool(name) {
			t.Fatalf("registry predicate mishandles near-miss %q", name)
		}
	}

	vanS, _, _ := modeTestServer(t, wsflowmode.ModeVanilla)
	wsS, _, _ := modeTestServer(t, wsflowmode.ModeWSFlow)
	for _, name := range goldenNames {
		want := vanillaGatedIndependently(name)
		if got := vanillaSpec.HidesTool(name); got != want {
			t.Fatalf("vanilla HidesTool(%q) = %v, want independently derived %v", name, got, want)
		}
		if wsflowSpec.HidesTool(name) {
			t.Fatalf("wsflow HidesTool(%q) = true", name)
		}
		if refusal := vanS.workflowModeRefusal(name); want != (refusal != "") {
			t.Fatalf("vanilla workflowModeRefusal(%q) mismatch: %q", name, refusal)
		}
		if refusal := wsS.workflowModeRefusal(name); refusal != "" {
			t.Fatalf("wsflow workflowModeRefusal(%q) = %q, want legacy empty", name, refusal)
		}
	}
	for _, name := range append(append([]string(nil), future...), nearMiss...) {
		want := vanillaGatedIndependently(name)
		if refusal := vanS.workflowModeRefusal(name); want != (refusal != "") {
			t.Fatalf("vanilla workflowModeRefusal(%q) synthetic mismatch: %q", name, refusal)
		}
		if wsS.workflowModeRefusal(name) != "" {
			t.Fatalf("wsflow workflowModeRefusal(%q) synthetic = %q", name, wsS.workflowModeRefusal(name))
		}
	}
	for _, name := range gated {
		if vanS.toolAllowed(name) {
			t.Fatalf("vanilla toolAllowed(%q) = true despite the mode gate", name)
		}
	}
	for _, name := range nearMiss {
		if name != "" && vanS.toolAllowed(name) != wsS.toolAllowed(name) {
			t.Fatalf("toolAllowed(%q) differs vanilla=%v wsflow=%v, want modes to agree off the gated set", name, vanS.toolAllowed(name), wsS.toolAllowed(name))
		}
	}
}

// TestVanillaDiscoverySurfacesEqualWSFlowMinusGated compares every
// discovery surface for lead and delegate credentials: non-code-mode
// tools/list, callDiscoveryTools/sessionToolAccess, Code Mode visible
// tools, and the ws/doc list/search projection.
func TestVanillaDiscoverySurfacesEqualWSFlowMinusGated(t *testing.T) {
	t.Parallel()
	gated := vanillaGatedSet(t)
	wsS, wsKey, _ := modeTestServer(t, wsflowmode.ModeWSFlow)
	vanS, vanKey, _ := modeTestServer(t, wsflowmode.ModeVanilla)
	wsEntry, wsFound := wsS.lookupSession(wsKey)
	vanEntry, vanFound := vanS.lookupSession(vanKey)
	if !wsFound || !vanFound {
		t.Fatal("paired lead sessions not found")
	}

	vanillaAssertMinusGated(t, "tools/list", vanillaListedSet(t, wsS), vanillaListedSet(t, vanS), gated)
	vanillaAssertMinusGated(t, "callDiscoveryTools lead",
		vanillaToolSet(wsS, wsS.callDiscoveryTools(wsKey, wsEntry, true)),
		vanillaToolSet(vanS, vanS.callDiscoveryTools(vanKey, vanEntry, true)), gated)
	vanillaAssertMinusGated(t, "codeModeVisible lead",
		vanillaToolSet(wsS, wsS.codeModeDiscoveryTools(wsKey, wsEntry, true)),
		vanillaToolSet(vanS, vanS.codeModeDiscoveryTools(vanKey, vanEntry, true)), gated)

	// sessionToolAccess is the shared keyed gate behind discovery and
	// dispatch: gated names get the mode refusal in vanilla only.
	for name := range gated {
		_, refusal := vanS.sessionToolAccess(name, vanKey, vanEntry)
		assertModeRefusal(t, refusal)
		if _, refusal := wsS.sessionToolAccess(name, wsKey, wsEntry); strings.Contains(refusal, "vanilla mode") {
			t.Fatalf("wsflow sessionToolAccess(%q) mode refusal: %q", name, refusal)
		}
	}

	// Delegate credentials (worker profile): same subtractive contract.
	wsDelKey, err := wsS.sessions.mint(wsS.root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	vanDelKey, err := vanS.sessions.mint(vanS.root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	wsDelEntry, _ := wsS.lookupSession(wsDelKey)
	vanDelEntry, _ := vanS.lookupSession(vanDelKey)
	vanillaAssertMinusGated(t, "callDiscoveryTools delegate",
		vanillaToolSet(wsS, wsS.callDiscoveryTools(wsDelKey, wsDelEntry, true)),
		vanillaToolSet(vanS, vanS.callDiscoveryTools(vanDelKey, vanDelEntry, true)), gated)
	vanillaAssertMinusGated(t, "codeModeVisible delegate",
		vanillaToolSet(wsS, wsS.codeModeDiscoveryTools(wsDelKey, wsDelEntry, true)),
		vanillaToolSet(vanS, vanS.codeModeDiscoveryTools(vanDelKey, vanDelEntry, true)), gated)

	// ws/doc list projection (canonical entries) obeys the same contract.
	docSet := func(s *Server, key string) map[string]bool {
		out := map[string]bool{}
		for _, entry := range docList(t, s, key, nil).Tools {
			out[entry.CanonicalName] = true
		}
		return out
	}
	vanillaAssertMinusGated(t, "doc list", docSet(wsS, wsKey), docSet(vanS, vanKey), gated)
	// Search projection: no gated name is findable in vanilla.
	for name := range gated {
		for _, entry := range docList(t, vanS, vanKey, map[string]any{"query": name}).Tools {
			if entry.CanonicalName == name {
				t.Fatalf("doc search surfaces gated %s in vanilla", name)
			}
		}
	}
	t.Logf("lead surfaces compared: wsflow tools/list=%d callDiscovery=%d codeVisible=%d doc=%d; gated=%d",
		len(vanillaListedSet(t, wsS)), len(vanillaToolSet(wsS, wsS.callDiscoveryTools(wsKey, wsEntry, true))),
		len(vanillaToolSet(wsS, wsS.codeModeDiscoveryTools(wsKey, wsEntry, true))), len(docSet(wsS, wsKey)), len(gated))
}

// TestVanillaDispatchRefusesAllGatedTools runs every gated tool through
// direct dispatch (canonical + sanitized alias), the ws/call fallback
// (executing and schema-only), the ws/do runtime gate, ws/do static
// preflight, and ws/doc exact lookup — each must refuse with the mode
// message before any handler runs, proven by an agenda sentinel that a
// blocked script never writes.
func TestVanillaDispatchRefusesAllGatedTools(t *testing.T) {
	t.Parallel()
	gated := vanillaGatedFromGolden(t)
	vanS, vanKey, _ := modeTestServer(t, wsflowmode.ModeVanilla)
	wsS, wsKey, _ := modeTestServer(t, wsflowmode.ModeWSFlow)

	for _, name := range gated {
		assertModeRefusal(t, toolText(t, keyedCall(t, vanS, 1, vanKey, name, map[string]any{})))
		alias := strings.ReplaceAll(name, ".", "_")
		assertModeRefusal(t, toolText(t, keyedCall(t, vanS, 1, vanKey, alias, map[string]any{})))

		assertModeRefusal(t, toolText(t, callToolOnce(t, vanS, 2, "call", map[string]any{
			"tool": name, "arguments": map[string]any{}, "session_key": vanKey,
		})))
		assertModeRefusal(t, toolText(t, callToolOnce(t, vanS, 2, "call", map[string]any{
			"tool": alias, "session_key": vanKey,
		})))

		// ws/do runtime gate, independent of the static pass.
		resp := vanS.callToolInternal(context.Background(), doRequest(json.RawMessage("1"), name, map[string]any{"session_key": vanKey}, nil),
			dispatchOptions{doInner: true, suppressPiggyback: true})
		if !responseIsError(resp) {
			t.Fatalf("ws/do runtime admitted gated %s", name)
		}
		assertModeRefusal(t, doResponseText(resp))

		// ws/do static preflight through the real do handler.
		resp = runDo(t, vanS, vanKey, "ws."+name+"({}); return 1;")
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "static validation failed") {
			t.Fatalf("ws.%s static refusal = %q", name, doResponseText(resp))
		}
		assertModeRefusal(t, doResponseText(resp))

		// ws/doc exact lookup names the mode, not generic not-found.
		assertModeRefusal(t, toolText(t, callToolOnce(t, vanS, 1, "doc", map[string]any{
			"tool": name, "session_key": vanKey,
		})))
	}

	// preDispatchCheck is the static entry point itself.
	for _, name := range []string{"git.status", "review.receipt", "tickets.query"} {
		resp := vanS.preDispatchCheck(context.Background(), doRequest(json.RawMessage("1"), name, map[string]any{"session_key": vanKey}, nil))
		if !responseIsError(resp) {
			t.Fatalf("preDispatchCheck admitted gated %s", name)
		}
		assertModeRefusal(t, doResponseText(resp))
	}

	// A dynamic argument object is still preflighted by the real ws/do
	// handler; runtime independence from the static pass is proven by the
	// callToolInternal doInner loop above (the same dispatch invokeDoTool
	// uses, cf. TestDoReadOnlyChildSafeBoundary).
	resp := runDo(t, vanS, vanKey, `const a = {}; ws.review.receipt(a); return 1;`)
	if !responseIsError(resp) {
		t.Fatalf("dynamic-args ws/do runtime refusal = %q", doResponseText(resp))
	}
	assertModeRefusal(t, doResponseText(resp))

	// Sentinel: a valid agenda write ahead of a gated call in one script
	// must never execute in vanilla (static preflight), while the same
	// write alone succeeds — so absence proves zero side effects.
	blocked := wsVanillaTestSentinel + gatedSentinelScript(gated[0])
	resp = runDo(t, vanS, vanKey, blocked)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "static validation failed") {
		t.Fatalf("sentinel script refusal = %q", doResponseText(resp))
	}
	assertModeRefusal(t, doResponseText(resp))
	listed := toolText(t, keyedCall(t, vanS, 9, vanKey, "agenda.list", map[string]any{}))
	if strings.Contains(listed, "vanilla-sentinel") {
		t.Fatalf("blocked script mutated agenda state: %s", listed)
	}
	if resp := runDo(t, vanS, vanKey, wsVanillaTestSentinel+`return 1;`); responseIsError(resp) {
		t.Fatalf("sentinel control refused: %s", doResponseText(resp))
	}
	listed = toolText(t, keyedCall(t, vanS, 9, vanKey, "agenda.list", map[string]any{}))
	if !strings.Contains(listed, "vanilla-sentinel") {
		t.Fatalf("sentinel control did not write agenda state: %s", listed)
	}

	// wsflow control: the same runtime gate does not mode-refuse git.status.
	ctrl := wsS.callToolInternal(context.Background(), doRequest(json.RawMessage("1"), "git.status", map[string]any{"session_key": wsKey}, nil),
		dispatchOptions{doInner: true, suppressPiggyback: true})
	if strings.Contains(doResponseText(ctrl), "unavailable in vanilla mode") {
		t.Fatalf("wsflow control mode-refused: %s", doResponseText(ctrl))
	}
}

const wsVanillaTestSentinel = `ws.agenda.set({key:"vanilla-sentinel",value:{x:1}});`

func gatedSentinelScript(name string) string {
	return "ws." + name + "({}); return 1;"
}

// TestVanillaCatalogCacheKeysTargetAndSavings: both cache keys carry the
// captured vanilla target, differ from wsflow only by mode-derived fields,
// stay distinct after warming with identical inputs, and the rendered
// catalog shrinks by at least 6000 B on this paired sample. The paired
// servers here are the smaller modeTestServer lead sample, not the fully
// opted-in full-lead fixture: TestToolCatalogTiersAndBudget owns the true
// full-lead catalog and its 32000 B budget, while this test only checks
// its paired wsflow sample against that ceiling as a sanity bound.
func TestVanillaCatalogCacheKeysTargetAndSavings(t *testing.T) {
	t.Parallel()
	gated := vanillaGatedFromGolden(t)
	wsS, wsKey, _ := modeTestServer(t, wsflowmode.ModeWSFlow)
	vanS, vanKey, _ := modeTestServer(t, wsflowmode.ModeVanilla)
	wsEntry, _ := wsS.lookupSession(wsKey)
	vanEntry, _ := vanS.lookupSession(vanKey)

	wsCK, wsSK := wsS.codeModeCapabilityKeys(wsKey, wsEntry, true)
	vanCK, vanSK := vanS.codeModeCapabilityKeys(vanKey, vanEntry, true)
	if wsCK.WorkflowMode != string(wsflowmode.ModeWSFlow) || wsSK.WorkflowMode != string(wsflowmode.ModeWSFlow) {
		t.Fatalf("wsflow keys carry %q/%q", wsCK.WorkflowMode, wsSK.WorkflowMode)
	}
	if vanCK.WorkflowMode != string(wsflowmode.ModeVanilla) || vanSK.WorkflowMode != string(wsflowmode.ModeVanilla) {
		t.Fatalf("vanilla keys carry %q/%q, want the captured target in both", vanCK.WorkflowMode, vanSK.WorkflowMode)
	}
	if vanCK == wsCK || vanSK == wsSK {
		t.Fatal("vanilla and wsflow cache keys collide")
	}
	// Apart from mode-derived fields the paired keys are identical.
	vanCKAsWS := vanCK
	vanCKAsWS.WorkflowMode = wsCK.WorkflowMode
	if !reflect.DeepEqual(vanCKAsWS, wsCK) {
		t.Fatalf("catalog keys differ beyond WorkflowMode:\nvanilla-as-wsflow=%+v\nwsflow=%+v", vanCKAsWS, wsCK)
	}
	vanSKAsWS := vanSK
	vanSKAsWS.WorkflowMode = wsSK.WorkflowMode
	vanSKAsWS.AuthorityKey = wsSK.AuthorityKey
	vanSKAsWS.CatalogHash = wsSK.CatalogHash
	if !reflect.DeepEqual(vanSKAsWS, wsSK) {
		t.Fatalf("surface keys differ beyond mode-derived fields:\nvanilla-as-wsflow=%+v\nwsflow=%+v", vanSKAsWS, wsSK)
	}

	wsBlock, wsHash, wsSurface := wsS.codeModeCatalog(wsKey, wsEntry, true)
	vanBlock, vanHash, vanSurface := vanS.codeModeCatalog(vanKey, vanEntry, true)
	if wsBlock == vanBlock || wsHash == vanHash || wsSurface == vanSurface {
		t.Fatal("warmed catalogs collide across modes")
	}
	if !strings.Contains(wsBlock, "ws.git.status") && !strings.Contains(wsBlock, "git_status") {
		t.Fatal("wsflow catalog lost the git.status declaration in either spelling (sanity pin)")
	}
	for _, name := range gated {
		alias := strings.ReplaceAll(name, ".", "_")
		if strings.Contains(vanBlock, name) || strings.Contains(vanBlock, alias) || strings.Contains(vanBlock, "ws."+name) {
			t.Fatalf("vanilla catalog still renders gated %s", name)
		}
	}
	// Warmed caches serve identical triples without re-rendering, and the
	// re-derived keys keep their mode targets.
	for _, tc := range []struct {
		s       *Server
		key     string
		entry   sessionEntry
		block   string
		hash    string
		surface string
	}{
		{wsS, wsKey, wsEntry, wsBlock, wsHash, wsSurface},
		{vanS, vanKey, vanEntry, vanBlock, vanHash, vanSurface},
	} {
		count := tc.s.codeCatalog.renderCount
		block, hash, surface := tc.s.codeModeCatalog(tc.key, tc.entry, true)
		if block != tc.block || hash != tc.hash || surface != tc.surface {
			t.Fatal("warmed catalog changed under identical inputs")
		}
		if tc.s.codeCatalog.renderCount != count {
			t.Fatal("warmed catalog re-rendered")
		}
	}
	vanCK2, vanSK2 := vanS.codeModeCapabilityKeys(vanKey, vanEntry, true)
	wsCK2, wsSK2 := wsS.codeModeCapabilityKeys(wsKey, wsEntry, true)
	if vanCK2.WorkflowMode != "vanilla" || vanSK2.WorkflowMode != "vanilla" || wsCK2.WorkflowMode != "wsflow" || wsSK2.WorkflowMode != "wsflow" {
		t.Fatalf("post-warm keys drifted: vanilla %q/%q wsflow %q/%q", vanCK2.WorkflowMode, vanSK2.WorkflowMode, wsCK2.WorkflowMode, wsSK2.WorkflowMode)
	}
	if vanCK2 == wsCK2 || vanSK2 == wsSK2 || vanCK2 != vanCK || vanSK2 != vanSK {
		t.Fatal("post-warm key identity changed or collided")
	}

	// Paired sample only (see the test comment): these are the smaller
	// modeTestServer lead catalogs, not TestToolCatalogTiersAndBudget's
	// fully opted-in full-lead fixture. The 32000 B check is therefore a
	// sanity ceiling for the paired wsflow sample, not the full-lead
	// budget itself; the asserted savings floor is the >= 6000 B below.
	wsFull := wsS.renderBriefCatalogForTools(wsS.callDiscoveryTools(wsKey, wsEntry, true))
	vanFull := vanS.renderBriefCatalogForTools(vanS.callDiscoveryTools(vanKey, vanEntry, true))
	savings := len(wsBlock) - len(vanBlock)
	t.Logf("paired sample — code catalog: wsflow=%d B vanilla=%d B savings=%d B; brief catalog (paired sample): wsflow=%d B vanilla=%d B savings=%d B",
		len(wsBlock), len(vanBlock), savings, len(wsFull), len(vanFull), len(wsFull)-len(vanFull))
	if len(wsFull) > 32000 {
		t.Fatalf("paired-sample wsflow catalog = %d B, exceeds the 32000 B sanity ceiling (true full-lead budget is owned by TestToolCatalogTiersAndBudget)", len(wsFull))
	}
	if savings < 6000 {
		t.Fatalf("vanilla catalog savings = %d B, want >= 6000 B", savings)
	}

}

// TestVanillaAgentlessExecDenialUnchanged: vanilla is strictly subtractive
// and never re-enables the native agentless exec denial — exec.shell (and
// exec.spawn) keep the agentless refusal in both modes, and otherwise
// toolAllowed agrees across modes.
func TestVanillaAgentlessExecDenialUnchanged(t *testing.T) {
	t.Parallel()
	for _, mode := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
		s, key, _ := vanillaToolsServer(t, mode, envNoAgent+"=1")
		listed := vanillaListedSet(t, s)
		for _, name := range []string{"exec.shell", "exec.spawn"} {
			if listed[name] {
				t.Fatalf("%s agentless lists %s", mode, name)
			}
			if s.toolAllowed(name) {
				t.Fatalf("%s agentless toolAllowed(%s) = true", mode, name)
			}
			raw := callToolOnce(t, s, 1, name, map[string]any{"cmd": "echo vanilla-sentinel", "session_key": key})
			if !strings.Contains(raw, "agentless mode disables") {
				t.Fatalf("%s agentless %s = %s, want the native agentless denial", mode, name, raw)
			}
			if strings.Contains(raw, "unavailable in vanilla mode") {
				t.Fatalf("%s agentless %s masked by the mode gate: %s", mode, name, raw)
			}
		}
		// The gated set still gets the mode refusal ahead of agentless
		// handling in vanilla (mode gate is first by construction).
		if mode == wsflowmode.ModeVanilla {
			raw := callToolOnce(t, s, 1, "git.status", map[string]any{"session_key": key})
			assertModeRefusal(t, toolText(t, raw))
		}
	}

	wsS, _, _ := modeTestServer(t, wsflowmode.ModeWSFlow)
	vanS, _, _ := modeTestServer(t, wsflowmode.ModeVanilla)
	for _, name := range []string{"exec.shell", "exec.spawn", "exec.run", "fs.read"} {
		if vanS.toolAllowed(name) != wsS.toolAllowed(name) {
			t.Fatalf("non-agentless toolAllowed(%q) vanilla=%v wsflow=%v, want unchanged", name, vanS.toolAllowed(name), wsS.toolAllowed(name))
		}
	}
}
