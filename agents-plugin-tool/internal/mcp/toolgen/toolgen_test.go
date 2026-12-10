package toolgen

import (
	"bytes"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const header = `/** Full tool description.
 * @tier 1
 * @brief Brief summary.
 */`

func generate(t *testing.T, source string) ([]byte, error) {
	t.Helper()
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "tools.d.ts"), []byte(source), 0600); e != nil {
		t.Fatal(e)
	}
	return GenerateDir(dir)
}
func TestGenerateDeterministicAndTypeChecks(t *testing.T) {
	source := `type int = number; interface Common { x: string }; declare namespace ws { namespace deep { namespace nested { ` + header + ` function run(args?: { /** A string. */ value: string; format?: string; count?: int; object?: {key: string; flag?: boolean}; list?: Record<string,string>[]; nullable?: "a" | "b" | null; anything?: unknown; }): Promise<string>; } } }`
	a, e := generate(t, source)
	if e != nil {
		t.Fatal(e)
	}
	b, e := generate(t, source)
	if e != nil || !bytes.Equal(a, b) {
		t.Fatal("nondeterministic output", e)
	}
	fset := token.NewFileSet()
	f, e := goparser.ParseFile(fset, "generated.go", a, goparser.AllErrors)
	if e != nil {
		t.Fatal(e)
	}
	stub, e := goparser.ParseFile(fset, "stub.go", `package mcp
 type ToolCatalogEntry struct {Name,TSPath,Brief,ReturnType,ReturnShape string;Tier int;HasFormatParam,DevOnly bool;Params []ToolCatalogParam}
 func stringProperty(description string) map[string]string {return map[string]string{"type":"string","description":description}}
 type ToolCatalogParam struct{Name,TSType,Description string;Optional bool}`, 0)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := new(types.Config).Check("mcp", fset, []*ast.File{f, stub}, nil); e != nil {
		t.Fatal(e)
	}
	for _, want := range []string{`TSPath: "ws.deep.nested.run"`, `Name: "deep.nested.run"`, `HasFormatParam: true`, `map[string]string{`, `[]string{"value"}`, `ReturnType: "Promise<string>"`} {
		if !strings.Contains(string(a), want) {
			t.Errorf("missing %s", want)
		}
	}
}
func TestCRLFSourceGeneratesIdenticalOutput(t *testing.T) {
	// A Windows checkout can carry CRLF bytes in .d.ts files even when git
	// hides them from status; typeText copies raw source spans, so the parser
	// must normalize line endings or multiline literals leak \r\n escapes.
	const lf = "declare namespace ws { " + header + ` function edit(args: {
      /** Items to apply. */
      edits: Array<{
        /** Text to replace. */
        oldText: string;
        /** Replacement text. */
        newText?: string;
      }>;
    }): {
      /** Unified diff. */
      diff: string;
      changed: boolean;
    }; }`
	crlf := strings.ReplaceAll(lf, "\n", "\r\n")
	want, e := generate(t, lf)
	if e != nil {
		t.Fatal(e)
	}
	got, e := generate(t, crlf)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(want, got) {
		t.Fatalf("CRLF source generated different output:\nLF:\n%s\nCRLF:\n%s", want, got)
	}
	if strings.Contains(string(got), `\r`) {
		t.Fatalf("output leaked \\r escapes:\n%s", got)
	}
	for _, s := range []string{`TSType: "Array<{\n`, `ReturnType: "{\n`} {
		if !strings.Contains(string(got), s) {
			t.Errorf("missing multiline literal %q in:\n%s", s, got)
		}
	}
}
func parsedType(t *testing.T, s string) map[string]any {
	t.Helper()
	p := &parser{src: s}
	p.lex()
	v := p.typ()
	if p.peek() != "" {
		t.Fatalf("leftover %q", p.peek())
	}
	return v
}
func TestTypeShapes(t *testing.T) {
	cases := []struct {
		input string
		want  map[string]any
	}{
		{"string", map[string]any{"type": "string"}},
		{"int", map[string]any{"type": "integer"}},
		{"unknown", map[string]any{}},
		{"string | null", map[string]any{"type": []string{"string", "null"}}},
		{"'a' | 'b' | null", map[string]any{"type": []string{"string", "null"}, "enum": []any{"a", "b", nil}}},
		{"0 | 1 | 2", map[string]any{"type": "integer", "enum": []any{float64(0), float64(1), float64(2)}}},
		{"Record<string,string>", map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}}},
		{"Array<boolean>", map[string]any{"type": "array", "items": map[string]any{"type": "boolean"}}},
		{"(string | int)[]", map[string]any{"type": "array", "items": map[string]any{"anyOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "integer"}}}}},
	}
	for _, c := range cases {
		t.Run(c.input, func(t *testing.T) {
			got := parsedType(t, c.input)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %#v want %#v", got, c.want)
			}
		})
	}
}
func TestTags(t *testing.T) {
	s := parsedType(t, "{x: string; optional?: int[]}")
	m := doc(`/** Description.
 * @additionalProperties false
 * @schemaOneOf [
 * {"required":["x"]},
 * {"not":{"required":["x"]}}
 * ]
 * @requiredNil
 */`)
	s = apply(s, m)
	if s["additionalProperties"] != false || s["required"] != expr("[]string(nil)") {
		t.Fatalf("%#v", s)
	}
	if len(s["oneOf"].([]any)) != 2 {
		t.Fatal(s)
	}
	a := apply(parsedType(t, "string[]"), doc(`/** Array.
 * @itemEnumRef wslive.UIOps
 * @itemDescription Item text.
 * @minItems 1
 * @maxItems 5
 * @uniqueItems true
 * @default ["a"]
 */`))
	if a["items"].(map[string]any)["enum"] != expr("append([]string{}, wslive.UIOps...)") || a["minItems"] != float64(1) || a["uniqueItems"] != true {
		t.Fatal(a)
	}
	for _, input := range []string{"string | null", "string | string[]"} {
		a := apply(parsedType(t, input), doc("/** @enumRef noteLayerEnumValues */"))
		if !strings.Contains(emit(a), "noteLayerEnumValues") {
			t.Fatal(a)
		}
	}
	raw := apply(parsedType(t, "unknown"), doc(`/** @rawSchema {"type":"integer","minimum":-2,"maximum":3,"default":0} */`))
	if raw["minimum"] != float64(-2) {
		t.Fatal(raw)
	}
	ref := apply(parsedType(t, "unknown"), doc("/** @schemaRef wscompact.LeadSummarySchema() */"))
	if emit(ref) != "wscompact.LeadSummarySchema()" {
		t.Fatal(ref)
	}
	empty := apply(parsedType(t, "string"), doc("/** @emptyDescription */"))
	if empty["description"] != "" {
		t.Fatal(empty)
	}
}
func TestGenerationTagsAndMinimalImports(t *testing.T) {
	source := "declare namespace ws {" + header + ` function run(args: {
/** Max ` + "${wsusercmd.MaxCommands}" + `.
 * @enumRef wsgit.FollowupCategories
 */ name?: string;
/** @schemaRef wscompact.LeadSummarySchema() */ summary?: unknown;
}): string; }`
	out, e := generate(t, source)
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range []string{"internal/wsgit", "internal/wscompact", "internal/wsusercmd", "fmt.Sprint(wsusercmd.MaxCommands)"} {
		if !strings.Contains(string(out), s) {
			t.Errorf("missing %s", s)
		}
	}
	out, e = generate(t, "namespace ws {"+strings.Replace(header, "Full tool description.", "wslive. is ordinary prose.", 1)+" function noop(): string; }")
	if e != nil || strings.Contains(string(out), "import") {
		t.Fatalf("unexpected import: %s %v", out, e)
	}
}
func TestErrors(t *testing.T) {
	cases := []string{
		"namespace ws { function x(): string; }",
		"namespace ws { /** @tier 3 */ function x(): string; }",
		"namespace ws { /** @tier 1 */ function x(): string; }",
		"namespace ws {" + header + "function x(a: {v: string; v: int}): string;}",
		"namespace ws {" + header + "function x(a: {v: Typo}): string;}",
		"namespace ws {" + header + "function x(a: string): string;}",
		"namespace ws {" + header + "function x(): string;" + header + "function x(): string;}",
		"namespace ws {" + header + "function x(a: {/** @minItems nope */ v: string[]}): string;}",
		"namespace ws {" + header + "function x(a: {/** @rawSchema [] */ v: unknown}): string;}",
		"namespace ws {" + header + "function x(a: {/** @itemDescription hi */ v: string}): string;}",
		"namespace ws {" + header + "function x(): string;",
		"/* unterminated", "namespace ws {" + header + "function x(a: {v: \"unterminated}): string;}",
	}
	for _, source := range cases {
		t.Run(source, func(t *testing.T) {
			out, e := generate(t, source)
			if e == nil || out != nil {
				t.Fatalf("wanted error got %s %v", out, e)
			}
		})
	}
	if _, e := GenerateDir(filepath.Join(t.TempDir(), "missing")); e == nil {
		t.Fatal("missing dir accepted")
	}
}
func TestDirectoryOrderAndIgnoredFiles(t *testing.T) {
	dir := t.TempDir()
	for name, source := range map[string]string{"z.d.ts": "namespace ws {" + header + "function a(): string;}", "a.d.ts": "namespace ws {" + header + "function z(): string;}", "ignored.ts": "invalid"} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(source), 0600); e != nil {
			t.Fatal(e)
		}
	}
	out, e := GenerateDir(dir)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Index(string(out), `"name": "z"`) > strings.Index(string(out), `"name": "a"`) {
		t.Fatal("unsorted")
	}
}

