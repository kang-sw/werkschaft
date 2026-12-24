// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace config {
    /**
     * Inspect the resolved configuration path, overrides and read-only tuning-knob catalog. Check config.tune writers, field options, current values, harnesses and allowed/default scopes. Supply session_key to include session overrides and repo scope alongside project, global and builtin values.
     * @returnsGo mcp.configListView
     * @tier 2
     * @brief Inspect resolved settings and the tuning catalog before writing a key.
     */
    function list(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Advanced rsrc root override for tests. Defaults to the shipped tree.
       */
      root_override?: string;
      /**
       * Optional lead or child key for session values, including prompt overrides, and repo resolution.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace config {
    /**
     * Leads can write or reset a setting by key. Check config.list for values, scopes and harnesses. Pass strings for scalar knobs, {tier, backend, model, effort} for agents.tier (project or global), and a profile object for worktree.profile.<name>. Harness buckets reject other backends. Route across harnesses via agent.tier_routing, whose project-only bare map redirects bare sizes. Repo scope leaves .ws-workflow/config.json unstaged. Include the reported path in your next git.commit.
     * @returnShape string | { schema_version: number; agents: { tiers?: Record<string, { provider?: string; backend?: string; model?: string; effort?: string; }>; model_aliases?: Record<string, Record<string, { provider?: string; backend?: string; model?: string; effort?: string; }> | null>; }; overrides?: Record<string, string>; structured_overrides?: Record<string, unknown>; legacy_copy?: { source: string; copied_at: string; }; warnings: string[]; }
     * @tier 2
     * @brief Lead-only. Write or reset a setting at an allowed scope. Pass objects directly.
     */
    function tune(args: {
      /**
       * Examples include workflow.prefer_subagent, agents.tier, prompt.<pointId> or worktree.profile.<name>.
       */
      key: string;
      /**
       * For harness-specific keys, e.g. claude, codex, pi, agy or *. Defaults to the session harness.
       */
      harness?: string;
      /**
       * Reset to default when supported. Pass {tier} for agents.tier and omit value otherwise.
       */
      reset?: boolean;
      /**
       * Defaults to the key's declared scope.
       * @enumRef wsconfig.ScopeSchemaEnum()
       */
      scope?: "session" | "project" | "repo" | "global";
      /**
       * Required for lead-authority keys, prompt.* and session scope.
       */
      session_key?: string;
      /**
       * New value as described above.
       */
      value?: string | object;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace config {
    /**
     * Resolve one key or an ordered batch through session (including parents), project, repo, global and builtin scopes. Supply key or nonempty unique keys, never both. Bulk JSON isolates per-key errors. Manifest keys return typed values, falling back to defaults with warnings on invalid data. Other scalar keys return strings or unset. Profiles can return objects. Direct calls default to text, ws/do to JSON.
     * @returnShape { key: string; value: unknown; scope: string; warnings?: string[] } | { mode: "resolved-v1"; results: ({ key: string; ok: true; value: unknown; scope: string; warnings?: string[] } | { key: string; ok: false; error: { message: string } })[] }
     * @tier 2
     * @brief Read one key or an ordered batch with scope provenance. Choose key or keys.
     * @schemaOneOf [{"not":{"required":["keys"]},"required":["key"]},{"not":{"required":["key"]},"required":["keys"]}]
     */
    function get(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Single config key.
       */
      key?: string;
      /**
       * Resolve nonblank, unique keys independently in request order.
       * @minItems 1
       * @uniqueItems true
       */
      keys?: Array<string>;
      /**
       * Includes inherited session overrides and the session's committed repo scope.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace config {
    /**
     * Resolve a tier (small, medium, large or xlarge) to backend, model and effort without spawning. For ordinary sizes, agents.tier and playbook.render try the detected harness bucket, then default, then codex. resolved_from identifies the answering bucket or bundle. Routed tiers include a trace. Leads and delegates can use this read-only lookup without session_key.
     * @returnsGo mcp.resolveAgentTierResult
     * @catalogReturn auto
     * @tier 1
     * @brief Resolve a tier to backend, model and effort with harness fallback.
     */
    function resolve_agent(args: {
      /**
       * A size or another agent.spawn tier (role, alias, <harness>.<size>, bundle). agent.tier_routing can also redirect bare sizes.
       */
      tier: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Harness such as codex, claude or pi. Defaults to the detected session harness or default. An explicit harness skips the session's launch bundle for @caller.
       */
      harness?: string;
      /**
       * Simulate the root harness for @lead, overriding discovery and the root's launch bundle. Falls back to the caller harness if no root is known.
       */
      lead_harness?: string;
      /**
       * Optional ws session key for discovering the root lead harness and the launch bundles @caller and @lead try first. Unknown keys fail.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

