---
title: Show the observed current model for dashboard sessions and subagents
---

# Show the observed current model for dashboard sessions and subagents

## Background

The owner cannot tell which model a session or subagent is actually running
from the dashboard. MAIN relayed owner request 813 on 2026-11-14 at 23:02:22Z:
a resumed Claude session reportedly used `claude-opus-4-6` for approximately
250 turns despite the configured `opus` alias now referring to
`claude-opus-5-5`, and subagents inherited that model. This incident is a
reported motivation, not independently verified transcript evidence.

Expose observed execution identity so a configured alias or resume choice
cannot silently conceal the model that generated the latest assistant output.

## Decisions

- **Owner request 813: observed model identity.** Show the current model ID
  separately for each session and each subagent, using the harness transcript's
  latest assistant-message model field or equivalent evidence for Claude, Pi
  and Codex. A configured alias alone does not establish the observed model.
- **Visible presentation and changes.** Surface the model on the session
  card/header and provide a visible marker when it changes during a session.
  The exact placement and marker behavior remain for MAIN's decision queue.
- **Compatibility target: T0.** Aim for additive observational/dashboard
  behavior. Before readiness, inspect any required MCP, persisted-store,
  configuration or protocol surface and record evidence for its actual tier.
  This capture authorizes no T2, schema/protocol bump or version change.
- **Capture only.** MAIN requested accepted `todo/` capture and retains all
  policy discussion and decision IDs. No source implementation, promotion or
  runtime activation is authorized by this capture.

## Constraints

- Preserve the distinction between configured/requested model and observed
  execution model. Do not turn display work into model switching, resume
  correction, provider selection or automatic enforcement.
- Missing/stale evidence presentation, exact card/header placement and the
  change marker's lifetime/history need MAIN settlement before readiness.
  No mechanism or policy answer for those items is assumed here.
- Preserve per-session and per-subagent identity across the supported harnesses;
  one parent's model is not proof of a child's model.
- Source facts and existing reusable parsing/display seams remain unverified.
  Populate them at readiness rather than treating the reported incident as a
  code diagnosis. No approved visual reference accompanied this request.
- Read `ai-docs/manuals/shipped-surface-boundary.md` before edits under shipped
  package paths and `ai-docs/manuals/release-compatibility.md` before internal
  tooling changes. If MCP paths are touched, also read
  `ai-docs/manuals/ws-mcp.md`; if shared skills/resources are touched, apply the
  declared skill-authoring and wsflow-mirroring manuals.

## Phases

### Phase 1: Display observed per-session and per-subagent model identity

After MAIN settles the outstanding presentation decisions and readiness review,
trace the existing supported-harness evidence and display the actual observed
model ID for each session and subagent. Add the confirmed visible change marker
without changing which model runs. Retain clear harness/session/agent association
and demonstrate the selected T0 boundary.

Verification must use representative Claude, Pi and Codex transcript/event
fixtures, including configured-alias versus observed-ID disagreement, resume,
per-subagent independence and mid-session model changes. Cover missing model
evidence and the settled marker lifecycle without inventing a configured-value
fallback. Include rendered dashboard evidence for the selected card/header
placement and escaping of model text. Verify any additive data path against
legacy/missing fields and preserve existing model controls. No live provider
calls, daemon replacement or owner-session mutation is part of ticket capture.
