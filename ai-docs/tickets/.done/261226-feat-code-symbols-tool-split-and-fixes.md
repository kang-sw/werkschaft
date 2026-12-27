---
title: "Tree-sitter 심볼 탐색 전용 도구(ws/code.symbols) 분리 · 벤치마크 3건 결함 수정 · explore 2줄 라우팅"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261225-feat-code-index-core-and-symbol-grep: prerequisite
  261225-feat-fs-grep-hybrid-usage-and-lexical-kinds: prerequisite
  261225-feat-code-index-rust-3tier-extractor: parked pending post-split re-benchmark
  261203-research-ws-code-review-graph-go-port-and-roi: "(07)=a additive typed fs.grep symbol params superseded by (7706)=a"
  261213-feat-explore-one-depth-sub-delegation: "landing-order soft link (ready/); both edit agents-plugin-wsflow/rsrc/explore/explore.md, its manifest hash and the harness-wording explore goldens; whichever lands second regenerates them"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: cd15cd040e3c3b24
sage-review-design-reviewed: cd15cd040e3c3b24
promoted: 2026-12-26
completed: 2026-12-26
---

# Split Tree-sitter Symbol Search into ws/code.symbols and Fix Benchmark-7683 Defects

## Background

Slices 1-2 of the epic exposed Tree-sitter symbol search as the additive `kind` / `match_in` parameters of `ws/fs.grep` (Row 88). An 18-run A/B benchmark of that surface (benchmark `7683`) showed it does not pay for itself in its current shape:

- Strict accuracy improved only +1.0 pt (35.5 -> 36.5 of 45); the Small tier regressed 11 -> 9 of 15; Codex regressed on wall time, LLM calls and ops; overall wall time rose +68% (124.6 s -> 209.9 s).
- Live dogfood measurements on the landed code:
  - Single-file outline with `limit: 10` took 215 ms and returned a clean 1 KB result; the same query with `limit: 50` took 1,725 ms and returned 583 polluted body lines. Raw text `fs.grep` on the same input took 1 ms.
  - Direct (non-`do`) `format: "json"` responses were unbounded: 107 KB and 705 KB payloads observed.
  - Dotted `proc\.Close` with `kind: "possible_call"` returned `confirmed: 0` in 2,444 ms.

Owner decisions taken on the benchmark results: `(7706)=a` and `(7708)=a` (below).

## Decisions

Owner-confirmed unless marked auto-confirmed.

- `(7706)=a`: Split symbol search out of `ws/fs.grep` into a dedicated standalone MCP tool. Add a concise 2-line routing rule to the existing `explore` playbook rather than creating a new `code-explorer` playbook. Park the Rust 3-tier expansion (`261225-feat-code-index-rust-3tier-extractor`) back in `todo/` until `ws/code.symbols` lands and a re-benchmark proves positive ROI.
  - Rejected: keeping symbol modes inside `ws/fs.grep` (over-triggers Small models and blurs text vs AST semantics); creating a dedicated `code-explorer` playbook up front (adds a lead routing tax before the tool UX is fixed).
  - Supersedes: `261203-research-ws-code-review-graph-go-port-and-roi` `(07)=a` (kind-filtered symbol search as additive typed `fs.grep` parameters) and the additive-`fs.grep`-args part of its `(26)=ok`.
- `(7708)=a`: Name the tool `ws/code.symbols` (Code Mode `ws.code.symbols` / `ws.code_symbols`, direct MCP `mcp__ws__code_symbols`) at `@tier 2`, matching `fs.grep` and adding zero Tier-0/1 prompt bloat.
  - Rejected: `ws/fs.symbols`, `ws/code.grep`, `ws/symgrep`. `code.symbols` opens the `code.*` namespace, signals symbols/outlines over general text grep to Small models, reads naturally with an optional `pattern`, and aligns with LSP `DocumentSymbol` for a possible future Markdown heading follow-up.
