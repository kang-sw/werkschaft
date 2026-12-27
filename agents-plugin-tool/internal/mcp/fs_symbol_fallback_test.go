package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
)

// Text fallback coverage through the real code.symbols handler: which files the
// text tier reads while some files fail to parse, alternations across the
// tiers, and how a text search stopped at its time limit is shown.
//
// Files that only the usage classifier fails to parse are covered in
// wscodeindex (TestFailedPathsFromUsage): a syntax error does not make
// classification fail, so no fixture file reaches that state from here.

// fsSymbolUnparsable is a Go file the index extracts nothing from, whose one
// comment line names Needle.
const fsSymbolUnparsable = "}}}} ((((\n// Needle\n"

// fsSymbolFailedFixture is a worktree with two unparsable files beside
// healthy ones.
func fsSymbolFailedFixture(t *testing.T) *fsFixture {
	t.Helper()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "a.go", "package a\n\n// Needle in a comment.\nfunc Needle() {}\n")
	mustWrite(t, fx.root, "bad.go", fsSymbolUnparsable)
	mustWrite(t, fx.root, "notes.txt", "Needle\n")
	mustWrite(t, fx.root, "ok/c.go", "package ok\n\n// Needle in a comment.\nfunc NeedleOK() {}\n")
	mustWrite(t, fx.root, "sub/bad.go", fsSymbolUnparsable)
	mustWrite(t, fx.root, "sub/ok.go", "package sub\n\nfunc NeedleSub() { Needle() }\n")
	fsSymbolCommit(t, fx.root)
	return fx
}

// fsSymbolWantText requires a healthy page whose text rows come from exactly
// files, one line each, with the narrowing note present or absent.
func fsSymbolWantText(t *testing.T, label string, out fsSymbolJSONResult, narrowed bool, files ...string) {
	t.Helper()
	if out.IndexStatus != "" || !out.TextCounted || out.Counts.Text == nil {
		t.Fatalf("%s: no healthy text count: %+v", label, out)
	}
	if got := fsSymbolTextFiles(out); !slices.Equal(got, files) || *out.Counts.Text != len(files) {
		t.Fatalf("%s: %d text matches in %q, want one in each of %q", label, *out.Counts.Text, got, files)
	}
	if got := fsSymbolHasNote(out, fsSymbolNoteTextNarrowed); got != narrowed {
		t.Fatalf("%s: narrowing note %v, want %v: %q", label, got, narrowed, out.Notes)
	}
}

