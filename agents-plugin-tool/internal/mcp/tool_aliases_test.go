package mcp

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

var anthropicToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

// agyServerPrefix is what agy puts before a ws tool name it forwards.
const agyServerPrefix = "mcp_ws_"

func canonicalToolNames() []string {
	var names []string
	for _, tool := range tools() {
		if name, _ := tool["name"].(string); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// TestToolAliasTableRoundTrip: the sanitize scheme spells every ws tool in
// a name the Anthropic API accepts, one-to-one (the builder refuses
// otherwise), and maps each back to its canonical name; a canonical name
// passes the reverse map unchanged.
func TestToolAliasTableRoundTrip(t *testing.T) {
	t.Parallel()

	names := canonicalToolNames()
	table, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, names)
	if err != nil {
		t.Fatalf("the real tool inventory has no alias collision: %v", err)
	}
	if got := table.advertised("tickets.query"); got != "tickets_query" {
		t.Fatalf("tickets.query is advertised as %q", got)
	}
	for _, name := range names {
		alias := table.advertised(name)
		if !anthropicToolName.MatchString(alias) {
			t.Errorf("%q is advertised as %q, which the API refuses", name, alias)
		}
		// agy forwards the tool as mcp_ws_<alias>; that must fit too.
		if len(agyServerPrefix+alias) > 128 {
			t.Errorf("%q as forwarded by agy is %d characters", name, len(agyServerPrefix+alias))
		}
		if back := table.canonical(alias); back != name {
			t.Errorf("%q -> %q -> %q does not round trip", name, alias, back)
		}
		if same := table.canonical(name); strings.Contains(name, ".") && same != name {
			t.Errorf("canonical name %q mapped to %q", name, same)
		}
	}
}

// TestToolAliasTableIdentity: the empty scheme builds no table, and a nil
// table leaves every name as it is.
func TestToolAliasTableIdentity(t *testing.T) {
	t.Parallel()

	table, err := buildToolAliasTable("", canonicalToolNames())
	if err != nil || table != nil {
		t.Fatalf("identity scheme: table %v, err %v", table, err)
	}
	if table.advertised("tickets.query") != "tickets.query" || table.canonical("tickets.query") != "tickets.query" {
		t.Fatal("a nil table must be the identity")
	}
}

// TestToolAliasTableRefusesCollisions: two names that share an alias, an
// alias that is another tool's canonical name, and an unknown scheme are
// refused when the table is built.
func TestToolAliasTableRefusesCollisions(t *testing.T) {
	t.Parallel()

	for name, names := range map[string][]string{
		"shared alias":          {"a.b", "a_b"},
		"shared alias reversed": {"a_b", "a.b"},
	} {
		if _, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, names); err == nil {
			t.Errorf("%s: %v built a table", name, names)
		}
	}
	if _, err := buildToolAliasTable("nonesuch", []string{"a.b"}); err == nil {
		t.Error("an unknown scheme built a table")
	}
}

// hostedBackendConnection is the hosted lead connection of a project whose
// hosted key's Runner record names backend, served under a runner that
// registers regs. The server for another harness is built the same way.
func hostedBackendConnection(t *testing.T, backend string, regs map[string]wsagent.BackendRegistration) (*Server, *hostedKeyFixture) {
	t.Helper()
	f := newHostedKeyFixture(t)
	rec := wsagent.Record{
		ReplyID: wsmailbox.ReplyID(f.hosted), WSKey: f.hosted, Root: f.root, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Backend: backend, Lead: true,
	}
	f.records.Set(rec)
	s := f.connect(t)
	runner := wsagent.NewRunner(wsagent.Options{Backends: regs})
	s.agents = runner
	// Mirrors the cmd/ws-mcp/proxy.go wiring, where the runner is the
	// ancestorApprovalHost. curlHost stays nil, so ws/curl stays hidden.
	s.curlAccessReader = runner
	// The daemon's token binding names the lead's conversation, which its
	// runner holds open on that backend.
	s.conversation = rec.ReplyID
	s.callerBinding = boundCallers{Runner: runner, backends: map[string]string{rec.ReplyID: backend}}
	return s, f
}

