package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wslive"
)

// handlerOwnedArguments lists, per tool, top-level argument names a handler
// reads although the advertised inputSchema does not declare them. When one
// is present the precheck defers the whole call to the handler, so the
// handler's own response stays the answer:
//
//   - relogin_session_key is the bootstrap tool's deliberately unadvertised
//     re-login input for harness adapters (see handleLeadRelogin); declaring
//     it would advertise it, refusing it would break adapter re-entry.
//   - harness_session and harness_cwd are the same adapters' report of the
//     harness conversation a login belongs to (recordHarnessSession),
//     unadvertised for the same reason: an agent has nothing to put there.
//   - sparse_paths, spec_stem, and whiteboard.update's payload are retired
//     names whose handlers answer with a specific migration hint (profile,
//     ticket_stem, commands) that a generic unknown-argument refusal would
//     lose. fs.grep's kind and match_in likewise moved to code.symbols.
//
// Add a name here only for one of those reasons; a real caller-facing
// input belongs in the tool's inputSchema instead.
var handlerOwnedArguments = map[string][]string{
	bootstrapToolName:      {"relogin_session_key", "harness_session", "harness_cwd"},
	"worktree.acquire":     {"sparse_paths"},
	"tickets.query":        {"spec_stem"},
	"tickets.close":        {"spec_stem"},
	"tickets.move":         {"spec_stem"},
	"tickets.create_empty": {"spec_stem"},
	"tickets.sage_gate":    {"spec_stem"},
	"tickets.sage_stamp":   {"spec_stem"},
	"tickets.verify":       {"spec_stem"},
	"whiteboard.update":    {"payload"},
	"fs.grep":              {"kind", "match_in"},
}

// handlerGuidedRequired lists, per tool, required properties whose absence
// the handler answers with runtime guidance a static schema cannot carry, so
// the precheck defers a call missing one to the handler. session_key is
// implicitly on every tool's list: its handler error names the route to
// obtain a key. worktree.acquire's profile error lists the profiles resolved
// for this project, including project-declared ones the schema never names.
var handlerGuidedRequired = map[string][]string{
	"worktree.acquire": {"profile"},
}

// toolInputSchema returns the raw inputSchema of the named tool from the same
// definitions tools/list serves. The returned tree is shared and read-only.
// It returns nil for a removed tool whose handler only answers with a migration error.
func toolInputSchema(name string) map[string]any {
	tool, _ := readOnlyTool(name)
	schema, _ := tool["inputSchema"].(map[string]any)
	return schema
}

// harvestToolSummary removes only undeclared metadata keys. A tool that
// declares one of these names owns its value, even on an open schema.
func harvestToolSummary(arguments, properties map[string]any) string {
	summary := wslive.ToolInputSummary(arguments, properties)
	for _, key := range wslive.ToolSummaryKeys {
		if _, declared := properties[key]; !declared {
			delete(arguments, key)
		}
	}
	return summary
}

