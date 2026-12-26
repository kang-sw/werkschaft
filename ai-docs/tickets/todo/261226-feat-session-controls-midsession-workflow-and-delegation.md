---
title: 세션 컨트롤에서 세션 중 워크플로우 모드·위임 설정 전환 및 기본값 복귀
related:
  261224-feat-lead-direct-mode-delegation-toggle-and-sidecar-default: prerequisite (landed workflow.prefer_subagent; deferred live Session Controls toggle)
  261224-feat-per-session-workflow-mode-selector: prerequisite (landed New Session workflow.mode selector and session override)
  261218-feat-session-launch-mode-pin-and-forced-rotation-banner: prerequisite (landed launch pin, apply-workflow-mode forced rotation, stale banner)
---

# Mid-session Session Controls switching for workflow mode and delegation posture

## Background

Owner-approved (7682)=a: let a running lead session switch `workflow.mode` and `workflow.prefer_subagent` from the live Session Controls panel, plus a "Follow workspace default" reset. Landed prerequisites: commits `9dbeeef8d5`, `a55b8222a3`, `3c9b7bd0b1`, and the three related `.done` tickets. The lead-direct-mode ticket explicitly deferred a live Session Controls toggle ("Do not modify live Session Controls (/agents/<id>/settings) in this ticket"; (7511) rejected bundling it there).

Verified code anchors (paths under `agents-plugin-tool/` unless noted; `file:line` is claim evidence, locate by search):

