// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace code {
    /**
     * Search the session worktree's Tree-sitter code index: a file or directory symbol outline when pattern is omitted, definition lookup by name or signature, and AST-classified usages (calls, imports, type references) or code/comment/string zones of live text matches. For literal text, regex, strings, logs and comments use fs.grep. Without pattern (or with an empty one) the reply outlines the definitions under path (glob narrows a directory) in path and line order: definition kinds only (kind defaults to def), limit defaults to 100, and no text tier runs. Usage and zone kinds need a pattern. With pattern (RE2; literal and case_insensitive honored), definition kinds match the fields match_in selects, limit defaults to 20 (max 1000), and offset/next_offset page over confirmed (tier 1), candidate (tier 2), then text (tier 3) rows, exactly unless index_status is set or a note reports lower bounds. Tier 3 text matches fill a short page only for in-scope files the index does not extract (other languages, files over 2 MiB), files that failed to parse and, for definition queries, files where extraction was truncated, or for every in-scope file while the index is degraded (index_status set), a row cap, the candidate-file cap or an early exit cut the classified search short, more files failed to parse or were truncated than are tracked by path, or respect_gitignore=false holds; when tier 3 is skipped or narrowed a note points to fs.grep for raw text. Usage, zone and tier 3 file listings exclude common binary extensions unless path names such a file directly. When classified rows fill the page the text tier is skipped (text: not_counted; JSON omits counts.text and sets text_counted false). Text replies have YAML frontmatter (query, kind, counts, showing, next_offset, index_status when degraded, notes, tip), @path groups of start-end signature lines (usage and zone rows show the line tagged with their kind or [syntactic-call]/[possible-call]; text hits as line: text) and a +N possible / +M text footer. JSON has counts, files, cols (fi file index, s start, e end, k kind or text, t tier, qname: the callee or target identifier for usage rows, sig: the line text for tier 3 and usage and zone rows), rows, meta keyed by row index, next_offset, text_counted, index_status and notes. index_status downloading, offline, disabled or partial means definitions or classified rows may be missing while text matches still answer. Counts become lower bounds, with a note, when scoped definitions or usage rows reach the 50000-row cap, usage and zone kinds exceed the cap of 200 matching classifiable code files (the 201st triggers it; classification does not read non-code files, though git's prefilter still searches them) or stop early once tier 1 rows pass offset+limit, or the text scan skips files (over 8 MiB, unreadable or changed), stops at its 256 MiB budget, or stops at its 3s time limit. That limit covers only the text tier (git file listing included), not the index refresh wait or usage classification; after it, more matches may follow even on an empty page or one without next_offset. Text-hit lines are capped at 1024 bytes plus an ellipsis even in ws/do; otherwise direct text stops at whole rows within 4 KiB and direct JSON stops at whole rows within its byte budget, both with next_offset and a note, while ws/do keeps rows whole and fails oversized replies. respect_gitignore=false widens the text tier and usage and zone candidates, never definitions, to ignored untracked files. code.symbols needs the session root's git worktree and refuses paths outside it, inside .git or in nested repositories.
     * @wireDesc Tree-sitter symbols: omit pattern for a file/dir outline; with pattern find definitions, or AST-classified calls/imports/refs and code/comment/string zones. Line-range rows, limit 20 (outline 100). Raw text: fs.grep.
     * @returnShape SymbolGrep;
     * type SymbolGrep = { counts: { confirmed: number; exact: number; candidates: number; text?: number }; files: string[]; cols: string[]; rows: [number, number, number, string, 1 | 2 | 3, string, string][]; meta?: Record<string, Record<string, unknown>>; next_offset?: number; text_counted: boolean; index_status?: "downloading" | "offline" | "disabled" | "partial"; notes: string[] }
     * @tier 1
     * @brief Outline symbols, find definitions, or AST-classify calls and references.
     */
    function symbols(args: {
      /** Your ws session key. */
      session_key: string;
      /**
       * RE2 pattern; exact text if literal=true. Omit for an outline of path. Definition kinds match the symbol fields match_in selects. Usage and zone kinds match source lines, not symbol names: ^ and $ are the line's ends, a match is classified after its leading spaces and tabs, and \bName\b finds a name anywhere in a line. One exception: for usage kinds, ^Name$ or ^(A|B)$ made of plain identifiers (without literal=true) selects rows whose callee or target identifier is exactly that name, following case_insensitive; zone kinds in the same call still match whole lines. Any other anchored pattern that finds no usage or zone row adds a note.
       * @wireDesc RE2 pattern; exact text if literal=true. Omit for an outline of path. Usage and zone kinds match source lines.
       */
      pattern?: string;
      /** File or directory; absolute, or root-relative unless split. Defaults to the session root. */
      path?: string;
      /** Basenames, or with / from the search root; **, {a,b}, commas, !exclusions. */
      glob?: string;
      /**
       * Symbol kind or list of kinds; default def. Group A definitions come from the code index: def matches every definition kind; fn, method, type, const, var, macro and test narrow to one. Group B usages (pattern required): possible_call, import, type_ref and ref; each hit takes one kind by priority possible_call > import > type_ref > ref, and ref matches all four. Group C zones (pattern required): code, comment or string, the zone of the match's first byte after leading spaces and tabs, or of its final identifier for a dotted match. Groups B and C run a hybrid text prefilter (git grep) plus on-demand AST classification of up to 200 candidate files in path order; classification stops early once tier 1 rows pass offset+limit, and the file cap or an early exit makes counts lower bounds with a leading note. possible_call rows are [syntactic-call] (tier 1, direct call expressions) or [possible-call] (tier 2: indirect, callback, macro or ERROR-touching), syntactic rather than resolved; a dotted match such as obj\.Method classifies its final identifier. Other usage and zone rows are tier 1, or tier 2 near ERROR or MISSING nodes. Tuned languages: go, typescript, tsx, javascript and python; other code grammars classify generically; other files are searched as text only. Arrays may mix groups: rows are unioned, sorted by tier, path, start, end and kind, and deduplicated.
       * @wireDesc def(default)|type|fn|...; possible_call|ref|import|type_ref need pattern
       * @rawSchema {"anyOf":[{"type":"string","enum":["def", "fn", "method", "type", "const", "var", "macro", "test", "possible_call", "import", "type_ref", "ref", "code", "comment", "string"]},{"type":"array","items":{"type":"string"}}]}
       */
      kind?: ("def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test" | "possible_call" | "import" | "type_ref" | "ref" | "code" | "comment" | "string") | Array<"def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test" | "possible_call" | "import" | "type_ref" | "ref" | "code" | "comment" | "string">;
      /**
       * Symbol fields pattern matches for definition kinds (Group A): name (name and qualified name, default), signature, or all of them. Without a definition kind, signature and all are argument errors and name is a no-op; arrays mixing definition and usage or zone kinds apply it to definitions only, with a note.
       * @wireDesc definitions only
       */
      match_in?: "name" | "signature" | "all";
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
       * Default true. false widens the text tier and usage and zone candidates, never definitions, to ignored untracked files.
       * @wireOmit
       */
      respect_gitignore?: boolean;
      /**
       * Rows to skip; default 0. Resume with next_offset.
       * @wireOmit
       */
      offset?: int;
      /**
       * Page size: default 20, or 100 for an outline; max 1000.
       * @wireOmit
       */
      limit?: int;
      /**
       * Defaults to text even in ws/do. Set format: "json". Direct MCP: JSON text; ws/do: object.
       * @wireOmit
       */
      format?: "text" | "json";
    }): string;
  }
}
