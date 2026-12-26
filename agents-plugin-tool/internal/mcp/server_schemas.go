package mcp

import "sync"

// The session-key postprocessor uses this wording for every selected tool.
const sessionKeyPropertyDescription = "Your ws session key."

//go:generate go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go

// toolSchemaCatalog is published only after session-key augmentation completes.
// Initialization is lazy: configKeyEntryForTool must observe configRegistry after
// package init has finished. Neither initialization path calls back into tools.
type toolSchemaCatalog struct {
	once        sync.Once
	definitions []map[string]any
	byName      map[string]map[string]any
}

var baseToolSchemas toolSchemaCatalog

func (c *toolSchemaCatalog) load() {
	c.once.Do(func() {
		c.definitions = withSessionKeyToolSchemas(generatedToolDefs())
		c.byName = make(map[string]map[string]any, len(c.definitions))
		for _, tool := range c.definitions {
			c.byName[tool["name"].(string)] = tool
		}
	})
}

// readOnlyTools returns shared definitions. Callers must not mutate any nested
// map or slice, nor return them through a public projection.
func readOnlyTools() []map[string]any {
	baseToolSchemas.load()
	return baseToolSchemas.definitions
}

// readOnlyTool provides O(1) name lookup with the same ownership as readOnlyTools.
func readOnlyTool(name string) (map[string]any, bool) {
	baseToolSchemas.load()
	tool, ok := baseToolSchemas.byName[name]
	return tool, ok
}

// tools preserves the independent, deeply mutable catalog contract.
func tools() []map[string]any {
	return cloneToolValue(readOnlyTools()).([]map[string]any)
}

// cloneToolValue preserves concrete generated schema types, including nil and
// empty containers. JSON round trips would erase these types and numeric values.
func cloneToolValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		if v == nil {
			return v
		}
		out := make(map[string]any, len(v))
		for k, child := range v {
			out[k] = cloneToolValue(child)
		}
		return out
	case map[string]string:
		if v == nil {
			return v
		}
		out := make(map[string]string, len(v))
		for k, child := range v {
			out[k] = child
		}
		return out
	case []map[string]any:
		if v == nil {
			return v
		}
		out := make([]map[string]any, len(v))
		for i, child := range v {
			out[i] = cloneToolValue(child).(map[string]any)
		}
		return out
	case []any:
		if v == nil {
			return v
		}
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = cloneToolValue(child)
		}
		return out
	case []string:
		if v == nil {
			return v
		}
		out := make([]string, len(v))
		copy(out, v)
		return out
	default:
		return value
	}
}

// withSessionKeyToolSchemas augments an owned tree in place, before publication.
func withSessionKeyToolSchemas(toolList []map[string]any) []map[string]any {
	for _, tool := range toolList {
		name, _ := tool["name"].(string)
		if !toolSchemaRequiresSessionKey(name) {
			continue
		}
		schema, _ := tool["inputSchema"].(map[string]any)
		if schema == nil {
			schema = map[string]any{"type": "object"}
			tool["inputSchema"] = schema
		}
		properties, _ := schema["properties"].(map[string]any)
		if properties == nil {
			properties = map[string]any{}
			schema["properties"] = properties
		}
		properties["session_key"] = stringProperty(sessionKeyPropertyDescription)
		if name != "playbook.render" {
			schema["required"] = appendRequiredString(schema["required"], "session_key")
		}
	}
	return toolList
}

func toolSchemaRequiresSessionKey(name string) bool {
	switch name {
	case "api.list",
		"exec.spawn", "exec.shell", "exec.status", "exec.result", "exec.abort", "exec.raw.tail", "exec.raw.read", "exec.raw.grep",
		"exec.run", "exec.locked", "exec.stop", "exec.tail", "exec.list", "exec.write",
		"fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols",
		"git.status", "git.diff", "git.log", "git.merge_base", "git.merge_plan", "git.commit", "git.merge",
		"rationale.query", "git.followups",
		"project_tree",
		"review.marker", "review.stamp", "review.receipt",
		"worktree.acquire", "worktree.release", "worktree.remove", "worktree.list",
		"tickets.query", "tickets.close", "tickets.move", "tickets.create_empty", "tickets.sage_gate", "tickets.sage_stamp", "tickets.verify",
		"tickets.acquire", "tickets.release", "tickets.index_init", "path.generate", "path.write", "playbook.render":
		return true
	default:
		if entry, ok := configKeyEntryForTool(name); ok {
			return entry.RequiresLeadAuthority
		}
		return false
	}
}

func appendRequiredString(raw any, value string) []string {
	required, _ := raw.([]string)
	for _, existing := range required {
		if existing == value {
			return required
		}
	}
	return append(required, value)
}

func stringProperty(description string) map[string]string {
	return map[string]string{
		"type":        "string",
		"description": description,
	}
}
