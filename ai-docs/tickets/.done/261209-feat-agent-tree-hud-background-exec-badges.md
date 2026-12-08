---
title: "에이전트 트리 뱃지 HUD에 소유 백그라운드 실행(exec) 자식 뱃지 표시"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7f462da18953ae2c
sage-review-completeness-reviewed: 7f462da18953ae2c
completed: 2026-12-09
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
  - any other non-empty `tool` value (a future hosted exec tool) falls back to `shell`, so it stays visible rather than vanishing.
  Group qualifying jobs by `(ownerReplyOrLeadID, kind)` and render one stacked child badge per non-empty group. Groups with `count >= 2` render a compact `×N` badge at `right: -2px; bottom: -2px` with a flat surface-matched cutout halo mirroring `.hud-tier-insignia`. A job counts as queued only when `lock_state === "queued"`; every other non-terminal job (any `state` without `lock_state`, and `lock_state` `syncing`, `running`, `fetching`, or any future value such as wave 2b's `held`) counts as running. In a mixed group containing both running and queued jobs, the running visual treatment takes precedence over queued.
  - Rejected: one badge per individual exec job (clutters the tree during bursts) or hiding counts.
- **Queued `>= 1m` visibility (`(2991)=a`):** Inspect `lock_state` before generic `state` (since queued hosted lock wrappers report `state: "running"` with `lock_state: "queued"`, `execjob/hosted_lock_hud.go:8`). A group whose qualifying jobs are all `queued` renders with a crisp `24×24` SVG dashed ring (`rx="6.25"`, `stroke-dasharray: 2.5 2.5`) and no running animation.
  - Rejected: omitting queued jobs from the tree.
- **Visual grammar & 1:1 grid alignment (`(2997)=a`, `(2998)=b`, mockup v5 `bf17a117c4`):**
  - Approved visual reference: `ai-docs/assets/mockups/261208/agent-tree-exec-badges/index.html` (and sibling `styles.css`, `badges.css`, `app.js` at `bf17a117c4`) configured with **`data-surface="recessed-cell"`** (**Recessed Flat Cell**) and **`data-anim="cursor-blink"`** (**Cursor Blink**; ai-docs/assets/mockups/261208/agent-tree-exec-badges/index.html#L2). Note that `recessed-cell` overrides the mockup HTML's initial `tonal-match` default per owner answer `(2998)=b`.
  - Outer footprint MUST match the real Agent `.hud-node` cell (`24×24px`, `border-radius: 7px`, `box-shadow: none`, `border-width: 0px`, `dashboard-composer.css:113`) so tree rows and SVG connectors align with `0.0px` vertical jitter. Shrink only the internal SVG glyph (`14×14px`, ~55–62% optical mass).
  - Running animation uses **`Cursor Blink`** (`steps(1)` discrete binary toggle on the internal cursor/bar/dot element only; zero glow, zero spinner, zero `breathe` fade; static on `queued`, paused when page is hidden, and disabled under `prefers-reduced-motion: reduce` / `dashboard-motion.css:22,28`).
  - Rejected: smaller outer satellite shapes/medals (v3/v4 caused jagged tree spacing and 3D medal feel), rotating ring/spinner (v1), `breathe` opacity fade (v3/v4), `Flat Tonal Match`, `Ghost on Grid`, `Pixel March`, `Chevron Tick`, `Steady Pip`.
- **Click-to-open & multi-row highlight (`(2988)=a`):** Clicking any exec child badge opens the existing bottom-right subtree popup (`#bgpop` in `dashboard-bg-exec-monitor.js`), selects the primary matching job (running-first, newest-first) for output-tail viewing, highlights EVERY `.bgp-row` belonging to that `(owner, kind)` group, and scrolls the first matching row into view. Clearing or switching selection removes stale group highlights.
  - Rejected: opening a separate new popover or highlighting only a single row when a stacked `×N` badge is clicked.
- **Group-jump entry point (technical, `(2999)`):** Extend the existing `window.wsBgExecJump(id, anchorEl)` with an optional third argument `groupIds` (array of exec ids) rather than adding a second global; `id` stays the primary job, and existing single-id callers (`[data-bg-exec-jump]` delegation) keep their behavior unchanged. The group-highlight set rides the same `bgPendingSel` path, so a closed popup highlights the group once its first list read lands.
  - Rejected: a new `window.wsBgExecJumpGroup(ids, primaryId, anchorEl)` global - duplicates the open/pending-selection logic in a file already near the 40,960 B cap.
- **Exact identity matching & queue-age timestamp (technical):**
  - Match exec `owner_id` against the agent node's reply/session identity (`node.replyId` for agent nodes and the page's own lead reply id for lead-owned jobs; never assume HUD registry key `node.id` equals `owner_id`, `pageview_hud.go:265`, `dashboard-hud.js:116,151,580`).
  - The real HUD has no lead node (`hud.lead` is only a label; `.hud-roots` holds the lead's child agents, `dashboard-hud.js:630-641`). Lead-owned groups render as leading siblings inside `.hud-roots`, as in the mockup (`app.js:221`). With zero subagents the island stays hidden and lead-only jobs show only on `#bgbadge`; this is accepted.
  - A group whose owner has no rendered HUD node (tier-overflow `+N`, a folded root, an unexpanded linked session) is dropped from the tree, as in the mockup (`groupsOf` runs only for rendered nodes); `#bgbadge` remains the full view. No ancestor re-parenting.
  - Enrich `execJobView` (`exec_hud.go:104`) with an optional additive `enqueued_at` (`int64`, epoch ms, `omitempty`) populated purely from the daemon's in-memory lock projection details (`Details.EnqueuedAt`, the same source `lock_view.go:205-223` reads) with zero extra disk I/O and no lock-root snapshot: one cached map lookup per locked job, nothing for unlocked jobs. Frontend falls back to `started_at` when `enqueued_at` is absent. Use `enqueued_at || started_at` for queued-job age and `started_at` for running-job age. Hosted locked jobs stamp `started_at` at holder spawn, before lock admission (`execjob/hosted_launch.go` `j.row.StartedAt`), so a locked job's running age includes its queue wait; that is accepted (the threshold measures time since the command was issued).
- **Closed-popup lightweight list refresh & 1-minute boundary scheduling (technical):**
  - Keep `GET /s/<reply-id>/exec/bg/jobs` fresh when the Agent Tree HUD is visible by reacting to existing `event: execjobs` SSE invalidations (`sse.go:923`) without polling on a fixed loop and without issuing any output-tail requests while `#bgpop` is closed.
  - Route the wake through `bgExecWake` in `dashboard-bg-exec-monitor.js` (today it returns early while the popup is closed, `:332-336`), not through `dashboard-stream.js` (`onExecJobs`, `:1180-1184`, already over the size cap). Keep one shared list fetch: while `#bgpop` is open, `bgExecFetchList` (`:344-421`) feeds the badge controller too, so the popup and the HUD never each GET on the same revision. The closed-popup read may be skipped when the rail's `data-bg-exec` count (`dashboard-composer-status.js:89-92`) is 0.
  - Visibility gate: use the frame-aware `pageHidden()` signal (`docHidden() || shHidden`) and the `ws-page-visibility` event (`dashboard-bg-exec-monitor.js:33,187-200`, `dashboard-board.js:11`), never `document.hidden` alone. Cached session iframes the shell hides keep `document.hidden === false`, and `execRev` is daemon-wide (`daemon_runtime.go:186`, `sse.go:920-923`), so a `document.hidden` gate would make every cached hidden frame GET on each bump. A hidden page marks the list dirty and reads once on becoming visible.
  - When cached jobs include any non-terminal job with age `< 60,000 ms`, schedule a single precision client-side timeout for the earliest `60,000 ms` crossing (canceled when the page is hidden per `pageHidden()`, unmounted, or empty) so badges appear right at `1m` without server polling.
  - Revise `testdata/bg-exec-monitor.browser.cjs:103,331` to assert zero output-tail reads while `#bgpop` is closed, bounded SSE-triggered list refreshes (zero periodic polling when idle), and zero `bg/jobs` reads from a hidden cached session iframe.
  - Supersedes 97d6e41e2 (zero `/exec/bg/jobs` reads while closed): HUD badges need the list while `#bgpop` is closed; output-tail reads stay zero while closed. Update the module header comment (`dashboard-bg-exec-monitor.js:3-4`) to the new contract.
- **Compatibility tier:** **T0 transparent.** UI-only plus one optional additive `enqueued_at` (`omitempty`) JSON field on `GET /s/<rid>/exec/bg/jobs`. Old binaries ignore unknown JSON fields and old frontends are unaffected; new frontend gracefully falls back to `started_at` if connected to an older payload.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)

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
- **Performance (`performance.md`):** Zero new file I/O on hot paths; zero fixed-interval HTTP polling; cancel boundary timers when `pageHidden()` turns true (not `document.hidden` alone; see the closed-popup refresh decision) or the session resets (`hudReset()`); keep connector redraws coalesced through existing `hudDrawConnectors()` scheduling.
- **Verification discipline:** Strip all `WS_*` environment variables when running Go tests (re-adding only Playwright env vars for Chromium browser tests); preserve LF-only line endings; zero new `time.Sleep`/`time.After`.

## Prior Art

- Approved interactive mockup v5: `ai-docs/assets/mockups/261208/agent-tree-exec-badges/` (`index.html`, `styles.css`, `badges.css`, `app.js` @ `bf17a117c4`).
- Agent Tree HUD reconciliation & connectors: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js:75-288`, `:521-656` and `dashboard-composer.css:99-245`.
- Subtree background exec endpoint & popup: `agents-plugin-tool/internal/wsdashboard/exec_hud.go:69-288` and `assets/dashboard-bg-exec-monitor.js:108-560`, `:936-970`.
- Supplemental i18n overlay pattern: `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json`.

## Prior Decisions

- bf17a117c4 (2026-12-09, commit): "Owner v5 redesign built by agy.large: match real dashboard-composer.css 24x24px borderless flat Material tonal Agent badge cell grid" — bearing: supports
- 9478f6362 (2026-12-09, commit): "Anchored stacked xN counter at right:-2px bottom:-2px with a flat cutout halo matching Agent .hud-tier-insignia so stacked cells never widen or shift neighbors." — bearing: constrains
- 67f917917 (2026-12-08, commit): "Keep locksView and history snapshots RAM-only; additive JSON fields preserve version-1 history and legacy API readers." — bearing: constrains
- b5005d5f5 (2026-12-02, commit): "T0 additive browser JSON field: exec_hud.go emits last_output_at; older JS ignores unknown members, new JS falls back to started_at. Hosted storage remains unchanged." — bearing: supports
- 97d6e41e2 (2026-11-24, commit): "Kept #bgbadge + /exec/bg/* strictly separate from the existing composer ! user-exec HUD (.xgroup / /exec/jobs), filtering agent jobs only" — bearing: constrains (its zero-`/exec/bg/jobs`-reads-while-closed clause is superseded by this ticket's closed-popup refresh decision; the `/exec/bg/*` vs `/exec/jobs` separation stands)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/hud-exec-badges.ts, agents-plugin-tool/internal/wsdashboard/exec_hud.go, dashboard HUD/popup assets and new browser tests |
| scope.surface | cross-module | frontend, wsdashboard and wsi18n; additive HTTP job-list JSON field |
| scope.new_public_symbol | yes | optional `groupIds` third argument on window.wsBgExecJump (assets/dashboard-bg-exec-monitor.js#L936) |
| scope.new_type_contract | yes | optional enqueued_at epoch-ms field on execJobView (agents-plugin-tool/internal/wsdashboard/exec_hud.go#L104-L135) |
| scope.test_surface | new-files | proposed hud-exec-badges.test.ts, hud_exec_badges_browser_test.go and testdata/hud-exec-badges.browser.cjs |
| complexity.reuse_points | confirmed | execTreeJobViewOf and execJobViewOf read in exec_hud.go#L137-L164; wsBgExecJump in assets/dashboard-bg-exec-monitor.js#L936-L970 |
| complexity.side_effect_risk | moderate | closed-popup list refresh changes request lifecycle and adds visibility-bound timers |
| risk.correctness | high | identity mapping, queued versus running precedence and exact age crossings must agree across snapshots |
| risk.fit | moderate | generated TypeScript controller must integrate with classic HUD reconciliation and popup selection |
| risk.test | high | new Chromium geometry, motion, timing and network assertions span hidden/visible lifecycle |
| risk.security_or_contract | moderate | additive HTTP contract and owner-scoped job data must preserve existing authorization and text rendering |

## Phases

### Phase 1: Pure TypeScript grouping/controller, optional `enqueued_at` enrichment, HUD + `#bgpop` wiring, and visual/Chromium verification

1. **Backend additive enrichment (`exec_hud.go`):**
   - Add optional `EnqueuedAt int64 \`json:"enqueued_at,omitempty"\`` to `execJobView` (`exec_hud.go:104`), populated solely from the daemon's in-memory lock projection details (`Details.EnqueuedAt`) when `lock_state` is present (one cached lookup per locked job; zero new disk/stat operations, no lock-root snapshot). Add unit test coverage in `exec_hud_lock_test.go` verifying additive T0 compatibility and `enqueued_at` presence/fallback.
2. **TypeScript module & unit tests (`agents-plugin-tool/frontend/src/hud-exec-badges.ts` + `hud-exec-badges.test.ts`):**
   - Implement pure grouping, owner-identity resolution (`replyId` / lead session ID), kind normalization (`shell` / `locked` / `ssh`), `>= 60,000 ms` age filtering, mixed running+queued precedence, next-threshold timer calculation, and flat `24×24px` **Recessed Flat Cell** + **Cursor Blink** badge DOM/SVG rendering + tooltip formatting.
   - Add comprehensive Node test-runner unit tests (agents-plugin-tool/frontend/package.json#L9-L12) covering: `59,999 ms` vs `60,000 ms` boundary, `shell`/`run`/`locked`/`ssh` classification plus unknown-`tool` fallback to `shell`, `lock_state === "queued"` as the only queued value (unknown future `lock_state` counts as running), owner `replyId` vs lead mapping, mixed running+queued stack precedence, `×N` formatting, terminal-state removal, `enqueued_at` vs `started_at` fallback, and next-crossing timer calculation.
   - Add tracked generated-asset loader test per `frontend-typescript.md`.
3. **HUD, `#bgpop`, CSS, and supplemental i18n wiring:**
   - Extend (not just hook) the reconcile and connector glue in `dashboard-hud.js` to attach exec child badges beneath each matching owning `.tree-node` inside `.tree-kids`, refresh from the shared SSE-driven subtree job cache (without polling when idle or hidden), and tear down cleanly on `hudReset()`. Port the mockup's `renderTree` pattern (`app.js:207-229`):
     - `hudReconcile` today deletes every trailing child past the agent count except `.hud-folded` and removes `.tree-kids` when an agent has no agent children (`dashboard-hud.js:177-186`); it must keep exec badge slots and create `.tree-kids` when an agent has exec groups but no agent children. Keep index-based placement (`parent.children[i]`) stable so leading lead-owned badges in `.hud-roots` do not mark every agent node as moved and reset ring phases.
     - Connectors draw only `hudEdges` between ids in `hudRegistry` (`:229-254`); register badge edges under `x:<owner>|<kind>` ids so `hudDrawConnectors()` draws them.
     - Guard the delegated mouseover/click/focus handlers (`:533-600`) so `.hud-node.xk` badges do not trigger agent tooltips or the agent click/focus path; badge clicks go to `wsBgExecJump`.
   - Extend `dashboard-bg-exec-monitor.js` (`window.wsBgExecJump(id, anchorEl, groupIds)`, per the group-jump decision) to open `#bgpop`, select the primary job for output-tail viewing, highlight all matching `.bgp-row` elements in the group, scroll the first match into view, and clear group highlights on row switch/close. Update `dashboard-bg-exec-monitor.css` and `dashboard-composer.css` (or a small companion CSS sheet) with **Recessed Flat Cell** tokens, `24×24px` grid parity, `14×14px` symbols, `×N` cutout halo, `24×24` queued dashed ring, and `steps(1)` **Cursor Blink** respecting `prefers-reduced-motion: reduce` and `dashboard-motion.css`.
   - Add all 11 locale strings in `agents-plugin-tool/internal/wsi18n/supplemental/hud_exec_badges.json`.
   - Update `testdata/bg-exec-monitor.browser.cjs` to preserve the zero-output-tail-while-closed guarantee while permitting bounded SSE-driven HUD list refreshes.
4. **Verification & visual parity:**
   - Run `npm run build` and `npm test` under `agents-plugin-tool/frontend/`.
   - Run `go test -count=1 ./internal/wsi18n` and targeted `go test -count=1 ./internal/wsdashboard` tests (including `TestHUDOrgChartBrowser`, `TestHUDTierOverflowBrowser`, `TestBgExecMonitorBrowser`, `TestExecHUD*` (agents-plugin-tool/internal/wsdashboard/exec_hud_lock_test.go#L35), and new `TestHUDExecBadgesBrowser` in `hud_exec_badges_browser_test.go` + `testdata/hud-exec-badges.browser.cjs`).
   - New Chromium acceptance test (`TestHUDExecBadgesBrowser`) verifies in both Dark & Light themes:
     - `24×24px` outer cell bounding-box parity (`0.0px` row misalignment) between Agent and Exec badges;
     - `< 1m` jobs hidden, `>= 1m` jobs appear without reload at threshold crossing, driven by near-boundary fixture timestamps or Playwright clock control (no real 60 s wait, per `testing.md`);
     - zero `bg/jobs` reads from a hidden cached session iframe;
     - lead-owned groups render as leading siblings in `.hud-roots` without resetting agent ring phases;
     - stacked `×N` badge click opens `#bgpop`, highlights all matching rows, and scrolls first match into view;
     - `queued >= 1m` renders dashed SVG ring with `animationName: none`;
     - `Cursor Blink` toggles `steps(1)` and stops under `prefers-reduced-motion: reduce`;
     - zero console/page errors; side-by-side visual screenshot comparison against mockup v5 (`recessed-cell` + `cursor-blink`).
   - Run `GOOS=windows go vet ./...` and verify zero new file-I/O regressions.

### Result (83f370386) - 2026-12-09

Landed on `impl/develop/virus-slot-cried` (`61507cfc7..83f370386`):

- **Backend (346522c05):**
  - `execJobView.EnqueuedAt` (`enqueued_at,omitempty`) is filled from the daemon's cached lock projection: `Projector.CachedEnqueuedAt` via `execjob` `LockEnqueuedAt`. It does no disk I/O and only reads for locked jobs.
  - Unit tests cover presence and omission.
- **Frontend module (5abb0cb3a):** `frontend/src/hud-exec-badges.ts` plus Node tests.
  - Pure grouping, kind and owner resolution, the 60,000 ms threshold, running-first then newest-first ordering, the next-crossing timer controller, and the 24×24 Recessed Flat Cell / Cursor Blink badge and tooltip DOM.
  - Built as the classic `window.WsHudExecBadges` bundle and shipped in the overview script bundle. The readWithWordNav allowlist and the generated-asset tests are updated.
- **HUD glue:**
  - `dashboard-hud.js` reconciles badges by index around agent nodes. Lead groups lead `.hud-roots`. `.tree-kids` is created for exec groups. Badges get registry and connector edges under `x:<owner>|<kind>` ids. The tooltip and click paths are guarded, and `hudReset` tears everything down.
  - `dashboard-bg-exec-monitor.js`: `wsBgExecJump(id, anchor, groupIds)` sets the group highlight (`.bgp-row.is-group`) and scrolls to it.
  - A closed popup reads the list only on an `execjobs` SSE wake, only while the HUD shows agents and the page is visible by `pageHidden()`. It never reads output tails while closed and never polls.
  - The CSS goes in `dashboard-composer.css` / `dashboard-bg-exec-monitor.css`. The 11-locale strings are in `wsi18n/supplemental/hud_exec_badges.json`.
- **Browser acceptance (d264e9a51, 83f370386):** `TestHUDExecBadgesBrowser` + `testdata/hud-exec-badges.browser.cjs`.
  - `bg-exec-monitor.browser.cjs` is revised to the closed-popup contract.
  - The browser test exposed and fixed an init-order crash. The HUD's first projection ran before the monitor had initialized, so `bgXkPull` now guards it and the monitor pulls once at the end of its init.
  - The lite review found that a failed closed-popup read dropped the stale flag. `bgListFailed` now keeps it, and the next visibility change or wake retries; HUD projections never retry. Regression step 10b covers it.

Verification:
- `npm run verify` (frontend): 2828 pass.
- `go test ./internal/wsi18n ./internal/execjob ./internal/wslockview`: ok.
- `go test -timeout 25m ./internal/wsdashboard`: ok (747s; the default 10m timeout is too short for this package).
- Chromium with playwright 1.65.2: `TestHUDExecBadgesBrowser`, `TestBgExecMonitorBrowser`, `TestHUDOrgChartBrowser` and `TestHUDTierOverflowBrowser` pass.
- `GOOS=windows go vet ./...`: clean.
- `generate-package-assets.py`: no diff.
- Every authored file is under 40,960 B and LF-only, with no new `time.Sleep` / `time.After`.
- Captured dark and light `#agisland` screenshots and compared them with the mockup's `recessed-cell` + `cursor-blink` dark and light renders: match. Cell tone, the ×N corner cutout, the dashed queued ring and the connectors agree; the cursor bar's off phase is the blink.

Decisions:
- The near-boundary job is added through the fixture controller at a 58.8 s age at call time, so the crossing does not depend on page-load time.
- The existing hidden-tab step in `bg-exec-monitor.browser.cjs` was already broken on the base. Since ee85400c5 a frame defers to its top window's visibility, so the step now hides the top document too, as a real hidden tab does.
- Review: lite plus performance:medium. Performance was clean. Lite found 1 Important, which is fixed, and the re-review was clean.
