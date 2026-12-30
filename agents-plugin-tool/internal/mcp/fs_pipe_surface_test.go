package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func setFSPipeSurfaceEnabled(t *testing.T, s *Server, key, value string) {
	t.Helper()
	if err := (sessionConfigAdapter{s: s.sessions}).SetOverride(key, wsconfig.ItemFSPipeEnabled, value); err != nil {
		t.Fatal(err)
	}
}

func fsPipeSurfaceDescriptor(t *testing.T, s *Server, backend string) {
	t.Helper()
	reg := descriptorRegistrations()[backend]
	aliases, err := buildToolAliasTable(reg.ToolNameScheme, canonicalToolNames())
	if err != nil {
		t.Fatal(err)
	}
	s.descriptor = connectionDescriptor{aliases: aliases, manualHarness: backend, callFallback: reg.CallFallback, directTools: reg.DirectTools}
	s.descriptorResolved = true
}

func fsPipeSurfaceCall(t *testing.T, s *Server, name string, args map[string]any) response {
	t.Helper()
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), name, args, nil))
}

func TestFSPipeSurfaceLiveMatrix(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendAgy, wsagent.BackendPiRPC, wsagent.BackendWerk} {
		for _, codeMode := range []bool{false, true} {
			for _, authority := range []wsfs.Authority{wsfs.AuthorityReadOnly, wsfs.AuthorityWorkdirWrite, wsfs.AuthorityFull} {
				t.Run(fmt.Sprintf("%s/code=%v/%s", backend, codeMode, authority), func(t *testing.T) {
					f := newFSPipeAdapterFixture(t)
					f.setAuthority(authority)
					f.s.env = newProcEnv(append(f.s.environ(), envAllowedTools+"=do,doc,fs.pipe"))
					fsPipeSurfaceDescriptor(t, f.s, backend)
					if codeMode {
						enableCatalogMode(t, f.s, f.key)
					} else {
						ordinaryToolInventory(t, f.s)
					}
					entry, found := f.s.lookupSession(f.key)
					alias := f.s.connectionDescriptor().aliases.advertised(wsagent.FSPipeTool)
					var offList, offCatalog, offHash, offSurface string
					for _, enabled := range []bool{false, true, false, true, false} {
						setFSPipeSurfaceEnabled(t, f.s, f.key, fmt.Sprint(enabled))
						names := codeModeListedNames(t, f.s)
						if names[alias] != enabled {
							t.Fatalf("listed=%v enabled=%v", names, enabled)
						}
						ck, sk := f.s.codeModeCapabilityKeys(f.key, entry, found)
						inner := discoveryToolNames(f.s.codeModeVisibleTools(f.key, entry, found, ck, sk))
						if inner[alias] != enabled || ck.FSPipe != enabled || sk.FSPipe != enabled {
							t.Fatalf("inner=%v keys=%v/%v enabled=%v", inner, ck.FSPipe, sk.FSPipe, enabled)
						}
						catalog, hash, surface := f.s.codeModeCatalog(f.key, entry, found)
						if strings.Contains(catalog, "function fs_pipe(") != enabled {
							t.Fatalf("pipeline declaration enabled=%v: %s", enabled, catalog)
						}
						if !enabled {
							list := catalogSnapshot(t, f.s.filteredTools())
							if offCatalog != "" && (catalog != offCatalog || hash != offHash || surface != offSurface || list != offList) {
								t.Fatal("off-mode bytes or hashes changed after toggling")
							}
							offList, offCatalog, offHash, offSurface = list, catalog, hash, surface
							if strings.Contains(ck.AliasKey, "fs.pipe") || strings.Contains(stableCodeModeKey(ck), `"FSPipe"`) || strings.Contains(stableCodeModeKey(sk), `"FSPipe"`) {
								t.Fatal("disabled capability leaked into serialized keys")
							}
						}
						assertDocVisibility(t, f.s, f.key, "fs.pipe", enabled)
						for _, spelling := range []string{"fs_pipe", "fs.pipe"} {
							resp := f.do(t, f.key, `return ws.`+spelling+`({script:"printf surface"});`)
							if responseIsError(resp) == enabled {
								t.Fatalf("inner %s enabled=%v: %s", spelling, enabled, doResponseText(resp))
							}
							if enabled {
								value, ok := doValue(t, resp).(map[string]any)
								if !ok || value["stdout"] != "surface" || value["exit_code"] != float64(0) {
									t.Fatalf("inner result=%v", value)
								}
							}
						}
						resp := fsPipeSurfaceCall(t, f.s, alias, map[string]any{"script": "printf surface"})
						if responseIsError(resp) == enabled {
							t.Fatalf("direct enabled=%v: %s", enabled, doResponseText(resp))
						}
						if enabled {
							value := fsPipeAdapterValue(t, resp)
							if value.Stdout != "surface" || value.ExitCode != 0 {
								t.Fatalf("direct result=%+v", value)
							}
						}
					}
				})
			}
		}
	}
}

