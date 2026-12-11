---
title: 하네스 공통·모델별 기본 지침과 Codex 비동기 대기 안내
related:
  261112-feat-ws-user-preference-slots: preserve shared user preference behavior
  261201-feat-ws-selective-settings-export-import: settings portability and validation
---

# Add harness defaults and exact harness-model instructions

## Background

A hosted lead repeatedly slept and checked child status despite automatic completion delivery. This incident motivates an operational default. It does not establish that all models behave the same way. Named preference slots are shared and the legacy harness override is only a fallback for the default preference. Neither provides automatic instructions for an exact harness and model.

## Decisions

- (04,21) Ship product defaults that users can inspect, edit or disable. Rejected: requiring every user to author their own instructions. Preserve user preferences as a separate surface.
- (05,14) Apply two additive levels in order: the destination harness, then that harness plus the exact model. A model-specific entry must never follow the model to a different harness. Rejected: an unqualified model-wide layer.
- (14,21) Supply initial text only at the Codex harness level. Leave the other harnesses and every model-specific entry unpopulated by the product. The approved meaning is:

> wsflow subagents and asynchronous jobs that announce completion deliver their results automatically. Do not sleep, set timers or poll to wait for them. Continue independent work if available. When progress depends on the result, end the current turn and resume on the completion notification.

- (21) Prepare an implementation-ready ticket for Main Lead handoff. Do not change the current user's settings as part of ticket capture.
- (22) Customize these entries in global settings only, across projects. Rejected: per-session, project or repository overrides for this feature. Existing preference scopes remain unchanged.
- (23) After a live model switch, replace model-specific instructions at the next natural instruction setup. Show pending changes until then. Do not restart a process to refresh instructions. Rejected: mandatory next-turn replacement. Codex changes the next turn's model in place (wsagent/codex.go:729-754,799-807), while developerInstructions are set at thread setup (:305-321). Restarting would interrupt background work (wsagent/runner_events.go:898-924).
- (24) Match the actual destination harness and exact resolved model ID after routing. If the model is unknown, apply only the matching harness level. Editing or disabling affects only the selected level. Reset restores the shipped value or absence of one. Compose defaults separately from saved caller instructions for both leads and workers. Rejected: alias or partial matching, which could select text intended for a different destination.
- (25) Target T0 through separate additive settings. Older readers must ignore new entries and older writers must preserve them on unrelated saves so reopening with the new version recovers both text and disabled state. Under `agents-plugin-tool/internal/`, wsconfig/config.go:44-47,853-869 and wsconfig/repo.go:93-125 show structured entry retention. Verify this against supported older versions. Transfer only explicit changes. Rejected: repurposing preference strings because mcp/config_preferences.go:55 treats valid slots as shared.

## Constraints

- Preserve named slot ordering, masking, scope precedence, legacy fallback and independent language selection. Preserve existing profiles, caller instructions and the harness's base prompt.
- Preserve child completion ordering, ordinary synchronous calls, explicit user-requested monitoring and normal background work. Yielding to the next completion never adds a phase stop or user-approval gate. Respect the binding anchor 260909-research-ws-refoundation-evidence-audit.
- Shipped guidance must be usable downstream. Read matching manuals under `ai-docs/manuals/`: shipped-surface-boundary.md, skill-authoring.md, wsflow-mirroring.md, ws-mcp.md, release-compatibility.md, performance.md, testing.md, config-settings-ui.md, dashboard-style.md, frontend-typescript.md and live-ui-workflow.md.

## Prior Art

Under `agents-plugin-tool/internal/`, see mcp/config_preferences.go and mcp/playbook_overrides.go for shared preferences, wsagent/runner_instructions.go and agent_spawn.go for launch composition, and wsagent/codex.go for developerInstructions and SetModel. The current Codex model switch changes the next turn's model without replacing launch instructions. Existing worker-stop-protocol and hosted completion messages already describe event-driven continuation.

## Phases

### Phase 1: Deliver configurable instructions and the Codex waiting default

Expose the two levels, their effective values and global controls in Settings. Implement the pending indication for live model switches. Apply matching instructions to leads and workers through the appropriate adapter instruction path. Preserve downstream resource parity and keep existing preference controls working.

### Verification

- Exercise the Codex-only shipped seed, both levels together, another model on the same harness and the same model on another harness. Verify that unmatched text is absent.
- Inspect composed instructions with deterministic fixtures for lead and worker launch, routing, restore, compaction, and harness and model switches. Ensure no duplication, new child lifecycle gate or needless restart.
- Cover editing, disabling and resetting, effective settings, catalog and translation parity, legacy preferences and language selection. Check settings portability and cross-version behavior.
- Exercise notification-driven continuation with actual child report ordering and verify the shipped waiting instruction is scoped to completion notifications. Use deterministic tests without paid model calls.
- Test the unknown-model fallback, resolved aliases, independent disable and reset at each level, and identical global behavior across projects. Verify that no narrower override can change these settings.
- With different instructions for two models, switch live while background work is active. Confirm the new model is usable, the existing process survives, the pending indication is accurate and the next natural setup replaces stale text exactly once and clears the indication.
- Round-trip custom text and disabled entries through settings transfer without exporting packaged defaults. Record versions and source lines for older reads and unrelated writes, and verify the new version recovers all values on reopen.
