package toolgen

import (
	"fmt"
	"go/ast"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type shapeCandidate struct {
	name             string
	tagged, optional bool
	omitEmpty        bool
	stringOption     bool
	depth            int
	index            []int
	expr             ast.Expr
	file             *shapeFile
}

// Match encoding/json's dominance rule: nearest depth wins, then a single
// explicitly tagged field wins. An equal-depth tie would silently drop keys in
// JSON; generation rejects it so documentation cannot conceal that ambiguity.
func (x *shapeExtractor) fields(s *ast.StructType, file *shapeFile) []shapeField {
	var candidates []shapeCandidate
	x.collectFields(s, file, nil, false, map[string]bool{}, &candidates)
	groups := map[string][]shapeCandidate{}
	for _, c := range candidates {
		groups[c.name] = append(groups[c.name], c)
	}
	var selected []shapeCandidate
	var keys []string
	for name := range groups {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		group := groups[name]
		min := group[0].depth
		for _, c := range group {
			if c.depth < min {
				min = c.depth
			}
		}
		var nearest, tagged []shapeCandidate
		for _, c := range group {
			if c.depth == min {
				nearest = append(nearest, c)
				if c.tagged {
					tagged = append(tagged, c)
				}
			}
		}
		if len(tagged) > 0 {
			nearest = tagged
		}
		if len(nearest) != 1 {
			panic(fmt.Errorf("equal-depth JSON field-name conflict for %q", name))
		}
		selected = append(selected, nearest[0])
	}
	sort.Slice(selected, func(i, j int) bool {
		a, b := selected[i].index, selected[j].index
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
	var fields []shapeField
	for _, c := range selected {
		if x.loader.requireJSONTags && !c.tagged {
			panic(fmt.Errorf("field %q has no explicit JSON tag", c.name))
		}
		t := x.typ(c.expr, c.file)
		if c.stringOption {
			// encoding/json applies ,string only to primitive bool, number and
			// string kinds (and pointers to them); it ignores the option on objects.
			base := nonnull(t)
			if base.kind == "atom" && (base.text == "string" || base.text == "number" || base.text == "boolean") {
				wasNullable := t.kind == "nullable"
				t = atom("string")
				if wasNullable {
					t = nullable(t)
				}
			}
		}
		if c.omitEmpty {
			// Omission excludes only a nil outer value. A non-nil pointer to
			// a nil referent remains present and still encodes as JSON null.
			t = nonnull(t)
		}
		fields = append(fields, shapeField{c.name, c.optional, t})
	}
	return fields
}

func (x *shapeExtractor) collectFields(s *ast.StructType, file *shapeFile, index []int, inheritedOptional bool, seen map[string]bool, result *[]shapeCandidate) {
	for i, f := range s.Fields.List {
		fieldIndex := append(append([]int{}, index...), i)
		tag := ""
		if f.Tag != nil {
			value, err := strconv.Unquote(f.Tag.Value)
			if err != nil {
				panic(err)
			}
			tag = reflect.StructTag(value).Get("json")
		}
		if tag == "-" {
			continue
		}
		options := strings.Split(tag, ",")
		jsonName := options[0]
		if !validJSONName(jsonName) {
			jsonName = ""
		}
		tagged := jsonName != ""
		omitEmpty, stringOption := false, false
		for _, option := range options[1:] {
			omitEmpty = omitEmpty || option == "omitempty"
			stringOption = stringOption || option == "string"
		}
		names := f.Names
		if len(names) == 0 {
			embedded := f.Type
			ptr := false
			if p, ok := embedded.(*ast.StarExpr); ok {
				embedded, ptr = p.X, true
			}
			name := embeddedName(embedded)
			underlying, embeddedFile := x.underlying(embedded, file, map[string]bool{})
			structure, isStruct := underlying.(*ast.StructType)
			if !ast.IsExported(name) && !isStruct {
				continue
			}
			if !tagged && isStruct {
				key := ""
				if d := x.reference(embedded, file); d != nil {
					key = d.id()
				}
				if key != "" && seen[key] {
					continue
				}
				if key != "" {
					seen[key] = true
				}
				// A nil anonymous pointer emits no promoted keys, regardless
				// of whether the pointer itself has an omitempty option.
				x.collectFields(structure, embeddedFile, fieldIndex, inheritedOptional || ptr, seen, result)
				delete(seen, key)
				continue
			}
			names = []*ast.Ident{ast.NewIdent(name)}
		}
		for j, name := range names {
			if len(f.Names) > 0 && !name.IsExported() {
				continue
			}
			nameText := jsonName
			if nameText == "" {
				nameText = name.Name
			}
			*result = append(*result, shapeCandidate{
				name: nameText, tagged: tagged, optional: inheritedOptional || omitEmpty, omitEmpty: omitEmpty, stringOption: stringOption,
				depth: len(index), index: append(append([]int{}, fieldIndex...), j), expr: f.Type, file: file,
			})
		}
	}
}

func embeddedName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.IndexExpr, *ast.IndexListExpr:
		panic("generic embedded Go type is unsupported")
	default:
		panic(fmt.Errorf("unsupported embedded Go type %T", e))
	}
}

func validJSONName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", c) {
			return false
		}
	}
	return true
}
