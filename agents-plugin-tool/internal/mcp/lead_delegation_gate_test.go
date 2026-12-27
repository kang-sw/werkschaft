package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Only the exact reply ID is resident: deriving it a second time must fail.
type leadGateCounter struct {
	key    string
	count  atomic.Int64
	absent atomic.Bool
}

func (c *leadGateCounter) CompactionCount(key string) (int, bool) {
	return int(c.count.Load()), key == c.key && !c.absent.Load()
}

func newLeadGateFixture(t *testing.T) (*fsFixture, *leadGateCounter) {
	t.Helper()
	// Per-test WS_CONFIG_HOME/WS_CACHE_HOME reach only the server, so the
	// preference write and every gate read stay inside this test.
	f := newParallelFSFixture(t, "codex")
	entry, ok := f.s.lookupSession(f.key)
	if !ok {
		t.Fatal("fixture key missing")
	}
	f.root = entry.root
	f.s.conversation = wsmailbox.ReplyID(f.key)
	f.s.hostedOnce.Do(func() {})
	f.s.hostedKey = f.key
	if hosted, ok := f.s.hostedSessionEntry(); !ok || !hosted.isTopLevelLead() {
		t.Fatal("fixture hosted identity missing")
	}
	counter := &leadGateCounter{key: f.s.conversation}
	f.s.leadDelegationGate = NewLeadDelegationGate(counter)
	f.s.fileWrites = &FileWriteSession{Root: f.root, Cwd: f.root, Authority: wsfs.AuthorityFull}
	mustWrite(t, f.root, "src/foo.go", "old\n")
	mustWrite(t, f.root, "ai-docs/tickets/x.md", "workflow\n")
	mustWrite(t, f.root, "AGENTS.md", "instructions\n")
	setLeadGatePreference(t, f.s, "on")
	return f, counter
}

func setLeadGatePreference(t *testing.T, s *Server, value string) {
	t.Helper()
	resolver := wsconfig.NewResolver(s.configOptions(), builtinConfigDefaults(), nil, nil)
	if err := resolver.Set(wsconfig.ItemWorkflowPreferSubagent, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}

func gateArgs(key, path string) map[string]any {
	return map[string]any{"session_key": key, "path": path}
}

func assertLeadNudge(t *testing.T, f *fsFixture) {
	t.Helper()
	text, failed := f.call("fs.read", map[string]any{"path": "src/foo.go"})
	if want := fmt.Sprintf(leadDelegationNudge, "fs.read", f.s.runtimeNamespace()); !failed || text != want {
		t.Fatalf("first eligible call = %v %q; want %q", failed, text, want)
	}
}

func TestLeadDelegationToolsOncePerWindow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"fs.read", map[string]any{"path": "src/foo.go"}},
		{"fs.grep", map[string]any{"path": "src/foo.go", "pattern": "old"}},
		{"fs.edit", map[string]any{"path": "src/foo.go", "edits": []map[string]string{{"oldText": "old", "newText": "new"}}}},
		{"fs.write", map[string]any{"path": "src/new.go", "content": "new"}},
		{"fs.glob", map[string]any{"pattern": "**/*.go"}},
		{"fs.list", map[string]any{"path": "."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, count := newLeadGateFixture(t)
			text, failed := f.call(tc.name, tc.args)
			if want := fmt.Sprintf(leadDelegationNudge, tc.name, f.s.runtimeNamespace()); !failed || text != want {
				t.Fatalf("first = %v %q; want %q", failed, text, want)
			}
			if text, failed = f.call(tc.name, tc.args); failed {
				t.Fatalf("retry = %s", text)
			}
			// Reconnecting shares the daemon budget, never per-Server state.
			next := NewServerWithOptions(ServerOptions{Root: f.root, Version: "test", Env: f.s.environ(),
				Conversation: f.s.conversation, ExecCutover: "codex", LeadDelegationGate: f.s.leadDelegationGate})
			t.Cleanup(next.Close)
			next.hostedOnce.Do(func() {})
			next.hostedKey = f.key
			if text, failed = callExecTool(t, next, f.key, "fs.read", map[string]any{"path": "src/foo.go"}); failed {
				t.Fatalf("second connection = %s", text)
			}
			count.count.Add(1)
			assertLeadNudge(t, f)
			if text, failed = f.call("fs.read", map[string]any{"path": "src/foo.go"}); failed {
				t.Fatalf("new window retry = %s", text)
			}
		})
	}
}

