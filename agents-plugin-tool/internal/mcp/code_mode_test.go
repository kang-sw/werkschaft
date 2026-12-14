package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestCodeModeDefaultAndLatch(t *testing.T) {
	t.Parallel()
	s, _ := newParallelDoTestServer(t)
	if !s.codeModeEnabled() {
		t.Fatal("default must be on")
	}
	resolver := s.sessionResolver("", builtinConfigDefaults())
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "off", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if !s.codeModeEnabled() {
		t.Fatal("live connection changed after disk edit")
	}
	optedOut := newCallTestServerWithEnv(s.root, s.environ())
	defer optedOut.Close()
	if optedOut.codeModeEnabled() {
		t.Fatal("explicit off must opt out")
	}
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if optedOut.codeModeEnabled() {
		t.Fatal("opt-out latch changed")
	}
	fresh := newCallTestServerWithEnv(s.root, s.environ())
	defer fresh.Close()
	if !fresh.codeModeEnabled() {
		t.Fatal("new connection did not pick up change")
	}
	resp := fresh.handle(context.Background(), request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/list"})
	if resp.Error != nil {
		t.Fatal(resp.Error)
	}
	listed := resp.Result.(map[string]any)["tools"].([]map[string]any)
	seen := map[string]bool{}
	for _, tool := range listed {
		name := tool["name"].(string)
		seen[name] = true
		if !fresh.isCodeModeTier0Tool(name) {
			t.Errorf("unexpected Tier 0 tool %s", name)
		}
		raw, err := json.Marshal(tool["inputSchema"])
		if err != nil || len(raw) > 1450 {
			t.Errorf("schema %s: %d bytes, %v", name, len(raw), err)
		}
	}
	if !seen["do"] || !seen["doc"] || seen["call"] {
		t.Fatalf("Tier 0 inventory: %v", seen)
	}
}

func TestCodeModeTier0ExcludesIndirectTools(t *testing.T) {
	t.Parallel()
	s, _ := newParallelDoTestServer(t)
	for _, name := range []string{"call", "conv.sessions", "daemon.tabs", "ext.chat.list", "web.fetch", "config.get", "workflow_manual"} {
		if s.isCodeModeTier0Tool(name) {
			t.Errorf("%s must stay indirect", name)
		}
	}
	for _, name := range []string{"do", "doc", "whiteboard.update"} {
		if !s.isCodeModeTier0Tool(name) {
			t.Errorf("%s must be direct", name)
		}
	}
}

func TestCodeModeHostedDiscoveryAndCall(t *testing.T) {
	for _, backend := range []string{wsagent.BackendAgy, wsagent.BackendClaude} {
		for _, on := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%v", backend, on), func(t *testing.T) {
				s, f := hostedBackendConnection(t, backend, descriptorRegistrations())
				{
					r := s.sessionResolver(f.hosted, builtinConfigDefaults())
					if err := r.Set(wsconfig.ItemMCPCodeMode+".all", map[bool]string{true: "on", false: "off"}[on], wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
						t.Fatal(err)
					}
				}
				names := codeModeListedNames(t, s)
				if on {
					if !names["do"] || !names["doc"] || names["call"] || names["workflow_manual"] {
						t.Fatal(names)
					}
					if backend == wsagent.BackendAgy {
						var wire struct {
							Result struct{ Tools []map[string]any }
						}
						if err := json.Unmarshal([]byte(callToolsList(t, s)), &wire); err != nil {
							t.Fatal(err)
						}
						for _, tool := range wire.Result.Tools {
							meta, _ := tool["_meta"].(map[string]any)
							if meta["antigravity/alwaysLoad"] != true {
								t.Fatalf("missing alwaysLoad: %v", tool)
							}
						}
					}
				} else if backend == wsagent.BackendAgy {
					if !names["call"] || !names["doc"] || !names["workflow_manual"] || names["do"] {
						t.Fatal(names)
					}
				} else if !names["do"] || !names["workflow_manual"] {
					t.Fatal(names)
				}
				// Call fallback dispatch remains available even when discovery hides it.
				if backend == wsagent.BackendAgy {
					raw := callToolOnce(t, s, 3, "call", map[string]any{"tool": "do", "arguments": map[string]any{"code": "return 7;"}})
					if callResponseIsError(t, raw) {
						t.Fatal(raw)
					}
				}
			})
		}
	}
}

