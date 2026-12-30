package wsconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	configChangedEndpointPath = "/config/changed"
	notifyEndpointLease       = 2 * time.Second
	notifyCanonicalLease      = time.Minute
	notifyRespDrainLimit      = 4 << 10
	maxNotifyScopeEntries     = 256
)

var (
	notifyTimeout    = 500 * time.Millisecond
	notifyHTTPClient = &http.Client{
		Transport: &http.Transport{
			Proxy:               nil,
			MaxIdleConns:        8,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     30 * time.Second,
		},
	}
)

var inProcessNotify struct {
	mu       sync.RWMutex
	handlers map[string]map[uint64]func(string)
	nextID   uint64
	active   atomic.Bool
}

type notifyScopeEntry struct {
	dashboardDir string
	used         uint64
}

type notifyScopeRawEntry struct {
	canonicalPath string
	cacheHome     string
	used          uint64
}

var notifyScopeCache struct {
	mu      sync.Mutex
	entries map[string]notifyScopeEntry
	raw     map[string]notifyScopeRawEntry
	clock   uint64
}

var notifyScopeActive atomic.Bool

type notifyCanonicalEntry struct {
	canonical string
	checkedAt time.Time
	used      uint64
}

var notifyCanonicalCache struct {
	mu      sync.Mutex
	entries map[string]notifyCanonicalEntry
	clock   uint64
	epoch   uint64
	nowFn   func() time.Time
}

type notifyEndpoint struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// RegisterInProcessNotify suppresses cross-process HTTP /config/changed calls
// targeting dashboardDir from this process (avoiding self-deadlock on local
// daemon config writes) and optionally invokes fn with the cleaned path.
// Callers must invoke the returned unregister function on teardown.
func RegisterInProcessNotify(dashboardDir string, fn func(path string)) func() {
	rawDir := notifyRawPath(dashboardDir)
	if rawDir == "" {
		return func() {}
	}
	dir := resolveCanonicalNotifyKey(rawDir)
	if dir == "" {
		return func() {}
	}

	inProcessNotify.mu.Lock()
	inProcessNotify.nextID++
	id := inProcessNotify.nextID
	if inProcessNotify.handlers == nil {
		inProcessNotify.handlers = make(map[string]map[uint64]func(string))
	}
	bucket := inProcessNotify.handlers[dir]
	if bucket == nil {
		bucket = make(map[uint64]func(string))
		inProcessNotify.handlers[dir] = bucket
	}
	bucket[id] = fn
	inProcessNotify.active.Store(true)
	invalidateNotifyRawCache()
	invalidateNotifyCanonicalCache()
	inProcessNotify.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			inProcessNotify.mu.Lock()
			dirRetired := false
			if b := inProcessNotify.handlers[dir]; b != nil {
				delete(b, id)
				if len(b) == 0 {
					delete(inProcessNotify.handlers, dir)
					dirRetired = true
				}
			}
			if len(inProcessNotify.handlers) == 0 {
				inProcessNotify.active.Store(false)
			}
			if dirRetired {
				clearNotifyScopeDestination(dir)
			} else {
				invalidateNotifyRawCache()
			}
			invalidateNotifyCanonicalCache()
			inProcessNotify.mu.Unlock()
		})
	}
}

// NotifyChanged sends a best-effort authenticated /config/changed notification
// to the running dashboard daemon after an atomic config write publishes path.
// When the target dashboard state directory is registered in-process, HTTP
// delivery is suppressed to avoid local daemon self-deadlock.
func NotifyChanged(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	cleanPath := filepath.Clean(path)
	dashboardDir := notifyDashboardDir(cleanPath)
	if dashboardDir == "" {
		return
	}
	if handled := dispatchInProcessNotify(dashboardDir, cleanPath); handled {
		return
	}
	notifyEndpointHTTP(dashboardDir, cleanPath)
}

// SetWatchProbeForTest wraps wsconfig's config watcher factory so
// cross-package tests can deterministically observe watcher startup and
// CloseWatchers teardown. The probes receive the watched directory, not the
// target entry inside it. Returns an idempotent restore function.
func SetWatchProbeForTest(onStart, onStop func(dir string)) func() {
	snapshots.Lock()
	prev := startConfigWatch
	startConfigWatch = func(path string, changed func(), failed func()) (func(), error) {
		stop, err := prev(path, changed, failed)
		if err != nil || stop == nil {
			return stop, err
		}
		dir := filepath.Dir(path)
		if onStart != nil {
			onStart(dir)
		}
		var once sync.Once
		return func() {
			once.Do(func() {
				stop()
				if onStop != nil {
					onStop(dir)
				}
			})
		}, nil
	}
	snapshots.Unlock()

	var restoreOnce sync.Once
	return func() {
		restoreOnce.Do(func() {
			snapshots.Lock()
			startConfigWatch = prev
			snapshots.Unlock()
		})
	}
}

