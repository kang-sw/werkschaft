package wsagent

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// withoutPython controls process lookup without symlinks or shell-only fixtures.
// Unsetenv matters: an empty override is not an absent override to LookupEnv.
func withoutPython(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("WS_MCP_HOLDER_PYTHON", "")
	if err := os.Unsetenv("WS_MCP_HOLDER_PYTHON"); err != nil {
		t.Fatal(err)
	}
	if _, set := os.LookupEnv("WS_MCP_HOLDER_PYTHON"); set {
		t.Fatal("Python override remains set")
	}
	for _, name := range []string{"python", "python3", "py"} {
		if path, err := exec.LookPath(name); err == nil {
			t.Fatalf("%s unexpectedly resolves to %s", name, path)
		}
	}
}

// The command-level tests own interpreter resolution. Here the real runner
// receives the staged metadata that resolution leaves behind, with registration
// policies intact; only the provider-facing process is replaced by a fake.
func TestHostedRunnerWithoutPython(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendPiRPC, BackendWerk} {
		for _, role := range []string{"lead", "worker"} {
			t.Run(backend+"/"+role, func(t *testing.T) {
				withoutPython(t)
				h := newLeadHarness(t)
				h.opts.environ = os.Environ
				capture := &fakeBackend{exe: fakeHarness(backend)}
				reg := BuiltinBackendRegistrations()[backend]
				durable := reg.ProcessKind == ProcessDurable
				reg.Backend = harnessInstructionBackend{fakeBackend: capture}
				if durable {
					reg.Backend = durableStartFixture{fakeBackend: capture}
				}
				h.opts.Backends = map[string]BackendRegistration{backend: reg}
				var stdioCalls, daemonCalls atomic.Int32
				metadata := func(root string) (MCPCommand, error) {
					cmd, err := hostedLeadLauncher(hostedPluginTestVersion)(root)
					cmd.Command, cmd.Args = "", nil
					return cmd, err
				}
				h.opts.WSMCP = func(root string) (MCPCommand, error) {
					stdioCalls.Add(1)
					if durable {
						return MCPCommand{}, errors.New("durable startup selected a stdio launcher")
					}
					return metadata(root)
				}
				h.opts.DaemonMCP = func(root string) (MCPCommand, error) {
					daemonCalls.Add(1)
					return metadata(root)
				}
				hellos := make(chan wsdashboard.ProxyHello, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.URL.Path != wsdashboard.ProxyHTTPPath {
						http.NotFound(w, req)
						return
					}
					hello, _, reason, _, _ := h.runner.ResolveMCPTokenContext(req.Context(), strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "))
					if reason != "" {
						http.Error(w, reason, http.StatusUnauthorized)
						return
					}
					hellos <- hello
					w.WriteHeader(http.StatusOK)
				}))
				t.Cleanup(server.Close)
				h.startAt(server.URL)
				var st State
				if role == "lead" {
					st = h.lead(backend, LeadOptions{})
				} else {
					h.globalProfile("no-python", `{"backend":"`+backend+`","ws_tools":["tickets.query"]}`)
					var err error
					st, err = h.runner.Create("no-python", h.root)
					if err != nil {
						t.Fatal(err)
					}
				}
				h.send(st.ID, "start")
				spec := capture.waitProcStart(t, 0)
				if (spec.Lead != nil) != (role == "lead") || spec.MCPSession == nil || spec.MCPSession.URL != server.URL+wsdashboard.ProxyHTTPPath {
					t.Fatalf("startup lost its role or authenticated HTTP route: %+v", spec)
				}
				if role == "worker" || reg.Lifecycle.LeadStdioFallback {
					if spec.WSMCP == nil || spec.WSMCP.Command != "" || len(spec.WSMCP.Args) != 0 {
						t.Fatalf("startup lost its metadata-only ws-mcp: %+v", spec.WSMCP)
					}
				}
				if durable {
					if stdioCalls.Load() != 0 || daemonCalls.Load() != 1 || spec.Holder != nil || len(spec.Env) != 0 ||
						(spec.Lead != nil && (spec.Lead.WSMCP != nil || spec.Lead.Spawned != nil || len(spec.Lead.Env) != 0)) {
						t.Fatal("durable startup acquired child launch context or selected stdio")
					}
				} else {
					if stdioCalls.Load() != 1 || daemonCalls.Load() != 0 {
						t.Fatalf("external metadata selections: stdio=%d daemon=%d", stdioCalls.Load(), daemonCalls.Load())
					}
					spec.MCPSession.Started(spec.Env, 777)
				}
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, spec.MCPSession.URL, strings.NewReader(`{}`))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+spec.MCPSession.Token)
				resp, err := server.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("HTTP attachment status = %d", resp.StatusCode)
				}
				hello := waitValue(t, "authenticated HTTP attachment", hellos)
				if hello.Conversation != st.ID || !sameDir(hello.ProjectRoot, h.root) || hello.FileWrites == nil ||
					hello.Env["WS_MCP_PROJECT_ROOT"] != h.root {
					t.Fatalf("HTTP attachment lost its session binding or staged metadata: %+v", hello)
				}
				if role == "worker" && (hello.Env[EnvAllowedTools] != "tickets.query,compact" || hello.Env[EnvNoDashboard] != "1") {
					t.Fatalf("worker HTTP attachment lost its restricted tools: %+v", hello)
				}
				if durable && hello.OwnerPID != 0 || !durable && hello.OwnerPID != 777 {
					t.Fatalf("HTTP attachment owner PID = %d (durable=%v)", hello.OwnerPID, durable)
				}
			})
		}
	}
}

