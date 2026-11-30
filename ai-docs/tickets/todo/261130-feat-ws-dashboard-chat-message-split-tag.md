---
title: "대시보드 채팅·컴패니언 메신저 멀티 버블 분할 (<ws:split/>) 및 선응답 가이드"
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
- **Decision:** Recognize `<ws:split/>` only when it appears as the sole trimmed content on its own line (optional leading/trailing spaces/tabs) **outside** CommonMark fenced code blocks (`` ``` `` or `~~~` with matching fence char and length `>= opening`), exact-count inline backtick spans, and backslash escapes, **before** Markdown conversion. Drop empty or whitespace-only segments after splitting. During live streaming, hold back a trailing incomplete tag prefix (about 16 bytes, e.g., `<`, `<ws:`, `<ws:spl`, `<ws:split/`) at line start so partial tokens never flicker before the tag closes or diverges.
- **Rationale:** Requiring `<ws:split/>` on its own line eliminates ambiguity inside prose/URLs and makes streaming prefix holdback localized and cheap. Reusing the linear scanner pattern from `whiteboard_preview.go` (`parseFenceOpen`, `isFenceClose`, `findClosingBackticks`, `isASCIIPunct` in `replacePreviewFragments`) guarantees CommonMark fence/backtick parity without introducing a full AST pre-pass.
- **Rejected alternatives:**
  - *Blank-line or double-newline auto-splitting:* Breaks multi-paragraph markdown replies (lists, headings, code blocks, tables) that belong in one bubble.
  - *Regex replacement across raw markdown:* Falsely splits inside fenced code blocks, inline code spans, or escaped examples like `` `<ws:split/>` `` or `\<ws:split/>`.

### D3. Segment-Indexed HTML Sanitizer Salt & Minimal Streaming/Replay DOM Shape
- **Decision:**
  - **Markdown & ID salt:** Extend `wswhiteboard.RenderText` (or add a salted sibling helper, e.g., `RenderTextWithSalt`) so multi-segment replies pass the segment index (e.g., entry key + segment index) into `convertWith` (`wswhiteboard/markdown.go:326`) and `sanitizeReply` (`wswhiteboard/sanitize.go:153`). Otherwise two segments in the same reply that each define `[^1]` or duplicate SVG `id`s would hash only `s` and collide on `wbf-` / `wbr-` IDs (`markdown.go:308-316`, `sanitize.go:170`).
  - **Streaming (`#r-convlive`):** Render split segments inside a keyed container with `data-live-seg="0"`, `"1"`, ... (plus `.is-cont` continuation styling on segments `> 0`) and patch segment nodes by key in `swapConvLive` (`assets/dashboard-conversation.js:223-245`) rather than rebuilding existing unchanged segments via `innerHTML`.
  - **Persisted replay (`#r-entries`):** When a `RingReply` produces 1 segment, keep the existing `<div class="msg fromlead" data-entry="{{.Key}}">` markup unchanged so single-bubble selectors and tests stay untouched. When it produces `>= 2` segments, wrap them in `<div class="reply-batch" data-entry="{{.Key}}" ...>` (mirroring `.user-batch` in `dashboard.tmpl:427`) containing each `.msg.fromlead` segment (`.is-cont` on index `> 0`, each with its own `.bub.md` and `msgacts`).
  - **CSS containment & compact Messenger:** Preserve `.msg.fromlead[data-entry] > .bub.md { contain: paint; }` and also apply `contain: paint` to finished bubbles inside `.reply-batch[data-entry]` (`.reply-batch[data-entry] > .msg.fromlead > .bub.md`). Tighten vertical spacing between `.reply-batch > .msg.fromlead` bubbles and adjust `.is-cont` header/corner radius for both default (`dashboard-conversation.css`) and Messenger (`dashboard-compact.css`) views.
  - **Copy & Whiteboard-Only fold:** Update `entryText(msg)` (`assets/dashboard-conv-navigation.js:160-172`) to index `.msg.fromlead` within `.reply-batch[data-entry]` (matching `.user-batch` indexing) and update `handleEntryText` (`entry_text_route.go:45-46`) to return `ans.Blocks = splitReplyBlocks(rec.Text)` (or `[rec.Text]` when single-segment) so Copy on segment `i` copies segment `i`'s raw markdown. Update `wbFoldSync` (`assets/dashboard-whiteboard-only.js:90`) to resolve `[data-entry]` across both standalone `.msg.fromlead[data-entry]` and `.reply-batch[data-entry]`.
- **Rationale:** Keeping 1-segment replies identical in DOM structure avoids churning existing selectors/tests while `.reply-batch[data-entry]` mirrors `.user-batch[data-entry]` so `mergeEntries`, `entryKeys`, `ENTRY_CAP` eviction, and `conversation_turn_summary` `data-replies` keep their one-direct-child-per-`data-entry` invariant. Keyed patching in `swapConvLive` satisfies `ai-docs/manuals/performance.md` (`## Frontend Minimal Updates`, Rule 5).
- **Rejected alternatives:**
  - *Flattening split reply bubbles as direct siblings in `.centries` with synthetic `data-entry` suffixes:* Breaks `entryKeys` / `ENTRY_CAP` counting, `entryText` ring-key lookups, `mergeEntries` key sorting, and `data-replies` turn folding.
  - *Single `msgacts` Copy button for the entire `.reply-batch`:* Prevents copying an individual bubble in a multi-bubble chat exchange and diverges from `.user-batch` per-bubble `msgacts`.

### D4. Non-UI Consumers of `RingReply` Text
- **Decision:** Strip `<ws:split/>` lines (joining remaining segments with single spaces or newlines as appropriate) in plain-text summary consumers:
  - `railmessages.go` (`lastResult` -> `oneLine(text, railMessageRunes)`)
  - `companion_director.go` (`companionDigestLine` -> `companionFirstLine(rec.Text)`)
  - `companion_puppeteer.go` (audit/verify no raw `<ws:split/>` leakage if any text preview is added)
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
  - Persisted replay (`wsdashboard/page_regions.go:208-210` -> `renderEntries` -> `cv.markdown(e.Text)` -> `wswhiteboard.RenderText` with `TextTargets{HTML: true}`, `wswhiteboard/markdown_text.go:61-62` -> `wswhiteboard/sanitize.go:153` `sanitizeReply`): strips the unknown `<ws:split/>` HTML element outside `replyElements` (`sanitize.go:130-146`) and renders a single merged bubble without modifying stored ring bytes.
  - Non-UI readers (`wsdashboard/entry_text_route.go:45-46`, `wsdashboard/railmessages.go:97-101`, `wsdashboard/companion_director.go:898-899`): read raw `rec.Text` read-only and never rewrite ring entries.
- **Reopen with new binary:** Reads the untouched raw `RingEntry.Text` from the ring and splits it cleanly into multi-bubble segments.

## Constraints

- **Shipped-surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):** Prompt additions in `runner_instructions.go`, `companion_brain_prompt.go`, and `personas/*.json` must remain downstream-first and contain no devenv-only paths, ticket stems, or repository layout references.
- **Frontend performance & file-touch budget (`ai-docs/manuals/performance.md`):**
  - Streaming updates in `#r-convlive` must patch segment elements by `data-live-seg` key (`Frontend Minimal Updates` Rule 5) rather than calling `innerHTML` or recreating unchanged segment DOM nodes on every tick.
  - Preserve `contain: paint` on finished reply bubbles (`Frontend Minimal Updates` Rule 2) while keeping `.d-acts` positioned on `.msg` outside `.bub.md` so paint containment does not clip hover actions.
  - Splitting operates purely in RAM (using existing `entryCache` for finished entries); zero additional file syscalls per render or message.
