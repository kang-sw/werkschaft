// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace mailbox {
    /**
     * Send a message to another harness session by stable address, without blocking. An address is "slug@scope" (scope machine, worktree, or clone) for a named inbox, or "id:" plus a reply-id that mailbox.recv or mailbox.lookup_peers surfaced. Any send, even with no mailbox identity of your own, opens your reply-id return channel, so replies reach your mailbox.recv. A top-level lead's sends open with a note line saying a peer lead, not the receiver's worker, sent it. With an array to, cc, or bcc, each recipient gets its own copy whose body, after any note line, opens with a generated group line (its id and public recipient count; mailbox.recipients lists To and CC, never BCC), then your content unchanged; the receipt lists delivered and failed recipients. Remote sends attach local files with <ws:attach path="..." name="..."/>; held transfers return optional transfer_id and transfer_status fields.
     * @returnShape { to: string; sent_at: string; your_reply_id: string; stamp: string; stamp_value: string; transfer_id?: string; transfer_status?: string } | { to: string[]; cc: string[]; bcc: string[]; sent_at: string; your_reply_id: string; delivered: { address: string; role: string; stamp?: string; stamp_value?: string; transfer_id?: string; transfer_status?: string; error?: string }[]; failed: { address: string; role: string; stamp?: string; stamp_value?: string; transfer_id?: string; transfer_status?: string; error?: string }[] }
     * @tier 1
     * @brief Send mail to stable or id: addresses; steers running children when supported and wakes idle children.
     */
    function send(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Recipient address, or an array of them.
       */
      to: string | Array<string>;
      /**
       * Message body.
       */
      content: string;
      /**
       * Hidden recipients: no copy names them.
       */
      bcc?: Array<string>;
      /**
       * Public copy recipients: every copy names them.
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
     * Drain and return every unread message addressed to the caller: both this session's own reply-id queue (always, once opened by a prior mailbox.send or self-lookup) and, when this session currently holds the owner binding for the process's active WS_MAILBOX/WS_MAILBOX_AUTO named inbox, that inbox's queue too. Each returned message carries the sender's return handle (its own slug when reachable, otherwise an id:<reply-id>) to reply to with mailbox.send. Non-blocking: returns immediately, empty when there is nothing unread.
     * @returnsGo wsmailbox.Envelope[] | null
     * @tier 1
     * @brief Drain this session's queued mail. Sending also opens an id: return address.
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
     * List registered peers in one scope, this session's correspondents across scopes, and self. Self is the active WS_MAILBOX identity or the session reply-id (opening its return channel). Peers are up to 20 named inboxes by last_seen, including offline ones (mail to them queues until a session with that name returns); offline auto-minted names are omitted and simultaneous name conflicts marked. Correspondents are up to 20 by last_exchange, with harness/cwd when known; this list survives compaction.
     * @returnShape { self: { address?: string; auto?: boolean; conflict?: boolean; reply_id?: string }; peers: { address: string; harness?: string; cwd?: string; started_at?: string; last_seen: string; conflict?: boolean }[] | null; correspondents: { relation?: string; address: string; last_exchange: string; harness?: string; cwd?: string }[]; remote_mesh?: { address: string; host_label: string; session_label: string; }[] }
     * @tier 2
     * @brief List registered peers in one scope, this session's correspondents across scopes, and self.
     */
    function lookup_peers(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Which scope to list: "machine", "worktree", or "clone".
       */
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
     * Discover mailbox destinations from the dashboard daemon. Leads see listed root sessions in their workspace across worktrees; child agents see their parent and direct siblings. Excludes self and closed, hidden or unlisted peers. Rows contain mailbox (id:<reply-id>), label, worktree, branch, harness and status (running/idle/stopped); child results also contain role (parent/sibling). Read-only; does not open a reply channel. Use mailbox.send to message a destination.
     * @returnsGo wsdashboard.SessionPeer[]
     * @tier 2
     * @brief Discover mailbox destinations from the dashboard daemon.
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
     * Read-only: list recent messages this session (its session key) sent or received via mailbox.send/recv (up to 100 kept in RAM, newest first) without consuming anything. Returns id, direction (recv/sent), counterparty, time, and title (first sender line, cut at 120 chars). Optional direction, peer, since, offset, and limit (default 10) filters apply.
     * @returnsGo mcp.mailboxHistoryOut[]
     * @tier 1
     * @brief List up to 100 recent sent or received messages, newest first; does not consume mail.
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
       * Filter: "recv", "sent", or "all" (default).
       */
      direction?: "recv" | "sent" | "all";
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Max entries (default 10; <1 uses default).
       */
      limit?: int;
      /**
       * Skip first N matching entries (default 0).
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
     * Read-only: read one message's full verbatim body and metadata from this session's in-memory mailbox history by exact id or unambiguous id prefix (without consuming or mutating state).
     * @returnsGo mcp.mailboxReadOut
     * @tier 1
     * @brief Read a message's full body and metadata by exact id or unambiguous prefix; does not consume mail.
     */
    function read(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Message id (full or unambiguous prefix) from mailbox.history or restore.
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
     * Read-only: list the public audience of a group mail. A copy of a mail sent to several recipients opens with a "group mail <id>" line; pass that id. Returns the sender, the sent time, and the To and CC addresses, each with a display label when known; BCC recipients are never listed. Only the sender and the mail's own recipients can read a group. Groups are kept in memory for a bounded window and lost when the daemon restarts; an unknown, expired, or foreign id answers "group not found or no longer kept".
     * @returnShape { id: string; sender: { address: string; label?: string }; sent_at: string; to: { address: string; label?: string }[]; cc: { address: string; label?: string }[] }
     * @tier 1
     * @brief Read a group mail's public audience; hidden recipients stay private.
     */
    function recipients(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Group id from the mail's group line, such as g-0123456789abcdef-7.
       */
      id: string;
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

