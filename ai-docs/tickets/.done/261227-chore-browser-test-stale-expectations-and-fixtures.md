---
title: "대시보드 브라우저 테스트: 예전 화면 기준과 부족한 테스트 환경 바로잡기"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem until they are repaired
  261213-chore-wire-pure-node-dashboard-tests-into-verify: owns TestFrontendCompanionSceneryLifecycleContracts; does not match memo_test.cjs
  261227-bug-small-visual-faults-from-browser-lane: removes the visual slash hints; TestTicketMapDockBrowser only asserts slash routing (no hint/badge checks), so this ticket does not wait for it
  261227-research-browser-red-leftovers: owns frame_embed_clip and the second half of TestOverlayBrokerPairedBrowser
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c338ec8039a8300c
sage-review-completeness-reviewed: c338ec8039a8300c
promoted: 2026-12-27
completed: 2026-12-27
---

# Repair stale expectations and fixture gaps in the dashboard browser tests

## Background

The first shard of the new browser lane ran 205 tests of `internal/wsdashboard` and 40 were
red. Two read-only diagnoses found that most of them are faults of the tests: the product
changed on purpose and the test did not follow, or the fixture lacks a service that the page
now asks for. The evidence, with a line and a commit for each test, is in
`ai-docs/ref/261227-browser-red-diagnosis-shard0.md` (read at `671947c39e`). Static
grounding against HEAD `5cc18185d409` confirmed that none of the 26 rows below was repaired
by the three merges landed since (`2f49422528`, `dfd5bcbe7a`, `e2ba257c88`), and verified
every test/harness path under `agents-plugin-tool/internal/wsdashboard/`. Nothing was rerun
by the diagnoses, so each repair below is a proposal that this ticket verifies.

## Decisions

- (8635) The repair changes tests and fixtures only. When a repair shows a further failure
  that looks like a product fault, the worker reports it with evidence and leaves the test
  red; it does not bend the expectation.
  Rejected: product changes in this ticket, because they would hide in a large test diff.
- (8636) Fixtures that need the daemon configuration take it from `workflowModeTestBackend`
  (`config_workflow_mode_test.go:72`), as `3106e0130b` did for `TestGalleryLaunchBrowser`.
  Rejected: ignoring status 500 in the tests, because a real 500 would pass too.
- (8637) A test that fails on an unexpected HTTP status logs the URL of that request.
- Compatibility tier: **T0** against `v0.56.2` (test files and browser test fixtures only;
  no production code, MCP, HTTP, or store changes).

## Constraints