// precheckToolArguments validates the top level of a tools/call arguments
// object against the tool's inputSchema before its handler runs: every
// `required` property must be present and every argument name must be a
// declared property. It checks names only - no types, no nested objects - and
// returns ok=false with the refusal text when the call must not run.
func (s *Server) precheckToolArguments(name string, arguments map[string]any) (string, bool) {
	schema, properties := toolArgumentSchema(name, arguments)
	harvestToolSummary(arguments, properties)
	if schema == nil {
		return "", true
	}
	required := schemaStringList(schema["required"])
	// A missing handler-guided required property defers the whole call to
	// the handler: its error carries guidance a static schema cannot (see
	// handlerGuidedRequired). The retry then meets this check.
	for _, property := range append([]string{"session_key"}, handlerGuidedRequired[name]...) {
		if _, present := arguments[property]; !present && slices.Contains(required, property) {
			return "", true
		}
	}
	// A handler-owned argument likewise defers the call, so the handler's
	// re-login or migration answer is the one the caller sees.
	for _, argument := range handlerOwnedArguments[name] {
		if _, present := arguments[argument]; present {
			return "", true
		}
	}

	// exec.shell declares two argument families in one schema; the family
	// a call uses supplies its required property, and a call mixing them is
	// refused here, before any handler runs.
	if name == "exec.shell" {
		family, refusal := execShellFamily(arguments)
		if refusal != "" {
			s.debugEvent("tools.call.precheck_refused", map[string]any{"tool": name, "mixed": refusal})
			return toolArgumentsRefusalWithReason(name, schema, refusal, s.runtimeNamespace()), false
		}
		required = append(slices.Clone(required), family.required)
	}

	var missing []string
	for _, property := range required {
		if _, present := arguments[property]; !present {
			missing = append(missing, property)
		}
	}

	var unknown []string
	if schemaClosed(schema) {
		for argument := range arguments {
			if _, declared := properties[argument]; declared {
				continue
			}
			// callTool itself reads session_key on every call (the role
			// gate and the unread-mail badge), so it is a valid argument
			// for every tool whether or not that tool's schema declares it.
			if argument == "session_key" {
				continue
			}
			// Legacy compact arguments kept as silent T0 backward-compatibility
			// aliases now that compact is advertised zero-arg.
			if name == "compact" && isCompactHiddenAlias(argument) {
				continue
			}
			// Retained for declared variables and the explicit plan flow.
			if argument == "context" && (name == "playbook.read" || name == "playbook.render") {
				continue
			}
			// Unadvertised legacy size argument (T0); the handler refuses it
			// when the name also carries a group or size.
			if argument == "tier_override" && name == "playbook.render" {
				continue
			}
			// Legacy MCP lane selection is accepted but always uses the default pool.
			if name == "exec.locked" && argument == "lane" {
				continue
			}
			unknown = append(unknown, argument)
		}
		if len(unknown) > 0 && s.targetsHTTPAuthRequest(name, arguments) {
			for i, argument := range unknown {
				unknown[i] = httpAuthRequestArgumentName(argument)
			}
		}
		sort.Strings(unknown)
	}

	if len(missing) == 0 && len(unknown) == 0 {
		return "", true
	}
	// One generic event per refusal keeps dropped-field diagnosis visible in
	// runtime.debug_events for every tool, since the handler never runs.
	s.debugEvent("tools.call.precheck_refused", map[string]any{
		"tool":    name,
		"missing": nonNilStrings(missing),
		"unknown": nonNilStrings(unknown),
	})
	return toolArgumentsRefusal(name, schema, missing, unknown, s.runtimeNamespace()), false
}

// schemaClosed reports whether the unknown-argument check applies. It does
// when the top level leaves additionalProperties absent (a declared
// properties map is then read as the complete argument set) or sets it to
// false. Any other value - true or a schema for extra properties - declares
// open-ended top-level arguments, so names outside properties are the
// handler's to judge.
func schemaClosed(schema map[string]any) bool {
	additional, present := schema["additionalProperties"]
	if !present {
		return true
	}
	closed, isBool := additional.(bool)
	return isBool && !closed
}

func schemaStringList(value any) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// inputSchemaText is the compact JSON inputSchema text shared by the direct
// refusal helpers and the ws/do schema guidance: namespaceValue applied,
// then marshaled, degrading to the unavailable notice on marshal failure.
func inputSchemaText(schema map[string]any, namespace string) string {
	raw, err := json.Marshal(namespaceValue(schema, namespace))
	if err != nil {
		return fmt.Sprintf("(inputSchema unavailable: %v)", err)
	}
	return string(raw)
}

// toolInputSchemaGuidance returns the single-tool corrective schema for name,
// or nil when the tool has no definition. It never includes other tools.
func toolInputSchemaGuidance(name, namespace string) *wsdo.InputSchema {
	schema := toolInputSchema(name)
	if schema == nil {
		return nil
	}
	return &wsdo.InputSchema{Tool: name, Text: inputSchemaText(schema, namespace)}
}

// toolArgumentsRefusal names every missing required property and every
// unknown argument, then appends the called tool's own advertised inputSchema
// (never the full tool list) so the caller can correct the call in one retry.
func toolArgumentsRefusal(name string, schema map[string]any, missing, unknown []string, namespace string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: invalid arguments; the tool did not run.\n", name)
	if len(missing) > 0 {
		fmt.Fprintf(&b, "missing required: %s\n", strings.Join(missing, ", "))
	}
	if len(unknown) > 0 {
		fmt.Fprintf(&b, "unknown arguments: %s\n", strings.Join(unknown, ", "))
	}
	b.WriteString(wsdo.InputSchemaMarker + "\n")
	b.WriteString(inputSchemaText(schema, namespace))
	b.WriteString("\n")
	return b.String()
}

// execShellArgFamily is one exec.shell argument family: the property a call
// of it must carry, and whether it is the legacy form.
type execShellArgFamily struct {
	legacy   bool
	required string
}

