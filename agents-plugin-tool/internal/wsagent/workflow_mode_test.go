package wsagent

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

func vanillaSpec(t *testing.T) wsflowmode.ModeSpec {
	t.Helper()
	spec, ok := wsflowmode.Get(wsflowmode.ModeVanilla)
	if !ok {
		t.Fatal("vanilla spec missing")
	}
	return spec
}

func assertNoHiddenTools(t *testing.T, tools []string) {
	t.Helper()
	spec := vanillaSpec(t)
	for _, name := range tools {
		if spec.HidesTool(name) {
			t.Fatalf("hidden tool %s survived vanilla filtering in %v", name, tools)
		}
	}
}

// TestWorkflowModeFilterRegisteredWorkerProfiles tables every registered
// live profile (each builtin backend's worker and support profiles), the
// shared tool lists, board and router lists, and custom shapes: vanilla
// filtering subtracts exactly the HidesTool set (current inventory plus
// future namespace additions), preserves order and non-SW tools, never
// mutates its input, and leaves wsflow byte-identical to legacy.
func TestWorkflowModeFilterRegisteredWorkerProfiles(t *testing.T) {
	t.Parallel()
	vanilla := wsflowmode.ModeVanilla

	type entry struct {
		name  string
		tools []string
	}
	var entries []entry
	workerBackends := map[string]bool{}
	for backend, reg := range BuiltinBackendRegistrations() {
		for _, p := range reg.Profiles {
			entries = append(entries, entry{backend + "/" + p.Name, p.Definition.WSTools})
			if p.Name == reg.WorkerProfile {
				workerBackends[backend] = true
			}
		}
	}
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendWerk, BackendPiRPC} {
		if !workerBackends[backend] {
			t.Fatalf("registered worker profiles missing backend %s (have %v)", backend, workerBackends)
		}
	}
	entries = append(entries,
		entry{"ChildSafeWSTools", ChildSafeWSTools},
		entry{"AgentWSTools", AgentWSTools},
		entry{"SupportWSTools", SupportWSTools},
		entry{"BoardSidecarWSTools", BoardSidecarWSTools},
		entry{"boardSidecarPrivateWSTools", boardSidecarPrivateWSTools},
		entry{"BoardExplorerWSTools", BoardExplorerWSTools},
		entry{"routerExploreTools", routerExploreTools},
		entry{"custom-mixed-future", []string{"git.status", "fs.read", "review.receipt", "git.future_tool", "tickets.future", "worktree.future", "review.future", "rationale.query", "route.resolve_implement", "doc", "do", "mailbox.send"}},
		entry{"custom-only-sw", []string{"git.status", "tickets.query", "review.receipt"}},
		entry{"custom-empty", nil},
	)

	spec := vanillaSpec(t)
	for _, e := range entries {
		before := slices.Clone(e.tools)
		got := filterWSToolsForParentMode(e.tools, vanilla)
		assertNoHiddenTools(t, got)
		var want []string
		for _, name := range before {
			if !spec.HidesTool(name) {
				want = append(want, name)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s vanilla = %v, want %v", e.name, got, want)
		}
		if !slices.Equal(e.tools, before) {
			t.Errorf("%s mutated by filtering: %v -> %v", e.name, before, e.tools)
		}
		if legacy := filterWSToolsForParentMode(e.tools, wsflowmode.ModeWSFlow); !slices.Equal(legacy, before) {
			t.Errorf("%s wsflow = %v, want legacy %v", e.name, legacy, before)
		}
		if legacy := filterWSToolsForParentMode(e.tools, ""); !slices.Equal(legacy, before) {
			t.Errorf("%s empty restriction = %v, want legacy %v", e.name, legacy, before)
		}
	}
}

