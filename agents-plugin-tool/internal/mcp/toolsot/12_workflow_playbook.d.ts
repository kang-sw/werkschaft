// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  /**
   * Render and restore the ws workflow primitives manual and session state for a lead session_key. An unresolvable key returns a fail-loud notice and never mints a new key. Lead-only.
   * @tier 1
   * @brief Restore workflow primitives and lead session state. Invalid keys fail; ws/workflow_state reads state alone.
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
   * Return only the Session State section (agenda/todos) for a lead session_key, with no manual reference text. A cheap alternative to workflow_manual for a caller that only needs 'what's my key and current state', costly right after compaction or during lead-revive. An unresolvable key returns the same fail-loud notice as workflow_manual and never mints a new key. Lead-only; workflow_manual itself is unchanged.
   * @tier 1
   * @brief Restore only the lead session's agenda and checklist. An unresolved key fails loudly.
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
     * Return a playbook's rendered procedure text inline (harness-aware, includes resolved, declared variables substituted). Available in both full and agentless product modes.
     * @tier 1
     * @brief Read a rendered procedure inline; a supplied key selects layered prompt overrides.
     */
    function read(args: {
      /**
       * Playbook name (bare stem resolvable by the rsrc loader).
       */
      name: string;
      /**
       * Optional caller's ws session key. When provided, prompt override-points resolve against the session's layered config; omit to render seed defaults.
       */
      session_key?: string;
    }): string;
  }
}

declare namespace ws {
  namespace playbook {
    /**
     * Render a playbook to a worktree-scoped tmp file and return its path, its recommended tier when the playbook or name's size names one, and the config-resolved model and effort for it. A lead caller's render splices a minted child session key into the body. A top-level lead render of delegate-implementer with a non-blank context.plan_stem reserves an empty plan file under ai-docs/.plans/ and returns its path as a final plan-path: line.
     * @tier 1
     * @brief Render to a worktree file with model/effort and tier guidance; lead renders mint a child key.
     */
    function render(args: {
      /**
       * <stem>[:<group>][:<size>]; group explore|triage|implement|orchestrate|review|critique|design|ops, size small|medium|large|xlarge.
       */
      name: string;
      /**
       * Delegate worktree path: the tmp file and child key bind to its Git worktree root.
       */
      root_override?: string;
      /** Optional template inputs. Optional plan_stem reserves a plan only for a top-level lead rendering delegate-implementer with a non-blank value. */
      context?: Record<string, string>;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): string;
  }
}

