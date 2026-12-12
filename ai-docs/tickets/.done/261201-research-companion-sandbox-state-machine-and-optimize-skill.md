---
title: "팩 교체형 샌드박스 JS 스테이트 머신 및 사용자 전용 /optimize-avatar-animation 스킬 리서치"
related:
  261201-epic-ws-companion-clip-v2-animation-system: prerequisite animation runtime and Rig Studio co-authoring foundation (Child #2 lands before this track starts)
  261129-research-companion-puppeteer-control-sheet: adjacent companion control-plane and puppeteer override research
completed: 2026-12-12
---

# Pack-Replaceable Sandboxed JS State Machine & User-Only `/optimize-avatar-animation` Skill

## Background

Werkschaft companion packs support bring-your-own VRM avatars plus bonus animations (`.vrma` and `clips-v2/*.clip2.json`). Today, however, rule-based autonomous avatar behavior is hardcoded across four dashboard modules, so a pack author cannot customize how their avatar reacts to workspace events, time of day, idle windows, or bonus clips.

The owner proposed a two-part vision:

1. Extract the built-in rule-based companion behavior engine into a clean JS state machine interface so a pack can ship its own `state-machine.js` that 100% replaces (or wraps) the default engine.
2. Provide a hidden, user-invoked-only `/optimize-avatar-animation` slash command in the companion chat so a user who imports bonus animations can collaboratively author, test, and apply a pack-specific state machine without exposing that authoring flow to autonomous agent prompts during normal use.

## Current Rule-Based Engine Decomposition

Codebase inspection of the companion runtime shows rule-based control is currently split across four cooperating areas:

- **Scenario / beat runner**: `dashboard-companion-scenarios.js` and `dashboard-companion-builtins.js` (event triggers, priorities, cooldowns, guards, time-of-day gating, and beat sequences).
- **Browser signal adapter**: `dashboard-companion-stage-signals.js` (rail DOM state, session errors, approval waits, response streaming, and 45s long-idle timers emitting scenario events).
- **Co-Lead temporal policy**: `dashboard-companion-vrm-colead.js` (phone pullout/typing/putdown, browsing, and doze policies).
- **Pose / expression / clip executors**: `dashboard-companion-vrm-pose.js`, `vrm-expr.js`, and `dashboard-companion-clip-v2.js`.

The intent boundary between decision logic and 3D rig execution is cleanly separable. Extracting the built-in default rules behind one pure JS contract allows the built-in engine and any pack-provided `state-machine.js` to run through identical host plumbing.

### Candidate State Machine Contract (Sketch)

```js
// Pure sandboxed module interface (host injects clock, time-of-day,
// available clip/expression catalogs, and deterministic RNG via ctx).
export function onEvent(event, ctx) { /* -> Intent | null */ }
export function tick(dtMs, ctx)     { /* -> Intent | null */ }
```

```ts
// Host-validated intent payload forwarded to rig/clip executors:
type CompanionIntent = {
  pose?: string;
  expression?: string;
  gesture?: string;
  gaze?: string;
  fx?: string;
  speech?: string;
  ttl_ms?: number;
};
```

## User-Invoked-Only `/optimize-avatar-animation` Slash Command

- Hosted prompt expansion already supports on-demand slash command injection (`agents-plugin-tool/internal/wsagent/hosted_prompt.go:167-200`), while hosted agent instructions allow autonomous `ws/playbook.read` calls (`agents-plugin-tool/internal/wsagent/runner_instructions.go:73-74`), and the Companion Brain prompt currently fixes avatar choreography delegation to built-in rules/puppeteer (`agents-plugin-tool/internal/wsagent/companion_brain_prompt.go:82-88`).
- To keep normal-turn token overhead at zero and prevent agents from autonomously rewriting avatar state machines, `/optimize-avatar-animation` needs a server-side `user-invoked-only` gate: absent from system prompts, absent from tool/playbook listings, rejected by `ws/playbook.read`, and injected only when the user explicitly submits the slash command in chat.

## Sandbox Security & Cross-Version Pack Compatibility

- Companion packs are currently strictly data-only (images, VRM, VRMA, JSON): the pack asset route rejects `.js` files with `404` (`agents-plugin-tool/internal/wsdashboard/companion_pack_routes.go:70-92`).
- Executing pack JS in the main dashboard window (`import` / `Function`) would expose same-origin session and file APIs to untrusted third-party packs and is explicitly rejected.
- Running `state-machine.js` inside an unprivileged sandbox (`sandbox=""` iframe or isolated Worker with no origin, no DOM, no `fetch`, no storage) over pure structured message passing (`event + ctx` -> `intent`) with strict per-step timeout termination and automatic fallback to the built-in engine keeps third-party shared packs safe while preserving full JS parity.
- **Cross-version compatibility note**: `pack.json` preserves unknown optional fields across older binaries (`agents-plugin-tool/internal/wsdashboard/companion_pack_schema.go:32-34`), which is T0-friendly, whereas the current pack installer does not copy `.js` files during pack install/reinstall (`agents-plugin-tool/internal/wsdashboard/companion_pack_install.go:671-685`). Exact T0–T2 reinstall/upgrade behavior must be verified and tested before any actionable child ticket settles its compatibility tier.

## Outcome Ledger

### Verified Findings

- Companion rule-based behavior is distributed across four frontend layers: scenario/beat runner (`dashboard-companion-scenarios.js`, `dashboard-companion-builtins.js`), browser signal adapter (`dashboard-companion-stage-signals.js`), Co-Lead time policy (`dashboard-companion-vrm-colead.js`), and rig/clip executors (`dashboard-companion-vrm-pose.js`, `vrm-expr.js`, `dashboard-companion-clip-v2.js`).
- Hosted prompt slash-command expansion already injects on-demand procedure text (`agents-plugin-tool/internal/wsagent/hosted_prompt.go:167-200`), while `runner_instructions.go:73-74` allows autonomous `ws/playbook.read` calls and `companion_brain_prompt.go:82-88` pins avatar choreography to default rules/puppeteer.
- Companion packs are currently data-only and `/api/companion/packs/...` returns `404` for `.js` assets (`agents-plugin-tool/internal/wsdashboard/companion_pack_routes.go:70-92`).
- `pack.json` schema parsing retains unknown optional fields (`agents-plugin-tool/internal/wsdashboard/companion_pack_schema.go:32-34`), while the pack installer currently omits `.js` files when installing/reinstalling packs (`agents-plugin-tool/internal/wsdashboard/companion_pack_install.go:671-685`).

### Confirmed Decisions

- **Isolated sandboxed JS execution model (`(1874)=a`)**: Pack-replaceable custom state machines use `state-machine.js` running inside an unprivileged sandbox (Worker or `sandbox=""` iframe with no DOM/network/storage access), communicating strictly through a pure `onEvent`/`tick` message contract with timeout termination and automatic fallback to the built-in engine. The built-in default state machine is implemented against the exact same JS interface so pack state machines can replace it 100%.
- **Roadmap sequencing (`(1875)=a`)**: Capture this track in `todo/` now and defer implementation until Child #2 of `261201-epic-ws-companion-clip-v2-animation-system` (Rig Studio v2 agent co-authoring) has landed.

### Proposals

- *(Non-authoritative)* Introduce a server-enforced `user-invoked-only` slash-command gate for `/optimize-avatar-animation` that is hidden from prompts/listings, blocked from `ws/playbook.read`, and injects the optimization procedure, active pack clip/expression catalog, state-machine contract, and test/save helpers only when typed by the user.
- *(Non-authoritative)* Standardize the host-validated intent output shape as `{ pose, expression, gesture, gaze, fx, speech?, ttl_ms? }` with host-injected clock, time-of-day, available asset catalog, and deterministic RNG.
- *(Non-authoritative)* Enforce a per-step execution budget (e.g., 5 ms) in the sandbox host, terminating runaway scripts and falling back to the built-in state machine with a non-blocking diagnostic notice.
- *(Non-authoritative)* Allow a pack `state-machine.js` either to replace the built-in state machine completely or to wrap/delegate selected events to the built-in default engine.

### Open Questions

- Should external (non-local Zip/Git) packs carrying `state-machine.js` additionally display a one-time opt-in confirmation or badge on top of unprivileged sandboxing, or is strict sandboxing alone sufficient?
- What is the exact cross-version compatibility tier (T0 vs T2) when an older binary reinstalls or updates a pack containing `state-machine.js` given `companion_pack_install.go:671-685`, and how should pack export/import preserve `.js` files cleanly?
- How should sandboxed `state-machine.js` intents compose with manual/agent puppeteer override layers researched in `261129-research-companion-puppeteer-control-sheet` and `261130-feat-ws-companion-puppeteer-opt-in-override-layers`?
- Should Rig Studio expose a lightweight state-machine event simulator/debugger panel for `/optimize-avatar-animation` sessions, or should testing run live against the docked companion stage?

### Rejected Alternatives

- **Direct main-window JS execution (`import`/`Function`)**: Rejected because executing third-party pack code in the dashboard origin exposes session control and file APIs.
- **Local/opt-in-only JS without symmetric default sandbox (`(1874)=b` as primary model)**: Rejected in favor of making unprivileged sandboxing the universal execution boundary for both built-in and third-party packs (an optional external-pack UI badge remains an open question).
- **Declarative JSON-only state machine (`(1874)=c`)**: Rejected because static transition tables cannot match the expressiveness of replacing the built-in JS behavior engine 1:1.


## Resolution (2026-12-12)

Fully implemented by 261202-feat-ws-companion-sandbox-state-machine-and-optimize-skill (feeb053bec).
