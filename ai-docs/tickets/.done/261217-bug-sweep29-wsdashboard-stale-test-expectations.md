---
title: "스윕 29 수선: wsdashboard 화이트보드 검색 전환 후 구형 테스트 단언 3건 갱신"
related:
  261216-feat-daemon-whiteboard-json-search-api: follow-up repair for Sweep 29 stale test findings SW29-2 and SW29-1 introduced after dc561d43dfc2
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 23541c34c29e2372
sage-review-completeness-reviewed: 23541c34c29e2372
completed: 2026-12-17
---

# Sweep 29 Repair: Update Stale wsdashboard Test Expectations After Daemon Whiteboard Search Cutover

## Background

Immediate Review Sweep 29 over `c55dcee3a6fb86889582dfc8b91b7d0f616373d0..814a4c2197c38696f4e67c0f90e96451ea6bf2e6` (findings artifact `6061c974-01-findings.md`) cleared integration review across all 10 merged code units with zero cross-unit defects, but reported `outcome: fix` due to two test-only regressions traced to merge `dc561d43dfc2ab220664627f5b4d3f8e360e8469` (`261216-feat-daemon-whiteboard-json-search-api`, incorporating `e5fd4b2c80234aaeba447c25ecc38d809bbad97b`, whose commit context explicitly noted that test suites coupled to the removed client-side hydration and synchronous search-pick API were left for a separate test update):

- **`SW29-2` (Critical — declared review-sweep suite failure):** In the declared lite `wsdashboard+ws-mcp+wsagent+rest` shard (`-short`), two Go tests in `agents-plugin-tool/internal/wsdashboard` failed reproducibly across both runs:
  1. `TestToolbarPageActionHooks` (`board_toolbar_test.go:52`) still asserts an obsolete inline-subtraction substring, whereas `assets/dashboard-board.js:589-593` computes the remaining count as `left` and stringifies it.
  2. `TestOverviewPageIntegration` (`overview_test.go:15`) still asserts the obsolete synchronous `window.WsOverview.pick(topic, o)` call string, whereas `assets/dashboard-tracker-palette.js:159-176` exits a held overview asynchronously before mounting the selected topic.
- **`SW29-1` (Important — non-short Node/browser contract test failure):** `agents-plugin-tool/internal/wsdashboard/frontend-viewport-first-switch.test.js:275-276` still extracts the removed `virtualHydrateLazySearch` helper from `dashboard-board-virtual.js` and asserts that `Ctrl+F` hydrates every lazy topic, causing line 26 to fail unconditionally under `node --test` (20 passed, 1 failed) and breaking the non-short `//go:build browser` test `TestFrontendViewportFirstSwitchContracts` (`frontend_node_suites_test.go:23-28`, `board_snap_deck_test.go:11-24`).

## Decisions

- **Autonomous low-risk sweep-repair authorization (`pref.low-risk-autonomy-ci-soak-and-sweeps`):** Authorized under the Owner's 2026-12-16 11:57 KST standing directive permitting autonomous settlement of low-risk technical and announced decisions for routine review-sweep repairs without an Owner ODQ round. No production runtime behavior, user-visible UI, API surface, or compatibility tier changes.
- **Compatibility tier — T0 transparent:** Changes are strictly limited to test files under `agents-plugin-tool/internal/wsdashboard/` (`board_toolbar_test.go`, `overview_test.go`, `frontend-viewport-first-switch.test.js`). Production binaries, embedded assets, on-disk formats, and wire schemas are unchanged; old and new binaries behave identically.
- **`SW29-2` Go test contract alignment (`board_toolbar_test.go`, `overview_test.go`):**
  - Verify against `assets/dashboard-board.js:589-593` and `assets/dashboard-tracker-palette.js:159-176` that the current production flow accurately computes/stringifies the remaining count (`left`) and exits a held overview asynchronously before landing on the selected topic.
  - Replace the obsolete literal substring expectations in `TestToolbarPageActionHooks` and `TestOverviewPageIntegration` with assertions that validate the current `dc561d43` remaining-count and async overview-exit-before-landing flow without coupling to removed syntax.
  - **Rejected:** Reverting `assets/dashboard-board.js` or `assets/dashboard-tracker-palette.js` to pre-`dc561d43` strings (would regress daemon whiteboard search cutover and async overview teardown); deleting or weakening `TestToolbarPageActionHooks` or `TestOverviewPageIntegration` (would drop contract coverage).
