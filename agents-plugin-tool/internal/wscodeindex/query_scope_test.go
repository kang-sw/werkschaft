package wscodeindex

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// seedOutlineStore maps two Go blobs whose Tier 1 and Tier 2 symbols
// interleave by line, so a tier-first order and a (path, start_line) order
// differ.
func seedOutlineStore(t *testing.T) *sql.DB {
	t.Helper()
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go",
		sym(kindFn, "Alpha", "Alpha", "func Alpha()", 1, 2, tierConfirmed),
		sym(kindFn, "Bravo", "Bravo", "func Bravo()", 3, 4, tierCandidate),
		sym(kindType, "Charlie", "Charlie", "type Charlie struct{}", 5, 5, tierConfirmed),
	)
	seedBlob(t, db, "o2", "go",
		sym(kindFn, "Delta", "Delta", "func Delta()", 2, 2, tierCandidate),
		sym(kindVar, "Echo", "Echo", "var Echo int", 1, 1, tierConfirmed),
	)
	mapPath(t, db, wt, "b.go", "o1", "go", false)
	mapPath(t, db, wt, "a.go", "o2", "go", false)
	return db
}

func TestQueryOutlineOrdersAcrossTiers(t *testing.T) {
	db := seedOutlineStore(t)
	p := mustPlan(t, Query{})
	if !p.outline || p.ftsMatch != "" || p.probeEligible(RowCap) || len(p.scanStatements(1)) != 1 {
		t.Fatalf("empty pattern plan: outline=%v fts=%q probe=%v", p.outline, p.ftsMatch, p.probeEligible(RowCap))
	}
	res := mustSearch(t, db, "/w/a", Query{Limit: 100})
	assertStrings(t, "outline rows", rowKeys(res.Rows),
		"a.go:1:Echo:1", "a.go:2:Delta:2", "b.go:1:Alpha:1", "b.go:3:Bravo:2", "b.go:5:Charlie:1")
	if res.Confirmed != 3 || res.Candidates != 2 || res.Exact != 0 || res.NextOffset != 0 {
		t.Fatalf("outline counts %+v", res)
	}

	// Paging walks the same interleaved order with exact per-tier counts.
	page := mustSearch(t, db, "/w/a", Query{Offset: 1, Limit: 2})
	assertStrings(t, "outline page", rowKeys(page.Rows), "a.go:2:Delta:2", "b.go:1:Alpha:1")
	if page.Confirmed != 3 || page.Candidates != 2 || page.NextOffset != 3 {
		t.Fatalf("outline page counts %+v", page)
	}

	// Kinds and Include still filter an outline.
	fns := mustSearch(t, db, "/w/a", Query{Kinds: []string{kindFn}, Limit: 100,
		Include: func(p string) bool { return p == "b.go" }})
	assertStrings(t, "outline fn rows", rowKeys(fns.Rows), "b.go:1:Alpha:1", "b.go:3:Bravo:2")
	if fns.Confirmed != 1 || fns.Candidates != 1 {
		t.Fatalf("outline fn counts %+v", fns)
	}

	// A case-insensitive empty pattern is still an outline.
	if ci := mustSearch(t, db, "/w/a", Query{CaseInsensitive: true, Limit: 100}); len(ci.Rows) != 5 {
		t.Fatalf("case-insensitive outline rows %v", rowKeys(ci.Rows))
	}
	// A non-empty pattern keeps the tier-first order.
	tiered := mustSearch(t, db, "/w/a", Query{Pattern: "^[A-Z]", Limit: 100})
	assertStrings(t, "tier-first rows", rowKeys(tiered.Rows),
		"a.go:1:Echo:1", "b.go:1:Alpha:1", "b.go:5:Charlie:1", "a.go:2:Delta:2", "b.go:3:Bravo:2")
}

func TestQueryOutlinePlanStreamsPerFile(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	for _, q := range []Query{{}, {Scope: "dir"}, {Scope: "dir/a.go", ScopeFile: true}} {
		stmts := mustPlan(t, q).scanStatements(wt)
		if len(stmts) != 1 || strings.Contains(stmts[0].sql, "LIMIT") || strings.Contains(stmts[0].sql, "OFFSET") {
			t.Fatalf("%+v: outline is not one unbounded stream: %v", q, stmts)
		}
		plan := explainPlan(t, db, stmts[0])
		joined := strings.Join(plan, "\n")
		if !strings.Contains(plan[0], "SEARCH wf USING PRIMARY KEY (worktree_id=?") ||
			!strings.Contains(joined, "SEARCH s USING INDEX symbols_blob (blob_oid=? AND parser_version=?)") {
			t.Fatalf("%+v: outline plan is not worktree-scoped: %q", q, plan)
		}
		// Rows stream in path order; only each path's rows are sorted (a
		// block sort of the trailing order terms).
		if strings.Contains(joined, "USE TEMP B-TREE FOR ORDER BY") ||
			(strings.Contains(joined, "TEMP B-TREE") && !strings.Contains(joined, "LAST") && !strings.Contains(joined, "RIGHT PART")) {
			t.Fatalf("%+v: outline sorts the whole worktree: %q", q, plan)
		}
		switch {
		case q.ScopeFile:
			if !strings.Contains(plan[0], "path=?") {
				t.Fatalf("file scope is not a key lookup: %q", plan)
			}
		case q.Scope != "":
			if !strings.Contains(plan[0], "path>? AND path<?") {
				t.Fatalf("directory scope is not a key range: %q", plan)
			}
		}
	}
}

