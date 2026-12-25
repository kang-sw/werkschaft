---
title: "코드 인덱스 코어·외부 문법 로더 및 fs.grep 정의 심볼 검색 구현 (Slice 1)"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261203-research-ws-code-review-graph-go-port-and-roi: verified findings and confirmed Outcome Ledger
  261203-epic-local-file-indexer-werk-sandbox: sibling local document/FTS indexer (separate DB boundary per performance.md)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 858968a184262c3a
sage-review-completeness-reviewed: 858968a184262c3a
completed: 2026-12-25
---

# Code Index Core, External Core100 Grammar Loader, and Group-A fs.grep Symbol Search (Slice 1)

## Background

Agents searching a multi-worktree clone for symbol definitions today fall back to raw text `fs.grep`, which returns noisy, unranked hits. A per-worktree LSP would explode process count and RSS, and embedding grammar blobs would bloat every `ws-mcp` binary. This slice delivers the complete end-to-end Group A definition experience: a central, git `blob_oid`-keyed SQLite (WAL + FTS5) index shared by all worktrees of one clone, a lean external Core100 grammar loader, and the typed additive `fs.grep` `kind` / `match_in` surface for Go, TypeScript, TSX, JavaScript, and Python. It is immediately dogfoodable on `devenv`, and it lays the grammar and store foundation that Slices 2-4 build on.

## Decisions

All decisions below are Owner-confirmed; evidence lives in `261203-research-ws-code-review-graph-go-port-and-roi` `## Outcome Ledger`.

