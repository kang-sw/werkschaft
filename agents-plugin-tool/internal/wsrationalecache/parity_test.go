package wsrationalecache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
)

// recordingSource counts how often the wrapped source actually served and
// captures every CommitQuery it was handed.
type recordingSource struct {
	inner   wsrationale.CommitSource
	mu      sync.Mutex
	served  int
	errs    []error
	queries []wsrationale.CommitQuery
}

func (s *recordingSource) Commits(ctx context.Context, root string, q wsrationale.CommitQuery) (wsrationale.CommitSet, bool, error) {
	c, ok, err := s.inner.Commits(ctx, root, q)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append(s.queries, q)
	if ok && err == nil {
		s.served++
	}
	if err != nil {
		s.errs = append(s.errs, err)
	}
	return c, ok, err
}

func (s *recordingSource) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.served
}

// lastQuery returns the most recent CommitQuery handed to the source.
func (s *recordingSource) lastQuery() (wsrationale.CommitQuery, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queries) == 0 {
		return wsrationale.CommitQuery{}, false
	}
	return s.queries[len(s.queries)-1], true
}

func runQuery(t *testing.T, root string, opts wsrationale.Options) wsrationale.Result {
	t.Helper()
	res, err := wsrationale.Query(context.Background(), wsgit.ExecRunner{}, root, opts)
	if err != nil {
		t.Fatalf("Query(%+v): %v", opts, err)
	}
	return res
}

// assertParity requires the cached and uncached Query results to be
// byte-identical in FormatJSON and equal in ScannedCommits/Truncated.
func assertParity(t *testing.T, root string, opts wsrationale.Options, src wsrationale.CommitSource) {
	t.Helper()
	opts.CommitSource = nil
	want := runQuery(t, root, opts)
	opts.CommitSource = src
	got := runQuery(t, root, opts)
	if wj, gj := wsrationale.FormatJSON(want), wsrationale.FormatJSON(got); wj != gj {
		t.Fatalf("FormatJSON differs for %+v:\nuncached %s\ncached   %s", opts, wj, gj)
	}
	if want.ScannedCommits != got.ScannedCommits || want.Truncated != got.Truncated {
		t.Fatalf("scan stats differ for %+v: uncached %d/%v cached %d/%v", opts, want.ScannedCommits, want.Truncated, got.ScannedCommits, got.Truncated)
	}
}

const alphaTicket = `---
title: "Alpha cache ticket"
---

# Alpha

## Decisions

- (1)=a cache layer keyed by commit and ranking stays in memory
- (2)=b keep src/a.go as the entry point
`

// buildParityRepo creates history with merges (two-parent and octopus),
// ticket files, trailers, and backdated commits whose author date differs
// from the committer date. Committer dates stay at least a day away from
// every since cushion used below (since minus seven days).
func buildParityRepo(t *testing.T) string {
	t.Helper()
	root := initRepo(t)
	commitOn(t, root, "2026-01-05", map[string]string{"README.md": "r", "ai-docs/tickets/ready/260105-feat-alpha.md": alphaTicket},
		"init alpha\n\n## AI Context\n- bootstrap 260105-feat-alpha decision about caching\n")
	runGit(t, root, nil, "checkout", "-q", "-b", "side")
	commitOn(t, root, "2026-01-10", map[string]string{"src/a.go": "package a\n"}, "side: cache layer\n\n## AI Context\n- side change touches the cache layer\n- second bullet about ranking\n")
	runGit(t, root, nil, "checkout", "-q", "main")
	commitOn(t, root, "2026-01-12", map[string]string{"src/b.go": "package b\n"}, "main: ranking\n\n## AI Context\n- main change about ranking for 260105-feat-alpha\n")
	runGit(t, root, dateEnv("2026-01-15T12:00:00", "2026-01-15T12:00:00"), "merge", "-q", "--no-ff", "-m", "Merge side\n\n## AI Context\n- merged the cache layer branch", "side")
	for i, name := range []string{"o1", "o2"} {
		runGit(t, root, nil, "checkout", "-q", "-b", name, "main")
		commitOn(t, root, fmt.Sprintf("2026-01-2%d", i), map[string]string{"docs/" + name + ".txt": name}, name+"\n\n## AI Context\n- octopus leg "+name+" caching\n")
	}
	runGit(t, root, nil, "checkout", "-q", "main")
	commitOn(t, root, "2026-01-21", map[string]string{"src/c.go": "package c\n"}, "main before octopus\n")
	runGit(t, root, dateEnv("2026-01-22T12:00:00", "2026-01-22T12:00:00"), "merge", "-q", "--no-ff", "-m", "Octopus\n\n## AI Context\n- octopus merge of caching legs", "o1", "o2")
	// Backdated: author inside since, committer inside the cushion.
	commitAt(t, root, "2026-03-10T09:00:00", "2026-03-01T09:00:00", map[string]string{"src/a.go": "package a // v2\n"},
		"backdated\n\n## AI Context\n- backdated author date token for 260105-feat-alpha\n")
	// Backdated: author inside since, committer far before the cushion.
	commitAt(t, root, "2026-03-06T09:00:00", "2026-01-25T09:00:00", map[string]string{"src/d.go": "package d\n"},
		"old committer\n\n## AI Context\n- old committer token about ranking\n")
	commitOn(t, root, "2026-03-15", map[string]string{"ai-docs/tickets/ready/260105-feat-alpha.md": alphaTicket + "\n## Result\n\nnone\n"},
		"alpha update\n\n## Ticket Updates\n- 260105-feat-alpha: recorded caching result\n\nWS-Agent: harness=test\n")
	commitOn(t, root, "2026-03-20", map[string]string{"notes.txt": "n"}, "no rationale here\n")
	return root
}

