package wscodeindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func failedSet(paths ...string) failedPaths {
	var f failedPaths
	for _, p := range paths {
		f.add(p)
	}
	return f
}

// numberedPaths returns n distinct paths of exactly size bytes.
func numberedPaths(n, size int) []string {
	out := make([]string, n)
	for i := range out {
		p := fmt.Sprintf("%04d", i)
		out[i] = strings.Repeat("d", size-len(p)) + p
	}
	return out
}

// assertFailedSet checks the paths and their byte count.
func assertFailedSet(t *testing.T, what string, f failedPaths, want ...string) {
	t.Helper()
	if f.overflow {
		t.Fatalf("%s: overflowed", what)
	}
	size := 0
	for _, p := range want {
		size += len(p)
	}
	slices.Sort(want)
	assertStrings(t, what, sortedKeys(f.paths), want...)
	if len(f.paths) != len(want) || f.bytes != size {
		t.Fatalf("%s: %d paths of %d bytes, want %d of %d", what, len(f.paths), f.bytes, len(want), size)
	}
}

func assertOverflow(t *testing.T, what string, f failedPaths) {
	t.Helper()
	if !f.overflow || len(f.paths) != 0 || f.bytes != 0 || !f.has("anything.go") {
		t.Fatalf("%s: not a bare overflow: %d paths, %d bytes, overflow %v", what, len(f.paths), f.bytes, f.overflow)
	}
}

func TestFailedPathsBounds(t *testing.T) {
	wide := maxFailedPathBytes / 16 // 16 such paths fill the byte bound
	for _, tc := range []struct {
		name string
		full []string // exactly at one bound
	}{
		{"count", numberedPaths(maxFailedPaths, 8)},
		{"bytes", numberedPaths(16, wide)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := failedSet(tc.full...)
			assertFailedSet(t, "at the bound", f, slices.Clone(tc.full)...)
			f.add(tc.full[0])
			assertFailedSet(t, "duplicate at the bound", f, slices.Clone(tc.full)...)

			// A replacement at the bound fits, because removals come first.
			added := strings.Repeat("x", len(tc.full[0]))
			next := f.update(tc.full[:1], []string{added})
			assertFailedSet(t, "replacement", next, append(slices.Clone(tc.full[1:]), added)...)

			over := f.update(nil, []string{"x"})
			assertOverflow(t, "one more", over)
			over.add("y")
			assertOverflow(t, "add after overflow", over)
			assertOverflow(t, "repair after overflow", over.update(tc.full, nil))
			// Every step above left the shared set alone.
			assertFailedSet(t, "source", f, slices.Clone(tc.full)...)
		})
	}
}

func TestFailedPathsUnion(t *testing.T) {
	a, b := failedSet("a.go", "both.go"), failedSet("b.go", "both.go")
	assertFailedSet(t, "union", a.union(b), "a.go", "b.go", "both.go")
	assertFailedSet(t, "left", a, "a.go", "both.go")
	assertFailedSet(t, "right", b, "b.go", "both.go")

	full := failedSet(numberedPaths(maxFailedPaths, 8)...)
	assertFailedSet(t, "overlap at the bound", full.union(failedSet(numberedPaths(3, 8)...)), numberedPaths(maxFailedPaths, 8)...)
	assertOverflow(t, "past the bound", full.union(a))
	over := failedPaths{overflow: true}
	assertOverflow(t, "overflow on the right", a.union(over))
	assertOverflow(t, "overflow on the left", over.union(a))
}

