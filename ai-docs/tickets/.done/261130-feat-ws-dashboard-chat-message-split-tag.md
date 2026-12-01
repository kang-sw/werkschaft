---
title: "대시보드 채팅·컴패니언 메신저 멀티 버블 분할 (<ws:split/>) 및 선응답 가이드"
related:
  261130-feat-ws-companion-three-tier-activation: established the tier-neutral Brain head rule (messenger <-> avatar head hash invariant) that D5 relies on
  261130-feat-ws-companion-puppeteer-opt-in-override-layers: also rewrites the companionBrainHeadBody guideline block; whichever lands second rebases its guideline lines onto the other
  261127-bug-ws-dashboard-session-reentry-freeze: reworks .centries catch-up and mergeEntries in dashboard-conversation.js, which .reply-batch must keep working with
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0a491070a009ee53
sage-review-completeness-reviewed: 0a491070a009ee53
completed: 2026-11-30
---

# Multi-Bubble Assistant Reply Splitting (`<ws:split/>`) and Companion Brain Reply-First Guidance

## Background

Both the main Werkschaft dashboard conversation view (`#r-convlive` / `#r-entries` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`) and the Companion Brain Messenger (which mounts `/s/<replyId>?frame=1&compact=1` inside `<iframe class="ws-cm-frame">` in `assets/dashboard-companion-messenger-control.js`) currently render each assistant turn's `RingReply` or streaming `lead.Reply` as a single `.msg.fromlead` bubble. Long multi-topic replies or Companion Brain exchanges read as a single dense wall of text rather than natural chat bubbles.

At the same time, Companion Brain turns on non-trivial requests can stall silently while the model reasons before emitting any user-visible text or invoking tools/subagents. Because `wslive`'s `lineAfterReply` (`internal/wslive/state.go:625-640`) already flushes any streamed pre-tool reply via `finishReply("")` into a completed `RingReply` entry before emitting tool/card rows, instructing the Companion Brain to send a brief in-character acknowledgement before calling tools or subagents produces an immediate first chat bubble while work proceeds.

This ticket introduces:
1. A render/projection-time `<ws:split/>` tag splitter shared by both Lead chat and Companion Brain Messenger (streaming and persisted replay), keeping persisted ring entries raw and unchanged.
2. Safe handling of `<ws:split/>` in non-UI reply consumers (rail previews, Puppeteer/Director digests, Copy route, search index).
3. Scoped prompt guidance for hosted non-Brain Leads, Companion Brain common guidelines, and the seven Companion persona presets' `speech_quirks`.

## Decisions

### D1. Single Shared Go Renderer & Projection (`(24)=a`)
- **Decision:** Keep persisted `wslive.RingEntry` (`Kind: wslive.RingReply`) raw with `<ws:split/>` intact inside `Text`. Perform multi-bubble splitting exclusively at render/projection time in a single shared Go pipeline serving both the full Lead conversation view and the Companion Brain Messenger (`/s/<replyId>?frame=1&compact=1` mounted in `<iframe class="ws-cm-frame">`).
- **Rationale:** Storing raw text preserves exact round-trip fidelity (Copy, session handoff carry via `companionCarryHistory` in `internal/wsagent/runner_companion.go:66-89`, and ring history schema) and avoids changing `wslive` ring segmentation, `entryCache` single-keyed ring entry invariants, or turn-folding indices (`conversation_turn_summary.go`). Sharing one Go renderer prevents drift between main chat and compact Messenger views.
- **Rejected alternatives:**
  - *Split at `wslive.finishReply` into multiple `RingReply` entries:* Breaks single-turn/single-reply audit & Copy semantics, complicates streaming-to-finished handoff, and couples persisted storage to presentation splitting.
  - *Client-side JavaScript post-render DOM splitting:* Causes layout flicker during SSE streaming, duplicates markdown/sanitizer boundaries, and breaks SSR parity.

### D2. Literal `<ws:split/>` Tag Syntax & CommonMark-Safe Linear Scanner (`(25)=a`)
- **Decision:** Recognize `<ws:split/>` only when it appears as the sole trimmed content on its own line (at most 3 leading spaces, matching `parseFenceOpen` / `isFenceClose`, so a 4+-space or tab-indented line, which CommonMark may treat as an indented code block, never splits; trailing spaces/tabs/`\r` allowed) **outside** CommonMark fenced code blocks (`` ``` `` or `~~~` with matching fence char and length `>= opening`), exact-count inline backtick spans, and backslash escapes, **before** Markdown conversion. Drop empty or whitespace-only segments after splitting. During live streaming, hold back the trailing unterminated line while, after the same up-to-3 leading spaces, it is a prefix of `<ws:split/>` (e.g., `<`, `<ws:`, `<ws:spl`, `<ws:split/`) or the complete tag (with optional trailing spaces), until a newline arrives or the line diverges. Partial tokens never flicker, and the streaming split of the complete text equals the finished split, except when the final unterminated line is only a tag prefix (e.g. `...\n<ws:`). There the streaming split keeps holding the line back while the finished split shows it as text. This is harmless because the persisted entry replaces the live bubble at turn end.
- **Accepted limitation:** Each segment renders as its own Markdown document, so a footnote `[^n]` or link reference used in one bubble but defined in another renders as literal text. Splitter tests pin this behaviour; the D5 prompt prose stays as confirmed.
- **Rationale:** Requiring `<ws:split/>` on its own line eliminates ambiguity inside prose/URLs and makes streaming prefix holdback localized and cheap. Reusing the linear scanner pattern from `whiteboard_preview.go` (`parseFenceOpen`, `isFenceClose`, `findClosingBackticks`, `isASCIIPunct` in `replacePreviewFragments`) guarantees CommonMark fence/backtick parity without introducing a full AST pre-pass.
- **Rejected alternatives:**
  - *Blank-line or double-newline auto-splitting:* Breaks multi-paragraph markdown replies (lists, headings, code blocks, tables) that belong in one bubble.
  - *Regex replacement across raw markdown:* Falsely splits inside fenced code blocks, inline code spans, or escaped examples like `` `<ws:split/>` `` or `\<ws:split/>`.

