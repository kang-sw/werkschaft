package wsdo

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/dop251/goja"
	"github.com/dop251/goja/ast"
)

func TestValidateES6(t *testing.T) {
	code := `const {a, b: renamed = 2} = {a: 1};
let [head, ...tail] = [1, 2, 3];
const helper = (x) => x?.value ?? 0;
const values = [1,2,3].map(x => x * 2).filter(x => x > 2);
const found = values.find(x => x === 4);
const text = ` + "`a=${a}`" + `;
const map = new Map(), set = new Set();
try { await ws.git.status({}); } catch (e) { ws.note.read({key: text}); }
finally { ws.worktree.release({}); }
ws.compact();
return await ws.ext.chat.search({query: "q"});`
	v, ds, err := Validate(code, nil, Limits{})
	if err != nil {
		t.Fatalf("valid ES6 refused: %v / %+v", err, ds)
	}
	if v.Program == nil || v.Source != scriptHeader+code+scriptFooter {
		t.Fatalf("missing exact source/AST: %+v", v)
	}
	want := []string{"git.status", "note.read", "worktree.release", "compact", "ext.chat.search"}
	var got []string
	for _, c := range v.Calls {
		got = append(got, c.Path)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	if strings.Count(scriptHeader, "\n") != 1 || !strings.Contains(scriptHeader, `"use strict"`) {
		t.Fatal("wrapper needs strict directive on its single header line")
	}
	if _, err := goja.CompileAST(v.Program, false); err != nil {
		t.Fatalf("wrapped program cannot compile: %v", err)
	}
}

func TestValidateBlacklist(t *testing.T) {
	cases := []string{
		`eval("1")`, `(0, eval)("1")`, `const f = eval`,
		`Function("return 1")()`, `new Function("return 1")`,
		`AsyncFunction("return 1")`, `GeneratorFunction("return 1")`, `AsyncGeneratorFunction("return 1")`,
		`with ({}) {}`, `debugger;`, `import "x"`, `export const x = 1`, `import("x")`,
		`new Proxy({}, {})`, `Reflect.get({}, "x")`,
		`const p = __proto__`, `({__proto__: {}})`, `({["__proto__"]: {}})`,
		`({}).constructor`, `(async()=>{}).constructor`, `({})["constructor"]`, `({})["__proto__"]`, `({})["prototype"]`,
		`({})["constr\u0075ctor"]`,
		`Object.setPrototypeOf({}, {})`, `const change = Object.setPrototypeOf`, `Object["setPrototypeOf"]({}, {})`,
		`Object?.setPrototypeOf({}, {})`, `Object.setPrototypeOf?.({}, {})`,
		`Object.defineProperty(Array.prototype, "x", {value: 1})`,
		`Object.defineProperties(Object.prototype, {x:{value:1}})`,
		`Object["defineProperty"](Promise.prototype, "x", {})`,
		`Object.defineProperty(Uint8Array.prototype, "x", {})`,
		`Object?.defineProperty(Array?.prototype, "x", {})`,
		`Object.defineProperty(custom.prototype, "x", {})`,
		`Object.defineProperties(Array, {})`, `Object.defineProperty(Object, "x", {})`,
		`Object.defineProperty(Math, "x", {})`, `Object.defineProperties(JSON, {})`,
		`Object.defineProperty(ws, "x", {})`, `Object.defineProperties(ws.git, {})`,
		"({})[`constructor`]", "({})[`__proto__`]", "({})[`prototype`]",
		`const {constructor: c} = value`, `const {prototype} = value`, `const {__proto__: p} = value`,
		`function f({constructor: c}) {}`, `function f({["prototype"]: p}) {}`,
		"const {[`constructor`]: c} = value", `({constructor: c} = value)`,
		`globalThis`, `window`, `self`, `global`, `process`, `require`, `module`, `exports`,
		`function f(){ return process }`, `const f=()=>globalThis`, `const {process} = {}`,
		`class A { method(){ return eval("1"); } }`, `class A { field = process; }`,
		`class A { static { debugger; } }`, `({get x(){ return globalThis; }})`,
		`return ` + "`${process}`",
	}
	for _, code := range cases {
		t.Run(code, func(t *testing.T) {
			_, ds, err := Validate("ws.first();\n"+code, nil, Limits{})
			if err == nil || len(ds) == 0 {
				t.Fatalf("blacklist accepted %q", code)
			}
			if ds[0].Line != 2 {
				t.Fatalf("wrong user line %+v", ds)
			}
		})
	}
}

func TestValidateAllowedPropertyNamesAndPrototypeReads(t *testing.T) {
	for _, code := range []string{
		`const x = {process: 1, Function: 2, ws: 3}; return x.process`,
		`return "eval globalThis __proto__ constructor"`,
		`// eval globalThis\n` + "\nreturn 1",
		`Object.defineProperty({}, "x", {value: 1})`,
		`Array.prototype.foo = 1`, `Object.prototype.x = 1`,
		`const prototype = "x"; return ({})[prototype]`,
		`const constructor = "x"; return ({})[constructor]`,
		`return ({})["con" + "structor"]`,
		`const x = {ws: 1}; const {ws: local} = x; return local`,
		`ws: for (;;) { break ws; }`,
	} {
		t.Run(code, func(t *testing.T) {
			if _, ds, err := Validate(code, nil, Limits{}); err != nil {
				t.Fatalf("safe syntax refused: %v %+v", err, ds)
			}
		})
	}
}

func TestValidateWSAddressingAndShadowing(t *testing.T) {
	for _, code := range []string{
		`ws`, `ws()`, `return ws.git`, `const f=ws.git.status`,
		`const g=ws.ext.chat; g.search()`, `Object.keys(ws)`, `foo(ws.git)`,
		`ws[k]()`, `ws.git[k]()`, `ws.ext[k].search()`, `ws.ext.chat[k]()`, `ws.git["status"]()`,
		`ws?.git.status()`, `ws.git?.status()`, `ws.git.status?.()`, `new ws.git.status()`,
		`ws.git.status.call(null,{})`, `ws.git.status.bind(null)`, `ws.git.status = () => 1`,
		`delete ws.git.status`, `ws.git.status++`, `const ws={}`, `let ws`, `var ws`,
		`function ws(){}`, `function f(ws){}`, `const f=function ws(){}`,
		`const f=(ws)=>ws.git.status()`, `function f(...ws){}`, `async function f(ws){}`,
		`try {} catch(ws){}`, `try {} catch({x:ws}){}`, `const [ws] = []`,
		`const {ws} = {}`, `const {x:ws} = {}`, `const {...ws} = {}`, `const {x={ws}} = {}`,
		`for (const ws of []) {}`, `for (let ws in {}) {}`, `for (ws of []) {}`,
		`class ws {}`, `const A = class ws {}`, `ws.git.status` + "`tagged`",
		`ws.do({code:"return 1"})`, `ws.call({name:"x"})`,
	} {
		t.Run(code, func(t *testing.T) {
			if _, ds, err := Validate(code, nil, Limits{}); err == nil || len(ds) == 0 {
				t.Fatal("unsafe ws use accepted")
			}
		})
	}
}

func TestValidateWrapperBreakout(t *testing.T) {
	for _, code := range []string{
		"})()\nprocess.exit(); (async function x(){",
		"})(), (async function x(){",
		"})(); (async function __ws_do__(){",
		"})(); //\n(async function __ws_do__(){",
		"})(); (async function __ws_do__(){\"use strict\";",
	} {
		t.Run(code, func(t *testing.T) {
			if _, _, err := Validate(code, nil, Limits{}); err == nil {
				t.Fatal("wrapper breakout accepted")
			}
		})
	}
}

func TestValidateRawByteCap(t *testing.T) {
	for _, code := range []string{"return 1", "//한글"} {
		if _, _, err := Validate(code, nil, Limits{MaxScriptBytes: len(code)}); err != nil {
			t.Fatalf("exact cap: %v", err)
		}
		if _, ds, err := Validate(code, nil, Limits{MaxScriptBytes: len(code) - 1}); err == nil || len(ds) != 1 || ds[0].Line != 1 {
			t.Fatalf("cap not enforced: %v %+v", err, ds)
		}
	}
	if _, _, err := Validate(strings.Repeat(" ", DefaultLimits().MaxScriptBytes+1), nil, Limits{}); err == nil {
		t.Fatal("default cap not enforced")
	}
}

func TestValidateCallOrderAndDiagnostics(t *testing.T) {
	var calls []ToolCallSite
	v, ds, err := Validate("ws.first();\nfunction helper(){ws.second(ws.third());}\nws.fourth();", func(s ToolCallSite) []Diagnostic {
		calls = append(calls, s)
		return []Diagnostic{{Message: "refused " + s.Path}, {Message: "schema " + s.Path}}
	}, Limits{})
	if err == nil || len(ds) != 8 || len(v.Calls) != 4 {
		t.Fatalf("expected every refusal: %v %+v", err, ds)
	}
	var paths []string
	var lines []int
	for _, s := range calls {
		paths = append(paths, s.Path)
		lines = append(lines, s.Line)
	}
	if !reflect.DeepEqual(paths, []string{"first", "second", "third", "fourth"}) || !reflect.DeepEqual(lines, []int{1, 2, 2, 3}) {
		t.Fatalf("calls not in source order: %+v", calls)
	}
	if !strings.Contains(err.Error(), "L3: refused fourth") {
		t.Fatalf("unmapped diagnostic: %v", err)
	}
}

func TestValidateArgShape(t *testing.T) {
	tests := []struct {
		args             string
		shape            ArgShape
		count            int
		spread, computed bool
		keys             []string
		literal          string
		invalid          bool
	}{
		{"", ArgNone, 0, false, false, nil, "null", false},
		{"undefined", ArgNone, 1, false, false, nil, "null", false},
		{"{}", ArgObjectLiteral, 1, false, false, nil, "null", false},
		{`{key:"x", n:-2, yes:true, no:false, empty:null, nested:{a:[1,"x",null]}, dynamic:x}`, ArgObjectLiteral, 1, false, false, []string{"key", "n", "yes", "no", "empty", "nested", "dynamic"}, `{"empty":null,"key":"x","n":-2,"nested":{"a":[1,"x",null]},"no":false,"yes":true}`, false},
		{`{"a": 1, 2:"two", b, c:helper()}`, ArgDynamic, 1, false, false, []string{"a", "2", "b", "c"}, `{"2":"two","a":1}`, false},
		{`{1e6:"million", n:9007199254740993, h:-0xff}`, ArgObjectLiteral, 1, false, false, []string{"1000000", "n", "h"}, `{"1000000":"million","h":-255,"n":9007199254740992}`, false},
		{`{n:9007199254740993,h:-0xff}`, ArgObjectLiteral, 1, false, false, []string{"n", "h"}, `{"h":-255,"n":9007199254740992}`, false},
		{`{key:1,key:x}`, ArgObjectLiteral, 1, false, false, []string{"key"}, `null`, false},
		{`{key:x,key:2}`, ArgObjectLiteral, 1, false, false, []string{"key"}, `{"key":2}`, false},
		{`{key:{n:x}, array:[1,x], holes:[,1], big:1n, regex:/x/, inf:1e999}`, ArgObjectLiteral, 1, false, false, []string{"key", "array", "holes", "big", "regex", "inf"}, `null`, false},
		{`{get a(){return 1}, method(){}}`, ArgDynamic, 1, false, false, nil, `null`, false},
		{`{tool:42,...x}`, ArgDynamic, 1, true, false, []string{"tool"}, `null`, false},
		{`{...x,tool:42}`, ArgDynamic, 1, true, false, []string{"tool"}, `{"tool":42}`, false},
		{`{tool:42,[k]:v}`, ArgDynamic, 1, false, true, []string{"tool"}, `null`, false},
		{`{[k]:v,tool:42}`, ArgDynamic, 1, false, true, []string{"tool"}, `{"tool":42}`, false},
		{`{key:1,...extra}`, ArgDynamic, 1, true, false, []string{"key"}, `null`, false},
		{`{...extra,key:1}`, ArgDynamic, 1, true, false, []string{"key"}, `{"key":1}`, false},
		{`{[key]:1,other:2}`, ArgDynamic, 1, false, true, []string{"other"}, `{"other":2}`, false},
		{`{["known"]:1}`, ArgObjectLiteral, 1, false, true, []string{"known"}, `{"known":1}`, false},
		{`...args`, ArgDynamic, 1, true, false, nil, `null`, false},
		{`args`, ArgDynamic, 1, false, false, nil, `null`, false},
		{`helper()`, ArgDynamic, 1, false, false, nil, `null`, false},
		{"tag`value`", ArgDynamic, 1, false, false, nil, `null`, false},
		{`null`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`1`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`-1`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`1n`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`-1n`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`1e999`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`"x"`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`true`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`[]`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`[x]`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`/x/`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{"`text`", ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`()=>({})`, ArgInvalidLiteral, 1, false, false, nil, `null`, true},
		{`{}, {}`, ArgInvalidLiteral, 2, false, false, nil, `null`, true},
		{`...args, {}`, ArgInvalidLiteral, 2, true, false, nil, `null`, true},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			v, ds, err := Validate("ws.test("+tt.args+")", nil, Limits{})
			if (err != nil) != tt.invalid {
				t.Fatalf("error=%v want invalid=%v diagnostics=%+v", err, tt.invalid, ds)
			}
			if len(v.Calls) != 1 {
				t.Fatalf("calls=%+v", v.Calls)
			}
			s := v.Calls[0]
			b, e := json.Marshal(s.LiteralProps)
			if e != nil {
				t.Fatal(e)
			}
			if s.ArgShape != tt.shape || s.ArgCount != tt.count || s.HasSpread != tt.spread || s.HasComputed != tt.computed || !reflect.DeepEqual(s.StaticKeys, tt.keys) || string(b) != tt.literal {
				t.Fatalf("site=%+v literals=%s; want %+v", s, b, tt)
			}
		})
	}
}

