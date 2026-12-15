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
     * @brief Inspect Git changes for a range or paths, staged or unstaged; read-only.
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
     * @brief Read recent Git commits with optional range and count filters; does not change the checkout.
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
      /**
       * Optional path filters appended after --.
       */
      paths?: Array<string>;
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
     * paths, site, and pickaxe are mutually exclusive; query combines with any one.
     * site defaults to +10 lines. next_before is emitted only for order time.
     * @returnsGo wsrationale.jsonResult
     * @wireDesc Search rationale and ticket decisions.
     * @tier 2
     * @brief Search commit rationale and ticket decisions by text, paths, site or pickaxe; quotes group by ticket thread.
     */
    function query(args: {
      /**
       * Session key.
       */
      session_key: string;
      /**
       * Exclude stem.
       */
      exclude_stem?: string;
      /** YYYY-MM-DD or a next_before cursor; older records only. */
      before?: string;
      /** full: all records, paths, provenance. */
      detail?: "compact" | "full";
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * commit, ticket. Default both.
       */
      kinds?: Array<string>;
      /**
       * Default 12, max 100.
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
       * path:/regex/,+N or path#Lstart-Lend.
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
     * Commit explicit paths.
     * @returnsGo wsgit.CommitResult
     * @tier 1
     * @brief Commit explicit paths on the expected branch with AI Context. Keeps unrelated changes unstaged.
     */
    function commit(args: {
      /**
       * Stage only these paths.
       */
      paths: Array<string>;
      /**
       * Title.
       */
      title: string;
      /**
       * AI Context list.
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
       * Root lead only; workers omit/report to lead; ownerless work; IDs in order.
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
     * Lead or agent (not leaf/read-only). Lease pooled profile checkout: reuse idle or create, check out target_branch (created on base if absent), reset, run hooks, mint caller-scoped bound key; agent.spawn mints child key. Use instead of raw git worktree add; release afterward. Refuses hiding tracked ticket board. Hook failure quarantines and fails. Stale nudges need user judgment (worktree.remove). Bounded skipped_candidates give path, reason, detail, occupants, active_jobs; locked preserves user Git locks. Profiles: full, housekeeping (ai-docs only), worktree.profile.NAME (config.list). Text default.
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
       * Profile from config.list (e.g. full, housekeeping); reuse requires a match.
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
       * Create if absent and check out. If omitted, base must be a local branch unused by other worktrees.
       */
      target_branch?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace worktree {
    /**
     * Lead or agent (not leaf/read-only). Return by path or worker key: pre_release hooks, reset --hard, clean -ffdx (discard uncommitted and unpreserved ignored files), detach HEAD, record preserved size, remove lease. Hook failure keeps lease. Keeps tree and key. Caller must be lease worker, acquirer or acquirer ancestor; path suffices. Refuses foreign leases, dirty unleased trees or children bound since last release unless forced. Pre-release agents cannot launch, wake or resume there. Text default.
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
     * Lead-only. Delete pooled checkout; keep branch. Refuses dirty trees, branch commits unreachable from other branches, detached commits unreachable from refs, primary/foreign trees, recent leases (worktree.nudge_stale_days), bound agents, busy reservations and user Git locks. Runs pre_remove hooks outside repo locks; failure keeps tree, missing profile skips with note. Rechecks occupancy, status, commits, lease and native lock under transaction/reservation; moves to .trash, unregisters lease/profile, clears quarantine, deletes files asynchronously. Failed move changes nothing. Recovers stale ws-provisioning locks only under exclusive reservation. Post-hook abort reports hooks ran but removal failed. Also cleans unregistered pool dirs containing only empty dirs. Returns path, profile, kept branch and hook argv/scope/exit codes. Text default; format=json for structure.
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
     * Lead-only, read-only. List pooled checkouts accepted by worktree.release; exclude primary/foreign/missing dirs. Reports path, branch (null if detached), dirt including untracked files, HEAD time, newest dirty-path mtime and acquire lease (worker_key, parent_key, acquired_at, key mtimes; missing key null; absent lease null). Reads keys without refreshing mtimes. runtime_snapshot adds observed_at, occupants/active_jobs (null if unknown), provisioning_reserved, optional provisioning metadata and warnings; no extra reads for ordinary entries. Snapshot is diagnostic, never release/removal authority. Reader judges liveness/staleness. Clean entries get release nudge; dirty entries do not. Text default; format=json for structure.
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

