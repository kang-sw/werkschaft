package mcp

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// newWSFlowDocServer is newCallTestServer with the workflow mode pinned to
// wsflow. Doc visibility tests contract over the full preexisting wsflow
// catalog (git.*, worktree.*, route.*, tickets.*, ...), so a plain TempDir
// root must not fall back to Vanilla hiding and shrink the catalog.
func newWSFlowDocServer(root string) *Server {
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", WorkflowMode: wsflowmode.ModeWSFlow})
	s.descriptor = connectionDescriptor{callFallback: true}
	s.descriptorResolved = true
	return s
}

func docJSON(t *testing.T, s *Server, key string, args map[string]any, out any) string {
	t.Helper()
	copyArgs := map[string]any{"format": "json"}
	for k, v := range args {
		copyArgs[k] = v
	}
	if key != "" {
		copyArgs["session_key"] = key
	}
	raw := callToolOnce(t, s, 1, "doc", copyArgs)
	if callResponseIsError(t, raw) {
		t.Fatalf("doc %v: %s", copyArgs, raw)
	}
	text := toolText(t, raw)
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("doc JSON: %v\n%s", err, text)
	}
	return text
}

func docList(t *testing.T, s *Server, key string, args map[string]any) docOverview {
	t.Helper()
	var overview docOverview
	docJSON(t, s, key, args, &overview)
	if overview.Count != len(overview.Tools) {
		t.Fatalf("count=%d tools=%d", overview.Count, len(overview.Tools))
	}
	return overview
}

// Exercise all discovery paths; the only difference between a hidden tool
// refusal and a nonexistent one must be the echoed request.
func assertDocVisibility(t *testing.T, s *Server, key, name string, visible bool) {
	t.Helper()
	has := func(list docOverview) bool {
		return slices.ContainsFunc(list.Tools, func(e docEntry) bool { return e.CanonicalName == name })
	}
	overview := docList(t, s, key, nil)
	if has(overview) != visible {
		t.Fatalf("%s overview visibility=%v want %v", name, has(overview), visible)
	}
	// A visible description may already refer to another tool; that is still
	// a valid search hit. Only the hidden entry itself must stay absent.
	search := docList(t, s, key, map[string]any{"query": name})
	if has(search) != visible {
		t.Fatalf("%s search visibility: %+v", name, search)
	}
	args := map[string]any{"tool": name, "format": "json"}
	if key != "" {
		args["session_key"] = key
	}
	raw := callToolOnce(t, s, 1, "doc", args)
	if callResponseIsError(t, raw) == visible {
		t.Fatalf("%s exact lookup: %s", name, raw)
	}
	if !visible {
		want := "tool not found or not available in this session: " + name
		if text := toolText(t, raw); text != want {
			t.Fatalf("leaking refusal: %q want %q", text, want)
		}
		args["tool"] = "nonexistent.doc-test"
		missing := callToolOnce(t, s, 1, "doc", args)
		if !callResponseIsError(t, missing) || strings.ReplaceAll(missing, "nonexistent.doc-test", name) != raw {
			t.Fatalf("hidden and nonexistent refusals differ:\n%s\n%s", raw, missing)
		}
	}
}

