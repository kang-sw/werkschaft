---
title: "팩 교체형 샌드박스 JS 스테이트 머신 및 비노출 /optimize-avatar-animation 스킬"
related:
  261201-research-companion-sandbox-state-machine-and-optimize-skill: origin research ticket (settled (1874)=a, (1875)=a)
  261201-feat-ws-companion-rig-studio-v2-coauthor: predecessor (Rig Studio v2 workspace, fork-on-edit, SSE pack revision sync, co-author session)
  261202-feat-companion-rail-window-modes: sibling (windowMode signal source for ctx DTO)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1d46c1dfa340ad83
sage-review-completeness-reviewed: 1d46c1dfa340ad83
completed: 2026-12-03
---

# Pack-Replaceable Sandboxed JS State Machine & Hidden User-Only `/optimize-avatar-animation` Skill

## Background

Werkschaft companion packs (`ws-companion-vrm/v1`) support bring-your-own VRM avatars, `.vrma` animations, and `clips-v2/*.clip2.json` authored in Rig Studio v2 (`261201-feat-ws-companion-rig-studio-v2-coauthor`). Autonomous rule-based avatar behavior, however, remains hardcoded across `dashboard-companion-scenarios.js`, `dashboard-companion-builtins.js`, `dashboard-companion-stage-signals.js`, `dashboard-companion-stage.js`, and `dashboard-companion-vrm-colead.js`. Pack authors cannot customize how a pack reacts to session phases, approvals, errors, subagent bursts, scroll velocity, window modes, or time of day, and pack asset serving (`agents-plugin-tool/internal/wsdashboard/companion_pack_routes.go:68-85`) rejects `.js` files with `404`.

This ticket delivers the settled design from `261201-research-companion-sandbox-state-machine-and-optimize-skill` across four independently verifiable phases:

1. Go pack pipeline support for optional `pack.json` `"stateMachine"` (`"state-machine.js"`), restrictive-CSP script and sandbox-bridge endpoints, local-fork `T0` protection (`"props": []`) alongside the owner-approved `v0.55` `T3` archive-import boundary, and Studio SSE script hot-reload events.
2. An off-main-thread, opaque-origin (`self.origin === "null"`) `<iframe sandbox="allow-scripts">` + `blob:` ES module Worker runtime executing either the extracted built-in rule engine or a pack's `state-machine.js` over an allowlisted, redacted `ctx`/`event` DTO with a `5ms` self-measured budget, `50ms` strike-counted / `250ms` hard-stall host liveness watchdog (`200ms` init), `250ms` tick cadence, generation/source validation, urgent-posture suppression guard, and pack-UI badge/fallback controls.
3. A server-enforced, hidden user-only `/optimize-avatar-animation` gate intercepted in `messageWrite` before adapter/plaintext dispatch, scoped strictly to Rig Studio co-author sessions, and hidden identically to an unknown playbook across all agent prompt catalogs and playbook tools.
4. A Rig Studio v2 Event Simulator panel with one-click presets, custom JSON injection, live intent/timing/diagnostic output, browser-Worker smoke dry-run reporting to `POST /api/companion/studio/state-machine-validation`, and SSE live hot-reload across Rig Studio and the docked stage.

## Decisions

### 1. Opaque-Origin Worker Sandbox, Bootstrap CSP & Watchdog (`(1874)=a`)

- **Opaque-origin bridge iframe + `blob:` ES module Worker:**
  - Host fetches the pack's `state-machine.js` text via `GET /api/companion/packs/{id}/state-machine?rev=<etag>` (whose `Content-Security-Policy: default-src 'none'; sandbox` is defense-in-depth only) and loads a dedicated same-origin bridge HTML endpoint inside `<iframe sandbox="allow-scripts">` (**no** `allow-same-origin`).
  - The bridge HTML response carries `Content-Security-Policy: sandbox allow-scripts; default-src 'none'; script-src 'nonce-<n>' blob:; worker-src blob:; connect-src 'none'` (following the proven repo pattern at `agents-plugin-tool/internal/wsdashboard/fs_capability.go:475` and `fs_capability_test.go:114`).
  - Host posts `{ type: "init", generationId, scriptText, initialCtx }` to `iframe.contentWindow`. Inside the opaque origin (`self.origin === "null"`), after capturing the bridge's own port, the Worker bootstrap wrapper neuters globals before importing the pack `blob:` ES module, setting `self.setTimeout`, `self.setInterval`, `self.fetch`, `self.XMLHttpRequest`, `self.WebSocket`, `self.EventSource`, `self.importScripts`, `self.Worker`, `self.SharedWorker`, and `self.MessageChannel` to `undefined` / throwing stubs. This guarantees `self.origin === "null"`, zero DOM access, zero `IndexedDB`/`caches`/`localStorage`/`BroadcastChannel`, and no network or nested-Worker/timer callbacks.
  - Parent page rejects every `message` event where `event.source !== iframe.contentWindow` and discards stale replies whose `generationId` (or monotonic `seq`) does not match the active generation.
  - Do **not** add ineffective `worker-src 'self'` edits to `sessionPageCSP` (`page_history_routes.go:259-264`) or `companionRigStudioCSP` (`companion_rig_studio.go:85-95`); both already permit `frame-src 'self'` for the sandboxed bridge iframe.
- **Unified built-in & custom JS contract:** Extract the built-in rule engine from `dashboard-companion-scenarios.js:87,127` into TypeScript modules under `agents-plugin-tool/frontend/src/lib/companion-state-machine/`. Both the built-in engine and any pack's `state-machine.js` implement `onEvent(event, ctx)` and `tick(dtMs, ctx)`, returning a host-validated `CompanionIntent` or `null` to fall through to the built-in engine. Inside the Worker, `ctx.builtin` exposes Worker-local helpers delegating to the built-in engine (functions are never passed across `postMessage` structured clone).
- **Watchdog, strike counter, `250ms` tick cadence & revision-scoped recovery:**
  - The Worker wrapper measures handler execution time with `performance.now()` against the `5ms` budget and reports `durationMs` on every reply.
  - Host enforces an independent liveness watchdog (`200ms` for module `init`, `50ms` per `onEvent`/`tick` call, and `250ms` hard stall deadline) with main-thread stall tolerance: before treating a `50ms` miss as fatal, the host drains/checks for an already-queued Worker reply and counts a `50ms` miss as a strike rather than terminating on a single main-thread stall. **3 consecutive strikes (`> 5ms` self-measured overrun or `50ms` host miss) OR 1 `250ms` hard stall / `200ms` init timeout** triggers immediate `worker.terminate()` and automatic fallback to the built-in engine with a non-blocking diagnostic indicator.
  - Fixed `tick()` cadence is bounded at `250ms` (`4 Hz`), paused while `document.hidden === true`, and never scheduled per 60fps render frame.
  - Fallback persists for the current pack revision (`etag`) and automatically clears/resets when a new `state-machine-updated` revision arrives (or when the user clicks Retry on the diagnostic badge).
  - **Accepted residual risk:** Renderer memory exhaustion by a hostile pack script (e.g., unbounded array allocation inside `onEvent`) and background CPU burn / low-level timing primitives (e.g., `Atomics`) cannot be eliminated purely by JS time watchdogs; they are mitigated by the visible `Custom Script (Sandboxed)` badge, 1-click built-in fallback toggle, and Electron sandboxed-iframe isolation where enabled.
