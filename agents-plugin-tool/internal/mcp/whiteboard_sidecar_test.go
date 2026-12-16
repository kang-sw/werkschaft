package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	want := map[string]bool{"playbook.read": true, "whiteboard.update": true, "whiteboard.query": true, whiteboardExploreTool: true}
	if names := sidecarListed(t, w.Server); !reflect.DeepEqual(names, want) {
		t.Fatalf("executor wire=%v", names)
	}
	views, err := wsdoc.ReadConvention("ws-view")
	if err != nil {
		t.Fatal(err)
	}
	body := mcpResearchText(t, w.rpc("playbook.read", map[string]any{"name": "whiteboard"}), false)
	if !strings.Contains(body, strings.TrimSpace(views)) || !strings.Contains(body, "wb:panel") {
		t.Fatal("authenticated board reference missing grammar")
	}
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

func TestWhiteboardSidecarIsolation(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	if err := w.sessions.writeBoardSidecarMarker(w.key, f.key); err == nil {
		t.Fatal("reissued immutable marker")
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
	d, err := w.sessions.dirs()
	if err != nil {
		t.Fatal(err)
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
			data, _ := json.Marshal(boardSidecarMarker{ChildKey: markerChild, BoardKey: f.key})
			if err := os.WriteFile(filepath.Join(d.keyDir(key), boardSidecarMarkerName), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		f.owner.mu.Lock()
		f.owner.lead.BoardSidecarKey = key
		f.owner.mu.Unlock()
		s := f.connect(t, wsmailbox.ReplyID(key), map[string]string{wsagent.EnvAgentSessionKey: key, wsagent.EnvPermissionLevel: "read-only"}, false)
		if !responseIsError(executeRPC(context.Background(), s, "whiteboard.query", map[string]any{"session_key": key})) {
			t.Fatal(tc.name)
		}
	}
	f.owner.mu.Lock()
	f.owner.lead.BoardSidecarKey = w.key
	f.owner.lead.ClosedAt = "closed"
	f.owner.mu.Unlock()
	if !responseIsError(w.update("plan", executeCommands)) || !responseIsError(w.rpc("whiteboard.query", map[string]any{})) {
		t.Fatal("dead lead still admitted")
	}
	w.proc.reply(`{"plan":"noop"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "noop" {
		t.Fatal(got)
	}
	f.checkDelivery(t, w, 0)
}