// Files that failed to parse stay in the text tier of every later call while
// healthy indexed files stay out of it, for definition and mixed kinds and in
// every scope. The answer is never called complete.
func TestFSSymbolParseFailureNarrowsPerFile(t *testing.T) {
	t.Parallel()
	fx := fsSymbolFailedFixture(t)
	defs := []string{"Needle", "NeedleOK", "NeedleSub"}
	for _, call := range []string{"first", "warm"} {
		for _, kind := range []any{"fn", []any{"ref", "def"}} {
			for _, tc := range []struct {
				name  string
				scope map[string]any
				defs  []string
				text  []string
			}{
				{"worktree", nil, defs, []string{"bad.go", "notes.txt", "sub/bad.go"}},
				{"directory", map[string]any{"path": "sub"}, defs[2:], []string{"sub/bad.go"}},
				{"failed file", map[string]any{"path": "bad.go"}, nil, []string{"bad.go"}},
				{"healthy directory", map[string]any{"path": "ok"}, defs[1:2], nil},
				{"glob", map[string]any{"glob": "sub/*.go"}, defs[2:], []string{"sub/bad.go"}},
			} {
				args := fsSymbolQ("Needle", "kind", kind)
				for k, v := range tc.scope {
					args[k] = v
				}
				label := fmt.Sprintf("%s %v %s", call, kind, tc.name)
				out := fsSymbolCall(t, fx, args)
				fsSymbolWantText(t, label, out, true, tc.text...)
				fsSymbolWantComplete(t, label, out, "")
				var got []string
				for _, row := range out.Rows {
					if row[3] == "fn" {
						got = append(got, fsSymbolRowQName(row))
					}
				}
				slices.Sort(got)
				if !slices.Equal(got, tc.defs) {
					t.Fatalf("%s: definitions %q, want %q", label, got, tc.defs)
				}
			}
		}
	}

	// Pages of a mixed query join up across the failed files' text rows.
	mixed := fsSymbolQ("Needle", "kind", []any{"ref", "def"})
	full, _ := fsSymbolSweep(t, fx, mixed, 100)
	for _, limit := range []int{1, 2, 4} {
		if keys, _ := fsSymbolSweep(t, fx, mixed, limit); !slices.Equal(keys, full) {
			t.Fatalf("limit %d rows %q, want %q", limit, keys, full)
		}
	}

	// Ignored files are never indexed, so asking for them reads everything.
	wide := fsSymbolCall(t, fx, fsSymbolQ("Needle", "kind", "fn", "respect_gitignore", false))
	if got := fsSymbolTextFiles(wide); !slices.Equal(got, []string{"a.go", "bad.go", "notes.txt", "ok/c.go", "sub/bad.go", "sub/ok.go"}) ||
		fsSymbolHasNote(wide, fsSymbolNoteTextNarrowed) {
		t.Fatalf("respect_gitignore=false: text files %q notes %q", got, wide.Notes)
	}

	// A repaired file leaves the text tier; the last repair restores the
	// completeness note.
	mustWrite(t, fx.root, "bad.go", "package a\n\nfunc NeedleFixed() {}\n")
	fsSymbolCommit(t, fx.root)
	out := fsSymbolCall(t, fx, fsSymbolQ("Needle", "kind", "fn"))
	fsSymbolWantText(t, "one repaired", out, true, "notes.txt", "sub/bad.go")
	fsSymbolWantComplete(t, "one repaired", out, "")
	mustWrite(t, fx.root, "sub/bad.go", "package sub\n")
	fsSymbolCommit(t, fx.root)
	out = fsSymbolCall(t, fx, fsSymbolQ("Needle", "kind", "fn"))
	fsSymbolWantText(t, "all repaired", out, true, "notes.txt")
	fsSymbolWantComplete(t, "all repaired", out, fsSymbolNoteCompleteDefs)
}

// More failed files than the index tracks by path keep the full text
// fallback, with no narrowing note, until a new HEAD recounts them.
func TestFSSymbolFallbackFullOnFailureOverflow(t *testing.T) {
	t.Parallel()
	fx := fsSymbolFailedFixture(t)
	// Past the index's bound of 256 tracked paths.
	const extra = 260
	for i := range extra {
		mustWrite(t, fx.root, fmt.Sprintf("broken/f%03d.go", i), "}}}} ((((\n")
	}
	fsSymbolCommit(t, fx.root)

	for _, call := range []string{"first", "warm"} {
		for _, kind := range []any{"fn", []any{"fn", "import"}} {
			label := fmt.Sprintf("%s %v", call, kind)
			out := fsSymbolCall(t, fx, fsSymbolQ(`Needle\b`, "kind", kind, "limit", 100))
			if got := fsSymbolTextFiles(out); out.IndexStatus != "" ||
				!slices.Equal(got, []string{"a.go", "bad.go", "notes.txt", "ok/c.go", "sub/bad.go", "sub/ok.go"}) {
				t.Fatalf("%s: status %q text files %q, want every file with a match", label, out.IndexStatus, got)
			}
			if fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) {
				t.Fatalf("%s: full fallback claims a narrowed text tier: %q", label, out.Notes)
			}
			fsSymbolWantComplete(t, label, out, "")
		}
	}

	for i := range extra {
		mustWrite(t, fx.root, fmt.Sprintf("broken/f%03d.go", i), "package broken\n")
	}
	fsSymbolCommit(t, fx.root)
	out := fsSymbolCall(t, fx, fsSymbolQ("Needle", "kind", "fn"))
	fsSymbolWantText(t, "recounted", out, true, "bad.go", "notes.txt", "sub/bad.go")
	fsSymbolWantComplete(t, "recounted", out, "")
}