// TestChildSafeWSToolsForModeVanillaFallback: the empty-profile fallback
// (full ChildSafeWSTools) and the intersection path both stay inside a
// vanilla restriction; board profiles and the wsflow legacy list are
// untouched.
func TestChildSafeWSToolsForModeVanillaFallback(t *testing.T) {
	t.Parallel()
	empty := Profile{}
	got := childSafeWSToolsForMode(empty, wsflowmode.ModeVanilla)
	assertNoHiddenTools(t, got)
	if !slices.Contains(got, "fs.read") || !slices.Contains(got, "doc") {
		t.Fatalf("vanilla child-safe fallback lost harmless tools: %v", got)
	}
	if legacy := childSafeWSToolsForMode(empty, wsflowmode.ModeWSFlow); !slices.Equal(legacy, ChildSafeWSTools) {
		t.Fatalf("wsflow child-safe fallback = %v, want legacy ChildSafeWSTools", legacy)
	}
	agentProfile := Profile{WSTools: AgentWSTools}
	got = childSafeWSToolsForMode(agentProfile, wsflowmode.ModeVanilla)
	assertNoHiddenTools(t, got)
	if slices.Contains(got, "review.receipt") || slices.Contains(got, "git.status") {
		t.Fatalf("vanilla child-safe intersection kept SW tools: %v", got)
	}
	for _, tools := range [][]string{BoardSidecarWSTools, boardSidecarPrivateWSTools} {
		if got := childSafeWSToolsForMode(Profile{WSTools: tools}, wsflowmode.ModeVanilla); !slices.Equal(got, tools) {
			t.Fatalf("board profile changed under vanilla: %v -> %v", tools, got)
		}
	}
}

// TestClaudeAllowedRulesVanillaCannotReapproveSW: read-only Claude
// approvals come from the mode-aware child-safe projection, never the
// empty-profile fallback, while wsflow keeps its legacy approvals.
func TestClaudeAllowedRulesVanillaCannotReapproveSW(t *testing.T) {
	t.Parallel()
	hidden := []string{"git.status", "tickets.query", "review.receipt", "rationale.query"}
	future := []string{"git.future_tool"}
	for _, tc := range []struct {
		name    string
		profile Profile
		mode    wsflowmode.ModeID
		wantSW  bool
	}{
		{"agent-vanilla", Profile{WSTools: AgentWSTools}, wsflowmode.ModeVanilla, false},
		{"agent-wsflow", Profile{WSTools: AgentWSTools}, wsflowmode.ModeWSFlow, true},
		{"empty-vanilla", Profile{}, wsflowmode.ModeVanilla, false},
		{"empty-wsflow", Profile{}, wsflowmode.ModeWSFlow, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StartSpec{
				Profile:            tc.profile,
				PermissionLevel:    PermissionReadOnly,
				WSMCP:              &MCPCommand{},
				parentWorkflowMode: tc.mode,
			}
			rules := claudeAllowedRules(spec)
			for _, name := range hidden {
				rule := claudeMCPToolName(ReservedMCPServer, name)
				if slices.Contains(rules, rule) != tc.wantSW {
					t.Errorf("%s approvals contain %s = %v, want %v (rules %v)", tc.name, rule, slices.Contains(rules, rule), tc.wantSW, rules)
				}
			}
			for _, name := range future {
				if rule := claudeMCPToolName(ReservedMCPServer, name); slices.Contains(rules, rule) {
					t.Errorf("%s approvals contain future %s", tc.name, rule)
				}
			}
			if !slices.Contains(rules, claudeMCPToolName(ReservedMCPServer, "fs.read")) {
				t.Errorf("%s approvals lost fs.read: %v", tc.name, rules)
			}
		})
	}
}