- Compatibility tier is `T0-exempt` (pre-`v0.57.0`). Verified against tag `v0.56.2`: `internal/wscodeindex` did not exist there and `fs.grep` had no `kind` / `match_in` params; `ai-docs/manuals/release-compatibility.md` Row 88 (line 239) is marked `[Unreleased as of v0.56.2]`. Therefore `kind` and `match_in` are removed from `ws/fs.grep` cleanly, with no alias and no deprecation window. Row 88 and the `fs.grep` / `code.symbols` return-shape baseline entries are updated accordingly.
- `(9120)` [technical, auto-confirmed]: Tool admission reach. `code.symbols` joins every allowlist that admits `fs.grep` today: `fsReadToolNames` (`server_exec_cutover.go`, and through `isFSReadTool` its consumers `code_mode_catalog.go`, `server_inventory.go`, `lead_delegation_gate.go` `leadDelegationRefusal`), `ChildSafeWSTools` (`wsagent/builtin.go`), `routerExploreTools` (`wsagent/router_silent.go`), `CodexReadWSTools` (`wsagent/exec_cutover.go`), `fsCutoverReplacement` (`wsagent/fs_cutover.go`) and the `werk/agent.go` parallel MCP set. It stays out of `RigStudioToolset` and the Rig Studio tool-name mapping (`wsagent/rig_studio_permission.go`), and a Rig Studio session calling it gets a refusal, preserving today's `kind` refusal (`fs_symbol_search.go` `fsGrepSymbol`). Chosen over a narrower set because it preserves the reach `fs.grep`'s symbol mode already had, so read-only `explore` children can follow the new routing rule.
- `(9121)` [technical, auto-confirmed]: The F2 direct-JSON truncation signal is the existing `SymbolGrep` `next_offset` plus a `notes[]` entry, over adding a new `truncated` field. This keeps the `SymbolGrep` shape (`toolsot/02_execution.d.ts`, `type SymbolGrep`) unchanged apart from its move to `code.symbols`.
- `(9122)` [technical, auto-confirmed]: Return shapes. `code.symbols` declares `@returnShape SymbolGrep`, moved verbatim, and `fs.grep` narrows to `@returnShape TextGrep`. `return_shape_maps_test.go` drops the `fs.grep` branch-1 `kind` case and adds a `code.symbols` case. Chosen over keeping the `TextGrep | SymbolGrep` union on `fs.grep`, which would advertise a branch `fs.grep` can no longer return.
- `(9123)` [technical, auto-confirmed; amended per Sage design 2026-12-26]: F1 Tier-3 gating is per path, not global. With a pattern, Tier 3 is skipped only for paths the index serves: `wscodeindex.Result.Status == ""` (set when every indexable file is mapped, `wscodeindex/snapshot.go`) AND the path's language is indexed. Tier 3 still runs, through the new pathspec, over in-scope paths whose extensions are not indexed (YAML, Markdown, shell, Rust while its extractor is parked), for example by `:(exclude)`-ing the indexed extensions. A non-empty status (`downloading`, `offline`, `disabled` or `partial`, surfaced as `SymbolGrep.index_status`) keeps the full Tier-3 fallback. Outline mode (empty `pattern`) always skips Tier 3. Whenever Tier 3 is skipped or narrowed, a visible note points to `ws/fs.grep` for raw text. Macro-hidden C/C++ definitions stay covered only by Tier-2 candidates plus the `ws/fs.grep` note; do not re-add Tier 3 for indexed languages. Chosen over a global `Status == ""` skip, which would silently drop unsupported-language hits and break the parent epic's `(06)=a` three-tier degradation. It also keeps the fix for the 583-line pollution, because indexed-language hits no longer get text backfill.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md
- Convention: ai-docs/manuals/skill-authoring.md
- Convention: ai-docs/manuals/wsflow-mirroring.md
- Convention: ai-docs/manuals/release-compatibility.md
- Convention: ai-docs/manuals/performance.md
- Convention: ai-docs/manuals/testing.md
- Out of scope: a Markdown heading/section extractor (optional follow-up); the Rust 3-tier extractor (`261225-feat-code-index-rust-3tier-extractor`, parked in `todo/`); a new `code-explorer` playbook.
- Verification: targeted `go test -race -run '^...'` only for touched concurrency/queue tests (`internal/wscodeindex`); never an unfiltered mega-package `-race` on `internal/mcp` or `internal/wsagent`.
- Shipped-surface boundary: every `agents-plugin-wsflow/rsrc/` prompt update stays downstream-neutral (no devenv-only references).

