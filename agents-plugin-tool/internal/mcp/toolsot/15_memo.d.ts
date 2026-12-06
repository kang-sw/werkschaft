// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace memo {
    /**
     * List all machine-global Dashboard Memos shared across every workspace and shown in Dashboard Memo.
     * @tier 2
     * @brief List all machine-global Dashboard Memos shared across every workspace and shown in Dashboard Memo.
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
     * Add a machine-global Dashboard Memo (max 8000 UTF-8 bytes after trimming) and broadcast live to open dashboard tabs.
     * @returnShape { memo: { id: string; text: string; }; count: number }
     * @tier 2
     * @brief Add a machine-global Dashboard Memo (max 8000 UTF-8 bytes after trimming) and broadcast live to open dashboard tabs.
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
     * Edit an existing machine-global Dashboard Memo by id (max 8000 UTF-8 bytes after trimming) and broadcast live to open dashboard tabs.
     * @returnShape { memo: { id: string; text: string; }; count: number }
     * @tier 2
     * @brief Edit an existing machine-global Dashboard Memo by id (max 8000 UTF-8 bytes after trimming) and broadcast live to open dashboard tabs.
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
     * Delete a machine-global Dashboard Memo by id and broadcast live to open dashboard tabs.
     * @returnShape { deleted_id: string; count: number }
     * @tier 2
     * @brief Delete a machine-global Dashboard Memo by id and broadcast live to open dashboard tabs.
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

