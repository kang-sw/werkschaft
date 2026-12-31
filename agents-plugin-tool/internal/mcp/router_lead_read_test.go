package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var routerLeadReadNames = []string{"whiteboard.query", "agenda.list", "agent.list"}

// Launch through the real classifier/runner and resolve the worker's MCP token.
// The external model process alone is scripted by boardRouteFixture.
func startRouterLeadReader(t *testing.T, f *boardRouteFixture) *routedWorker {
	t.Helper()
	entry := wsinbox.Entry{User: true, Parts: []string{"What is the current working state?"}}
	var accepted wsdashboard.PageRoute
	wstestutil.Wait(t, "plain explorer admission", func() (bool, string) {
		route := f.host.ClassifyPageInput(f.ctx, f.lead, entry)
		if route != nil && route.Admit(wsinbox.Record{
			Name: fmt.Sprintf("reader-%d.json", len(f.host.RouterHistory(f.lead).Cards)), Entry: entry,
		}) {
			accepted = route
		}
		return accepted != nil, "waiting for explorer slot"
	})
	accepted.Start()
	start := receiveMCPResearch(t, "plain explorer process", f.backend.started)
	wstestutil.WaitSignal(t, "plain explorer input", start.proc.inputSent)
	w := f.workerHello(t, start, true)
	w.Server.transcript = f.daemon
	if w.Server.routerBoard != nil {
		t.Fatal("plain explorer acquired private board authority")
	}
	entrySession, ok := w.Server.routerExploreSession()
	if !ok || entrySession.scope != roleLeaf || entrySession.parent != "" || w.Server.workerForwards() {
		t.Fatal("plain explorer did not retain local leaf authority")
	}
	return w
}

func routerLeadReadCall(t *testing.T, s *Server, owner, tool string, args map[string]any, failed bool) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"name": tool, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	resp := s.callToolInternal(context.Background(), request{ID: json.RawMessage("1"), Params: raw}, dispatchOptions{})
	wire, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if owner != "" && strings.Contains(string(wire), owner) {
		t.Fatalf("%s leaked the owner key", tool)
	}
	if responseIsError(resp) != failed {
		t.Fatalf("%s failed=%v, want %v: %s", tool, responseIsError(resp), failed, doResponseText(resp))
	}
	return doResponseText(resp)
}

func routerLeadOwnerCall(t *testing.T, f *boardRouteFixture, tool string, args map[string]any) string {
	t.Helper()
	args["session_key"] = f.key
	text, failed := rigStudioCallTool(t, f.server, tool, args)
	if failed {
		t.Fatalf("owner %s: %s", tool, text)
	}
	return text
}