func TestCodeModeConfigHarnessScopes(t *testing.T) {
	t.Parallel()
	for _, h := range []string{"claude", "codex", "pi-rpc", "agy", "werk", "*"} {
		for _, scope := range []string{"global", "repo", "project", "session"} {
			t.Run(h+"/"+scope, func(t *testing.T) {
				f := newParallelWhiteboardFixture(t)
				raw := f.call(t, "config.tune", map[string]any{"key": "mcp.code_mode", "value": "on", "harness": h, "scope": scope})
				if isToolError(raw) {
					t.Fatal(raw)
				}
				raw = f.call(t, "config.get", map[string]any{"key": "mcp.code_mode." + strings.ReplaceAll(h, "*", "all")})
				if isToolError(raw) || !strings.Contains(toolText(t, raw), "on") {
					t.Fatal(raw)
				}
				raw = f.call(t, "config.list", map[string]any{"format": "json"})
				if isToolError(raw) || !strings.Contains(toolText(t, raw), "mcp.code_mode") {
					t.Fatal(raw)
				}
			})
		}
	}
}

// codeModeAgentConnection starts after bootstrap and configuration: the
// response piggyback now latches the bootstrap connection's default-off mode.
func codeModeAgentConnection(t *testing.T, f piFixture) *Server {
	t.Helper()
	resolver := f.server.sessionResolver(f.key, builtinConfigDefaults())
	if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	s := NewServerWithOptions(ServerOptions{Root: f.root, Version: "test", Agents: f.server.agents, Harness: "claude"})
	t.Cleanup(s.Close)
	return s
}

func TestCodeModeOptInToolsRemainIndirect(t *testing.T) {
	f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
	s := codeModeAgentConnection(t, f)
	s.conversation = "lead"
	s.recordReader = newTestRecordReader(wsagent.Record{ReplyID: "lead", Lead: true, DashboardControlAccess: true})
	s.dashboardControlEffective = true
	s.daemonControl = newFakeGuideHost()
	s.convHistoryListed = true
	s.conv = &fakeConvHost{access: map[string]bool{"lead": true}}
	names := codeModeListedNames(t, s)
	for _, name := range []string{daemonTabsTool, convSessionsTool} {
		if names[name] {
			t.Fatalf("indirect tool listed: %s", name)
		}
		assertDocVisibility(t, s, f.key, name, true)
		code := "return ws." + name + "({});"
		if resp := runDo(t, s, f.key, code); responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
	}
}

func codeModeListedNames(t *testing.T, s *Server) map[string]bool {
	t.Helper()
	var wire struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal([]byte(callToolsList(t, s)), &wire); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, tool := range wire.Result.Tools {
		out[tool.Name] = true
	}
	return out
}

