package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAgentGrantLead(t *testing.T) {
	f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
	for _, tool := range []string{"agent.grant", "agent.revoke"} {
		for _, format := range []string{"", "json"} {
			args := map[string]any{"address": "id:kid", "format": format}
			if tool == "agent.grant" {
				args["extra_commands"] = []string{"make"}
			} else {
				args["grant_id"] = "g1"
			}
			out := callToolWithKey(t, f.server, 2, f.key, tool, args)
			if !strings.Contains(out, "g1") || !strings.Contains(out, "id:kid") || !strings.Contains(out, "applied") {
				t.Fatal(out)
			}
			if format == "json" && !json.Valid([]byte(out)) {
				t.Fatal(out)
			}
		}
	}
}

func TestAgentGrantForward(t *testing.T) {
	cases := []struct {
		name, tool string
		args       map[string]any
	}{
		{"grant", "agent.grant", map[string]any{
			"address":        "id:kid",
			"extra_paths":    []any{map[string]any{"path": "/extra", "access": "write"}},
			"extra_commands": []any{"make", "go"},
			"authority":      "workdir-write", "note": "build outputs",
		}},
		{"revoke-id", "agent.revoke", map[string]any{"address": "id:kid", "grant_id": "g1"}},
		{"revoke-all", "agent.revoke", map[string]any{"address": "id:kid", "all": true}},
	}
	for _, tc := range cases {
		tool := tc.tool
		for _, unsupported := range []bool{false, true} {
			t.Run(tc.name+strings.Repeat("old", boolInt(unsupported)), func(t *testing.T) {
				daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != wsagent.RoutePrefix+"/by-token/"+tool {
						t.Errorf("path %s", r.URL.Path)
					}
					if r.Method != http.MethodPost {
						t.Errorf("method = %s, want POST", r.Method)
					}
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode body: %v", err)
					} else if !reflect.DeepEqual(body, tc.args) {
						t.Errorf("forwarded body = %#v, want %#v", body, tc.args)
					}
					if unsupported {
						http.Error(w, "unknown agent route", 404)
						return
					}
					if tool == "agent.grant" {
						json.NewEncoder(w).Encode(wsagent.AgentGrantResult{Address: "id:kid", Grant: wsagent.AgentGrantView{ID: "g1"}, Native: "applied"})
					} else {
						json.NewEncoder(w).Encode(wsagent.AgentRevokeResult{Address: "id:kid", Revoked: []string{"g1"}})
					}
				}))
				defer daemon.Close()
				f := agentLeadFixture(t, wsManifests(), nil)
				t.Setenv(wsagent.EnvPiToken, "token")
				t.Setenv(wsagent.EnvPiEndpoint, daemon.URL)
				raw, _ := json.Marshal(f.server.handleAgentGrant(context.Background(), json.RawMessage("1"), tool, tc.args, nil))
				out := string(raw)
				if unsupported {
					if !strings.Contains(out, "daemon does not support "+tool) {
						t.Fatal(out)
					}
				} else if !strings.Contains(out, "g1") {
					t.Fatal(out)
				}
			})
		}
	}
}
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func TestAgentGrantReadOnlyAndList(t *testing.T) {
	t.Parallel()

	for _, tool := range []string{"agent.grant", "agent.revoke"} {
		if !readOnlyRefusedTool(tool, nil) {
			t.Fatal(tool)
		}
	}
	child := wsagent.AgentChild{Address: "id:kid", State: wsagent.AgentWaiting, Grants: []wsagent.AgentGrantView{{ID: "g1", By: "id:lead"}}, SubtreeGrants: []wsagent.AgentSubtreeGrant{{Address: "id:deep", GrantID: "g2", By: "id:kid"}}, SubtreeGrantsMore: 3}
	raw, _ := json.Marshal(agentListResponse(json.RawMessage("1"), []wsagent.AgentChild{child}, nil))
	for _, want := range []string{"grants:", "subtree grants:", "id:deep", "g2", "+3 more"} {
		if !strings.Contains(string(raw), want) {
			t.Fatal(string(raw))
		}
	}
}

