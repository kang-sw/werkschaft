package wscodeindex

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Matched lines of truncated files, and the text tier that leaves them out.

func lineSet(path string, lines ...int) map[rowLine]struct{} {
	out := map[rowLine]struct{}{}
	for _, n := range lines {
		out[rowLine{path, n}] = struct{}{}
	}
	return out
}

// Every way the pager reads rows records the matched lines of truncated files
// only, whichever page it returns.
func TestPagerMatchedLines(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "go",
		sym(kindFn, "HotOne", "HotOne", "func HotOne()", 3, 4, tierConfirmed),
		sym(kindFn, "HotTwo", "HotTwo", "func HotTwo()", 7, 9, tierCandidate),
		sym(kindFn, "Cold", "Cold", "func Cold()", 11, 12, tierConfirmed))
	for _, p := range []string{"cut.go", "denied.go", "ok.go"} {
		mapPath(t, db, wt, p, "o1", "go", false)
	}
	cut := failedSet("cut.go", "denied.go")
	include := func(p string) bool { return p != "denied.go" }
	for _, tc := range []struct {
		name, pattern string
		rowCap        int
		probed        bool
		truncated     failedPaths
		want          map[rowLine]struct{}
	}{
		{"probe", "Hot", RowCap, true, cut, lineSet("cut.go", 3, 7)},
		{"ordered windows", "Hot", probeOracleCap, false, cut, lineSet("cut.go", 3, 7)},
		{"scan", "H.t", RowCap, false, cut, lineSet("cut.go", 3, 7)},
		{"nothing truncated", "Hot", RowCap, true, failedPaths{}, nil},
		{"overflow", "Hot", RowCap, true, failedPaths{overflow: true}, nil},
		{"outline", "", RowCap, false, cut, nil},
	} {
		for _, offset := range []int{0, 2, 50} {
			pg := mustRunQuery(t, db, "/w/a", Query{Pattern: tc.pattern, Include: include, Offset: offset, Limit: 1, truncated: tc.truncated}, tc.rowCap)
			if probed := pg.probeQueries == 1 && pg.queries == 0; probed != tc.probed {
				t.Fatalf("%s: served by the probe: %v", tc.name, probed)
			}
			if got := pg.result().matchedLines; !maps.Equal(got, tc.want) {
				t.Errorf("%s at %d: lines %v, want %v", tc.name, offset, got, tc.want)
			}
		}
	}
}

// A full set stops growing, so the text tier repeats a line, not loses one.
func TestMatchedLinesBound(t *testing.T) {
	var lines map[rowLine]struct{}
	cut := failedSet("cut.go")
	for n := range RowCap + 5 {
		addRowLine(&lines, cut, "cut.go", n)
	}
	_, last := lines[rowLine{"cut.go", RowCap - 1}]
	_, past := lines[rowLine{"cut.go", RowCap}]
	if len(lines) != RowCap || !last || past {
		t.Fatalf("%d lines, the last kept %v, one past the bound kept %v", len(lines), last, past)
	}
}

func TestMatchedLinesFromUsage(t *testing.T) {
	row := func(p string, n int) Row { return Row{Path: p, Symbol: Symbol{Start: n, End: n}} }
	use := UsageResult{Rows: []Row{row("cut.go", 2), row("cut.go", 9), row("ok.go", 4)}}
	defs := Result{truncated: failedSet("cut.go"), matchedLines: lineSet("cut.go", 2)}
	if got := defs.WithUsageFailures(use).matchedLines; !maps.Equal(got, lineSet("cut.go", 2, 9)) {
		t.Fatalf("merged lines %v", got)
	}
	if !maps.Equal(defs.matchedLines, lineSet("cut.go", 2)) {
		t.Fatalf("the definition result changed: %v", defs.matchedLines)
	}
	if got := (Result{truncated: failedSet("cut.go")}).WithUsageFailures(use).matchedLines; !maps.Equal(got, lineSet("cut.go", 2, 9)) {
		t.Fatalf("lines without definitions %v", got)
	}
	if got := (Result{}).WithUsageFailures(use).matchedLines; len(got) != 0 {
		t.Fatalf("lines without a truncated file %v", got)
	}
}

