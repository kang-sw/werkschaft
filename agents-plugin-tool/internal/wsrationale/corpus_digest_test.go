package wsrationale

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func digestBaseCommits() []rawCommit {
	return []rawCommit{
		{hash: "h1", date: "2026-01-01", committerUnix: 100, parentCount: 1, subject: "s1", body: "b1", paths: []string{"a.go", "b.go"}},
		{hash: "h2", date: "2026-01-02", committerUnix: 200, parentCount: 2, subject: "s2", body: "b2"},
	}
}

func mustDigestCommits(t *testing.T, commits []rawCommit, truncatedAt int) corpusDigest {
	t.Helper()
	d, err := digestCommits(context.Background(), commits, truncatedAt)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDigestCommitsFieldClasses(t *testing.T) {
	base := mustDigestCommits(t, digestBaseCommits(), 0)
	if again := mustDigestCommits(t, digestBaseCommits(), 0); again != base {
		t.Fatal("equal inputs have different digests")
	}

	for _, tc := range []struct {
		name   string
		mutate func([]rawCommit) []rawCommit
	}{
		{"hash", func(c []rawCommit) []rawCommit { c[0].hash = "h9"; return c }},
		{"date", func(c []rawCommit) []rawCommit { c[0].date = "2026-01-03"; return c }},
		{"committer_unix", func(c []rawCommit) []rawCommit { c[0].committerUnix++; return c }},
		{"parent_count", func(c []rawCommit) []rawCommit { c[0].parentCount++; return c }},
		{"subject", func(c []rawCommit) []rawCommit { c[0].subject = "s9"; return c }},
		{"body", func(c []rawCommit) []rawCommit { c[0].body = "b9"; return c }},
		{"paths_value", func(c []rawCommit) []rawCommit { c[0].paths[0] = "z.go"; return c }},
		{"paths_order", func(c []rawCommit) []rawCommit { c[0].paths[0], c[0].paths[1] = c[0].paths[1], c[0].paths[0]; return c }},
		{"paths_count", func(c []rawCommit) []rawCommit { c[0].paths = c[0].paths[:1]; return c }},
		{"paths_empty_to_non_empty", func(c []rawCommit) []rawCommit { c[1].paths = []string{""}; return c }},
		{"commit_order", func(c []rawCommit) []rawCommit { c[0], c[1] = c[1], c[0]; return c }},
		{"commit_count_add", func(c []rawCommit) []rawCommit { return append(c, rawCommit{}) }},
		{"commit_count_remove", func(c []rawCommit) []rawCommit { return c[:1] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if mustDigestCommits(t, tc.mutate(digestBaseCommits()), 0) == base {
				t.Fatal("digest unchanged")
			}
		})
	}

	t.Run("truncated_completeness", func(t *testing.T) {
		if mustDigestCommits(t, digestBaseCommits(), 10) == base {
			t.Fatal("digest unchanged")
		}
	})
	t.Run("truncated_cap_value", func(t *testing.T) {
		if mustDigestCommits(t, digestBaseCommits(), 10) == mustDigestCommits(t, digestBaseCommits(), 20) {
			t.Fatal("digests of different caps are equal")
		}
	})
	t.Run("length_delimited_boundaries", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			x, y rawCommit
		}{
			{"subject_body", rawCommit{subject: "a", body: "bc"}, rawCommit{subject: "ab", body: "c"}},
			{"paths", rawCommit{paths: []string{"a", "bc"}}, rawCommit{paths: []string{"ab", "c"}}},
			{"hash_date", rawCommit{hash: "a", date: "bc"}, rawCommit{hash: "ab", date: "c"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if mustDigestCommits(t, []rawCommit{tc.x}, 0) == mustDigestCommits(t, []rawCommit{tc.y}, 0) {
					t.Fatal("shifted field boundary gives the same digest")
				}
			})
		}
	})
}

