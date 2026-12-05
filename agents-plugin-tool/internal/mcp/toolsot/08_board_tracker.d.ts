// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace whiteboard {
    /**
     * Lead-only. Read the `whiteboard` playbook (ws/playbook.read) before first use; it defines the commands.
     * @tier 0
     * @brief Update the session board using XML panels and questions. Send large view payloads directly.
     */
    function update(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Defined by the whiteboard playbook.
       */
      commands?: string;
    }): string;
  }
}

declare namespace ws {
  namespace whiteboard {
    /**
     * Lead-only, read-only. Read the `whiteboard` playbook (ws/playbook.read) before first use; it defines the payload.
     * @tier 1
     * @brief Read the lead session's board topics, panels, log, and open asks; does not mutate the board.
     */
    function query(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Defined by the whiteboard playbook.
       */
      payload?: object;
      /** Optional flat query fields; when payload is present, payload wins. */
      topic?: string | Array<string>;
      text?: string;
      body?: boolean;
      closed?: boolean;
      entries?: "log" | "panel" | "all";
      since?: string;
      last?: int;
      kind?: "agent" | "system";
      panel?: string;
      entry?: string;
      id?: int;
      ids?: Array<int>;
      status?: string | Array<string>;
      depth?: "topics" | "items" | "summary" | "full";
      fields?: Array<string>;
    }): string;
  }
}

declare namespace ws {
  namespace whiteboard {
    /**
     * Lead-only. Replace your whiteboard with a board zip downloaded from the dashboard board toolbar; the previous board is kept as a backup folder beside it.
     * @tier 2
     * @brief Load saved board content from an allowed path into the lead session's whiteboard; use whiteboard.query to inspect it.
     */
    function load(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * The board zip's path on the host running ws-mcp; a relative path resolves against the session root.
       */
      path: string;
    }): string;
  }
}

declare namespace ws {
  namespace tracker {
    /**
     * For a top-level lead, or a store's support conversation, whose writes go to its own store only. Read the `tracker` playbook (ws/playbook.read) before first use; it defines the commands.
     * @tier 2
     * @brief Apply tracker events to an authorized store; support conversations write only their own store.
     */
    function update(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Defined by the tracker playbook.
       */
      commands?: string;
    }): string;
  }
}