// boundCallers is a daemon runner's memory-only caller check with the open
// conversations fixed: conversation (or "token:"+capability) to backend.
type boundCallers struct {
	*wsagent.Runner
	backends map[string]string
}

func (b boundCallers) CallerBackend(conversation, capability string) string {
	if conversation != "" {
		return b.backends[conversation]
	}
	if capability == "" {
		return ""
	}
	return b.backends["token:"+capability]
}

func (b boundCallers) IsRouterExplore(id string) bool {
	return b.Runner != nil && b.Runner.IsRouterExplore(id)
}

func descriptorRegistrations() map[string]wsagent.BackendRegistration {
	return map[string]wsagent.BackendRegistration{
		wsagent.BackendClaude: {LeadProfile: wsagent.LeadProfileClaude, ManualHarness: "claude"},
		wsagent.BackendPi:     {LeadProfile: wsagent.LeadProfilePi},
		wsagent.BackendAgy: {LeadProfile: wsagent.LeadProfileAgy, PermissionModes: wsagent.AgyPermissionModes,
			ToolNameScheme: wsagent.ToolNameSchemeSanitize, CallFallback: true, DirectTools: []string{"todo.list", "workflow_manual"}, ToolsAlwaysLoad: true, ManualHarness: wsagent.BackendAgy, PlaybookCommands: true},
	}
}

func TestRouterExploreNilRunnerGuard(t *testing.T) {
	t.Parallel()

	var nilRunner *wsagent.Runner
	if nilRunner.IsRouterExplore("any") {
		t.Fatal("nil Runner reported a router explore conversation")
	}
	if _, ok := nilRunner.RouterExploreRoot("any", "key"); ok {
		t.Fatal("nil Runner reported a router explore root")
	}
	if nilRunner.RouterExploreActive("any", "key") || nilRunner.RouterTranscriptOwns("any", "key", "lead") {
		t.Fatal("nil Runner reported a router explore binding")
	}
	if (boundCallers{}).IsRouterExplore("any") {
		t.Fatal("nil-embedded boundCallers reported a router explore conversation")
	}
	s := NewServerWithOptions(ServerOptions{
		Root: t.TempDir(), Version: "test", Env: os.Environ(), Harness: wsagent.BackendClaude,
		Conversation: "conv-nil-runner", CallerBinding: boundCallers{},
	})
	t.Cleanup(s.Close)
	if s.routerExplore || s.isRouterExplore(s.conversation) {
		t.Fatal("server with a nil-embedded boundCallers marked its conversation as router explore")
	}
}

func TestHostedDirectToolDiscovery(t *testing.T) {
	regs := descriptorRegistrations()
	for _, backend := range []string{wsagent.BackendAgy, wsagent.BackendClaude} {
		s, _ := hostedBackendConnection(t, backend, regs)
		ordinaryToolInventory(t, s)
		var resp struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(callToolsList(t, s)), &resp); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, tool := range resp.Result.Tools {
			got[tool.Name] = true
		}
		want := map[string]bool{}
		if backend == wsagent.BackendAgy {
			for _, name := range regs[backend].DirectTools {
				want[s.connectionDescriptor().aliases.advertised(name)] = true
			}
			want["call"] = true
			want["doc"] = true
			for _, name := range []string{"runtime.read", "runtime_read"} {
				if result := callToolOnce(t, s, 1, name, map[string]any{}); toolIsError(t, result) {
					t.Fatalf("%s: %s", name, result)
				}
			}
		} else {
			for _, tool := range s.filteredTools() {
				want[tool["name"].(string)] = true
			}
			if got["call"] {
				t.Fatal("ordinary connection listed call")
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v, want %v", backend, got, want)
		}
	}
}

