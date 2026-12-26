package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// code.symbols usage (Group B) and lexical zone (Group C) kinds through the real
// handler: tiers and tags, union with definitions, exact paging across
// Tier 1/2/3, lower-bound notes, degradation, and the argument rules of
// (49)/(50). Grammars come from a local directory and the injected manager
// fails any fetch, so no test reaches the network.

// fsSymbolUsageFixture is a parallel fixture whose no-fetch manager reads
// the named pinned grammars from a local directory.
func fsSymbolUsageFixture(t *testing.T, grammars ...string) *fsFixture {
	t.Helper()
	blobDir := fsSymbolGrammarBlobDir(t)
	fx := newParallelFSFixture(t, "codex")
	fsSymbolInjectManager(t, fx, nil)
	dir := t.TempDir()
	for _, g := range grammars {
		data, err := os.ReadFile(filepath.Join(blobDir, g+".bin"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, g+".bin"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexGrammarLocalDir, dir)
	return fx
}

// fsSymbolUsageLines renders a page's Tier 1 and 2 rows as
// "path:line kind tN qname [meta]".
func fsSymbolUsageLines(out fsSymbolJSONResult) []string {
	lines := []string{}
	for i, row := range out.Rows {
		if fsSymbolRowTier(row) == 3 {
			continue
		}
		s := fmt.Sprintf("%s:%v %s t%d %s", fsSymbolRowFile(out, row), row[1], row[3], fsSymbolRowTier(row), row[5])
		for _, m := range []string{wscodeindex.MetaSyntacticCall, wscodeindex.MetaPossibleCall} {
			if out.Meta[fmt.Sprint(i)][m] == true {
				s += " " + m
			}
		}
		lines = append(lines, strings.TrimRight(s, " "))
	}
	return lines
}

func fsSymbolHasNote(out fsSymbolJSONResult, note string) bool {
	return slices.Contains(out.Notes, note)
}

const fsSymbolUsageGo = `package p

import (
	TgAlias "example.com/TgPath"
)

// TgComment mentions a name
type TgType struct{ TgField int }

var TgVar TgType

func TgFunc(tgParam *TgPtr) {
	TgCall(1)
	recv.TgMethod()
	run(TgCallback)
	TgHandlers[k]()
	TgFactory()(1)
	use(TgPlain + 1)
	s := "TgString"
	TgShort := pkg.TgQual{}
}

func TgBroken() { a := ; TgErr(4) }
`

const fsSymbolUsageTS = "import { TgImp } from \"./TgMod\";\n" +
	"// TgComment\n" +
	"class TgClass extends TgParent {\n" +
	"  m(p: number) { return new TgCtor(); }\n" +
	"}\n" +
	"function TgFn() {\n" +
	"  TgCall();\n" +
	"  obj.TgMember();\n" +
	"  run(TgCb);\n" +
	"  TgHandlers[k]();\n" +
	"}\n" +
	"function h() { let = ; TgErr(4); }\n"

func TestFSSymbolUsageArgumentRules(t *testing.T) {
	t.Parallel()
	for _, k := range fsSymbolAllKinds {
		for _, v := range []any{k, []any{k}, []string{"fn", k}} {
			a, err := parseFSSymbolArgs(map[string]any{"pattern": "x", "kind": v})
			if err != nil {
				t.Fatalf("kind %v: %v", v, err)
			}
			if len(a.defKinds)+len(a.usageKinds) != len(a.kinds) {
				t.Fatalf("kind %v split %v / %v", v, a.defKinds, a.usageKinds)
			}
		}
	}
	a, err := parseFSSymbolArgs(map[string]any{"pattern": "x", "kind": slices.Clone(fsSymbolAllKinds)})
	if err != nil || len(a.defKinds) != 8 || len(a.usageKinds) != 7 {
		t.Fatalf("all kinds: %v %+v", err, a)
	}

	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "a.txt", "Hello\n")
	kindMsg := `kind must be one of def, fn, method, type, const, var, macro, test, possible_call, import, type_ref, ref, code, comment, string, or a non-empty array of them`
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"invalid array element", map[string]any{"kind": []any{"ref", "call"}}, kindMsg},
		{"non-string array element", map[string]any{"kind": []any{"ref", 1}}, kindMsg},
		{"invalid scalar", map[string]any{"kind": "usage"}, kindMsg},
		{"pure usage signature", map[string]any{"kind": "ref", "match_in": "signature"}, errFSSymbolMatchInDefsOnly.Error()},
		{"pure zone all", map[string]any{"kind": []any{"comment", "string"}, "match_in": "all"}, errFSSymbolMatchInDefsOnly.Error()},
	} {
		args := map[string]any{"path": ".", "pattern": "Hello"}
		for k, v := range tc.args {
			args[k] = v
		}
		text, failed := fx.call("code.symbols", args)
		if !failed || !strings.Contains(text, tc.want) {
			t.Errorf("%s: want error %q, got %v %s", tc.name, tc.want, failed, text)
		}
	}
	if fsSymbolManagerCreated(fx.s) {
		t.Fatal("argument errors reached the code index manager")
	}
	// An explicit default name is a no-op on pure usage kinds; mixed
	// arrays accept any match_in.
	for _, args := range []map[string]any{
		{"pattern": "x", "kind": "ref", "match_in": "name"},
		{"pattern": "x", "kind": []any{"fn", "ref"}, "match_in": "signature"},
		{"pattern": "x", "kind": []any{"comment", "def"}, "match_in": "all"},
	} {
		if _, err := parseFSSymbolArgs(args); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestFSSymbolUsageGoCallTiersAndTags(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "go")
	mustWrite(t, fx.root, "a.go", fsSymbolUsageGo)
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", "possible_call", "limit", 100))
	want := []string{
		"a.go:13 possible_call t1 TgCall syntactic-call",
		"a.go:14 possible_call t1 TgMethod syntactic-call",
		"a.go:17 possible_call t1 TgFactory syntactic-call",
		"a.go:15 possible_call t2 TgCallback possible-call",
		"a.go:16 possible_call t2 TgHandlers possible-call",
		"a.go:23 possible_call t2 TgErr possible-call",
	}
	if got := fsSymbolUsageLines(out); !slices.Equal(got, want) {
		t.Fatalf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if out.Counts.Confirmed != 3 || out.Counts.Candidates != 3 || out.Counts.Exact != 0 || out.IndexStatus != "" {
		t.Fatalf("counts: %+v", out)
	}
	// (41)b/(9123): the short page runs the text tier, which on a healthy
	// index skips the indexed a.go and points to fs.grep instead.
	if !out.TextCounted || out.Counts.Text == nil || *out.Counts.Text != 0 || len(out.Rows) != 6 ||
		!fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) {
		t.Fatalf("text fill: %+v", out)
	}
	if !fsSymbolHasNote(out, wscodeindex.UsageNotePossibleCall) {
		t.Fatalf("possible_call caveat missing: %q", out.Notes)
	}
	if fsSymbolHasNote(out, fsSymbolNoteMatchInDefsOnly) {
		t.Fatalf("pure usage kinds carry the mixed match_in note: %q", out.Notes)
	}

	text, failed := fx.call("code.symbols", fsSymbolQ(`Tg\w+`, "kind", "possible_call", "limit", 100))
	for _, line := range []string{
		"  13-13  TgCall(1)  [syntactic-call]",
		"  15-15  run(TgCallback)  [possible-call]",
		"-- possible --",
		wscodeindex.UsageNotePossibleCall,
	} {
		if failed || !strings.Contains(text, line) {
			t.Fatalf("text reply lacks %q: %v\n%s", line, failed, text)
		}
	}

	// ref is the Group B umbrella; adding possible_call duplicates nothing.
	ref := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", "ref", "limit", 100))
	both := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", []any{"ref", "possible_call"}, "limit", 100))
	refLines := fsSymbolUsageLines(ref)
	if !slices.Equal(refLines, fsSymbolUsageLines(both)) || len(refLines) != 11 {
		t.Fatalf("ref vs ref+possible_call:\n%s\n--\n%s", strings.Join(refLines, "\n"), strings.Join(fsSymbolUsageLines(both), "\n"))
	}
	for _, line := range []string{"a.go:4 import t1 TgAlias", "a.go:10 type_ref t1 TgType", "a.go:18 ref t1 TgPlain"} {
		if !slices.Contains(refLines, line) {
			t.Fatalf("ref lacks %q:\n%s", line, strings.Join(refLines, "\n"))
		}
	}
	if !fsSymbolHasNote(ref, wscodeindex.UsageNotePossibleCall) {
		t.Fatalf("ref without the possible_call caveat: %q", ref.Notes)
	}
	text, failed = fx.call("code.symbols", fsSymbolQ(`Tg\w+`, "kind", "ref", "limit", 100))
	if failed || !strings.Contains(text, `  4-4  TgAlias "example.com/TgPath"  [import]`) || !strings.Contains(text, "  18-18  use(TgPlain + 1)  [ref]") {
		t.Fatalf("ref text tags:\n%s", text)
	}

	// Group C zones: every t1/t2 row lies in the requested zone; the
	// caveat applies only to possible_call and ref.
	zones := fsSymbolCall(t, fx, fsSymbolQ(`Tg(Comment|String|Plain)`, "kind", []any{"comment", "string"}, "limit", 100))
	if got := fsSymbolUsageLines(zones); !slices.Equal(got, []string{"a.go:7 comment t1", "a.go:19 string t1"}) {
		t.Fatalf("zones: %q", got)
	}
	if fsSymbolHasNote(zones, wscodeindex.UsageNotePossibleCall) {
		t.Fatalf("zone kinds carry the possible_call caveat: %q", zones.Notes)
	}
	text, failed = fx.call("code.symbols", fsSymbolQ(`TgComment`, "kind", "comment"))
	if failed || !strings.Contains(text, "  7-7  // TgComment mentions a name  [comment]") {
		t.Fatalf("comment text tag:\n%s", text)
	}
}

