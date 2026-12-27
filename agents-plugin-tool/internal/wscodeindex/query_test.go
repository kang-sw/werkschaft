package wscodeindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

// currentRef names root's current mapping state, as a snapshot that just
// committed or observed it would.
func currentRef(t *testing.T, db *sql.DB, root string) worktreeRef {
	t.Helper()
	ref := worktreeRef{root: root}
	var marker sql.NullString
	if err := db.QueryRow(`SELECT id, revision, head_oid FROM worktrees WHERE root = ?`, root).Scan(&ref.id, &ref.revision, &marker); err != nil {
		t.Fatalf("worktree %s: %v", root, err)
	}
	ref.marker = marker.String
	return ref
}

func mustSearch(t *testing.T, db *sql.DB, root string, q Query) Result {
	t.Helper()
	res, err := search(context.Background(), db, currentRef(t, db, root), q)
	if err != nil {
		t.Fatalf("search %+v: %v", q, err)
	}
	return res
}

func rowKeys(rows []Row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = fmt.Sprintf("%s:%d:%s:%d", r.Path, r.Start, r.QName, r.Tier)
	}
	return out
}

func explainPlan(t *testing.T, db *sql.DB, stmt queryStatement) []string {
	t.Helper()
	rows, err := db.Query(`EXPLAIN QUERY PLAN `+stmt.sql, stmt.args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func mustPlan(t *testing.T, q Query) *queryPlan {
	t.Helper()
	p, err := compileQuery(q)
	if err != nil {
		t.Fatalf("compileQuery %+v: %v", q, err)
	}
	return p
}

// explainOpcodes returns the VDBE opcodes stmt compiles to.
func explainOpcodes(t *testing.T, db *sql.DB, stmt queryStatement) map[string]bool {
	t.Helper()
	rows, err := db.Query(`EXPLAIN `+stmt.sql, stmt.args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for rows.Next() {
		vals := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range vals {
			dest[i] = &vals[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		if b, ok := vals[1].([]byte); ok {
			vals[1] = string(b)
		}
		out[fmt.Sprint(vals[1])] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestQueryFTSFirstPlan(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "CompactRange", "CompactRange", "func CompactRange()", 1, 3, tierConfirmed))
	mapPath(t, db, wt, "a.go", "o1", "go", false)
	p := mustPlan(t, Query{Pattern: "CompactRange", Kinds: []string{kindFn, kindMethod}})
	if p.ftsMatch == "" {
		t.Fatalf("literal query did not take the FTS path: %q", p.ftsMatch)
	}
	first := p.ftsStatement(wt, RowCap+1, nil)
	next := p.ftsStatement(wt, RowCap+1, &ftsKey{tier: tierConfirmed, exact: 0, prefix: 0, nameLen: 12, path: "a.go", start: 1, id: 1})
	for _, stmt := range []queryStatement{first, next} {
		if !strings.HasSuffix(stmt.sql, "\nLIMIT ?") || stmt.args[len(stmt.args)-1] != RowCap+1 || strings.Contains(stmt.sql, "OFFSET") {
			t.Fatalf("FTS statement is not bounded by the cap window: %s %v", stmt.sql, stmt.args)
		}
		plan := explainPlan(t, db, stmt)
		if len(plan) < 3 || !strings.Contains(plan[0], "symbols_fts") || !strings.Contains(plan[0], "VIRTUAL TABLE") {
			t.Fatalf("plan does not start from FTS5: %q", plan)
		}
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "SEARCH s USING INTEGER PRIMARY KEY") ||
			!strings.Contains(joined, "SEARCH wf USING COVERING INDEX worktree_files_blob") {
			t.Fatalf("plan joins without index lookups: %q", plan)
		}
		for _, d := range plan[1:] {
			if strings.HasPrefix(d, "SCAN ") {
				t.Fatalf("plan scans a joined table: %q", plan)
			}
		}
		// LIMIT turns the ORDER BY into a top-N ephemeral b-tree that keeps
		// at most the window; without it SQLite opens an unbounded sorter.
		ops := explainOpcodes(t, db, stmt)
		if ops["SorterOpen"] || !ops["OpenEphemeral"] || !ops["IdxLE"] || !ops["Delete"] {
			t.Fatalf("FTS sort is not a bounded top-N: %v", ops)
		}
		unbounded := queryStatement{sql: strings.TrimSuffix(stmt.sql, "\nLIMIT ?"), args: stmt.args[:len(stmt.args)-1]}
		if ops := explainOpcodes(t, db, unbounded); !ops["SorterOpen"] {
			t.Fatalf("control: unbounded FTS sort did not use the sorter: %v", ops)
		}
	}
}

func TestQueryScanPlanStreams(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	p := mustPlan(t, Query{Pattern: "^F.$"})
	stmts := p.scanStatements(wt)
	if p.ftsMatch != "" || len(stmts) != 2 {
		t.Fatalf("short pattern took the FTS path: %q", p.ftsMatch)
	}
	for _, stmt := range stmts {
		plan := explainPlan(t, db, stmt)
		joined := strings.Join(plan, "\n")
		if !strings.Contains(plan[0], "SEARCH wf USING PRIMARY KEY (worktree_id=?)") ||
			!strings.Contains(joined, "SEARCH s USING INDEX symbols_blob (blob_oid=? AND parser_version=? AND tier=?)") {
			t.Fatalf("scan plan is not worktree-scoped: %q", plan)
		}
		if strings.Contains(joined, "TEMP B-TREE") || strings.Contains(stmt.sql, "LIMIT") || strings.Contains(stmt.sql, "OFFSET") {
			t.Fatalf("scan plan sorts or bounds instead of streaming: %q", plan)
		}
		if ops := explainOpcodes(t, db, stmt); ops["SorterOpen"] || ops["OpenEphemeral"] {
			t.Fatalf("scan statement sorts: %v", ops)
		}
	}
}

func mustRunQuery(t *testing.T, db *sql.DB, root string, q Query, rowCap int) *pager {
	t.Helper()
	pg, err := runQuery(context.Background(), db, currentRef(t, db, root), q, rowCap)
	if err != nil {
		t.Fatalf("runQuery %+v: %v", q, err)
	}
	return pg
}

func TestQueryFTSWindowBoundsSQLRows(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "Hot", "Hot", "func Hot()", 1, 1, tierConfirmed))
	for i := 0; i < 24; i++ {
		mapPath(t, db, wt, fmt.Sprintf("p/%02d.go", i), "o1", "go", false)
	}
	cases := []struct {
		cap, fetched, confirmed int
		capped                  bool
	}{
		{5, 6, 5, true},     // cap+1 rows prove the cap
		{23, 24, 23, true},  // the last row is the cap+1st
		{24, 24, 24, false}, // a short window ends the rowset
		{100, 24, 24, false},
	}
	for _, tc := range cases {
		pg := mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Limit: 2}, tc.cap)
		res := pg.result()
		if pg.fetched != tc.fetched || pg.queries != 1 || pg.capped != tc.capped ||
			res.Confirmed != tc.confirmed || res.Exact != tc.confirmed || (len(res.Notes) == 1) != tc.capped {
			t.Errorf("cap %d: fetched %d queries %d capped %v counts %+v", tc.cap, pg.fetched, pg.queries, pg.capped, res)
		}
	}
}

