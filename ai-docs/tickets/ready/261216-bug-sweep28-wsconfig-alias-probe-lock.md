---
title: "스윕 28 수선: wsconfig 앨리어스 StatPath 전역 락 경합 제거 및 테스트 보강"
related:
  261216-bug-wsconfig-ram-snapshot-alias-invalidation: follow-up repair for Sweep 28 findings SW28-1, SW28-2, and SW28-4..SW28-7
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 8e9fe31aab1b5d6f
---

# Sweep 28 Repair: Move wsconfig Alias StatPath Probes Outside Global Snapshot Mutex

## Background

Immediate Review Sweep 28 reported that the range (`3f45e7a7319dc4c80e6f99d11c73d90f75a25a28..c55dcee3a6fb86889582dfc8b91b7d0f616373d0`) passed the full test suite on `c55dcee3a6fb` with zero Critical findings and one Important finding (`SW28-1`), and seven Minor findings. Five of the Minor findings (`SW28-2`, `SW28-4..SW28-7`) share the affected package `agents-plugin-tool/internal/wsconfig/`.

- **`SW28-1` (Important — cross-project warm-read lock contention):** Introduced by `f69ddf0069ab4f8d4aed727530c564a057c46793` (`261216-bug-wsconfig-ram-snapshot-alias-invalidation`). The `wsconfig` RAM snapshot cache shares a single global mutex (`snapshots.Mutex`, `ram_snapshot.go:25-31`). A previously read optional `.ws-workflow/config.json` under a symlinked or unresolved alias root can hold an empty or untrusted `canonicalDir`. During capture (`ram_snapshot.go:413-417`), publication (`ram_snapshot.go:419-424`), and `InvalidatePath` (`ram_snapshot.go:236-241`), `configMatchesLocked` (`ram_snapshot.go:362-408`) iterates `snapshots.files` and calls `StatPath(dir)` (`ram_snapshot.go:391`) on alias candidates while holding the global `snapshots.Mutex`. Sweep 28 reported that on macOS, 32 missing alias configs raised aggregate `file_io_stat` counts from 3 to 67 per write and 1 to 33 per invalidation (`wsstate/file_io_counts.go:54-71`, `wsstate/shared_file.go:54-58`). On Windows, `StatPath` opens the directory handle for attributes (`wsstate/shared_file_windows.go:77-86`). Any slow alias filesystem probe stalls unrelated warm config lookups across all projects in the daemon, violating `ai-docs/manuals/performance.md` rules 4–5.
- **`SW28-2` (Minor — Windows dotted-İ normalization mismatch):** Windows canonical notification keys lowercase via `strings.ToLower` (`notify.go:267-270`), while watcher-name matching in `ram_snapshot.go:462-468` uses `strings.EqualFold`. For parent-watched Windows readers with zero directory `FileID` under a capital dotted `İ` path, the two normalization rules disagree and can skip the first alias mutation until the parent callback arrives.
- **`SW28-4..SW28-7` (Minor — co-located alias test hygiene and coverage gaps):** Duplicated mutation/IO counter harness helpers in `ram_snapshot_alias_test.go` (`:324-369` vs `:532-580`), missing relative-writer vs absolute parent-watched reader coverage prior to creation event delivery (`SW28-5`), missing isolated snapshot-pointer guard regression after invalidate + external write with unchanged directory/revision (`SW28-6`), and missing absent-directory-becoming-symlink parent-callback recovery coverage (`SW28-7`).

## Decisions

- **(4598) [technical]** Use Sweep 28 results as historical context. The suite passed at `c55dcee3a6fb` according to `7581e97c-01-findings.md` (Suite). **Rejected:** treating that pass as Phase 1 verification because it did not cover a stalled alias probe.
- **(4599) [technical]** Record aggregate `file_io_stat` deltas as measured in `eeab1d8b8b`. **Rejected:** interpreting these totals as exact `StatPath` call counts because `wsstate.Stat` also increments this counter.

