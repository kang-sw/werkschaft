---
title: "컴패니언 퍼페티어 리워크 — 비전 캐릭터 제어 시트 및 2축 상태 엔진 리서치"
---

# Companion Puppeteer Rework — Visual Control Sheet & Two-Axis State Engine Research

## Background

The current Companion Body / Puppeteer relies on hardcoded expression, gesture, and prop ID enums (`agents-plugin-tool/internal/wsdashboard/companion_director.go`), re-sends static instruction blocks as plain text on every turn, and drives a single-slot exclusive VRM animation mixer with no state transition graph.

The owner plans a full rework of the Companion Puppeteer around a **Visual Character Control Sheet** (`ControlSheet`, distinct from the existing persona text `CharacteristicSheet`) so lightweight vision-capable models can choreograph expressions and body animations from representative thumbnails, prose descriptions, and a two-axis state graph — keeping quota cost bounded via prompt prefix caching.

## Current Baseline Audit (Verified Code Facts)

### 1. Active Session & Mobile/Phone Sensing
- **Active session focus & away**: The shell captures `pointerdown`, `keydown`, `wheel`, `touchstart`, iframe `wsShell` relays, 5-minute `AWAY_AFTER_MS`, and `visibilitychange` in `dashboard-companion-focus.js`, reporting `{token, sessionId, pack, away?}` on change via `POST /api/companion/focus`. The daemon treats the newest live reporting stream as focus and sets `userAway=true` only when every live stream reports away (`companion_away.go:156-168`).
- **What the Puppeteer LLM receives**: Only the focused session's digest (turn active/idle, phase, failed tool count, open asks, lead digest, latest messenger summary, last <=20 ring entries up to 4,000 runes in `companion_director.go:941-1034`). `userAway`, `EmbodimentLeaseActive`, tab visibility, and device/viewport are code gates only and are not included in the prompt.
- **In-world virtual phone**: Driven by a deterministic in-memory server state machine (`companion_phone.go`: `laptop_ambient`, `laptop_sleepy`, `phone_active`, `laptop_work`) moved by Brain MCP tools (`phone_pickup`, `phone_send`, `phone_putdown`, `act`, `motion`), client reflex (`dashboard-companion-reflex.js`), and Messenger open/close presence (`companion_phone_presence.go`). The Puppeteer LLM cannot mutate the phone lease; its `phone_*` gestures are visual-only.
- **Mobile / LAN browser gap (tracked separately)**: No device/touch/viewport metadata reaches the daemon; `/api/companion/focus`, `/messenger/presence`, `/knock`, and `/phone/send` were loopback-only (404 on LAN) while rail SSE streams still registered as unreported active streams. A separate fix branch (`impl/develop/companion-lan-viewer-focus-away`) addresses LAN viewer authentication and stream accounting.

### 2. VRM Pack Schema, Rig Studio, and Engine Capabilities
- **Pack manifest (`ws-companion-vrm/v1`)**: Supports one optional pack-level thumbnail (`companion_pack_vrm.go:68-97`), `expressionMap` (<=16), `animations` (<=16 `.vrma`), and `actions[]` (<=64 `{key, kind, file, description?, expression?, prop?, expose_to_agent?, loop?, duration_s?}` in `companion_pack_clips.go:81-98`). No per-clip or per-expression thumbnails exist.
- **Hardcoded Puppeteer vocabulary**: `companion_director.go:748-755` hardcodes expression, gesture, and prop IDs; `companionPackFor` (`:767-790`) does not read pack-declared expressions/animations, and expressions/props carry zero prose descriptions.
- **No transition graph; reserved seed**: No transition edges or additive/exclusive flags exist in the manifest or runtime. The closest seed is the reserved, schema-validated `props[].lifecycle{equip, unequip, enter, exit, using[]}` (`companion_pack_clips.go:390-467`), which currently has no runtime wiring.
- **Engine channels**: Expressions (`VrmExpressionController` in `dashboard-companion-vrm-expr.js`) and props are already independent channels from body clips. Body playback is single-slot exclusive (`activeVrmaAction` crossfade in `dashboard-companion-vrm-avatar.js:355,424-486`; single active `.clip.json` lerp-override in `dashboard-companion-vrm-clip.js:112-195`) with no bone masks or additive mixer layers.
- **Control Rig Studio**: No canvas/offscreen thumbnail capture or thumbnail upload route exists today.

