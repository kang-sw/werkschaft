package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

// fakeAgentSide is fakePiAgents' agent.* side: it records each caller and
// spawn request and answers with what the test set.
type fakeAgentSide struct {
	callers   []wsagent.AgentCaller
	requests  []wsagent.AgentSpawnRequest
	addresses []string
	err       error
	children  []wsagent.AgentChild
	tiers     wsagent.AgentTiers
	returned  []string
}

func (f *fakePiAgents) record(caller wsagent.AgentCaller) {
	f.mu.Lock()
	f.agent.callers = append(f.agent.callers, caller)
	f.mu.Unlock()
}

func (f *fakePiAgents) AgentSpawnBatch(wsagent.AgentCaller, wsagent.AgentBatchRequest, wsagent.AgentPlaybookRenderer) (wsagent.AgentBatchResult, error) {
	return wsagent.AgentBatchResult{}, nil
}

func (f *fakePiAgents) AgentCollectionRelease(wsagent.AgentCaller, string) error { return nil }

func (f *fakePiAgents) AgentSpawnPlaybook(wsagent.AgentCaller, wsagent.AgentPlaybookSpawnRequest, wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	return wsagent.AgentSpawnResult{}, errors.New("unexpected playbook spawn")
}

func (f *fakePiAgents) AgentSpawn(caller wsagent.AgentCaller, req wsagent.AgentSpawnRequest) (wsagent.AgentSpawnResult, error) {
	f.record(caller)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.agent.requests = append(f.agent.requests, req)
	if f.agent.err != nil {
		return wsagent.AgentSpawnResult{}, f.agent.err
	}
	return wsagent.AgentSpawnResult{Address: "id:kid1", Status: wsagent.AgentStarting}, nil
}

func (f *fakePiAgents) AgentInterrupt(caller wsagent.AgentCaller, address string) (wsagent.AgentInterruptResult, error) {
	f.record(caller)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.agent.addresses = append(f.agent.addresses, address)
	if f.agent.err != nil {
		return wsagent.AgentInterruptResult{}, f.agent.err
	}
	return wsagent.AgentInterruptResult{Address: address, Status: wsagent.AgentIdle, Returned: f.agent.returned}, nil
}

func (f *fakePiAgents) AgentList(caller wsagent.AgentCaller) []wsagent.AgentChild {
	f.record(caller)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.agent.children
}

func (f *fakePiAgents) AgentTiers(caller wsagent.AgentCaller) (wsagent.AgentTiers, error) {
	f.record(caller)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.agent.tiers, f.agent.err
}

var agentToolNames = []string{"agent.grant", "agent.interrupt", "agent.list", "agent.revoke", "agent.spawn", "agent.spawn_playbook", "agent.tiers"}

func listedAgentTools(s *Server) []string {
	var out []string
	for _, tool := range s.filteredTools() {
		if name, _ := tool["name"].(string); isAgentTool(name) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// agentLeadFixture is a lead session on a Claude-hosted server over agents
// (nil: no runner).
func agentLeadFixture(t *testing.T, manifests string, agents AgentHost) piFixture {
	t.Helper()
	setupMailboxTestEnv(t)
	t.Setenv(envConfigManifests, manifests)
	root := t.TempDir()
	initGit(t, root)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: agents, Harness: "claude"})
	t.Cleanup(s.Close)
	return piFixture{root: root, key: mailboxLogin(t, s, 1, root), server: s}
}

// TestAgentToolsListedWhereARunnerAnswers: a lead server lists the agent.*
// tools with the daemon's runner, whatever dashboard.pi_spawn_enabled and
// the Pi install say, and in the agentless product mode too; without a
// runner (or a token) it lists none, and a call refuses naming why.
func TestAgentToolsListedWhereARunnerAnswers(t *testing.T) {

	wsflow := dashboardPackages[1]
	for _, tc := range []struct {
		name      string
		manifests string
		noAgent   bool
		agents    bool
	}{
		{name: "ws runner", manifests: wsManifests(), agents: true},
		{name: "wsflow runner, pi knob off", manifests: wsflow.own + ";" + wsflow.dashboard, agents: true},
		{name: "agentless mode runner", manifests: wsflow.own + ";" + wsflow.dashboard, noAgent: true, agents: true},
		{name: "no runner", manifests: wsManifests()},
		{name: "agentless mode no runner", manifests: wsManifests(), noAgent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.noAgent {
				t.Setenv(envNoAgent, "1")
			}
			var agents AgentHost
			if tc.agents {
				agents = newFakePiAgents()
			}
			f := agentLeadFixture(t, tc.manifests, agents)
			listed := listedAgentTools(f.server)
			if !tc.agents {
				if len(listed) != 0 {
					t.Fatalf("no runner lists no agent.* tool: %v", listed)
				}
				if out := callToolWithKey(t, f.server, 2, f.key, "agent.list", nil); !strings.Contains(out, "agent.list: spawned agents run in the dashboard daemon's agent runner") {
					t.Fatalf("a call without a runner refuses naming why: %q", out)
				}
				return
			}
			if strings.Join(listed, ",") != strings.Join(agentToolNames, ",") {
				t.Fatalf("listed agent tools = %v, want %v", listed, agentToolNames)
			}
			if out := callToolWithKey(t, f.server, 2, f.key, "agent.list", nil); out != "no child agents\n" {
				t.Fatalf("agent.list = %q", out)
			}
		})
	}
}

