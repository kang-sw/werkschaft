package mcp

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// The shared descriptions of the session_key and format input properties.
const (
	sessionKeyPropertyDescription = "Your ws session key."
	formatPropertyDescription     = `"json" for structured output.`
)

func tools() []map[string]any {
	toolList := []map[string]any{
		compactTool(),
		{
			"name":        "call",
			"description": "Call a ws tool by name when it is missing from the client's tool list. No tool: list names. No arguments: show description and schema.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tool":        stringProperty("Tool name (canonical or advertised alias)."),
					"arguments":   objectProperty("Arguments to pass to the tool."),
					"session_key": stringProperty("Your ws session key for list/schema authority."),
				},
			},
		},
		{
			"name":        "runtime.read",
			"description": "Return ws-mcp runtime metadata for compatibility checks.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "runtime.debug_events",
			"description": "Return recent in-process MCP debug events as JSONL.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": integerProperty("Maximum number of events to return. Defaults to 80 and is capped."),
				},
			},
		},
		{
			"name":        "session.children",
			"description": "Return the descendant session-key subtree under a lead session key. Defaults to immediate live children; use depth 0 for the full subtree.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key":  stringProperty("Caller's lead session key whose descendants should be enumerated."),
					"depth":        integerProperty("Maximum descendant depth to return. Defaults to 1; 0 returns the full subtree."),
					"include_dead": boolProperty("Include keys whose bound root path no longer exists. Defaults to false."),
					"scope":        enumStringProperty("Filter descendants by scope. Defaults to any (all scopes).", []string{"control", "delegate", "any"}),
					"unnoted_only": boolProperty("Return only descendants carrying no note. Defaults to false."),
					"format":       stringProperty(formatPropertyDescription),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        bootstrapToolName,
			"description": "Reserved workflow primitive. See ws:workflow-manual before use.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"root":               stringProperty("Absolute Git worktree root to bind to the session key."),
					"capability":         enumStringProperty(`Optional capability scope. Omit or pass "lead" for unrestricted access. Pass "delegate" or "leaf" to restrict the key to that role's allowed tools.`, []string{"lead", "delegate", "leaf"}),
					"parent_session_key": stringProperty("Optional parent session key to record coordination lineage. See ws:workflow-manual."),
					"format":             stringProperty(formatPropertyDescription),
				},
				"required": []string{"root"},
			},
		},
		{
			"name":        "agenda.set",
			"description": "Upsert a session agenda blob under a key. Agenda is this session's working memory: what is being done, why, the next step, and pending questions. It is restored with the session key after compaction or resume via workflow_state; clear a blob when its work ends. Use todo for an ordered checklist of steps; keep context, rationale, and pending state in agenda. A fact a future session needs belongs in note.write. Pass merge: true to patch the stored blob (RFC 7396 JSON Merge Patch) instead of replacing it, so a small change does not re-send the whole blob.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"key":         stringProperty("Agenda blob name to upsert."),
					"value":       objectProperty("Arbitrary JSON object stored under key, or the patch when merge is true."),
					"merge":       boolProperty("When true, apply value to the stored blob as an RFC 7396 JSON Merge Patch: a field set to null is removed, an object field merges recursively, and any other value (array, string, number, boolean) replaces the field whole. A missing key or a non-object stored blob is patched as {}. value must be an object. A field cannot be set to a literal null this way; use agenda.clear to remove the whole key. Absent or false replaces the blob."),
				},
				"required": []string{"session_key", "key", "value"},
			},
		},
		{
			"name":        "agenda.clear",
			"description": "Remove the session-level agenda blob stored under a key. A missing key is a no-op. Pass all: true instead of key to clear every agenda blob for the session in one call.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"key":         stringProperty("Agenda blob name to remove. Omit when all: true."),
					"all":         boolProperty("When true, clear every agenda blob for the session. key is ignored."),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        "agenda.list",
			"description": "Enumerate current agenda blob keys for a session, each with a short one-line summary, without needing to guess key names from tool descriptions.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        "git.resolve_impl_branch",
			"description": "Resolve a ticket's canonical implementation branch before worktree provisioning. Pure name resolution: base is the exact run base/current branch (including goal/* or impl/*); no branch is created, and it does not inspect whether the branch exists or has landed (worktree.acquire and route.resolve_implement decide recreate-or-block). Uses the same merge-root and ticket identity authority as route.resolve_implement.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty("Caller's ws session key."),
					"ticket_stem": stringProperty("Ticket identity to derive."),
					"base":        stringProperty("Exact base/current branch for the run; must not be detached."),
					"format":      stringProperty("Use json for structured output; default compact text."),
				},
				"required": []string{"session_key", "ticket_stem", "base"},
			},
		},
		{
			"name":        "route.resolve_implement",
			"description": "Inner step of the ticket-worker playbook; not a direct entry point — params are constructed by that playbook. Resolves normalized implementation facts and observed Git branch state into one deterministic implementation verdict, stores the 'implement' agenda blob, and replaces the todo list with the derived implement checklist.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"params": map[string]any{
						"type":        "object",
						"description": "Opaque implementation-routing input, constructed by the ticket-worker playbook. Inner step of that playbook; not a direct entry point — see its route step for the full field set.",
					},
				},
				// Open top level: the unwrapped typed call shape (target,
				// policy, facts, format as bare arguments) is a live caller
				// form, so names outside properties are the handler's to judge.
				"additionalProperties": true,
				"required":             []string{"session_key"},
			},
		},
		{
			"name":        "todo.add",
			"description": "Add a pending step to the session's ordered todo checklist with a caller-provided key (unique within the active list) and title. position defaults to \"end\" (append); \"before\"/\"after\" insert relative to ref_key, which is required for those positions and rejected for \"end\". Erased keys are reusable.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"key":         stringProperty("Caller-provided item key. Normalized to lowercase; accepts letters, digits, '.', '_', and '-'; leading or trailing whitespace is rejected; unique within the active list after normalization."),
					"title":       stringProperty("Human-facing item title."),
					"instruction": nullableStringProperty("Optional full instruction prose for this item. Null or omit to leave unset."),
					"position":    enumStringProperty(`Where to add the item. Defaults to "end" (append). "before"/"after" require ref_key; "end" must not carry one.`, []string{"end", "before", "after"}),
					"ref_key":     stringProperty("Existing item key to insert before/after. Required when position is before or after; must be omitted when position is end."),
				},
				"required": []string{"session_key", "key", "title"},
			},
		},
		{
			"name":        "todo.check",
			"description": "Mark a step on the session's ordered todo checklist as pending, wip, done, or defer. Session context and rationale belong in agenda.set, not todo. Successful raw/text output includes a full ordered checkpoint todo rendering with instructions only for adjacent actionable items; compact rows with hidden instructions get an indented ...+ marker.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"key":         stringProperty("Item key to update."),
					"status":      enumStringProperty("New status.", []string{"pending", "wip", "done", "defer"}),
				},
				"required": []string{"session_key", "key", "status"},
			},
		},
		{
			"name":        "todo.erase",
			"description": "Remove a step from the session's todo checklist by key. The key becomes reusable afterwards.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"key":         stringProperty("Item key to remove."),
				},
				"required": []string{"session_key", "key"},
			},
		},
		{
			"name":        "todo.clear",
			"description": "Remove all steps from the session's todo checklist, or only done steps when done_only is true (leaving pending, wip, defer).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"done_only":   boolProperty("When true, remove only done items. Defaults to false (remove all)."),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        "todo.list",
			"description": "Show the session's ordered checklist of steps with visible {key} tokens. Session context and rationale belong in agenda.set, not todo. Summary mode (default) shows all pending/wip items plus one adjacent context item on each side of each active block, collapsing the rest to '...'. Full mode shows every item in order.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"mode":        enumStringProperty("Rendering mode. Defaults to summary.", []string{"summary", "full"}),
				},
				"required": []string{"session_key"},
			},
		},
		{
			"name":        "todo.read",
			"description": "Return one step from the session's todo checklist as a full JSON payload, including nullable instruction.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"key":         stringProperty("Item key to read."),
				},
				"required": []string{"session_key", "key"},
			},
		},
		{
			"name":        "todo.reorder",
			"description": "Reorder steps in the session's todo checklist: move the contiguous span [from_key … to_key] as a block to before or after ref_key. ref_key must lie outside the span.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty(sessionKeyPropertyDescription),
					"span": map[string]any{
						"type":        "object",
						"description": "Contiguous span to move, by key.",
						"properties": map[string]any{
							"from_key": stringProperty("First item key of the span."),
							"to_key":   stringProperty("Last item key of the span."),
						},
						"required": []string{"from_key", "to_key"},
					},
					"position": map[string]any{
						"type":        "object",
						"description": "Destination relative to a ref_key. Set exactly one of before or after.",
						"properties": map[string]any{
							"before": stringProperty("Move the span before this ref_key."),
							"after":  stringProperty("Move the span after this ref_key."),
						},
					},
				},
				"required": []string{"session_key", "span", "position"},
			},
		},
		{
			"name":        "api.list",
			"description": "Return sorted local API documentation cache domain names under ai-docs/.deps.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
	}
	toolList = append(toolList, execFSWebTools()...)
	toolList = append(toolList, configTools()...)
	toolList = append(toolList, gitWorktreeTools()...)
	toolList = append(toolList,
		map[string]any{
			"name":        "project_tree",
			"description": "Render the ws project document map and active ticket inventory.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		map[string]any{
			"name":        "infra.read",
			"description": "Read a bundled ws infra document by bare stem or filename.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]string{
						"type":        "string",
						"description": "Infra document stem or filename, for example impl-playbook.",
					},
				},
				"required": []string{"name"},
			},
		},
		map[string]any{
			"name":        "convention.read",
			"description": "Read a bundled ws convention document by bare stem or filename.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]string{
						"type":        "string",
						"description": "Convention document stem or filename, for example ticket-conventions.",
					},
				},
				"required": []string{"name"},
			},
		},
	)
	toolList = append(toolList, noteTools()...)
	toolList = append(toolList, boardTrackerTools()...)
	toolList = append(toolList, mailboxCronDashboardTools()...)
	toolList = append(toolList, ticketReviewPathTools()...)
	toolList = append(toolList,
		map[string]any{
			"name":        "workflow_manual",
			"description": "Render and restore the ws workflow primitives manual and session state for a lead session_key. An unresolvable key returns a fail-loud notice and never mints a new key. Lead-only.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty("Required. Your lead session key."),
					"root":        stringProperty("Optional absolute Git worktree root. When provided alongside the fresh-bootstrap sentinel, the handler mints a lead session key and returns it inline, eliminating the separate ferrule call."),
				},
				"required": []string{"session_key"},
			},
		},
		map[string]any{
			"name":        "workflow_state",
			"description": "Return only the Session State section (agenda/todos) for a lead session_key, with no manual reference text. A cheap alternative to workflow_manual for a caller that only needs 'what's my key and current state', costly right after compaction or during lead-revive. An unresolvable key returns the same fail-loud notice as workflow_manual and never mints a new key. Lead-only; workflow_manual itself is unchanged.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key": stringProperty("Required. Your lead session key."),
				},
				"required": []string{"session_key"},
			},
		},
		map[string]any{
			"name":        "playbook.read",
			"description": "Return a playbook's rendered procedure text inline (harness-aware, includes resolved, declared variables substituted). Available in both full and agentless product modes.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":        stringProperty("Playbook name (bare stem resolvable by the rsrc loader)."),
					"context":     map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Optional caller-supplied substitution values for variables declared in the playbook's frontmatter."},
					"session_key": stringProperty("Optional caller's ws session key. When provided, prompt override-points resolve against the session's layered config; omit to render seed defaults."),
				},
				"required": []string{"name"},
			},
		},
		map[string]any{
			"name":        "playbook.render",
			"description": "Render a playbook to a worktree-scoped tmp file and return its path, its recommended tier when the playbook or tier_override names one, and the config-resolved model and effort for it. A lead caller's render splices a minted child session key into the body. A top-level lead render of delegate-implementer also reserves an empty plan file under ai-docs/.plans/ and returns its path as a final plan-path: line.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session_key":   stringProperty(sessionKeyPropertyDescription),
					"name":          stringProperty("Playbook name (bare stem)."),
					"context":       map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": `Values for the playbook's frontmatter variables. For delegate-implementer, plan_stem names the reserved plan (default "delegate").`},
					"root_override": stringProperty("Delegate worktree path: the tmp file and child key bind to its Git worktree root."),
					"tier_override": stringProperty("small, medium, large, or xlarge: replaces the playbook's tier for this render. Unknown tiers are rejected."),
				},
				"required": []string{"name"},
			},
		},
	)
	toolList = append(toolList, sessionHireTools()...)
	toolList = append(toolList, userCommandTools()...)
	toolList = append(toolList, companionTools()...)
	toolList = append(toolList, memoTools()...)
	toolList = append(toolList, delegationTools()...)
	toolList = append(toolList, daemonControlTools()...)
	toolList = append(toolList, convTools()...)
	return withSessionKeyToolSchemas(append(toolList, agentToolDefinitions()...))
}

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
		"exec.run", "exec.stop", "exec.tail", "exec.list", "exec.write",
		"fs.read", "fs.grep", "fs.list",
		"git.status", "git.diff", "git.log", "git.merge_base", "git.merge_plan", "git.commit", "git.merge",
		"rationale.query", "git.followups",
		"project_tree",
		"review.marker", "review.stamp",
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

