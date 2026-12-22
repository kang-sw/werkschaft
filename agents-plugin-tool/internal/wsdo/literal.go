package wsdo

import (
	"math"

	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/ftoa"
	"github.com/dop251/goja/token"
)

// Proof-based own-data JSON shape inference for ws tool call arguments.
//
// The runtime serializes the argument object with JSON.stringify before
// validation (run.go stringify), so preflight must reason about the
// *serialized* shape, not raw JavaScript own properties: properties whose
// values serialize to undefined (functions, symbols, undefined) are omitted,
// hooks (toJSON) replace the value wholesale, and getters run user code.
//
// An object is only provably closed (ArgObjectLiteral) when every final
// serialized key is proven included with no dynamic event (unproven spread,
// non-literal computed key, accessor, __proto__ setter, or toJSON hook).
// Anything whose serialized presence cannot be proven without evaluating
// JavaScript stays dynamic: the key is excluded from StaticKeys so it cannot
// newly refuse a valid script at runtime (for example a computed "unused"
// key whose value turns out undefined is omitted by serialization), while
// later final proven writes on a dynamic object remain statically checked.
//
// Intrinsics are frozen by harden (run.go), so a fresh object literal's
// prototype cannot gain setters/getters for ordinary keys; the only
// prototype setter reachable from literal syntax is __proto__, which the
// sandbox already bans and which this analysis also treats as a dynamic
// event. No JavaScript is evaluated here: only AST node kinds are inspected.

type litClass int

const (
	litUnknown  litClass = iota // Serialized presence/value cannot be proven.
	litIncluded                 // Definitely present after serialization.
	litOmitted                  // Definitely omitted by serialization (function/class literal values).
)

type litEntry struct {
	class litClass
	value any // Exact serialized value when exact is true.
	exact bool
}

// objectShape is the final left-to-right state of one object literal.
type objectShape struct {
	entries     map[string]litEntry
	seen        map[string]bool
	order       []string // First resolved appearance of each key.
	hasSpread   bool
	hasComputed bool
	dynamic     bool // A permanent dynamic event occurred; the shape can never be closed.
	hook        bool // An unproven toJSON write may transform serialization wholesale.
}

func newObjectShape() *objectShape {
	return &objectShape{entries: make(map[string]litEntry), seen: make(map[string]bool)}
}

func (s *objectShape) noteSeen(key string) {
	if !s.seen[key] {
		s.seen[key] = true
		s.order = append(s.order, key)
	}
}

// clearAll records an event that may overwrite any key (or transform the
// whole serialization), so no earlier write remains final.
func (s *objectShape) clearAll() {
	s.entries = make(map[string]litEntry)
	s.dynamic = true
}

// closed reports whether the exact serialized key set is proven.
func (s *objectShape) closed() bool {
	if s.dynamic {
		return false
	}
	for _, e := range s.entries {
		if e.class != litIncluded {
			return false
		}
	}
	return true
}

// keys returns final proven-included keys in first-appearance order.
func (s *objectShape) keys() []string {
	var out []string
	for _, k := range s.order {
		if e, ok := s.entries[k]; ok && e.class == litIncluded {
			out = append(out, k)
		}
	}
	return out
}

// literalProps returns exact serialized values for final proven keys.
func (s *objectShape) literalProps() map[string]any {
	var out map[string]any
	for _, k := range s.order {
		if e, ok := s.entries[k]; ok && e.class == litIncluded && e.exact {
			if out == nil {
				out = make(map[string]any)
			}
			out[k] = e.value
		}
	}
	return out
}

func analyzeObjectLiteral(o *ast.ObjectLiteral) *objectShape {
	s := newObjectShape()
	for _, prop := range o.Value {
		switch p := prop.(type) {
		case *ast.SpreadElement:
			s.hasSpread = true
			inner, ok := closedSpreadShape(p.Expression)
			if !ok {
				s.clearAll()
				continue
			}
			for _, k := range inner.keys() {
				s.noteSeen(k)
				s.entries[k] = inner.entries[k]
			}
		case *ast.PropertyShort:
			key := p.Name.Name.String()
			if key == "__proto__" {
				s.clearAll()
				continue
			}
			s.noteSeen(key)
			// Shorthand reads a binding; its serialized presence is unknown
			// (this includes a shadowable `undefined` binding).
			s.entries[key] = litEntry{class: litUnknown}
		case *ast.PropertyKeyed:
			if p.Computed {
				s.hasComputed = true
			}
			key, resolved := resolvePropKey(p)
			if !resolved || key == "__proto__" {
				// An unproven computed key may resolve to any key
				// (including the __proto__ prototype setter) and may
				// have side effects; __proto__ syntax stays banned.
				s.clearAll()
				continue
			}
			s.noteSeen(key)
			switch p.Kind {
			case ast.PropertyKindValue:
				e := classifyValue(p.Value)
				s.entries[key] = e
				if key == "toJSON" && e.class != litIncluded {
					// A callable or unproven toJSON transforms the
					// whole serialization at stringify time.
					s.hook = true
					s.clearAll()
				}
			case ast.PropertyKindMethod:
				s.entries[key] = litEntry{class: litOmitted}
				s.dynamic = true
				if key == "toJSON" {
					s.hook = true
					s.clearAll()
				}
			default: // PropertyKindGet / PropertyKindSet: accessors run user code.
				s.entries[key] = litEntry{class: litUnknown}
				s.dynamic = true
				if key == "toJSON" {
					s.hook = true
					s.clearAll()
				}
			}
		default:
			s.clearAll()
		}
	}
	return s
}

