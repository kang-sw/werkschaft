package mcp

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type docEntry struct {
	Name          string   `json:"name"`
	CanonicalName string   `json:"canonical_name"`
	Tier          ToolTier `json:"tier"`
	Brief         string   `json:"brief"`
	ReturnType    string   `json:"return_type"`
}

type docFilters struct {
	Query     string    `json:"query,omitempty"`
	Namespace string    `json:"namespace,omitempty"`
	Tier      *ToolTier `json:"tier,omitempty"`
}

type docOverview struct {
	Count   int        `json:"count"`
	Filters docFilters `json:"filters"`
	Tools   []docEntry `json:"tools"`
}

// handleDoc uses the identity callTool already resolved. The only documentation
// source is the in-memory visible inventory, including connection rewrites.
func (s *Server) handleDoc(id json.RawMessage, args map[string]any, key string, caller sessionEntry, found bool) response {
	textArg := func(name string) string {
		value, _ := args[name].(string)
		return value
	}
	filters := docFilters{
		Query:     strings.TrimSpace(textArg("query")),
		Namespace: strings.TrimSpace(textArg("namespace")),
	}
	if raw, present := args["tier"]; present {
		// Wire JSON numbers are float64. Accept native integers for Go callers
		// as well, without truncating fractions or accepting strings/null.
		var tier ToolTier
		switch value := raw.(type) {
		case float64:
			if value != 0 && value != 1 && value != 2 {
				return toolErrorTextResponse(id, "doc: tier must be 0, 1, or 2")
			}
			tier = ToolTier(value)
		case int:
			tier = ToolTier(value)
		default:
			return toolErrorTextResponse(id, "doc: tier must be 0, 1, or 2")
		}
		if tier < ToolTierDirect || tier > ToolTierOnDemand {
			return toolErrorTextResponse(id, "doc: tier must be 0, 1, or 2")
		}
		filters.Tier = &tier
	}
	opts := BriefCatalogOptions{
		Namespace: s.runtimeNamespace(), RootIdent: s.runtimeNamespace(),
		Aliases: s.connectionDescriptor().aliases.catalogAliases(),
	}
	visible := s.codeModeDiscoveryTools(key, caller, found)
	requested := strings.TrimSpace(textArg("tool"))
	if requested != "" {
		name := normalizeDocToolName(requested, s.runtimeNamespace())
		for _, tool := range visible {
			display, _ := tool["name"].(string)
			canonical := catalogCanonicalName(display, opts)
			if name != normalizeDocToolName(display, s.runtimeNamespace()) && name != normalizeDocToolName(canonical, s.runtimeNamespace()) {
				continue
			}
			// Ferrule's public sentence is its entire documentation contract.
			// Never surface its signature, parameters, or static detail here.
			if canonical == bootstrapToolName {
				description, _ := tool["description"].(string)
				if wantsJSON(args) {
					return toolJSONResponse(id, map[string]any{"description": description}, nil)
				}
				return toolTextResponse(id, description, nil)
			}
			detail, ok := ToolCatalogDetailForTool(tool, opts)
			if ok {
				if wantsJSON(args) {
					return toolJSONResponse(id, docDetailPayload(detail), nil)
				}
				return toolTextResponse(id, formatDocDetail(detail), nil)
			}
		}
		return toolErrorTextResponse(id, "tool not found or not available in this session: "+requested)
	}
	overview := docOverview{Filters: filters, Tools: []docEntry{}}
	query, namespace := strings.ToLower(filters.Query), strings.ToLower(filters.Namespace)
	for _, tool := range visible {
		name, _ := tool["name"].(string)
		canonical := catalogCanonicalName(name, opts)
		meta, ok := ToolCatalogMetadata(canonical)
		if !ok || filters.Tier != nil && meta.Tier != *filters.Tier {
			continue
		}
		matchesNamespace := func(name string) bool {
			name = strings.ToLower(name)
			return name == namespace || strings.HasPrefix(name, namespace+".")
		}
		if namespace != "" && !matchesNamespace(canonical) && !matchesNamespace(name) {
			continue
		}
		brief := catalogText(meta.Brief, opts)
		description, _ := tool["description"].(string)
		if query != "" && !strings.Contains(strings.ToLower(strings.Join([]string{name, canonical, brief, description}, "\n")), query) {
			continue
		}
		overview.Tools = append(overview.Tools, docEntry{name, canonical, meta.Tier, brief, meta.ReturnType})
	}
	sort.Slice(overview.Tools, func(i, j int) bool {
		a, b := overview.Tools[i], overview.Tools[j]
		ga, gb := docNamespace(a.CanonicalName), docNamespace(b.CanonicalName)
		if ga != gb {
			return ga < gb
		}
		return a.Name < b.Name
	})
	overview.Count = len(overview.Tools)
	if wantsJSON(args) {
		return toolJSONResponse(id, overview, nil)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d visible tools", overview.Count)
	if filters.Query != "" {
		fmt.Fprintf(&b, " query=%q", filters.Query)
	}
	if filters.Namespace != "" {
		fmt.Fprintf(&b, " namespace=%q", filters.Namespace)
	}
	if filters.Tier != nil {
		fmt.Fprintf(&b, " tier=T%d", *filters.Tier)
	}
	fmt.Fprintf(&b, ". Inspect one with %s/doc({ tool: \"...\" }).\n", s.runtimeNamespace())
	group := ""
	for _, entry := range overview.Tools {
		if next := docNamespace(entry.CanonicalName); group != next {
			group = next
			fmt.Fprintf(&b, "\n%s:\n", group)
		}
		fmt.Fprintf(&b, "%s T%d — %s\n", entry.Name, entry.Tier, entry.Brief)
	}
	return toolTextResponse(id, strings.TrimSpace(b.String()), nil)
}

func normalizeDocToolName(name, namespace string) string {
	name = strings.TrimSpace(name)
	for _, prefix := range []string{namespace + "/", namespace + ".", namespace + ":", "ws/", "ws.", "ws:"} {
		if prefix != "/" && prefix != "." && prefix != ":" {
			name = strings.TrimPrefix(name, prefix)
		}
	}
	return strings.ReplaceAll(name, "_", ".")
}

func docNamespace(name string) string {
	group, _, _ := strings.Cut(name, ".")
	return group
}

func docDetailPayload(detail ToolCatalogDetail) map[string]any {
	params := make([]map[string]any, 0, len(detail.Parameters))
	for _, param := range detail.Parameters {
		params = append(params, map[string]any{
			"name": param.Name, "type": param.TSType, "required": !param.Optional,
			"description": param.Description, "schema": param.Schema,
		})
	}
	return map[string]any{
		"name": detail.Name, "canonical_name": detail.CanonicalName, "tier": detail.Tier,
		"brief": detail.Brief, "description": detail.Description, "signature": detail.Signature,
		"return_type": detail.ReturnType, "parameters": params, "input_schema": detail.InputSchema,
	}
}

func formatDocDetail(detail ToolCatalogDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s T%d — %s\n\n%s\n\n%s\n", detail.Name, detail.Tier, detail.Brief, detail.Signature, detail.Description)
	for _, param := range detail.Parameters {
		required := "optional"
		if !param.Optional {
			required = "required"
		}
		fmt.Fprintf(&b, "\n- %s: %s (%s)", param.Name, param.TSType, required)
		for _, rule := range []string{"enum", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "minLength", "maxLength", "pattern", "minItems", "maxItems", "default"} {
			if value, ok := param.Schema[rule]; ok {
				fmt.Fprintf(&b, " %s=%s", rule, catalogLiteral(value))
			}
		}
		if param.Description != "" {
			fmt.Fprintf(&b, " — %s", param.Description)
		}
		// Retain nested rules, unions and less common schema annotations too.
		fmt.Fprintf(&b, "\n  schema: %s\n", catalogLiteral(param.Schema))
	}
	return strings.TrimSpace(b.String())
}
