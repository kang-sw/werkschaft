package wsexec

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// BinarySource describes how a harness CLI binary was resolved or discovered.
type BinarySource string

const (
	BinarySourcePath            BinarySource = "path"
	BinarySourceRegistryPath    BinarySource = "registry_path"
	BinarySourceHeuristic       BinarySource = "heuristic"
	BinarySourceExplicit        BinarySource = "explicit"
	BinarySourceMissingOverride BinarySource = "missing_override"
	BinarySourceNotFound        BinarySource = "not_found"
)

const (
	// DefaultHarnessCacheTTL bounds how long resolved and discovered binary
	// entries remain warm in memory without re-probing the filesystem or
	// Windows Registry.
	DefaultHarnessCacheTTL = 30 * time.Second

	// DefaultHarnessCacheMaxEntries caps in-memory cache growth across varying
	// environments or option sets.
	DefaultHarnessCacheMaxEntries = 64
)

// ErrMissingOverride signals that an explicit binary override was configured
// but is invalid, missing, or not executable. Callers must not silently fall
// back to another binary when this error is returned.
var ErrMissingOverride = errors.New("configured binary override is missing or not executable")

// MissingOverrideError carries the offending override path and reason while
// matching errors.Is(err, ErrMissingOverride) and unwrapping any underlying
// filesystem error.
type MissingOverrideError struct {
	Path   string
	Reason string
	Err    error
}

func (e *MissingOverrideError) Error() string {
	if e == nil {
		return ErrMissingOverride.Error()
	}
	if e.Reason != "" && e.Err != nil {
		return fmt.Sprintf("configured binary override %q: %s: %v", e.Path, e.Reason, e.Err)
	}
	if e.Reason != "" {
		return fmt.Sprintf("configured binary override %q: %s", e.Path, e.Reason)
	}
	if e.Err != nil {
		return fmt.Sprintf("configured binary override %q: %v", e.Path, e.Err)
	}
	return fmt.Sprintf("configured binary override %q: %s", e.Path, ErrMissingOverride.Error())
}

func (e *MissingOverrideError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *MissingOverrideError) Is(target error) bool {
	return target == ErrMissingOverride
}

// HarnessOptions configures binary resolution and candidate discovery for one
// CLI command.
type HarnessOptions struct {
	// Command is the bare executable name (e.g. a CLI name or "node").
	Command string
	// Override is an explicit user-configured binary path. Empty means Auto.
	// When non-empty, resolution strictly validates Override as an absolute
	// executable file and never falls back to PATH or heuristic directories.
	Override string
	// Directories lists additional caller-supplied fallback directories
	// searched after PATH, Windows live Registry Path, and platform generic
	// directories. Entries may contain leading "~" or "%VAR%" placeholders.
	Directories []string
	// Env is the environment to search ("KEY=VALUE" entries). Nil uses the
	// current process environment (matching LookPath).
	Env []string
}

// BinaryCandidate represents one unique executable candidate discovered for
// Auto selection.
type BinaryCandidate struct {
	Path        string       `json:"path"`
	Source      BinarySource `json:"source"`
	Recommended bool         `json:"recommended"`
}

// ResolveResult is the outcome of resolving one CLI binary.
type ResolveResult struct {
	// Path is the resolved executable path, or empty when Source is
	// missing_override or not_found.
	Path string
	// Source identifies where Path came from.
	Source BinarySource
	// ConfiguredOverride preserves the raw Override supplied in options.
	ConfiguredOverride string
	// RegistryPathEntries holds the expanded Windows live Registry Path
	// entries observed during resolution, if any.
	RegistryPathEntries []string
}