func nullableStringProperty(description string) map[string]any {
	return map[string]any{
		"type":        []string{"string", "null"},
		"description": description,
	}
}

func stringArrayProperty(description string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": description,
		"items": map[string]string{
			"type": "string",
		},
	}
}

func enumStringProperty(description string, values []string) map[string]any {
	return map[string]any{
		"type":        "string",
		"description": description,
		"enum":        values,
	}
}

// enumStringOrArrayProperty returns an inputSchema property accepting either
// a single enum string or an array of that same enum, via "anyOf" — the
// shape note.query's "layer" argument needs (optional, single-or-array)
// and no existing helper here covers, since every other enum property in
// this file is single-shape only.
func enumStringOrArrayProperty(description string, values []string) map[string]any {
	return map[string]any{
		"description": description,
		"anyOf": []any{
			enumStringProperty("", values),
			map[string]any{
				"type":  "array",
				"items": enumStringProperty("", values),
			},
		},
	}
}

func nullableEnumStringProperty(description string, values []string) map[string]any {
	enumValues := make([]any, 0, len(values)+1)
	for _, value := range values {
		enumValues = append(enumValues, value)
	}
	enumValues = append(enumValues, nil)
	return map[string]any{
		"type":        []string{"string", "null"},
		"description": description,
		"enum":        enumValues,
	}
}

