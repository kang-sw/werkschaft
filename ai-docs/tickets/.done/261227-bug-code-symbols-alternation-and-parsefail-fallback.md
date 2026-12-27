---
title: ws/code.symbols 다중 OR 패턴 누락·파싱 실패 전역 폴백 해제 및 단축페이지 지연 수정
related:
  261225-epic-optimistic-layered-treesitter-symbol-grep: Parent epic tracking code.symbols readiness and post-fix verification re-measure.
  261225-feat-code-index-core-and-symbol-grep: Owns (06)=a mandatory 3-tier fallback and (41)=b short-page text counting.
  261226-feat-code-symbols-tool-split-and-fixes: Owns (9123) Tier 3 narrowing contract (read only files the index does not extract).
  261227-feat-code-symbols-field-preview-refresh-bound-and-tier1: Added (9697) persistent worktree-wide parse-failure count that exposed Cause 1.
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c07208853ef57041
sage-review-completeness-reviewed: c07208853ef57041
promoted: 2026-12-27
completed: 2026-12-27
---

# Fix ws/code.symbols alternation literal extraction, per-path parse-failure narrowing, and short-page fallback latency

## Background

During the 12-run N1–N6 `ws/code.symbols` benchmark on `devenv` (pinned commit `9df46cbb`, no diff through `bcc8c99fac` in `agents-plugin-tool/internal/{wscodeindex,mcp/fs_symbol*}`), warm healthy queries exhibited 1–3 latency spikes per Medium Arm D run totaling `20.4s`–`55.3s` (individual calls `3.4s`–`39.0s`), flipping all three Medium models from net LLM-time and tool-call reductions into `+8.9%` to `+12.8%` wall-time regressions.

The following paths explain how a query can scan broadly and omit definitions. Timings and five-way query counts below are historical benchmark observations.

1. **Persistent parse failures disable narrowing across the worktree (Cause 1).** `Result.ServedAll()` checks both a worktree-wide count of mapped files with errors and no symbols and parse-failure notes (`wscodeindex/index.go#L41-L68`, `indexer.go#L178-L185`, `snapshot.go#L196-L200`). While a failure persists, even a healthy subtree loses `SkipIndexed`. Mixed queries copy the definition count and merge usage notes, including independent candidate parse failures. Usage-only queries have no definition count (`mcp/fs_symbol_search.go#L163-L205,L331-L382`, `wscodeindex/usage.go#L560-L561,L612-L614`).
2. **Alternations without a shared required literal lose prefiltering (Cause 2).** `collectLiterals` skips `OpAlternate` but keeps qualifying literals in `OpConcat`, including factored prefixes (`wscodeindex/query.go#L241-L307`, `query_test.go#L481-L488`). For `foo|bar`, `compileText` produces an empty prefilter (`text_test.go#L117-L127`). Both text and usage then list every in-scope text file via `git grep -F -e ''`. Text streams the listing and skips eligible indexed files before opening when narrowed. Usage sorts the listing and limits classification to 200 candidate files. Both use guarded reads and 8 MiB/file and 256 MiB total scan limits (`text.go#L44-L50,L145-L169,L209-L250,L333-L375`, `usage.go#L51-L53,L143-L144,L304-L325,L458-L494`). The benchmark reported ~20,845 listed files versus 52 with five fixed-string `-e` operands (`12.2s`–`25.9s` vs `1.4s`).
3. **Broad candidate scans can omit definitions (Cause 3).** Without FTS, `scanStatements` streams by tier and path. The 50,000-row `RowCap` applies after `Include` and before RE2. It emits a lower-bound note and disables narrowing. FTS also retains this cap (`wscodeindex/index.go#L12-L28`, `query.go#L130-L153,L637-L646,L955-L964`). The live `ServedAll|LowerBoundNote` repro returned `3` confirmed definitions under `agents-plugin-tool/internal` and `0` repo-wide, both with the cap note. The benchmark reported `18` vs `21` for a five-way `fn`/`method` alternation without and with `glob:"*.go"`.

## Decisions

