package wscodeindex

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The usage tests run the real git binary against temp repositories and the
// pinned grammars through LocalDir, like the manager tests; no test reaches
// the network.

func newUsageHarness(t *testing.T, grammars ...string) *managerHarness {
	t.Helper()
	if len(grammars) == 0 {
		grammars = []string{"go", "typescript", "python"}
	}
	return newManagerHarness(t, managerConfig{}, grammars...)
}

func (h *managerHarness) usageOpts(r *gitRepo) Options {
	return Options{Root: r.root, SharedDir: h.shared, CacheRoot: h.cache, LocalDir: h.local, Env: r.env}
}

func (h *managerHarness) usage(opts Options, q Query) UsageResult {
	h.t.Helper()
	res, err := h.m.SearchUsage(context.Background(), opts, q, true)
	if err != nil {
		h.t.Fatalf("SearchUsage(%q, %q): %v", q.Pattern, q.Kinds, err)
	}
	return res
}

// usageLines renders rows as "path:line kind tN name [meta]".
func usageLines(res UsageResult) []string {
	out := make([]string, 0, len(res.Rows))
	for _, r := range res.Rows {
		s := fmt.Sprintf("%s:%d %s t%d %s", r.Path, r.Start, r.Kind, r.Tier, r.QName)
		for _, m := range []string{MetaSyntacticCall, MetaPossibleCall} {
			if r.Meta[m] == true {
				s += " " + m
			}
		}
		out = append(out, strings.TrimRight(s, " "))
	}
	return out
}

const usageGoFixture = `package p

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

const usageTSFixture = "import { TgImp } from \"./TgMod\";\n" +
	"const x = require(\"TgReq\");\n" +
	"// TgComment\n" +
	"interface TgIface extends TgBase { a: TgAnn; }\n" +
	"class TgClass extends TgParent {\n" +
	"  m(p: number) { return new TgCtor(); }\n" +
	"}\n" +
	"function TgFn() {\n" +
	"  TgCall();\n" +
	"  obj.TgMember();\n" +
	"  run(TgCb);\n" +
	"  TgHandlers[k]();\n" +
	"  const s = `a ${TgSub} b TgTpl`;\n" +
	"  let y = TgPlain + 1;\n" +
	"}\n" +
	"function h() { let = ; TgErr(4); }\n"

const usagePythonFixture = `import TgImport
from m import TgImp
# TgComment
"TgString"
TG_MAX = 3
def TgFn(tg_param):
    TgLocal = 1
    print(TG_MAX)
class TgClass(TgBase):
    tg_attr = 1
    def TgMethod(self):
        return TgClass