- **Dashboard visual style (`ai-docs/manuals/dashboard-style.md`):** Keep borderless Material tonal bubble styling (`--wb-card`, `--wb-shadow`, compact `--ws-compact-ai-bg` / `--ws-compact-shadow`); no boxy `1px` borders on split bubbles.
- **Build & test execution (`no-local-go-test-v3-20261116` / `remote-build-w5090`):** Routine `go test` runs on remote `w5090` via `D:/sys_lock.sh remote w5090 run ... --sync ...` rather than locally (local fake `codex.exe` trips Windows V3).

## Prior Art

- **CommonMark-safe linear pre-markdown scanner:** `agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go:280-460` (`parseFenceOpen`, `isFenceClose`, `replacePreviewFragments`, `findClosingBackticks`, `isASCIIPunct`).
- **Multi-bubble batch container & Copy indexing:** `.user-batch` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:427`, `dashboard-conversation.css:12`, `pageview_inbox.go:974-995` (`userBlockTexts`), `entry_text_route.go:47-48`, and `dashboard-conv-navigation.js:160-172` (`entryText`).
- **Salted footnote/SVG sanitization:** `wswhiteboard.itemField` (`internal/wswhiteboard/markdown.go:236-242`, `footnoteIDPrefix` at `:308-316`, `sanitizeReply` at `internal/wswhiteboard/sanitize.go:153-175`).
- **Keyed live DOM patching:** `swapConvLive` and `syncCallSummary` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js:169-245`.

