package mcp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// End-to-end code.symbols coverage through the real handler. Every
// fixture injects a manager whose grammar source is a local TLS server, so a
// missing grammar can never reach the network: an unexpected fetch fails the
// test instead.

// fsSymbolInjectManager makes fx serve kind mode from a manager that fetches
// grammars only through handler on a local TLS server. A nil handler fails
// the test on any fetch.
func fsSymbolInjectManager(t *testing.T, fx *fsFixture, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	if handler == nil {
		handler = func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("unexpected grammar fetch %s", r.URL.Path)
			http.Error(w, "no grammar fetch expected", http.StatusNotFound)
		}
	}
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	m := wscodeindex.NewManagerWithGrammarSource(srv.Client(), srv.URL+"/pack.tar.gz")
	// Cleanups run last-in first-out: the manager closes (canceling any
	// fetch) before the server closes.
	t.Cleanup(func() { _ = m.Close() })
	fx.s.codeIndexMu.Lock()
	fx.s.codeIndex, fx.s.codeIndexHosted = m, true
	fx.s.codeIndexMu.Unlock()
	return srv
}

// fsSymbolGoFixture is a parallel fixture with the local Go grammar and a
// no-fetch manager.
func fsSymbolGoFixture(t *testing.T) *fsFixture {
	t.Helper()
	fx := newParallelFSFixture(t, "codex")
	fsSymbolInjectManager(t, fx, nil)
	fsSymbolLocalGoGrammar(t, fx)
	return fx
}

func fsSymbolQ(pattern string, kv ...any) map[string]any {
	args := map[string]any{"path": ".", "pattern": pattern}
	for i := 0; i+1 < len(kv); i += 2 {
		args[kv[i].(string)] = kv[i+1]
	}
	return args
}

func fsSymbolRowQName(row []any) string { return row[5].(string) }

// fsSymbolDefNames lists the Tier 1 and 2 qnames of a page, sorted.
func fsSymbolDefNames(out fsSymbolJSONResult) []string {
	names := []string{}
	for _, row := range out.Rows {
		if fsSymbolRowTier(row) < 3 {
			names = append(names, fsSymbolRowQName(row))
		}
	}
	sort.Strings(names)
	return names
}

// fsSymbolRowKey identifies one combined row across pages.
func fsSymbolRowKey(out fsSymbolJSONResult, row []any) string {
	return fmt.Sprintf("t%d %s:%v %s", fsSymbolRowTier(row), fsSymbolRowFile(out, row), row[1], fsSymbolRowQName(row))
}

// fsSymbolSweep pages args with limit until next_offset is zero and returns
// every row key in combined order with the counts each page reported.
func fsSymbolSweep(t *testing.T, fx *fsFixture, args map[string]any, limit int) ([]string, []fsSymbolJSONResult) {
	t.Helper()
	var keys []string
	var pages []fsSymbolJSONResult
	for offset := 0; ; {
		page := map[string]any{"offset": offset, "limit": limit}
		for k, v := range args {
			page[k] = v
		}
		out := fsSymbolCall(t, fx, page)
		pages = append(pages, out)
		for _, row := range out.Rows {
			keys = append(keys, fsSymbolRowKey(out, row))
		}
		if out.NextOffset == 0 {
			return keys, pages
		}
		if out.NextOffset != offset+len(out.Rows) || len(pages) > 64 {
			t.Fatalf("page at %d: next_offset %d after %d rows: %+v", offset, out.NextOffset, len(out.Rows), out)
		}
		offset = out.NextOffset
	}
}