- **Autonomous low-risk sweep-repair authorization (`pref.low-risk-autonomy-ci-soak-and-sweeps`):** Authorized under the Owner's 2026-12-16 11:57 KST standing directive permitting autonomous settlement of low-risk technical and announced decisions for routine internal review-sweep repairs without an Owner ODQ round (verified in `ws.note.query` key `pref.low-risk-autonomy-ci-soak-and-sweeps` and commit `d1e9a925d3` AI Context). No user-visible product behavior, API surface, or compatibility tier changes.
- **Compatibility tier — T0 transparent:** All changes are strictly internal to `internal/wsconfig` in-memory cache locking, Windows path-key normalization consistency, and package tests. Old and new binaries read and write identical `config.json` bytes and notification path payloads (`config.go:916-967`, `notify.go:147-159`, `wsdashboard/config_changed.go:72-112`, `ram_snapshot.go:193-207`); reopening with either version reads existing files unchanged.
- **Unlock-probe-revalidate protocol (`SW28-1`):**
  - Preserve all current-identity and pre-rename safety guarantees established by decisions `(4587)` and `(4596)` in `261216-bug-wsconfig-ram-snapshot-alias-invalidation`.
  - Refactor capture, publication, and invalidation candidate discovery so `snapshots.Mutex` is NEVER held across `StatPath` (or other filesystem) probes on alias candidates or the writer directory:
    1. Briefly acquire `snapshots.Mutex` to snapshot the writer target context and candidate match records (`key`, `*configDirectory` pointer, `*fileSnapshot` pointer, captured directory `revision`, expected `FileID`, and canonical/parent hints).
    2. Release `snapshots.Mutex` and execute all required `StatPath` / filesystem identity probes outside the lock so concurrent warm config reads for unrelated projects proceed without blocking.
    3. Reacquire `snapshots.Mutex` and revalidate map membership (`snapshots.files[key] == capturedSnapshot`, `snapshots.dirs[dir] == capturedDirectory`), pointer identity, directory `FileID`, and `revision` before applying the writer payload or invalidating/reloading.
    4. On any membership, pointer, identity, or revision mismatch observed on reacquire, retry boundedly or conservatively invalidate/reload from each candidate's own path via `configSnapshotLocked(key)` — never apply the writer payload to an uncertain alias.
  - **Rejected:** Keeping `StatPath` under `snapshots.Mutex` (stalls unrelated warm reads); relying on the per-writer `.lock` file in `config.go:879-967` to coordinate cache invalidation (does not cover `InvalidatePath` or external edits, and does not prevent global cache-lock blocking of unrelated readers).
