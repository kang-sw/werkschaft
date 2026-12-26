---
title: 세션 컨트롤 패널 압축 유발 버튼(사이드카·워크플로우 적용) 0.5초 홀드 토글 통합
related:
  261226-feat-session-controls-midsession-workflow-and-delegation: soft overlap (ready/; also edits session-controls-panel.ts and session-controls-live.ts and adds mid-session workflow.mode controls; no hard ordering, whichever lands second applies the 0.5s hold contract to mid-session compaction-triggering workflow-mode controls)
  261224-feat-ws-curl-domain-auth-store-and-secret-modal: soft overlap (ready/, Phase 2 in flight on impl/develop/fall-manor-decay; edits session-controls-panel.ts, session-controls-live.ts, session-controls.ts and the panel unit test; no hard ordering, whichever lands second re-anchors)
  261224-feat-computer-use-remote-ssh-and-toggle-split: soft overlap (ready/; rights column and permission meter in session-controls-panel.ts, session-controls-live.ts and their tests; no behavior conflict, whichever lands second re-anchors)
  261218-feat-session-launch-mode-pin-and-forced-rotation-banner: related (landed /apply-workflow-mode forced rotation banner)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 64018b8e1e8fa821
sage-review-completeness-reviewed: 64018b8e1e8fa821
promoted: 2026-12-26
completed: 2026-12-27
---

# 0.5s hold for compaction-triggering controls on existing sessions

## Background

Two controls change a running session in a way that compacts it, and both fire on a single click today: the Whiteboard Sidecar switch in Session Controls, and the Apply button of the workflow-mode mismatch banner. An accidental click starts a checkpoint and session rotation that cannot be undone. The neighbouring Whiteboard-only switch already requires a hold.

Anchors verified at `dc04a4a52f`. Paths are under `agents-plugin-tool/`; `file:line` is claim evidence, locate by symbol.

- **Sidecar switch.** `frontend/src/lib/session-controls-panel.ts`: `mount()` (`:58`), `const draft = surface === "new"` (`:60`), `const holds = draft ? undefined : holdConfirm(window)` (`:61`), `boardHold` (`:137`), `bind()` (`:142`), `bind(sidecar, "whiteboardSidecar")` (`:146`, plain click on every surface), `show(sub, on)` and `draw(sidecar, ...)` (`:316-317`), `destroy()` (`:348`).
- **Sidecar write path.** `LiveOwner.change` / `write` (`frontend/src/lib/session-controls-live.ts:476`, `:489`) posts `{whiteboard_sidecar}` to `POST /agents/<id>/settings`; `internal/wsagent/http.go` calls `Runner.SetWhiteboardSidecar` (`board_sidecar_settings.go`), which goes through `switchHarnessTarget` to `rotateExternalSession` with trigger `whiteboard_sidecar` (`harness_switch.go:239-241`, `compaction_rotate.go`). Two cases do not rotate: an unchanged value, and a lead with no live, resumable or restored context (`commitInitialBoardMode`).
- **Workflow-mode apply.** The button is not part of the Session Controls panel and is not built by `dashboard-leads.js`. `frontend/src/workflow-mode-banner.ts` creates it in `render()` (`applyBtn`, `:341`), which replaces the whole card on signature changes (`:357`), and handles it through one document-level `click` listener (`:458`, `act === "apply"` at `:443`, `submitApply` `:365`). `internal/wsdashboard/assets/dashboard-leads.js` only mounts the banner and provides `host.post` for `/apply-workflow-mode`. The server writes a `ForceRotate` intent (`internal/wsagent/workflow_mode_apply.go:226`).
- **Whiteboard-only.** Hold durations live in `session-controls-panel.ts` (`boardHold`): 500ms to turn on (with reject text `js.wbonly.on.reject`), 1500ms to turn off (silent). `assets/dashboard-whiteboard-only.js` only mounts the composer controls and defines no duration. Whiteboard-only does **not** compact: `setWhiteboardOnlyOp` / `commitWhiteboardOnly` (`internal/wsagent/whiteboard_only.go`) only persist a record flag.
- **Hold primitive.** `assets/hold-confirm.js` (`window.WsHoldConfirm`), typed bridge `frontend/src/lib/hold-confirm.ts`. `attach(el, opts)` takes `duration`, `rejectText`, `onConfirm(el, held)`. It confirms on **release** after the duration elapsed, not when the timer fires. Keyboard: hold Enter or Space and release; key repeat is ignored. Early release shows `rejectText` when set; leave, `pointercancel`, Escape, element blur, window blur and hidden document abort. Escape is consumed, so it does not also close the panel. `eligible()` checks `hidden` on the button itself only, not on its ancestors.

