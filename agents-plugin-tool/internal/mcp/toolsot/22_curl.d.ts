declare namespace ws {
  /**
   * Send a structured HTTP request through the daemon for an opted-in, writable top-level lead. Access is checked live; child, companion and read-only sessions are refused. Choose url OR domain+path. Only http/https are supported; domain+path defaults to https. The openrouter alias maps to openrouter.ai without rewriting path. Exact managed HTTPS hosts receive daemon-owned credentials; caller Authorization is refused and managed redirects are returned without following. Unmanaged redirects are validated at every hop. Only the daemon's own loopback/unspecified-address port is blocked; other local and LAN services are allowed. Files obey the live workspace/granted boundary and secret-file denials; multiply-linked files are refused. Raw file inputs total at most 100 MiB. Encoded request bodies are capped at 140 MiB to bound repeated-placeholder amplification; placeholder tokens total at most 64 KiB. Inline UTF-8 responses are capped at 256 KiB; binary responses need output_path. Downloads atomically overwrite authorized output_path, capped at 100 MiB; partial files are removed on failure. Extraction reads at most 140 MiB media JSON, with nesting at most 100 and 262144 structural tokens; decoded bytes are capped at 100 MiB. Audit records contain sanitized metadata only. Returns structured JSON on direct calls and an object in ws/do; failures retain available response metadata and an error string. ws/do uses its shorter remaining budget.
   * @returnsGo mcp.curlToolResponse
   * @tier 2
   * @brief Send HTTP with live lead access, managed credentials and bounded media files.
   * @additionalProperties false
   */
  function curl(args: {
    /** Optional caller role key; never grants HTTP authority or selects another conversation. */
    session_key?: string;
    /** Absolute HTTP(S) URL; mutually exclusive with domain and path. */
    url?: string;
    /** Host or managed alias openrouter; requires path. Defaults to HTTPS. */
    domain?: string;
    /** Request path used verbatim with domain; no implicit API path rewriting. */
    path?: string;
    /** HTTP method, default GET. */
    method?: string;
    /** String header values. Caller Authorization on managed domains is refused. */
    headers?: Record<string, string>;
    /** Raw UTF-8 string, or JSON object/array (default Content-Type application/json). */
    body?: string | Record<string, unknown> | unknown[];
    /** Multipart requires field and optional object-body form fields; rejects raw/array body and mixed modes. Base64/data_url require exact placeholders present in serialized body; MIME defaults to sniffed/extension type. */
    files?: { path: string; as: "multipart" | "data_url" | "base64"; field?: string; mime?: string; placeholder?: string }[];
    /** Save raw response bytes atomically, or decoded media when extract_base64_path is present. */
    output_path?: string;
    /** JSON dot/index path (at most 4096 bytes and 100 steps); requires output_path. Decodes base64/data URL to disk, replacing the value in returned metadata with [saved to output_path]. Invalid/missing paths, invalid base64 and oversized JSON fail closed. */
    extract_base64_path?: string;
    /**
     * Request timeout in seconds, default 30; at most 300. Zero uses the default.
     * @minimum 0
     * @maximum 300
     */
    timeout_sec?: number;
  }): Record<string, unknown>;
}
