package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func mintBoardExplorer(t *testing.T, f *whiteboardFixture) string {
	t.Helper()
	// The child's root deliberately differs: every scoped read uses the lead root.
	key, err := f.s.sessions.mint(t.TempDir(), roleLeaf, f.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.sessions.writeBoardExplorerMarker(key, f.key); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestWhiteboardExplorerAdmissionAndCatalog(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	seedLeadBoard(t, f.s, f.key, subleadSeed)
	explorer := mintBoardExplorer(t, f)
	plain, err := f.s.sessions.mint(f.root, roleLeaf, f.key)
	if err != nil {
		t.Fatal(err)
	}
	mismatch, err := f.s.sessions.mint(f.root, roleLeaf, f.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.sessions.writeBoardExplorerMarker(mismatch, plain); err != nil {
		t.Fatal(err)
	}
	sub := mintSublead(t, f.s, f.root, f.key, "test")
	// A marker on a lead-scoped sub-lead must not grant explorer authority.
	if err := f.s.sessions.writeBoardExplorerMarker(sub, f.key); err != nil {
		t.Fatal(err)
	}
	var explorerKey codeCatalogKey
	for _, key := range []string{explorer, plain, mismatch, sub, f.key} {
		entry, _ := f.s.lookupSession(key)
		f.s.prepareCodeModeAuthority(key, entry)
		ck, _ := f.s.codeModeCapabilityKeys(key, entry, true)
		if key == explorer {
			explorerKey = ck
		}
		names := discoveryToolNames(f.s.codeModeDiscoveryTools(key, entry, true))
		direct := discoveryToolNames(f.s.callDiscoveryTools(key, entry, true))
		want := key == explorer
		if names[whiteboardReadReferencedTool] != want || direct[whiteboardReadReferencedTool] != want || ck.BoardExplorer != want {
			t.Fatalf("key %s: explorer=%v catalogs=%v/%v", key, ck.BoardExplorer, names, direct)
		}
		if !want && !isToolError(f.call(t, whiteboardReadReferencedTool, map[string]any{"session_key": key, "path": "file.txt"})) {
			t.Fatal("non-explorer read admitted")
		}
		if key == plain && ck == explorerKey {
			t.Fatal("explorer shares plain child catalog key")
		}
	}
	for _, tool := range []string{"whiteboard.update", "whiteboard.load", whiteboardExploreTool, "fs.read", "exec.run", "exec.shell", "exec.locked", "exec.spawn", "exec.write", "git.log"} {
		entry, _ := f.s.lookupSession(explorer)
		if _, refusal := f.s.sessionToolAccess(tool, explorer, entry); refusal == "" {
			t.Fatalf("explorer admitted %s", tool)
		}
	}
	for _, key := range []string{plain, mismatch} {
		if !isToolError(f.call(t, "whiteboard.query", map[string]any{"session_key": key})) {
			t.Fatal("unmarked/mismatched child read board")
		}
	}
	// Hosted explorer tools remain direct under code mode and ChildSafe preflight.
	hostedSessionEnv(t, explorer)
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	t.Setenv(envAllowedTools, "whiteboard.query,whiteboard.read_referenced")
	hosted := newTestBoardOwner(t, f.root, "test")
	defer hosted.Close()
	for _, tool := range []string{"whiteboard.query", whiteboardReadReferencedTool} {
		if !hosted.toolAllowed(tool) || hosted.readOnlyChildSafeRefusal(tool) != "" || !hosted.isCodeModeTier0Tool(tool) || !hosted.isDirectTool(hosted.connectionDescriptor(), tool) {
			t.Fatalf("explorer tool not direct/child safe: %s", tool)
		}
	}
	for _, tool := range []string{"fs.read", "exec.run", "whiteboard.update"} {
		if hosted.toolAllowed(tool) {
			t.Fatalf("explicit allowlist admitted %s", tool)
		}
	}
	t.Setenv(envHostedSession, "")
	t.Setenv(envAllowedTools, "")
	// ws/do preflight is shared with dispatch, and the board rewrite must survive it.
	f.s.env = newProcEnv(append(os.Environ(), wsagent.EnvPermissionLevel+"=read-only"))
	resp := runDo(t, f.s, explorer, `return ws.whiteboard.query({entry:"e1"});`)
	if responseIsError(resp) || !strings.Contains(doResponseText(resp), "lead start") {
		t.Fatal(doResponseText(resp))
	}
}

func TestWhiteboardExplorerScratchpadDoesNotWidenSurface(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	explorer := mintBoardExplorer(t, f)
	hostedSessionEnv(t, explorer)
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	t.Setenv(envAllowedTools, "")
	s := newTestBoardOwner(t, f.root, "test")
	defer s.Close()
	s.conversation, s.execCutover = "explorerchild", wsagent.BackendCodex
	scratch := wsfs.ScratchBinding{CacheRoot: t.TempDir(), RootReplyID: "explorerparent", ReplyID: s.conversation}
	s.fileWrites = &FileWriteSession{Root: f.root, Authority: wsfs.AuthorityReadOnly, Scratch: scratch}
	if !s.scratchWritesAdmitted() || !s.fileWriteTools() {
		t.Fatal("fixture did not activate the read-only scratch carve-out")
	}
	entry, found := s.lookupSession(explorer)
	if !found {
		t.Fatal("explorer session missing")
	}
	s.prepareCodeModeAuthority(explorer, entry)
	ck, sk := s.codeModeCapabilityKeys(explorer, entry, true)
	for surface, tools := range map[string][]map[string]any{
		"tools/list": s.filteredTools(),
		"discovery":  s.codeModeDiscoveryTools(explorer, entry, true),
		"catalog":    s.codeModeVisibleTools(explorer, entry, true, ck, sk),
	} {
		names := discoveryToolNames(tools)
		for name := range names {
			canonical := s.connectionDescriptor().aliases.canonical(name)
			if strings.HasPrefix(canonical, "fs.") {
				t.Fatalf("%s admitted %s with scratch bound", surface, canonical)
			}
		}
		if !names["whiteboard.query"] || !names[whiteboardReadReferencedTool] {
			t.Fatalf("%s lost explorer tools: %v", surface, names)
		}
	}
	block, _, _ := s.codeModeCatalog(explorer, entry, true)
	if block == "" || strings.Contains(block, "namespace fs") {
		t.Fatalf("scratch widened explorer catalog: %s", block)
	}
	for _, inner := range []bool{false, true} {
		for _, tool := range []string{"fs.write", "fs.edit"} {
			path := filepath.Join(scratch.ChildDir(), strings.TrimPrefix(tool, "fs.")+".txt")
			mustWrite(t, filepath.Dir(path), filepath.Base(path), "unchanged")
			args := map[string]any{"session_key": explorer, "path": path}
			if tool == "fs.write" {
				args["content"] = "changed"
			} else {
				args["edits"] = []map[string]string{{"oldText": "unchanged", "newText": "changed"}}
			}
			var raw string
			if inner {
				encoded, _ := json.Marshal(args)
				raw = callToolOnce(t, s, 1, "do", map[string]any{"session_key": explorer, "code": "return await ws." + tool + "(" + string(encoded) + ");"})
			} else {
				raw = callToolOnce(t, s, 1, tool, args)
			}
			if !callResponseIsError(t, raw) {
				t.Fatalf("%s inner=%v admitted its own scratch path: %s", tool, inner, raw)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "unchanged" {
				t.Fatalf("%s inner=%v mutated scratch: %q, %v", tool, inner, data, err)
			}
		}
	}
}

func TestWhiteboardExplorerQueryDoesNotTouchLead(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	seedLeadBoard(t, f.s, f.key, `<wb:topic name="work"><wb:body>parent board</wb:body><wb:add class="policy"><wb:title>unseen ask</wb:title></wb:add></wb:topic>`)
	explorer := mintBoardExplorer(t, f)
	f.s.whiteboardSeen = NewWhiteboardSeen(nil)

	now := time.Now().Truncate(time.Second)
	f.s.sessions.now = func() time.Time { return now }
	old := now.Add(-2 * touchGuardWindow)
	sessionTestSetTouched(t, f.s.sessions, f.key, old)
	sessionTestSetTouched(t, f.s.sessions, explorer, old)
	beforeRow := sessionTestRow(t, f.s.sessions, f.key)

	stores := f.s.sessions.boards
	stores.mu.Lock()
	due := stores.slots[stores.boardDirForKey(f.key)].due
	stores.mu.Unlock()
	for _, args := range []map[string]any{{"topic": "work", "body": true}, {"topic": "work"}} {
		args["session_key"] = explorer
		resp := f.call(t, "whiteboard.query", args)
		if isToolError(resp) {
			t.Fatal(resp)
		}
	}
	// Causal barrier: explorer's own touch committed while lead stayed untouched.
	if got := sessionTestTouched(t, f.s.sessions, explorer); !got.Equal(now) {
		t.Fatalf("explorer last_touched_at = %v, want %v", got, now)
	}
	afterRow := sessionTestRow(t, f.s.sessions, f.key)
	if !reflect.DeepEqual(beforeRow, afterRow) {
		t.Fatalf("lead session row changed: %+v => %+v", beforeRow, afterRow)
	}
	stores.mu.Lock()
	afterDue := stores.slots[stores.boardDirForKey(f.key)].due
	stores.mu.Unlock()
	if !afterDue.Equal(due) {
		t.Fatalf("idle lease changed: %v => %v", due, afterDue)
	}
	if len(f.s.whiteboardSeen.sessions) != 0 {
		t.Fatal("explorer observed seen markers")
	}
	assertNoLegacySessionDirs(t, f.s.sessions)
}

func TestWhiteboardExplorerMarkerPersistenceAndFailures(t *testing.T) {
	t.Run("sql_persistence_and_fail_closed", func(t *testing.T) {
		f := newWhiteboardFixture(t)
		defer f.s.Close()
		key, err := f.s.sessions.mint(f.root, roleLeaf, f.key)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := f.s.sessions.boardExplorerBoardKey(key); ok {
			t.Fatal("unmarked key authorized")
		}
		if err := f.s.sessions.writeBoardExplorerMarker(key, f.key); err != nil {
			t.Fatal(err)
		}
		if got, ok := f.s.sessions.boardExplorerBoardKey(key); !ok || got != f.key {
			t.Fatalf("boardExplorerBoardKey = (%q, %v), want (%q, true)", got, ok, f.key)
		}
		if row := sessionTestRow(t, f.s.sessions, key); !row.boardExplorer.Valid || !strings.Contains(row.boardExplorer.String, f.key) {
			t.Fatalf("persisted board_explorer column = %+v", row.boardExplorer)
		}

		for _, raw := range []any{nil, []byte(`{bad-json`), []byte(`{"board_key":"  "}`)} {
			sessionTestExec(t, f.s.sessions, key, `UPDATE sessions SET board_explorer = ? WHERE key = ?`, raw, key)
			if _, ok := f.s.sessions.boardExplorerBoardKey(key); ok {
				t.Fatalf("malformed/blank board_explorer %v authorized key", raw)
			}
		}
		repairedPayload, err := json.Marshal(boardExplorerMarker{BoardKey: f.key})
		if err != nil {
			t.Fatal(err)
		}
		sessionTestExec(t, f.s.sessions, key, `UPDATE sessions SET board_explorer = ? WHERE key = ?`, repairedPayload, key)
		if got, ok := f.s.sessions.boardExplorerBoardKey(key); !ok || got != f.key {
			t.Fatalf("retry after direct SQL repair = (%q, %v), want (%q, true)", got, ok, f.key)
		}
		sessionTestExec(t, f.s.sessions, key, `UPDATE sessions SET board_explorer = NULL WHERE key = ?`, key)
		if err := f.s.sessions.writeBoardExplorerMarker(key, f.key); err != nil {
			t.Fatal(err)
		}
		if got, ok := f.s.sessions.boardExplorerBoardKey(key); !ok || got != f.key {
			t.Fatalf("repaired boardExplorerBoardKey = (%q, %v), want (%q, true)", got, ok, f.key)
		}

		if _, ok := f.s.sessions.boardExplorerBoardKey("../bad"); ok {
			t.Fatal("path-unsafe key authorized")
		}
		if _, ok := f.s.sessions.boardExplorerBoardKey("missing-explorer-00"); ok {
			t.Fatal("missing key authorized")
		}
		if err := f.s.sessions.writeBoardExplorerMarker("missing-explorer-00", f.key); !errors.Is(err, errSessionNotFound) {
			t.Fatalf("writeBoardExplorerMarker(missing) = %v, want errSessionNotFound", err)
		}

		cacheRoot := wstestutil.CanonicalTempDir(t)
		caches := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, caches.Close)
		if err := caches.BindSessions(cacheRoot); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}
		sShared := &sessionStore{records: caches}
		if err := caches.Close(); err != nil {
			t.Fatal(err)
		}
		if _, ok := sShared.boardExplorerBoardKey(key); ok {
			t.Fatal("closed registry authorized key")
		}
		if err := sShared.writeBoardExplorerMarker(key, f.key); !errors.Is(err, errSessionDBClosed) {
			t.Fatalf("closed writeBoardExplorerMarker = %v, want errSessionDBClosed", err)
		}
		assertNoLegacySessionDirs(t, f.s.sessions)
	})

	t.Run("legacy_read_through", func(t *testing.T) {
		// Genuine legacy import fixture seeded on disk before opening sessions.db.
		_, d := newSessionDBTestDirs(t)
		t.Setenv("WS_CACHE_HOME", d.cacheRoot())
		legacyKey := "legacy-explorer-00"
		writeSplitFixtureFile(t, d, legacyKey, partKey.fileName(), []byte(`{"schema_version":2,"root":"/w","scope":"leaf","parent":"legacy-lead-00"}`), time.Now())
		markerBody := `{"board_key":"legacy-lead-00"}`
		markerPath := writeSplitFixtureFile(t, d, legacyKey, boardExplorerMarkerName, []byte(markerBody), time.Now())

		s := newSessionStore()
		if got, ok := s.boardExplorerBoardKey(legacyKey); !ok || got != "legacy-lead-00" {
			t.Fatalf("legacy read-through = (%q, %v), want (legacy-lead-00, true)", got, ok)
		}
		if row := sessionTestRow(t, s, legacyKey); !row.boardExplorer.Valid || row.boardExplorer.String != markerBody {
			t.Fatalf("imported board_explorer column = %+v", row.boardExplorer)
		}
		if raw, err := os.ReadFile(markerPath); err != nil || string(raw) != markerBody {
			t.Fatalf("legacy board-explorer.json modified or removed: (%q, %v)", raw, err)
		}
	})
}

func TestWhiteboardExplorerRawToolsList(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	explorer := mintBoardExplorer(t, f)
	plain, err := f.s.sessions.mint(f.root, roleLeaf, f.key)
	if err != nil {
		t.Fatal(err)
	}
	sub := mintSublead(t, f.s, f.root, f.key, "test")
	for _, tc := range []struct {
		name, key string
		explorer  bool
	}{{"lead", f.key, false}, {"sublead", sub, false}, {"plain", plain, false}, {"explorer", explorer, true}} {
		t.Run(tc.name, func(t *testing.T) {
			hostedSessionEnv(t, tc.key)
			hosted := newTestBoardOwner(t, f.root, "test")
			defer hosted.Close()
			// No explicit allowlist: the marker gate alone must hide scoped reads
			// from other sessions, and keep explorer discovery confined.
			t.Setenv(envAllowedTools, "")
			for _, tool := range hosted.filteredTools() {
				name := hosted.connectionDescriptor().aliases.canonical(tool["name"].(string))
				if name == whiteboardReadReferencedTool && !tc.explorer {
					t.Fatal("raw tools/list leaked scoped reader")
				}
				if tc.explorer && !isBoardExplorerTool(name) && name != "do" && name != "doc" && name != "call" {
					t.Fatalf("raw explorer list widened: %s", name)
				}
			}
			response := hosted.handle(context.Background(), request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/list"})
			if responseIsError(response) {
				t.Fatal(doResponseText(response))
			}
			tools, ok := response.Result.(map[string]any)["tools"].([]map[string]any)
			if !ok {
				t.Fatal("tools/list shape")
			}
			listed := map[string]bool{}
			for _, tool := range tools {
				listed[hosted.connectionDescriptor().aliases.canonical(tool["name"].(string))] = true
			}
			if listed[whiteboardReadReferencedTool] != tc.explorer {
				t.Fatalf("read_referenced visibility: %v", listed)
			}
			if tc.explorer && !listed["whiteboard.query"] {
				t.Fatal("explorer query not direct")
			}
		})
	}
}

func TestWhiteboardExplorerDirectDBVisibilityAndReclaim(t *testing.T) {
	for _, shared := range []bool{false, true} {
		mode := "unshared"
		if shared {
			mode = "shared"
		}
		t.Run(mode, func(t *testing.T) {
			cacheRoot := wstestutil.CanonicalTempDir(t)
			t.Setenv("WS_CACHE_HOME", cacheRoot)

			var caches *SessionRecordCaches
			if shared {
				caches = NewSessionRecordCaches()
				wstestutil.CloseBeforeTempDir(t, caches.Close)
				if err := caches.BindSessions(cacheRoot); err != nil {
					t.Fatalf("BindSessions: %v", err)
				}
			}
			s := &sessionStore{records: caches}
			peer := &sessionStore{records: caches}
			d, err := s.dirs()
			if err != nil {
				t.Fatal(err)
			}

			lead := "explorer-lead-00"
			if claimed, err := s.claimKey(d, lead, []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`)); err != nil || !claimed {
				t.Fatalf("claim lead = (%v, %v)", claimed, err)
			}
			key := "reclaimed-explorer-00"
			childPayload := []byte(`{"schema_version":2,"root":"/w","scope":"leaf","parent":"explorer-lead-00"}`)
			if claimed, err := s.claimKey(d, key, childPayload); err != nil || !claimed {
				t.Fatalf("claim child = (%v, %v)", claimed, err)
			}
			if err := s.writeBoardExplorerMarker(key, lead); err != nil {
				t.Fatal(err)
			}

			beforeIO := wsstate.FileIOCounters()
			if got, ok := peer.boardExplorerBoardKey(key); !ok || got != lead {
				t.Fatalf("peer boardExplorerBoardKey = (%q, %v), want (%q, true)", got, ok, lead)
			}
			if shared {
				if delta := recordIODelta(beforeIO, ""); delta != 0 {
					t.Fatalf("shared boardExplorerBoardKey touched filesystem: I/O=%d", delta)
				}
			}

			// Clearing the SQL column is immediately visible to peers without stale cache hits.
			sessionTestExec(t, s, key, `UPDATE sessions SET board_explorer = NULL WHERE key = ?`, key)
			if got, ok := s.boardExplorerBoardKey(key); ok || got != "" {
				t.Fatalf("owner cleared boardExplorerBoardKey = (%q, %v), want empty/false", got, ok)
			}
			if got, ok := peer.boardExplorerBoardKey(key); ok || got != "" {
				t.Fatalf("cleared boardExplorerBoardKey = (%q, %v), want empty/false", got, ok)
			}

			// Reclaiming a deleted key must not inherit the prior key's marker.
			if err := s.writeBoardExplorerMarker(key, lead); err != nil {
				t.Fatal(err)
			}
			if _, ok := s.boardExplorerBoardKey(key); !ok {
				t.Fatal("marker not visible on owner before reclaim")
			}
			if _, ok := peer.boardExplorerBoardKey(key); !ok {
				t.Fatal("marker not visible before reclaim")
			}
			sessionTestDelete(t, s, key)
			if _, ok := s.boardExplorerBoardKey(key); ok {
				t.Fatal("deleted key retained explorer authority on owner")
			}
			if _, ok := peer.boardExplorerBoardKey(key); ok {
				t.Fatal("deleted key retained explorer authority on peer")
			}
			if claimed, err := s.claimKey(d, key, childPayload); err != nil || !claimed {
				t.Fatalf("reclaim = (%v, %v)", claimed, err)
			}
			if _, ok := s.boardExplorerBoardKey(key); ok {
				t.Fatal("reclaimed key inherited explorer authority")
			}
			if _, ok := peer.boardExplorerBoardKey(key); ok {
				t.Fatal("reclaimed key inherited explorer authority on peer")
			}
			assertNoLegacySessionDirs(t, s)
		})
	}
}

func TestWhiteboardExplorerQueryPreservesHolds(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	seedLeadBoard(t, f.s, f.key, `<wb:topic name="work"><wb:add class="policy"><wb:title>deferred ask</wb:title></wb:add></wb:topic>`)
	explorer := mintBoardExplorer(t, f)
	if !f.s.sessions.boards.peekHeld(f.root, f.key, func(b *wswhiteboard.BoardDB) {
		if _, err := b.SetHold(1, true); err != nil {
			t.Error(err)
		}
	}) {
		t.Fatal("board not loaded")
	}
	query := func(args map[string]any) string {
		var res response
		if err := json.Unmarshal([]byte(f.call(t, "whiteboard.query", args)), &res); err != nil {
			t.Fatal(err)
		}
		return doResponseText(res)
	}
	args := map[string]any{"session_key": explorer, "id": 1}
	got := query(args)
	args["session_key"] = f.key
	want := query(args)
	if got != want || !strings.Contains(got, "[held]") {
		t.Fatalf("explorer %q, lead %q", got, want)
	}
}

func TestWorkerNarrowAllowlistCodeMode(t *testing.T) {
	for _, mode := range []string{"on", "off"} {
		for _, profile := range []string{"explorer", "support", "ordinary"} {
			t.Run(mode+"/"+profile, func(t *testing.T) {
				f := newWhiteboardFixture(t)
				defer f.s.Close()
				key := mintBoardExplorer(t, f)
				allowed := wsagent.BoardExplorerWSTools
				if profile != "explorer" {
					var err error
					key, err = f.s.sessions.mint(f.root, roleLeaf, f.key)
					if err != nil {
						t.Fatal(err)
					}
					allowed = wsagent.SupportWSTools
					if profile == "ordinary" {
						allowed = []string{"do", "doc", "git.status"}
					}
				}
				resolver := f.s.sessionResolver("", builtinConfigDefaults())
				if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
				t.Setenv(envHostedSession, "")
				t.Setenv(wsagent.EnvAgentSessionKey, key)
				t.Setenv(envAllowedTools, strings.Join(allowed, ","))
				s := newTestBoardOwner(t, f.root, "test")
				defer s.Close()
				resp := s.handle(context.Background(), request{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/list"})
				if resp.Error != nil {
					t.Fatal(resp.Error)
				}
				got := discoveryToolNames(resp.Result.(map[string]any)["tools"].([]map[string]any))
				want := map[string]bool{}
				for _, name := range allowed {
					if profile != "ordinary" || mode == "off" || name != "git.status" {
						want[name] = true
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("tools/list = %v, want %v", got, want)
				}
				if profile == "explorer" {
					block, err := RenderWorkerToolCatalog(os.Environ(), f.root, HostedRender{Harness: "codex", Worker: true}, key)
					if err != nil || block != "" {
						t.Fatalf("catalog = %q, %v", block, err)
					}
				}
				for _, cause := range []string{"compaction", "restart"} {
					bundle, err := RenderHostedRestoreBundle(os.Environ(), f.root, HostedRender{Harness: "codex", Worker: true}, key, cause, nil)
					if err != nil {
						t.Fatalf("%s restore: %v", cause, err)
					}
					wantCatalog := profile == "ordinary" && mode == "on"
					if strings.Contains(bundle, "<tool-catalog") != wantCatalog {
						t.Fatalf("%s restore catalog presence, want %v: %s", cause, wantCatalog, bundle)
					}
					if !wantCatalog && (strings.Contains(bundle, "ws/do") || strings.Contains(bundle, "ws/doc")) {
						t.Fatalf("%s restore emitted executor guidance: %s", cause, bundle)
					}
				}
				for _, tool := range s.filteredTools() {
					name := tool["name"].(string)
					if isDaemonControlTool(name) || userCommandTool(name) || name == sessionCallUserTool {
						t.Fatalf("worker leaked hosted lead tool %s", name)
					}
				}
			})
		}
	}
}

func TestWorkerIdentityDoesNotGrantHostedTools(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key, err := f.s.sessions.mint(f.root, roleLeaf, f.key)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(envHostedSession, "")
	t.Setenv(wsagent.EnvAgentSessionKey, key)
	t.Setenv(envAllowedTools, "")
	s := newTestBoardOwner(t, f.root, "test")
	defer s.Close()
	for _, tool := range s.filteredTools() {
		name := tool["name"].(string)
		if isDaemonControlTool(name) || userCommandTool(name) || name == sessionCallUserTool || name == computerUseTool || isExtChatTool(name) || isConvTool(name) {
			t.Fatalf("worker identity granted hosted tool %s", name)
		}
	}
}
