package mcp

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Exact-name and line-anchored definition searches through the real handler:
// how the text tier reads ^Name$ in C++ files the index did not fully serve,
// and which of the two text notes a page has.

// Lines of fsSymbolTruncatedCpp. Extraction stops inside the nested classes,
// so only fsSymbolCppEarly has a definition row.
const (
	fsSymbolCppLevels = 200
	fsSymbolCppEarly  = 1
	fsSymbolCppLate   = 2 + 2*fsSymbolCppLevels // void LateName();
	fsSymbolCppInit   = fsSymbolCppLate + 1     // names LateName and LateOther
	fsSymbolCppAlone  = fsSymbolCppLate + 2     // LateName is the whole line
	fsSymbolCppReuse  = fsSymbolCppLate + 5     // names EarlyWidget again
)

// fsSymbolTruncatedCpp defines EarlyWidget, nests classes deeper than
// extraction descends, and names LateName and LateOther after them.
func fsSymbolTruncatedCpp() string {
	var b strings.Builder
	b.WriteString("class EarlyWidget {};\n")
	for i := range fsSymbolCppLevels {
		fmt.Fprintf(&b, "class Nest%03d {\n", i)
	}
	b.WriteString(strings.Repeat("};\n", fsSymbolCppLevels))
	b.WriteString("void LateName();\nint LateOther = LateName();\nLateName\n;\nvoid LateNameLong();\nEarlyWidget* reused;\n")
	return b.String()
}

// fsSymbolTruncatedCppFixture holds the truncated file and a markdown file
// that sorts before it. Line 1 of the markdown names LateName inside a longer
// line, line 2 is LateName alone.
func fsSymbolTruncatedCppFixture(t *testing.T) *fsFixture {
	t.Helper()
	fx := fsSymbolUsageFixture(t, "cpp")
	mustWrite(t, fx.root, "docs/notes.md", "Call LateName or LateOther first.\nLateName\n")
	mustWrite(t, fx.root, "legacy/deep.cpp", fsSymbolTruncatedCpp())
	fsSymbolCommit(t, fx.root)
	return fx
}

// fsSymbolTextHits lists out's text rows as "path:line".
func fsSymbolTextHits(out fsSymbolJSONResult) []string {
	hits := []string{}
	for _, row := range out.Rows {
		if fsSymbolRowTier(row) == 3 {
			hits = append(hits, fmt.Sprintf("%s:%v", fsSymbolRowFile(out, row), row[1]))
		}
	}
	return hits
}

func fsSymbolDeepLines(lines ...int) []string {
	hits := []string{}
	for _, n := range lines {
		hits = append(hits, fmt.Sprintf("legacy/deep.cpp:%d", n))
	}
	return hits
}

// fsSymbolWantTextNote requires want as the only definition text note, or
// neither note when want is empty.
func fsSymbolWantTextNote(t *testing.T, label string, out fsSymbolJSONResult, want string) {
	t.Helper()
	for _, note := range []string{wscodeindex.TextNoteExactName, wscodeindex.TextNoteAnchored} {
		if got := fsSymbolHasNote(out, note); got != (note == want) {
			t.Errorf("%s: note %q present %v, want %v: %q", label, note, got, note == want, out.Notes)
		}
	}
}

