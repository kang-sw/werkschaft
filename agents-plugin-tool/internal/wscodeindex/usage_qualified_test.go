package wscodeindex

import "testing"

func TestQualifiedFinal(t *testing.T) {
	cases := []struct {
		text       string
		start, end int
		want       int
	}{
		{"proc.Close", 0, 10, 5},
		{"Close", 0, 5, 0},
		{".Close", 0, 6, 1},
		{"a.b.c", 0, 5, 4},
		{"a::b", 0, 4, 3},
		{"a->b", 0, 4, 3},
		{"a . b", 0, 5, 4},
		{"proc.Close()", 0, 11, 5},
		{"proc.Clo", 0, 8, 5},
		{"proc.", 0, 5, 0},      // nothing after the separator
		{"proc.Close", 0, 6, 5}, // the final starts inside the match
		{"proc.Close", 0, 5, 0}, // the final lies past the match
		{"foo(a.b)", 0, 8, 0},   // the chain the match begins with is foo
		{"...x", 0, 4, 0},       // a spread, not a member
		{"x := proc.Close()", 5, 15, 10},
		{"ns::fn(", 0, 7, 4},
		{"(proc).Close", 0, 12, 0},
	}
	for _, tc := range cases {
		if got := qualifiedFinal([]byte(tc.text), tc.start, tc.end); got != tc.want {
			t.Errorf("qualifiedFinal(%q, %d, %d) = %d, want %d", tc.text, tc.start, tc.end, got, tc.want)
		}
	}
}

const usageDottedGoFixture = `package p

func f(proc *P) {
	proc.Close()
	x := proc.Field
	pkg.Func(1)
	Close()
}
`

func TestSearchUsageDottedMatchClassifiesMember(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, map[string]string{"a.go": usageDottedGoFixture})
	opts := h.usageOpts(repo)

	calls := h.usage(opts, Query{Pattern: `proc\.Close`, Kinds: []string{KindPossibleCall}, Limit: 100})
	assertStrings(t, "proc.Close calls", usageLines(calls), "a.go:4 possible_call t1 Close syntactic-call")
	if calls.Confirmed != 1 {
		t.Fatalf("proc.Close confirmed %d", calls.Confirmed)
	}

	pkgCall := h.usage(opts, Query{Pattern: `pkg\.Func\(`, Kinds: []string{KindPossibleCall}, Limit: 100})
	assertStrings(t, "pkg.Func calls", usageLines(pkgCall), "a.go:6 possible_call t1 Func syntactic-call")

	refs := h.usage(opts, Query{Pattern: `proc\.Field`, Kinds: []string{KindRef}, Limit: 100})
	assertStrings(t, "proc.Field refs", usageLines(refs), "a.go:5 ref t1 Field")

	// A single identifier still classifies at its own start.
	plain := h.usage(opts, Query{Pattern: `\bproc\b`, Kinds: []string{KindRef}, Limit: 100})
	assertStrings(t, "proc refs", usageLines(plain),
		"a.go:3 ref t1 proc", "a.go:4 ref t1 proc", "a.go:5 ref t1 proc")
}
