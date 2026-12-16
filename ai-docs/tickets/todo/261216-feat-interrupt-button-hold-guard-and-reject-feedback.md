---
title: 실행 중 인터럽트 버튼 0.5초 홀드 가드 및 짧은 탭 거부 피드백
---

# 0.5s Press-and-Hold Guard and Short-Tap Rejection Feedback for Running Interrupt Buttons

## Background

Clicking any running-turn interrupt button in the Werkschaft Dashboard currently sends `POST /s/<rid>/interrupt` immediately on a single accidental tap, interrupting active agent turns without confirmation. Meanwhile, destructive process/agent stop controls already share a press-and-hold helper (`window.WsHoldConfirm` in `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js:71-110,186-268,313-323`) with a 1.5s hold default, while none of the 5 direct turn-interrupt surfaces currently use press-and-hold or provide clear short-tap rejection feedback.

## Decisions

- **(5377) Guard all 5 running-turn interrupt button surfaces uniformly with a 0.5s hold:** Confirmed by Owner (`(5377)=a`). Apply a 500 ms press-and-hold guard via shared `window.WsHoldConfirm` across all 5 turn-interrupt surfaces so muscle memory stays consistent everywhere:
  1. Main composer (`#ibadge.ibadge` — `assets/dashboard.tmpl:61`, `assets/dashboard-actions.js:44`, `assets/dashboard-composer-status.js:602-624`, `assets/dashboard-composer.css:9-16`)
  2. Compact composer (`.ibadge.cc-stop` — `assets/dashboard-compact-composer.js:238-240,352-363,516-523`)
  3. Companion Messenger header (`data-action="interrupt-brain"`, `.ws-cm-ibtn.ws-cm-brain-action` — `assets/dashboard-companion-messenger.js:155-170`, `assets/dashboard-companion-messenger-control.js:432-458,758-759`)
  4. Whiteboard Overview agent card (`.d-ov-pop-action.d-ov-pop-danger` — `frontend/src/overview-agents.ts:670-679`, `assets/dashboard-board-mount.js:414-426`, `assets/dashboard-overview-agents.css:116-121`)
  5. Rig Studio header (`#studioAgentInterrupt.rsa-agent-btn` — `assets/companion-rig-studio.tmpl:261`, `frontend/src/lib/companion-rig-studio-author/agent-controls.ts:47-56,115-163`, `frontend/src/lib/companion-rig-studio-author/workspace.ts:688-691`)
  *Rejected:* guarding only the 3 chat/messenger surfaces or only the 2 composer surfaces.
- **(5378) Short-tap (<0.5s) rejection feedback:** Confirmed by Owner (`(5378)=a`). When the user releases an interrupt button before 500 ms elapses, cancel without invoking `/interrupt` and show all three tactile/visual cues:
  1. Strong horizontal shake animation on the button itself.
  2. An inline warning badge positioned directly above the button (localized via `wsi18n`, e.g., `"0.5초 길게 누르세요"` / `"Hold 0.5s to interrupt"`), auto-dismissing cleanly after display.
  3. Haptic vibration via `navigator.vibrate(...)` when supported by the browser/device (silently skipped otherwise).
  *Rejected:* playing a WebAudio warning tick sound; routing the short-tap warning to a bottom `WsToast` instead of an inline badge above the button.
- **Compatibility tier: T0 (transparent):** Client-side UI interaction guard only; `/s/<rid>/interrupt` API and daemon contracts remain unchanged.

## Constraints

- Follow matching manuals from `AGENTS.md`: `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`, and `ai-docs/manuals/testing.md`.
- **Reuse `window.WsHoldConfirm` (`assets/hold-confirm.js`)** (and the TS wrapper `frontend/src/ext-chat/api.ts:73-78` if applicable) rather than duplicating timer/pointer/keyboard hold state machines per surface. Preserve the existing 1500 ms hold duration and behavior for force-stop/process-stop controls (`dashboard-lead-menu.js`, `dashboard-rail-interactions.js`, `dashboard-holders.js`, `dashboard-bg-exec-monitor.js`).
- **Keep out of scope:** Held-message cancellation (`.hcancel`, `data-cancel` in `dashboard.tmpl:454`) and Exec HUD stop (`dashboard-exec-hud-peek.js:363-400,675-710`) are distinct controls and must remain untouched.
- **Accessibility & viewport safety:** Support keyboard press-and-hold (Enter/Space) as well as pointer hold; respect `prefers-reduced-motion` (keep the inline warning badge visible even when motion is reduced); ensure the inline warning badge above the button stays unclipped inside compact headers/popovers (portal/fixed/z-index positioning as needed) and cleans up timers/listeners on unmount or re-render.
- **Frontend asset build:** Because `frontend/src/` TypeScript modules (`overview-agents.ts`, `companion-rig-studio-author/agent-controls.ts`) are modified, rebuild bundled frontend assets and verify `generated_assets.go` parity.
- **Localization:** Add new short-tap warning copy to both `agents-plugin-tool/internal/wsi18n/tables/en.json` and `ko.json`.

## Phases

### Phase 1: Wire 0.5s `WsHoldConfirm` and short-tap shake/badge/vibrate rejection feedback across all 5 interrupt surfaces

- Extend `window.WsHoldConfirm` (`agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js`) with optional short-tap rejection callback/support (`onReject` / built-in short-tap feedback helper, distinguishing a quick tap/premature release from pointer-leave cancellation where appropriate) and configurable duration (`500` ms) while keeping existing 1500 ms callers unchanged.
- Add shared CSS for the 0.5s hold progress indicator, strong horizontal shake keyframes, and anchored inline above-button warning badge (matching `ai-docs/manuals/dashboard-style.md` borderless tonal styling and `prefers-reduced-motion` safety), plus localized strings in `en.json` and `ko.json`.
- Wire the 500 ms hold + rejection feedback across all 5 interrupt surfaces:
  - Main composer (`#ibadge.ibadge`)
  - Compact composer (`.ibadge.cc-stop`)
  - Companion Messenger header (`data-action="interrupt-brain"`)
  - Whiteboard Overview agent card (`.d-ov-pop-action.d-ov-pop-danger`)
  - Rig Studio header (`#studioAgentInterrupt.rsa-agent-btn`)
- Ensure double-firing is impossible while an interrupt request is already in flight (`.busy` / disabled state) and that tearing down or re-rendering any surface cleans up active hold timers and inline badges without DOM leaks.
- Add automated tests (JS/TS unit tests and Playwright/browser checks without fixed sleep timeouts per `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`) verifying:
  - Releasing before 500 ms triggers shake + inline above-button warning badge + `navigator.vibrate` call (when present) and sends zero `/interrupt` requests.
  - Holding for >=500 ms triggers the interrupt handler exactly once across all 5 surfaces.
  - Existing 1500 ms stop controls continue working unchanged.
