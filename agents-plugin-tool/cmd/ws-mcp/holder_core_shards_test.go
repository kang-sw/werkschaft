package main

import (
	"bytes"
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

func TestCoreShardRegistryConstructsIndependentAdaptersLazily(t *testing.T) {
	for _, tc := range []struct{ name, pkg string }{
		{"agy", "github.com/kang-sw/devenv/internal/acpshard"},
		{"codex", "github.com/kang-sw/devenv/internal/codexshard"},
		{wsholdergo.ShardAdapterFramed, "github.com/kang-sw/devenv/internal/pishard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			neutral := filepath.Join(root, "holders-go", "shards")
			cwd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			registry := coreShardAdapterFactory()
			if _, err := os.Stat(neutral); !os.IsNotExist(err) {
				t.Fatalf("constructing registry touched neutral directory: %v", err)
			}
			var previous wsholdergo.ShardStarter
			for n := 0; n < 2; n++ {
				starter, err := registry(tc.name, neutral, io.Discard)
				if err != nil || starter == nil {
					t.Fatalf("adapter %s: %T %v", tc.name, starter, err)
				}
				t.Cleanup(func() {
					if err := starter.CloseHost(); err != nil {
						t.Error(err)
					}
				})
				if got := reflect.TypeOf(starter).Elem().PkgPath(); got != tc.pkg {
					t.Fatalf("adapter %s selected %s", tc.name, got)
				}
				if starter == previous {
					t.Fatal("two tenants share one adapter instance")
				}
				previous = starter
			}
			files, err := os.ReadDir(neutral)
			if err != nil || len(files) != 0 {
				t.Fatalf("constructors published discovery or started a process: %v %v", files, err)
			}
			if after, err := os.Getwd(); err != nil || after != cwd {
				t.Fatalf("constructor changed cwd from %q to %q: %v", cwd, after, err)
			}
		})
	}
}

type coreShardRegistryStarter struct{}

func (*coreShardRegistryStarter) Start(context.Context, wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
	return nil, errors.New("registry fixture forbids process launch")
}
func (*coreShardRegistryStarter) SetDrain(func())  {}
func (*coreShardRegistryStarter) CloseHost() error { return nil }

func TestCoreShardRegistryPassesNeutralDirectoryAndDiagnostics(t *testing.T) {
	original := shardAdapterFactories
	t.Cleanup(func() { shardAdapterFactories = original })
	root := t.TempDir()
	neutral := filepath.Join(root, "holders-go", "shards")
	var diagnostics bytes.Buffer
	var seen []string
	shardAdapterFactories = make(map[string]shardAdapterFactory)
	for _, name := range []string{"agy", "codex", wsholdergo.ShardAdapterFramed} {
		shardAdapterFactories[name] = func(native wsholdergo.Starter, dir string, writer io.Writer) wsholdergo.ShardStarter {
			if native == nil || dir != neutral || writer != &diagnostics {
				t.Fatalf("factory %s: native=%T dir=%q writer=%T", name, native, dir, writer)
			}
			info, err := os.Stat(dir)
			if err != nil || !info.IsDir() {
				t.Fatalf("factory called before neutral directory exists: %v", err)
			}
			seen = append(seen, name)
			return &coreShardRegistryStarter{}
		}
	}
	registry := coreShardAdapterFactory()
	if starter, err := registry("unknown", neutral, &diagnostics); err == nil || starter != nil {
		t.Fatalf("unknown adapter accepted: %T %v", starter, err)
	}
	if _, err := os.Stat(neutral); !os.IsNotExist(err) {
		t.Fatalf("unknown adapter touched discovery directory: %v", err)
	}
	want := []string{"agy", "codex", wsholdergo.ShardAdapterFramed}
	for _, name := range want {
		starter, err := registry(name, neutral, &diagnostics)
		if err != nil || starter == nil {
			t.Fatalf("known adapter after refusal: %T %v", starter, err)
		}
	}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("selected factories=%v want=%v", seen, want)
	}
}

func TestCoreShardRegistryDirectoryFailureDoesNotCallFactory(t *testing.T) {
	original := shardAdapterFactories
	t.Cleanup(func() { shardAdapterFactories = original })
	calls := 0
	shardAdapterFactories = map[string]shardAdapterFactory{"agy": func(wsholdergo.Starter, string, io.Writer) wsholdergo.ShardStarter {
		calls++
		return &coreShardRegistryStarter{}
	}}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	registry := coreShardAdapterFactory()
	for n := 0; n < 2; n++ {
		starter, err := registry("agy", filepath.Join(file, "shards"), io.Discard)
		if err == nil || starter != nil {
			t.Fatalf("directory error lost: %T %v", starter, err)
		}
	}
	if calls != 0 {
		t.Fatalf("factory ran after directory failure: %d", calls)
	}
}

func TestCoreShardCoreCommandSelectsRegistryWithoutOptIn(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(root, "cache-not-created")
	o, code, err := parseHolder([]string{"serve", "--kind=core", "--cache-dir=" + cache}, io.Discard)
	if err != nil || code != 0 || o.kind != "core" {
		t.Fatalf("ordinary Core arguments: %+v code=%d err=%v", o, code, err)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("pure command parsing created cache: %v", err)
	}
	// Calling holderMain would start a real service and scrub the test process's
	// environment. Inspect its unconditional Core arm and ServeHolder argument
	// instead, while the tests above execute the selected registry directly.
	file, err := parser.ParseFile(token.NewFileSet(), "holder.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var main *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "holderMain" {
			main = fn
		}
	}
	if main == nil {
		t.Fatal("holderMain missing")
	}
	selected, passed := false, false
	ast.Inspect(main.Body, func(node ast.Node) bool {
		if clause, ok := node.(*ast.CaseClause); ok {
			for _, expr := range clause.List {
				literal, ok := expr.(*ast.BasicLit)
				if !ok {
					continue
				}
				kind, _ := strconv.Unquote(literal.Value)
				if kind != "core" {
					continue
				}
				for _, statement := range clause.Body {
					assignment, ok := statement.(*ast.AssignStmt)
					if !ok || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
						continue
					}
					lhs, ok := assignment.Lhs[0].(*ast.Ident)
					call, isCall := assignment.Rhs[0].(*ast.CallExpr)
					if !ok || !isCall || lhs.Name != "shardAdapters" {
						continue
					}
					name, ok := call.Fun.(*ast.Ident)
					selected = ok && name.Name == "coreShardAdapterFactory" && len(call.Args) == 0
				}
			}
		}
		if call, ok := node.(*ast.CallExpr); ok {
			name, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || name.Sel.Name != "ServeHolder" {
				return true
			}
			for _, arg := range call.Args {
				literal, ok := arg.(*ast.CompositeLit)
				if !ok {
					continue
				}
				for _, element := range literal.Elts {
					pair, ok := element.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, keyOK := pair.Key.(*ast.Ident)
					value, valueOK := pair.Value.(*ast.Ident)
					if keyOK && valueOK && key.Name == "ShardAdapters" && value.Name == "shardAdapters" {
						passed = true
					}
				}
			}
		}
		return true
	})
	if !selected || !passed {
		t.Fatalf("Core registry is conditional or unwired: selected=%v passed=%v", selected, passed)
	}
}