func TestValidateSyntaxLinesAndTypeScriptHint(t *testing.T) {
	for _, code := range []string{
		`const x: string = "x"`, `let x: number = 1`, `let x: boolean = true`,
		`const x: any = 1`, `let x: unknown`, `const x: Record<string, number> = {}`,
		`const x: Array<string> = []`, `const x = value as string`, `interface Foo { x: string }`, `type Foo = string`,
		`function f(x: string) {}`, `const f = (x: number) => x`,
	} {
		t.Run(code, func(t *testing.T) {
			_, ds, err := Validate("\n"+code, nil, Limits{})
			if err == nil || len(ds) == 0 || ds[0].Line != 2 || !strings.Contains(err.Error(), typescriptHint) {
				t.Fatalf("missing mapped TS hint: %v %+v", err, ds)
			}
		})
	}
	for _, code := range []string{
		`const = ;`, `const x = {a: string}; const = ;`, `const x = {a: 1, b: number}; const = ;`,
		`const x = ": string as any interface Foo type Bar ="; const = ;`,
		`/* interface Foo { x: string } */ const = ;`, "// type Foo = string\nconst = ;",
		`const as = 1; as += ;`, `const interfaceName=1; const = ;`,
		`const x = / as string interface Foo /; const = ;`,
	} {
		t.Run(code, func(t *testing.T) {
			_, _, err := Validate(code, nil, Limits{})
			if err == nil || strings.Contains(err.Error(), typescriptHint) {
				t.Fatalf("false TS hint or no syntax failure: %v", err)
			}
		})
	}
	_, ds, err := Validate("const x = 1;\n\nconst = ;", nil, Limits{})
	if err == nil || len(ds) == 0 || ds[0].Line != 3 {
		t.Fatalf("wrong syntax mapping: %v %+v", err, ds)
	}
}

