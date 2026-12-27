package wsrationalecache

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func oidSource(t *testing.T, src wsrationale.CommitSource) source {
	t.Helper()
	s, ok := src.(source)
	if !ok {
		t.Fatalf("unexpected source %T", src)
	}
	return s
}

func requireByOIDs(t *testing.T, src source, root string, want []wsrationale.Commit) {
	t.Helper()
	got, ok, err := src.CommitsByOIDs(context.Background(), root, hashes(want))
	if err != nil || !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("CommitsByOIDs: got %v ok=%v err=%v, want %v", hashes(got), ok, err, hashes(want))
	}
}

func requireNotByOIDs(t *testing.T, src source, root string, oids []string) {
	t.Helper()
	got, ok, err := src.CommitsByOIDs(context.Background(), root, oids)
	if err != nil || ok || got != nil {
		t.Fatalf("CommitsByOIDs: rows=%d ok=%v err=%v, want not served", len(got), ok, err)
	}
}

func gitVerbs(r *countingRunner) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.calls {
		out = append(out, c[0])
	}
	return out
}

func linearRepo(t *testing.T, n int) string {
	t.Helper()
	root := initRepo(t)
	addCommits(t, root, 1, n)
	return root
}

func addCommits(t *testing.T, root string, from, to int) {
	t.Helper()
	for i := from; i <= to; i++ {
		commitOn(t, root, fmt.Sprintf("2026-06-%02d", i), map[string]string{fmt.Sprintf("src/f%d.go", i): "x"},
			fmt.Sprintf("c%d\n\n## AI Context\n- decision %d\n", i, i))
	}
}

func TestLiteralPathCacheByOIDsParity(t *testing.T) {
	root := buildParityRepo(t)
	commitOn(t, root, "2026-03-21", map[string]string{"src-old/a.go": "other"}, "sibling\n\n## AI Context\n- sibling prefix\n")
	commitOn(t, root, "2026-03-22", map[string]string{"src/e.go": "e", "docs/extra.txt": "extra"},
		"mixed\n\n## AI Context\n- mixed change for 260105-feat-alpha\n")
	m := newTestManager(t, "", Options{DeltaLimit: 1000})
	src := m.Source(nil)
	corpus := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
	for pass := 0; pass < 2; pass++ { // pass 0 syncs cold, pass 1 reads warm
		for _, tc := range []struct {
			name string
			opts wsrationale.Options
		}{
			{"directory", wsrationale.Options{Paths: []string{"src"}}},
			{"recursive", wsrationale.Options{Paths: []string{"src/**"}}},
			{"side", wsrationale.Options{Paths: []string{"src/a.go"}}},
			{"secondary", wsrationale.Options{Paths: []string{"src/b.go"}}},
			{"octopus", wsrationale.Options{Paths: []string{"src/c.go"}}},
			{"union", wsrationale.Options{Paths: []string{"src/b.go", "docs/*"}, Order: "time"}},
			{"postfilter", wsrationale.Options{Paths: []string{"src/[ae].go"}, Limit: 1}},
			{"inheritance", wsrationale.Options{Paths: []string{"src/e.go"}, Detail: wsrationale.DetailFull}},
			{"since_default", wsrationale.Options{Paths: []string{"src"}, Since: "2026-03-05"}},
			{"since_commit", wsrationale.Options{Paths: []string{"src"}, Since: "2026-03-05", Kinds: []string{"commit"}}},
			{"empty", wsrationale.Options{Paths: []string{"absent"}}},
		} {
			for _, cache := range []*wsrationale.CorpusCache{nil, corpus} {
				want := runQuery(t, root, tc.opts)
				opts := tc.opts
				opts.CommitSource, opts.CorpusCache = src, cache
				r := &countingRunner{}
				got, err := wsrationale.Query(context.Background(), r, root, opts)
				if err != nil {
					t.Fatalf("pass %d %s: %v", pass, tc.name, err)
				}
				if wj, gj := wsrationale.FormatJSON(want), wsrationale.FormatJSON(got); wj != gj {
					t.Fatalf("pass %d %s corpus=%v:\nuncached %s\ncached   %s", pass, tc.name, cache != nil, wj, gj)
				}
				if want.ScannedCommits != got.ScannedCommits || want.Truncated != got.Truncated {
					t.Fatalf("pass %d %s scan stats: %d/%v want %d/%v", pass, tc.name, got.ScannedCommits, got.Truncated, want.ScannedCommits, want.Truncated)
				}
				// One walk selects OIDs; a second one would be the Git fallback.
				if len(r.calls) != 1 || !slices.Contains(r.calls[0], "--format=%H") {
					t.Fatalf("pass %d %s: source did not serve, calls %q", pass, tc.name, r.calls)
				}
			}
		}
	}
}

