package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsrationale"
)

// These cases go through successful production handlers (or tool-specific
// result builders), so changing a handler's root/wrapper cannot be hidden by
// independently selecting the old Go fixture type.
func TestReturnShapeBoundHandlers(t *testing.T) {
	samples := &returnShapeSamples{t: t, seen: map[string]map[int]bool{}}
	groups := []struct {
		name string
		run  func(*testing.T, *returnShapeSamples)
	}{
		{"state", returnShapeBoundStateHandlers},
		{"mailbox", returnShapeBoundMailboxHandlers},
		{"roster", returnShapeBoundRosterHandler},
		{"studio", returnShapeBoundStudioHandlers},
		{"companion", returnShapeBoundCompanionHandlers},
		{"daemon", returnShapeBoundDaemonHandlers},
		{"curl", returnShapeBoundCurlHandlers},
		{"conversation", returnShapeBoundConversationHandlers},
		{"agent", returnShapeBoundAgentHandlers},
		{"git_worktree", returnShapeGitWorktreeHandlers},
	}
	for _, group := range groups {
		t.Run(group.name, func(t *testing.T) { samples.t = t; group.run(t, samples) })
	}
	fixtures := returnShapeStructFixtures()
	if len(fixtures) != 68 || len(samples.seen) != 68 {
		t.Errorf("bound handler census: fixtures=%d handlers=%d, want 68 each", len(fixtures), len(samples.seen))
	}
	for name := range fixtures {
		c := returnShapeFor(t, name)
		branches := 1
		if c.root.kind == "union" {
			branches = len(c.root.branches)
		}
		for i := 0; i < branches; i++ {
			if !samples.seen[name][i] {
				t.Errorf("%s: missing actual handler/result-builder root branch %d", name, i)
			}
		}
	}
	for name := range samples.seen {
		if _, ok := fixtures[name]; !ok {
			t.Errorf("unexpected bound handler %s", name)
		}
	}
}

func returnShapeBoundStateHandlers(t *testing.T, samples *returnShapeSamples) {
	s, root, key := manifestServer(t)
	id := json.RawMessage("1")
	args := func(extra map[string]any) map[string]any {
		extra["session_key"] = key
		extra["format"] = "json"
		return extra
	}
	add := s.handleTodoAdd(id, args(map[string]any{"key": "contract", "title": "Check handler result", "instruction": "Serialize the actual handler output."}))
	if responseIsError(add) {
		t.Fatalf("todo fixture: %+v", add)
	}
	samples.response("todo.read", s.handleTodoRead(id, args(map[string]any{"key": "contract"})))
	samples.response("config.list", s.handleConfigList(id, args(map[string]any{})))
	samples.response("config.resolve_agent", s.handleConfigResolveAgent(id, args(map[string]any{"tier": "small", "harness": "codex"})))
	samples.response("note.write", s.handleNoteWrite(id, args(map[string]any{
		"layer": "worktree", "reason": "serialized handler contract",
		"notes": []any{map[string]any{"key": "contract.bound", "value": "sample", "priority": float64(1)}},
	}), nil))
	path := "ai-docs/tickets/todo/261206-feat-contract-fixture.md"
	mustWrite(t, root, path, "---\ntitle: Contract fixture\n---\n\nBody.\n")
	samples.response("tickets.verify", s.handleTicketsVerify(id, args(map[string]any{"paths": []any{path}}), nil))
	mustWrite(t, root, "seed.txt", "seed\n")
	runGit(t, root, "add", "seed.txt")
	runGit(t, root, "commit", "-m", "test: initial")
	samples.response("review.marker", s.handleReviewMarker(id, args(map[string]any{"bootstrap": true}), nil))
	previousWrites := s.fileWrites
	s.fileWrites = &FileWriteSession{Root: root, Cwd: root, Authority: wsfs.AuthorityReadOnly, CurrentAuthority: func() wsfs.Authority { return wsfs.AuthorityReadOnly }}
	samples.response("review.receipt", s.handleReviewReceipt(context.Background(), id, args(map[string]any{"ticket_stem": "261206-feat-contract-fixture", "verdict": "clean"}), nil, ""))
	s.fileWrites = previousWrites

	runner := &compactAgendaTestRunner{result: wsagent.CompactResult{Status: "queued", Reason: "idle boundary"}}
	s.agents = runner
	samples.response("compact", s.handleCompact(context.Background(), id, args(map[string]any{})))
	if runner.calls != 1 {
		t.Fatalf("compact runner calls=%d", runner.calls)
	}

	// JSON is rationale.query's production result builder, including its
	// pointer derivation and nil-to-empty collection normalization.
	samples.value("rationale.query", wsrationale.JSON(wsrationale.Result{
		ScannedCommits: 1, Omitted: []string{"older history"},
		Threads: []wsrationale.Thread{{Stem: "261206-feat-contract-fixture", Status: "todo", Title: "Contract fixture",
			Records: []wsrationale.Record{{Kind: "commit", Hash: "abc123", Date: "2026-12-06", Subject: "fixture", Text: "actual rationale builder", Paths: []string{"seed.txt"}, Stems: []string{"261206-feat-contract-fixture"}, Score: 1}}}},
		Site: &wsrationale.SiteSummary{Introduced: &wsrationale.ChainPoint{Hash: "abc123", Date: "2026-12-06"}, LastChanged: &wsrationale.ChainPoint{Hash: "abc123", Date: "2026-12-06"}, Changes: 1},
	}))
}