// TestLeadDelegationGatesCodeSymbols: code.symbols is an fs read tool, so the
// first eligible call in a window gets the delegation nudge like fs.grep.
func TestLeadDelegationGatesCodeSymbols(t *testing.T) {
	t.Parallel()
	f, _ := newLeadGateFixture(t)
	text, failed := f.call("code.symbols", map[string]any{"path": "src/foo.go", "pattern": "old"})
	if want := fmt.Sprintf(leadDelegationNudge, "code.symbols", f.s.runtimeNamespace()); !failed || text != want {
		t.Fatalf("first = %v %q; want %q", failed, text, want)
	}
}

func TestLeadDelegationConcurrentDispatch(t *testing.T) {
	t.Parallel()
	f, _ := newLeadGateFixture(t)
	// Settle connection and descriptor discovery before concurrent dispatch.
	if got := f.s.leadDelegationRefusal("fs.read", gateArgs(f.key, "ai-docs/tickets/x.md"), nil); got != "" {
		t.Fatal(got)
	}
	start := make(chan struct{})
	results := make(chan response, 32)
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- f.s.callTool(context.Background(), doRequest(json.RawMessage("1"), "fs.read", gateArgs(f.key, "src/foo.go"), nil))
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	nudges := 0
	for resp := range results {
		text := doResponseText(resp)
		if text == fmt.Sprintf(leadDelegationNudge, "fs.read", f.s.runtimeNamespace()) {
			nudges++
			if !responseIsError(resp) {
				t.Fatal("nudge not a tool error")
			}
		} else if responseIsError(resp) {
			t.Fatal(text)
		}
	}
	if nudges != 1 {
		t.Fatalf("nudges=%d, want 1", nudges)
	}
}

func TestLeadDelegationTraversalAndSymlinks(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"ai-docs/../src/foo.go", "ai-docs/link", "ai-docs/escape/foo.go"} {
		t.Run(path, func(t *testing.T) {
			f, _ := newLeadGateFixture(t)
			if path == "ai-docs/link" || path == "ai-docs/escape/foo.go" {
				link, dest := "link", "../src/foo.go"
				if path == "ai-docs/escape/foo.go" {
					link, dest = "escape", "../src"
				}
				if err := os.Symlink(dest, filepath.Join(f.root, "ai-docs", link)); err != nil {
					if runtime.GOOS == "windows" {
						t.Skipf("symlinks unavailable: %v", err)
					}
					t.Fatal(err)
				}
			}
			text, failed := f.call("fs.read", map[string]any{"path": path})
			if !failed || text != fmt.Sprintf(leadDelegationNudge, "fs.read", f.s.runtimeNamespace()) {
				t.Fatalf("%v %s", failed, text)
			}
		})
	}
}

func TestLeadDelegationAllowlist(t *testing.T) {
	t.Parallel()
	f, _ := newLeadGateFixture(t)
	mustWrite(t, f.root, "ai-docs/.plans/p.md", "plan")
	mustWrite(t, f.root, "CLAUDE.md", "instructions")
	roots := f.s.leadGateRoots(f.root)
	for _, path := range []string{
		filepath.Join(roots.attachments, "img.png"),
		filepath.Join(roots.cache, "proj", "key", "prompt-paths", "x.md"),
		filepath.Join(roots.cache, "proj", "key", "review-paths", "x.md"),
		filepath.Join(roots.cache, "proj", "key", "report-paths", "x.md"),
	} {
		mustWrite(t, filepath.Dir(path), filepath.Base(path), "artifact")
	}
	paths := []string{"ai-docs/tickets/x.md", "ai-docs/.plans/p.md", "ai-docs", "AGENTS.md", "CLAUDE.md",
		filepath.Join(roots.attachments, "img.png"),
		filepath.Join(roots.cache, "proj", "key", "prompt-paths", "x.md"),
		filepath.Join(roots.cache, "proj", "key", "review-paths", "x.md"),
		filepath.Join(roots.cache, "proj", "key", "report-paths", "x.md")}
	for _, path := range paths {
		if text := f.s.leadDelegationRefusal("fs.read", gateArgs(f.key, path), nil); text != "" {
			t.Fatalf("%s: %s", path, text)
		}
	}
	if text, failed := f.call("fs.list", map[string]any{"path": "ai-docs"}); failed {
		t.Fatal(text)
	}
	assertLeadNudge(t, f)
	t.Run("workflow shim symlink", func(t *testing.T) {
		f, _ := newLeadGateFixture(t)
		if err := os.Symlink("AGENTS.md", filepath.Join(f.root, "CLAUDE.md")); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatal(err)
		}
		if text, failed := f.call("fs.read", map[string]any{"path": "CLAUDE.md"}); failed {
			t.Fatal(text)
		}
		assertLeadNudge(t, f)
	})
}

