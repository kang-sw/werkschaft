package wsagent

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type binaryStatusFixture struct {
	root, candidate, selected, node string
	cfg                             wsconfig.Options
	reg                             BackendRegistration
	resolver                        *wsexec.HarnessResolver
	env                             []string
	now                             atomic.Int64
	stats, commands                 atomic.Int64
	mu                              sync.Mutex
	statHook                        func(string)
	lookupHook                      func(string)
}

func newBinaryStatusFixture(t *testing.T) *binaryStatusFixture {
	t.Helper()
	root := t.TempDir()
	f := &binaryStatusFixture{
		root: root,
		cfg:  wsconfig.Options{ConfigHome: filepath.Join(root, "config"), CacheHome: filepath.Join(root, "cache")},
		reg:  builtinRegistration(BackendCodex),
		env:  []string{"PATH=" + root, "HOME=" + root, "USERPROFILE=" + root, "PATHEXT=.EXE;.CMD"},
	}
	f.reg.Binary = &HarnessBinaryRegistration{ConfigKey: f.reg.Binary.ConfigKey}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	f.candidate = f.write(t, "codex"+suffix, "#!/bin/sh\nprintf 'auto-version\\n'\n")
	f.selected = f.write(t, "selected"+suffix, "#!/bin/sh\nprintf 'selected-version\\n'\n")
	f.now.Store(time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).UnixNano())
	lookup := func(command string, _ []string) (string, error) {
		f.mu.Lock()
		hook := f.lookupHook
		f.mu.Unlock()
		if hook != nil {
			hook(command)
		}
		if filepath.IsAbs(command) {
			f.commands.Add(1)
			return command, nil
		}
		if command == BackendCodex || command == BackendClaude {
			return f.candidate, nil
		}
		if command == "node" && f.node != "" {
			return f.node, nil
		}
		return "", exec.ErrNotFound
	}
	f.resolver = wsexec.NewHarnessResolver(wsexec.HarnessResolverConfig{
		GOOS: runtime.GOOS, Lookup: lookup,
		Now:     func() time.Time { return time.Unix(0, f.now.Load()) },
		Environ: func() []string { return f.env },
		Stat: func(path string) (os.FileInfo, error) {
			f.stats.Add(1)
			f.mu.Lock()
			hook := f.statHook
			f.mu.Unlock()
			if hook != nil {
				hook(path)
			}
			if strings.HasPrefix(path, root+string(filepath.Separator)) {
				return os.Stat(path)
			}
			return nil, os.ErrNotExist
		},
		EvalSymlinks: func(path string) (string, error) {
			if strings.HasPrefix(path, root+string(filepath.Separator)) {
				return filepath.EvalSymlinks(path)
			}
			return "", os.ErrNotExist
		},
		ReadRegistryPath: func() ([]string, error) { return nil, nil },
	})
	oldResolver, oldLookup, oldCache := harnessBinaryResolver, lookPath, binaryStatuses
	InvalidateHarnessBinaries()
	harnessBinaryResolver = f.resolver
	lookPath = func(command string) (string, error) { return lookup(command, f.env) }
	binaryStatuses = &harnessBinaryStatusCache{now: func() time.Time { return time.Unix(0, f.now.Load()) }}
	binaryVersions.Lock()
	oldValues, oldInflight := binaryVersions.values, binaryVersions.inflight
	binaryVersions.values, binaryVersions.inflight = map[string]string{}, map[string]bool{}
	binaryVersions.Unlock()
	t.Cleanup(func() {
		InvalidateHarnessBinaries()
		harnessBinaryResolver, lookPath, binaryStatuses = oldResolver, oldLookup, oldCache
		binaryVersions.Lock()
		binaryVersions.values, binaryVersions.inflight = oldValues, oldInflight
		binaryVersions.Unlock()
	})
	return f
}