### D3. Segment-Indexed HTML Sanitizer Salt & Minimal Streaming/Replay DOM Shape
- **Decision:**
  - **Markdown & ID salt:** Extend `wswhiteboard.RenderText` (or add a salted sibling helper, e.g., `RenderTextWithSalt`) so multi-segment replies pass the segment index (e.g., entry key + segment index) into `convertWith` (`wswhiteboard/markdown.go:326`) and `sanitizeReply` (`wswhiteboard/sanitize.go:153`). The `wbf-` / `wbr-` prefixes hash only the rendered segment text (`markdown.go:308-316`, `sanitize.go:164-170`) and `RenderText` passes an empty salt (`markdown_text.go:62`), so two segments of one reply with byte-identical text (e.g. a repeated footnote-bearing or SVG-bearing bubble) would collide on `wbf-` / `wbr-` IDs; the segment salt makes them unique.
  - **Streaming (`#r-convlive`):** Render split segments inside a keyed container with `data-live-seg="0"`, `"1"`, ... (plus `.is-cont` continuation styling on segments `> 0`) and patch segment nodes by key in `swapConvLive` (`assets/dashboard-conversation.js:223-245`) rather than rebuilding existing unchanged segments via `innerHTML`.
  - **Persisted replay (`#r-entries`):** When a `RingReply` produces 1 segment, keep the existing `<div class="msg fromlead" data-entry="{{.Key}}">` markup unchanged so single-bubble selectors and tests stay untouched. When it produces `>= 2` segments, wrap them in `<div class="reply-batch" data-entry="{{.Key}}" ...>` (mirroring `.user-batch` in `dashboard.tmpl:427`) containing each `.msg.fromlead` segment (`.is-cont` on index `> 0`, each with its own `.bub.md` and `msgacts`).
  - **CSS containment & compact Messenger:** Preserve `.msg.fromlead[data-entry] > .bub.md { contain: paint; }` and also apply `contain: paint` to finished bubbles inside `.reply-batch[data-entry]` (`.reply-batch[data-entry] > .msg.fromlead > .bub.md`). Tighten vertical spacing between `.reply-batch > .msg.fromlead` bubbles and adjust `.is-cont` header/corner radius for both default (`dashboard-conversation.css`) and Messenger (`dashboard-compact.css`) views.
  - **Copy & Whiteboard-Only fold:** Update `entryText(msg)` (`assets/dashboard-conv-navigation.js:160-172`) to index `.msg.fromlead` within `.reply-batch[data-entry]` (matching `.user-batch` indexing) and update `handleEntryText` (`entry_text_route.go:45-46`) to return `ans.Blocks = wswhiteboard.SplitReplySegments(rec.Text)` (or `[rec.Text]` when splitting yields no segment) so Copy on segment `i` copies segment `i`'s raw markdown. Update `wbFoldSync` (`assets/dashboard-whiteboard-only.js:90`) to resolve `[data-entry]` across both standalone `.msg.fromlead[data-entry]` and `.reply-batch[data-entry]`.
- **Rationale:** Keeping 1-segment replies identical in DOM structure avoids churning existing selectors/tests while `.reply-batch[data-entry]` mirrors `.user-batch[data-entry]` so `mergeEntries`, `entryKeys`, `ENTRY_CAP` eviction, and `conversation_turn_summary` `data-replies` keep their one-direct-child-per-`data-entry` invariant. Keyed patching in `swapConvLive` satisfies `ai-docs/manuals/performance.md` (`## Frontend Minimal Updates`, Rule 5).
- **Rejected alternatives:**
  - *Flattening split reply bubbles as direct siblings in `.centries` with synthetic `data-entry` suffixes:* Breaks `entryKeys` / `ENTRY_CAP` counting, `entryText` ring-key lookups, `mergeEntries` key sorting, and `data-replies` turn folding.
  - *Single `msgacts` Copy button for the entire `.reply-batch`:* Prevents copying an individual bubble in a multi-bubble chat exchange and diverges from `.user-batch` per-bubble `msgacts`.

