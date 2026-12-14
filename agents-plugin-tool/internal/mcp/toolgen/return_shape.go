package toolgen

import (
	"fmt"
	"go/ast"
	"go/format"
	goparser "go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var goBindingPattern = regexp.MustCompile(`^([A-Za-z_][A-Za-z_0-9]*)\.([A-Za-z_][A-Za-z_0-9]*)(?:(\[\])(?:[ \t]*\|[ \t]*(null))?)?$`)

// All caches belong to one GenerateDir invocation: a subsequent generation must
// observe source edits, and source discovery never invokes a compiler or importer.
type shapeLoader struct {
	root, module    string
	packages        map[string]*shapePackage
	requireJSONTags bool
}

type shapePackage struct {
	path    string
	types   map[string][]*shapeDecl
	methods map[string]map[string]bool
}

type shapeFile struct {
	pkg     *shapePackage
	imports map[string]string
}

type shapeDecl struct {
	file *shapeFile
	spec *ast.TypeSpec
}

func (d *shapeDecl) id() string { return d.file.pkg.path + "." + d.spec.Name.Name }

// shapeType holds references structurally, rather than replacing substrings in
// rendered text (a JSON field name is arbitrary text and can resemble a type).
type shapeType struct {
	kind   string
	text   string
	ref    *shapeDecl
	args   []*shapeType
	fields []shapeField
}

type shapeField struct {
	name     string
	optional bool
	typ      *shapeType
}

type shapeExtractor struct {
	loader *shapeLoader
	defs   map[string]*shapeType
	decls  map[string]*shapeDecl
	active map[string]bool
}

func newShapeLoader(dir string) (*shapeLoader, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for {
		b, err := os.ReadFile(filepath.Join(root, "go.mod"))
		if err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				f := strings.Fields(line)
				if len(f) >= 2 && f[0] == "module" {
					module := strings.Trim(f[1], `"`)
					return &shapeLoader{root: root, module: module, packages: map[string]*shapePackage{}}, nil
				}
			}
			return nil, fmt.Errorf("go.mod has no module directive")
		}
		if !os.IsNotExist(err) {
			return nil, err
		}
		parent := filepath.Dir(root)
		if parent == root {
			return nil, fmt.Errorf("cannot find module root above %s", dir)
		}
		root = parent
	}
}

func (l *shapeLoader) internal(pkg string) bool {
	return strings.HasPrefix(pkg, l.module+"/internal/")
}

func (l *shapeLoader) load(pkg string) *shapePackage {
	if p := l.packages[pkg]; p != nil {
		return p
	}
	if !l.internal(pkg) || path.Clean(pkg) != pkg {
		panic(fmt.Errorf("package %q is not a module internal package", pkg))
	}
	dir := filepath.Join(l.root, filepath.FromSlash(strings.TrimPrefix(pkg, l.module+"/")))
	entries, err := os.ReadDir(dir)
	if err != nil {
		panic(err)
	}
	p := &shapePackage{path: pkg, types: map[string][]*shapeDecl{}, methods: map[string]map[string]bool{}}
	l.packages[pkg] = p
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		// Read every platform's declarations so output is host-independent. A
		// referenced type with divergent platform definitions fails explicitly.
		f, err := goparser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, goparser.SkipObjectResolution)
		if err != nil {
			panic(err)
		}
		file := &shapeFile{pkg: p, imports: map[string]string{}}
		for _, im := range f.Imports {
			ip, err := strconv.Unquote(im.Path.Value)
			if err != nil {
				panic(err)
			}
			alias := path.Base(ip)
			if im.Name != nil {
				alias = im.Name.Name
			}
			file.imports[alias] = ip
		}
		for _, decl := range f.Decls {
			switch decl := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range decl.Specs {
					if spec, ok := spec.(*ast.TypeSpec); ok {
						p.types[spec.Name.Name] = append(p.types[spec.Name.Name], &shapeDecl{file, spec})
					}
				}
			case *ast.FuncDecl:
				if decl.Recv == nil || len(decl.Recv.List) != 1 || (decl.Name.Name != "MarshalJSON" && decl.Name.Name != "MarshalText") {
					continue
				}
				recv := decl.Recv.List[0].Type
				if ptr, ok := recv.(*ast.StarExpr); ok {
					recv = ptr.X
				}
				if id, ok := recv.(*ast.Ident); ok {
					if p.methods[id.Name] == nil {
						p.methods[id.Name] = map[string]bool{}
					}
					p.methods[id.Name][decl.Name.Name] = marshalSignature(decl.Type)
				}
			}
		}
	}
	return p
}

