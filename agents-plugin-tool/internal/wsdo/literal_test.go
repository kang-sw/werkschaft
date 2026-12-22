package wsdo

import (
	"encoding/json"
	"reflect"
	"testing"
)

// siteForArgs validates one ws.test(<args>) call and returns its call site.
func siteForArgs(t *testing.T, args string) ToolCallSite {
	t.Helper()
	v, ds, err := Validate("ws.test("+args+")", nil, Limits{})
	if err != nil {
		t.Fatalf("args %s refused: %v %+v", args, err, ds)
	}
	if len(v.Calls) != 1 {
		t.Fatalf("args %s calls=%+v", args, v.Calls)
	}
	return v.Calls[0]
}

func literalJSON(t *testing.T, s ToolCallSite) string {
	t.Helper()
	b, err := json.Marshal(s.LiteralProps)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLiteralComputedStringKeys(t *testing.T) {
	tests := []struct {
		args  string
		shape ArgShape
		keys  []string
		lit   string
	}{
		{`{["path"]:"a"}`, ArgObjectLiteral, []string{"path"}, `{"path":"a"}`},
		{`{["bad"]:1, ["path"]:"a"}`, ArgObjectLiteral, []string{"bad", "path"}, `{"bad":1,"path":"a"}`},
		{"{[\"k\"]:1}", ArgObjectLiteral, []string{"k"}, `{"k":1}`},
		{"{[`k`]:1}", ArgObjectLiteral, []string{"k"}, `{"k":1}`},
		{`{["k"]:1, ["k"]:2}`, ArgObjectLiteral, []string{"k"}, `{"k":2}`},
		// An unknown value anywhere (even overwritten) fails the overlay;
		// the original fallback then records only the plain key.
		{`{["k"]:1, k:x}`, ArgDynamic, []string{"k"}, `null`},
		{`{k:x, ["k"]:2}`, ArgDynamic, []string{"k"}, `null`},
		// A computed undefined-valued key is omitted by JSON serialization,
		// so it must not enter StaticKeys; the fallback keeps later plain
		// keys and stays dynamic.
		{`{["unused"]: undefined}`, ArgDynamic, nil, `null`},
		{`{["unused"]: undefined, path:"a"}`, ArgDynamic, []string{"path"}, `{"path":"a"}`},
		{`{["k"]: x}`, ArgDynamic, nil, `null`},
		{`{["k"]: ()=>1}`, ArgDynamic, nil, `null`},
		{`{[k]:1, path:"a"}`, ArgDynamic, []string{"path"}, `{"path":"a"}`},
		{`{path:"a", [k]:1}`, ArgDynamic, []string{"path"}, `null`},
		{`{[helper()]:1, path:"a"}`, ArgDynamic, []string{"path"}, `{"path":"a"}`},
		{"{[`k${x}`]:1, path:\"a\"}", ArgDynamic, []string{"path"}, `{"path":"a"}`},
		{`{[2]:1, path:"a"}`, ArgDynamic, []string{"path"}, `{"path":"a"}`},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			s := siteForArgs(t, tt.args)
			if !s.HasComputed {
				t.Fatalf("computed flag missing: %+v", s)
			}
			if s.ArgShape != tt.shape || !reflect.DeepEqual(s.StaticKeys, tt.keys) || literalJSON(t, s) != tt.lit {
				t.Fatalf("site=%+v lit=%s want shape=%v keys=%v lit=%s", s, literalJSON(t, s), tt.shape, tt.keys, tt.lit)
			}
		})
	}
}

