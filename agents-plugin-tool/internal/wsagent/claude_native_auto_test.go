package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"slices"
	"strings"
	"testing"
)

var nativeAutoTestRules = []string{"mcp__ws__do", "mcp__ws__call", "mcp__ws__exec_list", "mcp__ws__exec_tail", "mcp__ws__exec_stop", "mcp__ws__todo_list"}

func TestClaudeNativeAutoArgs(t *testing.T) {
	t.Parallel()
	spec := claudePluginLeadSpec(t)
	spec.ApprovalStrategy = ApprovalStrategyNativeAuto
	spec.Lead.PermissionMode = "auto"
	spec.Lead.NativeAutoAllowedTools = slices.Clone(nativeAutoTestRules)
	args, err := claudeLeadArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	if mode, _ := flagValue(args, "--permission-mode"); mode != "auto" {
		t.Fatal(args)
	}
	if slices.Contains(args, "mcp__ws") {
		t.Fatalf("bare server rule: %v", args)
	}
	for _, rule := range nativeAutoTestRules {
		if !slices.Contains(args, rule) {
			t.Fatalf("missing %s: %v", rule, args)
		}
	}
	for _, name := range []string{"shell", "run", "locked", "write", "spawn"} {
		if slices.Contains(args, "mcp__ws__exec_"+name) {
			t.Fatal(args)
		}
	}
	for _, rules := range [][]string{nil, {}, {"mcp__ws"}, {"mcp__ws__"}, {"mcp__ws__do(*)"}, {"mcp__ws__exec_shell"}, {"mcp__ws__exec_run"}, {"mcp__ws__exec_locked"}, {"mcp__ws__exec_write"}, {"mcp__ws__exec_spawn"}} {
		spec.Lead.NativeAutoAllowedTools = rules
		if _, err := claudeLeadArgs(spec); err == nil {
			t.Fatalf("accepted unsafe allowlist %q", rules)
		}
	}
	worker := claudeSpec(t, `{"backend":"claude","tools":["Read"]}`)
	worker.ApprovalStrategy = ApprovalStrategyManual
	args, err = claudeArgs(worker)
	if err != nil {
		t.Fatal(err)
	}
	if mode, _ := flagValue(args, "--permission-mode"); mode != "dontAsk" {
		t.Fatal(args)
	}
}
func nativeAutoLeadHarness(t *testing.T) *leadHarness {
	t.Helper()
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.PermissionLevels = LeadPermissionLevels()
	reg.Catalog = BuiltinBackendRegistrations()[BackendClaude].Catalog
	reg.ApprovalCapabilities = BuiltinBackendRegistrations()[BackendClaude].ApprovalCapabilities
	reg.EscalationAdapter = BuiltinBackendRegistrations()[BackendClaude].EscalationAdapter
	h.opts.Backends[BackendClaude] = reg
	h.opts.LeadNativeAutoAllowedTools = func(backend, root, key string, rec Record) ([]string, error) {
		if backend != BackendClaude || key == "" || rec.ReplyID == "" {
			return nil, errors.New("missing launch binding")
		}
		return slices.Clone(nativeAutoTestRules), nil
	}
	return h
}
func TestNativeAutoFreshLeadLaunchRestoresVerifiedProof(t *testing.T) {
	t.Parallel()
	h := nativeAutoLeadHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"})
	h.send(st.ID, "running")
	holder := h.holder(st.ID)
	args := h.holders.spawned(holder).Argv
	if !slices.Contains(args, "mcp__ws__exec_list") || slices.Contains(args, "mcp__ws") {
		t.Fatal(args)
	}
	c := h.runner.conv(st.ID)
	c.do(func() {
		if !c.launchedNativeAuto || c.effectiveApprovalStrategy() != ApprovalStrategyNativeAuto || !c.execImmediate() {
			t.Error("fresh split allowlist did not enable native auto")
		}
	})
	grant, err := h.runner.ApproveExec(context.Background(), st.ID, ExecApproval{Tool: "exec.shell", Command: "echo ok"})
	if err != nil || grant != ExecGrantPosture {
		t.Fatalf("native auto: %v %v", grant, err)
	}
	// HTTP launch snapshots and the effective workflow stamp bind this proof.
	nativeAutoAssertPersistedProof(t, h.record(st.ID), holder)
	h.restart()
	wait(t, "lead holder ownership", h.runner.rejoined)
	nativeAutoWaitStrategy(t, h, st.ID, ApprovalStrategyNativeAuto)
	nativeAutoAssertExecPosture(t, h, st.ID)
}

