package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

type deprecationBatchHost struct {
	*fakePiAgents
	batches  []wsagent.AgentBatchRequest
	releases []string
}

func (h *deprecationBatchHost) AgentSpawnBatch(caller wsagent.AgentCaller, req wsagent.AgentBatchRequest, render wsagent.AgentPlaybookRenderer) (wsagent.AgentBatchResult, error) {
	h.record(caller)
	h.batches = append(h.batches, req)
	return wsagent.AgentBatchResult{
		Results: []wsagent.AgentBatchItemResult{{OK: true, ID: "kid1", Address: "id:kid1", Status: wsagent.AgentStarting}},
	}, nil
}

func (h *deprecationBatchHost) AgentCollectionRelease(caller wsagent.AgentCaller, id string) error {
	h.record(caller)
	h.releases = append(h.releases, id)
	return nil
}

func TestDeprecatedBatchToolsHiddenFromDiscoveryButStillCallable(t *testing.T) {
	host := &deprecationBatchHost{fakePiAgents: newFakePiAgents()}
	f := agentLeadFixture(t, wsManifests(), host)
	f.server.descriptor = connectionDescriptor{callFallback: true}
	f.server.descriptorResolved = true
	entry, found := f.server.lookupSession(f.key)
	if !found {
		t.Fatal("missing lead session entry")
	}

	// 1. Metadata marks both tools [Deprecated] and points callers to agent.spawn / agent.spawn_playbook.
	for _, name := range []string{spawnBatchTool, collectionReleaseTool} {
		tool, ok := generatedToolDefByName(name)
		if !ok {
			t.Fatalf("%s missing from tools()", name)
		}
		desc, _ := tool["description"].(string)
		if !strings.Contains(desc, "[Deprecated]") || !strings.Contains(desc, "agent.spawn") || !strings.Contains(desc, "agent.spawn_playbook") {
			t.Fatalf("%s description lacks deprecation guidance: %q", name, desc)
		}
		meta, ok := ToolCatalogMetadata(name)
		if !ok {
			t.Fatalf("%s missing catalog metadata", name)
		}
		if !strings.Contains(meta.Brief, "[Deprecated]") || !strings.Contains(meta.Brief, "agent.spawn") || !strings.Contains(meta.Brief, "agent.spawn_playbook") {
			t.Fatalf("%s brief lacks deprecation guidance: %q", name, meta.Brief)
		}
	}

	// 2. Omitted from tools/list, ws/call discovery (both list and schema inspection), ws/doc, ws/do catalog, and native-auto allowlist.
	listedRaw := callToolsList(t, f.server)
	for _, name := range []string{spawnBatchTool, collectionReleaseTool} {
		if strings.Contains(listedRaw, `"`+name+`"`) {
			t.Fatalf("tools/list leaked deprecated %s: %s", name, listedRaw)
		}
	}

	callList := callToolWithKey(t, f.server, 2, f.key, "call", nil)
	for _, name := range []string{spawnBatchTool, collectionReleaseTool} {
		if strings.Contains(callList, name) {
			t.Fatalf("ws/call discovery leaked deprecated %s: %s", name, callList)
		}
		rawSchema := callToolOnce(t, f.server, 3, "call", map[string]any{"session_key": f.key, "tool": name})
		if !callResponseIsError(t, rawSchema) || !strings.Contains(rawSchema, "tool not available") {
			t.Fatalf("ws/call schema inspection exposed deprecated %s: %s", name, rawSchema)
		}
	}

	overview := docList(t, f.server, f.key, nil)
	for _, row := range overview.Tools {
		if row.CanonicalName == spawnBatchTool || row.CanonicalName == collectionReleaseTool {
			t.Fatalf("ws/doc overview leaked deprecated %+v", row)
		}
	}
	for _, name := range []string{spawnBatchTool, collectionReleaseTool} {
		assertDocVisibility(t, f.server, f.key, name, false)
		resp := f.server.callTool(context.Background(), doRequest(json.RawMessage("4"), "doc", map[string]any{"session_key": f.key, "tool": name}, nil))
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "tool not found or not available in this session") {
			t.Fatalf("ws/doc(%s) = %q, want not-found", name, doResponseText(resp))
		}
	}

	f.server.prepareCodeModeAuthority(f.key, entry)
	ck, sk := f.server.codeModeCapabilityKeys(f.key, entry, true)
	visible := discoveryToolNames(f.server.codeModeVisibleTools(f.key, entry, true, ck, sk))
	block, _, _ := f.server.codeModeCatalog(f.key, entry, true)
	for _, forbidden := range []string{spawnBatchTool, collectionReleaseTool, "ws.agent.spawn_batch", "ws.agent.collection_release", "function spawn_batch(", "function collection_release("} {
		if visible[forbidden] {
			t.Fatalf("codeModeVisibleTools leaked %s", forbidden)
		}
		if strings.Contains(block, forbidden) {
			t.Fatalf("codeModeCatalog leaked %q:\n%s", forbidden, block)
		}
	}

	regs := wsagent.BuiltinBackendRegistrations()
	reg := regs[wsagent.BackendClaude]
	opts := ServerOptions{Root: f.root, Version: "test", Env: os.Environ(), Agents: host}
	allowed, err := ClaudeNativeAutoAllowedTools(opts, reg, f.key)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"mcp__ws__agent_spawn_batch", "mcp__ws__agent_collection_release"} {
		if slices.Contains(allowed, forbidden) {
			t.Fatalf("native-auto allowlist leaked deprecated %s: %v", forbidden, allowed)
		}
	}

	// 3. Direct tools/call, ws/call, and ws/do still dispatch to the live handler.
	staticPaths, _ := doStaticPaths(f.server.connectionDescriptor())
	for _, name := range []string{spawnBatchTool, collectionReleaseTool} {
		if !slices.Contains(staticPaths, name) {
			t.Fatalf("doStaticPaths missing %s", name)
		}
	}

	batchArgs := map[string]any{"agents": []any{map[string]any{"prompt": "direct", "tier": "small", "authority": "read-only"}}}
	directBatch := callToolWithKey(t, f.server, 10, f.key, spawnBatchTool, batchArgs)
	if !strings.Contains(directBatch, `"id":"kid1"`) {
		t.Fatalf("direct tools/call %s = %q", spawnBatchTool, directBatch)
	}
	directRelease := callToolWithKey(t, f.server, 11, f.key, collectionReleaseTool, map[string]any{"id": "col1"})
	if !strings.Contains(directRelease, `"id":"col1"`) {
		t.Fatalf("direct tools/call %s = %q", collectionReleaseTool, directRelease)
	}

	callBatchArgs := map[string]any{"agents": []any{map[string]any{"prompt": "via-call", "tier": "small", "authority": "read-only"}}}
	callBatchRaw := callToolOnce(t, f.server, 12, "call", map[string]any{"session_key": f.key, "tool": spawnBatchTool, "arguments": callBatchArgs})
	if toolIsError(t, callBatchRaw) || !strings.Contains(toolText(t, callBatchRaw), `"id":"kid1"`) {
		t.Fatalf("ws/call %s = %s", spawnBatchTool, callBatchRaw)
	}
	callReleaseRaw := callToolOnce(t, f.server, 13, "call", map[string]any{"session_key": f.key, "tool": collectionReleaseTool, "arguments": map[string]any{"id": "col2"}})
	if toolIsError(t, callReleaseRaw) || !strings.Contains(toolText(t, callReleaseRaw), `"id":"col2"`) {
		t.Fatalf("ws/call %s = %s", collectionReleaseTool, callReleaseRaw)
	}

	doBatchResp := runDo(t, f.server, f.key, `return ws.agent.spawn_batch({agents:[{prompt:"via-do",tier:"small",authority:"read-only"}]});`)
	if responseIsError(doBatchResp) || !strings.Contains(doValue(t, doBatchResp).(string), `"id":"kid1"`) {
		t.Fatalf("ws/do %s = %s", spawnBatchTool, doResponseText(doBatchResp))
	}
	doReleaseResp := runDo(t, f.server, f.key, `return ws.agent.collection_release({id:"col3"});`)
	if responseIsError(doReleaseResp) || !strings.Contains(doValue(t, doReleaseResp).(string), `"id":"col3"`) {
		t.Fatalf("ws/do %s = %s", collectionReleaseTool, doResponseText(doReleaseResp))
	}

	if len(host.batches) != 3 {
		t.Fatalf("AgentSpawnBatch call count = %d, want 3", len(host.batches))
	}
	if !slices.Equal(host.releases, []string{"col1", "col2", "col3"}) {
		t.Fatalf("AgentCollectionRelease calls = %v, want [col1 col2 col3]", host.releases)
	}
}

func TestDeprecatedBatchToolsRetainRuntimeContractParity(t *testing.T) {
	t.Parallel()

	for _, env := range [][]string{nil, {"WS_MCP_NO_AGENT=1", "WS_MCP_NAMESPACE=wsflow", "WS_MCP_SETUP_TOOL=setup"}} {
		names := LeadToolNamesFromEnv(env, "test")
		for _, name := range []string{spawnBatchTool, collectionReleaseTool} {
			if !slices.Contains(names, name) {
				t.Fatalf("LeadToolNamesFromEnv(%v) missing %s", env, name)
			}
		}
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "runtime.json"))
	if err != nil {
		t.Fatal(err)
	}
	var contract struct {
		Tools map[string]string `json:"tools"`
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{spawnBatchTool, collectionReleaseTool} {
		if _, ok := contract.Tools[name]; !ok {
			t.Fatalf("runtime.json missing %s", name)
		}
	}
}
