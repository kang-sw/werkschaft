// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace exec {
    /**
     * Start a durable structured command job using argv, with bounded inline output when it completes quickly (unavailable to read-only workers).
     * @tier 2
     * @brief Launch a durable argv job with a short inline preview. Read-only workers cannot launch.
     */
    function spawn(args: {
      /**
       * Executable argv0; not a shell line.
       */
      cmd: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Arguments after argv0.
       */
      args?: Array<string>;
      /**
       * Environment variable overlay.
       */
      env?: Record<string, string>;
      /**
       * Text stdin.
       */
      stdin?: string;
      /**
       * Command working directory. Defaults to the resolved ws worktree root; when cwd differs, omitted or relative values are refused (supply absolute). Must resolve inside that root; grants do not admit external directories.
       */
      working_dir?: string;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Run Bash via cmd (default for light work and thin ssh/remote waits). profile: unlocked/no-sync remote inspect (existing workspace; CPU breaker); writes need authority. Heavy local compute: exec.locked. Async wakes you; do not poll. Windows Git Bash rewrites /flag args unless MSYS_NO_PATHCONV=1 or exec.run; read-only disables it.
     * @tier 0
     * @brief Light Bash/thin ssh wait; heavy local compute: exec.locked. End turn on async.
     */
    function shell(args: {
      /** Session key. */
      session_key: string;
      /** Immediate return. */
      async?: boolean;
      /** Bash line. */
      cmd?: string;
      /** Legacy; do not mix. */
      command?: string;
      /** Local default root. Split needs absolute. External needs read grant. */
      cwd?: string;
      /** Env overlay. */
      env?: Record<string, string>;
      /** Legacy shell. */
      shell?: string;
      /** Input; then close. */
      stdin?: string;
      /** Keep open; omit stdin. */
      stdin_open?: boolean;
      /** Legacy alias. */
      working_dir?: string;
      /** Bytes: default 4096, max 65536. */
      max_bytes?: int;
      /** SSH profile. */
      profile?: string;
      /** Remote lane; profile required. */
      lane?: string;
      /** Deadline; 0 disables. */
      timeout_sec?: int;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Run exe and args (default for light/thin ssh waits). Optional profile: unlocked/no-sync remote inspection (relative cwd: remote workspace) with CPU breaker; write authority required. Heavy local compute: exec.locked. Async completion wakes you; end your turn without polling.
     * @tier 0
     * @brief Light argv/thin ssh wait; heavy local compute: exec.locked. End turn on async.
     */
    function run(args: {
      /** Program on PATH or path. */
      exe: string;
      /** Session key. */
      session_key: string;
      /** Literal argv. */
      args?: Array<string>;
      /** Return immediately. */
      async?: boolean;
      /** Local default root. Split needs absolute. External local cwd needs read/write grant. */
      cwd?: string;
      /** Environment overlay. */
      env?: Record<string, string>;
      /** Input, then close. */
      stdin?: string;
      /** Keep input open; omit stdin. */
      stdin_open?: boolean;
      /** Output bytes: default 4096, max 65536. */
      max_bytes?: int;
      /** SSH profile; omit for local. */
      profile?: string;
      /** Remote lane; default "default". Requires profile. */
      lane?: string;
      /** Deadline seconds; 0 disables (no inheritance). */
      timeout_sec?: int;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Run heavy local compute with cmd or exe+args and reason; no profile is needed. Heavy work includes builds, tests, installs, simulation, verification, rendering, and batch compute. A configured profile optionally offloads it remotely. Do not wrap thin local clients waiting on another host (plain ssh, curl, remote monitors) in a local lock; run them with exec.shell or exec.run instead. The text reply includes exec_id and lock_state. Use exec.stop to cancel. Async completion wakes you, so end your turn without polling.
     * @wireDesc Heavy local compute: cmd or exe+args plus reason; no profile needed (builds, tests, installs, simulation, verification, rendering, batch compute). Light/thin ssh waits: exec.shell/run. Sync/fetch/hold need profile (exec.lock_profiles); hold is local, no sync/fetch/job_breakaway. Async wakes you; end turn. See ws/doc.
     * @tier 0
     * @brief Heavy local compute; pass reason, optional remote profile. End turn on async.
     */
    function locked(args: {
      /**
       * Default run. With a profile, hold runs locally while reserving a remote slot until exit or stop. Returns job status and exec_id. Omit sync, fetch and job_breakaway in hold mode.
       * @wireOmit
       */
      mode?: "run" | "hold";
      /**
       * Remote run with nonempty sync_dirs only. Incremental reuses the workspace (default). Ephemeral uses a fresh one.
       * @wireOmit
       */
      sync_mode?: "incremental" | "ephemeral";
      /** Your ws session key. */
      session_key: string;
      /**
       * Bash command on any OS. Supply either cmd or exe.
       * @wireOmit
       */
      cmd?: string;
      /**
       * Executable path or program on PATH. Omit cmd.
       * @wireOmit
       */
      exe?: string;
      /**
       * Literal arguments for exe only.
       * @wireOmit
       */
      args?: string[];
      /**
       * Working directory relative to the session root by default; split-session local calls (including hold) refuse an omitted or relative cwd; retry with an absolute cwd. Remote runs map it into the workspace and require it inside the root. Local external cwd: a read or write path grant admits it (writable shells are not sandboxes); fs.write/edit require a write grant.
       * @wireOmit
       */
      cwd?: string;
      /**
       * Environment overrides for the job.
       * @wireOmit
       */
      env?: Record<string, string>;
      /**
       * Send this text and close stdin.
       * @wireOmit
       */
      stdin?: string;
      /**
       * Keep stdin open for exec.write. Omit stdin.
       * @wireOmit
       */
      stdin_open?: boolean;
      /**
       * Return immediately. End your turn without polling for completion.
       * @wireOmit
       */
      async?: boolean;
      /**
       * Inline output budget in bytes, default 4096, maximum 65536.
       * @wireOmit
       */
      max_bytes?: int;
      /**
       * SSH profile from exec.lock_profiles (ws/config.get). Required for hold, sync and fetch. Omit or pass null to run locally.
       * @wireOmit
       */
      profile?: string | null;
      /**
       * Deadline in seconds, 0..604800. Zero disables it.
       * @wireOmit
       */
      timeout_sec?: int;
      /**
       * Estimated duration in Go syntax, e.g. 15m or 1h30m.
       * @wireOmit
       */
      eta?: string;
      /** Why this lock is needed; always pass. */
      reason?: string;
      /**
       * Root-relative paths to upload before a remote run. Use ["."] for the tree. Omitting or passing [] reuses possibly stale remote files without syncing.
       * @wireOmit
       */
      sync_dirs?: string[];
      /**
       * Patterns to exclude from remote sync. Use both ".git" and ".git/" to skip Git pointer files and directories.
       * @wireOmit
       */
      sync_excludes?: string[];
      /**
       * Root-relative remote outputs to copy back after the run.
       * @wireOmit
       */
      fetch_paths?: string[];
      /**
       * Local worktree-relative prefix for fetched paths. Requires profile and fetch_paths. Use "." for the root.
       * @wireOmit
       */
      fetch_dest?: string;
      /**
       * Reserve all slots for a benchmark or a job that would otherwise exhaust memory.
       * @wireOmit
       */
      exclusive?: boolean;
      /**
       * Default normal. User priority moves ahead of normal waiters without interrupting running jobs.
       * @wireOmit
       */
      priority?: "normal" | "user";
      /**
       * Windows only. Allow job breakaway when required by the tool. Escaping descendants can evade job accounting.
       * @wireOmit
       */
      job_breakaway?: boolean;
      /**
       * Same-session token, 1-64 [A-Za-z0-9._-]. Siblings race; the first lock winner runs and losers cancel before sync or payload. Requires async true, not hold. Cap: exec.race_group_max_siblings.
       * @wireOmit
       */
      race_group?: string;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Stop a running exec job and its whole process group, keeping its output. Answers non-error status: stopping while cleanup still drains; check exec.tail or exec.list until stopped.
     * @tier 0
     * @brief Stop the process group and retain output even while cleanup drains.
     */
    function stop(args: {
      /**
       * The exec id a launch answered with.
       */
      exec_id: string;
      /**
       * Your ws session key.
       */
      session_key: string;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Read an exec job's trailing output (default) or forward from optional from_byte, with status and byte offsets. Defaults to 4096 bytes; at most 65536 bytes per call.
     * @tier 0
     * @brief Read trailing or offset output with status, byte cursors and optional RE2.
     */
    function tail(args: {
      /**
       * The exec id a launch answered with.
       */
      exec_id: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * How many output bytes to read. Defaults to 4096; at most 65536 bytes per call.
       */
      bytes?: int;
      /**
       * 0-based absolute byte offset (>= 0) to read forward from. Clamps to the earliest retained byte if evicted; at or beyond the output end returns empty. Omit to read the trailing slice.
       */
      from_byte?: int;
      /**
       * RE2 regex to search retained output lines (full retained buffer, or forward from from_byte). Omit for raw tail/slice.
       */
      pattern?: string;
      /**
       * Context lines before/after each match (0..20, default 0; requires pattern).
       */
      context_lines?: int;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * List this conversation's running and recent jobs. Use an exec_id with exec.tail to read output.
     * @tier 0
     * @brief Find running and recent job IDs in this conversation.
     */
    function list(args: {
      /**
       * Your ws session key.
       */
      session_key: string;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Write text to a running exec job launched with stdin_open: true. Set eof to close stdin after the text.
     * @tier 0
     * @brief Send input or EOF to a job started with stdin_open.
     */
    function write(args: {
      /**
       * The exec id a launch answered with.
       */
      exec_id: string;
      /**
       * Text written to the job's stdin.
       */
      data: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Close the job's stdin after data.
       */
      eof?: boolean;
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * Read text or a local PNG/JPEG/GIF/WebP image with matching extension and magic bytes. Images return an MCP image block plus path, mime_type, bytes and sha256 metadata; format: "json" makes the metadata a JSON object. Images are capped at 10 MiB; Claude and Pi use the Anthropic provider limit of 5 MiB base64 (3932160 raw bytes). Image pagination arguments (offset, limit, byte_offset, max_bytes) are ignored. Direct text numbers lines, cuts lines at 512 bytes, and returns at most 4 KiB. In ws/do text skips those cuts and fails if over budget. Explicit JSON returns exact UTF-8 bytes (including CRLF), full-file lowercase SHA-256 and continuation cursors; files over the 64 MiB scan cap and invalid UTF-8 chunks are refused. Other binary files are refused in either format. JSON paths are absolute. A final newline adds no line. next_offset appears exactly when truncated. next_byte_offset only marks a split within that line, measured from its start.
     * @wireDesc Read numbered text (4 KiB directly) or PNG/JPEG/GIF/WebP with metadata (10 MiB, provider limits apply). Use JSON for exact UTF-8, SHA-256 and cursors. See ws/doc for limits and resume rules.
     * @returnShape { path: string; content: string; offset: number; byte_offset: number; lines_returned: number; total_lines: number; truncated: boolean; next_offset?: number; next_byte_offset?: number; sha256: string } | { path: string; mime_type: string; bytes: number; sha256: string }
     * @tier 2
     * @brief Read lines or image metadata and content. Request JSON for exact text and cursors.
     */
    function read(args: {
      /**
       * File to read. Relative path: beneath the session's worktree root, unless cwd differs (refused; retry absolute).
       */
      path: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Lines to return. Ignored for images. Direct text defaults to 200, max 2000. In ws/do the default is all lines. JSON has no line limit by default. A positive limit caps lines touched without the 2000 clamp.
       */
      limit?: int;
      /**
       * Lines to skip, default 0. Ignored for images.
       */
      offset?: int;
      /** Defaults to text even in ws/do. Set format: "json". Direct MCP: JSON text; ws/do: object. */
      format?: "text" | "json";
      /**
       * Ignored for images. Text JSON only. Direct chunk budget defaults to 65536 bytes, clamped to [1, 262144]. In ws/do, omit for a lossless read up to the call budget or set a positive byte limit for a slice. Chunks end at line boundaries unless their first line segment alone exceeds the budget; that segment splits at the largest UTF-8 rune boundary within the budget. A budget too small for the next rune is refused.
       * @wireOmit
       */
      max_bytes?: int;
      /**
       * For text JSON only, ignored for images. Byte position within line offset, default 0. Must be nonnegative, less than that line's byte length (0 at EOF), and on a UTF-8 rune boundary. Resume with next_offset and next_byte_offset (or 0 when omitted).
       */
      byte_offset?: int;
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * Search text (RE2), skipping binaries and .git dirs. Legacy text uses path:line:text with a 100-match cap. Direct text defaults to 100 matches (max 1000) within 4 KiB. Scan caps: 10000 files, 256 MiB, 100000 entries, 8 MiB/file, 25s. respect_gitignore reads scoped .gitignore and repo info/exclude, not global core.excludesFile. For broad searches, narrow path/glob or use git.search when listed. In JSON, root is the session root. Paths are relative inside it and absolute outside. Direct JSON cuts lines at a UTF-8 boundary at 4096 bytes with a note. In ws/do lines stay intact and oversized replies fail. next_offset requires more records. Scan caps can truncate without it. Only stopped scans include scan_* fields. The frontier is slash-relative to the search path and counters include ignore reads. With kind, fs.grep searches definitions in the session worktree's code index, or classifies live text matches by AST for usage and zone kinds, instead: pattern (RE2; literal and case_insensitive honored) matches the fields match_in selects (definition kinds only), path/glob/respect_gitignore scope the worktree's files, limit defaults to 20 (max 1000), and offset/next_offset page exactly over confirmed (tier 1), candidate (tier 2), then text (tier 3) rows. Text matches fill any page definitions leave short and are counted, including when the index is healthy; when definitions fill the page the text tier is skipped (text: not_counted; JSON omits counts.text and sets text_counted false). Text replies have YAML frontmatter (query, kind, counts, showing, next_offset, index_status when degraded, notes, tip), @path groups of start-end signature lines (usage and zone rows show the line tagged with their kind or [syntactic-call]/[possible-call]; text hits as line: text) and a +N possible / +M text footer. JSON has counts, files, cols (fi file index, s start, e end, k kind or text, t tier, qname: the callee or target identifier for usage rows, sig: the line text for tier 3 and usage and zone rows), rows, meta keyed by row index, next_offset, text_counted, index_status and notes. index_status downloading, offline, disabled or partial means definitions or classified rows may be missing while text matches still answer. Counts become lower bounds, with a leading note, when scoped definitions or usage rows reach the 50000-row cap, usage and zone kinds reach the 200 candidate-file cap or stop early once tier 1 rows pass offset+limit, or the text scan skips files (over 8 MiB, unreadable or changed) or stops at its 256 MiB budget. Text-hit lines are capped at 1024 bytes plus an ellipsis even in ws/do; otherwise direct text stops at whole rows within 4 KiB, direct JSON cuts fields at 4096 bytes, and ws/do keeps rows whole and fails oversized replies. respect_gitignore=false widens the text tier and usage and zone candidates, never definitions, to ignored untracked files. kind needs the session root's git worktree and refuses paths outside it, inside .git or in nested repositories. match_in without kind is ignored, but an invalid value errors. Non-default mode, before, after or context_lines with kind is an argument error; their defaults are accepted.
     * @wireDesc RE2 search skipping binaries, .git and ignored paths. Direct text defaults to 100 matches (max 1000) in 4 KiB; scan stops may truncate JSON without next_offset. kind finds definitions, usages or code/comment/string zones (limit 20) as line-range rows; text fills short pages. See ws/doc.
     * @returnShape TextGrep | SymbolGrep;
     * type TextGrep = { root: string; mode: "content" | "files" | "count"; matches?: { path: string; line: number; text: string; before?: GrepLine[]; after?: GrepLine[] }[]; files?: { path: string; count?: number }[]; truncated: boolean; next_offset?: number; scan_stopped?: boolean; scan_frontier?: string; scan_stats?: { bytes_read: number; files_scanned: number; entries_visited: number; stop_reason?: string }; notes?: string[] };
     * type GrepLine = { line: number; text: string };
     * type SymbolGrep = { counts: { confirmed: number; exact: number; candidates: number; text?: number }; files: string[]; cols: string[]; rows: [number, number, number, string, 1 | 2 | 3, string, string][]; meta?: Record<string, Record<string, unknown>>; next_offset?: number; text_counted: boolean; index_status?: "downloading" | "offline" | "disabled" | "partial"; notes: string[] }
     * @tier 2
     * @brief Search text, or indexed definitions with kind; context, counts, file lists, JSON paging.
     */
    function grep(args: {
      /**
       * RE2 pattern; exact text if literal=true.
       * @wireOmit
       */
      pattern: string;
      /** Absolute, or root-relative unless split. */
      path: string;
      /** Your ws session key. */
      session_key: string;
      /** Basenames, or with / from the search root; **, {a,b}, commas, !exclusions. */
      glob?: string;
      /**
       * Default content; count gives matching-line counts per file.
       * @wireOmit
       */
      mode?: "content" | "files" | "count";
      /**
       * Lines per side, clamped 0..20; before/after override their side.
       * @wireOmit
       */
      context_lines?: int;
      /**
       * Context lines before each match, clamped to 0..20. Overrides context_lines on this side.
       * @wireOmit
       */
      before?: int;
      /**
       * Context lines after each match, clamped to 0..20. Overrides context_lines on this side.
       * @wireOmit
       */
      after?: int;
      /**
       * Ignore case when matching. Default false.
       * @wireOmit
       */
      case_insensitive?: boolean;
      /**
       * Match the pattern as plain text. Default false.
       * @wireOmit
       */
      literal?: boolean;
      /**
       * Default true. Prunes ignored directories; negation cannot re-include their children.
       * @wireOmit
       */
      respect_gitignore?: boolean;
      /**
       * Default 0; skips matching lines in content mode, matching files otherwise.
       * @wireOmit
       */
      offset?: int;
      /**
       * Page size: default 100, or 20 when kind is set; max 1000.
       * @wireOmit
       */
      limit?: int;
      /**
       * Defaults to text even in ws/do. Set format: "json". Direct MCP: JSON text; ws/do: object.
       * @wireOmit
       */
      format?: "text" | "json";
      /**
       * Symbol kind or list of kinds; setting it switches to symbol mode. Group A definitions come from the code index: def matches every definition kind; fn, method, type, const, var, macro and test narrow to one. Group B usages: possible_call, import, type_ref and ref; each hit takes one kind by priority possible_call > import > type_ref > ref, and ref matches all four. Group C zones: code, comment or string, the zone of the match's start byte. Groups B and C run a hybrid text prefilter (git grep) plus on-demand AST classification of up to 200 candidate files in path order; classification stops early once tier 1 rows pass offset+limit, and the file cap or an early exit makes counts lower bounds with a leading note. possible_call rows are [syntactic-call] (tier 1, direct call expressions) or [possible-call] (tier 2: indirect, callback, macro or ERROR-touching), syntactic rather than resolved; other usage and zone rows are tier 1, or tier 2 near ERROR or MISSING nodes. Tuned languages: go, typescript, tsx, javascript and python; other code grammars classify generically; other files are searched as text only. Arrays may mix groups: rows are unioned, sorted by tier, path, start, end and kind, and deduplicated. Default limit 20; mode, before, after and context_lines must stay at their defaults.
       * @wireOmit
       * @rawSchema {"anyOf":[{"type":"string","enum":["def", "fn", "method", "type", "const", "var", "macro", "test", "possible_call", "import", "type_ref", "ref", "code", "comment", "string"]},{"type":"array","items":{"type":"string"}}]}
       */
      kind?: ("def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test" | "possible_call" | "import" | "type_ref" | "ref" | "code" | "comment" | "string") | Array<"def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test" | "possible_call" | "import" | "type_ref" | "ref" | "code" | "comment" | "string">;
      /**
       * Symbol fields pattern matches for definition kinds (Group A): name (name and qualified name, default), signature, or all of them. Without a definition kind, signature and all are argument errors and name is a no-op; arrays mixing definition and usage or zone kinds apply it to definitions only, with a note. Ignored without kind, though an invalid value errors.
       * @wireOmit
       */
      match_in?: "name" | "signature" | "all";
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * Recursively discover files, directories and symlinks, sorted by base-relative slash-separated path. Skips .git and never descends symlinked directories. Scoped .gitignore and repository info/exclude rules apply by default; global core.excludesFile is not read. Ignored directories are not descended, so a negation cannot re-include their children. Scans stop at 25 seconds or 100000 entries; ignore reads also consume the file/byte caps, and unreadable or >1 MiB ignore files are skipped. Text lists one path per line with / on directories (4 KiB directly, call budget in ws/do). JSON root is the resolved base. Paths have no markers. Non-directory size and mtime use Lstat (RFC3339 UTC). next_offset requires more matches. Scan stops can truncate without it.
     * @wireDesc Find files, dirs and symlinks sorted by relative path. Skips .git and never follows directory links. Direct text up to 4 KiB. Scan caps can truncate JSON without next_offset. See ws/doc for limits.
     * @returnShape { root: string; entries: { path: string; is_dir: boolean; is_symlink: boolean; size?: number; mtime?: string }[]; truncated: boolean; next_offset?: number; scan_stopped?: boolean; scan_frontier?: string; scan_stats?: { bytes_read: number; files_scanned: number; entries_visited: number; stop_reason?: string }; notes?: string[] }
     * @tier 2
     * @brief Find paths recursively with Git ignore rules and sorted paging.
     */
    function glob(args: {
      /**
       * Base-relative slash-separated pattern, with recursive ** segments and suffix alternatives such as {ts,js}. * and ? do not cross /; a whole ** segment matches zero or more segments; [...] classes and single-level {a,b} alternatives are supported (no nested braces).
       */
      pattern: string;
      /**
       * Base directory defaults to the session root. When cwd differs, supply an absolute path. Rig Studio confines reads to its pack root.
       */
      path?: string;
      /** Your ws session key. */
      session_key: string;
      /** Defaults to true. Set false to include ignored paths. */
      respect_gitignore?: boolean;
      /** Entries per page; default 200, maximum 2000. */
      limit?: int;
      /** Sorted entries to skip; default 0. */
      offset?: int;
      /** Defaults to text even in ws/do. Set format: "json". Direct MCP: JSON text; ws/do: object. */
      format?: "text" | "json";
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * List a directory's entries, sorted; glob filters names. Text marks directories with / and symlinks with @. Direct text returns at most 500 entries and 4 KiB. In ws/do the call budget replaces those limits. Explicit JSON returns structured entries, bounded by the 10000-entry directory scan cap. JSON paths are absolute, names unmarked. Non-directory size and mtime use Lstat (RFC3339 UTC), describing the link itself for symlinks. truncated reflects the scan cap alone.
     * @returnShape { path: string; entries: { name: string; is_dir: boolean; is_symlink: boolean; size?: number; mtime?: string }[]; truncated: boolean }
     * @tier 2
     * @brief List sorted names with directory and symlink markers or request JSON metadata.
     */
    function list(args: {
      /**
       * Directory to list. Relative path: beneath the session's worktree root, unless cwd differs (refused; retry absolute).
       */
      path: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Optional basename glob; supports {a,b}, comma lists, and !negation.
       */
      glob?: string;
      /** Defaults to text even in ws/do. Set format: "json". Direct MCP: JSON text; ws/do: object. */
      format?: "text" | "json";
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * Apply unique, non-overlapping exact text replacements to a file and return a unified diff.
     * @returnShape { path: string; changed: boolean; replacements: number; sha256: string; diff: string }
     * @tier 0
     * @brief Apply exact, non-overlapping edits and get a diff. Matches default to unique.
     */
    function edit(args: {
      /**
       * Use an absolute path when cwd differs from the session root; otherwise relative paths use cwd. Outside writes need a write-path grant; a read grant never permits writes.
       */
      path: string;
      /**
       * Match all edits against the original file. Matches must not overlap.
       * @minItems 1
       */
      edits: Array<{
        /**
         * Exact original text, unique unless replace_all is set.
         */
        oldText: string;
        /**
         * Replacement text.
         */
        newText: string;
        /**
         * Replace every non-overlapping occurrence; at least one is required. Defaults to false (exactly one match).
         */
        replace_all?: boolean;
      }>;
      /**
       * Expected SHA-256 of the existing full file bytes (case-insensitive hex); a missing target or mismatch fails with conflict and writes nothing.
       */
      expected_sha256?: string;
      /** Defaults to text even in ws/do. Set format: "json". Direct MCP: JSON text; ws/do: object. */
      format?: "text" | "json";
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * Create a file and any missing parent directories, or replace an existing file's entire contents.
     * @returnShape { path: string; created: boolean; bytes: number; sha256: string }
     * @tier 0
     * @brief Write the whole file, creating parents or replacing existing content.
     */
    function write(args: {
      /**
       * Use an absolute path when cwd differs from the session root; otherwise relative paths use cwd. Outside writes need a write-path grant; a read grant never permits writes.
       */
      path: string;
      /**
       * Complete file contents.
       */
      content: string;
      /**
       * Expected SHA-256 of the existing full file bytes (case-insensitive hex); a missing target or mismatch fails with conflict and writes nothing.
       */
      expected_sha256?: string;
      /** Defaults to text even in ws/do. Set format: "json". Direct MCP: JSON text; ws/do: object. */
      format?: "text" | "json";
    }): string;
  }
}

declare namespace ws {
  namespace web {
    /**
     * Fetch one public HTTP or HTTPS URL and return bounded readable text (HTML reduced to text, private and loopback addresses refused, no cookies or credentials sent).
     * @tier 2
     * @brief Fetch readable public HTTP(S) text without credentials or cookies. Private hosts are refused.
     */
    function fetch(args: {
      /**
       * Public http:// or https:// URL to fetch.
       */
      url: string;
    }): string;

    /**
     * Delegate external web research to an isolated web-only helper with no access to local files or shell. Send one self-contained research brief with exact versions, constraints, and desired citations; avoid rapid-fire keyword fragments. Returns the cited synthesis inline if completed within the sync window (default 90s), otherwise promotes to background and returns { status: "running", id: "<id>" }. On promotion, do not poll or sleep: end your turn so completion arrives automatically.
     * @tier 0
     * @brief Delegate to a web-only helper. End turn if promoted to background.
     */
    function research(args: {
      /**
       * Self-contained research brief with exact versions, constraints, and desired citations.
       */
      prompt: string;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Get lifecycle status and stream sizes without fetching the output. Use exec.result for the terminal preview.
     * @tier 2
     * @brief Check durable job state and output sizes by exec_key.
     */
    function status(args: {
      /**
       * Durable exec job key.
       */
      exec_key: string;
      /**
       * Your ws session key.
       */
      session_key: string;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * A positive timeout_seconds waits for completion. Use exec.raw.read to page through output beyond the fixed 4096-byte inline limit.
     * @tier 2
     * @brief Check a durable job without blocking, or wait for terminal metadata and up to 4096 bytes.
     */
    function result(args: {
      /**
       * Durable exec job key.
       */
      exec_key: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /** Maximum wait in seconds, including fractions. Omit or use zero for a nonblocking check. */
      timeout_seconds?: number;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Best-effort terminate a running exec job while preserving partial output.
     * @tier 2
     * @brief Request cancellation of a durable job and keep partial output.
     */
    function abort(args: {
      /**
       * Durable exec job key.
       */
      exec_key: string;
      /**
       * Your ws session key.
       */
      session_key: string;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    namespace raw {
      /**
       * Read bounded tail text from a persisted exec stdout, stderr, or combined stream.
       * @tier 2
       * @brief Read the last lines of saved job output, defaulting to stdout.
       */
      function tail(args: {
        /**
         * Durable exec job key.
         */
        exec_key: string;
        /**
         * Your ws session key.
         */
        session_key: string;
        /**
         * Number of tail lines. Defaults to 40 and is capped.
         */
        lines?: int;
        /**
         * Stream to read. Defaults to stdout.
         */
        stream?: "stdout" | "stderr" | "combined";
      }): string;
    }
  }
}

declare namespace ws {
  namespace exec {
    namespace raw {
      /**
       * Read bytes from a persisted exec stream with offset continuation.
       * @tier 2
       * @brief Page through saved job output by byte offset.
       */
      function read(args: {
        /**
         * Durable exec job key.
         */
        exec_key: string;
        /**
         * Your ws session key.
         */
        session_key: string;
        /**
         * Maximum bytes to read. Defaults to 4096 and is capped.
         */
        limit?: int;
        /**
         * Byte offset. Defaults to 0.
         */
        offset?: int;
        /**
         * Stream to read. Defaults to stdout.
         */
        stream?: "stdout" | "stderr" | "combined";
      }): string;
    }
  }
}

declare namespace ws {
  namespace exec {
    namespace raw {
      /**
       * Search persisted exec streams with literal matching by default and opt-in regex mode.
       * @tier 2
       * @brief Search saved job output literally by default, with optional regex and context.
       */
      function grep(args: {
        /**
         * Durable exec job key.
         */
        exec_key: string;
        /**
         * Search pattern. Literal unless regex is true.
         */
        pattern: string;
        /**
         * Your ws session key.
         */
        session_key: string;
        /**
         * Context lines after each match.
         */
        after?: int;
        /**
         * Context lines before each match.
         */
        before?: int;
        /**
         * Maximum matches to return.
         */
        max_matches?: int;
        /**
         * Treat pattern as a regular expression when true.
         */
        regex?: boolean;
        /**
         * Stream to search. Defaults to stdout.
         */
        stream?: "stdout" | "stderr" | "combined";
      }): string;
    }
  }
}
