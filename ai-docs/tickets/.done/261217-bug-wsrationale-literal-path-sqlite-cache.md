---
title: ws/rationale.query 리터럴 경로 검색 SQLite 캐시 적용 및 타임아웃 안내 정리
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8bfeaef3492a2b2c
sage-review-completeness-reviewed: 8bfeaef3492a2b2c
completed: 2026-12-17
---

# Route ws/rationale.query literal-prefix paths scans through SQLite commit cache and fix timeout advice

## Background

`ws/rationale.query` `paths` queries repeatedly hit the 20s scan timeout (`rationale scan timed out after 20s`) on large repositories during automated ticket fact population (`ticket-fact-populator`), while `text` and `site` modes stay fast.

Reported pre-draft empirical diagnosis (not re-measured during fact population) on this ~27,294-commit / 5,417-merge repository (`git 2.48.1.windows.1`):
- `queryScan` (`agents-plugin-tool/internal/wsrationale/rationale.go:313`) only consults `opts.CommitSource` (the SQLite commit cache in `internal/wsrationalecache`) when `len(pathspecs) == 0`.
- Any literal-prefix `paths` glob produces a git pathspec `:(top,literal)<prefix>` via `scanPathspecs` (`agents-plugin-tool/internal/wsrationale/glob.go:316-337`), deliberately bypassing the SQLite cache (locked by `agents-plugin-tool/internal/wsrationalecache/parity_test.go:151-156`) and running `git log --date=short --diff-merges=first-parent --name-only --full-history --full-diff -n 20001` (`agents-plugin-tool/internal/wsrationale/commits.go:61-68,85-89`).
- A single broad literal prefix (e.g., `agents-plugin-tool`, 15,812 matching commits) spends ~18.4s in git diffing alone inside the 20s total scan budget (`scanTimeout`, `commits.go:16-18`, `rationale.go:202-208`) that also covers `scanTickets` (~2,207 ticket files), `buildRecords`, and `assemble`.
- Meanwhile, `wsrationalecache` already stores per-commit changed paths (`commits.path_ids` + `paths` table, `agents-plugin-tool/internal/wsrationalecache/store.go:66-70`) with `MaxHistoryCommits = 50_000` (`agents-plugin-tool/internal/wsrationalecache/manager.go:167`), and already serves nil-pathspec wildcard globs (such as `**/*.go`) from the cache via in-memory path filtering without per-commit git re-diffing.
- Separately, the timeout error text (`classifyScanError`, `agents-plugin-tool/internal/wsrationale/rationale.go:238-240`) advises `narrow the query with since or paths`, which is misleading for default `paths` queries because `scanSince` (`rationale.go:294-299,881-893`) returns an empty `since` for tokenized text queries and for `paths` queries whose `kinds` includes `ticket` (the default); for `paths` queries only `kinds: ["commit"]` makes `since` restrict commit scanning (a pathless no-query `kinds: ["ticket"]` query keeps `since`).

## Decisions

- `(5472)=a` (Owner confirmed 2026-12-17, `dogfood-followups`): Route literal-prefix `paths` scans through the existing SQLite `CommitSource` cache whenever the cache is available/warm and within `MaxHistoryCommits` (falling back to git when `CommitSource` is nil, disabled, or returns a fallback error such as `ErrRepoTooLarge`), and fix the misleading timeout guidance so default `paths` timeouts do not falsely suggest adding `since` without noting that `since` applies to commit scanning only when `kinds` excludes `ticket` (e.g., narrow `paths` or restrict `kinds: ["commit"]` with `since`).
  - Rejected `(5472)=b`: Retaining the literal-pathspec SQLite cache bypass and only adding agent-guide workarounds (`kinds: ["commit"]` / narrower paths), because the SQLite cache already persists per-commit path lists and already serves non-literal path globs without full git re-diffing.


