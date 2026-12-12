package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

func TestBoardExplorerCodexStartDisablesUserMCP(t *testing.T) {
	restoreGrace := closeGrace
	closeGrace = 20 * time.Millisecond
	t.Cleanup(func() { closeGrace = restoreGrace })

	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[mcp_servers.user]\ncommand = \"user-mcp\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", home)
	argvFile := filepath.Join(home, "argv")
	script := writeFakeCLIScript(t, fmt.Sprintf(`
printf '%%s\n' "$@" > %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":"%%s","result":{"userAgent":"codex-fake/1.0"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":"%%s","result":{"thread":{"id":"board-explorer"},"approvalPolicy":"never","sandbox":{"type":"readOnly"}}}\n' "$id"
      ;;
    *'"method":"model/list"'*)
      printf '{"id":"%%s","result":{"data":[]}}\n' "$id"
      ;;
  esac
done
`, argvFile))

	spec := StartSpec{
		Root:            home,
		Cwd:             home,
		Dir:             t.TempDir(),
		Profile:         Profile{WSTools: slices.Clone(BoardExplorerWSTools)},
		PermissionLevel: PermissionReadOnly,
		Model:           "gpt-5.3-codex",
		SystemPrompt:    PlaybookBoardExplorerMarker,
		MCPSession:      &MCPSession{URL: "http://127.0.0.1:1/mcp", Token: "test-token"},
		Env:             os.Environ(),
	}
	proc, err := (CodexBackend{Command: script}).Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()

	raw, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for _, want := range []string{
		"app-server",
		"features.apps=false",
		"features.plugins=false",
		"mcp_servers.user.enabled=false",
	} {
		if !slices.Contains(args, want) {
			t.Fatalf("board explorer Codex argv missing %q: %v", want, args)
		}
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
					o.WorkerToolCatalog = func(_, _, _ string, _ []string, _ PermissionLevel, _ bool) (string, error) {
						if explorer {
							t.Error("explorer requested code-mode catalog")
						}
						return "", nil
					}
					o.Config.CacheHome = t.TempDir()
					o.DaemonMCP = func(string) (MCPCommand, error) { return MCPCommand{Env: map[string]string{}}, nil }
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
				check := func(spec StartSpec, fresh bool) {
					t.Helper()
					want := explorer && backend != BackendAgy
					if spec.ExecCutover != want || spec.FSCutover != want {
						t.Fatalf("cutovers = %v/%v, want %v", spec.ExecCutover, spec.FSCutover, want)
					}
					if explorer && !slices.Equal(spec.Profile.WSTools, BoardExplorerWSTools) {
						t.Fatalf("tools = %v", spec.Profile.WSTools)
					}
					if explorer && backend != BackendAgy && fresh {
						h.runner.mu.Lock()
						token := h.runner.mcpTokens[spec.MCPSession.Token]
						h.runner.mu.Unlock()
						if token == nil || token.fileWrites == nil || !token.fileWrites.Scratch.Enabled() {
							t.Fatal("explorer launch did not retain a real scratch binding")
						}
						if spec.ScratchWrites {
							t.Fatal("scratch binding widened explorer write surface")
						}
						data, err := os.ReadFile(spec.Instructions)
						if err != nil {
							t.Fatal(err)
						}
						if strings.Contains(string(data), token.fileWrites.Scratch.ChildDir()) || strings.Contains(string(data), "Shared session scratchpad") {
							t.Fatalf("explorer received writable scratch guidance: %s", data)
						}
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
						cfg := codexThreadConfigWithDisabledMCP(spec, []string{"external"})
						if explorer {
							if cfg["web_search"] != "disabled" || cfg["features"].(map[string]any)["apps"] != false || cfg["features"].(map[string]any)["plugins"] != false || cfg["mcp_servers"].(map[string]any)["external"].(map[string]any)["enabled"] != false {
								t.Fatalf("explorer isolation = %v", cfg)
							}
						}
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
				check(h.backend.start(0), true)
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
					check(h.backend.start(n), !attach)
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

func TestSupportSkipsWorkerToolCatalog(t *testing.T) {
	sh := newSupportHarness(t)
	sh.config.WorkerToolCatalog = func(_, _, _ string, _ []string, _ PermissionLevel, _ bool) (string, error) {
		t.Error("support profile requested code-mode catalog")
		return "<tool-catalog>unexpected</tool-catalog>", nil
	}
	sh.restart()
	sh.send("alpha", "hello")
	sh.claude.waitProc(t, 0)
}
