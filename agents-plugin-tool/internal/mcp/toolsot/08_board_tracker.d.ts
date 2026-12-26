// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace whiteboard {
    /**
     * Lead-only. Read the `whiteboard` playbook (ws/playbook.read) before first use; it defines the commands.
     * @tier 0
     * @brief Send XML for panels and asks. Submit large views directly.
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
     * Lead-only, read-only. Read the `whiteboard` playbook (ws/playbook.read) before first use. Choose item filters, stream selectors or a direct panel/entry read. Use whiteboard.explore for broad searches.
     * @wireDesc Lead-only. Read the `whiteboard` playbook (ws/playbook.read) first. The payload overrides flat filters. Item queries default to open for topics and page 20 items (max 100). Leads can use ws/doc for filters and limits.
     * @tier 1
     * @brief Read board topics, panels, logs and asks.
     */
    function query(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Query object from the whiteboard playbook. Overrides all flat filters. In ws/do, omit unused flat arguments because preflight still validates them.
       * @wireOmit
       */
      payload?: object;
      /**
       * Topic name or nonempty list of names. Without item selectors, discover topics and recent entries.
       * @wireOmit
       */
      topic?: string | Array<string>;
      /**
       * Case-insensitive substring. Item queries search titles, options, rationales and answers.
       * @wireOmit
       */
      text?: string;
      /**
       * Include current topic content at any item depth. Default false.
       * @wireOmit
       */
      body?: boolean;
      /**
       * Include closed topics. Defaults on for targeted queries (topic, text or item IDs).
       * @wireOmit
       */
      closed?: boolean;
      /**
       * Stream selector for logs, panel versions or both. Never combine stream selectors with item filters.
       * @wireOmit
       */
      entries?: "log" | "panel" | "all";
      /**
       * Stream entries strictly after an RFC3339 time or an existing eN entry ID.
       * @wireOmit
       */
      since?: string;
      /**
       * Most recent matching entries per topic. Positive, default 10.
       * @wireOmit
       */
      last?: int;
      /**
       * Select agent or system logs. Incompatible with entries: "panel".
       * @wireOmit
       */
      kind?: "agent" | "system";
      /**
       * Verbatim latest panel by pN or exact version by eN. Only topic may accompany a direct read.
       * @wireOmit
       */
      panel?: string;
      /**
       * Verbatim log or reply by eN. Only topic may accompany a direct read.
       * @wireOmit
       */
      entry?: string;
      /**
       * One numeric item ID. Combined with ids by union. Includes settled items by default.
       * @wireOmit
       */
      id?: int;
      /**
       * Nonempty list of numeric item IDs. Includes settled items by default.
       * @wireOmit
       */
      ids?: Array<int>;
      /**
       * Exact item status or nonempty list. Defaults to open for topic or untargeted item queries, all for IDs or standalone text.
       * @wireOmit
       */
      status?: ("open" | "answered" | "assumed" | "commented" | "withdrawn" | "superseded") | Array<"open" | "answered" | "assumed" | "commented" | "withdrawn" | "superseded">;
      /**
       * Use topics for counts, items for titles, summary for open details and settled summaries, full for details selected by fields (default all). Defaults to summary with topic or IDs, otherwise items.
       * @wireOmit
       */
      depth?: "topics" | "items" | "summary" | "full";
      /**
       * Nonempty selection of details at full depth. Implies full when depth is omitted.
       * @wireOmit
       */
      fields?: Array<"options" | "recommendation" | "rationale" | "answer" | "answered_at" | "answer_quote" | "links">;
      /**
       * Skip this many items in ascending ID order, default 0.
       * @wireOmit
       */
      offset?: int;
      /**
       * Items per page, default 20, maximum 100.
       * @wireOmit
       */
      limit?: int;
      /**
       * Direct output budget including footers, default 16384 (1024..65536). Omit for uncapped panel or entry reads. In ws/do set explicitly to allow a truncated page.
       * @wireOmit
       */
      max_bytes?: int;
    }): string;
  }
}