- (5528) [technical, reopened and auto-confirmed from autonomous design review]: Keep `CommitSource`/`CommitQuery` pathless. For complete cached history, use a bounded supplementary Git OID-selection walk with the same literal pathspecs, `--full-history`, ordering and since semantics as the uncached scan, stopping at `scanCap + 1`. Hydrate the selected commits from cached full payloads/first-parent paths in Git-selected order, retain the first `scanCap`, and derive truncation from the extra selected commit before final glob filtering. The selection walk must not request full bodies or per-commit changed-path output; instrument and measure it separately from full payload fallback. Missing selected OIDs or unusable source data decline cached serving; context cancellation/deadline must stop without launching fallback on a done context. Rejected: first-parent-path-only selection (secondary-parent differences can select a merge whose first-parent paths omit the query path), extending the exported seam, or a cache schema change. This replaces the initial fact-gap resolution after the reviewer supplied a concrete counterexample, while retaining (5472)=a cached payload reuse and (5529) incomplete-window fallback.
- (5529) [announced, auto-confirmed from fact-populator decision gap]: For literal-prefix queries, a source with nonzero `CommitSet.TruncatedAt` declines serving and uses the existing bounded git pathspec fallback. Citation: confirmed (5472)=a limits cached serving to history within `MaxHistoryCommits`; `source.go:45-50` defines nonzero `TruncatedAt` as incomplete HEAD history. Rejected: treating a recent global window as the first `scanCap` path-matching commits, which can omit older matches. Preserve existing pathless-source truncation behavior.
- (5530) [technical, auto-confirmed from fact-populator decision gap]: Timeout diagnostics retain their existing timeout/cancellation classification and duration, then advise narrower paths and explain that `since` reduces scanning only without a tokenized text query and, for paths queries, when `kinds` excludes `ticket` (for example `kinds: ["commit"]`). Rejected: unqualified "use since" advice or a text-query example that still ignores it. Test these semantic clauses rather than making an exact prose spelling a public contract.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Required manuals (`AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/shipped-surface-boundary.md`: Timeout diagnostic text emitted to agents must stay downstream-first and project-neutral.
  - `ai-docs/manuals/release-compatibility.md`: T0 transparent compatibility — no breaking MCP tool/argument changes and no incompatible SQLite cache schema changes.
  - `ai-docs/manuals/performance.md`: Avoid redundant hot-path git subprocess tree diffing and file I/O; keep cache lookups fast and bounded within `MaxHistoryCommits` / `MaxDBBytes`.
  - `ai-docs/manuals/testing.md`: All new or modified Go tests must follow unified wait criteria (`wstestutil.Wait*`, no unbaselined raw sleeps/timeouts) and Windows/CI parity guards.
- **Parity & graceful fallback:** Cached literal-prefix `paths` scans must match raw git pathspec scan semantics (exact file and directory prefix matching, glob filtering, merge handling, ordering, `scanCap` truncation semantics, and `since` filtering). When `CommitSource` is nil or declines to serve (e.g., `ErrRepoTooLarge`, cache disabled, or read error), `queryScan` must preserve clean fallback to git.
- **Regression test update:** Update the existing test in `agents-plugin-tool/internal/wsrationalecache/parity_test.go:151-156` (which previously locked in that literal pathspecs never consult `CommitSource`) to verify the new contract: literal pathspecs consult `CommitSource` when available and match git parity, while still falling back to git when `CommitSource` is absent or returns a fallback error.

## Prior Decisions

- 261214-feat-rationale-query-bound-and-sqlite-cache, Decisions (3931): "Literal-pathspec `queryScan` stays on the Phase 1 bounded Git path, as do `queryPickaxe` and `querySite`: Git narrows those by itself, so they rarely approach `scanCap`." — bearing: the literal-prefix bypass is superseded by Owner-confirmed (5472)=a; the earlier choice avoids merge-selection emulation from first-parent paths. Decision (3933) stores raw first-parent changed paths only. (5528) therefore preserves Git selection while reusing cached payloads; SQLite-free layering and other modes remain binding.
- cca474a8 (2026-12-15, commit): "The source reports the pre-filter history window even for since scans. The existing truncated and omitted fields convey that bound without changing the wire format or adding SQLite to wsrationale." — bearing: constrains
- c37c3348 (2026-12-14, commit): "Keep internal/wsrationale SQLite-free and free of internal/gitbatch imports per layering rules; wsgit.StreamRunner / wsgit.ErrStopStream decouple streaming and process-tree termination" — bearing: constrains
- 8055218c (2026-12-13, commit): "Use literal top-level pathspecs after --, retain full diff paths and merge history, and preserve post-scan glob matching. Unsupported prefixes fall back globally rather than trusting user Git syntax." — bearing: constrains
- 261214-feat-rationale-query-compact-high-signal-output (2026-12-14, Decisions): "Filter commits touching >50 paths from stemCommitPaths attribution rather than modifying Phase 2's SQLite commit cache" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsrationale/rationale.go, agents-plugin-tool/internal/wsrationale/source.go, agents-plugin-tool/internal/wsrationalecache/parity_test.go and related helpers/tests |
| scope.surface | cross-module | wsrationale source consumption and wsrationalecache parity tests change; exported seam and MCP arguments stay unchanged |
| scope.new_public_symbol | no | (5528) reuses existing CommitSource, CommitQuery, CommitSet and commit paths |
| scope.new_type_contract | no | (5528) retains the pathless CommitQuery contract in source.go:34-43 |
| scope.test_surface | existing | agents-plugin-tool/internal/wsrationalecache/parity_test.go and existing unit tests under agents-plugin-tool/internal/wsrationale/ |
| complexity.reuse_points | confirmed | existing CommitSource payload cache, scanPathspecs, bounded Git streaming and post-scan glob filtering |
| complexity.side_effect_risk | moderate | query path selection and timeout text change while cache sync writes and fallback behavior must remain compatible |
| risk.correctness | high | cached literal pathspec results must match git pathspec, merge, since, and scanCap truncation semantics exactly |
| risk.fit | moderate | must keep wsrationale SQLite-free, preserve existing CommitSource layering, and avoid schema or MCP contract changes |
| risk.test | moderate | parity coverage must expand for literal paths, truncation, ErrRepoTooLarge fallback, and timeout advice variants |
| risk.security_or_contract | moderate | timeout guidance ships to agents and CommitSource behavior sits on the T0 compatibility and layering boundary |

## Phases

### Phase 1: Route literal-prefix paths scans through SQLite commit cache and fix timeout advice

- Update `wsrationale` (`agents-plugin-tool/internal/wsrationale/rationale.go` and related helpers) so literal-prefix `paths` queries consult `opts.CommitSource` when available instead of unconditionally bypassing the cache whenever `len(pathspecs) > 0`, falling back cleanly to git `scanCommits` when `CommitSource` is nil or returns a fallback error.
- Implement (5528) bounded Git OID selection plus cached-payload hydration; preserve literal pathspec matching, secondary-parent merge visibility, ordered scan membership, full first-parent paths, `scanCap` truncation reporting and `since` behavior. Do not infer selection solely from cached first-parent changed paths. Apply (5529) before selection for globally truncated cache history; clear its window marker when falling back.
- Update timeout error guidance in `classifyScanError` (`agents-plugin-tool/internal/wsrationale/rationale.go`) so queries where `since` is ignored (such as default `paths` queries including `ticket` kind) report accurate recovery advice (narrow `paths`, or use `kinds: ["commit"]` with `since`) without misleading callers.
- Update and expand unit and parity tests in `agents-plugin-tool/internal/wsrationale/` and `agents-plugin-tool/internal/wsrationalecache/` (including `parity_test.go`) covering cache-hit literal-prefix paths, git parity, fallback when cache is nil or returns `ErrRepoTooLarge`, and timeout error advice across default vs commit-only queries.

- Retire the unconditional `len(pathspecs) == 0` cache eligibility guard and the parity-test assertion locking literal-prefix bypass; retain bounded git fallback and existing nonliteral/pathless behavior. Apply (5528)-(5530) together with the updated guidance and tests.

### Result (955f90ce22) - 2026-12-17

Literal prefixes now reuse complete cached payloads in Git-selected order. The shared Git arguments keep the date cushion, full history, literal paths and scan bound aligned. A missing or duplicate selected OID, missing date or incomplete history window falls back to the bounded payload scan. Timeout advice explains how text ranking and ticket path inheritance affect `since`.

- T0 in both directions. The MCP request reader (`internal/mcp/server_dispatch_git_worktree.go:169-188`), SQLite tables and payload reader (`internal/wsrationalecache/store.go:65-71,655-705`) and writes are unchanged. Both versions reopen the same data. Selection and hydration run per query (`internal/wsrationale/source.go:183-255`).
- Passed `go vet` and `go test -count=1 -v` for `./internal/wsrationale ./internal/wsrationalecache`, including `TestCachedScanHasNoScanCap`. Targeted `GOMAXPROCS=2 go test -race -count=1` on both package trees passed for literal paths, path/query scans, parity, cancellation and deadline tests. `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, gofmt and diff checks passed. Zero warnings.
- A temporary timing overlay measured `agents-plugin-tool` on macOS at `cb4103571c`. Raw Git, cold cache and warm cache returned identical results across 15,899 selected commits. Raw took 6.016 s (1 Git invocation, 2,187 file operations), cold 6.237 s (3, 2,189), warm 3.345 s (3, 2,188). The separate backfill took 5.914 s. Warm had one source hit, rev-parse, rev-list and a 1.235 s OID-only log, with no payload fallback. Raw payload logging took 4.016 s.
- Narrow `agents-plugin-tool/internal/wsrationale/source.go` at `955f90ce22` returned the same 25 commits in 1.288 s raw, 1.363 s cold and 1.361 s warm (same respective invocation and file counts). Forcing a 25,000-commit window took 1.561 s (3, 2,188) including payload fallback without OID selection. Loading the bounded source adds overhead on narrow and incomplete histories. Counts include wsstate wrappers plus instrumented ticket and shallow reads, excluding Git and SQLite internal syscalls. Single-run macOS observations do not establish Windows performance.
- Full review of `cb4103571c..955f90ce22` completed with no Critical or Important findings. Fit noted a historical citation in `internal/wsrationalecache/manager.go:5-14`. Decisions (5472) and (5528) supersede the literal-path part of (3931). Windows antivirus and resident-memory measurements were outside this local run.

## Verification

- Run `go test -count=1 ./internal/wsrationale ./internal/wsrationalecache` from `agents-plugin-tool`, following the repository execution policy and unified test wait criteria.
- Compare cold/raw git and warm-source results on deterministic fixtures: exact files, directories and sibling prefixes, multiple literal prefixes, wildcard post-filtering, merge history including side branches, full retained path lists for ticket attribution, ordering, `since`, and zero matches.
- Extend `buildParityRepo` with `src/b.go` and `src/c.go` queries exercising secondary-parent differences, plus a small-cap fixture modeled on `wsrationale/pathspec_test.go`. Compare ordered results, `ScannedCommits`, `Truncated` and `Omitted` with raw Git. Instrument the Git runner to distinguish bounded OID-selection work from full payload fallback; a successful source return alone does not prove cached serving.
- Verify matching-commit cap boundaries (below/at/above `scanCap`), truncation and omitted reporting; a globally truncated cache must fall back for literal-prefix queries even when its recent window has zero matches. Preserve existing pathless truncation semantics and `TestCachedScanHasNoScanCap`.
- Cover nil/disabled source, `ok=false`, read errors and `ErrRepoTooLarge`; canceled or deadline-expired source calls must not launch fallback git on a done context.
- Verify timeout advice for default paths, commit-only paths, tokenized text queries and caller cancellation/deadline classification.
- Record a cold/warm broad literal-prefix comparison after implementation, including cache-hit evidence and git subprocess/file-operation counts; do not make timing assertions in untagged tests. Report omitted expensive checks explicitly.
