package wscodeindex

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

// scopeIncludeLog is an Include that admits every path and records each one it
// was asked about, so a test can prove git never listed a path.
type scopeIncludeLog struct {
	mu   sync.Mutex
	seen []string
}

func (l *scopeIncludeLog) include(rel string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen = append(l.seen, rel)
	return true
}

func (l *scopeIncludeLog) paths() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := slices.Clone(l.seen)
	sort.Strings(out)
	return out
}

// scopeFixture holds one matching line per file. globName carries * ? and
// [ where the platform allows them in file names; g/ab.txt is a file its
// glob spelling would also match.
func scopeFixture() (files map[string]string, globName string) {
	globName = "g/[a]*?.txt"
	if runtime.GOOS == "windows" {
		globName = "g/[a]b.txt" // * and ? are not file name runes there
	}
	files = map[string]string{}
	for _, p := range []string{"dir.txt", "dir/a.txt", "dir/sub/b.txt", "dir-x/c.txt", "dir2/d.txt", globName, "g/ab.txt", "g/xa.txt"} {
		files[p] = "hello " + p + "\n"
	}
	return files, globName
}

func TestTextGrepArgsPathspec(t *testing.T) {
	tp := textPattern{prefilter: []string{"hello"}}
	pathspecs := func(q Query) (options, specs []string) {
		t.Helper()
		args := textGrepArgs(tp, true, q)
		i := slices.Index(args, "--")
		if i < 0 {
			t.Fatalf("argv has no --: %q", args)
		}
		return args[:i], args[i+1:]
	}
	var excludes []string
	for _, ext := range textBinaryExts {
		excludes = append(excludes, ":(exclude,icase)*"+ext)
	}
	options, specs := pathspecs(Query{})
	assertStrings(t, "unscoped pathspecs", specs, excludes...)
	for _, scope := range []string{"dir", "g/[a]*?.txt", ":(top)x", ":!a(b)"} {
		scopedOptions, specs := pathspecs(Query{Scope: scope, ScopeFile: true})
		assertStrings(t, scope+" pathspecs", specs, append([]string{":(literal)" + scope}, excludes...)...)
		assertStrings(t, scope+" options", scopedOptions, options...)
	}
	// Naming one binary file lists it; a directory of that name does not.
	_, specs = pathspecs(Query{Scope: "lib/x.DLL", ScopeFile: true})
	assertStrings(t, "binary file pathspecs", specs, ":(literal)lib/x.DLL")
	_, specs = pathspecs(Query{Scope: "lib/x.DLL"})
	assertStrings(t, "binary-named directory pathspecs", specs, append([]string{":(literal)lib/x.DLL"}, excludes...)...)

	// Every other code-index git run still forces literal pathspecs.
	if !slices.Contains(gitSafeEnv, "GIT_LITERAL_PATHSPECS=1") {
		t.Fatalf("git runs no longer force literal pathspecs: %q", gitSafeEnv)
	}
}

// Only the listing's own runner drops the pathspec variables, whatever the
// caller's environment sets; the rest of the safe environment stays.
func TestTextGrepBinaryPathspecEnv(t *testing.T) {
	env := []string{"KEEP=1", "GIT_DIR=elsewhere", "GIT_LITERAL_PATHSPECS=1", "GIT_GLOB_PATHSPECS=1",
		"GIT_NOGLOB_PATHSPECS=1", "Git_Icase_Pathspecs=1"}
	input := slices.Clone(env)
	assertStrings(t, "listing environment", newTextGrepGit(t.TempDir(), env).runner.Environ(),
		"KEEP=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	if got := newCodeGit(t.TempDir(), env).runner.Environ(); !slices.Contains(got, "GIT_LITERAL_PATHSPECS=1") {
		t.Fatalf("other git runs lost literal pathspecs: %q", got)
	}
	assertStrings(t, "caller environment", env, input...)
}