func TestHostedDirectToolDiscoveryCutoverExec(t *testing.T) {
	regs := descriptorRegistrations()
	s, _ := hostedBackendConnection(t, wsagent.BackendAgy, regs)
	ordinaryToolInventory(t, s)
	hosted := &execjob.Hosted{}
	s.execCutover = wsagent.BackendAgy
	s.exec = func() *execjob.Hosted { return hosted }

	var resp struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(callToolsList(t, s)), &resp); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, tool := range resp.Result.Tools {
		name := tool["name"].(string)
		got[name] = true
		meta, ok := tool["_meta"].(map[string]any)
		if !ok || meta["antigravity/alwaysLoad"] != true {
			t.Errorf("%s: missing alwaysLoad metadata: %v", name, tool["_meta"])
		}
	}
	want := map[string]bool{"doc": true, "call": true}
	aliases := s.connectionDescriptor().aliases
	for _, name := range regs[wsagent.BackendAgy].DirectTools {
		want[aliases.advertised(name)] = true
	}
	for _, name := range cutoverExecTools {
		if !s.toolSchemaVisible(name) {
			continue
		}
		want[aliases.advertised(name)] = true
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cutover agy tools/list: got %v, want %v", got, want)
	}

	// Read-only authority still hides exec launch/write tools on a backend
	// with ReadOnlyNoExec even when DirectTools and execCutover are active.
	t.Run("read-only authority enforced", func(t *testing.T) {
		t.Setenv(wsagent.EnvPermissionLevel, "read-only")
		roRegs := descriptorRegistrations()
		agyReg := roRegs[wsagent.BackendAgy]
		agyReg.Lifecycle.ReadOnlyNoExec = true
		roRegs[wsagent.BackendAgy] = agyReg

		roServer, _ := hostedBackendConnection(t, wsagent.BackendAgy, roRegs)
		roServer.execCutover = wsagent.BackendAgy
		roServer.exec = func() *execjob.Hosted { return hosted }

		var roResp struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(callToolsList(t, roServer)), &roResp); err != nil {
			t.Fatal(err)
		}
		roGot := map[string]bool{}
		for _, tool := range roResp.Result.Tools {
			roGot[tool.Name] = true
		}
		for _, refused := range []string{"exec_run", "exec_shell", "exec_write"} {
			if roGot[refused] {
				t.Errorf("read-only cutover agy listed %s", refused)
			}
		}
		for _, kept := range []string{"exec_stop", "exec_tail", "exec_list"} {
			if !roGot[kept] {
				t.Errorf("read-only cutover agy omitted %s", kept)
			}
		}
	})
}

func TestHostedAgyToolsAlwaysLoad(t *testing.T) {
	s, _ := hostedBackendConnection(t, wsagent.BackendAgy, descriptorRegistrations())
	var resp struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(callToolsList(t, s)), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Result.Tools) == 0 {
		t.Fatal("tools/list returned no tools")
	}
	for _, tool := range resp.Result.Tools {
		meta, ok := tool["_meta"].(map[string]any)
		if !ok || meta["antigravity/alwaysLoad"] != true {
			t.Errorf("%v: missing alwaysLoad metadata: %v", tool["name"], tool["_meta"])
		}
	}
}

func TestHostedClaudeToolsHaveNoMeta(t *testing.T) {
	s, _ := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	var resp struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(callToolsList(t, s)), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Result.Tools) == 0 {
		t.Fatal("tools/list returned no tools")
	}
	for _, tool := range resp.Result.Tools {
		if _, ok := tool["_meta"]; ok {
			t.Errorf("%v: unexpected metadata: %v", tool["name"], tool["_meta"])
		}
	}
}

func listedToolNames(t *testing.T, s *Server) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, tool := range s.filteredTools() {
		out[tool["name"].(string)] = true
	}
	return out
}

