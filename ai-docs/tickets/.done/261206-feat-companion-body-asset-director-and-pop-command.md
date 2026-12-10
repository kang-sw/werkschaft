---
title: "컴패니언 Body Asset Director — Clip V2 카탈로그·1급 JSON pop·noop 연출 고도화"
blocked-by:
  - 261206-feat-companion-animgraph-montage-declarative-mixer
  - 261206-feat-companion-clip-mark-animnotify-spawn
related:
  261206-feat-companion-animgraph-montage-declarative-mixer: "prerequisite: its layered mixer, `MixerState` layer vocabulary (`clip`, `section`, overlay `id`/`seq`), the legacy adapter that shows a P62 directed beat as the base layer, and the omitted-overlay fade-out rule this ticket's directed `clip`/`section`/`overlay` ride on"
  261206-feat-companion-clip-mark-animnotify-spawn: "prerequisite: its manifest `stickers`, the 14 built-in presets ((2532)=c), the `head`/`side`/`laptop` aliases and per-group default anchors ((2578), (2586)), and the stage `rigApi.pop({ id, at })` entry ((2573)) this ticket's `pop` delegates to"
  261127-feat-ws-companion-layered-agents-and-naming: "(.done) Single-Embodiment / Dual-Brain baseline whose ephemeral-pool wiring (`CompanionEphemeralRunner` in `companion_director.go`) this ticket keeps"
  261128-feat-ws-companion-puppeteer-and-full-lead-messenger: "(.done) Phase 3 built the Puppeteer event bus, the 250 ms coalesce, priorities, and the side-comment `quip` prompt this ticket upgrades"
  261129-research-companion-puppeteer-control-sheet: "adjacent research whose (1843)=a Contact Sheet Turn-1 pipeline with text fallback stays there; this ticket's text catalog is that fallback layer and does not design the image pipeline (2597)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: eebeb2b4ee2903e9
sage-review-completeness-reviewed: eebeb2b4ee2903e9
completed: 2026-12-10
---

# Companion Body Asset Director: Clip V2 catalog, first-class JSON `pop`, and `noop`-first direction

## Background

The companion is directed on three layers (owner `(2572)=a`, `(2573)=a`,
`(2574)=a`):

1. 0-token body-less `laptop#top` notification cues (`mail_sent`,
   `mail_new`, `agent_spawn`, `agent_done`), shipped by
   `261206-feat-companion-clip-mark-animnotify-spawn` (in `ready/`, unlanded).
2. 0-token, under-16 ms deterministic posture and physics (`P10`–`P55`, base
   plus upper-body overlay plus prop), shipped by
   `261206-feat-companion-animgraph-montage-declarative-mixer` (in `ready/`, unlanded).
3. The **Body Asset Director** (this ticket): the existing warm-pool sidecar
   (`companion_director.go`, `companion_puppeteer.go`) that answers session
   and Brain triggers with one directed command at `P62` (`runner.direct()`).

Layer 3 still speaks the v1 vocabulary. Verified at `fa960c29c` (bare `*.go`
under `agents-plugin-tool/internal/wsdashboard/`, bare `*.js` under its
`assets/`):

