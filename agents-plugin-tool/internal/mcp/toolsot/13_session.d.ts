// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace session {
    /**
     * Top-level leads only. The dashboard daemon delivers the alert to connected clients or queues it for reconnect. Use alarm urgency for immediate attention. Set a topic to focus the discussion. A matching alarm_id disarms the alarm only after successful dispatch. Attach one-shot or situational commands as command; standing, reusable ones belong to session.register_user_command.
     * @tier 2
     * @brief Summon the user. Top-level leads only.
     */
    function call_user(args: {
      /** Your ws session key. */
      session_key: string;
      /** Up to 1000 runes after trimming. */
      message: string;
      /** Up to 200 runes. */
      title?: string;
      /** Default normal. */
      urgency?: "normal" | "alarm";
      /** Focus a discussion topic (up to 256 bytes). */
      topic?: string;
      /** Alarm to disarm. */
      alarm_id?: string;
      /** One inspectable one-shot bash command; open hosted leads only. The user holds Play for 1s to run it once. Its completion wakes you once with the result. */
      command?: { label: string; line: string; cwd?: string; description?: string };
      /** Compact text by default, JSON in Code Mode. Use lowercase text or json. */
      format?: "text" | "json";
    }): { alert_id: string; status: string; delivered_to: number; urgency: string; alarm_disarmed?: boolean };
  }
}

declare namespace ws {
  namespace session {
    /**
     * Owner-enabled top-level leads only. Request an owner-approved hosted peer without blocking. Give an owner-facing reason for approval and recovery_context for compaction (max 16 KiB). Harness, model, effort and label prefill owner controls. The peer shares your worktree, cannot hire and grants no stop/close authority. Mail brings the outcome (approved, rejected, expired after 30 minutes or withdrawn) with recovery_context.
     * @returnShape { request_id: string; status: string; notice: string }
     * @tier 2
     * @brief Request a hosted peer. Enabled top-level leads only.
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
       * Required UTF-8 context for recovering this request.
       */
      recovery_context: string;
      /**
       * Suggested effort. Defaults to the new-session setting.
       */
      effort?: string;
      /**
       * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
       */
      format?: string;
      /**
       * Must support hosted leads on this daemon. Defaults to the new-session harness.
       */
      harness?: string;
      /**
       * Suggested session label.
       */
      label?: string;
      /**
       * Suggested model. Defaults to the new-session setting.
       */
      model?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace session {
    /**
     * Open top-level hosted leads only. Open a file preview or a directory explorer card in this session's own dashboard page so the user can see it. Paths are relative to the session root or absolute. A leading ~, a symlink as the final component and credential locations are refused. Status pending_user_confirmation means a target outside the session root waits for the local user to approve it: nothing is open yet, the result carries no path or dir, and the request can expire or be displaced by newer ones. Status delivered means the request reached a connected page, not that the user saw it. Status queued is best effort: it opens when the session page next connects, unless it expires or newer requests displace it.
     * @returnsGo mcp.openCardResult
     * @tier 2
     * @brief Show the user a file or folder card.
     */
    function open_card(args: {
      /** preview shows one file (path). explorer shows one directory (dir). */
      kind: "preview" | "explorer";
      /** File to preview. Required for preview. */
      path?: string;
      /** Directory to explore. Omit for the session root. */
      dir?: string;
      /**
       * 1-based line to scroll to. Preview only.
       * @minimum 1
       */
      line?: int;
      /**
       * Bring the card to the front.
       * @default true
       */
      focus?: boolean;
      /** Your ws session key. It never selects another session. */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace session {
    /**
     * Any lead-scope session can inspect nested sessions in the dashboard rail hierarchy. Identify a peer by harness and label. Owner drag-to-nest or detach changes scope without granting control or authority. State is idle or busy. The direct-subagent count includes only running subagents. Contact peers by mailbox. JSON last_activity is the lead's last tool call in epoch milliseconds, or null if unknown. Unknown or stale observed models are null.
     * @returnsGo wsdashboard.SessionRosterRow[]
     * @tier 2
     * @brief List nested hosted sessions.
     */
    function roster(args: {
      /**
       * Caller's lead session key.
       */
      session_key: string;
      /**
       * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
       */
      format?: string;
    }): Record<string, unknown>[];
  }
}

declare namespace ws {
  namespace session {
    /**
     * Hosted leads only. Register a persistent bash card by stable id, only for standing, reusable workflow commands; one-shot or situational ones go via session.call_user command. The user approves each run. Results reach the next turn. Direct-click shells set $WS_MCP_BIN to the active ws-mcp binary. For serialized or remote runs use "$WS_MCP_BIN" lock [run] [--lane <lane>] [--profile <name>] -- <cmd>. The -- separator is required.
     * @tier 2
     * @brief Upsert a persistent command card; one-shots use call_user.
     */
    function register_user_command(args: {
      /**
       * Caller's lead session key.
       */
      session_key: string;
      /**
       * Long-lived command id. Reuse to update.
       */
      id: string;
      /**
       * Button label in the user's language.
       */
      label: string;
      /**
       * Bash line or multiline script to run as one.
       */
      command: string;
      /**
       * Working directory relative to or inside the session worktree root.
       */
      cwd?: string;
      /**
       * Optional explanation in the user's language.
       */
      description?: string;
      /**
       * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
       */
      format?: string;
      /**
       * Default instruction shown when asking the agent to run the command.
       */
      prompt?: string;
    }): { id: string; revision: number; status: string };
  }
}

declare namespace ws {
  namespace session {
    /**
     * Hosted leads only. Withdraw a registered command by id from session.register_user_command. The button disappears without interrupting a click already running.
     * @tier 2
     * @brief Withdraw a hosted lead's command card.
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
       * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
       */
      format?: string;
    }): { id: string; status: string };
  }
}


declare namespace ws {
  namespace session {
    /**
     * Hosted leads only. List registered command cards from agent and user sources in the current worktree. Oversized JSON lists return a truncated object. Compare returned_count with total_count to detect missing commands. Cards retain their order. The first command line may be a clipped preview.
     * @returnShape ({ id: string; label: string; description?: string; line: string; prompt?: string; cwd?: string; source: string; revision: number; })[] | { commands: ({ id: string; label: string; description?: string; line: string; prompt?: string; cwd?: string; source: string; revision: number; })[]; truncated: boolean; total_count: number; returned_count: number }
     * @tier 2
     * @brief List hosted lead command cards.
     */
    function list_user_commands(args: {
      /** Caller's lead session key. */
      session_key: string;
      /** Compact text by default, JSON in Code Mode. Use lowercase text or json. */
      format?: "json" | "text";
    }): Record<string, unknown>[] | Record<string, unknown>;
  }
}
