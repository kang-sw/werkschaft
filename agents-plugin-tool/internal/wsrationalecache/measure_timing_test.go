//go:build timing

package wsrationalecache

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// TestMeasureCachedQuery reports cold build, warm cached, and uncached
// rationale.query latency plus the cache DB size for the repository at
// WS_RATIONALE_MEASURE_ROOT, using a throwaway cache home. It never asserts a
// duration.
func TestMeasureCachedQuery(t *testing.T) {
	root := os.Getenv("WS_RATIONALE_MEASURE_ROOT")
	if root == "" {
		t.Skip("set WS_RATIONALE_MEASURE_ROOT to a repository root")
	}
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{})
	runner := wsgit.ExecRunner{}
	ctx := context.Background()

	start := time.Now()
	if err := m.Warm(ctx, runner, root); err != nil {
		t.Fatal(err)
	}
	t.Logf("cold Warm (full backfill): %s", time.Since(start))

	dir, err := wsstate.CloneProjectDir(wsstate.Options{CacheHome: cacheHome}, root)
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if fi, err := os.Stat(filepath.Join(dir, DBName+suffix)); err == nil {
			size += fi.Size()
			t.Logf("db file %s%s: %d bytes", DBName, suffix, fi.Size())
		}
	}
	t.Logf("db total: %.1f MiB", float64(size)/(1<<20))

	cases := []struct {
		name string
		opts wsrationale.Options
	}{
		{"default", wsrationale.Options{}},
		{"text-query", wsrationale.Options{Query: "cache sqlite rationale"}},
		{"since-only", wsrationale.Options{Since: "2026-12-01"}},
	}
	for _, c := range cases {
		for run := 1; run <= 3; run++ {
			cached := c.opts
			cached.CommitSource = m.Source(runner)
			start := time.Now()
			res, err := wsrationale.Query(ctx, runner, root, cached)
			if err != nil {
				t.Fatal(err)
			}
			cachedDur := time.Since(start)

			start = time.Now()
			set, ok, err := m.Source(runner).Commits(ctx, root, wsrationale.CommitQuery{})
			if err != nil || !ok {
				t.Fatalf("source not served: ok=%v err=%v", ok, err)
			}
			sourceDur := time.Since(start)

			start = time.Now()
			uncachedRes, uncachedErr := wsrationale.Query(ctx, runner, root, c.opts)
			uncachedDur := time.Since(start)
			uncachedNote := ""
			if uncachedErr != nil {
				uncachedNote = " err=" + uncachedErr.Error()
			}
			t.Logf("%s run %d: cached_query=%s (scanned=%d truncated=%v) source_commits_full=%s (%d truncatedAt=%d) uncached_query=%s (scanned=%d truncated=%v)%s",
				c.name, run, cachedDur, res.ScannedCommits, res.Truncated, sourceDur, len(set.Commits), set.TruncatedAt, uncachedDur, uncachedRes.ScannedCommits, uncachedRes.Truncated, uncachedNote)
		}
	}
}
