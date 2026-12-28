package wscodeindex

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/odvcencio/gotreesitter"
	grammarruntime "github.com/odvcencio/gotreesitter/grammars/wsruntime"
)

// fixtureLanguage loads a real grammar from the pinned module cache, so every
// extraction test parses with the same bytes the Core98 pack ships.
func fixtureLanguage(t *testing.T, name string) *gotreesitter.Language {
	t.Helper()
	moduleDir, _ := pinnedGrammarModule(t)
	lang, release, err := loadGrammarLanguage(name, pinnedGrammarBlob(t, moduleDir, name))
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	t.Cleanup(release)
	return lang
}

func extractFixture(t *testing.T, lang, src string) ([]Symbol, bool) {
	t.Helper()
	syms, hasError, _, err := extract(lang, fixtureLanguage(t, lang), []byte(src))
	if err != nil {
		t.Fatalf("extract %s: %v", lang, err)
	}
	return syms, hasError
}

// symbolLine renders one symbol as "kind tier start-end qname | sig | meta".
func symbolLine(s Symbol) string {
	line := fmt.Sprintf("%s t%d %d-%d %s | %s", s.Kind, s.Tier, s.Start, s.End, s.QName, s.Sig)
	if len(s.Meta) > 0 {
		line += fmt.Sprintf(" | %v", s.Meta)
	}
	return line
}