func TestFSPipeSurfaceLaunchCeiling(t *testing.T) {
	cases := []struct {
		name    string
		allowed string
	}{
		{name: "narrow", allowed: "do,doc"},
		{name: "off_launch", allowed: strings.Join(wsagent.AgentWSTools, ",")},
		{name: "enabled_launch", allowed: "do,doc,fs.pipe"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFSPipeAdapterFixture(t)
			f.s.env = newProcEnv(append(f.s.environ(), envAllowedTools+"="+tc.allowed))
			want := strings.Contains(tc.allowed, "fs.pipe")
			for _, enabled := range []bool{true, false, true} {
				setFSPipeSurfaceEnabled(t, f.s, f.key, fmt.Sprint(enabled))
				names := codeModeListedNames(t, f.s)
				alias := f.s.connectionDescriptor().aliases.advertised("fs.pipe")
				if names[alias] != (want && enabled) {
					t.Fatalf("launch ceiling widened: %v", names)
				}
				for _, resp := range []response{
					f.call(t, "fs.pipe", map[string]any{"script": "true"}),
					f.do(t, f.key, `return ws.fs_pipe({script:"true"});`),
				} {
					if responseIsError(resp) == (want && enabled) {
						t.Fatalf("launch=%q enabled=%v: %s", tc.name, enabled, doResponseText(resp))
					}
				}
			}
		})
	}
}

func TestFSPipeSurfacePrepareBaselineAndLatch(t *testing.T) {
	for _, role := range []string{"Lead", "Worker", "ReadOnlyWorker"} {
		for _, enabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%v", role, enabled), func(t *testing.T) {
				s, key, _ := matrixRole(t, role, wsflowmode.ModeWSFlow, PrepareModeEnforce, false)
				setFSPipeSurfaceEnabled(t, s, key, fmt.Sprint(enabled))
				entry, found := s.lookupSession(key)
				projection, enforce := s.prepareListingFor(key, entry, found)
				if !enforce || projection.directNames["fs.pipe"] != enabled {
					t.Fatalf("baseline=%v enforce=%v", projection.directNames, enforce)
				}
				catalog, hash, surface := s.codeModeCatalog(key, entry, found)
				if strings.Contains(catalog, "function fs_pipe(") != enabled {
					t.Fatal("baseline declaration missing or leaked")
				}
				for _, live := range []bool{true, false, true} {
					setFSPipeSurfaceEnabled(t, s, key, fmt.Sprint(live))
					current, h, surf := s.codeModeCatalog(key, entry, found)
					if current != catalog || h != hash || surf != surface {
						t.Fatal("enforce display latch changed")
					}
					if codeModeListedNames(t, s)[s.connectionDescriptor().aliases.advertised("fs.pipe")] != enabled {
						t.Fatal("direct display latch changed")
					}
					for _, resp := range []response{
						fsPipeSurfaceCall(t, s, "fs.pipe", map[string]any{"script": "true", "session_key": key}),
						runDo(t, s, key, `return ws.fs_pipe({script:"true"});`),
					} {
						if responseIsError(resp) == live {
							t.Fatalf("live=%v: %s", live, doResponseText(resp))
						}
					}
				}
			})
		}
	}
}