func envLookup(env []string, key string) string {
	prefix := key + "="
	for _, entry := range env {
		if val, ok := strings.CutPrefix(entry, prefix); ok {
			return val
		}
	}
	return ""
}

// canonicalNotifyKey makes equivalent paths share notification state. Resolve
// the deepest existing ancestor so a dashboard directory that will be created
// later still gets the same key as its already-created cache root. Results are
// kept in a bounded LRU cache with a 1-minute lease and lifecycle invalidation
// so steady-state notifications avoid repeated EvalSymlinks probes while
// symlink retargets remain boundedly observable.
func canonicalNotifyKey(path string) string {
	rawPath := notifyRawPath(path)
	if rawPath == "" {
		return ""
	}
	notifyCanonicalCache.mu.Lock()
	now := notifyCanonicalCurrentTimeLocked()
	if entry, ok := notifyCanonicalCache.entries[rawPath]; ok && now.Sub(entry.checkedAt) < notifyCanonicalLease {
		notifyCanonicalCache.clock++
		entry.used = notifyCanonicalCache.clock
		notifyCanonicalCache.entries[rawPath] = entry
		notifyCanonicalCache.mu.Unlock()
		return entry.canonical
	}
	epoch := notifyCanonicalCache.epoch
	notifyCanonicalCache.mu.Unlock()

	canonical := resolveCanonicalNotifyKey(rawPath)

	notifyCanonicalCache.mu.Lock()
	if notifyCanonicalCache.epoch == epoch {
		storeNotifyCanonicalLocked(rawPath, canonical, now)
	}
	notifyCanonicalCache.mu.Unlock()
	return canonical
}

func notifyCanonicalCurrentTimeLocked() time.Time {
	if notifyCanonicalCache.nowFn != nil {
		return notifyCanonicalCache.nowFn()
	}
	return time.Now()
}

