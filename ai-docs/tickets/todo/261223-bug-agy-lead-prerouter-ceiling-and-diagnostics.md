---
title: AGY 리드 사전 라우터 기본 권한 상한 누락 수정 및 실패 토스트·안전 진단 코드 개선
---

# Fix AGY lead pre-router permission ceiling and failure toast diagnostics

## Background

On live AGY top-level lead sessions (reproduced 2026-12-23 on Office PC at `60517203a069`), every pre-router invocation deterministically fails within 0–14 ms before the classifier LLM is ever reached. Live telemetry from `/s/<id>/router` and `/api/ephemeral/calls` recorded `explore_spec_failed` (4/4) and `board_spec_failed` (2/2 before later turns hit `board_busy`), resulting in `no_targets` (fail-open to lead) and repeatedly displaying the failure toast `"Pre-router failed. Check Tier routing settings."` (`js.router.failure_toast`).

Root cause:
- Unlike Claude, Codex, and Werk, `agy` intentionally omits `PermissionLevels` (`internal/wsagent/agy.go`) and `NativeModes` (`internal/wsagent/agy_policy.go`) because AGY enforces permissions at prompt time rather than launch mode flags.
- However, `agyPermissionPolicy()` also omitted `LegacyDefault`, causing `legacyLevel()` (`internal/wsagent/backend_policy.go`) to return `""` for every mode.
- Normal `agent.spawn` (`create_slot_admission.go`) survived because it passes `detachedLeadFallback=true` (falling back to `PermissionWorkdirWrite`), whereas `routerWorkerSpec` (`router_silent.go`) and silent launch re-admission (`runner_process.go`) strictly pass `detachedLeadFallback=false`, causing `agentCeiling` (`agent_admission.go`) to reject every read-only pre-router worker under an AGY lead regardless of worker harness (`werk` explore or `agy` board).

Secondary UX and observability defects exposed during triage:
1. `frontend/src/router-stack.ts` validates `runtime_failure.reason` but discards it in `observeFailures`, unconditionally showing the Tier Routing failure toast and `"Open Tier Routing"` action button even when the failure is an internal permission or runtime gate unrelated to Tier Routing.
2. `skipPreCardFailure` (`router_diagnostics.go`) drops the underlying Go error without recording any safe sub-classification, leaving `/api/ephemeral/calls` (`RouterSkip`) and `/s/<id>/router` (`RouterRuntimeFailure`) with only broad codes (`explore_spec_failed` / `board_spec_failed`) and making live diagnosis impossible without code inspection.

## Decisions

- **(6676) [confirmed: a] Fix AGY default derived permission ceiling and add truthful failure toast copy + safe closed-enum sub-reason diagnostics together as a T0 bug ticket:**
  - **AGY derived default ceiling:** Set `LegacyDefault: PermissionWorkdirWrite` in `agyPermissionPolicy()` (`internal/wsagent/agy_policy.go`, matching `werk_approval.go`), so no-selection AGY leads derive a `workdir-write` ceiling that admits read-only pre-router workers at both spec construction (`router_silent.go`) and silent launch re-admission (`runner_process.go`).
    - Do **NOT** add `PermissionLevels` to `agy` registration (`internal/wsagent/agy.go`), because AGY has no `NativeModes` launch enforcement and advertising common lead permission controls on AGY would be false advertising.
    - Do **NOT** weaken `detachedLeadFallback=false` on router admission or alter Claude/Codex/Werk read-only lead enforcement.
  - **Safe closed-enum `sub_reason` diagnostics:** Add an optional, closed-enum `sub_reason` (`json:"sub_reason,omitempty"`) field to `RouterSkip` (`internal/wsdashboard/ephemeral_calls.go`) and `RouterRuntimeFailure` (`internal/wsdashboard/router.go`) derived strictly from classified sentinel causes at router spec/admission gates (e.g., `tier_resolution`, `parent_permission_ceiling`, `silent_launch_unsupported`, `worker_unavailable`, `backend_unavailable`, `cross_harness_refused`). Never emit raw `err.Error()` text, file paths, or user message contents, preserving the existing privacy invariant.
  - **Truthful pre-router failure toast:** Update `frontend/src/router-stack.ts` to inspect `runtime_failure.reason` and optional `sub_reason` when choosing toast copy and actions:
    - Show the Tier Routing toast (`js.router.failure_toast`) with the `"Open Tier Routing"` action (`js.router.open_tier_routing`) only for failures actually attributable to Tier Routing / classifier resolution (e.g., `classifier_spec_failed`, `classifier_failed`, or `explore_spec_failed`/`board_spec_failed` with `sub_reason: "tier_resolution"`).
    - For non-tier runtime/spec failures (e.g., `parent_permission_ceiling`, `silent_launch_unsupported`, `worker_unavailable`, `backend_unavailable`, `cross_harness_refused`, `board_reserve_failed`, `board_admission_failed`), display a truthful general pre-router failure toast (new localized i18n key across all 11 locale tables) indicating the pre-router fell back directly to the lead, without blaming Tier Routing settings or attaching the `"Open Tier Routing"` action button.
  - *Rejected:* Adding `PermissionLevels: LeadPermissionLevels()` to `agy.go` (false-advertises unenforced lead permission modes on AGY); mapping unverified AGY `"plan"` mode in `LegacyModes`; shipping only the ceiling fix without fixing the misleading toast and blind diagnostics (Option b); deferring the fix (Option c).