func TestRouterLeadReadLiveSources(t *testing.T) {
	for _, only := range []bool{false, true} {
		t.Run(fmt.Sprintf("whiteboard-only-%v", only), func(t *testing.T) {
			f := newBoardRouteFixture(t, "explore_new")
			if _, err := f.host.SetWhiteboardOnly(f.lead, only); err != nil {
				t.Fatal(err)
			}
			// Keep ordinary Lead query access available for the shared observer check.
			if _, err := f.host.SetWhiteboardSidecar(f.lead, false); err != nil {
				t.Fatal(err)
			}
			w := startRouterLeadReader(t, f)
			for _, name := range routerLeadReadNames {
				if !listToolNames(t, w.Server)[name] {
					t.Fatalf("discovery omitted %s", name)
				}
			}
			for _, tool := range w.Server.filteredTools() {
				if !slices.Contains(routerLeadReadNames, tool["name"].(string)) {
					continue
				}
				schema, err := json.Marshal(tool["inputSchema"])
				if err != nil || strings.Contains(string(schema), "session_key") {
					t.Fatalf("%s schema exposes session_key", tool["name"])
				}
			}
			boardDir := f.boards.boardDirForKey(f.key)
			if _, err := os.Stat(boardDir); !os.IsNotExist(err) {
				t.Fatalf("fixture unexpectedly has a board: %v", err)
			}
			routerLeadReadCall(t, w.Server, f.key, "whiteboard.query", map[string]any{}, false)
			if _, err := os.Stat(boardDir); !os.IsNotExist(err) {
				t.Fatalf("absent-board query created a board: %v", err)
			}
			if text := routerLeadReadCall(t, w.Server, f.key, "agent.list", map[string]any{"format": "json"}, false); strings.TrimSpace(text) != "[]" {
				t.Fatalf("silent explorer appeared as a delegated child: %s", text)
			}
			// Ordinary Lead listing still includes the same real silent child.
			ordinary := routerLeadOwnerCall(t, f, "agent.list", map[string]any{"format": "json"})
			var children []wsagent.AgentChild
			if err := json.Unmarshal([]byte(ordinary), &children); err != nil || len(children) != 1 || children[0].Address != "id:"+w.id {
				t.Fatalf("ordinary Lead listing changed: %s (%v)", ordinary, err)
			}
			routerLeadOwnerCall(t, f, "agenda.set", map[string]any{"key": "work", "value": map[string]any{
				"summary": "Owner summary " + f.key, "body": "owner-only-body",
			}})
			routerLeadOwnerCall(t, f, "agenda.set", map[string]any{"key": "second", "value": []any{"second-owner-blob"}})
			routerLeadOwnerCall(t, f, "todo.add", map[string]any{"key": "private-task", "title": "piggyback-sentinel"})
			routerLeadOwnerCall(t, f, "whiteboard.update", map[string]any{"commands": "<wb:topic name=\"state\"><wb:add class=\"technical\"><wb:title>Owner ask " + f.key + "</wb:title></wb:add></wb:topic>"})
			routerLeadOwnerCall(t, f, "mailbox.lookup_peers", map[string]any{"scope": "worktree"})
			if err := (wsmailbox.Paths{}).Store().PostSystem(f.lead, "owner-piggyback-sentinel", "private-owner-mail", time.Unix(1700000000, 0)); err != nil {
				t.Fatal(err)
			}
			if badge := f.server.mailboxPiggybackBadge(f.key); badge == "" {
				t.Fatal("owner unread badge was not armed")
			}
			// One daemon-owned tracker is injected into both authenticated callers.
			seen := NewWhiteboardSeen(nil)
			f.server.whiteboardSeen, w.Server.whiteboardSeen = seen, seen
			text := routerLeadReadCall(t, w.Server, f.key, "whiteboard.query", map[string]any{"payload": map[string]any{"id": 1}}, false)
			if !strings.Contains(text, "Owner ask") {
				t.Fatalf("explorer read a different board: %s", text)
			}
			seen.mu.Lock()
			n := len(seen.sessions)
			seen.mu.Unlock()
			if n != 0 {
				t.Fatal("explorer advanced shared seen state")
			}
			routerLeadOwnerCall(t, f, "whiteboard.query", map[string]any{"payload": map[string]any{"id": 1}})
			seen.mu.Lock()
			st := seen.sessions[f.key]
			observed := st != nil && len(st.seen) == 1
			seen.mu.Unlock()
			if !observed {
				t.Fatal("ordinary Lead query failed to observe its printed item")
			}
			summary := routerLeadReadCall(t, w.Server, f.key, "agenda.list", map[string]any{}, false)
			if !strings.Contains(summary, "{body, summary}") || !strings.Contains(summary, "second-owner-blob") || strings.Contains(summary, "owner-only-body") {
				t.Fatalf("wrong owner agenda summary: %s", summary)
			}
			key := routerLeadReadCall(t, w.Server, f.key, "agenda.list", map[string]any{"key": "work"}, false)
			var value map[string]any
			if err := json.Unmarshal([]byte(key), &value); err != nil || value["body"] != "owner-only-body" {
				t.Fatalf("key read is not the clean owner blob: %s (%v)", key, err)
			}
			full := routerLeadReadCall(t, w.Server, f.key, "agenda.list", map[string]any{"full": true}, false)
			if !strings.Contains(full, "owner-only-body") || !strings.Contains(full, "second-owner-blob") {
				t.Fatalf("full owner agenda missing data: %s", full)
			}
			agents := routerLeadReadCall(t, w.Server, f.key, "agent.list", map[string]any{}, false)
			for _, out := range []string{text, summary, key, full, agents} {
				if strings.Contains(out, "piggyback-sentinel") || strings.Contains(out, "private-owner-mail") {
					t.Fatal("owner read acquired unrelated piggyback")
				}
			}
			for _, args := range []map[string]any{{"key": "missing-" + f.key}, {"key": "work", "full": true}, {"key": 42}, {"full": "yes"}} {
				routerLeadReadCall(t, w.Server, f.key, "agenda.list", args, true)
			}
			routerLeadReadCall(t, w.Server, f.key, "whiteboard.query", map[string]any{"id": "invalid-" + f.key}, true)
		})
	}
}