func TestQueryParityCachedVsUncached(t *testing.T) {
	m := newTestManager(t, "", Options{DeltaLimit: 1000})
	root := buildParityRepo(t)
	src := &recordingSource{inner: m.Source(nil)}
	cases := []wsrationale.Options{
		{},
		{Query: "cache"},
		{Query: "caching ranking layer"},
		{Query: "token", Order: "time"},
		{Since: "2026-03-05"},
		{Since: "2026-01-14"},
		{Since: "2026-03-05", Query: "token"},
		{Since: "2026-01-14", Until: "2026-01-21"},
		{Paths: []string{"**/*.go"}},
		{Paths: []string{"**/*.go"}, Since: "2026-03-05"},
		{Paths: []string{"**/*.txt"}, Query: "octopus"},
		{Kinds: []string{"commit"}},
		{Kinds: []string{"ticket"}},
		{Stems: []string{"260105-feat-alpha"}},
		{ExcludeStem: "260105-feat-alpha"},
		{Limit: 2},
		{Limit: 3, Query: "ranking"},
	}
	for pass := 0; pass < 2; pass++ { // pass 0 syncs cold, pass 1 reads warm
		for i, opts := range cases {
			before := src.count()
			assertParity(t, root, opts, src)
			if src.count() != before+1 {
				t.Fatalf("pass %d case %d (%+v): source did not serve (errs %v)", pass, i, opts, src.errs)
			}
		}
	}
}

func TestTimestampParityCachedVsGit(t *testing.T) {
	// Fix the identity and dates so the newer committer timestamp has
	// both the larger hash and the earlier author time on the same day.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, role := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+role+"_NAME", "Test User")
		t.Setenv("GIT_"+role+"_EMAIL", "test@example.com")
	}
	root := initRepo(t)
	older := commitAt(t, root, "2026-01-01T02:00:00Z", "2026-01-01T00:00:10Z", nil,
		"change 10\n\n## AI Context\n- 260101-feat-change-0 decision\n")
	newer := commitAt(t, root, "2026-01-01T01:00:00Z", "2026-01-01T00:00:11Z", nil,
		"change 11\n\n## AI Context\n- 260101-feat-change-1 decision\n")
	if newer <= older {
		t.Fatalf("fixture needs timestamp order opposing hash order: newer=%s older=%s", newer, older)
	}

	src := &recordingSource{inner: newTestManager(t, "", Options{}).Source(nil)}
	opts := wsrationale.Options{Order: "time", Limit: 1}
	for i, hash := range []string{newer, older} {
		opts.CommitSource = nil
		raw := runQuery(t, root, opts)
		opts.CommitSource = src
		cached := runQuery(t, root, opts)
		if src.count() != i+1 {
			t.Fatalf("cache did not serve page %d: %v", i, src.errs)
		}
		if !reflect.DeepEqual(cached, raw) || wsrationale.FormatJSON(cached) != wsrationale.FormatJSON(raw) {
			t.Fatalf("page %d differs:\ncached %+v\nGit %+v", i, cached, raw)
		}
		cursor := ""
		if i == 0 {
			cursor = "2026-01-01|1767225611|" + newer
		}
		if len(raw.Threads) != 1 || len(raw.Threads[0].Records) != 1 || raw.Threads[0].Records[0].Hash != hash || raw.NextBefore != cursor {
			t.Fatalf("page %d: want %s and cursor %q, got %+v", i, hash, cursor, raw)
		}
		opts.Before = raw.NextBefore
	}
}

