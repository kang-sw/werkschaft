package mcp

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp/toolgen"
)

var returnShapeSnakeCaseRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Frozen, shrinking-only legacy camelCase exemptions backed by already-shipped
// or persisted schemas. Zero PascalCase keys and no new entries may be added.
var frozenLegacyCamelCaseKeys = map[string][]string{
	"tracker.query": {
		"syncedAt", "wikiWarnings", "isMember", "rolesProblems",
		"bodyRev", "priorityLevel", "priorityName", "canUnhide",
		"lastActivity", "ccSources", "orgCC", "ccExcluded",
		"itemOrder", "noteBy", "ruleLevels", "ruleRequest",
		"handoffOf", "handoffFrom", "handoffNote", "answerNote",
		"leadAtAccept", "statusOrigin", "statusBy", "lastUpdate",
		"assignRoot", "includeRoot", "otherMember", "parentThread",
		"ccNotices",
	},
	"companion.act":              {"createdAt", "confirmCard"},
	"companion.remember_soul":    {"projectKey", "createdAt", "soulId"},
	"companion.remember_episode": {"projectKey", "createdAt"},
}

func isPascalCaseKey(key string) bool {
	return len(key) > 0 && key[0] >= 'A' && key[0] <= 'Z'
}

func checkCatalogReturnShapeSnakeCase(entries []ToolCatalogEntry, allowlist map[string][]string) []string {
	var violations []string
	allowed := make(map[string]map[string]bool, len(allowlist))
	used := make(map[string]map[string]bool, len(allowlist))

	tools := make([]string, 0, len(allowlist))
	for tool := range allowlist {
		tools = append(tools, tool)
	}
	slices.Sort(tools)
	for _, tool := range tools {
		allowed[tool] = make(map[string]bool, len(allowlist[tool]))
		used[tool] = make(map[string]bool, len(allowlist[tool]))
		for _, key := range allowlist[tool] {
			if isPascalCaseKey(key) {
				violations = append(violations, fmt.Sprintf("%s: allowlist cannot exempt PascalCase key %q", tool, key))
				continue
			}
			if allowed[tool][key] {
				violations = append(violations, fmt.Sprintf("%s: duplicate allowlist key %q", tool, key))
				continue
			}
			allowed[tool][key] = true
		}
	}

	var walk func(tool, surface, path string, n *returnShapeNode, visited map[*returnShapeNode]bool)
	walk = func(tool, surface, path string, n *returnShapeNode, visited map[*returnShapeNode]bool) {
		if n == nil || visited[n] {
			return
		}
		visited[n] = true

		if len(n.fields) > 0 {
			keys := make([]string, 0, len(n.fields))
			for k := range n.fields {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				fieldPath := path + "." + k
				if !returnShapeSnakeCaseRE.MatchString(k) {
					switch {
					case isPascalCaseKey(k):
						violations = append(violations, fmt.Sprintf("%s (%s %s): PascalCase key %q is forbidden", tool, surface, fieldPath, k))
					case allowed[tool][k]:
						used[tool][k] = true
					default:
						violations = append(violations, fmt.Sprintf("%s (%s %s): non-snake_case key %q", tool, surface, fieldPath, k))
					}
				}
				walk(tool, surface, fieldPath, n.fields[k].node, visited)
			}
		}

		elemSuffix := "<>"
		if n.kind == "array" {
			elemSuffix = "[]"
		}
		walk(tool, surface, path+elemSuffix, n.elem, visited)

		for i, branch := range n.branches {
			walk(tool, surface, fmt.Sprintf("%s|%d", path, i), branch, visited)
		}
	}

	for _, entry := range entries {
		for _, surface := range []struct {
			name string
			raw  string
		}{
			{"ReturnShape", entry.ReturnShape},
			{"CatalogReturn", entry.CatalogReturn},
		} {
			if surface.raw == "" {
				continue
			}
			contract, err := parseReturnShape(surface.raw)
			if err != nil {
				violations = append(violations, fmt.Sprintf("%s (%s): parse error: %v", entry.Name, surface.name, err))
				continue
			}
			visited := make(map[*returnShapeNode]bool)
			walk(entry.Name, surface.name, "$", contract.root, visited)
			defNames := make([]string, 0, len(contract.defs))
			for defName := range contract.defs {
				defNames = append(defNames, defName)
			}
			slices.Sort(defNames)
			for _, defName := range defNames {
				walk(entry.Name, surface.name, "type:"+defName, contract.defs[defName], visited)
			}
		}
	}

	for _, tool := range tools {
		keys := slices.Clone(allowlist[tool])
		slices.Sort(keys)
		for _, key := range keys {
			if !isPascalCaseKey(key) && !used[tool][key] {
				violations = append(violations, fmt.Sprintf("%s: unused legacy exemption %q", tool, key))
			}
		}
	}

	return violations
}

