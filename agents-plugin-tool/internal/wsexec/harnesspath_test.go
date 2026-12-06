package wsexec

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeFileInfo struct {
	name string
	mode fs.FileMode
	dir  bool
}

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return 128 }
func (f fakeFileInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return time.Unix(1700000000, 0) }
func (f fakeFileInfo) IsDir() bool        { return f.dir }
func (f fakeFileInfo) Sys() any           { return nil }

type fakeFS struct {
	goos      string
	files     map[string]fakeFileInfo
	dirs      map[string]bool
	symlinks  map[string]string
	statCalls atomic.Int64
}

func newFakeFS(goos string) *fakeFS {
	return &fakeFS{
		goos:     goos,
		files:    make(map[string]fakeFileInfo),
		dirs:     make(map[string]bool),
		symlinks: make(map[string]string),
	}
}

func (f *fakeFS) norm(p string) string {
	c := cleanForOS(f.goos, p)
	if f.goos == "windows" {
		return strings.ToLower(c)
	}
	return c
}

func (f *fakeFS) addFile(p string, mode fs.FileMode) {
	c := cleanForOS(f.goos, p)
	f.files[f.norm(c)] = fakeFileInfo{name: filepath.Base(c), mode: mode}
	// Register ancestor directories so directory stat succeeds like a real FS.
	cur := dirForOS(f.goos, c)
	for cur != "" && cur != "." {
		k := f.norm(cur)
		if f.dirs[k] {
			break
		}
		f.dirs[k] = true
		next := dirForOS(f.goos, cur)
		if next == cur {
			break
		}
		cur = next
	}
}

func (f *fakeFS) addDir(p string) {
	f.dirs[f.norm(p)] = true
}

func (f *fakeFS) addSymlink(link, target string) {
	f.symlinks[f.norm(link)] = cleanForOS(f.goos, target)
}

func (f *fakeFS) stat(p string) (os.FileInfo, error) {
	f.statCalls.Add(1)
	k := f.norm(p)
	if info, ok := f.files[k]; ok {
		return info, nil
	}
	if f.dirs[k] {
		return fakeFileInfo{name: filepath.Base(p), mode: fs.ModeDir | 0o755, dir: true}, nil
	}
	return nil, &os.PathError{Op: "stat", Path: p, Err: os.ErrNotExist}
}

func (f *fakeFS) evalSymlinks(p string) (string, error) {
	k := f.norm(p)
	if target, ok := f.symlinks[k]; ok {
		return target, nil
	}
	return cleanForOS(f.goos, p), nil
}