func TestValidateIllegalTokenHint(t *testing.T) {
	_, ds, err := Validate("ws.echo(\"line one\nline two\");", nil, Limits{})
	if err == nil || len(ds) == 0 || !strings.Contains(err.Error(), "Unexpected token ILLEGAL") {
		t.Fatalf("expected ILLEGAL syntax error: %v %+v", err, ds)
	}
	for _, want := range []string{"blobs", `ws.blob("KEY")`, "template literal", "String.raw"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q in diagnostic: %v", want, err)
		}
	}

	_, ds, err = Validate("const = ;", nil, Limits{})
	if err == nil || len(ds) == 0 || strings.Contains(err.Error(), "blobs") || strings.Contains(err.Error(), "String.raw") {
		t.Fatalf("ordinary syntax error got ILLEGAL hint: %v %+v", err, ds)
	}
}

func TestValidateSyntaxErrorCapAndTemplateBacktickHint(t *testing.T) {
	// Unescaped markdown fences inside a template literal trigger many cascaded Goja parser errors.
	cascaded := "const md = `\n# Heading\n```go\npackage main\nfunc a() { 1 2 3 }\nfunc b() { 4 5 6 }\nfunc c() { 7 8 9 }\nfunc d() { 10 11 12 }\nfunc e() { 13 14 15 }\n```\n`;"
	_, ds, err := Validate(cascaded, nil, Limits{})
	if err == nil {
		t.Fatal("expected syntax error for unescaped backticks in template literal")
	}
	if len(ds) != maxSyntaxDiagnostics+1 {
		t.Fatalf("len(ds)=%d, want %d: %+v", len(ds), maxSyntaxDiagnostics+1, ds)
	}
	last := ds[len(ds)-1]
	if last.Line < 1 || !strings.Contains(last.Message, "more syntax error(s) omitted") {
		t.Fatalf("missing omission summary diagnostic: %+v", last)
	}
	msg := err.Error()
	if !strings.Contains(msg, "blobs") || strings.Count(msg, `ws.blob("KEY")`) != 1 {
		t.Fatalf("expected ws.blob hint once in diagnostics, got:\n%s", msg)
	}

	// Few syntax errors in a source containing a backtick still get the hint once without an omission line.
	_, ds, err = Validate("const s = `a `b` c`;", nil, Limits{})
	if err == nil || len(ds) == 0 || len(ds) > maxSyntaxDiagnostics {
		t.Fatalf("unexpected diagnostics: err=%v ds=%+v", err, ds)
	}
	if strings.Count(err.Error(), `ws.blob("KEY")`) != 1 || strings.Contains(err.Error(), "omitted") {
		t.Fatalf("expected single ws.blob hint and no omission line, got:\n%s", err.Error())
	}

	// Many non-backtick syntax errors are capped without adding a ws.blob hint.
	manyErrors := "const x = {a 1, b 2, c 3, d 4, e 5, f 6, g 7};"
	_, ds, err = Validate(manyErrors, nil, Limits{})
	if err == nil || len(ds) != maxSyntaxDiagnostics+1 {
		t.Fatalf("len(ds)=%d, want %d: %+v", len(ds), maxSyntaxDiagnostics+1, ds)
	}
	if !strings.Contains(ds[len(ds)-1].Message, "more syntax error(s) omitted") {
		t.Fatalf("unexpected omission summary: %+v", ds[len(ds)-1])
	}
	if strings.Contains(err.Error(), "blobs") || strings.Contains(err.Error(), `ws.blob("KEY")`) {
		t.Fatalf("non-backtick syntax errors should not receive blob hint:\n%s", err.Error())
	}
}