func TestAgentToolsAreLeadOnlyToAKey(t *testing.T) {
	f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
	for _, name := range append(slices.Clone(agentToolNames), spawnBatchTool, collectionReleaseTool) {
		if !isLeadOnlyTool(name) {
			t.Fatalf("%s is lead-only to a key", name)
		}
	}
	delegate, err := f.server.sessions.mint(f.root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	if raw := callToolOnce(t, f.server, 2, "agent.list", map[string]any{"session_key": delegate}); !strings.Contains(raw, "tool not available in current") {
		t.Fatalf("a delegate key without a token is refused: %s", raw)
	}
}

// TestAgentLeadPassesItsCallerAndMapsErrors: a lead's agent.* calls reach
// the runner with the lead as caller (its reply-id as parent, its root,
// its harness, its config), and the runner's answers and refusals come
// back as text or JSON.
func TestAgentLeadPassesItsCallerAndMapsErrors(t *testing.T) {
	agents := newFakePiAgents()
	f := agentLeadFixture(t, wsManifests(), agents)
	root, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		t.Fatal(err)
	}

	args := map[string]any{"prompt": "Fix it\nthen report", "tier": "pi.small", "authority": "read-only", "system_prompt_path": "p.md", "worktree": "wt", "label": "fixer"}
	out := callToolWithKey(t, f.server, 2, f.key, "agent.spawn", args)
	for _, want := range []string{"spawned agent id:kid1 (starting)", "completion mail", "final text (or (no final message) if empty) on success with no pending work", "explicit failed/interrupted notice even with pending work", `mailbox.send(to: "id:kid1")`} {
		if !strings.Contains(out, want) {
			t.Fatalf("agent.spawn lacks %q: %q", want, out)
		}
	}
	caller := agents.agent.callers[0]
	want := wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(f.key)}
	if caller.Parent != want || caller.Root != root || caller.WorkDir != "" || caller.Harness != "claude" ||
		caller.Config.RepoRoot != root || caller.Config.ConfigHome != os.Getenv(wsconfig.EnvConfigHome) {
		t.Fatalf("caller = %+v", caller)
	}
	if req := agents.agent.requests[0]; req != (wsagent.AgentSpawnRequest{Prompt: "Fix it\nthen report", Tier: "pi-rpc.small", Authority: "read-only", SystemPromptPath: "p.md", Worktree: "wt", Label: "fixer"}) {
		t.Fatalf("request = %+v", req)
	}
	raw := callToolWithKey(t, f.server, 3, f.key, "agent.spawn", map[string]any{"prompt": "x", "tier": "small", "authority": "full", "system_prompt": "be brief", "cwd": "sub", "format": "json"})
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address != "id:kid1" || res.Status != wsagent.AgentStarting {
		t.Fatalf("agent.spawn json = %q (%v)", raw, err)
	}
	if req := agents.agent.requests[1]; req.SystemPrompt != "be brief" || req.Cwd != "sub" || req.Authority != "full" {
		t.Fatalf("request = %+v", req)
	}
	if raw := callToolOnce(t, f.server, 4, "agent.spawn", map[string]any{"session_key": f.key, "prompt": "x", "tier": "small"}); !strings.Contains(raw, "authority") {
		t.Fatalf("authority is a required argument: %s", raw)
	}

	agents.agent.err = errors.New(`agent.spawn: authority full is above this session's own level workdir-write, which caps its children; pick workdir-write or lower`)
	if out := callToolWithKey(t, f.server, 5, f.key, "agent.spawn", map[string]any{"prompt": "x", "tier": "small", "authority": "full"}); out != agents.agent.err.Error() {
		t.Fatalf("a runner refusal is passed through once: %q", out)
	}
	agents.agent.err = errors.New("agent.interrupt: id:other is not an agent this session spawned (agent.list lists them)")
	if out := callToolWithKey(t, f.server, 6, f.key, "agent.interrupt", map[string]any{"address": "id:other"}); out != agents.agent.err.Error() {
		t.Fatalf("an ownership error surfaces: %q", out)
	}
	agents.agent.err = errors.New("tiers unreadable")
	if out := callToolWithKey(t, f.server, 7, f.key, "agent.tiers", nil); out != "agent.tiers: tiers unreadable" {
		t.Fatalf("an unprefixed error is named by the tool: %q", out)
	}
	agents.agent.err = nil

	agents.agent.returned = []string{"second\nmessage"}
	if out := callToolWithKey(t, f.server, 8, f.key, "agent.interrupt", map[string]any{"address": "id:kid1"}); !strings.Contains(out, "interrupted agent id:kid1 (idle); it stays") || !strings.Contains(out, "- second message") {
		t.Fatalf("agent.interrupt = %q", out)
	}
	if got := agents.agent.addresses; len(got) != 2 || got[1] != "id:kid1" {
		t.Fatalf("addresses = %v", got)
	}

	agents.agent.children = []wsagent.AgentChild{{Address: "id:kid1", Label: "fixer", Tier: "pi.small", Authority: wsagent.PermissionReadOnly, State: wsagent.AgentWaiting, Model: "m", Effort: "low", Cwd: root}}
	if out := callToolWithKey(t, f.server, 9, f.key, "agent.list", map[string]any{"full": true}); !strings.Contains(out, "id:kid1  waiting  pi.small  read-only  m/low  "+root+`  "fixer"`) || strings.Contains(out, "last report:") {
		t.Fatalf("agent.list = %q", out)
	}
	agents.agent.tiers = wsagent.AgentTiers{Harness: "claude", Native: []wsagent.AgentTierEntry{{Tier: "small", Model: "haiku"}},
		Ext:     []wsagent.AgentTierEntry{{Tier: "pi.small", Model: "luna", Effort: "high"}},
		Aliases: []wsagent.AgentAliasEntry{{Alias: "mockup", Target: "pi.large", Error: `tier "large" is not set for pi`}}}
	out = callToolWithKey(t, f.server, 10, f.key, "agent.tiers", nil)
	for _, want := range []string{"native (bare tiers on this session's harness, claude):\n  small: haiku/-", "  pi.small: luna/high", `mockup -> pi.large: not spawnable now: tier "large" is not set for pi`} {
		if !strings.Contains(out, want) {
			t.Fatalf("agent.tiers lacks %q: %q", want, out)
		}
	}
	for _, c := range agents.agent.callers {
		if c.Parent != want {
			t.Fatalf("every call's caller is the lead: %+v", c)
		}
	}
}