func TestFSSymbolKindAndMatchInSelectGroupA(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "w.go", `package w

type Widget struct{}

const WidgetMax = 3

var WidgetCount int

func NewWidget(size int64) *Widget { return nil }

func (w *Widget) Resize(size int64) {}

func TestWidget(t *testing.T) {}
`)
	fsSymbolCommit(t, fx.root)

	all := []string{"NewWidget", "TestWidget", "Widget", "Widget::Resize", "WidgetCount", "WidgetMax"}
	for _, tc := range []struct {
		name string
		args map[string]any
		want []string
	}{
		{"type", fsSymbolQ("Widget", "kind", "type"), []string{"Widget"}},
		{"def is every kind", fsSymbolQ("Widget", "kind", "def"), all},
		{"kind array", fsSymbolQ("Widget", "kind", []any{"const", "var"}), []string{"WidgetCount", "WidgetMax"}},
		{"fn excludes tests and methods", fsSymbolQ("Widget", "kind", "fn"), []string{"NewWidget"}},
		{"test", fsSymbolQ("Widget", "kind", "test"), []string{"TestWidget"}},
		{"method by qname", fsSymbolQ("Widget", "kind", "method"), []string{"Widget::Resize"}},
		{"no macros in Go", fsSymbolQ("Widget", "kind", "macro"), []string{}},
		{"name ignores signatures", fsSymbolQ("int64", "kind", "def"), []string{}},
		{"explicit name", fsSymbolQ("int64", "kind", "def", "match_in", "name"), []string{}},
		{"signature", fsSymbolQ("int64", "kind", "def", "match_in", "signature"), []string{"NewWidget", "Widget::Resize"}},
		{"signature only", fsSymbolQ("^Widget", "kind", "def", "match_in", "signature"), []string{}},
		{"all", fsSymbolQ("^Widget", "kind", "def", "match_in", "all"), []string{"Widget", "Widget::Resize", "WidgetCount", "WidgetMax"}},
		{"all adds signatures", fsSymbolQ(`\*Widget`, "kind", "fn", "match_in", "all"), []string{"NewWidget"}},
	} {
		out := fsSymbolCall(t, fx, tc.args)
		if got := fsSymbolDefNames(out); !slices.Equal(got, tc.want) || out.Counts.Confirmed != len(tc.want) || out.IndexStatus != "" {
			t.Errorf("%s: defs %q confirmed %d status %q; want %q", tc.name, got, out.Counts.Confirmed, out.IndexStatus, tc.want)
		}
		kinds, _ := tc.args["kind"].(string)
		for _, row := range out.Rows {
			if k := row[3].(string); fsSymbolRowTier(row) < 3 && kinds != "def" && kinds != "" && k != kinds {
				t.Errorf("%s: row kind %q", tc.name, k)
			}
		}
		// A healthy index with fewer definitions than the page still
		// counts text, so a name-only miss is never a silent zero.
		if len(tc.want) < fsSymbolDefaultLimit && (!out.TextCounted || out.Counts.Text == nil) {
			t.Errorf("%s: text not counted on a short page: %+v", tc.name, out)
		}
	}
	// (9123): a name miss on a healthy index answers no text from the
	// indexed file, but points to fs.grep for its raw text.
	out := fsSymbolCall(t, fx, fsSymbolQ("int64", "kind", "def"))
	if *out.Counts.Text != 0 || len(out.Rows) != 0 || !fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) {
		t.Fatalf("text fill for a name miss: %+v", out)
	}
}

func TestFSSymbolRE2PostFilterPagesExactly(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	// Every name holds the trigram literal "Get"; the anchor rejects the
	// ones between, so the SQL prefilter passes rows RE2 drops.
	mustWrite(t, fx.root, "g.go", `package g

func GetAlpha() {}
func forGetBeta() {}
func GetGamma() {}
func xGetDelta() {}
func GetEpsilon() {}
func targetGetZeta() {}
func GetEta() {}
`)
	fsSymbolCommit(t, fx.root)

	want := []string{"GetAlpha", "GetEpsilon", "GetEta", "GetGamma"}
	for _, tc := range []struct {
		name  string
		args  map[string]any
		limit int
	}{
		{"limit 1", fsSymbolQ("^Get[A-Z]", "kind", "fn"), 1},
		{"limit 3", fsSymbolQ("^Get[A-Z]", "kind", "fn"), 3},
		{"case folded", fsSymbolQ("^get[a-z]", "kind", "fn", "case_insensitive", true), 2},
	} {
		keys, pages := fsSymbolSweep(t, fx, tc.args, tc.limit)
		var got []string
		for _, k := range keys {
			got = append(got, k[strings.LastIndex(k, " ")+1:])
		}
		sort.Strings(got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: rows %q; want %q", tc.name, got, want)
		}
		for i, p := range pages {
			if p.Counts.Confirmed != 4 || p.Counts.Exact != 0 || p.Counts.Candidates != 0 {
				t.Fatalf("%s page %d counts %+v", tc.name, i, p.Counts)
			}
			// (41)b: a full definitions page skips text; the page that
			// reaches past them counts it (no text line starts with Get).
			if full := len(p.Rows) == tc.limit; full == p.TextCounted || (!full && *p.Counts.Text != 0) {
				t.Fatalf("%s page %d text: %+v", tc.name, i, p)
			}
		}
	}
	// A literal pattern is not RE2: "Get[" matches nothing and is no error.
	out := fsSymbolCall(t, fx, fsSymbolQ("Get[", "kind", "fn", "literal", true))
	if out.Counts.Confirmed != 0 || len(out.Rows) != 0 || *out.Counts.Text != 0 || out.NextOffset != 0 {
		t.Fatalf("literal miss: %+v", out)
	}
}