// DiscoverResult is the outcome of full candidate discovery plus effective
// resolution.
type DiscoverResult struct {
	// Resolved is the effective binary selection (honoring Override if set,
	// else Auto's pick).
	Resolved ResolveResult
	// Err is the resolution error for Resolved (nil on success,
	// *MissingOverrideError for missing_override, exec.ErrDot or another
	// lookup error, or *exec.Error wrapping exec.ErrNotFound).
	Err error
	// AutoError records any non-ErrNotFound error from Auto's PATH lookup
	// (such as exec.ErrDot), even when an explicit Override is active.
	AutoError error
	// Candidates lists unique discovered Auto candidates in strict priority
	// order. At most one candidate has Recommended == true, and it equals
	// Auto's pick even when Resolved used an explicit Override.
	Candidates []BinaryCandidate
}

// HarnessResolverConfig configures injectable seams for a HarnessResolver.
// Zero fields use platform production defaults.
type HarnessResolverConfig struct {
	// GOOS overrides runtime.GOOS for platform rules, PATHEXT, generic
	// directories, and path semantics. Defaults to runtime.GOOS.
	GOOS string
	// Lookup resolves a bare command against PATH. Defaults to LookPath.
	Lookup func(name string, env []string) (string, error)
	// Stat inspects candidate files (and on Windows multi-extension probing,
	// candidate directories). Defaults to os.Stat.
	Stat func(path string) (os.FileInfo, error)
	// EvalSymlinks canonicalizes discovered files for deduplication.
	// Defaults to filepath.EvalSymlinks.
	EvalSymlinks func(path string) (string, error)
	// Now provides the clock for cache TTL expiration. Defaults to time.Now.
	Now func() time.Time
	// ReadRegistryPath returns expanded Windows live Registry Path entries
	// (HKCU then HKLM). On Windows it defaults to the native zero-subprocess
	// Win32 Registry API reader; on non-Windows it defaults to nil unless
	// explicitly injected for testing.
	ReadRegistryPath func() ([]string, error)
	// Environ returns the process environment when HarnessOptions.Env is nil.
	// Defaults to os.Environ.
	Environ func() []string
	// CacheTTL bounds in-memory cache lifetime. Defaults to
	// DefaultHarnessCacheTTL.
	CacheTTL time.Duration
	// MaxCacheEntries bounds the number of cached entries per table.
	// Defaults to DefaultHarnessCacheMaxEntries.
	MaxCacheEntries int
}

type cachedResolveEntry struct {
	result    ResolveResult
	err       error
	expiresAt time.Time
}

type cachedDiscoverEntry struct {
	autoResult    ResolveResult
	autoErr       error
	pathLookupErr error
	candidates    []BinaryCandidate
	regEntries    []string
	expiresAt     time.Time
}

type cachedOverrideEntry struct {
	cleaned   string
	err       error
	expiresAt time.Time
}

type cachedRegistryEntry struct {
	valid     bool
	entries   []string
	expiresAt time.Time
}

// HarnessResolver performs PATH-first, live Windows Registry Path, and bounded
// heuristic binary resolution and discovery with an in-memory TTL cache.
type HarnessResolver struct {
	goos             string
	lookup           func(name string, env []string) (string, error)
	stat             func(path string) (os.FileInfo, error)
	evalSymlinks     func(path string) (string, error)
	now              func() time.Time
	readRegistryPath func() ([]string, error)
	environ          func() []string
	cacheTTL         time.Duration
	maxCacheEntries  int

	mu            sync.Mutex
	gen           uint64
	resolveCache  map[string]cachedResolveEntry
	discoverCache map[string]cachedDiscoverEntry
	overrideCache map[string]cachedOverrideEntry
	registryCache cachedRegistryEntry
}