// fakeAgentRoute is the daemon's token route for the agent.* ops.
type fakeAgentRoute struct {
	mu       sync.Mutex
	calls    []fakeTokenCall
	children []wsagent.AgentChild
}

func (f *fakeAgentRoute) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.calls = append(f.calls, fakeTokenCall{path: r.URL.Path, auth: r.Header.Get("Authorization"), body: body})
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer tok123" {
		http.Error(w, "the capability token is not valid", http.StatusUnauthorized)
		return
	}
	answer := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch strings.TrimPrefix(r.URL.Path, wsagent.RoutePrefix+"/by-token/") {
	case "agent.spawn":
		answer(http.StatusCreated, wsagent.AgentSpawnResult{Address: "id:kid9", Status: wsagent.AgentStarting})
	case "agent.interrupt":
		if body["address"] != "id:kid9" {
			http.Error(w, "agent.interrupt: "+body["address"].(string)+" is not an agent this session spawned (agent.list lists them)", http.StatusNotFound)
			return
		}
		answer(http.StatusOK, wsagent.AgentInterruptResult{Address: "id:kid9", Status: wsagent.AgentIdle, Returned: []string{}})
	case "agent.list":
		answer(http.StatusOK, map[string]any{"agents": f.children})
	case "agent.tiers":
		answer(http.StatusOK, wsagent.AgentTiers{Harness: "pi", Native: []wsagent.AgentTierEntry{{Tier: "small", Model: "luna"}}})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAgentRoute) last() fakeTokenCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

// TestAgentWorkerForwardsOnItsToken: a spawned agent's ws-mcp (no runner,
// a delegate key, its loadout as the allowlist) lists the agent.* tools
// in a worker's words and forwards each call to the token route on its
// token; a daemon refusal reaches it as is.
func TestAgentWorkerForwardsOnItsToken(t *testing.T) {
	setupMailboxTestEnv(t)
	route := &fakeAgentRoute{children: []wsagent.AgentChild{
		{Address: "id:kid9", State: wsagent.AgentRunning, Tier: "pi.small"},
		{Address: "id:pending", State: wsagent.AgentWaiting, Tier: "pi.small", Activity: &wsagent.AgentChildActivity{AwaitingReport: true}},
		{Address: "id:idle", State: wsagent.AgentWaiting, Tier: "pi.small", CreatedAt: "2026-01-01T00:00:00Z"},
	}}
	daemon := httptest.NewServer(route)
	defer daemon.Close()
	root := t.TempDir()
	initGit(t, root)

	// A worker restricted to mailbox tools cannot list agent.* tools.
	t.Setenv(wsagent.EnvPiToken, "tok123")
	t.Setenv(wsagent.EnvPiEndpoint, daemon.URL+"/")
	t.Setenv(envAllowedTools, "mailbox.send")
	other := NewServer(root, "test")
	defer other.Close()
	if got := listedAgentTools(other); len(got) != 0 {
		t.Fatalf("an allowlist without agent.* lists none: %v", got)
	}

	t.Setenv(envAllowedTools, strings.Join(wsagent.AgentWSTools, ","))
	s := NewServer(root, "test")
	defer s.Close()
	key, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := listedAgentTools(s); strings.Join(got, ",") != strings.Join(agentToolNames, ",") {
		t.Fatalf("listed = %v", got)
	}
	for _, tool := range s.filteredTools() {
		name, _ := tool["name"].(string)
		if !isAgentTool(name) {
			continue
		}
		desc, _ := tool["description"].(string)
		if strings.Contains(desc, "this session") || strings.Contains(desc, "pi.send") || strings.Contains(desc, "mailbox:") {
			t.Fatalf("%s reads as a lead's: %q", name, desc)
		}
		props, _ := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		if k := props["session_key"].(map[string]string)["description"]; !strings.Contains(k, "Your own ws session key") {
			t.Fatalf("%s session_key reads as a lead's: %q", name, k)
		}
		if name == "agent.spawn" {
			if cwd := props["cwd"].(map[string]string)["description"]; !strings.Contains(cwd, "relative to your own working directory") {
				t.Fatalf("agent.spawn cwd reads as a lead's: %q", cwd)
			}
		}
	}

	out := callToolWithKey(t, s, 2, key, "agent.spawn", map[string]any{"prompt": "sub task", "tier": "small", "authority": "read-only", "system_prompt": "sys", "cwd": "sub", "label": "sub"})
	if !strings.Contains(out, "spawned agent id:kid9 (starting)") || !strings.Contains(out, "completion mail") || !strings.Contains(out, "steered into your running turn") || !strings.Contains(out, "Your own successful turn-end mail is suppressed while you have open children or other pending work") || !strings.Contains(out, "failed/interrupted notices still arrive") || !strings.Contains(out, "final text (or (no final message) if empty) on success with no pending work") || !strings.Contains(out, "explicit failed/interrupted notice even with pending work") || !strings.Contains(out, `mailbox.send(to: "id:kid9")`) || strings.Contains(out, "pi.send") {
		t.Fatalf("agent.spawn = %q", out)
	}
	call := route.last()
	if call.path != wsagent.RoutePrefix+"/by-token/agent.spawn" || call.auth != "Bearer tok123" || call.body["prompt"] != "sub task" || call.body["tier"] != "small" ||
		call.body["authority"] != "read-only" || call.body["system_prompt"] != "sys" || call.body["cwd"] != "sub" || call.body["label"] != "sub" {
		t.Fatalf("forwarded spawn = %+v", call)
	}
	if out := callToolWithKey(t, s, 3, key, "agent.interrupt", map[string]any{"address": "id:nope"}); out != "agent.interrupt: id:nope is not an agent this session spawned (agent.list lists them)" {
		t.Fatalf("an ownership refusal reaches the worker once: %q", out)
	}
	if out := callToolWithKey(t, s, 4, key, "agent.interrupt", map[string]any{"address": "id:kid9"}); !strings.Contains(out, "interrupted agent id:kid9 (idle)") || route.last().path != wsagent.RoutePrefix+"/by-token/agent.interrupt" {
		t.Fatalf("agent.interrupt = %q", out)
	}
	if out := callToolWithKey(t, s, 5, key, "agent.list", nil); !strings.Contains(out, "id:kid9  running  pi.small") ||
		!strings.Contains(out, "id:pending  waiting  pi.small") || !strings.HasSuffix(out, "id:idle\n") {
		t.Fatalf("agent.list = %q", out)
	}
	if out := callToolWithKey(t, s, 51, key, "agent.list", map[string]any{"full": true}); !strings.Contains(out, "id:idle  waiting  pi.small") || len(route.last().body) != 0 {
		t.Fatalf("agent.list full = %q, token body = %v", out, route.last().body)
	}
	if out := callToolWithKey(t, s, 6, key, "agent.tiers", map[string]any{"format": "json"}); !strings.Contains(out, `"harness":"pi"`) || route.last().path != wsagent.RoutePrefix+"/by-token/agent.tiers" {
		t.Fatalf("agent.tiers = %q", out)
	}
	// The token authorizes agent.* alone: a lead-only tool stays refused.
	if raw := callToolOnce(t, s, 7, "workflow_state", map[string]any{"session_key": key}); !strings.Contains(raw, "tool not available in current") {
		t.Fatalf("a lead-only tool with a token: %s", raw)
	}
}