func TestQueryFTSExcludedPrefixKeyset(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "Hot", "Hot", "func Hot()", 1, 1, tierConfirmed))
	// One FTS hit at 30 paths in path order: 20 excluded rows, then 10 kept.
	var kept []string
	for i := 0; i < 20; i++ {
		mapPath(t, db, wt, fmt.Sprintf("a/%02d.go", i), "o1", "go", false)
	}
	for i := 0; i < 10; i++ {
		path := fmt.Sprintf("z/%02d.go", i)
		mapPath(t, db, wt, path, "o1", "go", false)
		kept = append(kept, path+":1:Hot:1")
	}
	include := func(p string) bool { return strings.HasPrefix(p, "z/") }
	cases := []struct {
		cap, fetched, queries, confirmed int
		capped                           bool
	}{
		// window 6: a00-05, a06-11, a12-17, a18-19+z00-03, then z04 z05 caps.
		{5, 26, 5, 5, true},
		// window 10: a00-09, a10-19, then z00-08 scoped and z09 caps.
		{9, 30, 3, 9, true},
		// window 11: a00-10, a11-19+z00-01, then 8 rows end the rowset.
		{10, 30, 3, 10, false},
		// window 15: two full windows, then an empty one ends the rowset.
		{14, 30, 3, 10, false},
		// window 31 holds everything.
		{30, 30, 1, 10, false},
	}
	for _, tc := range cases {
		var prev []string
		for run := 0; run < 2; run++ {
			pg := mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Include: include, Limit: 100}, tc.cap)
			res := pg.result()
			got := rowKeys(res.Rows)
			if pg.fetched != tc.fetched || pg.queries != tc.queries || pg.capped != tc.capped ||
				res.Confirmed != tc.confirmed || res.Exact != tc.confirmed || (len(res.Notes) == 1) != tc.capped ||
				!reflect.DeepEqual(got, kept[:tc.confirmed]) {
				t.Fatalf("cap %d: fetched %d queries %d capped %v rows %v counts %+v", tc.cap, pg.fetched, pg.queries, pg.capped, got, res)
			}
			if run == 1 && !reflect.DeepEqual(got, prev) {
				t.Fatalf("cap %d: rows differ between runs: %v vs %v", tc.cap, got, prev)
			}
			prev = got
		}
	}
}

// simulateWindows replays run's windowing over the full FTS order: it returns
// the rows and statements a cap of rowCap reads with include applied.
func simulateWindows(full []Row, include func(string) bool, rowCap int) (fetched, queries int, kept []Row) {
	window, pos, scoped := rowCap+1, 0, 0
	for {
		queries++
		end := min(pos+window, len(full))
		for _, r := range full[pos:end] {
			fetched++
			if !include(r.Path) {
				continue
			}
			if scoped++; scoped > rowCap {
				return
			}
			kept = append(kept, r)
		}
		if end-pos < window {
			return
		}
		pos = end
	}
}

func TestQueryFTSKeysetMatchesSingleWindow(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	// Exact, prefix, and other names per tier and a duplicate name, so windows
	// break across tier, exact, prefix, name length, path, and start_line ties.
	seedBlob(t, db, "m", "go",
		sym(kindFn, "Hot", "Hot", "", 1, 1, tierConfirmed),
		sym(kindFn, "Hot", "Hot", "", 5, 5, tierConfirmed),
		sym(kindFn, "HotPathCache", "HotPathCache", "", 9, 9, tierConfirmed),
		sym(kindFn, "hotHot", "hotHot", "", 12, 12, tierCandidate),
		sym(kindFn, "HotelLobbyHandler", "HotelLobbyHandler", "", 15, 15, tierCandidate))
	for i := 0; i < 10; i++ {
		mapPath(t, db, wt, fmt.Sprintf("a/%02d.go", i), "m", "go", false)
	}
	for i := 0; i < 3; i++ {
		mapPath(t, db, wt, fmt.Sprintf("m/%d.go", i), "m", "go", false)
	}
	q := Query{Pattern: "Hot", Limit: 1000}
	full := mustRunQuery(t, db, "/w/a", q, 1_000_000)
	if full.fetched != 65 || full.queries != 1 || len(full.res.Rows) != 65 {
		t.Fatalf("single window: fetched %d queries %d rows %d", full.fetched, full.queries, len(full.res.Rows))
	}
	include := func(p string) bool { return !strings.HasPrefix(p, "a/") }
	q.Include = include
	for _, rowCap := range []int{1, 2, 4, 7, 14, 15, 16, 64} {
		fetched, queries, kept := simulateWindows(full.res.Rows, include, rowCap)
		pg := mustRunQuery(t, db, "/w/a", q, rowCap)
		res := pg.result()
		if pg.fetched != fetched || pg.queries != queries || !reflect.DeepEqual(rowKeys(res.Rows), rowKeys(kept)) ||
			res.Confirmed+res.Candidates != len(kept) || (len(res.Notes) == 1) != (rowCap < 15) {
			t.Fatalf("cap %d: fetched %d/%d queries %d/%d rows %v want %v notes %v",
				rowCap, pg.fetched, fetched, pg.queries, queries, rowKeys(res.Rows), rowKeys(kept), res.Notes)
		}
		if rowCap < 15 && queries < 2 {
			t.Fatalf("cap %d did not exercise a keyset continuation", rowCap)
		}
	}
	// Paging under a continued window is stable and exact.
	all := mustRunQuery(t, db, "/w/a", q, 15).result()
	if len(all.Rows) != 15 || len(all.Notes) != 0 || all.Confirmed != 9 || all.Candidates != 6 {
		t.Fatalf("kept rows: %v %+v", rowKeys(all.Rows), all)
	}
	var paged []string
	for offset := 0; ; {
		pq := q
		pq.Offset, pq.Limit = offset, 4
		res := mustRunQuery(t, db, "/w/a", pq, 15).result()
		if res.Confirmed != all.Confirmed || res.Candidates != all.Candidates || len(res.Notes) != 0 {
			t.Fatalf("page at %d: counts %+v differ from %+v", offset, res, all)
		}
		paged = append(paged, rowKeys(res.Rows)...)
		if res.NextOffset == 0 {
			break
		}
		offset = res.NextOffset
	}
	if !reflect.DeepEqual(paged, rowKeys(all.Rows)) {
		t.Fatalf("paged rows %v, want %v", paged, rowKeys(all.Rows))
	}
}

