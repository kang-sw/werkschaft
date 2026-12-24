---
title: "낙관적 레이어드 Tree-sitter 심볼 인덱스 및 특수 fs.grep 에픽"
related:
  261203-research-ws-code-review-graph-go-port-and-roi: verified findings and confirmed decisions (Outcome Ledger)
  261203-epic-local-file-indexer-werk-sandbox: sibling local document/FTS indexer (separate DB boundary per performance.md)
sage-review-design: required
---

# Optimistic Layered Tree-sitter Symbol Index and Special fs.grep Epic

## Scope

- A daemon-held, pure-Go (`CGO_ENABLED=0`) Tree-sitter symbol index in `ws-mcp`: central SQLite (WAL + FTS5) store keyed by git `blob_oid`, shared across all worktrees of one clone, with a per-worktree dirty overlay.
- Additive typed `fs.grep` symbol mode (`symbol_kind`, `match_in`) with the compact grouped text format and interned tabular JSON format agreed in `261203-research-ws-code-review-graph-go-port-and-roi`.
- Three-tier optimistic recovery for C/C++ (Tier 1 confirmed AST, Tier 2 macro/preproc/`ERROR` candidates, Tier 3 text fallback) with always-on degradation notices.
- Warm-refresh latency reduction and native Windows V3 verification.

## Non-Scope

- LSP-backed or per-worktree daemon indexing; Python `code-review-graph` bundling.
- Neural embeddings / HNSW / semantic RAG in the core index.
- `code.outline` / `code.impact` tools and JS global-alias binding (`BoardScroll.pin`); these remain non-authoritative proposals in the research ticket.
- Reusing or modifying `ext-cache.sqlite` or `indexer/index.db`.

## Child Tickets

1. `Planned: Slice 1 — Core blob_oid layered SQLite store + per-worktree dirty overlay + Go/TS fs.grep(symbol_kind) and grouped output format`
   - No prerequisite. Establishes the daemon-held central WAL+FTS5 store; `--git-common-dir` `.git`-file-safe resolution; `git ls-tree` + `cat-file --batch` with zero working-tree opens for clean files; `git status --porcelain=v1 -z -uall` dirty overlay; pinned FTS-first `CROSS JOIN`; vendored/minified exclusion; additive T0 `fs.grep` `symbol_kind` + optional `match_in`, `limit: 20`; YAML frontmatter + `@file` + `start-end` + `-::member` text layout; interned tabular `files[] + cols[] + rows[][]` JSON layout; always-on `+N/+M` Tier-2/3 degradation notices; and the T0 compatibility scenario-sheet citation. Also owns the external grammar pack downloader per `(24)=b` (self-hosted immutable release tag, embedded SHA-256, atomic staging, mirror/local override, `LoadLanguage` errors-as-values, Tier-3 fallback with `index_status` while downloading/offline), and the child-ticket decision on the compiled scanner subset (Core9 / curated ~15-20 vs Core100) plus measuring a `grammars/runtime`-only import against the aggregate `grammars` catalog.
2. `Planned: Slice 2 — Custom C/C++ extractor + mandatory 3-tier optimistic recovery + file-wrapping guard exemption`
   - Blocked by Slice 1. Builds a custom C/C++ extractor because `FactProgram` returns 0 defs for C/C++/Rust; fixes `reference_declarator`; adds a >90% file-wrapping `#ifndef` config-guard exemption that keeps Tier 1 with a `guarded` flag; Tier-2 macro/preproc/`ERROR` recovery heuristics; always-on Tier-3 text fallback; explicit `has_error` telemetry.
3. `Planned: Slice 3 — Warm git-status floor reduction + native Windows V3 verification`
   - Blocked by Slice 1 and Slice 2. Reduces the ~130-200 ms `git status` warm-refresh floor via watcher/cached dirty state and executes native Windows V3/Defender file-op and latency baseline verification per `ai-docs/manuals/performance.md`.

## Cross-Child Decisions

Owner-confirmed only; evidence in `261203-research-ws-code-review-graph-go-port-and-roi` `## Outcome Ledger`.

