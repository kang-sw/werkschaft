package toolgen

import (
	"bytes"
	"go/ast"
	"go/format"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func shapeFixture(t *testing.T) (root, declarations string) {
	t.Helper()
	root = t.TempDir()
	source := filepath.Join("testdata", "return-shapes")
	err := filepath.WalkDir(source, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, name)
		if err != nil {
			return err
		}
		target := filepath.Join(root, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	declarations = filepath.Join(root, "internal", "mcp", "toolsot")
	if err := os.MkdirAll(declarations, 0700); err != nil {
		t.Fatal(err)
	}
	return root, declarations
}

func shapeDeclaration(tag string) string {
	return "namespace ws {" + strings.Replace(header, "*/", "* "+tag+"\n */", 1) + "function sample(): Record<string, unknown>; }"
}

func writeShapeDeclaration(t *testing.T, dir, tag string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "shape.d.ts"), []byte(shapeDeclaration(tag)), 0600); err != nil {
		t.Fatal(err)
	}
}

func generatedCatalogStringField(t *testing.T, output []byte, field string) (string, bool) {
	t.Helper()
	f, err := goparser.ParseFile(token.NewFileSet(), "generated.go", output, 0)
	if err != nil {
		t.Fatal(err)
	}
	var result string
	var found bool
	ast.Inspect(f, func(n ast.Node) bool {
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		id, ok := kv.Key.(*ast.Ident)
		if !ok || id.Name != field {
			return true
		}
		literal, ok := kv.Value.(*ast.BasicLit)
		if !ok {
			t.Fatalf("%s must be a static string", field)
		}
		result, err = strconv.Unquote(literal.Value)
		if err != nil {
			t.Fatal(err)
		}
		found = true
		return false
	})
	return result, found
}

func generatedCatalogFieldExpr(t *testing.T, output []byte, field string) (string, bool) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, "generated.go", output, 0)
	if err != nil {
		t.Fatal(err)
	}
	var result string
	var found bool
	ast.Inspect(f, func(n ast.Node) bool {
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		id, ok := kv.Key.(*ast.Ident)
		if !ok || id.Name != field {
			return true
		}
		var b strings.Builder
		if err := format.Node(&b, fset, kv.Value); err != nil {
			t.Fatal(err)
		}
		result = b.String()
		found = true
		return false
	})
	return result, found
}

func generatedShape(t *testing.T, output []byte) string {
	t.Helper()
	v, _ := generatedCatalogStringField(t, output, "ReturnShape")
	return v
}

func generatedCatalogReturn(t *testing.T, output []byte) (string, bool) {
	t.Helper()
	return generatedCatalogStringField(t, output, "CatalogReturn")
}

func extractFixture(t *testing.T, binding string) string {
	t.Helper()
	_, dir := shapeFixture(t)
	writeShapeDeclaration(t, dir, "@returnsGo "+binding)
	b, err := GenerateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`ReturnType: "Record<string, unknown>"`)) {
		t.Fatal("Go binding changed ReturnType")
	}
	if bytes.Contains(b, []byte("import ")) {
		t.Fatal("shape-only references must not add generated imports")
	}
	return generatedShape(t, b)
}

func TestReturnShapeJSONFieldsAndSpecialTypes(t *testing.T) {
	got := extractFixture(t, "shapes.Root")
	for _, want := range []string{
		"Root\n\ntype Root = { exported: string; visible: boolean; pointer?: number; nil_list?: string[] | null; nested: Nested;",
		"Named: string;", `"a-b": string;`, "p: Nested | null;", "op?: Nested;",
		"s: Nested[] | null;", "os?: Nested[];", "m: Record<string, Nested | null> | null;", "om?: Record<string, Nested | null>;",
		"quoted: string;", "quoted_ptr: string | null;", "quoted_omit?: string;",
		"data: string | null;", "odata?: string;", "bytes: string | null;", "octets: string | null;", "array: number[];", "matrix: (number[] | null)[] | null;",
		"time: string;", "duration: number;", "raw: unknown;", "any: unknown;", "empty: unknown;", "interface: unknown;", "reader: unknown;", "outside: unknown;",
		"json: unknown;", "ptr_json: unknown;", "text: string;", "ptr_text?: string;", "both: unknown;", "alias: unknown;", "new_custom: NewCustom;", "object: Nested;",
		"first?: Recursive;", "second?: Recursive;", "inline: { value: number; };",
		"type Nested = { value: string; };", "type Recursive = { name: string; next: Recursive | null; children?: Recursive[]; };", "type NewCustom = { Hidden: string; };",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"Secret", "private", "type Exported", "type hidden", "type CustomJSON", "type CustomText", "type Pointed", "type ObjectAlias", "fixture.local", "types.go"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in\n%s", unwanted, got)
		}
	}
	if strings.Count(got, "type Recursive =") != 1 || strings.Count(got, "type Nested =") != 1 {
		t.Fatal("shared/recursive named definitions duplicated", got)
	}
}

