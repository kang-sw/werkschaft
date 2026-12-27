package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsdo"
)

// fsSymbolRow builds one page row.
func fsSymbolRow(path, kind, name, qname, sig string, start, end, tier int, meta map[string]any) wscodeindex.Row {
	return wscodeindex.Row{Path: path, Symbol: wscodeindex.Symbol{
		Kind: kind, Name: name, QName: qname, Sig: sig, Start: start, End: end, Tier: tier, Meta: meta,
	}}
}

// fsSymbolMixedPage has two confirmed groups, a candidate and a text hit.
func fsSymbolMixedPage() fsSymbolPage {
	return fsSymbolPage{
		Query: wscodeindex.Query{Pattern: "Close", Kinds: []string{"fn", "method"}, Limit: 20},
		Result: wscodeindex.Result{
			Rows: []wscodeindex.Row{
				fsSymbolRow("a/s.go", "method", "Close", "S::Close", "func (s *S) Close() error", 10, 14, 1, map[string]any{"doc_lines": float64(2)}),
				fsSymbolRow("a/s.go", "method", "CloseAll", "S::CloseAll", "func (s *S) CloseAll()", 16, 20, 1, nil),
				fsSymbolRow("web/shape.ts", "method", "close", "Shape::close", "close(): void", 3, 3, 1, map[string]any{"decl": true}),
				fsSymbolRow("web/shape.ts", "fn", "closeAll", "closeAll", "function closeAll()", 9, 12, 1, nil),
				fsSymbolRow("cc/db.cc", "method", "Close", "DB::Close", "Status DB::Close()", 5, 9, 2, nil),
				fsSymbolRow("notes.txt", "", "", "", "call Close() here", 7, 7, 3, nil),
			},
			Confirmed: 4, Exact: 1, Candidates: 1,
		},
		TextCount: 3, TextCounted: true,
	}
}

// fsSymbolDegradedPage is a partial page whose text tier was skipped.
func fsSymbolDegradedPage() fsSymbolPage {
	return fsSymbolPage{
		Query: wscodeindex.Query{Pattern: "Run", Kinds: []string{"def"}, MatchIn: "all", Limit: 2},
		Result: wscodeindex.Result{
			Rows: []wscodeindex.Row{
				fsSymbolRow("m.py", "fn", "run", "run", "def run()", 1, 4, 1, nil),
				fsSymbolRow("m.py", "fn", "rerun", "rerun", "def rerun()", 6, 8, 1, nil),
			},
			Confirmed: 5, Exact: 1, Candidates: 3, NextOffset: 2,
			Status: "partial", Notes: []string{"grammar python skipped"},
		},
		TextCounted: false,
	}
}

func fsSymbolDirect() fsLimits { return fsLimits{} }

func fsSymbolInDo(maxBytes int) fsLimits {
	return fsLimits{inDo: true, budget: wsdo.CallBudget{MaxPayloadBytes: maxBytes}}
}

func mustFormatFSSymbol(t *testing.T, page fsSymbolPage, jsonFormat bool, lim fsLimits) string {
	t.Helper()
	out, err := formatFSSymbolPage(page, jsonFormat, lim)
	if err != nil {
		t.Fatalf("formatFSSymbolPage: %v", err)
	}
	return out
}

// fsSymbolFrontmatter returns the frontmatter lines between the delimiters
// and the body lines after them, failing unless exactly two "---" lines
// open the reply.
func fsSymbolFrontmatter(t *testing.T, text string) ([]string, []string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	var delims []int
	for i, line := range lines {
		if line == "---" {
			delims = append(delims, i)
		}
	}
	if len(delims) != 2 || delims[0] != 0 {
		t.Fatalf("frontmatter delimiters at %v:\n%s", delims, text)
	}
	return lines[1:delims[1]], lines[delims[1]+1:]
}

func fsSymbolField(t *testing.T, front []string, key string) string {
	t.Helper()
	for _, line := range front {
		if v, ok := strings.CutPrefix(line, key+": "); ok {
			return v
		}
	}
	return ""
}