## Decisions

- (7759) [confirmed — Owner (7759)=a, 2026-12-26 22:16 KST]: Existing-session compaction-triggering buttons of Session Controls — Whiteboard Sidecar on and off, and workflow-mode apply (`/apply-workflow-mode`) — use a 0.5s (`500ms`) hold. New Session draft controls stay single-click (nothing to compact before start). The Whiteboard-only switch keeps its current hold behavior.
  - Rejected: (b) dashboard-wide conversion including the composer harness picker, Companion Brain harness switch and account-slot switches; (c) Sidecar only, excluding workflow-mode apply.
- (9540) [technical]: Reuse `WsHoldConfirm` unchanged with an explicit `500ms` duration shared by both controls (one exported constant beside the typed bridge). Early release shows the existing `js.hold.hint` ("Hold to confirm") as `rejectText`; no new i18n keys. The live Sidecar row also appends that hint to its `title` and `aria-description`. Progress feedback matches existing hold buttons: the Sidecar row uses the panel bar (`.d-session-controls .d-hold-btn` in `dashboard-session-controls.css`); the banner button keeps the shared `d-hold-progress` fill with a color override suited to `.bp-go` in `dashboard-bootstrap-prompt.css` (the shared default is the failure color), honoring reduced motion. Without `WsHoldConfirm` a live control fails closed (disabled), never click-fires.
  - Teardown: cancel the Sidecar hold in `update()` whenever the row becomes disabled or hidden (Whiteboard-only turned off elsewhere hides only the parent `sub`), its `aria-checked` flips, or the revision changes; destroy the controller in `destroy()`. The banner destroys the old button's controller before `replaceWith` / `remove`, on `reset()` (session swap) and on dispose. No armed timer may survive into another session.
- (9541) [technical]: The hold applies only to existing sessions. The panel already distinguishes them by surface: `surface === "new"` is the draft (mounted by `dashboard-new-session.js:475`), `"composer"` and `"rail"` are live. Draft keeps the plain click with zero delay. A live toggle that happens not to rotate (no context yet) still holds; the UI does not try to predict it. The banner exists only for live sessions.
- (9542) [technical]: Soft overlap with `261226-feat-session-controls-midsession-workflow-and-delegation`, no hard dependency. Provide one small binding helper in `session-controls-panel.ts` (click on draft, 500ms hold on live, controller registered for cancel/destroy) so later rows reuse it; the banner uses the shared duration constant. Whichever ticket lands second keeps the hold on every compaction-triggering control: under that ticket's (8861)/(8924)/(8925) the panel's mode selector **and** its "Follow workspace default" reset post to `workflow-settings`, which queues rotation, so both need the hold; its delegation-posture switch does not compact and stays click.
- (9543) [technical]: Compatibility T0: frontend-only; no backend API, wire or store change, and no `release-compatibility.md` row.

## Constraints

- Convention: `ai-docs/manuals/frontend-authoring.md` (TypeScript authoring, lifecycle teardown, gates).
- Convention: `ai-docs/manuals/dashboard-style.md` (styling under `internal/wsdashboard/assets/`).
- Convention: `ai-docs/manuals/live-ui-workflow.md` (live-source check).
- Convention: `ai-docs/manuals/testing.md`: fake timers in unit tests, condition-based waits in Playwright, no raw sleeps.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` for shipped UI text.
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`); T0 per (9543), no scenario row.
- No edit to `hold-confirm.js`, `dashboard-leads.js` or `dashboard-whiteboard-only.js` is expected.
- `261224-feat-ws-curl-domain-auth-store-and-secret-modal` (checked at `impl/develop/fall-manor-decay` `017bd44eb4`): it replaces the `bind(curl, ...)` line a few lines below `bind(sidecar, ...)`, adds curl slot UI, `update()` draw calls and panel tests; `destroy()` and the sidecar lines are unchanged there. Its curl controls do not compact and stay click. Expect at most small textual conflicts.
- If `261226-feat-session-controls-midsession-workflow-and-delegation` is still unimplemented when this lands, the landing change also adds to that ticket a reciprocal `related:` entry and one constraint: its mode selector and mode reset hold for 500ms through this ticket's binding helper, while the posture switch and its reset stay click ((7759), (9542)). If an implementation branch or owner exists for it at that time, also notify the lead, since its implementer may already have read the ticket. If it already landed, apply the hold to those two controls here.
- Out of scope: other dashboard harness or account switches ((7759)=b), restart-band "Stop now" holds, and the banner's "Later" button.

