package wsagent

import (
	"encoding/json"
	"slices"
	"testing"
)

var testMutatingAndExcludedWSTools = []string{
	"git.commit",
	"tickets.move",
	"tickets.close",
	"tickets.create_empty",
	"tickets.acquire",
	"tickets.release",
	"review.stamp",
	"tickets.sage_gate",
	"tickets.sage_stamp",
	"note.write",
	"worktree.acquire",
	"worktree.release",
	"agent.spawn",
	"agent.interrupt",
	"agent.list",
	"agent.tiers",
	"cron",
	"whiteboard.update",
	"config.tune",
	"wiki.query",
	"tracker.query",
	"ferrule",
	"workflow_manual",
	"agenda.clear",
}

func TestChildSafeWSToolsAllowlist(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, name := range ChildSafeWSTools {
		if !wsToolPattern.MatchString(name) {
			t.Errorf("ChildSafeWSTools entry %q does not match wsToolPattern", name)
		}
		if seen[name] {
			t.Errorf("ChildSafeWSTools contains duplicate %q", name)
		}
		seen[name] = true
		if !slices.Contains(AgentWSTools, name) {
			t.Errorf("ChildSafeWSTools entry %q is missing from AgentWSTools", name)
		}
	}
	for _, want := range []string{
		"fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols",
		"whiteboard.query", "whiteboard.read_referenced",
		"doc", "path.generate", "path.write", "tickets.query", "tickets.template", "convention.read",
		"config.resolve_agent", "config.get", "config.list", "infra.read", "playbook.read", "note.query", "rationale.query", "git.log", "git.diff",
		"git.status", "git.merge_base", "git.merge_plan", "api.list", "project_tree", "runtime.read", "compact",
		"review.marker", "review.receipt", "agent.spawn_playbook",
		"mailbox.send", "mailbox.recv", "mailbox.history", "mailbox.read", "mailbox.recipients", "todo.list", "todo.read", "todo.add",
		"todo.check", "todo.erase", "todo.clear", "todo.reorder",
	} {
		if !seen[want] {
			t.Errorf("ChildSafeWSTools missing expected safe tool %q", want)
		}
	}
	for _, excluded := range append(slices.Clone(testMutatingAndExcludedWSTools), "fs.edit", "fs.write") {
		if seen[excluded] {
			t.Errorf("ChildSafeWSTools must exclude %q", excluded)
		}
	}
}

func TestCodexChildSafeMCPToolsConfig(t *testing.T) {
	t.Parallel()
	workerProfile := builtinProfile(t, AgentWorkerProfile(BackendCodex))
	for _, level := range []PermissionLevel{PermissionReadOnly, PermissionWorkdirWrite} {
		t.Run(string(level), func(t *testing.T) {
			cfg := codexThreadConfig(StartSpec{
				Root:            "/work",
				Profile:         workerProfile,
				MCPSession:      &MCPSession{URL: "http://127.0.0.1:9999/mcp/session"},
				PermissionLevel: level,
			})
			servers := cfg["mcp_servers"].(map[string]any)
			ws := servers["ws"].(map[string]any)
			if _, hasDefault := ws["default_tools_approval_mode"]; hasDefault {
				t.Fatalf("worker must not widen server-wide default_tools_approval_mode: %v", ws)
			}
			tools, ok := ws["tools"].(map[string]any)
			if !ok {
				t.Fatalf("worker mcp_servers.ws missing tools map: %v", ws)
			}
			wantTools := slices.Clone(ChildSafeWSTools)
			if level == PermissionWorkdirWrite {
				wantTools = append(wantTools, "fs.edit", "fs.write")
			} else {
				for _, name := range []string{"fs.edit", "fs.write"} {
					if _, ok := tools[name]; ok {
						t.Errorf("read-only worker must not preapprove %s", name)
					}
				}
			}
			if len(tools) != len(wantTools) {
				t.Fatalf("len(ws.tools) = %d, want %d", len(tools), len(wantTools))
			}
			for _, name := range wantTools {
				entry, ok := tools[name].(map[string]any)
				if !ok || entry["approval_mode"] != "approve" {
					t.Errorf("ws.tools[%q] = %v, want approval_mode=approve", name, tools[name])
				}
			}
			for _, excluded := range testMutatingAndExcludedWSTools {
				if _, ok := tools[excluded]; ok {
					t.Errorf("ws.tools must exclude mutating/restricted tool %q", excluded)
				}
			}
		})
	}

	t.Run("custom-subset-profile", func(t *testing.T) {
		cfg := codexThreadConfig(StartSpec{
			Root:            "/work",
			Profile:         Profile{Backend: BackendCodex, WSTools: []string{"path.generate", "git.commit"}},
			MCPSession:      &MCPSession{URL: "http://127.0.0.1:9999/mcp/session"},
			PermissionLevel: PermissionReadOnly,
		})
		ws := cfg["mcp_servers"].(map[string]any)["ws"].(map[string]any)
		tools := ws["tools"].(map[string]any)
		if len(tools) != 1 || tools["path.generate"].(map[string]any)["approval_mode"] != "approve" {
			t.Fatalf("custom subset ws.tools = %v, want path.generate alone", tools)
		}
		if _, ok := tools["git.commit"]; ok {
			t.Fatalf("custom subset ws.tools must exclude git.commit: %v", tools)
		}
	})

	t.Run("lead-unchanged", func(t *testing.T) {
		cfg := codexThreadConfig(StartSpec{
			Root:       "/work",
			Profile:    builtinProfile(t, LeadProfileCodex),
			MCPSession: &MCPSession{URL: "http://127.0.0.1:9999/mcp/session"},
			Lead:       &LeadSpec{DaemonVersion: "0.50.8"},
		})
		ws := cfg["mcp_servers"].(map[string]any)["ws"].(map[string]any)
		if _, hasTools := ws["tools"]; hasTools {
			t.Fatalf("lead mcp_servers.ws must remain unchanged without tools override: %v", ws)
		}
	})
}

