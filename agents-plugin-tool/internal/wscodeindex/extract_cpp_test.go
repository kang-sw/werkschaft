package wscodeindex

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// cppBucketFixtures are the five recall buckets of the C/C++ extractor
// (reference-return, macro-decorated, prototypes, guarded headers, and
// templates/namespaces/operators/typedef struct), with the exact symbols each
// yields.
var cppBucketFixtures = []struct {
	name, path, lang, src string
	hasError              bool
	want                  []string
}{
	{"reference-return", "ref.cpp", "cpp", `class Str {
public:
  Str& operator=(const Str& o);
  const Str& self() const;
  Str& append(const char* s);
  int& at(int i);
  const int& at(int i) const;
  Str&& take();
};
Str& Str::operator=(const Str& o) { return *this; }
const Str& Str::self() const { return *this; }
Str& Str::append(const char* s) { return *this; }
int& Str::at(int i) { return buf[i]; }
const int& Str::at(int i) const { return buf[i]; }
Str&& Str::take() { return static_cast<Str&&>(*this); }
std::vector<int>& globalVec();
static Str& instance() { static Str s; return s; }
template <typename T> T& deref(T* p) { return *p; }
inline const std::string& name_of(const Item& it) { return it.name; }
Str* const& ptrRef();
auto& get_cfg() { return cfg; }
`, false, []string{
		"type t1 1-9 Str | class Str",
		"method t1 3-3 Str::operator= | Str& operator=(const Str& o) | map[decl:true]",
		"method t1 4-4 Str::self | const Str& self() const | map[decl:true]",
		"method t1 5-5 Str::append | Str& append(const char* s) | map[decl:true]",
		"method t1 6-6 Str::at | int& at(int i) | map[decl:true]",
		"method t1 7-7 Str::at | const int& at(int i) const | map[decl:true]",
		"method t1 8-8 Str::take | Str&& take() | map[decl:true]",
		"method t1 10-10 Str::operator= | Str& Str::operator=(const Str& o)",
		"method t1 11-11 Str::self | const Str& Str::self() const",
		"method t1 12-12 Str::append | Str& Str::append(const char* s)",
		"method t1 13-13 Str::at | int& Str::at(int i)",
		"method t1 14-14 Str::at | const int& Str::at(int i) const",
		"method t1 15-15 Str::take | Str&& Str::take()",
		"fn t1 16-16 globalVec | std::vector<int>& globalVec() | map[decl:true]",
		"fn t1 17-17 instance | static Str& instance()",
		"fn t1 18-18 deref | template <typename T> T& deref(T* p) | map[template:true]",
		"fn t1 19-19 name_of | inline const std::string& name_of(const Item& it)",
		"fn t1 20-20 ptrRef | Str* const& ptrRef() | map[decl:true]",
		"fn t1 21-21 get_cfg | auto& get_cfg()",
	}},
	{"macro-decorated", "macro.h", "cpp", `class MYLIB_API Widget {
public:
  virtual HRESULT __stdcall Draw(int x);
  MYLIB_API void Resize(int w, int h);
};
MYLIB_API int __cdecl InitLib(void);
__declspec(dllexport) void* __stdcall Alloc(size_t n);
struct IUnknownLike {
  STDMETHOD(QueryInterface)(REFIID riid, void** ppv) PURE;
  STDMETHOD_(ULONG, AddRef)() PURE;
  int broken( = ;
  STDMETHOD(Release)(int x) PURE;
};
`, true, []string{
		"type t1 1-5 Widget | class MYLIB_API Widget | map[macro_masked:true]",
		"method t1 3-3 Widget::Draw | virtual HRESULT __stdcall Draw(int x) | map[decl:true macro_masked:true]",
		"method t1 4-4 Widget::Resize | MYLIB_API void Resize(int w, int h) | map[decl:true macro_masked:true]",
		"fn t1 6-6 InitLib | MYLIB_API int __cdecl InitLib(void) | map[decl:true macro_masked:true]",
		"fn t1 7-7 Alloc | __declspec(dllexport) void* __stdcall Alloc(size_t n) | map[decl:true macro_masked:true]",
		"type t1 8-13 IUnknownLike | struct IUnknownLike",
		"method t2 9-9 IUnknownLike::QueryInterface | STDMETHOD(QueryInterface)(REFIID riid, void** ppv) PURE | map[decl:true]",
		"method t2 10-10 IUnknownLike::AddRef | STDMETHOD_(ULONG, AddRef)() PURE | map[decl:true]",
		"method t2 12-12 IUnknownLike::Release | STDMETHOD(Release)(int x) PURE | map[decl:true]",
	}},
	{"prototypes", "proto.h", "cpp", `struct Ops {
  int count;
  int (*cb)(int);
  void run(int a);
  static int make();
};
int proto(int a, char* b);
extern int global_counter;
void (*handler)(int);
typedef void (*sig_t)(int);
`, false, []string{
		"type t1 1-6 Ops | struct Ops",
		"method t1 4-4 Ops::run | void run(int a) | map[decl:true]",
		"method t1 5-5 Ops::make | static int make() | map[decl:true]",
		"fn t1 7-7 proto | int proto(int a, char* b) | map[decl:true]",
		"type t1 10-10 sig_t | typedef void (*sig_t)(int)",
	}},
	{"guarded", "guarded.h", "cpp", `#ifndef H2_H
#define H2_H
#if defined(X)
class A {
#else
class A : public B {
#endif
  void f();
};
int h();
#endif
`, true, []string{
		"macro t1 2-2 H2_H | #define H2_H | map[guarded:true]",
		"type t2 4-11 A | class A",
		"type t1 6-9 A | class A : public B | map[guarded:true]",
		"method t1 8-8 A::f | void f() | map[decl:true guarded:true]",
		"fn t1 10-10 h | int h() | map[decl:true guarded:true]",
	}},
	{"templates", "misc.cpp", "cpp", `namespace outer {
namespace inner {
template <typename T>
class Box {
public:
  Box();
  ~Box();
  bool operator==(const Box& o) const;
  explicit operator bool() const;
};
}
}
template <typename T> outer::inner::Box<T>::~Box() {}
typedef struct _Node { int v; } Node, *PNode;
union Raw { int i; float f; };
`, false, []string{
		"type t1 1-12 outer | namespace outer",
		"type t1 2-11 outer::inner | namespace inner",
		"type t1 3-10 outer::inner::Box | template <typename T> class Box | map[template:true]",
		"method t1 6-6 outer::inner::Box::Box | Box() | map[decl:true]",
		"method t1 7-7 outer::inner::Box::~Box | ~Box() | map[decl:true]",
		"method t1 8-8 outer::inner::Box::operator== | bool operator==(const Box& o) const | map[decl:true]",
		"method t1 9-9 outer::inner::Box::operator bool | explicit operator bool() const | map[decl:true]",
		"method t1 13-13 outer::inner::Box::~Box | template <typename T> outer::inner::Box<T>::~Box() | map[template:true]",
		"type t1 14-14 _Node | struct _Node",
		"type t1 14-14 Node | typedef struct _Node {…} Node, *PNode",
		"type t1 14-14 PNode | typedef struct _Node {…} *PNode",
		"type t1 15-15 Raw | union Raw",
	}},
}