// NewHarnessResolver constructs a HarnessResolver with the given injectable
// seams and bounded TTL cache settings.
func NewHarnessResolver(cfg HarnessResolverConfig) *HarnessResolver {
	goos := cfg.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	lookup := cfg.Lookup
	if lookup == nil {
		lookup = LookPath
	}
	stat := cfg.Stat
	if stat == nil {
		stat = os.Stat
	}
	evalSymlinks := cfg.EvalSymlinks
	if evalSymlinks == nil {
		evalSymlinks = filepath.EvalSymlinks
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	readRegistryPath := cfg.ReadRegistryPath
	if readRegistryPath == nil && goos == "windows" {
		readRegistryPath = nativeRegistryPathReader()
	}
	environ := cfg.Environ
	if environ == nil {
		environ = os.Environ
	}
	ttl := cfg.CacheTTL
	if ttl <= 0 {
		ttl = DefaultHarnessCacheTTL
	}
	maxEntries := cfg.MaxCacheEntries
	if maxEntries <= 0 {
		maxEntries = DefaultHarnessCacheMaxEntries
	}
	return &HarnessResolver{
		goos:             goos,
		lookup:           lookup,
		stat:             stat,
		evalSymlinks:     evalSymlinks,
		now:              now,
		readRegistryPath: readRegistryPath,
		environ:          environ,
		cacheTTL:         ttl,
		maxCacheEntries:  maxEntries,
		resolveCache:     make(map[string]cachedResolveEntry),
		discoverCache:    make(map[string]cachedDiscoverEntry),
		overrideCache:    make(map[string]cachedOverrideEntry),
	}
}

var defaultHarnessResolver = NewHarnessResolver(HarnessResolverConfig{})

// DefaultHarnessResolver returns the process-wide shared HarnessResolver.
func DefaultHarnessResolver() *HarnessResolver {
	return defaultHarnessResolver
}

// ResolveHarness resolves a harness binary using DefaultHarnessResolver.
func ResolveHarness(opts HarnessOptions) (ResolveResult, error) {
	return defaultHarnessResolver.Resolve(opts)
}

// DiscoverHarness discovers all candidates and resolves a harness binary using
// DefaultHarnessResolver.
func DiscoverHarness(opts HarnessOptions) DiscoverResult {
	return defaultHarnessResolver.Discover(opts)
}

// InvalidateHarnessCache clears all cached entries in DefaultHarnessResolver.
func InvalidateHarnessCache() {
	defaultHarnessResolver.Invalidate()
}

// ValidateBinaryOverride validates a user-supplied override path using
// DefaultHarnessResolver (live stat, never cached).
func ValidateBinaryOverride(path string) error {
	return defaultHarnessResolver.ValidateOverride(path)
}

// ChildEnvWithBinaryPath builds the child environment for a resolved binary
// using DefaultHarnessResolver.
func ChildEnvWithBinaryPath(env []string, res ResolveResult) []string {
	return defaultHarnessResolver.ChildEnv(env, res)
}

// ResolveNode resolves the "node" interpreter fallback using
// DefaultHarnessResolver.
func ResolveNode(env []string) (ResolveResult, error) {
	return defaultHarnessResolver.ResolveNode(env)
}

// Invalidate clears all cached resolution, discovery, override, and Registry
// Path entries immediately.
func (r *HarnessResolver) Invalidate() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gen++
	clear(r.resolveCache)
	clear(r.discoverCache)
	clear(r.overrideCache)
	r.registryCache = cachedRegistryEntry{}
}

// ValidateOverride validates an override path live against the filesystem
// (bypassing the TTL cache so save-time validation reflects current disk
// state). Empty string ("") is Auto and always valid. Non-empty values must be
// absolute paths to an existing executable non-directory file.
func (r *HarnessResolver) ValidateOverride(path string) error {
	if path == "" {
		return nil
	}
	_, err := r.validateOverrideLive(path)
	return err
}

