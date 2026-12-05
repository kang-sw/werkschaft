---
title: "회의록 작성 모드: 화자 구분 실시간 음성 입력 및 화이트보드 자동 갱신"
parent: 261125-epic-ws-voice-chat
blocked-by: 261115-feat-ws-dashboard-external-stt-voice-typing
related:
  261125-feat-ws-desktop-native-os-stt: sibling; landed the composer mic button, hold-to-talk, and voice capability surface this ticket reuses (agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-ptt.js); silence chunking is a later addition (agents-plugin-tool/frontend/src/voice-chunker/session.ts)
  261122-feat-werkschaft-tray-notifications-full-quit: prerequisite; supplies the hide-to-tray lifecycle and the Electron tray (tray-menu.cjs) this ticket's Phase 2 adds its own recording indicator to; 261122 itself ships no recording indicator, and its open Phase 4 touches the same tray code (overlap, no conflict)
  261123-bug-ws-dashboard-webview-idle-cpu: hidden-window signal and idle-CPU budget that Meeting Minutes capture is the only exemption from
  261127-refactor-split-oversized-multi-responsibility-files: covers oversized-module splitting generally; dashboard-voice.js is not explicitly listed (rg -n dashboard-voice.js ai-docs/tickets/todo/261127-refactor-split-oversized-multi-responsibility-files.md returned nothing); whichever lands first, the other rebases onto the sibling-module layout
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2c2f389ae0f4545b
sage-review-completeness-reviewed: 2c2f389ae0f4545b
completed: 2026-12-06
---

# Meeting Minutes Mode: Continuous Speaker-Diarized Voice Input and Live Whiteboard Updates

## Background

During live discussions the user wants a hosted lead session to listen
continuously, with speakers told apart, and keep notes, decisions, and action
items on the whiteboard while the meeting runs (owner decision `06=b`,
2026-11-25). Normal typed chat is unused while this runs, so the mode takes
over the composer area rather than adding separate chrome.

The 2026-12-05 owner round (`(2466)`..`(2468)`, `(2472)`, and the same-day
OpenRouter-first single-key amendment) replaced the earlier draft's separate
toggle, SSE transcript strip, per-chunk `<speak>` steering, and speaker-alias
UI with the lighter design below.

## Decisions

- **Hosted lead session only (`06=b`, 2026-11-25).** Meeting Minutes Mode runs
  inside an ordinary hosted top-level lead session, with no scribe sub-agent
  and no bypass of lead-only `whiteboard.update` authority. The entry is not
  offered on child, external, or non-lead sessions.
- **Entry and active UI (`(2468)=a`, 2026-12-05).**
  - Entry: a right-click context menu on the existing composer mic button
    offering "회의록 모드 시작" / "회의록 모드 종료", localized in all 11
    `internal/wsi18n/tables/*.json` locale tables. Today the button ignores
    non-primary presses (`dashboard-voice-ptt.js:900`, `e.button !== 0`) and
    suppresses `contextmenu` only while a primary hold is active
    (`dashboard-voice-ptt.js:912-915`). Primary click and hold-to-talk on the
    mic button (`dashboard-voice.js:663-672`, `onMicClick`) keep their current
    behavior outside a meeting.
  - Active: a compact recording overlay covers the composer input area. It
    shows the elapsed recording time (`MM:SS`), the cumulative count of
    captured utterance turns, the detected speaker count, a one-line preview
    of the latest transcript, a pause/resume button, and a Stop ("중단")
    button. Right-click on the overlay opens the same menu with "회의록 모드
    종료".
  - Exit: Stop (or the menu's 종료) seals and uploads the buffered audio,
    flushes the transcript buffer, delivers a meeting-end marker to the lead,
    and restores the normal composer.
  - *Rejected:* a dedicated persistent SSE transcript strip and a separate
    toolbar toggle (too heavy); a mic-dot-only indicator without elapsed time,
    count, and Stop.
- **STT and cross-chunk speaker diarization (`(2466)=a`, 2026-12-05).**
  - Capture reuses `frontend/src/voice-chunker/` (AudioWorklet PCM capture,
    RMS VAD silence segmenter, PCM16 WAV encoder, sequential upload queue) and
    the existing `POST /api/voice/transcribe` multipart path. Audio stays in
    memory end to end with zero temp files (`readVoiceUpload` uses
    `MultipartReader`, never `ParseMultipartForm`, at
    `voice_routes.go:462-467`). Reusing these modules and the route does not
    make Meeting Minutes a `WsVoiceInput` backend (epic decision 1). The
    meeting session composes the chunker parts in its own module and adds no
    continuous-mode semantics to `WsVoiceInput`.
  - **OpenRouter first, one key (owner directive via lead correction,
    2026-12-05, amending `(2466)=a`).** The primary diarization path is
    OpenRouter's `POST {baseURL}/audio/transcriptions`, the same multipart
    call Werkschaft already makes (`buildVoiceMultipart`,
    `voice_routes.go:721-765`). It reuses the `openrouter_voice` credential,
    or the shared `openrouter` key when `dashboard.voice_openrouter_shared_key`
    is effective, so no separate OpenAI key is needed. It targets the
    diarization-capable slugs `voiceOpenRouterDiarizeSlugs` already lists
    (`voice_openrouter_models.go:34-40`: `openai/gpt-4o-transcribe-diarize`,
    `elevenlabs/scribe-v2`, `deepgram/nova-3`), plus any slug the live
    catalog flags `diarize: true`. OpenAI Platform direct (`openai_api`,
    `gpt-4o-transcribe-diarize` registered at `voice_routes.go:210`) remains
    a peer adapter behind the same normalizer, used when configured and
    OpenRouter is not.
  - `/api/voice/transcribe` gains an opt-in diarization mode. It sends
    provider- and model-appropriate diarization parameters and normalizes
    heterogeneous speaker payloads (`segments[].speaker`,
    `utterances[].speaker`, `words[].speaker` / `speaker_label`) into one
    canonical shape: `{text, segments: [{speaker, start, end, text}]}`. If the
    upstream rejects an optional diarization parameter, the request is retried
    with plain `json`. Callers that do not opt in keep today's `{text}` JSON
    and SSE relay unchanged; today the route sends only
    `response_format=json` or `stream=true` (`voice_routes.go:738-747`) and
    reduces responses to `{text}` (`voice_routes.go:850-864`).
  - **Cross-chunk speaker continuity, provider-agnostic.** The primary
    mechanism for every diarization model is a 3-5 s sliding audio overlap.
    The tail of the previous chunk is carried into the next upload. Words and
    segments in the overlap are deduplicated by timestamp, and the new
    chunk's provider speaker labels are remapped onto prior canonical
    speaker IDs by temporal matching inside the overlap. The overlap is
    memory-only.
  - Optional enhancement: on OpenAI Platform direct, the daemon also attaches
    in-memory `known_speaker_references` clips (up to 4 speakers, 2-10 s
    each). They are cleared on stop or unload and never written to disk.
    OpenRouter would get them only after a pass-through is confirmed.
  - Graceful fallback: when no diarization-capable path is available (only
    Groq, local Whisper endpoints, or a non-diarize OpenRouter slug and no
    OpenRouter key to switch with), Meeting Minutes Mode still runs with
    timestamped, speakerless chunks.
  - *Rejected:* a new Deepgram Nova-3 WebSocket provider or proxy in v1;
    shipping v1 without diarization; making OpenAI direct the primary path,
    which needs a second key (superseded by the single-key directive).
- **OpenRouter request contract (`(1728)=a`..`(1730)=a`, 2026-11-29).** On
  OpenRouter the adapter sends `response_format=verbose_json` and
  `diarize=true`, and maps `words[].speaker` / `speaker_label` with
  `start` / `end` (or `segments[]` / `utterances[]` when those come back
  instead) into the canonical segment shape.
- **Zero-token deterministic boundaries with turn-gated delivery (`(2467)=a`,
  2026-12-05).**
  - A batch boundary comes from diarized speaker turns and timestamps plus a
    trailing-silence threshold (~2-3 s) or a maximum window (~20-30 s). No
    boundary-detecting LLM call runs.
  - While the lead is in a turn, finished segments buffer in daemon memory,
    numbered and carrying timestamps and speaker labels. They flush as one
    coalesced batch when the lead goes idle, so a busy lead never gets a
    stream of turns.
  - Batches reach the lead in a structured `<ws:meeting-transcript ...>` tag,
    followed by an end marker on stop. The tag tells the lead to organize and
    update discussion items as whiteboard topics and to infer speaker names
    from context.
  - *Rejected:* a lightweight LLM boundary extractor per chunk (extra latency
    and cost; the lead is already an LLM, and timestamped speaker turns give
    clean boundaries); mid-turn `Steer` of each chunk (aborts turns on
    `replacesTurn: true` harnesses and inflates tokens).
- **Background capture and recording indicator (epic decision 6, `11=a`,
  2026-11-25).** Meeting capture keeps running while the window is hidden,
  minimized, or in the tray. While it runs, a persistent recording indicator
  is shown through the pinned-origin page-to-native bridge, and the
  hidden-window idle-CPU budget of `261123-bug-ws-dashboard-webview-idle-cpu`
  is exempted. Composer push-to-talk keeps tearing down on hide.
- **Memory-only audio hygiene (epic decision 4, `(878)=b`).** Each uploaded
  chunk is dropped from memory once transcribed. The only retained audio is
  the previous chunk's overlap tail (at most 5 s, in the page's capture
  session, replaced on every chunk) and, on OpenAI Platform direct only, the
  per-meeting speaker reference set (at most 4 clips of at most 10 s, in
  daemon memory). Both live only for the meeting and are never written to
  disk.
