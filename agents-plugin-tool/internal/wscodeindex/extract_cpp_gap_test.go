package wscodeindex

import (
	"fmt"
	"strings"
	"testing"
)

// cppGapTail follows each split fixture: two whole functions whose own spans
// show where an overrun would end.
const cppGapTail = `int next(int v) {
  return v;
}
int last(int v) {
  return v;
}
`

// cppGapSplitFixtures are functions whose conditional branches repeat a brace
// that has one partner outside the conditional. Each is extracted alone and
// followed by cppGapTail, so split must end at its own "}".
var cppGapSplitFixtures = []struct{ name, want, src string }{
	{"shared close", "split 1-10", `void split(int a, int b) {
#ifndef M
  if (a) {
#else
  if (b) {
#endif
    work(a);
  }
  done(b);
}
`},
	{"balanced conditional nested in the first branch", "split 1-15", `void split(int a, int b) {
#ifndef M
#ifdef N
  if (a) { work(1); }
#else
  if (b) { work(2); }
#endif
  if (a) {
#else
  if (b) {
#endif
    work(a);
  }
  done(b);
}
`},
	{"else if", "split 1-13", `void split(int a, int b, int c) {
  if (a) {
    work(a);
  }
#ifndef M
  else if (b) {
#else
  else if (c) {
#endif
    work(b);
  }
  done(c);
}
`},
	{"elif chain", "split 1-12", `void split(int a, int b, int c) {
#if defined(M)
  if (a) {
#elif defined(N)
  if (b) {
#else
  if (c) {
#endif
    work(a);
  }
  done(b);
}
`},
	{"one shared open after the conditional", "split 1-11", `void split(int a, int b) {
#ifndef M
  if (a)
#else
  if (b)
#endif
  {
    work(a);
  }
  done(b);
}
`},
}

// TestExtractCppGapSplitConditional pins that a function split by a
// conditional ends at its own "}" and that the functions after it keep their
// spans. The "else if" shape also yields a candidate named "if", which is not
// covered here.
func TestExtractCppGapSplitConditional(t *testing.T) {
	for _, tc := range cppGapSplitFixtures {
		t.Run(tc.name, func(t *testing.T) {
			syms, hasError := extractFixture(t, "cpp", tc.src+cppGapTail)
			if !hasError {
				t.Fatal("fixture parsed cleanly")
			}
			n := strings.Count(tc.src, "\n")
			want := []string{tc.want, fmt.Sprintf("next %d-%d", n+1, n+3), fmt.Sprintf("last %d-%d", n+4, n+6)}
			var got []string
			for _, sym := range syms {
				if sym.Name != "if" {
					got = append(got, cppGapSpan(sym))
				}
			}
			assertCppGapSpans(t, got, want)
		})
	}
}

// cppGapSpan renders a span as "qname start-end", then its meta if any.
func cppGapSpan(sym Symbol) string {
	s := fmt.Sprintf("%s %d-%d", sym.QName, sym.Start, sym.End)
	if sym.Meta != nil {
		s += fmt.Sprintf(" %v", sym.Meta)
	}
	return s
}