func TestLeadDelegationScratchAllowlist(t *testing.T) {
	t.Parallel()
	t.Run("do-out and note allowed", func(t *testing.T) {
		f, _ := newLeadGateFixture(t)
		roots := f.s.leadGateRoots(f.root)
		replyID := f.s.conversation
		if !wsstate.ValidScratchSegment(replyID) {
			t.Fatalf("unexpected replyID %q", replyID)
		}
		spillDir := filepath.Join(roots.cache, wsstate.ScratchDirName, replyID, doSpillDirName)
		spillFile := filepath.Join(spillDir, "do-20261214T002737-345-5fd0a00a.json")
		noteFile := filepath.Join(roots.cache, wsstate.ScratchDirName, replyID, "note.md")
		mustWrite(t, filepath.Dir(spillFile), filepath.Base(spillFile), "{\"ok\":true}\n")
		mustWrite(t, filepath.Dir(noteFile), filepath.Base(noteFile), "scratch note\n")

		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{"fs.read", map[string]any{"path": spillFile}},
			{"fs.grep", map[string]any{"path": spillFile, "pattern": "ok"}},
			{"fs.list", map[string]any{"path": spillDir}},
			{"fs.glob", map[string]any{"path": spillDir, "pattern": "*.json"}},
			{"fs.read", map[string]any{"path": noteFile}},
		} {
			if text, failed := f.call(tc.tool, tc.args); failed {
				t.Fatalf("%s(%v) failed: %s", tc.tool, tc.args, text)
			}
		}
		assertLeadNudge(t, f)
	})

	t.Run("bare scratch and invalid segment rejected", func(t *testing.T) {
		for _, sub := range []string{
			wsstate.ScratchDirName,
			filepath.Join(wsstate.ScratchDirName, "BAD!"),
		} {
			t.Run(sub, func(t *testing.T) {
				f, _ := newLeadGateFixture(t)
				roots := f.s.leadGateRoots(f.root)
				target := filepath.Join(roots.cache, sub)
				if err := os.MkdirAll(target, 0o700); err != nil {
					t.Fatal(err)
				}
				text, failed := f.call("fs.list", map[string]any{"path": target})
				if want := fmt.Sprintf(leadDelegationNudge, "fs.list", f.s.runtimeNamespace()); !failed || text != want {
					t.Fatalf("got %v %q; want %q", failed, text, want)
				}
			})
		}
	})

	t.Run("symlink escape rejected", func(t *testing.T) {
		f, _ := newLeadGateFixture(t)
		roots := f.s.leadGateRoots(f.root)
		scratchDir := filepath.Join(roots.cache, wsstate.ScratchDirName, f.s.conversation)
		if err := os.MkdirAll(scratchDir, 0o700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(scratchDir, "link")
		if err := os.Symlink(filepath.Join(f.root, "src", "foo.go"), link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatal(err)
		}
		text, failed := f.call("fs.read", map[string]any{"path": link})
		if want := fmt.Sprintf(leadDelegationNudge, "fs.read", f.s.runtimeNamespace()); !failed || text != want {
			t.Fatalf("got %v %q; want %q", failed, text, want)
		}
	})
}

func TestLeadDelegationDescendantRoot(t *testing.T) {
	t.Parallel()
	f, _ := newLeadGateFixture(t)
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/tickets/child.md", "child")
	mustWrite(t, root, "src/foo.go", "source")
	key, err := f.s.sessions.mint(root, roleLead, f.key)
	if err != nil {
		t.Fatal(err)
	}
	if text, failed := callExecTool(t, f.s, key, "fs.read", map[string]any{"path": "ai-docs/tickets/child.md"}); failed {
		t.Fatal(text)
	}
	if text, failed := callExecTool(t, f.s, key, "fs.read", map[string]any{"path": "src/foo.go"}); !failed || text != fmt.Sprintf(leadDelegationNudge, "fs.read", f.s.runtimeNamespace()) {
		t.Fatalf("descendant root = %v %s", failed, text)
	}
	if text, failed := callExecTool(t, f.s, key, "fs.read", map[string]any{"path": "src/foo.go"}); failed {
		t.Fatal(text)
	}
}

