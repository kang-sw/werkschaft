---
title: "스윕 18 R2: 컴포지터 타깃 독립 검증 및 모션 이력 약한 참조 정리"
related:
  261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity: Sweep 18 R1 cumulative repair on impl/develop/spry-exact-ogle whose targeted re-review (8d8d8497-01-findings.md) raised S18-10, S18-12, and S18-13
  261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker: source FE Performance Track 1 ticket carrying settled decisions (3981), (3983), and (3984)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 2efdca3b55c26ad1
sage-review-design-reviewed: 2efdca3b55c26ad1
completed: 2026-12-15
---

# Sweep 18 R2: Compositor Target Isolation and Weak Motion History (S18-10, S18-12)

## Background

The Sweep 18 R1 targeted re-review (`de71f9f8768c..8d36bb0e999c`, findings artifact `8d8d8497-01-findings.md`) closed `S18-01` through `S18-09` and `S18-11` (under `(4458)=a` and `(4509)=a`), leaving three open findings blocking Sweep 18 (`ac86229252ae..1c9bb73a624d`) clearance:

1. **`S18-10` (Important — Compositor probe misses individually disabled same-keyframe targets):**
   - In `agents-plugin-tool/internal/wsdashboard/testdata/indicator-compositing.browser.cjs:46,66,202-211`, `.ws-ring-head` and `.ws-ring-tail` share one case (`id: 'ws-ring-head/tail'`, `names: ['ws-ring-chase']`), and `.rhc-dot` and `.rhc-live i` share one case (`id: 'rail-overlays .rhc-dot'`, `names: ['ws-wave8']`).
   - Because the assertion loop groups `document.getAnimations()` and Blink `Animation` trace rows only by `item.names` (`runningForName.length > 0` and `traceForName.length >= runningForName.length`), suppressing any one sibling individually (`animation: none !important` on `.rhc-dot`, `.rhc-live i`, `.ws-ring-head`, or `.ws-ring-tail`) still passes with one surviving animation and one trace row, violating `(3981)` which requires running and traced compositor evidence for every converted target.
