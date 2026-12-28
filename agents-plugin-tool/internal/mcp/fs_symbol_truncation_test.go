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
)

// Definition extraction that stopped at a bound, and listings that leave out
// binary extensions, as code.symbols shows them.

// fsSymbolTruncatedPython nests classes C0, C1, ... deeper than extraction
// descends. It keeps the outer ones and drops C199.
func fsSymbolTruncatedPython() string {
	const levels = 200
	var b strings.Builder
	for i := range levels {
		fmt.Fprintf(&b, "%sclass C%d:\n", strings.Repeat(" ", i), i)
	}
	fmt.Fprintf(&b, "%spass\n", strings.Repeat(" ", levels))
	return b.String()
}

// fsSymbolTruncationNotes is out's truncation disclosures.
func fsSymbolTruncationNotes(out fsSymbolJSONResult) []string {
	var notes []string
	for _, n := range out.Notes {
		if strings.HasPrefix(n, "definition extraction was truncated") {
			notes = append(notes, n)
		}
	}
	return notes
}

// fsSymbolBinaryNotes counts out's binary-exclusion notes.
func fsSymbolBinaryNotes(out fsSymbolJSONResult) int {
	n := 0
	for _, note := range out.Notes {
		if note == fsSymbolNoteBinaryExcluded {
			n++
		}
	}
	return n
}

// A header with more macros than one file may store: the ones past the bound
// come back as text rows, the call is not complete, and a healthy sibling that
// names them stays out of the text tier.
func TestFSSymbolTruncatedMacrosFallBackToText(t *testing.T) {
	t.Parallel()
	const macros = 20_500
	fx := fsSymbolUsageFixture(t, "cpp")
	var b strings.Builder
	for i := range macros {
		fmt.Fprintf(&b, "#define REG_%05d 0x%04xu\n", i, i)
	}
	mustWrite(t, fx.root, "gen/regs.h", b.String())
	mustWrite(t, fx.root, "src/use.h", "// Reads REG_20499.\nint read_reg(void);\n")
	fsSymbolCommit(t, fx.root)

	for _, call := range []string{"cold", "warm"} {
		kept := fsSymbolCall(t, fx, fsSymbolQ(`^REG_00000$`, "kind", "macro"))
		if got := fsSymbolDefNames(kept); !slices.Equal(got, []string{"REG_00000"}) || kept.IndexStatus != "" {
			t.Fatalf("%s: kept macro %q, status %q notes %q", call, got, kept.IndexStatus, kept.Notes)
		}
		out := fsSymbolCall(t, fx, fsSymbolQ("REG_20499", "kind", "macro"))
		if len(fsSymbolDefNames(out)) != 0 || len(out.Rows) != 1 || out.Rows[0][1] != float64(macros) {
			t.Fatalf("%s: rows %v, want the text line %d", call, out.Rows, macros)
		}
		fsSymbolWantText(t, call, out, true, "gen/regs.h")
		notes := fsSymbolTruncationNotes(out)
		if len(notes) != 1 || !slices.Equal(out.Notes, []string{notes[0], fsSymbolNoteTextNarrowed, fsSymbolNoteBinaryExcluded}) {
			t.Fatalf("%s: notes %q", call, out.Notes)
		}
	}
}

// The disclosure follows the scope, the glob and the kinds: only a definition
// query that covers the truncated file has one, and every other query keeps the
// completeness it had.
func TestFSSymbolTruncationScope(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "python")
	mustWrite(t, fx.root, "gen/deep.py", fsSymbolTruncatedPython())
	mustWrite(t, fx.root, "src/use.py", "class C199Use:\n    pass\n")
	fsSymbolCommit(t, fx.root)

	mixed := []any{"def", "ref"}
	for _, tc := range []struct {
		name     string
		args     map[string]any
		told     bool
		complete string
		text     []string
	}{
		{"worktree", fsSymbolQ("C199"), true, "", []string{"gen/deep.py"}},
		{"directory", fsSymbolQ("C199", "path", "gen"), true, "", []string{"gen/deep.py"}},
		{"file", fsSymbolQ("C199", "path", "gen/deep.py"), true, "", []string{"gen/deep.py"}},
		{"mixed kinds", fsSymbolQ("C199", "kind", mixed), true, "", []string{"gen/deep.py"}},
		{"healthy sibling", fsSymbolQ("C199", "path", "src"), false, fsSymbolNoteCompleteDefs, nil},
		{"healthy sibling, mixed kinds", fsSymbolQ("C199", "path", "src", "kind", mixed), false, fsSymbolNoteCompleteMixed, nil},
		{"glob leaves it out", fsSymbolQ("C199", "glob", "src/*.py"), false, fsSymbolNoteCompleteDefs, nil},
		{"usage kinds only", fsSymbolQ("C199", "kind", "ref"), false, fsSymbolNoteCompleteUsage, nil},
	} {
		out := fsSymbolCall(t, fx, tc.args)
		fsSymbolWantText(t, tc.name, out, true, tc.text...)
		fsSymbolWantComplete(t, tc.name, out, tc.complete)
		if got := fsSymbolTruncationNotes(out); (len(got) == 1) != tc.told || len(got) > 1 {
			t.Fatalf("%s: truncation notes %q, want one: %v", tc.name, got, tc.told)
		}
	}

	// An outline has definitions and no text tier.
	for path, told := range map[string]bool{"gen": true, "src": false} {
		out := fsSymbolCall(t, fx, map[string]any{"path": path})
		want := ""
		if !told {
			want = fsSymbolNoteCompleteDefs
		}
		fsSymbolWantComplete(t, "outline "+path, out, want)
		if got := fsSymbolTruncationNotes(out); (len(got) == 1) != told {
			t.Fatalf("outline %s: truncation notes %q", path, got)
		}
	}
}