func assertCppGapSpans(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("spans:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// cppGapScanFixtures run the gap scanner over a whole tree, so each branch
// shape reaches it whether or not the parser reports an ERROR there.
var cppGapScanFixtures = []struct {
	name, src string
	want      []string
}{
	{"every branch closes", `void split(int a) {
#ifdef M
  work(a);
}
#else
  done(a);
}
#endif
int next(int v) {
  return v;
}
`, []string{"split 1-4", "next 9-11"}},
	{"every branch closes inside a type", `struct Outer {
  void f(int a) {
#ifdef M
    work(a);
  }
#else
    done(a);
  }
#endif
  int x;
};
int next(int v) {
  return v;
}
`, []string{"Outer 1-11", "next 12-14"}},
	{"locals of a function inside a later branch", `#ifdef M
int one(int v);
#else
int two(int v) {
  Foo bar(1, 2);
  return v;
}
#endif
int next(int v) {
  return v;
}
`, []string{"one 2-2", "two 4-7", "next 9-11"}},
	{"locals after the first branch closed the function", `int split(int v) {
#ifdef M
  return v;
}
#else
  Foo bar(1, 2);
  return v;
}
#endif
int next(int v) {
  return v;
}
`, []string{"split 1-4", "next 10-12"}},
	{"both headers share one close", `#ifdef M
int one(int a) {
#else
int two(int a, int b) {
#endif
  Foo bar(1, 2);
  return a;
}
int next(int v) {
  return v;
}
`, []string{"one 2-8", "two 4-8", "next 9-11"}},
	{"every elif header shares one close", `#if defined(M)
int one(int a) {
#elif defined(N)
int two(int a) {
#else
int three(int a) {
#endif
  return a;
}
int next(int v) {
  return v;
}
`, []string{"one 2-9", "two 4-9", "three 6-9", "next 10-12"}},
	{"both type headers share one close", `#ifdef M
struct One {
#else
struct Two {
#endif
  int x;
};
int next(int v) {
  return v;
}
`, []string{"One 2-7", "Two 4-7", "next 8-10"}},
	{"split conditional nested in a later branch", `void split(int a) {
#if M
  if (a) {
#else
#ifdef N
  while (a) {
#else
  for (;;) {
#endif
#endif
    work(a);
  }
}
int next(int v) {
  return v;
}
`, []string{"split 1-13", "next 14-16"}},
	{"spaced directives", `void split(int a, int b) {
# ifndef M
  if (a) {
# else
  if (b) {
# endif
    work(a);
  }
}
int next(int v) {
  return v;
}
`, []string{"split 1-9", "next 10-12"}},
	{"directives without an opener", `void split(int a) {
  work(a);
#else
  done(a);
}
#endif
int next(int v) {
  return v;
}
`, []string{"split 1-5", "next 7-9"}},
	{"member initializers split before the body", `A::A(int a) :
#ifdef M
  x(a) {
#else
  y(a) {
#endif
  run();
}
int next(int v) {
  return v;
}
`, []string{"A::A 1-8", "next 9-11"}},
	{"a header still waiting for its body is not rejoined", `#ifdef M
A::A(int a) {
#else
B::B(int a) :
#endif
  run();
}
int next(int v) {
  return v;
}
`, []string{"A::A 2-7", "B::B 4-10 map[span_open:true]", "next 8-10"}},
	// Known limit: the first branch opens nothing, so the shared "}" is not
	// credited to the later branch.
	{"only a later branch opens", `#ifdef M
int one(int v);
#else
int two(int v) {
#endif
  return v;
}
int next(int v) {
  return v;
}
`, []string{"one 2-2", "two 4-10 map[span_open:true]", "next 8-10"}},
	{"unclosed type", `struct Outer {
  struct Inner {
    int x;
  };
  int y;
`, []string{"Outer 1-5 map[span_open:true]", "Inner 2-4"}},
	{"unclosed function", `int done(int v) {
  return v;
}
int open(int v) {
  work(v);
  return v;
`, []string{"done 1-3", "open 4-6 map[span_open:true]"}},
	{"dropped at a semicolon", `int odd(int a) : 3;
int next(int v) {
  return v;
}
`, []string{"odd 1-4 map[span_open:true]", "next 2-4"}},
}

func TestCppGapScanConditionals(t *testing.T) {
	language := fixtureLanguage(t, "cpp")
	for _, tc := range cppGapScanFixtures {
		t.Run(tc.name, func(t *testing.T) {
			tree, err := parseWithBudget(language, []byte(tc.src), extractParseMemoryBytes, cppParseTimeoutMicros)
			if err != nil {
				t.Fatal(err)
			}
			defer tree.Release()
			x := &extractor{lang: "cpp", language: language, src: []byte(tc.src)}
			x.cppGapCandidates(tree.RootNode(), scope{}, 0)
			var got []string
			for _, sym := range x.out {
				got = append(got, cppGapSpan(sym))
			}
			assertCppGapSpans(t, got, tc.want)
		})
	}
}
