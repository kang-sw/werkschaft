package mcp

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
)

func execFSWebTools() []map[string]any {
	return []map[string]any{
		{
			"name":        "exec.spawn",
			"description": "Start a durable structured command job using argv, with bounded inline output when it completes quickly (unavailable to read-only workers).",
			"inputSchema": execSpawnSchema(),
		},
		{
			"name":        "exec.shell",
			"description": "Run a shell line (Bash; Git Bash on Windows) via cmd (optional cwd, async, stdin_open; read-only workers: this form and allowlisted read commands only). Waits up to the execution window, then returns an exec id and reports completion as a message; async returns immediately. Legacy form: command, working_dir, shell. Do not mix forms.",
			"inputSchema": execShellSchema(),
		},
		{
			"name":        "exec.run",
			"description": "Run one program with its arguments directly, without a shell (read-only workers may run only allowlisted read commands). It waits up to the execution window, then answers with an exec id it keeps running under; async returns that id at once. A job that outlives its call reports its completion to this conversation as a message.",
			"inputSchema": execRunSchema(),
		},
		{
			"name":        "exec.stop",
			"description": "Stop a running exec job and its whole process group, keeping its output.",
			"inputSchema": execIDSchema(),
		},
		{
			"name":        "exec.tail",
			"description": "Read an exec job's trailing output (default) or forward from optional from_byte, with status and byte offsets. Defaults to 4096 bytes; at most 65536 bytes per call.",
			"inputSchema": execTailSchema(),
		},
		{
			"name":        "exec.list",
			"description": "List this conversation's running and recent exec jobs.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "exec.write",
			"description": "Write text to a running exec job launched with stdin_open: true. Set eof to close stdin after the text.",
			"inputSchema": execWriteSchema(),
		},
		{
			"name":        "fs.read",
			"description": "Read a text file's lines, numbered from one. offset is how many lines to skip and limit how many to return (default 200, at most 2000). A binary file is refused. The reply holds at most 4 KiB and says where to continue when cut.",
			"inputSchema": fsReadSchema(),
		},
		{
			"name":        "fs.grep",
			"description": "Search a file, or every text file under a directory, for lines matching a regular expression (RE2 syntax). Matches come back as path:line:text with one-based line numbers; binary files and .git directories are skipped, and glob filters file names. At most 100 matches and 4 KiB per reply, with the cut said.",
			"inputSchema": fsGrepSchema(),
		},
		{
			"name":        "fs.list",
			"description": "List a directory's entries, sorted, with a trailing / on directories; glob filters names. At most 500 entries and 4 KiB per reply, with the cut said.",
			"inputSchema": fsListSchema(),
		},
		{
			"name":        "fs.edit",
			"description": "Apply unique, non-overlapping exact text replacements to a file and return a unified diff.",
			"inputSchema": fsEditSchema(),
		},
		{
			"name":        "fs.write",
			"description": "Create a file and any missing parent directories, or replace an existing file's entire contents.",
			"inputSchema": fsWriteSchema(),
		},
		{
			"name":        "web.fetch",
			"description": "Fetch one public HTTP or HTTPS URL and return bounded readable text (HTML reduced to text, private and loopback addresses refused, no cookies or credentials sent).",
			"inputSchema": webFetchSchema(),
		},
		{
			"name":        "exec.status",
			"description": "Return lifecycle status and stream sizes for a durable exec job.",
			"inputSchema": execKeySchema(),
		},
		{
			"name":        "exec.result",
			"description": "Return terminal exec job metadata and at most the fixed 4096-byte inline output budget; positive timeout_seconds waits for completion.",
			"inputSchema": execResultSchema(),
		},
		{
			"name":        "exec.abort",
			"description": "Best-effort terminate a running exec job while preserving partial output.",
			"inputSchema": execKeySchema(),
		},
		{
			"name":        "exec.raw.tail",
			"description": "Read bounded tail text from a persisted exec stdout, stderr, or combined stream.",
			"inputSchema": execRawTailSchema(),
		},
		{
			"name":        "exec.raw.read",
			"description": "Read bytes from a persisted exec stream with offset continuation.",
			"inputSchema": execRawReadSchema(),
		},
		{
			"name":        "exec.raw.grep",
			"description": "Search persisted exec streams with literal matching by default and opt-in regex mode.",
			"inputSchema": execRawGrepSchema(),
		},
	}
}

