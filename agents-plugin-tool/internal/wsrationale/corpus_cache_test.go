package wsrationale

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// corpusFakeSource is a thread-safe CommitSource returning its set as-is
// (shared backing on purpose: mutation-isolation tests rely on it).
type corpusFakeSource struct {
	mu      sync.Mutex
	set     CommitSet
	queries []CommitQuery
}

func (s *corpusFakeSource) Commits(_ context.Context, _ string, q CommitQuery) (CommitSet, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append(s.queries, q)
	return s.set, true, nil
}

func (s *corpusFakeSource) replace(set CommitSet) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set = set
}

func (s *corpusFakeSource) lastQuery() CommitQuery {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queries) == 0 {
		return CommitQuery{}
	}
	return s.queries[len(s.queries)-1]
}

func corpusCommits() []Commit {
	return []Commit{
		{Hash: strings.Repeat("a", 40), Date: "2026-01-01", CommitterUnix: 1767225600, CommitterTZ: "+0000",
			Subject: "alpha seed", Body: "## AI Context\n- alpha decision for 260101-feat-alpha about caching\n- alpha ranking note\n",
			Paths: []string{"src/a.go"}},
		{Hash: strings.Repeat("b", 40), Date: "2026-01-02", CommitterUnix: 1767312000, CommitterTZ: "+0000",
			Subject: "beta work", Body: "## AI Context\n- beta decision for 260101-feat-beta about ranking\n",
			Paths: []string{"src/b.go", "docs/x.txt"}},
	}
}

func corpusTicketContent(text string) string {
	return "---\ntitle: Corpus ticket\n---\n\n## Decisions\n\n- " + text + "\n"
}

func corpusWriteTicket(t *testing.T, root, statusDir, stem, text string) string {
	t.Helper()
	rel := "ai-docs/tickets/" + statusDir + "/" + stem + ".md"
	writeFile(t, root, rel, corpusTicketContent(text))
	return filepath.Join(root, filepath.FromSlash(rel))
}

type corpusCacheStats struct {
	hits, misses, stores, bypasses, evictions uint64
	entries                                   int
	accounted                                 int64
}

func corpusStatsOf(c *CorpusCache) corpusCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	return corpusCacheStats{c.hits, c.misses, c.stores, c.bypasses, c.evictions, len(c.entries), c.accountedBytes}
}

func corpusOnlyEntry(t *testing.T, c *CorpusCache) *corpusCacheEntry {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	if len(c.entries) != 1 {
		t.Fatalf("cache entries = %d, want 1", len(c.entries))
	}
	for _, el := range c.entries {
		return el.Value.(*corpusCacheEntry)
	}
	t.Fatal("unreachable")
	return nil
}

// corpusParity runs the same options uncached (nil CorpusCache) and cached,
// requiring exact DeepEqual results including BM25 scores.
func corpusParity(t *testing.T, root string, opts Options) Result {
	t.Helper()
	bg := context.Background()
	wantOpts := opts
	wantOpts.CorpusCache = nil
	want, err := Query(bg, wsgit.ExecRunner{}, root, wantOpts)
	if err != nil {
		t.Fatalf("uncached Query(%+v): %v", opts, err)
	}
	got, err := Query(bg, wsgit.ExecRunner{}, root, opts)
	if err != nil {
		t.Fatalf("cached Query(%+v): %v", opts, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cached != uncached for %+v:\ncached   %+v\nuncached %+v", opts, got, want)
	}
	return got
}

func corpusRequireStats(t *testing.T, c *CorpusCache, want corpusCacheStats) {
	t.Helper()
	if got := corpusStatsOf(c); got != want {
		t.Fatalf("cache stats = %+v, want %+v", got, want)
	}
}

func TestCorpusCacheParityPostFiltersLazyStats(t *testing.T) {
	root := t.TempDir()
	corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket decision about caching layers")
	corpusWriteTicket(t, root, ".done", "260101-feat-beta", "beta ticket decision about ranking")
	src := &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}
	cache := NewCorpusCache(CorpusCacheLimits{})
	base := Options{CommitSource: src, CorpusCache: cache}

	corpusParity(t, root, base)
	corpusRequireStats(t, cache, corpusCacheStats{misses: 1, stores: 1, entries: 1, accounted: corpusOnlyEntry(t, cache).size})
	if entry := corpusOnlyEntry(t, cache); entry.stats != nil {
		t.Fatal("BM25 stats built without a text query; stats must be lazy")
	}

	// Same corpus key (text queries scan full history with no pathspecs):
	// the first text query hits, builds stats, and retains them.
	text := base
	text.Query = "alpha"
	corpusParity(t, root, text)
	entry := corpusOnlyEntry(t, cache)
	if entry.stats == nil {
		t.Fatal("BM25 stats missing after text query")
	}
	firstStats := entry.stats
	if st := corpusStatsOf(cache); st.hits != 1 || st.misses != 1 {
		t.Fatalf("after text query stats = %+v, want 1 hit + 1 miss", st)
	}

	variants := []Options{
		{Query: "beta"},
		{Query: "alpha", Kinds: []string{"ticket"}},
		{Query: "alpha", Kinds: []string{"commit"}},
		{Query: "alpha", Stems: []string{"260101-feat-alpha"}},
		{Query: "alpha", ExcludeStem: "260101-feat-alpha"},
		{Query: "alpha", Paths: []string{"**/*.go"}},
		{Query: "alpha", Paths: []string{"**/*.txt"}},
		{Query: "alpha", Limit: 1},
		{Query: "alpha", Order: "time"},
		{Query: "alpha", Before: "2026-01-02"},
		{Query: "alpha", Until: "2026-01-01"},
		{Query: "alpha", Detail: DetailFull},
	}
	for i, v := range variants {
		v.CommitSource = src
		v.CorpusCache = cache
		corpusParity(t, root, v)
		if st := corpusStatsOf(cache); st.hits != uint64(2+i) || st.misses != 1 || st.stores != 1 {
			t.Fatalf("variant %d (%+v): stats = %+v, want hit %d and no new miss/store", i, v, st, 2+i)
		}
	}
	if got := corpusOnlyEntry(t, cache); got.stats != firstStats {
		t.Fatal("BM25 stats rebuilt or replaced across post-filter hits")
	}
	// A non-text query after stats exist still hits the same entry.
	corpusParity(t, root, base)
	if st := corpusStatsOf(cache); st.hits != uint64(2+len(variants)) || st.misses != 1 {
		t.Fatalf("stats after non-text hit = %+v", st)
	}
}