func TestQueryWorktreeScopingAndDirtyOverlay(t *testing.T) {
	db := openTestStore(t)
	a, b := seedWorktree(t, db, "/w/a"), seedWorktree(t, db, "/w/b")
	seedBlob(t, db, "clean", "go", sym(kindFn, "Handler", "Handler", "func Handler()", 1, 2, tierConfirmed))
	seedBlob(t, db, "dirtyB", "go",
		sym(kindFn, "Handler", "Handler", "func Handler()", 1, 2, tierConfirmed),
		sym(kindFn, "HandlerExtra", "HandlerExtra", "func HandlerExtra()", 4, 5, tierConfirmed))
	seedBlob(t, db, "oldRev", "go", sym(kindFn, "HandlerOld", "HandlerOld", "func HandlerOld()", 1, 2, tierConfirmed))
	mapPath(t, db, a, "x.go", "clean", "go", false)
	mapPath(t, db, b, "x.go", "dirtyB", "go", true)
	// A stale parser version mapped in A stays invisible.
	stale := "gotreesitter@v0.0.1+extractor-v0+go"
	seedRawBlob(t, db, "staleBlob", stale, sym(kindFn, "HandlerStale", "HandlerStale", "", 1, 1, tierConfirmed))
	if _, err := db.Exec(`INSERT INTO worktree_files VALUES (?, 'y.go', 'staleBlob', ?, 0)`, a, stale); err != nil {
		t.Fatal(err)
	}
	for pattern, exact := range map[string]int{"Handler": 1, "H.n.l.r": 0} { // FTS path, scan path
		if (mustPlan(t, Query{Pattern: pattern}).ftsMatch == "") != (exact == 0) {
			t.Fatalf("%q took the wrong query path", pattern)
		}
		res := mustSearch(t, db, "/w/a", Query{Pattern: pattern})
		if got := rowKeys(res.Rows); !reflect.DeepEqual(got, []string{"x.go:1:Handler:1"}) || res.Confirmed != 1 || res.Exact != exact {
			t.Fatalf("%q in A: rows %v counts %+v", pattern, got, res)
		}
		res = mustSearch(t, db, "/w/b", Query{Pattern: pattern})
		if got := rowKeys(res.Rows); !reflect.DeepEqual(got, []string{"x.go:1:Handler:1", "x.go:4:HandlerExtra:1"}) || res.Confirmed != 2 {
			t.Fatalf("%q in B: rows %v", pattern, got)
		}
	}
	// An unregistered root has no mapping state to answer from.
	if res, err := search(context.Background(), db, worktreeRef{root: "/w/missing"}, Query{Pattern: "Handler"}); !errors.Is(err, errWorktreeChanged) || len(res.Rows) != 0 || res.Confirmed != 0 {
		t.Fatalf("unregistered worktree returned %+v, %v", res, err)
	}
}

func TestQueryOneBlobAtDuplicatePathsAndLanguages(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "same", "typescript", sym(kindType, "Widget", "Widget", "interface Widget", 1, 4, tierConfirmed))
	seedBlob(t, db, "same", "javascript", sym(kindVar, "WidgetJS", "WidgetJS", "var WidgetJS", 1, 1, tierConfirmed))
	mapPath(t, db, wt, "a.ts", "same", "typescript", false)
	mapPath(t, db, wt, "b.ts", "same", "typescript", false)
	mapPath(t, db, wt, "c.js", "same", "javascript", false)
	for _, pattern := range []string{"Widget", "W"} {
		res := mustSearch(t, db, "/w/a", Query{Pattern: pattern})
		want := []string{"a.ts:1:Widget:1", "b.ts:1:Widget:1", "c.js:1:WidgetJS:1"}
		if pattern == "Widget" {
			// FTS order: tier, exact, prefix, name length, path; all three share tier 1.
			got := rowKeys(res.Rows)
			if len(got) != 3 || res.Confirmed != 3 || res.Exact != 2 {
				t.Fatalf("%q: rows %v counts %+v", pattern, got, res)
			}
			continue
		}
		if got := rowKeys(res.Rows); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: rows %v, want %v", pattern, got, want)
		}
	}
	res := mustSearch(t, db, "/w/a", Query{Pattern: "Widget", Kinds: []string{kindVar}})
	if got := rowKeys(res.Rows); !reflect.DeepEqual(got, []string{"c.js:1:WidgetJS:1"}) {
		t.Fatalf("javascript-only kind leaked typescript rows: %v", got)
	}
}

