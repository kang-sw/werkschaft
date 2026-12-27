package mcp

import (
	"errors"
	"runtime"
	"slices"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// fs_symbol_prefetch.go connects ws file writes and code.symbols
// to the code index manager's background refresh. A successful fs.write or
// fs.edit hints its target to an existing manager (never creating one), so
// the next code.symbols sees the write without waiting for the snapshot TTL; for
// a root that already holds a warm snapshot, the manager may refresh it in
// the background with Options this file prepares. On Windows, code.symbols also
// hands the manager a WatchPrefetch factory its subtree watcher uses after
// an external edit.
//
// Every prepared Options is independently owned and detached: a fresh
// guarded scope (the credential protection aliased under the root, as
// newFSSymbolScope does, composed with a copy of the session's cache guard
// whose lineage is resolved up front), a cloned environment, and settings
// resolved for that session. Nothing in it reaches the Server, a session,
// a request, or a request's Include or openers, so the manager may hold it
// past the call that produced it.

// fsSymbolWatchPrefetch reports whether code.symbols hands the manager a
// WatchPrefetch factory: only Windows has a subtree watcher that calls it.
var fsSymbolWatchPrefetch = runtime.GOOS == "windows"

// fsSymbolPrefetchSpec holds the immutable inputs of one root's background
// refresh. options builds fresh Options from it on every call.
type fsSymbolPrefetchSpec struct {
	root, sharedDir, cacheRoot string
	mirrorURL, localDir        string
	env                        []string
	// guard is a detached cache guard template: no lineage callback, no
	// explorer callback. options copies it for each refresh.
	guard *fsCacheGuard
}

// newFSSymbolPrefetchSpec captures one root's refresh inputs. env must be
// owned by the spec (the caller passes a copy); guard is copied. A disabled
// index or a missing guard yields nil, which prepares nothing.
func newFSSymbolPrefetchSpec(root, sharedDir, cacheRoot string, settings wsconfig.CodeIndexSettings, env []string, guard *fsCacheGuard) *fsSymbolPrefetchSpec {
	if !settings.Enabled || guard == nil {
		return nil
	}
	return &fsSymbolPrefetchSpec{
		root: root, sharedDir: sharedDir, cacheRoot: cacheRoot,
		mirrorURL: settings.MirrorURL, localDir: settings.LocalDir,
		env: env, guard: detachFSCacheGuard(guard),
	}
}

// detachFSCacheGuard copies g's judged roots and identity, resolving its
// session lineage now, so the copy keeps g's verdicts without retaining the
// callback that reaches the Server. g itself is left untouched.
func detachFSCacheGuard(g *fsCacheGuard) *fsCacheGuard {
	d := &fsCacheGuard{bound: g.bound, own: g.own, conversation: g.conversation, lineageRead: true}
	d.roots = make([]fsGuardRoot, len(g.roots))
	for i, r := range g.roots {
		d.roots[i] = fsGuardRoot{segments: slices.Clone(r.segments), state: r.state}
	}
	ids := g.lineageIDs
	if !g.lineageRead && g.lineage != nil {
		ids = g.lineage()
	}
	d.lineageIDs = slices.Clone(ids)
	return d
}

// fsSymbolCredError marks a refresh refused by the worktree credential link
// check, so code.symbols fails closed on it instead of degrading to offline.
type fsSymbolCredError struct{ err error }

func (e *fsSymbolCredError) Error() string { return e.err.Error() }

func (e *fsSymbolCredError) Unwrap() error { return e.err }

// options is optionsWithErr for a caller that skips a refused refresh,
// leaving the root dirty for the next code.symbols.
func (p *fsSymbolPrefetchSpec) options() (wscodeindex.Options, bool) {
	opts, err := p.optionsWithErr()
	return opts, err == nil
}

// optionsWithErr builds one background refresh's Options: the same worktree
// credential link check code.symbols runs before searching, then a fresh
// guarded opener equivalent to fsSymbolScope.openIndexed.
func (p *fsSymbolPrefetchSpec) optionsWithErr() (wscodeindex.Options, error) {
	if p == nil {
		return wscodeindex.Options{}, errors.New("code index refresh unavailable")
	}
	if err := wsdashboard.NewProviderCredentialProtection().CheckGitWorktreeCredentials(); err != nil {
		return wscodeindex.Options{}, &fsSymbolCredError{err: err}
	}
	guard := *p.guard
	protection := newFSProtection(&guard)
	protection.cred.AliasNamesUnder(p.root)
	sc := &fsSymbolScope{root: p.root, protection: protection}
	return wscodeindex.Options{
		Root: p.root, SharedDir: p.sharedDir, CacheRoot: p.cacheRoot,
		MirrorURL: p.mirrorURL, LocalDir: p.localDir,
		Env: slices.Clone(p.env), OpenDirty: sc.openIndexed,
	}, nil
}

// fsSymbolRefreshFactoryFor is the RefreshFactory code.symbols passes for
// sc's root on every OS, or nil with the index disabled or no protection.
// Manager.Search calls RefreshFactory synchronously on its own goroutine
// only when launching a detached refresh (never on warm hits) and never
// retains the closure, so the detached spec (and session lineage resolution)
// is built lazily when invoked, handing the detached refresh independently
// owned Options with none of the request's callbacks. env is copied here.
func fsSymbolRefreshFactoryFor(sc *fsSymbolScope, settings wsconfig.CodeIndexSettings, env []string) func() (wscodeindex.Options, error) {
	if !settings.Enabled || sc.protection == nil || sc.protection.guard == nil {
		return nil
	}
	root, sharedDir, cacheRoot := sc.root, sc.layout.SharedDir, sc.layout.CacheRoot
	guard := sc.protection.guard
	envCopy := slices.Clone(env)
	return func() (wscodeindex.Options, error) {
		spec := newFSSymbolPrefetchSpec(root, sharedDir, cacheRoot, settings, envCopy, guard)
		return spec.optionsWithErr()
	}
}

// fsSymbolWatchPrefetchFor is the WatchPrefetch factory code.symbols passes for
// sc's root, or nil off Windows or with the index disabled. env is the
// request's Env, copied here so the factory never shares it.
func fsSymbolWatchPrefetchFor(sc *fsSymbolScope, settings wsconfig.CodeIndexSettings, env []string) func() (wscodeindex.Options, bool) {
	if !fsSymbolWatchPrefetch || sc.protection == nil {
		return nil
	}
	spec := newFSSymbolPrefetchSpec(sc.root, sc.layout.SharedDir, sc.layout.CacheRoot, settings, slices.Clone(env), sc.protection.guard)
	if spec == nil {
		return nil
	}
	return spec.options
}

// hintCodeIndexWrite tells an existing code index manager that target (a
// committed fs.write or fs.edit's canonical absolute path) changed, so the
// next code.symbols re-reads it. key is the writing call's session key. The
// caller holds no admission lock: a background refresh's Options are
// prepared synchronously here, only for a root the manager holds warm.
func (s *Server) hintCodeIndexWrite(target, key string) {
	if target == "" {
		return
	}
	m := s.existingCodeIndexManager()
	if m == nil {
		return
	}
	m.HintWrite(target, func(root, sharedDir string) (wscodeindex.Options, bool) {
		return s.fsSymbolWritePrefetch(key, root, sharedDir)
	})
}

// fsSymbolWritePrefetch prepares a write-triggered refresh of root from the
// writing session's binding: settings resolved now, this server's
// environment, and a cache guard built for key.
func (s *Server) fsSymbolWritePrefetch(key, root, sharedDir string) (wscodeindex.Options, bool) {
	resolver := wsconfig.NewResolver(s.configOptions(), builtinConfigDefaults(), nil, nil)
	settings, err := wsconfig.ReadCodeIndexSettings(&resolver)
	if err != nil || !settings.Enabled {
		return wscodeindex.Options{}, false
	}
	cacheRoot, err := wsstate.CacheRoot(s.stateOptions())
	if err != nil {
		return wscodeindex.Options{}, false
	}
	spec := newFSSymbolPrefetchSpec(root, sharedDir, cacheRoot, settings, fsSymbolGitEnv(s.environ(), root), s.newFSCacheGuard(key))
	return spec.options()
}