- `(01)=b`: Go-native optimistic layered Tree-sitter + SQLite core. Rejected: Python `code-review-graph` dogfooding, fork, subprocess, or MCP bundling.
- `(06)=a`: pure-Go `gotreesitter` (`CGO_ENABLED=0`), custom extractor, mandatory 3-tier fallback (Tier 1 Confirmed AST -> Tier 2 Possible Candidates -> Tier 3 Raw Text). Rejected: LSP-as-default per-worktree indexing; neural embeddings/HNSW.
- `(07)=a`: additive typed `fs.grep` parameters, always-on degradation notices, central `blob_oid` multi-worktree DB, default `limit: 20` in kind mode vs `100` in raw text mode. Rejected: URL query micro-language in `kind`; hard `explore` `fs.read` gating. Parameter name and enum refined by `(28)=a` and `(29)=a`.
- `(23)=a`: language-agnostic YAML frontmatter + `@relative/path` grouping + 1-based `start-end` spans (feeding `fs.read(path, start_line, end_line)`) + `-::member` continuation + body-elided signatures + language-neutral `[meta]` tags; interned tabular JSON (~83 B/row). Rejected: language-specific `//` or `#` headers; object-per-symbol JSON (~237 B/row).
- `(24)=b`: external grammar blobs on a self-hosted immutable `kang-sw/werkschaft` release tag (e.g. `grammar-assets-gotreesitter-v0.59.0`; never per-release `ws-mcp` assets, preserving the 33-asset guard at `.github/workflows/ws-canary.yml:497-498`), HTTPS-only one-time download, embedded SHA-256, atomic stage-and-rename into machine-shared `<CacheRoot>/grammars/gotreesitter-v<ver>/` (`$WS_CACHE_HOME` honored), optional HTTPS mirror and local override, errors-as-values `grammarruntime.LoadLanguage(name, data)`, non-blocking startup, Tier 3 `git grep` fallback with `index_status` while downloading/offline. Rejected: embedding `.bin` blobs in every binary; third-party URLs; per-release `ws-mcp` attachment; panicking `grammars.XLanguage()`.
- `(25)=ok`: central immutable `blob_oid` SQLite DB separate from `ext-cache.sqlite` and `indexer/index.db`; cold parse worker cap `min(4, NumCPU)`. Rejected: `.git/.wscache/`; unconstrained `NumCPU` workers.
- `(26)=ok`: T0 transparent compatibility for additive `fs.grep` args and the additive regenerable index DB.
- `(28)=a`: hybrid 15-kind enum. Group A Definitions (8 kinds) come from the SQLite index; Groups B/C are Slice 2. Rejected: defs-only minimal deferral for the whole epic; SQLite calls/refs edge-table pre-indexing.
- `(29)=a`: parameter is `kind` (not `symbol_kind`), `match_in?: "name" | "signature" | "all"` applies to Group A only (default `"name"`). Rejected: `kind` + `call`; keeping `symbol_kind`.
- `(30)=c`: zero-tag direct lean import of `github.com/odvcencio/gotreesitter` + `github.com/odvcencio/gotreesitter/grammars/runtime` (never the aggregate `grammars`) embeds 0 `.bin` blobs with ZERO `-tags` (+9.00 MiB stripped / 14.654 MiB total vs 5.656 MiB sqlite baseline), paired with the Full Core100 external `.bin` pack (~7.52 MiB tar.gz). Rejected: 10-tag subset; curated ~15-20-language pack.
- `(31)=a`: four-slice split; this is Slice 1 with no prerequisite. Slice 2 (`261225-feat-fs-grep-hybrid-usage-and-lexical-kinds`) and Slice 3 (`261225-feat-code-index-cpp-rust-3tier-extractor`) are blocked by this slice.
- `(32)=ok`: central DB path `filepath.Join(layout.SharedDir, "code-index.sqlite")` (`<CacheRoot>/proj/<rootID>/shared/code-index.sqlite`), shutdown close hook in `(*Server).Close` (`internal/mcp/process_env.go:805-813`); global-only config keys wired per `config-settings-ui.md`; staged schema exposure (this slice exposes only Group A values so LLMs never invoke unimplemented kinds).
- `(33)=ok`: this slice is promoted to `ready/` and owns `release-compatibility.md` Row 83.
- `(34)` (auto-confirmed from design review, technical): worktree scoping. A mutable `worktrees` + `worktree_files(worktree_id, path, blob_oid, dirty)` mapping sits beside the immutable blob-keyed tables. Every Group A query joins `worktree_files` for the caller's worktree and applies `path` / `glob` on `worktree_files.path`, so results, counts, `next_offset`, and `@relative/path` come only from the caller's live snapshot; one blob at several paths yields one row per path. The `EXPLAIN QUERY PLAN` FTS-first assertion covers this scoped join. Rejected: unscoped blob-only query (leaks other worktrees' and stale revisions' symbols).
- `(35)` (auto-confirmed from design review, announced: commit 274f03057e `ServerOptions.RationaleCache` ownership precedent; `internal/mcp/process_env.go` `(*Server).Close` doc comment): one daemon-owned index manager per process, injected through `ServerOptions`, with one single-writer cold-index queue per clone and one process-wide `min(4, NumCPU)` cold-parse cap. A standalone `Server` (no daemon) creates and owns its manager; `(*Server).Close` closes the manager only when it owns it. This keeps `(32)=ok`'s close-hook site. Rejected: per-`Server` manager (N DB handles and N x worker cap across sessions).
- `(36)` (auto-confirmed from design review, technical): kind-mode matching. `pattern` keeps raw-mode RE2 semantics (`literal`, `case_insensitive` honored), evaluated on the fields `match_in` selects (`name` = `name` + `qname`; `signature` = `sig`; `all` = all three). `symbols_fts` uses `tokenize='trigram'` as a literal-trigram prefilter derived from the pattern's required literals, then RE2 post-filters; with no literal of 3+ characters, a worktree-scoped scan is used. `path`, `glob`, and `respect_gitignore` scope via `worktree_files.path`. `mode`, `before`, `after`, or `context_lines` together with `kind` return a visible argument error. `counts.exact` counts Tier 1 rows whose `name` or `qname` leaf equals the pattern literal (case per `case_insensitive`). Rejected: default `unicode61` tokenizer (no substring match); exposing raw FTS5 query syntax.
- `(37)` (auto-confirmed from design review, announced: `ai-docs/manuals/performance.md` bounded-cache and eviction rules): bounded retention. A batched GC sweep runs off the query path, using bounded `LIMIT` deletes. It first drops `worktrees` rows whose root is gone from the clone's worktree list, then removes `blobs` / `symbols` / FTS rows that no live `worktree_files` row references, and rows of non-current `parser_version`. Rejected: an append-only DB.
- `(38)` (auto-confirmed from design review, technical): Core100 asset publication is Owner-gated. The implementer builds the deterministic pack and `SHA256SUMS`, then asks the Owner to approve the GitHub Release upload to `kang-sw/werkschaft` tag `grammar-assets-gotreesitter-v0.59.0` before uploading. Before merge, a manual opt-in check confirms that the embedded URL resolves and its bytes match the embedded SHA-256; CI stays offline. Until the upload, devenv dogfooding uses `code_index.grammar_local_dir`.
- `(39)` (auto-confirmed from design review, technical): dirty overlay storage. Modified and untracked non-ignored files are hashed in-process with git blob hashing, parsed under the same worker cap, stored in the shared tables under that `blob_oid`, and mapped with `worktree_files.dirty = 1`; deleted files drop out of the mapping. The Tier 3 fallback runs `git grep --untracked` (standard excludes) so new files stay covered. Rejected: a per-process in-memory overlay (not shared, re-parsed per process).
- `(40)` (auto-confirmed from design review, technical): guard failure signals. A non-HTTPS `code_index.grammar_mirror_url` is rejected at config write with a validation error and re-checked at use, where it is skipped with a visible note. Blobs from `code_index.grammar_local_dir` are verified against the same embedded `SHA256SUMS`; a mismatch skips that language with a note and `index_status: partial`. Every `LoadLanguage` and parse call runs behind a `recover()` boundary that turns panics into errors-as-values, so the corruption matrix keeps 0 panics.
- `(41)=b`: bounded warm snapshot + conditional text count. (1) Per-worktree snapshot reuse: the cached worktree file/dirty snapshot (`worktree_files` mapping from `(34)` / `(39)`) is reused while the worktree `HEAD` OID, the worktree's git index file mtime (resolved via `git rev-parse --git-path index`, `.git`-file safe), and a short TTL (1-2 s) are all unchanged; any mismatch invalidates and refreshes via `git status --porcelain=v1 -z -uall` before the query, so warm hits skip the per-query `git status` (~300-363 ms). Persistent watcher/push invalidation stays in Slice 4. (2) Conditional Tier 3: Tier 3 `git grep --untracked` runs and exact `counts.text` is computed only when Tier 1 + Tier 2 rows are fewer than `limit` (preserving the never-silent-zero-result guarantee). When Tier 1 + Tier 2 already fill `limit`, Tier 3 is skipped (~410-590 ms saved) and the text count is reported as not counted: text frontmatter `counts: {..., text: not_counted}` with footer `+N possible / text not counted`; tabular JSON omits `counts.text` and sets top-level `"text_counted": false` (`true` when counted). The always-on degradation/fallback notice per `(07)=a` is kept, including the `drop kind for raw text` tip. (3) Under this contract the `devenv` warm definition-query `<50 ms` p95 gate measures end-to-end warm hits. Rejected: (a) SQL + formatter-only gate (~0.4-1 s end to end); (c) relaxing the Slice 1 budget to `<1 s` p95 and deferring `<50 ms` to Slice 4.
- `(42)=ok`: shipped prompt documentation updates for `fs.grep` `kind` / `match_in` (`agents-plugin-wsflow/rsrc/explore/explore.md`, `code-reviewer.md`, `subagent-rules.md`, `wsflow-guide-capabilities-and-flows.md`) are deferred to Slice 2 (full 15-kind rollout). Slice 1 exposes `kind` / `match_in` only through the MCP `tools/list` schema and keeps `testdata/harness-wording/*` goldens unchanged.
- `(43)` (auto-confirmed from design re-review, technical): exact paging. The scoped query uses no SQL `OFFSET`. The full scoped, trigram-prefiltered rowset is enumerated in FTS-first order up to a hard row cap (a named constant whose value the implementer picks and the Phase 2 row-cap test asserts), then RE2 post-filtering, counting (`confirmed` / `exact` / `candidates`), `offset` / `limit` paging, and `next_offset` run in Go, so counts and page boundaries are exact. The worktree-scoped scan path of `(36)` follows the same rule. When the cap is hit, a visible note says the counts are lower bounds; results are never truncated silently. Rejected: passing user `offset` to SQL `OFFSET` (post-filter shifts page boundaries); bounded-window counts presented as totals.
- `(44)` (auto-confirmed from design re-review, technical): GC/indexing serialization. The `(37)` GC sweep runs through the per-clone single-writer queue from `(35)`, and cold indexing / `(39)` dirty-content insertion commits blob rows and their `worktree_files` mapping in one transaction, so GC never deletes a freshly parsed but not-yet-mapped blob.
- `(45)` (auto-confirmed from design re-review, technical): explicit raw-mode defaults with `kind` (`mode: "content"`, `before` / `after` / `context_lines` = 0) are accepted as no-ops; any non-default value of those args with `kind` (including `mode: "files"` or `mode: "count"`) returns the visible argument error from `(36)`.

