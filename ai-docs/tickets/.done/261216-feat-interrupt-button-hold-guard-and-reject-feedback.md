---
title: 인터럽트 버튼 및 화이트보드 전용 켜기 0.5초 홀드 가드와 짧은 탭 거부 피드백
related:
  261126-feat-ws-dashboard-conv-whiteboard-only-mode: preserves mode semantics; revises composer activation gesture
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6e2f9e3b74a1b937
sage-review-completeness-reviewed: 6e2f9e3b74a1b937
completed: 2026-12-17
---

# 0.5s Hold Guard and Short-Tap Feedback for Interrupt Buttons and Whiteboard-Only Activation

## Background

Clicking any of the five listed running-turn interrupt buttons currently invokes its interrupt action on a single tap, without a hold guard. Main composer uses `POST /s/<rid>/interrupt` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-actions.js#L44`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-status.js#L602-L624`); Overview uses the same route (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-mount.js#L428-L433`). Messenger and Rig Studio delegate to the mounted composer via `wsCompanionCompact: "interrupt"`, with `POST /agents/<rid>/interrupt` fallbacks (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js#L432-L458`, `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/agent-controls.ts#L124-L145`). Compact composer invokes its supplied `onStop` callback (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.js#L523`); the command-modal caller wires it through `stopMiniRun()` to `miniClient.stop(lead)` (`agents-plugin-tool/frontend/src/command-modal.ts#L639-L647`, `agents-plugin-tool/frontend/src/command-modal.ts#L1437`), whose adapter posts to `/s/<leadRid>/mini-chat/stop` (`agents-plugin-tool/frontend/src/lib/command-modal-adapters.ts#L780-L781`, `agents-plugin-tool/frontend/src/lib/command-modal-adapters.ts#L876-L878`). Meanwhile, destructive process/agent stop controls already share a press-and-hold helper (`window.WsHoldConfirm` in `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js:71-110,186-268,313-323`) with a 1.5s hold default, while none of the 5 direct turn-interrupt surfaces currently use press-and-hold or provide clear short-tap rejection feedback.