// A truncated file the caller may not see is not disclosed.
func TestFSSymbolTruncationHidesDeniedFiles(t *testing.T) {
	// Not parallel: the credential deny set reads the process environment.
	blobDir := fsSymbolGrammarBlobDir(t) // before the fixture replaces HOME
	fx := newFSFixture(t, "codex")
	fsSymbolInjectManager(t, fx, nil)
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexGrammarLocalDir, blobDir)
	mustWrite(t, fx.root, "ghconf/deep.py", fsSymbolTruncatedPython())
	mustWrite(t, fx.root, "use.py", "class C199Use:\n    pass\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, fsSymbolQ("C199"))
	fsSymbolWantText(t, "visible", out, true, "ghconf/deep.py")
	if len(fsSymbolTruncationNotes(out)) != 1 {
		t.Fatalf("visible: notes %q", out.Notes)
	}
	t.Setenv("GH_CONFIG_DIR", filepath.Join(fx.root, "ghconf"))
	out = fsSymbolCall(t, fx, fsSymbolQ("C199"))
	fsSymbolWantText(t, "denied", out, true)
	fsSymbolWantComplete(t, "denied", out, fsSymbolNoteCompleteDefs)
	if got := fsSymbolTruncationNotes(out); len(got) != 0 || strings.Contains(fmt.Sprint(out), "ghconf") {
		t.Fatalf("denied file disclosed: %+v", out)
	}
}

// More truncated files than the index tracks by path: any scope may be
// affected, so every definition query says so and reads all its text.
func TestFSSymbolTruncationOverflow(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "python")
	// Past the index's bound of 256 tracked paths. The files are one blob, so
	// it is parsed once.
	deep := fsSymbolTruncatedPython()
	for i := range 260 {
		mustWrite(t, fx.root, fmt.Sprintf("gen/f%03d.py", i), deep)
	}
	mustWrite(t, fx.root, "src/use.py", "class Plain:\n    pass\n")
	fsSymbolCommit(t, fx.root)

	for _, call := range []string{"cold", "warm"} {
		out := fsSymbolCall(t, fx, fsSymbolQ("Plain", "path", "src"))
		if got := fsSymbolDefNames(out); !slices.Equal(got, []string{"Plain"}) {
			t.Fatalf("%s: definitions %q", call, got)
		}
		fsSymbolWantText(t, call, out, false, "src/use.py")
		fsSymbolWantComplete(t, call, out, "")
		if got := fsSymbolTruncationNotes(out); len(got) != 1 || !strings.Contains(got[0], "limit was exceeded") {
			t.Fatalf("%s: truncation notes %q", call, got)
		}
	}
	usage := fsSymbolCall(t, fx, fsSymbolQ("Plain", "path", "src", "kind", "ref"))
	fsSymbolWantText(t, "usage kinds only", usage, true)
	fsSymbolWantComplete(t, "usage kinds only", usage, fsSymbolNoteCompleteUsage)
	if got := fsSymbolTruncationNotes(usage); len(got) != 0 {
		t.Fatalf("usage kinds only: truncation notes %q", got)
	}
}

