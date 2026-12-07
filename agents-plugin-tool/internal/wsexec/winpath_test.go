package wsexec

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeWinFileInfo struct {
	name  string
	isDir bool
}

func (f fakeWinFileInfo) Name() string       { return f.name }
func (f fakeWinFileInfo) Size() int64        { return 0 }
func (f fakeWinFileInfo) Mode() fs.FileMode  { return 0o755 }
func (f fakeWinFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeWinFileInfo) IsDir() bool        { return f.isDir }
func (f fakeWinFileInfo) Sys() any           { return nil }

type winPathTestHarness struct {
	now       time.Time
	regReads  atomic.Int32
	regRaw    []string
	regErr    error
	procEnv   map[string]string
	files     map[string]bool // path -> isDir (lowercased key for Windows)
	setenvErr error
	setenvCnt int
	lookupCnt int
	ops       *winPathOps
}

func newWinPathTestHarness() *winPathTestHarness {
	h := &winPathTestHarness{
		now:     time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
		procEnv: map[string]string{"PATH": `C:\Windows\System32`},
		files:   make(map[string]bool),
	}
	store := newRegistryPathStore(registryPathConfig{
		goos: "windows",
		now:  func() time.Time { return h.now },
		ttl:  DefaultHarnessCacheTTL,
		read: func() ([]string, error) {
			h.regReads.Add(1)
			if h.regErr != nil {
				return nil, h.regErr
			}
			return append([]string(nil), h.regRaw...), nil
		},
	})
	lookupProc := func(name string) (string, bool) {
		for k, v := range h.procEnv {
			if strings.EqualFold(k, name) {
				return v, true
			}
		}
		return "", false
	}
	h.ops = &winPathOps{
		goos:  "windows",
		store: store,
		environ: func() []string {
			out := make([]string, 0, len(h.procEnv))
			for k, v := range h.procEnv {
				out = append(out, k+"="+v)
			}
			return out
		},
		lookupEnv: lookupProc,
		setenv: func(k, v string) error {
			h.setenvCnt++
			if h.setenvErr != nil {
				return h.setenvErr
			}
			h.procEnv[k] = v
			return nil
		},
		stat: func(path string) (os.FileInfo, error) {
			isDir, ok := h.files[strings.ToLower(path)]
			if !ok {
				return nil, os.ErrNotExist
			}
			return fakeWinFileInfo{name: path, isDir: isDir}, nil
		},
	}
	h.ops.execLookPath = func(name string) (string, error) {
		h.lookupCnt++
		pathVal, _ := lookupProc("PATH")
		pathextVal, _ := lookupProc("PATHEXT")
		dirs := splitPathListForOS("windows", pathVal)
		exts := extensionsForCommand("windows", name, pathextVal)
		if cand, ok := h.ops.probeDirs(dirs, name, exts, nil); ok {
			return cand, nil
		}
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	return h
}

func isolateDefaultWindowsRegistryPath(t *testing.T) {
	t.Helper()
	previous := defaultWinPathOps.store
	defaultWinPathOps.store = newRegistryPathStore(registryPathConfig{
		goos: "windows",
		read: func() ([]string, error) {
			// The standard-directory fallback test must not depend on the host's
			// installed Git or HKLM/HKCU Registry PATH entries.
			return nil, nil
		},
	})
	t.Cleanup(func() {
		defaultWinPathOps.store = previous
	})
}

func TestWinPathExpandDedupAndPreserveProcessPath(t *testing.T) {
	effEnv := []string{
		`LocalAppData=C:\Users\Alice\AppData\Local`,
		`CUSTOM_ROOT=D:\Tools`,
	}
	raw := []string{
		`"%LOCALAPPDATA%\Programs\Git\cmd";%CUSTOM_ROOT%\bin;%UNSET_VAR%\bin;relative\dir`,
		`d:/tools/bin/`,
		`C:\ExistingDir`,
		`C:\Windows\System32`,
	}
	expanded := expandRegistryPathEntries("windows", raw, effEnv)
	wantExpanded := []string{
		`C:\Users\Alice\AppData\Local\Programs\Git\cmd`,
		`D:\Tools\bin`,
		`C:\ExistingDir`,
		`C:\Windows\System32`,
	}
	if strings.Join(expanded, ";") != strings.Join(wantExpanded, ";") {
		t.Fatalf("expandRegistryPathEntries = %v, want %v", expanded, wantExpanded)
	}

	existing := `C:\ExistingDir;C:\FirstTool`
	merged, added, changed := mergeWindowsPath("windows", existing, []string{
		`c:/existingdir/`,
		`D:\Tools\bin`,
		`c:\firsttool`,
		`C:\Users\Alice\AppData\Local\Programs\Git\cmd`,
	})
	if !changed {
		t.Fatalf("expected changed=true")
	}
	wantAdded := []string{`D:\Tools\bin`, `C:\Users\Alice\AppData\Local\Programs\Git\cmd`}
	if strings.Join(added, ";") != strings.Join(wantAdded, ";") {
		t.Fatalf("added = %v, want %v", added, wantAdded)
	}
	wantMerged := `C:\ExistingDir;C:\FirstTool;D:\Tools\bin;C:\Users\Alice\AppData\Local\Programs\Git\cmd`
	if merged != wantMerged {
		t.Fatalf("merged = %q, want %q", merged, wantMerged)
	}

	// Same directory differing only by case/trailing slash makes zero changes.
	unchanged, addedNone, changedNone := mergeWindowsPath("windows", existing, []string{`c:\FIRSTTOOL\`})
	if changedNone || len(addedNone) != 0 || unchanged != existing {
		t.Fatalf("no-op merge = (%q, %v, %v), want unchanged (%q, nil, false)", unchanged, addedNone, changedNone, existing)
	}
}

func TestWinPathTTLHotHitZeroRegistryIOAndForcedMissRefresh(t *testing.T) {
	h := newWinPathTestHarness()
	h.procEnv["LOCALAPPDATA"] = `C:\Users\Fresh\AppData\Local`
	h.regRaw = []string{`%LOCALAPPDATA%\Tools\bin`}
	h.files[strings.ToLower(`C:\Users\Fresh\AppData\Local\Tools\bin\gh.exe`)] = false

	// First warm refresh reads Registry once and updates process PATH.
	if !h.ops.refreshProcessPath(false) {
		t.Fatalf("initial refreshProcessPath = false, want true")
	}
	if got := h.regReads.Load(); got != 1 {
		t.Fatalf("regReads after cold refresh = %d, want 1", got)
	}
	if !strings.Contains(h.procEnv["PATH"], `C:\Users\Fresh\AppData\Local\Tools\bin`) {
		t.Fatalf("process PATH missing refreshed dir: %q", h.procEnv["PATH"])
	}

	// Repeat calls inside TTL do zero Registry I/O.
	h.ops.refreshProcessPath(false)
	h.ops.refreshProcessPath(false)
	if got := h.regReads.Load(); got != 1 {
		t.Fatalf("regReads after warm hits = %d, want 1", got)
	}

	// Warm hit also resolves newly added binary from updated PATH with zero extra reads.
	gotGH, err := h.ops.lookPath("gh", nil)
	if err != nil || !strings.EqualFold(gotGH, `C:\Users\Fresh\AppData\Local\Tools\bin\gh.exe`) {
		t.Fatalf("lookPath(gh, nil) = (%q, %v)", gotGH, err)
	}
	if got := h.regReads.Load(); got != 1 {
		t.Fatalf("regReads after hit on PATH = %d, want 1", got)
	}

	// Simulate an installer adding a new Registry dir while TTL cache is warm.
	h.regRaw = append(h.regRaw, `C:\Program Files\Git\cmd`)
	h.files[strings.ToLower(`C:\Program Files\Git\cmd\git.exe`)] = false

	// Calling lookPath(nil) misses PATH + warm cache and forces one Registry refresh.
	gotGit, err := h.ops.lookPath("git", nil)
	if err != nil || !strings.EqualFold(gotGit, `C:\Program Files\Git\cmd\git.exe`) {
		t.Fatalf("lookPath(git, nil) = (%q, %v)", gotGit, err)
	}
	if got := h.regReads.Load(); got != 2 {
		t.Fatalf("regReads after forced miss refresh = %d, want 2", got)
	}

	// Past TTL expiry, warm refresh reads Registry again.
	h.now = h.now.Add(DefaultHarnessCacheTTL + time.Second)
	h.ops.refreshProcessPath(false)
	if got := h.regReads.Load(); got != 3 {
		t.Fatalf("regReads after TTL expiry = %d, want 3", got)
	}
}

func TestWinPathExplicitEnvWarmCacheBeforeForcedRefresh(t *testing.T) {
	h := newWinPathTestHarness()
	h.regRaw = []string{`C:\OldTool\bin`}
	h.files[strings.ToLower(`C:\NewTool\bin\node.exe`)] = false
	staleEnv := []string{`PATH=C:\EmptyCaller`}

	// Warm the cache via process refresh (1 Registry read).
	h.ops.refreshProcessPath(false)
	if got := h.regReads.Load(); got != 1 {
		t.Fatalf("setup regReads = %d, want 1", got)
	}

	// Installer adds node into Registry after daemon startup.
	h.regRaw = []string{`C:\OldTool\bin`, `C:\NewTool\bin`}

	// Call 1 with stale explicit env: warm cache [OldTool] misses, so forced refresh runs once (regReads -> 2).
	got, err := h.ops.lookPath("node", staleEnv)
	if err != nil || !strings.EqualFold(got, `C:\NewTool\bin\node.exe`) {
		t.Fatalf("first lookPath(node, staleEnv) = (%q, %v)", got, err)
	}
	if got := h.regReads.Load(); got != 2 {
		t.Fatalf("regReads after forced explicit miss = %d, want 2", got)
	}

	// Repeat calls with the same stale env hit the now-warm cached Registry entries with ZERO additional Registry I/O!
	for i := 0; i < 3; i++ {
		gotRepeat, err := h.ops.lookPath("node", staleEnv)
		if err != nil || !strings.EqualFold(gotRepeat, `C:\NewTool\bin\node.exe`) {
			t.Fatalf("repeat #%d lookPath(node, staleEnv) = (%q, %v)", i, gotRepeat, err)
		}
	}
	if got := h.regReads.Load(); got != 2 {
		t.Fatalf("regReads increased on repeat lookups of resolved binary: got %d, want 2", got)
	}

	// Cold miss on a nonexistent binary reads Registry ONCE, never twice in the same call.
	h.ops.store.invalidate()
	_, err = h.ops.lookPath("definitely-absent", staleEnv)
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("absent err = %v, want ErrNotFound", err)
	}
	if got := h.regReads.Load(); got != 3 {
		t.Fatalf("cold absent lookPath triggered %d reads, want 1 (total 3)", got)
	}
}

func TestWinPathStandardGitFallbackOrderAndGracefulFailure(t *testing.T) {
	// Verify all four standard Windows Git install directories in exact order.
	cases := []struct {
		name string
		path string
	}{
		{"ProgramFiles cmd", `C:\Program Files\Git\cmd\git.exe`},
		{"ProgramFiles(x86) cmd", `C:\Program Files (x86)\Git\cmd\git.exe`},
		{"LocalAppData cmd", `C:\Users\Fresh\AppData\Local\Programs\Git\cmd\git.exe`},
		{"ProgramFiles bin", `C:\Program Files\Git\bin\git.exe`},
	}
	for idx := range cases {
		h := newWinPathTestHarness()
		h.regErr = errors.New("registry temporarily unreadable")
		baseEnv := []string{
			`PATH=C:\EmptyCaller`,
			`ProgramFiles=C:\Program Files`,
			`ProgramFiles(x86)=C:\Program Files (x86)`,
			`LOCALAPPDATA=C:\Users\Fresh\AppData\Local`,
		}
		// Seed this tier and all lower-priority tiers; highest-priority tier must win.
		for j := idx; j < len(cases); j++ {
			h.files[strings.ToLower(cases[j].path)] = false
		}
		// Graceful registry failure leaves refreshProcessPath non-fatal (false) and preserves PATH.
		if h.ops.refreshProcessPath(false) {
			t.Fatalf("%s: refreshProcessPath should return false on registry error", cases[idx].name)
		}
		got, err := h.ops.lookPath("git", baseEnv)
		if err != nil || !strings.EqualFold(got, cases[idx].path) {
			t.Fatalf("%s: lookPath(git) = (%q, %v), want %q", cases[idx].name, got, err, cases[idx].path)
		}
		// Same for nil environ.
		h.procEnv[`ProgramFiles`] = `C:\Program Files`
		h.procEnv[`ProgramFiles(x86)`] = `C:\Program Files (x86)`
		h.procEnv[`LOCALAPPDATA`] = `C:\Users\Fresh\AppData\Local`
		gotNil, err := h.ops.lookPath("git", nil)
		if err != nil || !strings.EqualFold(gotNil, cases[idx].path) {
			t.Fatalf("%s: lookPath(git, nil) = (%q, %v), want %q", cases[idx].name, gotNil, err, cases[idx].path)
		}
	}

	// Preserve errPathUnset on empty/unset explicit PATH even on Windows.
	h := newWinPathTestHarness()
	h.files[strings.ToLower(`C:\Program Files\Git\cmd\git.exe`)] = false
	for _, env := range [][]string{{}, {"PATH="}, {"PATH=  "}, {"PATH=;"}} {
		_, err := h.ops.lookPath("git", env)
		if !errors.Is(err, errPathUnset) {
			t.Fatalf("empty PATH %v returned %v, want errPathUnset", env, err)
		}
	}

	// Preserve non-ErrNotFound / ErrDot errors from execLookPath without overwriting with fallback.
	hDot := newWinPathTestHarness()
	hDot.files[strings.ToLower(`C:\Program Files\Git\cmd\git.exe`)] = false
	hDot.ops.execLookPath = func(string) (string, error) {
		return `.\git.exe`, exec.ErrDot
	}
	if _, err := hDot.ops.lookPath("git", nil); !errors.Is(err, exec.ErrDot) {
		t.Fatalf("ErrDot was masked: got %v, want exec.ErrDot", err)
	}
}

func TestWinPathSharedStoreAndInvalidateIntegration(t *testing.T) {
	// DefaultHarnessResolver shares defaultRegistryPath, while custom config stays isolated.
	if DefaultHarnessResolver().regStore != defaultRegistryPath {
		t.Fatalf("DefaultHarnessResolver().regStore should alias defaultRegistryPath")
	}
	custom := NewHarnessResolver(HarnessResolverConfig{
		GOOS: "windows",
		ReadRegistryPath: func() ([]string, error) {
			return []string{`C:\CustomTool`}, nil
		},
	})
	if custom.regStore == defaultRegistryPath {
		t.Fatalf("custom HarnessResolver must not alias defaultRegistryPath")
	}

	// RefreshProcessPath is a safe no-op returning false on non-Windows.
	if runtimeOS := defaultWinPathOps.goos; runtimeOS != "windows" {
		if RefreshProcessPath() {
			t.Fatalf("RefreshProcessPath() returned true on %s", runtimeOS)
		}
	}
}

func TestWinPathGitPathRetryWiring(t *testing.T) {
	h := newWinPathTestHarness()
	h.regRaw = []string{`C:\Tools`}
	var cache gitPathCache

	lookup := func(name string, env []string) (string, error) {
		return h.ops.lookPath(name, env)
	}
	staleEnv := []string{`PATH=` + t.TempDir()}

	// Cold failure does not poison gitPathCache; subsequent install into Registry resolves.
	if _, err := cache.resolve(staleEnv, lookup); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("cold missing git err = %v, want ErrNotFound", err)
	}

	h.files[strings.ToLower(`C:\Program Files\Git\cmd\git.exe`)] = false
	h.regRaw = []string{`C:\Tools`, `C:\Program Files\Git\cmd`}

	got, err := cache.resolve(staleEnv, lookup)
	if err != nil || !strings.EqualFold(got, `C:\Program Files\Git\cmd\git.exe`) {
		t.Fatalf("retry resolve(git) = (%q, %v)", got, err)
	}
}

func TestWinPathRawTokensAllowCallerVarOverrideAndFallbackDisable(t *testing.T) {
	h := newWinPathTestHarness()
	h.procEnv["CUSTOM_TOOL"] = `D:\DaemonDefault`
	h.procEnv["SYS_ROOT"] = `C:\Windows`
	// Registry keeps unexpanded %VAR% tokens.
	h.regRaw = []string{`%CUSTOM_TOOL%\bin`, `%SYS_ROOT%\System32`, `%MISSING%\bin`}
	h.files[strings.ToLower(`E:\CallerOverride\bin\tool.exe`)] = false
	h.files[strings.ToLower(`C:\Windows\System32\cmd.exe`)] = false

	// Caller overrides CUSTOM_TOOL while inheriting SYS_ROOT when omitted.
	callerEnv := []string{
		`PATH=C:\EmptyCaller`,
		`CUSTOM_TOOL=E:\CallerOverride`,
	}
	gotTool, err := h.ops.lookPath("tool", callerEnv)
	if err != nil || !strings.EqualFold(gotTool, `E:\CallerOverride\bin\tool.exe`) {
		t.Fatalf("caller override lookPath(tool) = (%q, %v)", gotTool, err)
	}
	gotCmd, err := h.ops.lookPath("cmd", callerEnv)
	if err != nil || !strings.EqualFold(gotCmd, `C:\Windows\System32\cmd.exe`) {
		t.Fatalf("fallback sys var lookPath(cmd) = (%q, %v)", gotCmd, err)
	}

	// Empty explicit override suppresses fallback instead of reading process env.
	emptyOverrideEnv := []string{
		`PATH=C:\EmptyCaller`,
		`CUSTOM_TOOL=`,
	}
	if _, err := h.ops.lookPath("tool", emptyOverrideEnv); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("explicit empty CUSTOM_TOOL= = %v, want ErrNotFound", err)
	}

	// fallbackDisabled isolates both nil and explicit lookups from Registry and standard Git dirs.
	h.regRaw = []string{`C:\Program Files\Git\cmd`}
	h.files[strings.ToLower(`C:\Program Files\Git\cmd\git.exe`)] = false
	h.procEnv[`ProgramFiles`] = `C:\Program Files`
	h.ops.fallbackDisabled.Store(true)
	if _, err := h.ops.lookPath("git", nil); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("fallbackDisabled nil lookup = %v, want ErrNotFound", err)
	}
	if _, err := h.ops.lookPath("git", callerEnv); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("fallbackDisabled explicit lookup = %v, want ErrNotFound", err)
	}
	h.ops.fallbackDisabled.Store(false)

	// Verify DisableWindowsFallbackForTest restores prior state cleanly.
	restore := DisableWindowsFallbackForTest()
	if !defaultWinPathOps.fallbackDisabled.Load() {
		t.Fatalf("DisableWindowsFallbackForTest did not set fallbackDisabled")
	}
	restore()
	if defaultWinPathOps.fallbackDisabled.Load() {
		t.Fatalf("restore did not clear fallbackDisabled")
	}
}