declare namespace ws {
  namespace whiteboard {
    /**
     * Available to opted-in hosted leads. The same executor handles successive requests on your board. A busy executor fails the request without queuing it, unless replace_executor recovery applies.
     * You own facts, decisions and topic routing/splitting; the executor owns within-topic presentation and must not alter facts or move requests across topics.
     * Use one key per topic for a single prose brief, or one key per item or action when per-ask attribution matters. Include the topic, known IDs, the facts to record and any presentation hint. For example, {"ask":"Ask which release to ship in topic rollout","log":"Log the build result in rollout"}.
     * Request-bound inbox inputs (chips, comments, mentions, picks) are attached for verbatim quoting, so do not re-quote those; quote any other original user text needed to record an answer in the intent itself. Missing text is unavailable for quotation: include it yourself or on retry.
     * Match replies by request_id. An in_flight reply means the executor is still working. Wait for completion mail instead of resubmitting. Inline results have no duplicate mail.
     * Terminal results map each key to completed, noop, failed or partial. Completed requires a confirmed write. Noop means no committed change for that key: check the optional report for the reason and any issues before retrying. A dispatched turn that commits nothing for a key despite failure evidence reports that key failed with optional failure_reason: unmatched_update_header (executor writes matched no intent), tool_failures_without_commit (executor tool calls failed) or no_board_tool_calls (executor never touched the board). retryable stays absent because the intents were dispatched; inspect report and the board, then follow the error's recovery hint. Older servers omit failure_reason. Inspect per-key errors and committed item, panel and entry IDs before retrying partial work. Interrupted turns can retain committed IDs. Top-level info lines are board notices raised by this request's writes. A key's snoozes name each topic whose stale-check exception changed and its new value; a key that changes nothing else completes with snoozes and no item, panel or entry IDs.
     * Optional report is the executor's scrubbed Markdown prose, max 4096 bytes (JSON and text). Optional board_index is metadata-only, max 15 topics and 4096 bytes: detailed touched topics (panel IDs/titles, open item IDs/kinds/titles) plus one-line other open topics. Use board_index for topic routing; it carries no panel or entry bodies.
     * @wireDesc Opted-in hosted leads only. Delegate board changes to a persistent executor. You own facts and topic routing; busy requests fail without queuing unless replace_executor is used for recovery. Match by request_id and intent key. Optional report/board_index follow terminal results; check report on noop and failure_reason on failed. Inspect errors and committed IDs before retrying partial work.
     * @returnsGo mcp.boardExecuteResult
     * @catalogReturn auto
     * @tier 1
     * @brief Delegate board changes; get committed IDs per key.
     */
    function execute(args: {
      /** Your ws session key. */
      session_key: string;
      /** Map 1 to 32 unique [A-Za-z0-9_-]{1,48} keys to nonblank English instructions: one topic brief or one item/action per key. Maximum 24 KiB of encoded JSON. */
      intents: object;
      /**
       * Default false waits up to 60 seconds. True or timeout returns in_flight with success or failure delivered by mail.
       * @default false
       */
      async?: boolean;
      /**
       * Only for a stuck or poisoned executor. Replace even an idle executor. Interrupt active work first, stop it after 10s if needed and fail with retryable: true if still busy at 15s.
       * @default false
       */
      replace_executor?: boolean;
      /** Direct calls default to text with (nn) item IDs. Use "json" for structured results with numeric IDs. ws/do defaults to JSON. */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace whiteboard {
    /**
     * A top-level lead or its executor can delegate broad searches of the board and cited files to a small read-only explorer. The English report includes a summary, exact lookup commands and gaps. Prefer direct reads for known IDs when available. Waits up to wait_sec, then returns async with agent_id and delivers the report by mail. Sync calls block ws/do. Call directly or use async: true when batching.
     * @returnShape { status: "completed"; agent_id: string; report: string } | { status: "async"; agent_id: string; note: string } | { status: "failed"; agent_id: string; error: string }
     * @tier 2
     * @brief Delegate read-only searches across the board and cited files.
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
      /** Direct MCP accepts "json" or "" (default text). Explicit "text" is invalid. In ws/do a blank or omitted format selects JSON. */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace whiteboard {
    /**
     * Board explorer only. Read a verbatim board-cited file (topics, panels, log, items, linked tickets) or a file under a cited mockup index.html directory. Images return image content; other files return UTF-8 text.
     * @returnShape { path: string; content: string; offset: number; byte_offset: number; lines_returned: number; truncated: boolean; next_offset?: number; next_byte_offset?: number } | { path: string; mime_type: string; bytes: number }
     * @tier 1
     * @brief Explorer only. Read a cited file.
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
       * Direct text bytes per call, default 16384, max 65536 (2000 lines max). In ws/do set explicitly to allow a truncated slice.
       */
      max_bytes?: int;
      /** Omit or use "" or "text" for text, including in ws/do. Set "json" for text and cursors or image metadata alongside the image block. */
      format?: string;
    }): string;
  }
}

declare namespace ws {
  namespace whiteboard {
    /**
     * Lead-only. Replace your whiteboard with a board zip downloaded from the dashboard board toolbar; the previous board is kept as a backup folder beside it.
     * @tier 2
     * @brief Restore a board zip with backup. Inspect the result with whiteboard.query.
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
     * @brief Apply events as a top-level lead or as support for your own store only.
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
     * @returnShape StoreDirectory | StoreView;
     * type Strings = string[] | null;
     * type StoreDirectory = {
     *   stores: StoreSummary[]; profiles: { version: number; last: number; profiles: Profile[] | null; }
     * };
     * type StoreView = {
     *   viewer: Viewer; priority: { names: Strings; default: number; };
     *   attachments: { max_bytes: number; }; labels: { id: string; name: string; color: string; }[] | null;
     *   orgs: { id: string; name: string; head: string; removed: string | null; }[] | null;
     *   members: Record<string, Member> | null; admins: Strings; rolesProblems: Strings;
     *   items: Record<string, Item> | null; itemOrder: Strings;
     *   assignments: Record<string, Assignment> | null; requests: Record<string, Request> | null;
     *   rules: Record<string, Rule> | null; comments: Record<string, Comment> | null;
     *   events: Event[] | null; notices: unknown[] | null; my: PersonalView; stats: { events: number;
     *   commits: number; flagged: number; concurrent: number; }; heads: Record<string, number> | null; now: string;
     *   store: { name: string; label: string; remote: string | null; }; sync: TrackerSync;
     *   clones: Record<string, { stream: string; online: boolean | null; unpushed: number; }[] | null> | null
     * };
     * type TrackerSync = {
     *   online: boolean; syncedAt: string | null; upstream: number; unpushed: { open: boolean; ts: string;
     *   events: Strings; }[] | null; error?: string; wikiWarnings?: string[]
     * };
     * type Today = { work: Strings; pending: Strings; confirms: Strings; };
     * type Profile = { org: string; family: string; given: string; };
     * type Stamp = { id: string; ts: string; };
     * type Attachment = { oid: string; name: string; size: number; mime: string; };
     * type EndEvent = { id: string; type: string; ts: string; by: string; };
     * type StoreSummary = {
     *   id: string; label: string; member: string; remote: string | null; hidden?: boolean; sync?: TrackerSync;
     *   today?: Today; error?: string
     * };
     * type Viewer = {
     *   member: string; stream: string; name: string; profile: Profile | null; admin: boolean;
     *   lead: string | null; followers: Strings; reach: Record<string, number> | null; isMember: boolean
     * };
     * type Member = {
     *   id: string; name: string; profile: Profile; avatar: string; leads: Strings;
     *   keys: Strings; revoked: { key: string; by: string; }[] | null; removed: string | null;
     *   joined: string | null; admin: boolean; children: Strings; depth: number | null; role: string
     * };
     * type Item = {
     *   id: string; alias: string; kind: string; title: string; body: string; bodyRev: Strings;
     *   project: string; labels: Strings; due: string | null; start?: string; priority: number;
     *   priorityLevel: number; priorityName: string; parent: string | null; children: Strings; author: string;
     *   ts: string; hidden: boolean; canUnhide?: boolean; edited: Stamp | null; status: string | null;
     *   counted: boolean; rollup: { total: number; counts: Record<string, number> | null; blocked: Strings; };
     *   lastActivity: string; started: string | null; assignments: Strings; pending: Strings;
     *   thread: Strings; concurrent: number; depth: number; chain: Strings; mentions: Strings;
     *   attachments: Attachment[] | null; refs: Strings; backrefs: Strings; open: { id: string;
     *   by: string; scope: string; ts: string; } | null; claimable: boolean; requests: Strings;
     *   cc: Strings; ccSources: Record<string, { personal: boolean; orgs: Strings; }> | null;
     *   orgCC: { org: string; added: Strings; }[] | null; ccExcluded?: string[]
     * };
     * type Assignment = {
     *   id: string; item: string; to: string; by: string; sender: string; completion: string; state: string;
     *   forced: boolean; status: string; note: string | null; noteBy: string | null; via: string; ts: string;
     *   inherited: boolean; ruleLevels: number | null; rule: string | null; ruleRequest: boolean; fallback: boolean;
     *   handoffOf: string | null; handoffFrom: string | null; handoffNote: string | null; answerNote: string | null;
     *   restored: Stamp | null; restores: string | null; accepted: Stamp | null;
     *   leadAtAccept: string | null; ended: EndEvent | null; depth: number | null; statusOrigin: string | null;
     *   statusBy: string | null; lastUpdate: string; stale: boolean
     * };
     * type Request = {
     *   id: string; item: string; by: string; assignee: string; assignment: string | null; state: string;
     *   note: string | null; answerNote: string | null; ts: string; ended: EndEvent | null
     * };
     * type Rule = {
     *   id: string; item: string; via: string; by: string; root: string; assignRoot: string; org: string | null;
     *   includeRoot: boolean; levels: number | null; completion: string; state: string; request: string | null;
     *   ended: string | null; ts: string
     * };
     * type Comment = {
     *   id: string; item: string; author: string; body: string; reply_to: string | null; ts: string;
     *   edited: Stamp | null; hidden: string | null; canUnhide?: boolean; mentions: Strings;
     *   attachments: Attachment[] | null; refs: Strings
     * };
     * type Event = {
     *   id: string; alias: string; stream: string; member: string; seq: number; ts: string; type: string;
     *   origin: string; payload: unknown; status: string; reason: string | null; ignored: boolean;
     *   markers: { kind: string; field: string; other: string; otherMember: string | null; winner: string;
     *   mine: string | null; theirs: string | null; }[] | null; superseded: { field: string; by: string;
     *   why: string; }[] | null; thread: string | null; parentThread: string | null
     * };
     * type PersonalView = {
     *   assignments: Strings; today: Today; received: { pending: Strings;
     *   answered: Strings; sent: Strings; }; given: Strings; created: Strings;
     *   team: { id: string; depth: number; outside: boolean; open: Strings; pending: Strings;
     *   waiting: Strings; counts: Record<string, number> | null; load: number; stale: number; overdue: number;
     *   fallback: number; last: string | null; }[] | null; requests: { incoming: Strings;
     *   outgoing: Strings; }; badge: Strings; related: { cc: Strings; mentioned: Strings;
     *   closed: Strings; }; ccNotices: { key: string; type: string; item: string; event: string; by: string;
     *   to: string | null; status: string | null; ts: string; }[] | null
     * };
     * @tier 2
     * @brief Inspect stores and items as a top-level lead or store support.
     */
    function query(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /** Use "json" for the store list or whole store view, "text" for prose. Omitted or empty selects text directly and JSON in ws/do. */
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
     * Read Markdown or .html tracker wikis and history as a top-level lead or store support. Recovery lists replaced tips. Use the read commit as wiki.update base. Link with [text](wiki:<name>/<path>).
     * @returnShape { store: string; wikis: { name: string; tip: string; unpushed: boolean }[] } | { wiki: string; commit: string; pages: string[] } | { wiki: string; path: string; kind: string; commit: string; content: string } | { wiki: string; commit: string; total: number; matches: { path: string; line: number; text: string }[] } | { wiki: string; path: string; commits: { oid: string; short: string; time: string; author: string; verified: boolean; signer?: string; unverified?: string; subject: string; message: string; parents: string[] }[] } | { wiki: string; path: string; from: string; to: string; patch: string } | { points: { wiki: string; oid: string; time: string; subject: string }[] }
     * @tier 2
     * @brief Search an authorized wiki or inspect page history. Top-level lead or store support only.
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
       * List wikis, list pages, read a page and commit, search literal lines ignoring case, inspect history, diff a path at to, or list replaced tips for recovery.
       * @enumRef wikiQueryOps
       * @wireOmit
       */
      op: "list" | "pages" | "read" | "search" | "history" | "diff" | "recovery";
      /**
       * Read at this commit instead of the tip.
       */
      commit?: string;
      /** Use "json" (trimmed, case-insensitive) for structured output, other strings for text. Blank or omitted gives text directly and JSON in ws/do. */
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
       * search: literal text to find, ignoring case.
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
     * Signed edits for top-level leads or store support. Conflicts since base return both texts and tip. Other edits merge and return the next base.
     * @returnShape { wiki: string; op: string; path: string; commit: string; merged: boolean; created: boolean; images: { oid: string; name?: string }[]; warnings: { ref: string; kind: string; detail: string }[] }
     * @tier 2
     * @brief Write, rename, delete or restore pages as a top-level lead or support for your own store.
     */
    function update(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Tracker store ID.
       * @wireOmit
       */
      store: string;
      /**
       * Wiki name: [a-z0-9][a-z0-9-]*, max 64.
       */
      wiki: string;
      /**
       * Choose how to change the page.
       * @enumRef wikiUpdateOps
       * @wireOmit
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
       * Source commit for restore.
       */
      commit?: string;
      /**
       * write: whole page.
       */
      content?: string;
      /** Use "json" (trimmed, case-insensitive) for structured output, other strings for text. Blank or omitted gives text directly and JSON in ws/do. */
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
       * @wireOmit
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
     * @brief Store support conversation only. Show an item card in chat or text for another store.
     */
    function show(args: {
      /**
       * Your ws session key.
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
     * For a store's support conversation only. This moves the user's view within your store while your chat is open and never writes data.
     * Search fills the Items search box and lists matches in the current scope. First find items with tracker.query q (see the tracker playbook for syntax). Focus opens the item window at the specified comment if supplied.
     * Send UI commands last. On narrow screens search, scope and view hide chat and later commands are lost, so use at most one of those operations.
     * @wireDesc For a store's support conversation only. Changes only your store's view while the chat is open. Find IDs with tracker.query. Send UI commands last with at most one search, scope or view. On narrow screens these hide chat and later commands are lost.
     * @tier 2
     * @brief Store support conversation only. Search, focus or switch views. Find IDs with tracker.query.
     */
    function ui(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Search the current Items scope, focus an item or comment, switch scope or change the Items view.
       * @enumRef wslive.UIOps
       */
      op: "search" | "focus" | "scope" | "view";
      /** Optional for focus only. Use a tracker.query comment ID from the item thread. */
      comment?: string;
      /** Required only for focus. Use your store's tracker.query item ID (e.g. maya.pc-5). */
      item?: string;
      /**
       * Required only for view. The all tree uses list. Received and related allow list only.
       * @enumRef wslive.UIViewModes
       */
      mode?: "list" | "kanban" | "gantt" | "calendar";
      /** Required only for search. One line in tracker.query q syntax. */
      query?: string;
      /**
       * Required only for scope. Given means assigned in tracker.query.
       * @enumRef wslive.UIScopes
       */
      scope?: "mine" | "related" | "received" | "given" | "team" | "all";
    }): string;
  }
}

declare namespace ws {
  namespace git {
    /**
     * Read-only Git search over the user's local repositories covers log, show, grep, blame, or ls-files; suited for repo-wide content search over large Git-tracked trees. Call it without repo to list the roots it may read (project roots of non-agent sessions the local dashboard saw in the last 180 days, plus agent.git_search_roots), then pass one of them, or a directory inside one, as repo. options takes only flags from the command's allowlist, each value attached (--name=value, -n5); a refused flag's answer lists the accepted ones. Read a file's contents with show and a revision such as HEAD:path/to/file.
     * @wireDesc Read-only local Git search. Omit repo to list project roots from non-agent dashboard sessions seen in the last 180 days plus agent.git_search_roots. Read files with show and HEAD:path/to/file. Refused flags list allowed ones.
     * @tier 2
     * @brief Search local Git history and tracked files read-only. Omit repo to list allowed roots.
     */
    function search(args: {
      /**
       * Your ws session key.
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
       * Absolute path of a listed root or directory inside one. Omit to list roots only.
       */
      repo?: string;
      /**
       * Revisions such as HEAD~3, main..topic, or HEAD:path/to/file for show. None may start with -. ls-files takes none; blame at most one.
       */
      revisions?: Array<string>;
    }): string;
  }
}