func marshalSignature(f *ast.FuncType) bool {
	if f.Params != nil && len(f.Params.List) != 0 || f.Results == nil || len(f.Results.List) != 2 {
		return false
	}
	a, ok := f.Results.List[0].Type.(*ast.ArrayType)
	if !ok || a.Len != nil {
		return false
	}
	b, ok := a.Elt.(*ast.Ident)
	e, okError := f.Results.List[1].Type.(*ast.Ident)
	return ok && (b.Name == "byte" || b.Name == "uint8") && okError && e.Name == "error"
}

func (l *shapeLoader) lookup(pkg, name string) *shapeDecl {
	list := l.load(pkg).types[name]
	if len(list) == 0 {
		panic(fmt.Errorf("unresolved Go type %s.%s", pkg, name))
	}
	if len(list) > 1 {
		// Identical platform declarations are harmless. Compare imports too:
		// the same selector can name different types in different files.
		key := declarationKey(list[0])
		for _, d := range list[1:] {
			if declarationKey(d) != key {
				panic(fmt.Errorf("ambiguous platform declarations for %s.%s", pkg, name))
			}
		}
	}
	d := list[0]
	if d.spec.TypeParams != nil && len(d.spec.TypeParams.List) > 0 {
		panic(fmt.Errorf("generic Go type %s is unsupported", d.id()))
	}
	return d
}

func declarationKey(d *shapeDecl) string {
	var b strings.Builder
	if err := format.Node(&b, token.NewFileSet(), d.spec); err != nil {
		panic(err)
	}
	var imports []string
	ast.Inspect(d.spec, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				imports = append(imports, id.Name+"="+d.file.imports[id.Name])
			}
		}
		return true
	})
	sort.Strings(imports)
	return b.String() + strings.Join(imports, "\n")
}

func (l *shapeLoader) extract(binding string) (string, error) {
	full, _, err := l.extractShapes(binding, false)
	return full, err
}

func (l *shapeLoader) extractShallow(binding string) (string, error) {
	_, shallow, err := l.extractShapes(binding, true)
	return shallow, err
}

func (l *shapeLoader) extractShapes(binding string, needShallow bool) (result string, shallow string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
			result = ""
			shallow = ""
		}
	}()
	m := goBindingPattern.FindStringSubmatch(binding)
	if m == nil {
		return "", "", fmt.Errorf("invalid Go binding %q", binding)
	}
	x := &shapeExtractor{l, map[string]*shapeType{}, map[string]*shapeDecl{}, map[string]bool{}}
	root := nonnull(x.named(l.lookup(l.module+"/internal/"+m[1], m[2])))
	if m[3] != "" {
		root = &shapeType{kind: "array", args: []*shapeType{root}}
	}
	if m[4] != "" {
		root = nullable(root)
	}
	names := map[string]string{}
	counts := map[string]int{}
	for _, d := range x.decls {
		counts[d.spec.Name.Name]++
	}
	var ids []string
	for id, d := range x.decls {
		name := d.spec.Name.Name
		if counts[name] > 1 {
			name = path.Base(d.file.pkg.path) + "." + name
		}
		names[id] = name
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if names[ids[i]] == names[ids[j]] {
			return ids[i] < ids[j]
		}
		return names[ids[i]] < names[ids[j]]
	})
	rootDefinition := root
	for rootDefinition.kind == "array" || rootDefinition.kind == "nullable" {
		rootDefinition = rootDefinition.args[0]
	}
	if rootDefinition.kind == "ref" {
		id := rootDefinition.ref.id()
		for i := range ids {
			if ids[i] == id {
				copy(ids[1:i+1], ids[:i])
				ids[0] = id
				break
			}
		}
	}
	var b strings.Builder
	b.WriteString(renderShape(root, names))
	for _, id := range ids {
		b.WriteString("\n\n")
		name := names[id]
		body := renderShape(x.defs[id], names)
		if i := strings.IndexByte(name, '.'); i >= 0 {
			fmt.Fprintf(&b, "namespace %s { export type %s = %s; }", name[:i], name[i+1:], body)
		} else {
			fmt.Fprintf(&b, "type %s = %s;", name, body)
		}
	}
	if needShallow {
		shallow = renderShallowShape(root, x.defs)
	}
	return b.String(), shallow, nil
}

func atom(s string) *shapeType { return &shapeType{kind: "atom", text: s} }