func TestSearchTextScopePathspec(t *testing.T) {
	files, globName := scopeFixture()
	repo := newGitRepo(t, files)
	repo.write("dir/untracked.txt", "hello untracked\n")

	cases := []struct {
		scope string
		file  bool
		want  []string
	}{
		{"dir", false, []string{"dir/a.txt", "dir/sub/b.txt", "dir/untracked.txt"}},
		{"dir/sub", false, []string{"dir/sub/b.txt"}},
		{"dir/a.txt", true, []string{"dir/a.txt"}},
		{globName, true, []string{globName}},
	}
	if runtime.GOOS != "windows" { // ':' is not a file name rune there
		// A leading ':' is a plain rune, never pathspec magic, also when the
		// name spells magic that would match other files.
		for _, name := range []string{":magic.txt", ":(top)dir.txt", ":(exclude)dir", ":!a(*)?.txt"} {
			repo.write(name, "hello magic\n")
			cases = append(cases, struct {
				scope string
				file  bool
				want  []string
			}{name, true, []string{name}})
		}
	}
	for _, tc := range cases {
		log := &scopeIncludeLog{}
		rows, n := searchTextT(t, textOpts(repo), Query{Pattern: "hello", Limit: 100, Scope: tc.scope, ScopeFile: tc.file, Include: log.include}, true)
		var got []string
		for _, r := range rows {
			got = append(got, r.Path)
		}
		sort.Strings(got)
		assertStrings(t, tc.scope+" rows", got, tc.want...)
		// git never listed anything outside the scope: Include saw exactly it.
		assertStrings(t, tc.scope+" listed", log.paths(), tc.want...)
		if n != len(tc.want) {
			t.Fatalf("%s: count %d, want %d", tc.scope, n, len(tc.want))
		}
	}
	if _, _, err := SearchText(context.Background(), textOpts(repo), Query{Pattern: "hello", Scope: "../repo"}, true); err == nil {
		t.Fatal("SearchText accepted a non-local scope")
	}
}

func TestSearchTextSkipIndexed(t *testing.T) {
	files := map[string]string{
		"a.go":        "package a // hello\n",
		"web/b.ts":    "// hello\n",
		"doc.md":      "hello doc\n",
		"cfg.yaml":    "k: hello\n",
		"vendor/v.go": "package v // hello\n",
		"app.min.js":  "hello()\n",
		// Indexable, but over maxExtractSourceBytes: the index never maps
		// it, so the text tier keeps it.
		"gen/big.go": "package gen // hello\n" + strings.Repeat("// padding line\n", maxExtractSourceBytes/16+1),
	}
	repo := newGitRepo(t, files)
	var want, listed []string
	for p, body := range files {
		listed = append(listed, p)
		if !Indexable(p) || len(body) > maxExtractSourceBytes {
			want = append(want, p)
		}
	}
	sort.Strings(want)
	sort.Strings(listed)
	if !Indexable("gen/big.go") || !slices.Contains(want, "gen/big.go") {
		t.Fatal("gen/big.go is not an oversized indexable file; fixture assumption broken")
	}
	for _, p := range []string{"doc.md", "cfg.yaml"} {
		if !slices.Contains(want, p) {
			t.Fatalf("%s is indexable; fixture assumption broken", p)
		}
	}
	for _, p := range []string{"a.go", "web/b.ts"} {
		if slices.Contains(want, p) {
			t.Fatalf("%s is not indexable; fixture assumption broken", p)
		}
	}
	log := &scopeIncludeLog{}
	rows, n := searchTextT(t, textOpts(repo), Query{Pattern: "hello", Limit: 100, SkipIndexed: true, Include: log.include}, true)
	var got []string
	for _, r := range rows {
		got = append(got, r.Path)
	}
	sort.Strings(got)
	assertStrings(t, "rows", got, want...)
	// The skip follows Include and the Lstat that reads the size.
	assertStrings(t, "include calls", log.paths(), listed...)
	if n != len(want) {
		t.Fatalf("count %d, want %d", n, len(want))
	}
	// Without SkipIndexed every file answers.
	if _, all := searchTextT(t, textOpts(repo), Query{Pattern: "hello", Limit: 100}, true); all != len(files) {
		t.Fatalf("unfiltered count %d, want %d", all, len(files))
	}
}

// exactNameRepo holds, for the names Name, A and B: a failed C++ file, an
// oversized one, a healthy one, and markdown. Line 1 of each names them inside
// a longer line, line 2 is Name alone, and the failed file adds longer names.
func exactNameRepo(t *testing.T) *gitRepo {
	t.Helper()
	body := "void Name(); int A; x->B();\nName\n"
	big := body + strings.Repeat("// padding line\n", maxExtractSourceBytes/16+1)
	if len(big) <= maxExtractSourceBytes {
		t.Fatal("big.h is not oversized; fixture assumption broken")
	}
	for p, want := range map[string]bool{"failed.cpp": true, "healthy.cpp": true, "big.h": true, "doc.md": false} {
		if Indexable(p) != want {
			t.Fatalf("Indexable(%s) != %v; fixture assumption broken", p, want)
		}
	}
	return newGitRepo(t, map[string]string{
		"failed.cpp":  body + "void NameLong(); int xName, AB, B2;\n",
		"big.h":       big,
		"healthy.cpp": body,
		"doc.md":      body,
	})
}

// exactNameQuery is the narrowed query of an index that did not serve
// failed.cpp.
func exactNameQuery(pattern string) Query {
	q := Query{Pattern: pattern, Limit: 100, SkipIndexed: true, ExactName: true}
	q.failed.add("failed.cpp")
	return q
}