// An alternation answers exactly the rows its alternatives answer one by one,
// in every tier, and pages through them.
func TestFSSymbolAlternationMatchesItsBranches(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	names := []string{"ServedAll", "LowerBoundNote", "TextQuery", "MailRedirect", "MailRouteGeneration"}
	mustWrite(t, fx.root, "a.go", `package a

type R struct{}

func (R) ServedAll() {}

func LowerBoundNote() {}

func (R) TextQuery() {}

func MailRedirect() {}

func MailRouteGeneration() {}

func MailRoute() {}

func servedall() {}
`)
	var calls, notes strings.Builder
	calls.WriteString("package a\n\nfunc run(r R) {\n")
	for _, n := range names {
		fmt.Fprintf(&calls, "\tr.%s()\n", n)
		fmt.Fprintf(&notes, "see %s\nother\n", n)
	}
	calls.WriteString("}\n")
	mustWrite(t, fx.root, "b.go", calls.String())
	mustWrite(t, fx.root, "notes.txt", notes.String())
	fsSymbolCommit(t, fx.root)

	for _, tc := range []struct {
		name     string
		branches []string
		kind     any
		fold     bool
		rows     int
	}{
		{"pair", names[:2], []any{"fn", "method"}, false, 4},
		{"common prefix", names[3:], []any{"fn", "method"}, false, 4},
		{"folded pair", names[:2], []any{"fn", "method"}, true, 5},
		{"five-way", names, []any{"fn", "method"}, false, 10},
		{"five-way usage", names, "possible_call", false, 10},
		{"five-way mixed", names, []any{"ref", "def"}, false, 15},
	} {
		args := func(pattern string) map[string]any {
			return fsSymbolQ(pattern, "kind", tc.kind, "case_insensitive", tc.fold)
		}
		var want []string
		for _, b := range tc.branches {
			keys, _ := fsSymbolSweep(t, fx, args(b), 100)
			want = append(want, keys...)
		}
		slices.Sort(want)
		or := args(strings.Join(tc.branches, "|"))
		full, pages := fsSymbolSweep(t, fx, or, 100)
		if got := slices.Sorted(slices.Values(full)); !slices.Equal(got, want) || len(got) != tc.rows {
			t.Fatalf("%s: %d rows %q, want the branches' %d rows %q", tc.name, len(got), got, tc.rows, want)
		}
		counts := pages[0].Counts
		if *counts.Text != len(tc.branches) || counts.Confirmed+counts.Candidates+*counts.Text != tc.rows ||
			!fsSymbolHasNote(pages[0], fsSymbolNoteTextNarrowed) {
			t.Fatalf("%s: counts %+v notes %q", tc.name, counts, pages[0].Notes)
		}
		if tc.kind == "possible_call" {
			continue // usage pages may stop early, so their counts can differ
		}
		for _, limit := range []int{1, 3, 7} {
			keys, pages := fsSymbolSweep(t, fx, or, limit)
			if !slices.Equal(keys, full) {
				t.Fatalf("%s limit %d: rows %q, want %q", tc.name, limit, keys, full)
			}
			if last := pages[len(pages)-1]; !last.TextCounted || *last.Counts.Text != *counts.Text {
				t.Fatalf("%s limit %d: last page %+v", tc.name, limit, last)
			}
		}
	}
}

// Each end of a text search is told apart: only a search that stopped short
// keeps its rows and count, and the time limit has a note of its own.
func TestFSSymbolTextFailureOutcomes(t *testing.T) {
	t.Parallel()
	partial := fmt.Errorf("%w (2 files skipped)", wscodeindex.ErrTextIncomplete)
	timed := fmt.Errorf("%w: %w (after 3s)", wscodeindex.ErrTextIncomplete, wscodeindex.ErrTextTimeLimit)
	for _, tc := range []struct {
		name    string
		err     error
		counted bool
		note    string
	}{
		{"complete", nil, true, ""},
		{"skipped files", partial, true, fsSymbolNoteTextPartial},
		{"time limit", timed, true, fsSymbolNoteTextTimeLimit},
		{"git failure", errors.New("git grep failed"), false, fsSymbolNoteTextFailed},
		{"caller canceled", fmt.Errorf("text search: %w", context.Canceled), false, fsSymbolNoteTextFailed},
		{"caller deadline", fmt.Errorf("text search: %w", context.DeadlineExceeded), false, fsSymbolNoteTextFailed},
	} {
		for _, narrowed := range []bool{false, true} {
			var want []string
			if tc.note != "" {
				want = append(want, tc.note)
			}
			if tc.counted && narrowed {
				want = append(want, fsSymbolNoteTextNarrowed)
			}
			if counted, notes := fsSymbolTextOutcome(tc.err, narrowed); counted != tc.counted || !slices.Equal(notes, want) {
				t.Errorf("%s narrowed %v: counted %v notes %q, want %v %q", tc.name, narrowed, counted, notes, tc.counted, want)
			}
		}
	}
}

