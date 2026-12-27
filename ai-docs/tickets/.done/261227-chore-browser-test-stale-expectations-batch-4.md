---
title: "대시보드 브라우저 테스트: 예전 기준과 부족한 환경 바로잡기 (네 번째 묶음)"
blocked-by: 261227-chore-browser-test-stale-expectations-batch-3
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: the first batch; brings the fixture pattern and the logging of failed request URLs used here
  261227-chore-browser-test-stale-expectations-batch-3: prerequisite; shares board_frame_lazy_browser_test.go, board_snap_deck_browser_test.go, and companion_settings_browser_test.go and establishes the frameUnband and desktopShell stub patterns used here
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem until they are repaired
  261227-research-browser-red-leftovers: owns the reds of this shard whose cause is still open
  261213-chore-wire-pure-node-dashboard-tests-into-verify: Phase 1 G1/G2 make the same repairs to testdata/harness-switch-env.cjs (TestCompanionChoiceContracts) and frontend-viewport-first-switch.test.js (TestFrontendViewportFirstSwitchContracts), and Phase 3 later retires both Go wrappers
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: b277151581318d11
sage-review-design-reviewed: b277151581318d11
promoted: 2026-12-27
completed: 2026-12-27
---

# Repair stale browser tests and fixture gaps, fourth batch

## Background

Shard 3 of the browser lane had 45 reds, and one more test in `internal/mcp` and one in
`internal/wswhiteboard` were red. Read-only diagnoses found that 23 of these 47 are faults of the
tests, still need a repair and belong here: the product changed on purpose, or the test's setup
lacks a service or a function that the page now uses. The evidence, with a line and a commit for
each test, is in `ai-docs/ref/261227-browser-red-diagnosis-shard3.md` (code read at `dfc3d3edc3`,
logs from `a05b23ceec`). One test of shard 2 is added, because no ticket took it:
`TestComposerExecJobsRetryBrowser` (`ai-docs/ref/261227-browser-red-diagnosis-shard2.md`, Part B);
the third batch names another owner, but that ticket (`261227-bug-exec-chips-missing-in-badge-strip`,
now `.done`) landed without touching `testdata/composer-bang.test.cjs`. Static grounding against
HEAD `5924aec594` verified all 24 test declarations (22 under `agents-plugin-tool/internal/wsdashboard/`
— all in `package wsdashboard`, none in `wsdashboard_test` — 1 under `internal/mcp/`, and 1 under
`internal/wswhiteboard/`), confirmed all 24 fixture gaps and stale expectations remain unfixed on
HEAD, confirmed all 10 cited introducing commits are ancestors of HEAD, and confirmed that batch 3
does not add shared `frameUnband`/`desktopShell` stubs for these three tests (each has its own
extract list or `buildBootstrapScript`), though both batches edit disjoint functions in shared
`board_frame_lazy_browser_test.go`, `board_snap_deck_browser_test.go`, and
`companion_settings_browser_test.go`. Nothing was rerun, so each repair below is a proposal that
this ticket verifies.

## Decisions

- (8635), (8636) and (8637) of `261227-chore-browser-test-stale-expectations-and-fixtures` apply
  here too: only tests and fixtures change, and a further failure that looks like a product fault
  is reported and stays red; the daemon configuration comes from `workflowModeTestBackend`
  (`config_workflow_mode_test.go:72`); a test that fails on an unexpected HTTP status logs the URL.
- (8703) This batch starts after the third one has landed. Rejected: run both at the same time,
  because both batches edit shared test files (`board_frame_lazy_browser_test.go`,
  `board_snap_deck_browser_test.go`, `companion_settings_browser_test.go`) and apply the same
  `frameUnband`/`desktopShell` stub patterns (note: grounding confirmed each of the three tests
  here has its own extract list or `buildBootstrapScript` rather than inheriting a shared stub
  from batch 3).
