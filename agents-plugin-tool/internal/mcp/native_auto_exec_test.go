package mcp

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNativeAutoAllowedToolsMatchAuthorizedInventory(t *testing.T) {
	for _, codeMode := range []bool{false, true} {
		for _, fallback := range []bool{false, true} {
			for _, prepare := range []string{PrepareModeOff, PrepareModeEnforce} {
				t.Run(map[bool]string{false: "ordinary", true: "code-mode"}[codeMode]+"/call="+map[bool]string{false: "off", true: "on"}[fallback]+"/prepare="+prepare, func(t *testing.T) {
					regs := wsagent.BuiltinBackendRegistrations()
					reg := regs[wsagent.BackendClaude]
					reg.CallFallback = fallback
					regs[wsagent.BackendClaude] = reg
					s, f := hostedBackendConnection(t, wsagent.BackendClaude, regs)
					resolver := s.sessionResolver("", builtinConfigDefaults())
					if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", map[bool]string{false: "off", true: "on"}[codeMode], wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
						t.Fatal(err)
					}
					setPrepareMode(t, s, f.hosted, prepare, wsconfig.ScopeSession)
					s.approvalStrategy = func() string { return string(wsagent.ApprovalStrategyNativeAuto) }
					s.execCutover = wsagent.BackendClaude
					s.exec = func() *execjob.Hosted { return &execjob.Hosted{} }
					s.fileWrites = &wsfs.FileWriteSession{Root: f.root, Cwd: f.root, Authority: wsfs.AuthorityWorkdirWrite}
					bindPrepareTestCapabilities(t, s, f.hosted)
					// CurlAccessReader mirrors the production options (cmd/ws-mcp/dashboard.go
					// nativeAutoOptions, built by proxyHost.mcpOptions in proxy.go).
					opts := ServerOptions{CurlAccessReader: s.curlAccessReader, Root: f.root, Version: "test", Env: os.Environ(), Conversation: s.conversation, RecordReader: f.records, CallerBinding: s.callerBinding, AgentBackends: s.agents.(AgentBackendRegistry), Agents: s.agents, ExecCutover: s.execCutover, Exec: s.exec, FileWrites: s.fileWrites, NativeReadsRemoved: s.nativeReadsRemoved, ApprovalStrategy: s.approvalStrategy}
					allowed, err := ClaudeNativeAutoAllowedTools(opts, reg, f.hosted)
					if err != nil {
						t.Fatal(err)
					}
					again, err := ClaudeNativeAutoAllowedTools(opts, reg, f.hosted)
					if err != nil || !slices.Equal(allowed, again) || !slices.IsSorted(allowed) || len(slices.Compact(slices.Clone(allowed))) != len(allowed) {
						t.Fatalf("unstable: %v %v %v", allowed, again, err)
					}
					// Compare to this real connection's authorized discovery, including its
					// code-mode projection and backend alias spelling.
					entry, ok := s.lookupSession(f.hosted)
					if !ok {
						t.Fatal("missing lead")
					}
					listed := s.callDiscoveryTools(f.hosted, entry, true)
					if projection, enforce := s.prepareListingFor(f.hosted, entry, true); enforce {
						listed = projection.direct
						// Native-auto exec stays directly callable under prepare,
						// but must still be excluded from launch pre-approval.
						for _, name := range []string{"exec.shell", "exec.run", "exec.locked", "exec.write"} {
							if !projection.directNames[name] {
								t.Fatalf("prepare lost protected direct route %s", name)
							}
						}
					} else if codeMode && prepare == PrepareModeEnforce {
						t.Fatal("enforced prepare projection missing")
					} else if codeMode {
						listed = s.filterCodeModeTier0(s.connectionDescriptor(), listed)
					}
					var want []string
					for _, tool := range listed {
						alias := tool["name"].(string)
						if !wsagent.IsNativeAutoIndirectBlockedExec(s.connectionDescriptor().aliases.canonical(alias)) {
							want = append(want, "mcp__ws__"+strings.ReplaceAll(alias, ".", "_"))
						}
					}
					slices.Sort(want)
					if !slices.Equal(allowed, slices.Compact(want)) {
						t.Fatalf("allowed=%v; visible=%v", allowed, want)
					}
					for _, name := range []string{"do", "exec_list", "exec_tail", "exec_stop"} {
						if codeMode && prepare == PrepareModeEnforce && name != "do" {
							if slices.Contains(allowed, "mcp__ws__"+name) {
								t.Fatalf("inner-only %s entered prepare launch inventory", name)
							}
							continue
						}
						if !slices.Contains(allowed, "mcp__ws__"+name) {
							t.Fatalf("missing %s: %v", name, allowed)
						}
					}
					if slices.Contains(allowed, "mcp__ws__call") != (fallback && !codeMode) {
						t.Fatalf("call visibility widened: %v", allowed)
					}
					for _, name := range []string{"exec_shell", "exec_run", "exec_locked", "exec_write", "exec_spawn", "studio_file_delete", "daemon_stop"} {
						if slices.Contains(allowed, "mcp__ws__"+name) {
							t.Fatalf("unauthorized %s", name)
						}
					}
					if _, err := ClaudeNativeAutoAllowedTools(opts, reg, "unknown"); err == nil {
						t.Fatal("accepted unknown session")
					}
					// A descendant key cannot inherit its lead-only inventory.
					child, err := ClaudeNativeAutoAllowedTools(opts, reg, f.child)
					if err != nil {
						t.Fatal(err)
					}
					if slices.Contains(child, "mcp__ws__workflow_state") {
						t.Fatal("child acquired lead-only tool")
					}
				})
			}
		}
	}
}

