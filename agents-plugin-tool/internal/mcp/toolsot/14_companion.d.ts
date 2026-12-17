// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace companion {
    /**
     * Requires a companion host. Available to unmarked leads and to companion-body leads in laptop posture. Displays a floating speech bubble on the Werkschaft companion stage.
     * @tier 2
     * @brief Show a short floating quip on the Werkschaft companion stage.
     */
    function speak(args: {
      /**
       * Quip text shown in the companion bubble (clamped to 140 runes).
       */
      text: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Optional display duration in milliseconds (1000-15000).
       */
      ttl_ms?: int;
    }): string;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Requires a companion host. Available to unmarked leads and to companion-body leads in laptop posture. Choose idle, idle_doze, focused, half_lid, cry, happy, wink, merong or annoyed.
     * @tier 2
     * @brief Set the companion facial expression. See ws/doc for expression IDs.
     */
    function face(args: {
      /**
       * Target facial expression ID.
       */
      expression: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Optional duration in milliseconds (1000-15000).
       */
      ttl_ms?: int;
    }): string;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Requires a companion host. Available to unmarked leads and to companion-body leads in laptop posture. Gestures include wave, point, headrub, coffee, knock_startle, annoyed_tap, wakeup_jolt, phone_buzz, phone_pickup, phone_typing, phone_putdown and phone_merong_facedown.
     * @tier 2
     * @brief Trigger a rig-specific gesture with an optional prop and duration.
     */
    function motion(args: {
      /**
       * Target gesture ID.
       */
      gesture: string;
      /**
       * Optional prop ID (smartphone, drone, coffee, mail).
       */
      prop?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Optional duration in milliseconds (1000-15000).
       */
      ttl_ms?: int;
    }): string;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Deprecated T0 alias for companion-body leads in either posture. Returns only a JSON notice. Companion Messenger connects directly to Brain. Client reflex and Puppeteer drive VRM motion. This call acquires no phone lease.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief Deprecated. Phone pickup is automatic. This call acquires no lease.
     */
    function phone_pickup(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Deprecated T0 alias for companion-body leads in either posture. Returns only a JSON notice. Companion Messenger connects directly to Brain. This call never waits for phone posture.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief Deprecated. Companion Messenger connects directly to Brain. No messages returned.
     */
    function phone_read(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Deprecated T0 alias for companion-body leads in either posture. Returns only a JSON notice. Companion Messenger connects directly to Brain. This call leaves the legacy phone store untouched.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief Deprecated. Companion Messenger handles replies. This call sends nothing.
     */
    function phone_send(args: {
      /**
       * Legacy reply message text (ignored).
       */
      text: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Legacy expression/reaction tone (ignored).
       */
      tone?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Deprecated T0 alias for companion-body leads in either posture. Returns only a JSON notice. Client reflex and Puppeteer handle VRM putdown automatically. This call never waits for a lease.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief Deprecated. Phone putdown is automatic. This call changes no posture.
     */
    function phone_putdown(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Legacy next state (ignored).
       */
      next?: "ambient" | "work";
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Legacy putdown style (ignored).
       */
      style?: "normal" | "facedown_merong";
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Deprecated T0 alias for companion-body leads in either posture. Returns only a JSON notice. Companion Messenger connects directly to the Mobile Full Lead (Brain) without a Body-to-Brain FIFO.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief Deprecated. Brain handles Messenger work directly. This call queues nothing.
     */
    function delegate_work(args: {
      /**
       * Legacy task brief (ignored).
       */
      brief: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * A companion-body lead with an act host can broadcast visuals or speech in phone or laptop posture. Limit 12 calls per turn. A user message, glass knock or shutdown interrupts the wait immediately.
     * @returnsGo wsdashboard.CompanionActResult
     * @tier 2
     * @brief Broadcast a visual or speech beat and wait until timeout, user input or shutdown.
     */
    function act(args: {
      /**
       * Wait in ms. Defaults to 3000. Clamped to 1500-6000.
       */
      delay_ms?: int;
      /**
       * Expression ID (e.g. idle, focused, happy, wink, merong, annoyed, cry).
       */
      expression?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Effect badge ID (e.g. sparkle, sweat, question, exclamation).
       */
      fx?: string;
      /**
       * Gesture ID (e.g. wave, point, headrub, coffee, knock_startle, phone_typing) or an action key from the ACTIONS block.
       */
      gesture?: string;
      /**
       * Prop ID (e.g. smartphone, drone, coffee, mail).
       */
      prop?: string;
      /**
       * Fallback if speech is blank.
       */
      quip?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Floating bubble text, clamped to 140 runes.
       */
      speech?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Requires a companion-work lead and a memory host. Append to the active Soul's per-machine JSONL shard after deterministic two-layer privacy screening. The scrubber rejects secrets, holds paths, emails and URLs for owner approval in Settings, and routes ticket stems and project names to Local Episodes. Never accesses ws/note.*.
     * @returnsGo wsdashboard.RememberSoulResult
     * @tier 2
     * @brief Save portable rapport memory. Personal references may need review. Project facts stay local.
     */
    function remember_soul(args: {
      /**
       * Portable personal/rapport memory text.
       */
      content: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Free-form category, e.g. preference, rapport, milestone or trait. Blank defaults to note.
       */
      kind?: string;
      /**
       * Optional project key used only if the scrubber downgrades project-specific content to Local Episodes.
       */
      project_key?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Optional short tags.
       */
      tags?: Array<string>;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Requires a companion-work lead and a memory host. Stores the episode in machine-local SQLite FTS5. Never syncs to Portable Soul or accesses ws/note.*.
     * @returnsGo wsdashboard.CompanionEpisode
     * @tier 2
     * @brief Record a project episode locally, outside Portable Soul and workspace notes.
     */
    function remember_episode(args: {
      /**
       * Machine-local episodic summary of project work, debugging, or technical context.
       */
      summary: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Optional project scope key (defaults to the current workspace/project name).
       */
      project_key?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Optional short tags.
       */
      tags?: Array<string>;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Requires a companion-work lead and a memory host. Searches Portable Soul shards in the daemon RAM cache, local episodes in SQLite FTS5 or both. Never accesses ws/note.*.
     * @returnsGo wsdashboard.CompanionRecallResult
     * @tier 2
     * @brief Find portable memories or local project episodes. Omit the query for recent memories.
     */
    function recall_memory(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Optional maximum snippets to return (default 10, max 30).
       */
      limit?: int;
      /**
       * Optional project filter for Local Episodes (defaults to the current workspace/project; pass "*" to search across all projects).
       */
      project_key?: string;
      /**
       * Optional search query; omit to retrieve recent memories.
       */
      query?: string;
      /**
       * Defaults to both layers.
       */
      scope?: "all" | "soul" | "episodes";
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

