// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace agent {
    /**
     * Spawn a child. Read-only children cannot commit or edit tickets. End your turn for completion mail. Mail steers supported turns and wakes idle children.
     * @returnsGo wsagent.AgentSpawnResult
     * @catalogReturn auto
     * @tier 1
     * @brief Done by mail; follow up via mailbox.send.
     */
    function spawn(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * First message.
       */
      prompt: string;
      /**
       * agent.tiers: role:size/bundles/<harness>.<size>/@lead.<size>. Bare may fail.
       */
      tier: string;
      /**
       * Lead or forwarding worker only; capped at yours.
       */
      authority: "read-only" | "workdir-write" | "full";
      /**
       * Absolute or relative to the session's root (default); root/key unchanged. Excludes worktree.
       */
      cwd?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Display label (workflow.lang).
       */
      label?: string;
      /**
       * Append to system prompt. Excludes system_prompt_path.
       */
      system_prompt?: string;
      /**
       * Append file (absolute or relative to the session's root). Excludes system_prompt.
       */
      system_prompt_path?: string;
      /**
       * Worktree as cwd/root with child key; relative to the session's root. Excludes cwd.
       */
      worktree?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace agent {
    /**
     * Requires a lead or forwarding worker. Spawn from an in-memory playbook with one session key. Use playbook.render for sublead playbooks.
     * @returnsGo wsagent.AgentSpawnResult
     * @catalogReturn auto
     * @tier 1
     * @brief Subleads: playbook.render.
     */
    function spawn_playbook(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * <stem>[:<group>][:<size>]; group explore|triage|implement|orchestrate|review|critique|design|ops, size small|medium|large|xlarge. Tier-less playbooks need a size.
       */
      playbook: string;
      /**
       * First message.
       */
      prompt: string;
      /**
       * Default read-only; capped at your level.
       */
      authority?: "read-only" | "workdir-write" | "full";
      /**
       * Working directory, absolute or relative to the session's root (default). Native cwd only; root/key unchanged. Split cwd: relative fs.* and omitted/relative local exec.* (incl. hold) refused; retry absolute. Excludes worktree.
       */
      cwd?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Display label (workflow.lang).
       */
      label?: string;
      /**
       * Acquired worktree as cwd+root, absolute or relative to the session's root; root/key rebind to it. Excludes cwd.
       */
      worktree?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace agent {
    /**
     * Requires a lead or forwarding worker. Interrupt only a direct child. Unconsumed messages return to you. The child stays and its next message starts a new turn. Direct MCP defaults to text.
     * @returnsGo wsagent.AgentInterruptResult
     * @catalogReturn auto
     * @tier 1
     * @brief Interrupt a direct child's running turn.
     */
    function interrupt(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * The child's address, as agent.spawn returned it (id:<id>).
       */
      address: string;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace agent {
    /**
     * Requires a lead or forwarding worker. List direct children. The summary includes active children, up to 10 recent inactive names and counts for the rest. Follow up with mailbox.send to the child address.
     * @returnShape AgentChild[] | { active: AgentChild[]; recent_inactive: { address: string; label?: string }[]; omitted_by_state?: Record<string, number>; unknown_activity?: number; hint?: string };
     *
     * type AgentChild = {
     *   address: string;
     *   label?: string;
     *   tier: string;
     *   authority?: string;
     *   state: string;
     *   model?: string;
     *   effort?: string;
     *   cwd?: string;
     *   held?: number;
     *   error?: string;
     *   created_at: string;
     *   activity?: { last_active_at?: string; awaiting_report?: boolean; settled_interrupt_error?: boolean; };
     *   grants?: {
     *     id: string;
     *     by: string;
     *     at: string;
     *     paths?: { path: string; access: string; }[];
     *     commands?: string[];
     *     authority?: string;
     *     applied?: boolean;
     *     note?: string;
     *     native?: string;
     *   }[];
     *   subtree_grants?: { address: string; label?: string; grant_id: string; by: string; summary?: string; }[];
     *   subtree_grants_more?: number;
     *   active_exec_jobs?: number;
     * };
     * @catalogReturn { address: string; state: string; label?: string }[] | { active: { address: string; state: string; label?: string }[]; recent_inactive: { address: string; label?: string }[] }
     * @tier 1
     * @brief List active children and up to 10 recent inactive ones.
     */
    function list(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * In ws/do, omitted or blank format injects JSON and sets full=false unless supplied. Explicit "json" defaults to the full array, including on direct MCP. Direct MCP defaults to text.
       */
      format?: string;
      /**
       * Use full=true for all children or full=false for a compact summary even with explicit JSON.
       */
      full?: boolean;
    }): Record<string, unknown>[] | Record<string, unknown>;
  }
}

declare namespace ws {
  namespace agent {
    /**
     * Requires a lead or forwarding worker. Find agent.spawn role tiers, bundles, aliases and explicit <harness>.<size> or @lead.<size>. agent.reject_bare_spawn_tier can bar bare sizes. Unavailable routes explain why. Direct MCP defaults to text.
     * @returnsGo wsagent.AgentTiers
     * @tier 2
     * @brief Find role, bundle, bare, <harness>.<size> and @lead.<size> tiers.
     */
    function tiers(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace agent {
    /**
     * [Deprecated] Requires a lead or forwarding worker. Use agent.spawn or agent.spawn_playbook instead. Launch children with ordered results. Collect holds group mail for joint delivery. Set timeout_sec for interactive children.
     * @returnsGo wsagent.AgentBatchResult
     * @tier 2
     * @brief [Deprecated] Batch; collect mail. Use agent.spawn or agent.spawn_playbook.
     */
    function spawn_batch(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Child requests in result order.
       * @minItems 1
       * @itemDescription Use agent.spawn_playbook arguments when playbook is present, else agent.spawn arguments. Omit session_key and format.
       */
      agents: Array<object>;
      /**
       * Enable collection. Defaults to false.
       */
      collect?: boolean;
      /**
       * Wait for one mail or exit notice per member; "turn_done" (default) is a deprecated alias for "any_mail".
       */
      mode?: "turn_done" | "any_mail";
      /**
       * Optional release timeout starting after admission.
       * @minimum 1
       */
      timeout_sec?: int;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace agent {
    /**
     * [Deprecated] Requires a lead or forwarding worker. Release your active collection and deliver held messages together. Use agent.spawn or agent.spawn_playbook instead for direct reports by mail.
     * @returnShape { id: string }
     * @tier 2
     * @brief [Deprecated] Release held mail. Prefer agent.spawn or agent.spawn_playbook.
     */
    function collection_release(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Collection id returned by agent.spawn_batch.
       */
      id: string;
    }): Record<string, unknown>;
  }
}


declare namespace ws {
  namespace agent {
    /**
     * Requires lead/forwarder with workdir-write or full. Adds paths, commands or authority for a descendant within your reach. Paths/commands apply to ws tools now; authority/native access at next idle restart. External write: explicit workdir-write top-level interactive hosted lead can request Owner approval for an existing directory (ws tool write/delegate until revoked or lead close). Direct MCP defaults to text.
     * @returnsGo wsagent.AgentGrantResult
     * @tier 2
     * @brief Grant a reachable descendant paths, read-only commands or authority.
     */
    function grant(args: {
      /** Your ws session key. */
      session_key: string;
      /** Descendant address (agent.spawn/list, incl. subtree). */
      address: string;
      /** Absolute existing paths; read admits external exec cwd, write for fs.write/edit.
       * @maxItems 16
       */
      extra_paths?: Array<{ path: string; access: "read" | "write" }>;
      /** Bare program names for read-only ws exec.
       * @maxItems 16
       */
      extra_commands?: Array<string>;
      /** Raise to workdir-write/full, capped by you and parent. Empty leaves unset. */
      authority?: string;
      /** Audited reason shown to descendant. */
      note?: string;
      /** "json" for structured output. */
      format?: string;
    }): Record<string, unknown>;
    /**
     * Requires a lead or forwarding worker with workdir-write or full. Revoke only grants issued by you or your descendants. Revocation applies to ws tools immediately. Native narrowing restarts at the next turn boundary. Direct MCP defaults to text.
     * @tier 2
     * @brief Revoke one or all grants from a descendant.
     * @returnsGo wsagent.AgentRevokeResult
     */
    function revoke(args: {
      /** Your ws session key. */
      session_key: string;
      /** Descendant address from agent.spawn or agent.list. */
      address: string;
      /** Grant id from agent.grant or agent.list. Exactly one of grant_id or all. */
      grant_id?: string;
      /** Revoke every active grant or fail if any is outside your scope. JSON revoked lists all removed IDs. Excludes grant_id. */
      all?: boolean;
      /** "json" for structured output. */
      format?: string;
    }): Record<string, unknown>;
    /**
     * Answer one approval request from an agent working under you, such as a ws/curl request that needs a stored credential. Requires an open, writable top-level hosted lead session and its own session_key; subagents cannot answer. The request reaches you as a system notice with facts the daemon derived: check them against the work you delegated. approve true allows that exact request once; false is final. Unanswered requests go to the user. An approval_id that is unknown, expired, already answered or meant for another session is refused.
     * @returnShape { approval_id: string; status: "approved" | "denied" }
     * @tier 2
     * @brief Answer an approval request from an agent under you.
     * @additionalProperties false
     */
    function decide_approval(args: {
      /** Your ws session key. */
      session_key: string;
      /** From the approval request notice. */
      approval_id: string;
      /** true allows this exact request once; false denies it. */
      approve: boolean;
    }): Record<string, unknown>;
  }
}