func TestFailedPathsTextQuery(t *testing.T) {
	known := Result{ParseFailures: 1, failed: failedSet("bad.go")}
	with := func(edit func(*Result)) Result {
		r := known
		edit(&r)
		return r
	}
	capNote := (&pager{plan: &queryPlan{}, capped: true, rowCap: 7}).result().Notes
	for _, tc := range []struct {
		name          string
		res           Result
		respectIgnore bool
		narrowed      bool
	}{
		{"no failures", Result{}, true, true},
		{"known failure", known, true, true},
		{"parse failure note", with(func(r *Result) { r.Notes = []string{"1" + parseFailedNoteSuffix} }), true, true},
		{"ignored files wanted", known, false, false},
		{"status", with(func(r *Result) { r.Status = grammarPartial }), true, false},
		{"row cap", with(func(r *Result) { r.Notes = capNote }), true, false},
		{"usage file cap", with(func(r *Result) { r.Notes = []string{usageFileCapNote} }), true, false},
		{"unknown failure", with(func(r *Result) { r.ParseFailures = 2 }), true, false},
		{"overflow", with(func(r *Result) { r.failed = failedPaths{overflow: true} }), true, false},
	} {
		// A caller's own stale narrowing never survives.
		q := tc.res.TextQuery(Query{Pattern: "x", Scope: "sub", SkipIndexed: true, failed: failedSet("stale.go")}, tc.respectIgnore)
		if q.SkipIndexed != tc.narrowed || q.Pattern != "x" || q.Scope != "sub" {
			t.Errorf("%s: narrowed %v, want %v (%+v)", tc.name, q.SkipIndexed, tc.narrowed, q)
		}
		want := failedPaths{}
		if tc.narrowed {
			want = tc.res.failed
		}
		if q.failed.overflow || !maps.Equal(q.failed.paths, want.paths) {
			t.Errorf("%s: text query keeps %v, want %v", tc.name, sortedKeys(q.failed.paths), sortedKeys(want.paths))
		}
	}
}

// failedText runs the text tier behind res and returns its rows' paths and
// the files it opened.
func failedText(t *testing.T, repo *gitRepo, res Result, q Query) (rows, opened []string) {
	t.Helper()
	opener := &countingOpener{}
	opts := textOpts(repo)
	opts.OpenDirty = opener.open
	q.Limit = maxTextLimit
	hits, n := searchTextT(t, opts, res.TextQuery(q, true), true)
	if n != len(hits) {
		t.Fatalf("count %d for %d rows", n, len(hits))
	}
	for _, r := range hits {
		rows = append(rows, r.Path)
	}
	slices.Sort(rows)
	return rows, opener.take(repo.root)
}

// A file that fails to parse stays in the text tier on every later search
// while healthy indexed files stay out of it, and only through the search's
// own scope, Include, and file guard.
func TestFailedPathsNarrowPersistently(t *testing.T) {
	useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	bad := goNoSymbols + "// Needle\n"
	repo := newGitRepo(t, map[string]string{
		"a.go": goFunc("Needle"), "bad.go": bad, "sub/bad.go": bad, "sub/ok.go": goFunc("NeedleSub"), "doc.md": "Needle\n",
	})
	opts := h.opts(repo)
	check := func(what string, res Result, q Query, want ...string) {
		t.Helper()
		rows, opened := failedText(t, repo, res, q)
		assertStrings(t, what+" rows", rows, want...)
		assertStrings(t, what+" opened", opened, want...)
	}
	needle := Query{Pattern: "Needle"}
	first := h.search(opts, "Needle")
	check("first", first, needle, "bad.go", "doc.md", "sub/bad.go")
	assertStrings(t, "definitions", rowNames(first), "a.go:Needle", "sub/ok.go:NeedleSub")

	// A later refresh parses neither broken file and still knows them.
	repo.write("a.go", goFunc("NeedleTwo"))
	h.m.HintWrite(filepath.Join(repo.root, "a.go"), nil)
	second := h.search(opts, "Needle")
	check("second refresh", second, needle, "bad.go", "doc.md", "sub/bad.go")
	check("scoped", second, Query{Pattern: "Needle", Scope: "sub"}, "sub/bad.go")
	check("scoped file", second, Query{Pattern: "Needle", Scope: "bad.go", ScopeFile: true}, "bad.go")
	check("include", second, Query{Pattern: "Needle", Include: func(p string) bool { return p != "bad.go" }}, "doc.md", "sub/bad.go")

	// The guard still decides whether a failed file may be read.
	guarded := textOpts(repo)
	guarded.OpenDirty = func(p string) (*os.File, error) {
		if filepath.Base(p) == "bad.go" {
			return nil, fs.ErrPermission
		}
		return os.Open(p)
	}
	q := second.TextQuery(needle, true)
	q.Limit = 10
	hits, n, err := SearchText(context.Background(), guarded, q, true)
	if !errors.Is(err, ErrTextIncomplete) || n != 1 {
		t.Fatalf("denied failed files: n=%d err=%v", n, err)
	}
	assertStrings(t, "denied rows", textHits(hits), "doc.md:1:Needle")

	// Fixing a file takes it out; results already returned keep their set.
	repo.write("bad.go", goFunc("NeedleFixed"))
	h.m.HintWrite(filepath.Join(repo.root, "bad.go"), nil)
	third := h.search(opts, "Needle")
	check("repaired", third, needle, "doc.md", "sub/bad.go")
	assertFailedSet(t, "earlier result", second.failed, "bad.go", "sub/bad.go")
	assertFailedSet(t, "repaired result", third.failed, "sub/bad.go")
}

