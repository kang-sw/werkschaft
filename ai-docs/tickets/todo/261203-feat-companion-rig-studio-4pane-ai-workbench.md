---
title: "4패널 AI 주도 Rig Studio 워크벤치 개편 (v2 단일화 · 애셋 덱 · State Machine 통합 · <ws:act> 연동)"
created: 2026-12-03
blocked-by:
  - 261203-feat-ws-act-generic-chat-action-tag
related:
  - 261201-feat-ws-companion-rig-studio-v2-coauthor
  - 261201-epic-ws-companion-clip-v2-animation-system
---

## Summary

Reorganize Companion Rig Studio into a cohesive **4-pane AI-driven workbench** (`Left AI Asset Deck` · `Center 3D Viewport + Gizmo + Live PiP` · `Bottom Context Timeline / Calibration / Event Simulator & State Machine Drawer` · `Right Embedded Studio Agent Chat`), retiring legacy v1 `.clip.json` manual editing UI in favor of a single `clip/v2` authoring workflow, adding in-studio pack lifecycle actions (`.vrm` drag-and-drop import, fork, activate, `.zip` export) and `state-machine.js` editing with a direct deeplink from the main dashboard companion, and wiring Rig Studio's `#studioChat` host adapter to consume the generic `<ws:act name="studio.*">` action bridge from `261203-feat-ws-act-generic-chat-action-tag`.

Reference mockup (committed on `develop @ 226edb58d`): `ai-docs/assets/mockups/261203/rig-studio-4pane-workbench/index.html`.

## Background

Rig Studio v2 (`261201-feat-ws-companion-rig-studio-v2-coauthor`) delivered the `clip/v2` evaluator, 3D gizmos, Event Simulator 3D playback, and embedded co-author chat, but still exposed legacy v1 `.clip.json` controls alongside `clip/v2`, scattered pack lifecycle actions outside the workbench, and left users unsure where `state-machine.js` should be tuned or how the studio agent should point users directly at clips, frames, bones, and simulator states without bloating shared conversation chrome. Across owner design rounds `(1933)`–`(1952)` and the confirmed interactive 4-pane mockup (`(1947)=ok`), the complete target workflow and architecture are now settled.

## Decisions

- **(1933)=b (Owner, policy):** Reorganize the Rig Studio editor workflow end-to-end as a clean structural overhaul (retiring obsolete UI paths rather than layering patchwork).
- **(1934)=a (Owner, policy):** Retire the legacy v1 `.clip.json` manual editor UI from Rig Studio and standardize on `clip/v2` (`.clip2.json`) as the sole interactive authoring surface.
- **(1946)=a (Owner, policy):** When converting an existing v1 clip (e.g., `old_wave.clip.json`) to `clip/v2`, preserve the original v1 file on disk as a **T0 non-destructive backup** (e.g., moving/keeping backup alongside or under a safe backup path without deleting user data; runtime/editor loads `clip/v2` as authoritative).
- **(1935)=a (Owner, policy):** Adopt the **4-pane AI-driven workbench** where the Studio Agent owns authoring/generating cues and scripts while the human focuses on visual verification, 3D gizmo fine-tuning, timeline scrubbing, calibration, and simulation:
  1. **Left Pane (AI Asset Deck):** Pack switcher + lifecycle actions, clip catalog (`clip/v2` + convert badges for legacy v1), State Machine entry, and reserved future slots.
  2. **Center Pane (3D Viewport):** Real-time VRM 0.x/1.0 stage, 3D IK/FK gizmos, camera presets, and compact Live Stage PiP preview.
  3. **Bottom Context Drawer:** Switchable tabs for **Timeline & Cue Inspector** (`clip/v2` scrubbing & numeric fine-tuning), **Calibration** (VRM rest/anchor/prop alignment), and **Event Simulator & State Machine** (`state-machine.js` rules + live 3D event playback).
  4. **Right Pane (Embedded Studio Chat):** Reused shared `/s/<reply_id>?frame=1&compact=1&studio=1` conversation pane communicating with the Studio host via `wsCompanionCompact` and the generic `wsHostAction` (`<ws:act>`) bridge.
- **(1936)=b (Owner, policy):** Include the in-studio pack lifecycle inside Rig Studio: `.vrm` drag-and-drop import into a new/draft pack, stock pack fork, set active companion pack, and `.zip` export modal.
- **(1937)=a (Owner, policy):** Reserve clean UI slots (non-intrusive placeholders/entry points) in the Asset Deck / toolbar for upcoming roadmap items (`.vrma -> clip/v2` importer and Puppeteer Control Sheet — explicitly distinct from `state-machine.js` reactive event behavior).
- **(1951)=a (Owner, policy):** Integrate `state-machine.js` inspection/tuning into Rig Studio's bottom Event Simulator / State Machine tab (live 3D preview + agent co-authoring) AND add a quick deeplink button/entry from the main dashboard companion widget/menu straight to Rig Studio's State Machine tab (e.g., `#tab=sm` or `?tab=sm`).
- **(1950)=a & (1952)=ok (Owner, policy & check):** Keep shared conversation chrome 100% free of Rig Studio logic; consume the generic `wsHostAction` (`<ws:act>`) `postMessage` bridge from `261203-feat-ws-act-generic-chat-action-tag` inside `workspace.ts`, supporting allowlisted read/UI-navigation actions (`studio.clip.focus`, `studio.bone.select`, `studio.tab.open`, `studio.sm.focus`, `studio.export.open`).
- **(1947)=ok (Owner, check):** Confirmed the 4-pane interactive mockup (`develop:ai-docs/assets/mockups/261203/rig-studio-4pane-workbench/index.html`) as the target UX layout and workflow feel.
- **Compatibility tier (T0 — transparent):** No breaking changes to `/mcp` hello, existing MCP tool signatures, or existing companion packs; v1 `.clip.json` backups remain intact on disk and existing v1 packs continue to load/convert non-destructively.

