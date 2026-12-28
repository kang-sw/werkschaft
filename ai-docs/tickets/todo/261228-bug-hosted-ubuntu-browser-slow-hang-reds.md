---
title: "호스티드 Ubuntu 브라우저 지연·정지 종료 2건 추적 및 수정"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: read-only primary Phase 3 lane that surfaced run 52199861274
  261227-research-browser-red-leftovers: existing owner of Phase1ProgressiveLook and EphemeralAudit (not duplicated here)
  261228-bug-hosted-ubuntu-browser-geometry-and-pointer-reds: sibling cluster for the 12 geometry/pointer reds
  261228-bug-hosted-ubuntu-browser-state-lifecycle-reds: sibling cluster for the 4 new state/lifecycle reds
---

# Hosted Ubuntu browser slow and hang kills (2 tests)

## Background

Hosted Ubuntu browser run [`52199861274`](https://github.com/kang-sw/werkschaft/actions/runs/52199861274) on exact SHA `0692c38cd9119bfb8658e1efa697211722b71833` (baseline pinned `develop` `0b0a3748156d`) produced 21 unlisted final failures. The workflow changes were path-disjoint from these tests and none of the failures were reproduced on an isolated base checkout, so this ticket does not claim either row is a proven production defect. Logs establish only timeout/kill boundaries; the JS blocking points remain unknown.

This ticket owns the 2 slow/hang rows below. Source paths are relative to `agents-plugin-tool/`.

**Strict exclusion:** `TestTrackerDockingBrowser` (`internal/wsdashboard/tracker_docking_browser_test.go:27-32`) was killed `0.56s` into the test with no JS output immediately after the preceding long `TestSceneryPickerBrowser` run against the `leg4` `840s` batch deadline. That matches a nearly expired batch deadline with no independent Tracker assertion, so `TestTrackerDockingBrowser` is strictly excluded from this ticket and from `agents-plugin-tool/scripts/browser-allow-list.txt`; it must be reverified unlisted once the preceding test no longer exhausts the batch deadline.

Note on earlier tally: the provisional summary line read `geometry/pointer 13; state/lifecycle 5; timeout/kill 3`, but row-by-row grouping of the 21 unlisted failures is 12 geometry/pointer (`261228-bug-hosted-ubuntu-browser-geometry-and-pointer-reds`), 6 state/lifecycle (4 new in `261228-bug-hosted-ubuntu-browser-state-lifecycle-reds` + 2 existing in `261227-research-browser-red-leftovers`), and 3 timeout/kill (2 owned here + 1 excluded `TestTrackerDockingBrowser`).

Partial legs from the same run are distinct coverage failures and are not counted as part of the 21 proven assertion failures: `dash0` missing 21 (`OverlayBroker` active), `dash4` missing 6 (`VoiceChunked` active), and `dash13` missing 1 (`HarnessInstructionsUI` active).

| Test | Package | Cluster | Observed mechanism / cause boundary | Evidence |
|---|---|---|---|---|
| `TestBoardPanelFoldPersistenceBrowser` | `wsdashboard` | harness/liveness | node killed at `180.23s` on retry with empty JS output; `WaitDeadline`-based `CommandContext` expires; JS blocking point unknown | `internal/wsdashboard/board_panel_fold_browser_test.go:116-121` |
| `TestSceneryPickerBrowser` | `wsdashboard` | scenery/liveness | process killed `431.21s` into test after worker `missing-ground->pasture` case; approaches batch binary deadline; next JS blocking point unknown | `internal/wsdashboard/scenery_picker_browser_test.go:26-35`; `leg4` batch ends `840s` `rc124` |

## Decisions

- Zero open design decisions. Diagnosis of the exact JS blocking point, software-rendering cost, or harness liveness issue behind each kill remains open until reproduced.
- Home Main authorization: `(9973)a`, `(9369)`, `(9917)`–`(9920)a` (allow-list tracking of observed baseline failures from run `52199861274` under independent hosted browser workflow ownership).
- Compatibility tier: `T0` vs `v0.56.2` (test/harness/rendering performance fixes and allow-list maintenance only; no protocol, manifest, or durable store change).

## Constraints

- Scope: strictly `TestBoardPanelFoldPersistenceBrowser` and `TestSceneryPickerBrowser` (`wsdashboard`).
- Strict exclusions: `TestTrackerDockingBrowser` (0.56s collateral deadline kill; must reverify unlisted), `TestAutoPermissionUIBrowser`, and `TestDaemonReloadToastBrowser` are excluded; `TestPhase1ProgressiveLookBrowser` and `TestEphemeralAuditBrowser` remain owned by `261227-research-browser-red-leftovers`.
- Keep existing test assertions unchanged; do not mask hangs by raising batch or command deadlines blindly.
- Remove each test's corresponding entry from `agents-plugin-tool/scripts/browser-allow-list.txt` only after both an isolated run and a same-host full shard PASS for that test; report the warnings total on completion. After `TestSceneryPickerBrowser` finishes within budget, reverify `TestTrackerDockingBrowser` unlisted on the full `leg4` shard.
- Do not run tests, builds, or browsers on the Home Mac; execute verification on hosted Ubuntu CI or an authorized remote Linux lane.
- Keep `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` read-only. This `todo/` ticket needs no `ready/` promotion or Sage review while untriggered.

## Phases

### Phase 1: Diagnose and eliminate the 2 slow/hang kills on hosted Ubuntu

1. Capture per-step progress output for both tests on hosted Ubuntu (or an authorized remote Linux lane, never the Home Mac) to identify the exact JS step that stalls or burns the budget:
   - `TestBoardPanelFoldPersistenceBrowser`: find why node produces empty JS output before the `WaitDeadline`-based `CommandContext` expires at `180.23s` on retry.
   - `TestSceneryPickerBrowser`: inspect the step immediately following the worker `missing-ground->pasture` case that consumes `431.21s` and drives `leg4` into the `840s` `rc124` batch deadline.
2. Apply minimal, targeted fixes for each confirmed stall, teardown leak, or pathological runtime cost without changing existing test assertions.
3. For each fixed test, confirm an isolated PASS followed by a same-host full shard PASS (preserving all assertions, and confirming `TestTrackerDockingBrowser` runs and passes unlisted in `leg4`), remove its corresponding line from `agents-plugin-tool/scripts/browser-allow-list.txt`, and record the warnings total.