func TestNativeAutoLaunchFingerprintInputsTrackProjectionDrift(t *testing.T) {
	// These are the real launch resolver inputs. wsagent owns digest policy;
	// here a changed inventory must reach it without a second projection.
	for _, tc := range []struct {
		name       string
		codeMode   bool
		change     string
		gainedTool string
		lostTool   string
	}{
		{name: "ordinary/prepare", change: "prepare", gainedTool: "prepare"},
		{name: "code-mode/prepare", codeMode: true, change: "prepare", gainedTool: "prepare", lostTool: "exec_list"},
		{name: "ordinary/call", change: "call", gainedTool: "call"},
		{name: "ordinary/exec-host", change: "exec-host", gainedTool: "exec_list"},
		{name: "code-mode/exec-host", codeMode: true, change: "exec-host", gainedTool: "exec_list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			regs := wsagent.BuiltinBackendRegistrations()
			reg := regs[wsagent.BackendClaude]
			reg.CallFallback = false
			regs[wsagent.BackendClaude] = reg
			s, f := hostedBackendConnection(t, wsagent.BackendClaude, regs)
			resolver := s.sessionResolver(f.hosted, builtinConfigDefaults())
			if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", map[bool]string{false: "off", true: "on"}[tc.codeMode], wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			setPrepareMode(t, s, f.hosted, PrepareModeOff, wsconfig.ScopeSession)
			s.fileWrites = &wsfs.FileWriteSession{Root: f.root, Cwd: f.root, Authority: wsfs.AuthorityWorkdirWrite}
			bindPrepareTestCapabilities(t, s, f.hosted)
			opts := ServerOptions{
				CurlAccessReader: s.curlAccessReader, Root: f.root, Version: "test", Env: os.Environ(),
				Conversation: s.conversation, RecordReader: f.records, CallerBinding: s.callerBinding,
				AgentBackends: s.agents.(AgentBackendRegistry), Agents: s.agents,
				ExecCutover:        wsagent.BackendClaude,
				FileWrites:         s.fileWrites,
				NativeReadsRemoved: s.nativeReadsRemoved,
				ApprovalStrategy:   func() string { return string(wsagent.ApprovalStrategyNativeAuto) },
			}
			execHost := func() *execjob.Hosted { return &execjob.Hosted{} }
			if tc.change != "exec-host" {
				opts.Exec = execHost
			}
			launchInputs := func() []string {
				t.Helper()
				allowed, err := ClaudeNativeAutoAllowedTools(opts, reg, f.hosted)
				if err != nil {
					t.Fatal(err)
				}
				if len(allowed) == 0 || !slices.IsSorted(allowed) || len(slices.Compact(slices.Clone(allowed))) != len(allowed) {
					t.Fatalf("empty or unnormalized launch inventory: %v", allowed)
				}
				for _, name := range []string{"exec_shell", "exec_run", "exec_locked", "exec_write", "exec_spawn"} {
					if slices.Contains(allowed, "mcp__ws__"+name) {
						t.Fatalf("protected/indirect %s entered launch inventory: %v", name, allowed)
					}
				}
				if !slices.Contains(allowed, "mcp__ws__do") {
					t.Fatalf("lost ordinary inner-tool route: %v", allowed)
				}
				return allowed
			}
			before := launchInputs()
			switch tc.change {
			case "prepare":
				setPrepareMode(t, s, f.hosted, PrepareModeEnforce, wsconfig.ScopeSession)
			case "call":
				reg.CallFallback = true
			case "exec-host":
				opts.Exec = execHost
			}
			after := launchInputs()
			if slices.Equal(before, after) {
				t.Fatalf("%s did not change launch fingerprint inputs: %v", tc.change, after)
			}
			gained := "mcp__ws__" + tc.gainedTool
			if slices.Contains(before, gained) || !slices.Contains(after, gained) {
				t.Fatalf("expected newly allowed %s: before=%v after=%v", gained, before, after)
			}
			if tc.lostTool != "" {
				lost := "mcp__ws__" + tc.lostTool
				if !slices.Contains(before, lost) || slices.Contains(after, lost) {
					t.Fatalf("expected removed %s: before=%v after=%v", lost, before, after)
				}
			}
			if again := launchInputs(); !slices.Equal(after, again) {
				t.Fatalf("unchanged launch inputs drifted: %v != %v", after, again)
			}
		})
	}
}