func TestGeneratedRuntimeIsolation(t *testing.T) {
	out, e := generate(t, "namespace ws {"+header+` function sample(args:{/** @enumRef sharedEnum */ name:string; nested?:{x:int} }):string; }`)
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	files := map[string]string{"go.mod": "module generatedfixture\ngo 1.23\n", "generated.go": string(out), "runtime_test.go": `package mcp
import "testing"
type ToolCatalogEntry struct{Name,TSPath,Brief,ReturnType,ReturnShape string;Tier int;HasFormatParam,DevOnly bool;Params []ToolCatalogParam}
func stringProperty(description string) map[string]string {return map[string]string{"type":"string","description":description}}
 type ToolCatalogParam struct{Name,TSType,Description string;Optional bool}
var sharedEnum=[]string{"original"}
func TestIsolation(t *testing.T) {
 first:=generatedToolDefs()[0];schema:=first["inputSchema"].(map[string]any)
 props:=schema["properties"].(map[string]any);props["name"].(map[string]any)["enum"].([]string)[0]="changed"
 schema["required"].([]string)[0]="changed"
 props["nested"].(map[string]any)["properties"].(map[string]any)["x"].(map[string]string)["type"]="changed"
 next,ok:=generatedToolDefByName("sample");if !ok {t.Fatal("lookup")}
 ns:=next["inputSchema"].(map[string]any)
 if ns["required"].([]string)[0]!="name"||sharedEnum[0]!="original" {t.Fatal("shared state")}
 if ns["properties"].(map[string]any)["name"].(map[string]any)["enum"].([]string)[0]!="original" {t.Fatal("shared enum")}
 if len(generatedToolDefsByNames("sample","missing"))!=1 {t.Fatal("selection")}
 if _,ok:=generatedToolDefByName("missing");ok {t.Fatal("unknown lookup")}
 catalog:=generatedToolCatalogEntries();catalog[0].Params[0].Name="changed"
 if generatedToolCatalogEntries()[0].Params[0].Name!="name" {t.Fatal("shared catalog")}
}
`}
	for name, contents := range files {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); e != nil {
			t.Fatal(e)
		}
	}
	cmd := exec.Command("go", "test", ".")
	cmd.Dir = dir
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%v\n%s", e, b)
	}
}
func TestDescriptionIndentation(t *testing.T) {
	m := doc(`/**
 * First paragraph.
 *
 *   Indented example.
 * @tier 1
 * @brief Short.
 */`)
	if m.description != "First paragraph.\n\n  Indented example." {
		t.Fatalf("%q", m.description)
	}
}

