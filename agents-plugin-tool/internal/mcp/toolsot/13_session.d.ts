// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace session {
    /**
     * Summon the user through the dashboard daemon. Top-level leads only. Alerts are delivered to connected clients or queued for reconnect. Use alarm urgency for immediate attention; optional topic focuses the relevant discussion. A matching alarm_id disarms that alarm only after successful dispatch.
     * @tier 2
     * @brief Summon the user.
     */
    function call_user(args: {
      /** Your ws session key. */
      session_key: string;
      /** Required message, at most 1000 runes after trimming. */
      message: string;
      /** Optional title, at most 200 runes. */
      title?: string;
      /** Attention level; defaults to normal. */
      urgency?: "normal" | "alarm";
      /** Optional discussion topic, at most 256 bytes. */
      topic?: string;
      /** Optional alarm to disarm after successful dispatch. */
      alarm_id?: string;
      /** One inspectable bash command; open hosted leads only. The user holds Play for 1s to run it once. Its completion wakes you once with the result. */
      command?: { label: string; line: string; cwd?: string; description?: string };
      /** Compact text by default; json for structured output. */
      format?: "text" | "json";
    }): { alert_id: string; status: string; delivered_to: number; urgency: string; alarm_disarmed?: boolean };
  }
}

declare namespace ws {
  namespace session {
    /**
     * Request an owner-approved hosted peer without blocking; only owner-enabled top-level leads may hire. reason is owner-facing; recovery_context (max 16 KiB) aids compaction recovery. Optional harness, model, effort and label prefill owner controls. The peer uses your worktree. Outcomes (approved, rejected, expired after 30 minutes, withdrawn) arrive by mail with recovery_context. A hired peer cannot hire and grants no stop/close authority.
     * @returnShape { request_id: string; status: string; notice: string }
     * @tier 2
     * @brief Request an owner-approved hosted peer without blocking. Only enabled top-level leads may hire.
     */
    function request_hire(args: {
      /**
       * Caller's lead session key.
       */
      session_key: string;
      /**
       * Owner-facing explanation (required).
       */
      reason: string;
      /**
       * Context to recover this request after compaction; required, at most 16 KiB.
       */
      recovery_context: string;
      /**
       * Suggested effort; omitted uses the new-session default.
       */
      effort?: string;
      /**
       * json for structured output; compact text otherwise.
       */
      format?: string;
      /**
       * Suggested hosted lead harness; omitted uses the new-session default.
       */
      harness?: string;
      /**
       * Suggested session label.
       */
      label?: string;
      /**
       * Suggested model; omitted uses the new-session default.
       */
      model?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace session {
    /**
     * Read the sessions nested under this lead in the dashboard rail hierarchy. Owner drag-to-nest/detach changes this scope; the hierarchy grants no control or authority. Each row has exactly mailbox, harness, observed model (null when unknown/stale), label, idle/busy state, running direct-subagent count, and last tool activity (null when unknown). Any lead-scope session may read it.
     * @returnsGo wsdashboard.SessionRosterRow[]
     * @tier 2
     * @brief List the hosted sessions nested under this lead.
     */
    function roster(args: {
      /**
       * Caller's lead session key.
       */
      session_key: string;
      /**
       * json for structured rows; compact text otherwise.
       */
      format?: string;
    }): Record<string, unknown>[];
  }
}

declare namespace ws {
  namespace session {
    /**
     * Register a persistent bash card; hosted leads only. Stable ids upsert. The user approves runs in the worktree or cwd; results reach the next turn. Direct-click shells set $WS_MCP_BIN to the active ws-mcp binary. For serialized or remote runs use "$WS_MCP_BIN" lock [--lane <lane>] [--profile <name>] -- <cmd>; -- is required, and run is an optional subcommand. Inspect cards with session.list_user_commands.
     * @tier 2
     * @brief Register a reusable command card for a hosted lead's dashboard. Stable ids upsert; the user approves each execution.
     */
    function register_user_command(args: {
      /**
       * Caller's lead session key.
       */
      session_key: string;
      /**
       * Stable command id (required).
       */
      id: string;
      /**
       * Button label in the user's language (required).
       */
      label: string;
      /**
       * The bash line to run (required); a multiline script runs as one.
       */
      command: string;
      /**
       * Optional working directory relative to (or inside) the session worktree root.
       */
      cwd?: string;
      /**
       * Optional explanation in the user's language.
       */
      description?: string;
      /**
       * json for structured output; compact text otherwise.
       */
      format?: string;
      /**
       * Optional default prompt instruction shown when asking the agent to run the command.
       */
      prompt?: string;
    }): { id: string; revision: number; status: string };
  }
}

declare namespace ws {
  namespace session {
    /**
     * Withdraw a user command registered with session.register_user_command, by id. Hosted lead sessions only. The user's button disappears; a click already running is unaffected.
     * @tier 2
     * @brief Withdraw a user command registered with session.register_user_command, by id.
     */
    function unregister_user_command(args: {
      /**
       * Caller's lead session key.
       */
      session_key: string;
      /**
       * Command id to withdraw (required).
       */
      id: string;
      /**
       * json for structured output; compact text otherwise.
       */
      format?: string;
    }): { id: string; status: string };
  }
}


declare namespace ws {
  namespace session {
    /**
     * List this hosted lead's registered command cards, including agent and user sources, in the current worktree. Hosted leads only. Oversized JSON lists return an object with commands, truncated, total_count and returned_count; cards retain their order and the first command line may be a clipped preview.
     * @returnShape ({ id: string; label: string; description?: string; line: string; prompt?: string; cwd?: string; source: string; revision: number; })[] | { commands: ({ id: string; label: string; description?: string; line: string; prompt?: string; cwd?: string; source: string; revision: number; })[]; truncated: boolean; total_count: number; returned_count: number }
     * @tier 2
     * @brief List the hosted lead's command cards.
     */
    function list_user_commands(args: {
      /** Caller's lead session key. */
      session_key: string;
      /** json for structured output; compact text otherwise. */
      format?: "json" | "text";
    }): Record<string, unknown>[] | Record<string, unknown>;
  }
}
