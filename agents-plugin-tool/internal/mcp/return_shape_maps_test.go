package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type returnShapeSamples struct {
	t    *testing.T
	seen map[string]map[int]bool
}

func (s *returnShapeSamples) raw(name, raw string, expected ...int) any {
	s.t.Helper()
	value := assertReturnShapeJSON(s.t, name, raw)
	return s.record(name, value, expected...)
}

// text checks a legacy prose result directly. config.tune's scalar and
// structured-key writers preserve unquoted text even with format=json.
func (s *returnShapeSamples) text(name, text string, expected ...int) {
	s.t.Helper()
	s.record(name, text, expected...)
}
func (s *returnShapeSamples) record(name string, value any, expected ...int) any {
	s.t.Helper()
	c := returnShapeFor(s.t, name)
	if err := c.check(c.root, value, "$"); err != nil {
		s.t.Fatalf("%s: %v", name, err)
	}
	branches := []*returnShapeNode{c.root}
	if c.root.kind == "union" {
		branches = c.root.branches
	}
	for _, index := range expected {
		if index < 0 || index >= len(branches) {
			s.t.Fatalf("%s: invalid expected branch %d", name, index)
		}
		if err := c.check(branches[index], value, "$"); err != nil {
			s.t.Fatalf("%s: intended branch %d: %v", name, index, err)
		}
	}
	if s.seen[name] == nil {
		s.seen[name] = map[int]bool{}
	}
	if c.root.kind == "union" {
		if len(expected) == 0 {
			s.t.Fatalf("%s: polymorphic sample must name its intended root branch", name)
		}
		for _, index := range expected {
			s.seen[name][index] = true
		}
	} else {
		s.seen[name][0] = true
	}
	return value
}
func (s *returnShapeSamples) response(name string, r response, expected ...int) any {
	s.t.Helper()
	if responseIsError(r) {
		s.t.Fatalf("%s handler failed: %+v", name, r)
	}
	blocks := studioBlocks(s.t, r)
	for _, b := range blocks {
		if b.Type == "text" {
			return s.raw(name, b.Text, expected...)
		}
	}
	s.t.Fatalf("%s handler emitted no text block", name)
	return nil
}
func (s *returnShapeSamples) value(name string, v any, expected ...int) {
	s.t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		s.t.Fatal(err)
	}
	s.raw(name, string(raw), expected...)
}
func (s *returnShapeSamples) finish() {
	s.t.Helper()
	names := []string{
		"fs.read", "fs.grep", "fs.list", "fs.glob", "fs.edit", "fs.write", whiteboardReadReferencedTool,
		"runtime.read", "session.children", "git.resolve_impl_branch", "studio.view_attachment",
		"mailbox.lookup_peers", "mailbox.recipients", "session.request_hire",
		"memo.add", "memo.edit", "memo.delete", "daemon.tabs",
		"ext.chat.propose_message", "ext.chat.propose_reaction", "ext.chat.list_linked_mail_drafts", "ext.chat.get_linked_mail_draft", "ext.chat.propose_mail_draft_edit", "agent.collection_release", "wiki.update",
		"config.get", "config.tune", "note.query", "tracker.query", "wiki.query", "mailbox.send",
		"tickets.query", "tickets.index_init", "tickets.acquire", "tickets.release", "agent.list",
	}
	for _, name := range names {
		c := returnShapeFor(s.t, name)
		count := 1
		if c.root.kind == "union" {
			count = len(c.root.branches)
		}
		for i := 0; i < count; i++ {
			if !s.seen[name][i] {
				s.t.Errorf("%s: root union branch %d has no real handler/result-builder sample", name, i)
			}
		}
	}
	if len(s.seen) != 36 {
		s.t.Errorf("explicit contract tool coverage=%d, want 36", len(s.seen))
	}
}
func TestReturnShapeExplicitContracts(t *testing.T) {
	samples := &returnShapeSamples{t: t, seen: map[string]map[int]bool{}}
	groups := []struct {
		name string
		run  func(*testing.T, *returnShapeSamples)
	}{
		{"base", returnShapeBaseHandlers},
		{"files", returnShapeFileHandlers},
		{"config_notes", returnShapeConfigNoteHandlers},
		{"mailbox", returnShapeMailboxHandlers},
		{"memo_hiring", returnShapeMemoHireHandlers},
		{"studio_chat", returnShapeStudioChatHandlers},
		{"wiki_tracker", returnShapeWikiTrackerHandlers},
		{"tickets", returnShapeTicketHandlers},
	}
	for _, g := range groups {
		t.Run(g.name, func(t *testing.T) { samples.t = t; g.run(t, samples) })
	}
	samples.t = t
	if !t.Failed() {
		samples.finish()
	}
}
func returnShapeBaseHandlers(t *testing.T, samples *returnShapeSamples) {
	s, _, key := manifestServer(t)
	args := map[string]any{"session_key": key, "format": "json"}
	info, err := runtimeInfo("test", "commit")
	if err != nil {
		t.Fatal(err)
	}
	samples.value("runtime.read", info)
	// Mutation of an actual production map builder, rather than a hand-written
	// matching fixture: adding a key must fail against the generated declaration.
	raw, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var mutated map[string]any
	if err = json.Unmarshal(raw, &mutated); err != nil {
		t.Fatal(err)
	}
	mutated["test_only_extra"] = true
	contract := returnShapeFor(t, "runtime.read")
	if err = contract.check(contract.root, mutated, "$"); err == nil {
		t.Fatal("runtime.read accepted test-only extra emitted key")
	}
	if _, err = s.sessions.mint(s.root, roleDelegate, key); err != nil {
		t.Fatal(err)
	}
	samples.response("session.children", s.handleSessionChildren(json.RawMessage("1"), args))
	samples.response("git.resolve_impl_branch", s.handleResolveImplBranch(json.RawMessage("1"), map[string]any{
		"session_key": key, "format": "json", "ticket_stem": "260101-feat-example", "base": "develop",
	}))
	s.daemonControl = &fakeDaemonControlHost{tabsResp: []wsdashboard.DaemonTabInfo{populatedReturnShapeValue(wsdashboard.DaemonTabInfo{}).(wsdashboard.DaemonTabInfo)}}
	samples.response("daemon.tabs", s.handleDaemonTabs(json.RawMessage("1")))
	s.daemonControl = &fakeDaemonControlHost{}
	samples.response("daemon.tabs", s.handleDaemonTabs(json.RawMessage("1")))
	samples.response("agent.collection_release", agentReleaseResponse(json.RawMessage("1"), "collection", nil))
	child := populatedReturnShapeValue(wsagent.AgentChild{}).(wsagent.AgentChild)
	child.Activity = nil
	children := []wsagent.AgentChild{child}
	samples.response("agent.list", agentListResponse(json.RawMessage("1"), children, map[string]any{"format": "json"}), 0)
	samples.response("agent.list", agentListResponse(json.RawMessage("1"), children, map[string]any{"format": "json", "full": false}), 1)
}
func returnShapeConfigNoteHandlers(t *testing.T, samples *returnShapeSamples) {
	s, root, key := manifestServer(t)
	args := func(values map[string]any) map[string]any {
		values["session_key"] = key
		values["format"] = "json"
		return values
	}
	for _, name := range []string{"acme.limit", "acme.animate", "acme.label", "custom.absent"} {
		samples.response("config.get", s.handleConfigGet(json.RawMessage("1"), args(map[string]any{"key": name})), 0)
	}
	mustWrite(t, root, ".ws-workflow/config.json", "{\"structured_overrides\":{\"agent.profile.broken\":{\"backend\":\"gpt\"}}}")
	bulk := samples.response("config.get", s.handleConfigGet(json.RawMessage("1"), args(map[string]any{"keys": []any{"acme.limit", "agent.profile.broken"}})), 1).(map[string]any)
	rows := bulk["results"].([]any)
	if rows[0].(map[string]any)["ok"] != true || rows[1].(map[string]any)["ok"] != false {
		t.Fatalf("bulk must exercise both success/error branches: %v", bulk)
	}
	// Scalar tuning retains its prose result even with format=json.
	scalar := s.handleConfigTune(json.RawMessage("1"), args(map[string]any{"key": "acme.limit", "value": "4", "scope": "session"}))
	if responseIsError(scalar) {
		t.Fatalf("scalar tune: %+v", scalar)
	}
	samples.text("config.tune", studioBlocks(t, scalar)[0].Text, 0)
	mustWrite(t, root, ".ws-workflow/config.json", "{}")
	samples.response("config.tune", s.handleConfigTune(json.RawMessage("1"), args(map[string]any{
		"key": "agents.tier", "value": map[string]any{"tier": "small", "model": "sample-model"}, "harness": "codex", "scope": "project",
	})), 1)
	write := s.handleNoteWrite(json.RawMessage("1"), args(map[string]any{
		"layer": "worktree", "reason": "contract sample", "notes": []any{map[string]any{"key": "shape.fixture", "value": "sample", "priority": float64(1)}},
	}), nil)
	if responseIsError(write) {
		t.Fatalf("note fixture: %+v", write)
	}
	for branch, layer := range []any{"worktree", []any{"worktree", "machine"}} {
		samples.response("note.query", s.handleNoteSearch(json.RawMessage("1"), args(map[string]any{"layer": layer, "glob": "shape.*"}), nil), branch)
	}
}
func returnShapeMailboxHandlers(t *testing.T, samples *returnShapeSamples) {
	f := newFanOutFixture(t)
	samples.raw("mailbox.lookup_peers", callToolWithKey(t, f.sender, 1, f.workerKey, "mailbox.lookup_peers", map[string]any{"scope": "worktree", "format": "json"}))
	samples.raw("mailbox.send", callToolWithKey(t, f.sender, 2, f.workerKey, "mailbox.send", map[string]any{"to": "alice@worktree", "content": "single", "format": "json"}), 0)
	samples.raw("mailbox.send", callToolWithKey(t, f.sender, 3, f.workerKey, "mailbox.send", map[string]any{
		"to": []any{"alice@worktree", f.daveAddr}, "cc": []any{"bob@worktree"}, "bcc": []any{"carol@worktree"}, "content": "group", "format": "json",
	}), 1)
	envelopes := recvEnvelopes(t, f.alice, 4, f.aliceKey)
	if len(envelopes) != 2 {
		t.Fatalf("alice envelopes=%d, want single+group", len(envelopes))
	}
	_, gid := fanOutMarker(t, envelopes[1].Content, false, 3)
	samples.raw("mailbox.recipients", callToolWithKey(t, f.sender, 5, f.workerKey, "mailbox.recipients", map[string]any{"id": gid, "format": "json"}))
}

