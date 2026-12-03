// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  /**
   * Render the ws project document map and active ticket inventory.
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
     * Read a bundled ws infra document by bare stem or filename.
     * @tier 2
     * @brief Read a bundled ws infra document by bare stem or filename.
     */
    function read(args: {
      /**
       * Infra document stem or filename, for example impl-playbook.
       */
      name: string;
    }): string;
  }
}

declare namespace ws {
  namespace convention {
    /**
     * Read a bundled ws convention document by bare stem or filename.
     * @tier 2
     * @brief Read a bundled ws convention document by bare stem or filename.
     */
    function read(args: {
      /**
       * Convention document stem or filename, for example ticket-conventions.
       */
      name: string;
    }): string;
  }
}

