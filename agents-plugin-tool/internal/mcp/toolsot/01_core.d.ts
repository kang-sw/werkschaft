// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  /**
   * Search visible ws tools or fetch lossless full documentation and TypeScript signature for one tool. Example: ws.doc({ tool: "ws/path.generate" }).
   * @tier 0
   * @brief Search visible ws tools or fetch lossless full documentation and TypeScript signature for one tool.
   * @additionalProperties false
   */
  function doc(args: {
    /** Exact tool name (canonical or advertised alias) to inspect in full. */
    tool?: string;
    /** Case-insensitive keyword search across visible tool names, briefs, and descriptions. */
    query?: string;
    /** Filter visible tools by namespace prefix (e.g. "git", "tickets", "daemon", "conv"). */
    namespace?: string;
    /** Optional catalog tier filter: 0 (direct), 1 (core catalog), or 2 (on-demand). */
    tier?: 0 | 1 | 2;
    /** Caller ws session key for visibility and authority filtering. */
    session_key?: string;
    /** "json" for structured output; compact text by default. */
    format?: string;
  }): string;
}

declare namespace ws {
  /**
   * Execute ES6+ JS with ws tools (no TypeScript). Limits: 32 KiB script, 32 main tool calls. Pass large payloads via blobs and ws.blob("KEY"). Preflights syntax, security, visibility and arguments. Trace on request, diagnostics or undefined return.
   * @tier 0
   * @brief Run JS with ws tools; trace on request or diagnostics.
   * @additionalProperties false
   */
  function do_(args: {
    /** Plain ES6+ JS script calling ws.* tools (top-level return and await supported; no TS type annotations). */
    code: string;
    /** Call-scoped raw text read through ws.blob(key); never persisted. */
    blobs?: Record<string, string>;
    /** Include the call trace even on clean success with a returned value. */
    trace?: boolean;
    /** Your ws session key (auto-filled for hosted lead connections). */
    session_key?: string;
  }): string;
  export { do_ as do };
}

declare namespace ws {
  /**
   * Queue compaction for the next hosted idle boundary, with optional agenda_updates. Queued means pending.
   * @returnsGo mcp.compactJSONResult
   * @tier 1
   * @brief Queue compaction at the next hosted idle boundary; queued means pending. Defaults to self.
   */
  function compact(args: {
    /**
     * Your ws session key.
     */
    session_key: string;
    /**
     * Self-only map: key -> null (clear), a plain JSON value (replacement), or {value, merge?} (explicit replacement/merge).
     */
    agenda_updates?: object;
    format?: "text" | "json";
    /**
     * Continue turn after compaction; defaults true for self, false for descendant.
     */
    resume?: boolean;
    /**
     * Self-compaction prose and reread paths. An omitted or null field keeps its previously carried value; an empty string clears it.
     * @additionalProperties false
     * @schemaRef wscompact.LeadSummarySchema()
     */
    summary?: {
      current_work?: string;
      mood_rapport?: string;
      next_step?: string;
      /**
       * Worktree text files to inline within the byte budget.
       * @maxItems 12
       */
      reread?: Array<string>;
      residual_details?: string;
      unrecorded_decisions?: string;
      user_preferences?: string;
      working_practices?: string;
    };
    /**
     * Self key or owned descendant key/id:<id>; default self.
     */
    target?: string;
  }): Record<string, unknown>;
}

declare namespace ws {
  /**
   * Call a ws tool by name when it is missing from the client's tool list. No tool: list names. No arguments: show description and schema.
   * @tier 2
   * @brief Call a tool missing from the client list; omit arguments for its schema or omit tool to discover visible names.
   */
  function call(args: {
    /**
     * Arguments to pass to the tool.
     */
    arguments?: object;
    /**
     * Your ws session key for list/schema authority.
     */
    session_key?: string;
    /**
     * Tool name (canonical or advertised alias).
     */
    tool?: string;
  }): string;
}

