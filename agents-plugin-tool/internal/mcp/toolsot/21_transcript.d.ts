// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace transcript {
    /**
     * Requires a hosted lead or worker with a transcript host. No conv_history_access opt-in needed. Search retained audit and ring history across compactions. Pass hit source and id to transcript.read. Each snippet is at most 1 KiB. At the 64 MiB audit scan cap, scan_capped signals continuation via next_cursor.
     * @wireDesc Hosted leads and workers with a transcript host can search retained audit and ring history without history opt-in. Use next_cursor to continue after the 64 MiB audit scan cap. See ws/doc for hit details.
     * @returnsGo wsdashboard.TranscriptSearchResponse
     * @tier 2
     * @brief Search across compactions for yourself or owned descendants. Hits feed transcript.read.
     */
    function search(args: {
      /**
       * Your ws session key.
       * @wireOmit
       */
      session_key: string;
      /**
       * Words to match.
       */
      query?: string;
      /**
       * Defaults to you. For owned descendants use a session key or id:<reply-id>.
       */
      target?: string;
      /**
       * Default both.
       */
      sources?: Array<"audit" | "ring">;
      /**
       * Event kinds, e.g. user or tool_result. Unknown audit kinds match no audit events.
       * @wireOmit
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
       * Pass the previous next_cursor.
       */
      cursor?: string;
      /**
       * Snippet bytes total. Default 16 KiB; max 64 KiB.
       */
      max_bytes?: int;
      /**
       * "json" for structured output.
       * @wireOmit
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace transcript {
    /**
     * Requires a hosted lead or worker with a transcript host. No conv_history_access opt-in needed. Read one record with neighbors or page forward from the oldest retained record without id. Long records continue via next_cursor. history_evicted means the requested ID or span predates retained history.
     * @returnsGo wsdashboard.TranscriptReadResponse
     * @tier 2
     * @brief Read verbatim history from one source for yourself or an owned descendant by ID or page.
     */
    function read(args: {
      /**
       * Your ws session key.
       * @wireOmit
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
       * Pass the previous next_cursor.
       */
      cursor?: string;
      /**
       * Defaults to you. For owned descendants use a session key or id:<reply-id>.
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
       * @wireOmit
       */
      format?: string;
    }): Record<string, unknown>;
  }
}
