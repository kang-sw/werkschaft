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

// The probe tests pin the unsorted candidate probe against the ordered FTS
// windows. A rowCap of probeMaxRows-1 makes the same query ineligible for the
// probe, so on a small dataset it is an independent ordered oracle that reads
// every candidate in one window without reaching its cap.
const probeOracleCap = probeMaxRows - 1

// includeLog records every Include call in order and keeps the paths keep
// accepts (every path when keep is nil).
type includeLog struct {
	keep  func(string) bool
	calls []string
}

func (l *includeLog) include(path string) bool {
	l.calls = append(l.calls, path)
	return l.keep == nil || l.keep(path)
}

// mapPathsBatch maps oid at every path in one transaction.
func mapPathsBatch(t *testing.T, db *sql.DB, wt int64, oid string, paths []string) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(mapFileSQL)
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	for _, p := range paths {
		if _, err := stmt.Exec(wt, p, oid, parserVersion("go"), 0); err != nil {
			t.Fatalf("map %q: %v", p, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestQueryProbeStatementPlan(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "CompactRange", "CompactRange", "func CompactRange()", 1, 3, tierConfirmed))
	mapPath(t, db, wt, "a.go", "o1", "go", false)
	for _, kinds := range [][]string{nil, {kindFn}, {kindFn, kindMethod}} {
		p := mustPlan(t, Query{Pattern: "CompactRange", Kinds: kinds})
		if !p.probeEligible(RowCap) || !p.probeEligible(probeMaxRows) || p.probeEligible(probeOracleCap) {
			t.Fatalf("kinds %v: eligibility at caps %d/%d/%d", kinds, RowCap, probeMaxRows, probeOracleCap)
		}
		stmt := p.probeStatement(wt)
		if !strings.HasSuffix(stmt.sql, "\nLIMIT ?") || stmt.args[len(stmt.args)-1] != probeMaxRows+1 ||
			strings.Contains(stmt.sql, "ORDER BY") || strings.Contains(stmt.sql, "OFFSET") {
			t.Fatalf("kinds %v: probe is not an unordered sentinel-bounded read: %s %v", kinds, stmt.sql, stmt.args)
		}
		plan := explainPlan(t, db, stmt)
		if len(plan) < 3 || !strings.Contains(plan[0], "symbols_fts") || !strings.Contains(plan[0], "VIRTUAL TABLE") {
			t.Fatalf("kinds %v: plan does not start from FTS5: %q", kinds, plan)
		}
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "SEARCH s USING INTEGER PRIMARY KEY") ||
			!strings.Contains(joined, "SEARCH wf USING COVERING INDEX worktree_files_blob") ||
			strings.Contains(joined, "TEMP B-TREE") {
			t.Fatalf("kinds %v: plan is not FTS -> PK -> covering join without a temp order: %q", kinds, plan)
		}
		for _, d := range plan[1:] {
			if strings.HasPrefix(d, "SCAN ") {
				t.Fatalf("kinds %v: plan scans a joined table: %q", kinds, plan)
			}
		}
		if ops := explainOpcodes(t, db, stmt); ops["SorterOpen"] || ops["SorterSort"] || ops["Sort"] {
			t.Fatalf("kinds %v: probe sorts: %v", kinds, ops)
		}
		rows, err := db.Query(stmt.sql, stmt.args...)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		rows.Close()
		if err != nil || !reflect.DeepEqual(cols, []string{"tier", "name", "qname", "start_line", "path", "id"}) {
			t.Fatalf("kinds %v: probe columns %v, %v", kinds, cols, err)
		}
	}
	// Ineligible plans keep the ordered windows and never probe.
	for _, q := range []Query{
		{Pattern: "CompactRange", MatchIn: matchInSignature},
		{Pattern: "CompactRange", MatchIn: matchInAll},
		{Pattern: "compactrange", CaseInsensitive: true},
		{Pattern: `Compact\w*Range`},
		{Pattern: "Co"}, // too short for a trigram
		{Pattern: "CompactRange", Limit: defaultQueryLimit + 1},
		{Pattern: "Compact\x00Range", Literal: true},
		{Pattern: "Compact\uFFFDRange", Literal: true},
	} {
		if mustPlan(t, q).probeEligible(RowCap) {
			t.Errorf("%+q is probe-eligible", q.Pattern)
		}
		pg := mustRunQuery(t, db, "/w/a", q, RowCap)
		if pg.probeQueries != 0 || pg.probeRows != 0 || pg.hydrations != 0 || pg.probeFallback != "" || pg.queries == 0 {
			t.Errorf("%+v: probe counters %d/%d/%d %q, ordered queries %d", q, pg.probeQueries, pg.probeRows, pg.hydrations, pg.probeFallback, pg.queries)
		}
	}
	for _, limit := range []int{0, defaultQueryLimit} {
		if !mustPlan(t, Query{Pattern: "CompactRange", Limit: limit}).probeEligible(RowCap) {
			t.Errorf("limit %d is not probe-eligible", limit)
		}
	}
	pg := mustRunQuery(t, db, "/w/a", Query{Pattern: "CompactRange"}, probeOracleCap)
	if pg.probeQueries != 0 || pg.queries != 1 {
		t.Fatalf("a cap below probeMaxRows probed: probe %d ordered %d", pg.probeQueries, pg.queries)
	}
}