func TestFSSymbolExactCountsOffsetsAndTextTierPaging(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "e.go", `package e

type Hello struct{}

func (h Hello) Hello() {}

func HelloWorld() {}

func SayHello() {}
`)
	mustWrite(t, fx.root, "e.txt", "Hello from text\nno match\nHello again\n")
	fsSymbolCommit(t, fx.root)

	for _, tc := range []struct {
		name                      string
		args                      map[string]any
		confirmed, exact, textHit int
	}{
		// (9123): the healthy index's text tier reads e.txt only.
		{"literal", fsSymbolQ("Hello", "kind", "def", "literal", true), 4, 2, 2},
		{"regex literal", fsSymbolQ("Hello", "kind", "def"), 4, 2, 2},
		{"case folded", fsSymbolQ("hello", "kind", "def", "case_insensitive", true), 4, 2, 2},
		{"case sensitive miss", fsSymbolQ("hello", "kind", "def"), 0, 0, 0},
		{"kind narrows exact", fsSymbolQ("Hello", "kind", "method"), 1, 1, 2},
	} {
		out := fsSymbolCall(t, fx, tc.args)
		if out.Counts.Confirmed != tc.confirmed || out.Counts.Exact != tc.exact || !out.TextCounted || *out.Counts.Text != tc.textHit {
			t.Errorf("%s: counts %+v text_counted %v", tc.name, out.Counts, out.TextCounted)
		}
	}

	// The combined order is 4 definitions then 2 text lines; every page
	// size reaches each row exactly once with stable counts.
	base := fsSymbolQ("Hello", "kind", "def")
	full, _ := fsSymbolSweep(t, fx, base, 100)
	if len(full) != 6 {
		t.Fatalf("one page: %q", full)
	}
	for i, k := range full {
		if tier := k[1]; (i < 4) != (tier == '1') || (i >= 4) != (tier == '3') {
			t.Fatalf("combined order %q", full)
		}
	}
	for _, limit := range []int{1, 3, 4, 7} {
		keys, pages := fsSymbolSweep(t, fx, base, limit)
		if !slices.Equal(keys, full) {
			t.Fatalf("limit %d rows %q; want %q", limit, keys, full)
		}
		for i, p := range pages {
			if p.Counts.Confirmed != 4 || p.Counts.Exact != 2 || (p.TextCounted && *p.Counts.Text != 2) {
				t.Fatalf("limit %d page %d: %+v", limit, i, p)
			}
		}
	}
	// A page entirely inside the text tier, and one past every row.
	out := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "def", "offset", 4, "limit", 1))
	if len(out.Rows) != 1 || out.NextOffset != 5 || fsSymbolRowKey(out, out.Rows[0]) != full[4] {
		t.Fatalf("text-tier page: %+v", out)
	}
	out = fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "def", "offset", 6))
	if len(out.Rows) != 0 || out.NextOffset != 0 || out.Counts.Confirmed != 4 || *out.Counts.Text != 2 {
		t.Fatalf("past the end: %+v", out)
	}
}

