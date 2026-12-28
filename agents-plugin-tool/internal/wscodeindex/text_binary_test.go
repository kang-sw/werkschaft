package wscodeindex

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// The list is a product decision: a new entry hides files of that name from
// text search, so a change must show up here too.
func TestTextBinaryExtsExact(t *testing.T) {
	assertStrings(t, "textBinaryExts", textBinaryExts, strings.Fields(`
		.dll .exe .lib .pdb .so .dylib .a .o .bin .wasm
		.onnx .pt .pth .safetensors .gguf
		.zip .tar .gz .7z .rar
		.png .jpg .jpeg .gif .webp .ico .bmp .pdf .mp3 .mp4 .wav
		.ttf .otf .woff .woff2`)...)
	for _, ext := range []string{".obj", ".ts", ".svg", ".xml", ".json"} {
		if slices.Contains(textBinaryExts, ext) {
			t.Errorf("%s can be text but is excluded", ext)
		}
	}
}

// binaryQuery returns q with a log of the paths git listed and a count of
// OnBinaryExclusion calls.
func binaryQuery(q Query) (Query, *scopeIncludeLog, *int) {
	log, notes := &scopeIncludeLog{}, new(int)
	q.Include = log.include
	q.OnBinaryExclusion = func() { *notes++ }
	if q.Limit == 0 {
		q.Limit = 100
	}
	return q, log, notes
}

// The excluded files here hold plain text, so only their names keep git from
// listing them.
func TestSearchTextBinaryExclusion(t *testing.T) {
	kept := []string{"mesh.obj", "main.ts", "icon.svg", "doc.xml", "data.json", "dll", "x.dll.txt", "pkg.bin/a.txt", "pkg.bin/sub/b.txt"}
	files := map[string]string{}
	for _, p := range kept {
		files[p] = "hello\n"
	}
	for _, ext := range textBinaryExts {
		files["low/f"+ext] = "hello\n"
		files["up/deep/F"+strings.ToUpper(ext)] = "hello\n"
	}
	repo := newGitRepo(t, files)
	repo.write("new.Dll", "hello\n")
	repo.write("pkg.bin/new.txt", "hello\n")
	kept = append(kept, "pkg.bin/new.txt")
	sort.Strings(kept)

	opts := textOpts(repo)
	inherited := textOpts(repo)
	inherited.Env = append(slices.Clone(repo.env), "GIT_LITERAL_PATHSPECS=1", "GIT_GLOB_PATHSPECS=1", "GIT_NOGLOB_PATHSPECS=1", "GIT_ICASE_PATHSPECS=1")
	for _, tc := range []struct {
		name  string
		opts  Options
		q     Query
		want  []string
		notes int
	}{
		{"worktree", opts, Query{}, kept, 1},
		{"inherited pathspec variables", inherited, Query{}, kept, 1},
		{"inherited icase and a scope", inherited, Query{Scope: "PKG.bin"}, nil, 1},
		{"directory of excluded files", opts, Query{Scope: "low"}, nil, 1},
		{"directory with a binary name", opts, Query{Scope: "pkg.bin"}, []string{"pkg.bin/a.txt", "pkg.bin/new.txt", "pkg.bin/sub/b.txt"}, 1},
		{"text file", opts, Query{Scope: "mesh.obj", ScopeFile: true}, []string{"mesh.obj"}, 1},
		{"binary file", opts, Query{Scope: "low/f.dll", ScopeFile: true}, []string{"low/f.dll"}, 0},
		{"binary file, upper case", opts, Query{Scope: "up/deep/F.WOFF2", ScopeFile: true}, []string{"up/deep/F.WOFF2"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.q.Pattern = "hello"
			q, log, notes := binaryQuery(tc.q)
			_, n := searchTextT(t, tc.opts, q, true)
			assertStrings(t, "listed", log.paths(), tc.want...)
			if n != len(tc.want) || *notes != tc.notes {
				t.Fatalf("count %d, exclusions reported %d times; want %d and %d", n, *notes, len(tc.want), tc.notes)
			}
		})
	}
}

// The report means that git was run with exclusions: before its first path,
// and not at all when no git runs.
func TestSearchTextBinaryExclusionReport(t *testing.T) {
	repo := newGitRepo(t, map[string]string{"a.txt": "hello\n"})
	q, log, notes := binaryQuery(Query{Pattern: "hello"})
	q.OnBinaryExclusion = func() {
		*notes++
		if len(log.paths()) != 0 {
			t.Error("reported after git listed a path")
		}
	}
	searchTextT(t, textOpts(repo), q, true)
	if *notes != 1 || len(log.paths()) != 1 {
		t.Fatalf("reported %d times, listed %q", *notes, log.paths())
	}

	q, _, notes = binaryQuery(Query{Pattern: "absent"})
	if _, n := searchTextT(t, textOpts(repo), q, true); n != 0 || *notes != 1 {
		t.Fatalf("no match: count %d, reported %d times", n, *notes)
	}

	q, _, notes = binaryQuery(Query{Pattern: "hello\nworld"})
	searchTextT(t, textOpts(repo), q, true)
	if *notes != 0 {
		t.Fatal("reported for a pattern no line can match")
	}

	q, _, notes = binaryQuery(Query{Pattern: "hello"})
	lim := defaultTextLimits
	lim.after = func(_ time.Duration, expire func()) func() bool {
		expire()
		return func() bool { return false }
	}
	if _, _, err := searchText(context.Background(), textOpts(repo), q, true, lim); !errors.Is(err, ErrTextTimeLimit) || *notes != 0 {
		t.Fatalf("expired before git: err %v, reported %d times", err, *notes)
	}
}

func TestSearchUsageBinaryExclusion(t *testing.T) {
	h := newUsageHarness(t, "go")
	src := "package p\n\nfunc f() { TgCall() }\n"
	repo := newGitRepo(t, map[string]string{"in/a.go": src, "in/b.dll": src, "in/c.PDB": src})
	for _, tc := range []struct {
		name   string
		q      Query
		listed []string
		rows   int
		notes  int
	}{
		{"worktree", Query{}, []string{"in/a.go"}, 1, 1},
		{"directory", Query{Scope: "in"}, []string{"in/a.go"}, 1, 1},
		{"binary file", Query{Scope: "in/c.PDB", ScopeFile: true}, []string{"in/c.PDB"}, 0, 0},
		{"impossible", Query{Pattern: "TgCall\nx"}, nil, 0, 0},
	} {
		if tc.q.Pattern == "" {
			tc.q.Pattern = "TgCall"
		}
		tc.q.Kinds = []string{KindPossibleCall}
		q, log, notes := binaryQuery(tc.q)
		res := h.usage(h.usageOpts(repo), q)
		assertStrings(t, tc.name+" listed", log.paths(), tc.listed...)
		if len(res.Rows) != tc.rows || *notes != tc.notes {
			t.Fatalf("%s: %d rows, reported %d times; want %d and %d", tc.name, len(res.Rows), *notes, tc.rows, tc.notes)
		}
		// The caller owns the disclosure; the result carries none.
		if slices.ContainsFunc(res.Notes, func(n string) bool { return strings.Contains(n, "binary") }) {
			t.Fatalf("%s: notes %q", tc.name, res.Notes)
		}
	}
}
