// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace memo {
    /**
     * Requires a companion-work lead and a memo host. Dashboard Memo displays the same machine-wide list in every workspace.
     * @tier 2
     * @brief List all Dashboard Memos shared across workspaces on this machine.
     */
    function list(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): { memos: Record<string, unknown>[]; count: number };
  }
}

declare namespace ws {
  namespace memo {
    /**
     * Requires a companion-work lead and a memo host. Creates a memo shared across all workspaces and broadcasts it live to open dashboard tabs.
     * @returnShape { memo: { id: string; text: string; }; count: number }
     * @tier 2
     * @brief Add a machine-wide Dashboard Memo and notify open tabs.
     */
    function add(args: {
      /**
       * Memo text to add (1 to 8000 UTF-8 bytes after trimming).
       */
      text: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace memo {
    /**
     * Requires a companion-work lead and a memo host. Replaces the memo across all workspaces and broadcasts the change live to open dashboard tabs.
     * @returnShape { memo: { id: string; text: string; }; count: number }
     * @tier 2
     * @brief Edit a machine-wide Dashboard Memo by ID and notify open tabs.
     */
    function edit(args: {
      /**
       * ID of the memo to update.
       */
      id: string;
      /**
       * Replacement memo text (1 to 8000 UTF-8 bytes after trimming).
       */
      text: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace memo {
    /**
     * Requires a companion-work lead and a memo host. Removes the memo across all workspaces and broadcasts the deletion live to open dashboard tabs.
     * @returnShape { deleted_id: string; count: number }
     * @tier 2
     * @brief Delete a machine-wide Dashboard Memo by ID and notify open tabs.
     */
    function delete_(args: {
      /**
       * ID of the memo to delete.
       */
      id: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
    export { delete_ as delete };
  }
}