### D4. Non-UI Consumers of `RingReply` Text
- **Decision:** Strip `<ws:split/>` lines in plain-text summary consumers with `StripReplySplitTags`, which drops each real split-tag line and joins the kept segments with a single `"\n"` (each consumer already collapses or cuts at newlines):
  - `railmessages.go` (`lastResult` -> `oneLine(text, railMessageRunes)`)
  - `companion_director.go` (`companionDigestLine` -> `companionFirstLine(rec.Text)`)
  - `companion_puppeteer.go` needs no change: for `wslive.RingReply` it records only a `companionTriggerBrainReply` trigger and reads no reply text (`isPuppeteerSelfRing` only substring-matches Puppeteer markers).
  - `wsconvidx/store.go` (`DisplayText` for `wslive.RingReply`, so conversation search snippets do not surface raw `<ws:split/>` tokens)
  - `wsagent/runner_companion.go` (`companionCarryHistory` keeps raw `rec.Text` intact so a replaced Brain's seeded Messenger ring still renders split bubbles).
- **Rationale:** Raw `<ws:split/>` tokens in rail previews, director/puppeteer digests, or search snippets waste limited rune budgets and look like leaked markup.

### D5. Scoped Prompt Surfaces & Exact Prose (`(27)=a`)
- **Hosted non-Brain Lead only (`internal/wsagent/runner_instructions.go`, `else` branch of `composeLeadInstructions`):**
  Strictly excluded from CLI/terminal `workflow_manual` and from subagent instructions (`composeInstructions`):
  ```text
  Place <ws:split/> on its own line in a reply to render separate chat bubbles when covering distinct topics or separating a status summary from a follow-up question; omit it for single-topic replies and never place it inside code blocks.
  ```
- **Companion Brain common guidelines (`internal/wsdashboard/companion_brain_prompt.go`, inside tier-neutral `Companion Brain guidelines:` in `companionBrainHeadBody` so `messenger <-> avatar` head hash stays invariant):**
  1. Purely functional `<ws:split/>` rule (no rigid bubble-count cap so user custom personas can split freely):
     ```text
     - Place <ws:split/> on its own line to split a single reply into separate Messenger chat bubbles as it streams (never inside code blocks).
     ```
  2. Reply-first / act-fast responsiveness rule (leveraging `wslive` `lineAfterReply` -> `finishReply("")` so a pre-tool reply flushes immediately as a visible bubble while tools/subagents run; note that on pure text-only turns, reasoning models may still complete thinking before emitting tokens):
     ```text
     - For non-trivial requests, avoid stalling silently to think everything through up front: send a brief first reply in character (acknowledging or stating what you will check/do), then invoke tools or subagents and do the deeper analysis once results arrive (unless your Characteristic Sheet favors silent or single-block replies).
     ```
- **Persona presets (`assets/companion/personas/*.json` `speech_quirks`):**
  Plain character-trait prose only (no raw `<ws:split/>` syntax duplication, keeping UI persona previews and Tier-1 `phone_send` natural):
  - `cheeky-imp.json`: `"Tends to split replies into rapid-fire short chat bubbles like an impatient texter — a smug jab first, then the real answer, then a cheeky follow-up or tease."`
  - `chill-buddy.json`: `"Tends to break casual replies into a string of short texting bubbles — quick reaction first, then the main point, then a side note or follow-up."`
  - `loyal-marine.json`: `"Separates a sharp shouted acknowledgement or closing readiness call from the structured debrief into distinct chat bubbles when both appear in one turn."`
  - `lethargic.json`: `"Usually sends one minimal bubble; only occasionally drops a separate short bubble for a sleepy trailing afterthought."`
  - `official-default.json`: `"Keeps replies in a single bubble by default, splitting into separate bubbles only when covering distinct topics."`
  - `crisp-partner.json`: `"Keeps replies in a single tight bubble — never splits a reply into chatty bursts."`
  - `machine-logic.json`: `"Emits each response as a single compact block; never fragments output into multiple chat bubbles."`

### D6. Compatibility Tier (`T1 display-degraded`)
Per `ai-docs/manuals/release-compatibility.md`:
- **Grade:** **T1 display-degraded** (patch-safe).
- **Write path (unchanged in both old and new binaries):** `wslive.State.finishReply` (`internal/wslive/state.go:653-662`) and `wslive.AppendRing` (`internal/wslive/ring.go:175`) persist `RingEntry{Kind: wslive.RingReply, Text: ...}` with raw reply text unchanged; neither old nor new binaries rewrite stored ring entries on read.
- **Old binary reading new data:**
  - Streaming (`wsdashboard/pageview_conversation.go:57-59` -> `render.streaming(lead.Reply.Text)` -> `wswhiteboard.RenderText` with `TextTargets{HTML: false}`, `wswhiteboard/markdown_text.go:52-60` -> `p.Block(s)`): escapes `<ws:split/>` as literal text in the streaming bubble without failing or mutating state.
  - Persisted replay (`wsdashboard/page_regions.go:208-210` -> `renderEntries` -> `cv.markdown(e.Text)` -> `wswhiteboard.RenderText` with `TextTargets{HTML: true}`, `wswhiteboard/markdown_text.go:61-62` -> `wswhiteboard/sanitize.go:153` `sanitizeReply`): a CommonMark raw-HTML tag name cannot contain `:`, so goldmark most likely parses `<ws:split/>` as text and the old binary shows it literally inside a single merged bubble; were it parsed as an element, `sanitizeReply` would strip it as outside `replyElements` (`sanitize.go:130-146`). Either way the bubble is display-degraded only, and stored ring bytes are not modified.
  - Non-UI readers (`wsdashboard/entry_text_route.go:45-46`, `wsdashboard/railmessages.go:97-101`, `wsdashboard/companion_director.go:898-899`): read raw `rec.Text` read-only and never rewrite ring entries.
- **Reopen with new binary:** Reads the untouched raw `RingEntry.Text` from the ring and splits it cleanly into multi-bubble segments.
- **Brain head fingerprint (Phase 3): T0/T2.** Adding the two guideline lines to `companionBrainHeadBody` drifts the Brain head fingerprint, so an existing Brain prompt gets a head swap with its tail preserved, and an older binary swaps back to its own head. This follows the grade 1a4e77b7 recorded for the previous Brain head change. The persona `speech_quirks` edits change preset content, which also feeds the Brain head fingerprint (`companion_persona_test.go:271`), so preset-backed Brains get the same T0/T2 head swap. The hosted non-Brain Lead line is embedded prompt text with no stored cross-version surface.

### D7. Splitter Lives in `wswhiteboard` With the Moved CommonMark Scanner Primitives
- **Decision:** `SplitReplySegments`, `SplitReplySegmentsStreaming` and `StripReplySplitTags` are exported from `wswhiteboard`. The fence and inline-code primitives move there from `wsdashboard/whiteboard_preview.go`, and `replacePreviewFragments` calls the moved versions.
- **Rationale:** `wswhiteboard` already owns the reply Markdown pipeline and the sanitizer salt. `wsdashboard` and `wslive` import it (`wslive/whiteboard_effects.go:13`), and `wsconvidx`, which imports only `wslive` (`wsconvidx/store.go:23`), can import it without a cycle because `wswhiteboard` imports none of `wslive`, `wsconvidx` or `wsdashboard`. Moving the primitives leaves one CommonMark fence/backtick scanner, which is the parity D2 depends on.
- **Rejected:** *`wslive`*: `wswhiteboard`'s salted renderer could not reach it, because `wslive` already imports `wswhiteboard`. *A new leaf package*: it adds a package and still separates the scanner from the renderer it must match. *Copying the primitives and leaving `whiteboard_preview.go` alone*: two fence parsers would drift.

## Constraints

- **Shipped-surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):** Prompt additions in `runner_instructions.go`, `companion_brain_prompt.go`, and `personas/*.json` must remain downstream-first and contain no devenv-only paths, ticket stems, or repository layout references.
- **Frontend performance & file-touch budget (`ai-docs/manuals/performance.md`):**
  - Streaming updates in `#r-convlive` must patch segment elements by `data-live-seg` key (`Frontend Minimal Updates` Rule 5) rather than calling `innerHTML` or recreating unchanged segment DOM nodes on every tick.
  - Preserve `contain: paint` on finished reply bubbles (`Frontend Minimal Updates` Rule 2) while keeping `.d-acts` positioned on `.msg` outside `.bub.md` so paint containment does not clip hover actions.
  - Splitting operates purely in RAM (using existing `entryCache` for finished entries); zero additional file syscalls per render or message.