func TestCodeModeCutoverSchemas(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
			s := codeModeAgentConnection(t, f)
			if enabled {
				hosted := &execjob.Hosted{}
				s.conversation = "lead"
				s.execCutover = wsagent.BackendWerk
				s.exec = func() *execjob.Hosted { return hosted }
				s.fileWrites = &FileWriteSession{Root: f.root, Authority: wsfs.AuthorityFull, Record: func(context.Context, FileWriteCall) error { return nil }}
			}
			names := codeModeListedNames(t, s)
			for _, name := range append(append([]string{}, cutoverExecTools...), append(fsReadToolNames, "fs.edit", "fs.write")...) {
				if names[name] != (enabled && s.toolSchemaVisible(name)) {
					t.Errorf("%s listed=%v want %v", name, names[name], enabled)
				}
			}
			if names["web.fetch"] {
				t.Fatal("web.fetch must stay Tier 2")
			}
			if enabled && !s.cutoverListed("web.fetch") {
				t.Fatal("fixture must expose web.fetch before Tier 0 filter")
			}
			var wire struct {
				Result struct{ Tools []map[string]any }
			}
			if err := json.Unmarshal([]byte(callToolsList(t, s)), &wire); err != nil {
				t.Fatal(err)
			}
			for _, tool := range wire.Result.Tools {
				raw, err := json.Marshal(tool["inputSchema"])
				// Optional structured reads and paged search carry documented
				// parameters beyond the original compact read schemas.
				budget := 1450
				switch tool["name"] {
				case "fs.read":
					budget = 1800
				case "fs.grep":
					// Includes additive scan-stop telemetry and partial-search guidance.
					budget = 2800
				case "fs.glob":
					budget = 1600
				}
				if err != nil || len(raw) > budget {
					t.Errorf("schema %s: %d bytes, %v", tool["name"], len(raw), err)
				}
			}
		})
	}
}

func TestCodeModeCompanionBypass(t *testing.T) {
	for _, role := range []string{CompanionRoleBody, CompanionRoleRigStudio, CompanionRoleWork} {
		t.Run(role, func(t *testing.T) {
			s, _ := doTestServer(t)
			companion := mintCompanionTestKey(t, s, s.root, role)
			bound := hostedStudioServer(t, s.root, companion, wsagent.BackendAgy, &fakeStudioHost{})
			before := codeModeListedNames(t, bound)
			r := bound.sessionResolver(companion, builtinConfigDefaults())
			if err := r.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			// A fresh connection observes the changed start-time setting.
			fresh := hostedStudioServer(t, s.root, companion, wsagent.BackendAgy, &fakeStudioHost{})
			if !fresh.codeModeEnabled() {
				t.Fatal("code mode not enabled")
			}
			bypass := role == CompanionRoleBody
			if fresh.codeModeBypassConnection() != bypass {
				t.Fatal("wrong bypass role")
			}
			after := codeModeListedNames(t, fresh)
			if bypass && !reflect.DeepEqual(before, after) {
				t.Fatalf("bypass changed inventory: %v -> %v", before, after)
			}
			if !bypass && (!after["do"] || !after["doc"] || after["call"]) {
				t.Fatal(after)
			}
		})
	}
}