func (r *HarnessResolver) validateOverrideLive(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", &MissingOverrideError{
			Path:   path,
			Reason: "path must be absolute",
		}
	}
	if !isAbsForOS(r.goos, path) {
		return "", &MissingOverrideError{
			Path:   path,
			Reason: "path must be absolute",
		}
	}
	cleaned := cleanForOS(r.goos, path)
	info, err := r.stat(cleaned)
	if err != nil {
		return "", &MissingOverrideError{
			Path:   path,
			Reason: "file does not exist or cannot be accessed",
			Err:    err,
		}
	}
	if info.IsDir() {
		return "", &MissingOverrideError{
			Path:   path,
			Reason: "path is a directory, not an executable file",
		}
	}
	validExtension := true
	if r.goos == "windows" {
		_, pathext := r.effectivePathVars(nil)
		validExtension = slices.Contains(extensionsForCommand(r.goos, "", pathext), strings.ToLower(extForOS(r.goos, cleaned)))
	}
	if !isExecutableForOS(r.goos, info) || !validExtension {
		return "", &MissingOverrideError{
			Path:   path,
			Reason: "file is not executable",
		}
	}
	return cleaned, nil
}

func (r *HarnessResolver) validateOverrideCached(path string) (string, error) {
	now := r.now()
	r.mu.Lock()
	if entry, ok := r.overrideCache[path]; ok && now.Before(entry.expiresAt) {
		r.mu.Unlock()
		return entry.cleaned, entry.err
	}
	gen := r.gen
	r.mu.Unlock()

	cleaned, err := r.validateOverrideLive(path)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gen == gen {
		r.evictOverridesLocked(now)
		r.overrideCache[path] = cachedOverrideEntry{
			cleaned:   cleaned,
			err:       err,
			expiresAt: now.Add(r.cacheTTL),
		}
	}
	return cleaned, err
}

// ResolveNode resolves the "node" interpreter fallback (PATH -> Windows live
// Registry Path -> platform generic directories) via the shared cached
// resolver.
func (r *HarnessResolver) ResolveNode(env []string) (ResolveResult, error) {
	return r.Resolve(HarnessOptions{
		Command: "node",
		Env:     env,
	})
}

// Resolve returns the single winning executable for opts.
//
// When opts.Override is non-empty, Resolve validates Override strictly and
// never falls back to Auto. When opts.Override is empty (Auto), Resolve
// searches in strict order: PATH (falling back only on exec.ErrNotFound,
// preserving exec.ErrDot and all other errors) -> Windows live Registry Path ->
// bounded platform generic directories -> opts.Directories.
func (r *HarnessResolver) Resolve(opts HarnessOptions) (ResolveResult, error) {
	if opts.Override != "" {
		cleaned, err := r.validateOverrideCached(opts.Override)
		if err != nil {
			return ResolveResult{
				Source:             BinarySourceMissingOverride,
				ConfiguredOverride: opts.Override,
			}, err
		}
		return ResolveResult{
			Path:               cleaned,
			Source:             BinarySourceExplicit,
			ConfiguredOverride: opts.Override,
		}, nil
	}

	if strings.TrimSpace(opts.Command) == "" {
		return ResolveResult{Source: BinarySourceNotFound}, &exec.Error{Name: opts.Command, Err: exec.ErrNotFound}
	}

	pathVal, pathextVal := r.effectivePathVars(opts.Env)
	genericDirs := r.GenericDirectories(opts.Env)
	backendDirs := r.expandDirectories(opts.Directories, opts.Env)
	cacheable := r.isPathCacheable(opts.Env != nil, pathVal)
	key := r.autoCacheKey(opts.Command, opts.Env != nil, pathVal, pathextVal, genericDirs, backendDirs)

	now := r.now()
	var gen uint64
	if cacheable {
		r.mu.Lock()
		if entry, ok := r.resolveCache[key]; ok && now.Before(entry.expiresAt) {
			res := cloneResolveResult(entry.result)
			err := entry.err
			r.mu.Unlock()
			return res, err
		}
		if dEntry, ok := r.discoverCache[key]; ok && now.Before(dEntry.expiresAt) {
			res := cloneResolveResult(dEntry.autoResult)
			err := dEntry.autoErr
			r.mu.Unlock()
			return res, err
		}
		gen = r.gen
		r.mu.Unlock()
	}

	res, err := r.resolveAutoUncached(opts, pathVal, pathextVal, genericDirs, backendDirs)

	if cacheable && !errors.Is(err, exec.ErrDot) {
		r.mu.Lock()
		if r.gen == gen {
			r.evictResolveLocked(now)
			r.resolveCache[key] = cachedResolveEntry{
				result:    cloneResolveResult(res),
				err:       err,
				expiresAt: now.Add(r.cacheTTL),
			}
		}
		r.mu.Unlock()
	}
	return res, err
}

