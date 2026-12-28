package mcp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Following next_offset through a truncated file shows every matching line
// once: as a classified row where there is one, else as text. The text count is
// the same on every page that has one.
func TestFSSymbolTruncatedFileRowsOnce(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "python")
	mustWrite(t, fx.root, "deep.py", fsSymbolTruncatedPython()+"C0()\nC1()\n")
	fsSymbolCommit(t, fx.root)

	const lines = 203 // 200 classes, a pass, two calls
	for _, tc := range []struct {
		name  string
		kind  any
		limit int
	}{
		{"definitions, one page", "def", 1000},
		{"definitions", "def", 37},
		{"definitions and usages, one page", []any{"def", "ref"}, 1000},
		{"definitions and usages", []any{"def", "ref"}, 37},
	} {
		seen, tiers := map[int]int{}, map[int]int{}
		textCount, counted := -1, 0
		for offset, pages := 0, 0; ; pages++ {
			out := fsSymbolCall(t, fx, fsSymbolQ(`C\d+`, "kind", tc.kind, "limit", tc.limit, "offset", offset))
			for _, row := range out.Rows {
				seen[int(row[1].(float64))]++
				tiers[fsSymbolRowTier(row)]++
			}
			if out.TextCounted {
				if textCount >= 0 && *out.Counts.Text != textCount {
					t.Fatalf("%s: text count %d at offset %d, %d before", tc.name, *out.Counts.Text, offset, textCount)
				}
				textCount = *out.Counts.Text
				counted = out.Counts.Confirmed + out.Counts.Candidates + textCount
			}
			if out.NextOffset == 0 {
				break
			}
			if out.NextOffset <= offset || pages > lines {
				t.Fatalf("%s: next offset %d after %d", tc.name, out.NextOffset, offset)
			}
			offset = out.NextOffset
		}
		for n := 1; n <= lines; n++ {
			want := 1
			if n == 201 {
				want = 0 // pass
			}
			if seen[n] != want {
				t.Errorf("%s: line %d shown %d times, want %d", tc.name, n, seen[n], want)
			}
		}
		if tiers[1] == 0 || tiers[3] == 0 || tiers[3] != textCount || counted != lines-1 {
			t.Errorf("%s: rows per tier %v, text count %d, %d counted in all", tc.name, tiers, textCount, counted)
		}
	}
}

// The note names the first files the query covers, after the bound, which
// direct text therefore keeps when it cuts long paths.
func TestFSSymbolTruncationNotePaths(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "python")
	dir := "gen/" + strings.Repeat("long", 30)
	for i := range 5 {
		mustWrite(t, fx.root, fmt.Sprintf("%s/f%d.py", dir, i), fsSymbolTruncatedPython())
	}
	fsSymbolCommit(t, fx.root)

	const bound = "20,000 symbols or nesting/node bound"
	names := func(more string, files ...int) string {
		var paths []string
		for _, i := range files {
			paths = append(paths, fmt.Sprintf("%s/f%d.py", dir, i))
		}
		return ": " + strings.Join(paths, ", ") + more
	}
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"worktree", fsSymbolQ("C199"), names(" (+2 more)", 0, 1, 2)},
		{"glob", fsSymbolQ("C199", "glob", "f[134].py"), names("", 1, 3, 4)},
		{"file", fsSymbolQ("C199", "path", dir+"/f3.py"), names("", 3)},
	} {
		notes := fsSymbolTruncationNotes(fsSymbolCall(t, fx, tc.args))
		if len(notes) != 1 || !strings.HasSuffix(notes[0], tc.want) || !strings.Contains(notes[0], bound) {
			t.Errorf("%s: notes %q, want one ending %q", tc.name, notes, tc.want)
		}
	}
	text, failed := fx.call("code.symbols", fsSymbolQ("C199"))
	if failed || !strings.Contains(text, "definition extraction was truncated") || !strings.Contains(text, bound) ||
		!strings.Contains(text, dir) || strings.Contains(text, "(+2 more)") {
		t.Errorf("direct text does not cut the note after its bound: %v\n%s", failed, text)
	}
}

// Beside a visible truncated file a denied one is neither named nor counted.
func TestFSSymbolTruncationNoteLeavesOutDenied(t *testing.T) {
	// Not parallel: the credential deny set reads the process environment.
	blobDir := fsSymbolGrammarBlobDir(t) // before the fixture replaces HOME
	fx := newFSFixture(t, "codex")
	fsSymbolInjectManager(t, fx, nil)
	fsSymbolSetConfig(t, fx, wsconfig.ItemCodeIndexGrammarLocalDir, blobDir)
	for _, dir := range []string{"a", "b", "c", "ghconf"} {
		mustWrite(t, fx.root, dir+"/deep.py", fsSymbolTruncatedPython())
	}
	fsSymbolCommit(t, fx.root)
	t.Setenv("GH_CONFIG_DIR", filepath.Join(fx.root, "ghconf"))
	notes := fsSymbolTruncationNotes(fsSymbolCall(t, fx, fsSymbolQ("C199")))
	if len(notes) != 1 || !strings.HasSuffix(notes[0], ": a/deep.py, b/deep.py, c/deep.py") {
		t.Fatalf("notes %q", notes)
	}
}