func TestQueryKindsMatchInAndExact(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go",
		sym(kindType, "Server", "Server", "type Server struct", 1, 5, tierConfirmed),
		Symbol{Kind: kindMethod, Name: "Close", QName: "Server::Close", Sig: "func (s *Server) Close() error",
			Start: 7, End: 9, Tier: tierConfirmed, Meta: map[string]any{"decl": true}},
		sym(kindFn, "CloseAll", "CloseAll", "func CloseAll(servers []*Server)", 11, 13, tierConfirmed),
		sym(kindFn, "close", "close", "func close(fd int)", 15, 16, tierCandidate),
	)
	mapPath(t, db, wt, "s.go", "o1", "go", false)
	cases := []struct {
		name                  string
		q                     Query
		want                  []string
		confirmed, exact, can int
	}{
		{"name default", Query{Pattern: "Close"}, []string{"s.go:7:Server::Close:1", "s.go:11:CloseAll:1"}, 2, 1, 0},
		{"case-insensitive", Query{Pattern: "close", CaseInsensitive: true}, []string{"s.go:7:Server::Close:1", "s.go:11:CloseAll:1", "s.go:15:close:2"}, 2, 1, 1},
		{"literal", Query{Pattern: "Server::Close", Literal: true}, []string{"s.go:7:Server::Close:1"}, 1, 0, 0},
		{"kind method", Query{Pattern: "Close", Kinds: []string{kindMethod}}, []string{"s.go:7:Server::Close:1"}, 1, 1, 0},
		{"kind def umbrella", Query{Pattern: "Close", Kinds: []string{kindFn, queryKindDef}}, []string{"s.go:7:Server::Close:1", "s.go:11:CloseAll:1"}, 2, 1, 0},
		{"signature", Query{Pattern: `\*Server`, MatchIn: matchInSignature}, []string{"s.go:7:Server::Close:1", "s.go:11:CloseAll:1"}, 2, 0, 0},
		{"name ignores signature", Query{Pattern: "servers"}, nil, 0, 0, 0},
		{"two required literals", Query{Pattern: `Clo\w+All`}, []string{"s.go:11:CloseAll:1"}, 1, 0, 0},
		{"all", Query{Pattern: "Server", MatchIn: matchInAll}, []string{"s.go:1:Server:1", "s.go:7:Server::Close:1", "s.go:11:CloseAll:1"}, 3, 1, 0},
	}
	for _, tc := range cases {
		res := mustSearch(t, db, "/w/a", tc.q)
		got := rowKeys(res.Rows)
		if len(got) == 0 {
			got = nil
		}
		// The FTS and scan paths order differently within a tier; compare as sets per tier.
		if !sameSet(got, tc.want) || res.Confirmed != tc.confirmed || res.Exact != tc.exact || res.Candidates != tc.can {
			t.Errorf("%s: rows %v counts c=%d e=%d p=%d; want %v c=%d e=%d p=%d",
				tc.name, got, res.Confirmed, res.Exact, res.Candidates, tc.want, tc.confirmed, tc.exact, tc.can)
		}
		for i := 1; i < len(res.Rows); i++ {
			if res.Rows[i-1].Tier > res.Rows[i].Tier {
				t.Errorf("%s: candidate before confirmed: %v", tc.name, got)
			}
		}
	}
	res := mustSearch(t, db, "/w/a", Query{Pattern: "Server::Close", Literal: true})
	if len(res.Rows) != 1 || !reflect.DeepEqual(res.Rows[0].Meta, map[string]any{"decl": true}) {
		t.Fatalf("meta did not round-trip: %+v", res.Rows)
	}
	res = mustSearch(t, db, "/w/a", Query{Pattern: "CloseAll"})
	if len(res.Rows) != 1 || res.Rows[0].Meta != nil {
		t.Fatalf("absent meta decoded: %+v", res.Rows)
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		seen[s]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

func TestQueryRequiredLiteralsAreTrigramSafe(t *testing.T) {
	cases := []struct {
		q    Query
		want string
	}{
		{Query{Pattern: "CompactRange"}, `{name qname} : ("CompactRange")`},
		{Query{Pattern: `Foo\w+Bar`}, `{name qname} : ("Foo" AND "Bar")`},
		{Query{Pattern: `(Foo|Bar)Baz`}, `{name qname} : ("FooBaz" OR "BarBaz")`},
		{Query{Pattern: `(?:Handle)+r`}, `{name qname} : ("Handle")`},
		{Query{Pattern: `abc?`}, ``},
		{Query{Pattern: `a"bc`, MatchIn: matchInSignature}, `sig : ("a""bc")`},
		{Query{Pattern: "kelvin", CaseInsensitive: true, MatchIn: matchInAll}, `("ELVIN")`}, // RE2 stores folded literals as the orbit minimum
		{Query{Pattern: "class", CaseInsensitive: true}, `{name qname} : ("CLA")`},
		{Query{Pattern: "sks", CaseInsensitive: true}, ``},
		{Query{Pattern: "Straße", CaseInsensitive: true}, `{name qname} : ("TRA")`},
		{Query{Pattern: "Straße"}, `{name qname} : ("Straße")`},
		{Query{Pattern: "名前空間", CaseInsensitive: true}, `{name qname} : ("名前空間")`},
		{Query{Pattern: "a.b", Literal: true}, `{name qname} : ("a.b")`},
		{Query{Pattern: "ab"}, ``},
		{Query{Pattern: ""}, ``},
	}
	for _, tc := range cases {
		if got := mustPlan(t, tc.q).ftsMatch; got != tc.want {
			t.Errorf("%+v: fts %q, want %q", tc.q, got, tc.want)
		}
	}
}

func TestQueryUnicodeFoldNoFalseNegatives(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "u", "go",
		sym(kindFn, "Kelvin", "Kelvin", "func Kelvin()", 1, 1, tierConfirmed),
		sym(kindType, "claſſ", "claſſ", "type claſſ", 2, 2, tierConfirmed),
		sym(kindType, "SKſ", "SKſ", "type SKſ", 3, 3, tierConfirmed),
		sym(kindType, "STRASSE", "STRASSE", "type STRASSE", 4, 4, tierConfirmed),
		sym(kindType, "Ärger", "Ärger", "type Ärger", 5, 5, tierConfirmed),
	)
	mapPath(t, db, wt, "u.go", "u", "go", false)
	cases := []struct {
		q    Query
		want string
	}{
		{Query{Pattern: "kelvin", CaseInsensitive: true}, "u.go:1:Kelvin:1"},
		{Query{Pattern: "CLASS", CaseInsensitive: true}, "u.go:2:claſſ:1"},
		{Query{Pattern: "sks", CaseInsensitive: true}, "u.go:3:SKſ:1"},
		{Query{Pattern: "Ärger"}, "u.go:5:Ärger:1"},
		{Query{Pattern: "ärger", CaseInsensitive: true}, "u.go:5:Ärger:1"},
	}
	for _, tc := range cases {
		res := mustSearch(t, db, "/w/a", tc.q)
		if got := rowKeys(res.Rows); !reflect.DeepEqual(got, []string{tc.want}) || res.Exact != 1 {
			t.Errorf("%+v: rows %v exact %d, want [%s] exact 1", tc.q, got, res.Exact, tc.want)
		}
	}
	// RE2 simple folding does not equate ß with SS; the index must not add it.
	if res := mustSearch(t, db, "/w/a", Query{Pattern: "straße", CaseInsensitive: true}); len(res.Rows) != 0 {
		t.Errorf("ß matched SS: %v", rowKeys(res.Rows))
	}
}