2. **`S18-12` (Important — Motion history `seen` strongly retains detached conversation rows):**
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-motion.js:353-366,412-421`, `seen` is a `Map<string, Element>` storing strong DOM row references, and `pruneSeen()` only advances `seenCursor` at most four steps per fresh key insertion when `seen.size >= 512`.
   - Once `seenCursor` passes a mounted prefix, later bulk removal leaves the entire detached DOM subtree strongly retained in `seen`; existing-key updates return early without pruning, and no pruning runs at idle (reproduced in `8d8d8497-01-findings.md`: 128/128 detached prefix rows retained out of 640, and 2,044/2,048 detached rows retained out of 2,048 after one fresh key + idle).
   - Meanwhile `agents-plugin-tool/internal/wsdashboard/testdata/conv-extra-motion.test.cjs:1398-1465` upper-bounds `isConnected` reads (`<= rows.length * 8`) without asserting retained-row reachability, so it would pass even if pruning released nothing.
3. **`S18-13` (Critical — `TestConvoWidthBrowser` reproducible suite failure — fixed separately on `develop`):**
   - `TestConvoWidthBrowser` failed because `agents-plugin-tool/internal/wsdashboard/testdata/convo-width.browser.cjs` omitted `scheduler-source.cjs` (`wb/layout-phase.js`) before `gallery.js`/`cards.js`. That 1-file fixture fix landed separately on `develop` at `fede84132b` (merged in `88d9c79958`) and will be cherry-picked by the lead onto cumulative `impl/develop/spry-exact-ogle` alongside `2b5068367406` (`execjob_test.go`) before the post-repair full-suite `review-handler` sweep. This ticket does **not** edit `convo-width.browser.cjs` or `execjob_test.go`.

## Context

- **Cumulative repair branch target:** This R2 repair builds directly on cumulative branch `impl/develop/spry-exact-ogle` (R1 head `8d36bb0e999c47eb27e107c375e76325a7c3f94d`). Do not merge unrelated `develop` history onto `impl/develop/spry-exact-ogle` during implementation; the lead will cherry-pick only the R2 ticket commits and the two reviewed test-only suite-unblocker commits (`2b5068367406` and `fede84132b`) as needed.
- **Why `seen` does not need strong DOM ownership (`dashboard-conv-motion.js`):** Outside `pruneSeen()`, `queueEntry()` checks `seen.has(key)` or updates `seen.set(key, ...)` (`:385,398-399,408,413-421`). In-flight replacements update `current.row` via `entriesByKey.get(key)`. `destroy()` clears the map and cursor at `:997-998`. `dashboard-conversation.js:944-952` evicts rows and drops ledger ownership without a custom motion hook. A weak value lets history retain a scalar key without owning the DOM row. Garbage collection and finalizer delivery have no guaranteed schedule.
- **Explicitly out of scope (deferred minors from `8d8d8497-01-findings.md`):**
  - `agents-plugin-tool/internal/wsdashboard/testdata/convo-width.browser.cjs` (`S18-13`, fixed on `develop` via separate surgical branch) and `agents-plugin-tool/internal/execjob/execjob_test.go` (`2b5068367406`).
  - Minor follow-ups logged in `8d8d8497-01-findings.md` (`document-mutation-hub.ts:259` failed-observe pending drain, `dashboard-conv-motion.js:978` lease-only suspension DOM restore, `dashboard-conv-motion.js:110` limit constant sharing, `clock-chip-containment.browser.cjs:9,84`, `dashboard-stream.js:801`, `core.test.ts:147`, and unrelated rerun-only Go flakes).
  - Protected scenery files (`frontend/src/scenery/scenery-worker-proxy.ts`, `frontend/src/scenery/scenery-mount.ts`, `internal/wsdashboard/assets/generated/gallery-scenery.mjs`) and immutable `.done/` tickets.

## Decisions

Carries forward the settled contracts from `261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker` and `261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity`:

- **`(3981)` (Per-target compositor evidence):** Every converted infinite stepped indicator must have an independently verified running compositor animation (`playState === 'running'`) and distinct matching compositor trace row, such that suppressing any single target (`animation: none !important`) fails its check even when sibling elements share the same `@keyframes` name (`ws-ring-chase`, `ws-wave8`, or any other shared keyframe in `CASES`).
- **`(3983)` + `frontend-authoring.md` §§4 & 7 (Bounded motion history without detached DOM retention):** Motion history (`seen` in `dashboard-conv-motion.js`) must not strongly retain detached conversation rows after removal and idle, while preserving O(1)-bounded per-insert pruning work, mounted-key deduplication, in-flight replacement handoffs, quiescence at idle (no background polling timers), and the repaired synchronous active limits (`12` rows, `6` flocks).
- **`(4458)=a` and `(4509)=a` (Preserved untouched):** Do not alter clock-chip or inline `.activity .act-t` CSS or `S18-11` browser assertions.
- **(4555) announced — Stream settlement.** Keep bounded scalar identities for pending and settled segments independent of DOM reachability. Under `02988af148` and `conv-sumi-behavior.test.cjs:122-133`, a stale live revision must neither replay nor suppress the next standalone reply. Deleting the only record on collection can swap which reply animates.
- **(4556) technical — Weak registration lifetime.** Reuse unchanged row references and retire superseded registrations, or use equivalent bounded bookkeeping. Rejected: registering on every sync, since repeated history seeding can accumulate metadata for a single mounted row indefinitely.
- **Compatibility tier: `T0 transparent`.** Changes are confined to embedded frontend runtime `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-motion.js` and testdata under `agents-plugin-tool/internal/wsdashboard/testdata/` (plus optional sibling test registration in `conv_extra_motion_browser_test.go`). Zero MCP tool/argument, `/mcp` hello, shared store, tracker event, or config/resource manifest changes.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **File-size caps (`git_merge_size.go` & `.gitattributes`):**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-motion.js` (`69,149 B` at `8d36bb0e999c`, `ruleDefault`): must stay strictly `< 81,920 B`.
  - `agents-plugin-tool/internal/wsdashboard/testdata/indicator-compositing.browser.cjs` (`23,353 B` / `224` lines at `8d36bb0e999c`): must stay well under both `40,960 B` and the `3,000`-line `**/testdata/**` guard.
  - `agents-plugin-tool/internal/wsdashboard/testdata/conv-extra-motion.test.cjs` (`74,833 B` / `1,604` lines at `8d36bb0e999c`): under `.gitattributes` `*.test.cjs` / `**/testdata/**` `3,000`-line guard (if a new sibling `.test.cjs` file is added instead, keep it `< 40,960 B` and register it in `agents-plugin-tool/internal/wsdashboard/conv_extra_motion_browser_test.go:33`).