func TestReturnShapeRootSliceAndCollisionNamespaces(t *testing.T) {
	got := extractFixture(t, "shapes.Collision[]")
	want := "Collision[]\n\ntype Collision = { left: left.Shared; right: right.Shared; };\n\nnamespace left { export type Shared = { left: string; }; }\n\nnamespace right { export type Shared = { right: number; }; }"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "Collision[] | null") {
		t.Fatal("root array must follow the non-nil binding assertion")
	}
}

func TestReturnShapeNullableRootArrayKeepsRootDefinitionFirst(t *testing.T) {
	for _, binding := range []string{"shapes.Collision[] | null", "shapes.Collision[]|null"} {
		got := extractFixture(t, binding)
		want := "Collision[] | null\n\ntype Collision = { left: left.Shared; right: right.Shared; };\n\nnamespace left { export type Shared = { left: string; }; }\n\nnamespace right { export type Shared = { right: number; }; }"
		if got != want {
			t.Fatalf("binding %q: got:\n%s\nwant:\n%s", binding, got, want)
		}
	}
}

func TestReturnShapePromotedMarshalMethods(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"PromotedJSON", "unknown"},
		{"PromotedPointerJSON", "unknown"},
		{"PromotedText", "string"},
		{"PromotedTime", "unknown"},
		{"ShadowsPromotedJSON", "ShadowsPromotedJSON\n\ntype ShadowsPromotedJSON = { Hidden: string; };"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractFixture(t, "shapes."+tc.name); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestReturnShapeDominance(t *testing.T) {
	for _, tc := range []struct{ binding, want string }{
		{"TaggedWins", "TaggedWins\n\ntype TaggedWins = { Name: number; };"},
		{"ShallowWins", "ShallowWins\n\ntype ShallowWins = { Name: boolean; };"},
		{"NearestWins", "NearestWins\n\ntype NearestWins = { Name: string; };"},
		{"EmbedRecursive", "EmbedRecursive\n\ntype EmbedRecursive = { Value: number; };"},
		{"HiddenUnsupported", "HiddenUnsupported\n\ntype HiddenUnsupported = {};"},
		{"InvalidTag", "InvalidTag\n\ntype InvalidTag = { Name: number; };"},
		{"ShadowUnsupported", "ShadowUnsupported\n\ntype ShadowUnsupported = { Name: number; };"},
	} {
		t.Run(tc.binding, func(t *testing.T) {
			if got := extractFixture(t, "shapes."+tc.binding); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestReturnShapeNumericKinds(t *testing.T) {
	got := extractFixture(t, "shapes.Numerics")
	for _, name := range strings.Fields("Int Int8 Int16 Int32 Int64 Uint Uint8 Uint16 Uint32 Uint64 Uintptr Float32 Float64 Rune Byte") {
		if !strings.Contains(got, name+": number;") {
			t.Fatalf("numeric kind %s missing from %s", name, got)
		}
	}
}

func TestReturnShapeFailures(t *testing.T) {
	for _, tc := range []struct{ binding, errorText string }{
		{"shapes.Missing", "unresolved Go type"},
		{"missing.Root", "missing"},
		{"shapes.Generic", "generic Go type"},
		{"shapes.Instantiated", "generic Go type instantiation"},
		{"shapes.Conflict", `equal-depth JSON field-name conflict for "Name"`},
		{"shapes.TaggedConflict", "equal-depth JSON field-name conflict"},
		{"shapes.Diamond", "equal-depth JSON field-name conflict"},
		{"shapes.Unsupported", "unsupported Go return shape syntax"},
		{"shapes.AliasCycleA", "non-struct type cycle"},
	} {
		t.Run(tc.binding, func(t *testing.T) {
			_, dir := shapeFixture(t)
			writeShapeDeclaration(t, dir, "@returnsGo "+tc.binding)
			b, err := GenerateDir(dir)
			if err == nil || b != nil || !strings.Contains(err.Error(), tc.errorText) || !strings.Contains(err.Error(), "shape.d.ts:") {
				t.Fatalf("wanted sourced error %q, got %s %v", tc.errorText, b, err)
			}
		})
	}
}

func TestReturnShapeTagValidationAndExplicitText(t *testing.T) {
	for _, tag := range []string{
		"@returnsGo", "@returnsGo Root", "@returnsGo shapes.Root[][]", "@returnsGo ../shapes.Root", "@returnsGo shapes.Root | null",
		"@returnsGo shapes.Root[] | undefined", "@returnsGo shapes.Root[] | null | null",
		"@returnShape", "@returnsGo shapes.Root\n * @returnShape {}", "@returnShape {}\n * @returnShape {}",
	} {
		t.Run(tag, func(t *testing.T) {
			b, err := generate(t, shapeDeclaration(tag))
			if b != nil || err == nil || !strings.Contains(err.Error(), "tools.d.ts:") {
				t.Fatalf("bad tag accepted or missing origin: %s %v", b, err)
			}
		})
	}
	explicit := `{ kind: "ok"; values: Record<string, Child[]> } | { kind: "empty" }
type Child = { count: number; };`
	out, err := generate(t, shapeDeclaration("@returnShape "+strings.ReplaceAll(explicit, "\n", "\n * ")))
	if err != nil {
		t.Fatal(err)
	}
	if got := generatedShape(t, out); got != explicit {
		t.Fatalf("explicit text changed: %q", got)
	}
	baseline, err := generate(t, shapeDeclaration(""))
	if err != nil {
		t.Fatal(err)
	}
	// Strip exactly the additive generated field; every old output byte must
	// remain unchanged, including ReturnType, metadata, schemas and imports.
	field := ", ReturnShape: " + strconv.Quote(explicit)
	if !bytes.Equal(bytes.Replace(out, []byte(field), nil, 1), baseline) {
		t.Fatalf("shape metadata changed existing output\n%s\n%s", out, baseline)
	}
	_, err = generate(t, "namespace ws {"+header+"function sample(args:{/** @returnShape {} */ x:string}):string;}")
	if err == nil || !strings.Contains(err.Error(), "unknown JSDoc tag @returnShape") {
		t.Fatalf("return tags accepted on property: %v", err)
	}
}

func TestReturnShapeModuleDiscoveryAndFreshness(t *testing.T) {
	_, dir := shapeFixture(t)
	writeShapeDeclaration(t, dir, "@returnsGo shapes.Nested")
	first, err := GenerateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := GenerateDir(dir)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatal("nondeterministic generation", err)
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(dir)))
	file := filepath.Join(root, "internal", "shapes", "types.go")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, []byte("Value string `json:\"value\"`"), []byte("Changed bool `json:\"changed\"`"), 1)
	if err := os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := GenerateDir(dir)
	if err != nil || bytes.Equal(first, changed) || !strings.Contains(generatedShape(t, changed), "changed: boolean;") {
		t.Fatalf("source edit did not stale generation: %v\n%s", err, changed)
	}
	if _, err := generate(t, shapeDeclaration("@returnsGo shapes.Nested")); err == nil || !strings.Contains(err.Error(), "cannot find module root") {
		t.Fatalf("missing module accepted: %v", err)
	}
}

func TestReturnShapeAllPlatformsAndOnlyReferencedPackages(t *testing.T) {
	root, dir := shapeFixture(t)
	if err := os.WriteFile(filepath.Join(root, "internal", "shapes", "broken_test.go"), []byte("not valid Go"), 0600); err != nil {
		t.Fatal(err)
	}
	writeShapeDeclaration(t, dir, "@returnsGo shapes.Platform")
	for _, platform := range []string{"windows", "linux"} {
		name := filepath.Join(root, "internal", "shapes", "platform_"+platform+".go")
		if err := os.WriteFile(name, []byte("package shapes\ntype Platform struct { Value int }\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := GenerateDir(dir)
	if err != nil || generatedShape(t, out) != "Platform\n\ntype Platform = { Value: number; };" {
		t.Fatalf("identical platform declarations failed: %v\n%s", err, out)
	}
	name := filepath.Join(root, "internal", "shapes", "platform_windows.go")
	if err := os.WriteFile(name, []byte("package shapes\ntype Platform struct { Other bool }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := GenerateDir(dir); err == nil || !strings.Contains(err.Error(), "ambiguous platform declarations") {
		t.Fatalf("divergent platform declarations accepted: %v", err)
	}
}

func extractShallowFixture(t *testing.T, binding string) (string, []byte) {
	t.Helper()
	_, dir := shapeFixture(t)
	writeShapeDeclaration(t, dir, "@returnsGo "+binding+"\n * @catalogReturn auto")
	b, err := GenerateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := generatedCatalogReturn(t, b)
	if !ok {
		t.Fatalf("CatalogReturn missing from output:\n%s", b)
	}
	return got, b
}

func TestCatalogReturnAutoShallowRootAndEdgeCases(t *testing.T) {
	got, out := extractShallowFixture(t, "shapes.Root")
	if !strings.HasPrefix(got, "{ ") || !strings.HasSuffix(got, " }") || strings.HasSuffix(got, "; }") {
		t.Fatalf("unexpected shallow root framing: %q", got)
	}
	if !bytes.Contains(out, []byte(`ReturnType: "Record<string, unknown>"`)) {
		t.Fatal("@catalogReturn auto changed ReturnType")
	}
	if bytes.Contains(out, []byte("import ")) {
		t.Fatal("@catalogReturn auto added generated imports")
	}
	if generatedShape(t, out) == "" {
		t.Fatal("@returnsGo ReturnShape lost when @catalogReturn auto is set")
	}
	for _, want := range []string{
		"exported: string",
		"visible: boolean",
		"pointer?: number",
		"nil_list?: string[] | null",
		"nested: Record<string, unknown>",
		"Named: string",
		`"a-b": string`,
		"p: Record<string, unknown> | null",
		"op?: Record<string, unknown>",
		"s: unknown[] | null",
		"os?: unknown[]",
		"m: Record<string, unknown> | null",
		"om?: Record<string, unknown>",
		"quoted: string",
		"quoted_ptr: string | null",
		"quoted_omit?: string",
		"data: string | null",
		"odata?: string",
		"bytes: string | null",
		"octets: string | null",
		"array: number[]",
		"matrix: unknown[] | null",
		"time: string",
		"duration: number",
		"raw: unknown",
		"any: unknown",
		"empty: unknown",
		"interface: unknown",
		"reader: unknown",
		"outside: unknown",
		"json: unknown",
		"ptr_json: unknown",
		"text: string",
		"ptr_text?: string",
		"both: unknown",
		"alias: unknown",
		"new_custom: Record<string, unknown>",
		"object: Record<string, unknown>",
		"first?: Record<string, unknown>",
		"second?: Record<string, unknown>",
		"inline: Record<string, unknown>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in shallow shape:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"type ", "namespace ", "interface ", "Nested", "Recursive", "NewCustom", "\n"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in shallow shape:\n%s", unwanted, got)
		}
	}

	root, dir := shapeFixture(t)
	shallowDir := filepath.Join(root, "internal", "shallow")
	if err := os.MkdirAll(shallowDir, 0700); err != nil {
		t.Fatal(err)
	}
	shallowSrc := `package shallow

type Item struct {
	ID string ` + "`json:\"id\"`" + `
}

type EdgeCases struct {
	ScalarList    []string         ` + "`json:\"scalar_list\"`" + `
	OptScalarList []string         ` + "`json:\"opt_scalar_list,omitempty\"`" + `
	NullElems     []*int           ` + "`json:\"null_elems\"`" + `
	OptNullElems  []*int           ` + "`json:\"opt_null_elems,omitempty\"`" + `
	FixedNulls    [2]*string       ` + "`json:\"fixed_nulls\"`" + `
	PtrStructList []*Item          ` + "`json:\"ptr_struct_list\"`" + `
	MapList       []map[string]int ` + "`json:\"map_list\"`" + `
	InlineList    []struct{ X int }` + "`json:\"inline_list\"`" + `
	DoublePtr     **string         ` + "`json:\"double_ptr\"`" + `
	PtrSliceOmit  *[]string        ` + "`json:\"ptr_slice_omit,omitempty\"`" + `
	PtrMapOmit    *map[string]int  ` + "`json:\"ptr_map_omit,omitempty\"`" + `
	PlainMap      map[string]int   ` + "`json:\"plain_map\"`" + `
}
`
	if err := os.WriteFile(filepath.Join(shallowDir, "types.go"), []byte(shallowSrc), 0600); err != nil {
		t.Fatal(err)
	}
	writeShapeDeclaration(t, dir, "@returnsGo shallow.EdgeCases\n * @catalogReturn auto")
	edgeOut, err := GenerateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	edgeGot, ok := generatedCatalogReturn(t, edgeOut)
	if !ok {
		t.Fatalf("CatalogReturn missing:\n%s", edgeOut)
	}
	wantEdge := `{ scalar_list: string[] | null; opt_scalar_list?: string[]; null_elems: (number | null)[] | null; opt_null_elems?: (number | null)[]; fixed_nulls: (string | null)[]; ptr_struct_list: unknown[] | null; map_list: unknown[] | null; inline_list: unknown[] | null; double_ptr: string | null; ptr_slice_omit?: string[] | null; ptr_map_omit?: Record<string, unknown> | null; plain_map: Record<string, unknown> | null }`
	if edgeGot != wantEdge {
		t.Fatalf("shallow edge cases mismatch:\ngot  %s\nwant %s", edgeGot, wantEdge)
	}
}

func TestCatalogReturnAutoRootVariants(t *testing.T) {
	for _, tc := range []struct {
		binding string
		want    string
	}{
		{"shapes.Nested", `{ value: string }`},
		{"shapes.Collision[]", `{ left: Record<string, unknown>; right: Record<string, unknown> }[]`},
		{"shapes.Collision[] | null", `{ left: Record<string, unknown>; right: Record<string, unknown> }[] | null`},
		{"shapes.Recursive", `{ name: string; next: Record<string, unknown> | null; children?: unknown[] }`},
		{"shapes.PromotedText", `string`},
		{"shapes.PromotedJSON", `unknown`},
		{"shapes.PromotedText[]", `string[]`},
		{"shapes.Dictionary", `Record<string, unknown>`},
		{"shapes.HiddenUnsupported", `{}`},
	} {
		t.Run(tc.binding, func(t *testing.T) {
			got, _ := extractShallowFixture(t, tc.binding)
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
			for _, forbidden := range []string{"type ", "namespace ", "interface "} {
				if strings.Contains(got, forbidden) {
					t.Fatalf("forbidden %q in %q", forbidden, got)
				}
			}
		})
	}

	// Direct check that nullable root struct shapes render `{ ... } | null`
	// and collapse repeated nullable wrappers.
	decl := &shapeDecl{
		file: &shapeFile{pkg: &shapePackage{path: "fixture.local/shapes/internal/shapes"}},
		spec: &ast.TypeSpec{Name: ast.NewIdent("Nested")},
	}
	defs := map[string]*shapeType{
		decl.id(): {kind: "object", fields: []shapeField{{name: "value", typ: atom("string")}}},
	}
	ref := &shapeType{kind: "ref", ref: decl}
	if got := renderShallowShape(nullable(ref), defs); got != "{ value: string } | null" {
		t.Fatalf("nullable root ref: got %q", got)
	}
	if got := renderShallowShape(nullable(nullable(ref)), defs); got != "{ value: string } | null" {
		t.Fatalf("double nullable root ref: got %q", got)
	}
	if got := renderShallowShape(nullable(&shapeType{kind: "array", args: []*shapeType{ref}}), defs); got != "{ value: string }[] | null" {
		t.Fatalf("nullable root array: got %q", got)
	}
}

func TestCatalogReturnExplicitAndValidation(t *testing.T) {
	// Untagged tools emit no CatalogReturn field and stay byte-identical.
	baseline, err := generate(t, shapeDeclaration(""))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := generatedCatalogReturn(t, baseline); ok {
		t.Fatalf("untagged tool emitted CatalogReturn:\n%s", baseline)
	}
	_, dir := shapeFixture(t)
	writeShapeDeclaration(t, dir, "@returnsGo shapes.Nested")
	goBaseline, err := GenerateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := generatedCatalogReturn(t, goBaseline); ok {
		t.Fatalf("untagged @returnsGo tool emitted CatalogReturn:\n%s", goBaseline)
	}

	// Explicit single-line and multiline continuation join into one line.
	explicitMulti := "{ a: string;\n *   b?: number }\n * | { type: string; interface?: boolean; namespace?: string; note: \"type X = 1\" }"
	out, err := generate(t, shapeDeclaration("@catalogReturn "+explicitMulti))
	if err != nil {
		t.Fatal(err)
	}
	want := `{ a: string; b?: number } | { type: string; interface?: boolean; namespace?: string; note: "type X = 1" }`
	got, ok := generatedCatalogReturn(t, out)
	if !ok || got != want {
		t.Fatalf("explicit @catalogReturn mismatch: ok=%v got=%q want=%q", ok, got, want)
	}
	field := ", CatalogReturn: " + strconv.Quote(want)
	if !bytes.Equal(bytes.Replace(out, []byte(field), nil, 1), baseline) {
		t.Fatalf("@catalogReturn changed unrelated generated output\n%s\n%s", out, baseline)
	}

	// Explicit @catalogReturn errors and named-declaration rejections.
	for _, tc := range []struct {
		name      string
		source    string
		wantError string
	}{
		{
			name:      "empty",
			source:    shapeDeclaration("@catalogReturn"),
			wantError: "@catalogReturn requires auto or a TypeScript type expression",
		},
		{
			name:      "whitespace_multiline",
			source:    shapeDeclaration("@catalogReturn   \n *   "),
			wantError: "@catalogReturn requires auto or a TypeScript type expression",
		},
		{
			name:      "auto_without_returnsGo",
			source:    shapeDeclaration("@catalogReturn auto"),
			wantError: "@catalogReturn auto requires @returnsGo",
		},
		{
			name:      "auto_with_returnShape_only",
			source:    shapeDeclaration("@returnShape { a: string }\n * @catalogReturn auto"),
			wantError: "@catalogReturn auto requires @returnsGo",
		},
		{
			name:      "named_type_decl",
			source:    shapeDeclaration("@catalogReturn type Foo = { a: string }"),
			wantError: "named type",
		},
		{
			name:      "generic_type_decl",
			source:    shapeDeclaration("@catalogReturn type Box<T> = { v: T }"),
			wantError: "named type",
		},
		{
			name:      "trailing_named_type_decl",
			source:    shapeDeclaration("@catalogReturn { a: string }\n * type Record = { key: string }"),
			wantError: "named type",
		},
		{
			name:      "export_type_decl",
			source:    shapeDeclaration("@catalogReturn export type Foo = string"),
			wantError: "named type",
		},
		{
			name:      "interface_decl",
			source:    shapeDeclaration("@catalogReturn interface Foo { a: string }"),
			wantError: "named declarations",
		},
		{
			name:      "namespace_decl",
			source:    shapeDeclaration("@catalogReturn namespace left { export type Shared = { x: string }; }"),
			wantError: "named declarations",
		},
		{
			name:      "param_level_rejected",
			source:    "namespace ws {" + header + "function sample(args:{/** @catalogReturn { a: string } */ x:string}):string;}",
			wantError: "unknown JSDoc tag @catalogReturn",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := generate(t, tc.source)
			if b != nil || err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("wanted error containing %q, got out=%s err=%v", tc.wantError, b, err)
			}
		})
	}
}
