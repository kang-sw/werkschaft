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
		{`{["k"]:1, k:x}`, ArgDynamic, nil, `null`},
		{`{k:x, ["k"]:2}`, ArgObjectLiteral, []string{"k"}, `{"k":2}`},
		// Decision 8: an undefined-valued computed key is omitted by JSON
		// serialization, so it must not enter StaticKeys (no unknown-key
		// refusal) and the shape stays dynamic.
		{`{["unused"]: undefined}`, ArgDynamic, nil, `null`},
		{`{["unused"]: undefined, path:"a"}`, ArgDynamic, []string{"path"}, `{"path":"a"}`},
		{`{["k"]: x}`, ArgDynamic, nil, `null`},
		{`{["k"]: ()=>1}`, ArgDynamic, nil, `null`},
		{`{[k]:1, path:"a"}`, ArgDynamic, []string{"path"}, `{"path":"a"}`},
		{`{path:"a", [k]:1}`, ArgDynamic, nil, `null`},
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
		// Unproven inner shapes make the spread a dynamic event: earlier
		// writes are no longer final, later proven writes still checked.
		{`{...{a:x}}`, ArgDynamic, nil, `null`},
		{`{a:1, ...{a:x}}`, ArgDynamic, nil, `null`},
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
		{`{2:x}`, ArgDynamic, nil, `null`},
		{`{2:x, path:"a"}`, ArgDynamic, []string{"path"}, `{"path":"a"}`},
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

func TestLiteralUnknownValuesRemainDynamic(t *testing.T) {
	for _, args := range []string{
		`{bad: undefined}`,
		`{bad: x}`,
		`{bad: Symbol("s")}`,
		`{bad: helper()}`,
		`{bad: ()=>1}`,
		`{bad: function(){}}`,
		`{bad: 1n}`,
		`{bad: ` + "`v${x}`" + `}`,
		`{get bad(){return 1}}`,
		`{set bad(v){}}`,
		`{bad(){return 1}}`,
		`{toJSON: ()=>({bad:1})}`,
		`{toJSON(){return {bad:1}}}`,
		`{bad: {toJSON: ()=>undefined}}`,
		`{args}`,
		`{...args}`,
		`args`,
	} {
		t.Run(args, func(t *testing.T) {
			s := siteForArgs(t, args)
			if s.ArgShape != ArgDynamic {
				t.Fatalf("want dynamic, site=%+v", s)
			}
			if len(s.StaticKeys) != 0 || s.LiteralProps != nil {
				t.Fatalf("unproven keys must stay out of static checks: %+v", s)
			}
		})
	}
	// Final proven writes after a dynamic event remain statically checked.
	s := siteForArgs(t, `{bad: x, tool:42}`)
	if s.ArgShape != ArgDynamic || !reflect.DeepEqual(s.StaticKeys, []string{"tool"}) || literalJSON(t, s) != `{"tool":42}` {
		t.Fatalf("final known key lost: %+v", s)
	}
}

func TestLiteralNestedShapes(t *testing.T) {
	tests := []struct {
		args  string
		shape ArgShape
		keys  []string
		lit   string
	}{
		{`{nested:{a:1, ["b"]:2, 3:"x"}}`, ArgObjectLiteral, []string{"nested"}, `{"nested":{"3":"x","a":1,"b":2}}`},
		{`{nested:{a:x}}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:{get a(){return 1}}}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:{toJSON(){return {}}}}`, ArgDynamic, nil, `null`},
		{`{nested:[1, ()=>1, , "x"]}`, ArgObjectLiteral, []string{"nested"}, `{"nested":[1,null,null,"x"]}`},
		{`{nested:[...x]}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{`{nested:{...{a:1}}}`, ArgObjectLiteral, []string{"nested"}, `{"nested":{"a":1}}`},
		{`{nested:{...x, a:1}}`, ArgObjectLiteral, []string{"nested"}, `null`},
		{"{text:`plain`}", ArgObjectLiteral, []string{"text"}, `{"text":"plain"}`},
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
