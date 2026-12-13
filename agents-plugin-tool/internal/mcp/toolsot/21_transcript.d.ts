// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace transcript {
    /**
     * Search your own retained history across compactions (audit events and conversation ring), or an owned descendant's via target. Each snippet is at most 1 KiB. One call scans at most 64 MiB of audit history, then sets scan_capped; next_cursor continues. Hits carry source and id for transcript.read.
     * @returnsGo wsdashboard.TranscriptSearchResponse
     * @tier 2
     * @brief Search your own (or an owned descendant's) history across compactions; hits feed transcript.read.
     */
    function search(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Words to match.
       */
      query?: string;
      /**
       * Owned descendant's session key or id:<reply-id>; default you.
       */
      target?: string;
      /**
       * Default both.
       */
      sources?: Array<"audit" | "ring">;
      /**
       * Event kinds, e.g. user, tool_result.
       */
      kinds?: Array<string>;
      /**
       * RFC 3339 lower bound.
       */
      since?: string;
      /**
       * RFC 3339 upper bound.
       */
      until?: string;
      /**
       * Default newest.
       */
      order?: "newest" | "oldest";
      /**
       * Hits. Default 20; max 50.
       */
      limit?: int;
      /**
       * next_cursor of the previous call.
       */
      cursor?: string;
      /**
       * Snippet bytes total. Default 16 KiB; max 64 KiB.
       */
      max_bytes?: int;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace transcript {
    /**
     * Read verbatim records of your own retained history from one source, or an owned descendant's via target. With id: that record plus before/after neighbours (each max 20). Without id: forward pages from the oldest retained record (limit default 20, max 100). max_bytes default 64 KiB, max 1 MiB; a longer record continues via next_cursor. history_evicted: the id or span is older than retained history.
     * @returnsGo wsdashboard.TranscriptReadResponse
     * @tier 2
     * @brief Read verbatim records of your own (or an owned descendant's) history by id or page.
     */
    function read(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Store holding the records.
       */
      source: "audit" | "ring";
      /**
       * Record id from a search hit or an omitted-range notice.
       */
      id?: string;
      /**
       * Records before id. Max 20.
       */
      before?: int;
      /**
       * Records after id. Max 20.
       */
      after?: int;
      /**
       * next_cursor of the previous call.
       */
      cursor?: string;
      /**
       * Owned descendant's session key or id:<reply-id>; default you.
       */
      target?: string;
      /**
       * Records per page without id. Default 20; max 100.
       */
      limit?: int;
      /**
       * Text bytes. Default 64 KiB; max 1 MiB.
       */
      max_bytes?: int;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}