func TestFSSymbolUsageTypeScriptCallTiers(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "typescript")
	mustWrite(t, fx.root, "a.ts", fsSymbolUsageTS)
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", "possible_call", "limit", 100))
	// Since the P0 grammar repairs (develop 3e16a0f86e) TypeScript confines
	// `let = ;` to its own statement, so TgErr(4) is a clean Tier 1 call.
	want := []string{
		"a.ts:4 possible_call t1 TgCtor syntactic-call",
		"a.ts:7 possible_call t1 TgCall syntactic-call",
		"a.ts:8 possible_call t1 TgMember syntactic-call",
		"a.ts:12 possible_call t1 TgErr syntactic-call",
		"a.ts:9 possible_call t2 TgCb possible-call",
		"a.ts:10 possible_call t2 TgHandlers possible-call",
	}
	if got := fsSymbolUsageLines(out); !slices.Equal(got, want) {
		t.Fatalf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if out.Counts.Confirmed != 4 || out.Counts.Candidates != 2 || out.IndexStatus != "" {
		t.Fatalf("counts: %+v", out)
	}
}

// Tier 1, Tier 2 and Tier 3 page exactly: every limit walks the same rows
// with next_offset == offset+rows, the text tier is skipped (not counted)
// when classified rows fill a page and fills short pages from the adjusted
// text offset.
func TestFSSymbolUsagePagesExactlyAcrossTiers(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "go")
	mustWrite(t, fx.root, "a.go", fsSymbolUsageGo)
	mustWrite(t, fx.root, "notes.txt", "TgCall here\nTgOther there\n")
	fsSymbolCommit(t, fx.root)
	args := fsSymbolQ(`Tg\w+`, "kind", "possible_call")

	full := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", "possible_call", "limit", 1000))
	if full.NextOffset != 0 || full.Counts.Text == nil {
		t.Fatalf("full page: %+v", full)
	}
	var wantKeys []string
	for _, row := range full.Rows {
		wantKeys = append(wantKeys, fsSymbolRowKey(full, row))
	}
	classified := full.Counts.Confirmed + full.Counts.Candidates
	if classified != 6 || len(wantKeys) != classified+*full.Counts.Text {
		t.Fatalf("full page counts: %+v", full)
	}
	for limit := 1; limit <= 7; limit++ {
		keys, pages := fsSymbolSweep(t, fx, args, limit)
		if !slices.Equal(keys, wantKeys) {
			t.Fatalf("limit %d walked:\n%s\nwant:\n%s", limit, strings.Join(keys, "\n"), strings.Join(wantKeys, "\n"))
		}
		for i, p := range pages {
			offset := i * limit
			if p.Counts.Confirmed != 3 || p.Counts.Candidates != 3 {
				t.Fatalf("limit %d page %d counts: %+v", limit, i, p)
			}
			filled := offset+limit <= classified
			if p.TextCounted == filled || (p.Counts.Text == nil) == !filled {
				t.Fatalf("limit %d page %d (offset %d): text_counted %v, counts %+v", limit, i, offset, p.TextCounted, p.Counts)
			}
			if filled && !fsSymbolHasNote(p, fsSymbolNoteRowsTextSkipped) {
				t.Fatalf("limit %d page %d: no skipped notice: %q", limit, i, p.Notes)
			}
		}
	}
	// Past the classified rows the text tier (notes.txt only, (9123))
	// starts at offset-classified.
	out := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", "possible_call", "offset", classified+1, "limit", 2))
	if len(out.Rows) != 1 || *out.Counts.Text != 2 || fsSymbolRowKey(out, out.Rows[0]) != wantKeys[classified+1] {
		t.Fatalf("text page: %+v", out)
	}
	text, failed := fx.call("code.symbols", fsSymbolQ(`Tg\w+`, "kind", "possible_call", "limit", 2))
	if failed || !strings.Contains(text, "text: not_counted") || !strings.Contains(text, "next_offset: 2") {
		t.Fatalf("filled text page:\n%s", text)
	}
}

