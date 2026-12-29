package mcp

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

type docEntry struct {
	Name          string   `json:"name"`
	CanonicalName string   `json:"canonical_name"`
	Tier          ToolTier `json:"tier"`
	Brief         string   `json:"brief"`
	ReturnType    string   `json:"return_type"`
	Locked        bool     `json:"locked,omitempty"`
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

// handleDoc falls back to the connection identity for discovery only.
// Execution authority remains in the dispatcher.
func (s *Server) handleDoc(id json.RawMessage, args map[string]any, key string, caller sessionEntry, found bool) response {
	if strings.TrimSpace(key) == "" {
		key = s.connectionSessionKey()
		caller, found = s.lookupSession(key)
	}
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
		Version: s.version, Namespace: s.runtimeNamespace(), RootIdent: s.runtimeNamespace(),
		Aliases: s.connectionDescriptor().aliases.catalogAliases(),
	}
	visible := s.codeModeDiscoveryTools(key, caller, found)
	// Direct tools may be callable outside ws/do's ChildSafeWSTools boundary.
	// Extend documentation only; execution keeps its existing gates.
	direct := map[string]bool{}
	for _, tool := range s.callDiscoveryTools(key, caller, found) {
		name := catalogCanonicalName(tool["name"].(string), opts)
		if isAdapterOnlyTool(name) || !s.cutoverListedForRole(name, caller) {
			continue
		}
		direct[name] = true
		present := false
		for _, existing := range visible {
			if existing["name"] == tool["name"] {
				present = true
				break
			}
		}
		if !present {
			visible = append(visible, tool)
		}
	}
	locked := map[string]bool{}
	if s.effectivePrepareMode(key) == PrepareModeEnforce {
		snapshot := s.discoveryPrepareEligibilitySnapshot(key, caller, found, false)
		visible = s.projectEligibleTools(snapshot, false)
		locked = s.prepareDocLocks(snapshot)
		direct = map[string]bool{}
		for _, tool := range visible {
			name := catalogCanonicalName(tool["name"].(string), opts)
			e := s.sessionToolEligibility(snapshot, name)
			direct[name] = prepareBaseline(name, snapshot.ck.TopLevelLead, snapshot.ck.ReadOnly) || e.DirectOnly
		}
	}
	requested := strings.TrimSpace(textArg("tool"))
	if requested != "" {
		// A mode-hidden tool gets the mode refusal, not the generic
		// not-found: the caller must learn the captured mode hides it.
		if refusal := s.workflowModeRefusal(s.canonicalInnerToolName(requested)); refusal != "" {
			return toolErrorTextResponse(id, refusal)
		}
		name := normalizeDocToolName(requested, s.runtimeNamespace())
		for _, tool := range visible {
			display, _ := tool["name"].(string)
			canonical := catalogCanonicalName(display, opts)
			if name != normalizeDocToolName(display, s.runtimeNamespace()) && name != normalizeDocToolName(canonical, s.runtimeNamespace()) {
				continue
			}
			if locked[canonical] {
				meta, _ := ToolCatalogMetadata(canonical)
				brief := catalogText(meta.Brief, opts) + " " + prepareDocLockMarker
				if wantsJSON(args) {
					return toolJSONResponse(id, map[string]any{
						"name": display, "canonical_name": canonical, "tier": meta.Tier,
						"brief": brief, "locked": true,
					}, nil)
				}
				return toolTextResponse(id, display+" "+brief, nil)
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
				if direct[canonical] {
					detail.Tier = ToolTierDirect
				}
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
		if direct[canonical] {
			meta.Tier = ToolTierDirect
		}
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
		if query != "" && !docOverviewMatchesQuery(name, canonical, brief, description, meta, opts, query) {
			continue
		}
		if locked[canonical] {
			brief += " " + prepareDocLockMarker
		}
		overview.Tools = append(overview.Tools, docEntry{
			Name: name, CanonicalName: canonical, Tier: meta.Tier, Brief: brief,
			ReturnType: meta.ReturnType, Locked: locked[canonical],
		})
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

func docOverviewMatchesQuery(name, canonical, brief, visibleDesc string, meta ToolCatalogEntry, opts BriefCatalogOptions, lowerQuery string) bool {
	fields := []string{name, canonical, brief, visibleDesc}
	if docDesc := catalogToolDescription(visibleDesc, meta, opts); docDesc != "" && docDesc != visibleDesc {
		fields = append(fields, docDesc)
	}
	return strings.Contains(strings.ToLower(strings.Join(fields, "\n")), lowerQuery)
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
	payload := map[string]any{
		"name": detail.Name, "canonical_name": detail.CanonicalName, "tier": detail.Tier,
		"brief": detail.Brief, "description": detail.Description, "signature": detail.Signature,
		"return_type": detail.ReturnType, "parameters": params, "input_schema": detail.InputSchema,
	}
	if detail.ReturnShape != "" {
		payload["returns"] = detail.ReturnShape
	}
	return payload
}

// docResidualSchema only removes top-level facts represented exactly in prose.
// Nested schemas and unknown keywords are deliberately copied verbatim.
func docResidualSchema(param ToolCatalogParameterDetail) map[string]any {
	residual := make(map[string]any, len(param.Schema))
	for key, value := range param.Schema {
		residual[key] = value
	}
	if description, ok := residual["description"].(string); ok && description == param.Description {
		delete(residual, "description")
	}
	if typ, ok := residual["type"].(string); ok && typ != "integer" &&
		catalogSchemaType(map[string]any{"type": typ}) == param.TSType && param.TSType != "unknown" {
		delete(residual, "type")
	}
	if docEnumRepresented(param) {
		delete(residual, "enum")
		// Literal unions represent the type only when every literal satisfies it.
		if typ, ok := residual["type"].(string); ok && docEnumHasType(param.Schema["enum"], typ) {
			delete(residual, "type")
		}
	}
	return residual
}

func docEnumHasType(raw any, typ string) bool {
	values := docEnumValues(raw)
	if len(values) == 0 {
		return false
	}
	for _, value := range values {
		switch typ {
		case "string":
			if _, ok := value.(string); !ok {
				return false
			}
		case "boolean":
			if _, ok := value.(bool); !ok {
				return false
			}
		case "integer":
			switch n := value.(type) {
			case int:
			case float64:
				if math.Trunc(n) != n {
					return false
				}
			default:
				return false
			}
		case "number":
			switch value.(type) {
			case float64, int, json.Number:
			default:
				return false
			}
		case "null":
			if value != nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func docEnumValues(raw any) []any {
	switch values := raw.(type) {
	case []any:
		return values
	case []string:
		result := make([]any, len(values))
		for i, value := range values {
			result[i] = value
		}
		return result
	}
	return nil
}

func docEnumRepresented(param ToolCatalogParameterDetail) bool {
	values := docEnumValues(param.Schema["enum"])
	if len(values) == 0 {
		return false
	}
	for _, value := range values {
		switch value.(type) {
		case nil, string, bool, float64, int, json.Number:
		default:
			return false
		}
	}
	return catalogSchemaType(map[string]any{"enum": values}) == param.TSType
}

func docCommonParameter(param ToolCatalogParameterDetail) bool {
	if len(docResidualSchema(param)) != 0 {
		return false
	}
	switch param.Name {
	case "session_key":
		if param.TSType != "string" {
			return false
		}
		switch param.Description {
		case "", sessionKeyPropertyDescription, "Caller's ws session key.", "Session key.":
			return true
		default:
			return false
		}
	case "format":
		plainString := param.TSType == "string" && param.Schema["type"] == "string" && param.Schema["enum"] == nil
		textJSONEnum := false
		if values := docEnumValues(param.Schema["enum"]); len(values) == 2 && docEnumRepresented(param) {
			textJSONEnum = (values[0] == "text" && values[1] == "json") || (values[0] == "json" && values[1] == "text")
		}
		if !plainString && !textJSONEnum {
			return false
		}
		switch param.Description {
		case "", "Output format.", "Output format: text or json.", "\"json\" for structured output.", "json for structured output; compact text otherwise.":
			return true
		default:
			return false
		}
	}
	return false
}

func formatDocDetail(detail ToolCatalogDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s T%d — %s\n\n%s\n", detail.Name, detail.Tier, detail.Brief, detail.Signature)
	description := detail.Description
	switch {
	case description == "" || description == detail.Brief:
		description = ""
	case detail.Brief != "" && strings.HasPrefix(description, detail.Brief+" "):
		description = strings.TrimLeft(description[len(detail.Brief)+1:], " ")
	}
	if description != "" {
		fmt.Fprintf(&b, "\n%s\n", description)
	}
	var common []string
	parameters := false
	for _, param := range detail.Parameters {
		required := "optional"
		if !param.Optional {
			required = "required"
		}
		if docCommonParameter(param) {
			common = append(common, fmt.Sprintf("%s: %s (%s)", param.Name, param.TSType, required))
			continue
		}
		if !parameters {
			b.WriteString("\nParameters:\n")
			parameters = true
		}
		fmt.Fprintf(&b, "\n- %s: %s (%s)", param.Name, param.TSType, required)
		if enum, ok := param.Schema["enum"]; ok && !docEnumRepresented(param) {
			fmt.Fprintf(&b, " [enum=%s]", catalogLiteral(enum))
		}
		if param.Description != "" {
			fmt.Fprintf(&b, " — %s", param.Description)
		}
		b.WriteByte('\n')
		if residual := docResidualSchema(param); len(residual) != 0 {
			fmt.Fprintf(&b, "  schema: %s\n", catalogLiteral(residual))
		}
	}
	if len(common) > 0 {
		fmt.Fprintf(&b, "\nCommon: %s\n", strings.Join(common, ", "))
	}
	if detail.ReturnShape != "" {
		heading := "Returns:"
		for _, param := range detail.Parameters {
			if param.Name == "format" {
				heading = "Returns (format: \"json\"):"
				break
			}
		}
		fmt.Fprintf(&b, "\n%s\n%s\n", heading, detail.ReturnShape)
	}
	return strings.TrimSpace(b.String())
}