func (f *fakeFS) lookup(name string, env []string) (string, error) {
	pathVal, pathextVal := searchPathForOS(f.goos, env)
	exts := extensionsForCommand(f.goos, name, pathextVal)
	for _, dir := range splitPathListForOS(f.goos, pathVal) {
		for _, ext := range exts {
			cand := joinForOS(f.goos, dir, name+ext)
			info, err := f.stat(cand)
			if err != nil || info.IsDir() {
				continue
			}
			if !isExecutableForOS(f.goos, info) {
				continue
			}
			return cand, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func writeExecFile(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" && filepath.Ext(name) == "" {
		name += ".exe"
	}
	full := filepath.Join(dir, name)
	if err := os.WriteFile(full, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return full
}

func TestHarnessResolverPATHPrecedenceAndTierOrder(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	pathDir := filepath.Join(root, "path-bin")
	regDir := filepath.Join(root, "reg-bin")
	genericDir := filepath.Join(home, ".local", "bin")
	backendDir := filepath.Join(root, "backend-bin")

	pathBin := writeExecFile(t, pathDir, "demo-cli")
	regBin := writeExecFile(t, regDir, "demo-cli")
	genericBin := writeExecFile(t, genericDir, "demo-cli")
	backendBin := writeExecFile(t, backendDir, "demo-cli")

	env := []string{
		"HOME=" + home,
		"USERPROFILE=" + home,
		"PATH=" + pathDir,
	}

	r := NewHarnessResolver(HarnessResolverConfig{
		ReadRegistryPath: func() ([]string, error) {
			return []string{regDir}, nil
		},
	})

	opts := HarnessOptions{
		Command:     "demo-cli",
		Directories: []string{backendDir},
		Env:         env,
	}

	res, err := r.Resolve(opts)
	if err != nil {
		t.Fatalf("Resolve error: %v", err)
	}
	if res.Path != pathBin || res.Source != BinarySourcePath {
		t.Fatalf("Resolve = (%q, %q), want (%q, %q)", res.Path, res.Source, pathBin, BinarySourcePath)
	}

	disc := r.Discover(opts)
	if disc.Err != nil {
		t.Fatalf("Discover err: %v", disc.Err)
	}
	if disc.Resolved.Path != pathBin || disc.Resolved.Source != BinarySourcePath {
		t.Fatalf("Discover.Resolved = %+v, want path %q", disc.Resolved, pathBin)
	}

	wantOrder := []BinaryCandidate{
		{Path: pathBin, Source: BinarySourcePath, Recommended: true},
		{Path: regBin, Source: BinarySourceRegistryPath, Recommended: false},
		{Path: genericBin, Source: BinarySourceHeuristic, Recommended: false},
		{Path: backendBin, Source: BinarySourceHeuristic, Recommended: false},
	}
	if !reflect.DeepEqual(disc.Candidates, wantOrder) {
		t.Fatalf("Discover.Candidates =\n%+v\nwant:\n%+v", disc.Candidates, wantOrder)
	}
}

func TestHarnessResolverWindowsSimulatedTiersAndPATHEXT(t *testing.T) {
	fs := newFakeFS("windows")
	userProfile := `C:\Users\Alice`
	appData := `C:\Users\Alice\AppData\Roaming`
	localAppData := `C:\Users\Alice\AppData\Local`
	regDir := `C:\Users\Alice\AppData\Roaming\npm-reg`
	localBin := `C:\Users\Alice\.local\bin`
	backendCodex := `C:\Users\Alice\AppData\Local\Programs\OpenAI\Codex\bin`
	backendAgy := `C:\Users\Alice\AppData\Local\Programs\Antigravity\bin`

	// Populate executables across Windows generic, Registry, and backend dirs.
	fs.addFile(localBin+`\tool-a.exe`, 0o644)
	fs.addFile(regDir+`\tool-b.cmd`, 0o644)
	fs.addFile(backendCodex+`\tool-b.exe`, 0o644)
	fs.addFile(backendAgy+`\tool-c.exe`, 0o644)
	// Same directory holding both .cmd and .exe to verify PATHEXT precedence.
	fs.addFile(appData+`\npm\tool-d.cmd`, 0o644)
	fs.addFile(appData+`\npm\tool-d.exe`, 0o644)

	env := []string{
		"Path=" + `C:\Windows\System32`,
		"PATHEXT=.COM;.EXE;.BAT;.CMD",
		"USERPROFILE=" + userProfile,
		"APPDATA=" + appData,
		"LOCALAPPDATA=" + localAppData,
	}

	r := NewHarnessResolver(HarnessResolverConfig{
		GOOS:         "windows",
		Lookup:       fs.lookup,
		Stat:         fs.stat,
		EvalSymlinks: fs.evalSymlinks,
		ReadRegistryPath: func() ([]string, error) {
			// Include quoted REG_EXPAND_SZ-style entry and a duplicate in different case.
			return []string{`"%APPDATA%\npm-reg";c:\users\alice\appdata\roaming\NPM-REG`}, nil
		},
	})

	// 1. Generic dir %USERPROFILE%\.local\bin discovery.
	resA, err := r.Resolve(HarnessOptions{Command: "tool-a", Env: env})
	if err != nil || resA.Source != BinarySourceRegistryPath && resA.Source != BinarySourceHeuristic {
		t.Fatalf("tool-a resolve = %+v, %v", resA, err)
	}
	if resA.Path != localBin+`\tool-a.exe` || resA.Source != BinarySourceHeuristic {
		t.Fatalf("tool-a = (%q, %q), want (%q, heuristic)", resA.Path, resA.Source, localBin+`\tool-a.exe`)
	}

	// 2. Registry Path (.cmd shim) takes precedence over per-harness native .exe
	//    and is marked Recommended (D7).
	discB := r.Discover(HarnessOptions{
		Command:     "tool-b",
		Directories: []string{`%LOCALAPPDATA%\Programs\OpenAI\Codex\bin`},
		Env:         env,
	})
	if discB.Err != nil {
		t.Fatalf("tool-b discover err: %v", discB.Err)
	}
	if discB.Resolved.Path != regDir+`\tool-b.cmd` || discB.Resolved.Source != BinarySourceRegistryPath {
		t.Fatalf("tool-b resolved = %+v, want registry .cmd", discB.Resolved)
	}
	wantB := []BinaryCandidate{
		{Path: regDir + `\tool-b.cmd`, Source: BinarySourceRegistryPath, Recommended: true},
		{Path: backendCodex + `\tool-b.exe`, Source: BinarySourceHeuristic, Recommended: false},
	}
	if !reflect.DeepEqual(discB.Candidates, wantB) {
		t.Fatalf("tool-b candidates = %+v, want %+v", discB.Candidates, wantB)
	}

	// 3. Per-harness backend dir discovery.
	resC, err := r.Resolve(HarnessOptions{
		Command:     "tool-c",
		Directories: []string{`%LOCALAPPDATA%\Programs\Antigravity\bin`},
		Env:         env,
	})
	if err != nil || resC.Path != backendAgy+`\tool-c.exe` || resC.Source != BinarySourceHeuristic {
		t.Fatalf("tool-c = %+v, %v", resC, err)
	}

	// 4. PATHEXT order: .EXE beats .CMD under default PATHEXT, .CMD beats .EXE when reordered.
	resD1, err := r.Resolve(HarnessOptions{Command: "tool-d", Env: env})
	if err != nil || resD1.Path != appData+`\npm\tool-d.exe` {
		t.Fatalf("tool-d default PATHEXT = %+v, %v", resD1, err)
	}
	envCmdFirst := append(append([]string(nil), env...), "PATHEXT=.CMD;.EXE")
	resD2, err := r.Resolve(HarnessOptions{Command: "tool-d", Env: envCmdFirst})
	if err != nil || resD2.Path != appData+`\npm\tool-d.cmd` {
		t.Fatalf("tool-d .CMD;.EXE = %+v, %v", resD2, err)
	}

	// 5. Missing directories cost exactly 1 stat on Windows (directory pre-stat),
	//    not 4 per PATHEXT extension.
	fs2 := newFakeFS("windows")
	r2 := NewHarnessResolver(HarnessResolverConfig{
		GOOS:         "windows",
		Lookup:       func(string, []string) (string, error) { return "", &exec.Error{Name: "absent", Err: exec.ErrNotFound} },
		Stat:         fs2.stat,
		EvalSymlinks: fs2.evalSymlinks,
		ReadRegistryPath: func() ([]string, error) {
			return []string{`C:\MissingRegDir`}, nil
		},
	})
	_, err = r2.Resolve(HarnessOptions{
		Command:     "absent",
		Directories: []string{`C:\MissingBackend1`, `C:\MissingBackend2`},
		Env:         env,
	})
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("absent err = %v, want ErrNotFound", err)
	}
	// 1 registry dir + 8 Windows generic dirs + 2 backend dirs = 11 missing dirs -> 11 stats.
	if got := fs2.statCalls.Load(); got != 11 {
		t.Fatalf("11 missing Windows dirs caused %d stats, want 11 (1 stat per missing dir)", got)
	}
}

func TestHarnessResolverUnixGenericAndBackendDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable bit fixture")
	}
	home := t.TempDir()
	voltaBin := filepath.Join(home, ".volta", "bin")
	backendApp := filepath.Join(home, "Applications", "Demo.app", "Contents", "Resources", "app", "bin")

	voltaTool := writeExecFile(t, voltaBin, "unix-tool")
	appTool := writeExecFile(t, backendApp, "app-tool")

	env := []string{
		"HOME=" + home,
		"PATH=" + t.TempDir(),
	}
	r := NewHarnessResolver(HarnessResolverConfig{})

	res1, err := r.Resolve(HarnessOptions{Command: "unix-tool", Env: env})
	if err != nil || res1.Path != voltaTool || res1.Source != BinarySourceHeuristic {
		t.Fatalf("unix-tool = %+v, %v", res1, err)
	}

	res2, err := r.Resolve(HarnessOptions{
		Command:     "app-tool",
		Directories: []string{"~/Applications/Demo.app/Contents/Resources/app/bin"},
		Env:         env,
	})
	if err != nil || res2.Path != appTool || res2.Source != BinarySourceHeuristic {
		t.Fatalf("app-tool = %+v, %v", res2, err)
	}
}