func TestValidateMultilineAndLargeScriptBlobsHint(t *testing.T) {
	// (a) Multiline double-quoted and single-quoted syntax errors without backticks or ILLEGAL
	// emit the blobs / ws.blob("KEY") hint once.
	for _, tc := range []struct {
		name string
		code string
	}{
		{
			name: "multiline-double-quoted",
			code: "ws.exec_shell({\n  cmd: \"echo \"hello world\"\"\n});",
		},
		{
			name: "multiline-single-quoted",
			code: "ws.exec_shell({\n  cmd: 'echo 'hello''\n});",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ds, err := Validate(tc.code, nil, Limits{})
			if err == nil || len(ds) == 0 {
				t.Fatalf("expected syntax error: err=%v ds=%+v", err, ds)
			}
			msg := err.Error()
			if strings.Contains(msg, "Unexpected token ILLEGAL") {
				t.Fatalf("test fixture triggered ILLEGAL instead of non-ILLEGAL syntax error:\n%s", msg)
			}
			if !strings.Contains(msg, "blobs") || strings.Count(msg, `ws.blob("KEY")`) != 1 {
				t.Fatalf("expected single ws.blob(\"KEY\") hint in diagnostics, got:\n%s", msg)
			}
		})
	}

	// (b) >=512-byte single-line syntax error without backticks or ILLEGAL emits the hint.
	prefix := `const s = "`
	suffix := `" bad;`
	largeSingleLine := prefix + strings.Repeat("x", 512-len(prefix)-len(suffix)) + suffix
	if len(largeSingleLine) != 512 || strings.Contains(largeSingleLine, "\n") || strings.Contains(largeSingleLine, "`") {
		t.Fatalf("unexpected fixture shape: len=%d", len(largeSingleLine))
	}
	_, ds, err := Validate(largeSingleLine, nil, Limits{})
	if err == nil || len(ds) == 0 {
		t.Fatalf("expected syntax error for 512-byte single-line script: err=%v ds=%+v", err, ds)
	}
	if strings.Contains(err.Error(), "Unexpected token ILLEGAL") {
		t.Fatalf("512-byte fixture triggered ILLEGAL:\n%s", err.Error())
	}
	if !strings.Contains(err.Error(), "blobs") || strings.Count(err.Error(), `ws.blob("KEY")`) != 1 {
		t.Fatalf("expected single ws.blob(\"KEY\") hint for 512-byte single-line syntax error, got:\n%s", err.Error())
	}

	// (c) Short (<512 bytes) single-line syntax error without backticks or ILLEGAL stays unhinted.
	shortSingleLine := prefix + strings.Repeat("x", 511-len(prefix)-len(suffix)) + suffix
	if len(shortSingleLine) != 511 {
		t.Fatalf("unexpected short fixture len=%d", len(shortSingleLine))
	}
	_, ds, err = Validate(shortSingleLine, nil, Limits{})
	if err == nil || len(ds) == 0 {
		t.Fatalf("expected syntax error for 511-byte single-line script: err=%v ds=%+v", err, ds)
	}
	if strings.Contains(err.Error(), "blobs") || strings.Contains(err.Error(), `ws.blob("KEY")`) {
		t.Fatalf("short single-line syntax error should not receive blob hint:\n%s", err.Error())
	}
}

