// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  /**
   * Restore the workflow primitives manual and session state for a lead. An unresolvable key returns a notice and never mints a replacement.
   * @tier 1
   * @brief Lead manual and state. Invalid keys fail. ws/workflow_state skips prose.
   */
  function workflow_manual(args: {
    /**
     * Required. Your lead session key.
     */
    session_key: string;
    /**
     * Optional absolute Git worktree root. When provided alongside the fresh-bootstrap sentinel, the handler mints a lead session key and returns it inline, eliminating the separate ferrule call.
     */
    root?: string;
  }): string;
}

declare namespace ws {
  /**
   * Read just the lead session key, agenda and todos to save context after compaction or during lead revival. An unresolvable key returns the same notice as workflow_manual and never mints a replacement.
   * @tier 1
   * @brief Restore only the lead agenda and checklist. Invalid keys fail loudly.
   */
  function workflow_state(args: {
    /**
     * Required. Your lead session key.
     */
    session_key: string;
  }): string;
}

declare namespace ws {
  namespace playbook {
    /**
     * Read a harness-specific playbook inline with includes resolved and declared variables substituted. Available in full and agentless modes.
     * @tier 1
     * @brief Read a rendered playbook inline. A key selects layered prompt overrides.
     */
    function read(args: {
      /**
       * Playbook name (bare stem resolvable by the rsrc loader).
       */
      name: string;
      /**
       * Optional caller session key to apply layered prompt overrides. Omit for seed defaults.
       */
      session_key?: string;
    }): string;
  }
}

declare namespace ws {
  namespace playbook {
    /**
     * Write a temporary playbook in the target worktree. Return its path, recommended tier when specified by the playbook or size, and resolved model and effort. Lead renders embed a new child session key. A plan reservation adds a final plan-path: line.
     * @tier 1
     * @brief Render a worktree file with tier, model and effort. Leads mint a child key.
     */
    function render(args: {
      /**
       * <stem>[:<group>][:<size>]. Groups are explore|triage|implement|orchestrate|review|critique|design|ops. Use small|medium|large|xlarge for size, required with a group if the playbook declares no tier.
       */
      name: string;
      /**
       * Bind the file and child key to this delegate worktree root. Defaults to the session root.
       */
      root_override?: string;
      /** Template inputs. A nonblank plan_stem reserves an empty file under ai-docs/.plans/ only for a top-level lead rendering delegate-implementer. */
      context?: Record<string, string>;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): string;
  }
}

