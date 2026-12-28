---
title: "M18 스윕 테스트 하네스 스텁·계약 단언 및 크로스 OS 하단바 단계 테스트 수선"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 46a2034760ec9462
sage-review-completeness-reviewed: 46a2034760ec9462
promoted: 2026-12-28
completed: 2026-12-28
---

# M18 Sweep Test Harness Stubs, Contract Assertions, and Cross-OS Bottom-Bar Stage Test Repair

## Background

The M18 parallel snapshot range review (`216b9a0890605f118515be37f54b2eb337dd0c82..f4b7049b17f35bae1f46dc1e43453fac4cb1a20e`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/686d6f34-01-findings.md`) cleared all five `:large` code/integration review lenses with 0 Critical and 0 Important findings, but failed the non-waivable declared-suite gate (`M18-C1`, `status: blocked`, `outcome: fix`, `stamps: none`).

Lead-provided static root-cause audit (`id:patientgrandmaresoluteaffection`) and direct Home Mac headless verification (`id:perennialbolsterbaffleriveter`) report **zero identified production bugs** behind the suite assertion failures and attribute the concrete failures to test-harness or test-contract drift across four areas; Phase 1 still requires reproducing the Linux bottom-bar diagnosis:

1. **Missing `rollingHosts` stub in extracted whiteboard stream browser harnesses:** Production declares `rollingHosts` in `wswhiteboard/assets/stream.js:81` inside the concatenated `wswhiteboard` IIFE (fragment order in `wswhiteboard/render_assets.go`). Since `4d36673190`, `stream-navigation-init.js`'s `init` `ResizeObserver` reads `rollingHosts`. Extracted harnesses that splice only `init` with hand-written stubs (`wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` `historySource(false)` and `wsdashboard/testdata/board-scroll-stability.browser.cjs`) lack `var rollingHosts = new Map();`, throwing `ReferenceError: rollingHosts is not defined` in `TestBoardCenterAnchorBrowser` and latent board-scroll browser tests.
2. **Missing `stagedActions` / `validStagedActions` / `returnedStagedActions` stubs in Go-inline browser test preludes:** Production declares `var stagedActions` and `validStagedActions` inside the concatenated `dashboard.js` IIFE (`wsdashboard/assets/dashboard-composer.js`, ordered in `wsdashboard/pages.go`). Commits `b2802956c6` and `5dd13eafb5` added `stagedActions`, `validStagedActions`, and `returnedStagedActions` calls across `composer-send.js`, `composer-restore.js`, `session-swap.js` (`holdsDraft`), `drafts-recovery.js` (`readDraft`), `drafts-store.js`, and related fragments. Go-inline browser tests that extract individual functions via `composerSendSource`, `railDraftPrelude`, `stream_page_browser_test.go`, and `restoreHeldNow` harnesses were not updated, causing `ReferenceError` failures in `TestComposerBoardIncarnation`, `TestUserMessageComposerSendsBrowserOffset`, `TestPageAssetsSwapSkewGuardAndDeferredReloadSessionResetAndRepoDrafts`, `TestRailDraftLeaveGuard`, and downstream cascades in `TestComposerCarriesWebPicks` and `TestInsightsComposerCommand` (plus latent unrun shard failures).
3. **Intentional production contract updates not reflected in two Go unit tests:**
   - `wswhiteboard/assets/page.tmpl` (commit `f211e93632`, approved v3 rubber-stamp header) intentionally inserts `<span class="wb-stamp-active" ...>` between the topic title `tname` and `<span class="dw">` for open topics; `wswhiteboard/deps_render_test.go` still asserts `class="tname" title="Work">Work</span><span class="dw">` directly for open topics (`unresolved` and `waiters-only` subtests), while the closed `ready` subtest remains valid.
   - `wsdashboard/inbox_routes.go` (commit `62ab866abf`) intentionally includes `"stagedActions"` in the cancel-response grouping JSON consumed by composer restore; `wsdashboard/selections_routes_test.go` still rejects `"stagedActions"` as an unlisted key in its cancel-response allow-list.
4. **Cross-OS host font-metrics drift in `TestIdeShellPhase2BottomBarJS/botWatchStages`:** `TestIdeShellPhase2BottomBarJS` passes cleanly on Home Mac (`47.452s`), but fails on `wsl-build` Ubuntu Linux strictly on hardcoded `states from wide to narrow` sequence expectations (`alert, capped cell` reaches `CIPMK` at `w=370` under Linux default fonts instead of stopping at `CIPM`), with no `botWatch stays at` or `geometry in state` failure and no range commits touching `rail.js` or footer CSS.

**Source grounding (2026-12-28):** Paths below are relative to `agents-plugin-tool/internal/`.

- `rollingHosts` is declared in `wswhiteboard/assets/stream.js#L81` and read by the extracted observer in `wswhiteboard/assets/stream-navigation-init.js#L103-L111`. The missing-stub branches are `wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs#L169-L178` and `wsdashboard/testdata/board-scroll-stability.browser.cjs#L68-L86`; `historySource(true)` at fixture lines 163–168 loads the complete stream.
- `stagedActions` / `validStagedActions`: `wsdashboard/assets/dashboard-composer.js#L18-L24`; `returnedStagedActions`: `wsdashboard/assets/dashboard-composer-restore.js#L100-L103`. `composerFunc` / `composerSendSource`: `wsdashboard/composer_toast_browser_test.go#L13-L41`, `#L75-L90`; `railDraftPrelude`: `wsdashboard/railscript_test.go#L759-L800`.
- Three `holdsDraft` extraction blocks need coverage: `wsdashboard/stream_page_browser_test.go#L297-L310`, `#L425-L449`, and `#L575-L592`, belonging to `TestPageReloadsOnOtherAssets`, `TestPageAssetsSwapSkewGuardAndDeferredReload`, and its `SessionResetAndRepoDrafts` variant.
- Open-topic markup / assertion: `wswhiteboard/assets/page.tmpl#L45`, `wswhiteboard/deps_render_test.go#L58-L60`; closed-topic assertion: `deps_render_test.go#L28-L35`. Cancel grouping / allow-list: `wsdashboard/inbox_routes.go#L549`, `wsdashboard/selections_routes_test.go#L112-L117`.
- Bottom-bar cases / sequence assertions: `wsdashboard/testdata/bottom-bar-stages.browser.cjs#L210-L235`, `#L289-L305`; `reach` / `settle`: `#L263-L283`; explicit 16px return assertions: `#L322-L331`. Those explicit 16px assertions run only for non-alert cases; alert cases retain the oracle margin and boundary/jump checks.
- `daemon_reload_browser_test.go#L80` stubs `holdsDraft` itself; chip fixtures extract `renderChips`, whose staged hook is optional (`assets/dashboard-composer.js#L632`); topic-note fixtures use `selection_composer_test.go#L281-L333`, which includes composer declarations. These remain audit/verification surfaces, rather than confirmed missing-stub edit sites.
- M18 findings `686d6f34-01-findings.md#L99-L118` record observed failures and retry exhaustion. Cascades in web-pick / Insights tests are inferred from their `composerSendSource` callers, not separately diagnosed in that artifact. The exact three failing bottom-bar job identities, Linux `w=370` trace, and Mac timing above are lead-provided audit/verification reports; reproduce them during Phase 1 rather than treating them as a new local run. The findings artifact alone does not identify all three job names.
- Shared board-scroll fixture consumers: `wsdashboard/testdata/board-idle-panel.browser.cjs#L4`, `board-reading-restore.browser.cjs#L3`, `board-viewport-nav-bounce.browser.cjs#L8`, `board-center-anchor.browser.cjs#L8`, and `board-scroll-update-boundary.browser.cjs#L5`; the viewport-nav suite runs under `wsdashboard/board_scroll_update_boundary_browser_test.go#L10-L13`.
- Landed provenance resolved to `.done/`: `261228-feat-wb-topic-rubber-stamp-and-staged-composer-actions` (both phases have results), `261226-bug-footer-left-right-overlap-narrow-breakpoints`, `261227-chore-browser-test-stale-expectations-batch-2`, and `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` (all phases have results). These are existing contract/procedure provenance, not unlanded implementation dependencies.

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
- **Existing extraction boundary:** The approved empty-action stubs apply to fixtures with no staged-action inputs. If a discovered fixture exercises staged actions, extract the real `validStagedActions` / `returnedStagedActions` and their sibling dependencies through `composerFunc` so incarnation and shape filtering remains exercised; do not use the no-action stub for those cases. Existing harness convention: `agents-plugin-tool/internal/wsdashboard/composer_toast_browser_test.go#L20-L21`.
- **Existing bottom-bar assertion boundary:** The literal stage-sequence assertions at `testdata/bottom-bar-stages.browser.cjs#L294-L295` independently check the oracle-derived sweep. Either permitted stabilization technique must retain an independent expected-stage check; deriving expected sequences or invariants from the same oracle would weaken the existing assertions and is outside the confirmed repair boundary.
- **Rejected alternatives:**
  - *Modifying production JS/CSS/Go routes to satisfy stale test stubs or allow-lists:* rejected because production IIFE declarations (`rollingHosts`, `stagedActions`, `validStagedActions`), `wb-stamp-active` markup (`f211e93632`), and `"stagedActions"` JSON response (`62ab866abf`) are intentional landed contracts.
  - *Adding `TestIdeShellPhase2BottomBarJS/botWatchStages` to the excused-red list or weakening `faults()`/`oracle()` assertions:* rejected because `testing.md` forbids adding new ratchet/excused baselines for fixable cross-OS test assumptions.
  - *Bundling M18 Minor doc follow-ups (`AGENTS.md:75`, `README.md:160`, `release-compatibility.md:158`) into this commit:* rejected to keep the M18-C1 repair commit a single logical test-repair unit.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Compatibility tier:** N/A (test-only; zero shipped protocol, store, manifest, or runtime surface changes).
- **Conventions & guardrails:**
  - Follow `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/shipped-surface-boundary.md`, and `rule.unified-test-wait-criteria` (no new raw sleeps/timers, no new ratchet baselines, pass `TestTestwaitRatchet`, `TestJSTestwaitRatchet`, `TestWindowsTestStaticGuards`).
  - Follow `rule.no-windowed-electron-on-home-mac` (headless Playwright only via durable `NODE_PATH` / `WS_PLAYWRIGHT_MODULE` / `PLAYWRIGHT_BROWSERS_PATH`).
  - Follow `wsl-build` 2026-12-28 M18 verification cap (`<=4 cores`, `<=6 GB` RAM, `GOMAXPROCS=4`, no parallel multi-package whole-package `-race`, no `exclusive: true`).
  - Follow `AGENTS.md` `### Delegation Gate`: `>2` files across `wsdashboard`/`wswhiteboard` requires a ticketed `ticket-worker-elevated` run.
  - Follow `### Immediate sweep`: repair on `impl/develop/*` branch with independent `:large` `Mode: full` targeted repair re-review citing `Retry: /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/686d6f34-01-findings.md` so the merge satisfies both `pre_review: full` and M18 sweep repair closure.

## Prior Decisions

- f211e93632 (2026-12-28, commit): "Use the approved v3 header for open topics, including those without asks." — bearing: constrains
- 62ab866abf (2026-12-28, commit): "Constraint: an action may commit only on a turn the Lead receives, so router candidates, board targets, route verdicts and inbox admission each refuse it independently." — bearing: constrains
- 361f166389 (2026-12-27, commit): "botFit can no longer be the oracle for botWatch, because it knows neither the 16px label return margin nor the alert-cap exception." — bearing: constrains
- 3fa7ac39d2 (2026-12-27, commit): "Keep botFit as the synchronous overflow fallback." — bearing: constrains
- 45941087b4 (2026-12-23, commit): "The extracted send pipeline now consults preRouterEligible before arming its timer." — bearing: supports
- 735cd2cfd8 (2026-12-17, commit): "Phase 2 is limited to reproducing and repairing broken test harnesses." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names existing wsdashboard test files and testdata fixtures plus wswhiteboard/deps_render_test.go. |
| scope.surface | cross-module | agents-plugin-tool/internal/wsdashboard and agents-plugin-tool/internal/wswhiteboard test packages; production assets are read-only inputs. |
| scope.new_public_symbol | no | Phase 1 changes test-only declarations and assertions; Decisions prohibit production edits. |
| scope.new_type_contract | no | Existing production contracts are retained; inbox_routes.go#L549 supplies the already-landed stagedActions response key. |
| scope.test_surface | existing | composer_toast_browser_test.go#L75-L90; deps_render_test.go#L58-L60; selections_routes_test.go#L112-L117; testdata/bottom-bar-stages.browser.cjs#L210-L235, all under agents-plugin-tool/internal. |
| complexity.reuse_points | confirmed | wsdashboard/composer_toast_browser_test.go#L13-L41 and #L75-L90; wsdashboard/railscript_test.go#L759-L800; wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs#L162-L178. |
| complexity.side_effect_risk | low | Decisions restrict edits to existing *_test.go and testdata files; no production source, bundle, route, CSS, store, or runtime changes. |
| risk.correctness | moderate | Extracted send/restore/draft paths share fixtures; verification must preserve existing assertions and bottom-bar oracle, geometry, fallback, and hysteresis checks. |
| risk.fit | low | Phase 1 follows landed declarations in wsdashboard/assets/dashboard-composer.js#L18-L24, wswhiteboard/assets/stream.js#L81, and existing rendered/response contracts. |
| risk.test | moderate | M18 findings#L106-L118 report browser failures; seven shards were not run at #L136-L139; both host runs and complete caller coverage remain required. |
| risk.security_or_contract | low | Compatibility N/A is limited to this test-only repair; production inbox admission, board-incarnation checks, rendering, and JSON payloads remain unchanged. |

## Phases

### Phase 1: Repair M18-C1 test-harness stubs, contract assertions, and cross-OS bottom-bar stage test

**Goal:** Eliminate every concrete assertion failure in M18-C1 (plus latent unrun browser-shard harnesses with the same missing-stub pattern) and ensure deterministic cross-OS passes for `TestIdeShellPhase2BottomBarJS/botWatchStages` on both Home Mac and `wsl-build` Linux, with zero production edits.

**Scope:**
1. Add `var rollingHosts = new Map();` to `board-scroll-update-boundary-fixture.cjs` (`historySource(false)`) and `board-scroll-stability.browser.cjs`, and verify no other extracted `wswhiteboard` `init` browser harness is missing `rollingHosts`.
2. Add `stagedActions` / `validStagedActions` / `returnedStagedActions` stubs to `composerSendSource` (`composer_toast_browser_test.go`), `railDraftPrelude` (`railscript_test.go`), all three `stream_page_browser_test.go` `holdsDraft` extraction blocks (see Source grounding), all `restoreHeldNow` fixtures (`board_incarnation_browser_test.go`, `capture_bundles_test.go`, `note_images_test.go`, `slash_command_browser_test.go`), and any other inline composer/draft/restore browser harness in `wsdashboard` or `wswhiteboard` that fails when executed.
3. Update `wswhiteboard/deps_render_test.go` (open-topic `wb-stamp-active` markup while preserving closed-topic assertion) and `wsdashboard/selections_routes_test.go` (allow `"stagedActions"` in cancel-response metadata).
4. Record the exact failing job names and assertion traces in the verification log when reproducing the three reported failures; only `alert, capped cell` is currently identified in the lead-provided example. Reproduce `TestIdeShellPhase2BottomBarJS/botWatchStages` on `wsl-build` Linux (single targeted `-run '^TestIdeShellPhase2BottomBarJS$'`), confirm all 3 failing jobs are host-font sequence drift (zero `rail.js`/CSS layout/faults bug), and fix `testdata/bottom-bar-stages.browser.cjs` deterministically so it passes on BOTH Home Mac and `wsl-build` Linux without weakening `oracle()`, `reach`, `settle`, `faults()`, or `botFit` invariants.

**Deferred scope:**
- M18 Minor doc baseline updates (`AGENTS.md:75`, `README.md:160/:168`, `release-compatibility.md:158`) — handled in a separate small doc housekeeping commit.
- `TestHUDOrgChartBrowser` flaky follow-up (`M18-M3`) — tracked in backlog.
- Existing listed `TestBoardScrollP1FixesBrowser` — owned by `261227-research-browser-red-leftovers` in `scripts/browser-allow-list.txt#L17`; its CJS suite does not import the shared boundary fixture. It is outside this repair's required test set, and any broader suite run reports it under the existing Listed tests rule in `testing.md`. No browser allow-list additions are authorized by this ticket.
- `wsl-build` pre-command sync failure infrastructure investigation (Dogfood `#615`) and full-suite Node PATH env alignment (`Pi real-process` / `TestTrackerScrollSchedulerVM`) — tracked separately as infra/ops.

**Verification boundary (all required before RTM):**
- `go test -count=1 -v -run '^TestDependencyPopoverRenderStates$' ./internal/wswhiteboard` -> PASS.
- `go test -count=1 -v -run '^TestSelectionTextTransportLifecycle$' ./internal/wsdashboard` -> PASS.
- Full targeted browser run on Home Mac (`-tags browser -count=1`, headless Playwright, non-exclusive `exec.locked`) covering ALL M18-C1 browser failures AND every affected composer/draft/restore/board-scroll fixture -> ALL PASS, 0 skips. Run this self-contained selection from `agents-plugin-tool/`; inspect the `-list` output before the run. Cross-check all `composerSendSource` / `restoreHeldNow` / `railDraftPrelude` callers, all three `holdsDraft` extraction blocks, and every CJS consumer requiring `board-scroll-update-boundary-fixture.cjs` (including idle-panel, reading-restore, and viewport-nav-bounce). Include any newly discovered affected caller in the same anchored expression. Do not accept a matching-nothing prefix as coverage.

```sh
m18_browser_run='^(TestBoardCenterAnchorBrowser|TestBoardScrollUpdateBoundaryBrowser|TestBoardIdlePanelBrowser|TestBoardReadingRestoreBrowser|TestBoardScrollStability.*|TestComposerBoardIncarnation|TestComposerRestoredAnswerIncarnation|TestComposerCarriesWebPicks|TestComposerOutcomesToast|TestComposerOutbox.*|TestComposerChip.*|TestComposerMentionBodyNavigatesAndOnlyRemoveDeletes|TestConversationSendRearmsBottomFollow|TestConversationScrollLockClient|TestInsightsComposerCommand|TestSlashCommand.*|TestSlashPickerListsAndPicks|TestUserMessageComposerSendsBrowserOffset|TestPageReloadsOnOtherAssets|TestPageAssetsSwapSkewGuardAndDeferredReload|TestPageAssetsSwapSkewGuardAndDeferredReloadSessionResetAndRepoDrafts|TestRailDraftRestore|TestRailDraftLeaveGuard|TestCaptureClientCanonicalCodec|TestCaptureClientDeliveryAndReturn|TestCaptureClientRestoreAllCards|TestBoardNoteImages|TestRestoreHeldKeepsTheNewestSendsAnswer|TestComposerShowsTopicNoteChips|TestComposerSendCommitsPopupBeforeReadingTopics|TestComposerPanelNotesSendWithoutProse|TestComposerHashPSuffixTopicStaysSeparateFromPanel|TestComposerInlineHashPSuffixTopicStaysSeparateFromPanel|TestDaemonReload.*|TestSelectionComposer.*)$'
go test -tags browser -list "$m18_browser_run" ./internal/wsdashboard
go test -tags browser -count=1 -v -run "$m18_browser_run" ./internal/wsdashboard
```

- `go test -tags browser -count=1 -v -run '^TestIdeShellPhase2BottomBarJS$' ./internal/wsdashboard` -> PASS on **BOTH** Home Mac AND `wsl-build` Linux (single targeted test under 4-core cap).
- Static & contract guards (from `agents-plugin-tool/`): `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`; `go test -count=1 -run '^(TestJSTestwaitRatchet|TestFrontendSourceContract)$' ./internal/frontendcontract`; `go vet -tags browser ./internal/wsdashboard ./internal/wswhiteboard` -> ALL PASS.
- Confirm `git diff --name-only` touches strictly test files (`*_test.go` / `testdata/*`), zero production assets or Go source files.
- Independent `:large` `Mode: full` review (`pre_review: full`) over `<base>..<head>` citing M18 findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/686d6f34-01-findings.md` with 0 Critical / 0 Important.

### Result (3311e12be2) - 2026-12-28

- Landed four test-only checkpoints: `9fc0951157` supplies real staged-action helper dependencies and missing globals; `1bd29cf461` updates the two intentional rendered/JSON contracts; `76cd2e94a3` supplies deterministic in-memory bottom-bar fonts; `3311e12be2` exercises the additional cold/warm direct-init history ResizeObserver fixture. Code range: `e3d3a3146d6c8bfbd47935b29a6064ab7a1d46e1..3311e12be2ba3188d629d04f6dc18678b6d08736`. All 13 changed code paths are `*_test.go` or `testdata/*` under the two authorized packages. No production edits, frontend build, codegen, compatibility ledger row, merge, or push.
- Decisions: shared composer extraction uses the real `validStagedActions` / `returnedStagedActions` / `stampTopicTitle` rather than a later pass-through declaration that could override real filtering. The no-action rail draft fixtures retain the authorized stub. The discovered direct-init VM fixture now supplies the rolling bindings and causally delivers its resize callback after the original read-budget checks.
- Linux reproduction (`exec_stingy-skeleton-boggle`, exit 1) identified exactly three sequence failures: `alert, capped cell` adds CIPMK at 370px; `alert, capped cell, armed camera` adds CIPM at 472px; `alert squeezed by the left cell` starts at C at 1800px and adds CIPMK at 1056px. Font probes confirmed undefined font variables caused host defaults: alert text was Times / 497.42px on Mac versus DejaVu Sans / 697.00px on Linux. With the fixture fonts, all 17 cases have identical stage boundary pixels on both hosts. Literal expected sequences, oracle, reach, settle, faults, botFit fallback and 16px return assertions are unchanged. No production layout defect was found.
- Verification: original anchored 35-alternative inventory discovered and passed all 45 tests (`exec_disliking-consult-emu`, 157.117s). Expanded inventory includes the discovered `TestBoardScrollUpdateBoundaryContracts`: all 46 pass at final code head (`exec_nurture-husband-fridge`, 155.580s), 0 failures, 0 skips, 0 warnings. The same integrated job passed both isolated Go contract tests (whiteboard: all four subtests), TestTestwaitRatchet, TestWindowsTestStaticGuards, TestJSTestwaitRatchet, TestFrontendSourceContract, `go vet -tags browser ./internal/wsdashboard ./internal/wswhiteboard`, and `git diff --check`. No baseline rows added. Logs: `/private/tmp/m18-scorer-integration/`.
- Cross-OS verification: `TestIdeShellPhase2BottomBarJS` passes with all three subtests on Mac (`exec_grid-pushing-cramp`, 47.010s) and Linux (`exec_rudder-earthy-predefine`, 45.648s); 0 failures, skips or test warnings. Linux SSH emitted one client post-quantum notice outside the test log. Covered bottom-bar inputs remained unchanged through final code head. Baseline, fixed, boundary-probe and font-evidence logs were preserved with byte verification in `/private/tmp/m18-scorer-integration/bottom-evidence/`; the worktree scratch directory was removed.
- Review: lead selected `full`; `pre_review: full`, Mode full, four fresh independent read-only `:large` lenses covered the exact code range above. Each reported Critical 0 / Important 0 / Minor 0 and recorded a clean same-daemon receipt. All artifacts were inspected, including for escalation signals; none emitted one. Findings:
  - correctness: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@b814a4ac/review-paths/0dd09846-01-findings.md`
  - fit: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@b814a4ac/review-paths/ec9ab536-01-findings.md`
  - test: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@b814a4ac/review-paths/739cdfe7-01-findings.md`
  - performance: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@b814a4ac/review-paths/c578e37c-01-findings.md`
- Omitted: the complete M18 declared-suite rerun (including seven previously unrun browser shards) remains a lead-owned merged-head sweep gate; this ticket satisfies its explicit bounded verification boundary and does not stamp or clear the broader range. No unfiltered race suite applies to this test-only repair. Reviewers inspected supplied execution evidence rather than rerunning suites.
- Dogfood surprise: parent `exec.tail` returned job-not-found for a child synchronous exec ID (`exec_deviation-handler-cash`); final parent-owned integrated checks recaptured both unit contracts in readable retained logs.
