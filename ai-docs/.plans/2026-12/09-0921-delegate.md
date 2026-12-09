# Delegate Brief: Fix Bottom-Left Messenger Icon Disappearing on Rail Swap (`impl/develop/fix-messenger-icon-rail-swap`)

## Problem & Root Cause
When `/rail/events` reconnects (e.g., on daemon reload) or delivers a `"rail"` / `"rail-rows"` SSE update, `swap("rail", ...)` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:247-248` replaces `#r-rail`'s DOM children — destroying the old `#rail-companion-slot` along with `.ws-companion-entry` (`#companion-narrow-entry`) mounted inside it by `mountMessengerHost` (`dashboard-companion-messenger-host.js:158-160`), and inserting a fresh empty `<div id="rail-companion-slot" class="rail-companion-slot" hidden></div>`.

`dashboard-board.js:313-315` calls `window.WsCompanion?.railSwapped?.()`, which currently fails to restore `.ws-companion-entry` in **both** Messenger-level modes:
1. **Messenger + Scenery ON (`level: "messenger"`, `stageScene: "meadow"`, `windowMode: "menu-full"`):**
   - `dashboard-shell-host.js:89-103` mounts `shCompanionHost = WsCompanion.mountMessengerHost(...)` AND `shCompanion = WsCompanion.mount(..., { sceneryOnly: true })`.
   - On `sceneryOnly`, `S.entry` is `null` (`dashboard-companion-stage.js:221`).
   - On `railSwapped()`, `layoutScenery()` (`dashboard-companion-stage-layout.js:279-324`) calls `setSceneryOwner(true)`, which early-returns because `S.sceneryDocked && C.sceneryDockOwned` are already `true` — so `"ws-companion-scenery-dock"` is never dispatched, leaving the new `#rail-companion-slot` visible and **empty** while `.ws-companion-entry` remains detached in the discarded old slot!
2. **Messenger + Scenery OFF (`level: "messenger"`, `stageScene: "off"`):**
   - `shCompanion` is `null` (`dashboard-shell-host.js:86, 94`), so `WsCompanion.railSwapped()` (`dashboard-companion-stage.js:962`) is a no-op (`mountedStage == null`).
   - `mountMessengerHost` (`dashboard-companion-messenger-host.js:206-213, 294-336`) has no `railSwapped` hook.

## Required Fix
Read `ai-docs/manuals/dashboard-style.md` and `ai-docs/manuals/testing.md` before editing.

1. **Hook `messengerHost` into `WsCompanion.railSwapped()` (and clean teardown):**
   - Inspect `dashboard-companion-messenger-host.js`, `dashboard-companion-stage.js` (`WsCompanion.railSwapped()`), `dashboard-companion-stage-layout.js`, and `dashboard-shell-host.js`.
   - Ensure `WsCompanion.railSwapped()` notifies the mounted `messengerHost` (even when `mountedStage` is `null`, i.e., `stageScene: "off"`, AND after `mountedStage.railSwapped()` when `sceneryOnly: true` so the scenery dock/slot state is updated before/with `entry.refresh()`).
   - **Critical check in `messengerEntry.refresh()` / `claim()` (`dashboard-companion-messenger-host.js:150-200`):** Verify that even if `place` is already `"rail"`, when `box.parentNode !== slot` (because `#rail-companion-slot` is a newly swapped DOM element) OR `#rail`'s `data-companion-dock` / `slot.hidden` were reset by the swap, `claim()` **always** re-appends `box` into the fresh `slot`, restores `rail.setAttribute("data-companion-dock", "rail-slot")` (when appropriate — check ownership with `sceneryOnly`!) and ensures `slot.hidden = false` and popup anchor geometry stays valid!
   - Also check whether an open messenger popup stays properly anchored / doesn't break when a `"rail"` swap happens while the popup is open (or closed).
   - Verify cleanup on `dispose()` so unmounted/replaced `messengerHost` instances do not leak callbacks.

2. **Regression Tests (Node unit + Chromium browser):**
   - Extend `agents-plugin-tool/internal/wsdashboard/assets/` (or `frontend-companion-scenery-lifecycle.test.js` — check exact test file path in `agents-plugin-tool/`) to exercise a `#r-rail` / `#rail-companion-slot` replacement + `WsCompanion.railSwapped()` in BOTH:
     - `level: "messenger", stageScene: "off"`
     - `level: "messenger", stageScene: "meadow", windowMode: "menu-full"`
     Assert `#companion-narrow-entry` (`.ws-companion-entry`) is re-attached to the **new** `#rail-companion-slot` (`newSlot.contains(entryEl) === true`), `newSlot.hidden === false`, `data-place === "rail"`, and `data-companion-dock === "rail-slot"`.
   - Extend `companion-messenger-level.browser.cjs` (and/or the Go browser test invoking it) to trigger an actual `swap("rail", ...)` / rail DOM replacement after initial mount and assert `#companion-narrow-entry` remains connected inside the new `#rail-companion-slot` and visible with non-zero bounding box!

## Constraints & Verification
- **Worktree / Branch:** Commit cleanly on `impl/develop/fix-messenger-icon-rail-swap` via `ws/git.commit` with `## AI Context`. **Do NOT add any `Co-Authored-By` trailer** (non-Claude worker policy).
- **No local `go test` / heavy local builds (Windows AhnLab V3 policy):**
  - Tiny focused local Node unit test (`node --test ...`) is permitted if 1-3s; run Go + Chromium browser tests on `w5090` via:
    `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool"], sync_mode: "incremental", cmd: "export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright; cd agents-plugin-tool && ...")`
  - Run the companion messenger & scenery Go/Chromium tests (e.g., `TestCompanionMessengerLevelBrowser` and any companion scenery/lifecycle tests in `./internal/wsdashboard`) on `w5090` and verify PASS.
- Return commit SHA, exact changed files, and exact test pass output in your `delegate-report`.