// Discover enumerates all unique Auto candidates in strict priority order and
// computes the effective resolution (honoring opts.Override if set).
// At most one candidate is marked Recommended, and it always equals Auto's
// pick (or none when Auto finds nothing or hits a non-ErrNotFound PATH error).
func (r *HarnessResolver) Discover(opts HarnessOptions) DiscoverResult {
	var autoRes ResolveResult
	var autoErr error
	var pathLookupErr error
	var candidates []BinaryCandidate
	var regEntries []string

	if strings.TrimSpace(opts.Command) == "" {
		autoRes = ResolveResult{Source: BinarySourceNotFound}
		autoErr = &exec.Error{Name: opts.Command, Err: exec.ErrNotFound}
	} else {
		pathVal, pathextVal := r.effectivePathVars(opts.Env)
		genericDirs := r.GenericDirectories(opts.Env)
		backendDirs := r.expandDirectories(opts.Directories, opts.Env)
		cacheable := r.isPathCacheable(opts.Env != nil, pathVal)
		key := r.autoCacheKey(opts.Command, opts.Env != nil, pathVal, pathextVal, genericDirs, backendDirs)

		now := r.now()
		var gen uint64
		hit := false
		if cacheable {
			r.mu.Lock()
			if entry, ok := r.discoverCache[key]; ok && now.Before(entry.expiresAt) {
				autoRes = cloneResolveResult(entry.autoResult)
				autoErr = entry.autoErr
				pathLookupErr = entry.pathLookupErr
				candidates = slices.Clone(entry.candidates)
				regEntries = slices.Clone(entry.regEntries)
				hit = true
			} else {
				gen = r.gen
			}
			r.mu.Unlock()
		}

		if !hit {
			autoRes, autoErr, pathLookupErr, candidates, regEntries = r.discoverAutoUncached(
				opts, pathVal, pathextVal, genericDirs, backendDirs,
			)
			if cacheable && !errors.Is(pathLookupErr, exec.ErrDot) {
				r.mu.Lock()
				if r.gen == gen {
					r.evictDiscoverLocked(now)
					r.discoverCache[key] = cachedDiscoverEntry{
						autoResult:    cloneResolveResult(autoRes),
						autoErr:       autoErr,
						pathLookupErr: pathLookupErr,
						candidates:    slices.Clone(candidates),
						regEntries:    slices.Clone(regEntries),
						expiresAt:     now.Add(r.cacheTTL),
					}
				}
				r.mu.Unlock()
			}
		}
	}

	if opts.Override != "" {
		cleaned, err := r.validateOverrideCached(opts.Override)
		if err != nil {
			return DiscoverResult{
				Resolved: ResolveResult{
					Source:              BinarySourceMissingOverride,
					ConfiguredOverride:  opts.Override,
					RegistryPathEntries: slices.Clone(regEntries),
				},
				Err:        err,
				AutoError:  pathLookupErr,
				Candidates: candidates,
			}
		}
		return DiscoverResult{
			Resolved: ResolveResult{
				Path:                cleaned,
				Source:              BinarySourceExplicit,
				ConfiguredOverride:  opts.Override,
				RegistryPathEntries: slices.Clone(regEntries),
			},
			Err:        nil,
			AutoError:  pathLookupErr,
			Candidates: candidates,
		}
	}

	return DiscoverResult{
		Resolved:   autoRes,
		Err:        autoErr,
		AutoError:  pathLookupErr,
		Candidates: candidates,
	}
}

