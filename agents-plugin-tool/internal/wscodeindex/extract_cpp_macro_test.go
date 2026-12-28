package wscodeindex

import (
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter"
)

// TestExtractCppClassMacroCalls pins which type-less class-body declarations
// are definitions. Each fixture is one file, since an error in one class can
// demote the others.
func TestExtractCppClassMacroCalls(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"with semicolons", `class Foo : public Base {
  DECLARE_DYNAMIC(Foo);
public:
  Foo();
  explicit Foo(int a);
  virtual ~Foo();
  Foo& operator=(const Foo& o);
  operator bool() const;
  STDMETHOD(Bar)();
  STDMETHOD_(ULONG, Baz)();
  RET_MACRO(int) run();
  void go();
  DECLARE_MESSAGE_MAP();
};
`, []string{
			"type t1 1-14 Foo | class Foo : public Base",
			"method t1 4-4 Foo::Foo | Foo() | map[decl:true]",
			"method t1 5-5 Foo::Foo | explicit Foo(int a) | map[decl:true]",
			"method t1 6-6 Foo::~Foo | virtual ~Foo() | map[decl:true]",
			"method t1 7-7 Foo::operator= | Foo& operator=(const Foo& o) | map[decl:true]",
			"method t1 8-8 Foo::operator bool | operator bool() const | map[decl:true]",
			"method t1 9-9 Foo::Bar | STDMETHOD(Bar)() | map[decl:true]",
			"method t1 10-10 Foo::Baz | STDMETHOD_(ULONG, Baz)() | map[decl:true]",
			"method t2 11-11 Foo::run | RET_MACRO(int) run() | map[decl:true]",
			"method t1 12-12 Foo::go | void go() | map[decl:true]",
		}},
		{"without a semicolon before a member", `class Foo : public Base {
  DECLARE_MESSAGE_MAP()
  Foo();
  void go();
};
`, []string{
			"type t1 1-5 Foo | class Foo : public Base",
			"method t1 3-3 Foo::Foo | Foo() | map[decl:true]",
			"method t1 4-4 Foo::go | void go() | map[decl:true]",
		}},
		{"without a semicolon before the end", `class Foo : public Base {
  Foo();
  void go();
  DECLARE_MESSAGE_MAP()
};
`, []string{
			"type t1 1-5 Foo | class Foo : public Base",
			"method t1 2-2 Foo::Foo | Foo() | map[decl:true]",
			"method t1 3-3 Foo::go | void go() | map[decl:true]",
		}},
		{"argument without a semicolon", `class Foo : public Base {
  DECLARE_DYNAMIC(Foo)
  void go();
  DECLARE_DYNAMIC(Foo)
};
`, []string{
			"type t1 1-5 Foo | class Foo : public Base",
			"method t1 3-3 Foo::go | void go() | map[decl:true]",
		}},
		// The parser reads the macro and the constructor as one bit-field.
		{"before an access specifier", `class Foo {
  DECLARE_DYNAMIC(Foo)
public:
  Foo();
  void go();
};
`, []string{
			"type t1 1-6 Foo | class Foo",
			"method t1 5-5 Foo::go | void go() | map[decl:true]",
		}},
		{"nested class and templates", `class Foo {
  struct In {
    In();
    DECLARE_X();
  };
  template <typename T> Foo(T v);
  template <typename T> DECLARE_Y(T);
};
template <typename T>
struct Box<T*> {
  Box();
  DECLARE_X();
};
`, []string{
			"type t1 1-8 Foo | class Foo",
			"type t1 2-5 Foo::In | struct In",
			"method t1 3-3 Foo::In::In | In() | map[decl:true]",
			"method t1 6-6 Foo::Foo | template <typename T> Foo(T v) | map[decl:true template:true]",
			"type t1 9-13 Box | template <typename T> struct Box<T*> | map[template:true]",
			"method t1 11-11 Box::Box | Box() | map[decl:true]",
		}},
		// The second macro makes recovery swallow the class's "}" into the
		// first one's declaration, so the class parses as an ERROR node and the
		// declarations in it have no owner. CWidget() ends at its own ";".
		{"stray closing brace", `class CWidget {
  CWidget();
  DECLARE_X()
protected:
  DECLARE_MESSAGE_MAP()
};
int after();
`, []string{
			"type t2 1-6 CWidget | class CWidget",
			"fn t2 2-2 CWidget | CWidget() | map[decl:true]",
			"fn t2 7-7 after | int after() | map[decl:true]",
		}},
		{"maskable export macro", `class MY_API Foo {
  DECLARE_DYNAMIC(Foo);
  Foo();
  ~Foo();
};
`, []string{
			"type t1 1-5 Foo | class MY_API Foo | map[macro_masked:true]",
			"method t1 3-3 Foo::Foo | Foo() | map[decl:true]",
			"method t1 4-4 Foo::~Foo | ~Foo() | map[decl:true]",
		}},
		// The class is misread as a function, and its constructors as calls.
		{"other export macro", `class MY_EXPORTED Foo {
  Foo();
  ~Foo();
  void go();
};
`, []string{
			"type t2 1-5 Foo | class MY_EXPORTED Foo",
			"method t2 4-4 Foo::go | void go() | map[decl:true]",
		}},
		{"file scope", `IMPLEMENT_DYNAMIC(Foo, Base)
int next(int v) { return v; }
IMPLEMENT_DYNAMIC(Foo, Base);
`, []string{
			"fn t1 2-2 next | int next(int v)",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			syms, _ := extractFixture(t, "cpp", tc.src)
			assertSymbols(t, syms, tc.want...)
		})
	}
}