- `(01)=b`: build a bounded Go-native optimistic layered Tree-sitter + SQLite core (spike validated it). Rejected: dogfooding upstream Python `code-review-graph` first; Python fork/subprocess/MCP bundling.
- `(06)=a`: parser engine is `gotreesitter` (pure Go, `CGO_ENABLED=0`) with a custom extractor and mandatory three-tier degradation. Rejected: LSP-as-default per-worktree indexing; neural embeddings/HNSW in the core index.
- `(07)=a`: ship kind-filtered symbol search first as additive typed `fs.grep` parameters (Go/TS first, C/C++ as optimistic candidates), always-on degradation notices, and the central `blob_oid`-keyed multi-worktree DB. Rejected: URL query micro-language inside `kind`; hard `explore` `fs.read` gating.
  - Additive typed `fs.grep` params (T0, zero URL micro-language):
    - `symbol_kind?: "any" | "function" | "method" | "type" | "variable" | "macro"` (or array of those)
    - optional `match_in?: "name" | "signature" | "comment" | "all"` (defaults to `"name"` when `symbol_kind` is set)
    - Default `limit: 20` in `symbol_kind` mode (vs `100` in raw text grep)
- `(22)=a`: this epic is placed at `ai-docs/tickets/todo/261225-epic-optimistic-layered-treesitter-symbol-grep.md`, linked to `261203-research-ws-code-review-graph-go-port-and-roi`, as a board-level epic with the three slices above.
- `(23)=a`: output format is compact language-agnostic YAML frontmatter (immune to 4 KiB tail truncation) + `@relative/path` grouping + 1-based `start-end` spans (feeding `fs.read(path, start_line, end_line)`) + `-::member` continuation + body-elided signatures + language-neutral `[meta]` tags. Rejected: language-specific `//`/`#` text headers; object-per-symbol JSON (~237 B/row).

  Literal text examples:

  ```text
  ---
  query: "CompactRange"
  symbol_kind: [function, method]
  counts: {confirmed: 49, exact: 12, candidates: 33, text: 1163}
  showing: "1..4 (confirmed)"
  next_offset: 4
  tip: "fs.read(path, start, end) for body; drop symbol_kind for raw text"
  ---
  @db/db_impl/db_impl_compaction_flush.cc
    1211-1268  Status DBImpl::CompactRange(const CompactRangeOptions& options, ColumnFamilyHandle* cf, ...);
    1270-1312  -::CompactRange(const CompactRangeOptions& options, const Slice* begin, const Slice* end);
  @include/rocksdb/db.h
    2146-2150  virtual Status DB::CompactRange(const CompactRangeOptions& options, ...) = 0;  [decl 5L doc:14L]
  @db/db_impl/db_impl.h
     698-702   Status DBImpl::CompactRange(...) override;  [decl 5L]
  ```

  ```text
  ---
  query: "ImRect"
  symbol_kind: [type]
  counts: {confirmed: 0, candidates: 9, text: 383}
  showing: "1..2 (candidates)"
  parse_errors: {files: 64, total: 1978, note: "export/preproc macros"}
  tip: 'fs.read("imgui_internal.h", 630, 668); symbol_kind=["method"] pattern="ImRect"'
  ---
  @imgui_internal.h
     630-668   struct ImRect { .. }  [macro-type 39L doc:2L +18 methods]
     670-671   -::Contains(const ImVec2& p) const;  [parent-ctx]
  ```

  Literal `format: "json"` interned tabular schema (~83 B/row, -65% vs ~237 B/row object-per-symbol, vs ~81 B/row pure columnar):

  ```json
  {
    "counts": { "confirmed": 49, "exact": 12, "candidates": 33, "text": 1163 },
    "files": ["db/db_impl/db_impl_compaction_flush.cc", "include/rocksdb/db.h"],
    "cols": ["fi", "s", "e", "k", "t", "qname", "sig"],
    "rows": [
      [0, 1211, 1268, "method", 1, "DBImpl::CompactRange", "Status DBImpl::CompactRange(...)"],
      [1, 2146, 2150, "method", 1, "DB::CompactRange", "virtual Status DB::CompactRange(...) = 0"]
    ],
    "meta": { "1": { "decl": true, "doc_lines": 14 } },
    "next_offset": 2,
    "notes": []
  }
  ```