func decodeDocValue(t *testing.T, v any) any {
	t.Helper()
	var out any
	if err := json.Unmarshal(mustGoldenJSON(t, v), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDocLookupAndFilters(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	s := newWSFlowDocServer(root)
	defer s.Close()
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if toolSchemaRequiresSessionKey("doc") || !toolDeclaresSessionKey("doc") ||
		readOnlyRefusedTool("doc", nil) || noAgentHiddenTool("doc") || isLeadOnlyTool("doc") {
		t.Fatal("doc must be unkeyed, read-only, and role-open")
	}
	meta, ok := ToolCatalogMetadata("doc")
	if !ok || meta.ReturnType != "string" || meta.Tier != ToolTierDirect {
		t.Fatalf("doc catalog: %+v", meta)
	}
	var detail map[string]any
	docJSON(t, s, key, map[string]any{"tool": " git.status "}, &detail)
	if detail["canonical_name"] != "git.status" || detail["name"] != "git.status" ||
		!strings.HasPrefix(detail["signature"].(string), "ws.git.status(") {
		t.Fatal(detail)
	}
	want, _ := ToolCatalogDetailForTool(generatedToolDefsByNames("git.status")[0], BriefCatalogOptions{})
	if !reflect.DeepEqual(detail["input_schema"], decodeDocValue(t, want.InputSchema)) || detail["description"] != want.Description {
		t.Fatal("detail did not retain full visible schema")
	}
	for _, prefix := range []string{"ws/", "ws:"} {
		var got map[string]any
		docJSON(t, s, key, map[string]any{"tool": prefix + "git.status"}, &got)
		if !reflect.DeepEqual(got, detail) {
			t.Fatalf("qualified lookup differs: %+v", got)
		}
	}
	for _, lookup := range []string{"ws/path.generate", "ws.path.generate", "ws/path_generate", "path_generate", "path.generate"} {
		var got map[string]any
		docJSON(t, s, key, map[string]any{"tool": lookup}, &got)
		if got["canonical_name"] != "path.generate" {
			t.Fatalf("normalized lookup %q resolved to %+v", lookup, got)
		}
	}
	unknown := callToolOnce(t, s, 1, "doc", map[string]any{"tool": "ws/does.not.exist", "session_key": key})
	if !callResponseIsError(t, unknown) || !strings.Contains(toolText(t, unknown), "tool not found or not available") {
		t.Fatalf("unknown normalized lookup was not refused: %s", unknown)
	}
	worker, err := s.sessions.mint(root, roleDelegate, key)
	if err != nil {
		t.Fatal(err)
	}
	assertDocVisibility(t, s, worker, "whiteboard.update", false)
	text := toolText(t, callToolOnce(t, s, 1, "doc", map[string]any{"tool": "doc", "session_key": key}))
	for _, fragment := range []string{"doc T0", "ws.doc(", "tier?: 0 | 1 | 2", "(optional)"} {
		if !strings.Contains(text, fragment) {
			t.Fatalf("text missing %q: %s", fragment, text)
		}
	}
	overview := docList(t, s, key, nil)
	for i := 1; i < len(overview.Tools); i++ {
		a, b := overview.Tools[i-1], overview.Tools[i]
		if docNamespace(a.CanonicalName) > docNamespace(b.CanonicalName) ||
			docNamespace(a.CanonicalName) == docNamespace(b.CanonicalName) && a.Name >= b.Name {
			t.Fatal("unstable overview order")
		}
	}
	if !reflect.DeepEqual(overview, docList(t, s, key, nil)) {
		t.Fatal("nondeterministic overview")
	}
	text = toolText(t, callToolOnce(t, s, 1, "doc", map[string]any{"session_key": key}))
	for _, fragment := range []string{"visible tools", "ws/doc({ tool: \"...\" })", "\ngit:\n", "git.status T1"} {
		if !strings.Contains(text, fragment) {
			t.Fatalf("overview missing %q", fragment)
		}
	}
	for _, tc := range []struct {
		name  string
		args  map[string]any
		check func(docEntry) bool
	}{
		{"keyword", map[string]any{"query": "  BRANCH AND WORKTREE STATUS  "}, func(e docEntry) bool { return e.CanonicalName == "git.status" }},
		{"namespace", map[string]any{"namespace": " GIT "}, func(e docEntry) bool { return strings.HasPrefix(e.CanonicalName, "git.") }},
		{"single segment", map[string]any{"namespace": " DOC "}, func(e docEntry) bool { return e.CanonicalName == "doc" }},
		{"direct", map[string]any{"tier": 0}, func(e docEntry) bool { return e.Tier == 0 }},
		{"core", map[string]any{"tier": 1}, func(e docEntry) bool { return e.Tier == 1 }},
		{"on demand", map[string]any{"tier": 2}, func(e docEntry) bool { return e.Tier == 2 }},
		{"combined", map[string]any{"namespace": "git", "query": "status", "tier": 1}, func(e docEntry) bool { return e.CanonicalName == "git.status" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list := docList(t, s, key, tc.args)
			if list.Count == 0 {
				t.Fatal("empty filtered results")
			}
			for _, e := range list.Tools {
				if !tc.check(e) {
					t.Fatalf("filter mismatch: %+v", e)
				}
			}
			if q, ok := tc.args["query"].(string); ok && list.Filters.Query != strings.TrimSpace(q) {
				t.Fatal(list.Filters)
			}
			if n, ok := tc.args["namespace"].(string); ok && list.Filters.Namespace != strings.TrimSpace(n) {
				t.Fatal(list.Filters)
			}
		})
	}
	for _, tier := range []any{-1, 3, 0.5, "1", nil, true} {
		raw := callToolOnce(t, s, 1, "doc", map[string]any{"tier": tier})
		if !callResponseIsError(t, raw) || toolText(t, raw) != "doc: tier must be 0, 1, or 2" {
			t.Fatalf("invalid tier %v: %s", tier, raw)
		}
	}
	raw := callToolOnce(t, s, 1, "doc", map[string]any{"unexpected": true})
	if !callResponseIsError(t, raw) || !strings.Contains(raw, "unexpected") {
		t.Fatal("central precheck bypassed")
	}
}

func TestDocAliasesHostedIdentityAndDirectTools(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendAgy, descriptorRegistrations())
	if !listedToolNames(t, s)["doc"] || !s.isDirectTool(connectionDescriptor{}, "doc") {
		t.Fatal("doc must always be direct")
	}
	var canonical, aliased map[string]any
	docJSON(t, s, "", map[string]any{"tool": "git.status"}, &canonical)
	docJSON(t, s, "", map[string]any{"tool": "git_status"}, &aliased)
	if !reflect.DeepEqual(canonical, aliased) || aliased["name"] != "git_status" ||
		!strings.HasPrefix(aliased["signature"].(string), "ws.git_status(") {
		t.Fatalf("alias detail: %+v", aliased)
	}
	for _, args := range []map[string]any{nil, {"session_key": nil}, {"session_key": " "}} {
		list := docList(t, s, "", args)
		if !slices.ContainsFunc(list.Tools, func(e docEntry) bool { return e.CanonicalName == "workflow_state" }) {
			t.Fatal("hosted key was not auto-filled")
		}
	}
	assertDocVisibility(t, s, f.child, "workflow_state", false)
	assertDocVisibility(t, s, f.hosted, "workflow_state", true)
	raw := callToolOnce(t, s, 1, "doc", map[string]any{"session_key": f.peer})
	if !callResponseIsError(t, raw) || !strings.Contains(raw, "descendant sessions") {
		t.Fatal("hosted foreign-key gate bypassed")
	}
}

func TestDocRoleAndPermissionVisibility(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	for _, tc := range []struct {
		name                      string
		role                      toolRole
		level                     string
		commit, workflow, acquire bool
	}{
		{"lead", roleLead, "full", true, true, true},
		{"delegate", roleDelegate, "workdir-write", true, false, true},
		{"leaf", roleLeaf, "full", false, false, false},
		{"unkeyed", "", "full", false, false, false},
		{"read-only", roleDelegate, "read-only", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(wsagent.EnvPermissionLevel, tc.level)
			s := newWSFlowDocServer(root)
			defer s.Close()
			key := ""
			if tc.role != "" {
				var err error
				key, err = s.sessions.mint(root, tc.role, "")
				if err != nil {
					t.Fatal(err)
				}
			}
			assertDocVisibility(t, s, key, "git.status", true)
			assertDocVisibility(t, s, key, "git.commit", tc.commit)
			assertDocVisibility(t, s, key, "workflow_state", tc.workflow)
			assertDocVisibility(t, s, key, "worktree.acquire", tc.acquire)
			assertDocVisibility(t, s, key, "doc", true)
		})
	}
}

func TestDocAgentlessAndProfileVisibility(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envNoAgent, "1")
	t.Setenv(envAllowedTools, "")
	// Pin wsflow (see newWSFlowDocServer): agentless/profile visibility is
	// contracted over the full wsflow catalog, not the Vanilla subset.
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: wsflowmode.ModeWSFlow})
	defer s.Close()
	assertDocVisibility(t, s, "", "agent.spawn", false)
	assertDocVisibility(t, s, "", "exec.run", false)
	assertDocVisibility(t, s, "", "doc", true)
	t.Setenv(envNoAgent, "")
	t.Setenv(envAllowedTools, "doc,git.status")
	profile := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: wsflowmode.ModeWSFlow})
	defer profile.Close()
	assertDocVisibility(t, profile, "", "git.status", true)
	assertDocVisibility(t, profile, "", "git.log", false)
	assertDocVisibility(t, profile, "", "doc", true)
}

