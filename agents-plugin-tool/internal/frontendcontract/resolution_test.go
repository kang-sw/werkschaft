package frontendcontract_test

import (
	fc "github.com/kang-sw/devenv/internal/frontendcontract"
	"testing"
)

func TestFrontendSourceContractSymbolPaths(t *testing.T) {
	for _, source := range []string{
		"const TrackerMount = {onScroll: function(){requestAnimationFrame(h);}};",
		"// unrelated comment\nconst unrelated = 1;\nconst TrackerMount = {onScroll: function(){requestAnimationFrame(h);}};",
	} {
		p, err := fc.Parse(fc.Unit{Name: "symbols", Parts: []fc.Part{{File: "fixture.js", Body: source}}})
		if err != nil {
			t.Fatal(err)
		}
		vs := fc.Analyze(p)
		if len(vs) != 1 || vs[0].Symbol != "TrackerMount.onScroll" {
			t.Fatalf("unstable symbol path: %v", vs)
		}
	}
}
func TestFrontendSourceContractRelativeHelpers(t *testing.T) {
	cases := []struct{ name, importClause, export string }{
		{"named", "import { mutate } from './helper.ts';", "export function mutate(){el.dataset.x='y';}"},
		{"alias", "import { mutate as change } from './helper.ts'; const mutate=change;", "export function mutate(){el.dataset.x='y';}"},
		{"default", "import mutate from './helper.ts';", "export default function change(){el.dataset.x='y';}"},
		{"namespace", "import * as helpers from './helper.ts'; const mutate=helpers.mutate;", "export function mutate(){el.dataset.x='y';}"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var parsed []*fc.Parsed
			for _, part := range []fc.Part{
				{File: "frontend/src/main.ts", Body: c.importClause + "\nwsReadPhase(()=>mutate());"},
				{File: "frontend/src/helper.ts", Body: c.export},
			} {
				p, err := fc.Parse(fc.Unit{Name: part.File, Parts: []fc.Part{part}})
				if err != nil {
					t.Fatal(err)
				}
				parsed = append(parsed, p)
			}
			for _, v := range fc.AnalyzeAll(parsed) {
				if v.Rule == "read-phase-write" && v.File == "frontend/src/helper.ts" {
					return
				}
			}
			t.Fatalf("imported helper mutation not traced: %v", fc.AnalyzeAll(parsed))
		})
	}
}