func TestValidateRawTextAlternatives(t *testing.T) {
	for _, code := range []string{
		`ws.blob("KEY");`,
		"const text = `line one\nline two`; ws.echo(text);",
		"const text = String.raw`line one\\nline two`; ws.echo(text);",
	} {
		t.Run(code, func(t *testing.T) {
			if _, ds, err := Validate(code, nil, Limits{}); err != nil {
				t.Fatalf("valid raw-text alternative refused: %v %+v", err, ds)
			}
		})
	}
}

func TestValidateTrySpans(t *testing.T) {
	code := "try {\n  ws.body();\n} catch (e) {\n  ws.recover();\n} finally {\n  try { ws.cleanup(); } finally { ws.other(); }\n}"
	v, ds, err := Validate(code, nil, Limits{})
	if err != nil {
		t.Fatalf("%v %+v", err, ds)
	}
	if len(v.TrySpans) != 2 {
		t.Fatalf("spans=%+v", v.TrySpans)
	}
	s := v.TrySpans[0]
	if !s.HasCatch || s.BodyStart != 1 || s.BodyEnd != 3 || s.CatchStart != 3 || s.CatchEnd != 5 || s.FinallyStart != 5 || s.FinallyEnd != 7 {
		t.Fatalf("mapped span=%+v", s)
	}
	s = v.TrySpans[1]
	if s.HasCatch || s.CatchStart != 0 || s.CatchEnd != 0 || s.BodyStart != 6 || s.FinallyStart != 6 || s.BodyEndColumn >= s.FinallyStartColumn {
		t.Fatalf("same-line span=%+v", s)
	}
}