func TestLeadDelegationDoesNotConsumeBeforeDispatch(t *testing.T) {
	t.Parallel()
	for _, test := range []string{"preflight", "do preflight", "schema", "read empty", "grep empty", "list empty", "edit empty", "write empty", "write authority", "invalid args", "unknown root"} {
		t.Run(test, func(t *testing.T) {
			f, _ := newLeadGateFixture(t)
			switch test {
			case "preflight":
				resp := f.s.preDispatchCheck(context.Background(), doRequest(json.RawMessage("1"), "fs.read", gateArgs(f.key, "src/foo.go"), nil))
				if responseIsError(resp) {
					t.Fatal(doResponseText(resp))
				}
			case "do preflight":
				resp := runDo(t, f.s, f.key, "ws.fs_read({path:'src/foo.go'}); ws.nonexistent({});")
				if !responseIsError(resp) {
					t.Fatal("invalid script ran")
				}
			case "schema":
				f.s.descriptor = f.s.connectionDescriptor()
				f.s.descriptor.callFallback = true
				f.s.descriptorResolved = true
				resp := f.s.callTool(context.Background(), doRequest(json.RawMessage("1"), "call", map[string]any{"session_key": f.key, "tool": "fs.read"}, nil))
				if responseIsError(resp) {
					t.Fatal(doResponseText(resp))
				}
			case "write authority":
				f.s.fileWrites = nil
				if text, failed := f.call("fs.write", map[string]any{"path": "src/new.go", "content": "new"}); !failed || strings.Contains(text, "lead delegation check") {
					t.Fatalf("%v %s", failed, text)
				}
			case "invalid args":
				if text, failed := f.call("fs.read", map[string]any{"path": "src/foo.go", "bad_property": true}); !failed || strings.Contains(text, "lead delegation check") {
					t.Fatalf("%v %s", failed, text)
				}
			case "unknown root":
				if text := f.s.leadDelegationRefusal("fs.read", gateArgs("unknown-key", "src/foo.go"), nil); text != "" {
					t.Fatal(text)
				}
			default:
				name := "fs." + strings.Fields(test)[0]
				args := map[string]any{"path": "  ", "pattern": "old", "content": "new", "edits": []map[string]string{{"oldText": "old", "newText": "new"}}}
				// Only provide arguments declared by the selected tool.
				switch name {
				case "fs.read", "fs.list":
					args = map[string]any{"path": "  "}
				case "fs.grep":
					args = map[string]any{"path": "  ", "pattern": "old"}
				case "fs.edit":
					delete(args, "pattern")
					delete(args, "content")
				case "fs.write":
					delete(args, "pattern")
					delete(args, "edits")
				}
				for _, path := range []string{"", "  "} {
					args["path"] = path
					if text, failed := f.call(name, args); !failed || strings.Contains(text, "lead delegation check") {
						t.Fatalf("%v %s", failed, text)
					}
				}
				delete(args, "path")
				if text, failed := f.call(name, args); !failed || strings.Contains(text, "lead delegation check") {
					t.Fatalf("%v %s", failed, text)
				}
			}
			assertLeadNudge(t, f)
		})
	}
}

func TestLeadDelegationIneligibleConnections(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"worker", "child lead", "rig studio", "companion", "mini assistant", "nonresident", "no conversation", "standalone", "nil gate", "off"} {
		t.Run(kind, func(t *testing.T) {
			f, counter := newLeadGateFixture(t)
			switch kind {
			case "worker", "child lead", "rig studio", "companion", "mini assistant":
				role, parent, companion := roleLead, "", ""
				switch kind {
				case "worker":
					role, parent = roleLeaf, f.key
				case "child lead":
					parent = f.key
				case "rig studio":
					companion = CompanionRoleRigStudio
				case "companion":
					companion = CompanionRoleBody
				case "mini assistant":
					companion = "mini-assistant"
				}
				key, err := f.s.sessions.mintWithCompanionRole(f.root, role, parent, "", companion)
				if err != nil {
					t.Fatal(err)
				}
				f.s.hostedKey = key
				f.s.conversation = wsmailbox.ReplyID(key)
				counter.key = f.s.conversation
			case "nonresident":
				counter.absent.Store(true)
			case "no conversation":
				f.s.conversation = ""
			case "standalone":
				f.s.leadDelegationGate = NewLeadDelegationGate(nil)
			case "nil gate":
				f.s.leadDelegationGate = nil
			case "off":
				setLeadGatePreference(t, f.s, "off")
			}
			for range 3 {
				if text := f.s.leadDelegationRefusal("fs.read", gateArgs(f.key, "src/foo.go"), nil); text != "" {
					t.Fatal(text)
				}
			}
			if kind == "worker" || kind == "child lead" || kind == "rig studio" || kind == "companion" || kind == "mini assistant" {
				if !f.s.leadGateIdentity.known || f.s.leadGateIdentity.eligible {
					t.Fatal("identity snapshot not retained")
				}
				if len(f.s.leadDelegationGate.sessions) != 0 {
					t.Fatal("non-lead polluted session LRU")
				}
			}
			if kind == "off" {
				setLeadGatePreference(t, f.s, "on")
				assertLeadNudge(t, f)
			}
		})
	}
}