// (55): early exit makes counts lower bounds and its notice leads notes[]
// in JSON and the bounded direct text frontmatter.
func TestFSSymbolUsageEarlyExitNoteLeads(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "go")
	for i := 0; i < 5; i++ {
		mustWrite(t, fx.root, fmt.Sprintf("f%03d.go", i), "package p\n\nfunc f() {\n\tTgCall()\n}\n")
	}
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, fsSymbolQ("TgCall", "kind", "possible_call", "offset", 1, "limit", 1))
	if len(out.Notes) == 0 || !wscodeindex.LowerBoundNote(out.Notes[0]) || !strings.Contains(out.Notes[0], "lower bounds") {
		t.Fatalf("early exit note does not lead: %q", out.Notes)
	}
	if out.Counts.Confirmed != 3 || out.TextCounted || out.NextOffset != 2 || len(out.Rows) != 1 {
		t.Fatalf("early exit page: %+v", out)
	}
	if !fsSymbolHasNote(out, wscodeindex.UsageNotePossibleCall) {
		t.Fatalf("caveat missing: %q", out.Notes)
	}
	text, failed := fx.call("code.symbols", fsSymbolQ("TgCall", "kind", "possible_call", "offset", 1, "limit", 1))
	front, _ := fsSymbolFrontmatter(t, text)
	i := slices.Index(front, "notes:")
	if failed || i < 0 || i+1 >= len(front) || !strings.Contains(front[i+1], "classification stopped early") {
		t.Fatalf("direct text notes do not lead with the lower bound:\n%s", text)
	}
}

