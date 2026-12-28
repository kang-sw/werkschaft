---
title: "호스티드 Ubuntu 브라우저 상태·수명주기 실패 4건 추적 및 수정"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: read-only primary Phase 3 lane that surfaced run 52199861274
  261227-research-browser-red-leftovers: existing owner of Phase1ProgressiveLook and EphemeralAudit (referenced only, not duplicated)
  261228-bug-hosted-ubuntu-browser-geometry-and-pointer-reds: sibling cluster for the 12 geometry/pointer reds
  261228-bug-hosted-ubuntu-browser-slow-hang-reds: sibling cluster for the 2 slow/hang reds
---

# Hosted Ubuntu browser state and lifecycle failures (4 new tests)

## Background

Hosted Ubuntu browser run [`52199861274`](https://github.com/kang-sw/werkschaft/actions/runs/52199861274) on exact SHA `0692c38cd9119bfb8658e1efa697211722b71833` (baseline pinned `develop` `0b0a3748156d`) produced 21 unlisted final failures. The workflow changes were path-disjoint from these tests and none of the failures were reproduced on an isolated base checkout, so this ticket does not claim every row is a proven production defect.

This ticket owns the 4 new state and lifecycle rows below. Source paths are relative to `agents-plugin-tool/`; fixture paths are under `internal/wsdashboard/testdata/`.

Two additional state/lifecycle rows from the same run already have an existing owner in `261227-research-browser-red-leftovers` and are referenced here without duplicating their tasks:
- `TestPhase1ProgressiveLookBrowser` (`wsdashboard`, stream/warm-swap state): final shell rail marker never reaches `'rail burst 7'` within `30s`; board burst already `7`/rendered, pending `0` (`internal/wsdashboard/testdata/phase1-progressive-look.browser.cjs:169`).
- `TestEphemeralAuditBrowser` (`wsdashboard`, navigation/warm-swap state): `page.goBack()` never restores root `data-rid='livesession'` within `30s`; precise navigation cause unknown (`internal/wsdashboard/testdata/ephemeral-audit.browser.cjs:484`).

Note on earlier tally: the provisional summary line read `geometry/pointer 13; state/lifecycle 5; timeout/kill 3`, but row-by-row grouping of the 21 unlisted failures is 12 geometry/pointer (`261228-bug-hosted-ubuntu-browser-geometry-and-pointer-reds`), 6 state/lifecycle (4 owned here + 2 in `261227-research-browser-red-leftovers`), and 3 timeout/kill (2 in `261228-bug-hosted-ubuntu-browser-slow-hang-reds` + 1 excluded `TestTrackerDockingBrowser`).

Partial legs from the same run are distinct coverage failures and are not counted as part of the 21 proven assertion failures: `dash0` missing 21 (`OverlayBroker` active), `dash4` missing 6 (`VoiceChunked` active), and `dash13` missing 1 (`HarnessInstructionsUI` active).

| Test | Package | Cluster | Observed mechanism / cause boundary | Evidence |
|---|---|---|---|---|
| `TestCompanionWindowModesBrowser` | `wsdashboard` | scenery/context lifecycle | `colosseum -> menu-full` loses the marked live canvas (`same=false`; swaps/context/lost otherwise match); after `325.76s` | `internal/wsdashboard/testdata/companion-window-modes.browser.cjs:267` (`internal/wsdashboard/companion_window_modes_browser_test.go`) |
| `TestRailHoverUpdatesBrowser` | `wsdashboard` | hidden/lazy lifecycle | hidden recovery performs `1` source read vs required `0` for unhovered source | `internal/wsdashboard/testdata/rail-hover.browser.cjs:139` (`internal/wsdashboard/rail_hover_browser_test.go`) |
| `TestCompanionSettingsBrowser` | `wsdashboard` | companion TTL/state | directed override remains `'directed'` vs empty after TTL; rules engine not resumed at assertion | `internal/wsdashboard/testdata/companion-settings.browser.cjs:406` (`internal/wsdashboard/companion_settings_browser_test.go`) |
| `TestCompanionStateMachineStageBrowser` | `wsdashboard` | companion state/bleed | after `lead:error` default stage never satisfies cry+active rail-alert breakout+`env>.2`+bleed within `15s`; legacy pack earlier passes | `internal/wsdashboard/testdata/companion-state-machine-stage.browser.cjs:159` (`internal/wsdashboard/companion_state_machine_stage_browser_test.go`) |

## Decisions

- Zero open design decisions. Diagnosis of the exact lifecycle, timer/TTL, or context-preservation fault behind each of the 4 rows remains open until reproduced.
- Home Main authorization: `(9973)a`, `(9369)`, `(9917)`–`(9920)a` (allow-list tracking of observed baseline failures from run `52199861274` under independent hosted browser workflow ownership).
- Compatibility tier: `T0` vs `v0.56.2` (client-side lifecycle/state fixes and allow-list maintenance only; no protocol, manifest, or durable store change).

## Constraints

- Scope: strictly the 4 new `wsdashboard` tests listed above. Do not duplicate or take over `TestPhase1ProgressiveLookBrowser` or `TestEphemeralAuditBrowser` (owned by `261227-research-browser-red-leftovers`).
- Exclusions: `TestTrackerDockingBrowser` (0.56s collateral deadline kill; must reverify unlisted), `TestAutoPermissionUIBrowser`, and `TestDaemonReloadToastBrowser` are excluded.
- Keep existing test assertions unchanged.
- Remove each test's corresponding entry from `agents-plugin-tool/scripts/browser-allow-list.txt` only after both an isolated run and a same-host full shard PASS for that test; report the warnings total on completion.
- Do not run tests, builds, or browsers on the Home Mac; execute verification on hosted Ubuntu CI or an authorized remote Linux lane.
- Keep `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` read-only. This `todo/` ticket needs no `ready/` promotion or Sage review while untriggered.

## Phases

### Phase 1: Diagnose and fix the 4 new state and lifecycle failures on hosted Ubuntu

1. Reproduce each of the 4 tests individually on hosted Ubuntu (or an authorized remote Linux lane, never the Home Mac) to pinpoint the failing transition:
   - `TestCompanionWindowModesBrowser`: trace why `colosseum -> menu-full` replaces or drops the marked live canvas (check whether the preceding `325.76s` runtime contributes to context loss).
   - `TestRailHoverUpdatesBrowser`: identify the call site issuing the unexpected `1` source read during hidden recovery for an unhovered source.
   - `TestCompanionSettingsBrowser`: check why the directed override TTL has not expired and why the rules engine is not resumed at the assertion.
   - `TestCompanionStateMachineStageBrowser`: compare default stage vs legacy pack handling of `lead:error` across cry, active rail-alert breakout, `env>.2`, and bleed within `15s`.
2. Apply minimal, targeted fixes for each confirmed defect without changing existing test assertions and without widening into unrelated companion/rail refactors.
3. For each fixed test, confirm an isolated PASS followed by a same-host full shard PASS (preserving all assertions), remove its corresponding line from `agents-plugin-tool/scripts/browser-allow-list.txt`, and record the warnings total.
