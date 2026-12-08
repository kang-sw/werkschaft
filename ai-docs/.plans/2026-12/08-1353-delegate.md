# Plan: Frontend Idle GPU, Tick Stall, Forced Layout & Hide-Companion Hotfix Batch (Track 1)

## Goal
Eliminate 5 source-verified, low-risk frontend performance bottlenecks observed in the 2026-12-08 live Chrome DevTools trace (`Trace-20261208T133345.json.gz`, both sceneries OFF) and live Electron telemetry (`gpu-process` 41.6% 1-core, `tickTimes` 631ms / 42ms per call, forced `#document` layout, full-doc mutation scans, and quick-menu Hide Companion leaving `stageWindow` WebGL2 running). Zero backend or protocol changes.

## Required Manuals
Read before editing:
- `ai-docs/manuals/dashboard-style.md` (covers `agents-plugin-tool/internal/wsdashboard/assets/` and `agents-plugin-tool/internal/wswhiteboard/assets/`)
- `ai-docs/manuals/testing.md` (if editing any Go tests)

## Scope (5 Fixes)

### Fix 1: Replace `ws-ring-chase` `stroke-dashoffset` with compositor-only `transform: rotate(...)` + layer isolation
- **Files to inspect & update:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-motion.css` (lines 2–7 and related `.ws-ring-*` rules)
  - `agents-plugin-tool/internal/wswhiteboard/assets/page.css` (line 464 `@keyframes ws-ring-chase` and related ring rules)
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css` (lines 113–133 `.hud-node`, `.hud-emblem`, `.hud-ring`, `.hud-node[data-state="permission"] .ws-ring-trk`)
  - Check any SVG markup / JS ring builders (`dashboard-animation.js`, `dashboard.tmpl`, `dashboard-hud.js`, `dashboard-compact-composer.js`, `dashboard-leads.js`) and existing tests (e.g. 8fps motion/spinner tests or CSS collision tests).
- **Problem:** `@keyframes ws-ring-chase` animates `stroke-dashoffset: -80`, which Blink cannot composite on the GPU — causing 253/408 Paints (62%, 32 paints/s across 4 active rings), 180/s `UpdateLayoutTree`, and 25 cascading repaints of `.hud-emblem` sitting directly underneath `.hud-ring` (`z-index: 1` vs `2`, `overflow: visible`, no containment).
- **Design:**
  - Replace `stroke-dashoffset` animation with a compositor-only `transform: rotate(...)` animation (e.g. rotating the SVG/arc element `0deg` -> `360deg` in `steps(8, end) infinite`, preserving the exact 8-step digital chase aesthetic and arc/head/tail visuals; double check `transform-origin: center` / `transform-box: fill-box` or rotating the wrapper/SVG element itself so Blink promotes it cleanly to a compositor animation without main-thread Paint!).
  - Apply layer isolation (`contain: layout paint;` and `will-change: transform;` only on actively animating ring wrappers/elements, not permanently on idle elements) so active ring animations never dirty `.hud-emblem` or surrounding layers.
  - Preserve existing pause guards (`[data-animation-paused]`, `html.rpop-open`, `prefers-reduced-motion`). Check `dashboard-home-rail.css:60-64` and ensure no rule accidentally forces animations to run on hidden/collapsed elements.
  - Verify `TestCSSClassesDoNotCollideAcrossModules` and any spinner/motion unit or browser tests remain green (update any test that explicitly asserted `stroke-dashoffset` only if appropriate and documented).

### Fix 2: Scope & deadline-bucket `tickTimes` (stop 200k-node full-document `querySelectorAll` every 1s)
- **Files to inspect & update:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticks.js` (lines 10–38)
  - Check callers: `dashboard.js`, `dashboard-shell-bridge.js:625`, `dashboard-session-swap.js:271`, and any tests referencing `tickTimes` / `fmtTimes`.
- **Problem:** `tickDirty` attaches a `MutationObserver` to the entire `document` (`subtree: true`), so any SSE/HUD/rail/board mutation sets `tickSets = null`, forcing `tickTimes()` to run two full-document `querySelectorAll` scans across 109k–200k DOM nodes every 1s (631.36ms in 7.9s = 42ms/call x 15 calls).
- **Design:**
  - Eliminate full-document `querySelectorAll` on every DOM mutation: track `<time[data-ms]>` and `.u-pace` elements incrementally (e.g. when `fmtTimes` / mutation added nodes contain them, or via `IntersectionObserver` to only tick visible + near-viewport elements, pruning disconnected nodes cleanly).
  - Compute/respect next-change deadlines per `<time>` element: relative timestamps `>= 1h` old do not change every second (bucket by minute/hour boundary), while `< 60s` or active timers tick at 1s.
  - Coalesce burst direct calls to `tickTimes()` (e.g. min interval ~500ms unless explicitly forced on visibility/session reveal).
  - Preserve exact formatted output (`fmtTime`, `pace`, `data-f="since"` etc.) for all visible timestamps.

### Fix 3: Remove synchronous `getComputedStyle(row).display` forced `#document` Layout in `wbTailHidden` / `wbFoldSnapshot`
- **Files to inspect & update:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-whiteboard-only.js` (lines 64–134, 591, 675–680)
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js` (lines 170, 245)
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js` (line 488)
- **Problem:** `wbTailHidden(row)` calls `getComputedStyle(row).display === "none"` synchronously right after DOM writes (`entries` / `convlive` swaps), forcing full-page `3440x1351` `#document` synchronous Layout (25.4ms self time).
- **Design:**
  - Check all actual ways tail rows in `#r-entries` and `#r-convlive` are hidden in CSS/JS (`row.hidden`, `row.hasAttribute("hidden")`, `data-wb-folded`, `data-absorbed`, `row.style.display === "none"`, or specific CSS classes) and replace `getComputedStyle(row).display === "none"` with pure DOM/attribute/class checks that do not force layout.
  - Where `wbFoldSync()` is called right after DOM writes in `dashboard-board.js` / `dashboard-whiteboard-only.js`, route reads cleanly via `wsReadPhase` / `wsWritePhase` (or pass pre-captured state) so no read-after-write layout thrash occurs.
  - Add/update focused JS unit tests covering `wbTailHidden` and `wbFoldSnapshot`.