func TestLiteralPathCacheParity(t *testing.T) {
	root := buildParityRepo(t)
	commitOn(t, root, "2026-03-21", map[string]string{"src-old/a.go": "other"}, "sibling\n\n## AI Context\n- sibling prefix\n")
	commitOn(t, root, "2026-03-22", map[string]string{"src/e.go": "e", "docs/extra.txt": "extra"},
		"mixed\n\n## AI Context\n- mixed change for 260105-feat-alpha\n")
	m := newTestManager(t, "", Options{DeltaLimit: 1000})
	src := &recordingSource{inner: m.Source(nil)}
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
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			want := runQuery(t, root, opts)
			if (tc.name == "secondary" || tc.name == "octopus") && want.ScannedCommits < 2 {
				t.Fatalf("fixture missed secondary-parent merge: %+v", want)
			}
			before := src.count()
			opts.CommitSource = src
			r := &countingRunner{}
			got, err := wsrationale.Query(context.Background(), r, root, opts)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("cached %+v err=%v, want raw %+v", got, err, want)
			}
			// Only the query runner is instrumented, independently of cache sync.
			if src.count() != before+1 || len(r.calls) != 1 {
				t.Fatalf("expected one cache hit and one selection walk, errors %v calls %q", src.errs, r.calls)
			}
			args := r.calls[0]
			q, ok := src.lastQuery()
			if !ok {
				t.Fatalf("source captured no query for %s", tc.name)
			}
			var sinceArgs []string
			for _, a := range args {
				if strings.HasPrefix(a, "--since-as-filter=") {
					sinceArgs = append(sinceArgs, a)
				}
			}
			if tc.name == "since_commit" {
				// Git selection must replay the exact boundary the source
				// was handed, as one raw-date argument with its +0000 zone
				// (a bare date or bare @unix is re-resolved by Git).
				wantSince := "--since-as-filter=@" + strconv.FormatInt(q.SinceUnix, 10) + " +0000"
				if q.Since != "2026-03-05" || q.SinceUnix < 0 || len(sinceArgs) != 1 || sinceArgs[0] != wantSince {
					t.Fatalf("since_commit: source q=%+v git since args %q, want [%q]", q, sinceArgs, wantSince)
				}
			} else if len(sinceArgs) != 0 {
				t.Fatalf("unexpected since selection for %s (q=%+v): %q", tc.name, q, sinceArgs)
			}
			if !slices.Contains(args, "--format=%H") || !slices.Contains(args, "--full-history") ||
				!slices.Contains(args, "--no-patch") || slices.Contains(args, "--name-only") ||
				!strings.Contains(strings.Join(args, " "), "-n 20001 ") {
				t.Fatalf("expected bounded OID selection only, got %q", args)
			}
		})
	}
}

type literalSource struct {
	set   wsrationale.CommitSet
	ok    bool
	err   error
	calls int
}

func (s *literalSource) Commits(context.Context, string, wsrationale.CommitQuery) (wsrationale.CommitSet, bool, error) {
	s.calls++
	return s.set, s.ok, s.err
}