func TestHarnessResolverLiveRegistryDiscoveryWithoutRestart(t *testing.T) {
	root := t.TempDir()
	emptyPATH := filepath.Join(root, "empty-path")
	if err := os.MkdirAll(emptyPATH, 0o755); err != nil {
		t.Fatal(err)
	}
	laterDir := filepath.Join(root, "installed-later")
	laterBin := writeExecFile(t, laterDir, "fresh-cli")

	now := time.Unix(1700000000, 0)
	var mu sync.Mutex
	var regDirs []string
	var regReads atomic.Int64

	r := NewHarnessResolver(HarnessResolverConfig{
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
		ReadRegistryPath: func() ([]string, error) {
			regReads.Add(1)
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), regDirs...), nil
		},
		CacheTTL: 30 * time.Second,
	})

	opts := HarnessOptions{
		Command: "fresh-cli",
		Env:     []string{"HOME=" + root, "USERPROFILE=" + root, "PATH=" + emptyPATH},
	}

	// Cold miss before installer updates Registry Path.
	if res, err := r.Resolve(opts); !errors.Is(err, exec.ErrNotFound) || res.Source != BinarySourceNotFound {
		t.Fatalf("initial Resolve = %+v, %v; want not_found", res, err)
	}
	if regReads.Load() != 1 {
		t.Fatalf("regReads = %d, want 1", regReads.Load())
	}

	// Installer updates Windows Registry Path; daemon process PATH stays unchanged.
	mu.Lock()
	regDirs = []string{laterDir}
	mu.Unlock()

	// Warm hit before Invalidate still serves cache with zero registry reads.
	if _, err := r.Resolve(opts); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("warm cached miss should stay cached before Invalidate/TTL, got %v", err)
	}
	if regReads.Load() != 1 {
		t.Fatalf("warm Resolve re-read registry: %d", regReads.Load())
	}

	// Explicit Rescan invalidation immediately discovers the new binary.
	r.Invalidate()
	res, err := r.Resolve(opts)
	if err != nil || res.Path != laterBin || res.Source != BinarySourceRegistryPath {
		t.Fatalf("post-Invalidate Resolve = %+v, %v; want (%q, registry_path)", res, err, laterBin)
	}
	if regReads.Load() != 2 {
		t.Fatalf("regReads after Invalidate = %d, want 2", regReads.Load())
	}

	// Advancing fake clock past TTL also observes Registry changes without Invalidate.
	secondDir := filepath.Join(root, "installed-v2")
	secondBin := writeExecFile(t, secondDir, "fresh-cli")
	mu.Lock()
	regDirs = []string{secondDir}
	now = now.Add(31 * time.Second)
	mu.Unlock()

	res2, err := r.Resolve(opts)
	if err != nil || res2.Path != secondBin || res2.Source != BinarySourceRegistryPath {
		t.Fatalf("post-TTL Resolve = %+v, %v; want (%q, registry_path)", res2, err, secondBin)
	}
	if regReads.Load() != 3 {
		t.Fatalf("regReads after TTL = %d, want 3", regReads.Load())
	}
}