func TestReturnShapeJSONTagsAndSnakeCaseGuard(t *testing.T) {
	t.Run("live_toolsot_and_catalog", func(t *testing.T) {
		if err := toolgen.CheckReturnJSONTags("toolsot"); err != nil {
			t.Fatalf("CheckReturnJSONTags(toolsot): %v", err)
		}

		pairCount := 0
		for _, keys := range frozenLegacyCamelCaseKeys {
			pairCount += len(keys)
		}
		if len(frozenLegacyCamelCaseKeys) != 4 || pairCount != 36 {
			t.Fatalf("frozenLegacyCamelCaseKeys shape=%d tools / %d pairs, want 4 / 36", len(frozenLegacyCamelCaseKeys), pairCount)
		}

		if violations := checkCatalogReturnShapeSnakeCase(generatedToolCatalogEntries(), frozenLegacyCamelCaseKeys); len(violations) > 0 {
			t.Fatalf("ReturnShape/CatalogReturn snake_case guard failed:\n%s", strings.Join(violations, "\n"))
		}
	})

	t.Run("self_check_positive", func(t *testing.T) {
		entries := []ToolCatalogEntry{
			{
				Name: "tool.alpha",
				ReturnShape: `Root;
type Root = { ok_flag: boolean; legacyKey: string; items: Item[]; by_name: Record<string, { inner_val: number }>; branch: { left_side: string } | { right_side: number } };
type Item = { nested: sub.Leaf };
namespace sub { export type Leaf = { leaf_id: string }; }`,
				CatalogReturn: `{ ok_flag: boolean; legacyKey: string; items: unknown[] }`,
			},
		}
		allow := map[string][]string{
			"tool.alpha": {"legacyKey"},
		}
		if violations := checkCatalogReturnShapeSnakeCase(entries, allow); len(violations) > 0 {
			t.Fatalf("unexpected violations for valid entries: %v", violations)
		}
	})

	t.Run("self_check_negative", func(t *testing.T) {
		cases := []struct {
			name      string
			entries   []ToolCatalogEntry
			allowlist map[string][]string
			wantSub   string
		}{
			{
				name:      "pascal_case_in_return_shape",
				entries:   []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ BadKey: string }"}},
				wantSub:   "PascalCase",
			},
			{
				name:      "pascal_case_cannot_be_allowlisted",
				entries:   []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ BadKey: string }"}},
				allowlist: map[string][]string{"tool.a": {"BadKey"}},
				wantSub:   "allowlist cannot exempt PascalCase",
			},
			{
				name:    "unexempted_camel_case_in_return_shape",
				entries: []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ badCamel: string }"}},
				wantSub: `non-snake_case key "badCamel"`,
			},
			{
				name:    "non_snake_case_in_catalog_return",
				entries: []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ ok: boolean }", CatalogReturn: "{ badCatalog: string }"}},
				wantSub: `CatalogReturn $.badCatalog`,
			},
			{
				name:    "pascal_case_in_catalog_return_only",
				entries: []ToolCatalogEntry{{Name: "tool.a", CatalogReturn: "{ BadCatalog: string }"}},
				wantSub: `CatalogReturn $.BadCatalog`,
			},
			{
				name:    "nested_type_def_array_record_and_union",
				entries: []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "Root; type Root = { items: Item[]; meta: Record<string, { recBad: number }>; branch: { ok: boolean } | { unionBad: string } }; type Item = { sub: ns.Inner }; namespace ns { export type Inner = { nestedBad: string }; }"}},
				wantSub: `nestedBad`,
			},
			{
				name:      "cross_tool_leakage_rejected",
				entries:   []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ legacyKey: string }"}, {Name: "tool.b", ReturnShape: "{ legacyKey: string }"}},
				allowlist: map[string][]string{"tool.a": {"legacyKey"}},
				wantSub:   `tool.b (ReturnShape $.legacyKey): non-snake_case key "legacyKey"`,
			},
			{
				name:      "unused_exemption_rejected",
				entries:   []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ ok: boolean }"}},
				allowlist: map[string][]string{"tool.a": {"staleKey"}},
				wantSub:   `unused legacy exemption "staleKey"`,
			},
			{
				name:      "snake_case_exemption_unused_rejected",
				entries:   []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ ok: boolean }"}},
				allowlist: map[string][]string{"tool.a": {"ok"}},
				wantSub:   `unused legacy exemption "ok"`,
			},
			{
				name:    "leading_underscore_and_hyphen_rejected",
				entries: []ToolCatalogEntry{{Name: "tool.a", ReturnShape: `{ _bad: string; "kebab-key": string }`}},
				wantSub: `non-snake_case key`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				violations := checkCatalogReturnShapeSnakeCase(tc.entries, tc.allowlist)
				if len(violations) == 0 {
					t.Fatalf("expected violation containing %q, got none", tc.wantSub)
				}
				joined := strings.Join(violations, "\n")
				if !strings.Contains(joined, tc.wantSub) {
					t.Fatalf("violations %q do not contain %q", joined, tc.wantSub)
				}
			})
		}
	})
}