- **Unified test wait criteria (`testing.md`, `frontend-authoring.md` §7):** Zero new `setTimeout`, `page.waitForTimeout`, or per-test timeout literals; zero new `jstestwait-baseline.tsv` or `testwait` baseline rows.
- **No Go 1.24+ APIs:** Preserve Go `1.23.0` module compatibility.
- **Host-neutral execution (`(3909)=a`):** No machine-specific hostnames or hardcoded local user paths in tracked files.
- **`.done/` immutability & scenery isolation:** Do not edit `.done/` tickets or any protected scenery files (`frontend/src/scenery/*`, `generated/gallery-scenery.mjs`).

## Prior Decisions

- 261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker (2026-12-15, Decisions) — (3981) and (3997) preserve stepped timing and compositor coverage per target. (3983) keeps simulation in a DOM-free core with event-driven adapter reads and activity lease accounting. — bearing: constrains
- 261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity (2026-12-15, Decisions and Phase 2–3 Results) — Keep the 12-row and six-flock synchronous caps, keyed handoffs, running and traced indicator checks, idle and main-thread controls, and the (4458)=a and (4509)=a clock contracts. — bearing: constrains
- 02988af148 (2026-12-13, commit) — Streamed reply settlement uses segment identity because the final text may differ from every streamed snapshot. — bearing: constrains
- 261205-feat-8fps-digital-spinner-and-motion-system (2026-12-05, Decisions) — Keep CSS steps() or step-end timing without JS timers or animation frame loops for indicator motion. — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-motion.js, agents-plugin-tool/internal/wsdashboard/testdata/indicator-compositing.browser.cjs, agents-plugin-tool/internal/wsdashboard/testdata/conv-extra-motion.test.cjs |
| scope.surface | internal | none (internal seen/pruneSeen/destroy in dashboard-conv-motion.js and wsdashboard testdata only) |
| scope.new_public_symbol | no | none (reuses WsConvMotion and existing browser/unit test entrypoints) |
| scope.new_type_contract | no | none (T0; no MCP, wire, store, or worker protocol changes) |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/indicator-compositing.browser.cjs, conv-extra-motion.test.cjs (optional sibling .test.cjs via conv_extra_motion_browser_test.go:33) |
| complexity.reuse_points | confirmed | existing seen/entriesByKey/pruneSeen/destroy lifecycle in dashboard-conv-motion.js:353-421,994-998 and CASES/probe harness in indicator-compositing.browser.cjs |
| complexity.side_effect_risk | moderate | WeakRef/FinalizationRegistry cleanup must preserve mounted-key dedup and in-flight entriesByKey handoffs while dropping strong detached-row references |
| risk.correctness | moderate | per-target compositor matching, bounded registrations, and preserving stream settlement and replacement handoffs during weak cleanup |
| risk.fit | moderate | must preserve (3981), (3983), (4458)=a, (4509)=a, MAX_ENTRIES=12/MAX_SPAWNS=6, and cumulative impl/develop/spry-exact-ogle file-size caps |
| risk.test | high | must prove individual animation:none failure for 4 sibling targets in Chromium and zero detached-row strong retention after bulk-detach plus idle without testwait regressions |
| risk.security_or_contract | low | T0 internal Map storage and testdata only; zero MCP, store, CSP, or wire protocol changes |

## Phases

### Phase 1: Isolate Compositor Targets and Drop Strong Detached-Row Retention (S18-10, S18-12)

1. **`S18-10` — Per-target compositor verification and single-target suppression checks (`indicator-compositing.browser.cjs`):**
   - Audit all active `CASES` entries in `agents-plugin-tool/internal/wsdashboard/testdata/indicator-compositing.browser.cjs` for any grouped cases where multiple targets share a single keyframe name (including `id: 'ws-ring-head/tail'` at line 46 sharing `ws-ring-chase` and `id: 'rail-overlays .rhc-dot'` at line 66 sharing `ws-wave8`, plus any other multi-target case found during the audit).
   - Isolate each converted target into its own case or declare explicit expected element / pseudo-element identities per case, and assert both a running `document.getAnimations()` entry (`playState === 'running'`) and a distinct matching Blink compositor `Animation` trace row for **each** expected target identity (never letting a surviving sibling cover a missing target).
   - Add automated negative suppression checks inside the Chromium test verifying that injecting `animation: none !important` individually on `.rhc-dot`, `.rhc-live i`, `.ws-ring-head`, and `.ws-ring-tail` causes each corresponding target check to fail cleanly (while the unmodified targets, idle control, and main-thread width restyle control continue to pass).
