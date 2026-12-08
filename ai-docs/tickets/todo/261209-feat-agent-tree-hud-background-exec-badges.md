---
title: "에이전트 트리 뱃지 HUD에 소유 백그라운드 실행(exec) 자식 뱃지 표시"
---

# Agent Tree HUD Background Exec Child Badges

## Background

Long-running background commands (`exec.shell`, `exec.run`, `exec.locked`, and remote SSH offloads) spawned by the lead or subagents are currently visible only inside the bottom-right background exec monitor (`#bgpop`) or global Lock Monitor. When several subagents run in parallel, the operator looking at the Agent Tree HUD cannot see which agent currently owns a long-running build/test or lock-queued job without opening the popup and matching owner labels manually.

This ticket adds calm, flat, grid-aligned background exec child badges directly beneath each owning agent node in the Agent Tree HUD (`dashboard-hud.js`), strictly matching the approved v5 interactive mockup (`ai-docs/assets/mockups/261208/agent-tree-exec-badges/index.html`, commit `bf17a117c4`) with the owner-selected **Recessed Flat Cell** surface and **Cursor Blink** micro-motion.

## Decisions

- **1-minute visibility threshold (`(2988)=a`):** Show only non-terminal background exec jobs whose elapsed age is `>= 60,000 ms` (`>= 1m`).
  - Rejected: showing every command immediately on launch (causes rapid visual flicker for sub-second or multi-second shell calls).
- **Per-owner + kind stacking (`(2988)=a`):** Normalize each qualifying job into one of three kinds:
  - `shell`: `tool` is `exec.shell` or `exec.run`
  - `locked`: `tool` is `exec.locked` with empty `lock_profile`
  - `ssh`: `tool` is `exec.locked` with non-empty `lock_profile`
  Group qualifying jobs by `(ownerReplyOrLeadID, kind)` and render one stacked child badge per non-empty group. Groups with `count >= 2` render a compact `×N` badge at `right: -2px; bottom: -2px` with a flat surface-matched cutout halo mirroring `.hud-tier-insignia`. In a mixed group containing both `running` (including `syncing`/`fetching`) and `queued` jobs, the `running` visual treatment takes precedence over `queued`.
  - Rejected: one badge per individual exec job (clutters the tree during bursts) or hiding counts.
- **Queued `>= 1m` visibility (`(2991)=a`):** Inspect `lock_state` before generic `state` (since queued hosted lock wrappers report `state: "running"` with `lock_state: "queued"`, `execjob/hosted_lock_hud.go:8`). A group whose qualifying jobs are all `queued` renders with a crisp `24×24` SVG dashed ring (`rx="6.25"`, `stroke-dasharray: 2.5 2.5`) and no running animation.
  - Rejected: omitting queued jobs from the tree.
- **Visual grammar & 1:1 grid alignment (`(2997)=a`, `(2998)=b`, mockup v5 `bf17a117c4`):**
  - Approved visual reference: `ai-docs/assets/mockups/261208/agent-tree-exec-badges/index.html` (and sibling `styles.css`, `badges.css`, `app.js` at `bf17a117c4`) configured with **`data-surface="recessed-cell"`** (**Recessed Flat Cell**) and **`data-motion="cursor-blink"`** (**Cursor Blink**). Note that `recessed-cell` overrides the mockup HTML's initial `tonal-match` default per owner answer `(2998)=b`.
  - Outer footprint MUST match the real Agent `.hud-node` cell (`24×24px`, `border-radius: 7px`, `box-shadow: none`, `border-width: 0px`, `dashboard-composer.css:113`) so tree rows and SVG connectors align with `0.0px` vertical jitter. Shrink only the internal SVG glyph (`14×14px`, ~55–62% optical mass).
  - Running animation uses **`Cursor Blink`** (`steps(1)` discrete binary toggle on the internal cursor/bar/dot element only; zero glow, zero spinner, zero `breathe` fade; static on `queued`, paused when page is hidden, and disabled under `prefers-reduced-motion: reduce` / `dashboard-motion.css:22,28`).
  - Rejected: smaller outer satellite shapes/medals (v3/v4 caused jagged tree spacing and 3D medal feel), rotating ring/spinner (v1), `breathe` opacity fade (v3/v4), `Flat Tonal Match`, `Ghost on Grid`, `Pixel March`, `Chevron Tick`, `Steady Pip`.
