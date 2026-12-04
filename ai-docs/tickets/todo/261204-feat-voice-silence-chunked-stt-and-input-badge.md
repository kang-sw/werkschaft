---
title: "음성 입력 정적 구간 분할 API STT 및 삭제 가능 음성 입력 배지·마커"
related:
  261125-epic-ws-voice-chat: voice chat architecture and native/API STT lineage
---

# Silence-Chunked API STT and Removable Voice-Input Badge / Marker

## Background

When using non-streaming external API STT backends (push-to-talk hold or toggle), transcription only starts after the user releases the key and uploads the entire recording at once. During longer utterances, the user receives no real-time feedback that speech is being recognized accurately until the very end.

In addition, voice-dictated messages tend to be more conversational, rambling, and prone to STT misrecognitions than keyboard-typed messages, yet current voice transcription inserts plain text into the composer with zero provenance metadata. The AI receives no signal that the message originated from speech, and the user has no lightweight way to indicate (or remove) voice origin before sending.

*(Note: the Electron Spacebar hold-to-talk scrolling bug is tracked and fixed separately as an immediate hotfix on `impl/develop/fix-voice-ptt-spacebar-scroll`.)*

## Decisions

- **Compatibility Tiers:**
  - Silence-chunked API STT & Settings → Voice config keys: **T0 transparent** (pure client-side audio segmentation reusing the existing transcribe endpoint, plus additive optional config keys with safe defaults).
  - Removable voice-input badge & `<ws:voice-input note="..."/>` envelope child tag: **T1 display-degraded** (verified against `wsinbox/user_message.go`: the existing `<ws:user>` opening-tag parser strictly matches `<ws:user at="...">`, so adding an attribute on `<ws:user>` would be a T3 boundary; an optional child tag inside the body is preserved verbatim by older envelope parsers and only displays raw in older UIs without corrupting or blocking delivery).
- **(2271)=a — Silence-chunked API STT enabled by default with Settings → Voice controls:**
  - Enable client-side silence-based chunking by default for all non-streaming API STT backends (default silence threshold: `500ms` after detected speech; guard with minimum speech duration and maximum chunk duration, e.g., ~25s, so continuous speech without pauses still flushes safely).
  - Short utterances with no internal silence pause flush once on key release, keeping API call count and cost identical to today.
  - Expose an ON/OFF toggle and silence threshold (ms) setting under Settings → Voice across the config registry, manifests, settings UI, and all 11 locale tables (`ai-docs/manuals/config-settings-ui.md`).
  - **Technical architecture:** Continuous PCM capture (AudioWorklet with safe ScriptProcessor/fallback where needed) writing independently encoded WAV chunks on silence boundaries, dispatched through a bounded sequential upload queue, aggregating settled chunk transcripts into `setPartial()` as a cumulative live preview while keeping the composer locked until release flush; flush any remaining tail on release, retain failed chunks for retry without duplicating already-settled chunks, and cancel all queued/in-flight requests cleanly on cancel/teardown.
  - *Rejected:* MediaRecorder stop/restart per silence (container boundary gaps and separate analysis path); cumulative-prefix re-uploads (redundant bandwidth/cost and replacement flicker); disabled-by-default opt-in; hiding controls from Settings.
- **(2272)=a — Dashboard/Whiteboard shared composer voice-input badge with self-describing `<ws:voice-input note="..."/>`:**
  - Apply end-to-end across the shared dashboard/whiteboard composer (`#cchips`), IndexedDB draft persistence, inbox HTTP submission, `wsinbox` `<ws:user>` serialization/parsing, and conversation bubble rendering. Companion messenger is out of scope (deferred until it has a chip strip).
  - **Self-describing inline tag (zero workflow-manual prompt bloat):** Serialize a self-describing child element at the top of the `<ws:user>` body whenever voice origin is active:
    `<ws:voice-input note="Voice-transcribed input; account for possible STT misrecognition, rambling phrasing, and disfluencies."/>`
    Because the tag carries its own concise AI-facing `note` attribute directly on voice-originated turns, do NOT add voice-input instructions to the workflow manual or base system prompt.
  - **Visual design (Owner directive):** Render as a compact **red circular microphone badge** (red circular fill with crisp microphone glyph).
    - In the composer (`#cchips`), automatically attach the red circular mic badge at the start of the chip strip whenever voice transcription (API STT or native OS STT) commits text into the draft, with a remove (`×`) affordance so the user can strip it before sending.
    - Persist the voice-origin flag in IndexedDB drafts and clear it on send. If the user removes the badge, do not re-attach it automatically unless a subsequent voice transcription commits into the draft.
    - In the conversation message bubble, parse and strip `<ws:voice-input .../>` in `parseUserContent` / inbox view rendering so raw XML never leaks into rendered chat text, and render the matching compact red circular microphone badge at the start of the user bubble with a localized tooltip (e.g., `"음성 입력됨"` / `"Voice input"`).
  - *Rejected:* `<ws:user voice="true">` attribute (breaks strict `<ws:user at="...">` regex -> T3 boundary); adding static voice instructions to workflow manual; verbose text pill instead of red circular mic badge; simultaneous Companion messenger integration.