2. **`S18-12` — Eliminate strong detached-row retention in `dashboard-conv-motion.js` and add independent retention regressions:**
   - Update `seen` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-motion.js:353-366,412-421` (and `destroy()` at `:997-998`) so detached conversation rows are never strongly retained after DOM removal, while keeping bounded O(1) work per insert, mounted-key deduplication, in-flight replacement handoffs (`entriesByKey.get(key)`), zero idle timers, and the repaired active effect caps (`MAX_ENTRIES = 12`, `MAX_SPAWNS = 6`).
   - Keep bounded scalar handoff state under (4555) across weak cleanup and pruning. In `queueEntry()` (`:393-421`), use stream start and segment identity to recognize revisions even after the old node disappears. Preserve pending segments across empty ticks and history seeds, bind them to one finalized entry, and preserve new-turn reset and split-segment behavior. Clear history on engine destruction.
   - A suitable implementation stores weak row values by scalar key. Keep the four-step `pruneSeen()` budget and skip active `entriesByKey` keys when pruning dead or disconnected rows. If using `FinalizationRegistry`, remove weak bookkeeping only when `seen.get(key) === ref && !entriesByKey.has(key)`. Neither cleanup path may erase required scalar handoff state. Reuse unchanged references, unregister superseded or pruned registrations and release bookkeeping at teardown under (4556). Preserve the same guarantees with equivalent mechanisms and in minimal stubs lacking weak APIs.
   - Add regression tests in `agents-plugin-tool/internal/wsdashboard/testdata/conv-extra-motion.test.cjs` (or a sibling `.test.cjs` registered in `conv_extra_motion_browser_test.go:33`) covering:
     1. **Bulk-detach + single-new-key + idle with independent retained-row assertion:** seed `640` mounted rows (and a `2,048`-row bulk-detach case matching `8d8d8497-01-findings.md`), detach the first `128` rows (and all `2,048` rows in the full-detach case), insert one fresh key, drain scheduled phases to idle, and independently prove zero strong retention of detached rows (not merely upper-bounding `isConnected` reads) while preserving the `<= rows.length * 8` bounded-read check.
     2. **Churn with mounted identities & in-flight handoffs:** exercise sustained churn across detached and mounted rows, verifying still-mounted keys stay deduplicated (zero duplicate launch effects), in-flight replacement handoffs complete cleanly without premature eviction, and active limits (`12` entries, `6` flocks) remain strictly enforced.
     3. **Settlement after cleanup (4555):** replay `conv-sumi-behavior.test.cjs:122-133` with a replacement node. After settlement, detach the live row and retire its effect. Simulate finalizer delivery or equivalent cleanup before the stale revision without waiting for real GC. Assert the identities of animated rows at each step. The original live segment and next standalone reply animate once each. The settlement and stale revision stay quiet. An aggregate count of two also passes when the stale revision steals the next reply's animation.
     4. **Repeated sync (4556):** reseed one mounted key repeatedly and replace its row. Verify registration counts stay bounded per key, superseded cleanup cannot drop the replacement, and teardown releases the bookkeeping.
3. **Asset parity, verification, and independent reviews:**
   - Follow the build and package steps in Verification item 1 (`frontend-authoring.md` §8). The Node fixture reads `generated/conv-motion-classic.mjs` before the separate adapter (`conv-extra-motion.test.cjs:12`). Verify zero changes to protected scenery files (`git diff --exit-code develop...HEAD` / `8d36bb0e999c..HEAD` on scenery paths).
   - Run all verification commands below and independent `code-review-lite` and `code-review-performance` reviews before recording `### Result` and closing the ticket on `impl/develop/spry-exact-ogle` (lead runs the post-repair targeted `review-handler` + full declared suite after cherry-picking the separate suite unblockers).

### Result (979432463d) - 2026-12-15