- (8704) `TestViewedPerformanceBrowser` counts work, not time, and two of its limits are older than
  the rolling history. A panel resize may take at most one frame and still no capture. For the
  initial load the test holds the measuring clock still, and the limit is then the resulting
  count, at most 3. If the count is higher with a still clock, the limit does not change and the
  test goes to `261227-research-browser-red-leftovers`. Rejected: raise the limits to the numbers
  seen on each host, because the test would then no longer notice extra work.
- Compatibility tier: **T0** against `v0.56.2` (test files and browser test fixtures only; no
  production code, MCP, HTTP, or store changes).

## Constraints

- No new raw waits; conditions only (`ai-docs/manuals/testing.md`,
  `ai-docs/manuals/frontend-authoring.md`). Headless browsers only on the Home Mac.
- Run the listed tests by name (`-tags browser -run '^(...)$'` with `WS_PLAYWRIGHT_MODULE` and
  `PLAYWRIGHT_BROWSERS_PATH` set, per package), never an unfiltered browser shard.
- Do not mutate shared `startCompanionVrmBrowserFixture` (`companion_vrm_studio_browser_test.go:36-157`)
  when binding locks for `TestCompanionVrmSpeechBrowser` and `TestCompanionVrmPhase2StudioBrowser`;
  bind the lock service per test.
- Most of these tests stopped at their first check. A repair can uncover a second failure; per
  `(8635)`, report newly uncovered product faults with evidence and leave them red.
- The conversation and board scroll code does not change here (conversation scroll is frozen by
  `(2038)=a`).
- If `261213-chore-wire-pure-node-dashboard-tests-into-verify` lands before this ticket and
  already updates `testdata/harness-switch-env.cjs:11` or `frontend-viewport-first-switch.test.js`
  (or retires the `TestCompanionChoiceContracts` / `frontend_node_suites_test.go` Go wrappers in
  Phase 3), do not revert or duplicate its changes; verify the underlying Node suite(s) directly
  under `npm run test:node` (in `agents-plugin-tool/frontend` / Node suite runner) instead of
  expecting a Go `--- PASS` for a retired wrapper.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- ca9d7ff29a (2026-12-27, commit): "Added HTTP >= 400 URL logging in daemon-guide-steps.browser.cjs per decision (8637), matching daemon-guide-intro.browser.cjs." — bearing: supports
