// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace note {
    /**
     * Write persistent notes by layer as a top-level lead. Notes remain until erased. Use agenda.set for session state. Overwrites preserve visibility but reset omitted priority and expose_to_workers. New keys start visible.
     * @returnsGo wsnote.Record[]
     * @catalogReturn auto
     * @tier 1
     * @brief Save notes by layer. Clone and machine need a reason. Use agenda for sessions.
     */
    function write(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Prefer ephemeral worktree notes. Clone shares untracked notes across project worktrees. Machine spans projects. Repo tracks ai-docs/ws-notes/ in Git.
       */
      layer: "worktree" | "clone" | "machine" | "repo";
      /**
       * One or more objects. Each needs a nonblank string key and a string value (may be empty). Optional integer priority defaults to 0 (higher first). Boolean expose_to_workers defaults to false and injects visible notes into worker instructions. No other fields.
       */
      notes: Array<object>;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * For clone or machine, explain why another worktree or project would fail without this note. Must be nonblank. Checked only, never stored.
       */
      reason?: string;
    }): Record<string, unknown>[];
  }
}

declare namespace ws {
  namespace note {
    /**
     * Erase matching keys in one layer as a top-level lead. With format=json, returns trimmed input keys including missing ones.
     * @tier 2
     * @brief Delete notes by key from one layer.
     */
    function erase(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      layer: "machine" | "worktree" | "clone" | "repo";
      /**
       * One or more nonblank keys to erase. Missing keys are ignored.
       */
      keys: Array<string>;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): string[];
  }
}

declare namespace ws {
  namespace note {
    /**
     * Mute notes by key as a top-level lead. Sets visible=false, freeing workflow_manual space for other notes. Idempotent. Preserves written_at. With format=json, returns trimmed input keys including unchanged ones.
     * @tier 2
     * @brief Hide notes from the ambient manual while keeping them readable by note.query.
     */
    function mute(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      layer: "machine" | "worktree" | "clone" | "repo";
      /**
       * One or more nonblank keys to mute. Missing keys are ignored.
       */
      keys: Array<string>;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): string[];
  }
}

declare namespace ws {
  namespace note {
    /**
     * Unmute notes by key as a top-level lead. Sets visible=true for workflow_manual. Idempotent. Preserves written_at. With format=json, returns trimmed input keys including unchanged ones.
     * @tier 2
     * @brief Restore notes to the ambient workflow manual.
     */
    function unmute(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      layer: "machine" | "worktree" | "clone" | "repo";
      /**
       * One or more nonblank keys to unmute. Missing keys are ignored.
       */
      keys: Array<string>;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): string[];
  }
}

declare namespace ws {
  namespace note {
    /**
     * Search notes by key glob and written_at range. Includes muted bodies hidden from workflow_manual and each note's expose_to_workers flag. Sorts by highest priority, newest written_at, then key. Any layer failure fails the query.
     * @returnShape ({ key: string; value: string; priority: number; written_at: string; visible: boolean; expose_to_workers: boolean; })[] | ({ key: string; value: string; priority: number; written_at: string; visible: boolean; expose_to_workers: boolean; layer?: string; })[]
     * @catalogReturn { key: string; value: string; visible: boolean }[] | { key: string; value: string; visible: boolean; layer?: string }[]
     * @tier 1
     * @brief Read notes including muted ones. Multi-layer results tag each row.
     */
    function query(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Inclusive written_at lower bound (RFC3339 or YYYY-MM-DD).
       */
      from?: string;
      /**
       * Key glob (path.Match, e.g. ticket.*). Omit or use * for all.
       */
      glob?: string;
      /**
       * One string gives untagged rows. A nonempty array (even one layer) or omission (all layers) tags rows by layer.
       * @enumRef noteLayerEnumValues
       */
      layer?: ("worktree" | "clone" | "machine" | "repo") | Array<"worktree" | "clone" | "machine" | "repo">;
      /**
       * Inclusive written_at upper bound (RFC3339 or YYYY-MM-DD).
       */
      then?: string;
    }): Record<string, unknown>[];
  }
}