func TestAgentForwardSessionKeyDoesNotSelectCompletionParent(t *testing.T) {
	setupMailboxTestEnv(t)
	route := &fakeAgentRoute{}
	daemon := httptest.NewServer(route)
	defer daemon.Close()
	t.Setenv(wsagent.EnvPiToken, "tok123")
	t.Setenv(wsagent.EnvPiEndpoint, daemon.URL+"/")
	t.Setenv(envAllowedTools, strings.Join(wsagent.AgentWSTools, ","))
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	defer s.Close()
	key, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	if out := callToolWithKey(t, s, 1, key, "agent.spawn", map[string]any{"prompt": "child", "tier": "small", "authority": "read-only"}); !strings.Contains(out, "id:kid9") {
		t.Fatalf("agent.spawn = %q", out)
	}
	call := route.last()
	if _, forwarded := call.body["session_key"]; forwarded {
		t.Fatalf("the worker session key was forwarded as completion-routing input: %+v", call.body)
	}
	if call.body["prompt"] != "child" || call.body["tier"] != "small" || call.body["authority"] != "read-only" {
		t.Fatalf("forwarded spawn lost its token-scoped request: %+v", call.body)
	}
}

// TestAgentWSToolsIncludeReviewLedgerToolsUnderReadOnlyGate proves every
// agent.spawn backend advertises the review ledger tools from its common
// loadout, while the spawned authority still controls their write paths.
func TestAgentWSToolsIncludeReviewLedgerToolsUnderReadOnlyGate(t *testing.T) {
	setupMailboxTestEnv(t)
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendWerk, wsagent.BackendAgy, wsagent.BackendCodex} {
		t.Run("lists/"+backend, func(t *testing.T) {
			var profile wsagent.Profile
			raw := wsagent.BuiltinProfiles()[wsagent.ProfilePrefix+wsagent.AgentWorkerProfile(backend)]
			if err := json.Unmarshal(raw, &profile); err != nil {
				t.Fatalf("unmarshal %s worker profile: %v", backend, err)
			}
			env := append(os.Environ(), envAllowedTools+"="+strings.Join(profile.WSTools, ","))
			// Pin wsflow: review.* are preexisting wsflow tools, and this
			// plain-TempDir fixture must not fall back to Vanilla hiding.
			s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Env: env, WorkflowMode: wsflowmode.ModeWSFlow})
			defer s.Close()
			listed := map[string]bool{}
			for _, tool := range s.filteredTools() {
				listed[tool["name"].(string)] = true
			}
			for _, name := range []string{"review.marker", "review.stamp"} {
				if !listed[name] {
					t.Errorf("%s worker tools/list lacks %s; ws_tools=%v", backend, name, profile.WSTools)
				}
			}
		})
	}

	newWorkerServer := func(t *testing.T, level wsagent.PermissionLevel) (*Server, string, string) {
		t.Helper()
		root := t.TempDir()
		initGit(t, root)
		// review.stamp is intentionally restricted to the configured track;
		// make this generic worker-tools fixture explicit about the branch it
		// initialized so the permission test remains focused on tool exposure.
		if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# AGENTS.md\n\n## Workflow\n\n### Review Policy\nreview-track: "+headBranch(t, root)+"\n"), 0o644); err != nil {
			t.Fatalf("write review-track fixture policy: %v", err)
		}
		env := append(os.Environ(),
			envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","),
			wsagent.EnvPermissionLevel+"="+string(level),
		)
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
		key, err := s.sessions.mint(root, roleDelegate, "")
		if err != nil {
			s.Close()
			t.Fatal(err)
		}
		return s, key, root
	}

	t.Run("workdir-write-calls-both", func(t *testing.T) {
		s, key, root := newWorkerServer(t, wsagent.PermissionWorkdirWrite)
		defer s.Close()
		runGit(t, root, "add", "AGENTS.md")
		runGit(t, root, "commit", "-m", "seed review permission fixture")
		head := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
		if out := callToolWithKey(t, s, 1, key, "review.marker", nil); strings.Contains(out, "permission denied") || !strings.Contains(out, "review ledger has no entry yet") {
			t.Fatalf("workdir-write review.marker = %q", out)
		}
		if out := callToolWithKey(t, s, 2, key, "review.stamp", map[string]any{"base": head, "head": head, "verdict": "pass"}); !strings.Contains(out, "stamped review ledger") {
			t.Fatalf("workdir-write review.stamp = %q", out)
		}
		if out := callToolWithKey(t, s, 3, key, "review.marker", nil); !strings.Contains(out, head+".."+head+": pass") {
			t.Fatalf("workdir-write review.marker after stamp = %q", out)
		}
	})

	t.Run("read-only-gate", func(t *testing.T) {
		s, key, root := newWorkerServer(t, wsagent.PermissionReadOnly)
		defer s.Close()
		if out := callToolWithKey(t, s, 1, key, "review.marker", nil); strings.Contains(out, "permission denied") || !strings.Contains(out, "review ledger has no entry yet") {
			t.Fatalf("read-only review.marker = %q", out)
		}
		if out := callToolWithKey(t, s, 2, key, "review.marker", map[string]any{"bootstrap": true}); !strings.Contains(out, "permission denied") {
			t.Fatalf("read-only review.marker(bootstrap:true) = %q", out)
		}
		if out := callToolWithKey(t, s, 3, key, "review.stamp", map[string]any{"base": "abcdef0", "head": "abcdef1", "verdict": "pass"}); !strings.Contains(out, "permission denied") {
			t.Fatalf("read-only review.stamp = %q", out)
		}
		if _, err := os.Stat(filepath.Join(root, "ai-docs", ".review-ledger.md")); !os.IsNotExist(err) {
			t.Fatalf("read-only review calls touched review ledger: stat err = %v", err)
		}
	})
}

