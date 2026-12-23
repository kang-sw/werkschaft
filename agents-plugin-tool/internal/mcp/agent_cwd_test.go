package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// agent_cwd_test.go pins the MCP surface of the spawn cwd-mismatch warnings
// (261221 Phase 1): the runner already classifies and words the warnings
// (internal/wsagent/agent_cwd_test.go); here a real runner behind the MCP
// server proves direct and worker-forwarded agent.spawn,
// agent.spawn_playbook, and the deprecated agent.spawn_batch carry those
// warnings in JSON and as trailing text lines without disturbing the first
// line, an older daemon's omitted/empty warnings stay omitted, and the
// worker-facing schema rewrite bases cwd/worktree/system_prompt_path on the
// worker's own working directory. Category assertions use only the
// distinguishing substrings (paths, category phrase, recovery token), not
// full warning prose, so Phase 2 rewording does not churn this file.

type cwdSurfaceCase struct {
	name    string
	cwd     string // empty when omit is set
	omit    bool   // same-root: no cwd argument at all
	want    []string
	notWant []string
}

func cwdSurfaceCases(t *testing.T, root string) []cwdSurfaceCase {
	t.Helper()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := t.TempDir()
	git := t.TempDir()
	if err := os.MkdirAll(filepath.Join(git, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	resolvedRoot := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		resolvedRoot = resolved
	}
	return []cwdSurfaceCase{
		{name: "same-root omission", omit: true},
		{name: "inside root", cwd: sub, want: []string{
			"subdirectory of its session root `" + resolvedRoot + "`",
			"working directory `" + sub + "`",
		}, notWant: []string{"outside its session root", "agent.grant"}},
		{name: "external plain", cwd: plain, want: []string{
			"outside its session root `" + resolvedRoot + "`",
			"working directory `" + plain + "`",
			"agent.grant",
		}, notWant: []string{"`worktree: " + plain + "`"}},
		{name: "external checkout", cwd: git, want: []string{
			"outside its session root `" + resolvedRoot + "`",
			"`worktree: " + git + "`",
			"agent.grant",
		}},
	}
}

func (tc cwdSurfaceCase) addCwd(args map[string]any) {
	if !tc.omit {
		args["cwd"] = tc.cwd
	}
}

func assertCwdWarnings(t *testing.T, where string, warnings []string, tc cwdSurfaceCase) {
	t.Helper()
	joined := strings.Join(warnings, "\n")
	if len(tc.want) == 0 {
		if len(warnings) != 0 {
			t.Fatalf("%s: warnings = %v, want none for %s", where, warnings, tc.name)
		}
		return
	}
	if len(warnings) == 0 {
		t.Fatalf("%s: no warnings for %s, want substrings %q", where, tc.name, tc.want)
	}
	for _, want := range tc.want {
		if !strings.Contains(joined, want) {
			t.Fatalf("%s: warnings %q lack %q (%s)", where, joined, want, tc.name)
		}
	}
	for _, notWant := range tc.notWant {
		if strings.Contains(joined, notWant) {
			t.Fatalf("%s: warnings %q carry %q (%s)", where, joined, notWant, tc.name)
		}
	}
}

func assertCwdSpawnJSON(t *testing.T, raw string, tc cwdSurfaceCase) {
	t.Helper()
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("spawn JSON (%s) = %q (%v)", tc.name, raw, err)
	}
	if !strings.HasPrefix(res.Address, "id:") || res.Status == "" {
		t.Fatalf("spawn JSON (%s) = %+v", tc.name, res)
	}
	assertCwdWarnings(t, "spawn JSON", res.Warnings, tc)
	if len(tc.want) == 0 && strings.Contains(raw, `"warnings"`) {
		t.Fatalf("spawn JSON (%s) did not omit empty warnings: %s", tc.name, raw)
	}
}

