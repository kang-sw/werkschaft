package wscodeindex

import (
	"bytes"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter"
)

// cppOverrunTail makes the parser stretch a broken function before it over
// all of B.
const cppOverrunTail = `void B(int a) {
  if (a) {
    y();
  }
#ifdef M
  if (a)
#endif
  { x(); }
}
`

// TestExtractCppClampsBrokenFunction pins that a function holding a parse
// error ends at its own "}" and stays a candidate, and that the functions
// recovered from its old span are still reported. The parser gives B's "}" to
// A, so B's own span stays open.
func TestExtractCppClampsBrokenFunction(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"function", `void A(int a) {
  a = b c;
  for (int i = 0; i < n; i++ {
    x();
  }
}
` + cppOverrunTail, []string{
			"fn t2 1-6 A | void A(int a)",
			"fn t2 7-14 B | void B(int a) | map[span_open:true]",
		}},
		{"template", `template <typename T>
void A(T a) {
  a = b c;
  for (int i = 0; i < n; i++ {
    x();
  }
}
` + cppOverrunTail, []string{
			"fn t2 1-7 A | template <typename T> void A(T a) | map[template:true]",
			"fn t2 8-15 B | void B(int a) | map[span_open:true]",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, eol := range []string{"\n", "\r\n"} {
				syms, hasError := extractFixture(t, "cpp", strings.ReplaceAll(tc.src, "\n", eol))
				if !hasError {
					t.Fatalf("eol %q: fixture parsed cleanly", eol)
				}
				assertSymbols(t, syms, tc.want...)
			}
		})
	}
}

