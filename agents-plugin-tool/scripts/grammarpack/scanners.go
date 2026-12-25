package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/format"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// runtimeImport is the only grammar package the code index imports: the
// local runtime module, never the upstream grammars/runtime package.
const runtimeImport = runtimeModulePath

// scannerReg is one generated registration: grammar name and the runtime's
// Register<X>Support function for it.
type scannerReg struct {
	name, fn string
}

var spdxPattern = regexp.MustCompile(`SPDX-License-Identifier:\s*(\S+)`)

// runtimeFile is one zero-tag runtime source with its SPDX header, if any.
type runtimeFile struct {
	path string
	spdx string // "" means the module's own MIT code
	file *ast.File
}

// runtimeSources parses the upstream runtime package files a zero-tag,
// CGO_ENABLED=0 build compiles: a superset of the local runtime module, so the
// audit is at least as strict as one over the code ws-mcp links.
func runtimeSources(runtimeDir string) ([]runtimeFile, error) {
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = "linux", "amd64", false
	ctx.BuildTags, ctx.ToolTags = nil, nil
	pkg, err := ctx.ImportDir(runtimeDir, 0)
	if err != nil {
		return nil, fmt.Errorf("grammar runtime %s: %w", runtimeDir, err)
	}
	if len(pkg.GoFiles) == 0 {
		return nil, fmt.Errorf("grammar runtime %s has no Go files", runtimeDir)
	}
	out := make([]runtimeFile, 0, len(pkg.GoFiles))
	for _, name := range pkg.GoFiles {
		path := filepath.Join(runtimeDir, name)
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		rf := runtimeFile{path: name, file: f}
		for _, group := range f.Comments {
			if group.Pos() >= f.Package {
				break
			}
			if m := spdxPattern.FindStringSubmatch(group.Text()); m != nil {
				rf.spdx = m[1]
				break
			}
		}
		out = append(out, rf)
	}
	return out, nil
}

// runtimeGraph indexes the runtime's package-level declarations so a
// registration's reachable code can be traced back to its source files.
type runtimeGraph struct {
	decls   map[string][]declRef // package-level name -> declarations
	methods map[string][]declRef // receiver type name -> method declarations
	funcs   map[string]*ast.FuncDecl
}

type declRef struct {
	node ast.Node
	file *runtimeFile
}

func newRuntimeGraph(files []runtimeFile) *runtimeGraph {
	g := &runtimeGraph{decls: map[string][]declRef{}, methods: map[string][]declRef{}, funcs: map[string]*ast.FuncDecl{}}
	for i := range files {
		rf := &files[i]
		for _, decl := range rf.file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					if d.Name.Name != "init" {
						g.decls[d.Name.Name] = append(g.decls[d.Name.Name], declRef{d, rf})
						g.funcs[d.Name.Name] = d
					}
					continue
				}
				if recv := receiverName(d.Recv.List[0].Type); recv != "" {
					g.methods[recv] = append(g.methods[recv], declRef{d, rf})
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						g.decls[s.Name.Name] = append(g.decls[s.Name.Name], declRef{s, rf})
					case *ast.ValueSpec:
						for _, id := range s.Names {
							g.decls[id.Name] = append(g.decls[id.Name], declRef{s, rf})
						}
					}
				}
			}
		}
	}
	return g
}

func receiverName(expr ast.Expr) string {
	for {
		switch t := expr.(type) {
		case *ast.StarExpr:
			expr = t.X
		case *ast.IndexExpr:
			expr = t.X
		case *ast.IndexListExpr:
			expr = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}

// reach returns every declaration transitively reachable from root by
// identifier, including all methods of each reached type. Identifier matching
// over-approximates (a local or field may share a package-level name), which
// can only make the audit stricter.
func (g *runtimeGraph) reach(root string) []declRef {
	seen := map[string]bool{}
	var out []declRef
	queue := []string{root}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		refs := append(append([]declRef(nil), g.decls[name]...), g.methods[name]...)
		for _, ref := range refs {
			out = append(out, ref)
			ast.Inspect(ref.node, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && !seen[id.Name] {
					if _, ok := g.decls[id.Name]; ok {
						queue = append(queue, id.Name)
					} else if _, ok := g.methods[id.Name]; ok {
						queue = append(queue, id.Name)
					}
				}
				return true
			})
		}
	}
	return out
}

