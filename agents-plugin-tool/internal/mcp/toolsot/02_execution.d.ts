// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace exec {
    /**
     * Start a durable structured command job using argv, with bounded inline output when it completes quickly (unavailable to read-only workers).
     * @tier 2
     * @brief Start a durable structured command job using argv, with bounded inline output when it completes quickly (unavailable to read-only workers).
     */
    function spawn(args: {
      /**
       * Executable argv0 to run; not a shell command line.
       */
      cmd: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Optional argv arguments.
       */
      args?: Array<string>;
      /**
       * Environment variable overlay.
       */
      env?: Record<string, string>;
      /**
       * Text stdin for the process.
       */
      stdin?: string;
      /**
       * Command working directory. Defaults to the resolved ws worktree root; relative paths resolve beneath that root.
       */
      working_dir?: string;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Run Bash via cmd. Optional profile: unlocked/no-sync remote inspection (relative cwd: existing remote workspace) with CPU circuit breaker; write authority required. Heavy work: exec.locked. Async completion wakes you; end your turn without polling.
     * @tier 0
     * @brief Run Bash via cmd. Optional profile for remote inspection; write authority required. Heavy work: exec.locked. Async completion wakes you; end your turn without polling.
     */
    function shell(args: {
      /** Session key. */
      session_key: string;
      /** Return immediately. */
      async?: boolean;
      /** Bash line. */
      cmd?: string;
      /** Legacy shell line; do not mix forms. */
      command?: string;
      /** Working dir; default root. */
      cwd?: string;
      /** Environment overlay. */
      env?: Record<string, string>;
      /** Legacy shell. */
      shell?: string;
      /** Input, then close. */
      stdin?: string;
      /** Keep input open; omit stdin. */
      stdin_open?: boolean;
      /** Legacy working dir. */
      working_dir?: string;
      /** Output bytes: default 4096, max 65536. */
      max_bytes?: int;
      /** SSH profile; omit for local. */
      profile?: string;
      /** Remote lane; default "default". Requires profile. */
      lane?: string;
      /** Remote seconds 0..3600; default 0 disables (no inheritance). Requires profile. */
      timeout_sec?: int;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Run exe and args. Optional profile: unlocked/no-sync remote inspection (relative cwd: existing remote workspace) with CPU circuit breaker; write authority required. Heavy work: exec.locked. Async completion wakes you; end your turn without polling.
     * @tier 0
     * @brief Run exe and args. Optional profile for remote inspection; write authority required. Heavy work: exec.locked. Async completion wakes you; end your turn without polling.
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
      /** Working dir; default root. */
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
      /** Remote seconds 0..3600; default 0 disables (no inheritance). Requires profile. */
      timeout_sec?: int;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Light: exec.shell/run. Always pass reason explaining why the lock is needed. cmd=Bash/any OS XOR exe+args. profile=exec.lock_profiles. sync_*,fetch_*,hold: profile; fetch_dest: fetch_paths. hold=remote slot, local run; no sync_*,fetch_*,job_breakaway. Paths root-relative. eta=Go duration. timeout_sec 0..604800 (0 off). max_bytes 4096 (max 65536). exclusive=all slots (noise-sensitive benchmarks/full-machine timing or unavoidable OOM only); priority=user first; job_breakaway=Windows.
     * @tier 0
     * @brief Heavy/contending jobs only; fast/lightweight commands use exec.shell or exec.run.
     */
    function locked(args: {
      /**
       * Always pass a brief explanation of why this job needs the lock (caller intent, not its result). Whitespace/control characters collapse to spaces; trimmed to 512 UTF-8 bytes. Optional for older callers; omitted/blank values succeed with a hint.
       */
      reason?: string;
      mode?: "run" | "hold";
      sync_mode?: "incremental" | "ephemeral";
      session_key: string;
      cmd?: string;
      exe?: string;
      args?: string[];
      cwd?: string;
      env?: Record<string, string>;
      stdin?: string;
      stdin_open?: boolean;
      async?: boolean;
      max_bytes?: int;
      profile?: string | null;
      timeout_sec?: int;
      eta?: string;
      sync_dirs?: string[];
      sync_excludes?: string[];
      fetch_paths?: string[];
      fetch_dest?: string;
      exclusive?: boolean;
      priority?: "normal" | "user";
      job_breakaway?: boolean;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Stop a running exec job and its whole process group, keeping its output.
     * @tier 0
     * @brief Stop a running exec job and its whole process group, keeping its output.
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
     * @brief Read an exec job's trailing output (default) or forward from optional from_byte, with status and byte offsets.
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
       * Optional 0-based absolute byte offset (>= 0) to read forward from. Clamps to the earliest retained byte if evicted; at or beyond the output end returns empty. Omit to read the trailing slice.
       */
      from_byte?: int;
      /**
       * Optional RE2 regex to search retained output lines (full retained buffer, or forward from from_byte). Omit for raw tail/slice.
       */
      pattern?: string;
      /**
       * Optional context lines before/after each match (0..20, default 0; requires pattern).
       */
      context_lines?: int;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * List this conversation's running and recent exec jobs.
     * @tier 0
     * @brief List this conversation's running and recent exec jobs.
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
     * @brief Write text to a running exec job launched with stdin_open: true.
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
     * Read text or a local PNG/JPEG/GIF/WebP image with matching extension and magic bytes. Images return an MCP image block plus path, mime_type, bytes and sha256 metadata; format: "json" makes the metadata a JSON object. Images are capped at 10 MiB; Claude and Pi use the Anthropic provider limit of 5 MiB base64 (3932160 raw bytes). Image pagination arguments (offset, limit, byte_offset, max_bytes) are ignored. Default text numbers lines, cuts lines at 512 bytes, and returns at most 4 KiB. Explicit JSON returns exact UTF-8 bytes (including CRLF), full-file lowercase SHA-256 and continuation cursors; files over the 64 MiB scan cap and invalid UTF-8 chunks are refused. Other binary files are refused in either format.
     * @tier 2
     * @brief Read text lines or a bounded local PNG/JPEG/GIF/WebP image with metadata.
     */
    function read(args: {
      /**
       * The file to read. A relative path resolves beneath the session's worktree root; an absolute path is read as given.
       */
      path: string;
      /**
       * Your ws session key.
       */
      session_key: string;
      /**
       * Ignored for images. How many lines to return. Text: default 200, at most 2000. JSON: no line limit by default; a positive value limits lines touched, without the 2000 clamp.
       */
      limit?: int;
      /**
       * Ignored for images. How many lines to skip before the first returned line. Defaults to 0.
       */
      offset?: int;
      /**
       * Default text. Images return metadata {path, mime_type, bytes, sha256} plus an MCP image block. Text JSON returns {path, content, offset, byte_offset, lines_returned, total_lines, truncated, next_offset?, next_byte_offset?, sha256}. path is absolute. A trailing newline adds no line. next_offset appears iff truncated; next_byte_offset appears only for an intra-line split, relative to that line's start. Direct MCP: JSON text; ws/do: object.
       */
      format?: "text" | "json";
      /**
       * Ignored for images. Text JSON only. Chunk byte budget: default 65536, clamped to [1, 262144]. Chunks end at line boundaries unless their first line segment alone exceeds the budget; that segment splits at the largest UTF-8 rune boundary within the budget. A budget too small for the next rune is refused.
       */
      max_bytes?: int;
      /**
       * Ignored for images. Text JSON only. Byte position within line offset; default 0. Must be nonnegative, less than that line's byte length (0 at EOF), and on a UTF-8 rune boundary. Resume with next_offset and next_byte_offset (or 0 when omitted).
       */
      byte_offset?: int;
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * Search text files with an RE2 expression. Legacy calls return the same path:line:text output (100 matches, 4 KiB); binary files and .git directories are skipped. Optional modes, context and paging use the existing scan caps (10000 files, 256 MiB, 100000 entries, 8 MiB per file, 25 seconds). For broad searches over large Git-tracked trees, narrow path or glob, or use git.search when listed. respect_gitignore defaults to true; when enabled, scoped .gitignore and repository info/exclude rules apply, but global core.excludesFile is not read.
     * @tier 2
     * @brief Search text files with optional context, file/count modes, and structured paging.
     */
    function grep(args: {
      /** Regular expression (RE2 syntax), or exact text when literal is true. */
      pattern: string;
      /** File or directory, absolute or relative to the session root. */
      path: string;
      /** Your ws session key. */
      session_key: string;
      /** Basename glob; supports {a,b}, comma lists, and !negation (e.g. *.go,!*_test.go). */
      glob?: string;
      /** Defaults to content. files returns matching paths; count returns the number of matching lines per matching file. */
      mode?: "content" | "files" | "count";
      /** Context lines before each match in content mode; clamped to 0..20. */
      before?: int;
      /** Context lines after each match in content mode; clamped to 0..20. */
      after?: int;
      /** Case-insensitive matching; defaults to false. */
      case_insensitive?: boolean;
      /** Quote the pattern as literal text before matching; defaults to false. */
      literal?: boolean;
      /** Apply scoped Git ignore rules; defaults to true; pass false to include ignored files. Ignored directories are not descended; a negation cannot re-include their children. */
      respect_gitignore?: boolean;
      /** Records to skip (matching lines in content mode, matching files otherwise); default 0. */
      offset?: int;
      /** Records per page; default 100, maximum 1000. */
      limit?: int;
      /** Defaults to text (4 KiB). JSON returns an object string { root: string, mode: "content" | "files" | "count", matches?: Array<{ path: string, line: number, text: string, before?: Array<{ line: number, text: string }>, after?: Array<{ line: number, text: string }> }>, files?: Array<{ path: string, count?: number }>, truncated: boolean, next_offset?: number, notes?: string[], scan_stopped?: boolean, scan_frontier?: string, scan_stats?: { bytes_read: number, files_scanned: number, entries_visited: number, stop_reason?: string } }. Scan caps report a partial-search frontier notice; scan_stopped, scan_frontier (slash-relative to the search path), and scan_stats are present only on scan stops, distinct from pagination. Counts include ignore-file reads. root is the session root; paths are relative to it when beneath it, otherwise absolute. JSON line text is cut at 4096 bytes on a rune boundary and noted. next_offset is present only when more records were found; scan limits may set truncated without a continuation. Direct MCP: JSON text; ws/do: object.
       */
      format?: "text" | "json";
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * Recursively discover files, directories and symlinks, sorted by base-relative slash-separated path. Skips .git and never descends symlinked directories. Scoped .gitignore and repository info/exclude rules apply by default; global core.excludesFile is not read. Ignored directories are not descended, so a negation cannot re-include their children. Scans stop at 25 seconds or 100000 entries; ignore reads also consume the file/byte caps, and unreadable or >1 MiB ignore files are skipped.
     * @tier 2
     * @brief Find paths recursively with glob patterns, Git ignore rules and sorted paging.
     */
    function glob(args: {
      /** Base-relative slash-separated pattern, with recursive ** segments and suffix alternatives such as {ts,js}. * and ? do not cross /; a whole ** segment matches zero or more segments; [...] classes and single-level {a,b} alternatives are supported (no nested braces). */
      pattern: string;
      /** Base directory; defaults to the session root. Relative paths resolve beneath that root; absolute paths are used as given. Rig Studio confines this directory to its pack root. */
      path?: string;
      /** Your ws session key. */
      session_key: string;
      /** Defaults to true. Set false to include ignored paths. */
      respect_gitignore?: boolean;
      /** Entries per page; default 200, maximum 2000. */
      limit?: int;
      /** Sorted entries to skip; default 0. */
      offset?: int;
      /** Defaults to text (one path per line, directories ending in /, at most 4 KiB). JSON returns an object string { root: string, entries: Array<{ path: string, is_dir: boolean, is_symlink: boolean, size?: number, mtime?: string }>, truncated: boolean, next_offset?: number }. root is the resolved base, paths have no markers, and size/mtime use Lstat semantics (RFC3339 UTC) for non-directories. next_offset exists only when more matches were found; scan limits may set truncated without it. Direct MCP: JSON text; ws/do: object.
       */
      format?: "text" | "json";
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * List a directory's entries, sorted; glob filters names. Default text marks directories with / and symlinks with @, returning at most 500 entries and 4 KiB. Explicit JSON returns structured entries, bounded by the 10000-entry directory scan cap.
     * @tier 2
     * @brief List a directory's entries, sorted, with a trailing / on directories; glob filters names.
     */
    function list(args: {
      /**
       * The directory to list. A relative path resolves beneath the session's worktree root; an absolute path is read as given.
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
      /**
       * Defaults to text. format: "json" returns a JSON object string { path: string, entries: Array<{ name: string, is_dir: boolean, is_symlink: boolean, size?: number, mtime?: string }>, truncated: boolean }. path is the resolved absolute path; names have no markers; non-directory size and mtime use Lstat semantics (RFC3339 UTC; symlink size/mtime describe the link). truncated indicates the scan cap; the text reply budget does not apply. Direct MCP: JSON text; ws/do: object.
       */
      format?: "text" | "json";
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * Apply unique, non-overlapping exact text replacements to a file and return a unified diff.
     * @tier 0
     * @brief Apply unique, non-overlapping exact text replacements to a file and return a unified diff.
     */
    function edit(args: {
      /**
       * File to edit, absolute or relative to your working directory.
       */
      path: string;
      /**
       * @minItems 1
       */
      edits: Array<{
        /**
         * Text to replace, occurring exactly once in the original file.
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
      /**
       * Defaults to text. format: "json" returns a JSON object string { path, changed, replacements, sha256, diff }.
       */
      format?: "text" | "json";
    }): string;
  }
}

declare namespace ws {
  namespace fs {
    /**
     * Create a file and any missing parent directories, or replace an existing file's entire contents.
     * @tier 0
     * @brief Create a file and any missing parent directories, or replace an existing file's entire contents.
     */
    function write(args: {
      /**
       * File to write, absolute or relative to your working directory.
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
      /**
       * Defaults to text. format: "json" returns a JSON object string { path, created, bytes, sha256 }.
       */
      format?: "text" | "json";
    }): string;
  }
}

declare namespace ws {
  namespace web {
    /**
     * Fetch one public HTTP or HTTPS URL and return bounded readable text (HTML reduced to text, private and loopback addresses refused, no cookies or credentials sent).
     * @tier 2
     * @brief Fetch one public HTTP or HTTPS URL and return bounded readable text.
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
     * @brief Delegate external web research to an isolated web-only helper, inline or promoted to background.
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
     * Return lifecycle status and stream sizes for a durable exec job.
     * @tier 2
     * @brief Return lifecycle status and stream sizes for a durable exec job.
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
     * Return terminal exec job metadata and at most the fixed 4096-byte inline output budget; positive timeout_seconds waits for completion.
     * @tier 2
     * @brief Return terminal exec job metadata and at most the fixed 4096-byte inline output budget; positive timeout_seconds waits for completion.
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
      /**
       * Maximum seconds to wait for a running job to become terminal. Omit or set 0 for non-blocking behavior.
       */
      timeout_seconds?: number;
    }): string;
  }
}

declare namespace ws {
  namespace exec {
    /**
     * Best-effort terminate a running exec job while preserving partial output.
     * @tier 2
     * @brief Best-effort terminate a running exec job while preserving partial output.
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
       * @brief Read bounded tail text from a persisted exec stdout, stderr, or combined stream.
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
       * @brief Read bytes from a persisted exec stream with offset continuation.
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
       * @brief Search persisted exec streams with literal matching by default and opt-in regex mode.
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
