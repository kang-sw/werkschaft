package mcp

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// newBoundDoStateCallServer builds a server whose sessions.db is exclusively
// bound under env's state roots (nil: the process environment). Parallel tests
// pass an existing server's environ() so the restarted server resolves the
// same isolated cache root and connection environment.
func newBoundDoStateCallServer(t *testing.T, root string, env []string) *Server {
	t.Helper()
	stateOpts := wsstate.Options{Env: env}
	if env != nil {
		stateOpts.CacheHome = newProcEnv(env).get(wsstate.EnvCacheHome)
	}
	cacheRoot, err := wsstate.CacheRoot(stateOpts)
	if err != nil {
		t.Fatal(err)
	}
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(cacheRoot); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, SessionRecords: caches})
	s.descriptor = connectionDescriptor{callFallback: true}
	s.descriptorResolved = true
	t.Cleanup(s.Close)
	return s
}

func boundDoTestServer(t *testing.T) *Server {
	t.Helper()
	setupMailboxTestEnv(t)
	t.Setenv(envAllowedTools, "")
	root := t.TempDir()
	initGit(t, root)
	return newBoundDoStateCallServer(t, root, nil)
}

func doStateProjectDir(t *testing.T, s *Server, root string) string {
	t.Helper()
	dir, err := wsstate.CloneProjectDir(s.stateOptions(), root)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func assertNoDoStateDB(t *testing.T, s *Server) {
	t.Helper()
	cacheRoot, err := wsstate.CacheRoot(s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(cacheRoot, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.Name() == wsdostate.DBName {
			t.Errorf("unexpected state database: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.existingDoStateStores() != nil {
		t.Fatal("fallback registry was allocated")
	}
}

// Snapshot files and directory metadata so a denied body write cannot hide
// persistent changes outside the state database (including creation sidecars).
type doStateDiskEntry struct {
	Mode    fs.FileMode
	Size    int64
	ModTime time.Time
	Hash    [sha256.Size]byte
}

func doStateDiskDiff(before, after map[string]doStateDiskEntry) string {
	paths := make(map[string]bool, len(before)+len(after))
	for path := range before {
		paths[path] = true
	}
	for path := range after {
		paths[path] = true
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	var diff strings.Builder
	for _, path := range ordered {
		a, had := before[path]
		b, has := after[path]
		switch {
		case !had:
			fmt.Fprintf(&diff, "\nadded %s: %+v", path, b)
		case !has:
			fmt.Fprintf(&diff, "\nremoved %s: %+v", path, a)
		default:
			var fields []string
			if a.Mode != b.Mode {
				fields = append(fields, fmt.Sprintf("mode %v -> %v", a.Mode, b.Mode))
			}
			if a.Size != b.Size {
				fields = append(fields, fmt.Sprintf("size %d -> %d", a.Size, b.Size))
			}
			if !a.ModTime.Equal(b.ModTime) {
				fields = append(fields, fmt.Sprintf("mtime %s -> %s", a.ModTime.Format(time.RFC3339Nano), b.ModTime.Format(time.RFC3339Nano)))
			}
			if a.Hash != b.Hash {
				fields = append(fields, fmt.Sprintf("hash %x -> %x", a.Hash, b.Hash))
			}
			if len(fields) != 0 {
				fmt.Fprintf(&diff, "\nmodified %s: %s", path, strings.Join(fields, ", "))
			}
		}
	}
	return diff.String()
}

func doStateDiskSnapshot(t *testing.T, s *Server) map[string]doStateDiskEntry {
	t.Helper()
	root, err := wsstate.CacheRoot(s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	snapshot := map[string]doStateDiskEntry{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		// Windows DirEntry.Info returns enumeration metadata, which can lag
		// the file's last write. Read metadata from the opened object instead,
		// keeping mode, size, mtime and content checks for files AND directories.
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		var content []byte
		if !info.IsDir() {
			content, err = io.ReadAll(file)
			if err != nil {
				return err
			}
		}
		snapshot[path] = doStateDiskEntry{Mode: info.Mode(), Size: info.Size(), ModTime: info.ModTime(), Hash: sha256.Sum256(content)}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestDoStateDurabilityAndReopen(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	resp := runDo(t, s, key, `ws.local.set("cursor", {n:7}); ws.global.set("shared", {list:[1,null,true]}); return [ws.local.get("cursor"), ws.global.getWithRev("shared")];`)
	before := doValue(t, resp)
	dir := doStateProjectDir(t, s, s.root)
	local, localRev, found, err := s.doStateStores().Existing(dir).Get(context.Background(), wsdostate.ScopeLocal, key, "cursor")
	if err != nil || !found || localRev < 1 {
		t.Fatalf("local rev: %d %t %v", localRev, found, err)
	}
	s.Close()
	next := newCallTestServerWithEnv(s.root, s.environ())
	defer next.Close()
	after := doValue(t, runDo(t, next, key, `return [ws.local.get("cursor"), ws.global.getWithRev("shared")];`))
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("reopened values: %v != %v", before, after)
	}
	got, rev, found, err := next.doStateStores().Existing(dir).Get(context.Background(), wsdostate.ScopeLocal, key, "cursor")
	if err != nil || !found || got != local || rev != localRev {
		t.Fatalf("local lost value/rev: %s %d %t %v", got, rev, found, err)
	}
	otherKey, err := next.sessions.mint(s.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	isolated := doValue(t, runDo(t, next, otherKey, `return [ws.local.get("cursor") === undefined, ws.global.get("shared")];`)).([]any)
	if isolated[0] != true {
		t.Fatal("local scope leaked to another session")
	}
}

func TestDoStateConcurrentGlobalUpdate(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	doValue(t, runDo(t, s, key, `return ws.global.set("counter", 0);`))
	const workers, increments = 4, 12
	start := make(chan struct{})
	results := make(chan response, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- runDo(t, s, key, fmt.Sprintf(`for (let i=0;i<%d;i++) { ws.global.update("counter", n => n+1, {maxRetries:64}); } return true;`, increments))
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	for resp := range results {
		if responseIsError(resp) {
			t.Fatal(doResponseText(resp))
		}
	}
	if got := doValue(t, runDo(t, s, key, `return ws.global.get("counter");`)); got != float64(workers*increments) {
		t.Fatalf("lost increments: %v", got)
	}
}

func TestDoStateAuthorityMatrix(t *testing.T) {
	for _, tc := range []struct {
		name                                     string
		scope                                    toolRole
		companion                                string
		readOnly, phone, localWrite, globalWrite bool
	}{
		{name: "lead", scope: roleLead, localWrite: true, globalWrite: true},
		{name: "delegate", scope: roleDelegate, localWrite: true, globalWrite: true},
		{name: "read-only-lead", scope: roleLead, readOnly: true, localWrite: true},
		{name: "read-only-delegate", scope: roleDelegate, readOnly: true, localWrite: true},
		{name: "leaf", scope: roleLeaf, localWrite: true},
		{name: "companion-work", scope: roleLead, companion: CompanionRoleWork, localWrite: true},
		{name: "companion-body", scope: roleLead, companion: CompanionRoleBody},
		{name: "companion-body-phone", scope: roleLead, companion: CompanionRoleBody, phone: true},
		{name: "rig-studio", scope: roleLead, companion: CompanionRoleRigStudio},
		{name: "future-companion", scope: roleLead, companion: "future"},
		{name: "unknown-scope", scope: "future"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := boundDoTestServer(t)
			if tc.readOnly {
				t.Setenv(wsagent.EnvPermissionLevel, "read-only")
			}
			key, err := s.sessions.mintWithCompanionRole(s.root, tc.scope, "", "", tc.companion)
			if err != nil {
				t.Fatal(err)
			}
			caller := sessionEntry{root: s.root, scope: tc.scope, companionRole: tc.companion}
			if tc.phone {
				host := &testCompanionHost{}
				if _, _, err := host.store.PhonePickup(key); err != nil {
					t.Fatal(err)
				}
				s.companion = host
			}
			// Warm the session activity guard before measuring refused operations.
			known := tc.companion != "future" && tc.companion != CompanionRoleRigStudio && tc.scope != "future"
			if known {
				doValue(t, runDo(t, s, key, "return true;"))
			}
			diskBefore := doStateDiskSnapshot(t, s)
			bridge := &doStateBridge{server: s, callerKey: key, caller: caller}
			readable := tc.scope != "future" || tc.companion != ""
			want := wsdo.StateAuthority{LocalRead: readable, LocalWrite: tc.localWrite, GlobalRead: readable, GlobalWrite: tc.globalWrite}
			if got := bridge.Authority(); got != want {
				t.Fatalf("authority %+v != %+v", got, want)
			}
			// Each denied state call must refuse the whole program before an earlier
			// tool can run. Use the runner directly for unknown future MCP profiles too.
			for _, scope := range []string{"local", "global"} {
				writable := tc.localWrite
				if scope == "global" {
					writable = tc.globalWrite
				}
				for _, method := range []string{"set", "del", "clear", "get", "getWithRev", "keys", "update"} {
					write := method == "set" || method == "del" || method == "clear" || method == "update"
					if write && writable || !write && readable {
						continue
					}
					if scope == "global" && method == "clear" || scope == "local" && (method == "getWithRev" || method == "update") {
						continue
					}
					args := `"k"`
					if method == "set" {
						args += ",1"
					}
					if method == "update" {
						args += ", n => n + 1"
					}
					if method == "clear" {
						args = ""
					}
					invoked := 0
					result := wsdo.Run(context.Background(), wsdo.RunOptions{
						Code:        "ws.sentinel(); ws." + scope + "." + method + "(" + args + ");",
						StateBridge: bridge, ToolPaths: []string{"sentinel"},
						Invoke: func(context.Context, wsdo.CallRequest) wsdo.CallResult { invoked++; return wsdo.CallResult{} },
					})
					if !result.StaticRefused || invoked != 0 {
						t.Fatalf("%s.%s preflight: %+v, calls=%d", scope, method, result, invoked)
					}
				}
				// Exercise the host boundary directly, independently of Goja validation.
				if !writable {
					if _, err := bridge.Set(context.Background(), scope, "k", "1", nil); err == nil {
						t.Fatal("Set allowed")
					}
					if _, err := bridge.Delete(context.Background(), scope, "k", nil); err == nil {
						t.Fatal("Delete allowed")
					}
					if _, err := bridge.Clear(context.Background(), scope); err == nil {
						t.Fatal("Clear allowed")
					}
				}
				if !readable {
					if _, _, _, err := bridge.Get(context.Background(), scope, "k"); err == nil {
						t.Fatal("Get allowed")
					}
					if _, err := bridge.Keys(context.Background(), scope, ""); err == nil {
						t.Fatal("Keys allowed")
					}
				}
			}
			assertNoDoStateDB(t, s)
			// Drive known profiles through the actual dispatcher as well. Unknown
			// profiles have their own outer MCP gate, so their bridge is tested above.

			if known {
				for _, scope := range []string{"local", "global"} {
					writable := tc.localWrite
					if scope == "global" {
						writable = tc.globalWrite
					}
					resp := runDo(t, s, key, "ws."+scope+".set(\"k\", 1);")
					if responseIsError(resp) == writable {
						t.Fatalf("%s write=%t: %s", scope, writable, doResponseText(resp))
					}
					if !writable && !strings.Contains(doResponseText(resp), "state authority") {
						t.Fatal(doResponseText(resp))
					}
				}
			}
			if !tc.localWrite && !tc.globalWrite {
				assertNoDoStateDB(t, s)
				if diskAfter := doStateDiskSnapshot(t, s); !reflect.DeepEqual(diskBefore, diskAfter) {
					t.Fatalf("refused state calls changed persistent files:%s", doStateDiskDiff(diskBefore, diskAfter))
				}
			}
			// Permitted dynamic methods must reach the store with the proper scope.
			for _, scope := range []string{"local", "global"} {
				writable := tc.localWrite
				if scope == "global" {
					writable = tc.globalWrite
				}
				if writable {
					if _, err := bridge.Set(context.Background(), scope, "direct", "2", nil); err != nil {
						t.Fatal(err)
					}
				}
				if readable {
					if _, _, _, err := bridge.Get(context.Background(), scope, "direct"); err != nil {
						t.Fatal(err)
					}
					if _, err := bridge.Keys(context.Background(), scope, ""); err != nil {
						t.Fatal(err)
					}
					if known {
						doValue(t, runDo(t, s, key, "return [ws."+scope+".get(\"direct\") === undefined || ws."+scope+".get(\"direct\") === 2, ws."+scope+".keys()];"))
					}
				}
				if writable {
					if deleted, err := bridge.Delete(context.Background(), scope, "direct", nil); err != nil || !deleted {
						t.Fatalf("Delete: %t %v", deleted, err)
					}
					if _, err := bridge.Clear(context.Background(), scope); err != nil {
						t.Fatal(err)
					}
				}
			}
			if !tc.localWrite && !tc.globalWrite {
				assertNoDoStateDB(t, s)
				if diskAfterReads := doStateDiskSnapshot(t, s); !reflect.DeepEqual(diskBefore, diskAfterReads) {
					t.Fatalf("read-only companion state reads changed persistent files:%s", doStateDiskDiff(diskBefore, diskAfterReads))
				}
			}
		})
	}
}

func TestDoStateKeylessUnknownAndUnusedHaveNoDatabase(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	for _, callerKey := range []string{"", "forged-unknown-key"} {
		// A valid keyed tool in step 1 must not execute before unavailable state.
		resp := runDo(t, s, callerKey, fmt.Sprintf(`ws.todo.add({session_key:%q,key:"sentinel",title:"should not run"}); ws.local.set("x",1);`, key))
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "state storage is unavailable") {
			t.Fatal(doResponseText(resp))
		}
		record, ok := s.sessions.readState(key, partTodos)
		if !ok || len(record.Todos) != 0 {
			t.Fatal("preflight ran the earlier tool")
		}
		assertNoDoStateDB(t, s)
	}
	if got := doValue(t, runDo(t, s, key, "return 7;")); got != float64(7) {
		t.Fatal(got)
	}
	assertNoDoStateDB(t, s)
	if got := doValue(t, runDo(t, s, key, `return [ws.local.get("missing") === undefined, ws.global.keys().length];`)); !reflect.DeepEqual(got, []any{true, float64(0)}) {
		t.Fatalf("read-only probe on absent DB: %v", got)
	}
	assertNoDoStateDB(t, s)
	// Construction itself must not resolve a root or allocate any registry.
	bridge := &doStateBridge{server: s, callerKey: key, caller: sessionEntry{scope: roleLead}}
	if _, err := bridge.Set(context.Background(), "global", "x", "1", nil); err == nil {
		t.Fatal("empty root permitted")
	}
	assertNoDoStateDB(t, s)
	// A read on an absent DB followed by a write in the same script must succeed.
	if got := doValue(t, runDo(t, s, key, `const before = ws.local.get("later") === undefined; ws.local.set("later", 9); return [before, ws.local.get("later")];`)); !reflect.DeepEqual(got, []any{true, float64(9)}) {
		t.Fatalf("read-then-write transition: %v", got)
	}
}

func TestDoStateCallerRootIsolation(t *testing.T) {
	t.Parallel()
	s, parentKey := newParallelDoTestServer(t)
	rootB := t.TempDir()
	initGit(t, rootB)
	key, err := s.sessions.mint(rootB, roleLead, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	doValue(t, runDo(t, s, key, `return ws.global.set("descendant", 9);`))
	a, b := doStateProjectDir(t, s, s.root), doStateProjectDir(t, s, rootB)
	if a == b {
		t.Fatal("independent clones resolved to the same directory")
	}
	if _, err := os.Stat(filepath.Join(a, wsdostate.DBName)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("root A touched: %v", err)
	}
	store := s.doStateStores().Existing(b)
	if store == nil {
		t.Fatal("root B database not opened")
	}
	value, _, found, err := store.Get(context.Background(), "global", "global", "descendant")
	if err != nil || !found || value != "9" {
		t.Fatalf("root B: %s %t %v", value, found, err)
	}
}

func TestDoStateCASAndDynamicRevocation(t *testing.T) {
	s, key := doTestServer(t)
	bridge := &doStateBridge{server: s, callerKey: key, caller: sessionEntry{root: s.root, scope: roleLead}}
	rev, err := bridge.Set(context.Background(), "global", "x", "1", nil)
	if err != nil {
		t.Fatal(err)
	}
	stale := rev + 1
	if _, err := bridge.Set(context.Background(), "global", "x", "2", &stale); !errors.Is(err, wsdo.ErrStateCASConflict) {
		t.Fatal(err)
	}
	if _, err := bridge.Delete(context.Background(), "global", "x", &stale); !errors.Is(err, wsdo.ErrStateCASConflict) {
		t.Fatal(err)
	}
	// Authority is consulted on every operation, including an already-open bridge.
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	if bridge.Authority().GlobalWrite {
		t.Fatal("cached write authority")
	}
	if _, err := bridge.Set(context.Background(), "global", "x", "2", nil); err == nil {
		t.Fatal("revoked Set allowed")
	}
	if _, err := bridge.Delete(context.Background(), "global", "x", nil); err == nil {
		t.Fatal("revoked Delete allowed")
	}
	if _, err := bridge.Clear(context.Background(), "global"); err == nil {
		t.Fatal("revoked Clear allowed")
	}
	for _, write := range []bool{false, true} {
		if _, _, _, _, err := bridge.resolve("unknown", write); err == nil {
			t.Fatal("unknown scope permitted")
		}
	}
}

func TestServerCloseDoStateOwnership(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprint(shared), func(t *testing.T) {
			base, key := doTestServer(t)
			opts := ServerOptions{Root: base.root}
			var registry *wsdostate.DoStateStores
			if shared {
				registry = wsdostate.NewDoStateStores(wsdostate.Options{})
				defer registry.Close()
				opts.DoStates = registry
			}
			s := NewServerWithOptions(opts)
			doValue(t, runDo(t, s, key, `return ws.global.set("owned", true);`))
			registry = s.existingDoStateStores()
			dir := doStateProjectDir(t, s, s.root)
			held := registry.Existing(dir)
			s.Close()
			if shared {
				next := NewServerWithOptions(opts)
				defer next.Close()
				if got := doValue(t, runDo(t, next, key, `return ws.global.get("owned");`)); got != true {
					t.Fatal(got)
				}
				if registry.Existing(dir) != held {
					t.Fatal("shared held handle was replaced")
				}
				if err := registry.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := registry.GetOrOpen(dir); !errors.Is(err, wsdostate.ErrClosed) {
				t.Fatalf("registry remains open: %v", err)
			}
			if _, _, _, err := held.Get(context.Background(), "global", "global", "owned"); !errors.Is(err, wsdostate.ErrClosed) {
				t.Fatalf("held store remains open: %v", err)
			}
		})
	}
}

func TestDoStateLeavesMetadataUntouched(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	if wsmeta.SchemaVersion != 1 {
		t.Fatal("metadata schema changed")
	}
	doValue(t, runDo(t, s, key, `ws.local.set("x",1); return ws.global.set("x",2);`))
	cacheRoot, err := wsstate.CacheRoot(s.stateOptions())
	if err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(cacheRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Name() == "wsmeta.db" || entry.Name() == wsmeta.DBName {
			t.Errorf("state created metadata: %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Verify the actual wsmeta database (currently metadata.sqlite) as well
	// as the historical wsmeta.db name. Opening and closing the fixture fixes
	// schema v1 before state operations; an unchanged file proves no schema write.
	metaDir := filepath.Join(cacheRoot, "dashboard")
	meta, err := wsmeta.Open(metaDir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(metaDir, wsmeta.DBName)
	before, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	doValue(t, runDo(t, s, key, `ws.local.set("x",3); return ws.global.set("x",4);`))
	after, err := os.ReadFile(metaPath)
	if err != nil || string(before) != string(after) {
		t.Fatalf("metadata modified: %v", err)
	}
}

func TestDoStateCompanionBodyReadsExistingDBZeroWrites(t *testing.T) {
	t.Parallel()
	for _, phone := range []bool{false, true} {
		name := "base"
		if phone {
			name = "phone"
		}
		t.Run(name, func(t *testing.T) {
			seedSrv, _ := newParallelDoTestServer(t)
			bodyKey, err := seedSrv.sessions.mintWithCompanionRole(seedSrv.root, roleLead, "", "", CompanionRoleBody)
			if err != nil {
				t.Fatal(err)
			}
			dir := doStateProjectDir(t, seedSrv, seedSrv.root)
			seedStore, err := wsdostate.Open(dir, wsdostate.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := seedStore.Set(context.Background(), wsdostate.ScopeGlobal, wsdostate.ScopeGlobal, "shared", `{"step":3}`, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := seedStore.Set(context.Background(), wsdostate.ScopeLocal, bodyKey, "note", `"seeded"`, nil); err != nil {
				t.Fatal(err)
			}
			if err := seedStore.Close(); err != nil {
				t.Fatal(err)
			}
			seedSrv.Close()

			// Fresh server with no open do-state registry simulates post-restart read
			// while the daemon keeps sessions.db bound under its EXCLUSIVE handle.
			fresh := newBoundDoStateCallServer(t, seedSrv.root, seedSrv.environ())
			if phone {
				host := &testCompanionHost{}
				if _, _, err := host.store.PhonePickup(bodyKey); err != nil {
					t.Fatal(err)
				}
				fresh.companion = host
			}
			// Warm session activity touch before snapshotting disk state.
			doValue(t, runDo(t, fresh, bodyKey, "return true;"))
			diskBefore := doStateDiskSnapshot(t, fresh)

			got := doValue(t, runDo(t, fresh, bodyKey, `return [ws.global.get("shared"), ws.global.getWithRev("shared"), ws.global.keys(), ws.local.get("note"), ws.local.keys()];`)).([]any)
			want := []any{
				map[string]any{"step": float64(3)},
				map[string]any{"value": map[string]any{"step": float64(3)}, "rev": float64(1)},
				[]any{"shared"},
				"seeded",
				[]any{"note"},
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("companion-body read existing DB: got %#v want %#v", got, want)
			}
			if fresh.existingDoStateStores() != nil {
				t.Fatal("companion-body read allocated writable fallback registry")
			}
			dbPath := filepath.Join(dir, wsdostate.DBName)
			for _, suffix := range []string{"-wal", "-shm"} {
				if _, err := os.Stat(dbPath + suffix); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("companion-body read created %s: %v", suffix, err)
				}
			}
			if diskAfter := doStateDiskSnapshot(t, fresh); !reflect.DeepEqual(diskBefore, diskAfter) {
				t.Fatalf("companion-body read against existing DB modified persistent files:%s", doStateDiskDiff(diskBefore, diskAfter))
			}

			// Verify readable-but-unwritable existing DB path succeeds too.
			if runtime.GOOS != "windows" && os.Geteuid() != 0 {
				t.Cleanup(func() {
					_ = os.Chmod(dir, 0o700)
					_ = os.Chmod(dbPath, 0o600)
				})
				if err := os.Chmod(dbPath, 0o400); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Fatal(err)
				}
				locked := doValue(t, runDo(t, fresh, bodyKey, `return ws.global.get("shared");`))
				if !reflect.DeepEqual(locked, map[string]any{"step": float64(3)}) {
					t.Fatalf("unwritable path read: %#v", locked)
				}
				if err := os.Chmod(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dbPath, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// Verify live WAL writes from another open handle are visible without migrating.
			liveWriter, err := wsdostate.Open(dir, wsdostate.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer liveWriter.Close()
			if _, err := liveWriter.Set(context.Background(), wsdostate.ScopeGlobal, wsdostate.ScopeGlobal, "live", `99`, nil); err != nil {
				t.Fatal(err)
			}
			if v := doValue(t, runDo(t, fresh, bodyKey, `return ws.global.get("live");`)); v != float64(99) {
				t.Fatalf("live WAL read: %#v", v)
			}
			if fresh.existingDoStateStores() != nil {
				t.Fatal("companion-body live WAL read allocated writable fallback registry")
			}
		})
	}
}
