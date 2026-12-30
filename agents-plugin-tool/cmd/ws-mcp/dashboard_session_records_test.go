package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
	_ "modernc.org/sqlite"
)

// Observe pointer identity without adding a production accessor for a private
// store binding. All observed constructors finish before their stores are read.
func sessionRecordsPointer(v reflect.Value) uintptr {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v.FieldByName("records").Pointer()
}

func sessionRecordCacheState(records *mcp.SessionRecordCaches) (bound, closed, hasDB bool, boundRoot string) {
	v := reflect.ValueOf(records).Elem()
	return v.FieldByName("sessionBound").Bool(),
		v.FieldByName("sessionClosed").Bool(),
		!v.FieldByName("sessionDB").IsNil(),
		v.FieldByName("boundRoot").String()
}

func serverSessionRecords(server *mcp.Server) uintptr {
	return sessionRecordsPointer(reflect.ValueOf(server).Elem().FieldByName("sessions"))
}

type observedSessionNudges struct {
	inner     *mcp.WhiteboardNudges
	refreshed chan struct{}
	once      sync.Once
}

func (o *observedSessionNudges) Start() { o.inner.Start() }
func (o *observedSessionNudges) Close() { o.inner.Close() }
func (o *observedSessionNudges) RefreshSessions() {
	o.inner.RefreshSessions()
	o.once.Do(func() { close(o.refreshed) })
}

func TestDaemonSessionRecordsEndpointWiring(t *testing.T) {
	cacheRoot := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", cacheRoot)
	t.Setenv("WS_CONFIG_HOME", wstestutil.CanonicalTempDir(t))
	dir := filepath.Join(cacheRoot, "dashboard")

	nilRecords, nilSrc := newDaemonSessionRecords(nil)
	nilWant := reflect.ValueOf(nilRecords).Pointer()
	if got := sessionRecordsPointer(reflect.ValueOf(nilSrc).Elem().FieldByName("store")); got != nilWant {
		t.Fatalf("nil-boards source cache = %x, want %x", got, nilWant)
	}
	_ = nilRecords.Close()

	boards := mcp.NewWhiteboardStores(dir, io.Discard)
	records, src := newDaemonSessionRecords(boards)
	wstestutil.CloseBeforeTempDir(t, func() error {
		return errors.Join(boards.Close(), records.Close())
	})
	want := reflect.ValueOf(records).Pointer()
	if got := sessionRecordsPointer(reflect.ValueOf(boards)); got != want {
		t.Fatalf("boards cache = %x, want %x", got, want)
	}
	if got := sessionRecordsPointer(reflect.ValueOf(src).Elem().FieldByName("store")); got != want {
		t.Fatalf("source cache = %x, want %x", got, want)
	}
	host := &proxyHost{sessionRecords: records, boards: boards, logw: io.Discard}
	session, err := host.Accept(wsdashboard.ProxyHello{Mode: wsdashboard.ProxyModeMCP, Cwd: t.TempDir(), Env: map[string]string{"WS_CACHE_HOME": os.Getenv("WS_CACHE_HOME"), "WS_CONFIG_HOME": os.Getenv("WS_CONFIG_HOME")}})
	if err != nil {
		t.Fatal(err)
	}
	proxy := session.(*proxyMCPSession).server
	t.Cleanup(proxy.Close)
	if reflect.ValueOf(proxy).Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("proxy lost daemon endpoint")
	}
	if got := serverSessionRecords(proxy); got != want {
		t.Fatalf("proxy cache = %x", got)
	}
	cli := (&hostedCLI{host: host, env: []string{}, stderr: io.Discard}).server(t.TempDir())
	t.Cleanup(cli.Close)
	if reflect.ValueOf(cli).Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("CLI lost daemon endpoint")
	}
	if got := serverSessionRecords(cli); got != want {
		t.Fatalf("CLI cache = %x", got)
	}

	_, _, mini := startMiniWiringFixtureWithOptions(t, t.TempDir(), func(_ *wsagent.Runner, wiring *miniChatWiring) {
		wiring.host.sessionRecords = records
	})
	if reflect.ValueOf(mini.catalogServer).Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("mini lost daemon endpoint")
	}
	if got := serverSessionRecords(mini.catalogServer); got != want {
		t.Fatalf("mini cache = %x", got)
	}

	runner := newAgentRunnerWithHooks(dir, io.Discard, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, companionRunnerHooks{sessionRecords: records, endpoint: host.endpoint}, nil, boards, nil, nil, nil, nil, nil)
	t.Cleanup(runner.Close)
	opts := reflect.ValueOf(runner).Elem().FieldByName("opts")
	if got := sessionRecordsPointer(opts.FieldByName("LeadKeys").Elem().Elem().FieldByName("store")); got != want {
		t.Fatalf("agent keys cache = %x", got)
	}
	mail := opts.FieldByName("Mail").Elem().Elem().FieldByName("server")
	if mail.Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("lead mail lost daemon endpoint")
	}
	if got := sessionRecordsPointer(mail.Elem().FieldByName("sessions")); got != want {
		t.Fatalf("lead mail cache = %x", got)
	}

	nudges := mcp.NewWhiteboardNudges(dir, nil, io.Discard, boards)
	nudges.ShareSessionRecords(records)
	t.Cleanup(nudges.Close)
	if got := sessionRecordsPointer(reflect.ValueOf(nudges)); got != want {
		t.Fatalf("nudge cache = %x", got)
	}
	unshared := mcp.NewServerWithOptions(mcp.ServerOptions{Env: []string{}})
	t.Cleanup(unshared.Close)
	if !reflect.ValueOf(unshared).Elem().FieldByName("endpoint").IsNil() {
		t.Fatal("unshared server received daemon endpoint")
	}
	if got := serverSessionRecords(unshared); got != 0 {
		t.Fatalf("unshared server unexpectedly shared: %x", got)
	}
}