### 3. Puppeteer Execution, Multimodal Wire, and Prefix Caching
- **Warm bounded-rotation session already exists**: `directorRun` (`companion_director.go:638-732`) executes via `pool.Execute` with `CompanionModeBoundedRotation` (`MaxTurns: 20`, `IdleTTL: 5m`). Today `SystemPrompt` is unset, so static instructions and allowed-ID lists are re-sent in every user turn.
- **Text-only transport across all 4 adapters**: `wsagent.Process.Send(text string)` (`wsagent/backend.go:195-215`) and all four adapters (`claude_process.go:17-19`, `codex.go:660-669`, `acp_process.go:255-269`, `pirpc_process.go:218-219`) are text-only today.
- **Cache observability exists**: `wsagent` already parses `cache_read_input_tokens` / `cache_creation_input_tokens` (Claude), `cachedInputTokens` (Codex), and `CacheRead` / `CacheWrite` (Pi-RPC), though `ephemeral_pool.go:827-831` currently reads only `Live.Context.Tokens`.
- **Naming collision**: `CharacteristicSheet` (`companion_characteristic_sheet.go:32`) already names the persona text sheet; the visual Puppeteer sheet must use a distinct name (`ControlSheet` or `ChoreographySheet`).

## Proposed Architecture

### Visual Control Sheet & Cached-Prefix Turn Model
- Bake two labeled **Contact Sheet PNGs** per pack (1 expression grid + 1 body clip grid, cell IDs printed on each tile) via offscreen single-frame renders in Control Rig Studio.
- Send the **Control Sheet** (contact sheet images + per-asset prose + two-axis state graph) on **Turn 1** of the warm bounded-rotation Puppeteer session (since most harnesses carry image blocks in user turns rather than system prompts), and send **delta-only** payloads (current posture/overlays/expression + session/Brain digest) on **Turns 2..20** so Turn 1 stays in the provider's prompt cache.
- Provide automatic **text-only graceful degradation** (prose + state graph without images) for harnesses or `small`-tier models that do not support vision inputs.

### Two-Axis State Engine (Overlay vs Posture)
1. **Expression channel** (independent): `id` + thumbnail + concise prose.
2. **Overlay / worn states (`overlay`)**: parallel bitset of non-blocking states (e.g., wearing headset, glasses, holding small prop) that compose freely with active postures.
3. **Posture / occupied states (`posture`)**: mutually exclusive FSM nodes (e.g., playing guitar, sleeping, phone typing, laptop work) with explicit `enter`, `loop`, `exit`, and allowed transition edges (`transitions`), plus optional `allowed_postures` constraints on one-shot gestures.
4. **Staged rollout**:
   - **Stage 1**: Parallel overlays use already-independent channels (prop sockets via `props[].lifecycle`, expressions, gaze/head attach), while body clips run on the exclusive Posture FSM.
   - **Stage 2**: Add bone-group masks (head / left hand / right hand / upper body / full body) and Three.js `AdditiveAnimationBlendMode` / masked multi-layer `AnimationMixer` blending for simultaneous composite body animations.

### Compatibility Exception for Legacy Phone MCP Tools
- Replacing legacy hardcoded phone MCP tools (such as `phone_putdown` and sibling phone-specific tools) with the unified Control Sheet / state-graph model will remove/supersede those MCP tools.
- Per explicit owner directive during design discussion (2026-11-29), this rework carries a **one-time owner-approved compatibility exception** treating the legacy phone MCP tool removal as T1-exempt (no minor-bump lockout required for this migration), to be recorded explicitly in the downstream implementation ticket's `## Decisions` section alongside safe error/fallback handling for older callers.

## Outcome Ledger