// A text search that stopped at its time limit after four matches, behind two
// definitions: each page keeps the rows and count found, and says the search
// stopped even when the requested offset was not reached.
func TestFSSymbolTextDeadlinePages(t *testing.T) {
	t.Parallel()
	defs := []wscodeindex.Row{
		fsSymbolRow("a.go", "fn", "HitA", "HitA", "func HitA()", 1, 1, 1, nil),
		fsSymbolRow("b.go", "fn", "HitB", "HitB", "func HitB()", 1, 1, 1, nil),
	}
	var found []wscodeindex.Row
	for line := 1; line <= 4; line++ {
		found = append(found, fsSymbolRow("n.txt", "text", "", "", fmt.Sprintf("Hit %d", line), line, line, 3, nil))
	}
	err := fmt.Errorf("%w: %w (after 3s)", wscodeindex.ErrTextIncomplete, wscodeindex.ErrTextTimeLimit)
	window := func(rows []wscodeindex.Row, offset, limit int) []wscodeindex.Row {
		start := min(offset, len(rows))
		return rows[start:min(start+limit, len(rows))]
	}
	for _, tc := range []struct {
		name          string
		offset, limit int
		rows, next    int
	}{
		{"definitions and text", 0, 3, 3, 3},
		{"inside the matches found", 3, 2, 2, 5},
		{"up to the last match found", 3, 3, 3, 0},
		{"stopped at the offset", 6, 3, 0, 0},
		{"stopped before the offset", 9, 3, 0, 0},
	} {
		defRows := window(defs, tc.offset, tc.limit)
		textOffset := max(0, tc.offset-len(defs))
		textRows := window(found, textOffset, tc.limit-len(defRows))
		counted, notes := fsSymbolTextOutcome(err, true)
		page := fsSymbolPage{
			Query: wscodeindex.Query{Pattern: "Hit", Kinds: []string{"fn"}, Offset: tc.offset, Limit: tc.limit},
			Result: wscodeindex.Result{
				Rows:       append(slices.Clone(defRows), textRows...),
				Confirmed:  len(defs),
				NextOffset: fsSymbolTextNext(tc.offset+len(defRows), textOffset, len(textRows), len(found)),
				Notes:      fsSymbolOrderNotes([]string{"go grammar note"}, notes, []string{fsSymbolNoteSettings}),
			},
			TextCounted: counted, TextCount: len(found),
		}
		out, _ := fsSymbolJSONReply(t, mustFormatFSSymbol(t, page, true, fsSymbolDirect()))
		if len(out.Rows) != tc.rows || out.NextOffset != tc.next || !out.TextCounted || *out.Counts.Text != len(found) || out.Counts.Confirmed != len(defs) {
			t.Errorf("%s: %d rows, next %d, counts %+v; want %d rows, next %d", tc.name, len(out.Rows), out.NextOffset, out.Counts, tc.rows, tc.next)
		}
		if len(out.Notes) != 4 || out.Notes[0] != fsSymbolNoteTextTimeLimit || out.Notes[1] != fsSymbolNoteTextNarrowed {
			t.Errorf("%s: the time limit does not lead the notes: %q", tc.name, out.Notes)
		}
		text := mustFormatFSSymbol(t, page, false, fsSymbolDirect())
		if !strings.Contains(text, fsSymbolNoteTextTimeLimit) || !strings.Contains(text, fmt.Sprintf("text: %d}", len(found))) {
			t.Errorf("%s: direct text hides the limit or the count:\n%s", tc.name, text)
		}
	}
	// The note names the limit in force.
	if !strings.Contains(fsSymbolNoteTextTimeLimit, wscodeindex.TextTimeLimit.String()) {
		t.Fatalf("%q does not name the %v limit", fsSymbolNoteTextTimeLimit, wscodeindex.TextTimeLimit)
	}
}