func TestFSPipeSurfaceConfigFailure(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeEnforce} {
		t.Run(mode, func(t *testing.T) {
			f := newFSPipeAdapterFixture(t)
			setPrepareMode(t, f.s, f.key, mode, wsconfig.ScopeSession)
			if _, err := f.s.sessions.updatePrepareLedger(f.key, func(l *PrepareLedger) error {
				l.EnforceConfirmed = true
				l.UnlockedTools = []string{"doc"}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			setFSPipeSurfaceEnabled(t, f.s, f.key, "TRUE")
			if f.s.fsPipeListed() {
				t.Fatal("config error listed the tool")
			}
			assertDocVisibility(t, f.s, f.key, "fs.pipe", false)
			direct := f.call(t, "fs.pipe", map[string]any{"script": "true"})
			if !responseIsError(direct) {
				t.Fatal("config failure admitted direct execution")
			}
			assertFSReadConfinementIssue(t, direct, "enforce", f.root, "", "config_error")
			inner := f.do(t, f.key, `ws.fs_pipe({script:"true"}); return 42;`)
			if !responseIsError(inner) || !strings.Contains(doResponseText(inner), "configuration") {
				t.Fatalf("config failure was hidden: %s", doResponseText(inner))
			}
			assertFSReadConfinementIssue(t, inner, "enforce", f.root, "", "config_error")
			// Static refusal must precede line 1 and still aggregate its diagnostic.
			inner = f.do(t, f.key, `throw new Error("line-one-sentinel"); ws.fs.pipe({script:"true"});`)
			if strings.Contains(doResponseText(inner), "line-one-sentinel") {
				t.Fatalf("line 1 ran before preflight: %s", doResponseText(inner))
			}
			assertFSReadConfinementIssue(t, inner, "enforce", f.root, "", "config_error")
		})
	}
}

func TestFSPipeSurfaceStaticPathsAndSplitBase(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	for _, scheme := range []string{"", wsagent.ToolNameSchemeSanitize} {
		aliases, err := buildToolAliasTable(scheme, canonicalToolNames())
		if err != nil {
			t.Fatal(err)
		}
		for _, enabled := range []bool{false, true} {
			paths, underscore := doStaticPaths(connectionDescriptor{aliases: aliases}, enabled)
			for _, name := range []string{"fs.pipe", "fs_pipe"} {
				if slices.Contains(paths, name) != enabled {
					t.Fatalf("%s enabled=%v paths=%v", name, enabled, paths)
				}
				if enabled && doPathCanonical(aliases, underscore, name) != "fs.pipe" {
					t.Fatal("alias did not resolve")
				}
			}
		}
	}
	f.binding.Cwd = f.external
	for _, code := range []string{`return ws.fs_pipe({script:"true"});`, `return ws.fs_pipe({script:"true",cwd:"."});`} {
		resp := f.do(t, f.key, code)
		if resp.splitBaseRefusal == "" {
			t.Fatalf("literal split base not refused: %s", doResponseText(resp))
		}
	}
	args := catalogLiteral(map[string]any{"script": "cat sample.txt", "cwd": f.root})
	for _, code := range []string{`const args=` + args + `; return ws.fs_pipe(args);`, `const args=` + args + `; return ws.fs.pipe({...args});`} {
		resp := f.do(t, f.key, code)
		if responseIsError(resp) {
			t.Fatalf("dynamic absolute cwd refused: %s", doResponseText(resp))
		}
	}
	guard := doSplitBaseGuardArgs("fs.pipe", map[string]any{}, wsdo.ToolCallSite{ArgShape: wsdo.ArgDynamic})
	if _, ok := guard["cwd"].(doUnknown); !ok {
		t.Fatal("dynamic cwd omission did not defer to runtime")
	}
}

func TestFSPipeSurfaceSchemaAndFailures(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	schema := toolInputSchema("fs.pipe")
	props := catalogSchemaMap(schema["properties"])
	if len(props) != 4 || props["format"] != nil || !toolDeclaresSessionKey("fs.pipe") || slices.Contains(schemaStringList(schema["required"]), "session_key") {
		t.Fatalf("pipeline argument contract: %v", schema)
	}
	if !slices.Equal(schemaStringList(schema["required"]), []string{"script"}) {
		t.Fatal("required arguments changed")
	}
	for _, args := range []map[string]any{{}, {"script": false}, {"script": "true", "format": "json"}, {"script": "true", "timeout_ms": 1.5}} {
		resp := f.do(t, f.key, `throw new Error("line-one-sentinel"); ws.fs_pipe(`+catalogLiteral(args)+`);`)
		if !responseIsError(resp) || strings.Contains(doResponseText(resp), "line-one-sentinel") {
			t.Fatalf("schema preflight args=%v: %s", args, doResponseText(resp))
		}
	}
	// Numeric bounds retain the ordinary validator's handler-owned policy.
	// The adapter refuses them before execution on both transports.
	for _, resp := range []response{
		f.call(t, "fs.pipe", map[string]any{"script": "true", "timeout_ms": 0}),
		f.do(t, f.key, `return ws.fs_pipe({script:"true",timeout_ms:0});`),
	} {
		if !responseIsError(resp) {
			t.Fatal("invalid timeout admitted")
		}
	}

	for _, script := range []string{"echo forbidden > file", "echo forbidden >&7 | cat", "eval true"} {
		resp := f.call(t, "fs.pipe", map[string]any{"script": script})
		if !responseIsError(resp) {
			t.Fatalf("AST admitted %q", script)
		}
		resp = f.do(t, f.key, `return ws.fs_pipe({script:`+catalogLiteral(script)+`});`)
		if !responseIsError(resp) {
			t.Fatalf("inner AST admitted %q", script)
		}
	}
	direct := fsPipeAdapterValue(t, f.call(t, "fs.pipe", map[string]any{"script": "false"}))
	inner := doValue(t, f.do(t, f.key, `return ws.fs_pipe({script:"false"});`)).(map[string]any)
	if direct.ExitCode == 0 || inner["exit_code"] == float64(0) {
		t.Fatal("started pipeline failure did not return a value")
	}
}

func TestFSPipeSurfaceStandaloneAgentless(t *testing.T) {
	for _, noAgent := range []bool{false, true} {
		for _, codeMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("agentless=%v/code=%v", noAgent, codeMode), func(t *testing.T) {
				f := newFSPipeAdapterFixture(t)
				env := append(slices.Clone(f.leadEnv), envNoAgent+"="+fmt.Sprint(noAgent))
				s := newCallTestServerWithEnv(f.root, env)
				t.Cleanup(s.Close)
				key, err := s.sessions.mint(f.root, roleLead, "")
				if err != nil {
					t.Fatal(err)
				}
				if codeMode {
					enableCatalogMode(t, s, key)
				} else {
					ordinaryToolInventory(t, s)
				}
				for _, enabled := range []bool{false, true, false, true} {
					// The public project writer invalidates every discovery memo.
					resp := s.handleConfigTune(nil, map[string]any{"session_key": key, "key": wsconfig.ItemFSPipeEnabled, "value": fmt.Sprint(enabled), "scope": "project"})
					if responseIsError(resp) {
						t.Fatalf("project toggle: %s", doResponseText(resp))
					}
					if codeModeListedNames(t, s)["fs.pipe"] != enabled {
						t.Fatal("standalone direct listing ignored live toggle")
					}
					direct := fsPipeSurfaceCall(t, s, "fs.pipe", map[string]any{"script": "printf standalone"})
					inner := runDo(t, s, key, `return ws.fs_pipe({script:"printf standalone"});`)
					if responseIsError(direct) == enabled || responseIsError(inner) == enabled {
						t.Fatalf("enabled=%v direct=%s inner=%s", enabled, doResponseText(direct), doResponseText(inner))
					}
					if enabled {
						if fsPipeAdapterValue(t, direct).Stdout != "standalone" || doValue(t, inner).(map[string]any)["stdout"] != "standalone" {
							t.Fatal("fixed JSON differs")
						}
					}
				}
			})
		}
	}
}

