// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace tickets {
    /**
     * Discovery paginated by offset and limit; ticket_stem alone resolves any status or errors.
     * @returnShape ({ stem: string; path: string; status: string; title?: string; parent?: string; related?: Record<string, string>; plans?: (string)[]; skeletons?: (string)[]; completed?: string; dropped?: string; result_present: boolean; unresolved_phases?: (string)[]; phases?: ({ heading: string; result_present: boolean; })[]; matching_snippets?: (string)[]; mentions_ticket_stem?: boolean; route_facts_present?: boolean; route_facts?: Record<string, string>; hidden?: boolean; blocked_by?: (string)[]; dispatch_blocked?: { blocking_stem: string; reason: string; }; blocked_headings?: (string)[]; assignee?: (string)[]; assignee_gate?: { current_email?: string; assign_any: boolean; assigned_to_current: boolean; warning?: string; }; ownership?: { level: string; email?: string; track?: string; worktree?: string; phase?: string; touched_at?: string; impl_branch?: string; impl_branch_exists?: boolean; lease_stale?: boolean; provisional?: boolean; origin_closed?: boolean; index_state?: string; cache_age_seconds?: number; }; })[] | { stem: string; path: string; status: string; title?: string; parent?: string; related?: Record<string, string>; plans?: (string)[]; skeletons?: (string)[]; completed?: string; dropped?: string; result_present: boolean; unresolved_phases?: (string)[]; phases?: ({ heading: string; result_present: boolean; })[]; matching_snippets?: (string)[]; mentions_ticket_stem?: boolean; route_facts_present?: boolean; route_facts?: Record<string, string>; hidden?: boolean; blocked_by?: (string)[]; dispatch_blocked?: { blocking_stem: string; reason: string; }; blocked_headings?: (string)[]; assignee?: (string)[]; assignee_gate?: { current_email?: string; assign_any: boolean; assigned_to_current: boolean; warning?: string; }; ownership?: { level: string; email?: string; track?: string; worktree?: string; phase?: string; touched_at?: string; impl_branch?: string; impl_branch_exists?: boolean; lease_stale?: boolean; provisional?: boolean; origin_closed?: boolean; index_state?: string; cache_age_seconds?: number; }; }
     * @tier 1
     * @brief Find tickets; ticket_stem resolves any status.
     */
    function query(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Drop others' tickets (assignee flag on).
       */
      assigned_to_me?: boolean;
      /**
       * "json" for structured output.
       */
      format?: string;
      /** JSON keys to retain (format=json); empty keeps all. Invalid keys error. */
      fields?: Array<string>;
      /**
       * Discovery also scans .done/.
       */
      include_done?: boolean;
      /**
       * Discovery also scans .dropped/.
       */
      include_dropped?: boolean;
      /**
       * Discovery page size.
       * @default 50
       * @minimum 1
       * @maximum 200
       */
      limit?: int;
      /**
       * Must mention this ticket stem.
       */
      mentions_ticket_stem?: string;
      /**
       * Page offset.
       * @default 0
       * @minimum 0
       */
      offset?: int;
      /**
       * Case-insensitive text query.
       */
      query?: string;
      /**
       * Scan: ready, todo, idea, done, dropped.
       */
      statuses?: Array<string>;
      /**
       * Exact stem; alone resolves that ticket.
       */
      ticket_stem?: string;
      /**
       * Keep unleased or your tickets; drop those closed on origin (ownership index on).
       */
      unleased_or_mine?: boolean;
    }): Record<string, unknown>[] | Record<string, unknown>;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Close a ticket to .done/ (status=done) or .dropped/ (status=dropped), writing the dated frontmatter field and optionally appending a ## Resolution section. Stages the change set atomically (frontmatter write -> git add -> git mv); does not commit. With the origin ticket ownership index, a lease held by another person (email) or another clone refuses the call unless dangerously_override_lease_status is true with a non-empty reason; a lease held by another track of the same clone proceeds with a warning, and the lease never moves.
     * @tier 1
     * @brief Close a ticket to done or dropped, stamping its date and optional resolution.
     */
    function close(args: {
      /**
       * Ticket stem (YYMMDD-category-name).
       */
      stem: string;
      /**
       * Close target: done or dropped.
       */
      status: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * With the origin ownership index, proceed although another person or clone holds the ticket's lease; it stays with its holder and the index records actor and reason. Only on the user's explicit instruction; needs a non-empty reason. Ignored without the index.
       */
      dangerously_override_lease_status?: boolean;
      /**
       * Why the lease guard is overridden; required with the override.
       */
      reason?: string;
      /**
       * Append a ## Resolution (today) section with this text.
       */
      resolution?: string;
    }): string;
  }
}