func nativeAutoAssertExecModal(t *testing.T, h *leadHarness, id string) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	res := askExec(ctx, h, id, "echo permission")
	p := execPrompt(t, h, id)
	if _, err := h.runner.AnswerApproval(id, p.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if got := nativeAutoTakeExecResult(t, res); got.err != nil || got.grant != ExecGrantAnswer {
		t.Fatalf("%+v", got)
	}
}
func TestNativeAutoLiveSelectionAndTrustedHello(t *testing.T) {
	t.Parallel()
	h := nativeAutoLeadHarness(t).start()
	h.runner.SetEndpoint("http://127.0.0.1:1")
	st := h.lead(BackendClaude, LeadOptions{PermissionLevel: PermissionWorkdirWrite, permissionUser: true})
	h.send(st.ID, "running manual")
	h.holder(st.ID)
	c := h.runner.conv(st.ID)
	rec := h.record(st.ID)
	hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
	if !ok || hello.ApprovalStrategy == nil || hello.ApprovalStrategy() != "manual" {
		t.Fatal("missing trusted live callback")
	}
	c.do(func() {
		if err := c.setPermissionSelection(PermissionWorkdirWrite, ApprovalStrategyNativeAuto, true, false); err != nil {
			t.Error(err)
		}
	})
	if hello.ApprovalStrategy() != "manual" {
		t.Fatal("enabled old allowlist before relaunch")
	}
	nativeAutoAssertExecModal(t, h, st.ID)
	c.do(func() {
		// Keep the running turn in place while exercising live revocation.
		c.setStatus(func() { c.launchedNativeAuto = true; c.activeMode = "auto" })
		c.dirtyPermission = false
	})
	if hello.ApprovalStrategy() != "native_auto" {
		t.Fatal("callback captured an old value")
	}
	c.do(func() {
		if err := c.setPermissionSelection(PermissionWorkdirWrite, ApprovalStrategyManual, true, false); err != nil {
			t.Error(err)
		}
	})
	if hello.ApprovalStrategy() != "manual" {
		t.Fatal("disable did not revoke immediately")
	}
	nativeAutoAssertExecModal(t, h, st.ID)
	var spoof wsdashboard.ProxyHello
	if err := json.Unmarshal([]byte(`{"ApprovalStrategy":"native_auto","approval_strategy":"native_auto"}`), &spoof); err != nil {
		t.Fatal(err)
	}
	if spoof.ApprovalStrategy != nil {
		t.Fatal("wire populated trusted callback")
	}
	raw, err := json.Marshal(hello)
	if err != nil || strings.Contains(string(raw), "ApprovalStrategy") || strings.Contains(string(raw), "approval_strategy") {
		t.Fatalf("%s %v", raw, err)
	}
}
func TestNativeAutoLaunchFailClosed(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"unwired", "empty", "error", "backend-failure"} {
		t.Run(tc, func(t *testing.T) {
			h := nativeAutoLeadHarness(t)
			switch tc {
			case "unwired":
				h.opts.LeadNativeAutoAllowedTools = nil
			case "empty":
				h.opts.LeadNativeAutoAllowedTools = func(string, string, string, Record) ([]string, error) { return nil, nil }
			case "error":
				h.opts.LeadNativeAutoAllowedTools = func(string, string, string, Record) ([]string, error) {
					return nil, errors.New("inventory unavailable")
				}
			case "backend-failure":
				h.holders.spawnErr = errors.New("spawn refused")
			}
			h.start()
			st := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"})
			h.send(st.ID, "running")
			c := h.runner.conv(st.ID)
			if tc == "unwired" {
				holder := h.holder(st.ID)
				if !slices.Contains(h.holders.spawned(holder).Argv, "mcp__ws") {
					t.Fatal("unwired fixture lost legacy launch")
				}
			} else {
				eventually(t, "the launch refusal", func() bool { return c.lastError() != "" })
			}
			c.do(func() {
				if c.launchedNativeAuto || c.effectiveApprovalStrategy() != ApprovalStrategyManual {
					t.Error("failed or unwired launch opened auto")
				}
				if tc != "unwired" && c.proc != nil {
					t.Error("failed launch retained process")
				}
			})
		})
	}
}

type nativeAutoRecordingProc struct {
	Process
	explicit bool
}

func (p *nativeAutoRecordingProc) activePermissionMode() string { return "auto" }
func (p *nativeAutoRecordingProc) recordExecLaunch(_ context.Context, call execjob.ModelLaunch) (bool, error) {
	p.explicit = call.RequireExplicit
	return false, nil
}
func TestNativeAutoRecordExecLaunchRequiresLaunchProof(t *testing.T) {
	t.Parallel()
	r, dir, _, _ := approvalStrategyStore(t, false, `{"permission_level":"workdir-write","approval_strategy":"native_auto"}`)
	r.opts.Backends = BuiltinBackendRegistrations()
	r.SetEndpoint("http://127.0.0.1:1")
	rec := approvalStrategyRecord()
	rec.Root = t.TempDir()
	p := &nativeAutoRecordingProc{}
	c := &conv{r: r, dir: dir, rec: rec, proc: p}
	r.convs = map[string]*conv{rec.ReplyID: c}
	session := r.attachMCP(rec.ReplyID, "", nil, rec.Root, 0, rec.Backend)
	c.bindDurableMCP(session, rec, p, PermissionWorkdirWrite)
	session.Started(nil, 0)
	hello, _, ok := r.ResolveMCPToken(session.Token)
	if !ok {
		t.Fatal("no token binding")
	}
	check := func(launched bool, want bool) {
		t.Helper()
		c.setStatus(func() { c.launchedNativeAuto = launched })
		if _, err := hello.RecordExecLaunch(context.Background(), execjob.ModelLaunch{ID: "call", Tool: "exec.run", Approval: &execjob.HostedCall{}}); err != nil || p.explicit != want {
			t.Fatalf("launched=%v explicit=%v err=%v", launched, p.explicit, err)
		}
	}
	check(false, true)
	check(true, false)
	if err := r.writePermissionSelectionStrategy(rec.ReplyID, dir, PermissionWorkdirWrite, strategyClear); err != nil {
		t.Fatal(err)
	}
	c.setStatus(func() { c.rec.PermissionMode = "acceptEdits" })
	check(true, true)
}