- **Rejected alternatives:** Direct main-window `import`/`Function` (exposes same-origin session controls and local file APIs); same-origin-only Web Worker without an opaque `null` origin (leaves `IndexedDB`, `caches`, and `BroadcastChannel` reachable on the dashboard origin); declarative JSON-only state machines (insufficient expressiveness for 1:1 replacement of the JS rule engine); `worker-src 'self'` on the parent page without an opaque bridge iframe (would spawn same-origin Workers).

### 2. Allowlisted Read-Only `ctx` / `event` DTO, `CompanionIntent` & Arbitration (`(1915)=a`)

- **Strictly allowlisted structured-clone DTO (`apiVersion: 1`):** Host builds a fresh, structured-cloneable `StateMachineContext` (`apiVersion: 1`) and discriminated-union `StateMachineEvent` from allowlisted metadata only — never forwarding DOM nodes or raw `dashboard-companion-messenger.js:51,79` objects.
  - `ui.windowMode` defaults to `"docked"` when the sibling `261202-feat-companion-rail-window-modes` signal is absent.
  - `lead.lastToolKind`: `"none" | "read" | "edit" | "exec" | "search" | "mcp" | "other"` (normalized from relay tool/activity metadata).
  - `lead.harness` and `lead.model`: allowlisted identifier strings (`<= 64` chars matching `^[a-zA-Z0-9._:-]{0,64}$`, stripped of any paths or tokens).
  - `ui.hover`: `"none" | "stage" | "rail" | "composer" | "whiteboard"` (from pointer zone listener).
  - `ui.timeOfDay`: `"morning" | "afternoon" | "evening" | "night"` (derived from local hour).
  - `ui.scrollVelocity`: finite clamped number (`-100..100`) from the stage scroll listener.
  - `ui.composerTyping`: boolean from the composer activity timer (never draft text).
  - `messenger.unreadCount`: non-negative integer from `dashboard-companion-messenger.js:79` (never message text).
  - Relay opaque tokens (`ask:<rid>:<id>`, `perm:<owner>` at `dashboard-companion-relay.js:329-340`) are normalized into counts/booleans (`openAsks`, `pendingApprovals`) before entering `ctx` or `event`.
  - Unlisted keys on `StateMachineEvent.payload` are stripped against a strict per-`kind` allowlist table prior to `postMessage`. Conversation prose/messages, file contents, secrets/tokens, raw terminal output, and session titles/free-text summaries are strictly excluded (redaction-tested).
- **`CompanionIntent` shape, urgent posture guard & arbitration priority (`1..55`):**
  - Returned intent shape supports the full beat vocabulary (`dashboard-companion-scenarios.js:35`, `directedCommand` `:267-279`) plus optional v2 clip overlay: `{ pose?: string; expression?: string; gesture?: string; gaze?: string; fx?: string; clip?: string; durationMs?: number; speech?: string; priority?: number; stage?: string; prop?: string; steps?: Array<{ ms: number; pose?: string; expression?: string; gesture?: string; gaze?: string; fx?: string; clip?: string; stage?: string; prop?: string }> }`. `clip` names an optional v2 clip ID from the pack's `clips-v2` / manifest catalog that overlays/plays via the VRM clip runner alongside `pose`/`gesture`/`gaze`/`fx`, while built-in beats (such as `thinking`: `gaze: "up"`, `fx: "ponder"`) reproduce faithfully.
  - `speech` passes through the existing 140-code-point quip sanitizer (`dashboard-companion-scenarios.js:253-256`).
  - **Urgent posture suppression guard (`stage.js:636,665-667`):** Because `dashboard-companion-stage.js:665-667` computes `next = basePlaying?.beat || passive`, priority clamping alone (`1..55`) cannot prevent a `250ms` script tick from hiding urgent passive postures. While `S.posture.activity` is `"permission"` or `"error"`, or `S.now < S.alertUntil`, the host drops/ignores custom script intents so urgent permission/error alerts are never suppressed or hidden.
  - Script `priority` is clamped strictly to **`1..55`** — strictly below `directedPriority = 62` (`dashboard-companion-scenarios.js:134-136`) and strictly below Studio co-lead override (`dashboard-companion-vrm-colead.js:968`). The built-in runner retains urgent/directed arbitration authority (`dashboard-companion-scenarios.js:98,127,134`, `dashboard-companion-stage.js:659-666`); custom pack scripts occupy the rule-beat band (`1..55`) and can never suppress urgent alerts or outrank directed/co-lead beats.
  - **Protocol violation vs. asset warning:** Non-object returns or wrong-typed fields count as protocol violations triggering fallback and `worker.terminate()` on strike/violation; unknown catalog `clip`/`expression`/`prop` names are safely ignored and logged as non-fatal diagnostics without terminating the Worker.
- **Rejected alternatives:** Minimal abstract-only signal set (too weak for multi-session or subagent reactions); including session titles or free-text summaries/messages (unnecessary privacy exposure inside third-party scripts); letting scripts emit priority `>= 62` (could suppress urgent permission/error alerts).

### 3. External Pack Trust, Go Pack Pipeline, Compatibility Tier `T3` (`(1918)=a`) & Local Fork `T0` Protection