func TestLeadDelegationIdentitySnapshotAndTransientMiss(t *testing.T) {
	// FileIOCounters are process-wide; serialize legacy-site and total assertions.
	f, _ := newLeadGateFixture(t)
	caches := bindLeadGateSessions(t, f.s)
	if err := caches.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if f.s.leadGateEligible() || f.s.leadGateIdentity.known {
		t.Fatal("transient closed-db miss cached")
	}

	caches2 := bindLeadGateSessions(t, f.s)
	origIdentity := sessionTestRow(t, f.s.sessions, f.key).identity
	sessionTestExec(t, f.s.sessions, f.key, `UPDATE sessions SET identity = ? WHERE key = ?`, []byte("{"), f.key)
	if f.s.leadGateEligible() || f.s.leadGateIdentity.known {
		t.Fatal("transient corrupt-identity miss cached")
	}

	sessionTestExec(t, f.s.sessions, f.key, `UPDATE sessions SET identity = ? WHERE key = ?`, origIdentity, f.key)
	beforeRecoveryIO := wsstate.FileIOCounters()
	if !f.s.leadGateEligible() {
		t.Fatal("identity did not recover")
	}
	if delta := legacySessionIODelta(beforeRecoveryIO); delta != 0 {
		t.Fatalf("recovery read touched legacy session files: %d", delta)
	}

	beforeCounts := map[string]int64{}
	caches2.identityCounters(beforeCounts)
	if beforeCounts["record_cache_entries"] != 1 {
		t.Fatalf("record_cache_entries = %d, want 1", beforeCounts["record_cache_entries"])
	}
	beforeIO := wsstate.FileIOCounters()["file_io_total"]
	for range 10 {
		if !f.s.leadGateEligible() {
			t.Fatal("snapshot lost")
		}
	}
	afterCounts := map[string]int64{}
	caches2.identityCounters(afterCounts)
	if afterCounts["record_cache_hits"] != beforeCounts["record_cache_hits"] ||
		afterCounts["record_cache_misses"] != beforeCounts["record_cache_misses"] {
		t.Fatalf("successful identity read repeated: before=%+v after=%+v", beforeCounts, afterCounts)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - beforeIO; delta != 0 {
		t.Fatalf("snapshot check file ops: %d", delta)
	}
	if err := caches2.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !f.s.leadGateEligible() {
		t.Fatal("snapshot read depended on open sessions.db")
	}
}

func bindLeadGateSessions(t *testing.T, s *Server) *SessionRecordCaches {
	t.Helper()
	dirs, err := s.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(dirs.cacheRoot()); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	s.sessions.records = caches
	return caches
}

func TestLeadDelegationDoInnerCalls(t *testing.T) {
	t.Parallel()
	for _, method := range []string{"fs_read", "fs_grep"} {
		t.Run(method, func(t *testing.T) {
			f, _ := newLeadGateFixture(t)
			args := "{path:'src/foo.go'}"
			if method == "fs_grep" {
				args = "{path:'src/foo.go',pattern:'old'}"
			}
			code := "return ws." + method + "(" + args + ");"
			resp := runDo(t, f.s, f.key, code)
			want := fmt.Sprintf(leadDelegationNudge, strings.ReplaceAll(method, "_", "."), f.s.runtimeNamespace())
			if !responseIsError(resp) || !strings.Contains(doResponseText(resp), want) {
				t.Fatalf("first: %s", doResponseText(resp))
			}
			resp = runDo(t, f.s, f.key, code)
			if responseIsError(resp) {
				t.Fatalf("retry: %s", doResponseText(resp))
			}
		})
	}
}

func TestLeadDelegationEpochAtomicityBoundsAndZeroIO(t *testing.T) {
	wsconfig.CloseWatchers()
	t.Cleanup(wsconfig.CloseWatchers)
	count := &leadGateCounter{key: "id:resident"}
	gate := NewLeadDelegationGate(count)
	epoch, ok := gate.armed(count.key)
	if !ok || epoch != 0 {
		t.Fatal(epoch, ok)
	}
	count.count.Store(1)
	if gate.consume(count.key, epoch) {
		t.Fatal("stale classification consumed new epoch")
	}
	epoch, ok = gate.armed(count.key)
	if !ok || epoch != 1 || !gate.consume(count.key, epoch) {
		t.Fatal("new epoch unavailable")
	}
	count.count.Store(0)
	if _, ok = gate.armed(count.key); !ok {
		t.Fatal("lower epoch did not re-arm")
	}
	count.absent.Store(true)
	if gate.consume(count.key, 0) {
		t.Fatal("nonresident consumed")
	}
	count.absent.Store(false)
	if !gate.consume(count.key, 0) {
		t.Fatal("resident retry unavailable")
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 1000 {
		if _, ok := gate.armed(count.key); ok {
			t.Fatal("consumed epoch rearmed")
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("tracker: %d file ops", delta)
	}
	// LRU retains a recently touched session while evicting the oldest.
	all := &whiteboardCompactionCounter{}
	bounded := NewLeadDelegationGate(all)
	for i := range leadGateSessionCap {
		bounded.armed(fmt.Sprint(i))
	}
	bounded.armed("0")
	bounded.armed("new")
	if len(bounded.sessions) != leadGateSessionCap || bounded.sessions["0"] == nil || bounded.sessions["1"] != nil {
		t.Fatal("session LRU bounds")
	}
	root := t.TempDir()
	for i := range leadGateAnchorCap + 1 {
		dir := filepath.Join(root, fmt.Sprint(i))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := bounded.canonicalAnchor(dir); err != nil {
			t.Fatal(err)
		}
	}
	if len(bounded.anchors) != leadGateAnchorCap {
		t.Fatal("anchor cache unbounded")
	}
}

func TestLeadDelegationHotPathsAndConfigZeroIO(t *testing.T) {
	f, _ := newLeadGateFixture(t)
	caches := bindLeadGateSessions(t, f.s)
	// Join watchers holding fixture-write events; arm fresh watches after all writes.
	wsconfig.CloseWatchers()
	t.Cleanup(wsconfig.CloseWatchers)
	// Warm the keyed (session-aware) and keyless (global/builtin) posture
	// reads the gate and the manual renderers use.
	keyedOpts := f.s.sessionConfigOptions(f.key)
	for _, key := range []string{f.key, ""} {
		opts := keyedOpts
		if key == "" {
			opts = f.s.configOptions()
		}
		if _, err := f.s.workflowPreferSubagentValue(key, opts); err != nil {
			t.Fatal(err)
		}
	}
	sites := wsstate.FileIOCounters()
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 1000 {
		if enabled, err := f.s.workflowPreferSubagentEnabled(f.key, keyedOpts); err != nil || !enabled {
			t.Fatalf("keyed %v %v", enabled, err)
		}
		if enabled, err := f.s.workflowPreferSubagentEnabled("", f.s.configOptions()); err != nil || !enabled {
			t.Fatalf("keyless %v %v", enabled, err)
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		after := wsstate.FileIOCounters()
		for site, count := range after {
			if diff := count - sites[site]; diff != 0 {
				t.Logf("%s: %+d", site, diff)
			}
		}
		t.Fatalf("preference: %d file ops", delta)
	}
	assertLeadNudge(t, f)
	// A consumed window must return before config/root/anchor resolution or sessions.db lookup.
	beforeCounts := map[string]int64{}
	caches.identityCounters(beforeCounts)
	sites = wsstate.FileIOCounters()
	before = wsstate.FileIOCounters()["file_io_total"]
	for range 1000 {
		if text := f.s.leadDelegationRefusal("fs.read", gateArgs(f.key, "src/foo.go"), nil); text != "" {
			t.Fatal(text)
		}
	}
	afterCounts := map[string]int64{}
	caches.identityCounters(afterCounts)
	if afterCounts["record_cache_hits"] != beforeCounts["record_cache_hits"] ||
		afterCounts["record_cache_misses"] != beforeCounts["record_cache_misses"] ||
		afterCounts["record_cache_invalidations"] != beforeCounts["record_cache_invalidations"] ||
		afterCounts["record_cache_evictions"] != beforeCounts["record_cache_evictions"] {
		t.Fatalf("consumed hot path read sessions.db identity: before=%+v after=%+v", beforeCounts, afterCounts)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		after := wsstate.FileIOCounters()
		for site, count := range after {
			if diff := count - sites[site]; diff != 0 {
				t.Logf("%s: %+d", site, diff)
			}
		}
		t.Fatalf("consumed path: %d file ops", delta)
	}
}

func TestLeadDelegationLexicalAndCanonicalClassification(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	roots := leadGateRoots{repo: filepath.Join(base, "repo"), attachments: filepath.Join(base, "attachments"), cache: filepath.Join(base, "cache")}
	for _, path := range []string{
		filepath.Join(roots.repo, "."), filepath.Join(roots.repo, "src", "x"),
		filepath.Join(roots.repo, "ai-docs-other", "x"),
		filepath.Join(roots.cache, "proj", "prompt-paths", "x"),
		filepath.Join(roots.cache, "proj", "key", "other", "prompt-paths", "x"),
		filepath.Join(roots.cache, "proj", "key", "prompt-paths", "..", "x"),
		filepath.Join(roots.attachments, "..", "x"),
	} {
		if roots.allowlistAnchor(path) != "" {
			t.Fatalf("lexical allow: %s", path)
		}
	}
	gate := NewLeadDelegationGate(nil)
	if err := os.MkdirAll(filepath.Join(roots.repo, "ai-docs"), 0700); err != nil {
		t.Fatal(err)
	}
	// Missing leaf is supported; unrelated nonexistent roots are irrelevant.
	if !gate.allows(filepath.Join(roots.repo, "ai-docs", "new", "ticket.md"), roots) {
		t.Fatal("missing leaf refused")
	}
	if gate.allows(filepath.Join(roots.attachments, "missing.png"), roots) {
		t.Fatal("missing anchor accepted")
	}
}

func TestLeadDelegationCallInnerCalls(t *testing.T) {
	t.Parallel()
	f, _ := newLeadGateFixture(t)
	f.s.descriptor = f.s.connectionDescriptor()
	f.s.descriptor.callFallback = true
	f.s.descriptorResolved = true
	call := func() response {
		return f.s.callTool(context.Background(), doRequest(json.RawMessage("1"), "call", map[string]any{
			"session_key": f.key, "tool": "fs.read", "arguments": map[string]any{"path": "src/foo.go"},
		}, nil))
	}
	first := call()
	if !responseIsError(first) || doResponseText(first) != fmt.Sprintf(leadDelegationNudge, "fs.read", f.s.runtimeNamespace()) {
		t.Fatal(doResponseText(first))
	}
	if retry := call(); responseIsError(retry) {
		t.Fatal(doResponseText(retry))
	}
}

// TestLeadDelegationKeyedPostureSuppressesNudge proves the armed gate reads
// workflow.prefer_subagent for the hosted connection key: a session, project,
// or repo off for that key suppresses the nudge, another session's off does
// not, a session on wins over a global off, and without a connection key the
// read falls back to global/builtin only.
func TestLeadDelegationKeyedPostureSuppressesNudge(t *testing.T) {
	t.Parallel()
	const item = wsconfig.ItemWorkflowPreferSubagent
	set := func(t *testing.T, f *fsFixture, key string, scope wsconfig.Scope, value string) {
		t.Helper()
		opts := f.s.sessionConfigOptions(f.key)
		opts.RepoRoot = f.root
		adapter := sessionConfigAdapter{s: f.s.sessions}
		resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), adapter, adapter)
		if err := resolver.Set(item, value, wsconfig.SetOptions{ExplicitScope: scope, SessionKey: key}); err != nil {
			t.Fatal(err)
		}
	}
	quiet := func(t *testing.T, f *fsFixture) {
		t.Helper()
		for range 3 {
			if text := f.s.leadDelegationRefusal("fs.read", gateArgs(f.key, "src/foo.go"), nil); text != "" {
				t.Fatalf("nudge not suppressed: %s", text)
			}
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *fsFixture)
		nudge bool
	}{
		{"session off", func(t *testing.T, f *fsFixture) { set(t, f, f.key, wsconfig.ScopeSession, "off") }, false},
		{"project off", func(t *testing.T, f *fsFixture) { set(t, f, "", wsconfig.ScopeProject, "off") }, false},
		{"repo off", func(t *testing.T, f *fsFixture) { set(t, f, "", wsconfig.ScopeRepo, "off") }, false},
		{"other session off", func(t *testing.T, f *fsFixture) {
			other, err := f.s.sessions.mint(f.root, roleLead, "")
			if err != nil {
				t.Fatal(err)
			}
			set(t, f, other, wsconfig.ScopeSession, "off")
		}, true},
		{"session on over global off", func(t *testing.T, f *fsFixture) {
			setLeadGatePreference(t, f.s, "off")
			set(t, f, f.key, wsconfig.ScopeSession, "on")
		}, true},
		{"keyless fallback ignores session off", func(t *testing.T, f *fsFixture) {
			set(t, f, f.key, wsconfig.ScopeSession, "off")
			if !f.s.leadGateEligible() {
				t.Fatal("fixture not eligible")
			}
			// The identity snapshot is cached; dropping the connection key
			// leaves only the global/builtin fallback for the posture read.
			f.s.hostedKey = ""
			if key := f.s.connectionSessionKey(); key != "" {
				t.Fatalf("connection key = %q, want none", key)
			}
		}, true},
		{"keyless fallback honors global off", func(t *testing.T, f *fsFixture) {
			if !f.s.leadGateEligible() {
				t.Fatal("fixture not eligible")
			}
			f.s.hostedKey = ""
			setLeadGatePreference(t, f.s, "off")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, _ := newLeadGateFixture(t)
			tc.setup(t, f)
			if tc.nudge {
				assertLeadNudge(t, f)
			} else {
				quiet(t, f)
			}
		})
	}
}

func TestLeadDelegationConfigErrorDefaultsOn(t *testing.T) {
	t.Parallel()
	f, _ := newLeadGateFixture(t)
	path, err := wsconfig.GlobalPath(f.s.configOptions())
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Dir(path), filepath.Base(path), "{malformed")
	resolver := wsconfig.NewResolver(f.s.configOptions(), builtinConfigDefaults(), nil, nil)
	if _, err := resolver.Get("", wsconfig.ItemWorkflowPreferSubagent); err == nil {
		t.Fatal("fixture config did not fail")
	}
	assertLeadNudge(t, f)
}

func TestLeadDelegationAnchorResolutionLeavesEpochLockFree(t *testing.T) {
	t.Parallel()

	gate := NewLeadDelegationGate(&whiteboardCompactionCounter{})
	entered, release := make(chan struct{}), make(chan struct{})
	resolved, advanced := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	var workers sync.WaitGroup
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		workers.Wait()
	})
	gate.resolveAnchor = func(root string) (string, error) {
		close(entered)
		<-release
		return root, nil
	}
	type anchorResult struct {
		path string
		err  error
	}
	anchor := make(chan anchorResult, 1)
	workers.Add(1)
	go func() {
		defer workers.Done()
		defer close(resolved)
		path, err := gate.canonicalAnchor("slow-worktree")
		anchor <- anchorResult{path, err}
	}()
	wstestutil.WaitSignal(t, "anchor resolver entered", entered)

	progressed := make(chan bool, 1)
	workers.Add(1)
	go func() {
		defer workers.Done()
		defer close(advanced)
		epoch, armed := gate.armed("unrelated-session")
		consumed := gate.consume("unrelated-session", epoch)
		_, rearmed := gate.armed("unrelated-session")
		progressed <- armed && consumed && !rearmed
	}()
	// Resolution remains blocked on release while another session both consumes
	// its epoch and takes the already-consumed RAM-only path.
	wstestutil.WaitSignal(t, "unrelated session advances during anchor resolution", advanced)
	if !<-progressed {
		t.Fatal("unrelated session did not consume exactly once")
	}
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "anchor resolution completed", resolved)
	if result := <-anchor; result.err != nil || result.path != "slow-worktree" {
		t.Fatalf("anchor=%+v", result)
	}
}