declare namespace ws {
  namespace review {
    /**
     * Read the review-watermark ledger's effective frontier at current HEAD as base..head: verdict[ -> ref]. The frontier folds contiguous clearing (pass/concern) slices from the latest bootstrap; a claimed, block, or routed line never advances it, and a pass -> fix:<sha> slice counts only once its fix commit is reachable. Optional bootstrap=true creates a baseline entry at current HEAD when no entry exists yet (idempotent on repeat) — the only caller-opted-in bootstrap trigger; a bare marker read never bootstraps. Defaults to compact text (open claims and pending fix witnesses are summarized when present); use format=json for structured base/head/verdict/ref/found output plus optional claimed_head (the sweep trigger cursor when claims extend past the frontier), open_claims (unclosed claimed slices), and pending_fix_heads (fix witnesses the frontier head does not yet contain; while non-empty the frontier head is not a standalone release cut).
     * @returnsGo mcp.reviewMarkerJSON
     * @tier 1
     * @brief Read the review ledger's clearing frontier; a trailing block or routed entry does not advance it.
     */
    function marker(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * When true and no ledger entry exists, create a baseline bootstrap entry at current HEAD. No-op (returns the existing entry) when one already exists.
       */
      bootstrap?: boolean;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace review {
    /**
     * Append a verdict entry to the review-watermark ledger, recording a completed sweep over base..head. Verdict is one of pass, concern, block, routed, bootstrap, claimed; ref is required when verdict is block. Immediate sweeps record claimed over their range at sweep start: it advances the sweep trigger cursor, never the release frontier. A pass or concern that closes a slice repaired by a later fix commit takes ref fix:<40-hex-sha> naming that commit. ref is a short token or ticket stem, never a local filesystem or cache path. With user approval, bootstrap + ref debt-reset accepts accumulated history unreviewed, including at the release gate.
     * @tier 1
     * @brief Append a completed review sweep's verdict over base..head to the review ledger.
     */
    function stamp(args: {
      /**
       * Reviewed range's base commit (SHA-shaped).
       */
      base: string;
      /**
       * Reviewed range's head commit (SHA-shaped).
       */
      head: string;
      /**
       * One of: pass, concern, block, routed, bootstrap, claimed.
       */
      verdict: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Routed ticket stem for block; debt-reset with bootstrap for a user-approved acceptance of unreviewed history; fix:<40-hex-sha> on pass/concern for a repaired slice; optional otherwise. Never a local filesystem or cache path.
       */
      ref?: string;
    }): string;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Move a ticket along idea <-> todo <-> ready; stages atomically, does not commit. Ready rejects epic, research and workset tickets (board artifacts, never execution targets) and tickets with a ## Open Decision Queue outside fenced code. Ready promotion and epic todo settlement resolve sage-review posture from config; actionable todo is ungated. With the ownership index, a lease held by another person (email) or another clone refuses unless dangerously_override_lease_status is true with a non-empty reason; a lease held by another track of the same clone warns; the lease never moves.
     * @tier 1
     * @brief Move a ticket among idea, todo, and ready; stages atomically without committing.
     */
    function move(args: {
      /**
       * Ticket stem (YYMMDD-category-name).
       */
      stem: string;
      /**
       * Target status: idea, todo, or ready.
       */
      to: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * With the origin ownership index, proceed although another person or clone holds the ticket's lease; it stays with its holder and the index records actor and reason. Only on the user's explicit instruction; needs a non-empty reason. Ignored without the index.
       */
      dangerously_override_lease_status?: boolean;
      /**
       * Why the lease guard is overridden; required with the override.
       */
      reason?: string;
    }): string;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Create a dated empty ticket stub with title and applicable sage-review posture; populate via tickets.template. With the assignee-aware flag on, set_assignee defaults to caller's git email; false leaves unassigned, array assigns emails. Warns if outside sparse-checkout scope (git drops it after commit). Returns path and promotion tip; does not stage or commit.
     * @tier 1
     * @brief Create a dated ticket stub with its review posture; populate it using tickets.template.
     */
    function create_empty(args: {
      /**
       * Semantic ticket stem without date prefix (e.g. feat-foo-bar). Authoring categories: feat, bug, refactor, chore, research, epic.
       */
      stem: string;
      /**
       * Ticket status: idea, todo, or ready.
       */
      initial_state: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * When assignee-aware: true (default) stamps caller's git email if set; false leaves unassigned; array assigns these emails.
       * @union oneOf
       */
      set_assignee?: boolean | Array<string>;
    }): string;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Return the fill-in body skeleton for a given ticket type. Use at creation time instead of loading the full ticket-conventions document.
     * @tier 1
     * @brief Read the fill-in skeleton for a ticket type.
     */
    function template(args: {
      /**
       * Ticket category: feat, bug, refactor, chore, research, or epic.
       */
      type: string;
    }): string;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Return a ticket-authoring phase's checklist item list as data, for installing into a single todo.add instruction. Use instead of following the phase's static prose section directly.
     * @tier 2
     * @brief Return a ticket-authoring phase's checklist item list as data, for installing into a single todo.add instruction.
     */
    function checklist(args: {
      /**
       * Ticket category: feat, bug, refactor, chore, research, or epic.
       */
      type: string;
      /**
       * Ticket-authoring phase.
       */
      phase: "content" | "intent";
    }): string;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Resolve the sage-review gate for a ticket landing; does not spawn reviewers. The epic todo landing runs design-only review on lead judgment when cross-child design has drifted, not at a status boundary; actionable todo calls fail; research and legacy worksets skip. Ready promotion runs actionable design and completeness review. Returns an action: skip, stop_blocked, stop_missing_route_facts, stop_open_decision_queue, ask or run (with reviewers and mode). Ready needs a ## Route Facts section; ready and epic todo are refused, before any write, while a ## Open Decision Queue section exists.
     * @tier 1
     * @brief Resolve a ticket landing's review gate; does not spawn reviewers.
     */
    function sage_gate(args: {
      /**
       * Ticket stem (YYMMDD-category-name).
       */
      stem: string;
      /**
       * Landing: todo runs epic design-only review (lead-judgment-invoked, not a boundary), ready runs actionable design and completeness, idea skips.
       */
      landing: "idea" | "todo" | "ready";
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Optional follow-up answer to a prior ask action.
       */
      answer?: "yes" | "no";
    }): string;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Lead-only. Record sage-review verdicts after reviewers ran: aggregates design/completeness verdicts (incl. resolution: missing escalation), writes the resolved frontmatter posture, renders any Blocked section from the Go-owned template, and returns the applied posture. Does not stage or commit; the caller commits the posture change (and any other uncommitted edits it holds) via its own ws/git.commit. This is the thin, lead-only replacement for the former tickets.sage_record write; reviewers never call this tool.
     * @tier 1
     * @brief Stamp ticket review verdicts against current content so later edits are detectable; lead-only.
     */
    function sage_stamp(args: {
      /**
       * Ticket stem (YYMMDD-category-name).
       */
      stem: string;
      /**
       * Which stage's verdicts are being recorded.
       */
      stage: "design" | "completeness" | "combined";
      /**
       * Reviewer verdicts: [{reviewer, verdict, issues:[{title, severity, resolution}]}]. verdict is pass|concern|block.
       */
      verdicts: Array<object>;
      /**
       * Your ws session key.
       */
      session_key: string;
    }): string;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Lease a ticket to your track in the origin ticket ownership index; the track is the current branch's merge root (a rootless impl branch needs track; a detached HEAD is refused). Refused for a ticket already in .done/ or .dropped/ on origin's review track (pull first), and for a lease held by another email, clone, or track, unless the user explicitly asked for dangerously_override_lease_status with a non-empty reason. Offline, the cached index decides and the success is pending. Without the index this is a plain ok. Text by default.
     * @returnShape { status: "ok"; reports?: string[] } | { status: "acquired" | "takeover" | "refreshed" | "impl_recorded" | "no_change" | "pending"; ticket_stem?: string; owner?: unknown; impl_branch?: string; warnings?: string[]; reports?: string[] }
     * @tier 2
     * @brief Lease a ticket in the origin ownership index using the current track; detached HEAD is refused.
     */
    function acquire(args: {
      /**
       * Ticket stem (YYMMDD-category-name). The ticket file must exist in this checkout.
       */
      ticket_stem: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Take over a lease the ownership rules refuse. Set only on the user's explicit instruction; requires reason.
       */
      dangerously_override_lease_status?: boolean;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Why the lease is overridden; recorded in the index history. Required with dangerously_override_lease_status.
       */
      reason?: string;
      /**
       * Optional explicit track (work line) to record, for branches with no merge root.
       */
      track?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Remove the caller's own lease on a ticket from the origin ticket ownership index. The owner is (git user.email, this clone's id, track); the track is the current branch's merge root unless track is given, which releases this email and clone's lease on that track from any checkout. Releasing a lease held by another owner (email, clone, or track) is refused; taking it over is an acquire. Offline on a clone that has used the index, the release is recorded as pending. In a project without the index this returns a plain ok and validates nothing. Defaults to compact text; use format=json for structured output.
     * @returnShape { status: "ok"; reports?: string[] } | { status: "released" | "not_leased" | "no_change" | "pending"; ticket_stem?: string; owner?: unknown; impl_branch?: string; warnings?: string[]; reports?: string[] }
     * @tier 2
     * @brief Remove the caller's own lease on a ticket from the origin ticket ownership index.
     */
    function release(args: {
      /**
       * Ticket stem (YYMMDD-category-name).
       */
      ticket_stem: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Optional track (work line) the caller's own lease is recorded on, when it differs from the current branch's merge root.
       */
      track?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Lead-only. Set up the origin ticket ownership index: pushes one index ref to origin with the user's git credentials and registers every open ticket (idea/, todo/, ready/) on origin's review-track. If another clone created it first, the existing index is adopted. With check=true it pushes nothing and reports the live state: initialized, uninitialized (origin reachable, no index), no-origin, or unreachable. Ask the user before running init. Defaults to compact text; use format=json for structured output.
     * @returnShape { state: string; detail?: string; reports?: string[] } | { status: string; registered: number; review_track: string; reports?: string[] }
     * @tier 2
     * @brief Initialize or repair the shared ticket index from current documents; lead-only.
     */
    function index_init(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * When true, only report the index state; nothing is pushed or created.
       */
      check?: boolean;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Run the ticket-write guardrails (stem/status-dir, frontmatter fence integrity, ready-landing sage-review posture, phase/Result heading well-formedness, close date-field presence) against ticket-shaped paths without staging or committing. These are the same hard guardrails git.commit enforces before it will commit a ticket-touching change; soft warnings are reported but never block. Non-ticket paths are silently skipped. Use standalone for mid-edit red/green feedback before staging.
     * @returnsGo wsdoc.VerifyResult
     * @tier 1
     * @brief Validate ticket paths, frontmatter, review posture, and phase/Result structure without staging.
     */
    function verify(args: {
      /**
       * Ticket file paths to verify (ai-docs/tickets/<status>/<stem>.md).
       */
      paths: Array<string>;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace path {
    /**
     * Allocate cache artifacts (path.write), local plans, or clone docs. Plans live under ai-docs/.plans/; clone docs under SharedDir/docs. Returns a bare path string; multiple stems return newline-separated paths. Cache artifacts (review, report, prompt) require the path.write token, not fs.write, and are writable only by the generating session; each agent generates its own and returns the path.
     * @tier 2
     * @brief Allocate cache artifacts (path.write), local plans, or clone docs.
     */
    function generate(args: {
      /**
       * Generated path kind. "review", "report" and "prompt" allocate cache artifacts ("report" is for standalone reports and analyses, in its own directory; an older server refuses it, so check this enum first); "plan" allocates a repo-local implementation plan under ai-docs/.plans/; "clone" allocates a worktree-agnostic shared doc under the clone's SharedDir (readable "<stem>-<suffix>.md" filename), for the note.write clone-layer oversize nudge.
       */
      kind: "review" | "report" | "prompt" | "plan" | "clone";
      /**
       * Logical file stems to allocate in stable order.
       */
      stems: Array<string>;
      /**
       * Your ws session key.
       */
      session_key: string;
    }): string;
  }
}

declare namespace ws {
  namespace path {
    /**
     * Write a workflow artifact once per path.generate token under the same session key. A write attempt consumes the token; call path.generate for a fresh path before writing again. Repository paths, another session's paths, and generated plan or clone paths are refused.
     * @tier 2
     * @brief Write a workflow artifact once per path.generate token under the same session key. A write attempt consumes the token; call path.generate for a fresh path before writing again.
     */
    function write(args: {
      /**
       * Exact absolute cache-artifact path returned by this session's path.generate call.
       */
      path: string;
      /**
       * Complete artifact content to write.
       */
      content: string;
      /**
       * Your ws session key.
       */
      session_key: string;
    }): string;
  }
}

