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
// The overlay below may close a shape only when callSite's original loop
// left it ArgDynamic (a literal-string computed key, a numeric key, or an
// inline object-literal spread) AND the entire literal proves to be
// own-data, pure JSON: every
// property is a data property with a resolvable key (stringKey for computed
// string keys, staticKey otherwise, reusing its numeric conversion) and a
// value proven by jsonLiteral (recursing only through nested object
// literals and inline spreads). Every value must prove, including values a
// later property overwrites, so a side-effecting or unknown value anywhere
// keeps the fallback. On any failed proof the overlay contributes no keys
// and no values. Left-to-right order is preserved: later writes overwrite
// earlier ones and keys keep first-appearance order.
//
// Actual or possible toJSON hooks (a method, or a toJSON value that is not
// proven plain JSON) and accessor syntax at the top level (including
// through inline spreads) are never closed and drop all static keys: a hook
// replaces the whole serialization and a getter runs user code that may
// delete sibling keys, so no key can be proven present for unknown-key
// checks. The __proto__ ban is unchanged (validate.go refuses it, and the
// overlay rejects it too).

// closedLiteralProps proves an entire object literal is own-data pure JSON
// and returns its final properties with keys in first-appearance order.
// Shorthand properties read a binding and are unproven.
func closedLiteralProps(o *ast.ObjectLiteral) (map[string]any, []string, bool) {
	acc := &literalAccumulator{props: make(map[string]any)}
	if !acc.fold(o) {
		return nil, nil, false
	}
	return acc.props, acc.order, true
}

// literalAccumulator folds spreads into one shared props map (discarded
// on a failed proof), avoiding per-level map copies.
type literalAccumulator struct {
	props map[string]any
	order []string
}

func (a *literalAccumulator) set(key string, val any) {
	if _, ok := a.props[key]; !ok {
		a.order = append(a.order, key)
	}
	a.props[key] = val
}

func (a *literalAccumulator) fold(o *ast.ObjectLiteral) bool {
	for _, prop := range o.Value {
		switch p := prop.(type) {
		case *ast.SpreadElement:
			inner, ok := p.Expression.(*ast.ObjectLiteral)
			if !ok || !a.fold(inner) {
				return false
			}
		case *ast.PropertyKeyed:
			if p.Kind != ast.PropertyKindValue {
				return false
			}
			var key string
			var ok bool
			if p.Computed {
				key, ok = stringKey(p.Key)
			} else {
				key, ok = staticKey(p.Key)
			}
			if !ok || key == "__proto__" {
				return false
			}
			val, ok := closedLiteralValue(p.Value)
			if !ok {
				return false
			}
			a.set(key, val)
		default:
			return false
		}
	}
	return true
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

// hasTopLevelHookOrAccessor reports an accessor property or an actual or
// possible toJSON hook among the literal's own properties, including
// through inline spreads. A data property named toJSON is a possible hook
// unless its value is proven plain JSON (closedLiteralValue): an
// identifier, shorthand, call, or other unknown value may bind a function.
// A plain JSON value named toJSON is not a hook.
func hasTopLevelHookOrAccessor(o *ast.ObjectLiteral) bool {
	for _, prop := range o.Value {
		switch p := prop.(type) {
		case *ast.SpreadElement:
			if inner, ok := p.Expression.(*ast.ObjectLiteral); ok && hasTopLevelHookOrAccessor(inner) {
				return true
			}
		case *ast.PropertyShort:
			if p.Name.Name.String() == "toJSON" {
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
				if _, proven := closedLiteralValue(p.Value); !proven {
					return true
				}
			}
		}
	}
	return false
}