func TestClaudeChildSafeMCPToolsArgs(t *testing.T) {
	t.Parallel()
	workerProfile := builtinProfile(t, AgentWorkerProfile(BackendClaude))

	t.Run("read-only", func(t *testing.T) {
		spec := StartSpec{
			Root:            "/work",
			Profile:         workerProfile,
			WSMCP:           &MCPCommand{Command: "/bin/ws-mcp"},
			PermissionLevel: PermissionReadOnly,
			RemoveSubagents: true,
		}
		args, err := claudeArgs(spec)
		if err != nil {
			t.Fatal(err)
		}
		if mode, ok := flagValue(args, "--permission-mode"); !ok || mode != "dontAsk" {
			t.Fatalf("--permission-mode = %q (ok %v), want dontAsk", mode, ok)
		}
		i := slices.Index(args, "--allowedTools")
		if i < 0 {
			t.Fatalf("missing --allowedTools: %v", args)
		}
		allowed := args[i+1:]
		for _, name := range ChildSafeWSTools {
			rule := claudeMCPToolName(ReservedMCPServer, name)
			if !slices.Contains(allowed, rule) {
				t.Errorf("read-only --allowedTools missing safe tool rule %q", rule)
			}
		}
		for _, excluded := range testMutatingAndExcludedWSTools {
			rule := claudeMCPToolName(ReservedMCPServer, excluded)
			if slices.Contains(allowed, rule) {
				t.Errorf("read-only --allowedTools must exclude mutating/restricted tool rule %q", rule)
			}
		}
		if got, want := len(allowed), len(workerProfile.Tools)+len(ChildSafeWSTools); got != want {
			t.Fatalf("read-only --allowedTools count = %d, want %d (native %d + safe ws %d): %v", got, want, len(workerProfile.Tools), len(ChildSafeWSTools), allowed)
		}
	})

	t.Run("workdir-write-preserves-existing", func(t *testing.T) {
		spec := StartSpec{
			Root:            "/work",
			Profile:         workerProfile,
			WSMCP:           &MCPCommand{Command: "/bin/ws-mcp"},
			PermissionLevel: PermissionWorkdirWrite,
			RemoveSubagents: true,
		}
		args, err := claudeArgs(spec)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.Index(args, "--allowedTools")
		if i < 0 {
			t.Fatalf("missing --allowedTools: %v", args)
		}
		allowed := args[i+1:]
		for _, name := range append(slices.Clone(ChildSafeWSTools), "git.commit", "tickets.move", "agent.spawn", "review.stamp") {
			rule := claudeMCPToolName(ReservedMCPServer, name)
			if !slices.Contains(allowed, rule) {
				t.Errorf("workdir-write --allowedTools missing %q", rule)
			}
		}
	})

	t.Run("lead-unchanged", func(t *testing.T) {
		spec := claudePluginLeadSpec(t)
		args, err := claudeArgs(spec)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.Index(args, "--allowedTools")
		if i < 0 {
			t.Fatalf("missing --allowedTools: %v", args)
		}
		if got := args[i+1:]; !slices.Equal(got, []string{"mcp__ws"}) {
			t.Fatalf("lead --allowedTools = %v, want [mcp__ws]", got)
		}
	})
}

