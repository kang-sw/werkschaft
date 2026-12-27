package wscodeindex

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The alternation tests check each prefilter against RE2 run over every
// candidate, so a branch lost to a prefilter fails however it was lost.

func TestAlternationPrefilters(t *testing.T) {
	for _, tc := range []struct {
		pattern    string
		fts        string // name search; "" scans
		git        []string
		fold       bool
		impossible bool
	}{
		{`ServedAll|LowerBoundNote`, `("ServedAll" OR "LowerBoundNote")`, []string{"ServedAll", "LowerBoundNote"}, false, false},
		{`(?i)Alpha|Bravo`, `("ALPHA" OR "BRAVO")`, []string{"ALPHA", "BRAVO"}, true, false},
		{`Alpha|(?i:Bravo)`, `("Alpha" OR "BRAVO")`, []string{"Alpha", "BRAVO"}, true, false},
		{`^(?:Foo|Bar)$`, `("Foo" OR "Bar")`, []string{"Foo", "Bar"}, false, false},
		{`^Foo|Bar$`, `("Foo" OR "Bar")`, []string{"Foo", "Bar"}, false, false},
		// RE2 factors the common prefix; the branches rejoin it.
		{`MailRedirect|MailRouteGeneration`, `("MailRedirect" OR "MailRouteGeneration")`, []string{"MailRedirect", "MailRouteGeneration"}, false, false},
		{`Food|Foot`, `("Food" OR "Foot")`, []string{"Food", "Foot"}, false, false},
		{`Foo|FooBar`, `("Foo")`, []string{"Foo"}, false, false},
		// FTS needs a trigram of every branch; git takes shorter strings.
		{`Foo|ab`, ``, []string{"Foo", "ab"}, false, false},
		{`Alpha|x|Bravo`, ``, []string{"Alpha", "x", "Bravo"}, false, false},
		// A branch without any literal leaves nothing to filter by.
		{`Foo|\w+`, ``, nil, false, false},
		{`Foo|`, ``, nil, false, false},
		{`(?i)Foo|ſ`, ``, nil, false, false}, // folds beyond ASCII
		// A required newline rules out its own branch for line matching.
		{`foo\nbar|baz`, "(\"foo\nbar\" OR \"baz\")", []string{"baz"}, false, false},
		{`foo\nbar|baz\nqux`, "(\"foo\nbar\" OR \"baz\nqux\")", nil, false, true},
	} {
		want := tc.fts
		if want != "" {
			want = "{name qname} : " + want
		}
		if got := mustPlan(t, Query{Pattern: tc.pattern}).ftsMatch; got != want {
			t.Errorf("%q: fts %q, want %q", tc.pattern, got, want)
		}
		tp, err := compileText(Query{Pattern: tc.pattern})
		if err != nil {
			t.Fatalf("%q: %v", tc.pattern, err)
		}
		if !slices.Equal(tp.prefilter, tc.git) || tp.fold != tc.fold || tp.impossible != tc.impossible {
			t.Errorf("%q: git %q fold %v impossible %v, want %q %v %v",
				tc.pattern, tp.prefilter, tp.fold, tp.impossible, tc.git, tc.fold, tc.impossible)
		}
	}
}

// alternationNames are the stored symbol names, in path and line order.
var alternationNames = []string{
	"MailRouteGeneration", "ServedAll", "Alpha", "alphabet", "BRAVO", "ab", "FooBar", "Foo", "xFoo",
	"Bar", "Food", "Foot", "MailRedirect", "LowerBoundNote", "Kelvin", "\u212Aelvin", "claſſ", "CLASS", "A", "b9", "MailR",
}

// alternationPatterns mix factored prefixes, anchors, flags, optional and
// repeated groups, and short or literal-free branches.
var alternationPatterns = []string{
	`ServedAll|LowerBoundNote`, `(?i)Alpha|Bravo`, `Alpha|(?i:bravo)`, `MailRedirect|MailRouteGeneration`,
	`^(?:Foo|Bar)$`, `^Foo|Bar$`, `Foo(?:d|t)`, `(?:Foo|Mail)(?:Bar|Redirect)?$`, `(?:Foo|Bar){2}`, `x?Foo|Kelvin`,
	`(?i)kelvin|class`, `ServedAll|MailRedirect|Alpha|Foot|BRAVO`,
	`A|B|C`, `(?i)A|B`, `Foo|ab`, `Foo|[a-z]\d`, `Foo|`,
}