func TestAgentGrantServerReach(t *testing.T) {
	fx := newHostedExecFixture(t, time.Minute)
	outside := wstestutil.CanonicalTempDir(t)
	binding := &FileWriteSession{Root: fx.root, Cwd: fx.root, Authority: wsfs.AuthorityReadOnly}
	binding.Grants = func() wsfs.CapabilityGrants {
		return wsfs.CapabilityGrants{ReadRoots: []string{outside}, WriteRoots: []string{outside}, Programs: []string{"true"}}
	}
	fx.s.fileWrites = binding
	out, bad := fx.call("exec.run", map[string]any{"exe": "python3", "args": []string{"-c", "pass"}, "cwd": outside})
	if bad {
		t.Fatal(out)
	}
	binding.Authority = wsfs.AuthorityWorkdirWrite
	binding.Record = func(context.Context, FileWriteCall) error { return nil }
	target := filepath.Join(outside, "granted.txt")
	raw, _ := json.Marshal(map[string]any{"path": target, "content": "granted"})
	var args map[string]any
	json.Unmarshal(raw, &args)
	response := fx.s.callFSWrite(context.Background(), json.RawMessage("1"), "fs.write", args, map[string]any{mcpframe.ToolCallIDMeta: "grant-write"}, dispatchOptions{})
	encoded, _ := json.Marshal(response)
	if content, err := os.ReadFile(target); err != nil || string(content) != "granted" {
		t.Fatalf("write %s: %q %v", encoded, content, err)
	}
}

// The server and binding survive both transitions so cached reach cannot pass.
func TestAgentGrantServerRevokeReach(t *testing.T) {
	for _, tool := range []string{"fs.write", "exec.run", "exec.shell"} {
		t.Run(tool, func(t *testing.T) {
			fx := newHostedExecFixture(t, time.Minute)
			outside := wstestutil.CanonicalTempDir(t)
			host := &grantReachHost{fakePiAgents: newFakePiAgents()}
			fx.s.agents = host
			binding := &FileWriteSession{Root: fx.root, Cwd: fx.root, Authority: wsfs.AuthorityReadOnly}
			binding.Grants = func() wsfs.CapabilityGrants {
				host.mu.RLock()
				defer host.mu.RUnlock()
				return host.grants
			}
			if tool == "fs.write" {
				fx.s.execCutover = wsagent.BackendWerk
				binding.Authority = wsfs.AuthorityWorkdirWrite
				binding.Record = func(context.Context, FileWriteCall) error { return nil }
			}
			fx.s.fileWrites = binding
			target := filepath.Join(outside, "granted.txt")
			call := func() (string, bool) {
				switch tool {
				case "fs.write":
					return rawCorrelatedToolCall(t, fx.s, tool, "grant-write", map[string]any{"path": target, "content": "granted"})
				case "exec.run":
					return fx.call(tool, map[string]any{"exe": "python3", "args": []string{"-c", "pass"}, "cwd": outside})
				default:
					return fx.call(tool, map[string]any{"cmd": "python3 -c pass", "cwd": outside})
				}
			}
			if out, bad := call(); !bad {
				t.Fatalf("ungranted call allowed: %s", out)
			}
			if out, bad := fx.call("agent.grant", map[string]any{
				"address": "id:kid", "extra_paths": []any{map[string]any{"path": outside, "access": "write"}},
				"extra_commands": []string{"python3"},
			}); bad || !strings.Contains(out, "g1") {
				t.Fatalf("grant: %v %s", bad, out)
			}
			if out, bad := call(); bad {
				t.Fatalf("granted call refused: %s", out)
			}
			if tool == "fs.write" {
				if content, err := os.ReadFile(target); err != nil || string(content) != "granted" {
					t.Fatalf("granted write: %q, %v", content, err)
				}
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
			}
			if out, bad := fx.call("agent.revoke", map[string]any{"address": "id:kid", "grant_id": "g1"}); bad || !strings.Contains(out, "g1") {
				t.Fatalf("revoke: %v %s", bad, out)
			}
			if out, bad := call(); !bad {
				t.Fatalf("revoked call allowed: %s", out)
			}
			if tool == "fs.write" {
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatalf("refused write created file: %v", err)
				}
			}
		})
	}
}