func searchLinesT(t *testing.T, repo *gitRepo, q Query) []string {
	t.Helper()
	rows, n := searchTextT(t, textOpts(repo), q, true)
	if n != len(rows) {
		t.Fatalf("%q: count %d, rows %d", q.Pattern, n, len(rows))
	}
	var got []string
	for _, r := range rows {
		got = append(got, fmt.Sprintf("%s:%d", r.Path, r.Start))
	}
	sort.Strings(got)
	return got
}

func TestSearchTextExactNameUnservedFiles(t *testing.T) {
	repo := exactNameRepo(t)
	// Name matches as a word in unserved code files only. Longer names never
	// match, the healthy file is not read, and markdown keeps its anchors.
	assertStrings(t, "single name", searchLinesT(t, repo, exactNameQuery("^Name$")),
		"big.h:1", "big.h:2", "doc.md:2", "failed.cpp:1", "failed.cpp:2")
	// No line is A or B alone, so markdown has no row.
	assertStrings(t, "alternation", searchLinesT(t, repo, exactNameQuery("^(A|B)$")),
		"big.h:1", "failed.cpp:1")
}

func TestSearchTextExactNameKeepsWholeLines(t *testing.T) {
	repo := exactNameRepo(t)
	degraded := exactNameQuery("^Name$")
	degraded.SkipIndexed = false
	assertStrings(t, "full fallback", searchLinesT(t, repo, degraded),
		"big.h:2", "doc.md:2", "failed.cpp:2", "healthy.cpp:2")
	plain := exactNameQuery("^Name$")
	plain.ExactName = false
	assertStrings(t, "ExactName false", searchLinesT(t, repo, plain),
		"big.h:2", "doc.md:2", "failed.cpp:2")

	repo.write("failed.cpp", "void Name();\n// ^Name$\n")
	literal := exactNameQuery("^Name$")
	literal.Literal = true
	assertStrings(t, "literal", searchLinesT(t, repo, literal), "failed.cpp:2")
}

func TestSearchTextExactNameCaseInsensitive(t *testing.T) {
	repo := newGitRepo(t, map[string]string{
		"failed.cpp": "void NAME();\nvoid name();\nvoid NameLong();\n",
		"doc.md":     "void NAME();\nnAmE\n",
	})
	q := exactNameQuery("^Name$")
	assertStrings(t, "case sensitive", searchLinesT(t, repo, q))
	q.CaseInsensitive = true
	assertStrings(t, "case folded", searchLinesT(t, repo, q), "doc.md:2", "failed.cpp:1", "failed.cpp:2")
}

func TestSearchTextExactNameExcludedAndPaged(t *testing.T) {
	repo := newGitRepo(t, map[string]string{
		"failed.cpp": "void Name();\nName();\nint NameLong;\nreturn Name;\nName\n",
	})
	q := exactNameQuery("^Name$")
	// A classified row already shows line 2.
	q.textExcluded = map[rowLine]struct{}{{"failed.cpp", 2}: {}}
	for offset, want := range []string{"failed.cpp:1:void Name();", "failed.cpp:4:return Name;", "failed.cpp:5:Name"} {
		q.Offset, q.Limit = offset, 1
		rows, n := searchTextT(t, textOpts(repo), q, true)
		assertStrings(t, fmt.Sprintf("page %d", offset), textHits(rows), want)
		if n != 3 {
			t.Fatalf("page %d: count %d, want 3", offset, n)
		}
	}
}

func TestSearchUsageScopePathspec(t *testing.T) {
	h := newUsageHarness(t, "go")
	src := "package p\n\nfunc f() { TgCall() }\n"
	repo := newGitRepo(t, map[string]string{"in/a.go": src, "in2/b.go": src, "in.go": src, "in/sub/c.go": src})
	cases := []struct {
		scope string
		file  bool
		want  []string
	}{
		{"in", false, []string{"in/a.go:3 possible_call t1 TgCall syntactic-call", "in/sub/c.go:3 possible_call t1 TgCall syntactic-call"}},
		{"in/a.go", true, []string{"in/a.go:3 possible_call t1 TgCall syntactic-call"}},
	}
	for _, tc := range cases {
		log := &scopeIncludeLog{}
		res := h.usage(h.usageOpts(repo), Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall}, Limit: 100,
			Scope: tc.scope, ScopeFile: tc.file, Include: log.include})
		assertStrings(t, tc.scope+" rows", usageLines(res), tc.want...)
		for _, p := range log.paths() {
			if p != tc.scope && !strings.HasPrefix(p, tc.scope+"/") {
				t.Fatalf("%s: git listed %s outside the scope", tc.scope, p)
			}
		}
	}
	if _, err := h.m.SearchUsage(context.Background(), h.usageOpts(repo), Query{Pattern: "TgCall", Kinds: []string{KindRef}, Scope: "/in"}, true); err == nil {
		t.Fatal("SearchUsage accepted a non-local scope")
	}
}