// seedProbeParity builds a store whose /w/a candidates exercise every order
// key, case-insensitive trigram false positives, kinds, a blob mapped at
// several paths and under two grammars, a stale parser version, and a second
// worktree that must stay invisible.
func seedProbeParity(t *testing.T, db *sql.DB) {
	t.Helper()
	a, b := seedWorktree(t, db, "/w/a"), seedWorktree(t, db, "/w/b")
	o1 := hotOrderSymbols()
	o1[6].Meta = map[string]any{"recv": "T", "n": float64(1)} // Hot, tier 1, line 7
	o1[1].Meta = map[string]any{"generic": true}
	seedBlob(t, db, "o1", "go", o1...)
	seedBlob(t, db, "o2", "go",
		sym(kindType, "Hot", "pkg.Hot", "type Hot struct", 1, 3, tierConfirmed),
		sym(kindMethod, "Get", "Outer::Hot", "func (Outer) Get()", 4, 4, tierConfirmed),
		sym(kindFn, "HotÜber", "HotÜber", "func HotÜber()", 5, 5, tierConfirmed), // 7 runes, 8 bytes
		sym(kindFn, "HotAbcd", "HotAbcd", "func HotAbcd()", 6, 6, tierConfirmed),
		sym(kindFn, "HotAbcde", "HotAbcde", "func HotAbcde()", 7, 7, tierConfirmed),
		sym(kindVar, "ÄHot", "ÄHot", "var ÄHot", 8, 8, tierCandidate),
		sym(kindFn, "Hot", "Hot", "func Hot()", 9, 9, tierCandidate))
	// Trigram candidates that a case-sensitive "Hot" rejects.
	seedBlob(t, db, "fp", "go",
		sym(kindFn, "hotel", "hotel", "func hotel()", 1, 1, tierConfirmed),
		sym(kindFn, "HOTEL", "HOTEL", "func HOTEL()", 2, 2, tierCandidate),
		sym(kindFn, "xhOT", "xhOT", "func xhOT()", 3, 3, tierConfirmed))
	seedBlob(t, db, "same", "typescript", sym(kindType, "HotWidget", "HotWidget", "interface HotWidget", 1, 4, tierConfirmed))
	seedBlob(t, db, "same", "javascript", sym(kindVar, "HotWidgetJS", "HotWidgetJS", "var HotWidgetJS", 1, 1, tierConfirmed))
	seedBlob(t, db, "bonly", "go", sym(kindFn, "HotOnlyB", "HotOnlyB", "func HotOnlyB()", 1, 1, tierConfirmed))
	for _, m := range []struct{ path, oid, lang string }{
		{"a.go", "o1", "go"}, {"b/x.go", "o1", "go"}, {"c.go", "o1", "go"},
		{"b/y.go", "o2", "go"}, {"d.go", "o2", "go"}, {"e.go", "fp", "go"},
		{"w.ts", "same", "typescript"}, {"w.js", "same", "javascript"},
	} {
		mapPath(t, db, a, m.path, m.oid, m.lang, false)
	}
	stale := "gotreesitter@v0.0.1+extractor-v0+go"
	seedRawBlob(t, db, "staleBlob", stale, sym(kindFn, "HotStale", "HotStale", "", 1, 1, tierConfirmed))
	if _, err := db.Exec(`INSERT INTO worktree_files VALUES (?, 'y.go', 'staleBlob', ?, 0)`, a, stale); err != nil {
		t.Fatal(err)
	}
	mapPath(t, db, b, "z.go", "bonly", "go", false)
	mapPath(t, db, b, "a.go", "o1", "go", false)
}

