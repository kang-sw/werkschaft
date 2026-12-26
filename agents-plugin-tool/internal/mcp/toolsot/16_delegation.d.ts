// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace delegation {
    /**
     * [Deprecated T0 alias] Companion-work lead only. Worker forwarding does not grant access. Returns a structured deprecation notice. Brain replies directly in Companion Messenger without a Body relay.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief [Deprecated T0 alias] Brain now replies directly in Companion Messenger.
     */
    function report(args: {
      /**
       * Legacy delegation identifier (ignored).
       */
      delegation_id: string;
      /**
       * Legacy outcome status (ignored).
       */
      status: "done" | "partial" | "blocked";
      /**
       * Legacy technical result (ignored).
       */
      result: string;
      /**
       * Legacy artifact paths or links (ignored).
       */
      artifacts?: Array<string>;
      /**
       * Ignored. Always returns a JSON notice.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

