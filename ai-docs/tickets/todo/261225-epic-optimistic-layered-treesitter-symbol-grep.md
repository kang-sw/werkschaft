---
title: "낙관적 레이어드 Tree-sitter 심볼 인덱스 및 특수 fs.grep 에픽"
related:
  261203-research-ws-code-review-graph-go-port-and-roi: verified findings and confirmed decisions (Outcome Ledger)
  261203-epic-local-file-indexer-werk-sandbox: sibling local document/FTS indexer (separate DB boundary per performance.md)
  261225-feat-code-index-rust-3tier-extractor: Rust extractor split out of Slice 3 per (55)=a (todo/)
  261225-bug-wsruntime-loadlanguage-postdecode-repairs: urgent standalone P0 grammar loader fix per (67)=a
  261226-feat-code-symbols-tool-split-and-fixes: dedicated ws/code.symbols tool split out of fs.grep plus benchmark-7683 fixes per (7706)=a / (7708)=a (todo/)
sage-review-design: completed
sage-review-design-reviewed: d1959d1d0054def6
---

# Optimistic Layered Tree-sitter Symbol Index and Special fs.grep Epic

## Scope

- A daemon-held, pure-Go (`CGO_ENABLED=0`) Tree-sitter symbol index in `ws-mcp`: central SQLite (WAL + FTS5) store keyed by git `blob_oid`, shared across all worktrees of one clone, with a per-worktree dirty overlay.
- One additive typed `fs.grep` `kind` parameter (15-kind unified enum) plus `match_in`, with the compact grouped text format and interned tabular JSON format agreed in `261203-research-ws-code-review-graph-go-port-and-roi`:
  - Group A definitions (8 kinds) served from the SQLite `blob_oid` index.
  - Group B usage/call-sites (4 kinds) and Group C lexical zones (3 kinds) served by a hybrid fast text prefilter plus parallel on-demand AST classification, with no extra SQLite schema.
- Three-tier optimistic recovery for C/C++ and Rust (Tier 1 confirmed AST, Tier 2 macro/preproc/`ERROR`/proc-macro candidates, Tier 3 text fallback) with always-on degradation notices.
- Warm-refresh latency reduction and native Windows V3 verification.

## Non-Scope

- LSP-backed or per-worktree daemon indexing; Python `code-review-graph` bundling.
- Neural embeddings / HNSW / semantic RAG in the core index.
- `code.outline` / `code.impact` tools and JS global-alias binding (`BoardScroll.pin`); these remain non-authoritative proposals in the research ticket.
- Reusing or modifying `ext-cache.sqlite` or `indexer/index.db`.
- `field` and `export` kinds (deferred out of v1).

## Child Tickets

1. Slice 1 — `261225-feat-code-index-core-and-symbol-grep` (status: `.done/`; merged `55076afdab`, sweep closed `cb8b726736`, close `dc5490303f`)
   - Landed: core `blob_oid` layered SQLite store in `internal/wscodeindex`, lean external Core98 grammar loader (`gotreesitter-core98-v0.59.0.tar.gz`) with local MIT-only `./third_party/gotreesitter-runtime`, global-only `code_index.*` config keys, Go/TS/TSX/JS/Python Group A definition extractor (`extract.go`, `extract_generic.go`), and the additive T0 `fs.grep` `kind` (Group A values) + `match_in` surface with grouped text and interned tabular JSON output, Tier 3 fallback, and `release-compatibility.md` Row 88 (`ai-docs/manuals/release-compatibility.md:290` after the `8d2f46158a` released-baseline rule, T0; cite by row number).
   - Generic AST extractor (`extract_generic.go`) already extracts basic C/Rust definitions and recurses through `#ifndef`; real legacy C++ recall still needs Office PC empirical measurement.
2. Slice 2 — `261225-feat-fs-grep-hybrid-usage-and-lexical-kinds`
   - Status: `ready/` (landed on `develop` `57229b62`). Additively extends `kind` with Group B (`possible_call`, `import`, `type_ref`, `ref`) and Group C (`code`, `comment`, `string`) via the hybrid prefilter + on-demand AST path.
