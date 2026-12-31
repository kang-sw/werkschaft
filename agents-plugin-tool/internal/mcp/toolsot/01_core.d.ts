// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  /**
   * Search visible ws tools or fetch lossless documentation and a TypeScript signature with ws.doc({ tool: "ws/path.generate" }). Exact lookup ignores search filters and fails for unavailable tools. Compact text by default, including in ws/do. Request json for structured results.
   * @returnShape { count: number; filters: { query?: string; namespace?: string; tier?: 0 | 1 | 2 }; tools: { name: string; canonical_name: string; tier: 0 | 1 | 2; brief: string; return_type: string }[] }
   * | { name: string; canonical_name: string; tier: 0 | 1 | 2; brief: string; description: string; signature: string; return_type: string; parameters: { name: string; type: string; required: boolean; description: string; schema: Record<string, unknown> }[]; input_schema: Record<string, unknown>; returns?: string }
   * | { description: string }
   * @tier 0
   * @brief Search visible tools or get full docs and a TS signature.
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
    /** Session key for visibility and authority filters. Defaults to the connection identity. */
    session_key?: string;
    /** "json" for structured output. */
    format?: string;
  }): string;
}

declare namespace ws {
  /**
   * Execute ES6+ JS with ws tools (no TypeScript). Limits: 32 KiB script, 32 main tool calls. Pass large payloads via blobs and ws.blob("KEY"). Preflights syntax, security, visibility and arguments. Trace on request, diagnostics or undefined return.
   * Process large paged results one page at a time instead of joining them into one string before splitting or parsing.
   * @wireDesc Execute ES6+ JS with ws tools (no TypeScript). Limits: 32 KiB script, 32 main tool calls. Pass large payloads via blobs and ws.blob("KEY"). Preflights syntax, security, visibility and arguments. Trace on request, diagnostics or undefined return.
   * @tier 0
   * @brief Run JS with ws tools. Trace on request, diagnostics or undefined return.
   * @additionalProperties false
   */
  function do_(args: {
    /** ES6+ JS calling synchronous ws.* tools (they throw: try/catch, not .catch(); top-level return/await; not TS). */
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
   * Call directly before a task or step for rules, signatures and notes. Responses <=4 KiB arrive inline. For a payload_path manifest, read every page before acting via ws/do ws.fs_read (workers may use direct ws/fs.read) with the literal absolute payload_path, format:"json" and max_bytes:4096. Read one page per call, passing exact next_offset as offset and next_byte_offset as byte_offset (missing values default to 0) until truncated is false. Never repeat prepare for paging. Follow rules_verbatim and notes, then use schemas_verbatim via ws/do in a separate call. [direct] tools require top-level calls. BLOCK/REDIRECT unlocks nothing. Obey situational_note. Set force_redeliver when prior rules are missing.
   * @returnsGo mcp.PrepareResponse
   * @tier 0
   * @brief Get the rules and tools for your next step.
   * @additionalProperties false
   */
  function prepare(args: {
    /** What you are about to do, in one or two sentences. */
    intent: string;
    /** Current workflow step, when one applies. */
    step?: string;
    /** Send text again that this session already received. */
    force_redeliver?: boolean;
    /** Your ws session key (auto-filled for hosted lead connections). */
    session_key?: string;
  }): Record<string, unknown>;
}

declare namespace ws {
  /**
   * Trigger session compaction. The session stops as soon as the call returns while a separate summarizer writes the checkpoint.
   * @returnsGo mcp.compactJSONResult
   * @catalogReturn auto
   * @tier 1
   * @brief Compact the session. It stops while a summarizer checkpoints.
   */
  function compact(args: {
    /**
     * Your ws session key.
     */
    session_key: string;
    /**
     * Optional key context hint passed to the compactor.
     */
    hint?: string;
  }): Record<string, unknown>;
}

declare namespace ws {
  /**
   * Call a ws tool by name when it is missing from the client's tool list. Omit tool to list names or arguments for the description and schema. Pass {} to run without arguments.
   * @tier 2
   * @brief Call an unlisted tool. Omit arguments for its schema, tool for names.
   */
  function call(args: {
    /**
     * Target arguments.
     */
    arguments?: object;
    /**
     * List/schema authority. Fills a blank inner session key if accepted.
     */
    session_key?: string;
    /**
     * Canonical name or advertised alias, except call itself.
     */
    tool?: string;
  }): string;
}

declare namespace ws {
  namespace runtime {
    /**
     * Return ws-mcp runtime metadata for compatibility checks. Text skips empty version or source commit fields.
     * @returnShape { version: string; source_commit: string }
     * @tier 2
     * @brief Read running ws-mcp version and source commit.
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
     * Read the latest in-process debug events in chronological order, one JSON object per line.
     * @tier 2
     * @brief Return recent MCP debug events as JSONL.
     */
    function debug_events(args: {
      /**
       * Return at most 256 events. Omitted or nonpositive limits default to 80.
       */
      limit?: int;
    }): string;
  }
}

declare namespace ws {
  namespace session {
    /**
     * List a lead's descendant session keys, defaulting to immediate live children. Use depth 0 for the full subtree. Leaf and delegate callers are excluded, but both roles can appear in results.
     * @returnShape { session_key: string; depth: number; children: { key: string; scope: string; parent: string; depth: number; live: boolean; root: string; note?: string }[] }
     * @tier 2
     * @brief List a lead's live children. depth=0 lists all.
     */
    function children(args: {
      /**
       * Caller's lead session key whose descendants should be enumerated.
       */
      session_key: string;
      /**
       * Maximum descendant depth to return. Defaults to 1. Use 0 for the full subtree.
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
       * Default "any" includes all scopes, even leaf keys. Use "control" for leads or "delegate" for delegates.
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
   * Lead-only workflow primitive. Consult ws:workflow-manual before use.
   * @wireDesc Reserved workflow primitive. See ws:workflow-manual before use.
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
     * Upsert a session agenda blob or apply an RFC 7396 JSON Merge Patch. This working memory keeps context, rationale, next steps and pending questions across compaction and resume with the same key. Read with agenda.list and clear finished work with agenda.clear. Use todo for the ordered checklist and note.write for durable facts.
     * @tier 1
     * @brief Save or merge-patch context. Use note.write for durable facts.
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
       * By default, replace the blob. Set true to send only changes as a patch object. Objects merge recursively, arrays and scalars replace whole fields, and null removes a field. Replace the blob to store a literal null field. Missing or non-object blobs start as {}. Use agenda.clear to remove the key.
       */
      merge?: boolean;
    }): string;
  }
}

declare namespace ws {
  namespace agenda {
    /**
     * Remove one session agenda blob or clear every blob. A missing key is a no-op.
     * @tier 1
     * @brief Clear one key, or all with all=true.
     */
    function clear(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Set true to clear every blob and ignore key. Defaults to false.
       */
      all?: boolean;
      /**
       * Required unless all is true.
       */
      key?: string;
    }): string;
  }
}

declare namespace ws {
  namespace agenda {
    /**
     * Show a one-line summary for each session agenda key by default. Choose either key for one bare JSON value or full=true for Markdown with a JSON block per key. Empty lists return text. A missing key is an error.
     * @tier 1
     * @brief List summaries, or JSON by key or per section with full=true.
     */
    function list(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Show all values in sorted key order. Defaults to false.
       */
      full?: boolean;
      /**
       * Pretty-print this blob alone.
       */
      key?: string;
    }): string;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Resolve a ticket's canonical branch before provisioning, using the merge root and ticket identity from route.resolve_implement. This checks syntax only and does not inspect whether the branch exists or has landed. worktree.acquire and route.resolve_implement decide whether to recreate or block. Use text or json, ignoring case and outer whitespace. Blank or omitted format gives text directly and JSON in ws/do. Other values fail.
     * @returnShape { branch: string; merge_root: string; ticket_stem: string }
     * @catalogReturn { branch: string; merge_root: string; ticket_stem: string }
     * @tier 1
     * @brief Name a ticket branch from the exact base by syntax only.
     */
    function resolve_impl_branch(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Nonblank ticket stem.
       */
      ticket_stem: string;
      /**
       * Exact run base or current branch, including goal/* or impl/*. Detached HEAD is invalid.
       */
      base: string;
      /**
       * Output format.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace route {
    /**
     * Only the ticket-worker playbook should call this step to store the 'implement' agenda blob and replace the todo checklist. The playbook supplies params. Normalized routing facts and observed Git branch state determine one implementation verdict.
     * @tier 2
     * @brief Ticket-worker only. Resolve routing, store verdict, replace checklist.
     * @additionalProperties true
     */
    function resolve_implement(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Playbook routing input. See the ticket-worker route step for fields. Pass them at the top level or inside params.
       */
      params?: object;
    }): string;
  }
}

