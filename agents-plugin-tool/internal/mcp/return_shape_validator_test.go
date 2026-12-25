package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"text/scanner"
)

// This validator consumes documentation, not Go reflection. Fixtures below are
// serialized by encoding/json from the production result types or handlers.
type returnShapeNode struct {
	kind     string
	fields   map[string]returnShapeField
	elem     *returnShapeNode
	branches []*returnShapeNode
	elems    []*returnShapeNode // positional element types of a tuple literal
}
type returnShapeField struct {
	optional bool
	node     *returnShapeNode
}
type returnShapeParser struct {
	tokens []string
	at     int
}

func (p *returnShapeParser) peek() string {
	if p.at == len(p.tokens) {
		return ""
	}
	return p.tokens[p.at]
}
func (p *returnShapeParser) take() string {
	s := p.peek()
	if s != "" {
		p.at++
	}
	return s
}
func (p *returnShapeParser) want(s string) error {
	if got := p.take(); got != s {
		return fmt.Errorf("want %q, got %q", s, got)
	}
	return nil
}
func (p *returnShapeParser) expr() (*returnShapeNode, error) {
	n, err := p.atom()
	if err != nil {
		return nil, err
	}
	branches := []*returnShapeNode{n}
	for p.peek() == "|" {
		p.take()
		next, err := p.atom()
		if err != nil {
			return nil, err
		}
		branches = append(branches, next)
	}
	if len(branches) > 1 {
		return &returnShapeNode{kind: "union", branches: branches}, nil
	}
	return n, nil
}
func (p *returnShapeParser) atom() (*returnShapeNode, error) {
	tok := p.take()
	n := &returnShapeNode{kind: tok}
	switch tok {
	case "":
		return nil, fmt.Errorf("unexpected end of type")
	case "(":
		var err error
		n, err = p.expr()
		if err != nil {
			return nil, err
		}
		if err = p.want(")"); err != nil {
			return nil, err
		}
	case "[":
		n.kind = "tuple"
		for p.peek() != "]" {
			elem, err := p.expr()
			if err != nil {
				return nil, err
			}
			n.elems = append(n.elems, elem)
			if p.peek() == "," {
				p.take()
			} else if p.peek() != "]" {
				return nil, fmt.Errorf("missing tuple separator at %q", p.peek())
			}
		}
		p.take()
	case "{":
		n.kind = "object"
		n.fields = map[string]returnShapeField{}
		for p.peek() != "}" {
			name := p.take()
			if name == "" {
				return nil, fmt.Errorf("unterminated object")
			}
			if strings.HasPrefix(name, "\"") {
				var err error
				name, err = strconv.Unquote(name)
				if err != nil {
					return nil, err
				}
			}
			optional := p.peek() == "?"
			if optional {
				p.take()
			}
			if err := p.want(":"); err != nil {
				return nil, err
			}
			field, err := p.expr()
			if err != nil {
				return nil, err
			}
			if _, exists := n.fields[name]; exists {
				return nil, fmt.Errorf("duplicate field %s", name)
			}
			n.fields[name] = returnShapeField{optional, field}
			if p.peek() == ";" || p.peek() == "," {
				p.take()
			} else if p.peek() != "}" {
				return nil, fmt.Errorf("missing field separator at %q", p.peek())
			}
		}
		p.take()
	case "Record":
		if p.peek() != "<" {
			break
		}
		n.kind = "record"
		if err := p.want("<"); err != nil {
			return nil, err
		}
		if err := p.want("string"); err != nil {
			return nil, err
		}
		if err := p.want(","); err != nil {
			return nil, err
		}
		var err error
		n.elem, err = p.expr()
		if err != nil {
			return nil, err
		}
		if err = p.want(">"); err != nil {
			return nil, err
		}
	default:
		// Qualified definitions are only used when names collide.
		for p.peek() == "." {
			p.take()
			n.kind += "." + p.take()
		}
	}
	for p.peek() == "[" {
		p.take()
		if err := p.want("]"); err != nil {
			return nil, err
		}
		n = &returnShapeNode{kind: "array", elem: n}
	}
	return n, nil
}

type returnShapeContract struct {
	root *returnShapeNode
	defs map[string]*returnShapeNode
}