// Too many failed files keep the full text scan. Repairs seen by incremental
// refreshes cannot name the paths that were dropped, so only a recount of the
// whole mapping narrows again.
func TestFailedPathsOverflowUntilRecount(t *testing.T) {
	useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	files := map[string]string{"a.go": goFunc("Needle")}
	for _, p := range numberedPaths(maxFailedPaths+1, 8) {
		files[p+".go"] = goNoSymbols // one blob, so one parse
	}
	files["bad.go"] = goNoSymbols + "// Needle\n"
	repo := newGitRepo(t, files)
	result := func(s *snapshot) Result {
		q := Query{Pattern: "Needle"}
		res, err := s.annotate(context.Background(), mustSearch(t, h.db, repo.root, q), q, nil)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	check := func(what string, s *snapshot, failures int, overflow bool, want ...string) {
		t.Helper()
		if s.parseFailed != failures || s.failed.overflow != overflow {
			t.Fatalf("%s: %d failures, overflow %v; want %d, %v", what, s.parseFailed, s.failed.overflow, failures, overflow)
		}
		res := result(s)
		if narrowed := res.TextQuery(Query{}, true).SkipIndexed; narrowed == overflow {
			t.Fatalf("%s: narrowed %v with overflow %v", what, narrowed, overflow)
		}
		rows, _ := failedText(t, repo, res, Query{Pattern: "Needle"})
		assertStrings(t, what, rows, want...)
	}
	full := h.refresh(repo, nil)
	check("full refresh", full, maxFailedPaths+2, true, "a.go", "bad.go")

	// Repair all but two files, which would fit the bound many times over.
	var repaired []string
	for p := range files {
		if p != "a.go" && p != "bad.go" && p != "dddd0000.go" {
			repaired = append(repaired, p)
			repo.remove(p)
		}
	}
	incremental := h.hinted(repo, full, &gitProbeLog{}, hintPaths(repaired...))
	check("repaired incrementally", incremental, 2, true, "a.go", "bad.go")

	// A new HEAD lists and recounts everything.
	repo.git("commit", "-qam", "repair")
	recounted := h.refresh(repo, incremental)
	check("recounted", recounted, 2, false, "bad.go")
	assertFailedSet(t, "recounted set", recounted.failed, "bad.go", "dddd0000.go")
	if !full.failed.overflow || !incremental.failed.overflow {
		t.Fatal("the recount changed an earlier snapshot's set")
	}
}

// usageFailing is a SearchUsage answer whose candidates paths failed to
// parse. A syntax error is no failure, so the items are merged directly.
func usageFailing(h *managerHarness, paths ...string) UsageResult {
	u := &usageRun{
		loader: h.m.grammarLoader(), ts: &textScan{lim: defaultTextLimits},
		paths: paths, threshold: 1, pending: map[string]map[string]int{},
	}
	for i, p := range paths {
		u.merge(&usageItem{seq: i, rel: p, failed: true})
	}
	return u.result()
}

func TestFailedPathsFromUsage(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"healthy.go": "Needle\n", "use.go": "Needle\n", "def.go": "Needle\n", "sub/both.go": "Needle\n", "doc.md": "Needle\n",
	})
	use := usageFailing(h, "sub/both.go", "use.go")
	if !use.Incomplete || !slices.ContainsFunc(use.Notes, parseFailureNote) {
		t.Fatalf("usage failures not reported: %+v", use)
	}
	defs := Result{ParseFailures: 2, failed: failedSet("def.go", "sub/both.go")}
	merged := defs.WithUsageFailures(use)
	merged.Notes = use.Notes // as a caller merges them
	assertFailedSet(t, "definition result", defs.failed, "def.go", "sub/both.go")
	assertFailedSet(t, "usage result", use.failed, "sub/both.go", "use.go")

	for _, tc := range []struct {
		name string
		res  Result
		q    Query
		want []string
	}{
		{"usage alone", Result{Notes: use.Notes}.WithUsageFailures(use), Query{}, []string{"doc.md", "sub/both.go", "use.go"}},
		{"with definitions", merged, Query{}, []string{"def.go", "doc.md", "sub/both.go", "use.go"}},
		{"scoped", merged, Query{Scope: "sub"}, []string{"sub/both.go"}},
		{"include", merged, Query{Include: func(p string) bool { return p != "use.go" }}, []string{"def.go", "doc.md", "sub/both.go"}},
		{"without usage", defs, Query{}, []string{"def.go", "doc.md", "sub/both.go"}},
	} {
		tc.q.Pattern = "Needle"
		rows, opened := failedText(t, repo, tc.res, tc.q)
		assertStrings(t, tc.name+" rows", rows, tc.want...)
		assertStrings(t, tc.name+" opened", opened, tc.want...)
	}

	// More usage failures than the bound keep the full text scan.
	over := defs.WithUsageFailures(usageFailing(h, numberedPaths(maxFailedPaths+1, 8)...))
	if over.TextQuery(Query{}, true).SkipIndexed {
		t.Fatal("overflowed usage failures narrowed the text scan")
	}
	rows, _ := failedText(t, repo, over, Query{Pattern: "Needle"})
	assertStrings(t, "usage overflow", rows, "def.go", "doc.md", "healthy.go", "sub/both.go", "use.go")
}