declare namespace ws {
  namespace runtime {
    /**
     * Return ws-mcp runtime metadata for compatibility checks.
     * @returnShape { version: string; source_commit: string }
     * @tier 2
     * @brief Return ws-mcp runtime metadata for compatibility checks.
     */
    function read(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace runtime {
    /**
     * Return recent in-process MCP debug events as JSONL.
     * @tier 2
     * @brief Return recent in-process MCP debug events as JSONL.
     */
    function debug_events(args: {
      /**
       * Maximum number of events to return. Defaults to 80 and is capped.
       */
      limit?: int;
    }): string;
  }
}

declare namespace ws {
  namespace session {
    /**
     * Return the descendant session-key subtree under a lead session key. Defaults to immediate live children; use depth 0 for the full subtree.
     * @returnShape { session_key: string; depth: number; children: { key: string; scope: string; parent: string; depth: number; live: boolean; root: string; note?: string }[] }
     * @tier 2
     * @brief List a lead key's descendants; depth=0 reads the full subtree. Defaults to immediate live children.
     */
    function children(args: {
      /**
       * Caller's lead session key whose descendants should be enumerated.
       */
      session_key: string;
      /**
       * Maximum descendant depth to return. Defaults to 1; 0 returns the full subtree.
       */
      depth?: int;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Include keys whose bound root path no longer exists. Defaults to false.
       */
      include_dead?: boolean;
      /**
       * Filter descendants by scope. Defaults to any (all scopes).
       */
      scope?: "control" | "delegate" | "any";
      /**
       * Return only descendants carrying no note. Defaults to false.
       */
      unnoted_only?: boolean;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  /**
   * Reserved workflow primitive. See ws:workflow-manual before use.
   * @tier 2
   * @brief Reserved workflow primitive. See ws:workflow-manual before use.
   */
  function ferrule(args: {
    /**
     * Absolute Git worktree root to bind to the session key.
     */
    root: string;
    /**
     * Optional capability scope. Omit or pass "lead" for unrestricted access. Pass "delegate" or "leaf" to restrict the key to that role's allowed tools.
     */
    capability?: "lead" | "delegate" | "leaf";
    /**
     * "json" for structured output.
     */
    format?: string;
    /**
     * Optional parent session key to record coordination lineage. See ws:workflow-manual.
     */
    parent_session_key?: string;
  }): string;
}

declare namespace ws {
  namespace agenda {
    /**
     * Upsert a session agenda blob under a key. Agenda is this session's working memory: what is being done, why, the next step, and pending questions. It survives compaction and resume with the session key; read it back with agenda.list, and clear a blob when its work ends. Use todo for an ordered checklist of steps; keep context, rationale, and pending state in agenda. A fact a future session needs belongs in note.write. Pass merge: true to patch the stored blob (RFC 7396 JSON Merge Patch) instead of replacing it, so a small change does not re-send the whole blob.
     * @tier 1
     * @brief Store session context or apply JSON Merge Patch. Use note.write for durable facts.
     */
    function set(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Agenda blob name to upsert.
       */
      key: string;
      /**
       * Arbitrary JSON object stored under key, or the patch when merge is true.
       */
      value: object;
      /**
       * When true, apply value to the stored blob as an RFC 7396 JSON Merge Patch: a field set to null is removed, an object field merges recursively, and any other value (array, string, number, boolean) replaces the field whole. A missing key or a non-object stored blob is patched as {}. value must be an object. A field cannot be set to a literal null this way; use agenda.clear to remove the whole key. Absent or false replaces the blob.
       */
      merge?: boolean;
    }): string;
  }
}

declare namespace ws {
  namespace agenda {
    /**
     * Remove the session-level agenda blob stored under a key. A missing key is a no-op. Pass all: true instead of key to clear every agenda blob for the session in one call.
     * @tier 1
     * @brief Clear one agenda key, or all keys with all=true. Missing keys are a no-op.
     */
    function clear(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * When true, clear every agenda blob for the session. key is ignored.
       */
      all?: boolean;
      /**
       * Agenda blob name to remove. Omit when all: true.
       */
      key?: string;
    }): string;
  }
}

declare namespace ws {
  namespace agenda {
    /**
     * Enumerate current agenda blob keys for a session, each with a short one-line summary, without needing to guess key names from tool descriptions. Pass key to read that blob's complete JSON value, or full: true to read every blob's complete JSON value in sorted key order. A missing key is an error; key and full are mutually exclusive.
     * @tier 1
     * @brief List agenda keys and summaries; key or full=true reads full JSON values.
     */
    function list(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * When true, return every agenda blob's complete pretty-printed JSON value in sorted key order. Do not combine with key.
       */
      full?: boolean;
      /**
       * Agenda blob name whose complete pretty-printed JSON value to return. A missing key is an error. Do not combine with full.
       */
      key?: string;
    }): string;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Resolve a ticket's canonical implementation branch before worktree provisioning. Pure name resolution: base is the exact run base/current branch (including goal/* or impl/*); no branch is created, and it does not inspect whether the branch exists or has landed (worktree.acquire and route.resolve_implement decide recreate-or-block). Uses the same merge-root and ticket identity authority as route.resolve_implement.
     * @returnShape { branch: string; merge_root: string; ticket_stem: string }
     * @tier 1
     * @brief Resolve a ticket's branch name from the exact base; does not inspect or create branches.
     */
    function resolve_impl_branch(args: {
      /**
       * Caller's ws session key.
       */
      session_key: string;
      /**
       * Ticket identity to derive.
       */
      ticket_stem: string;
      /**
       * Exact base/current branch for the run; must not be detached.
       */
      base: string;
      /**
       * Use json for structured output; default compact text.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace route {
    /**
     * Inner step of the ticket-worker playbook; not a direct entry point — params are constructed by that playbook. Resolves normalized implementation facts and observed Git branch state into one deterministic implementation verdict, stores the 'implement' agenda blob, and replaces the todo list with the derived implement checklist.
     * @tier 2
     * @brief Resolve ticket-worker routing facts into a verdict and replace its agenda and checklist.
     * @additionalProperties true
     */
    function resolve_implement(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Opaque implementation-routing input, constructed by the ticket-worker playbook. Inner step of that playbook; not a direct entry point — see its route step for the full field set.
       */
      params?: object;
    }): string;
  }
}

declare namespace ws {
  namespace todo {
    /**
     * Add a pending step to the session's ordered todo checklist with a caller-provided key (unique within the active list) and title. position defaults to "end" (append); "before"/"after" insert relative to ref_key, which is required for those positions and rejected for "end". Erased keys are reusable.
     * @tier 1
     * @brief Add a uniquely keyed step. before/after require ref_key; end forbids it. Erased keys are reusable.
     */
    function add(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Caller-provided item key. Normalized to lowercase; accepts letters, digits, '.', '_', and '-'; leading or trailing whitespace is rejected; unique within the active list after normalization.
       */
      key: string;
      /**
       * Human-facing item title.
       */
      title: string;
      /**
       * Optional full instruction prose for this item. Null or omit to leave unset.
       */
      instruction?: string | null;
      /**
       * Where to add the item. Defaults to "end" (append). "before"/"after" require ref_key; "end" must not carry one.
       */
      position?: "end" | "before" | "after";
      /**
       * Existing item key to insert before/after. Required when position is before or after; must be omitted when position is end.
       */
      ref_key?: string;
    }): string;
  }
}

declare namespace ws {
  namespace todo {
    /**
     * Mark a step on the session's ordered todo checklist as pending, wip, done, or defer. Session context and rationale belong in agenda.set, not todo. Successful raw/text output includes a full ordered checkpoint todo rendering with instructions only for adjacent actionable items; compact rows with hidden instructions get an indented ...+ marker.
     * @tier 1
     * @brief Set a step to pending, wip, done, or defer; returns an ordered checkpoint. Context belongs in agenda.
     */
    function check(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Item key to update.
       */
      key: string;
      /**
       * New status.
       */
      status: "pending" | "wip" | "done" | "defer";
    }): string;
  }
}

declare namespace ws {
  namespace todo {
    /**
     * Remove a step from the session's todo checklist by key. The key becomes reusable afterwards.
     * @tier 2
     * @brief Remove a step from the session's todo checklist by key.
     */
    function erase(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Item key to remove.
       */
      key: string;
    }): string;
  }
}