## Prior Decisions

- 7844d42952 (2026-12-18, commit): "Use the committed panel contract so the live coordinator and the creation draft can own state separately." — bearing: supports
- acdf04cd8d (2026-12-23, commit): "Strictly gates visibility on workflow_mode_stale === true (with non-empty differing applied/effective modes) because Go omitempty omits false booleans" — bearing: constrains
- 261226-feat-session-controls-midsession-workflow-and-delegation (2026-12-26, Decisions): "(8861) [confirmed — Owner (7695)=a, 2026-12-26]: The mid-session `workflow.mode` switch and its rotation go through one new atomic server endpoint that persists the session override and triggers apply" — bearing: constrains
- f580ef4a75 (2026-12-25, commit): "Phase 1 item 4 requires surface=new to omit Hiring while preserving active-session behavior." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/lib/session-controls-panel.ts, frontend/src/lib/hold-confirm.ts, frontend/src/workflow-mode-banner.ts, dashboard-bootstrap-prompt.css, tests, hold-gestures.cjs |
| scope.surface | cross-module | Session Controls panel and the workflow-mode banner are separate bundles sharing lib/hold-confirm.ts |
| scope.new_public_symbol | yes | one exported duration constant beside holdConfirm in lib/hold-confirm.ts; no Go, wire or config symbol |
| scope.new_type_contract | no | HoldOptions and HoldController already cover duration, rejectText, cancel and destroy |
| scope.test_surface | existing | session-controls-panel.test.ts, session-controls-live.test.ts, workflow-mode-banner.test.ts, session-controls.browser.cjs, hold-gestures.cjs |
| complexity.reuse_points | confirmed | WsHoldConfirm.attach, boardHold and restart() in session-controls-panel.ts, installHoldConfirm fixture, hold() browser helper, js.hold.hint in all 11 locale tables |
| complexity.side_effect_risk | moderate | a hold that survives a rerender or session swap would start an irreversible rotation |
| risk.correctness | moderate | cancel and destroy ordering across update(), card replacement, reset and dispose |
| risk.fit | low | follows the existing boardHold and restart-band pattern in the same panel |
| risk.test | moderate | browser sidecar steps run under an open rail popover; the banner has no browser fixture state yet |
| risk.security_or_contract | low | frontend-only; request bodies and endpoints unchanged per (9543) |

## Phases

### Phase 1: Hold binding for Sidecar toggle and workflow-mode apply, with tests

Intended behavior: on an existing session, turning the Sidecar on or off (composer popover and rail menu) and applying a workflow mode each require a 500ms hold and fire exactly once on release. The New Session draft and Whiteboard-only behave as before.

Scope:
- `session-controls-panel.ts`: the binding helper of (9542), applied to `sidecar`, with the teardown of (9540).
- `workflow-mode-banner.ts`: bind the Apply button through `WsHoldConfirm`, remove its path from the plain `click` listener, keep the pending/queued duplicate guards, focus restore and Escape dismissal, and send the `expected_mode` of the view shown at confirm time.
- CSS per (9540).
- Midsession handoff per `## Constraints`: update that ticket, or, if it already landed, apply the hold to its mode selector and mode reset with the same live unit cases as the Sidecar (click and early release post nothing, one 500ms hold posts once).
- Unit tests, `session-controls-panel.test.ts` (fake dom `installHoldConfirm`, `fireTimer(dom, 500)`):
  - live: `sidecar.click()` alone yields `changes == []`; pointerdown then pointerup before the timer also yields `changes == []` and shows the `js.hold.hint` badge; pointerdown, 500ms timer, pointerup yields exactly `[['whiteboardSidecar', false]]` from on, and `true` from off; same once for Enter and Space;
  - `pointercancel`, blur, a disabling update, Whiteboard-only turning off, and `destroy()` mid-hold leave `changes == []` and no `data-hold-state`;
  - live without `WsHoldConfirm`: the Sidecar is disabled and click yields nothing;
  - `surface: 'new'`: one `click()` emits the change;
  - existing Whiteboard-only 500/1500ms tests stay unmodified. Update the existing click-based Sidecar assertions, including the one in `session-controls-live.test.ts` (`sidecar.click()`).