// TestAgentChildSageToolsFollowKeyScope: a spawned ticket-handler lists the
// sage gate and stamp (AgentWSTools) and runs them with the lead-scoped key its
// worker-role playbook.render minted into its prompt, while a delegate-scoped
// key (what an implementer or reviewer prompt carries, and the agent key itself)
// stays refused for the stamp and a read-only authority refuses both whatever
// the key's scope.
func TestAgentChildSageToolsFollowKeyScope(t *testing.T) {
	setupMailboxTestEnv(t)
	const stem = "260101-feat-sr"
	ticketRel := filepath.Join("ai-docs", "tickets", "todo", stem+".md")
	newChildServer := func(t *testing.T, level wsagent.PermissionLevel) (*Server, string) {
		t.Helper()
		root := t.TempDir()
		mustWrite(t, root, ticketRel,
			"---\ntitle: Sage\nsage-review-design: required\n---\n\n## Route Facts\n\n| fact | value |\n|---|---|\n| scope.span | single-file |\n\nBody.\n")
		initGit(t, root)
		env := append(os.Environ(),
			envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","),
			wsagent.EnvPermissionLevel+"="+string(level),
		)
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
		t.Cleanup(s.Close)
		return s, root
	}
	stampArgs := func(key string) map[string]any {
		return map[string]any{
			"session_key": key,
			"stem":        stem,
			"stage":       "design",
			"verdicts":    []any{map[string]any{"reviewer": "design", "verdict": "pass"}},
		}
	}
	gateArgs := func(key string) map[string]any {
		return map[string]any{"session_key": key, "stem": stem, "landing": "ready"}
	}

	t.Run("listed", func(t *testing.T) {
		s, _ := newChildServer(t, wsagent.PermissionWorkdirWrite)
		listed := map[string]bool{}
		for _, tool := range s.filteredTools() {
			listed[tool["name"].(string)] = true
		}
		for _, name := range []string{"tickets.sage_gate", "tickets.sage_stamp"} {
			if !listed[name] {
				t.Errorf("an agent child's tools/list lacks %s", name)
			}
		}
	})

	t.Run("lead-scoped key stamps", func(t *testing.T) {
		s, root := newChildServer(t, wsagent.PermissionWorkdirWrite)
		key, err := s.sessions.mint(root, roleLead, "parent-key")
		if err != nil {
			t.Fatal(err)
		}
		if out := callToolWithKey(t, s, 1, key, "tickets.sage_gate", gateArgs(key)); strings.Contains(out, "permission denied") || strings.Contains(out, "tool not available") {
			t.Fatalf("lead-scoped sage_gate was refused: %s", out)
		}
		out := callToolWithKey(t, s, 2, key, "tickets.sage_stamp", stampArgs(key))
		if !strings.Contains(out, "verdict: pass") || !strings.Contains(out, "sage-review-design: completed") {
			t.Fatalf("lead-scoped sage_stamp = %s", out)
		}
	})

	t.Run("delegate-scoped key refused for stamp", func(t *testing.T) {
		s, root := newChildServer(t, wsagent.PermissionWorkdirWrite)
		key, err := s.sessions.mint(root, roleDelegate, "")
		if err != nil {
			t.Fatal(err)
		}
		raw := callToolOnce(t, s, 1, "tickets.sage_stamp", stampArgs(key))
		if !strings.Contains(raw, "tool not available in current") {
			t.Fatalf("delegate-scoped sage_stamp = %s", raw)
		}
		for _, want := range []string{"this key is delegate-scoped", "lead-only tool needs the lead-scoped key a worker-role playbook.render spliced into your prompt"} {
			if !strings.Contains(raw, want) {
				t.Fatalf("delegate-scoped sage_stamp refusal lacks %q: %s", want, raw)
			}
		}
		body, err := os.ReadFile(filepath.Join(root, ticketRel))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "sage-review-design: completed") {
			t.Fatalf("refused delegate stamp wrote posture:\n%s", body)
		}
	})

	t.Run("read-only refuses both", func(t *testing.T) {
		s, root := newChildServer(t, wsagent.PermissionReadOnly)
		key, err := s.sessions.mint(root, roleLead, "parent-key")
		if err != nil {
			t.Fatal(err)
		}
		for tool, args := range map[string]map[string]any{"tickets.sage_gate": gateArgs(key), "tickets.sage_stamp": stampArgs(key)} {
			if out := callToolWithKey(t, s, 1, key, tool, args); !strings.Contains(out, "permission denied") {
				t.Fatalf("read-only %s = %s", tool, out)
			}
		}
		body, err := os.ReadFile(filepath.Join(root, ticketRel))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "sage-review-design: completed") {
			t.Fatalf("read-only calls wrote posture:\n%s", body)
		}
	})
}