func seedAlternation(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	wt := seedWorktree(t, db, "/w/a")
	for i, name := range alternationNames {
		kind, tier := kindFn, tierConfirmed
		if i%2 == 1 {
			kind = kindMethod
		}
		if i%5 == 4 {
			tier = tierCandidate
		}
		oid := fmt.Sprintf("o%02d", i)
		seedBlob(t, db, oid, "go", sym(kind, name, name, "func "+name+"()", 1, 1, tier))
		mapPath(t, db, wt, fmt.Sprintf("p/%02d.go", i), oid, "go", false)
	}
	return wt
}

// scanQuery runs q with its FTS prefilter removed.
func scanQuery(t *testing.T, db *sql.DB, wt int64, q Query, rowCap int) *pager {
	t.Helper()
	p := mustPlan(t, q)
	p.ftsMatch = ""
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	pg := &pager{plan: p, include: q.Include, rowCap: rowCap}
	if err := pg.run(context.Background(), conn, wt); err != nil {
		t.Fatalf("scan %q: %v", q.Pattern, err)
	}
	return pg
}

func TestAlternationMatchesRE2(t *testing.T) {
	db := openTestStore(t)
	wt := seedAlternation(t, db)
	for _, pattern := range alternationPatterns {
		re := regexp.MustCompile(pattern)
		var want []string
		confirmed := 0
		for i, name := range alternationNames {
			if re.MatchString(name) {
				tier := tierConfirmed
				if i%5 == 4 {
					tier = tierCandidate
				} else {
					confirmed++
				}
				want = append(want, fmt.Sprintf("p/%02d.go:1:%s:%d", i, name, tier))
			}
		}
		slices.Sort(want)
		if len(want) == 0 {
			t.Fatalf("%q matches no fixture name", pattern)
		}
		full := mustSearch(t, db, "/w/a", Query{Pattern: pattern, Limit: 100})
		scan := scanQuery(t, db, wt, Query{Pattern: pattern, Limit: 100}, RowCap).result()
		for what, res := range map[string]Result{"query": full, "scan": scan} {
			got := rowKeys(res.Rows)
			slices.Sort(got)
			if !slices.Equal(got, want) || res.Confirmed != confirmed || res.Candidates != len(want)-confirmed || len(res.Notes) != 0 {
				t.Errorf("%q %s: rows %q counts %d/%d notes %q, want %q %d/%d",
					pattern, what, got, res.Confirmed, res.Candidates, res.Notes, want, confirmed, len(want)-confirmed)
			}
		}
		// Pages of two join up to the full answer, each with exact counts.
		var paged []string
		for offset := 0; ; offset += 2 {
			res := mustSearch(t, db, "/w/a", Query{Pattern: pattern, Offset: offset, Limit: 2})
			paged = append(paged, rowKeys(res.Rows)...)
			if res.Confirmed != full.Confirmed || res.Candidates != full.Candidates {
				t.Errorf("%q page at %d: counts %d/%d", pattern, offset, res.Confirmed, res.Candidates)
			}
			if res.NextOffset == 0 {
				break
			}
			if res.NextOffset != offset+2 {
				t.Fatalf("%q page at %d: next offset %d", pattern, offset, res.NextOffset)
			}
		}
		if !slices.Equal(paged, rowKeys(full.Rows)) {
			t.Errorf("%q: pages %q, want %q", pattern, paged, rowKeys(full.Rows))
		}
	}
}

