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

// Original shipped pairs are pinned independently of the shrinking active list.
// Retiring an exemption changes only frozenLegacyCamelCaseKeys above.
var originalLegacyCamelCaseKeys = map[string][]string{
	"tracker.query": strings.Fields(`
		syncedAt wikiWarnings isMember rolesProblems bodyRev priorityLevel priorityName
		canUnhide lastActivity ccSources orgCC ccExcluded itemOrder noteBy ruleLevels
		ruleRequest handoffOf handoffFrom handoffNote answerNote leadAtAccept statusOrigin
		statusBy lastUpdate assignRoot includeRoot otherMember parentThread ccNotices
	`),
	"companion.act":              strings.Fields("createdAt confirmCard"),
	"companion.remember_soul":    strings.Fields("projectKey createdAt soulId"),
	"companion.remember_episode": strings.Fields("projectKey createdAt"),
}

func checkFrozenCatalogReturnShapeSnakeCase(entries []ToolCatalogEntry, active map[string][]string) []string {
	violations := checkCatalogReturnShapeSnakeCase(entries, active)
	for tool, keys := range active {
		for _, key := range keys {
			if !slices.Contains(originalLegacyCamelCaseKeys[tool], key) {
				violations = append(violations, fmt.Sprintf("%s: legacy exemption %q is not an original pair", tool, key))
			}
		}
	}
	slices.Sort(violations)
	return violations
}

func isPascalCaseKey(key string) bool {
	return len(key) > 0 && key[0] >= 'A' && key[0] <= 'Z'
}

func checkCatalogReturnShapeSnakeCase(entries []ToolCatalogEntry, allowlist map[string][]string) []string {
	var violations []string
	type legacyPair struct{ tool, key string }
	allowed := make(map[legacyPair]bool)
	for tool, keys := range allowlist {
		for _, key := range keys {
			if isPascalCaseKey(key) {
				violations = append(violations, fmt.Sprintf("%s: allowlist cannot exempt PascalCase key %q", tool, key))
				continue
			}
			pair := legacyPair{tool, key}
			if _, exists := allowed[pair]; exists {
				violations = append(violations, fmt.Sprintf("%s: duplicate allowlist key %q", tool, key))
				continue
			}
			allowed[pair] = false
		}
	}

	var walk func(tool, surface, path string, n *returnShapeNode)
	walk = func(tool, surface, path string, n *returnShapeNode) {
		if n == nil {
			return
		}

		for k, field := range n.fields {
			fieldPath := path + "." + k
			if !returnShapeSnakeCaseRE.MatchString(k) {
				pair := legacyPair{tool, k}
				_, exempt := allowed[pair]
				switch {
				case isPascalCaseKey(k):
					violations = append(violations, fmt.Sprintf("%s (%s %s): PascalCase key %q is forbidden", tool, surface, fieldPath, k))
				case exempt:
					allowed[pair] = true
				default:
					violations = append(violations, fmt.Sprintf("%s (%s %s): non-snake_case key %q", tool, surface, fieldPath, k))
				}
			}
			walk(tool, surface, fieldPath, field.node)
		}

		elemSuffix := "<>"
		if n.kind == "array" {
			elemSuffix = "[]"
		}
		walk(tool, surface, path+elemSuffix, n.elem)

		for i, branch := range n.branches {
			walk(tool, surface, fmt.Sprintf("%s|%d", path, i), branch)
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
			// Named references remain strings, so root and definitions are separate trees.
			walk(entry.Name, surface.name, "$", contract.root)
			for defName, def := range contract.defs {
				walk(entry.Name, surface.name, "type:"+defName, def)
			}
		}
	}

	for pair, used := range allowed {
		if !used {
			violations = append(violations, fmt.Sprintf("%s: unused legacy exemption %q", pair.tool, pair.key))
		}
	}
	slices.Sort(violations)

	return violations
}

func TestReturnShapeJSONTagsAndSnakeCaseGuard(t *testing.T) {
	t.Run("live_toolsot_and_catalog", func(t *testing.T) {
		if err := toolgen.CheckReturnJSONTags("toolsot"); err != nil {
			t.Fatalf("CheckReturnJSONTags(toolsot): %v", err)
		}

		if violations := checkFrozenCatalogReturnShapeSnakeCase(generatedToolCatalogEntries(), frozenLegacyCamelCaseKeys); len(violations) > 0 {
			t.Fatalf("ReturnShape/CatalogReturn snake_case guard failed:\n%s", strings.Join(violations, "\n"))
		}
	})

	t.Run("frozen_subset_self_checks", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			keys          string
			shape         string
			wantViolation bool
		}{
			{"same_count_substitution", "createdAt newKey", "{ createdAt: string; newKey: string }", true},
			{"addition_after_reduction", "newKey", "{ newKey: string }", true},
			{"permitted_deletion", "createdAt", "{ createdAt: string }", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				entries := []ToolCatalogEntry{{Name: "companion.act", ReturnShape: tc.shape}}
				active := map[string][]string{"companion.act": strings.Fields(tc.keys)}
				violations := checkFrozenCatalogReturnShapeSnakeCase(entries, active)
				if tc.wantViolation {
					if !strings.Contains(strings.Join(violations, "\n"), `legacy exemption "newKey" is not an original pair`) {
						t.Fatalf("expected original-pair rejection, got %v", violations)
					}
				} else if len(violations) > 0 {
					t.Fatalf("permitted deletion rejected: %v", violations)
				}
			})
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
				name:    "pascal_case_in_return_shape",
				entries: []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ BadKey: string }"}},
				wantSub: "PascalCase",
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
				name:    "nested_type_def",
				entries: []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "Root; type Root = { sub: ns.Inner }; namespace ns { export type Inner = { nestedBad: string }; }"}},
				wantSub: "type:ns.Inner.nestedBad",
			},
			{
				name:    "array",
				entries: []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ items: { arrayBad: string }[] }"}},
				wantSub: "$.items[].arrayBad",
			},
			{
				name:    "record",
				entries: []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ meta: Record<string, { recBad: number }> }"}},
				wantSub: "$.meta<>.recBad",
			},
			{
				name:    "union",
				entries: []ToolCatalogEntry{{Name: "tool.a", ReturnShape: "{ branch: { ok: boolean } | { unionBad: string } }"}},
				wantSub: "$.branch|1.unionBad",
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