func (f *binaryStatusFixture) write(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(f.root, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func (f *binaryStatusFixture) traits(versions *harnessVersions) *wsdashboard.HarnessBinaryTraits {
	return dashboardBinaryTraits(BackendCodex, f.reg, f.cfg, versions)
}

func TestBinaryStatusCacheHitsExpiryAndLiveVersions(t *testing.T) {
	f := newBinaryStatusFixture(t)
	versions := loadHarnessVersions("", io.Discard)
	traits := f.traits(versions)
	if err := traits.Select(f.selected); err != nil {
		t.Fatal(err)
	}
	cold := traits.Status()
	if cold.Version != "" || cold.BinaryPath != f.selected || len(cold.DiscoveredBinaries) != 1 {
		t.Fatalf("cold status: %+v", cold)
	}
	selectedID, candidateID := candidateBinaryIdentity(BackendCodex, f.selected), candidateBinaryIdentity(BackendCodex, f.candidate)
	binaryVersions.Lock()
	binaryVersions.values[selectedID], binaryVersions.values[candidateID] = "selected-probe", "auto-probe"
	binaryVersions.Unlock()
	stats := f.stats.Load()
	probed := traits.Status()
	if probed.Version != "selected-probe" || probed.DiscoveredBinaries[0].Version != "auto-probe" {
		t.Fatalf("probe update hidden by cached projection: %+v", probed)
	}
	versions.note(BackendCodex, "reported", selectedID)
	if got := traits.Status(); got.Version != "reported" {
		t.Fatalf("report update hidden: %+v", got)
	}
	probed.DiscoveredBinaries[0] = wsdashboard.HarnessBinaryCandidate{Path: "mutated", Version: "mutated"}
	if got := traits.Status(); got.DiscoveredBinaries[0].Path != f.candidate || got.DiscoveredBinaries[0].Version != "auto-probe" {
		t.Fatalf("response aliases cache: %+v", got)
	}
	if err := os.Remove(f.selected); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.candidate); err != nil {
		t.Fatal(err)
	}
	f.now.Add(int64(wsexec.DefaultHarnessCacheTTL / 2))
	if got := traits.Status(); got.Version != "reported" || got.DiscoveredBinaries[0].Version != "auto-probe" {
		t.Fatalf("cached identities were reread before expiry: %+v", got)
	}
	if got := f.stats.Load(); got != stats {
		t.Fatalf("warm resolver stats=%d, want %d", got, stats)
	}
	if err := traits.Validate(f.selected); err == nil {
		t.Fatal("explicit validation reused status lease for deleted binary")
	}
	if err := traits.Select(f.selected); err == nil {
		t.Fatal("same-value SetCheck reused status lease for deleted binary")
	}
	if _, _, err := traits.Launch(); !errors.Is(err, wsexec.ErrMissingOverride) {
		t.Fatalf("launch reused status validation: %v", err)
	}
	f.now.Add(int64(wsexec.DefaultHarnessCacheTTL / 2))
	expired := traits.Status()
	if expired.BinaryPath != "" || expired.BinarySource != string(wsexec.BinarySourceMissingOverride) || expired.Version != "" ||
		expired.DiscoveredBinaries[0].Version != "" {
		t.Fatalf("hits extended expiry or identities remained stale: %+v", expired)
	}
	if f.stats.Load() <= stats {
		t.Fatal("expired projection did not validate again")
	}
}

func TestBinaryStatusSelectInvalidatesProjection(t *testing.T) {
	f := newBinaryStatusFixture(t)
	traits := f.traits(nil)
	if err := traits.Select(f.selected); err != nil {
		t.Fatal(err)
	}
	if got := traits.Status(); got.BinaryPath != f.selected {
		t.Fatal(got)
	}
	next := f.write(t, "next.exe", "different executable")
	if err := traits.Select(next); err != nil {
		t.Fatal(err)
	}
	if got := traits.Status(); got.BinaryPath != next || got.ConfiguredOverride != next {
		t.Fatalf("selection retained cached winner: %+v", got)
	}
}

func TestBinaryStatusRescanKeepsProbeVersionsCurrent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX version probe fixture")
	}
	f := newBinaryStatusFixture(t)
	traits := f.traits(nil)
	if err := traits.Select(f.selected); err != nil {
		t.Fatal(err)
	}
	if got := traits.Status(); got.Version != "" {
		t.Fatal(got)
	}
	traits.Rescan(context.Background())
	if got := traits.Status(); got.Version != "selected-version" || got.DiscoveredBinaries[0].Version != "auto-version" {
		t.Fatalf("Rescan's initial status hid completed probes: %+v", got)
	}
	f.write(t, filepath.Base(f.selected), "#!/bin/sh\nprintf 'replacement-longer-version\\n'\n")
	traits.Rescan(context.Background())
	if got := traits.Status(); got.Version != "replacement-longer-version" {
		t.Fatalf("Rescan retained pre-replacement fingerprint: %+v", got)
	}
}