type TgAlias = int
x: TgAlias
TgCall()
run(TgCb)
TgH[k]()
`

func TestSearchUsageGoGroupB(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": usageGoFixture})
	res := h.usage(h.usageOpts(repo), Query{Pattern: `Tg\w+`, Kinds: []string{KindRef}, Limit: 100})
	assertStrings(t, "rows", usageLines(res),
		"a.go:4 import t1 TgAlias",
		"a.go:10 type_ref t1 TgType",
		"a.go:12 type_ref t1 TgPtr",
		"a.go:13 possible_call t1 TgCall syntactic-call",
		"a.go:14 possible_call t1 TgMethod syntactic-call",
		"a.go:17 possible_call t1 TgFactory syntactic-call",
		"a.go:18 ref t1 TgPlain",
		"a.go:20 type_ref t1 TgQual",
		"a.go:15 possible_call t2 TgCallback possible-call",
		"a.go:16 possible_call t2 TgHandlers possible-call",
		"a.go:23 possible_call t2 TgErr possible-call",
	)
	if res.Confirmed != 8 || res.Candidates != 3 || res.Status != "" {
		t.Fatalf("counts %d/%d status %q", res.Confirmed, res.Candidates, res.Status)
	}
	assertStrings(t, "notes", res.Notes, UsageNotePossibleCall)

	// The umbrella and a narrow kind together still yield one row per line.
	both := h.usage(h.usageOpts(repo), Query{Pattern: `Tg\w+`, Kinds: []string{KindRef, KindPossibleCall}, Limit: 100})
	assertStrings(t, "ref+possible_call", usageLines(both), usageLines(res)...)

	// Narrow kinds select only their canonical kind.
	for kind, want := range map[string][]string{
		KindPossibleCall: {
			"a.go:13 possible_call t1 TgCall syntactic-call",
			"a.go:14 possible_call t1 TgMethod syntactic-call",
			"a.go:17 possible_call t1 TgFactory syntactic-call",
			"a.go:15 possible_call t2 TgCallback possible-call",
			"a.go:16 possible_call t2 TgHandlers possible-call",
			"a.go:23 possible_call t2 TgErr possible-call",
		},
		KindImport:  {"a.go:4 import t1 TgAlias"},
		KindTypeRef: {"a.go:10 type_ref t1 TgType", "a.go:12 type_ref t1 TgPtr", "a.go:20 type_ref t1 TgQual"},
	} {
		got := h.usage(h.usageOpts(repo), Query{Pattern: `Tg\w+`, Kinds: []string{kind}, Limit: 100})
		assertStrings(t, kind, usageLines(got), want...)
	}
	imp := h.usage(h.usageOpts(repo), Query{Pattern: `TgPath`, Kinds: []string{KindImport}, Limit: 100})
	assertStrings(t, "import path", usageLines(imp), "a.go:4 import t1 example.com/TgPath")
	if notes := h.usage(h.usageOpts(repo), Query{Pattern: `Tg`, Kinds: []string{KindTypeRef}}).Notes; len(notes) != 0 {
		t.Fatalf("type_ref notes = %q", notes)
	}
}

func TestSearchUsageTypeScriptGroupB(t *testing.T) {
	h := newUsageHarness(t, "typescript")
	repo := newGitRepo(t, map[string]string{"a.ts": usageTSFixture})
	// Since the P0 grammar repairs (develop 3e16a0f86e) the TypeScript
	// grammar confines `let = ;` to its own expression_statement, so the
	// following TgErr(4) is a clean sibling call: Tier 1, not Tier 2. The
	// Go fixture's a.go:23 still covers the ERROR-touching Tier 2 path.
	res := h.usage(h.usageOpts(repo), Query{Pattern: `Tg\w+`, Kinds: []string{KindRef}, Limit: 100})
	assertStrings(t, "rows", usageLines(res),
		"a.ts:1 import t1 TgImp",
		"a.ts:2 import t1 TgReq",
		"a.ts:4 type_ref t1 TgBase",
		"a.ts:5 type_ref t1 TgParent",
		"a.ts:6 possible_call t1 TgCtor syntactic-call",
		"a.ts:9 possible_call t1 TgCall syntactic-call",
		"a.ts:10 possible_call t1 TgMember syntactic-call",
		"a.ts:13 ref t1 TgSub",
		"a.ts:14 ref t1 TgPlain",
		"a.ts:16 possible_call t1 TgErr syntactic-call",
		"a.ts:11 possible_call t2 TgCb possible-call",
		"a.ts:12 possible_call t2 TgHandlers possible-call",
	)
	imp := h.usage(h.usageOpts(repo), Query{Pattern: `TgMod|TgReq`, Kinds: []string{KindImport, KindString}, Limit: 100})
	assertStrings(t, "import strings", usageLines(imp),
		"a.ts:1 import t1 ./TgMod",
		"a.ts:1 string t1",
		"a.ts:2 import t1 TgReq",
		"a.ts:2 string t1",
	)
}

func TestSearchUsagePythonGroupB(t *testing.T) {
	h := newUsageHarness(t, "python")
	repo := newGitRepo(t, map[string]string{"a.py": usagePythonFixture})
	res := h.usage(h.usageOpts(repo), Query{Pattern: `Tg\w+|TG_MAX|tg_attr`, Kinds: []string{KindRef}, Limit: 100})
	assertStrings(t, "python rows", usageLines(res),
		"a.py:1 import t1 TgImport",
		"a.py:2 import t1 TgImp",
		"a.py:7 ref t1 TgLocal",
		"a.py:9 type_ref t1 TgBase",
		"a.py:12 ref t1 TgClass",
		"a.py:14 type_ref t1 TgAlias",
		"a.py:15 possible_call t1 TgCall syntactic-call",
		"a.py:8 possible_call t2 TG_MAX possible-call",
		"a.py:16 possible_call t2 TgCb possible-call",
		"a.py:17 possible_call t2 TgH possible-call",
	)
	zones := h.usage(h.usageOpts(repo), Query{Pattern: `TgComment|TgString`, Kinds: []string{KindComment, KindString}, Limit: 100})
	assertStrings(t, "python zones", usageLines(zones), "a.py:3 comment t1", "a.py:4 string t1")
}

func TestSearchUsageGroupCZones(t *testing.T) {
	h := newUsageHarness(t, "go", "typescript")
	repo := newGitRepo(t, map[string]string{"a.go": usageGoFixture, "a.ts": usageTSFixture})
	zones := []string{KindCode, KindComment, KindString}
	res := h.usage(h.usageOpts(repo), Query{Pattern: `Tg(Path|Comment|String|Plain|Sub|Tpl|Mod)`, Kinds: zones, Limit: 100})
	assertStrings(t, "zones", usageLines(res),
		"a.go:4 string t1",
		"a.go:7 comment t1",
		"a.go:18 code t1",
		"a.go:19 string t1",
		"a.ts:1 string t1",
		"a.ts:3 comment t1",
		// The template substitution is code, the template text a string.
		"a.ts:13 code t1",
		"a.ts:13 string t1",
		"a.ts:14 code t1",
	)
	assertStrings(t, "notes", res.Notes)

	// Group B and Group C rows are independent: the import path string is
	// both an import and a string.
	both := h.usage(h.usageOpts(repo), Query{Pattern: `TgPath`, Kinds: []string{KindRef, KindString}, Limit: 100})
	assertStrings(t, "both groups", usageLines(both), "a.go:4 import t1 example.com/TgPath", "a.go:4 string t1")
}

func TestSearchUsageArbitraryRegex(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package p\n\nfunc f() {\n\tFoo(1)\n\tFooo(2)\n\tbar.Baz(3)\n\tFo (4)\n\tfoo(5)\n}\n"})
	for _, tc := range []struct {
		name string
		q    Query
		want []string
	}{
		{"repetition", Query{Pattern: `Fo+\(`}, []string{
			"a.go:4 possible_call t1 Foo syntactic-call", "a.go:5 possible_call t1 Fooo syntactic-call",
		}},
		{"alternation", Query{Pattern: `Baz|Fooo`}, []string{
			"a.go:5 possible_call t1 Fooo syntactic-call", "a.go:6 possible_call t1 Baz syntactic-call",
		}},
		{"case-insensitive literal", Query{Pattern: `foo(`, Literal: true, CaseInsensitive: true}, []string{
			"a.go:4 possible_call t1 Foo syntactic-call", "a.go:8 possible_call t1 foo syntactic-call",
		}},
		{"mid-identifier", Query{Pattern: `oo\(`}, []string{
			"a.go:4 possible_call t1 Foo syntactic-call", "a.go:5 possible_call t1 Fooo syntactic-call",
			"a.go:8 possible_call t1 foo syntactic-call",
		}},
	} {
		tc.q.Kinds, tc.q.Limit = []string{KindPossibleCall}, 100
		assertStrings(t, tc.name, usageLines(h.usage(h.usageOpts(repo), tc.q)), tc.want...)
	}
}

// usageCallFiles returns n Go files f000.go... whose body lines are body.
func usageCallFiles(n int, body string) map[string]string {
	files := map[string]string{}
	for i := 0; i < n; i++ {
		files[fmt.Sprintf("f%03d.go", i)] = "package p\n\nfunc f() {\n\t" + body + "\n}\n"
	}
	return files
}

func TestSearchUsageEarlyExit(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, usageCallFiles(5, "TgCall()"))
	kinds := []string{KindPossibleCall}

	// Tier 1 rows reach Offset+Limit+1 at the third file of five.
	res := h.usage(h.usageOpts(repo), Query{Pattern: "TgCall", Kinds: kinds, Offset: 1, Limit: 1})
	if res.Confirmed != 3 || len(res.Notes) == 0 || res.Notes[0] != usageEarlyExitNote || !LowerBoundNote(res.Notes[0]) {
		t.Fatalf("early exit: confirmed %d notes %q", res.Confirmed, res.Notes)
	}
	assertStrings(t, "early rows", usageLines(res),
		"f000.go:4 possible_call t1 TgCall syntactic-call", "f001.go:4 possible_call t1 TgCall syntactic-call")

	// Reaching the threshold at the last file leaves the counts exact.
	exact := h.usage(h.usageOpts(repo), Query{Pattern: "TgCall", Kinds: kinds, Limit: 4})
	if exact.Confirmed != 5 || len(exact.Rows) != 4 {
		t.Fatalf("exact: confirmed %d rows %d", exact.Confirmed, len(exact.Rows))
	}
	assertStrings(t, "exact notes", exact.Notes, UsageNotePossibleCall)
	if !res.Incomplete || exact.Incomplete {
		t.Fatalf("incomplete: early exit %v, full classification %v", res.Incomplete, exact.Incomplete)
	}

	// Tier 2 rows never stop classification.
	t2 := newGitRepo(t, usageCallFiles(5, "run(TgCb)"))
	cand := h.usage(h.usageOpts(t2), Query{Pattern: "TgCb", Kinds: kinds, Limit: 1})
	if cand.Confirmed != 0 || cand.Candidates != 5 || len(cand.Rows) != 1 {
		t.Fatalf("tier 2: %d/%d rows %d", cand.Confirmed, cand.Candidates, len(cand.Rows))
	}
	assertStrings(t, "tier 2 notes", cand.Notes, UsageNotePossibleCall)
}

func TestSearchUsageFileCap(t *testing.T) {
	h := newUsageHarness(t, "go")
	files := usageCallFiles(UsageFileCap+5, "run(TgCb)")
	files["zz.txt"] = "no match here\n"
	repo := newGitRepo(t, files)
	res := h.usage(h.usageOpts(repo), Query{Pattern: "TgCb", Kinds: []string{KindPossibleCall}, Offset: 2, Limit: 3})
	if res.Candidates != UsageFileCap || res.Confirmed != 0 {
		t.Fatalf("counts %d/%d", res.Confirmed, res.Candidates)
	}
	if len(res.Notes) == 0 || res.Notes[0] != usageFileCapNote || !LowerBoundNote(res.Notes[0]) {
		t.Fatalf("notes %q", res.Notes)
	}
	var want []string
	for i := 0; i < 5; i++ {
		want = append(want, fmt.Sprintf("f%03d.go:4 possible_call t2 TgCb possible-call", i))
	}
	assertStrings(t, "retained rows", usageLines(res), want...)

	// The cap keeps the full text fallback, which reaches the files past it.
	text := func(repo *gitRepo, res UsageResult) ([]Row, int) {
		t.Helper()
		q := Result{Status: res.Status, Notes: res.Notes}.WithUsageFailures(res).TextQuery(Query{Pattern: "TgCb", Offset: UsageFileCap, Limit: 10}, true)
		return searchTextT(t, h.usageOpts(repo), q, true)
	}
	rows, n := text(repo, res)
	assertStrings(t, "text fallback past the cap", textHits(rows),
		"f200.go:4:\trun(TgCb)", "f201.go:4:\trun(TgCb)", "f202.go:4:\trun(TgCb)", "f203.go:4:\trun(TgCb)", "f204.go:4:\trun(TgCb)")
	if n != UsageFileCap+5 {
		t.Fatalf("text fallback count %d, want %d", n, UsageFileCap+5)
	}

	// Exactly UsageFileCap matching files is not capped.
	under := newGitRepo(t, usageCallFiles(UsageFileCap, "run(TgCb)"))
	full := h.usage(h.usageOpts(under), Query{Pattern: "TgCb", Kinds: []string{KindPossibleCall}, Limit: 1})
	if full.Candidates != UsageFileCap {
		t.Fatalf("uncapped candidates %d", full.Candidates)
	}
	if !res.Incomplete || full.Incomplete {
		t.Fatalf("incomplete: capped %v, uncapped %v", res.Incomplete, full.Incomplete)
	}
	for _, n := range full.Notes {
		if LowerBoundNote(n) {
			t.Fatalf("uncapped notes %q", full.Notes)
		}
	}
	if rows, n := text(under, full); len(rows) != 0 || n != 0 {
		t.Fatalf("uncapped search kept the full text fallback: %q, count %d", textHits(rows), n)
	}
}

func TestSearchUsageParseSlotsBoundConcurrentSearches(t *testing.T) {
	h := newUsageHarness(t, "go")
	h.m.slots = make(chan struct{}, 2)
	limit := cap(h.m.slots)
	gate := newParseGate(2)
	type run struct {
		ctx    context.Context
		cancel context.CancelFunc
		opts   Options
		done   chan struct{}
		res    UsageResult
		err    error
	}
	runs := make([]*run, 2)
	for i := range runs {
		ctx, cancel := context.WithCancel(context.Background())
		runs[i] = &run{
			ctx: withParseHook(ctx, gate.hook(ctx, i)), cancel: cancel,
			opts: h.usageOpts(newGitRepo(t, usageCallFiles(limit+2, "run(TgCb)"))), done: make(chan struct{}),
		}
	}
	t.Cleanup(func() {
		gate.release()
		for _, r := range runs {
			r.cancel()
			wstestutil.WaitSignal(t, "usage search joined", r.done)
		}
	})
	for _, r := range runs {
		go func() {
			defer close(r.done)
			r.res, r.err = h.m.SearchUsage(r.ctx, r.opts, Query{Pattern: "TgCb", Kinds: []string{KindPossibleCall}, Limit: 100}, true)
		}()
	}
	wstestutil.Wait(t, "parses fill the shared slots", func() (bool, string) {
		in, _, per, _ := gate.state()
		return in == limit && len(h.m.slots) == limit, fmt.Sprintf("in-slot %d per search %v, held %d", in, per, len(h.m.slots))
	})
	gate.release()
	for i, r := range runs {
		wstestutil.WaitSignal(t, "usage search finished", r.done)
		if r.err != nil || r.res.Candidates != limit+2 {
			t.Fatalf("search %d: %+v, %v", i, r.res, r.err)
		}
		var paths []string
		for _, row := range r.res.Rows {
			paths = append(paths, row.Path)
		}
		if !sort.StringsAreSorted(paths) || len(paths) != limit+2 {
			t.Fatalf("search %d rows out of path order: %q", i, paths)
		}
	}
	if _, maxSeen, _, entered := gate.state(); maxSeen != limit || entered[0] != limit+2 || entered[1] != limit+2 {
		t.Fatalf("max in-slot parses %d (cap %d), entered %v", maxSeen, limit, entered)
	}
	if held := len(h.m.slots); held != 0 {
		t.Fatalf("%d parse slots still held", held)
	}
}

func TestSearchUsageDirtyWorktreeAndNoStore(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package p\n\nfunc f() {\n\tTgOld()\n}\n"})
	q := Query{Pattern: `Tg\w+`, Kinds: []string{KindRef}, Limit: 100}
	assertStrings(t, "committed", usageLines(h.usage(h.usageOpts(repo), q)), "a.go:4 possible_call t1 TgOld syntactic-call")

	repo.write("a.go", "package p\n\nfunc f() {\n\tx := TgNew\n}\n")
	repo.write("b.go", "package p\n\nvar _ TgUntracked\n")
	assertStrings(t, "dirty", usageLines(h.usage(h.usageOpts(repo), q)),
		"a.go:4 ref t1 TgNew", "b.go:3 type_ref t1 TgUntracked")

	if _, err := os.Stat(h.shared); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("shared dir was created: %v", err)
	}
	for _, dir := range []string{h.cache, repo.root} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && strings.HasPrefix(d.Name(), "code-index") {
				return fmt.Errorf("store file %s", p)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := cloneCount(h.m); n != 0 {
		t.Fatalf("usage search opened %d clone stores", n)
	}
}

func TestSearchUsageGrammarUnavailable(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"a.go":  "package p\n\nfunc f() { TgCall() }\n",
		"b.py":  "TgCall()\n",
		"c.py":  "TgCall()\n",
		"d.txt": "TgCall()\n",
	})
	q := Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall}, Limit: 100}

	// No cache root and no local python grammar: python is offline.
	opts := h.usageOpts(repo)
	opts.CacheRoot = ""
	res := h.usage(opts, q)
	assertStrings(t, "classified", usageLines(res), "a.go:3 possible_call t1 TgCall syntactic-call")
	if res.Status != grammarOffline {
		t.Fatalf("status %q notes %q", res.Status, res.Notes)
	}
	assertStrings(t, "offline notes", res.Notes,
		"grammar offline for python: 2 candidate files left to text search",
		"Files not read for classification (1) may hold matches. They lack a code grammar or exceed 2 MiB and are left to text search",
		UsageNotePossibleCall)
	if !res.Incomplete {
		t.Fatal("offline grammar and text-only candidates reported complete")
	}

	// An unusable local python grammar is partial.
	if err := os.WriteFile(filepath.Join(h.local, "python.bin"), []byte("not a grammar"), 0o644); err != nil {
		t.Fatal(err)
	}
	res = h.usage(h.usageOpts(repo), q)
	if res.Status != grammarPartial || !strings.Contains(strings.Join(res.Notes, "\n"), "grammar partial for python: 2 candidate files") {
		t.Fatalf("status %q notes %q", res.Status, res.Notes)
	}
	assertStrings(t, "partial rows", usageLines(res), "a.go:3 possible_call t1 TgCall syntactic-call")
}

func TestSearchUsageDisabledAndArguments(t *testing.T) {
	h := newUsageHarness(t, "go")
	res, err := h.m.SearchUsage(context.Background(), Options{Disabled: true}, Query{Pattern: "x", Kinds: []string{KindRef}}, true)
	if err != nil || res.Status != snapshotDisabled || len(res.Rows) != 0 || res.Confirmed+res.Candidates != 0 || !res.Incomplete {
		t.Fatalf("disabled: %+v, %v", res, err)
	}
	for _, tc := range []struct {
		opts Options
		q    Query
	}{
		{Options{Root: "rel"}, Query{Pattern: "x", Kinds: []string{KindRef}}},
		{Options{Root: t.TempDir()}, Query{Pattern: "", Kinds: []string{KindRef}}},
		{Options{Root: t.TempDir()}, Query{Pattern: "(", Kinds: []string{KindRef}}},
		{Options{Root: t.TempDir()}, Query{Pattern: "x", Kinds: []string{KindRef}, Offset: -1}},
	} {
		if _, err := h.m.SearchUsage(context.Background(), tc.opts, tc.q, true); err == nil {
			t.Errorf("SearchUsage(%+v, %q) succeeded", tc.opts, tc.q.Pattern)
		}
	}
	// Only Group A kinds: nothing to classify, no git run.
	if res, err := h.m.SearchUsage(context.Background(), Options{Root: t.TempDir()}, Query{Pattern: "x", Kinds: []string{"fn"}}, true); err != nil || len(res.Rows) != 0 || len(res.Notes) != 0 {
		t.Fatalf("group A only: %+v, %v", res, err)
	}
}

func TestSearchUsageGuardAndCancellation(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"a.go":      "package p\n\nfunc f() { TgCall() }\n",
		"hidden.go": "package p\n\nfunc g() { TgCall() }\n",
		"broken.go": "package p\n\nfunc g() { TgCall() }\n",
	})
	opts := h.usageOpts(repo)
	opts.OpenDirty = func(p string) (*os.File, error) {
		switch filepath.Base(p) {
		case "hidden.go":
			return nil, fs.ErrNotExist
		case "broken.go":
			return nil, fs.ErrPermission
		}
		return os.Open(p)
	}
	res := h.usage(opts, Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall}, Limit: 100})
	assertStrings(t, "rows", usageLines(res), "a.go:3 possible_call t1 TgCall syntactic-call")
	assertStrings(t, "notes", res.Notes,
		"usage search incomplete (1 files unreadable, denied, or changed during the search); usage counts are lower bounds",
		UsageNotePossibleCall)
	if res.Status != "" || !res.Incomplete {
		t.Fatalf("status %q incomplete %v", res.Status, res.Incomplete)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.m.SearchUsage(ctx, h.usageOpts(repo), Query{Pattern: "TgCall", Kinds: []string{KindRef}}, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search: %v", err)
	}
	if err := h.m.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.SearchUsage(context.Background(), h.usageOpts(repo), Query{Pattern: "TgCall", Kinds: []string{KindRef}}, true); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed manager: %v", err)
	}
}

const usageCppHeader = `int TgProto(int);
class TgCls {
public:
  void TgMember();
  ~TgCls();
  int TgField;
  TgCls& operator=(const TgCls&);
  void (*TgFp)(int);
};
`

const usageCppSource = `#include "a.h"
void TgCls::TgMember() {}
TgCls::~TgCls() {}
template <class T> struct TgTpl { void TgM(); };
template <class T> void TgTpl<T>::TgM() {}
int TgProto(int x) { return x; }
int Cls::TgStatic;
void use(TgCls& o) {
  TgProto(1);
  o.TgMember();
  o.TgCls::TgMember();
  run(TgProto);
  int y = o.TgField;
}
`

const usageCFixture = `int TgProto(int);
int (*TgFp)(int);
int TgVar;
int TgProto(int x) { return TgVar; }
void use(void) {
  TgProto(1);
  run(TgVar);
}
`

// TestSearchUsageCppDefinitionSites pins the C/C++ reachability mirror: every
// name Group A extracts (prototypes, member declarations, out-of-line and
// destructor definitions) is no Group B row, while calls and references stay.
func TestSearchUsageCppDefinitionSites(t *testing.T) {
	h := newUsageHarness(t, "cpp", "c")
	repo := newGitRepo(t, map[string]string{"a.h": usageCppHeader, "a.cpp": usageCppSource, "b.c": usageCFixture})
	res := h.usage(h.usageOpts(repo), Query{Pattern: `Tg\w+`, Kinds: []string{KindRef}, Limit: 100})
	assertStrings(t, "cpp rows", usageLines(res),
		// Definition names (prototypes, member declarations, out-of-line,
		// destructor, and template methods) yield no row; the qualifier scope
		// and function-pointer variables stay references.
		"a.cpp:2 ref t1 TgCls",
		"a.cpp:3 ref t1 TgCls",
		"a.cpp:5 type_ref t1 TgTpl",
		"a.cpp:7 ref t1 TgStatic",
		"a.cpp:8 type_ref t1 TgCls",
		"a.cpp:9 possible_call t1 TgProto syntactic-call",
		"a.cpp:10 possible_call t1 TgMember syntactic-call",
		"a.cpp:11 possible_call t1 TgMember syntactic-call",
		"a.cpp:11 ref t1 TgCls",
		"a.cpp:13 ref t1 TgField",
		"a.h:6 ref t1 TgField",
		"a.h:7 type_ref t1 TgCls",
		"a.h:8 ref t1 TgFp",
		"b.c:2 ref t1 TgFp",
		"b.c:3 ref t1 TgVar",
		"b.c:4 ref t1 TgVar",
		"b.c:6 possible_call t1 TgProto syntactic-call",
		"a.cpp:12 possible_call t2 TgProto possible-call",
		"b.c:7 possible_call t2 TgVar possible-call",
	)
}

// Every degradation that leaves a candidate unclassified marks the result
// incomplete, including those a real search cannot produce cheaply.
func TestUsageResultIncomplete(t *testing.T) {
	h := newUsageHarness(t, "go")
	for _, tc := range []struct {
		name    string
		degrade func(u *usageRun)
		want    bool
	}{
		{"clean", func(*usageRun) {}, false},
		{"file cap", func(u *usageRun) { u.capHit = true }, true},
		{"early exit", func(u *usageRun) { u.early = true }, true},
		{"row cap", func(u *usageRun) { u.retain, u.counts[1] = RowCap, RowCap+1 }, true},
		{"rows within the cap", func(u *usageRun) { u.retain, u.counts[0] = RowCap, RowCap }, false},
		{"grammar status", func(u *usageRun) { u.pending[grammarOffline] = map[string]int{"go": 1} }, true},
		{"parse failure", func(u *usageRun) { u.failed = 1 }, true},
		{"skipped", func(u *usageRun) { u.skipped = 1 }, true},
		{"oversize", func(u *usageRun) { u.oversize = 1 }, true},
		{"scan budget", func(u *usageRun) { u.budgetHit = true }, true},
		{"text only", func(u *usageRun) { u.textOnly = 1 }, true},
	} {
		u := &usageRun{loader: h.m.grammarLoader(), ts: &textScan{lim: defaultTextLimits}, pending: map[string]map[string]int{}}
		tc.degrade(u)
		if got := u.result().Incomplete; got != tc.want {
			t.Errorf("%s: incomplete %v, want %v", tc.name, got, tc.want)
		}
	}
}