func TestCorpusCacheSourceChangesInvalidate(t *testing.T) {
	root := t.TempDir()
	corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket decision about caching layers")

	steps := []struct {
		name        string
		truncatedAt int
		mutate      func([]Commit) []Commit
	}{
		{"body", 0, func(c []Commit) []Commit {
			c[0].Body = strings.Replace(c[0].Body, "alpha decision", "omega decision", 1)
			return c
		}},
		{"subject", 0, func(c []Commit) []Commit { c[0].Subject = "alpha renamed"; return c }},
		{"date", 0, func(c []Commit) []Commit { c[0].Date = "2026-01-04"; return c }},
		{"committer_unix", 0, func(c []Commit) []Commit { c[0].CommitterUnix += 7200; return c }},
		{"parent_count", 0, func(c []Commit) []Commit { c[0].ParentCount = 3; return c }},
		{"paths", 0, func(c []Commit) []Commit { c[0].Paths = []string{"src/z.go"}; return c }},
		{"order", 0, func(c []Commit) []Commit { c[0], c[1] = c[1], c[0]; return c }},
		{"hash_head_movement", 0, func(c []Commit) []Commit { c[0].Hash = strings.Repeat("c", 40); return c }},
		{"add_commit", 0, func(c []Commit) []Commit {
			head := Commit{Hash: strings.Repeat("d", 40), Date: "2026-01-03", CommitterUnix: 1767398400, CommitterTZ: "+0000",
				Subject: "alpha new head", Body: "## AI Context\n- alpha new head decision\n", Paths: []string{"src/d.go"}}
			return append([]Commit{head}, c...)
		}},
		{"remove_commit", 0, func(c []Commit) []Commit { return c[1:] }},
		{"same_head_truncation", 5, func(c []Commit) []Commit { return c }},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			src := &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}
			cache := NewCorpusCache(CorpusCacheLimits{})
			opts := Options{CommitSource: src, CorpusCache: cache}
			corpusParity(t, root, opts)
			corpusParity(t, root, opts) // hit

			before := corpusStatsOf(cache)
			src.replace(CommitSet{Commits: step.mutate(corpusCommits()), TruncatedAt: step.truncatedAt})
			res := corpusParity(t, root, opts)
			if step.truncatedAt > 0 {
				wantNote := "truncated at " + strconv.Itoa(step.truncatedAt)
				if !res.Truncated || !slices.Contains(res.Omitted, wantNote) {
					t.Fatalf("same-head truncation not reported: %+v, want omitted %q", res, wantNote)
				}
			}
			if st := corpusStatsOf(cache); st.misses != before.misses+1 || st.hits != before.hits {
				t.Fatalf("source change did not miss exactly once: before %+v after %+v", before, st)
			}
			corpusParity(t, root, opts)
			if st := corpusStatsOf(cache); st.hits != before.hits+1 || st.misses != before.misses+1 {
				t.Fatalf("rebuilt corpus did not hit on repeat: before %+v after %+v", before, st)
			}
		})
	}
}

func TestCorpusCacheHeadMovementRealGit(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{
		"src/a.go": "package a\n",
		"ai-docs/tickets/ready/260101-feat-alpha.md": corpusTicketContent("alpha first head decision"),
	}, "first\n\n## AI Context\n- alpha decision one for 260101-feat-alpha\n")
	cache := NewCorpusCache(CorpusCacheLimits{})
	opts := Options{CorpusCache: cache}
	corpusParity(t, root, opts)
	corpusParity(t, root, opts)
	head1 := gitOutput(t, root, nil, "rev-parse", "HEAD")

	commitFixture(t, root, "2026-01-02", map[string]string{"src/b.go": "package b\n"},
		"second\n\n## AI Context\n- alpha decision two for 260101-feat-alpha\n")
	if head2 := gitOutput(t, root, nil, "rev-parse", "HEAD"); head2 == head1 {
		t.Fatal("fixture HEAD did not move")
	}
	before := corpusStatsOf(cache)
	corpusParity(t, root, opts)
	corpusParity(t, root, opts)
	if st := corpusStatsOf(cache); st.misses != before.misses+1 || st.hits != before.hits+1 {
		t.Fatalf("HEAD movement stats: before %+v after %+v, want one miss then one hit", before, st)
	}
}

