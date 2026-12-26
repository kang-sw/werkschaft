package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// code.symbols outline mode (empty pattern), the (9123) per-path text tier
// gating, the F2 direct JSON byte budget, and a dotted possible_call through
// the real handler. Grammars come from a local directory and the injected
// manager fails any fetch, so no test reaches the network.

// fsSymbolOutlineGo returns a Go file whose n functions are named
// prefix0..prefix(n-1) in line order, with a type ahead of them and a
// comment naming the first function.
func fsSymbolOutlineGo(prefix string, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "package p\n\n// %s0 is named in a comment.\ntype %sType struct{}\n\n", prefix, prefix)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "func %s%d() {}\n\n", prefix, i)
	}
	return b.String()
}

// fsSymbolOutlineStarts returns a page's row files and start lines, failing
// on any text (tier 3) row.
func fsSymbolOutlineStarts(t *testing.T, out fsSymbolJSONResult) ([]string, []int) {
	t.Helper()
	var files []string
	var starts []int
	for _, row := range out.Rows {
		if fsSymbolRowTier(row) == fsSymbolTierText || row[3] == "text" {
			t.Fatalf("outline returned a text row: %+v", out)
		}
		files = append(files, fsSymbolRowFile(out, row))
		starts = append(starts, int(row[1].(float64)))
	}
	return files, starts
}

func TestCodeSymbolsOutlineSingleFile(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	mustWrite(t, fx.root, "pkg/a.go", fsSymbolOutlineGo("Out", 120))
	// A sibling with the same names must stay out of a.go's outline.
	mustWrite(t, fx.root, "pkg/b.go", fsSymbolOutlineGo("Out", 3))
	mustWrite(t, fx.root, "pkg/notes.md", "Out0 Out1 OutType\n")
	fsSymbolCommit(t, fx.root)

	// kind and limit omitted: def, 100 rows.
	out := fsSymbolCall(t, fx, map[string]any{"path": "pkg/a.go"})
	files, starts := fsSymbolOutlineStarts(t, out)
	if len(out.Rows) != fsSymbolOutlineDefaultLimit || out.NextOffset != fsSymbolOutlineDefaultLimit || out.IndexStatus != "" {
		t.Fatalf("first page: rows %d next %d status %q", len(out.Rows), out.NextOffset, out.IndexStatus)
	}
	if !slices.Equal(out.Files, []string{"pkg/a.go"}) || slices.ContainsFunc(files, func(f string) bool { return f != "pkg/a.go" }) {
		t.Fatalf("outline left its file: files %q", out.Files)
	}
	if !slices.IsSorted(starts) {
		t.Fatalf("rows not in start line order: %v", starts)
	}
	// kind def: the type leads the functions.
	if out.Rows[0][3] != "type" || out.Rows[1][3] != "fn" {
		t.Fatalf("kind def did not list every definition kind: %v %v", out.Rows[0], out.Rows[1])
	}
	if out.TextCounted || out.Counts.Text != nil || !fsSymbolHasNote(out, fsSymbolNoteOutline) {
		t.Fatalf("outline ran or hid the text tier: text_counted %v notes %q", out.TextCounted, out.Notes)
	}

	rest := fsSymbolCall(t, fx, map[string]any{"path": "pkg/a.go", "offset": out.NextOffset})
	_, restStarts := fsSymbolOutlineStarts(t, rest)
	if len(rest.Rows) != 121-fsSymbolOutlineDefaultLimit || rest.NextOffset != 0 || restStarts[0] <= starts[len(starts)-1] {
		t.Fatalf("second page: rows %d next %d starts %v", len(rest.Rows), rest.NextOffset, restStarts)
	}

	// An explicit pattern keeps the pattern default limit.
	if got := fsSymbolCall(t, fx, map[string]any{"path": "pkg/a.go", "pattern": "Out"}); len(got.Rows) != fsSymbolDefaultLimit {
		t.Fatalf("pattern default limit: %d rows", len(got.Rows))
	}

	// A directory outline orders by path, then start line.
	dir := fsSymbolCall(t, fx, map[string]any{"path": "pkg", "limit": 1000})
	dirFiles, dirStarts := fsSymbolOutlineStarts(t, dir)
	if len(dir.Rows) != 121+4 || !slices.IsSorted(dirFiles) || dirFiles[0] != "pkg/a.go" || dirFiles[len(dirFiles)-1] != "pkg/b.go" {
		t.Fatalf("directory outline: %d rows, files %q", len(dir.Rows), dir.Files)
	}
	if !slices.IsSorted(dirStarts[:121]) || !slices.IsSorted(dirStarts[121:]) {
		t.Fatalf("directory outline lines out of order: %v", dirStarts)
	}

	// Direct text renders an empty query and the outline note.
	text, failed := fx.call("code.symbols", map[string]any{"path": "pkg/b.go"})
	if failed || !strings.HasPrefix(text, "---\nquery: \"\"\nkind: [def]\n") || !strings.Contains(text, strconv.Quote(fsSymbolNoteOutline)) ||
		!strings.Contains(text, "\n@pkg/b.go\n") || strings.Contains(text, "notes.md") {
		t.Fatalf("outline text: %v\n%s", failed, text)
	}
}