func TestFSPipeSurfaceSchemaDiscoveryAndProfiles(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	f.s.descriptor = connectionDescriptor{callFallback: true}
	f.s.descriptorResolved = true
	for _, enabled := range []bool{false, true, false} {
		setFSPipeSurfaceEnabled(t, f.s, f.key, fmt.Sprint(enabled))
		for _, spelling := range []string{"fs.pipe", "fs_pipe"} {
			resp := f.call(t, "call", map[string]any{"tool": spelling, "session_key": f.key})
			if responseIsError(resp) == enabled {
				t.Fatalf("schema-only enabled=%v: %s", enabled, doResponseText(resp))
			}
		}
	}
	for _, role := range []toolRole{roleLead, roleDelegate, roleLeaf} {
		if !roleAllowsTool(role, "fs.pipe") {
			t.Fatalf("pipeline lost authority %s", role)
		}
	}
	if slices.Contains(LeadToolNamesFromEnv([]string{envAllowedTools + "=fs.pipe"}, "test"), "fs.pipe") {
		t.Fatal("static lead inventory exposed an opt-in tool")
	}
	t.Run("rig", func(t *testing.T) {
		s, key, _ := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
		setFSPipeSurfaceEnabled(t, s, key, "true")
		s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,doc,fs.pipe"))
		if s.fsPipeListed() || codeModeListedNames(t, s)["fs.pipe"] {
			t.Fatal("Rig Studio listed pipelines")
		}
		if !responseIsError(fsPipeSurfaceCall(t, s, "fs.pipe", map[string]any{"script": "true"})) || !responseIsError(runDo(t, s, key, `return ws.fs_pipe({script:"true"});`)) {
			t.Fatal("Rig Studio admitted pipelines")
		}
	})
	t.Run("router", func(t *testing.T) {
		f := newFSPipeAdapterFixture(t)
		f.s.routerExplore = true
		if f.s.fsPipeListed() || !responseIsError(f.call(t, "fs.pipe", map[string]any{"script": "true"})) {
			t.Fatal("router profile widened")
		}
	})
}