func TestFSSymbolFormatTextGrouped(t *testing.T) {
	t.Parallel()
	got := mustFormatFSSymbol(t, fsSymbolMixedPage(), false, fsSymbolDirect())
	want := `---
query: "Close"
kind: [fn, method]
counts: {confirmed: 4, exact: 1, candidates: 1, text: 3}
showing: "1..6 (confirmed, possible, text)"
tip: "body: fs.read(path, offset: start-1, limit: end-start+1); raw text: fs.grep"
---
@a/s.go
  10-14  S:: func (s *S) Close() error  [doc:2L]
  16-20  -:: func (s *S) CloseAll()
@web/shape.ts
  3-3  Shape::close(): void  [decl]
  9-12  function closeAll()
-- possible --
@cc/db.cc
  5-9  Status DB::Close()
-- text --
@notes.txt
  7: call Close() here
+0 possible / +2 text
`
	if got != want {
		t.Fatalf("text reply:\n%s\nwant:\n%s", got, want)
	}
	// ws/do renders the same reply when it fits.
	if do := mustFormatFSSymbol(t, fsSymbolMixedPage(), false, fsSymbolInDo(0)); do != want {
		t.Fatalf("ws/do text reply:\n%s", do)
	}
}

func TestFSSymbolFormatTextContinuationAcrossGroups(t *testing.T) {
	t.Parallel()
	page := fsSymbolPage{
		Query: wscodeindex.Query{Pattern: "area", Kinds: []string{"method"}, Offset: 3, Limit: 4},
		Result: wscodeindex.Result{
			Rows: []wscodeindex.Row{
				fsSymbolRow("a.ts", "method", "area", "Shape::area", "area(): number", 3, 3, 1, nil),
				fsSymbolRow("a.ts", "method", "perimeter", "Shape::perimeter", "perimeter(): number", 4, 4, 1, nil),
				fsSymbolRow("b.ts", "method", "area", "Shape::area", "area(): number", 3, 3, 1, nil),
				fsSymbolRow("b.ts", "method", "area", "Circle::area", "area(): number", 8, 8, 1, nil),
			},
			Confirmed: 9, Candidates: 2, NextOffset: 7,
		},
		TextCounted: false,
	}
	front, body := fsSymbolFrontmatter(t, mustFormatFSSymbol(t, page, false, fsSymbolDirect()))
	wantBody := []string{
		"@a.ts",
		"  3-3  Shape::area(): number",
		"  4-4  -::perimeter(): number",
		// A new group restates its owner.
		"@b.ts",
		"  3-3  Shape::area(): number",
		"  8-8  Circle::area(): number",
		"+2 possible / text not counted",
	}
	if strings.Join(body, "\n") != strings.Join(wantBody, "\n") {
		t.Fatalf("body:\n%s", strings.Join(body, "\n"))
	}
	if got := fsSymbolField(t, front, "showing"); got != `"4..7 (confirmed)"` {
		t.Fatalf("showing = %s", got)
	}
	if got := fsSymbolField(t, front, "next_offset"); got != "7" {
		t.Fatalf("next_offset = %s", got)
	}
}

