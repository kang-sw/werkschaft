package wsagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestClaudeWebResearchArgs(t *testing.T) {
	t.Parallel()
	for _, ephemeral := range []bool{false, true} {
		spec := StartSpec{WebResearchOnly: true, Ephemeral: ephemeral, SessionID: "resume-me", Model: "research", Effort: "low", Instructions: "instructions.md", SystemPrompt: "web only"}
		args, err := claudeArgs(spec)
		if err != nil {
			t.Fatal(err)
		}
		for flag, value := range map[string]string{"--tools": "WebSearch,WebFetch", "--permission-mode": "dontAsk", "--disallowedTools": "Skill", "--model": "research", "--effort": "low", "--setting-sources": ""} {
			i := slices.Index(args, flag)
			if i < 0 || i+1 >= len(args) || args[i+1] != value {
				t.Fatalf("ephemeral=%v: %s: %q", ephemeral, flag, args)
			}
		}
		if !slices.Equal(args[len(args)-3:], []string{"--allowedTools", "WebSearch", "WebFetch"}) {
			t.Fatalf("variadic allowlist must be last: %q", args)
		}
		for _, flag := range []string{"--mcp-config", "--plugin-dir"} {
			if slices.Contains(args, flag) {
				t.Fatalf("unexpected %s: %q", flag, args)
			}
		}
		if !slices.Contains(args, "--strict-mcp-config") || slices.Contains(args, "--no-session-persistence") != ephemeral || slices.Contains(args, "--include-partial-messages") != ephemeral || slices.Contains(args, "--resume") == ephemeral {
			t.Fatalf("persistence isolation: %q", args)
		}
	}
	for _, prompt := range []string{"--tools", "--no-session-persistence", "--include-partial-messages"} {
		args, err := claudeArgs(StartSpec{WebResearchOnly: true, SystemPrompt: prompt})
		if err != nil || args[slices.Index(args, "--append-system-prompt")+1] != prompt {
			t.Fatalf("prompt changed: %q %v", args, err)
		}
	}
	args, err := claudeArgs(StartSpec{Ephemeral: true})
	if err != nil || args[slices.Index(args, "--tools")+1] != "" {
		t.Fatalf("ordinary ephemeral gained tools: %q %v", args, err)
	}
}

func TestCodexWebResearchConfig(t *testing.T) {
	t.Parallel()
	for _, ephemeral := range []bool{false, true} {
		cfg := codexThreadConfigWithDisabledMCP(StartSpec{WebResearchOnly: true, Ephemeral: ephemeral}, []string{"user", "dotted.server"})
		if cfg["web_search"] != "live" || cfg["agents"].(map[string]any)["enabled"] != false {
			t.Fatalf("search/agents: %#v", cfg)
		}
		for _, key := range []string{"shell_tool", "apps", "plugins"} {
			if cfg["features"].(map[string]any)[key] != false {
				t.Fatalf("feature %s enabled", key)
			}
		}
		for _, key := range []string{"ws", "wsflow", "user", "dotted.server"} {
			if cfg["mcp_servers"].(map[string]any)[key].(map[string]any)["enabled"] != false {
				t.Fatalf("MCP %s enabled", key)
			}
		}
	}
	if got := codexThreadConfig(StartSpec{Ephemeral: true})["web_search"]; got != "disabled" {
		t.Fatalf("ordinary ephemeral search = %v", got)
	}
}