// Truncated files stay in the narrowed text tier beside the failed ones, but
// never stand in for a parse failure whose path is unknown.
func TestTruncatedPathsTextQuery(t *testing.T) {
	many := func(prefix string, n int) failedPaths {
		var f failedPaths
		for _, p := range numberedPaths(n, 8) {
			f.add(prefix + p)
		}
		return f
	}
	for _, tc := range []struct {
		name string
		res  Result
		want []string // nil keeps the full text scan
	}{
		{"truncated alone", Result{truncated: failedSet("cut.go")}, []string{"cut.go"}},
		{"beside a failure", Result{ParseFailures: 1, failed: failedSet("bad.go"), truncated: failedSet("cut.go")}, []string{"bad.go", "cut.go"}},
		{"failed and truncated", Result{ParseFailures: 1, failed: failedSet("bad.go"), truncated: failedSet("bad.go")}, []string{"bad.go"}},
		{"unknown failure", Result{ParseFailures: 2, failed: failedSet("bad.go"), truncated: failedSet("cut.go")}, nil},
		{"truncated overflow", Result{truncated: failedPaths{overflow: true}}, nil},
		{"combined at the bound", Result{ParseFailures: 1, failed: failedSet("bad.go"), truncated: many("t", maxFailedPaths-1)},
			append(sortedKeys(many("t", maxFailedPaths-1).paths), "bad.go")},
		{"combined overflow", Result{ParseFailures: 1, failed: failedSet("bad.go"), truncated: many("t", maxFailedPaths)}, nil},
	} {
		q := tc.res.TextQuery(Query{Pattern: "x"}, true)
		if q.SkipIndexed != (tc.want != nil) {
			t.Errorf("%s: narrowed %v", tc.name, q.SkipIndexed)
			continue
		}
		assertFailedSet(t, tc.name, q.failed, tc.want...)
		if tc.res.ServedAll() || tc.res.TruncationNote() == "" {
			t.Errorf("%s: the result claims to be complete", tc.name)
		}
	}
}

