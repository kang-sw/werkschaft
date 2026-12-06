package toolgen

import "go/ast"

type marshalCandidate struct {
	depth int
	valid bool
}

func (x *shapeExtractor) hasMarshalMethod(d *shapeDecl, name string) bool {
	candidates := x.marshalCandidates(d, name, 0, map[string]bool{})
	if len(candidates) == 0 {
		return false
	}
	min, count, valid := candidates[0].depth, 0, false
	for _, c := range candidates {
		if c.depth < min {
			min = c.depth
		}
	}
	for _, c := range candidates {
		if c.depth == min {
			count++
			valid = c.valid
		}
	}
	return count == 1 && valid
}

// Anonymous fields promote marshal methods even when tagged json:"-". A direct
// method or field shadows a promoted one; equal-depth promoted methods conflict.
// Pointer receivers deliberately get the same fallback as value receivers, as
// required by the return-shape contract, without relying on addressability.
func (x *shapeExtractor) marshalCandidates(d *shapeDecl, name string, depth int, seen map[string]bool) []marshalCandidate {
	if seen[d.id()] {
		return nil
	}
	seen[d.id()] = true
	defer delete(seen, d.id())
	if valid, exists := d.file.pkg.methods[d.spec.Name.Name][name]; exists {
		return []marshalCandidate{{depth, valid}}
	}
	if d.spec.Assign.IsValid() {
		if target := x.reference(d.spec.Type, d.file); target != nil {
			return x.marshalCandidates(target, name, depth, seen)
		}
		return x.externalMarshalCandidates(d.spec.Type, d.file, name, depth)
	}
	e, file := x.underlying(d.spec.Type, d.file, map[string]bool{d.id(): true})
	s, ok := e.(*ast.StructType)
	if !ok {
		return nil
	}
	for _, f := range s.Fields.List {
		for _, id := range f.Names {
			if id.Name == name {
				return []marshalCandidate{{depth, false}}
			}
		}
	}
	var candidates []marshalCandidate
	for _, f := range s.Fields.List {
		if len(f.Names) > 0 {
			continue
		}
		e := f.Type
		if p, ok := e.(*ast.StarExpr); ok {
			e = p.X
		}
		if embeddedName(e) == name {
			candidates = append(candidates, marshalCandidate{depth, false})
			continue
		}
		if target := x.reference(e, file); target != nil {
			candidates = append(candidates, x.marshalCandidates(target, name, depth+1, seen)...)
		} else {
			candidates = append(candidates, x.externalMarshalCandidates(e, file, name, depth+1)...)
		}
	}
	return candidates
}

func (x *shapeExtractor) externalMarshalCandidates(e ast.Expr, file *shapeFile, method string, depth int) []marshalCandidate {
	s, ok := e.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	id, ok := s.X.(*ast.Ident)
	if !ok {
		return nil
	}
	switch file.imports[id.Name] + "." + s.Sel.Name {
	case "time.Time":
		return []marshalCandidate{{depth, true}}
	case "encoding/json.RawMessage":
		if method == "MarshalJSON" {
			return []marshalCandidate{{depth, true}}
		}
	}
	return nil
}