- **Reply schema.** `parseCompanionReply` decodes exactly `scenario`,
  `expression`, `gesture`, `prop`, `fx`, `quip`, `breakout`,
  `breakout_target`, `ttl_ms` (plus an ignored `sessionId`) with
  `DisallowUnknownFields`; an ID outside the allowed lists drops that field,
  and a reply left with nothing is discarded (`companion_director.go`,
  `func parseCompanionReply`). `CompanionCommand` carries the same fields
  plus `mood` and transport metadata (`epoch`, `seq`, `priority`, `source`,
  `sessionId`; agents-plugin-tool/internal/wsdashboard/companion_command.go#L18-L34), and
  `normalizeCompanionCommand` bounds them. There is no `gaze`, `clip`,
  `section`, `overlay`, `pop`, or "do nothing" answer: a reply with no field
  is "reply discarded", and `failedCall()` adds a backoff step
  (`companion_away.go`, `func (c *companionDirector) failedCall`).
- **Catalog.** The prompt lists flat ID lists per field
  (`companionAllowedIDs`, `companionFields`) and then every exposed pack
  action as a gesture ID with an 80-rune description
  (`companionPromptWithCatalog`). The action list comes from
  `companionActionCatalog()` (`companion_soul_prompt.go`), which reads only
  the active local VRM pack's exposed and loaded actions (v1 `actions` and
  `clips_v2.actions`). Clip V2 metadata never reaches the model: the clip
  header carries `mask` (`touched|full|upper|arms|head|hands|face` or an
  array of bone/channel names; agents-plugin-tool/internal/wsdashboard/companion_pack_clips_v2.go#L239-L252), `dur`, `loop` (`companion_pack_clips_v2.go`, `func (c *clipV2Check)
  header`, `validateClipV2Mask`), and `["mark", name]` steps (`clipV2CueForms`);
  the manifest entry carries `description`, `expression`, `prop`, `expose`,
  `loop`, `duration_s` (`companion_pack_clip_v2_catalog.go`,
  `parseCompanionClipV2Entry`). No `tags` field exists in either. Loaded clip
  bytes stay in memory in `companionPack.clips`, immutable once the pack is
  published, and `companionPackInfo.Rev` identifies the revision
  (`companion_pack_store.go`).
- **Prompt cost and caching.** Each admitted call sends one `Prompt` on a
  bounded-rotation warm slot (20 turns, 5 min idle) with no `SystemPrompt`
  (`directorRun`). The ephemeral pool keys a warm slot by the system prompt
  among other fields (`internal/wsagent/ephemeral_pool.go`, `slotKeyFor`).
  The `Trigger:` line sits before the ID lists, so the prompt prefix changes
  with every trigger kind.
- **No prompt history of published commands.** A 64-entry in-memory replay
  ring retains serialized commands, including scenario, gesture, and quip,
  but the prompt does not include an anti-repetition history
  (agents-plugin-tool/internal/wsdashboard/companion_command.go#L44-L100;
  agents-plugin-tool/internal/wsdashboard/companion_director.go#L1009-L1051).
- **Limiter.** The 250 ms Brain coalesce with priority preemption
  (`directorEnqueueBrain`), the cooldown with quiet backoff, the hourly cap,
  the busy slot (`admitLockedWithPriority`, `recordLocked`), and the away gate
  stay as they are.
- **Frontend.** `C.directedCommand` is defined in
  `dashboard-companion-scenarios.js` (`function directedCommand`) and called
  from the stage's `command(payload)` in
  `dashboard-companion-stage-signals.js`. It validates `expression`,
  `gesture`, `prop`, `fx`, `pose`, `gaze` (timing ID or `prop:<id>`),
  `breakout`, and the scenario against the active pack, and returns
  `{ id, ttl, quip, breakout, breakoutTarget, beats, partial }`; `command()`
  speaks the quip, and calls `S.runner.direct(...)` only when
  `S.runner.acceptsDirect()`. The stage's gaze resolver knows `cursor`,
  `caret`, `scan`, `up`, `down`, the landmarks `composer-top`,
  `whiteboard-ask`, `hud-roster`, and `rail-alert`; it does not resolve `prop:<id>`
  (agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-signals.js#L690-L698,
  agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-signals.js#L793-L805)
  (`dashboard-companion-stage-signals.js`, `const landmarks`,
  `function gazeMark`, `function look`).
- **Other publishers.** `companion_act.go` (the `ws/companion.act` tool) and
  `companion_phone_daemon.go` also publish `CompanionCommand`s.

## Decisions

- **(2574) Three-layer direction architecture (owner, 2026-12-06, `a`;
  with `(2572)=a`, `(2573)=a`).**
  - Layer 1 (`261206-feat-companion-clip-mark-animnotify-spawn`): 0-token
    body-less `laptop#top` notification popup cues (`mail_sent`,
    `mail_new`, `agent_spawn`, `agent_done`).
  - Layer 2 (`261206-feat-companion-animgraph-montage-declarative-mixer`):
    0-token, under-16 ms deterministic posture and physics (`P10`–`P55`, base
    plus upper-body overlay plus prop).
  - Layer 3 (this ticket): the Body Asset Director, the existing warm-pool
    sidecar in `companion_director.go` / `companion_puppeteer.go` at
    `P62 direct()`, upgraded from the v1 `scenario`/`gesture` vocabulary to a
    context-aware Clip V2 / Montage plus sticker `pop` plus `quip` director
    that scales to 50–100+ pack clips and stickers without hardcoded
    `if/else`.
- **(2572) First-class JSON `pop`, pure-text `quip` (owner, 2026-12-06,
  `a`).**
  - The Director JSON gains an optional first-class `pop` field: a shorthand
    string (`"pop": "sweat"`) or an object
    (`"pop": {"id": "confetti", "at": "side"}`).
  - `quip` stays pure plain text with no inline `<ws:pop>` tags. An empty
    `quip` with a non-empty `pop` spawns the comic-bubble sticker without a
    speech bubble.
  - Strict Go-side allowlist validation against the active pack's manifest
    `stickers` IDs plus the 14 built-in presets of `(2532)=c` (the 4 cues
    `mail_sent`, `mail_new`, `agent_spawn`, `agent_done` and the 10
    emotion/accent presets `sparkle`, `hearts`, `sweat`, `zzz`, `steam`,
    `confetti`, `exclaim`, `question`, `music_notes`, `anger_vein`), and the
    curated anchor aliases `"head"`, `"side"`, `"laptop"`. Omitted `at` takes
    the preset default: `head#side` for Group 2 and pack stickers
    (`(2586)=a`), `laptop#top` for Group 1. Invalid or unknown `pop` values
    are dropped cleanly and never fail the rest of the command.
  - Delivered additively on the `companion-command` SSE payload; the
    frontend `C.directedCommand` path delegates straight to the sibling's
    `rigApi.pop({ id, at })`, with no duplicate renderer code.