// ^Name$ and ^(A|B)$ find names past the truncation as words, for every way to
// ask for definitions. Markdown keeps whole-line anchors.
func TestFSSymbolExactNameTruncatedFallback(t *testing.T) {
	t.Parallel()
	fx := fsSymbolTruncatedCppFixture(t)
	late := append([]string{"docs/notes.md:2"}, fsSymbolDeepLines(fsSymbolCppLate, fsSymbolCppInit, fsSymbolCppAlone)...)
	for _, kind := range []any{nil, "def", "fn", []any{"type", "fn"}} {
		for _, tc := range []struct {
			pattern string
			fold    bool
			want    []string
		}{
			{`^LateName$`, false, late},
			{`^LateOther$`, false, fsSymbolDeepLines(fsSymbolCppInit)},
			{`^(LateName|LateOther)$`, false, late},
			{`^latename$`, true, late},
		} {
			args := fsSymbolQ(tc.pattern, "case_insensitive", tc.fold)
			if kind != nil {
				args["kind"] = kind
			}
			label := fmt.Sprintf("kind %v %s", kind, tc.pattern)
			out := fsSymbolCall(t, fx, args)
			if got := fsSymbolTextHits(out); !slices.Equal(got, tc.want) || len(out.Rows) != len(got) {
				t.Errorf("%s: text rows %q of %d rows, want %q", label, got, len(out.Rows), tc.want)
			}
			if !out.TextCounted || *out.Counts.Text != len(tc.want) {
				t.Errorf("%s: counts %+v, want %d text", label, out.Counts, len(tc.want))
			}
			fsSymbolWantTextNote(t, label, out, wscodeindex.TextNoteExactName)
			cut := fsSymbolTruncationNotes(out)
			if len(cut) != 1 || out.Notes[0] != cut[0] {
				t.Errorf("%s: the truncation does not lead: %q", label, out.Notes)
			}
		}
	}
}

// Beside usage kinds every line naming LateName is shown either classified,
// with one row per name used on it, or once as text, and the text rows keep
// their note.
func TestFSSymbolExactNameTruncatedMixedKinds(t *testing.T) {
	t.Parallel()
	fx := fsSymbolTruncatedCppFixture(t)
	want := append([]string{"docs/notes.md:2"}, fsSymbolDeepLines(fsSymbolCppLate, fsSymbolCppInit, fsSymbolCppAlone)...)
	for _, pattern := range []string{`^LateName$`, `^(LateName|LateOther)$`} {
		out := fsSymbolCall(t, fx, fsSymbolQ(pattern, "kind", []any{"def", "ref"}))
		classified := []string{}
		for _, row := range out.Rows {
			if fsSymbolRowTier(row) < 3 {
				classified = append(classified, fmt.Sprintf("%s:%v", fsSymbolRowFile(out, row), row[1]))
			}
		}
		slices.Sort(classified)
		text := fsSymbolTextHits(out)
		// A line in both lists, or twice in text, stays a duplicate here.
		seen := append(slices.Compact(classified), text...)
		slices.Sort(seen)
		if !slices.Equal(seen, want) {
			t.Errorf("%s: lines %q, want %q: %v", pattern, seen, want, out.Rows)
		}
		if len(classified) == 0 || !slices.Contains(text, fsSymbolDeepLines(fsSymbolCppLate)[0]) {
			t.Errorf("%s: want a classified use and the late declaration as text: %v", pattern, out.Rows)
		}
		fsSymbolWantTextNote(t, pattern, out, wscodeindex.TextNoteExactName)
	}
}