func TestCommitsByOIDsWarmReadListsNoHistory(t *testing.T) {
	root := buildParityRepo(t)
	m := newTestManager(t, "", Options{})
	if err := m.Warm(context.Background(), nil, root); err != nil {
		t.Fatal(err)
	}
	r := &countingRunner{}
	src := m.Source(r)
	opts := wsrationale.Options{Paths: []string{"src"}}
	want := runQuery(t, root, opts)
	opts.CommitSource = src
	if got := runQuery(t, root, opts); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if verbs := gitVerbs(r); !slices.Equal(verbs, []string{"rev-parse"}) {
		t.Fatalf("warm path query ran %v, want rev-parse only", verbs)
	}
	// The request order, not history order, is the result order.
	all := expectedCommits(t, root)
	slices.Reverse(all)
	requireByOIDs(t, oidSource(t, src), root, all[1:4])
}

func TestCommitsByOIDsSyncsDelta(t *testing.T) {
	root := linearRepo(t, 3)
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{})
	r := &countingRunner{}
	src := oidSource(t, m.Source(r))
	requireByOIDs(t, src, root, expectedCommits(t, root)[1:]) // cold
	if n := tipCount(t, m, cloneDir(t, cacheHome, root)); n != 1 {
		t.Fatalf("complete tips=%d after cold sync", n)
	}
	addCommits(t, root, 4, 4)
	r.reset()
	requireByOIDs(t, src, root, expectedCommits(t, root)[:2])
	if stdins := r.logStdins(); len(stdins) != 1 || lineCount(stdins[0]) != 1 {
		t.Fatalf("delta sync fetched %q", stdins)
	}
	if n := tipCount(t, m, cloneDir(t, cacheHome, root)); n != 2 {
		t.Fatalf("complete tips=%d after delta sync", n)
	}
	r.reset()
	requireByOIDs(t, src, root, expectedCommits(t, root))
	if verbs := gitVerbs(r); !slices.Equal(verbs, []string{"rev-parse"}) {
		t.Fatalf("warm read ran %v", verbs)
	}
}

func TestCommitsByOIDsGapStartsBackfill(t *testing.T) {
	root := linearRepo(t, 2)
	m := newTestManager(t, "", Options{DeltaLimit: 2})
	r := &countingRunner{}
	src := oidSource(t, m.Source(r))
	requireByOIDs(t, src, root, expectedCommits(t, root))
	addCommits(t, root, 3, 5)
	want := expectedCommits(t, root)
	r.reset()
	requireNotByOIDs(t, src, root, hashes(want))
	if stdins := r.logStdins(); len(stdins) != 0 {
		t.Fatalf("not-served query fetched %q", stdins)
	}
	opts := wsrationale.Options{Paths: []string{"src"}}
	assertParity(t, root, opts, m.Source(nil))

	m.EnableLazyBackfill()
	requireNotByOIDs(t, src, root, hashes(want))
	waitLazyIdle(t, m)
	requireByOIDs(t, src, root, want)
}

