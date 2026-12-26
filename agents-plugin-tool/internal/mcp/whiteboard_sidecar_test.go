package mcp

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func sidecarListed(t *testing.T, s *Server) map[string]bool {
	t.Helper()
	res := s.handle(context.Background(), request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/list"})
	if responseIsError(res) {
		t.Fatalf("list: %+v", res)
	}
	names := map[string]bool{}
	for _, tool := range res.Result.(map[string]any)["tools"].([]map[string]any) {
		names[s.connectionDescriptor().aliases.canonical(tool["name"].(string))] = true
	}
	return names
}

func TestWhiteboardExecuteHostedCatalog(t *testing.T) {
	f := newExecuteFixture(t)
	enableCatalogMode(t, f.server, f.key)
	for _, enabled := range []bool{false, true, false} {
		f.owner.mu.Lock()
		f.owner.lead.BoardSidecarEnabled = enabled
		f.owner.mu.Unlock()
		entry, ok := f.server.lookupSession(f.key)
		names := discoveryToolNames(f.server.codeModeDiscoveryTools(f.key, entry, ok))
		if names[whiteboardExecuteTool] != enabled || !names[whiteboardExploreTool] || names["whiteboard.query"] == enabled || names["whiteboard.update"] == enabled {
			t.Fatalf("opt-in=%v live discovery=%v", enabled, sortedCatalogNames(names))
		}
		render := HostedRender{Harness: "claude", Records: f.owner, Boards: f.boards, Conversation: wsmailbox.ReplyID(f.key)}
		manual, err := RenderLeadManual(f.server.environ(), f.root, render, f.key)
		if err != nil {
			t.Fatal(err)
		}
		live, _, _ := f.server.codeModeCatalog(f.key, entry, ok)
		for source, text := range map[string]string{"launch": manual, "live": live} {
			_, block, found := strings.Cut(text, "namespace whiteboard {")
			block, _, _ = strings.Cut(block, "\n  }")
			if !found || strings.Contains(block, "function execute(") != enabled || !strings.Contains(text, "ws.whiteboard.explore —") || strings.Contains(block, "function query(") == enabled || enabled && strings.Contains(block, "function update(") {
				t.Errorf("%s opt-in=%v board catalog=%q", source, enabled, block)
			}
		}
		if sidecarListed(t, f.server)["whiteboard.update"] == enabled {
			t.Error("direct update visibility disagrees with opt-in")
		}
		if !enabled {
			if !responseIsError(executeRPC(context.Background(), f.server, whiteboardExecuteTool, executeArgs())) {
				t.Fatal("ordinary session executed")
			}
		} else {
			for _, name := range []string{"whiteboard.update", "whiteboard.query", whiteboardLoadTool} {
				if !responseIsError(executeRPC(context.Background(), f.server, name, map[string]any{})) {
					t.Fatalf("enabled lead retained %s", name)
				}
			}
		}
	}
	if len(f.backend.snapshot()) != 0 {
		t.Fatal("catalog or refused call launched a child")
	}
}

func TestWhiteboardExecuteNestedExplore(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	enableCatalogMode(t, w.Server, w.key)
	want := map[string]bool{"playbook.read": true, "whiteboard.update": true, "whiteboard.query": true, whiteboardExploreTool: true, "compact": true}
	if names := sidecarListed(t, w.Server); !reflect.DeepEqual(names, want) {
		t.Fatalf("executor wire=%v", names)
	}
	body := mcpResearchText(t, w.rpc("playbook.read", map[string]any{"name": "whiteboard"}), false)
	if !strings.Contains(body, "wb:panel") {
		t.Fatal("authenticated board reference missing grammar")
	}
	viewsBody := mcpResearchText(t, w.rpc("playbook.read", map[string]any{"name": whiteboardViewsPlaybookName}), false)
	assertViewsSplit(t, "executor", body, viewsBody)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	prompt := map[string]any{"session_key": w.key, "prompt": "Read the plan.", "format": "json"}
	nested := startExecuteRPC(t, context.Background(), w.Server, whiteboardExploreTool, prompt)
	var spawn exploreTestSpawn
	wait, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case <-nested.done:
		t.Fatalf("nested explore refused: %+v", nested.result)
	case spawn = <-f.host.spawned:
	case <-wait.Done():
		t.Fatal("nested spawn cancelled")
	}
	if spawn.err != nil || spawn.caller.Parent.ReplyID != w.id || spawn.caller.PolicyKey != w.key {
		t.Fatalf("nested parent=%+v err=%v", spawn.caller.Parent, spawn.err)
	}
	explorer := f.process(t)
	env := explorer.spec.WSMCP.Env
	key := env[wsagent.EnvAgentSessionKey]
	id := wsmailbox.ReplyID(key)
	s := f.connect(t, id, env, false)
	rec, ok := f.owner.RecordByReplyID(id)
	entry, found := s.lookupSession(key)
	if !ok || rec.Tier != "small" || rec.Parent == nil || rec.Parent.ReplyID != w.id || !found || entry.parent != w.key {
		t.Fatalf("wrong nested child tier=%s parent=%+v", rec.Tier, rec.Parent)
	}
	if names := sidecarListed(t, s); !reflect.DeepEqual(names, map[string]bool{"whiteboard.query": true, whiteboardReadReferencedTool: true}) {
		t.Fatalf("explorer wire=%v", names)
	}
	query := func() response {
		return executeRPC(context.Background(), s, "whiteboard.query", map[string]any{"session_key": key, "panel": "p1"})
	}
	if text := mcpResearchText(t, query(), false); !strings.Contains(text, "Plan") {
		t.Fatal(text)
	}
	for _, name := range []string{"whiteboard.update", whiteboardExploreTool, whiteboardExecuteTool} {
		if !responseIsError(executeRPC(context.Background(), s, name, map[string]any{"session_key": key})) {
			t.Fatalf("explorer admitted %s", name)
		}
	}
	// Both connections have cached their markers. Only the binding changes.
	replacement, _, err := NewAgentKeyStore(f.boards).MintBoardSidecarChild(f.root, f.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.owner.BindBoardSidecar(f.key, w.key, replacement); err != nil {
		t.Fatal(err)
	}
	if !responseIsError(query()) || !responseIsError(w.update("plan", executeCommands)) || !responseIsError(w.rpc(whiteboardExploreTool, prompt)) {
		t.Fatal("cached worker or explorer survived rebind")
	}
	if len(sidecarListed(t, w.Server)) != 0 || len(sidecarListed(t, s)) != 0 {
		t.Fatal("revoked tools still advertised")
	}
	explorer.proc.reply("Plan found.")
	if got := exploreResult(t, nested.await(t)); got.Status != "completed" || got.Report != "Plan found." {
		t.Fatal(got)
	}
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatal(got)
	}
	f.checkDelivery(t, w, 0)
}

