package wscodeindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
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
		{Query{Pattern: `(Foo|Bar)Baz`}, `{name qname} : ("Baz")`},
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
