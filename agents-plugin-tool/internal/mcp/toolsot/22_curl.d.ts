declare namespace ws {
  /**
   * Send a structured HTTP request through the daemon for an opted-in, writable top-level lead. Access is checked live; child, companion and read-only sessions are refused. Choose url OR domain+path. Only http/https are supported; domain+path defaults to https. The openrouter alias maps to openrouter.ai without rewriting path. Exact managed HTTPS hosts receive daemon-owned credentials; caller Authorization is refused and managed redirects are returned without following. Unmanaged redirects are validated at every hop. Only the daemon's own loopback/unspecified-address port is blocked; other local and LAN services are allowed. Files obey the live workspace/granted boundary and secret-file denials; multiply-linked files are refused. Raw file inputs total at most 100 MiB. Encoded request bodies are capped at 140 MiB to bound repeated-placeholder amplification; placeholder tokens total at most 64 KiB. Inline UTF-8 responses are capped at 256 KiB; binary responses need output_path. Downloads atomically overwrite authorized output_path, capped at 100 MiB; partial files are removed on failure. Extraction reads at most 140 MiB media JSON, with nesting at most 100 and 262144 structural tokens; decoded bytes are capped at 100 MiB. Audit records contain sanitized metadata only. Returns structured JSON on direct calls and an object in ws/do; failures retain available response metadata and an error string. ws/do uses its shorter remaining budget.
   * url is an absolute HTTP(S) URL, mutually exclusive with domain and path. headers values are strings. A string body is raw UTF-8; object/array bodies are JSON with default Content-Type application/json. output_path saves raw response bytes unless extract_base64_path selects decoded media. timeout_sec defaults to 30 seconds (zero also uses the default), at most 300. slot selects one stored HTTP auth slot when several match the target; blank or malformed values are refused, and only default-shared or session-granted slots are usable.
   * Multipart files require field and may include object-body form fields; raw/array body and mixed encoding modes are refused. Base64/data_url files require exact placeholder tokens present in the serialized body; mime defaults to sniffed/extension type. extract_base64_path accepts a JSON dot/index path of at most 4096 bytes and 100 steps and requires output_path; it replaces the saved value in returned metadata with [saved to output_path]. Missing/invalid paths, invalid base64 and oversized JSON fail closed. Caller session_key never grants HTTP authority or selects another conversation.
   * @wireDesc Opted-in writable leads only. URL or domain+path. Managed auth and bounded files. See ws/doc.
   * @returnsGo mcp.curlToolResponse
   * @tier 2
   * @brief Send HTTP with live lead access, managed credentials and bounded media files.
   * @additionalProperties false
   */
  function curl(args: {
    /** Caller role key. */
    session_key?: string;
    /** HTTP(S); or domain+path. */
    url?: string;
    /** HTTPS host or openrouter alias. */
    domain?: string;
    /** Verbatim domain path. */
    path?: string;
    /** Default GET. */
    method?: string;
    /** No managed Authorization. */
    headers?: Record<string, string>;
    /** UTF-8 or JSON. */
    body?: string | Record<string, unknown> | unknown[];
    /** 100 MiB raw; see ws/doc. */
    files?: { path: string; as: "multipart" | "data_url" | "base64"; field?: string; mime?: string; placeholder?: string }[];
    /** Atomic raw/decoded file. */
    output_path?: string;
    /** JSON path; needs output_path. */
    extract_base64_path?: string;
    /** Auth slot when ambiguous. */
    slot?: string;
    /**
     * Seconds; 0/default 30.
     * @minimum 0
     * @maximum 300
     */
    timeout_sec?: number;
  }): Record<string, unknown>;
}