func TestCodeSymbolsOutlineArgumentRules(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, "codex")
	mustWrite(t, fx.root, "a.go", "package a\n")
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"usage kind", map[string]any{"kind": "possible_call"}, errFSSymbolOutlineUsageKind.Error()},
		{"zone kind", map[string]any{"kind": "comment", "pattern": ""}, errFSSymbolOutlineUsageKind.Error()},
		{"mixed kinds", map[string]any{"kind": []any{"fn", "ref"}}, errFSSymbolOutlineUsageKind.Error()},
		{"match_in signature", map[string]any{"match_in": "signature"}, errFSSymbolOutlineMatchIn.Error()},
		{"match_in all", map[string]any{"kind": "fn", "match_in": "all"}, errFSSymbolOutlineMatchIn.Error()},
		{"pattern type", map[string]any{"pattern": 3}, "pattern must be a string"},
	} {
		args := map[string]any{"path": "a.go"}
		for k, v := range tc.args {
			args[k] = v
		}
		text, failed := fx.call("code.symbols", args)
		if !failed || !strings.Contains(text, tc.want) {
			t.Errorf("%s: want error %q, got %v %s", tc.name, tc.want, failed, text)
		}
	}
	if fsSymbolManagerCreated(fx.s) {
		t.Fatal("outline argument errors reached the code index manager")
	}
}

// fsSymbolGatingFixture writes one indexed-language file whose comment and
// definition both match Hello, plus Markdown and YAML files the index does
// not extract.
func fsSymbolGatingFixture(t *testing.T, fx *fsFixture) {
	t.Helper()
	mustWrite(t, fx.root, "a.go", "package a\n\n// Hello is mentioned in a comment.\nfunc Hello() {}\n\nvar greeting = \"Hello\"\n")
	mustWrite(t, fx.root, "docs/notes.md", "# Hello\n")
	mustWrite(t, fx.root, "conf.yaml", "greeting: Hello\n")
	fsSymbolCommit(t, fx.root)
}

// fsSymbolTextFiles lists the files of a page's text (tier 3) rows, sorted
// and deduplicated.
func fsSymbolTextFiles(out fsSymbolJSONResult) []string {
	var files []string
	for _, row := range out.Rows {
		if fsSymbolRowTier(row) == fsSymbolTierText {
			files = append(files, fsSymbolRowFile(out, row))
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

func TestCodeSymbolsHealthyIndexSkipsIndexedText(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	fsSymbolGatingFixture(t, fx)

	out := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn"))
	if out.IndexStatus != "" || out.Counts.Confirmed != 1 || !out.TextCounted || out.Counts.Text == nil || *out.Counts.Text != 2 {
		t.Fatalf("counts: %+v", out)
	}
	if got := fsSymbolTextFiles(out); !slices.Equal(got, []string{"conf.yaml", "docs/notes.md"}) {
		t.Fatalf("text rows from %q, want only the unindexed files", got)
	}
	if !fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) {
		t.Fatalf("narrowed text tier without the fs.grep note: %q", out.Notes)
	}

	// Definitions filling the page skip the text tier; the pointer stays.
	full := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn", "limit", 1))
	if full.TextCounted || !fsSymbolHasNote(full, fsSymbolNoteTextSkipped) || !fsSymbolHasNote(full, fsSymbolNoteTextNarrowed) {
		t.Fatalf("filled page notes: %+v", full)
	}

	// Usage kinds gate the same way.
	use := fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "comment"))
	if got := fsSymbolTextFiles(use); !slices.Equal(got, []string{"conf.yaml", "docs/notes.md"}) || !fsSymbolHasNote(use, fsSymbolNoteTextNarrowed) {
		t.Fatalf("usage text rows from %q notes %q", got, use.Notes)
	}

	// A single-file scope on an indexed file reads no text at all.
	one := fsSymbolCall(t, fx, map[string]any{"path": "a.go", "pattern": "Hello"})
	if len(fsSymbolTextFiles(one)) != 0 || one.Counts.Text == nil || *one.Counts.Text != 0 {
		t.Fatalf("indexed single file answered text: %+v", one)
	}
}

