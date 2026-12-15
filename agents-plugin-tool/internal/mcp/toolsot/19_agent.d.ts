// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace agent {
    /**
     * Spawn a child. Read-only blocks commits and ticket changes. Turn reports arrive by mail; end your turn to receive them. Mail steers running turns where supported; wakes idle children.
     * @returnsGo wsagent.AgentSpawnResult
     * @tier 1
     * @brief Spawn within your authority; turn-end reports; mailbox.send to follow up.
     */
    function spawn(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Child's first message.
       */
      prompt: string;
      /**
       * Tier from agent.tiers: role:size, bundle, <harness>.<size> or @lead.<size>. Bare sizes may be refused.
       */
      tier: string;
      /**
       * Capped at your level.
       */
      authority: "read-only" | "workdir-write" | "full";
      /**
       * Absolute, or relative to the session's root. Default: the session's root. Excludes worktree.
       */
      cwd?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * User-facing label; workflow.lang or prompt line.
       */
      label?: string;
      /**
       * Append to system prompt; excludes system_prompt_path.
       */
      system_prompt?: string;
      /**
       * File to append; absolute or relative to session root. Excludes system_prompt.
       */
      system_prompt_path?: string;
      /**
       * Acquired worktree as cwd+root; child key; root-relative; excludes cwd.
       */
      worktree?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace agent {
    /**
     * Spawn a child with an in-memory playbook and one session key. Use playbook.render for sublead playbooks.
     * @returnsGo wsagent.AgentSpawnResult
     * @tier 1
     * @brief Spawn in-memory; sublead playbooks: playbook.render.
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
       * Child's first message.
       */
      prompt: string;
      /**
       * Default read-only; capped at your level.
       */
      authority?: "read-only" | "workdir-write" | "full";
      /**
       * Working directory, absolute or relative to the session's root. Excludes worktree.
       */
      cwd?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * User-facing label; workflow.lang or prompt line.
       */
      label?: string;
      /**
       * Acquired worktree as cwd+root, absolute or relative to the session's root. Excludes cwd.
       */
      worktree?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace agent {
    /**
     * Interrupt a direct child's running turn. The child stays; unconsumed messages return to you, and its next message starts a new turn. Refuses an address you did not spawn directly. Text by default; format=json for structured output.
     * @returnsGo wsagent.AgentInterruptResult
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
     * List active direct children, up to 10 recent inactive names, and counts for the rest. Send follow-ups with mailbox.send to the child's address.
     * @returnShape ({ address: string; label?: string; tier: string; authority?: string; state: string; model?: string; effort?: string; cwd?: string; held?: number; error?: string; created_at: string; activity?: { last_active_at?: string; awaiting_report?: boolean; settled_interrupt_error?: boolean; }; grants?: ({ id: string; by: string; at: string; paths?: ({ path: string; access: string; })[]; commands?: (string)[]; authority?: string; applied?: boolean; note?: string; native?: string; })[]; subtree_grants?: ({ address: string; label?: string; grant_id: string; by: string; summary?: string; })[]; subtree_grants_more?: number; active_exec_jobs?: number; })[] | { active: ({ address: string; label?: string; tier: string; authority?: string; state: string; model?: string; effort?: string; cwd?: string; held?: number; error?: string; created_at: string; activity?: { last_active_at?: string; awaiting_report?: boolean; settled_interrupt_error?: boolean; }; grants?: ({ id: string; by: string; at: string; paths?: ({ path: string; access: string; })[]; commands?: (string)[]; authority?: string; applied?: boolean; note?: string; native?: string; })[]; subtree_grants?: ({ address: string; label?: string; grant_id: string; by: string; summary?: string; })[]; subtree_grants_more?: number; active_exec_jobs?: number; })[]; recent_inactive: { address: string; label?: string }[]; omitted_by_state?: Record<string, number>; unknown_activity?: number; hint?: string }
     * @tier 1
     * @brief List active direct children, up to 10 recent inactive names, and counts for the rest.
     */
    function list(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for the full array. Set full=false for a compact JSON summary.
       */
      format?: string;
      /**
       * Include all child details when true.
       */
      full?: boolean;
    }): Record<string, unknown>[] | Record<string, unknown>;
  }
}

declare namespace ws {
  namespace agent {
    /**
     * Discover role tiers, bundles, aliases, bare tiers, and explicit <harness>.<size> / @lead.<size> for agent.spawn. Bare sizes may be rejected by agent.reject_bare_spawn_tier. Unavailable routes say why. Text by default; format=json for structured output.
     * @returnsGo wsagent.AgentTiers
     * @tier 2
     * @brief Discover role tiers, bundles, bare tiers, and explicit <harness>.<size> / @lead.<size>.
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
     * [Deprecated] Use agent.spawn or agent.spawn_playbook instead. Launch children in one call with ordered per-item results. Collect to hold and deliver the group's mail together (use timeout_sec for interactive children); mode "turn_done" is a deprecated alias for "any_mail".
     * @returnsGo wsagent.AgentBatchResult
     * @tier 2
     * @brief [Deprecated] Use agent.spawn / agent.spawn_playbook instead. Launch an ordered batch; collect waits on mail.
     */
    function spawn_batch(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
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
     * [Deprecated] Use agent.spawn or agent.spawn_playbook instead; child reports arrive directly by mail. Release your active collection and deliver held messages together.
     * @returnShape { id: string }
     * @tier 2
     * @brief [Deprecated] Use agent.spawn / agent.spawn_playbook instead. Release a collection's held reports using the id returned by agent.spawn_batch.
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
     * Give an owned descendant an exception within your reach. Paths and commands apply to ws tools immediately; authority and native widening apply at its next idle restart. Text by default; format=json for structured output.
     * @returnsGo wsagent.AgentGrantResult
     * @tier 2
     * @brief Grant a descendant extra paths, read-only commands or authority within your reach.
     */
    function grant(args: {
      session_key: string;
      /** Descendant address from agent.spawn or agent.list, including subtree rows. */
      address: string;
      /** Absolute existing paths with read or write access.
       * @maxItems 16
       */
      extra_paths?: Array<{ path: string; access: "read" | "write" }>;
      /** Bare program names for a read-only descendant's ws exec.
       * @maxItems 16
       */
      extra_commands?: Array<string>;
      /** workdir-write or full; capped at your level and its parent's. */
      authority?: string;
      /** Reason shown to the descendant and kept in audit history. */
      note?: string;
      format?: string;
    }): Record<string, unknown>;
    /**
     * Revoke a grant you or a session below you made on a descendant. Ws tools narrow immediately; native narrowing restarts at its next turn boundary. Text by default; format=json for structured output.
     * @tier 2
     * @brief Revoke one grant by id, or all grants, from a descendant.
     * @returnsGo wsagent.AgentRevokeResult
     */
    function revoke(args: {
      session_key: string;
      address: string;
      /** Grant id from agent.grant or agent.list. Exactly one of grant_id or all. */
      grant_id?: string;
      all?: boolean;
      format?: string;
    }): Record<string, unknown>;
  }
}