- Unit tests, `workflow-mode-banner.test.ts` (it needs a hold fake or `installHoldConfirm`; its click-based apply cases become holds): click and early release post nothing; a 500ms hold posts `{expected_mode}` once; re-render, `reset()` and dispose mid-hold post nothing; without `WsHoldConfirm` the Apply button is disabled and click posts nothing.
- Browser, `internal/wsdashboard/testdata/session-controls.browser.cjs` (driven by `TestSessionControlsBrowser`):
  - replace both `activate(...whiteboardSidecar)` steps with `hold()` from `hold-gestures.cjs`, keeping the single-field POST body assertions. Both steps run while the rail popover is open and covers the composer controls (`activate()` dispatches `click` for that reason), so a real pointer hold needs the rail closed first (`closeRail`) or must run on the rail row; reopen the rail for its `waitChecked` assertions, and cover a hold on each surface;
  - `hold()` currently expects animation `d-hold-progress` unless the selector contains `whiteboardOnly`; extend that so the Sidecar row expects `d-hold-bar`;
  - add short click posts nothing, pointer leave and blur abort with no POST, Enter or Space hold posts once;
  - add workflow-mode banner cases (seed a stale, controllable lead state in the test): short click posts no `apply-workflow-mode`, a hold posts once;
  - cover a single-click Sidecar change on the New Session draft, and keep the Whiteboard-only cases unchanged.

Verification (from `agents-plugin-tool/`):
- `cd frontend && npm run verify && npm run build` (`verify` = typecheck, unit tests, `test:node`, source-contract and testwait-ratchet guards).
- `go test -tags browser ./internal/wsdashboard -run '^(TestSessionControlsBrowser|TestWorkflowModeBanner.*)$' -count=1 -v` via local `exec.locked`, headless, with the Playwright environment from worker notes; a SKIP is not a pass. `session_controls_browser_test.go` is `//go:build browser`, so without the tag it is silently not compiled; the output must contain `--- PASS: TestSessionControlsBrowser`.
- `node --test internal/wsdashboard/testdata/hold-confirm.test.cjs`.
- Live-source check of composer popover, rail menu and banner per `live-ui-workflow.md`.

Done when: the scope above is landed and every verification item passes.

### Result (432fa9508d) - 2026-12-27

On an existing session, the Whiteboard Sidecar switch (composer popover and rail menu) and the workflow-mode Apply button each need a 500ms hold and post once on release. The New Session draft stays single-click and Whiteboard-only is unchanged.

- `COMPACTION_HOLD_MS` in `lib/hold-confirm.ts` is the shared duration. `bindCompacting(el, confirm)` in `session-controls-panel.ts` is the helper for later compacting rows. It covers live surfaces only; the draft binds its own click.
- The hold is cancelled or destroyed on a disabling update, a flipped value, a changed revision, Whiteboard-only turning off, card replacement, session swap and dispose. Without `WsHoldConfirm` both controls are disabled.
- Beyond the plan: the `js.hold.hint` text shows only while a control can be held; the Apply label keeps at least 4.5:1 contrast while filling, and the fill is clipped to the button; `TestSessionControlsBrowser` gained a phone-size touch pass (`testdata/session-controls-touch.cjs`).
- `261226-feat-session-controls-midsession-workflow-and-delegation` carries the related entry and the hold constraint.
- Develop `c351addab6` (ws-curl) is merged in `6fb8a723b6`. Curl slot controls stay click: granting a slot does not compact.

Verification:
- At `6fb8a723b6`: frontend build and `npm run verify` pass (5543, 2632 with 3 skipped, and 57 tests); `TestSessionControlsBrowser` (desktop and phone), `TestWorkflowModeBanner*`, `TestBoardJSONGoldenParity` and `TestCSSClassesDoNotCollideAcrossModules` pass; the package asset check passes.
- After the test-only repair `432fa9508d`: `TestSessionControlsBrowser` passed twice, the panel unit file passes 51/51, and typecheck and `TestJSTestwaitRatchet` pass.
- Review: correctness, fit, test and performance on the branch, a second round on the repairs, correctness and fit on the merge, and a closure check on `432fa9508d`. No Critical or Important finding.

Not verified:
- The live-source check was waived by the lead; isolated-server screenshots stand in for it.
- Native long-press on a real phone and iOS Safari are untested. Headless Chromium has no native long-press.