3. Slice 3 — `261225-feat-code-index-cpp-rust-3tier-extractor`
   - Promoted to `ready/` on `docs/261225-slice3-ready` (populated `## Prior Decisions` / `## Route Facts`), narrowed to C/C++ only per `(55)=a` (stem kept to preserve sibling links and `git log --grep` continuity); the Deferral Gate is satisfied by the Office PC C++ benchmark and Slice 4's `ready/` promotion (`0e10ff2a52`, landed on `develop` by `e34b2d09`). Scope per `(62)`-`(64)=a`: unconditional `.h`/`.H` -> `cpp` override in hand-written `grammar.go`, dedicated `extract_cpp.go` (`reference_declarator` fix for the `T& foo()` 0/18 blind spot, header function/method prototypes, templates/namespaces/`typedef`, file-wrapping header guard exemption), length-preserving macro-masked retry emitting Tier 1 with `macro_masked`, and a per-language `parser_version` revision (T0, Row 88 note).
   - Rust split (`(55)=a`): `261225-feat-code-index-rust-3tier-extractor` (`todo/`; promoted to `ready/` on 2026-12-26, then parked back in `todo/` the same day per `(7706)=a` until `261226-feat-code-symbols-tool-split-and-fixes` lands and a re-benchmark proves positive ROI), gated on the urgent standalone P0 loader bugfix `261225-bug-wsruntime-loadlanguage-postdecode-repairs` (`(67)=a`) and a clean post-P0 Office Rust re-measurement; remaining known scope is R4b macro-wrapped items (0/6).
4. Slice 4 — `261225-feat-code-index-warm-refresh-and-win-v3-verify`
   - Office PC Windows V3 benchmarks satisfied the `(48)=a` deferral gate; promoted to `ready/` (`0e10ff2a52`, landed on `develop` by `e34b2d09`) ahead of Slice 3 per `(54)=a`, with decisions `(60)=a` and `(61)=a` settled in the ticket. Scope per `(56)`-`(58)=a`: in-process warm HEAD fast path, two-stage T0 SQLite optimization, cross-platform `ws` dirty-hint/prefetch with a Windows-only subtree watcher, and native Windows V3 verification.
5. Slice 5 — `261226-feat-code-symbols-tool-split-and-fixes` (`todo/`, promoting to `ready/`)
   - Per `(7706)=a` / `(7708)=a`: moves symbol search out of `ws/fs.grep` (`kind` / `match_in` removed cleanly; T0-exempt because Row 88 is unreleased as of `v0.56.2`) into the dedicated `@tier 2` tool `ws/code.symbols` with an optional-`pattern` outline mode; fixes the benchmark-7683 defects (forced whole-repo text backfill and per-clone serial queue, unbounded direct JSON size, dotted `possible_call` receiver classification); adds a 2-line `explore` routing rule. Supersedes the `fs.grep`-hosted surface of `(07)=a` / `(29)=a` as the public entry point; the 15-kind enum and output formats carry over. The Rust child stays parked in `todo/` until this lands and a re-benchmark proves positive ROI.

## Cross-Child Decisions

Owner-confirmed only; evidence in `261203-research-ws-code-review-graph-go-port-and-roi` `## Outcome Ledger`.