func TestDocCompanionVisibilityAndPhonePiggyback(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "ai-docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := newWSFlowDocServer(root)
	defer s.Close()
	host := &testCompanionHost{}
	s.companion = host
	body := mintCompanionTestKey(t, s, root, CompanionRoleBody)
	work := mintCompanionTestKey(t, s, root, CompanionRoleWork)
	assertDocVisibility(t, s, body, "doc", true)
	assertDocVisibility(t, s, body, "project_tree", true)
	assertDocVisibility(t, s, body, "git.commit", false)
	assertDocVisibility(t, s, body, "studio.inspect", false)
	assertDocVisibility(t, s, body, "studio.materialize", false)
	raw := callToolOnce(t, s, 1, "project_tree", map[string]any{"session_key": body})
	if callResponseIsError(t, raw) {
		t.Fatalf("companion project_tree dispatch: %s", raw)
	}
	// An enqueued message deterministically triggers the badge. JSON must
	// parse with the same unread message that appends a badge to text.
	if _, _, err := host.store.EnqueueUserMessage("phone ping"); err != nil {
		t.Fatal(err)
	}
	text := toolText(t, callToolOnce(t, s, 1, "doc", map[string]any{"session_key": body, "tool": "doc"}))
	if !strings.Contains(text, "[phone buzz: 1 unread]") {
		t.Fatal(text)
	}
	docList(t, s, body, nil)
	if _, err := host.CompanionPhonePickup(body); err != nil {
		t.Fatal(err)
	}
	assertDocVisibility(t, s, body, "doc", true)
	assertDocVisibility(t, s, body, "project_tree", false)
	assertDocVisibility(t, s, body, companionSpeakTool, false)
	assertDocVisibility(t, s, work, "doc", true)
	assertDocVisibility(t, s, work, "project_tree", true)
	assertDocVisibility(t, s, work, companionPhonePickupTool, false)
	assertDocVisibility(t, s, work, "studio.inspect", false)
	assertDocVisibility(t, s, work, "studio.materialize", false)
	if !companionWorkAllowsWithoutApproval("doc", nil) {
		t.Fatal("doc requires companion-work approval")
	}
}

func TestDocRigStudioVisibility(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	base := NewServer(root, "test")
	defer base.Close()
	key := mintCompanionTestKey(t, base, root, CompanionRoleRigStudio)
	s := hostedStudioServer(t, root, key, wsagent.BackendAgy, &fakeStudioHost{})
	for _, tool := range []string{"do", "doc"} {
		if !listedToolNames(t, s)[tool] {
			t.Fatalf("studio omits %s", tool)
		}
	}
	raw := callToolOnce(t, s, 1, "doc", map[string]any{"tool": "studio.inspect"})
	if callResponseIsError(t, raw) || !strings.Contains(raw, "studio.inspect") {
		t.Fatalf("studio doc unavailable: %s", raw)
	}
	rawMat := callToolOnce(t, s, 2, "doc", map[string]any{"tool": "studio.materialize"})
	if callResponseIsError(t, rawMat) || !strings.Contains(rawMat, "studio.materialize") {
		t.Fatalf("studio.materialize doc unavailable: %s", rawMat)
	}
	assertDocVisibility(t, s, key, "fs.write", true)
	assertDocVisibility(t, s, key, "git.commit", false)
	ordinary := newWSFlowDocServer(root)
	defer ordinary.Close()
	assertDocVisibility(t, ordinary, "", "studio.inspect", false)
	assertDocVisibility(t, ordinary, "", "studio.materialize", false)
}

func TestDocOptInVisibility(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(strconv.FormatBool(enabled), func(t *testing.T) {
			f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
			s := f.server
			s.conversation = "lead"
			s.recordReader = newTestRecordReader(wsagent.Record{ReplyID: "lead", Lead: true, DashboardControlAccess: enabled})
			s.dashboardControlEffective = enabled
			s.daemonControl = newFakeGuideHost()
			s.convHistoryListed = enabled
			s.conv = &fakeConvHost{access: map[string]bool{"lead": enabled}}
			s.extChat = extChatTestHost(t)
			if enabled {
				s.extChatListed = []string{"chat-test"}
			}
			for _, name := range []string{daemonTabsTool, convSessionsTool, extChatSearchTool} {
				assertDocVisibility(t, s, f.key, name, enabled)
			}
		})
	}
	// Live revocation narrows discovery even while start-time snapshots
	// continue advertising opt-in schemas.
	t.Run("live revocation", func(t *testing.T) {
		f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
		s := f.server
		s.conversation = "lead"
		s.convHistoryListed = true
		s.conv = &fakeConvHost{access: map[string]bool{"lead": false}}
		s.extChat = extChatTestHost(t)
		s.extChatListed = []string{"chat-test"}
		s.recordReader = newTestRecordReader(wsagent.Record{ReplyID: "lead", Lead: true, ClosedAt: "closed"})
		assertDocVisibility(t, s, f.key, convSessionsTool, false)
		assertDocVisibility(t, s, f.key, extChatSearchTool, false)
	})
}

func TestDocCutoverVisibility(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(strconv.FormatBool(enabled), func(t *testing.T) {
			f := agentLeadFixture(t, wsManifests(), newFakePiAgents())
			if enabled {
				hosted := &execjob.Hosted{}
				f.server.conversation = "lead"
				f.server.execCutover = wsagent.BackendWerk
				f.server.exec = func() *execjob.Hosted { return hosted }
				f.server.fileWrites = &FileWriteSession{
					Root: f.root, Authority: wsfs.AuthorityFull,
					Record: func(context.Context, FileWriteCall) error {
						t.Fatal("documentation executed a file mutation")
						return nil
					},
				}
			}
			names := append(slices.Clone(cutoverExecTools), fsReadToolNames...)
			names = append(names, "fs.edit", "fs.write")
			for _, name := range names {
				assertDocVisibility(t, f.server, f.key, name, enabled && f.server.toolSchemaVisible(name))
			}
		})
	}
}

func TestDocVisibleTransformations(t *testing.T) {
	t.Run("forwarding worker", func(t *testing.T) {
		setupMailboxTestEnv(t)
		t.Setenv(wsagent.EnvPiToken, "token")
		t.Setenv(wsagent.EnvPiEndpoint, "http://127.0.0.1:1")
		t.Setenv(envAllowedTools, strings.Join(wsagent.AgentWSTools, ","))
		root := t.TempDir()
		s := NewServer(root, "test")
		defer s.Close()
		key, err := s.sessions.mint(root, roleDelegate, "")
		if err != nil {
			t.Fatal(err)
		}
		var detail map[string]any
		raw := docJSON(t, s, key, map[string]any{"tool": "agent.spawn"}, &detail)
		for _, fragment := range []string{"Your own ws session key, from your instructions.", "your own working directory"} {
			if !strings.Contains(raw, fragment) {
				t.Fatalf("worker wording missing %q: %s", fragment, raw)
			}
		}
	})
	for _, enabled := range []bool{false, true} {
		t.Run("compact summary "+strconv.FormatBool(enabled), func(t *testing.T) {
			var agents AgentHost = newFakePiAgents()
			if enabled {
				agents = fakePiAgentsLeadModeWS{newFakePiAgents()}
			}
			f := agentLeadFixture(t, wsManifests(), agents)
			if enabled {
				f.server.conversation = "lead"
			}
			var detail map[string]any
			raw := docJSON(t, f.server, f.key, map[string]any{"tool": "compact"}, &detail)
			schema := detail["input_schema"].(map[string]any)
			props := schema["properties"].(map[string]any)
			hint, _ := props["hint"].(map[string]any)
			if len(props) != 2 || props["session_key"] == nil || hint["description"] != "Optional key context hint passed to the compactor." ||
				strings.Contains(detail["signature"].(string), "summary?") {
				t.Fatalf("compact schema=%v signature=%q: %s", props, detail["signature"], raw)
			}
			// Search covers visible tool descriptions, not parameter text.
			search := docList(t, f.server, f.key, map[string]any{"query": "Self-compaction prose and reread paths"})
			if search.Count != 0 {
				t.Fatal("search consulted parameter text")
			}
			search = docList(t, f.server, f.key, map[string]any{"query": "Trigger session compaction"})
			if !slices.ContainsFunc(search.Tools, func(e docEntry) bool { return e.CanonicalName == "compact" }) {
				t.Fatal("visible description not searchable")
			}
		})
	}
}