// TestCodexChildSafeToolsVanilla: Codex's per-tool approvals follow the
// same mode-aware projection.
func TestCodexChildSafeToolsVanilla(t *testing.T) {
	t.Parallel()
	vanilla := StartSpec{Profile: Profile{WSTools: AgentWSTools}, parentWorkflowMode: wsflowmode.ModeVanilla}
	tools := codexChildSafeTools(vanilla)
	for name := range tools {
		if vanillaSpec(t).HidesTool(name) {
			t.Fatalf("vanilla codex approvals re-approved %s", name)
		}
	}
	if _, ok := tools["review.receipt"]; ok {
		t.Fatal("vanilla codex approvals kept review.receipt")
	}
	emptyVanilla := codexChildSafeTools(StartSpec{parentWorkflowMode: wsflowmode.ModeVanilla})
	for name := range emptyVanilla {
		if vanillaSpec(t).HidesTool(name) {
			t.Fatalf("empty-profile vanilla codex approvals re-approved %s", name)
		}
	}
	wsflow := codexChildSafeTools(StartSpec{Profile: Profile{WSTools: AgentWSTools}, parentWorkflowMode: wsflowmode.ModeWSFlow})
	if _, ok := wsflow["review.receipt"]; !ok {
		t.Fatal("wsflow codex approvals lost legacy review.receipt")
	}
}

