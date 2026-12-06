// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace companion {
    /**
     * Show a short floating speech quip on the Werkschaft companion stage.
     * @tier 2
     * @brief Show a short floating speech quip on the Werkschaft companion stage.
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
     * Set the companion facial expression (idle, idle_doze, focused, half_lid, oo, cry, happy, wink, merong, startled, annoyed).
     * @tier 2
     * @brief Set the companion facial expression (idle, idle_doze, focused, half_lid, oo, cry, happy, wink, merong, startled, annoyed).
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
     * Trigger a companion gesture and optional prop (e.g. wave, point, headrub, coffee, knock_startle, annoyed_tap, wakeup_jolt, phone_buzz, phone_pickup, phone_typing, phone_putdown, phone_merong_facedown).
     * @tier 2
     * @brief Trigger a companion gesture with an optional prop and duration; available actions depend on the active rig.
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
     * [Deprecated T0 alias] Companion Messenger now connects directly to Brain and VRM phone motion is driven by client reflex and Puppeteer; returns a structured deprecation notice without acquiring a lease.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief Deprecated phone alias: returns a deprecation notice. Messenger and the companion client now drive phone interactions.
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
     * [Deprecated T0 alias] Companion Messenger now connects directly to Brain; returns a structured deprecation notice without blocking on phone posture.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief [Deprecated T0 alias] Companion Messenger now connects directly to Brain; returns a structured deprecation notice without blocking on phone posture.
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
     * [Deprecated T0 alias] Companion Messenger now connects directly to Brain; returns a structured deprecation notice without writing to the legacy phone store.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief [Deprecated T0 alias] Companion Messenger now connects directly to Brain; returns a structured deprecation notice without writing to the legacy phone store.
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
     * [Deprecated T0 alias] VRM phone putdown is now driven automatically by client reflex and Puppeteer; returns a structured deprecation notice without blocking on leases.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief [Deprecated T0 alias] VRM phone putdown is now driven automatically by client reflex and Puppeteer; returns a structured deprecation notice without blocking on leases.
     */
    function phone_putdown(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Legacy next state: "ambient" or "work".
       */
      next?: "ambient" | "work";
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Legacy putdown style: "normal" or "facedown_merong".
       */
      style?: "normal" | "facedown_merong";
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * [Deprecated T0 alias] Companion Messenger now runs directly on the Mobile Full Lead (Brain) without a Body-to-Brain FIFO; returns a structured deprecation notice.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief [Deprecated T0 alias] Companion Messenger now runs directly on the Mobile Full Lead (Brain) without a Body-to-Brain FIFO; returns a structured deprecation notice.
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
     * Broadcast a companion visual/speech beat and wait interruptibly for delay_ms (default 3000 ms, clamped to 1500–6000 ms), waking immediately on an incoming user message, glass knock, or shutdown. Allowed at both phone and laptop posture for companion-body.
     * @returnsGo wsdashboard.CompanionActResult
     * @tier 2
     * @brief Broadcast a visual or speech beat and wait briefly; user input or shutdown interrupts the wait. Set cosmetic_only for silent motion.
     */
    function act(args: {
      /**
       * Optional pacing wait in milliseconds (omitted defaults to 3000 ms; provided values clamp to 1500–6000 ms).
       */
      delay_ms?: int;
      /**
       * Optional facial expression ID (e.g. idle, focused, happy, wink, merong, startled, annoyed, cry).
       */
      expression?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Optional visual effect badge ID (e.g. sparkle, sweat, question, exclamation).
       */
      fx?: string;
      /**
       * Optional gesture ID (e.g. wave, point, headrub, coffee, knock_startle, phone_typing) or an action key from the ACTIONS block.
       */
      gesture?: string;
      /**
       * Optional prop ID (e.g. smartphone, drone, coffee, mail).
       */
      prop?: string;
      /**
       * Optional alias for speech.
       */
      quip?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Optional short floating speech/quip bubble text (clamped to 140 runes).
       */
      speech?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace companion {
    /**
     * Append a portable personal/rapport memory to the active Soul's per-machine JSONL shard after deterministic 2-layer secret/PII scrubbing (secrets rejected; paths/emails/URLs held in Settings approval queue; ticket stems/project names downgraded to Local Episodes). Never accesses ws/note.*.
     * @returnsGo wsdashboard.RememberSoulResult
     * @tier 2
     * @brief Append portable rapport memory after privacy scrubbing. Sensitive personal references require owner review; project facts stay local.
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
       * Optional category (e.g. preference, rapport, milestone, trait, note). Defaults to note.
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
     * Record a machine-local project episode in SQLite FTS5 (never synced to Portable Soul and never accesses ws/note.*).
     * @returnsGo wsdashboard.CompanionEpisode
     * @tier 2
     * @brief Record a machine-local project episode in SQLite FTS5 (never synced to Portable Soul and never accesses ws/note.*).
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
     * Search Portable Soul shards (daemon RAM hot cache) and/or machine-local episodes (SQLite FTS5). Never accesses ws/note.*.
     * @returnsGo wsdashboard.CompanionRecallResult
     * @tier 2
     * @brief Search Portable Soul shards (daemon RAM hot cache) and/or machine-local episodes (SQLite FTS5).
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
       * Memory layer scope: "all" (default), "soul" (Portable Soul RAM cache), or "episodes" (Local Episodes FTS5).
       */
      scope?: "all" | "soul" | "episodes";
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

