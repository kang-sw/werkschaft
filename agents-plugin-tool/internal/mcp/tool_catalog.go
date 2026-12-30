package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Compile and index once. Public metadata reads copy the only mutable field so
// callers cannot change the catalog another connection sees.
var toolCatalog = generatedToolCatalogEntries()
var toolCatalogIndex = func() map[string]int {
	index := make(map[string]int, len(toolCatalog))
	for i, entry := range toolCatalog {
		index[entry.Name] = i
	}
	return index
}()

func ToolCatalogMetadata(name string) (ToolCatalogEntry, bool) {
	i, ok := toolCatalogIndex[name]
	if !ok {
		return ToolCatalogEntry{}, false
	}
	entry := toolCatalog[i]
	entry.Params = slices.Clone(entry.Params)
	return entry, true
}

func AllToolCatalogMetadata() []ToolCatalogEntry {
	entries := make([]ToolCatalogEntry, len(toolCatalog))
	for i, entry := range toolCatalog {
		entry.Params = slices.Clone(entry.Params)
		entries[i] = entry
	}
	return entries
}

// BriefCatalogOptions uses canonical -> advertised aliases. Namespace changes
// prose references; RootIdent independently controls the TypeScript root (ws).
type BriefCatalogOptions struct {
	Version   string
	Tiers     []ToolTier
	Namespace string
	RootIdent string
	Aliases   map[string]string
	// Include allows a caller to include a specifically selected tool outside
	// the requested tiers without broadening the catalog surface.
	Include map[string]bool
}

// ToolCatalogParameterDetail includes the complete visible schema: descriptions,
// unions, bounds, defaults and nested properties retain their wire shape.
type ToolCatalogParameterDetail struct {
	ToolCatalogParam
	Schema map[string]any
}

type ToolCatalogDetail struct {
	Name          string
	CanonicalName string
	Tier          ToolTier
	Brief         string
	Description   string
	Signature     string
	ReturnType    string
	ReturnShape   string
	CatalogReturn string // <tool-catalog> return override; Signature keeps ReturnType.
	Parameters    []ToolCatalogParameterDetail
	InputSchema   map[string]any
}

func catalogCanonicalName(name string, opts BriefCatalogOptions) string {
	if _, ok := toolCatalogIndex[name]; ok {
		return name
	}
	for canonical, alias := range opts.Aliases {
		if alias == name {
			return canonical
		}
	}
	return name
}

func catalogText(text string, opts BriefCatalogOptions) string {
	if opts.Namespace != "" && opts.Namespace != "ws" {
		return namespaceText(text, opts.Namespace)
	}
	return text
}

func catalogRoot(opts BriefCatalogOptions) string {
	if opts.RootIdent != "" {
		return opts.RootIdent
	}
	return "ws"
}

func catalogToolDescription(visibleDesc string, entry ToolCatalogEntry, opts BriefCatalogOptions) string {
	ns := catalogNamespace(opts)
	if entry.WireDesc != "" && (visibleDesc == entry.WireDesc || visibleDesc == namespaceText(entry.WireDesc, ns)) {
		visibleDesc = entry.DocDescription
	}
	return catalogText(visibleDesc, opts)
}

func catalogStaticParam(params []ToolCatalogParam, name string) (ToolCatalogParam, bool) {
	for _, param := range params {
		if param.Name == name {
			return param, true
		}
	}
	return ToolCatalogParam{}, false
}

// ToolCatalogDetailForTool derives documentation from the caller's transformed
// definition. It does no visibility checks: pass only callDiscoveryTools output.
// Static metadata supplies tier, brief and return documentation; dynamic removals,
// requiredness, enums and worker wording always come from the visible schema.
func ToolCatalogDetailForTool(visibleTool map[string]any, opts BriefCatalogOptions) (ToolCatalogDetail, bool) {
	return toolCatalogDetailWith(visibleTool, opts, ToolCatalogMetadata)
}

