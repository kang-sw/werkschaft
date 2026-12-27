---
title: "대시보드 브라우저 테스트: 예전 기준과 부족한 환경 바로잡기 (두 번째 묶음)"
blocked-by: 261227-chore-browser-test-stale-expectations-and-fixtures
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: prerequisite; the first batch, brings the fixture pattern and the logging of failed request URLs used here
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem until they are repaired
  261227-bug-exec-chips-missing-in-badge-strip: owns TestLocksTimelineBrowser, TestExecHUDReviewBrowser, TestExecHUDChangesBadgesBrowser and TestExecHUDChangesOrderingBrowser
  261227-research-browser-red-leftovers: owns the reds of this shard whose cause is still open
  261213-chore-wire-pure-node-dashboard-tests-into-verify: lists TestDashboardConfirmation as a kept mixed test without a repair, and Phase 1 also plans to update frontend-loaf-phase1.test.js#L452 (Phase 3 retires frontend_node_suites_test.go)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c89dc4f0371139c9
sage-review-completeness-reviewed: c89dc4f0371139c9
promoted: 2026-12-27
completed: 2026-12-27
---

# Repair stale browser tests and fixture gaps, second batch

## Background

Shard 1 of the browser lane had 36 reds. Two read-only diagnoses found that 24 of them are
faults of the tests: the product changed on purpose, or the fixture lacks a service that the
page asks for. The evidence, with a line and a commit for each test, is in
`ai-docs/ref/261227-browser-red-diagnosis-shard1.md` (code read at `c52cfad9ed`). Static
grounding against HEAD `4db59d3f06` confirmed that `a3c83926e1`, `301517e9f0`, and
`c52cfad9ed` are all ancestors of HEAD, no batch-2 test file changed between `c52cfad9ed`
and HEAD, all 25 listed Go test files carry `//go:build browser` on line 1, and every gap
and stale expectation below is still present at HEAD. Phase 1A of the prerequisite first batch
(`4e2f3cc4f8` on `impl/develop/essay-steep-rhyme`, not yet merged into HEAD) established the
fixture patterns reused here (`workflowModeTestBackend`, per-test lock binding on `fx.d` via
`wslockview.New` + `wakeLockService`, `bindGalleryShellServices`, and `page.on('response')`
URL logging for `>= 400`). Nothing was rerun, so each repair below is a proposal that this
ticket verifies.

## Decisions

- (8635), (8636) and (8637) of `261227-chore-browser-test-stale-expectations-and-fixtures`
  apply here too: only tests and fixtures change (plus at most a test-only unexported
  `DaemonOptions.secretNow` wiring seam parallel to `authNow` if needed to avoid a post-start
  race in `TestLoginGateBrowser`, with zero production behavior change), and a further
  failure that looks like a product fault is reported and stays red; the daemon configuration
  comes from `workflowModeTestBackend` (`config_workflow_mode_test.go:72`); a test that fails
  on an unexpected HTTP status logs the URL.
- (8654) This batch starts after the first one has landed, because it uses that batch's
  fixture pattern for the lock service and its URL logging. Settled by the lead as a
  technical item under the Owner's standing low-risk autonomy.
  Rejected: adding these tests to the first ticket, which is already being implemented.
- Compatibility tier: **T0** against `v0.56.2` (test files, browser test fixtures, and at
  most an unexported test-only `DaemonOptions.secretNow` seam; no production behavior, MCP,
  HTTP, or store changes).

## Constraints

