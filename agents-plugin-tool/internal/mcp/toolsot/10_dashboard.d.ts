// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  /**
   * Hosted lead sessions only. Omit all args to list. add and delete are mutually exclusive. Persist up to 32 schedules per session with unique names. Cron envelopes arrive as the next turn. Further fires drop while pending. Missed recurring fires are not caught up. A one-shot fires once even after downtime, then deletes. Use future RFC 3339 with offset for at. Use expr for 5-field cron (DOM/DOW OR) or @yearly/@annually/@monthly/@weekly/@daily/@midnight/@hourly. No @reboot. tz accepts UTC (default), Z or +HH:MM/-HH:MM. Limit 16 KiB per prompt.
   * @tier 2
   * @brief Schedule prompts for yourself.
   */
  function cron(args: {
    /**
     * Register with exactly one of expr or at.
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
       * Fixed offset for expr only.
       */
      tz?: string;
    };
    /**
     * Schedule id or name.
     */
    delete?: string;
    /**
     * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
     */
    format?: string;
    /**
     * Ignored.
     */
    session_key?: string;
  }): { id: string; next_at: string } | { ok: boolean } | { id: string; name: string; expr: string; tz: string; next_at: string; last_at: string | null; pending: boolean; dropped: number; at?: string }[];
}

declare namespace ws {
  namespace dashboard {
    /**
     * Adapter-only: agents must not call. Update the session dashboard in order. With dashboard off nothing is recorded. Send reset at adapter start to clear live state. Limit replies to 10/s. Only send status, compact, commands or command when the latest accepts line lists it.
     * @tier 2
     * @brief Adapters only. No agent calls.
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
       * Each event has kind and optional at (epoch ms). Kinds: reset, turn_start {origin?: terminal|whiteboard|mail}, turn_end {reason?}, agent {agentId?, parentId?, label?, sessionKey?, status?: running|done|failed, caption?, batches?, model?, effort?, contextTokens?, outputTps?} updates lead or subagent, permission {agentId?, tool, args} or {agentId?, clear: true}, reply {text, final?} replaces the reply (final commits to conversation), user {text, origin?}, status {context?, limits?, cost?}, compact {phase: start|end|failed, trigger?}, commands {commands: [{name, description?, source?, layer?}]}, command {command, text?}.
       */
      events: Array<object>;
    }): string;
  }
}

declare namespace ws {
  namespace dashboard {
    /**
     * Adapter-only: agents must not claim messages. Atomically claim held messages, steering first then oldest. Claims cannot be cancelled or steered. Inject each ws:user envelope, scheduled-prompt (cron) envelope and background-exec completion (ws:exec) envelope as a user message. Split the batch at each command (/name args) and run it natively instead of injecting it. Full drain drops interrupts. Works with dashboard off.
     * @returnShape { messages: { id: string; sent_at: number; text: string; parts: string[]; chips: { id: string; answer?: string; note?: string; sent_at?: number }[]; topics: { topic: string; note: string }[]; mentions: { topic: string; id?: string; entry?: string; text: string }[]; picks: { url: string; selector: string; text: string }[]; consoles: { url: string; lines: string[] | null }[]; interrupt?: boolean; command?: { name: string; args?: string } }[] }
     * @tier 2
     * @brief Adapters only. Agents must not claim.
     */
    function inbox_drain(args: {
      /**
       * The adapter's session key: the ws session key of the session it feeds.
       */
      session_key: string;
      /**
       * Text by default. "json" ignores case and outer whitespace. Other values give text.
       */
      format?: string;
      /**
       * Claim only text-free interrupts, keeping messages held. Stop a turn started before sent_at and discard older interrupts. Excludes steer_only.
       */
      interrupt_only?: boolean;
      /**
       * At a running turn's tool boundary, claim only messages promoted to steering. Leave others held.
       */
      steer_only?: boolean;
    }): string;
  }
}

