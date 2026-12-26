---
title: "Windows 코드 색인: 상위 디렉터리 MODIFIED 이벤트 처리 및 범위 제한 쓰기 재스캔 제거 리서치"
related:
  261226-feat-code-index-scoped-staging-event-suppression: split after (8241)/(7662)=a step-1 stop (staging-name suppression alone cannot avoid parent-dir MODIFIED fallback)
  261225-feat-code-index-warm-refresh-and-win-v3-verify: defines watcher ignore invariant (67) and Windows warm refresh cohorts
  261226-research-windows-fs-call-fixed-overhead: adjacent Windows fs.* latency investigation (distinct per-call overhead surface)
---

# Research: Windows Code-Index Parent-Directory MODIFIED Event Handling

## Background

During Windows V3 warm-refresh verification (`261225-feat-code-index-warm-refresh-and-win-v3-verify`), scoped `workdir-write` replacements showed elevated warm `fs.grep` p95 latency (557.60 ms vs 55.34 ms in-place, generation +8 vs +3). Follow-up ticket `261226-feat-code-index-scoped-staging-event-suppression` originally hypothesized that suppressing watcher events for atomic staging filenames (`.ws-write-<32hex>`) would prevent full `git status` fallback scans.

However, the `(8241)` step-1 native-Windows Office trace disproved that premise: every scoped replacement emitted two `FILE_ACTION_MODIFIED` notifications for the **parent directory** itself (`agents-plugin-tool/internal/wsdirwatch`), which sorted ahead of both the `.ws-write-<32hex>` sibling and destination file, failed targeted classification (`not_indexable` -> `targeted_rejected`), and triggered an admitted `git status` before the staging filename was ever reached. Per Owner decision `(7662)=a` (2026-12-26), `261226-feat-code-index-scoped-staging-event-suppression` was closed as dropped with its Office trace preserved, and the deeper question of safe Windows parent-directory `MODIFIED` event handling was split into this `idea/` research ticket.

## Code Path and Mechanism Analysis