func TestRouterLeadReadAdmission(t *testing.T) {
	f := newBoardRouteFixture(t, "explore_new")
	w := startRouterLeadReader(t, f)
	for _, tool := range routerLeadReadNames {
		for _, supplied := range []any{nil, "", " ", w.key, f.key, "foreign-key", 7, false, []any{}, map[string]any{}} {
			routerLeadReadCall(t, w.Server, f.key, tool, map[string]any{"session_key": supplied}, true)
			routerEscalateInner(t, w.Server, tool, map[string]any{"session_key": supplied})
		}
		routerLeadReadCall(t, w.Server, f.key, tool, map[string]any{}, false)
	}
	denied := []string{
		"whiteboard.update", "whiteboard.execute", "whiteboard.explore", "whiteboard.load", "compact",
		"agenda.set", "agenda.clear", "agent.spawn", "agent.spawn_playbook", "agent.spawn_batch", "agent.grant",
		"exec.run", "exec.shell", "mailbox.history", "mailbox.read", "mailbox.send", "mailbox.recv", "note.query",
		"do", "call",
	}
	names := listToolNames(t, w.Server)
	for _, tool := range denied {
		if names[tool] {
			t.Errorf("discovery exposed %s", tool)
		}
		routerLeadReadCall(t, w.Server, f.key, tool, map[string]any{}, true)
		routerEscalateInner(t, w.Server, tool, map[string]any{})
	}
	routerLeadReadCall(t, w.Server, f.key, "transcript.search", map[string]any{"target": "id:" + f.lead, "query": "needle"}, false)
	for _, target := range []string{"id:sibling", "id:foreign-lead"} {
		routerLeadReadCall(t, w.Server, f.key, "transcript.read", map[string]any{"target": target, "source": "ring"}, true)
		routerLeadReadCall(t, w.Server, f.key, "transcript.search", map[string]any{"target": target, "query": "needle"}, true)
	}
	// Existing tools continue normalizing null, blank and own-key values.
	for _, supplied := range []any{nil, "", " ", w.key} {
		routerLeadReadCall(t, w.Server, f.key, "fs.list", map[string]any{"path": ".", "session_key": supplied}, false)
	}
	if _, err := f.host.CloseConversation(f.lead); err != nil {
		t.Fatal(err)
	}
	for _, tool := range routerLeadReadNames {
		routerLeadReadCall(t, w.Server, f.key, tool, map[string]any{}, true)
	}
	if len(listToolNames(t, w.Server)) != 0 {
		t.Fatal("closed owner retained explorer discovery")
	}
}

func TestRouterLeadReadChildren(t *testing.T) {
	f := newBoardRouteFixture(t, "explore_new")
	idle := startRouterLeadReader(t, f)
	w := startRouterLeadReader(t, f)
	idle.proc.reply("done")
	wstestutil.Wait(t, "idle explorer", func() (bool, string) {
		cards := f.host.RouterHistory(f.lead).Cards
		return len(cards) == 2 && cards[0].Status != "running", "waiting for card settlement"
	})
	if text := routerLeadReadCall(t, w.Server, f.key, "agent.list", map[string]any{"format": "json"}, false); strings.TrimSpace(text) != "[]" {
		t.Fatalf("active/idle silent children leaked: %s", text)
	}
	spawn := routerLeadOwnerCall(t, f, "agent.spawn", map[string]any{
		"prompt": "Report the current state.", "tier": "small", "authority": "read-only",
		"label": "delegated-" + f.key, "format": "json",
	})
	var child wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(spawn), &child); err != nil || child.Address == "" {
		t.Fatalf("spawn response: %s (%v)", spawn, err)
	}
	start := receiveMCPResearch(t, "delegated child", f.backend.started)
	wstestutil.WaitSignal(t, "delegated child input", start.proc.inputSent)
	read := func() []wsagent.AgentChild {
		t.Helper()
		text := routerLeadReadCall(t, w.Server, f.key, "agent.list", map[string]any{"format": "json"}, false)
		var children []wsagent.AgentChild
		if err := json.Unmarshal([]byte(text), &children); err != nil || len(children) != 1 || children[0].Address != child.Address || children[0].Activity != nil {
			t.Fatalf("wrong owning-Lead child projection: %s (%v)", text, err)
		}
		if strings.Contains(text, "ws_key") || !strings.HasPrefix(children[0].Address, "id:") {
			t.Fatal("child wire exposed a credential field")
		}
		return children
	}
	routerLeadReadCall(t, w.Server, f.key, "transcript.read", map[string]any{"target": child.Address, "source": "ring"}, true)
	routerLeadReadCall(t, w.Server, f.key, "transcript.search", map[string]any{"target": child.Address, "query": "needle"}, true)
	read()
	if _, err := f.host.CloseConversation(strings.TrimPrefix(child.Address, "id:")); err != nil {
		t.Fatal(err)
	}
	if children := read(); children[0].State != wsagent.AgentClosed {
		t.Fatalf("retained closed child vanished: %+v", children)
	}
}