func TestCommitsByOIDsShallowBoundaryChange(t *testing.T) {
	origin := linearRepo(t, 2)
	commitOn(t, origin, "2026-06-03", map[string]string{"src/f1.go": "changed"}, "c3\n")
	commitOn(t, origin, "2026-06-04", map[string]string{"src/f4.go": "x"}, "c4\n")
	url := filepath.ToSlash(origin)
	if !strings.HasPrefix(url, "/") {
		url = "/" + url
	}
	clone := filepath.Join(t.TempDir(), "clone")
	runGit(t, origin, nil, "clone", "-q", "--depth", "2", "file://"+url, clone)

	m := newTestManager(t, "", Options{})
	src := oidSource(t, m.Source(nil))
	shallow := expectedCommits(t, clone)
	requireByOIDs(t, src, clone, shallow)

	runGit(t, clone, nil, "fetch", "-q", "--unshallow")
	full := expectedCommits(t, clone)
	if len(full) != 4 || reflect.DeepEqual(full[1].Paths, shallow[1].Paths) {
		t.Fatalf("fixture boundary paths did not change: %+v", full)
	}
	// The cached boundary row must not be served under the new fingerprint.
	requireByOIDs(t, src, clone, full[:2])
}

func TestCommitsByOIDsRejectsAndMisses(t *testing.T) {
	root := linearRepo(t, 3)
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{})
	r := &countingRunner{}
	src := oidSource(t, m.Source(r))
	if got, ok, err := src.CommitsByOIDs(context.Background(), root, nil); err != nil || !ok || got != nil {
		t.Fatalf("empty request: %v ok=%v err=%v", got, ok, err)
	}
	want := expectedCommits(t, root)
	oid := want[0].Hash
	for _, bad := range [][]string{{oid, oid}, {oid, "HEAD"}, {strings.ToUpper(strings.Repeat("a", 40))}, {""}} {
		requireNotByOIDs(t, src, root, bad)
	}
	if verbs := gitVerbs(r); len(verbs) != 0 {
		t.Fatalf("rejected requests ran git: %v", verbs)
	}
	requireByOIDs(t, src, root, want)
	requireNotByOIDs(t, src, root, []string{oid, strings.Repeat("0", 40)})
	// The miss dropped the tip hint; the next cold read restores it.
	dir := cloneDir(t, cacheHome, root)
	if n := tipCount(t, m, dir); n != 0 {
		t.Fatalf("complete tips=%d after miss", n)
	}
	requireByOIDs(t, src, root, want)
}

func TestCommitsByOIDsCappedHistory(t *testing.T) {
	root := linearRepo(t, 6)
	m := newTestManager(t, "", Options{MaxHistoryCommits: 4})
	src := oidSource(t, m.Source(nil))
	want := expectedCommits(t, root)
	// A cold capped cache syncs but does not answer the miss itself.
	requireNotByOIDs(t, src, root, hashes(want[:2]))
	requireByOIDs(t, src, root, want[:2])
	requireNotByOIDs(t, src, root, hashes(want[4:]))
}

func TestCommitsByOIDsBudgetRefusal(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	root, m, _, dir, want := payloadRepo(t, ctx)
	src := oidSource(t, m.Source(nil))
	requireByOIDs(t, src, root, want[:1])
	requireNotByOIDs(t, src, root, hashes(want))

	m.EnableLazyBackfill()
	requireNotByOIDs(t, src, root, hashes(want))
	waitLazyIdle(t, m)
	requireChecked(t, m, m.refusalKey(dir, want[0].Hash, oidRefusalScope), true)
	if m.wasReset(dir) || m.oversized(dir) {
		t.Fatal("decoded refusal triggered the size valve")
	}

	m.lazy.Store(false)
	m.opts.MaxDBBytes = 1
	requireNotByOIDs(t, src, root, hashes(want[:1]))
}