// TestExtractCppRecoveryMacroBoundary pins that the stray-brace filter leaves
// body-bearing macros alone. A macro with a brace body is a
// function_definition and stays a row: its signature may be the only trace of
// the declared name, and dropping the shape would also drop test blocks and
// constructors with a lost owner.
func TestExtractCppRecoveryMacroBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"interface macro", `DECLARE_INTERFACE_(IFoo, IUnknown) {
  STDMETHOD(Step)(THIS) PURE;
};
`, []string{"fn t2 1-3 DECLARE_INTERFACE_ | DECLARE_INTERFACE_(IFoo, IUnknown)"}},
		{"test block", `TEST(Suite, Name) {
  run();
}
`, []string{"fn t1 1-3 TEST | TEST(Suite, Name)"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			syms, _ := extractFixture(t, "cpp", tc.src)
			assertSymbols(t, syms, tc.want...)
		})
	}
}

// TestCppMacroCallNeedsCleanHeader pins that the filter does nothing without
// a trusted class name, where a constructor cannot be told from a macro call,
// or outside C++.
func TestCppMacroCallNeedsCleanHeader(t *testing.T) {
	const src = "class Foo {\n  DECLARE_X();\n};\n"
	language := fixtureLanguage(t, "cpp")
	tree, err := parseWithBudget(language, []byte(src), extractParseMemoryBytes, cppParseTimeoutMicros)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Release()
	x := &extractor{lang: "cpp", language: language, src: []byte(src)}
	body := x.field(tree.RootNode().Child(0), "body")
	if body == nil {
		t.Fatalf("no class body in %s", tree.RootNode().SExpr(language))
	}
	for _, tc := range []struct {
		name, lang, owner string
		clean             bool
		want              int
	}{
		{"clean header", "cpp", "Foo", true, 0},
		{"unclean header", "cpp", "Foo", false, 1},
		{"constructor", "cpp", "ns::DECLARE_X", true, 1},
		{"other language", "c", "Foo", true, 1},
	} {
		s := scope{}.member(tc.owner, true)
		s.cleanClass = tc.clean
		x.lang, x.out = tc.lang, nil
		x.visitChildren(body, s)
		if len(x.out) != tc.want {
			t.Errorf("%s: %d rows, want %d:\n%s", tc.name, len(x.out), tc.want, symbolLines(x.out))
		}
	}
}

