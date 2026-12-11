---
title: 컴패니언 좌하단 모델 선택을 브레인 설정의 기준으로 일원화
related:
  261128-feat-ws-companion-puppeteer-and-full-lead-messenger: Brain continuity and independent Body configuration
  261130-feat-ws-companion-three-tier-activation: activation and global Brain settings
  261203-feat-guide-step3-companion-harness-config: existing onboarding selector
  261205-feat-unified-composer-harness-model-popover: shared model and effort picker
  261201-feat-ws-selective-settings-export-import: portable transfer constraints
---

# Make the Companion Messenger picker authoritative for Brain model selection

## Background

The owner reported that selecting a model in the lower-left Companion composer soon showed the previous value again. The stopped view showed `gemini-4-hydrogen · high`, matching the observed global `agy.medium` resolution. The precise trigger remains unverified.

The compact composer writes conversation settings. Brain ensure resolves `dashboard.companion_work_tier` separately and can replace a mismatched conversation. A late read of the same conversation could also repaint stale state. Trace `leadFetch`, the settings and harness handlers, `EnsureBrainSession`, and the work-tier key. Verify both durable selection and displayed selection.

## Decisions

- (06) Make the existing lower-left Companion Messenger picker the canonical editor for the Brain model and supported effort. A successful selection must govern the current Brain and later reconciliation, reopen and restart. Keep the tier choice available as a preset in the picker.
- (06) In Companion Settings show the effective choice read-only with a path to the picker. Rejected: a second editable Brain selector in Settings. This supersedes the editable Settings control from 261130-feat-ws-companion-three-tier-activation. The owner wants one place to change this choice.
- (08) Reuse the existing picker and capture this as a standalone implementation ticket for Main Lead coordination.
- (09) Supersede decision 2107 of 261203-feat-guide-step3-companion-harness-config for Brain editing only. In Step 3 show the same read-only value and offer user-initiated navigation to the picker when available. Never require opening Companion to finish. Rejected: a separate first-time editor.
- (10) Tier presets follow subsequent routing changes. A direct model choice stays fixed. Rejected: copying the resolved model when a user chooses a preset.
- (11) Target T0. Use the existing global `dashboard.companion_work_tier` plus a Companion-owned routing bundle for direct picks. Persist the concrete harness, provider identifier, model and supported effort with the reference in one update. Preserve unrelated entries, including on name collisions. Retain legacy write/reset semantics, transfer dependencies and validation on rename, reset and import. Rejected: a second precedence layer or changing a shared tier, which could override a pick or affect unrelated agents.
- (12) Standalone todo for Main Lead integration and scheduling.

## Constraints

- Keep the global Companion boundary and preserve existing configured selections until the user changes them. Do not mutate shared capability tiers or the independent Body/Puppeteer selection. Preserve provider admission, busy-state restrictions, supported effort handling and continuity across a necessary handoff.
- Keep ordinary session selection semantics outside Companion. Retain existing launch and configuration compatibility.
- Follow `ai-docs/manuals/shipped-surface-boundary.md`, `performance.md`, `testing.md`, `release-compatibility.md`, `dashboard-style.md`, `live-ui-workflow.md`, `frontend-typescript.md` and `config-settings-ui.md` under the same directory for matching paths. Also follow `ws-mcp.md` if editing internal MCP paths.
- Preserve opt-in activation. Reading configuration must not start a Brain or fetch Soul data on Home. Preserve non-blocking onboarding, fallback warnings, Avatar-only Body configuration, and the existing locale set.
- Preserve the shared picker adapter `{harness, model, effort, provider}`, omit unsupported effort, keep staged confirmation for cross-harness switches, and retain local-control and child gates. Preserve raw-value export and portable import rules. Exclude credentials and provider endpoints.

## Prior Art

The pre-change reader in `agents-plugin-tool/internal/wsagent/companion_tier.go:237-252` resolves existing bundles. `cmd/ws-mcp/companion_tiers_test.go:113-134` exercises their launch. Existing writes through `internal/wsconfig/resolver.go:350-374` and `internal/wsconfig/config.go:853-869` preserve unrelated settings. This supports a T0 design, pending verification against the supported older release.

## Phases

### Phase 1: Use one durable Companion selection across the UI and Brain lifecycle

Use the existing picker for explicit model, supported effort and harness changes, and for choosing a Brain tier preset again. Retire the independent Brain editor in Settings. Display the same selection there and connect it to the Messenger picker. Reconcile the chosen configuration with the live conversation, maintaining an accurate display when application is pending. Avoid a handoff back to the previous tier solely because the user picked a model. Preserve legitimate handoffs and conversation history.

### Verification

- Reproduce a concrete mismatched model and a same-model effort change. Drive a real picker selection, then ensure, reopen, stop/resume and restore after a daemon restart. Assert the configured selection, displayed selection and effective launch parameters agree. Retain an unchanged Brain on a subsequent ensure.
- Exercise a rapid second selection and a late state response from before the write. Check rejected changes and unsupported effort. A failed save must not appear successful or replace a valid previous choice.
- Check a permitted cross-harness change, history continuity, busy restrictions and provider admission. Verify explicit preset selection remains effective and shared tiers, Body and ordinary session pickers remain unchanged.
- Cover the read-only Settings value, navigation to the picker, and Step 3 navigation and completion without waking the Brain. Use isolated fixtures and targeted browser and Go tests. Verify compatibility with a previously populated global configuration.
- Change the tier mapping after selecting a preset and again after a direct pick. Verify only the preset follows it. Check provider retention and collisions with user-owned bundle names.
- Confirm T0 with a supported older reader/writer and record the version and source evidence. Open a new selection on the old version, write an unrelated setting, then reopen on the new version and verify the same choice without recovery. Test intentional legacy tier changes and reset in both directions, and selective export/import with bundle dependencies. Revisit compatibility if the T0 contract cannot be met.
