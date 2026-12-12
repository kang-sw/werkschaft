# Plan: Stop No-Op Board JSON Retries on IME/Focusout and Scope Answer Restoration (Track 1)

## Context & Goal
Local profiling of the main composer typing trace (`Trace-20261212T113913.json.gz`, 129 keypresses: median 247ms, p95 417ms, max 482ms) and scroll trace (`Trace-20261212T115931.json.gz`) proved that 403ms (83.6%) of the worst 482ms keypress overlapped two `compositionend -> boardJsonRetry -> queueRegionApply` callbacks firing even when no board update was deferred or staged. In addition, zero-mutation JSON applies and non-idempotent `writeAnswers()` calls amplify style recalculations during typing.

Per owner decision `(3582)=a` (2-track parallel frontend responsiveness recovery, Track 1), implement the narrow, test-backed fix on `impl/develop/fix-board-json-noop-retry` without breaking legitimate deferred applies or CSR virtualization.

## Required Manuals (Read Before Editing)
- `ai-docs/manuals/live-ui-workflow.md`
- `ai-docs/manuals/dashboard-style.md`
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/frontend-typescript.md` (only if inspecting/building TS under `agents-plugin-tool/frontend/`)

## Scoped Implementation Surface
1. **`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js`**
   - Audit every producer and consumer of deferred/staged JSON board work (`boardPending` populated at `:195` and `:223`, conflict retries, IME-deferred patches, focus-deferred edits, `wb:note-change` listeners, downgrade/session-switch resets) before finalizing the predicate.
   - Gate `boardJsonRetry()` (`:261`) so it returns immediately **before** setting `boardJsonRetryPending` or calling `queueRegionApply()` when no deferred/staged JSON work is outstanding.
   - Keep "retry queued" (`boardJsonRetryPending`) distinct from "outstanding work remains" (`:190`+), clearing/resetting consistently on successful apply, fallback/downgrade, and session switches.
   - On a proven zero-mutation, unchanged-shell JSON apply (`:248`), skip global form/frame/chip/update reconciliation while preserving pending/conflict bookkeeping and CSR virtualization hooks.
2. **`agents-plugin-tool/internal/wsdashboard/assets/dashboard.js`**
   - Make `writeAnswers()` (`:836`) idempotent and scope reconciliation to actually changed/affected nodes so identical attributes/note state are not rewritten and redundant global scans/style invalidations are avoided.
3. **Tests**
   - Extend `agents-plugin-tool/internal/wsdashboard/testdata/board-json-live.browser.cjs` (exercised by `TestBoardJSONLiveBrowser`) with deterministic coverage proving:
     - Firing `compositionend`, `focusout`, and `wb:note-change` when no JSON board update is pending/deferred triggers **zero** `queueRegionApply` / board apply / `writeAnswers` passes.
     - Legitimate deferred JSON updates held back during active IME composition, active field editing, or conflict still apply promptly once editing/composition ends or note-change resolves, and clear pending state cleanly.
   - Add or extend focused JS unit/perf checks (e.g. `agents-plugin-tool/internal/wsdashboard/testdata/wbupdate-virtualstore-perf.test.cjs` or sibling `.test.cjs`) covering zero-mutation JSON apply skipping global post-processing and idempotent `writeAnswers()` avoiding redundant DOM writes/scans.

## Hard Constraints & Out-of-Scope Boundaries
- Do **NOT** remove the JSON equal-hash exception in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:72` wholesale; a deferred topic may still require applying at the same canonical revision.
- Preserve CSR virtualization hooks in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` (`:136`, `:180`, `:325`).
- Do **NOT** edit Track 2 or remote-branch files: `internal/wswhiteboard/assets/stream.js`, `rail.js`, `stream-navigation.js`, `stream-view.js`, `dashboard-shell-bridge.js`, `dashboard-locks-view.js`.
- **No local `go test`** (AhnLab V3 rule). Run all Go and browser verification remotely on `w5090` via `ws/exec.locked(profile: 'w5090', sync_mode: 'incremental', ...)` (never use `set -o pipefail`; `ulimit -n 65536 2>/dev/null || true` before browser/asset suites; build frontend/package assets inside the w5090 job when needed).
- Temp artifacts only under `D:/Temp/<purpose>/` (stop if D: free < 20 GB) and delete before finishing.
- Commit this plan file unchanged alongside the implementation commit(s) on `impl/develop/fix-board-json-noop-retry`. No `Co-Authored-By` trailer.
- Do **NOT** push, merge, edit tickets/ledger, or reload the live daemon.

## Verification Checklist
1. Remote `w5090` browser tests (`-tags browser`):
   - `TestBoardJSONLiveBrowser` (including new no-op retry + deferred-apply regressions, `-count=3` or `-race`)
   - `TestBoardScrollUpdateBoundaryBrowser`, `TestBoardReadingRestoreBrowser`, `TestBoardScrollStabilityBrowser`
2. Remote `w5090` Go unit tests:
   - `TestBoardScrollUpdateBoundary` and related board JSON/virtual/anchor tests in `./internal/wsdashboard` (`-race`)
3. JS unit/perf tests:
   - `wbupdate-virtualstore-perf.test.cjs`, `board-virtualize.test.cjs`, `board-anchor.test.cjs` (and `frontend` `npm test` if TS touched)
4. `git diff --check`, clean working tree, zero warnings/skips; report commit SHA, changed files, exact verification results, and `dogfood_surprises:` (`none` if none).
