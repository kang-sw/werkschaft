package toolgen

import (
	"encoding/json"
	"go/ast"
	"go/format"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type pointerOmitFixture struct {
	Items  *[]string       `json:"items,omitempty"`
	Lookup *map[string]int `json:"lookup,omitempty"`
	Bytes  *[]byte         `json:"bytes,omitempty"`
	Next   **string        `json:"next,omitempty"`
}

func TestReturnShapeOmitEmptyRetainsReachableInnerNull(t *testing.T) {
	root, dir := shapeFixture(t)
	// Use the actual compiled fixture declaration as extraction input too,
	// so its types/tags cannot drift from the encoding/json boundary samples.
	fset := token.NewFileSet()
	source, err := goparser.ParseFile(fset, "return_pointer_test.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var declaration strings.Builder
	ast.Inspect(source, func(node ast.Node) bool {
		if spec, ok := node.(*ast.TypeSpec); ok && spec.Name.Name == "pointerOmitFixture" {
			declaration.WriteString("package boundary\ntype ")
			if err := format.Node(&declaration, fset, spec); err != nil {
				t.Fatal(err)
			}
			return false
		}
		return true
	})
	if declaration.Len() == 0 {
		t.Fatal("compiled fixture declaration not found")
	}
	boundaryDir := filepath.Join(root, "internal", "boundary")
	if err := os.MkdirAll(boundaryDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(boundaryDir, "types.go"), []byte(declaration.String()), 0600); err != nil {
		t.Fatal(err)
	}
	writeShapeDeclaration(t, dir, "@returnsGo boundary.pointerOmitFixture")
	output, err := GenerateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	shape := generatedShape(t, output)
	wantShape := "pointerOmitFixture\n\ntype pointerOmitFixture = { items?: string[] | null; lookup?: Record<string, number> | null; bytes?: string | null; next?: string | null; };"
	if shape != wantShape {
		t.Fatalf("reachable nil referents lost from documentation:\ngot  %s\nwant %s", shape, wantShape)
	}

	var nilItems []string
	var nilLookup map[string]int
	var nilBytes []byte
	var nilNext *string
	items, lookup, data, leaf := []string{"a"}, map[string]int{"a": 1}, []byte("a"), "a"
	next := &leaf
	for _, tc := range []struct {
		name  string
		value pointerOmitFixture
		want  string
	}{
		{"nil outer pointers omitted", pointerOmitFixture{}, `{}`},
		{"non-nil pointers to nil referents present as null", pointerOmitFixture{&nilItems, &nilLookup, &nilBytes, &nilNext}, `{"items":null,"lookup":null,"bytes":null,"next":null}`},
		{"populated referents present with documented kinds", pointerOmitFixture{&items, &lookup, &data, &next}, `{"items":["a"],"lookup":{"a":1},"bytes":"YQ==","next":"a"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatal(err)
			}
			if string(encoded) != tc.want {
				t.Fatalf("JSON boundary changed: got %s want %s; documented %s", encoded, tc.want, shape)
			}
		})
	}
}