func configTools() []map[string]any {
	return []map[string]any{
		{
			"name":        "config.list",
			"description": "Return the current ws configuration in one read-only view: the resolved config path and per-scope override resolution (session, project, global, builtin) plus the full tuning-knob catalog (each knob's writer, schema-derived field options, allowed/default scope, harness applicability, and current value). Use this to discover every supported config.tune key and its exact write contract. When session_key is supplied, session-scope overrides are included and annotated.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"format":        stringProperty(formatPropertyDescription),
					"session_key":   stringProperty("Optional lead session key. When supplied, resolved override scopes and session-scope prompt overrides are included in the output."),
					"root_override": stringProperty("Optional rsrc root override (test/advanced use); when omitted the shipped rsrc tree is scanned."),
				},
			},
		},
		{
			"name":        "config.tune",
			"description": "Write one ws config knob by key. Call config.list first for each key's value domain, scopes, and harness variance. value is a string for scalar knobs, {tier, backend, model, effort} for agents.tier (a harness bucket refuses another harness's backend; route cross-harness via agent.tier_routing, whose project-only \"bare\" map re-points bare sizes), and a profile object for worktree.profile.<name>. scope repo writes .ws-workflow/config.json unstaged: add the reported path to your next git.commit. Lead-only.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":         stringProperty("Knob key, e.g. workflow.prefer_subagent, agents.tier, prompt.<pointId>, worktree.profile.<name>."),
					"value":       stringOrObjectProperty("New value (see the description)."),
					"scope":       enumStringProperty("Storage scope; defaults to the key's declared scope.", wsconfig.ScopeSchemaEnum()),
					"harness":     stringProperty("For keys that vary by harness: claude, codex, pi, agy, or *. Defaults to this session's harness."),
					"reset":       boolProperty("Drop the override to the default; agents.tier takes value {tier}, other keys none."),
					"session_key": stringProperty("Your ws session key; required for lead-authority and prompt.* keys and for scope session."),
				},
				"required": []string{"key"},
			},
		},
		{
			"name":        "config.get",
			"description": "Resolve config keys through session (including parents), project, repo, global and builtin scopes. Supply key or nonempty unique keys. Bulk JSON returns ordered per-key results; errors do not fail siblings. Manifest keys return typed values, falling back to defaults with a warning on invalid values; other keys return strings or unset. Text by default; format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":         stringProperty("Legacy single config key to read; mutually exclusive with keys."),
					"keys":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1, "uniqueItems": true, "description": "Config keys to resolve independently in request order; mutually exclusive with key. Entries must be nonblank and unique."},
					"session_key": stringProperty("Optional ws session key. When supplied, session-scope values (including those inherited from the session's parent chain) and the session's committed repo scope take part in resolution."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"oneOf": []any{
					map[string]any{"required": []string{"key"}, "not": map[string]any{"required": []string{"keys"}}},
					map[string]any{"required": []string{"keys"}, "not": map[string]any{"required": []string{"key"}}},
				},
			},
		},
		{
			"name":        "config.resolve_agent",
			"description": "Read-only: resolve a fixed agent tier (small, medium, large, or xlarge) to its {backend, model, effort} under a harness, applying the same fallback chain (harness bucket, then default, then codex) agents.tier/playbook.render use. Reports resolved_from — the bucket that actually answered — so a caller can tell a harness-local hit from a cross-harness fallback. harness defaults to the current session's detected harness (or default when none is detected) when omitted. No session_key required.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tier":    stringProperty("Tier to resolve: small, medium, large, or xlarge; any other agent.spawn tier (a rendered role tier, alias, <harness>.<tier>, or bundle) resolves through agent.tier_routing and reports its trace."),
					"harness": stringProperty("Optional harness selector (e.g. codex, claude, pi). When omitted, defaults to the current session's detected harness, or default when none is known."),
					"format":  stringProperty(formatPropertyDescription),
				},
				"required": []string{"tier"},
			},
		},
	}
}