// TestHostedAgyConnectionSeesAliases: an agy lead's connection lists its
// selected dotted ws tools under aliases, accepts a call by alias (the omitted
// session_key still fills in, so the alias is mapped before the key rule),
// still accepts the canonical name, and renders playbooks under harness
// agy.
func TestHostedAgyConnectionSeesAliases(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendAgy, descriptorRegistrations())

	listed := listedToolNames(t, s)
	if !listed["todo_list"] || listed["todo.list"] {
		t.Fatalf("todo.list must be listed as its alias alone: %v", listed)
	}
	for name := range listed {
		if !anthropicToolName.MatchString(name) {
			t.Errorf("listed tool %q is not an API-legal name", name)
		}
	}

	if resp := callToolOnce(t, s, 1, "todo_list", map[string]any{}); toolIsError(t, resp) || strings.Contains(resp, `"error"`) {
		t.Fatalf("an alias call without session_key: %s", resp)
	}
	if resp := callToolOnce(t, s, 2, "todo.list", map[string]any{}); toolIsError(t, resp) || strings.Contains(resp, `"error"`) {
		t.Fatalf("the canonical name is still accepted: %s", resp)
	}
	resp := callToolOnce(t, s, 3, "workflow_manual", map[string]any{})
	if toolIsError(t, resp) {
		t.Fatalf("workflow_manual: %s", resp)
	}
	if text := toolText(t, resp); !strings.Contains(text, "## Session Key\n"+f.hosted) {
		t.Fatalf("workflow_manual is not the hosted session's: %.200s", text)
	}
	if got := s.playbookHarness(); got != "agy" {
		t.Fatalf("playbook harness %q, want agy", got)
	}
	if !s.connectionDescriptor().playbookCommands || s.runtimeNamespace() != wsagent.ReservedMCPServer {
		t.Fatal("an agy lead's connection renders for a session without ws skills, under the ws server")
	}
	if got := s.currentHarness(); got != "" {
		t.Fatalf("detected harness %q: the descriptor must not change it", got)
	}
}

// TestHostedIdentityConnectionKeepsDottedNames: a hosted lead whose backend
// declares no tool-name scheme (Claude) lists dotted names and refuses an
// alias like any unknown tool; its manual harness comes from the
// descriptor. A connection with no hosted lead record keeps dotted names
// and no harness, whatever the runner registers.
func TestHostedIdentityConnectionKeepsDottedNames(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendClaude, descriptorRegistrations())
	listed := listedToolNames(t, s)
	if !listed["todo.list"] || listed["todo_list"] {
		t.Fatalf("a claude lead lists dotted names: %v", listed)
	}
	if resp := callToolOnce(t, s, 1, "todo_list", map[string]any{}); !strings.Contains(resp, `"error"`) {
		t.Fatalf("an alias must stay unknown on a claude connection: %s", resp)
	}
	if got := s.playbookHarness(); got != "claude" {
		t.Fatalf("playbook harness %q, want claude", got)
	}

	// Not hosted: the connection stays ordinary.
	t.Setenv(envHostedSession, "")
	plain := NewServer(f.root, "test")
	plain.agents = wsagent.NewRunner(wsagent.Options{Backends: descriptorRegistrations()})
	if listed := listedToolNames(t, plain); !listed["todo.list"] || listed["todo_list"] {
		t.Fatalf("an ordinary connection lists dotted names: %v", listed)
	}
	if got := plain.playbookHarness(); got != "" {
		t.Fatalf("an ordinary connection has no declared harness, got %q", got)
	}
}

// TestRenderLeadManualUnderDeclaredHarness: a harness the detection list
// does not know (agy) still renders the lead's manual, and the Claude
// render is unchanged by it.
func TestRenderLeadManualUnderDeclaredHarness(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, harness := range []string{"claude", "agy", ""} {
		t.Cleanup(func() { drainMCPBackground(t) })
		text, err := RenderLeadManual(os.Environ(), root, HostedRender{Harness: harness}, key)
		if err != nil {
			t.Fatalf("harness %q: %v", harness, err)
		}
		if !strings.Contains(text, "## Session Key\n"+key) {
			t.Fatalf("harness %q: the render is not the manual for %q", harness, key)
		}
	}
}