// TestCppHasStrayBrace pins which braces count as stray and where the search
// stops. The trees are built by hand, since source text cannot choose how the
// parser recovers.
func TestCppHasStrayBrace(t *testing.T) {
	language := fixtureLanguage(t, "cpp")
	x := &extractor{lang: "cpp", language: language}
	symbol := func(name string, named bool) gotreesitter.Symbol {
		for i, n := range language.SymbolNames {
			if n == name && language.SymbolMetadata[i].Named == named {
				return gotreesitter.Symbol(i)
			}
		}
		t.Fatalf("no symbol %q", name)
		return 0
	}
	leaf := func(name string, named bool) *gotreesitter.Node {
		return gotreesitter.NewLeafNode(symbol(name, named), named, 0, 1, gotreesitter.Point{}, gotreesitter.Point{Column: 1})
	}
	parent := func(sym gotreesitter.Symbol, children ...*gotreesitter.Node) *gotreesitter.Node {
		return gotreesitter.NewParentNode(sym, true, children, nil, 0)
	}
	errNode := func(children ...*gotreesitter.Node) *gotreesitter.Node {
		return parent(gotreesitter.Symbol(65535), children...)
	}
	decl := func(children ...*gotreesitter.Node) *gotreesitter.Node {
		return parent(symbol("declaration", true), children...)
	}
	open := func() *gotreesitter.Node { return leaf("{", false) }
	shut := func() *gotreesitter.Node { return leaf("}", false) }
	nested := func(depth int) *gotreesitter.Node {
		n := shut()
		for range depth {
			n = errNode(n)
		}
		return n
	}
	after := func(siblings int) *gotreesitter.Node {
		children := make([]*gotreesitter.Node, siblings, siblings+1)
		for i := range children {
			children[i] = leaf("identifier", true)
		}
		return errNode(append(children, shut())...)
	}
	body := func() *gotreesitter.Node {
		return parent(symbol("compound_statement", true), shut(), errNode(shut()))
	}
	for _, tc := range []struct {
		name string
		node *gotreesitter.Node
		want bool
	}{
		{"stray in ERROR", decl(errNode(leaf("identifier", true), shut())), true},
		{"stray in nested ERROR", decl(nested(2)), true},
		{"direct stray beside an ERROR", decl(errNode(leaf("identifier", true)), shut()), true},
		{"pair inside one ERROR", decl(errNode(open(), shut())), false},
		{"pair across ERRORs", decl(errNode(open()), errNode(shut())), false},
		{"pair from declaration to ERROR", decl(open(), errNode(shut())), false},
		{"braces inside a body", decl(body(), errNode(leaf("identifier", true))), false},
		{"clean declaration", decl(shut()), false},
		{"at the depth bound", decl(nested(cppMaxRecoveryDepth)), true},
		{"past the depth bound", decl(nested(cppMaxRecoveryDepth + 1)), false},
		// The ERROR itself takes one unit of the node budget.
		{"at the node bound", decl(after(cppMaxRecoveryNodes - 2)), true},
		{"past the node bound", decl(after(cppMaxRecoveryNodes - 1)), false},
	} {
		if got := x.cppHasStrayBrace(tc.node); got != tc.want {
			t.Errorf("%s: %v, want %v: %s", tc.name, got, tc.want, tc.node.SExpr(language))
		}
	}
}

// TestCppRecoveryMacroBoundarySignatureSearch pins why the interface macro row
// is kept: a signature search for the interface name finds it.
func TestCppRecoveryMacroBoundarySignatureSearch(t *testing.T) {
	syms, _ := extractFixture(t, "cpp", "DECLARE_INTERFACE_(IFoo, IUnknown) {\n  STDMETHOD(Step)(THIS) PURE;\n};\n")
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedBlob(t, db, "o1", "cpp", syms...)
	mapPath(t, db, wt, "i.h", "o1", "cpp", false)
	res := mustSearch(t, db, "/w/a", Query{Pattern: "IFoo", MatchIn: matchInSignature})
	if got := strings.Join(rowKeys(res.Rows), ", "); got != "i.h:1:DECLARE_INTERFACE_:2" {
		t.Errorf("rows %q", got)
	}
}
