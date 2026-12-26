package wsagent

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsexec"
)

// prelaunch_probe_subprocess_test.go runs the production pre-launch probe
// (spawnHarnessVersionProbe) against this test binary as a fake agy: a
// cross-platform stand-in TestMain dispatches on an environment sentinel
// (never on argv, so a test that launches this binary as agy with
// --version and no sentinel never turns it into the stand-in). It also
// holds the test-binary-as-agy safety and probe-environment checks.

const (
	// preLaunchProbeStandinEnv selects the fake agy --version behaviour
	// (preLaunchProbeStandin); TestMain reads it before os.MkdirTemp.
	preLaunchProbeStandinEnv = "WSAGENT_PRELAUNCH_PROBE_STANDIN"
	// preLaunchProbeRecordEnv, when set, names a directory the stand-in
	// records its arguments and environment to.
	preLaunchProbeRecordEnv = "WSAGENT_PRELAUNCH_PROBE_RECORD"
	// preLaunchProbeStderrNoise is what the stand-in writes to stderr: a
	// version-shaped line the probe must never parse.
	preLaunchProbeStderrNoise = "agy 9.9.9\n"
)

// productionHarnessVersionProbe is defaultHarnessVersionProbe as the
// package initialised it, saved by TestMain before it installs the
// refusing stub.
var productionHarnessVersionProbe harnessVersionProbeFunc

// preLaunchProbeStandinMode is the stand-in mode the environment selects,
// "" when none. It reads the environment only, never the arguments.
func preLaunchProbeStandinMode(getenv func(string) string) string {
	return getenv(preLaunchProbeStandinEnv)
}

// preLaunchProbeStandin is the fake agy --version run by TestMain: it
// records its arguments and environment when asked, behaves as mode says,
// and exits without running any test.
func preLaunchProbeStandin(mode string) {
	if dir := os.Getenv(preLaunchProbeRecordEnv); dir != "" {
		if os.WriteFile(filepath.Join(dir, "args"), []byte(strings.Join(os.Args[1:], "\x00")), 0o644) != nil ||
			os.WriteFile(filepath.Join(dir, "env"), []byte(strings.Join(os.Environ(), "\n")), 0o644) != nil {
			os.Exit(4)
		}
	}
	_, _ = os.Stderr.WriteString(preLaunchProbeStderrNoise)
	switch mode {
	case "ok":
		_, _ = os.Stdout.WriteString("1.6.4\n")
	case "agy-prefix":
		_, _ = os.Stdout.WriteString("agy 1.6.4\n")
	case "stderr-only":
		_, _ = os.Stderr.WriteString("1.6.4\n")
	case "exit1":
		_, _ = os.Stdout.WriteString("1.6.4\n")
		os.Exit(1)
	case "stdin":
		// Returns only once its input ends: a probe that left stdin open
		// would hold it until the probe's timeout.
		n, _ := io.Copy(io.Discard, os.Stdin)
		if n != 0 {
			os.Exit(5)
		}
		_, _ = os.Stdout.WriteString("1.6.4\n")
	case "flood":
		_, _ = os.Stdout.WriteString(strings.Repeat("1.6.4\n", 2*preLaunchProbeOutputCap/6+1))
	default:
		os.Exit(3)
	}
	os.Exit(0)
}

// preLaunchStandinEnv is base with any inherited stand-in selection
// removed and mode (and record, when set) selected.
func preLaunchStandinEnv(base []string, mode, record string) []string {
	env := slices.DeleteFunc(slices.Clone(base), func(kv string) bool {
		return strings.HasPrefix(kv, preLaunchProbeStandinEnv+"=") || strings.HasPrefix(kv, preLaunchProbeRecordEnv+"=")
	})
	env = append(env, preLaunchProbeStandinEnv+"="+mode)
	if record != "" {
		env = append(env, preLaunchProbeRecordEnv+"="+record)
	}
	return env
}