- Prior `(06)=a` (`261225-feat-code-index-core-and-symbol-grep`): Maintain 3-tier fallback semantics so `code.symbols` remains complete across indexed and unindexed files.
- Prior `(41)=b` (`261225-feat-code-index-core-and-symbol-grep`): Run Tier 3 text counting only on short pattern pages (`len(res.Rows) < limit` after paging Tier 1 + Tier 2). Outlines skip Tier 3 (`mcp/fs_symbol_search.go#L163-L205`).
- Prior `(9123)` (`261226-feat-code-symbols-tool-split-and-fixes`): Narrow Tier 3 on a healthy index to read only files the index does not extract; keep full fallback when index status is non-healthy, capped, or parse-failed. `(9787)` supersedes the blanket parse-failure fallback only.
- Prior `(9697)` (`261227-feat-code-symbols-field-preview-refresh-bound-and-tier1`): Retain persistent parse-failure tracking so failed indexed files are not silently skipped on later queries.
- `(9785)=a` (2026-12-27): Draft and promote a follow-up bug ticket addressing the short-page fallback latency defect before making a final ROI keep/drop decision on `code.symbols`.
- `(9786)=a` (2026-12-27): Keep the `treesitter-symbol-grep-benchmark` topic open until the post-fix Medium verification re-measure settles the 5%+ Go/No-Go cutline.
- `(9787)=ok` (2026-12-27): Track bounded per-path parse failures in the index snapshot (replacing the worktree-wide `ParseFailures == 0` gate for narrowing) and pass in-scope parse-failed paths to `SearchText(SkipIndexed: true)` so Tier 3 reads only non-indexed files plus those specific parse-failed paths, falling back to an un-narrowed scan only when the failed-path set overflows its cap. Apply the same per-path narrowing consistently to mixed definition+usage queries.
  - Rejected: Scoping only the integer `ParseFailures` counter to query `path`/`glob` (still disables narrowing on every repo-wide query whenever any single broken fixture exists anywhere in the worktree), or reverting `(9697)` persistent parse-failure tracking (reopens silent skipping of failed files on subsequent healthy queries).