func TestLiteralPathCacheFallback(t *testing.T) {
	root := initRepo(t)
	commitOn(t, root, "2026-01-01", map[string]string{"src/a.go": "a"}, "old\n\n## AI Context\n- retained\n")
	commitOn(t, root, "2026-01-02", map[string]string{"other": "x"}, "noise")
	history := expectedCommits(t, root)
	recent := history[:1]
	bad := history[1]
	bad.Date = ""
	opts := wsrationale.Options{Paths: []string{"src"}}
	want := runQuery(t, root, opts)
	if want.ScannedCommits != 1 || want.Truncated {
		t.Fatalf("bad raw fixture: %+v", want)
	}
	for _, tc := range []struct {
		name  string
		src   *literalSource
		walks int
	}{
		{"disabled", nil, 1},
		{"declined", &literalSource{}, 1},
		{"too_large", &literalSource{err: ErrRepoTooLarge}, 1},
		{"read_error", &literalSource{err: errors.New("read failed")}, 1},
		{"incomplete_window", &literalSource{ok: true, set: wsrationale.CommitSet{Commits: recent, TruncatedAt: 1}}, 1},
		{"missing_oid", &literalSource{ok: true, set: wsrationale.CommitSet{Commits: recent}}, 2},
		{"invalid_payload", &literalSource{ok: true, set: wsrationale.CommitSet{Commits: []wsrationale.Commit{bad}}}, 2},
		{"duplicate_oid", &literalSource{ok: true, set: wsrationale.CommitSet{Commits: append(history, history[1])}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := opts
			if tc.src != nil {
				query.CommitSource = tc.src
			}
			r := &countingRunner{}
			got, err := wsrationale.Query(context.Background(), r, root, query)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("fallback %+v err=%v, want %+v", got, err, want)
			}
			if tc.src != nil && tc.src.calls != 1 {
				t.Fatalf("source called %d times", tc.src.calls)
			}
			if len(r.calls) != tc.walks || !slices.Contains(r.calls[tc.walks-1], "--name-only") ||
				!slices.Contains(r.calls[tc.walks-1], ":(top,literal)src") {
				t.Fatalf("want %d walks ending with payload fallback, got %q", tc.walks, r.calls)
			}
		})
	}
}

func TestNewerSchemaFallsBackToGit(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{})
	root := buildParityRepo(t)
	dir := cloneDir(t, cacheHome, root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, DBName)
	db, err := sql.Open("sqlite", storeDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	_, execErr := db.Exec("CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL); INSERT INTO meta VALUES('schema_version', ?)", strconv.Itoa(SchemaVersion+1))
	if err := errors.Join(execErr, db.Close()); err != nil {
		t.Fatal(err)
	}

	if _, ok, err := m.Source(nil).Commits(context.Background(), root, wsrationale.CommitQuery{}); ok || !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("newer schema: ok=%v err=%v, want ErrNewerSchema", ok, err)
	}
	if _, err := os.Stat(path + "-wal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("newer-schema database switched to WAL (stat -wal: %v)", err)
	}
	assertParity(t, root, wsrationale.Options{}, m.Source(nil))
	assertParity(t, root, wsrationale.Options{Query: "cache"}, m.Source(nil))
}