func assertSymbols(t *testing.T, got []Symbol, want ...string) {
	t.Helper()
	lines := make([]string, len(got))
	for i, s := range got {
		lines[i] = symbolLine(s)
		if s.Start < 1 || s.End < s.Start {
			t.Errorf("symbol %s has span %d-%d", s.QName, s.Start, s.End)
		}
		if !strings.HasSuffix(s.QName, s.Name) || s.Name == "" {
			t.Errorf("symbol %q has leaf name %q", s.QName, s.Name)
		}
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("symbols:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

func TestExtractGo(t *testing.T) {
	syms, hasError := extractFixture(t, "go", `package p

// S holds a value.
// Second line.
type S[T any] struct {
	x int
}

type (
	A = int
	// I is grouped.
	I interface {
		M(x int) error
	}
)

const (
	C1, C2 = 1, 2
)

var V = 3

// Close releases s.
func (s *S[T]) Close(
	force bool,
) error {
	return nil
}

func TestFoo(t *testing.T) {
	inner := 1
	_ = inner
}

func Testable() {}

func asm(x int) int
`)
	if hasError {
		t.Fatal("valid Go reported a parse error")
	}
	assertSymbols(t, syms,
		"type t1 5-7 S | type S[T any] struct | map[doc_lines:2 fields:x int]",
		"type t1 10-10 A | type A = int",
		"type t1 12-14 I | type I interface | map[doc_lines:1 fields:M]",
		"method t1 13-13 I::M | M(x int) error | map[decl:true]",
		"const t1 18-18 C1 | const C1, C2 = 1, 2",
		"const t1 18-18 C2 | const C1, C2 = 1, 2",
		"var t1 21-21 V | var V = 3",
		"method t1 24-28 S::Close | func (s *S[T]) Close( force bool, ) error | map[doc_lines:1]",
		"test t1 30-33 TestFoo | func TestFoo(t *testing.T)",
		"fn t1 35-35 Testable | func Testable()",
		"fn t1 37-37 asm | func asm(x int) int | map[decl:true]",
	)
}

func TestExtractTypeScript(t *testing.T) {
	syms, hasError := extractFixture(t, "typescript", `/** Shape doc. */
export interface Shape<T> {
  area(): number;
  name: string;
}
export type ID = string | number;
export enum Color { Red, Green }
export abstract class Base {
  abstract draw(): void;
  constructor(private x: number) {}
  get size(): number { return 1 }
  static make = (n: number) => new Base(n);
}
export const add = (a: number, b: number): number => a + b;
let counter = 0;
declare function ext(x: string): void;
namespace NS { export function inner() { const hidden = 1; } }
export default function main() {}
describe("suite", () => {
  const fixture = 1;
  it.only("works", async () => {});
});
`)
	if hasError {
		t.Fatal("valid TypeScript reported a parse error")
	}
	assertSymbols(t, syms,
		"type t1 2-5 Shape | interface Shape<T> | map[doc_lines:1 fields:name: string]",
		"method t1 3-3 Shape::area | area(): number | map[decl:true]",
		"type t1 6-6 ID | type ID = string | number",
		"type t1 7-7 Color | enum Color",
		"type t1 8-13 Base | abstract class Base",
		"method t1 9-9 Base::draw | abstract draw(): void | map[decl:true]",
		"method t1 10-10 Base::constructor | constructor(private x: number)",
		"method t1 11-11 Base::size | get size(): number",
		"method t1 12-12 Base::make | static make = (n: number) =>",
		"fn t1 14-14 add | const add = (a: number, b: number): number =>",
		"var t1 15-15 counter | let counter = 0",
		"fn t1 16-16 ext | function ext(x: string): void | map[decl:true]",
		"type t1 17-17 NS | namespace NS",
		"fn t1 17-17 NS::inner | function inner()",
		"fn t1 18-18 main | function main()",
		"test t1 19-22 suite | describe(\"suite\", () =>",
		"test t1 21-21 suite::works | it.only(\"works\", async () =>",
	)
}

func TestExtractTSX(t *testing.T) {
	syms, hasError := extractFixture(t, "tsx", `import React from "react";

interface Props { title: string }

export const Button = ({ title }: Props) => <button>{title}</button>;

export default function App(): JSX.Element {
  return (
    <div>
      <Button title="x" />
    </div>
  );
}

class Panel extends React.Component<Props> {
  render() { return <section />; }
}
`)
	if hasError {
		t.Fatal("valid TSX reported a parse error")
	}
	assertSymbols(t, syms,
		"type t1 3-3 Props | interface Props | map[fields:title: string]",
		"fn t1 5-5 Button | const Button = ({ title }: Props) =>",
		"fn t1 7-13 App | function App(): JSX.Element",
		"type t1 15-17 Panel | class Panel extends React.Component<Props>",
		"method t1 16-16 Panel::render | render()",
	)
}

func TestExtractJavaScript(t *testing.T) {
	syms, hasError := extractFixture(t, "javascript", `/**
 * Adds two numbers.
 */
export function add(a, b) { return a + b; }

export class Store extends Base {
  get size() { return 0; }
  static create() { return new Store(); }
  handler = () => {};
}

const API_URL = "https://example.invalid";
var legacy = 1, other = 2;
module.exports = { add };

describe(`+"`store`"+`, function () {
  test("adds", () => {
    const local = 1;
  });
});

function* gen() {}
`)
	if hasError {
		t.Fatal("valid JavaScript reported a parse error")
	}
	assertSymbols(t, syms,
		"fn t1 4-4 add | function add(a, b) | map[doc_lines:3]",
		"type t1 6-10 Store | class Store extends Base",
		"method t1 7-7 Store::size | get size()",
		"method t1 8-8 Store::create | static create()",
		"method t1 9-9 Store::handler | handler = () =>",
		"const t1 12-12 API_URL | const API_URL = \"https://example.invalid\"",
		"var t1 13-13 legacy | var legacy = 1",
		"var t1 13-13 other | var other = 2",
		"test t1 16-20 store | describe(`store`, function ()",
		"test t1 17-19 store::adds | test(\"adds\", () =>",
		"fn t1 22-22 gen | function* gen()",
	)
}

// TestExtractPythonNestedIndentation checks that the indentation scanner
// closes nested blocks where the source dedents, so owners and spans follow
// the real nesting.
func TestExtractPythonNestedIndentation(t *testing.T) {
	syms, hasError := extractFixture(t, "python", `MAX_SIZE = 3
name: str = "x"

# Outer doc comment.
class Outer(Base):
    """Outer docstring
    spans two lines."""
    attr = 1

    class Inner:
        def deep(self):
            if self:
                for i in range(3):
                    pass
            return None

    def after_inner(self):  # back at Outer level
        pass

    @staticmethod
    async def run(x: int) -> int:
        def local():
            pass
        return 2

def top():
    hidden = 1

class TestThing:
    def test_case(self):
        pass

type Alias = int
`)
	if hasError {
		t.Fatal("valid Python reported a parse error")
	}
	assertSymbols(t, syms,
		"const t1 1-1 MAX_SIZE | MAX_SIZE = 3",
		"var t1 2-2 name | name: str = \"x\"",
		"type t1 5-24 Outer | class Outer(Base) | map[doc_lines:2]",
		"var t1 8-8 Outer::attr | attr = 1",
		"type t1 10-15 Outer::Inner | class Inner",
		"method t1 11-15 Outer::Inner::deep | def deep(self)",
		"method t1 17-18 Outer::after_inner | def after_inner(self)",
		"method t1 20-24 Outer::run | async def run(x: int) -> int",
		"fn t1 26-27 top | def top()",
		"type t1 29-31 TestThing | class TestThing",
		"test t1 30-31 TestThing::test_case | def test_case(self)",
		"type t1 33-33 Alias | type Alias = int",
	)
}

// TestExtractParseErrorsDegradeToCandidates checks that intact definitions
// stay confirmed, definitions touching an error become candidates, and
// keyword-led fragments in parse gaps surface as candidates.
func TestExtractParseErrorsDegradeToCandidates(t *testing.T) {
	cases := []struct {
		lang, src string
		want      []string
	}{
		{"go", `package p

func Good() {}

func Broken(x int {
	return
}

type T struct {
`, []string{
			"fn t1 3-3 Good | func Good()",
			"fn t2 5-7 Broken | func Broken(x int",
			"type t2 9-9 T | type T struct",
		}},
		{"python", `def good():
    pass

def broken(x:
    return x

class Fine:
    def ok(self):
        pass
`, []string{
			"fn t1 1-2 good | def good()",
			"fn t2 4-4 broken | def broken(x:",
			"type t1 7-9 Fine | class Fine",
			"method t1 8-9 Fine::ok | def ok(self)",
		}},
		{"go", `package p

func (s *S[T]) Broken( {
}

func After() {}
`, []string{
			"method t2 3-4 S::Broken | func (s *S[T]) Broken(",
			"fn t1 6-6 After | func After()",
		}},
		// Unclosed-brace JavaScript now recovers through MISSING "}" nodes with
		// no ERROR left (and no symbols), so this case keeps an ERROR gap
		// with a broken parameter list instead.
		{"javascript", `function ok() {}
function bad(a {
  return a;
}
class Later { m() {} }
`, []string{
			"fn t1 1-1 ok | function ok()",
			"fn t2 2-4 bad | function bad(a",
			"type t1 5-5 Later | class Later",
			"method t1 5-5 Later::m | m()",
		}},
		{"typescript", `export function ok(): void {}
function bad(a: number {
  return a;
}
class Later { m() {} }
`, []string{
			"fn t1 1-1 ok | function ok(): void",
			"fn t2 2-4 bad | function bad(a: number",
			"type t1 5-5 Later | class Later",
			"method t1 5-5 Later::m | m()",
		}},
	}
	for i, tc := range cases {
		t.Run(fmt.Sprintf("%d_%s", i, tc.lang), func(t *testing.T) {
			syms, hasError := extractFixture(t, tc.lang, tc.src)
			if !hasError {
				t.Fatal("broken source reported no parse error")
			}
			assertSymbols(t, syms, tc.want...)
		})
	}
}

func parseHasError(t *testing.T, lang *gotreesitter.Language, src string) bool {
	t.Helper()
	tree, err := gotreesitter.NewParser(lang).Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Release()
	root := tree.RootNode()
	if root == nil {
		t.Fatalf("parse of %q returned no root", src)
	}
	return root.HasError()
}

// TestExtractPostDecodeRepairsCore98 parses each source with the code index
// loader and with the pre-fix grammarruntime.LoadLanguage path, which skips
// the runtime's post-decode repairs, and pins the error status on both, so a
// source that stops exercising a repair fails here too.
//
// Only Rust, Scala, JavaScript and TSX have sources that error without the
// repairs. The TypeScript optional-chain, Python reduce-chain and Dart
// collapsed-leaf repairs leave the error status of every source tried
// unchanged, as does the reserved-word sidecar for keyword-named identifiers
// in allowed positions; for those the sources pin a clean parse,
// TestGrammarRuntimePostDecodeRepairs pins the repaired tables, and the
// "reserved" cases pin the sidecar in effect: it rejects a reserved word as a
// declaration name, as C tree-sitter does, where the pre-fix path accepts it.
func TestExtractPostDecodeRepairsCore98(t *testing.T) {
	moduleDir, _ := pinnedGrammarModule(t)
	// A valid TSX file (upstream issue 1669) that only errors pre-fix.
	tsxIssue, err := os.ReadFile(filepath.Join(moduleDir, "grammars", "testdata", "tsx_issue1669.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		lang, name, src string
		postErr, preErr bool
	}{
		// Without the no-lookahead lex-mode repair every comment errors.
		{"rust", "line", "// c\nfn a() {}\n", false, true},
		{"rust", "outer_doc", "/// doc\nfn a() {}\n", false, true},
		{"rust", "inner_doc", "//! inner\nfn a() {}\n", false, true},
		{"rust", "block", "/* block */\nfn a() {}\n", false, true},
		{"rust", "block_doc", "/** doc block */\nfn a() {}\n", false, true},
		{"rust", "trailing", "fn a() {} // trailing\n", false, true},
		{"rust", "in_block", "fn a() { /* inside */ }\n", false, true},
		{"rust", "mid_file", "fn a() {}\n// mid\nfn b() {}\n", false, true},
		// using_directive is a non-terminal extra nested inside comment.
		{"scala", "using_directive", "//> using scala 3.3.0\nobject Main\n", false, true},
		{"scala", "line_comment", "// plain\nobject Main\n", false, true},
		{"javascript", "optional_member", "a?.b;\n", false, false},
		{"javascript", "optional_subscript", "a?.[0];\n", false, false},
		{"javascript", "optional_call", "a?.();\n", false, false},
		{"javascript", "ternary_not_optional_chain", "x ?.5 : 1;\n", false, true},
		{"javascript", "keyword_names", "obj.if = 1; class A { if() {} }\n", false, false},
		{"javascript", "reserved", "var if = 1;\n", true, false},
		{"typescript", "optional_member", "a?.b;\n", false, false},
		{"typescript", "optional_subscript", "a?.[0];\n", false, false},
		{"typescript", "optional_call", "a?.();\n", false, false},
		{"tsx", "optional_member", "a?.b;\n", false, false},
		{"tsx", "optional_subscript", "a?.[0];\n", false, false},
		{"tsx", "optional_call", "a?.();\n", false, false},
		{"tsx", "issue1669", string(tsxIssue), false, true},
		{"python", "soft_keyword_name", "match = 1\nprint(x.if_)\ndef f(type): pass\n", false, false},
		{"python", "newline_statements", "x = 1\nif x:\n    pass\nreturn\n", false, false},
		{"python", "reserved", "def if(): pass\n", true, false},
		{"php", "keyword_names", "<?php class A { public function default() {} }\n$obj->case();\n", false, false},
		{"php", "reserved", "<?php function if() {}\n", true, false},
		{"dart", "nullable_type", "int? x;\n", false, false},
		{"dart", "null_literal", "var y = null;\n", false, false},
	}
	type languages struct{ post, pre *gotreesitter.Language }
	loaded := map[string]languages{}
	preOnly := map[string]int{}
	for _, tc := range cases {
		l, ok := loaded[tc.lang]
		if !ok {
			pre, err := grammarruntime.LoadLanguage(tc.lang, pinnedGrammarBlob(t, moduleDir, tc.lang))
			if err != nil {
				t.Fatalf("pre-fix load %s: %v", tc.lang, err)
			}
			l = languages{post: fixtureLanguage(t, tc.lang), pre: pre}
			loaded[tc.lang] = l
		}
		if tc.preErr && !tc.postErr {
			preOnly[tc.lang]++
		}
		t.Run(tc.lang+"/"+tc.name, func(t *testing.T) {
			if got := parseHasError(t, l.post, tc.src); got != tc.postErr {
				t.Errorf("has_error = %v, want %v", got, tc.postErr)
			}
			if got := parseHasError(t, l.pre, tc.src); got != tc.preErr {
				t.Errorf("pre-fix has_error = %v, want %v", got, tc.preErr)
			}
		})
	}
	if preOnly["rust"] < 7 {
		t.Errorf("%d Rust comment cases error only pre-fix, want at least 7", preOnly["rust"])
	}
	for _, lang := range []string{"scala", "javascript", "tsx"} {
		if preOnly[lang] == 0 {
			t.Errorf("no %s source errors only pre-fix", lang)
		}
	}

	// Symbols still come out of Rust sources carrying every comment form.
	syms, hasError := extractFixture(t, "rust", `//! Crate docs.
/// Outer doc.
pub struct W { a: i32 }
/* block */
/** Block doc. */
impl W {
    // mid
    pub fn new() -> Self { W { a: 0 } } // trailing
    fn get(&self) -> i32 { /* inside */ self.a }
}
// end
fn free() {}
`)
	if hasError {
		t.Fatal("commented Rust reported a parse error")
	}
	assertSymbols(t, syms,
		"type t1 3-3 W | pub struct W | map[doc_lines:2 fields:a: i32]",
		"method t1 8-8 W::new | pub fn new() -> Self | map[doc_lines:1]",
		"method t1 9-9 W::get | fn get(&self) -> i32",
		"fn t1 12-12 free | fn free() | map[doc_lines:1]",
	)
}

func TestExtractGenericCore98(t *testing.T) {
	cases := []struct {
		lang, src string
		want      []string
	}{
		{"c", `#define MAX(a, b) \
	((a) > (b) ? (a) : (b))
#define LIMIT 10
/* A point. */
struct point { int x; };
typedef struct point point_t;
static int *make(int n) { return 0; }
int proto(void);
`, []string{
			"macro t1 1-2 MAX | #define MAX(a, b) \\ ((a) > (b) ? (a) : (b))",
			"macro t1 3-3 LIMIT | #define LIMIT 10",
			"type t1 5-5 point | struct point | map[doc_lines:1]",
			"type t1 6-6 point_t | typedef struct point point_t",
			"fn t1 7-7 make | static int *make(int n)",
			"fn t1 8-8 proto | int proto(void) | map[decl:true]",
		}},
		{"rust", `macro_rules! sq { ($x:expr) => { $x * $x }; }
pub struct W { a: i32 }
impl<T> W { pub fn new() -> Self { W { a: 0 } } }
trait Tr { fn need(&self); }
const K: i32 = 1;
mod inner { pub fn free() {} }
#[test]
fn checks() {}
`, []string{
			"macro t1 1-1 sq | macro_rules! sq",
			"type t1 2-2 W | pub struct W | map[fields:a: i32]",
			"method t1 3-3 W::new | pub fn new() -> Self",
			"type t1 4-4 Tr | trait Tr",
			"method t1 4-4 Tr::need | fn need(&self) | map[decl:true]",
			"const t1 5-5 K | const K: i32 = 1",
			"type t1 6-6 inner | mod inner",
			"fn t1 6-6 inner::free | pub fn free()",
			"test t1 8-8 checks | fn checks()",
		}},
		{"java", `class A {
  int f;
  A() {}
  @Test void run(int x) { }
  interface I { void m(); }
}
`, []string{
			"type t1 1-6 A | class A",
			"method t1 3-3 A::A | A()",
			"test t1 4-4 A::run | @Test void run(int x)",
			"type t1 5-5 A::I | interface I",
			"method t1 5-5 A::I::m | void m() | map[decl:true]",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			syms, hasError := extractFixture(t, tc.lang, tc.src)
			if hasError {
				t.Fatal("valid source reported a parse error")
			}
			assertSymbols(t, syms, tc.want...)
		})
	}
}

// TestExtractSignatureElision checks that bodies never reach a signature and
// that long headers are cut on a rune boundary.
func TestExtractSignatureElision(t *testing.T) {
	var params []string
	for i := 0; i < 40; i++ {
		params = append(params, fmt.Sprintf("매개변수%d: int", i))
	}
	src := "def wide(\n    " + strings.Join(params, ",\n    ") + ",\n):\n    secret_body = 1\n"
	syms, hasError := extractFixture(t, "python", src)
	if hasError || len(syms) != 1 {
		t.Fatalf("hasError=%v symbols=%d", hasError, len(syms))
	}
	sig := syms[0].Sig
	if !utf8.ValidString(sig) || !strings.HasSuffix(sig, "…") || len(sig) > maxSigBytes+len("…") {
		t.Fatalf("signature %q is not a rune-safe truncation", sig)
	}
	if strings.Contains(sig, "\n") || strings.Contains(sig, "  ") || strings.Contains(sig, "secret_body") {
		t.Fatalf("signature %q keeps layout or body text", sig)
	}
	if syms[0].Start != 1 || syms[0].End != 43 {
		t.Fatalf("span %d-%d, want 1-43", syms[0].Start, syms[0].End)
	}
}

func TestExtractBoundsAndRecovery(t *testing.T) {
	goLang := fixtureLanguage(t, "go")

	if _, _, _, err := extract("go", nil, []byte("package p")); !errors.Is(err, errExtractNoLang) {
		t.Fatalf("nil language: err=%v", err)
	}
	if _, _, _, err := extract("go", goLang, make([]byte, maxExtractSourceBytes+1)); !errors.Is(err, errExtractTooLarge) {
		t.Fatalf("oversized source: err=%v", err)
	}

	// A zero Language panics inside the library; the boundary turns that
	// into an error.
	syms, _, _, err := extract("go", &gotreesitter.Language{}, []byte("package p\nfunc F() {}\n"))
	if err == nil || syms != nil {
		t.Fatalf("zero language: symbols=%v err=%v", syms, err)
	}

	jsonSyms, jsonErr, _, err := extract("json", fixtureLanguage(t, "json"), []byte(`{"a": 1}`))
	if err != nil || jsonErr || jsonSyms != nil {
		t.Fatalf("data grammar: symbols=%v hasError=%v err=%v", jsonSyms, jsonErr, err)
	}

	// Results own their strings: mutating the input afterwards changes nothing.
	data := []byte("package p\n\n// Doc.\nfunc Owned(x int) error { return nil }\n")
	syms, _, _, err = extract("go", goLang, data)
	if err != nil || len(syms) != 1 {
		t.Fatalf("owned: symbols=%v err=%v", syms, err)
	}
	for i := range data {
		data[i] = 'z'
	}
	if syms[0].Name != "Owned" || syms[0].Sig != "func Owned(x int) error" {
		t.Fatalf("symbol aliases the input buffer: %+v", syms[0])
	}
}

// nestedPythonClasses nests levels classes, C0 outermost.
func nestedPythonClasses(levels int) string {
	var sb strings.Builder
	for i := 0; i < levels; i++ {
		fmt.Fprintf(&sb, "%sclass C%d:\n", strings.Repeat(" ", i), i)
	}
	fmt.Fprintf(&sb, "%spass\n", strings.Repeat(" ", levels))
	return sb.String()
}

// TestExtractDepthBound nests Python classes past the traversal depth bound:
// extraction stops descending, reports the result as truncated rather than as
// a parse error, and keeps the outer definitions.
func TestExtractDepthBound(t *testing.T) {
	levels := maxExtractDepth
	syms, hasError, truncated, err := extract("python", fixtureLanguage(t, "python"), []byte(nestedPythonClasses(levels)))
	if err != nil || hasError || !truncated {
		t.Fatalf("depth-bounded extraction: hasError=%v truncated=%v err=%v", hasError, truncated, err)
	}
	if len(syms) == 0 || len(syms) >= levels || syms[0].QName != "C0" || syms[1].QName != "C0::C1" {
		t.Fatalf("got %d symbols, first %v", len(syms), syms[:min(2, len(syms))])
	}
}

// TestExtractLargeSource parses a source near the size bound under the fixed
// parser memory budget without an early stop.
func TestExtractLargeSource(t *testing.T) {
	if testing.Short() {
		t.Skip("large-source parse in -short mode")
	}
	var sb strings.Builder
	sb.WriteString("package p\n\n")
	n := 0
	for sb.Len() < maxExtractSourceBytes-512 {
		fmt.Fprintf(&sb, "// F%d doc.\nfunc F%d(a, b int) (int, error) {\n\tif a > b {\n\t\treturn a - b, nil\n\t}\n\treturn b + %d, nil\n}\n\n", n, n, n)
		n++
	}
	syms, hasError := extractFixture(t, "go", sb.String())
	if hasError || len(syms) != n {
		t.Fatalf("hasError=%v symbols=%d want %d", hasError, len(syms), n)
	}
	last := syms[n-1]
	if last.QName != fmt.Sprintf("F%d", n-1) || last.Tier != tierConfirmed || last.End-last.Start != 5 {
		t.Fatalf("last symbol %+v", last)
	}
}

// fieldsOf maps each symbol that has a member preview to it.
func fieldsOf(syms []Symbol) map[string]string {
	out := map[string]string{}
	for _, s := range syms {
		if f, ok := s.Meta["fields"].(string); ok {
			out[s.QName] = f
		}
	}
	return out
}

func kindsOf(syms []Symbol) map[string]string {
	out := map[string]string{}
	for _, s := range syms {
		out[s.QName] = s.Kind
	}
	return out
}

func TestExtractFieldsGo(t *testing.T) {
	t.Parallel()
	syms, hasError := extractFixture(t, "go", `package p

type S struct {
	a, b int `+"`json:\"secret\"`"+` // trailing
	// doc
	*Base
	pkg.Embedded
	G[int]
	in []struct{ x int "innertag" }
	any interface {
		Hidden() // hidden
	}
	done  chan struct{}
	f     func(
		a int, /* note */
	) error
}

type trackerViewAnswer struct{ view TrackerView }

type I interface {
	// doc
	io.Reader
	fmt.Stringer // trailing
	error
	G[int]
	M(x int) error
}

type N interface{ ~int | ~string }

type Empty struct{}
`)
	if hasError {
		t.Fatal("parse error")
	}
	want := map[string]string{
		"S":                 "a, b int, *Base, pkg.Embedded, G[int], in []struct{...}, any interface{...}, done chan struct{}, f func( a int, ) error",
		"trackerViewAnswer": "view TrackerView",
		"I":                 "io.Reader, fmt.Stringer, error, G[int], M",
		"N":                 "~int | ~string",
	}
	if got := fieldsOf(syms); !maps.Equal(got, want) {
		t.Fatalf("fields = %q\nwant %q", got, want)
	}
	if got := kindsOf(syms)["I::M"]; got != kindMethod {
		t.Fatalf("I::M kind = %q", got)
	}
}

func TestExtractFieldsJavaScriptFamily(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"typescript", "tsx"} {
		syms, hasError := extractFixture(t, lang, `interface I {
  // doc
  readonly id: string;
  name?: string /* note */;
  m(): void;
  [k: string]: any;
}
abstract class C {
  private a?: number = 1; // trailing
  static #p;
  run = () => 1;
  old = function () {};
  b!: T;
}
const K = class { z: number = 2; go = () => 1 };
`)
		if hasError {
			t.Fatalf("%s: parse error", lang)
		}
		want := map[string]string{"I": "id: string, name?: string", "C": "a?: number, #p, b: T", "K": "z: number"}
		if got := fieldsOf(syms); !maps.Equal(got, want) {
			t.Fatalf("%s fields = %q\nwant %q", lang, got, want)
		}
		kinds := kindsOf(syms)
		for _, name := range []string{"I::m", "C::run", "C::old", "K::go"} {
			if kinds[name] != kindMethod {
				t.Errorf("%s: %s kind = %q", lang, name, kinds[name])
			}
		}
	}
	syms, hasError := extractFixture(t, "javascript", `class C {
  a = "initial"; // trailing
  #b;
  static c = { d: 1 };
  run = () => 1;
}
const K = class { z = 2 };
`)
	if hasError {
		t.Fatal("javascript: parse error")
	}
	want := map[string]string{"C": "a, #b, c", "K": "z"}
	if got := fieldsOf(syms); !maps.Equal(got, want) {
		t.Fatalf("javascript fields = %q\nwant %q", got, want)
	}
	if got := kindsOf(syms)["C::run"]; got != kindMethod {
		t.Fatalf("C::run kind = %q", got)
	}
}

func TestExtractFieldsRust(t *testing.T) {
	t.Parallel()
	syms, hasError := extractFixture(t, "rust", `struct S<T> {
    /// doc
    #[serde(skip)]
    pub a: Vec<T>,
    pub(crate) b: HashMap<u8, /* note */ T>, // trailing
}
`)
	if hasError {
		t.Fatal("parse error")
	}
	want := map[string]string{"S": "a: Vec<T>, b: HashMap<u8, T>"}
	if got := fieldsOf(syms); !maps.Equal(got, want) {
		t.Fatalf("fields = %q\nwant %q", got, want)
	}
	if len(syms) != 1 {
		t.Fatalf("Rust fields became symbols: %v", syms)
	}
}

func TestExtractFieldsPreviewBound(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	src.WriteString("package p\ntype Wide struct {\n")
	for i := range 40 {
		fmt.Fprintf(&src, "\tfield%02d string\n", i)
	}
	src.WriteString("}\ntype Giant struct {\n\tbig map[" + strings.Repeat("é", 300) + "]int\n\tnext int\n}\n")
	syms, _ := extractFixture(t, "go", src.String())
	fields := fieldsOf(syms)

	wide := fields["Wide"]
	head, tail, ok := strings.Cut(wide, ", +")
	if !ok || len(wide) > maxFieldsBytes {
		t.Fatalf("Wide = %d bytes %q", len(wide), wide)
	}
	shown := strings.Split(head, ", ")
	if want := fmt.Sprintf("%d more", 40-len(shown)); tail != want || shown[len(shown)-1] != fmt.Sprintf("field%02d string", len(shown)-1) {
		t.Fatalf("Wide = %q, want entry boundary and +%s", wide, want)
	}

	giant := fields["Giant"]
	if len(giant) > maxFieldsBytes || !utf8.ValidString(giant) || !strings.HasSuffix(giant, "é…, +1 more") {
		t.Fatalf("Giant = %d bytes %q", len(giant), giant)
	}
	if got := formatFieldsPreview([]string{strings.Repeat("x", 500)}); len(got) > maxFieldsBytes || !strings.HasSuffix(got, "x…") {
		t.Fatalf("lone giant = %d bytes %q", len(got), got)
	}
	exact := strings.Repeat("x", maxFieldsBytes)
	if got := formatFieldsPreview([]string{exact}); got != exact {
		t.Fatalf("exact fit was cut: %d bytes", len(got))
	}
}