// A definition kept before the truncation is not repeated as text, and every
// page that counts text counts the same.
func TestFSSymbolExactNameTruncatedPages(t *testing.T) {
	t.Parallel()
	fx := fsSymbolTruncatedCppFixture(t)

	early := fsSymbolQ(`^EarlyWidget$`)
	whole := fsSymbolCall(t, fx, early)
	if got := fsSymbolDefNames(whole); !slices.Equal(got, []string{"EarlyWidget"}) || whole.Rows[0][1] != float64(fsSymbolCppEarly) {
		t.Fatalf("early definition %q in %v", got, whole.Rows)
	}
	if got := fsSymbolTextHits(whole); !slices.Equal(got, fsSymbolDeepLines(fsSymbolCppReuse)) || *whole.Counts.Text != 1 {
		t.Fatalf("early text rows %q counts %+v", got, whole.Counts)
	}
	keys, pages := fsSymbolSweep(t, fx, early, 1)
	if len(keys) != 2 || len(pages) != 2 {
		t.Fatalf("early pages %q", keys)
	}
	// The definition fills the first page, so no text was read for it.
	fsSymbolWantTextNote(t, "definition page", pages[0], "")
	fsSymbolWantTextNote(t, "text page", pages[1], wscodeindex.TextNoteExactName)
	if pages[0].TextCounted || !pages[1].TextCounted || *pages[1].Counts.Text != 1 {
		t.Fatalf("early page counts %+v then %+v", pages[0].Counts, pages[1].Counts)
	}

	// The note follows the rows of its page, not the total count: the first
	// page holds only the markdown line.
	keys, pages = fsSymbolSweep(t, fx, fsSymbolQ(`^LateName$`), 1)
	if len(keys) != 4 || len(pages) != 4 {
		t.Fatalf("late pages %q", keys)
	}
	for i, page := range pages {
		want := wscodeindex.TextNoteExactName
		if i == 0 {
			want = ""
		}
		label := fmt.Sprintf("late page %d", i)
		fsSymbolWantTextNote(t, label, page, want)
		if !page.TextCounted || *page.Counts.Text != 4 {
			t.Errorf("%s: counts %+v, want 4 text", label, page.Counts)
		}
	}
	past := fsSymbolCall(t, fx, fsSymbolQ(`^LateName$`, "offset", 9))
	if len(past.Rows) != 0 || *past.Counts.Text != 4 {
		t.Fatalf("past the end: %+v", past)
	}
	fsSymbolWantTextNote(t, "past the end", past, "")
}

// Line anchors that are no exact name keep whole-line matching. Only a call
// that covers the truncated file and has no row says so.
func TestFSSymbolLineAnchoredTruncatedNote(t *testing.T) {
	t.Parallel()
	fx := fsSymbolTruncatedCppFixture(t)
	mustWrite(t, fx.root, "ok/healthy.cpp", "void Healthy();\n")
	fsSymbolCommit(t, fx.root)
	for _, tc := range []struct {
		name string
		args map[string]any
		rows int
		note string
	}{
		{"start anchor", fsSymbolQ(`^LateName\(`), 0, wscodeindex.TextNoteAnchored},
		{"end anchor", fsSymbolQ(`LateOther$`), 0, wscodeindex.TextNoteAnchored},
		{"mixed kinds", fsSymbolQ(`^LateName\(`, "kind", []any{"def", "ref"}), 0, wscodeindex.TextNoteAnchored},
		{"whole line matches", fsSymbolQ(`^void LateName\(`), 1, ""},
		{"literal", fsSymbolQ(`^LateName$`, "literal", true), 0, ""},
		{"no anchor", fsSymbolQ(`NoSuchName`), 0, ""},
		{"exact name without a match", fsSymbolQ(`^NoSuchName$`), 0, ""},
		{"healthy directory", fsSymbolQ(`^Healthy\(`, "path", "ok"), 0, ""},
		{"healthy directory, exact name", fsSymbolQ(`^Typo$`, "path", "ok"), 0, ""},
	} {
		out := fsSymbolCall(t, fx, tc.args)
		if len(out.Rows) != tc.rows || !out.TextCounted {
			t.Errorf("%s: rows %v text counted %v, want %d rows", tc.name, out.Rows, out.TextCounted, tc.rows)
		}
		fsSymbolWantTextNote(t, tc.name, out, tc.note)
	}
}

// A healthy worktree answers a mistyped exact name with its completeness note
// alone.
func TestFSSymbolExactNameHealthyMissIsQuiet(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "cpp")
	mustWrite(t, fx.root, "ok.cpp", "void Typed();\n// Typo in a comment.\n")
	fsSymbolCommit(t, fx.root)
	out := fsSymbolCall(t, fx, fsSymbolQ(`^Typo$`))
	fsSymbolWantText(t, "miss", out, true)
	fsSymbolWantComplete(t, "miss", out, fsSymbolNoteCompleteDefs)
	fsSymbolWantTextNote(t, "miss", out, "")
}