declare namespace ws {
  namespace todo {
    /**
     * Remove all steps from the session's todo checklist, or only done steps when done_only is true (leaving pending, wip, defer).
     * @tier 2
     * @brief Remove all steps from the session's todo checklist, or only done steps when done_only is true.
     */
    function clear(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * When true, remove only done items. Defaults to false (remove all).
       */
      done_only?: boolean;
    }): string;
  }
}

declare namespace ws {
  namespace todo {
    /**
     * Show the session's ordered checklist of steps with visible {key} tokens. Session context and rationale belong in agenda.set, not todo. Summary mode (default) shows all pending/wip items plus one adjacent context item on each side of each active block, collapsing the rest to '...'. Full mode shows every item in order.
     * @tier 1
     * @brief Show the ordered checklist and keys; summary collapses inactive ranges, full shows every item.
     */
    function list(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Rendering mode. Defaults to summary.
       */
      mode?: "summary" | "full";
    }): string;
  }
}

declare namespace ws {
  namespace todo {
    /**
     * Return one step from the session's todo checklist as a full JSON payload, including nullable instruction.
     * @returnsGo mcp.todoReadPayload
     * @tier 2
     * @brief Return one step from the session's todo checklist as a full JSON payload, including nullable instruction.
     */
    function read(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Item key to read.
       */
      key: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace todo {
    /**
     * Reorder steps in the session's todo checklist: move the contiguous span [from_key … to_key] as a block to before or after ref_key. ref_key must lie outside the span.
     * @tier 2
     * @brief Reorder steps in the session's todo checklist: move a contiguous span before or after ref_key. ref_key must lie outside the span.
     */
    function reorder(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Contiguous span to move, by key.
       */
      span: {
        /**
         * First item key of the span.
         */
        from_key: string;
        /**
         * Last item key of the span.
         */
        to_key: string;
      };
      /**
       * Destination relative to a ref_key. Set exactly one of before or after.
       */
      position: {
        /**
         * Move the span after this ref_key.
         */
        after?: string;
        /**
         * Move the span before this ref_key.
         */
        before?: string;
      };
    }): string;
  }
}

declare namespace ws {
  namespace api {
    /**
     * Return sorted local API documentation cache domain names under ai-docs/.deps.
     * @tier 2
     * @brief Return sorted local API documentation cache domain names under ai-docs/.deps.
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
    }): string[];
  }
}