func TestValidateSourceMapsDisabled(t *testing.T) {
	// The nonexistent map must never be loaded or influence line coordinates.
	v, ds, err := Validate("ws.first();\n//# sourceMappingURL=/does-not-exist/ws-do.map", nil, Limits{})
	if err != nil || len(ds) != 0 || len(v.Calls) != 1 || v.Calls[0].Line != 1 {
		t.Fatalf("source map affected preflight: %v %+v %+v", err, ds, v.Calls)
	}
}

type validationHookEvent struct {
	token *goja.Object
	phase int
	value goja.Value
	line  int
}

func executeValidationProgram(t *testing.T, code string) (*goja.Promise, []validationHookEvent, ValidatedScript) {
	t.Helper()
	script, ds, err := Validate(code, nil, Limits{})
	if err != nil {
		t.Fatalf("validation: %v %+v", err, ds)
	}
	original := script.Program.Body[0].(*ast.ExpressionStatement).Expression
	p, hook, err := executionProgram(script)
	if err != nil {
		t.Fatal(err)
	}
	if original != script.Program.Body[0].(*ast.ExpressionStatement).Expression {
		t.Fatal("execution transformation mutated original AST")
	}
	if hook == "" || strings.Contains(script.Source, hook) {
		t.Fatalf("nonprivate hook %q", hook)
	}
	if strings.Count(p.File.Source(), "\n") != strings.Count(script.Source, "\n") {
		t.Fatal("instrumentation changed line count")
	}
	vm := goja.New()
	compiled, err := goja.CompileAST(p, true)
	if err != nil {
		t.Fatalf("compile transformed AST: %v\n%s", err, p.File.Source())
	}
	value, err := vm.RunProgram(compiled)
	if err != nil {
		t.Fatal(err)
	}
	fn, ok := goja.AssertFunction(value)
	if !ok {
		t.Fatal("execution program must evaluate to wrapper function")
	}
	var events []validationHookEvent
	callback := vm.ToValue(func(call goja.FunctionCall) goja.Value {
		token, ok := call.Argument(0).(*goja.Object)
		if !ok {
			t.Fatal("activation token must be an object")
		}
		line := 0
		for _, frame := range vm.CaptureCallStack(16, nil) {
			if frame.SrcName() == "ws-do.js" {
				line = userLine(frame.Position().Line)
				break
			}
		}
		events = append(events, validationHookEvent{token: token, phase: int(call.Argument(1).ToInteger()), value: call.Argument(2), line: line})
		return goja.Undefined()
	})
	value, err = fn(goja.Undefined(), callback)
	if err != nil {
		t.Fatal(err)
	}
	promise, ok := value.Export().(*goja.Promise)
	if !ok {
		t.Fatal("wrapper must return promise")
	}
	return promise, events, script
}