- 3da7c87ab4 (2026-12-27, commit): "46 of 204 browser tests of shard 2 were red. Two read-only diagnoses put 33 on stale tests or fixture gaps (batch 3), two causes were measured in a browser." — bearing: supports
- 51d978aa47 (2026-12-15, commit): "Surgical fixture-only repair under 261215-refactor-browser-playwright-helper-and-fail-loud; load layout scheduler in viewed performance fixture." — bearing: supports
- 261215-refactor-browser-playwright-helper-and-fail-loud (2026-12-15, Result): "TestViewedPerformanceBrowser recorded 3 captures and 1 resize frame; both budgets remained enforced pending a separate follow-up (now superseded by (8704) for those two limits)." — bearing: constrains
- a30520538e (2026-12-15, commit): "Keep WS_ALLOW_PLAYWRIGHT_SKIP alongside WS_PLAYWRIGHT_MODULE in internal/mcp/dashboard_history_waterfall_browser_test.go init() and internal/wsdashboard/fixture_env_test.go." — bearing: supports
- 1d588d2c8f (2026-12-22, commit): "fix(companion): hand legacy packs to the default conductor on one reused bridge frame." — bearing: supports
- 261216-feat-daemon-whiteboard-json-search-api (2026-12-16, Decisions): "(5008) Command palette searches through GET /s/<rid>/board/search with zero bulk /topic reads on open (landed in 7b0772df61)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 24 test repairs across Go browser/node test files and paired testdata/*.cjs / .js under agents-plugin-tool/internal/wsdashboard/, internal/mcp/, and internal/wswhiteboard/ |
| scope.surface | internal | test files and browser test fixtures only per (8635); zero production code or external surface changes |
| scope.new_public_symbol | no | test-only repairs; all 22 wsdashboard Go test files are in package wsdashboard |
| scope.new_type_contract | no | T0 test-only repairs |
| scope.test_surface | existing | 24 existing Go tests (12 Phase 1 + 12 Phase 2: 22 in internal/wsdashboard, 1 in internal/mcp, 1 in internal/wswhiteboard) and paired testdata scripts |
| complexity.reuse_points | confirmed | seedPostCutoverFloor index_test.go:476-481; workflowModeTestBackend config_workflow_mode_test.go:72; SetCompanionBrain companion_brain_route.go:301; readAssetSource testdata/asset-source.cjs:5-126; bindTestAlertHistory alert_history_test.go:24; SetLockService lock_wake_route.go:25; SetExecJobs exec_hud.go:91; ticketmap-dock.browser.cjs:201-207 |
| complexity.side_effect_risk | low | test and fixture edits only; (8635) forbids product edits and (2038)=a keeps conversation scroll code untouched |
| risk.correctness | moderate | 24 test repairs are unverified until run; fixing a fixture gap or stale expectation can uncover a second failure or real product fault, and TestViewedPerformanceBrowser requires measuring with a still clock under (8704) |
| risk.fit | low | blocked-by batch 3 per (8703) so shared Go files land sequentially; disjoint test functions from batches 1-3; idempotent overlap with 261213 on harness-switch-env.cjs:11 noted |
| risk.test | low | every listed test is verified by targeted -tags browser -run '^(...)$' per package with explicit non-skip pass and condition-based waits only |
| risk.security_or_contract | low | T0; no production, auth, MCP, or persistent store changes |

## Phases

### Phase 1: Fixture gaps

Paths are under `agents-plugin-tool/internal/wsdashboard/` (all files are `package wsdashboard`).
The details are in Part A and Part B of `ai-docs/ref/261227-browser-red-diagnosis-shard3.md`.

| Tests | Repair |
|---|---|
| `TestConvUXRestyleLivePolishBrowser` (`conv_ux_restyle_live_polish_browser_test.go:43-148`), `TestRailHorizontalScrollBrowser` (`rail_horizontal_scroll_browser_test.go:33-168`) | Call `seedPostCutoverFloor` (`index_test.go:476-481`); the daemon refuses to start (`:129-135`, `:129-141`) because a holder has no agent record. Neither reached its real checks yet |
| `TestGitPageBrowser` (`gitpage_browser_test.go:82-203`), `TestLocksDeclaredLanesBrowser` (`locks_timeline_browser_test.go:363-504`), `TestBgExecMonitorBrowser` (`bg_exec_monitor_browser_test.go:221-425`) | Bind config (`workflowModeTestBackend`, `config_workflow_mode_test.go:72`). `testdata/gitpage.browser.cjs:140` already logs URLs on HTTP >= 400; for the last two (`testdata/locks-declared-lanes.browser.cjs`, `testdata/bg-exec-monitor.browser.cjs`), add response-status URL logging per `(8637)` for the 500 answers first |
| `TestCompanionVrmSpeechBrowser` (`companion_vrm_speech_browser_test.go:21-51`), `TestCompanionVrmPhase2StudioBrowser` (`companion_vrm_studio_browser_test.go:167-187`), `TestCompanionEmptyStateBrowser` (`companion_settings_browser_test.go:110-181`) | Bind the lock service (`SetLockService`, `lock_wake_route.go:25`) per test; leave shared `startCompanionVrmBrowserFixture` (`companion_vrm_studio_browser_test.go:36-157`) unchanged (`EmptyState` already binds alerts `:163` and `SetCompanionBrain` `:166-168`). For `VrmPhase2Studio` (`testdata/companion-vrm-phase2-studio.browser.cjs`), add response-status URL logging per `(8637)` for the 503 first |
| `TestCompanionSettingsVrmAndThemeBrowser` (`companion_settings_browser_test.go:52-101`) | Bind the lock service (`SetLockService`) and a Companion Brain callback (`SetCompanionBrain`, `companion_brain_route.go:301`); `Config` (`:91`) and alerts (`:93`) are already bound |
| `TestOverlayBrokerBrowser` (`overlay_broker_browser_test.go:21-77`) | Bind locks and alerts at `:38` (note: `:25` fixture helper is shared with `TestOverlayBrokerPairedBrowser` at `:23`, which `261227-research-browser-red-leftovers` tracks as load-sensitive — either bind only when `!paired`, or if bound for both, also run `TestOverlayBrokerPairedBrowser` once and record the result) |
| `TestWorkpanelBrowser` (`workpanel_browser_test.go:96-183`) | Bind config, locks, alerts, and an exec service via `SetExecJobs` (`exec_hud.go:91`) that also implements `ExecChangesService` (`exec_hud_changes.go`, e.g., `changesService`/`changesBrowserSvc`), and register the session with `Hosted: true` (required by `handleExec` in `exec_hud.go` so `/exec/*` routes do not 404; `startPageFixture` leaves `Hosted` false while `startComposerFixture` sets it). `testdata/workpanel.browser.cjs:92` already logs URLs on HTTP >= 400 |
| `TestCompanionChoiceContracts` (`companion_choice_browser_test.go:20-28`) | Load `dashboard-lead-permissions.js` in `testdata/harness-switch-env.cjs:11` with `readAssetSource` (`testdata/asset-source.cjs:99`, already imported at `:8`), which joins `dashboard-lead-permissions-ui.js` (`leadModelEntries` `:220`, `permSeg` `:36`, split in `0d3fbfedaa`; verify if `261213` already landed it) |