// cppBodyFixtures scan from the first "{" of src to its end, which stands in
// for a parser end that runs too far. want is the line of the closing "}", or
// 0 for a refusal.
var cppBodyFixtures = []struct {
	name string
	want int
	src  string
}{
	{"next function", 3, "{\n  if (a) { b(); }\n}\nint next() { return 1; }\n"},

	// Braces that are not code.
	{"strings and characters", 4, "{\n  f(\"}\", '}', L\"{\", u8'{', \"\\\"}\", '\\'', \"\\\\\");\n  g('\"', '}');\n}\nint next() {}\n"},
	{"continued string", 4, "{\n  f(\"a \\\n } b\");\n}\nint next() {}\n"},
	{"raw strings", 4, "{\n  f(R\"(})\", u8R\"x(\"} )\" \\)x\", LR\"(\n}\n)\");}\nint next() {}\n"},
	{"comments", 4, "{ // } don't\n  /* } \"\n   ' */ a();\n}\nint next() {}\n"},
	{"continued line comment", 4, "{\n  // } \\\n  }\n}\nint next() {}\n"},
	{"digit separators", 4, "{\n  a = 1'000 + 0xFF'FF + .5'0; b = '}';\n  c = 1'0;\n}\nint next() {}\n"},
	{"directive", 4, "{\n#define X }\n#error don't }\n}\nint next() {}\n"},
	{"continued directive", 5, "{\n#define X } \\\n  }\\\r\n  }\n}\nint next() {}\n"},
	{"directive comment continues", 5, "{\n#define X /* }\n } */ }\n  a();\n}\nint next() {}\n"},
	{"directive after a comment", 6, "{\n/* a */ #ifdef M\n  if (a) {\n  }\n#endif\n}\nint next() {}\n"},
	{"directive strings", 5, "{\n#define X \"/*\" }\n#define Y '\"' // /*\n  a();\n}\nint next() {}\n"},

	// Conditionals.
	{"equal branches", 9, "{\n#ifdef M\n  if (a) {\n#else\n  if (b) {\n#endif\n    c();\n  }\n}\nint next() {}\n"},
	{"equal elif chain", 11, "{\n#if M\n  if (a) {\n#elif N\n  if (b) {\n#else\n  if (c) {\n#endif\n    d();\n  }\n}\nint next() {}\n"},
	{"nested conditionals", 13, "{\n#if M\n#ifdef N\n  if (a) {\n#else\n  if (b) {\n#endif\n#else\n  if (c) {\n# endif\n    d();\n  }\n}\nint next() {}\n"},
	{"balanced branch without else", 6, "{\n#ifdef M\n  if (a) { b(); }\n#endif\n  c();\n}\nint next() {}\n"},
	{"unequal branches", 0, "{\n#ifdef M\n  if (a) {\n#else\n  b();\n#endif\n  }\n}\nint next() {}\n"},
	{"unequal elif", 0, "{\n#if M\n  a();\n#elif N\n  if (b) {\n#else\n  c();\n#endif\n}\nint next() {}\n"},
	{"open branch without else", 0, "{\n#ifdef M\n  if (a) {\n#endif\n  }\n}\nint next() {}\n"},
	{"open elif without else", 0, "{\n#if M\n  if (a) {\n#elif N\n  if (b) {\n#endif\n  }\n}\nint next() {}\n"},
	{"close inside a conditional", 0, "{\n#ifdef M\n}\n#else\n  a();\n}\n#endif\nint next() {}\n"},
	{"else opened before the body", 0, "{\n  a();\n#else\n  b();\n}\n#endif\nint next() {}\n"},
	{"endif opened before the body", 0, "{\n#endif\n  b();\n}\nint next() {}\n"},
	{"second else", 0, "{\n#if M\n#else\n#else\n#endif\n}\nint next() {}\n"},
	{"directive name behind a comment", 0, "{\n# /* a */ if M\n#endif\n}\nint next() {}\n"},

	// After the match only first branches count.
	{"later function split by a conditional", 1, "{ a(); }\n#ifdef M\nint b() {\n#else\nint b(int c) {\n#endif\n}\nint next() {}\n"},
	{"later branch closes more", 1, "{ a(); }\nint b() {\n#if M\n#if N\n#else\n}\n#endif\n}\n#elif O\n} }\n#else\n}\n#endif\nint next() {}\n"},
	{"later directives without an opener", 1, "{ a(); }\n#else\nint b() {}\n#endif\nint next() {}\n"},
	{"first branch leaves a brace over", 0, "{ a(); }\n#ifdef M\n}\n#else\n#endif\nint next() {}\n"},

	// Braces hidden in macros.
	{"hidden open", 0, "{\n  BEGIN(x)\n  a();\n  }\n  b();\n}\nint next() {}\n"},
	{"hidden close", 0, "{\n  if (a) {\n  END\n}\nint next() {}\n"},
	{"enclosing close", 0, "{\n  a();\n}\n}\nint next() {}\n"},
	// Known limits: the function of the first ends on line 7, where a surplus
	// "{" offsets the hidden one, and that of the second goes on past src.
	{"hidden open offset by a later one", 4, "{\n  BEGIN(x)\n  a();\n  }\n  if (c) {\n    b(); END\n}\nint next() {}\n"},
	{"src ends before the real close", 4, "{\n  BEGIN(x)\n  a();\n  }\n  b();\n"},

	// Tokens without an end, before and after the match.
	{"open string", 0, "{\n  f(\"a);\n}\nint next() {}\n"},
	{"escaped closing quote", 0, "{\n  f(\"a\\\"\n);\n}\nint next() {}\n"},
	{"open character", 0, "{\n  don't();\n}\nint next() {}\n"},
	{"lone quote", 0, "{\n  '\n}\nint next() {}\n"},
	{"open comment", 0, "{\n  a(); /* b\n}\nint next() {}\n"},
	{"open raw string", 0, "{\n  f(R\"x(a)\");\n}\nint next() {}\n"},
	{"raw string without a delimiter", 0, "{\n  f(R\"0123456789abcdefg(a)\");\n}\nint next() {}\n"},
	{"open directive comment", 0, "{\n#define X /* a\n}\nint next() {}\n"},
	{"open comment after the match", 0, "{\n}\nint next() {} /* a"},
	{"escape at the end", 0, "{\n}\n\"a\\"},
	{"no close", 0, "{\n  a();\n"},
	{"no open", 0, "a();\n"},
}

func TestCppBodyClose(t *testing.T) {
	for _, tc := range cppBodyFixtures {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(tc.src)
			closeAt, scanned, ok := cppBodyClose(src, 0)
			got := 0
			if ok {
				if src[closeAt] != '}' || scanned != len(src) {
					t.Fatalf("close at %q, scanned %d of %d", src[closeAt], scanned, len(src))
				}
				got = bytes.Count(src[:closeAt], []byte{'\n'}) + 1
			}
			if got != tc.want || scanned > len(src) {
				t.Fatalf("close on line %d, scanned %d of %d, want line %d", got, scanned, len(src), tc.want)
			}
		})
	}
}

func TestCppHeaderPlain(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{"A::f(int a, std::string b) const ", true},
		{"f(char a = ':', int b /* : */) // :\n", true},
		{"A::A(int a) : x(a), y", false},
		{"A::A(int a) :", false},
		{"f(int a) /* b", false},
	} {
		if scanned, ok := cppHeaderPlain([]byte(tc.header), 0); ok != tc.want || scanned > len(tc.header) {
			t.Errorf("%q: %v, scanned %d, want %v", tc.header, ok, scanned, tc.want)
		}
	}
}