// A healthy index narrows the text tier only to files it serves: an
// indexed-language file too large to extract, and an ignored one under
// respect_gitignore=false, still answer their text.
func TestCodeSymbolsHealthyIndexKeepsUnservedText(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	fsSymbolGatingFixture(t, fx)
	// Past the index's 2 MiB extraction bound, within the text tier's 8 MiB.
	mustWrite(t, fx.root, "gen/big.go", "package gen\n\nfunc HelloBig() {}\n"+strings.Repeat("// padding line\n", (2<<20)/16+1))
	mustWrite(t, fx.root, ".gitignore", "ign/\n")
	fsSymbolCommit(t, fx.root)
	mustWrite(t, fx.root, "ign/c.go", "package ign\n\nfunc HelloIgn() {}\n")

	big := fsSymbolCall(t, fx, fsSymbolQ("HelloBig", "kind", "fn"))
	if big.IndexStatus != "" || big.Counts.Confirmed != 0 || big.Counts.Text == nil || *big.Counts.Text != 1 ||
		!slices.Equal(fsSymbolTextFiles(big), []string{"gen/big.go"}) || !fsSymbolHasNote(big, fsSymbolNoteTextNarrowed) {
		t.Fatalf("oversized indexed-language file: text files %q %+v", fsSymbolTextFiles(big), big)
	}
	// The narrowed tier still skips the small indexed file.
	if got := fsSymbolTextFiles(fsSymbolCall(t, fx, fsSymbolQ("Hello", "kind", "fn"))); !slices.Equal(got, []string{"conf.yaml", "docs/notes.md", "gen/big.go"}) {
		t.Fatalf("narrowed text files %q", got)
	}

	ign := fsSymbolCall(t, fx, fsSymbolQ("HelloIgn", "kind", "fn", "respect_gitignore", false))
	if ign.IndexStatus != "" || ign.Counts.Confirmed != 0 || !slices.Equal(fsSymbolTextFiles(ign), []string{"ign/c.go"}) ||
		fsSymbolHasNote(ign, fsSymbolNoteTextNarrowed) {
		t.Fatalf("ignored file under respect_gitignore=false: text files %q %+v", fsSymbolTextFiles(ign), ign)
	}
}

func TestCodeSymbolsDegradedIndexKeepsFullTextFallback(t *testing.T) {
	t.Parallel()
	all := []string{"a.go", "conf.yaml", "docs/notes.md"}

	disabled := newParallelFSFixture(t, "codex")
	fsSymbolSetConfig(t, disabled, wsconfig.ItemCodeIndexEnabled, "false")
	fsSymbolGatingFixture(t, disabled)
	out := fsSymbolCall(t, disabled, fsSymbolQ("Hello", "kind", "fn"))
	if out.IndexStatus != "disabled" || !slices.Equal(fsSymbolTextFiles(out), all) || fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) {
		t.Fatalf("disabled: text files %q %+v", fsSymbolTextFiles(out), out)
	}

	offline := newParallelFSFixture(t, "codex")
	offline.s.codeIndexMu.Lock()
	offline.s.codeIndexHosted = true
	offline.s.codeIndexMu.Unlock()
	fsSymbolGatingFixture(t, offline)
	out = fsSymbolCall(t, offline, fsSymbolQ("Hello", "kind", "fn"))
	if out.IndexStatus != "offline" || !slices.Equal(fsSymbolTextFiles(out), all) || fsSymbolHasNote(out, fsSymbolNoteTextNarrowed) {
		t.Fatalf("offline: text files %q %+v", fsSymbolTextFiles(out), out)
	}
}