- **Dashboard visual style (`ai-docs/manuals/dashboard-style.md`):** Keep borderless Material tonal bubble styling (`--wb-card`, `--wb-shadow`, compact `--ws-compact-ai-bg` / `--ws-compact-shadow`); no boxy `1px` borders on split bubbles.
- **Build & test execution (`no-local-go-test-v3-20261116` / `remote-build-w5090`):** Routine `go test` runs on remote `w5090` via `D:/sys_lock.sh remote w5090 run ... --sync ...` rather than locally (local fake `codex.exe` trips Windows V3).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Art

- **CommonMark-safe linear pre-markdown scanner:** `agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go:280-460` (`parseFenceOpen`, `isFenceClose`, `replacePreviewFragments`, `findClosingBackticks`, `isASCIIPunct`).
- **Multi-bubble batch container & Copy indexing:** `.user-batch` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:427`, `dashboard-conversation.css:12`, `pageview_inbox.go:974-995` (`userBlockTexts`), `entry_text_route.go:47-48`, and `dashboard-conv-navigation.js:160-172` (`entryText`).
- **Salted footnote/SVG sanitization:** `wswhiteboard.itemField` (`internal/wswhiteboard/markdown.go:236-242`, `footnoteIDPrefix` at `:308-316`, `sanitizeReply` at `internal/wswhiteboard/sanitize.go:153-175`).
- **Keyed live DOM patching:** `swapConvLive` and `syncCallSummary` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js:169-245`.

## Prior Decisions