// The live runner covers the ownership proof; this binding permits deterministic
// missing-store and arbitrary child-field errors without corrupting runner state.
type routerLeadReadBinding struct {
	*routerTestBinding
	owner    string
	children []wsagent.AgentChild
	calls    int
}

func (b *routerLeadReadBinding) RouterExploreRead(id, key, tool string) (string, []wsagent.AgentChild, bool) {
	b.calls++
	return b.owner, b.children, b.RouterExploreActive(id, key) && wsagent.IsRouterLeadReadTool(tool)
}

func TestRouterLeadReadRedaction(t *testing.T) {
	f := newHostedKeyFixture(t)
	b := &routerLeadReadBinding{routerTestBinding: newRouterEscalateSpy(f).routerTestBinding, owner: f.hosted}
	b.children = []wsagent.AgentChild{{
		Address: "id:real-child", Label: "label-" + f.hosted, State: wsagent.AgentClosed,
		Error: "error-" + f.hosted, Cwd: "cwd-" + f.hosted, Model: "model-" + f.hosted,
	}}
	h := routerEscalateExplorerHello(f)
	h.Env[wsagent.EnvAllowedTools] += ",whiteboard.query,agenda.list,agent.list"
	s := routerEscalateServer(t, f, b, b.routerTestBinding, h)
	for _, args := range []map[string]any{{"format": "json"}, {"full": true}, {"format": "json", "full": false}, {}} {
		text := routerLeadReadCall(t, s, f.hosted, "agent.list", args, false)
		if !strings.Contains(text, "real-child") || !strings.Contains(text, "label-") {
			t.Fatalf("redaction erased child identity: %s", text)
		}
	}
	routerLeadReadCall(t, s, f.hosted, "agent.list", map[string]any{"full": f.hosted}, true)
	// Missing owner storage puts the target key in the handler error.
	b.owner = "missing-router-owner-key"
	routerLeadReadCall(t, s, b.owner, "agenda.list", map[string]any{}, true)
	before := b.calls
	for _, tool := range routerLeadReadNames {
		routerLeadReadCall(t, s, b.owner, tool, map[string]any{"session_key": nil}, true)
	}
	if b.calls != before {
		t.Fatal("rejected caller keys reached owner resolution")
	}
	b.retired = true
	for _, tool := range routerLeadReadNames {
		routerLeadReadCall(t, s, b.owner, tool, map[string]any{}, true)
	}
	if b.calls != before {
		t.Fatal("revoked binding reached owner resolution")
	}
}

func TestRouterLeadReadWorkflowRestriction(t *testing.T) {
	f := newBoardRouteFixture(t, "explore_new")
	w := startRouterLeadReader(t, f)
	// A stale wsflow launch must stop serving after the owner's mode changes.
	if err := NewAgentKeyStore(f.boards).SetOverride(f.key, wsconfig.ItemWorkflowMode, string(wsflowmode.ModeVanilla)); err != nil {
		t.Fatal(err)
	}
	f.host.RefreshWorkflowModes()
	wstestutil.Wait(t, "owning Lead workflow refresh", func() (bool, string) {
		meta, ok := f.host.SessionMeta(f.lead)
		return ok && meta.WorkflowModeActive == string(wsflowmode.ModeVanilla), meta.WorkflowModeActive
	})
	for _, tool := range routerLeadReadNames {
		routerLeadReadCall(t, w.Server, f.key, tool, map[string]any{}, true)
	}
}