- **Compatibility tier: T0 transparent.** Evidence is in Constraints.

### Technical details settled for implementation (auto-confirmed)

- **Opt-in diarization fields over a new transcription route.** The client
  adds multipart fields to the existing `POST /api/voice/transcribe`:
  `diarize=true`, `meeting_id`, `overlap_ms` (length of the carried prefix),
  and `chunk_start_ms` / `chunk_end_ms` (meeting-relative times of the new,
  non-overlap audio, from the capture clock). The diarized response is JSON
  `{text, diarized, segments:[{speaker, start, end, text}], meeting:{utterances, speakers}}`,
  with `start`/`end` in meeting-relative seconds. A request without `diarize`
  runs the current code path byte for byte. *Rejected:* a parallel
  `/api/voice/diarize` route, which would duplicate upload bounds, target
  resolution, and origin gating.
- **Provider adapters behind one diarizer seam (`06=b`).** The OpenRouter,
  OpenAI direct, and non-diarized fallback mappings sit behind one internal
  Go adapter interface. Each adapter builds its request fields, maps the
  response through the shared normalizer, and declares whether it supports
  references. The epic's deferred streaming diarizers (Deepgram/AssemblyAI)
  can then plug in without touching meeting state or delivery. The interface
  stays package-internal: no exported contract.
- **Diarized requests are non-streaming.** OpenRouter gets
  `response_format=verbose_json` and `diarize=true`. OpenAI direct
  `gpt-4o-transcribe-diarize` gets `response_format=diarized_json` and
  `chunking_strategy=auto`. Neither gets `stream=true`, so the overlay and the
  boundary logic receive whole segments. *Rejected:* parsing streamed
  `transcript.text.segment` events (adds relay complexity for no gain at
  ≤29 s uploads).
- **Normalizer.** The normalizer accepts `segments[]`, `utterances[]`, or
  `words[]` carrying `speaker` / `speaker_label` and `start` / `end`.
  Consecutive same-speaker words group into one segment. A response with
  only `text` is treated as speakerless.
- **One-shot fallback retry per meeting.** A diarized request rejected with
  upstream 400/422 is retried once with the plain `response_format=json`
  fields. The meeting is then marked diarization-unsupported for its
  remaining chunks, so no chunk pays for two calls again, and responses carry
  `diarized=false`.
