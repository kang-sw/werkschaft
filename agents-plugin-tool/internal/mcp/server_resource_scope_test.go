package mcp

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestServeStdioNoAgentModeHidesAgentBackedTools(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_MCP_NO_AGENT", "1")
	t.Setenv("WS_MCP_NAMESPACE", "wsflow")

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api.list","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"exec.spawn","arguments":{"cmd":"true"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	server := NewServer(root, "test")
	ordinaryToolInventory(t, server)
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))
	list := byID["1"]
	// config.tune/config.list are generic and always visible; the no-agent cut
	// for a full-ws-only knob lives per-key inside config.tune's dispatch and
	// config.list's catalog, not in a hidden per-knob tool.
	for _, hidden := range []string{"exec.spawn", "subquery"} {
		if strings.Contains(list, hidden) {
			t.Fatalf("tools/list exposed hidden no-agent tool %s: %s", hidden, list)
		}
	}
	for _, visible := range []string{"api.list", "config.list", "config.tune", "config.resolve_agent", "tickets.query", "playbook.read", "playbook.render"} {
		if !strings.Contains(list, visible) {
			t.Fatalf("tools/list missing no-agent visible tool %s: %s", visible, list)
		}
	}
	if !strings.Contains(list, "wsflow") {
		t.Fatalf("tools/list did not use namespace override in descriptions: %s", list)
	}
	if strings.Contains(list, "Full ws") || strings.Contains(list, "full ws") {
		t.Fatalf("tools/list retained full-ws-only playbook wording in wsflow mode: %s", list)
	}
	if strings.Contains(list, "[ws note") {
		t.Fatalf("tools/list named the ws product in the peer-lead stamp in wsflow mode: %s", list)
	}
	if toolIsError(t, byID["2"]) {
		t.Fatalf("api.list should remain callable in no-agent mode: %s", byID["2"])
	}
	if !strings.Contains(byID["3"], "wsflow agentless mode disables agent-backed tool: exec.spawn") {
		t.Fatalf("hidden tool did not return clear no-agent error: %s", byID["3"])
	}
}

