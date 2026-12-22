package wsdo

import "github.com/dop251/goja/ast"

// Narrow overlay for provably closed argument literals.
//
// callSite (validate.go) keeps the original handling as the fallback: plain
// data properties (including shorthand and dynamic values) stay
// ArgObjectLiteral with their static keys, while any spread, computed key,
// or numeric key downgrades the shape to ArgDynamic and contributes only
// the keys the original rules recorded.
//
// The overlay below may close a shape only when the literal is a candidate
// (a literal-string computed key, a numeric key, or an inline object-literal
// spread) AND the entire literal proves to be own-data, pure JSON: every
// property is a data property with a resolvable key (stringKey for computed
// string keys, staticKey otherwise, reusing its numeric conversion) and a
// value proven by jsonLiteral (recursing only through nested object
// literals and inline spreads). Every value must prove, including values a
// later property overwrites, so a side-effecting or unknown value anywhere
// keeps the fallback. On any failed proof the overlay contributes no keys
// and no values. Left-to-right order is preserved: later writes overwrite
// earlier ones and keys keep first-appearance order.
//
// Actual toJSON hooks and accessor syntax at the top level (including
// through inline spreads) are never closed and drop all static keys: a hook
// replaces the whole serialization and a getter runs user code that may
// delete sibling keys, so no key can be proven present for unknown-key
// checks. The __proto__ ban is unchanged (validate.go refuses it, and the
// overlay rejects it too).

// hasClosedCandidate reports whether the top-level literal contains a
// computed-string key, a numeric key, or an inline object-literal spread.
func hasClosedCandidate(o *ast.ObjectLiteral) bool {
	for _, prop := range o.Value {
		switch p := prop.(type) {
		case *ast.SpreadElement:
			if _, ok := p.Expression.(*ast.ObjectLiteral); ok {
				return true
			}
		case *ast.PropertyKeyed:
			if p.Computed {
				if _, ok := stringKey(p.Key); ok {
					return true
				}
			} else if _, numeric := p.Key.(*ast.NumberLiteral); numeric {
				return true
			}
		}
	}
	return false
}

// closedLiteralProps proves an entire object literal is own-data pure JSON
// and returns its final properties with keys in first-appearance order.
// Shorthand properties read a binding and are unproven.
func closedLiteralProps(o *ast.ObjectLiteral) (map[string]any, []string, bool) {
	props := make(map[string]any)
	seen := make(map[string]bool)
	var order []string
	note := func(key string) {
		if !seen[key] {
			seen[key] = true
			order = append(order, key)
		}
	}
	for _, prop := range o.Value {
		switch p := prop.(type) {
		case *ast.SpreadElement:
			inner, ok := p.Expression.(*ast.ObjectLiteral)
			if !ok {
				return nil, nil, false
			}
			innerProps, innerOrder, ok := closedLiteralProps(inner)
			if !ok {
				return nil, nil, false
			}
			for _, key := range innerOrder {
				note(key)
				props[key] = innerProps[key]
			}
		case *ast.PropertyKeyed:
			if p.Kind != ast.PropertyKindValue {
				return nil, nil, false
			}
			var key string
			var ok bool
			if p.Computed {
				key, ok = stringKey(p.Key)
			} else {
				key, ok = staticKey(p.Key)
			}
			if !ok || key == "__proto__" {
				return nil, nil, false
			}
			val, ok := closedLiteralValue(p.Value)
			if !ok {
				return nil, nil, false
			}
			note(key)
			props[key] = val
		default:
			return nil, nil, false
		}
	}
	return props, order, true
}

// closedLiteralValue proves one nested value pure JSON. Object literals
// recurse through closedLiteralProps so nested computed-string, numeric,
// and inline-spread keys count; everything else reuses jsonLiteral, so
// arrays keep their existing treatment and unknowns (identifiers including
// undefined, calls, functions, symbols, BigInt, holes, and spreads) fail.
func closedLiteralValue(e ast.Expression) (any, bool) {
	if o, ok := e.(*ast.ObjectLiteral); ok {
		props, _, proven := closedLiteralProps(o)
		if !proven {
			return nil, false
		}
		return props, true
	}
	return jsonLiteral(e)
}

// hasTopLevelHookOrAccessor reports an accessor property or an actual
// toJSON hook (a method, or a callable-valued data property named toJSON)
// among the literal's own properties, including through inline spreads. A
// plain data property named toJSON with a JSON value is not a hook.
func hasTopLevelHookOrAccessor(o *ast.ObjectLiteral) bool {
	for _, prop := range o.Value {
		switch p := prop.(type) {
		case *ast.SpreadElement:
			if inner, ok := p.Expression.(*ast.ObjectLiteral); ok && hasTopLevelHookOrAccessor(inner) {
				return true
			}
		case *ast.PropertyKeyed:
			if p.Kind == ast.PropertyKindGet || p.Kind == ast.PropertyKindSet {
				return true
			}
			var key string
			var ok bool
			if p.Computed {
				key, ok = stringKey(p.Key)
			} else {
				key, ok = staticKey(p.Key)
			}
			if !ok || key != "toJSON" {
				continue
			}
			if p.Kind == ast.PropertyKindMethod {
				return true
			}
			if p.Kind == ast.PropertyKindValue {
				switch p.Value.(type) {
				case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral, *ast.ClassLiteral:
					return true
				}
			}
		}
	}
	return false
}