func TestCorruptDatabaseFallsBackToGit(t *testing.T) {
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{})
	root := buildParityRepo(t)
	dir := cloneDir(t, cacheHome, root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	garbage := []byte(strings.Repeat("not a sqlite database \x00\xff", 400))
	if err := os.WriteFile(filepath.Join(dir, DBName), garbage, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := m.Source(nil).Commits(context.Background(), root, wsrationale.CommitQuery{}); ok || err == nil {
		t.Fatalf("corrupt database: ok=%v err=%v, want an error", ok, err)
	}
	assertParity(t, root, wsrationale.Options{}, m.Source(nil))
	assertParity(t, root, wsrationale.Options{Since: "2026-03-05"}, m.Source(nil))
}

// TestCachedScanHasNoScanCap synthesizes more than wsrationale's 20000-commit
// scan cap with git fast-import: the uncached scan truncates at the cap while
// the cache serves full history with the same newest records.
func TestCachedScanHasNoScanCap(t *testing.T) {
	if testing.Short() {
		t.Skip("synthesizes 20k+ commits")
	}
	const total = 20010
	const scanCap = 20000
	root := initRepo(t)
	var stream strings.Builder
	base := int64(1767225600) // 2026-01-01T00:00:00Z
	for i := 1; i <= total; i++ {
		msg := fmt.Sprintf("commit %d\n\n## AI Context\n- decision %d about synthetic history\n", i, i)
		content := fmt.Sprintf("%d\n", i)
		fmt.Fprintf(&stream, "commit refs/heads/main\nmark :%d\ncommitter T <t@example.com> %d +0000\ndata %d\n%s", i, base+int64(i)*60, len(msg), msg)
		if i > 1 {
			fmt.Fprintf(&stream, "from :%d\n", i-1)
		}
		fmt.Fprintf(&stream, "M 644 inline f%d.txt\ndata %d\n%s\n", i%64, len(content), content)
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir = root
	cmd.Stdin = strings.NewReader(stream.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v\n%s", err, out)
	}

	m := newTestManager(t, "", Options{})
	if err := m.Warm(context.Background(), nil, root); err != nil {
		t.Fatal(err)
	}
	src := &recordingSource{inner: m.Source(nil)}
	uncached := runQuery(t, root, wsrationale.Options{})
	cached := runQuery(t, root, wsrationale.Options{CommitSource: src})
	if src.count() != 1 {
		t.Fatalf("cache did not serve: %v", src.errs)
	}
	// All commits share the stemless thread. Only Git's scan cap truncates
	// the history, and neither scan leaves a thread-limit continuation.
	capNote := fmt.Sprintf("truncated at %d", scanCap)
	for _, tc := range []struct {
		name  string
		res   wsrationale.Result
		count int
		notes []string
	}{
		{"uncached", uncached, scanCap, []string{capNote}},
		{"cached", cached, total, nil},
	} {
		r := tc.res
		if r.ScannedCommits != tc.count || r.Truncated != (tc.count == scanCap) ||
			!slices.Equal(r.Omitted, tc.notes) || r.NextBefore != "" {
			t.Fatalf("%s scanned=%d truncated=%v omitted=%v cursor=%q", tc.name, r.ScannedCommits, r.Truncated, r.Omitted, r.NextBefore)
		}
		if len(r.Threads) != 1 || r.Threads[0].Stem != "" {
			t.Fatalf("%s got %d threads, want one stemless thread", tc.name, len(r.Threads))
		}
		if n := len(r.Threads[0].Records); n != tc.count {
			t.Fatalf("%s got %d records, want %d", tc.name, n, tc.count)
		}
	}
	for i, record := range cached.Threads[0].Records {
		if want := fmt.Sprintf("decision %d about synthetic history", total-i); record.Text != want {
			t.Fatalf("cached record %d = %q, want %q", i, record.Text, want)
		}
		if i < scanCap && !reflect.DeepEqual(uncached.Threads[0].Records[i], record) {
			t.Fatalf("record %d differs: uncached %+v cached %+v", i, uncached.Threads[0].Records[i], record)
		}
	}
}

// oidRecordingSource is recordingSource that also forwards the OID source
// extension, so literal-pathspec queries load only selected commits.
type oidRecordingSource struct {
	*recordingSource
	oidServed int // guarded by recordingSource.mu
}

func (s *oidRecordingSource) CommitsByOIDs(ctx context.Context, root string, oids []string) ([]wsrationale.Commit, bool, error) {
	inner := s.inner.(interface {
		CommitsByOIDs(context.Context, string, []string) ([]wsrationale.Commit, bool, error)
	})
	commits, ok, err := inner.CommitsByOIDs(ctx, root, oids)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok && err == nil {
		s.oidServed++
	}
	if err != nil {
		s.errs = append(s.errs, err)
	}
	return commits, ok, err
}

func (s *oidRecordingSource) counts() (whole, byOID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.served, s.oidServed
}

func TestQueryParityCachedVsUncachedWithCorpusCache(t *testing.T) {
	m := newTestManager(t, "", Options{DeltaLimit: 1000})
	root := buildParityRepo(t)
	src := &oidRecordingSource{recordingSource: &recordingSource{inner: m.Source(nil)}}
	cache := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
	t.Cleanup(cache.Clear)

	cases := []wsrationale.Options{
		{},
		{Query: "cache"},
		{Query: "caching ranking layer"},
		{Paths: []string{"src"}},
		{Paths: []string{"src/a.go"}},
		{Paths: []string{"src/**"}},
		{Paths: []string{"**/*.go"}},
		{Paths: []string{"{src,docs}/*"}},
		{Paths: []string{"src"}, Query: "cache"},
		{Since: "2026-03-05"},
		{Since: "2026-01-14", Query: "ranking"},
		{Stems: []string{"260105-feat-alpha"}},
		{ExcludeStem: "260105-feat-alpha"},
		{Kinds: []string{"commit"}},
		{Kinds: []string{"ticket"}},
		{Order: "time", Limit: 1},
	}
	first := runQuery(t, root, wsrationale.Options{Order: "time", Limit: 1})
	if first.NextBefore == "" {
		t.Fatalf("fixture has no second page: %+v", first)
	}
	cases = append(cases, wsrationale.Options{Order: "time", Limit: 1, Before: first.NextBefore})

	runAll := func(stage string) {
		t.Helper()
		for i, opts := range cases {
			want := runQuery(t, root, opts)
			cached := opts
			cached.CommitSource = src
			cached.CorpusCache = cache
			for pass := 0; pass < 2; pass++ { // the second pass can hit the corpus cache
				whole, byOID := src.counts()
				got := runQuery(t, root, cached)
				if wj, gj := wsrationale.FormatJSON(want), wsrationale.FormatJSON(got); wj != gj {
					t.Fatalf("%s case %d pass %d (%+v): FormatJSON differs:\nuncached %s\ncached   %s", stage, i, pass, opts, wj, gj)
				}
				if want.ScannedCommits != got.ScannedCommits || want.Truncated != got.Truncated {
					t.Fatalf("%s case %d pass %d (%+v): uncached %d/%v cached %d/%v", stage, i, pass, opts, want.ScannedCommits, want.Truncated, got.ScannedCommits, got.Truncated)
				}
				afterWhole, afterByOID := src.counts()
				if afterWhole+afterByOID != whole+byOID+1 {
					t.Fatalf("%s case %d pass %d (%+v): source did not serve (errs %v)", stage, i, pass, opts, src.errs)
				}
			}
		}
	}
	probe := func() string {
		t.Helper()
		return wsrationale.FormatJSON(runQuery(t, root, wsrationale.Options{
			Kinds: []string{"ticket"}, Detail: wsrationale.DetailFull, CommitSource: src, CorpusCache: cache,
		}))
	}

	runAll("initial")
	if whole, byOID := src.counts(); whole == 0 || byOID == 0 {
		t.Fatalf("source served whole=%d byOID=%d, want both paths exercised", whole, byOID)
	}
	if counts := cache.Counters(); counts["hits"] == 0 || counts["stores"] == 0 {
		t.Fatalf("corpus cache unused: %v", counts)
	}
	probe()

	ticket := filepath.Join(root, "ai-docs", "tickets", "ready", "260105-feat-alpha.md")
	edit := func(old, new string) {
		t.Helper()
		raw, err := os.ReadFile(ticket)
		if err != nil {
			t.Fatal(err)
		}
		next := strings.Replace(string(raw), old, new, 1)
		if next == string(raw) {
			t.Fatalf("ticket does not contain %q", old)
		}
		if err := os.WriteFile(ticket, []byte(next), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	before, err := os.Stat(ticket)
	if err != nil {
		t.Fatal(err)
	}
	edit("stays in memory", "stays on disk!!")
	if err := os.Chtimes(ticket, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(ticket)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("same-size edit changed size or mtime")
	}
	if got := probe(); !strings.Contains(got, "stays on disk!!") {
		t.Fatalf("stale ticket content: %s", got)
	}
	runAll("same_size_edit")

	edit("as the entry point\n", "as the entry point\n- (3)=c appended caching decision\n")
	if got := probe(); !strings.Contains(got, "appended caching decision") {
		t.Fatalf("missing appended bullet: %s", got)
	}
	runAll("appended_bullet")

	done := filepath.Join(root, "ai-docs", "tickets", ".done", "260105-feat-alpha.md")
	if err := os.MkdirAll(filepath.Dir(done), 0o755); err != nil {
		t.Fatal(err)
	}
	beforeMove := probe()
	if err := os.Rename(ticket, done); err != nil {
		t.Fatal(err)
	}
	if got := probe(); got == beforeMove || !strings.Contains(got, `"done"`) {
		t.Fatalf("status move not reflected: %s", got)
	}
	runAll("moved_to_done")
}