// closedSpreadShape splices only an inline object literal whose complete
// serialized shape is proven: no dynamic event and every final key proven
// included. Anything else makes the spread a dynamic event at the outer level.
func closedSpreadShape(e ast.Expression) (*objectShape, bool) {
	o, ok := e.(*ast.ObjectLiteral)
	if !ok {
		return nil, false
	}
	inner := analyzeObjectLiteral(o)
	if !inner.closed() {
		return nil, false
	}
	return inner, true
}

// resolvePropKey resolves exactly the key forms provable without evaluation:
// non-computed identifier/string/numeric keys, and computed literal string
// keys (string literal or substitution-free template literal).
func resolvePropKey(p *ast.PropertyKeyed) (string, bool) {
	if p.Computed {
		return stringKey(p.Key)
	}
	return literalPropKey(p.Key)
}

func literalPropKey(e ast.Expression) (string, bool) {
	switch t := e.(type) {
	case *ast.Identifier:
		return t.Name.String(), true
	case *ast.StringLiteral:
		return t.Value.String(), true
	case *ast.NumberLiteral:
		if n, ok := numericLiteral(t); ok {
			return numericKeyString(n), true
		}
	case *ast.UnaryExpression:
		if t.Operator == token.PLUS || t.Operator == token.MINUS {
			if n, ok := t.Operand.(*ast.NumberLiteral); ok {
				if v, ok := numericLiteral(n); ok {
					if t.Operator == token.MINUS {
						v = -v
					}
					return numericKeyString(v), true
				}
			}
		}
	}
	return "", false
}

// numericKeyString is JavaScript's Number::toString property-key conversion
// for a numeric literal value (Goja ftoa standard mode matches it, including
// -0 -> "0" and infinities).
func numericKeyString(n float64) string {
	switch {
	case math.IsNaN(n):
		return "NaN"
	case math.IsInf(n, 1):
		return "Infinity"
	case math.IsInf(n, -1):
		return "-Infinity"
	case n == 0:
		return "0"
	}
	return string(ftoa.FToStr(n, ftoa.ModeStandard, 0, nil))
}

// classifyValue proves serialized presence (and, when exact, the exact JSON
// value) of one property value without evaluating it. Only function/class
// literals are proven omitted; identifiers (including `undefined`, which a
// script may shadow), calls such as Symbol(), BigInt, and other expressions
// stay unknown so their objects remain dynamic rather than newly refused.
func classifyValue(e ast.Expression) litEntry {
	switch t := e.(type) {
	case *ast.StringLiteral:
		return litEntry{class: litIncluded, value: t.Value.String(), exact: true}
	case *ast.BooleanLiteral:
		return litEntry{class: litIncluded, value: t.Value, exact: true}
	case *ast.NullLiteral:
		return litEntry{class: litIncluded, value: nil, exact: true}
	case *ast.NumberLiteral:
		if n, ok := numericLiteral(t); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return litEntry{class: litIncluded, value: n, exact: true}
		}
	case *ast.UnaryExpression:
		if t.Operator == token.MINUS || t.Operator == token.PLUS {
			if n, ok := t.Operand.(*ast.NumberLiteral); ok {
				if v, ok := numericLiteral(n); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
					if t.Operator == token.MINUS {
						v = -v
					}
					return litEntry{class: litIncluded, value: v, exact: true}
				}
			}
		}
	case *ast.TemplateLiteral:
		if t.Tag == nil && len(t.Expressions) == 0 && len(t.Elements) == 1 && t.Elements[0].Valid {
			return litEntry{class: litIncluded, value: t.Elements[0].Parsed.String(), exact: true}
		}
	case *ast.FunctionLiteral, *ast.ArrowFunctionLiteral, *ast.ClassLiteral:
		return litEntry{class: litOmitted}
	case *ast.ArrayLiteral:
		entry := litEntry{class: litIncluded}
		vals := make([]any, 0, len(t.Value))
		exact := true
		for _, el := range t.Value {
			if el == nil { // Array hole serializes as null.
				vals = append(vals, nil)
				continue
			}
			if _, spread := el.(*ast.SpreadElement); spread {
				exact = false
				continue
			}
			ce := classifyValue(el)
			switch ce.class {
			case litIncluded:
				if ce.exact {
					vals = append(vals, ce.value)
				} else {
					exact = false
				}
			case litOmitted: // Functions serialize as null inside arrays.
				vals = append(vals, nil)
			default:
				exact = false
			}
		}
		if exact {
			entry.value, entry.exact = vals, true
		}
		return entry
	case *ast.ObjectLiteral:
		shape := analyzeObjectLiteral(t)
		if shape.hook {
			return litEntry{class: litUnknown}
		}
		if tj, present := shape.entries["toJSON"]; present && tj.class != litIncluded {
			// An own callable/unproven toJSON may return an omitted value.
			return litEntry{class: litUnknown}
		}
		entry := litEntry{class: litIncluded}
		if !shape.dynamic {
			m := make(map[string]any)
			exact := true
			for k, en := range shape.entries {
				switch en.class {
				case litIncluded:
					if en.exact {
						m[k] = en.value
					} else {
						exact = false
					}
				case litOmitted:
					// Function/class values are omitted from objects.
				default:
					exact = false
				}
			}
			if exact {
				entry.value, entry.exact = m, true
			}
		}
		return entry
	}
	return litEntry{class: litUnknown}
}