func TestClosedInlineSpread(t *testing.T) {
	tests := []struct {
		args  string
		shape ArgShape
		keys  []string
		lit   string
	}{
		{`{...{a:1}}`, ArgObjectLiteral, []string{"a"}, `{"a":1}`},
		{`{...{}}`, ArgObjectLiteral, nil, `null`},
		{`{...{a:1}, b:2}`, ArgObjectLiteral, []string{"a", "b"}, `{"a":1,"b":2}`},
		{`{...{a:1}, a:2}`, ArgObjectLiteral, []string{"a"}, `{"a":2}`},
		{`{a:1, ...{a:2}}`, ArgObjectLiteral, []string{"a"}, `{"a":2}`},
		{`{...{...{a:1}, b:2}}`, ArgObjectLiteral, []string{"a", "b"}, `{"a":1,"b":2}`},
		{`{...{["a"]:1}}`, ArgObjectLiteral, []string{"a"}, `{"a":1}`},
		{`{...{2:"x"}}`, ArgObjectLiteral, []string{"2"}, `{"2":"x"}`},
		{`{...{a:1}, ...{b:2}}`, ArgObjectLiteral, []string{"a", "b"}, `{"a":1,"b":2}`},
		// Unproven inner shapes fail the overlay entirely; the original
		// fallback keeps earlier plain keys but contributes no spread keys.
		{`{...{a:x}}`, ArgDynamic, nil, `null`},
		{`{a:1, ...{a:x}}`, ArgDynamic, []string{"a"}, `null`},
		{`{...{a:x}, a:1}`, ArgDynamic, []string{"a"}, `{"a":1}`},
		{`{...{a:undefined}}`, ArgDynamic, nil, `null`},
		{`{...{a:()=>1}}`, ArgDynamic, nil, `null`},
		{`{...{get a(){return 1}}}`, ArgDynamic, nil, `null`},
		{`{...{[k]:1}}`, ArgDynamic, nil, `null`},
		{`{...{toJSON:()=>({})}}`, ArgDynamic, nil, `null`},
		{`{...{a:1}, ...x}`, ArgDynamic, nil, `null`},
		{`{...x, key:1}`, ArgDynamic, []string{"key"}, `{"key":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			s := siteForArgs(t, tt.args)
			if !s.HasSpread {
				t.Fatalf("spread flag missing: %+v", s)
			}
			if s.ArgShape != tt.shape || !reflect.DeepEqual(s.StaticKeys, tt.keys) || literalJSON(t, s) != tt.lit {
				t.Fatalf("site=%+v lit=%s want shape=%v keys=%v lit=%s", s, literalJSON(t, s), tt.shape, tt.keys, tt.lit)
			}
		})
	}
}

func TestClosedNumericKeys(t *testing.T) {
	tests := []struct {
		args  string
		shape ArgShape
		keys  []string
		lit   string
	}{
		{`{2:"two", path:"a"}`, ArgObjectLiteral, []string{"2", "path"}, `{"2":"two","path":"a"}`},
		{`{1e6:"million"}`, ArgObjectLiteral, []string{"1000000"}, `{"1000000":"million"}`},
		{`{0:"x"}`, ArgObjectLiteral, []string{"0"}, `{"0":"x"}`},
		{`{0.0:"x"}`, ArgObjectLiteral, []string{"0"}, `{"0":"x"}`},
		{`{0.5:"x"}`, ArgObjectLiteral, []string{"0.5"}, `{"0.5":"x"}`},
		{`{9007199254740993:"x"}`, ArgObjectLiteral, []string{"9007199254740992"}, `{"9007199254740992":"x"}`},
		{`{1e999:"x"}`, ArgObjectLiteral, []string{"Infinity"}, `{"Infinity":"x"}`},
		{`{2:"a", "2":"b"}`, ArgObjectLiteral, []string{"2"}, `{"2":"b"}`},
		// An unknown numeric value fails the overlay; the fallback keeps
		// the numeric key the original rules recorded.
		{`{2:x}`, ArgDynamic, []string{"2"}, `null`},
		{`{2:x, path:"a"}`, ArgDynamic, []string{"2", "path"}, `{"path":"a"}`},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			s := siteForArgs(t, tt.args)
			if s.ArgShape != tt.shape || !reflect.DeepEqual(s.StaticKeys, tt.keys) || literalJSON(t, s) != tt.lit {
				t.Fatalf("site=%+v lit=%s want shape=%v keys=%v lit=%s", s, literalJSON(t, s), tt.shape, tt.keys, tt.lit)
			}
		})
	}
}

// Plain data properties keep the original contract: ArgObjectLiteral with
// static keys even when values are dynamic (values may be dynamic in an
// object literal). Only actual toJSON hooks and accessor syntax go dynamic
// with no static keys.
func TestLiteralPlainUnknownValuesKeepObjectLiteral(t *testing.T) {
	tests := []struct {
		args string
		keys []string
	}{
		{`{bad: undefined}`, []string{"bad"}},
		{`{bad: x}`, []string{"bad"}},
		{`{bad: Symbol("s")}`, []string{"bad"}},
		{`{bad: helper()}`, []string{"bad"}},
		{`{bad: ()=>1}`, []string{"bad"}},
		{`{bad: function(){}}`, []string{"bad"}},
		{`{bad: 1n}`, []string{"bad"}},
		{`{bad: ` + "`v${x}`" + `}`, []string{"bad"}},
		{`{bad(){return 1}}`, []string{"bad"}},
		{`{args}`, []string{"args"}},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			s := siteForArgs(t, tt.args)
			if s.ArgShape != ArgObjectLiteral || !reflect.DeepEqual(s.StaticKeys, tt.keys) || s.LiteralProps != nil {
				t.Fatalf("want plain object literal, site=%+v", s)
			}
		})
	}
	for _, args := range []string{`{...args}`, `args`} {
		t.Run(args, func(t *testing.T) {
			s := siteForArgs(t, args)
			if s.ArgShape != ArgDynamic || len(s.StaticKeys) != 0 || s.LiteralProps != nil {
				t.Fatalf("want dynamic, site=%+v", s)
			}
		})
	}
	// A plain data property named toJSON with a JSON value is not a hook:
	// it serializes as itself and may close alongside other proven keys.
	s := siteForArgs(t, `{toJSON:"x", ["path"]:"a"}`)
	if s.ArgShape != ArgObjectLiteral || !reflect.DeepEqual(s.StaticKeys, []string{"toJSON", "path"}) || literalJSON(t, s) != `{"path":"a","toJSON":"x"}` {
		t.Fatalf("data toJSON must not be treated as a hook: %+v", s)
	}
	// The same plain data toJSON without a candidate keeps the fallback.
	s = siteForArgs(t, `{toJSON:"x"}`)
	if s.ArgShape != ArgObjectLiteral || !reflect.DeepEqual(s.StaticKeys, []string{"toJSON"}) || literalJSON(t, s) != `{"toJSON":"x"}` {
		t.Fatalf("plain data toJSON must keep object literal: %+v", s)
	}
}

func TestLiteralNestedShapes(t *testing.T) {
	tests := []struct {
		args  string
		shape ArgShape
		keys  []string
		lit   string
	}{
		// Without a top-level candidate the original fallback applies:
		// nested keys are not inferred and jsonLiteral decides the value.
		{`{nested:{a:1, ["b"]:2, 3:"x"}}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:{a:x}}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:{get a(){return 1}}}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:{toJSON(){return {}}}}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:[1, ()=>1, , "x"]}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:[...x]}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:{...{a:1}}}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:{...x, a:1}}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{"{text:`plain`}", ArgObjectLiteral, []string{"text"}, `null`},
		// With a top-level candidate the overlay proves nested values
		// recursively through object literals and inline spreads, and
		// through jsonLiteral for arrays.
		{`{["nested"]:{a:1, ["b"]:2, 3:"x"}}`, ArgObjectLiteral, []string{"nested"}, `{"nested":{"3":"x","a":1,"b":2}}`},
		{`{["nested"]:{...{a:1}}}`, ArgObjectLiteral, []string{"nested"}, `{"nested":{"a":1}}`},
		{`{["nested"]:[1,"x",null]}`, ArgObjectLiteral, []string{"nested"}, `{"nested":[1,"x",null]}`},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			s := siteForArgs(t, tt.args)
			if s.ArgShape != tt.shape || !reflect.DeepEqual(s.StaticKeys, tt.keys) || literalJSON(t, s) != tt.lit {
				t.Fatalf("site=%+v lit=%s want shape=%v keys=%v lit=%s", s, literalJSON(t, s), tt.shape, tt.keys, tt.lit)
			}
		})
	}
}