// The authenticated live executor inherits only workflow.prefer_diagram
// from its parent lead (boardKey). Its own log-emoji setting still governs
// wb:log lines, and a connection that merely names the child key inherits
// nothing.
func TestWhiteboardSidecarPreferDiagramUsesParent(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	setSession := func(key, item, value string) {
		t.Helper()
		res := f.server.sessionResolver(key, builtinConfigDefaults())
		if err := res.Set(item, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: key}); err != nil {
			t.Fatalf("set %s for %q: %v", item, key, err)
		}
	}
	read := func() string {
		t.Helper()
		return mcpResearchText(t, w.rpc("playbook.read", map[string]any{"name": "whiteboard"}), false)
	}
	// Divergent settings: parent diagram on / child off, child emoji on /
	// parent off. Session overrides win over any inherited fixture values.
	setSession(f.key, wsconfig.ItemWorkflowPreferDiagram, "on")
	setSession(w.key, wsconfig.ItemWorkflowPreferDiagram, "off")
	setSession(f.key, wsconfig.ItemWorkflowWhiteboardLogEmoji, "off")
	setSession(w.key, wsconfig.ItemWorkflowWhiteboardLogEmoji, "on")
	if got := w.Server.preferDiagramKey(w.key); got != f.key {
		t.Fatalf("authenticated executor diagram key = %q, want parent %q", got, f.key)
	}
	if got := f.server.preferDiagramKey(f.key); got != f.key {
		t.Fatalf("lead diagram key = %q, want own key", got)
	}
	if got := f.server.preferDiagramKey(w.key); got != w.key {
		t.Fatalf("unauthenticated naming of child key inherited %q, want caller key %q", got, w.key)
	}
	body := read()
	if !strings.Contains(body, preferDiagramRule) {
		t.Fatal("parent prefer_diagram=on did not reach the executor's whiteboard read")
	}
	if !strings.Contains(body, whiteboardLogEmojiRule) {
		t.Fatal("caller log-emoji=on lost when diagram inherited from parent")
	}
	if !strings.Contains(body, "wb:panel") {
		t.Fatal("authenticated board reference lost grammar")
	}
	assertViewsSplit(t, "executor", body, mcpResearchText(t, w.rpc("playbook.read", map[string]any{"name": whiteboardViewsPlaybookName}), false))
	// Authenticated public executor read: lead-only blocks omitted whole,
	// shared guards retained, command syntax once, ws-view served separately.
	// Host-truncation guard runs with prefer_diagram and log-emoji both on.
	assertSidecarReadsUnderHostCap(t, "executor prefer_diagram+emoji", body, w.rpc("playbook.read", map[string]any{"name": whiteboardViewsPlaybookName}))
	assertWhiteboardGuardSamples(t, "public executor read", body, false, false)
	if n := strings.Count(body, "## Command syntax"); n != 1 {
		t.Fatalf("public executor read command syntax sections = %d, want 1", n)
	}
	// The sidecar-mode lead's own whiteboard read still redirects to the
	// execute guide (panel + brief reply cue), never the full grammar.
	guide := mcpResearchText(t, executeRPC(context.Background(), f.server, "playbook.read", map[string]any{"name": "whiteboard", "session_key": f.key}), false)
	assertNoLeadMarkers(t, "sidecar lead redirect", guide)
	if !strings.Contains(guide, "request a panel paired with a brief reply pointing to the panel without repeating its text") || strings.Contains(guide, "<wb:topic") || strings.Contains(guide, "## Each turn") {
		t.Fatal("sidecar lead whiteboard read did not redirect to the execute guide")
	}
	// Flip only the diagram pair: the child's own on must not leak through,
	// and the caller's emoji setting stays in force.
	setSession(f.key, wsconfig.ItemWorkflowPreferDiagram, "off")
	setSession(w.key, wsconfig.ItemWorkflowPreferDiagram, "on")
	body = read()
	if strings.Contains(body, preferDiagramRule) {
		t.Fatal("child prefer_diagram=on leaked despite parent off")
	}
	if !strings.Contains(body, whiteboardLogEmojiRule) {
		t.Fatal("caller log-emoji changed with the parent diagram setting")
	}
	assertWhiteboardGuardSamples(t, "public executor read after diagram flip", body, false, false)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	// An accepted long/structured reply surfaces exactly one labelled
	// wb:reply advisory via whiteboard.update, and the dispatch still
	// completes (the write is accepted, never replayed to clear it).
	longReply := `<wb:topic name="design"><wb:reply>` + strings.Repeat("word ", 120) + "\n\n- one\n- two</wb:reply></wb:topic>"
	text := mcpResearchText(t, w.update("plan", longReply), false)
	if lines := whiteboardReplyWarningLines(text); len(lines) != 1 || !strings.HasPrefix(lines[0], "warning: topic design entry e") || !strings.Contains(lines[0], ": wb:reply:") {
		t.Fatalf("accepted long reply warning lines = %v, want one labelled wb:reply advisory\nresponse:\n%s", lines, text)
	}
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatal(got)
	}
	f.checkDelivery(t, w, 0)
}