func TestFSPipeSurfaceCachedEnabledProjection(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	entry, found := f.s.lookupSession(f.key)
	f.s.prepareCodeModeAuthority(f.key, entry)
	f.s.codeModeCatalog(f.key, entry, found)
	before := projectionFileIO()
	for range 8 {
		ck, sk := f.s.codeModeCapabilityKeys(f.key, entry, found)
		if !ck.FSPipe || !sk.FSPipe {
			t.Fatal("enabled memo lost pipe")
		}
		f.s.codeModeVisibleTools(f.key, entry, found, ck, sk)
		f.s.codeModeCatalog(f.key, entry, found)
	}
	if n := projectionFileIO() - before; n != 0 {
		t.Fatalf("cached enabled projections touched %d files", n)
	}
	setFSPipeSurfaceEnabled(t, f.s, f.key, "false")
	if f.s.fsPipeListed() {
		t.Fatal("public writer did not invalidate enabled memo")
	}
	// Admission does not trust even a warm enabled display memo. This low-level
	// fixture mutation intentionally bypasses public generation invalidation.
	setFSPipeSurfaceEnabled(t, f.s, f.key, "true")
	if !f.s.fsPipeListed() {
		t.Fatal("enabled memo not restored")
	}
	if err := f.s.sessions.setOverride(f.key, wsconfig.ItemFSPipeEnabled, "false"); err != nil {
		t.Fatal(err)
	}
	if !responseIsError(f.call(t, "fs.pipe", map[string]any{"script": "true"})) || !responseIsError(f.do(t, f.key, `return ws.fs_pipe({script:"true"});`)) {
		t.Fatal("cached discovery granted execution")
	}
}

func TestFSPipeSurfacePrepareUsesLiveAdmission(t *testing.T) {
	s, key, _ := matrixRole(t, "Lead", wsflowmode.ModeWSFlow, PrepareModeEnforce, false)
	setFSPipeSurfaceEnabled(t, s, key, "false")
	entry, found := s.lookupSession(key)
	s.codeModeCatalog(key, entry, found)
	// Bypass the public invalidation intentionally: display may retain false,
	// but both execution transports must use their fresh admission verdict.
	if err := s.sessions.setOverride(key, wsconfig.ItemFSPipeEnabled, "true"); err != nil {
		t.Fatal(err)
	}
	for _, resp := range []response{
		fsPipeSurfaceCall(t, s, "fs.pipe", map[string]any{"session_key": key, "script": "true"}),
		runDo(t, s, key, `return ws.fs_pipe({script:"true"});`),
	} {
		if responseIsError(resp) {
			t.Fatalf("display memo vetoed live prepare baseline: %s", doResponseText(resp))
		}
	}
}