- **Session Controls write route has no workflow fields.** `POST /agents/<id>/settings` (`wsagent/http.go:680`; `settingsRequest` at `http.go:228-245`) carries only model, effort, permission_mode, ext_chat, computer_use, curl, conv_history, dashboard_control, curl_slot_grants. New Session create accepts `workflow_mode` and `workflow_prefer_subagent` (`http.go:379`, `153-175`; persisted at `wsagent/runner_create_flow.go:52-62`).
- **A live session-scope config write already exists.** Dashboard `POST /api/config/set` and `/api/config/reset` (`wsdashboard/daemon_http.go:100-101` -> `handleConfigMutation`, `wsdashboard/config_routes.go:459-663`). Body `configRequest {scope:"session", target:<replyID>, context:{worktree, session}, key, value}`; requires TrustedWrite local+own (`:463`), a session context with a worktree (`:315`), and a session layer (`:345-355`). Writer: `sessionConfigAdapter` over `identity.Overrides` (`mcp/dashboard_settings_config.go:369-397`). Catalog: `workflow.mode` at `mcp/config_registry_tail.go:46-66`, `workflow.prefer_subagent` at `mcp/config_registry.go:381-402`; both lead-only (`RequiresLeadAuthority`, `settingsLead` at `dashboard_settings_config.go:423`).
- **prefer_subagent reaches a running session only partially.** It is not in `<ws-ambient>` (`wsagent/ambient.go:41-65` resolves only workflow.lang and the parallel-worktree directive). Reads are session-aware: manual render `mcp/playbook_vars.go:418-433` (`workflowPreferSubagentValue`), `mcp/workflow_manual_mode.go:179-201`, `mcp/playbook_render.go:225-240, 462-475`; the fs-nudge gate `mcp/lead_delegation_gate.go:271-299` resolves posture per call, so `off` suppresses the nudge immediately. Prose is manual-load-bound (catalog text "from the next workflow-manual load", `mcp/config_tuning_catalog.go:95`; hosted prompt embeds manual at launch/compaction restore, `wsagent/runner_instructions.go:177-184`).
- **No refresh hook for prefer_subagent.** The `Changed` callback (`mcp/dashboard_settings_config.go:274-283`) handles only `workflow.lang` (refreshAmbient) and `workflow.mode` (`WorkflowModeChanged` -> `Runner.RefreshWorkflowModes`, `wsagent/workflow_mode_state.go:244`); same for `mcp/dashboard_config.go:26-33`.
- **Rotation takes no target.** `POST /agents/<id>/apply-workflow-mode` (`http.go:502-512`; strict decode of `expected_mode` only; in leadControl, `http.go:885`). `conv.applyWorkflowMode` (`wsagent/workflow_mode_apply.go:130-263`) captures `effective := c.r.resolveWorkflowMode(rec).EffectiveID` (`:186`), which walks session > project > repo > global > builtin by `rec.WSKey` (`wsagent/workflow_mode_launch.go:215-220`). So a per-session switch must persist a session `workflow.mode` override first, then call apply with `expected_mode` = new value. Guards: lead only, not closed/handed-off/quitting, not unpublished clone, `harnessInstructionsEligible`, no deferred persist, `expected_mode` must equal effective else 409 `expected_mode_mismatch` (`:187`), 409 `conversation_busy` (`:192-208, 219`), 200 `already_applied` (`:209-217`). Success writes durable intent (PendingWorkflowMode, ForceRotate) plus queued manual compaction in one record write (`:225-247`); result `{ok, status:"queued", from_mode, to_mode}`.
- **Override write alone already raises the stale banner**: `config.Changed` (`config_routes.go:623`) -> `RefreshWorkflowModes` re-settles applied-vs-effective (`workflow_mode_state.go:44-63`), setting `workflow_mode_stale`; the banner shows `js.workflow_mode.banner.apply`.
- Plain folders resolve to vanilla (`workflow_mode_state.go:55-61`), so wsflow must be disabled there in the switcher.
- A later config edit never mutates an accepted rotation target (`workflow_mode_apply.go:10-15`); mid-session edits never flip a live session's tools (`workflow_mode_launch.go:194-200`).
- **Frontend.** `frontend/src/lib/session-controls-panel.ts`: `mount(host, options) -> {update, focus, destroy}`; `row()` = `button role=switch` (`:29-40`); columns "modes" (`:105-112`) and "rights" (`:114-124`); `draw()` (`:180-187`); restart bands only for permission keys (`:242-282`). `lib/session-controls.ts`: `Selections/ControlKey/RestartKey/PanelState` (`:3-47`), `workflowModeSupported?` already at `:29`. `lib/session-controls-live.ts`: `settings` key->wire map (`:74-77`), writes to `/agents/<id>/settings` (`:489-494`); no radio/segmented/action row exists. `frontend/src/workflow-mode-banner.ts` reads `workflow_mode_applied/effective/stale/fallback` from `GET /agents/<id>` (`:17-30, 140-167`), applies with `{expected_mode}` (`:169-172`), 409 tokens (`:174-179`); it is the classic-global `window.WsWorkflowModeBanner` mounted by `dashboard-leads.js`, not by the panel.
- `GET /agents/<id>` exposes `workflow_mode_*` but not prefer_subagent; read the live effective value via `GET /api/config/snapshot` scope session. `workspacePreferSubagent` skips the session layer (`wsdashboard/config_workflow_mode.go:76-86`); do not use it for the live value.
- **i18n.** `wsi18n/tables/{en,ko,de,es,fr,it,ja,pt-BR,ru,zh-Hans,zh-Hant}.json`. Reusable keys: `js.workflow.mode.{wsflow,vanilla}.{title,summary,badge}`, `js.workflow.mode.fallback(_hint)`, `js.workflow_mode.banner.*`, `js.controls.*`, `js.lead.workflow_mode.label`, `js.lead.workflow_mode.default` ("Follow workspace default ({0})"), `js.lead.workflow_prefer_subagent.label/description`. `js.controls.footer_modes` ("New sessions remember only modes.") must be checked so it does not misdescribe the new rows.

## Decisions

- (7682)=a: Author this follow-up ticket for mid-session Session Controls switching of `workflow.mode` and `workflow.prefer_subagent`, including a "Follow workspace default" reset. Skip `/lead-mockup` unless the Owner asks for A/B.

## Open Decision Queue

Last ID: (8862)

