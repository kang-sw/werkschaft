package wsconfig

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func writeTestNotifyEndpoint(t *testing.T, dashboardDir, token string, rawURL string) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dashboardDir, 0o755); err != nil {
		t.Fatal(err)
	}
	epPath := filepath.Join(dashboardDir, "endpoint.json")
	payload, err := json.Marshal(map[string]any{
		"schema_version": 1,
		"port":           port,
		"pid":            os.Getpid(),
		"token":          token,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(epPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(epPath)
}

func TestNotifyChangedBestEffortHTTPAndPayload(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, cacheHome)

	var (
		mu      sync.Mutex
		gotPath string
		gotAuth string
		gotOrig string
		calls   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls++
		gotPath = body.Path
		gotAuth = r.Header.Get("Authorization")
		gotOrig = r.Header.Get("Origin")
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	writeTestNotifyEndpoint(t, filepath.Join(cacheHome, "dashboard"), "notify-secret", srv.URL)
	target := filepath.Join(t.TempDir(), "nested", "..", "config.json")
	NotifyChanged(target)

	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if gotPath != filepath.Clean(target) {
		t.Fatalf("path = %q, want %q", gotPath, filepath.Clean(target))
	}
	if gotAuth != "Bearer notify-secret" {
		t.Fatalf("Authorization = %q, want Bearer notify-secret", gotAuth)
	}
	if gotOrig != "" {
		t.Fatalf("Origin = %q, want empty", gotOrig)
	}
}

func TestNotifyChangedDerivesCacheRootFromProjectConfigPath(t *testing.T) {
	defaultCache := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, defaultCache)
	projCache := t.TempDir()

	var (
		mu      sync.Mutex
		gotPath string
		calls   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls++
		gotPath = body.Path
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	writeTestNotifyEndpoint(t, filepath.Join(projCache, "dashboard"), "proj-secret", srv.URL)
	target := filepath.Join(projCache, "proj", "abcd1234", "config.json")
	NotifyChanged(target)

	mu.Lock()
	defer mu.Unlock()
	if calls != 1 || gotPath != target {
		t.Fatalf("calls=%d path=%q, want 1 and %q", calls, gotPath, target)
	}
}

func TestNotifyChangedInProcessSuppressionSkipsHTTPAndUnregisters(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, cacheHome)
	dashboardDir := filepath.Join(cacheHome, "dashboard")

	var (
		mu        sync.Mutex
		httpCalls int
		inProc    []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		httpCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	writeTestNotifyEndpoint(t, dashboardDir, "suppressed-secret", srv.URL)
	unregister := RegisterInProcessNotify(dashboardDir, func(path string) {
		mu.Lock()
		inProc = append(inProc, path)
		mu.Unlock()
	})
	t.Cleanup(unregister)

	target := filepath.Join(t.TempDir(), "config.json")
	NotifyChanged(target)

	mu.Lock()
	if httpCalls != 0 || len(inProc) != 1 || inProc[0] != target {
		mu.Unlock()
		t.Fatalf("while suppressed: httpCalls=%d inProc=%v", httpCalls, inProc)
	}
	mu.Unlock()

	unregister()
	unregister() // idempotent

	NotifyChanged(target)

	mu.Lock()
	defer mu.Unlock()
	if httpCalls != 1 || len(inProc) != 1 {
		t.Fatalf("after unregister: httpCalls=%d inProc=%v", httpCalls, inProc)
	}
}

func TestNotifyChangedInProcessCanonicalizesSymlinkedDashboardDir(t *testing.T) {
	root := t.TempDir()
	realCache := filepath.Join(root, "real-cache")
	if err := os.MkdirAll(realCache, 0o755); err != nil {
		t.Fatal(err)
	}
	cacheHome := filepath.Join(root, "cache-link")
	if err := os.Symlink(realCache, cacheHome); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	t.Setenv(wsstate.EnvCacheHome, cacheHome)
	dashboardDir := filepath.Join(cacheHome, "dashboard")

	var (
		mu        sync.Mutex
		httpCalls int
		inProc    []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		httpCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	writeTestNotifyEndpoint(t, dashboardDir, "symlink-secret", srv.URL)
	unregister := RegisterInProcessNotify(dashboardDir, func(path string) {
		mu.Lock()
		inProc = append(inProc, path)
		mu.Unlock()
	})
	t.Cleanup(unregister)

	target := filepath.Join(t.TempDir(), "config.json")
	NotifyChanged(target)

	mu.Lock()
	if httpCalls != 0 || len(inProc) != 1 || inProc[0] != target {
		mu.Unlock()
		t.Fatalf("symlinked dashboard suppression: httpCalls=%d inProc=%v", httpCalls, inProc)
	}
	mu.Unlock()

	unregister()
	NotifyChanged(target)

	mu.Lock()
	defer mu.Unlock()
	if httpCalls != 1 || len(inProc) != 1 {
		t.Fatalf("after unregister: httpCalls=%d inProc=%v", httpCalls, inProc)
	}
}

func TestNotifyChangedBestEffortIgnoresMissingAndStaleEndpoint(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, cacheHome)
	dashboardDir := filepath.Join(cacheHome, "dashboard")

	// Empty path and missing endpoint must be silent no-ops.
	NotifyChanged("")
	NotifyChanged("   ")
	target := filepath.Join(t.TempDir(), "config.json")
	NotifyChanged(target)

	// Closed server triggers connection refusal + endpoint read-cache invalidation.
	dead := httptest.NewServer(http.NewServeMux())
	deadURL := dead.URL
	dead.Close()
	writeTestNotifyEndpoint(t, dashboardDir, "dead-secret", deadURL)
	NotifyChanged(target)

	// Writing a live endpoint after invalidation is observed on the next notify.
	var (
		mu    sync.Mutex
		calls int
	)
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer live.Close()

	// Write live endpoint directly without manual cache invalidation to prove
	// the failed NotifyChanged invalidated the dead endpoint from the 2s lease.
	u, err := url.Parse(live.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	livePayload, err := json.Marshal(map[string]any{
		"schema_version": 1,
		"port":           port,
		"pid":            os.Getpid(),
		"token":          "live-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dashboardDir, "endpoint.json"), livePayload, 0o600); err != nil {
		t.Fatal(err)
	}
	NotifyChanged(target)

	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("calls after replacing dead endpoint = %d, want 1", calls)
	}
}

func TestNotifyChangedCustomCacheHomeForGlobalAndRepoPaths(t *testing.T) {
	defaultCache := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, defaultCache)
	customCache := t.TempDir()

	var (
		mu           sync.Mutex
		defaultCalls int
		customPaths  []string
	)
	defaultSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defaultCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer defaultSrv.Close()
	writeTestNotifyEndpoint(t, filepath.Join(defaultCache, "dashboard"), "default-secret", defaultSrv.URL)

	customSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		customPaths = append(customPaths, body.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer customSrv.Close()
	customDash := filepath.Join(customCache, "dashboard")
	writeTestNotifyEndpoint(t, customDash, "custom-secret", customSrv.URL)

	configHome := t.TempDir()
	repoRoot := t.TempDir()
	globalOpts := Options{CacheHome: customCache, ConfigHome: configHome}
	globalPath, err := GlobalPath(globalOpts)
	if err != nil {
		t.Fatal(err)
	}
	repoOpts := Options{CacheHome: customCache, RepoRoot: repoRoot}
	repoPath, ok := RepoPath(repoOpts)
	if !ok {
		t.Fatal("RepoPath returned ok=false")
	}

	NotifyChanged(globalPath)
	NotifyChanged(repoPath)

	mu.Lock()
	if defaultCalls != 0 || len(customPaths) != 2 || customPaths[0] != globalPath || customPaths[1] != repoPath {
		mu.Unlock()
		t.Fatalf("custom notify routing failed: defaultCalls=%d customPaths=%v", defaultCalls, customPaths)
	}
	mu.Unlock()

	// Local suppression for customDash still suppresses NotifyChanged for both paths.
	unreg := RegisterInProcessNotify(customDash, nil)
	defer unreg()
	NotifyChanged(globalPath)
	NotifyChanged(repoPath)

	mu.Lock()
	defer mu.Unlock()
	if len(customPaths) != 2 {
		t.Fatalf("suppression on customDash failed: customPaths=%v", customPaths)
	}
}

func TestNotifyScopeRefreshesAfterCacheHomeSymlinkRetarget(t *testing.T) {
	root := t.TempDir()
	cacheA := filepath.Join(root, "cache-a")
	cacheB := filepath.Join(root, "cache-b")
	if err := os.MkdirAll(cacheA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheB, 0o755); err != nil {
		t.Fatal(err)
	}
	cacheLink := filepath.Join(root, "cache-link")
	if err := os.Symlink(cacheA, cacheLink); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	configHome := t.TempDir()
	opts := Options{CacheHome: cacheLink, ConfigHome: configHome}
	if _, err := GlobalPath(opts); err != nil {
		t.Fatal(err)
	}

	firstUnregister := RegisterInProcessNotify(filepath.Join(cacheLink, "dashboard"), nil)
	firstUnregister()
	if err := os.Remove(cacheLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cacheB, cacheLink); err != nil {
		t.Fatal(err)
	}

	var got string
	secondUnregister := RegisterInProcessNotify(filepath.Join(cacheLink, "dashboard"), func(path string) {
		got = path
	})
	defer secondUnregister()
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	NotifyChanged(path)
	if got != path {
		t.Fatalf("retargeted CacheHome notification path = %q, want %q", got, path)
	}
}

func TestNotifyScopeAliasClearRestoresCustomRouting(t *testing.T) {
	root := t.TempDir()
	realConfigHome := filepath.Join(root, "config")
	if err := os.MkdirAll(realConfigHome, 0o755); err != nil {
		t.Fatal(err)
	}
	aliasConfigHome := filepath.Join(root, "config-link")
	if err := os.Symlink(realConfigHome, aliasConfigHome); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	customCache := t.TempDir()
	defaultCache := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, defaultCache)

	customOpts := Options{CacheHome: customCache, ConfigHome: realConfigHome}
	customPath, err := GlobalPath(customOpts)
	if err != nil {
		t.Fatal(err)
	}
	aliasOpts := Options{CacheHome: customCache, ConfigHome: aliasConfigHome}

	var (
		customCalls  int
		defaultCalls int
	)
	customUnregister := RegisterInProcessNotify(filepath.Join(customCache, "dashboard"), func(string) {
		customCalls++
	})
	defer customUnregister()
	defaultUnregister := RegisterInProcessNotify(filepath.Join(defaultCache, "dashboard"), func(string) {
		defaultCalls++
	})
	defer defaultUnregister()

	// Registration clears raw shortcuts. The uncached alias must therefore
	// canonicalize before default resolution clears the custom entry.
	defaultAliasPath, err := GlobalPath(Options{ConfigHome: aliasConfigHome})
	if err != nil {
		t.Fatal(err)
	}
	NotifyChanged(defaultAliasPath)
	if customCalls != 0 || defaultCalls != 1 {
		t.Fatalf("default alias routing: customCalls=%d defaultCalls=%d", customCalls, defaultCalls)
	}

	aliasPath, err := GlobalPath(aliasOpts)
	if err != nil {
		t.Fatal(err)
	}
	NotifyChanged(aliasPath)
	if customCalls != 1 {
		t.Fatalf("custom alias routing after default clear: customCalls=%d", customCalls)
	}
	if customPath == aliasPath {
		t.Fatalf("real and symlink config spellings unexpectedly equal: %q", customPath)
	}
}

func TestNotifyChangedInactiveUnmappedPathDoesNotProbeFilesystem(t *testing.T) {
	clearNotifyScopeCache()
	if inProcessNotify.active.Load() {
		t.Fatal("an in-process notification handler is active")
	}
	before := wsstate.FileIOCounters()["file_io_eval_symlinks"]
	NotifyChanged(filepath.Join(t.TempDir(), "unmapped-config.json"))
	if delta := wsstate.FileIOCounters()["file_io_eval_symlinks"] - before; delta != 0 {
		t.Fatalf("inactive unmapped NotifyChanged performed %d EvalSymlinks probes", delta)
	}
}

func TestNotifyScopeCacheBoundedEviction(t *testing.T) {
	cacheHome := t.TempDir()
	base := t.TempDir()
	for i := range maxNotifyScopeEntries + 32 {
		_, err := GlobalPath(Options{
			CacheHome:  cacheHome,
			ConfigHome: filepath.Join(base, strconv.Itoa(i)),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	notifyScopeCache.mu.Lock()
	n := len(notifyScopeCache.entries)
	rawN := len(notifyScopeCache.raw)
	notifyScopeCache.mu.Unlock()
	if n > maxNotifyScopeEntries {
		t.Fatalf("notifyScopeCache size = %d, exceeds bound %d", n, maxNotifyScopeEntries)
	}
	if rawN > maxNotifyScopeEntries {
		t.Fatalf("notifyScopeCache raw size = %d, exceeds bound %d", rawN, maxNotifyScopeEntries)
	}
}

func TestNotifyScopeRawCacheBoundedForCanonicalAliases(t *testing.T) {
	clearNotifyScopeCache()
	realConfigHome := t.TempDir()
	cacheHome := t.TempDir()
	aliasRoot := t.TempDir()
	firstRawPath := ""
	lastRawPath := ""
	for i := range maxNotifyScopeEntries + 1 {
		aliasHome := filepath.Join(aliasRoot, strconv.Itoa(i))
		if err := os.Symlink(realConfigHome, aliasHome); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		rawPath := filepath.Join(aliasHome, "config.json")
		if i == 0 {
			firstRawPath = notifyRawPath(rawPath)
		}
		lastRawPath = notifyRawPath(rawPath)
		if _, err := GlobalPath(Options{CacheHome: cacheHome, ConfigHome: aliasHome}); err != nil {
			t.Fatal(err)
		}
	}

	notifyScopeCache.mu.Lock()
	rawN := len(notifyScopeCache.raw)
	entriesN := len(notifyScopeCache.entries)
	_, firstPresent := notifyScopeCache.raw[firstRawPath]
	_, lastPresent := notifyScopeCache.raw[lastRawPath]
	notifyScopeCache.mu.Unlock()
	if rawN != maxNotifyScopeEntries {
		t.Fatalf("raw cache size = %d, want %d", rawN, maxNotifyScopeEntries)
	}
	if entriesN != 1 {
		t.Fatalf("canonical entry count = %d, want 1", entriesN)
	}
	if firstPresent {
		t.Fatal("oldest raw alias was not evicted")
	}
	if !lastPresent {
		t.Fatal("newest raw alias was evicted")
	}
}

func TestNotifyScopeWarmPathResolutionDoesNotProbeFilesystem(t *testing.T) {
	cacheHome := t.TempDir()
	configHome := t.TempDir()
	repoRoot := t.TempDir()
	globalOpts := Options{CacheHome: cacheHome, ConfigHome: configHome}
	repoOpts := Options{CacheHome: cacheHome, RepoRoot: repoRoot}
	if _, err := GlobalPath(globalOpts); err != nil {
		t.Fatal(err)
	}
	if _, ok := RepoPath(repoOpts); !ok {
		t.Fatal("RepoPath returned ok=false")
	}

	before := wsstate.FileIOCounters()["file_io_eval_symlinks"]
	for range 100 {
		if _, err := GlobalPath(globalOpts); err != nil {
			t.Fatal(err)
		}
		if _, ok := RepoPath(repoOpts); !ok {
			t.Fatal("RepoPath returned ok=false")
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_eval_symlinks"] - before; delta != 0 {
		t.Fatalf("warmed GlobalPath/RepoPath resolution performed %d EvalSymlinks probes", delta)
	}
}

func TestNotifyChangedDefaultAfterCustomCacheHomeRouting(t *testing.T) {
	defaultCache := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, defaultCache)
	customCache := t.TempDir()

	var (
		mu           sync.Mutex
		defaultCalls int
		customCalls  int
	)
	defaultSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defaultCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer defaultSrv.Close()
	writeTestNotifyEndpoint(t, filepath.Join(defaultCache, "dashboard"), "default-secret", defaultSrv.URL)

	customSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		customCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer customSrv.Close()
	writeTestNotifyEndpoint(t, filepath.Join(customCache, "dashboard"), "custom-secret", customSrv.URL)

	configHome := t.TempDir()
	customPath, err := GlobalPath(Options{CacheHome: customCache, ConfigHome: configHome})
	if err != nil {
		t.Fatal(err)
	}
	NotifyChanged(customPath)

	// Re-resolving the same config path with default options must clear the stale custom mapping.
	defaultPath, err := GlobalPath(Options{ConfigHome: configHome})
	if err != nil {
		t.Fatal(err)
	}
	if defaultPath != customPath {
		t.Fatalf("paths differ: %q vs %q", defaultPath, customPath)
	}
	NotifyChanged(defaultPath)

	mu.Lock()
	defer mu.Unlock()
	if customCalls != 1 || defaultCalls != 1 {
		t.Fatalf("customCalls=%d defaultCalls=%d, want 1 and 1", customCalls, defaultCalls)
	}
}

func TestNotifyChangedMissingThenNewEndpointWithinLeaseWindow(t *testing.T) {
	cacheHome := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, cacheHome)
	dashboardDir := filepath.Join(cacheHome, "dashboard")
	target := filepath.Join(t.TempDir(), "config.json")

	// First notify observes no endpoint.json; missing state must not suppress a
	// daemon that starts within the 2s lease window.
	NotifyChanged(target)

	var (
		mu    sync.Mutex
		calls int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	// Write endpoint.json directly without manual wsstate.InvalidateReadCache.
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dashboardDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"schema_version": 1,
		"port":           port,
		"pid":            os.Getpid(),
		"token":          "fresh-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dashboardDir, "endpoint.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}

	NotifyChanged(target)

	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("calls after daemon start within lease = %d, want 1", calls)
	}
}

func TestNotifyUnregisterPreservesOtherCustomCacheHomeRouting(t *testing.T) {
	clearNotifyScopeCache()
	t.Cleanup(clearNotifyScopeCache)

	defaultCache := t.TempDir()
	t.Setenv(wsstate.EnvCacheHome, defaultCache)
	cacheA := t.TempDir()
	cacheB := t.TempDir()
	configHomeA := t.TempDir()
	configHomeB := t.TempDir()

	var (
		mu           sync.Mutex
		defaultCalls int
		bHTTPCalls   int
		aPaths       []string
		bPaths       []string
		b2Paths      []string
	)
	defaultSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defaultCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer defaultSrv.Close()
	writeTestNotifyEndpoint(t, filepath.Join(defaultCache, "dashboard"), "default-secret", defaultSrv.URL)

	bSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		bHTTPCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer bSrv.Close()
	writeTestNotifyEndpoint(t, filepath.Join(cacheB, "dashboard"), "b-secret", bSrv.URL)

	optsA := Options{CacheHome: cacheA, ConfigHome: configHomeA}
	globalPathA, err := GlobalPath(optsA)
	if err != nil {
		t.Fatal(err)
	}
	optsB := Options{CacheHome: cacheB, ConfigHome: configHomeB}
	globalPathB, err := GlobalPath(optsB)
	if err != nil {
		t.Fatal(err)
	}

	unregA := RegisterInProcessNotify(filepath.Join(cacheA, "dashboard"), func(path string) {
		mu.Lock()
		aPaths = append(aPaths, path)
		mu.Unlock()
	})
	t.Cleanup(unregA)
	unregB := RegisterInProcessNotify(filepath.Join(cacheB, "dashboard"), func(path string) {
		mu.Lock()
		bPaths = append(bPaths, path)
		mu.Unlock()
	})
	t.Cleanup(unregB)

	unregA()

	canonA := canonicalNotifyKey(globalPathA)
	canonB := canonicalNotifyKey(globalPathB)
	notifyScopeCache.mu.Lock()
	_, hasA := notifyScopeCache.entries[canonA]
	_, hasB := notifyScopeCache.entries[canonB]
	rawLen := len(notifyScopeCache.raw)
	notifyScopeCache.mu.Unlock()
	if hasA {
		t.Fatalf("retiring destination A retained canonical entry for %q", canonA)
	}
	if !hasB {
		t.Fatalf("retiring destination A cleared canonical entry for %q", canonB)
	}
	if rawLen != 0 {
		t.Fatalf("unregistering A left %d raw shortcuts", rawLen)
	}
	if !notifyScopeActive.Load() {
		t.Fatal("notifyScopeActive = false with live destination B entry")
	}

	NotifyChanged(globalPathB)

	mu.Lock()
	if len(bPaths) != 1 || bPaths[0] != globalPathB || len(aPaths) != 0 || defaultCalls != 0 || bHTTPCalls != 0 {
		mu.Unlock()
		t.Fatalf("notify after unregister A: bPaths=%v aPaths=%v defaultCalls=%d bHTTPCalls=%d", bPaths, aPaths, defaultCalls, bHTTPCalls)
	}
	mu.Unlock()

	// Multiple handlers on destination B preserve B's routing while any handler remains.
	unregB2 := RegisterInProcessNotify(filepath.Join(cacheB, "dashboard"), func(path string) {
		mu.Lock()
		b2Paths = append(b2Paths, path)
		mu.Unlock()
	})
	t.Cleanup(unregB2)
	unregB()

	NotifyChanged(globalPathB)

	mu.Lock()
	if len(b2Paths) != 1 || b2Paths[0] != globalPathB || len(bPaths) != 1 || defaultCalls != 0 || bHTTPCalls != 0 {
		mu.Unlock()
		t.Fatalf("notify with remaining B handler: b2Paths=%v bPaths=%v defaultCalls=%d bHTTPCalls=%d", b2Paths, bPaths, defaultCalls, bHTTPCalls)
	}
	mu.Unlock()

	// Re-warming optsB populates raw shortcut so repeated resolutions probe zero times.
	if _, err := GlobalPath(optsB); err != nil {
		t.Fatal(err)
	}
	beforeWarm := wsstate.FileIOCounters()["file_io_eval_symlinks"]
	for range 20 {
		if _, err := GlobalPath(optsB); err != nil {
			t.Fatal(err)
		}
	}
	if delta := wsstate.FileIOCounters()["file_io_eval_symlinks"] - beforeWarm; delta != 0 {
		t.Fatalf("warmed GlobalPath(optsB) performed %d EvalSymlinks probes", delta)
	}

	unregB2()
	if notifyScopeActive.Load() {
		t.Fatal("notifyScopeActive = true after all destination handlers unregistered")
	}
	if inProcessNotify.active.Load() {
		t.Fatal("inProcessNotify.active = true after all handlers unregistered")
	}
	beforeInactive := wsstate.FileIOCounters()["file_io_eval_symlinks"]
	NotifyChanged(filepath.Join(t.TempDir(), "unmapped-config.json"))
	if delta := wsstate.FileIOCounters()["file_io_eval_symlinks"] - beforeInactive; delta != 0 {
		t.Fatalf("inactive unmapped NotifyChanged after unregistrations performed %d EvalSymlinks probes", delta)
	}
}