- `(24)=b`: external gotreesitter grammar blobs (`-tags grammar_blobs_external`, 0 embedded `.bin` blobs in `ws-mcp`). Version-pinned immutable grammar packs are hosted on our own `kang-sw/werkschaft` GitHub Release tag (e.g. `grammar-assets-gotreesitter-v0.59.0`, matching the `companion-assets-v1` precedent; never attached to per-release `ws-mcp` assets, never mutating a published tag). The daemon performs a one-time HTTPS-only download with embedded SHA-256 verification and atomic staging rename (matching `internal/wscomputeruse/install.go`) into the machine-shared cache `<CacheBase>/grammars/gotreesitter-v<ver>/` (respecting `$WS_CACHE_HOME`, shared across repos on the host), with an optional HTTPS mirror URL and local directory override for corporate/airgapped hosts. Runtime loads verified blobs via errors-as-values `grammarruntime.LoadLanguage(name, data)` (never the panicking `grammars.XLanguage()` / poisoned `sync.Once`), so startup never blocks and Tier 3 (`git grep`) serves immediately with explicit `index_status` metadata while downloading or offline. Rejected: embedding Core100 (+8.69 MiB) or all-206 (+15.59 MiB) `.bin` blobs into every `ws-mcp` binary; third-party external download URLs; attaching immutable grammar packs to per-release `ws-mcp` tags; calling panicking `grammars.XLanguage()` in external-blob mode.
- `(25)=ok`: central immutable `blob_oid` SQLite DB at `~/.cache/ws@<repo>/code-index.sqlite` (separate from `ext-cache.sqlite` and `indexer/index.db`), cold parse worker cap `min(4, NumCPU)` to respect the daemon RSS budget. Rejected: storing the central DB under `.git/.wscache/`; unconstrained `NumCPU` cold parse workers (704-790 MB peak RSS at 16 workers).
- `(26)=ok`: epic placement/stem `todo/261225-epic-optimistic-layered-treesitter-symbol-grep`, `261203` promoted `idea/` -> `todo/`, and T0 transparent compatibility posture (additive `fs.grep` args and additive regenerable index DB).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md
- Convention: ai-docs/manuals/ws-mcp.md
- Convention: ai-docs/manuals/release-compatibility.md
- Convention: ai-docs/manuals/performance.md
- Convention: ai-docs/manuals/testing.md
- Steady-state <= 3 resident `ws-mcp` processes (Rule 6; zero sidecar daemons or per-worktree LSP processes).
- Pure-Go `CGO_ENABLED=0` cross-platform portability (macOS & Windows PE32+).
- Grammar packs: self-hosted immutable version-pinned release tag (e.g. `grammar-assets-gotreesitter-v0.59.0`) never attached to per-release `ws-mcp` assets, preserving the `ws-canary.yml:498` 33-asset guard; blob format (`BlobRuntimeVersion = 2`) and Go external scanners are coupled to the `go.mod` gotreesitter version, so the pack tag must match it. `modernc.org/sqlite v1.30.2` is already in `agents-plugin-tool/go.mod:19` (0 MiB incremental SQLite cost; stripped external-blob build is ~+7.5 to +11.1 MiB over sqlite-only).
- Separate SQLite DB boundary: never reuse `ext-cache.sqlite` or `indexer/index.db`; strictly local disk (never SMB/NAS).
- Day-1 prior-art invariants: resolve `--git-common-dir` (never `.git.is_dir()`), `git status --porcelain=v1 -z -uall`, 1-based line spans (`start_line >= 1`, `end_line >= start_line`), pinned FTS-first `CROSS JOIN`, zero silent 0-result traps, `parser_version` cache invalidation key (`engine@ver+extractor-ver`).

## Completion Criteria

- Done: all three child slices are done; `fs.grep(symbol_kind)` returns the agreed text/JSON formats for Go/TS/C/C++ with Tier-2/3 degradation notices and no silent 0-result; multi-worktree attach reuses clean blobs with zero working-tree opens for clean files; native Windows V3 baseline is recorded.
- Dropped: the Go-native index is superseded by another owner-approved symbol-search approach, or Slice 1 shows the recall/latency contract cannot be met.
- Deferred: Slice 2 (C/C++) or Slice 3 may be deferred while Go/TS Slice 1 ships, if the owner confirms.