func TestNativeAutoIndirectExecRefusedBeforeExecution(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	s.approvalStrategy = func() string { return "native_auto" }
	for _, canonical := range []string{"exec.shell", "exec.run", "exec.locked", "exec.write", "exec.spawn"} {
		for _, spelling := range []string{canonical, strings.ReplaceAll(canonical, ".", "_"), "ws/" + canonical, "mcp__ws__" + strings.ReplaceAll(canonical, ".", "_")} {
			args := map[string]any{"session_key": "forged", "cmd": "never run", "exe": "never run", "exec_id": "never run", "text": "never write"}
			want := "mcp__ws__" + strings.ReplaceAll(canonical, ".", "_")
			if canonical == "exec.spawn" {
				want = "mcp__ws__exec_shell"
			}
			// Static preflight and runtime use the identical central gate; combined
			// provenance covers call re-entry when already inside do.
			for _, opts := range []dispatchOptions{{preflight: true, doInner: true}, {doInner: true}, {callInner: true}, {doInner: true, callInner: true}} {
				resp := s.callToolInternal(context.Background(), doRequest(json.RawMessage("1"), spelling, args, nil), opts)
				if !responseIsError(resp) || !strings.Contains(doResponseText(resp), want) {
					t.Fatalf("%s %+v: %s", spelling, opts, doResponseText(resp))
				}
			}
			raw := callToolOnce(t, s, 1, "call", map[string]any{"tool": spelling, "arguments": args})
			if !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), want) {
				t.Fatalf("%s: %s", spelling, raw)
			}
		}
		// A preceding mutation must never happen when the static check refuses.
		code := `ws.agenda.set({key:"never",value:{ran:true}}); ws.` + canonical + `({cmd:"never",exe:"never",exec_id:"never",text:"never"});`
		resp := runDo(t, s, key, code)
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "mcp__ws__exec_") {
			t.Fatalf("%s: %s", canonical, doResponseText(resp))
		}
	}
	if got := doResponseText(runDo(t, s, key, `ws.call({tool:"exec.shell",arguments:{cmd:"never"}});`)); !strings.Contains(got, "recursive") {
		t.Fatal(got)
	}
	if raw := callToolOnce(t, s, 1, "agenda.list", map[string]any{"session_key": key}); strings.Contains(toolText(t, raw), "never") {
		t.Fatalf("static refusal ran preceding mutation: %s", raw)
	}
	// Discovery is intentionally usable without arguments under native auto.
	assertCallSchema(t, s, "runtime.read")
	if raw := callToolOnce(t, s, 1, "call", map[string]any{}); toolIsError(t, raw) {
		t.Fatal(raw)
	}
	// Ordinary non-exec operations still execute through either envelope.
	if raw := callToolOnce(t, s, 1, "call", map[string]any{"tool": "runtime.read", "arguments": map[string]any{}}); toolIsError(t, raw) {
		t.Fatal(raw)
	}
	if resp := runDo(t, s, key, `return ws.runtime.read();`); responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	for _, name := range []string{"exec.list", "exec.tail", "exec.stop"} {
		if refusal := s.nativeAutoIndirectRefusal(name); refusal != "" {
			t.Fatal(refusal)
		}
		resp := s.callToolInternal(context.Background(), doRequest(json.RawMessage("1"), name, map[string]any{}, nil), dispatchOptions{doInner: true})
		if strings.Contains(doResponseText(resp), "native auto classification") {
			t.Fatal(doResponseText(resp))
		}
	}
}
func TestNativeAutoExecModelApprovalTracksTrustedLiveStrategy(t *testing.T) {
	setupMailboxTestEnv(t)
	strategy := "native_auto"
	level := wsfs.AuthorityWorkdirWrite
	calls := 0
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), ApprovalStrategy: func() string { return strategy }})
	defer s.Close()
	s.fileWrites = &wsfs.FileWriteSession{LiveAuthority: true, CurrentAuthority: func() wsfs.Authority { return level }}
	s.recordExecLaunch = func(_ context.Context, call execjob.ModelLaunch) (bool, error) {
		if call.Approval != nil {
			calls++
		}
		return true, nil
	}
	for _, tool := range []string{"exec.shell", "exec.run", "exec.locked", "exec.write"} {
		req := execjob.HostedLaunch{Tool: tool}
		if err := s.bindExecLaunch(context.Background(), &req, map[string]any{"session_key": "forged"}, map[string]any{mcpframe.ToolCallIDMeta: "call"}); err != nil {
			t.Fatal(err)
		}
		calls = 0
		strategy = "native_auto"
		if ok, err := req.ModelAuthority(); err != nil || !ok {
			t.Fatalf("%s: %v %v", tool, ok, err)
		}
		if _, err := req.ApproveModel(context.Background(), execjob.HostedCall{}, false); err != nil || calls != 0 {
			t.Fatalf("%s prompted: %d %v", tool, calls, err)
		}
		strategy = "manual"
		if ok, err := req.ModelAuthority(); err != nil || ok {
			t.Fatalf("manual %s: %v %v", tool, ok, err)
		}
		if _, err := req.ApproveModel(context.Background(), execjob.HostedCall{}, false); err != nil || calls != 1 {
			t.Fatalf("manual %s: %d %v", tool, calls, err)
		}
		strategy = "native_auto"
		level = wsfs.AuthorityReadOnly
		if ok, err := req.ModelAuthority(); err == nil || ok {
			t.Fatalf("read-only %s: %v %v", tool, ok, err)
		}
		level = wsfs.AuthorityWorkdirWrite
	}
}