- No new raw waits; conditions only, as the testing and frontend manuals say
  (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`). Use headless
  Playwright only on the Home Mac.
- `TestSettingsAndEmptyRootBrowser` (`settings_browser_test.go:17-19`) is not part of this
  ticket.
- Startable immediately and in parallel with `261227-bug-small-visual-faults-from-browser-lane`:
  `TestTicketMapDockBrowser` (`testdata/ticketmap-dock.browser.cjs:132-144,182-195`) has no
  assertion on the `/` hint or key badge text and depends only on the already-landed `/`
  routing (`5fe702084a`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 3106e0130b (2026-12-26, commit): "Cause: resolveConfig returns configUnavailable when d.config is nil... Rejected: settingsTestBackend (400 invalid_context); use workflowModeTestBackend." — bearing: supports
- fb3b5b7553 (2026-12-16, commit): "Limit real alert and lock services to the three affected browser fixtures so shell wake requests exercise the daemon without hiding HTTP errors." — bearing: supports
- 261226-feat-browser-playwright-sweep-lane-and-skip-visibility (2026-12-26, Decisions): "staged adoption, local sweep lane first; report-only baseline before blocking; loud skip visibility in all lanes." — bearing: supports
- 0ba248b020 (2026-11-28, commit): "onDockKey listens on window capture, gated to targets inside #tmdock (bare / later routed to global command popup by 5fe702084a)." — bearing: supports
- 261217-bug-sweep29-wsdashboard-stale-test-expectations (2026-12-17, commit): "Routine Immediate Review Sweep test-only repair authorized under pref.low-risk-autonomy-ci-soak-and-sweeps." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 25 Go browser/node tests and testdata/*.browser.cjs harnesses plus standalone testdata/fullscreen-width.browser.cjs under agents-plugin-tool/internal/wsdashboard/ |
| scope.surface | internal | test files and browser test fixtures only per (8635); zero production code or external surface changes |
| scope.new_public_symbol | no | test-only repairs |
| scope.new_type_contract | no | T0 test-only repairs |
| scope.test_surface | existing | gallery_browser_test.go, global_docking_browser_test.go, preview_region_browser_test.go, preview_edit_browser_test.go, whiteboard_effects_browser_test.go, daemon_guide_browser_test.go, hud_exec_badges_browser_test.go, companion_vrm_badge_browser_test.go, rail_session_migrate_browser_test.go, settings_gear_scope_browser_test.go, chat_actions_browser_test.go, wheel_zoom_browser_test.go, overlay_broker_browser_test.go, session_swap_gate_browser_test.go, board_frame_reuse_test.go, board_snap_deck_browser_test.go, note_typing_test.go, memos_browser_test.go, entry_rows_browser_test.go, panel_rows_browser_test.go, ticketmap_browser_test.go, companion_vrm_browser_test.go, and paired testdata/*.browser.cjs |
| complexity.reuse_points | confirmed | workflowModeTestBackend config_workflow_mode_test.go:72; bindGalleryShellServices gallery_browser_test.go:190-204; seedPostCutoverFloor index_test.go:473-481; startCompanionVrmBrowserFixture companion_vrm_studio_browser_test.go:114-125 |
| complexity.side_effect_risk | low | tests and fixtures only; shared test helpers stay inside internal/wsdashboard and (8635) forbids product edits |
| risk.correctness | moderate | 26 test repairs are unverified until run; fixing a 500/503 or stale assertion can uncover a second failure or product fault (e.g. PreviewEdit after dfd5bcbe7a, TicketMapDock:212 synthetic /, or fullscreen-width drift) |
| risk.fit | low | independent of the three sibling 261227 bug tickets; TestSettingsAndEmptyRootBrowser excluded, SceneryLifecycle stays in 261213, leftovers stay in 261227-research-browser-red-leftovers |
| risk.test | low | every row is verified by running its targeted `-tags browser -run '^(...)$'` or Node test with explicit non-skip pass and condition-based waits only; full browser-lane shard verification stays with the sweep lane |
| risk.security_or_contract | low | T0; no production, auth, MCP, or persistent store changes |

## Phases

### Phase 1: Fixture gaps

Paths are under `agents-plugin-tool/internal/wsdashboard/`.

| Test | Repair |
|---|---|
| `TestGalleryGlobalPanelsBrowser` (`gallery_browser_test.go:260-270`), `TestGlobalDockingBrowser` (`global_docking_browser_test.go:14-25`), `TestPreviewRegionBrowser` (`preview_region_browser_test.go:24-42`), `TestPreviewEditBrowser` (`preview_edit_browser_test.go:21-42`, not in shard0 diagnosis; `dfd5bcbe7a` touched `preview*.js`/`cards*.js` only), `TestWhiteboardReplyBrowser` (`whiteboard_effects_browser_test.go:541-544`) | Pass a `Config` from `workflowModeTestBackend` (and log unexpected HTTP status URLs per `(8637)`) |
| `TestDaemonGuideIntroBrowser` (`daemon_guide_browser_test.go:49-89`, `testdata/daemon-guide-intro.browser.cjs:58,289`) | Pass `Config`, bind shell services (`bindGalleryShellServices`), and log unexpected HTTP status URLs |
| `TestHUDExecBadgesBrowser` (`hud_exec_badges_browser_test.go:29,42`, `composer_exec_test.go:111-113`, `testdata/hud-exec-badges.browser.cjs:36-39`) | Pass `Config` and log the URL of failed requests; confirm the inferred 500 cause from the logged URL |
| `TestCompanionVrmBadgeBrowser` (`companion_vrm_badge_browser_test.go:48-65`, `testdata/companion-vrm-badge.browser.cjs:113`) | Log the URL of the 503; prefer binding the missing lock service on `fx.d` in `companion_vrm_badge_browser_test.go` (note `startCompanionVrmBrowserFixture` at `companion_vrm_studio_browser_test.go:114-125` is shared by >20 tests and already sets `Config` and `bindTestAlertHistory` — do not call `bindGalleryShellServices` or mutate the shared helper unintentionally), and allow a 503 route only when the fixture has no backend for it (as the studio page does at `testdata/companion-vrm-badge.browser.cjs:196-197`), consistent with `(8636)` |
| `TestRailSessionMigrateBrowser` (`rail_session_migrate_browser_test.go:321-325`), `TestSettingsGearScopeBrowser` and `TestSettingsSectionTabBrowser` (`settings_gear_scope_browser_test.go:21,37,66,112-114`) | Call `seedPostCutoverFloor` (`index_test.go:473-481`) in the daemon options |
| `TestChatBlockActionsBrowser` (`chat_actions_browser_test.go:55-57`, `testdata/chat-actions.browser.cjs:46`) | Remove `data-wb-init` in the static fixture page |
| `TestWheelZoomBrowser` (`wheel_zoom_browser_test.go:23-49`, `testdata/wheel-zoom.browser.cjs:40,60-64`), and standalone `testdata/fullscreen-width.browser.cjs:34,60` (no Go test wrapper; `.done/261214-feat-js-ts-playwright-unified-test-timeout-and-guard.md:129` notes possible further drift to check under `(8635)`) | Load `layout-phase.js` |
| `TestOverlayBrokerPairedBrowser`, first half (`overlay_broker_browser_test.go:23-87`, `testdata/overlay-broker-paired.browser.cjs:29`) | Let the route for `/api/locks` accept a query (`?history=0`) |
| `TestSessionSwapSafeGateBrowser` (`session_swap_gate_browser_test.go:7-9`, `testdata/session-swap-gate.browser.cjs:58-61`) | Give the popup stub a `currentTarget` with a topic |

`frame_embed_clip` in `TestPreviewRegionBrowser` (`preview_region_browser_test.go:55,359,582-614`)
and the second half of `TestOverlayBrokerPairedBrowser` (`testdata/overlay-broker-paired.browser.cjs:92-97`)
have a separate open cause; see `261227-research-browser-red-leftovers`.

Verification:

- Run each listed Go browser test via targeted `go test -tags browser -run '^(...)$' ./internal/wsdashboard`
  with Playwright enabled (`WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set so
  tests produce explicit `--- PASS` and cannot silently skip; per `ai-docs/manuals/testing.md:623-629`
  and `261226-feat-browser-playwright-sweep-lane-and-skip-visibility`, do NOT run an
  unfiltered browser shard during worker verification — leave shard verification to the
  next browser sweep lane and note it under `omitted:`). For standalone
  `testdata/fullscreen-width.browser.cjs`, run via `node` or report drift under `(8635)`.