## Prior Decisions

- 261203-research-ws-code-review-graph-go-port-and-roi (2026-12-03, Confirmed Decisions): "`(07)=a`: ship kind-filtered symbol search as additive typed `fs.grep` parameters (`symbol_kind`, `match_in`; Go/TS first, C/C++ as optimistic candidates behind it) with always-on degradation notices" — bearing: contradiction-candidate
- 3768e42a94 (2026-12-25, commit): "Rejected: running Tier 3 always (wasted scan on full pages); per-row os.Stat/open in Include (warm-path cost); surfacing manager error strings (path/credential leak risk)." — bearing: supports
- 1e4a693425 (2026-12-25, commit): "Per-clone queue is a cap-1 channel acquired cancellably in the caller goroutine rather than a worker goroutine: Search refresh+query and each GC batch hold it" — bearing: constrains
- 1e4a693425 (2026-12-25, commit): "Refresh stays synchronous inside Search (lead directive, for correctness and latency measurement). On refresh error the worktree snapshot is dropped and no query runs" — bearing: constrains
- 9459204172 (2026-12-25, commit): "Registry lives on cloneState under Manager.mu (not the clone queue) so HintWrite and watcher callbacks record synchronously while a refresh runs" — bearing: constrains
- 683b43cdac (2026-12-25, commit): "Pure Group A path kept byte-identical (golden parity); B/C path branches before definitions so Slice 1 replies never change." — bearing: constrains
- 261225-feat-code-index-warm-refresh-and-win-v3-verify (2026-12-26, Result): "Phase 2 delivered guarded write hints, bounded prefetch, targeted overlay refresh, Windows subtree watches and the query-only revision." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | mcp toolsot/02_execution.d.ts, server_fs.go, fs_symbol_search.go, fs_symbol_format.go, dispatch/schema/guard tables; wscodeindex text.go, usage.go, manager.go, usage_classify.go; wsagent builtin.go, router_silent.go, exec_cutover.go, fs_cutover.go; werk/agent.go#L184; wsi18n tables x11; rsrc explore.md, code-reviewer.md, subagent-rules.md, wsflow-guide-capabilities-and-flows.md; release-compatibility.md Row 88 |
| scope.surface | public-interface | new MCP tool code.symbols; kind and match_in removed from fs.grep schema (toolsot/02_execution.d.ts#L461-L466) |
| scope.new_public_symbol | yes | ws/code.symbols (no namespace code exists in toolsot today) |
| scope.new_type_contract | yes | new code.symbols argument schema; SymbolGrep return shape moves from fs.grep to code.symbols per (9122) |
| scope.test_surface | existing | mcp fs_symbol_{integration,usage,search,credential,schema,format,timing,refresh_timing,prefetch}_test.go and server_fs_json_test.go#L432 migrate from fs.grep kind; wscodeindex text_test.go, usage_test.go, manager_test.go; return_shape_maps_test.go#L330-L333; harness-wording explore goldens; no existing pathspec or concurrent-read Search test |
| complexity.reuse_points | confirmed | fsGrepSymbol fs_symbol_search.go#L41, fsSymbolRequested fs_symbol_scope.go#L68, formatFSSymbolPage fs_symbol_format.go#L72, isFSReadTool server_exec_cutover.go#L26, SymbolGrep shape 02_execution.d.ts#L390 |
| complexity.side_effect_risk | high | per-clone queue rework touches refresh/prefetch/GC serialization over a WAL store with storeMaxOpenConns 4 (manager.go#L124-L129, store.go#L53); tool allowlists across mcp and wsagent change admission |
| risk.correctness | high | concurrent readers vs refresh writer and snapshot ownership (manager.go#L124-L126); classify offset change in usage_classify.go#L108; git pathspec scoping in runTextGrep text.go#L117-L134 |
| risk.fit | moderate | must keep golden parity of text fs.grep and SymbolGrep output while splitting dispatch across many tables |
| risk.test | moderate | many golden and return-shape baselines plus targeted race tests; new pathspec and concurrent-read tests needed |
| risk.security_or_contract | moderate | admission lists (ChildSafeWSTools, CodexReadWSTools, routerExploreTools, fsCutoverReplacement), Rig Studio refusal and credential check must carry over; T0-exempt removal per Row 88 release-compatibility.md#L239 |

## Phases

### Phase 1: Split ws/code.symbols, Fix Benchmark-7683 Defects (F1/F2/F3), Add Optional-Pattern Outline, and Update Playbooks

Anchors below were checked against HEAD `274c3c877e`; find code by the named symbol/search rather than line number. Paths are under `agents-plugin-tool/internal/` unless noted.

1. **New `ws/code.symbols` tool (`@tier 2`) and clean `ws/fs.grep` restoration.**
   - Declare `namespace code { function symbols(...) }` in `mcp/toolsot/` (`02_execution.d.ts`, where `fs.grep` `kind` / `match_in` live today, or a new `toolsot` `.d.ts` file; no `namespace code` exists yet, and `toolgen/generate.go` `GenerateDir` reads every sorted `.d.ts`, so a new file is picked up). Parameters: optional `pattern`, `path`, `glob`, `kind`, `match_in`, `case_insensitive`, `literal`, `respect_gitignore`, `offset`, `limit`, `format` (`text|json`), `session_key`. Return shape per `(9122)`.
   - Empty or omitted `pattern` returns a fast symbol outline scoped by `path` / `glob`; `kind` defaults to `"def"` when omitted. The Group B usage kinds (`possible_call`, `import`, `type_ref`, `ref`) and Group C lexical kinds (`code`, `comment`, `string`) need a pattern and are rejected with a clear, actionable error when `pattern` is empty; outlines accept only the Group A definition kinds (`def`, `fn`, `method`, `type`, `const`, `var`, `macro`, `test`).
   - Outline mode branches before the paths that reject an empty pattern today (`parseFSSymbolArgs` in `mcp/fs_symbol_scope.go`, `compileText` in `wscodeindex/text.go`). It must be scoped in SQL, not only through the Go `Include` callback over the pager (`wscodeindex/query.go` `compileQuery` gets no FTS literal for an empty pattern). Add a `path` equality/prefix predicate and order outline rows by `(path, start_line)` instead of tier-first. Prove the speed with a `//go:build timing` assertion against the warm reference in `261225-feat-code-index-warm-refresh-and-win-v3-verify`.
   - Remove `kind` and `match_in` (and the `kind` prose in the `fs.grep` doc comment) from `ws/fs.grep` in `toolsot/02_execution.d.ts`, and remove the `fsSymbolRequested` / `fsGrepSymbol` branch from `case "fs.grep"` in `mcp/server_fs.go`, leaving `ws/fs.grep` a pure fast text grep.
   - Wire `code.symbols` into every dispatch/schema/guard/catalog table: `mcp/server_dispatch.go` (`case "fs.read","fs.grep",...` and the `isFSReadTool` branch), `mcp/server_exec_cutover.go` (`fsReadToolNames`; `isFSReadTool` also feeds `code_mode_catalog.go`, `server_inventory.go` and `lead_delegation_gate.go` `leadDelegationRefusal`), `mcp/server_schemas.go`, `mcp/server_schemas_workspace.go`, `mcp/split_base.go` (both fs tool switches, including `splitBaseRefusalText`), `mcp/do_tool.go` (`doSplitBaseGuardKeys`), the Rig Studio refusal (`fsGrepSymbol` today; reword away from "drop kind"), the credential check (`CheckGitWorktreeCredentials` in `fsGrepSymbol`), the `wsagent` allowlists per `(9120)`, the `name == "fs.grep"` glob-matcher selection in `mcp/server_fs.go` (`compileFSGrepGlobMatcher`, so `code.symbols` globs keep the `fs.grep` glob semantics), and the `werk/agent.go` parallel MCP set (`fs_grep` -> add `code_symbols`). Relabel the `lim.fit("fs.grep", ...)` calls in `mcp/fs_symbol_format.go` and reword the output tip and refusal texts that say "drop kind for raw text". `mcp/tool_catalog.go` and `mcp/tool_visibility.go` carry no per-tool `fs.grep` entry; catalog tier rows come from `tools_generated.go`.
   - Regenerate `mcp/tools_generated.go`, `mcp/testdata/tools_golden.json` and `mcp/testdata/return-shapes/baseline.json` (which has `fs.grep` root-shape entries and no separate `SymbolGrep` entries). Update `mcp/return_shape_maps_test.go` per `(9122)` and `ai-docs/manuals/release-compatibility.md` Row 88.
   - Rename the user-visible description that still says "fs.grep kind and match_in": `mcp/code_index_config.go` `codeIndexEnabledKey.Description`, and `js.settings.key.code_index.enabled.description` in all 11 `wsi18n/tables/*.json` locale files.
   - Migrate the existing symbol-mode tests from `fs.grep` + `kind` to `code.symbols`: `mcp/fs_symbol_{integration,usage,search,credential,schema,format,timing,refresh_timing,prefetch}_test.go` and the `kind` paging helper in `mcp/server_fs_json_test.go`.

2. **F1: forced whole-repo `SearchText` backfill and per-clone serial queue.**
   - `mcp/fs_symbol_search.go` (`fsGrepSymbol`) currently calls `wscodeindex.SearchText` in the `else` branch of `if defs >= a.limit`, with no index-health or empty-pattern check. Stop doing so when the index is healthy per `(9123)`, and always skip the text backfill in outline mode (empty `pattern`). Keep the Tier-3 text fallback strictly for unindexed, unsupported or degraded paths, gated per path as `(9123)` specifies.
   - `wscodeindex/text.go` (`runTextGrep`, which ends argv with a bare `--` and takes no path parameter today) and its `wscodeindex/usage.go` caller: pass the normalized repo-relative `path` / directory prefix as an explicit git pathspec (`-- <pathspec>`) so single-file or directory-scoped text/usage queries never scan the whole repository. Scoping is only post-filtered through `Include` today. `runTextGrep` strips `GIT_*` from the environment, so use `:(top,literal)` pathspec magic (or `--literal-pathspecs`) so paths containing `*`, `?` or `[` and directory prefixes stay exact. `Include` stays the protection and glob authority.
   - `wscodeindex/manager.go` (`cloneState.queue chan struct{}`, cap 1 per clone key; held by `Search` for all of `searchLocked`, including the synchronous refresh, by prefetch in `dirty.go` `runPrefetch`, and by GC `collect`; `SearchUsage` takes no queue): audit and remove unnecessary serialization of concurrent read-only symbol queries once the index refresh is current (for example a read/write split or read pool that decouples the refresh/prefetch writer from readers). The benchmark does not attribute latency to the queue (the 1,725 ms case is `SearchText`, which runs outside it), so measure first. A shape the code supports: hold the queue only for refresh and snapshot bookkeeping, run the query outside it (`runQuery` already opens one `BEGIN DEFERRED` WAL read, checks the worktree and retries on `errWorktreeChanged` in `wscodeindex/query.go`), and re-take it for `putSnapshot` / `dropSnapshot`. Keep commit `1e4a693425`'s rule that the `Include` / `OpenDirty` callbacks run only inside the caller's `Search` call. If the audit measures the warm queue hold as negligible, leave the queue unchanged and record the measurement in the Result. Preserve SQLite write safety (WAL, `_txlock=immediate`, `storeMaxOpenConns = 4` in `wscodeindex/store.go`), the queue-owned `db`/snapshot invariant documented on `cloneState` (or an equivalent replacement for it), and the `performance.md` SQLite discipline (`## Storage Types`). `performance.md` sets no code-index-specific latency budget; the warm-latency reference is `261225-feat-code-index-warm-refresh-and-win-v3-verify`.

3. **F2: unbounded direct `format: "json"` size.**
   - In `mcp/fs_symbol_format.go` (`formatFSSymbolPage` -> `formatFSSymbolJSON`, which emits every row with only a per-field `fsSymbolJSONFieldBytes` cut) and `mcp/server_fs.go` (`fsLimits.fit`, which passes direct replies through unchanged when `!lim.inDo`), apply an explicit whole-response byte cap to direct `format: "json"` responses as well: accumulate rows up to a bounded byte budget (a named constant sized against the direct text budget `fsResultBudget`; record the chosen value in the Result) and set `next_offset` plus a truncation hint per `(9121)`, mirroring text-mode budgeting (`fsResultBudget` and the text truncation notice), instead of passing 100-700 KB JSON through.

4. **F3: dotted `possible_call` / `ref` classified at the receiver start.**
   - In `wscodeindex/usage_classify.go`, the classify call `c.classify(uint32(ln.off + loc[0]))` positions on the receiver (`loc[1]` is used only for the empty-match skip). When a match spans a dotted/qualified expression (`proc\.Close`, `pkg\.Func`, `obj\.Method`), classify at the final identifier token (member name) inside the match range so `NamedDescendantForByteRange` (in `classify`) / `calleeRole` classify member calls and references as confirmed AST hits.

5. **Playbooks, guides and goldens.**
   - `agents-plugin-wsflow/rsrc/explore/explore.md`: replace the current `fs.grep` `kind` / `match_in` block with a concise 2-line routing rule: `ws/fs.grep` for literal text, regex, strings, logs and comments; `ws/code.symbols` for file/directory symbol outlines (omit `pattern`), signature/definition lookup, and AST-classified calls/references.
   - `agents-plugin-wsflow/rsrc/code-reviewer.md` (the `possible_call` / `ref` guidance line), `agents-plugin-wsflow/rsrc/subagent-rules.md` (the `fs.grep kind` lines) and `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md` (section `## Code Search (fs.grep kind)`): reference `ws/code.symbols` and remove the stale `fs.grep` `kind` instructions.
   - Regenerate `mcp/testdata/harness-wording/{claude,codex,pi}-render-explore.golden` (`WS_REGEN_HARNESS_WORDING_GOLDEN=1`, `TestHarnessWordingGolden`), and run `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` per `wsflow-mirroring.md` so `agents-plugin-wsflow/rsrc/manifest.json` and the packaged copies under `wspackage/generated/wsflow/rsrc/` follow. `261213-feat-explore-one-depth-sub-delegation` edits the same `explore.md`, manifest hash and goldens; whichever lands second regenerates them.

6. **Verification.** Tests must cover:
   - `ws/code.symbols` empty-pattern file outline: zero text backfill, SQL-scoped and `(path, start_line)`-ordered result, timing-tagged speed assertion; `kind` defaulting to `"def"`; Group B/C kinds rejected without `pattern`.
   - F1 per-path Tier-3 gating per `(9123)`: a pattern query over a healthy index returns no text backfill for indexed-language files, still returns Tier-3 hits for a non-indexed file in scope, and carries the `ws/fs.grep` note when Tier 3 is skipped.
   - Scoped `git grep -- <pathspec>`: never a whole-repo scan for a single file, including a path containing glob characters (new test; none exists today).
   - Concurrent read queries under targeted `go test -race -run '^...'` in `internal/wscodeindex`: two concurrent warm `Search` calls overlap (unless the audit kept the queue, with the measurement recorded), and a reader racing a refresh plus a GC `collectBatch` sees no race report and no stale rows; plus the existing queue/prefetch tests in `manager_test.go`, `dirty_test.go` and `watch_test.go`.
   - Direct `format: "json"` whole-response byte cap with `next_offset` pagination.
   - Dotted `proc\.Close` `possible_call` returns `confirmed > 0`.
   - `ws/fs.grep` no longer exposes or accepts `kind` / `match_in`.
   - Tool, return-shape and harness-wording goldens; Rig Studio, credential, read-only and lead-delegation gate tests (`rig_studio_role_test.go`, `lead_delegation_gate_test.go`); `wsagent` allowlist tests (`child_safe_mcp_tools_test.go`, `rig_studio_launch_test.go`, `agy_router_test.go`); `playbook_audit_rules_test.go`, which requires `<ns>/fs.grep` in the code-reviewer render, so `code-reviewer.md` keeps a `fs.grep` lookup mention; `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` freshness.

Done when every item above passes, `ws/fs.grep` is a pure text grep, and `ws/code.symbols` serves the split surface with the F1/F2/F3 fixes.

### Result (83bc9fe739) - 2026-12-26

Landed on `impl/develop/frame-vista-goes` (base 99023e33bb; develop ab75eab6ca merged at 329eb3e6ba; branch-own diff ab75eab6ca..83bc9fe739):
- 90f8886ff9: spine (`toolsot/24_code.d.ts`; `fs.grep` narrowed to text; wscodeindex `Query.Scope`/`ScopeFile`/`SkipIndexed`; `Indexable`).
- 0bf1b6c320: wscodeindex outline, SQL path scope, literal `git grep` pathspec, `SkipIndexed`, and F3 `qualifiedFinal`.
- 42ff651ab5 + b9fb09677f: MCP split and wiring across dispatch, schemas, split-base, ws/do, the lead gate, the wsagent/werk allowlists, 11 wsi18n tables and Row 88; generated `tools_generated.go`, tool golden and return-shape baseline.
- d6687ca1b9: `code.symbols` kept out of the cutover requirement sets.
- e00857baa6: outline mode (default limit 100), F1 per-path tier-3 gating, F2 16 KiB direct-JSON whole-row cut with `next_offset`, and the warm outline timing gate.
- 737c484e37: queue audit and reader/refresh/GC race test (test-only).
- 2c86255fb5: explore, code-reviewer, subagent-rules and guide prose, plus regenerated harness-wording goldens and rsrc manifest.
- 1937d9cb18: cmd/ws-mcp descriptor expectation.
- 83bc9fe739: review repair. Tier 3 now narrows only for files the index serves: `Result.ServedAll()`, only when `respect_gitignore=true`, and files over 2 MiB are kept.

Decisions and deviations:
- (9120) wording: `code.symbols` is admitted wherever `fs.grep` was (ChildSafe, Codex read, router explore, werk parallel) but is not in `fsCutoverReplacement` or `cutoverReplacement`, which are requirement sets. Requiring it would break native-tool cutover for custom profiles.
- Scope pathspec: a bare literal pathspec, because code-index git forces `GIT_LITERAL_PATHSPECS=1`, so `:(top,literal)` magic never parses. Consequently the `:(exclude)` of indexed extensions was not used.
- (9123): a capped index (any `LowerBoundNote`), a parse-failure note, a non-empty Status, or `respect_gitignore=false` keeps the full text fallback. Indexed-language files over 2 MiB stay in the text tier.
- Residual (accepted in review R2): a parse failure is noted only on the refresh that parsed it, so later healthy queries narrow past that file. The narrowed note names `fs.grep` as the recovery.
- Per-clone queue unchanged: query is 76-99% of warm hold, and concurrent modernc sqlite reads scaled 0.40-0.95x in a restructured prototype.
- Outline timing on 17,859 files: p50 3.98 ms, p95 19.08 ms, max 50.86 ms, against a 50 ms p95 gate (`WS_CODE_INDEX_TIMING_P95`).
- Compatibility: T0-exempt (postdates v0.56.2); Row 88 updated in place, no new row.

Verification:
- `go build ./...` and `go vet` ok, including `-tags timing`.
- Full suites ok: `internal/mcp` non-race on wsl-build (621.6s at 83bc9fe739), wsagent, werk, wsi18n, wsconfig, wscodeindex.
- `cmd/ws-mcp` ok with `-skip '^TestDashboardHostedAudit$'`. That test panicked on a nil whiteboard store from develop code, fixed on develop at a469e5f3d3.
- Targeted `-race` `TestManagerReadersRaceRefreshAndGC` ok (`-count=5`).
- Python `test_skill_dispatch_contracts` and `test_ws_manifest_contract` ok; `generate-package-assets.py --check` exits 0.
- Review FULL: four `:large` lenses over ab75eab6ca..1937d9cb18. Correctness found 1 Important, repaired in 83bc9fe739. R2 correctness re-review of 1937d9cb18..83bc9fe739 is clean with 1 accepted Minor. No escalation signals.
