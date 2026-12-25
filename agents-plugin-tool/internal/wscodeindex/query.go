package wscodeindex

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode"
	"unicode/utf8"
)

// queryKindDef is the umbrella query kind over every stored definition kind.
const queryKindDef = "def"

// defaultQueryLimit is the page size when Query.Limit is not positive.
const defaultQueryLimit = 20

// Query.MatchIn values; empty means matchInName.
const (
	matchInName      = "name"
	matchInSignature = "signature"
	matchInAll       = "all"
)

// minTrigramRunes is the shortest substring the trigram tokenizer indexes.
const minTrigramRunes = 3

var queryKinds = map[string]bool{
	queryKindDef: true, kindFn: true, kindMethod: true, kindType: true,
	kindConst: true, kindVar: true, kindMacro: true, kindTest: true,
}

// queryColumns is the select list shared by both query shapes; scanRow reads
// it in this order.
const queryColumns = `s.tier, s.kind, s.name, s.qname, s.sig, s.start_line, s.end_line, s.meta, wf.path`

// search returns q's Tier 1 and Tier 2 definitions in the worktree mapping
// ref names, with exact counts and Go-side paging. It returns
// errWorktreeChanged, and no rows, when the store no longer holds that
// mapping state.
func search(ctx context.Context, db *sql.DB, ref worktreeRef, q Query) (Result, error) {
	return searchCapped(ctx, db, ref, q, RowCap)
}

// searchCapped is search with an explicit scoped-row cap. The cap counts rows
// that pass q.Include, before RE2 filtering, in the query's stable order.
func searchCapped(ctx context.Context, db *sql.DB, ref worktreeRef, q Query, rowCap int) (Result, error) {
	pg, err := runQuery(ctx, db, ref, q, rowCap)
	if err != nil {
		return Result{}, err
	}
	return pg.result(), nil
}

// runQuery streams q's scoped rows through a pager and returns it.
func runQuery(ctx context.Context, db *sql.DB, ref worktreeRef, q Query, rowCap int) (*pager, error) {
	plan, err := compileQuery(q)
	if err != nil {
		return nil, err
	}
	// One deferred read transaction gives every statement the same WAL
	// snapshot, so the per-tier scans count and page one consistent state.
	// It never takes the write lock. The worktree check is its first read,
	// so the rows come from exactly the mapping state it validated.
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("wscodeindex: query connection: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN DEFERRED`); err != nil {
		return nil, fmt.Errorf("wscodeindex: query snapshot: %w", err)
	}
	defer conn.ExecContext(context.Background(), `ROLLBACK`)
	if err := checkWorktree(ctx, conn, ref); err != nil {
		return nil, err
	}
	pg := &pager{plan: plan, include: q.Include, rowCap: rowCap}
	if err := pg.run(ctx, conn, ref.id); err != nil {
		return nil, err
	}
	return pg, nil
}

// run feeds the pager every scoped statement in result order until the
// row cap is reached or the rowset ends.
//
// The FTS path needs a sort (its order keys are computed per match), so each
// statement is a bounded top-N window of rowCap+1 rows: SQLite never sorts
// more than that. A window that fills while Include excluded some of its rows
// cannot prove the cap, so the next window continues strictly after the last
// row's ftsKey in the same read snapshot. No
// row is read twice or skipped, and only rows passing Include count toward
// the cap. Each window re-enumerates the trigram matches but holds at most
// rowCap+1 rows, and a window only follows one that returned rowCap+1 rows,
// so a query costs at most 1 + fetched/(rowCap+1) bounded passes.
func (pg *pager) run(ctx context.Context, conn *sql.Conn, worktreeID int64) error {
	p := pg.plan
	if p.ftsMatch == "" {
		for _, stmt := range p.scanStatements(worktreeID) {
			if _, err := pg.consume(ctx, conn, stmt); err != nil {
				return err
			}
			if pg.capped {
				return nil
			}
		}
		return nil
	}
	window := pg.rowCap + 1
	var after *ftsKey
	for {
		n, err := pg.consume(ctx, conn, p.ftsStatement(worktreeID, window, after))
		if err != nil {
			return err
		}
		if pg.capped || n < window {
			return nil
		}
		last := pg.last
		after = &last
	}
}

// queryPlan is a validated query: its RE2 matcher, the trigram prefilter
// when one is safe, and the paging window.
type queryPlan struct {
	re        *regexp.Regexp
	matchIn   string
	kinds     []string // nil selects every kind
	ftsMatch  string   // empty selects the worktree-scoped scan
	exact     string   // literal for counts.exact; empty when the pattern is not one
	exactFold bool
	offset    int
	limit     int
}

