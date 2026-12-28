package wscodeindex

import (
	"fmt"
	"slices"
	"testing"
)

// Anchored usage patterns: ^Name$ selects Group B rows by name, every other
// anchored pattern matches source lines and says so when it finds nothing.

const usageAnchorGo = `package p

import (
	"fmt"
	Alias "example.com/Foo"
)

type Bar struct{}

func f(v *Foo) {
	Foo(1)
	FooBar(Foo)
	myFoo(2)
	obj.Foo()
	var b Bar
	x := Foo + 1
	// Foo
	s := "Foo"
	obj.Close()
	foo(3)
	Qux(Bar, Foo(4))
}
`

// usageAnchorLines holds lines that are exactly Foo, in a string and in code.
const usageAnchorLines = "package p\n\n// Foo here\nvar raw = `\nFoo\n`\nvar y = 1 +\nFoo\n\nfunc g() { Foo() }\n"

func TestUsageNamePattern(t *testing.T) {
	for _, tc := range []struct {
		q    Query
		want string
	}{
		{Query{Pattern: `^Foo$`}, `\bFoo\b`},
		{Query{Pattern: `^(Foo)$`}, `\bFoo\b`},
		{Query{Pattern: `^(Foo|Bar_2)$`}, `\bFoo\b|\bBar_2\b`},
		{Query{Pattern: `^(?:Foo|Bar)$`, CaseInsensitive: true}, `(?i)\bFoo\b|\bBar\b`},
		{Query{Pattern: `^\$el$`}, `\$el\b`},
		{Query{Pattern: `^el\$$`}, `\bel\$`},
		{Query{Pattern: `^é1$`}, `é1\b`},
		{Query{Pattern: `^Foo$`, Literal: true}, ""},
		{Query{Pattern: `Foo`}, ""},
		{Query{Pattern: `\bFoo\b`}, ""},
		{Query{Pattern: `^Foo`}, ""},
		{Query{Pattern: `Foo$`}, ""},
		{Query{Pattern: `^Foo|Bar$`}, ""}, // each side has one anchor
		{Query{Pattern: `^(Foo|)$`}, ""},
		{Query{Pattern: `^Fo+$`}, ""},
		{Query{Pattern: `^obj\.Foo$`}, ""},
		{Query{Pattern: `^1Foo$`}, ""},
		{Query{Pattern: `^$`}, ""},
	} {
		got := ""
		if re := usageNamePattern(tc.q); re != nil {
			got = re.String()
		}
		if got != tc.want {
			t.Errorf("usageNamePattern(%q, literal %v) = %q, want %q", tc.q.Pattern, tc.q.Literal, got, tc.want)
		}
	}
}

func TestQualifiedFinalLeadingBlanks(t *testing.T) {
	for _, tc := range []struct {
		text             string
		start, end, want int
	}{
		{"\t  Foo(", 0, 7, 3},
		{" \tproc.Close", 0, 12, 7},
		{"  .Close", 0, 8, 3},
		{"a  b", 1, 3, 1}, // a blank match keeps its start
	} {
		if got := qualifiedFinal([]byte(tc.text), tc.start, tc.end); got != tc.want {
			t.Errorf("qualifiedFinal(%q, %d, %d) = %d, want %d", tc.text, tc.start, tc.end, got, tc.want)
		}
	}
}