func TestReadOnlyScratchMCPApprovals(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, backend := range []string{BackendClaude, BackendCodex} {
			t.Run(backend+map[bool]string{false: "-without-scratch", true: "-with-scratch"}[enabled], func(t *testing.T) {
				spec := StartSpec{
					Profile:         builtinProfile(t, AgentWorkerProfile(backend)),
					PermissionLevel: PermissionReadOnly,
					WSMCP:           &MCPCommand{Command: "/unused"},
					MCPSession:      &MCPSession{URL: "http://127.0.0.1:9999/mcp/session"},
					ScratchWrites:   enabled,
				}
				want := len(ChildSafeWSTools)
				if enabled {
					want += 2
				}
				if backend == BackendClaude {
					rules := claudeAllowedRules(spec)
					if len(rules) != len(spec.Profile.Tools)+want {
						t.Fatalf("rules=%v", rules)
					}
					for _, name := range []string{"fs.edit", "fs.write"} {
						if slices.Contains(rules, claudeMCPToolName(ReservedMCPServer, name)) != enabled {
							t.Fatalf("scratch=%v rules=%v", enabled, rules)
						}
					}
				} else {
					ws := codexThreadConfigWithDisabledMCP(spec, nil)["mcp_servers"].(map[string]any)["ws"].(map[string]any)
					tools := ws["tools"].(map[string]any)
					if len(tools) != want {
						t.Fatalf("tools=%v", tools)
					}
					for _, name := range []string{"fs.edit", "fs.write"} {
						entry, exists := tools[name]
						if exists != enabled {
							t.Fatalf("scratch=%v tools=%v", enabled, tools)
						}
						if exists && entry.(map[string]any)["approval_mode"] != "approve" {
							t.Fatal(entry)
						}
					}
				}
			})
		}
	}
	t.Run("profile-intersection", func(t *testing.T) {
		spec := StartSpec{
			Profile:         Profile{WSTools: []string{"fs.read", "fs.edit"}},
			PermissionLevel: PermissionReadOnly,
			WSMCP:           &MCPCommand{}, MCPSession: &MCPSession{URL: "http://127.0.0.1:9999/mcp/session"},
			ScratchWrites: true,
		}
		if rules := claudeAllowedRules(spec); slices.Contains(rules, claudeMCPToolName(ReservedMCPServer, "fs.write")) {
			t.Fatal(rules)
		}
		tools := codexThreadConfig(spec)["mcp_servers"].(map[string]any)["ws"].(map[string]any)["tools"].(map[string]any)
		if _, exists := tools["fs.write"]; exists {
			t.Fatal(tools)
		}
	})
}

// TestReadOnlyChildrenMaySpawnPlaybookOnly: a read-only Claude or Codex child
// is admitted agent.spawn_playbook (its authority is capped at read-only by the
// spawn gate) while every write, commit, ticket, worktree, and raw-spawn tool
// stays excluded.
func TestReadOnlyChildrenMaySpawnPlaybookOnly(t *testing.T) {
	t.Parallel()
	const tool = "agent.spawn_playbook"
	claudeSpec := StartSpec{
		Root:            "/work",
		Profile:         builtinProfile(t, AgentWorkerProfile(BackendClaude)),
		WSMCP:           &MCPCommand{Command: "/bin/ws-mcp"},
		PermissionLevel: PermissionReadOnly,
		RemoveSubagents: true,
	}
	args, err := claudeArgs(claudeSpec)
	if err != nil {
		t.Fatal(err)
	}
	allowed := args[slices.Index(args, "--allowedTools")+1:]
	if !slices.Contains(allowed, claudeMCPToolName(ReservedMCPServer, tool)) {
		t.Errorf("claude read-only --allowedTools missing %s: %v", tool, allowed)
	}
	for _, excluded := range testMutatingAndExcludedWSTools {
		if slices.Contains(allowed, claudeMCPToolName(ReservedMCPServer, excluded)) {
			t.Errorf("claude read-only allows %q", excluded)
		}
	}

	cfg := codexThreadConfig(StartSpec{
		Root:            "/work",
		Profile:         builtinProfile(t, AgentWorkerProfile(BackendCodex)),
		MCPSession:      &MCPSession{URL: "http://127.0.0.1:9999/mcp/session"},
		PermissionLevel: PermissionReadOnly,
	})
	tools := cfg["mcp_servers"].(map[string]any)["ws"].(map[string]any)["tools"].(map[string]any)
	if entry, ok := tools[tool].(map[string]any); !ok || entry["approval_mode"] != "approve" {
		t.Errorf("codex read-only ws.tools[%s] = %v, want approve", tool, tools[tool])
	}
	for _, excluded := range testMutatingAndExcludedWSTools {
		if _, ok := tools[excluded]; ok {
			t.Errorf("codex read-only allows %q", excluded)
		}
	}
}