- `(9788)=ok` (2026-12-27): Walk `syntax.OpConcat` and `syntax.OpAlternate` (handling Go `regexp/syntax` common-prefix factoring, anchors, and case-fold flags) to extract a disjunctive literal set whenever every alternation branch yields a sound literal, feeding SQLite FTS `OR` expressions (respecting FTS's `>=3`-rune token minimum) for definition queries and multi-`-e` fixed-string prefilters for `git grep` in `SearchUsage` and `SearchText`. Retain `RowCap` (50,000) and its un-narrowed lower-bound fallback contract for genuinely literal-free or `<3`-rune-branch regexes.
  - Rejected: Keeping single-conjunction `requiredLiterals` only (leaves unfactored disjunctions such as `foo|bar` listing all scoped text files via `git grep -e ''` and risks omitted definitions at `RowCap`), or raising `RowCap` globally without FTS prefiltering (still performs full table scans and leaves `SearchUsage`/`SearchText` alternation scans slow).
- `(9789)=a` (2026-12-27): Preserve `(06)=a` and `(9123)` (keep Tier 3 text counting for non-indexed + per-path parse-failed files on short pages) AND add a bounded Tier 3 text-tier wall-clock backstop (2–3 s deadline that stops cleanly and emits an explicit partial/lower-bound note in `notes[]` without changing `SymbolGrep` shape).
  - Rejected: `(9789)=b` (no wall-clock time budget on Tier 3, leaving literal-free regexes bounded only by 8 MiB/file and 256 MiB total byte caps); `(9789)=c` (skipping Tier 3 non-indexed text scans on pure definition kinds, which would amend `(06)=a`/`(9123)` and drop non-indexed text counts on `kind=def`/`type` queries).
- `(9790)=ok` (2026-12-27): Compatibility tier **T0** (unreleased post-`v0.56.2` surface per `ai-docs/manuals/release-compatibility.md` Row 88; `SymbolGrep` return shape stays unchanged with `notes[]`-only signaling and `code-index.sqlite` is a regenerable cache) on the `0.57.1` `develop` track as standalone bug ticket `261227-bug-code-symbols-alternation-and-parsefail-fallback` (per `(9762)=a` and `(9785)=a`).
- `(9791)=a` (2026-12-27): Promote `261227-bug-code-symbols-alternation-and-parsefail-fallback` to `ready/` immediately and hand off to Home Main for `0.57.1` dispatch (followed by Medium 3-model verification re-measure against the 5%+ Go/No-Go cutline).
  - Rejected: `(9791)=b` (keeping in `todo/` backlog).

- `(9798)` [announced]: Per `(9789)`, the deadline covers Tier 3 alone. Verify the warm query paths below without imposing an end-to-end deadline on refresh or usage classification.
- `(9799)` [technical]: Use the existing timing harness's isolated source clone and warm it before measuring selective short pages. Check that their Tier 3 work completes within the chosen backstop without a timeout note. Rejected: Reusing the full-page 50 ms gate, which measures calls that skip text entirely.
- `(9800)` [technical]: Set and record the finite failed-path cap and exact 2–3 s deadline during implementation. Rejected: Pinning an arbitrary cap without checking snapshot memory use.
- `(9801)` [announced]: Per `(9788)`, FTS needs a safe trigram from every branch. Git may use shorter safe fixed strings when they cover every branch. Otherwise keep the empty prefilter. A partial set such as only `Foo` for `Foo|ab` loses matches.
- `(9802)` [announced]: Under `(9788)`, a required newline rules out only its own branch for line matching (`text.go#L232-L236`, `usage.go#L278-L280`). Only mark the entire text pattern impossible if every branch is impossible.
- `(9803)` [technical]: Carry bounded usage failures and overflow through `UsageResult` and union them with the definition failures in `fsSymbolUsage` per `(9787)`. Rejected: Relying on the snapshot alone, which misses failures from live candidate parsing (`usage.go#L99-L105,L560-L561`).
- `(9804)` [announced]: Per `(9787)`, keep the full fallback after overflow until a complete path set is available again. A lower incremental count alone cannot recover missing paths (`indexer.go#L353-L376`).
- `(9805)` [technical]: Keep the narrowing note off on overflow. When the Tier 3 time limit expires, name the limit and suggest narrowing pattern, path or glob in the lower-bound note, even on an empty page. Rejected: A generic scan-budget message that leaves a timed-out page indistinguishable from an exhausted result when the requested offset has yet to be reached.

## Constraints

- Keep the `SymbolGrep` return shape and `testdata/return-shapes/baseline.json` unchanged; emit any partial/lower-bound signal via `notes[]` only.
- Preserve `OpenDirty` serial access guarantees (`wscodeindex/usage.go`) and mutex-guarded credential/path scope checks (`mcp/fs_symbol_scope.go`).
- Keep caller wording consistent with `(9787)` and `(9789)`. The condition for a wording update applies at `agents-plugin-tool/internal/mcp/toolsot/24_code.d.ts#L5-L8`, which currently promises full fallback on any reported parse failure and lists only byte and file limits for text. Regenerate `tools_generated.go` (`go generate ./internal/mcp` from `agents-plugin-tool`) and any affected golden data. Check `TestToolsGeneratedFreshness` and `TestToolsGoldenParity`.
- Follow unified test wait criteria (no raw sleeps or positive deadline loops; place elapsed-latency checks under `//go:build timing`, and test the Tier 3 deadline backstop deterministically via injectable clock or short deadline/fake clock).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- f503888302 (2026-12-27, commit): "Completeness notes require Result.ServedAll and, for usage kinds, !UsageResult.Incomplete" — bearing: constrains
- ed44a2b5a5 (2026-12-27, commit): "joiners verify HEAD, .git/index and hints themselves." — bearing: constrains
- 261226-feat-code-symbols-tool-split-and-fixes (2026-12-26, Result): "(9123): a capped index (any `LowerBoundNote`), a parse-failure note, a non-empty Status, or `respect_gitignore=false` keeps the full text fallback." — bearing: constrains
- 683b43cdac (2026-12-25, commit): "Mixed: definitions fetched whole (Offset 0, Limit RowCap) because SearchUsage returns only per-tier prefixes" — bearing: constrains
- f0b2637965 (2026-12-25, commit): "Git only prefilters: the fixed string is the longest requiredLiterals run (trigramSafe: no NUL/U+FFFD, folded runes only with all-ASCII orbits)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wscodeindex/{index,indexer,snapshot,query,text,usage}.go and agents-plugin-tool/internal/mcp/fs_symbol_search.go |
| scope.surface | cross-module | mcp passes wscodeindex.Result and Query through fsSymbolUsage and SearchText. |
| scope.new_public_symbol | no | Existing ws/code.symbols and SymbolGrep remain the caller surface (toolsot/24_code.d.ts#L5-L12). |
| scope.new_type_contract | yes | (9787) carries bounded failed paths and overflow from the snapshot and UsageResult to the text query. Query currently carries only SkipIndexed for this filter (index.go#L153-L160). |
| scope.test_surface | existing | wscodeindex/query_test.go, text_test.go, usage_test.go, detached_refresh_test.go and mcp/fs_symbol_{search,usage,timing}_test.go |
| complexity.reuse_points | confirmed | appendSafeRuns, trigramSafe, ftsExpression, compileText, runTextGrep, textScan.file, ErrTextIncomplete and fsSymbolOrderNotes |
| complexity.side_effect_risk | moderate | Shared snapshot refreshes update error counts. SearchText and SearchUsage share the git subprocess path (snapshot.go#L196-L200, text.go#L108-L127, usage.go#L311-L320). |
| risk.correctness | high | Dropping one alternative can exclude matches before RE2. A failed path skipped by both tiers loses all rows (query.go#L637-L646, text.go#L361-L365). |
| risk.fit | moderate | ServedAll controls both narrowing and positive completeness notes. Mixed results merge independent failure sources (fs_symbol_search.go#L79-L82,L168-L177,L371-L382). |
| risk.test | moderate | Existing tests pin an empty prefilter for a disjunction and require full pages in the warm latency cohort (text_test.go#L117-L127, fs_symbol_timing_test.go#L26-L56). |
| risk.security_or_contract | high | Failed paths pass through guarded reads. Scope and credential checks, serial OpenDirty access and the SymbolGrep schema must hold (fs_symbol_scope.go#L374-L444, usage.go#L458-L463, toolsot/24_code.d.ts#L5-L8). |

## Phases

### Phase 1: Fix per-path parse-failure narrowing, alternation-aware literal extraction, and short-page fallback bounds

- **Goal:** Eliminate the 3.4s–39.0s warm short-page latency spikes and the avoidable `RowCap` omissions on selective alternation queries in `ws/code.symbols`, restoring reliable Tier 3 narrowing, disjunctive prefiltering across definition/usage/text tiers, and a bounded Tier 3 wall-clock backstop.
- **Scope (locate by symbol/text search):**
  - Bounded per-path parse-failure tracking in `agents-plugin-tool/internal/wscodeindex` (`index.go`, `indexer.go`, `snapshot.go`, `text.go`, `usage.go`) with overflow fallback to un-narrowed scan, and consistent per-path narrowing across single-kind and mixed-kind (`def` + usage) queries in `agents-plugin-tool/internal/mcp/fs_symbol_search.go` per `(9787)=ok`. Cover both the full recount and incremental updates (`indexer.go#L287-L289,L353-L376`). Combine bounded failures from both sources and preserve overflow until the set is complete per `(9803)`–`(9804)`. Preserve the existing completeness-note gate under `(9694)`/`(9697)` (`mcp/fs_symbol_search.go#L77-L93`, `fs_symbol_search_test.go#L533-L552`).
  - Alternation-aware disjunctive literal extraction (`syntax.OpConcat` + `syntax.OpAlternate`, handling Go `regexp/syntax` common-prefix factoring, anchors, and case-fold flags) in `agents-plugin-tool/internal/wscodeindex/query.go` feeding SQLite FTS `OR` queries (`>=3`-rune token threshold) for definitions, and multi-`-e` fixed-string `git grep` prefiltering in `agents-plugin-tool/internal/wscodeindex/text.go` and `agents-plugin-tool/internal/wscodeindex/usage.go`, keeping `RowCap` (50,000) lower-bound fallback for literal-free or `<3`-rune-branch regexes per `(9788)=ok`.
  - Bounded 2–3 s Tier 3 text-tier wall-clock backstop in `agents-plugin-tool/internal/wscodeindex/text.go` and `agents-plugin-tool/internal/mcp/fs_symbol_search.go` that stops cleanly and emits an explicit partial/lower-bound note in `notes[]` while preserving `(06)=a` and `(9123)` per `(9789)=a` (caller wording and generation per Constraints). This bounds `SearchText`, including the git listing. Refresh waits and usage classification have separate paths (`fs_symbol_search.go#L65-L71`, `wscodeindex/usage.go#L304-L325`).
  - Unit, integration, and `//go:build timing` tests in `agents-plugin-tool/internal/wscodeindex` and `agents-plugin-tool/internal/mcp`.
- **Out of scope:** Changing the initial ~15–16s cold index build architecture on fresh worktrees, redesigning single-literal `SearchUsage` on-demand parsing beyond alternation prefiltering, or modifying `SymbolGrep` top-level wire schema.
- **Verification:**
  - `internal/wscodeindex` and `internal/mcp` unit/integration tests proving:
    - A persistent parse failure in an unrelated file does not disable Tier 3 narrowing for healthy indexed files in query scope, while matches in the parse-failed file itself are still returned as text (including after overflow followed by incremental repairs). Verify full fallback without a narrowing note during overflow and restored narrowing after a complete in-budget recount.
    - Selective branches such as `ServedAll|LowerBoundNote`, `(?i)Alpha|Bravo` and a five-way `fn`/`method` fixture drive FTS `OR` and multi-`-e` `git grep`. Check complete results against RE2 with matching rows beyond the original scan cap and fewer than `RowCap` filtered candidates. Cover anchors and common-prefix factoring (`MailRedirect|MailRouteGeneration`). Check paging and counts, including the existing difference between FTS name-length ordering and path-ordered scans (`query.go#L513-L523,L552-L579`, `manager_test.go#L347`).
    - Usage-only and mixed (`["ref","def"]`) queries include usage-side failed paths, including any missing from the snapshot, while keeping healthy indexed files out of Tier 3.
    - Literal-free and `<3`-rune-branch patterns (`A|B|C`, `(?i)A|B`, `Foo|ab`) preserve prefilter soundness and expected `RowCap` / un-narrowed lower-bound fallback behavior per `(9801)`. In `SearchText` and `SearchUsage`, `foo\nbar|baz` must still find `baz` (`text_test.go#L97`, `usage_test.go#L243-L256`).
    - Tier 3 wall-clock backstop stops cleanly at deadline (tested deterministically without raw sleeps) and emits an explicit partial/lower-bound note in `notes[]` while preserving `SymbolGrep` wire shape and `(06)=a`/`(9123)` behavior on non-timed-out short pages. Distinguish the local deadline from caller cancellation. Check the time-limit note at and before the requested offset per `(9805)` and partial counts and paging against `ErrTextIncomplete` handling (`text.go#L78-L82,L108-L127`, `fs_symbol_search.go#L206-L228`).
  - `//go:build timing` tests in `agents-plugin-tool/internal/mcp/fs_symbol_timing_test.go` covering warm short-page and alternation latency regressions. Measure the warm selective short-page cohort separately per `(9798)`–`(9799)`. The existing full-page cohort requires text to be skipped (`fs_symbol_timing_test.go#L26-L56`).

### Result (bc9629df7e) - 2026-12-27

- Definition snapshots and live usage queries now track failed paths together. The cap of 256 paths and 64 KiB of path strings accommodates up to 200 usage candidates while bounding snapshot memory. Overflow keeps the full fallback until a complete recount. Guarded reads remain serial.
- Alternatives use FTS OR and multiple fixed-string git grep patterns. The analyzer limits expansion to 32 branches and 8 KiB and weakens the filter when needed to preserve recall. FTS requires a safe trigram in every branch and retains name-length ordering. Scans retain path ordering and the existing RowCap.
- Tier 3 has a 3 s cooperative limit including the git listing. Expiry preserves counts and rows so far and signals a lower bound through `notes[]` even on empty pages. Caller cancellation is separate. A single opener or line match can overrun the limit. Refresh and usage classification have independent budgets.
- T0. Updated the tool description, generated catalog, shipped guide and manifest. The lead clarified the golden-data constraint for `baseline.json` and authorized only the two description hashes `detail_json_sha256["code.symbols"]` and `detail_text_sha256["code.symbols"]`. Comparison with the base confirmed byte identity everywhere else, including `brief_sha256`, `return_types`, `SymbolGrep` and every other tool.
- Verification passed for `wscodeindex` under `-race`, targeted MCP race tests, five repetitions of the new tests, toolgen, both TypeScript catalog checks, return-shape preservation, generated freshness, golden parity, schema byte caps, testwait and Windows static guards, and native, Windows and timing-tag vet. The wsflow Python suite passed with five skips. Package generation, `--check`, inventory comparison and four Go embedding and manifest checks passed. Final checks emitted zero warnings.
- In the isolated warm clone, short-page p95 was 995 ms for two alternatives and 1.315 s for five, with no timeout or row-cap note. The full-page control p95 was 21.3 ms over 100 samples.
- Full independent correctness, fit, test and performance review of `90488738707d..bc9629df7e` found no Critical or Important issues. Wide patterns producing 32 git strings can exhaust the text limit during listing. Coverage uses injected expiry and usage failures at the index boundary. Direct handler coverage of live classification failure, real timer expiry and over-budget literal expansion remain minor test gaps.