func TestCorpusCacheTicketLiveEdits(t *testing.T) {
	root := t.TempDir()
	corpusWriteTicket(t, root, "idea", "260101-feat-idea", "idea alphaaaa decision")
	todoPath := corpusWriteTicket(t, root, "todo", "260102-feat-todo", "todo alphaaaa decision")
	alphaPath := corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alphaaaa ticket decision")
	corpusWriteTicket(t, root, "wip", "260103-feat-wip", "legacy wip alphaaaa decision")
	corpusWriteTicket(t, root, ".done", "260104-feat-done", "archived alphaaaa decision")
	corpusWriteTicket(t, root, ".dropped", "260105-feat-dropped", "dropped alphaaaa decision")

	src := &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}
	cache := NewCorpusCache(CorpusCacheLimits{})
	opts := Options{CommitSource: src, CorpusCache: cache}
	corpusParity(t, root, opts)
	corpusParity(t, root, opts) // hit

	step := func(name string, mutate func(t *testing.T)) {
		t.Run(name, func(t *testing.T) {
			before := corpusStatsOf(cache)
			mutate(t)
			corpusParity(t, root, opts)
			if st := corpusStatsOf(cache); st.misses != before.misses+1 || st.hits != before.hits {
				t.Fatalf("ticket change %s did not miss exactly once: before %+v after %+v", name, before, st)
			}
			corpusParity(t, root, opts)
			if st := corpusStatsOf(cache); st.hits != before.hits+1 {
				t.Fatalf("ticket change %s did not hit on repeat: before %+v after %+v", name, before, corpusStatsOf(cache))
			}
		})
	}
	step("same_size_mtime_edit", func(t *testing.T) {
		info, err := os.Stat(alphaPath)
		if err != nil {
			t.Fatal(err)
		}
		old, err := os.ReadFile(alphaPath)
		if err != nil {
			t.Fatal(err)
		}
		edited := strings.Replace(string(old), "alphaaaa", "omega999", 1)
		if len(edited) != len(old) {
			t.Fatalf("fixture edit changed size: %d -> %d", len(old), len(edited))
		}
		if err := os.WriteFile(alphaPath, []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(alphaPath, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(alphaPath)
		if err != nil {
			t.Fatal(err)
		}
		if after.Size() != info.Size() || after.ModTime().Unix() != info.ModTime().Unix() {
			t.Fatalf("edit preserved neither size nor mtime: before %d/%v after %d/%v", info.Size(), info.ModTime(), after.Size(), after.ModTime())
		}
	})
	step("create_ready", func(t *testing.T) {
		corpusWriteTicket(t, root, "ready", "260106-feat-new", "created alphaaaa decision")
	})
	step("delete_todo", func(t *testing.T) {
		if err := os.Remove(todoPath); err != nil {
			t.Fatal(err)
		}
	})
	step("ready_to_legacy_wip", func(t *testing.T) {
		next := filepath.Join(root, "ai-docs", "tickets", "wip", "260101-feat-alpha.md")
		if err := os.Rename(alphaPath, next); err != nil {
			t.Fatal(err)
		}
		alphaPath = next
	})
	step("wip_to_archive_done", func(t *testing.T) {
		next := filepath.Join(root, "ai-docs", "tickets", ".done", "260101-feat-alpha.md")
		if err := os.Rename(alphaPath, next); err != nil {
			t.Fatal(err)
		}
		alphaPath = next
	})
	step("edit_archived", func(t *testing.T) {
		old, err := os.ReadFile(alphaPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(alphaPath, append(old, []byte("\n- archived omega999 extra line\n")...), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	step("create_dropped", func(t *testing.T) {
		corpusWriteTicket(t, root, ".dropped", "260107-feat-drop2", "created dropped alphaaaa decision")
	})
}

func TestCorpusCacheEvictionClearOversize(t *testing.T) {
	src := &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}

	// Count eviction at Query level: distinct roots are distinct keys, and a
	// hit promotes its entry so the other root is the LRU victim.
	countCache := NewCorpusCache(CorpusCacheLimits{MaxEntries: 2, MaxBytes: 1 << 20})
	rootA, rootB, rootC := t.TempDir(), t.TempDir(), t.TempDir()
	q := func(root string) {
		t.Helper()
		corpusParity(t, root, Options{CommitSource: src, CorpusCache: countCache})
	}
	q(rootA)
	q(rootB)
	if st := corpusStatsOf(countCache); st.entries != 2 || st.misses != 2 {
		t.Fatalf("after two roots stats = %+v, want 2 entries/2 misses", st)
	}
	q(rootA) // hit, promotes A
	q(rootC) // miss, evicts B
	if st := corpusStatsOf(countCache); st.entries != 2 || st.evictions != 1 || st.hits != 1 || st.misses != 3 {
		t.Fatalf("after LRU eviction stats = %+v, want B evicted", st)
	}
	q(rootA) // still a hit
	q(rootB) // miss again, evicts C
	if st := corpusStatsOf(countCache); st.entries != 2 || st.evictions != 2 || st.hits != 2 || st.misses != 4 {
		t.Fatalf("after second eviction stats = %+v", st)
	}

	// Byte eviction and oversize admission at put level with crafted sizes.
	byteCache := NewCorpusCache(CorpusCacheLimits{MaxEntries: 10, MaxBytes: 100})
	put := func(root string, size int64) *corpusCacheEntry {
		return &corpusCacheEntry{key: corpusCacheKey{root: root}, size: size}
	}
	byteCache.put(put("a", 60))
	byteCache.put(put("b", 60)) // 120 > 100: evict LRU ("a")
	if st := corpusStatsOf(byteCache); st.entries != 1 || st.accounted != 60 || st.evictions != 1 {
		t.Fatalf("byte eviction stats = %+v, want only the 60-byte entry retained", st)
	}
	if byteCache.lookup(corpusCacheKey{root: "a"}) != nil {
		t.Fatal("byte-evicted entry still present")
	}
	byteCache.put(put("c", 101)) // alone exceeds the byte bound: bypass
	if st := corpusStatsOf(byteCache); st.bypasses != 1 || st.entries != 1 || st.accounted != 60 {
		t.Fatalf("oversize put stats = %+v, want one bypass and no retention", st)
	}
	byteCache.put(put("b", 10)) // same-key replacement reprices the entry
	if st := corpusStatsOf(byteCache); st.entries != 1 || st.accounted != 10 || st.stores != 3 {
		t.Fatalf("same-key replacement stats = %+v, want accounted 10 / stores 3", st)
	}

	// Clear drops entries and accounted bytes but preserves counters.
	clearCache := NewCorpusCache(CorpusCacheLimits{})
	clearOpts := Options{CommitSource: src, CorpusCache: clearCache}
	corpusParity(t, rootA, clearOpts)
	corpusParity(t, rootA, clearOpts)
	before := corpusStatsOf(clearCache)
	clearCache.Clear()
	cleared := corpusStatsOf(clearCache)
	if cleared.entries != 0 || cleared.accounted != 0 || cleared.hits != before.hits ||
		cleared.misses != before.misses || cleared.stores != before.stores {
		t.Fatalf("after Clear stats = %+v, want empty working set with counters preserved from %+v", cleared, before)
	}
	corpusParity(t, rootA, clearOpts)
	corpusParity(t, rootA, clearOpts)
	if st := corpusStatsOf(clearCache); st.misses != before.misses+1 || st.hits != before.hits+1 || st.entries != 1 {
		t.Fatalf("after Clear rebuild stats = %+v", st)
	}

	// Oversize at Query level: results stay exact, nothing is retained.
	tiny := NewCorpusCache(CorpusCacheLimits{MaxEntries: 4, MaxBytes: 1})
	tinyOpts := Options{CommitSource: src, CorpusCache: tiny}
	corpusParity(t, rootA, tinyOpts)
	corpusParity(t, rootA, tinyOpts)
	corpusRequireStats(t, tiny, corpusCacheStats{misses: 2, bypasses: 2})
}

func TestCorpusCacheMutationIsolation(t *testing.T) {
	root := t.TempDir()
	corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket decision about caching")
	backing := corpusCommits()
	src := &corpusFakeSource{set: CommitSet{Commits: backing}}
	cache := NewCorpusCache(CorpusCacheLimits{})
	opts := Options{CommitSource: src, CorpusCache: cache, Detail: DetailFull}
	// The oracle needs its own source backing: uncached records alias the
	// source's Paths slices, and this test mutates src's backing below.
	wantSrc := &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}
	want := query(t, root, Options{CommitSource: wantSrc, Detail: DetailFull})

	got := query(t, root, opts)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("first cached result differs:\n got %+v\nwant %+v", got, want)
	}
	// Mutating the returned page must not poison retained records.
	mutated := false
	for i := range got.Threads {
		if len(got.Threads[i].Paths) > 0 {
			got.Threads[i].Paths[0] = "evil.go"
			mutated = true
		}
		for j := range got.Threads[i].Records {
			rec := &got.Threads[i].Records[j]
			if len(rec.Paths) > 0 {
				rec.Paths[0] = "evil.go"
				mutated = true
			}
			if len(rec.Stems) > 0 {
				rec.Stems[0] = "evil-stem"
				mutated = true
			}
			if len(rec.OtherStems) > 0 {
				rec.OtherStems[0] = "evil-stem"
				mutated = true
			}
		}
	}
	if !mutated {
		t.Fatal("fixture produced no mutable record slices to poison")
	}
	if again := query(t, root, opts); !reflect.DeepEqual(again, want) {
		t.Fatalf("output mutation poisoned the cache:\n got %+v\nwant %+v", again, want)
	}
	if st := corpusStatsOf(cache); st.hits != 1 {
		t.Fatalf("output mutation broke the hit: %+v", st)
	}

	// Mutating the source's backing after the store must not rewrite the
	// snapshot: a fresh equal source set still validates as a hit.
	backing[0].Body = "## AI Context\n- evil mutated alpha\n"
	backing[0].Subject = "evil subject"
	backing[0].Paths[0] = "evil.go"
	src.replace(CommitSet{Commits: corpusCommits()})
	if again := query(t, root, opts); !reflect.DeepEqual(again, want) {
		t.Fatalf("source mutation rewrote the snapshot:\n got %+v\nwant %+v", again, want)
	}
	if st := corpusStatsOf(cache); st.hits != 2 || st.misses != 1 {
		t.Fatalf("source mutation produced %v hits/%v misses, want a detached snapshot hit", st.hits, st.misses)
	}
}

func TestCorpusCacheConcurrentUse(t *testing.T) {
	root := t.TempDir()
	corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket decision about caching")
	src := &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}
	cache := NewCorpusCache(CorpusCacheLimits{})
	variants := []Options{
		{Query: "alpha"}, {Query: "beta"}, {}, {Query: "alpha", Limit: 1}, {Kinds: []string{"ticket"}},
	}
	wants := make([]Result, len(variants))
	for i, v := range variants {
		v.CommitSource = src
		wants[i] = query(t, root, v)
	}
	warm := variants[0]
	warm.CommitSource = src
	warm.CorpusCache = cache
	query(t, root, warm)
	query(t, root, warm) // guaranteed hit before racing

	const workers, iters = 8, 12
	var wg sync.WaitGroup
	var mismatches atomic.Int64
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				idx := (w + i) % len(variants)
				o := variants[idx]
				o.CommitSource = src
				o.CorpusCache = cache
				res, err := Query(context.Background(), wsgit.ExecRunner{}, root, o)
				if err != nil || !reflect.DeepEqual(res, wants[idx]) {
					mismatches.Add(1)
				}
			}
		}(w)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iters; i++ {
			cache.Clear()
		}
	}()
	wg.Wait()
	if n := mismatches.Load(); n != 0 {
		t.Fatalf("concurrent use produced %d mismatched results", n)
	}
	if st := corpusStatsOf(cache); st.hits == 0 {
		t.Fatal("concurrent use recorded no cache hits")
	}
}

