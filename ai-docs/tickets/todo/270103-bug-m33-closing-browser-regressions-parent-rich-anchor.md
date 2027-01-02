---
title: "M33 마감 브라우저 회귀 3건 수선 (ParentSession swapBoot 플러시·Rich 이력 패널 기대값·Anchor GESTURING echo dest 소실)"
related:
  270102-bug-m33-sweep-wb-hydrator-dest-restore-and-test-drift: prior M33 sweep repair whose C6 line-29 dropDest exposed the Anchor regression
  270102-bug-wb-panel-auto-collapse-and-session-disclosure-persistence: Wave #4 change that introduced ParentSession swapBoot flush and Rich historical-open retention
---

# Fix M33 Closing Browser Regressions (ParentSession, Rich, Anchor)

## Background

During the M33 closing full-suite verification at `develop` HEAD `3cb6cb4b871640c33c67396517fd052ad61b9ab5` (after landing `270102-bug-m33-sweep-wb-hydrator-dest-restore-and-test-drift`), all Linux/wsl-build lite and small-browser shards, frontend/package/shard verification steps, `wsdev` checks, `wswhiteboard`, `wsdashboard 2/4`, and `TestFSPDFBrowser` passed, while exactly three reproducible unlisted `internal/wsdashboard` browser tests failed 2/2 attempts:

1. **`TestParentSessionBrowser` (`wsdashboard 3/4`)**: Fails `light 1280px: JSON apply callback performs no geometry reads` (`parent-session.browser.cjs`). Introduced in Wave #4 (`66ab3ae1a73b`, first commit `435d67cbb96`): during synchronous session-swap boot (`swapBoot` active in `dashboard-session-swap.js`, frames held via `holdFrames`, `scheduler.phase()` empty), non-free virtual reconciliation (`virtualMeasureNonFreeVisible` / `virtualMergeNonFreeVisible` in `dashboard-board-virtual-reconcile.js`) calls `boardFlushCapture` -> `wsLayoutScheduler.flush()`. Because `holdFrames` pauses only automatic frames and leaves explicit flushes enabled, flushing drains queued toolbar (`cards-toolbar.js` `readMetrics`), gallery (`dashboard-board-mount.js` `placeGallery`), and visibility geometry reads synchronously inside the zero-geometry `session-swap/applySwapContent` span.
2. **`TestBoardJSONRichBrowser` (`wsdashboard 0/4`)**: Fails `AssertionError: true !== false` at `board-json-rich.browser.cjs` (`#e1 .entry-panel` `hasAttribute('data-open') === false`) immediately after maximized sheet version promotion (`delta('version')`). Introduced in Wave #4 (`66ab3ae1a73b`, commits `6812d7a4599` + `7115fc5dbfa`, ticket `270102-bug-wb-panel-auto-collapse-and-session-disclosure-persistence`, Owner `(11075)=a`), which intentionally keeps viewport-intersecting, maximized, and reader-opened historical panels open via `keepHistoricalOpen` + `boardJsonCaptureVisiblePanels`. The rich browser fixture's unconditional `false` check dates from `0b5aff21d837` (before Wave #4) and was missed when Wave #4 updated unit tests and added `TestBoardDisclosurePersistenceBrowser`.
3. **`TestBoardJSONAnchorBrowser` (`wsdashboard 1/4`)**: Timed out waiting for `waitLanded('#item-1')` immediately after clicking `.wb-oq-bot .oq-seg[data-k="open"]` in the JSON half (the Go `WaitContext` killed Node at 60s before Playwright printed its error). An instrumented event trace and single-line A/B probe at `3cb6cb4b8716` proved the exact culprit is `dashboard-board-gesture-frame.js` line 29 (`10f6f3e814`, retained by `537e032fa361` in `3cb6cb4b8716`):
   - `pointerdown` on the pill segment enters `mode = "GESTURING"`.
   - `click` navigates to `#item-1` inside virtualized `beta`, calling `land('#item-1')`, which creates `dest = { key: "t:beta", id: "item-1", ... }` and calls `writeTop(3217.59375)` -> sets `echo.top = 3217.59375` while Chromium rounds DOM `scrollTop` to `3218` (`0.40625px` delta).
   - `onScroll` (`dashboard-board-gesture.js`) sees `mode === "GESTURING"` and calls `forgetEcho()` without dropping `dest`.
   - `measureFrame` (`dashboard-board-gesture-frame.js`) then handles `SCROLLED` with `scrollEnded = true`, `top = 3218`, `lastTop = 3217.59375`, `echoTop = null`. Because both the fresh-echo branch and the still-`scrollend` branch guard on `mode !== GESTURING`, execution falls into the C6 `else { dropDest(); forgetEcho(); glideTail = null; adoptTop(top); }` branch and discards `dest` on the `0.40625px` rounding echo of `land()`'s own write right before `beta` finishes expanding by `+1868px`. Without `dest`, geometry settlement holds `t:beta`'s head (`scrollTop = 3150`), leaving `#item-1` rendered 1,571px below the viewport.
   - Reverting only that `:29` branch in the A/B probe passed `TestBoardJSONAnchorBrowser` end-to-end (both JSON and legacy halves) in `19.34s` (`jsonMs=11661`, `legacyMs=7128`, `totalMs=18789`).

