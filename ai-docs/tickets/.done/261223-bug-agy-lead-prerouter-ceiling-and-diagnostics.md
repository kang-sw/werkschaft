---
title: AGY 리드 사전 라우터 기본 권한 상한 누락 수정 및 실패 토스트·안전 진단 코드 개선
related:
  - 261222-feat-pre-router-observability-and-gate-cleanup
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 526fd8f3740f42a6
sage-review-completeness-reviewed: 526fd8f3740f42a6
completed: 2026-12-23
---

# Fix AGY lead pre-router permission ceiling and failure toast diagnostics

## Background

On live AGY top-level lead sessions (reproduced 2026-12-23 on Office PC at `60517203a069`), the reported sampled pre-router invocations failed within 0–14 ms before reaching the classifier LLM. The source guarantees this early return only when the failed eligibility/spec gates leave no targets; otherwise classifier acquisition remains reachable (`agents-plugin-tool/internal/wsagent/router_classifier.go#L45-L76`). Live telemetry from `/s/<id>/router` and `/api/ephemeral/calls` recorded `explore_spec_failed` (4/4) and `board_spec_failed` (2/2 before later turns hit `board_busy`), resulting in `no_targets` (fail-open to lead) and repeatedly displaying the failure toast `"Pre-router failed. Check Tier routing settings."` (`js.router.failure_toast`).

Root cause:
- Unlike Claude, Codex, and Werk, `agy` intentionally omits `PermissionLevels` (`internal/wsagent/agy.go`) and `NativeModes` (`internal/wsagent/agy_policy.go`) because AGY enforces permissions at prompt time rather than launch mode flags.
- However, `agyPermissionPolicy()` also omitted `LegacyDefault`, causing `legacyLevel()` (`internal/wsagent/backend_policy.go`) to return `""` for every mode.
- Delegated-authority and legacy-derived creation paths pass `detachedLeadFallback=true` (`agents-plugin-tool/internal/wsagent/create_slot_admission.go#L168-L177`), allowing fallback to `PermissionWorkdirWrite`; this is not unconditional for every `agent.spawn`. By contrast, `routerWorkerSpec` (`router_silent.go`) and silent launch re-admission (`runner_process.go`) strictly pass `detachedLeadFallback=false`, causing `agentCeiling` (`agent_admission.go`) to reject every read-only pre-router worker under an AGY lead regardless of worker harness (`werk` explore or `agy` board).