- **Click-to-open & multi-row highlight (`(2988)=a`):** Clicking any exec child badge opens the existing bottom-right subtree popup (`#bgpop` in `dashboard-bg-exec-monitor.js`), selects the primary matching job (running-first, newest-first) for output-tail viewing, highlights EVERY `.bgp-row` belonging to that `(owner, kind)` group, and scrolls the first matching row into view. Clearing or switching selection removes stale group highlights.
  - Rejected: opening a separate new popover or highlighting only a single row when a stacked `×N` badge is clicked.
- **Exact identity matching & queue-age timestamp (technical):**
  - Match exec `owner_id` against the agent node's reply/session identity (`node.replyId` for children and explicit lead session identity for the root node; never assume HUD registry key `node.id` equals `owner_id`, `pageview_hud.go:265`, `dashboard-hud.js:116,151,580`).
  - Enrich `execJobView` (`exec_hud.go:104`) with an optional additive `enqueued_at` (`int64`, epoch ms, `omitempty`) populated purely from the daemon's in-memory lock snapshot (`lock_view.go:205`) with zero extra disk I/O; frontend falls back to `started_at` when `enqueued_at` is absent. Use `enqueued_at || started_at` for queued-job age and `started_at` for running-job age.
- **Closed-popup lightweight list refresh & 1-minute boundary scheduling (technical):**
  - Keep `GET /s/<reply-id>/exec/bg/jobs` fresh when the Agent Tree HUD is visible by subscribing to existing `event: execjobs` SSE invalidations (`sse.go:923`, `dashboard-stream.js:1180`) without polling on a fixed loop and without issuing any output-tail requests while `#bgpop` is closed.
  - When cached jobs include any non-terminal job with age `< 60,000 ms`, schedule a single precision client-side timeout for the earliest `60,000 ms` crossing (canceled when hidden/unmounted/empty) so badges appear right at `1m` without server polling.
  - Revise `testdata/bg-exec-monitor.browser.cjs:103,331` to assert zero output-tail reads while `#bgpop` is closed and bounded SSE-triggered list refreshes (zero periodic polling when idle).
- **Compatibility tier:** **T0 transparent.** UI-only plus one optional additive `enqueued_at` (`omitempty`) JSON field on `GET /s/<rid>/exec/bg/jobs`. Old binaries ignore unknown JSON fields and old frontends are unaffected; new frontend gracefully falls back to `started_at` if connected to an older payload.

## Constraints

- **Required manuals to read before editing:**
  - `ai-docs/manuals/frontend-typescript.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/testing.md`
- **Modularity & 40,960 B authored-file cap:** `dashboard-hud.js` (36,810 B), `dashboard-bg-exec-monitor.js` (37,115 B), `pages.go` (40,179 B), `dashboard-stream.js` (60,990 B), and `testdata/hud.browser.cjs` (47,997 B) are near or above 40,960 B. Author ALL new grouping, age-threshold scheduling, SVG badge rendering, and state-controller logic in strict TypeScript under `agents-plugin-tool/frontend/src/` (e.g., `hud-exec-badges.ts` + unit tests `hud-exec-badges.test.ts`), built to `assets/generated/` and loaded via `generatedAsset()` with a tracked asset-loading test per `frontend-typescript.md`. Keep glue edits in `dashboard-hud.js`, `dashboard-bg-exec-monitor.js`, and `dashboard-composer.css` minimal and strictly `<= 40,960 B`. Do NOT enlarge `dashboard-stream.js`, `pages.go`, or `testdata/hud.browser.cjs` past limits (put new Chromium acceptance tests in a dedicated `testdata/hud-exec-badges.browser.cjs` + `hud_exec_badges_browser_test.go`).
- **i18n discipline:** Add any new tooltip / aria-label / group-highlight strings in a new supplemental file `agents-plugin-tool/internal/wsi18n/supplemental/hud_exec_badges.json` covering all 11 locales (matching `exec_lock_profiles.json` format, avoiding edits to 489 KB `tables/*.json`).
- **Performance (`performance.md`):** Zero new file I/O on hot paths; zero fixed-interval HTTP polling; cancel boundary timers when `document.hidden` or session resets (`hudReset()`); keep connector redraws coalesced through existing `hudDrawConnectors()` scheduling.
- **Verification discipline:** Strip all `WS_*` environment variables when running Go tests (re-adding only Playwright env vars for Chromium browser tests); preserve LF-only line endings; zero new `time.Sleep`/`time.After`.

## Prior Art

- Approved interactive mockup v5: `ai-docs/assets/mockups/261208/agent-tree-exec-badges/` (`index.html`, `styles.css`, `badges.css`, `app.js` @ `bf17a117c4`).
- Agent Tree HUD reconciliation & connectors: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js:75-288`, `:521-656` and `dashboard-composer.css:99-245`.
- Subtree background exec endpoint & popup: `agents-plugin-tool/internal/wsdashboard/exec_hud.go:69-288` and `assets/dashboard-bg-exec-monitor.js:108-560`, `:936-970`.
- Supplemental i18n overlay pattern: `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json`.

## Phases

### Phase 1: Pure TypeScript grouping/controller, optional `enqueued_at` enrichment, HUD + `#bgpop` wiring, and visual/Chromium verification