- **Meeting backend resolution (OpenRouter first).** This order applies only
  to Meeting Minutes Mode; the composer's own selection is untouched.
  1. If OpenRouter is available (an `openrouter_voice` key, or the shared
     `openrouter` key when effective, as `handleVoiceCapabilities` computes
     at `voice_routes.go:382-383`), use OpenRouter with
     `dashboard.voice_openrouter_model` when that slug is
     diarization-capable, otherwise the default diarize preset (below).
  2. Otherwise, if OpenAI Platform is configured, use
     `gpt-4o-transcribe-diarize`.
  3. Otherwise, use the composer's resolved non-native selection
     (`resolveVoiceTarget`, `voice_routes.go:619`) without diarization.

  The default diarize preset is the first slug of the preference order
  `openai/gpt-4o-transcribe-diarize`, `elevenlabs/scribe-v2`,
  `deepgram/nova-3` that the memory-cached OpenRouter catalog
  (`handleVoiceOpenRouterModels`, 10-minute TTL) lists with `diarize: true`.
  The order is needed because commit 5f1c89bf5 recorded
  `openai/gpt-4o-transcribe-diarize` as absent from the live catalog on
  2026-11-29. When only the curated fallback catalog is available, the
  preference order applies as-is. If the live catalog lists none of the
  three (`mergeVoiceOpenRouterModels` drops presets the live catalog lacks,
  `voice_openrouter_models.go:365-372`), the first other live slug flagged
  `diarize: true`, in catalog order, is used. If there is none at all,
  resolution falls through to step 2, then step 3.
  `openai/gpt-4o-transcribe-diarize` leads
  because it keeps the `(2466)=a` default diarization model and the same
  speaker payload family as the OpenAI-direct peer. The speakerless fallback timestamps at chunk
  granularity under one label (`speaker_1`) with `diarized=false`, and the
  overlay shows the speaker count as `—`. No settings key is added.
  *Rejected:* making meeting mode follow the composer selection as-is (keeps
  users on a non-diarizing model despite an available OpenRouter key); a
  dedicated meeting-mode model setting (new config surface; can follow up).
- **Overlap carry and speaker remap.**
  - The page's meeting session keeps the previous sealed chunk's final
    `min(4000 ms, chunk length)` of PCM. It prefixes that audio to the next
    upload and reports the prefix length as `overlap_ms`.
  - The daemon keeps the previous chunk's tail segments (text and canonical
    labels, no audio) in meeting state.
  - For the new chunk, segments that end inside `[0, overlap_ms)` are
    dropped from output; they are duplicates. A segment straddling the
    boundary keeps only its words after the boundary when word timestamps
    exist; otherwise it is kept whole if most of it lies after the boundary.
  - Each new provider label maps one-to-one, greedily, to the prior canonical
    label it shares the most overlap time with (at least 0.5 s). On OpenAI
    direct, a label the provider resolved to a known reference name keeps
    that name. Any other label gets the next `speaker_N`.
  - Known limitation: a speaker silent in the overlap who returns later may
    get a new label on OpenRouter. The envelope instruction tells the lead
    that labels can split and to reconcile names from context.
  - The overlap adds at most 4 s of billed audio per chunk. New audio per
    chunk is at most 25 s, so one upload is at most 29 s, still under the
    30 s threshold above which OpenAI requires `chunking_strategy`, which is
    sent anyway.
- **The daemon owns meeting state.** Loopback-only routes
  `POST /api/voice/meeting/start` (`{conversation}` → `{meeting_id}`),
  `POST /api/voice/meeting/stop`, and `POST /api/voice/meeting/keepalive`
  (both `{meeting_id}`) live under the existing
  `/api/voice/` gate (`localViewer` plus same-origin, `voice_routes.go:257-297`).
  Start accepts only a resident hosted top-level lead (the admission
  `DeliverAlarmCheck` applies). Each conversation has at most one active
  meeting, with a daemon-minted random id. Meeting state holds the resolved
  meeting backend, the diarization-unsupported flag, canonical speaker
  labels (`speaker_1..N` in first-seen order), the previous chunk's tail
  segments, the OpenAI-direct reference clips, the segment buffer, counters,
  and the last-activity time.
- **Reference clips are sliced on the daemon (OpenAI direct only).** The
  client uploads PCM16 WAV (`encodeWavPCM16`), so the daemon slices the first
  2-10 s single-speaker segment of each new canonical label straight from the
  uploaded bytes. It sends the clips as `known_speaker_names[]` (the
  canonical labels) and `known_speaker_references[]`
  (`data:audio/wav;base64,...`) on later OpenAI-direct chunks, up to 4. The
  OpenRouter adapter declares no reference support in v1: an unverified
  parameter risks a 400 that would trip the fallback retry. Confirming
  pass-through is a follow-up that needs an owner-approved paid probe.
  *Rejected:* caching clips in the browser and re-uploading them with every
  chunk (more upload bytes and a second copy of the audio).
- **Wipe triggers.** Clips, tail segments, and the page-side overlap tail are
  wiped on meeting stop; on page unload, through a `pagehide` stop sent with
  `fetch(..., {keepalive: true})`; on conversation close or handoff; and by a
  30-minute inactivity backstop that also ends the meeting with
  `reason="timeout"`. None of them is persisted.
- **Transcript buffer lifetime.** The undelivered transcript is text, not
  audio, and outlives stop. On stop, unload, or timeout, the open batch
  closes and the buffer moves into a stopped-meeting delivery record holding
  the final batches and the end marker. The record is freed once the end
  marker is delivered, or discarded with a daemon log line when the target
  conversation closes or is handed off first. Only audio-derived state is
  wiped at stop: the clips, the tail segments, and the page overlap tail.
  Each conversation has one FIFO delivery queue. A meeting started before
  the previous meeting's record drains queues behind it, so the old batches
  and their end marker always deliver before any batch of the new meeting.
  Start is not refused.
- **Boundary rule constants.** These are named constants driven by an
  injectable clock. A batch closes when the gap from the last segment end to
  the next segment start, or to a silence-sealed chunk end with no further
  speech, reaches 2.5 s, or when the open batch spans 25 s. Consecutive
  same-speaker segments merge into one utterance turn.