func TestBinaryStatusRespectsDiscoveryInputs(t *testing.T) {
	f := newBinaryStatusFixture(t)
	traits := f.traits(nil)
	old := traits.Status()
	next := f.write(t, "other.exe", "different executable")
	f.candidate = next
	f.env[0] = "PATH=" + filepath.Join(f.root, "different")
	got := traits.Status()
	if old.BinaryPath == got.BinaryPath || got.BinaryPath != next || len(got.DiscoveredBinaries) != 1 || got.DiscoveredBinaries[0].Path != next {
		t.Fatalf("resolver's changed candidate inputs ignored: old=%+v new=%+v", old, got)
	}
	// Non-cacheable discovery can change its candidates with identical inputs.
	f.candidate = f.selected
	f.resolver.Invalidate()
	got = traits.Status()
	if got.BinaryPath != f.selected || got.DiscoveredBinaries[0].Path != f.selected {
		t.Fatalf("changed discovery result ignored: %+v", got)
	}
}

func TestBinaryStatusCachesShimWorkAndTracksNodeEnvironment(t *testing.T) {
	f := newBinaryStatusFixture(t)
	setHostWindows(t, true)
	f.candidate = f.write(t, "codex.cmd", "@echo off\nSET \"_prog=node\"\n\"%_prog%\" \"%dp0%\\script.js\" %*\n")
	f.write(t, "script.js", "fixture script")
	f.node = f.write(t, "first-node.exe", "first node")
	versions := loadHarnessVersions("", io.Discard)
	traits := f.traits(versions)
	if err := traits.Select(f.candidate); err != nil {
		t.Fatal(err)
	}
	firstID := candidateBinaryIdentity(BackendCodex, f.candidate)
	versions.note(BackendCodex, "first", firstID)
	if got := traits.Status(); got.BinaryError != "" || got.Version != "first" {
		t.Fatalf("cold shim status: %+v", got)
	}
	commands, stats := f.commands.Load(), f.stats.Load()
	if got := traits.Status(); got.Version != "first" || f.commands.Load() != commands || f.stats.Load() != stats {
		t.Fatalf("warm shim work was repeated: %+v commands=%d stats=%d", got, f.commands.Load()-commands, f.stats.Load()-stats)
	}
	// Keep CLI candidates identical while only Node's resolver inputs change.
	f.node = f.write(t, "second-node.exe", "second larger node")
	f.env[0] = "PATH=" + filepath.Join(f.root, "node-changed")
	secondID := candidateBinaryIdentity(BackendCodex, f.candidate)
	if secondID == firstID {
		t.Fatal("fixture Node identity did not change")
	}
	versions.note(BackendCodex, "second", secondID)
	if got := traits.Status(); got.Version != "second" || got.DiscoveredBinaries[0].Version != "second" {
		t.Fatalf("same CLI candidates hid Node environment change: %+v", got)
	}
	// Cached reads may keep their lease; explicit validation must parse live.
	f.write(t, "codex.cmd", "@echo off\nother.exe %*\n")
	if got := traits.Status(); got.BinaryError != "" {
		t.Fatalf("shim lease unexpectedly expired: %+v", got)
	}
	if err := traits.Validate(f.candidate); !errors.Is(err, errShimRefused) {
		t.Fatalf("explicit validation reused parsed shim: %v", err)
	}
	if err := traits.Select(f.candidate); !errors.Is(err, errShimRefused) {
		t.Fatalf("SetCheck reused parsed shim: %v", err)
	}
	InvalidateHarnessBinaries()
	if got := traits.Status(); got.BinarySource != string(wsexec.BinarySourceMissingOverride) {
		t.Fatalf("invalidation retained accepted shim: %+v", got)
	}
}

