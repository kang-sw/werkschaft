declare namespace ws {
  namespace http_auth {
    /**
     * Top-level leads only. Ask the owner to register an HTTP auth credential for ws/curl without blocking. Send only a non-secret recipe: target_url, slot, auth_method and an owner-facing reason, plus optional alias, field, prefix, token_endpoint and visibility; target_slot_id asks to change that stored slot, whose name stays fixed. Never send a key, token, password, client ID or scope: the owner enters secrets and owner-only settings in the dashboard, and a field that looks like a secret is refused by name without echoing it. Interactive sign-in starts from Settings and cannot be proposed. Curl access is not required. Returns request_id with status pending at once; an identical pending request returns its existing request_id. Mail later brings request_id, status, domain, slot and the auth_method the owner actually saved.
     * @wireDesc Top-level leads only. Propose a non-secret HTTP auth recipe; the owner enters the secret. Returns pending; the outcome arrives by mail. See ws/doc.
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