type returnShapeHireHost struct{ refusingHireHost }

func (returnShapeHireHost) RequestHire(string, wsdashboard.HireRequest) (wsdashboard.HireProposal, error) {
	return wsdashboard.HireProposal{ID: "request", Status: "pending"}, nil
}
func returnShapeMemoHireHandlers(t *testing.T, samples *returnShapeSamples) {
	s, _, key := manifestServer(t)
	s.live.host = returnShapeHireHost{}
	samples.response("session.request_hire", s.handleSessionHire(json.RawMessage("1"), "session.request_hire", map[string]any{
		"session_key": key, "format": "json", "reason": "parallel task", "recovery_context": "sample",
	}))
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: filepath.Join(t.TempDir(), "dashboard"), Port: 0, LAN: false})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Close)
	s.companion = daemon
	caller := sessionEntry{companionRole: CompanionRoleWork}
	call := func(name string, args map[string]any) any {
		args["format"] = "json"
		return samples.response(name, s.handleMemoTool(context.Background(), json.RawMessage("1"), name, args, caller, true))
	}
	value := call("memo.add", map[string]any{"text": "sample"}).(map[string]any)
	id := value["memo"].(map[string]any)["id"].(string)
	call("memo.edit", map[string]any{"id": id, "text": "updated"})
	call("memo.delete", map[string]any{"id": id})
}
func returnShapeStudioChatHandlers(t *testing.T, samples *returnShapeSamples) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	base := NewServer(root, "test")
	t.Cleanup(base.Close)
	key := mintCompanionTestKey(t, base, root, CompanionRoleRigStudio)
	server := hostedStudioServer(t, root, key, wsagent.BackendClaude, &fakeStudioHost{})
	inbox, err := server.sessionInboxDir(key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(inbox, "attachments", "shot.png")
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, studioTestPNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	samples.response("studio.view_attachment", server.callStudio(context.Background(), json.RawMessage("1"), studioViewAttachmentTool, map[string]any{"path": "shot.png"}))
	f := newExtChatProposalFixture(t)
	f.prefs(t, true, true)
	for _, name := range []string{extChatMessageTool, extChatReactionTool} {
		args := extChatProposalArgs(name)
		txt, bad := invokeCompanionTestTool(t, f.server, name, args)
		if bad {
			t.Fatalf("%s: %s", name, txt)
		}
		samples.raw(name, txt)
	}
	mf := newExtChatMailFixture(t)
	mailReceipt := mf.proposeMail(t, map[string]any{
		"mail_meta": map[string]any{"subject": "Sample subject", "to": []any{"reader@example.invalid"}},
	})
	listTxt, bad := invokeCompanionTestTool(t, mf.server, extChatMailListTool, map[string]any{})
	if bad {
		t.Fatalf("%s: %s", extChatMailListTool, listTxt)
	}
	samples.raw(extChatMailListTool, listTxt)
	getTxt, bad := invokeCompanionTestTool(t, mf.server, extChatMailGetTool, map[string]any{"draft_id": mailReceipt.DraftID})
	if bad {
		t.Fatalf("%s: %s", extChatMailGetTool, getTxt)
	}
	samples.raw(extChatMailGetTool, getTxt)
	var sampleView struct {
		Revision int64 `json:"revision"`
	}
	if err := json.Unmarshal([]byte(getTxt), &sampleView); err != nil {
		t.Fatal(err)
	}
	editTxt, bad := invokeCompanionTestTool(t, mf.server, extChatMailEditTool, map[string]any{
		"draft_id": mailReceipt.DraftID, "expected_revision": sampleView.Revision, "body": "Sample edit",
	})
	if bad {
		t.Fatalf("%s: %s", extChatMailEditTool, editTxt)
	}
	samples.raw(extChatMailEditTool, editTxt)
}

