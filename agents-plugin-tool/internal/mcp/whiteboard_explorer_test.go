package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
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
	d, _ := f.s.sessions.dirs()
	mark := d.partPath(f.key, partKey)
	before, err := os.ReadFile(mark)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Unix(100000, 0)
	if err := os.Chtimes(mark, old, old); err != nil {
		t.Fatal(err)
	}
	// Force any accidental touch past its hourly guard without relying on time.
	f.s.sessions.touchMu.Lock()
	delete(f.s.sessions.lastTouched, f.key)
	f.s.sessions.touchMu.Unlock()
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
	after, err := os.ReadFile(mark)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(mark)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || !info.ModTime().Equal(old) {
		t.Fatal("lead key/knob/activity changed")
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
}

func TestWhiteboardExplorerMarkerMemo(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key, err := f.s.sessions.mint(f.root, roleLeaf, f.key)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.s.sessions.boardExplorerBoardKey(key); ok {
		t.Fatal("unmarked")
	}
	d, _ := f.s.sessions.dirs()
	path := filepath.Join(d.keyDir(key), boardExplorerMarkerName)
	raw, _ := json.Marshal(boardExplorerMarker{BoardKey: f.key})
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.s.sessions.boardExplorerBoardKey(key); ok {
		t.Fatal("negative not memoized")
	}
	f.s.sessions.boardExplorer.Delete(key)
	got, ok := f.s.sessions.boardExplorerBoardKey(key)
	if !ok || got != f.key {
		t.Fatal(got, ok)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	again, _ := f.s.sessions.boardExplorerBoardKey(key)
	if !reflect.DeepEqual(got, again) {
		t.Fatal("positive not memoized")
	}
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

func TestWhiteboardExplorerCacheBoundAndRetirement(t *testing.T) {
	f := newWhiteboardFixture(t)
	defer f.s.Close()
	key := mintBoardExplorer(t, f)
	cache := &f.s.sessions.boardExplorer
	for i := 0; i < boardExplorerCacheLimit*2; i++ {
		cache.Store(fmt.Sprint(i), boardExplorerCacheEntry{})
	}
	if len(cache.entries) != boardExplorerCacheLimit {
		t.Fatal(len(cache.entries))
	}
	cache.Delete(key)
	if got, ok := f.s.sessions.boardExplorerBoardKey(key); !ok || got != f.key {
		t.Fatalf("reload = %q, %v", got, ok)
	}
	cache.Delete(key)
	if _, ok := cache.Load(key); ok {
		t.Fatal("retired cache entry retained")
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