- **Consistent Windows dotted-İ normalization (`SW28-2`):** Use one shared case-normalization helper/contract across Windows notification key canonicalization (`notify.go:267-270`) and watcher-name comparison (`ram_snapshot.go:462-468`) so parent-watched readers with zero directory `FileID` match dotted-İ (`İ`/`i`) paths consistently while keeping `FileID` validation intact.
- **Co-located alias test consolidation and regressions (`SW28-4..SW28-7`):** Extract shared mutation/counter fixture helpers in `ram_snapshot_alias_test.go` while keeping every distinct assertion intact, and add explicit unit regressions for `SW28-1` (controlled delayed `StatPath` probe proving an unrelated warm read finishes concurrently without stalling), `SW28-2` (dotted-İ publish + invalidate with parent callback withheld), `SW28-5`, `SW28-6`, and `SW28-7`.
- **Out of scope / Deferred as Sweep 28 follow-ups:** `SW28-3` (`cmd/ws-mcp/hosted_cli.go:66` Codex Stop hook root resolution) and `SW28-8` (`internal/wsagent/agent_collection_test.go:158` intermittent retry) are unrelated to `wsconfig` and stay outside this ticket as recorded Sweep 28 minor follow-ups.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Follow `ai-docs/manuals/performance.md` (rules 4–5: hot interactive reads free of unrelated filesystem I/O and cross-project lock stalls; maintain file-operation measurement discipline).
- Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`: use causal channel/barrier synchronization and `wstestutil` wait helpers; no raw `time.Sleep`, `time.After`, or `time.NewTimer` sleeps in tests; pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
- Follow `ai-docs/manuals/release-compatibility.md` (preserve T0 transparent compatibility; do not alter on-disk config or wire notification shapes).
- Follow `ai-docs/manuals/shipped-surface-boundary.md` (applicable to `agents-plugin-tool/`).
- Scope is strictly bounded to `agents-plugin-tool/internal/wsconfig/` (production files `ram_snapshot.go`, `notify.go` if sharing the normalization helper, and `wsconfig` test files). Preserve Go 1.23.0 module compatibility.

## Prior Decisions

- 261216-bug-wsconfig-ram-snapshot-alias-invalidation (2026-12-16, commit): "Defer minor follow-ups WSCA-3 through WSCA-9." — bearing: supports
- 658c4d1b26 (2026-12-16, commit): "The lead confirmed that a newly created symlink at a previously missing canonical path follows the existing parent-watch or recovery path." — bearing: constrains
- a90669a308 (2026-12-16, commit): "Parent integration correction: retain leased hint for candidate selection because relative writer keys have absolute canonicalDir values and must still find absolute parent-watched spellings." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names agents-plugin-tool/internal/wsconfig/ram_snapshot.go, notify.go, and ram_snapshot_alias_test.go. |
| scope.surface | internal | Existing InvalidatePath retains its signature; implementation remains within wsconfig. |
| scope.new_public_symbol | no | Phase 1 requests internal matching and normalization helpers only. |
| scope.new_type_contract | no | No new external type or signature requested; configPublication and configMatch are internal. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsconfig/ram_snapshot_alias_test.go contains alias regressions and mutation fixtures. |
| complexity.reuse_points | confirmed | configPublication/configMatch at agents-plugin-tool/internal/wsconfig/ram_snapshot.go#L324-L331; quietSnapshotWatches and pinSnapshotLeases in ram_snapshot_alias_test.go. |
| complexity.side_effect_risk | high | Unlocking shared cache mutation admits concurrent eviction, replacement, retargeting, and watcher revisions. |
| risk.correctness | high | Must preserve pre-rename identity and snapshot pointer checks at ram_snapshot.go#L411-L459. |
| risk.fit | moderate | Reuse bounded snapshots and canonical-key hints while moving identity probes outside the mutex. |
| risk.test | high | Requires deterministic blocked-probe concurrency and Windows zero-FileID dotted-İ coverage. |
| risk.security_or_contract | moderate | Alias identity mistakes can publish one directory's config into another; retain authenticated notifications and own-path reloads. |

## Phases

### Phase 1: Move Alias StatPath Probes Outside Global Snapshot Mutex and Close Co-Located Alias Test Gaps

#### Goals

1. **Non-blocking alias candidate probing (`SW28-1`):**
   - Refactor `ram_snapshot.go` capture (`ram_snapshot.go:413-417`), publication (`ram_snapshot.go:419-459`), `InvalidatePath` (`ram_snapshot.go:236-241`), and `configMatchesLocked` (`ram_snapshot.go:362-408`) into a lock-collect → unlock-probe → lock-revalidate-apply flow.
   - Ensure zero filesystem `StatPath` calls execute while holding `snapshots.Mutex` across capture, publication, and invalidation.
   - Revalidate map membership (`snapshots.files[key]`, `snapshots.dirs[dir]`), `*fileSnapshot` pointer, `*configDirectory` pointer, directory `FileID`, and `revision` after reacquiring `snapshots.Mutex`. On mismatch or concurrent mutation (e.g., concurrent eviction, re-read, external write, or retarget), retry boundedly or conservatively invalidate/reload from each candidate's own path; never publish a writer payload onto an uncertain alias.
   - Preserve steady-state warm-read I/O counts and all pre-rename/retarget/eviction/external-edit invariants from `261216-bug-wsconfig-ram-snapshot-alias-invalidation`.
2. **Windows dotted-İ normalization consistency (`SW28-2`):**
   - Align Windows canonical notification-key normalization (`notify.go:267-270`) and watcher-name comparison (`ram_snapshot.go:462-468`) on a single consistent normalization contract while retaining `FileID` validation.
3. **Regression tests and fixture hygiene (`SW28-1`, `SW28-2`, `SW28-4..SW28-7`):**
   - Add a controlled delayed-probe test (using deterministic channel barriers, no `time.Sleep`) proving that while an alias `StatPath` probe is blocked outside the mutex during publish and invalidate, an unrelated warm config read completes concurrently without waiting on the blocked probe, and that concurrent cache mutations during the unlocked probe window trigger safe revalidation/conservative reload rather than stale publication.
   - Add `SW28-2` dotted-İ (`İ`/`i`) normalization tests covering both publish and invalidate with parent callback withheld (exercising the shared normalization helper on all platforms, not gated out on macOS/Linux).
   - Consolidate duplicated mutation/counter fixtures in `ram_snapshot_alias_test.go` (`SW28-4`) while preserving every existing assertion and consistent `Overrides` initialization.
   - Add `SW28-5` (relative writer + absolute parent-watched reader before creation event delivery for both publish and invalidate), `SW28-6` (invalidate after capture + external write with unchanged directory and revision, then publish older capture and assert replacement snapshot survives), and `SW28-7` (absent directory becoming a symlink + parent callback delivery + next read seeing target).

#### Verification

- From `agents-plugin-tool/`:
  - `go test -race -count=1 ./internal/wsconfig`
  - `go test -race -count=1 ./internal/wsagent ./cmd/ws-mcp`
  - Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` to confirm zero new static-guard or wait-criteria violations.
  - Cross-OS compile check: `GOOS=windows GOARCH=amd64 go test -c ./internal/wsconfig` (remove compiled `.test.exe` binary after check).