- **(2587) Clip V2 direction fields (technical).** The reply and the SSE
  payload gain `clip`, `section`, `overlay`, and `gaze`, named after the
  prerequisite's `MixerState` layer vocabulary (`clip`, `section`, overlay
  layer) so one name means one thing across script, adapter, and Director.
  - `clip`: one exposed Clip V2 action key; the directed beat carries it and
    the prerequisite's legacy adapter shows it as the base layer at `P62`
    over the script's base (its Puppeteer Constraint), with the clip's
    default fades. `section`: optional mark name of `clip` (the prerequisite's
    Sections rule: from that mark to the next, or to the clip end).
  - `overlay`: one exposed Clip V2 action key whose header `mask` is not
    `full`, played as an overlay layer with the fixed layer `id: "directed"`
    and `seq` = the command's monotonic `seq`, so a repeated command
    re-triggers a one-shot and a held state never fires twice. It is drawn
    after the script's overlays (on top). When the script already declares
    the mixer's maximum of 4 overlays, the directed overlay takes the fourth
    slot and the displaced script overlay fades out: `P62` outranks the
    script band `1..55`, as the directed base already does. A directed beat
    that ends stops emitting the overlay, which fades out by the
    omitted-overlay rule.
  - A displaced script overlay keeps its identity (`id`, `clip`, `section`,
    `seq`) and its played state for the length of the displacement, so the
    prerequisite's impulse idempotency holds (a state repeated across ticks
    never fires twice): when the directed beat ends, a one-shot that
    finished, or would have finished, while displaced stays finished until
    its `seq` changes; a one-shot still inside its span resumes at its
    elapsed time; a looping overlay fades back in. Rejected: treating the
    returning overlay as new (it would replay a finished one-shot from
    `t=0`).
  - When adding a layer would exceed the prerequisite's 32 expanded-instance
    budget, the `directed` overlay is exempt from its "refuse the last
    overlay in array order" rule: the last script overlay is refused
    instead, for the same reason the directed overlay takes the fourth slot.
    Rejected: a fifth mixer slot (changes the prerequisite's preallocated
    slot count and 32-instance budget for one caller); refusing the
    directed overlay whenever 4 script overlays play (the `P62` command
    would silently lose its body half).
  - `clip` supersedes `scenario` and a non-`phone_*` `gesture` in the same
    reply: Go drops those two fields when `clip` is valid. `phone_*`
    gestures keep their reflex-hold semantics and pass through. Rejected:
    playing both (two base authorities in one beat).
  - `gaze`: one of `cursor`, `caret`, `scan`, `up`, `down`,
    `composer-top`, `whiteboard-ask`, or `hud-roster` (narrowed by (2596)).
    `rail-alert` stays out (it needs a rail signal the Director does not
    hold).
  - `expression` and `quip` keep their current rules; `fx`, `prop`,
    `breakout`, `scenario`, and `gesture` stay as the backward-compatible
    legacy vocabulary (T0 additive).