func resolveCanonicalNotifyKey(rawPath string) string {
	path := rawPath
	var missing []string
	for current := path; ; {
		wsstate.CountFileIO("eval_symlinks")
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			path = filepath.Clean(resolved)
			for i := len(missing) - 1; i >= 0; i-- {
				path = filepath.Join(path, missing[i])
			}
			break
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
	return normalizeNotifyKey(path, runtime.GOOS)
}

// Windows watcher names and canonical keys must fold the same spellings,
// including capital dotted I, which EqualFold treats differently.
func normalizeNotifyKey(path, goos string) string {
	if goos == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func storeNotifyCanonicalLocked(rawPath, canonical string, checkedAt time.Time) {
	if notifyCanonicalCache.entries == nil {
		notifyCanonicalCache.entries = make(map[string]notifyCanonicalEntry)
	}
	if _, exists := notifyCanonicalCache.entries[rawPath]; !exists && len(notifyCanonicalCache.entries) >= maxNotifyScopeEntries {
		var victim string
		var oldest uint64 = ^uint64(0)
		for k, entry := range notifyCanonicalCache.entries {
			if entry.used < oldest {
				oldest = entry.used
				victim = k
			}
		}
		delete(notifyCanonicalCache.entries, victim)
	}
	notifyCanonicalCache.clock++
	notifyCanonicalCache.entries[rawPath] = notifyCanonicalEntry{
		canonical: canonical,
		checkedAt: checkedAt,
		used:      notifyCanonicalCache.clock,
	}
}

func invalidateNotifyCanonicalCache() {
	notifyCanonicalCache.mu.Lock()
	notifyCanonicalCache.entries = nil
	notifyCanonicalCache.clock = 0
	notifyCanonicalCache.epoch++
	notifyCanonicalCache.mu.Unlock()
}

func notifyRawPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return filepath.Clean(path)
}

func clearNotifyScopeCache() {
	notifyScopeCache.mu.Lock()
	notifyScopeCache.entries = nil
	notifyScopeCache.raw = nil
	notifyScopeCache.clock = 0
	notifyScopeActive.Store(false)
	notifyScopeCache.mu.Unlock()
	invalidateNotifyCanonicalCache()
}

func invalidateNotifyRawCache() {
	notifyScopeCache.mu.Lock()
	notifyScopeCache.raw = nil
	notifyScopeCache.mu.Unlock()
}

func clearNotifyScopeDestination(dashboardDir string) {
	notifyScopeCache.mu.Lock()
	notifyScopeCache.raw = nil
	for path, entry := range notifyScopeCache.entries {
		if entry.dashboardDir == dashboardDir {
			delete(notifyScopeCache.entries, path)
		}
	}
	notifyScopeActive.Store(len(notifyScopeCache.entries) > 0)
	notifyScopeCache.mu.Unlock()
}

func deleteNotifyRawAliasesLocked(canonicalPath string) {
	for rawPath, raw := range notifyScopeCache.raw {
		if raw.canonicalPath == canonicalPath {
			delete(notifyScopeCache.raw, rawPath)
		}
	}
}

func deleteNotifyCanonicalLocked(canonicalPath string) {
	delete(notifyScopeCache.entries, canonicalPath)
	deleteNotifyRawAliasesLocked(canonicalPath)
	notifyScopeActive.Store(len(notifyScopeCache.entries) > 0)
}

// recordNotifyCacheRoot associates a config file path resolved from opts with
// opts's custom CacheHome/Env dashboard directory when non-default, and removes
// any stale custom mapping when default opts are used for the same path. Kept
// bounded via LRU eviction at maxNotifyScopeEntries.
func recordNotifyCacheRoot(configPath string, opts Options) {
	if strings.TrimSpace(configPath) == "" {
		return
	}
	rawPath := notifyRawPath(configPath)
	cacheHome := opts.CacheHome
	if cacheHome == "" && len(opts.Env) > 0 {
		cacheHome = envLookup(opts.Env, wsstate.EnvCacheHome)
	}
	if cacheHome == "" {
		if !notifyScopeActive.Load() {
			return
		}
		notifyScopeCache.mu.Lock()
		if raw, ok := notifyScopeCache.raw[rawPath]; ok {
			deleteNotifyCanonicalLocked(raw.canonicalPath)
			notifyScopeCache.mu.Unlock()
			return
		}
		notifyScopeCache.mu.Unlock()
		// The raw spelling may have been evicted or may be a new symlink alias;
		// default resolution must still clear its canonical custom mapping.
		cleanPath := canonicalNotifyKey(rawPath)
		if cleanPath == "" {
			return
		}
		notifyScopeCache.mu.Lock()
		deleteNotifyCanonicalLocked(cleanPath)
		notifyScopeCache.mu.Unlock()
		return
	}
	cacheHome = filepath.Clean(cacheHome)
	notifyScopeCache.mu.Lock()
	if raw, ok := notifyScopeCache.raw[rawPath]; ok && raw.cacheHome == cacheHome {
		notifyScopeCache.mu.Unlock()
		return
	}
	notifyScopeCache.mu.Unlock()
	cleanPath := canonicalNotifyKey(configPath)
	// Resolve the current CacheHome symlink target instead of wsstate's cached
	// root: unregister/re-register can retarget the same spelling.
	root := canonicalNotifyKey(cacheHome)
	if root == "" {
		return
	}
	dashDir := canonicalNotifyKey(filepath.Join(root, "dashboard"))

	notifyScopeCache.mu.Lock()
	defer notifyScopeCache.mu.Unlock()
	if notifyScopeCache.entries == nil {
		notifyScopeCache.entries = make(map[string]notifyScopeEntry)
	}
	if notifyScopeCache.raw == nil {
		notifyScopeCache.raw = make(map[string]notifyScopeRawEntry)
	}
	if previous, exists := notifyScopeCache.raw[rawPath]; exists && previous.canonicalPath != cleanPath {
		deleteNotifyCanonicalLocked(previous.canonicalPath)
	}
	if _, exists := notifyScopeCache.entries[cleanPath]; !exists && len(notifyScopeCache.entries) >= maxNotifyScopeEntries {
		var victim string
		var oldest uint64 = ^uint64(0)
		for k, entry := range notifyScopeCache.entries {
			if entry.used < oldest {
				oldest = entry.used
				victim = k
			}
		}
		deleteNotifyCanonicalLocked(victim)
	}
	if _, exists := notifyScopeCache.raw[rawPath]; !exists && len(notifyScopeCache.raw) >= maxNotifyScopeEntries {
		var rawVictim string
		var rawOldest uint64 = ^uint64(0)
		for key, raw := range notifyScopeCache.raw {
			if raw.used < rawOldest {
				rawOldest, rawVictim = raw.used, key
			}
		}
		delete(notifyScopeCache.raw, rawVictim)
	}
	notifyScopeCache.clock++
	notifyScopeCache.entries[cleanPath] = notifyScopeEntry{
		dashboardDir: dashDir,
		used:         notifyScopeCache.clock,
	}
	notifyScopeCache.raw[rawPath] = notifyScopeRawEntry{
		canonicalPath: cleanPath,
		cacheHome:     cacheHome,
		used:          notifyScopeCache.clock,
	}
	notifyScopeActive.Store(true)
}

func notifyScopeLookup(cleanPath string) (string, bool) {
	if !notifyScopeActive.Load() {
		return "", false
	}
	rawPath := notifyRawPath(cleanPath)
	if rawPath == "" {
		return "", false
	}
	notifyScopeCache.mu.Lock()
	if raw, ok := notifyScopeCache.raw[rawPath]; ok {
		entry, exists := notifyScopeCache.entries[raw.canonicalPath]
		if exists {
			notifyScopeCache.clock++
			entry.used = notifyScopeCache.clock
			notifyScopeCache.entries[raw.canonicalPath] = entry
			raw.used = notifyScopeCache.clock
			notifyScopeCache.raw[rawPath] = raw
			notifyScopeCache.mu.Unlock()
			return entry.dashboardDir, true
		}
		deleteNotifyCanonicalLocked(raw.canonicalPath)
	}
	notifyScopeCache.mu.Unlock()
	cleanPath = canonicalNotifyKey(cleanPath)
	if cleanPath == "" {
		return "", false
	}
	notifyScopeCache.mu.Lock()
	defer notifyScopeCache.mu.Unlock()
	entry, ok := notifyScopeCache.entries[cleanPath]
	if !ok {
		return "", false
	}
	notifyScopeCache.clock++
	entry.used = notifyScopeCache.clock
	notifyScopeCache.entries[cleanPath] = entry
	return entry.dashboardDir, true
}

func notifyDashboardDir(cleanPath string) string {
	if dashDir, ok := notifyScopeLookup(cleanPath); ok {
		return dashDir
	}
	// Project-scope config files live at <CacheRoot>/proj/<rootID>/config.json.
	// Deriving <CacheRoot> directly handles callers with an explicit Options.CacheHome
	// that differs from the process default or WS_CACHE_HOME.
	if filepath.Base(cleanPath) == "config.json" {
		projEntry := filepath.Dir(cleanPath)
		projDir := filepath.Dir(projEntry)
		cacheRoot := filepath.Dir(projDir)
		entryBase := filepath.Base(projEntry)
		if filepath.Base(projDir) == "proj" &&
			cacheRoot != projDir &&
			entryBase != "" && entryBase != "." && entryBase != ".." {
			dashboardDir := filepath.Join(cacheRoot, "dashboard")
			if inProcessNotify.active.Load() {
				return canonicalNotifyKey(dashboardDir)
			}
			return dashboardDir
		}
	}
	root, err := wsstate.CacheRoot(wsstate.Options{})
	if err != nil || root == "" {
		return ""
	}
	dashboardDir := filepath.Join(root, "dashboard")
	if inProcessNotify.active.Load() {
		return canonicalNotifyKey(dashboardDir)
	}
	return dashboardDir
}

func dispatchInProcessNotify(dashboardDir, cleanPath string) bool {
	if dashboardDir == "" {
		return false
	}
	inProcessNotify.mu.RLock()
	bucket := inProcessNotify.handlers[dashboardDir]
	if len(bucket) == 0 {
		inProcessNotify.mu.RUnlock()
		return false
	}
	callbacks := make([]func(string), 0, len(bucket))
	for _, fn := range bucket {
		if fn != nil {
			callbacks = append(callbacks, fn)
		}
	}
	inProcessNotify.mu.RUnlock()
	for _, fn := range callbacks {
		fn(cleanPath)
	}
	return true
}

func notifyEndpointHTTP(dashboardDir, cleanPath string) {
	epPath := filepath.Join(dashboardDir, "endpoint.json")
	raw, err := wsstate.ReadFileCachedWithLease(epPath, notifyEndpointLease)
	if err != nil {
		// Do not hold a 2s missing-file lease when a daemon starts shortly after.
		wsstate.InvalidateReadCache(epPath)
		return
	}
	var ep notifyEndpoint
	if err := json.Unmarshal(bytes.TrimSpace(raw), &ep); err != nil {
		wsstate.InvalidateReadCache(epPath)
		return
	}
	if ep.Port <= 0 || ep.Port > 65535 || ep.Token == "" {
		return
	}
	body, err := json.Marshal(struct {
		Path string `json:"path"`
	}{Path: cleanPath})
	if err != nil {
		return
	}
	timeout := notifyTimeout
	if timeout <= 0 {
		timeout = 500 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	url := fmt.Sprintf("http://127.0.0.1:%d%s", ep.Port, configChangedEndpointPath)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	resp, err := notifyHTTPClient.Do(req)
	if err != nil {
		wsstate.InvalidateReadCache(epPath)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, notifyRespDrainLimit))
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		wsstate.InvalidateReadCache(epPath)
	}
}