// Mixed definition and usage kinds union both, sorted by (tier, path,
// start, end, kind), page exactly, and note that match_in applied to the
// definitions only ((50)/(51)).
func TestFSSymbolUsageMixedWithDefinitions(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "go")
	mustWrite(t, fx.root, "a.go", "package p\n\nfunc TgAlpha() {\n\tTgBeta()\n}\n\nfunc TgBeta() {\n\trun(TgAlpha)\n}\n")
	fsSymbolCommit(t, fx.root)
	args := fsSymbolQ(`Tg\w+`, "kind", []any{"fn", "possible_call"})

	out := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", []any{"fn", "possible_call"}, "match_in", "signature"))
	want := []string{
		"a.go:3 fn t1 TgAlpha",
		"a.go:4 possible_call t1 TgBeta syntactic-call",
		"a.go:7 fn t1 TgBeta",
		"a.go:8 possible_call t2 TgAlpha possible-call",
	}
	if got := fsSymbolUsageLines(out); !slices.Equal(got, want) {
		t.Fatalf("mixed rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if out.Counts.Confirmed != 3 || out.Counts.Candidates != 1 || out.IndexStatus != "" {
		t.Fatalf("mixed counts: %+v", out)
	}
	if !fsSymbolHasNote(out, fsSymbolNoteMatchInDefsOnly) || !fsSymbolHasNote(out, wscodeindex.UsageNotePossibleCall) {
		t.Fatalf("mixed notes: %q", out.Notes)
	}
	full := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", []any{"fn", "possible_call"}, "limit", 1000))
	var wantKeys []string
	for _, row := range full.Rows {
		wantKeys = append(wantKeys, fsSymbolRowKey(full, row))
	}
	for limit := 1; limit <= 3; limit++ {
		keys, _ := fsSymbolSweep(t, fx, args, limit)
		if !slices.Equal(keys, wantKeys) {
			t.Fatalf("limit %d walked:\n%s\nwant:\n%s", limit, strings.Join(keys, "\n"), strings.Join(wantKeys, "\n"))
		}
	}
	// Pure definition kinds are unchanged: no union note.
	defs := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", "fn"))
	if fsSymbolHasNote(defs, fsSymbolNoteMatchInDefsOnly) || fsSymbolHasNote(defs, wscodeindex.UsageNotePossibleCall) {
		t.Fatalf("definition-only notes: %q", defs.Notes)
	}
}