// Left-out lines are gone before the count and the page window.
func TestSearchTextLeavesOutMatchedLines(t *testing.T) {
	repo := newGitRepo(t, map[string]string{
		"cut.go": "Needle 1\nNeedle 2\nother\nNeedle 4\nNeedle 5\n",
		"doc.md": "Needle 1\nNeedle 2\n",
	})
	res := Result{truncated: failedSet("cut.go"), matchedLines: lineSet("cut.go", 1, 3, 4)}
	all := []string{"cut.go:2:Needle 2", "cut.go:5:Needle 5", "doc.md:1:Needle 1", "doc.md:2:Needle 2"}
	for offset := range len(all) + 2 {
		for _, respectIgnore := range []bool{true, false} { // narrowed, then not
			q := res.TextQuery(Query{Pattern: "Needle", Offset: offset, Limit: 2}, respectIgnore)
			rows, n := searchTextT(t, textOpts(repo), q, respectIgnore)
			if n != len(all) {
				t.Fatalf("offset %d: count %d, want %d", offset, n, len(all))
			}
			assertStrings(t, fmt.Sprintf("offset %d", offset), textHits(rows), all[min(offset, len(all)):min(offset+2, len(all))]...)
		}
	}
	if len(res.matchedLines) != 3 {
		t.Fatalf("the search changed the set: %v", res.matchedLines)
	}
	if q := (Result{}).TextQuery(Query{textExcluded: lineSet("stale.go", 1)}, true); q.textExcluded != nil {
		t.Fatalf("a stale set survived: %v", q.textExcluded)
	}
}

func TestTruncationNotePaths(t *testing.T) {
	if maxExtractSymbols != 20_000 {
		t.Fatalf("the note names 20,000 symbols, the bound is %d", maxExtractSymbols)
	}
	show := func(p string) string { return "/abs/" + p }
	for _, tc := range []struct {
		name  string
		paths []string
		want  string
	}{
		{"one", []string{"a.go"}, ": /abs/a.go"},
		{"three", []string{"c.go", "a.go", "b.go"}, ": /abs/a.go, /abs/b.go, /abs/c.go"},
		{"five", []string{"e.go", "d.go", "c.go", "a.go", "b.go"}, ": /abs/a.go, /abs/b.go, /abs/c.go (+2 more)"},
	} {
		r := Result{truncated: failedSet(tc.paths...)}
		note := r.TruncationNoteFor(show)
		bound, paths := strings.Index(note, truncationBound), strings.Index(note, "/abs/")
		if !strings.HasSuffix(note, tc.want) || bound < 0 || bound > paths {
			t.Errorf("%s: %q", tc.name, note)
		}
		if plain := r.TruncationNote(); plain == "" || strings.Contains(plain, ".go") {
			t.Errorf("%s: without a display form: %q", tc.name, plain)
		}
	}
	over := Result{truncated: failedPaths{overflow: true}}
	note := over.TruncationNoteFor(func(string) string { t.Error("an overflowed set named a path"); return "" })
	if note != over.TruncationNote() || !strings.Contains(note, truncationBound) {
		t.Errorf("overflow: %q", note)
	}
	if note := (Result{}).TruncationNoteFor(show); note != "" {
		t.Errorf("nothing truncated: %q", note)
	}
}

func TestBinaryHead(t *testing.T) {
	dir := t.TempDir()
	pad := func(n int) string { return strings.Repeat("x", n) }
	for i, tc := range []struct {
		name, data string
		want       bool
	}{
		{"empty", "", false},
		{"text", "hello\n", false},
		{"short binary", "PNG\x00", true},
		{"NUL ends the head", pad(textBinarySniff-1) + "\x00", true},
		{"NUL after the head", pad(textBinarySniff) + "\x00", false},
	} {
		abs := filepath.Join(dir, fmt.Sprint(i))
		if err := os.WriteFile(abs, []byte(tc.data), 0o644); err != nil {
			t.Fatal(err)
		}
		opens := 0
		got, err := BinaryHead(func(p string) (*os.File, error) { opens++; return os.Open(p) }, abs)
		if err != nil || got != tc.want || opens != 1 {
			t.Errorf("%s: %v, %v after %d opens", tc.name, got, err, opens)
		}
	}
	if got, err := BinaryHead(os.Open, filepath.Join(dir, "absent")); got || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v, %v", got, err)
	}
	if got, err := BinaryHead(os.Open, dir); got || err == nil {
		t.Errorf("failed read: %v, %v", got, err)
	}
}