func TestFSSymbolUntrackedIgnoredAndDirtyScope(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, ".gitignore", "ign/\n")
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello1() {}\n")
	mustWrite(t, fx.root, "gone.go", "package a\n\nfunc Hello4() {}\n")
	mustWrite(t, fx.root, "sub/keep.go", "package sub\n\nfunc Hello5() {}\n")
	fsSymbolCommit(t, fx.root)
	// Dirty state before the first search: a modified, a deleted, two
	// untracked, and two ignored files.
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello1Renamed() {}\n")
	if err := os.Remove(filepath.Join(fx.root, "gone.go")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, fx.root, "new.go", "package a\n\nfunc Hello2() {}\n")
	mustWrite(t, fx.root, "sub/fresh.go", "package sub\n\nfunc Hello6() {}\n")
	mustWrite(t, fx.root, "ign/c.go", "package ign\n\nfunc Hello3() {}\n")
	mustWrite(t, fx.root, "ign/n.txt", "Hello3 text\n")
	// The healthy index's text tier reads only files it does not extract
	// ((9123)): the untracked sub/u.txt. respect_gitignore=false keeps the
	// full fallback, since the index never maps ignored files: every file
	// above, ign/c.go and ign/n.txt included.
	mustWrite(t, fx.root, "sub/u.txt", "Hello7 text\n")

	for _, tc := range []struct {
		name string
		args map[string]any
		defs []string
		text int
	}{
		{"worktree", fsSymbolQ("Hello", "kind", "fn"), []string{"Hello1Renamed", "Hello2", "Hello5", "Hello6"}, 1},
		{"ignored widen text only", fsSymbolQ("Hello", "kind", "fn", "respect_gitignore", false), []string{"Hello1Renamed", "Hello2", "Hello5", "Hello6"}, 7},
		{"path", map[string]any{"path": "sub", "pattern": "Hello", "kind": "fn"}, []string{"Hello5", "Hello6"}, 1},
		{"glob basename", fsSymbolQ("Hello", "kind", "fn", "glob", "fresh.go"), []string{"Hello6"}, 0},
		{"ignored path", map[string]any{"path": "ign", "pattern": "Hello", "kind": "fn"}, []string{}, 0},
	} {
		out := fsSymbolCall(t, fx, tc.args)
		if got := fsSymbolDefNames(out); !slices.Equal(got, tc.defs) || *out.Counts.Text != tc.text || out.IndexStatus != "" {
			t.Errorf("%s: defs %q text %d status %q; want %q %d", tc.name, got, *out.Counts.Text, out.IndexStatus, tc.defs, tc.text)
		}
		for _, f := range out.Files {
			if f == "gone.go" || (strings.HasPrefix(f, "ign/") && tc.args["respect_gitignore"] == nil) {
				t.Errorf("%s: stale or ignored file %s: %+v", tc.name, f, out)
			}
		}
		noIgnore := slices.Contains(out.Notes, fsSymbolNoteNoIgnore)
		if noIgnore != (tc.args["respect_gitignore"] == false) {
			t.Errorf("%s: notes %q", tc.name, out.Notes)
		}
		if noIgnore && (!slices.Contains(fsSymbolTextFiles(out), "ign/c.go") || fsSymbolHasNote(out, fsSymbolNoteTextNarrowed)) {
			t.Errorf("%s: ignored .go file without its text hit, or a narrowed note: files %q notes %q", tc.name, fsSymbolTextFiles(out), out.Notes)
		}
	}
}