func TestSearchUsageAnchoredPatterns(t *testing.T) {
	h := newUsageHarness(t, "go")
	opts := h.usageOpts(newGitRepo(t, map[string]string{"a.go": usageAnchorGo}))
	call, ref := []string{KindPossibleCall}, []string{KindRef}
	fooCalls := []string{
		"a.go:11 possible_call t1 Foo syntactic-call",
		"a.go:14 possible_call t1 Foo syntactic-call",
		"a.go:21 possible_call t1 Foo syntactic-call",
		"a.go:12 possible_call t2 Foo possible-call",
	}
	for _, tc := range []struct {
		name string
		q    Query
		want []string
	}{
		{"leading whitespace", Query{Pattern: `^\s+Foo\(`, Kinds: call}, fooCalls[:1]},
		{"leading whitespace, dotted", Query{Pattern: `^\s+obj\.Close`, Kinds: call}, []string{"a.go:19 possible_call t1 Close syntactic-call"}},
		{"leading whitespace, zone", Query{Pattern: `^\s+// Foo`, Kinds: []string{KindComment, KindCode}}, []string{"a.go:17 comment t1"}},
		{"exact name", Query{Pattern: `^Foo$`, Kinds: call}, fooCalls},
		{"exact name, umbrella", Query{Pattern: `^Foo$`, Kinds: ref}, []string{
			"a.go:10 type_ref t1 Foo", fooCalls[0], fooCalls[1], "a.go:16 ref t1 Foo", fooCalls[2], fooCalls[3],
		}},
		{"exact names", Query{Pattern: `^(Foo|Bar)$`, Kinds: []string{KindTypeRef}}, []string{"a.go:10 type_ref t1 Foo", "a.go:15 type_ref t1 Bar"}},
		{"exact import path", Query{Pattern: `^fmt$`, Kinds: []string{KindImport}}, []string{"a.go:4 import t1 fmt"}},
		{"exact import alias", Query{Pattern: `^(?:Alias|Foo)$`, Kinds: []string{KindImport}}, []string{"a.go:5 import t1 Alias"}},
		{"exact name, folded", Query{Pattern: `^foo$`, Kinds: call, CaseInsensitive: true}, []string{
			fooCalls[0], fooCalls[1], "a.go:20 possible_call t1 foo syntactic-call", fooCalls[2], fooCalls[3],
		}},
		{"exact name, case kept", Query{Pattern: `^foo$`, Kinds: call}, []string{"a.go:20 possible_call t1 foo syntactic-call"}},
		{"exact name without a usage", Query{Pattern: `^Fo$`, Kinds: call}, nil},
		{"literal", Query{Pattern: `^Foo$`, Kinds: call, Literal: true}, nil},
		{"word boundaries", Query{Pattern: `\bFoo\b`, Kinds: call}, fooCalls},
		{"one anchor per side", Query{Pattern: `^Foo|Bar$`, Kinds: []string{KindTypeRef}}, []string{"a.go:15 type_ref t1 Bar"}},
		{"dotted", Query{Pattern: `obj\.Close`, Kinds: call}, []string{"a.go:19 possible_call t1 Close syntactic-call"}},
		{"open paren", Query{Pattern: `\bFoo\(`, Kinds: call}, fooCalls[:3]},
	} {
		tc.q.Limit = 100
		res := h.usage(opts, tc.q)
		assertStrings(t, tc.name, usageLines(res), tc.want...)
		if res.Confirmed+res.Candidates != len(tc.want) {
			t.Errorf("%s: counts %d/%d, want %d in all", tc.name, res.Confirmed, res.Candidates, len(tc.want))
		}
		if slices.Contains(res.Notes, UsageNoteAnchored) {
			t.Errorf("%s: notes %q", tc.name, res.Notes)
		}
	}
}

// A line whose first hit of a kind has another name still gives its later one.
func TestSearchUsageExactNameBeforeKindDedup(t *testing.T) {
	h := newUsageHarness(t, "typescript")
	opts := h.usageOpts(newGitRepo(t, map[string]string{
		"a.ts": "const a = require(\"./Foo\"), b = require(\"Foo\");\nFoo$x(Foo(1));\n$el(2);\n",
	}))
	res := h.usage(opts, Query{Pattern: `^Foo$`, Kinds: []string{KindRef}, Limit: 100})
	assertStrings(t, "later hit", usageLines(res), "a.ts:1 import t1 Foo", "a.ts:2 possible_call t1 Foo syntactic-call")
	el := h.usage(opts, Query{Pattern: `^\$el$`, Kinds: []string{KindRef}, Limit: 100})
	assertStrings(t, "escaped dollar", usageLines(el), "a.ts:3 possible_call t1 $el syntactic-call")
}