func compileQuery(q Query) (*queryPlan, error) {
	p := &queryPlan{matchIn: q.MatchIn, offset: q.Offset, limit: q.Limit}
	switch p.matchIn {
	case "":
		p.matchIn = matchInName
	case matchInName, matchInSignature, matchInAll:
	default:
		return nil, fmt.Errorf("wscodeindex: match_in %q is not one of name, signature, all", q.MatchIn)
	}
	if p.offset < 0 {
		return nil, fmt.Errorf("wscodeindex: negative offset %d", q.Offset)
	}
	if p.limit <= 0 {
		p.limit = defaultQueryLimit
	}
	all := len(q.Kinds) == 0
	seen := map[string]bool{}
	for _, k := range q.Kinds {
		if !queryKinds[k] {
			return nil, fmt.Errorf("wscodeindex: unknown kind %q", k)
		}
		if k == queryKindDef {
			all = true
		}
		if !seen[k] {
			seen[k] = true
			p.kinds = append(p.kinds, k)
		}
	}
	if all {
		p.kinds = nil
	}
	expr := q.Pattern
	if q.Literal {
		expr = regexp.QuoteMeta(expr)
	}
	if q.CaseInsensitive {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, fmt.Errorf("wscodeindex: pattern: %w", err)
	}
	p.re = re
	// regexp.Compile parses with syntax.Perl; the same tree yields the
	// literals every match must contain.
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return nil, fmt.Errorf("wscodeindex: pattern: %w", err)
	}
	if tree.Op == syntax.OpLiteral {
		p.exact, p.exactFold = string(tree.Rune), tree.Flags&syntax.FoldCase != 0
	}
	p.ftsMatch = ftsExpression(requiredLiterals(tree), p.matchIn)
	return p, nil
}

// requiredLiterals returns substrings that every match of re contains, each
// at least minTrigramRunes long and made only of runes the trigram index
// folds no differently from RE2, so the prefilter never drops a match.
func requiredLiterals(re *syntax.Regexp) []string {
	var out []string
	collectLiterals(re, &out)
	return out
}

func collectLiterals(re *syntax.Regexp, out *[]string) {
	switch re.Op {
	case syntax.OpLiteral:
		appendSafeRuns(re.Rune, re.Flags&syntax.FoldCase != 0, nil, out)
	case syntax.OpCapture, syntax.OpPlus:
		collectLiterals(re.Sub[0], out)
	case syntax.OpRepeat:
		if re.Min >= 1 {
			collectLiterals(re.Sub[0], out)
		}
	case syntax.OpConcat:
		// Adjacent literal nodes (which may differ in case folding) form one
		// contiguous required run; any other node breaks it.
		var run []rune
		var fold []bool
		for _, sub := range re.Sub {
			if sub.Op == syntax.OpLiteral {
				for _, r := range sub.Rune {
					run = append(run, r)
					fold = append(fold, sub.Flags&syntax.FoldCase != 0)
				}
				continue
			}
			appendSafeRuns(run, false, fold, out)
			run, fold = run[:0], fold[:0]
			collectLiterals(sub, out)
		}
		appendSafeRuns(run, false, fold, out)
	}
	// Alternation, optional and star nodes, classes, and assertions
	// contribute nothing required.
}

// appendSafeRuns appends each maximal trigram-safe run of at least
// minTrigramRunes runes. fold gives per-rune folding; when nil, foldAll
// applies to every rune.
func appendSafeRuns(runes []rune, foldAll bool, fold []bool, out *[]string) {
	start := 0
	flush := func(end int) {
		if end-start >= minTrigramRunes {
			*out = append(*out, string(runes[start:end]))
		}
	}
	for i, r := range runes {
		f := foldAll
		if fold != nil {
			f = fold[i]
		}
		if !trigramSafe(r, f) {
			flush(i)
			start = i + 1
		}
	}
	flush(len(runes))
}