// assertRenderCaptureRouting pins the structure that gives every hosted render
// the daemon captures, without counting how many callbacks exist.
func assertRenderCaptureRouting(t *testing.T, source string) {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "dashboard_runner.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	callTo := func(e ast.Expr, name string) *ast.CallExpr {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return nil
		}
		if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != name {
			return nil
		}
		return call
	}
	isRestoreBundle := func(name string) bool {
		return name == "renderHostedRestoreBundle" || name == "renderWorkerRestoreBundle"
	}
	// exposed returns the render wrapped by withPrepareExposure, or nil.
	exposed := func(e ast.Expr) ast.Expr {
		call := callTo(e, "withPrepareExposure")
		if call == nil || len(call.Args) != 2 || types.ExprString(call.Args[1]) != "exposure" {
			return nil
		}
		return call.Args[0]
	}

	closures := map[string][]*ast.FuncLit{}
	uses, calls := map[string]int{}, map[string]int{}
	withExposure := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			uses[n.Name]++
		case *ast.AssignStmt:
			for i, lhs := range n.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && i < len(n.Rhs) {
					if lit, ok := n.Rhs[i].(*ast.FuncLit); ok {
						closures[id.Name] = append(closures[id.Name], lit)
					}
				}
			}
		case *ast.CompositeLit:
			if n.Type != nil && types.ExprString(n.Type) == "mcp.HostedRender" {
				t.Error("a hosted render is built without the shared capture")
			}
		case *ast.CallExpr:
			id, ok := n.Fun.(*ast.Ident)
			if !ok {
				return true
			}
			calls[id.Name]++
			if !isRestoreBundle(id.Name) || len(n.Args) == 0 {
				return true
			}
			render := n.Args[0]
			if inner := exposed(render); inner != nil {
				render = inner
			}
			if types.ExprString(render) != "restoreRender(backend, key, cause)" {
				t.Errorf("%s bypasses restoreRender's shared capture: %s", id.Name, types.ExprString(n.Args[0]))
			}
		case *ast.KeyValueExpr:
			key, ok := n.Key.(*ast.Ident)
			if !ok || !strings.HasSuffix(key.Name, "WithExposure") {
				return true
			}
			withExposure[key.Name] = true
			lit, ok := n.Value.(*ast.FuncLit)
			if !ok {
				t.Errorf("%s is not an inline callback", key.Name)
				return true
			}
			returns := 0
			ast.Inspect(lit.Body, func(n ast.Node) bool {
				ret, ok := n.(*ast.ReturnStmt)
				if !ok {
					return true
				}
				returns++
				var inner ast.Expr
				want := "withConversation(render(backends[backend]), key)"
				if len(ret.Results) == 1 {
					if call, ok := ret.Results[0].(*ast.CallExpr); ok && len(call.Args) > 0 {
						inner = exposed(call.Args[0])
						if isRestoreBundle(types.ExprString(call.Fun)) {
							want = "restoreRender(backend, key, cause)"
						}
					}
				}
				if inner == nil || types.ExprString(inner) != want {
					t.Errorf("%s does not wrap %s with withPrepareExposure", key.Name, want)
				}
				return true
			})
			if returns == 0 {
				t.Errorf("%s returns no render", key.Name)
			}
		}
		return true
	})

	if len(closures["render"]) != 1 || len(closures["restoreRender"]) != 1 {
		t.Fatal("shared render helpers are not each defined exactly once")
	}
	// Every mention of the bundle renderers must be a direct call, so none can
	// be aliased around the argument check above.
	for _, name := range []string{"renderHostedRestoreBundle", "renderWorkerRestoreBundle"} {
		if calls[name] == 0 || uses[name] != calls[name] {
			t.Errorf("%s: %d uses, %d direct calls", name, uses[name], calls[name])
		}
	}
	contains := func(lit *ast.FuncLit, want string) bool {
		found := false
		ast.Inspect(lit.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && types.ExprString(call) == want {
				found = true
			}
			return !found
		})
		return found
	}
	if calls["hostedRender"] != 1 || uses["hostedRender"] != 1 ||
		!contains(closures["render"][0], "hostedRender(reg, boards, runner)") {
		t.Error("hostedRender must be called only once, inside the shared render helper")
	}
	if !contains(closures["restoreRender"][0], "render(backends[backend])") {
		t.Error("restoreRender bypasses the shared render capture")
	}
	for _, name := range []string{"LeadManualWithExposure", "WorkerRestoreBundleWithExposure", "RestoreBundleWithExposure"} {
		if !withExposure[name] {
			t.Errorf("%s callback is missing", name)
		}
	}
}

