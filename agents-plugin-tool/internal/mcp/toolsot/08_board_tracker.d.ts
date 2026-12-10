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
      /** Topic items default open. */
      status?: string | Array<string>;
      depth?: "topics" | "items" | "summary" | "full";
      fields?: Array<string>;
      /** Item page start; default 0. */
      offset?: int;
      /** Default 20, max 100. */
      limit?: int;
      /** Default 16384 (1024..65536); panel/entry uncapped. */
      max_bytes?: int;
    }): string;
  }
}

declare namespace ws {
  namespace whiteboard {
    /**
     * Top-level lead only. A small read-only explorer reads your board (and files it cites) and answers with an English Summary, exact whiteboard.query commands, and Gaps. Prefer it over whiteboard.query for broad or open-ended sweeps; call whiteboard.query directly for known panel/entry/id fetches. Waits up to wait_sec for the answer, then returns status async with agent_id and the report arrives by mail. A synchronous call blocks a ws/do script; call it directly or pass async: true when batching.
     * @returnShape { status: "completed"; agent_id: string; report: string } | { status: "async"; agent_id: string; note: string } | { status: "failed"; agent_id: string; error: string }
     * @tier 2
     * @brief Sweep the board with a small read-only explorer; prefer over whiteboard.query for broad searches.
     */
    function explore(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * What to find or reconstruct on the board.
       */
      prompt: string;
      /**
       * Optional topic hint.
       */
      topic?: string;
      /**
       * Seconds to wait for an inline answer, 0..60; default 30. 0 acts as async: true.
       */
      wait_sec?: int;
      /**
       * Return status async at once; the report arrives by mail.
       */
      async?: boolean;
      /**
       * "json" for the structured result; text when omitted.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace whiteboard {
    /**
     * Board explorer only. Reads a file whose path your lead's board cites verbatim (topics, panels, log, items, linked tickets) or a file under a cited mockup index.html's directory. Images return image content; other files return UTF-8 text.
     * @tier 1
     * @brief Read a file the lead's board cites; board explorer only.
     */
    function read_referenced(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * The path as the board cites it; relative paths resolve against the lead's worktree root.
       */
      path: string;
      /**
       * Lines to skip; default 0. Resume with next_offset.
       */
      offset?: int;
      /**
       * Byte position within line offset; resume with next_byte_offset.
       */
      byte_offset?: int;
      /**
       * Text bytes per call; default 16384, max 65536 (2000 lines max).
       */
      max_bytes?: int;
      /**
       * "json" for content plus cursor fields; text when omitted.
       */
      format?: string;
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
     * @returnShape { stores: { id: string; label: string; member: string; remote: string | null; hidden?: boolean; sync?: { online: boolean; syncedAt: string | null; upstream: number; unpushed: ({ open: boolean; ts: string; events: (string)[] | null; })[] | null; error?: string; wikiWarnings?: (string)[]; }; today?: { work: (string)[] | null; pending: (string)[] | null; confirms: (string)[] | null; }; error?: string }[]; profiles: { version: number; last: number; profiles: ({ org: string; family: string; given: string; })[] | null; } } | { viewer: { member: string; stream: string; name: string; profile: { org: string; family: string; given: string; } | null; admin: boolean; lead: string | null; followers: (string)[] | null; reach: Record<string, number> | null; isMember: boolean; }; priority: { names: (string)[] | null; default: number; }; attachments: { max_bytes: number; }; labels: ({ id: string; name: string; color: string; })[] | null; orgs: ({ id: string; name: string; head: string; removed: string | null; })[] | null; members: Record<string, { id: string; name: string; profile: { org: string; family: string; given: string; }; avatar: string; leads: (string)[] | null; keys: (string)[] | null; revoked: ({ key: string; by: string; })[] | null; removed: string | null; joined: string | null; admin: boolean; children: (string)[] | null; depth: number | null; role: string; }> | null; admins: (string)[] | null; rolesProblems: (string)[] | null; items: Record<string, { id: string; alias: string; kind: string; title: string; body: string; bodyRev: (string)[] | null; project: string; labels: (string)[] | null; due: string | null; start?: string; priority: number; priorityLevel: number; priorityName: string; parent: string | null; children: (string)[] | null; author: string; ts: string; hidden: boolean; canUnhide?: boolean; edited: { id: string; ts: string; } | null; status: string | null; counted: boolean; rollup: { total: number; counts: Record<string, number> | null; blocked: (string)[] | null; }; lastActivity: string; started: string | null; assignments: (string)[] | null; pending: (string)[] | null; thread: (string)[] | null; concurrent: number; depth: number; chain: (string)[] | null; mentions: (string)[] | null; attachments: ({ oid: string; name: string; size: number; mime: string; })[] | null; refs: (string)[] | null; backrefs: (string)[] | null; open: { id: string; by: string; scope: string; ts: string; } | null; claimable: boolean; requests: (string)[] | null; cc: (string)[] | null; ccSources: Record<string, { personal: boolean; orgs: (string)[] | null; }> | null; orgCC: ({ org: string; added: (string)[] | null; })[] | null; ccExcluded?: (string)[]; }> | null; itemOrder: (string)[] | null; assignments: Record<string, { id: string; item: string; to: string; by: string; sender: string; completion: string; state: string; forced: boolean; status: string; note: string | null; noteBy: string | null; via: string; ts: string; inherited: boolean; ruleLevels: number | null; rule: string | null; ruleRequest: boolean; fallback: boolean; handoffOf: string | null; handoffFrom: string | null; handoffNote: string | null; answerNote: string | null; restored: { id: string; ts: string; } | null; restores: string | null; accepted: { id: string; ts: string; } | null; leadAtAccept: string | null; ended: { id: string; type: string; ts: string; by: string; } | null; depth: number | null; statusOrigin: string | null; statusBy: string | null; lastUpdate: string; stale: boolean; }> | null; requests: Record<string, { id: string; item: string; by: string; assignee: string; assignment: string | null; state: string; note: string | null; answerNote: string | null; ts: string; ended: { id: string; type: string; ts: string; by: string; } | null; }> | null; rules: Record<string, { id: string; item: string; via: string; by: string; root: string; assignRoot: string; org: string | null; includeRoot: boolean; levels: number | null; completion: string; state: string; request: string | null; ended: string | null; ts: string; }> | null; comments: Record<string, { id: string; item: string; author: string; body: string; reply_to: string | null; ts: string; edited: { id: string; ts: string; } | null; hidden: string | null; canUnhide?: boolean; mentions: (string)[] | null; attachments: ({ oid: string; name: string; size: number; mime: string; })[] | null; refs: (string)[] | null; }> | null; events: ({ id: string; alias: string; stream: string; member: string; seq: number; ts: string; type: string; origin: string; payload: unknown; status: string; reason: string | null; ignored: boolean; markers: ({ kind: string; field: string; other: string; otherMember: string | null; winner: string; mine: string | null; theirs: string | null; })[] | null; superseded: ({ field: string; by: string; why: string; })[] | null; thread: string | null; parentThread: string | null; })[] | null; notices: (unknown)[] | null; my: { assignments: (string)[] | null; today: { work: (string)[] | null; pending: (string)[] | null; confirms: (string)[] | null; }; received: { pending: (string)[] | null; answered: (string)[] | null; sent: (string)[] | null; }; given: (string)[] | null; created: (string)[] | null; team: ({ id: string; depth: number; outside: boolean; open: (string)[] | null; pending: (string)[] | null; waiting: (string)[] | null; counts: Record<string, number> | null; load: number; stale: number; overdue: number; fallback: number; last: string | null; })[] | null; requests: { incoming: (string)[] | null; outgoing: (string)[] | null; }; badge: (string)[] | null; related: { cc: (string)[] | null; mentioned: (string)[] | null; closed: (string)[] | null; }; ccNotices: ({ key: string; type: string; item: string; event: string; by: string; to: string | null; status: string | null; ts: string; })[] | null; }; stats: { events: number; commits: number; flagged: number; concurrent: number; }; heads: Record<string, number> | null; now: string; store: { name: string; label: string; remote: string | null; }; sync: { online: boolean; syncedAt: string | null; upstream: number; unpushed: ({ open: boolean; ts: string; events: (string)[] | null; })[] | null; error?: string; wikiWarnings?: (string)[]; }; clones: Record<string, ({ stream: string; online: boolean | null; unpushed: number; })[] | null> | null; }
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
     * @returnShape { store: string; wikis: { name: string; tip: string; unpushed: boolean }[] } | { wiki: string; commit: string; pages: string[] } | { wiki: string; path: string; kind: string; commit: string; content: string } | { wiki: string; commit: string; total: number; matches: { path: string; line: number; text: string }[] } | { wiki: string; path: string; commits: { oid: string; short: string; time: string; author: string; verified: boolean; signer?: string; unverified?: string; subject: string; message: string; parents: string[] }[] } | { wiki: string; path: string; from: string; to: string; patch: string } | { points: { wiki: string; oid: string; time: string; subject: string }[] }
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
     * @returnShape { wiki: string; op: string; path: string; commit: string; merged: boolean; created: boolean; images: { oid: string; name?: string }[]; warnings: { ref: string; kind: string; detail: string }[] }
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