// An alternation answered through FTS lists shorter names first; a scan, and
// a pattern that has to scan, lists by path.
func TestAlternationOrder(t *testing.T) {
	db := openTestStore(t)
	wt := seedAlternation(t, db)
	q := Query{Pattern: `MailRouteGeneration|Alpha|FooBar`, Limit: 100}
	byPath := []string{"p/00.go:1:MailRouteGeneration:1", "p/02.go:1:Alpha:1", "p/06.go:1:FooBar:1"}
	assertStrings(t, "fts", rowKeys(mustSearch(t, db, "/w/a", q).Rows), byPath[1], byPath[2], byPath[0])
	assertStrings(t, "scan", rowKeys(scanQuery(t, db, wt, q, RowCap).result().Rows), byPath...)
	q.Pattern += `|zz`
	assertStrings(t, "short branch", rowKeys(mustSearch(t, db, "/w/a", q).Rows), byPath...)
}

// Matches that sort after a row cap's worth of unrelated symbols are found
// when every branch can be looked up, and only then.
func TestAlternationPastRowCap(t *testing.T) {
	const rowCap = 40
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	var filler []Symbol
	for i := 0; i <= rowCap; i++ {
		filler = append(filler, sym(kindFn, fmt.Sprintf("Unrelated%02d", i), "", "", i+1, i+1, tierConfirmed))
	}
	seedBlob(t, db, "filler", "go", filler...)
	mapPath(t, db, wt, "a.go", "filler", "go", false)
	targets := []string{"openStore", "ServedAll", "TextQuery", "runQuery", "annotate"}
	var syms []Symbol
	for i, name := range targets {
		syms = append(syms, sym([]string{kindFn, kindMethod}[i%2], name, name, "", i+1, i+1, tierConfirmed))
	}
	seedBlob(t, db, "targets", "go", syms...)
	mapPath(t, db, wt, "z.go", "targets", "go", false)

	q := Query{Pattern: strings.Join(targets, "|"), Kinds: []string{kindFn, kindMethod}, Limit: 3}
	if pg := scanQuery(t, db, wt, q, rowCap); !pg.capped || pg.matched != 0 {
		t.Fatalf("fixture: a scan matched %d, capped %v; want the cap to hide every target", pg.matched, pg.capped)
	}
	pg := mustRunQuery(t, db, "/w/a", q, rowCap)
	if pg.capped || pg.fetched != len(targets) || pg.res.Confirmed != len(targets) {
		t.Fatalf("capped %v, fetched %d, confirmed %d; want %d targets alone", pg.capped, pg.fetched, pg.res.Confirmed, len(targets))
	}
	res := pg.result()
	assertStrings(t, "first page", rowKeys(res.Rows), "z.go:4:runQuery:1", "z.go:5:annotate:1", "z.go:1:openStore:1")
	if res.NextOffset != 3 || len(res.Notes) != 0 {
		t.Fatalf("next offset %d notes %q", res.NextOffset, res.Notes)
	}

	for _, pattern := range []string{q.Pattern + `|ab`, `A|B|C`, `(?i)A|B`, `ServedAll|\d$`} {
		res := mustRunQuery(t, db, "/w/a", Query{Pattern: pattern}, rowCap).result()
		if len(res.Notes) != 1 || !LowerBoundNote(res.Notes[0]) || res.TextQuery(Query{}, true).SkipIndexed {
			t.Errorf("%q: notes %q; want the row cap note and the full text scan", pattern, res.Notes)
		}
	}
}