func TestValidateExecutionProgramPhases(t *testing.T) {
	tests := []struct {
		code     string
		phases   []int
		values   []string
		rejected bool
	}{
		{`try{}finally{}`, []int{3}, []string{"undefined"}, false},
		{`try{throw "body"}finally{}`, []int{0, 3}, []string{"body", "undefined"}, true},
		{`try{throw "body"}catch(e){}finally{}`, []int{0, 1, 3}, []string{"body", "undefined", "undefined"}, false},
		{`try{throw "body"}catch{}finally{throw "final"}`, []int{0, 1, 2, 3}, []string{"body", "undefined", "final", "undefined"}, true},
		{`try{throw "body"}catch(e){throw "catch"}finally{throw "final"}`, []int{0, 1, 0, 2, 3}, []string{"body", "undefined", "catch", "final", "undefined"}, true},
		{`try{throw "body"}finally{throw "final"}`, []int{0, 2, 3}, []string{"body", "final", "undefined"}, true},
		{`function helper(x){throw x} try{helper("body")}finally{helper("final")}`, []int{0, 2, 3}, []string{"body", "final", "undefined"}, true},
		{`async function helper(){throw "body"} try{await helper()}finally{throw "final"}`, []int{0, 2, 3}, []string{"body", "final", "undefined"}, true},
		{`try{throw "body"}catch(e){throw e}finally{}`, []int{0, 1, 0, 3}, []string{"body", "undefined", "body", "undefined"}, true},
		{`try{throw null}finally{throw undefined}`, []int{0, 2, 3}, []string{"null", "undefined", "undefined"}, true},
		{`try{return 1}finally{}`, []int{3}, []string{"undefined"}, false},
		{`try{throw "body"}finally{return 2}`, []int{0, 3}, []string{"body", "undefined"}, false},
		{`try{throw "body"}catch(e){}`, nil, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			p, events, _ := executeValidationProgram(t, tt.code)
			var phases []int
			var values []string
			for _, e := range events {
				phases = append(phases, e.phase)
				values = append(values, e.value.String())
				if e.line != 1 {
					t.Fatalf("callback line=%d", e.line)
				}
			}
			if !reflect.DeepEqual(phases, tt.phases) || !reflect.DeepEqual(values, tt.values) || (p.State() == goja.PromiseStateRejected) != tt.rejected {
				t.Fatalf("phases=%v values=%v promise=%v", phases, values, p.State())
			}
			for _, event := range events {
				if event.token != events[0].token {
					t.Fatal("one try activation used different tokens")
				}
			}
		})
	}
}