// fsSymbolBudgetFixture writes files*perFile functions with long signatures,
// far past fsSymbolJSONBudget in one page.
func fsSymbolBudgetFixture(t *testing.T, fx *fsFixture, files, perFile int) {
	t.Helper()
	for f := 0; f < files; f++ {
		var b strings.Builder
		b.WriteString("package p\n\n")
		for i := 0; i < perFile; i++ {
			fmt.Fprintf(&b, "func Budget%d_%03d(alpha, beta, gamma, delta, epsilon int, name string, values []string) (string, error) { return \"\", nil }\n\n", f, i)
		}
		mustWrite(t, fx.root, fmt.Sprintf("budget/f%d.go", f), b.String())
	}
	fsSymbolCommit(t, fx.root)
}

func TestCodeSymbolsDirectJSONByteBudget(t *testing.T) {
	t.Parallel()
	fx := fsSymbolGoFixture(t)
	const files, perFile = 4, 60
	fsSymbolBudgetFixture(t, fx, files, perFile)

	args := map[string]any{"path": "budget", "limit": 1000, "format": "json"}
	text, failed := fx.call("code.symbols", args)
	if failed {
		t.Fatalf("direct JSON failed: %s", text)
	}
	var out fsSymbolJSONResult
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	if len(text) > fsSymbolJSONBudget || len(out.Rows) == 0 || len(out.Rows) >= files*perFile || out.NextOffset != len(out.Rows) {
		t.Fatalf("budget cut: %d bytes, %d rows, next %d", len(text), len(out.Rows), out.NextOffset)
	}
	if !slices.ContainsFunc(out.Notes, func(n string) bool { return strings.HasPrefix(n, fsSymbolNoteJSONCut) }) {
		t.Fatalf("budget cut without its note: %q", out.Notes)
	}
	// files[] names exactly the shown rows' files; meta keys index shown rows.
	used := map[int]bool{}
	for _, row := range out.Rows {
		if len(row) != len(fsSymbolCols) {
			t.Fatalf("partial row %v", row)
		}
		used[int(row[0].(float64))] = true
	}
	if len(used) != len(out.Files) {
		t.Fatalf("files %q, rows reference %d of them", out.Files, len(used))
	}
	for k := range out.Meta {
		if i, err := strconv.Atoi(k); err != nil || i >= len(out.Rows) {
			t.Fatalf("meta key %q past %d rows", k, len(out.Rows))
		}
	}

	// Paging through next_offset reaches every row exactly once.
	keys, pages := fsSymbolSweep(t, fx, map[string]any{"path": "budget"}, 1000)
	if len(pages) < 2 || len(keys) != files*perFile || len(slices.Compact(slices.Sorted(slices.Values(keys)))) != files*perFile {
		t.Fatalf("sweep: %d pages, %d keys", len(pages), len(keys))
	}
	for _, p := range pages {
		raw, _ := json.Marshal(p)
		if len(raw) > fsSymbolJSONBudget+len(`"exact":0,`) {
			t.Fatalf("page of %d bytes past the budget", len(raw))
		}
	}

	// ws/do keeps the page whole.
	enableCatalogMode(t, fx.s, fx.key)
	got := doMap(t, fx, `const j = ws.code.symbols({path: "budget", limit: 1000, format: "json"});
return {rows: j.rows.length, next: j.next_offset || 0, notes: j.notes};`)
	if got["rows"] != float64(files*perFile) || got["next"] != float64(0) || strings.Contains(fmt.Sprint(got["notes"]), fsSymbolNoteJSONCut) {
		t.Fatalf("ws/do JSON: %+v", got)
	}
}

func TestCodeSymbolsDottedPossibleCallConfirmed(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "go")
	mustWrite(t, fx.root, "a.go", "package a\n\nfunc run(proc *P) {\n\tproc.Close()\n}\n")
	fsSymbolCommit(t, fx.root)

	out := fsSymbolCall(t, fx, fsSymbolQ(`proc\.Close`, "kind", "possible_call"))
	if out.Counts.Confirmed < 1 || out.IndexStatus != "" {
		t.Fatalf("proc.Close: %+v", out)
	}
	if got := fsSymbolUsageLines(out); !slices.Equal(got, []string{"a.go:4 possible_call t1 Close syntactic-call"}) {
		t.Fatalf("proc.Close rows %q", got)
	}
}