// assertProbeParity runs q through the probe and through the ordered oracle
// with independent include logs and requires identical results, Include
// sequences, and disjoint counters. It returns the probe's pager.
func assertProbeParity(t *testing.T, db *sql.DB, name string, q Query, keep func(string) bool) *pager {
	t.Helper()
	probeLog, oracleLog := &includeLog{keep: keep}, &includeLog{keep: keep}
	pq, oq := q, q
	pq.Include, oq.Include = probeLog.include, oracleLog.include
	pg := mustRunQuery(t, db, "/w/a", pq, RowCap)
	og := mustRunQuery(t, db, "/w/a", oq, probeOracleCap)
	got, want := pg.result(), og.result()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: probe result\n%+v\nwant ordered\n%+v", name, got, want)
	}
	if !reflect.DeepEqual(probeLog.calls, oracleLog.calls) || len(probeLog.calls) != pg.probeRows {
		t.Fatalf("%s: probe Include calls %q (probe rows %d), ordered %q", name, probeLog.calls, pg.probeRows, oracleLog.calls)
	}
	wantHydrations := 0
	if len(got.Rows) > 0 {
		wantHydrations = 1
	}
	if pg.probeQueries != 1 || pg.probeFallback != "" || pg.hydrations != wantHydrations || pg.queries != 0 || pg.fetched != 0 {
		t.Fatalf("%s: probe counters queries %d rows %d fallback %q hydrations %d, ordered %d/%d",
			name, pg.probeQueries, pg.probeRows, pg.probeFallback, pg.hydrations, pg.queries, pg.fetched)
	}
	if og.probeQueries != 0 || og.probeRows != 0 || og.hydrations != 0 || og.probeFallback != "" ||
		og.queries != 1 || og.fetched != pg.probeRows || og.capped {
		t.Fatalf("%s: oracle counters probe %d/%d/%d %q, ordered queries %d fetched %d capped %v (probe rows %d)",
			name, og.probeQueries, og.probeRows, og.hydrations, og.probeFallback, og.queries, og.fetched, og.capped, pg.probeRows)
	}
	return pg
}