- **Manifest & byte-cap contract:** `pack.json` gains optional `"stateMachine"` pinned to a **flat relative `.js` filename** (no `/`, `\`, or `..`; canonical `"state-machine.js"`, matching `companion_pack_zip.go:307-308`) with an explicit **64 KiB (`65,536` bytes)** hard byte cap (`413 Payload Too Large` on `PUT`, archive validation failure on ZIP/Git import).
- **Immediate sandboxed execution + 1-click fallback UI:** External Zip/Git packs execute immediately inside the unprivileged opaque-origin sandbox with no modal approval gate. Pack UI (`dashboard-settings-companion-packs.js`) displays a `Custom Script (Sandboxed)` badge for script-bearing packs and a 1-click `"Use built-in engine"` per-pack fallback toggle (client-persisted per pack ID in `localStorage` and broadcast across dashboard/Studio tabs via `BroadcastChannel` so no new `wsconfig` key or disk write is needed).
- **Go pack pipeline & browser-only dry-run (NO Go JS runtime):**
  - **No Go JS runtime:** Do NOT embed `goja` or spawn `node` subprocesses in the daemon; untrusted pack JS never runs inside the Go daemon. Go-side `NotifyCompanionStudioFiles` performs static checks only (valid UTF-8, no NUL bytes, `<= 65,536` bytes, flat `.js` path).
  - Permit `"stateMachine"`-referenced `.js` files in ZIP validation (`companion_pack_zip.go:322,348,364`) and staged install (`companion_pack_install.go:615,633,671`).
  - Include `stateMachine` script bytes in `companionPackRevision` (`companion_pack_clips.go:752`) so `ETag` and `?rev=` immutable caching track script edits.
  - Copy the referenced script during `forkCompanionPack` (`companion_pack_fork.go:88`).
  - Scope the new binary's script-overwrite guard in `swapIn` (`companion_pack_install.go:714-734`) strictly to local authored packs (`sidecar.Kind == "local"`) and extend `authored()` (`companion_pack_clips.go:120-123`) to recognize `state-machine.js` on local packs — NEVER block reinstall/update of upstream marketplace/git packs (`Kind != "local"`) that legitimately ship `state-machine.js`.
  - Serve the script via dedicated restrictive-CSP route `GET /api/companion/packs/{id}/state-machine` (leaving `companion_pack_routes.go:144` `default-src 'none'; sandbox` unchanged for passive assets).
- **Compatibility Tier — `T3` for `v0.55` minor boundary (`(1918)=a`) + Local Fork `T0` Protection (source-backed per `ai-docs/manuals/release-compatibility.md:65,117,153-155,196-199`):**
  - **Archive import boundary (`T3`, owner-approved via `(1918)=a` for `v0.55`):** Older binaries reject any ZIP/Git pack archive containing `state-machine.js` at `agents-plugin-tool/internal/wsdashboard/companion_pack_zip.go:322-324` (`"only pack.json and .vrm, .vrma, .png or .webp files are allowed"`). Because the affected import surface is refused on older binaries, this requires the `v0.55` minor boundary and isolates landing on `track/0.55` (or `develop` once `v0.55` cuts over) per `AGENTS.md` `### Branch Policy` and `pref.v055-hybrid-branch-strategy`.
  - **Local fork `T0` protection:**
    1. Forked packs receive distinct non-colliding IDs `<upstream-prefix>-local-<random-hex>` (`companion_pack_fork.go:66-87`), so upstream marketplace/git reinstalls never collide with user forks.
    2. When saving or enabling `"stateMachine"` in a local fork's `pack.json`, the new binary writes the semantically inert old-visible marker `"props": []` **only when `"props"` is absent** (never overwriting an existing `"props"` array) across ALL three script-saving/forking paths: (a) `PUT /api/companion/packs/{id}/state-machine`, (b) Studio agent file-first save in `NotifyCompanionStudioFiles`, and (c) `forkCompanionPack` when forking a script-bearing pack. Older binaries (`v0.54.0+`, protection floor `a1f0aab88` where `hasReserved` landed) evaluate `hasReserved = true` -> `catalog.authored() == true` (`companion_pack_clips.go:119-123,290-303`) and refuse overwrite in `companion_pack_install.go:484-492,598-604,714-734`.
    3. **Reverse cross-version path:** If an older binary forks a script-bearing pack (`companion_pack_fork.go:78-87,121-137` copies `pack.json` byte-for-byte without copying `state-machine.js`), the new binary loads the pack gracefully despite the missing `.js` file, falls back to the built-in state-machine engine, and surfaces a non-fatal diagnostic badge.
    4. Existing local packs with `"stateMachine"` load transparently in older binaries (`companion_pack_schema.go:34,155`, `companion_pack_vrm.go:73,92,161`, `companion_pack_store.go:301,309` ignore unknown keys and preserve raw `pack.manifest`; Studio edits preserve unknown keys via `companion_pack_clip_routes.go:266`, `companion_pack_clips.go:828,882`).
- **Rejected alternatives:** Claiming blanket `T0` across ZIP/Git import (contradicts `companion_pack_zip.go:322-324` refusal); one-time opt-in confirmation prompt before running external pack scripts (`(1916)=b`); mutating managed upstream packs in place without forking; executing pack JS in Go (`goja` / `node` subprocess).

### 4. Hidden User-Only `/optimize-avatar-animation` Server Gate (`(1874)=a`)

- **Pre-adapter `messageWrite` interception & Studio-session scope:** Intercept `/optimize-avatar-animation` in `messageWrite` (`agents-plugin-tool/internal/wsdashboard/inbox_routes.go:460,493,499,515`) BEFORE `sendCommand` (`inbox_routes.go:530,538`) and plain-text forwarding (`inbox_routes.go:515`), recognizing explicit `req.Command == "optimize-avatar-animation"` and exact leading `/optimize-avatar-animation` in `req.Text` from an authenticated local user (`local == true`; non-local callers receive `403`). The command is valid **only** in a session bound to a Rig Studio co-author (`handleCompanionStudioSession` / `byReply`, `companion_studio_sync.go:43-47`) targeting an authorable local fork (`companionStudioAuthorable`, `companion_studio.go:74-83`). Ordinary lead/non-Studio sessions, unbound sessions, or un-forked upstream packs return `409 Conflict` with actionable guidance (e.g., open Rig Studio on a local fork).
- **Airtight hiding across all agent surfaces:** Store the prompt as a Go private constant/asset outside `rsrc/` and outside all public playbook/command catalogs (`withPlaybookCommands`, `hosted_prompt.go:157,176,196`, MCP `tools/list`). Across `playbook.read`, `playbook.render`, `agent.spawn_playbook`, and `workflow_manual`, canonical and alias names (`optimize-avatar-animation`, `/optimize-avatar-animation`, `ws-optimize-avatar-animation`) return the **exact same generic not-found error** as an unknown playbook (never a distinct "denied" message that leaks existence). Ensure `wsagent/hosted_prompt.go:201-202` (`"Read the %s playbook with the ws playbook.read tool..."`) is never emitted for this command.
- **File-first save & Studio validation loop:** On valid local user submission inside Rig Studio, the server injects the private optimization procedure, active pack clip/expression catalog, `state-machine.js` contract + allowlisted `ctx`/`event` schema, and instructions for the Rig Studio co-author agent to edit `state-machine.js` directly inside `Record.Root` via its harness-native file tools (and root-confined `ws-mcp` `fs.*` once `(1908)=a` lands on the branch). Those edits trigger `NotifyCompanionStudioFiles` -> SSE `"state-machine-updated"` (`"source": "agent"`) -> browser Worker smoke dry-run -> `POST /api/companion/studio/state-machine-validation` -> `binding.validation` / `<ws-studio-context> last_validation_error` (`companion_studio_sync.go:222-253`, `companion_studio_context.go:118-126`).

### 5. Rig Studio v2 Event Simulator UI, Browser Validation & SSE Hot-Reload (`(1917)=a`)

- **Dedicated SSE events:** Pass the SSE event name explicitly into `publishCompanionStudio` (updating `companion_studio_events.go:61-65` rather than deriving event names solely from `Error != ""`), keeping the required `key` JSON field and emitting `"state-machine-updated"` and `"state-machine-error"` with `"source": "agent" | "put"` across `companion_studio_events.go:17,61`, `companion_studio_sync.go:251`, and `frontend/src/lib/companion-rig-studio-author/workspace.ts:305,322`.
- **Browser-Worker smoke dry-run & validation feedback:** When SSE `"state-machine-updated"` arrives (or the user triggers the Event Simulator), Rig Studio's opaque-origin sandbox Worker executes a deterministic smoke sequence and POSTs `{ packId, etag, ok, steps, errors }` to `POST /api/companion/studio/state-machine-validation`, updating `binding.validation` so the Rig Studio agent sees syntax, runtime, or watchdog errors on its next turn via `<ws-studio-context> last_validation_error`.
- **Event Simulator UI:** Build the Event Simulator panel in fresh TypeScript modules under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` adhering to `ai-docs/manuals/dashboard-style.md` borderless tonal surface tokens (zero edits to `dashboard-companion-vrm-colead.js`, already `60,549 B`). Provide one-click event injection buttons (lead phases, approval waiting, error, scroll impulse, time-of-day presets, custom JSON), live returned `intent` + step timing (`ms`) + fallback diagnostic log, and an automated sequence dry-run runner.
- **Rejected alternatives:** Deferring Event Simulator UI to a follow-up ticket (`(1917)=b`); adding simulator code to `dashboard-companion-vrm-colead.js`; running dry-run validation in Go.

## Agreed Contracts & Interfaces

### State Machine JS, `CompanionIntent` & Sandbox Host DTO

```ts
export type CompanionIntent = {
  pose?: string;
  expression?: string;
  gesture?: string;
  gaze?: string;
  fx?: string;
  clip?: string;         // optional v2 clip ID from pack clips-v2 / manifest catalog
  durationMs?: number;
  speech?: string;       // sanitized via 140-code-point quip sanitizer
  priority?: number;     // clamped strictly to 1..55 (< directedPriority 62)
  stage?: string;
  prop?: string;
  steps?: Array<{
    ms: number;
    pose?: string;
    expression?: string;
    gesture?: string;
    gaze?: string;
    fx?: string;
    clip?: string;
    stage?: string;
    prop?: string;
  }>;
};

export type LeadPhase = "thinking" | "tool" | "replying" | "permission" | "error" | "idle";
export type ToolKind = "none" | "read" | "edit" | "exec" | "search" | "mcp" | "other";
export type HoverZone = "none" | "stage" | "rail" | "composer" | "whiteboard";
export type TimeOfDay = "morning" | "afternoon" | "evening" | "night";

export type StateMachineContext = {
  apiVersion: 1;
  lead: {
    sessionId: string;         // bounded identifier
    harness: string;           // <= 64 chars, [a-zA-Z0-9._:-]
    model: string;             // <= 64 chars, [a-zA-Z0-9._:-]
    phase: LeadPhase;
    openAsks: number;
    runningSubagents: number;
    inactive: boolean;
    lastToolKind: ToolKind;
  };
  rail: {
    pendingApprovals: number;
    failures: number;
    completions: number;
    activeSessions: number;
  };
  ui: {
    composerTyping: boolean;
    scrollVelocity: number;    // finite clamped -100..100
    windowMode: string;        // defaults to "docked" when 261202 sibling signal absent
    clockMs: number;
    timeOfDay: TimeOfDay;
    hover: HoverZone;
  };
  messenger: {
    unreadCount: number;       // non-negative int from dashboard-companion-messenger.js:79
  };
  catalog: {
    clips: string[];
    expressions: string[];
    gestures: string[];
  };
  rngSeed: number;
  builtin?: {
    onEvent(event: StateMachineEvent, ctx: StateMachineContext): CompanionIntent | null;
    tick(dtMs: number, ctx: StateMachineContext): CompanionIntent | null;
  };
};

// Discriminated union with strict per-kind allowlisted payload fields (unlisted keys stripped):
export type StateMachineEvent =
  | { kind: "lead:state_change"; atMs: number; payload: { phase: LeadPhase; inactive: boolean } }
  | { kind: "lead:tool_activity"; atMs: number; payload: { toolKind: ToolKind; runningSubagents: number } }
  | { kind: "lead:turn_done"; atMs: number; payload: { phase: LeadPhase } }
  | { kind: "lead:error"; atMs: number; payload: { failures: number } }
  | { kind: "lead:permission_wait"; atMs: number; payload: { openAsks: number; pendingApprovals: number } }
  | { kind: "rail:other_session"; atMs: number; payload: { pendingApprovals: number; failures: number; completions: number; activeSessions: number } }
  | { kind: "ui:window_mode"; atMs: number; payload: { windowMode: string } }
  | { kind: "ui:scroll"; atMs: number; payload: { scrollVelocity: number } }
  | { kind: "ui:pointer"; atMs: number; payload: { hover: HoverZone } }
  | { kind: "ui:idle"; atMs: number; payload: { idleMs: number } }
  | { kind: "messenger:unread"; atMs: number; payload: { unreadCount: number } }
  | { kind: "timer:tick"; atMs: number; payload: { dtMs: number } };

// Module contract exported by pack state-machine.js and built-in engine:
export function onEvent(event: StateMachineEvent, ctx: StateMachineContext): CompanionIntent | null;
export function tick(dtMs: number, ctx: StateMachineContext): CompanionIntent | null;
```

### HTTP, SSE & Manifest Contracts

```jsonc
// pack.json optional fields (flat relative .js filename; canonical "state-machine.js"; <= 65,536 bytes)
// Saving/enabling stateMachine in a local fork adds "props": [] only when absent for v0.54.0+ (a1f0aab88) T0 overwrite protection.
{
  "schema": "ws-companion-vrm/v1",
  "stateMachine": "state-machine.js",
  "props": []
}
```

```text
GET /companion/state-machine-sandbox
  Content-Type: text/html; charset=utf-8
  Content-Security-Policy: sandbox allow-scripts; default-src 'none'; script-src 'nonce-<n>' blob:; worker-src blob:; connect-src 'none'
  X-Content-Type-Options: nosniff
  -> Serves minimal opaque-origin bridge HTML that spawns a blob: ES module Worker (self.origin === "null")

GET /api/companion/packs/{id}/state-machine?rev=<pack-rev>
  Content-Type: application/javascript; charset=utf-8
  X-Content-Type-Options: nosniff
  Content-Security-Policy: default-src 'none'; sandbox
  ETag: "<pack-rev>"

PUT /api/companion/packs/{id}/state-machine
  Gates: local == true (else 403), TrustedWrite, Content-Type text/javascript; charset=utf-8 or application/javascript
  Headers: If-Match: "<etag>" (required; 412 Precondition Failed on mismatch)
  Errors: 404 unknown pack, 409 non-authorable / un-forked upstream pack, 413 > 65,536 bytes, 400 invalid UTF-8 / NUL bytes
  Effects: atomic temp+rename write of state-machine.js, ensures "stateMachine": "state-machine.js" and
           "props": [] (only when absent, never overwriting existing "props") in pack.json via ordered raw-value writer
           (preserving unknown fields), swaps snapshot, broadcasts SSE "state-machine-updated" with "source": "put"
  -> 200 { "ok": true, "packId": "<id>", "etag": "<new-rev>", "bytes": <int> }

POST /api/companion/studio/state-machine-validation
  Gates: local == true (else 403), TrustedWrite (companion_studio.go:62-70), body <= 16 KiB (else 413)
  Body: { "packId": "<id>", "etag": "<rev>", "ok": true | false, "steps": [...], "errors": [...] }
  Effects: writes validation summary into binding.validation for <ws-studio-context> last_validation_error
  -> 204 No Content

GET /api/companion/studio/events?pack_id=<local-pack-id>
  Content-Type: text/event-stream
  event: state-machine-updated
  data: { "pack_id": "...", "key": "state-machine", "path": "state-machine.js", "etag": "...", "source": "agent" | "put" }
  event: state-machine-error
  data: { "pack_id": "...", "key": "state-machine", "path": "state-machine.js", "etag": "...", "source": "agent" | "put", "error": "..." }
```

## Constraints

- **Implementation Conventions manuals (`AGENTS.md` — read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`) — keep all shipped text, prompts, conventions, and assets downstream-neutral.
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`) — maintain MCP `playbook.read`, `playbook.render`, `agent.spawn_playbook`, and `workflow_manual` contracts and generic not-found parity.
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`) — honor owner-approved `T3` for `v0.55` on `.js`-bearing archive imports (`companion_pack_zip.go:322-324`) and local-fork `T0` protection (`"props": []` when absent, `a1f0aab88` / `v0.54.0+` floor, `Kind == "local"` guard, graceful missing-script fallback).
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`) — zero Go JS runtime, zero polling (SSE-only hot-reload), zero per-frame file I/O, bounded `250ms` tick cadence, `5ms`/`50ms`/`200ms`/`250ms` Worker budgets, and memory-only validation/simulator state.
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`) — event-driven synchronization in Go tests (`internal/wstestutil`); no raw `time.Sleep` or `time.After`.
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`) — use borderless Material tonal surface tokens (`--wb-bg`, `--wb-card`, `--wb-muted`, `--wb-fg`, `--wb-muted-fg`, `--wb-primary`, `--wb-ok`, `--wb-warn`, `--wb-fail`, `--wb-line`) across both light and dark themes.
  - `ai-docs/manuals/frontend-typescript.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`) — strict ESM TypeScript (`erasableSyntaxOnly`, `.ts` relative imports), compile via `npm run build` (`node build.mjs`) without committing generated `.mjs` files.
  - `ai-docs/manuals/config-settings-ui.md` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`) — keep pack-UI settings additions (`dashboard-settings-companion-packs.js`) and any added locale keys synchronized across all `wsi18n/tables/*.json` and `generate-package-assets.py` checks.
