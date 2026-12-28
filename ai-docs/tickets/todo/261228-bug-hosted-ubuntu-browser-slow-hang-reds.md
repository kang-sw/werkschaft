---
title: "호스티드 Ubuntu 브라우저 지연·정지 종료 4건 추적 및 수정"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: read-only primary Phase 3 lane that surfaced runs 52199861274 and 52236719526
  261227-research-browser-red-leftovers: existing owner of Phase1ProgressiveLook and EphemeralAudit (not duplicated here)
  261228-bug-hosted-ubuntu-browser-geometry-and-pointer-reds: sibling cluster for the 12 geometry/pointer reds
  261228-bug-hosted-ubuntu-browser-state-lifecycle-reds: sibling cluster for the state/lifecycle reds (4 original + TestBgExecMonitorBrowser)
---

# Hosted Ubuntu browser slow and hang kills (4 tests)

## Background

Hosted Ubuntu browser run [`52199861274`](https://github.com/kang-sw/werkschaft/actions/runs/52199861274) on exact SHA `0692c38cd9119bfb8658e1efa697211722b71833` (baseline pinned `develop` `0b0a3748156d`) produced 21 unlisted final failures. The workflow changes were path-disjoint from these tests and none of the failures were reproduced on an isolated base checkout, so this ticket does not claim either row is a proven production defect. Logs establish only timeout/kill boundaries; the JS blocking points remain unknown.

This ticket originally owned the 2 slow/hang rows from run `52199861274`, and now tracks 4 slow/hang rows after Home Main Option A `(9369)` added `TestSceneryPortalBrowser` and `TestSessionUsageModalBrowser` from final browser run [`52236719526`](https://github.com/kang-sw/werkschaft/actions/runs/52236719526) (commit `9f3fbaa9b4d996da128d88adad469f68c69c335e`; overall `scripts/browser-allow-list.txt` count `69 -> 72`). Source paths are relative to `agents-plugin-tool/`.

**Strict exclusion:** `TestTrackerDockingBrowser` (`internal/wsdashboard/tracker_docking_browser_test.go:27-32`) was killed `0.56s` into the test with no JS output immediately after the preceding long `TestSceneryPickerBrowser` run against the `leg4` `840s` batch deadline in `52199861274`. That matches a nearly expired batch deadline with no independent Tracker assertion, so `TestTrackerDockingBrowser` is strictly excluded from this ticket and from `agents-plugin-tool/scripts/browser-allow-list.txt`; it later passed unlisted in `52236719526` (`32.13s`, leg 4 `wsdashboard 4 15`), and should remain unlisted.

The 21 historical observed final failures from `52199861274` (some are kills) break down as 12 geometry/pointer (`261228-bug-hosted-ubuntu-browser-geometry-and-pointer-reds`), 6 state/lifecycle (4 original in `261228-bug-hosted-ubuntu-browser-state-lifecycle-reds` + 2 existing in `261227-research-browser-red-leftovers`), and 3 timeout/kill (2 original rows here + 1 excluded `TestTrackerDockingBrowser`).

Partial legs from the same `52199861274` run are distinct coverage failures and are not counted as part of the 21 observed final failures (some are kills): `dash0` missing 21 (`OverlayBroker` active), `dash4` missing 6 (`VoiceChunked` active), and `dash13` missing 1 (`HarnessInstructionsUI` active).

| Test | Package | Cluster | Observed mechanism / cause boundary | Evidence |
|---|---|---|---|---|
| `TestBoardPanelFoldPersistenceBrowser` | `wsdashboard` | harness/liveness | `52199861274`: node killed at `180.23s` on retry with empty JS output; `WaitDeadline`-based `CommandContext` expires; JS blocking point unknown. `52236719526` leg 1 (`wsdashboard 1 15`): listed red (`180.62s`) | `internal/wsdashboard/board_panel_fold_browser_test.go:116-121` |
| `TestSceneryPickerBrowser` | `wsdashboard` | scenery/liveness | `52199861274`: process killed `431.21s` into test after worker `missing-ground->pasture` case; approaches batch binary deadline; next JS blocking point unknown. `52236719526` leg 4 (`wsdashboard 4 15`): listed passed (`499.77s`) | `internal/wsdashboard/scenery_picker_browser_test.go:26-35`; `leg4` batch ends `840s` `rc124` |
| `TestSceneryPortalBrowser` | `wsdashboard` | scenery/SwiftShader liveness | `52236719526` leg 5 (`wsdashboard 5 15`, `bd9ecd9b5f86`, after `3abe5e78e0`): unlisted SwiftShader `signal: killed` at `240.46s` after `swap hold (main)` ticks/draws checks; batch ended `rc=124` (`768s`); JS blocking point unknown. Added to allow-list at `9f3fbaa9b4` | `internal/wsdashboard/scenery_portal_browser_test.go:68`; `/tmp/phase3-gha-evidence/final-browser-report.md` |
| `TestSessionUsageModalBrowser` | `wsdashboard` | harness/liveness | `52236719526` leg 10 (`wsdashboard 10 15`, `bd9ecd9b5f86`): new unlisted `signal: killed` at `150.07s`; batch ended `rc=124` (`373s`); JS blocking point unknown. Added to allow-list at `9f3fbaa9b4` | `internal/wsdashboard/session_usage_modal_browser_test.go:79-81`; `/tmp/phase3-gha-evidence/final-browser-report.md` |

### Final hosted evidence (`52236719526` / `52236719524`)

- Browser run [`52236719526`](https://github.com/kang-sw/werkschaft/actions/runs/52236719526) (`bd9ecd9b5f8614c7fdb69708fa12b55c6e205a0a`, cap `2` provisional, `2026-12-28T06:06:30Z`–`08:09:55Z`, `7405s` / `2h03m25s`): `16/20` legs pass, `4` fail (`legs 3, 5, 6, 10`). All 20 skip summaries valid (`partial=false`, missing `0`, `playwright=0`). Active `69` allow-list observations: `12 PASS`, `57 excused red`, `0 skipped` (not all green).
- Required unlisted checks in `52236719526`: `TestAutoPermissionUIBrowser` PASS (`20.72s`, leg 3), `TestTrackerDockingBrowser` PASS (`32.13s`, leg 4), `TestDaemonReloadToastBrowser` PASS (`1.29s`, leg 9), `TestSceneryPortalBrowser` FAIL (`240.46s`, leg 5; now allow-listed at `9f3fbaa9b4`). `TestHiddenFrameHoldsItsUpdatesUntilShown` (leg 3) was fixed upstream on `develop` by `0e7e45eaac979c050f324759783a46415eae2241` (not allow-listed); `TestBgExecMonitorBrowser` (leg 6) is tracked in `261228-bug-hosted-ubuntu-browser-state-lifecycle-reds`. Zero new hosted rerun per lead (Home Main Option A); PR #13 closed `2026-12-28T08:18:41Z`, temp remote branch deleted verified.
- Concurrent regular run [`52236719524`](https://github.com/kang-sw/werkschaft/actions/runs/52236719524) (`43m02s` / `2582s` to verdict, FAIL under 3-way overlap with release `52238584451` `06:20:34Z`–`07:09:52Z`, `2958s` browser overlap, and browser `52236719526`; `long` skipped; Ubuntu `internal/wsrsrc` `31` `TestCI*` PASS `0` SKIP). Does not establish a `<= 30m` pass or zero Windows deadlines.
- Prior reference runs: standalone regular `52207779806` (no browser, `long_tests=true`) was overall RED `33m59s` with both long jobs PASS (`skip=0`); interim browser `52213081960` (cap `2`) was `20/20` green on attempt 2 after retry (`04:52:45Z`–`05:12:54Z`). Full evidence: `/tmp/phase3-gha-evidence/final-browser-report.md` and `/tmp/phase3-gha-evidence/final-regular-report.md`.

## Decisions

- Zero open design decisions. Diagnosis of the exact JS blocking point, software-rendering cost, or harness liveness issue behind each kill remains open until reproduced.
- Home Main authorization: `(9973)a`, `(9369)`, `(9917)`–`(9920)a` (allow-list tracking of observed baseline failures from run `52199861274` under independent hosted browser workflow ownership); Home Main Option A `(9369)` at `9f3fbaa9b4d996da128d88adad469f68c69c335e` authoritatively added `TestSceneryPortalBrowser` and `TestSessionUsageModalBrowser` from run `52236719526` (`scripts/browser-allow-list.txt`: `69 -> 72`).
- Compatibility tier: `T0` vs `v0.56.2` (test/harness/rendering performance fixes and allow-list maintenance only; no protocol, manifest, or durable store change).

## Constraints

- Scope: strictly `TestBoardPanelFoldPersistenceBrowser`, `TestSceneryPickerBrowser`, `TestSceneryPortalBrowser`, and `TestSessionUsageModalBrowser` (`wsdashboard`).
- Strict exclusions: `TestTrackerDockingBrowser` (historical `0.56s` collateral deadline kill in `52199861274`; passed unlisted `32.13s` in `52236719526`), `TestAutoPermissionUIBrowser`, and `TestDaemonReloadToastBrowser` are excluded; `TestPhase1ProgressiveLookBrowser` and `TestEphemeralAuditBrowser` remain owned by `261227-research-browser-red-leftovers`.
- Keep existing test assertions unchanged; do not mask hangs by raising batch or command deadlines blindly.
- Remove each test's corresponding entry from `agents-plugin-tool/scripts/browser-allow-list.txt` only after both an isolated run and a same-host full shard PASS for that test; report the warnings total on completion. After `TestSceneryPickerBrowser` finishes within budget, confirm `TestTrackerDockingBrowser` remains passing unlisted on `leg4` (already observed `32.13s` PASS in `52236719526`).
- Do not run tests, builds, or browsers on the Home Mac; execute verification on hosted Ubuntu CI or an authorized remote Linux lane.
- This `todo/` ticket needs no `ready/` promotion or Sage review while untriggered.

## Phases

### Phase 1: Diagnose and eliminate the 4 slow/hang kills on hosted Ubuntu

1. Capture per-step progress output for the 4 tests on hosted Ubuntu (or an authorized remote Linux lane, never the Home Mac) to identify the exact JS step that stalls or burns the budget:
   - `TestBoardPanelFoldPersistenceBrowser`: find why node produces empty JS output before the `WaitDeadline`-based `CommandContext` expires at `180.23s` on retry (`180.62s` listed red in `52236719526`).
   - `TestSceneryPickerBrowser`: inspect the step immediately following the worker `missing-ground->pasture` case that drove `431.21s` / `leg4` `840s` `rc124` in `52199861274` (listed passed `499.77s` in `52236719526`).
   - `TestSceneryPortalBrowser`: diagnose the `240.46s` SwiftShader `signal: killed` after `3abe5e78e0` in `52236719526` leg 5 (`swap hold (main)` ticks/draws checks completed prior to kill).
   - `TestSessionUsageModalBrowser`: diagnose the `150.07s` `signal: killed` in `52236719526` leg 10 (`session_usage_modal_browser_test.go:79-81`).
2. Apply minimal, targeted fixes for each confirmed stall, teardown leak, or pathological runtime cost without changing existing test assertions.
3. For each fixed test, confirm an isolated PASS followed by a same-host full shard PASS (preserving all assertions, and confirming `TestTrackerDockingBrowser` runs and passes unlisted in `leg4`), remove its corresponding line from `agents-plugin-tool/scripts/browser-allow-list.txt`, and record the warnings total.
