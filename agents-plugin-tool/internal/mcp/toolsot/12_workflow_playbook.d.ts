// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  /**
   * Restore the workflow primitives manual and session state for a lead session_key. Lead-only. An unresolvable key returns a notice and never mints a replacement.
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
   * Restore the agenda and todos for a lead session_key without manual text. Lead-only. Use workflow_manual for the Session Key section. An unresolvable key returns a notice and never mints a replacement. After compaction, use lead-revive if state is missing.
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
     * Read a harness-specific playbook procedure inline with includes resolved and declared variables substituted. Available in full and agentless modes.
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
     * Write a new prompt file to the worktree cache and return its path, recommended tier when specified and config-resolved model and effort. Lead renders embed a new child session key. For a top-level lead rendering delegate-implementer, nonblank context.plan_stem reserves an empty file under ai-docs/.plans/ and adds a final plan-path: line.
     * @tier 1
     * @brief Write prompt to cache. Get path, tier, model, effort. Leads mint a child key.
     */
    function render(args: {
      /**
       * <stem>[:<group>][:<size>]. Groups are explore|triage|implement|orchestrate|review|critique|design|ops. Use small|medium|large|xlarge for size, required with a group if the playbook declares no tier.
       */
      name: string;
      /**
       * Select the delegate worktree for the prompt cache and child key. Defaults to the session root.
       */
      root_override?: string;
      /** Template inputs, including plan_stem for eligible plan reservations. */
      context?: Record<string, string>;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): string;
  }
}