- **S18-10** (`979432463d`) isolated each ring and rail sibling. Each fixture links a unique keyframe name to its expected element and pseudo-element, one running animation and a distinct Blink trace row. All four individual CSS suppressions triggered the expected missing-animation assertion.
- **S18-12** (`89af9461c2`, `2fd889ac79`) uses one reusable weak reference per key. Replacement retires the old reference without finalizer registrations or idle work. The four-step cursor skips active keys. Pending and settled stream identities survive pruning independently. Stubs without `WeakRef` keep scalar keys until teardown to preserve replacement deduplication across long tool gaps.
- **Regression evidence.** Both motion suites passed 66/66. The 128/640 and 2,048/2,048 detach cases verified only weak edges at idle and failed against the old adapter. Removing the settled-stream guard in memory broke both stale-revision tests. Repeated seeding allocated one reference per row, and three 640-key churn rounds preserved mounted keys, replacement handoff and the 12-entry and six-flock caps. Four focused reentry and spawn checks passed.
- **Build and contracts.** The frontend build produced 80 bundles with one existing size warning for `remote-chat.mjs`. Frontend verification passed typechecking, 4,152 tests and source contracts. Asset generation and parity, all three wait, OS and Playwright guards, the full frontend contract package and local, Windows and Linux `go vet ./...` passed. No other warnings or test skips.
- **Chromium.** All three requested browser tests passed with Playwright required. The 64 indicator cases included 55 running compositor targets across 52 converted fixtures, 10 documented exceptions and both controls. Dark and light worker impacts returned to zero. An isolated test daemon served the worktree via a temporary Go overlay and passed paint, hover, hold-to-mute, settings sync, re-enable and reduced motion.
- **Visual comparison.** Compared `dark-settings-and-sway.png` vs `mockup-reference.png` from `261125/whiteboard-chat-view/mockup.html` side by side. The dark Extra Motion controls and selected On state match. As in R1, the English settings panel covers the live row while the Korean mockup places them side by side. The separate hover capture shows the ring and mute control unobstructed.
- **Scope.** `git diff --check` from `8d36bb0e999c` passed. The adapter was 70,482 bytes, the compositor fixture 26,805 bytes and 262 lines, and the motion fixture 1,822 lines. Scenery, timer rules, S18-11, prior closed tickets and both separate suite fixes stayed untouched. The lead owns the two cherry-picks and full review sweep.
- **Review.** Independent `code-review-lite` (`aed9d5da-01-findings.md`) and `code-review-performance:medium` (`61f2d331-01-findings.md`) found no issues in `6f66504112..979432463d`.

## Verification

Run from `agents-plugin-tool/` (use `ws/exec.locked` for heavy Go/browser/verify runs; keep Playwright env configured per host setup without `WS_ALLOW_PLAYWRIGHT_SKIP`):

1. **Build, targeted Node motion & contracts:**
   - `node frontend/build.mjs --install`
   - `node --test internal/wsdashboard/testdata/conv-extra-motion.test.cjs internal/wsdashboard/testdata/conv-sumi-behavior.test.cjs` (plus any added sibling `.test.cjs`)
   - Confirm the Node regressions identify which replies animate across cleanup (4555) and bound registration metadata across repeated syncs (4556).
   - `npm run --prefix frontend verify`
   - `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`
2. **Targeted real-Chromium browser acceptance (`-tags browser`, zero skips):**
   - Set `WS_MOTION_SHOT_DIR` to a scratch directory for `TestConvExtraMotionBrowser`. As in R1 Verification item 5, compare `dark-settings-and-sway.png` side by side with `mockup-reference.png` from `ai-docs/assets/mockups/261125/whiteboard-chat-view/mockup.html` (repository root). Record the comparison and live-source visual check of the affected motion interactions in the phase Result.
   - `go test -tags browser -v -count=1 -run '^(TestIndicatorCompositingBrowser|TestConvExtraMotionEmbeddedAndUnitHarness|TestConvExtraMotionBrowser)$' ./internal/wsdashboard`
   - Confirm `TestIndicatorCompositingBrowser` verifies every isolated/explicit target individually AND passes its four negative single-target suppression checks (`.rhc-dot`, `.rhc-live i`, `.ws-ring-head`, `.ws-ring-tail`).
3. **Static wait, OS, Playwright, and frontend contract guards (`testing.md`, `frontend-authoring.md`):**
   - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards|TestPlaywrightResolutionGuard)$' ./internal/wstestutil`
   - `go test -count=1 ./internal/frontendcontract`
4. **Go vet & diff hygiene:**
   - `go vet ./...` on local platform, `GOOS=windows`, and `GOOS=linux`
   - `git diff --check 8d36bb0e999c47eb27e107c375e76325a7c3f94d..HEAD`, `wc -c` / `wc -l` confirming size caps (`dashboard-conv-motion.js < 81,920 B`, `indicator-compositing.browser.cjs < 40,960 B`, testdata `< 3,000` lines), and zero edits to protected scenery files or `.done/` tickets.
5. **Post-repair lead gate:** Lead cherry-picks the two landed test-only suite unblockers (`2b5068367406` + `fede84132b`) and dispatches targeted `review-handler` (`Stamp: return`, `Retry` set to the lead's resolved path for `8d8d8497-01-findings.md`) with the full declared suite before Sweep 18 clearance.
