package wstestutil

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/constant"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// testwaitSite is intentionally location-exact but insensitive to line moves.
// Index distinguishes identical calls within the same enclosing named function.
type testwaitSite struct {
	Path     string `json:"path"`
	Function string `json:"function"`
	Call     string `json:"call"`
	Index    int    `json:"index"`
	Line     int    `json:"line,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

func (s testwaitSite) key() string {
	return fmt.Sprintf("%s\t%s\t%s\t%d", s.Path, s.Function, s.Call, s.Index)
}

func (s testwaitSite) diagnostic() string {
	return fmt.Sprintf("%s:%d: %s: %s (#%d): use fixture events or wstestutil waits; elapsed-time measurements require a timing build constraint; fixture exceptions need // testwait:allow <reason>", s.Path, s.Line, s.Function, s.Call, s.Index)
}

type testwaitSource struct {
	path    string
	file    *ast.File
	timePkg string
	pkg     string
	timing  bool
}

type testwaitScan struct {
	sites  []testwaitSite
	errors []string
	files  int
}

func testwaitModuleRoot() (string, error) {
	_, source, _, ok := runtime.Caller(0)
	if ok && filepath.IsAbs(source) {
		for dir := filepath.Dir(source); ; dir = filepath.Dir(dir) {
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				return dir, nil
			}
			if filepath.Dir(dir) == dir {
				return "", fmt.Errorf("testwait: no go.mod above source %s", source)
			}
		}
	}
	// -trimpath reports module-relative paths; fall back to the working tree.
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("testwait: working directory unavailable: %w", err)
	}
	for ; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !info.IsDir() {
			return dir, nil
		}
		if filepath.Dir(dir) == dir {
			return "", fmt.Errorf("testwait: no go.mod above working directory")
		}
	}
}

// One source read and parse per test file, independent of cwd, GOOS and tags.
// Dependency and VCS directories are not this module's test sources.
var moduleTestwaitScan = sync.OnceValues(func() (testwaitScan, error) {
	root, err := testwaitModuleRoot()
	if err != nil {
		return testwaitScan{}, err
	}
	sources := map[string][]byte{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		sources[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		return testwaitScan{}, err
	}
	return scanTestwaitSources(sources), nil
})

func scanTestwaitSources(inputs map[string][]byte) testwaitScan {
	fset := token.NewFileSet()
	result := testwaitScan{}
	paths := make([]string, 0, len(inputs))
	for path := range inputs {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var sources []*testwaitSource
	for _, path := range paths {
		file, err := parser.ParseFile(fset, path, inputs[path], parser.ParseComments)
		if err != nil {
			result.errors = append(result.errors, err.Error())
			continue
		}
		result.files++
		s := &testwaitSource{path: path, file: file, pkg: filepath.Dir(path) + ":" + file.Name.Name}
		for _, imp := range file.Imports {
			if imp.Path.Value != `"time"` {
				continue
			}
			s.timePkg = "time"
			if imp.Name != nil {
				s.timePkg = imp.Name.Name
			}
			if s.timePkg == "." {
				result.errors = append(result.errors, fmt.Sprintf("%s:%d: <imports>: dot import of time is forbidden; use a named time import", path, fset.Position(imp.Pos()).Line))
			}
		}
		var modern, legacy constraint.Expr
		for _, cg := range file.Comments {
			for _, c := range cg.List {
				if c.Pos() > file.Package || (!constraint.IsGoBuild(c.Text) && !constraint.IsPlusBuild(c.Text)) {
					continue
				}
				expr, err := constraint.Parse(c.Text)
				if err != nil {
					result.errors = append(result.errors, fmt.Sprintf("%s: %v", path, err))
				} else if constraint.IsGoBuild(c.Text) {
					modern = expr
				} else if legacy == nil {
					legacy = expr
				} else {
					legacy = &constraint.AndExpr{X: legacy, Y: expr}
				}
			}
		}
		if modern != nil {
			s.timing = requiresTiming(modern)
		} else if legacy != nil {
			s.timing = requiresTiming(legacy)
		}
		sources = append(sources, s)
	}
	constants := newTestwaitConstants(sources)
	for _, s := range sources {
		s.scanCalls(fset, constants, &result)
	}
	return result
}

// Search assignments with timing=false. Exemption requires that none satisfy
// the parsed expression, so heavy||timing and !timing cannot hide new debt.
func requiresTiming(expr constraint.Expr) bool {
	tags := map[string]bool{}
	var collect func(constraint.Expr)
	collect = func(e constraint.Expr) {
		switch e := e.(type) {
		case *constraint.TagExpr:
			if e.Tag != "timing" {
				tags[e.Tag] = true
			}
		case *constraint.NotExpr:
			collect(e.X)
		case *constraint.AndExpr:
			collect(e.X)
			collect(e.Y)
		case *constraint.OrExpr:
			collect(e.X)
			collect(e.Y)
		}
	}
	collect(expr)
	names := make([]string, 0, len(tags))
	for name := range tags {
		names = append(names, name)
	}
	values := map[string]bool{}
	var satisfiable func(int) bool
	satisfiable = func(i int) bool {
		if i == len(names) {
			return expr.Eval(func(tag string) bool { return values[tag] })
		}
		values[names[i]] = false
		if satisfiable(i + 1) {
			return true
		}
		values[names[i]] = true
		return satisfiable(i + 1)
	}
	return !satisfiable(0)
}

func normalizedTestwaitCall(fset *token.FileSet, node ast.Node) string {
	var b bytes.Buffer
	_ = format.Node(&b, fset, node)
	return strings.Join(strings.Fields(b.String()), " ")
}

func (s *testwaitSource) scanCalls(fset *token.FileSet, constants *testwaitConstants, result *testwaitScan) {
	type marker struct {
		reason string
		used   bool
	}
	markers := map[int]*marker{}
	for _, cg := range s.file.Comments {
		for _, c := range cg.List {
			const prefix = "// testwait:allow"
			if c.Text != prefix && !strings.HasPrefix(c.Text, prefix+" ") {
				continue
			}
			line := fset.Position(c.Pos()).Line
			reason := strings.TrimSpace(strings.TrimPrefix(c.Text, prefix))
			if reason == "" {
				result.errors = append(result.errors, fmt.Sprintf("%s:%d: empty testwait:allow reason", s.path, line))
			}
			markers[line] = &marker{reason: reason}
		}
	}
	ownerCounts := map[string]map[string]int{}
	for _, decl := range s.file.Decls {
		name := "<package>"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			name = fn.Name.Name
			if fn.Recv != nil {
				name = "(" + normalizedTestwaitCall(fset, fn.Recv.List[0].Type) + ")." + name
			}
		}
		counts := ownerCounts[name]
		if counts == nil {
			counts = map[string]int{}
			ownerCounts[name] = counts
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Sleep" && sel.Sel.Name != "After") {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != s.timePkg || id.Obj != nil {
				return true
			}
			expr := normalizedTestwaitCall(fset, call)
			counts[expr]++
			site := testwaitSite{Path: s.path, Function: name, Call: expr, Index: counts[expr], Line: fset.Position(call.Pos()).Line, Kind: "violation"}
			if sel.Sel.Name == "After" {
				v := constant.MakeUnknown()
				if len(call.Args) == 1 {
					v = constants.eval(s, call.Args[0], 0, map[string]bool{})
				}
				if v.Kind() == constant.Unknown {
					site.Kind = "unresolved"
				} else if constant.Compare(v, token.GEQ, constant.MakeInt64(1_000_000_000)) {
					site.Kind = "long-after"
				}
			}
			if s.timing {
				site.Kind = "timing"
			}
			m := markers[site.Line]
			if m == nil || m.used {
				m = markers[site.Line-1]
			}
			if m != nil && !m.used && m.reason != "" {
				m.used = true
				site.Kind = "allowed"
			}
			result.sites = append(result.sites, site)
			return true
		})
	}
	for line, m := range markers {
		if !m.used && m.reason != "" {
			result.errors = append(result.errors, fmt.Sprintf("%s:%d: unused testwait:allow marker; each marker exempts one adjacent raw timer call", s.path, line))
		}
	}
}
