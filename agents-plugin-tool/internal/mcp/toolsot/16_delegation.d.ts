// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace delegation {
    /**
     * [Deprecated T0 alias] Brain now replies directly to the user in Companion Messenger without a Body relay; returns a structured deprecation notice.
     * @returnsGo mcp.companionDeprecatedAliasResult
     * @tier 2
     * @brief [Deprecated T0 alias] Brain now replies directly to the user in Companion Messenger without a Body relay; returns a structured deprecation notice.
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