func TestValidateExecutionProgramNestedAndRecursiveTokens(t *testing.T) {
	for _, code := range []string{
		`try{try{throw "body"}finally{throw "inner"}}finally{throw "outer"}`,
		`function f(n){try{if(n)f(n-1);throw "body"}finally{}} f(2)`,
		`for(let i=0;i<3;i++){try{}finally{}}`,
		`try{}finally{}try{}finally{}try{}finally{}`,
	} {
		t.Run(code, func(t *testing.T) {
			_, events, _ := executeValidationProgram(t, code)
			active := map[*goja.Object]bool{}
			closed := map[*goja.Object]bool{}
			for _, e := range events {
				if closed[e.token] {
					t.Fatal("token reused after finally exit")
				}
				active[e.token] = true
				if e.phase == 3 {
					delete(active, e.token)
					closed[e.token] = true
				}
			}
			if len(active) != 0 || len(closed) < 2 {
				t.Fatalf("tokens active=%d closed=%d phases=%+v", len(active), len(closed), events)
			}
		})
	}
}

func TestValidateExecutionProgramLineMappingAndUniqueNames(t *testing.T) {
	code := "const __ws_do_private_0__=0; const \\u005f_ws_do_private_1__=1;\ntry {\n throw new Error('body');\n} catch(e) {\n throw e;\n} finally {\n throw new Error('final');\n}"
	p, events, script := executeValidationProgram(t, code)
	if p.State() != goja.PromiseStateRejected {
		t.Fatalf("state=%v", p.State())
	}
	var phases, lines []int
	for _, e := range events {
		phases = append(phases, e.phase)
		lines = append(lines, e.line)
	}
	if !reflect.DeepEqual(phases, []int{0, 1, 0, 2, 3}) || !reflect.DeepEqual(lines, []int{4, 4, 6, 8, 8}) {
		t.Fatalf("phases=%v lines=%v", phases, lines)
	}
	if events[0].value != events[2].value {
		t.Fatal("rethrow lost original error identity")
	}
	if !strings.Contains(events[0].value.ToObject(nil).Get("stack").String(), "ws-do.js:4:") {
		t.Fatal("body exception stack lost original user line + one wrapper offset")
	}
	if script.TrySpans[0].BodyStart != 2 || script.TrySpans[0].FinallyStart != 6 {
		t.Fatalf("original spans changed: %+v", script.TrySpans)
	}
}

func TestValidateExecutionProgramControlFlow(t *testing.T) {
	for _, code := range []string{
		`outer: for(let n=0;n<2;n++){try{continue outer}finally{}}`,
		`label: try{break label}finally{}`,
		`if(true)try{}finally{}else throw "wrong"`,
		`try{try{}finally{}}finally{try{}finally{}}`,
		"try { // body\n throw 'body'; // tail\n} catch(e) { // caught\n} finally { // cleanup\n}",
		`const f=async()=>{try{return await Promise.resolve(1)}finally{}}; await f();`,
	} {
		t.Run(code, func(t *testing.T) {
			p, _, _ := executeValidationProgram(t, code)
			if p.State() != goja.PromiseStateFulfilled {
				t.Fatalf("state=%v result=%v", p.State(), p.Result())
			}
		})
	}
}

func TestValidateScriptSizeHint(t *testing.T) {
	_, ds, err := Validate(strings.Repeat(" ", 32769), nil, Limits{})
	if err == nil || len(ds) == 0 {
		t.Fatal("oversized script accepted")
	}
	for _, want := range []string{"script exceeds 32768 byte limit", "blobs", `ws.blob("KEY")`, "split"} {
		if !strings.Contains(ds[0].Message, want) {
			t.Fatalf("missing %q: %s", want, ds[0].Message)
		}
	}
}

func TestValidateBackticksInQuotedStrings(t *testing.T) {
	for _, code := range []string{"return 'a`b';", "return \"a`b\";", "ws.tick({text: '```js'});", "return `template`;"} {
		_, ds, err := Validate(code, nil, Limits{})
		if err != nil {
			t.Fatalf("%q refused: %v / %+v", code, err, ds)
		}
	}
}
