// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace git {
    /**
     * Return read-only Git branch and worktree status. Defaults to compact text; use format=json for structured output.
     * @returnsGo mcp.gitStatusResult
     * @tier 1
     * @brief Inspect Git branch standing, staged and unstaged changes, and untracked files; read-only.
     */
    function status(args: {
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
  namespace git {
    /**
     * Return read-only Git diff output. Defaults to stat text; use mode=full for patch content or format=json for structured output.
     * @returnsGo wsgit.DiffResult
     * @tier 1
     * @brief Inspect Git changes for a range or paths, including staged or unstaged differences; read-only.
     */
    function diff(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Diff mode. Defaults to stat.
       */
      mode?: "full" | "stat" | "name_only";
      /**
       * Optional path filters appended after --.
       */
      paths?: Array<string>;
      /**
       * Optional revision range.
       */
      range?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Return a bounded read-only Git commit log. Defaults to text blocks; use format=json for structured output.
     * @returnsGo wsgit.LogResult
     * @tier 1
     * @brief Read recent Git commits with optional path, range, and count filters; does not change the checkout.
     */
    function log(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Include commit body text.
       */
      include_body?: boolean;
      /**
       * Maximum commits to return. Defaults to 20 and is capped at 100.
       */
      limit?: int;
      /**
       * Optional revision range.
       */
      range?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Read-only. List open (unresolved) commit-anchored follow-ups: ## Follow-ups entries no commit in the same walk resolves under ## Resolves. Walks commit bodies over range, or the full history from HEAD when range is omitted; openness is evaluated as of the range's end. Each row carries id, level, category, content, and the carrying commit's SHA and date. Defaults to compact text; use format=json for structured output.
     * @returnsGo wsrationale.FollowupResult
     * @tier 1
     * @brief Read unresolved review followups, optionally filtered by category and minimum severity.
     */
    function followups(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Optional category filter. Omitted: every category.
       * @enumRef wsgit.FollowupCategories
       */
      category?: "review";
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Optional lowest level to include (minor < important < critical). Omitted: every level.
       * @enumRef wsgit.FollowupLevels
       */
      min_level?: "minor" | "important" | "critical";
      /**
       * Optional revision range (e.g. <start>..HEAD). Omitted: full history from HEAD.
       */
      range?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace rationale {
    /**
     * Search commit rationale and ticket decisions by text, paths, site or pickaxe; quotes group by ticket thread.
     * @returnsGo wsrationale.jsonResult
     * @tier 2
     * @brief Search commit rationale and ticket decisions by text, paths, site or pickaxe; quotes group by ticket thread.
     */
    function query(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Exclude this stem's records and commits naming only it.
       */
      exclude_stem?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * commit, ticket. Default both.
       */
      kinds?: Array<string>;
      /**
       * Default 30, max 100.
       */
      limit?: int;
      /**
       * Regex match; default 1.
       */
      occurrence?: int;
      /**
       * Default: relevance with query, else time.
       */
      order?: "relevance" | "time";
      /**
       * Commit, ticket or thread path globs.
       */
      paths?: Array<string>;
      /**
       * git log -S string; excludes paths and site.
       */
      pickaxe?: string;
      /**
       * BM25 query; combines with addressing.
       */
      query?: string;
      /**
       * YYYY-MM-DD, inclusive.
       */
      since?: string;
      /**
       * git log -L: path:/regex/,+N (default +10) or path#Lstart-Lend; excludes paths and pickaxe.
       */
      site?: string;
      /**
       * These ticket threads only.
       */
      stems?: Array<string>;
      /**
       * YYYY-MM-DD, inclusive.
       */
      until?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Return the read-only Git merge-base hash for two revisions. Defaults to text; use format=json for structured output.
     * @returnsGo wsgit.MergeBaseResult
     * @tier 1
     * @brief Find the common ancestor of two Git revisions; read-only.
     */
    function merge_base(args: {
      /**
       * Base revision.
       */
      base: string;
      /**
       * Head revision.
       */
      head: string;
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
  namespace git {
    /**
     * Plan serial Git integration and independent conflict repairs from local branch snapshots. Read-only. Defaults to text; use format=json for full paths and snapshot OIDs.
     * @returnsGo mcp.mergePlanResult
     * @tier 1
     * @brief Plan branch integration and inspect conflicts before merging; does not change branches.
     */
    function merge_plan(args: {
      /**
       * Local source branch names.
       * @minItems 1
       * @maxItems 32
       * @uniqueItems true
       */
      branches: Array<string>;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Include automatically merged shared paths.
       * @default true
       */
      check_overlaps?: boolean;
      /**
       * @default "text"
       */
      format?: "text" | "json";
      /**
       * Local target branch. Defaults to the current branch.
       */
      target?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Clean index. Conflicts retain target; deletes impl/*, goal/* sources. Review debt: stamp or watermark_override.
     * @returnsGo mcp.implMergeResult
     * @tier 1
     * @brief Land reviewed branches (lead).
     */
    function merge(args: {
      /** --no-ff (default) or non-release linear docs. Discover support. */
      strategy?: "merge" | "linear_docs";
      /**
       * Title.
       */
      title: string;
      /**
       * Rationale.
       */
      ai_context: Array<string>;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Source (default HEAD).
       */
      branch?: string;
      /**
       * Body.
       */
      description?: string;
      /**
       * Refusal source_oid.
       */
      expected_source_oid?: string;
      /**
       * Refusal target_oid.
       */
      expected_target_oid?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Nonempty user-approved reason.
       */
      reason?: string;
      /**
       * main/master approval + both OIDs; separate watermark gate.
       * @default false
       */
      release_target_override?: boolean;
      /**
       * Target; default impl root.
       */
      target?: string;
      /**
       * Tickets.
       */
      updated_tickets?: Array<string>;
      /**
       * User approval for one merge; reason + both OIDs.
       * @default false
       */
      watermark_override?: boolean;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Workflow-aware commit of explicit paths.
     * @returnsGo wsgit.CommitResult
     * @tier 1
     * @brief Commit explicit paths on the expected branch with AI Context. Keeps unrelated changes unstaged.
     */
    function commit(args: {
      /**
       * Only these paths are staged.
       */
      paths: Array<string>;
      /**
       * Commit title.
       */
      title: string;
      /**
       * AI Context bullets.
       */
      ai_context: Array<string>;
      /**
       * Expected branch from memory, not HEAD; refuses mismatch or detached HEAD.
       */
      expected_branch: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Body before AI Context.
       */
      description?: string;
      /**
       * Root lead only: ownerless work; IDs in order.
       */
      followups?: Array<{
        /**
         * Ascending severity.
         * @enumRef wsgit.FollowupLevels
         */
        level: "minor" | "important" | "critical";
        /**
         * Category.
         * @enumRef wsgit.FollowupCategories
         */
        category: "review";
        /**
         * One-line summary and location.
         */
        content: string;
      }>;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * IDs to resolve; unknown IDs warn.
       */
      resolves?: Array<string>;
      /**
       * Omit to detect staged moves and Result/Edition headings.
       */
      updated_tickets?: Array<string>;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace worktree {
    /**
     * Lead or agent (not leaf/read-only). Provision a pooled Git worktree of a named profile: reuse an idle one or create one, create target_branch on base when absent and check it out, reset the tree, run the profile's hooks, and mint a key bound to it at the caller's scope; agent.spawn there mints the child its own. Use it, not raw git worktree add, and release it. Refused when it would hide the ticket board its commit tracks; a failing hook quarantines it and fails the call. A result nudge lists stale worktrees for the user to judge (worktree.remove). Bounded skipped_candidates report each unavailable reuse candidate with path, reason, optional detail, occupants, and active_jobs; locked means a user-created Git worktree lock was preserved. Profiles: full, housekeeping (ai-docs only), worktree.profile.<name> (config.list). Text by default.
     * @returnsGo mcp.worktreeAcquireResult
     * @tier 1
     * @brief Lease a pooled checkout using a project profile; returns its path and bound session key.
     */
    function acquire(args: {
      /**
       * Commit-ish the branch is created on.
       */
      base: string;
      /**
       * Profile name, e.g. full or housekeeping, or a project profile from config.list. Reuse requires the same profile.
       */
      profile: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Branch to create (when absent) and check out in the worktree, e.g. impl/<parent>/<slug>. Omit to check out base itself; base must then be a local branch not checked out in another worktree.
       */
      target_branch?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace worktree {
    /**
     * Lead or agent (not leaf/read-only). Return a worktree to the pool by path or worker key: run pre_release hooks, reset --hard and clean -ffdx (discarding uncommitted and unpreserved ignored files), detach HEAD, record preserved size and remove its lease. Hook failure leaves it leased. Does not delete the worktree or retire the key. The caller's key must be the lease's worker or acquirer, or an ancestor of the acquirer (path alone suffices). Refuses another holder's lease, a dirty unleased worktree, or child agents bound since its last release unless forced. Agents bound before a release no longer launch, wake or resume there. Text by default.
     * @returnsGo mcp.worktreeReleaseResult
     * @tier 1
     * @brief Return a leased checkout to the pool; active occupants require explicit forced closure.
     */
    function release(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Root lead only. Release another holder's lease, a dirty unleased worktree, or one with bound child agents (their turns are interrupted). Confirm the owner and children are gone or agreed first; uncommitted work is discarded.
       */
      force?: boolean;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * A worker session key bound to the worktree to release. Provide path or key. Names the worktree; authority only for a root lead.
       */
      key?: string;
      /**
       * Absolute worktree path to release. Provide path or key.
       */
      path?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace worktree {
    /**
     * Lead-only. Delete a pooled worktree: refuse a dirty one, one whose checked-out branch holds commits no other branch reaches, one whose detached HEAD holds commits no ref reaches, the primary worktree, a path outside the owned pool, a leased one active more recently than worktree.nudge_stale_days, and one still occupied by bound agents; then run its profile's pre_remove hooks off repository-wide locks (a failure leaves it in place; skipped with a note when the profile no longer resolves), recheck occupancy, status, unmerged commits, lease, and native lock under a short transaction and pool reservation, then move it into the pool's .trash (a failed move changes nothing) and unregister it with its lease and profile marker, clearing any quarantine; files are deleted in the background. Busy provisioning or release reservations refuse immediately. A user-created Git worktree lock refuses without Git subprocesses; a stale ws-provisioning lock is recovered only under the exclusive target reservation. If retirement aborts after hooks, the error states that hooks ran and the worktree was not removed. An unregistered pool directory holding only empty directories is cleaned up the same way. Keeps the checked-out branch. Identify it by path or by a worker session key bound to it. Returns the path, profile, kept branch, and each hook run (argv, scope, exit code). Defaults to text; use format=json for structured output.
     * @returnsGo mcp.worktreeRemoveResult
     * @tier 1
     * @brief Remove an unoccupied pooled checkout after lease checks; lead-only.
     */
    function remove(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * A worker session key bound to the worktree to remove. Provide path or key.
       */
      key?: string;
      /**
       * Absolute worktree path to remove. Provide path or key.
       */
      path?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace worktree {
    /**
     * Lead-only, read-only. List the pooled worktrees worktree.release accepts (the primary worktree and foreign worktrees are excluded; records whose directory is gone are skipped) with facts per worktree: path; branch, or detached (JSON branch null); dirty or clean, counting untracked files; HEAD's commit time; the newest mtime over the paths git status reports (dirty only); and the worktree lease written by worktree.acquire — worker_key, parent_key, acquired_at, and each key record's mtime, or record missing (JSON null) when the record was pruned — or no lease record (JSON worktree_lease null) when the worktree was released or acquired before worktree leases existed. Key records are read without refreshing their mtime. An additive runtime_snapshot reports observed_at, occupants (null when unknown), active_jobs (null when unknown), provisioning_reserved, optional provisioning metadata, and warnings. This is a point-in-time diagnostic, never removal or release authority; ordinary entries need no extra file reads for it. Facts only: it gives no stale or alive verdict; judging whether a holder is done is the reader's call. A clean entry carries a release nudge; a dirty entry carries none. Defaults to text; use format=json for structured output.
     * @returnsGo mcp.worktreeListResult
     * @tier 1
     * @brief List pooled checkouts, branches, and lease holders; lead-only and read-only.
     */
    function list(args: {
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