- **Compatibility Tier: T0 (transparent)** (per `AGENTS.md` `### Compatibility Tiers`; append the next available Scenario Sheet row after existing Row 72 in `ai-docs/manuals/release-compatibility.md` at implementation time without hardcoding a row number, coordinating with parallel ticket `261223-feat-hud-card-last-wakeup-timestamp`):
  - `agyPermissionPolicy().LegacyDefault` is in-process backend policy resolution with no on-disk schema, `/mcp` hello, or config manifest change.
  - `sub_reason` (`omitempty`) on `RouterRuntimeFailure` (`/s/<id>/router`) and `RouterSkip` (`/api/ephemeral/calls`) is strictly additive optional JSON; older Go and browser clients ignore unknown fields, and the updated frontend handles absent `sub_reason` gracefully (`validSnapshot` in `frontend/src/router-stack.ts`).

## Constraints

- **Binding manuals (`AGENTS.md` Implementation Conventions):** follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/live-ui-workflow.md`.
- **Strict privacy invariant:** Preserve `"Message contents and backend errors stay private"` (`internal/wsdashboard/ephemeral_calls.go`) and `"Reason is a short diagnostic code, never raw output"` (`internal/wsdashboard/router.go`). `sub_reason` must come exclusively from a whitelisted closed constant set; unknown/unclassified errors omit `sub_reason` or map to a fixed fallback constant, never `err.Error()`.
- **11-locale i18n parity:** Every new or updated toast i18n key must be present and translated in all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) under `agents-plugin-tool/internal/wsi18n/tables/` and pass `internal/wsi18n` parity and used-key tests.
- **No harness-name branches in common code:** Keep the ceiling fix inside `agy_policy.go`'s adapter-owned policy declaration (`LegacyDefault`); keep classifier/admission/toast code harness-neutral.
- **No extra hot-path I/O:** Keep pre-router diagnostics strictly in memory (existing ring + runtime failure marker).

## Phases

### Phase 1: Fix AGY default permission ceiling and add safe pre-router sub-reason diagnostics & truthful toast copy

#### Backend AGY ceiling fix

- Set `LegacyDefault: PermissionWorkdirWrite` in `agyPermissionPolicy()` (`internal/wsagent/agy_policy.go`), keeping `PermissionLevels` unset on `agy` registration (`internal/wsagent/agy.go`) and keeping `NativeModes` / `LegacyModes` unchanged.
- Verify that an AGY top-level lead without explicit permission selection resolves its ceiling to `PermissionWorkdirWrite` in `agentCeiling` (`internal/wsagent/agent_admission.go`), allowing both `routerWorkerSpec` (`router_silent.go`) and silent launch re-admission (`runner_process.go`) to admit `PermissionReadOnly` explore (`werk` or other worker harness) and board (`agy`) workers while leaving Claude, Codex, and Werk read-only lead restrictions untouched.

#### Backend closed-enum `sub_reason` diagnostics

- Classify spec-builder errors inside `routerWorkerSpec` (`internal/wsagent/router_silent.go`) using sentinel/typed causes mapping to a fixed, whitelisted `sub_reason` enum (`tier_resolution`, `parent_permission_ceiling`, `silent_launch_unsupported`, `worker_unavailable`, `backend_unavailable`, `cross_harness_refused`).
- Carry optional `SubReason` (`json:"sub_reason,omitempty"`) through `skipPreCardFailure` (`router_diagnostics.go`), `RouterSkip` (`internal/wsdashboard/ephemeral_calls.go`), and `RouterRuntimeFailure` (`router_history.go`, `internal/wsdashboard/router.go`), enforcing whitelist sanitization so raw error strings can never leak.
- Append the next available T0 Scenario Sheet row to `ai-docs/manuals/release-compatibility.md` citing the additive JSON fields and reader/writer compatibility.

#### Frontend truthful failure toast, 11-locale i18n, and embedded assets

- Update `RuntimeFailure` and `validSnapshot` in `frontend/src/router-stack.ts` to accept optional bounded `sub_reason?: string` (tolerating payloads without `sub_reason` for backward compatibility).
- Update `observeFailures` / `warnFailure` in `frontend/src/router-stack.ts` so:
  - Tier/classifier failures (`classifier_spec_failed`, `classifier_failed`, or `explore_spec_failed`/`board_spec_failed` with `sub_reason === "tier_resolution"`) keep showing `js.router.failure_toast` with the `"Open Tier Routing"` action (`js.router.open_tier_routing`).
  - Non-tier runtime/spec failures (including `parent_permission_ceiling`, `silent_launch_unsupported`, `worker_unavailable`, `backend_unavailable`, `cross_harness_refused`, `board_reserve_failed`, `board_admission_failed`, or spec failures without `tier_resolution`) show a new localized general pre-router failure toast key (e.g., `js.router.runtime_failure_toast`) stating that the pre-router could not run and fell back directly to the lead, without blaming Tier Routing settings or attaching the `"Open Tier Routing"` button.
- Translate the new key across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` and rebuild/sync embedded assets (`node frontend/build.mjs --install` and package-asset generation parity).

