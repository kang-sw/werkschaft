package wscodeindex

import "testing"

func noteRow(path, kind string) Row {
	return Row{Path: path, Symbol: Symbol{Kind: kind, Start: 1, End: 1}}
}

func TestTextFallbackNotesExactNameRows(t *testing.T) {
	combined := []Row{noteRow("a.cpp", "fn"), noteRow("a.cpp", KindPossibleCall), noteRow("doc.md", kindText), noteRow("b.cpp", kindText)}
	for _, q := range []Query{
		{Pattern: "^Name$", ExactName: true, SkipIndexed: true},
		{Pattern: "^(A|B)$", ExactName: true, SkipIndexed: true},
		{Pattern: "^Name$", ExactName: true, SkipIndexed: true, CaseInsensitive: true},
	} {
		for _, truncated := range []bool{false, true} {
			assertStrings(t, q.Pattern+" combined page", q.TextFallbackNotes(combined, truncated), TextNoteExactName)
			for name, rows := range map[string][]Row{
				"AST-only":           combined[:2],
				"non-indexable only": {combined[2]},
				"AST and markdown":   combined[:3],
				// The rewrite applies, so an empty page stays quiet.
				"empty": nil,
			} {
				assertStrings(t, q.Pattern+" "+name, q.TextFallbackNotes(rows, truncated))
			}
		}
	}
}

func TestTextFallbackNotesAnchored(t *testing.T) {
	for _, tc := range []struct {
		name      string
		q         Query
		truncated bool
		want      []string
	}{
		{"truncated", Query{Pattern: "^void Typo", ExactName: true, SkipIndexed: true}, true, []string{TextNoteAnchored}},
		{"end anchor", Query{Pattern: "Typo$", ExactName: true, SkipIndexed: true}, true, []string{TextNoteAnchored}},
		{"full fallback", Query{Pattern: "^Typo$", ExactName: true}, false, []string{TextNoteAnchored}},
		{"full fallback alternation", Query{Pattern: "^(A|B)$", ExactName: true}, false, []string{TextNoteAnchored}},
		{"clean exact miss", Query{Pattern: "^Typo$", ExactName: true, SkipIndexed: true}, false, nil},
		{"clean anchored miss", Query{Pattern: "^void Typo", ExactName: true, SkipIndexed: true}, false, nil},
		{"unanchored", Query{Pattern: "Typo", ExactName: true}, true, nil},
		{"literal", Query{Pattern: "^Typo$", ExactName: true, Literal: true}, true, nil},
		{"usage only", Query{Pattern: "^Typo$"}, true, nil},
	} {
		assertStrings(t, tc.name, tc.q.TextFallbackNotes(nil, tc.truncated), tc.want...)
		// A page with any row never carries the anchored note.
		assertStrings(t, tc.name+" with a row", tc.q.TextFallbackNotes([]Row{noteRow("a.cpp", "fn")}, tc.truncated))
	}
	// Without ExactName a text row adds nothing either.
	assertStrings(t, "usage only text row", Query{Pattern: "^Name$", SkipIndexed: true}.
		TextFallbackNotes([]Row{noteRow("a.cpp", kindText)}, true))
}

func TestTextFallbackNotesFollowReturnedPage(t *testing.T) {
	repo := newGitRepo(t, map[string]string{"a.md": "Name\n", "b.cpp": "void Name();\n"})
	q := Query{Pattern: "^Name$", Limit: 1, ExactName: true, SkipIndexed: true}
	q.failed.add("b.cpp")
	for offset, want := range [][]string{nil, {TextNoteExactName}, nil} {
		q.Offset = offset
		rows, n := searchTextT(t, textOpts(repo), q, true)
		if n != 2 || len(rows) != max(0, min(1, 2-offset)) {
			t.Fatalf("offset %d: count %d, rows %d", offset, n, len(rows))
		}
		assertStrings(t, "page notes", q.TextFallbackNotes(rows, false), want...)
	}
}