The composer footer `#wbonly` toggle already uses `window.WsHoldConfirm`: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L61` renders `<button type="button" class="wbonly-btn" id="wbonly" aria-pressed="true|false" title="{{t "composer.wbonly.title"}}">` inside `.cfoot-actions`; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-whiteboard-only.js#L127-L133` attaches the controller with numeric `duration: 1500`, `shouldHold` only while `aria-pressed="true"`, and `onConfirm: wbConfirmToggle`; `wbConfirmToggle(el, held)` maps a plain click (`held === false`) to ON and a completed hold (`held === true`) to OFF (`dashboard-whiteboard-only.js#L108-L117`). Without the controller, the click fallback at `dashboard-whiteboard-only.js#L134-L141` still permits a plain click to turn ON and refuses OFF. While ON, `wbApply` sets the title to `js.wbonly.off.title` (`dashboard-whiteboard-only.js#L29-L42`; key present in all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables at line 7421, English `Hold 1.5s to turn off Whiteboard only`), and while OFF it restores the saved server-rendered `composer.wbonly.title`. The New Session dialog whiteboard-only switch `[data-wb-only-switch]` is an instant click toggle (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-new-session.js#L230-L237,L473,L755`; covered by `testdata/lead-popover.test.cjs#L283-L285` and `testdata/new-session-modal.browser.cjs#L256-L258,L302`). The TS `holdButton` wrapper (`agents-plugin-tool/frontend/src/ext-chat/api.ts#L73-L78`) calls `WsHoldConfirm.attach` with only `onConfirm` and therefore uses the default duration.

## Decisions

Approval provenance: `git log -1 --format=%B 855b3b6773` records settled `(5377)-(5378)=a` for this ticket in its AI Context.

- **(5377) Guard all 5 running-turn interrupt button surfaces uniformly with a 0.5s hold:** Confirmed by Owner (`(5377)=a`). Apply a 500 ms press-and-hold guard via shared `window.WsHoldConfirm` across all 5 turn-interrupt surfaces so muscle memory stays consistent everywhere:
  1. Main composer (`#ibadge.ibadge` — `assets/dashboard.tmpl:61`, `assets/dashboard-actions.js:44`, `assets/dashboard-composer-status.js:602-624`, `assets/dashboard-composer.css:9-16`)
  2. Compact composer (`.ibadge.cc-stop` — `assets/dashboard-compact-composer.js:238-240,352-363,516-523`)
  3. Companion Messenger header (`data-action="interrupt-brain"`, `.ws-cm-ibtn.ws-cm-brain-action` — `assets/dashboard-companion-messenger.js:155-170`, `assets/dashboard-companion-messenger-control.js:432-458,758-759`)
  4. Whiteboard Overview agent card (`.d-ov-pop-action.d-ov-pop-danger` — `frontend/src/overview-agents.ts:670-679`, `assets/dashboard-board-mount.js:428-433`, `assets/dashboard-overview-agents.css:116-121`)
  5. Rig Studio header (`#studioAgentInterrupt.rsa-agent-btn` — `assets/companion-rig-studio.tmpl:261`, `frontend/src/lib/companion-rig-studio-author/agent-controls.ts:47-56,115-163`, `frontend/src/lib/companion-rig-studio-author/workspace.ts:688-691`)
  *Rejected:* guarding only the 3 chat/messenger surfaces or only the 2 composer surfaces.
- **(5378) Short-tap (<0.5s) rejection feedback:** Confirmed by Owner (`(5378)=a`). When the user releases an interrupt button before 500 ms elapses, cancel without invoking `/interrupt` and show all three tactile/visual cues:
  1. Strong horizontal shake animation on the button itself.
  2. An inline warning badge positioned directly above the button (localized via `wsi18n`, e.g., `"0.5초 길게 누르세요"` / `"Hold 0.5s to interrupt"`), auto-dismissing cleanly after display.
  3. Haptic vibration via `navigator.vibrate(...)` when supported by the browser/device (silently skipped otherwise).
  *Rejected:* playing a WebAudio warning tick sound; routing the short-tap warning to a bottom `WsToast` instead of an inline badge above the button.
- **Confirmation timing (auto-confirmed).** Follow (5377)'s shared `WsHoldConfirm` behavior. At 500 ms the control becomes ready. Confirm only on a valid pointer release inside the button or matching Enter/Space release while still eligible. Firing at readiness would bypass cancellation after the threshold (`assets/hold-confirm.js:94-110,125-168`, `testdata/hold-confirm.test.cjs:135-191,238-254`).
- **Standalone Studio assets (auto-confirmed).** Rig Studio assembles its own stylesheets and translation subset (`agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go:141-169,237`). Include the shared feedback styles and localized warning key in that assembly so (5378) also works outside the dashboard shell.
- **(5473) Composer whiteboard-only activation uses the same 0.5s guard and rejection feedback:** Owner confirmed `(5473)=a` on 2026-12-17 at 10:19 KST before implementation. Apply a 500 ms hold to turn ON the composer footer `#wbonly` toggle, with the same shake, localized above-button warning and supported vibration for a valid premature ON release as (5378). Turning OFF retains its existing 1500 ms hold and cancellation behavior. The New Session dialog `화이트보드 전용으로 만들기` switch stays an instant toggle. This **supersedes e43c79cafb** only for immediate composer ON and absent-helper ON permission: accidental activation must be guarded before changing mode. Preserve its OFF hold and revision reconciliation protections.
  *Rejected:* applying the hold to the New Session dialog switch too; a post-enable click cooldown instead of a pre-enable hold.
- **(5492) Per-gesture duration and state snapshot (technical, auto-confirmed from fact-populator gap).** Extend `opts.duration` to accept a function `(el) => milliseconds` in addition to its existing numeric form, resolving it once at hold start for both timer and progress styling. On `#wbonly`, snapshot the starting pressed state: OFF selects 500 ms and ON selects 1500 ms. A confirmed release may invert only that captured state; any intervening server/state transition invalidates the gesture, including a flip back. Reject `held === false` and retire `wbConfirmToggle`'s `on = !held` plain-click mapping. Preserve numeric/default 1500 ms behavior and safe fallback for invalid duration values.
  *Rejected:* a second duration state machine or fixed ON/OFF fields in the shared helper — a callback keeps mode knowledge in its consumer and reuses attach/delegate timing and cleanup.
- **(5493) OFF feedback scope (announced, auto-confirmed from fact-populator gap).** New shake/badge/vibrate feedback applies to premature **ON** release only; OFF cancellation stays unchanged. Citation: (5473) adds feedback when activating and retains existing OFF behavior; e43c79cafb establishes the OFF baseline. Extending new feedback to OFF would expand that confirmed scope.
- **(5494) State-specific localization (technical, auto-confirmed from fact-populator gap).** Add `js.wbonly.on.title` and `js.wbonly.on.reject` across all 11 tables; both keys intentionally use the same copy, with English `Hold 0.5s to turn on Whiteboard only` and Korean `화이트보드 전용을 켜려면 0.5초 길게 누르세요`. Use ON guidance for the OFF-state tooltip and accessible label, including initial template rendering, and the ON rejection badge. Keep ON-state OFF guidance at 1.5s. Reuse common feedback rendering with control-specific copy.
  *Rejected:* interrupt wording for a mode toggle — it describes the wrong action. New Session uses its existing separate keys.
- **(5495) TypeScript wrapper integration (technical, auto-confirmed from fact-populator gap).** Where consumers use `holdButton`, expose optional shared duration/rejection options while preserving its existing default call form and 1500 ms behavior. Match shared option types in affected declarations.
  *Rejected:* duplicating timing/feedback logic inside TypeScript consumers — it would diverge from shared cancellation and click suppression.
- **(5496) Interrupt warning localization (technical, auto-confirmed from completeness reviewer).** Use `js.interrupt.hold.reject` for all five interrupt rejection badges, with English `Hold 0.5s to interrupt` and Korean `중단하려면 0.5초 길게 누르세요`; populate all 11 locale tables and the standalone Studio subset.
  *Rejected:* per-surface warning keys — the action and duration are identical across the five controls.
- **(5497) Visual verification boundary (technical, auto-confirmed from completeness reviewer).** Reuse existing browser fixtures for all six surfaces. Capture the above-button badge at desktop 1440x900 and narrow 390x844 (or the surface's existing minimum supported viewport if larger; record it), in light/dark themes; include reduced-motion coverage and standalone Studio. Assert badge bounds stay in the viewport and outside ancestor clipping, and cleanup removes badge DOM after dismissal/teardown. Record chosen shake, badge-dismiss and vibration parameters in Result; these are implementation details, not new product decisions.
  *Rejected:* a new visual harness or unspecified screenshots — existing fixtures can verify the actual clipping risk with bounded captures.
- **Compatibility tier: T0 (transparent).** The guard is local to each control. Existing HTTP routes, frame messages and daemon contracts stay unchanged.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow matching manuals from `AGENTS.md`: `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`, and `ai-docs/manuals/testing.md`.
- **Reuse `window.WsHoldConfirm` (`assets/hold-confirm.js`)** (and the TS wrapper `frontend/src/ext-chat/api.ts:73-78` if applicable) rather than duplicating timer/pointer/keyboard hold state machines per surface. Preserve the existing 1500 ms hold duration and behavior for force-stop/process-stop controls (`dashboard-lead-menu.js`, `dashboard-rail-interactions.js`, `dashboard-holders.js`, `dashboard-bg-exec-monitor.js`).
- **Whiteboard-only boundaries:** Preserve persistence, POST/revision reconciliation and mid-hold SSE/multi-tab protection. New Session `[data-wb-only-switch]` remains instant; do not reuse changed composer guidance there. With no `WsHoldConfirm`, composer ON and OFF must both fail closed without requests or optimistic/local-storage mutation.
- **Keep out of scope:** Held-message cancellation (`.hcancel`, `data-cancel` in `dashboard.tmpl:458`) and Exec HUD stop (`dashboard-exec-hud-peek.js:363-400,675-710`) are distinct controls and must remain untouched.
- **Accessibility & viewport safety:** Support keyboard press-and-hold (Enter/Space) as well as pointer hold; respect `prefers-reduced-motion` (keep the inline warning badge visible even when motion is reduced); ensure the inline warning badge above the button stays unclipped inside compact headers/popovers (portal/fixed/z-index positioning as needed) and cleans up timers/listeners on unmount or re-render.
- **Frontend asset build:** Because `frontend/src/` TypeScript modules (`overview-agents.ts`, `companion-rig-studio-author/agent-controls.ts`) are modified, rebuild bundled frontend assets with `npm run --prefix agents-plugin-tool/frontend build` and verify embed availability. `agents-plugin-tool/internal/wsdashboard/generated_assets.go#L15-L22` embeds the ignored `assets/generated/` output of `frontend/build.mjs`; it is not itself regenerated.
- **Localization:** Include English and Korean warning copy and keep all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables in sync as required by `TestOtherTablesHoldEveryEnglishKey` and `TestPlaceholdersMatchEnglish` (`keys_test.go:304-325,346-365`).

## Prior Decisions

- a97150c6ac (2026-12-05, commit): "Keep Interrupt inside the mounted compact composer to preserve held drafts and attachments; the unmounted HTTP fallback intentionally discards model envelopes and rehydrates state once." — bearing: constrains
- 30f2b221da (2026-11-24, commit): "Replaced live hosted rail hover archive button with conditional .drstop (single-click #i-moon when safe_stop, 1.5s red radial-fill press-and-hold #i-stop when unsafe) and replaced modal confirmations" — bearing: constrains
- 4e8295b23b (2026-12-04, commit): "Hold checks: a short tap posts nothing and shows .up-hold-tip outside .up-acct-id; Escape mid-hold clears the state and keeps the popover open" — bearing: supports
- e43c79cafb (2026-12-09, commit): "Keep ON immediate and require the shared 1500ms WsHoldConfirm bar hold for OFF, including keyboard, cancellation and trailing-click suppression. Preserve server revision reconciliation." — bearing: superseded by confirmed (5473) for composer ON and absent-helper ON only; OFF and reconciliation still constrain

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | hold-confirm.js, five interrupt surfaces, dashboard-whiteboard-only.js, shared CSS and dashboard.tmpl, companion_rig_studio.go and all wsi18n locale tables; dashboard-new-session.js switch stays instant |
| scope.surface | cross-module | WsHoldConfirm consumed by classic scripts including dashboard-whiteboard-only.js and frontend TypeScript modules |
| scope.new_public_symbol | no | Extend existing WsHoldConfirm/holdButton options and callbacks; no new top-level public helper is required |
| scope.new_type_contract | yes | opts.duration expands from numeric to number-or-function; optional rejection support and wrapper declarations match (5492), (5495) |
| scope.test_surface | existing | internal/wsdashboard/testdata/hold-confirm.test.cjs, internal/wsdashboard/testdata/whiteboard-only.test.cjs, internal/wsdashboard/testdata/new-session-modal.browser.cjs, internal/wsdashboard/testdata/lead-popover.test.cjs, frontend/src/overview-agents.test.ts, frontend/src/lib/companion-rig-studio-author/agent-controls.test.ts, all under agents-plugin-tool/ |
| complexity.reuse_points | confirmed | WsHoldConfirm attach and delegate with numeric duration and onCancel early-release reason; dashboard-whiteboard-only.js already attaches duration 1500 with shouldHold aria-pressed true |
| complexity.side_effect_risk | moderate | Shared helper also controls destructive 1500 ms stop actions and the existing #wbonly OFF 1500 ms hold |
| risk.correctness | moderate | Pointer and key cancellation, click suppression, request guards and #wbonly ON 500 ms versus OFF 1500 ms selection must stay consistent across six surfaces |
| risk.fit | moderate | Warning badge must remain visible in compact headers, popovers and the composer footer with reduced motion while the New Session dialog switch stays instant |
| risk.test | moderate | Five interrupt integrations plus #wbonly ON 500 ms and OFF 1500 ms behavior and legacy stop behavior require browser and unit coverage |
| risk.security_or_contract | moderate | Shared destructive-control helper changes can affect stop confirmation and #wbonly state reconciliation; existing HTTP routes stay unchanged |

## Phases

### Phase 1: Guard five interrupt surfaces and composer whiteboard-only activation with shared hold and rejection feedback

- Extend `window.WsHoldConfirm` (`agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js`) with optional short-tap rejection callback/support (`onReject` / built-in short-tap feedback helper, distinguishing a quick tap/premature release from pointer-leave cancellation where appropriate) and use its existing configurable duration (`duration: 500`) while keeping existing 1500 ms callers unchanged. Add callback duration and wrapper support from (5492)/(5495). Numeric duration is already supported at `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js#L71-L104`; `onCancel(el, reason)` already distinguishes `early-release` from other cancellation reasons (`hold-confirm.js#L68`, `hold-confirm.js#L125-L168`).
- Add shared CSS for the 0.5s hold progress indicator, strong horizontal shake keyframes, and anchored inline above-button warning badge (matching `ai-docs/manuals/dashboard-style.md` borderless tonal styling and `prefers-reduced-motion` safety), plus localized strings in all shipped locale tables.
- Replace the direct click paths with the 500 ms hold and rejection feedback on the five buttons below. Keep the underlying actions and routes in Background. A confirmed frame message invokes the existing composer action directly, with no second gesture. Scope the Overview binding to `[data-ov-action="interrupt"]` so sibling danger actions remain independent.
  - Main composer (`#ibadge.ibadge`)
  - Compact composer (`.ibadge.cc-stop`)
  - Companion Messenger header (`data-action="interrupt-brain"`)
  - Whiteboard Overview agent card (`.d-ov-pop-action.d-ov-pop-danger`)
  - Rig Studio header (`#studioAgentInterrupt.rsa-agent-btn`). Include the shared styles and warning key in the standalone CSS and `SubsetScriptKeys` assembly in `companion_rig_studio.go`.
- Update composer `#wbonly` via its existing `WsHoldConfirm.attach`: require a hold in both states, resolve 500 ms ON / 1500 ms OFF per gesture, and remove the old `held=false` activation path in `wbConfirmToggle`. Use the captured starting state and invalidate any gesture crossed by server/state changes so stale release cannot undo SSE or multi-tab reconciliation. Retire the absent-helper ON click bypass: the fallback must block both directions. Preserve the request/revision and optimistic rollback logic.
- Apply shared premature-release feedback to ON attempts with (5494)'s mode wording; leave OFF rejection unchanged. Update OFF-state title and aria guidance in `wbApply` and initial `dashboard.tmpl` rendering, not the New Session dialog's separate switch or keys. Clear active hold and feedback state on sync, boot, detach and teardown.
- Ensure double-firing is impossible while an interrupt request is already in flight (`.busy` / disabled state) and that tearing down or re-rendering any surface cleans up active hold timers and inline badges without DOM leaks.
- Add automated tests (JS/TS unit tests and Playwright/browser checks without fixed sleep timeouts per `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`) verifying:
  - A valid early release on each surface shows the localized badge, shakes the button unless motion is reduced, and invokes vibration when supported. Assert zero callbacks, interrupt messages or requests, including mini-chat stop. Leaving, Escape, blur, hiding or teardown cancels silently.
  - Exercise pointer and keyboard holds. Assert zero dispatch at readiness, then exactly one action on eligible release, even with a trailing click or repeated keydown. Check both mounted and fallback paths, including in-flight suppression and teardown. Update single-click expectations in `testdata/command-modal-{lifecycle,visual}.browser.cjs`, `testdata/overview-related-agents.browser.cjs`, `frontend-companion-messenger.test.js:1737-1766,1884` and the Rig Studio workspace tests. Verify that a short tap on the standalone Studio page renders the styled warning above the button in the selected locale.
  - Extend `testdata/whiteboard-only.test.cjs` and relevant browser fixtures for composer ON: no action at readiness; valid pointer/key release after 500 ms sends exactly one ON request; early release shows mode-specific feedback and changes no mode/storage/request state. OFF still needs 1500 ms and preserves cancellation feedback. Trailing clicks and repeated keys never cause extra toggles. A mid-hold server flip (including flip-back) or boot invalidates stale completion. Failure/revision reconciliation still behaves as before.
  - Test per-state duration callback evaluation and matching progress timing in `testdata/hold-confirm.test.cjs`, alongside numeric/default legacy callers. No-helper composer click/keyboard activation in either state must send zero requests and mutate neither pressed state nor storage. Test initial and dynamic localized tooltip/aria copy and reduced-motion badge cleanup/visibility.
  - Keep instant New Session expectations in `testdata/lead-popover.test.cjs` and `testdata/new-session-modal.browser.cjs`; update composer single-click ON assumptions in affected fixtures instead of weakening production guards. Run all-locale key/placeholder parity tests. Compare result captures for composer ON reject feedback, existing OFF progress and standalone Studio feedback against (5497)'s matrix and visibility/cleanup assertions.
  - Existing 1500 ms stop controls and default `holdButton` consumers continue working unchanged.

### Result (1b74789922) - 2026-12-17

All five interrupt buttons and composer Whiteboard-only activation now use
`WsHoldConfirm`. At 500 ms the gesture becomes ready. A valid pointer or
matching Enter/Space release dispatches once. Early release shows localized
guidance above the button for 1600 ms, shakes it horizontally up to 7 px for
360 ms unless reduced motion is requested, and requests a 40 ms vibration
when supported. All 11 locales and the standalone Studio bundle include the
guidance. On narrow screens compact Stop previously sat 6 px from the top,
so the running dialog now reserves 44 px for the warning.

Whiteboard-only snapshots the mode at press time and invalidates the gesture
on intervening changes, including a flip back. Both directions fail closed
without the helper. OFF retains its silent 1500 ms hold, destructive stops
retain their existing timing, and New Session remains instant. Existing
routes and frame messages are unchanged (T0).

**Verification**

- Frontend install, build, 88-bundle check, package asset generation and
  check, embedded assets, dashboard assembly, board parity and CSS budget
  passed. `npm run --prefix frontend verify` passed with 6,836 passes and
  three gated Chromium cases that passed separately. All three wait and
  Windows static guards, locale key and placeholder parity, and
  `TestWhiteboardOnlyRouteAndSSEPropagation` passed. Zero warnings.
- Chromium passed Command Modal including visual checks, Overview,
  Messenger, conversation polish, Reply Split, New Session and composer
  outcome checks. Studio passed the new delegated and fallback holds,
  pending protection and idle cleanup before the baseline failure below.
- Compared 52 captures in `/tmp/ws-hold-nerd-kooky-smile` against (5497).
  All six warnings appeared above their controls and passed clipping and
  hit tests in light and dark themes with normal and reduced motion at
  1440×900 and 390×844. Korean standalone Studio used its existing 1120×840
  narrow layout because chat collapses below 1100 px. Four additional
  captures showed the 1500 ms OFF progress bar across themes and widths.
  No raster files were committed.

**Review and follow-ups**

The lead's independent full review (`456f9194-01-findings.md`) cleared all
60 files in six commits from `d6d51ce5c9125fb4ed10f56ea6f297cbe1fd936c`
through `1b74789922abbfb5b6d1bf2f7d8594e759fd1195` with zero Critical and
zero Important findings. The lead verified 73/73 Node tests, static guards,
locale parity, Whiteboard-only route and SSE propagation, and Reply Split.
The overlap check against `origin/develop` at `b5577b7c98` found no semantic
interaction across 14 overlapping files. The lead waived duplicate worker
review and deferred two Minor items.

- HOLD-01 covers scroll repositioning in browsers without CSS anchor
  positioning (`agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js:84-110`).
- HOLD-02 covers initializing default waits before frame setup
  (`agents-plugin-tool/internal/wsdashboard/testdata/hold-gestures.cjs:213-238`).

The lead tracked two unrelated baseline failures separately (#68 and #70).
The idle badge in `agent-popover.browser.cjs:427` expects the muted token
while `dashboard-composer.css:313` uses 62% foreground. Studio's
`companion-rig-studio-4pane.browser.cjs:366,427` timed out waiting for an
inactive animation loop before `other.unknown`, alongside an HTTP 400 on
`legacy_wave`. The unmodified base reproduced the same timeout and response
at lines 355 and 416. Both failing assertions remain unchanged.
