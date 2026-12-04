---
title: "음성 입력 정적 구간 분할 API STT 및 삭제 가능 음성 입력 배지·마커"
related:
  261125-epic-ws-voice-chat: voice chat architecture and native/API STT lineage
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 59963e472b9b015d
sage-review-completeness-reviewed: 59963e472b9b015d
---

# Silence-Chunked API STT and Removable Voice-Input Badge / Marker

## Background

When using external API STT HTTP-upload backends (push-to-talk hold or toggle, including OpenAI response-SSE models that only stream response tokens after upload), transcription only starts after the user releases the key and uploads the entire recording at once. During longer utterances, the user receives no real-time feedback that speech is being recognized accurately until the very end.

In addition, voice-dictated messages tend to be more conversational, rambling, and prone to STT misrecognitions than keyboard-typed messages, yet current voice transcription inserts plain text into the composer with zero provenance metadata. The AI receives no signal that the message originated from speech, and the user has no lightweight way to indicate (or remove) voice origin before sending.

*(Note: the Electron Spacebar hold-to-talk scrolling bug is tracked separately on branch `impl/develop/fix-voice-ptt-spacebar-scroll` at `ed072fbfc`.)*

## Decisions

- **Compatibility Tiers:**
  - Silence-chunked API STT & Settings → Voice config keys: **T0 transparent** (pure client-side audio segmentation reusing the existing `/api/voice/transcribe` endpoint, plus additive optional global `dashboard.voice_*` config keys with safe defaults preserved by older config readers/writers).
  - Removable voice-input badge & `<ws:voice-input note="..."/>` envelope child tag: **T1 display-degraded** (directional verdict):
    - *Forward (old data -> new binary):* absent `Entry.VoiceInput` defaults to `false`; existing `<ws:user>` envelopes without `<ws:voice-input .../>` parse and render unchanged (**T0**).
    - *Backward (new `<ws:user>` envelope -> old binary):* `userOpen` (`agents-plugin-tool/internal/wsinbox/user_message.go#L12`, `#L137-L159`) strictly matches `<ws:user at="...">` (so adding an attribute on `<ws:user>` would be a T3 boundary); emitting `<ws:voice-input note="..."/>` as an optional leading child line inside the body preserves envelope parsing verbatim in older binaries, and older `parseUserContent` (`agents-plugin-tool/internal/wsdashboard/pageview_inbox.go#L1096-L1109`) renders the tag as HTML-escaped plain text without corrupting delivery or mutating stored data (**T1**).
    - *Backward (new held `Entry` JSON -> old binary):* `json.Unmarshal` (`agents-plugin-tool/internal/wsinbox/inbox_store.go#L175`) ignores unknown `voiceInput` on read and `Drain` renames files without rewriting JSON (**T0** on read/drain). `SteerWithAdmission` (`agents-plugin-tool/internal/wsinbox/inbox_store.go#L259-L283`) decodes and re-encodes the fixed `Entry` struct, so only on a downgrade where an older binary steers an already-held voice entry before drain would `voiceInput` be dropped from that held entry (the same downgrade-only transient held-entry behavior as `Entry.User` at `inbox.go#L169` and `Entry.WhiteboardFirst` at `inbox.go#L211`).