func TestHarnessResolverPreservesErrDotAndNonErrNotFound(t *testing.T) {
	root := t.TempDir()
	cwdDir := filepath.Join(root, "cwd")
	safeDir := filepath.Join(root, "safe-bin")
	writeExecFile(t, cwdDir, "dot-tool")
	safeBin := writeExecFile(t, safeDir, "dot-tool")

	changeDir(t, cwdDir)
	t.Setenv("PATH", ".")
	t.Setenv("GODEBUG", "execerrdot=1")

	r := NewHarnessResolver(HarnessResolverConfig{
		ReadRegistryPath: func() ([]string, error) {
			return []string{safeDir}, nil
		},
	})

	// 1. Nil Env with process PATH=. -> exec.ErrDot preserved, no fallback.
	res, err := r.Resolve(HarnessOptions{
		Command:     "dot-tool",
		Directories: []string{safeDir},
	})
	if !errors.Is(err, exec.ErrDot) || res.Path != "" || res.Source != BinarySourceNotFound {
		t.Fatalf("Resolve(PATH=.) = %+v, %v; want ErrDot and empty path", res, err)
	}

	// Discover preserves AutoError=ErrDot and marks zero candidates Recommended.
	disc := r.Discover(HarnessOptions{
		Command:     "dot-tool",
		Directories: []string{safeDir},
	})
	if !errors.Is(disc.Err, exec.ErrDot) || !errors.Is(disc.AutoError, exec.ErrDot) {
		t.Fatalf("Discover(PATH=.) Err=%v AutoError=%v; want ErrDot", disc.Err, disc.AutoError)
	}
	if len(disc.Candidates) == 0 || disc.Candidates[0].Path != safeBin {
		t.Fatalf("Discover(PATH=.) should still list safe absolute candidates, got %+v", disc.Candidates)
	}
	for _, c := range disc.Candidates {
		if c.Recommended {
			t.Fatalf("candidate %+v marked Recommended despite ErrDot Auto failure", c)
		}
	}

	// 2. Explicit Env with PATH=. -> CWD hijack rejected with exec.ErrDot.
	resExplicit, err := r.Resolve(HarnessOptions{
		Command:     "dot-tool",
		Directories: []string{safeDir},
		Env:         []string{"PATH=."},
	})
	if !errors.Is(err, exec.ErrDot) || resExplicit.Path != "" {
		t.Fatalf("Resolve(explicit PATH=.) = %+v, %v; want ErrDot", resExplicit, err)
	}

	// 3. Non-ErrNotFound error (e.g. ErrPermission) is preserved without fallback.
	permErr := &exec.Error{Name: "dot-tool", Err: os.ErrPermission}
	rPerm := NewHarnessResolver(HarnessResolverConfig{
		Lookup: func(string, []string) (string, error) {
			return "", permErr
		},
		ReadRegistryPath: func() ([]string, error) {
			return []string{safeDir}, nil
		},
	})
	resPerm, err := rPerm.Resolve(HarnessOptions{
		Command:     "dot-tool",
		Directories: []string{safeDir},
		Env:         []string{"PATH=" + t.TempDir()},
	})
	if !errors.Is(err, os.ErrPermission) || resPerm.Path != "" {
		t.Fatalf("Resolve(ErrPermission) = %+v, %v; want ErrPermission without fallback", resPerm, err)
	}
}