func TestACPWebResearchPermissionAllowlist(t *testing.T) {
	t.Parallel()
	for _, ephemeral := range []bool{false, true} {
		for _, tc := range []struct {
			name, kind, title string
			allow             bool
		}{
			{"search_web", "search", "", true}, {"read_url_content", "read", "", true},
			{"web_search", "search", "", true}, {"web_fetch", "fetch", "", true},
			{"fetch_url", "fetch", "", true}, {"fetch", "fetch", "", true},
			{"", "fetch", "https://example.org/docs", true},
			{"run_command", "execute", "search_web", false}, {"read_file", "read", "", false},
			{"view_file", "read", "", false}, {"grep_search", "search", "", false},
			{"find_by_name", "search", "", false}, {"write_file", "edit", "", false},
			{"spawn_agent", "other", "", false}, {"unknown", "read", "", false},
			{"read_file", "fetch", "https://example.org", false}, {"unknown", "fetch", "", false},
		} {
			t.Run(tc.name+"/"+tc.kind+map[bool]string{true: "/ephemeral", false: "/direct"}[ephemeral], func(t *testing.T) {
				m := newAgyMapper("")
				m.ephemeral, m.webResearchOnly = ephemeral, true
				r := &agyRun{m: m, answers: map[string]controlAnswer{}}
				raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "p", "method": "session/request_permission", "params": map[string]any{"toolCall": map[string]any{"name": tc.name, "kind": tc.kind, "title": tc.title}, "options": []map[string]string{{"optionId": "always", "kind": "allow_always"}, {"optionId": "deny", "kind": "reject_once"}, {"optionId": "once", "kind": "allow_once"}}}})
				ev := m.mapLine(raw, r)
				reply, _ := json.Marshal(r.sent)
				want := "deny"
				if tc.allow {
					want = "once"
				}
				if !strings.Contains(string(reply), `"optionId":"`+want+`"`) || len(ev) != 1 || !strings.Contains(ev[0].Notice, "auto-") {
					t.Fatalf("reply=%s events=%+v", reply, ev)
				}
			})
		}
	}
	for _, tc := range []struct {
		web     bool
		options string
		want    string
	}{
		{true, `[{"optionId":"always","kind":"allow_always"}]`, `"optionId":"always"`},
		{true, `[{"optionId":"deny","kind":"reject_once"}]`, `"outcome":"cancelled"`},
		{false, `[{"optionId":"deny","kind":"reject_once"},{"optionId":"allow","kind":"allow_once"}]`, `"optionId":"deny"`},
	} {
		m := newAgyMapper("")
		m.ephemeral = true
		m.webResearchOnly = tc.web
		r := &agyRun{m: m, answers: map[string]controlAnswer{}}
		m.mapLine([]byte(`{"jsonrpc":"2.0","id":"p","method":"session/request_permission","params":{"toolCall":{"name":"search_web"},"options":`+tc.options+`}}`), r)
		reply, _ := json.Marshal(r.sent)
		if !strings.Contains(string(reply), tc.want) {
			t.Fatalf("fallback reply=%s want=%s", reply, tc.want)
		}
	}
}