// Without an index every file is text, and ^ and $ mean whole lines in all of
// them.
func TestFSSymbolExactNameFullFallbackKeepsLines(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexEnabled, "false")
	mustWrite(t, fx.root, "a.cpp", "void LateName();\nLateName\nint LateOther;\n")
	mustWrite(t, fx.root, "notes.md", "See LateName.\nLateName\n")
	fsSymbolCommit(t, fx.root)
	for _, tc := range []struct {
		pattern string
		want    []string
		note    string
	}{
		{`^LateName$`, []string{"a.cpp:2", "notes.md:2"}, ""},
		{`^(LateName|LateOther)$`, []string{"a.cpp:2", "notes.md:2"}, ""},
		{`^LateOther$`, []string{}, wscodeindex.TextNoteAnchored},
	} {
		out := fsSymbolCall(t, fx, fsSymbolQ(tc.pattern))
		if got := fsSymbolTextHits(out); out.IndexStatus != "disabled" || !slices.Equal(got, tc.want) {
			t.Errorf("%s: status %q text rows %q, want %q", tc.pattern, out.IndexStatus, got, tc.want)
		}
		fsSymbolWantTextNote(t, tc.pattern, out, tc.note)
	}
}

// Only a definition-name search reads ^Name$ as a word. The file is too large
// to index, so every kind reaches it through the text tier.
func TestFSSymbolExactNameNeedsDefinitionNames(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "cpp")
	const pad = "// padding line\n"
	mustWrite(t, fx.root, "big.h", "void BigName();\nBigName\n"+strings.Repeat(pad, 2<<20/len(pad)+1))
	fsSymbolCommit(t, fx.root)
	word, line := []string{"big.h:1", "big.h:2"}, []string{"big.h:2"}
	for _, tc := range []struct {
		name string
		args map[string]any
		want []string
		note string
	}{
		{"definitions", fsSymbolQ(`^BigName$`), word, wscodeindex.TextNoteExactName},
		{"explicit name", fsSymbolQ(`^BigName$`, "match_in", "name"), word, wscodeindex.TextNoteExactName},
		{"definitions and a zone", fsSymbolQ(`^BigName$`, "kind", []any{"def", "comment"}), word, wscodeindex.TextNoteExactName},
		{"usage only", fsSymbolQ(`^BigName$`, "kind", "ref"), line, ""},
		{"zone only", fsSymbolQ(`^BigName$`, "kind", []any{"comment", "string"}), line, ""},
		{"signature", fsSymbolQ(`^BigName$`, "match_in", "signature"), line, ""},
		{"all", fsSymbolQ(`^BigName$`, "match_in", "all"), line, ""},
	} {
		out := fsSymbolCall(t, fx, tc.args)
		if got := fsSymbolTextHits(out); !slices.Equal(got, tc.want) || len(out.Rows) != len(got) {
			t.Errorf("%s: text rows %q of %v, want %q", tc.name, got, out.Rows, tc.want)
		}
		fsSymbolWantTextNote(t, tc.name, out, tc.note)
	}
}

// A text search that failed counted nothing, so its empty page is not blamed
// on the anchors.
func TestFSSymbolLineAnchoredTextFailure(t *testing.T) {
	t.Parallel()
	fx := fsSymbolTruncatedCppFixture(t)
	args := fsSymbolQ(`^LateName\(`)
	fsSymbolWantTextNote(t, "working search", fsSymbolCall(t, fx, args), wscodeindex.TextNoteAnchored)

	// git grep refuses a negative thread count; no other git command reads it.
	runGit(t, fx.root, "config", "grep.threads", "-1")
	out := fsSymbolCall(t, fx, args)
	if out.TextCounted || len(out.Rows) != 0 || !fsSymbolHasNote(out, fsSymbolNoteTextFailed) || len(fsSymbolTruncationNotes(out)) != 1 {
		t.Fatalf("the text search did not fail alone: %+v", out)
	}
	fsSymbolWantTextNote(t, "failed search", out, "")
}
