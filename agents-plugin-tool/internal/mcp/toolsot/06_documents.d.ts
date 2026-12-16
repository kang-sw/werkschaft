// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  /**
   * Map ai-docs and list active tickets for the session worktree, including a count of tickets hidden by sparse checkout when applicable.
   * @tier 2
   * @brief Render the ws project document map and active ticket inventory.
   */
  function project_tree(args: {
    /**
     * Your ws session key.
     */
    session_key: string;
  }): string;
}

declare namespace ws {
  namespace infra {
    /**
     * Load an infra document or bootstrap template from the bundled resources. Paths and stems containing '..' are rejected.
     * @tier 2
     * @brief Read a bundled ws infra document by bare stem or filename.
     */
    function read(args: {
      /**
       * Bare stem such as impl-playbook, optionally ending in .md.
       */
      name: string;
    }): string;
  }
}

declare namespace ws {
  namespace convention {
    /**
     * Load a bundled convention by name. Paths are rejected. The aliases ticket, tickets and ticket-convention select ticket-conventions.
     * @tier 2
     * @brief Read a bundled ws convention document by bare stem or filename.
     */
    function read(args: {
      /**
       * Bare stem such as ticket-conventions, optionally ending in .md.
       */
      name: string;
    }): string;
  }
}