func TestExtractCppBuckets(t *testing.T) {
	for _, tc := range cppBucketFixtures {
		t.Run(tc.name, func(t *testing.T) {
			syms, hasError := extractFixture(t, tc.lang, tc.src)
			if hasError != tc.hasError {
				t.Fatalf("hasError = %v, want %v", hasError, tc.hasError)
			}
			assertSymbols(t, syms, tc.want...)
		})
	}
}

// cppHeuristicFixtures pin each C/C++ heuristic with a positive and a
// negative case, as exact symbol lists.
var cppHeuristicFixtures = []struct {
	name, lang, src string
	want            []string
}{
	// A guard-shaped "#if 0" ERROR does not confirm a definition whose own
	// header holds the error.
	{"guard keeps own errors", "cpp", `#if 0
#if defined(X)
class A {
#else
class A : public B {
#endif
  void f();
};
int bad(int a b) { return a; }
int h();
#endif
`, []string{
		"type t2 3-11 A | class A",
		"type t1 5-8 A | class A : public B | map[guarded:true]",
		"method t1 7-7 A::f | void f() | map[decl:true guarded:true]",
		"fn t2 9-9 bad | int bad(int a b) | map[guarded:true]",
		"fn t1 10-10 h | int h() | map[decl:true guarded:true]",
	}},
	// The guard span ignores a leading license block and a trailing
	// "#endif // GUARD" comment.
	{"guard with license and trailing comment", "cpp", `/*
 * Copyright (c) Example.
 * Licensed under MIT.
 */
#ifndef LIC_H
#define LIC_H
#if defined(X)
class A {
#else
class A : public B {
#endif
  void f();
};
int h();
#endif // LIC_H
`, []string{
		"macro t1 6-6 LIC_H | #define LIC_H | map[guarded:true]",
		"type t2 8-15 A | class A",
		"type t1 10-13 A | class A : public B | map[guarded:true]",
		"method t1 12-12 A::f | void f() | map[decl:true guarded:true]",
		"fn t1 14-14 h | int h() | map[decl:true guarded:true]",
	}},
	// A leading #ifdef block that wraps only part of a broken file is no
	// guard.
	{"partial ifdef is no guard", "cpp", `#ifdef X
int a();
#endif
void broken( = ;
int ok(int a) { return a; }
int ok2(int a) { return a; }
int ok3(int a) { return a; }
`, []string{
		"fn t1 2-2 a | int a() | map[decl:true]",
		"fn t1 5-5 ok | int ok(int a)",
		"fn t1 6-6 ok2 | int ok2(int a)",
		"fn t1 7-7 ok3 | int ok3(int a)",
	}},
	// A definition split across preprocessor branches is a gap candidate;
	// declarations, macro statements and message maps in and after the gap
	// yield nothing, and confirmed definitions after it survive.
	{"gap split function", "cpp", `#ifdef X
void split(int a) {
#else
void split(int a, int b) {
#endif
  Foo bar(1, 2);
  DECLARE_HANDLE(x);
  helper(a);
}
BEGIN_MESSAGE_MAP(CApp, CWinApp)
  ON_COMMAND(ID_HELP, OnHelp)
END_MESSAGE_MAP()
int tail(void) { return 0; }
`, []string{
		"fn t2 2-13 split | void split(int a)",
		"fn t1 4-9 split | void split(int a, int b) | map[guarded:true]",
		"fn t1 13-13 tail | int tail(void) | map[guarded:true]",
	}},
	// The gap scanner reads a STDMETHOD-wrapped name (no type, no decl).
	{"gap STDMETHOD", "cpp", `#ifdef X
STDMETHOD(A)(int x) {
#else
STDMETHOD(A)(int x, int y) {
#endif
  return S_OK;
}
int tail(void) { return 0; }
`, []string{
		"fn t2 2-8 A | STDMETHOD(A)(int x)",
		"fn t1 4-7 A | STDMETHOD(A)(int x, int y) | map[guarded:true]",
		"fn t1 8-8 tail | int tail(void) | map[guarded:true]",
	}},
	// On a clean tree STDMETHOD and STDMETHOD_ prototypes are confirmed
	// methods named by the macro's last argument; PURE (an unknown macro)
	// leaves its declaration a candidate.
	{"clean STDMETHOD", "cpp", `struct IFoo {
  STDMETHOD(Foo)(int x);
  STDMETHOD_(ULONG, Bar)();
  STDMETHOD(Baz)(void) PURE;
};
`, []string{
		"type t1 1-5 IFoo | struct IFoo",
		"method t1 2-2 IFoo::Foo | STDMETHOD(Foo)(int x) | map[decl:true]",
		"method t1 3-3 IFoo::Bar | STDMETHOD_(ULONG, Bar)() | map[decl:true]",
		"method t2 4-4 IFoo::Baz | STDMETHOD(Baz)(void) PURE | map[decl:true]",
	}},
	// A masked retry that does not reduce the ERROR count is rejected: no
	// macro_masked tag, no masked signature prefix.
	{"masked retry rejected", "cpp", `void f(int WINAPI);
int broken( = ;
`, []string{
		"fn t1 1-1 f | void f(int WINAPI) | map[decl:true]",
	}},
	// Pure-C idioms in a .h now parsed as C++ ((62)=a): C++ keywords as
	// identifiers and restrict keep Tier 1; a K&R definition is lost (it is
	// still a Tier 3 text hit), an accepted cost since K&R definitions live in
	// .c files, which stay C.
	{"pure C header as cpp", "cpp", `struct list_head { struct list_head *next, *prev; };
static inline void list_add(struct list_head *new, struct list_head *head) { }
int copy(char *restrict dst, const char *restrict src);
static const struct point origin = { .x = 0, .y = 0 };
int old_style(a, b) int a; int b; { return a + b; }
int after(void);
`, []string{
		"type t1 1-1 list_head | struct list_head",
		"fn t1 2-2 list_add | static inline void list_add(struct list_head *new, struct list_head *head)",
		"fn t1 3-3 copy | int copy(char *restrict dst, const char *restrict src) | map[decl:true]",
		"fn t1 6-6 after | int after(void) | map[decl:true]",
	}},
}