func toolCatalogDetailWith(visibleTool map[string]any, opts BriefCatalogOptions, lookup func(string) (ToolCatalogEntry, bool)) (ToolCatalogDetail, bool) {
	name, _ := visibleTool["name"].(string)
	canonical := catalogCanonicalName(name, opts)
	entry, ok := lookup(canonical)
	if !ok && canonical != name {
		if direct, directOK := lookup(name); directOK {
			canonical = name
			entry, ok = direct, true
		}
	}
	if !ok || !toolSchemaVisible(entry, opts.Version) {
		return ToolCatalogDetail{}, false
	}
	display := name
	if alias, ok := opts.Aliases[canonical]; ok {
		display = alias
	}
	ns := catalogNamespace(opts)
	description, _ := visibleTool["description"].(string)
	schema := catalogSchemaMap(namespaceValue(visibleTool["inputSchema"], ns))
	props := catalogSchemaMap(schema["properties"])
	required := schemaStringList(schema["required"])
	detail := ToolCatalogDetail{
		Name: display, CanonicalName: canonical, Tier: entry.Tier,
		Brief:         catalogText(entry.Brief, opts),
		Description:   catalogToolDescription(description, entry, opts),
		ReturnType:    entry.ReturnType,
		ReturnShape:   entry.ReturnShape,
		CatalogReturn: entry.CatalogReturn,
		InputSchema:   schema,
	}
	// Preserve declaration order for known parameters, then append dynamic
	// additions in sorted order. Never resurrect a removed parameter.
	var names []string
	for _, param := range entry.Params {
		if _, present := props[param.Name]; present {
			names = append(names, param.Name)
		}
	}
	var extra []string
	for name := range props {
		if !slices.Contains(names, name) {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	names = append(names, extra...)
	for _, name := range names {
		prop := catalogSchemaMap(props[name])
		paramDesc, hasDesc := prop["description"].(string)
		wireOmit, wireDesc := false, ""
		staticParam, ok := catalogStaticParam(entry.Params, name)
		if ok && staticParam.WireDesc != "" {
			wireDesc = staticParam.WireDesc
			if paramDesc == wireDesc || paramDesc == namespaceText(wireDesc, ns) {
				paramDesc = namespaceText(staticParam.Description, ns)
			}
		}
		if ok && staticParam.WireOmit {
			wireOmit = true
			if _, keyPresent := prop["description"]; !keyPresent {
				paramDesc = namespaceText(staticParam.Description, ns)
			} else if !hasDesc {
				paramDesc = ""
			}
		}
		detail.Parameters = append(detail.Parameters, ToolCatalogParameterDetail{
			ToolCatalogParam: ToolCatalogParam{
				Name:        name,
				TSType:      catalogSchemaType(prop),
				Optional:    !slices.Contains(required, name),
				Description: paramDesc,
				WireOmit:    wireOmit,
				WireDesc:    wireDesc,
			},
			Schema: prop,
		})
	}
	detail.Signature = catalogRoot(opts) + "." + display + catalogFunctionSignature(detail, false)
	return detail, true
}

func catalogNamespace(opts BriefCatalogOptions) string {
	if opts.Namespace == "" {
		return "ws"
	}
	return opts.Namespace
}

func catalogSchemaMap(raw any) map[string]any {
	switch value := raw.(type) {
	case map[string]any:
		return value
	case map[string]string:
		out := make(map[string]any, len(value))
		for key, v := range value {
			out[key] = v
		}
		return out
	default:
		return nil
	}
}

func catalogLiteral(value any) string {
	b, _ := json.Marshal(value)
	return string(b)
}

func catalogPropertyName(name string) string {
	for i, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || i > 0 && c >= '0' && c <= '9') {
			return catalogLiteral(name)
		}
	}
	if name == "" {
		return catalogLiteral(name)
	}
	return name
}