func TestFSSymbolProtectedWorktreeFilesStayInvisible(t *testing.T) {
	// Not parallel: the credential deny set reads the process environment.
	blobDir := fsSymbolGrammarBlobDir(t) // before the fixture replaces HOME
	fx := newFSFixture(t, "codex")
	fsSymbolInjectManager(t, fx, nil)
	fsSymbolUseGoGrammar(t, fx, blobDir)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc HelloPublic() {}\n")
	mustWrite(t, fx.root, "ghconf/secret.go", "package ghconf\n\nfunc HelloSecret() {}\n")
	// The healthy index's text tier reads only files it does not extract
	// ((9123)): pub.txt is its one visible hit. respect_gitignore=false keeps
	// the full fallback, which adds a.go.
	mustWrite(t, fx.root, "pub.txt", "Hello pub\n")
	fsSymbolCommit(t, fx.root)
	mustWrite(t, fx.root, "ghconf/hosts.txt", "HelloSecret token\n")
	mustWrite(t, fx.root, "ghconf/fresh.go", "package ghconf\n\nfunc HelloFresh() {}\n")
	// The credential base is spelled as git reports the worktree (the real
	// path), which is what the index's root-relative rows join against.
	real, err := filepath.EvalSymlinks(fx.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_CONFIG_DIR", filepath.Join(real, "ghconf"))
	if text, failed := fx.call("fs.grep", map[string]any{"path": ".", "pattern": "Hello"}); failed || strings.Contains(text, "ghconf") {
		t.Fatalf("raw grep does not hide the fixture: %v %s", failed, text)
	}

	for _, ignore := range []bool{true, false} {
		args := fsSymbolQ("Hello", "kind", "fn", "respect_gitignore", ignore)
		wantText := 2
		if ignore {
			wantText = 1
		}
		out := fsSymbolCall(t, fx, args)
		if got := fsSymbolDefNames(out); !slices.Equal(got, []string{"HelloPublic"}) || out.Counts.Confirmed != 1 ||
			*out.Counts.Text != wantText || out.IndexStatus != "" {
			t.Fatalf("respect_gitignore=%v: %+v", ignore, out)
		}
		delete(args, "format")
		text, failed := fx.call("code.symbols", args)
		if failed || !strings.Contains(text, fmt.Sprintf("counts: {confirmed: 1, exact: 0, candidates: 0, text: %d}", wantText)) {
			t.Fatalf("text reply: %v %s", failed, text)
		}
		for _, leak := range []string{"ghconf", "Secret", "Fresh", "token"} {
			if strings.Contains(text, leak) || strings.Contains(fmt.Sprint(out), leak) {
				t.Fatalf("protected %q leaked: %s", leak, text)
			}
		}
	}
}

// The row cap stops the scoped stream at wscodeindex.RowCap rows that pass
// Include; Kinds filter in SQL and Include exclusions never count toward it.
func TestFSSymbolRowCapLowerBoundAndScopedExclusion(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	// Three files below the per-file symbol bound hold RowCap+1 functions.
	const files, perFile = 3, wscodeindex.RowCap/3 + 1
	for f := 0; f < files; f++ {
		var b strings.Builder
		b.WriteString("package big\n\n")
		for i := 0; i < perFile; i++ {
			fmt.Fprintf(&b, "func CapFn%d_%05d() {}\n", f, i)
		}
		mustWrite(t, fx.root, fmt.Sprintf("big/f%d.go", f), b.String())
	}
	// A longer name ranks after the short ones in the FTS order, past the cap.
	mustWrite(t, fx.root, "small/t.go", "package small\n\ntype CapFnShapeOfTheScopedFixture struct{}\n\nfunc CapFnTargetWithALongerNameThatRanksLast() {}\n")
	// The last path, past the cap in a scan's path order.
	mustWrite(t, fx.root, "tail/five.go", `package tail

type T struct{}

func OpenStore() {}

func (T) ServedAll() {}

func TextQuery() {}

func (T) RunQuery() {}

func Annotate() {}
`)
	fsSymbolCommit(t, fx.root)

	const re = `CapFn(Target|Shape)`
	capNote := fmt.Sprintf("scoped row cap %d reached", wscodeindex.RowCap)
	out := fsSymbolCall(t, fx, fsSymbolQ("CapFn", "kind", "fn"))
	if len(out.Notes) == 0 || !strings.HasPrefix(out.Notes[0], capNote) || out.Counts.Confirmed != wscodeindex.RowCap ||
		out.TextCounted || out.NextOffset != fsSymbolDefaultLimit {
		t.Fatalf("capped page: counts %+v next %d notes %q", out.Counts, out.NextOffset, out.Notes)
	}
	// The cap note leads the bounded direct text frontmatter too.
	text, failed := fx.call("code.symbols", fsSymbolQ("CapFn", "kind", "fn"))
	if failed || !strings.Contains(text, "notes:\n  - \""+capNote) || !strings.Contains(text, "text: not_counted") {
		t.Fatalf("direct text cap note: %v %s", failed, text[:min(len(text), 1500)])
	}

	// The target sorts past the cap and no prefilter tells it apart: the
	// capped stream holds no matching definition, the note says counts are
	// lower bounds, and the full text tier still shows the line instead of a
	// silent zero.
	for _, tc := range []struct {
		name, pattern string
		text          int
	}{
		{"shared prefix", `CapFn[A-Z]`, 2},
		{"short branch", `CapFnTarget|zz`, 1},
		{"literal-free", `\w{30,}`, 1},
	} {
		out := fsSymbolCall(t, fx, fsSymbolQ(tc.pattern, "kind", "fn"))
		if len(out.Notes) == 0 || !strings.HasPrefix(out.Notes[0], capNote) || out.Counts.Confirmed != 0 ||
			!out.TextCounted || *out.Counts.Text != tc.text || !slices.Equal(fsSymbolTextFiles(out), []string{"small/t.go"}) ||
			fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) {
			t.Fatalf("%s: target past the cap: %+v", tc.name, out)
		}
		fsSymbolWantComplete(t, tc.name, out, "")
	}
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		// Every alternative is looked up, so the big files are never read.
		{"selective alternation", fsSymbolQ(re, "kind", "fn"), "CapFnTargetWithALongerNameThatRanksLast"},
		// SQL kind filtering drops every function before the cap.
		{"kind filter", fsSymbolQ(re, "kind", "type"), "CapFnShapeOfTheScopedFixture"},
		// Include drops the big files without counting them.
		{"path exclusion", map[string]any{"path": "small", "pattern": re, "kind": "fn"}, "CapFnTargetWithALongerNameThatRanksLast"},
		{"glob exclusion", fsSymbolQ("CapFn", "kind", "fn", "glob", "small/*.go"), "CapFnTargetWithALongerNameThatRanksLast"},
	} {
		out := fsSymbolCall(t, fx, tc.args)
		if got := fsSymbolDefNames(out); !slices.Equal(got, []string{tc.want}) || out.Counts.Confirmed != 1 ||
			!slices.Equal(out.Notes, []string{fsSymbolNoteTextNarrowed, fsSymbolNoteCompleteDefs, fsSymbolNoteBinaryExcluded}) {
			t.Errorf("%s: defs %q counts %+v notes %q", tc.name, got, out.Counts, out.Notes)
		}
	}

	// A five-way alternation past a cap's worth of unrelated functions is
	// complete, with and without a glob, and pages exactly.
	five := fsSymbolQ(`OpenStore|ServedAll|TextQuery|RunQuery|Annotate`, "kind", []any{"fn", "method"})
	for _, glob := range []string{"", "*.go"} {
		if glob != "" {
			five["glob"] = glob
		}
		keys, pages := fsSymbolSweep(t, fx, five, 2)
		if want := []string{
			"t1 tail/five.go:11 T::RunQuery", "t1 tail/five.go:13 Annotate", "t1 tail/five.go:5 OpenStore",
			"t1 tail/five.go:7 T::ServedAll", "t1 tail/five.go:9 TextQuery",
		}; !slices.Equal(slices.Sorted(slices.Values(keys)), want) {
			t.Fatalf("five-way glob %q: rows %q, want %q", glob, keys, want)
		}
		for i, p := range pages {
			if p.Counts.Confirmed != 5 || p.TextCounted != (i == len(pages)-1) || !fsSymbolHasNote(p, fsSymbolNoteTextNarrowed) {
				t.Fatalf("five-way glob %q page %d: %+v", glob, i, p)
			}
			fsSymbolWantComplete(t, "five-way", p, fsSymbolNoteCompleteDefs)
		}
	}
}