// trigramSafe reports whether the case-insensitive trigram index matches
// every rune RE2 accepts for r. Without folding RE2 accepts r alone, and the
// index folds identical text identically. With folding RE2 accepts r's whole
// simple-fold orbit; the index folds ASCII exactly, so only caseless runes and
// all-ASCII orbits qualify (k and s are excluded: their orbits include U+212A
// KELVIN SIGN and U+017F LATIN SMALL LETTER LONG S). NUL and U+FFFD, which RE2
// also matches against invalid UTF-8 bytes, are never safe.
func trigramSafe(r rune, fold bool) bool {
	if r == 0 || r == utf8.RuneError {
		return false
	}
	if !fold {
		return true
	}
	ascii := r < utf8.RuneSelf
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f >= utf8.RuneSelf || !ascii {
			return false
		}
	}
	return true
}

// ftsExpression builds the FTS5 MATCH string requiring every literal as a
// quoted trigram phrase in the columns matchIn searches. It returns "" when
// there is nothing to require.
func ftsExpression(literals []string, matchIn string) string {
	if len(literals) == 0 {
		return ""
	}
	phrases := make([]string, len(literals))
	for i, lit := range literals {
		phrases[i] = `"` + strings.ReplaceAll(lit, `"`, `""`) + `"`
	}
	expr := "(" + strings.Join(phrases, " AND ") + ")"
	switch matchIn {
	case matchInName:
		return "{name qname} : " + expr
	case matchInSignature:
		return "sig : " + expr
	}
	return expr
}

type queryStatement struct {
	sql  string
	args []any
	// keyed statements also select the exact, prefix, and name-length keys
	// and s.id after queryColumns, so the pager can record the row's ftsKey.
	keyed bool
}

// ftsKey is a row's position in the FTS order; it is unique per row because
// a worktree maps each path once and s.id names one symbol. exact and prefix
// are 0 for a match and 1 otherwise; they are order keys only when the plan
// has an exact literal.
type ftsKey struct {
	tier    int
	exact   int
	prefix  int
	nameLen int
	path    string
	start   int
	id      int64
}

// sqlExpr is an SQL fragment with its positional arguments in text order.
type sqlExpr struct {
	sql  string
	args []any
}

// orderKeys returns the exact-leaf and prefix key expressions of the FTS
// order, each 0 for a matching row and 1 otherwise, and whether they order
// at all. They exist only when the plan has an exact literal, so a regex or
// multi-literal plan never picks an arbitrary literal as its reference.
//
// The comparisons are GLOB patterns whose every rune is a literal or a
// character class of its simple-fold orbit under the plan's fold mode, so they
// agree with exactLeaf (strings.EqualFold or ==) without SQLite's ASCII-only
// case folding and without any user rune acting as a wildcard. The exact key
// is true exactly when exactLeaf holds for name or qname (see
// exactLeafGlobForms); the prefix key is true when name or qname starts with
// the literal. A literal containing NUL, which GLOB cannot express, matches
// no row.
func (p *queryPlan) orderKeys() (exact, prefix sqlExpr, ok bool) {
	if p.exact == "" {
		return sqlExpr{}, sqlExpr{}, false
	}
	lit, valid := globLiteral(p.exact, p.exactFold)
	if !valid {
		return sqlExpr{sql: "1"}, sqlExpr{sql: "1"}, true
	}
	key := func(patterns []string) sqlExpr {
		if len(patterns) == 0 {
			return sqlExpr{sql: "1"}
		}
		var conds []string
		var args []any
		for _, col := range []string{"s.name", "s.qname"} {
			for _, pat := range patterns {
				conds = append(conds, col+" GLOB ?")
				args = append(args, pat)
			}
		}
		return sqlExpr{sql: "(CASE WHEN " + strings.Join(conds, " OR ") + " THEN 0 ELSE 1 END)", args: args}
	}
	var leaf []string
	for _, form := range exactLeafGlobForms(p.exact) {
		leaf = append(leaf, form+lit)
	}
	return key(leaf), key([]string{lit + "*"}), true
}

// exactLeafGlobForms returns the GLOB prefixes F for which s GLOB F+e holds
// exactly when leafName(s) equals e (rune-wise under folding; ':' and '.'
// have no fold partners, so the structure is fold-independent):
//   - "": s is e itself, when leafName(e) == e;
//   - "*::": the last "::" precedes e, when e has no "::", does not start
//     with ':', and has no '.' before its last byte;
//   - "*.": the last '.' precedes e, when e has no '.' and either no "::" or
//     ends with "::" (then leafName skips the trailing "::").
func exactLeafGlobForms(e string) []string {
	var forms []string
	if leafName(e) == e {
		forms = append(forms, "")
	}
	dot := strings.LastIndexByte(e, '.')
	colons := strings.Contains(e, "::")
	if !colons && !strings.HasPrefix(e, ":") && (dot < 0 || dot == len(e)-1) {
		forms = append(forms, "*::")
	}
	if dot < 0 && (!colons || strings.HasSuffix(e, "::")) {
		forms = append(forms, "*.")
	}
	return forms
}