// assertCwdSpawnText pins the first line's shape and that every warning is a
// trailing "warning: ..." line after it.
func assertCwdSpawnText(t *testing.T, out string, tc cwdSurfaceCase) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	first := lines[0]
	if !strings.HasPrefix(first, "spawned agent id:") || !strings.HasSuffix(first, "; its first turn runs now.") {
		t.Fatalf("spawn text (%s) first line changed: %q (full %q)", tc.name, first, out)
	}
	var warningLines []string
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "warning: ") {
			warningLines = append(warningLines, strings.TrimPrefix(line, "warning: "))
		}
	}
	assertCwdWarnings(t, "spawn text", warningLines, tc)
	if len(warningLines) > 0 {
		for _, line := range lines[len(lines)-len(warningLines):] {
			if !strings.HasPrefix(line, "warning: ") {
				t.Fatalf("spawn text (%s) warnings are not trailing lines: %q", tc.name, out)
			}
		}
	}
	if len(tc.want) == 0 && strings.Contains(out, "warning:") {
		t.Fatalf("spawn text (%s) carries a warning line: %q", tc.name, out)
	}
}

// exerciseCwdSurfaces runs one case matrix through agent.spawn (text+JSON),
// agent.spawn_playbook (text+JSON), and one deprecated agent.spawn_batch
// call carrying every case as an item. drain consumes one fake-backend
// process start per spawned child.
func exerciseCwdSurfaces(t *testing.T, cases []cwdSurfaceCase, call func(tool string, args map[string]any) string, drain func()) {
	t.Helper()
	for _, tc := range cases {
		spawnArgs := map[string]any{"prompt": "cwd case " + tc.name, "tier": "small", "authority": "read-only"}
		tc.addCwd(spawnArgs)
		assertCwdSpawnText(t, call("agent.spawn", spawnArgs), tc)
		drain()

		spawnJSONArgs := map[string]any{"prompt": "cwd case " + tc.name, "tier": "small", "authority": "read-only", "format": "json"}
		tc.addCwd(spawnJSONArgs)
		assertCwdSpawnJSON(t, call("agent.spawn", spawnJSONArgs), tc)
		drain()

		playbookArgs := map[string]any{"playbook": "code-review-lite:small", "prompt": "cwd case " + tc.name, "authority": "read-only"}
		tc.addCwd(playbookArgs)
		assertCwdSpawnText(t, call(spawnPlaybookTool, playbookArgs), tc)
		drain()

		playbookJSONArgs := map[string]any{"playbook": "code-review-lite:small", "prompt": "cwd case " + tc.name, "authority": "read-only", "format": "json"}
		tc.addCwd(playbookJSONArgs)
		assertCwdSpawnJSON(t, call(spawnPlaybookTool, playbookJSONArgs), tc)
		drain()
	}

	items := make([]any, 0, len(cases))
	for _, tc := range cases {
		item := map[string]any{"prompt": "cwd batch " + tc.name, "tier": "small", "authority": "read-only"}
		tc.addCwd(item)
		items = append(items, item)
	}
	raw := call(spawnBatchTool, map[string]any{"agents": items})
	for range cases {
		drain()
	}
	var batch wsagent.AgentBatchResult
	if err := json.Unmarshal([]byte(raw), &batch); err != nil {
		t.Fatalf("batch response = %q (%v)", raw, err)
	}
	if len(batch.Results) != len(cases) {
		t.Fatalf("batch results = %+v, want %d items", batch.Results, len(cases))
	}
	for i, tc := range cases {
		item := batch.Results[i]
		if !item.OK {
			t.Fatalf("batch item %s = %+v (raw %q)", tc.name, item, raw)
		}
		assertCwdWarnings(t, "batch item", item.Warnings, tc)
	}
	if len(cases[0].want) == 0 && !strings.Contains(raw, `"warnings"`) {
		t.Fatalf("batch response with warned items lacks warnings entirely: %s", raw)
	}
}

func TestAgentCwdDirectSurfaces(t *testing.T) {
	bf := newBatchTestFixture(t)
	f := bf.piFixture
	cases := cwdSurfaceCases(t, f.root)
	exerciseCwdSurfaces(t, cases, func(tool string, args map[string]any) string {
		return callToolWithKey(t, f.server, 90, f.key, tool, args)
	}, func() { bf.backend.next(t) })
}