// TestReadOnlyAgentRefusesMutatingTools: a read-only agent's ws-mcp, from
// its process env or a hosted session's hello env, refuses the loadout's
// mutating tools naming the level; mailbox.send and every tool of a
// workdir-write or full agent pass the gate.
func TestReadOnlyAgentRefusesMutatingTools(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	mutating := []string{"git.commit", "tickets.create_empty", "tickets.acquire", "tickets.release", "tickets.close", "tickets.move", "review.stamp", "tickets.sage_gate", "tickets.sage_stamp", "worktree.acquire", "worktree.release"}
	servers := map[string]func(t *testing.T, level string) *Server{
		"process env": func(t *testing.T, level string) *Server {
			t.Setenv(wsagent.EnvPermissionLevel, level)
			return NewServer(root, "test")
		},
		"hosted env": func(t *testing.T, level string) *Server {
			t.Setenv(wsagent.EnvPermissionLevel, "")
			return NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: append(os.Environ(), wsagent.EnvPermissionLevel+"="+level)})
		},
	}
	for name, build := range servers {
		t.Run(name, func(t *testing.T) {
			for _, level := range []string{"read-only", "workdir-write", "full", ""} {
				s := build(t, level)
				for _, tool := range append(mutating, "mailbox.send", "git.status") {
					raw := callToolOnce(t, s, 1, tool, map[string]any{"session_key": "k"})
					refused := strings.Contains(raw, "permission denied")
					if want := level == "read-only" && tool != "mailbox.send" && tool != "git.status"; refused != want {
						t.Fatalf("%s at %q: refused %v, want %v: %s", tool, level, refused, want, raw)
					}
					if refused && (!strings.Contains(raw, "authority read-only") || !strings.Contains(raw, "the session that spawned it chose") || !strings.Contains(raw, `"isError":true`)) {
						t.Fatalf("%s refusal names the level and its chooser: %s", tool, raw)
					}
				}
				bootRaw := callToolOnce(t, s, 2, "review.marker", map[string]any{"session_key": "k", "bootstrap": true})
				if refused, want := strings.Contains(bootRaw, "permission denied"), level == "read-only"; refused != want {
					t.Fatalf("review.marker(bootstrap:true) at %q: refused %v, want %v: %s", level, refused, want, bootRaw)
				}
				for _, args := range []map[string]any{{"session_key": "k"}, {"session_key": "k", "bootstrap": false}} {
					if raw := callToolOnce(t, s, 3, "review.marker", args); strings.Contains(raw, "permission denied") {
						t.Fatalf("non-bootstrap review.marker(%v) at %q was refused: %s", args, level, raw)
					}
				}
				s.Close()
			}
		})
	}
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	s := NewServer(root, "test")
	defer s.Close()
	key := mailboxLogin(t, s, 10, root)
	if out := callToolWithKey(t, s, 11, key, "review.marker", nil); strings.Contains(out, "permission denied") || !strings.Contains(out, "review ledger has no entry yet") {
		t.Fatalf("read-only review.marker read = %q", out)
	}
	if raw := callToolOnce(t, s, 12, "review.marker", map[string]any{"session_key": key, "bootstrap": true}); !strings.Contains(raw, "permission denied") {
		t.Fatalf("read-only review.marker(bootstrap:true) = %s", raw)
	}
	if raw := callToolOnce(t, s, 13, "review.stamp", map[string]any{"session_key": key, "base": "a", "head": "b", "verdict": "pass"}); !strings.Contains(raw, "permission denied") {
		t.Fatalf("read-only review.stamp = %s", raw)
	}
	if _, err := os.Stat(filepath.Join(root, "ai-docs", ".review-ledger.md")); !os.IsNotExist(err) {
		t.Fatalf("read-only review calls touched review ledger: stat err = %v", err)
	}
	entry, found := s.lookupSession(key)
	hasStamp, hasMarker := false, false
	for _, tool := range s.callDiscoveryTools(key, entry, found) {
		switch tool["name"].(string) {
		case "review.stamp":
			hasStamp = true
		case "review.marker":
			hasMarker = true
		}
	}
	if hasStamp || !hasMarker {
		t.Fatalf("read-only callDiscoveryTools: review.stamp=%v review.marker=%v", hasStamp, hasMarker)
	}
}

