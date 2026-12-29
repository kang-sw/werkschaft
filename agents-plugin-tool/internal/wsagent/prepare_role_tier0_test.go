package wsagent

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestPrepareRoleTier0BackendApprovals(t *testing.T) {
	for _, tc := range []struct {
		name       string
		lead       bool
		permission PermissionLevel
		direct     []string
	}{
		{"lead", true, PermissionFull, []string{"do", "prepare"}},
		{"ops-runner", false, PermissionWorkdirWrite, []string{"do", "prepare", "fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols", "fs.write", "fs.edit"}},
		{"ship-handler-sublead", false, PermissionWorkdirWrite, []string{"do", "prepare", "fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols", "fs.write", "fs.edit"}},
		{"explore", false, PermissionReadOnly, []string{"do", "prepare", "fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols"}},
		{"read-only-sublead", false, PermissionReadOnly, []string{"do", "prepare", "fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StartSpec{MCPSession: &MCPSession{URL: "http://127.0.0.1:9/mcp/session"}, WSMCP: &MCPCommand{}, Profile: Profile{WSTools: slices.Clone(AgentWSTools)}, ExecCutover: true, FSCutover: true, PermissionLevel: tc.permission, workerDirectTools: tc.direct, prepareMode: "enforce", prepareListingNarrowed: true}
			if tc.lead {
				spec.Lead = &LeadSpec{}
			}
			tools := codexThreadConfig(spec)["mcp_servers"].(map[string]any)[ReservedMCPServer].(map[string]any)["tools"].(map[string]any)
			if len(tools) != len(tc.direct) {
				t.Fatalf("approvals=%v direct=%v", tools, tc.direct)
			}
			for _, name := range tc.direct {
				if tools[name] == nil {
					t.Errorf("missing %s: %v", name, tools)
				}
			}
			if !tc.lead {
				rules := claudeAllowedRules(spec)
				for _, name := range spec.Profile.WSTools {
					if slices.Contains(rules, claudeMCPToolName(ReservedMCPServer, name)) != slices.Contains(tc.direct, name) {
						t.Errorf("Claude %s: %v", name, rules)
					}
				}
			}
		})
	}
}

func TestPrepareRoleTier0CodexLegacyApprovals(t *testing.T) {
	for _, lead := range []bool{false, true} {
		spec := StartSpec{MCPSession: &MCPSession{URL: "http://127.0.0.1:9/mcp/session"}, Profile: Profile{WSTools: slices.Clone(AgentWSTools)}, ExecCutover: true, PermissionLevel: PermissionWorkdirWrite}
		if lead {
			spec.Lead = &LeadSpec{}
		}
		before, err := json.Marshal(codexThreadConfig(spec))
		if err != nil {
			t.Fatal(err)
		}
		for _, mode := range []string{"off", "shadow", "warn"} {
			spec.prepareMode = mode
			spec.workerDirectTools = []string{"do", "prepare"}
			after, err := json.Marshal(codexThreadConfig(spec))
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatalf("lead=%v mode=%s changed legacy approvals", lead, mode)
			}
		}
	}
}

func TestPrepareRoleTier0CodexReadParity(t *testing.T) {
	want := []string{"fs.read", "fs.grep", "fs.list", "code.symbols", "fs.glob"}
	if !slices.Equal(CodexReadWSTools, want) {
		t.Fatalf("reads=%v", CodexReadWSTools)
	}
	if got := cutoverReplacement(LifecyclePolicy{ExecReadTools: true}); !slices.Equal(got, []string{"exec.shell", "fs.read", "fs.grep", "fs.list"}) {
		t.Fatalf("cutover eligibility changed: %v", got)
	}
	legacyOrder := slices.DeleteFunc(slices.Clone(AgentWSTools), func(name string) bool { return !slices.Contains(want, name) })
	if !slices.Equal(legacyOrder, []string{"fs.glob", "fs.read", "fs.grep", "fs.list", "code.symbols"}) {
		t.Fatalf("allowlist order changed: %v", legacyOrder)
	}
}