// Render callbacks run only when a conversation launches. Pin their capture
// alongside the runtime constructor checks above, without launching harnesses.
func TestDaemonSessionRecordsRenderAndStandaloneConstruction(t *testing.T) {
	runner, err := os.ReadFile("dashboard_runner.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(runner)
	if !strings.Contains(source, "r.Endpoint = companion.endpoint") {
		t.Fatal("render lost daemon endpoint")
	}
	if !strings.Contains(source, "r.SessionRecords = companion.sessionRecords") {
		t.Fatal("render lost daemon cache")
	}
	assertRenderCaptureRouting(t, source)
	// The workflow-mode manual callback uses the same render() capture as its
	// siblings, taking the captured workflow mode through it.
	if !strings.Contains(source, "LeadManualWithMode: func(backend, dir, key string, mode wsflowmode.ModeID)") {
		t.Fatal("lead manual callback lost its captured workflow mode")
	}
	if !strings.Contains(source, "return renderLeadManualWithMode(withConversation(render(backends[backend]), key), dir, key, mode)") {
		t.Fatal("mode-aware lead manual bypasses the shared capture or drops the captured mode")
	}
	if !strings.Contains(source, "return renderHostedLeadStartState(render(backends[backend]), dir, key)") {
		t.Fatal("first-turn renderer bypasses the backend's shared capture")
	}
	startHook, err := os.ReadFile("agent_lead_start.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"hostedRenderEnv(dir)", "mcp.RenderHostedLeadStartState(env, dir, render, key)", "Delivered: state.Delivered"} {
		if !strings.Contains(string(startHook), required) {
			t.Fatalf("first-turn hook lost %q", required)
		}
	}
	startRenderer, err := os.ReadFile("../../internal/mcp/hosted_lead_start.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(startRenderer), "hostedRenderServer(env, root, render, key, true)") {
		t.Fatal("first-turn renderer bypasses the shared render server")
	}
	f, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "mcp" && (sel.Sel.Name == "NewServerWithOptions" || sel.Sel.Name == "NewServer") {
			t.Errorf("main.go unexpectedly constructs %s outside daemon host", sel.Sel.Name)
		}
		return true
	})
}

