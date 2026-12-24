---
title: "번들 티어 라우팅 @caller · @lead 번들 우선 해소"
related:
  261127-feat-ws-tier-routing-caller-target: "extends/updates @caller dynamic target semantics when caller originated from a tier bundle"
---

# Bundle-First Tier Routing Resolution for `@caller` and `@lead`

## Background

Currently `AgentCaller`, persisted `wsagent.Record`, and dashboard session state retain only harness/backend/model/provider/effort after launch and discard which tier bundle launched the caller (`tier_routing_resolve.go`, `agent_tools.go`, `record.go`, `dashboard_sessions.go`). As a result, `@caller.<size|*>` and `@lead.<size|*>` always resolve against the caller's raw harness even when launched from a multi-slot or single-slot tier bundle. Owner requested bundle-first resolution.

This ticket extends and partially updates `261127-feat-ws-tier-routing-caller-target` (`completed: 2026-12-01`, `0.55.0` T3 boundary), which introduced the `@caller.<size|*>` / `@lead.<size|*>` grammar and harness-only terminal resolution (`<callerHarness>.<size>` / `<leadHarness>.<size>`). Inherited contracts from `261127-feat-ws-tier-routing-caller-target` that remain intact here include the `@` sigil grammar (`(131)=a`), explicit `lead_harness` precedence over `session_key` discovery (`(119)`), runtime-only empty-harness errors and implicit-only `CallerFallthrough` (`(121)`), project `bare` bypass for explicit `@caller`/`@lead` terminals (`(122)`), resolve-time refusal of direct `@` tokens and alias targets (`(123)`), and additive `RootLeadHarness` stamping (`(124)`).

## Decisions

- **`(7267)=a` — Bundle-first resolution for BOTH `@caller` and `@lead`:**
  - **Chosen:** When the immediate caller (`@caller`) or root lead (`@lead`) originated from a tier bundle `B`, resolve dynamically in strict precedence order:
    1. For a multi-slot bundle `B`, use `B.Slots[requested_size]` if defined.
    2. For a single-slot bundle `B`, stay on `B` itself (per `(7268)=a`).
    3. If the requested slot is empty or bundle `B` was deleted/renamed from live config, fall back cleanly to the existing harness-based target (`callerHarness.<size>` / `leadHarness.<size>`).
    If a session or agent was started manually (without a bundle) or its harness/model is later manually overridden, clear its bundle binding so `@caller`/`@lead` falls back to harness semantics. Explicitly updates prior `261127-feat-ws-tier-routing-caller-target` harness-only `@caller` (and `@lead`) behavior for bundle-originated callers. Scheduled post-`v0.56.2` as a standalone T0 ticket.
  - **Rejected:**
    - `(7267) b` (`@caller`-only while keeping `@lead` harness-only — asymmetric).
    - `(7267) c` (keep harness-only).

- **`(7268)=a` — Single-tier bundle stays on itself regardless of explicit size:**
  - **Chosen:** For a single-slot (legacy/single-tier) bundle, ANY `@caller.*`, `@caller.<size>`, `@lead.*`, or `@lead.<size>` request stays on that bundle's own terminal harness/provider/model/effort rather than falling back to the raw harness for mismatched sizes (preserving the user's intent to stay consistently on the chosen single-tier bundle; accepted cost/capability trade-off).
  - **Rejected:**
    - `(7268) b` (only `@caller.*` stays on self while explicit sizes fall back to caller harness).

- **`(7269)=ok` — Ticket placement, post-`v0.56.2` scheduling, and T0 compatibility posture:**
  - **Chosen:** Standalone `todo/` ticket `261224-feat-bundle-caller-and-lead-tier-routing`, T0 additive (no config grammar change; optional persisted bundle field), scheduled post-`v0.56.2` with no impact on the locked `v0.56.2` 4-fix cut (`(7200)=a` / `(7260)=a`); commit on `ticket/261224-bundle-caller-tier-routing` and send `linear_docs` RTM to Home Mac `origin/develop`.

## Constraints

- **T0 compatibility:** No change to `tier_routing` pointer grammar (`@caller.<size|*>`, `@lead.<size|*>`). Persisted bundle identity field on `wsagent.Record` and dashboard session state must be additive/optional so existing sessions/records without a bundle field behave identically to harness-only and older `0.56.x` binaries safely ignore unknown fields (verify exact unknown-field preservation / compatibility scenario sheet row at `ready/` promotion per `ai-docs/manuals/release-compatibility.md`).
- **Live bundle config & deleted-bundle safety:** Look up bundle `B` by name against current resolved config so live edits to `B`'s tier map take effect without session restart, and missing/deleted bundles gracefully fall back to harness without erroring.
- **Cycle / re-entry safety:** Add explicit visited-bundle / hop-cap guard on bundle-first resolution so future bundle pointer extensions or re-entry paths cannot loop.
- **Dashboard Settings Tier Graph UI parity:** Update the Settings -> Tier Routing preview/inspector (`dashboard_tier_routing.go`, `dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers-graph-layout.js`) so `@caller`/`@lead` labels and preview context reflect bundle-origin resolution and fallback edges instead of hardcoding "Caller harness" only.
- **Applicable manuals:**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/config-settings-ui.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`

## Phases

### Phase 1: Bundle-First `@caller` and `@lead` Resolution, Persistence, and Tier Graph UI

- Persist and propagate caller and root-lead bundle identity across dashboard sessions, `AgentCaller`, `wsagent.Record`, `config.resolve_agent`, `playbook.render`, `agent.tiers`, and `agent.spawn_playbook`.
- Implement bundle-first `@caller`/`@lead` resolution following `(7267)=a` and `(7268)=a`:
  - multi-slot bundle `B` -> `B.Slots[requested_size]` when defined;
  - single-tier bundle `B` -> stay on `B`'s own terminal harness/provider/model/effort for both wildcard (`*`) and explicit `<size>` requests;
  - empty slot or deleted/renamed bundle -> clean fallback to existing harness-based target (`callerHarness.<size>` / `leadHarness.<size>`);
  - live config lookup by bundle name (no session restart required);
  - clear bundle binding on manual start (without a bundle) or subsequent manual harness/model override;
  - explicit visited-bundle / hop-cap cycle guard.
- Update the Settings -> Tier Routing preview/inspector UI (`dashboard_tier_routing.go`, `dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers-graph-layout.js`) so `@caller`/`@lead` labels and preview context reflect bundle-origin resolution and fallback edges rather than hardcoding "Caller harness" only. (If `js.settings.tier_routing.*` strings change, update all 11 locale tables and run package asset checks per `ai-docs/manuals/config-settings-ui.md`.)
- Add unit and integration tests covering:
  - multi-slot bundle hit;
  - multi-slot empty-slot fallback to harness;
  - single-tier explicit and wildcard stay-on-self;
  - deleted/renamed bundle fallback to harness;
  - manual override clearing the bundle binding;
  - `@lead` bundle propagation from nested workers;
  - backward compatibility with legacy records/sessions lacking bundle identity.

*Pre-`ready/` gates (deferred until promotion):* populate `## Route Facts`, verify unknown-field preservation and add the required scenario-sheet entry per `ai-docs/manuals/release-compatibility.md`, and complete Sage design and completeness reviews.