// This host double connects MCP grant mutations to the bound worker's live
// reach. Runner ownership, persistence and cascade behavior have separate
// wsagent coverage; the real hosted exec and filesystem handlers run here.
type grantReachHost struct {
	*fakePiAgents
	mu     sync.RWMutex
	grants wsfs.CapabilityGrants
}

func (h *grantReachHost) AgentGrant(ctx context.Context, c wsagent.AgentCaller, req wsagent.AgentGrantRequest) (wsagent.AgentGrantResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range req.ExtraPaths {
		h.grants.ReadRoots = append(h.grants.ReadRoots, p.Path)
		if p.Access == "write" {
			h.grants.WriteRoots = append(h.grants.WriteRoots, p.Path)
		}
	}
	h.grants.Programs = append([]string(nil), req.ExtraCommands...)
	return h.fakePiAgents.AgentGrant(ctx, c, req)
}
func (h *grantReachHost) AgentRevoke(c wsagent.AgentCaller, req wsagent.AgentRevokeRequest) (wsagent.AgentRevokeResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.grants = wsfs.CapabilityGrants{}
	return h.fakePiAgents.AgentRevoke(c, req)
}

// Public grant/revoke handlers update the same host view read by the worker's
// bound callback. Runner persistence and ownership use their wsagent tests;
// these cases exercise read admission without reconnecting the worker.
func TestFSReadConfinementLiveGrantsAndRevoke(t *testing.T) {
	f := newFSReadConfinementFixture(t)
	f.setMode(t, f.key, "enforce")
	host := &grantReachHost{fakePiAgents: newFakePiAgents()}
	lead := newCallTestServerWithEnv(f.leadRoot, f.leadEnv)
	lead.agents = host
	t.Cleanup(lead.Close)
	f.binding.Grants = func() wsfs.CapabilityGrants {
		host.mu.RLock()
		defer host.mu.RUnlock()
		return wsfs.CapabilityGrants{ReadRoots: append([]string(nil), host.grants.ReadRoots...)}
	}
	check := func(granted bool) {
		t.Helper()
		for _, action := range fsReadConfinementActions() {
			for _, inner := range []bool{false, true} {
				args := action.args(f.external, f.leadKey)
				var resp response
				if inner {
					resp = f.do(t, f.siblingKey, "return "+fsReadConfinementJS(t, action, args)+";")
				} else {
					resp = f.call(t, action.tool, args)
				}
				if responseIsError(resp) == granted {
					t.Fatalf("%s inner=%v granted=%v: %s", action.name, inner, granted, doResponseText(resp))
				}
				if !granted {
					assertFSReadConfinementIssue(t, resp, "enforce", f.root, args["path"].(string), "outside_reach")
				} else if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
					t.Fatalf("granted path warned: %s", diagnostic)
				}
			}
		}
	}
	check(false)
	for cycle := 0; cycle < 2; cycle++ {
		grant := prepareGateCall(lead, f.leadKey, "agent.grant", map[string]any{
			"address": "id:" + f.s.conversation, "format": "json",
			"extra_paths": []any{map[string]any{"path": f.external, "access": "read"}},
		})
		if responseIsError(grant) {
			t.Fatal(doResponseText(grant))
		}
		check(true)
		revoke := prepareGateCall(lead, f.leadKey, "agent.revoke", map[string]any{
			"address": "id:" + f.s.conversation, "all": true, "format": "json",
		})
		if responseIsError(revoke) {
			t.Fatal(doResponseText(revoke))
		}
		check(false)
	}
}