func TestPrepareRoleTier0LeadLaunchProjection(t *testing.T) {
	h, f := newCodexLeadHarness(t)
	h.opts.WorkerToolProjection = func(backend, root, key string, allowed []string, permission PermissionLevel, forwards bool, exposure WorkerToolExposure) (WorkerToolProjection, error) {
		return WorkerToolProjection{DirectTools: []string{"do", "prepare"}, PrepareMode: "enforce", Narrowed: true}, nil
	}
	h.startAt(codexSyntheticEndpoint)
	id := h.lead(BackendCodex, LeadOptions{}).ID
	f.replyID = id
	h.send(id, "start")
	holder := h.holder(id)
	open := h.holders.acpInputs(holder, "thread/start")
	if len(open) != 1 {
		t.Fatalf("thread/start=%v", open)
	}
	tools, ok := jsonAt(open[0], "config", "mcp_servers", "ws", "tools").(map[string]any)
	if !ok || len(tools) != 2 || tools["do"] == nil || tools["prepare"] == nil {
		t.Fatalf("lead approvals=%v", tools)
	}
}

func TestPrepareRoleTier0WorkerLaunchProjection(t *testing.T) {
	backend := &fakeBackend{}
	h, _, child, _, _ := rootFoldHarness(t, backend)
	const catalog = "<tool-catalog hash=\"abcdef012345\">\nexec.shell [direct]\n</tool-catalog>"
	var exposure WorkerToolExposure
	h.runner.opts.WorkerToolProjection = func(_ string, _ string, _ string, _ []string, _ PermissionLevel, _ bool, launch WorkerToolExposure) (WorkerToolProjection, error) {
		exposure = launch
		block := catalog
		return WorkerToolProjection{DirectTools: []string{"do", "prepare", "exec.shell", "exec.run", "exec.locked"}, PrepareMode: "enforce", Narrowed: true, ToolCatalog: &block}, nil
	}
	legacyCalls := 0
	h.runner.opts.WorkerToolCatalog = func(string, string, string, []string, PermissionLevel, bool) (string, error) {
		legacyCalls++
		return "wrong legacy catalog", nil
	}
	def := Profile{Backend: BackendClaude, WSTools: []string{"do", "prepare", "doc", "mailbox.send", "exec.shell"}}
	if err := h.runner.writePermissionSelection(child.id, child.dir, PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}
	var err error
	child.do(func() { child.stopProcess(""); err = child.startWorker(child.record(), def, false) })
	if err != nil {
		t.Fatal(err)
	}
	spec := backend.start(0)
	if spec.prepareMode != "enforce" || !spec.prepareListingNarrowed || !reflect.DeepEqual(spec.workerDirectTools, []string{"do", "prepare", "exec.shell", "exec.run", "exec.locked"}) {
		t.Fatalf("projection not passed to backend: mode=%s narrowed=%v direct=%v", spec.prepareMode, spec.prepareListingNarrowed, spec.workerDirectTools)
	}
	if spec.ApprovalStrategy != ApprovalStrategyNativeAuto || exposure.ApprovalStrategy != spec.ApprovalStrategy {
		t.Fatalf("strategy=%s exposure=%s", spec.ApprovalStrategy, exposure.ApprovalStrategy)
	}
	raw, err := os.ReadFile(spec.Instructions)
	if err != nil || !strings.Contains(string(raw), catalog) || legacyCalls != 0 {
		t.Fatalf("catalog not installed from projection: err=%v legacyCalls=%d instructions=%s", err, legacyCalls, raw)
	}
	child.doT(t, func(failf func(string, ...any)) {
		if child.installedCatalogHash != "abcdef012345" {
			failf("installed catalog hash=%q", child.installedCatalogHash)
		}
	})
	rules := claudeAllowedRules(spec)
	if !slices.Contains(rules, "mcp__ws__prepare") || slices.Contains(rules, "mcp__ws__exec_shell") || slices.Contains(rules, "mcp__ws__exec_run") || slices.Contains(rules, "mcp__ws__exec_locked") || slices.Contains(rules, "mcp__ws__doc") {
		t.Fatalf("native auto approvals=%v", rules)
	}
}

func TestPrepareRoleTier0ExemptProfiles(t *testing.T) {
	for _, profile := range []string{"prepare-selector", "whiteboard-executor", "whiteboard-explore", "rig-studio", "companion-body", "companion-work", "mini-assistant", SupportProfileClaude, SupportProfilePi, SearchAnswerProfileClaude, SearchAnswerProfilePi} {
		if !PrepareExemptProfile(profile) {
			t.Errorf("helper %q lost exemption", profile)
		}
	}
	for _, profile := range []string{"explore", "ops-runner", "ship-handler", "sublead", LeadProfileClaude, LeadProfileCodex, LeadProfileAgy, "", "custom"} {
		if PrepareExemptProfile(profile) {
			t.Errorf("ordinary profile %q became exempt", profile)
		}
	}
}