// Usage kinds read live files: a dirty edit shows at once, and a pure usage
// query never opens or creates the code index store.
func TestFSSymbolUsageDirtyEditWithoutStore(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "go")
	mustWrite(t, fx.root, "a.go", "package p\n\nfunc f() {\n\tTgCall()\n}\n")
	fsSymbolCommit(t, fx.root)
	layout, _, _, err := wsstate.NewManager(fx.s.stateOptions()).Resolve(fx.root)
	if err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(layout.SharedDir, "code-index.sqlite")

	out := fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", "possible_call"))
	if got := fsSymbolUsageLines(out); !slices.Equal(got, []string{"a.go:4 possible_call t1 TgCall syntactic-call"}) {
		t.Fatalf("committed: %q", got)
	}
	mustWrite(t, fx.root, "a.go", "package p\n\nfunc f() {\n\tTgCall()\n\tTgFresh()\n}\n")
	out = fsSymbolCall(t, fx, fsSymbolQ(`Tg\w+`, "kind", "possible_call"))
	if got := fsSymbolUsageLines(out); !slices.Equal(got, []string{
		"a.go:4 possible_call t1 TgCall syntactic-call", "a.go:5 possible_call t1 TgFresh syntactic-call",
	}) {
		t.Fatalf("dirty edit: %q", got)
	}
	if _, err := os.Stat(store); !os.IsNotExist(err) {
		t.Fatalf("pure usage kinds touched the store %s: %v", store, err)
	}
	// A definition kind does open it, so the path above is the real one.
	fsSymbolCall(t, fx, fsSymbolQ(`f`, "kind", "fn"))
	if _, err := os.Stat(store); err != nil {
		t.Fatalf("definition search did not create %s: %v", store, err)
	}
}