## Constraints

- Follow all applicable Implementation Conventions manuals:
  - `ai-docs/manuals/shipped-surface-boundary.md` (English AI-facing `note` attribute, downstream-neutral wording)
  - `ai-docs/manuals/release-compatibility.md` (preserve T1 for `<ws:voice-input .../>` and T0 for config/STT chunking)
  - `ai-docs/manuals/config-settings-ui.md` (keep `config_registry.go`, config manifests, dashboard settings UI, and all 11 `wsi18n` locale tables synchronized)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal tokens, dark & light contrast for red circular mic badge)
  - `ai-docs/manuals/performance.md` (zero unnecessary disk I/O; bounded in-memory PCM/queue buffers)
  - `ai-docs/manuals/testing.md` (deterministic tests, no real-time flaky sleeps)
- Keep existing native OS STT partial/final behavior and single-shot API STT fallback intact when silence chunking is turned off.
- Ensure raw `<ws:voice-input .../>` XML never appears in user bubbles or breaks existing envelope tests (`inbox_routes_test.go`, `wsinbox` tests).

## Phases

### Phase 1: Removable Voice-Input Badge and Self-Describing `<ws:voice-input>` Envelope Pipeline

Implement end-to-end voice-input provenance across the shared dashboard/whiteboard composer, draft storage, inbox HTTP/envelope pipeline, and conversation bubble renderer:

- Add explicit `voiceInput` (boolean) composer state in the dashboard composer (`dashboard-composer.js`), persisted in IndexedDB drafts (`dashboard-drafts.js`), cleared on send (`dashboard-composer-delivery.js`), and auto-enabled when voice transcription commits into the composer (`dashboard-voice-ptt.js` / `dashboard-voice.js`).
- Render the compact **red circular microphone badge** with remove (`×`) control at the start of `#cchips` (with delegated removal in `dashboard-actions.js` and localized aria-label/tooltip across all 11 `wsi18n` locale tables).
- Extend the dashboard inbox POST payload (`inbox_routes.go`) and `wsinbox` `Entry` serialization/parsing (`wsinbox/inbox.go`, `user_message.go`, and dedicated helper) to emit and parse `<ws:voice-input note="Voice-transcribed input; account for possible STT misrecognition, rambling phrasing, and disfluencies."/>` as an optional child tag inside `<ws:user>` without modifying the `<ws:user at="...">` opening-tag grammar.
- Strip `<ws:voice-input .../>` in conversation view parsing (`pageview_inbox.go`) and render the matching compact red circular microphone badge at the start of the user message bubble (with localized tooltip, dark & light mode contrast).
- Add Go unit/route tests (`wsinbox`, `wsdashboard/inbox_routes_test.go`, `wsi18n`) and frontend unit tests verifying badge attach/remove/draft-restore, clean XML stripping, and compatibility parsing.

### Phase 2: Silence-Chunked Continuous PCM API STT and Settings → Voice Controls

Implement client-side silence-segmented real-time API STT for non-streaming external API backends, hooking final commit cleanly into Phase 1's voice-input badge state:

- Add additive T0 voice settings (e.g., silence-chunking enabled boolean default `true`, silence threshold ms default `500` with sane clamped bounds) in `config_registry.go`, config manifests, dashboard Settings → Voice UI, and all 11 `wsi18n` locale tables.
- Implement continuous PCM capture with RMS/energy VAD silence detection (`>= configured silence_ms` following speech, with min-speech guard and max-chunk duration ceiling) producing independently encoded WAV chunks using the existing WAV encoder while capture remains uninterrupted.
- Dispatch sealed WAV chunks through a bounded sequential upload queue to the existing transcribe endpoint, passing cumulative settled transcript text into `setPartial()` for live preview while keeping the composer locked until release.
- On release, flush any remaining speech tail (guarding against duplicate extraction on simultaneous silence/release boundary) and commit the final combined transcript once, triggering Phase 1's voice-input badge attachment.
- Handle failure and cancellation cleanly: retain failed chunks for retry without retranscribing or duplicating settled chunks; abort/discard queued and in-flight uploads on explicit Escape cancel or session teardown.
- When silence chunking is disabled in Settings → Voice, preserve single-shot upload behavior cleanly.
- Add deterministic frontend unit tests (synthetic PCM/RMS frames, silence boundary sealing, sequential queue ordering, tail flush, failed-chunk retry, cancel cleanup, toggle off) and Go config/i18n/settings tests.