// scannerRegistrations returns the runtime scanner registration of every
// selected grammar that has one, sorted by name. It reads the runtime's own
// builtin list to find the Register<X>Support functions, requires each to
// register only its own grammar, and rejects any selected registration whose
// reachable code includes a source file without a permissive SPDX header.
func scannerRegistrations(runtimeDir string, selected []string) ([]scannerReg, error) {
	files, err := runtimeSources(runtimeDir)
	if err != nil {
		return nil, err
	}
	g := newRuntimeGraph(files)
	builtin, ok := g.funcs["RegisterBuiltinScanners"]
	if !ok || builtin.Body == nil {
		return nil, errors.New("grammar runtime lacks RegisterBuiltinScanners")
	}
	byName := map[string]string{}
	for _, stmt := range builtin.Body.List {
		fn, err := calledIdent(stmt)
		if err != nil {
			return nil, fmt.Errorf("RegisterBuiltinScanners: %w", err)
		}
		decl, ok := g.funcs[fn]
		if !ok {
			return nil, fmt.Errorf("RegisterBuiltinScanners calls %s, which a zero-tag build lacks", fn)
		}
		name, err := registeredGrammar(decl)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fn, err)
		}
		if prev, dup := byName[name]; dup {
			return nil, fmt.Errorf("%s and %s both register %s", prev, fn, name)
		}
		byName[name] = fn
	}
	var out []scannerReg
	var errs []error
	for _, name := range selected {
		fn, ok := byName[name]
		if !ok {
			continue
		}
		for _, ref := range g.reach(fn) {
			if ref.file.spdx != "" {
				if _, ok := permissiveLicenses[ref.file.spdx]; !ok {
					errs = append(errs, fmt.Errorf("%s: %s reaches %s (SPDX %s)", name, fn, ref.file.path, ref.file.spdx))
					break
				}
			}
		}
		out = append(out, scannerReg{name: name, fn: fn})
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("scanner registration audit failed:\n%w", err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

func calledIdent(stmt ast.Stmt) (string, error) {
	es, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return "", errors.New("non-call statement")
	}
	call, ok := es.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", errors.New("unexpected statement shape")
	}
	id, ok := call.Fun.(*ast.Ident)
	if !ok || !strings.HasPrefix(id.Name, "Register") || !strings.HasSuffix(id.Name, "Support") {
		return "", errors.New("call is not a Register<X>Support function")
	}
	return id.Name, nil
}

// registeredGrammar requires decl to be a plain list of
// RegisterExternalScanner / RegisterExternalLexStates calls for one grammar,
// starting with the scanner, and returns that grammar's name.
func registeredGrammar(decl *ast.FuncDecl) (string, error) {
	if decl.Body == nil || len(decl.Body.List) == 0 || decl.Type.Params.NumFields() != 0 {
		return "", errors.New("unexpected registration shape")
	}
	name := ""
	for i, stmt := range decl.Body.List {
		es, ok := stmt.(*ast.ExprStmt)
		if !ok {
			return "", errors.New("non-call statement")
		}
		call, ok := es.X.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return "", errors.New("unexpected call shape")
		}
		fn, ok := call.Fun.(*ast.Ident)
		if !ok || (fn.Name != "RegisterExternalScanner" && fn.Name != "RegisterExternalLexStates") || (i == 0) != (fn.Name == "RegisterExternalScanner") {
			return "", errors.New("unexpected registration call")
		}
		arg, ok := stringLit(call.Args[0])
		if !ok || !grammarNamePattern.MatchString(arg) || (name != "" && arg != name) {
			return "", errors.New("registration names more than one grammar")
		}
		name = arg
	}
	return name, nil
}

// writeScanners renders grammar_scanners_gen.go: one direct call per selected
// grammar with runtime scanner support, and nothing for any other grammar.
func writeScanners(p *pack) ([]byte, error) {
	var b strings.Builder
	b.WriteString("// Code generated by scripts/grammarpack; DO NOT EDIT.\n\npackage wscodeindex\n\n")
	fmt.Fprintf(&b, "import grammarruntime %q\n\n", runtimeImport)
	fmt.Fprintf(&b, "// grammarScannerNames lists the %s grammars whose external scanners\n", packSetName(len(p.names)))
	b.WriteString("// registerGrammarScanners attaches, sorted by name.\n")
	b.WriteString("var grammarScannerNames = []string{\n")
	for _, s := range p.scanners {
		fmt.Fprintf(&b, "\t%q,\n", s.name)
	}
	b.WriteString("}\n\n")
	b.WriteString("// registerGrammarScanners registers the external scanners of the selected\n")
	b.WriteString("// grammars only. It must run once before any LoadLanguage, because the\n")
	b.WriteString("// runtime's registries are unsynchronized maps.\n")
	b.WriteString("func registerGrammarScanners() {\n")
	for _, s := range p.scanners {
		fmt.Fprintf(&b, "\tgrammarruntime.%s()\n", s.fn)
	}
	b.WriteString("}\n")
	return format.Source([]byte(b.String()))
}