func TestTruncatedPathsScope(t *testing.T) {
	s := &snapshot{truncatedPaths: failedSet("dir/a.go", "dir/sub/b.go", "dir2/c.go", "dir.go")}
	all := sortedKeys(s.truncatedPaths.paths)
	for _, tc := range []struct {
		name    string
		q       Query
		visible []string // paths Include may be asked about
	}{
		{"worktree", Query{}, all},
		{"directory", Query{Scope: "dir"}, []string{"dir/a.go", "dir/sub/b.go"}},
		{"file", Query{Scope: "dir/a.go", ScopeFile: true}, []string{"dir/a.go"}},
		{"file named as a directory", Query{Scope: "dir/a.go"}, nil},
		{"directory named as a file", Query{Scope: "dir", ScopeFile: true}, nil},
		{"healthy sibling", Query{Scope: "dir/ok"}, nil},
	} {
		res, err := s.annotate(context.Background(), Result{}, tc.q, nil)
		if err != nil {
			t.Fatal(err)
		}
		assertFailedSet(t, tc.name, res.truncated, slices.Clone(tc.visible)...)
		if res.ServedAll() != (len(tc.visible) == 0) {
			t.Errorf("%s: served all %v", tc.name, res.ServedAll())
		}
		// A denied path leaves no trace in the result.
		var asked []string
		tc.q.Include = func(p string) bool { asked = append(asked, p); return false }
		if res, err = s.annotate(context.Background(), Result{}, tc.q, nil); err != nil {
			t.Fatal(err)
		}
		assertStrings(t, tc.name+" asked", asked, tc.visible...)
		if !res.ServedAll() || res.TruncationNote() != "" || len(res.TextQuery(Query{}, true).failed.paths) != 0 {
			t.Errorf("%s: a denied path shows in %+v", tc.name, res)
		}
	}
	assertFailedSet(t, "snapshot", s.truncatedPaths, slices.Clone(all)...)

	ctx, cancel := context.WithCancel(context.Background())
	asked := 0
	_, err := s.annotate(ctx, Result{}, Query{Include: func(string) bool { asked++; cancel(); return true }}, nil)
	if !errors.Is(err, context.Canceled) || asked != 1 {
		t.Fatalf("canceled: err %v after %d paths", err, asked)
	}

	// An overflowed set names no path, so it counts against every scope.
	over := &snapshot{truncatedPaths: failedPaths{overflow: true}}
	res, err := over.annotate(context.Background(), Result{}, Query{Scope: "dir", Include: func(string) bool {
		t.Error("Include asked about an unknown path")
		return false
	}}, nil)
	if err != nil || !res.truncated.overflow || res.ServedAll() {
		t.Fatalf("overflow: %+v, %v", res, err)
	}
}