func TestFSSymbolFormatTextDegradedNotCounted(t *testing.T) {
	t.Parallel()
	front, body := fsSymbolFrontmatter(t, mustFormatFSSymbol(t, fsSymbolDegradedPage(), false, fsSymbolDirect()))
	for key, want := range map[string]string{
		"match_in":     "all",
		"counts":       "{confirmed: 5, exact: 1, candidates: 3, text: not_counted}",
		"showing":      `"1..2 (confirmed)"`,
		"next_offset":  "2",
		"index_status": "partial",
	} {
		if got := fsSymbolField(t, front, key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	joined := strings.Join(front, "\n")
	if !strings.Contains(joined, "notes:\n  - \"code index partial: definitions may be missing; text matches are the fallback\"\n  - \"grammar python skipped\"") {
		t.Errorf("notes:\n%s", joined)
	}
	if last := body[len(body)-1]; last != "+3 possible / text not counted" {
		t.Errorf("footer = %q", last)
	}

	// An undegraded page has no index_status line, and an empty page still
	// shows the footer.
	empty := fsSymbolPage{Query: wscodeindex.Query{Pattern: "zz", Kinds: []string{"fn"}}, TextCounted: true}
	front, body = fsSymbolFrontmatter(t, mustFormatFSSymbol(t, empty, false, fsSymbolDirect()))
	if fsSymbolField(t, front, "index_status") != "" || fsSymbolField(t, front, "next_offset") != "" ||
		fsSymbolField(t, front, "showing") != `"none"` || strings.Contains(strings.Join(front, "\n"), "notes:") {
		t.Errorf("empty frontmatter:\n%s", strings.Join(front, "\n"))
	}
	if strings.Join(body, "\n") != "no matches.\n+0 possible / +0 text" {
		t.Errorf("empty body:\n%s", strings.Join(body, "\n"))
	}
}

func TestFSSymbolFormatTextUntrustedInput(t *testing.T) {
	t.Parallel()
	query := "\"\n---\nkind: [evil]\u2028#"
	page := fsSymbolPage{
		Query: wscodeindex.Query{Pattern: query, Kinds: []string{"fn", "x\ny"}, MatchIn: "a\nb"},
		Result: wscodeindex.Result{
			Rows: []wscodeindex.Row{
				fsSymbolRow("x\n---\n@evil", "fn", "f", "f", "func f()\n@inj\r\nb\u2028c\u202e\x00", 1, 2, 1,
					map[string]any{"k\n@m": "v\n@n", "decl": true}),
				fsSymbolRow(" lead.go", "fn", "g", "g", "", 3, 3, 1, nil),
				fsSymbolRow("t.txt", "", "", "", "\xff\x1b[31mred", 9, 9, 3, nil),
			},
			Confirmed: 2,
			Status:    "partial",
			Notes:     []string{"note\n---\n@note"},
		},
		TextCount: 1, TextCounted: true,
	}
	for _, lim := range []fsLimits{fsSymbolDirect(), fsSymbolInDo(0)} {
		text := mustFormatFSSymbol(t, page, false, lim)
		front, body := fsSymbolFrontmatter(t, text)
		if got, err := strconv.Unquote(fsSymbolField(t, front, "query")); err != nil || got != query {
			t.Fatalf("query round trip = %q, %v", got, err)
		}
		for _, line := range front {
			if !regexp.MustCompile(`^([a-z_]+: |notes:$|  - ")`).MatchString(line) {
				t.Errorf("frontmatter line %q", line)
			}
		}
		for _, line := range body {
			if !regexp.MustCompile(`^(@|  \d+(-\d+  |: )|-- (possible|text) --$|\+\d+ possible / )`).MatchString(line) {
				t.Errorf("body line %q", line)
			}
			if strings.ContainsAny(line, "\r\x00\x1b\u2028\u202e") || !utf8.ValidString(line) {
				t.Errorf("unescaped control in %q", line)
			}
		}
		for _, want := range []string{`@"x\n---\n@evil"`, `@" lead.go"`, `  1-2  func f()\n@inj\r\nb\u2028c\u202e\x00  [decl k\n@m:v\n@n]`, `  3-3  g`, `  9: \xff\x1b[31mred`} {
			if !strings.Contains(text, want+"\n") {
				t.Errorf("missing %q in:\n%s", want, text)
			}
		}
	}
}

// fsSymbolManyPage has n confirmed rows named fnNNN over alternating paths.
func fsSymbolManyPage(n, offset, sigBytes int) fsSymbolPage {
	rows := make([]wscodeindex.Row, n)
	for i := range rows {
		name := fmt.Sprintf("fn%03d", i)
		sig := "func " + name + "(" + strings.Repeat("a", max(0, sigBytes-len(name)-7)) + ")"
		rows[i] = fsSymbolRow(fmt.Sprintf("pkg%d/file.go", i/3), "fn", name, name, sig, i+1, i+2, 1, nil)
	}
	return fsSymbolPage{
		Query:  wscodeindex.Query{Pattern: "fn", Kinds: []string{"fn"}, Offset: offset, Limit: n},
		Result: wscodeindex.Result{Rows: rows, Confirmed: offset + n + 50, Candidates: 4, NextOffset: offset + n},
	}
}

// fsSymbolCheckPrefix asserts the reply shows exactly rows 0..shown-1 in
// order and that next_offset and the truncation line resume at the first
// unshown row.
func fsSymbolCheckPrefix(t *testing.T, text string, page fsSymbolPage) int {
	t.Helper()
	front, body := fsSymbolFrontmatter(t, text)
	shown := 0
	for _, line := range body {
		if strings.HasPrefix(line, "  ") {
			want := fmt.Sprintf("  %d-%d  func fn%03d(", shown+1, shown+2, shown)
			if !strings.HasPrefix(line, want) {
				t.Fatalf("row %d = %q, want prefix %q", shown, line, want)
			}
			shown++
		}
	}
	if shown == 0 {
		t.Fatalf("no row shown:\n%s", text)
	}
	offset := page.Query.Offset
	next := offset + shown
	if got := fsSymbolField(t, front, "next_offset"); got != strconv.Itoa(next) {
		t.Fatalf("next_offset = %s, want %d", got, next)
	}
	if got := fsSymbolField(t, front, "showing"); got != fmt.Sprintf(`"%d..%d (confirmed)"`, offset+1, offset+shown) {
		t.Fatalf("showing = %s", got)
	}
	if shown < len(page.Result.Rows) {
		trunc := fmt.Sprintf("[truncated at the 4096-byte reply budget after %d of %d rows; continue with offset=%d]", shown, len(page.Result.Rows), next)
		if body[len(body)-1] != trunc {
			t.Fatalf("last line = %q, want %q", body[len(body)-1], trunc)
		}
		if !strings.HasPrefix(body[len(body)-2], "+4 possible / text not counted") {
			t.Fatalf("footer = %q", body[len(body)-2])
		}
	}
	return shown
}

func TestFSSymbolFormatTextDirectBudget(t *testing.T) {
	t.Parallel()
	page := fsSymbolManyPage(300, 40, 100)
	text := mustFormatFSSymbol(t, page, false, fsSymbolDirect())
	if len(text) > fsResultBudget {
		t.Fatalf("reply is %d bytes", len(text))
	}
	shown := fsSymbolCheckPrefix(t, text, page)
	if shown >= 300 || shown < 10 {
		t.Fatalf("shown = %d", shown)
	}
	// The next page from next_offset starts at the first unshown row.
	rest := fsSymbolManyPage(300, 40, 100)
	rest.Query.Offset = 40 + shown
	rest.Result.Rows = rest.Result.Rows[shown:]
	if _, body := fsSymbolFrontmatter(t, mustFormatFSSymbol(t, rest, false, fsSymbolDirect())); !strings.HasPrefix(body[1], fmt.Sprintf("  %d-%d  func fn%03d(", shown+1, shown+2, shown)) {
		t.Fatalf("next page starts %q", body[1])
	}

	// ws/do lifts the budget and shows every row.
	do := mustFormatFSSymbol(t, page, false, fsSymbolInDo(0))
	if got := fsSymbolCheckPrefix(t, do, page); got != 300 || strings.Contains(do, "[truncated") {
		t.Fatalf("ws/do shown = %d", got)
	}
}

func TestFSSymbolFormatTextHugeLinesProgress(t *testing.T) {
	t.Parallel()
	page := fsSymbolManyPage(3, 7, 100000)
	page.Query.Pattern = strings.Repeat("\x01q", 5000)
	page.Query.Kinds = nil
	for i := 0; i < 12; i++ {
		page.Query.Kinds = append(page.Query.Kinds, strings.Repeat("\u2028", 40))
	}
	page.Query.MatchIn = strings.Repeat("m", 500)
	page.Result.Status = strings.Repeat("s", 500)
	for i := 0; i < 50; i++ {
		page.Result.Notes = append(page.Result.Notes, strings.Repeat("n\n", 500))
	}
	long := strings.Repeat("d/", 1500) + "f.go"
	for i := range page.Result.Rows {
		page.Result.Rows[i].Path = long + strconv.Itoa(i)
		page.Result.Rows[i].Meta = map[string]any{strings.Repeat("k", 300): strings.Repeat("v", 300)}
	}
	text := mustFormatFSSymbol(t, page, false, fsSymbolDirect())
	if len(text) > fsResultBudget {
		t.Fatalf("reply is %d bytes", len(text))
	}
	if shown := fsSymbolCheckPrefix(t, text, page); shown < 1 {
		t.Fatalf("no progress")
	}
	if !strings.Contains(text, "more notes; use format: \\\"json\\\"") || !strings.Contains(text, "line cut at") {
		t.Fatalf("missing cut markers:\n%s", text)
	}
}

// fsSymbolJSONReply decodes a JSON reply and its raw top-level keys.
func fsSymbolJSONReply(t *testing.T, text string) (fsSymbolJSONResult, map[string]json.RawMessage) {
	t.Helper()
	var res fsSymbolJSONResult
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &res); err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		t.Fatal(err)
	}
	return res, raw
}