#### Verification

- Go unit and regression tests:
  - Add targeted unit coverage for `agyPermissionPolicy` / `agentCeiling` (`internal/wsagent`): AGY lead derives `PermissionWorkdirWrite` default ceiling without exposing `PermissionLevels`, AGY-lead `routerWorkerSpec` admits both `explore:small` and `whiteboard-executor:medium` read-only workers, and Claude/Codex/Werk read-only lead restrictions still reject unauthorized levels.
  - Extend `internal/wsagent/router_failure_test.go` and `router_diagnostics_test.go`: verify closed-enum `sub_reason` population on `RouterSkip` and `RouterRuntimeFailure` for spec failure gates (including `tier_resolution` vs `parent_permission_ceiling`), whitelist enforcement (no raw error text), and backward-compatible omission when unclassified.
  - Verify `internal/wsdashboard` router/ephemeral endpoint tests and `internal/wsi18n/keys_test.go` (11-locale parity + used-key check).
- Frontend and browser checks (fast-verify first per `ai-docs/manuals/frontend-authoring.md`):
  - `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, package-asset generation parity, `internal/frontendcontract`.
  - Extend `frontend/src/router-stack.test.ts`: `validSnapshot` accepts both legacy `{id, reason}` and `{id, reason, sub_reason}`; tier-related failures render `js.router.failure_toast` + `"Open Tier Routing"` action; non-tier failures render the general fallback toast without the Tier Routing action.
  - Targeted browser test (`internal/wsdashboard/testdata/router-stack.browser.cjs` / `go test -tags browser -run TestRouterStack ./internal/wsdashboard`): verify both toast variants render accurately and deduplicate by marker ID.
