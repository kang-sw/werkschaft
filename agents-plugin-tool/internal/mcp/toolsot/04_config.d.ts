// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace config {
    /**
     * Return the current ws configuration in one read-only view: the resolved config path and per-scope override resolution (session, project, global, builtin) plus the full tuning-knob catalog (each knob's writer, schema-derived field options, allowed/default scope, harness applicability, and current value). Use this to discover every supported config.tune key and its exact write contract. When session_key is supplied, session-scope overrides are included and annotated.
     * @returnsGo mcp.configListView
     * @tier 2
     * @brief Inspect resolved settings and the tuning catalog, including permitted scopes, current values, writer tools, and harness applicability.
     */
    function list(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Optional rsrc root override (test/advanced use); when omitted the shipped rsrc tree is scanned.
       */
      root_override?: string;
      /**
       * Optional lead session key. When supplied, resolved override scopes and session-scope prompt overrides are included in the output.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace config {
    /**
     * Write one ws config knob by key. Call config.list first for each key's value domain, scopes, and harness variance. value is a string for scalar knobs, {tier, backend, model, effort} for agents.tier (a harness bucket refuses another harness's backend; route cross-harness via agent.tier_routing, whose project-only "bare" map re-points bare sizes), and a profile object for worktree.profile.<name>. scope repo writes .ws-workflow/config.json unstaged: add the reported path to your next git.commit. Lead-only.
     * @returnShape string | { schema_version: number; agents: { tiers?: Record<string, { provider?: string; backend?: string; model?: string; effort?: string; }>; model_aliases?: Record<string, Record<string, { provider?: string; backend?: string; model?: string; effort?: string; }> | null>; }; overrides?: Record<string, string>; structured_overrides?: Record<string, unknown>; legacy_copy?: { source: string; copied_at: string; }; warnings: string[]; }
     * @tier 2
     * @brief Write or reset a setting at its permitted scope; inspect with config.get/config.list; pass structured objects directly.
     */
    function tune(args: {
      /**
       * Knob key, e.g. workflow.prefer_subagent, agents.tier, prompt.<pointId>, worktree.profile.<name>.
       */
      key: string;
      /**
       * For keys that vary by harness: claude, codex, pi, agy, or *. Defaults to this session's harness.
       */
      harness?: string;
      /**
       * Drop the override to the default; agents.tier takes value {tier}, other keys none.
       */
      reset?: boolean;
      /**
       * Storage scope; defaults to the key's declared scope.
       * @enumRef wsconfig.ScopeSchemaEnum()
       */
      scope?: "session" | "project" | "repo" | "global";
      /**
       * Your ws session key; required for lead-authority and prompt.* keys and for scope session.
       */
      session_key?: string;
      /**
       * New value (see the description).
       */
      value?: string | object;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace config {
    /**
     * Resolve config keys through session (including parents), project, repo, global and builtin scopes. Supply key or nonempty unique keys. Bulk JSON returns ordered per-key results; errors do not fail siblings. Manifest keys return typed values, falling back to defaults with a warning on invalid values; other keys return strings or unset. Text by default; format=json for structured output.
     * @returnShape { key: string; value: unknown; scope: string; warnings?: string[] } | { mode: "resolved-v1"; results: ({ key: string; ok: true; value: unknown; scope: string; warnings?: string[] } | { key: string; ok: false; error: { message: string } })[] }
     * @tier 2
     * @brief Read one key or an ordered batch with scope provenance; key and keys are mutually exclusive. Session scope needs a session key.
     * @schemaOneOf [{"not":{"required":["keys"]},"required":["key"]},{"not":{"required":["key"]},"required":["keys"]}]
     */
    function get(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Legacy single config key to read; mutually exclusive with keys.
       */
      key?: string;
      /**
       * Config keys to resolve independently in request order; mutually exclusive with key. Entries must be nonblank and unique.
       * @minItems 1
       * @uniqueItems true
       */
      keys?: Array<string>;
      /**
       * Optional ws session key. When supplied, session-scope values (including those inherited from the session's parent chain) and the session's committed repo scope take part in resolution.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace config {
    /**
     * Read-only: resolve a fixed agent tier (small, medium, large, or xlarge) to its {backend, model, effort} under a harness, applying the same fallback chain (harness bucket, then default, then codex) agents.tier/playbook.render use. Reports resolved_from — the bucket that actually answered — so a caller can tell a harness-local hit from a cross-harness fallback. harness defaults to the current session's detected harness (or default when none is detected) when omitted. No session_key required.
     * @returnsGo mcp.resolveAgentTierResult
     * @tier 1
     * @brief Resolve a tier to backend, model, and effort using the harness's layered fallback.
     */
    function resolve_agent(args: {
      /**
       * Tier to resolve: small, medium, large, or xlarge; any other agent.spawn tier (a rendered role tier, alias, <harness>.<tier>, or bundle) resolves through agent.tier_routing and reports its trace.
       */
      tier: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Optional harness selector (e.g. codex, claude, pi). When omitted, defaults to the current session's detected harness, or default when none is known.
       */
      harness?: string;
      /**
       * Optional root-lead harness simulation for @lead routing; overrides session_key discovery. Defaults to the caller harness when no root is known.
       */
      lead_harness?: string;
      /**
       * Optional ws session key for root-lead harness discovery.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

