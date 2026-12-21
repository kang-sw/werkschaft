// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace conv {
    /**
     * Hosted leads need a history host and history opt-in. Open top-level companion-work guests can read listed sessions without opting in. Metadata only. Rows show hosted, board, open asks and focus flags, plus mailbox.send addresses (id:reply-id) for active hosted sessions.
     * @returnsGo wsdashboard.ConvSessionsResponse
     * @tier 2
     * @brief List dashboard session metadata and available mailbox addresses without message bodies.
     */
    function sessions(args: {
      /**
       * "json" for structured output.
       * @wireOmit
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
       * @wireOmit
       */
      session_key?: string;
      /**
       * Inclusive lower bound on last activity (RFC3339 or YYYY-MM-DD UTC).
       */
      since?: string;
      /**
       * Defaults to "all".
       */
      status?: "active" | "archived" | "closed" | "all";
      /**
       * Inclusive upper bound on last activity (RFC3339 or YYYY-MM-DD UTC).
       */
      until?: string;
      /**
       * Workspace path or "all". Defaults to current, or "all" for companion-work.
       */
      workspace?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * Hosted leads need a history host and history opt-in. Open top-level companion-work guests can read listed sessions without opting in. Search conversation display rings across workspaces with workspace="all".
     * @returnsGo wsdashboard.ConvSearchResponse
     * @tier 2
     * @brief Find words or quoted phrases in conversation display rings with FTS5.
     */
    function search(args: {
      /**
       * Words or quoted phrases.
       */
      query: string;
      /**
       * "json" for structured output.
       * @wireOmit
       */
      format?: string;
      /**
       * Entry kinds, e.g. user, reply, mail, tools or command.
       * @wireOmit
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
       * Restrict to one session reply-id.
       * @wireOmit
       */
      session_id?: string;
      /**
       * Your ws session key.
       * @wireOmit
       */
      session_key?: string;
      /**
       * Inclusive start (RFC3339 or YYYY-MM-DD UTC).
       */
      since?: string;
      /**
       * Characters per hit. Default 200, max 500.
       */
      snippet_chars?: int;
      /**
       * Defaults to "all".
       */
      status?: "active" | "archived" | "closed" | "all";
      /**
       * Inclusive end (RFC3339 or YYYY-MM-DD UTC).
       */
      until?: string;
      /**
       * Workspace path or "all". Defaults to current, or "all" for companion-work.
       */
      workspace?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * Hosted leads need a history host and history opt-in. Open top-level companion-work and mini-assistant guests can read listed sessions without opting in. Mini-assistants can only use conv.history, conv.read, conv.board and conv.workspace in this group. Lists one session's conversation ring entries in time order with IDs, timestamps, kinds, previews, byte sizes and truncation flags, without full bodies.
     * @returnsGo wsdashboard.ConvHistoryResponse
     * @tier 2
     * @brief Preview a session's conversation ring entries in time order with byte counts, no full bodies.
     */
    function history(args: {
      /**
       * Target session reply-id.
       */
      session_id: string;
      /**
       * Strictly after this entry_id.
       */
      after?: string;
      /**
       * Strictly before this entry_id.
       */
      before?: string;
      /**
       * "json" for structured output.
       * @wireOmit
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
       * @wireOmit
       */
      session_key?: string;
      /**
       * Inclusive start (RFC3339 or YYYY-MM-DD UTC).
       */
      since?: string;
      /**
       * Max preview chars per entry. Default 160; max 400.
       */
      snippet_chars?: int;
      /**
       * Inclusive end (RFC3339 or YYYY-MM-DD UTC).
       */
      until?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * Hosted leads need a history host and history opt-in. Open top-level companion-work and mini-assistant guests can read listed sessions without opting in. Use entry_id to page through a ring entry's display text by byte or around_entry_id for a window. Prose is verbatim. Entry IDs accept unique prefixes.
     * @returnsGo wsdashboard.ConvReadResponse
     * @tier 2
     * @brief Read an entry's display text by byte range or window. Guests omit tool and mail text by default.
     */
    function read(args: {
      /**
       * Target session reply-id.
       */
      session_id: string;
      /**
       * Window center. Excludes entry_id.
       */
      around_entry_id?: string;
      /**
       * Start byte for entry_id. Default 0.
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
       * Single entry. Excludes around_entry_id.
       */
      entry_id?: string;
      /**
       * "json" for structured output.
       * @wireOmit
       */
      format?: string;
      /**
       * Keep mail and wake bodies. Guest default false.
       */
      include_mail_content?: boolean;
      /**
       * Keep full tool arguments and command output. Guest default false.
       */
      include_tool_output?: boolean;
      /**
       * Max UTF-8 bytes returned. Default 16384; max 65536.
       */
      max_bytes?: int;
      /**
       * Your ws session key.
       * @wireOmit
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace conv {
    /**
     * Requires a hosted lead and a history host. History opt-in applies even to companion-work. Highlight a session in the dashboard rail with an optional message jump badge. Revival is limited to archived or non-pruned closed top-level leads.
     * @returnsGo wsdashboard.ConvRevealResponse
     * @tier 2
     * @brief Highlight a session in the rail, optionally jumping to a message or reviving a lead.
     */
    function reveal(args: {
      /**
       * Target session reply-id.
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
     * Only open top-level hosted companion-work and mini-assistant leads with a peek host can inspect listed sessions. Read topics, panels, log and open asks without writing or answering. Contact the session via mailbox.send. Mini-assistants may message only their owning lead.
     * @returnsGo wsdashboard.ConvBoardResponse
     * @tier 2
     * @brief Inspect a listed session's board and open asks without changing them.
     */
    function board(args: {
      /**
       * Listed session reply-id (session_id from conv.sessions when available).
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
     * Only open top-level hosted companion-work and mini-assistant leads with a peek host can inspect listed sessions. Returns ready and todo tickets plus Git branch, status and recent commits. A plain folder reports plain. Leaves files unchanged.
     * @returnsGo mcp.convWorkspacePeek
     * @tier 2
     * @brief Inspect a listed workspace's tickets and Git or plain-folder status without writing.
     */
    function workspace(args: {
      /**
       * Listed session reply-id (session_id from conv.sessions when available).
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
       * Open top-level hosted leads need a chat host and service, session access to the plugin and owner opt-in for the conversation. Returns untrusted XML with plugin capabilities, limits and matching conversations.
       * @tier 2
       * @brief List opted-in external conversations and plugin capabilities as untrusted XML.
       * @additionalProperties false
       * @requiredNil
       */
      function list_conversations(args: {
        kind?: "channel_public" | "channel_private" | "dm" | "mpim" | "mail_folder" | "feed";
        plugin_id?: string;
        /**
         * Your ws session key.
         */
        session_key?: string;
        workspace_id?: string;
      }): string;
    }
  }
}

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * Open top-level hosted leads need a chat host and service, session access to the plugin and owner opt-in for the conversation. Returns untrusted XML. The latest page comes first, with messages in chronological order within each page.
       * @tier 2
       * @brief Read cached external messages as untrusted XML. Backfill is opt-in.
       * @additionalProperties false
       */
      function get_messages(args: {
        plugin_id: string;
        workspace_id: string;
        conv_id: string;
        /**
         * Default false. If enabled, wait for a running sync_backfill adapter to fetch older history before reading the cache. May add latency and populate the cache.
         */
        backfill?: boolean;
        /**
         * Pass the decoded next_cursor XML attribute unchanged for older messages. Keep backfill enabled to continue adapter history.
         */
        cursor?: string;
        /**
         * Positive page size. Default 50, capped at 200.
         */
        limit?: int;
        /**
         * Your ws session key.
         */
        session_key?: string;
        /**
         * Include the root and its replies. Omit for top-level messages and broadcast replies.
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
       * Open top-level hosted leads need a chat host and service, session access to the plugin and owner opt-in for the conversation. Returns untrusted XML hits. Local results may include next_cursor, but search accepts no cursor input.
       * @tier 2
       * @brief Search allowed external conversations locally or opt into remote search. Hits are untrusted.
       * @additionalProperties false
       */
      function search(args: {
        /**
         * Nonblank search text. Uses local full-text search by default.
         */
        query: string;
        /**
         * Requires plugin_id and workspace_id.
         */
        conv_id?: string;
        /**
         * Positive hit count. Default 50, capped at 200 overall and 100 per remote adapter.
         */
        limit?: int;
        plugin_id?: string;
        /**
         * Send the query to running search_remote adapters and wait for results instead of searching the cache. May be slower and return partial results. No remote cursor.
         */
        remote?: boolean;
        /**
         * Your ws session key.
         */
        session_key?: string;
        workspace_id?: string;
      }): string;
    }
  }
}

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * Open top-level hosted leads need a chat host and service, session access to the plugin, a running adapter and owner opt-in for the conversation. Saves a draft or approval request without sending.
       * @returnShape { proposal_id: string; mode: string; status: string; draft_id?: string }
       * @tier 2
       * @brief Propose an external message for human review. Defaults to draft and never sends.
       * @additionalProperties false
       */
      function propose_message(args: {
        plugin_id: string;
        workspace_id: string;
        conv_id: string;
        /**
         * Nonblank, within adapter max_text_bytes. The UI renders a Markdown subset with safe links, emphasis, inline and fenced code, headings, lists and quotes. Raw HTML displays as text. Bounded wsext tags render rich content, including mentions by user and label, independent of offsets.
         * @wireOmit
         */
        text_md: string;
        /**
         * User references requiring adapter mentions support.
         * @itemDescription One mentioned user.
         * @itemAdditionalProperties false
         */
        mentions?: Array<{
          /**
           * Nonblank external user ID.
           */
          ext_user_id: string;
          /**
           * Optional user label.
           */
          display_name?: string;
          /**
           * Nonnegative integer stored and passed through. Text unit unspecified.
           */
          offset?: int;
        }>;
        /**
         * Default draft. Approval must be enabled for this conversation.
         */
        mode?: "draft" | "approval";
        /**
         * Optional mail headers for a mail_folder target. Creates a session-linked local mail draft (the receipt then also carries draft_id, with proposal_id as its stable alias, mode manual and status pending) instead of a chat proposal. Ignored for non-mail targets, which keep the legacy chat proposal behavior and never persist mail_meta.
         */
        mail_meta?: { subject?: string; to?: string[]; cc?: string[]; bcc?: string[]; in_reply_to?: string; reply_thread_id?: string };
        /**
         * Mail-only tab posture for the linked draft: requested opens and focuses its tab, background opens a quiet tab with a notice dot. Ignored for non-mail targets.
         */
        focus_mode?: "requested" | "background";
        /**
         * Quoted reply target. Requires quoted_replies.
         * @wireOmit
         */
        reply_to_ext_msg_id?: string;
        /**
         * Your ws session key.
         * @wireOmit
         */
        session_key?: string;
        /**
         * Broadcast to the main conversation. Requires thread_root_id and adapter support.
         */
        thread_broadcast?: boolean;
        /**
         * Reply in this thread. Requires threads support.
         * @wireOmit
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
       * Open top-level hosted leads need a chat host and service, session access to the plugin, a running adapter and owner opt-in for the conversation. Saves a reaction for human review without applying it.
       * @returnShape { proposal_id: string; mode: string; status: string }
       * @tier 2
       * @brief Propose adding a reaction for human review. Defaults to draft and never reacts.
       * @additionalProperties false
       */
      function propose_reaction(args: {
        plugin_id: string;
        workspace_id: string;
        conv_id: string;
        /**
         * Committed target message ID. Pending IDs are invalid.
         */
        ext_msg_id: string;
        /**
         * Use a reaction supported by the adapter.
         */
        emoji: string;
        /**
         * Default draft. Approval must be enabled for this conversation.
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

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * Open top-level hosted leads only, scoped to drafts linked to the caller's own session. Lists metadata summaries for local mail drafts linked to this session; unlinked and other sessions' drafts are invisible. plugin_id and workspace_id are independent optional filters. Fails closed when access is revoked.
       * @returnShape { drafts: { draft_id: string; plugin_id: string; workspace_ext_id: string; revision: number; origin: string; tab_open: boolean; has_notice_dot: boolean; reply_thread_id?: string; in_reply_to?: string; source_conversation_ext_id?: string; subject: string; to_count: number; cc_count: number; bcc_count: number; attachment_count: number; has_pending_ai: boolean; recipient_changed?: boolean; human_edited: boolean; ai_edited: boolean; updated_at: string }[] }
       * @tier 2
       * @brief List this session's linked mail drafts (metadata).
       * @additionalProperties false
       * @requiredNil
       */
      function list_linked_mail_drafts(args: {
        plugin_id?: string;
        /**
         * Your ws session key.
         */
        session_key?: string;
        workspace_id?: string;
      }): Record<string, unknown>;
    }
  }
}

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * Open top-level hosted leads only, scoped to drafts linked to the caller's own session. Returns the full draft (headers, body, revision) only while it stays linked to this session and every referenced source folder still allows agent reads. All failures are indistinguishable.
       * @returnShape { draft_id: string; plugin_id: string; workspace_ext_id: string; revision: number; origin: string; tab_open: boolean; has_notice_dot: boolean; reply_thread_id?: string; in_reply_to?: string; source_conversation_ext_id?: string; to: string[]; cc: string[]; bcc: string[]; subject: string; body: string; attachments: { sha256?: string; filename?: string; mime?: string; size_bytes?: number; external_link?: boolean; url?: string }[]; has_pending_ai: boolean; recipient_changed?: boolean; human_edited: boolean; ai_edited: boolean; created_at: string; updated_at: string }
       * @tier 2
       * @brief Read a linked mail draft by draft_id.
       * @additionalProperties false
       */
      function get_linked_mail_draft(args: {
        /**
         * Local mail draft ID, as returned by propose_message draft_id or list_linked_mail_drafts.
         */
        draft_id: string;
        /**
         * Your ws session key.
         */
        session_key?: string;
      }): Record<string, unknown>;
    }
  }
}

declare namespace ws {
  namespace ext {
    namespace chat {
      /**
       * Open top-level hosted leads only, scoped to drafts linked to the caller's own session. Proposes an AI edit checked against expected_revision: an untouched draft is filled immediately, a human-edited draft gains a pending diff for owner review. A stale revision fails with a structured conflict carrying the current revision and never overwrites human edits. Never sends mail.
       * @returnShape { draft: { draft_id: string; plugin_id: string; workspace_ext_id: string; revision: number; origin: string; tab_open: boolean; has_notice_dot: boolean; reply_thread_id?: string; in_reply_to?: string; source_conversation_ext_id?: string; to: string[]; cc: string[]; bcc: string[]; subject: string; body: string; attachments: { sha256?: string; filename?: string; mime?: string; size_bytes?: number; external_link?: boolean; url?: string }[]; has_pending_ai: boolean; recipient_changed?: boolean; human_edited: boolean; ai_edited: boolean; created_at: string; updated_at: string }; direct_fill: boolean }
       * @tier 2
       * @brief Propose a revision-checked edit to a linked mail draft.
       * @additionalProperties false
       */
      function propose_mail_draft_edit(args: {
        /**
         * Local mail draft ID, as returned by propose_message draft_id or list_linked_mail_drafts.
         */
        draft_id: string;
        /**
         * Draft revision this edit was computed against, from get_linked_mail_draft or list_linked_mail_drafts. Required; stale values conflict.
         */
        expected_revision: int;
        /**
         * Optional short summary of the proposed edit, shown with the pending diff.
         */
        summary?: string;
        /**
         * Proposed subject. Omit to leave unchanged; empty string clears it.
         */
        subject?: string;
        /**
         * Proposed recipients. Omit to leave unchanged; empty array clears the list.
         */
        to?: string[];
        cc?: string[];
        bcc?: string[];
        /**
         * Proposed body. Omit to leave unchanged; empty string clears it.
         */
        body?: string;
        /**
         * Your ws session key.
         * @wireOmit
         */
        session_key?: string;
      }): Record<string, unknown>;
    }
  }
}