func TestWsflowModePlaybookRenderAbsorbsPromptRenderContext(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_MCP_NO_AGENT", "1")
	t.Setenv("WS_MCP_NAMESPACE", "wsflow")
	useResourceFixture(t, shippedRsrcRootForTest())

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"playbook.render","arguments":{"name":"code-reviewer","context":{"reviewer_scope":"correctness only","note":"see ws/tickets.query for details"}}}}`,
	}, "\n") + "\n"

	ordinaryToolInventory(t, NewServer(root, "test"))
	var out bytes.Buffer
	if err := serveStdioWithSession(t, NewServer(root, "test"), root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))
	if !toolNameListed(t, byID["1"], "playbook.render") {
		t.Fatalf("wsflow tools/list missing playbook.render: %s", byID["1"])
	}
	if toolNameListed(t, byID["1"], "prompt.render") {
		t.Fatalf("wsflow tools/list exposed removed prompt.render: %s", byID["1"])
	}

	if toolIsError(t, byID["2"]) {
		t.Fatalf("playbook.render code-reviewer returned error: %s", byID["2"])
	}
	codeReviewerPath := strings.SplitN(strings.TrimSpace(toolText(t, byID["2"])), "\n", 2)[0]
	codeReviewerData, err := os.ReadFile(codeReviewerPath)
	if err != nil {
		t.Fatalf("read code-reviewer render: %v", err)
	}
	codeReviewerText := string(codeReviewerData)
	for _, want := range []string{"wsflow/", "## Render Context", "- note: see ws/tickets.query for details", "- reviewer_scope: correctness only"} {
		if !strings.Contains(codeReviewerText, want) {
			t.Fatalf("code-reviewer playbook render missing %q:\n%s", want, codeReviewerText)
		}
	}
}

func TestPlaybookRenderReturnsResolvedNativeBindings(t *testing.T) {
	useLeadProfile(t)
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "global"))
	root := initGitRepo(t)
	rsrcRoot := buildTestRsrcTree(t, map[string]string{
		"model-pb/model-pb.md": modelAliasPlaybookContent,
	})
	cacheHome := t.TempDir()
	useResourceFixture(t, rsrcRoot)
	t.Setenv("WS_CACHE_HOME", cacheHome)

	s := NewServer(root, "test")
	s.observeHarness("test", "codex")
	leadKey, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
	rendered := callToolOnce(t, s, 2, "playbook.render", map[string]any{"name": "model-pb", "session_key": leadKey})
	if toolIsError(t, rendered) {
		t.Fatalf("playbook.render returned error: %s", rendered)
	}
	responseText := toolText(t, rendered)
	lines := strings.Split(strings.TrimSpace(responseText), "\n")
	if len(lines) != 4 || !strings.HasSuffix(lines[0], "-model-pb.md") {
		t.Fatalf("render metadata path/tier shape = %q", responseText)
	}
	if got, want := strings.Join(lines[1:], "\n"), "recommended-tier: medium\nrecommended-model: gpt-6.1-terra\nrecommended-reasoning-effort: high"; got != want {
		t.Fatalf("render metadata = %q, want %q", got, want)
	}

	printed := callToolOnce(t, s, 3, "playbook.read", map[string]any{"name": "model-pb", "session_key": leadKey})
	if toolIsError(t, printed) {
		t.Fatalf("playbook.read returned error: %s", printed)
	}
	if got := toolText(t, printed); strings.Contains(got, "recommended-model:") || strings.Contains(got, "recommended-reasoning-effort:") || !strings.HasSuffix(strings.TrimSpace(got), "recommended-tier: medium") {
		t.Fatalf("playbook.read contract changed: %q", got)
	}
}

func TestWsflowConfigAgentsTierWriteRoundTripsIntoPlaybookRenderRecommendedModel(t *testing.T) {
	useLeadProfile(t)
	root := initGitRepo(t)
	rsrcRoot := buildTestRsrcTree(t, map[string]string{
		"model-pb/model-pb.md": modelAliasPlaybookContent,
	})
	cacheHome := t.TempDir()
	useResourceFixture(t, rsrcRoot)
	t.Setenv("WS_CACHE_HOME", cacheHome)
	t.Setenv(envNoAgent, "1")
	t.Setenv(envNamespace, "wsflow")

	s := NewServer(root, "test")
	s.observeHarness("test", "codex")
	leadKey, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))

	written := keyedCall(t, s, 2, leadKey, "config.tune", map[string]any{
		"key":     "agents.tier",
		"harness": "codex",
		"value": map[string]any{
			"tier":   "medium",
			"model":  "gpt-5.7-wsflow-roundtrip",
			"effort": "xhigh",
		},
	})
	if toolIsError(t, written) {
		t.Fatalf("wsflow config.tune agents.tier write returned error: %s", written)
	}

	rendered := callToolOnce(t, s, 3, "playbook.render", map[string]any{"name": "model-pb", "session_key": leadKey})
	if toolIsError(t, rendered) {
		t.Fatalf("wsflow playbook.render returned error: %s", rendered)
	}
	responseText := toolText(t, rendered)
	if !strings.Contains(responseText, "recommended-model: gpt-5.7-wsflow-roundtrip") {
		t.Fatalf("playbook.render recommended-model did not reflect wsflow config.agents_tier write:\n%s", responseText)
	}
	if !strings.Contains(responseText, "recommended-reasoning-effort: xhigh") {
		t.Fatalf("playbook.render recommended-reasoning-effort did not reflect wsflow config.agents_tier write:\n%s", responseText)
	}
}

func TestSubqueryToolRemovedFromListAndCallRejected(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"subquery","arguments":{"question":"where is X?"}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := serveStdioWithSession(t, NewServer(root, "test"), root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))
	if strings.Contains(byID["1"], `"subquery"`) {
		t.Fatalf("tools/list still advertises subquery: %s", byID["1"])
	}
	if !strings.Contains(byID["2"], "not available") && !strings.Contains(byID["2"], "unknown") {
		t.Fatalf("subquery tools/call was not rejected: %s", byID["2"])
	}
}

func TestAPIListDomains(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	useLeadProfile(t)
	initGit(t, root)
	server := NewServer(root, "test")
	domains, err := apiListDomains(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(domains) != 0 {
		t.Fatalf("empty deps domains = %v", domains)
	}
	mustWrite(t, root, "ai-docs/.deps/go/README.md", "go")
	mustWrite(t, root, "ai-docs/.deps/.hidden/README.md", "hidden")
	mustWrite(t, root, "ai-docs/.deps/python/README.md", "python")
	mustWrite(t, root, "ai-docs/.deps/file.txt", "not dir")
	before := snapshotTreeForTest(t, filepath.Join(root, "ai-docs", ".deps"))

	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"api.list","arguments":{}}}` + "\n"
	var out bytes.Buffer
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	got := toolText(t, responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))["1"])
	if got != "go\npython\n" {
		t.Fatalf("api.list = %q", got)
	}
	if after := snapshotTreeForTest(t, filepath.Join(root, "ai-docs", ".deps")); !reflect.DeepEqual(after, before) {
		t.Fatalf("api.list mutated ai-docs/.deps: before=%v after=%v", before, after)
	}
}

func TestAgentBackedAPIToolsRemovedFromMCP(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	server := NewServer(root, "test")
	ordinaryToolInventory(t, server)
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"api.ask","arguments":{"prompt":"How do modules work?"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"api.ask_async","arguments":{"prompt":"How do modules work?"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"api.status","arguments":{"api_job_key":"job"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"api.result","arguments":{"api_job_key":"job"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"api.cancel","arguments":{"api_job_key":"job"}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))
	if !strings.Contains(byID["1"], "api.list") {
		t.Fatalf("tools/list missing retained api.list: %s", byID["1"])
	}
	for _, removed := range []string{"api.ask", "api.ask_async", "api.status", "api.result", "api.cancel"} {
		if strings.Contains(byID["1"], removed) {
			t.Fatalf("tools/list still advertises removed tool %s: %s", removed, byID["1"])
		}
	}
	for id := 2; id <= 6; id++ {
		line := byID[strconv.Itoa(id)]
		if !strings.Contains(line, `"code":-32602`) || !strings.Contains(line, "unknown tool") {
			t.Fatalf("removed api tool call did not fail as unknown tool: %s", line)
		}
	}
}
