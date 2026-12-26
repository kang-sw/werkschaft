package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsrationalecache"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// rationaleNoSlotHost marks a server as daemon-hosted without serving any
// session slot (the writer keeps its file path).
type rationaleNoSlotHost struct{}

func (rationaleNoSlotHost) OpenHostedSlot(string) (wsdashboard.HostedSlot, bool) { return nil, false }

// rationaleStreamOnlyRunner is real git without StreamGitStdin, like a test
// double that predates the cache.
type rationaleStreamOnlyRunner struct{ wsgit.StreamRunner }

// rationaleCacheRepo is a repository with a few rationale commits and a
// private cache home.
func rationaleCacheRepo(t *testing.T) (root, cacheHome string) {
	t.Helper()
	useLeadProfile(t)
	root = t.TempDir()
	initGit(t, root)
	cacheHome = filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cacheHome)
	commitDated(t, root, "2026-01-01", "seed\n\n## AI Context\n- wired the cached widget\n", map[string]string{"svc/widget.go": "package svc\n"})
	commitDated(t, root, "2026-01-02", "follow\n\n## AI Context\n- tuned the cached widget\n", map[string]string{"svc/other.go": "package svc\n"})
	return root, cacheHome
}

func rationaleCacheDB(t *testing.T, s *Server, root string) string {
	t.Helper()
	dir, err := wsstate.CloneProjectDir(s.stateOptions(), root)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, wsrationalecache.DBName)
}

func rationaleCacheQuery(t *testing.T, s *Server, root string, args map[string]any) string {
	t.Helper()
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	call := map[string]any{"session_key": key}
	for k, v := range args {
		call[k] = v
	}
	return toolText(t, callToolOnce(t, s, 2, "rationale.query", call))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestRationaleCacheInjectedServesPathlessQueryWithParity(t *testing.T) {
	root, cacheHome := rationaleCacheRepo(t)
	m := wsrationalecache.NewManager(wsrationalecache.Options{State: wsstate.Options{CacheHome: cacheHome}})
	t.Cleanup(func() { _ = m.Close() })
	cached := NewServerWithOptions(ServerOptions{Root: root, Version: "test", RationaleCache: m})
	closeCached := sync.OnceFunc(cached.Close)
	t.Cleanup(closeCached)
	uncached := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Live: rationaleNoSlotHost{}})
	t.Cleanup(uncached.Close)

	db := rationaleCacheDB(t, cached, root)
	if filepath.Base(db) != "rationale-cache-v3.db" {
		t.Fatalf("expected the isolated v3 cache, got %s", db)
	}
	for _, args := range []map[string]any{{}, {"query": "widget"}, {"query": "widget", "format": "json"}} {
		want := rationaleCacheQuery(t, uncached, root, args)
		got := rationaleCacheQuery(t, cached, root, args)
		if got != want {
			t.Fatalf("args %v: cached result differs\ncached:\n%s\nuncached:\n%s", args, got, want)
		}
	}
	if !fileExists(db) {
		t.Fatalf("injected cache wrote no %s after a synced query", db)
	}
	if fileExists(filepath.Join(filepath.Dir(db), "rationale-cache-v2.db")) {
		t.Fatal("injected cache created a legacy v2 cache file")
	}
	if cached.rationaleCacheOwned {
		t.Fatal("server claimed ownership of the injected manager")
	}
	// Close leaves an injected manager open for its daemon owner.
	closeCached()
	if err := m.Warm(context.Background(), nil, root); err != nil {
		t.Fatalf("injected manager after Server.Close: Warm = %v, want nil", err)
	}
}

func TestRationaleCacheStandaloneOwnsLazilyAndCloses(t *testing.T) {
	root, _ := rationaleCacheRepo(t)
	s := NewServer(root, "test")
	closeServer := sync.OnceFunc(s.Close)
	t.Cleanup(closeServer)
	db := rationaleCacheDB(t, s, root)
	if s.rationaleCache != nil || fileExists(db) {
		t.Fatalf("standalone server created a cache before any rationale.query (manager %v, db %v)", s.rationaleCache != nil, fileExists(db))
	}
	if text := rationaleCacheQuery(t, s, root, map[string]any{"query": "widget"}); text == "" {
		t.Fatal("empty rationale.query result")
	}
	s.rationaleCacheMu.Lock()
	m, owned := s.rationaleCache, s.rationaleCacheOwned
	s.rationaleCacheMu.Unlock()
	if m == nil || !owned {
		t.Fatalf("first rationale.query: manager %v owned %v, want an owned manager", m != nil, owned)
	}
	if !fileExists(db) {
		t.Fatalf("owned cache wrote no %s", db)
	}
	closeServer()
	if err := m.Warm(context.Background(), nil, root); !errors.Is(err, wsrationalecache.ErrClosed) {
		t.Fatalf("owned manager after Server.Close: Warm = %v, want ErrClosed", err)
	}
	if got := s.rationaleCacheManager(); got != nil {
		t.Fatal("a closed server created another cache manager")
	}
}