func TestQueryProbeMatchesOrderedPath(t *testing.T) {
	db := openTestStore(t)
	seedProbeParity(t, db)
	queries := []Query{
		{Pattern: "Hot"},
		{Pattern: "Hot", Literal: true},
		{Pattern: "Hot", Kinds: []string{kindFn}},
		{Pattern: "Hot", Kinds: []string{kindMethod, kindType}},
		{Pattern: "Hot", Kinds: []string{kindVar, queryKindDef}},
		{Pattern: "Hotel::Run", Literal: true},
		{Pattern: "srv.Hot", Literal: true},
		{Pattern: "Outer::Hot", Literal: true},
		{Pattern: "HotÜ"},
		{Pattern: "ÄHot"},
		{Pattern: "HotWidget"},
		{Pattern: "HotOnlyB"},
		{Pattern: "HotStale"},
	}
	includes := []struct {
		name string
		keep func(string) bool
	}{
		{"all", nil},
		{"not a.go", func(p string) bool { return p != "a.go" }},
		{"not b/", func(p string) bool { return !strings.HasPrefix(p, "b/") }},
		{"none", func(string) bool { return false }},
	}
	pages := []struct{ offset, limit int }{{0, 0}, {0, 1}, {2, 3}, {5, defaultQueryLimit}, {1000, 5}}
	var sawNext, sawCandidates, sawEmptyPage, sawFalsePositive, sawRepeat bool
	for _, q := range queries {
		for _, inc := range includes {
			for _, pgw := range pages {
				pq := q
				pq.Offset, pq.Limit = pgw.offset, pgw.limit
				name := fmt.Sprintf("%q kinds %v include %s page %d+%d", q.Pattern, q.Kinds, inc.name, pgw.offset, pgw.limit)
				pg := assertProbeParity(t, db, name, pq, inc.keep)
				res := pg.result()
				sawNext = sawNext || res.NextOffset != 0
				sawCandidates = sawCandidates || (res.Candidates > 0 && res.Exact > 0)
				sawEmptyPage = sawEmptyPage || (len(res.Rows) == 0 && res.Confirmed > 0)
				sawFalsePositive = sawFalsePositive || pg.scoped > pg.matched
				ids := map[string]bool{}
				for _, r := range res.Rows {
					k := fmt.Sprintf("%s:%d:%s", r.QName, r.Start, r.Kind)
					sawRepeat = sawRepeat || ids[k]
					ids[k] = true
				}
			}
		}
	}
	if !sawNext || !sawCandidates || !sawEmptyPage || !sawFalsePositive || !sawRepeat {
		t.Fatalf("dataset coverage: next %v candidates %v empty page %v false positive %v repeated symbol %v",
			sawNext, sawCandidates, sawEmptyPage, sawFalsePositive, sawRepeat)
	}
	// One symbol mapped at three paths fills the page from one hydrated row,
	// and each path's Meta map is its own.
	o1Paths := func(p string) bool { return p == "a.go" || p == "b/x.go" || p == "c.go" }
	res := mustSearch(t, db, "/w/a", Query{Pattern: "Hot", Limit: 3, Include: o1Paths})
	if got := rowKeys(res.Rows); !reflect.DeepEqual(got, []string{"a.go:7:Hot:1", "b/x.go:7:Hot:1", "c.go:7:Hot:1"}) {
		t.Fatalf("repeated blob page: %v", got)
	}
	want := map[string]any{"recv": "T", "n": float64(1)}
	for _, r := range res.Rows {
		if !reflect.DeepEqual(r.Meta, want) || r.Sig != "func Hot()" || r.End != 7 || r.Kind != kindFn {
			t.Fatalf("hydrated row %+v", r)
		}
	}
	res.Rows[0].Meta["recv"] = "mutated"
	if res.Rows[1].Meta["recv"] != "T" || res.Rows[2].Meta["recv"] != "T" {
		t.Fatalf("hydrated rows share one Meta map: %v %v", res.Rows[1].Meta, res.Rows[2].Meta)
	}
}

func TestQueryProbeRowBoundFallsBackToKeyset(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "Hot", "Hot", "func Hot()", 1, 1, tierConfirmed))
	paths := make([]string, probeMaxRows+1)
	for i := range paths {
		paths[i] = fmt.Sprintf("p/%05d.go", i)
	}
	mapPathsBatch(t, db, wt, "o1", paths[:probeMaxRows])
	wantRows := []string{"p/00000.go:1:Hot:1", "p/00001.go:1:Hot:1"}
	// Exactly probeMaxRows candidates: the probe serves the page.
	inc := &includeLog{}
	pg := mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Limit: 2, Include: inc.include}, RowCap)
	res := pg.result()
	if pg.probeRows != probeMaxRows || pg.probeFallback != "" || pg.hydrations != 1 || pg.queries != 0 ||
		len(inc.calls) != probeMaxRows || res.Confirmed != probeMaxRows || res.Exact != probeMaxRows ||
		res.NextOffset != 2 || len(res.Notes) != 0 || !reflect.DeepEqual(rowKeys(res.Rows), wantRows) {
		t.Fatalf("at the row bound: probe rows %d fallback %q hydrations %d queries %d include %d result %v %+v",
			pg.probeRows, pg.probeFallback, pg.hydrations, pg.queries, len(inc.calls), rowKeys(res.Rows), res.Confirmed)
	}
	// One more reads the sentinel and hands the query to the keyset windows,
	// which call Include once per row.
	mapPathsBatch(t, db, wt, "o1", paths[probeMaxRows:])
	inc = &includeLog{}
	pg = mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Limit: 2, Include: inc.include}, RowCap)
	res = pg.result()
	if pg.probeQueries != 1 || pg.probeRows != probeMaxRows+1 || pg.probeFallback != probeFallbackRows || pg.hydrations != 0 ||
		pg.queries != 1 || pg.fetched != probeMaxRows+1 || !reflect.DeepEqual(inc.calls, paths) ||
		res.Confirmed != probeMaxRows+1 || res.Exact != probeMaxRows+1 || res.NextOffset != 2 || len(res.Notes) != 0 ||
		!reflect.DeepEqual(rowKeys(res.Rows), wantRows) {
		t.Fatalf("over the row bound: probe %d/%d %q hydrations %d ordered %d/%d include %d result %v %+v",
			pg.probeQueries, pg.probeRows, pg.probeFallback, pg.hydrations, pg.queries, pg.fetched, len(inc.calls), rowKeys(res.Rows), res.Confirmed)
	}
}