### Verified Findings
- `companion_director.go:697-707` already runs the Puppeteer in a warm bounded-rotation pool (`MaxTurns: 20`, `IdleTTL: 5m`) with no `SystemPrompt`.
- `companion_director.go:748-755` hardcodes expression, gesture, and prop ID lists; expressions and props have no descriptions in the prompt.
- `wsagent/backend.go:195-215` and all four adapters (`claude`, `codex`, `agy`, `pi-rpc`) currently accept text-only `Send(text string)`.
- `VrmExpressionController` (`dashboard-companion-vrm-expr.js`) is already independent from body clips; body playback (`dashboard-companion-vrm-avatar.js`, `dashboard-companion-vrm-clip.js`) is single-slot exclusive with no bone masks or additive layers.
- `companion_pack_clips.go:390-467` already defines and validates a reserved `props[].lifecycle{equip, unequip, enter, exit, using[]}` schema with no runtime consumer yet.
- `CharacteristicSheet` (`companion_characteristic_sheet.go:32`) already names the persona text sheet; the visual sheet requires a distinct identifier (`ControlSheet`).

### Confirmed Decisions
- **(1843)=a (Contact Sheet Turn-1 cached prefix + text fallback)**: Bake auto-generated Contact Sheet PNGs (expression grid + body clip grid with cell ID labels), attach them on Turn 1 of the warm bounded-rotation Puppeteer session, send delta-only payloads on Turns 2..20, and degrade gracefully to text prose + state graph on vision-incapable harnesses/models.
- **(1844)=a (Staged two-axis state engine)**: Stage 1 models prop sockets, expressions, and gaze as parallel Overlay states and body clips as an exclusive Posture FSM (`enter`/`loop`/`exit`/transitions); Stage 2 adds bone-mask and Three.js additive/masked multi-layer mixer blending.
- **One-time MCP compatibility exception (owner directive 2026-11-29)**: Removing legacy phone-specific MCP tools (e.g., `phone_putdown`) during the Puppeteer Control Sheet rework is approved by the owner as a one-time T1 exception for this rework only.

### Proposals
- Expose `cache_read_input_tokens` / `cachedInputTokens` / `CacheRead` metrics from `ephemeral_pool.go` to measure real cache hit rate against the 5-minute provider cache TTL and `IdleTTL`.
- Add a Control Rig Studio offscreen single-frame snapshotter and Contact Sheet baker with deterministic framing presets (face close-up for expressions, 3/4 bust/full-body for clips).
- Keep a clean non-crashing deprecation error or no-op shim for removed legacy phone MCP tools if trivial under the owner's one-time exception.

### Open Questions
- Exact JSON schema for `ControlSheet` (`states[]`, `overlays[]`, `transitions[]`, `allowed_postures`) inside `ws-companion-vrm/v1` and how built-in default packs ship pre-baked contact sheets vs baking on import/edit.
- Per-harness multimodal `Send` wire verification across `claude` (stream-json content array), `codex` (app-server `turn/start` image item), `agy` (ACP image content block), and `pi-rpc` (image attachment support), plus verifying which `small`-tier models support vision per harness.
- Optimal contact-sheet tile resolution and grid cap (e.g., 4x4 at 256px = 1024x1024 vs 192px tiles) balancing visual legibility against Turn-1 cache-write token cost when idle gaps exceed 5 minutes.
- Whether Puppeteer `IdleTTL` and `MaxTurns` should be tuned to maximize cache hit ratio during active coding bursts.

### Rejected Alternatives
- **Per-asset individual image attachments (e.g., 20+ separate image blocks on Turn 1)**: Rejected in favor of Contact Sheet grids (`(1843)=a`) to minimize block count, adapter friction, and token overhead.
- **Text-only Phase 1 without designing the Contact Sheet pipeline**: Rejected (`(1843)=a`) in favor of designing the Contact Sheet Turn-1 pipeline with automatic text-only fallback from the start.
- **Building full bone-mask additive multi-layer VRM mixer in Stage 1**: Deferred to Stage 2 (`(1844)=a`) because independent prop sockets, expressions, and gaze already deliver core worn+occupied scenarios in Stage 1 without blocking on mixer refactors.