### Result (54a7d4716b) - 2026-12-27

- **Commits:** `7231126ddb` (7 fixture-gap tests), `54a7d4716b` (4 Companion fixture-gap tests); `TestCompanionChoiceContracts` was already fixed on base by `7634821364` (no edit needed). Test/fixture-only (T0; zero production code edits).
- **Verification (headless `-tags browser`, `WS_REQUIRE_FRONTEND_BUILD=1`, canonicalized `TMPDIR`/`HOME`, no XDG isolation on `internal/wsdashboard`, Home Mac Playwright env):** **12/12 PASS, 0 SKIP** (`TestConvUXRestyleLivePolishBrowser`, `TestRailHorizontalScrollBrowser`, `TestGitPageBrowser`, `TestLocksDeclaredLanesBrowser`, `TestBgExecMonitorBrowser`, `TestCompanionVrmSpeechBrowser`, `TestCompanionVrmPhase2StudioBrowser`, `TestCompanionEmptyStateBrowser`, `TestCompanionSettingsVrmAndThemeBrowser`, `TestOverlayBrokerBrowser`, `TestWorkpanelBrowser`, `TestCompanionChoiceContracts` [16 + 22 subtests]).
- **Second failures & decisions:**
  - `TestConvUXRestyleLivePolishBrowser`: `60a5df9f1f` moved the whiteboard-only hold hint from the toggle `title` to its `aria-describedby` node; assertion updated to match.
  - `TestOverlayBrokerBrowser`: `ac512ac563` double-buffers diagram replacements; script waits for the promoted `e2` frame. Lock and alert services are bound only when `!paired`, leaving `TestOverlayBrokerPairedBrowser` untouched.
  - `TestWorkpanelBrowser`: `Hosted: true` registration causes reads of composer-exec, user-commands, cron, and `/agents`; all bound in the Go fixture rather than ignoring responses.
  - Companion tests: reused existing `bindCompanionStateMachineLockService` per test, leaving shared `startCompanionVrmBrowserFixture` untouched. Added HTTP >= 400 URL logging per `(8637)` in `testdata/locks-declared-lanes.browser.cjs`, `testdata/bg-exec-monitor.browser.cjs`, and `testdata/companion-vrm-phase2-studio.browser.cjs`.