func TestAgentCwdForwardedSurfaces(t *testing.T) {
	bf := newBatchTestFixture(t)
	f := bf.piFixture

	// Spawn one same-root parent and keep its token/key for the worker.
	out := callToolWithKey(t, f.server, 90, f.key, "agent.spawn", map[string]any{
		"prompt": "cwd parent", "tier": "small", "authority": "read-only",
	})
	assertCwdSpawnText(t, out, cwdSurfaceCase{name: "parent"})
	parent := bf.backend.next(t)
	// First line: "spawned agent id:<id> (<status>); ..." — take the id token.
	idToken := strings.Fields(strings.TrimPrefix(out, "spawned agent "))[0]
	record, ok := bf.runner.RecordByReplyID(strings.TrimPrefix(idToken, "id:"))
	if !ok {
		t.Fatalf("parent record for %s not found (out %q)", idToken, out)
	}
	if record.WSKey != parent.key || parent.token == "" {
		t.Fatalf("parent key/token = %q/%q, record key %q", parent.key, parent.token, record.WSKey)
	}

	worker := NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Harness: wsagent.BackendClaude, CallerBinding: bf.runner,
		Env: append(os.Environ(), wsagent.EnvPiToken+"="+parent.token, wsagent.EnvPiEndpoint+"="+bf.daemon.URL, envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ",")),
	})
	t.Cleanup(worker.Close)

	cases := cwdSurfaceCases(t, f.root)
	exerciseCwdSurfaces(t, cases, func(tool string, args map[string]any) string {
		return callToolWithKey(t, worker, 90, record.WSKey, tool, args)
	}, func() { bf.backend.next(t) })
}

// TestAgentCwdForwardedOlderServerWarnings: a daemon that predates the
// warnings field (omitted) or sends an empty array decodes to no warnings in
// both formats, on spawn, playbook, and batch; a daemon that sends warnings
// keeps them through the same forwarded path.
func TestAgentCwdForwardedOlderServerWarnings(t *testing.T) {
	setupMailboxTestEnv(t)
	var mu sync.Mutex
	bodies := map[string]string{}
	setBodies := func(spawnBody, playbookBody, batchBody string) {
		mu.Lock()
		defer mu.Unlock()
		bodies["agent.spawn"], bodies[spawnPlaybookTool], bodies[spawnBatchTool] = spawnBody, playbookBody, batchBody
	}
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		op := r.URL.Path[len(wsagent.RoutePrefix+"/by-token/"):]
		mu.Lock()
		body, ok := bodies[op]
		mu.Unlock()
		if op == "agent.tiers" {
			body, ok = `{"harness":"claude"}`, true
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer daemon.Close()

	root := t.TempDir()
	initGit(t, root)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: append(os.Environ(),
		wsagent.EnvPiToken+"=tok123", wsagent.EnvPiEndpoint+"="+daemon.URL,
		envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","))})
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	spawnText := func() string {
		return callToolWithKey(t, s, 1, key, "agent.spawn", map[string]any{"prompt": "x", "tier": "small", "authority": "read-only"})
	}
	spawnJSON := func() string {
		return callToolWithKey(t, s, 2, key, "agent.spawn", map[string]any{"prompt": "x", "tier": "small", "authority": "read-only", "format": "json"})
	}
	playbookText := func() string {
		return callToolWithKey(t, s, 3, key, spawnPlaybookTool, map[string]any{"playbook": "probe:small", "prompt": "x"})
	}
	playbookJSON := func() string {
		return callToolWithKey(t, s, 4, key, spawnPlaybookTool, map[string]any{"playbook": "probe:small", "prompt": "x", "format": "json"})
	}
	batchCall := func() (string, wsagent.AgentBatchResult) {
		raw := callToolWithKey(t, s, 5, key, spawnBatchTool, map[string]any{
			"agents": []any{map[string]any{"prompt": "x", "tier": "small", "authority": "read-only"}},
		})
		var batch wsagent.AgentBatchResult
		if err := json.Unmarshal([]byte(raw), &batch); err != nil {
			t.Fatalf("batch = %q (%v)", raw, err)
		}
		return raw, batch
	}

	none := cwdSurfaceCase{name: "older daemon"}
	for _, phase := range []struct {
		name                   string
		spawn, playbook, batch string
		want                   cwdSurfaceCase
	}{
		{"omitted", `{"address":"id:old1","status":"starting"}`,
			`{"address":"id:old1","status":"starting"}`,
			`{"results":[{"ok":true,"id":"old1","address":"id:old1","status":"starting"}]}`, none},
		{"empty array", `{"address":"id:old1","status":"starting","warnings":[]}`,
			`{"address":"id:old1","status":"starting","warnings":[]}`,
			`{"results":[{"ok":true,"id":"old1","address":"id:old1","status":"starting","warnings":[]}]}`, none},
		{"present", `{"address":"id:old1","status":"starting","warnings":["sentinel warning"]}`,
			`{"address":"id:old1","status":"starting","warnings":["sentinel warning"]}`,
			`{"results":[{"ok":true,"id":"old1","address":"id:old1","status":"starting","warnings":["sentinel warning"]}]}`,
			cwdSurfaceCase{name: "sentinel daemon", want: []string{"sentinel warning"}}},
	} {
		t.Run(phase.name, func(t *testing.T) {
			setBodies(phase.spawn, phase.playbook, phase.batch)
			assertCwdSpawnText(t, spawnText(), phase.want)
			assertCwdSpawnJSON(t, spawnJSON(), phase.want)
			assertCwdSpawnText(t, playbookText(), phase.want)
			assertCwdSpawnJSON(t, playbookJSON(), phase.want)
			raw, batch := batchCall()
			if len(batch.Results) != 1 || !batch.Results[0].OK {
				t.Fatalf("batch = %+v (raw %q)", batch, raw)
			}
			assertCwdWarnings(t, "forwarded batch", batch.Results[0].Warnings, phase.want)
			if len(phase.want.want) == 0 && strings.Contains(raw, `"warnings"`) {
				t.Fatalf("batch response did not omit empty warnings: %s", raw)
			}
		})
	}
}