declare namespace ws {
  namespace todo {
    /**
     * Add a pending step to the session checklist with a unique key and title. Erased keys are reusable.
     * @tier 1
     * @brief Add a unique step. Only before and after use ref_key. Reuse erased keys.
     */
    function add(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Unique in the active list after lowercasing. Use letters a-z, digits, '.', '_' or '-' with no whitespace.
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
       * Defaults to "end" (append).
       */
      position?: "end" | "before" | "after";
      /**
       * Existing step key, required for before/after and forbidden for end.
       */
      ref_key?: string;
    }): string;
  }
}

declare namespace ws {
  namespace todo {
    /**
     * Set a checklist step to pending, wip, done or defer and return a full checkpoint todo rendering in order. Text shows instructions only for adjacent actionable items. An indented ...+ marks hidden instructions. Keep context and rationale in agenda.set.
     * @tier 1
     * @brief Set step status and return a checkpoint. Keep context in agenda.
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
     * @brief Remove one todo step by key.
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
     * @brief Clear all steps, or only done ones with done_only.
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
     * Show the session checklist with visible {key} tokens. Summary (default) keeps pending and wip blocks plus one neighbor on each side, collapsing other rows to '...'. Full shows every step. Keep context and rationale in agenda.set.
     * @tier 1
     * @brief Show ordered steps and keys. Summary folds inactive, full shows all.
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
     * @brief Read one todo step as JSON.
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
     * @brief Move a contiguous step span before or after ref_key.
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
     * List sorted API documentation domains under ai-docs/.deps. Only non-hidden directories count. A missing cache yields an empty list. Direct calls default to text, ws/do to a JSON array.
     * @tier 2
     * @brief List cached API doc domains.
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