- **Allow-list:** `agents-plugin-tool/scripts/browser-allow-list.txt` (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`) landed after base `96b0acdeb5`; allow-list removal is a no-op here and handled by Main at `develop` integration.

### Phase 2: Stale expectations

Paths are under `agents-plugin-tool/internal/wsdashboard/` unless noted otherwise.

| Tests | Repair |
|---|---|
| `TestBoardFramesMountPaced` (`board_frame_lazy_browser_test.go:411-440`) | Add `frameUnband` (`assets/dashboard-frames.js:248-252`, `684dc15936`) to the extracted function list at `:416` |
| `TestFrontendViewportFirstSwitchContracts` (`frontend_node_suites_test.go:23-28`, `frontend-viewport-first-switch.test.js`) | Add `frameOwnNear` (`assets/dashboard-frames.js:243-247`, `684dc15936`) to the extracted function list at `:124`, and supply the `mkFrame` (`:97-101`) `tagName`/`hasAttribute` and `ctx` (`:102-121`) `NEAR` bindings that `frameOwnNear` reads |
| `TestBoardSnapDeckP4Browser` (`board_snap_deck_browser_test.go:67-73`, `testdata/board-snap-deck-p4.browser.cjs:236`), `TestBoardOverviewTranslucentOverlayBrowser` (`overview_shortcut_browser_test.go:39-41`, `testdata/overview-translucent-overlay.browser.cjs:88`) | Stub `desktopShell` as `false` in each test's `buildBootstrapScript` (following the `board-export-handoff.test.cjs:289` / batch-3 pattern; confirm the introducing commit `7b895d479a`/`f43f9a7dc2`). No real check of `TranslucentOverlay` has run yet (`testdata/overview-translucent-overlay.browser.cjs:314`) |
| `TestPanelRecapHeadBrowser` (`panel_recap_head_browser_test.go:22-84`, `testdata/panel-recap-head.browser.cjs:54-61,82`) | Expect a 2-line clamp and matching height (`../wswhiteboard/assets/page-stream.css:23`, `line-clamp: 2`, `max-height: 2.9em`); the recap moved into the topic head in `dbec4b403f` |
| `TestTicketMapBrowser` (`ticketmap_browser_test.go:148-151`, `testdata/ticketmap.browser.cjs:289-306`) | `/` opens the global command popup since `5fe702084a`; repair `:289-292` following the Dock pattern (`testdata/ticketmap-dock.browser.cjs:201-207`: wait `#cq-modal`, close command popup, click `#tmq`) so search steps `:293-306` still focus `#tmq` |
| `TestWrefProductionBrowser` (`wref_browser_test.go:25-103`, `testdata/wref-browser.cjs:92,115-117`) | Open the folded `details.system-run` containing `#e200` before the click (inferred cause from `0cbc03abad`; confirm on run) |
| `TestCompanionStateMachineStudioBrowser` (`companion_state_machine_studio_browser_test.go:35-69`, `testdata/companion-state-machine-studio.browser.cjs:134-136`) | Use a condition-based wait for `data-state-machine === "active"` at `:136` (the host can briefly report `loading` at `dashboard-companion-state-machine-host.js:117` before `active` at `lifecycle.js:391`, default conductor from `e65bd7dd03`) and correct the comment at `:134` |
| `TestComposerExecSharedModelHistoryBrowser` (`composer_exec_browser_test.go:23-25`, `testdata/composer-bang.test.cjs:554-555`), `TestComposerExecJobsRetryBrowser` (`composer_exec_browser_test.go:19-21`, `testdata/composer-bang.test.cjs:511-514`) | Add `origin: "user"` to the seeded job rows (`:554-555` `seed` row and `:511-514` job row): owner history keeps only the user's own jobs since `c9b92e07ba` (`frontend/src/exec-hud-model.ts:301-303`) |
| `TestDashboardHistoryWaterfallBrowser` (`internal/mcp/dashboard_history_waterfall_browser_test.go:142`, `internal/mcp/testdata/history-waterfall.browser.cjs:7-9,35,55,413-427`) | The palette searches through `/board/search` since `7b0772df61` (`frontend/src/lib/command-modal-adapters.ts:259-267`, `(5008)`): extend both the request filter at `:35` to record `/board/search` and the response-body parsing gate in `finish` (~`:55`, currently `rec.kind === 'topic'` only), expect zero `/topic` and `/board/topics` reads at `:426`, and check that the `/board/search` response body contains the `long-b` row. Correct `:427` and the comment at `:7-9` too |
| `TestViewedPerformanceBrowser` (`internal/wswhiteboard/viewed_performance_test.go:40-48`, `internal/wswhiteboard/testdata/viewed-performance.cjs:54-68,94-98,110-117`) | Per `(8704)`: for panel resize (`:95`, `:116-117`), allow `raf <= 1` with `reading === 0` (`queueRolling` at `stream-navigation-init.js:106`, `21a71e62cc`); for initial load (`:110`, `MEASURE_BUDGET = 64` `d113374763`, `MEASURE_MS = 4` `a1a40fd7a7` via `measureNow` at `stream-payload.js:87`), hold the measuring clock still in the harness (note: freezing `window.performance.now` globally also affects the 8 ms read budget in `layout-phase.js:7-8,182`; record in the Result which clock was held) and set the initial-load capture limit (`:98`, shared across stages so keep non-initial stages bounded) to the resulting count (at most 3; if > 3 with a still clock, leave the limit unchanged and move the test to `261227-research-browser-red-leftovers`) |

Verification for both phases (run from `agents-plugin-tool/`, with `WS_PLAYWRIGHT_MODULE` and
`PLAYWRIGHT_BROWSERS_PATH` set):

- Each listed test passes by name as an explicit `--- PASS` and not a skip (or stays red only on a
  newly uncovered product fault with evidence recorded in the Result per `(8635)`, or for
  `TestViewedPerformanceBrowser` if the still-clock count exceeds 3 per `(8704)`, or passes via
  its direct Node suite under `test:node` if `261213` Phase 3 has already retired the
  `TestCompanionChoiceContracts` / `TestFrontendViewportFirstSwitchContracts` Go wrappers):
  - Phase 1 (`./internal/wsdashboard`, 12 tests):
    `go test -tags browser -run '^(TestConvUXRestyleLivePolishBrowser|TestRailHorizontalScrollBrowser|TestGitPageBrowser|TestLocksDeclaredLanesBrowser|TestBgExecMonitorBrowser|TestCompanionVrmSpeechBrowser|TestCompanionVrmPhase2StudioBrowser|TestCompanionEmptyStateBrowser|TestCompanionSettingsVrmAndThemeBrowser|TestOverlayBrokerBrowser|TestWorkpanelBrowser|TestCompanionChoiceContracts)$' ./internal/wsdashboard`
    (plus `TestOverlayBrokerPairedBrowser` if the shared `:25` helper was modified for both)
  - Phase 2 (`./internal/wsdashboard`, 10 tests):
    `go test -tags browser -run '^(TestBoardFramesMountPaced|TestFrontendViewportFirstSwitchContracts|TestBoardSnapDeckP4Browser|TestBoardOverviewTranslucentOverlayBrowser|TestPanelRecapHeadBrowser|TestTicketMapBrowser|TestWrefProductionBrowser|TestCompanionStateMachineStudioBrowser|TestComposerExecSharedModelHistoryBrowser|TestComposerExecJobsRetryBrowser)$' ./internal/wsdashboard`
  - Phase 2 (`./internal/mcp`, 1 test):
    `go test -tags browser -run '^TestDashboardHistoryWaterfallBrowser$' ./internal/mcp`
  - Phase 2 (`./internal/wswhiteboard`, 1 test):
    `go test -tags browser -run '^TestViewedPerformanceBrowser$' ./internal/wswhiteboard`
- For every changed expectation the Result names the commit that changed the product on purpose.
- If the browser lane's allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`,
  currently in `ready/`) has landed, remove the entries of the repaired tests and move any test
  that stays red to its owning ticket (otherwise note in the Result that the allow-list has not
  landed yet).