func TestQueryPaginationExactAcrossPostFilter(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	var syms []Symbol
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("Handle%d", i)
		if i%3 == 1 {
			name = fmt.Sprintf("HandleX%d", i) // trigram candidate RE2 rejects
		}
		tier := tierConfirmed
		if i >= 9 {
			tier = tierCandidate
		}
		syms = append(syms, sym(kindFn, name, name, "func "+name+"()", 1+2*i, 2+2*i, tier))
	}
	seedBlob(t, db, "o1", "go", syms...)
	mapPath(t, db, wt, "h1.go", "o1", "go", false)
	mapPath(t, db, wt, "h2.go", "o1", "go", false)
	for _, pattern := range []string{`Handle\d`, `H.n.l.\d`} { // FTS path, then scan path
		full := mustSearch(t, db, "/w/a", Query{Pattern: pattern, Limit: 100})
		if len(full.Rows) != 16 || full.Confirmed != 12 || full.Candidates != 4 || full.NextOffset != 0 {
			t.Fatalf("%q full: %d rows %+v", pattern, len(full.Rows), full)
		}
		var paged []string
		offset, pages := 0, 0
		for {
			res := mustSearch(t, db, "/w/a", Query{Pattern: pattern, Offset: offset, Limit: 5})
			if res.Confirmed != full.Confirmed || res.Candidates != full.Candidates || len(res.Notes) != 0 {
				t.Fatalf("%q page at %d: counts %+v differ from %+v", pattern, offset, res, full)
			}
			paged = append(paged, rowKeys(res.Rows)...)
			pages++
			if res.NextOffset == 0 {
				break
			}
			if res.NextOffset != offset+5 {
				t.Fatalf("%q next_offset %d after %d", pattern, res.NextOffset, offset)
			}
			offset = res.NextOffset
		}
		if pages != 4 || !reflect.DeepEqual(paged, rowKeys(full.Rows)) {
			t.Fatalf("%q pages %d rows %v, want %v", pattern, pages, paged, rowKeys(full.Rows))
		}
	}
}

func TestQueryRowCapAfterInclude(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go",
		sym(kindFn, "Match1", "Match1", "", 1, 1, tierConfirmed),
		sym(kindFn, "Match2", "Match2", "", 2, 2, tierConfirmed),
		sym(kindFn, "Matchless", "Matchless", "", 3, 3, tierCandidate))
	for i := 0; i < 4; i++ {
		mapPath(t, db, wt, fmt.Sprintf("keep/%d.go", i), "o1", "go", false)
		mapPath(t, db, wt, fmt.Sprintf("skip/%d.go", i), "o1", "go", false)
	}
	include := func(p string) bool { return strings.HasPrefix(p, "keep/") }
	for _, pattern := range []string{`Match\d`, `M.t.h\d`} { // FTS path, then scan path
		// 12 kept rows of 24 scoped: a cap of 12 is not reached.
		res, err := searchCapped(ctx, db, currentRef(t, db, "/w/a"), Query{Pattern: pattern, Include: include, Limit: 3}, 12)
		if err != nil {
			t.Fatal(err)
		}
		if res.Confirmed != 8 || len(res.Notes) != 0 || res.NextOffset != 3 {
			t.Fatalf("%q uncapped: %+v", pattern, res)
		}
		for _, r := range res.Rows {
			if !include(r.Path) {
				t.Fatalf("%q returned excluded %s", pattern, r.Path)
			}
		}
		// A cap of 5 stops after five kept rows, deterministically.
		var prev []string
		for run := 0; run < 2; run++ {
			res, err = searchCapped(ctx, db, currentRef(t, db, "/w/a"), Query{Pattern: pattern, Include: include, Limit: 10}, 5)
			if err != nil {
				t.Fatal(err)
			}
			got := rowKeys(res.Rows)
			if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "lower bounds") || res.Confirmed+res.Candidates != len(got) {
				t.Fatalf("%q capped: %+v", pattern, res)
			}
			if run == 1 && !reflect.DeepEqual(got, prev) {
				t.Fatalf("%q capped rows differ between runs: %v vs %v", pattern, got, prev)
			}
			prev = got
		}
	}
}

func TestQueryRowCapConstant(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "Hot", "Hot", "func Hot()", 1, 1, tierConfirmed))
	// One indexed symbol at RowCap+1 paths: cap+1 scoped rows for one FTS hit.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(mapFileSQL)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= RowCap; i++ {
		if _, err := stmt.Exec(wt, fmt.Sprintf("p/%06d.go", i), "o1", parserVersion("go"), 0); err != nil {
			t.Fatal(err)
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	pg := mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Limit: 2}, RowCap)
	res := pg.result()
	if len(res.Notes) != 1 || res.Confirmed != RowCap || res.Exact != RowCap || res.NextOffset != 2 ||
		pg.fetched != RowCap+1 || pg.queries != 1 {
		t.Fatalf("cap+1 rows: confirmed %d exact %d next %d notes %v fetched %d queries %d",
			res.Confirmed, res.Exact, res.NextOffset, res.Notes, pg.fetched, pg.queries)
	}
	// Excluding one path leaves exactly RowCap scoped rows: no cap. The full
	// window cannot prove that, so one keyset continuation reads nothing.
	pg = mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Limit: 2, Include: func(p string) bool { return p != "p/000000.go" }}, RowCap)
	res = pg.result()
	if len(res.Notes) != 0 || res.Confirmed != RowCap || pg.fetched != RowCap+1 || pg.queries != 2 {
		t.Fatalf("cap rows after include: confirmed %d notes %v fetched %d queries %d", res.Confirmed, res.Notes, pg.fetched, pg.queries)
	}
}

func TestQueryArgumentErrors(t *testing.T) {
	db := openTestStore(t)
	seedWorktree(t, db, "/w/a")
	for _, q := range []Query{
		{Pattern: "x", Kinds: []string{"call"}},
		{Pattern: "x", MatchIn: "body"},
		{Pattern: "x", Offset: -1},
		{Pattern: "("},
	} {
		if _, err := search(context.Background(), db, currentRef(t, db, "/w/a"), q); err == nil {
			t.Errorf("%+v accepted", q)
		}
	}
	p := mustPlan(t, Query{Pattern: "x"})
	if p.limit != defaultQueryLimit || p.matchIn != matchInName || p.kinds != nil {
		t.Fatalf("defaults: %+v", p)
	}
}

// The FTS order tests pin the deterministic result order: tier, then (only
// for an exact literal) the exact-leaf and prefix keys, then the name's rune
// length, path, start line, and symbol id. The order must hold under every
// fold mode, for multi-literal and regex plans, and across keyset windows.