func TestNativeAutoKeepsOtherLeadRolesManual(t *testing.T) {
	t.Parallel()
	for _, role := range []string{companionRoleWork, companionRoleRigStudio, "child"} {
		t.Run(role, func(t *testing.T) {
			h := nativeAutoLeadHarness(t)
			calls := 0
			h.opts.LeadNativeAutoAllowedTools = func(string, string, string, Record) ([]string, error) { calls++; return nativeAutoTestRules, nil }
			h.start()
			opts := LeadOptions{PermissionMode: "auto"}
			if role != "child" {
				opts.CompanionRole = role
			}
			st := h.lead(BackendClaude, opts)
			c := h.runner.conv(st.ID)
			if role == "child" {
				c.do(func() { c.update(func(rec *Record) { rec.Parent = &ParentRef{ReplyID: "parent"} }) })
			}
			h.send(st.ID, "running")
			holder := h.holder(st.ID)
			if calls != 0 {
				t.Fatal("non-top-level lead built native auto rules")
			}
			if slices.Contains(h.holders.spawned(holder).Argv, "mcp__ws__exec_list") {
				t.Fatal("non-top-level lead got split rules")
			}
			c.do(func() {
				if c.launchedNativeAuto || c.execImmediate() {
					t.Error("role bypassed exec approval")
				}
			})
		})
	}
}
func TestNativeAutoLegacyBareAllowlistRejoinStaysManual(t *testing.T) {
	t.Parallel()
	h := nativeAutoLeadHarness(t)
	callback := h.opts.LeadNativeAutoAllowedTools
	h.opts.LeadNativeAutoAllowedTools = nil
	h.start()
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"})
	h.send(st.ID, "running")
	holder := h.holder(st.ID)
	if !slices.Contains(h.holders.spawned(holder).Argv, "mcp__ws") {
		t.Fatal("fixture is not a legacy bare allowlist")
	}
	h.opts.LeadNativeAutoAllowedTools = callback
	h.restart()
	wait(t, "lead holder ownership", h.runner.rejoined)
	c := h.runner.conv(st.ID)
	c.do(func() {
		if c.effectiveApprovalStrategy() != ApprovalStrategyManual || c.execImmediate() {
			t.Error("legacy rejoin enabled native auto")
		}
	})
	nativeAutoAssertExecModal(t, h, st.ID)
}

// Ineligible children retain the manual worker launch policy; eligible children
// inherit native auto under the Phase 2 child-strategy tests.
func TestNativeAutoLeadDoesNotChangeWorkerPolicy(t *testing.T) {
	t.Parallel()
	h := nativeAutoLeadHarness(t)
	before := h.opts.Backends[BackendClaude].WorkerAutoApprove
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "claude-small", BackendClaude, "high"); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	parent := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto"})
	h.send(parent.ID, "running")
	h.holder(parent.ID)
	res, err := h.runner.AgentSpawn(LeadCaller(parent.ID, h.root, BackendClaude, h.opts.Config), AgentSpawnRequest{Prompt: "work", Tier: "claude.small", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(res.Address)
	args := h.holders.spawned(h.holder(id)).Argv
	if mode, _ := flagValue(args, "--permission-mode"); mode != "dontAsk" {
		t.Fatal(args)
	}
	// Neither an ordinary worker start nor its cleanup should populate the
	// native-auto generation working set.
	broker := h.runner.escalations
	assertNoGeneration := func() {
		t.Helper()
		broker.mu.Lock()
		defer broker.mu.Unlock()
		if len(broker.latestGen) != 0 {
			t.Fatalf("ordinary worker leaked generations: %v", broker.latestGen)
		}
	}
	assertNoGeneration()
	h.runner.conv(id).do(func() { h.runner.conv(id).stopProcess("") })
	assertNoGeneration()
	if h.runner.BackendRegistrations()[BackendClaude].WorkerAutoApprove != before {
		t.Fatal("lead changed worker auto approval")
	}
}