## Decisions

All three fixes are T0-transparent, in-envelope M33 sweep repairs authorized under standing low-risk sweep autonomy (`pref.low-risk-autonomy-ci-soak-and-sweeps`) and settled contracts (existing zero-geometry apply contract, Wave #4 Owner `(11075)=a` historical-open retention, and C6 foreign-motion retirement).

- **Compatibility tier:** **T0 transparent** for all three items (client-side scheduling/scroll-attribution bug fixes and browser test fixture alignment only; no MCP tool/schema, `/mcp` hello, persisted store, tracker event, or manifest surface changes).
- **ParentSession (`swapBoot` non-free reconciliation deferral):** Preserve the zero-geometry `session-swap/applySwapContent` contract and Wave #4's visible-panel preservation together. During active `swapBoot`, defer measurement-dependent non-free reconciliation in `dashboard-board-virtual-reconcile.js` (`virtualMeasureNonFreeVisible` / `virtualMergeNonFreeVisible` / full and regular reconcile entry paths) to the existing post-boot layout read/write pipeline: read fresh visibility in a read phase and run destructive reconciliation in a write phase with an explicit `visibleSet`. Keep topics hydrated until that fresh visibility snapshot is available, and honor existing session/generation cancellation (`reset` / owner-key coalescing).
  - *Rejected:* Filtering toolbar jobs out of `scheduler.flush()` or calling direct DOM geometry reads instead of `boardFlushCapture` (still violates the zero-geometry `applySwapContent` contract via visibility reads); skipping measurement and reconciling with an empty/stale visibility set (reintroduces visible-panel auto-collapse); relaxing `parent-session.browser.cjs` (hides a real layout-thrashing regression); removing all implicit captures across unrelated callers (unnecessary blast radius).
- **Rich (`board-json-rich.browser.cjs` historical-open fixture alignment):** Retain Wave #4's intentional `transferPanel` / `keepHistoricalOpen` / `boardJsonCaptureVisiblePanels` behavior without production rollback. Update `board-json-rich.browser.cjs` around the sheet-version promotion scenario (`delta('version')`) to:
  1. Assert that maximized/visible demotion leaves `#e1 .entry-panel` open (`data-open` present) with coherent body/ARIA state and independently loaded historical v1 content, keeping all existing maximization, browsing-context, no-reload, double-buffer, uniqueness, and v2 checks intact.
  2. Preserve genuine closed-history `#e1` deep-link reopening coverage by explicitly closing `#e1 .entry-panel` through its disclosure control (restoring maximization first if required for a real user click), waiting until it is closed (`data-open` absent), and then hash-navigating to `#e1` to verify ancestor reopening and independent historical content/context.
  - *Rejected:* Rolling back `keepHistoricalOpen` or unconditional historical collapse (violates settled Wave #4 decision `(11075)=a`); merely flipping `false` to `true` without explicitly closing `#e1` before deep-linking (makes the subsequent `#e1` ancestor-reopen assertion vacuous).
- **Anchor (own-write echo attribution independent of stale `GESTURING` mode):** Preserve C6's `SCROLLED` foreign-motion `dropDest()` retirement (`board-scroll-controller.test.cjs` C6 invariants) and unsignalled-motion `dest` preservation (`board-scroll-ownership.test.cjs`), while preventing stale `mode === "GESTURING"` from turning `land()`'s own rounded write into foreign motion:
  1. `dashboard-board-gesture.js` (`onScroll`): keep `idleUnlessHeld()`, but do NOT call `forgetEcho()` solely because `mode === "GESTURING"`. Real accepted input already calls `forgetEcho()`, cancels navigation/dest, and enters `GESTURING` in `onInput`. Leave geometric echo classification to `measureFrame` (do NOT call `isEcho` inside `onScroll`, because `isEcho` reads `domMax`).
  2. `dashboard-board-gesture-frame.js` (`measureFrame` fresh-echo branch): remove the `mode !== GESTURING` restriction so existing `isEcho(top)` (1.5px rounding/clamp tolerance) acknowledges and consumes own writes in either mode; mismatched echoes still drop `dest` and adopt foreign `top`.
  3. `dashboard-board-gesture-frame.js` (`measureFrame` still-`scrollend` branch): remove the `mode !== GESTURING` restriction while keeping `scrollEnded && Math.abs(top - lastTop) <= 1`, so a separate subsequent no-motion `scrollend` after an earlier scroll consumed `echo` preserves `dest`, while moved `scrollend` still falls through to C6's `dropDest()` retirement.
  4. Keep the C6 `SCROLLED` `else { dropDest(); forgetEcho(); glideTail = null; adoptTop(top); }` retirement and leave non-`SCROLLED` `adoptTop(top)` unchanged.
  - *Rejected:* Reverting the C6 `SCROLLED` `dropDest()` line globally (regresses C6 expired foreign scroll/scrollend retirement); forcing `mode = READING` inside `select()`/`land()` (couples navigation to input lifecycle/timers across restore/internal `select()` callers instead of fixing own-write attribution); raising outer timeouts, inflating tolerances, or suppressing `beta`'s 60-paragraph filler panel.
- **Explicitly out of scope:** Do NOT add any of these three tests to `agents-plugin-tool/scripts/browser-allow-list.txt`. Do NOT modify `board_json_rich_browser_test.go` outer timeout unless a verified runtime regression requires it (A/B ran in 19.34s). Do NOT bundle unrelated follow-ups (`TestCompositeAccumulationBudgetBrowser` Wave #2 ceiling shifts, `TestBoardOverviewShortcutBrowser`, M33 minor notes).

## Constraints

- **Compatibility:** T0 transparent.
- **Binding manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Unified test wait rules:** Obey `rule.unified-test-wait-criteria` (`testing.md`, `frontend-authoring.md`) — condition-based JS/Playwright waits only, no raw sleeps, no new ratchet baselines, pass `TestJSTestwaitRatchet` (`./internal/frontendcontract`) and `TestWindowsTestStaticGuards` (`./internal/wstestutil`).
- **Browser harness hygiene:** Headless Playwright only on Home Mac (`rule.no-windowed-electron-on-home-mac`); canonicalize isolated `HOME`/`TMPDIR`/`GOTMPDIR` (`pwd -P`), preserve real `GOCACHE`/`GOMODCACHE`, do NOT set `XDG_*` for `internal/wsdashboard`, and pass `NODE_PATH`, `WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`, `WS_REQUIRE_FRONTEND_BUILD=1`.

## Phases

### Phase 1: Fix swapBoot virtual-reconcile flush, Rich historical-open fixture, and GESTURING own-write echo dest drop

Implement all three T0 fixes cleanly and add causal unit + browser regression coverage:

1. **Defer non-free virtual reconciliation during `swapBoot` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual-reconcile.js`):**
   - Locate `virtualMeasureNonFreeVisible`, `virtualMergeNonFreeVisible`, `virtualFullReconcileSteps`, and the reconcile entry dispatch (`dashboard-board-virtual-reconcile.js`), plus the existing `swapBoot` boundary in `dashboard-session-swap.js`.
   - When `swapBoot` is active, stop implicit synchronous `boardFlushCapture` / `wsLayoutScheduler.flush()` and defer measurement-dependent non-free reconciliation to the post-boot layout read/write pipeline (reading fresh visibility in read phase and reconciling in write phase with an explicit `visibleSet`).
   - Keep topics hydrated until the post-boot visibility snapshot is available, and cancel/ignore stale deferred work on session reset or generation change using the existing reset/coalescing hooks.
   - Extend `agents-plugin-tool/internal/wsdashboard/testdata/board-panel-virtual-close-guard.test.cjs` with causal tests covering: (a) `swapBoot` performs zero `boardFlushCapture`/`scheduler.flush()` calls and zero geometry reads, (b) topics stay hydrated until deferred post-boot visibility completes, (c) deferred post-boot read/write applies fresh visibility properly, and (d) stale session/generation reset cancels the deferred reconciliation cleanly.

2. **Align `board-json-rich.browser.cjs` with Wave #4 historical-open retention (`agents-plugin-tool/internal/wsdashboard/testdata/board-json-rich.browser.cjs`):**
   - Locate the maximized sheet `delta('version')` promotion assertions on `#e1 .entry-panel` and the subsequent `#e1` hash deep-link check.
   - Assert `#e1 .entry-panel` retains `data-open`, coherent body/ARIA visibility, and independently loaded historical v1 content after demotion, while keeping all existing frame/context/no-reload/double-buffer/uniqueness/v2 checks intact.
   - Explicitly close `#e1 .entry-panel` via its real disclosure control (restoring maximization first if needed so the click targets the visible historical disclosure), wait for closed state (`data-open` absent), and then navigate `#e1` to preserve genuine closed-history ancestor reopening and independent v1 content/context verification.

3. **Make own-write echo attribution independent of stale `GESTURING` mode (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture-frame.js`):**
   - In `dashboard-board-gesture.js` (`onScroll`): keep `idleUnlessHeld()`, remove the `forgetEcho()` call triggered solely by `mode === GESTURING` (never invoke `isEcho` in `onScroll`).
   - In `dashboard-board-gesture-frame.js` (`measureFrame`): remove the `mode !== GESTURING` restriction on both the fresh-echo branch (so `isEcho(top)` consumes own writes/rounding/clamps in either mode while mismatches still drop `dest` and adopt foreign `top`) and the still-`scrollend` branch (`scrollEnded && Math.abs(top - lastTop) <= 1`). Preserve the C6 `SCROLLED` `else { dropDest(); forgetEcho(); glideTail = null; adoptTop(top); }` retirement and leave non-`SCROLLED` `adoptTop(top)` unchanged.
   - Extend `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-controller.test.cjs` (and `board-scroll-ownership.test.cjs` if needed) while keeping all existing C6 and unsignalled-motion assertions intact:
     - `pointerdown` (`GESTURING`) -> fractional instant `land()` -> rounded `scroll` + `scrollend` (both coalesced in one frame and split across separate frames) -> late height growth above the exact ask preserves `dest` and ask offset;
     - fresh foreign `wheel`/`pointerdown`/`keydown` after `land()` immediately cancels `dest`;
     - fresh echo mismatch while `GESTURING` drops `dest` and adopts foreign `top`;
     - native clamp echo while `GESTURING` preserves `dest`.

4. **Verification:**
   - Targeted Node unit tests: `board-panel-virtual-close-guard.test.cjs`, `board-panel-keep-open.test.cjs`, `board-scroll-controller.test.cjs`, `board-scroll-ownership.test.cjs`, `board-virtualize.test.cjs`.
   - Frontend & static contract checks: `node frontend/build.mjs --install`, `npm run --prefix frontend verify` (including `patch.test.ts` and `internal/frontendcontract` / `TestJSTestwaitRatchet`), `go test -count=1 -run '^TestBoardVirtualizeContracts$' ./internal/wsdashboard`, `go test -count=1 -run '^TestWindowsTestStaticGuards$' ./internal/wstestutil`.
   - Targeted browser verification (`-tags browser -count=1 ./internal/wsdashboard`):
     `^(TestParentSessionBrowser|TestBoardJSONRichBrowser|TestBoardJSONAnchorBrowser|TestBoardDisclosurePersistenceBrowser|TestBoardHoldPillBrowser)$` — all 5 must PASS with zero allow-list modifications.
