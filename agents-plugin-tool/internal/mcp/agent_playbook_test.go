package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestInlinePlaybookRoleKeyMatrix(t *testing.T) {
	setupMailboxTestEnv(t)
	keys := NewAgentKeyStore()
	root, destination := t.TempDir(), t.TempDir()
	roles := map[string]toolRole{
		"worker": roleLead, "implementer": roleDelegate, "reviewer": roleDelegate,
		"delegate": roleDelegate, "leaf": roleLeaf, "": "",
	}
	for _, callerScope := range []toolRole{roleLead, roleDelegate, roleLeaf} {
		parent, err := keys.store.mint(root, callerScope, "")
		if err != nil {
			t.Fatal(err)
		}
		for role, expected := range roles {
			t.Run(string(callerScope)+"/"+role, func(t *testing.T) {
				key, credential, err := keys.MintPlaybookChild(destination, parent, role)
				if err != nil {
					t.Fatal(err)
				}
				reopened := NewAgentKeyStore()
				if err := reopened.EnsurePlaybookChild(destination, key, credential); err != nil {
					t.Fatalf("cold start rejected inline child: %v", err)
				}
				got, ok := reopened.store.lookup(key)
				want, wantParent := roleDelegate, ""
				if callerScope == roleLead && expected != "" {
					want, wantParent = expected, parent
				}
				if !ok || got.scope != want || got.parent != wantParent || got.root != destination || got.isTopLevelLead() {
					t.Fatalf("identity = %+v, want %s parent %s at %s", got, want, wantParent, destination)
				}
				dirs, err := reopened.store.dirs()
				if err != nil {
					t.Fatal(err)
				}
				if policy, ok := reopened.store.policyParentOf(dirs, key); !ok || policy != parent {
					t.Fatal("inline child lost policy lineage")
				}

				// A waiting conversation can outlive its pruned key record.
				sessionTestDelete(t, reopened.store, key)
				cold := NewAgentKeyStore()
				if err := cold.store.withSessionDB(dirs, func(db *sessionDB) error {
					db.mu.Lock()
					defer db.mu.Unlock()
					assertSessionRowMissing(t, db.db, key)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if _, ok := cold.store.lookup(key); ok {
					t.Fatal("deleted key still resolved before EnsurePlaybookChild")
				}
				if policy, ok := cold.store.policyParentOf(dirs, key); ok || policy != "" {
					t.Fatalf("deleted key kept policy lineage %q before EnsurePlaybookChild", policy)
				}
				if err := cold.EnsurePlaybookChild(destination, key, credential); err != nil {
					t.Fatalf("recover pruned key: %v", err)
				}
				recovered, ok := cold.store.lookup(key)
				if !ok || recovered != got {
					t.Fatalf("recovered identity = %+v, want %+v", recovered, got)
				}
				if policy, ok := cold.store.policyParentOf(dirs, key); !ok || policy != parent {
					t.Fatal("recovered key lost policy lineage")
				}
			})
		}
	}
	legacy, err := keys.Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewAgentKeyStore().Ensure(root, legacy); err != nil {
		t.Fatalf("cold start rejected legacy delegate: %v", err)
	}
}

func TestInlinePlaybookParser(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", ".", "../probe", "a/b", "a b", "a:", ":small", "a::large", "a:claude.small", "a:Large", "a:opus"} {
		if _, err := parseAgentPlaybookSpawn(map[string]any{"playbook": name, "prompt": "x"}, false); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, field := range []string{"tier", "playbook_context", "system_prompt", "system_prompt_path", "session_key", "format"} {
		args := map[string]any{"playbook": "probe:large", "prompt": "x", field: "value"}
		if _, err := parseAgentPlaybookSpawn(args, true); err == nil {
			t.Errorf("item accepted %q", field)
		}
	}
	got, err := parseAgentPlaybookSpawn(map[string]any{
		"playbook": "probe:large", "prompt": " x ", "session_key": "key", "format": "json",
	}, false)
	if err != nil || got.Authority != "read-only" || got.Prompt != " x " {
		t.Fatalf("standalone parse = %+v, %v", got, err)
	}
}

func TestInlinePlaybookForwardPayloadAndLegacyRefusal(t *testing.T) {
	setupMailboxTestEnv(t)
	for _, tc := range []struct {
		status    int
		body      string
		placement map[string]any
		authority string
		want      string
	}{
		{http.StatusCreated, `{"address":"id:child","status":"starting"}`, map[string]any{"worktree": "pool/wt"}, "full", "id:child"},
		{http.StatusCreated, `{"address":"id:child","status":"starting"}`, map[string]any{"cwd": "src"}, "workdir-write", "id:child"},
		{http.StatusNotFound, "unknown agent route\n", nil, "", "unsupported operation on the current daemon; use playbook.render then agent.spawn"},
		{http.StatusNotFound, "worktree missing", nil, "", "worktree missing"},
		{http.StatusForbidden, "unknown agent route", nil, "", "unknown agent route"},
	} {
		t.Run(tc.want+tc.authority, func(t *testing.T) {
			payload := make(chan map[string]any, 1)
			daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/by-token/"+spawnPlaybookTool) || r.Header.Get("Authorization") != "Bearer worker" {
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
				var args map[string]any
				if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
					t.Error(err)
				}
				payload <- args
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer daemon.Close()
			root := t.TempDir()
			s := NewServerWithOptions(ServerOptions{Root: root, Env: append(os.Environ(),
				wsagent.EnvPiToken+"=worker", wsagent.EnvPiEndpoint+"="+daemon.URL)})
			t.Cleanup(s.Close)
			key, err := s.sessions.mint(root, roleDelegate, "")
			if err != nil {
				t.Fatal(err)
			}
			args := map[string]any{"playbook": "probe:medium", "prompt": "work", "label": "probe label", "format": "json"}
			want := map[string]any{"playbook": "probe:medium", "prompt": "work", "label": "probe label", "authority": "read-only"}
			if tc.authority != "" {
				args["authority"], want["authority"] = tc.authority, tc.authority
			}
			for name, value := range tc.placement {
				args[name], want[name] = value, value
			}
			out := callToolWithKey(t, s, 1, key, spawnPlaybookTool, args)
			if !strings.Contains(out, tc.want) || (tc.status != http.StatusCreated && !strings.HasPrefix(out, spawnPlaybookTool+": ")) {
				t.Fatalf("dispatch output: %s", out)
			}
			if got := <-payload; !reflect.DeepEqual(got, want) {
				t.Fatalf("forwarded fields = %#v, want %#v", got, want)
			}
		})
	}
}

func TestInlinePlaybookLegacyFallbackKeepsCwd(t *testing.T) {
	setupMailboxTestEnv(t)
	launch := make(chan wsagent.AgentSpawnRequest, 1)
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/by-token/"+spawnPlaybookTool):
			http.Error(w, "unknown agent route", http.StatusNotFound)
		case strings.HasSuffix(r.URL.Path, "/by-token/agent.spawn"):
			var args wsagent.AgentSpawnRequest
			if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
				t.Error(err)
			}
			launch <- args
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"address":"id:child","status":"starting"}`))
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer daemon.Close()

	root := initGitRepo(t)
	s := NewServerWithOptions(ServerOptions{Root: root, RecordReader: &testRecordReader{}, Env: append(os.Environ(),
		wsagent.EnvPiToken+"=worker", wsagent.EnvPiEndpoint+"="+daemon.URL)})
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"playbook": "explore:medium", "cwd": "src", "prompt": "work", "label": "explore src"}
	inline := callToolWithKey(t, s, 1, key, spawnPlaybookTool, args)
	if !strings.Contains(inline, "unsupported operation on the current daemon; use playbook.render then agent.spawn") {
		t.Fatalf("inline capability miss: %s", inline)
	}

	rendered := callToolWithKey(t, s, 2, key, "playbook.render", map[string]any{
		"name": "explore", "tier_override": "medium",
	})
	path, tail, _ := strings.Cut(rendered, "\n")
	line, _, _ := strings.Cut(tail, "\n")
	tier, ok := strings.CutPrefix(line, "recommended-tier: ")
	if !ok || !strings.HasSuffix(tier, "medium") {
		t.Fatalf("fallback render did not preserve the requested size: %s", rendered)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}

	want := wsagent.AgentSpawnRequest{
		Prompt: "work", Label: "explore src", Cwd: "src", Authority: "read-only",
		Tier: tier, SystemPromptPath: path,
	}
	out := callToolWithKey(t, s, 3, key, "agent.spawn", map[string]any{
		"cwd": args["cwd"], "prompt": args["prompt"], "label": args["label"],
		"authority": "read-only", "tier": tier, "system_prompt_path": path,
	})
	if !strings.Contains(out, "id:child") {
		t.Fatalf("fallback spawn: %s", out)
	}
	if got := <-launch; got != want {
		t.Fatalf("fallback launch = %+v, want %+v", got, want)
	}
}

func TestInlinePlaybookEndToEnd(t *testing.T) {
	var f *dynamicRouterSpawnFixture
	var keys *AgentKeyStore
	f = newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) {
		keys = NewAgentKeyStore()
		opts.Keys = keys
		opts.TierRoles = func() ([]wsconfig.TierRole, error) {
			return []wsconfig.TierRole{{Name: "probe", Parent: "implement:*", Size: "small"}}, nil
		}
		opts.RenderAgentPlaybook = func(c wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
			if c.Parent.Kind == wsagent.ParentConversation && c.AllowedTools != strings.Join(wsagent.AgentWSTools, ",") {
				t.Errorf("forwarded render allowlist = %q", c.AllowedTools)
			}
			return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: c.Harness, Records: f.runner}, c, ref, resolve)
		}
	})
	probe := "---\nkind: render\ndelegates: true\nrole: worker\ntier: small\ntier-role: probe\nvariables:\n  - RoleModel\n---\n"
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"probe/probe.md":          probe + "claude model={{.RoleModel}}\n",
		"probe/probe.codex.md":    probe + "codex model={{.RoleModel}}\n",
		"internal/internal.md":    "---\nkind: internal\nrole: delegate\ntier: small\n---\nprivate supervisor instructions\n",
		"plain/plain.md":          "---\nkind: render\nrole: leaf\ntier: small\n---\nplain\n",
		"sub/sub.md":              "---\nkind: render\nrole: sublead\ntier: small\n---\nsublead\n",
		"tierless.md":             "---\nkind: render\n---\nno tier\n",
		"delegate-implementer.md": "---\nkind: render\nrole: implementer\ntier: small\n---\nplan\n",
	}))
	resolver := f.server.sessionResolver(f.key, builtinConfigDefaults())
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"implement":{"*":"claude.*"}},"bundles":{"probe-bundle":{"harness":"codex","model":"codex-bundle-test","effort":"high"}}}`), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"implement":{"*":"codex.*","medium":"probe-bundle"}}}`), wsconfig.ScopeProject); err != nil {
		t.Fatal(err)
	}
	setGlobalConfigForTest(t, f.server, f.key, wsconfig.ItemAgentTierRoutingDynamic, "true")

	mustRefuse := func(s *Server, key, name, want string, extra map[string]any) {
		t.Helper()
		args := map[string]any{"session_key": key, "playbook": name, "prompt": "work"}
		for k, v := range extra {
			args[k] = v
		}
		raw := callToolOnce(t, s, 2, spawnPlaybookTool, args)
		if !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), want) {
			t.Fatalf("refusal %s = %s", name, raw)
		}
	}
	for name, want := range map[string]string{
		"sub": "playbook.render", "whiteboard-explore": "whiteboard.explore",
		"tierless": "pass tierless:<size>", "missing": "missing",
		"internal": "no such rsrc playbook",
	} {
		mustRefuse(f.server, f.key, name, want, nil)
	}
	mustRefuse(f.server, f.key, "probe", "authority must be", map[string]any{"authority": "admin"})
	mustRefuse(f.server, f.key, "probe", "give cwd or worktree", map[string]any{"cwd": "a", "worktree": "b"})
	mustRefuse(f.server, f.key, "probe", "unknown", map[string]any{"system_prompt": "forbidden"})

	assertKeys := func(want int) {
		t.Helper()
		dirs, err := keys.store.dirs()
		if err != nil {
			t.Fatal(err)
		}
		all, err := keys.store.listKeys(dirs)
		if err != nil || len(all) != want {
			t.Fatalf("key count = %d, want %d: %v", len(all), want, err)
		}
	}
	assertKeys(1)
	assertNoPlans(t, f.root)
	launch := func(s *Server, key, name, authority string, number int) (wsagent.StartSpec, wsagent.Record, string) {
		t.Helper()
		args := map[string]any{"playbook": name, "prompt": "work", "format": "json"}
		if authority != "" {
			args["authority"] = authority
		}
		raw := callToolWithKey(t, s, 3, key, spawnPlaybookTool, args)
		var res wsagent.AgentSpawnResult
		if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
			t.Fatalf("inline spawn %s: %v", raw, err)
		}
		spec, _ := f.codexWork.waitStart(t, number)
		rec, ok := f.runner.RecordByReplyID(strings.TrimPrefix(res.Address, "id:"))
		if !ok || wsmailbox.ReplyID(rec.WSKey) != rec.ReplyID || spec.WSMCP.Env[wsagent.EnvAgentSessionKey] != rec.WSKey {
			t.Fatal("launch identity diverged from the runner or mailbox")
		}
		body, err := os.ReadFile(spec.Instructions)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(body), rec.WSKey) != 1 || strings.Contains(string(body), "**Your ws session_key:") ||
			!strings.Contains(string(body), "Your ws session key is `"+rec.WSKey+"`") ||
			!strings.Contains(string(body), "you are already authenticated, so do not mint, log in, or escalate credentials") {
			t.Fatal("instructions did not carry the runner's authoritative key exactly once")
		}
		return spec, rec, string(body)
	}
	_, first, _ := launch(f.server, f.key, "probe", "", 0)
	if first.Tier != "small" || first.Model != "codex-mini-test" {
		t.Fatalf("default launch: tier=%s model=%s", first.Tier, first.Model)
	}
	assertKeys(2)

	spec, parent, body := launch(f.server, f.key, "probe:medium", "workdir-write", 1)
	if spec.Model != "codex-bundle-test" || spec.Effort != "high" || parent.Tier != "medium" || !strings.Contains(body, "codex model=codex-med-test") {
		t.Fatalf("project binding/RoleModel: model=%s effort=%s tier=%s", spec.Model, spec.Effort, parent.Tier)
	}
	assertKeys(3)
	worker := NewServerWithOptions(ServerOptions{Root: f.root, Harness: wsagent.BackendCodex,
		Env: append(os.Environ(), EnvFromMap(spec.WSMCP.Env)...), RecordReader: f.runner, AgentBackends: f.runner})
	t.Cleanup(worker.Close)
	mustRefuse(worker, parent.WSKey, "probe:large", "above this conversation's own tier", nil)
	mustRefuse(worker, parent.WSKey, "probe", "above this session's own level", map[string]any{"authority": "full"})
	nestedSpec, nested, nestedBody := launch(worker, parent.WSKey, "probe", "", 2)
	if nestedSpec.PermissionLevel != wsagent.PermissionReadOnly || nested.Parent == nil || nested.Parent.ReplyID != parent.ReplyID {
		t.Fatal("forwarded launch lost authority or conversation lineage")
	}
	assertKeys(4)

	resources, err := worker.resolveRsrcRoot("")
	if err != nil {
		t.Fatal(err)
	}
	explicit, _, err := renderPlaybookBodyForCaller(worker, parent.WSKey, "", resources,
		"probe", nil, f.cfg, "", "", "", nil, "small", false)
	if err != nil || !strings.Contains(nestedBody, explicit) {
		t.Fatalf("forwarded body diverged from explicit destination render: %v, explicit %q, child %q", err, explicit, nestedBody)
	}
	if !strings.Contains(explicit, "`ws/mailbox.send to the returned agent address`") || strings.Contains(explicit, "resume_agent") {
		t.Fatalf("inline render lost the hosted caller's delegation terminology: %s", explicit)
	}
	entry, ok := keys.store.lookup(nested.WSKey)
	if nested.PlaybookCredential == nil || *nested.PlaybookCredential != (wsagent.PlaybookCredential{
		Scope: string(roleLead), SpawnerKey: parent.WSKey, Parented: true,
	}) {
		t.Fatal("conversation record lost its inline credential metadata")
	}
	if !ok || entry.scope != roleLead || entry.parent != parent.WSKey || entry.isTopLevelLead() {
		t.Fatalf("forwarded role identity = %+v", entry)
	}
	nestedServer := NewServerWithOptions(ServerOptions{Root: f.root, Env: append(os.Environ(), EnvFromMap(nestedSpec.WSMCP.Env)...)})
	t.Cleanup(nestedServer.Close)
	if raw := callToolOnce(t, nestedServer, 4, "git.commit", map[string]any{"session_key": nested.WSKey}); !strings.Contains(raw, "authority read-only") {
		t.Fatalf("read-only role escaped process ceiling: %s", raw)
	}
	if raw := callToolOnce(t, nestedServer, 5, "todo.add", map[string]any{
		"session_key": nested.WSKey, "key": "verify", "title": "Verify launch identity",
	}); toolIsError(t, raw) {
		t.Fatalf("worker state did not accept the launch key: %s", raw)
	}
	if state, ok := keys.store.readState(nested.WSKey, partTodos); !ok || len(state.Todos) != 1 {
		t.Fatal("worker todo was not recorded under the launch key")
	}
	if f.claudePool.startCount() != 0 || f.codexPool.startCount() != 0 {
		t.Fatal("inline spawn invoked dynamic classifier")
	}
	// delegate-implementer launches inline for a top-level lead and a worker
	// alike and reserves no plan (only an explicit render plan_stem does). The
	// group form may route to either work backend, so count starts across both.
	starts := func() int {
		n := 0
		for _, b := range []*routeBackend{f.codexWork, f.claudeWork} {
			b.mu.Lock()
			n += len(b.starts)
			b.mu.Unlock()
		}
		return n
	}
	for _, caller := range []struct {
		server *Server
		key    string
	}{{f.server, f.key}, {worker, parent.WSKey}} {
		for _, name := range []string{"delegate-implementer", "delegate-implementer:design:small"} {
			before := starts()
			raw := callToolWithKey(t, caller.server, 6, caller.key, spawnPlaybookTool, map[string]any{"playbook": name, "prompt": "work", "format": "json"})
			var res wsagent.AgentSpawnResult
			if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
				t.Fatalf("inline %s spawn: %s (%v)", name, raw, err)
			}
			waitFor(t, name+" process start", func() bool { return starts() > before })
			assertNoPlans(t, f.root)
		}
	}
}

func TestHiddenPlaybookContextLeavesStrictPrecheck(t *testing.T) {
	t.Parallel()

	s := NewServer(t.TempDir(), "test")
	t.Cleanup(s.Close)
	for _, tool := range []string{"playbook.read", "playbook.render"} {
		t.Run(tool, func(t *testing.T) {
			context := map[string]any{"example": "value"}
			missing := callToolOnce(t, s, 1, tool, map[string]any{"context": context})
			out := toolText(t, missing)
			if !toolIsError(t, missing) || !strings.Contains(out, "\nmissing required: name\n") ||
				strings.Contains(out, "\nunknown arguments:") {
				t.Fatalf("missing name: %s", out)
			}
			unknown := callToolOnce(t, s, 2, tool, map[string]any{
				"name": "explore", "context": context, "unknown": "probe",
			})
			out = toolText(t, unknown)
			if !toolIsError(t, unknown) || !strings.Contains(out, "\nunknown arguments: unknown\n") ||
				strings.Contains(out, "\nmissing required:") {
				t.Fatalf("unknown field: %s", out)
			}
		})
	}
}

func TestInlinePlaybookWebResearchSandbox(t *testing.T) {
	var f *dynamicRouterSpawnFixture
	f = newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) {
		opts.Keys = NewAgentKeyStore()
		opts.TierRoles = func() ([]wsconfig.TierRole, error) {
			return []wsconfig.TierRole{{Name: wsagent.WebResearchTierRole, Size: "small"}}, nil
		}
		opts.RenderAgentPlaybook = func(c wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
			return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: c.Harness, Records: f.runner}, c, ref, resolve)
		}
	})
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"web-research/web-research.md": "---\nkind: render\nrole: leaf\ntier: small\ntier-role: playbook-web-research\n---\nUse external sources only.\n",
		"alias/alias.md":               "---\nkind: render\nrole: leaf\ntier: small\ntier-role: PLAYBOOK-WEB-RESEARCH\n---\nUse external sources only.\n",
	}))
	resolver := f.server.sessionResolver(f.key, builtinConfigDefaults())
	if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, json.RawMessage(`{"nodes":{"playbook-web-research":{"*":"codex.*"}}}`), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	wantRoot, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"web-research", "alias"} {
		raw := callToolWithKey(t, f.server, 2, f.key, spawnPlaybookTool, map[string]any{"playbook": name, "prompt": "research", "authority": "full", "cwd": "missing", "worktree": "also-missing", "format": "json"})
		// The canonical stem ignores both caller paths; aliases retain the ordinary
		// request exclusivity check until metadata is loaded.
		if name == "alias" {
			raw = callToolWithKey(t, f.server, 3, f.key, spawnPlaybookTool, map[string]any{"playbook": name, "prompt": "research", "authority": "full", "cwd": "missing", "format": "json"})
		}
		var result wsagent.AgentSpawnResult
		if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Address == "" {
			t.Fatalf("spawn %s: %s %v", name, raw, err)
		}
		spec, _ := f.codexWork.waitStart(t, i)
		rec, ok := f.runner.RecordByReplyID(strings.TrimPrefix(result.Address, "id:"))
		if !ok || !rec.WebResearchOnly || !spec.WebResearchOnly || spec.PermissionLevel != wsagent.PermissionReadOnly || rec.Root != wantRoot || spec.Cwd == wantRoot || spec.Root != spec.Cwd || spec.MCPSession != nil || spec.WSMCP != nil || len(spec.Profile.WSTools) != 0 {
			t.Fatalf("sandbox: record.web=%v start.web=%v authority=%s record.root=%s start.root=%s start.cwd=%s MCP=%v/%v", rec.WebResearchOnly, spec.WebResearchOnly, spec.PermissionLevel, rec.Root, spec.Root, spec.Cwd, spec.MCPSession != nil, spec.WSMCP != nil)
		}
		body, err := os.ReadFile(spec.Instructions)
		if err != nil || !strings.Contains(string(body), wsagent.PlaybookWebResearchOnlyMarker) || strings.Contains(string(body), rec.WSKey) || strings.Contains(string(body), "Use this key in all ws tool calls.") || !strings.Contains(string(body), "Use external sources only.") {
			t.Fatalf("prompt=%s err=%v", body, err)
		}
	}
}

// The new bundled leaf uses an implementer credential and the existing
// design route. Strict hosted callers keep the role token; native callers
// retain their normal host-specific tier recommendation.
func TestAgentPlaybookProseWriterRenderAndRouting(t *testing.T) {
	useResourceFixture(t, "../../../agents-plugin-wsflow/rsrc")
	f := daemonRenderFixture(t)
	setGlobalConfigForTest(t, f.s, f.leadKey, wsconfig.ItemAgentRejectBareSpawnTier, "true")
	lines := renderResponse(t, f.s, f.leadKey, "prose-writer", codexInitDaemon, nil)
	if !strings.Contains(metadata(lines), "recommended-tier: prose-writer:medium") {
		t.Fatalf("hosted role recommendation: %v", lines)
	}
	body, err := os.ReadFile(lines[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "# Prose Writer") || !strings.Contains(string(body), "omitted:") {
		t.Fatalf("missing playbook/report: %s", body)
	}
	roles, err := packagedTierRoles(os.DirFS("../../../agents-plugin-wsflow/rsrc"))
	if err != nil {
		t.Fatal(err)
	}
	g := wsconfig.NewTierGraph(roles, wsconfig.TierRouting{}, nil, nil)
	route, err := g.Resolve("prose-writer:medium", "codex")
	if err != nil || route.Trace() != "prose-writer:medium -> design:medium -> medium -> codex.medium" {
		t.Fatalf("default route: %+v, %v", route, err)
	}
	got := resolveAgent(t, f, 12, "prose-writer:medium", "codex")
	if got.Trace != route.Trace() {
		t.Fatalf("config.resolve_agent: %+v", got)
	}
	setRouting(t, f.s, `{"nodes":{"design":{"*":"claude.*"}}}`)
	got = resolveAgent(t, f, 13, "prose-writer:medium", "codex")
	if got.Backend != "claude" || got.Trace != "prose-writer:medium -> design:medium -> claude.medium" {
		t.Fatalf("design override: %+v", got)
	}
	// Forwarding credentials would keep this caller in hosted mode.
	f.s.env = newProcEnv(append(f.s.environ(), wsagent.EnvPiToken+"=", wsagent.EnvPiEndpoint+"="))
	lines = renderResponse(t, f.s, f.leadKey, "prose-writer", codexInitNative, nil)
	if !strings.Contains(metadata(lines), "recommended-tier: medium") {
		t.Fatalf("native recommendation: %v", lines)
	}
}

func TestAgentPlaybookFreshReaderAuditDefaultsAndExplicitContext(t *testing.T) {
	var f *dynamicRouterSpawnFixture
	f = newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) {
		opts.Keys = NewAgentKeyStore()
		opts.WorkerNotes = func(string, string) (string, error) {
			return "# Worker Notes\n- [repo] ambient-note: internal repo rule", nil
		}
		opts.RenderAgentPlaybook = func(c wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
			return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: c.Harness, Records: f.runner}, c, ref, resolve)
		}
	})
	useResourceFixture(t, shippedRsrcRootForTest())
	manualsDir := filepath.Join(f.root, "ai-docs", "manuals")
	if err := os.MkdirAll(manualsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manualsDir, "sample.md"), []byte("---\nsummary: Sample manual summary\n---\n# Sample\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	raw := callToolWithKey(t, f.server, 1, f.key, spawnPlaybookTool, map[string]any{
		"playbook": "fresh-reader-audit", "prompt": "Audit target.md", "format": "json",
	})
	var result wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Address == "" {
		t.Fatalf("fresh-reader-audit spawn: %s (%v)", raw, err)
	}
	spec, _ := f.claudeWork.waitStart(t, 0)
	body, err := os.ReadFile(spec.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		wsagent.PlaybookNoRepoContextMarker,
		wsagent.PlaybookNoMailboxMarker,
		wsagent.PlaybookNoDelegatesMarker,
		"read only the target files or excerpts named below",
		"Target files or excerpts: the target paths or excerpts in the task prompt",
		"Audit scope (caller hint): any scope hint in the task prompt, otherwise none specified",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("fresh-reader-audit instructions missing %q: %s", want, body)
		}
	}
	for _, unwanted := range []string{
		"read only `TargetFiles`",
		"{{.",
		"Use ws `agent.spawn_playbook` for bundled playbooks",
		"ambient-note",
		"# Manuals",
		"sample.md",
		"mailbox.send",
	} {
		if strings.Contains(string(body), unwanted) {
			t.Errorf("fresh-reader-audit instructions contain %q: %s", unwanted, body)
		}
	}
	for _, tool := range spec.Profile.WSTools {
		if tool == "agent.spawn" || tool == "agent.spawn_playbook" || tool == "agent.spawn_batch" || strings.HasPrefix(tool, "mailbox.") {
			t.Errorf("fresh-reader-audit exposes forbidden tool %s", tool)
		}
	}

	docRaw := callToolWithKey(t, f.server, 2, f.key, spawnPlaybookTool, map[string]any{
		"playbook": "fresh-read-doc-auditor", "prompt": "Audit doc.md", "format": "json",
	})
	var docResult wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(docRaw), &docResult); err != nil || docResult.Address == "" {
		t.Fatalf("fresh-read-doc-auditor spawn: %s (%v)", docRaw, err)
	}
	docSpec, _ := f.claudeWork.waitStart(t, 1)
	docBody, err := os.ReadFile(docSpec.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		wsagent.PlaybookNoRepoContextMarker,
		wsagent.PlaybookNoMailboxMarker,
		wsagent.PlaybookNoDelegatesMarker,
	} {
		if !strings.Contains(string(docBody), want) {
			t.Errorf("fresh-read-doc-auditor instructions missing %q: %s", want, docBody)
		}
	}
	for _, unwanted := range []string{"ambient-note", "# Manuals", "sample.md", "mailbox.send"} {
		if strings.Contains(string(docBody), unwanted) {
			t.Errorf("fresh-read-doc-auditor instructions contain %q: %s", unwanted, docBody)
		}
	}
	for _, tool := range docSpec.Profile.WSTools {
		if tool == "agent.spawn" || tool == "agent.spawn_playbook" || tool == "agent.spawn_batch" || strings.HasPrefix(tool, "mailbox.") {
			t.Errorf("fresh-read-doc-auditor exposes forbidden tool %s", tool)
		}
	}

	// Control: normal playbooks still receive worker notes and the manuals index.
	exploreRaw := callToolWithKey(t, f.server, 3, f.key, spawnPlaybookTool, map[string]any{
		"playbook": "explore", "prompt": "Inspect checkout", "format": "json",
	})
	var exploreResult wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(exploreRaw), &exploreResult); err != nil || exploreResult.Address == "" {
		t.Fatalf("explore spawn: %s (%v)", exploreRaw, err)
	}
	exploreSpec, _ := f.claudeWork.waitStart(t, 2)
	exploreBody, err := os.ReadFile(exploreSpec.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ambient-note", "# Manuals", "ai-docs/manuals/sample.md"} {
		if !strings.Contains(string(exploreBody), want) {
			t.Errorf("normal explore instructions missing %q: %s", want, exploreBody)
		}
	}

	// Explicit playbook.render without AuditScope defaults AuditScope to "none specified".
	renderedDefault := callToolWithKey(t, f.server, 4, f.key, "playbook.render", map[string]any{
		"name": "fresh-reader-audit", "context": map[string]any{
			"TargetFiles": "explicit-only-target.md",
		},
	})
	defaultPath, _, _ := strings.Cut(renderedDefault, "\n")
	explicitDefault, err := os.ReadFile(defaultPath)
	if err != nil {
		t.Fatalf("explicit render without AuditScope: %s (%v)", renderedDefault, err)
	}
	for _, want := range []string{
		wsagent.PlaybookNoRepoContextMarker,
		wsagent.PlaybookNoMailboxMarker,
		wsagent.PlaybookNoDelegatesMarker,
		"read only the target files or excerpts named below",
		"Target files or excerpts: explicit-only-target.md",
		"Audit scope (caller hint): none specified",
	} {
		if !strings.Contains(string(explicitDefault), want) {
			t.Errorf("explicit render without AuditScope missing %q: %s", want, explicitDefault)
		}
	}

	rendered := callToolWithKey(t, f.server, 5, f.key, "playbook.render", map[string]any{
		"name": "fresh-reader-audit", "context": map[string]any{
			"TargetFiles": "explicit-target.md", "AuditScope": "clarity of the repair instructions",
		},
	})
	path, _, _ := strings.Cut(rendered, "\n")
	explicit, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("explicit render: %s (%v)", rendered, err)
	}
	for _, want := range []string{
		"Target files or excerpts: explicit-target.md",
		"Audit scope (caller hint): clarity of the repair instructions",
	} {
		if !strings.Contains(string(explicit), want) {
			t.Errorf("explicit context missing %q: %s", want, explicit)
		}
	}
}

// Subleads require render-minted lead scope, so bundled launch must reject the
// real release playbook before starting a child.
func TestSpawnPlaybookRefusesPackagedShipHandlerSublead(t *testing.T) {
	useResourceFixture(t, "../../../agents-plugin-wsflow/rsrc")
	f := newDynamicRouterSpawnFixture(t)
	raw := callToolOnce(t, f.server, 2, spawnPlaybookTool, map[string]any{
		"session_key": f.key,
		"playbook":    "ship-handler",
		"authority":   "workdir-write",
		"prompt":      "Run the configured release.",
	})
	if !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "playbook.render") {
		t.Fatalf("packaged ship-handler must require explicit render: %s", raw)
	}
}
