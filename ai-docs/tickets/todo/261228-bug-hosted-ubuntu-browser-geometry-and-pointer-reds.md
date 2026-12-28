---
title: "호스티드 Ubuntu 브라우저 기하·포인터 실패 12건 추적 및 수정"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: read-only primary Phase 3 lane that surfaced run 52199861274
  261227-research-browser-red-leftovers: existing owner of Phase1ProgressiveLook and EphemeralAudit (not duplicated here)
  261228-bug-hosted-ubuntu-browser-state-lifecycle-reds: sibling cluster for the 4 new state/lifecycle reds
  261228-bug-hosted-ubuntu-browser-slow-hang-reds: sibling cluster for the 2 slow/hang reds
---

# Hosted Ubuntu browser geometry and pointer failures (12 tests)

## Background

Hosted Ubuntu browser run [`52199861274`](https://github.com/kang-sw/werkschaft/actions/runs/52199861274) on exact SHA `0692c38cd9119bfb8658e1efa697211722b71833` (baseline pinned `develop` `0b0a3748156d`) produced 21 unlisted final failures. The workflow changes were path-disjoint from these tests and none of the failures were reproduced on an isolated base checkout, so this ticket does not claim every row is a proven production defect.

This ticket owns the 12 geometry and pointer rows from that run. Source paths below are relative to `agents-plugin-tool/`; fixture paths are under `internal/wsdashboard/testdata/` unless `internal/wswhiteboard/testdata/` is stated.

Note on earlier tally: the provisional summary line read `geometry/pointer 13; state/lifecycle 5; timeout/kill 3`, but row-by-row grouping of the 21 unlisted failures is 12 geometry/pointer (this ticket), 6 state/lifecycle (4 new in `261228-bug-hosted-ubuntu-browser-state-lifecycle-reds` + 2 existing in `261227-research-browser-red-leftovers`), and 3 timeout/kill (2 in `261228-bug-hosted-ubuntu-browser-slow-hang-reds` + 1 excluded `TestTrackerDockingBrowser`).

Correction to earlier narrative: `TestGalleryLaunchBrowser` is not allow-listed in `agents-plugin-tool/scripts/browser-allow-list.txt`; only `TestGalleryBrowser` and `TestGalleryViewStateBrowser` are listed there, so the 21-unlisted count is accurate.

Partial legs from the same run are distinct coverage failures and are not counted as part of the 21 proven assertion failures: `dash0` missing 21 (`OverlayBroker` active), `dash4` missing 6 (`VoiceChunked` active), and `dash13` missing 1 (`HarnessInstructionsUI` active).

| Test | Package | Cluster | Observed mechanism / cause boundary | Evidence |
|---|---|---|---|---|
| `TestIdeShellPhase2Browser` | `wsdashboard` | footer geometry | dark/1200 alert center `616.5078125` vs required `600` (`16.5078125px` offset) | `internal/wsdashboard/testdata/ide-shell-phase2.browser.cjs:583` (`internal/wsdashboard/ide_shell_phase2_browser_test.go`) |
| `TestNewSessionModalBrowser` | `wsdashboard` | responsive geometry | 1280x800 modal body needs `698px` vs client `691px` (`7px` vertical scroll) | `internal/wsdashboard/testdata/new-session-modal.browser.cjs:989` (`internal/wsdashboard/new_session_modal_browser_test.go`) |
| `TestTicketMapDockBrowser` | `wsdashboard` | responsive geometry | dark `2560x1440`/`gal540` root+r1 overflow `12px`; tmexpand `2540..2556` + SVG `2541..2555` spill | `internal/wsdashboard/testdata/ticketmap-dock.browser.cjs:72` (`internal/wsdashboard/ticketmap_browser_test.go`) |
| `TestGalleryLaunchBrowser` | `wsdashboard` | localized geometry | at `680px` quick-launch Task Manager label wraps/truncates/overflows | `internal/wsdashboard/testdata/gallery-dock.browser.cjs:81` (called by `gallery-launch.browser.cjs:105`; `internal/wsdashboard/gallery_browser_test.go`) |
| `TestClockChipContainmentBrowser` | `wsdashboard` | font/clock geometry | `clock/de/rail/3599940000` glyph right `290.1875` vs box `290` = `0.1875px` real clip; `8ch`+`overflow:clip`; repeats in retries | `internal/wsdashboard/testdata/clock-chip-containment.browser.cjs:141`; `internal/wsdashboard/assets/dashboard.css:12-21` (`internal/wsdashboard/clock_chip_containment_browser_test.go`) |
| `TestBoardToolbarCollapseBrowser` | `wsdashboard` | responsive geometry | `ko`/`520px` chooses dropdown vs required inline 2-row layout | `internal/wsdashboard/testdata/board-toolbar-collapse.browser.cjs:254` (`internal/wsdashboard/board_toolbar_collapse_browser_test.go`) |
| `TestTierRoutingUIBrowser` | `wsdashboard` | popover geometry | bundle modal picker entrance `aligned=false` (`topLayer=true`, `hit=true`); placement misses anchor left or `+/-4px` vertical gap tolerance | `internal/wsdashboard/testdata/tier-routing-browser-helpers.cjs:605` (`internal/wsdashboard/tier_routing_browser_test.go`) |
| `TestSettingsAndEmptyRootBrowser` | `wsdashboard` | localized/footer geometry | French rail footer label needs `216px` vs `196px` available at `220px` rail | `internal/wsdashboard/testdata/settings-root.browser.cjs:461` (`internal/wsdashboard/settings_browser_test.go`) |
| `TestWindowCameraBrowser` | `wsdashboard` | footer geometry | `en`/Win32 `armed+triggers@601` usage-toggle starts `187.390625` before right-region `188` => `0.609375px` clip | `internal/wsdashboard/testdata/footer-fit.cjs:117` (`window-camera.browser.cjs:1210`; `internal/wsdashboard/window_camera_browser_test.go`) |
| `TestChatBlockActionsBrowser` | `wsdashboard` | chat geometry | narrow pill overlaps last message line: pill `x376..404`/`y558.78125..586.78125` vs text right `379.34375`/bottom `559.671875` | `internal/wsdashboard/testdata/chat-actions.browser.cjs:57` (`internal/wsdashboard/chat_actions_browser_test.go`) |
| `TestContextBarMorphBrowser` | `wsdashboard` | context geometry | at `1280` zero-width spark leaves cue right `524.328125` beyond half right `509.65625` (`~14.67px` spill) | `internal/wsdashboard/testdata/context-bar-morph.browser.cjs:148` (`internal/wsdashboard/context_bar_morph_browser_test.go`) |
| `TestPanelHeaderRowsBrowser` | `wswhiteboard` | pointer geometry | LTR title text inside buffer click fails to open; preceding each-line clicks pass | `internal/wswhiteboard/testdata/panel-header-rows.browser.cjs:616` (`internal/wswhiteboard/panel_header_rows_browser_test.go`) |

## Decisions

- Zero open design decisions. Implementation-time diagnosis remains open to confirm Ubuntu font-metric/layout causes vs product layout/hit-test defects per row.
- Home Main authorization: `(9973)a`, `(9369)`, `(9917)`–`(9920)a` (allow-list tracking of observed baseline failures from run `52199861274` under independent hosted browser workflow ownership).
- Compatibility tier: `T0` vs `v0.56.2` (client-side CSS/layout/pointer repairs and allow-list maintenance only; no protocol, manifest, or durable store change).

## Constraints

- Scope: strictly the 12 tests listed above; do not widen into unrelated layout refactors.
- Exclusions: `TestTrackerDockingBrowser` (0.56s collateral deadline kill; must reverify unlisted), `TestAutoPermissionUIBrowser`, and `TestDaemonReloadToastBrowser` are excluded; `TestPhase1ProgressiveLookBrowser` and `TestEphemeralAuditBrowser` remain owned by `261227-research-browser-red-leftovers`.
- Keep existing test assertions unchanged; diagnose whether Ubuntu font metrics, viewport/container sizing, CSS rules, or pointer hit-testing cause each failure.
- Remove each test's corresponding entry from `agents-plugin-tool/scripts/browser-allow-list.txt` only after both an isolated run and a same-host full shard PASS for that test; report the warnings total on completion.
- Do not run tests, builds, or browsers on the Home Mac; execute verification on hosted Ubuntu CI or an authorized remote Linux lane.
- Keep `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` read-only. This `todo/` ticket needs no `ready/` promotion or Sage review while untriggered.

## Phases

### Phase 1: Diagnose and fix the 12 geometry and pointer failures on hosted Ubuntu

1. Reproduce each of the 12 tests individually on hosted Ubuntu (or an authorized remote Linux lane, never the Home Mac) with its exact viewport, locale, theme, and font setup to separate real layout/hit-test defects from Linux font-metric clipping.
2. Apply minimal, targeted fixes for each confirmed defect without changing existing test assertions. For `TestPanelHeaderRowsBrowser`, stay scoped to `internal/wswhiteboard` hit-testing; keep the remaining 11 fixes scoped to their `internal/wsdashboard` CSS/layout/positioning code.
3. For each fixed test, confirm an isolated PASS followed by a same-host full shard PASS (preserving all assertions), remove its corresponding line from `agents-plugin-tool/scripts/browser-allow-list.txt`, and record the warnings total.