## Phases

### Phase 1: Shared Split Scanner, Salted Markdown Rendering, and Non-UI Cleanup

**Goal:** Implement the shared `<ws:split/>` scanner (both finished and streaming prefix holdback), add segment-indexed ID salting for `wswhiteboard.RenderText`, and strip `<ws:split/>` from non-UI plain-text reply consumers.

**Scope & Behavior:**
- Add a shared Go splitter (e.g., in a shared package reachable by both `wsdashboard` and `wsconvidx`, or in `wswhiteboard` / `wslive` depending on package layering — verify import graph so no cycles occur):
  - `SplitReplySegments(text string) []string`: splits on standalone lines whose trimmed content (`' '` / `'\t'` / `'\r'`) equals `<ws:split/>`, ignoring occurrences inside fenced code blocks (` ``` ` / `~~~`), exact-count inline backtick spans, or backslash-escaped sequences; trims/drops empty or whitespace-only segments.
  - Streaming variant (e.g., `SplitReplySegmentsStreaming(text string) []string`): applies the same scanner and additionally holds back a trailing line-start prefix of `<ws:split/>` (up to ~16 bytes: e.g., `<`, `<w`, `<ws`, ..., `<ws:split/`) when at EOF without a newline or complete tag, preventing partial-tag flicker during SSE streaming.
  - Plain-text strip helper (e.g., `StripReplySplitTags(text string) string`) using the same scanner so `<ws:split/>` inside code blocks stays literal while real split tags collapse cleanly to spaces/newlines.
- Update `wswhiteboard` (`internal/wswhiteboard/markdown_text.go`): add salt support (e.g., `TextTargets.Salt string` or `RenderTextWithSalt`) passed to `convertWith` and `sanitizeReply` so multiple split bubbles from the same reply never collide on `wbf-` footnote IDs or `wbr-` SVG IDs.
- Update non-UI plain-text reply consumers to strip real `<ws:split/>` tags:
  - `internal/wsdashboard/railmessages.go` (`lastResult`)
  - `internal/wsdashboard/companion_director.go` (`companionDigestLine`)
  - `internal/wsdashboard/companion_puppeteer.go` (confirm `isPuppeteerSelfRing` / ring observation remains safe; no raw tag leakage)
  - `internal/wsconvidx/store.go` (`DisplayText` for `wslive.RingReply`)
- Update `internal/wsdashboard/entry_text_route.go` (`handleEntryText` for `wslive.RingReply`): return `SplitReplySegments(rec.Text)` when `>= 1` segment (falling back to `[]string{rec.Text}` if splitting yields empty) so each bubble's Copy action retrieves only that bubble's raw markdown.
- Add comprehensive Go unit tests covering: standalone `<ws:split/>` with whitespace/CRLF, fenced code (` ``` ` and `~~~` of varying lengths), inline backticks (1, 2, 3+ ticks), backslash escapes (`\<ws:split/>`), consecutive/leading/trailing `<ws:split/>` dropping empty segments, streaming partial-tag holdback (`<`, `<ws:`, `<ws:spl`, `<ws:split/`), non-UI stripping, `entry_text_route` multi-block responses, and `wbf-`/`wbr-` ID uniqueness across segments.

**Deferred to Phase 2/3:** HTML template rendering, JS keyed streaming/fold/Copy integration, CSS styling, and prompt/persona updates.

**Verification Boundary:** `go test` on `w5090` for `wswhiteboard`, `wsconvidx`, and the Phase 1 `wsdashboard` scanner/route/preview unit tests.

### Phase 2: Streaming & Replay UI Projection, Keyed DOM Patching, Copy & Whiteboard-Only Fold

**Goal:** Render multi-bubble replies across both Lead chat and Companion Brain Messenger (`data-compact="1"`), with minimal keyed DOM updates during streaming and full compatibility with Copy, `mergeEntries`, `contain: paint`, and Whiteboard-Only turn folding.

