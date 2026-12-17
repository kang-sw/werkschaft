---
title: ws/rationale.query 리터럴 경로 검색 SQLite 캐시 적용 및 타임아웃 안내 정리
---

# Route ws/rationale.query literal-prefix paths scans through SQLite commit cache and fix timeout advice

## Background

`ws/rationale.query` `paths` queries repeatedly hit the 20s scan timeout (`rationale scan timed out after 20s`) on large repositories during automated ticket fact population (`ticket-fact-populator`), while `text` and `site` modes stay fast.

Empirical root-cause diagnosis on this ~27,294-commit / 5,417-merge repository (`git 2.48.1.windows.1`):
- `queryScan` (`agents-plugin-tool/internal/wsrationale/rationale.go:313`) only consults `opts.CommitSource` (the SQLite commit cache in `internal/wsrationalecache`) when `len(pathspecs) == 0`.
- Any literal-prefix `paths` glob produces a git pathspec `:(top,literal)<prefix>` via `scanPathspecs` (`agents-plugin-tool/internal/wsrationale/glob.go:316-337`), deliberately bypassing the SQLite cache (locked by `agents-plugin-tool/internal/wsrationalecache/parity_test.go:151-156`) and running `git log --date=short --diff-merges=first-parent --name-only --full-history --full-diff -n 20001` (`agents-plugin-tool/internal/wsrationale/commits.go:61-68,85-89`).
- A single broad literal prefix (e.g., `agents-plugin-tool`, 15,812 matching commits) spends ~18.4s in git diffing alone inside the 20s total scan budget (`scanTimeout`, `commits.go:16-18`, `rationale.go:202-208`) that also covers `scanTickets` (~2,207 ticket files), `buildRecords`, and `assemble`.
- Meanwhile, `wsrationalecache` already stores per-commit changed paths (`commits.path_ids` + `paths` table, `agents-plugin-tool/internal/wsrationalecache/store.go:66-70`) with `MaxHistoryCommits = 50_000` (`agents-plugin-tool/internal/wsrationalecache/manager.go:167`), and already serves nil-pathspec wildcard globs (such as `**/*.go`) from the cache via in-memory path filtering without per-commit git re-diffing.
- Separately, the timeout error text (`classifyScanError`, `agents-plugin-tool/internal/wsrationale/rationale.go:238-240`) advises `narrow the query with since or paths`, which is misleading for default `paths` queries because `scanSince` (`rationale.go:294-299,881-893`) silently drops `since` whenever `kinds` includes `ticket` (the default); only `kinds: ["commit"]` makes `since` restrict commit scanning.

## Decisions

- `(5472)=a` (Owner confirmed 2026-12-17, `dogfood-followups`): Route literal-prefix `paths` scans through the existing SQLite `CommitSource` cache whenever the cache is available/warm and within `MaxHistoryCommits` (falling back to git when `CommitSource` is nil, disabled, or returns a fallback error such as `ErrRepoTooLarge`), and fix the misleading timeout guidance so default `paths` timeouts do not falsely suggest adding `since` without noting that `since` applies to commit scanning only when `kinds` excludes `ticket` (e.g., narrow `paths` or restrict `kinds: ["commit"]` with `since`).
  - Rejected `(5472)=b`: Retaining the literal-pathspec SQLite cache bypass and only adding agent-guide workarounds (`kinds: ["commit"]` / narrower paths), because the SQLite cache already persists per-commit path lists and already serves non-literal path globs without full git re-diffing.

## Constraints

- **Required manuals (`AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/shipped-surface-boundary.md`: Timeout diagnostic text emitted to agents must stay downstream-first and project-neutral.
  - `ai-docs/manuals/release-compatibility.md`: T0 transparent compatibility — no breaking MCP tool/argument changes and no incompatible SQLite cache schema changes.
  - `ai-docs/manuals/performance.md`: Avoid redundant hot-path git subprocess tree diffing and file I/O; keep cache lookups fast and bounded within `MaxHistoryCommits` / `MaxDBBytes`.
  - `ai-docs/manuals/testing.md`: All new or modified Go tests must follow unified wait criteria (`wstestutil.Wait*`, no unbaselined raw sleeps/timeouts) and Windows/CI parity guards.
- **Parity & graceful fallback:** Cached literal-prefix `paths` scans must match raw git pathspec scan semantics (exact file and directory prefix matching, glob filtering, merge handling, ordering, `scanCap` truncation semantics, and `since` filtering). When `CommitSource` is nil or declines to serve (e.g., `ErrRepoTooLarge`, cache disabled, or read error), `queryScan` must preserve clean fallback to git.
- **Regression test update:** Update the existing test in `agents-plugin-tool/internal/wsrationalecache/parity_test.go:151-156` (which previously locked in that literal pathspecs never consult `CommitSource`) to verify the new contract: literal pathspecs consult `CommitSource` when available and match git parity, while still falling back to git when `CommitSource` is absent or returns a fallback error.

## Phases

### Phase 1: Route literal-prefix paths scans through SQLite commit cache and fix timeout advice

- Update `wsrationale` (`agents-plugin-tool/internal/wsrationale/rationale.go` and related helpers) so literal-prefix `paths` queries consult `opts.CommitSource` when available instead of unconditionally bypassing the cache whenever `len(pathspecs) > 0`, falling back cleanly to git `scanCommits` when `CommitSource` is nil or returns a fallback error.
- Ensure cached commit path filtering preserves exact parity with git literal pathspec matching, merge visibility, `scanCap` truncation reporting, and `since` behavior.
- Update timeout error guidance in `classifyScanError` (`agents-plugin-tool/internal/wsrationale/rationale.go`) so queries where `since` is ignored (such as default `paths` queries including `ticket` kind) report accurate recovery advice (narrow `paths`, or use `kinds: ["commit"]` with `since`) without misleading callers.
- Update and expand unit and parity tests in `agents-plugin-tool/internal/wsrationale/` and `agents-plugin-tool/internal/wsrationalecache/` (including `parity_test.go`) covering cache-hit literal-prefix paths, git parity, fallback when cache is nil or returns `ErrRepoTooLarge`, and timeout error advice across default vs commit-only queries.