// seedTruncated stores src's blob as one whose extraction hit a bound, so a
// refresh finds it and does not parse the file.
func seedTruncated(t *testing.T, db *sql.DB, src string, hasError bool, syms ...Symbol) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := insertBlob(ctx, tx, gitBlobOID("sha1", []byte(src)), "go", syms, hasError, true); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// The truncated paths an incremental refresh keeps always equal a full
// recount, and only real parse errors reach the parse counts.
func TestTruncatedPathsDeltaMatchesRecount(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go", "python")
	const zero, whole = "package zero\n", "class Whole:\n  pass\n"
	deep := nestedPythonClasses(maxExtractDepth) // parsed for real
	seedTruncated(t, h.db, zero, false)
	seedTruncated(t, h.db, goNoSymbols, true)
	repo := newGitRepo(t, map[string]string{
		"a.go": goFunc("Alpha"), "zero.go": zero, "bad.go": goNoSymbols, "deep.py": deep, "b.py": whole,
	})
	check := func(what string, s *snapshot, failures int, want ...string) {
		t.Helper()
		full := h.refresh(repo, nil)
		for _, c := range []struct {
			how string
			s   *snapshot
		}{{"kept", s}, {"recounted", full}} {
			if c.s.parseFailed != failures || c.s.recoverableErrors != 0 || c.s.status != "" {
				t.Fatalf("%s, %s: %d failed, %d recoverable, status %q; want %d failed", what, c.how,
					c.s.parseFailed, c.s.recoverableErrors, c.s.status, failures)
			}
			assertFailedSet(t, what+", "+c.how, c.s.truncatedPaths, slices.Clone(want)...)
		}
	}
	s := h.refresh(repo, nil)
	check("full", s, 1, "bad.go", "deep.py", "zero.go")
	check("warm", h.refresh(repo, s), 1, "bad.go", "deep.py", "zero.go")
	first := s
	for _, step := range []struct {
		name     string
		edit     func()
		hints    []string // targeted when set, else git status
		failures int
		want     []string
	}{
		{"unrelated edit", func() { repo.write("a.go", goFunc("Beta")) }, []string{"a.go"}, 1, []string{"bad.go", "deep.py", "zero.go"}},
		{"newly truncated", func() { repo.write("b.py", nestedPythonClasses(maxExtractDepth+1)) }, []string{"b.py"}, 1, []string{"b.py", "bad.go", "deep.py", "zero.go"}},
		{"targeted repair", func() { repo.write("deep.py", whole) }, []string{"deep.py"}, 1, []string{"b.py", "bad.go", "zero.go"}},
		{"copy of a stored blob", func() { repo.write("copy.py", deep) }, nil, 1, []string{"b.py", "bad.go", "copy.py", "zero.go"}},
		{"untracked deletion", func() { repo.remove("copy.py") }, nil, 1, []string{"b.py", "bad.go", "zero.go"}},
		{"tracked deletion", func() { repo.remove("bad.go") }, []string{"bad.go"}, 0, []string{"b.py", "zero.go"}},
		{"back to the committed files", func() { repo.git("checkout", "--", ".") }, nil, 1, []string{"bad.go", "deep.py", "zero.go"}},
	} {
		step.edit()
		if step.hints == nil {
			clock.advance(2 * snapshotTTL)
			s = h.refresh(repo, s)
		} else {
			s = h.hinted(repo, s, &gitProbeLog{}, hintPaths(step.hints...))
		}
		check(step.name, s, step.failures, step.want...)
	}
	assertFailedSet(t, "first snapshot", first.truncatedPaths, "bad.go", "deep.py", "zero.go")

	// Past the bound only a recount names the paths again; the failed set and
	// the counts are not affected.
	extra := numberedPaths(maxFailedPaths, 8)
	for _, p := range extra {
		repo.write(p+".py", deep)
	}
	clock.advance(2 * snapshotTTL)
	s = h.refresh(repo, s)
	assertOverflow(t, "too many", s.truncatedPaths)
	for _, p := range extra {
		repo.remove(p + ".py")
	}
	clock.advance(2 * snapshotTTL)
	s = h.refresh(repo, s)
	assertOverflow(t, "repaired incrementally", s.truncatedPaths)
	assertFailedSet(t, "failed set", s.failed, "bad.go")
	check("recount", h.refresh(repo, s.invalidated()), 1, "bad.go", "deep.py", "zero.go")
}