// hotOrderSymbols covers every order key on one path: tiers, exact leaves
// through name and qname, prefixes through name and qname, equal lengths,
// equal start lines broken by id, and a case variant.
func hotOrderSymbols() []Symbol {
	return []Symbol{
		sym(kindFn, "ColdHotWarm", "ColdHotWarm", "func ColdHotWarm()", 1, 1, tierConfirmed),
		sym(kindFn, "HotPath", "HotPath", "func HotPath()", 2, 2, tierConfirmed),
		sym(kindFn, "Hot", "Hot", "func Hot()", 3, 3, tierCandidate),
		sym(kindFn, "xHot", "xHot", "func xHot()", 4, 4, tierConfirmed),
		sym(kindType, "Hotel", "Hotel", "type Hotel struct", 5, 5, tierConfirmed),
		sym(kindMethod, "Run", "Hotel::Run", "func (h Hotel) Run()", 6, 6, tierConfirmed),
		sym(kindFn, "Hot", "Hot", "func Hot()", 7, 7, tierConfirmed),
		sym(kindMethod, "Run", "srv.Hot", "func (s srv) Run()", 8, 8, tierConfirmed),
		sym(kindFn, "HotB", "HotB", "func HotB()", 9, 9, tierConfirmed),
		sym(kindFn, "HotA", "HotA", "func HotA()", 9, 9, tierConfirmed), // id after HotB
		sym(kindFn, "HOT", "HOT", "func HOT()", 10, 10, tierConfirmed),
		sym(kindFn, "HotOtherPath", "HotOtherPath", "func HotOtherPath()", 11, 11, tierConfirmed),
		sym(kindFn, "HotPath", "HotPath", "func HotPath()", 12, 12, tierCandidate),
	}
}

func TestQueryFTSOrderExplicit(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", hotOrderSymbols()...)
	seedBlob(t, db, "ok", "go",
		sym(kindFn, "Kelvin", "Kelvin", "", 1, 1, tierConfirmed),
		sym(kindFn, "Kelvinator", "Kelvinator", "", 2, 2, tierConfirmed),
		sym(kindFn, "Kelvin", "Kelvin", "", 3, 3, tierConfirmed), // KELVIN SIGN
		sym(kindFn, "kelvin", "kelvin", "", 4, 4, tierConfirmed))
	seedBlob(t, db, "om", "go",
		sym(kindFn, "a*b", "a*b", "", 1, 1, tierConfirmed),
		sym(kindFn, "a*bc", "a*bc", "", 2, 2, tierConfirmed),
		sym(kindFn, "za*b", "za*b", "", 3, 3, tierConfirmed),
		sym(kindFn, "a*bb", "a*bb", "", 4, 4, tierConfirmed))
	mapPath(t, db, wt, "a.go", "o1", "go", false)
	mapPath(t, db, wt, "k.go", "ok", "go", false)
	mapPath(t, db, wt, "m.go", "om", "go", false)
	cases := []struct {
		name                      string
		q                         Query
		exactPlan                 bool
		want                      []string
		confirmed, exact, candids int
	}{
		{"exact literal", Query{Pattern: "Hot"}, true, []string{
			"a.go:7:Hot:1", "a.go:8:srv.Hot:1", // exact: prefix first
			"a.go:6:Hotel::Run:1", "a.go:9:HotB:1", "a.go:9:HotA:1", "a.go:5:Hotel:1", "a.go:2:HotPath:1", "a.go:11:HotOtherPath:1", // prefix by length
			"a.go:4:xHot:1", "a.go:1:ColdHotWarm:1", // neither
			"a.go:3:Hot:2", "a.go:12:HotPath:2", // tier first
		}, 10, 2, 2},
		{"folded literal", Query{Pattern: "hot", CaseInsensitive: true}, true, []string{
			"a.go:7:Hot:1", "a.go:10:HOT:1", "a.go:8:srv.Hot:1",
			"a.go:6:Hotel::Run:1", "a.go:9:HotB:1", "a.go:9:HotA:1", "a.go:5:Hotel:1", "a.go:2:HotPath:1", "a.go:11:HotOtherPath:1",
			"a.go:4:xHot:1", "a.go:1:ColdHotWarm:1",
			"a.go:3:Hot:2", "a.go:12:HotPath:2",
		}, 11, 3, 2},
		{"regex has no exact keys", Query{Pattern: `Hot\w*`}, false, []string{
			"a.go:6:Hotel::Run:1", "a.go:7:Hot:1", "a.go:8:srv.Hot:1", // length 3 by start
			"a.go:4:xHot:1", "a.go:9:HotB:1", "a.go:9:HotA:1",
			"a.go:5:Hotel:1", "a.go:2:HotPath:1", "a.go:1:ColdHotWarm:1", "a.go:11:HotOtherPath:1",
			"a.go:3:Hot:2", "a.go:12:HotPath:2",
		}, 10, 0, 2},
		{"multi literal", Query{Pattern: `Hot\w*Path`}, false, []string{
			"a.go:2:HotPath:1", "a.go:11:HotOtherPath:1", "a.go:12:HotPath:2",
		}, 2, 0, 1},
		{"kinds", Query{Pattern: "Hot", Kinds: []string{kindMethod}}, true, []string{
			"a.go:8:srv.Hot:1", "a.go:6:Hotel::Run:1",
		}, 2, 1, 0},
		{"fold orbit", Query{Pattern: "kelvin", CaseInsensitive: true}, true, []string{
			"k.go:1:Kelvin:1", "k.go:3:Kelvin:1", "k.go:4:kelvin:1", "k.go:2:Kelvinator:1",
		}, 4, 3, 0},
		{"case sensitive", Query{Pattern: "Kelvin"}, true, []string{
			"k.go:1:Kelvin:1", "k.go:2:Kelvinator:1",
		}, 2, 1, 0},
		{"glob metacharacters are literal", Query{Pattern: "a*b", Literal: true}, true, []string{
			"m.go:1:a*b:1", "m.go:2:a*bc:1", "m.go:4:a*bb:1", "m.go:3:za*b:1",
		}, 4, 1, 0},
	}
	for _, tc := range cases {
		p := mustPlan(t, tc.q)
		if p.ftsMatch == "" || (p.exact != "") != tc.exactPlan {
			t.Fatalf("%s: fts %q exact %q, want FTS with exact plan %v", tc.name, p.ftsMatch, p.exact, tc.exactPlan)
		}
		q := tc.q
		q.Limit = 100
		var prev []string
		for run := 0; run < 2; run++ {
			res := mustSearch(t, db, "/w/a", q)
			got := rowKeys(res.Rows)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("%s: order\n got %q\nwant %q", tc.name, got, tc.want)
			}
			if res.Confirmed != tc.confirmed || res.Exact != tc.exact || res.Candidates != tc.candids || res.NextOffset != 0 {
				t.Fatalf("%s: counts %+v, want confirmed %d exact %d candidates %d", tc.name, res, tc.confirmed, tc.exact, tc.candids)
			}
			if run == 1 && !reflect.DeepEqual(got, prev) {
				t.Fatalf("%s: order differs between runs", tc.name)
			}
			prev = got
		}
		// Every cap window resumes the same order: the kept rows are always a
		// prefix of it.
		for rowCap := 1; rowCap <= len(tc.want)+1; rowCap++ {
			pg := mustRunQuery(t, db, "/w/a", q, rowCap)
			got := rowKeys(pg.result().Rows)
			if len(got) > len(tc.want) || !reflect.DeepEqual(got, tc.want[:len(got)]) {
				t.Fatalf("%s cap %d: rows %q are not a prefix of %q", tc.name, rowCap, got, tc.want)
			}
		}
	}
}