func gitWorktreeTools() []map[string]any {
	return []map[string]any{
		{
			"name":        "git.status",
			"description": "Return read-only Git branch and worktree status. Defaults to compact text; use format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "git.diff",
			"description": "Return read-only Git diff output. Defaults to stat text; use mode=full for patch content or format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"range":  stringProperty("Optional revision range."),
					"paths":  stringArrayProperty("Optional path filters appended after --."),
					"mode":   enumStringProperty("Diff mode. Defaults to stat.", []string{"full", "stat", "name_only"}),
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "git.log",
			"description": "Return a bounded read-only Git commit log. Defaults to text blocks; use format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"range":        stringProperty("Optional revision range."),
					"limit":        integerProperty("Maximum commits to return. Defaults to 20 and is capped at 100."),
					"include_body": boolProperty("Include commit body text."),
					"format":       stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "git.followups",
			"description": "Read-only. List open (unresolved) commit-anchored follow-ups: ## Follow-ups entries no commit in the same walk resolves under ## Resolves. Walks commit bodies over range, or the full history from HEAD when range is omitted; openness is evaluated as of the range's end. Each row carries id, level, category, content, and the carrying commit's SHA and date. Defaults to compact text; use format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"range":     stringProperty("Optional revision range (e.g. <start>..HEAD). Omitted: full history from HEAD."),
					"category":  enumStringProperty("Optional category filter. Omitted: every category.", wsgit.FollowupCategories),
					"min_level": enumStringProperty("Optional lowest level to include (minor < important < critical). Omitted: every level.", wsgit.FollowupLevels),
					"format":    stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "rationale.query",
			"description": "Search commit rationale and ticket decisions by text, paths, site or pickaxe; quotes group by ticket thread.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":        stringProperty("BM25 query; combines with addressing."),
					"paths":        stringArrayProperty("Commit, ticket or thread path globs."),
					"site":         stringProperty("git log -L: path:/regex/,+N (default +10) or path#Lstart-Lend; excludes paths and pickaxe."),
					"occurrence":   integerProperty("Regex match; default 1."),
					"pickaxe":      stringProperty("git log -S string; excludes paths and site."),
					"since":        stringProperty("YYYY-MM-DD, inclusive."),
					"until":        stringProperty("YYYY-MM-DD, inclusive."),
					"stems":        stringArrayProperty("These ticket threads only."),
					"exclude_stem": stringProperty("Exclude this stem's records and commits naming only it."),
					"kinds":        stringArrayProperty("commit, ticket. Default both."),
					"order":        enumStringProperty("Default: relevance with query, else time.", []string{"relevance", "time"}),
					"limit":        integerProperty("Default 30, max 100."),
					"format":       stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "git.merge_base",
			"description": "Return the read-only Git merge-base hash for two revisions. Defaults to text; use format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"base":   stringProperty("Base revision."),
					"head":   stringProperty("Head revision."),
					"format": stringProperty(formatPropertyDescription),
				},
				"required": []string{"base", "head"},
			},
		},
		{
			"name":        "git.merge_plan",
			"description": "Plan serial Git integration and independent conflict repairs from local branch snapshots. Read-only. Defaults to text; use format=json for full paths and snapshot OIDs.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"branches":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1, "maxItems": 32, "uniqueItems": true, "description": "Local source branch names."},
					"target":         stringProperty("Local target branch. Defaults to the current branch."),
					"check_overlaps": map[string]any{"type": "boolean", "default": true, "description": "Include automatically merged shared paths."},
					"format":         map[string]any{"type": "string", "enum": []string{"text", "json"}, "default": "text"},
				},
				"required": []string{"branches"},
			},
		},
		{
			"name":        "git.merge",
			"description": "Lead-only. Merge a local branch with --no-ff; needs a clean index, leaves target checked out. Deletes merged impl/* and goal/* sources. Main/master needs release_target_override and refusal OIDs. In review.watermark_mode require, overdue review-track merges need a committed sweep/reset stamp or a user-approved pinned watermark_override with reason. Conflicts stay on target for lead-delegate. Relay size advisories to the user; do not split files yourself.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"branch":                  stringProperty("Source; defaults to current branch. impl/* must be impl/root/stem."),
					"target":                  stringProperty("Target; defaults to source impl/root/stem's root, else required."),
					"release_target_override": map[string]any{"type": "boolean", "default": false, "description": "Acknowledge main/master policy; requires both OIDs, never waives must-resolve findings."},
					"watermark_override":      map[string]any{"type": "boolean", "default": false, "description": "One-merge review watermark bypass, only on explicit user approval; requires a non-empty reason and both refusal OIDs. Does not waive release-target policy."},
					"reason":                  stringProperty("User-approved reason for watermark_override."),
					"expected_source_oid":     stringProperty("The refusal's source_oid."),
					"expected_target_oid":     stringProperty("The refusal's target_oid."),
					"title":                   stringProperty("Merge commit title."),
					"description":             stringProperty("Merge commit description."),
					"ai_context":              stringArrayProperty("AI Context bullets."),
					"updated_tickets":         stringArrayProperty("Ticket updates."),
					"format":                  stringProperty(formatPropertyDescription),
				},
				"required": []string{"title", "ai_context"},
			},
		},
		{
			"name":        "git.commit",
			"description": "Workflow-aware commit of explicit paths.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"paths":           stringArrayProperty("Only these paths are staged."),
					"title":           stringProperty("Commit title."),
					"description":     stringProperty("Body before AI Context."),
					"ai_context":      stringArrayProperty("AI Context bullets."),
					"updated_tickets": stringArrayProperty("Omit to detect staged moves and Result/Edition headings."),
					"followups": map[string]any{
						"type":        "array",
						"description": "Root lead only: ownerless work; IDs in order.",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"level":    enumStringProperty("Ascending severity.", wsgit.FollowupLevels),
								"category": enumStringProperty("Category.", wsgit.FollowupCategories),
								"content":  stringProperty("One-line summary and location."),
							},
							"required": []string{"level", "category", "content"},
						},
					},
					"resolves":        stringArrayProperty("IDs to resolve; unknown IDs warn."),
					"expected_branch": stringProperty("Expected branch from memory, not HEAD; refuses mismatch or detached HEAD."),
					"format":          stringProperty(formatPropertyDescription),
				},
				"required": []string{"paths", "title", "ai_context", "expected_branch"},
			},
		},
		{
			"name":        "worktree.acquire",
			"description": "Lead or agent (not leaf/read-only). Provision a pooled Git worktree of a named profile: reuse an idle one or create one, create target_branch on base when absent and check it out, reset the tree, run the profile's hooks, and mint a key bound to it at the caller's scope; agent.spawn there mints the child its own. Use it, not raw git worktree add, and release it. Refused when it would hide the ticket board its commit tracks; a failing hook quarantines it and fails the call. A result nudge lists stale worktrees for the user to judge (worktree.remove). Profiles: full, housekeeping (ai-docs only), worktree.profile.<name> (config.list). Text by default.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"base":          stringProperty("Commit-ish the branch is created on."),
					"target_branch": stringProperty("Branch to create (when absent) and check out in the worktree, e.g. impl/<parent>/<slug>. Omit to check out base itself; base must then be a local branch not checked out in another worktree."),
					"profile":       stringProperty("Profile name, e.g. full or housekeeping, or a project profile from config.list. Reuse requires the same profile."),
					"format":        stringProperty(formatPropertyDescription),
				},
				"required": []string{"base", "profile"},
			},
		},
		{
			"name":        "worktree.release",
			"description": "Lead or agent (not leaf/read-only). Return a worktree to the pool by path or worker key: run pre_release hooks, reset --hard and clean -ffdx (discarding uncommitted and unpreserved ignored files), detach HEAD, record preserved size and remove its lease. Hook failure leaves it leased. Does not delete the worktree or retire the key. The caller's key must be the lease's worker or acquirer, or an ancestor of the acquirer (path alone suffices). Refuses another holder's lease, a dirty unleased worktree, or child agents bound since its last release unless forced. Agents bound before a release no longer launch, wake or resume there. Text by default.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":   stringProperty("Absolute worktree path to release. Provide path or key."),
					"key":    stringProperty("A worker session key bound to the worktree to release. Provide path or key. Names the worktree; authority only for a root lead."),
					"force":  boolProperty("Root lead only. Release another holder's lease, a dirty unleased worktree, or one with bound child agents (their turns are interrupted). Confirm the owner and children are gone or agreed first; uncommitted work is discarded."),
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "worktree.remove",
			"description": "Lead-only. Delete a pooled worktree: refuse a dirty one, one whose checked-out branch holds commits no other branch reaches, one whose detached HEAD holds commits no ref reaches, the primary worktree, a path outside the owned pool, a leased one active more recently than worktree.nudge_stale_days, and one still occupied by bound agents; then run its profile's pre_remove hooks (a failure leaves it in place; skipped with a note when the profile no longer resolves), move it into the pool's .trash (a failed move changes nothing) and unregister it with its lease and profile marker, clearing any quarantine; files are deleted in the background. An unregistered pool directory holding only empty directories is cleaned up the same way. Keeps the checked-out branch. Identify it by path or by a worker session key bound to it. Returns the path, profile, kept branch, and each hook run (argv, scope, exit code). Defaults to text; use format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":   stringProperty("Absolute worktree path to remove. Provide path or key."),
					"key":    stringProperty("A worker session key bound to the worktree to remove. Provide path or key."),
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "worktree.list",
			"description": "Lead-only, read-only. List the pooled worktrees worktree.release accepts (the primary worktree and foreign worktrees are excluded; records whose directory is gone are skipped) with facts per worktree: path; branch, or detached (JSON branch null); dirty or clean, counting untracked files; HEAD's commit time; the newest mtime over the paths git status reports (dirty only); and the worktree lease written by worktree.acquire — worker_key, parent_key, acquired_at, and each key record's mtime, or record missing (JSON null) when the record was pruned — or no lease record (JSON worktree_lease null) when the worktree was released or acquired before worktree leases existed. Key records are read without refreshing their mtime. Facts only: it gives no stale or alive verdict; judging whether a holder is done is the reader's call. A clean entry carries a release nudge; a dirty entry carries none. Defaults to text; use format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
	}
}

// execSpawnSchema is the legacy direct-execution entry point's schema.
func execSpawnSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"working_dir": stringProperty("Command working directory. Defaults to the resolved ws worktree root; relative paths resolve beneath that root."),
		"env":         execEnvProperty(),
		"stdin":       stringProperty("Text stdin for the process."),
		"cmd":         stringProperty("Executable argv0 to run; not a shell command line."),
		"args":        stringArrayProperty("Optional argv arguments."),
	}, "required": []string{"cmd"}}
}

// execEnvProperty is the environment overlay every exec launch accepts.
func execEnvProperty() map[string]any {
	return map[string]any{"type": "object", "additionalProperties": map[string]string{"type": "string"}, "description": "Environment variable overlay."}
}

// The exec.shell argument families. The schema declares their union at the
// top level, since a top-level oneOf is not accepted by every harness's tool
// schema reader; the argument precheck (execShellFamily) enforces one family
// per call.
var (
	execShellLegacyOnly = []string{"command", "working_dir", "shell"}
	execShellNewOnly    = []string{"cmd", "cwd", "async", "stdin_open"}
)

const execStdinDescription = "Text written to stdin, which then closes. Stdin closes immediately by default."
const execStdinOpenDescription = "Keep stdin open for exec.write. Omit stdin when setting this to true."

func execShellSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"cmd":         stringProperty("Shell line (new form)."),
		"cwd":         stringProperty("Working dir, default worktree root (new form)."),
		"async":       boolProperty("Return exec id immediately (new form)."),
		"command":     stringProperty("Shell command (legacy form)."),
		"working_dir": stringProperty("Working dir, default worktree root (legacy form)."),
		"shell":       stringProperty("Explicit shell executable (legacy form)."),
		"env":         execEnvProperty(),
		"stdin":       stringProperty("Text written to stdin before closing it."),
		"stdin_open":  boolProperty("Keep stdin open for exec.write; omit stdin (new form)."),
	}}
}

func execRunSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"exe":        stringProperty("The program to run: a name looked up on PATH, or a path. Not a shell line; use exec.shell for one."),
		"args":       stringArrayProperty("Arguments passed to the program as given, without shell parsing."),
		"cwd":        stringProperty("Working directory. Defaults to the session's worktree root; a relative path resolves beneath it."),
		"env":        execEnvProperty(),
		"stdin":      stringProperty(execStdinDescription),
		"stdin_open": boolProperty(execStdinOpenDescription),
		"async":      boolProperty("Answer with the exec id at once instead of waiting up to the execution window."),
	}, "required": []string{"exe"}}
}

func execIDSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{"exec_id": stringProperty("The exec id a launch answered with.")}, "required": []string{"exec_id"}}
}

func execTailSchema() map[string]any {
	s := execIDSchema()
	props := s["properties"].(map[string]any)
	props["bytes"] = integerProperty("How many output bytes to read. Defaults to 4096; at most 65536 bytes per call.")
	props["from_byte"] = integerProperty("Optional 0-based absolute byte offset (>= 0) to read forward from. Clamps to the earliest retained byte if evicted; at or beyond the output end returns empty. Omit to read the trailing slice.")
	return s
}

func execWriteSchema() map[string]any {
	s := execIDSchema()
	props := s["properties"].(map[string]any)
	props["data"] = stringProperty("Text written to the job's stdin.")
	props["eof"] = boolProperty("Close the job's stdin after data.")
	s["required"] = []string{"exec_id", "data"}
	return s
}

func execKeySchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{"exec_key": stringProperty("Durable exec job key.")}, "required": []string{"exec_key"}}
}

func execResultSchema() map[string]any {
	s := execKeySchema()
	props := s["properties"].(map[string]any)
	props["timeout_seconds"] = numberProperty("Maximum seconds to wait for a running job to become terminal. Omit or set 0 for non-blocking behavior.")
	return s
}

func execRawTailSchema() map[string]any {
	s := execKeySchema()
	props := s["properties"].(map[string]any)
	props["stream"] = enumStringProperty("Stream to read. Defaults to stdout.", []string{"stdout", "stderr", "combined"})
	props["lines"] = integerProperty("Number of tail lines. Defaults to 40 and is capped.")
	return s
}
func execRawReadSchema() map[string]any {
	s := execKeySchema()
	props := s["properties"].(map[string]any)
	props["stream"] = enumStringProperty("Stream to read. Defaults to stdout.", []string{"stdout", "stderr", "combined"})
	props["offset"] = integerProperty("Byte offset. Defaults to 0.")
	props["limit"] = integerProperty("Maximum bytes to read. Defaults to 4096 and is capped.")
	return s
}
func execRawGrepSchema() map[string]any {
	s := execKeySchema()
	props := s["properties"].(map[string]any)
	props["stream"] = enumStringProperty("Stream to search. Defaults to stdout.", []string{"stdout", "stderr", "combined"})
	props["pattern"] = stringProperty("Search pattern. Literal unless regex is true.")
	props["before"] = integerProperty("Context lines before each match.")
	props["after"] = integerProperty("Context lines after each match.")
	props["max_matches"] = integerProperty("Maximum matches to return.")
	props["regex"] = boolProperty("Treat pattern as a regular expression when true.")
	s["required"] = []string{"exec_key", "pattern"}
	return s
}

// fsPathProperty is the path every fs.* tool reads.
func fsPathProperty(what string) map[string]string {
	return stringProperty(what + " A relative path resolves beneath the session's worktree root; an absolute path is read as given.")
}

func fsReadSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path":   fsPathProperty("The file to read."),
		"offset": integerProperty("How many lines to skip before the first returned line. Defaults to 0."),
		"limit":  integerProperty("How many lines to return. Defaults to 200; at most 2000."),
	}, "required": []string{"path"}}
}

func fsGrepSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"pattern": stringProperty("The regular expression (RE2 syntax) a line must match."),
		"path":    fsPathProperty("The file or directory to search."),
		"glob":    stringProperty("Optional file-name pattern (for example *.go) a searched file's name must match."),
	}, "required": []string{"pattern", "path"}}
}

func fsListSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path": fsPathProperty("The directory to list."),
		"glob": stringProperty("Optional name pattern (for example *.md) an entry's name must match."),
	}, "required": []string{"path"}}
}

func fsEditSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path": stringProperty("File to edit, absolute or relative to your working directory."),
		"edits": map[string]any{
			"type": "array", "minItems": 1,
			"items": map[string]any{"type": "object", "properties": map[string]any{
				"oldText": stringProperty("Text to replace, occurring exactly once in the original file."),
				"newText": stringProperty("Replacement text."),
			}, "required": []string{"oldText", "newText"}},
		},
	}, "required": []string{"path", "edits"}}
}

func fsWriteSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"path":    stringProperty("File to write, absolute or relative to your working directory."),
		"content": stringProperty("Complete file contents."),
	}, "required": []string{"path", "content"}}
}

func webFetchSchema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{
		"url": stringProperty("Public http:// or https:// URL to fetch."),
	}, "required": []string{"url"}}
}