func TestFSSymbolUsageWithoutManagerIsOffline(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	fx.s.codeIndexMu.Lock()
	fx.s.codeIndexHosted = true
	fx.s.codeIndexMu.Unlock()
	mustWrite(t, fx.root, "a.go", "package p\n\nfunc f() { TgCall() }\n")
	fsSymbolCommit(t, fx.root)

	for _, kinds := range []any{"ref", []any{"fn", "possible_call"}} {
		out := fsSymbolCall(t, fx, fsSymbolQ("TgCall", "kind", kinds))
		if out.IndexStatus != "offline" || !out.TextCounted || len(out.Rows) != 1 || fsSymbolRowTier(out.Rows[0]) != 3 ||
			!fsSymbolHasNote(out, fsSymbolNoteNoManager) || !fsSymbolHasNote(out, wscodeindex.UsageNotePossibleCall) {
			t.Fatalf("%v offline: %+v", kinds, out)
		}
		if n := strings.Count(strings.Join(out.Notes, "\n"), fsSymbolNoteNoManager); n != 1 {
			t.Fatalf("%v: no-manager note %d times: %q", kinds, n, out.Notes)
		}
		if !strings.HasPrefix(out.Notes[0], "code index offline: ") || !strings.Contains(out.Notes[0], "classified rows may be missing") {
			t.Fatalf("%v degradation notice: %q", kinds, out.Notes)
		}
	}
}

func TestFSSymbolUsageDisabledIndexDegradesToText(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "go")
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexEnabled, "false")
	mustWrite(t, fx.root, "a.go", "package p\n\nfunc f() { TgCall() }\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, fsSymbolQ("TgCall", "kind", "possible_call"))
	if out.IndexStatus != "disabled" || out.Counts.Confirmed != 0 || !out.TextCounted || len(out.Rows) != 1 || fsSymbolRowTier(out.Rows[0]) != 3 {
		t.Fatalf("disabled: %+v", out)
	}
}