func TestCommitsByOIDsClosedAndCanceled(t *testing.T) {
	root := linearRepo(t, 2)
	m := newTestManager(t, "", Options{})
	src := oidSource(t, m.Source(nil))
	oids := hashes(expectedCommits(t, root))
	requireByOIDs(t, src, root, expectedCommits(t, root))

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, req := range [][]string{nil, oids} {
		if _, ok, err := src.CommitsByOIDs(canceled, root, req); ok || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled %d OIDs: ok=%v err=%v", len(req), ok, err)
		}
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	for _, req := range [][]string{nil, oids} {
		if _, ok, err := src.CommitsByOIDs(context.Background(), root, req); ok || !errors.Is(err, ErrClosed) {
			t.Fatalf("closed %d OIDs: ok=%v err=%v", len(req), ok, err)
		}
	}
}

func TestCommitsByOIDsConcurrentClose(t *testing.T) {
	root := linearRepo(t, 3)
	m := newTestManager(t, "", Options{})
	src := oidSource(t, m.Source(nil))
	want := expectedCommits(t, root)
	requireByOIDs(t, src, root, want)
	const readers = 4
	started := make(chan struct{}, readers)
	done := make(chan error, readers)
	for range [readers]struct{}{} {
		go func() {
			for first := true; ; first = false {
				got, ok, err := src.CommitsByOIDs(context.Background(), root, hashes(want))
				if first {
					started <- struct{}{}
				}
				if errors.Is(err, ErrClosed) {
					done <- nil
					return
				}
				if err != nil || !ok || !reflect.DeepEqual(got, want) {
					done <- fmt.Errorf("rows=%d ok=%v err=%v", len(got), ok, err)
					return
				}
			}
		}()
	}
	for range [readers]struct{}{} {
		wstestutil.WaitSignal(t, "reader started", started)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	for range [readers]struct{}{} {
		var err error
		wstestutil.Wait(t, "reader stopped", func() (bool, string) {
			select {
			case err = <-done:
				return true, ""
			default:
				return false, "reader still running"
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestDecodePathsExactCapacity(t *testing.T) {
	ctx := context.Background()
	dict := map[uint64]string{1: "a", 300: "b", 1 << 40: "c"}
	encode := func(ids ...uint64) []byte {
		var out []byte
		for _, id := range ids {
			out = binary.AppendUvarint(out, id)
		}
		return out
	}
	for _, empty := range [][]byte{nil, {}} {
		if got, err := decodePaths(ctx, empty, dict, &loadBudget{}); err != nil || got != nil {
			t.Fatalf("empty: %#v %v", got, err)
		}
	}
	ids := encode(1, 300, 1<<40, 300, 1)
	budget := &loadBudget{}
	got, err := decodePaths(ctx, ids, dict, budget)
	if err != nil || !slices.Equal(got, []string{"a", "b", "c", "b", "a"}) || cap(got) != len(got) || budget.bytes != 40 {
		t.Fatalf("got %q cap=%d bytes=%d err=%v", got, cap(got), budget.bytes, err)
	}
	if n := testing.AllocsPerRun(20, func() { _, _ = decodePaths(ctx, ids, dict, &loadBudget{}) }); n > 1 {
		t.Fatalf("allocations=%v, want one slice", n)
	}
	for _, tc := range []struct {
		name string
		ids  []byte
		want string
	}{
		{"truncated", []byte{1, 0x80}, "corrupt path_ids"},
		{"continuation_only", []byte{0x80, 0x80}, "corrupt path_ids"},
		{"unknown", encode(1, 2), "unknown path id 2"},
	} {
		if got, err := decodePaths(ctx, tc.ids, dict, &loadBudget{}); got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %q %v", tc.name, got, err)
		}
	}
	if got, err := decodePaths(ctx, ids, dict, &loadBudget{maxBytes: 16}); got != nil || !errors.Is(err, errLoadBound) {
		t.Fatalf("budget: %q %v", got, err)
	}
}