// globLiteral returns a GLOB pattern matching exactly s, rune by rune: each
// rune with a simple-fold orbit becomes a class of the orbit when fold is set,
// and the GLOB metacharacters * ? [ become one-rune classes. Fold orbits hold
// only cased letters, so no class contains ] ^ or -. It reports false for a
// NUL rune, which ends a GLOB pattern.
func globLiteral(s string, fold bool) (string, bool) {
	var b strings.Builder
	for _, r := range s {
		if r == 0 {
			return "", false
		}
		if fold && unicode.SimpleFold(r) != r {
			b.WriteByte('[')
			b.WriteRune(r)
			for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
				b.WriteRune(f)
			}
			b.WriteByte(']')
			continue
		}
		switch r {
		case '*', '?', '[':
			b.WriteByte('[')
			b.WriteRune(r)
			b.WriteByte(']')
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), true
}

func (p *queryPlan) kindFilter() (string, []any) {
	if len(p.kinds) == 0 {
		return "", nil
	}
	args := make([]any, len(p.kinds))
	for i, k := range p.kinds {
		args[i] = k
	}
	return " AND s.kind IN (?" + strings.Repeat(", ?", len(p.kinds)-1) + ")", args
}

// ftsStatement returns one bounded window of the FTS path in result order:
// at most window rows, strictly after after when it is set. The order is
// s.tier, then (only with an exact literal) the exact-leaf and prefix keys,
// then length(s.name), wf.path, s.start_line, s.id; every key is cheap and
// deterministic, and the keyset predicate compares exactly that tuple. It
// drives from symbols_fts through CROSS JOINs, so the planner cannot start
// from worktree_files, and LIMIT keeps the sort a top-N of window rows. It
// never uses OFFSET; the keyset predicate resumes the order instead.
func (p *queryPlan) ftsStatement(worktreeID int64, window int, after *ftsKey) queryStatement {
	kindSQL, kindArgs := p.kindFilter()
	exact, prefix, ordered := p.orderKeys()
	selectKeys := "1 AS exact_key, 1 AS prefix_key"
	orderKeys := "s.tier, name_len, wf.path, s.start_line, s.id"
	var args []any
	if ordered {
		selectKeys = exact.sql + " AS exact_key, " + prefix.sql + " AS prefix_key"
		orderKeys = "s.tier, exact_key, prefix_key, name_len, wf.path, s.start_line, s.id"
		args = append(append(args, exact.args...), prefix.args...)
	}
	args = append(args, worktreeID, p.ftsMatch, len(parserVersionPrefix), parserVersionPrefix)
	args = append(args, kindArgs...)
	afterSQL := ""
	if after != nil {
		if ordered {
			afterSQL = `
  AND (s.tier, ` + exact.sql + `, ` + prefix.sql + `, length(s.name), wf.path, s.start_line, s.id) > (?, ?, ?, ?, ?, ?, ?)`
			args = append(append(args, exact.args...), prefix.args...)
			args = append(args, after.tier, after.exact, after.prefix, after.nameLen, after.path, after.start, after.id)
		} else {
			afterSQL = `
  AND (s.tier, length(s.name), wf.path, s.start_line, s.id) > (?, ?, ?, ?, ?)`
			args = append(args, after.tier, after.nameLen, after.path, after.start, after.id)
		}
	}
	args = append(args, window)
	return queryStatement{keyed: true, args: args, sql: `SELECT ` + queryColumns + `, ` + selectKeys + `, length(s.name) AS name_len, s.id
FROM symbols_fts
CROSS JOIN symbols s ON s.id = symbols_fts.rowid
CROSS JOIN worktree_files wf
  ON wf.blob_oid = s.blob_oid AND wf.parser_version = s.parser_version AND wf.worktree_id = ?
WHERE symbols_fts MATCH ?
  AND substr(s.parser_version, 1, ?) = ?` + kindSQL + afterSQL + `
ORDER BY ` + orderKeys + `
LIMIT ?`}
}

