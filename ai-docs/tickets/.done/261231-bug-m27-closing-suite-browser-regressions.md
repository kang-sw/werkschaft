---
title: "M27 마감 풀 스위트 브라우저 회귀(RTM #46 픽스처 드리프트·Gallery·Rail·AgentPopover) 수정 및 testing.md 갱신"
related:
  261230-bug-m26-closing-suite-regressions-and-wsrsrc-sync: preceding M23–M27 immediate-sweep repair (Steps 1–6 clean; M27 covers Step 7 browser regressions)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f599fd768e28b3f6
sage-review-completeness-reviewed: f599fd768e28b3f6
promoted: 2026-12-31
completed: 2026-12-31
---

# Fix M27 Closing Full-Suite Browser Regressions and Update testing.md Host Guidance

## Background

During the M27 immediate-sweep closing full-suite run on exact commit `6b0409dab06afbd27a51e2724d428fd51eba3079` (findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/0ee22f54-01-findings.md`, range `da2cc1eb034300529140f9acd57b6260e0f6b0a2..6b0409dab06afbd27a51e2724d428fd51eba3079`), `integration:large` review passed clean (`7088f621-01-findings.md`, C0/I0/M0), Steps 1–6 (frontend build/verify, package assets, partition check, all 3 `lite` shards, both `wsdev` checks) passed exit 0, and browser shards `ws-mcp`, `mcp`, and `wsagent` passed exit 0. However, Step 7 reported Critical finding `M27-C1` (reproducible unlisted browser failures) plus documentation follow-up `M27-M9`.

Cross-verification on Home Mac headless Playwright at exact SHA `6b0409dab06afbd27a51e2724d428fd51eba3079` cleanly separated remote `wsl-build` Chromium/WSLg instability (`signal: killed` / 30m shard timeouts) from real deterministic local failures:
- **Ruled out as remote-only contamination (no edits needed):**
  - Full `internal/wswhiteboard` browser shard ran locally on Home Mac and passed **39/39** (38 unlisted + 1 listed, 0 failures, 0 retries, exit 0) despite 16 remote failures on `wsl-build`.
  - All 12 non-timeout unlisted suspects from remote `dashboard 0/4` and `3/4` (`TestAccountSettingsBrowser`, `TestAppearanceUIBrowser`, `TestCardOpenBrowser`, `TestSettingsAndEmptyRootBrowser`, `TestTicketMapDockBrowser`, `TestBoardReadingRestoreBrowser`, `TestBundleBadgeSurfacesBrowser`, `TestColdInitStagingBrowser`, `TestCompactComposerBrowser`, `TestBoardChatSmallUXBrowser`, `TestAuditViewPhase3Browser`, `TestAlertHistoryBrowser`) passed **12/12** locally on Home Mac.
- **Confirmed blocking & in-envelope M27 browser regressions to repair:**
  1. **RTM #46 (`1f376b6315`) handwritten-bootstrap drift across 8 `internal/wsdashboard/testdata/` fixture files:**
     - Commit `750e6191748` added `boardOrderCheck()` reading `boardRendered?.presentation` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-anchor.js#L108-L115`) and `boardOrderFinish()` falling back to `boardJsonSection(key)` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging-keep.js#L287-L307`); commit `13f2265b755` added `view.saved.set(key, null)` on offscreen close, triggering `boardJsonSection` in `TestBoardSnapDeckP4Browser`; commit `e75ac8b6ed` intentionally deleted dial `data-held` attribute emission (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js#L301-L312`). Production includes `dashboard-board.js` and `dashboard-board-json.js` (`pages.go#L70-L72`); `dashboard-board.js#L12` declares `boardRendered`, whereas the following 8 handcrafted browser fixtures omit their respective bootstrap dependencies:
       - **Unlisted (blocking — 2 already failed locally in `dashboard 2/4`, 2 exposed in timed-out shards):**
         - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p4.browser.cjs#L245-L252` (omits `dashboard-board-json.js` → `ReferenceError: boardJsonSection is not defined` at `:1081`, reproduced locally on retry).
         - `agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-live-blank.browser.cjs#L73-L92` (loads `dashboard-board-anchor.js` without declaring `boardRendered` → `pageerror: boardRendered is not defined`, reproduced locally on retry).
         - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p3.browser.cjs#L219-L226` (loads `dashboard-board-staging.js` without `dashboard-board-json.js`).
         - `agents-plugin-tool/internal/wsdashboard/testdata/overview-translucent-overlay.browser.cjs#L99-L105` (loads `dashboard-board-staging.js` without `dashboard-board-json.js` and calls `WsBoardAnchor.captureOrder()`).
       - **Listed (same RTM #46 drift; align fixtures without modifying `scripts/browser-allow-list.txt`):**
         - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-p1-fixes.browser.cjs#L46,L161` (omits `boardRendered`).
         - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-feel.browser.cjs#L31-L37` (omits `boardRendered`).
         - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-0512.browser.cjs#L229-L238` (omits `dashboard-board-json.js`).
         - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p2.browser.cjs#L154,L252,L269` (omits `boardRendered` and still asserts removed `data-held='1'`).
  2. **`TestGalleryGlobalPanelsBrowser` S5b Promote-menu timeout (unlisted, reproduced locally in `dashboard 2/4`):**
     - `agents-plugin-tool/internal/wsdashboard/testdata/gallery-global-panels-safety.browser.cjs#L250-L266` succeeds through S1–S5a (promote-in-flight, warm swap to `livepeer`, cleanup, return), then in S5b clears globals, pins `"Swap Roundtrip"`, clicks the scratchpad menu button (`:265`), and times out at 30s waiting for `.lmenu.gal-card-menu [data-act="promote"]` (`:266`) on both initial run and retry. Retained logs do not capture runtime DOM/scroll/swap state at S5b; plausible causes include `swapToSession` only checking session identity (`gallery-global-panels.browser.cjs#L126-L131`) before yielded swap boot finishes (`dashboard-session-swap.js#L234-L246`), late scroll dismissing the menu (`cards-unit.js#L464`), or `globalWritable` / unmount state (`cards-gallery-global-panels.js#L544,L601,L632`).
  3. **`TestRailSessionRowBrowser` label mismatch (unlisted, reproduced locally in `dashboard 2/4`):**
     - `agents-plugin-tool/internal/wsdashboard/testdata/rail-session-row.browser.cjs#L87-L293` fills the New Session modal label (`모달 라벨`), gets HTTP 201 and navigates, then reads `freshsession2` initially and `freshsession8` on retry instead of `모달 라벨`. Retained logs do not capture the submitted POST JSON `body.label`, server `Session.Label` persistence/index refresh (`rail_session_row_browser_test.go#L60,L150`), or rail/header text convergence; runtime capture is needed to distinguish production label loss from a fixture readiness race.
  4. **`TestAgentBadgePopoverBrowser` lazy-tree 2s timing race (unlisted, failed remote `dashboard 1/4`) + `M27-M9` manual update (`ai-docs/manuals/testing.md#L458-L463`):**
     - `agents-plugin-tool/internal/wsdashboard/testdata/agent-popover.browser.cjs#L13-L35` asserts `[has lazy stub, has .agp-hd]` equals `[true, false]` at `:32`, but waits only for `#sbadge` without controlling `treeIdle()`'s deferred materialization (`dashboard-session-swap.js#L413-L425`): an initial 2,000 ms timer retries while hidden and may then request an idle callback with a further 2,000 ms timeout. The reported `[false, true]` result is consistent with materialization preceding the assertion; source alone does not establish a fixed page-load duration threshold.
     - `ai-docs/manuals/testing.md#L458-L463` hardcodes `TestFSPDFBrowser` to `wsdashboard` shard `2/4`, whereas the current 663-test inventory placed `TestFSPDFBrowser` in `3/4`; it also lacks M27's verified guidance that `wsdashboard` and `wswhiteboard` browser shards should run locally on Home Mac rather than `wsl-build` where remote Chromium suffers `signal: killed` / WSLg timeouts.

Because the combined repair spans >2 files across `agents-plugin-tool/internal/wsdashboard/` (fixtures and any bounded production JS/Go fix proven by runtime capture) plus `ai-docs/manuals/testing.md`, `AGENTS.md` Delegation Gate requires a ticket and `ticket-worker-elevated`.

## Decisions

All items are bounded, in-envelope immediate-sweep bug fixes and semantics-preserving test-manual updates settled autonomously under `pref.low-risk-autonomy-ci-soak-and-sweeps` (Owner 2026-12-16 11:57 KST), `## Review -> ### Immediate sweep` bounded repair authority, and `AGENTS.md` Approval Protocol (Auto-proceed: bug fixes, tests, semantics-preserving doc updates):

1. **Compatibility Tier: T0 (transparent).** Browser test fixtures, bounded dashboard UI/test lifecycle fixes, and `ai-docs/manuals/testing.md` operational guidance only; zero changes to MCP tools/arguments, `/mcp` hello, durable stores, tracker events, or config/rsrc manifests. No release-compatibility ledger row is required.
2. **RTM #46 handwritten-bootstrap alignment (8 fixture files):**
   - Add `dashboard-board-json.js` to the four staging fixtures (`board-snap-deck-p4.browser.cjs`, `board-snap-deck-p3.browser.cjs`, `overview-translucent-overlay.browser.cjs`, `board-snap-deck-0512.browser.cjs`) so `boardJsonSection` matches production `pages.go#L70-L72`.
   - Declare `boardRendered` (and any sibling `dashboard-board-anchor.js` bootstrap state required by production `dashboard-board.js#L12`) in the four anchor-only fixtures (`board-viewport-live-blank.browser.cjs`, `board-scroll-p1-fixes.browser.cjs`, `board-snap-deck-feel.browser.cjs`, `board-snap-deck-p2.browser.cjs`).
   - Update `board-snap-deck-p2.browser.cjs#L252,L269` to replace the removed `data-held='1'` check with assertions matching the shipped live-reading dial contract (`dashboard-board-dial.js#L301-L312`).
   - **Rejected:** Modifying `scripts/browser-allow-list.txt` (do not broaden or hide regressions; keep listed/unlisted membership unchanged), or reverting/weakening RTM #46's production realtime-scroll / offscreen-close / live-reading behavior in `dashboard-board-anchor.js`, `dashboard-board-staging-keep.js`, or `dashboard-board-dial.js`.
3. **`TestGalleryGlobalPanelsBrowser` S5b root-cause repair:**
   - Capture runtime DOM/menu/scroll/swap/`globalWritable` state at S5b in a local repro first, then apply the minimal root-cause fix (in production UI lifecycle if a real race/regression is proven, or in the fixture's swap-readiness barrier if `swapToSession` races yielded boot) while preserving all S1–S5b safety invariants and Promote assertions.
   - **Rejected:** Loosening or skipping the S5b Promote check, or adding raw `setTimeout` sleeps (forbidden by `rule.unified-test-wait-criteria`).
   - **Escalation boundary:** If runtime diagnosis uncovers an architectural or product-policy trade-off beyond a bounded lifecycle/fixture bug, stop and report `blocked` + `next: revise`.
4. **`TestRailSessionRowBrowser` root-cause repair:**
   - Capture the submitted POST create request (`body.label`), server/index `Session.Label`, and rail/header convergence in a local repro first, then fix the exact stage that drops or races `모달 라벨` (production modal/index/projection if data is lost, or condition-based readiness wait if the fixture reads before label projection settles) without weakening the `모달 라벨` assertion.
   - **Rejected:** Weakening the expected label assertion to accept fallback `freshsession*`, or adding raw sleeps.
   - **Escalation boundary:** If runtime diagnosis implies changing session-creation API/wire/store schemas, stop and report `blocked` + `next: revise`.
5. **`TestAgentBadgePopoverBrowser` deterministic lazy-stub verification:**
   - Eliminate the race against `treeIdle()`'s 2,000 ms `treeMaterialize()` timer in `agents-plugin-tool/internal/wsdashboard/testdata/agent-popover.browser.cjs` strictly within the test harness (e.g., verify initial stub determinism without racing a wall-clock 2s idle callback, then verify materialization on popover interaction) without disabling production lazy-tree materialization in `dashboard-session-swap.js` and without adding raw sleeps.
   - **Rejected:** Removing the lazy-stub assertion or disabling production `treeIdle()` in `dashboard-session-swap.js`.
6. **`M27-M9` (`ai-docs/manuals/testing.md#L458-L463`) dynamic PDF shard discovery and local browser host guidance:**
   - Replace the stale hardcoded `dashboard 2/4` routing note for `TestFSPDFBrowser` with dynamic discovery against each candidate's shard inventory (`selected-tests.log`, noting it shifted to `3/4` at 663 tests).
   - Document that `wsdashboard` and `wswhiteboard` browser shards should run locally on Home Mac headless Chromium for closing full suites (rather than `wsl-build`, where remote Chromium suffers `signal: killed` / WSLg timeouts), while smaller browser shards (`ws-mcp`, `mcp`, `wsagent`) and Linux-compatible `lite` Go shards remain suitable for `wsl-build`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- **Implementation dispatch:** Use `ticket-worker-elevated` under `AGENTS.md` Delegation Gate because this repair spans >2 files across `internal/wsdashboard/` and `ai-docs/manuals/testing.md`.
- **Allowlist & production-guard freeze:** Do NOT add/remove entries in `agents-plugin-tool/scripts/browser-allow-list.txt`; do NOT relax static guards or add ratchet baselines (`rule.unified-test-wait-criteria`).
- **Harness-name guard (`rule.wsagent-harness-name-guard`):** Because production Go files in `agents-plugin-tool/internal/wsdashboard/` are scanned by `harness_name_scan_test.go#L588-L614`, `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'` MUST pass before reporting done if any production Go/JS file under `internal/wsdashboard/` is edited (run unconditionally as part of verification).
- **Frontend/JS static gates:** Run `go test ./internal/frontendcontract -run '^TestFrontendSourceContract$'` and `go test ./internal/frontendcontract -run '^TestJSTestwaitRatchet$'` (plus `node frontend/build.mjs --install && git diff --exit-code` if any frontend asset changes) and `go test ./internal/wstestutil -run '^TestWindowsTestStaticGuards$'`.
- **Headless-only Home Mac (`rule.no-windowed-electron-on-home-mac`, `env.playwright-local-path`):** Run browser tests strictly headless on Home Mac using `NODE_PATH=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules`, `WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules/playwright`, `PLAYWRIGHT_BROWSERS_PATH=/Users/kang-sw/Library/Caches/ms-playwright`, `WS_REQUIRE_FRONTEND_BUILD=1`, canonicalized `TMPDIR`/`HOME`, preserved `GOCACHE`/`GOMODCACHE`, and NO XDG override for `internal/wsdashboard`.
- **Execution hygiene (`policy.exec-locked-discipline`):** Non-exclusive local `ws/exec.locked` (never `exclusive: true`) for multi-test browser runs; unlocked `ws/exec.shell` for fast narrow checks.
- **Out of scope:** Do NOT chase the 6 pre-existing listed browser failures (`AppearanceMessengerThemes`, `GalleryLaunch`, `PreviewRegion`, `ShaderPack`, `CompanionRailSeamlessOverlay`, `CompanionVrm`), do NOT touch `internal/wswhiteboard` (verified 39/39 PASS locally), and do NOT bundle unrelated `followups_backlog` items.

## Prior Art

- Production board script include order in `agents-plugin-tool/internal/wsdashboard/pages.go#L70-L76` and `boardRendered` declaration in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js#L12`.
- Fixture asset expansion map in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs#L30-L55`.
- Preceding immediate-sweep repair pattern in `261230-bug-m26-closing-suite-regressions-and-wsrsrc-sync`.

## Prior Decisions

- e75ac8b6ed (2026-12-30, commit): "The T0 UI decisions in 261230-refactor-wb-realtime-scroll-stability require live reading without a pending-update badge." — bearing: constrains
- 13f2265b75 (2026-12-30, commit): "Ticket 261230-refactor-wb-realtime-scroll-stability keeps viewed departures readable under decisions 10644 and 10648. This is a T0 UI-only correction with the existing close POST contract." — bearing: constrains
- 155c87bf37 (2026-12-30, commit): "Extracted only the scroll listener into literal add/remove calls with the same options and registration order; the other events stay in the loop. Zero behavior change." — bearing: constrains
- e8e3d42ddb (2026-12-30, commit): "Allows M27 range review and exact-SHA closing full-suite verification at 6b0409dab06afbd27a51e2724d428fd51eba3079 to run in one pooled snapshot checkout" — bearing: supports
- ed35ed92fd (2026-11-30, commit): "frameLazyTree works on a copy of the cached render, so the stub never leaks into the stream's cached region state." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names eight board fixtures, gallery-global-panels-safety.browser.cjs, rail-session-row.browser.cjs, agent-popover.browser.cjs and ai-docs/manuals/testing.md; Decisions 3-4 allow a bounded existing production lifecycle fix after runtime capture. |
| scope.surface | internal | Existing dashboard lifecycle and browser fixtures under agents-plugin-tool/internal/wsdashboard/ plus test host guidance; Decision 1 excludes MCP, hello, store, event and manifest contract changes. |
| scope.new_public_symbol | no | Decisions 2-6 align existing fixtures, assertions and existing lifecycle behavior; no new public symbol is requested. |
| scope.new_type_contract | no | Decision 1 preserves wire/store/manifest contracts; Decisions 3-4 require escalation beyond a bounded fix and prohibit session-creation schema changes. |
| scope.test_surface | existing | board_snap_deck_browser_test.go#L35-L69, board_snap_deck_0512_test.go#L10, board_viewport_live_blank_browser_test.go#L10, overview_shortcut_browser_test.go#L39, gallery_browser_test.go#L264, rail_session_row_browser_test.go#L74 and agent_popover_browser_test.go#L35 under agents-plugin-tool/internal/wsdashboard/. |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs#L20-L40 expands existing board, JSON and staging fragments; pages.go#L70-L76 supplies production ordering; assets/dashboard-board.js#L12-L13 supplies shared bootstrap state. |
| complexity.side_effect_risk | moderate | Decisions 3-4 permit existing Gallery swap/menu and Rail label lifecycle repairs after capture; agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-swap.js#L234-L246 and rail_session_row_browser_test.go#L150-L162 carry session transition and label projection effects. |
| risk.correctness | moderate | Four fixtures omit JSON and four omit boardRendered; agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging-keep.js#L287-L307 and dashboard-board-anchor.js#L108-L115 reference them; Gallery and Rail root causes still require capture. |
| risk.fit | moderate | Decisions 3-4 condition the repair location on runtime DOM/request/index evidence and require escalation on architecture, policy or schema changes; no production repair location is established yet. |
| risk.test | moderate | agents-plugin-tool/internal/wsdashboard/testdata/agent-popover.browser.cjs#L25-L33 observes lazy state without timer control; assets/dashboard-session-swap.js#L413-L425 schedules deferred materialization; Verification requires repeated headless runs and zero unlisted skips. |
| risk.security_or_contract | low | Decision 1 bounds this work to T0 internal fixture/lifecycle/manual repairs; Decisions 2-5 preserve existing safety assertions, allowlist membership and production behavior, and Decision 4 forbids API/wire/store schema changes. |

## Phases

### Phase 1: Fix M27 browser regressions, align RTM #46 board fixtures, and update testing.md

Apply all four bounded repairs cleanly on a single `impl/develop/*` branch (logical commits grouped by fix area or one cohesive commit):

1. **RTM #46 handwritten-bootstrap alignment (8 fixture files):**
   - Align `board-snap-deck-p4.browser.cjs`, `board-snap-deck-p3.browser.cjs`, `overview-translucent-overlay.browser.cjs`, and `board-snap-deck-0512.browser.cjs` to load `dashboard-board-json.js`.
   - Align `board-viewport-live-blank.browser.cjs`, `board-scroll-p1-fixes.browser.cjs`, `board-snap-deck-feel.browser.cjs`, and `board-snap-deck-p2.browser.cjs` to declare `boardRendered` (and any sibling anchor bootstrap state needed).
   - Update `board-snap-deck-p2.browser.cjs#L252,L269` from deleted `data-held='1'` to the shipped live-reading dial contract.
2. **`TestGalleryGlobalPanelsBrowser` S5b repair:**
   - Reproduce locally on Home Mac with targeted diagnostic logging to establish the exact S5b failure mechanism (swap yield completion vs scroll dismissal vs `globalWritable`/teardown), then apply the minimal root-cause fix and remove temporary diagnostic logging.
3. **`TestRailSessionRowBrowser` label repair:**
   - Reproduce locally on Home Mac with targeted diagnostic logging to establish where `모달 라벨` is lost or raced (submitted request vs server/index vs rail/header readiness), then apply the minimal root-cause fix and remove temporary diagnostic logging.
4. **`TestAgentBadgePopoverBrowser` race fix + `M27-M9` manual update:**
   - Harden `agents-plugin-tool/internal/wsdashboard/testdata/agent-popover.browser.cjs` against the 2s `treeIdle()` lazy-materialization race without weakening the lazy-stub/materialization assertions or disabling production `treeIdle()`.
   - Update `ai-docs/manuals/testing.md#L458-L463` to require dynamic `TestFSPDFBrowser` shard discovery (`selected-tests.log`) instead of hardcoded `2/4`, and document running `wsdashboard` and `wswhiteboard` browser shards locally on Home Mac for closing full suites.

#### Verification

Run locally on Home Mac from `agents-plugin-tool/` (headless Playwright env per Constraints, captured `GOCACHE`/`GOMODCACHE`, canonicalized `TMPDIR`/`HOME`, `env -u GOTMPDIR`, no XDG override for `internal/wsdashboard`, non-exclusive local `ws/exec.locked` for browser batches):

1. **Fixed unlisted browser tests (stability `-count=5`):**
   - `go test -v -tags browser -count=5 ./internal/wsdashboard -run '^(TestBoardSnapDeckP4Browser|TestBoardViewportLiveBlankBrowser|TestBoardSnapDeckP3Browser|TestBoardOverviewTranslucentOverlayBrowser|TestGalleryGlobalPanelsBrowser|TestRailSessionRowBrowser|TestAgentBadgePopoverBrowser)$'` — 100% PASS, 0 failures, 0 skips, 0 `[no tests to run]`.
2. **Aligned listed board fixtures (`-count=1` targeted check):**
   - `go test -v -tags browser -count=1 ./internal/wsdashboard -run '^(TestBoardScrollP1FixesBrowser|TestBoardSnapDeckFeelBrowser|TestBoardSnapDeck0512Browser|TestBoardSnapDeckP2Browser)$'` — report exact pass/fail outcome (confirming zero `boardRendered`/`boardJsonSection`/`data-held` errors; pre-existing unrelated listed failures, if any, must be reported transparently rather than masked).
3. **Adjacent regressions & static/contract gates:**
   - If any production JS/Go under `internal/wsdashboard/` was edited: run related Go unit tests (`go test ./internal/wsdashboard -count=1`), `node frontend/build.mjs --install && git diff --exit-code`, and verify any newly touched JS files obey file-size and wait-ratchet budgets.
   - `go test ./internal/frontendcontract -run '^(TestFrontendSourceContract|TestJSTestwaitRatchet)$' -count=1`
   - `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$' -count=1`
   - `go test ./internal/wstestutil -run '^TestWindowsTestStaticGuards$' -count=1`
   - `git diff --check` and confirm `scripts/browser-allow-list.txt` is unchanged.

### Result (63f082f76c) - 2026-12-31

Implemented the T0 repair in `cd503aef81`, `6b1b7e8e3f`, `927f7b30e6`, and
`63f082f76c`. Runtime capture preceded both Gallery and Rail fixes: Gallery
mounted writable Promote after a completed warm swap, then an unrelated board
scroll dismissed it 1.9 ms later; Rail retained the supplied label in the POST,
daemon, and refreshed index while its rail projection lagged the header.
The menu now exempts only `#bcol` scroll with an opener in `#bgal`; relevant
scroll and resize dismissal and cleanup remain intact. Rail waits on existing
label markers. All eight board fixtures have the required JSON/anchor state;
P3 also supplies the existing region-queue adapter, and P2 asserts the shipped
live-reading state and zero held-update flush. AgentPopover parks only the
tree idle callback in its harness, preserving interaction/pin materialization.
The manual discovers PDF placement from candidate inventories and documents
local headless dashboard/whiteboard closing shards.

Verification on exact `reviewed_code_head`
`63f082f76ca855f74db06f9864968d83c9467d35`:

- Seven unlisted browser tests at `-count=5`: **35 PASS, 0 FAIL, 0 SKIP**;
  each specified test passed exactly five times (525.990 s).
- Four listed board fixtures at `-count=1`: **1 PASS, 3 FAIL, 0 SKIP**.
  P1 passed (Node 3/3); 0512 retained Node 6 PASS/5 FAIL, Feel 4 PASS/2 FAIL,
  and P2 0 PASS/1 FAIL. Zero missing `boardRendered`/`boardJsonSection` or
  removed held-marker assertion errors. These residuals are not claimed fixed.
- `TestFrontendSourceContract`, `TestJSTestwaitRatchet`,
  `TestCommonCodeHasNoHarnessNameBranch`, and `TestWindowsTestStaticGuards`:
  **4 PASS, 0 FAIL, 0 SKIP**.
- `node frontend/build.mjs --install && git diff --exit-code`: PASS,
  111 bundles. Existing focused card-menu Node suite: **5 PASS**, zero skips.
- `go test -json ./internal/wsdashboard -count=1 -timeout 30m`: PASS,
  **4885 top-level PASS, 8 SKIP, 0 FAIL**; **11608 PASS** including subtests,
  1004.852 s. Skips are existing opt-in/export/subprocess fixtures. The initial
  default ten-minute run expired after 2975 passes; the model-picker wait was
  clamped to 100 ms near its deadline. Both affected tests passed independently
  (2/2), followed by the complete passing run with an adequate package deadline.
- Emitted warnings: **0** across final verification. The string
  `truncated-warning` occurs only in passing subtest names, not diagnostics.
- `git diff --check`: PASS. Browser allow-list and useralarms E2E file unchanged;
  no new wait baselines or raw sleeps; no `.verification.local/` artifacts.

Decision and known limits: the lead clarified on 2026-12-30T16:26:26Z that
unrelated listed residuals remain outside Decision 2. 0512 retains legacy badge,
full-reconciliation (6 versus 0), decoration (8 versus 1), and detached-entry
failures; Feel retains a 16 px canvas mismatch and idle-rAF 4 versus 0; P2
retains its independent `.gal-pop` page-switch failure. Recovered base excerpts
support 0512's matching failure names/counts and Feel's idle-rAF value. The
masked Feel height/P2 popup assertions lack direct unmodified-base reproduction;
source disjointness, rather than an unverified age claim, supports their accepted
separation. All four reviewers explicitly recorded this evidence limit.

Pre-review: **full**, lead-approved 2026-12-30T17:14:26Z, over
`6ed53459e6fe853b617d6c6c2fa237199a1f356d..63f082f76ca855f74db06f9864968d83c9467d35`.
Four fresh independent read-only `:large` lenses recorded clean receipts on that
code head: correctness C0/I0/M0, fit C0/I0/M1, test C0/I0/M0, performance C0/I0/M0.
The Minor notes P3's `pendingRegions` declaration follows bootstrap startup;
current synchronous boot never reads it, so it remains unchanged. All four
findings artifacts were inspected; none emitted an escalation line. No repair
round was needed. Post-review changes are strictly this ticket's result/closure.

Findings artifacts (directory
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/`):

- Correctness: `7ab1d7a7-01-findings.md`.
- Fit: `b33fff02-01-findings.md`.
- Test: `3738a106-01-findings.md`.
- Performance: `d11272b4-01-findings.md`.

Verification artifacts: the ticket-namespaced parent scratch directory
`/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/presetexitcobwebautomaker/261231-bug-m27-closing-suite-browser-regressions/`
contains `final-*.jsonl`, their exact `.head` pins,
`gallery-rail-diagnostic.log`, `gallery-card-menu-node.log`, `board-run2.log`,
and `board-base.log`. Dogfood surprise: sequential leaves reused `base.log`,
overwriting board evidence; its full exec output was also evicted. Recovered
transcript/output excerpts are preserved as `board-base.log`; later leaf and
final verification logs use area-specific names. Broad browser/race suites and
unrelated listed repairs were omitted under the bounded verification scope.