- (8860) [open] [policy] Mid-session `workflow.prefer_subagent` flip propagation:
  - (a) [rec] Inject an immediate `<ws-ambient>` posture-change refresh / next-turn hint alongside the immediate `fs-nudge` gate change, so lead prose obeys immediately without waiting for compaction.
  - (b) Keep `fs-nudge` immediate and show a UI hint that manual prose refreshes at next compaction/manual load (zero prompt-injection surface).
- (8861) [open] [policy] Mid-session `workflow.mode` switch + rotation API shape:
  - (a) [rec] Add an atomic server endpoint (e.g. `POST /agents/<id>/set-and-apply-workflow-mode`, or an optional `workflow_mode` field on `POST /agents/<id>/apply-workflow-mode`) so the session config write and rotation happen atomically without partial state on network drop.
  - (b) Client two-step: `POST /api/config/set` scope `session`, then `POST /agents/<id>/apply-workflow-mode`, reusing existing endpoints with the existing stale-banner fallback.
- (8862) [open] [announced] Compatibility tier: **T0** (additive UI rows in Session Controls plus an additive optional field/endpoint; existing `POST /api/config/set` and `POST /agents/<id>/apply-workflow-mode` unchanged vs baseline `v0.56.2`).

## Constraints

- Respect `ai-docs/manuals/frontend-authoring.md`, `dashboard-style.md`, `config-settings-ui.md`, `live-ui-workflow.md`, `release-compatibility.md`, and `testing.md`.
- Include an explicit "Follow workspace default" control that clears the session override (session-scope reset via `/api/config/reset`), mirroring the New Session `js.lead.workflow_mode.default` option; the override-vs-default display follows the landed rule (override shown only when active differs from workspace default).
- Skip `/lead-mockup` unless the Owner requests A/B (existing dashboard surface; see `live-ui-workflow.md`).
- `/api/config/set` requires TrustedWrite (local+own); non-owner viewers must have the new rows hidden or disabled (precedent: boardBusy/dashboardSupported gates).
- wsflow option disabled on plain (non-Git) folders; prefer_subagent stays 2-state on|off (landed (7491)).
- Verify against baseline `v0.56.2` that session-scope `workflow.mode` config writes behave as assumed before writing any compatibility row; amend Row 70/84 prose rather than hardcoding row numbers.
- Policy (7569)=a: only targeted `go test -race -run '^...'` on touched concurrent Go code; no unfiltered mega-package `-race`.

## Phases

### Phase 1: Session Controls mid-session switching, backend wiring, i18n, tests

Intended behavior: the live Session Controls panel shows a workflow-mode selector (wsflow/vanilla) and a delegation-posture (prefer_subagent) row for lead sessions, each with a "Follow workspace default" reset; switching mode persists a session override and drives the existing apply/rotation flow (shape per (8861)); posture flips take effect per (8860). Deferred: non-lead sessions, any third posture state.

Scope:
- Backend/API: wire session-scope writes and resets for both keys; implement the (8861) and (8860) outcomes once decided; keep existing endpoints unchanged.
- UI: add rows in `frontend/src/lib/session-controls-panel.ts` (extend `lib/session-controls.ts` types additively; `lib/session-controls-live.ts` handles writes, snapshot read for the effective prefer_subagent value, revision reconciliation); keep `dashboard-new-session.js` New Session selector in parity (shared keys/labels/override semantics); coordinate with `workflow-mode-banner.ts` so the banner and the new row do not double-apply and 409 `expected_mode_mismatch` / `conversation_busy` surface consistently.
- i18n: reuse existing keys where possible; add hints for both rows, the change-to-X confirm text, and a posture next-load hint (if (8860)=b); update all 11 `wsi18n/tables/*.json` locales and run the `wsi18n` sync/check.
- Tests: Go tests for any new endpoint/hook and guard ordering; FE unit tests for panel rows (reset, disabled states, plain-folder, non-owner); Playwright check of switch + reset + banner interaction per `testing.md` (condition-based waits).
- Verification: targeted Go tests, FE build/typecheck, i18n sync check, live-source UI check per `live-ui-workflow.md`.
