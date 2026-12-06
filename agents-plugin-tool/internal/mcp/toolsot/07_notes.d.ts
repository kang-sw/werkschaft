// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace note {
    /**
     * Write notes to worktree (ephemeral), clone (project, untracked), machine, or repo (git-tracked) layer. Clone and machine require a reason. Notes persist until erased; session state belongs in agenda.set. Each key is overwritten including priority and expose_to_workers (omitted writes false); higher priority surfaces first.
     * @returnsGo wsnote.Record[]
     * @tier 1
     * @brief Upsert durable notes by layer; clone/machine require a reason. Session context belongs in agenda.
     */
    function write(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Layer: worktree by default; clone or machine only for facts needed across worktrees or projects; repo is git-tracked under ai-docs/ws-notes/.
       */
      layer: "worktree" | "clone" | "machine" | "repo";
      /**
       * Notes to write, each {"key": string, "value": string, "priority": integer, "expose_to_workers": boolean}. priority defaults to 0 (larger surfaces first); expose_to_workers defaults to false (omitted writes false, even on overwrite) and injects the visible note into spawned workers' instructions.
       */
      notes: Array<object>;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Required when layer is "clone" or "machine", rejected as missing when empty: why a session in another worktree (clone) or another project (machine) would fail without this note. Checked only; not stored.
       */
      reason?: string;
    }): Record<string, unknown>[];
  }
}

declare namespace ws {
  namespace note {
    /**
     * Erase notes by key from the machine, worktree, clone, or repo note layer.
     * @tier 2
     * @brief Erase notes by key from the machine, worktree, clone, or repo note layer.
     */
    function erase(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Which layer to erase from: "machine", "worktree", "clone", or "repo".
       */
      layer: "machine" | "worktree" | "clone" | "repo";
      /**
       * Note keys to erase. A missing key is a no-op.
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
     * Mute notes by key on the machine, worktree, clone, or repo note layer: sets visible=false so they are excluded from the workflow_manual ambient Notes block and its cap budget (a muted note frees a slot for a previously elided visible note), but note.query still returns them unchanged. Idempotent (muting an already-muted key is a no-op) and never restamps written_at.
     * @tier 2
     * @brief Hide notes from the ambient workflow manual without erasing them; note.query still reads muted records. Idempotent; keeps timestamps.
     */
    function mute(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Which layer to mute on: "machine", "worktree", "clone", or "repo".
       */
      layer: "machine" | "worktree" | "clone" | "repo";
      /**
       * Note keys to mute. A missing key is a no-op.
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
     * Unmute notes by key on the machine, worktree, clone, or repo note layer: sets visible=true, restoring them to the workflow_manual ambient Notes block. Idempotent (unmuting an already-visible key is a no-op) and never restamps written_at.
     * @tier 2
     * @brief Unmute notes by key on the machine, worktree, clone, or repo note layer: sets visible=true, restoring them to the workflow_manual ambient Notes block.
     */
    function unmute(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Which layer to unmute on: "machine", "worktree", "clone", or "repo".
       */
      layer: "machine" | "worktree" | "clone" | "repo";
      /**
       * Note keys to unmute. A missing key is a no-op.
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
     * Query notes by key glob and written_at range, including bodies hidden by workflow_manual and each note's expose_to_workers worker-exposure flag. A single layer returns untagged records; an array or omitted layer returns layer-tagged records. Ordered by descending priority, newest written_at, then key.
     * @returnShape ({ key: string; value: string; priority: number; written_at: string; visible: boolean; expose_to_workers: boolean; })[] | ({ key: string; value: string; priority: number; written_at: string; visible: boolean; expose_to_workers: boolean; layer?: string; })[]
     * @tier 1
     * @brief Query notes including muted bodies. Single-layer results are untagged; multiple layers tag each row.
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
       * Optional inclusive lower bound on written_at (RFC3339 or a date prefix such as "2026-08-01").
       */
      from?: string;
      /**
       * Optional key glob (path.Match syntax, e.g. "ticket.*"). Omit or "*" to match every key.
       */
      glob?: string;
      /**
       * Layer name or array; omit to search all. A single string returns untagged records; array or omission tags each layer.
       * @enumRef noteLayerEnumValues
       */
      layer?: ("worktree" | "clone" | "machine" | "repo") | Array<"worktree" | "clone" | "machine" | "repo">;
      /**
       * Optional inclusive upper bound on written_at (RFC3339 or a date prefix).
       */
      then?: string;
    }): Record<string, unknown>[];
  }
}