// Search uses tool-level prose. A term moved into a parameter or return
// shape is still visible in exact lookup but no longer helps find the tool.
func TestDocCoreDiscoveryTerms(t *testing.T) {
	s, key := doTestServer(t)
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"lead-only", []string{bootstrapToolName, "workflow_manual", "workflow_state", "config.tune"}},
		{"plan_stem", []string{"playbook.render"}},
		{"RFC 7396", []string{"agenda.set"}},
		{"summary", []string{"agenda.list"}},
		{"defer", []string{"todo.check"}},
		{"tuning", []string{"config.list"}},
		{"knob", []string{"config.list"}},
		{"xlarge", []string{"config.resolve_agent"}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			list := docList(t, s, key, map[string]any{"query": tc.query})
			for _, name := range tc.want {
				if !slices.ContainsFunc(list.Tools, func(e docEntry) bool { return e.CanonicalName == name }) {
					t.Errorf("search for %q missed %s", tc.query, name)
				}
			}
		})
	}
}

func TestDocFerruleObscurityAndNamespace(t *testing.T) {
	for _, ns := range []string{"ws", "wsflow"} {
		t.Run(ns, func(t *testing.T) {
			checkFerruleDoc(t, ns)
		})
	}
}

func checkFerruleDoc(t *testing.T, ns string) {
	t.Helper()
	setupMailboxTestEnv(t)
	t.Setenv(envNamespace, ns)
	root := t.TempDir()
	s := newWSFlowDocServer(root)
	defer s.Close()
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	reserved := "Reserved workflow primitive. See " + ns + ":workflow-manual before use."
	wire := publicToolDefinition(generatedToolDefsByNames(bootstrapToolName)[0], bootstrapToolName, ns)
	if wire["description"] != reserved {
		t.Fatalf("wire description = %q, want %q", wire["description"], reserved)
	}
	for _, args := range []map[string]any{{"tool": bootstrapToolName}, {"query": bootstrapToolName}} {
		args["session_key"] = key
		text := toolText(t, callToolOnce(t, s, 1, "doc", args))
		if !strings.Contains(text, reserved) || strings.Contains(text, "parent_session_key") || (ns != "ws" && strings.Contains(text, "ws:")) {
			t.Fatal(text)
		}
		if args["tool"] != nil && text != reserved {
			t.Fatal("ferrule exposes more than reserved text")
		}
	}
	var exact map[string]any
	docJSON(t, s, key, map[string]any{"tool": bootstrapToolName}, &exact)
	if !reflect.DeepEqual(exact, map[string]any{"description": reserved}) {
		t.Fatal(exact)
	}
	overview := docList(t, s, key, map[string]any{"query": "lead-only"})
	if !slices.ContainsFunc(overview.Tools, func(e docEntry) bool { return e.CanonicalName == bootstrapToolName }) {
		t.Fatal("lead-only guidance must remain searchable")
	}
	for _, e := range overview.Tools {
		if e.CanonicalName == bootstrapToolName && e.Brief != reserved {
			t.Fatal(e)
		}
	}
	for _, query := range []string{"root", "capability", "format", "parent_session_key", "coordination lineage"} {
		list := docList(t, s, key, map[string]any{"query": query})
		if slices.ContainsFunc(list.Tools, func(e docEntry) bool { return e.CanonicalName == bootstrapToolName }) {
			t.Fatalf("private ferrule parameter searchable via %q", query)
		}
	}
	var detail map[string]any
	raw := docJSON(t, s, key, map[string]any{"tool": "doc"}, &detail)
	if !strings.HasPrefix(detail["signature"].(string), ns+".doc(") || (ns != "ws" && strings.Contains(raw, "visible ws tools")) {
		t.Fatal(raw)
	}
	text := toolText(t, callToolOnce(t, s, 1, "doc", map[string]any{"session_key": key}))
	if !strings.Contains(text, ns+"/doc(") || (ns != "ws" && strings.Contains(text, "ws/doc(")) {
		t.Fatal(text)
	}
}

func TestDocMailboxPiggyback(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv(envMailbox, "alice@worktree")
	a := NewServer(root, "test")
	defer a.Close()
	keyA := mailboxLogin(t, a, 1, root)
	t.Setenv(envMailbox, "")
	b := NewServer(root, "test")
	defer b.Close()
	keyB := mailboxLogin(t, b, 1, root)
	callToolWithKey(t, b, 2, keyB, "mailbox.send", map[string]any{"to": "alice@worktree", "content": "doc mail"})
	docList(t, a, keyA, nil)
	text := callToolWithKey(t, a, 3, keyA, "doc", map[string]any{"tool": "doc"})
	if !strings.Contains(text, "unread 1") {
		t.Fatalf("doc lost mailbox badge: %s", text)
	}
}

func TestCompanionAllowlistCanonicalNames(t *testing.T) {
	t.Parallel()

	if !companionBodyBaseAllows("project_tree") || !companionWorkAllowsWithoutApproval("project_tree", nil) {
		t.Fatal("canonical project_tree must be companion-accessible")
	}
	registered := map[string]bool{}
	for _, tool := range tools() {
		registered[tool["name"].(string)] = true
	}
	// Only case literals in these functions are exact tool names; prefix
	// predicates and argument values are intentionally outside this check.
	source, err := os.ReadFile("server_inventory.go")
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "server_inventory.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	targets := []string{"companionBodyBaseAllows", "companionBodyPhonePostureAllows", "companionWorkAllowsWithoutApproval"}
	found := 0
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || !slices.Contains(targets, fn.Name.Name) {
			continue
		}
		found++
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			clause, ok := node.(*ast.CaseClause)
			if !ok {
				return true
			}
			for _, expr := range clause.List {
				lit, ok := expr.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				name, err := strconv.Unquote(lit.Value)
				if err != nil || !registered[name] {
					t.Errorf("%s references unregistered tool %q", fn.Name.Name, name)
				}
			}
			return true
		})
	}
	if found != len(targets) {
		t.Fatalf("found %d allowlists", found)
	}
	for _, name := range []string{"doc", "do", "project_tree"} {
		if !registered[name] || !companionBodyBaseAllows(name) || !companionWorkAllowsWithoutApproval(name, nil) {
			t.Fatal(name)
		}
	}
	if !companionBodyPhonePostureAllows("doc") {
		t.Fatal("phone posture refuses doc")
	}
	if !slices.Contains(wsagent.ChildSafeWSTools, "doc") || !slices.Contains(wsagent.AgentWSTools, "doc") {
		t.Fatal("child loadouts missing doc")
	}
}