// Both Search paths report a truncated file only to a query that covers it,
// and the text tier then finds the definition the index left out.
func TestTruncatedPathsInResults(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	cut := "package a\n\nfunc NeedleKept() {}\n\nfunc NeedleDropped() {}\n"
	repo := newGitRepo(t, map[string]string{
		"sub/cut.go": cut, "sub/ok.go": goFunc("NeedleSub"), "sub2/ok.go": goFunc("NeedleOther"), "doc.md": "Needle\n",
	})
	db, err := openStore(context.Background(), r.h.shared)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedTruncated(t, db, cut, false, sym(kindFn, "NeedleKept", "NeedleKept", "func NeedleKept()", 3, 3, tierConfirmed))

	bounded, _ := r.boundedOpts(repo, os.Open)
	for _, path := range []struct {
		name string
		opts Options
	}{{"bounded", bounded}, {"synchronous", r.h.opts(repo)}} {
		for _, tc := range []struct {
			name     string
			q        Query
			reported bool
			text     []string // files the text tier opens
		}{
			{"worktree", Query{}, true, []string{"doc.md", "sub/cut.go"}},
			{"directory", Query{Scope: "sub"}, true, []string{"sub/cut.go"}},
			{"file", Query{Scope: "sub/cut.go", ScopeFile: true}, true, []string{"sub/cut.go"}},
			{"healthy file", Query{Scope: "sub/ok.go", ScopeFile: true}, false, nil},
			{"healthy sibling", Query{Scope: "sub2"}, false, nil},
			{"excluded", Query{Include: func(p string) bool { return p != "sub/cut.go" }}, false, []string{"doc.md"}},
		} {
			what := path.name + ", " + tc.name
			tc.q.Pattern, tc.q.Limit = "Needle", 100
			res, err := r.h.m.Search(context.Background(), path.opts, tc.q)
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if res.Status != "" || res.ParseFailures != 0 || res.RecoverableErrors != 0 {
				t.Fatalf("%s: %+v", what, res)
			}
			merged := res.WithUsageFailures(UsageResult{})
			if (res.TruncationNote() != "") != tc.reported || res.ServedAll() == tc.reported || merged.ServedAll() == tc.reported {
				t.Errorf("%s: note %q, served all %v", what, res.TruncationNote(), res.ServedAll())
			}
			_, opened := failedText(t, repo, res, tc.q)
			assertStrings(t, what+" text tier", opened, tc.text...)
		}
	}
	rows, _, err := SearchText(context.Background(), textOpts(repo),
		r.h.search(bounded, "NeedleDropped").TextQuery(Query{Pattern: "NeedleDropped", Limit: 10}, true), true)
	if err != nil {
		t.Fatal(err)
	}
	assertStrings(t, "dropped definition", textHits(rows), "sub/cut.go:5:func NeedleDropped() {}")
}

// producing is a usageRun over paths under an empty root, ready for produce.
func producing(t *testing.T, ctx context.Context, paths ...string) *usageRun {
	return &usageRun{
		ctx: ctx, paths: paths,
		ts: &textScan{ctx: ctx, root: t.TempDir(), dirs: map[string]bool{}},
	}
}

func TestSearchUsageDeferredPathsKeepOrder(t *testing.T) {
	// gone.go is read, and found missing, between the deferred paths.
	u := producing(t, context.Background(), "a.md", "gone.go", "b.txt", "c.md")
	results := make(chan *usageItem, 1)
	if err := u.produce(nil, results, make(chan struct{}, 1)); err != nil {
		t.Fatal(err)
	}
	if final := <-results; !final.final {
		t.Fatalf("not the final item: %+v", final)
	}
	assertStrings(t, "deferred", u.textPaths, "a.md", "b.txt", "c.md")
}

func TestSearchUsageCancelInDeferredPaths(t *testing.T) {
	cause := errors.New("canceled by the test")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	u := producing(t, ctx, "a.md", "b.md")
	err := u.produce(nil, make(chan *usageItem, 1), make(chan struct{}, 1))
	if !errors.Is(err, cause) || len(u.textPaths) != 0 {
		t.Fatalf("err %v, deferred %v", err, u.textPaths)
	}
}