- **Idle-gated delivery seam.** A new Runner method models
  `DeliverAlarmCheck` (`wsagent/alarms.go:85`): it delivers only to a
  resident top-level lead that is not in a turn, not compacting, and has no
  pending kick, then calls `takeSteer` at idle. It is wired through the
  `OnLeadIdle` hook (`wsagent/runner.go:153`, wired in
  `cmd/ws-mcp/dashboard_runner.go:144`) to retry buffered batches. Delivery
  adds no inbox `Entry` field and no stored shape. While the lead is busy,
  closed batches coalesce into one delivery. Delivery cadence is bounded (epic
  decision 5) by at most one delivery per idle transition and at least 15 s
  between delivery starts. When an idle transition lands inside the 15 s
  cooldown, a single one-shot timer (injectable clock) retries at cooldown
  expiry, and the retry delivers only if the lead is still idle. If the lead
  is busy by then, the next idle transition delivers. The seam keeps its own
  meeting delivery state. It does not touch `alarmCheckPending` /
  `alarmActivityGen`, so alarm-only provenance stays exact (commit 55fb1bc6).
  It resolves the target with `resident`, not `conv`, as
  `TopLevelLeadTarget` does (commit 0ae5e1e05).
  - Alarm classification: meeting deliveries are ordinary lead turns, not
    `DaemonInternal`. They change the board the user asked to track, so an
    active user alarm should see them through `OnLeadTurnSettled`/`OnLeadIdle`
    (`wsalarm/watcher.go:130-169`). The watcher's own debounce bounds its
    cost, and only while the user has an alarm set. "Zero-token" in this
    ticket covers boundary detection only.
  - Alarm fairness: the two do not race on equal terms. An alarm check
    waits an 8 s debounce (`wsalarm.DefaultDebounceDelay`, `store.go:31`)
    plus a stage-1 call of up to 60 s (`Stage1Timeout`), and any lead turn
    invalidates it (`OnLeadBusy`, `watcher.go:97-102`). A meeting delivery
    at every idle would therefore starve alarms for the whole meeting. So
    the meeting seam yields. It takes an injected `alarmPending(lead) bool`
    predicate, wired to the alarm store's `EvalPending`
    (`store.go:475`). Its idle handler runs after the alarm watcher's in one
    composed `OnLeadIdle` hook (`dashboard_runner.go:144` today wires
    `alarms.onLeadIdle` alone), so it sees a flag the watcher has just set.
    While the predicate is true, the seam holds its delivery and its one-shot
    timer rechecks every 2 s (named constant, injectable clock). It delivers
    once the predicate clears with the lead still idle. The alarm watcher
    clears it on a no-candidate finish (`watcher.go:295`) or a delivered
    check (`:360`). A hold is bounded by debounce plus stage-1 timeout plus
    5 s (73 s with defaults) from its start. Past the bound, the seam
    delivers if the lead is idle and does not hold again until that delivery
    starts, so a repeatedly failing alarm cannot starve the meeting either.
    With an active alarm, each meeting delivery is followed by at most one
    alarm evaluation before the next delivery. If an alarm turn wins the
    lead, the meeting delivery sees a busy lead and goes at the next idle;
    no batch is lost.
  - *Rejected:* marking meeting turns `DaemonInternal` with fingerprint
    baselining (hides real board changes from alarms and adds watcher
    coupling). *Rejected:* a new persisted
  `wsinbox.Entry` marker like `Cron` (stored-shape change for a transient
  stream).
- **Envelope.** Each delivery carries a short mode instruction, repeated in
  every batch so it survives compaction. The instruction says to maintain
  whiteboard topics rather than reply in chat, that chunks may cut
  mid-sentence or carry ASR errors, and that speaker labels may split or
  drift. The numbered lines follow:
  `<ws:meeting-transcript meeting="<id>" batch="<n>" diarized="true|false">`,
  with lines of the form `[MM:SS-MM:SS] speaker_N: text`. Stop adds
  `<ws:meeting-transcript-end meeting="<id>" batches="<n>" utterances="<m>" duration="MM:SS" reason="stop|unload|timeout"/>`.
  When the lead is busy at stop, the end marker queues behind the last batch
  and delivers at the next idle.
- **Bounded undelivered buffer.** At most 256 KiB of undelivered transcript is
  held. Past that, the oldest lines drop and the next envelope carries
  `truncated="<dropped line count>"`, so no loss is silent. When the target
  conversation closes, the buffer is discarded with a daemon log line.
- **Frontend meeting session module.** A new
  `frontend/src/voice-chunker/meeting.ts` composes `capture`, `segmenter`
  (1000 ms seal silence, `DEFAULT_MAX_CHUNK_MS` 25 s cap), `wav`, and `queue`
  directly. It does not use `ChunkedExternalSession`, which builds a
  cumulative single-utterance transcript and stops capture at queue
  saturation. It carries the overlap tail described above. Settled chunks
  are dropped after their response, except that tail. If
  `MAX_PENDING_CHUNKS`/`MAX_PENDING_BYTES` saturate (upstream stalled), the
  session auto-pauses with an error state and resumes on the user's command,
  so audio is never dropped silently.
- **Pause releases the microphone.** Pause seals and uploads the current
  chunk, stops the stream tracks, and freezes the elapsed timer. Resume
  re-acquires the stream under the same secure-origin gating.
- **Overlay data comes from the transcribe responses.** Counters and the
  preview update from each transcribe response's `segments`/`meeting` fields.
  The elapsed timer is a 1 Hz tick computed from a start timestamp, paused
  while the page is hidden and recomputed on show. There is no SSE stream.
- **The native recording indicator follows the `AUDIO_DUCK` pattern.** A new
  pinned-origin IPC channel (`ws:meeting-recording`, `invoke {op: start|heartbeat|stop, token}`)
  is declared in both `desktop/electron/ipc-channels.cjs` and `preload.cjs`
  (their equality is asserted by `test/preload.test.cjs`). The main process
  sets the tray tooltip and icon state, plus the dock badge on macOS and the
  taskbar overlay icon on Windows. Heartbeats come from the capture data path
  (sealed chunks and worklet activity), not from page timers that hidden pages
  throttle. A heartbeat timeout of at least 120 s clears the indicator if the
  page dies. In a plain browser the in-page overlay and the browser's own tab
  mic indicator serve this role.
- **Meeting UI in a sibling classic module; `dashboard-voice.js`
  untouched.** The context menu, the `contextmenu` binding on the mic button,
  and the overlay all go in a new
  `internal/wsdashboard/assets/dashboard-voice-meeting.js` (plus rules in
  `dashboard-voice.css`). `dashboard-voice.js` is 40,898 B at HEAD against a
  40,960 B soft limit (62 B of headroom), so it gets no edit. It needs none:
  the meeting session never goes through the composer `controller` that
  `teardownActive` cancels (`dashboard-voice.js:680-694`), so hiding the
  window leaves meeting capture running without an exemption. *Rejected:*
  adding a hook to `dashboard-voice.js`, which would push it past the soft
  limit.