func TestBinaryStatusIOAndInvalidationDoNotBlockOtherReaders(t *testing.T) {
	for _, phase := range []string{"discovery", "validation"} {
		t.Run(phase, func(t *testing.T) {
			f := newBinaryStatusFixture(t)
			traits := f.traits(nil)
			if err := traits.Select(f.selected); err != nil {
				t.Fatal(err)
			}
			other := dashboardBinaryTraits(BackendClaude, builtinRegistration(BackendClaude), f.cfg, nil)
			other.Status()
			if phase == "validation" {
				f.resolver.Discover(wsexec.HarnessOptions{Command: BackendCodex, Override: f.selected})
			}
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			block := func() {
				once.Do(func() {
					close(entered)
					<-release
				})
			}
			f.mu.Lock()
			if phase == "validation" {
				f.statHook = func(path string) {
					if path == f.selected {
						block()
					}
				}
			} else {
				f.lookupHook = func(command string) {
					if command == BackendCodex {
						block()
					}
				}
			}
			f.mu.Unlock()
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			go func() { defer close(done); traits.Status() }()
			t.Cleanup(func() {
				unblock()
				wstestutil.WaitSignal(t, "blocked status joined", done)
			})
			wstestutil.WaitSignal(t, "status I/O entered", entered)
			otherDone := make(chan struct{})
			go func() { defer close(otherDone); other.Status() }()
			wstestutil.WaitSignal(t, "unrelated warm reader", otherDone)
			invalidated := make(chan struct{})
			go func() { defer close(invalidated); InvalidateHarnessBinaries() }()
			wstestutil.WaitSignal(t, "invalidation during I/O", invalidated)
			unblock()
			wstestutil.WaitSignal(t, "old status completed", done)
			binaryStatuses.mu.Lock()
			size := len(binaryStatuses.values)
			binaryStatuses.mu.Unlock()
			if size != 0 {
				t.Fatalf("fill crossed invalidation during %s: cached=%d", phase, size)
			}
			if got := traits.Status(); got.BinaryPath != f.selected {
				t.Fatalf("new generation status: %+v", got)
			}
		})
	}
}

func TestBinaryStatusConcurrentResponsesAreIndependent(t *testing.T) {
	f := newBinaryStatusFixture(t)
	traits := f.traits(nil)
	traits.Status()
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			got := traits.Status()
			got.DiscoveredBinaries[0].Path = "caller-owned"
			got.DiscoveredBinaries = append(got.DiscoveredBinaries, wsdashboard.HarnessBinaryCandidate{Path: "extra"})
		}()
	}
	done := make(chan struct{})
	go func() { group.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "independent status readers", done)
	if got := traits.Status(); len(got.DiscoveredBinaries) != 1 || got.DiscoveredBinaries[0].Path != f.candidate {
		t.Fatalf("concurrent response mutated cache: %+v", got)
	}
}

func TestBinaryStatusCacheBound(t *testing.T) {
	cache := &harnessBinaryStatusCache{}
	for i := uint64(0); i < 129; i++ {
		cache.put(harnessBinaryStatusKey{generation: i}, 0, harnessBinaryStatusEntry{})
		if len(cache.values) > 64 {
			t.Fatalf("projection cache grew to %d entries", len(cache.values))
		}
	}
}