func parseReturnShape(text string) (*returnShapeContract, error) {
	var s scanner.Scanner
	s.Init(strings.NewReader(text))
	s.Mode = scanner.ScanIdents | scanner.ScanStrings | scanner.ScanInts | scanner.SkipComments
	p := &returnShapeParser{}
	for tok := s.Scan(); tok != scanner.EOF; tok = s.Scan() {
		p.tokens = append(p.tokens, s.TokenText())
	}
	root, err := p.expr()
	if err != nil {
		return nil, err
	}
	c := &returnShapeContract{root: root, defs: map[string]*returnShapeNode{}}
	if p.peek() == ";" {
		p.take()
	}

	if err := p.definitions(c.defs, "", false); err != nil {
		return nil, err
	}

	return c, nil
}
func (p *returnShapeParser) definitions(defs map[string]*returnShapeNode, prefix string, nested bool) error {
	for p.peek() != "" && p.peek() != "}" {
		if p.peek() == "namespace" {
			p.take()
			namespace := p.take()
			if err := p.want("{"); err != nil {
				return err
			}
			if err := p.definitions(defs, prefix+namespace+".", true); err != nil {
				return err
			}
			if err := p.want("}"); err != nil {
				return err
			}
			if p.peek() == ";" {
				p.take()
			}
			continue
		}
		if p.peek() == "export" {
			p.take()
		}
		if err := p.want("type"); err != nil {
			return err
		}
		name := p.take()
		if err := p.want("="); err != nil {
			return err
		}
		node, err := p.expr()
		if err != nil {
			return err
		}
		if _, ok := defs[prefix+name]; ok {
			return fmt.Errorf("duplicate type definition %s", prefix+name)
		}
		defs[prefix+name] = node
		if p.peek() == ";" {
			p.take()
		}
	}
	if !nested && p.peek() != "" {
		return fmt.Errorf("unexpected token %q", p.peek())
	}
	return nil
}

func (c *returnShapeContract) check(n *returnShapeNode, v any, path string) error {
	mismatch := func() error { return fmt.Errorf("%s: value %T does not match %s", path, v, n.kind) }
	switch n.kind {
	case "unknown", "any":
		return nil
	case "null":
		if v == nil {
			return nil
		}
	case "string":
		if _, ok := v.(string); ok {
			return nil
		}
	case "number":
		if _, ok := v.(float64); ok {
			return nil
		}
	case "boolean":
		if _, ok := v.(bool); ok {
			return nil
		}
	case "true":
		if v == true {
			return nil
		}
	case "false":
		if v == false {
			return nil
		}
	case "union":
		for _, branch := range n.branches {
			if c.check(branch, v, path) == nil {
				return nil
			}
		}
	case "array":
		if list, ok := v.([]any); ok {
			for i, item := range list {
				if err := c.check(n.elem, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
			return nil
		}
	case "tuple":
		list, ok := v.([]any)
		if !ok {
			return mismatch()
		}
		if len(list) != len(n.elems) {
			return fmt.Errorf("%s: tuple arity %d does not match documented %d", path, len(list), len(n.elems))
		}
		for i, item := range list {
			if err := c.check(n.elems[i], item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		return nil
	case "record":
		if obj, ok := v.(map[string]any); ok {
			for key, item := range obj {
				if err := c.check(n.elem, item, path+"."+key); err != nil {
					return err
				}
			}
			return nil
		}
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return mismatch()
		}
		for key, item := range obj {
			f, ok := n.fields[key]
			if !ok {
				return fmt.Errorf("%s: undocumented emitted key %s", path, key)
			}
			if err := c.check(f.node, item, path+"."+key); err != nil {
				return err
			}
		}
		for key, f := range n.fields {
			if _, ok := obj[key]; !ok && !f.optional {
				return fmt.Errorf("%s: missing required key %s", path, key)
			}
		}
		return nil
	default:
		if strings.HasPrefix(n.kind, "\"") {
			value, err := strconv.Unquote(n.kind)
			if err == nil && v == value {
				return nil
			}
		} else if lit, err := strconv.ParseFloat(n.kind, 64); err == nil {
			if f, ok := v.(float64); ok && f == lit {
				return nil
			}
		} else if def, ok := c.defs[n.kind]; ok {
			return c.check(def, v, path)
		} else {
			return fmt.Errorf("%s: undefined documented type %s", path, n.kind)
		}
	}
	return mismatch()
}
func returnShapeFor(t *testing.T, name string) *returnShapeContract {
	t.Helper()
	var entry ToolCatalogEntry
	ok := false
	for _, candidate := range generatedToolCatalogEntries() {
		if candidate.Name == name {
			entry = candidate
			ok = true
			break
		}
	}
	if !ok || entry.ReturnShape == "" {
		t.Fatalf("%s has no generated return shape", name)
	}
	c, err := parseReturnShape(entry.ReturnShape)
	if err != nil {
		t.Fatalf("%s: parse return shape: %v\n%s", name, err, entry.ReturnShape)
	}
	return c
}
func assertReturnShapeJSON(t *testing.T, name, raw string) any {
	t.Helper()
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatalf("%s: result is not JSON: %v\n%s", name, err, raw)
	}
	c := returnShapeFor(t, name)
	if err := c.check(c.root, value, "$"); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, raw)
	}
	return value
}
func assertReturnShapeValue(t *testing.T, name string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	assertReturnShapeJSON(t, name, string(raw))
}