func TestCodeModeRoleWhiteboard(t *testing.T) {
	for _, role := range []string{"lead", "worker", "sublead", "read-only"} {
		t.Run(role, func(t *testing.T) {
			f := newWhiteboardFixture(t)
			s, key := f.s, f.key
			switch role {
			case "worker":
				var err error
				key, err = s.sessions.mint(s.root, roleDelegate, key)
				if err != nil {
					t.Fatal(err)
				}
			case "sublead":
				seedLeadBoard(t, s, key, subleadSeed)
				key = mintSublead(t, s, s.root, key, "ticket-runner")
			}
			bound := hostedStudioServer(t, s.root, key, "claude", nil)
			if role == "read-only" {
				bound.fileWrites = &FileWriteSession{CurrentAuthority: func() wsfs.Authority { return wsfs.AuthorityReadOnly }}
				s.fileWrites = &FileWriteSession{CurrentAuthority: func() wsfs.Authority { return wsfs.AuthorityReadOnly }}
			}
			r := bound.sessionResolver(key, builtinConfigDefaults())
			if err := r.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			names := codeModeListedNames(t, bound)
			want := role == "lead" || role == "sublead"
			if names["whiteboard.update"] != want {
				t.Fatalf("whiteboard listed=%v want %v: %v", names["whiteboard.update"], want, names)
			}
			entry, found := bound.lookupSession(key)
			catalog, _, _ := bound.codeModeCatalog(key, entry, found)
			aliasVisible := strings.Contains(catalog, "function whiteboard_update(")
			if aliasVisible != want {
				t.Fatalf("whiteboard_update catalog visibility=%v want %v", aliasVisible, want)
			}
			if role == "lead" {
				f.update(t, `<wb:topic name="authority-check"><wb:body>before alias</wb:body></wb:topic>`)
				// The catalog is connection-scoped, while execution must still
				// use the board-owner daemon that serves the direct tool.
				resp := runDo(t, s, key, `return ws.whiteboard_update({commands:'<wb:topic name="code-mode"><wb:add class="technical"><wb:title>catalog alias</wb:title></wb:add></wb:topic>'});`)
				if responseIsError(resp) {
					t.Fatalf("whiteboard_update ws/do call failed: %s", doResponseText(resp))
				}
				updated := f.call(t, "whiteboard.query", map[string]any{"payload": map[string]any{"topic": "code-mode", "body": true}})
				if isToolError(updated) || !strings.Contains(toolText(t, updated), "catalog alias") {
					t.Fatalf("lead alias did not mutate its board: %s", updated)
				}
			} else if !want {
				f.update(t, `<wb:topic name="authority-check"><wb:body>before alias</wb:body></wb:topic>`)
				before := f.call(t, "whiteboard.query", map[string]any{"payload": map[string]any{"topic": "authority-check", "body": true}})
				resp := runDo(t, s, key, `return ws.whiteboard_update({commands:'<wb:topic name="authority-check"><wb:add class="technical"><wb:title>should fail</wb:title></wb:add></wb:topic>'});`)
				if !responseIsError(resp) {
					t.Fatal("non-lead whiteboard_update ws/do call unexpectedly succeeded")
				}
				message := doResponseText(resp)
				if role == "read-only" {
					if !strings.Contains(message, "read-only ws/do calls") {
						t.Fatalf("read-only refusal lost authority context: %s", message)
					}
				} else if !strings.Contains(message, "spawned session") {
					t.Fatalf("worker refusal lost role context: %s", message)
				}
				after := f.call(t, "whiteboard.query", map[string]any{"payload": map[string]any{"topic": "authority-check", "body": true}})
				if isToolError(before) || isToolError(after) || toolText(t, before) != toolText(t, after) {
					t.Fatalf("rejected alias changed the board: before=%s after=%s", before, after)
				}
			}
		})
	}
}