### Fix 4: Scope `mockupMutations` observer & rAF-debounce `syncMockupFrames()`
- **Files to inspect & update:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js` (lines 37–63 and surrounding observer setup)
- **Problem:** `MutationObserver(mockupMutations)` observes `document.documentElement` (`root`) for `hidden`/`open`/`data-wb-folded` and runs synchronous full-document `q("[data-mockup-src], iframe.doc-frame.mockup-frame")` on every mutation batch (31 full scans in 7.9s).
- **Design:**
  - Narrow observation to actual mockup host regions (`#r-board`, `#r-entries`, or relevant container roots; re-bind safely if containers are replaced on session swap) and/or short-circuit attribute mutations on unrelated subtrees.
  - Coalesce/debounce `syncMockupFrames()` via `requestAnimationFrame` (preserving synchronous behavior only where explicitly called directly by API/tests if required).
  - Add/update focused JS unit tests verifying mockup frame mount/visibility updates still work and burst mutations coalesce.

### Fix 5: Stop `stageWindow` WebGL2 scenery loop when quick-menu "Hide Companion" (`hide`) is active
- **Files to inspect & update:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js` (lines 341–364 and `setCharacterHidden` / `stageWindow` init)
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-window.js` (verify `sync()` and teardown/restore lifecycle)
- **Problem:** Quick-menu `hide` sets `S.characterHidden = true` and pauses the VRM rig, but `stageWindow`'s scene callback (`dashboard-companion-stage.js:363-364`) omits `!S.characterHidden` and `setCharacterHidden()` never calls `stageWindow?.sync()`, leaving the WebGL2 scenery loop and `WsWeatherFeed` subscription running.
- **Design:**
  - Guard `stageWindow`'s scene callback with `!S.characterHidden` (returning `"off"` when hidden).
  - Call `stageWindow?.sync?.()` inside `setCharacterHidden(...)` so hiding immediately tears down the WebGL2 scenery loop and unhiding cleanly restores it.
  - Add/update focused unit tests verifying hide -> `stageWindow` off/disposed and unhide -> `stageWindow` restored.

## Verification
1. **Local (fast, 1–3s only — NEVER run `go test` locally on Windows V3):**
   - Run relevant Node JS unit tests under `agents-plugin-tool/internal/wsdashboard/assets/` (e.g. `node --test ...`).
   - Run `git diff --check`.
2. **Remote (`w5090` via `parallel-run`):**
   - `bash D:/sys_lock.sh remote w5090 parallel-run perf-fe-hotfix 20 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\faction-cathouse-helpline' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; export WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright; cd agents-plugin-tool && node --test ./internal/wsdashboard/assets/*.test.cjs && go test -race ./internal/wsdashboard -run "TestCSSClassesDoNotCollideAcrossModules|TestMotion|TestSpinner|TestWhiteboardOnly|TestMockup|TestCompanionStage" && GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard ./internal/wswhiteboard'`
   - Adjust the `-run` regex based on the actual Go unit/browser test names covering the touched files (check test names before running so every relevant test actually executes and passes — verify none of your targeted tests return `[no tests to run]`).

## Commit & Delivery
- Commit via `ws/git.commit` on branch `impl/develop/perf-fe-idle-gpu-and-tick-hotfix`.
- Include `## AI Context` explaining the rationale for all 5 fixes.
- **NO `Co-Authored-By` trailer** (non-Claude worker rule).
- Do NOT push or merge; keep the checkout clean and retained at `D:\Workspace\Repos\.ws-worktrees\devenv\faction-cathouse-helpline`.