1. **Backend additive enrichment (`exec_hud.go`):**
   - Add optional `EnqueuedAt int64 \`json:"enqueued_at,omitempty"\`` to `execJobView` (`exec_hud.go:104`), populated solely from the daemon's in-memory lock snapshot when `lock_state` is present (zero new disk/stat operations). Add unit test coverage in `exec_hud_lock_test.go` verifying additive T0 compatibility and `enqueued_at` presence/fallback.
2. **TypeScript module & unit tests (`agents-plugin-tool/frontend/src/hud-exec-badges.ts` + `hud-exec-badges.test.ts`):**
   - Implement pure grouping, owner-identity resolution (`replyId` / lead session ID), kind normalization (`shell` / `locked` / `ssh`), `>= 60,000 ms` age filtering, mixed running+queued precedence, next-threshold timer calculation, and flat `24×24px` **Recessed Flat Cell** + **Cursor Blink** badge DOM/SVG rendering + tooltip formatting.
   - Add comprehensive Vitest/Node unit tests covering: `59,999 ms` vs `60,000 ms` boundary, `shell`/`run`/`locked`/`ssh` classification, owner `replyId` vs lead mapping, mixed running+queued stack precedence, `×N` formatting, terminal-state removal, `enqueued_at` vs `started_at` fallback, and next-crossing timer calculation.
   - Add tracked generated-asset loader test per `frontend-typescript.md`.
3. **HUD, `#bgpop`, CSS, and supplemental i18n wiring:**
   - Wire minimal hooks in `dashboard-hud.js` to attach/reconcile exec child badges beneath each matching owning `.tree-node` inside `.tree-kids`, trigger `hudDrawConnectors()` cleanly, refresh from the shared SSE-driven subtree job cache (without polling when idle or hidden), and tear down cleanly on `hudReset()`.
   - Extend `dashboard-bg-exec-monitor.js` (`window.wsBgExecJumpGroup(ids, primaryId, anchorEl)` or extended `wsBgExecJump`) to open `#bgpop`, select the primary job for output-tail viewing, highlight all matching `.bgp-row` elements in the group, scroll the first match into view, and clear group highlights on row switch/close. Update `dashboard-bg-exec-monitor.css` and `dashboard-composer.css` (or a small companion CSS sheet) with **Recessed Flat Cell** tokens, `24×24px` grid parity, `14×14px` symbols, `×N` cutout halo, `24×24` queued dashed ring, and `steps(1)` **Cursor Blink** respecting `prefers-reduced-motion: reduce` and `dashboard-motion.css`.
   - Add all 11 locale strings in `agents-plugin-tool/internal/wsi18n/supplemental/hud_exec_badges.json`.
   - Update `testdata/bg-exec-monitor.browser.cjs` to preserve the zero-output-tail-while-closed guarantee while permitting bounded SSE-driven HUD list refreshes.
4. **Verification & visual parity:**
   - Run `npm run build` and `npm test` under `agents-plugin-tool/frontend/`.
   - Run `go test -count=1 ./internal/wsi18n` and targeted `go test -count=1 ./internal/wsdashboard` tests (including `TestHUDOrgChartBrowser`, `TestHUDTierOverflowBrowser`, `TestBgExecMonitorBrowser`, `TestExecHud*`, and new `TestHUDExecBadgesBrowser` in `hud_exec_badges_browser_test.go` + `testdata/hud-exec-badges.browser.cjs`).
   - New Chromium acceptance test (`TestHUDExecBadgesBrowser`) verifies in both Dark & Light themes:
     - `24×24px` outer cell bounding-box parity (`0.0px` row misalignment) between Agent and Exec badges;
     - `< 1m` jobs hidden, `>= 1m` jobs appear without reload at threshold crossing;
     - stacked `×N` badge click opens `#bgpop`, highlights all matching rows, and scrolls first match into view;
     - `queued >= 1m` renders dashed SVG ring with `animationName: none`;
     - `Cursor Blink` toggles `steps(1)` and stops under `prefers-reduced-motion: reduce`;
     - zero console/page errors; side-by-side visual screenshot comparison against mockup v5 (`recessed-cell` + `cursor-blink`).
   - Run `GOOS=windows go vet ./...` and verify zero new file-I/O regressions.