func TestCodeModeHarnessArrivesAfterInitialize(t *testing.T) {
	t.Parallel()
	s, _ := newParallelDoTestServer(t)
	s.sessionHarness = ""
	r := s.sessionResolver("", builtinConfigDefaults())
	if err := r.Set(wsconfig.ItemMCPCodeMode+".all", "off", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(wsconfig.ItemMCPCodeMode+".claude", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if s.codeModeEnabled() {
		t.Fatal("unidentified harness must not read claude bucket")
	}
	// initialize supplies sessionHarness on the live connection.
	s.sessionHarness = "claude"
	if !s.codeModeEnabled() {
		t.Fatal("late harness did not resolve its bucket")
	}
	if err := r.Set(wsconfig.ItemMCPCodeMode+".claude", "off", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if !s.codeModeEnabledForKey("") {
		t.Fatal("cached own-key render changed")
	}
}

func TestCodeModeStandaloneRepoScopeAndForeignKey(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	s.sessionHarness = "claude"
	opts := s.configOptions()
	opts.RepoRoot = s.root
	r := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	if err := r.Set(wsconfig.ItemMCPCodeMode+".claude", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeRepo}); err != nil {
		t.Fatal(err)
	}
	if !s.codeModeEnabled() {
		t.Fatal("standalone repo setting ignored")
	}
	foreign, err := s.sessions.mint(s.root, roleDelegate, key)
	if err != nil {
		t.Fatal(err)
	}
	sr := s.sessionResolver(foreign, builtinConfigDefaults())
	if err := sr.Set(wsconfig.ItemMCPCodeMode+".claude", "off", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: foreign}); err != nil {
		t.Fatal(err)
	}
	if s.codeModeEnabledForKey(foreign) {
		t.Fatal("foreign render ignored session override")
	}
	if !s.codeModeEnabled() {
		t.Fatal("foreign render changed connection latch")
	}
}

func TestCodeModeReadErrorsFailClosedAndDoNotInvalidateLatch(t *testing.T) {
	t.Parallel()
	s, _ := newParallelDoTestServer(t)
	s.sessionHarness = "claude"
	r := s.sessionResolver("", builtinConfigDefaults())
	if err := r.Set(wsconfig.ItemMCPCodeMode+".all", "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if !s.codeModeEnabled() {
		t.Fatal("setting not resolved")
	}
	path, err := wsconfig.GlobalPath(s.configOptions())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
	// A reread would now fail closed. The live connection must use only its latch.
	for i := 0; i < 10; i++ {
		if !s.codeModeEnabled() {
			t.Fatal("live connection reread corrupt config")
		}
	}
	fresh := newCallTestServerWithEnv(s.root, s.environ())
	defer fresh.Close()
	if fresh.codeModeEnabled() {
		t.Fatal("new connection must fail closed")
	}
}

func TestCodeModeWorkerConnectionSessionAndRepoScopes(t *testing.T) {
	for _, harness := range []string{"agy", "claude", "codex", "werk"} {
		for _, scope := range []wsconfig.Scope{wsconfig.ScopeSession, wsconfig.ScopeRepo} {
			for _, mint := range []string{"child", "playbook"} {
				t.Run(fmt.Sprintf("%s/%s/%s", harness, scope, mint), func(t *testing.T) {
					base, parent := doTestServer(t)
					t.Setenv(envHostedSession, "")
					t.Setenv(envHostedSessionKey, "")
					t.Setenv(wsagent.EnvPiToken, "")
					t.Setenv(wsagent.EnvPiEndpoint, "")
					t.Setenv(wsagent.EnvPermissionLevel, "full")
					// Agent-free catalogs have identical prompt and live surfaces.
					t.Setenv(envAllowedTools, "do,doc,git.status,git.diff,agenda.set,playbook.render,todo.list")
					r := base.sessionResolver(parent, builtinConfigDefaults())
					item := wsconfig.ItemMCPCodeMode + "." + harness
					if err := r.Set(item, "on", wsconfig.SetOptions{ExplicitScope: scope, SessionKey: parent}); err != nil {
						t.Fatal(err)
					}
					keys := NewAgentKeyStore()
					var key string
					var err error
					if mint == "child" {
						key, err = keys.MintChild(base.root, parent)
					} else {
						key, _, err = keys.MintPlaybookChild(base.root, parent, "implementer")
					}
					if err != nil {
						t.Fatal(err)
					}
					t.Setenv(wsagent.EnvAgentSessionKey, key)
					reg := wsagent.BackendRegistration{ManualHarness: harness}
					if harness == "agy" {
						reg.ToolNameScheme = wsagent.ToolNameSchemeSanitize
						reg.ToolsAlwaysLoad = true
					}
					records := newTestRecordReader(wsagent.Record{
						ReplyID: wsmailbox.ReplyID(key), WSKey: key, Root: base.root,
						CreatedAt: time.Now().UTC().Format(time.RFC3339), Backend: harness,
						Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(parent)},
					})
					live := NewServerWithOptions(ServerOptions{
						Root: base.root, Env: os.Environ(), RecordReader: records,
						AgentBackends: wsagent.NewRunner(wsagent.Options{Backends: map[string]wsagent.BackendRegistration{harness: reg}}),
					})
					defer live.Close()
					if !live.codeModeEnabled() || live.hostedSessionKey() != "" {
						t.Fatal("worker must resolve code mode without hosted lead identity")
					}
					if _, ok := live.hostedSessionEntry(); ok {
						t.Fatal("worker gained hosted lead authority")
					}
					d := live.connectionDescriptor()
					if d.playbookCommands || d.callFallback {
						t.Fatal("worker gained hosted lead discovery")
					}
					var wire struct {
						Result struct{ Tools []map[string]any }
					}
					if err := json.Unmarshal([]byte(callToolsList(t, live)), &wire); err != nil {
						t.Fatal(err)
					}
					seen := map[string]bool{}
					for _, tool := range wire.Result.Tools {
						name := d.aliases.canonical(tool["name"].(string))
						seen[name] = true
						if !live.isCodeModeTier0Tool(name) {
							t.Fatalf("leaked non-Tier-0 tool: %s", name)
						}
						meta, _ := tool["_meta"].(map[string]any)
						if (meta["antigravity/alwaysLoad"] == true) != (harness == "agy") {
							t.Fatalf("wrong alwaysLoad metadata: %v", tool)
						}
					}
					if !seen["do"] || !seen["doc"] || len(seen) != 2 {
						t.Fatal(seen)
					}
					render := HostedRender{Harness: harness, ToolNameScheme: reg.ToolNameScheme}
					t.Cleanup(func() { drainMCPBackground(t) })
					block, err := RenderWorkerToolCatalog(os.Environ(), base.root, render, key)
					if err != nil {
						t.Fatal(err)
					}
					entry, found := live.lookupSession(key)
					live.prepareCodeModeAuthority(key, entry)
					got, hash, surface := live.codeModeCatalog(key, entry, found)
					if got != block || len(hash) != 12 || len(surface) != 12 {
						t.Fatalf("prompt/live catalog mismatch:\n%s\n%s", block, got)
					}
					t.Cleanup(func() { drainMCPBackground(t) })
					rendered, release, err := hostedRenderServer(os.Environ(), base.root, render, key)
					if err != nil {
						t.Fatal(err)
					}
					defer release()
					rendered.prepareCodeModeAuthority(key, entry)
					_, _, renderedSurface := rendered.codeModeCatalog(key, entry, found)
					if renderedSurface != surface {
						t.Fatalf("prompt/live surface mismatch: %s != %s", renderedSurface, surface)
					}
					live.setLastSurfaceHash(key, "stale")
					resp := live.applyCodeModeSurfacePiggyback(toolTextResponse(nil, "ok", nil), "git.status", "", entry, found, false)
					if !strings.Contains(catalogResponseText(t, resp), "tool surface stale -> "+surface) || live.lastSurfaceHash[key] != surface || live.lastSurfaceHash[""] != "" {
						t.Fatal("surface refresh did not use worker connection key")
					}
					// Rendering our own key shares the connection's start-time latch.
					if err := r.Set(item, "off", wsconfig.SetOptions{ExplicitScope: scope, SessionKey: parent}); err != nil {
						t.Fatal(err)
					}
					if !live.codeModeEnabledForKey(key) {
						t.Fatal("worker own-key render reread configuration")
					}
				})
			}
		}
	}
}

// Explicit opt-outs keep the same scope and harness resolution on upgrade.
func TestCodeModeOffAcrossScopesAndHarnesses(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{"claude", "codex", "pi", "pi-rpc", "agy", "werk"} {
		for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeRepo, wsconfig.ScopeProject, wsconfig.ScopeSession} {
			t.Run(harness+"/"+string(scope), func(t *testing.T) {
				s, key := newParallelDoTestServer(t)
				s.sessionHarness = harness
				if !s.resolveCodeMode(key) {
					t.Fatal("builtin must be on")
				}
				r := s.sessionResolver(key, builtinConfigDefaults())
				if err := r.Set(wsconfig.ItemMCPCodeMode+"."+harness, "off", wsconfig.SetOptions{ExplicitScope: scope, SessionKey: key}); err != nil {
					t.Fatal(err)
				}
				if s.resolveCodeMode(key) {
					t.Fatal("explicit off ignored")
				}
			})
		}
	}
}