func TestExtractCppHeuristics(t *testing.T) {
	for _, tc := range cppHeuristicFixtures {
		t.Run(tc.name, func(t *testing.T) {
			syms, hasError := extractFixture(t, tc.lang, tc.src)
			if !hasError {
				t.Fatal("fixture parsed cleanly")
			}
			assertSymbols(t, syms, tc.want...)
		})
	}
}

// TestExtractCppLenientContainer pins that a class whose body holds an
// error stays confirmed when its own header parsed, and its clean members
// stay confirmed.
func TestExtractCppLenientContainer(t *testing.T) {
	syms, hasError := extractFixture(t, "cpp", `class Holder : public Base {
public:
  void good();
  int broken( = ;
  void after();
};
`)
	if !hasError {
		t.Fatal("fixture parsed cleanly")
	}
	assertSymbols(t, syms,
		"type t1 1-6 Holder | class Holder : public Base",
		"method t1 3-3 Holder::good | void good() | map[decl:true]",
		"method t1 5-5 Holder::after | void after() | map[decl:true]",
	)
}

// TestExtractCMaskedRetry pins the masked retry for C: an export macro the
// grammar cannot read leaves a confirmed function tagged macro_masked, with
// the macro kept in the signature.
func TestExtractCMaskedRetry(t *testing.T) {
	syms, _ := extractFixture(t, "c", `MYLIB_API int __cdecl c_init(void) { return 0; }
int plain(int a);
`)
	assertSymbols(t, syms,
		"fn t1 1-1 c_init | MYLIB_API int __cdecl c_init(void) | map[macro_masked:true]",
		"fn t1 2-2 plain | int plain(int a) | map[decl:true]",
	)
}