- No new raw waits; conditions only, as the testing and frontend manuals say
  (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`). Headless browsers
  only on the Home Mac.
- Compatibility tier T0: test files and fixtures only, plus at most the unexported
  `DaemonOptions.secretNow` test-clock seam wired alongside `authNow` at
  `daemon_start.go:351` (left `nil` in production so `secretClock()` keeps `time.Now`;
  no production behavior changes).
- Do not mutate `startCompanionVrmBrowserFixture` (`companion_vrm_studio_browser_test.go:36-157`,
  ~24 callers; already wires `Config` and `bindTestAlertHistory`) when binding locks for
  `TestCompanionClipV2Browser` and `TestCompanionDirectorLayersPopBrowser`; bind the lock
  service per test on `fx.d` matching `4e2f3cc4f8`'s `companion_vrm_badge_browser_test.go`
  pattern (`wslockview.New(t.TempDir())` + `fx.d.SetLockService(wakeLockService{projection})`).
- Coordinate on `frontend-loaf-phase1.test.js:452`: `261213-chore-wire-pure-node-dashboard-tests-into-verify`
  Phase 1 also plans to update that assertion (and Phase 3 retires `frontend_node_suites_test.go`);
  if `261213` has already landed when this batch runs, verify `frontend-loaf-phase1.test.js`
  passes and note it in the Result without duplicating the edit.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 3609aeb423 (2026-12-24, commit): "Migration rule: any direct reader of a parent's bytes now reads the full pre-split content — JS/CJS via readAssetSource('wsdashboard', '<parent>.js'), Go via loader-order concatenation." — bearing: supports
- 89446bcd15 (2026-12-23, commit): "Reused workflowModeTestBackend(t) with CacheHome/ConfigHome aligned to the test env vars and a stateless available Session callback so read-only snapshot requests avoid 500." — bearing: supports
- 735159b959 (2026-12-19, commit): "The assignment permits only the production Settings fixture, the new pre-router browser test, and its fixture; no unrelated stale production expectations were repaired." — bearing: supports
- 13b279ba6c (2026-12-17, commit): "Routine Immediate Review Sweep 29 test-only repair authorized under pref.low-risk-autonomy-ci-soak-and-sweeps." — bearing: supports
- 261226-feat-browser-playwright-sweep-lane-and-skip-visibility (2026-12-26, Decisions): "staged adoption, local sweep lane first; report-only baseline before blocking; loud skip visibility in all lanes." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 25 Go //go:build browser test files and paired testdata/*.browser.cjs / frontend-loaf-phase1.test.js under agents-plugin-tool/internal/wsdashboard/, plus optional unexported DaemonOptions.secretNow in daemon.go/daemon_start.go |
| scope.surface | internal | test files, browser test fixtures, and optional unexported test-clock option field only; zero production behavior or external surface changes |
| scope.new_public_symbol | no | test-only repairs; any DaemonOptions.secretNow seam stays unexported |
| scope.new_type_contract | no | T0 test-only repairs |
| scope.test_surface | existing | daemon_control_browser_test.go, bundle_badge_surfaces_browser_test.go, companion_clip_v2_browser_test.go, companion_director_browser_test.go, companion_vrm_variants_browser_test.go, ticketmap_browser_test.go, wact_browser_test.go, whiteboard_effects_browser_test.go, command_shortcut_browser_test.go, board_topic_maximize_browser_test.go, board_units_browser_test.go, topic_range_browser_test.go, board_panel_fullscreen_identity_browser_test.go, board_snap_deck_browser_test.go, conv_live_call_graft_test.go, user_command_view_browser_test.go, mockup_frames_test.go, compact_messenger_subagent_toolrow_browser_test.go, login_gate_browser_test.go, agent_popover_browser_test.go, settings_ia_reorg_browser_test.go, config_settings_production_browser_test.go, appearance_fonts_browser_test.go, confirmation_test.go, frontend_node_suites_test.go, files_mkdir_browser_test.go |
| complexity.reuse_points | confirmed | workflowModeTestBackend config_workflow_mode_test.go:72; bindGalleryShellServices gallery_browser_test.go:189-204; seedPostCutoverFloor index_test.go:476-481; wakeLockService lock_wake_route_test.go:23-29; cronTestService cron_routes_test.go:36,147; scheduler-source.cjs; asset_source_test.go:54 |
| complexity.side_effect_risk | low | test and fixture edits isolated to internal/wsdashboard; shared startCompanionVrmBrowserFixture left untouched via per-test fx.d lock binding |
| risk.correctness | moderate | 25 test repairs are unverified until run; fixing a fixture gap or stale expectation can uncover a second failure or real product fault (e.g. DaemonControl DOM tool, BoardTopicMaximize heights, TicketMapGraph touch/perf runs, AppearanceFonts font checks, Confirmation Node cases) |
| risk.fit | low | blocked-by batch 1 per (8654); whiteboard_effects_browser_test.go edits TestWhiteboardEffectsBrowser (:81) separately from batch 1's TestWhiteboardReplyBrowser (:497); frontend-loaf-phase1.test.js overlap with 261213 documented |
| risk.test | low | every listed test carries //go:build browser and is verified by targeted -tags browser -run '^(...)$' with explicit non-skip pass and condition-based waits only |
| risk.security_or_contract | low | T0; preserves the intended 2s secret cache window (301517e9f0) via fixture clock and makes zero production auth/MCP/store changes |

## Phases

### Phase 1: Fixture gaps

Paths are under `agents-plugin-tool/internal/wsdashboard/`.

| Test | Repair |
|---|---|
| `TestDaemonControlBrowser` (`daemon_control_browser_test.go:35,65-72`, `testdata/daemon-control.browser.cjs:119-120,482-492`) | Pass `Config` (`workflowModeTestBackend`), log failed HTTP URLs per `(8637)`, and wait for a rendered settings row before asking for `/ctrl/dom`. If it still fails, report it as a possible fault of the dashboard DOM tool |
| `TestBundleBadgeSurfacesBrowser` (`bundle_badge_surfaces_browser_test.go:91,142-147`) | Call `seedPostCutoverFloor` (`index_test.go:476-481`) inside the `startIndexedDaemon` option func |
| `TestCompanionClipV2Browser` (`companion_clip_v2_browser_test.go:47-64`, `testdata/companion-clip-v2.browser.cjs:289`), `TestCompanionDirectorLayersPopBrowser` (`companion_director_browser_test.go:19-72`, `testdata/companion-director.browser.cjs:12,68`), `TestCompanionVrmLaptopVariantsBrowser` (`companion_vrm_variants_browser_test.go:44-155`, `testdata/companion-vrm-laptop-variants.browser.cjs:142`) | Bind the lock service per test on `fx.d` (matching batch 1's `4e2f3cc4f8` pattern in `companion_vrm_badge_browser_test.go`: `wslockview.New` + `wakeLockService`, without mutating shared `startCompanionVrmBrowserFixture`; note `LaptopVariants` uses its own `startPageFixture` with alerts already bound at `:128`, and `Director` at `:12` also stubs exact `base+'/api/locks'` without `?history=0`) |
| `TestTicketMapGraphBrowser` (`ticketmap_graph_browser_test.go:20-26`, `ticketmap_browser_test.go:49,84`, `testdata/ticketmap-graph.browser.cjs:658`) | Pass `Config` (`workflowModeTestBackend`) in `startTicketMapBrowser`; the touch and performance runs after the first pass have not been reached yet |
| `TestWactBrowser` (`wact_browser_test.go:18-52`, `testdata/wact.browser.cjs:137`) | Pass `Config` (`workflowModeTestBackend`), bind the shell services (`bindGalleryShellServices`), and log the URL of failed requests |
| `TestWhiteboardEffectsBrowser` (`whiteboard_effects_browser_test.go:81,126+`; separate from `TestWhiteboardReplyBrowser` at `:497,541-544` repaired by batch 1) | Pass `Config` (`workflowModeTestBackend`) and bind the lock service |
| `TestCommandShortcutAndMiniFrameBrowser`, HTTP part only (`command_shortcut_browser_test.go:275,301-335`, `testdata/command-shortcut.browser.cjs:192-199,213,653`) | Serve locks (and let `:213`'s `**/api/locks` stub accept a query if retained), cron (`cronTestService` from `cron_routes_test.go:36,147`), and exec changes (`ExecChangesService`, since `execJobsFake` at `exec_hud_test.go:23` does not implement it). The Escape failure at `testdata/command-shortcut-mini.browser.cjs:573-574` has an open cause and stays with `261227-research-browser-red-leftovers` |
| `TestBoardTopicMaximizeBrowser` (`board_topic_maximize_browser_test.go:27-130`, `testdata/board-topic-maximize.browser.cjs:89-90,122-124`) | Serve `/board/topics` in `serveFrameAsset` (`:108-118`) and wait for the topic body before adding the spacer (`ensureTallTopic`). If heights 732 and 2268 still differ with a loaded body, it is a real overlap fault: report it under `(8635)` |

### Result (5a105ad8df) - 2026-12-27

Landed in `2fe53cf155` and `9f6253d73d` (test and fixture files only under `agents-plugin-tool/internal/wsdashboard/`, T0, zero production code edits per `(8635)`).

- **Repaired and verified PASS** (headless Mac, `WS_REQUIRE_FRONTEND_BUILD=1`, zero skips):
  - `TestDaemonControlBrowser` (7.10s) — passed `Config` from `workflowModeTestBackend(t)`, logged `HTTP <status> <url>` for responses `>= 400`, called `ensurePlaywrightBrowsersPath(t)`, and waited for a rendered `.krow` before `/ctrl/dom`. No DOM-tool fault observed (logged 4xx/5xx are only from unbound fixture services and the intentional intercepted 400 create, none asserted by the test).
  - `TestBundleBadgeSurfacesBrowser` (79.04s) — seeded post-cutover floor via `seedPostCutoverFloor`.
  - `TestCompanionClipV2Browser` (79.96s), `TestCompanionDirectorLayersPopBrowser` (11.83s; dropped exact-URL `/api/locks` stub that never matched `?history=0`), `TestCompanionVrmLaptopVariantsBrowser` (28.02s; added `ensurePlaywrightBrowsersPath(t)` before `HOME` override) — bound lock service per test on `fx.d` (`wslockview.New` + `wakeLockService`) without mutating shared `startCompanionVrmBrowserFixture`, and logged HTTP `>= 400` URLs per `(8637)`.
  - `TestTicketMapGraphBrowser` (59.31s, including later touch and performance runs; `Config` and URL logging were already present) and sibling `TestTicketMapDockBrowser` (13.45s).
  - `TestWactBrowser` (5.06s) — passed `Config` (`workflowModeTestBackend`), bound shell services (`bindGalleryShellServices`), logged HTTP `>= 400` URLs.
  - `TestBoardTopicMaximizeBrowser` (5.15s, plus 8/8 repeats) — served `/board/topics` in `serveFrameAsset` and waited for loaded bodies before adding the spacer; heights agree once loaded (no overlap fault). Updated stale toolbar/scroll harness expectations: `.d-max`/`.d-min` now live inside `.wb-tbar-actions` expanded inline on `.tophead` hover (`d11be093d3`), and the scroll-up loop reaches an on-screen card before waiting for its demand-loaded body (`cc368d61da`).
- **Left red under `(8635)` (assertions unbent):**
  - `TestCommandShortcutAndMiniFrameBrowser` (FAIL 3.76s) -> `261227-research-browser-red-leftovers` (or dedicated settings-search-slash ticket): HTTP fixture repair proven — base HEAD logged `503 /api/locks?history=0`, `404 /s/livesession/exec/changes`, `503 /s/livesession/cron`; after serving locks, `cronTestService`, and `ExecChangesService`, zero `>= 400` HTTP responses are logged. Now stops at `command-shortcut.browser.cjs:487-488` (`settings search input slash: expected no trigger, got [{"op":"open","source":"slash","open":true}]`, same on base HEAD: first matched search input is not visible so `.focus()` is a no-op and `/` hits `body`; does not reach the `:573` Escape leftover).
  - `TestWhiteboardEffectsBrowser` (FAIL 11.84s) -> `261227-research-browser-red-leftovers` (needs decision/ticket on designed 409 fragment kind mismatch vs `no browser console errors`): Config 500s and lock 503s fixed (backend `Config`, `bindGalleryShellServices`, minimal valid `.git`). Still fails at `whiteboard-effects-browser.cjs:455` (`no browser console errors`) on two `HTTP 409 /s/createdsession/fragment?frame=1[&anchor=navigation]&kind=c06d566b8e016fd4` replies when switching from `effectsession` (`live` frame kind) to `createdsession` (`board` frame kind).
- **Allow-list handoff (`(9369)`):** The allow-list file does not exist yet (not created). When it lands, **drop** the 8 repaired Phase 1 tests above (`TestDaemonControlBrowser`, `TestBundleBadgeSurfacesBrowser`, `TestCompanionClipV2Browser`, `TestCompanionDirectorLayersPopBrowser`, `TestCompanionVrmLaptopVariantsBrowser`, `TestTicketMapGraphBrowser`, `TestWactBrowser`, `TestBoardTopicMaximizeBrowser`) and **keep** `TestCommandShortcutAndMiniFrameBrowser` and `TestWhiteboardEffectsBrowser` under `261227-research-browser-red-leftovers` (until split into dedicated tickets).
- **Omitted:** Unfiltered browser shard (deferred to browser sweep lane), `-race` (test-only, no concurrency edits).

### Phase 2: Stale expectations

| Test | Repair |
|---|---|
| `TestBoardTopicUnitsBrowser` (`board_units_browser_test.go:38`, `testdata/board-units.browser.cjs:62-68`) | Compare key and hash for all topics; compare the text after scrolling each topic into view, which also proves that a body fills |
| `TestTopicRangeGapBrowser`, four layout subtests (`topic_range_browser_test.go:159,199-210`, `testdata/topic-range.browser.cjs:12-21,245`) | Compare the `data-from-at` and `data-to-at` values (`.wb-range-at` from `wswhiteboard/assets/stream-range-read.js:454-468`), not the relative `.lbl` text |
| `TestTopicRangeGapBrowser`, F2 (`topic_range_browser_test.go:212-256`, `testdata/topic-range-regressions.browser.cjs:82-88`) | Move focus out (`blur`) before the collapse; then check the row key instead of the detached DOM node identity (`segments` HTML rebuild, `c35767713a`) |
| `TestBoardPanelFullscreenIdentityBrowser` (`board_panel_fullscreen_identity_browser_test.go:23,97`, `testdata/board-panel-fullscreen-identity.browser.cjs:68,99`) | Scroll back, then check that the row with the same `data-row` is there |
| `TestBoardSnapDeckP2Browser` (`board_snap_deck_browser_test.go:43-49`, `testdata/board-snap-deck-p2.browser.cjs:149`) | Load the layout scheduler first (`require('./scheduler-source.cjs')() + String.fromCharCode(10) +`), as the p1-fixes, p3 and p4 tests do |
| `TestConversationLiveCallGraftBrowser` (`conv_live_call_graft_test.go:38-60`, `testdata/conv-live-call-graft.browser.cjs:27-32`) | Include `entriesBox` (`assets/dashboard-conversation.js:7`) in the extract |
| `TestOutboxBubbleHydratesUserCommandCard` (`user_command_view_browser_test.go:9,16-23`) | Include `outboxText` (`assets/dashboard-composer-delivery.js:167`) in the extract |
| `TestMockupFrameMountUnmountReuseAndSearch` (`mockup_frames_test.go:17,22`) | Include `frameUnband` (`assets/dashboard-frames.js:248`) in the `dashboardFuncs` extract |
| `TestCompactMessengerSubagentToolRowBrowser` (`compact_messenger_subagent_toolrow_browser_test.go:21,34`, `testdata/compact-messenger-subagent-toolrow.browser.cjs:30-35`) | Wrap `#agisland` and `#convo` in `.convo-shell` (`assets/dashboard-compact.css:402`) |
| `TestLoginGateBrowser` (`login_gate_browser_test.go:37-118`, `testdata/login-gate.browser.cjs:11,334-357`) | Drive the daemon's `secretNow` (`daemon.go:786`, `access_secret_state.go:11,19-34`) from the fixture clock — wiring an unexported `DaemonOptions.secretNow` seam parallel to `authNow` (`daemon.go:374`, `daemon_start.go:351`) so it is set before `StartDaemon` without a race — and advance past the 2-second window after each deletion of the secret (`:335` and before the WebSocket step `:349`). The window itself is intended (`301517e9f0`) and stays |
| `TestHUDOrgChartBrowser` (`agent_popover_browser_test.go:163,167,289-290,378`, `testdata/hud.browser.cjs:273`) | Add the state `compacting` (`pageview_hud.go:440-441`) |
| `TestSettingsIAReorgBrowser` (`settings_ia_reorg_browser_test.go:20-63`, `testdata/settings-ia-reorg.browser.cjs:81`) | Take the Dashboard section count from the settings catalog (`assets/dashboard-settings-render.js:144`: `!spec.surface`) instead of hardcoding `17` |
| `TestSettingsProductionBrowser` (`config_settings_production_browser_test.go:34,101`, `testdata/settings-production.browser.cjs:25-27`) | Expect the declared `agy.*` keys (`wsconfig/scope.go:321` added `agy.acp_multiplexer`), and check the `dashboard` prefix count in the same loop |
| `TestAppearanceFontsBrowser` (`appearance_fonts_browser_test.go:17-50`, `testdata/appearance-fonts.browser.cjs:64-67`) | Open a section with rows (e.g. `workflow`) before waiting for `.krow` (`assets/dashboard-settings.js:78` defaults to `account`); no font check has run so far |
| `TestDashboardConfirmation` (`confirmation_test.go:51-101`, `pages.go:343-349`) | Add the joined `dashboard-companion.js` (`asset_source_test.go:54`) to the parsed sources so the Node confirmation cases (`testdata/confirmation.test.cjs`, `:96`) run |
| `TestFrontendLoafPhase1Contracts` (`frontend_node_suites_test.go:31-36`, `frontend-loaf-phase1.test.js:430-453`) | Print the keys of the two leftover writes (`wswhiteboard/assets/pill-pager.js:98,291,405`) first, then count only the pill's own queued writes or drain pager writes (skip if `261213-chore-wire-pure-node-dashboard-tests-into-verify` already repaired `:452`) |

`TestFilesMkdirBrowser` (`files_mkdir_browser_test.go:14-27`, `testdata/files-mkdir.browser.cjs:107-115`)
is already repaired on develop (`a3c83926e1`, present in HEAD); only rerun it.

Verification for both phases:

- Run each listed Go test via targeted `go test -tags browser -run '^(...)$' ./internal/wsdashboard`
  with Playwright enabled (`WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set so
  tests produce explicit `--- PASS` and cannot silently skip; per `ai-docs/manuals/testing.md`
  and `261226-feat-browser-playwright-sweep-lane-and-skip-visibility`, do not run an
  unfiltered browser shard during worker verification — leave shard verification to the next
  browser sweep lane and note it under `omitted:`).
  - Exception for `TestCommandShortcutAndMiniFrameBrowser`: this test still stops red at
    `testdata/command-shortcut-mini.browser.cjs:573-574` (owned by
    `261227-research-browser-red-leftovers`), before the final no-errors assertion at
    `command-shortcut.browser.cjs:653`. Prove the HTTP repair by confirming the logged
    `>= 400` HTTP responses no longer include `/api/locks`, `/s/<id>/cron`, or
    `/s/<id>/exec/changes`, and move its browser-lane allow-list entry (if present) to
    `261227-research-browser-red-leftovers`.
- A repaired test may show a further failure behind the first one. If that looks like a
  product fault, leave it red and report it with evidence under `(8635)`.
- For every changed expectation the Result names the commit that changed the product on
  purpose.
- Allow-list handoff (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`): if
  the browser lane's allow-list has landed before this ticket closes, remove entries for
  repaired tests and move any test that stays red to the ticket that owns it (otherwise note
  in the Result that the allow-list has not landed yet).

### Result (5a105ad8df) - 2026-12-27

Landed in `ac2094a449`, `bf2fb63470`, `8dcc262e07`, and `5a105ad8df` (test, fixture, and 1 removed stale `jstestwait-baseline.tsv` row only; T0; zero production code edits per `(8635)`).

- **Repaired / verified PASS (13/16, headless Mac, `WS_REQUIRE_FRONTEND_BUILD=1`, zero skips):**
  - `TestBoardPanelFullscreenIdentityBrowser` (12.97s on `5a105ad8df`, 8/8 broker/fallback × sheet/diagram/pinned-close/pinned-empty cases) — updated for `c35767713a` (`segments` HTML rebuild + scalar spacer refold); `5a105ad8df` added a `MutationObserver` on `foldProbe.history` proving `!foldProbe.folded` on protected exit and after close/blur and `foldProbe.folded === true` (`.wb-history-spacer[data-row=rowKey]` or gap template) on the second exit before scrolling back, then verifying row survival after rebuild.
  - `TestCompactMessengerSubagentToolRowBrowser` (10.06s) — wrapped `#agisland` and `#convo` in `.convo-shell` (`83b9825c11`).
  - `TestConversationLiveCallGraftBrowser` (1.38s; `GRAFT_OFF=1` negative control still fails) — extracted `entriesBox` (`4aed32d8e4`) and `convoEntrySpacer` + stubbed `queueConvoResidency`/`convoEntryHTML` (`f812f30e0b`, 60 rows below cap).
  - `TestOutboxBubbleHydratesUserCommandCard` (0.07s) — extracted `outboxText` (`a49802ea4f`).
  - `TestMockupFrameMountUnmountReuseAndSearch` (0.08s) — added `frameUnband` (`684dc15936`).
  - `TestFilesMkdirBrowser` (3.87s, rerun only; already repaired on `develop` in `a3c83926e1` for `c8921698b7`).
  - `TestLoginGateBrowser` (23.65s) — drove `d.secretNow` from the fixture clock under `d.tokenMu` (deleting initial `d.secretStates[localhostSecretFile]`, zero production-file edits) and advanced past the 2s `secretRevalidateWindow` after each secret deletion (`301517e9f0`).
  - `TestHUDOrgChartBrowser` (52.23s) — added `'compacting'` state (`0672047ad4`), checked ring sweep on `h3`+`h10` with no sweep on static `h5`, and waited for the 1px hover-lift transition before jitter sampling (UX note observed, unchanged: HUD agent hover card covers child nodes).
  - `TestSettingsIAReorgBrowser` (16.53s: `false` 8.31s, `true` 8.22s) — computed Dashboard count from `WsSettingsCatalog` (`5eb093ba57` added `harness_update_check_enabled`; `bc45a403d8`), added `http_auth` section and 6 nav groups in the no-credential variant (`7ae4daeccd`).
  - `TestSettingsProductionBrowser` (end-to-end `-count=3`: 5.03s / 2.91s / 3.02s) — updated `agy: 7` (`5650a081f5`, `agy.acp_multiplexer`) and `dashboard: 58` (manifest keys since `7b6c34bbea` + registry-only `companion_work_binding` `e0e395974f`); retargeted UI harness-bucket save/reset from intentionally deprecated/hidden `workflow.profile` (`c352e5006d`, `surface=deprecated`) to visible `agent.quota_continuation` while keeping `workflow.profile=orchestrate` `warnings[].code === "unverified_harness"` coverage via API `POST /api/config/set` + `POST /api/config/reset` (dropping only the unreachable `.inline-warn` UI wait, since `config_routes.go:655-659` emits `unverified_harness` only for `workflow.profile`); hovered session row before clicking its gear (`79bb8062bc`), removed dead/racy `#railbtn` toggle branch at 1440px, and opened `workflow` section (`5ebc88711c`).
  - `TestAppearanceFontsBrowser` (5.06s; font checks ran and passed) — opened `workflow` section before waiting for `.krow` (`5ebc88711c`).
  - `TestDashboardConfirmation` (1.90s; Node cases 6/6) — added joined `dashboard-companion.js` to parsed sources (`c6d48ecd00`).
  - `TestFrontendLoafPhase1Contracts` (0.62s; Node 22/22; `261213` had not landed so edit applied here) — confirmed the two leftover writes are `pill-pager.js`'s own (`ask-pager-scan` at `:405` and `ask-jump-commit` at `:291`, owner `st`, `6e104fe143`) and excluded only those two keys from the pill teardown write count.
- **Left red under `(8635)` (3/16, assertions unbent):**
  - `TestTopicRangeGapBrowser` (FAIL 16.50s) -> `261227-research-browser-red-leftovers`: all 4 layout subtests (`board/light`, `board/dark`, `live/light`, `live/dark`; `data-from-at`/`data-to-at` per `883c06f409`, `b1a2c59093`) and `F1`, `F2` (blur + row key per `c35767713a`), `F3`, `F5`, `FOLD` PASS; only `regression-F9` fails (`topic-range-regressions.browser.cjs:159`, `'fixture pointer hits the gap border outside both buttons'`, actual `{gap:true, button:true}`, expected `{gap:true, button:false}`).
  - `TestBoardTopicUnitsBrowser` (FAIL 37.37s) -> **suspected product fault** (needs dedicated bug ticket; track under `261227-research-browser-red-leftovers` until split): all 112 topic keys and hashes match (`cc368d61da`), removed stale `board-units.browser.cjs` `jstestwait` baseline row, but per-topic text comparison times out because a visible header-only stub (`topic-005`/`017`, top ~546px of 974px viewport on document-scroll board) stays `data-wb-virtual + data-wb-stub` (no `residency-paused`, no load in flight) for 30s and did not fill even after a real mouse wheel down/up in a probe (likely cause: `cc368d61da` evicted records are demand-only while `dashboard-board-gesture.js:273` listens for scroll on `#bcol` only).
  - `TestBoardSnapDeckP2Browser` (FAIL 3.38s) -> `261227-research-browser-red-leftovers`: layout scheduler prefix (`0731b1f9d3`) and `WsBoardAnchor.settle()` fixed scheduler and dial steps; hits a new later failure at `board-snap-deck-p2.browser.cjs:474` (`'show() page switch hides .gal-pop'` — popover stays `hidden=false`, `data-mode=page`, pointer on `gal-dot page active`).
- **Final-head static guards (`5a105ad8df` / `8dcc262e07`):**
  - `go vet -tags browser ./internal/wsdashboard`: PASS
  - `TestPlaywrightResolutionGuard` (2.53s), `TestTestwaitRatchet` (2.52s), `TestWindowsTestStaticGuards` (2.54s): PASS
  - `TestBrowserTagGuard` (0.31s), `TestScriptLineStartMetadata` (`WS_REQUIRE_FRONTEND_BUILD=1`, 0.53s on `5a105ad8df`, ran not skipped): PASS
  - `TestJSTestwaitRatchet`: zero findings on our diff (fails only on the 2 pre-existing `23f370f2d2` files `exec-hud-review.browser.cjs` and `exec-hud.browser.cjs`, repaired on `develop` in `4e414a977b`; 1 stale `board-units.browser.cjs` baseline row removed, 0 rows added).
- **Review (`lite` scope approved by lead):**
  - First pass `code-review-lite:medium` over `60b9a016fd..8dcc262e07` (`bb9eb21a-01-findings.md`): 0 Critical, 1 Important (`board-panel-fullscreen-identity.browser.cjs:99-107` needed explicit fold proof before scroll-back), 1 Minor; fixed in `5a105ad8df`.
  - Re-check `code-review-lite:medium` over `60b9a016fd..5a105ad8df` (`e5d9bd1c-01-findings.md`): `clean` receipt recorded for `5a105ad8df093b9cf4e01bf17e70f455e9a7ab44` (0 Critical, 0 Important, 2 Minor; no escalation signal in either artifact).
- **Allow-list handoff (`(9369)`):** The allow-list file does not exist yet (not created). Combined across Phases 1–2:
  - **Drop (21 tests, all PASS with zero skips):** `TestDaemonControlBrowser`, `TestBundleBadgeSurfacesBrowser`, `TestCompanionClipV2Browser`, `TestCompanionDirectorLayersPopBrowser`, `TestCompanionVrmLaptopVariantsBrowser`, `TestTicketMapGraphBrowser`, `TestWactBrowser`, `TestBoardTopicMaximizeBrowser`, `TestBoardPanelFullscreenIdentityBrowser`, `TestCompactMessengerSubagentToolRowBrowser`, `TestConversationLiveCallGraftBrowser`, `TestOutboxBubbleHydratesUserCommandCard`, `TestMockupFrameMountUnmountReuseAndSearch`, `TestFilesMkdirBrowser`, `TestLoginGateBrowser`, `TestHUDOrgChartBrowser`, `TestSettingsIAReorgBrowser`, `TestSettingsProductionBrowser`, `TestAppearanceFontsBrowser`, `TestDashboardConfirmation`, `TestFrontendLoafPhase1Contracts`.
  - **Keep (5 tests, left red under `(8635)`):** `TestCommandShortcutAndMiniFrameBrowser` (`261227-research-browser-red-leftovers` / new settings-search-slash ticket), `TestWhiteboardEffectsBrowser` (`261227-research-browser-red-leftovers` / 409 fragment kind-mismatch console-error decision), `TestTopicRangeGapBrowser` (`261227-research-browser-red-leftovers`, F9 only), `TestBoardTopicUnitsBrowser` (new bug ticket for document-scroll board stub refill; track under `261227-research-browser-red-leftovers` until split), `TestBoardSnapDeckP2Browser` (`261227-research-browser-red-leftovers`, `:474` `.gal-pop` hide).
- **Omitted:** Unfiltered browser shard (deferred to browser sweep lane), `-race` (test-only, no concurrency edits).
