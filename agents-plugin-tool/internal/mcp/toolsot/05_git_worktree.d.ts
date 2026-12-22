// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace git {
    /**
     * Read-only Git branch and worktree status with cached ticket ownership and caller leases when available.
     * @returnsGo mcp.gitStatusResult
     * @catalogReturn auto
     * @tier 1
     * @brief Read branch status, staged, unstaged and untracked changes.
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
     * Inspect a read-only Git diff with mode=full for patch content. Without a range, shows unstaged changes and lists untracked paths. Large direct replies may truncate. In ws/do, narrow paths or range if over budget.
     * @returnsGo wsgit.DiffResult
     * @catalogReturn auto
     * @tier 1
     * @brief Inspect changes by range or path. Use HEAD to include staged changes.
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
       * Defaults to stat.
       */
      mode?: "full" | "stat" | "name_only";
      /**
       * Path filters after --.
       */
      paths?: Array<string>;
      /**
       * Revision or range. HEAD compares the working tree with the last commit.
       */
      range?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Read-only commit history from HEAD by default. Includes local provenance when available.
     * @returnsGo wsgit.LogResult
     * @catalogReturn auto
     * @tier 1
     * @brief Read recent commits by range or path.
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
       * Include commit bodies (default false).
       */
      include_body?: boolean;
      /**
       * Defaults to 20 for missing or nonpositive values. Maximum 100.
       */
      limit?: int;
      /**
       * Optional revision range.
       */
      range?: string;
      /**
       * Path filters after --.
       */
      paths?: Array<string>;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace git {
    /**
     * List unresolved commit follow-ups as of the range end (read-only). Includes ## Follow-ups without matching ## Resolves in the same walk.
     * @returnsGo wsrationale.FollowupResult
     * @catalogReturn auto
     * @tier 1
     * @brief List unresolved review follow-ups by category and minimum severity.
     */
    function followups(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Defaults to all categories.
       * @enumRef wsgit.FollowupCategories
       */
      category?: "review";
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Inclusive minimum in ascending severity order. Defaults to all levels.
       * @enumRef wsgit.FollowupLevels
       */
      min_level?: "minor" | "important" | "critical";
      /**
       * Revision range (e.g. <start>..HEAD). Defaults to all history from HEAD.
       */
      range?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace rationale {
    /**
     * Results group quotes by ticket thread. limit caps distinct threads per page (default 12, max 100). The page stops before the first extra thread, and threads can recur on later pages. Only fully absent threads count as omitted threads. A thread that still renders after a byte trim is reported separately as partially trimmed, and byte trims also set truncated and continuation metadata. Time order sorts author date desc, then committer Unix seconds desc, then pointer asc. Undated and ticket records use ts=0 and sort after timestamped commits on the same date. order defaults to relevance with query, otherwise time. Combine query with at most one of paths, site or pickaxe. Narrow paths first to avoid broad scans. Only time order emits next_before for older results, and before works in both orders. The current cursor is <date>|<ts>|<pointer>, and legacy date-only and <date>|<pointer> cursors keep their old boundary. Older readers parse the timestamped cursor as a pointer, so same-day continuation across reader versions is not lossless. include_merges defaults to false when paths is set, even with query, since or kinds, and to true in all other modes; set it true with paths to surface merge-commit rationale or false to exclude merges in any mode.
     * @wireDesc Search rationale and decisions. Narrow paths. Use at most one of paths/site/pickaxe. See ws/doc.
     * @returnsGo wsrationale.jsonResult
     * @tier 2
     * @brief Search rationale by text, paths, site or pickaxe.
     */
    function query(args: {
      /**
       * Session key.
       */
      session_key: string;
      /**
       * Exclude this ticket stem.
       * @wireOmit
       */
      exclude_stem?: string;
      /**
       * Older than YYYY-MM-DD or next_before cursor.
       */
      before?: string;
      /**
       * Default compact. Full includes all page records, paths and provenance.
       * @wireOmit
       */
      detail?: "compact" | "full";
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Include merges (false with paths).
       */
      include_merges?: boolean;
      /**
       * commit, ticket (both by default).
       */
      kinds?: Array<string>;
      /**
       * Distinct threads per page (default 12, max 100). Threads can recur.
       */
      limit?: int;
      /**
       * Regex match number (default 1).
       * @wireOmit
       */
      occurrence?: int;
      /**
       * Defaults to relevance with query, else time. Time is author date desc, committer sec desc, pointer asc.
       * @wireOmit
       */
      order?: "relevance" | "time";
      /**
       * Commit, ticket or thread path globs.
       */
      paths?: Array<string>;
      /**
       * git log -S string.
       */
      pickaxe?: string;
      /**
       * BM25 query.
       */
      query?: string;
      /**
       * YYYY-MM-DD, inclusive.
       */
      since?: string;
      /**
       * path:/regex/,+N (default +10) or path#Lstart-Lend.
       */
      site?: string;
      /**
       * Only these ticket threads.
       * @wireOmit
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
     * Read the Git merge-base hash for two revisions (read-only).
     * @returnsGo wsgit.MergeBaseResult
     * @catalogReturn auto
     * @tier 1
     * @brief Find the common ancestor of two revisions.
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
     * Preview serial merges and independent conflict repairs from local branch snapshots (read-only). Use json for full paths and snapshot OIDs.
     * @returnsGo mcp.mergePlanResult
     * @catalogReturn auto
     * @tier 1
     * @brief Preview branch integration and conflicts without changing branches.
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
       * Code Mode fills blank or omitted format with json.
       * @default "text"
       */
      format?: "text" | "json";
      /**
       * Local target branch. Defaults to the current branch. Required on detached HEAD.
       */
      target?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Merge as lead only with a clean index. Check for policy_blocked or conflict even without a tool error. Unstaged and untracked changes can follow you to the target. A conflict leaves the merge in progress on target and retains the source. Landing stays on target and attempts to delete impl/* or goal/* sources. Clear review debt with a stamp or an approved watermark_override.
     * @wireDesc Merge as lead with a clean index, leaving conflicts on target. Check outcome. Tries to delete merged impl/* and goal/* sources. Stamp review debt or use watermark_override. Default --no-ff. Check linear_docs support for non-release docs.
     * @returnsGo mcp.implMergeResult
     * @catalogReturn auto
     * @tier 1
     * @brief Lead only. Land reviewed branches.
     */
    function merge(args: {
      /**
       * Defaults to merge (--no-ff). Check support before using linear_docs for non-release docs only.
       * @wireOmit
       */
      strategy?: "merge" | "linear_docs";
      /**
       * Pre-Review trailer.
       * @wireOmit
       */
      pre_review?: "full" | "lite" | "skip";
      /**
       * Single line.
       * @wireOmit
       */
      title: string;
      /**
       * At least one nonblank rationale.
       * @wireOmit
       */
      ai_context: Array<string>;
      /**
       * Session key.
       */
      session_key: string;
      /**
       * Source defaults to current branch.
       */
      branch?: string;
      /**
       * Commit body.
       * @wireOmit
       */
      description?: string;
      /**
       * Full source_oid from refusal.
       * @wireOmit
       */
      expected_source_oid?: string;
      /**
       * Full target_oid from refusal.
       * @wireOmit
       */
      expected_target_oid?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Nonblank user-approved reason for watermark_override.
       * @wireOmit
       */
      reason?: string;
      /**
       * main/master only. User approval and both refusal OIDs. Separate debt gate.
       * @default false
       */
      release_target_override?: boolean;
      /**
       * Must match impl root. Required otherwise.
       */
      target?: string;
      /**
       * Ticket updates.
       * @wireOmit
       */
      updated_tickets?: Array<string>;
      /**
       * One merge. User approval, nonblank reason and both refusal OIDs.
       * @default false
       */
      watermark_override?: boolean;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Commit explicit paths. Leaf and read-only callers cannot commit. Ticket moves can include both paths. Verified incoming merge changes may join the commit. Unrelated staging blocks it.
     * @wireDesc Commit listed paths. No leaf or read-only callers.
     * @returnsGo wsgit.CommitResult
     * @catalogReturn auto
     * @tier 1
     * @brief Commit explicit paths with AI Context on the expected branch.
     */
    function commit(args: {
      /**
       * At least one path.
       */
      paths: Array<string>;
      /**
       * Single line.
       * @wireOmit
       */
      title: string;
      /**
       * One or more nonblank lines.
       */
      ai_context: Array<string>;
      /**
       * From memory, never copy HEAD. Rejects mismatch or detached HEAD.
       */
      expected_branch: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Body before AI Context.
       * @wireOmit
       */
      description?: string;
      /**
       * Root lead only for ownerless work. Workers omit and report to lead. IDs follow input order.
       */
      followups?: Array<{
        /**
         * @enumRef wsgit.FollowupLevels
         */
        level: "minor" | "important" | "critical";
        /**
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
       * IDs to resolve. Unknown IDs warn.
       */
      resolves?: Array<string>;
      /**
       * Omit to infer staged moves and Result/Edition headings. [] disables inference.
       */
      updated_tickets?: Array<string>;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace worktree {
    /**
     * Lease a pooled checkout instead of raw git worktree add, then release it. Requires a lead or agent with write access, never a leaf. Profiles include full and housekeeping (ai-docs only). Reuses an idle match or creates a checkout, resets it and runs hooks. Hook failure quarantines it. Refuses profiles that hide the tracked ticket board. The bound key is for the caller. agent.spawn mints its own child key. Check up to 32 skipped_candidates for occupants or active_jobs. User Git locks are preserved. Ask the user before acting on stale nudges with worktree.remove.
     * @returnsGo mcp.worktreeAcquireResult
     * @catalogReturn auto
     * @tier 1
     * @brief Lease a pool checkout by profile. Returns its path and bound key.
     */
    function acquire(args: {
      /**
       * Commit-ish for a new target branch.
       */
      base: string;
      /**
       * Pass the profile name, e.g. build for worktree.profile.build in config.list.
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
       * Check out this branch, creating it on base if absent. Omit only if base is an unused local branch.
       */
      target_branch?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace worktree {
    /**
     * Return a checkout by path or key, discarding unpreserved changes. Requires a lead or agent with write access, never a leaf. For a lease, use the worker, acquirer or an ancestor of the acquirer. A root lead may also name the lease key. Owned idle children may close automatically. Running exec jobs block even forced release. Failed pre_release hooks keep the lease. Runs reset --hard and clean -ffdx, discarding uncommitted and unpreserved ignored files. A missing profile preserves nothing. Detaches HEAD, records preserved size and ends the lease. Checkout and key remain. Prior agents cannot launch, wake or resume there.
     * @returnsGo mcp.worktreeReleaseResult
     * @catalogReturn auto
     * @tier 1
     * @brief Return a checkout to the pool. Active children require force.
     */
    function release(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Root lead only. Override a foreign lease, dirty unleased tree or children bound since last release. Interrupts their turns. Confirm owner and children are gone or agree first.
       */
      force?: boolean;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Bound worker key. Only a root lead may use it as authority.
       */
      key?: string;
      /**
       * Absolute checkout path. Takes precedence over key.
       */
      path?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace worktree {
    /**
     * Only leads can delete a pooled checkout by path or key, keeping the branch. Refuses dirty, primary, foreign, busy or user-locked trees, bound agents, recent leases (worktree.nudge_stale_days), branch commits unreachable from other branches or detached commits unreachable from refs. A missing profile skips pre_remove hooks with a notice. Hook failure keeps the tree. Checks can still abort removal after hooks run. Also cleans unregistered pool directories containing only empty directories.
     * @returnsGo mcp.worktreeRemoveResult
     * @catalogReturn auto
     * @tier 1
     * @brief Lead only. Remove an unoccupied pool checkout and keep its branch.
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
       * Bound worker session key.
       */
      key?: string;
      /**
       * Absolute checkout path. Takes precedence over key.
       */
      path?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace worktree {
    /**
     * List pooled checkouts for worktree.release (lead only, read-only). Excludes primary, foreign and missing directories. Untracked files count as changes. Detached branches, absent leases and missing key times appear as null. Reading leaves key times unchanged. Judge staleness yourself. In runtime_snapshot, null occupants or active_jobs mean unknown. This diagnostic never authorizes release or removal. Only clean entries get release nudges.
     * @returnsGo mcp.worktreeListResult
     * @catalogReturn auto
     * @tier 1
     * @brief Lead only. Read pool checkout, branch and lease status.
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