func TestConfigTuneAgentKeys(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	defer s.Close()
	key := mailboxLogin(t, s, 1, root)

	if out := callToolWithKey(t, s, 2, key, "config.get", map[string]any{"key": wsconfig.ItemAgentChildWaitingDays}); !strings.Contains(out, "15") {
		t.Fatalf("child_waiting_days builtin = %q", out)
	}
	for i, tc := range []struct {
		key, value, want string
		ok               bool
	}{
		{wsconfig.ItemAgentTierAliases, "mockup=pi.large  Quick=claude.small", "agent.tier_aliases: mockup=pi.large  Quick=claude.small [scope:global]", true},
		{wsconfig.ItemAgentTierAliases, "mockup", `is not name=<harness>.<tier>`, false},
		{wsconfig.ItemAgentTierAliases, "mockup=pi.huge", "target must be <harness>.<tier>", false},
		{wsconfig.ItemAgentChildWaitingDays, "07", "agent.child_waiting_days: 7 [scope:global]", true},
		{wsconfig.ItemAgentChildWaitingDays, "0", "a whole number of days, at least 1", false},
		{wsconfig.ItemAgentChildWaitingDays, "two", "a whole number of days, at least 1", false},
	} {
		out := callToolWithKey(t, s, 10+i, key, "config.tune", map[string]any{"key": tc.key, "value": tc.value})
		if !strings.Contains(out, tc.want) || strings.HasPrefix(out, "config.tune:") == tc.ok {
			t.Fatalf("config.tune %s=%q = %q, want ok %v with %q", tc.key, tc.value, out, tc.ok, tc.want)
		}
	}
	resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
	aliases, err := resolver.Get("", wsconfig.ItemAgentTierAliases)
	if err != nil || aliases.Value != "mockup=pi.large  Quick=claude.small" {
		t.Fatalf("stored aliases = %+v, %v", aliases, err)
	}
	if out := callToolWithKey(t, s, 20, key, "config.tune", map[string]any{"key": wsconfig.ItemAgentChildWaitingDays, "value": "3", "scope": "project"}); !strings.Contains(out, "global") {
		t.Fatalf("a project write of a global-only key is refused: %q", out)
	}
	if out := callToolWithKey(t, s, 21, key, "config.tune", map[string]any{"key": wsconfig.ItemAgentChildWaitingDays, "reset": true}); !strings.Contains(out, "agent.child_waiting_days: 15") {
		t.Fatalf("reset = %q", out)
	}
	for _, k := range []string{wsconfig.ItemAgentTierAliases, wsconfig.ItemAgentChildWaitingDays} {
		entry, ok := resolveConfigEntryForKey(k)
		if !ok || entry.Key != k || !entry.RequiresLeadAuthority || !entry.GlobalOnly() || !entry.NoAgentVisible || entry.Structured {
			t.Fatalf("%s entry = %+v, %v", k, entry, ok)
		}
	}
}

func TestAgentWakeRefusedMailsTheSender(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	defer s.Close()
	key := mailboxLogin(t, s, 1, root)
	sub := wswake.Mailbox.Subscribe()
	defer sub.Close()

	AgentWakeRefused(io.Discard)(wsmailbox.ReplyID(key), "kid1", "permission admission: authority full is above the parent's current level workdir-write")
	select {
	case <-sub.Hard():
	case <-time.After(time.Second):
		t.Fatalf("the notice did not wake the mailbox waits")
	}
	out := callToolWithKey(t, s, 2, key, "mailbox.recv", nil)
	for _, want := range []string{"agent:kid1", "The wake of agent id:kid1 was refused: permission admission: authority full is above", "stays queued for it"} {
		if !strings.Contains(out, want) {
			t.Fatalf("mailbox.recv lacks %q: %q", want, out)
		}
	}
	if strings.Count(out, "The wake of agent") != 1 {
		t.Fatalf("one mail per refusal: %q", out)
	}
}

func (f *fakePiAgents) AgentGrant(_ context.Context, c wsagent.AgentCaller, r wsagent.AgentGrantRequest) (wsagent.AgentGrantResult, error) {
	f.record(c)
	return wsagent.AgentGrantResult{Address: r.Address, Grant: wsagent.AgentGrantView{ID: "g1", Paths: r.ExtraPaths, Commands: r.ExtraCommands, Authority: r.Authority}, Native: "applied"}, f.agent.err
}
func (f *fakePiAgents) AgentRevoke(c wsagent.AgentCaller, r wsagent.AgentRevokeRequest) (wsagent.AgentRevokeResult, error) {
	f.record(c)
	return wsagent.AgentRevokeResult{Address: r.Address, Revoked: []string{r.GrantID}, Native: "applied"}, f.agent.err
}

