package frontendcontract_test

import (
	"os"
	"path/filepath"
	"testing"

	fc "github.com/kang-sw/devenv/internal/frontendcontract"
)

func TestParseLocationPreservesFragmentSources(t *testing.T) {
	tests := []struct {
		name     string
		unit     fc.Unit
		body     int
		wantFile string
		wantLine int
		wantCol  int
	}{
		{
			name: "javascript",
			unit: fc.Unit{Name: "js", Parts: []fc.Part{{File: "first.js", Body: "function first() {}\n"}}},
			body: 0, wantFile: "first.js", wantLine: 1, wantCol: 1,
		},
		{
			name: "typescript",
			unit: fc.Unit{Name: "ts", Parts: []fc.Part{{File: "first.ts", Body: "type N = number;\nfunction first(x: N): N { return x; }\n"}}},
			body: 0, wantFile: "first.ts", wantLine: 2, wantCol: 1,
		},
		{
			name: "later javascript fragment",
			unit: fc.Unit{Name: "js-bundle", Parts: []fc.Part{
				{File: "first.js", Body: "function first() {}\n"},
				{File: "later.js", Body: "function later() {}\n"},
			}},
			body: 1, wantFile: "later.js", wantLine: 1, wantCol: 1,
		},
		{
			name: "later typescript fragment",
			unit: fc.Unit{Name: "ts-bundle", Parts: []fc.Part{
				{File: "first.ts", Body: "type N = number;\n"},
				{File: "later.ts", Body: "function later(): number { return 1; }\n"},
			}},
			body: 0, wantFile: "later.ts", wantLine: 1, wantCol: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := fc.Parse(tc.unit)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "later typescript fragment" {
				// The type-only first fragment has no AST body; the function is
				// the first statement after stripping.
				tc.body = 0
			} else if tc.body >= len(parsed.Program.Body) {
				t.Fatalf("AST body has %d statements, want index %d", len(parsed.Program.Body), tc.body)
			}
			if tc.name == "later typescript fragment" && len(parsed.Program.Body) == 0 {
				t.Fatal("AST body is empty")
			}
			file, line, col := parsed.Location(parsed.Program.Body[tc.body].Idx0())
			if file != tc.wantFile || line != tc.wantLine || col != tc.wantCol {
				t.Fatalf("Location = %s:%d:%d, want %s:%d:%d", file, line, col, tc.wantFile, tc.wantLine, tc.wantCol)
			}
		})
	}
}

func TestParseMalformedSourceFailsClosed(t *testing.T) {
	if _, err := fc.Parse(fc.Unit{Name: "broken", Parts: []fc.Part{{File: "broken.js", Body: "function ("}}}); err == nil {
		t.Fatal("Parse accepted malformed JavaScript")
	}
}

func TestParseWholeUnitFallbackHandlesSplitDynamicImport(t *testing.T) {
	unit := fc.Unit{Name: "split-iife", Parts: []fc.Part{
		{File: "open.js", Body: "(function () {\n"},
		{File: "dynamic.js", Body: "return import(\"./lazy.js\");\n})();\n"},
	}}
	parsed, err := fc.Parse(unit)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Program.Body) == 0 {
		t.Fatal("whole-unit fallback produced an empty AST")
	}
	file, line, col := parsed.Location(parsed.Program.Body[len(parsed.Program.Body)-1].Idx0())
	if file != "open.js" || line != 1 || col != 2 {
		t.Fatalf("Location = %s:%d:%d, want open.js:1:2", file, line, col)
	}
}

func TestAnalyzeAsyncReadPhaseWithStaticAndDynamicImports(t *testing.T) {
	main, err := fc.Parse(fc.Unit{Name: "main.ts", Parts: []fc.Part{{
		File: "frontend/src/main.ts",
		Body: "import { mutate } from './helper.ts';\nwsReadPhase(async () => { await import('./lazy.ts'); mutate(); });",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	helper, err := fc.Parse(fc.Unit{Name: "helper.ts", Parts: []fc.Part{{
		File: "frontend/src/helper.ts",
		Body: "export function mutate() { el.dataset.x = 'y'; }",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, violation := range fc.AnalyzeAll([]*fc.Parsed{main, helper}) {
		if violation.Rule == "read-phase-write" && violation.File == "frontend/src/helper.ts" {
			return
		}
	}
	t.Fatal("async read-phase callback did not trace the statically imported mutation")
}

func TestSourcesUsesExactManifestPaths(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"frontend/src/shared.js":                        "function frontend() {}\n",
		"internal/wsdashboard/assets/shared.js":         "function dashboard() {}\n",
		"internal/wswhiteboard/assets/unique.js":        "function whiteboard() {}\n",
		"internal/wsdashboard/assets/generated/out.mjs": "generated output\n",
	}
	for name, body := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bundles := []fc.Unit{{Name: "dashboard", Parts: []fc.Part{{File: "internal/wsdashboard/assets/shared.js", Body: files["internal/wsdashboard/assets/shared.js"]}}}}
	units, count, err := fc.Sources(root, bundles)
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("authored file count = %d, want 3", count)
	}
	seen := map[string]bool{}
	for _, unit := range units {
		seen[unit.Name] = true
	}
	if !seen["frontend/src/shared.js"] || !seen["internal/wswhiteboard/assets/unique.js"] {
		t.Fatalf("same-basename standalone sources missing: %v", seen)
	}
	if seen["internal/wsdashboard/assets/shared.js"] {
		t.Fatal("exactly bundled dashboard source was duplicated standalone")
	}
	if seen["internal/wsdashboard/assets/generated/out.mjs"] {
		t.Fatal("generated output was inventoried")
	}
}

func TestParseIIFEStartsAtFunctionToken(t *testing.T) {
	p, err := fc.Parse(fc.Unit{Name: "iife", Parts: []fc.Part{{File: "open.js", Body: "(function () {})();"}}})
	if err != nil {
		t.Fatal(err)
	}
	file, line, col := p.Location(p.Program.Body[0].Idx0())
	if file != "open.js" || line != 1 || col != 2 {
		t.Fatalf("native IIFE AST location = %s:%d:%d, want function token at open.js:1:2", file, line, col)
	}
}
