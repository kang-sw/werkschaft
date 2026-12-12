---
title: 하네스 공통·모델별 기본 지침과 Codex 비동기 대기 안내
related:
  261112-feat-ws-user-preference-slots: preserve shared user preference behavior
  261201-feat-ws-selective-settings-export-import: settings portability and validation
  260909-research-ws-refoundation-evidence-audit: binding anchor for stop conditions and child lifecycle gates
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a8862bcdaeb854f7
sage-review-completeness-reviewed: a8862bcdaeb854f7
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
- (23) After a live model switch, replace model-specific instructions at the next natural instruction setup. Show pending changes until then. Do not restart a process to refresh instructions. Rejected: mandatory next-turn replacement. Codex changes the next turn's model in place (wsagent/codex.go:729-756,799-808), while developerInstructions are set at thread setup (:305-321). Restarting would interrupt background work (wsagent/runner_events.go:898-924).
- (24) Match the actual destination harness and exact resolved model ID after routing. If the model is unknown, apply only the matching harness level. Editing or disabling affects only the selected level. Reset restores the shipped value or absence of one. Compose defaults separately from saved caller instructions for both leads and workers. Rejected: alias or partial matching, which could select text intended for a different destination.
- (25) Target T0 through separate additive settings. Older readers must ignore new entries and older writers must preserve them on unrelated saves so reopening with the new version recovers both text and disabled state. Under `agents-plugin-tool/internal/`, wsconfig/config.go:44-54,853-869 and wsconfig/repo.go:93-125 show structured entry retention. Verify this against supported older versions. Transfer only explicit changes. Rejected: repurposing preference strings because mcp/config_preferences.go:56 treats valid slots as shared.
- (51) Store each harness's entries as one global-scope `structured_overrides` value keyed `agent.harness_instructions.<harness>`, shaped `{"text"?: string, "disabled"?: bool, "models"?: {"<exact resolved model ID>": {"text"?: string, "disabled"?: bool}}}`. An absent field means the shipped value (or none); reset deletes the field, and an object left empty deletes the key. Resolve the key by exact harness name only. Never use the `resolveHarnessBucketed` fallback order (mcp/config_registry.go:242-258), which would let a default bucket match another harness. Rejected: a new top-level config member, because writers older than preserveConfigMembers (wsconfig/preserve.go, d347e280f8) drop unknown top-level members, while writers that decode `structured_overrides` as a raw-JSON map (introduced in 1cdd2f6f74; current copy at wsconfigservice/mutation.go:220-241) keep unknown keys inside it. Implementation verifies this for supported older releases under (25). Rejected: one key per model, which would embed dotted or slashed model IDs in item keys. Rejected: string `overrides`, which carry no disabled state. Older exports report the new key as an `unknown_key` diagnostic (wsconfigservice/transfer.go:203-212) rather than failing.
- (52) Track pending state per running session. At each actual instruction setup, record a fingerprint of the harness-level and model-level text applied. A session is pending when that fingerprint differs from the current effective text for its harness and resolved model. One rule therefore covers live model switches and Settings edits, disables or resets made while sessions run. Show the indication on the affected session's view, naming which level is stale. Settings shows effective values. Clear it only when a setup actually replaces the text. Persist the applied state as an optional top-level agent Record member holding the harness, resolved model, both level fingerprints and the identity of the process that received the setup: its holder ID, or for a holderless process the daemon instance that launched it. No daemon-instance identifier exists today, and Record carries only HolderID (record.go:169). Add a random nonce minted at each daemon start. Never reuse a stable value such as the daemon version, which would let a later restart of the same version match an old stamp. This is the second shared surface beside the settings key. The stored state is trusted only while it matches the record's current HolderID and Backend. This follows the holder-bound pattern of ExecCutoverHolder and NativeReadsRemovedHolder (wsagent/record.go:286-294), which stop a launch by an older daemon from inheriting a newer daemon's fact. An older daemon's relaunch creates a new holder, which leaves a stale value unmatched. A member dropped by an older rewrite is absent. A holderless stamp read by a later daemon instance does not match. All three read as unknown. Unknown is its own state, distinct from both current and pending. It is shown for every effective value, including disabled or empty text, so the UI never reports text as applied or removed without evidence. Only a setup performed by this version clears it. After the upgrade, existing sessions show unknown until their next setup. Rejected: a single global Settings badge, which cannot say which sessions carry stale text.
- (53) Actual setup events are a fresh launch or thread start for every harness. Codex `thread/resume` counts only if a recorded app-server probe (like the testdata/codex-0.170.0 fixtures) confirms that re-sent developerInstructions replace the thread's earlier ones. Otherwise a resume leaves the session pending until the next thread start. Holder reattach (`attach`, which skips recomposition through the `if !attach` guard at runner_lead_start.go:384) and native compaction (Codex `thread/compact/start` keeps the thread) are never setup events. An ordinary resume that retains instructions never clears the pending state. A relaunch on any other backend that resumes a prior session counts only when its adapter actually re-applies the composed harness and model parts. Otherwise it stays pending, consistent with 782dc649d3 keeping launch-only text out of resume. A lead launched with `--resume` and no attach recomposes inside that guard (runner_lead_start.go:385-403, "Written on every launch, --resume included"), so it counts.
- (54) Compose the matching text as its own part: harness level, then harness-plus-model level. For workers it goes in composeInstructionsWithBytes after the caller system text, profile instructions and worker notes, and before the ws session-key part. For leads it goes in composeLeadInstructionsWithBytes. Every registered backend sets `ComposedLeadInstructions: true`: claude.go:49, codex.go:58, agy.go:99, pirpc.go:120 and werk.go:84. Pi-rpc leads therefore take this path. The runner_lead_start.go:388-391 comment naming writePiLeadBridge is stale, since non-test code defines no such function. Correct that comment in this change. The legacy `pi` backend is retired (wsagent/support.go:524). The `<harness>` key uses the backend registration name. Apply the feature to every registered backend, including any registered extension backend. Never limit it to an enumerated list. Never concatenate it into preference, caller or profile text. Keep hostedAsyncWaitGuidance (hosted_prompt.go) and its worker append unchanged. "No duplication" means no repeated harness- or model-level text. Disabling the Codex default does not remove that existing worker line.
- (55) Every write is field-level within the harness value. Editing, disabling or resetting the harness level never touches the `models` map. Editing one model entry never touches the harness fields or other models. A harness-level reset with model entries present keeps them. Settings import merges per field and per model, and never replaces the whole harness value. Rejected: whole-value replacement, which silently drops sibling entries on the destination.
- (56) The Codex seed text is a Go-side shipped default in the settings catalog, used as the reset target. It is not a mirrored wsflow resource. It follows shipped-surface-boundary.md and is not exported as an explicit value.
- (57) T0 holds only with old-version evidence for both shared surfaces: the `agent.harness_instructions.<harness>` settings key and the applied-state Record member from (52). Current evidence: `structured_overrides` raw-JSON retention dates from 1cdd2f6f74, first tagged v0.48.0. Record unknown-member retention (wsagent/record.go:338-340, Record.UnmarshalJSON) dates from 184452a152, first tagged v0.50.0. The v0.55 minor floor (release-compatibility.md row 35; wsdashboard/minor_floor.go:148-202) refuses 0.54.x daemons. Implementation records the exact supported releases and source lines for old read, old unrelated rewrite and new reopen on both surfaces. For the Record member, also show that a stale or dropped value reads as unknown under (52). If any supported release fails to ignore either surface on read, or drops the settings key on an unrelated save, stop and report the evidence to the lead before claiming a tier. Do not ship under a T0 label.