// A missing grammar starts one pack fetch from the pinned source; while it
// runs the reply is downloading with text rows, and once it fails the index
// reports offline. The mirror is tried before the pack URL, both on the
// local TLS server.
func TestFSSymbolGrammarDownloadingThenOfflineOverTLS(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	started, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var paths []string
	srv := fsSymbolInjectManager(t, fx, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		first := len(paths) == 1
		mu.Unlock()
		if first {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		http.Error(w, "unavailable", http.StatusInternalServerError)
	})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexGrammarMirrorURL, srv.URL+"/mirror/")
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello() {}\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn"))
	if out.IndexStatus != "downloading" || out.Counts.Confirmed != 0 || !out.TextCounted || len(out.Rows) != 1 ||
		fsSymbolRowTier(out.Rows[0]) != 3 || len(out.Notes) == 0 {
		t.Fatalf("downloading: %+v", out)
	}
	wstestutil.WaitSignal(t, "grammar fetch reached the TLS mirror", started)
	text, failed := fx.call("code.symbols", fsSymbolQ("Hello", "kind", "fn"))
	if failed || !strings.Contains(text, "index_status: downloading") || !strings.Contains(text, "@a.go") {
		t.Fatalf("downloading text: %v %s", failed, text)
	}

	unblock()
	wstestutil.Wait(t, "failed fetch reports offline", func() (bool, string) {
		out = fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn"))
		return out.IndexStatus == "offline", out.IndexStatus
	})
	if out.Counts.Confirmed != 0 || len(out.Rows) != 1 || !out.TextCounted {
		t.Fatalf("offline: %+v", out)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 2 || !strings.HasPrefix(paths[0], "/mirror/") || paths[1] != "/pack.tar.gz" {
		t.Fatalf("fetch order %q", paths)
	}
}