- For any test that exposes a further failure under `(8635)`, leave it red and record the
  failure with evidence in the Result.
- Allow-list handoff (`261226` decision `(9369)`): if the browser sweep lane allow-list
  has landed before this ticket closes, remove entries for every repaired test and move
  any remaining red test's entry to its own new bug ticket or
  `261227-research-browser-red-leftovers` before closing (if the allow-list has not landed
  yet, note that in the Result).

### Result (39fc5b6b4a) - 2026-12-27

Landed in `4e2f3cc4f8`, `c0411ef5c0`, `f52ab8878a`, `ca9d7ff29a`, and `39fc5b6b4a` (merged `develop` `fcbe5ecaed` in `9e234aa5e0`; test and fixture files only under `agents-plugin-tool/internal/wsdashboard/`, T0, zero production code edits per `(8635)`).

- **Repaired and verified PASS on merged head** (headless Mac, zero skips; all 12 Phase 1 passing tests passed in the 20-test `exec.locked` rerun on `9e234aa5e0`, plus `TestSettingsSectionTabBrowser` re-verified with `PLAYWRIGHT_BROWSERS_PATH` unset on `39fc5b6b4a` in 5.84s):
  - `TestGlobalDockingBrowser`, `TestPreviewEditBrowser` (25/25 subtests), `TestWhiteboardReplyBrowser`, `TestDaemonGuideIntroBrowser`, `TestDaemonGuideStepsBrowser` (lead-added: `shellServices=true` + HTTP >= 400 URL logging), `TestHUDExecBadgesBrowser` (confirmed 500 URL: `/api/config/snapshot?scope=global`), `TestCompanionVrmBadgeBrowser` (confirmed 503 URL: `/api/locks?history=0`; bound lock service on `fx.d` without mutating `startCompanionVrmBrowserFixture` or adding a 503 allow route), `TestRailSessionMigrateBrowser`, `TestWheelZoomBrowser`, `TestSessionSwapSafeGateBrowser`, `TestSettingsSectionTabBrowser` (`AccountSlots` + `ensurePlaywrightBrowsersPath(t)` -> opens on production default `account` from `5ebc88711c`; `voice` asserted as deep link, `nonsense` tests fallback; session gears hovered per `79bb8062bc`), and `TestChatBlockActionsBrowser` (removed `data-wb-init`; updated stale `bubRight + 8` expectation to `bubRight - 4` per deliberate `358e4ffb14` track unification `.msg.fromlead .bub { margin: 0 }` / `.msg.fromlead > .d-acts { right: 4px }`, keeping row sides/top containment and zero text-line overlap assertions — measured wide: row `12,280.97,748,463.23`, last text line `26,432.13,301.36,449.13`, pill `716,448.23,744,476.23`; 420px: row `12,303.08,408,529.56`, last text line `26,498.45,301.36,515.45`, pill `376,514.56,404,542.56`; accepted by lead).
  - All HTTP-status-failing Phase 1 harnesses log `HTTP <status> <url>` for responses >= 400 per `(8637)`.