func TestLeadDelegationAnchorConcurrentMissesPublishOnce(t *testing.T) {
	t.Parallel()

	gate := NewLeadDelegationGate(nil)
	entered := make(chan struct{}, 2)
	release, done := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	var workers sync.WaitGroup
	var calls atomic.Int64
	gate.resolveAnchor = func(string) (string, error) {
		call := calls.Add(1)
		entered <- struct{}{}
		<-release
		return fmt.Sprintf("canonical-%d", call), nil
	}
	results := make(chan string, 2)
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			path, err := gate.canonicalAnchor("shared-worktree")
			if err != nil {
				t.Error(err)
			}
			results <- path
		}()
	}
	go func() { workers.Wait(); close(done) }()
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }); <-done })
	wstestutil.WaitSignal(t, "first concurrent anchor miss entered", entered)
	wstestutil.WaitSignal(t, "second concurrent anchor miss entered", entered)
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "concurrent anchor misses completed", done)
	first, second := <-results, <-results
	if first != second || len(gate.anchors) != 1 {
		t.Fatalf("published anchors: %q, %q; count=%d", first, second, len(gate.anchors))
	}
	if cached, err := gate.canonicalAnchor("shared-worktree"); err != nil || cached != first || calls.Load() != 2 {
		t.Fatalf("cache=%q err=%v resolver calls=%d", cached, err, calls.Load())
	}
}