func returnShapeFileHandlers(t *testing.T, samples *returnShapeSamples) {
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "sample.txt", "before\nneedle\nafter\n")
	mustWrite(t, fx.root, "sample.png", string(studioTestPNG(t)))
	for branch, path := range []string{"sample.txt", "sample.png"} {
		samples.response("fs.read", fsImageCall(t, fx, map[string]any{
			"path": path, "format": "json", "max_bytes": 3,
		}), branch)
	}
	for _, tc := range []struct {
		name     string
		args     map[string]any
		expected []int
	}{
		{"fs.list", map[string]any{"path": "."}, nil},
		{"fs.glob", map[string]any{"pattern": "*.txt"}, nil},
		// fs.grep root is TextGrep | SymbolGrep: branch 0 is text, 1 is kind search.
		{"fs.grep", map[string]any{"path": "sample.txt", "pattern": "needle", "context_lines": 1}, []int{0}},
		{"fs.grep", map[string]any{"path": "sample.txt", "pattern": "needle", "mode": "count"}, []int{0}},
		{"fs.grep", map[string]any{"path": "sample.txt", "pattern": "needle", "kind": "fn"}, []int{1}},
	} {
		tc.args["format"] = "json"
		raw, failed := fx.call(tc.name, tc.args)
		if failed {
			t.Fatal(raw)
		}
		samples.raw(tc.name, raw, tc.expected...)
	}

	s, _, binding := doFileServer(t)
	binding.Approve = func(context.Context, FileWriteCall) error { return nil }
	binding.Record = func(context.Context, FileWriteCall) error { return nil }
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"fs.write", map[string]any{"path": "new.txt", "content": "new"}},
		{"fs.edit", map[string]any{"path": "seed", "edits": []any{map[string]any{"oldText": "old", "newText": "new"}}}},
	} {
		tc.args["format"] = "json"
		raw, failed := rawCorrelatedToolCall(t, s, tc.name, tc.name, tc.args)
		if failed {
			t.Fatal(raw)
		}
		samples.raw(tc.name, raw)
	}

	f := newWhiteboardFixture(t)
	key := mintBoardExplorer(t, f)
	mustWrite(t, f.root, "sample.txt", "sample text")
	mustWrite(t, f.root, "sample.png", string(studioTestPNG(t)))
	seedReferencedState(t, f, &wswhiteboard.State{Topics: []wswhiteboard.TopicDoc{{Body: "sample.txt sample.png"}}})
	for branch, path := range []string{"sample.txt", "sample.png"} {
		samples.response(whiteboardReadReferencedTool, referencedCall(t, f, key, map[string]any{
			"path": path, "format": "json", "max_bytes": 3,
		}), branch)
	}
}