// scanStatements returns the worktree-scoped scan used without a safe
// literal: once per tier, each streaming in (path, start_line, id) order
// without a sort, so the pager's cap stops it without OFFSET or LIMIT.
func (p *queryPlan) scanStatements(worktreeID int64) []queryStatement {
	kindSQL, kindArgs := p.kindFilter()
	out := make([]queryStatement, 0, 2)
	for _, tier := range []int{tierConfirmed, tierCandidate} {
		args := append([]any{tier, worktreeID, len(parserVersionPrefix), parserVersionPrefix}, kindArgs...)
		out = append(out, queryStatement{sql: `SELECT ` + queryColumns + `
FROM worktree_files wf
CROSS JOIN symbols s
  ON s.blob_oid = wf.blob_oid AND s.parser_version = wf.parser_version AND s.tier = ?
WHERE wf.worktree_id = ?
  AND substr(wf.parser_version, 1, ?) = ?` + kindSQL + `
ORDER BY wf.path, s.start_line, s.id`, args: args})
	}
	return out
}

// pager streams scoped rows: Include, the row cap, RE2, counts, and the page
// window all run in Go so page boundaries and counts are exact.
type pager struct {
	plan    *queryPlan
	include func(string) bool
	rowCap  int
	scoped  int
	matched int
	capped  bool
	res     Result
	// fetched counts rows read from SQL and queries the statements run.
	fetched, queries int
	// last is the key of the last row a keyed statement returned.
	last ftsKey
}

// consume reads stmt's rows into the pager and returns how many it read.
func (pg *pager) consume(ctx context.Context, conn *sql.Conn, stmt queryStatement) (int, error) {
	pg.queries++
	rows, err := conn.QueryContext(ctx, stmt.sql, stmt.args...)
	if err != nil {
		return 0, fmt.Errorf("wscodeindex: query: %w", err)
	}
	defer rows.Close()
	var (
		tier, start, end       int
		kind, name, qname, sig sql.RawBytes
		meta                   sql.RawBytes
		path                   string
		exact, prefix, nameLen int
		id                     int64
	)
	dest := []any{&tier, &kind, &name, &qname, &sig, &start, &end, &meta, &path}
	if stmt.keyed {
		dest = append(dest, &exact, &prefix, &nameLen, &id)
	}
	p := pg.plan
	n := 0
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return n, fmt.Errorf("wscodeindex: query row: %w", err)
		}
		n++
		pg.fetched++
		if stmt.keyed {
			pg.last = ftsKey{tier: tier, exact: exact, prefix: prefix, nameLen: nameLen, path: path, start: start, id: id}
		}
		if pg.include != nil && !pg.include(path) {
			continue
		}
		pg.scoped++
		if pg.scoped > pg.rowCap {
			pg.capped = true
			break
		}
		if !p.matches(name, qname, sig) {
			continue
		}
		idx := pg.matched
		pg.matched++
		if tier == tierConfirmed {
			pg.res.Confirmed++
			if p.exact != "" && (p.exactLeaf(string(name)) || p.exactLeaf(string(qname))) {
				pg.res.Exact++
			}
		} else {
			pg.res.Candidates++
		}
		if idx < p.offset || idx >= p.offset+p.limit {
			continue
		}
		row := Row{Path: path, Symbol: Symbol{
			Kind: string(kind), Name: string(name), QName: string(qname), Sig: string(sig),
			Start: start, End: end, Tier: tier,
		}}
		if len(meta) > 0 {
			var m map[string]any
			if json.Unmarshal(meta, &m) == nil && len(m) > 0 {
				row.Meta = m
			}
		}
		pg.res.Rows = append(pg.res.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return n, fmt.Errorf("wscodeindex: query rows: %w", err)
	}
	return n, nil
}

func (p *queryPlan) matches(name, qname, sig []byte) bool {
	switch p.matchIn {
	case matchInSignature:
		return p.re.Match(sig)
	case matchInAll:
		return p.re.Match(name) || p.re.Match(qname) || p.re.Match(sig)
	}
	return p.re.Match(name) || p.re.Match(qname)
}

func (p *queryPlan) exactLeaf(s string) bool {
	leaf := leafName(s)
	if p.exactFold {
		return strings.EqualFold(leaf, p.exact)
	}
	return leaf == p.exact
}

func (pg *pager) result() Result {
	res := pg.res
	if end := pg.plan.offset + pg.plan.limit; pg.matched > end {
		res.NextOffset = end
	}
	if pg.capped {
		res.Notes = append(res.Notes, fmt.Sprintf(
			"scoped row cap %d reached: counts and pages are lower bounds; narrow pattern, path, or glob", pg.rowCap))
	}
	return res
}
