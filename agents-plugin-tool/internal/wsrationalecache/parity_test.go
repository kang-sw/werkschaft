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

// recordingSource counts how often the wrapped source actually served.
type recordingSource struct {
	inner  wsrationale.CommitSource
	mu     sync.Mutex
	served int
	errs   []error
}

func (s *recordingSource) Commits(ctx context.Context, root string, q wsrationale.CommitQuery) (wsrationale.CommitSet, bool, error) {
	c, ok, err := s.inner.Commits(ctx, root, q)
	s.mu.Lock()
	defer s.mu.Unlock()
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
	// A literal-pathspec scan stays on git and never consults the source.
	before := src.count()
	assertParity(t, root, wsrationale.Options{Paths: []string{"src/**"}}, src)
	if src.count() != before {
		t.Fatal("literal-pathspec scan consulted the cache")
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
	// Both pages hit the default record limit. Only the uncached scan
	// stops reading history at the commit cap.
	if !uncached.Truncated || !cached.Truncated {
		t.Fatalf("expected both pages truncated by limit: uncached=%v cached=%v", uncached.Truncated, cached.Truncated)
	}
	capNote := fmt.Sprintf("truncated at %d", scanCap)
	if uncached.ScannedCommits != scanCap || !slices.Contains(uncached.Omitted, capNote) {
		t.Fatalf("uncached scanned %d omitted=%v, want the %d cap", uncached.ScannedCommits, uncached.Omitted, scanCap)
	}
	if cached.ScannedCommits != total || slices.Contains(cached.Omitted, capNote) {
		t.Fatalf("cached scanned %d omitted=%v, want all %d commits without a scan cap", cached.ScannedCommits, cached.Omitted, total)
	}
	if !reflect.DeepEqual(uncached.Threads, cached.Threads) {
		t.Fatalf("newest records differ:\nuncached %+v\ncached   %+v", uncached.Threads, cached.Threads)
	}
}
