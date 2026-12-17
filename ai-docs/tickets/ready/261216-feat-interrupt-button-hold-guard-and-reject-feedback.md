---
title: 실행 중 인터럽트 버튼 0.5초 홀드 가드 및 짧은 탭 거부 피드백
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 486ff39339fd470d
sage-review-completeness-reviewed: 486ff39339fd470d
---

# 0.5s Press-and-Hold Guard and Short-Tap Rejection Feedback for Running Interrupt Buttons

## Background

Clicking any of the five listed running-turn interrupt buttons currently invokes its interrupt action on a single tap, without a hold guard. Main composer uses `POST /s/<rid>/interrupt` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-actions.js#L44`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-status.js#L602-L624`); Overview uses the same route (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-mount.js#L428-L433`). Messenger and Rig Studio delegate to the mounted composer via `wsCompanionCompact: "interrupt"`, with `POST /agents/<rid>/interrupt` fallbacks (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js#L432-L458`, `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/agent-controls.ts#L124-L145`). Compact composer invokes its supplied `onStop` callback (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.js#L523`); the command-modal caller wires it through `stopMiniRun()` to `miniClient.stop(lead)` (`agents-plugin-tool/frontend/src/command-modal.ts#L639-L647`, `agents-plugin-tool/frontend/src/command-modal.ts#L1437`), whose adapter posts to `/s/<leadRid>/mini-chat/stop` (`agents-plugin-tool/frontend/src/lib/command-modal-adapters.ts#L780-L781`, `agents-plugin-tool/frontend/src/lib/command-modal-adapters.ts#L876-L878`). Meanwhile, destructive process/agent stop controls already share a press-and-hold helper (`window.WsHoldConfirm` in `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js:71-110,186-268,313-323`) with a 1.5s hold default, while none of the 5 direct turn-interrupt surfaces currently use press-and-hold or provide clear short-tap rejection feedback.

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
- **Keep out of scope:** Held-message cancellation (`.hcancel`, `data-cancel` in `dashboard.tmpl:458`) and Exec HUD stop (`dashboard-exec-hud-peek.js:363-400,675-710`) are distinct controls and must remain untouched.
- **Accessibility & viewport safety:** Support keyboard press-and-hold (Enter/Space) as well as pointer hold; respect `prefers-reduced-motion` (keep the inline warning badge visible even when motion is reduced); ensure the inline warning badge above the button stays unclipped inside compact headers/popovers (portal/fixed/z-index positioning as needed) and cleans up timers/listeners on unmount or re-render.
- **Frontend asset build:** Because `frontend/src/` TypeScript modules (`overview-agents.ts`, `companion-rig-studio-author/agent-controls.ts`) are modified, rebuild bundled frontend assets with `npm run --prefix agents-plugin-tool/frontend build` and verify embed availability. `agents-plugin-tool/internal/wsdashboard/generated_assets.go#L15-L22` embeds the ignored `assets/generated/` output of `frontend/build.mjs`; it is not itself regenerated.
- **Localization:** Include English and Korean warning copy and keep all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables in sync as required by `TestOtherTablesHoldEveryEnglishKey` and `TestPlaceholdersMatchEnglish` (`keys_test.go:304-325,346-365`).

## Prior Decisions

