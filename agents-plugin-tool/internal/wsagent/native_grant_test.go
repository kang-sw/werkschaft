package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This child records the actual Send payload and acknowledges it synchronously.
// No provider, scheduling window, or subprocess is needed to check turn policy.
type codexGrantChild struct {
	proc  *streamProcess
	calls []map[string]any
}

func (*codexGrantChild) name() string         { return "codex-grant-test" }
func (*codexGrantChild) kill()                {}
func (*codexGrantChild) stop(<-chan struct{}) {}
func (c *codexGrantChild) write(line []byte) error {
	var msg struct {
		ID     string         `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	if err := json.Unmarshal(line, &msg); err != nil {
		return err
	}
	if msg.Method != "turn/start" {
		return fmt.Errorf("unexpected request %s", msg.Method)
	}
	c.calls = append(c.calls, msg.Params)
	c.proc.answer(msg.ID, controlAnswer{ok: true, body: json.RawMessage(`{}`)})
	return nil
}

func TestCodexWritableRoots(t *testing.T) {
	t.Parallel()
	t.Run("recorded gate", func(t *testing.T) {
		msgs := readCodexFixture(t, "codex-0.170.0-writable-roots.jsonl")
		if !codexWritableRootsSupported {
			t.Fatal("verified fixture gate is disabled")
		}
		open := responseTo(t, msgs, "2")
		if open.Error != nil || jsonAt(open.Result, "thread", "cliVersion") != "0.170.0" {
			t.Fatalf("open: %s", open.Result)
		}
		turn := firstIn(t, msgs, "turn/start")
		if !jsonEqual(jsonAt(turn.Params, "sandboxPolicy"), map[string]any{"type": "workspaceWrite", "writableRoots": []string{"/work/native-grant/B"}}) || jsonAt(turn.Params, "approvalPolicy") != "never" {
			t.Fatalf("turn policy: %s", turn.Params)
		}
		if responseTo(t, msgs, "3").Error != nil {
			t.Fatal("per-turn writableRoots rejected")
		}
		enforced, done := false, false
		for _, m := range msgs {
			if m.Method == "item/commandExecution/requestApproval" {
				t.Fatal("probe escalated")
			}
			if m.Method == "item/completed" && m.str("item", "type") == "commandExecution" {
				output := m.str("item", "aggregatedOutput")
				enforced = strings.Contains(output, "B=0 C=1") && strings.Contains(output, "operation not permitted: /work/native-grant/C/written.txt") && jsonAt(m.Params, "item", "exitCode") == float64(0)
			}
			if m.Method == "turn/completed" {
				done = m.str("turn", "status") == "completed"
			}
		}
		if !enforced || !done {
			t.Fatalf("write controls enforced=%v, turn complete=%v", enforced, done)
		}
	})
	for _, tc := range []struct {
		name, mode, kind string
		worker           bool
	}{
		{"worker workspace", "workspace-write", "workspaceWrite", true},
		{"worker read only", "read-only", "readOnly", true},
		{"worker full", "danger-full-access", "dangerFullAccess", true},
		{"lead workspace", "workspace-write", "workspaceWrite", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := newStreamProcess(newCodexMapper("grant-thread"), codexProtocol{})
			child := &codexGrantChild{proc: stream}
			stream.child = child
			var grants wsfs.CapabilityGrants
			p := &codexProcess{streamProcess: stream, m: newCodexMapper("grant-thread"), worker: tc.worker, mode: tc.mode, policy: "never", grants: func() wsfs.CapabilityGrants { return grants }}
			check := func(want map[string]any) {
				t.Helper()
				if err := p.Send("next"); err != nil {
					t.Fatal(err)
				}
				call := child.calls[len(child.calls)-1]
				if !jsonEqual(call["sandboxPolicy"], want) || call["approvalPolicy"] != "never" {
					t.Fatalf("turn policy: %v", call)
				}
			}
			plain := map[string]any{"type": tc.kind}
			check(plain)
			grants.ReadRoots = []string{"/read-only-grant"}
			check(plain)
			grants.WriteRoots = []string{"/write-grant"}
			if codexWritableRootsSupported && tc.worker && tc.mode == "workspace-write" {
				check(map[string]any{"type": tc.kind, "writableRoots": []string{"/write-grant"}})
			} else {
				check(plain)
			}
			grants.WriteRoots = nil // The same process refreshes after revocation.
			check(plain)
			p.grants = nil
			check(plain)
		})
	}
	t.Run("runner live grants", func(t *testing.T) {
		h, _ := agentHarness(t, nil)
		id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "workdir-write"})
		view := h.backend.start(0).CapabilityGrants
		if view == nil || len(view().WriteRoots) != 0 {
			t.Fatal("worker launch lacks an empty live view")
		}
		g := mustCapabilityGrant(t, h, h.leadCaller(), id, AgentGrantRequest{ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessWrite}}})
		canonical := g.Grant.Paths[0].Path
		if !slices.Equal(view().WriteRoots, []string{canonical}) {
			t.Fatalf("live write roots: %+v", view())
		}
		if _, err := h.runner.AgentRevoke(h.leadCaller(), AgentRevokeRequest{Address: AgentAddress(id), GrantID: g.Grant.ID}); err != nil {
			t.Fatal(err)
		}
		if len(view().WriteRoots) != 0 {
			t.Fatalf("revoked write roots: %+v", view())
		}
	})
}

// The Claude probe did not pass its gate (provider quota, before tools ran).
// Until a positive/negative probe succeeds, every grant stays out of argv.
func TestClaudeArgsAddDir(t *testing.T) {
	t.Parallel()
	for _, tools := range []string{`["Read"]`, `["Read","Edit"]`, `["Read","Write"]`, `["Read","Bash(git status)"]`} {
		for _, write := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/write=%v", tools, write), func(t *testing.T) {
				spec := claudeSpec(t, `{"backend":"claude","tools":`+tools+`}`)
				spec.CapabilityGrants = func() wsfs.CapabilityGrants {
					g := wsfs.CapabilityGrants{ReadRoots: []string{"/added"}}
					if write {
						g.WriteRoots = []string{"/added"}
					}
					return g
				}
				args, err := claudeArgs(spec)
				if err != nil {
					t.Fatal(err)
				}
				if slices.Contains(args, "--add-dir") || slices.Contains(args, "/added") {
					t.Fatalf("unproven native widening: %v", args)
				}
				i := slices.Index(args, "--allowedTools")
				if i < 0 || !slices.Equal(args[i+1:], claudeAllowedRules(spec)) {
					t.Fatalf("variadic allowlist placement: %v", args)
				}
			})
		}
	}
}

func TestCapabilityGrantNativeState(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendPiRPC, BackendWerk} {
		for _, access := range []string{GrantAccessRead, GrantAccessWrite} {
			t.Run(backend+"/"+access, func(t *testing.T) {
				rec := Record{Backend: backend}
				policy := builtinLifecycle(backend)
				g := capabilityGrant{Paths: []GrantPath{{Path: "/extra", Access: access}}}
				want := grantNativeDaemonOnly(backend)
				if backend == BackendWerk || backend == BackendCodex && codexWritableRootsSupported {
					want = GrantNativeApplied
				}
				if got := grantNativeState(rec, g, PermissionWorkdirWrite, PermissionWorkdirWrite, policy); got != want {
					t.Fatalf("native=%s want=%s", got, want)
				}
				g.Authority = PermissionWorkdirWrite
				if got := grantNativeState(rec, g, PermissionReadOnly, PermissionReadOnly, policy); got != GrantNativePending {
					t.Fatalf("pending elevation=%s", got)
				}
				g.Authority = ""
				if access == GrantAccessWrite {
					if got := grantNativeState(rec, g, PermissionReadOnly, PermissionReadOnly, policy); got != GrantNativePending {
						t.Fatalf("pending write authority=%s", got)
					}
				}
			})
		}
	}
	// A registration alias must get the same behavior without a harness-name branch.
	policy := LifecyclePolicy{PerTurnWriteGrants: true}
	rec := Record{Backend: "synthetic"}
	if got := grantNativeState(rec, capabilityGrant{}, PermissionWorkdirWrite, "", policy); got != GrantNativeApplied {
		t.Fatalf("trait alias: %s", got)
	}
	command := capabilityGrant{Commands: []string{"make"}}
	if got := grantNativeState(rec, command, PermissionReadOnly, PermissionReadOnly, policy); got != grantNativeDaemonOnly(rec.Backend) {
		t.Fatalf("native command grant: %s", got)
	}
	if got := grantNativeState(rec, command, PermissionReadOnly, PermissionWorkdirWrite, policy); got != GrantNativePending {
		t.Fatalf("lowered command binding: %s", got)
	}
}

func TestCapabilityGrantNativePathNarrowing(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"revoke", "cascade"} {
		t.Run(op, func(t *testing.T) {
			// A synthetic backend advertises the same registration trait as Codex.
			// The shared lifecycle must follow the trait rather than the harness name.
			h, _ := agentHarness(t, func(o *Options) {
				reg := o.Backends[BackendClaude]
				reg.Lifecycle.PerTurnWriteGrants = true
				o.Backends[BackendClaude] = reg
			})
			parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
			id, p := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "child", Tier: "small", Authority: "workdir-write"})
			g := mustCapabilityGrant(t, h, h.holderOf(parent), id, AgentGrantRequest{ExtraPaths: []GrantPath{{Path: h.root, Access: GrantAccessWrite}}})
			c := h.runner.conv(id)
			c.do(func() {
				if c.dirtyPermission || c.dirtyGrantLaunch || p.isClosed() {
					t.Error("per-turn widening restarted or armed a restart")
				}
				c.setStatus(func() { c.bgTasks = 1 })
			})
			if op == "revoke" {
				result, err := h.runner.AgentRevoke(h.holderOf(parent), AgentRevokeRequest{Address: AgentAddress(id), GrantID: g.Grant.ID})
				if err != nil {
					t.Fatal(err)
				}
				if result.Native != GrantNativePending {
					t.Fatalf("narrowing native=%s", result.Native)
				}
			} else {
				if _, err := h.runner.SetPermissionLevel(parent, PermissionReadOnly); err != nil {
					t.Fatal(err)
				}
				waitCapabilityDrop(t, h, id, g.Grant.ID, GrantReasonGranterNarrowed)
			}
			c.do(func() {
				if !c.turn || !c.dirtyPermission || c.dirtyGrantLaunch || c.workerPermissionLevel != PermissionWorkdirWrite {
					t.Error("path narrowing did not arm the permission boundary at unchanged authority")
				}
			})
			p.reply("turn complete")
			wstestutil.Wait(t, "native path narrowing stops despite live background task", func() (bool, string) { return p.isClosed(), "native sandbox still live" })
		})
	}
}