// execShellFamily picks the exec.shell family a call's arguments name. A
// call carrying a property only the legacy form declares and one only the
// new form declares is refused. A call naming neither family's own property
// is the new form, so its refusal names cmd as the missing input.
func execShellFamily(arguments map[string]any) (execShellArgFamily, string) {
	var legacy, current []string
	for _, name := range execShellLegacyOnly {
		if _, ok := arguments[name]; ok {
			legacy = append(legacy, name)
		}
	}
	for _, name := range execShellNewOnly {
		if _, ok := arguments[name]; ok {
			current = append(current, name)
		}
	}
	if len(legacy) > 0 && len(current) > 0 {
		return execShellArgFamily{}, fmt.Sprintf("mixed argument forms: %s belong to the new form (%s) and %s to the legacy form (%s); use one form", strings.Join(current, ", "), strings.Join(execShellNewOnly, ", "), strings.Join(legacy, ", "), strings.Join(execShellLegacyOnly, ", "))
	}
	for _, name := range []string{"cmd", "command"} {
		if line, ok := arguments[name].(string); ok && strings.TrimSpace(line) == "" {
			return execShellArgFamily{}, name + " must not be empty; supply a shell line"
		}
	}
	if len(legacy) > 0 {
		return execShellArgFamily{legacy: true, required: "command"}, ""
	}
	return execShellArgFamily{required: "cmd"}, ""
}

// toolArgumentsRefusalWithReason is toolArgumentsRefusal for a refusal the
// missing/unknown lists cannot express.
func toolArgumentsRefusalWithReason(name string, schema map[string]any, reason, namespace string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: invalid arguments; the tool did not run.\n%s\n", name, reason)
	b.WriteString(wsdo.InputSchemaMarker + "\n")
	b.WriteString(inputSchemaText(schema, namespace))
	b.WriteString("\n")
	return b.String()
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// isCompactHiddenAlias reports legacy compact arguments kept for T0 compatibility
// now that compact advertises only session_key and hint.
func isCompactHiddenAlias(name string) bool {
	switch name {
	case "agenda_updates", "target", "resume", "format", "summary", "lead_summary":
		return true
	default:
		return false
	}
}

// toolArgumentSchema keeps call context and argument harvesting consistent.
func toolArgumentSchema(name string, arguments map[string]any) (map[string]any, map[string]any) {
	schema := toolInputSchema(name)
	properties, _ := schema["properties"].(map[string]any)
	return schema, properties
}

// curlSchemaValueError enforces the new HTTP tool's nested object contract.
// Other tools retain their existing handler-guided validation behavior.
func curlSchemaValueError(value any, schema map[string]any) string {
	if len(schema) == 0 {
		return ""
	}
	if alternatives, ok := schema["anyOf"].([]any); ok {
		for _, candidate := range alternatives {
			if curlSchemaValueError(value, catalogSchemaMap(candidate)) == "" {
				return ""
			}
		}
		return "value does not match schema alternatives"
	}
	if why := doSchemaValueError(value, schema); why != "" {
		return why
	}
	if object, ok := value.(map[string]any); ok {
		properties := catalogSchemaMap(schema["properties"])
		for _, key := range schemaStringList(schema["required"]) {
			if _, present := object[key]; !present {
				return "missing required: " + key
			}
		}
		for key, item := range object {
			child, declared := properties[key]
			if !declared {
				if additional, typed := schema["additionalProperties"].(map[string]any); typed {
					child = additional
				} else if schemaClosed(schema) {
					return "unknown property: " + key
				} else {
					continue
				}
			}
			if why := curlSchemaValueError(item, catalogSchemaMap(child)); why != "" {
				return key + ": " + why
			}
		}
	}
	if array, ok := value.([]any); ok {
		if items := catalogSchemaMap(schema["items"]); items != nil {
			for i, item := range array {
				if why := curlSchemaValueError(item, items); why != "" {
					return fmt.Sprintf("item %d: %s", i, why)
				}
			}
		}
	}
	if n, ok := value.(float64); ok {
		if min, present := schema["minimum"].(float64); present && n < min {
			return fmt.Sprintf("must be at least %v", min)
		}
		if max, present := schema["maximum"].(float64); present && n > max {
			return fmt.Sprintf("must be at most %v", max)
		}
		// Generated numeric bounds may retain integer types.
		if min, present := schema["minimum"].(int); present && n < float64(min) {
			return fmt.Sprintf("must be at least %v", min)
		}
		if max, present := schema["maximum"].(int); present && n > float64(max) {
			return fmt.Sprintf("must be at most %v", max)
		}
	}
	return ""
}