func TestCodexThreadConfigJSONRoundTrip(t *testing.T) {
	t.Parallel()
	cfg := codexThreadConfig(StartSpec{
		Root:            "/work",
		Profile:         builtinProfile(t, AgentWorkerProfile(BackendCodex)),
		MCPSession:      &MCPSession{URL: "http://127.0.0.1:9999/mcp/session"},
		PermissionLevel: PermissionReadOnly,
	})
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		MCPServers map[string]struct {
			Tools map[string]struct {
				ApprovalMode string `json:"approval_mode"`
			} `json:"tools"`
		} `json:"mcp_servers"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	wsTools := decoded.MCPServers["ws"].Tools
	if wsTools["path.generate"].ApprovalMode != "approve" {
		t.Fatalf("decoded ws.tools[path.generate] = %+v", wsTools["path.generate"])
	}
	if _, ok := wsTools["git.commit"]; ok {
		t.Fatalf("decoded ws.tools unexpectedly includes git.commit")
	}
}

// TestAgentWSToolsListSageGateAndStamp: a spawned ticket-handler runs
// tickets.sage_gate and tickets.sage_stamp, so every agent.spawn child lists
// them; the pi worker, mini-lead, and child-safe loadouts never do.
func TestAgentWSToolsListSageGateAndStamp(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"tickets.sage_gate", "tickets.sage_stamp"} {
		if !slices.Contains(AgentWSTools, name) {
			t.Errorf("AgentWSTools lacks %s", name)
		}
		for loadout, tools := range map[string][]string{"ChildSafeWSTools": ChildSafeWSTools} {
			if slices.Contains(tools, name) {
				t.Errorf("%s must not list %s", loadout, name)
			}
		}
	}
}

func TestWorkerWSToolsIncludeAgendaClearAndChildSafeExcludesIt(t *testing.T) {
	t.Parallel()
	if !slices.Contains(workerWorkflowTools, "agenda.clear") {
		t.Fatalf("workerWorkflowTools missing agenda.clear: %v", workerWorkflowTools)
	}
	if !slices.Contains(AgentWSTools, "agenda.clear") {
		t.Fatalf("AgentWSTools missing agenda.clear: %v", AgentWSTools)
	}
	if slices.Contains(ChildSafeWSTools, "agenda.clear") {
		t.Fatalf("ChildSafeWSTools must exclude agenda.clear: %v", ChildSafeWSTools)
	}
	for _, backend := range []string{BackendClaude, BackendCodex, BackendWerk} {
		profile := builtinProfile(t, AgentWorkerProfile(backend))
		if !slices.Contains(profile.WSTools, "agenda.clear") {
			t.Errorf("%s hosted worker profile missing agenda.clear: %v", backend, profile.WSTools)
		}
	}
}

// TestCodeSymbolsReadAllowlists pins decision (9120): code.symbols is a
// read-only fs tool admitted wherever fs.grep is, except the Rig Studio set.
func TestCodeSymbolsReadAllowlists(t *testing.T) {
	t.Parallel()
	for name, list := range map[string][]string{
		"ChildSafeWSTools":   ChildSafeWSTools,
		"CodexReadWSTools":   CodexReadWSTools,
		"routerExploreTools": routerExploreTools,
	} {
		if !slices.Contains(list, "fs.grep") || !slices.Contains(list, "code.symbols") {
			t.Errorf("%s = %v; want fs.grep and code.symbols", name, list)
		}
	}
	// code.symbols replaces no native tool, so the cutover requirement sets
	// must not demand it from a profile allowlist.
	for name, list := range map[string][]string{
		"fsCutoverReplacement(read-only)":     fsCutoverReplacement(PermissionReadOnly),
		"fsCutoverReplacement(workdir-write)": fsCutoverReplacement(PermissionWorkdirWrite),
		"cutoverReplacement(exec-read)":       cutoverReplacement(LifecyclePolicy{ExecReadTools: true}),
	} {
		if !slices.Contains(list, "fs.grep") || slices.Contains(list, "code.symbols") {
			t.Errorf("%s = %v; want fs.grep and no code.symbols", name, list)
		}
	}
	if slices.Contains(RigStudioToolset, "code.symbols") {
		t.Errorf("RigStudioToolset must not admit code.symbols: %v", RigStudioToolset)
	}
}