### Result (73fc0aaded) - 2026-12-27

- **Commits:** `ea76fa4d05`, `8f0198e12f`, `d78af47afb`, `73fc0aaded` (test/fixture/ratchet-only, T0; zero production code edits).
- **Per-test verification (headless `-tags browser`, Home Mac Playwright env):** **11/12 PASS, 1/12 FAIL (product fault left red per `(8635)`), 0 SKIP**:
  - `internal/wsdashboard` (9/10 PASS, 1/10 FAIL, 0 SKIP):
    - `TestBoardFramesMountPaced` **PASS** — product commit `684dc15936` (`frameUnband`).
    - `TestFrontendViewportFirstSwitchContracts` **PASS** (21/21) — product commit `684dc15936` (`frameOwnNear`; `wbHistory.watch` returns `{unwatch}`).
    - `TestBoardSnapDeckP4Browser` **PASS** — product commits `7b895d479a` (`desktopShell`/`remountMockupFrame`/`forceResyncBoard`), `9a7131ae84` (`routerFrame`/`routerFrameHeights`), `c2c4646a9f` (1.5-viewport pixel band + 0.5 hysteresis), plus adding `navigate(node)` to the fixture `window.wbHistory` stub to mirror `stream-navigation.js`.
    - `TestBoardOverviewTranslucentOverlayBrowser` **PASS** (18/18) — product commit `7b895d479a` (`desktopShell: false`).
    - `TestPanelRecapHeadBrowser` **PASS** — product commit `dbec4b403f` (2-line clamp in topic head).
    - `TestTicketMapBrowser` **PASS** — product commits `5fe702084a` and `9eb3f37f56` (`/` opens global command popup; unbacked mini-chat/user-commands allowlisted as in `ticketmap-dock`).
    - `TestCompanionStateMachineStudioBrowser` **PASS** — product commits `e65bd7dd03` (default conductor active on script-less pack), `ed6ee01227` (Owner `(2621)=c`, `(2622)=a`: `ws-companion-vrm/v1` packs inherit embedded base `stateMachine` at `companion_pack_base_override.go:139-143`, `Inherited: true`), and `1d588d2c8f` (docked stage hands legacy `onEvent` scripts to default conductor at `dashboard-companion-state-machine-lifecycle.js:370-372`). Per lead disposition `(a)`, `:142-195` was rewritten to expect `script="yes"`, `status="active"`, and hidden `[data-sim-action="start-builtin"]`; keeps preset/custom-JSON/sequence dry-run, agent-edit SSE hot-swap (stage fetches edited rev + reports `active`; Studio simulator still asserts `sm_studio_v2`), hostile-script watchdog, and theme checks; removes unreachable `Start from built-in` PUT step and unused `nextValidation`/`waitScenario` helpers, burning down `agents-plugin-tool/internal/frontendcontract/testdata/jstestwait-baseline.tsv` from 1413 -> 1411 rows (-2, 0 new baselines).
    - `TestComposerExecSharedModelHistoryBrowser` **PASS** and `TestComposerExecJobsRetryBrowser` **PASS** — product commit `c9b92e07ba` (`origin: "user"` required for owner history).
    - `TestWrefProductionBrowser` **FAIL (left red per `(8635)`)** — product commit `0cbc03abad` folded `details.system-run` holding `#e200`; opening it in `testdata/wref-browser.cjs:92-96` made all 5 `open/*` surfaces pass and uncovered a real product fault on `closed/board/item-42/click`: after `/s/wrefclosed/closed?from=30` loads, `effectJump` (`assets/dashboard-conv-navigation-history.js:193-210`) hydrates `section#topic-706c616e` (`data-wb-offwindow`, 7033 chars) and calls `wbHistory.loadTarget` (`:210`) -> `materialize` -> `kept.apply()` (`wswhiteboard/assets/stream-navigation.js:46`) -> `handle.end` -> `BoardViewport.commitUpdate` -> `publish` -> `virtualReconcile` -> `virtualCollapse`, detaching `.topic-stream` (`inert`, 1564 chars) before `find(h, id)` at `:47` runs, so `exact=false` lands focus on `SECTION#topic-706c616e.topic.closed` instead of `div#item-42.srow.wb-hitem`. Unlike `boardJump` (`assets/dashboard-frames-nav.js:38-40, 113-129`; `1477bdcac9`), `effectJump` holds neither `BoardViewport.beginUpdate` nor `virtualHoldTarget`. Later closed/lazy/missing/session/provenance/visual sub-cases did not run past this failure. Needs a dedicated production fix ticket (no current owner in `ready/`/`todo/`/`idea/`).
  - `internal/mcp` (1/1 PASS, 0 SKIP):
    - `TestDashboardHistoryWaterfallBrowser` **PASS** — product commit `7b0772df61` (decision `(5008)`: palette searches `GET /s/<rid>/board/search` with zero `/topic` and `/board/topics` reads; verifies `long-b` hit in search body).
  - `internal/wswhiteboard` (1/1 PASS, 0 SKIP):
    - `TestViewedPerformanceBrowser` **PASS** (5/5 runs) — product commits `21a71e62cc` (panel resize `queueRolling` allows `raf <= 1` with `reading === 0`), `d113374763` (`MEASURE_BUDGET = 64`), and `a1a40fd7a7` (`MEASURE_MS = 4`). Per `(8704)`: clock held = **`measureNow` only** (`stream-payload.js:87`, instrumented in `viewed-performance.cjs` to return `0` during initial load and released immediately after; `window.performance.now` and `layout-phase.js:8,182` 8 ms read budget were NOT frozen). Settled counts across 5 runs (captures / rAF / RO): initial load `3 / 8 / 100` (initial-load limit set to `3`, within `<= 3` cap), viewport resize `1 / 4 / 100` (limit stays `2`), late frame height `1 / 5 / 2` (limit stays `2`), panel resize `0 / 1 / 1` (`reading === 0 && raf <= 1`).