- **Left red under `(8635)` (product faults and leftovers, assertions unbent):**
  - `TestGalleryGlobalPanelsBrowser` -> `261227-bug-lan-viewer-requests-local-only-routes`: localhost scenarios 1–4a pass after `workflowModeTestBackend`, but scenario 4b (`gallery-global-panels.browser.cjs:268`, LAN read-only viewer without `data-sysopen`) fails alone on four local-only routes: `403 /api/config/snapshot?scope=global` (×2), `404 /api/http-auth/requests`, `404 /api/frontend-errors` (triggered by a `ResizeObserver loop completed with undelivered notifications.` report).
  - `TestPreviewRegionBrowser/frame_embed_clip` -> `261227-research-browser-red-leftovers`: 31/31 other subtests PASS after `workflowModeTestBackend`; `frame_embed_clip` fails alone (`locator.waitFor` 15000ms timeout on `.bpc-pop[data-kind="capture-note"]:not([hidden])` at `preview-region.cjs:289`, called from `:537`).
  - `TestSettingsGearScopeBrowser` -> `261227-bug-settings-gear-loses-workspace-for-folded-archived-session` (`(8700)`): `seedPostCutoverFloor` + `AccountSlots` + `ensurePlaywrightBrowsersPath(t)` landed; cases 1–7 and 9 pass, but case 8 ("global gear in an archived session") gets `scope=global` with empty `worktree` instead of `worktree=w1` because `7b2f4e3e88` keeps folded rail rows as strings outside the DOM (`assets/rail-sources.js`) while `shSettingsView` (`assets/dashboard-shell-host.js`) queries only DOM `.rs` rows (`fold arch:1`, no `.rs[data-rid=archivedone]` in DOM).
  - `TestOverlayBrokerPairedBrowser` -> `261227-research-browser-red-leftovers` (load-sensitive; do not treat as unconditionally green): first half (`PASS Shell live append source-replaced retains top fullscreen`) passes consistently after accepting query params on `/api/locks`; second half (Escape at `overlay-broker-paired.browser.cjs:96`) timed out once in the 7-test batch (20s) and passed alone (2.71s).
  - Standalone `testdata/fullscreen-width.browser.cjs` -> `261227-research-browser-red-leftovers` (verified via `git grep`: zero Go tests or CI lanes execute this file): loading `layout-phase.js` plus one cheap fixture attempt (served 1-frame VP8 WebM + scrollable panel content) cleared video (`:104`) and `.entry-panel` scroll (`:158`, `scrollHeight=1865`, `clientHeight=836`, `scrollTop=180` preserved across widen); now times out at geometry `"capture normal"` viewport 1280 expecting `717.34` (pre-maximize `r-board`) while `.bc-in` and `r-board` measure `677.34` (`left 301.33`, `right 978.67`), `bcol 723.34`, `data-gal=narrow`.
