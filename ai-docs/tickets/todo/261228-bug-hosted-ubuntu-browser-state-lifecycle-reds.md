---
title: "호스티드 Ubuntu 브라우저 상태·수명주기 실패 5건 추적 및 수정"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: read-only primary Phase 3 lane that surfaced runs 52199861274 and 52236719526
  261227-research-browser-red-leftovers: existing owner of Phase1ProgressiveLook and EphemeralAudit (referenced only, not duplicated)
  261228-bug-hosted-ubuntu-browser-geometry-and-pointer-reds: sibling cluster for the 12 geometry/pointer reds
  261228-bug-hosted-ubuntu-browser-slow-hang-reds: sibling cluster for the slow/hang reds (2 original + SceneryPortal + SessionUsageModal)
---

# Hosted Ubuntu browser state and lifecycle failures (5 tests)

## Background

Hosted Ubuntu browser run [`52199861274`](https://github.com/kang-sw/werkschaft/actions/runs/52199861274) on exact SHA `0692c38cd9119bfb8658e1efa697211722b71833` (baseline pinned `develop` `0b0a3748156d`) produced 21 unlisted final failures. The workflow changes were path-disjoint from these tests and none of the failures were reproduced on an isolated base checkout, so this ticket does not claim every row is a proven production defect.

This ticket originally owned the 4 new state and lifecycle rows from run `52199861274`, and now tracks 5 rows after Home Main Option A `(9369)` added `TestBgExecMonitorBrowser` from final browser run [`52236719526`](https://github.com/kang-sw/werkschaft/actions/runs/52236719526) (commit `9f3fbaa9b4d996da128d88adad469f68c69c335e`; overall `scripts/browser-allow-list.txt` count `69 -> 72`). Source paths are relative to `agents-plugin-tool/`; fixture paths are under `internal/wsdashboard/testdata/`.

Two additional state/lifecycle rows from `52199861274` already have an existing owner in `261227-research-browser-red-leftovers` and are referenced here without duplicating their tasks:
- `TestPhase1ProgressiveLookBrowser` (`wsdashboard`, stream/warm-swap state): `52199861274` final shell rail marker never reaches `'rail burst 7'` within `30s`; board burst already `7`/rendered, pending `0` (`internal/wsdashboard/testdata/phase1-progressive-look.browser.cjs:169`). `52236719526` leg 8 (`wsdashboard 8 15`): listed passed (`3.21s`).
- `TestEphemeralAuditBrowser` (`wsdashboard`, navigation/warm-swap state): `52199861274` `page.goBack()` never restores root `data-rid='livesession'` within `30s`; precise navigation cause unknown (`internal/wsdashboard/testdata/ephemeral-audit.browser.cjs:484`). `52236719526` leg 9 (`wsdashboard 9 15`): listed passed (`19.96s`).

The 21 historical observed final failures from `52199861274` (some are kills) break down as 12 geometry/pointer (`261228-bug-hosted-ubuntu-browser-geometry-and-pointer-reds`), 6 state/lifecycle (4 original rows here + 2 in `261227-research-browser-red-leftovers`), and 3 timeout/kill (2 original in `261228-bug-hosted-ubuntu-browser-slow-hang-reds` + 1 excluded `TestTrackerDockingBrowser`).

Partial legs from the same `52199861274` run are distinct coverage failures and are not counted as part of the 21 observed final failures (some are kills): `dash0` missing 21 (`OverlayBroker` active), `dash4` missing 6 (`VoiceChunked` active), and `dash13` missing 1 (`HarnessInstructionsUI` active).

| Test | Package | Cluster | Observed mechanism / cause boundary | Evidence |
|---|---|---|---|---|
| `TestCompanionWindowModesBrowser` | `wsdashboard` | scenery/context lifecycle | `52199861274`: `colosseum -> menu-full` loses the marked live canvas (`same=false`; swaps/context/lost otherwise match); after `325.76s`. `52236719526` leg 0 (`wsdashboard 0 15`): listed red (`173.52s`) | `internal/wsdashboard/testdata/companion-window-modes.browser.cjs:267` (`internal/wsdashboard/companion_window_modes_browser_test.go`) |
| `TestRailHoverUpdatesBrowser` | `wsdashboard` | hidden/lazy lifecycle | `52199861274`: hidden recovery performs `1` source read vs required `0` for unhovered source. `52236719526` leg 4 (`wsdashboard 4 15`): listed passed (`27.01s`) | `internal/wsdashboard/testdata/rail-hover.browser.cjs:139` (`internal/wsdashboard/rail_hover_browser_test.go`) |
| `TestCompanionSettingsBrowser` | `wsdashboard` | companion TTL/state | `52199861274`: directed override remains `'directed'` vs empty after TTL; rules engine not resumed at assertion. `52236719526` leg 5 (`wsdashboard 5 15`): listed red (`10.56s`) | `internal/wsdashboard/testdata/companion-settings.browser.cjs:406` (`internal/wsdashboard/companion_settings_browser_test.go`) |
| `TestCompanionStateMachineStageBrowser` | `wsdashboard` | companion state/bleed | `52199861274`: after `lead:error` default stage never satisfies cry+active rail-alert breakout+`env>.2`+bleed within `15s`; legacy pack earlier passes. `52236719526` leg 13 (`wsdashboard 13 15`): listed passed (`45.14s`) | `internal/wsdashboard/testdata/companion-state-machine-stage.browser.cjs:159` (`internal/wsdashboard/companion_state_machine_stage_browser_test.go`) |
| `TestBgExecMonitorBrowser` | `wsdashboard` | transient output assertion | `52236719526` leg 6 (`wsdashboard 6 15`, `bd9ecd9b5f86`): unlisted `ERR_ASSERTION` `strictEqual` empty-output transient (`actual: ''`), `6.29s`, batch ended `rc=124` (`286s`); repeated from prior qualifying attempt; unresolved. Added to allow-list at `9f3fbaa9b4` | `internal/wsdashboard/testdata/bg-exec-monitor.browser.cjs:200:12` (`internal/wsdashboard/bg_exec_monitor_browser_test.go:429`); `/tmp/phase3-gha-evidence/final-browser-report.md` |

### Final hosted evidence (`52236719526` / `52236719524`)

- Browser run [`52236719526`](https://github.com/kang-sw/werkschaft/actions/runs/52236719526) (`bd9ecd9b5f8614c7fdb69708fa12b55c6e205a0a`, cap `2` provisional, `2026-12-28T06:06:30Z`–`08:09:55Z`, `7405s` / `2h03m25s`): `16/20` legs pass, `4` fail (`legs 3, 5, 6, 10`). All 20 skip summaries valid (`partial=false`, missing `0`, `playwright=0`). Active `69` allow-list observations: `12 PASS`, `57 excused red`, `0 skipped` (not all green).
- Required unlisted checks in `52236719526`: `TestAutoPermissionUIBrowser` PASS (`20.72s`, leg 3), `TestTrackerDockingBrowser` PASS (`32.13s`, leg 4), `TestDaemonReloadToastBrowser` PASS (`1.29s`, leg 9), `TestSceneryPortalBrowser` FAIL (`240.46s`, leg 5; tracked in `261228-bug-hosted-ubuntu-browser-slow-hang-reds`). `TestHiddenFrameHoldsItsUpdatesUntilShown` (leg 3) was fixed upstream on `develop` by `0e7e45eaac979c050f324759783a46415eae2241` (not allow-listed); `TestSessionUsageModalBrowser` (leg 10) is tracked in `261228-bug-hosted-ubuntu-browser-slow-hang-reds`. Zero new hosted rerun per lead (Home Main Option A); PR #13 closed `2026-12-28T08:18:41Z`, temp remote branch deleted verified.
- Concurrent regular run [`52236719524`](https://github.com/kang-sw/werkschaft/actions/runs/52236719524) (`43m02s` / `2582s` to verdict, FAIL under 3-way overlap with release `52238584451` `06:20:34Z`–`07:09:52Z`, `2958s` browser overlap, and browser `52236719526`; `long` skipped; Ubuntu `internal/wsrsrc` `31` `TestCI*` PASS `0` SKIP). Does not establish a `<= 30m` pass or zero Windows deadlines.
- Prior reference runs: standalone regular `52207779806` (no browser, `long_tests=true`) was overall RED `33m59s` with both long jobs PASS (`skip=0`); interim browser `52213081960` (cap `2`) was `20/20` green on attempt 2 after retry (`04:52:45Z`–`05:12:54Z`). Full evidence: `/tmp/phase3-gha-evidence/final-browser-report.md` and `/tmp/phase3-gha-evidence/final-regular-report.md`.

## Decisions

- Zero open design decisions. Diagnosis of the exact lifecycle, timer/TTL, transient empty-output, or context-preservation fault behind each of the 5 rows remains open until reproduced.
- Home Main authorization: `(9973)a`, `(9369)`, `(9917)`–`(9920)a` (allow-list tracking of observed baseline failures from run `52199861274` under independent hosted browser workflow ownership); Home Main Option A `(9369)` at `9f3fbaa9b4d996da128d88adad469f68c69c335e` authoritatively added `TestBgExecMonitorBrowser` from run `52236719526` (`scripts/browser-allow-list.txt`: `69 -> 72`).
- Compatibility tier: `T0` vs `v0.56.2` (client-side lifecycle/state fixes and allow-list maintenance only; no protocol, manifest, or durable store change).

## Constraints

- Scope: strictly the 5 `wsdashboard` tests listed above. Do not duplicate or take over `TestPhase1ProgressiveLookBrowser` or `TestEphemeralAuditBrowser` (owned by `261227-research-browser-red-leftovers`).
- Exclusions: `TestTrackerDockingBrowser` (historical `0.56s` collateral deadline kill in `52199861274`; passed unlisted `32.13s` in `52236719526`), `TestAutoPermissionUIBrowser`, and `TestDaemonReloadToastBrowser` are excluded.
- Keep existing test assertions unchanged.
- Remove each test's corresponding entry from `agents-plugin-tool/scripts/browser-allow-list.txt` only after both an isolated run and a same-host full shard PASS for that test; report the warnings total on completion.
- Do not run tests, builds, or browsers on the Home Mac; execute verification on hosted Ubuntu CI or an authorized remote Linux lane.
- This `todo/` ticket needs no `ready/` promotion or Sage review while untriggered.

## Phases

### Phase 1: Diagnose and fix the 5 state and lifecycle failures on hosted Ubuntu

1. Reproduce each of the 5 tests individually on hosted Ubuntu (or an authorized remote Linux lane, never the Home Mac) to pinpoint the failing transition:
   - `TestCompanionWindowModesBrowser`: trace why `colosseum -> menu-full` replaces or drops the marked live canvas (check whether the preceding `325.76s` runtime contributes to context loss; `173.52s` listed red in `52236719526`).
   - `TestRailHoverUpdatesBrowser`: identify the call site issuing the unexpected `1` source read during hidden recovery for an unhovered source (`27.01s` listed passed in `52236719526`).
   - `TestCompanionSettingsBrowser`: check why the directed override TTL has not expired and why the rules engine is not resumed at the assertion (`10.56s` listed red in `52236719526`).
   - `TestCompanionStateMachineStageBrowser`: compare default stage vs legacy pack handling of `lead:error` across cry, active rail-alert breakout, `env>.2`, and bleed within `15s` (`45.14s` listed passed in `52236719526`).
   - `TestBgExecMonitorBrowser`: diagnose why `bg-exec-monitor.browser.cjs:200:12` returns empty output (`actual: ''`) on `strictEqual` at `6.29s` in `52236719526` leg 6 (repeated from prior qualifying attempt).
2. Apply minimal, targeted fixes for each confirmed defect without changing existing test assertions and without widening into unrelated companion/rail refactors.
3. For each fixed test, confirm an isolated PASS followed by a same-host full shard PASS (preserving all assertions), remove its corresponding line from `agents-plugin-tool/scripts/browser-allow-list.txt`, and record the warnings total.