- **(2588) Clip allowlist and catalog scope (announced).** `clip` and
  `overlay` admit only the resolved pack's exposed, loaded `clips_v2.actions`
  keys, under the same local-pack gate as `companionActionCatalog()`
  (`pack.info.Source == "local"` and a local origin; clips exist only in
  local VRM packs, `companion_pack_clip_routes.go` "only local VRM packs carry
  clips"). Sentinels stay passive host clips, and bundled `std:` motions are
  not listed: unpolished stock arm clips are opt-in through exposed pack
  actions (`companion_director.go` vocabulary comment; commit `7881b362c`
  "gate unpolished arm motions at publishers"). Legacy v1 exposed actions
  stay directable as `gesture` IDs. The catalog is built from the pack the
  call resolves (`companionPackFor(call.pack)`), the same pack that supplies
  the persona, not from `companionActivePackID()`; `companionActionCatalog()`
  stays for its other callers.
- **(2589) `pop` normalization and validation (technical).**
  - Go parses the shorthand string or the `{ id, at }` object and always
    publishes the object form, so the frontend handles one shape. Any other
    member (`ttlMs`, `scale`, unknown keys) is dropped: Director pops use the
    preset TTL and scale (`(2578)` defaults), keeping the model's vocabulary
    small.
  - `id` must be in the allowlist of `(2572)`; otherwise the whole `pop` is
    dropped. `at` must be `head`, `side`, or `laptop`; any other value drops
    only `at`, so the pop takes its preset default.
  - The 14 preset IDs live in one Go list beside the catalog code, with a
    parity test that reads the sibling's frontend preset list from the
    embedded assets and fails on any difference. Rejected: parsing the
    frontend module at runtime (a second parser of a JS file for 14 fixed
    IDs).
  - The pack `stickers` IDs come from the sibling's Go manifest parse of
    `stickers` (its Phase 2), read from the in-memory pack.
  - A reply whose only surviving field is `pop` is a valid command (pop
    without speech or body).
  - The Group 1 cue IDs stay in the allowlist as `(2572)` lists them; the
    prompt says those four already fire automatically on mail and agent
    events, so the Director should not repeat them for those events.
- **(2590) `noop` is a first-class answer (technical, implementing owner
  item 5).** The reply `{"noop": true}`, and an empty object `{}`, mean "do
  nothing": nothing is published, the outcome is logged as `noop`, and no
  failure backoff step is added (the quiet backoff in `recordLocked` still
  applies, since a call was spent). `noop: true` beside other fields is still
  a noop (the conservative reading of a contradictory reply). A reply whose
  named fields were all invalid stays "reply discarded" with today's failure
  backoff. Rejected: treating `{}` as a failure (it is the model choosing
  nothing, and penalizing it pushes the model toward noise).
- **(2591) Compact catalog index (technical).**
  - Per exposed Clip V2 action: key, `mask` (the header enum, `custom` for an
    array mask (agents-plugin-tool/internal/wsdashboard/companion_pack_clips_v2.go#L239-L252), `touched` when absent), duration in seconds (header `dur`,
    else manifest `duration_s`, else omitted), `loop` (`effectiveLoop()`),
    sections (the root clip's `["mark", name]` names in step order, first
    occurrence kept, only timing-ID shaped names of at most 64 characters;
    the cached entry also keeps each section's start and end time, from its
    mark to the next mark or the clip end, for the (2593) TTL rule),
    `tags`, and the description cut to 60 runes. One line each, for example
    `wave [upper 1.8s] §enter,peak #greet,happy — waves both hands`.
  - Then the pop vocabulary: pack sticker IDs, then the 14 presets in two
    groups.
  - `tags` is a new optional manifest member on `clips_v2.actions[]`
    entries: at most 8 strings matching `^[a-z][a-z0-9_]{0,23}$`; an invalid
    tag is dropped with a pack clip warning and the entry still loads. Every
    Go manifest write path keeps an entry's `tags`. Rejected: a clip-header
    `tags` field (the header validator rejects unknown header fields, so
    older binaries would disable the clip); deriving tags from the
    description (no structured signal for the model).
  - Built lazily from the in-memory `companionPack` (`catalog`, `clips`, and
    the sticker parse) and cached by `(pack ID, Rev)`, so a director turn
    does no file operation and no clip re-parse (`performance.md`); a pack
    change or revision bump rebuilds it once.
  - Budget: at most 6,000 runes for the catalog block. Over budget, drop
    descriptions first, then cut whole clip lines from the end in catalog
    order and append `(+N more)`. The pop vocabulary is never cut.
  - Prompt order: fixed rules and the `noop` rubric, the vocabulary lists,
    the catalog, then the per-turn part (recent history, `Trigger:`,
    persona, session). Rules plus catalog form a byte-stable block per pack
    revision. The gain is limited: each turn appends to a bounded-rotation
    warm session (up to 20 turns), so the block is cache-friendly only on a
    slot's first turn and is resent on every later turn, at about today's
    cost (up to 64 actions at 80 runes each). The stable order keeps the
    block deterministic and testable; it is not a promised cache saving.
    A Turn-1 catalog with per-turn deltas is the `(1843)` model and stays
    with `261129-research-companion-puppeteer-control-sheet` (follow-up).
    Rejected: moving the catalog into `SystemPrompt`, which keys the warm
    slot and would start a new slot on every pack revision, changing the
    warm-pool lifecycle that owner item 5 keeps.
- **(2592) Anti-repetition history (technical).** An in-memory ring of the
  last 8 published Director commands, each recording its `clip`,
  `section`, `overlay`, `pop` ID, `scenario`, `gesture`, and expression with
  the publish time. Recorded after `PublishCompanionCommand` succeeds (the
  daemon cannot see what the stage rendered). The prompt shows it newest
  first as one line, for example
  `recent: clip:wave 12s ago; pop:sweat 40s ago`, with the rule not to repeat
  a clip or pop listed there unless the moment clearly calls for it. The ring
  clears when the resolved pack or its revision changes and is not persisted.
  Noops are not recorded. Rejected: reading the existing 64-entry command
  replay ring (`companion_command.go`): it mixes every publisher
  (`companion.act`, phone, Brain, Director) and stores serialized payloads,
  so the prompt path would decode JSON per turn and could not tell Director
  commands apart.
- **(2593) TTL for clip commands (technical).** With no `ttl_ms`, the TTL
  comes from the body clip of the command, `clip` first, else `overlay`: for
  a one-shot clip, the span of the named `section` (from its mark to the
  next mark, or to the clip end, the prerequisite's Sections rule) or the
  whole clip's duration when no section is named; for a looping or
  duration-less clip, the existing 6,000 ms default. Then the existing
  `1000..15000` clamp. A given `ttl_ms` wins. The mark times come from the
  cached catalog entry, so this adds no clip parse per turn.
- **(2594) Frontend delivery (technical).**
  - `C.directedCommand` (in `dashboard-companion-scenarios.js`) validates
    the new fields again against the live pack: `clip` and `overlay` through
    the prerequisite's live clip resolver (an unknown key drops the field),
    `section` passed through (the mixer resolves it or plays the whole clip
    with a diagnostic), `gaze` by today's rule, and `pop` as `{ id, at }`
    with timing-ID shaped strings. The patch carries `clip`, `section`,
    `overlay`, and `overlaySeq` on the directed beat; the prerequisite's
    legacy adapter maps them to the base layer and the `directed` overlay
    layer.
  - The stage's `command()` calls `S.rig.pop(directed.pop)` whenever a pop
    survives, independent of `S.runner.acceptsDirect()`: a pop is a pure
    overlay that touches no beat, pose, expression, or gaze (`(2578)`), like
    the sibling's directed cue rule (`(2576)`). It respects the same
    visibility checks as `speak()` (character hidden, rail hidden, document
    hidden). A pop counts as a visible outcome for `command()`'s return value.
  - The new logic stays inside `directedCommand` and the prerequisite's
    adapter module; `dashboard-companion-stage-signals.js` gains only the
    pop call and the return-value term.
- **(2596) Director `gaze` excludes `prop:<id>` (technical).** The stage's
  gaze resolver (`gazeMark` in `dashboard-companion-stage-signals.js`)
  resolves only the timing IDs and landmarks; a `prop:<id>` gaze finds no
  mark there, so a Director `prop:<id>` gaze would be a silent no-op. The
  Director allowlist leaves it out, and `directedCommand` keeps today's
  `prop:<id>` acceptance for other publishers. Rejected: adding a prop gaze
  resolver in this ticket (a stage-signals change in a file with 4,149 bytes
  of headroom, outside the owner's Director scope).
- **(2597) Text catalog beside the Contact Sheet decision (announced).**
  `261129-research-companion-puppeteer-control-sheet` confirmed `(1843)=a`:
  a Contact Sheet image on Turn 1 with an automatic text-only fallback, and
  rejected a text-only Phase 1 without designing that pipeline. This ticket
  builds the compact text catalog owner item 4 prescribes; it is the text
  layer that `(1843)`'s fallback degrades to; the Turn-1-plus-deltas
  delivery is a follow-up with 261129 ((2591)). It neither designs nor
  rejects the Contact Sheet pipeline, which stays with 261129. Not a
  reversal of `(1843)`.
- **(2595) Scope boundary (announced).** `ws/companion.act`
  (`companion_act.go`), the phone daemon commands, and Brain's
  `<<<ACTIONS>>>` catalog stay unchanged: the owner items scope this ticket to
  the Director, and the sibling lists agent access to spawns as out of scope
  (its Constraints). The shared `CompanionCommand` struct gains the new
  members, which those callers leave empty.
- **Obsolete code to retire.** The flat "Custom actions (usable as gesture
  IDs)" block for Clip V2 actions (replaced by the catalog index; legacy v1
  actions keep their `gesture` listing), the v1 reply struct inside
  `parseCompanionReply` (replaced by the new parser, not kept beside it), and
  the "reply discarded" outcome for `{}`.
- **Compatibility verdict: T0, T1 at most, patch-allowed**
  (`ai-docs/manuals/release-compatibility.md`, owner exception `(2518)`,
  clone note `policy.cosmetic-avatar-max-t1`). Per surface:
  - Director reply JSON: produced and parsed inside one daemon binary: T0.
  - `companion-command` SSE members `clip`, `section`, `overlay`, `gaze`,
    `pop`: additive, `omitempty`. A page from an older build still open
    against an upgraded daemon ignores unknown members (`directedCommand`
    reads only named fields) and shows the legacy part of the command: T1
    (display-degraded). A new page against an older daemon gets none: T0.
    The command ring stores serialized payloads in memory only.
  - Manifest `clips_v2.actions[].tags`: an older daemon's entry parser binds
    only its known keys (`companionObject.fields`, release-compatibility
    row 18), so the entry loads without tags: T0 for the read path. An older
    binary's manifest write that re-serializes an entry may drop `tags`: T1
    (cosmetic metadata loss, no crash, no core-store effect).
  - `ws/companion.act`, MCP arguments, and daemon, session, worktree, and
    whiteboard stores: unchanged.

## Constraints

- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Sequencing.** Implementation starts after both prerequisites land
  (`blocked-by`). The worker builds on their landed code: the layered mixer,
  legacy adapter, and directed-beat composition; manifest `stickers`, the
  preset list, and `rigApi.pop`. Where a seam cited here moved, follow the
  prerequisites' code, not this ticket's coordinates.
- **Limiter and lifecycle unchanged.** The 250 ms coalesce, priority
  preemption, cooldown with quiet backoff, hourly cap, busy slot, away gate,
  embodiment-lease drop, self-loop filters, and the warm-pool request shape
  (bounded rotation, 20 turns, 5 min idle TTL, no `SystemPrompt`) stay as
  they are. The only limiter-visible change is that a `noop` adds no failure
  backoff step (2590).
- **`noop` rubric.** The prompt makes `noop` the preferred default for
  routine turns (typos, mundane edits, expected tool calls, ordinary turn
  ends) and asks for a clip, overlay, `pop`, or `quip` only at a genuine
  emotional or contextual turning point: a breakthrough after retries,
  repeated failures, a milestone (commit, merge, finished task), a new
  question for the user, or a notable tone shift in the user's message.
- **Shipped surface.** The Director prompt text in `companion_director*.go`
  ships to a model; follow `ai-docs/manuals/shipped-surface-boundary.md`: no
  ticket stems, decision IDs, repository paths, or internal codenames in it,
  and the PERSONA and SESSION blocks stay delimiter-quoted data
  (`companionQuote`). Catalog descriptions and tags are pack-authored and
  go through `companionQuote` and the existing charset filters.
- **Performance.** Zero file operations per director turn and per SSE
  command; the catalog is rebuilt only on a pack change or revision bump;
  the history ring is a fixed-size in-memory array; the frontend adds no
  per-frame work (a pop is one call per command).
- **Source size and line endings.** Every hand-written source file stays
  strictly under 40,960 bytes and LF-only; never edit `.gitattributes`.
  Measured at `fa960c29c` (raw bytes, zero CR):

  | Edit target (under `agents-plugin-tool/internal/wsdashboard/`) | Bytes | Headroom | Flag |
  |---|---:|---:|---|
  | `companion_director.go` | 39,311 | 1,649 | call-site changes only; move prompt and reply code out |
  | `companion_director_test.go` | 36,479 | 4,481 | update moved-function call sites only; new tests in new files |
  | `assets/dashboard-companion-stage-signals.js` | 36,811 | 4,149 | pop call and return term only |
  | `assets/dashboard-companion-scenarios.js` | 15,784 | 25,176 | `directedCommand` extension |
  | `companion_command.go` | 5,605 | 35,355 | new members and bounds |
  | `companion_pack_clip_v2_catalog.go` | 4,989 | 35,971 | `tags` parse |

  New Go code goes into new files: `companion_director_catalog.go` (catalog
  index, cache, preset list), `companion_director_command.go` (reply parse,
  `pop` / Clip V2 validation, `noop`), `companion_director_prompt.go` (the
  prompt builder moved out of `companion_director.go`), and
  `companion_director_history.go` (the ring), with matching new `_test.go`
  files. Re-measure every target after the prerequisites land; both edit
  `dashboard-companion-stage-signals.js`. The size rule covers source files;
  `ai-docs/manuals/release-compatibility.md` is already 83,051 bytes and
  takes its row append as the sibling tickets do.
- **Out of scope.** `ws/companion.act` and other publishers (2595); a Rig
  Studio editor for `tags` (authored in `pack.json`; the write paths only
  preserve it); vision or thumbnail catalogs
  (`261129-research-companion-puppeteer-control-sheet`); new trigger kinds;
  any change to the sibling's renderer, presets, or cue pass; a `prop:<id>`
  gaze resolver (2596).

## Prior Decisions

- 261206-feat-companion-clip-mark-animnotify-spawn (2026-12-06, Decisions): "The four built-in scenarios become cue entries" — bearing: constrains
- 261129-research-companion-puppeteer-control-sheet (2026-11-29, Confirmed Decisions): "Text-only Phase 1 without designing the Contact Sheet pipeline" — bearing: contradiction-candidate, resolved by (2597) (this catalog is the text fallback layer; the image pipeline stays with 261129)
- 261128-feat-ws-companion-puppeteer-and-full-lead-messenger (2026-11-29, commit): "Added 250ms in-memory coalescing with high-priority preemption/short-cooldown bypass (strictly honoring busy + hourly cap)" — bearing: constrains
- 22fd3ad4a (2026-11-29, commit): "unpinned rings are skipped so the interactive path never touches disk." — bearing: constrains
- 261128-feat-ws-companion-visual-polish-and-metafiction-overlay (2026-11-29, commit): "Wired additive T0 mood (5-axis vector + label) and breakout (bleed/roam/docked + breakout_target) fields into the live Puppeteer/Brain/Director SSE + phone snapshot path with zero extra disk I/O" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Go director, command and catalog files; scenarios and stage assets; two manuals |
| scope.surface | cross-module | Go reply parsing and companion-command SSE feed frontend mixer and pop contracts |
| scope.new_public_symbol | yes | CompanionCommand gains exported Clip, Section, Overlay, Gaze and Pop members |
| scope.new_type_contract | yes | Optional SSE fields, normalized pop object and manifest action tags |
| scope.test_surface | new-files | Phase 1 requires new companion_director_*_test.go files; existing companion_director_test.go and frontend harness reused |
| complexity.reuse_points | confirmed | Read companionActionCatalog, parseCompanionReply, directedCommand and stage command; mixer and pop reuse pending prerequisites |
| complexity.side_effect_risk | moderate | Command normalization, TTL and overlay precedence change cosmetic playback and director backoff |
| risk.correctness | high | Clip precedence, noop distinction, revision cache and overlay sequence interact |
| risk.fit | high | Two unlanded prerequisites supply the adapter, mixer and sticker APIs |
| risk.test | high | Requires Go, Node, browser, parity and file-operation checks across pending integrations |
| risk.security_or_contract | moderate | Pack-authored catalog enters prompts; reply allowlists and additive manifest/SSE contracts require validation |

## Phases

### Phase 1: Go Director — catalog index, reply schema, `pop`/`noop`, history, prompt

Goal: an admitted trigger sends the new prompt (rules and `noop` rubric,
vocabulary, compact catalog, recent history, trigger, persona, session), and
a reply with `clip`, `section`, `overlay`, `gaze`, `pop`, or `noop` is
validated and published (or skipped) per the Decisions, with no file
operation per turn.

- `companion_director_catalog.go`: the cached catalog index per (2591), the
  14-preset list with its parity test, the sticker IDs from the sibling's
  manifest parse, and the allowlists for `clip`, `overlay` (mask not `full`),
  `section` (per clip), `gaze`, and `pop`.
- `companion_pack_clip_v2_catalog.go`: parse `tags` on `clips_v2.actions[]`
  entries (lenient drop with a clip warning); every Go manifest write path
  (Studio sync, clip routes) keeps it.
- `companion_director_command.go`: the reply parser replacing
  `parseCompanionReply` with the new fields, `clip` superseding `scenario`
  and non-`phone_*` `gesture` (2587), `pop` normalization (2589), `noop`
  (2590), and the TTL rule (2593).
- `companion_command.go`: `CompanionCommand` gains `clip`, `section`,
  `overlay`, `gaze` (strings, `omitempty`) and `pop` (`*{ id, at? }`,
  `omitempty`); `normalizeCompanionCommand` bounds each ID to 64 bytes and
  drops a `pop` without `id`.
- `companion_director_history.go`: the ring per (2592).
- `companion_director_prompt.go`: the prompt builder moved out of
  `companion_director.go` with the order, rubric, catalog, and history line;
  `directorRun` handles the `noop` outcome (no publish, no `failedCall`) and
  records published commands.

Verification: new Go tests for the catalog (mask enum and `custom`, duration
source order, sections in step order with duplicates and non-timing-ID
names skipped, tags, 6,000-rune budget with descriptions dropped first then
`(+N more)`, pop vocabulary never cut, cache hit on the same `(ID, Rev)` and
rebuild on a new `Rev`, a non-local pack yielding no clips, std motions
absent); the reply parser (each field valid and invalid, `overlay` with a
`full` mask dropped, a `section` not in the clip dropped, `clip` dropping
`scenario` and non-phone `gesture` but keeping `phone_typing`, `pop`
shorthand and object, unknown `pop.id` dropping the pop, unknown `at`
dropping only `at`, extra `pop` members dropped, pop-only reply valid,
`{"noop":true}` and `{}` as noop, `noop` beside other fields, all-invalid
reply discarded; TTL from a section span, a whole one-shot clip, an
`overlay`-only command, a looping clip's 6,000 ms default, the clamp, and a
given `ttl_ms` winning); `directorRun` with a fake pool (noop publishes nothing and
adds no failure backoff step; a published command lands in the ring; the
prompt shows the ring newest first and the rules-plus-catalog prefix is
byte-identical for two trigger kinds on one pack revision); the preset
parity test; `tags` round trip through a Studio manifest write and an older
manifest without `tags`; a test that a director turn performs no file read
after the first catalog build (counting reader stub). Existing director,
puppeteer, away, mood, and soul prompt tests pass with call sites updated.
`go test ./internal/wsdashboard` passes; every touched file is under 40,960
bytes and LF-only.

### Result (f2b618841) - 2026-12-10

Landed on `impl/develop/cone-wish-move` (`4e9cbfeb2`, `bed05e2ce`, catalog budget repair in `f2b618841`):

- **Catalog** (`companion_director_catalog.go`): `companionDirectorCatalogFor(call.pack)` builds one immutable catalog per `(pack ID, Rev)` from resident pack bytes (one active revision retained; zero file operations on a hit). It applies the `companionActionCatalog()` local gate. It lists exposed, loaded Clip V2 actions with mask, duration, loop, sections with start/end times, tags, and descriptions cut to 60 runes. Legacy v1 actions not owned by v2 get a separate listing. Pack sticker IDs come from `effectiveManifest`. It also holds the 4 cue and 10 accent presets (parity test against the embedded atlas) and the anchors. The whole rendered block is bounded at 6,000 runes: descriptions drop first, then trailing clip lines with `(+N more)`, then trailing legacy lines; the pop vocabulary is never cut.
- **Tags:** `clips_v2.actions[].tags` are parsed leniently: at most 8, `^[a-z][a-z0-9_]{0,23}$`, an invalid tag is dropped with a clip warning, and sentinel tags are ignored. A V2 clip PUT that omits `tags` preserves them, and an explicit `[]` replaces them. Every other writer keeps the raw entry JSON.
- **Reply/command:** `parseCompanionDirectorReply` (`companion_director_command.go`) replaces `parseCompanionReply` and its v1 struct. It adds `clip`, `section`, `overlay` (mask not `full`), `gaze` (8 values) and `pop`. A `pop` may be shorthand or an object, extra members are dropped, an unknown id drops the pop, and an invalid `at` drops only `at`. A valid `clip` drops `scenario` and non-`phone_*` `gesture`. Outcomes are command, noop or discarded. The TTL rule follows (2593). `CompanionCommand` gains `clip`/`section`/`overlay`/`gaze` and `pop *CompanionPop{id, at?}`, all `omitempty`, with 64-byte bounds; a pop without an id is dropped.
- **History** (`companion_director_history.go`): a fixed 8-entry ring with its own mutex. It records only after `PublishCompanionCommand` succeeds, clears on a pack ID or revision change, and renders newest first as `recent: clip:wave 12s ago; pop:sweat 40s ago`.
- **Prompt** (`companion_director_prompt.go`, `companionDirectorPrompt`): the builder moved out of `companion_director.go` (39,293 B to 31,773 B). The order is rules, `noop` rubric and schema, vocabulary (gesture lists legacy-only IDs not already in the catalog), catalog text, then the per-turn history, `Trigger:`, quip language, PERSONA and SESSION. The rules, vocabulary and catalog prefix is byte-stable per pack revision across trigger kinds and languages. The flat Clip V2 "Custom actions" block is retired.
- **`directorRun`:** uses the resolved pack's catalog and `companionAllowedIDs(pack, cat.Legacy)`. Clip V2 keys are no longer gesture IDs; they are directed as `clip`/`overlay`. A noop returns `noop` without publishing and without `failedCall()`, a discard keeps today's failure backoff, and a published command is recorded in the ring. The limiter and warm-pool request shape are unchanged.

Verification (Home Mac, `WS_*`/`WERKSCHAFT_*` stripped; remote `w5090` skipped because it is unreachable from Home Mac):
- `go vet ./internal/wsdashboard`: pass.
- `go test ./internal/wsdashboard -count=1 -timeout=30m`: ok 738.360s at `638ee8376`.
- `go test -race ./internal/wsdashboard -count=1 -timeout=45m`: ok 1529.355s at `638ee8376` (local Mac).
- New tests cover the catalog (mask/duration/sections/tags, budget over the whole block, local gate, cache hit and rebuild, zero traced pack file operations across a warm `directorRun`), the parser and TTL matrix, the fake-pool `directorRun` noop/backoff/ring, the prompt prefix stability, the preset parity, and the tags Studio round trip. Existing director/puppeteer/away/mood/soul tests were updated to the new call sites.
- Every touched source file is under 40,960 bytes and LF-only.

Decisions:
- Empty-string or `null` action fields count as absent, so `{"clip":"","pop":null}` is a noop. This is the same reason `{}` is a noop: the model is choosing nothing. Review lite flagged it as a possible deviation from (2590), and it is kept deliberately and documented in the manual. Only attempted non-empty fields that all fail validation are discarded with backoff.
- Section bounds include marks whose names are excluded from the vocabulary, mirroring the mixer's next-strictly-later-mark rule.

### Phase 2: Frontend delivery, docs, and compatibility row

Depends on Phase 1's SSE members.

- `dashboard-companion-scenarios.js`: extend `directedCommand` per (2594)
  (clip, section, overlay with `overlaySeq` from the payload `seq`, gaze,
  pop), keeping the sibling's directed cue rule.
- The prerequisite's legacy adapter: map a directed beat's `clip` and
  `section` to the base layer and `overlay` to the `directed` overlay layer
  with the (2587) slot rule, for both the classic runner and an active
  `update` script.
- `dashboard-companion-stage-signals.js`: the pop call and return term only.
- Docs: `ai-docs/manuals/companion-pet-rigging.md` (manifest `tags`, the
  Director's catalog and fields, `pop`, `noop`), and the
  release-compatibility row carrying the Compatibility verdict with its
  source citations.

Verification: `node --test` cases for `directedCommand` (each new field
accepted and rejected, `pop` shape, `overlaySeq` from `seq`, pop surviving
when every body field is dropped); adapter tests (directed `clip` and
`section` as the base layer over a script base, the `directed` overlay drawn
last, the fourth-slot rule with 4 script overlays, a displaced looping
overlay fading back in after the beat, a displaced one-shot that finished
during the beat not replaying and one still inside its span resuming at its
elapsed time, the budget refusal hitting the last script overlay rather
than `directed`, a repeated command with a new `seq` re-triggering the
one-shot overlay, the overlay fading out when the beat ends); a stage
test that a command with only `pop` calls `rig.pop` once with `{ id, at }`,
including while `acceptsDirect()` is false, and touches no beat, pose,
expression, or gaze; a browser check through the existing companion test
harness that an SSE `companion-command` with `clip`, `overlay`, and
`pop: { id: "sweat" }` (the normalized SSE shape specified in (2589)) plays the base and overlay layers and pops `sweat` at
`head#side` with no speech bubble when `quip` is empty.
`npm --prefix agents-plugin-tool/frontend run verify` and
`go test ./internal/wsdashboard` pass; every touched source file is under
40,960 bytes and LF-only.

### Result (638ee8376) - 2026-12-10

Landed on `impl/develop/cone-wish-move` (`eec266e94`, `86203b0d6`, `150497fb8`, review repairs `f2b618841` and `638ee8376`):

- **Adapter and mixer** (TS): `LegacyBeat` gains `section`/`overlay`/`overlaySeq`. `adaptLegacyBeat` maps `section` to `base.section` and the overlay to `{ id: "directed", clip, seq }` through a new `resolveOverlay` option. `engine.DIRECTED_OVERLAY_ID` is exported. The layered mixer (`layered-mixer.ts` plus the new `layered-mixer-directed.ts`) draws `directed` last. With 4 script overlays it takes the fourth slot, and the displaced script overlay fades out while keeping its identity and a running clock. When it returns, a finished one-shot (or one that would have finished) stays finished until its seq or identity changes, an in-span one-shot resumes at its elapsed time, and a loop fades back in. The budget priority is base, then directed, then script overlays. The pool size (8), `MAX_OVERLAYS` and the 32-instance budget are unchanged.
- **Host and stage** (JS): `directedCommand` re-validates `clip`/`overlay` against the live pack and passes `section` only when the clip survives. It takes `overlaySeq` from the payload `seq` and accepts a `pop` of `{id, at?}` with timing-ID strings. A command pop wins over a scenario pop. A pop-only command returns a result with empty `beats`. `dashboard-companion-clip-v2.js` delivers the directed clip, section and overlay in both the classic and the `update`-script paths. Script overlays with the reserved id are filtered out and the directed overlay is appended last. Overlay resolution and merged arrays are cached, so unchanged frames allocate nothing new (the performance repair). `dashboard-companion-stage-signals.js` gates `rig.pop` with `speak()`'s visibility checks (character, rail, document), independent of `acceptsDirect()`, and a pop counts in the return value. `dashboard-companion-stage.js` now passes `playing` instead of `basePlaying` in the avatar extra. Without that, partial (scenario-less) directed beats never reached `vrm-avatar.js`; the live browser check exposed it.
- **Docs:** `companion-pet-rigging.md` gains "Body Asset Director catalog and commands" (manifest `tags`, the catalog, reply fields, `noop`). `release-compatibility.md` gains Scenario Sheet row 45 (T0, T1 at most under (2518) / `policy.cosmetic-avatar-max-t1`).

Verification (Home Mac; `w5090` skipped because it is unreachable):
- `npm --prefix agents-plugin-tool/frontend run verify`: 2,889 pass, 3 skipped (existing Playwright-gated), 0 fail at `638ee8376`. `run build`: pass.
- `go test ./internal/wsdashboard -count=1` (it includes the node suites and the new `frontend-companion-director.test.js`): ok 738.360s. `-race`: ok 1529.355s.
- Live browser check `TestCompanionDirectorLayersPopBrowser` (cached Playwright 1.65.2 Chromium with `WS_PLAYWRIGHT_MODULE` set explicitly; it skips in the env-stripped full-package run). PASS at `638ee8376` (9.26s): an SSE command with `clip`, `overlay` and `pop: {id: "sweat"}` plays the base plus the `directed` overlay and pops `sweat` at `head#side`, with no speech bubble.
- New tests cover the adapter (section/overlay/seq, invalid inputs) and the mixer (fourth slot, displaced loop fade-in, a finished one-shot not replaying, an in-span one-shot resuming, budget refusal of the last script overlay, a new seq re-triggering, the overlay fading at beat end). The node tests cover each `directedCommand` field, a pop-only stage command while `acceptsDirect()` is false, the hidden-state pop gates, and reference-stable overlays across frames.
- Every touched source file is under 40,960 bytes and LF-only. `dashboard-companion-stage.js` went from 41,021 B on the base to 40,848 B. `companion-pet-rigging.md` is now 45,449 B and `release-compatibility.md` 101,754 B; both are docs, outside the source-size rule.

Notes: running `node --test .../frontend-companion*.test.js` directly outside the Go harness shows 11 failures that reproduce on unchanged base assets (pre-existing); the Go-run node suites pass.
