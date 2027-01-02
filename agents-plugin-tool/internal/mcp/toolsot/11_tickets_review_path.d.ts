// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace tickets {
    /**
     * Discovery is paginated by offset and limit. A lone ticket_stem resolves open or archived tickets except wip, or errors. The return shape shows unfiltered rows. With fields, even required keys can be omitted. Allowed keys are stem, path, status, title, parent, related, plans, skeletons, completed, dropped, result_present, unresolved_phases, phases, matching_snippets, mentions_ticket_stem, route_facts_present, route_facts, hidden, blocked_by, dispatch_blocked, blocked_headings, assignee, assignee_gate, ownership.
     * @wireDesc Discovery is paginated by offset and limit. A lone ticket_stem resolves open or archived tickets except wip, or errors.
     * @returnShape TicketSummary[] | TicketSummary;
     *
     * type TicketSummary = {
     *   stem: string;
     *   path: string;
     *   status: string;
     *   title?: string;
     *   parent?: string;
     *   related?: Record<string, string>;
     *   plans?: string[];
     *   skeletons?: string[];
     *   completed?: string;
     *   dropped?: string;
     *   result_present: boolean;
     *   unresolved_phases?: string[];
     *   phases?: { heading: string; result_present: boolean; }[];
     *   matching_snippets?: string[];
     *   mentions_ticket_stem?: boolean;
     *   route_facts_present?: boolean;
     *   route_facts?: Record<string, string>;
     *   hidden?: boolean;
     *   blocked_by?: string[];
     *   dispatch_blocked?: { blocking_stem: string; reason: string; };
     *   blocked_headings?: string[];
     *   assignee?: string[];
     *   assignee_gate?: { current_email?: string; assign_any: boolean; assigned_to_current: boolean; warning?: string; };
     *   ownership?: {
     *     level: string;
     *     email?: string;
     *     track?: string;
     *     worktree?: string;
     *     phase?: string;
     *     touched_at?: string;
     *     impl_branch?: string;
     *     impl_branch_exists?: boolean;
     *     lease_stale?: boolean;
     *     provisional?: boolean;
     *     origin_closed?: boolean;
     *     index_state?: string;
     *     cache_age_seconds?: number;
     *   };
     * };
     * @catalogReturn { stem?: string; path?: string; status?: string; title?: string }[] | { stem?: string; path?: string; status?: string; title?: string }
     * @tier 1
     * @brief Find tickets. A lone ticket_stem resolves one ticket except legacy wip.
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
      /** Keys to keep. Requires JSON if nonempty. Unknown keys error. Empty keeps all. */
      fields?: Array<string>;
      /**
       * Include .done/.
       */
      include_done?: boolean;
      /**
       * Include .dropped/.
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
       * Scan ready, todo, idea or explicit wip. done/.done and dropped/.dropped need their include flags.
       */
      statuses?: Array<string>;
      /**
       * Exact ticket stem.
       */
      ticket_stem?: string;
      /**
       * With index, keep yours or unleased unless closed on origin.
       */
      unleased_or_mine?: boolean;
    }): Record<string, unknown>[] | Record<string, unknown>;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Stamp close date and optional ## Resolution. Stage frontmatter, git add and git mv to .done/ or .dropped/ atomically without committing. With the origin ownership index, a lease on another track only warns; dangerously_override_lease_status leaves it with its holder. Code-bearing done close requires an independent read-only clone-local receipt (dropped, plain-folder, pure-docs, review_phase=off auto-allow); only a top-level lead may set review_gate_override with nonblank reason.
     * @tier 1
     * @brief Stage done or dropped with date and optional resolution. No commit.
     */
    function close(args: {
      /**
       * Ticket stem (YYMMDD-category-name).
       */
      stem: string;
      /**
       * done or dropped (trimmed).
       */
      status: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Only on explicit user instruction, bypass refusal when another email or clone holds the lease. The origin index records actor and reason. Ignored without the index.
       */
      dangerously_override_lease_status?: boolean;
      /**
       * Required nonblank reason for the override.
       */
      reason?: string;
      /**
       * Append a ## Resolution (today) section with this text.
       */
      resolution?: string;
      /**
       * Lead only. Override the receipt gate for a code-bearing done close; nonblank reason required.
       */
      review_gate_override?: boolean;
    }): string;
  }
}