- **Final HEAD (`73fc0aaded`) integrated verification:**
  - `TestJSTestwaitRatchet` (`./internal/frontendcontract`): **PASS** (1411 frozen rows, -2 burndown, 0 new baselines).
  - `TestTestwaitRatchet` (`./internal/wstestutil`): **PASS** (977 legacy exceptions, 0 new).
  - `TestWindowsTestStaticGuards` (`./internal/wstestutil`): **PASS**.
  - `go vet` and `GOOS=windows go vet` (default and `-tags browser` on `./internal/wsdashboard`, `./internal/mcp`, `./internal/wswhiteboard`, `./internal/frontendcontract`): **PASS**.
  - `go test -tags browser -c` (`./internal/wsdashboard`, `./internal/mcp`, `./internal/wswhiteboard`): **PASS**.
- **Review:** Full 4-lens `:large` review (`correctness`, `fit`, `test`, `performance`) over `96b0acdeb5..73fc0aaded` — all 4 **CLEAN** (0 Critical, 0 Important; minor notes recorded in findings; clean receipts recorded).
- **Allow-list:** `agents-plugin-tool/scripts/browser-allow-list.txt` (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`) landed after base `96b0acdeb5`; Main handles allow-list parity at `develop` integration (removing the 23 passing tests and re-homing `TestWrefProductionBrowser` to its `effectJump` product-bug ticket).