// TestAgyWorkerConnectionSeesAliases pins worker spelling without granting
// the hosted lead's key substitution or widening the canonical allowlist.
func TestAgyWorkerConnectionSeesAliases(t *testing.T) {
	_, f := hostedBackendConnection(t, wsagent.BackendAgy, descriptorRegistrations())
	t.Setenv(envHostedSession, "")
	t.Setenv(wsagent.EnvAgentSessionKey, f.child)
	t.Setenv(wsagent.EnvPiToken, "worker-token")
	t.Setenv(wsagent.EnvPiEndpoint, "http://127.0.0.1:1")
	t.Setenv(envAllowedTools, "git.status,agent.tiers")
	s := NewServerWithOptions(ServerOptions{
		Root:          f.root,
		Version:       "test",
		AgentBackends: wsagent.NewRunner(wsagent.Options{Backends: descriptorRegistrations()}),
		RecordReader:  f.records,
	})
	rec := wsagent.Record{
		ReplyID: wsmailbox.ReplyID(f.child), WSKey: f.child, Root: f.root, CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Backend: wsagent.BackendAgy, Profile: wsagent.AgentWorkerProfile(wsagent.BackendAgy),
		Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(f.hosted)},
	}
	f.records.Set(rec)
	listed := listedToolNames(t, s)
	if !listed["git_status"] || !listed["agent_tiers"] || listed["git.status"] || listed["git_commit"] || listed["workflow_manual"] || listed["call"] {
		t.Fatalf("worker's aliased allowlist: %v", listed)
	}
	if s.hostedSessionKey() != "" {
		t.Fatal("a worker must not become a hosted lead")
	}
	if s.connectionDescriptor().playbookCommands || s.connectionDescriptor().callFallback {
		t.Fatal("a worker's connection keeps its ordinary loadout: only leads get playbook commands and call fallback")
	}
	if resp := callToolOnce(t, s, 4, "call", map[string]any{"tool": "git_status", "arguments": map[string]any{"session_key": f.child}}); !strings.Contains(resp, "not available") {
		t.Fatalf("a worker must refuse call itself: %s", resp)
	}
	if resp := callToolOnce(t, s, 1, "git_status", map[string]any{}); !toolIsError(t, resp) {
		t.Fatalf("a worker still needs an explicit delegate key: %s", resp)
	}
	if resp := callToolOnce(t, s, 2, "git_status", map[string]any{"session_key": f.child}); toolIsError(t, resp) {
		t.Fatalf("worker alias dispatch: %s", resp)
	}
	if resp := callToolOnce(t, s, 3, "git_commit", map[string]any{"session_key": f.child}); !strings.Contains(resp, "not available") {
		t.Fatalf("reverse mapping must not bypass the allowlist: %s", resp)
	}
}

// TestRegistrationToolNameSchemes: the descriptor's scheme names resolve
// to the Pi bridge's spelling, the empty scheme is the identity, and an
// unknown scheme is not silently identity.
func TestRegistrationToolNameSchemes(t *testing.T) {
	t.Parallel()

	if name, ok := wsagent.ApplyToolNameScheme(wsagent.ToolNameSchemeSanitize, "tickets.sage_stamp"); !ok || name != "tickets_sage_stamp" {
		t.Fatalf("sanitize: %q %v", name, ok)
	}
	if name, ok := wsagent.ApplyToolNameScheme("", "tickets.query"); !ok || name != "tickets.query" {
		t.Fatalf("identity: %q %v", name, ok)
	}
	if _, ok := wsagent.ApplyToolNameScheme("nonesuch", "x"); ok {
		t.Fatal("an unknown scheme must not apply")
	}
}

