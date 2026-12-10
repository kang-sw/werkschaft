package wsagent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestBoardExplorerProfile(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendWerk} {
		t.Run(backend, func(t *testing.T) {
			original := builtinProfile(t, AgentWorkerProfile(backend))
			before := slices.Clone(original.WSTools)
			for _, system := range []string{PlaybookBoardExplorerMarker, "before\n" + PlaybookBoardExplorerMarker + "\nafter",
				PlaybookNoMailboxMarker + "\n" + PlaybookNoDelegatesMarker + "\n" + PlaybookBoardExplorerMarker} {
				got := playbookProfile(original, system)
				if !slices.Equal(got.WSTools, BoardExplorerWSTools) {
					t.Fatalf("tools = %v", got.WSTools)
				}
				got.WSTools[0] = "changed"
				if BoardExplorerWSTools[0] != "whiteboard.query" || !slices.Equal(before, original.WSTools) {
					t.Fatal("profile shares tool storage")
				}
			}
			// The explorer surface does not depend on an inherited allowlist.
			if got := playbookProfile(Profile{WSTools: []string{"git.status"}}, PlaybookBoardExplorerMarker); !slices.Equal(got.WSTools, BoardExplorerWSTools) {
				t.Fatal(got.WSTools)
			}
			for _, system := range []string{"prefix " + PlaybookBoardExplorerMarker, PlaybookBoardExplorerMarker + " suffix", "ordinary"} {
				if got := playbookProfile(original, system); !slices.Equal(got.WSTools, before) {
					t.Fatalf("non-marker changed profile: %q", system)
				}
			}
		})
	}
}

func TestBoardExplorerWorkerLaunchIsolation(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		for _, explorer := range []bool{true, false} {
			name := backend + "/ordinary"
			if explorer {
				name = backend + "/explorer"
			}
			t.Run(name, func(t *testing.T) {
				h, _ := agentHarness(t, func(o *Options) {
					o.Backends[backend] = BackendRegistration{Backend: nil, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(backend), WorkerHTTPMCP: true, Permission: builtinPermission(backend), Lifecycle: builtinLifecycle(backend)}
				})
				// Install the shared fixture backend after its harness has been allocated.
				reg := h.config.Backends[backend]
				reg.Backend = h.backend
				h.config.Backends[backend] = reg
				h.runner.Close()
				h.start()
				if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.config.Config, "small", "", "fixture-model", backend, "low"); err != nil {
					t.Fatal(err)
				}
				system := "Ordinary worker."
				if explorer {
					system = PlaybookBoardExplorerMarker + "\nExplore."
				}
				id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "explore", Tier: backend + ".small", Authority: "read-only", SystemPrompt: system})
				c := h.runner.conv(id)
				check := func(spec StartSpec) {
					t.Helper()
					want := explorer && backend != BackendAgy
					if spec.ExecCutover != want || spec.FSCutover != want {
						t.Fatalf("cutovers = %v/%v, want %v", spec.ExecCutover, spec.FSCutover, want)
					}
					if explorer && !slices.Equal(spec.Profile.WSTools, BoardExplorerWSTools) {
						t.Fatalf("tools = %v", spec.Profile.WSTools)
					}
					if backend == BackendClaude {
						args, err := claudeArgs(spec)
						if err != nil {
							t.Fatal(err)
						}
						removed, _ := flagValue(args, "--disallowedTools")
						for _, tool := range append(slices.Clone(claudeNativeProcessTools), claudeNativeFSTools...) {
							if slices.Contains(strings.Split(removed, ","), tool) != want {
								t.Fatalf("native tool %s, removed = %q", tool, removed)
							}
						}
						for _, rule := range claudeAllowedRules(spec) {
							if explorer && strings.HasPrefix(rule, "mcp__ws__") && rule != claudeMCPToolName(ReservedMCPServer, BoardExplorerWSTools[0]) && rule != claudeMCPToolName(ReservedMCPServer, BoardExplorerWSTools[1]) {
								t.Fatalf("extra ws approval %s", rule)
							}
						}
					}
					if backend == BackendCodex {
						cfg := codexThreadConfig(spec)
						features, _ := cfg["features"].(map[string]any)
						if (features["shell_tool"] == false) != want {
							t.Fatalf("features = %v", features)
						}
						if explorer {
							tools := cfg["mcp_servers"].(map[string]any)["ws"].(map[string]any)["tools"].(map[string]any)
							if len(tools) != 2 {
								t.Fatalf("ws approvals = %v", tools)
							}
						}
					}
				}
				check(h.backend.start(0))
				if explorer {
					var gone bool
					h.runner.BindExecJobs(nil)
					c.do(func() { gone = c.cutoverStoreGone() })
					if gone {
						t.Fatal("explorer tries to restore native tools without an exec store")
					}
				}
				p.reply("summary")
				eventually(t, "turn settles", func() bool { return h.state(id).Status == StatusIdle })
				for _, attach := range []bool{false, true} {
					var err error
					n := h.backend.startCount()
					profile := builtinProfile(t, AgentWorkerProfile(backend))
					c.do(func() {
						c.stopProcess("")
						err = c.startWorker(c.record(), profile, attach)
					})
					if err != nil {
						t.Fatal(err)
					}
					check(h.backend.start(n))
				}
			})
		}
	}
}

func TestCloseAfterReportRecordIsOptional(t *testing.T) {
	raw, err := json.Marshal(Record{})
	if err != nil || strings.Contains(string(raw), "close_after_report") {
		t.Fatalf("legacy record = %s, %v", raw, err)
	}
	var rec Record
	if err := json.Unmarshal([]byte(`{"close_after_report":true}`), &rec); err != nil || !rec.CloseAfterReport {
		t.Fatalf("record = %+v, %v", rec, err)
	}
}