- **Composer voice input is disabled during a meeting.** The overlay covers
  the composer input area including the mic button, so primary click and
  pointer hold-to-talk cannot reach it. Spacebar PTT is gated in
  `dashboard-voice-ptt.js` `canStartFrom` (`dashboard-voice-ptt.js:516`,
  used at :604 and :622; 38,285 B, within budget) by a
  `data-ws-meeting-active` attribute that the meeting module sets on the
  composer root. This prevents a second `getUserMedia` capture and
  dictation into the hidden textarea.
- **Daemon-ended meeting contract.**
  - `/api/voice/transcribe` with `diarize=true` and an unknown or ended
    `meeting_id` returns 410 `meeting_ended` before any upstream call, so no
    paid audio is spent on a dead meeting. `meeting/stop` and
    `meeting/keepalive` return the same code for such an id.
  - The page treats 410 as "the meeting ended elsewhere". It stops capture,
    releases the mic, clears the native indicator, restores the composer,
    and shows a one-line inline notice (i18n). It does not auto-restart.
  - This covers the inactivity backstop, conversation close or handoff, and
    daemon replacement, where the new daemon has no record of the id.
  - Pause keepalive: while a meeting is active, paused or not, the page sends
    `POST /api/voice/meeting/keepalive` (`{meeting_id}`) every 5 minutes.
    That interval tolerates hidden-page timer throttling, which runs timers
    at most once a minute.
  - The 30-minute backstop counts from the last upload or keepalive. A long
    pause therefore stays alive while the page lives, and a dead page still
    times out.
- **Fixture-only provider verification.** Live OpenRouter diarization
  parameters and payloads, live slug availability, and OpenAI-direct
  reference limits cannot be checked in-tree without paid calls. v1 relies on
  the shared normalizer and the one-shot plain-`json` fallback, so a live
  mismatch degrades to speakerless output rather than failing. A live smoke
  is a follow-up that needs explicit owner approval (paid-ops guard).
- **No mockup gate.** The owner specified the overlay's contents, and
  `dashboard-style.md` tokens govern its look. Verification includes a
  dark-theme capture checked against that manual.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/)