// Side-effecting or unknown values anywhere in a candidate literal — even
// ones a later property overwrites, or nested unknowns — fail the overlay.
// The fallback contributes no newly inferred keys or values.
func TestLiteralSideEffectValuesFailOverlay(t *testing.T) {
	tests := []struct {
		args  string
		shape ArgShape
		keys  []string
		lit   string
	}{
		{`{["k"]:helper(), ["k"]:2}`, ArgDynamic, nil, `null`},
		{`{k:helper(), ["k"]:2}`, ArgDynamic, []string{"k"}, `null`},
		{`{["k"]:1, k:helper()}`, ArgDynamic, []string{"k"}, `null`},
		{`{["path"]:"a", nested:{a:x}}`, ArgDynamic, []string{"nested"}, `null`},
		{`{["path"]:"a", nested:[x]}`, ArgDynamic, []string{"nested"}, `null`},
		{`{["path"]:"a", nested:{["b"]:x}}`, ArgDynamic, []string{"nested"}, `null`},
		{`{...{a:helper()}, a:1}`, ArgDynamic, []string{"a"}, `{"a":1}`},
		{`{["k"]:Symbol("s"), ["k"]:2}`, ArgDynamic, nil, `null`},
		{`{["k"]:undefined, ["k"]:2}`, ArgDynamic, nil, `null`},
		{`{["k"]:()=>1, ["k"]:2}`, ArgDynamic, nil, `null`},
		{"{[\"k\"]:1, [`k${x}`]:2}", ArgDynamic, nil, `null`},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			s := siteForArgs(t, tt.args)
			if s.ArgShape != tt.shape || !reflect.DeepEqual(s.StaticKeys, tt.keys) || literalJSON(t, s) != tt.lit {
				t.Fatalf("site=%+v lit=%s want shape=%v keys=%v lit=%s", s, literalJSON(t, s), tt.shape, tt.keys, tt.lit)
			}
		})
	}
}