- **`SW29-1` viewport contract test alignment (`frontend-viewport-first-switch.test.js`):**
  - Remove the stale `virtualHydrateLazySearch` helper extraction and board-wide lazy-topic hydration assertion from the `Ctrl+F` / navigation case in `agents-plugin-tool/internal/wsdashboard/frontend-viewport-first-switch.test.js`.
  - Update that case to verify selected-topic navigation independent of the near window under the post-`dc561d43` target-hold contract (`WsBoardVirtual.holdTarget` / single-target landing without bulk lazy hydration), keeping the existing `boardJump` and `anchorRestore` checks intact.
  - **Rejected:** Reintroducing `virtualHydrateLazySearch` into `dashboard-board-virtual.js` (violates `261216-feat-daemon-whiteboard-json-search-api` Phase 2, which eliminated client-side corpus hydration on search); skipping or removing the out-of-window navigation test case.
- **Test-only scope boundary:** Do not edit production assets under `agents-plugin-tool/internal/wsdashboard/assets/` or `agents-plugin-tool/frontend/`. If verification reveals an actual production defect in the `dc561d43` remaining-count, overview-exit, or selected-topic navigation behavior, stop and escalate for ticket revision rather than silently modifying production code.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`): no new `time.Sleep`, `time.After`, raw timers, per-test JS timeout literals, or fixed sleeps; pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`; do not introduce `exec.Command("node")` outside `//go:build browser`.
- Preserve Go 1.23.0 module compatibility and Windows cross-compilation (`GOOS=windows GOARCH=amd64 go test -c ./internal/wsdashboard`).
- Scope is strictly bounded to the 3 test files in `agents-plugin-tool/internal/wsdashboard/`: `board_toolbar_test.go`, `overview_test.go`, and `frontend-viewport-first-switch.test.js`.

## Prior Decisions

- 261216-feat-daemon-whiteboard-json-search-api (2026-12-16, Decisions (5010); commit e5fd4b2c8023 AI Context): "A jump holds only its target topic resident (WsBoardVirtual.holdTarget); every other topic stays evictable. … Tests are a separate change by assignment" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 changes board_toolbar_test.go, overview_test.go, and frontend-viewport-first-switch.test.js under agents-plugin-tool/internal/wsdashboard/. |
| scope.surface | internal | Test assertions within wsdashboard; Decisions exclude production assets and API changes. |
| scope.new_public_symbol | no | Phase 1 updates existing tests only; no production exports. |
| scope.new_type_contract | no | Existing test assertions change; no production type or signature changes. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/board_toolbar_test.go#L31-L58; overview_test.go#L8-L25; frontend-viewport-first-switch.test.js#L271-L279. |
| complexity.reuse_points | confirmed | Existing mustAsset and extractFunc helpers; runNodeTestSuite in agents-plugin-tool/internal/wsdashboard/board_snap_deck_test.go#L11-L26. |
| complexity.side_effect_risk | low | Explicit three-test-file scope excludes runtime assets and shared stores. |
| risk.correctness | moderate | Replacement assertions must preserve remaining-count computation and async exit-before-mount ordering; assets/dashboard-board.js#L589-L594 and assets/dashboard-tracker-palette.js#L159-L176 under agents-plugin-tool/internal/wsdashboard/. |
| risk.fit | low | Decisions settle test-only alignment with the landed search cutover and preserve boardJump and anchorRestore checks. |
| risk.test | moderate | The missing-helper case fails before navigation assertions; replacement coverage must exercise target-only navigation, and its Go wrapper skips under short mode. |
| risk.security_or_contract | low | Only test expectations change; Decisions exclude production binaries, API surfaces, formats, and schemas. |

