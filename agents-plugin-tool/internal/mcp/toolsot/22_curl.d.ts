declare namespace ws {
  /**
   * Send a structured HTTP request through the daemon. Requires an open, writable hosted lead or subagent session. Each call checks live permissions and refuses read-only, companion and web research sessions. A permission denial means the session failed a live check. Session restrictions and older daemons can both hide ws/curl from discovery. Check live authority first, then the daemon version with ws/runtime.read. The daemon sends the request itself, outside the network sandbox a harness puts around its native shell. Choose url OR domain+path. Only http/https are supported; domain+path defaults to https. A stored slot's alias may replace its host; path is not rewritten. No provider is built in: the openrouter alias is refused, and nothing is sent, until the user links or adds an OpenRouter slot in Settings HTTP Auth. Exact managed HTTPS hosts receive daemon-owned credentials; caller Authorization is refused and managed redirects are returned without following. Unmanaged redirects are validated at every hop. Only the daemon's own loopback/unspecified-address port is blocked; other local and LAN services are allowed. Files obey the live workspace/granted boundary and secret-file denials; multiply-linked files are refused. File inputs total at most 100 MiB before encoding; for as "raw" the cap applies to each sent slice, not to the file size. Encoded request bodies are capped at 140 MiB to bound repeated-placeholder amplification; placeholder tokens total at most 64 KiB. Inline UTF-8 responses are capped at 256 KiB; binary responses need output_path. Downloads atomically overwrite authorized output_path, capped at 100 MiB; partial files are removed on failure. Extraction reads at most 140 MiB media JSON, with nesting at most 100 and 262144 structural tokens; decoded bytes are capped at 100 MiB. Audit records contain sanitized metadata only. Returns structured JSON on direct calls and an object in ws/do; failures retain available response metadata and an error string.
   * The call waits wait_sec seconds (default 15, never longer than timeout_sec). A request that ends in time returns its response with a terminal state: completed (HTTP error statuses included), failed, timed_out or stopped. A slower one keeps running: the call returns state running and curl_job_id, and a completion notice with metadata only wakes the session later, so end your turn instead of polling. wait_sec 0 or async true detaches at once. ws/do shortens the wait to its remaining budget, never the request. Read the response with ws/curl.result, see jobs with ws/curl.list, cancel with ws/curl.stop. Each session runs at most 2 requests at a time; excess calls are refused unsent. Results live only in daemon memory for 5 minutes after the notice. A daemon restart loses running requests and results and never sends a request again, so check the server's state before repeating one that changes data.
   * url is an absolute HTTP(S) URL, mutually exclusive with domain and path. headers values are strings. A string body is raw UTF-8; object/array bodies are JSON with default Content-Type application/json. output_path saves raw response bytes unless extract_base64_path selects decoded media. timeout_sec bounds the whole request, detached or not: default 60 seconds (zero also uses the default), at most 300. Pass slot when several stored HTTP auth slots match the target. Blank or malformed selectors are refused.
   * Only top-level interactive leads may use default-shared slots or slots explicitly granted to their own session without per-request approval. Children cannot receive slot grants. Every child request using a stored slot needs approval, including shared slots and slots granted to the lead. A valid initial call returns pending with approval_id before sending anything or starting a job, even with async. If the slot allows delegation, the daemon first asks the nearest top-level lead above the child with live access to the slot. The user is asked if no lead qualifies, delivery fails, or the lead loses access or times out before deciding. A lead denial is final. End your turn and wait for the system notice. If approved, repeat the identical call once within 90 seconds of approval. A parentless session ineligible for direct slot access cannot request approval or use stored slots.
   * Multipart files require field and may include object-body form fields; raw/array body and mixed encoding modes are refused. Base64/data_url files require exact placeholder tokens present in the serialized body; for multipart/base64/data_url, mime defaults to sniffed/extension type. as "raw" sends one file's bytes as the whole request body: it must be the only files entry, with no body, and no field or placeholder key (an empty value is refused too). offset (default 0) and length (default: the rest of the file) are integers of at least 0, accepted only with raw. offset past the end of the file, or offset+length past it, is refused, not shortened; the sent slice is at most 100 MiB, so send a larger file as several slices. length 0, or offset at the end of the file with length omitted or 0, sends an empty body. Raw Content-Type is the caller's Content-Type header, else mime, else the filename extension, else application/octet-stream; file bytes are not sniffed. The caller manages Content-Range and any resumable-upload state. extract_base64_path accepts a JSON dot/index path of at most 4096 bytes and 100 steps and requires output_path; it replaces the saved value in returned metadata with [saved to output_path]. Missing/invalid paths, invalid base64 and oversized JSON fail closed. Caller session_key never grants HTTP authority or selects another conversation.
   * @wireDesc Writable hosted sessions. URL or domain+path. Slow requests detach. Stored auth slots: leads; subagents need approval. See ws/doc.
   * @returnsGo mcp.curlToolResponse
   * @tier 2
   * @brief Send HTTP from the daemon. Slow requests detach and notify you.
   * @additionalProperties false
   */
  function curl(args: {
    /**
     * Caller role key.
     * @wireOmit
     */
    session_key?: string;
    /**
     * HTTP(S); or domain+path.
     * @wireOmit
     */
    url?: string;
    /**
     * HTTPS host or stored slot alias.
     * @wireOmit
     */
    domain?: string;
    /**
     * Verbatim domain path.
     * @wireOmit
     */
    path?: string;
    /**
     * Default GET.
     * @wireOmit
     */
    method?: string;
    /** No managed Authorization. */
    headers?: Record<string, string>;
    /** UTF-8 or JSON. */
    body?: string | Record<string, unknown> | unknown[];
    /**
     * Workspace or granted files. as "raw" sends one file, or its offset/length byte slice (at most 100 MiB per slice), as the whole body.
     * @wireOmit
     */
    files?: { path: string; as: "multipart" | "data_url" | "base64" | "raw"; field?: string; mime?: string; placeholder?: string;
      /**
       * @integer
       * @minimum 0
       */
      offset?: number;
      /**
       * @integer
       * @minimum 0
       */
      length?: number;
    }[];
    /** Atomic raw/decoded file. */
    output_path?: string;
    /** JSON path; needs output_path. */
    extract_base64_path?: string;
    /** Auth slot when ambiguous. */
    slot?: string;
    /**
     * Seconds; 0/default 60.
     * @minimum 0
     * @maximum 300
     */
    timeout_sec?: number;
    /**
     * Seconds to wait; default 15, 0 detaches.
     * @minimum 0
     * @maximum 300
     */
    wait_sec?: number;
    /**
     * Detach at once.
     * @wireOmit
     */
    async?: boolean;
  }): Record<string, unknown>;
  namespace curl {
    /**
     * Read one of this session's detached ws/curl requests. A running request returns state running. A finished one returns the full ws/curl response with its terminal state, and error when it failed. Reading neither removes the result nor extends its lifetime. An ID that is unknown, expired, evicted or from before a daemon restart is reported as lost, and nothing is sent again.
     * @returnsGo mcp.curlToolResponse
     * @tier 2
     * @brief Read a detached ws/curl response while it is kept.
     * @additionalProperties false
     */
    function result(args: {
      /** From ws/curl. */
      curl_job_id: string;
      /** Caller role key. */
      session_key?: string;
    }): Record<string, unknown>;
    /**
     * List this session's running and still readable detached ws/curl requests, oldest first, as metadata without URLs, headers or bodies.
     * @returnsGo mcp.curlListResponse
     * @tier 2
     * @brief List this session's detached ws/curl requests.
     * @additionalProperties false
     */
    function list(args?: {
      /** Caller role key. */
      session_key?: string;
    }): Record<string, unknown>;
    /**
     * Cancel one of this session's running ws/curl requests and return its resulting metadata. A request that finished first keeps its state. The server may already have acted on a stopped request. The state stays running when the transfer needs more than 10 seconds to end; its completion notice still follows.
     * @returnsGo wsagent.CurlJobMetadata
     * @tier 2
     * @brief Cancel a running detached ws/curl request.
     * @additionalProperties false
     */
    function stop(args: {
      /** From ws/curl. */
      curl_job_id: string;
      /** Caller role key. */
      session_key?: string;
    }): Record<string, unknown>;
  }
}