// TestAgentCwdWorkerSchemaRelativeBase pins the live worker-facing schema
// transformation: for agent.spawn and agent.spawn_playbook, cwd, worktree,
// and (spawn only) system_prompt_path read as relative to the worker's own
// working directory. Only that relative-base phrase is pinned verbatim.
func TestAgentCwdWorkerSchemaRelativeBase(t *testing.T) {
	find := func(name string) map[string]any {
		t.Helper()
		for _, tool := range tools() {
			if tool["name"] == name {
				return tool
			}
		}
		t.Fatalf("live schema lacks %s", name)
		return nil
	}
	desc := func(tool map[string]any, arg string) string {
		t.Helper()
		schema, _ := tool["inputSchema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		switch p := props[arg].(type) {
		case map[string]string:
			return p["description"]
		case map[string]any:
			text, _ := p["description"].(string)
			return text
		default:
			t.Fatalf("%s property %s has type %T", tool["name"], arg, props[arg])
			return ""
		}
	}
	const relativeBase = "relative to your own working directory"
	for _, tc := range []struct {
		tool string
		args []string
	}{
		{"agent.spawn", []string{"cwd", "worktree", "system_prompt_path"}},
		{spawnPlaybookTool, []string{"cwd", "worktree"}},
	} {
		worker := agentWorkerTool(find(tc.tool))
		for _, arg := range tc.args {
			text := desc(worker, arg)
			lower := strings.ToLower(text)
			if !strings.Contains(lower, relativeBase) {
				t.Errorf("%s %s worker description lacks %q: %q", tc.tool, arg, relativeBase, text)
			}
			for _, stale := range []string{"session's root", "session root", "root-relative"} {
				if strings.Contains(lower, stale) {
					t.Errorf("%s %s worker description still reads as a lead's (%q): %q", tc.tool, arg, stale, text)
				}
			}
		}
	}
}