func (r *HarnessResolver) lookupPATH(opts HarnessOptions) (string, error) {
	found, err := r.lookup(opts.Command, opts.Env)
	if err != nil {
		return "", err
	}
	// When an explicit environment is supplied, LookPath does not enforce
	// Go's exec.ErrDot rule for relative PATH entries. Reject any relative
	// result for a bare command name so CWD hijacking is refused consistently.
	if opts.Env != nil && !strings.ContainsAny(opts.Command, `/\`) && !isAbsForOS(r.goos, found) {
		return "", &exec.Error{Name: opts.Command, Err: exec.ErrDot}
	}
	return found, nil
}

func (r *HarnessResolver) resolveAutoUncached(
	opts HarnessOptions,
	pathVal, pathextVal string,
	genericDirs, backendDirs []string,
) (ResolveResult, error) {
	// 1. Process / caller PATH first.
	found, err := r.lookupPATH(opts)
	if err == nil {
		return ResolveResult{
			Path:   cleanForOS(r.goos, found),
			Source: BinarySourcePath,
		}, nil
	}
	// Fallback triggers ONLY on exec.ErrNotFound. Preserve exec.ErrDot and all
	// other lookup errors without accepting any path.
	if !errors.Is(err, exec.ErrNotFound) {
		return ResolveResult{Source: BinarySourceNotFound}, err
	}

	exts := extensionsForCommand(r.goos, opts.Command, pathextVal)
	probedDirs := make(map[string]struct{})
	for _, d := range splitPathListForOS(r.goos, pathVal) {
		if isAbsForOS(r.goos, d) {
			probedDirs[dirDedupKey(r.goos, d)] = struct{}{}
		}
	}

	// 2. Windows live Registry Path (zero subprocesses).
	regEntries := r.cachedRegistryPath(opts.Env)
	for _, dir := range regEntries {
		if !isAbsForOS(r.goos, dir) {
			continue
		}
		dk := dirDedupKey(r.goos, dir)
		if _, done := probedDirs[dk]; done {
			continue
		}
		probedDirs[dk] = struct{}{}
		if candidate, ok := r.probeDirFirst(dir, opts.Command, exts); ok {
			return ResolveResult{
				Path:                candidate,
				Source:              BinarySourceRegistryPath,
				RegistryPathEntries: slices.Clone(regEntries),
			}, nil
		}
	}

	// 3. Bounded platform generic directories.
	for _, dir := range genericDirs {
		dk := dirDedupKey(r.goos, dir)
		if _, done := probedDirs[dk]; done {
			continue
		}
		probedDirs[dk] = struct{}{}
		if candidate, ok := r.probeDirFirst(dir, opts.Command, exts); ok {
			return ResolveResult{
				Path:                candidate,
				Source:              BinarySourceHeuristic,
				RegistryPathEntries: slices.Clone(regEntries),
			}, nil
		}
	}

	// 4. Caller-supplied per-harness directories.
	for _, dir := range backendDirs {
		dk := dirDedupKey(r.goos, dir)
		if _, done := probedDirs[dk]; done {
			continue
		}
		probedDirs[dk] = struct{}{}
		if candidate, ok := r.probeDirFirst(dir, opts.Command, exts); ok {
			return ResolveResult{
				Path:                candidate,
				Source:              BinarySourceHeuristic,
				RegistryPathEntries: slices.Clone(regEntries),
			}, nil
		}
	}

	return ResolveResult{
		Source:              BinarySourceNotFound,
		RegistryPathEntries: slices.Clone(regEntries),
	}, &exec.Error{Name: opts.Command, Err: exec.ErrNotFound}
}

func (r *HarnessResolver) discoverAutoUncached(
	opts HarnessOptions,
	pathVal, pathextVal string,
	genericDirs, backendDirs []string,
) (ResolveResult, error, error, []BinaryCandidate, []string) {
	exts := extensionsForCommand(r.goos, opts.Command, pathextVal)
	seenFiles := make(map[string]struct{})
	probedDirs := make(map[string]struct{})
	var candidates []BinaryCandidate

	addCandidate := func(path string, source BinarySource) {
		cleaned := cleanForOS(r.goos, path)
		ck := r.canonicalFileKey(cleaned)
		if _, exists := seenFiles[ck]; exists {
			return
		}
		seenFiles[ck] = struct{}{}
		candidates = append(candidates, BinaryCandidate{
			Path:   cleaned,
			Source: source,
		})
	}

	// 1. Process / caller PATH first.
	var pathLookupErr error
	found, err := r.lookupPATH(opts)
	if err == nil {
		addCandidate(found, BinarySourcePath)
		for _, dir := range splitPathListForOS(r.goos, pathVal) {
			if !isAbsForOS(r.goos, dir) {
				continue
			}
			dk := dirDedupKey(r.goos, dir)
			if _, done := probedDirs[dk]; done {
				continue
			}
			probedDirs[dk] = struct{}{}
			for _, match := range r.probeDirAll(dir, opts.Command, exts) {
				addCandidate(match, BinarySourcePath)
			}
		}
	} else if !errors.Is(err, exec.ErrNotFound) {
		pathLookupErr = err
		// Still enumerate safe absolute PATH candidates for inspection while
		// keeping Auto failed (zero Recommended candidates).
		for _, dir := range splitPathListForOS(r.goos, pathVal) {
			if !isAbsForOS(r.goos, dir) {
				continue
			}
			dk := dirDedupKey(r.goos, dir)
			if _, done := probedDirs[dk]; done {
				continue
			}
			probedDirs[dk] = struct{}{}
			for _, match := range r.probeDirAll(dir, opts.Command, exts) {
				addCandidate(match, BinarySourcePath)
			}
		}
	} else {
		for _, dir := range splitPathListForOS(r.goos, pathVal) {
			if isAbsForOS(r.goos, dir) {
				probedDirs[dirDedupKey(r.goos, dir)] = struct{}{}
			}
		}
	}

	// 2. Windows live Registry Path.
	regEntries := r.cachedRegistryPath(opts.Env)
	for _, dir := range regEntries {
		if !isAbsForOS(r.goos, dir) {
			continue
		}
		dk := dirDedupKey(r.goos, dir)
		if _, done := probedDirs[dk]; done {
			continue
		}
		probedDirs[dk] = struct{}{}
		for _, match := range r.probeDirAll(dir, opts.Command, exts) {
			addCandidate(match, BinarySourceRegistryPath)
		}
	}

	// 3. Bounded platform generic directories.
	for _, dir := range genericDirs {
		dk := dirDedupKey(r.goos, dir)
		if _, done := probedDirs[dk]; done {
			continue
		}
		probedDirs[dk] = struct{}{}
		for _, match := range r.probeDirAll(dir, opts.Command, exts) {
			addCandidate(match, BinarySourceHeuristic)
		}
	}

	// 4. Caller-supplied per-harness directories.
	for _, dir := range backendDirs {
		dk := dirDedupKey(r.goos, dir)
		if _, done := probedDirs[dk]; done {
			continue
		}
		probedDirs[dk] = struct{}{}
		for _, match := range r.probeDirAll(dir, opts.Command, exts) {
			addCandidate(match, BinarySourceHeuristic)
		}
	}

	// Auto resolution failed with a non-ErrNotFound error (such as exec.ErrDot):
	// Auto selects nothing, so no candidate may be marked Recommended.
	if pathLookupErr != nil {
		return ResolveResult{
			Source:              BinarySourceNotFound,
			RegistryPathEntries: slices.Clone(regEntries),
		}, pathLookupErr, pathLookupErr, candidates, regEntries
	}

	if len(candidates) == 0 {
		return ResolveResult{
			Source:              BinarySourceNotFound,
			RegistryPathEntries: slices.Clone(regEntries),
		}, &exec.Error{Name: opts.Command, Err: exec.ErrNotFound}, nil, candidates, regEntries
	}

	candidates[0].Recommended = true
	autoRes := ResolveResult{
		Path:                candidates[0].Path,
		Source:              candidates[0].Source,
		RegistryPathEntries: slices.Clone(regEntries),
	}
	return autoRes, nil, nil, candidates, regEntries
}

func (r *HarnessResolver) cachedRegistryPath(env []string) []string {
	if r.readRegistryPath == nil {
		return nil
	}
	now := r.now()
	r.mu.Lock()
	if r.registryCache.valid && now.Before(r.registryCache.expiresAt) {
		raw := slices.Clone(r.registryCache.entries)
		r.mu.Unlock()
		return r.expandRegistryEntries(raw, env)
	}
	gen := r.gen
	r.mu.Unlock()

	raw, err := r.readRegistryPath()
	var cached []string
	if err == nil && len(raw) > 0 {
		cached = slices.Clone(raw)
	}

	r.mu.Lock()
	if r.gen == gen {
		r.registryCache = cachedRegistryEntry{
			valid:     true,
			entries:   slices.Clone(cached),
			expiresAt: now.Add(r.cacheTTL),
		}
	}
	r.mu.Unlock()
	return r.expandRegistryEntries(cached, env)
}

func cloneResolveResult(res ResolveResult) ResolveResult {
	res.RegistryPathEntries = slices.Clone(res.RegistryPathEntries)
	return res
}

func (r *HarnessResolver) evictResolveLocked(now time.Time) {
	if len(r.resolveCache) < r.maxCacheEntries {
		return
	}
	for k, v := range r.resolveCache {
		if !now.Before(v.expiresAt) {
			delete(r.resolveCache, k)
		}
	}
	for len(r.resolveCache) >= r.maxCacheEntries {
		var oldestKey string
		var oldestExp time.Time
		first := true
		for k, v := range r.resolveCache {
			if first || v.expiresAt.Before(oldestExp) {
				oldestKey, oldestExp, first = k, v.expiresAt, false
			}
		}
		if first {
			break
		}
		delete(r.resolveCache, oldestKey)
	}
}

func (r *HarnessResolver) evictDiscoverLocked(now time.Time) {
	if len(r.discoverCache) < r.maxCacheEntries {
		return
	}
	for k, v := range r.discoverCache {
		if !now.Before(v.expiresAt) {
			delete(r.discoverCache, k)
		}
	}
	for len(r.discoverCache) >= r.maxCacheEntries {
		var oldestKey string
		var oldestExp time.Time
		first := true
		for k, v := range r.discoverCache {
			if first || v.expiresAt.Before(oldestExp) {
				oldestKey, oldestExp, first = k, v.expiresAt, false
			}
		}
		if first {
			break
		}
		delete(r.discoverCache, oldestKey)
	}
}

func (r *HarnessResolver) evictOverridesLocked(now time.Time) {
	if len(r.overrideCache) < r.maxCacheEntries {
		return
	}
	for k, v := range r.overrideCache {
		if !now.Before(v.expiresAt) {
			delete(r.overrideCache, k)
		}
	}
	for len(r.overrideCache) >= r.maxCacheEntries {
		var oldestKey string
		var oldestExp time.Time
		first := true
		for k, v := range r.overrideCache {
			if first || v.expiresAt.Before(oldestExp) {
				oldestKey, oldestExp, first = k, v.expiresAt, false
			}
		}
		if first {
			break
		}
		delete(r.overrideCache, oldestKey)
	}
}