func TestWerkWebResearchSearchAndIsolation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, provider      string
		ephemeral, web, rig bool
	}{
		{"direct", "openrouter", false, true, false},
		{"ephemeral", "openrouter", true, true, false},
		{"siwc-direct", "openai", false, true, false},
		{"siwc-ephemeral", "openai", true, true, false},
		{"default-policy", "openrouter", true, true, false},
		{"compaction", "openrouter", true, false, false},
		{"summarizer", "openai", true, false, false},
		{"rig-studio", "openrouter", true, false, true},
		{"rig-studio-non-ephemeral", "openrouter", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captured := make(chan werk.Request, 1)
			model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){func(_ context.Context, req werk.Request) (*werk.Response, error) {
				captured <- req
				return &werk.Response{ID: "r"}, nil
			}}}
			dir := t.TempDir()
			spec := StartSpec{Dir: dir, Root: dir, Cwd: dir, Model: "research", Provider: tc.provider, PermissionLevel: PermissionReadOnly, Ephemeral: tc.ephemeral, WebResearchOnly: tc.web}
			if tc.rig {
				spec.Lead = &LeadSpec{RigStudio: true}
				if !tc.ephemeral {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
						var call struct {
							Method string
							ID     json.RawMessage
						}
						_ = json.NewDecoder(req.Body).Decode(&call)
						if call.Method == "notifications/initialized" {
							w.WriteHeader(http.StatusAccepted)
							return
						}
						var result any = map[string]any{}
						if call.Method == "tools/list" {
							result = map[string]any{"tools": []any{}}
						}
						w.Header().Set("Content-Type", "application/json")
						_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
					}))
					t.Cleanup(srv.Close)
					spec.MCPSession = &MCPSession{URL: srv.URL, Token: "secret"}
				}
				opts := wsconfig.Options{ConfigHome: dir, CacheHome: dir, RepoRoot: dir}
				resolver := wsconfig.NewResolver(opts, wsconfig.WerkWebSearchDefaults(), nil, nil)
				for key, value := range map[string]string{
					wsconfig.ItemWerkWebSearch:     "true",
					wsconfig.ItemWerkWebSearchSIWC: "true",
				} {
					if err := resolver.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
						t.Fatal(err)
					}
				}
				spec.sessionConfig = func() (wsconfig.Options, wsconfig.SessionReader, string) { return opts, nil, "" }
			}
			if tc.web {
				// A web-only direct loop must ignore even a supplied MCP endpoint.
				if tc.ephemeral {
					spec.MCPSession = &MCPSession{URL: "http://127.0.0.1:1/must-not-connect", Token: "secret"}
				}
				if tc.name != "default-policy" {
					opts := wsconfig.Options{ConfigHome: dir, CacheHome: dir, RepoRoot: dir}
					resolver := wsconfig.NewResolver(opts, wsconfig.WerkWebSearchDefaults(), nil, nil)
					for key, value := range map[string]string{
						wsconfig.ItemWerkWebSearchMaxUses: "3", wsconfig.ItemWerkWebSearchMaxResults: "7",
						wsconfig.ItemWerkWebSearchEngine: "parallel", wsconfig.ItemWerkWebSearch: "false",
						wsconfig.ItemWerkWebSearchSIWC: "false",
					} {
						if err := resolver.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
							t.Fatal(err)
						}
					}
					spec.sessionConfig = func() (wsconfig.Options, wsconfig.SessionReader, string) { return opts, nil, "" }
				}
			}
			loop, err := startWerkLoop(context.Background(), spec, model)
			if err != nil {
				t.Fatal(err)
			}
			defer loop.Close()
			if err := loop.Send("research"); err != nil {
				t.Fatal(err)
			}
			nextWerkLoopEvent(t, loop, func(e Event) bool { return e.TurnEnd })
			req := <-captured
			if (req.WebSearch != nil) != tc.web {
				t.Fatalf("web search=%+v web=%v", req.WebSearch, tc.web)
			}
			if len(req.Tools) != 0 {
				t.Fatalf("web-only/ephemeral tools=%+v", req.Tools)
			}
			if tc.web {
				uses, results, engine := 3, 7, "parallel"
				if tc.name == "default-policy" {
					uses, results, engine = 2, 5, "exa"
				}
				if req.WebSearch.MaxUses != uses || req.WebSearch.MaxResults != results || req.WebSearch.Engine != engine {
					t.Fatalf("search policy=%+v", req.WebSearch)
				}
			}
		})
	}
}

type webResearchKeys struct{ *fakeKeys }

func (k webResearchKeys) MintPlaybookChild(root, parent, role string) (string, PlaybookCredential, error) {
	key, err := k.MintChild(root, parent)
	return key, PlaybookCredential{Scope: role, SpawnerKey: parent}, err
}
func (k webResearchKeys) EnsurePlaybookChild(root, key string, _ PlaybookCredential) error {
	return k.Ensure(root, key)
}

func webResearchHarness(t *testing.T) *harness {
	t.Helper()
	h, _ := agentHarness(t, func(o *Options) {
		o.ExplicitHome = t.TempDir()
		o.SlotAuthPreflight = func(string, string) error { return nil }
		o.TierRoles = func() ([]wsconfig.TierRole, error) {
			return []wsconfig.TierRole{{Name: WebResearchTierRole, Size: "small"}}, nil
		}
		o.Keys = webResearchKeys{o.Keys.(*fakeKeys)}
	})
	return h
}