- **(2271)=a — Silence-chunked API STT enabled by default with Settings → Voice controls:**
  - Enable client-side silence-based chunking by default for all external API STT HTTP-upload backends (refined by `(2281)=a` to include OpenAI response-SSE `Streaming: true` models; default silence threshold: `500ms` after detected speech; guard with minimum speech duration and maximum chunk duration, e.g., ~25s, so continuous speech without pauses still flushes safely).
  - Short utterances with no internal silence pause flush once on key release, keeping API call count and cost identical to today.
  - Expose an ON/OFF toggle and silence threshold (ms) setting under Settings → Voice using the existing `dashboard.voice_*` naming in `agents-plugin-wsflow/dashboard-config-manifest.json` (ingested by `agents-plugin-tool/internal/mcp/config_manifest.go`), `dashboard-settings-catalog.json`, `dashboard-settings-voice.js`, and all 11 locale tables (`ai-docs/manuals/config-settings-ui.md`).
  - **Technical architecture:** Continuous PCM capture (AudioWorklet with safe ScriptProcessor/fallback where needed) writing independently encoded WAV chunks on silence boundaries, dispatched through a bounded sequential upload queue, aggregating settled chunk transcripts into `setPartial()` as a cumulative live preview while keeping the composer locked until release flush; flush any remaining tail on release, retain failed chunks for retry without duplicating already-settled chunks, and cancel all queued/in-flight requests cleanly on cancel/teardown.
  - *Rejected:* MediaRecorder stop/restart per silence (container boundary gaps and separate analysis path); cumulative-prefix re-uploads (redundant bandwidth/cost and replacement flicker); disabled-by-default opt-in; hiding controls from Settings.