Secondary UX and observability defects exposed during triage:
1. `frontend/src/router-stack.ts` validates `runtime_failure.reason` but discards it in `observeFailures`, unconditionally showing the Tier Routing failure toast and `"Open Tier Routing"` action button even when the failure is an internal permission or runtime gate unrelated to Tier Routing (`agents-plugin-tool/frontend/src/router-stack.ts#L197-L221`; marker validation at #L40-L56).
2. `skipPreCardFailure` (`router_diagnostics.go`) drops the underlying Go error without recording any safe sub-classification, leaving `/api/ephemeral/calls` (`RouterSkip`) and `/s/<id>/router` (`RouterRuntimeFailure`) with only broad codes (`explore_spec_failed` / `board_spec_failed`) and leaving these endpoints unable to distinguish the underlying spec/admission cause (`agents-plugin-tool/internal/wsagent/router_diagnostics.go#L217-L227`).

## Decisions

- **(6676) [confirmed: a; generic toast clause corrected and confirmed via Owner WB (6680)=a, 2026-12-23 10:56 KST] Fix AGY default derived permission ceiling and add truthful failure toast copy + safe closed-enum sub-reason diagnostics together as a T0 bug ticket:**
  - **AGY derived default ceiling:** Set `LegacyDefault: PermissionWorkdirWrite` in `agyPermissionPolicy()` (`internal/wsagent/agy_policy.go`, matching `werk_approval.go`), so no-selection AGY leads derive a `workdir-write` ceiling that admits read-only pre-router workers at both spec construction (`router_silent.go`) and silent launch re-admission (`runner_process.go`).
    - Do **NOT** add `PermissionLevels` to `agy` registration (`internal/wsagent/agy.go`), because AGY has no `NativeModes` launch enforcement and advertising common lead permission controls on AGY would be false advertising.
    - Do **NOT** weaken `detachedLeadFallback=false` on router admission or alter Claude/Codex/Werk read-only lead enforcement.
  - **Safe closed-enum `sub_reason` diagnostics:** Add an optional, closed-enum `sub_reason` (`json:"sub_reason,omitempty"`) field to `RouterSkip` (`internal/wsdashboard/ephemeral_calls.go`) and `RouterRuntimeFailure` (`internal/wsdashboard/router.go`) derived strictly from classified sentinel causes at router spec/admission gates (e.g., `tier_resolution`, `parent_permission_ceiling`, `silent_launch_unsupported`, `worker_unavailable`, `backend_unavailable`, `cross_harness_refused`). Never emit raw `err.Error()` text, file paths, or user message contents, preserving the existing privacy invariant.
  - **Truthful pre-router failure toast:** Update `frontend/src/router-stack.ts` to inspect `runtime_failure.reason` and optional `sub_reason` when choosing toast copy and actions:
    - Show the Tier Routing toast (`js.router.failure_toast`) with the `"Open Tier Routing"` action (`js.router.open_tier_routing`) only for failures actually attributable to Tier Routing / classifier resolution (e.g., `classifier_acquire_failed`, `classifier_execute_failed`, or `explore_spec_failed`/`board_spec_failed` with `sub_reason: "tier_resolution"`).
    - For non-tier runtime/spec failures (e.g., `parent_permission_ceiling`, `silent_launch_unsupported`, `worker_unavailable`, `backend_unavailable`, `cross_harness_refused`, `board_reserve_failed`, `board_admission_failed`), display a truthful general pre-router failure toast (new localized i18n key across all 11 locale tables) indicating a general pre-router failure without asserting the final delivery destination, preserving existing marker timing, silent baselines, deduplication and cancellation suppression, without blaming Tier Routing settings or attaching the `"Open Tier Routing"` action button.
  - *Rejected:* Adding `PermissionLevels: LeadPermissionLevels()` to `agy.go` (false-advertises unenforced lead permission modes on AGY); mapping unverified AGY `"plan"` mode in `LegacyModes`; shipping only the ceiling fix without fixing the misleading toast and blind diagnostics (Option b); deferring the fix (Option c).
- **Compatibility Tier: T0 (transparent)** (per `AGENTS.md` `### Compatibility Tiers`; append the next available Scenario Sheet row after existing Row 72 in `ai-docs/manuals/release-compatibility.md` at implementation time without hardcoding a row number, coordinating with parallel ticket `261223-feat-hud-card-last-wakeup-timestamp`):
  - `agyPermissionPolicy().LegacyDefault` is in-process backend policy resolution with no on-disk schema, `/mcp` hello, or config manifest change.
  - `sub_reason` (`omitempty`) on `RouterRuntimeFailure` (`/s/<id>/router`) and `RouterSkip` (`/api/ephemeral/calls`) is strictly additive optional JSON; older Go and browser clients ignore unknown fields, and the updated frontend must handle absent `sub_reason` gracefully (implementation requirement for `validSnapshot` in `frontend/src/router-stack.ts`; current validation at `agents-plugin-tool/frontend/src/router-stack.ts#L40-L56` checks only marker ID and reason).

- **(6710) [technical, auto-confirmed fact-populator decision gap] Omit `sub_reason` for unclassified errors.** Use the optional field only for recognized closed-enum causes; omission preserves the existing `omitempty` contract and the planned unclassified-error omission test. Rejected: a fixed fallback enum, which adds a second unknown representation with no diagnostic benefit.

- **(6711) [technical, auto-confirmed autonomous design issue] Tag diagnostic causes at their originating gates.** Split combined unavailable gates when necessary so parent permission ceiling and cross-harness refusal remain distinct, preserving (6710) omission and whitelist sanitization through every projection. Rejected: classifying only by admission error type, which conflates distinct refusal causes.
- **(6712) [technical, auto-confirmed autonomous design issue] Verify the full derived-ceiling impact.** Cover unmapped AGY plan/bypass derivation, generic worker admission, harness-switch authority checks, and unchanged companion/Rig Studio policy because LegacyDefault applies to every unmapped mode. Rejected: no-selection-only regression coverage, which misses the adapter policy scope.

## Constraints

- **Binding manuals (`AGENTS.md` Implementation Conventions):** follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/live-ui-workflow.md`.
- **Strict privacy invariant:** Preserve `"Message contents and backend errors stay private"` (`internal/wsdashboard/ephemeral_calls.go`) and `"Reason is a short diagnostic code, never raw output"` (`internal/wsdashboard/router.go`). `sub_reason` must come exclusively from a whitelisted closed constant set; unknown/unclassified errors omit `sub_reason` per (6710), never `err.Error()`.
- **11-locale i18n parity:** Every new or updated toast i18n key must be present and translated in all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) under `agents-plugin-tool/internal/wsi18n/tables/` and pass `internal/wsi18n` parity and used-key tests.
- **No harness-name branches in common code:** Keep the ceiling fix inside `agy_policy.go`'s adapter-owned policy declaration (`LegacyDefault`); keep classifier/admission/toast code harness-neutral.
- **Inherited notification semantics:** Preserve predecessor `261222-feat-pre-router-observability-and-gate-cleanup` decision (6648): silent mount/reconnect/generation baselines, marker/card deduplication, and no toast for ordinary skips, cancellation or deadline fallback. Confirmed (6676) supersedes only the all-failures-to-Tier-Routing copy/action mapping.
- **No extra hot-path I/O:** Keep pre-router diagnostics strictly in memory (existing ring + runtime failure marker).

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261222-feat-pre-router-observability-and-gate-cleanup (2026-12-23, commit): "The silent exception is role-scoped. Non-router isolation and AGY mux defaults remain unchanged." — bearing: constrains
- 33911218b375 (2026-12-23, commit): "Implements §3 frontend diagnostics hook and §4 frontend pre-router runtime failure toasts and i18n" — bearing: supports
- cb7e45add04c (2026-12-06, commit): "ordinary lead defaults must not widen hidden companion authority or bypass shell-approval rejection." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/agy_policy.go; router_silent.go; internal/wsdashboard/router.go; frontend/src/router-stack.ts; locale tables |
| scope.surface | cross-module | wsagent admission and diagnostics feed wsdashboard RouterSkip and RouterRuntimeFailure, consumed by frontend |
| scope.new_public_symbol | yes | Phase 1 adds exported SubReason fields to RouterSkip and RouterRuntimeFailure |
| scope.new_type_contract | yes | Optional sub_reason JSON and closed-enum diagnostic contract |
| scope.test_surface | existing | internal/wsagent/router_failure_test.go; router_diagnostics_test.go; frontend/src/router-stack.test.ts; internal/wsdashboard/router_stack_browser_test.go under agents-plugin-tool/ |
| complexity.reuse_points | confirmed | Existing skipPreCardFailure, recordRuntimeFailure, validSnapshot, observeFailures and warning bridge |
| complexity.side_effect_risk | high | Changing the derived parent ceiling changes permission admission for AGY descendants |
| risk.correctness | high | Both spec construction and launch re-admission must enforce current parent authority |
| risk.fit | moderate | Reuses adapter policy and diagnostic channels; spec errors currently return heterogeneous unclassified errors |
| risk.test | moderate | Regression coverage spans admission, endpoint JSON, browser toasts and eleven locales |
| risk.security_or_contract | high | Permission ceiling and safe error classification must preserve authority bounds and prevent raw-error disclosure |

## Phases

### Phase 1: Fix AGY default permission ceiling and add safe pre-router sub-reason diagnostics & truthful toast copy

#### Backend AGY ceiling fix

- Set `LegacyDefault: PermissionWorkdirWrite` in `agyPermissionPolicy()` (`internal/wsagent/agy_policy.go`), keeping `PermissionLevels` unset on `agy` registration (`internal/wsagent/agy.go`) and keeping `NativeModes` / `LegacyModes` unchanged.
- Verify that an AGY top-level lead without explicit permission selection resolves its ceiling to `PermissionWorkdirWrite` in `agentCeiling` (`internal/wsagent/agent_admission.go`), allowing both `routerWorkerSpec` (`router_silent.go`) and silent launch re-admission (`runner_process.go`) to admit `PermissionReadOnly` explore (`werk` or other worker harness) and board (`agy`) workers while leaving Claude, Codex, and Werk read-only lead restrictions untouched.

#### Backend closed-enum `sub_reason` diagnostics

- Tag causes at their originating gates and split aggregate unavailable checks as needed; admission error type alone cannot distinguish cross-harness refusal from parent-ceiling refusal. Classify spec-builder errors inside `routerWorkerSpec` (`internal/wsagent/router_silent.go`) using sentinel/typed causes mapping to a fixed, whitelisted `sub_reason` enum (`tier_resolution`, `parent_permission_ceiling`, `silent_launch_unsupported`, `worker_unavailable`, `backend_unavailable`, `cross_harness_refused`).
- Carry optional `SubReason` (`json:"sub_reason,omitempty"`) through `skipPreCardFailure` (`router_diagnostics.go`), `RouterSkip` (`internal/wsdashboard/ephemeral_calls.go`), and `RouterRuntimeFailure` (`router_history.go`, `internal/wsdashboard/router.go`), enforcing whitelist sanitization so raw error strings can never leak.
- Append the next available T0 Scenario Sheet row to `ai-docs/manuals/release-compatibility.md` citing the additive JSON fields and reader/writer compatibility.

#### Frontend truthful failure toast, 11-locale i18n, and embedded assets

- Update `RuntimeFailure` and `validSnapshot` in `frontend/src/router-stack.ts` to accept optional bounded `sub_reason?: string` (tolerating payloads without `sub_reason` for backward compatibility).
- Update `observeFailures` / `warnFailure` in `frontend/src/router-stack.ts` so:
  - Tier/classifier failures (`classifier_acquire_failed`, `classifier_execute_failed`, or `explore_spec_failed`/`board_spec_failed` with `sub_reason === "tier_resolution"`) keep showing `js.router.failure_toast` with the `"Open Tier Routing"` action (`js.router.open_tier_routing`).
  - Non-tier runtime/spec failures (including `parent_permission_ceiling`, `silent_launch_unsupported`, `worker_unavailable`, `backend_unavailable`, `cross_harness_refused`, `board_reserve_failed`, `board_admission_failed`, or spec failures without `tier_resolution`) show a new localized general pre-router failure toast key (e.g., `js.router.runtime_failure_toast`) using neutral general failure copy without asserting the final delivery destination, without blaming Tier Routing settings or attaching the `"Open Tier Routing"` button.
- Translate the new key across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` and rebuild/sync embedded assets (`node frontend/build.mjs --install` and package-asset generation parity).

#### Verification

- Go unit and regression tests:
  - Cover unmapped AGY plan/bypass permission derivation, generic worker admission and harness-switch authority checks; assert unchanged companion/Rig Studio policy under (6712).
  - Add targeted unit coverage for `agyPermissionPolicy` / `agentCeiling` (`internal/wsagent`): AGY lead derives `PermissionWorkdirWrite` default ceiling without exposing `PermissionLevels`, AGY-lead `routerWorkerSpec` admits both `explore:small` and `whiteboard-executor:medium` read-only workers, and Claude/Codex/Werk read-only lead restrictions still reject unauthorized levels.
  - Extend `internal/wsagent/router_failure_test.go` and `router_diagnostics_test.go`: verify closed-enum `sub_reason` population on `RouterSkip` and `RouterRuntimeFailure` for spec failure gates (including `tier_resolution` vs `parent_permission_ceiling`), whitelist enforcement (no raw error text), and backward-compatible omission when unclassified.
  - Verify `internal/wsdashboard` router/ephemeral endpoint tests and `internal/wsi18n/keys_test.go` (11-locale parity + used-key check).
- Inherited visual reference: [pre-router mockup](../../assets/mockups/261217/user-message-ephemeral-router/index.html). Verify side by side with result captures that the intended visual delta is limited to failure-toast copy and actions, with inherited router layout preserved.
- Preserve `TestRouterFailureExploreSpecWithExistingTarget` and add partial-target-failure notification coverage under corrected (6676); test both emitted classifier codes `classifier_acquire_failed` and `classifier_execute_failed`.
- Frontend and browser checks (fast-verify first per `ai-docs/manuals/frontend-authoring.md`):
  - `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, package-asset generation parity, `internal/frontendcontract`.
  - Extend `frontend/src/router-stack.test.ts`: `validSnapshot` accepts both legacy `{id, reason}` and `{id, reason, sub_reason}`; tier-related failures render `js.router.failure_toast` + `"Open Tier Routing"` action; non-tier failures render the neutral general failure toast without the Tier Routing action.
  - Targeted browser test (`internal/wsdashboard/testdata/router-stack.browser.cjs` / `go test -tags browser -run TestRouterStack ./internal/wsdashboard`): verify both toast variants render accurately and deduplicate by marker ID.

### Result (75204443f9) - 2026-12-23

Ordinary AGY leads now derive `workdir-write` for unmapped modes. Both read-only router workers pass strict admission and launch. AGY still advertises no selectable permission levels. The adapter restricts this default to ordinary leads so hidden companions retain their previous authority and Rig Studio keeps its pack boundary. The ordinary lead prompt now includes the existing session scratchpad guidance.

Both diagnostic endpoints expose the same optional `sub_reason` from six allowlisted gate codes. Unclassified failures omit the field. Classifier failures and tier-resolution spec failures retain the existing **Tier routing** action. Other runtime failures use a neutral warning in all 11 locales. Transport failures keep their own message without a settings action. Compatibility scenario 73 records T0 in both directions.

- Focused `wsagent` race tests passed with 1,108 tests and subtests. All 68 targeted dashboard checks passed without short mode, including the 45 skipped in short mode. All 54 localization checks, the MCP and command adapter checks, and the Go wait and Windows guards passed.
- The frontend build produced 99 bundles with one existing size flag for `remote-chat.mjs` (1.1 MB). Package generation and `--check` passed. `npm run --prefix frontend verify` passed with 7,647 tests and six unrelated opt-in Chromium skips. The frontend contract and JS wait checks also passed after the browser fixture adjustment.
- All three `TestRouterStack` browser-tagged tests passed with Chromium at desktop and mobile widths. The transport fixture uses one event per failed attempt because events across frames can retry a failed read. Successful reads still exercise repeated events.
- Compared `/private/tmp/agy-router-emote-limes-jeep/comparison.png` with the inherited 261217 mockup side by side. The dock and history layout match within the existing split dashboard. The dashboard retains its active/total badge. Only the tier warning offers settings navigation.
- Full independent correctness, fit, test and performance review covered `6789f0e30d..75204443f9`. No Critical or Important findings remained. Fit noted that the built-in policy table omits the ordinary-only flag and its comment lacks the role qualifier. Dedicated AGY companion tests cover the restriction.