func TestDaemonSessionRecordsLazyConstructorsAndBindAfterLock(t *testing.T) {
	cacheRoot := wstestutil.CanonicalTempDir(t)
	configRoot := wstestutil.CanonicalTempDir(t)
	home := wstestutil.CanonicalTempDir(t)
	projectRoot := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", cacheRoot)
	t.Setenv("WS_CONFIG_HOME", configRoot)
	t.Setenv("HOME", home)

	dir := filepath.Join(cacheRoot, "dashboard")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyKey := "legacy-lead-01"
	legacyKeyDir := filepath.Join(cacheRoot, "sessions", legacyKey)
	if err := os.MkdirAll(legacyKeyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rawKey, err := json.Marshal(struct {
		SchemaVersion int    `json:"schema_version"`
		Root          string `json:"root"`
		Scope         string `json:"scope"`
	}{
		SchemaVersion: 1,
		Root:          projectRoot,
		Scope:         "lead",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyKeyDir, "key.json"), rawKey, 0o600); err != nil {
		t.Fatal(err)
	}

	boards := mcp.NewWhiteboardStores(dir, io.Discard)
	records, sessions, readers := newDaemonReaders(boards)
	nudges := mcp.NewWhiteboardNudges(dir, nil, io.Discard, boards)
	readers.bindNudges(nudges, records, dir)
	runner := newAgentRunnerWithHooks(dir, io.Discard, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, readers.runnerHooks(records, companionRunnerHooks{}), nil, boards, nil, nil, nil, nil, sessions.Notes)
	host := &proxyHost{sessionRecords: records, boards: boards, dir: dir, agents: runner, logw: io.Discard}
	wstestutil.CloseBeforeTempDir(t, func() error {
		runner.Close()
		nudges.Close()
		return errors.Join(boards.Close(), records.Close())
	})

	want := reflect.ValueOf(records).Pointer()
	if got := sessionRecordsPointer(reflect.ValueOf(boards)); got != want {
		t.Fatalf("boards records = %x, want %x", got, want)
	}
	if got := sessionRecordsPointer(reflect.ValueOf(sessions).Elem().FieldByName("store")); got != want {
		t.Fatalf("sessions records = %x, want %x", got, want)
	}
	if got := sessionRecordsPointer(reflect.ValueOf(nudges)); got != want {
		t.Fatalf("nudges records = %x, want %x", got, want)
	}
	if got := sessionRecordsPointer(reflect.ValueOf(runner).Elem().FieldByName("opts").FieldByName("LeadKeys").Elem().Elem().FieldByName("store")); got != want {
		t.Fatalf("runner LeadKeys records = %x, want %x", got, want)
	}
	if got := reflect.ValueOf(host).Elem().FieldByName("sessionRecords").Pointer(); got != want {
		t.Fatalf("proxyHost sessionRecords = %x, want %x", got, want)
	}

	dbPath := filepath.Join(cacheRoot, "sessions.db")
	if _, statErr := os.Stat(dbPath); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("lazy constructors created sessions.db before lock: err=%v", statErr)
	}
	if bound, closed, hasDB, _ := sessionRecordCacheState(records); bound || closed || hasDB {
		t.Fatalf("records bound eagerly before lock: bound=%v closed=%v hasDB=%v", bound, closed, hasDB)
	}

	lockPath := filepath.Join(dir, "dashboard.lock")
	holder := flock.New(lockPath)
	locked, err := holder.TryLock()
	if err != nil || !locked {
		t.Fatalf("acquire dashboard.lock: locked=%v err=%v", locked, err)
	}
	_, err = wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:         dir,
		Home:        home,
		Port:        0,
		Version:     version,
		Sessions:    sessions,
		SessionKeys: records,
		Worktrees:   sessions,
		LeadNudges:  nudges,
		LockWait:    20 * time.Millisecond,
	})
	_ = holder.Unlock()
	if !errors.Is(err, wsdashboard.ErrLocked) {
		t.Fatalf("StartDaemon while lock held = %v, want ErrLocked", err)
	}
	if _, statErr := os.Stat(dbPath); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("sessions.db created despite ErrLocked: err=%v", statErr)
	}
	if bound, closed, hasDB, _ := sessionRecordCacheState(records); bound || closed || hasDB {
		t.Fatalf("records bound despite ErrLocked: bound=%v closed=%v hasDB=%v", bound, closed, hasDB)
	}

	obs := &observedSessionNudges{inner: nudges, refreshed: make(chan struct{})}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:         dir,
		Home:        home,
		Port:        0,
		Version:     version,
		Sessions:    sessions,
		SessionKeys: records,
		Worktrees:   sessions,
		LeadNudges:  obs,
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	wstestutil.CloseBeforeTempDir(t, func() error {
		d.Close()
		wstestutil.WaitSignal(t, "daemon stopped in cleanup", d.Done())
		return nil
	})

	if _, statErr := os.Stat(dbPath); statErr != nil {
		t.Fatalf("sessions.db missing after StartDaemon under lock: %v", statErr)
	}
	if bound, closed, hasDB, boundRoot := sessionRecordCacheState(records); !bound || closed || !hasDB || boundRoot != cacheRoot {
		t.Fatalf("unexpected bound state after StartDaemon: bound=%v closed=%v hasDB=%v root=%q (want %q)", bound, closed, hasDB, boundRoot, cacheRoot)
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	info, err := wsdashboard.Health(ctx, client, d.Endpoint())
	if err != nil {
		t.Fatalf("/health failed after binding SessionKeys: %v", err)
	}
	if info.PID != os.Getpid() {
		t.Fatalf("/health pid = %d, want %d", info.PID, os.Getpid())
	}

	wstestutil.WaitSignal(t, "post-Serve legacy import refreshed nudges", obs.refreshed)

	d.Close()
	wstestutil.WaitSignal(t, "daemon closed and unlocked", d.Done())
	if bound, closed, hasDB, _ := sessionRecordCacheState(records); !bound || !closed || hasDB {
		t.Fatalf("unexpected state after Daemon.Close: bound=%v closed=%v hasDB=%v", bound, closed, hasDB)
	}
	probe := flock.New(lockPath)
	ok, err := probe.TryLock()
	if err != nil || !ok {
		t.Fatalf("dashboard.lock not released after Close: ok=%v err=%v", ok, err)
	}
	_ = probe.Unlock()

	db, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
	if err != nil {
		t.Fatalf("open sessions.db after close: %v", err)
	}
	defer db.Close()

	var complete string
	if err := db.QueryRow(`SELECT value FROM session_meta WHERE key = 'import_complete'`).Scan(&complete); err != nil {
		t.Fatalf("read import_complete: %v", err)
	}
	if complete != "1" {
		t.Fatalf("import_complete = %q, want 1", complete)
	}
	var scope, root string
	if err := db.QueryRow(`SELECT scope, root FROM sessions WHERE key = ?`, legacyKey).Scan(&scope, &root); err != nil {
		t.Fatalf("query imported legacy key: %v", err)
	}
	if scope != "lead" || root != projectRoot {
		t.Fatalf("imported key = (%q, %q), want (lead, %q)", scope, root, projectRoot)
	}
}