func TestDocPreservesRootAdditionalPropertiesInSignature(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	s := newWSFlowDocServer(root)
	defer s.Close()
	leadKey, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	raw := callToolOnce(t, s, 1, "doc", map[string]any{"session_key": leadKey, "tool": "route.resolve_implement"})
	if callResponseIsError(t, raw) {
		t.Fatalf("doc text error: %s", raw)
	}
	text := toolText(t, raw)
	if !strings.Contains(text, "[key: string]: unknown") {
		t.Fatalf("doc text signature missing index signature:\n%s", text)
	}
	var payload map[string]any
	docJSON(t, s, leadKey, map[string]any{"tool": "route.resolve_implement"}, &payload)
	sig, _ := payload["signature"].(string)
	if !strings.Contains(sig, "[key: string]: unknown") {
		t.Fatalf("doc json signature missing index signature: %q", sig)
	}
}

func TestDocTextCompaction(t *testing.T) {
	t.Parallel()

	makeParam := func(name string, schema map[string]any, optional bool) ToolCatalogParameterDetail {
		return ToolCatalogParameterDetail{ToolCatalogParam: ToolCatalogParam{Name: name, TSType: catalogSchemaType(schema), Description: func() string { v, _ := schema["description"].(string); return v }(), Optional: optional}, Schema: schema}
	}
	for _, schema := range []map[string]any{
		{"type": "string", "description": "unique prose"},
		{"type": "boolean", "description": "unique prose"},
		{"type": "string", "enum": []string{"worktree", "clone"}, "description": "unique prose"},
		{"type": "integer", "enum": []any{0, 1, 2}, "description": "unique prose"},
	} {
		param := makeParam("value", schema, false)
		text := formatDocDetail(ToolCatalogDetail{Parameters: []ToolCatalogParameterDetail{param}})
		if strings.Contains(text, "schema:") || strings.Contains(text, "enum=") || strings.Count(text, "unique prose") != 1 {
			t.Fatal(text)
		}
	}
	residual := map[string]any{
		"minimum": 1, "maximum": 9, "exclusiveMinimum": 0, "exclusiveMaximum": 10, "multipleOf": 2,
		"minLength": 1, "maxLength": 9, "pattern": "x", "format": "uri", "minItems": 1, "maxItems": 4, "uniqueItems": true,
		"default": 0, "const": 2, "additionalProperties": false, "required": []string{"child"},
		"properties": map[string]any{"child": map[string]any{"description": "nested prose", "minimum": 2}},
		"items":      map[string]any{"type": "string", "maxLength": 3},
		"anyOf":      []any{map[string]any{"type": "string"}}, "oneOf": []any{}, "allOf": []any{}, "not": map[string]any{"type": "null"},
		"unknownKeyword": map[string]any{"future": true},
	}
	schema := map[string]any{"type": "string", "description": "outer prose"}
	for k, v := range residual {
		schema[k] = v
	}
	param := makeParam("value", schema, false)
	// Force a type that represents only the top-level type, retaining compositions.
	param.TSType = "string"
	before := catalogLiteral(schema)
	if got := docResidualSchema(param); !reflect.DeepEqual(got, residual) {
		t.Fatalf("residual: %#v", got)
	}
	text := formatDocDetail(ToolCatalogDetail{Parameters: []ToolCatalogParameterDetail{param}})
	if !strings.Contains(text, "schema: "+catalogLiteral(residual)) || catalogLiteral(schema) != before {
		t.Fatal(text)
	}
	for _, optional := range []bool{true, false} {
		key := makeParam("session_key", map[string]any{"type": "string", "description": sessionKeyPropertyDescription}, optional)
		format := makeParam("format", map[string]any{"type": "string", "enum": []string{"text", "json"}}, !optional)
		detail := ToolCatalogDetail{Parameters: []ToolCatalogParameterDetail{key, format}}
		before := catalogLiteral(docDetailPayload(detail))
		text := formatDocDetail(detail)
		required := func(optional bool) string {
			if optional {
				return "optional"
			}
			return "required"
		}
		want := "Common: session_key: string (" + required(optional) + "), format: \"text\" | \"json\" (" + required(!optional) + ")"
		if !strings.Contains(text, want) || strings.Contains(text, "Parameters:") || strings.Contains(text, "- session_key:") {
			t.Fatal(text)
		}
		if catalogLiteral(docDetailPayload(detail)) != before {
			t.Fatal("text changed JSON payload")
		}
	}
	for _, tc := range []struct {
		name   string
		schema map[string]any
	}{
		{"format", map[string]any{"type": "string", "enum": []string{"json", "xml"}}},
		{"format", map[string]any{"type": "string", "enum": []string{"text", "json"}, "default": "text"}},
		{"format", map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Tool-specific instructions"}},
		{"session_key", map[string]any{"type": "string", "pattern": "custom"}},
		{"session_key", map[string]any{"type": "string", "description": "Custom identity semantics"}},
	} {
		text := formatDocDetail(ToolCatalogDetail{Parameters: []ToolCatalogParameterDetail{makeParam(tc.name, tc.schema, true)}})
		if !strings.Contains(text, "Parameters:") || strings.Contains(text, "Common:") {
			t.Fatal(text)
		}
	}
	for _, schema := range []map[string]any{
		{"type": "integer"},
		{"type": "string", "enum": []any{map[string]any{"x": 1}}},
		{"type": "string", "enum": []string{"a", "b"}, "anyOf": []any{map[string]any{"type": "boolean"}}},
	} {
		param := makeParam("value", schema, false)
		if len(docResidualSchema(param)) == 0 {
			t.Fatal("lost residual", schema)
		}
	}
}

func TestDocTextPreservesJSON(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"note.write", "conv.board"} {
		tools := generatedToolDefsByNames(name)
		if len(tools) == 0 {
			t.Fatalf("missing %s", name)
		}
		detail, ok := ToolCatalogDetailForTool(tools[0], BriefCatalogOptions{})
		if !ok {
			t.Fatal(name)
		}
		before := catalogLiteral(docDetailPayload(detail))
		payload := docDetailPayload(detail)
		if payload["returns"] != detail.ReturnShape {
			t.Fatal("missing return shape", payload)
		}
		if len(payload) != 10 {
			t.Fatal("JSON field set changed beyond additive returns", payload)
		}
		for _, key := range []string{"name", "canonical_name", "tier", "brief", "description", "signature", "return_type", "parameters", "input_schema"} {
			if _, ok := payload[key]; !ok {
				t.Fatal("missing JSON field", key)
			}
		}
		for i, param := range payload["parameters"].([]map[string]any) {
			source := detail.Parameters[i]
			want := map[string]any{"name": source.Name, "type": source.TSType, "required": !source.Optional, "description": source.Description, "schema": source.Schema}
			if !reflect.DeepEqual(param, want) {
				t.Fatal("JSON parameter changed", param)
			}
		}
		text := formatDocDetail(detail)
		if text == "" {
			t.Fatal("empty text")
		}
		if before != catalogLiteral(docDetailPayload(detail)) {
			t.Fatal("JSON mutated")
		}
	}
}