// git lists exactly the files holding some branch, and RE2 decides the lines.
func TestAlternationSearchText(t *testing.T) {
	repo := newGitRepo(t, map[string]string{
		"alpha.txt": "say Alpha\n", "bravo.txt": "BRAVO\nnone\nbravo\n", "ab.txt": "ab\n", "dash.txt": "--flag\n-e x\n",
		"lines.txt": "foo\nbar\nbaz\n", "mail.txt": "MailRedirect\nMailRoute\n", "other.txt": "nothing 7\n",
	})
	for _, tc := range []struct {
		pattern string
		listed  []string // nil: every file
		want    []string
	}{
		{`Alpha|BRAVO`, []string{"alpha.txt", "bravo.txt"}, []string{"alpha.txt:1:say Alpha", "bravo.txt:1:BRAVO"}},
		{`(?i)alpha|bravo`, []string{"alpha.txt", "bravo.txt"}, []string{"alpha.txt:1:say Alpha", "bravo.txt:1:BRAVO", "bravo.txt:3:bravo"}},
		{`^Alpha|MailRedirect$|MailRouteGeneration`, []string{"alpha.txt", "mail.txt"}, []string{"mail.txt:1:MailRedirect"}},
		{`--flag|-e x`, []string{"dash.txt"}, []string{"dash.txt:1:--flag", "dash.txt:2:-e x"}},
		{`Alpha|ab`, []string{"ab.txt", "alpha.txt"}, []string{"ab.txt:1:ab", "alpha.txt:1:say Alpha"}},
		{`foo\nbar|baz`, []string{"lines.txt"}, []string{"lines.txt:3:baz"}},
		{`Alpha|\d`, nil, []string{"alpha.txt:1:say Alpha", "other.txt:1:nothing 7"}},
	} {
		if tc.listed == nil {
			tc.listed = []string{"ab.txt", "alpha.txt", "bravo.txt", "dash.txt", "lines.txt", "mail.txt", "other.txt"}
		}
		log := &scopeIncludeLog{}
		rows, n := searchTextT(t, textOpts(repo), Query{Pattern: tc.pattern, Limit: 100, Include: log.include}, true)
		assertStrings(t, tc.pattern+" listed", log.paths(), tc.listed...)
		assertStrings(t, tc.pattern+" rows", textHits(rows), tc.want...)
		if n != len(tc.want) {
			t.Errorf("%q: count %d, want %d", tc.pattern, n, len(tc.want))
		}
		if len(tc.want) > 1 {
			page, m := searchTextT(t, textOpts(repo), Query{Pattern: tc.pattern, Offset: 1, Limit: 1}, true)
			assertStrings(t, tc.pattern+" page", textHits(page), tc.want[1])
			if m != n {
				t.Errorf("%q: page count %d, want %d", tc.pattern, m, n)
			}
		}
	}
}

// Usage candidates behind more unrelated files than the read budget covers
// are reached, because git lists only files holding some branch.
func TestAlternationSearchUsage(t *testing.T) {
	h := newUsageHarness(t, "go")
	files := usageCallFiles(UsageFileCap+1, "other()")
	files["y.go"] = "package p\n\nfunc f() {\n\tTgFirst()\n}\n"
	files["z.go"] = "package p\n\nfunc g() {\n\tTgSecond()\n}\n"
	repo := newGitRepo(t, files)
	lim := textLimits{fileBytes: 1 << 10, scanBytes: 1 << 10}
	search := func(pattern string) (UsageResult, []string) {
		t.Helper()
		log := &scopeIncludeLog{}
		res, err := h.m.searchUsage(context.Background(), h.usageOpts(repo),
			Query{Pattern: pattern, Kinds: []string{KindPossibleCall}, Limit: 10, Include: log.include}, true, lim)
		if err != nil {
			t.Fatalf("usage %q: %v", pattern, err)
		}
		return res, log.paths()
	}
	want := []string{"y.go:4 possible_call t1 TgFirst syntactic-call", "z.go:4 possible_call t1 TgSecond syntactic-call"}
	for _, pattern := range []string{`TgFirst|TgSecond`, `(?i)TGFIRST|TGSECOND`, `TgFirst|nd\(`} {
		res, listed := search(pattern)
		assertStrings(t, pattern+" listed", listed, "y.go", "z.go")
		assertStrings(t, pattern+" rows", usageLines(res), want...)
		if res.Incomplete || res.Confirmed != 2 {
			t.Errorf("%q: incomplete %v confirmed %d notes %q", pattern, res.Incomplete, res.Confirmed, res.Notes)
		}
	}
	res, listed := search(`foo\nbar|TgSecond`)
	assertStrings(t, "newline branch listed", listed, "z.go")
	assertStrings(t, "newline branch rows", usageLines(res), want[1])

	// A literal-free branch lists everything, so the same budget runs out.
	if res, _ := search(`TgFirst|TgSecond|\d{9}`); !res.Incomplete || len(res.Rows) != 0 {
		t.Fatalf("literal-free branch: incomplete %v rows %q", res.Incomplete, usageLines(res))
	}
}