func TestHarnessResolverStrictOverrideAndValidation(t *testing.T) {
	root := t.TempDir()
	autoDir := filepath.Join(root, "auto")
	overrideDir := filepath.Join(root, "override")
	autoBin := writeExecFile(t, autoDir, "strict-tool")
	overrideBin := writeExecFile(t, overrideDir, "custom-tool")
	nonExec := filepath.Join(overrideDir, "not-exec")
	if err := os.WriteFile(nonExec, []byte("plain text"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := NewHarnessResolver(HarnessResolverConfig{})
	env := []string{"HOME=" + root, "USERPROFILE=" + root, "PATH=" + autoDir}

	// Empty override = Auto -> valid.
	if err := r.ValidateOverride(""); err != nil {
		t.Fatalf("ValidateOverride(\"\") = %v, want nil", err)
	}

	// Valid absolute executable override.
	if err := r.ValidateOverride(overrideBin); err != nil {
		t.Fatalf("ValidateOverride(%q) = %v, want nil", overrideBin, err)
	}
	res, err := r.Resolve(HarnessOptions{Command: "strict-tool", Override: overrideBin, Env: env})
	if err != nil || res.Path != overrideBin || res.Source != BinarySourceExplicit || res.ConfiguredOverride != overrideBin {
		t.Fatalf("valid override Resolve = %+v, %v", res, err)
	}

	// Discover with valid override still marks Auto's pick as Recommended (D7).
	disc := r.Discover(HarnessOptions{Command: "strict-tool", Override: overrideBin, Env: env})
	if disc.Err != nil || disc.Resolved.Path != overrideBin || disc.Resolved.Source != BinarySourceExplicit {
		t.Fatalf("valid override Discover.Resolved = %+v, %v", disc.Resolved, disc.Err)
	}
	if len(disc.Candidates) != 1 || disc.Candidates[0].Path != autoBin || !disc.Candidates[0].Recommended {
		t.Fatalf("valid override Discover.Candidates = %+v, want Auto pick %q Recommended", disc.Candidates, autoBin)
	}

	// Invalid / missing overrides never silently fall back to Auto.
	changeDir(t, autoDir)
	badOverrides := []struct {
		name string
		path string
	}{
		{"missing absolute", filepath.Join(overrideDir, "does-not-exist")},
		{"relative bare name", "strict-tool"},
		{"relative dot slash", "./strict-tool"},
		{"directory", overrideDir},
		{"whitespace only", "   "},
	}
	if runtime.GOOS != "windows" {
		badOverrides = append(badOverrides, struct{ name, path string }{"non-executable file", nonExec})
	}
	for _, tc := range badOverrides {
		t.Run(tc.name, func(t *testing.T) {
			if err := r.ValidateOverride(tc.path); !errors.Is(err, ErrMissingOverride) {
				t.Fatalf("ValidateOverride(%q) = %v, want ErrMissingOverride", tc.path, err)
			}
			got, err := r.Resolve(HarnessOptions{Command: "strict-tool", Override: tc.path, Env: env})
			if !errors.Is(err, ErrMissingOverride) || errors.Is(err, exec.ErrNotFound) {
				t.Fatalf("Resolve(%q) err = %v, want ErrMissingOverride (and not ErrNotFound)", tc.path, err)
			}
			if got.Path != "" || got.Source != BinarySourceMissingOverride || got.ConfiguredOverride != tc.path {
				t.Fatalf("Resolve(%q) = %+v, want missing_override with empty path", tc.path, got)
			}
			d := r.Discover(HarnessOptions{Command: "strict-tool", Override: tc.path, Env: env})
			if !errors.Is(d.Err, ErrMissingOverride) || d.Resolved.Source != BinarySourceMissingOverride {
				t.Fatalf("Discover(%q) = %+v, %v; want missing_override", tc.path, d.Resolved, d.Err)
			}
			if len(d.Candidates) != 1 || d.Candidates[0].Path != autoBin || !d.Candidates[0].Recommended {
				t.Fatalf("missing_override Discover should still mark Auto pick Recommended: %+v", d.Candidates)
			}
		})
	}

	// Windows drive-relative and root-relative paths are rejected as non-absolute.
	winFS := newFakeFS("windows")
	winFS.addFile(`C:\Tools\cli.exe`, 0o644)
	rWin := NewHarnessResolver(HarnessResolverConfig{GOOS: "windows", Stat: winFS.stat})
	for _, rel := range []string{`C:Tools\cli.exe`, `\Tools\cli.exe`, `.\cli.exe`, `cli.exe`} {
		if err := rWin.ValidateOverride(rel); !errors.Is(err, ErrMissingOverride) {
			t.Fatalf("Windows ValidateOverride(%q) = %v, want ErrMissingOverride", rel, err)
		}
	}
	if err := rWin.ValidateOverride(`C:\Tools\cli.exe`); err != nil {
		t.Fatalf("Windows ValidateOverride valid = %v, want nil", err)
	}

	// ValidateOverride is always live (uncached): removing and recreating file reflects immediately.
	ephemeral := writeExecFile(t, overrideDir, "ephemeral-cli")
	if err := r.ValidateOverride(ephemeral); err != nil {
		t.Fatalf("ValidateOverride existing = %v", err)
	}
	if err := os.Remove(ephemeral); err != nil {
		t.Fatal(err)
	}
	if err := r.ValidateOverride(ephemeral); !errors.Is(err, ErrMissingOverride) {
		t.Fatalf("ValidateOverride after remove = %v, want ErrMissingOverride", err)
	}
}

func TestHarnessResolverCanonicalSymlinkDedup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink fixture")
	}
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	linkDir := filepath.Join(root, "link")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realBin := writeExecFile(t, realDir, "sym-cli")
	linkBin := filepath.Join(linkDir, "sym-cli")
	if err := os.Symlink(realBin, linkBin); err != nil {
		t.Fatal(err)
	}

	r := NewHarnessResolver(HarnessResolverConfig{})
	disc := r.Discover(HarnessOptions{
		Command:     "sym-cli",
		Directories: []string{realDir},
		Env:         []string{"HOME=" + root, "PATH=" + linkDir},
	})
	if disc.Err != nil {
		t.Fatalf("Discover err: %v", disc.Err)
	}
	if len(disc.Candidates) != 1 {
		t.Fatalf("expected symlink and target to deduplicate to 1 candidate, got %+v", disc.Candidates)
	}
	// Higher-priority PATH source wins and preserves the symlink path.
	if disc.Candidates[0].Path != linkBin || disc.Candidates[0].Source != BinarySourcePath || !disc.Candidates[0].Recommended {
		t.Fatalf("candidate = %+v, want symlink path %q with source path + Recommended", disc.Candidates[0], linkBin)
	}
}