func nullable(t *shapeType) *shapeType {
	if t.kind == "atom" && t.text == "unknown" {
		return t
	}
	// Keep each Go nil boundary until field omission has removed the outer
	// one. A non-nil pointer can still refer to a nil slice, map or pointer.
	return &shapeType{kind: "nullable", args: []*shapeType{t}}
}

func nonnull(t *shapeType) *shapeType {
	if t.kind == "nullable" {
		return t.args[0]
	}
	return t
}

func (x *shapeExtractor) named(d *shapeDecl) *shapeType {
	if t := x.special(d.file.pkg.path, d.spec.Name.Name); t != nil {
		return t
	}
	if x.hasMarshalMethod(d, "MarshalJSON") {
		return atom("unknown")
	}
	if x.hasMarshalMethod(d, "MarshalText") {
		return atom("string")
	}
	if _, ok := x.defs[d.id()]; ok {
		return &shapeType{kind: "ref", ref: d}
	}
	if x.active[d.id()] {
		panic(fmt.Errorf("non-struct type cycle at %s", d.id()))
	}
	x.active[d.id()] = true
	defer delete(x.active, d.id())
	if d.spec.Assign.IsValid() {
		return x.typ(d.spec.Type, d.file)
	}
	underlying, file := x.underlying(d.spec.Type, d.file, map[string]bool{d.id(): true})
	if s, ok := underlying.(*ast.StructType); ok {
		body := &shapeType{kind: "object"}
		x.defs[d.id()], x.decls[d.id()] = body, d
		body.fields = x.fields(s, file)
		return &shapeType{kind: "ref", ref: d}
	}
	return x.typ(d.spec.Type, d.file)
}

func (x *shapeExtractor) reference(e ast.Expr, file *shapeFile) *shapeDecl {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return x.reference(e.X, file)
	case *ast.Ident:
		if len(file.pkg.types[e.Name]) > 0 {
			return x.loader.lookup(file.pkg.path, e.Name)
		}
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			pkg := file.imports[id.Name]
			if x.loader.internal(pkg) {
				return x.loader.lookup(pkg, e.Sel.Name)
			}
		}
	}
	return nil
}

func (x *shapeExtractor) underlying(e ast.Expr, file *shapeFile, seen map[string]bool) (ast.Expr, *shapeFile) {
	if p, ok := e.(*ast.ParenExpr); ok {
		return x.underlying(p.X, file, seen)
	}
	if d := x.reference(e, file); d != nil {
		if seen[d.id()] {
			panic(fmt.Errorf("Go type cycle at %s", d.id()))
		}
		seen[d.id()] = true
		defer delete(seen, d.id())
		return x.underlying(d.spec.Type, d.file, seen)
	}
	return e, file
}

func (x *shapeExtractor) special(pkg, name string) *shapeType {
	switch pkg + "." + name {
	case "time.Time":
		return atom("string")
	case "time.Duration":
		return atom("number")
	case "encoding/json.RawMessage":
		return atom("unknown")
	}
	return nil
}

func (x *shapeExtractor) typ(e ast.Expr, file *shapeFile) *shapeType {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return x.typ(e.X, file)
	case *ast.Ident:
		if d := x.reference(e, file); d != nil {
			return x.named(d)
		}
		switch e.Name {
		case "string":
			return atom("string")
		case "bool":
			return atom("boolean")
		case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "byte", "rune", "float32", "float64":
			return atom("number")
		case "any", "error":
			return atom("unknown")
		default:
			panic(fmt.Errorf("unresolved Go type %s.%s", file.pkg.path, e.Name))
		}
	case *ast.SelectorExpr:
		id, ok := e.X.(*ast.Ident)
		if !ok || file.imports[id.Name] == "" {
			panic(fmt.Errorf("unresolved Go selector"))
		}
		pkg := file.imports[id.Name]
		if t := x.special(pkg, e.Sel.Name); t != nil {
			return t
		}
		if !x.loader.internal(pkg) {
			return atom("unknown")
		}
		return x.named(x.loader.lookup(pkg, e.Sel.Name))
	case *ast.StarExpr:
		return nullable(x.typ(e.X, file))
	case *ast.ArrayType:
		var t *shapeType
		if e.Len == nil && x.byteElement(e.Elt, file) {
			t = atom("string")
		} else {
			t = &shapeType{kind: "array", args: []*shapeType{x.typ(e.Elt, file)}}
		}
		if e.Len == nil {
			return nullable(t)
		}
		return t
	case *ast.MapType:
		return nullable(&shapeType{kind: "map", args: []*shapeType{x.typ(e.Value, file)}})
	case *ast.InterfaceType:
		return atom("unknown")
	case *ast.StructType:
		return &shapeType{kind: "object", fields: x.fields(e, file)}
	case *ast.IndexExpr, *ast.IndexListExpr:
		panic(fmt.Errorf("generic Go type instantiation is unsupported"))
	default:
		panic(fmt.Errorf("unsupported Go return shape syntax %T", e))
	}
}