func TestNativeAutoExecReadersAndStopThroughEnvelopes(t *testing.T) {
	fx := newHostedExecFixture(t, time.Second)
	defer fx.s.Close()
	fx.s.execCutover = wsagent.BackendClaude
	fx.s.descriptor = connectionDescriptor{callFallback: true}
	fx.s.descriptorResolved = true
	fx.s.approvalStrategy = func() string { return "native_auto" }
	prompts := 0
	fx.s.fileWrites = &wsfs.FileWriteSession{Root: fx.root, Authority: wsfs.AuthorityWorkdirWrite, LiveAuthority: true}
	fx.s.recordExecLaunch = func(_ context.Context, call execjob.ModelLaunch) (bool, error) {
		if call.Approval != nil {
			prompts++
		}
		return false, nil
	}
	call := func(name string, args map[string]any) (string, bool) {
		args["session_key"] = fx.key
		resp := fx.s.callTool(context.Background(), doRequest(json.RawMessage("1"), name, args, map[string]any{mcpframe.ToolCallIDMeta: "native-call"}))
		return doResponseText(resp), responseIsError(resp)
	}
	// Real direct launches and stdin writes retain ordinary hosted admission,
	// while native auto omits the static model prompt.
	text, isErr := call("exec.run", map[string]any{"exe": "cat", "async": true, "stdin_open": true})
	if isErr {
		t.Fatal(text)
	}
	id := lineValue(t, execIDLine, text)
	if text, isErr := call("exec.write", map[string]any{"exec_id": id, "data": "native\n", "eof": true}); isErr {
		t.Fatal(text)
	}
	if text, isErr := call("exec.shell", map[string]any{"cmd": "echo native"}); isErr {
		t.Fatal(text)
	}
	for _, name := range []string{"exec.list", "exec.tail", "exec.stop"} {
		args := map[string]any{"session_key": fx.key}
		if name != "exec.list" {
			args["exec_id"] = id
		}
		raw := callToolOnce(t, fx.s, 1, "call", map[string]any{"tool": name, "arguments": args})
		if toolIsError(t, raw) {
			t.Fatalf("call %s: %s", name, raw)
		}
		code := `return ws.` + name + `({exec_id:"` + id + `"});`
		if name == "exec.list" {
			code = `return ws.exec.list();`
		}
		if resp := runDo(t, fx.s, fx.key, code); responseIsError(resp) {
			t.Fatalf("do %s: %s", name, doResponseText(resp))
		}
	}
	if prompts != 0 {
		t.Fatalf("native auto asked %d static model approvals", prompts)
	}
}