func TestHarnessResolverCacheColdWarmStatCountsAndBounds(t *testing.T) {
	fs := newFakeFS("linux")
	home := "/home/tester"
	pathDir := "/usr/custom/bin"
	backendDir := "/opt/vendor/bin"
	fs.addFile(backendDir+"/cached-cli", 0o755)
	fs.addFile("/opt/explicit/custom-cli", 0o755)

	var lookupCalls, regCalls atomic.Int64
	now := time.Unix(1700000000, 0)
	var clockMu sync.Mutex

	r := NewHarnessResolver(HarnessResolverConfig{
		GOOS: "linux",
		Lookup: func(name string, env []string) (string, error) {
			lookupCalls.Add(1)
			return fs.lookup(name, env)
		},
		Stat:         fs.stat,
		EvalSymlinks: fs.evalSymlinks,
		ReadRegistryPath: func() ([]string, error) {
			regCalls.Add(1)
			return []string{"/opt/reg/bin"}, nil
		},
		Now: func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		},
		CacheTTL:        30 * time.Second,
		MaxCacheEntries: 4,
	})

	env := []string{"HOME=" + home, "PATH=" + pathDir}
	opts := HarnessOptions{
		Command:     "cached-cli",
		Directories: []string{backendDir},
		Env:         env,
	}

	// Cold Discover probes PATH + Registry + 7 Unix generic dirs + 1 backend dir.
	discCold := r.Discover(opts)
	if discCold.Err != nil || discCold.Resolved.Path != backendDir+"/cached-cli" {
		t.Fatalf("cold Discover = %+v, %v", discCold.Resolved, discCold.Err)
	}
	coldStats := fs.statCalls.Load()
	coldLookups := lookupCalls.Load()
	coldRegs := regCalls.Load()
	t.Logf("cold Discover: stats=%d lookups=%d registry=%d", coldStats, coldLookups, coldRegs)
	if coldStats == 0 || coldLookups != 1 || coldRegs != 1 {
		t.Fatalf("unexpected cold counts: stats=%d lookups=%d reg=%d", coldStats, coldLookups, coldRegs)
	}

	// Warm Discover AND warm Resolve perform ZERO stat, lookup, or registry calls.
	for i := 0; i < 5; i++ {
		d := r.Discover(opts)
		if d.Err != nil || d.Resolved.Path != backendDir+"/cached-cli" {
			t.Fatalf("warm Discover #%d = %+v, %v", i, d.Resolved, d.Err)
		}
		res, err := r.Resolve(opts)
		if err != nil || res.Path != backendDir+"/cached-cli" {
			t.Fatalf("warm Resolve #%d = %+v, %v", i, res, err)
		}
	}
	warmDeltaStats := fs.statCalls.Load() - coldStats
	warmDeltaLookups := lookupCalls.Load() - coldLookups
	warmDeltaRegs := regCalls.Load() - coldRegs
	t.Logf("warm 5x Discover + 5x Resolve delta: stats=%d lookups=%d registry=%d", warmDeltaStats, warmDeltaLookups, warmDeltaRegs)
	if warmDeltaStats != 0 || warmDeltaLookups != 0 || warmDeltaRegs != 0 {
		t.Fatalf("warm calls repeated probes: delta stats=%d lookups=%d reg=%d", warmDeltaStats, warmDeltaLookups, warmDeltaRegs)
	}

	// Warm override Resolve also performs zero repeated stats.
	overOpts := HarnessOptions{Command: "cached-cli", Override: "/opt/explicit/custom-cli", Env: env}
	if _, err := r.Resolve(overOpts); err != nil {
		t.Fatalf("cold override Resolve: %v", err)
	}
	afterColdOver := fs.statCalls.Load()
	for i := 0; i < 5; i++ {
		if _, err := r.Resolve(overOpts); err != nil {
			t.Fatalf("warm override Resolve #%d: %v", i, err)
		}
	}
	if delta := fs.statCalls.Load() - afterColdOver; delta != 0 {
		t.Fatalf("warm override Resolve repeated %d stats, want 0", delta)
	}

	// Cache entry cap is respected under many distinct keys.
	for i := 0; i < 12; i++ {
		_, _ = r.Resolve(HarnessOptions{
			Command: "tool-" + string(rune('a'+i)),
			Env:     env,
		})
	}
	r.mu.Lock()
	resolveLen := len(r.resolveCache)
	r.mu.Unlock()
	if resolveLen > 4 {
		t.Fatalf("resolveCache grew to %d entries, want <= 4", resolveLen)
	}

	// Concurrent Resolve / Discover / Invalidate / ChildEnv under -race.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if (id+j)%7 == 0 {
					r.Invalidate()
				}
				res, _ := r.Resolve(opts)
				_ = r.ChildEnv(env, res)
				_ = r.Discover(opts)
			}
		}(i)
	}
	wg.Wait()
}