func TestQueryProbePathBudgetFallsBackToKeyset(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "Hot", "Hot", "func Hot()", 1, 1, tierConfirmed))
	const pathLen = 4096
	n := probeMaxPathBytes / pathLen
	paths := make([]string, n+1)
	for i := range paths {
		head := fmt.Sprintf("p/%04d/", i)
		paths[i] = head + strings.Repeat("x", pathLen-len(head)-len(".go")) + ".go"
	}
	mapPathsBatch(t, db, wt, "o1", paths[:n])
	// Exactly probeMaxPathBytes of retained paths: the probe serves it.
	pg := mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Limit: 1}, RowCap)
	res := pg.result()
	if pg.probeRows != n || pg.probeFallback != "" || pg.hydrations != 1 || pg.queries != 0 ||
		res.Confirmed != n || len(res.Rows) != 1 || res.Rows[0].Path != paths[0] {
		t.Fatalf("at the path budget: probe rows %d fallback %q hydrations %d queries %d confirmed %d",
			pg.probeRows, pg.probeFallback, pg.hydrations, pg.queries, res.Confirmed)
	}
	mapPathsBatch(t, db, wt, "o1", paths[n:])
	inc := &includeLog{keep: func(p string) bool { return p != paths[0] }}
	pg = mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Limit: 1, Include: inc.include}, RowCap)
	res = pg.result()
	if pg.probeQueries != 1 || pg.probeRows != n+1 || pg.probeFallback != probeFallbackBytes || pg.hydrations != 0 ||
		pg.queries != 1 || pg.fetched != n+1 || !reflect.DeepEqual(inc.calls, paths) ||
		res.Confirmed != n || res.NextOffset != 1 || len(res.Rows) != 1 || res.Rows[0].Path != paths[1] {
		t.Fatalf("over the path budget: probe %d/%d %q hydrations %d ordered %d/%d include %d confirmed %d next %d",
			pg.probeQueries, pg.probeRows, pg.probeFallback, pg.hydrations, pg.queries, pg.fetched, len(inc.calls), res.Confirmed, res.NextOffset)
	}
}