func preLaunchTestExecutable(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// preLaunchRecorded reads the stand-in's recorded arguments and
// environment from dir.
func preLaunchRecorded(t *testing.T, dir string) ([]string, []string) {
	t.Helper()
	args, err := os.ReadFile(filepath.Join(dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	env, err := os.ReadFile(filepath.Join(dir, "env"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(string(args), "\x00"), strings.Split(string(env), "\n")
}

// (7958): the production probe runs a real subprocess with its stdin
// closed, keeps stdout only (stderr noise never parses), accepts exit 0
// only, and fails closed past its output cap.
func TestPreLaunchSubprocessProbeAgainstFakeAgy(t *testing.T) {
	t.Parallel()
	exe := preLaunchTestExecutable(t)
	cases := []struct {
		mode    string
		err     error
		version string // "" when the output must not parse
	}{
		{mode: "ok", version: "1.6.4"},
		{mode: "agy-prefix", version: "1.6.4"},
		{mode: "stdin", version: "1.6.4"},
		{mode: "stderr-only"},
		{mode: "exit1", err: errPreLaunchProbeFailed},
		{mode: "flood", err: errPreLaunchProbeOverflow},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			record := t.TempDir()
			out, err := spawnHarnessVersionProbe(context.Background(), exe, []string{"--version"}, preLaunchStandinEnv(os.Environ(), tc.mode, record))
			if tc.err != nil {
				if !errors.Is(err, tc.err) || out != "" {
					t.Fatalf("probe = (%q, %v), want error %v and no output", out, err, tc.err)
				}
			} else if err != nil {
				t.Fatalf("probe failed: %v", err)
			}
			if strings.Contains(out, strings.TrimSpace(preLaunchProbeStderrNoise)) {
				t.Fatalf("probe output carries stderr: %q", out)
			}
			if tc.err == nil {
				got, ok := parseAgyProbeVersion(out)
				if got != tc.version || ok != (tc.version != "") {
					t.Fatalf("parseAgyProbeVersion(%q) = %q, %v; want %q", out, got, ok, tc.version)
				}
			}
			args, _ := preLaunchRecorded(t, record)
			if !slices.Equal(args, []string{"--version"}) {
				t.Fatalf("fake agy argv = %q, want [--version]", args)
			}
		})
	}
}

// A probe whose context has already ended reports the context's error and
// keeps no output.
func TestPreLaunchSubprocessProbeCancelledContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := spawnHarnessVersionProbe(ctx, preLaunchTestExecutable(t), []string{"--version"}, preLaunchStandinEnv(os.Environ(), "stdin", ""))
	if !errors.Is(err, context.Canceled) || out != "" {
		t.Fatalf("cancelled probe = (%q, %v), want context.Canceled", out, err)
	}
}

// preLaunchSpawnCounter wraps the production probe, adding extra to the
// environment the runner computed, and counts and keeps what it ran.
type preLaunchSpawnCounter struct {
	extra []string
	mu    sync.Mutex
	calls int
	env   []string
}

func (s *preLaunchSpawnCounter) run(ctx context.Context, prog string, argv, env []string) (string, error) {
	s.mu.Lock()
	s.calls++
	s.env = slices.Clone(env)
	s.mu.Unlock()
	return spawnHarnessVersionProbe(ctx, prog, argv, append(slices.Clone(env), s.extra...))
}

func (s *preLaunchSpawnCounter) snapshot() (int, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, slices.Clone(s.env)
}

// newPreLaunchCommandHarness is newPreLaunchFixture for an agy launched
// from command (a fresh fake agy when "") with the shipped binary metadata,
// so the resolver's child environment adjusts for it, and probe (nil: the
// runner's default) injected as Options.probeHarnessVersion.
func newPreLaunchCommandHarness(t *testing.T, command string, probe harnessVersionProbeFunc) *leadHarness {
	t.Helper()
	h, _ := newPreLaunchFixture(t, command, true, probe)
	requirePreLaunchProbeable(t, h)
	return h
}

// (7958) end to end: a cold agy start whose launch command is this test
// binary runs the real probe with the environment the runner computed (the
// sentinel added by the seam), keeps 1.6.4 for the binary's fingerprint,
// and starts under the cutover; the next start spawns nothing.
func TestPreLaunchSubprocessColdStartStoresProbedVersion(t *testing.T) {
	t.Parallel()
	exe := preLaunchTestExecutable(t)
	record := t.TempDir()
	spawn := &preLaunchSpawnCounter{extra: []string{preLaunchProbeStandinEnv + "=ok", preLaunchProbeRecordEnv + "=" + record}}
	h := newPreLaunchCommandHarness(t, exe, spawn.run)
	fp := h.harnessBinary(BackendAgy)
	if !preLaunchDecide(h, "pl-sub") {
		t.Fatalf("cold start under a real 1.6.4 probe kept native tools; log: %s", h.log.String())
	}
	want := []harnessSeen{{Backend: BackendAgy, Version: "1.6.4", Binary: fp}}
	if got := agyLines(storedPreLaunchVersions(t, h.dir)); !slices.Equal(got, want) {
		t.Fatalf("stored = %+v, want %+v", got, want)
	}
	args, env := preLaunchRecorded(t, record)
	if !slices.Equal(args, []string{"--version"}) {
		t.Fatalf("fake agy argv = %q", args)
	}
	// The child ran under the resolver's child environment: the launch
	// binary's directory leads PATH (an explicit Command resolves that way).
	if path := envValue(env, "PATH"); !strings.HasPrefix(path, filepath.Dir(exe)+string(os.PathListSeparator)) {
		t.Fatalf("fake agy PATH = %q, want %q first", path, filepath.Dir(exe))
	}
	if !preLaunchDecide(h, "pl-sub") {
		t.Fatal("the next start lost the cutover")
	}
	if n, _ := spawn.snapshot(); n != 1 {
		t.Fatalf("probe spawns = %d, want 1", n)
	}
}

// (7966): TestMain's stub replaces a default that is the production
// spawner: the package's own initialiser never disables the probe.
func TestPreLaunchProductionDefaultProbeIsTheSpawner(t *testing.T) {
	t.Parallel()
	if productionHarnessVersionProbe == nil {
		t.Fatal("TestMain did not save the production default probe")
	}
	if got, want := reflect.ValueOf(productionHarnessVersionProbe).Pointer(), reflect.ValueOf(spawnHarnessVersionProbe).Pointer(); got != want {
		t.Fatalf("production default probe is %#x, want spawnHarnessVersionProbe %#x", got, want)
	}
}

// (7966): an agy registration launching this test binary with no
// probe seam runs the package's TestMain default, which spawns nothing: the
// start keeps native tools exactly as before the probe existed (no version
// reported), nothing is stored, and the failure is the stub's.
func TestPreLaunchTestBinaryAsAgyNeverSpawnsUnderDefaultProbe(t *testing.T) {
	t.Parallel()
	exe := preLaunchTestExecutable(t)
	// The default is the stub: called with this binary it answers at once
	// with its own error rather than the spawned binary's exit status.
	if out, err := defaultHarnessVersionProbe(context.Background(), exe, []string{"--version"}, preLaunchStandinEnv(os.Environ(), "ok", "")); err == nil || out != "" || !strings.Contains(err.Error(), "disabled in tests") {
		t.Fatalf("default probe = (%q, %v), want the TestMain stub's refusal", out, err)
	}
	h := newPreLaunchCommandHarness(t, exe, nil)
	fp := h.harnessBinary(BackendAgy)
	if preLaunchDecide(h, "pl-default") {
		t.Fatal("a test-binary agy started under the cutover with no probe seam")
	}
	if got := agyLines(storedPreLaunchVersions(t, h.dir)); len(got) != 0 {
		t.Fatalf("the default probe stored %+v", got)
	}
	if got := h.runner.harnessVersion(BackendAgy); got.Version != "" {
		t.Fatalf("stored version = %+v", got)
	}
	if log := h.log.String(); !strings.Contains(log, "pre-launch version probe of "+fp+" failed") {
		t.Fatalf("log lacks the default probe's failure: %s", log)
	}
	// Seeding the version the binary would report restores the pre-probe
	// expectation of a reported binary: on, with no probe at all.
	h.runner.noteHarnessVersion(BackendAgy, "1.6.4", fp)
	if !preLaunchDecide(h, "pl-default") {
		t.Fatalf("a reported test-binary agy kept native tools; log: %s", h.log.String())
	}
}

// (7966): TestMain selects the probe stand-in from the environment
// alone, before it allocates the per-run home directory, and the stand-in
// never consults its arguments; so argv --version without the sentinel is
// never the stand-in, and the sentinel run allocates (leaks) nothing.
func TestPreLaunchProbeStandinIsEnvironmentGated(t *testing.T) {
	t.Parallel()
	if mode := preLaunchProbeStandinMode(func(string) string { return "" }); mode != "" {
		t.Fatalf("stand-in mode without the sentinel = %q", mode)
	}
	if mode := preLaunchProbeStandinMode(func(k string) string {
		if k == preLaunchProbeStandinEnv {
			return "ok"
		}
		return ""
	}); mode != "ok" {
		t.Fatalf("stand-in mode with the sentinel = %q", mode)
	}
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, name := range []string{"standin_test.go", "prelaunch_probe_subprocess_test.go"} {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = f
	}
	funcNamed := func(f *ast.File, name string) *ast.FuncDecl {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == name && fd.Recv == nil {
				return fd
			}
		}
		t.Fatalf("no func %s", name)
		return nil
	}
	testMain := funcNamed(files["standin_test.go"], "TestMain")
	var gate, mkdir token.Pos
	ast.Inspect(testMain, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			if fn.Name == "preLaunchProbeStandinMode" && gate == token.NoPos {
				if len(call.Args) != 1 || !preLaunchIsSelector(call.Args[0], "os", "Getenv") {
					t.Errorf("TestMain selects the stand-in from the arguments at %s, want os.Getenv", preLaunchArgPositions(fset, call.Args))
				}
				gate = call.Pos()
			}
		case *ast.SelectorExpr:
			// The per-run home (and its stale-home $TMPDIR sweep) comes from
			// wstestutil.NewSuiteHome; a raw os.MkdirTemp counts as well.
			if (preLaunchIsSelector(fn, "wstestutil", "NewSuiteHome") || preLaunchIsSelector(fn, "os", "MkdirTemp")) && mkdir == token.NoPos {
				mkdir = call.Pos()
			}
		}
		return true
	})
	if gate == token.NoPos || mkdir == token.NoPos || gate > mkdir {
		t.Fatalf("TestMain stand-in gate at %v, home allocation at %v: want the gate first", fset.Position(gate), fset.Position(mkdir))
	}
	for _, name := range []string{"preLaunchProbeStandinMode", "preLaunchProbeStandin"} {
		fd := funcNamed(files["prelaunch_probe_subprocess_test.go"], name)
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && preLaunchIsSelector(sel, "os", "Args") && name == "preLaunchProbeStandinMode" {
				t.Errorf("%s reads os.Args", name)
			}
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil && strings.Contains(s, "version") && strings.HasPrefix(s, "-") {
					t.Errorf("%s dispatches on the argument %q", name, s)
				}
			}
			return true
		})
	}
}