declare namespace ws {
  namespace review {
    /**
     * Read the review-watermark ledger frontier at HEAD as base..head and verdict with optional ref. From the latest bootstrap, only contiguous pass or concern slices advance it. Claimed, block and routed entries never advance it. A pass or concern with fix:<sha> counts only when the fix is reachable. Text summarizes open claims and pending fixes. In JSON, claimed_head is the sweep cursor when claims extend beyond the frontier. open_claims lists unclosed claims. Nonempty pending_fix_heads means the frontier lacks those fixes and is unsafe as a standalone release cut. With candidate, JSON adds candidate, unreviewed_count (commits reachable from candidate but not the frontier, or all history without one) and eligible_cut (the frontier head when it is a pass or concern with no pending fixes and an ancestor of candidate, else absent); text adds a gate facts line. Direct MCP defaults to compact text.
     * @returnsGo mcp.reviewMarkerJSON
     * @catalogReturn auto
     * @tier 1
     * @brief Read the clearing frontier. Blocks and routed entries never advance it.
     */
    function marker(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Opt in to creating a baseline at HEAD only for an empty ledger. Otherwise read only.
       */
      bootstrap?: boolean;
      /**
       * Release candidate revision for gate facts; resolved to a full SHA. Unresolvable fails.
       */
      candidate?: string;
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
     * Append to the review-watermark ledger on the configured review track. For immediate sweeps, stamp claimed at the start to advance the sweep trigger cursor while leaving the release frontier unchanged. Record the completed verdict with a routed ticket for block or a fix:<40-hex-sha> witness for a repaired pass or concern. A bootstrap with debt-reset requires user approval.
     * @tier 1
     * @brief Record a review claim or verdict over base..head.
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
       * Review ledger verdict.
       */
      verdict: "pass" | "concern" | "block" | "routed" | "bootstrap" | "claimed";
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Required ticket stem for block. Name the later fix commit for a repaired slice. With bootstrap, debt-reset accepts unreviewed history even at release. Otherwise optional. Short token only, never a local or cache path.
       */
      ref?: string;
    }): string;
  }
}