## Constraints

- Preserve named slot ordering, masking, scope precedence, legacy fallback and independent language selection. Preserve existing profiles, caller instructions and the harness's base prompt.
- Preserve child completion ordering, ordinary synchronous calls, explicit user-requested monitoring and normal background work. Yielding to the next completion never adds a phase stop or user-approval gate. Respect the binding anchor 260909-research-ws-refoundation-evidence-audit.
- Shipped guidance must be usable downstream. Read matching manuals under `ai-docs/manuals/`: shipped-surface-boundary.md, skill-authoring.md, wsflow-mirroring.md, ws-mcp.md, release-compatibility.md, performance.md, testing.md, config-settings-ui.md, dashboard-style.md, frontend-typescript.md and live-ui-workflow.md.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Art

Under `agents-plugin-tool/internal/`, see mcp/config_preferences.go and mcp/playbook_overrides.go for shared preferences, wsagent/runner_instructions.go and agent_spawn.go for launch composition, and wsagent/codex.go for developerInstructions and SetModel. The current Codex model switch changes the next turn's model without replacing launch instructions. Existing worker-stop-protocol and hosted completion messages already describe event-driven continuation.

## Prior Decisions

- 261112-feat-ws-user-preference-slots (2026-11-13, commit 8c8759ec1a): "Implement 261112-feat-ws-user-preference-slots as T0 without rewriting stored config. Preserve the existing seed sentence when neither a default slot nor a legacy override exists" — bearing: supports
- 261115-feat-ws-hosted-codex-adapter-contract (2026-11-17, Result): "`developerInstructions` on `thread/start` is additive and persists across resume (`resume` T1 answers the marker without re-sending it). `baseInstructions` / `model_instructions_file` replace the built-in instructions" — bearing: supports
- 261110-feat-ws-dashboard-headless-lead-sessions (2026-11-11, Result): "Restart of the harness is the last resort for a settings change." — bearing: supports
- 261111-feat-ws-dashboard-hosted-usage-limit-continue (2026-11-11, commit 084616338e): "in-stream model/effort/mode changes with the note that a restart is a last resort because it kills shells and child sessions" — bearing: supports
- 782dc649d3 (2026-12-09, commit): "Measure actual injected instruction bytes at backend launch/resume, retain the count in resident and durable agent records ... Keep launch-only text out of resume" — bearing: constrains
- 261127-feat-ws-ephemeral-lightweight-harness-pool (2026-11-28, commit 9112dd777a): "Routed harness-specific ephemeral differences through backend_policy.go ... rather than harness-name branches in common code so TestCommonCodeHasNoHarnessNameBranch ..." — bearing: constrains
- 260919-feat-mailbox-arm-wait-harness-include (2026-09-19, commit 8ed4ad6050): "the pi render carries only the pi overlay text with no base leakage, and the default/claude/codex renders all carry the Codex nuance" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/codex.go, runner_events.go, runner_instructions.go, agent_spawn.go; wsconfig/config.go; mcp/config_preferences.go; dashboard Settings assets; existing shipped wsflow resources stay unchanged (Decision 56) |
| scope.surface | cross-module | wsagent launch composition, wsconfig global storage, mcp settings catalog, dashboard Settings UI |
| scope.new_public_symbol | yes | new global settings entries for harness and harness-plus-model instructions with edit, disable and reset controls under the `agent.harness_instructions.<harness>` key family (Decision 51) |
| scope.new_type_contract | yes | separate additive persisted settings carrying text and disabled state, readable by older ws per Decision 25; optional holder-bound applied-state member on the agent Record per Decision 52 |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/config_preferences_test.go, wsagent/codex_test.go, wsagent/harness_name_scan_test.go; new fixture files likely for live-switch and cross-version checks |
| complexity.reuse_points | confirmed | preferenceOverride in mcp/config_preferences.go#L30-L62, StructuredOverrides plus preserveConfigMembers in wsconfig/config.go#L48-L54 and wsconfig/preserve.go#L14, composeInstructions and composeLeadInstructions in wsagent/runner_instructions.go#L26-L136, codexProcess.threadParams and SetModel in wsagent/codex.go#L297-L323,L799-L808 |
| complexity.side_effect_risk | high | changes launch instructions for every hosted lead and worker and adds a global config writer surface |
| risk.correctness | high | exact harness and resolved-model matching, pending indication and replace-once on next setup across restore, compaction and resume must not duplicate or leak text |
| risk.fit | moderate | must coexist with preference slots, legacy harness fallback, settings catalog parity and TestCommonCodeHasNoHarnessNameBranch in wsagent/harness_name_scan_test.go#L587 |
| risk.test | high | requires deterministic fixtures for live model switch with background work, notification ordering and older-version read and write behavior |
| risk.security_or_contract | high | T0 cross-version config shape and agent Record member (Decision 57), settings export and import, and shipped downstream instruction text |