- `(01)=b`: build a bounded Go-native optimistic layered Tree-sitter + SQLite core (spike validated it). Rejected: dogfooding upstream Python `code-review-graph` first; Python fork/subprocess/MCP bundling.
- `(06)=a`: parser engine is `gotreesitter` (pure Go, `CGO_ENABLED=0`) with a custom extractor and mandatory three-tier degradation (Tier 1 Confirmed AST -> Tier 2 Possible Candidates -> Tier 3 Raw Text). Rejected: LSP-as-default per-worktree indexing; neural embeddings/HNSW in the core index.
- `(07)=a`: ship kind-filtered symbol search first as additive typed `fs.grep` parameters, always-on degradation notices, and the central `blob_oid`-keyed multi-worktree DB. Default `limit: 20` in symbol/kind mode vs `100` in raw text mode. Rejected: URL query micro-language inside `kind`; hard `explore` `fs.read` gating. Refined and superseded by `(28)=a` and `(29)=a`: the parameter is named `kind` (not `symbol_kind`) and uses the 15-kind enum below instead of the original 6-value draft.
- `(22)=a`: this epic is placed at `ai-docs/tickets/todo/261225-epic-optimistic-layered-treesitter-symbol-grep.md`, linked to `261203-research-ws-code-review-graph-go-port-and-roi`, as a board-level epic. Expanded from three slices to four by `(31)=a`.
- `(23)=a`: output format is compact language-agnostic YAML frontmatter (immune to 4 KiB tail truncation) + `@relative/path` grouping + 1-based `start-end` spans (feeding `fs.read(path, start_line, end_line)`) + `-::member` continuation + body-elided signatures + language-neutral `[meta]` tags. Rejected: language-specific `//`/`#` text headers; object-per-symbol JSON (~237 B/row). The literal examples below use `kind:` per `(29)=a`.

  Literal text examples:

  ```text
  ---
  query: "CompactRange"
  kind: [fn, method]
  counts: {confirmed: 49, exact: 12, candidates: 33, text: 1163}
  showing: "1..4 (confirmed)"
  next_offset: 4
  tip: "fs.read(path, start, end) for body; drop kind for raw text"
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
  kind: [type]
  counts: {confirmed: 0, candidates: 9, text: 383}
  showing: "1..2 (candidates)"
  parse_errors: {files: 64, total: 1978, note: "export/preproc macros"}
  tip: 'fs.read("imgui_internal.h", 630, 668); kind=["method"] pattern="ImRect"'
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

- `(24)=b`: external gotreesitter grammar blobs (0 embedded `.bin` blobs in `ws-mcp`). Version-pinned immutable grammar packs are hosted on our own `kang-sw/werkschaft` GitHub Release tag (e.g. `grammar-assets-gotreesitter-v0.59.0`, matching the `companion-assets-v1` precedent; never attached to per-release `ws-mcp` assets, never mutating a published tag). The daemon performs a one-time HTTPS-only download with embedded SHA-256 verification and atomic staging rename (matching `internal/wscomputeruse/install.go`) into the machine-shared cache `<CacheRoot>/grammars/gotreesitter-v<ver>/` (respecting `$WS_CACHE_HOME`, shared across repos on the host), with an optional HTTPS mirror URL and local directory override for corporate/airgapped hosts. Runtime loads verified blobs via errors-as-values `grammarruntime.LoadLanguage(name, data)` (never the panicking `grammars.XLanguage()` / poisoned `sync.Once`), so startup never blocks and Tier 3 (`git grep`) serves immediately with explicit `index_status` metadata while downloading or offline. Rejected: embedding `.bin` blobs into every `ws-mcp` binary; third-party external download URLs; attaching immutable grammar packs to per-release `ws-mcp` tags; calling panicking `grammars.XLanguage()`. Refined by `(30)=c` and `(32)=ok`: the `-tags grammar_blobs_external` mechanism is replaced by a zero-tag direct lean import, and the pack is the full Core100 external `.bin` pack; the download, SHA-256, atomic publish, and `LoadLanguage` contract is fully preserved.
- `(25)=ok`: central immutable `blob_oid` SQLite DB separate from `ext-cache.sqlite` and `indexer/index.db`, cold parse worker cap `min(4, NumCPU)` to respect the daemon RSS budget. Rejected: storing the central DB under `.git/.wscache/`; unconstrained `NumCPU` cold parse workers (704-790 MB peak RSS at 16 workers). The exact path is pinned by `(32)=ok` to `filepath.Join(layout.SharedDir, "code-index.sqlite")` (`Layout.SharedDir`), refining the earlier conceptual `~/.cache/ws@<repo>/code-index.sqlite`.
- `(26)=ok`: epic placement/stem `todo/261225-epic-optimistic-layered-treesitter-symbol-grep`, `261203` promoted `idea/` -> `todo/`, and T0 transparent compatibility posture (additive `fs.grep` args and additive regenerable index DB).
- `(28)=a`: hybrid 15-kind compact enum execution strategy. Group A Definitions (8 kinds) are served from the SQLite `blob_oid` index (<15 ms global lookup). Group B Usage/Call-sites (4 kinds) and Group C Lexical zones (3 kinds) are served via a hybrid fast `git grep`/text prefilter plus parallel on-demand `gotreesitter` AST classification (zero SQLite bloat, 100% dirty-worktree fresh, arbitrary regex supported). Rejected: defs-only minimal deferral; SQLite calls/refs edge-table pre-indexing (3x-10x DB/cold-write bloat).
- `(29)=a`: supersedes the `(07)=a` 6-value `symbol_kind` draft. The public `fs.grep` MCP parameter is `kind` (verified zero collision in `internal/mcp/toolsot/02_execution.d.ts:386-432`) and the call-site enum value is `possible_call` (making the non-LSP heuristic boundary explicit in the schema; output lines tag Tier 1 `[syntactic-call]` vs Tier 2 `[possible-call]`). `match_in` applies to Group A definitions only (default `"name"`; `"comment"` is removed from `match_in` because `kind: "comment"` replaces it). `field`/`export` are deferred out of v1. Rejected: `kind` + `call`; keeping `symbol_kind` + `possible_call`.

  Literal TypeScript sketch (canonical 15-kind enum):

  ```ts
  // Group A — Definitions (SQLite blob_oid index)
  //   "def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test"
  // Group B — Usage/Call-sites (hybrid on-demand AST)
  //   "possible_call" | "import" | "type_ref" | "ref"
  // Group C — Lexical zones (hybrid on-demand AST)
  //   "code" | "comment" | "string"
  kind?:
    | "def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test"
    | "possible_call" | "import" | "type_ref" | "ref"
    | "code" | "comment" | "string"
    | Array<
        | "def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test"
        | "possible_call" | "import" | "type_ref" | "ref"
        | "code" | "comment" | "string"
      >;
  match_in?: "name" | "signature" | "all"; // Group A only; default "name"
  ```

- `(30)=c`: supersedes the `-tags grammar_blobs_external` detail of `(24)=b` and resolves the scanner-subset question. Zero-tag direct lean import of `github.com/odvcencio/gotreesitter` + `github.com/odvcencio/gotreesitter/grammars/runtime` (NO import of the aggregate `github.com/odvcencio/gotreesitter/grammars`) embeds 0 `.bin` blobs even with ZERO `-tags` flags (+9.00 MiB stripped / 14.654 MiB total vs 5.656 MiB sqlite baseline, all scanners compiled in, 0 build-tag changes in `scripts/dev_lib/build.py`, `build-release-assets.sh`, `ws-mcp-ci.yml`, `ws-canary.yml`), paired with the Full Core100 external `.bin` pack (~7.52 MiB tar.gz, one-time download per machine from the self-hosted immutable `kang-sw/werkschaft` release tag). Rejected: 10-tag subset (`-tags grammar_subset,...`, saves 2.88 MiB at the cost of build-tag plumbing everywhere); curated ~15-20-language pack (narrower out-of-the-box language coverage).
- `(31)=a`: four slices (expands `(22)=a`):
  - Slice 1: `261225-feat-code-index-core-and-symbol-grep` (no prerequisite).
  - Slice 2: `261225-feat-fs-grep-hybrid-usage-and-lexical-kinds` (blocked by Slice 1).
  - Slice 3: `261225-feat-code-index-cpp-rust-3tier-extractor` (blocked by Slice 1; parallelizable with Slice 2; covers both C/C++ and Rust to close the `FactProgram` 0-defs gap). Narrowed to C/C++ by `(55)=a`; Rust now lives in `261225-feat-code-index-rust-3tier-extractor`.
  - Slice 4: `261225-feat-code-index-warm-refresh-and-win-v3-verify` (blocked by Slice 1; per `(54)=a` promoted to `ready/` ahead of Slice 3, with no `blocked-by` on Slices 2 or 3).
  - Rejected: 3-slice variants bundling Group B/C into Slice 2 of the old plan (xlarge bloat, delays Go/TS `possible_call`) or into Slice 1 (monolith).
- `(32)=ok`: verified technical defaults:
  1. Direct lean import (`gotreesitter` + `grammars/runtime`, zero aggregate `grammars`, zero build tags) supersedes `-tags grammar_blobs_external` while preserving 100% of the `(24)=b` external pack HTTPS + embedded SHA-256 + atomic publish + `LoadLanguage` errors-as-values contract.
  2. Central per-clone DB path is `filepath.Join(layout.SharedDir, "code-index.sqlite")` (`<CacheRoot>/proj/<rootID>/shared/code-index.sqlite` via `wsstate.Layout.SharedDir` / `CloneProjectDir`), distinct from the machine-level `<CacheRoot>/grammars/gotreesitter-v<ver>/`; shutdown close hook in `(*Server).Close` (`internal/mcp/process_env.go:805-813`).
  3. Global-only config keys `code_index.enabled` (bool, default `true`), `code_index.grammar_mirror_url` (HTTPS string), `code_index.grammar_local_dir` (local path string), wired per `ai-docs/manuals/config-settings-ui.md` across `config_registry*`, `config_tuning_catalog.go`, `dashboard-settings-catalog.json`, `transfer_portability.go`, and all 3 `agents-plugin-wsflow/*config-manifest.json` files.
  4. Staged schema exposure: Slice 1 exposes Group A enum values on `fs.grep.kind` (so LLMs never invoke unimplemented kinds before Slice 2 lands) and Slice 2 extends the union with Group B/C additively (both T0); hybrid on-demand AST caps candidate files at 200 with early exit at `limit` (default 20) and explicit truncation/hint metadata; each slice carries quantitative verification budgets.
- `(33)=ok` (Row 83 later renumbered to Row 88 at landing): this epic is updated, the 4 child tickets are created under `todo/`, `ai-docs/manuals/release-compatibility.md` Row 83 (T0, next after Row 82b) is assigned to Slice 1, Slice 1 is promoted to `ready/`, and work is handed off for implementation.

- `(41)=b`: bounded warm snapshot + conditional text count (Slice 1 contract). (1) Per-worktree snapshot reuse is keyed by the worktree `HEAD` OID, the git index file mtime (resolved via `git rev-parse --git-path index`, `.git`-file safe), and a short 1-2 s TTL; any mismatch invalidates and refreshes via `git status --porcelain=v1 -z -uall`. (2) Conditional Tier 3: `counts.text` is computed only when Tier 1 + Tier 2 rows are fewer than `limit`; otherwise the text count is reported as `text: not_counted` (text frontmatter) or `"text_counted": false` with `counts.text` omitted (tabular JSON), and the always-on degradation notice stays. (3) The `devenv` warm definition-query `<50 ms` p95 gate therefore measures end-to-end warm hits. Persistent watcher/push invalidation, which removes the TTL staleness, stays in Slice 4. Rejected: an SQL + formatter-only latency gate; relaxing the Slice 1 budget to `<1 s` p95.
- `(42)=ok`: shipped prompt documentation updates for `fs.grep` `kind` / `match_in` (`agents-plugin-wsflow/rsrc/explore/explore.md`, `code-reviewer.md`, `subagent-rules.md`, `wsflow-guide-capabilities-and-flows.md`) and the `testdata/harness-wording/*` golden updates are deferred from Slice 1 to Slice 2 (full 15-kind rollout). Slice 1 exposes `kind` / `match_in` only through the MCP `tools/list` schema and leaves the harness-wording goldens unchanged.

- `(48)=a` (2026-12-25): focus next on Slice 2 (`ready/` promotion). Slices 3 and 4 stay in `todo/` (deferred, not promoted) until Office PC (`C0000146`) Windows V3 and legacy C++ benchmarks on landed Slice 1 identify the real pain points.
- Slice 1 landed deltas (factual sync, 2026-12-25):
  - Package is `internal/wscodeindex` (not `internal/codeindex`).
  - Pack is Core98: `gotreesitter-core98-v0.59.0.tar.gz`, 98 grammars, sha256 `7492be46...`; GPL-3.0 `caddy`/`disassembly` removed per `(7522)=a`; release tag `grammar-assets-gotreesitter-v0.59.0 --latest=false` per `(7783)=a`. This supersedes "Core100" in `(24)=b`, `(30)=c`, and `(32)=ok`.
  - Runtime import is the local MIT-only `./third_party/gotreesitter-runtime`, wired by a `go.mod` `replace` for `github.com/odvcencio/gotreesitter/grammars/wsruntime` (0 build tags, copyleft scanners excluded per `(7782)=a`, commit `779827b483`); the aggregate `grammars` import stays banned. This supersedes the direct `grammars/runtime` import in `(30)=c`.
  - Compatibility row is Row 88 (T0), not Row 83.
- Office PC benchmark result (2026-12-25) satisfying the `(48)=a` deferral gate: Windows + AhnLab V3 on `C0000146`, `0/4` repos met `<50 ms` warm p95, due to the per-warm-call `git rev-parse`, the SQLite broad-prefix scan, and the post-TTL synchronous `git status`. The `.h` -> cpp mapping fix cleared 413 error files with 0 regressions; the `T& foo()` blind spot measured 0/18.
- `(54)=a`: Slice 4 is refined and promoted before Slice 3 (sequential), based on the Office PC results. This supersedes the `(31)=a` ordering where Slice 4 followed Slice 3.
- `(55)=a`: Slice 3 is narrowed to C/C++ only (stem `261225-feat-code-index-cpp-rust-3tier-extractor` kept); Rust is split into the separate `todo/` ticket `261225-feat-code-index-rust-3tier-extractor`.
- `(62)=a`: unconditional `.h`/`.H` -> `cpp` override in hand-written `grammar.go` (`grammarName`); generated `grammar_names_gen.go` is never edited. Rejected: C++ error -> C double-parse fallback.
- `(63)=a`: length-preserving macro-masked retry (accepted only with strictly fewer ERRORs) emits recovered symbols as Tier 1 with `macro_masked` metadata. Rejected: Tier 2 downgrade.
- `(64)=a`: C/C++ header function/method prototypes only (`decl: true`, existing `fn`/`method` kinds), no data members or variables, no new `kind` value (keeps the 1450 B `fs.grep` schema-cap margin). Rejected: extracting file/namespace variables/constants; skipping prototypes; a dedicated prototype `kind`.
- `(65)=a` / `(66)=a`: `wscodeindex` and `fs.grep(kind)` are unreleased as of `v0.56.2` (`0.57.0-dev`); a per-language `parser_version` revision suffix is T0-transparent (`storeSchemaVersion = 1` unchanged) and is noted on Row 88.
- `(67)=a`: `261225-bug-wsruntime-loadlanguage-postdecode-repairs` is an urgent standalone P0 loader bugfix outside the four slices; the Rust ticket is gated on it.
- `(56)=a`: Slice 4 caches static worktree metadata and resolves `HEAD` in-process via 2-3 `os.Stat`s (with automatic `git rev-parse` fallback); owner-approved `performance.md` Rule 8 exception to Rule 4.
- `(57)=a`: Slice 4 two-stage T0 SQLite strategy: Stage 1 `cache_size` + post-bulk `wal_checkpoint(TRUNCATE)` + deterministic ordering instead of BM25 rank; conditional Stage 2 `sig` FTS split in a versioned `code-index-v2.sqlite`; warm state stays in-process.
- `(58)=a`: Slice 4 cross-platform `ws` dirty-hint/prefetch for `fs.edit`/`fs.write` plus a Windows-only 1-handle `ReadDirectoryChangesW` subtree watcher; TTL backstop elsewhere.
- `(49)`-`(52)=ok` (Slice 2 cross-child invariants; full text in `261225-feat-fs-grep-hybrid-usage-and-lexical-kinds`):
  - The 1450 B `fs.grep` `tools/list` wire-schema cap is preserved via `@rawSchema` on `kind` plus tightened descriptions (~1360 B `wsflow`).
  - The Slice 1 `SymbolGrep` return shape is reused for Group B/C as a T0 extension of Row 88.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md
- Convention: ai-docs/manuals/wsflow-mirroring.md
- Convention: ai-docs/manuals/ws-mcp.md
- Convention: ai-docs/manuals/release-compatibility.md
- Convention: ai-docs/manuals/performance.md
- Convention: ai-docs/manuals/testing.md
- Convention: ai-docs/manuals/config-settings-ui.md
- `ai-docs/manuals/release-compatibility.md` Row 88 (T0) covers additive optional `fs.grep` args `kind` and `match_in`, the additive regenerable `code-index.sqlite` and `<CacheRoot>/grammars/gotreesitter-v<ver>/`, and additive global-only `code_index.*` config keys; landed by Slice 1; Slice 2 extends it as T0; Slice 3 adds a T0 note for the per-language `parser_version` revision suffix (`(65)=a` / `(66)=a`). The row is already marked `[Unreleased as of v0.56.2]`.
- Zero-tag import invariant: only `github.com/odvcencio/gotreesitter` and the local MIT-only `./third_party/gotreesitter-runtime` (`go.mod` replace for `.../grammars/wsruntime`) may be imported; never the aggregate `github.com/odvcencio/gotreesitter/grammars`; no build-tag changes in `scripts/dev_lib/build.py`, `build-release-assets.sh`, `ws-mcp-ci.yml`, or `ws-canary.yml`.
- Steady-state <= 3 resident `ws-mcp` processes (Rule 6; zero sidecar daemons or per-worktree LSP processes).
- Pure-Go `CGO_ENABLED=0` cross-platform portability (macOS & Windows PE32+).
- Grammar packs: self-hosted immutable version-pinned release tag (e.g. `grammar-assets-gotreesitter-v0.59.0`) never attached to per-release `ws-mcp` assets, preserving the `ws-canary.yml:498` 33-asset guard; blob format (`BlobRuntimeVersion = 2`) and Go external scanners are coupled to the `go.mod` gotreesitter version, so the pack tag must match it. `modernc.org/sqlite v1.30.2` is already in `agents-plugin-tool/go.mod:19` (0 MiB incremental SQLite cost).
- Separate SQLite DB boundary: never reuse `ext-cache.sqlite` or `indexer/index.db`; strictly local disk (never SMB/NAS).
- Day-1 prior-art invariants: resolve `--git-common-dir` (never `.git.is_dir()`), `git status --porcelain=v1 -z -uall`, 1-based line spans (`start_line >= 1`, `end_line >= start_line`), pinned FTS-first `CROSS JOIN`, zero silent 0-result traps, `parser_version` cache invalidation key (`engine@ver+extractor-ver`).

## Completion & Drop Criteria

- Done: all four child slices are done.
  - Slice 1: Group A `kind` + `match_in` returns the agreed text/JSON formats for Go/TS/TSX/JS/Python with Tier 3 fallback and no silent 0-result; multi-worktree attach reuses clean blobs with verified zero working-tree opens; warm definition query `<50 ms` p95 end to end on warm hits on `devenv` (snapshot reuse and conditional Tier 3 per `(41)=b`); shipped prompt docs and harness-wording goldens untouched (`(42)=ok`); zero-aggregate-import guard green; Row 88 landed.
  - Slice 2: shipped prompt docs and harness-wording goldens teach the full 15-kind `kind`/`match_in` surface (`(42)=ok`); Group B/C kinds return correct direct vs indirect/callback/macro/`ERROR` call separation with honest `[syntactic-call]` / `[possible-call]` tags; 200-file candidate cap reports truncation; dirty-worktree results are fresh without SQLite growth.
  - Slice 3 (C/C++ only): fixtures covering the five Office C++ buckets (reference-return, macro-decorated, header prototypes, `#ifndef`-guarded headers, templates/namespaces) reach `>=90%` top-5 recall with Tier 1+2 and `100%` with Tier 3 fallback; `.h`/`.H` index as `cpp`; file-wrapping guard headers keep Tier 1 with a `guarded` flag; per-language `parser_version` re-extracts only C/C++ rows.
  - Rust split ticket `261225-feat-code-index-rust-3tier-extractor`: tracked as a child, delivered after the P0 loader fix and a clean Office Rust re-measurement.
  - Slice 4: in-process warm fast path, T0 SQLite tuning, and `ws` dirty-hint/prefetch (plus Windows subtree watcher) per `(56)`-`(58)=a`; warm p95 `<50 ms` on `devenv` and the Office C++ repos (target `<30 ms`) with dirty-write correctness; native Windows V3 file-op and latency report recorded.
- Dropped: the Go-native index is superseded by another owner-approved symbol-search approach, or Slice 1 shows the recall/latency contract cannot be met.
- Deferred: Slice 3 or Slice 4 may be deferred while Slices 1-2 (Go/TS/JS/Python Group A/B/C) ship, if the owner confirms.