func TestHarnessResolverChildEnvD6(t *testing.T) {
	// 1. Unix: path source returns env unchanged; off-PATH prepends dir deduplicated.
	rUnix := NewHarnessResolver(HarnessResolverConfig{
		GOOS: "darwin",
		Environ: func() []string {
			return []string{"HOME=/Users/dev", "PATH=/usr/bin:/bin"}
		},
	})
	baseUnix := []string{"FOO=bar", "PATH=/usr/bin:/bin"}

	// PATH source -> exact unchanged env slice.
	unchanged := rUnix.ChildEnv(baseUnix, ResolveResult{
		Path:   "/usr/bin/tool",
		Source: BinarySourcePath,
	})
	if !reflect.DeepEqual(unchanged, baseUnix) {
		t.Fatalf("path source modified env: %v", unchanged)
	}

	// Heuristic source -> prepends /opt/homebrew/bin without mutating baseUnix.
	heurEnv := rUnix.ChildEnv(baseUnix, ResolveResult{
		Path:   "/opt/homebrew/bin/tool",
		Source: BinarySourceHeuristic,
	})
	if baseUnix[1] != "PATH=/usr/bin:/bin" {
		t.Fatalf("ChildEnv mutated caller env slice: %v", baseUnix)
	}
	if got, _ := lookupEnvInSlice("darwin", heurEnv, "PATH"); got != "/opt/homebrew/bin:/usr/bin:/bin" {
		t.Fatalf("heuristic Unix PATH = %q, want /opt/homebrew/bin:/usr/bin:/bin", got)
	}

	// Deduplicates when dir is already in PATH.
	dupEnv := rUnix.ChildEnv([]string{"PATH=/usr/bin:/opt/homebrew/bin:/bin"}, ResolveResult{
		Path:   "/opt/homebrew/bin/tool",
		Source: BinarySourceExplicit,
	})
	if got, _ := lookupEnvInSlice("darwin", dupEnv, "PATH"); got != "/opt/homebrew/bin:/usr/bin:/bin" {
		t.Fatalf("dedup Unix PATH = %q, want /opt/homebrew/bin:/usr/bin:/bin", got)
	}

	// Nil env inherits process Environ() when augmenting off-PATH binary.
	nilEnvOut := rUnix.ChildEnv(nil, ResolveResult{
		Path:   "/Users/dev/.local/bin/tool",
		Source: BinarySourceHeuristic,
	})
	if got, _ := lookupEnvInSlice("darwin", nilEnvOut, "PATH"); got != "/Users/dev/.local/bin:/usr/bin:/bin" {
		t.Fatalf("nil env augmented PATH = %q", got)
	}
	if home, ok := lookupEnvInSlice("darwin", nilEnvOut, "HOME"); !ok || home != "/Users/dev" {
		t.Fatalf("nil env lost inherited HOME: %v", nilEnvOut)
	}

	// 2. Windows: prepends binary dir + live Registry Path entries, deduplicated
	//    case-insensitively, preserving Path= casing with zero duplicate PATH keys.
	rWin := NewHarnessResolver(HarnessResolverConfig{
		GOOS: "windows",
		ReadRegistryPath: func() ([]string, error) {
			return []string{`C:\Program Files\nodejs`, `C:\Users\Alice\AppData\Roaming\npm`}, nil
		},
	})
	baseWin := []string{
		"USERPROFILE=C:\\Users\\Alice",
		"PATH=C:\\IgnoredEarlier",
		"Path=C:\\Windows\\System32;c:\\program files\\nodejs",
	}

	// PATH source stays unchanged.
	if got := rWin.ChildEnv(baseWin, ResolveResult{Path: `C:\Windows\System32\tool.exe`, Source: BinarySourcePath}); !reflect.DeepEqual(got, baseWin) {
		t.Fatalf("Windows path source modified env: %v", got)
	}

	// Explicit / heuristic / registry_path sources prepend bin dir + Registry Path.
	for _, src := range []BinarySource{BinarySourceExplicit, BinarySourceHeuristic, BinarySourceRegistryPath} {
		out := rWin.ChildEnv(baseWin, ResolveResult{
			Path:   `C:\Users\Alice\.local\bin\tool.exe`,
			Source: src,
		})
		pathEntries := 0
		var pathKV string
		for _, kv := range out {
			k, _, _ := strings.Cut(kv, "=")
			if strings.EqualFold(k, "PATH") {
				pathEntries++
				pathKV = kv
			}
		}
		if pathEntries != 1 {
			t.Fatalf("source %s produced %d PATH keys in %v, want 1", src, pathEntries, out)
		}
		want := `Path=C:\Users\Alice\.local\bin;C:\Program Files\nodejs;C:\Users\Alice\AppData\Roaming\npm;C:\Windows\System32`
		if pathKV != want {
			t.Fatalf("source %s:\n got %q\nwant %q", src, pathKV, want)
		}
	}
}

func TestHarnessResolverNodeFallbackD6(t *testing.T) {
	fs := newFakeFS("windows")
	fs.addFile(`C:\Program Files\nodejs\node.exe`, 0o644)
	fs.addFile(`C:\Users\Alice\AppData\Local\Volta\bin\node.exe`, 0o644)

	env := []string{
		"Path=C:\\Windows\\System32",
		"PATHEXT=.COM;.EXE;.BAT;.CMD",
		"USERPROFILE=C:\\Users\\Alice",
		"LOCALAPPDATA=C:\\Users\\Alice\\AppData\\Local",
	}

	// 1. Found via Windows live Registry Path when absent from process PATH.
	rReg := NewHarnessResolver(HarnessResolverConfig{
		GOOS:         "windows",
		Lookup:       fs.lookup,
		Stat:         fs.stat,
		EvalSymlinks: fs.evalSymlinks,
		ReadRegistryPath: func() ([]string, error) {
			return []string{`C:\Program Files\nodejs`}, nil
		},
	})
	res, err := rReg.ResolveNode(env)
	if err != nil || res.Path != `C:\Program Files\nodejs\node.exe` || res.Source != BinarySourceRegistryPath {
		t.Fatalf("ResolveNode via Registry = %+v, %v", res, err)
	}

	// 2. Falls back to generic dir (Volta) when absent from PATH and Registry.
	rGen := NewHarnessResolver(HarnessResolverConfig{
		GOOS:         "windows",
		Lookup:       fs.lookup,
		Stat:         fs.stat,
		EvalSymlinks: fs.evalSymlinks,
		ReadRegistryPath: func() ([]string, error) {
			return nil, nil
		},
	})
	res2, err := rGen.ResolveNode(env)
	if err != nil || res2.Path != `C:\Users\Alice\AppData\Local\Volta\bin\node.exe` || res2.Source != BinarySourceHeuristic {
		t.Fatalf("ResolveNode via generic = %+v, %v", res2, err)
	}

	// 3. Found on PATH takes priority as path source.
	fs.addFile(`C:\CustomPath\node.exe`, 0o644)
	envWithNode := append(append([]string(nil), env...), `Path=C:\CustomPath;C:\Windows\System32`)
	res3, err := rReg.ResolveNode(envWithNode)
	if err != nil || res3.Path != `C:\CustomPath\node.exe` || res3.Source != BinarySourcePath {
		t.Fatalf("ResolveNode via PATH = %+v, %v", res3, err)
	}
}

