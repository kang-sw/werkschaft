package mcp

func ticketReviewPathTools() []map[string]any {
	return []map[string]any{
		{
			"name":        "tickets.query",
			"description": "Find tickets. ticket_stem alone resolves any status or errors; other arguments run discovery, paginated by offset and limit. Flags unmet blocked-by (single-ticket only), ## Blocked headings (advisory), and, where enabled, assignee and lease.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"statuses":             stringArrayProperty("Scan: ready, todo, idea, done, dropped."),
					"include_done":         boolProperty("Discovery also scans .done/."),
					"include_dropped":      boolProperty("Discovery also scans .dropped/."),
					"query":                stringProperty("Case-insensitive text query."),
					"ticket_stem":          stringProperty("Exact stem; alone resolves that ticket."),
					"mentions_ticket_stem": stringProperty("Must mention this ticket stem."),
					"assigned_to_me":       boolProperty("Drop others' tickets (assignee flag on)."),
					"unleased_or_mine":     boolProperty("Keep unleased or your tickets; drop those closed on origin (ownership index on)."),
					"offset": map[string]any{
						"type":        "integer",
						"description": "Page offset.",
						"default":     0,
						"minimum":     0,
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Discovery page size.",
						"default":     50,
						"minimum":     1,
						"maximum":     200,
					},
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "tickets.close",
			"description": "Close a ticket to .done/ (status=done) or .dropped/ (status=dropped), writing the dated frontmatter field and optionally appending a ## Resolution section. Stages the change set atomically (frontmatter write -> git add -> git mv); does not commit. With the origin ticket ownership index, a lease held by another person (email) or another clone refuses the call unless dangerously_override_lease_status is true with a non-empty reason; a lease held by another track of the same clone proceeds with a warning, and the lease never moves.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"stem":                              stringProperty("Ticket stem (YYMMDD-category-name)."),
					"status":                            stringProperty("Close target: done or dropped."),
					"resolution":                        stringProperty("Append a ## Resolution (today) section with this text."),
					"dangerously_override_lease_status": boolProperty("With the origin ticket ownership index, proceed although another person (email) or another clone holds the ticket's lease; the lease stays with its holder and the index records the actor and reason. Set only on the user's explicit instruction; requires a non-empty reason. Ignored in a project without the index."),
					"reason":                            stringProperty("Why the lease guard is overridden. Required with dangerously_override_lease_status."),
				},
				"required": []string{"stem", "status"},
			},
		},
		{
			"name":        "review.marker",
			"description": "Read the review-watermark ledger's frontier entry — the last clearing (pass/concern/bootstrap) entry; a trailing block/routed tail does not advance it — as base..head: verdict[ -> ref]. Optional bootstrap=true creates a baseline entry at current HEAD when no entry exists yet (idempotent on repeat) — the only caller-opted-in bootstrap trigger; a bare marker read never bootstraps. Defaults to compact text; use format=json for structured base/head/verdict/ref/found output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"bootstrap": boolProperty("When true and no ledger entry exists, create a baseline bootstrap entry at current HEAD. No-op (returns the existing entry) when one already exists."),
					"format":    stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "review.stamp",
			"description": "Append a verdict entry to the review-watermark ledger, recording a completed sweep over base..head. Verdict is one of pass, concern, block, routed, bootstrap; ref is required when verdict is block. With user approval, bootstrap + ref debt-reset accepts accumulated history unreviewed, including at the release gate.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"base":    stringProperty("Reviewed range's base commit (SHA-shaped)."),
					"head":    stringProperty("Reviewed range's head commit (SHA-shaped)."),
					"verdict": stringProperty("One of: pass, concern, block, routed, bootstrap."),
					"ref":     stringProperty("Routed ticket stem for block; debt-reset with bootstrap for a user-approved acceptance of unreviewed history; optional otherwise."),
				},
				"required": []string{"base", "head", "verdict"},
			},
		},
		{
			"name":        "tickets.move",
			"description": "Move a ticket along idea <-> todo <-> ready; stages atomically, does not commit. Ready rejects epic, research and workset tickets (board artifacts, never execution targets) and tickets with a ## Open Decision Queue outside fenced code. Ready promotion and epic todo settlement resolve sage-review posture from config; actionable todo is ungated. With the ownership index, a lease held by another person (email) or another clone refuses unless dangerously_override_lease_status is true with a non-empty reason; a lease held by another track of the same clone warns; the lease never moves.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"stem":                              stringProperty("Ticket stem (YYMMDD-category-name)."),
					"to":                                stringProperty("Target status: idea, todo, or ready."),
					"dangerously_override_lease_status": boolProperty("With the origin ticket ownership index, proceed although another person (email) or another clone holds the ticket's lease; the lease stays with its holder and the index records the actor and reason. Set only on the user's explicit instruction; requires a non-empty reason. Ignored in a project without the index."),
					"reason":                            stringProperty("Why the lease guard is overridden. Required with dangerously_override_lease_status."),
				},
				"required": []string{"stem", "to"},
			},
		},
		{
			"name":        "tickets.create_empty",
			"description": "Create a dated empty ticket stub with title and applicable sage-review posture; populate via tickets.template. With the assignee-aware flag on, set_assignee defaults to caller's git email; false leaves unassigned, array assigns emails. Warns if outside sparse-checkout scope (git drops it after commit). Returns path and promotion tip; does not stage or commit.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"stem":          stringProperty("Semantic ticket stem without date prefix (e.g. feat-foo-bar). Authoring categories: feat, bug, refactor, chore, research, epic."),
					"initial_state": stringProperty("Ticket status: idea, todo, or ready."),
					"set_assignee": map[string]any{
						"description": "When assignee-aware: true (default) stamps caller's git email if set; false leaves unassigned; array assigns these emails.",
						"oneOf": []any{
							map[string]any{"type": "boolean"},
							map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						},
					},
				},
				"required": []string{"stem", "initial_state"},
			},
		},
		{
			"name":        "tickets.template",
			"description": "Return the fill-in body skeleton for a given ticket type. Use at creation time instead of loading the full ticket-conventions document.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"type": stringProperty("Ticket category: feat, bug, refactor, chore, research, or epic."),
				},
				"required": []string{"type"},
			},
		},
		{
			"name":        "tickets.checklist",
			"description": "Return a ticket-authoring phase's checklist item list as data, for installing into a single todo.add instruction. Use instead of following the phase's static prose section directly.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"type":  stringProperty("Ticket category: feat, bug, refactor, chore, research, or epic."),
					"phase": enumStringProperty("Ticket-authoring phase.", []string{"content", "intent"}),
				},
				"required": []string{"type", "phase"},
			},
		},
		{
			"name":        "tickets.sage_gate",
			"description": "Resolve the sage-review gate for a ticket landing; does not spawn reviewers. The epic todo landing runs design-only review on lead judgment when cross-child design has drifted, not at a status boundary; actionable todo calls fail; research and legacy worksets skip. Ready promotion runs actionable design and completeness review. Returns an action: skip, stop_blocked, stop_missing_route_facts, stop_open_decision_queue, ask or run (with reviewers and mode). Ready needs a ## Route Facts section; ready and epic todo are refused, before any write, while a ## Open Decision Queue section exists.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"stem":    stringProperty("Ticket stem (YYMMDD-category-name)."),
					"landing": enumStringProperty("Landing: todo runs epic design-only review (lead-judgment-invoked, not a boundary), ready runs actionable design and completeness, idea skips.", []string{"idea", "todo", "ready"}),
					"answer":  enumStringProperty("Optional follow-up answer to a prior ask action.", []string{"yes", "no"}),
				},
				"required": []string{"stem", "landing"},
			},
		},
		{
			"name":        "tickets.sage_stamp",
			"description": "Lead-only. Record sage-review verdicts after reviewers ran: aggregates design/completeness verdicts (incl. resolution: missing escalation), writes the resolved frontmatter posture, renders any Blocked section from the Go-owned template, and returns the applied posture. Does not stage or commit; the caller commits the posture change (and any other uncommitted edits it holds) via its own ws/git.commit. This is the thin, lead-only replacement for the former tickets.sage_record write; reviewers never call this tool.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"stem":     stringProperty("Ticket stem (YYMMDD-category-name)."),
					"stage":    enumStringProperty("Which stage's verdicts are being recorded.", []string{"design", "completeness", "combined"}),
					"verdicts": objectArrayProperty("Reviewer verdicts: [{reviewer, verdict, issues:[{title, severity, resolution}]}]. verdict is pass|concern|block."),
				},
				"required": []string{"stem", "stage", "verdicts"},
			},
		},
		{
			"name":        "tickets.acquire",
			"description": "Lease a ticket to your track in the origin ticket ownership index; the track is the current branch's merge root (a rootless impl branch needs track; a detached HEAD is refused). Refused for a ticket already in .done/ or .dropped/ on origin's review track (pull first), and for a lease held by another email, clone, or track, unless the user explicitly asked for dangerously_override_lease_status with a non-empty reason. Offline, the cached index decides and the success is pending. Without the index this is a plain ok. Text by default.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ticket_stem":                       stringProperty("Ticket stem (YYMMDD-category-name). The ticket file must exist in this checkout."),
					"track":                             stringProperty("Optional explicit track (work line) to record, for branches with no merge root."),
					"dangerously_override_lease_status": boolProperty("Take over a lease the ownership rules refuse. Set only on the user's explicit instruction; requires reason."),
					"reason":                            stringProperty("Why the lease is overridden; recorded in the index history. Required with dangerously_override_lease_status."),
					"format":                            stringProperty(formatPropertyDescription),
				},
				"required": []string{"ticket_stem"},
			},
		},
		{
			"name":        "tickets.release",
			"description": "Remove the caller's own lease on a ticket from the origin ticket ownership index. The owner is (git user.email, this clone's id, track); the track is the current branch's merge root unless track is given, which releases this email and clone's lease on that track from any checkout. Releasing a lease held by another owner (email, clone, or track) is refused; taking it over is an acquire. Offline on a clone that has used the index, the release is recorded as pending. In a project without the index this returns a plain ok and validates nothing. Defaults to compact text; use format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ticket_stem": stringProperty("Ticket stem (YYMMDD-category-name)."),
					"track":       stringProperty("Optional track (work line) the caller's own lease is recorded on, when it differs from the current branch's merge root."),
					"format":      stringProperty(formatPropertyDescription),
				},
				"required": []string{"ticket_stem"},
			},
		},
		{
			"name":        "tickets.index_init",
			"description": "Lead-only. Set up the origin ticket ownership index: pushes one index ref to origin with the user's git credentials and registers every open ticket (idea/, todo/, ready/) on origin's review-track. If another clone created it first, the existing index is adopted. With check=true it pushes nothing and reports the live state: initialized, uninitialized (origin reachable, no index), no-origin, or unreachable. Ask the user before running init. Defaults to compact text; use format=json for structured output.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"check":  boolProperty("When true, only report the index state; nothing is pushed or created."),
					"format": stringProperty(formatPropertyDescription),
				},
			},
		},
		{
			"name":        "tickets.verify",
			"description": "Run the ticket-write guardrails (stem/status-dir, frontmatter fence integrity, ready-landing sage-review posture, phase/Result heading well-formedness, close date-field presence) against ticket-shaped paths without staging or committing. These are the same hard guardrails git.commit enforces before it will commit a ticket-touching change; soft warnings are reported but never block. Non-ticket paths are silently skipped. Use standalone for mid-edit red/green feedback before staging.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"paths":  stringArrayProperty("Ticket file paths to verify (ai-docs/tickets/<status>/<stem>.md)."),
					"format": stringProperty(formatPropertyDescription),
				},
				"required": []string{"paths"},
			},
		},
		{
			"name":        "path.generate",
			"description": "Generate worktree-scoped writable paths for workflow artifacts. A cache artifact (review, report, prompt) is writable through path.write only under the session key that generated it, so do not generate one for a child agent to write; each agent generates its own and returns the path.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind":  enumStringProperty(`Generated path kind. "review", "report" and "prompt" allocate cache artifacts ("report" is for standalone reports and analyses, in its own directory; an older server refuses it, so check this enum first); "plan" allocates a repo-local implementation plan under ai-docs/.plans/; "clone" allocates a worktree-agnostic shared doc under the clone's SharedDir (readable "<stem>-<suffix>.md" filename), for the note.write clone-layer oversize nudge.`, []string{"review", "report", "prompt", "plan", "clone"}),
					"stems": stringArrayProperty("Logical file stems to allocate in stable order."),
				},
				"required": []string{"kind", "stems"},
			},
		},
		{
			"name":        "path.write",
			"description": "Write a workflow artifact only when this session key previously minted that exact cache path through path.generate. Repository paths, another session's paths, and generated plan or clone paths are refused.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    stringProperty("Exact absolute cache-artifact path returned by this session's path.generate call."),
					"content": stringProperty("Complete artifact content to write."),
				},
				"required": []string{"path", "content"},
			},
		},
	}
}
