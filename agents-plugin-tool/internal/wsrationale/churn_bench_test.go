package wsrationale

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// Matched allocation benchmarks for the wsrationale corpus/BM25 churn work.
// The fixture is a CommitSource supplying 300 commits plus 48 tickets on
// disk, queried with a tokenized text query so BM25 statistics are built
// over the full corpus. Every entrypoint here except the corpus-cache
// attach (churn_cache_bench_test.go) already existed before the change, so
// these files measure before and after via -overlay.

var churnBenchSink any

// churnBenchSource is a CommitSource returning a fixed set as-is.
type churnBenchSource struct{ set CommitSet }

func (s *churnBenchSource) Commits(_ context.Context, _ string, _ CommitQuery) (CommitSet, bool, error) {
	return s.set, true, nil
}

func churnBenchRationaleFixture(b *testing.B) (string, *churnBenchSource) {
	b.Helper()
	root := b.TempDir()
	filler := []string{
		"ranking refresh cadence for stale entries",
		"retention window for archived session records",
		"payload framing for streamed tool replies",
		"heartbeat scheduling for idle holder processes",
		"index compaction for the append-only event log",
		"backpressure handling for busy mailbox queues",
	}
	commits := make([]Commit, 0, 300)
	for i := 0; i < 300; i++ {
		month, day := i/28+1, i%28+1
		body := "## AI Context\n" +
			fmt.Sprintf("- caching allocation regexp cache decision %d for subsystem %d\n", i, i%12) +
			fmt.Sprintf("- %s note %d\n", filler[i%len(filler)], i) +
			fmt.Sprintf("- alpha ranking refresh decision %d\n", i)
		commits = append(commits, Commit{
			Hash:          fmt.Sprintf("%040x", i+1),
			ParentCount:   1,
			Date:          fmt.Sprintf("2026-%02d-%02d", month, day),
			CommitterUnix: 1767225600 + int64(i)*86400,
			CommitterTZ:   "+0000",
			Subject:       fmt.Sprintf("feat(core): caching allocation work %d", i),
			Body:          body,
			Paths:         []string{fmt.Sprintf("internal/mod%d/file_%d.go", i%12, i)},
		})
	}
	statusDirs := []string{"ready", ".done", "todo"}
	for i := 0; i < 48; i++ {
		stem := fmt.Sprintf("260101-feat-churn-%03d", i)
		content := "---\n" +
			fmt.Sprintf("title: Churn ticket %d about caching allocation\n", i) +
			"---\n\n## Decisions\n\n" +
			fmt.Sprintf("- caching allocation regexp decision for subsystem %d in `internal/mod%d/file_%d.go`\n", i, i%12, i) +
			fmt.Sprintf("- %s ticket note %d\n", filler[i%len(filler)], i) +
			fmt.Sprintf("- retention decision %d for archived records\n\n", i) +
			"## Rejected Alternatives\n\n" +
			fmt.Sprintf("- rejected unbounded retention for churn ticket %d\n", i)
		p := filepath.Join(root, "ai-docs", "tickets", statusDirs[i%len(statusDirs)], stem+".md")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return root, &churnBenchSource{set: CommitSet{Commits: commits}}
}

func churnBenchQueryOpts(src CommitSource) Options {
	return Options{
		Query:        "caching allocation regexp",
		CommitSource: src,
		Limit:        12,
	}
}

func BenchmarkChurnRationaleQuery(b *testing.B) {
	b.ReportAllocs()
	root, src := churnBenchRationaleFixture(b)
	opts := churnBenchQueryOpts(src)
	probe, err := Query(context.Background(), wsgit.ExecRunner{}, root, opts)
	if err != nil || len(probe.Threads) == 0 {
		b.Fatalf("fixture query: threads=%d err=%v", len(probe.Threads), err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := Query(context.Background(), wsgit.ExecRunner{}, root, opts)
		if err != nil {
			b.Fatal(err)
		}
		churnBenchSink = len(res.Threads)
	}
}

// BenchmarkChurnRationaleQueryWarmCache attaches a corpus cache through
// churnBenchWithCorpusCache (the one post-change helper; on the pre-change
// tree its no-op overlay makes this identical to the uncached benchmark)
// and warms it with one query before the timer starts, so the loop
// measures cache-hit validation plus assembly, not the first build.
func BenchmarkChurnRationaleQueryWarmCache(b *testing.B) {
	b.ReportAllocs()
	root, src := churnBenchRationaleFixture(b)
	opts := churnBenchWithCorpusCache(churnBenchQueryOpts(src))
	probe, err := Query(context.Background(), wsgit.ExecRunner{}, root, opts)
	if err != nil || len(probe.Threads) == 0 {
		b.Fatalf("fixture warm query: threads=%d err=%v", len(probe.Threads), err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := Query(context.Background(), wsgit.ExecRunner{}, root, opts)
		if err != nil {
			b.Fatal(err)
		}
		churnBenchSink = len(res.Threads)
	}
}