- **Allow-list handoff (`(9369)`):** The browser-lane allow-list file is absent on base `fcbe5ecaed` (not created). When it lands, **drop** the 12 repaired Phase 1 Go tests listed above and **keep** the remaining red/load-sensitive entries under the owner stems named above (`261227-bug-lan-viewer-requests-local-only-routes`, `261227-bug-settings-gear-loses-workspace-for-folded-archived-session`, `261227-research-browser-red-leftovers`).
- **Omitted:** Unfiltered browser shard (deferred to browser sweep lane per ticket), `-race` (test-only, no concurrency edits).

### Phase 2: Stale expectations

| Test | Repair |
|---|---|
| `TestBoardKeepsUnchangedEntryFrames` (`board_frame_reuse_test.go:22`) | Add `frameUnband` to the function list |
| `TestBoardSnapDeckFeelBrowser` (`board_snap_deck_browser_test.go:51-56`, `testdata/board-snap-deck-feel.browser.cjs:118`) | Stub `routerFrameHeights`, and check whether `routerFrame` and `frameUnband` stubs are also needed |
| `TestBoardNoteTypingBrowser` (`note_typing_test.go:30-47`, `testdata/note-typing.browser.cjs:40`) | Also extract `topicNoteEntries` |
| `TestMemoScript` (`memos_browser_test.go:15-19`, `testdata/memo_test.cjs:6`) | Run the file by path instead of piping to stdin |
| `TestEntryRowsMissingBaselineBrowser` (`entry_rows_browser_test.go:36`, `testdata/entry-rows-first-full.browser.cjs:50-61`) | Wait on the region's `data-h` for sends with a new hash (`:50`, `:58`, `:60` — ensuring unparseable `:58` is applied before recovery `:60` since `queueRegionApply` at `assets/dashboard-stream-patches.js:338-339` coalesces to the newest update), and use a frame barrier for the equal-hash no-op send (`:54-55`) |
| `TestPanelRowsBrowser` (`panel_rows_browser_test.go:18-68`, `testdata/panel-rows.browser.cjs:138-159`) | Drop `#drsheet` (confirmed: `panelRowsPublish` at `panel_rows_stream_test.go:36-41` still renders `#p-tickets`, so keep `#p-tickets`) |
| `TestParentSessionBrowser` (`testdata/parent-session.browser.cjs:158,166,172`) | Expect kind `swap` for `postSwap` (leave `start`/`fetch`/`applySwapContent` at `:120` as `session-swap`) |
| `TestRailNavigationBrowser` (`testdata/rail-navigation.browser.cjs:70`) | Expect `upbtn` after `#gear`, then `camera` |
| `TestTicketMapDockBrowser` (`ticketmap_browser_test.go:168`, `testdata/ticketmap-dock.browser.cjs:182-195,212-227`) | Expect the global command popup on `/` (`:189`), close that popup before clicking the search field (note `:221-227` checks removed `#tkqpop`, so update popup cleanup), and note that at `:212` synthetic `/` runs while `#ctext` is focused (`:200`) so `matchShortcut` returns null (and `:221-222` treats bare `/` outside the pane as the page's own key, not a product fault) |
| `TestCompanionRigStudio4PaneBrowser` (`testdata/companion-rig-studio-4pane.browser.cjs:365-366,399-400,427`) | Skip the `!rafActive` idle wait while the simulator plays (or stop it first) |
| `TestCompanionVrmStep4Phase1Browser` (`companion_vrm_browser_test.go:319`, `testdata/companion-vrm-step4-phase1.browser.cjs:189-200`) | Probe beside the figure and clear of the resize knob |
| `TestSelectionNoteBrowser` (`testdata/selection-note.browser.cjs:86-87,94`) | Press at a tenth of the character's width (`left + 10%`); log its left and right edges first |

Verification: targeted `go test -tags browser -run '^(...)$' ./internal/wsdashboard`
for all listed Go tests (note `TestBoardKeepsUnchangedEntryFrames` and `TestMemoScript`
also carry `//go:build browser`, needing `-tags browser` and Node, not Playwright), with
explicit `--- PASS` and no silent skips, plus the same allow-list handoff and `(8635)`
red-reporting rules as Phase 1. For every changed expectation the Result names the commit
that changed the product on purpose.

### Result (39fc5b6b4a) - 2026-12-27

Landed in `fe15bc50fb`, `bdc6c98204`, and `f52ab8878a` (merged `develop` `fcbe5ecaed` in `9e234aa5e0`, review fix `39fc5b6b4a`; test and fixture files only under `agents-plugin-tool/internal/wsdashboard/`, T0, zero production code edits per `(8635)`).

- **Repaired and verified PASS on merged head `9e234aa5e0`** (8/8 Phase 2 repaired tests passed in the 20-test `exec.locked` rerun, 255.465s total, zero skips; static guards `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestJSTestwaitRatchet`, and `go vet -tags browser ./internal/wsdashboard` all PASS on `39fc5b6b4a`):
  - `TestBoardKeepsUnchangedEntryFrames` — added `frameUnband` (`684dc15936`, `feat(whiteboard): explicit-fold-only panel persistence, per-frame iframe residency gate, Phase 1 browser fallout`).
  - `TestBoardNoteTypingBrowser` — extracted `topicNoteEntries` (`e9478df162`, `fix(mcp,wsdashboard): preserve sweep57 diagnostics and distinct board notes`).
  - `TestMemoScript` — run `testdata/memo_test.cjs` by path (`0364dc107b`, `refactor(wsdashboard): split standalone and multi-axis IIFE JS assets (Wave 2 P2-4)`).
  - `TestEntryRowsMissingBaselineBrowser` — `data-h` waits for new-hash sends and 2-frame barrier for equal-hash no-op (`c5562529c5`, `perf(dashboard): batch session region applies and defer secondary boot work`).
  - `TestPanelRowsBrowser` — dropped removed `#drsheet`, kept `#p-tickets`, logged non-204 fixture URLs (`9eb3f37f56`, `feat(wsdashboard): mount Option A+ command search and mini-assistant modal`).
  - `TestParentSessionBrowser` — `postSwap` crumb kind `swap`, kept `session-swap` elsewhere (`00c17e6d09`, `perf(dashboard): slice JSON hydration and attribute minor frames`).
  - `TestTicketMapDockBrowser` — bare `/` opens global command popup, replaced `#tkqpop` cleanup (`5fe702084a`, `feat(wsdashboard): consolidate global command shortcut ownership`); fixture gained `Config` with mini-chat 503 and user-commands 404 allowed where backend absent.
  - `TestCompanionVrmStep4Phase1Browser` — probe right of figure clear of throttle knobs (`b2eea148fe`, `feat(companion): anchor pinned-window scene fov horizontally and replace resize bars with proximity throttle knobs`; `7cd8135054` recorded same knob hit), unread driven by laptop pop (`f075b5cdc9`, `companion unread popup beside the 3D laptop`), popup anchored `laptop right + 12` with `1px` border (`51fafb233a`, `anchor companion popup beside laptop with crisp outline`), lock service bound.
- **Left red / uncounted under `(8635)` (assertions unbent):**
  - `TestBoardSnapDeckFeelBrowser` (4 pass / 2 fail) -> `261227-research-browser-red-leftovers`: stubbed `routerFrameHeights` (`9a7131ae84`, `feat(wsdashboard): mount rich router answer_html views through the main frame pipeline with deterministic teardown`; `routerFrame`/`frameUnband` not referenced) and waited for a settled canvas baseline (`8409`, no pending frame-height work + equal height across 2 rAFs). Still fails: (a) wheel reversal during frame hydration `8552 !== 8549` (`8409 + 140`, repeated alone on 2 runs); (b) Part 3 idle rAF `4 !== 0` (untouched; stacks: 1 rAF from direct `queueFrameHeight` in `assets/dashboard-frames-nav.js` + 3 from `layout-phase.js` `schedule()`; also reproduces at `9a7131ae84^` and `9a7131ae84`).
  - `TestRailNavigationBrowser` -> browser light+dark PASS (`upbtn` between `#gear` and `#camera` from `de36754531`, `feat(dashboard): unified Updates popover shell UI with Desktop card and harness helper`; `openRail` skips `#railbtn` when `data-home-rail` docks rail from `87503ee3c3`); **desktop variant stays red** on `#camera` visibility (`{hidden:true, state:"absent", caps:false, desktop:true, ready:"complete"}`) because a real shipped `DOMContentLoaded` bridge fallback exists (`agents-plugin-tool/desktop/electron/preload.cjs:11-16,726-731`, tested in `desktop/test/preload.test.cjs:320-335`, plus `testdata/tauri-0.54/update-bridge.js:32-33`), while `assets/dashboard-shell-controls.js:211-222` calls `shCamSync()` only once at script parse and on `ws-shell-route` (never on `DOMContentLoaded` or `werkschaft-update-ready`). Left red per lead directive.
  - `TestCompanionRigStudio4PaneBrowser` -> `261227-bug-rig-studio-clip-save-rejected-derived-kind`: fixed stale `!rafActive` wait while simulator plays (`9dc627fa02`, `fix(rig-studio): drive simulator from the stage frame loop`) and bound lock service (`/api/locks` 503). Deterministically fails at save: `PUT /api/companion/packs/fourpane-vrm1/clips-v2/legacy_wave` -> `400 {"error":"entry: kind is derived from the v2 clip key"}` (`assets/dashboard-companion-clip-v2.js:84` `catalog()` adds `kind`/`file` -> `assets/dashboard-companion-rig-studio-model.js:302-310` stores `rawEntry` -> `frontend/src/lib/companion-rig-studio-author/workspace-pack.ts:102-105` spreads `rawEntry` into save payload -> `companion_pack_clip_v2_catalog.go:49-52` rejects `kind`).
  - `TestSelectionNoteBrowser` -> `261227-research-browser-red-leftovers` (intermittent; do not count as repaired): logged `"i"` glyph edges `477.26..480.49` (1440px) and `95.76..98.95` (420px), shifting 2px during `.14s` `bpc-enter` animation to `476.77..480.00`; waiting for `bpc-enter` and pressing at `left + 10%` (`b6af7113e3`) yielded 1 full 1440px+420px PASS in 3 solo runs, while remaining solo runs failed intermittently at `selection-note.browser.cjs:235` (4 restored capsules missing after 30s on memo -> boardsession -> livesession), `:133` (`#quote-updated` not visible after `fetch(updates)`), and `:199` (ordinary edits not surviving reload, seen once).
- **Allow-list handoff (`(9369)`):** Allow-list file absent on base `fcbe5ecaed` (not created). When it lands, **drop** the 8 repaired Phase 2 Go tests above (20 total across Phases 1–2) and **keep**:
  - `TestGalleryGlobalPanelsBrowser` -> `261227-bug-lan-viewer-requests-local-only-routes`
  - `TestSettingsGearScopeBrowser` -> `261227-bug-settings-gear-loses-workspace-for-folded-archived-session`
  - `TestCompanionRigStudio4PaneBrowser` -> `261227-bug-rig-studio-clip-save-rejected-derived-kind`
  - `TestPreviewRegionBrowser` (`frame_embed_clip`), `TestOverlayBrokerPairedBrowser` (load-sensitive second half), `TestBoardSnapDeckFeelBrowser` (wheel reversal + Part 3 idle rAF), `TestSelectionNoteBrowser` (intermittent `:235`/`:133`/`:199`), standalone `testdata/fullscreen-width.browser.cjs` -> `261227-research-browser-red-leftovers`
  - `TestRailNavigationBrowser` (desktop `DOMContentLoaded` bridge `#camera` sync) -> keep open until desktop-bridge resync ticket/fix lands.
- **Review:** `code-review-lite` over `fcbe5ecaed..9e234aa5e0` found 1 Important (`ensurePlaywrightBrowsersPath(t)` missing before `t.Setenv("HOME", ...)` in `settings_gear_scope_browser_test.go:102`, fixed in `39fc5b6b4a`) and 1 Minor (`ticketmap-dock.browser.cjs:240`). Re-review over `fcbe5ecaed..39fc5b6b4a` recorded `clean` receipt (0 Critical, 0 Important, 1 optional Minor; no escalation signal).
- **Omitted:** Unfiltered browser shard (deferred to browser sweep lane per ticket), `-race` (test-only, no concurrency edits).