// Actual or possible toJSON hooks and accessor syntax stay dynamic with no
// static keys, so sibling keys they may replace or delete at serialization
// time are never refused as unknown arguments. A toJSON value that is not
// proven plain JSON (identifier, shorthand, or call) may bind a function,
// so it counts as a possible hook. These shapes were valid before the
// overlay and must not gain newly inferred keys.
func TestLiteralHookAccessorRegressions(t *testing.T) {
	for _, args := range []string{
		`{["toJSON"](){return {path:"a"}}, ["bad"]:1}`,
		`{["toJSON"]:()=>({path:"a"}), ["bad"]:1}`,
		`{["bad"]:{...{toJSON(){return undefined}}}}`,
		`{get path(){return "a"}, ["bad"]:1}`,
		`{["bad"]:1, get path(){return "a"}}`,
		`{get bad(){return 1}}`,
		`{set bad(v){}}`,
		`{toJSON(){return {path:"a"}}, bad:1}`,
		`{toJSON:()=>({path:"a"}), bad:1}`,
		`{toJSON:fn, bad:1}`,
		`{["toJSON"]:fn,bad:1}`,
		`{toJSON}`,
		`{toJSON:helper(),bad:1}`,
		`{...{toJSON(){return {path:"a"}}}, ["bad"]:1}`,
	} {
		t.Run(args, func(t *testing.T) {
			s := siteForArgs(t, args)
			if s.ArgShape != ArgDynamic || len(s.StaticKeys) != 0 || s.LiteralProps != nil {
				t.Fatalf("hook/accessor shape must stay dynamic with no static keys: %+v", s)
			}
		})
	}
	// A hook arriving through a spread variable: the computed key is not
	// inferred, so "bad" cannot be refused before serialization runs the
	// hook and replaces the whole object.
	v, ds, err := Validate(`const dyn={toJSON(){return {path:"a"}}}; ws.test({...dyn,["bad"]:1})`, nil, Limits{})
	if err != nil {
		t.Fatalf("dyn spread refused: %v %+v", err, ds)
	}
	if len(v.Calls) != 1 {
		t.Fatalf("calls=%+v", v.Calls)
	}
	s := v.Calls[0]
	if !s.HasSpread || !s.HasComputed || s.ArgShape != ArgDynamic || len(s.StaticKeys) != 0 || s.LiteralProps != nil {
		t.Fatalf("dyn spread site=%+v", s)
	}
}

func TestClosedProtoBanPreserved(t *testing.T) {
	for _, code := range []string{
		`ws.test({__proto__: {}})`,
		`ws.test({["__proto__"]: {}})`,
		`ws.test({...{__proto__: {}}})`,
	} {
		t.Run(code, func(t *testing.T) {
			if _, ds, err := Validate(code, nil, Limits{}); err == nil || len(ds) == 0 {
				t.Fatalf("__proto__ accepted: %s ds=%+v", code, ds)
			}
		})
	}
}