// TestWorkflowModeHolderCallerPropagation: a holder record's restriction
// (field first, persisted launch env as fallback) flows through
// holderCaller and the deny-only merge into nested spawns; wsflow never
// restricts.
func TestWorkflowModeHolderCallerPropagation(t *testing.T) {
	t.Parallel()
	r := &Runner{}
	rec := Record{ReplyID: "holder-reply", Backend: BackendClaude, Root: t.TempDir(), ParentWorkflowMode: wsflowmode.ModeVanilla}
	caller := r.holderCaller(rec)
	if caller.ParentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("holderCaller mode = %q, want vanilla", caller.ParentWorkflowMode)
	}
	if got := effectiveParentWorkflowMode(AgentCaller{holder: &rec}); got != wsflowmode.ModeVanilla {
		t.Fatalf("effective mode from holder-only caller = %q, want vanilla", got)
	}
	if got := effectiveParentWorkflowMode(AgentCaller{ParentWorkflowMode: wsflowmode.ModeWSFlow, holder: &rec}); got != wsflowmode.ModeVanilla {
		t.Fatalf("deny-only merge = %q, want holder vanilla to win", got)
	}

	legacy := Record{ReplyID: "legacy-reply", Backend: BackendClaude, Root: t.TempDir()}
	if got := r.holderCaller(legacy).ParentWorkflowMode; got != "" {
		t.Fatalf("legacy holderCaller mode = %q, want empty", got)
	}
	envOnly := legacy
	envOnly.MCPEnv = map[string]string{EnvWorkflowMode: string(wsflowmode.ModeVanilla)}
	if got := recordParentWorkflowMode(envOnly); got != wsflowmode.ModeVanilla {
		t.Fatalf("MCPEnv fallback restriction = %q, want vanilla", got)
	}

	// SpawnSpec.apply records only a hiding restriction, as a T0 member.
	var applied Record
	(&SpawnSpec{parentWorkflowMode: wsflowmode.ModeVanilla}).apply(&applied)
	if applied.ParentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("applied record mode = %q, want vanilla", applied.ParentWorkflowMode)
	}
	applied = Record{}
	(&SpawnSpec{parentWorkflowMode: wsflowmode.ModeWSFlow}).apply(&applied)
	if applied.ParentWorkflowMode != "" {
		t.Fatalf("wsflow spawn recorded mode %q, want empty (legacy)", applied.ParentWorkflowMode)
	}
	raw, err := json.Marshal(Record{ParentWorkflowMode: wsflowmode.ModeVanilla})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"parent_workflow_mode":"vanilla"`) {
		t.Fatalf("record JSON = %s, want parent_workflow_mode", raw)
	}
	var round Record
	if err := json.Unmarshal(raw, &round); err != nil || round.ParentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("record round trip = %+v, %v", round, err)
	}
}

// TestAgentWSToolsVanillaFilteringNoSharedMutation: filtering the shared
// AgentWSTools/ChildSafeWSTools globals never mutates them, and the empty
// result renders the deny sentinel instead of an unrestricted allowlist.
func TestAgentWSToolsVanillaFilteringNoSharedMutation(t *testing.T) {
	t.Parallel()
	agentBefore := slices.Clone(AgentWSTools)
	safeBefore := slices.Clone(ChildSafeWSTools)
	filtered := filterWSToolsForParentMode(AgentWSTools, wsflowmode.ModeVanilla)
	assertNoHiddenTools(t, filtered)
	if len(filtered) == 0 {
		t.Fatal("AgentWSTools filtered to nothing; harmless tools must survive")
	}
	filtered[0] = "mutated.by.test"
	if !slices.Equal(AgentWSTools, agentBefore) || !slices.Equal(ChildSafeWSTools, safeBefore) {
		t.Fatalf("shared globals mutated: AgentWSTools changed=%v ChildSafe changed=%v",
			!slices.Equal(AgentWSTools, agentBefore), !slices.Equal(ChildSafeWSTools, safeBefore))
	}
	if got := workerAllowedToolsEnv(nil, wsflowmode.ModeVanilla); got != DeniedWSToolsSentinel {
		t.Fatalf("empty vanilla allowlist env = %q, want deny sentinel %q", got, DeniedWSToolsSentinel)
	}
	if got := workerAllowedToolsEnv(nil, wsflowmode.ModeWSFlow); got != "" {
		t.Fatalf("empty wsflow allowlist env = %q, want legacy empty", got)
	}
	if got := workerAllowedToolsEnv([]string{"fs.read"}, wsflowmode.ModeVanilla); got != "fs.read" {
		t.Fatalf("nonempty vanilla allowlist env = %q, want fs.read", got)
	}
}

// TestWorkflowModeLaunchFiltersCatalogEnvAndRecord runs real worker
// launches through the fake harness: a vanilla SpawnSpec filters the final
// profile before the catalog callback, the MCP env, and the backend spec;
// the record persists the restriction; a following wsflow launch of the
// same profile is unfiltered (no shared mutation); and a profile filtering
// to empty still attaches MCP with the deny sentinel.
func TestWorkflowModeLaunchFiltersCatalogEnvAndRecord(t *testing.T) {
	// Serial: harness uses the shared suite backend global.
	profile := strings.Replace(chatProfile, `"tools":["Read"]`,
		`"tools":["Read"],"ws_tools":["do","doc","git.status","review.receipt","fs.read","tickets.query","agent.spawn","mailbox.send"]`, 1)
	swOnly := strings.Replace(chatProfile, `"tools":["Read"]`,
		`"tools":["Read"],"ws_tools":["git.status","tickets.query","review.receipt"]`, 1)
	h := newHarness(t, map[string]string{"chat": profile, "swonly": swOnly})
	var mu sync.Mutex
	var catalogTools []string
	h.config.WorkerToolCatalog = func(_, _, _ string, tools []string, _ PermissionLevel, _ bool) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		catalogTools = slices.Clone(tools)
		return "<tool-catalog hash=\"abcdef012345\">\nworker catalog\n</tool-catalog>", nil
	}
	h.runner.Close()
	h.start()

	parent := leadParent
	st, err := h.runner.Spawn(SpawnSpec{Profile: "chat", Root: h.root, Prompt: "probe", Parent: &parent, parentWorkflowMode: wsflowmode.ModeVanilla})
	if err != nil {
		t.Fatal(err)
	}
	spec := h.backend.waitProcStart(t, 0)
	wantTools := []string{"do", "doc", "fs.read", "agent.spawn", "mailbox.send", "compact"} // runner appends compact at launch
	if !slices.Equal(spec.Profile.WSTools, wantTools) {
		t.Fatalf("vanilla launch Profile.WSTools = %v, want %v", spec.Profile.WSTools, wantTools)
	}
	assertNoHiddenTools(t, spec.Profile.WSTools)
	if spec.parentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("launch spec mode = %q, want vanilla", spec.parentWorkflowMode)
	}
	if spec.WSMCP == nil {
		t.Fatal("vanilla launch attached no MCP")
	}
	if got := spec.WSMCP.Env[EnvAllowedTools]; got != strings.Join(wantTools, ",") {
		t.Fatalf("vanilla launch allowlist env = %q, want %q", got, strings.Join(wantTools, ","))
	}
	if got := spec.WSMCP.Env[EnvWorkflowMode]; got != string(wsflowmode.ModeVanilla) {
		t.Fatalf("vanilla launch mode env = %q, want vanilla", got)
	}
	c := h.runner.conv(st.ID)
	c.doT(t, func(failf func(string, ...any)) {
		if !slices.Equal(c.workerAllowedTools, wantTools) {
			failf("workerAllowedTools = %v, want %v", c.workerAllowedTools, wantTools)
		}
	})
	mu.Lock()
	gotCatalog := slices.Clone(catalogTools)
	mu.Unlock()
	if !slices.Equal(gotCatalog, wantTools) {
		t.Fatalf("catalog callback tools = %v, want filtered %v", gotCatalog, wantTools)
	}
	rec, err := readRecord(wsdashboard.SessionDir(h.dir, st.ID))
	if err != nil {
		t.Fatal(err)
	}
	if rec.ParentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("stored record mode = %q, want vanilla", rec.ParentWorkflowMode)
	}

	// The same profile launched without a restriction keeps its legacy
	// unfiltered surface: filtering mutated no shared state.
	st2, err := h.runner.Spawn(SpawnSpec{Profile: "chat", Root: h.root, Prompt: "probe2", Parent: &parent})
	if err != nil {
		t.Fatal(err)
	}
	spec2 := h.backend.waitProcStart(t, 1)
	if !slices.Contains(spec2.Profile.WSTools, "git.status") || !slices.Contains(spec2.Profile.WSTools, "review.receipt") {
		t.Fatalf("wsflow relaunch lost SW tools: %v", spec2.Profile.WSTools)
	}
	if _, ok := spec2.WSMCP.Env[EnvWorkflowMode]; ok {
		t.Fatalf("wsflow relaunch carried mode env: %v", spec2.WSMCP.Env)
	}
	_ = st2

	// A profile of only SW tools filters down to the runner-appended
	// compact (the one harmless tool create adds), still carrying the
	// vanilla mode env; the pure-empty case renders the deny sentinel
	// (unit-tested above via workerAllowedToolsEnv).
	st3, err := h.runner.Spawn(SpawnSpec{Profile: "swonly", Root: h.root, Prompt: "probe3", Parent: &parent, parentWorkflowMode: wsflowmode.ModeVanilla})
	if err != nil {
		t.Fatal(err)
	}
	spec3 := h.backend.waitProcStart(t, 2)
	if !slices.Equal(spec3.Profile.WSTools, []string{"compact"}) {
		t.Fatalf("swonly vanilla launch tools = %v, want [compact]", spec3.Profile.WSTools)
	}
	assertNoHiddenTools(t, spec3.Profile.WSTools)
	if spec3.WSMCP == nil {
		t.Fatal("filter-emptied launch attached no MCP")
	}
	if got := spec3.WSMCP.Env[EnvAllowedTools]; got != "compact" {
		t.Fatalf("swonly vanilla allowlist env = %q, want compact", got)
	}
	if got := spec3.WSMCP.Env[EnvWorkflowMode]; got != string(wsflowmode.ModeVanilla) {
		t.Fatalf("filter-emptied mode env = %q, want vanilla", got)
	}
	rec3, err := readRecord(wsdashboard.SessionDir(h.dir, st3.ID))
	if err != nil || rec3.ParentWorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("swonly record = %+v, %v", rec3, err)
	}
}