- **File-size guardrail (`< 40,960 B`):** Create dedicated new Go & TypeScript files (`agents-plugin-tool/internal/wsdashboard/companion_state_machine_routes.go`, `agents-plugin-tool/internal/wsdashboard/companion_optimize_command.go`, `agents-plugin-tool/frontend/src/lib/companion-state-machine/*`, and simulator modules under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/*`), adding only 1-line delegation hooks in `inbox_routes.go` (`38,632 B`), `companion_pack_install.go` (`37,143 B`), and `dashboard-companion-stage.js` (`37,134 B`), and zero edits to `dashboard-companion-vrm-colead.js` (`60,549 B`). Every new or edited non-exempt file stays `< 40,960 B` and LF-only. Never edit `.gitattributes`.
- **Branch isolation & host-neutral verification:** Isolate `v0.55` `T3` work on `track/0.55` (or `develop` once `v0.55` cuts over) per `AGENTS.md` `### Branch Policy` / `pref.v055-hybrid-branch-strategy`. Run `go test`, `GOOS=windows go vet ./...`, `npm run build` + `npm run verify` / `npm test` (under `agents-plugin-tool/frontend/`), `generate-package-assets.py --check`, and Playwright/headless Chromium checks locally against the worktree.

## Prior Decisions

- `261201-research-companion-sandbox-state-machine-and-optimize-skill` (2026-12-01, Confirmed Decisions): "`(1874)=a` isolated opaque-origin sandboxed JS execution model implementing identical `onEvent`/`tick` contract as built-in engine; `(1875)=a` defer implementation until Rig Studio v2 co-authoring lands." — bearing: `supports`
- `261201-feat-ws-companion-rig-studio-v2-coauthor` (2026-12-02, `.done/`): "Dedicated `rig-studio` hosted lead session scoped to `Record.Root` (`~/.ws/companions/<pack-id>/`), `POST /fork-local`, SSE `/api/companion/studio/events`, and `<ws-studio-context>` `last_validation_error`." — bearing: `constrains`
- `261128-feat-ws-companion-control-rig-studio-and-action-catalog` (2026-11-28, `a1f0aab88`, `v0.54.0+`): "Introduced `hasReserved` (`calibration`/`props`) so `catalog.authored()` prevents upstream reinstalls from overwriting local Studio-authored packs." — bearing: `constrains`
- `261130-feat-ws-companion-puppeteer-opt-in-override-layers` (2026-11-30): "`directedPriority = 62`, bounded `ttl_ms`, `partial`-beat overlay, and 140-code-point quip sanitization." — bearing: `constrains`
- `261202-feat-companion-rail-window-modes` (2026-12-02): "`dashboard.companion_window_mode` (`bottom | scene-front | menu-slot | menu-full`) signal feeding `ui.windowMode`." — bearing: `supports`

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `wsdashboard/{companion_state_machine_routes,companion_optimize_command,companion_pack_vrm,companion_pack_zip,companion_pack_install,companion_pack_clips,companion_pack_fork,companion_studio_events,companion_studio_sync,inbox_routes}.go`, `wsagent/hosted_prompt.go`, `mcp/playbook_tools.go`, `frontend/src/{companion-state-machine.ts,lib/companion-state-machine/*,lib/companion-rig-studio-author/*}`, `assets/dashboard-settings-companion-packs.js` |
| scope.surface | cross-module | Go pack schema/ZIP/install/fork/CSP/SSE/inbox gates <-> opaque-origin iframe+Worker JS sandbox <-> Studio browser smoke validation <-> Rig Studio UI & Pack Settings |
| scope.new_public_symbol | yes | `pack.json` `"stateMachine"`, routes `GET /companion/state-machine-sandbox`, `GET`/`PUT /api/companion/packs/{id}/state-machine`, `POST /api/companion/studio/state-machine-validation`, SSE `state-machine-updated`/`state-machine-error`, user command `/optimize-avatar-animation` |
| scope.new_type_contract | yes | `StateMachineContext` (`apiVersion: 1`), discriminated-union `StateMachineEvent`, `CompanionIntent` (`priority` `1..55`), `CompanionPackInfo` state-machine metadata |
| scope.test_surface | existing | `wsdashboard/companion_pack_*_test.go`, `companion_studio_*_test.go`, `inbox_routes_test.go`, `mcp/playbook_tools_test.go`, `frontend/src/**/*.test.ts`, Playwright `wsdashboard/*_browser_test.go` |
| complexity.reuse_points | confirmed | `companionOrderedObject` (`companion_pack_clips.go:826-882`), `companionStudioAuthorable` / `TrustedWrite` (`companion_studio.go:57-83`), `sandbox allow-scripts` CSP (`fs_capability.go:475`), `publishCompanionStudio` (`companion_studio_events.go:61`), `commandQuip` (`dashboard-companion-scenarios.js:253`) |
| complexity.side_effect_risk | high | Cross-version `T3` archive boundary + local fork `T0` `"props": []` guard, untrusted third-party JS sandbox isolation, opaque `null`-origin messaging, hidden command non-leakage |
| risk.correctness | high | Worker init/step timeouts, strike counter & revision-scoped recovery, priority clamping (`1..55` vs `directedPriority = 62`), stale generation drop, non-blocking asset vs protocol-error handling |
| risk.fit | moderate | Keeps `inbox_routes.go` (`38,632 B`), `companion_pack_install.go` (`37,143 B`), and `dashboard-companion-stage.js` (`37,134 B`) under `40,960 B` via new dedicated modules and 1-line hooks |
| risk.test | high | Requires headless Chromium verification of `self.origin === "null"`, neutered Worker globals, `5ms`/`50ms` watchdog fallback, cross-version `T3`/`T0` install/fork cases, and airtight command hiding |
| risk.security_or_contract | high | Untrusted external JS runs immediately in sandboxed Worker (zero DOM/network/storage/Go-runtime); `/optimize-avatar-animation` hidden across all 4 MCP playbook entry points and local-Studio-scoped |

## Phases

### Phase 1: Go Pack Pipeline, Sandbox Bridge/Script Endpoints & Studio SSE Script Events

Implement the Go backend support for pack-bundled `state-machine.js` and Studio script synchronization without any Go JS runtime:

- Parse and validate optional `"stateMachine"` (flat relative `.js` filename, canonical `"state-machine.js"`, no `/`, `\`, `..`, no symlinks, hard `65,536`-byte cap) in `companion_pack_vrm.go`, `companion_pack_schema.go`, and `companion_pack_store.go`, exposing presence metadata on `companionPackInfo` while loading gracefully with built-in fallback and a non-fatal diagnostic flag if a legacy-forked pack references `"stateMachine"` whose `.js` file is missing on disk.
- Admit `"stateMachine"`-referenced `.js` files (`<= 65,536` bytes) through ZIP validation (`companion_pack_zip.go:307-308,322,348,364`) and staged install (`companion_pack_install.go:615,633,671`).
- Include `stateMachine` script bytes in `companionPackRevision` (`companion_pack_clips.go:752`), copy the referenced script in `forkCompanionPack` (`companion_pack_fork.go:88`, adding `"props": []` when absent for script-bearing forks), extend `authored()` (`companion_pack_clips.go:120-123`) to recognize local `state-machine.js`, and keep `swapIn`'s script-overwrite guard (`companion_pack_install.go:714-734` via 1-line hook) scoped strictly to `sidecar.Kind == "local"` so upstream marketplace/git updates (`Kind != "local"`) succeed cleanly.
- Create `agents-plugin-tool/internal/wsdashboard/companion_state_machine_routes.go` implementing:
  - `GET /companion/state-machine-sandbox`: serves the minimal opaque-origin bridge HTML with `Content-Security-Policy: sandbox allow-scripts; default-src 'none'; script-src 'nonce-<n>' blob:; worker-src blob:; connect-src 'none'`.
  - `GET /api/companion/packs/{id}/state-machine?rev=<etag>`: serves script bytes with `Content-Type: application/javascript; charset=utf-8`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'; sandbox`, leaving `companion_pack_routes.go:144` unchanged for passive assets.
  - `PUT /api/companion/packs/{id}/state-machine`: enforces `local == true` (`403`), `TrustedWrite`, JS `Content-Type`, required `If-Match` (`412`), `404`/`409`/`413` (`> 65,536 B`)/`400` (invalid UTF-8 or NUL bytes), atomic temp+rename write, `"stateMachine": "state-machine.js"` + `"props": []` (only when absent) via `companionOrderedObject`, and SSE `"state-machine-updated"` (`"source": "put"`).
  - `POST /api/companion/studio/state-machine-validation`: enforces `local == true` (`403`), `TrustedWrite`, `<= 16 KiB` JSON body (`413`), and records the browser-Worker validation result into `binding.validation` for `<ws-studio-context> last_validation_error` (`companion_studio_context.go:118-126`).
- Update `publishCompanionStudio` (`companion_studio_events.go:17,61`) to accept an explicit SSE event name (keeping `key`) and update `NotifyCompanionStudioFiles` (`companion_studio_sync.go:251`) to perform static-only checks on `state-machine.js`, ensure `"props": []` when absent in `pack.json` on agent-authored script saves, and emit `"state-machine-updated"` / `"state-machine-error"` with `"source": "agent"`.

**Verification:** Go unit and HTTP integration tests (event-driven, no `time.Sleep`) covering: flat-filename/`64 KiB` validation, ZIP admit/reject (`T3`), `Kind == "local"` overwrite guard vs. upstream update admission, `"props": []` written only when absent across all three paths (`PUT`, `NotifyCompanionStudioFiles`, and `forkCompanionPack`) so `v0.54.0+` (`a1f0aab88`) `catalog.authored()` blocks overwrite while existing `"props"` arrays stay untouched, missing-script graceful fallback on older-binary forks, fork copy, revision hash changes, bridge + script CSP headers, `POST /state-machine-validation` -> `binding.validation`, explicit SSE `"state-machine-updated"` / `"state-machine-error"` events, and `GOOS=windows go vet ./...`.

### Result (b29258feb) - 2026-12-02

**Landed:**
- New `companion_state_machine.go` and `companion_state_machine_routes.go`, plus tests.
- Changes to pack vrm, schema, store, zip, clips, fork and routes. `companion_pack_install.go` changed by one line only: the `swapIn` hook, guarded to `Kind == "local"`.
- Changes to `companion_studio_events.go` and `companion_studio_sync.go`.
- `packInfo.stateMachine` reports `{path, bytes, missing?, error?}`.
- `pack.json` gets `"props": []` only when absent, on all three paths: PUT, the agent file-first save, and fork.
- The bridge CSP uses a per-request nonce. The script route keeps `default-src 'none'; sandbox`.
- `publishCompanionStudio` now takes an explicit event name.

**Verification:**
- Go unit and HTTP tests pass, event-driven. They cover:
  - flat filename and the 64 KiB cap
  - ZIP admit and reject
  - the local-only guard, while an upstream update is still admitted
  - `props` written only when absent
  - a missing script falling back gracefully
  - the revision hash changing
  - CSP headers
  - validation landing in `binding.validation`
  - the SSE events
- `GOOS=windows go vet ./...` passes.

**Decisions:**
- PUT returns `428` when `If-Match` is missing and `412` when it does not match, with an `X-Companion-Current-Rev` header.
- A validation report for a stale etag returns `204` and is not recorded.
- A ZIP uploaded from local disk records sidecar Kind `local`, so it gets the same reinstall protection as a fork.

### Phase 2: TypeScript Opaque-Origin Worker Sandbox, Built-In Engine Extraction, Allowlisted DTO & Pack Fallback UI

Build the TypeScript runtime under `agents-plugin-tool/frontend/src/lib/companion-state-machine/` (and entry under `frontend/src/companion-state-machine.ts`) and wire it into the companion stage (`1`-line delegation hook in `dashboard-companion-stage.js`) and pack UI:

- Extract the built-in rule engine from `dashboard-companion-scenarios.js:87,127` into pure TypeScript implementing `onEvent(event, ctx)` and `tick(dtMs, ctx)` -> `CompanionIntent | null`.
- Build the `StateMachineContext` (`apiVersion: 1`, `ui.windowMode` defaulting to `"docked"`) and discriminated-union `StateMachineEvent` builder sourcing allowlisted bounded fields from `dashboard-companion-relay.js:321,327,342`, `dashboard-companion-stage-signals.js:39,72,84`, `dashboard-companion-messenger.js:79`, and UI/catalog state, normalizing opaque relay tokens (`ask:<rid>:<id>`) into counts/booleans and stripping any unlisted payload keys before `postMessage`.
- Implement the `<iframe sandbox="allow-scripts">` bridge + `blob:` ES module Worker host: verify `event.source === iframe.contentWindow`, drop stale `generationId`/`seq` replies, capture the bridge port then neuter `setTimeout`/`setInterval`/`fetch`/`XMLHttpRequest`/`WebSocket`/`EventSource`/`importScripts`/`Worker`/`SharedWorker`/`MessageChannel` inside the Worker bootstrap wrapper, run `tick()` at a bounded `250ms` cadence (paused while `document.hidden`), and enforce `5ms` self-measured duration + `200ms` init / `50ms` strike-counted / `250ms` hard-stall liveness watchdog (draining/checking queued replies before counting a `50ms` miss, terminating after 3 consecutive strikes or 1 hard stall / init timeout, and resetting on a new `state-machine-updated` revision or manual Retry).
- Validate returned `CompanionIntent` (full beat vocabulary `pose`/`expression`/`gesture`/`gaze`/`fx`/`stage`/`prop` + optional `clip` v2 overlay + `steps[]`): clamp `priority` strictly to `1..55` (`< directedPriority = 62`), sanitize `speech` via the 140-code-point quip rule (`dashboard-companion-scenarios.js:253-256`), distinguish protocol errors (non-object / wrong-typed fields -> fallback/terminate) from unknown catalog asset names (safely ignored + logged), drop/ignore custom script intents whenever `S.posture.activity` is `"permission"` or `"error"` or `S.now < S.alertUntil` (`dashboard-companion-stage.js:636,665-667`), and preserve existing arbitration (`dashboard-companion-scenarios.js:98,127,134`, `dashboard-companion-stage.js:659-666`, `dashboard-companion-vrm-colead.js:968`).
- Update `dashboard-settings-companion-packs.js` (keeping `< 40,960 B`) to render the `Custom Script (Sandboxed)` badge (plus missing-script/fallback diagnostics) and 1-click `"Use built-in engine"` per-pack toggle (synced via `localStorage` + `BroadcastChannel`), updating locale tables and `generate-package-assets.py` checks if strings are added.

**Verification:** `npm run build` and `npm test` (DTO redaction + per-kind payload allowlist stripping, full beat vocabulary + `clip` overlay, `priority` clamping `1..55`, urgent posture suppression guard while `S.posture.activity` is `"permission"`/`"error"` or `S.now < S.alertUntil`, arbitration/partial-beat tests, `event.source` & `generationId` drop tests, protocol-error vs unknown-asset distinction, queued-reply stall tolerance), `generate-package-assets.py --check`, plus Playwright/headless Chromium tests proving `self.origin === "null"` inside the Worker, neutered globals (`fetch`/`setTimeout`/`setInterval`/`Worker`/`SharedWorker`/`MessageChannel`/`IndexedDB`/`caches`/`localStorage`), `200ms` init / `250ms` hard stall / 3-strike `>5ms` or `50ms` miss `worker.terminate()` + automatic built-in fallback + reset on new revision, and pack badge/toggle persistence.

### Result (487353821) - 2026-12-02

**Commits:**
- `3560677df` spine
- `3984d48fc` core
- `0c6ac6db1` sandbox
- `59f4dd2b4` dev bundle guard
- `cbabc8f63` stage and pack UI
- `7f278d0ff` init clock
- `83e1779a0` review fix
- `487353821` test hardening

**Landed:**
- The `lib/companion-state-machine/` modules:
  - `types` (the spine)
  - `dto` (allowlist, redaction, relay tokens normalized to counts)
  - `intent` (validation, priority clamped to 1..55, the 140-code-point quip rule, the posture guard)
  - `classic-map`
  - `builtin` (merged scenario table)
  - `host` (watchdog)
  - `worker-main`
- Entries `companion-state-machine.ts` and `companion-state-machine-bridge.ts`.
- The dogfood starter `assets/companion/state-machine/reference.js`. It ports all 14 built-in scenarios and the selection rules. It is served at `GET /api/companion/state-machine/reference.js`.
- `dashboard-companion-state-machine.js`, which wraps `runner.fire`.
- `runner.inject` in `dashboard-companion-scenarios.js`.
- A one-line `C.stateMachine?.attach(S, pack)` hook in `dashboard-companion-stage.js`.
- In pack settings: a script badge (ok / missing / error), a "Use built-in engine" toggle (`localStorage` plus `BroadcastChannel`), and a Retry pill on fallback.
- i18n keys added in all 11 tables.
- `dashboard-companion-vrm-colead.js` is untouched.

**Verification:**
- `npm run build` and `npm run verify` pass (371/371), including:
  - DTO redaction and allowlist
  - intent clamping and the protocol-error vs unknown-asset split
  - the urgent posture guard
  - not displacing a directed (62) beat
  - parity between `reference.js` and the classic runner
  - stale generation and wrong source drops
  - queued-reply stall tolerance
  - startup that counts only responsive time
- `generate-package-assets.py --check` passes. `GOOS=windows go vet ./...` passes.
- Headless Chromium `TestCompanionStateMachineSandboxBrowser` proves `self.origin === "null"` and the neutered globals. It also proves the init / hard-stall / 3-strike terminate with built-in fallback, and the reset on a new revision.
- `TestCompanionStateMachineStageBrowser` passes 3/3 runs after `487353821`. It covers:
  - the script beat
  - urgent `ask.open` still playing classic `attention_point`
  - the badge
  - the toggle syncing across tabs and surviving reloads
- Lite review: no Critical or Important findings. The one Minor (speech-only intents spoke over directed beats) is fixed in `83e1779a0`, with a test.

**Decisions:**
- Classic `scenarioRunner` stays the arbitration authority, and script intents are injected at 1..55.
- Urgent classic kinds fire the built-in path at once. They are `ask.open`, `session.error`, `user.drag`, `session.celebrate`, `subagent.done` and `mail.recv`. The script still sees them, but its intent is discarded.
- Kinds with no `StateMachineEvent` mapping pass through to the classic path.
- `prop` is widened to `string | {id, motion?, action?, from?, to?}`, needed for parity with the built-in subagent and mail beats.
- `CompanionIntent.id?` is added as the runner entry id.
- The Worker is a classic `blob:` Worker that `import()`s the pack module from a blob URL, because module Workers fail in the opaque origin.
- `tick` returns null; the stage keeps ownership of `idle.long`.
- A `clip` plays through the gesture path when it is in the clip-v2 catalog; otherwise it is dropped with a diagnostic.
- The 200 ms init window starts at the Worker's `booted` message. A separate 2000 ms bridge-startup deadline counts only responsive main-thread time, because the bridge shares the renderer with the VRM parse and shader compile.

### Phase 3: Hidden User-Only `/optimize-avatar-animation` Server Gate

Implement the server-enforced, hidden user-only `/optimize-avatar-animation` gate in `agents-plugin-tool/internal/wsdashboard/companion_optimize_command.go` with a 1-line hook in `inbox_routes.go`:

- Intercept `/optimize-avatar-animation` in `messageWrite` (`agents-plugin-tool/internal/wsdashboard/inbox_routes.go:460,493,499,515`) BEFORE `sendCommand` (`inbox_routes.go:530,538`) and plain-text forwarding (`inbox_routes.go:515`) for explicit `req.Command` or leading `/optimize-avatar-animation` in `req.Text` from an authenticated local user (`local == true`; non-local receives `403`).
- Gate execution strictly to sessions bound to a Rig Studio co-author (`handleCompanionStudioSession` / `byReply`, `companion_studio_sync.go:43-47`) targeting an authorable local fork (`companionStudioAuthorable`, `companion_studio.go:74-83`); return `409 Conflict` with clear actionable guidance in ordinary lead/non-Studio sessions, unbound sessions, or un-forked upstream packs.
- Embed the private optimization prompt as a Go private constant/asset outside `rsrc/` and outside `withPlaybookCommands` (`hosted_prompt.go:157,176,196`), default system prompts, and MCP `tools/list`. Never emit `wsagent/hosted_prompt.go:201-202` (`"Read the %s playbook..."`) for this command.
- In `agents-plugin-tool/internal/mcp/playbook_tools.go` (and `workflow_manual.go` / `agent.spawn_playbook` / `playbook.render`), ensure `optimize-avatar-animation`, `/optimize-avatar-animation`, and `ws-optimize-avatar-animation` return the exact same generic not-found error as any unknown playbook.
- Inject the active pack's clip/expression catalog, `state-machine.js` contract, allowlisted `ctx`/`event` schema, and file-first edit instructions (direct `state-machine.js` edits in `Record.Root` via harness-native file tools — and root-confined `ws-mcp` `fs.*` once `(1908)=a` lands — triggering Studio SSE -> browser Worker smoke validation -> `POST /api/companion/studio/state-machine-validation` -> `<ws-studio-context> last_validation_error`).

**Verification:** Go unit and integration tests proving: (1) `/optimize-avatar-animation` is absent from `tools/list`, default agent system prompts, and `withPlaybookCommands`; (2) `playbook.read`, `playbook.render`, `agent.spawn_playbook`, and `workflow_manual` return the exact generic unknown-playbook error for canonical and alias names; (3) non-local `messageWrite` receives `403`; (4) non-Studio / un-forked sessions receive `409`; and (5) valid local Rig Studio user submission injects the active pack catalog, contract, and file-first validation instructions without touching `hosted_prompt.go:201-202`.

### Result (ccf039d3a) - 2026-12-02

**Commits:**
- `ab75a2352` the gate
- `ccf039d3a` gofmt of the hook

**Landed:**
- `companion_optimize_command.go`:
  - Returns `403` to non-local callers.
  - Returns `409`, with guidance, for sessions that are not Rig Studio or are not on an authorable local fork.
  - Otherwise rewrites the message through the ordinary `messageWrite` send path: Command is cleared, and the text carries the procedure, pack root, catalog JSON and the user's goal.
- The private prompt is embedded from `assets/companion/state-machine/optimize-prompt.md`, outside `rsrc/` and every catalog.
- `inbox_routes.go` gets a 3-line delegation hook, 38,745 B. It is a single statement, formatted to 3 lines by gofmt.

**Verification:**
- New tests in three packages: `wsdashboard`, `internal/mcp` and `internal/wsagent`. They cover:
  - absence from `tools/list`, prompts and `withPlaybookCommands`
  - generic unknown-playbook parity for canonical and alias names
  - `403` and `409`
  - catalog and contract injection, with no "Read the %s playbook" line
- `go test` on the selected packages, `go test -count=1 ./internal/wstestutil/...` and `GOOS=windows go vet ./...` pass.

**Decision:**
- `workflow_manual` takes no playbook-name argument, so the test checks two things instead: the command is absent from the rendered manual, and every alias behaves byte for byte like a random unknown name of the same syntax class.
- No special-case production code was added to MCP.

### Phase 4: Rig Studio v2 Event Simulator UI, Browser Smoke Dry-Run & Live SSE Hot-Reload

Add the Event Simulator workbench, browser-Worker smoke validation loop, and live Worker hot-reload to Rig Studio v2 in fresh TypeScript modules under `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/`:

- Subscribe `frontend/src/lib/companion-rig-studio-author/workspace.ts:305,322` to `"state-machine-updated"` and `"state-machine-error"` SSE events to hot-swap the sandboxed Worker in Rig Studio, automatically run the deterministic smoke sequence in the opaque-origin Worker and report to `POST /api/companion/studio/state-machine-validation`, and broadcast pack script updates to the docked companion stage with zero polling.
- Implement the Event Simulator panel in fresh TypeScript modules and Studio CSS using `ai-docs/manuals/dashboard-style.md` borderless tonal tokens (zero edits to `dashboard-companion-vrm-colead.js`):
  - One-click event injection buttons (lead phases, approval waiting, error, scroll impulse, time-of-day presets, custom JSON).
  - Live returned `intent` JSON, step execution time (`ms`), and fallback/watchdog diagnostic log (plus manual Retry on fallback).
  - Automated sequence dry-run runner executing multi-step timelines in the browser Worker and reporting per-step intent/timing/fallback results.

**Verification:** TypeScript build + unit tests (`npm run build`, `npm test`), Playwright E2E verifying one-click injection, custom JSON dispatch, automated sequence dry-run, SSE `"state-machine-updated"` -> browser Worker smoke dry-run -> `POST /api/companion/studio/state-machine-validation` -> `binding.validation` round-trip, live Worker hot-swap across Rig Studio and the docked stage, and watchdog error display, plus side-by-side dark and light theme visual verification of the Event Simulator panel against `ai-docs/manuals/dashboard-style.md` tokens.

### Result (84d6595fa) - 2026-12-02

**Landed:**
- An Event Simulator panel, opened from a topbar toggle. It has:
  - one-click presets: lead phases, approval wait, error, scroll, the four times of day
  - custom JSON input, with the rejection reason shown
  - intent JSON with timing and warnings
  - an 18-step dry-run sequence table covering all 12 event kinds
  - a log with Retry
- Code: `sm-session.ts`, `sm-panel.ts`, `sm-smoke.ts` and `sm-presets.ts`, all under `lib/companion-rig-studio-author/`.
- `workspace.ts` subscribes to `state-machine-updated` and `state-machine-error`. On an update it:
  1. loads the new revision
  2. runs the smoke sequence
  3. POSTs the validation (≤ 16 KiB)
  4. broadcasts `{type:"script"}` so the docked stage hot-swaps with zero polling
- On an error event the Studio log updates, and so does `state.rev`, so the next `If-Match` stays fresh.
- A pack without a script offers "Start from built-in", which GETs `reference.js` and then PUTs it with `If-Match`.
- 79 i18n keys in all 11 tables.
- `dashboard-companion-vrm-colead.js` is untouched.

**Verification:**
- `npm run verify` passes, including the `sm-smoke`, `sm-presets`, `sm-session` and `workspace` tests.
- Headless Chromium `TestCompanionStateMachineStudioBrowser` covers injection, custom JSON, the sequence dry-run, the SSE → smoke → validation → `binding.validation` round trip, the hot-swap to the docked stage, and the watchdog display.
- `TestCompanionRigStudioCoauthorBrowser` passes.
- Dark/light visual comparison: `/tmp/ws-sm-studio-shots/studio-sim-dark.png`, `studio-sim-dark-script.png` and `studio-sim-light.png` match in layout and are legible with theme tokens in both themes.
