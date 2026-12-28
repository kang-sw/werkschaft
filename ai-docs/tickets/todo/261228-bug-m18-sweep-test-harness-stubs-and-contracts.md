---
title: "M18 스윕 테스트 하네스 스텁·계약 단언 및 크로스 OS 하단바 단계 테스트 수선"
---

# M18 Sweep Test Harness Stubs, Contract Assertions, and Cross-OS Bottom-Bar Stage Test Repair

## Background

The M18 parallel snapshot range review (`216b9a0890605f118515be37f54b2eb337dd0c82..f4b7049b17f35bae1f46dc1e43453fac4cb1a20e`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/686d6f34-01-findings.md`) cleared all five `:large` code/integration review lenses with 0 Critical and 0 Important findings, but failed the non-waivable declared-suite gate (`M18-C1`, `status: blocked`, `outcome: fix`, `stamps: none`).

Static root-cause audit (`id:patientgrandmaresoluteaffection`) and direct Home Mac headless verification (`id:perennialbolsterbaffleriveter`) confirmed **zero production bugs** behind the suite assertion failures — every concrete assertion failure is test-harness or test-contract drift across four areas:

1. **Missing `rollingHosts` stub in extracted whiteboard stream browser harnesses:** Production declares `rollingHosts` inside the concatenated `wswhiteboard` IIFE (`stream.js` -> `stream-panels.js`, ordered in `wswhiteboard/render_assets.go`). Since `4d36673190`, `stream-navigation-init.js`'s `init` `ResizeObserver` reads `rollingHosts`. Extracted harnesses that splice only `init` with hand-written stubs (`wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` `historySource(false)` and `wsdashboard/testdata/board-scroll-stability.browser.cjs`) lack `var rollingHosts = new Map();`, throwing `ReferenceError: rollingHosts is not defined` in `TestBoardCenterAnchorBrowser` and latent board-scroll browser tests.
2. **Missing `stagedActions` / `validStagedActions` / `returnedStagedActions` stubs in Go-inline browser test preludes:** Production declares `var stagedActions` and `validStagedActions` inside the concatenated `dashboard.js` IIFE (`wsdashboard/assets/dashboard-composer.js`, ordered in `wsdashboard/pages.go`). Commits `b2802956c6` and `5dd13eafb5` added `stagedActions`, `validStagedActions`, and `returnedStagedActions` calls across `composer-send.js`, `composer-restore.js`, `session-swap.js` (`holdsDraft`), `drafts-recovery.js` (`readDraft`), `drafts-store.js`, and related fragments. Go-inline browser tests that extract individual functions via `composerSendSource`, `railDraftPrelude`, `stream_page_browser_test.go`, and `restoreHeldNow` harnesses were not updated, causing `ReferenceError` failures in `TestComposerBoardIncarnation`, `TestUserMessageComposerSendsBrowserOffset`, `TestPageAssetsSwapSkewGuardAndDeferredReloadSessionResetAndRepoDrafts`, `TestRailDraftLeaveGuard`, and downstream cascades in `TestComposerCarriesWebPicks` and `TestInsightsComposerCommand` (plus latent unrun shard failures).
3. **Intentional production contract updates not reflected in two Go unit tests:**
   - `wswhiteboard/assets/page.tmpl` (commit `f211e93632`, approved v3 rubber-stamp header) intentionally inserts `<span class="wb-stamp-active" ...>` between the topic title `tname` and `<span class="dw">` for open topics; `wswhiteboard/deps_render_test.go` still asserts `class="tname" title="Work">Work</span><span class="dw">` directly for open topics (`unresolved` and `waiters-only` subtests), while the closed `ready` subtest remains valid.
   - `wsdashboard/inbox_routes.go` (commit `62ab866abf`) intentionally includes `"stagedActions"` in the cancel-response grouping JSON consumed by composer restore; `wsdashboard/selections_routes_test.go` still rejects `"stagedActions"` as an unlisted key in its cancel-response allow-list.
4. **Cross-OS host font-metrics drift in `TestIdeShellPhase2BottomBarJS/botWatchStages`:** `TestIdeShellPhase2BottomBarJS` passes cleanly on Home Mac (`47.452s`), but fails on `wsl-build` Ubuntu Linux strictly on hardcoded `states from wide to narrow` sequence expectations (`alert, capped cell` reaches `CIPMK` at `w=370` under Linux default fonts instead of stopping at `CIPM`), with no `botWatch stays at` or `geometry in state` failure and no range commits touching `rail.js` or footer CSS.

## Decisions

All scope and technical decisions below are authorized under Owner standing authorization (`pref.low-risk-autonomy-ci-soak-and-sweeps`, 2026-12-16) and `### Immediate sweep` autonomous single-round sweep repair rules, grounded in already-landed production contracts and M18 findings `686d6f34-01-findings.md`:

- **Strictly test-only repair (zero production edits):** Do not modify production `assets/`, `rail.js`, `page.tmpl`, `inbox_routes.go`, or CSS. All production behaviors are verified intentional and correct; no frontend bundle rebuild or package asset codegen is required.
- **Stub missing globals at shared harness helpers and all inline extraction sites:**
  - Add `var rollingHosts = new Map();` to `historySource(false)` in `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` and to `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-stability.browser.cjs`.
  - Add `var stagedActions = [];` and `function validStagedActions(x) { return x || []; }` inside `composerSendSource` (`agents-plugin-tool/internal/wsdashboard/composer_toast_browser_test.go`) so all callers of `composerSendSource` receive them consistently.
  - Add `returnedStagedActions` (either extracted via `composerFunc` or stubbed as `function returnedStagedActions() { return []; }`) plus `stagedActions`/`validStagedActions` where absent at all `restoreHeldNow` sites (`board_incarnation_browser_test.go`, `capture_bundles_test.go`, `note_images_test.go`, `slash_command_browser_test.go`), `stream_page_browser_test.go` draft harness blocks, `railDraftPrelude` in `railscript_test.go`, and any additional Go/CJS browser test harnesses surfaced when executing the full affected composer/draft/restore/board-scroll test set (including `daemon_reload_browser_test.go`, `composer_chip_fixture_test.go`, `composer_chip_navigation_browser_test.go`, `topicnote_chip_test.go`).
- **Update the two intentional Go contract tests without weakening assertions:**
  - In `agents-plugin-tool/internal/wswhiteboard/deps_render_test.go`, update only the open-topic assertion (`unresolved` / `waiters-only`) to assert `...>Work</span><span class="wb-stamp-active"` and `</span></span><span class="dw">` while leaving the closed-topic (`ready`) assertion unchanged.
  - In `agents-plugin-tool/internal/wsdashboard/selections_routes_test.go`, add `"stagedActions"` to the cancel-response grouping metadata allow-list.
- **Stabilize `TestIdeShellPhase2BottomBarJS/botWatchStages` across macOS and Linux without weakening geometry invariants:** Inspect the exact 3 failing jobs in `testdata/bottom-bar-stages.browser.cjs` on `wsl-build` Linux and fix the cross-OS font-metric assumption deterministically (e.g., deterministic font metrics / invariant-based stage progression checks) while strictly preserving `oracle()`, `reach`, `settle`, `faults()` (zero overlap/scroll/clipping), `botFit` fallback, and 16px hysteresis return assertions on BOTH macOS and Linux. If reproducing on `wsl-build` reveals an actual `rail.js`/CSS layout defect instead of font-metric stage order, stop and escalate rather than patching production CSS silently.
- **Rejected alternatives:**
  - *Modifying production JS/CSS/Go routes to satisfy stale test stubs or allow-lists:* rejected because production IIFE declarations (`rollingHosts`, `stagedActions`, `validStagedActions`), `wb-stamp-active` markup (`f211e93632`), and `"stagedActions"` JSON response (`62ab866abf`) are intentional landed contracts.
  - *Adding `TestIdeShellPhase2BottomBarJS/botWatchStages` to the excused-red list or weakening `faults()`/`oracle()` assertions:* rejected because `testing.md` forbids adding new ratchet/excused baselines for fixable cross-OS test assumptions.
  - *Bundling M18 Minor doc follow-ups (`AGENTS.md:75`, `README.md:160`, `release-compatibility.md:158`) into this commit:* rejected to keep the M18-C1 repair commit a single logical test-repair unit.

## Constraints

- **Compatibility tier:** N/A (test-only; zero shipped protocol, store, manifest, or runtime surface changes).
- **Conventions & guardrails:**
  - Follow `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/shipped-surface-boundary.md`, and `rule.unified-test-wait-criteria` (no new raw sleeps/timers, no new ratchet baselines, pass `TestTestwaitRatchet`, `TestJSTestwaitRatchet`, `TestWindowsTestStaticGuards`).
  - Follow `rule.no-windowed-electron-on-home-mac` (headless Playwright only via durable `NODE_PATH` / `WS_PLAYWRIGHT_MODULE` / `PLAYWRIGHT_BROWSERS_PATH`).
  - Follow `wsl-build` tonight cap (`<=4 cores`, `<=6 GB` RAM, `GOMAXPROCS=4`, no parallel multi-package whole-package `-race`, no `exclusive: true`).
  - Follow `AGENTS.md` `### Delegation Gate`: `>2` files across `wsdashboard`/`wswhiteboard` requires a ticketed `ticket-worker-elevated` run.
  - Follow `### Immediate sweep`: repair on `impl/develop/*` branch with independent `:large` `Mode: full` targeted repair re-review citing `Retry: /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/686d6f34-01-findings.md` so the merge satisfies both `pre_review: full` and M18 sweep repair closure.

## Phases

### Phase 1: Repair M18-C1 test-harness stubs, contract assertions, and cross-OS bottom-bar stage test

**Goal:** Eliminate every concrete assertion failure in M18-C1 (plus latent unrun browser-shard harnesses with the same missing-stub pattern) and ensure deterministic cross-OS passes for `TestIdeShellPhase2BottomBarJS/botWatchStages` on both Home Mac and `wsl-build` Linux, with zero production edits.

**Scope:**
1. Add `var rollingHosts = new Map();` to `board-scroll-update-boundary-fixture.cjs` (`historySource(false)`) and `board-scroll-stability.browser.cjs`, and verify no other extracted `wswhiteboard` `init` browser harness is missing `rollingHosts`.
2. Add `stagedActions` / `validStagedActions` / `returnedStagedActions` stubs to `composerSendSource` (`composer_toast_browser_test.go`), `railDraftPrelude` (`railscript_test.go`), `stream_page_browser_test.go` draft blocks, all `restoreHeldNow` fixtures (`board_incarnation_browser_test.go`, `capture_bundles_test.go`, `note_images_test.go`, `slash_command_browser_test.go`), and any other inline composer/draft/restore browser harness in `wsdashboard` or `wswhiteboard` that fails when executed.
3. Update `wswhiteboard/deps_render_test.go` (open-topic `wb-stamp-active` markup while preserving closed-topic assertion) and `wsdashboard/selections_routes_test.go` (allow `"stagedActions"` in cancel-response metadata).
4. Reproduce `TestIdeShellPhase2BottomBarJS/botWatchStages` on `wsl-build` Linux (single targeted `-run '^TestIdeShellPhase2BottomBarJS$'`), confirm all 3 failing jobs are host-font sequence drift (zero `rail.js`/CSS layout/faults bug), and fix `testdata/bottom-bar-stages.browser.cjs` deterministically so it passes on BOTH Home Mac and `wsl-build` Linux without weakening `oracle()`, `reach`, `settle`, `faults()`, or `botFit` invariants.

**Deferred scope:**
- M18 Minor doc baseline updates (`AGENTS.md:75`, `README.md:160/:168`, `release-compatibility.md:158`) — handled in a separate small doc housekeeping commit.
- `TestHUDOrgChartBrowser` flaky follow-up (`M18-M3`) — tracked in backlog.
- `wsl-build` pre-command sync failure infrastructure investigation (Dogfood `#615`) and full-suite Node PATH env alignment (`Pi real-process` / `TestTrackerScrollSchedulerVM`) — tracked separately as infra/ops.

**Verification boundary (all required before RTM):**
- `go test -count=1 -v -run '^TestDependencyPopoverRenderStates$' ./internal/wswhiteboard` -> PASS.
- `go test -count=1 -v -run '^TestSelectionTextTransportLifecycle$' ./internal/wsdashboard` -> PASS.
- Full targeted browser run on Home Mac (headless Playwright, non-exclusive `exec.locked`) covering ALL M18-C1 browser failures AND every latent composer/draft/restore/board-scroll browser test (`TestBoardCenterAnchorBrowser`, `TestBoardScrollUpdateBoundaryBrowser`, `TestBoardScrollStability*`, `TestComposerBoardIncarnation`, `TestComposerCarriesWebPicks`, `TestComposerToast*`, `TestComposerOutbox*`, `TestComposerChip*`, `TestConversationFollow*`, `TestInsightsComposerCommand`, `TestSlashCommand*`, `TestUserMessageComposerSendsBrowserOffset`, `TestPageAssetsSwapSkewGuardAndDeferredReloadSessionResetAndRepoDrafts`, `TestRailDraftLeaveGuard`, `TestCaptureBundles*`, `TestNoteImages*`, `TestTopicNoteChip*`, `TestDaemonReload*`, `TestSelectionComposer*`) -> ALL PASS, 0 skips.
- `go test -tags browser -count=1 -v -run '^TestIdeShellPhase2BottomBarJS$' ./internal/wsdashboard` -> PASS on **BOTH** Home Mac AND `wsl-build` Linux (single targeted test under 4-core cap).
- Static & contract guards: `TestTestwaitRatchet`, `TestJSTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestFrontendSourceContract`, `go vet -tags browser ./internal/wsdashboard ./internal/wswhiteboard` -> ALL PASS.
- Confirm `git diff --name-only` touches strictly test files (`*_test.go` / `testdata/*`), zero production assets or Go source files.
- Independent `:large` `Mode: full` review (`pre_review: full`) over `<base>..<head>` citing M18 findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/686d6f34-01-findings.md` with 0 Critical / 0 Important.