func TestFSSymbolFormatJSONInterned(t *testing.T) {
	t.Parallel()
	text := mustFormatFSSymbol(t, fsSymbolMixedPage(), true, fsSymbolDirect())
	_, raw := fsSymbolJSONReply(t, text)
	for key, want := range map[string]string{
		"counts":       `{"confirmed":4,"exact":1,"candidates":1,"text":3}`,
		"files":        `["a/s.go","web/shape.ts","cc/db.cc","notes.txt"]`,
		"cols":         `["fi","s","e","k","t","qname","sig"]`,
		"rows":         `[[0,10,14,"method",1,"S::Close","func (s *S) Close() error"],[0,16,20,"method",1,"S::CloseAll","func (s *S) CloseAll()"],[1,3,3,"method",1,"Shape::close","close(): void"],[1,9,12,"fn",1,"closeAll","function closeAll()"],[2,5,9,"method",2,"DB::Close","Status DB::Close()"],[3,7,7,"text",3,"","call Close() here"]]`,
		"meta":         `{"0":{"doc_lines":2},"2":{"decl":true}}`,
		"text_counted": `true`,
		"notes":        `[]`,
	} {
		if got := string(raw[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	for _, absent := range []string{"next_offset", "index_status"} {
		if _, ok := raw[absent]; ok {
			t.Errorf("%s present: %s", absent, text)
		}
	}
	if do := mustFormatFSSymbol(t, fsSymbolMixedPage(), true, fsSymbolInDo(0)); do != text {
		t.Errorf("ws/do JSON differs:\n%s", do)
	}

	// Skipped text tier: no counts.text, text_counted false, status and
	// notes present.
	_, raw = fsSymbolJSONReply(t, mustFormatFSSymbol(t, fsSymbolDegradedPage(), true, fsSymbolDirect()))
	for key, want := range map[string]string{
		"counts":       `{"confirmed":5,"exact":1,"candidates":3}`,
		"next_offset":  `2`,
		"text_counted": `false`,
		"index_status": `"partial"`,
		"notes":        `["code index partial: definitions may be missing; text matches are the fallback","grammar python skipped"]`,
	} {
		if got := string(raw[key]); got != want {
			t.Errorf("degraded %s = %s, want %s", key, got, want)
		}
	}
	if _, ok := raw["meta"]; ok {
		t.Errorf("meta present without metadata")
	}

	// An empty page keeps arrays, never null.
	_, raw = fsSymbolJSONReply(t, mustFormatFSSymbol(t, fsSymbolPage{TextCounted: true}, true, fsSymbolDirect()))
	for key, want := range map[string]string{"files": `[]`, "rows": `[]`, "notes": `[]`, "counts": `{"confirmed":0,"exact":0,"candidates":0,"text":0}`} {
		if got := string(raw[key]); got != want {
			t.Errorf("empty %s = %s, want %s", key, got, want)
		}
	}
}

func TestFSSymbolFormatJSONFieldCuts(t *testing.T) {
	t.Parallel()
	page := fsSymbolManyPage(2, 0, 10000)
	res, _ := fsSymbolJSONReply(t, mustFormatFSSymbol(t, page, true, fsSymbolDirect()))
	sig, _ := res.Rows[0][6].(string)
	if len(sig) > fsSymbolJSONFieldBytes+64 || !strings.Contains(sig, "line cut at 4096 of 10000 bytes") ||
		len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "cut at 4096 bytes") {
		t.Fatalf("direct JSON cut: sig %d bytes, notes %v", len(sig), res.Notes)
	}
	res, _ = fsSymbolJSONReply(t, mustFormatFSSymbol(t, page, true, fsSymbolInDo(0)))
	if sig, _ := res.Rows[0][6].(string); sig != page.Result.Rows[0].Sig || len(res.Notes) != 0 {
		t.Fatalf("ws/do JSON cut: sig %d bytes, notes %v", len(sig), res.Notes)
	}
}

func TestFSSymbolFormatDoBudgetFailsClosed(t *testing.T) {
	t.Parallel()
	page := fsSymbolManyPage(10, 0, 500)
	for _, jsonFormat := range []bool{false, true} {
		out, err := formatFSSymbolPage(page, jsonFormat, fsSymbolInDo(2048))
		if out != "" || !errors.Is(err, wsdo.ErrPayloadCeiling) || !strings.Contains(err.Error(), "code.symbols") ||
			!strings.Contains(err.Error(), fsSymbolNarrowing) {
			t.Fatalf("json=%v over ceiling: %q, %v", jsonFormat, out, err)
		}
	}
	// Within the ceiling ws/do keeps huge lines whole.
	huge := fsSymbolManyPage(2, 0, 100000)
	text := mustFormatFSSymbol(t, huge, false, fsSymbolInDo(0))
	if !strings.Contains(text, huge.Result.Rows[1].Sig+"\n") || strings.Contains(text, "line cut") || strings.Contains(text, "[truncated") {
		t.Fatalf("ws/do text cut a line")
	}
}

// TestFSSymbolFormatCppMetaTags pins the C/C++ extractor's meta keys
// (macro_masked, guarded, template) in the text tag list and the JSON meta
// map.
func TestFSSymbolFormatCppMetaTags(t *testing.T) {
	t.Parallel()
	page := fsSymbolPage{
		Query: wscodeindex.Query{Pattern: "Init", Kinds: []string{"def"}, Limit: 20},
		Result: wscodeindex.Result{
			Rows: []wscodeindex.Row{
				fsSymbolRow("w.h", "fn", "InitLib", "InitLib", "MYLIB_API int __cdecl InitLib(void)", 6, 6, 1, map[string]any{"decl": true, "macro_masked": true}),
				fsSymbolRow("w.h", "fn", "InitGuard", "InitGuard", "int InitGuard()", 10, 10, 1, map[string]any{"guarded": true}),
				fsSymbolRow("w.h", "fn", "InitT", "InitT", "template <typename T> T InitT()", 12, 12, 1, map[string]any{"template": true}),
			},
			Confirmed: 3, Exact: 0,
		},
		TextCounted: true,
	}
	text := mustFormatFSSymbol(t, page, false, fsSymbolDirect())
	for _, want := range []string{
		"  6-6  MYLIB_API int __cdecl InitLib(void)  [decl macro_masked]\n",
		"  10-10  int InitGuard()  [guarded]\n",
		"  12-12  template <typename T> T InitT()  [template]\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text reply lacks %q:\n%s", want, text)
		}
	}
	_, raw := fsSymbolJSONReply(t, mustFormatFSSymbol(t, page, true, fsSymbolDirect()))
	if got, want := string(raw["meta"]), `{"0":{"decl":true,"macro_masked":true},"1":{"guarded":true},"2":{"template":true}}`; got != want {
		t.Errorf("meta = %s, want %s", got, want)
	}
}