func TestDocChildConnectionIdentity(t *testing.T) {
	s, parent := doTestServer(t)
	t.Setenv(envHostedSessionKey, "")
	t.Setenv(envHostedSession, "")
	t.Setenv(wsagent.EnvPermissionLevel, "workdir-write")
	child, err := s.sessions.mint(s.root, roleDelegate, parent)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := s.sessions.mint(s.root, roleLeaf, parent)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(wsagent.EnvAgentSessionKey, child)
	assertDocVisibility(t, s, "", "git.commit", true)
	list := docList(t, s, "", map[string]any{"namespace": "git"})
	if !slices.ContainsFunc(list.Tools, func(e docEntry) bool { return e.CanonicalName == "git.commit" }) {
		t.Fatal(list)
	}
	for _, name := range []string{"git.commit", "git_commit"} {
		var detail map[string]any
		docJSON(t, s, "", map[string]any{"tool": name}, &detail)
		if detail["canonical_name"] != "git.commit" {
			t.Fatal(detail)
		}
	}
	assertDocVisibility(t, s, leaf, "git.commit", false)
	raw := callToolOnce(t, s, 1, "doc", map[string]any{"session_key": "invalid-doc-key", "tool": "git.commit"})
	if !callResponseIsError(t, raw) {
		t.Fatal(raw)
	}
	args := map[string]any{}
	if s.hostedSessionKey() != "" || s.hostedSessionKeyRule("todo.list", args) != "" || len(args) != 0 {
		t.Fatal("child identity granted hosted authority")
	}
	t.Setenv(wsagent.EnvAgentSessionKey, "")
	assertDocVisibility(t, s, "", "git.commit", false)
}

func TestDocToolDirectReadOnlyExec(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	s := newWSFlowDocServer(t.TempDir())
	defer s.Close()
	s.conversation, s.execCutover = "lead", "codex"
	s.exec = func() *execjob.Hosted { return &execjob.Hosted{} }
	s.fileWrites = &FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityReadOnly}
	key, err := s.sessions.mint(s.root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"exec.shell", "exec.run", "exec.tail", "exec.list", "exec.stop"} {
		assertDocVisibility(t, s, key, name, true)
	}
	for _, name := range []string{"ws.exec.shell", "ws/exec.shell"} {
		var detail map[string]any
		docJSON(t, s, key, map[string]any{"tool": name}, &detail)
	}
	// Discovery uses a zero-value host; check admission without executing it.
	// Real checked inner launches are covered by TestDoImmutableReadOnlyExecParity.
	resp := s.preDispatchCheck(context.Background(), doRequest(json.RawMessage("1"),
		"exec.shell", map[string]any{"session_key": key, "cmd": "git log"}, nil))
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	s.exec = nil
	assertDocVisibility(t, s, key, "exec.shell", false)
	assertDocVisibility(t, s, key, "fs.write", false)
	assertDocVisibility(t, s, key, "git.commit", false)
	if refusal := s.permissionRefusal("exec.shell", map[string]any{"command": "git log"}); refusal != "" {
		t.Fatal(refusal)
	}
	refusal := s.permissionRefusal("exec.shell", map[string]any{"command": "git log", "shell": "sh"})
	if !strings.Contains(refusal, "without a custom shell") {
		t.Fatal(refusal)
	}
}

func TestDocToolEffectiveFSTiers(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	s := newWSFlowDocServer(t.TempDir())
	defer s.Close()
	s.conversation, s.execCutover = "lead", "codex"
	s.fileWrites = &FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
	key, err := s.sessions.mint(s.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fs.read", "fs.grep", "fs.glob", "fs.list", "fs.write", "fs.edit"} {
		var detail map[string]any
		docJSON(t, s, key, map[string]any{"tool": name}, &detail)
		if detail["tier"] != float64(ToolTierDirect) {
			t.Fatalf("%s: %v", name, detail)
		}
		overview := docList(t, s, key, map[string]any{"tier": 0})
		if !slices.ContainsFunc(overview.Tools, func(e docEntry) bool { return e.CanonicalName == name && e.Tier == ToolTierDirect }) {
			t.Fatalf("missing direct %s", name)
		}
	}
}