func symbolLines(syms []Symbol) string {
	lines := make([]string, len(syms))
	for i, s := range syms {
		lines[i] = symbolLine(s)
	}
	return strings.Join(lines, "\n")
}

func TestCppMaskIsLengthPreserving(t *testing.T) {
	src := []byte(`#define MYLIB_API __declspec(dllexport)
MYLIB_API int __cdecl f(void); // __stdcall
__declspec(align(16)) struct V { int x; };
const char* s = "WINAPI";
STDMETHOD(X)() PURE;
int my_api_call(int API);
`)
	masked, ranges := cppMask(src)
	if len(masked) != len(src) {
		t.Fatalf("masked length %d, want %d", len(masked), len(src))
	}
	for i := range src {
		if (src[i] == '\n') != (masked[i] == '\n') {
			t.Fatalf("newline moved at byte %d", i)
		}
	}
	want := `#define MYLIB_API __declspec(dllexport)
          int         f(void); // __stdcall
                      struct V { int x; };
const char* s = "WINAPI";
STDMETHOD(X)() PURE;
int my_api_call(int API);
`
	if string(masked) != want {
		t.Fatalf("masked:\n%s\nwant:\n%s", masked, want)
	}
	for _, r := range ranges {
		if got := string(bytes.TrimSpace(masked[r.start:r.end])); got != "" {
			t.Fatalf("range %d-%d keeps %q", r.start, r.end, got)
		}
	}
	if _, ranges := cppMask([]byte("int f(void);\n")); len(ranges) != 0 {
		t.Fatalf("clean source masked %v", ranges)
	}
}

