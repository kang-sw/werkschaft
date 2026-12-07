package wsexec

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var windowsStandardGitDirTemplates = []string{
	`%ProgramFiles%\Git\cmd`,
	`%ProgramFiles(x86)%\Git\cmd`,
	`%LOCALAPPDATA%\Programs\Git\cmd`,
	`%ProgramFiles%\Git\bin`,
}

type registryPathConfig struct {
	goos string
	read func() ([]string, error)
	now  func() time.Time
	ttl  time.Duration
}

// registryPathStore caches raw Windows Registry Path entries with a TTL so
// warm callers perform zero Registry I/O, while lookup misses can force a
// fresh read without waiting for TTL expiry.
type registryPathStore struct {
	goos string
	read func() ([]string, error)
	now  func() time.Time
	ttl  time.Duration

	mu    sync.Mutex
	gen   uint64
	cache cachedRegistryEntry
}

func newRegistryPathStore(cfg registryPathConfig) *registryPathStore {
	goos := cfg.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	read := cfg.read
	if read == nil && goos == "windows" {
		read = nativeRegistryPathReader()
	}
	now := cfg.now
	if now == nil {
		now = time.Now
	}
	ttl := cfg.ttl
	if ttl <= 0 {
		ttl = DefaultHarnessCacheTTL
	}
	return &registryPathStore{
		goos: goos,
		read: read,
		now:  now,
		ttl:  ttl,
	}
}

var defaultRegistryPath = newRegistryPathStore(registryPathConfig{})

func (s *registryPathStore) invalidate() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.gen++
	s.cache = cachedRegistryEntry{}
	s.mu.Unlock()
}

func (s *registryPathStore) rawEntries(force bool) []string {
	entries, _ := s.rawEntriesReport(force)
	return entries
}

func (s *registryPathStore) rawEntriesReport(force bool) ([]string, bool) {
	if s == nil || s.read == nil {
		return nil, false
	}
	now := s.now()
	s.mu.Lock()
	if !force && s.cache.valid && now.Before(s.cache.expiresAt) {
		raw := slices.Clone(s.cache.entries)
		s.mu.Unlock()
		return raw, false
	}
	gen := s.gen
	s.mu.Unlock()

	raw, err := s.read()
	var cached []string
	if err == nil && len(raw) > 0 {
		cached = slices.Clone(raw)
	}

	s.mu.Lock()
	if s.gen == gen {
		if err != nil && s.cache.valid {
			// Preserve previously cached entries on transient read failure while
			// still advancing the expiry window to avoid hammering the registry.
			cached = slices.Clone(s.cache.entries)
		}
		s.cache = cachedRegistryEntry{
			valid:     true,
			entries:   slices.Clone(cached),
			expiresAt: now.Add(s.ttl),
		}
	}
	s.mu.Unlock()
	return cached, true
}

// expandRegistryPathEntries expands %VAR% placeholders, skips unresolved or
// relative entries, cleans paths, and deduplicates using the target OS rules.
func expandRegistryPathEntries(goos string, raw, effEnv []string) []string {
	return expandRegistryPathEntriesWithFallback(goos, raw, effEnv, nil)
}

func expandRegistryPathEntriesWithFallback(goos string, raw, effEnv []string, fallback func(string) (string, bool)) []string {
	if len(raw) == 0 {
		return nil
	}
	lookupEnv := func(name string) (string, bool) {
		if val, ok := lookupEnvInSlice(goos, effEnv, name); ok {
			return val, true
		}
		if fallback != nil {
			return fallback(name)
		}
		return "", false
	}
	seen := make(map[string]struct{}, len(raw))
	var out []string
	for _, item := range raw {
		for _, part := range splitPathListForOS(goos, item) {
			if strings.Contains(part, "%") {
				expanded, ok := expandWindowsEnv(part, lookupEnv)
				if !ok || strings.Contains(expanded, "%") {
					continue
				}
				part = expanded
			}
			if !isAbsForOS(goos, part) {
				continue
			}
			cleaned := cleanForOS(goos, part)
			dk := dirDedupKey(goos, cleaned)
			if _, exists := seen[dk]; exists {
				continue
			}
			seen[dk] = struct{}{}
			out = append(out, cleaned)
		}
	}
	return out
}