func TestSchemaPresenceAndUnion(t *testing.T) {
	omitted := parsedType(t, "{}")
	if _, ok := omitted["required"]; ok {
		t.Fatal(omitted)
	}
	empty := apply(parsedType(t, "{}"), doc("/** @requiredEmpty */"))
	if r, ok := empty["required"].([]string); !ok || r == nil || len(r) != 0 {
		t.Fatal(empty)
	}
	absent := apply(parsedType(t, "{}"), doc("/** @omitProperties */"))
	if _, ok := absent["properties"]; ok {
		t.Fatal(absent)
	}
	union := apply(parsedType(t, "string | boolean"), doc("/** @union oneOf */"))
	if _, ok := union["oneOf"]; !ok {
		t.Fatal(union)
	}
	if _, ok := union["anyOf"]; ok {
		t.Fatal(union)
	}
	numeric := parsedType(t, "-2 | 1.5")
	if _, ok := numeric["anyOf"]; !ok {
		t.Fatal(numeric)
	}
	if got := emit(map[string]any{"required": []any{}}); got != `map[string]any{"required":[]string{}}` {
		t.Fatal(got)
	}
	desc := emit(map[string]any{"type": "string", "description": dynamic("Max " + "$" + "{wsusercmd.MaxCommands}")})
	if !strings.HasPrefix(desc, "stringProperty(") {
		t.Fatal(desc)
	}
}

func TestFunctionProseAndArrayItemRules(t *testing.T) {
	out, err := generate(t, "namespace ws {"+header+` function sample(args: {
 /** @itemAdditionalProperties false */
 items?: Array<{x:string}>;
 }): string; }`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(out), `"description": "Full tool description."`) != 1 {
		t.Fatalf("function prose leaked into input schema: %s", out)
	}
	if !strings.Contains(string(out), `"additionalProperties": false`) {
		t.Fatal(string(out))
	}
	if !strings.Contains(string(out), `switch name`) || strings.Contains(string(out), `range generatedToolDefs()`) {
		t.Fatal("named lookup constructs the complete inventory")
	}
}

func TestKeywordExportAlias(t *testing.T) {
	out, err := generate(t, "namespace ws {namespace memo {"+header+"function remove(args:{id:string}):string;export {remove as delete};}}")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Name: \"memo.delete\"", "TSPath: \"ws.memo.delete\"", "case \"memo.delete\":"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, source := range []string{
		"namespace ws {export {missing as delete};}",
		"namespace ws {{missing as delete};}",
	} {
		if _, err := generate(t, source); err == nil {
			t.Fatal("invalid alias accepted", source)
		}
	}
}

func TestDevOnlyAnnotation(t *testing.T) {
	for _, marked := range []bool{false, true} {
		doc := header
		if marked {
			doc = strings.Replace(doc, "@tier 1", "@tier 1\n * @dev_only", 1)
		}
		out, err := generate(t, "declare namespace ws { "+doc+" function test(): string; }")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "DevOnly: true") != marked {
			t.Fatalf("marked=%v: %s", marked, out)
		}
	}
}
