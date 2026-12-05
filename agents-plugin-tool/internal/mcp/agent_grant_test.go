package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	for _, tool := range []string{"agent.grant", "agent.revoke"} {
		for _, unsupported := range []bool{false, true} {
			t.Run(tool+strings.Repeat("old", boolInt(unsupported)), func(t *testing.T) {
				daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != wsagent.RoutePrefix+"/by-token/"+tool {
						t.Errorf("path %s", r.URL.Path)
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
				raw, _ := json.Marshal(f.server.handleAgentGrant(context.Background(), json.RawMessage("1"), tool, map[string]any{"address": "id:kid"}, nil))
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
	out, bad := fx.call("exec.run", map[string]any{"exe": "true", "cwd": outside})
	if bad {
		t.Fatal(out)
	}
	binding.Authority = wsfs.AuthorityWorkdirWrite
	binding.Record = func(context.Context, FileWriteCall) error { return nil }
	target := filepath.Join(outside, "granted.txt")
	raw, _ := json.Marshal(map[string]any{"path": target, "content": "granted"})
	var args map[string]any
	json.Unmarshal(raw, &args)
	response := fx.s.callFSWrite(context.Background(), json.RawMessage("1"), "fs.write", args, map[string]any{mcpframe.ToolCallIDMeta: "grant-write"})
	encoded, _ := json.Marshal(response)
	if content, err := os.ReadFile(target); err != nil || string(content) != "granted" {
		t.Fatalf("write %s: %q %v", encoded, content, err)
	}
}
