package mcp

import (
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsrationalecache"
)

// rationaleCacheManager resolves the rationale.query commit cache: the
// daemon-injected manager when one was given (ServerOptions.RationaleCache,
// never closed here); none for a daemon-hosted server without one; otherwise,
// for a standalone server, a manager created on the first call and owned by
// this server (Server.Close closes it). Nothing is created before the first
// rationale.query, so a standalone ws-mcp keeps zero startup overhead. The
// owned manager backfills lazily (its first incomplete query starts a
// detached backfill), as no daemon warm-up covers a standalone process.
func (s *Server) rationaleCacheManager() *wsrationalecache.Manager {
	s.rationaleCacheMu.Lock()
	defer s.rationaleCacheMu.Unlock()
	if s.rationaleCache != nil || s.rationaleCacheHosted || s.rationaleCacheClosed {
		return s.rationaleCache
	}
	s.rationaleCache = wsrationalecache.NewManager(wsrationalecache.Options{
		State:        s.stateOptions(),
		LazyBackfill: true,
		Log:          s.diag,
	})
	s.rationaleCacheOwned = true
	return s.rationaleCache
}

// rationaleCorpusCache resolves the rationale.query corpus/BM25 cache:
// the daemon-injected cache when one was given
// (ServerOptions.RationaleCorpusCache, never cleared here); nil for a
// daemon-hosted server without one (the legacy uncached path); otherwise,
// for a standalone server, a cache created on the first corpus query and
// owned by this server (Server.Close clears it). Nothing is created before
// the first default/path/text query, so a standalone ws-mcp keeps zero
// startup overhead. Unlike the commit manager it needs no git-stdin runner:
// wsrationale validates every hit against freshly acquired commits and
// exact live ticket bytes regardless of how those commits were acquired.
// Pickaxe and site queries never consult it (the dispatch leaves
// Options.CorpusCache nil for those modes).
func (s *Server) rationaleCorpusCache() *wsrationale.CorpusCache {
	s.rationaleCacheMu.Lock()
	defer s.rationaleCacheMu.Unlock()
	if s.rationaleCorpus != nil || s.rationaleCacheHosted || s.rationaleCacheClosed {
		return s.rationaleCorpus
	}
	s.rationaleCorpus = wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
	s.rationaleCorpusOwned = true
	return s.rationaleCorpus
}

// rationaleCommitSource is the cache-backed commit source for one
// rationale.query using runner, or nil when no cache applies: a runner that
// cannot feed git stdin (test doubles) or no resolvable manager. The runner is
// checked first so such a runner never creates an owned manager.
func (s *Server) rationaleCommitSource(runner wsgit.Runner) wsrationale.CommitSource {
	stdin, ok := runner.(wsgit.StdinStreamRunner)
	if !ok {
		return nil
	}
	m := s.rationaleCacheManager()
	if m == nil {
		return nil
	}
	return m.Source(stdin)
}

// closeRationaleCache closes an owned manager and clears an owned corpus
// cache and stops later calls from creating another; an injected manager or
// corpus cache stays open for its daemon owner (a sibling server sharing
// the daemon's corpus cache must not clear it on its own Close).
func (s *Server) closeRationaleCache() {
	s.rationaleCacheMu.Lock()
	s.rationaleCacheClosed = true
	var owned *wsrationalecache.Manager
	if s.rationaleCacheOwned {
		owned, s.rationaleCache = s.rationaleCache, nil
		s.rationaleCacheOwned = false
	}
	var ownedCorpus *wsrationale.CorpusCache
	if s.rationaleCorpusOwned {
		ownedCorpus, s.rationaleCorpus = s.rationaleCorpus, nil
		s.rationaleCorpusOwned = false
	}
	s.rationaleCacheMu.Unlock()
	if owned != nil {
		_ = owned.Close()
	}
	if ownedCorpus != nil {
		ownedCorpus.Clear()
	}
}