**Scope & Behavior:**
- **View models & templates (`pageview.go`, `pageview_conversation.go`, `pageview_session.go`, `page_regions.go`, `assets/dashboard.tmpl`):**
  - Replace single `ConversationView.ReplyHTML` (or add `ReplySegments []template.HTML`) rendered with `render.streaming(seg)` over `SplitReplySegmentsStreaming(lead.Reply.Text)`.
  - In `renderEntries` (`page_regions.go:185-223`), render `e.ReplySegments []ReplySegmentView` (or `[]template.HTML`) via `SplitReplySegments(e.Text)` and `render.finished` salted by `(e.Key, segmentIndex)`.
  - In `dashboard.tmpl`:
    - `#r-convlive` (`line 352`): render each streaming segment as `<div class="msg fromlead streaming{{if gt $i 0}} is-cont{{end}}" data-live-seg="{{$i}}">...</div>`, showing the `.mh.conv-row` header on segment 0 (and suppressing or compacting it on `.is-cont` segments) and placing `<span class="caret"></span>` only on the last streaming segment.
    - `entry` (`line 427`): when a `RingReply` has 1 segment, emit the existing `<div class="msg fromlead" data-entry="{{.Key}}" ...>` untouched. When it has `>= 2` segments, emit `<div class="reply-batch" data-entry="{{.Key}}" ...>` containing each `<div class="msg fromlead{{if gt $i 0}} is-cont{{end}}">` with `.bub.md` and `{{template "msgacts" .}}` (preserving `Truncated` ellipsis on the final bubble and `Truncated` badge in `msgacts`).
- **CSS (`assets/dashboard-conversation.css`, `assets/dashboard-compact.css`):**
  - Style `.reply-batch` (flex column with tighter gap than outer `.conv`, e.g., `4px` vs `10px`), `.reply-batch[data-entry] > .msg.fromlead > .bub.md { contain: paint; }`, and `.msg.fromlead.is-cont` (suppress repeated avatar/lead header row; restore/tighten top-left bubble corner radius).
  - Verify `:root[data-compact="1"]` rules in `dashboard-compact.css` (`align-self: flex-start; max-width: 94%;` on `.msg.fromlead`, `.d-acts` placement, and `.reply-batch` flex alignment inside `.conv`) so Companion Brain Messenger (`ws-cm-frame`) displays split bubbles cleanly at 360px density.
- **JavaScript (`assets/dashboard-conversation.js`, `assets/dashboard-conv-navigation.js`, `assets/dashboard-whiteboard-only.js`):**
  - `swapConvLive` (`dashboard-conversation.js:223-245`): when `#r-convlive` already holds a live reply, patch `[data-live-seg]` elements by key (updating only changed/appended segments and caret placement instead of tearing down unchanged earlier segments), avoiding full subtree DOM replacement per SSE tick.
  - `entryText` (`dashboard-conv-navigation.js:160-172`): index both `.msg.user` (inside `.user-batch`) and `.msg.fromlead` (inside `.reply-batch`) relative to `holder = msg.closest("[data-entry]")` so Copy on any bubble fetches `ans.blocks[index]` accurately.
  - `wbFoldSync` (`dashboard-whiteboard-only.js:90`, plus `wbNodeTouchesFold` at `:42-43`): collect reply sources by `[data-entry]` across `.msg.fromlead[data-entry], .reply-batch[data-entry]` so multi-bubble turns fold and unfold identically to single-bubble turns under Whiteboard-Only mode.

**Deferred to Phase 3:** Agent/Companion Brain system prompt and persona JSON updates.

**Verification Boundary:** `w5090` `go test` on `wsdashboard` (template/region rendering, `entryCache`, Copy route, plus headless browser / Node DOM tests verifying streaming keyed patching without recreating prior segments, persisted `.reply-batch` replay, per-bubble Copy, compact Messenger layout, and `wbFoldSync` turn folding).

### Phase 3: Prompt Surfaces, Persona Quirks, and End-to-End Verification

**Goal:** Teach hosted non-Brain Leads, the Companion Brain, and the seven Companion persona presets when/how to use `<ws:split/>`, plus Companion Brain reply-first responsiveness guidance, with prompt-isolation and fingerprint tests.

**Scope & Behavior:**
- **Hosted non-Brain Lead (`internal/wsagent/runner_instructions.go`):**
  In the `else` branch of `composeLeadInstructions` (`lines 87-89`, non-Brain hosted leads only — never in CLI `workflow_manual` and never in `composeInstructions` for subagents), append:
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
  - Verify `composeLeadInstructions` includes the split line for hosted non-Brain Leads, excludes it for Companion Brain (`companionRoleWork`), and `composeInstructions` / CLI `workflow_manual` exclude it.
  - Verify `BuildCompanionBrainSystemPrompt` includes both new guideline lines, keeps `messenger <-> avatar` head fingerprint invariant, and remains well within `CompanionLaunchSheetBudgetBytes`.
  - Verify all 7 persona JSON files parse cleanly and carry their expected `speech_quirks` prose without raw `<ws:split/>` syntax.

**Verification Boundary:** Full `wsagent` and `wsdashboard` Go test suites (including browser/Node DOM tests) executed on `w5090` via `D:/sys_lock.sh remote w5090 run`, confirming all existing and new tests pass.
