package wstestutil

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
)

type testwaitConstant struct {
	source *testwaitSource
	expr   ast.Expr
	iota   int64
	object *ast.Object
}

type testwaitConstants struct {
	packages map[string][]testwaitConstant
	locals   map[*ast.Object]testwaitConstant
	top      map[*ast.Object]bool
}

func newTestwaitConstants(sources []*testwaitSource) *testwaitConstants {
	c := &testwaitConstants{packages: map[string][]testwaitConstant{}, locals: map[*ast.Object]testwaitConstant{}, top: map[*ast.Object]bool{}}
	for _, source := range sources {
		top := map[*ast.GenDecl]bool{}
		for _, decl := range source.file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok {
				top[gen] = true
			}
		}
		ast.Inspect(source.file, func(n ast.Node) bool {
			gen, ok := n.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				return true
			}
			var previous []ast.Expr
			for i, spec := range gen.Specs {
				value := spec.(*ast.ValueSpec)
				if len(value.Values) > 0 {
					previous = value.Values
				}
				for j, name := range value.Names {
					if name.Name == "_" {
						continue
					}
					var expr ast.Expr
					if j < len(previous) {
						expr = previous[j]
					}
					binding := testwaitConstant{source: source, expr: expr, iota: int64(i), object: name.Obj}
					if top[gen] {
						key := source.pkg + ":" + name.Name
						c.packages[key] = append(c.packages[key], binding)
						c.top[name.Obj] = true
					} else {
						c.locals[name.Obj] = binding
					}
				}
			}
			return true
		})
	}
	return c
}

// This is syntax-only constant arithmetic, not a package type check. In
// particular, production declarations and conflicting platform test constants
// remain unknown; choosing this host's declaration could conceal another OS.
func (c *testwaitConstants) eval(s *testwaitSource, expr ast.Expr, iotaValue int64, active map[string]bool) (value constant.Value) {
	value = constant.MakeUnknown()
	// Invalid constant operations (zero divisor, negative shift) are unresolved.
	defer func() {
		if recover() != nil {
			value = constant.MakeUnknown()
		}
	}()
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.INT || e.Kind == token.FLOAT || e.Kind == token.CHAR {
			return constant.MakeFromLiteral(e.Value, e.Kind, 0)
		}
	case *ast.ParenExpr:
		return c.eval(s, e.X, iotaValue, active)
	case *ast.Ident:
		if e.Name == "iota" && e.Obj == nil {
			return constant.MakeInt64(iotaValue)
		}
		if e.Obj != nil && !c.top[e.Obj] {
			if binding, ok := c.locals[e.Obj]; ok {
				key := fmt.Sprintf("local:%p", binding.object)
				if active[key] {
					return value
				}
				active[key] = true
				defer delete(active, key)
				return c.eval(binding.source, binding.expr, binding.iota, active)
			}
			return value // A variable/parameter shadows a package constant.
		}
		key := s.pkg + ":" + e.Name
		if active[key] {
			return value
		}
		active[key] = true
		defer delete(active, key)
		bindings := c.packages[key]
		for i, binding := range bindings {
			v := c.eval(binding.source, binding.expr, binding.iota, active)
			if v.Kind() == constant.Unknown {
				return constant.MakeUnknown()
			}
			if i == 0 {
				value = v
			} else if !constant.Compare(value, token.EQL, v) {
				return constant.MakeUnknown()
			}
		}
		return value
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok && id.Obj == nil && id.Name == s.timePkg {
			units := map[string]int64{"Nanosecond": 1, "Microsecond": 1_000, "Millisecond": 1_000_000, "Second": 1_000_000_000, "Minute": 60_000_000_000, "Hour": 3_600_000_000_000}
			if unit, ok := units[e.Sel.Name]; ok {
				return constant.MakeInt64(unit)
			}
		}
	case *ast.UnaryExpr:
		v := c.eval(s, e.X, iotaValue, active)
		if v.Kind() != constant.Unknown {
			return constant.UnaryOp(e.Op, v, 0)
		}
	case *ast.BinaryExpr:
		x, y := c.eval(s, e.X, iotaValue, active), c.eval(s, e.Y, iotaValue, active)
		if x.Kind() == constant.Unknown || y.Kind() == constant.Unknown {
			return value
		}
		if e.Op == token.SHL || e.Op == token.SHR {
			shift, ok := constant.Uint64Val(constant.ToInt(y))
			if !ok || shift > 4096 {
				return value
			}
			return constant.Shift(x, e.Op, uint(shift))
		}
		op := e.Op
		if op == token.QUO && x.Kind() == constant.Int && y.Kind() == constant.Int {
			op = token.QUO_ASSIGN
		}
		return constant.BinaryOp(x, op, y)
	case *ast.CallExpr:
		if len(e.Args) != 1 {
			return value
		}
		conversion := false
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Obj == nil && id.Name == s.timePkg && sel.Sel.Name == "Duration" {
				conversion = true
			}
		}
		if id, ok := e.Fun.(*ast.Ident); ok && id.Obj == nil {
			switch id.Name {
			case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "float32", "float64":
				conversion = true
			}
		}
		if conversion {
			return c.eval(s, e.Args[0], iotaValue, active)
		}
	}
	return value
}