// Bounded direct text drops later notes. The truncation comes right after the
// lower bounds, so the reason for a missing completeness note survives.
func TestFSSymbolTruncationKeptInNoteBudget(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "python")
	mustWrite(t, fx.root, "deep.py", fsSymbolTruncatedPython())
	fsSymbolCommit(t, fx.root)
	args := fsSymbolQ("C199", "kind", []any{"def", "ref"}, "respect_gitignore", false)
	out := fsSymbolCall(t, fx, args)
	notes := fsSymbolTruncationNotes(out)
	if len(notes) != 1 || out.Notes[0] != notes[0] {
		t.Fatalf("the truncation does not lead: %q", out.Notes)
	}
	delete(args, "format")
	text, failed := fx.call("code.symbols", args)
	if failed || !strings.Contains(text, notes[0]) || !strings.Contains(text, fsSymbolNoteBinaryExcluded) {
		t.Fatalf("direct text: %v %s", failed, text)
	}

	// The same notes behind both lower bounds, with incidental ones past the
	// budget.
	lower := []string{
		fmt.Sprintf("scoped row cap %d reached: counts and pages are lower bounds; narrow pattern, path, or glob", wscodeindex.RowCap),
		fmt.Sprintf("candidate file cap %d reached: counts and pages are lower bounds; narrow pattern, path, or glob", wscodeindex.UsageFileCap),
	}
	incidental := []string{strings.Repeat("x", 250), strings.Repeat("y", 250), strings.Repeat("z", 250)}
	page := fsSymbolDegradedPage()
	page.Result.Notes = fsSymbolOrderNotes(lower, []string{notes[0], fsSymbolNoteTextTimeLimit, fsSymbolNoteBinaryExcluded}, incidental)
	text = mustFormatFSSymbol(t, page, false, fsSymbolDirect())
	for _, want := range []string{lower[0], lower[1], notes[0], fsSymbolNoteBinaryExcluded, "more notes; use format"} {
		if !strings.Contains(text, want) {
			t.Fatalf("direct text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, incidental[2]) {
		t.Fatalf("direct text kept every note; the budget was not exercised:\n%s", text)
	}
}

// The binary-exclusion note means that a listing ran without those files: once
// per call however many listings ran, and never when none did.
func TestFSSymbolBinaryExclusionNote(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc Hello() {}\n\nfunc run() { Hello() }\n")
	mustWrite(t, fx.root, "notes.txt", "Hello\n")
	mustWrite(t, fx.root, "blob.BIN", "Hello\n")
	fsSymbolCommit(t, fx.root)

	check := func(name string, args map[string]any, want int, text ...string) {
		t.Helper()
		out := fsSymbolCall(t, fx, args)
		if got := fsSymbolBinaryNotes(out); got != want {
			t.Fatalf("%s: %d binary notes, want %d: %q", name, got, want, out.Notes)
		}
		if got := fsSymbolTextFiles(out); !slices.Equal(got, text) {
			t.Fatalf("%s: text files %q, want %q", name, got, text)
		}
	}
	mixed := []any{"def", "possible_call"}
	check("text listing", fsSymbolQ("Hello"), 1, "notes.txt")
	check("nothing to exclude in scope", fsSymbolQ("Hello", "path", "notes.txt"), 1, "notes.txt")
	check("no match", fsSymbolQ("Absent"), 1)
	check("usage and text listings", fsSymbolQ("Hello", "kind", mixed), 1, "notes.txt")
	check("usage listing, page filled", fsSymbolQ("Hello", "kind", "possible_call", "limit", 1), 1)
	check("named binary file", fsSymbolQ("Hello", "path", "blob.BIN"), 0, "blob.BIN")
	check("named binary file, mixed kinds", fsSymbolQ("Hello", "path", "blob.BIN", "kind", mixed), 0, "blob.BIN")
	check("outline", map[string]any{"path": "."}, 0)
	check("definitions filled the page", fsSymbolQ("Hello", "limit", 1), 0)
	check("pattern no line can match", fsSymbolQ(`Hello\nWorld`, "kind", mixed), 0)

	// The note sends the caller to fs.grep, which does search such a file.
	if text, failed := fx.call("fs.grep", map[string]any{"path": ".", "pattern": "Hello"}); failed || !strings.Contains(text, "blob.BIN") {
		t.Fatalf("fs.grep: %v %s", failed, text)
	}

	// A disabled index runs no usage listing, but its text fallback lists.
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexEnabled, "false")
	check("disabled index", fsSymbolQ("Hello", "kind", mixed), 1, "a.go", "notes.txt")
	check("disabled index, named binary file", fsSymbolQ("Hello", "path", "blob.BIN", "kind", mixed), 0, "blob.BIN")
	if err := os.Remove(filepath.Join(fx.root, "blob.BIN")); err != nil {
		t.Fatal(err)
	}
	check("disabled index, no binary file", fsSymbolQ("Hello"), 1, "a.go", "notes.txt")
}