// scopeSchemaProperty returns the shared MCP inputSchema fragment for the
// scope argument consumed by every scope-aware config tool. Callers embed this
// into their tool's properties map under the "scope" key. The fragment uses the
// canonical scope enum from wsconfig so the definition stays in one place.
func scopeSchemaProperty() map[string]any {
	return enumStringProperty(
		`Optional config scope to target. Omit to use the item's declared default scope (usually "project"). `+
			`"session" stores in the current session only; "project" stores in the per-project config; `+
			`"global" stores in the cross-project ~/.ws/config.json.`,
		wsconfig.ScopeSchemaEnum(),
	)
}

func numberProperty(description string) map[string]string {
	return map[string]string{
		"type":        "number",
		"description": description,
	}
}

func integerProperty(description string) map[string]string {
	return map[string]string{
		"type":        "integer",
		"description": description,
	}
}

func boolProperty(description string) map[string]string {
	return map[string]string{
		"type":        "boolean",
		"description": description,
	}
}

// stringOrObjectProperty returns an inputSchema property accepting either a
// string or a free-form object via "anyOf" — config.tune's polymorphic value,
// a string for scalar knobs and prompt text and an object for agents.tier.
// The type is spelled out rather than omitted: model-server tool-call parsers
// fall back to emitting a JSON-encoded string for a parameter with no declared
// "type", so an untyped value delivered agents.tier's object as a string. The
// "anyOf" form is used over a type array because some provider schema
// converters accept only the former. The object branch stays bare; field shape
// is validated server-side.
func stringOrObjectProperty(description string) map[string]any {
	return map[string]any{
		"description": description,
		"anyOf": []any{
			map[string]any{"type": "string"},
			map[string]any{"type": "object"},
		},
	}
}

// objectProperty describes a free-form JSON object parameter (no fixed property
// schema), used for arbitrary payloads such as ws.agenda.set value blobs.
func objectProperty(description string) map[string]any {
	return map[string]any{
		"type":        "object",
		"description": description,
	}
}

// objectArrayProperty describes an array-of-objects parameter without pinning a
// per-item schema, used for typed enter-payload lists such as active_agents.
func objectArrayProperty(description string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": description,
		"items":       map[string]any{"type": "object"},
	}
}
