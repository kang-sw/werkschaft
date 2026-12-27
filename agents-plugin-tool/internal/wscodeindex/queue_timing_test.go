//go:build timing

package wscodeindex

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestTimingWarmSearchQueueHold measures, on a synthetic clone large enough
// that a query costs measurable time, how long a warm Search (snapshot
// current, nothing dirty) holds the clone queue and how much of that is the
// query, then how 40 warm searches scale across 2 and 4 goroutines: through
// the Manager (serialized by the queue) and as direct queries on the store
// with every pooled connection kept idle, the ceiling any split that ran
// queries outside the queue could reach. It only logs; run with
// -tags timing -v.
//
// Recorded 2026-12-26 (16-core Apple Silicon, modernc.org/sqlite, 600
// files, 24k methods; ratios are sequential time over concurrent time):
//
//	query         warm search  query     queue hold  manager x2  x4    direct x2  x4
//	exact         354 µs       291 µs    351 µs      0.96        0.98  1.12       0.81
//	substring     24.3 ms      24.0 ms   24.2 ms     1.00        1.00  0.93       0.62
//	regex-ci      27.9 ms      27.6 ms   27.8 ms     1.01        1.00  1.01       0.76
//	outline-file  123 µs       91 µs     121 µs      1.13        1.27  0.97       0.54
//	outline-dir   3.42 ms      3.29 ms   3.42 ms     1.02        1.00  0.70       0.38
//
// The query is 76-99% of the hold, but concurrent reads of one store do
// not scale (they contend inside the driver, with every connection pooled),
// so the queue keeps holding each search's query. A prototype that held the
// queue only for refresh and snapshot bookkeeping (queue hold 10-60 µs)
// measured 0.40-0.95x at 4 goroutines and 0.74-1.28x at 2 through the
// Manager, with 2 or 4 idle connections alike.
func TestTimingWarmSearchQueueHold(t *testing.T) {
	useFakeClock(t) // keep every snapshot inside snapshotTTL: warm hits only
	const files, funcsPerFile = 600, 40
	src := map[string]string{}
	for i := 0; i < files; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, "package p%d\n\n", i/50)
		fmt.Fprintf(&b, "type Service%d struct{ n int }\n\n", i)
		for j := 0; j < funcsPerFile; j++ {
			fmt.Fprintf(&b, "func (s *Service%d) Process%dItem%d(x int) int { return s.n + x }\n\n", i, i, j)
		}
		src[fmt.Sprintf("pkg%02d/file%04d.go", i/50, i)] = b.String()
	}
	var (
		mu       sync.Mutex
		holdFrom time.Time
		holds    []time.Duration
	)
	hooks := managerHooks{
		acquired: func(op string) {
			if op == searchOp {
				mu.Lock()
				holdFrom = time.Now()
				mu.Unlock()
			}
		},
		released: func(op string) {
			if op == searchOp {
				mu.Lock()
				holds = append(holds, time.Since(holdFrom))
				mu.Unlock()
			}
		},
	}
	h := newManagerHarness(t, managerConfig{hooks: hooks}, "go")
	repo := newGitRepo(t, src)
	opts := h.opts(repo)
	start := time.Now()
	h.search(opts, "Process0Item0")
	t.Logf("cold index: %d files, %d methods, %v", files, files*funcsPerFile, time.Since(start))
	c := h.clone(h.shared)
	snap := c.snapshot(filepath.Clean(repo.root))
	// Every search below is warm and nothing else runs, so reading the
	// store handle and snapshot outside the queue races nothing.
	db, ref := c.db, snap.ref()
	db.SetMaxIdleConns(storeMaxOpenConns)
	t.Cleanup(func() { db.SetMaxIdleConns(storeMaxIdleConns) })

	queries := []struct {
		name string
		q    Query
	}{
		{"exact", Query{Pattern: "Process123Item7", Limit: 20}},
		{"substring", Query{Pattern: "Item3", Limit: 100}},
		{"regex-ci", Query{Pattern: "process1.*item2", CaseInsensitive: true, Limit: 100}},
		{"outline-file", Query{Scope: "pkg03/file0170.go", ScopeFile: true, Limit: 50}},
		{"outline-dir", Query{Scope: "pkg05", Limit: 100}},
	}
	median := func(d []time.Duration) time.Duration {
		s := append([]time.Duration(nil), d...)
		sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
		return s[len(s)/2]
	}
	ctx := context.Background()
	for _, tc := range queries {
		managed := func() error { _, err := h.m.Search(ctx, opts, tc.q); return err }
		direct := func() error { _, err := search(ctx, db, ref, tc.q); return err }
		timed := func(f func() error) time.Duration {
			s := time.Now()
			if err := f(); err != nil {
				t.Fatal(err)
			}
			return time.Since(s)
		}
		const reps = 40
		var searches, queriesOnly []time.Duration
		mu.Lock()
		holds = nil
		mu.Unlock()
		for i := 0; i < reps; i++ {
			searches = append(searches, timed(managed))
			queriesOnly = append(queriesOnly, timed(direct))
		}
		mu.Lock()
		hold := median(holds)
		mu.Unlock()

		// The same 40 calls sequentially and split across n goroutines.
		run := func(n int, f func() error) time.Duration {
			var wg sync.WaitGroup
			s := time.Now()
			for g := 0; g < n; g++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := 0; i < reps/n; i++ {
						if err := f(); err != nil {
							t.Error(err)
							return
						}
					}
				}()
			}
			wg.Wait()
			return time.Since(s)
		}
		run(storeMaxOpenConns, direct) // warm every pooled connection's cache
		ratios := func(f func() error) string {
			seq := run(1, f)
			return fmt.Sprintf("x2=%.2f x4=%.2f", float64(seq)/float64(run(2, f)), float64(seq)/float64(run(4, f)))
		}
		t.Logf("%-12s search=%-10v query=%-10v queueHold=%-10v query/hold=%3.0f%%  manager: %s  direct: %s",
			tc.name, median(searches), median(queriesOnly), hold, 100*float64(median(queriesOnly))/float64(hold),
			ratios(managed), ratios(direct))
	}
	t.Logf("refresh phases: %+v", h.m.RefreshPhaseStats())
}