func catalogSchemaType(schema map[string]any) string {
	for _, key := range []string{"anyOf", "oneOf"} {
		if branches, ok := schema[key].([]any); ok {
			types := make([]string, 0, len(branches))
			for _, branch := range branches {
				types = append(types, catalogSchemaType(catalogSchemaMap(branch)))
			}
			return strings.Join(types, " | ")
		}
	}
	if values, ok := schema["enum"]; ok {
		var types []string
		switch values := values.(type) {
		case []string:
			for _, value := range values {
				types = append(types, catalogLiteral(value))
			}
		case []any:
			for _, value := range values {
				types = append(types, catalogLiteral(value))
			}
		}
		if len(types) > 0 {
			return strings.Join(types, " | ")
		}
	}
	if types := schemaStringList(schema["type"]); len(types) > 0 {
		var result []string
		for _, typ := range types {
			clone := make(map[string]any, len(schema))
			for k, v := range schema {
				clone[k] = v
			}
			clone["type"] = typ
			result = append(result, catalogSchemaType(clone))
		}
		return strings.Join(result, " | ")
	}
	switch schema["type"] {
	case "string":
		return "string"
	case "integer", "number":
		return "number"
	case "boolean":
		return "boolean"
	case "null":
		return "null"
	case "array":
		return "Array<" + catalogSchemaType(catalogSchemaMap(schema["items"])) + ">"
	case "object":
		props, present := schema["properties"]
		if !present {
			if extra := catalogSchemaMap(schema["additionalProperties"]); extra != nil {
				return "Record<string, " + catalogSchemaType(extra) + ">"
			}
			return "Record<string, unknown>"
		}
		properties := catalogSchemaMap(props)
		keys := make([]string, 0, len(properties))
		for key := range properties {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		required := schemaStringList(schema["required"])
		var fields []string
		for _, key := range keys {
			optional := "?"
			if slices.Contains(required, key) {
				optional = ""
			}
			fields = append(fields, catalogPropertyName(key)+optional+": "+catalogSchemaType(catalogSchemaMap(properties[key])))
		}
		if schema["additionalProperties"] == true {
			fields = append(fields, "[key: string]: unknown")
		} else if extra := catalogSchemaMap(schema["additionalProperties"]); extra != nil {
			if len(fields) == 0 {
				fields = append(fields, "[key: string]: "+catalogSchemaType(extra))
			} else {
				fields = append(fields, "[key: string]: unknown")
			}
		}
		return "{ " + strings.Join(fields, "; ") + " }"
	default:
		return "unknown"
	}
}

func catalogFunctionSignature(detail ToolCatalogDetail, brief bool) string {
	var fields []string
	optionalArgs := true
	for _, param := range detail.Parameters {
		if brief && (param.Name == "session_key" || param.Name == "format") {
			continue
		}
		optional := "?"
		if !param.Optional {
			optional = ""
			optionalArgs = false
		}
		fields = append(fields, catalogPropertyName(param.Name)+optional+": "+param.TSType)
	}
	if detail.InputSchema["additionalProperties"] == true {
		fields = append(fields, "[key: string]: unknown")
	} else if extra := catalogSchemaMap(detail.InputSchema["additionalProperties"]); extra != nil {
		if len(fields) == 0 {
			fields = append(fields, "[key: string]: "+catalogSchemaType(extra))
		} else {
			fields = append(fields, "[key: string]: unknown")
		}
	}
	args := ""
	if len(fields) > 0 {
		optional := ""
		if optionalArgs {
			optional = "?"
		}
		args = "args" + optional + ": { " + strings.Join(fields, "; ") + " }"
	}
	ret := detail.ReturnType
	if brief && detail.CatalogReturn != "" {
		ret = detail.CatalogReturn
	}
	return "(" + args + "): " + ret + ";"
}

type catalogNamespaceNode struct {
	children  map[string]*catalogNamespaceNode
	functions []ToolCatalogDetail
}

// RenderBriefCatalog renders only visible definitions and the requested tiers.
// It never performs discovery itself or consults files at runtime.
func RenderBriefCatalog(visibleTools []map[string]any, opts BriefCatalogOptions) string {
	return renderBriefCatalogWith(visibleTools, opts, ToolCatalogMetadata)
}

func renderBriefCatalogWith(visibleTools []map[string]any, opts BriefCatalogOptions, lookup func(string) (ToolCatalogEntry, bool)) string {
	root := &catalogNamespaceNode{children: map[string]*catalogNamespaceNode{}}
	seen := map[string]bool{}
	for _, visible := range visibleTools {
		detail, ok := toolCatalogDetailWith(visible, opts, lookup)
		if !ok || seen[detail.CanonicalName] || len(opts.Tiers) > 0 && !slices.Contains(opts.Tiers, detail.Tier) && !opts.Include[detail.CanonicalName] {
			continue
		}
		seen[detail.CanonicalName] = true
		node := root
		parts := strings.Split(detail.Name, ".")
		for _, part := range parts[:len(parts)-1] {
			if node.children[part] == nil {
				node.children[part] = &catalogNamespaceNode{children: map[string]*catalogNamespaceNode{}}
			}
			node = node.children[part]
		}
		node.functions = append(node.functions, detail)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "declare namespace %s {\n", catalogRoot(opts))
	var render func(*catalogNamespaceNode, int)
	render = func(node *catalogNamespaceNode, depth int) {
		indent := strings.Repeat("  ", depth)
		hasKeyword := false
		for _, detail := range node.functions {
			parts := strings.Split(detail.Name, ".")
			hasKeyword = hasKeyword || catalogKeyword(parts[len(parts)-1])
		}
		export := ""
		if hasKeyword {
			export = "export "
		}
		sort.Slice(node.functions, func(i, j int) bool { return node.functions[i].Name < node.functions[j].Name })
		for _, detail := range node.functions {
			parts := strings.Split(detail.Name, ".")
			name := parts[len(parts)-1]
			if catalogKeyword(name) {
				fmt.Fprintf(&b, "%s/** @brief %s */\n%sfunction __tool_%s%s\n%sexport { __tool_%s as %s };\n", indent, strings.ReplaceAll(detail.Brief, "\n", " "), indent, name, catalogFunctionSignature(detail, true), indent, name, name)
			} else {
				fmt.Fprintf(&b, "%s/** @brief %s */\n%s%sfunction %s%s\n", indent, strings.ReplaceAll(detail.Brief, "\n", " "), indent, export, name, catalogFunctionSignature(detail, true))
			}
		}
		names := make([]string, 0, len(node.children))
		for name := range node.children {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Fprintf(&b, "%s%snamespace %s {\n", indent, export, name)
			render(node.children[name], depth+1)
			fmt.Fprintf(&b, "%s}\n", indent)
		}
	}
	render(root, 1)
	b.WriteString("}\n")
	return b.String()
}

func (s *Server) renderBriefCatalogForTools(visibleTools []map[string]any, tiers ...ToolTier) string {
	// Code mode keeps a flat alias for this high-frequency lead-only write so
	// scripts can chain it without nesting another namespace. The direct MCP
	// name and the visible-tool authority gate remain canonical.
	aliases := map[string]string{}
	for canonical, alias := range s.connectionDescriptor().aliases.catalogAliases() {
		aliases[canonical] = alias
	}
	aliases["whiteboard.update"] = "whiteboard_update"
	aliases["fs.pipe"] = "fs_pipe"
	return RenderBriefCatalog(visibleTools, BriefCatalogOptions{
		Version: s.version, Tiers: tiers, Namespace: s.runtimeNamespace(),
		Aliases: aliases,
		Include: map[string]bool{"whiteboard.update": true},
	})
}

func (t *toolAliasTable) catalogAliases() map[string]string {
	if t == nil {
		return nil
	}
	return t.toAlias
}

// Keyword properties are valid at call sites but cannot name a function
// declaration. An ambient export alias retains the canonical callable path.
func catalogKeyword(name string) bool {
	switch name {
	case "break", "case", "catch", "class", "const", "continue", "debugger", "default", "delete", "do", "else", "enum", "export", "extends", "false", "finally", "for", "function", "if", "import", "in", "instanceof", "new", "null", "return", "super", "switch", "this", "throw", "true", "try", "typeof", "var", "void", "while", "with", "yield", "let", "static", "implements", "interface", "package", "private", "protected", "public", "await":
		return true
	default:
		return false
	}
}