1. **Windows subtree watch mask and action loss (`agents-plugin-tool/internal/wsdirwatch/watch_subtree_windows.go`):**
   - Subtree watches request `FILE_NOTIFY_CHANGE_FILE_NAME | FILE_NOTIFY_CHANGE_DIR_NAME | FILE_NOTIFY_CHANGE_SIZE | FILE_NOTIFY_CHANGE_LAST_WRITE` (`watch_subtree_windows.go:22-25`).
   - Creating, renaming, or deleting a child file updates the parent directory's last-write timestamp on NTFS, causing Windows to report `FILE_ACTION_MODIFIED` on the parent directory path.
   - `parseSubtreeNotifyNames` (`watch_subtree_windows.go:487-507`) drops the `FILE_ACTION` uint32 (`func(_ uint32, name string)`), normalizes `\` to `/`, and deduplicates purely by path string. Downstream `wscodeindex` therefore receives bare relative paths with no distinction between directory vs file or `MODIFIED` vs `ADDED`/`REMOVED`/`RENAMED`.

2. **Watcher ingestion and targeted fallback (`agents-plugin-tool/internal/wscodeindex/`):**
   - `Manager.watchChanged` (`watch.go:170-193`) filters via `watchHint` (`watch.go:220-232`), which only drops `.git/**` (except top-level `.git/info/exclude` and `.git/config`) and marks `.gitignore` as full-refresh. The bare parent-directory path is retained as a dirty hint and starts a background prefetch (`startPrefetchLocked`) when warm.
   - Targeted refresh (`snapshot.go:296-310`) calls `targetedChanges` (`targeted.go:98-137`), which classifies hinted paths in sorted order and aborts on the first rejection (`targeted.go:119-123`).
   - `classifyHint` (`targeted.go:167-190`) rejects paths missing from the tracked file mapping (`!found`) and explicitly rejects directories (`fi.IsDir()` at `targeted.go:186`), matching `TestTargetedFallsBackToGitStatus` `"directory"` case (`targeted_test.go:219-227`). Any rejection falls through to full `git status` (`snapshot.go:309-314`).
   - Because `<dir>` sorts lexicographically before `<dir>/.ws-write-<32hex>` and `<dir>/<dest>`, `targetedChanges` rejects `<dir>` first and never reaches the staging filename.

3. **Invariant `(67)` and freshness boundaries:**
   - Defined in `261225-feat-code-index-warm-refresh-and-win-v3-verify` (`ai-docs/tickets/.done/261225-feat-code-index-warm-refresh-and-win-v3-verify.md:95`): the minimum correct watcher ignore filter drops only `.git/`; an ignore matcher may drop a path only when it matches an ignore pattern AND is absent from the tracked mapping. A miss may cost an extra refresh, but the watcher must never drop an indexable path or unknown/uncovered ignore-source paths.
   - `targeted.go:158-166` documents that external ignore sources are not watched and rely on full `git status` refreshes to self-heal.
   - Any solution that ignores or downgrades parent-directory `MODIFIED` events must prove it cannot mask concurrent unrelated sibling edits, untracked file arrivals, directory swaps/renames, or deleted/created subtrees.

## Existing Test and Benchmark Anchors

- Directory-hint fallback: `internal/wscodeindex/targeted_test.go:219-227` (`TestTargetedFallsBackToGitStatus` `"directory"`).
- Fake watcher, dirty coalescing, prefetch, and ignore-source tests: `internal/wscodeindex/dirty_test.go:230,397,428,534`, `internal/wscodeindex/watch_test.go:194,626,711`.
- Native Windows watcher tests: `internal/wscodeindex/watch_windows_test.go:17` (`TestWatchWindowsNativeExternalEdit`), `internal/wsdirwatch/watch_subtree_windows_test.go:178` (`TestWatchSubtreeNativeDeliversNestedChangesDrainsAndCloses`).
- Timing cohorts: `internal/mcp/fs_symbol_refresh_timing_test.go:25-54` (`AuthorityFull` in-place <100 ms gated, idle <50 ms gated, `AuthorityWorkdirWrite` advisory).

## Outcome Ledger

### Verified Findings

- On Windows, `wsdirwatch` subscribes with `FILE_NOTIFY_CHANGE_FILE_NAME | DIR_NAME | SIZE | LAST_WRITE` (`watch_subtree_windows.go:22-25`) and `parseSubtreeNotifyNames` (`watch_subtree_windows.go:487-507`) discards `FILE_ACTION`, forwarding bare normalized path strings to `wscodeindex`.
- In `wscodeindex`, `watchHint` (`watch.go:220-232`) retains parent directory paths, `targetedChanges` (`targeted.go:98-137`) evaluates hints in sorted order and stops at the first rejection (`:119-123`), and `classifyHint` (`targeted.go:167-190`) rejects directories (`!found` and `fi.IsDir()` at `:186`), causing fallback to full `git status` (`snapshot.go:309-314`).
- Office native-Windows trace recorded in `261226-feat-code-index-scoped-staging-event-suppression` (`ai-docs/tickets/.dropped/261226-feat-code-index-scoped-staging-event-suppression.md:114-127`, source `becdac93e9`): each scoped replacement emitted two `FILE_ACTION_MODIFIED` events for parent directory `agents-plugin-tool/internal/wsdirwatch`; all four `watcher_prefetch` cycles rejected the parent as `not_indexable` -> `targeted_rejected` -> admitted `git status` (trace sequences `374->378`, `482->486`, `573->577`, `681->685`), with foreground searches waiting 67.68-103.78 ms on the clone queue; `AuthorityFull` in-place grep p95 passed at 45.12 ms while scoped `AuthorityWorkdirWrite` p95 measured 151.37 ms (advisory miss).
- Invariant `(67)` (`ai-docs/tickets/.done/261225-feat-code-index-warm-refresh-and-win-v3-verify.md:95`) prohibits dropping indexable or unknown/uncovered ignore-source paths from watcher filtering.
- `261226-research-windows-fs-call-fixed-overhead` investigates separate per-call `fs.*` fixed overhead (`EvalSymlinks`, session DB) and does not overlap with `wsdirwatch`/`wscodeindex` parent-directory `MODIFIED` fallback.

### Confirmed Decisions

- (7662)=a (Owner, 2026-12-26): Close `261226-feat-code-index-scoped-staging-event-suppression` as dropped with its docs-only trace findings and split Windows parent-directory `MODIFIED` event handling into this separate `idea/` research ticket, without weakening watcher ignore invariant `(67)`.

### Proposals

*(Explicitly non-authoritative candidates for investigation — none is selected or approved for implementation.)*

- **Proposal A — Propagate `FILE_ACTION` metadata from `wsdirwatch` to `wscodeindex`:** Preserve action kind through `parseSubtreeNotifyNames` (without collapsing rename/create/delete + modify pairs on the same path) so `wscodeindex` can distinguish directory-only `FILE_ACTION_MODIFIED` from structural directory events. Must evaluate whether directory `MODIFIED` alone can ever be the sole notification for a missed child event.
- **Proposal B — Narrow directory-entry verification in `classifyHint`:** When a hint resolves to an existing directory (not replaced/deleted), inspect its immediate directory entries (`os.ReadDir`/`Lstat`) against tracked mappings instead of running a repo-wide `git status`, falling back to `git status` whenever unknown/untracked entries require gitignore evaluation, a directory was swapped/deleted/created, or entry count exceeds a small bound.
- **Proposal C — Coalesce/defer parent-only `MODIFIED` prefetch:** Avoid eager background `git status` solely for parent-directory `MODIFIED` hints when sibling child hints are already present in the same batch, validating conservatively on demand or via existing background-status budgets (`watch.go:188-190`). Must weigh moving clone-queue wait from background into foreground searches.
- **Proposal D — Post-filter directory `LAST_WRITE` notifications inside `wsdirwatch`:** Because a single `ReadDirectoryChangesW` filter cannot disable `FILE_NOTIFY_CHANGE_LAST_WRITE` exclusively for directories without risking missed same-size in-place file writes, evaluate whether action+kind post-filtering can safely classify pure directory mtime bumps.

### Open Questions

1. **Windows event attribution:** Under NTFS, Windows Defender, and AhnLab V3 filter drivers, what exact kernel/FS operations produce the observed two `FILE_ACTION_MODIFIED` events on the parent directory per atomic replacement (`create temp` + `replace/rename` + `delete`), and is that behavior invariant across Windows versions and filter drivers?
2. **Untraced internal paths:** How do `internal/wscodeindex/dirty.go` (`markLocked`, `HintWrite`, `startPrefetchLocked`) and `internal/wsdirwatch/` (`forEachWindowsNotify`, `watch_file_windows.go`) interact when a single notify batch contains both a parent-directory `MODIFIED` and its sibling `.ws-write-*` / destination file events?
3. **Invariant `(67)` proof obligations:** Under what exact conditions (if any) can a parent-directory `MODIFIED` event be resolved locally or downgraded without risking missed untracked files, external `.gitignore` / ignore-source changes (`targeted.go:158-166`), directory renames/swaps, or concurrent external tool edits?
4. **Native-Windows measurement design:** What deterministic native-Windows benchmark fixture should gate any future actionable ticket (measuring parent `MODIFIED` count per replacement with/without Defender and V3, `git status` invocations per edit cohort, clone-queue wait, and separate p95 for `AuthorityFull` vs `AuthorityWorkdirWrite`)?

### Rejected Alternatives

- **Exact `.ws-write-<32hex>` staging-name suppression alone (`261226-feat-code-index-scoped-staging-event-suppression`, `(8241)` / `(7662)=a`):** Disproven by Office native-Windows trace; the parent-directory `MODIFIED` hint sorts ahead of the staging file and triggers full `git status` fallback before the staging filename is ever classified.
- **Suppressing parent-directory `MODIFIED` events by association with a scoped write (`(8241)`):** Rejected because blind suppression of the parent directory risks hiding unrelated concurrent child/subtree modifications and would violate watcher ignore invariant `(67)`.