func TestRouterLeadReadColdStagedReplay(t *testing.T) {
	f := newBoardRouteFixture(t, "explore_new")
	if _, err := f.host.SetWhiteboardSidecar(f.lead, false); err != nil {
		t.Fatal(err)
	}
	w := startRouterLeadReader(t, f)
	routerLeadOwnerCall(t, f, "whiteboard.update", map[string]any{"commands": "<wb:topic name=\"cold\"><wb:log>Cold board</wb:log></wb:topic>"})
	var incarnation string
	f.boards.peekHeldByReplyID(f.lead, func(board *wswhiteboard.BoardDB) { incarnation = board.State().LoadedAt })
	on := true
	entry := wsinbox.Entry{Parts: []string{"accepted action"}, StagedActions: []wsinbox.StagedAction{{
		Kind: wsinbox.ActionTopicRubberStamp, Topic: "cold", On: &on, Incarnation: incarnation,
	}}}
	name, _, err := wsinbox.Send(f.inbox, entry, time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	records, err := wsinbox.Drain(f.inbox)
	if err != nil || len(records) != 1 {
		t.Fatalf("staged record: %d (%v)", len(records), err)
	}
	if err := wsinbox.PrepareStagedActions(f.inbox, records); err != nil {
		t.Fatal(err)
	}
	if err := wsinbox.AcceptStagedActions(f.inbox, []string{(wsinbox.Record{Name: name}).ID()}); err != nil {
		t.Fatal(err)
	}
	dir := f.boards.boardDirForKey(f.key)
	f.boards.mu.Lock()
	slot := f.boards.slots[dir]
	slot.timer.Stop()
	slot.due = time.Time{}
	f.boards.mu.Unlock()
	f.boards.expire(dir, slot)
	if f.boards.holdsDir(dir) {
		t.Fatal("board did not become cold")
	}
	routerLeadReadCall(t, w.Server, f.key, "whiteboard.query", map[string]any{"topic": "cold"}, false)
	var topics []string
	if !f.boards.peekHeldByReplyID(f.lead, func(board *wswhiteboard.BoardDB) { topics = board.RubberStampTopics() }) ||
		!reflect.DeepEqual(topics, []string{"cold"}) {
		t.Fatalf("explicit read failed cold staged replay: %v", topics)
	}
	if wsinbox.HasStagedActions(f.inbox) {
		t.Fatal("cold read left accepted staged actions pending")
	}
}

func TestRouterLeadReadPrivateNormalization(t *testing.T) {
	f := newBoardRouteFixture(t, "sidecar-direct")
	w, _ := f.route(t, wsinbox.Entry{Parts: []string{"Which items are on this board?"}})
	for _, args := range []map[string]any{{}, {"session_key": nil}, {"session_key": ""}, {"session_key": " "}, {"session_key": w.key}} {
		routerLeadReadCall(t, w.Server, f.key, "whiteboard.query", args, false)
	}
}

func TestRouterLeadReadRetainedChildren(t *testing.T) {
	f := newExecuteInputLead(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	lead := wsmailbox.ReplyID(f.key)
	var parkedID, closedID string
	for _, closed := range []bool{false, true} {
		key, err := NewAgentKeyStore().MintChild(f.root, f.key)
		if err != nil {
			t.Fatal(err)
		}
		rec := wsagent.Record{
			SchemaVersion: 1, ReplyID: wsmailbox.ReplyID(key), WSKey: key, Root: canonicalRootForTest(t, f.root),
			Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: lead}, Backend: wsagent.BackendClaude,
			Tier: "small", Model: "normal-model", Label: "retained-parked", CreatedAt: "2026-12-31T00:00:00Z",
		}
		if closed {
			rec.ClosedAt, rec.Label = "2026-12-31T00:01:00Z", "retained-closed"
			closedID = rec.ReplyID
		} else {
			parkedID = rec.ReplyID
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.db.PutRecord(ctx, rec.ReplyID, "", raw); err != nil {
			t.Fatal(err)
		}
	}
	f.restart(t)
	if !f.host.OwnsParked(parkedID) {
		t.Fatal("quiet retained child did not load parked")
	}
	f.host.SetUserRouter(routerExplorePool{}, nil)
	if _, err := f.host.SetUserMessagePreRouter(lead, true); err != nil {
		t.Fatal(err)
	}
	// Reuse the token/connection fixture over this restarted runner and store.
	wrapped := &boardRouteFixture{executeRecovery: f.executeRecovery, lead: lead, ctx: ctx}
	w := startRouterLeadReader(t, wrapped)
	text := routerLeadReadCall(t, w.Server, f.key, "agent.list", map[string]any{"format": "json"}, false)
	var children []wsagent.AgentChild
	if err := json.Unmarshal([]byte(text), &children); err != nil || len(children) != 2 {
		t.Fatalf("retained children: %s (%v)", text, err)
	}
	byID := map[string]wsagent.AgentChild{}
	for _, child := range children {
		byID[child.Address] = child
	}
	if child := byID["id:"+parkedID]; child.Label != "retained-parked" || child.State == wsagent.AgentClosed {
		t.Fatalf("parked child changed: %+v", child)
	}
	if child := byID["id:"+closedID]; child.Label != "retained-closed" || child.State != wsagent.AgentClosed {
		t.Fatalf("closed child changed: %+v", child)
	}
	if !f.host.OwnsParked(parkedID) {
		t.Fatal("listing hydrated the parked child")
	}
}