// A lead answers the pending request of an agent under it, over its own
// connection and with its own key only.
func TestAgentDecideApprovalTool(t *testing.T) {
	secret := curlSyntheticSlot(t, "stored")
	slotted := newCurlE2EUpstream(t)
	var slotID string
	f := newCurlE2EFixture(t, func(store *wshttpauth.Store) {
		slot, err := store.Save(wshttpauth.Slot{Name: "shared", TargetURL: slotted.URL + "/shared/", AllowHTTPPlaintext: true,
			Visibility: wshttpauth.DefaultShared, Method: wshttpauth.Bearer}, wshttpauth.Material{Value: wscred.NewSecret(secret)})
		if err != nil {
			t.Fatal(err)
		}
		slotID = slot.ID
	})
	// post calls an owner route of the isolated daemon.
	post := func(route string, body map[string]any) (out struct{ Nonce string }) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/http-auth/"+route, strings.NewReader(curlE2EJSON(t, body)))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1")
		req.AddCookie(dashboardCookieForTest(t, f.daemon))
		rec := httptest.NewRecorder()
		f.daemon.Handler().ServeHTTP(rec, req)
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, err %v: %s", route, rec.Code, err, rec.Body)
		}
		return out
	}
	lead := f.fullLead(t)
	other := f.fullLead(t)
	child := f.child(t, lead, wsagent.PermissionFull)

	docs := map[string]any{"tool": agentDecideApprovalTool}
	if resp := lead.invoke(curlE2EDirect, "doc", docs); resp.Error != nil || responseIsError(resp) {
		t.Fatalf("lead cannot read the tool: %s", doResponseText(resp))
	}
	curlAssertRefused(t, child.invoke(curlE2EDirect, "doc", docs))

	// Until the owner delegates the slot, only the owner may answer.
	undelegated := child.ok(t, curlE2EDirect, curlTool, map[string]any{"url": slotted.URL + "/shared/owner"})
	if undelegated.State != wsagent.CurlJobPending || undelegated.ApprovalID == "" {
		t.Fatalf("undelegated request: %+v", undelegated)
	}
	lead.refused(t, curlE2EDirect, agentDecideApprovalTool, map[string]any{"approval_id": undelegated.ApprovalID, "approve": true}, "not open for you")
	post("delegation", map[string]any{"slot_id": slotID, "delegable": true,
		"nonce": post("delegation-nonce", map[string]any{"slot_id": slotID}).Nonce})

	// told waits for an input with all parts. It ends each turn an input starts,
	// so that one queued behind the child's completion mail also arrives.
	ended := map[*curlE2EConn]int{lead: 1, child: 1}
	told := func(t *testing.T, c *curlE2EConn, parts ...string) {
		t.Helper()
		wstestutil.Wait(t, "input with "+strings.Join(parts, ", "), func() (bool, string) {
			sent := c.proc.sent()
			if len(sent) > ended[c] {
				ended[c] = len(sent)
				c.proc.reply("done")
			}
			return slices.ContainsFunc(sent, func(text string) bool {
				return !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(text, part) })
			}), strings.Join(sent, "\n")
		})
	}
	curlE2EBothPaths(t, func(t *testing.T, via string) {
		args := map[string]any{"url": slotted.URL + "/shared/" + via}
		ask := func(t *testing.T) string {
			t.Helper()
			got := child.ok(t, via, curlTool, args)
			if got.State != wsagent.CurlJobPending || got.ApprovalID == "" {
				t.Fatalf("request: %+v", got)
			}
			told(t, lead, "[ws approval request "+got.ApprovalID+"]")
			return got.ApprovalID
		}
		answer := func(t *testing.T, id string, approve bool, status string) {
			t.Helper()
			var got agentApprovalResult
			curlE2EDecode(t, lead.invoke(via, agentDecideApprovalTool, map[string]any{"approval_id": id, "approve": approve}), &got)
			if got != (agentApprovalResult{ApprovalID: id, Status: status}) {
				t.Fatalf("answer: %+v", got)
			}
			told(t, child, "[ws approval]", id, `"state":"`+status+`"`)
		}

		id := ask(t)
		yes := map[string]any{"approval_id": id, "approve": true}
		child.refused(t, via, agentDecideApprovalTool, yes, "")
		other.refused(t, via, agentDecideApprovalTool, yes, "not open for you")
		forged := *lead
		for _, key := range []string{child.key, other.key} {
			forged.key = key
			forged.refused(t, via, agentDecideApprovalTool, yes, "")
			if via == curlE2EDo {
				inner := map[string]any{"approval_id": id, "approve": true, "session_key": key}
				lead.refused(t, via, agentDecideApprovalTool, inner, "")
			}
		}
		lead.refused(t, via, agentDecideApprovalTool, map[string]any{"approval_id": id + "0", "approve": true}, "not open for you")
		lead.refused(t, via, agentDecideApprovalTool, map[string]any{"approval_id": id, "approve": "true"}, "approve")
		lead.refused(t, via, agentDecideApprovalTool, map[string]any{"approval_id": id}, "approve")
		lead.refused(t, via, agentDecideApprovalTool, map[string]any{"approval_id": id, "approve": true, "approver": "user"}, "approver")
		if again := child.ok(t, via, curlTool, args); again.ApprovalID != id {
			t.Fatalf("a refused answer changed the request: %+v", again)
		}

		answer(t, id, true, "approved")
		lead.refused(t, via, agentDecideApprovalTool, map[string]any{"approval_id": id, "approve": false}, "not open for you")
		if n := slotted.count("/shared/" + via); n != 0 {
			t.Fatalf("sent %d times before the approved repeat", n)
		}
		if got := child.ok(t, via, curlTool, args); got.Status != 200 || got.ApprovalID != "" {
			t.Fatalf("approved repeat: %+v", got)
		}

		next := ask(t)
		if next == id {
			t.Fatal("an approval was used twice")
		}
		answer(t, next, false, "denied")
		if n := slotted.count("/shared/" + via); n != 1 {
			t.Fatalf("sent %d times, want once", n)
		}
	})
	curlE2ENoLeak(t, "audit", curlE2EJSON(t, f.audit.all()), secret)
}