func fsSymbolFieldsPage(pattern, fields string) fsSymbolPage {
	return fsSymbolPage{
		Query: wscodeindex.Query{Pattern: pattern, Kinds: []string{"type"}, Limit: 100},
		Result: wscodeindex.Result{
			Rows: []wscodeindex.Row{
				fsSymbolRow("a.go", "type", "S", "S", "type S struct", 3, 6, 1, map[string]any{"doc_lines": float64(2), "fields": fields}),
				fsSymbolRow("a.go", "type", "T", "T", "type T struct", 8, 9, 1, map[string]any{"fields": "a int"}),
			},
			Confirmed: 2,
		},
		TextCounted: true,
	}
}

func TestFSSymbolFormatFieldsPatternAndOutline(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("f int, ", 20) + "+3 more" // past the 64-byte tag cut

	text := mustFormatFSSymbol(t, fsSymbolFieldsPage("S", long), false, fsSymbolDirect())
	_, body := fsSymbolFrontmatter(t, text)
	want := []string{
		"@a.go",
		"  3-6  type S struct  [doc:2L]",
		"    fields: " + long,
		"  8-9  type T struct",
		"    fields: a int",
		"+0 possible / +0 text",
	}
	if strings.Join(body, "\n") != strings.Join(want, "\n") {
		t.Fatalf("pattern body:\n%s", strings.Join(body, "\n"))
	}
	for _, lim := range []fsLimits{fsSymbolDirect(), fsSymbolInDo(0)} {
		if out := mustFormatFSSymbol(t, fsSymbolFieldsPage("", long), false, lim); strings.Contains(out, "fields") {
			t.Fatalf("outline text kept fields:\n%s", out)
		}
	}

	out, _ := fsSymbolJSONReply(t, mustFormatFSSymbol(t, fsSymbolFieldsPage("S", long), true, fsSymbolDirect()))
	if out.Meta["0"]["fields"] != long || out.Meta["1"]["fields"] != "a int" {
		t.Fatalf("pattern meta = %v", out.Meta)
	}

	page := fsSymbolFieldsPage("", long)
	out, _ = fsSymbolJSONReply(t, mustFormatFSSymbol(t, page, true, fsSymbolDirect()))
	if len(out.Meta) != 1 || len(out.Meta["0"]) != 1 || out.Meta["0"]["doc_lines"] != float64(2) {
		t.Fatalf("outline meta = %v", out.Meta)
	}
	if page.Result.Rows[0].Meta["fields"] != long || page.Result.Rows[1].Meta["fields"] != "a int" {
		t.Fatalf("outline rendering mutated row meta: %v %v", page.Result.Rows[0].Meta, page.Result.Rows[1].Meta)
	}
	page.Result.Rows = page.Result.Rows[1:]
	_, raw := fsSymbolJSONReply(t, mustFormatFSSymbol(t, page, true, fsSymbolDirect()))
	if got, ok := raw["meta"]; ok {
		t.Fatalf("fields-only outline meta = %s", got)
	}
}

func TestFSSymbolFormatFieldsPagingKeepsRowWhole(t *testing.T) {
	t.Parallel()
	fields := strings.Repeat("x", 230)
	page := fsSymbolFieldsPage("S", fields)
	page.Result.Rows = nil
	for i := range 40 {
		page.Result.Rows = append(page.Result.Rows, fsSymbolRow("a.go", "type", "S", "S", fmt.Sprintf("type S%02d struct", i), i+1, i+1, 1, map[string]any{"fields": fields}))
	}
	page.Result.Confirmed = 40
	text := mustFormatFSSymbol(t, page, false, fsSymbolDirect())
	if len(text) > fsResultBudget {
		t.Fatalf("reply is %d bytes", len(text))
	}
	rows := strings.Count(text, " struct\n")
	if rows == 0 || rows == 40 || strings.Count(text, "    fields: "+fields+"\n") != rows {
		t.Fatalf("%d rows with split previews:\n%s", rows, text)
	}
	if !strings.Contains(text, fmt.Sprintf("continue with offset=%d]", rows)) {
		t.Fatalf("continuation:\n%s", text)
	}
}