func TestQueryProbeUnsupportedTextFallsBack(t *testing.T) {
	cases := []struct {
		name, symName, qname, path string
	}{
		{"invalid UTF-8 name", "Hot\xff", "Hot\xff", "a.go"},
		{"NUL in qname", "Hot", "pkg\x00Hot", "a.go"},
		{"NUL in path", "Hot", "Hot", "a\x00.go"},
	}
	for _, tc := range cases {
		db := openTestStore(t)
		wt := seedWorktree(t, db, "/w/a")
		seedBlob(t, db, "bad", "go", sym(kindFn, tc.symName, tc.qname, "func Hot()", 2, 2, tierConfirmed))
		seedBlob(t, db, "ok", "go", sym(kindFn, "Hot", "Hot", "func Hot()", 1, 1, tierConfirmed))
		mapPath(t, db, wt, tc.path, "bad", "go", false)
		mapPath(t, db, wt, "z.go", "ok", "go", false)
		probeLog, oracleLog := &includeLog{}, &includeLog{}
		pg := mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Include: probeLog.include}, RowCap)
		og := mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Include: oracleLog.include}, probeOracleCap)
		got, want := pg.result(), og.result()
		if pg.probeQueries != 1 || pg.probeFallback != probeFallbackUnsupported || pg.hydrations != 0 || pg.queries != 1 ||
			!reflect.DeepEqual(got, want) || len(got.Rows) != 2 || !reflect.DeepEqual(probeLog.calls, oracleLog.calls) {
			t.Fatalf("%s: probe %d %q hydrations %d ordered %d include %q/%q result %+v want %+v",
				tc.name, pg.probeQueries, pg.probeFallback, pg.hydrations, pg.queries, probeLog.calls, oracleLog.calls, got, want)
		}
	}
}

// TestQueryProbeHydratesFromReadSnapshot commits a write on a second pooled
// connection from inside Include, after the probe read its candidates and
// before it hydrates the page: hydration still reads the query's snapshot.
func TestQueryProbeHydratesFromReadSnapshot(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	hot := sym(kindFn, "Hot", "Hot", "func Hot()", 1, 2, tierConfirmed)
	hot.Meta = map[string]any{"v": "old"}
	seedBlob(t, db, "o1", "go", hot, sym(kindFn, "HotPath", "HotPath", "func HotPath()", 4, 5, tierConfirmed))
	mapPath(t, db, wt, "a.go", "o1", "go", false)
	var writeErr error
	wrote := false
	include := func(string) bool {
		if !wrote {
			wrote = true
			_, writeErr = db.Exec(`DELETE FROM symbols WHERE blob_oid = 'o1'`)
		}
		return true
	}
	pg := mustRunQuery(t, db, "/w/a", Query{Pattern: "Hot", Include: include}, RowCap)
	if writeErr != nil {
		t.Fatalf("concurrent write: %v", writeErr)
	}
	if n := countRows(t, db, `SELECT count(*) FROM symbols WHERE blob_oid = 'o1'`); n != 0 {
		t.Fatalf("write did not commit: %d symbols left", n)
	}
	res := pg.result()
	if pg.probeQueries != 1 || pg.hydrations != 1 || pg.probeFallback != "" || len(res.Rows) != 2 ||
		res.Rows[0].Sig != "func Hot()" || res.Rows[0].End != 2 || !reflect.DeepEqual(res.Rows[0].Meta, map[string]any{"v": "old"}) ||
		res.Rows[1].Name != "HotPath" || res.Rows[1].End != 5 {
		t.Fatalf("hydration left the snapshot: probe %d hydrations %d %q rows %+v", pg.probeQueries, pg.hydrations, pg.probeFallback, res.Rows)
	}
	if res := mustSearch(t, db, "/w/a", Query{Pattern: "Hot"}); len(res.Rows) != 0 || res.Confirmed != 0 {
		t.Fatalf("a later query still sees deleted symbols: %+v", res)
	}
}

func TestQueryProbeCancelInsideInclude(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go", sym(kindFn, "Hot", "Hot", "func Hot()", 1, 1, tierConfirmed))
	paths := make([]string, 50)
	for i := range paths {
		paths[i] = fmt.Sprintf("p/%02d.go", i)
	}
	mapPathsBatch(t, db, wt, "o1", paths)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	q := Query{Pattern: "Hot", Include: func(string) bool {
		calls++
		cancel()
		return false
	}}
	if !mustPlan(t, q).probeEligible(RowCap) {
		t.Fatal("query is not probe-eligible")
	}
	pg, err := runQuery(ctx, db, currentRef(t, db, "/w/a"), q, RowCap)
	if !errors.Is(err, context.Canceled) || pg != nil || calls != 1 {
		t.Fatalf("cancel inside Include: pager %v err %v after %d Include calls", pg, err, calls)
	}
}