## Phases

### Phase 1: Deliver configurable instructions and the Codex waiting default

Expose the two levels, their effective values and global controls in Settings. Implement the per-session pending indication of Decision 52, for live model switches and for Settings edits, disables or resets made while sessions run. Apply matching instructions to leads and workers through the appropriate adapter instruction path. Preserve downstream resource parity and keep existing preference controls working.

### Verification

- Deliver to leads and workers on every registered backend: currently claude, codex, agy, pi-rpc and werk (wsagent/registration.go:221), plus a registered extension backend fixture. Exercise the Codex-only shipped seed, both levels together, another model on the same harness and the same model on another harness. Verify that unmatched text is absent.
- Inspect composed instructions with deterministic fixtures for lead and worker launch, routing, restore, compaction, and harness and model switches. Ensure no duplication, new child lifecycle gate or needless restart.
- Cover editing, disabling and resetting, effective settings, catalog and translation parity, legacy preferences and language selection. Check settings portability and cross-version behavior.
- Exercise notification-driven continuation with actual child report ordering and verify the shipped waiting instruction is scoped to completion notifications. Use deterministic tests without paid model calls.
- Test the unknown-model fallback, resolved aliases, independent disable and reset at each level, and identical global behavior across projects. Verify that no narrower override can change these settings.
- With different instructions for two models, switch live while background work is active. Confirm the new model is usable, the existing process survives, the pending indication is accurate and the next natural setup replaces stale text exactly once and clears the indication.
- Edit, disable and reset one level and one model while sibling entries exist, then reset at harness level with model entries present. Also import a partial harness value. Verify that no sibling is lost.
- Applied state: an older-daemon relaunch (new holder), a Record rewritten without the member, and a daemon restart over a holderless stamp each read as unknown. This includes sessions whose effective text is disabled or empty. Only a setup by this version makes the state current.
- Codex resume: either a recorded probe shows that re-sent developerInstructions replace earlier ones, or a resumed session stays pending until thread start. Attach and native compaction never clear the pending state.
- Round-trip custom text and disabled entries through settings transfer without exporting packaged defaults. Record versions and source lines for older reads and unrelated writes, and verify the new version recovers all values on reopen.