// Zone kinds keep the caller's line pattern beside exact-name usage kinds.
func TestSearchUsageExactNameMixedZones(t *testing.T) {
	h := newUsageHarness(t, "go")
	opts := h.usageOpts(newGitRepo(t, map[string]string{"b.go": usageAnchorLines}))
	zones := []string{KindCode, KindComment, KindString}
	mixed := h.usage(opts, Query{Pattern: `^Foo$`, Kinds: append([]string{KindRef}, zones...), Limit: 100})
	assertStrings(t, "mixed", usageLines(mixed),
		"b.go:5 string t1", "b.go:8 code t1", "b.go:8 ref t1 Foo", "b.go:10 possible_call t1 Foo syntactic-call")
	only := h.usage(opts, Query{Pattern: `^Foo$`, Kinds: zones, Limit: 100})
	assertStrings(t, "zones only", usageLines(only), "b.go:5 string t1", "b.go:8 code t1")
	literal := h.usage(opts, Query{Pattern: `^Foo$`, Kinds: append([]string{KindRef}, zones...), Literal: true, Limit: 100})
	assertStrings(t, "literal", usageLines(literal))
}

func TestSearchUsageAnchoredZeroHitNote(t *testing.T) {
	h := newUsageHarness(t, "go")
	opts := h.usageOpts(newGitRepo(t, map[string]string{"a.go": usageAnchorGo}))
	for _, tc := range []struct {
		name string
		q    Query
		want []string
	}{
		{"possible_call", Query{Pattern: `^Foo\(\d\)$`, Kinds: []string{KindPossibleCall}}, []string{UsageNoteAnchored, UsageNotePossibleCall}},
		{"ref", Query{Pattern: `^Foo\(\d\)$`, Kinds: []string{KindRef}}, []string{UsageNoteAnchored, UsageNotePossibleCall}},
		{"type_ref", Query{Pattern: `^Foo\b`, Kinds: []string{KindTypeRef}}, []string{UsageNoteAnchored}},
		{"import", Query{Pattern: `^fmt\b`, Kinds: []string{KindImport}}, []string{UsageNoteAnchored}},
		{"zone", Query{Pattern: `^Foo$`, Kinds: []string{KindComment}}, []string{UsageNoteAnchored}},
		{"no line can match", Query{Pattern: `^Foo\nBar$`, Kinds: []string{KindTypeRef}}, []string{UsageNoteAnchored}},
		{"exact name", Query{Pattern: `^Nope$`, Kinds: []string{KindTypeRef}}, nil},
		{"literal", Query{Pattern: `^Foo\b`, Literal: true, Kinds: []string{KindTypeRef}}, nil},
		{"not anchored", Query{Pattern: `\bNope\b`, Kinds: []string{KindTypeRef}}, nil},
		{"rows before the offset", Query{Pattern: `^\s+Foo\(`, Kinds: []string{KindPossibleCall}, Offset: 50}, []string{UsageNotePossibleCall}},
	} {
		assertStrings(t, tc.name, h.usage(opts, tc.q).Notes, tc.want...)
	}
}

// Files that hold only longer names are no candidates of an exact name.
func TestSearchUsageExactNameSparesFileCap(t *testing.T) {
	h := newUsageHarness(t, "go")
	files := usageCallFiles(UsageFileCap+5, "FooBar()")
	files["zz.go"] = "package p\n\nfunc f() {\n\tFoo()\n}\n"
	res := h.usage(h.usageOpts(newGitRepo(t, files)), Query{Pattern: `^Foo$`, Kinds: []string{KindPossibleCall}, Limit: 5})
	assertStrings(t, "rows", usageLines(res), fmt.Sprintf("zz.go:4 %s t1 Foo %s", KindPossibleCall, MetaSyntacticCall))
	if res.Incomplete {
		t.Fatalf("incomplete: %q", res.Notes)
	}
}