func TestDocToolReadOnlyFSTiers(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	s := newWSFlowDocServer(t.TempDir())
	defer s.Close()
	s.conversation, s.execCutover = "child", "codex"
	s.fileWrites = &FileWriteSession{Root: s.root, Authority: wsfs.AuthorityReadOnly}
	key, err := s.sessions.mint(s.root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range fsReadToolNames {
		var d map[string]any
		docJSON(t, s, key, map[string]any{"tool": name}, &d)
		if d["tier"] != float64(ToolTierDirect) {
			t.Fatal(d)
		}
	}
	for _, name := range []string{"fs.write", "fs.edit"} {
		assertDocVisibility(t, s, key, name, false)
	}
}

func TestDocFormatDetailDescriptionDedup(t *testing.T) {
	t.Parallel()

	makeDetail := func(brief, desc string, params []ToolCatalogParameterDetail, returnShape string) ToolCatalogDetail {
		return ToolCatalogDetail{
			Name:          "sample.tool",
			CanonicalName: "sample.tool",
			Tier:          ToolTierCore,
			Brief:         brief,
			Description:   desc,
			Signature:     "ws.sample.tool(args?: { x?: string }): string;",
			ReturnType:    "string",
			ReturnShape:   returnShape,
			Parameters:    params,
			InputSchema:   map[string]any{"type": "object", "properties": map[string]any{}},
		}
	}
	paramX := ToolCatalogParameterDetail{
		ToolCatalogParam: ToolCatalogParam{Name: "x", TSType: "string", Optional: true, Description: "Sample input."},
		Schema:           map[string]any{"type": "string", "description": "Sample input."},
	}
	commonKey := ToolCatalogParameterDetail{
		ToolCatalogParam: ToolCatalogParam{Name: "session_key", TSType: "string", Optional: false, Description: sessionKeyPropertyDescription},
		Schema:           map[string]any{"type": "string", "description": sessionKeyPropertyDescription},
	}

	t.Run("exact equal omitted without stray blank lines", func(t *testing.T) {
		detail := makeDetail("Inspect worktree state.", "Inspect worktree state.", []ToolCatalogParameterDetail{paramX}, "")
		beforeJSON := catalogLiteral(docDetailPayload(detail))
		got := formatDocDetail(detail)
		want := strings.Join([]string{
			"sample.tool T1 — Inspect worktree state.",
			"",
			"ws.sample.tool(args?: { x?: string }): string;",
			"",
			"Parameters:",
			"",
			"- x: string (optional) — Sample input.",
		}, "\n")
		if got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
		if payload := docDetailPayload(detail); payload["description"] != "Inspect worktree state." || catalogLiteral(payload) != beforeJSON {
			t.Fatalf("JSON payload lost full description: %#v", payload)
		}
	})

	t.Run("exact equal with common and returns only", func(t *testing.T) {
		detail := makeDetail("Inspect worktree state.", "Inspect worktree state.", []ToolCatalogParameterDetail{commonKey}, "{ ok: boolean }")
		got := formatDocDetail(detail)
		want := strings.Join([]string{
			"sample.tool T1 — Inspect worktree state.",
			"",
			"ws.sample.tool(args?: { x?: string }): string;",
			"",
			"Common: session_key: string (required)",
			"",
			"Returns:",
			"{ ok: boolean }",
		}, "\n")
		if got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("prefix prints trimmed remainder", func(t *testing.T) {
		fullDesc := "Stop a running job.   Answers non-error status while cleanup drains."
		detail := makeDetail("Stop a running job.", fullDesc, []ToolCatalogParameterDetail{commonKey}, "")
		got := formatDocDetail(detail)
		want := strings.Join([]string{
			"sample.tool T1 — Stop a running job.",
			"",
			"ws.sample.tool(args?: { x?: string }): string;",
			"",
			"Answers non-error status while cleanup drains.",
			"",
			"Common: session_key: string (required)",
		}, "\n")
		if got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
		if payload := docDetailPayload(detail); payload["description"] != fullDesc {
			t.Fatalf("JSON payload altered description: %q", payload["description"])
		}
	})

	t.Run("prefix with spaces-only remainder omits description block", func(t *testing.T) {
		detail := makeDetail("Brief sentence.", "Brief sentence.   ", nil, "")
		got := formatDocDetail(detail)
		want := "sample.tool T1 — Brief sentence.\n\nws.sample.tool(args?: { x?: string }): string;"
		if got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("empty description omitted cleanly", func(t *testing.T) {
		detail := makeDetail("Brief only.", "", []ToolCatalogParameterDetail{paramX}, "")
		got := formatDocDetail(detail)
		want := strings.Join([]string{
			"sample.tool T1 — Brief only.",
			"",
			"ws.sample.tool(args?: { x?: string }): string;",
			"",
			"Parameters:",
			"",
			"- x: string (optional) — Sample input.",
		}, "\n")
		if got != want {
			t.Fatalf("got:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("mid-text brief and non-space prefix are not deduped", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			brief string
			desc  string
		}{
			{"mid-text", "Read file.", "Helper. Read file. Returns UTF-8."},
			{"no-space-boundary", "Read", "Reads a file safely."},
			{"empty-brief-leading-space", "", " Leading detail."},
		} {
			t.Run(tc.name, func(t *testing.T) {
				detail := makeDetail(tc.brief, tc.desc, nil, "")
				got := formatDocDetail(detail)
				if !strings.Contains(got, "\n\n"+tc.desc) {
					t.Fatalf("unexpected dedup for %s:\n%q", tc.name, got)
				}
				if payload := docDetailPayload(detail); payload["description"] != tc.desc {
					t.Fatalf("JSON payload altered description: %q", payload["description"])
				}
			})
		}
	})
}

func TestDocCommonParameterFolding(t *testing.T) {
	t.Parallel()

	makeParam := func(name string, schema map[string]any, optional bool) ToolCatalogParameterDetail {
		desc, _ := schema["description"].(string)
		return ToolCatalogParameterDetail{
			ToolCatalogParam: ToolCatalogParam{
				Name:        name,
				TSType:      catalogSchemaType(schema),
				Optional:    optional,
				Description: desc,
			},
			Schema: schema,
		}
	}

	formatDescriptions := []string{
		"",
		"Output format.",
		"Output format: text or json.",
		"\"json\" for structured output.",
		"json for structured output; compact text otherwise.",
	}
	formatSchemas := []struct {
		label  string
		schema map[string]any
		wantTS string
	}{
		{"plain-string", map[string]any{"type": "string"}, "string"},
		{"text-json-enum", map[string]any{"type": "string", "enum": []string{"text", "json"}}, "\"text\" | \"json\""},
		{"json-text-enum", map[string]any{"type": "string", "enum": []string{"json", "text"}}, "\"json\" | \"text\""},
	}
	for _, shape := range formatSchemas {
		for _, desc := range formatDescriptions {
			schema := make(map[string]any, len(shape.schema)+1)
			for k, v := range shape.schema {
				schema[k] = v
			}
			if desc != "" {
				schema["description"] = desc
			}
			param := makeParam("format", schema, true)
			if !docCommonParameter(param) {
				t.Errorf("format (%s, desc=%q) did not fold", shape.label, desc)
			}
			text := formatDocDetail(ToolCatalogDetail{
				Name:       "t",
				Brief:      "b",
				Signature:  "ws.t(): string;",
				Parameters: []ToolCatalogParameterDetail{param},
			})
			wantCommon := "Common: format: " + shape.wantTS + " (optional)"
			if !strings.Contains(text, wantCommon) || strings.Contains(text, "Parameters:") {
				t.Errorf("format (%s, desc=%q) output:\n%s", shape.label, desc, text)
			}
		}
	}

	sessionKeyDescriptions := []string{
		"",
		"Your ws session key.",
		"Caller's ws session key.",
		"Session key.",
	}
	for _, desc := range sessionKeyDescriptions {
		for _, optional := range []bool{false, true} {
			schema := map[string]any{"type": "string"}
			if desc != "" {
				schema["description"] = desc
			}
			param := makeParam("session_key", schema, optional)
			if !docCommonParameter(param) {
				t.Errorf("session_key (desc=%q, optional=%v) did not fold", desc, optional)
			}
			text := formatDocDetail(ToolCatalogDetail{
				Name:       "t",
				Brief:      "b",
				Signature:  "ws.t(): string;",
				Parameters: []ToolCatalogParameterDetail{param},
			})
			req := "required"
			if optional {
				req = "optional"
			}
			if !strings.Contains(text, "Common: session_key: string ("+req+")") || strings.Contains(text, "Parameters:") {
				t.Errorf("session_key (desc=%q, optional=%v) output:\n%s", desc, optional, text)
			}
		}
	}

	negativeCases := []struct {
		label  string
		name   string
		schema map[string]any
	}{
		{"format-explicit-default", "format", map[string]any{"type": "string", "enum": []string{"text", "json"}, "default": "text"}},
		{"format-non-text-json-enum", "format", map[string]any{"type": "string", "enum": []string{"json", "xml"}}},
		{"format-agent-list-caveat", "format", map[string]any{"type": "string", "description": "\"json\" for the full array. Set full=false for a compact JSON summary."}},
		{"format-fs-caveat", "format", map[string]any{"type": "string", "enum": []string{"text", "json"}, "description": "Defaults to text. format: \"json\" returns a JSON object string."}},
		{"format-doc-wording", "format", map[string]any{"type": "string", "description": "\"json\" for structured output; compact text by default."}},
		{"format-pattern-constraint", "format", map[string]any{"type": "string", "pattern": "^(text|json)$", "description": "Output format."}},
		{"format-unknown-schema", "format", map[string]any{"description": "Output format."}},
		{"session-key-lead-caller", "session_key", map[string]any{"type": "string", "description": "Caller's lead session key."}},
		{"session-key-lead-required", "session_key", map[string]any{"type": "string", "description": "Required. Your lead session key."}},
		{"session-key-descendants", "session_key", map[string]any{"type": "string", "description": "Caller's lead session key whose descendants should be enumerated."}},
		{"session-key-optional-semantic", "session_key", map[string]any{"type": "string", "description": "Optional ws session key for root-lead harness discovery."}},
		{"session-key-dashboard-adapter", "session_key", map[string]any{"type": "string", "description": "The adapter's session key: the ws session key of the session it feeds."}},
		{"session-key-cron-ignored", "session_key", map[string]any{"type": "string", "description": "Ignored."}},
		{"session-key-worker-wording", "session_key", map[string]any{"type": "string", "description": "Your own ws session key, from your instructions."}},
		{"session-key-residual-pattern", "session_key", map[string]any{"type": "string", "pattern": "^[a-z-]+$", "description": "Your ws session key."}},
		{"session-key-non-string", "session_key", map[string]any{"type": "integer", "description": "Your ws session key."}},
	}
	for _, tc := range negativeCases {
		t.Run(tc.label, func(t *testing.T) {
			param := makeParam(tc.name, tc.schema, true)
			if docCommonParameter(param) {
				t.Fatalf("%s unexpectedly folded into Common:", tc.label)
			}
			text := formatDocDetail(ToolCatalogDetail{
				Name:       "t",
				Brief:      "b",
				Signature:  "ws.t(): string;",
				Parameters: []ToolCatalogParameterDetail{param},
			})
			if !strings.Contains(text, "Parameters:") || strings.Contains(text, "Common:") {
				t.Fatalf("%s did not stay under Parameters:\n%s", tc.label, text)
			}
		})
	}
}

func TestDocOverviewQueryMatchesWireDescFullProse(t *testing.T) {
	t.Parallel()

	meta := ToolCatalogEntry{
		Name:           "fixture.slim",
		Brief:          "Short brief.",
		WireDesc:       "Compact ws/tool wire desc.",
		DocDescription: "Detailed ws/tool explanation mentioning unicorn_keyword.",
	}
	opts := BriefCatalogOptions{}
	if !docOverviewMatchesQuery("fixture.slim", "fixture.slim", meta.Brief, meta.WireDesc, meta, opts, "unicorn_keyword") {
		t.Fatal("query did not match full DocDescription for @wireDesc tool")
	}
	if !docOverviewMatchesQuery("fixture.slim", "fixture.slim", meta.Brief, meta.WireDesc, meta, opts, "compact ws/tool") {
		t.Fatal("query did not match visible WireDesc")
	}
	// A runtime-rewritten visible description takes precedence and does not consult DocDescription.
	if docOverviewMatchesQuery("fixture.slim", "fixture.slim", meta.Brief, "Runtime override description.", meta, opts, "unicorn_keyword") {
		t.Fatal("runtime-rewritten description unexpectedly matched static DocDescription")
	}
	// Non-ws namespace matches namespaced DocDescription when visible description matches namespaced WireDesc.
	nsOpts := BriefCatalogOptions{Namespace: "wsflow"}
	if !docOverviewMatchesQuery("fixture.slim", "fixture.slim", meta.Brief, "Compact wsflow/tool wire desc.", meta, nsOpts, "detailed wsflow/tool") {
		t.Fatal("namespaced DocDescription did not match query")
	}
}

// Parameter and return details are only visible after finding the tool.
func TestDocCapabilityKeywords(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	s := newWSFlowDocServer(root)
	defer s.Close()
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ query, tool string }{
		{"patch", "git.diff"},
		{"snapshot OIDs", "git.merge_plan"},
		{"read-only", "git.merge_base"},
		{"read-only", "git.merge_plan"},
		{"housekeeping", "worktree.acquire"},
		{"active_jobs", "worktree.acquire"},
		{"runtime_snapshot", "worktree.list"},
		{"active_jobs", "worktree.list"},
		{"glob", "note.query"},
		{"expose_to_workers", "note.query"},
		{"workflow_manual", "note.query"},
		{"inbox", "mailbox.send"},
		{"lookup_peers", "mailbox.send"},
		{"group mail", "mailbox.recipients"},
		{"counterparty", "mailbox.history"},
		{"nonblocking", "mailbox.send"},
		{"nonblocking", "mailbox.recv"},
		{"body", "mailbox.read"},
		{"read-only", "mailbox.history"},
		{"read-only", "mailbox.read"},
		{"read-only", "mailbox.recipients"},
	} {
		t.Run(tc.tool+"/"+tc.query, func(t *testing.T) {
			ns, _, _ := strings.Cut(tc.tool, ".")
			list := docList(t, s, key, map[string]any{"namespace": ns, "query": tc.query})
			if !slices.ContainsFunc(list.Tools, func(e docEntry) bool { return e.CanonicalName == tc.tool }) {
				t.Errorf("query %q missed %s in %v", tc.query, tc.tool, list.Tools)
			}
		})
	}
}

func TestDocStudioDaemonSessionDiscoveryTerms(t *testing.T) {
	check := func(t *testing.T, s *Server, key, tool string, terms ...string) {
		t.Helper()
		for _, term := range terms {
			list := docList(t, s, key, map[string]any{"query": term})
			if !slices.ContainsFunc(list.Tools, func(e docEntry) bool { return e.CanonicalName == tool }) {
				t.Errorf("search for %q missed %s", term, tool)
			}
		}
	}
	t.Run("studio", func(t *testing.T) {
		s, key, _ := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
		check(t, s, key, "studio.inspect", "inherited_clips_v2", "state_machine_source")
		check(t, s, key, "studio.preview", "std_ref", "clip_key", "time_sec")
		check(t, s, key, "studio.capture", "inter-frame motion")
	})
	t.Run("guide", func(t *testing.T) {
		s, key, _, _ := bodyGuideConnection(t, wsagent.BackendClaude)
		check(t, s, key, daemonHighlightTool, "bubble", "after_click_message", "finish_label")
		check(t, s, key, daemonDOMTool, "tab_id", "generation")
		check(t, s, key, daemonMonitorTool, "opt-in")
	})
	t.Run("lead", func(t *testing.T) {
		s, key := doTestServer(t)
		check(t, s, key, "session.call_user", "disarm", "alarm_id", "topic", "discussion")
		check(t, s, key, "session.request_hire", "compaction", "owner-facing", "approval")
		check(t, s, key, "session.roster", "subagents")
		check(t, s, key, "cron", "unique", "offset")
	})
}