// TestHostedAgyConnectionTunesAndReadsOwnBuckets: a hosted agy lead has no
// detected harness (s.currentHarness() == ""), yet config.tune and config.get
// resolve and write its own agy bucket for harness-bucketed workflow and
// prompt keys, both when harness is omitted and when harness is "agy".
func TestHostedAgyConnectionTunesAndReadsOwnBuckets(t *testing.T) {
	s, _ := hostedBackendConnection(t, wsagent.BackendAgy, descriptorRegistrations())
	if got := s.currentHarness(); got != "" {
		t.Fatalf("detected harness = %q, want empty", got)
	}
	if got := s.playbookHarness(); got != "agy" {
		t.Fatalf("playbook harness = %q, want agy", got)
	}

	// Seed the shared "*" (all) bucket first so reads prove agy's own bucket
	// shadows the shared bucket rather than falling back to it.
	if resp := callToolOnce(t, s, 1, "config.tune", map[string]any{
		"key": "workflow.whiteboard_enabled", "harness": "*", "value": "off",
	}); toolIsError(t, resp) {
		t.Fatalf("seed shared whiteboard bucket: %s", resp)
	}

	// Omitted harness defaults to agy, writes global scope, and echoes agy without shadowing.
	resp := callToolOnce(t, s, 2, "config.tune", map[string]any{
		"key": "workflow.whiteboard_enabled", "value": "on",
	})
	if toolIsError(t, resp) {
		t.Fatalf("config.tune omitted harness on hosted agy: %s", resp)
	}
	if text := toolText(t, resp); !strings.Contains(text, "workflow.whiteboard_enabled.agy: on [scope:global]") || strings.Contains(text, "shadowed") {
		t.Fatalf("unexpected whiteboard tune echo: %s", text)
	}

	// config.get reads the agy bucket rather than the shared all bucket.
	resp = callToolOnce(t, s, 3, "config.get", map[string]any{
		"key": "workflow.whiteboard_enabled", "format": "json",
	})
	if toolIsError(t, resp) {
		t.Fatalf("config.get whiteboard on hosted agy: %s", resp)
	}
	var got struct {
		Value string `json:"value"`
		Scope string `json:"scope"`
	}
	if err := json.Unmarshal([]byte(toolText(t, resp)), &got); err != nil {
		t.Fatalf("decode config.get whiteboard: %v\n%s", err, resp)
	}
	if got.Value != "on" || got.Scope != "global" {
		t.Fatalf("config.get whiteboard = %+v, want on/global from agy bucket", got)
	}

	// Explicit harness "agy" works for workflow.profile as well.
	resp = callToolOnce(t, s, 4, "config.tune", map[string]any{
		"key": "workflow.profile", "harness": "agy", "value": "orchestrate",
	})
	if toolIsError(t, resp) {
		t.Fatalf("config.tune explicit harness=agy: %s", resp)
	}
	if text := toolText(t, resp); !strings.Contains(text, "workflow.profile.agy: orchestrate [scope:global]") {
		t.Fatalf("unexpected workflow.profile tune echo: %s", text)
	}
	resp = callToolOnce(t, s, 5, "config.get", map[string]any{
		"key": "workflow.profile", "format": "json",
	})
	if toolIsError(t, resp) {
		t.Fatalf("config.get workflow.profile on hosted agy: %s", resp)
	}
	if err := json.Unmarshal([]byte(toolText(t, resp)), &got); err != nil {
		t.Fatalf("decode config.get workflow.profile: %v\n%s", err, resp)
	}
	if got.Value != "orchestrate" || got.Scope != "global" {
		t.Fatalf("config.get workflow.profile = %+v, want orchestrate/global from agy bucket", got)
	}

	// Prompt override: omitted harness writes the agy bucket, config.get reads it,
	// and explicit harness="agy" reset clears it.
	resp = callToolOnce(t, s, 6, "config.tune", map[string]any{
		"key": "prompt.UserPreferenceSection", "value": "agy-specific preference",
	})
	if toolIsError(t, resp) {
		t.Fatalf("config.tune prompt omitted harness on hosted agy: %s", resp)
	}
	if text := toolText(t, resp); !strings.Contains(text, "prompt override set: UserPreferenceSection/agy") {
		t.Fatalf("unexpected prompt set echo: %s", text)
	}
	resp = callToolOnce(t, s, 7, "config.get", map[string]any{
		"key": "prompt.UserPreferenceSection", "format": "json",
	})
	if toolIsError(t, resp) {
		t.Fatalf("config.get prompt on hosted agy: %s", resp)
	}
	if err := json.Unmarshal([]byte(toolText(t, resp)), &got); err != nil {
		t.Fatalf("decode config.get prompt: %v\n%s", err, resp)
	}
	if got.Value != "agy-specific preference" {
		t.Fatalf("config.get prompt = %+v, want agy-specific preference", got)
	}
	resp = callToolOnce(t, s, 8, "config.tune", map[string]any{
		"key": "prompt.UserPreferenceSection", "harness": "agy", "reset": true,
	})
	if toolIsError(t, resp) {
		t.Fatalf("config.tune prompt reset harness=agy: %s", resp)
	}
	if text := toolText(t, resp); !strings.Contains(text, "prompt override cleared: UserPreferenceSection/agy") {
		t.Fatalf("unexpected prompt reset echo: %s", text)
	}

	// config.list reflects agy's own bucketed values in both resolved overrides and catalog.
	resp = callToolOnce(t, s, 9, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatalf("config.list on hosted agy: %s", resp)
	}
	if text := toolText(t, resp); !strings.Contains(text, `"workflow.whiteboard_enabled.agy"`) || !strings.Contains(text, `"key":"workflow.whiteboard_enabled","value":"on","scope":"global"`) {
		t.Fatalf("config.list missing agy bucketed override:\n%s", text)
	}
}