func TestRationaleCacheHostedWithoutInjectionUsesNone(t *testing.T) {
	root, _ := rationaleCacheRepo(t)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Live: rationaleNoSlotHost{}})
	t.Cleanup(s.Close)
	if text := rationaleCacheQuery(t, s, root, map[string]any{"query": "widget"}); text == "" {
		t.Fatal("empty rationale.query result")
	}
	if currentRationaleCache(s) != nil || fileExists(rationaleCacheDB(t, s, root)) {
		t.Fatal("daemon-hosted server without an injected manager used a cache")
	}
}

func TestRationaleCacheRunnerWithoutStdinGetsNone(t *testing.T) {
	root, _ := rationaleCacheRepo(t)
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	s.rationaleRunner = rationaleStreamOnlyRunner{wsgit.ExecRunner{}}
	if _, ok := s.rationaleRunner.(wsgit.StdinStreamRunner); ok {
		t.Fatal("fixture runner unexpectedly supports StreamGitStdin")
	}
	if text := rationaleCacheQuery(t, s, root, map[string]any{"query": "widget"}); text == "" {
		t.Fatal("empty rationale.query result")
	}
	if currentRationaleCache(s) != nil || fileExists(rationaleCacheDB(t, s, root)) {
		t.Fatal("a runner without StreamGitStdin created or used a cache")
	}
}

func TestRationaleCorpusCacheStandaloneOwnsLazilyAndClearsOnClose(t *testing.T) {
	root, _ := rationaleCacheRepo(t)
	s := NewServer(root, "test")
	closeServer := sync.OnceFunc(s.Close)
	t.Cleanup(closeServer)
	if got := currentRationaleCorpusCache(s); got != nil {
		t.Fatal("standalone server created a corpus cache before any rationale.query")
	}
	if text := rationaleCacheQuery(t, s, root, map[string]any{"query": "widget"}); text == "" {
		t.Fatal("empty rationale.query result")
	}
	held := currentRationaleCorpusCache(s)
	if held == nil || !rationaleCorpusOwned(s) {
		t.Fatalf("first rationale.query: corpus %v owned %v, want an owned corpus cache", held != nil, rationaleCorpusOwned(s))
	}
	if got := s.rationaleCorpusCache(); got != held {
		t.Fatal("accessor did not return the lazily owned corpus cache")
	}
	t.Cleanup(held.Clear)
	wantRationaleCorpusCounters(t, held, "first query", 1, 1, 1, 0)
	if text := rationaleCacheQuery(t, s, root, map[string]any{"query": "widget"}); text == "" {
		t.Fatal("empty repeated rationale.query result")
	}
	wantRationaleCorpusCounters(t, held, "repeated query", 1, 1, 1, 1)
	closeServer()
	wantRationaleCorpusCounters(t, held, "owner Close", 0, 1, 1, 1)
	if got := currentRationaleCorpusCache(s); got != nil {
		t.Fatal("closed server retained its owned corpus cache (want cleared and dropped)")
	}
	if got := s.rationaleCorpusCache(); got != nil {
		t.Fatal("a closed server created another corpus cache")
	}
	// Clear is a drop, not a poison: the formerly owned cache still serves a
	// direct query (its owner simply no longer holds it).
	result, err := wsrationale.Query(context.Background(), wsgit.ExecRunner{}, root, wsrationale.Options{Query: "widget", CorpusCache: held})
	if err != nil {
		t.Fatalf("cleared corpus cache query: %v", err)
	}
	if len(result.Threads) == 0 {
		t.Fatal("cleared corpus cache returned no threads")
	}
	wantRationaleCorpusCounters(t, held, "reuse after Close", 1, 2, 2, 1)
}