func TestFSSymbolFormatUsageRows(t *testing.T) {
	t.Parallel()
	page := fsSymbolPage{
		Query: wscodeindex.Query{Pattern: "Tg", Kinds: slices.Clone(fsSymbolAllKinds), Limit: 20},
		Result: wscodeindex.Result{
			Rows: []wscodeindex.Row{
				fsSymbolRow("a.go", "import", "TgAlias", "TgAlias", `TgAlias "example.com/TgPath"`, 4, 4, 1, nil),
				fsSymbolRow("a.go", "comment", "", "", "// TgComment mentions a name", 7, 7, 1, nil),
				fsSymbolRow("a.go", "possible_call", "TgCall", "TgCall", "TgCall(1)", 13, 13, 1, map[string]any{wscodeindex.MetaSyntacticCall: true}),
				fsSymbolRow("a.go", "possible_call", "TgCb", "TgCb", "run(TgCb)", 15, 15, 2, map[string]any{wscodeindex.MetaPossibleCall: true}),
				fsSymbolRow("a.go", "ref", "Tg", "x::Tg", "use(x::Tg)", 18, 18, 2, nil),
				fsSymbolRow("n.txt", "", "", "", "Tg text", 1, 1, 3, nil),
			},
			Confirmed: 3, Candidates: 2,
		},
		TextCount: 1, TextCounted: true, Usage: true,
	}
	want := `---
query: "Tg"
kind: [def, fn, method, type, const, var, macro, test, "+7 more"]
counts: {confirmed: 3, exact: 0, candidates: 2, text: 1}
showing: "1..6 (confirmed, possible, text)"
tip: "body: fs.read(path, offset: start-1, limit: end-start+1); raw text: fs.grep"
---
@a.go
  4-4  TgAlias "example.com/TgPath"  [import]
  7-7  // TgComment mentions a name  [comment]
  13-13  TgCall(1)  [syntactic-call]
-- possible --
@a.go
  15-15  run(TgCb)  [possible-call]
  18-18  use(x::Tg)  [ref]
-- text --
@n.txt
  1: Tg text
+0 possible / +0 text
`
	if got := mustFormatFSSymbol(t, page, false, fsSymbolDirect()); got != want {
		t.Fatalf("text reply:\n%s\nwant:\n%s", got, want)
	}
	_, raw := fsSymbolJSONReply(t, mustFormatFSSymbol(t, page, true, fsSymbolDirect()))
	for key, want := range map[string]string{
		"rows": `[[0,4,4,"import",1,"TgAlias","TgAlias \"example.com/TgPath\""],[0,7,7,"comment",1,"","// TgComment mentions a name"],` +
			`[0,13,13,"possible_call",1,"TgCall","TgCall(1)"],[0,15,15,"possible_call",2,"TgCb","run(TgCb)"],` +
			`[0,18,18,"ref",2,"x::Tg","use(x::Tg)"],[1,1,1,"text",3,"","Tg text"]]`,
		"meta": `{"2":{"syntactic-call":true},"3":{"possible-call":true}}`,
		"cols": `["fi","s","e","k","t","qname","sig"]`,
	} {
		if got := string(raw[key]); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	// Degradation wording names what may be missing.
	for _, tc := range []struct {
		kinds []string
		want  string
	}{
		{[]string{"ref"}, "code index partial: classified rows may be missing; text matches are the fallback"},
		{[]string{"fn", "ref"}, "code index partial: definitions or classified rows may be missing; text matches are the fallback"},
	} {
		p := page
		p.Query.Kinds = tc.kinds
		p.Result.Status = "partial"
		if notes := fsSymbolNotes(p); len(notes) == 0 || notes[0] != tc.want {
			t.Errorf("%v notes = %q", tc.kinds, notes)
		}
	}
}

// Usage lower-bound notes lead the ordered notes like the row cap does.
func TestFSSymbolOrderNotesUsageLowerBounds(t *testing.T) {
	t.Parallel()
	early := "classification stopped early after the page filled: counts are lower bounds; next_offset continues"
	capNote := fmt.Sprintf("candidate file cap %d reached: counts and pages are lower bounds; narrow pattern, path, or glob", wscodeindex.UsageFileCap)
	for _, n := range []string{early, capNote} {
		if !wscodeindex.LowerBoundNote(n) {
			t.Fatalf("%q is not a lower-bound note", n)
		}
	}
	index := fsSymbolUnionNotes([]string{"go grammar offline (1 files use text search)", capNote}, []string{"go grammar offline (1 files use text search)", early})
	got := fsSymbolOrderNotes(index, []string{fsSymbolNoteRowsTextSkipped}, []string{fsSymbolNoteMatchInDefsOnly, wscodeindex.UsageNotePossibleCall})
	want := []string{capNote, early, fsSymbolNoteRowsTextSkipped, fsSymbolNoteMatchInDefsOnly, wscodeindex.UsageNotePossibleCall, "go grammar offline (1 files use text search)"}
	if !slices.Equal(got, want) {
		t.Fatalf("ordered notes:\n%q\nwant:\n%q", got, want)
	}
	if fsSymbolWorseStatus("partial", "offline") != "offline" || fsSymbolWorseStatus("disabled", "downloading") != "disabled" || fsSymbolWorseStatus("", "") != "" {
		t.Fatal("status ranking")
	}
}