// Fill exported production fields so optional members and nested collection rows
// are exercised as well as zero/nil cases. It does not read the TS contract.
func populatedReturnShapeValue(v any) any {
	x := reflect.New(reflect.TypeOf(v)).Elem()
	x.Set(reflect.ValueOf(v))
	populateReturnShape(x, map[reflect.Type]int{})
	return x.Interface()
}
func populateReturnShape(v reflect.Value, visits map[reflect.Type]int) {
	if !v.CanSet() {
		return
	}
	typ := v.Type()
	if visits[typ] >= 2 {
		return
	}
	visits[typ]++
	defer func() { visits[typ]-- }()
	switch v.Kind() {
	case reflect.String:
		v.SetString("sample")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Pointer:
		v.Set(reflect.New(typ.Elem()))
		populateReturnShape(v.Elem(), visits)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			populateReturnShape(v.Field(i), visits)
		}
	case reflect.Slice:
		// RawMessage has a custom JSON encoder and needs valid JSON bytes.
		if typ == reflect.TypeOf(json.RawMessage{}) {
			v.SetBytes([]byte("{\"sample\":true}"))
			return
		}
		v.Set(reflect.MakeSlice(typ, 1, 1))
		populateReturnShape(v.Index(0), visits)
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			populateReturnShape(v.Index(i), visits)
		}
	case reflect.Map:
		v.Set(reflect.MakeMap(typ))
		key := reflect.New(typ.Key()).Elem()
		populateReturnShape(key, visits)
		value := reflect.New(typ.Elem()).Elem()
		populateReturnShape(value, visits)
		v.SetMapIndex(key, value)
	case reflect.Interface:
		if typ.NumMethod() == 0 {
			v.Set(reflect.ValueOf("sample"))
		}
	}
}
func TestReturnShapeValidatorRejectsContractDrift(t *testing.T) {
	t.Parallel()

	c, err := parseReturnShape("{ key: string; count: number; nested?: { enabled: boolean }; rows: string[] | null }")
	if err != nil {
		t.Fatal(err)
	}
	valid := map[string]any{"key": "x", "count": float64(1), "rows": []any{"x"}}
	if err := c.check(c.root, valid, "$"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]any{
		{"key": "x", "count": float64(1), "rows": []any{}, "test_only_extra": true},
		{"count": float64(1), "rows": []any{}},
		{"key": "x", "count": "wrong", "rows": []any{}},
		{"key": "x", "count": float64(1), "rows": []any{false}},
		{"key": "x", "count": float64(1), "rows": nil, "nested": map[string]any{"enabled": true, "extra": false}},
	} {
		if err := c.check(c.root, bad, "$"); err == nil {
			t.Fatalf("accepted contract drift: %#v", bad)
		}
	}
}

func TestReturnShapeValidatorNamedRecordAndNamespaces(t *testing.T) {
	t.Parallel()

	c, err := parseReturnShape("Record[]; type Record = { left: one.Value; right: two.Value }; namespace one { export type Value = { name: string }; } namespace two { export type Value = { count: number }; }")
	if err != nil {
		t.Fatal(err)
	}
	valid := []any{map[string]any{"left": map[string]any{"name": "sample"}, "right": map[string]any{"count": float64(1)}}}
	if err = c.check(c.root, valid, "$"); err != nil {
		t.Fatal(err)
	}
	bad := []any{map[string]any{"left": map[string]any{"count": float64(1)}, "right": map[string]any{"count": float64(1)}}}
	if err = c.check(c.root, bad, "$"); err == nil {
		t.Fatal("accepted wrong namespace value")
	}
}

func TestReturnShapeTupleLiterals(t *testing.T) {
	t.Parallel()

	c, err := parseReturnShape("{ rows: [number, string, 1 | 2 | 3][]; pair: [string, number] }")
	if err != nil {
		t.Fatalf("parse tuple shape: %v", err)
	}
	row := func(n float64, s string, k float64) []any { return []any{n, s, k} }
	valid := map[string]any{
		"rows": []any{row(1, "a", 1), row(2, "b", 3)},
		"pair": []any{"x", float64(7)},
	}
	if err := c.check(c.root, valid, "$"); err != nil {
		t.Fatalf("valid tuple payload rejected: %v", err)
	}
	if err := c.check(c.root, map[string]any{"rows": []any{}, "pair": []any{"x", float64(0)}}, "$"); err != nil {
		t.Fatalf("empty tuple array rejected: %v", err)
	}

	rejects := []struct {
		name string
		rows any
		pair any
		want string
	}{
		{"arity too short", []any{[]any{float64(1), "a"}}, []any{"x", float64(1)}, "arity 2"},
		{"arity too long", []any{[]any{float64(1), "a", float64(1), "z"}}, []any{"x", float64(1)}, "arity 4"},
		{"element type", []any{[]any{"1", "a", float64(1)}}, []any{"x", float64(1)}, "$.rows[0][0]"},
		{"union literal", []any{row(1, "a", 4)}, []any{"x", float64(1)}, "$.rows[0][2]"},
		{"pair element", []any{}, []any{float64(1), "x"}, "$.pair[0]"},
		{"not an array", []any{}, "x", "$.pair"},
	}
	for _, tc := range rejects {
		err := c.check(c.root, map[string]any{"rows": tc.rows, "pair": tc.pair}, "$")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
	}

	if _, err := parseReturnShape("[number string]"); err == nil {
		t.Error("tuple without separator parsed")
	}
}