func TestPlaybookWebResearchDirectSandboxAndRestart(t *testing.T) {
	t.Parallel()
	h := webResearchHarness(t)
	editInstructions(t, h.config.Config, BackendClaude, `{"text":"research harness","models":{"claude-small":{"text":"research model"}}}`)
	h.runner.ReloadGlobalConfig()
	const want = PlaybookWebResearchOnlyMarker + "\nResearch external sources.\n\nresearch harness\n\nresearch model\n"
	render := func(_ AgentCaller, ref AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
		tier := WebResearchTierRole + ":small"
		if ref.Group != "" {
			tier = ref.Group + ":small"
		}
		_, err := resolve(tier)
		return AgentPlaybook{Role: "leaf", WebResearchOnly: true, Bind: func(string) string { return PlaybookWebResearchOnlyMarker + "\nResearch external sources." }}, err
	}
	for _, authority := range []string{"full", "workdir-write", "read-only"} {
		n := h.backend.startCount()
		res, err := h.runner.AgentSpawnPlaybook(h.leadCaller(), AgentPlaybookSpawnRequest{Playbook: "web-research", Prompt: "research", Authority: authority, Cwd: "missing-cwd", Worktree: "missing-worktree"}, render)
		if err != nil {
			t.Fatal(err)
		}
		id := agentID(res.Address)
		h.backend.waitProc(t, n).nextSent(t)
		rec := h.record(id)
		spec := h.backend.start(n)
		if rec.Root != h.root || !rec.WebResearchOnly || rec.Cwd == h.root || spec.Root != rec.Cwd || spec.Cwd != rec.Cwd || spec.PermissionLevel != PermissionReadOnly || !spec.WebResearchOnly {
			t.Fatalf("record=%+v spec=%+v", rec, spec)
		}
		if spec.WSMCP != nil || spec.MCPSession != nil || len(spec.Profile.WSTools) != 0 || len(spec.Profile.MCPServers) != 0 {
			t.Fatalf("MCP leaked: %+v", spec)
		}
		if rel, err := filepath.Rel(filepath.Join(h.dir, "web-research-scratch"), rec.Cwd); err != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("scratch outside daemon: %s %v", rel, err)
		}
		entries, err := os.ReadDir(rec.Cwd)
		if err != nil || len(entries) != 0 {
			t.Fatalf("scratch is not empty: %v %v", entries, err)
		}
		if gone := goneBinding(rec, rec.Root, rec.Cwd, nil); gone != "" {
			t.Fatalf("valid scratch rejected: %s", gone)
		}
		body, err := os.ReadFile(spec.Instructions)
		if err != nil || string(body) != want || strings.Contains(string(body), rec.WSKey) || strings.Contains(string(body), h.root) || !webResearchPrompt(string(body)) {
			t.Fatalf("prompt leaked checkout/key: %s %v", body, err)
		}
	}
	_, err := h.runner.AgentSpawnPlaybook(h.leadCaller(), AgentPlaybookSpawnRequest{Playbook: "web-research", Prompt: "research", Authority: "admin"}, render)
	if err == nil {
		t.Fatal("invalid authority accepted")
	}

	// A previous writer may omit the additive flag; the retained prompt marker
	// must restore the sandbox before a cold backend start.
	rec := h.record(agentID(h.runner.AgentList(h.leadCaller())[0].Address))
	h.asleep(rec.ReplyID)
	c := h.runner.conv(rec.ReplyID)
	c.do(func() { c.update(func(rec *Record) { rec.WebResearchOnly = false }) })
	h.runner.Close()
	h.start()
	n := h.backend.startCount()
	if _, err := h.runner.Send(rec.ReplyID, "resume research"); err != nil {
		t.Fatal(err)
	}
	h.backend.waitProc(t, n).nextSent(t)
	if spec := h.backend.start(n); !spec.WebResearchOnly || spec.Root != rec.Cwd || spec.MCPSession != nil || spec.WSMCP != nil {
		t.Fatalf("cold marker recovery: %+v", spec)
	}
	if got := instructionsOf(t, h.backend.start(n)); got != want {
		t.Fatalf("cold research prompt = %q, want %q", got, want)
	}
}

