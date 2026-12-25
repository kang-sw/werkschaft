package wscodeindex

import (
	"context"
	"path/filepath"
	"sort"
	"sync"
	"testing"
)

// The integration tests drive a real Manager over several worktrees of one
// clone that share its store: real git, the pinned grammars, and the
// ctx-carried parse hook and OpenDirty as the only observation points.

// parseCounter counts the blobs parsed under its context.
type parseCounter struct {
	mu sync.Mutex
	n  int
}

func (c *parseCounter) context() context.Context {
	return withParseHook(context.Background(), func(string) {
		c.mu.Lock()
		c.n++
		c.mu.Unlock()
	})
}

func (c *parseCounter) take() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.n
	c.n = 0
	return n
}

func sortedRowNames(res Result) []string {
	out := rowNames(res)
	sort.Strings(out)
	return out
}

func TestIntegrationSharedWorktreesIsolateDirtyAndStaleRevisions(t *testing.T) {
	clock := useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	repo := newGitRepo(t, map[string]string{
		"shared.go": "package p\n\nfunc IsoSharedA() {}\n\nfunc IsoSharedB() {}\n\nfunc IsoSharedC() {}\n",
		"mod.go":    "package p\n\nfunc IsoModOld() {}\n",
		"del.go":    "package p\n\nfunc IsoDel() {}\n",
		"stale.go":  "package p\n\nfunc IsoStaleOld() {}\n",
	})
	opener := &countingOpener{}
	parses := &parseCounter{}
	search := func(opts Options, q Query) Result {
		t.Helper()
		res, err := h.m.Search(parses.context(), opts, q)
		if err != nil {
			t.Fatalf("search %+v in %s: %v", q, opts.Root, err)
		}
		return res
	}
	all := func(opts Options) []string {
		t.Helper()
		return sortedRowNames(search(opts, Query{Pattern: "Iso", Limit: 100}))
	}
	mainOpts := h.opts(repo)
	mainOpts.OpenDirty = opener.open
	initial := []string{"del.go:IsoDel", "mod.go:IsoModOld", "shared.go:IsoSharedA", "shared.go:IsoSharedB",
		"shared.go:IsoSharedC", "stale.go:IsoStaleOld"}
	assertStrings(t, "main cold", all(mainOpts), initial...)
	if n := parses.take(); n != 4 {
		t.Fatalf("main cold index parsed %d blobs, want 4", n)
	}
	assertStrings(t, "main cold opens", opener.take(repo.root))
	db := h.clone(h.shared).db
	blobs := countRows(t, db, `SELECT count(*) FROM blobs`)
	symbols := countRows(t, db, `SELECT count(*) FROM symbols`)

	// A second worktree at the same commit maps every clean blob the first
	// one stored: no parse and no working-tree open.
	second := &gitRepo{t: t, root: filepath.Join(filepath.Dir(repo.root), "second"), env: repo.env}
	repo.git("worktree", "add", "-q", "-b", "side", second.root)
	sideOpts := h.opts(second)
	sideOpts.OpenDirty = opener.open
	assertStrings(t, "second cold", all(sideOpts), initial...)
	if n := parses.take(); n != 0 {
		t.Fatalf("second worktree parsed %d blobs, want 0", n)
	}
	assertStrings(t, "second worktree opens", opener.take(second.root))
	if b, s := countRows(t, db, `SELECT count(*) FROM blobs`), countRows(t, db, `SELECT count(*) FROM symbols`); b != blobs || s != symbols {
		t.Fatalf("second worktree grew the store: blobs %d->%d symbols %d->%d", blobs, b, symbols, s)
	}

	// The first worktree commits a new stale.go, leaving the second at the
	// older revision, then modifies, adds, and deletes files without
	// committing; the second adds its own untracked file.
	repo.write("stale.go", "package p\n\nfunc IsoStaleNew() {}\n")
	repo.git("commit", "-q", "-am", "stale")
	repo.write("mod.go", "package p\n\nfunc IsoModNew() {}\n")
	repo.write("new.go", "package p\n\nfunc IsoNewA() {}\n\nfunc IsoNewB() {}\n")
	repo.remove("del.go")
	second.write("side.go", "package p\n\nfunc IsoSide() {}\n")
	clock.advance(snapshotTTL)

	mainWant := []string{"mod.go:IsoModNew", "new.go:IsoNewA", "new.go:IsoNewB", "shared.go:IsoSharedA",
		"shared.go:IsoSharedB", "shared.go:IsoSharedC", "stale.go:IsoStaleNew"}
	sideWant := []string{"del.go:IsoDel", "mod.go:IsoModOld", "shared.go:IsoSharedA", "shared.go:IsoSharedB",
		"shared.go:IsoSharedC", "side.go:IsoSide", "stale.go:IsoStaleOld"}
	assertStrings(t, "main after changes", all(mainOpts), mainWant...)
	if n := parses.take(); n != 3 {
		t.Fatalf("main refresh parsed %d blobs, want 3 (committed stale.go, dirty mod.go and new.go)", n)
	}
	assertStrings(t, "main dirty opens", opener.take(repo.root), "mod.go", "new.go")
	assertStrings(t, "second after changes", all(sideOpts), sideWant...)
	if n := parses.take(); n != 1 {
		t.Fatalf("second refresh parsed %d blobs, want 1 (untracked side.go)", n)
	}
	assertStrings(t, "second dirty opens", opener.take(second.root), "side.go")

	// Both revisions and both overlays live in the one store; the shared
	// clean blob is stored once and mapped twice.
	for query, want := range map[string]int{
		`SELECT count(*) FROM symbols WHERE name = 'IsoSharedA'`:                                      1,
		`SELECT count(*) FROM worktree_files WHERE path = 'shared.go'`:                                2,
		`SELECT count(*) FROM symbols WHERE name IN ('IsoStaleOld', 'IsoStaleNew')`:                   2,
		`SELECT count(*) FROM symbols WHERE name IN ('IsoModOld', 'IsoModNew', 'IsoDel')`:             3,
		`SELECT count(*) FROM worktree_files WHERE dirty = 1`:                                         3,
		`SELECT count(*) FROM worktree_files WHERE path = 'del.go'`:                                   1,
		`SELECT count(*) FROM symbols WHERE name IN ('IsoNewA', 'IsoNewB', 'IsoSide')`:                3,
		`SELECT count(DISTINCT worktree_id) FROM worktree_files WHERE path IN ('mod.go', 'stale.go')`: 2,
	} {
		if got := countRows(t, db, query); got != want {
			t.Fatalf("%s = %d, want %d", query, got, want)
		}
	}

	for _, wt := range []struct {
		name string
		opts Options
		want []string
	}{{"main", mainOpts, mainWant}, {"second", sideOpts, sideWant}} {
		full := search(wt.opts, Query{Pattern: "Iso", Limit: 100})
		assertStrings(t, wt.name+" rows", sortedRowNames(full), wt.want...)
		if full.Confirmed != len(wt.want) || full.Candidates != 0 || full.Exact != 0 || full.NextOffset != 0 {
			t.Fatalf("%s counts: confirmed %d candidates %d exact %d next %d, want %d confirmed",
				wt.name, full.Confirmed, full.Candidates, full.Exact, full.NextOffset, len(wt.want))
		}
		// Pages of two reproduce the full scoped rowset with unchanged
		// counts, although the store interleaves the other worktree's rows.
		var paged []string
		for offset, pages := 0, 1; ; pages++ {
			page := search(wt.opts, Query{Pattern: "Iso", Offset: offset, Limit: 2})
			if page.Confirmed != full.Confirmed || page.Candidates != full.Candidates || page.Exact != full.Exact {
				t.Fatalf("%s page at %d: counts %+v differ from %+v", wt.name, offset, page, full)
			}
			paged = append(paged, rowNames(page)...)
			if page.NextOffset == 0 {
				if pages != (len(wt.want)+1)/2 {
					t.Fatalf("%s: %d pages, want %d", wt.name, pages, (len(wt.want)+1)/2)
				}
				break
			}
			if len(page.Rows) != 2 || page.NextOffset != offset+2 {
				t.Fatalf("%s page at %d: %d rows, next_offset %d", wt.name, offset, len(page.Rows), page.NextOffset)
			}
			offset = page.NextOffset
		}
		assertStrings(t, wt.name+" pages", paged, rowNames(full)...)
		// The scan path (no literal of three characters) scopes the same way.
		assertStrings(t, wt.name+" scan rows", sortedRowNames(search(wt.opts, Query{Pattern: "^Is", Limit: 100})), wt.want...)
	}

	// Exact counts never see the other worktree's dirty or stale symbols.
	mainOnly := []string{"IsoModNew", "IsoNewA", "IsoStaleNew"}
	sideOnly := []string{"IsoModOld", "IsoDel", "IsoStaleOld", "IsoSide"}
	for _, tc := range []struct {
		opts       Options
		has, lacks []string
	}{{mainOpts, mainOnly, sideOnly}, {sideOpts, sideOnly, mainOnly}} {
		for _, name := range tc.has {
			res := search(tc.opts, Query{Pattern: name, Limit: 100})
			if len(res.Rows) != 1 || res.Confirmed != 1 || res.Exact != 1 {
				t.Fatalf("%s in %s: rows %q confirmed %d exact %d, want 1 each", name, tc.opts.Root, rowNames(res), res.Confirmed, res.Exact)
			}
		}
		for _, name := range tc.lacks {
			res := search(tc.opts, Query{Pattern: name, Limit: 100})
			if len(res.Rows) != 0 || res.Confirmed != 0 || res.Exact != 0 || res.Candidates != 0 {
				t.Fatalf("%s leaked into %s: rows %q counts %+v", name, tc.opts.Root, rowNames(res), res)
			}
		}
	}
	if n := parses.take(); n != 0 {
		t.Fatalf("warm queries parsed %d blobs", n)
	}
	assertStrings(t, "warm opens", opener.take(repo.root))
}
