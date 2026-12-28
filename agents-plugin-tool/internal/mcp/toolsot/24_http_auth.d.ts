declare namespace ws {
  namespace http_auth {
    /**
     * Top-level leads only. Propose a non-secret recipe for non-interactive ws/curl authentication on any target allowed by HTTP auth policy, including services beyond GitHub and GitLab. Send only target_url, slot, auth_method and an owner-facing reason, plus optional alias, field, prefix, token_endpoint and visibility. Use target_slot_id to change an existing slot without renaming it. Never send a key, token, password, client ID or scope. The owner supplies these in the dashboard. Secret-like values are refused without echoing them. Interactive sign-in cannot be proposed. The owner starts GitHub Device or GitLab PKCE in Dashboard Settings when configured. Returns request_id with status pending at once. An identical pending request reuses that ID. Mail later brings request_id, status, domain, slot and the auth_method the owner actually saved.
     * @wireDesc Top-level leads only. Propose non-secret auth recipe; owner enters secret. Returns pending; outcome by mail. See ws/doc.
     * @tier 2
     * @brief Ask the owner to register an HTTP auth secret. Top-level leads only.
     * @additionalProperties false
     */
    function request_secret(args: {
      /**
       * Caller's top-level lead session key.
       */
      session_key: string;
      /**
       * HTTP(S) URL scope: host and optional path prefix the credential applies to.
       */
      target_url: string;
      /**
       * Slot name: 1-64 lowercase letters, digits, '.', '_' or '-'.
       */
      slot: string;
      /**
       * Optional one-label host alias.
       */
      alias?: string;
      /**
       * Stored slot ID (slt_...) to change.
       */
      target_slot_id?: string;
      /**
       * Suggested method; the owner may override it.
       */
      auth_method: "bearer" | "header" | "basic" | "query" | "oauth2_client_credentials";
      /**
       * Header or query parameter name for header/query.
       */
      field?: string;
      /**
       * Header value prefix for header.
       */
      prefix?: string;
      /**
       * Token URL; required for oauth2_client_credentials.
       */
      token_endpoint?: string;
      /**
       * Suggested visibility; defaults to explicit-grant.
       */
      visibility?: "default-shared" | "explicit-grant";
      /**
       * Owner-facing reason (required).
       */
      reason: string;
    }): { request_id: string; status: string; notice: string };
  }
}