func TestCorpusCacheCancellationWarmedHit(t *testing.T) {
	prev := scanTimeout
	scanTimeout = 0
	t.Cleanup(func() { scanTimeout = prev })

	root := t.TempDir()
	corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket decision about caching")
	src := &corpusFakeSource{set: CommitSet{Commits: corpusCommits()[:1]}}
	cache := NewCorpusCache(CorpusCacheLimits{})
	opts := Options{CommitSource: src, CorpusCache: cache}
	want := query(t, root, Options{CommitSource: src})
	query(t, root, opts) // miss + store
	query(t, root, opts) // hit
	before := corpusStatsOf(cache)
	if before.hits != 1 || before.misses != 1 {
		t.Fatalf("warm stats = %+v, want 1 hit + 1 miss", before)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Query(canceled, wsgit.ExecRunner{}, root, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled warmed query err = %v, want context.Canceled", err)
	}

	// Synthetic countdown expiring inside validateCorpus on the warmed hit:
	// Err calls before it are source loop (1), post-acquisition (2), commit
	// digest entry + loop (3-4), and ticket digest entry + first file (5-6);
	// the validation check (7th) must expire the context.
	ctx := newCountdownContext(6, context.Canceled)
	defer ctx.cancel()
	res, err := Query(ctx, wsgit.ExecRunner{}, root, opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("countdown warmed query err = %v (stats %+v), want context.Canceled", err, corpusStatsOf(cache))
	}
	if strings.Contains(err.Error(), "timed out") {
		t.Fatalf("cancellation misclassified as timeout: %q", err.Error())
	}
	if !reflect.DeepEqual(res, Result{}) {
		t.Fatalf("canceled warmed query returned a result: %+v", res)
	}
	corpusRequireStats(t, cache, before)

	if again := query(t, root, opts); !reflect.DeepEqual(again, want) {
		t.Fatalf("cache broken by canceled hit:\n got %+v\nwant %+v", again, want)
	}
	if st := corpusStatsOf(cache); st.hits != before.hits+1 {
		t.Fatalf("post-cancel stats = %+v, want one more hit", st)
	}
}

func TestCorpusCacheReadErrorWarmedHit(t *testing.T) {
	root := t.TempDir()
	ticketPath := corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket decision about caching")
	src := &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}
	cache := NewCorpusCache(CorpusCacheLimits{})
	opts := Options{CommitSource: src, CorpusCache: cache}
	want := query(t, root, Options{CommitSource: src})
	query(t, root, opts)
	query(t, root, opts) // hit
	before := corpusStatsOf(cache)

	orig, err := os.ReadFile(ticketPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(ticketPath); err != nil {
		t.Fatal(err)
	}
	// A dangling symlink is an OS-safe read error: ReadDir lists it, ReadFile
	// fails on every platform. Skip when the host cannot create symlinks.
	if err := os.Symlink(filepath.Join(root, "no-such-target"), ticketPath); err != nil {
		t.Skipf("symlinks unavailable here: %v", err)
	}
	if _, err := Query(context.Background(), wsgit.ExecRunner{}, root, opts); err == nil {
		t.Fatal("cached query swallowed the ticket read error")
	}
	if _, err := Query(context.Background(), wsgit.ExecRunner{}, root, Options{CommitSource: src}); err == nil {
		t.Fatal("uncached query swallowed the ticket read error")
	}
	corpusRequireStats(t, cache, before)

	if err := os.Remove(ticketPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ticketPath, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	if again := query(t, root, opts); !reflect.DeepEqual(again, want) {
		t.Fatalf("cache broken by read error:\n got %+v\nwant %+v", again, want)
	}
	if st := corpusStatsOf(cache); st.hits != before.hits+1 {
		t.Fatalf("post-error stats = %+v, want one more hit", st)
	}
}

func TestCorpusCacheSinceRawBoundaryParsesInGit(t *testing.T) {
	root := initRepo(t)
	// Real git must parse the raw "@unix +0000" form to exactly that unix
	// boundary, for small values (bare "@123" re-resolves to approxidate)
	// and far-future ones alike.
	for _, unix := range []int64{0, 123, 4102444800} {
		want := "--max-age=" + strconv.FormatInt(unix, 10)
		out := strings.TrimSpace(gitOutput(t, root, nil, "rev-parse", "--since=@"+strconv.FormatInt(unix, 10)+" +0000"))
		if out != want {
			t.Fatalf("git rev-parse --since for %d = %q, want %q", unix, out, want)
		}
		arg := "--since-as-filter=@" + strconv.FormatInt(unix, 10) + " +0000"
		args, err := scanLogArgsQuery([]string{"log"}, "", CommitQuery{Since: "2026-01-01", SinceUnix: unix}, nil, 7)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(args, arg) {
			t.Fatalf("scan args %q missing exact since arg %q", args, arg)
		}
		if got, ok := corpusArgPair(args, "-n"); !ok || got != "8" {
			t.Fatalf("scan args %q: -n pair = %q/%v, want 8 (cap 7 + 1)", args, got, ok)
		}
	}
	// A negative boundary predates git's unsigned timestamps and is omitted;
	// no scanSince means no filter at all.
	for _, q := range []CommitQuery{{Since: "2026-01-01", SinceUnix: -1}, {SinceUnix: 123}} {
		args, err := scanLogArgsQuery([]string{"log"}, "", q, nil, 7)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range args {
			if strings.HasPrefix(a, "--since-as-filter=") {
				t.Fatalf("q %+v produced a since filter in %q", q, args)
			}
		}
	}
}

func corpusArgPair(args []string, flag string) (string, bool) {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

// corpusRecordingRunner records git invocations while delegating to real git.
type corpusRecordingRunner struct {
	wsgit.ExecRunner
	mu    sync.Mutex
	calls [][]string
}

func (r *corpusRecordingRunner) record(args []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, append([]string(nil), args...))
}

func (r *corpusRecordingRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	r.record(args)
	return r.ExecRunner.RunGit(ctx, root, args...)
}

func (r *corpusRecordingRunner) StreamGit(ctx context.Context, root string, consume func(io.Reader) error, args ...string) error {
	r.record(args)
	return r.ExecRunner.StreamGit(ctx, root, consume, args...)
}

func (r *corpusRecordingRunner) find(needle string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, call := range r.calls {
		if slices.Contains(call, needle) {
			return call
		}
	}
	return nil
}

func corpusSinceArgUnix(t *testing.T, args []string) int64 {
	t.Helper()
	for _, a := range args {
		if strings.HasPrefix(a, "--since-as-filter=@") {
			rest := strings.TrimSuffix(strings.TrimPrefix(a, "--since-as-filter=@"), " +0000")
			if !strings.HasSuffix(a, " +0000") {
				t.Fatalf("since arg %q lacks the raw +0000 zone", a)
			}
			n, err := strconv.ParseInt(rest, 10, 64)
			if err != nil {
				t.Fatalf("parse since arg %q: %v", a, err)
			}
			return n
		}
	}
	t.Fatalf("no since filter in %q", args)
	return 0
}

func TestCorpusCacheSinceScanCapPathspecFallbackKeys(t *testing.T) {
	oldCap := scanCap
	t.Cleanup(func() { scanCap = oldCap })

	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"src/a.go": "package a\n"},
		"a\n\n## AI Context\n- alpha decision for 260101-feat-alpha\n")
	commitFixture(t, root, "2026-01-02", map[string]string{"src/b.go": "package b\n"},
		"b\n\n## AI Context\n- beta decision for 260101-feat-beta\n")
	var parsed []Commit
	log := gitOutput(t, root, nil, append([]string{"log"}, CommitLogArgs()...)...)
	if err := ParseCommitLog(strings.NewReader(log), func(c Commit) error {
		parsed = append(parsed, c)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	const since = "2026-01-01"

	// Path acquisition: the source, Git OID selection, and the cache key all
	// share the one boundary and cap snapshot resolved for this query.
	src := &corpusFakeSource{set: CommitSet{Commits: parsed}}
	cache := NewCorpusCache(CorpusCacheLimits{})
	rec := &corpusRecordingRunner{}
	pathOpts := Options{Paths: []string{"src/a.go"}, Since: since, Kinds: []string{"commit"}, CommitSource: src, CorpusCache: cache}
	before := time.Now()
	got, err := Query(context.Background(), rec, root, pathOpts)
	after := time.Now()
	if err != nil {
		t.Fatal(err)
	}
	q := src.lastQuery()
	if q.Since != since {
		t.Fatalf("source query = %+v, want Since %q", q, since)
	}
	lo, err := SinceFilterUnix(since, before)
	if err != nil {
		t.Fatal(err)
	}
	hi, err := SinceFilterUnix(since, after)
	if err != nil {
		t.Fatal(err)
	}
	if q.SinceUnix < lo || q.SinceUnix > hi {
		t.Fatalf("source SinceUnix %d outside [%d, %d] resolved around the query", q.SinceUnix, lo, hi)
	}
	wantOpts := pathOpts
	wantOpts.CorpusCache = nil
	want, err := Query(context.Background(), wsgit.ExecRunner{}, root, wantOpts)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("path query parity: got %+v err %v, want %+v", got, err, want)
	}
	sel := rec.find("--format=%H")
	if sel == nil {
		t.Fatal("no Git OID selection call recorded")
	}
	wantSince := "--since-as-filter=@" + strconv.FormatInt(q.SinceUnix, 10) + " +0000"
	if !slices.Contains(sel, wantSince) {
		t.Fatalf("selection args %q missing exact source boundary %q", sel, wantSince)
	}
	if gotCap, ok := corpusArgPair(sel, "-n"); !ok || gotCap != strconv.Itoa(scanCap+1) {
		t.Fatalf("selection -n = %q/%v, want %d", gotCap, ok, scanCap+1)
	}
	entry := corpusOnlyEntry(t, cache)
	if entry.key.root != root || entry.key.scanSince != since || entry.key.sinceUnix != q.SinceUnix ||
		entry.key.scanCap != scanCap || entry.key.pathspecs != encodeScanPathspecs(scanPathspecs(pathOpts)) || entry.key.pathspecs == "" {
		t.Fatalf("cache key = %+v, want root/since/boundary/cap/pathspecs of the path query (q %+v)", entry.key, q)
	}

	// A changed pathspec is a different key: one more miss, no interference.
	pathOpts2 := pathOpts
	pathOpts2.Paths = []string{"src/b.go"}
	if _, err := Query(context.Background(), rec, root, pathOpts2); err != nil {
		t.Fatal(err)
	}
	if st := corpusStatsOf(cache); st.misses != 2 || st.entries != 2 {
		t.Fatalf("changed pathspec stats = %+v, want 2 misses / 2 entries", st)
	}

	// Git fallback (no source) acquires the same boundary form and cap, and
	// the cache key records exactly the boundary Git was handed.
	rec2 := &corpusRecordingRunner{}
	fallbackCache := NewCorpusCache(CorpusCacheLimits{})
	fbOpts := Options{Paths: []string{"src/a.go"}, Since: since, Kinds: []string{"commit"}, CorpusCache: fallbackCache}
	before = time.Now()
	gotFb, err := Query(context.Background(), rec2, root, fbOpts)
	after = time.Now()
	if err != nil {
		t.Fatal(err)
	}
	fbWantOpts := fbOpts
	fbWantOpts.CorpusCache = nil
	wantFb, err := Query(context.Background(), wsgit.ExecRunner{}, root, fbWantOpts)
	if err != nil || !reflect.DeepEqual(gotFb, wantFb) {
		t.Fatalf("fallback parity: got %+v err %v, want %+v", gotFb, err, wantFb)
	}
	scan := rec2.find("--name-only")
	if scan == nil {
		t.Fatal("no Git fallback scan recorded")
	}
	gitUnix := corpusSinceArgUnix(t, scan)
	lo, _ = SinceFilterUnix(since, before)
	hi, _ = SinceFilterUnix(since, after)
	if gitUnix < lo || gitUnix > hi {
		t.Fatalf("fallback Git boundary %d outside [%d, %d]", gitUnix, lo, hi)
	}
	if gotCap, ok := corpusArgPair(scan, "-n"); !ok || gotCap != strconv.Itoa(scanCap+1) {
		t.Fatalf("fallback -n = %q/%v, want %d", gotCap, ok, scanCap+1)
	}
	fbEntry := corpusOnlyEntry(t, fallbackCache)
	if fbEntry.key.sinceUnix != gitUnix || fbEntry.key.scanCap != scanCap || fbEntry.key.pathspecs == "" {
		t.Fatalf("fallback cache key = %+v, want boundary %d / cap %d with pathspecs", fbEntry.key, gitUnix, scanCap)
	}

	// scanCap is part of the key: changing it misses and retains a new entry.
	scanCap = 2
	sroot := t.TempDir()
	ssrc := &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}
	scache := NewCorpusCache(CorpusCacheLimits{})
	sopts := Options{CommitSource: ssrc, CorpusCache: scache}
	query(t, sroot, sopts)
	query(t, sroot, sopts)
	if st := corpusStatsOf(scache); st.misses != 1 || st.hits != 1 {
		t.Fatalf("scanCap=2 stats = %+v, want one miss then hit", st)
	}
	scanCap = 3
	query(t, sroot, sopts)
	if st := corpusStatsOf(scache); st.misses != 2 || st.entries != 2 {
		t.Fatalf("scanCap change stats = %+v, want a second miss/entry", st)
	}
	found := false
	scache.mu.Lock()
	for _, el := range scache.entries {
		if el.Value.(*corpusCacheEntry).key.scanCap == 3 {
			found = true
		}
	}
	scache.mu.Unlock()
	if !found {
		t.Fatal("no cache entry carries scanCap 3 after the cap change")
	}
}