func TestWhiteboardSidecarReadOnlyWerkCodeMode(t *testing.T) {
	f := newExecuteRecovery(t)
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendWerk]
	reg.Backend, reg.ProcessKind, reg.WorkerHTTPMCP = executeLeadBackend{f.backend}, wsagent.ProcessExternal, false
	f.opts.Holders = lifecycleHolders{}
	f.opts.Backends = map[string]wsagent.BackendRegistration{wsagent.BackendWerk: reg, wsagent.BackendClaude: f.opts.Backends[wsagent.BackendClaude]}
	f.opts.ReserveWhiteboardSidecarChange = func(key string) (func(), error) { return f.boards.ReserveWhiteboardSidecarChange(key) }
	for _, tier := range []string{"medium", "small"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(f.opts.Config, tier, "", "fixture/model", wsagent.BackendWerk, "low"); err != nil {
			t.Fatal(err)
		}
	}
	f.restart(t)
	lead, err := f.host.CreateLead(wsagent.BackendWerk, f.root, wsagent.LeadOptions{PermissionLevel: wsagent.PermissionReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	key := f.row(t, lead.ID).WSKey
	authority := wsfs.AuthorityReadOnly
	s := NewServerWithOptions(ServerOptions{
		Root: f.root, Version: "test", Harness: wsagent.BackendWerk, BoardOwner: true, Boards: f.boards,
		Conversation: lead.ID, Agents: f.host, RecordReader: f.host, CallerBinding: f.host.Runner,
		Env:         append(os.Environ(), envHostedSession+"=1", envHostedSessionKey+"="+key),
		ExecCutover: wsagent.BackendWerk, FileWrites: &FileWriteSession{
			Root: f.root, Authority: wsfs.AuthorityReadOnly, LiveAuthority: true,
			CurrentAuthority: func() wsfs.Authority { return authority },
		},
	})
	t.Cleanup(func() { s.Close(); joinDashboardNudges(t, s) })
	enableCatalogMode(t, s, key)
	const execute = `return ws.whiteboard_execute({intents:{plan:"Check the plan."},format:"json"});`
	const explore = `return ws.whiteboard_explore({prompt:"Read the plan.",format:"json"});`
	denied := func(server *Server, caller string) {
		t.Helper()
		entry, found := server.lookupSession(caller)
		names := discoveryToolNames(server.codeModeDiscoveryTools(caller, entry, found))
		for tool, code := range map[string]string{whiteboardExecuteTool: execute, whiteboardExploreTool: explore} {
			if names[server.connectionDescriptor().aliases.advertised(tool)] {
				t.Errorf("advertised %s", tool)
			}
			if res := runDo(t, server, caller, code); !responseIsError(res) || !strings.Contains(doResponseText(res), "ChildSafeWSTools") {
				t.Fatalf("%s escaped the read-only gate: %s", tool, doResponseText(res))
			}
		}
	}
	denied(s, key)
	if _, err := f.host.SetWhiteboardSidecar(lead.ID, true); err != nil {
		t.Fatal(err)
	}
	entry, found := s.lookupSession(key)
	block, _, _ := s.codeModeCatalog(key, entry, found)
	checkSidecarCatalog(t, block, true, true)
	for _, code := range []string{`ws.fs_write({path:"denied",content:"test"})`, `ws.agent_spawn({})`, `ws.whiteboard_update({commands:"denied"})`} {
		if res := runDo(t, s, key, code); !responseIsError(res) || !strings.Contains(doResponseText(res), "ChildSafeWSTools") {
			t.Fatalf("%s: %s", code, doResponseText(res))
		}
	}
	child, err := s.sessions.mint(f.root, roleLead, key)
	if err != nil {
		t.Fatal(err)
	}
	worker := f.connect(t, wsmailbox.ReplyID(child), map[string]string{wsagent.EnvAgentSessionKey: child, wsagent.EnvPermissionLevel: "read-only"}, false)
	denied(worker, child)
	// Supplying the owner's key must not turn the worker connection into the owner.
	denied(worker, key)
	authority = "" // A revoked live binding is also treated as read-only by the general gate.
	denied(s, key)
	authority = wsfs.AuthorityReadOnly
	// The fake executor replies without any board call, so the public
	// dispatch settles failed with no_board_tool_calls; the point here is
	// that the read-only gate admits both board children.
	for _, step := range []struct{ code, reply, status, reason string }{
		{execute, `{"plan":"noop"}`, "failed", boardFailureNoBoardCalls},
		{explore, "Plan found.", "completed", ""},
	} {
		call := startExecuteRPC(t, context.Background(), s, "do", map[string]any{"code": step.code})
		start, ok := wstestutil.WaitSignalOr(t, "board child dispatch", call.done, f.backend.started)
		if !ok {
			t.Fatalf("no child dispatch: %s", doResponseText(call.result))
		}
		wstestutil.WaitSignal(t, "board child received prompt", start.proc.inputSent)
		start.proc.reply(step.reply)
		if got := doValue(t, call.await(t)).(map[string]any); got["status"] != step.status || (step.reason != "" && got["failure_reason"] != step.reason) {
			t.Fatal(got)
		}
	}
}

func TestWhiteboardSidecarIsolation(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	identityBefore := sessionTestRow(t, w.sessions, w.key).identity
	policyBefore, markerBefore, markerNullBefore := sidecarSQLState(t, w.sessions, w.key)
	if policyBefore != f.key || markerNullBefore || !strings.Contains(string(markerBefore), w.key) {
		t.Fatalf("issued sidecar state = policy %q marker %s null=%v", policyBefore, markerBefore, markerNullBefore)
	}
	if claimed, err := f.server.sessions.claimSession(mustSessionDirs(t, f.server.sessions), w.key, identityBefore, f.key, f.key); err != nil || claimed {
		t.Fatalf("claimSession conflict = (%v, %v), want (false, nil)", claimed, err)
	}
	policyAfter, markerAfter, markerNullAfter := sidecarSQLState(t, w.sessions, w.key)
	if after := sessionTestRow(t, w.sessions, w.key).identity; string(after) != string(identityBefore) || policyAfter != policyBefore || markerNullAfter != markerNullBefore || string(markerAfter) != string(markerBefore) {
		t.Fatalf("conflicting claim rewrote identity/policy/marker: identity=%v policy=%q marker=%s null=%v", string(after) == string(identityBefore), policyAfter, markerAfter, markerNullAfter)
	}
	if children, err := f.server.sessions.children(f.key, 3); err != nil || len(children) != 0 {
		t.Fatalf("private key exposed: %d children, %v", len(children), err)
	}
	other, err := f.server.sessions.mint(f.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	seedLeadBoard(t, f.server, f.key, subleadSeed)
	status := mintSublead(t, f.server, f.root, f.key, "runner")
	plain, err := f.server.sessions.mint(f.root, roleLead, f.key)
	if err != nil {
		t.Fatal(err)
	}
	// No restrictive allowlist here. The keyed gate itself must reject.
	ordinary := f.connect(t, wsmailbox.ReplyID(plain), map[string]string{wsagent.EnvAgentSessionKey: plain}, false)
	for _, key := range []string{plain, status} {
		for name, args := range map[string]map[string]any{
			whiteboardExecuteTool: executeArgs(), whiteboardExploreTool: {"prompt": "read"}, "whiteboard.update": {"commands": `<wb:topic name="work"><wb:add class="check"><wb:title>Forbidden</wb:title></wb:add></wb:topic>`},
		} {
			args["session_key"] = key
			if !responseIsError(executeRPC(context.Background(), ordinary, name, args)) {
				t.Fatalf("child admitted %s", name)
			}
		}
	}
	mcpResearchText(t, executeRPC(context.Background(), ordinary, "whiteboard.update", map[string]any{"session_key": status, "commands": `<wb:topic name="work"><wb:log>progress</wb:log></wb:topic>`}), false)
	for _, key := range []string{other, status, f.key} {
		if !responseIsError(w.rpc("whiteboard.update", map[string]any{"session_key": key, "commands": "intent " + w.request + " plan\n" + executeCommands})) {
			t.Fatal("executor borrowed another key")
		}
	}
	for _, id := range []string{"", wsmailbox.ReplyID(plain)} {
		unbound := f.connect(t, id, w.spec.WSMCP.Env, false)
		if !responseIsError(executeRPC(context.Background(), unbound, "whiteboard.query", map[string]any{"session_key": w.key})) {
			t.Fatal("unauthenticated connection admitted")
		}
	}
	for _, tc := range []struct{ name, parent, markerChild string }{{"copied", f.key, w.key}, {"wrong-parent", other, ""}, {"missing", f.key, ""}} {
		key, err := f.server.sessions.mint(f.root, roleLead, tc.parent)
		if err != nil {
			t.Fatal(err)
		}
		if tc.name != "missing" {
			markerChild := tc.markerChild
			if markerChild == "" {
				markerChild = key
			}
			data, err := json.Marshal(boardSidecarMarker{ChildKey: markerChild, BoardKey: f.key})
			if err != nil {
				t.Fatal(err)
			}
			sessionTestExec(t, f.server.sessions, key, `UPDATE sessions SET board_sidecar = ?, policy_parent = ? WHERE key = ?`, data, f.key, key)
		}
		f.owner.mu.Lock()
		f.owner.lead.BoardSidecarKey = key
		f.owner.mu.Unlock()
		s := f.connect(t, wsmailbox.ReplyID(key), map[string]string{wsagent.EnvAgentSessionKey: key, wsagent.EnvPermissionLevel: "read-only"}, false)
		if !responseIsError(executeRPC(context.Background(), s, "whiteboard.query", map[string]any{"session_key": key})) {
			t.Fatal(tc.name)
		}
		viewsRes := s.handlePlaybookRead(json.RawMessage("1"), map[string]any{"name": whiteboardViewsPlaybookName, "session_key": key})
		viewsText := doResponseText(viewsRes)
		if !responseIsError(viewsRes) || !strings.Contains(viewsText, "served only to live board-sidecar") {
			t.Fatalf("%s playbook.read was not refused as a dead sidecar: %s", tc.name, viewsText)
		}
		_, recipes := trimmedViewConventions(t)
		if strings.Contains(viewsText, recipes) {
			t.Fatalf("%s playbook.read leaked ws-view-recipes text", tc.name)
		}
	}
	f.owner.mu.Lock()
	f.owner.lead.BoardSidecarKey = w.key
	f.owner.lead.ClosedAt = "closed"
	f.owner.mu.Unlock()
	if !responseIsError(w.update("plan", executeCommands)) || !responseIsError(w.rpc("whiteboard.query", map[string]any{})) {
		t.Fatal("dead lead still admitted")
	}
	viewsRes := w.handlePlaybookRead(json.RawMessage("1"), map[string]any{"name": whiteboardViewsPlaybookName, "session_key": w.key})
	viewsText := doResponseText(viewsRes)
	if !responseIsError(viewsRes) || !strings.Contains(viewsText, "served only to live board-sidecar") {
		t.Fatalf("closed lead playbook.read was not refused: %s", viewsText)
	}
	_, recipes := trimmedViewConventions(t)
	if strings.Contains(viewsText, recipes) {
		t.Fatal("closed lead playbook.read leaked ws-view-recipes text")
	}
	// Every executor board call was refused before reaching the daemon's
	// counters, so the clean turn settles failed, not a silent noop.
	w.proc.reply(`{"plan":"noop"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "failed" || got.FailureReason != boardFailureNoBoardCalls ||
		got.Retryable || got.Results["plan"].Status != "failed" || got.Results["plan"].Error != got.Error {
		t.Fatal(got)
	}
	f.checkDelivery(t, w, 0)
}

func TestWhiteboardSidecarRenderFeedback(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	owner := wsmailbox.ReplyID(f.key)
	wswhiteboard.RecordRenderError(owner, "p41", "e42", "chart", 1, 2, "owner chart failure")
	wswhiteboard.RecordRenderError(owner, "p41", "e42", "view", 1, 0, "owner view failure")
	wswhiteboard.RecordRenderError(w.id, "p51", "e52", "view", 1, 0, "worker-only failure")
	commands := `<wb:topic name="feedback"><wb:panel name="diagram" title="Feedback"><wb:raw><ws:view><v:article><v:chart title="Spend">{bad json</v:chart></v:article></ws:view></wb:raw></wb:panel></wb:topic>`
	first := mcpResearchText(t, w.update("plan", commands), false)
	for _, want := range []string{
		`warning: p41 (e42), view 1, chart 2 failed in the browser: owner chart failure. Correct the <v:chart> Vega-Lite specification in a new panel version.`,
		`warning: p41 (e42), view 1 failed in the browser: owner view failure. Correct the <ws:view> markup in a new panel version.`,
		`warning: ws:view <v:chart> has invalid JSON`,
		`Fix the chart body and resubmit one Vega-Lite JSON object.`,
		`applied:`,
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("sidecar update missing %q:\n%s", want, first)
		}
	}
	if strings.Contains(first, "worker-only failure") || strings.Count(first, "owner chart failure") != 1 {
		t.Fatalf("sidecar feedback routing/dedup:\n%s", first)
	}
	second := mcpResearchText(t, w.update("plan", `<wb:topic name="feedback" label="feedback"/>`), false)
	if strings.Contains(second, "owner chart failure") || strings.Contains(second, "owner view failure") {
		t.Fatalf("sidecar feedback repeated:\n%s", second)
	}
	if got := wswhiteboard.TakeRenderErrors(w.id); len(got) != 1 || !strings.Contains(got[0], "worker-only failure") {
		t.Fatalf("worker-key feedback = %v", got)
	}
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatalf("execution result = %+v", got)
	}
	f.checkDelivery(t, w, 0)
}