- **(2281)=a — Chunking scope covers all `kind: "external"` HTTP-upload backends including OpenAI response-SSE models:**
  - Apply silence chunking to **all `kind: "external"` HTTP-upload backends** (`agents-plugin-tool/internal/wsdashboard/voice_routes.go#L149-L177`), including OpenAI Platform response-SSE `Streaming: true` models (`gpt-transcribe`, `gpt-4o-transcribe`, `gpt-4o-mini-transcribe`, `gpt-4o-transcribe-diarize`, `voice_routes.go#L155-L158`, `#L739-L777`).
  - Compose each chunk's response-SSE `partialCb` delta (`dashboard-voice.js#L269-L273`) onto the cumulative settled prefix so chunk `N` previews incrementally without overwriting chunks `0..N-1`. Short utterances with no internal silence pause still upload once on release.
  - *Rejected:* Gating silence chunking strictly on `Streaming: false` models only (excludes OpenAI's default upload-on-release models despite identical long-utterance latency).
- **(2286) — Bounded sequential upload queue backpressure and retry ordering (technical):**
  - Assign each sealed WAV chunk a monotonic sequence index and upload strictly head-of-line (one in-flight request at a time). On chunk upload failure, pause advancing past the failed chunk and retain it plus any subsequently sealed chunks in memory in sequence order so retry resumes from the earliest failed chunk without duplicating settled transcripts or reordering output.
  - Enforce a bounded in-memory queue cap (max 16 pending chunks or 16 MiB total pending audio; never write audio to disk per `261125-epic-ws-voice-chat`). On queue saturation while capture is active, stop new capture cleanly, retain all settled transcripts and queued chunks, and surface an inline status notice rather than silently dropping speech.
  - *Rejected:* Silently dropping oldest or newest audio chunks on saturation (invisible speech loss); concurrent out-of-order uploads (transcript reordering/duplication on partial failure); unbounded in-memory queuing (memory growth on stalled network).
- **(2287) — Exact Settings → Voice keys, clamp bounds, portability registration, and capabilities delivery (technical):**
  - Pin the two additive T0 global keys under `agents-plugin-wsflow/dashboard-config-manifest.json` (`default_scope: "global"`, `surface: "voice"`, `subgroup: "voice-main"` in `dashboard-settings-catalog.json`): `dashboard.voice_silence_chunking` (boolean, default `true`) and `dashboard.voice_silence_threshold_ms` (integer, default `500`, clamped to `200..3000`).
  - Deliver both settings to `dashboard-voice.js` via `GET /api/voice/capabilities` (`voiceCapabilitiesResponse` and `readVoiceSettings` in `agents-plugin-tool/internal/wsdashboard/voice_routes.go#L74-L93`, `#L253-L276`, normalized in `dashboard-voice.js#L460-L591` with client-side defaults when absent), register both keys in `wsconfigservice/transfer_portability.go` (`mcp/config_transfer_audit_test.go#L104-L109`), and update `mcp/dashboard_settings_ui_catalog_test.go`.
  - *Rejected:* Unpinned `e.g.` key names or a separate settings HTTP endpoint (duplicates `/api/voice/capabilities` and fails transfer-portability/catalog tests).
- **(2272)=a — Shared `#cchips` composer voice-input badge with self-describing `<ws:voice-input note="..."/>`:**
  - Apply end-to-end across every shared `#cchips` composer (dashboard, whiteboard, and live compact Brain iframe per `(2288)`), IndexedDB draft persistence, inbox HTTP submission, `wsinbox` `<ws:user>` serialization/parsing, and conversation bubble rendering. Only the retiring legacy host-DOM `.ws-cm-composer` (`261204-refactor-retire-legacy-companion-phone-mode`) is out of scope.
  - **Self-describing inline tag (zero workflow-manual prompt bloat):** Serialize a self-describing child element at the top of the `<ws:user>` body whenever voice origin is active:
    `<ws:voice-input note="Voice-transcribed input; account for possible STT misrecognition, rambling phrasing, and disfluencies."/>`
    Because the tag carries its own concise AI-facing `note` attribute directly on voice-originated turns, do NOT add voice-input instructions to the workflow manual or base system prompt.
  - **Visual design (Owner directive):** Render as a compact **red circular microphone badge** (red circular fill with crisp microphone glyph).
    - In the composer (`#cchips`), automatically attach the red circular mic badge at the start of the chip strip whenever voice transcription (API STT or native OS STT) commits text into the draft, with a remove (`×`) affordance so the user can strip it before sending.
    - Persist the voice-origin flag in IndexedDB drafts and clear it on send. If the user removes the badge, do not re-attach it automatically unless a subsequent voice transcription commits into the draft.
    - In the conversation message bubble, parse and strip `<ws:voice-input .../>` in `parseUserContent` / inbox view rendering so raw XML never leaks into rendered chat text, and render the matching compact red circular microphone badge at the start of the user bubble with a localized tooltip (e.g., `"음성 입력됨"` / `"Voice input"`).
  - *Rejected:* `<ws:user voice="true">` attribute (breaks strict `<ws:user at="...">` regex -> T3 boundary); adding static voice instructions to workflow manual; verbose text pill instead of red circular mic badge; integrating the retiring legacy host-DOM `.ws-cm-composer`.
- **(2288) — Live compact Brain iframe inherits `#cchips` voice-input badge naturally (announced/technical):**
  - Let the live compact Brain iframe (`/s/<rid>?frame=1&compact=1`, which runs the shared `dashboard.tmpl` / `dashboard-composer.js` / `dashboard-voice.js` and already renders `#cchips` at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.css#L141`) inherit the shared `#cchips` red circular mic badge and `<ws:voice-input>` marker naturally; keep only the retiring legacy host-DOM `.ws-cm-composer` (`261204-refactor-retire-legacy-companion-phone-mode`) out of scope.
  - *Rejected:* Explicitly suppressing the badge and `<ws:voice-input>` behind a `!compact` guard (unnecessary branching and inconsistent `#cchips` UX).
- **(2289) — Partial-failure and queue-saturation user-facing retry/commit UX contract (technical):**
  - Keep settled transcripts visible in `liveSpan` during error and saturation states (do not clear `liveSpan` in `showError()` at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-ptt.js#L279-L300`, `#L410-L414` when settled chunks exist).
  - On chunk upload failure when `>= 1` chunk has already settled, present three localized actions: **Resend** (retry head-of-line from the earliest failed chunk), **Keep settled** (commit already-settled transcripts into the composer with the voice-input badge and discard only the failed/untranscribed tail), and **Dismiss** (discard the entire utterance including settled text). When zero chunks have settled, retain the existing **Resend** / **Dismiss** actions.
  - On queue saturation (`(2286)`) while uploads are still in flight (no failure yet), stop new microphone capture cleanly (`createController` in `dashboard-voice.js#L663-L693`), display an inline localized saturation notice, and auto-commit the combined transcript once the remaining queued uploads finish draining (falling back to the partial-failure banner above if any queued chunk fails).
  - *Rejected:* Keeping only `Resend` and `Dismiss` (loses settled speech on late chunk errors); holding in a manual error/review state on saturation even when all queued uploads succeed.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- Follow all applicable Implementation Conventions manuals:
  - `ai-docs/manuals/shipped-surface-boundary.md` (English AI-facing `note` attribute, downstream-neutral wording)
  - `ai-docs/manuals/release-compatibility.md` (preserve T1 for `<ws:voice-input .../>` and T0 for config/STT chunking)
  - `ai-docs/manuals/config-settings-ui.md` (keep the canonical dashboard manifest, registry ingestion, settings catalog/UI, and all 11 `wsi18n` locale tables synchronized; existing declarations: `agents-plugin-wsflow/dashboard-config-manifest.json#L329-L373`, `agents-plugin-tool/internal/mcp/config_manifest.go`)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal tokens, dark & light contrast for red circular mic badge)
  - `ai-docs/manuals/performance.md` (zero unnecessary disk I/O; bounded in-memory PCM/queue buffers)
  - `ai-docs/manuals/testing.md` (deterministic tests, no real-time flaky sleeps)
- Keep existing native OS STT partial/final behavior and single-shot API STT fallback intact when silence chunking is turned off.
- Ensure raw `<ws:voice-input .../>` XML never appears in user bubbles or breaks existing envelope tests (`inbox_routes_test.go`, `wsinbox` tests).

## Prior Decisions

- 697c95084 (2026-11-15, commit): "Build the envelope only in Entry.Text so MCP drains, Pi, Claude and hosted delivery share one serializer without double wrapping" — bearing: constrains
- 261115-feat-ws-dashboard-external-stt-voice-typing (2026-11-25, commit 0a9619f25): "daemon external STT streaming/batch routes (/api/voice/capabilities, /api/voice/transcribe)" — bearing: supports
- 3a7ba5b64 (2026-11-29, commit): "placing dashboard-settings-voice-model.js immediately before dashboard-settings-voice.js." — bearing: constrains
- 4fd1098fb (2026-11-29, commit): "extends spacebar push-to-talk voice input to all shared dashboard input fields (note reply, companion messenger, etc.)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsinbox/inbox.go; agents-plugin-tool/internal/wsdashboard/inbox_routes.go; dashboard composer/voice assets; agents-plugin-wsflow/dashboard-config-manifest.json |
| scope.surface | cross-module | Exported wsinbox.Entry and serialized inbox envelope feed dashboard and delivery hosts; config manifest feeds MCP and settings |
| scope.new_public_symbol | yes | Exported `wsinbox.Entry.VoiceInput` field and leading `<ws:voice-input>` parsing/stripping helper |
| scope.new_type_contract | yes | Optional `voiceInput` HTTP/draft/held-restore state and `<ws:voice-input note="..."/>` envelope child; additive `dashboard.voice_*` settings declarations |
| scope.test_surface | existing | agents-plugin-tool/internal/wsinbox/user_message_test.go; agents-plugin-tool/internal/wsdashboard/inbox_routes_test.go; frontend-voice.test.js; agents-plugin-tool/internal/wsi18n/i18n_test.go |
| complexity.reuse_points | confirmed | Entry.Text and ParseUserMessages in user_message.go; parseUserContent in pageview_inbox.go; encodeWavPCM16 and setPartial integration in dashboard-voice.js |
| complexity.side_effect_risk | high | Default-on chunking changes paid upload cadence and holds microphone, queue and cancellation state across release |
| risk.correctness | high | Silence/release race, ordered retries and final commit must avoid lost or duplicated speech |
| risk.fit | moderate | Shared composer, draft/outbox, native voice and settings need consistent provenance and lifecycle hooks |
| risk.test | high | Deterministic audio/queue coverage must also verify browser capture teardown and native/single-shot regressions |
| risk.security_or_contract | high | New stored Entry metadata and AI-facing tag require old-writer retention and delimiter/markup compatibility checks |

## Phases

### Phase 1: Removable Voice-Input Badge and Self-Describing `<ws:voice-input>` Envelope Pipeline

Implement end-to-end voice-input provenance across the shared `#cchips` composer (dashboard, whiteboard, and live compact Brain iframe per `(2288)`; excluding only the retiring legacy `.ws-cm-composer`), draft storage, inbox HTTP/envelope pipeline, and conversation bubble renderer:

- Add explicit `voiceInput` (boolean) composer state in the dashboard composer (`dashboard-composer.js`), persisted in IndexedDB drafts (`dashboard-drafts.js`), cleared on send (`dashboard-composer-delivery.js`), restored on held-message cancel/interrupt (`dashboard-composer-restore.js#L50`, OR-merging `voiceInput` across multi-message interrupt restore and clearing it on command restore), and auto-enabled exclusively in `attachComposer`'s `onFinal` hook (`dashboard-voice.js#L864-L867`) rather than globally in `dashboard-voice-ptt.js:commitFinal` (which is shared with non-composer `dashboard-voice-field.js` inputs per `4fd1098fb`).
- Render the compact **red circular microphone badge** with remove (`×`) control at the start of `#cchips` (with delegated removal in `dashboard-actions.js` and localized aria-label/tooltip across all 11 `wsi18n` locale tables).
- Extend the dashboard inbox POST payload (`inbox_routes.go`, `messageRequest` and `heldAnswer`), `wsinbox.Entry` (`VoiceInput bool \`json:"voiceInput,omitempty"\`` in `wsinbox/inbox.go`), `Normalize` (`agents-plugin-tool/internal/wsinbox/normalize.go#L55-L65` must copy `VoiceInput`), and `Entry.Text()` / dedicated voice-input helper (`wsinbox/user_message.go`) to emit and parse `<ws:voice-input note="Voice-transcribed input; account for possible STT misrecognition, rambling phrasing, and disfluencies."/>` as a strictly leading child line at the top of the `<ws:user>` body without modifying the `<ws:user at="...">` opening-tag grammar or stripping mid-body prose.
- Strip leading `<ws:voice-input .../>` at the start of `parseUserContent` (`pageview_inbox.go#L1096`, before leading-anchored `ParseAnswerBlock`, `ParseMentions`, `ParseCloseRequests`, and `ParseWebElements`), propagate `VoiceInput` onto `HeldView` (`pageview_inbox.go#L1154`) for undrained bubbles, and render the matching compact red circular microphone badge as a real child element at the start of `.bub` across all three user-bubble render sites (`{{define "held"}}` in `dashboard.tmpl#L443`, `{{define "userentry"}}` in `dashboard.tmpl#L486`, and optimistic `outboxBubble` in `dashboard-composer-outbox-bubble.js#L2-L17` — not in `.mh`, which compact mode hides at `dashboard-compact.css#L156-L158`, and not via `::before`/`::after`, avoiding collision with `261204-feat-companion-brain-popup-3phase-preset-indicators`'s `.msg.user .bub::after`) with localized tooltip and dark & light mode contrast.
- Add Go unit/route tests (`wsinbox`, `wsdashboard/inbox_routes_test.go`, `pageview` / bubble rendering tests, `wsi18n`) and frontend unit tests verifying badge attach/remove/draft-restore/cancel-restore/interrupt-OR-merge/command-clear, non-composer field isolation, clean leading XML stripping alongside answer/mention blocks, non-stripping of mid-body literal text, and T0/T1 compatibility parsing.

### Phase 2: Silence-Chunked Continuous PCM API STT and Settings → Voice Controls

Implement client-side silence-segmented real-time API STT for all `kind: "external"` HTTP-upload API STT backends (including OpenAI response-SSE `Streaming: true` models per `(2281)=a`), hooking final commit cleanly into Phase 1's voice-input badge state:

- Add the two pinned additive T0 voice settings (`(2287)`: `dashboard.voice_silence_chunking` boolean default `true`, `dashboard.voice_silence_threshold_ms` integer default `500` clamped to `200..3000`) in `agents-plugin-wsflow/dashboard-config-manifest.json` (ingested by `agents-plugin-tool/internal/mcp/config_manifest.go`), register them in `wsconfigservice/transfer_portability.go` (`mcp/config_transfer_audit_test.go#L104-L109`), expose them in `dashboard-settings-catalog.json` (`surface: "voice"`, `subgroup: "voice-main"`), `dashboard-settings-voice.js` UI, `mcp/dashboard_settings_ui_catalog_test.go`, and all 11 `wsi18n` locale tables, and deliver them to `dashboard-voice.js` through `GET /api/voice/capabilities` (`voiceCapabilitiesResponse` and `readVoiceSettings` in `agents-plugin-tool/internal/wsdashboard/voice_routes.go#L74-L93`, `#L253-L276`, normalized in `dashboard-voice.js#L460-L591` with client-side defaults when absent).
- Implement continuous PCM capture with RMS/energy VAD silence detection (`>= configured silence_ms` following speech, with min-speech guard and max-chunk duration ceiling) producing independently encoded WAV chunks using the existing WAV encoder while capture remains uninterrupted (encoder: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice.js#L47-L77`; existing capture/upload-on-stop: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice.js#L311-L394`). Author the new independent segmentation/queue logic under `agents-plugin-tool/frontend/src/` as TypeScript, inline the AudioWorklet processor via `worker-source:` (`agents-plugin-tool/frontend/build.mjs#L107`, permitted by `blob:` in `sessionPageCSP` at `page_history_routes.go#L259`), and ship a classic IIFE build registered in `frontend/build.mjs` (`pruneStale` keep-set) and `pages.go` (following `macos-word-nav-classic.mjs` / `readWithWordNav` at `pages.go#L600-L618`) so classic scripts (`dashboard-voice.js`, `frontend-voice.test.js`) load it without an `/assets/generated/*` HTTP route (`ai-docs/manuals/frontend-typescript.md`, `agents-plugin-tool/frontend/package.json`).
- Dispatch sealed WAV chunks through a bounded sequential upload queue to `/api/voice/transcribe` for all `kind: "external"` backends (`(2281)=a`), composing any per-chunk response-SSE `partialCb` delta (`dashboard-voice.js#L269-L273`) onto the cumulative settled prefix and passing the combined preview into `setPartial()` while keeping the composer locked until release (short pause-free utterances still upload once on release).
- On release, flush any remaining speech tail (guarding against duplicate extraction on simultaneous silence/release boundary) and commit the final combined transcript once, triggering Phase 1's voice-input badge attachment.
- Handle failure, backpressure, saturation UX, and cancellation cleanly per `(2286)` and `(2289)`: upload strictly head-of-line by sequence index; keep settled transcripts visible in `liveSpan` during error and saturation states; on chunk upload failure pause advancing past the failed chunk and retain failed and subsequent queued chunks in memory for ordered retry without retranscribing or duplicating settled chunks, presenting localized `Resend` / `Keep settled` (commits settled text with voice badge, drops untranscribed tail) / `Dismiss` (discards all) when `>= 1` chunk has settled (or existing `Resend` / `Dismiss` when none settled); on queue cap saturation (16 pending chunks / 16 MiB, zero disk writes) while uploads are still in flight, stop new mic capture cleanly with an inline localized saturation notice and auto-commit once queued uploads finish draining (falling back to the failure banner if any chunk fails); abort/discard queued and in-flight uploads on explicit Escape cancel or session teardown; localize all new strings across all 11 `wsi18n` locale tables.
- When silence chunking is disabled in Settings → Voice, preserve single-shot upload behavior cleanly.
- Add deterministic frontend unit tests (synthetic PCM/RMS frames, silence boundary sealing, sequential queue ordering, response-SSE prefix composition, tail flush, failed-chunk retry, `Keep settled` commit with badge, `Dismiss` full discard, saturation auto-commit on clean drain and saturation-to-failure fallback, cancel cleanup, toggle off) and Go config/transfer-portability/capabilities/i18n/settings tests.