func TestExtractParseBudgetPerLanguage(t *testing.T) {
	for _, lang := range []string{"c", "cpp"} {
		mem, timeout := extractParseBudget(lang, false)
		if mem != extractParseMemoryBytes || timeout != cppParseTimeoutMicros {
			t.Errorf("%s budget = %d/%d", lang, mem, timeout)
		}
		mem, timeout = extractParseBudget(lang, true)
		if mem != cppMaskedParseMemoryBytes || timeout != cppMaskedParseTimeoutMicros {
			t.Errorf("%s masked budget = %d/%d", lang, mem, timeout)
		}
	}
	if mem, timeout := extractParseBudget("go", false); mem != extractParseMemoryBytes || timeout != extractParseTimeoutMicros {
		t.Errorf("go budget = %d/%d", mem, timeout)
	}
	// Both C/C++ parses together stay within one shared backstop.
	if cppParseTimeoutMicros+cppMaskedParseTimeoutMicros > extractParseTimeoutMicros ||
		cppMaskedParseMemoryBytes >= extractParseMemoryBytes {
		t.Fatal("C/C++ budgets exceed the shared parse budget")
	}
}

// TestStoreParserVersionCppRevision pins the per-language revision suffix:
// C and C++ rows written before it are stale, refuse a current mapping and
// are swept once re-extracted, while other languages' rows stay current.
func TestStoreParserVersionCppRevision(t *testing.T) {
	for lang, want := range map[string]string{
		"c": parserVersionPrefix + "c+r2", "cpp": parserVersionPrefix + "cpp+r2", "go": parserVersionPrefix + "go",
	} {
		if got := parserVersion(lang); got != want {
			t.Errorf("parserVersion(%q) = %q, want %q", lang, got, want)
		}
	}
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	for _, row := range []struct{ path, oid, version string }{
		{"a.cpp", "ocpp", parserVersionPrefix + "cpp"},
		{"a.go", "ogo", parserVersionPrefix + "go"},
	} {
		seedRawBlob(t, db, row.oid, row.version, sym(kindFn, "Old", "Old", "", 1, 1, tierConfirmed))
		if _, err := db.Exec(`INSERT INTO worktree_files VALUES (?, ?, ?, ?, 0)`, wt, row.path, row.oid, row.version); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.QueryRow(blobExistsSQL, "ocpp", parserVersion("cpp")).Scan(new(int)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("pre-revision C++ blob counts as current: %v", err)
	}
	if err := db.QueryRow(blobExistsSQL, "ogo", parserVersion("go")).Scan(new(int)); err != nil {
		t.Fatalf("go blob lost its current version: %v", err)
	}
	res, err := db.Exec(mapFileSQL, wt, "a.cpp", "ocpp", parserVersion("cpp"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 0 {
		t.Fatal("mapped the current C++ version onto a pre-revision blob")
	}
	seedBlob(t, db, "ocpp", "cpp", sym(kindFn, "New", "New", "", 1, 1, tierConfirmed))
	mapPath(t, db, wt, "a.cpp", "ocpp", "cpp", false)
	sweepAll(t, db, []string{"/w/a"}, gcLimits{rows: gcBatchRows, blobs: gcBatchBlobs}, 50)
	if blobExists(t, db, "ocpp", parserVersionPrefix+"cpp") || !blobExists(t, db, "ocpp", parserVersion("cpp")) {
		t.Fatal("sweep kept the pre-revision C++ blob or dropped the re-extracted one")
	}
	if !blobExists(t, db, "ogo", parserVersion("go")) {
		t.Fatal("sweep dropped the still-current go blob")
	}
}

// TestExtractCppFixtureRecall pins the epic's fixture-level recall: across
// the bucket fixtures, at least 90% of targets are in the top five of a
// literal kind=def query over Tier 1 and 2, and every miss is still a Tier 3
// text hit on its line. Extraction itself is pinned exactly by
// TestExtractCppBuckets; this test covers the store and query path
// (ranking among same-name and substring matches).
func TestExtractCppFixtureRecall(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/recall")
	type target struct {
		path, name string
		line       int
	}
	var targets []target
	srcs := map[string][]string{}
	for i, tc := range cppBucketFixtures {
		syms, _ := extractFixture(t, tc.lang, tc.src)
		oid := fmt.Sprintf("o%d", i)
		seedBlob(t, db, oid, tc.lang, syms...)
		mapPath(t, db, wt, tc.path, oid, tc.lang, false)
		srcs[tc.path] = strings.Split(tc.src, "\n")
		for _, want := range cppRecallTargets[tc.name] {
			targets = append(targets, target{tc.path, want.name, want.line})
		}
	}
	hits := 0
	for _, tg := range targets {
		res := mustSearch(t, db, "/w/recall", Query{Pattern: tg.name, Literal: true, Kinds: []string{queryKindDef}, Limit: 5})
		found := false
		for _, r := range res.Rows {
			if r.Path == tg.path && r.Start == tg.line && r.Name == tg.name {
				found = true
			}
		}
		if found {
			hits++
			continue
		}
		if !strings.Contains(srcs[tg.path][tg.line-1], tg.name) {
			t.Errorf("%s:%d %s missed by Tier 1+2 and Tier 3", tg.path, tg.line, tg.name)
		}
	}
	t.Logf("top-5 recall %d/%d", hits, len(targets))
	if hits*10 < len(targets)*9 {
		t.Fatalf("top-5 recall %d/%d below 90%%", hits, len(targets))
	}
}

// cppRecallTargets name each bucket's definitions a reader would search for,
// by leaf name and start line.
var cppRecallTargets = map[string][]struct {
	name string
	line int
}{
	"reference-return": {
		{"operator=", 3}, {"self", 4}, {"append", 5}, {"at", 6}, {"at", 7}, {"take", 8},
		{"operator=", 10}, {"self", 11}, {"append", 12}, {"at", 13}, {"at", 14}, {"take", 15},
		{"globalVec", 16}, {"instance", 17}, {"deref", 18}, {"name_of", 19}, {"ptrRef", 20}, {"get_cfg", 21},
	},
	"macro-decorated": {
		{"Widget", 1}, {"Draw", 3}, {"Resize", 4}, {"InitLib", 6}, {"Alloc", 7},
		{"IUnknownLike", 8}, {"QueryInterface", 9}, {"AddRef", 10}, {"Release", 12},
	},
	"prototypes": {{"Ops", 1}, {"run", 4}, {"make", 5}, {"proto", 7}, {"sig_t", 10}},
	"guarded":    {{"A", 6}, {"f", 8}, {"h", 10}},
	"templates": {
		{"Box", 3}, {"~Box", 7}, {"operator==", 8}, {"operator bool", 9},
		{"~Box", 13}, {"Node", 14}, {"PNode", 14}, {"Raw", 15},
	},
}