func mustDigestFiles(t *testing.T, root string) ticketDigestSummary {
	t.Helper()
	d, err := digestTicketFiles(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func mustDigestLive(t *testing.T, files ...liveTicketFile) ticketDigestSummary {
	t.Helper()
	d, err := digestLiveTickets(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func digestTicketPath(root, statusDir, stem string) string {
	return filepath.Join(root, "ai-docs", "tickets", statusDir, stem+".md")
}

func digestRename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

// digestRequireInvalidates warms a cache over two tickets, applies mutate and
// requires a changed ticket digest, exactly one new miss, and a result equal to
// the uncached one.
func digestRequireInvalidates(t *testing.T, mutate func(t *testing.T, root string)) Result {
	t.Helper()
	root := t.TempDir()
	corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha decision")
	corpusWriteTicket(t, root, "ready", "260102-feat-beta", "beta decision")
	cache := flightCache(t, CorpusCacheLimits{})
	opts := Options{CommitSource: &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}, CorpusCache: cache, Detail: DetailFull}
	corpusParity(t, root, opts)
	corpusParity(t, root, opts)
	before := mustDigestFiles(t, root)

	mutate(t, root)
	if mustDigestFiles(t, root).digest == before.digest {
		t.Fatal("ticket digest unchanged")
	}
	res := corpusParity(t, root, opts)
	if st := corpusStatsOf(cache); st.hits != 1 || st.misses != 2 || st.stores != 2 {
		t.Fatalf("stats after change = %+v, want 1 hit, 2 misses, 2 stores", st)
	}
	return res
}

func TestDigestTicketsFieldClasses(t *testing.T) {
	t.Run("content_same_size_same_mtime", func(t *testing.T) {
		res := digestRequireInvalidates(t, func(t *testing.T, root string) {
			path := digestTicketPath(root, "ready", "260101-feat-alpha")
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "omega decision")
			if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
				t.Fatalf("size/mtime = %d %v, want %d %v", after.Size(), after.ModTime(), before.Size(), before.ModTime())
			}
		})
		if text := FormatJSON(res); !strings.Contains(text, "omega decision") || strings.Contains(text, `"alpha decision"`) {
			t.Fatalf("stale content: %s", text)
		}
	})

	for _, status := range []string{"idea", "todo", "wip", ".done", ".dropped"} {
		t.Run("status_dir/"+status, func(t *testing.T) {
			digestRequireInvalidates(t, func(t *testing.T, root string) {
				digestRename(t, digestTicketPath(root, "ready", "260101-feat-alpha"), digestTicketPath(root, status, "260101-feat-alpha"))
			})
		})
	}

	t.Run("filename_stem_path", func(t *testing.T) {
		digestRequireInvalidates(t, func(t *testing.T, root string) {
			digestRename(t, digestTicketPath(root, "ready", "260101-feat-alpha"), digestTicketPath(root, "ready", "260101-feat-gamma"))
		})
	})

	t.Run("listing_order", func(t *testing.T) {
		a := liveTicketFile{stem: "a", status: "ready", body: "x"}
		b := liveTicketFile{stem: "b", status: "ready", body: "y"}
		base := mustDigestLive(t, a, b).digest
		swappedContent := mustDigestLive(t, liveTicketFile{stem: "a", status: "ready", body: "y"}, liveTicketFile{stem: "b", status: "ready", body: "x"}).digest
		swappedOrder := mustDigestLive(t, b, a).digest
		if swappedContent == base || swappedOrder == base || swappedContent == swappedOrder {
			t.Fatal("listing order or content assignment is not covered")
		}
		digestRequireInvalidates(t, func(t *testing.T, root string) {
			corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "beta decision")
			corpusWriteTicket(t, root, "ready", "260102-feat-beta", "alpha decision")
		})
	})

	t.Run("missing_file", func(t *testing.T) {
		digestRequireInvalidates(t, func(t *testing.T, root string) {
			if err := os.Remove(digestTicketPath(root, "ready", "260102-feat-beta")); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("added_file", func(t *testing.T) {
		digestRequireInvalidates(t, func(t *testing.T, root string) {
			corpusWriteTicket(t, root, "ready", "260103-feat-gamma", "gamma decision")
		})
	})

	t.Run("length_delimited_boundaries", func(t *testing.T) {
		if mustDigestLive(t, liveTicketFile{stem: "a", status: "ready", body: "bc"}).digest ==
			mustDigestLive(t, liveTicketFile{stem: "ab", status: "ready", body: "c"}).digest {
			t.Fatal("stem/body boundary is not delimited")
		}
		if mustDigestLive(t, liveTicketFile{stem: "x", status: "ready"}).digest ==
			mustDigestLive(t, liveTicketFile{stem: "yx", status: "read"}).digest {
			t.Fatal("status/stem boundary is not delimited")
		}
		// The ticket records also differ outside the shifted boundary, so
		// check the primitive on its own.
		x, y := newDigestWriter("t"), newDigestWriter("t")
		x.writeString("a")
		x.writeString("bc")
		y.writeString("ab")
		y.writeString("c")
		if x.sum() == y.sum() {
			t.Fatal("writeString does not delimit fields")
		}
	})
}

func TestDigestTicketFilesMatchesLiveTickets(t *testing.T) {
	root := t.TempDir()
	for i, sd := range ticketStatusDirs {
		corpusWriteTicket(t, root, sd.dir, "26010"+string(rune('1'+i))+"-feat-one", "first "+sd.status)
		corpusWriteTicket(t, root, sd.dir, "26020"+string(rune('1'+i))+"-feat-two", "second "+sd.status)
	}
	writeFile(t, root, "ai-docs/tickets/ready/notes.txt", "not a ticket")
	writeFile(t, root, "ai-docs/tickets/ready/dir.md/nested.md", "not a ticket")

	files, err := readTicketFiles(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2*len(ticketStatusDirs) {
		t.Fatalf("read %d tickets, want %d", len(files), 2*len(ticketStatusDirs))
	}
	streamed, live := mustDigestFiles(t, root), mustDigestLive(t, files...)
	if streamed != live {
		t.Fatalf("streamed %+v != in-memory %+v", streamed, live)
	}
}

func TestCorpusCacheRereadMismatchWaiterIsolation(t *testing.T) {
	c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
	root := roots[0]
	const stem = "260101-feat-alpha"
	release := slotTake(t, c)
	leader := slotStartQuery(t, c, root, nil)
	slotWaitBuilds(t, c, 1) // the leader digested the old ticket

	// The waiter's first checkpoint after it joined the flight follows the end
	// of the leader's build. The ticket changes again there, so a waiter that
	// reused the leader's corpus would not see it.
	var armed atomic.Bool
	var once sync.Once
	ticket := digestTicketPath(root, "ready", stem)
	waiter := slotStartQuery(t, c, root, func(ctx context.Context) context.Context {
		return slotErrHook{ctx, func() {
			if armed.Load() {
				once.Do(func() {
					if err := os.WriteFile(ticket, []byte(corpusTicketContent("alpha waiter text")), 0o644); err != nil {
						t.Error(err)
					}
				})
			}
		}}
	})
	flightWaitMisses(t, c, 2)
	corpusWriteTicket(t, root, "ready", stem, "alpha leader text")
	want := query(t, root, slotOptions(nil))
	armed.Store(true)
	release()

	wstestutil.WaitSignal(t, "leader query to return", leader.done)
	wstestutil.WaitSignal(t, "waiter query to return", waiter.done)
	if leader.err != nil || !reflect.DeepEqual(leader.res, want) {
		t.Fatalf("leader = %+v, err %v; want the reread result %+v", leader.res, leader.err, want)
	}
	if text := FormatJSON(waiter.res); waiter.err != nil || !strings.Contains(text, "alpha waiter text") {
		t.Fatalf("waiter = %s, err %v; want its own build of the newest ticket", text, waiter.err)
	}
	slotRequireFree(t, c)
	flightRequireCounts(t, c, map[string]int64{"misses": 2, "build_waits": 1})

	flightStartQuery(t, root, slotOptions(c)).require(t, query(t, root, slotOptions(nil)))
	flightRequireCounts(t, c, map[string]int64{"misses": 3, "stores": 1, "entries": 1, "build_waits": 1})
}

func TestCorpusCacheUncoveredErrors(t *testing.T) {
	run := func(ctx context.Context, root string, c *CorpusCache) (Result, error) {
		return Query(ctx, wsgit.ExecRunner{}, root, slotOptions(c))
	}
	requireNothingCached := func(t *testing.T, c *CorpusCache) {
		t.Helper()
		flightRequireCounts(t, c, map[string]int64{})
	}

	t.Run("dangling_symlink_cold_miss", func(t *testing.T) {
		c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
		link := digestTicketPath(roots[0], "ready", "260102-feat-dangling")
		if err := os.Symlink(filepath.Join(roots[0], "no-such-target"), link); err != nil {
			t.Skipf("symlinks unavailable here: %v", err)
		}
		if res, err := run(context.Background(), roots[0], c); err == nil || !reflect.DeepEqual(res, Result{}) {
			t.Fatalf("res %+v, err %v; want a read error", res, err)
		}
		requireNothingCached(t, c)
	})

	t.Run("readdir_error", func(t *testing.T) {
		c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
		dir := filepath.Dir(digestTicketPath(roots[0], "ready", "x"))
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir, []byte("not a directory"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadDir(dir); err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fixture ReadDir err %v; want an error other than not-exist", err)
		}
		if res, err := run(context.Background(), roots[0], c); err == nil || !reflect.DeepEqual(res, Result{}) {
			t.Fatalf("res %+v, err %v; want a read error", res, err)
		}
		requireNothingCached(t, c)
	})

	t.Run("cancel_in_digestCommits", func(t *testing.T) {
		ctx := newCountdownContext(1, context.Canceled)
		defer ctx.cancel()
		if d, err := digestCommits(ctx, digestBaseCommits(), 0); !errors.Is(err, context.Canceled) || d != (corpusDigest{}) {
			t.Fatalf("digest %x, err %v; want context.Canceled and no digest", d, err)
		}
	})

	t.Run("cancel_in_digestTicketFiles", func(t *testing.T) {
		_, roots := slotFixture(t, CorpusCacheLimits{}, 1)
		ctx := newCountdownContext(1, context.Canceled)
		defer ctx.cancel()
		if d, err := digestTicketFiles(ctx, roots[0]); !errors.Is(err, context.Canceled) || d != (ticketDigestSummary{}) {
			t.Fatalf("digest %+v, err %v; want context.Canceled and no digest", d, err)
		}
	})

	// The checkpoints of a source-served query before its cache lookup are:
	// source loop, post-acquisition, commit digest entry and loop, ticket
	// walk entry and first file.
	t.Run("cancel_query_before_lookup", func(t *testing.T) {
		c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
		for after := 2; after <= 5; after++ {
			ctx := newCountdownContext(after, context.Canceled)
			res, err := run(ctx, roots[0], c)
			ctx.cancel()
			if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(res, Result{}) {
				t.Fatalf("after %d: res %+v, err %v; want context.Canceled", after, res, err)
			}
			requireNothingCached(t, c)
		}
	})

	t.Run("readFileReuse_never_partial", func(t *testing.T) {
		dir := t.TempDir()
		for name, path := range map[string]string{"missing": filepath.Join(dir, "missing"), "directory": dir} {
			buf, err := readFileReuse(path, []byte("stale bytes"))
			if err == nil || len(buf) != 0 {
				t.Fatalf("%s: buf %q, err %v; want an error and no bytes", name, buf, err)
			}
		}
	})
}

// requireOutside fails if s points into backing.
func requireOutside(t *testing.T, field, s, backing string) {
	t.Helper()
	if s == "" {
		return
	}
	p := uintptr(unsafe.Pointer(unsafe.StringData(s)))
	base := uintptr(unsafe.Pointer(unsafe.StringData(backing)))
	if p >= base && p < base+uintptr(len(backing)) {
		t.Fatalf("%s %q points into a raw input buffer", field, s)
	}
}

func TestCorpusRecordsOwnAllStringsAndPreflight(t *testing.T) {
	pad := strings.Repeat("padding ", 8<<10) // 64 KiB

	t.Run("records_own_strings", func(t *testing.T) {
		// Every commit field is a substring of one raw buffer, and every
		// ticket field a substring of another.
		commitRaw := strings.Join([]string{
			"abcdef0123", "2026-01-01", "commit subject", "src/own.go", "docs/own.md",
			"## Background\n" + pad + "\n\n## AI Context\n- decision for 260101-feat-own and 260102-feat-other\n",
		}, "\x00")
		f := strings.Split(commitRaw, "\x00")
		commit := rawCommit{hash: f[0], date: f[1], committerUnix: 1, parentCount: 1, subject: f[2], paths: f[3:5], body: f[5]}

		ticketRaw := "260101-feat-own\x00ready\x00---\ntitle: Own title\n---\n\n## Background\n\n" + pad +
			"\n\n## Decisions (2026-02-03)\n\n- keep `src/ticket.go`\n"
		g := strings.SplitN(ticketRaw, "\x00", 3)
		ticket := liveTicketFile{stem: g[0], status: g[1], body: g[2]}

		in := flightDigest(corpusInputs{
			key:     corpusCacheKey{root: "own", scanCap: 10},
			commits: []rawCommit{commit},
			tickets: []liveTicketFile{ticket},
		})
		entry, err := buildCorpus(context.Background(), in, true, true)
		if err != nil {
			t.Fatal(err)
		}
		res, err := assemblePage(context.Background(), entry.records, Options{Detail: DetailFull}, "", "", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		records := slices.Clone(entry.records)
		for _, th := range res.Threads {
			records = append(records, th.Records...)
		}

		seen := map[string]int{}
		for _, r := range records {
			fields := map[string][]string{
				"Hash": {r.Hash}, "Stem": {r.Stem}, "Section": {r.Section}, "Status": {r.Status},
				"Date": {r.Date}, "Subject": {r.Subject}, "Text": {r.Text},
				"Paths": r.Paths, "Stems": r.Stems, "OtherStems": r.OtherStems,
			}
			for name, values := range fields {
				for _, s := range values {
					if s == "" {
						continue
					}
					seen[name]++
					requireOutside(t, name, s, commitRaw)
					requireOutside(t, name, s, ticketRaw)
				}
			}
		}
		for _, name := range []string{"Hash", "Stem", "Section", "Status", "Date", "Subject", "Text", "Paths", "Stems", "OtherStems"} {
			if seen[name] == 0 {
				t.Fatalf("fixture has no %s to check", name)
			}
		}
	})

	t.Run("preflight_ignores_raw_snapshots", func(t *testing.T) {
		big := strings.Repeat("padding ", 32<<10) // 256 KiB
		root := t.TempDir()
		writeFile(t, root, "ai-docs/tickets/ready/260101-feat-big.md",
			"---\ntitle: Big\n---\n\n## Background\n\n"+big+"\n\n## Decisions\n\n- small decision\n")
		src := &corpusFakeSource{set: CommitSet{Commits: []Commit{{
			Hash: strings.Repeat("a", 40), Date: "2026-01-01", CommitterUnix: 1, Subject: "big",
			Body: "## Background\n" + big + "\n\n## AI Context\n- small commit decision\n",
		}}}}
		cache := flightCache(t, CorpusCacheLimits{MaxBytes: 32 << 10})
		res := corpusParity(t, root, Options{CommitSource: src, CorpusCache: cache})
		if len(res.Threads) == 0 {
			t.Fatal("fixture produced no records")
		}
		st := corpusStatsOf(cache)
		if st.stores != 1 || st.bypasses != 0 || st.entries != 1 || st.accounted > 32<<10 {
			t.Fatalf("stats = %+v, want the small corpus admitted", st)
		}
	})

	t.Run("entry_size_sharing", func(t *testing.T) {
		key := corpusCacheKey{root: "size"}
		long := strings.Repeat("p", 1000)
		shared := []string{long}
		sharedSize := corpusEntrySize(key, []Record{{Paths: shared}, {Paths: shared}}, nil)
		sameString := corpusEntrySize(key, []Record{{Paths: []string{long}}, {Paths: []string{long}}}, nil)
		copies := corpusEntrySize(key, []Record{{Paths: []string{long}}, {Paths: []string{strings.Clone(long)}}}, nil)
		if !(sharedSize < sameString && sameString < copies) {
			t.Fatalf("shared slice %d, shared string %d, copies %d; want increasing", sharedSize, sameString, copies)
		}
		if got, least := copies-sameString, int64(len(long)); got < least {
			t.Fatalf("a string copy is charged %d, want at least %d", got, least)
		}
		for _, n := range []int64{1, 16, 129, 1000, 1 << 20} {
			if got := allocSize(n); got < n+n/16 || got%16 != 0 {
				t.Fatalf("allocSize(%d) = %d", n, got)
			}
		}
	})

	t.Run("entry_size_grows_by_stats", func(t *testing.T) {
		root := t.TempDir()
		corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha decision")
		cache := flightCache(t, CorpusCacheLimits{})
		opts := Options{CommitSource: &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}, CorpusCache: cache}
		query(t, root, opts)
		entry := corpusOnlyEntry(t, cache)
		plain := corpusStatsOf(cache).accounted
		opts.Query = "alpha"
		query(t, root, opts)
		stats, ok := cache.statsSnapshot(entry)
		if !ok {
			t.Fatal("no stats after a text query")
		}
		if got, want := corpusStatsOf(cache).accounted-plain, bm25Size(*stats); got != want {
			t.Fatalf("accounted bytes grew by %d, want %d", got, want)
		}
		if got := corpusEntrySize(entry.key, entry.records, stats); got != entry.size {
			t.Fatalf("corpusEntrySize = %d, entry size %d", got, entry.size)
		}
	})
}

// digestSignalSource closes returned when its first Commits call returns.
type digestSignalSource struct {
	CommitSource
	once     sync.Once
	returned chan struct{}
}

func (s *digestSignalSource) Commits(ctx context.Context, root string, q CommitQuery) (CommitSet, bool, error) {
	defer s.once.Do(func() { close(s.returned) })
	return s.CommitSource.Commits(ctx, root, q)
}

func TestCorpusCacheIOOutsideBuildSlot(t *testing.T) {
	signalOptions := func(c *CorpusCache) (Options, <-chan struct{}) {
		opts := slotOptions(c)
		src := &digestSignalSource{CommitSource: opts.CommitSource, returned: make(chan struct{})}
		opts.CommitSource = src
		return opts, src.returned
	}

	t.Run("warm_hit", func(t *testing.T) {
		c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
		want := query(t, roots[0], slotOptions(nil))
		flightStartQuery(t, roots[0], slotOptions(c)).require(t, want)
		slotTake(t, c)
		opts, returned := signalOptions(c)
		// The hit needs both acquisitions and ends while the slot is held.
		flightStartQuery(t, roots[0], opts).require(t, want)
		wstestutil.WaitSignal(t, "commit source to return", returned)
		flightRequireCounts(t, c, map[string]int64{"hits": 1, "misses": 1, "stores": 1, "entries": 1})
	})

	t.Run("cold_miss", func(t *testing.T) {
		c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
		want := query(t, roots[0], slotOptions(nil))
		release := slotTake(t, c)
		opts, returned := signalOptions(c)
		q := flightStartQuery(t, roots[0], opts)
		wstestutil.WaitSignal(t, "commit source to return", returned)
		slotWaitBuilds(t, c, 1)
		release()
		q.require(t, want)
		flightRequireCounts(t, c, map[string]int64{"misses": 1, "stores": 1, "entries": 1, "build_waits": 1})
	})

	// A ticket edited while the query is queued makes the build's reread
	// differ, which shows that the tickets were digested before the wait.
	t.Run("tickets_digested_before_wait", func(t *testing.T) {
		c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
		release := slotTake(t, c)
		q := flightStartQuery(t, roots[0], slotOptions(c))
		slotWaitBuilds(t, c, 1)
		corpusWriteTicket(t, roots[0], "ready", "260101-feat-alpha", "alpha edited while queued")
		want := query(t, roots[0], slotOptions(nil))
		release()
		q.require(t, want)
		flightRequireCounts(t, c, map[string]int64{"misses": 1, "build_waits": 1})
	})
}