declare namespace ws {
  namespace tracker {
    /**
     * Read-only; for a top-level lead, or a store's support conversation. Read the `tracker` playbook (ws/playbook.read) before first use; it defines the payload.
     * @tier 2
     * @brief Search an authorized tracker store; top-level leads and the store's support conversation only.
     */
    function query(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * "json" for the store's whole view state; text when omitted.
       */
      format?: string;
      /**
       * Defined by the tracker playbook.
       */
      payload?: object;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace wiki {
    /**
     * Read tracker wikis (Markdown or .html) and history; top-level lead or store support only. Use read's commit as wiki.update base. Link: [text](wiki:<name>/<path>). Text by default.
     * @tier 2
     * @brief Search and inspect an authorized tracker store; read-only. Top-level leads and that store's support conversation may query it.
     */
    function query(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Tracker store ID (tracker.query lists them).
       */
      store: string;
      /**
       * list wikis; pages in wiki; read page and commit; search lines (case-insensitive literal); history commits; diff path in to; recovery replaced tips.
       * @enumRef wikiQueryOps
       */
      op: "list" | "pages" | "read" | "search" | "history" | "diff" | "recovery";
      /**
       * Read at this commit instead of the tip.
       */
      commit?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * diff: from commit; defaults to parent of to.
       */
      from?: string;
      /**
       * history (default 30) or search: at most this many results.
       */
      limit?: int;
      /**
       * Page path with / folders (.html for HTML); required by read and diff.
       */
      path?: string;
      /**
       * search: the text to find.
       */
      query?: string;
      /**
       * diff: the commit whose change is shown.
       */
      to?: string;
      /**
       * Wiki name; required by every op but list and recovery.
       */
      wiki?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace wiki {
    /**
     * Save a signed wiki edit (top-level lead or store support). Overlap with saves after base is refused with both texts and tip; others merge. Result gives next base.
     * @tier 2
     * @brief Apply tracker events to an authorized store; support conversations can write only their own store.
     */
    function update(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Tracker store ID.
       */
      store: string;
      /**
       * Wiki name: [a-z0-9][a-z0-9-]*, max 64.
       */
      wiki: string;
      /**
       * Page operation.
       * @enumRef wikiUpdateOps
       */
      op: "write" | "rename" | "delete" | "restore";
      /**
       * Path; .html is sandboxed HTML.
       */
      path: string;
      /**
       * Read or last save commit; required unless new_wiki.
       */
      base?: string;
      /**
       * restore: source commit.
       */
      commit?: string;
      /**
       * write: whole page.
       */
      content?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * write: PNG/JPEG/GIF/WebP; link ![alt](attachment:sha256).
       */
      images?: Array<{
        /**
         * Base64.
         */
        data: string;
        /**
         * Label.
         */
        name?: string;
      }>;
      /**
       * Commit message.
       */
      message?: string;
      /**
       * Create wiki; no base.
       */
      new_wiki?: boolean;
      /**
       * rename: new path; suffix sets kind.
       */
      to?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace tracker {
    /**
     * Show one item of your store as a card in your store's chat; the user can open it. For a store's support conversation only. An item of another store comes back as text, with no card.
     * @tier 2
     * @brief Show one item of your store as a card in your store's chat; the user can open it.
     */
    function show(args: {
      /**
       * Caller's ws session key.
       */
      session_key: string;
      /**
       * The item's ID as tracker.query prints it, such as maya.pc-5.
       */
      item: string;
    }): string;
  }
}

declare namespace ws {
  namespace tracker {
    /**
     * Move the user's tracker view of your store, as the user could: search types a query into the Items search box, which takes the search grammar of tracker.query's q (the tracker playbook spells it out) and lists the current scope's matching items, so find the items with tracker.query q first; focus opens an item's window, at one of its thread's comments when comment is given, scope switches the Items scope, and view switches the Items view mode. For a store's support conversation only. The view moves only while the user has your chat open; on a narrow screen a search, scope, or view switch hides the chat and any later command is lost, so send UI commands as the last step of your reply, with at most one search, scope, or view among them. It never writes and never leaves your store.
     * @tier 2
     * @brief Search, focus, or switch the user's tracker view. Find items with tracker.query before focusing them.
     */
    function ui(args: {
      /**
       * Caller's ws session key.
       */
      session_key: string;
      /**
       * The operation.
       * @enumRef wslive.UIOps
       */
      op: "search" | "focus" | "scope" | "view";
      /**
       * focus only, optional: a comment on that item's thread, its ID as tracker.query prints it among the item's comments.
       */
      comment?: string;
      /**
       * focus only, and required for it: an item of your store, its ID as tracker.query prints it, such as maya.pc-5.
       */
      item?: string;
      /**
       * view only, and required for it. The all scope's tree is list; received and related offer list alone.
       * @enumRef wslive.UIViewModes
       */
      mode?: "list" | "kanban" | "gantt" | "calendar";
      /**
       * search only, and required for it: the search box text, one line, in tracker.query's q grammar.
       */
      query?: string;
      /**
       * scope only, and required for it. given is the set tracker.query's scope calls assigned.
       * @enumRef wslive.UIScopes
       */
      scope?: "mine" | "related" | "received" | "given" | "team" | "all";
    }): string;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Read-only git search over the user's local repositories: log, show, grep, blame, or ls-files. Call it without repo to list the roots it may read (the project roots of the sessions the dashboard saw on this machine in the last 7 days, plus the agent.git_search_roots config knob), then pass one of them, or a directory inside one, as repo. options takes only flags from the command's allowlist, each value attached (--name=value, -n5); a refused flag's answer lists the accepted ones. Read a file's contents with show and a revision such as HEAD:path/to/file.
     * @tier 2
     * @brief Read-only git search over the user's local repositories: log, show, grep, blame, or ls-files.
     */
    function search(args: {
      /**
       * Caller's ws session key.
       */
      session_key: string;
      /**
       * Required with repo.
       * @enumRef gitSearchCommands
       */
      command?: "log" | "show" | "grep" | "blame" | "ls-files";
      /**
       * Flags for the command, each value attached (--max-count=5, -n5, -S<text>, -L10,20). No git global options (-c, -C <dir>, --git-dir, --work-tree).
       */
      options?: Array<string>;
      /**
       * Paths, relative to repo, that limit the command (passed after --). blame takes exactly one.
       */
      paths?: Array<string>;
      /**
       * grep only, and required for it: the pattern, passed as -e <pattern>.
       */
      pattern?: string;
      /**
       * Absolute path of a readable root, or of a directory inside one. Omit it to list the readable roots; the call then does nothing else.
       */
      repo?: string;
      /**
       * Revisions such as HEAD~3, main..topic, or HEAD:path/to/file for show. None may start with -. ls-files takes none; blame at most one.
       */
      revisions?: Array<string>;
    }): string;
  }
}