func TestRationaleCorpusCacheInjectedSiblingCloseDoesNotClear(t *testing.T) {
	root, _ := rationaleCacheRepo(t)
	corpus := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
	t.Cleanup(corpus.Clear)
	first := NewServerWithOptions(ServerOptions{Root: root, Version: "test", RationaleCorpusCache: corpus})
	closeFirst := sync.OnceFunc(first.Close)
	t.Cleanup(closeFirst)
	second := NewServerWithOptions(ServerOptions{Root: root, Version: "test", RationaleCorpusCache: corpus})
	t.Cleanup(second.Close)
	uncached := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Live: rationaleNoSlotHost{}})
	t.Cleanup(uncached.Close)

	if text := rationaleCacheQuery(t, first, root, map[string]any{"query": "widget"}); text == "" {
		t.Fatal("empty rationale.query result")
	}
	if got := first.rationaleCorpusCache(); got != corpus {
		t.Fatal("injected corpus cache was not the one resolved")
	}
	if rationaleCorpusOwned(first) {
		t.Fatal("server claimed ownership of the injected corpus cache")
	}
	wantRationaleCorpusCounters(t, corpus, "first server query", 1, 1, 1, 0)
	// A non-owning sibling's Close leaves the daemon-owned cache open and
	// still resolved by the surviving sibling, with uncached parity.
	closeFirst()
	wantRationaleCorpusCounters(t, corpus, "sibling Close", 1, 1, 1, 0)
	if got := second.rationaleCorpusCache(); got != corpus {
		t.Fatal("sibling Close dropped the injected corpus cache")
	}
	want := rationaleCacheQuery(t, uncached, root, map[string]any{"query": "widget"})
	if got := rationaleCacheQuery(t, second, root, map[string]any{"query": "widget"}); got != want {
		t.Fatalf("after sibling Close: cached result differs\ncached:\n%s\nuncached:\n%s", got, want)
	}
	wantRationaleCorpusCounters(t, corpus, "surviving sibling query", 1, 1, 1, 1)
	// The daemon owner can still Clear and reuse it.
	corpus.Clear()
	wantRationaleCorpusCounters(t, corpus, "owner Clear", 0, 1, 1, 1)
	if got := rationaleCacheQuery(t, second, root, map[string]any{"query": "widget", "format": "json"}); got == "" {
		t.Fatal("empty rationale.query result after owner Clear")
	}
	wantRationaleCorpusCounters(t, corpus, "query after owner Clear", 1, 2, 2, 1)
}

func TestRationaleCorpusCacheHostedWithoutInjectionUsesNone(t *testing.T) {
	root, _ := rationaleCacheRepo(t)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Live: rationaleNoSlotHost{}})
	t.Cleanup(s.Close)
	if text := rationaleCacheQuery(t, s, root, map[string]any{"query": "widget"}); text == "" {
		t.Fatal("empty rationale.query result")
	}
	if got := currentRationaleCorpusCache(s); got != nil {
		t.Fatal("daemon-hosted server without an injected corpus cache used one")
	}
	if got := s.rationaleCorpusCache(); got != nil {
		t.Fatal("daemon-hosted server without injection resolved a corpus cache")
	}
}

func TestRationaleCorpusCachePickaxeAndSiteStaySeparate(t *testing.T) {
	root, _ := rationaleCacheRepo(t)
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	pickaxe := rationaleCacheQuery(t, s, root, map[string]any{"pickaxe": "package svc"})
	if !strings.Contains(pickaxe, "cached widget") {
		t.Fatalf("pickaxe query did not map: %s", pickaxe)
	}
	if got := currentRationaleCorpusCache(s); got != nil {
		t.Fatal("pickaxe query created/used the corpus cache")
	}
	site := rationaleCacheQuery(t, s, root, map[string]any{"site": "svc/widget.go#L1"})
	if !strings.Contains(site, "site:") {
		t.Fatalf("site query did not map: %s", site)
	}
	if got := currentRationaleCorpusCache(s); got != nil {
		t.Fatal("site query created/used the corpus cache")
	}
	if text := rationaleCacheQuery(t, s, root, map[string]any{"query": "widget"}); text == "" {
		t.Fatal("empty rationale.query result")
	}
	if got := currentRationaleCorpusCache(s); got == nil || !rationaleCorpusOwned(s) {
		t.Fatal("default query did not lazily create an owned corpus cache")
	}
}

// wantRationaleCorpusCounters checks the residency and cumulative counters of
// c; bytes must be accounted exactly while an entry is retained.
func wantRationaleCorpusCounters(t *testing.T, c *wsrationale.CorpusCache, step string, entries, stores, misses, hits int64) {
	t.Helper()
	got := c.Counters()
	if got["entries"] != entries || got["stores"] != stores || got["misses"] != misses || got["hits"] != hits || (got["bytes"] > 0) != (entries > 0) {
		t.Fatalf("%s: counters=%v, want entries=%d stores=%d misses=%d hits=%d", step, got, entries, stores, misses, hits)
	}
}

func currentRationaleCache(s *Server) *wsrationalecache.Manager {
	s.rationaleCacheMu.Lock()
	defer s.rationaleCacheMu.Unlock()
	return s.rationaleCache
}

func currentRationaleCorpusCache(s *Server) *wsrationale.CorpusCache {
	s.rationaleCacheMu.Lock()
	defer s.rationaleCacheMu.Unlock()
	return s.rationaleCorpus
}

func rationaleCorpusOwned(s *Server) bool {
	s.rationaleCacheMu.Lock()
	defer s.rationaleCacheMu.Unlock()
	return s.rationaleCorpusOwned
}