**Compatibility Tier: T0 transparent**, cited as `ai-docs/manuals/release-compatibility.md` Row 83 (next after Row 82b):

- additive optional `fs.grep` args `kind` and `match_in`;
- additive regenerable `code-index.sqlite` and `<CacheRoot>/grammars/gotreesitter-v<ver>/`;
- additive global-only `code_index.*` config keys;
- existing raw `fs.grep` without `kind` is unchanged, including `limit: 100`.

### Literal sketches

1. TypeScript schema (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`). Slice 2 extends `kind` with Group B/C values additively under T0.

   ```ts
   kind?:
     | "def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test"
     | Array<"def" | "fn" | "method" | "type" | "const" | "var" | "macro" | "test">;
   match_in?: "name" | "signature" | "all"; // default "name"
   ```

2. YAML frontmatter + `@relative/path` grouped text output:

   ```text
   ---
   query: "CompactRange"
   kind: [fn, method]
   counts: {confirmed: 49, exact: 12, candidates: 33, text: 1163}
   showing: "1..4 (confirmed)"
   next_offset: 4
   index_status: partial   # only when degraded: downloading | offline | disabled | partial
   tip: "fs.read(path, start, end) for body; drop kind for raw text"
   # (41)=b: when Tier 1+2 fill limit, Tier 3 is skipped and counts shows `text: not_counted`
   ---
   @db/db_impl/db_impl_compaction_flush.cc
     1211-1268  Status DBImpl::CompactRange(const CompactRangeOptions& options, ColumnFamilyHandle* cf, ...);
     1270-1312  -::CompactRange(const CompactRangeOptions& options, const Slice* begin, const Slice* end);
   @include/rocksdb/db.h
     2146-2150  virtual Status DB::CompactRange(const CompactRangeOptions& options, ...) = 0;  [decl 5L doc:14L]
   +9 possible / +1163 text
   ```

   When Tier 3 is skipped per `(41)=b`, the frontmatter carries `counts: {confirmed: 49, exact: 12, candidates: 33, text: not_counted}` and the footer reads `+9 possible / text not counted`.

3. Interned tabular JSON output (`format: "json"`):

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
     "text_counted": true,
     "notes": []
   }
   ```

   When Tier 3 is skipped per `(41)=b`, `counts.text` is omitted and `"text_counted": false`.

4. SQLite schema sketch (`code-index.sqlite`; `PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=5000;`):

   ```sql
   CREATE TABLE meta (
     key   TEXT PRIMARY KEY,
     value TEXT NOT NULL
   );
   CREATE TABLE blobs (
     blob_oid       TEXT NOT NULL,
     parser_version TEXT NOT NULL,          -- engine@ver+extractor-ver
     lang           TEXT NOT NULL,
     has_error      INTEGER NOT NULL DEFAULT 0,
     tier1          INTEGER NOT NULL DEFAULT 0,
     tier2          INTEGER NOT NULL DEFAULT 0,
     tier3          INTEGER NOT NULL DEFAULT 0,
     PRIMARY KEY (blob_oid, parser_version)
   );
   CREATE TABLE symbols (
     id             INTEGER PRIMARY KEY,
     blob_oid       TEXT NOT NULL,
     parser_version TEXT NOT NULL,
     kind           TEXT NOT NULL,          -- def|fn|method|type|const|var|macro|test
     tier           INTEGER NOT NULL,       -- 1 confirmed, 2 candidate
     name           TEXT NOT NULL,
     qname          TEXT NOT NULL,
     sig            TEXT NOT NULL,
     start_line     INTEGER NOT NULL CHECK (start_line >= 1),
     end_line       INTEGER NOT NULL CHECK (end_line >= start_line),
     meta           TEXT
   );
   CREATE INDEX symbols_blob ON symbols(blob_oid, parser_version);
   CREATE VIRTUAL TABLE symbols_fts USING fts5(
     name, qname, sig,
     content='symbols', content_rowid='id',
     tokenize='trigram'                     -- (36)
   );
   -- (34) mutable per-worktree snapshot mapping; (37) GC sweeps unreferenced blobs
   CREATE TABLE worktrees (
     id        INTEGER PRIMARY KEY,
     root      TEXT NOT NULL UNIQUE,        -- absolute worktree root
     head_oid  TEXT,
     last_seen INTEGER NOT NULL
   );
   CREATE TABLE worktree_files (
     worktree_id INTEGER NOT NULL,
     path        TEXT NOT NULL,             -- worktree-relative, '/'-separated
     blob_oid    TEXT NOT NULL,             -- clean tree blob or (39) dirty-content hash
     dirty       INTEGER NOT NULL DEFAULT 0,
     PRIMARY KEY (worktree_id, path)
   );
   CREATE INDEX worktree_files_blob ON worktree_files(blob_oid, worktree_id);
   ```

   Pinned FTS-first scoped query pattern (prevents the 11,979 ms -> 7.9 ms planner trap, which came from this exact worktree-file join; `EXPLAIN QUERY PLAN` must show FTS5 first). Per `(43)`, there is no SQL `OFFSET`: `LIMIT ?` is the hard row cap, and RE2 post-filtering (`(36)`), counts, `offset` / `limit` paging, and `next_offset` run in Go on the scoped rowset; hitting the cap emits a lower-bound counts note:

   ```sql
   SELECT s.*, wf.path
   FROM symbols_fts f
   CROSS JOIN symbols s ON s.id = f.rowid
   CROSS JOIN worktree_files wf
     ON wf.blob_oid = s.blob_oid AND wf.worktree_id = ?
   WHERE symbols_fts MATCH ?
     AND s.parser_version = ?
     AND s.kind IN (?, ?)
   ORDER BY s.tier, rank
   LIMIT ?;  -- hard row cap (43), not the user page
   ```

5. Global-only config keys (never per-project):

   ```text
   code_index.enabled            bool,   default true
   code_index.grammar_mirror_url string, HTTPS only
   code_index.grammar_local_dir  string, local path
   ```

   Deterministic Core100 pack builder contract: a tool under `agents-plugin-tool/scripts/` builds a bit-for-bit deterministic `gotreesitter-core100-v<ver>.tar.gz` plus `SHA256SUMS` from the pinned `gotreesitter` module blobs, so the embedded SHA-256 is reproducible before the GitHub Release upload to `kang-sw/werkschaft` tag `grammar-assets-gotreesitter-v0.59.0`. Tests use `httptest.NewTLSServer` or `code_index.grammar_local_dir` with zero external network.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_tail.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- `CGO_ENABLED=0` on macOS and Windows PE32+.
- Zero import of the aggregate `github.com/odvcencio/gotreesitter/grammars`, enforced by an automated `go list -deps` / package import guard test.
- Zero build tags required in `dev.py`, `build-release-assets.sh`, or CI.
- At most 3 resident `ws-mcp` processes (Rule 6); no sidecar or LSP.
- The 33-asset guard in `.github/workflows/ws-canary.yml` must keep passing.
- Separate local SQLite DB: never touch `ext-cache.sqlite` or `indexer/index.db`; never store on SMB/NAS.
- Cold parse worker cap `min(4, NumCPU)`.
- Out of scope (`(42)=ok`): shipped prompt documentation (`agents-plugin-wsflow/rsrc/explore/explore.md`, `code-reviewer.md`, `subagent-rules.md`, `wsflow-guide-capabilities-and-flows.md`) and `testdata/harness-wording/*` goldens stay unchanged in this slice; Slice 2 teaches `kind` / `match_in`.
- Unified test wait criteria: use `wstestutil.Wait*`, add no raw sleeps or timeouts; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.

## Prior Art

Paths below are relative to `agents-plugin-tool/`.

- `internal/wscomputeruse/install.go` and `resolve.go`: managed HTTPS download (`secureURL` rejects non-https), SHA-256 verification (`checksumMatches`, `verifyCached`), atomic stage-and-rename install pattern (`publishVerified`).
- `internal/wsstate/paths.go` and `clone_dir.go`: `Layout.SharedDir` / `CloneProjectDir` for the per-clone DB path; `CacheRoot(opts)` resolves `opts.CacheHome`, then `WS_CACHE_HOME`, then `$HOME/.cache/<DefaultCacheDirName>`.
- `internal/wsconfig/computer_use.go` + `internal/wsconfig/scope.go` `RegisterGlobalOnly` / `GlobalOnly`: global-only config key precedent.
- `internal/wsconfigservice/transfer_portability.go`: config transfer portability surface for new keys.
- `internal/mcp/process_env.go` `(*Server).Close`: shutdown hook site (closes `doStates` stores, then `closeRationaleCache`, then host).
- `internal/wssqlite/uri.go` `FileURI`: SQLite file URI helper only; `wssqlite` has no WAL/`busy_timeout` pragma helper, so stores set pragmas inline (pattern: `internal/wsmailarchive/store.go` open path).
- `internal/wsmailarchive/schema.go` / `search.go`: existing FTS5 virtual table on the repo's `modernc.org/sqlite` driver (`go.mod`), confirming FTS5 availability with `CGO_ENABLED=0`.
- Git plumbing reuse: `internal/wsdoc/tickets_scope.go` `(*ticketScope).bodies` + `parseCatFileBatch` (`git cat-file --batch` streaming parser); `internal/wsgit/commit_merge.go` (`ls-tree -r -z --full-tree`); `internal/wsgit/worktree.go` (`status --porcelain -z`); `internal/wsgit/transaction_lock.go` (`--git-common-dir`).
- `internal/mcp/toolsot/02_execution.d.ts` -> `ws-toolgen` (`//go:generate` in `internal/mcp/server_schemas.go`) -> `internal/mcp/tools_generated.go`: tool schema source of truth.
- `internal/mcp/server_fs.go` and `server_fs_walk.go`: `fs.grep` handler and walker (`fsGrepMaxMatches = 100` raw-mode default).
- `scripts/build-release-assets.sh`: existing `CGO_ENABLED=0 GOOS=... go build` release loop with no `-tags`.
- AST-based package guard tests (e.g. `internal/mcp/browser_tag_guard_test.go`, `cmd/ws-mcp/self_spawn_guard_test.go`); no existing `go list -deps` import-guard test, so the zero-aggregate-import guard is new.

## Prior Decisions

- 261225-epic-optimistic-layered-treesitter-symbol-grep (2026-12-25, Cross-Child Decisions): "`(07)=a`: ship kind-filtered symbol search first as additive typed `fs.grep` parameters, always-on degradation notices, and the central `blob_oid`-keyed multi-worktree DB." — bearing: supports
- 261225-feat-fs-grep-hybrid-usage-and-lexical-kinds (2026-12-25, Decisions): "`(29)=a`: parameter `kind`; call-site value is `possible_call` (explicit non-LSP heuristic boundary)." — bearing: constrains
- 261203-research-ws-code-review-graph-go-port-and-roi (2026-12-03, Confirmed Decisions): "`(07)=a`: ship kind-filtered symbol search as additive typed `fs.grep` parameters (`symbol_kind`, `match_in`; Go/TS first, C/C++ as optimistic candidates behind it)" — bearing: constrains
- 68a2e52446 (2026-12-24, commit): "Pure mechanical T0 transparent same-package split per 261224-refactor-split-mcp-core-wave2-batch1" (server_fs split into files <= 30 KiB) — bearing: constrains
- 183a488621 (2026-12-24, commit): "Sweep 24 SUITE-1 bounded in-envelope repair for TestToolBriefByteCapRatchet failure" (tool `@brief` strings capped at <= 80 B) — bearing: constrains
- 876a4753c9 (2026-12-16, commit): "The fs.* and referenced-file string return types keep JSON opt-in in ws/do." — bearing: constrains
- 274f03057e (2026-12-15, commit): "Ownership: ServerOptions.RationaleCache is injected by the daemon and never closed by a Server." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | new agents-plugin-tool/internal/wscodeindex; agents-plugin-tool/go.mod; internal/mcp/server_fs.go, server_fs_walk.go, toolsot/02_execution.d.ts, tools_generated.go; config_registry*.go, config_tuning_catalog.go, wsconfigservice/transfer_portability.go; 3 agents-plugin-wsflow config manifests; new scripts/ pack builder; ai-docs/manuals/release-compatibility.md |
| scope.surface | public-interface | fs.grep MCP args kind and match_in at agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts#L386-L433; global code_index.* config keys |
| scope.new_public_symbol | yes | fs.grep kind, match_in; code_index.enabled, code_index.grammar_mirror_url, code_index.grammar_local_dir |
| scope.new_type_contract | yes | code-index.sqlite schema (meta, blobs, symbols, symbols_fts with trigram tokenizer, worktrees, worktree_files); fs.grep YAML frontmatter text and interned tabular JSON shapes incl. text_counted and text not_counted; Core100 pack SHA256SUMS |
| scope.test_surface | new-files | new internal/wscodeindex tests; existing internal/mcp/server_fs_search_test.go, server_fs_json_test.go, testdata/tools_golden.json (tool_golden_test.go), testdata/return-shapes/baseline.json (doc_return_shape_test.go) |
| complexity.reuse_points | confirmed | wscomputeruse/install.go publishVerified and checksumMatches; wsstate/paths.go Layout.SharedDir; wsconfig/scope.go RegisterGlobalOnly; wsmailarchive/store.go WAL pragmas and schema.go fts5; wsdoc/tickets_scope.go parseCatFileBatch |
| complexity.side_effect_risk | moderate | network download into machine-shared CacheRoot/grammars; new long-lived SQLite handle closed from process_env.go#L805-L831; fs.grep handler server_fs.go#L153-L184 is shared by every agent |
| risk.correctness | high | new 5-language Group A extractor, dirty overlay vs blob_oid isolation, worktree scoping, multi-worktree clean-blob reuse, warm snapshot TTL invalidation, GC vs indexing serialization, exact Go-side paging, pinned FTS-first plan to avoid the 11979 ms planner trap |
| risk.fit | moderate | first tree-sitter dependency in go.mod (gotreesitter v0.59.0 lean import, +9.00 MiB stripped per research ticket); must respect 3-process cap and no sidecar |
| risk.test | moderate | needs httptest TLS download tests, corruption matrix, EXPLAIN QUERY PLAN assertion, race tests; no existing go list -deps guard or windows cross-compile check to reuse |
| risk.security_or_contract | high | downloads and loads binary grammar blobs from a GitHub Release with embedded SHA-256; additive T0 MCP schema (Row 83) changes tools_golden.json and return-shapes baseline |

## Phases

### Phase 1: Core wscodeindex store, lean Core100 grammar loader, config keys, and Go/TS/JS/Python definition extractor

Goals:

- Add `github.com/odvcencio/gotreesitter` to `agents-plugin-tool/go.mod`, using only `gotreesitter` and `grammars/runtime`, never aggregate `grammars`.
- Implement `internal/wscodeindex` with:
  - (a) the deterministic Core100 pack builder tool under `agents-plugin-tool/scripts/` and a managed downloader/verifier following `wscomputeruse/install.go`: HTTPS-only, embedded SHA-256, atomic stage-and-rename into `<CacheRoot>/grammars/gotreesitter-v<ver>/`, mirror and local-dir override, non-blocking async fetch on demand, and `grammarruntime.LoadLanguage` errors-as-values with corrupt-blob recovery and 0 panics;
  - (b) global-only `code_index.{enabled,grammar_mirror_url,grammar_local_dir}` across `wsconfig`, `config_registry*`, `config_tuning_catalog.go`, `dashboard-settings-catalog.json`, `wsconfigservice/transfer_portability.go`, and all 3 `agents-plugin-wsflow/*config-manifest.json` files;
  - (c) the central WAL + FTS5 SQLite store at `filepath.Join(layout.SharedDir, "code-index.sqlite")` keyed by `(blob_oid, parser_version)`, `--git-common-dir` `.git`-file-safe worktree resolution, clean blob enumeration via `git ls-tree` + `git cat-file --batch` (zero working-tree opens), a `git status --porcelain=v1 -z -uall` dirty overlay stored per `(39)` with bounded warm snapshot reuse per `(41)=b` (HEAD OID + index mtime + 1-2 s TTL), the `worktrees` / `worktree_files` scoping per `(34)`, vendored/minified exclusion, the `min(4, NumCPU)` cold parse cap, the pinned FTS-first scoped `CROSS JOIN`, the bounded GC sweep per `(37)`, a daemon-owned manager injected through `ServerOptions` with owner-only close in `(*Server).Close` per `(35)`, and the guard signals per `(40)`;
  - (d) the Group A definitions extractor (`def`, `fn`, `method`, `type`, `const`, `var`, `macro`, `test`) for Go, TypeScript, TSX, JavaScript, and Python, plus generic fallback extraction for other Core100 languages where AST definitions exist, recording `has_error` and Tier 1/2/3 counts;
  - (e) append Row 83 (T0) to `ai-docs/manuals/release-compatibility.md`.
- Deferred to Phase 2: `fs.grep` MCP schema, handler, and formatter integration and MCP golden updates.
- Deferred to Slices 2-4: Group B/C hybrid kinds, C/C++/Rust custom 3-tier extractor and guard exemption, warm `git status` watcher and Windows V3 verification.

Verification boundary: unit and race tests for `internal/wscodeindex` covering:

- the zero-aggregate-import guard;
- the corruption matrix (missing, nil, empty, garbage, truncated, bit-flip -> clean error, 0 panics);
- HTTPS, SHA-256, atomic publish, mirror, and local-dir behavior via `httptest.NewTLSServer`;
- multi-worktree clean-blob reuse with verified 0 working-tree opens on the second worktree;
- warm snapshot reuse (`(41)=b`): reuse while HEAD OID, index mtime, and TTL are unchanged; invalidation and refresh on each mismatch;
- dirty overlay isolation, and worktree scoping (`(34)`): no symbol from another worktree or a stale revision appears in results or counts;
- GC sweep (`(37)`): unreferenced blobs and old `parser_version` rows are removed in bounded batches; GC interleaved with cold indexing and dirty insertion never deletes a freshly parsed blob (`(44)`);
- single manager ownership (`(35)`): two `Server`s sharing a daemon manager share one DB handle and one worker cap, and a standalone `Server` closes its own manager;
- guard signals (`(40)`): non-HTTPS mirror rejected at config write, local-dir SHA mismatch skipped with a note, panic-to-error `recover()` boundary;
- the FTS-first query plan (`EXPLAIN QUERY PLAN` asserts FTS5 first);
- the `min(4, NumCPU)` concurrency bound;
- config registry and manifest parity tests;
- `go test -race` on affected packages.

### Result (c769e1ee52) - 2026-12-25

- Added a daemon-owned index manager with per-clone writer queues, bounded parse slots, WAL, trigram FTS5 and a revision check on each worktree mapping. Git blobs and dirty overlays share extraction by content and language. Snapshot hits check HEAD and index mtime within a two-second TTL. Group A extraction, background collection and scoped paging are covered in `internal/wscodeindex`.
- The Owner selected the upstream Core100 set minus GPL-3.0 caddy and disassembly, without replacements (7522). The deterministic Core98 archive has 98 grammars, LICENSE, README and THIRD_PARTY_NOTICES. The embedded SHA-256 is `7492be4621568cbbbb467f8bee25d008747bd1883c5acd980ec35d7a5269e3bb`. Under (7782), the generator supplies a local MIT-only runtime subset because importing upstream runtime retained excluded scanners at init. The lead published and verified the approved release under (7783).
- Registered the three global settings once as Go builtins with transfer rules, dashboard catalog and translations. The adapter manifests stay unchanged because `config_manifest.go:193,230-256` rejects foreign or duplicate keys. T0 evidence is in Row 88 of the compatibility manual after parallel allocations.
- Offline checks passed including the race detector on the index, grammar pack and affected configuration and server paths, static wait and process guards, and asset generation checks. The integrated run recorded 1,057 passes, 29 skips including subtests and zero warnings. The unchanged remote-chat drawer test timed out in the full frontend run and passed in isolation.
- Zero-tag CGO-disabled builds for Darwin arm64, Linux amd64 and Windows amd64 had no Caddy, Disassembly or Nim external scanner symbols. Python retained 53 symbols per full binary and 29 in the smaller registration probe. Both normalized sets were unchanged across the runtime substitution.
- Full review of `dddbc09ac9..9267eb0829` found two Important performance issues. Commit `57b8712059` bounds the FTS sort to 50,001 rows and resumes by key in the same read snapshot when excluded paths fill the window. Commit `c769e1ee52` counts the union of indexable changes and retains up to 4,096 dirty fingerprints through overflow. Vet and all 85 index tests passed under race with zero skips and warnings. All four large reviewers recorded clean receipts for `dddbc09ac9..c769e1ee52` after reviewing the repairs. Minor items include repeated ranking passes for broad matches with selective filters, incremental indexing costs, Go test-name heuristics, and optional test and maintenance improvements.

### Phase 2: fs.grep T0 additive kind/match_in surface, grouped YAML/tabular JSON output, Tier 3 fallback, and golden verification

Depends on Phase 1's landed `internal/wscodeindex` store and query API.

Goals:

- Extend `internal/mcp/toolsot/02_execution.d.ts` with additive `kind` (Group A 8 values or array) and `match_in` (`"name" | "signature" | "all"`), and regenerate `internal/mcp/tools_generated.go` via `ws-toolgen`.
- Wire `internal/mcp/server_fs.go` (`case "fs.grep"`, advanced flag) and `internal/mcp/server_fs_walk.go` (`fsGrepOptions`, `fsGrepWithOptions`) with default `limit: 20` when `kind` is set, leaving raw text mode at `100`, and kind-mode argument semantics per `(36)` (RE2 `pattern` on `match_in` fields, `path` / `glob` scoping, visible error for non-default `mode` / `before` / `after` / `context_lines` with `kind` per `(45)`, exact Go-side paging per `(43)`).
- Implement the grouped language-agnostic YAML frontmatter + `@relative/path` + `start-end` + `-::member` + body-elided signature + `[meta]` text formatter and the interned tabular JSON formatter (`files[]`, `cols[]`, `rows[][]`).
- Implement always-on `+N possible / +M text` degradation notices, conditional Tier 3 counting per `(41)=b` (`text: not_counted` / `"text_counted": false` when Tier 1+2 fill `limit`), and automatic Tier 3 `git grep --untracked` fallback (`(39)`) with `index_status: downloading | offline | disabled | partial` (never a silent zero-result).
- Update `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json`; `testdata/harness-wording/*` goldens stay unchanged per `(42)=ok`.

Verification boundary: MCP handler tests (`server_fs_search_test.go`, `server_fs_json_test.go`, golden parity tests) verifying:

- raw `fs.grep` backward compatibility;
- Group A `kind` + `match_in` text and tabular JSON outputs;
- pagination (`offset`, `limit`, `next_offset`) per `(43)`, including a case where the RE2 post-filter rejects rows between pages (no skipped or repeated rows, exact counts) and a row-cap case that emits the lower-bound note;
- Tier 3 fallback under offline, downloading, and disabled states;
- `devenv`-scale warm definition query latency `<50 ms` p95 end to end on warm hits (snapshot reused, Tier 3 skipped) in an opt-in/benchmark check per `(41)=b`;
- conditional Tier 3 per `(41)=b`: Tier 3 runs and `counts.text` is exact when Tier 1+2 < `limit`; otherwise `text: not_counted` (text) / `"text_counted": false` with `counts.text` omitted (JSON), and the degradation notice stays present;
- `harness-wording` goldens unchanged (`(42)=ok`);
- kind-mode argument semantics per `(36)` / `(45)` (substring match via trigram prefilter, RE2 post-filter, explicit raw-mode defaults accepted as no-ops, non-default raw-mode-only args rejected);
- the Owner-gated Core100 publish check per `(38)` (manual opt-in: embedded URL resolves and SHA-256 matches);
- repo static/process guards (`TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`);
- a `CGO_ENABLED=0` cross-compile check for `GOOS=windows GOARCH=amd64`.

### Result (91c2ae51b3) - 2026-12-25

- Added optional `kind` and `match_in` to `fs.grep`. The handler dispatches symbol requests before the existing raw walker so raw defaults and output stay unchanged. Symbol pages default to 20, apply scope and RE2 filtering before paging, and return grouped signatures or tabular JSON. Short pages include text matches. Full definition pages skip that scan and report that text was not counted.
- The text fallback uses git grep to narrow candidates and Go to check lines. The scope filters protected paths from results and counts. Commit `fb87a20c8d` resolves credential aliases once per operation and propagates credential scan budget errors. Tests exercise clean, dirty and untracked files after changing the protected root on a warm snapshot.
- Merged `develop` at `47e5bc15dc` in `24bc46bb3c`. Regenerated Go schemas, both goldens and package assets with the project generators. Parity and asset checks passed. The schema measures 1,416 B for ws and 1,420 B for wsflow against the 1,450 B limit. Harness wording and the 33-asset canary contract stay unchanged. Row 88 records T0 evidence between unchanged rows 86 and 89.
- Offline race checks passed for the index (98), affected MCP cases (246 passes, 12 skips including subtests for heavy fixtures and platform differences), dashboard (24) and daemon (3). The six static and release checks passed, including both wait and Windows guards. Zero-tag CGO-disabled Darwin arm64, Linux amd64 and Windows amd64 builds retained the Phase 1 scanner counts. These checks emitted zero warnings.
- Full review of `6c182b4f52..f39652d27b` identified an offline fixture issue. Commit `91c2ae51b3` resolves the pinned grammar directory before isolating HOME and preserves timing overrides in timing builds. Vet, 52 affected race tests with GOPATH and GOMODCACHE unset, and both static guards passed with zero skips or warnings. On 17,522 files with local Core98 grammars, 100 warm calls measured 27.74 ms median and 45.07 ms p95 against the 50 ms target. Cold indexing took 23.13 s.
- Four large reviewers cleared `6c182b4f52..91c2ae51b3` after reviewing the repair. Minor findings cover helper duplication, additional edge-case assertions, status and lower-bound note order, and one shared snapshot limitation. If one session denies a dirty path that another allows, the second session can miss its definitions for up to the two-second snapshot TTL.