## Phases

### Phase 1: Update Stale wsdashboard Go and Node Test Expectations for Daemon Search Cutover

#### Goals

1. **Verify and repair `SW29-2` Go test assertions (`board_toolbar_test.go`, `overview_test.go`):**
   - Inspect `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js` (remaining count `left` calculation and stringification) and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-tracker-palette.js` (async held-overview exit before topic landing) to confirm production behavior matches the `dc561d43` contract.
   - Update `TestToolbarPageActionHooks` in `agents-plugin-tool/internal/wsdashboard/board_toolbar_test.go` to verify the current remaining-count hook behavior instead of the obsolete inline-subtraction string.
   - Update `TestOverviewPageIntegration` in `agents-plugin-tool/internal/wsdashboard/overview_test.go` to verify the current asynchronous overview-exit-before-landing handoff instead of the obsolete `window.WsOverview.pick(topic, o)` string.
2. **Verify and repair `SW29-1` Node viewport-switch contract test (`frontend-viewport-first-switch.test.js`):**
   - Inspect `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` and `agents-plugin-tool/internal/wsdashboard/frontend-viewport-first-switch.test.js` around the removed `virtualHydrateLazySearch` extraction.
   - Update the `Ctrl+F` / selected-topic navigation case so it no longer extracts or depends on `virtualHydrateLazySearch`, verifies selected-topic navigation independent of the near window without hydrating every lazy topic, and preserves the existing `boardJump` and `anchorRestore` assertions intact.
3. **Keep production assets untouched:** Confirm `git diff --name-only` is limited to the 3 test files (`board_toolbar_test.go`, `overview_test.go`, `frontend-viewport-first-switch.test.js`) plus the ticket closure file.

#### Verification

- From `agents-plugin-tool/`:
  - `go test -race -count=1 -run 'TestToolbarPageActionHooks|TestOverviewPageIntegration' ./internal/wsdashboard`
  - `go test -short -count=1 ./internal/wsdashboard`
  - `node --test internal/wsdashboard/frontend-viewport-first-switch.test.js` (all cases passing, 0 failed)
  - `go test -tags browser -count=1 -run TestFrontendViewportFirstSwitchContracts ./internal/wsdashboard`
  - Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` to confirm zero new static-guard or wait-criteria violations.
  - Cross-OS compile check: `GOOS=windows GOARCH=amd64 go test -c ./internal/wsdashboard` (remove the generated `.test.exe` binary after check).

### Result (9beaebcd90) - 2026-12-17

- SW29-2 now checks that `morphBoard` clamps the remaining count before writing `String(left)` and that `palettePick` waits for a held overview to exit before loading, mounting and revealing the selection. Either landing path follows reveal.
- SW29-1 now runs the palette and target-hold helpers in a Node VM with stubbed loading and mounting. The test checks the selected section's identity at landing, hold release, and zero near-window queries or bulk hydration calls. The `boardJump` and `anchorRestore` assertions are unchanged. In-memory probes that bypassed overview exit or added bulk hydration each failed as expected.
- All Phase 1 checks passed with zero warnings. Both focused Go race tests passed, and the dashboard short suite passed in 216.941s. Direct Node and browser-tagged Go runs each passed 21 cases with zero skips. The Go and JS wait ratchets and Windows static guards passed. The Windows amd64 compile produced a PE32+ executable, removed after verification.
- Lite review of `13b279ba6c05d41cc1f9666c6d0ba72c8eb1d781..9beaebcd9027010ea1e90a77c702cc9eac0cc8d6` found no issues. The diff covered only the three specified test files. Production assets and compatibility remain unchanged.