// TestHostedAgyRealDirectToolsListCompact verifies against the real built-in
// agy registration that compact is directly listed on hosted agy leads in both
// default (ws) and opt-out (compaction.lead_mode=native) modes, with
// lead_summary advertised only in ws mode and the full tool definition fitting
// toolSchemaByteCap.
func TestHostedAgyRealDirectToolsListCompact(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode string
	}{
		{name: "default ws", mode: wsconfig.CompactionModeWS},
		{name: "compaction.lead_mode=native", mode: wsconfig.CompactionModeNative},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := hostedBackendConnection(t, wsagent.BackendAgy, wsagent.BuiltinBackendRegistrations())
			s.agentBackendSource = s.agents.(AgentBackendRegistry)
			s.agents = &compactSchemaRunner{
				AgentHost: s.agents,
				state:     wsagent.State{ID: s.conversation, Lead: true, Backend: wsagent.BackendAgy},
				mode:      tc.mode,
			}

			var resp struct {
				Result struct {
					Tools []struct {
						Name        string         `json:"name"`
						Description string         `json:"description"`
						InputSchema map[string]any `json:"inputSchema"`
						Meta        map[string]any `json:"_meta"`
					} `json:"tools"`
				} `json:"result"`
			}
			if err := json.Unmarshal([]byte(callToolsList(t, s)), &resp); err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, tool := range resp.Result.Tools {
				if tool.Name == "cron" {
					t.Errorf("agy tools/list unexpectedly listed non-direct tool cron")
				}
				if tool.Name != "compact" {
					continue
				}
				found = true
				if tool.Meta["antigravity/alwaysLoad"] != true {
					t.Errorf("compact missing alwaysLoad metadata: %v", tool.Meta)
				}
				props, _ := tool.InputSchema["properties"].(map[string]any)
				if _, hasLegacy := props["lead_summary"]; hasLegacy {
					t.Fatalf("compact tools/list unexpectedly advertised lead_summary")
				}
				_, hasSummary := props["summary"]
				if hasSummary {
					t.Fatalf("compact hasSummary=true, want false")
				}
				encoded, err := json.Marshal(struct {
					Name        string `json:"name"`
					Description string `json:"description"`
					InputSchema any    `json:"inputSchema"`
				}{tool.Name, tool.Description, tool.InputSchema})
				if err != nil {
					t.Fatal(err)
				}
				if len(encoded) > toolSchemaByteCap {
					t.Fatalf("compact schema size %d B exceeds cap %d B", len(encoded), toolSchemaByteCap)
				}
			}
			if !found {
				t.Fatalf("hosted agy tools/list missing compact")
			}
		})
	}
}
