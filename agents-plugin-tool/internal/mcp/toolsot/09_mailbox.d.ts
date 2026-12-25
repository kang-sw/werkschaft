// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace mailbox {
    /**
     * Send to a slug@scope inbox or id:<reply-id> from recv or lookup_peers (nonblocking). Opens your mailbox.recv reply channel. Steers running children when supported and wakes idle children. Top-level leads prepend a peer-lead authority note. An array in to or nonempty cc/bcc sends one copy per address (To before CC before BCC). A group ID and public count precede the original content after any note. mailbox.recipients shows To/CC only. Inspect failed for partial delivery. If all deliveries fail, even JSON mode returns a tool error. Remote sends attach local files (from the worktree, session inbox, review/report/prompt artifact folders, or an existing outbox/ folder in the session scratchpad) with <ws:attach path="..." name="..."/>; held transfers return optional transfer_id and transfer_status fields.
     * @returnShape { to: string; sent_at: string; your_reply_id: string; stamp: string; stamp_value: string; redirected_to?: string; transfer_id?: string; transfer_status?: string } | { to: string[]; cc: string[]; bcc: string[]; sent_at: string; your_reply_id: string; delivered: { address: string; role: string; stamp?: string; stamp_value?: string; redirected_to?: string; transfer_id?: string; transfer_status?: string; error?: string }[]; failed: { address: string; role: string; stamp?: string; stamp_value?: string; redirected_to?: string; transfer_id?: string; transfer_status?: string; error?: string }[] }
     * @catalogReturn { to: string; your_reply_id: string; stamp: string; stamp_value: string } | { to: string[]; your_reply_id: string; delivered: unknown[]; failed: unknown[] }
     * @tier 1
     * @brief Send to slug@scope or id:<reply-id>. Wake idle children or steer if supported.
     */
    function send(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * At least one slug@machine, slug@worktree, slug@clone or id:<reply-id> from recv or lookup_peers.
       */
      to: string | Array<string>;
      /**
       * Nonblank body.
       */
      content: string;
      /**
       * Hidden from all copies.
       */
      bcc?: Array<string>;
      /**
       * Public copy recipients.
       */
      cc?: Array<string>;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace mailbox {
    /**
     * Drain all unread mail (nonblocking). Includes the reply channel opened by send or self-lookup and any WS_MAILBOX or WS_MAILBOX_AUTO inbox you currently own. Reply via mailbox.send to the sender slug when reachable or the supplied id:<reply-id>. If one queue fails, mail from the other can still be returned. Empty JSON is [].
     * @returnsGo wsmailbox.Envelope[]
     * @catalogReturn auto
     * @tier 1
     * @brief Drain queued mail now. Sending opens an id: reply address.
     */
    function recv(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>[];
  }
}

declare namespace ws {
  namespace mailbox {
    /**
     * List registered peers, correspondents and self. Self is the active WS_MAILBOX identity or your reply ID (opens the channel). Lists up to 20 named peers by last_seen. Mail queues for offline names until they return. Offline auto-names are omitted and simultaneous conflicts flagged. Up to 20 recent correspondents by last_exchange survive compaction.
     * @returnShape { self: { address?: string; auto?: boolean; conflict?: boolean; reply_id?: string }; peers: { address: string; harness?: string; cwd?: string; started_at?: string; last_seen: string; conflict?: boolean }[] | null; correspondents: { relation?: string; address: string; last_exchange: string; harness?: string; cwd?: string }[]; remote_mesh?: { address: string; host_label: string; session_label: string; }[] }
     * @tier 2
     * @brief Find scoped inboxes, cross-scope correspondents and your own address.
     */
    function lookup_peers(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      scope: "machine" | "worktree" | "clone";
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace mailbox {
    /**
     * Find dashboard mailbox destinations without opening a reply channel (read-only). Leads see listed root sessions across workspace worktrees. Status is running, idle or stopped. Children see their parent and direct siblings. Excludes self, closed, hidden and unlisted peers. Child rows distinguish parent from sibling. Use mailbox.send with the id:<reply-id> destination.
     * @returnsGo wsdashboard.SessionPeer[]
     * @tier 2
     * @brief Find dashboard mailbox destinations without opening a reply channel.
     */
    function workspace_peers(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>[];
  }
}

declare namespace ws {
  namespace mailbox {
    /**
     * Browse this session's mailbox history without consuming messages (read-only). Filter by counterparty, direction or date. Keeps up to 100 sent and received messages in memory, newest first. Titles use the first sender line truncated at 120 characters.
     * @returnsGo mcp.mailboxHistoryOut[]
     * @catalogReturn auto
     * @tier 1
     * @brief Browse up to 100 sent or received messages newest first without consuming mail.
     */
    function history(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Include full body (default false).
       */
      body?: boolean;
      /**
       * Defaults to all.
       */
      direction?: "recv" | "sent" | "all";
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Page size. Missing or nonpositive uses 10.
       */
      limit?: int;
      /**
       * Skip this many matches (nonnegative, default 0).
       */
      offset?: int;
      /**
       * Filter by counterparty substring (case-insensitive).
       */
      peer?: string;
      /**
       * Filter at or after RFC3339 or YYYY-MM-DD (UTC).
       */
      since?: string;
    }): Record<string, unknown>[];
  }
}

declare namespace ws {
  namespace mailbox {
    /**
     * Read a verbatim message body and metadata from this session's in-memory history (read-only).
     * @returnsGo mcp.mailboxReadOut
     * @catalogReturn auto
     * @tier 1
     * @brief Read a full message and metadata by ID or unique prefix without consuming it.
     */
    function read(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Message ID or unique prefix from mailbox.history or restore.
       */
      id: string;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace mailbox {
    /**
     * List the public audience of group mail as its sender or a recipient (read-only). Shows To and CC with labels when known. Groups expire and are lost on daemon restart. Unknown, expired or foreign IDs all yield "group not found or no longer kept".
     * @returnShape { id: string; sender: { address: string; label?: string }; sent_at: string; to: { address: string; label?: string }[]; cc: { address: string; label?: string }[] }
     * @catalogReturn { id: string; sender: Record<string, unknown>; sent_at: string; to: unknown[]; cc: unknown[] }
     * @tier 1
     * @brief Read a group's public audience. BCC stays private.
     */
    function recipients(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * From the group mail <id> line, e.g. g-0123456789abcdef-7.
       */
      id: string;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