func TestDaemonSessionRecordsBindFailureSurfaces(t *testing.T) {
	cacheRoot := wstestutil.CanonicalTempDir(t)
	configRoot := wstestutil.CanonicalTempDir(t)
	home := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", cacheRoot)
	t.Setenv("WS_CONFIG_HOME", configRoot)
	t.Setenv("HOME", home)

	dir := filepath.Join(cacheRoot, "dashboard")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-create sessions.db as a directory so BindSessions fails under lock.
	if err := os.MkdirAll(filepath.Join(cacheRoot, "sessions.db"), 0o755); err != nil {
		t.Fatal(err)
	}

	boards := mcp.NewWhiteboardStores(dir, io.Discard)
	records, sessions, readers := newDaemonReaders(boards)
	nudges := mcp.NewWhiteboardNudges(dir, nil, io.Discard, boards)
	readers.bindNudges(nudges, records, dir)
	wstestutil.CloseBeforeTempDir(t, func() error {
		nudges.Close()
		return errors.Join(boards.Close(), records.Close())
	})

	_, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:         dir,
		Home:        home,
		Port:        0,
		Version:     version,
		Sessions:    sessions,
		SessionKeys: records,
		Worktrees:   sessions,
		LeadNudges:  nudges,
	})
	if err == nil || !strings.Contains(err.Error(), "bind session store") {
		t.Fatalf("StartDaemon err = %v, want bind session store error", err)
	}
	if bound, closed, hasDB, _ := sessionRecordCacheState(records); bound || closed || hasDB {
		t.Fatalf("records mutated after bind failure: bound=%v closed=%v hasDB=%v", bound, closed, hasDB)
	}
	probe := flock.New(filepath.Join(dir, "dashboard.lock"))
	ok, err := probe.TryLock()
	if err != nil || !ok {
		t.Fatalf("dashboard.lock not released after bind failure: ok=%v err=%v", ok, err)
	}
	_ = probe.Unlock()
	if err := records.Close(); err != nil {
		t.Fatalf("records.Close after bind failure: %v", err)
	}
}