func returnShapeBoundMailboxHandlers(t *testing.T, samples *returnShapeSamples) {
	f := newFanOutFixture(t)
	recv := func(id int) any {
		return samples.raw("mailbox.recv", callToolWithKey(t, f.alice, id, f.aliceKey, "mailbox.recv", map[string]any{"format": "json"}))
	}
	if got, ok := recv(1).([]any); !ok || len(got) != 0 {
		t.Fatalf("empty mailbox.recv = %#v, want empty array", got)
	}
	callToolWithKey(t, f.sender, 2, f.workerKey, "mailbox.send", map[string]any{"to": "alice@worktree", "content": "actual bound handler\nbody", "format": "json"})
	rows := recv(3).([]any)
	if len(rows) != 1 {
		t.Fatalf("recv envelopes=%d", len(rows))
	}
	history := samples.raw("mailbox.history", callToolWithKey(t, f.alice, 4, f.aliceKey, "mailbox.history", map[string]any{"format": "json", "body": true})).([]any)
	if len(history) == 0 {
		t.Fatal("history fixture is empty")
	}
	historyID := history[0].(map[string]any)["id"].(string)
	samples.raw("mailbox.read", callToolWithKey(t, f.alice, 5, f.aliceKey, "mailbox.read", map[string]any{"id": historyID, "format": "json"}))
	// Exercise the direct daemon seam with a real nonempty peer array.
	live := newLiveFixture(t, true)
	live.server.live.host = &workspacePeersTestHost{rows: []wsdashboard.SessionPeer{{
		Mailbox: "id:peer", Label: "Peer", Worktree: live.root, Branch: "develop", Harness: "codex", Status: "idle", Role: "sibling",
	}}}
	samples.raw("mailbox.workspace_peers", callToolWithKey(t, live.server, 6, live.keyA, "mailbox.workspace_peers", map[string]any{"format": "json"}))
}

func returnShapeBoundRosterHandler(t *testing.T, samples *returnShapeSamples) {
	f := newLiveFixture(t, true)
	model := "sample-model"
	activity := int64(1733440000000)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/session-hire/roster" || r.Header.Get("Authorization") != "Bearer shape-token" {
			http.Error(w, "unexpected request", 400)
			return
		}
		_ = json.NewEncoder(w).Encode([]wsdashboard.SessionRosterRow{{Mailbox: "id:nested", Harness: "codex", Model: &model, Label: "Nested", State: "idle", RunningSubagents: 1, LastActivity: &activity}})
	}))
	t.Cleanup(endpoint.Close)
	port, err := strconv.Atoi(strings.TrimPrefix(endpoint.URL, "http://127.0.0.1:"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(wsdashboard.Endpoint{SchemaVersion: 1, Port: port, PID: 123, Token: "shape-token"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(f.stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.stateDir, "endpoint.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	samples.response("session.roster", f.server.handleSessionHire(json.RawMessage("1"), "session.roster", map[string]any{"session_key": f.keyA, "format": "json"}))
}