// mergeWindowsPath appends expandedReg entries not already present in
// existingPath (case-insensitive on Windows), preserving existingPath entries
// and ordering verbatim.
func mergeWindowsPath(goos, existingPath string, expandedReg []string) (merged string, added []string, changed bool) {
	if len(expandedReg) == 0 {
		return existingPath, nil, false
	}
	existing := splitPathListForOS(goos, existingPath)
	seen := make(map[string]struct{}, len(existing)+len(expandedReg))
	for _, dir := range existing {
		seen[dirDedupKey(goos, dir)] = struct{}{}
	}
	for _, dir := range expandedReg {
		if dir == "" {
			continue
		}
		dk := dirDedupKey(goos, dir)
		if _, exists := seen[dk]; exists {
			continue
		}
		seen[dk] = struct{}{}
		added = append(added, dir)
	}
	if len(added) == 0 {
		return existingPath, nil, false
	}
	all := make([]string, 0, len(existing)+len(added))
	all = append(all, existing...)
	all = append(all, added...)
	return strings.Join(all, pathListSepForOS(goos)), added, true
}

func windowsStandardGitDirs(goos string, lookupEnv func(string) (string, bool)) []string {
	if goos != "windows" {
		return nil
	}
	seen := make(map[string]struct{}, len(windowsStandardGitDirTemplates))
	out := make([]string, 0, len(windowsStandardGitDirTemplates))
	for _, tmpl := range windowsStandardGitDirTemplates {
		expanded, ok := expandDirEntry(goos, tmpl, lookupEnv)
		if !ok || strings.Contains(expanded, "%") || !isAbsForOS(goos, expanded) {
			continue
		}
		cleaned := cleanForOS(goos, expanded)
		dk := dirDedupKey(goos, cleaned)
		if _, exists := seen[dk]; exists {
			continue
		}
		seen[dk] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

type winPathOps struct {
	goos         string
	store        *registryPathStore
	environ      func() []string
	lookupEnv    func(string) (string, bool)
	setenv       func(string, string) error
	stat         func(string) (os.FileInfo, error)
	execLookPath func(string) (string, error)

	fallbackDisabled atomic.Bool
	pathMu           sync.Mutex
}

// DisableWindowsFallbackForTest temporarily disables Windows Registry PATH
// refresh and standard-directory Git fallback so tests asserting pure-PATH
// missing-executable behavior stay deterministic on Windows hosts with Git
// or Registry PATH entries installed. Callers must invoke the returned restore
// function (typically via t.Cleanup).
func DisableWindowsFallbackForTest() func() {
	prev := defaultWinPathOps.fallbackDisabled.Swap(true)
	return func() {
		defaultWinPathOps.fallbackDisabled.Store(prev)
	}
}

var defaultWinPathOps = winPathOps{
	goos:         runtime.GOOS,
	store:        defaultRegistryPath,
	environ:      os.Environ,
	lookupEnv:    os.LookupEnv,
	setenv:       os.Setenv,
	stat:         os.Stat,
	execLookPath: exec.LookPath,
}

func (o *winPathOps) isWindows() bool {
	return o.goos == "windows"
}

func (o *winPathOps) lookupProcessEnv(name string) (string, bool) {
	if o.lookupEnv != nil {
		return o.lookupEnv(name)
	}
	if o.environ != nil {
		return lookupEnvInSlice(o.goos, o.environ(), name)
	}
	return "", false
}

// RefreshProcessPath updates the current process PATH with any missing Windows
// Registry Path entries (HKCU then HKLM), preserving existing process PATH
// order. Warm calls within the registry TTL cache perform zero Registry I/O.
// On non-Windows platforms or registry/env failures it is a graceful no-op.
func RefreshProcessPath() bool {
	return defaultWinPathOps.refreshProcessPath(false)
}

func (o *winPathOps) refreshProcessPath(force bool) bool {
	changed, _ := o.refreshProcessPathReport(force)
	return changed
}

func (o *winPathOps) refreshProcessPathReport(force bool) (changed, fetched bool) {
	if !o.isWindows() || o.fallbackDisabled.Load() || o.store == nil || o.store.read == nil || o.environ == nil || o.setenv == nil {
		return false, false
	}
	raw, fetched := o.store.rawEntriesReport(force)
	if len(raw) == 0 {
		return false, fetched
	}

	o.pathMu.Lock()
	defer o.pathMu.Unlock()

	env := o.environ()
	expanded := expandRegistryPathEntries(o.goos, raw, env)
	curPath, _ := searchPathForOS(o.goos, env)
	merged, _, changed := mergeWindowsPath(o.goos, curPath, expanded)
	if !changed {
		return false, fetched
	}
	return o.setenv("PATH", merged) == nil, fetched
}

func isWindowsGitCommand(goos, name string) bool {
	return goos == "windows" && (strings.EqualFold(name, "git") || strings.EqualFold(name, "git.exe"))
}

func (o *winPathOps) probeDirs(dirs []string, name string, exts []string, seen map[string]struct{}) (string, bool) {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if seen != nil {
			dk := dirDedupKey(o.goos, dir)
			if _, checked := seen[dk]; checked {
				continue
			}
			seen[dk] = struct{}{}
		}
		for _, ext := range exts {
			candidate := joinForOS(o.goos, dir, name+ext)
			info, err := o.stat(candidate)
			if err != nil || info.IsDir() {
				continue
			}
			if !isExecutableForOS(o.goos, info) {
				continue
			}
			return candidate, true
		}
	}
	return "", false
}

func (o *winPathOps) probeStandardGit(environ []string, name, pathext string, seen map[string]struct{}) (string, bool) {
	lookupEnv := func(key string) (string, bool) {
		if environ != nil {
			if val, ok := lookupEnvInSlice(o.goos, environ, key); ok {
				return val, true
			}
		}
		return o.lookupProcessEnv(key)
	}
	dirs := windowsStandardGitDirs(o.goos, lookupEnv)
	if len(dirs) == 0 {
		return "", false
	}
	exts := extensionsForCommand(o.goos, name, pathext)
	return o.probeDirs(dirs, name, exts, seen)
}

func (o *winPathOps) lookPath(name string, environ []string) (string, error) {
	if strings.ContainsAny(name, `/\`) {
		return name, nil
	}
	if environ == nil {
		path, err := o.execLookPath(name)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, exec.ErrNotFound) || errors.Is(err, exec.ErrDot) || !o.isWindows() || o.fallbackDisabled.Load() {
			return path, err
		}
		changed, fetched := o.refreshProcessPathReport(false)
		if changed {
			path2, err2 := o.execLookPath(name)
			if err2 == nil || !errors.Is(err2, exec.ErrNotFound) || errors.Is(err2, exec.ErrDot) {
				return path2, err2
			}
		}
		if !fetched && o.refreshProcessPath(true) {
			path2, err2 := o.execLookPath(name)
			if err2 == nil || !errors.Is(err2, exec.ErrNotFound) || errors.Is(err2, exec.ErrDot) {
				return path2, err2
			}
		}
		if isWindowsGitCommand(o.goos, name) {
			pathext, _ := o.lookupProcessEnv("PATHEXT")
			if candidate, ok := o.probeStandardGit(nil, name, pathext, nil); ok {
				return candidate, nil
			}
		}
		return "", err
	}

	pathVal, pathextVal := searchPathForOS(o.goos, environ)
	dirs := splitPathListForOS(o.goos, pathVal)
	if len(dirs) == 0 || strings.TrimSpace(pathVal) == "" {
		return "", &exec.Error{Name: name, Err: errPathUnset}
	}

	exts := extensionsForCommand(o.goos, name, pathextVal)
	// Explicit environ preserves every dir in order before deduplication; use a
	// local set only to avoid redundant stats on fallback passes after misses.
	if candidate, ok := o.probeDirs(dirs, name, exts, nil); ok {
		return candidate, nil
	}
	if !o.isWindows() || o.fallbackDisabled.Load() {
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}

	seen := make(map[string]struct{}, len(dirs)+8)
	for _, dir := range dirs {
		seen[dirDedupKey(o.goos, dir)] = struct{}{}
	}
	if o.store != nil {
		probeRegistry := func(force bool) (string, bool, bool) {
			raw, fetched := o.store.rawEntriesReport(force)
			expanded := expandRegistryPathEntriesWithFallback(o.goos, raw, environ, o.lookupProcessEnv)
			if _, added, changed := mergeWindowsPath(o.goos, pathVal, expanded); changed {
				if candidate, ok := o.probeDirs(added, name, exts, seen); ok {
					return candidate, true, fetched
				}
			}
			return "", false, fetched
		}
		// Probe warm cached Registry entries first so repeat lookups of a
		// resolved binary pay zero Registry I/O within TTL, forcing a fresh read
		// only if cached entries still miss.
		if candidate, ok, fetched := probeRegistry(false); ok {
			return candidate, nil
		} else if !fetched {
			if candidate, ok, _ := probeRegistry(true); ok {
				return candidate, nil
			}
		}
	}
	if isWindowsGitCommand(o.goos, name) {
		if candidate, ok := o.probeStandardGit(environ, name, pathextVal, seen); ok {
			return candidate, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}