func TestDoCodeSymbolsPreflightAndTypedReturn(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	enableCatalogMode(t, fx.s, fx.key)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello() {}\n\nfunc HelloAgain() {}\n")
	fsSymbolCommit(t, fx.root)

	got := doMap(t, fx, `const out = {};
for (const [name, args] of [["kind", {kind: "bogus"}], ["array", {kind: ["fn", "call"]}], ["match_in", {kind: "fn", match_in: "body"}], ["limit", {kind: "fn", limit: "2"}]]) {
  try { ws.code.symbols(Object.assign({path: ".", pattern: "Hello"}, args)); out[name] = "returned"; } catch (e) { out[name] = String(e.message); }
}
const j = ws.code.symbols({path: ".", pattern: "Hello", kind: ["fn", "type"], match_in: "all", limit: 1, format: "json"});
out.jsonType = typeof j;
out.cols = j.cols; out.confirmed = j.counts.confirmed; out.next = j.next_offset; out.textCounted = j.text_counted;
out.first = j.rows.map(r => j.files[r[0]] + ":" + r[1] + "-" + r[2] + " " + r[3] + " t" + r[4] + " " + r[5]);
const t = ws.code.symbols({path: ".", pattern: "Hello", kind: "fn"});
out.textType = typeof t;
out.text = t;
return out;`)
	for _, name := range []string{"kind", "match_in", "limit"} {
		msg, _ := got[name].(string)
		if !strings.Contains(msg, "code.symbols: invalid arguments; the tool did not run.") {
			t.Errorf("ws/do preflight %s = %q", name, msg)
		}
	}
	// (49): the wire array branch is a plain string list, so an invalid
	// element is refused by the handler's argument check, before any side
	// effect, with the full 15-value message.
	if msg, _ := got["array"].(string); !strings.Contains(msg, "kind must be one of def, fn, method, type, const, var, macro, test, possible_call, import, type_ref, ref, code, comment, string, or a non-empty array of them") {
		t.Errorf("ws/do array element = %q", msg)
	}
	if got["jsonType"] != "object" || fmt.Sprint(got["cols"]) != "[fi s e k t qname sig]" || got["confirmed"] != float64(2) ||
		got["next"] != float64(1) || got["textCounted"] != false || fmt.Sprint(got["first"]) != "[a.go:3-3 fn t1 Hello]" {
		t.Fatalf("ws/do JSON = %+v", got)
	}
	text, _ := got["text"].(string)
	if got["textType"] != "string" || !strings.HasPrefix(text, "---\nquery: \"Hello\"\nkind: [fn]\n") ||
		!strings.Contains(text, "counts: {confirmed: 2, exact: 1, candidates: 0, text: 0}") || !strings.Contains(text, "\n@a.go\n") {
		t.Fatalf("ws/do text = %q", text)
	}
}