func TestWebResearchScratchAndInstructions(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	a, err := PrepareWebResearchScratchDir(base, "helper")
	if err != nil {
		t.Fatal(err)
	}
	b, err := PrepareWebResearchScratchDir(base, "helper")
	if err != nil || a == b {
		t.Fatalf("scratch reused: %s %s %v", a, b, err)
	}
	for _, id := range []string{"", ".", "..", "../escape", "a/b", `a\b`} {
		if _, err := PrepareWebResearchScratchDir(base, id); err == nil {
			t.Errorf("accepted ID %q", id)
		}
	}
	rec := Record{Root: filepath.Join(base, "checkout-must-not-be-read"), WebResearchOnly: true, WSKey: "secret"}
	path, err := composeInstructions(base, rec, Profile{Instructions: "missing.md"}, PermissionReadOnly, "web prompt", "repo notes", "spawn steer", "WS catalog")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "web prompt\n" {
		t.Fatalf("instructions=%q %v", raw, err)
	}
}

func TestWebResearchScratchCleanupOnCreateFailureAndPurge(t *testing.T) {
	h := webResearchHarness(t)
	scratchRoot := webResearchScratchRoot(h.dir)

	// Failed Spawn after PrepareWebResearchScratchDir must clean up its scratch dir.
	if _, err := h.runner.Spawn(SpawnSpec{
		WebResearchOnly: true,
		Profile:         "missing-profile",
		Root:            h.root,
		Prompt:          "research",
		PermissionLevel: PermissionReadOnly,
	}); err == nil {
		t.Fatal("expected Spawn with unknown profile to fail")
	}
	entries, err := os.ReadDir(scratchRoot)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed Spawn left scratch dirs behind: %v", entries)
	}

	// Closing a WebResearchOnly session retains its scratch while resumable; permanent
	// purge via both ForgetClosed (production path) and forget removes it.
	spawnAndClose := func() Record {
		st, err := h.runner.Spawn(SpawnSpec{
			WebResearchOnly:    true,
			Profile:            AgentWorkerProfile(BackendClaude),
			Root:               h.root,
			Prompt:             "research",
			Tier:               "small",
			Parent:             &leadParent,
			PermissionLevel:    PermissionReadOnly,
			delegatedAuthority: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		rec, ok := h.runner.RecordByReplyID(st.ID)
		if !ok || rec.Cwd == "" {
			t.Fatalf("expected WebResearchOnly scratch cwd, got %+v ok=%v", rec, ok)
		}
		if _, err := os.Stat(rec.Cwd); err != nil {
			t.Fatalf("scratch dir missing before close: %v", err)
		}
		if _, err := h.runner.CloseConversation(st.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(rec.Cwd); err != nil {
			t.Fatalf("scratch dir should remain while closed session is resumable: %v", err)
		}
		return rec
	}
	recForgetClosed := spawnAndClose()
	if !h.runner.ForgetClosed(recForgetClosed.ReplyID) {
		t.Fatalf("ForgetClosed(%s) returned false, expected purge", recForgetClosed.ReplyID)
	}
	if _, err := os.Stat(recForgetClosed.Cwd); !os.IsNotExist(err) {
		t.Fatalf("scratch dir %s survived ForgetClosed purge: %v", recForgetClosed.Cwd, err)
	}
	recForget := spawnAndClose()
	h.runner.forget(recForget.ReplyID)
	if _, err := os.Stat(recForget.Cwd); !os.IsNotExist(err) {
		t.Fatalf("scratch dir %s survived forget purge: %v", recForget.Cwd, err)
	}

	// Ownership-safe path check must refuse deleting scratchRoot itself or external paths.
	externalDir := t.TempDir()
	sentinel := filepath.Join(externalDir, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, protected := range []string{scratchRoot, h.dir, externalDir} {
		if err := removeOwnedWebResearchScratchDir(h.dir, protected); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("protected external file was removed: %v", err)
	}
	if _, err := os.Stat(scratchRoot); err != nil {
		t.Fatalf("scratchRoot itself should not be deleted: %v", err)
	}
}