func TestQueryScopePredicate(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "Hot", "Hot", "func Hot()", 1, 1, tierConfirmed))
	paths := []string{"dir.go", "dir/a.go", "dir/sub/b.go", "dir-x/c.go", "dir2/d.go", "g/[a]*?.go", "g/ab.go", "g/xa.go"}
	for _, p := range paths {
		mapPath(t, db, wt, p, "o1", "go", false)
	}
	queries := map[string]Query{
		"probe":   {Pattern: "Hot"},
		"ordered": {Pattern: "hot", CaseInsensitive: true},
		"scan":    {Pattern: "^H"},
		"outline": {},
	}
	scopes := []struct {
		scope string
		file  bool
		want  []string
	}{
		{"", false, paths},
		{"", true, paths},
		{"dir", false, []string{"dir/a.go", "dir/sub/b.go"}},
		{"dir/sub", false, []string{"dir/sub/b.go"}},
		{"dir/a.go", true, []string{"dir/a.go"}},
		{"g/[a]*?.go", true, []string{"g/[a]*?.go"}},
		{"g/[a]*?.go", false, nil}, // a directory scope never matches a file of that name
		{"dir", true, nil},
	}
	for name, base := range queries {
		for _, sc := range scopes {
			q := base
			q.Scope, q.ScopeFile, q.Limit = sc.scope, sc.file, defaultQueryLimit
			pg := mustRunQuery(t, db, "/w/a", q, RowCap)
			if name == "probe" && (pg.probeQueries != 1 || pg.probeFallback != "") {
				t.Fatalf("%s %+v: probe did not serve: queries=%d fallback=%q", name, sc, pg.probeQueries, pg.probeFallback)
			}
			res := pg.result()
			got := map[string]bool{}
			for _, r := range res.Rows {
				got[r.Path] = true
			}
			if len(got) != len(sc.want) || res.Confirmed != len(sc.want) {
				t.Fatalf("%s %+v: rows %v confirmed %d, want %v", name, sc, rowKeys(res.Rows), res.Confirmed, sc.want)
			}
			for _, w := range sc.want {
				if !got[w] {
					t.Fatalf("%s %+v: missing %s in %v", name, sc, w, rowKeys(res.Rows))
				}
			}
		}
	}

	// Include stays the authority inside a scope.
	res := mustSearch(t, db, "/w/a", Query{Pattern: "Hot", Scope: "dir", Limit: 100,
		Include: func(p string) bool { return p != "dir/sub/b.go" }})
	assertStrings(t, "scoped include", rowKeys(res.Rows), "dir/a.go:1:Hot:1")
}

func TestQueryScopeRejectsNonLocalPaths(t *testing.T) {
	db := openTestStore(t)
	seedWorktree(t, db, "/w/a")
	for _, scope := range []string{".", "..", "../x", "/abs", "a//b", "a/", "./a", ".git", "a/.git/b"} {
		if _, err := compileQuery(Query{Pattern: "x", Scope: scope}); err == nil {
			t.Fatalf("compileQuery accepted scope %q", scope)
		}
		if _, err := search(context.Background(), db, currentRef(t, db, "/w/a"), Query{Scope: scope}); err == nil {
			t.Fatalf("search accepted scope %q", scope)
		}
		if _, err := compileText(Query{Pattern: "x", Scope: scope}); err == nil {
			t.Fatalf("compileText accepted scope %q", scope)
		}
	}
}

func TestManagerSearchOutlineScoped(t *testing.T) {
	h := newManagerHarness(t, managerConfig{}, "go")
	repo := newGitRepo(t, map[string]string{
		"in/a.go":  "package in\n\nfunc Zed() {}\n\nfunc Abe() {}\n",
		"in/b.go":  "package in\n\ntype Mid struct{}\n",
		"in2/c.go": "package in2\n\nfunc Out() {}\n",
	})
	res, err := h.m.Search(context.Background(), h.opts(repo), Query{Scope: "in", Limit: 100})
	if err != nil {
		t.Fatalf("outline search: %v", err)
	}
	assertStrings(t, "outline", rowNames(res), "in/a.go:Zed", "in/a.go:Abe", "in/b.go:Mid")
	if _, err := h.m.Search(context.Background(), h.opts(repo), Query{Scope: "../in"}); err == nil {
		t.Fatal("Search accepted a non-local scope")
	}
}