func TestCorpusCacheSitePickaxeBypass(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{
		"sample.go": "package sample\n\n// alphaToken target\nfunc target() int {\n\treturn 1\n}\n",
	}, "create\n\n## AI Context\n- alpha decision created target\n")
	cache := NewCorpusCache(CorpusCacheLimits{})
	corpusParity(t, root, Options{CorpusCache: cache}) // warm one entry
	before := corpusStatsOf(cache)

	siteOpts := Options{Site: "sample.go:/func target/,+3", CorpusCache: cache}
	wantSite := query(t, root, Options{Site: "sample.go:/func target/,+3"})
	if got := query(t, root, siteOpts); !reflect.DeepEqual(got, wantSite) {
		t.Fatalf("site parity:\n got %+v\nwant %+v", got, wantSite)
	}
	pickOpts := Options{Pickaxe: "alphaToken", CorpusCache: cache}
	wantPick := query(t, root, Options{Pickaxe: "alphaToken"})
	if got := query(t, root, pickOpts); !reflect.DeepEqual(got, wantPick) {
		t.Fatalf("pickaxe parity:\n got %+v\nwant %+v", got, wantPick)
	}
	corpusRequireStats(t, cache, before)
}

// A ticket that changes between the caller's digest and the read behind the
// build gives a corpus for that caller alone.
func TestCorpusCacheRereadMismatchNotStored(t *testing.T) {
	root := t.TempDir()
	corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket decision")
	digest, err := digestTicketFiles(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	in := flightInputs()
	in.ticketRoot, in.tickets, in.ticketDigest = root, nil, digest.digest
	corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "omega ticket decision")

	c := flightCache(t, CorpusCacheLimits{})
	leader := flightLead(t, c, "leader", &flightCall{in: in})
	waiter := flightStart(t, c, "waiter", &flightCall{in: in})
	flightWaitMisses(t, c, 2)
	leader.release()
	for call, retain := range map[*flightCall]bool{leader: true, waiter: false} {
		call.join(t)
		if call.err != nil || call.entry == nil {
			t.Fatalf("%s: entry %v, err %v; want a corpus", call.name, call.entry, call.err)
		}
		call.requireBuilds(t, retain)
		if text := call.entry.records[len(call.entry.records)-1].Text; text != "omega ticket decision" {
			t.Fatalf("%s: ticket record %q, want the reread text", call.name, text)
		}
	}
	flightRequireInflight(t, c, 0)
	flightRequireCounts(t, c, map[string]int64{"misses": 2})

	current, err := digestTicketFiles(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	in.ticketDigest = current.digest
	next := flightStart(t, c, "next caller", &flightCall{in: in})
	next.join(t)
	if next.err != nil || corpusOnlyEntry(t, c) != next.entry {
		t.Fatalf("a build of unchanged tickets was not retained: err %v", next.err)
	}
}

// A path-filtered corpus leaves out tickets that no query with its key can
// select, but keeps those linked by a body path or by a commit.
func TestCorpusCachePathspecTicketsParity(t *testing.T) {
	root := initRepo(t)
	commitFixture(t, root, "2026-01-01", map[string]string{"src/a.go": "a", "docs/x.md": "x"},
		"a\n\n## AI Context\n- links 260101-feat-commit\n")
	corpusWriteTicket(t, root, "ready", "260101-feat-commit", "linked by commit")
	corpusWriteTicket(t, root, "ready", "260102-feat-body", "linked by `/src/b.go`")
	corpusWriteTicket(t, root, "ready", "260103-feat-other", "sibling `srcs/c.go`")
	for _, tc := range []struct {
		paths   []string
		tickets int
	}{
		{[]string{"src"}, 2}, {[]string{"src/*.go"}, 2}, {[]string{"src/a.go", "srcs"}, 2}, {[]string{"**/*.go"}, 3},
	} {
		cache := NewCorpusCache(CorpusCacheLimits{})
		t.Cleanup(cache.Clear)
		corpusParity(t, root, Options{Paths: tc.paths, CorpusCache: cache})
		n := 0
		for _, r := range corpusOnlyEntry(t, cache).records {
			if r.Kind == "ticket" {
				n++
			}
		}
		if n != tc.tickets {
			t.Fatalf("paths %q retained %d ticket records, want %d", tc.paths, n, tc.tickets)
		}
	}
}

// Overwriting the read buffer after each ticket shows that no record aliases it.
func TestCorpusRecordsOwnTicketStrings(t *testing.T) {
	body := "---\ntitle: \"Own title\"\n---\n## Decisions (2026-02-03)\n- keep `src/a.go`\n### Result (abc) - 2026-02-04\ndone\n"
	build := func(clobber bool) []Record {
		p := newTicketBatcher(nil, nil)
		buf := []byte(body)
		if err := p.add("ready", "ready", "260101-feat-own.md", "260101-feat-own", buf); err != nil {
			t.Fatal(err)
		}
		if clobber {
			for i := range buf {
				buf[i] = '#'
			}
		}
		entry, err := buildCorpusParsed(context.Background(), corpusInputs{}, p.finish(), false, false)
		if err != nil {
			t.Fatal(err)
		}
		return entry.records
	}
	want := build(false)
	if len(want) != 2 || want[0].Subject != "Own title" || !slices.Equal(want[0].Paths, []string{"src/a.go"}) {
		t.Fatalf("fixture records = %+v", want)
	}
	if got := build(true); !reflect.DeepEqual(got, want) {
		t.Fatalf("records alias the ticket buffer:\n got %+v\nwant %+v", got, want)
	}
}
