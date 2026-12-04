// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  /**
   * Schedule prompts for yourself as cron envelopes. Hosted lead sessions only. No args lists; add {name, expr|at, prompt, tz?}; delete takes id or name. Unique names. at: future RFC 3339 time with offset for a one-shot (fires once even after downtime, then deletes); exclusive with expr and tz. expr: 5-field cron (DOM/DOW OR'd) or @yearly/@annually/@monthly/@weekly/@daily/@midnight/@hourly (@reboot refused). tz: UTC/Z/+HH:MM/-HH:MM (default UTC). Fires arrive as next turn; pending drops further fires; missed recurring fires are not caught up. 32 schedules/session, 16 KiB/prompt, persistent.
   * @tier 2
   * @brief Schedule prompts for yourself as cron envelopes.
   */
  function cron(args: {
    /**
     * Register a schedule.
     */
    add?: {
      /**
       * Unique name, max 64 chars.
       */
      name: string;
      /**
       * Prompt text delivered on fire.
       */
      prompt: string;
      /**
       * One-shot RFC 3339 time with offset. Exclusive with expr and tz.
       */
      at?: string;
      /**
       * 5-field cron or macro. Exclusive with at.
       */
      expr?: string;
      /**
       * UTC, Z or +HH:MM/-HH:MM (expr only).
       */
      tz?: string;
    };
    /**
     * Schedule id or name.
     */
    delete?: string;
    /**
     * "json" for structured output.
     */
    format?: string;
    /**
     * Ignored.
     */
    session_key?: string;
  }): { id: string; next_at: string } | { ok: boolean } | Record<string, unknown>[];
}

declare namespace ws {
  namespace dashboard {
    /**
     * Adapter-only: agents must not call. Applies ordered events to the session's dashboard state; each has a kind and optional at (epoch ms). Kinds: reset (clears live state; send at adapter start); turn_start {origin?: terminal|whiteboard|mail}; turn_end {reason?}; agent {agentId?, parentId?, label?, sessionKey?, status?: running|done|failed, caption?, batches?, model?, effort?, contextTokens?, outputTps?} updates the lead or one subagent; permission {agentId?, tool, args} or {agentId?, clear: true}; reply {text, final?} replaces the reply so far, final moves it to the conversation; user {text, origin?}; status {context?, limits?, cost?}; compact {phase: start|end|failed, trigger?}; commands {commands: [{name, description?, source?, layer?}]}; command {command, text?}. Send replies at most 10 times a second. With the dashboard off nothing is recorded. Send status, compact, commands or command only while the latest result's accepts line names it.
     * @tier 2
     * @brief Adapter-only: agents must not call.
     */
    function intake(args: {
      /**
       * The adapter's session key: the ws session key of the session it feeds.
       */
      session_key: string;
      /**
       * The adapter's name, for example "pi" or "claude".
       */
      adapter: string;
      /**
       * Ordered events; each is an object with a kind field.
       */
      events: Array<object>;
    }): string;
  }
}

declare namespace ws {
  namespace dashboard {
    /**
     * Adapter-only: agents must not claim messages. Atomically claim held messages, steering first then oldest; claimed messages cannot be cancelled or steered. Inject each ws:user envelope, each scheduled-prompt (cron) envelope, and each background-exec completion (ws:exec) envelope, as a user message. Run command entries (/name args) natively, not as messages; a batch splits at each. steer_only claims steering at a running turn's tool boundary; interrupt_only claims text-free interrupts: stop a turn started before sent_at, discard older interrupts. Full drain drops interrupts. Works with dashboard off. Text by default; format=json for structured messages.
     * @tier 2
     * @brief Adapter-only: agents must not claim messages.
     */
    function inbox_drain(args: {
      /**
       * The adapter's session key: the ws session key of the session it feeds.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * When true, claim only the interrupt entries (the user's requests to stop the running turn); every message stays held. Cannot be combined with steer_only.
       */
      interrupt_only?: boolean;
      /**
       * When true, claim only the messages promoted to steering; every other message stays held.
       */
      steer_only?: boolean;
    }): string;
  }
}