func TestClaudeMCPConfigWithoutPython(t *testing.T) {
	// An existing executable stands in for an already resolved stdio command.
	// HTTP must win even when that fallback is present outside the empty PATH.
	fallback, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"lead", "worker"} {
		for _, tc := range []struct {
			name, command string
			http, refused bool
		}{
			{name: "http_empty", http: true},
			{name: "http_available_fallback", command: fallback, http: true},
			{name: "empty", refused: true},
			{name: "whitespace", command: " \t\n", refused: true},
			{name: "available_fallback", command: fallback},
		} {
			t.Run(role+"/"+tc.name, func(t *testing.T) {
				withoutPython(t)
				spec := claudePluginLeadSpec(t)
				spec.Profile.MCPServers = map[string]json.RawMessage{"docs": json.RawMessage(`{"command":"docs-mcp"}`)}
				spec.WSMCP = &MCPCommand{Command: tc.command, Args: []string{"launcher.py", "serve", "--stdio"}, Env: map[string]string{"PACKAGE": "active"}}
				if tc.http {
					spec.MCPSession = &MCPSession{URL: "http://127.0.0.1:7/mcp/session", Token: "fixture-token"}
				}
				config := claudeLeadMCPConfig
				if role == "worker" {
					spec.Lead = nil
					config = claudeWorkerMCPConfig
				}
				for _, staticAuth := range []bool{false, true} {
					raw, err := config(spec, staticAuth)
					if tc.refused {
						if err == nil || raw != nil {
							t.Fatalf("empty stdio command accepted: %s, %v", raw, err)
						}
						for _, hint := range []string{"Python 3", "python3", "Windows py", "WS_MCP_HOLDER_PYTHON", "stdio"} {
							if !strings.Contains(err.Error(), hint) {
								t.Errorf("fallback diagnostic lacks %q: %v", hint, err)
							}
						}
						if role == "lead" && !strings.Contains(err.Error(), "no ws-mcp to attach") {
							t.Errorf("lead lost its attachment diagnostic: %v", err)
						}
						continue
					}
					if err != nil {
						t.Fatal(err)
					}
					var cfg struct {
						MCPServers map[string]map[string]any `json:"mcpServers"`
					}
					if err := json.Unmarshal(raw, &cfg); err != nil {
						t.Fatal(err)
					}
					server := cfg.MCPServers[ReservedMCPServer]
					if tc.http {
						bearer := "${" + EnvMCPSessionToken + "}"
						if staticAuth {
							bearer = spec.MCPSession.Token
						}
						want := map[string]any{"type": "http", "url": spec.MCPSession.URL, "headers": map[string]any{"Authorization": "Bearer " + bearer}}
						if !reflect.DeepEqual(server, want) {
							t.Fatalf("HTTP did not win with the selected token carrier: %v", server)
						}
					} else if server["type"] != "stdio" || server["command"] != tc.command ||
						!reflect.DeepEqual(server["args"], []any{"launcher.py", "serve", "--stdio"}) ||
						!reflect.DeepEqual(server["env"], map[string]any{"PACKAGE": "active"}) {
						t.Fatalf("available stdio fallback changed: %v", server)
					}
					if role == "worker" && cfg.MCPServers["docs"]["command"] != "docs-mcp" {
						t.Fatalf("worker lost the profile MCP server: %v", cfg.MCPServers)
					}
				}
			})
		}
	}
	t.Run("worker_nil_metadata", func(t *testing.T) {
		withoutPython(t)
		spec := StartSpec{Profile: Profile{MCPServers: map[string]json.RawMessage{"docs": json.RawMessage(`{"command":"docs-mcp"}`)}},
			MCPSession: &MCPSession{URL: "http://127.0.0.1:7/mcp/session", Token: "fixture-token"}}
		raw, err := claudeWorkerMCPConfig(spec, false)
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			MCPServers map[string]map[string]any `json:"mcpServers"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		if len(cfg.MCPServers) != 1 || cfg.MCPServers["docs"]["command"] != "docs-mcp" {
			t.Fatalf("nil worker metadata attached ws or lost the profile's MCP server: %v", cfg.MCPServers)
		}
	})
}