// ftsSQLRow is one row an FTS statement returns, with its order keys.
type ftsSQLRow struct {
	row                    Row
	exact, prefix, nameLen int
	id                     int64
}

// ftsRowset runs p's FTS statement over the whole rowset in one window.
func ftsRowset(t *testing.T, db *sql.DB, wt int64, p *queryPlan) []ftsSQLRow {
	t.Helper()
	stmt := p.ftsStatement(wt, 1<<20, nil)
	rows, err := db.Query(stmt.sql, stmt.args...)
	if err != nil {
		t.Fatalf("fts rowset: %v", err)
	}
	defer rows.Close()
	var out []ftsSQLRow
	for rows.Next() {
		var r ftsSQLRow
		var meta sql.NullString
		if err := rows.Scan(&r.row.Tier, &r.row.Kind, &r.row.Name, &r.row.QName, &r.row.Sig, &r.row.Start, &r.row.End,
			&meta, &r.row.Path, &r.exact, &r.prefix, &r.nameLen, &r.id); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// foldPrefix reports whether s starts with lit rune by rune, under simple
// folding when fold is set.
func foldPrefix(s, lit string, fold bool) bool {
	i := 0
	for range utf8.RuneCountInString(lit) {
		if i >= len(s) {
			return false
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	if fold {
		return strings.EqualFold(s[:i], lit)
	}
	return s[:i] == lit
}

// referenceKeys computes the exact and prefix keys in Go from exactLeaf and
// rune-wise prefixes, the contract the GLOB expressions must reproduce.
func referenceKeys(p *queryPlan, name, qname string) (exact, prefix int) {
	if p.exact == "" {
		return 1, 1
	}
	exact, prefix = 1, 1
	if p.exactLeaf(name) || p.exactLeaf(qname) {
		exact = 0
	}
	if foldPrefix(name, p.exact, p.exactFold) || foldPrefix(qname, p.exact, p.exactFold) {
		prefix = 0
	}
	return exact, prefix
}

func ftsKeyLess(a, b ftsSQLRow) bool {
	ka := []int{a.row.Tier, a.exact, a.prefix, a.nameLen}
	kb := []int{b.row.Tier, b.exact, b.prefix, b.nameLen}
	for i := range ka {
		if ka[i] != kb[i] {
			return ka[i] < kb[i]
		}
	}
	if a.row.Path != b.row.Path {
		return a.row.Path < b.row.Path
	}
	if a.row.Start != b.row.Start {
		return a.row.Start < b.row.Start
	}
	return a.id < b.id
}

func rowIdents(rows []Row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = fmt.Sprintf("%s:%d:%s:%s:%s:%d", r.Path, r.Start, r.Kind, r.Name, r.QName, r.Tier)
	}
	return out
}

// mappedMatches returns the ids of every mapped symbol of wt that p's kinds
// and regexp select, the set the FTS prefilter must not shrink.
func mappedMatches(t *testing.T, db *sql.DB, wt int64, p *queryPlan) map[int64]bool {
	t.Helper()
	rows, err := db.Query(`SELECT s.id, s.kind, s.name, s.qname, s.sig FROM worktree_files wf
JOIN symbols s ON s.blob_oid = wf.blob_oid AND s.parser_version = wf.parser_version
WHERE wf.worktree_id = ?`, wt)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		var kind, name, qname, sig string
		if err := rows.Scan(&id, &kind, &name, &qname, &sig); err != nil {
			t.Fatal(err)
		}
		if len(p.kinds) > 0 && !sliceHas(p.kinds, kind) {
			continue
		}
		if p.matches([]byte(name), []byte(qname), []byte(sig)) {
			out[id] = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func sliceHas(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// TestQueryFTSOrderMatchesReference checks the SQL order keys and the full
// order against a Go reference model over several paths, then replays every
// cap window with an include filter and every Limit 3 page against it.
func TestQueryFTSOrderMatchesReference(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", hotOrderSymbols()...)
	seedBlob(t, db, "o2", "go",
		sym(kindType, "Hot", "pkg.Hot", "type Hot struct", 1, 3, tierConfirmed),
		sym(kindMethod, "Get", "Outer::Hot", "func (Outer) Get()", 4, 4, tierConfirmed),
		sym(kindFn, "hotel", "hotel", "func hotel()", 5, 5, tierConfirmed),
		sym(kindFn, "HOTPATH", "HOTPATH", "func HOTPATH()", 6, 6, tierCandidate),
		sym(kindFn, "Warm", "Warm", "func Warm() // Hot path", 7, 7, tierConfirmed),
		sym(kindFn, "Hot", "Hot", "func Hot()", 8, 8, tierConfirmed),
		sym(kindFn, "hot", "hot", "func hot()", 8, 8, tierConfirmed),
		sym(kindFn, "HotÜber", "HotÜber", "func HotÜber()", 9, 9, tierConfirmed), // 7 runes, 8 bytes
		sym(kindFn, "HotPaths", "HotPaths", "func HotPaths()", 10, 10, tierConfirmed))
	seedBlob(t, db, "ok", "go",
		sym(kindFn, "Kelvin", "Kelvin", "", 1, 1, tierConfirmed),
		sym(kindFn, "Kelvinator", "Kelvinator", "", 2, 2, tierCandidate),
		sym(kindFn, "Kelvin", "Kelvin", "", 3, 3, tierConfirmed),
		sym(kindFn, "kelvin", "kelvin", "", 4, 4, tierConfirmed))
	seedBlob(t, db, "om", "go",
		sym(kindFn, "a*b", "a*b", "", 1, 1, tierConfirmed),
		sym(kindFn, "a*bc", "a*bc", "", 2, 2, tierConfirmed),
		sym(kindFn, "za*b", "za*b", "", 3, 3, tierConfirmed),
		sym(kindFn, "a*bb", "a*bb", "", 4, 4, tierConfirmed))
	for path, oid := range map[string]string{
		"a.go": "o1", "b/x.go": "o1", "c.go": "o1",
		"b/y.go": "o2", "d.go": "o2", "k.go": "ok", "g.go": "om",
	} {
		mapPath(t, db, wt, path, oid, "go", false)
	}
	include := func(p string) bool { return p != "a.go" }
	queries := []Query{
		{Pattern: "Hot"},
		{Pattern: "hot", CaseInsensitive: true},
		{Pattern: "HOT", CaseInsensitive: true},
		{Pattern: `Hot\w*`},
		{Pattern: `Hot\w*Path`},
		{Pattern: "Hot", MatchIn: matchInSignature},
		{Pattern: "Hot", MatchIn: matchInAll},
		{Pattern: "Hotel::Run", Literal: true},
		{Pattern: "srv.Hot", Literal: true},
		{Pattern: "kelvin", CaseInsensitive: true},
		{Pattern: "Kelvin"},
		{Pattern: "a*b", Literal: true},
		{Pattern: "Hot", Kinds: []string{kindFn}},
		{Pattern: "hot", CaseInsensitive: true, Kinds: []string{kindMethod, kindType}},
	}
	continued := 0
	for _, q := range queries {
		name := fmt.Sprintf("%+v", Query{Pattern: q.Pattern, CaseInsensitive: q.CaseInsensitive, Literal: q.Literal, MatchIn: q.MatchIn, Kinds: q.Kinds})
		p := mustPlan(t, q)
		if p.ftsMatch == "" {
			t.Fatalf("%s: plan does not take the FTS path", name)
		}
		set := ftsRowset(t, db, wt, p)
		// The SQL keys equal the reference keys, and the order is strictly
		// increasing in the reference tuple.
		inSet := map[int64]bool{}
		for i, r := range set {
			inSet[r.id] = true
			e, pre := referenceKeys(p, r.row.Name, r.row.QName)
			if r.exact != e || r.prefix != pre || r.nameLen != utf8.RuneCountInString(r.row.Name) {
				t.Fatalf("%s: row %v keys exact %d prefix %d len %d, want %d %d %d",
					name, rowIdents([]Row{r.row}), r.exact, r.prefix, r.nameLen, e, pre, utf8.RuneCountInString(r.row.Name))
			}
			if i > 0 && !ftsKeyLess(set[i-1], r) {
				t.Fatalf("%s: rows %v and %v are out of order", name, rowIdents([]Row{set[i-1].row}), rowIdents([]Row{r.row}))
			}
		}
		if !sort.SliceIsSorted(set, func(i, j int) bool { return ftsKeyLess(set[i], set[j]) }) {
			t.Fatalf("%s: rowset is not sorted", name)
		}
		for id := range mappedMatches(t, db, wt, p) {
			if !inSet[id] {
				t.Fatalf("%s: FTS dropped matching symbol %d", name, id)
			}
		}
		matched := func(rs []ftsSQLRow) (rows []Row, confirmed, exact, cand int) {
			for _, r := range rs {
				if !p.matches([]byte(r.row.Name), []byte(r.row.QName), []byte(r.row.Sig)) {
					continue
				}
				rows = append(rows, r.row)
				if r.row.Tier != tierConfirmed {
					cand++
					continue
				}
				confirmed++
				if p.exact != "" && r.exact == 0 {
					exact++
				}
			}
			return
		}

		// The single-window result is the matching rowset in order.
		want, wc, we, wd := matched(set)
		q.Limit = 1000
		full := mustRunQuery(t, db, "/w/a", q, 1_000_000).result()
		if !reflect.DeepEqual(rowIdents(full.Rows), rowIdents(want)) || full.Confirmed != wc || full.Exact != we || full.Candidates != wd {
			t.Fatalf("%s: rows %q counts %d/%d/%d, want %q %d/%d/%d", name, rowIdents(full.Rows),
				full.Confirmed, full.Exact, full.Candidates, rowIdents(want), wc, we, wd)
		}
		if len(want) == 0 {
			t.Fatalf("%s: fixture has no match", name)
		}

		// Every cap window with an include filter reads exactly the rows and
		// statements a resume of the same order reads.
		var setRows []Row
		var setByIdent = map[string]ftsSQLRow{}
		scoped := 0
		for _, r := range set {
			setRows = append(setRows, r.row)
			setByIdent[rowIdents([]Row{r.row})[0]] = r
			if include(r.row.Path) {
				scoped++
			}
		}
		q.Include = include
		for rowCap := 1; rowCap <= scoped+1; rowCap++ {
			fetched, stmts, kept := simulateWindows(setRows, include, rowCap)
			var keptSQL []ftsSQLRow
			for _, r := range kept {
				keptSQL = append(keptSQL, setByIdent[rowIdents([]Row{r})[0]])
			}
			wantRows, kc, ke, kd := matched(keptSQL)
			pg := mustRunQuery(t, db, "/w/a", q, rowCap)
			res := pg.result()
			if pg.fetched != fetched || pg.queries != stmts || pg.capped != (scoped > rowCap) ||
				!reflect.DeepEqual(rowIdents(res.Rows), rowIdents(wantRows)) ||
				res.Confirmed != kc || res.Exact != ke || res.Candidates != kd || (len(res.Notes) == 1) != (scoped > rowCap) {
				t.Fatalf("%s cap %d: fetched %d/%d queries %d/%d capped %v rows %q want %q counts %+v want %d/%d/%d",
					name, rowCap, pg.fetched, fetched, pg.queries, stmts, pg.capped,
					rowIdents(res.Rows), rowIdents(wantRows), res, kc, ke, kd)
			}
			if stmts > 1 {
				continued++
			}
		}

		// Limit 3 pages under the include filter concatenate to the full
		// scoped order with the same exact counts on every page.
		var scopedSet []ftsSQLRow
		for _, r := range set {
			if include(r.row.Path) {
				scopedSet = append(scopedSet, r)
			}
		}
		all, ac, ae, ad := matched(scopedSet)
		var paged []Row
		for offset := 0; ; {
			pq := q
			pq.Offset, pq.Limit = offset, 3
			res := mustRunQuery(t, db, "/w/a", pq, 1_000_000).result()
			if res.Confirmed != ac || res.Exact != ae || res.Candidates != ad || len(res.Notes) != 0 {
				t.Fatalf("%s page at %d: counts %+v, want %d/%d/%d", name, offset, res, ac, ae, ad)
			}
			paged = append(paged, res.Rows...)
			if res.NextOffset == 0 {
				break
			}
			if res.NextOffset != offset+3 {
				t.Fatalf("%s: next_offset %d after %d", name, res.NextOffset, offset)
			}
			offset = res.NextOffset
		}
		if !reflect.DeepEqual(rowIdents(paged), rowIdents(all)) {
			t.Fatalf("%s: pages %q, want %q", name, rowIdents(paged), rowIdents(all))
		}
	}
	if continued == 0 {
		t.Fatal("no cap window exercised a keyset continuation")
	}
}