declare namespace ws {
  namespace review {
    /**
     * Record a read-only reviewer receipt in the clone-local project store for tickets.close evidence. Requires server-verified read-only authority and derives identity, playbook, tier, worktree, branch, and lineage from authenticated state.
     * @returnsGo mcp.reviewReceiptJSON
     * @catalogReturn { ticket_stem: string; branch: string; reviewed_head: string; verdict: string; reviewer_reply_id: string }
     * @tier 2
     * @brief Record a read-only review receipt for tickets.close.
     */
    function receipt(args: {
      /**
       * Ticket stem (YYMMDD-category-name).
       */
      ticket_stem: string;
      /**
       * Review verdict. routed_skip requires a read-only review-router session and nonblank matched_rules and rationale.
       */
      verdict: "clean" | "non-clean" | "blocked" | "routed_skip";
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Reviewed range's base commit (full 40-hex pinned commit SHA).
       */
      base?: string;
      /**
       * Reviewed commit on the current branch lineage (full 40-hex pinned commit SHA; defaults to HEAD).
       */
      head?: string;
      /**
       * Optional findings artifact path or reference.
       */
      findings_path?: string;
      /**
       * Matched review.rules slots/basis; required nonblank for routed_skip.
       */
      matched_rules?: string;
      /**
       * Brief routing rationale; required nonblank for routed_skip.
       */
      rationale?: string;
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
     * Stage a ticket status change atomically without committing. Ready rejects epic, research and workset tickets and any ## Open Decision Queue outside fenced code. Ready promotion and epic todo settlement use the configured sage-review posture. Actionable todo is ungated. With the origin ownership index, a lease on another track of this clone only warns. Even with dangerously_override_lease_status the lease stays with its holder.
     * @tier 1
     * @brief Atomically stage a move among idea, todo and ready without committing.
     */
    function move(args: {
      /**
       * Ticket stem (YYMMDD-category-name).
       */
      stem: string;
      /**
       * idea, todo or ready (trimmed).
       */
      to: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Only on explicit user instruction, bypass refusal when another email or clone holds the lease. The origin index records actor and reason. Ignored without the index.
       */
      dangerously_override_lease_status?: boolean;
      /**
       * Required nonblank reason for the override.
       */
      reason?: string;
    }): string;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Create a dated ticket stub with title and applicable sage-review posture. When assignee-aware, set_assignee defaults to the caller's git email. Returns path and promotion tip. Warns outside sparse-checkout scope where git drops it after commit. Leaves it unstaged and uncommitted.
     * @tier 1
     * @brief Create a dated stub with review posture. Fill with tickets.template.
     */
    function create_empty(args: {
      /**
       * Semantic ticket stem without date prefix (e.g. feat-foo-bar). Authoring categories: feat, bug, refactor, chore, research, epic.
       */
      stem: string;
      /**
       * idea, todo or ready (trimmed).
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
     * Get the frontmatter and body skeleton for a ticket type at creation time without loading the full ticket-conventions document.
     * @tier 1
     * @brief Get a fill-in ticket template.
     */
    function template(args: {
      /**
       * Ticket category.
       */
      type: "feat" | "bug" | "refactor" | "chore" | "research" | "epic";
    }): string;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Use these items in one todo.add instruction in place of the static ticket-authoring phase text.
     * @tier 2
     * @brief Get a ticket phase checklist for one todo.add instruction.
     */
    function checklist(args: {
      /**
       * Ticket category.
       */
      type: "feat" | "bug" | "refactor" | "chore" | "research" | "epic";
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
     * Resolve the sage-review gate for a ticket landing without spawning reviewers. Epic todo supports design-only review on lead judgment of cross-child drift. Ready runs actionable design and completeness. Research and legacy worksets skip. Actionable todo fails. Ready needs ## Route Facts. Ready and epic todo refuse an existing ## Open Decision Queue before writes. Returns skip, stop_blocked, stop_missing_route_facts, stop_open_decision_queue, ask or run (reviewers and mode).
     * @tier 1
     * @brief Check the review gate without spawning reviewers.
     */
    function sage_gate(args: {
      /**
       * Ticket stem (YYMMDD-category-name).
       */
      stem: string;
      /**
       * Idea skips. Epic todo review is discretionary, independent of status changes.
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
     * Lead-only. Record ticket sage-review verdicts after review. Replaces tickets.sage_record. Reviewers never call this tool. Aggregate design and completeness verdicts, escalate issues marked resolution: missing, stamp the current content and frontmatter, render any Blocked section from the built-in template and return the posture. Leaves changes unstaged. Commit them and any other edits with ws/git.commit.
     * @tier 1
     * @brief Lead only. Stamp review verdicts to detect later edits.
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
       * Reviewer verdicts: [{reviewer, verdict, issues:[{title, severity, resolution}], reason?, matched_rules?}]. verdict is pass|concern|block|skipped; skipped requires nonblank reason or matched_rules and is refused for epic design review.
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
     * Lease a ticket in the origin ownership index to the current branch's merge root. Detached HEAD fails. Supply track for rootless impl branches. Refuses tickets already in .done/ or .dropped/ on the origin review track. Pull first. Leases held by another email, clone or track require dangerously_override_lease_status. Offline, the cached index decides and success is pending. Without the index returns ok. Direct MCP defaults to compact text.
     * @returnShape { status: "ok"; reports?: string[] } | { status: "acquired" | "takeover" | "refreshed" | "impl_recorded" | "no_change" | "pending"; ticket_stem?: string; owner?: unknown; impl_branch?: string; warnings?: string[]; reports?: string[] }
     * @tier 2
     * @brief Lease on the current track. Detached HEAD fails.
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
       * Take over only on explicit user instruction with nonblank reason.
       */
      dangerously_override_lease_status?: boolean;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Required for takeover. Recorded in index history.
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
     * Release only your own lease in the origin ticket ownership index. Ownership matches git user.email, clone and track. The current branch's merge root is the default track. Use acquire for takeover. Offline after prior index use, release stays pending. Without the origin index returns ok without validation. Direct MCP defaults to compact text.
     * @returnShape { status: "ok"; reports?: string[] } | { status: "released" | "not_leased" | "no_change" | "pending"; ticket_stem?: string; owner?: unknown; impl_branch?: string; warnings?: string[]; reports?: string[] }
     * @tier 2
     * @brief Release your own ticket lease.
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
       * Specify another track to release from any checkout.
       */
      track?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace tickets {
    /**
     * Lead-only. Ask the user before initializing the origin ticket ownership index. Push one index ref to origin and register every open idea, todo and ready ticket on the origin review track using the user's git credentials. Adopt an existing index if another clone won the race. Check reports initialized, uninitialized (reachable with no index), no-origin or unreachable. Direct MCP defaults to compact text.
     * @returnShape { state: string; detail?: string; reports?: string[] } | { status: string; registered: number; review_track: string; reports?: string[] }
     * @tier 2
     * @brief Lead only. Check or initialize the shared ticket index.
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
     * Validate ticket paths using the git.commit ticket-write guardrails without staging or committing. Check stem and status directory, frontmatter fences, ready sage-review posture, phase and Result headings and close dates. Skips non-ticket paths silently. Warnings never block.
     * @returnsGo wsdoc.VerifyResult
     * @catalogReturn auto
     * @tier 1
     * @brief Check ticket commit rules without staging.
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
     * Allocate a review, report or prompt cache artifact, a local plan under ai-docs/.plans/ or a shared clone doc under SharedDir/docs. Return a bare path or newline-separated paths for multiple stems. Only the generating session can write cache artifacts using its path.write token. Never use fs.write for those artifacts. Each agent generates and returns its own path.
     * @tier 2
     * @brief Allocate cache artifacts, local plans or shared clone docs.
     */
    function generate(args: {
      /**
       * Standalone reports and analyses have their own report directory. Check enum support first on older servers. Clone docs use <stem>-<suffix>.md across worktrees, including oversized clone notes from note.write.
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
     * Write a workflow artifact once under the generating session key. Every attempt consumes the token. Generate a new path to retry. Refuses repository, plan, clone and other sessions' paths.
     * @tier 2
     * @brief Write a cache artifact. Each attempt consumes its token.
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

