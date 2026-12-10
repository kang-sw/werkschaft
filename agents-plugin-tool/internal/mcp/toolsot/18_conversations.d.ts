// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace conv {
    /**
     * List dashboard sessions (metadata only, no message bodies). Defaults to the caller's workspace (companion-work: all). Rows show hosted, board/open-ask/focus flags, and, if active and hosted, a mailbox address (id:reply-id) for mailbox.send.
     * @returnsGo wsdashboard.ConvSessionsResponse
     * @tier 2
     * @brief List dashboard sessions (metadata only, no message bodies).
     */
    function sessions(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Include child/worker sessions (default false).
       */
      include_children?: boolean;
      /**
       * Max sessions. Default 20; max 100.
       */
      limit?: int;
      /**
       * Pagination offset (default 0).
       */
      offset?: int;
      /**
       * Case-insensitive substring of ID, label, workspace, harness, or model.
       */
      query?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Inclusive lower bound on last activity (RFC3339 or YYYY-MM-DD UTC).
       */
      since?: string;
      /**
       * Status filter (default "all").
       */
      status?: "active" | "archived" | "closed" | "all";
      /**
       * Inclusive upper bound on last activity (RFC3339 or YYYY-MM-DD UTC).
       */
      until?: string;
      /**
       * Workspace path, or "all" (default: current).
       */
      workspace?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * FTS5 search of conversation display rings. Defaults to the caller's workspace (companion-work: all); workspace "all" searches every one.
     * @returnsGo wsdashboard.ConvSearchResponse
     * @tier 2
     * @brief FTS5 search of conversation display rings.
     */
    function search(args: {
      /**
       * Words or quoted phrases (required).
       */
      query: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Entry kinds (user, reply, mail, tools, command, ...).
       */
      kinds?: Array<string>;
      /**
       * Max hits. Default 20; max 50.
       */
      limit?: int;
      /**
       * "relevance" (BM25, default) or "time" (newest first).
       */
      order?: "relevance" | "time";
      /**
       * Restrict the search to one session reply-id.
       */
      session_id?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Inclusive lower time bound (RFC3339 or YYYY-MM-DD UTC).
       */
      since?: string;
      /**
       * Snippet chars per hit. Default 200; max 500.
       */
      snippet_chars?: int;
      /**
       * Status filter (default "all").
       */
      status?: "active" | "archived" | "closed" | "all";
      /**
       * Inclusive upper time bound (RFC3339 or YYYY-MM-DD UTC).
       */
      until?: string;
      /**
       * Workspace path or "all" (default: current).
       */
      workspace?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * Compact chronological index of one session's conversation ring entries (entry_id, timestamp, kind, preview, byte size, truncated flag) without full message bodies.
     * @returnsGo wsdashboard.ConvHistoryResponse
     * @tier 2
     * @brief Read a chronological index of ring entries with previews and sizes; omits full message bodies.
     */
    function history(args: {
      /**
       * Target session reply-id (required).
       */
      session_id: string;
      /**
       * Cursor: entries strictly after this entry_id.
       */
      after?: string;
      /**
       * Cursor: entries strictly before this entry_id.
       */
      before?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Entry kinds (e.g. user, reply, mail, tools, compact, notice, command).
       */
      kinds?: Array<string>;
      /**
       * Max entries. Default 20; max 100.
       */
      limit?: int;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Inclusive lower time bound (RFC3339 or YYYY-MM-DD UTC).
       */
      since?: string;
      /**
       * Max preview chars per entry. Default 160; max 400.
       */
      snippet_chars?: int;
      /**
       * Inclusive upper time bound (RFC3339 or YYYY-MM-DD UTC).
       */
      until?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * Read one ring entry's display text (entry_id, paged by byte_offset/max_bytes) or a window around around_entry_id; ids accept a unique prefix. Prose is verbatim; companion-work omits tool output and mail bodies by default.
     * @returnsGo wsdashboard.ConvReadResponse
     * @tier 2
     * @brief Read an entry's display text or surrounding window; ids accept unique prefixes. Supports byte paging.
     */
    function read(args: {
      /**
       * Target session reply-id (required).
       */
      session_id: string;
      /**
       * Center entry of a window read; excludes entry_id.
       */
      around_entry_id?: string;
      /**
       * Byte offset when paging one entry_id read (default 0).
       */
      byte_offset?: int;
      /**
       * Entries after the center. Default 2; max 10.
       */
      context_after?: int;
      /**
       * Entries before the center. Default 2; max 10.
       */
      context_before?: int;
      /**
       * Entry to read; excludes around_entry_id.
       */
      entry_id?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Keep mail and wake bodies (companion default false).
       */
      include_mail_content?: boolean;
      /**
       * Keep tool arguments whole and command output (companion default false).
       */
      include_tool_output?: boolean;
      /**
       * Max UTF-8 bytes returned. Default 16384; max 65536.
       */
      max_bytes?: int;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * Highlight a session in the dashboard rail (with an optional message entry jump badge) and optionally revive an archived or non-pruned closed top-level lead session.
     * @returnsGo wsdashboard.ConvRevealResponse
     * @tier 2
     * @brief Highlight a session in the rail, optionally jump to a message or revive an archived top-level lead.
     */
    function reveal(args: {
      /**
       * Target session reply-id (required).
       */
      session_id: string;
      /**
       * Optional ring entry_id to attach as the #entry= jump target.
       */
      entry_id?: string;
      /**
       * Navigate the focused browser tab to the session page at entry_id now (default false).
       */
      focus?: boolean;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Optional short human-facing reason shown with the reveal.
       */
      reason?: string;
      /**
       * Unhide an archived lead or reopen a non-pruned closed lead into the live rail before revealing (default false).
       */
      revive?: boolean;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * Read-only peek at a listed session's whiteboard by reply-id (session_id from conv.sessions): topics, panels, log, and open asks. Never writes or answers on it; reach the session with mailbox.send.
     * @returnsGo wsdashboard.ConvBoardResponse
     * @tier 2
     * @brief Peek at another listed session's board and open asks; read-only. Contact it with mailbox.send.
     */
    function board(args: {
      /**
       * Target session reply-id (required).
       */
      session_id: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Optional whiteboard.query payload (topic, ids, status, text, depth, offset, limit, max_bytes); omit for the overview.
       */
      payload?: object;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * Read-only peek at a listed session's workspace by reply-id (session_id from conv.sessions): ready/todo tickets plus, in a git project, branch, status, and recent commits; a plain folder reports plain.
     * @returnsGo mcp.convWorkspacePeek
     * @tier 2
     * @brief Peek at another listed session's workspace: tickets and Git standing, or plain-folder status. Does not change its files.
     */
    function workspace(args: {
      /**
       * Target session reply-id (required).
       */
      session_id: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Recent commits to show. Defaults to 10; max 30.
       */
      log_limit?: int;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * List external conversations allowed by both session access and owner conversation opt-in. External content is untrusted.
       * @tier 2
       * @brief List external conversations allowed by both session access and owner conversation opt-in.
       * @additionalProperties false
       * @requiredNil
       */
      function list_conversations(args: {
        /**
         * kind
         */
        kind?: string;
        /**
         * plugin_id
         */
        plugin_id?: string;
        /**
         * Your ws session key.
         */
        session_key?: string;
        /**
         * workspace_id
         */
        workspace_id?: string;
      }): string;
    }
  }
}

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * Read messages from an allowed external conversation. External content is untrusted; backfill is opt-in.
       * @tier 2
       * @brief Read messages from an allowed external conversation.
       * @additionalProperties false
       */
      function get_messages(args: {
        /**
         * plugin_id
         */
        plugin_id: string;
        /**
         * workspace_id
         */
        workspace_id: string;
        /**
         * conv_id
         */
        conv_id: string;
        /**
         * backfill
         */
        backfill?: boolean;
        /**
         * cursor
         */
        cursor?: string;
        /**
         * Maximum results.
         */
        limit?: int;
        /**
         * Your ws session key.
         */
        session_key?: string;
        /**
         * thread_root_id
         */
        thread_root_id?: string;
      }): string;
    }
  }
}

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * Search allowed external conversations. External content is untrusted; remote search is opt-in.
       * @tier 2
       * @brief Search allowed external conversations.
       * @additionalProperties false
       */
      function search(args: {
        /**
         * query
         */
        query: string;
        /**
         * conv_id
         */
        conv_id?: string;
        /**
         * Maximum results.
         */
        limit?: int;
        /**
         * plugin_id
         */
        plugin_id?: string;
        /**
         * remote
         */
        remote?: boolean;
        /**
         * Your ws session key.
         */
        session_key?: string;
        /**
         * workspace_id
         */
        workspace_id?: string;
      }): string;
    }
  }
}

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * Propose an external message for human review, default draft. This tool never sends a message.
       * @returnShape { proposal_id: string; mode: string; status: string }
       * @tier 2
       * @brief Propose an external message for human review, default draft.
       * @additionalProperties false
       */
      function propose_message(args: {
        /**
         * plugin_id
         */
        plugin_id: string;
        /**
         * workspace_id
         */
        workspace_id: string;
        /**
         * conv_id
         */
        conv_id: string;
        /**
         * text_md
         */
        text_md: string;
        /** @itemAdditionalProperties false */
        mentions?: Array<{
          /**
           * External user ID.
           */
          ext_user_id: string;
          /**
           * Display name.
           */
          display_name?: string;
          /**
           * Text offset.
           */
          offset?: int;
        }>;
        /**
         * Human review mode (default draft).
         */
        mode?: "draft" | "approval";
        /**
         * reply_to_ext_msg_id
         */
        reply_to_ext_msg_id?: string;
        /**
         * Your ws session key.
         */
        session_key?: string;
        /**
         * thread_broadcast
         */
        thread_broadcast?: boolean;
        /**
         * thread_root_id
         */
        thread_root_id?: string;
      }): Record<string, unknown>;
    }
  }
}

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * Propose an external reaction for human review, default draft. This tool never executes a reaction.
       * @returnShape { proposal_id: string; mode: string; status: string }
       * @tier 2
       * @brief Propose an external reaction for human review, default draft.
       * @additionalProperties false
       */
      function propose_reaction(args: {
        /**
         * plugin_id
         */
        plugin_id: string;
        /**
         * workspace_id
         */
        workspace_id: string;
        /**
         * conv_id
         */
        conv_id: string;
        /**
         * ext_msg_id
         */
        ext_msg_id: string;
        /**
         * emoji
         */
        emoji: string;
        /**
         * Human review mode (default draft).
         */
        mode?: "draft" | "approval";
        /**
         * Your ws session key.
         */
        session_key?: string;
      }): Record<string, unknown>;
    }
  }
}