- **Applicable manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/performance.md`: memory-first meeting state, zero audio
    disk writes, no idle frame production outside an active meeting, no
    `:has()` selectors.
  - `ai-docs/manuals/testing.md`: event-driven synchronization and an
    injectable clock for boundary and inactivity timers, with no sleeps.
  - `ai-docs/manuals/dashboard-style.md`: a borderless tonal overlay and
    context menu built from canonical `--wb-*` tokens.
  - `ai-docs/manuals/frontend-typescript.md`: new capture logic in TypeScript
    under `frontend/src/voice-chunker/`. The existing classic `.js` assets are
    edited in place and not migrated.
  - `ai-docs/manuals/release-compatibility.md`: T0, with the evidence below.
  - `ai-docs/manuals/shipped-surface-boundary.md`: the
    `<ws:meeting-transcript>` mode instruction and end marker are
    model-facing strings the tooling emits.
  - `ai-docs/manuals/config-settings-ui.md` does not apply: no settings key is
    added.
- **Compatibility evidence (T0 transparent).** Dashboard assets ship inside
  the daemon binary, so the dashboard page and the daemon routes are served by the same binary
  (agents-plugin-tool/internal/wsdashboard/pages.go#L29); an already-open
  page can retain older assets across a daemon replacement. The cross-version pairs are listed below.
  - An open page that predates the daemon (no meeting UI) against a new
    daemon never sends the new fields or routes, so nothing changes.
  - An open new page against an older daemon (after a downgrade or rollback)
    gets 404 `not_found` from `meeting/start` (`voice_routes.go:275-277`). The
    page shows the mode as unavailable and keeps the composer. A transcribe
    response without `segments` is treated as speakerless.
  - Old Electron shell with a new daemon page: the page feature-detects the
    `ws:meeting-recording` preload API. When the API is absent, the page skips
    the native indicator and meeting capture still works with the in-page
    overlay. When the shell lacks the channel, the main process never receives
    it.
  - New shell with an old daemon page: the new channel is never invoked.
  - `/api/voice/transcribe` without the new fields keeps today's behavior.
    Unknown multipart fields are already drained and ignored
    (`voice_routes.go:517-519`).
  - Stored state: none is added. Meeting state is memory-only, and delivery
    goes through in-memory `takeSteer` with no new `wsinbox.Entry` field. No
    MCP tool, `/mcp` hello, tracker event, or config manifest field changes.
- **Secure-origin gating.** Meeting capture obeys the same secure-loopback and
  Electron pinned-origin microphone gating as `261115`. LAN HTTP origins get
  no entry.
- **Paid API guard.** No live paid `gpt-4o-transcribe-diarize` or OpenRouter
  call runs in tests or verification without explicit owner approval. Use
  the `voiceHTTPClient`/`voiceBaseURLs` fake upstream seams.
- **Isolated verification only.** Never use port `29417`.

## Prior Decisions

- 261204-feat-voice-silence-chunked-stt-and-input-badge (2026-12-05, commit 130d3b8f): "Kept dashboard-voice.js at 40,831 bytes / 749 lines (< 40,960 B soft limit and < 1,019-line ceiling)" — bearing: constrains
- 0ae5e1e05 (2026-12-04, commit): "TopLevelLeadTarget deliberately uses resident rather than conv: conv rehydrates parked children before checking authority" — bearing: constrains
- 261203-feat-user-alarm-and-call-user (2026-12-04, commit 55fb1bc6): "Keep alarm-only provenance exact across inbox, mail, queued prompts and reports" — bearing: constrains
- 7b5143ad9 (2026-11-29, commit): "The catalog is memory-only: 10-minute TTL for live results, 30-second TTL for the curated fallback so a dead upstream is not hammered." — bearing: constrains
- 5f1c89bf5 (2026-11-29, commit): "openai/gpt-4o-transcribe-diarize absent live. Diarize flag therefore also detects 'diariz' in id+description." — bearing: constrains
- 261125-feat-ws-desktop-native-os-stt (2026-11-28, commit 93a55157): "Split new Phase 3 composer voice span + Spacebar 0.5s PTT into dashboard-voice-ptt.js" — bearing: supports
- 507890e89 (2026-11-25, commit): "Added voice-only wscred providers openai_api (OpenAI Platform) and groq, distinct from ProviderOpenAI ChatGPT OAuth (KindSIWC)" — bearing: constrains
- 261115-feat-ws-dashboard-external-stt-voice-typing (2026-11-25, Decisions): "Meeting Minutes reuses only capability discovery and the mic permission." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/, internal/wsagent/, cmd/ws-mcp/dashboard_runner.go, frontend/src/voice-chunker/meeting.ts, desktop/electron/, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | dashboard HTTP responses, Runner delivery, TypeScript capture and Electron IPC |
| scope.new_public_symbol | yes | POST /api/voice/meeting/start, /stop, and /keepalive; ws:meeting-recording IPC; new Runner method |
| scope.new_type_contract | yes | opt-in multipart fields and diarized segment response; IPC operation/token payload |
| scope.test_surface | new-files | planned frontend/src/voice-chunker/meeting.test.ts; existing voice_routes_test.go, frontend-idle.test.js, desktop/test/preload.test.cjs |
| complexity.reuse_points | confirmed | readVoiceUpload and buildVoiceMultipart in voice_routes.go; DeliverAlarmCheck in wsagent/alarms.go; voice-chunker capture/segmenter/wav/queue; AUDIO_DUCK IPC |
| complexity.side_effect_risk | high | continuous microphone capture survives hide and delivers prompts through the shared lead lifecycle |
| risk.correctness | high | overlap remap, timestamp offsets, retry, stop ordering and idle cadence interact |
| risk.fit | moderate | reuses existing seams but adds provider adapters, meeting lifecycle and native indicator |
| risk.test | high | fake upstreams cannot establish live provider diarization support or hidden capture on both packaged platforms |
| risk.security_or_contract | high | microphone retention, paid requests, origin gates and lead-only admission cross HTTP and IPC boundaries |

## Phases

### Phase 1: Daemon diarization mode, meeting state, and idle-gated lead delivery

Scope: `agents-plugin-tool/internal/wsdashboard/` (voice routes) and
`agents-plugin-tool/internal/wsagent/` (delivery seam), plus wiring in
`cmd/ws-mcp/dashboard_runner.go`. No UI.

1. Diarization mode on `POST /api/voice/transcribe`:
   - Parse `diarize`, `meeting_id`, `overlap_ms`, `chunk_start_ms`, and
     `chunk_end_ms`.
   - Add the diarizer adapter seam with OpenRouter (`verbose_json` +
     `diarize`) and OpenAI-direct (`diarized_json` + `chunking_strategy`)
     adapters, the shared normalizer, the one-shot plain-`json` retry, and
     the speakerless timestamped fallback.
   - Return the diarized response shape.
2. Meeting routes `start`/`stop`/`keepalive` behind the `/api/voice/` gate,
   and in-memory meeting state:
   - The 410 `meeting_ended` response for unknown or ended ids, checked
     before any upstream call.
   - OpenRouter-first backend resolution.
   - Overlap dedup and speaker remap, and canonical labels.
   - OpenAI-direct reference-clip slicing from PCM16 WAV with
     `known_speaker_*` injection.
   - Counters, wipe triggers, and the inactivity backstop.
3. Boundary and coalescing logic with the stated constants, the bounded
   undelivered buffer, the envelope and end-marker text, and a Runner
   idle-gated delivery method, the per-conversation FIFO delivery queue,
   the `alarmPending` hold, and a composed `OnLeadIdle` hook (alarm watcher
   first, then the meeting seam).

Verification (`go test ./internal/wsdashboard/... ./internal/wsagent/...`,
fake upstream only):
- A request without `diarize` produces the same upstream multipart and the
  same client response as before (streaming and JSON).
- Backend resolution: when an OpenRouter key exists (dedicated or effective
  shared), meeting mode picks OpenRouter even with an OpenAI key present. A
  non-diarize configured OpenRouter slug is replaced by
  `openai/gpt-4o-transcribe-diarize` when the catalog fixture lists that slug
  with `diarize: true`. OpenAI-only resolves to
  `gpt-4o-transcribe-diarize`. Groq-only resolves to the speakerless
  fallback. The composer's own resolution is unchanged.
- OpenRouter fixtures: `verbose_json` + `diarize=true` request fields, and
  normalizer mapping from `words[].speaker`, `speaker_label`, `segments[]`,
  and `utterances[]` payloads; no reference fields. A 400 to the diarized
  request yields one plain-`json` retry, `diarized=false`, and no diarized
  attempt on the next chunk.
- OpenAI-direct fixture: `diarized_json` request fields;
  `known_speaker_names[]`/`known_speaker_references[]` present on the second
  chunk; at most 4 references; each clip 2-10 s and sliced from the right
  byte range.
- Overlap: segments inside `overlap_ms` are deduplicated, segments
  straddling the boundary are trimmed, and segment times map onto meeting
  time through `chunk_start_ms`. A provider label swap across chunks (chunk 2
  calls the chunk-1 `speaker_1` voice "B") is remapped to the same canonical
  label, and an unmatched label gets a new `speaker_N`.
- Groq and `gpt-4o-transcribe` fixtures: the speakerless fallback shape.
- Boundary rule, using an injectable clock: closing at 2.5 s silence and at
  the 25 s window, and same-speaker merge.
- Turn gating: zero deliveries while the lead is in a turn, exactly one
  coalesced delivery at the next idle, and the 15 s minimum spacing. An
  idle transition inside the cooldown delivers at cooldown expiry with no
  further idle event, or waits for the next idle if the lead turned busy.
  Alarm state (`alarmCheckPending`, `alarmActivityGen`) is unchanged by a
  meeting delivery.
- Backend resolution picks the first live-catalog diarize slug in the
  preference order when `openai/gpt-4o-transcribe-diarize` is absent.
  With none of the three listed, it picks another live `diarize: true` slug.
  With no diarize slug at all, it falls through to OpenAI direct, then to
  speakerless.
- Alarm fairness, with the composed `OnLeadIdle` hook, a real
  `wsalarm.Watcher` on an injected clock, and a fake stage-1:
  - With batches closing continuously and an active alarm whose condition
    matches, the alarm check still delivers during the meeting, and no batch
    is lost.
  - While `EvalPending` is set, the meeting delivery is held. It goes within
    one 2 s recheck after the flag clears with the lead idle, or at the 73 s
    bound if the flag never clears, and the seam does not hold again before
    that delivery starts.
  - A meeting delivery triggers the normal (non-`DaemonInternal`) settle
    path.
- A meeting started in a conversation whose previous meeting's record has
  not drained delivers the old batches and end marker before any batch of
  the new meeting.
- A diarized transcribe with an unknown or ended `meeting_id` returns 410
  `meeting_ended` with zero upstream requests. `stop` and `keepalive` return
  410 for such ids too. A keepalive resets the 30-minute backstop, and a
  meeting with neither uploads nor keepalives times out at 30 minutes.
- Stop flushes the open batch and queues the end marker behind a busy turn.
  Truncation sets the `truncated` attribute.
- Clips, tail segments, and the page overlap tail are wiped on stop,
  conversation close, and timeout. The transcript buffer survives a stop
  issued during a busy lead turn: its final batch and end marker deliver at
  the next idle, and the record is freed afterwards. The buffer is discarded
  when the conversation closes before delivery. A test asserts no file is
  created under the temp dir during a meeting.
- `start` refuses child, external, and non-lead conversations, and a second
  concurrent meeting.

### Result (48d42f740) - 2026-12-06

Landed in 089d945ae, 6ad7c8814, and 48d42f740 (the lite-review fix).

- New pure package `agents-plugin-tool/internal/wsmeeting/` (hub.go,
  envelope.go):
  - Boundary rule: 2.5 s silence or a 25 s window, plus a cancellable
    remaining-silence timer so a short utterance followed by silence
    still closes.
  - Same-speaker turn merge.
  - Per-conversation FIFO records with the end marker.
  - Coalesced delivery: 15 s spacing, a one-shot cooldown retry, and the
    alarm hold (2 s recheck, 73 s bound).
  - 256 KiB buffer cap with `truncated`.
  - Envelope and end-marker text.
- `Runner.DeliverMeetingTranscript` in `internal/wsagent/meeting_delivery.go`:
  - Resolves the lead with `resident`, not `conv`.
  - Delivers through ordinary `takeSteer` (not `DaemonInternal`) and
    writes no alarm fields.
  - Returns `ErrMeetingLeadBusy` or `ErrMeetingLeadGone`.
- Dashboard: `voice_diarize.go`, `voice_meeting.go`,
  `voice_meeting_routes.go`, `voice_meeting_speakers.go`, plus a
  `voice_routes.go` hook. These add:
  - The opt-in diarize fields.
  - OpenRouter, OpenAI-direct, and speakerless adapters behind one
    package-internal seam.
  - The shared normalizer and the sticky one-shot plain-`json` retry.
  - OpenRouter-first backend resolution.
  - Overlap dedup and speaker remap. Prefix matching is anchored to the
    previous chunk's end; output times use `chunk_start_ms`.
  - OpenAI-direct reference clips sliced from PCM16 WAV.
  - `meeting/start|stop|keepalive` routes.
  - 410 `meeting_ended` before any upstream call.
  - The 30-minute backstop, and wipes on stop, unload, close,
    target-gone, and timeout.
- `cmd/ws-mcp/dashboard_meetings.go`:
  - Composes `OnLeadIdle` and `OnLeadClosed`, alarm watcher first.
  - Wires `MeetingAlarmPending` to the alarm store's `EvalPending`.
  - Maps wsagent errors to the wsmeeting sentinels.
- Decisions:
  - `start` refuses with 422 `meeting_target_unavailable` or 409
    `meeting_active`.
  - The end-marker `duration` is the furthest `chunkEnd` seen.
  - Hub `Deliver` and `OnTargetGone` run off the runner loop and the hub
    lock.
  - The registry lock is not held across upstream calls or response
    writes.
  - `daemon_start.go` and `daemon_runtime.go` got small lifecycle edits
    to own the hub.
- Verification, from `agents-plugin-tool/`, all pass:
  - `go build ./...`
  - `go test -count=1 ./internal/wsmeeting/... ./internal/wsi18n/...`
  - `go test -count=1 -race -run 'TestMeeting|TestVoice|TestDeliverMeeting' ./internal/wsdashboard/... ./cmd/ws-mcp/... ./internal/wsagent/...`
    (wsdashboard with temporarily built bundles)
  - `go test ./internal/wsmeeting/... ./internal/wsagent/... ./internal/wsalarm/...`
    (wsagent 340 s, at 089d945ae)
  - `GOOS=windows go vet ./...`
- Baseline failures reproduced at c945b7125:
  - `TestTestwaitRatchet` (wsawake entries).
  - Four dashboard tests: `TestLucideIconsAreVendoredWithTheirLicense`,
    `TestCompanionClickOnlyGesturesNeverDirected`,
    `TestCompanionPackForRendererAndPersona`,
    `TestConversationSendRearmsBottomFollow`.
- Fixture-only provider verification; no paid call was made.

### Phase 2: Mic context menu, recording overlay, continuous capture, and native recording indicator

Depends on Phase 1. Scope: `frontend/src/voice-chunker/meeting.ts`, the new
`internal/wsdashboard/assets/dashboard-voice-meeting.js`, the Spacebar PTT
gate in `dashboard-voice-ptt.js`, and `dashboard-voice.css` (no
`dashboard-voice.js` edit),
`internal/wsi18n/tables/*.json`, and `desktop/electron/`
(`ipc-channels.cjs`, `preload.cjs`, and the main-process tray and dock
handling).

1. The mic button `contextmenu` handler, which opens a tonal menu with
   start/stop. It is shown only on hosted top-level lead sessions under
   secure-origin gating, and does not interfere with primary click or
   hold-to-talk.
2. The overlay, which covers the composer input area including the mic
   button:
   - It shows elapsed time, utterance turns, speaker count, latest preview,
     pause/resume, and Stop. Right-click on the overlay opens the stop menu.
   - Stop and `pagehide` call `meeting/stop`, and the normal composer is
     restored.
   - The `data-ws-meeting-active` gate stops Spacebar PTT in
     `dashboard-voice-ptt.js` `canStartFrom`.
   - The 5-minute keepalive runs while the meeting is active.
   - On a 410 `meeting_ended`, the overlay exits with an inline notice.
3. The `meeting.ts` capture session with the overlap-tail carry
   (`overlap_ms`), the saturation auto-pause, and the pause-releases-mic
   behavior. The session is independent of the composer `controller`, so the
   composer's `teardownActive` hide path (`dashboard-voice.js:680-694`,
   `onPageVisibility`) never stops it. Composer push-to-talk keeps that
   teardown.
4. The `ws:meeting-recording` IPC channel with heartbeat and timeout, the
   tray and dock indicator, and page-side feature detection.
5. i18n keys for the menu items, overlay labels, and error states in all 11
   locale tables.

Verification:
- `npm run verify` in `agents-plugin-tool/frontend/`, including new
  `meeting.test.ts`. Covered: chunk sealing at 1000 ms silence and the 25 s
  cap, the overlap prefix (the last ≤4000 ms of the previous chunk, with
  `overlap_ms` and `chunk_start_ms` set correctly and no prefix on the first
  chunk or after resume), sequential upload, saturation auto-pause, pause
  releasing tracks, stop and `pagehide` teardown, and no capture teardown on
  hide.
- Dashboard `vm` tests: the context menu opens only on right-click and only
  on eligible sessions; primary click and hold-to-talk are unchanged outside
  a meeting; Spacebar PTT does not start while `data-ws-meeting-active` is
  set; overlay counters and preview update from a fixture response; a 410
  `meeting_ended` response stops capture, clears the indicator, restores the
  composer, and shows the notice; the keepalive fires every 5 minutes while
  paused; the timer pauses while hidden; `frontend-idle.test.js` shows no idle frames outside an active
  meeting; no `:has()` regressions.
- `desktop` tests: the `preload.test.cjs` channel list stays equal; the
  indicator turns on at start, clears at stop, and clears on heartbeat
  timeout.
- `go test ./internal/wsi18n/...`: the new keys are present in all 11
  tables.
- A dark-theme capture of the active overlay, checked against
  `dashboard-style.md`. Isolated daemon only, never port `29417`, and
  fixtures only for paid providers.

### Result (445bbb567) - 2026-12-06

Landed in be917782d, b2d1968c2, and 445bbb567.

- `frontend/src/voice-chunker/meeting.ts`:
  - Exposed as `window.WsVoiceChunker.createMeetingSession` through
    `classic.ts`.
  - Composes capture, segmenter, wav, and queue directly.
  - Carries the ≤4000 ms overlap tail.
  - Saturation auto-pauses; pause releases the mic.
  - 5-minute keepalive, and a 1 Hz elapsed timer that freezes while the
    page is hidden.
  - Stop and pagehide teardown with a keepalive fetch.
  - A 410 ends the session as `ended-elsewhere`; a 404 reports
    `unavailable`.
  - Heartbeats come from the capture path.
  - Generated bundles stay untracked, per the frontend manual.
- Electron:
  - `ws:meeting-recording` is declared in `ipc-channels.cjs` and
    `preload.cjs`.
  - Preload exposes `werkschaftMeetingRecording`, gated by
    `meeting-recording.v1` (`main-policy.cjs`, probed in
    `dashboard-desktop-caps.js`).
  - `meeting-recording.cjs` uses a pinned-origin gate and sender-bound
    tokens, with a 120 s heartbeat timeout.
  - Indicators: tray tooltip and dot, macOS dock badge, Windows overlay
    icon.
- Dashboard: new `assets/dashboard-voice-meeting.js`:
  - Right-click menu on the mic button, for hosted top-level leads on a
    secure origin only.
  - Overlay over the input and mic: elapsed time, turns, speakers (`—`
    when speakerless), preview, pause/resume, Stop.
  - `data-ws-meeting-active` gate in `dashboard-voice-ptt.js`
    `canStartFrom`.
  - Inline 404 and 410 notices.
  - Framed-page relay for the native indicator, mirroring the audio-duck
    relay.
  - Rules in `dashboard-voice.css`; the asset is registered in
    `pages.go`.
  - 14 keys in all 11 i18n tables.
  - `dashboard-voice.js` is unchanged at 40,898 B.
- Verification, all pass:
  - `npm run verify` and `node --test src/voice-chunker/meeting.test.ts`
    (22 tests), from `frontend/`.
  - `node build.mjs --check`.
  - `npm test` from `desktop/`: 659 passed, 3 skipped.
  - `node --test` over the six `frontend-voice*.test.js` suites (132
    tests).
  - The meeting and CSS-cost cases of `frontend-idle.test.js`.
  - `go test ./internal/wsdashboard/ -run 'TestCSSInfiniteAnimationBudget|TestFrontendVoiceMeeting|TestDashboardAssetSourceAssembly'`
    with `WS_PLAYWRIGHT_MODULE`.
  - Chromium `testdata/voice-meeting.browser.cjs`: counters, paused
    keepalive, hidden timer, 410 teardown, pagehide.
  - `go test ./internal/wsi18n/...`.
  - `GOOS=windows go vet ./...`.
- Dark-theme capture `/tmp/ws-meeting-overlay-dark.png`, compared with
  `dashboard-style.md`: match.
- Baseline failures reproduced at c945b7125 and not caused by this
  change:
  - `frontend-idle.test.js` tests 3 and 6 (rail `drop-shadow`, retired
    `ws-led-blink`).
  - `testdata/capsules.test.cjs`: `animationSpinBlocks` ReferenceError.
- Not verified: the native tray, dock, and overlay visuals on packaged
  macOS and Windows; only faked platform objects were tested.
- Lite review findings:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/64be3afc-01-findings.md`.
  Two Important findings, both fixed in 48d42f740; no Critical.


## Resolution (2026-12-06)

Meeting Minutes Mode landed: daemon diarization/meeting state/idle-gated lead delivery (Phase 1) and mic context menu, recording overlay, continuous capture and native recording indicator (Phase 2).