// cppFirstFunction parses src and returns its extractor and its first
// function definition.
func cppFirstFunction(t *testing.T, src string) (*extractor, *gotreesitter.Node) {
	t.Helper()
	language := fixtureLanguage(t, "cpp")
	tree, err := parseWithBudget(language, []byte(src), extractParseMemoryBytes, cppParseTimeoutMicros)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tree.Release)
	x := &extractor{lang: "cpp", language: language, src: []byte(src)}
	root := tree.RootNode()
	for i := 0; i < root.ChildCount(); i++ {
		if n := root.Child(i); x.typ(n) == "function_definition" {
			return x, n
		}
	}
	t.Fatalf("no function definition in %s", root.SExpr(language))
	return nil, nil
}

// TestCppFunctionCloseHeader passes the end of the file as the parser's end,
// since the parser itself ends these short functions correctly.
func TestCppFunctionCloseHeader(t *testing.T) {
	for _, tc := range []struct {
		name, head string
		child      string // the node type that must cause the refusal
		ok         bool
	}{
		{"plain", "void A::f(int a) const", "", true},
		{"member initializers", "A::A(int a) : x(a), y{a}", "field_initializer_list", false},
		{"function-try-block", "void f(int a) try", "try_statement", false},
		{"error before the body", "void f(int a) const 5", "ERROR", false},
		{"stray colon", "A::A(int a) :", "ERROR", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.head + " {\n  b c;\n  run();\n}"
			if tc.child == "try_statement" {
				src += " catch (...) {\n}"
			}
			src += "\nint next(int v) {\n  return v;\n}\n"
			x, n := cppFirstFunction(t, src)
			found := tc.child == ""
			for i := 0; i < n.ChildCount(); i++ {
				found = found || x.typ(n.Child(i)) == tc.child
			}
			if !found {
				t.Fatalf("no %s in %s", tc.child, n.SExpr(x.language))
			}
			closeAt, ok := x.cppFunctionClose(n, uint32(len(src)))
			if ok != tc.ok || ok && int(closeAt) != strings.Index(src, "\n}")+1 {
				t.Fatalf("close at %d, %v, want %v", closeAt, ok, tc.ok)
			}
		})
	}
}

// TestCppFunctionCloseBudget pins the scan budget: a function whose range
// does not fit in what is left keeps the parser's end, unread.
func TestCppFunctionCloseBudget(t *testing.T) {
	const src = "void f(int a) {\n  run();\n}\nint next(int v) {\n  return v;\n}\n"
	x, n := cppFirstFunction(t, src)
	need := len(src) - strings.Index(src, "f(")
	budget := cppScanBudgetFactor * len(src)

	x.cppScanned = budget - need
	if _, ok := x.cppFunctionClose(n, uint32(len(src))); !ok || x.cppScanned != budget {
		t.Fatalf("a range that fits: %v, scanned %d, want %d", ok, x.cppScanned, budget)
	}
	x.cppScanned = budget - need + 1
	if _, ok := x.cppFunctionClose(n, uint32(len(src))); ok || x.cppScanned != budget-need+1 {
		t.Fatalf("a range over the budget: %v, scanned %d", ok, x.cppScanned)
	}
	// Refused scans are charged too.
	x.cppScanned = 0
	x.src = []byte(strings.Replace(src, "run();", "run(';", 1))
	if _, ok := x.cppFunctionClose(n, uint32(len(src))); ok || x.cppScanned == 0 {
		t.Fatalf("an open literal: %v, scanned %d", ok, x.cppScanned)
	}
}

// TestExtractCppCleanFunctionsAreNotScanned pins that error-free functions
// keep the parser's span at no cost, whatever their braces look like.
func TestExtractCppCleanFunctionsAreNotScanned(t *testing.T) {
	const src = `int a(int v) {
#ifdef M
  if (v) { return 1; }
#endif
  return v;
}
A::A(int v) : x{v} {
  run();
}
int broken( = ;
`
	language := fixtureLanguage(t, "cpp")
	tree, err := parseWithBudget(language, []byte(src), extractParseMemoryBytes, cppParseTimeoutMicros)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Release()
	if !tree.RootNode().HasError() {
		t.Fatal("fixture parsed cleanly")
	}
	x := &extractor{lang: "cpp", language: language, src: []byte(src)}
	x.visit(tree.RootNode(), scope{})
	assertSymbols(t, x.out,
		"fn t1 1-6 a | int a(int v)",
		"method t1 7-9 A::A | A::A(int v) : x{v}",
	)
	if x.cppScanned != 0 {
		t.Fatalf("scanned %d bytes of clean functions", x.cppScanned)
	}
}