// preLaunchIsSelector reports whether e is the selector pkg.name.
func preLaunchIsSelector(e ast.Expr, pkg, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

// preLaunchArgPositions lists the source positions of exprs.
func preLaunchArgPositions(fset *token.FileSet, exprs []ast.Expr) string {
	var parts []string
	for _, e := range exprs {
		parts = append(parts, fset.Position(e.Pos()).String())
	}
	return strings.Join(parts, ", ")
}

// (7967): the probe's environment is the runner's daemon
// environment with the resolver's child adjustment for the launch, and
// never the start's own environment, its ws-mcp token, or a stand-in
// trigger the test did not inject.
func TestPreLaunchProbeEnvironmentComesFromTheResolver(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var gotProg string
	var gotEnv []string
	probe := func(_ context.Context, prog string, _, env []string) (string, error) {
		mu.Lock()
		gotProg, gotEnv = prog, slices.Clone(env)
		mu.Unlock()
		return "1.6.4\n", nil
	}
	h := newPreLaunchCommandHarness(t, "", probe)
	bin := preLaunchBinary(h)
	if envValue(h.runner.environ(), preLaunchProbeStandinEnv) != "" {
		t.Fatal("the runner's daemon environment carries the probe stand-in sentinel")
	}

	c := &conv{r: h.runner, rec: Record{ReplyID: "pl-env", Backend: BackendAgy, Root: h.root, Lead: true}}
	const specOnly = "WSAGENT_PRELAUNCH_SPEC_ONLY"
	spec := &StartSpec{
		MCPSession: &MCPSession{Token: "tok-pl-env-secret"},
		Env:        []string{agyWorkerTestEnv + "=/leak/acp.jsonl", specOnly + "=1", "PATH=/spec/bin"},
	}
	c.decideExecCutover(c.rec, Profile{}, spec, map[string]string{specOnly: "mcp"})
	if !spec.ExecCutover {
		t.Fatalf("probed start kept native tools; log: %s", h.log.String())
	}
	mu.Lock()
	prog, env := gotProg, gotEnv
	mu.Unlock()
	if prog != bin {
		t.Fatalf("probe prog = %q, want %q", prog, bin)
	}
	launch := harnessLaunchFor(h.opts.Backends[BackendAgy], h.opts.lookPath, h.opts.binaryResolver)
	if launch.res.Source != wsexec.BinarySourceExplicit {
		t.Fatalf("fixture launch source = %q, want an explicit binary the resolver adjusts for", launch.res.Source)
	}
	if want := harnessBinaryEnvironmentFor(slices.Clone(leadDaemonEnv), launch.res, h.opts.binaryResolver); !slices.Equal(env, want) {
		t.Fatalf("probe env = %q, want the resolver's child env %q", env, want)
	}
	// The adjustment is real: the explicit command's directory leads PATH
	// ahead of the daemon's own.
	path := strings.Split(envValue(env, "PATH"), string(os.PathListSeparator))
	if len(path) < 2 || path[0] != filepath.Dir(bin) || path[len(path)-1] != "/bin" {
		t.Fatalf("probe PATH = %q, want %q ahead of the daemon's /bin", path, filepath.Dir(bin))
	}
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if key == agyWorkerTestEnv || key == specOnly || key == preLaunchProbeStandinEnv || key == preLaunchProbeRecordEnv || key == standinOutEnv || strings.Contains(kv, "tok-pl-env-secret") || strings.Contains(kv, "/spec/bin") {
			t.Fatalf("probe env leaks %q", kv)
		}
	}
}