func (x *shapeExtractor) byteElement(e ast.Expr, file *shapeFile) bool {
	if d := x.reference(e, file); d != nil {
		if len(d.file.pkg.methods[d.spec.Name.Name]) > 0 {
			return false
		}
	}
	e, _ = x.underlying(e, file, map[string]bool{})
	id, ok := e.(*ast.Ident)
	return ok && (id.Name == "byte" || id.Name == "uint8")
}

func renderShape(t *shapeType, names map[string]string) string {
	switch t.kind {
	case "atom":
		return t.text
	case "ref":
		return names[t.ref.id()]
	case "nullable":
		inner := t.args[0]
		for inner.kind == "nullable" {
			inner = inner.args[0]
		}
		return renderShape(inner, names) + " | null"
	case "array":
		s := renderShape(t.args[0], names)
		if t.args[0].kind == "nullable" {
			s = "(" + s + ")"
		}
		return s + "[]"
	case "map":
		return "Record<string, " + renderShape(t.args[0], names) + ">"
	case "object":
		if len(t.fields) == 0 {
			return "{}"
		}
		var parts []string
		for _, f := range t.fields {
			name := f.name
			if !tsPropertyPattern.MatchString(name) {
				name = strconv.Quote(name)
			}
			if f.optional {
				name += "?"
			}
			parts = append(parts, name+": "+renderShape(f.typ, names)+";")
		}
		return "{ " + strings.Join(parts, " ") + " }"
	default:
		panic("unknown shape node " + t.kind)
	}
}

var tsPropertyPattern = regexp.MustCompile(`^[A-Za-z_$][A-Za-z_$0-9]*$`)

func unwrapNullable(t *shapeType) (*shapeType, bool) {
	isNull := false
	for t.kind == "nullable" {
		isNull = true
		t = t.args[0]
	}
	return t, isNull
}

// renderShallowShape renders an anonymous 1-level inline TypeScript type from an
// extracted @returnsGo root without emitting named type or namespace declarations.
func renderShallowShape(t *shapeType, defs map[string]*shapeType) string {
	switch t.kind {
	case "nullable":
		inner, _ := unwrapNullable(t)
		s := renderShallowShape(inner, defs)
		if s == "unknown" {
			return "unknown"
		}
		return s + " | null"
	case "array":
		inner, elemNull := unwrapNullable(t.args[0])
		var elem string
		switch inner.kind {
		case "ref":
			elem = renderShallowObject(defs[inner.ref.id()])
		case "object":
			elem = renderShallowObject(inner)
		case "atom":
			elem = inner.text
		default:
			return "unknown[]"
		}
		if elemNull && elem != "unknown" {
			return "(" + elem + " | null)[]"
		}
		return elem + "[]"
	case "ref":
		return renderShallowObject(defs[t.ref.id()])
	case "object":
		return renderShallowObject(t)
	case "atom":
		return t.text
	case "map":
		return "Record<string, unknown>"
	default:
		panic("unknown shape node " + t.kind)
	}
}

func renderShallowObject(t *shapeType) string {
	if t == nil || len(t.fields) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(t.fields))
	for _, f := range t.fields {
		name := f.name
		if !tsPropertyPattern.MatchString(name) {
			name = strconv.Quote(name)
		}
		if f.optional {
			name += "?"
		}
		parts = append(parts, name+": "+renderShallowField(f.typ))
	}
	return "{ " + strings.Join(parts, "; ") + " }"
}

func renderShallowField(t *shapeType) string {
	base, isNull := unwrapNullable(t)
	var rendered string
	switch base.kind {
	case "atom":
		rendered = base.text
	case "ref", "object", "map":
		rendered = "Record<string, unknown>"
	case "array":
		elemBase, elemNull := unwrapNullable(base.args[0])
		if elemBase.kind == "atom" {
			if elemNull && elemBase.text != "unknown" {
				rendered = "(" + elemBase.text + " | null)[]"
			} else {
				rendered = elemBase.text + "[]"
			}
		} else {
			rendered = "unknown[]"
		}
	default:
		panic("unknown shape node " + base.kind)
	}
	if isNull && rendered != "unknown" {
		return rendered + " | null"
	}
	return rendered
}