func TestDefaultHarnessResolverPackageShortcuts(t *testing.T) {
	t.Cleanup(InvalidateHarnessCache)
	dir := t.TempDir()
	bin := writeExecFile(t, dir, "shortcut-cli")
	nodeBin := writeExecFile(t, dir, "node")

	env := []string{"HOME=" + dir, "USERPROFILE=" + dir, "PATH=" + dir}
	InvalidateHarnessCache()

	res, err := ResolveHarness(HarnessOptions{Command: "shortcut-cli", Env: env})
	if err != nil || res.Path != bin || res.Source != BinarySourcePath {
		t.Fatalf("ResolveHarness = %+v, %v", res, err)
	}
	disc := DiscoverHarness(HarnessOptions{Command: "shortcut-cli", Env: env})
	if disc.Err != nil || disc.Resolved.Path != bin || len(disc.Candidates) != 1 || !disc.Candidates[0].Recommended {
		t.Fatalf("DiscoverHarness = %+v", disc)
	}
	if err := ValidateBinaryOverride(bin); err != nil {
		t.Fatalf("ValidateBinaryOverride = %v", err)
	}
	if out := ChildEnvWithBinaryPath(env, res); !reflect.DeepEqual(out, env) {
		t.Fatalf("ChildEnvWithBinaryPath(path) modified env: %v", out)
	}
	nodeRes, err := ResolveNode(env)
	if err != nil || nodeRes.Path != nodeBin || nodeRes.Source != BinarySourcePath {
		t.Fatalf("ResolveNode = %+v, %v", nodeRes, err)
	}
}

func TestHarnessResolverEdgeCasesNoAutoAndMultiPATH(t *testing.T) {
	fs := newFakeFS("windows")
	fs.addFile(`\\fileserver\tools\cli.exe`, 0o644)
	fs.addFile(`C:\PathA\multi.exe`, 0o644)
	fs.addFile(`C:\PathB\multi.exe`, 0o644)

	r := NewHarnessResolver(HarnessResolverConfig{
		GOOS:         "windows",
		Lookup:       fs.lookup,
		Stat:         fs.stat,
		EvalSymlinks: fs.evalSymlinks,
		ReadRegistryPath: func() ([]string, error) {
			return []string{`%UNSET_VAR%\bin`, `C:\MissingDir`}, nil
		},
	})
	env := []string{
		`Path=C:\PathA;C:\PathB`,
		`PATHEXT=.EXE;.CMD`,
		`USERPROFILE=C:\Users\Nobody`,
	}

	// 1. Multiple PATH hits: both discovered as source=path, only first Recommended.
	discMulti := r.Discover(HarnessOptions{Command: "multi", Env: env})
	if discMulti.Err != nil {
		t.Fatalf("multi Discover err: %v", discMulti.Err)
	}
	wantMulti := []BinaryCandidate{
		{Path: `C:\PathA\multi.exe`, Source: BinarySourcePath, Recommended: true},
		{Path: `C:\PathB\multi.exe`, Source: BinarySourcePath, Recommended: false},
	}
	if !reflect.DeepEqual(discMulti.Candidates, wantMulti) {
		t.Fatalf("multi Candidates = %+v, want %+v", discMulti.Candidates, wantMulti)
	}

	// 2. Nothing found by Auto -> 0 Recommended; UNC explicit override still works.
	discNone := r.Discover(HarnessOptions{Command: "absent-cli", Env: env})
	if !errors.Is(discNone.Err, exec.ErrNotFound) || discNone.Resolved.Source != BinarySourceNotFound || len(discNone.Candidates) != 0 {
		t.Fatalf("absent Discover = %+v, %v", discNone.Resolved, discNone.Err)
	}
	discUNC := r.Discover(HarnessOptions{
		Command:  "absent-cli",
		Override: `\\fileserver\tools\cli.exe`,
		Env:      env,
	})
	if discUNC.Err != nil || discUNC.Resolved.Path != `\\fileserver\tools\cli.exe` || discUNC.Resolved.Source != BinarySourceExplicit {
		t.Fatalf("UNC override Discover = %+v, %v", discUNC.Resolved, discUNC.Err)
	}
	if len(discUNC.Candidates) != 0 {
		t.Fatalf("UNC override with no Auto match should have 0 candidates, got %+v", discUNC.Candidates)
	}
}