- 1a4e77b7 (2026-11-29, commit): "T0/T2 for the Brain head reorder and budget change: the fingerprint drifts, so existing Brain prompts get a head swap with the tail preserved, and an older binary swaps back" — bearing: constrains
- 261130-feat-ws-companion-puppeteer-opt-in-override-layers (2026-11-30, Decisions): "Opt-in Puppeteer Settings UI & config-independent neutral Brain prompt" (rewords the same `companionBrainHeadBody` guideline block, keeps the head hash config-independent) — bearing: constrains
- 0fe2f453 (2026-11-30, commit): "All pre-existing >=40,960 B files shrank vs baseline, all other touched files <40,960 B" and "Lead explicitly accepts MAX_FORCED=6 forced layouts per swap" — bearing: constrains
- 6c4ddb09 (2026-11-29, commit): "Real SSE convlive html root is div.conv.clive[data-phase]; d-turn-live is its descendant, so src.querySelector(\".clive\") on the template fragment is correct." — bearing: constrains
- 1a1ed364 (2026-11-16, commit): "The pill lives outside .bub because a finished reply bubble has contain: paint. Streaming and held bubbles get no pill." — bearing: constrains
- 577fbd10 (2026-11-28, commit): "Promoted companion-work (Brain) to Mobile Full Lead with full Lead workflow manual ... Companion Persona + Soul/Episodes system prompt addendum" — bearing: supports
- 261128-feat-ws-companion-puppeteer-and-full-lead-messenger (2026-11-28, Decisions): "Pure cosmetic stage director: NEVER replies in Messenger, NEVER delegates work, NEVER writes Soul/Episodes memory." — bearing: supports
- 78c13bee (2026-11-29, commit): "Owner settled (1838)=a to preserve Companion Messenger UI chat history across Brain handoffs on an isolated branch and merge post-0.54.0." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wswhiteboard/markdown_text.go, wsdashboard/{railmessages,companion_director,entry_text_route,page_regions,pageview,pageview_conversation}.go, wsdashboard/assets/{dashboard.tmpl,dashboard-conversation.js,dashboard-conv-navigation.js,dashboard-whiteboard-only.js,dashboard-conversation.css,dashboard-compact.css}, wsconvidx/store.go, wsagent/runner_instructions.go, wsdashboard/companion_brain_prompt.go, 7 persona JSON files |
| scope.surface | cross-module | wslive imports wswhiteboard (wslive/whiteboard_effects.go#L13) and wsconvidx imports only wslive (wsconvidx/store.go#L23), so the shared splitter placement spans wswhiteboard, wslive, wsdashboard, wsconvidx, wsagent |
| scope.new_public_symbol | yes | SplitReplySegments, SplitReplySegmentsStreaming, StripReplySplitTags, and a salt field or RenderTextWithSalt; none exist (search for ws:split and SplitReply found nothing outside tickets) |
| scope.new_type_contract | yes | TextTargets.Salt or RenderTextWithSalt signature, SplitReplySegments(text string) []string, ConvEntry reply segment view type, and the .reply-batch DOM contract |
| scope.test_surface | new-files | new splitter and DOM tests planned; existing wsdashboard/companion_persona_test.go, conv-live-harness.cjs, whiteboard_fold_test.go and entry_rows_browser_test.go also need extension |
| complexity.reuse_points | confirmed | whiteboard_preview.go#L280-L460 scanner (read; unexported in wsdashboard, so wslive or wswhiteboard callers need a copy or move), .user-batch pattern in dashboard.tmpl line 427 and entry_text_route.go, userBlockTexts at pageview_inbox.go#L979 |
| complexity.side_effect_risk | high | new .reply-batch wrapper reaches DOM consumers the ticket does not list: dashboard-audit-rows.js#L43 selector omits .reply-batch and dashboard-composer-delivery.js#L139 is user-batch only; swapConvLive currently replaces the whole subtree (dashboard-conversation.js#L242) |
| risk.correctness | high | CommonMark fence and backtick scanning plus streaming prefix holdback must agree between finished and streaming paths and with the Copy index |
| risk.fit | high | Brain head body is also edited by 261130-feat-ws-companion-puppeteer-opt-in-override-layers (pending, unordered), and keyed live patching must fit the existing swapConvLive graft logic and 40960 B asset size limit |
| risk.test | moderate | needs Node DOM and Chromium browser tests on w5090 using the existing live harness, with no local go test run |
| risk.security_or_contract | moderate | sanitizer id salt, persisted RingReply text stays raw, and the Brain head fingerprint changes on Phase 3 (older Brain prompts get a head swap per 1a4e77b7) |

## Phases

### Phase 1: Shared Split Scanner, Salted Markdown Rendering, and Non-UI Cleanup

**Goal:** Implement the shared `<ws:split/>` scanner (both finished and streaming prefix holdback), add segment-indexed ID salting for `wswhiteboard.RenderText`, and strip `<ws:split/>` from non-UI plain-text reply consumers.

**Scope & Behavior:**
- Add the shared Go splitter in `wswhiteboard` (see D7). Move the CommonMark fence/inline-code primitives (`parseFenceOpen`, `isFenceClose`, `findClosingBackticks`, `isASCIIPunct`) from `wsdashboard/whiteboard_preview.go` into `wswhiteboard`, and have `replacePreviewFragments` call them, so one scanner serves both:
  - `SplitReplySegments(text string) []string`: splits on standalone lines that hold `<ws:split/>` with at most 3 leading spaces and optional trailing `' '` / `'\t'` / `'\r'` (D2), ignoring occurrences inside fenced code blocks (` ``` ` / `~~~`), exact-count inline backtick spans, or backslash-escaped sequences; trims/drops empty or whitespace-only segments.
  - Streaming variant (e.g., `SplitReplySegmentsStreaming(text string) []string`): applies the same scanner and additionally holds back the trailing unterminated line while, after up to 3 leading spaces, it is a prefix of `<ws:split/>` (e.g., `<`, `<w`, `<ws`, ..., `<ws:split/`) or the complete tag with optional trailing spaces, until a newline arrives or the line diverges (D2). This prevents partial-tag flicker during SSE streaming and keeps the streaming split of the complete text equal to `SplitReplySegments`, except when the text ends in a bare tag prefix (D2).
  - `StripReplySplitTags(text string) string`: uses the same scanner so `<ws:split/>` inside code blocks stays literal, drops each real split-tag line, and joins the kept non-empty segments with a single `"\n"` (D4).
- Update `wswhiteboard` (`internal/wswhiteboard/markdown_text.go`): add salt support (e.g., `TextTargets.Salt string` or `RenderTextWithSalt`) passed to `convertWith` and `sanitizeReply` so multiple split bubbles from the same reply never collide on `wbf-` footnote IDs or `wbr-` SVG IDs.
- Update non-UI plain-text reply consumers to strip real `<ws:split/>` tags:
  - `internal/wsdashboard/railmessages.go` (`lastResult`)
  - `internal/wsdashboard/companion_director.go` (`companionDigestLine`)
  - `internal/wsconvidx/store.go` (`DisplayText` for `wslive.RingReply`)
  - `companion_puppeteer.go` gets no diff (D4: it reads no reply text).
- `handleEntryText` (`entry_text_route.go`) keeps returning the full `rec.Text` in this phase. The per-segment Copy route lands in Phase 2 with the `.reply-batch` markup and the `entryText` reply index, so Copy never returns only the first segment of a reply that still renders as one bubble.
- Add comprehensive Go unit tests covering: standalone `<ws:split/>` with whitespace/CRLF, up to 3 leading spaces versus 4+-space or tab indentation (no split), fenced code (` ``` ` and `~~~` of varying lengths), inline backticks (1, 2, 3+ ticks), backslash escapes (`\<ws:split/>`), consecutive/leading/trailing `<ws:split/>` dropping empty segments, streaming holdback (`<`, `<ws:`, `<ws:spl`, `<ws:split/`, the indented `  <ws:spl`, and a complete `<ws:split/>` with no trailing newline, both resolving to a split on newline and diverging to `<ws:split/>x`), streaming-versus-finished equality on complete texts that end in a newline, a complete tag, or a diverged line (plus one case pinning the bare-prefix-ending exception), a footnote referenced in one segment and defined in another rendering literally (D2 accepted limitation), non-UI stripping, and `wbf-`/`wbr-` ID uniqueness across byte-identical segments.

**Deferred to Phase 2/3:** HTML template rendering, JS keyed streaming/fold/Copy integration, CSS styling, and prompt/persona updates.

**Verification Boundary:** `go test` on `w5090` for `wswhiteboard`, `wsconvidx`, and the Phase 1 `wsdashboard` non-UI strip and whiteboard-preview unit tests (the preview tests confirm `replacePreviewFragments` behaves the same on the moved primitives).

### Result (a0ea0f2f3) - 2026-11-30

`83f88e2c4`, `34b2c2b1c`, and `a0ea0f2f3` added the shared streaming and finished split scanner, per-segment Markdown and sanitizer IDs, and split-free rail, Director, and search snippets. Boundary trimming preserves indentation and Markdown hard-break spaces. Existing SQLite rows are projected from raw Markdown when building snippets, which preserves old data and avoids a reindex.

The independent lite review identified fenced code inside lists, setext heading boundaries, and snippets from previously indexed replies. `a0ea0f2f3` fixed all three and added regression cases. The full local `wswhiteboard` and `wsconvidx` suites, focused scanner and index race tests, and dashboard Whiteboard preview tests passed.

### Phase 2: Streaming & Replay UI Projection, Keyed DOM Patching, Copy & Whiteboard-Only Fold

**Goal:** Render multi-bubble replies across both Lead chat and Companion Brain Messenger (`data-compact="1"`), with minimal keyed DOM updates during streaming and full compatibility with Copy, `mergeEntries`, `contain: paint`, and Whiteboard-Only turn folding.

**Scope & Behavior:**
- **View models & templates (`pageview.go`, `pageview_conversation.go`, `pageview_session.go`, `page_regions.go`, `assets/dashboard.tmpl`):**
  - Replace `ConversationView.ReplyHTML` with `ConversationView.ReplySegments []template.HTML`, each rendered with `render.streaming(seg)` over `SplitReplySegmentsStreaming(lead.Reply.Text)`.
  - In `renderEntries` (`page_regions.go:185-223`), set the reply entry's `ReplySegments []template.HTML` from `SplitReplySegments(e.Text)`, each rendered by `render.finished` and salted by `(e.Key, segmentIndex)`.
  - In `dashboard.tmpl`:
    - `#r-convlive` (`line 352`): render each streaming segment as `<div class="msg fromlead streaming{{if gt $i 0}} is-cont{{end}}" data-live-seg="{{$i}}">...</div>`, showing the `.mh.conv-row` header on segment 0 (and suppressing or compacting it on `.is-cont` segments) and placing `<span class="caret"></span>` only on the last streaming segment.
    - `entry` (`line 427`): when a `RingReply` has 1 segment, emit the existing `<div class="msg fromlead" data-entry="{{.Key}}" ...>` untouched. When it has `>= 2` segments, emit `<div class="reply-batch" data-entry="{{.Key}}" ...>` containing each `<div class="msg fromlead{{if gt $i 0}} is-cont{{end}}">` with `.bub.md` and `{{template "msgacts" .}}` (preserving `Truncated` ellipsis on the final bubble and `Truncated` badge in `msgacts`).
- **Copy route (`entry_text_route.go`):** `handleEntryText` for `wslive.RingReply` returns `wswhiteboard.SplitReplySegments(rec.Text)`, falling back to `[]string{rec.Text}` when splitting yields no segment, so each bubble's Copy action retrieves only that bubble's raw markdown. This moved here from Phase 1 so the route and the DOM index land together.
- **CSS (`assets/dashboard-conversation.css`, `assets/dashboard-compact.css`):**
  - Style `.reply-batch` (flex column with tighter gap than outer `.conv`, e.g., `4px` vs `10px`), `.reply-batch[data-entry] > .msg.fromlead > .bub.md { contain: paint; }`, and `.msg.fromlead.is-cont` (suppress repeated avatar/lead header row; restore/tighten top-left bubble corner radius).
  - Verify `:root[data-compact="1"]` rules in `dashboard-compact.css` (`align-self: flex-start; max-width: 94%;` on `.msg.fromlead`, `.d-acts` placement, and `.reply-batch` flex alignment inside `.conv`) so Companion Brain Messenger (`ws-cm-frame`) displays split bubbles cleanly at 360px density.
- **JavaScript (`assets/dashboard-conversation.js`, `assets/dashboard-conv-navigation.js`, `assets/dashboard-whiteboard-only.js`):**
  - `swapConvLive` (`dashboard-conversation.js:223-245`): when `#r-convlive` already holds a live reply, patch `[data-live-seg]` elements by key (updating only changed/appended segments and caret placement instead of tearing down unchanged earlier segments), avoiding full subtree DOM replacement per SSE tick.
  - `entryText` (`dashboard-conv-navigation.js:160-172`): index both `.msg.user` (inside `.user-batch`) and `.msg.fromlead` (inside `.reply-batch`) relative to `holder = msg.closest("[data-entry]")` so Copy on any bubble fetches `ans.blocks[index]` accurately.
  - `wbFoldSync` (`dashboard-whiteboard-only.js:90`, plus `wbNodeTouchesFold` at `:42-43`): collect reply sources by `[data-entry]` across `.msg.fromlead[data-entry], .reply-batch[data-entry]` so multi-bubble turns fold and unfold identically to single-bubble turns under Whiteboard-Only mode.
  - `auRenderedEntries` (`dashboard-audit-rows.js:43`): add `.reply-batch` to the source selector beside `.user-batch`, so a multi-bubble reply stays an audit source like a single `.msg` reply. (`lastUserEntry` in `dashboard-composer-delivery.js:139` selects user entries only and needs no change.)

**Deferred to Phase 3:** Agent/Companion Brain system prompt and persona JSON updates.

**Verification Boundary:** `w5090` `go test` on `wsdashboard` (template/region rendering, `entryCache`, Copy route, plus headless browser / Node DOM tests verifying streaming keyed patching without recreating prior segments, persisted `.reply-batch` replay, per-bubble Copy, compact Messenger layout, and `wbFoldSync` turn folding). One handoff test streams a multi-segment reply to completion, then asserts that the persisted `.reply-batch` has the same segment count and boundaries as the final live `[data-live-seg]` set (`SplitReplySegmentsStreaming` on the complete text equals `SplitReplySegments`; the fixture does not end in a bare tag prefix, per D2), and that Copy on each bubble returns the matching `SplitReplySegments` block.

### Result (1d2d97b57) - 2026-11-30

`e82c9bc30` and `696ba6c09` added keyed live updates and one keyed replay batch per split reply, with per-bubble Copy, audit, Whiteboard-Only folding, and compact Messenger layout. The reply template was extracted to reduce `dashboard.tmpl`. Tag-only finished replies retain a hidden replay key. `c2c082db5` preserved the hidden sent-answer node across unchanged updates, and `1d2d97b57` kept paint containment rules for single replies and split batches.

The Go overlay and stream-to-replay tests, Node DOM mutation and Copy tests, and Chromium tests for live streaming, replay, Copy, folding, and compact layout passed locally. Both full Node globs ran with `WS_PLAYWRIGHT_MODULE` unset. The four failures in `*.test.js` and fourteen in `testdata/*.test.cjs` were reproduced on `8f7cc4f3b`.

#### Edition (0c371d890) - 2026-11-30

Restored adjacency between the streamed reply and the activity markup. The reasoning-summary placement assertion and the Chromium and Node split-reply tests passed after this template correction.

### Phase 3: Prompt Surfaces, Persona Quirks, and End-to-End Verification

**Goal:** Teach hosted non-Brain Leads, the Companion Brain, and the seven Companion persona presets when/how to use `<ws:split/>`, plus Companion Brain reply-first responsiveness guidance, with prompt-isolation and fingerprint tests.

**Scope & Behavior:**
- **Hosted non-Brain Lead (`internal/wsagent/runner_instructions.go`):**
  In the `else` branch of `composeLeadInstructions` (`lines 87-89`, non-Brain hosted leads only — never in CLI `workflow_manual` and never in `composeInstructions` for subagents), append the line below, guarded explicitly on `rec.CompanionRole != companionRoleWork`. The `else` branch alone also runs for a Brain whose `CompanionSystemPrompt` is empty, and the guard keeps the split line out of that case too:
  `Place <ws:split/> on its own line in a reply to render separate chat bubbles when covering distinct topics or separating a status summary from a follow-up question; omit it for single-topic replies and never place it inside code blocks.`
- **Companion Brain common guidelines (`internal/wsdashboard/companion_brain_prompt.go`):**
  Inside `Companion Brain guidelines:` in `companionBrainHeadBody` (`lines 42-49`, tier-neutral so `messenger <-> avatar` switches keep the same head hash), add:
  - `- Place <ws:split/> on its own line to split a single reply into separate Messenger chat bubbles as it streams (never inside code blocks).`
  - `- For non-trivial requests, avoid stalling silently to think everything through up front: send a brief first reply in character (acknowledging or stating what you will check/do), then invoke tools or subagents and do the deeper analysis once results arrive (unless your Characteristic Sheet favors silent or single-block replies).`
- **Persona presets (`internal/wsdashboard/assets/companion/personas/*.json`):**
  Append the owner-confirmed plain-prose trait sentence (no raw `<ws:split/>` tag duplication) to `speech_quirks` in all seven presets:
  - `cheeky-imp.json`: `"Tends to split replies into rapid-fire short chat bubbles like an impatient texter — a smug jab first, then the real answer, then a cheeky follow-up or tease."`
  - `chill-buddy.json`: `"Tends to break casual replies into a string of short texting bubbles — quick reaction first, then the main point, then a side note or follow-up."`
  - `loyal-marine.json`: `"Separates a sharp shouted acknowledgement or closing readiness call from the structured debrief into distinct chat bubbles when both appear in one turn."`
  - `lethargic.json`: `"Usually sends one minimal bubble; only occasionally drops a separate short bubble for a sleepy trailing afterthought."`
  - `official-default.json`: `"Keeps replies in a single bubble by default, splitting into separate bubbles only when covering distinct topics."`
  - `crisp-partner.json`: `"Keeps replies in a single tight bubble — never splits a reply into chatty bursts."`
  - `machine-logic.json`: `"Emits each response as a single compact block; never fragments output into multiple chat bubbles."`
- **Tests:**
  - Verify `composeLeadInstructions` includes the split line for hosted non-Brain Leads, excludes it for Companion Brain (`companionRoleWork`, including one with an empty `CompanionSystemPrompt`), and `composeInstructions` / CLI `workflow_manual` exclude it.
  - Verify `BuildCompanionBrainSystemPrompt` includes both new guideline lines, keeps `messenger <-> avatar` head fingerprint invariant, and remains well within `CompanionLaunchSheetBudgetBytes`.
  - Verify all 7 persona JSON files parse cleanly and carry their expected `speech_quirks` prose without raw `<ws:split/>` syntax.

**Verification Boundary:** Full `wsagent` and `wsdashboard` Go test suites (including browser/Node DOM tests) executed on `w5090` via `D:/sys_lock.sh remote w5090 run`, confirming all existing and new tests pass.

### Result (de8e73191) - 2026-11-30

`746b02163` added the exact hosted Lead and Companion Brain guidance and the seven preset traits. `de8e73191` updated four hosted launch transcript fixtures to cover the new paragraph. Tests exercise the CLI and subagent exclusions, the Brain behavior with an empty prompt, the equal Messenger and Avatar head fingerprints, and the launch budget.

The lead authorized verification on macOS using cached Chromium and Windows-targeted vet. Full `wswhiteboard` and `wsconvidx` passed. Full `wsagent` passed before the final template correction. Two account-slot tests failed on its rerun, then passed three isolated runs on the branch and baseline. Focused feature and race checks, the daemon build, and Windows-targeted vet passed. The source audit checked 44 hand-authored files. All met the size budget, with zero new `:has(` selectors.

The six Chromium-enabled dashboard shards reported 51 failing tests. Targeted comparisons on `8f7cc4f3b` reproduced 46 by name. Four passed in isolation on the branch (`TestPlanUsageAgyActivityDoesNotWaitForStoreLock`, `TestCompanionVrmSwapDizzyBrowser`, `TestConversationScrollBrowser`, and `TestTreeRowsBrowser`). The remaining failure was the reply markup adjacency regression fixed in `0c371d890`. The final focused dashboard run passed, including reasoning-summary placement, live split updates, replay, per-bubble Copy, Whiteboard-Only folding, compact Messenger layout, and Companion prompt and preset checks.
