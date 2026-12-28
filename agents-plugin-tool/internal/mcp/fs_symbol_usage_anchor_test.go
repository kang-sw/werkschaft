package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
)

// Anchored patterns through the real handler: exact names for usage kinds,
// whole lines for zones, and the note of an anchored pattern without rows.
func TestFSSymbolUsageAnchoredPatterns(t *testing.T) {
	t.Parallel()
	fx := fsSymbolUsageFixture(t, "go")
	mustWrite(t, fx.root, "a.go", "package p\n\nfunc Foo() int { return 1 }\n\nfunc g() {\n\tFoo()\n\tFooBar()\n}\n\nvar raw = `\nFoo\n`\n")
	fsSymbolCommit(t, fx.root)

	const call = "a.go:6 possible_call t1 Foo syntactic-call"
	for _, tc := range []struct {
		name  string
		args  map[string]any
		want  []string
		count int
		note  bool
	}{
		{"exact name", fsSymbolQ(`^Foo$`, "kind", "possible_call"), []string{call}, 1, false},
		{"exact name, folded", fsSymbolQ(`^foo$`, "kind", "ref", "case_insensitive", true), []string{call}, 1, false},
		{"exact name, literal", fsSymbolQ(`^Foo$`, "kind", "ref", "literal", true), []string{}, 0, false},
		{"definition, usage and zone", fsSymbolQ(`^Foo$`, "kind", []any{"def", "ref", "string"}), []string{"a.go:3 fn t1 Foo", call, "a.go:11 string t1"}, 3, false},
		{"leading whitespace", fsSymbolQ(`^\s+Foo\(`, "kind", "possible_call"), []string{call}, 1, false},
		{"offset past the end", fsSymbolQ(`^\s+Foo\(`, "kind", "possible_call", "offset", 5), []string{}, 1, false},
		{"no rows", fsSymbolQ(`^Foo\(`, "kind", "possible_call"), []string{}, 0, true},
		{"no rows at an offset", fsSymbolQ(`^Foo\(`, "kind", "possible_call", "offset", 5), []string{}, 0, true},
	} {
		out := fsSymbolCall(t, fx, tc.args)
		if got := fsSymbolUsageLines(out); !slices.Equal(got, tc.want) || out.Counts.Confirmed+out.Counts.Candidates != tc.count {
			t.Errorf("%s: rows %q counts %+v, want %q", tc.name, got, out.Counts, tc.want)
		}
		if got := fsSymbolHasNote(out, wscodeindex.UsageNoteAnchored); got != tc.note {
			t.Errorf("%s: anchored note %v, want %v: %q", tc.name, got, tc.note, out.Notes)
		}
	}

	// Bounded direct text keeps the whole note.
	text, failed := fx.call("code.symbols", fsSymbolQ(`^Foo\(`, "kind", "possible_call"))
	if failed || !strings.Contains(text, fsSymbolYAMLQuote(wscodeindex.UsageNoteAnchored, fsSymbolNoteBytes)) {
		t.Fatalf("direct text lacks the anchored note:\n%s", text)
	}
}