## Constraints

- **Depends on `261203-feat-ws-act-generic-chat-action-tag`:** Rig Studio consumes `wsHostAction` messages sent by the generic `<ws:act>` bridge; do NOT duplicate `<ws:act>` parsing or add Rig Studio code inside `wswhiteboard` or `dashboard-conv-*`.
- **Origin & source validation on `wsHostAction`:** `workspace.ts` must verify `event.origin === location.origin && event.source === frame.contentWindow` and validate every `studio.*` action name and parameter against loaded pack/clip/bone/tab state. `<ws:act>` triggers are strictly UI navigation / preview / modal-open only (never silent destructive mutations).
- **v1 backup safety (`(1946)=a`):** Converting a v1 `.clip.json` to `.clip2.json` must never delete the original v1 file; store/preserve it deterministically with unit-tested idempotency and pack-boundary path validation.
- **TypeScript + modular bundle hygiene (`ai-docs/manuals/frontend-typescript.md`, `<40,960 B` limit):** Author new frontend modules in TypeScript under `agents-plugin-tool/frontend/src/`, rebuild generated assets cleanly (`npm run verify`), keep every non-exempt source file well under `40,960 B` (never edit `.gitattributes`), and follow `ai-docs/manuals/dashboard-style.md` borderless Material tonal surface tokens.
- **Real VRM 0.x & 1.0 verification:** Verify Rig Studio viewport, gizmos, timeline, State Machine simulator, and pack lifecycle against both real VRM 0.x and VRM 1.0 assets in Playwright / Vitest, plus Go backend tests and `GOOS=windows go vet ./...`.

## Phases

### Phase 1: Backend pack lifecycle endpoints, T0 v1->v2 non-destructive backup conversion, and State Machine deeplink routing
- Audit existing Rig Studio HTTP routes and companion pack store (`internal/wsdashboard/companion_rig_studio*.go` / `internal/wscompanion/`).
- Implement/verify pack lifecycle API support for `.vrm` upload/import, stock fork, pack activation, `.zip` export, and v1->v2 conversion that preserves the original v1 `.clip.json` as a non-destructive T0 backup on disk.
- Support query/hash deep-link targeting (`?tab=sm` or `#tab=sm`, plus pack selection) so the main dashboard companion widget can jump directly into Rig Studio's State Machine tab.
- Add Go unit/handler tests covering path traversal safety, idempotent v1 backup preservation, `.vrm` validation, and `.zip` export integrity.

### Phase 2: 4-Pane AI-Driven Rig Studio Workbench UI, v1 Editor Retirement, and State Machine Integration
- Restructure Rig Studio template, CSS (`dashboard-style.md` tonal surfaces), and TypeScript modules (`agents-plugin-tool/frontend/src/lib/companion-rig-studio*`) into the confirmed 4-pane workbench matching `develop:ai-docs/assets/mockups/261203/rig-studio-4pane-workbench/index.html`:
  - Left AI Asset Deck (pack switcher, `.vrm` drop/import, fork, activate, `.zip` export modal trigger, `clip/v2` list + v1 convert badge, State Machine entry, reserved `.vrma` & Control Sheet slots).
  - Center 3D Viewport + IK/FK Gizmos + Live Stage PiP toggle.
  - Bottom Context Drawer (`Timeline`, `Calibration`, `Event Simulator & State Machine`) with retired v1 manual clip editor controls removed.
  - Right Embedded Studio Chat (`#studioChat`).
- Add the quick deeplink entry from the main dashboard companion widget/menu directly to Rig Studio's State Machine tab (`(1951)=a`).
- Update `wsi18n` locale tables for all new user-facing strings across all supported locales.

### Phase 3: Studio `<ws:act>` (`wsHostAction`) Host Adapter, Studio Prompt Update, and Full Verification
- Implement the `wsHostAction` listener in `workspace.ts` (`event.origin === location.origin && event.source === frame.contentWindow`) dispatching allowlisted `studio.*` UI actions:
  - `studio.clip.focus` (`clip`, optional `frame` / `t`)
  - `studio.bone.select` (`bone`, optional `gizmo`)
  - `studio.tab.open` (`tab`: `timeline` | `calibration` | `simulator` | `sm`, optional `event`)
  - `studio.sm.focus` (`state` / `event`)
  - `studio.export.open`
- Update the Rig Studio co-author agent system prompt/instructions so the agent naturally uses `<ws:act name="studio.*">...</ws:act>` inline links when guiding the user through clips, frames, bones, and State Machine rules.
- Rebuild frontend bundles (`npm run verify`), run Go tests (`wsdashboard`, `wsi18n`, `wscompanion`), Node/Vitest suites, `GOOS=windows go vet ./...`, and Playwright E2E tests covering the 4-pane layout, v1->v2 T0 backup conversion, pack lifecycle flows, main-dashboard -> Rig Studio State Machine deeplink, and live `<ws:act>` click -> Studio viewport/tab focus.

## Verification

- `cd agents-plugin-tool/frontend && npm run verify`
- `go test ./internal/wsdashboard/... ./internal/wsi18n/... ./internal/wscompanion/...`
- `GOOS=windows go vet ./...`
- Playwright E2E verification of 4-pane Rig Studio workbench, v1 T0 backup conversion, State Machine deeplink, and `<ws:act>` `wsHostAction` click-to-focus.