- a97150c6ac (2026-12-05, commit): "Keep Interrupt inside the mounted compact composer to preserve held drafts and attachments; the unmounted HTTP fallback intentionally discards model envelopes and rehydrates state once." — bearing: constrains
- 30f2b221da (2026-11-24, commit): "Replaced live hosted rail hover archive button with conditional .drstop (single-click #i-moon when safe_stop, 1.5s red radial-fill press-and-hold #i-stop when unsafe) and replaced modal confirmations" — bearing: constrains
- 4e8295b23b (2026-12-04, commit): "Hold checks: a short tap posts nothing and shows .up-hold-tip outside .up-acct-id; Escape mid-hold clears the state and keeps the popover open" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | hold-confirm.js, five interrupt surfaces, shared CSS, companion_rig_studio.go and all wsi18n locale tables |
| scope.surface | cross-module | WsHoldConfirm consumed by classic scripts and frontend TypeScript modules |
| scope.new_public_symbol | unknown | Phase 1 leaves onReject versus built-in feedback helper unsettled |
| scope.new_type_contract | unknown | Optional callback/support shape and TypeScript integration remain unspecified |
| scope.test_surface | existing | internal/wsdashboard/testdata/hold-confirm.test.cjs; frontend/src/overview-agents.test.ts; frontend/src/lib/companion-rig-studio-author/agent-controls.test.ts, all under agents-plugin-tool/ |
| complexity.reuse_points | confirmed | WsHoldConfirm.attach/delegate, existing duration and onCancel reason support in hold-confirm.js |
| complexity.side_effect_risk | moderate | Shared helper also controls destructive 1500 ms stop actions |
| risk.correctness | moderate | Pointer/key cancellation, click suppression and request guards must stay consistent across five surfaces |
| risk.fit | moderate | Warning badge must remain visible in compact headers and popovers with reduced motion |
| risk.test | moderate | Five distinct integrations plus legacy stop behavior require browser and unit coverage |
| risk.security_or_contract | moderate | Shared destructive-control helper changes can affect stop confirmation; existing HTTP routes stay unchanged |

## Phases

### Phase 1: Wire 0.5s `WsHoldConfirm` and short-tap shake/badge/vibrate rejection feedback across all 5 interrupt surfaces

- Extend `window.WsHoldConfirm` (`agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js`) with optional short-tap rejection callback/support (`onReject` / built-in short-tap feedback helper, distinguishing a quick tap/premature release from pointer-leave cancellation where appropriate) and use its existing configurable duration (`duration: 500`) while keeping existing 1500 ms callers unchanged. Duration is already supported at `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js#L71-L104`; `onCancel(el, reason)` already distinguishes `early-release` from other cancellation reasons (`hold-confirm.js#L68`, `hold-confirm.js#L125-L168`).
- Add shared CSS for the 0.5s hold progress indicator, strong horizontal shake keyframes, and anchored inline above-button warning badge (matching `ai-docs/manuals/dashboard-style.md` borderless tonal styling and `prefers-reduced-motion` safety), plus localized strings in all shipped locale tables.
- Replace the direct click paths with the 500 ms hold and rejection feedback on the five buttons below. Keep the underlying actions and routes in Background. A confirmed frame message invokes the existing composer action directly, with no second gesture. Scope the Overview binding to `[data-ov-action="interrupt"]` so sibling danger actions remain independent.
  - Main composer (`#ibadge.ibadge`)
  - Compact composer (`.ibadge.cc-stop`)
  - Companion Messenger header (`data-action="interrupt-brain"`)
  - Whiteboard Overview agent card (`.d-ov-pop-action.d-ov-pop-danger`)
  - Rig Studio header (`#studioAgentInterrupt.rsa-agent-btn`). Include the shared styles and warning key in the standalone CSS and `SubsetScriptKeys` assembly in `companion_rig_studio.go`.
- Ensure double-firing is impossible while an interrupt request is already in flight (`.busy` / disabled state) and that tearing down or re-rendering any surface cleans up active hold timers and inline badges without DOM leaks.
- Add automated tests (JS/TS unit tests and Playwright/browser checks without fixed sleep timeouts per `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`) verifying:
  - A valid early release on each surface shows the localized badge, shakes the button unless motion is reduced, and invokes vibration when supported. Assert zero callbacks, interrupt messages or requests, including mini-chat stop. Leaving, Escape, blur, hiding or teardown cancels silently.
  - Exercise pointer and keyboard holds. Assert zero dispatch at readiness, then exactly one action on eligible release, even with a trailing click or repeated keydown. Check both mounted and fallback paths, including in-flight suppression and teardown. Update single-click expectations in `testdata/command-modal-{lifecycle,visual}.browser.cjs`, `testdata/overview-related-agents.browser.cjs`, `frontend-companion-messenger.test.js:1737-1766,1884` and the Rig Studio workspace tests. Verify that a short tap on the standalone Studio page renders the styled warning above the button in the selected locale.
  - Existing 1500 ms stop controls continue working unchanged.
