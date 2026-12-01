---
title: "일반 대화 및 컴패니언 메신저 <ws:view> 렌더링 확장"
blocked-by: 261201-feat-ws-whiteboard-view-dsl#1
related:
  261201-feat-ws-whiteboard-view-dsl: prerequisite (Phase 1 ships the shared <ws:view> inert capture parser, sandboxed framedDoc, and ws-view.js/ws-view.css runtime; kept untouched)
  261201-feat-ws-unified-wref-syntax: prerequisite (Phase 2 supplies the shared <ws:wref> resolver, board cache invalidation, and doc-frame navigation forwarding)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f8c34cdc9e6dfb79
sage-review-completeness-reviewed: f8c34cdc9e6dfb79
completed: 2026-12-01
---

# Extend `<ws:view>` Rendering to Dashboard Chat and Companion Brain Messenger

## Background

`261201-feat-ws-whiteboard-view-dsl` Phase 1 introduces the `<ws:view>` interactive panel DSL (`<v:mermaid>`, `<v:node>`, `<v:scene>`, `<v:beat>`, layout/tabs/cards, and reactive `<v:trigger>`/`<v:when>`) scoped strictly to `<wb:panel>` whiteboard frames. Outside the whiteboard, completed assistant replies in normal dashboard conversation streams and in the active Companion Brain Messenger still render Markdown and Mermaid without `<ws:view>` support.

Because the active Companion Brain Messenger embeds the live session page in compact mode (`/s/<replyId>?frame=1&compact=1` inside `<iframe class="ws-cm-frame">`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js:242-248`), extending the shared Go completed-reply renderer and host conversation frame runtime brings interactive `<ws:view>` diagrams and structured views to both normal dashboard chat (lead and worker session pages) and the Companion Brain Messenger from one codebase.

## Decisions

- **Confirmed scope (`(99)=a`):**
  - Extend `<ws:view>` compilation and rendering to:
    1. Completed normal dashboard chat replies (lead and worker session pages rendered through `wswhiteboard.RenderText`, called from the `finished`/`streaming` closures of `replyRenderUnder`, `pageview_conversation.go:40-56`, and from `renderEntries`, `page_regions.go:212-229`), and
    2. Active Companion Brain Messenger (which mounts `/s/<replyId>?frame=1&compact=1` via `mountBrainFrame` at `dashboard-companion-messenger-control.js:242-248` and inherits the same server renderer).
  - **Out of scope / rejected:**
    - Deprecated legacy Companion phone-thread JavaScript renderer (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-md.js`; still loaded, `pages.go:188`, but used only on the legacy `/phone/*` fallback when the Brain route answers 404, `dashboard-companion-messenger-control.js:204,320-322`).
    - Streaming/partial replies: matching existing Mermaid behavior (`pageview_conversation.go:23-56`), `<ws:view>` compiles **only** on completed replies (`TextTargets.HTML: true`) so unclosed tags never break or thrash live streaming ticks.
    - Ordinary parent-session mail entries (`dashboard.tmpl:441`, `peermailentry` / `mailline` with escaped body).
    - Modifying `261201-feat-ws-whiteboard-view-dsl` Phase 1 (landed and closed in `.done/`; its panel-only compilation (87) stays as shipped for whiteboard panels).

- **Reuse of `261201-feat-ws-whiteboard-view-dsl` & `261201-feat-ws-unified-wref-syntax` primitives (`(99)=a`):**
  - Reuse the `<ws:view>` inert capture parser (`wsViewParser` / `wsViewRenderer`, `wswhiteboard/ws_view.go`; registered only by `blockMarkdown(p, true, true)` via `panelMarkdown`, `markdown.go:141-144,200`, so `RenderText` — which uses `rawMarkdown`, `markdown_text.go:66` — does not capture it today), sandboxed `framedDoc` (unexported `(*pageData).framedDoc`, `render.go:752`, sandbox constant `frameSandbox = "allow-scripts allow-popups allow-popups-to-escape-sandbox"` at `render.go:798`, no `allow-same-origin`; it injects the view assets only when `entry != "" && p.hasView`, `render.go:760,775,778`, so topic frames and `RenderText` never receive them today), and `ws-view.js` / `ws-view.css` runtime (`wswhiteboard/assets/`, served by `FrameAsset` under `wb-ws-view-<hash>` names, `render.go:246-249,691-705`) delivered by `261201-feat-ws-whiteboard-view-dsl` Phase 1.
  - Reuse the shared `<ws:wref>` resolver and cache invalidation from `261201-feat-ws-unified-wref-syntax` Phase 2 (landed: `TextTargets.References`, `markdown_text.go:10`; `replyMarkdown(root, replyID, references...)`, `pageview_conversation.go:31`, fed `page.References` at `page_reader.go:481` and `pageview_session.go:345,393`; reply dependencies in `boardNavigationKey`, `conversation_board_navigation.go:134-152`, consumed by `entryCacheKey`, `entry_cache.go:54`) inside chat `<ws:view>` blocks: resolve against the **owning session's** board when present, emit muted non-navigating labels for board-less sessions, and never resolve against whichever unrelated board happens to be open in another panel.

- **Compatibility tier — T1 (display-degraded, patch-safe):**
  - Per `ai-docs/manuals/release-compatibility.md`, `wslive` ring records (`RingReply` in `wslive/state.go`, `wslive/ring.go`) persist raw reply markdown unchanged; conversation replay always recompiles from retained reply source (`page_regions.go:212-229`) and never persists derived `<iframe>` HTML.
  - Older binaries without chat `<ws:view>` compilation render retained replies without compiling `<ws:view>`, displaying uncompiled source text without corrupting or rewriting stored transcript data (**T1 display-degraded**).

- **(125) Opt-in compile surface — a `TextTargets.ViewKey string` field:** `wswhiteboard.TextTargets` gains `ViewKey`; a non-empty value, honored only together with `HTML: true`, makes `RenderText` parse with a reply pipeline that also registers `wsViewParser`/`wsViewRenderer` (and extends `convertWith`'s protected-segment walk, today gated on `md == p.markdown().panel`, `markdown.go:340-352`, to that pipeline so the outer reference preparation never rewrites captured view lines), and seeds the frame keys of (127). `TextTargets` also gains `Lang` so the frame loads the page language's i18n subset (`framedDoc` reads `p.Lang`, `render.go:770-774`). Only `renderEntries` (`page_regions.go:212-229`) sets `ViewKey`; the streaming closure, mail bodies, and every other `RenderText` caller leave it empty and render exactly as today.
  - Rejected: a new exported entry point beside `RenderText` - it would duplicate the target/sanitizer setup that `RenderText` owns, while an empty-by-default field keeps every existing caller's contract unchanged.
- **(126) Trusted placeholder — nonce-prefixed trust mark through the sanitizer:** in the reply pipeline, the view renderer records each captured block (resolved source and Mermaid flag) in the render's trusted list and writes an empty marker `<div data-wbref="<refTrustPrefix>V<n>"></div>` instead of the inert `<script>`; `keepHTMLAttrs` keeps a `div` whose `data-wbref` carries this render's prefix and a recorded view index as a bare marker, and after `sanitizeReply` returns, `RenderText` replaces each surviving marker with the frame placeholder built from its recorded entry. `refTrustPrefix` is the collision-free `WSWREFTOKEN…` prefix grown until absent from the source (`wref.go:242-246`, `markdown.go:354`), so authored text cannot forge a marker, and authored `<iframe>`/`<script>`/`data-srcdoc` stay subject to `replyDropped` and the `div` attribute allow-list.
  - Rejected: a post-sanitize plain-text token - forgeable by authored text unless it reimplements the same nonce; splitting the reply into Markdown runs around each view and bypassing the sanitizer for the view runs - breaks list/blockquote nesting and widens the unsanitized surface.
- **(127) Reply frame identity and assets:** each chat view frame carries `data-doc` = `data-doc-key` = `reply:<entry key>:<segment index>:<view ordinal>` (the `ViewKey` `renderEntries` passes is `reply:<e.Key>:<segment index>`; the renderer appends the ordinal), the same key in the frame's `wb-doc-key` meta, and no `data-entry` or `data-topic` attribute, so conversation queries over `[data-entry]` (`entryText`, `entryKeys`, `dashboard-conv-navigation.js:161-181`) never pick up a frame. The frame builder shares `framedDoc`'s document assembly with a reply mode that always injects `ws-view.css`/`ws-view.js` for a view frame (and `mermaid.min.js` plus `mermaid-init.js` when the block holds `<v:mermaid>`), independent of the panel-only `entry != ""` condition (`render.go:760,775,778`), whose panel behavior stays unchanged.
  - Rejected: content-hash keys - two identical views in different replies would share a key and the height memory keyed by `data-doc`; reusing `entry:<id>` - collides with panel keys and adds `data-entry`.
- **(128) Host routing for conversation frames:** `docFrame` resolves a frame that is `inBoard(f)` or sits inside the conversation entries box (`entriesBox()`, including whiteboard-only fold clones); the existing `e.source` + `data-doc-key` + `data-doc` check stays. A conversation frame's accepted messages are `height`, `jump` (already routed through `effectJump`/`boardJump`, which validate the target against this session's board only), `link` (the existing link menu / web card), `img` (the existing `relayImage` fetch, limited to the frame's own `data-relay` list), and the keyboard-shortcut forwards (`companion`, `rail`, `search`, `overview`/`git`/`ticketmap`/`files`, still user-activation gated); the board-geometry messages `sel`, `find-*`, `hover`, `wheel`, and `middleclick` are ignored for conversation frames.
  - Rejected: accepting every message - those handlers assume `section.topic`, `#bcol`, and gallery geometry. Ignoring `wheel` relies on native scroll chaining from the auto-height frame to the conversation scroller; this is not yet measured, so the browser verification includes it. If that check fails, the phase is not complete: the worker reports it as a contract finding for a ticket revision instead of silently re-routing `wheel`.

- **(129) Conversation lazy-mount band:** per-frame observation by `IntersectionObserver`s rooted at the conversation scroller (each conversation frame observed individually, not per row or topic), reusing the board's NEAR (one viewport) / FAR (eight viewports) multipliers. A frame mounts (paced) on entering NEAR and unmounts through `unmountFrame` with its retained height on leaving FAR. First-height and re-mount height changes of a frame above the reading anchor are compensated through `ConvoScroll.captureAnchor`/`restoreAnchor` (the history-prepend owner), not `topicResized`.
  - Rejected: eager mounting - holds unbounded live iframes in long histories (`ai-docs/manuals/performance.md`); click-to-mount - every view sits as an empty box until clicked; smaller multipliers - the board chose eight viewports because the browser returns a frame's native renderer memory late, so scrolling back and forth should not reload frames (`dashboard-frames.js:129-143`).
- **(130) Compact sizing hook:** a chat view frame fills the bubble's content width (`width: 100%`; lead bubbles are already `max-width: 100%`, `dashboard-conversation.css:16`). Narrow/wide adaptation comes only from `ws-view.css`'s existing `@container wsv` query. Any Messenger-specific override lives in `dashboard-compact.css` / `dashboard-conversation.css` scoped to reply `.doc-frame`.
  - Rejected: Messenger breakpoints in `ws-view.css` - that runtime is shared with whiteboard panels and the prerequisite declares it kept untouched.

## Constraints

- **Implementation manuals to consult before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (any shipped text/assets remain downstream-first)
  - `ai-docs/manuals/performance.md` (zero extra file I/O; viewport-based lazy mount/unmount with retained placeholder height so long conversations do not hold unbounded live iframes or cause scroll jumps)
  - `ai-docs/manuals/release-compatibility.md` (T1 display-degraded compatibility; raw reply ring entries preserved unchanged)
  - `ai-docs/manuals/dashboard-style.md` (tonal bubble/surface harmony across standard chat and compact Messenger)
- **Trusted emission outside `sanitizeReply`:** Because `wswhiteboard/sanitize.go:92-94` (`replyDropped`, applied by `sanitizeReply`, `sanitize.go:154`, and `RenderText` on the `HTML` path, `markdown_text.go:66`) strips authored `<iframe>` and `<script>` elements from reply HTML (including the `<script type="text/ws-view">` inert payload the capture parser emits, `ws_view.go:90`), and keeps only global attributes on `div` (`sanitize.go:101,134`, so `data-srcdoc`/`data-sandbox`/`data-doc-key` would be stripped), compiler-generated sandboxed frame placeholders (the server writes an inert `div.doc-frame` carrying `data-srcdoc` and `data-sandbox`, `render.go:786`, which the host replaces with `iframe.doc-frame` in `mountFrame`, `dashboard-frames.js:39-75`) must flow through a trusted placeholder/emission boundary outside `sanitizeReply` so authored `<iframe>`/`<script>` tags inside replies remain blocked while compiler-emitted `<ws:view>` frames survive.
- **Frame ownership, navigation, and session-swap hygiene:**
  - Generalize `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js` beyond `inBoard(f)` (defined in `dashboard.js:324`; used by `docFrame`, `dashboard-frames.js:389-396`, whose caller is the `message` handler at `:651-655`, plus `boardLinkClick` `:458-473`) to accept conversation-owned frames while preserving `e.source` / `data-doc-key` / `data-doc` verification, auto-height resize, `data-theme` sync, and `data-wb-nav` click forwarding (`wbDoc: "jump"`, `"link"`, `"img"`, etc.).
  - Extend warm session-swap teardown in `dashboard-session-reset.js` (`resetSessionDoc` at `:69-92`, which already calls `pauseDocFrames(true)` and removes every `iframe.doc-frame` document-wide, `:70-74`, so only conversation-specific placeholders and observers need new teardown) to release conversation-mounted frames, placeholders, and observers cleanly across swaps.
- **Narrow Messenger layout (~290–300px):** Default `.ws-cm-popup` outer drawer width is `360px` (`dashboard-companion-messenger.css:54`, resizable), expected to yield ~290–300px inner content width (an estimate; the browser verification measures it) inside `.msg.fromlead` bubbles; `<ws:view>` narrow-mode floating popover and control dock must render cleanly at that width without clipping or horizontal overflow.
- **Routine `go test` runs on `w5090`** (do not run routine `go test` locally on Windows due to AhnLab V3).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/pageview_conversation.go:17-56,71`: `replyMarkdown` / `replyRenderUnder` distinguishing streaming (`HTML: false, Mermaid: false`) vs completed (`HTML: true, Mermaid: true`) replies, and `SplitReplySegmentsStreaming` (`:71`) / `SplitReplySegments` (`page_regions.go:214`) integration.
- `agents-plugin-tool/internal/wsdashboard/page_regions.go:212-229`: `renderEntries` rendering `wslive.RingReply` segments with segment-indexed salt.
- `agents-plugin-tool/internal/wswhiteboard/sanitize.go:92-94,154`: `replyDropped` and `sanitizeReply` sanitizer boundary.
- `agents-plugin-tool/internal/wswhiteboard/ws_view.go`, `markdown.go:141-144,200,340-353`, `render.go:752-788`: the landed capture parser/renderer, panel-only pipeline registration and protected-segment reference handling, and `framedDoc` placeholder.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js:39-128,247-315,389-396,651-728`: `mountFrame`, `unmountFrames`/`unmountFrame`, `docFrame`, and `postMessage` bridge (`data-doc-key`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-reset.js:69-92`: `resetSessionDoc` cleanup of `iframe.doc-frame` and ResizeObservers.

## Prior Decisions

- 261128-feat-ws-companion-puppeteer-and-full-lead-messenger (2026-11-28, Decisions (1793)=a): "reuse the hosted Lead conversation renderer inside Companion Messenger via <iframe src="/s/<brainRid>?frame=1&compact=1"> + dashboard-compact.css without editing dashboard-conversation.js" — bearing: supports
- 261130-feat-ws-dashboard-chat-message-split-tag (2026-11-30, Decision): "Keep persisted wslive.RingEntry (Kind: wslive.RingReply) raw with <ws:split/> intact inside Text. Perform multi-bubble splitting exclusively at render/projection time in a single shared Go pipeline" — bearing: constrains
- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, Decision (87)): "Panel-only compilation... finished lead replies ... keep today's display of the source text and never receive ws-view assets." — bearing: constrains (this ticket is its named follow-up, so not a reversal)
- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, Decision (89)): "The isolation boundary is frameSandbox (opaque origin, no allow-same-origin)... Add no frame CSP and no Go-side sanitizer for panel bodies." — bearing: constrains
- 261201-feat-ws-unified-wref-syntax (2026-12-01, Decision (1920)): "use the shared resolver with an empty lookup. Every reference renders as a muted, non-navigating unresolved label" — bearing: supports
- 261113-feat-ws-whiteboard-board-frontend-performance (bcb2f06c, 2026-11-14, commit): "Phase 1 lazy frame mount" — bearing: supports
- 0fe2f453 (2026-11-30, commit): "All pre-existing >=40,960 B files shrank vs baseline, all other touched files <40,960 B" and "Lead explicitly accepts MAX_FORCED=6 forced layouts per swap" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wswhiteboard/{markdown_text.go,markdown.go,sanitize.go,render.go,ws_view.go} plus a new reply-frame-builder file, wsdashboard/{pageview_conversation.go,page_regions.go,pages.go}, wsdashboard/assets/{dashboard-frames.js,dashboard-session-reset.js,dashboard-whiteboard-only.js,dashboard-conversation.css,dashboard-compact.css} plus a new conversation-frame asset |
| scope.surface | cross-module | wsdashboard reaches the capture and frame emission only through exported wswhiteboard RenderText/TextTargets; the sanitizer, frame runtime JS and Messenger iframe share the path |
| scope.new_public_symbol | yes | exported fields TextTargets.ViewKey and TextTargets.Lang (decision (125)); panelMarkdown, wsViewParser and framedDoc stay unexported (markdown.go#L200, render.go#L752) |
| scope.new_type_contract | yes | reply frame key `reply:<entry>:<segment>:<ordinal>` and the nonce-prefixed `data-wbref` view marker (decisions (126)/(127)) |
| scope.test_surface | existing | ws_view_test.go, ws_view_browser_test.go, wref_dashboard_test.go, conversation_markdown_test.go, pages_routes_test.go and Node harnesses under wswhiteboard/testdata; the ticket names no new test file and Phase 1 adds headless browser cases |
| complexity.reuse_points | confirmed | wsViewParser/wsViewRenderer (ws_view.go), framedDoc (render.go#L752), FrameAsset (render.go#L691), TextTargets.References and boardNavigationKey (conversation_board_navigation.go#L134), mountFrame/unmountFrame (dashboard-frames.js#L39,#L302) read; not reusable as is: board-only inBoard/docFrame and topic-scoped band unmounting |
| complexity.side_effect_risk | high | shared sanitizeReply and RenderText paths for every reply, a frame bridge built on inBoard, and warm session-swap teardown |
| risk.correctness | high | capture ahead of Markdown inside replies, trusted emission past replyDropped, per-reply frame keys and ws-view assets absent from framedDoc when entry is empty, lazy mount with retained height |
| risk.fit | high | frame runtime, bands and height memory are written for board topics (frameNear, topicBand, inBoard), not conversation rows |
| risk.test | high | headless-browser checks for narrow Messenger layout and swap leaks run only on w5090 and no conversation-frame harness exists |
| risk.security_or_contract | high | trusted frame emission beside a reply sanitizer, unauthenticated asset names, and T1 stored-reply compatibility |

## Phases

### Phase 1: Shared Completed-Reply `<ws:view>` Compilation, Conversation Frame Lifecycle, and Companion Messenger Support

**Goal:** Enable `<ws:view>` rendering in completed dashboard conversation replies (lead and worker sessions) and the active Companion Brain Messenger (`?frame=1&compact=1`), reusing `261201-feat-ws-whiteboard-view-dsl` Phase 1 and `261201-feat-ws-unified-wref-syntax` Phase 2 with lazy viewport mounting and leak-free session swaps.

**Scope & Behavior:**
1. **Completed-Reply `<ws:view>` Compilation & Sanitizer Boundary (`internal/wswhiteboard/`, `internal/wsdashboard/`):**
   - Add `TextTargets.ViewKey` and `TextTargets.Lang` (decision (125)). `RenderText` with `HTML: true` and a non-empty `ViewKey` parses through a reply pipeline that registers the capture parser and protects the captured lines from the outer reference preparation. `renderEntries` passes `ViewKey = reply:<e.Key>:<segment index>` and `Lang = cv.Lang` for every finished `RingReply` segment; this needs the `replyRender.finished` / `ConversationView.markdown` closure signature (`func(segment, salt string)`, `pageview_conversation.go:45-49,69`, called at `page_regions.go:221`) to carry the view key and language (`ConvEntry.Lang` is already in `entryCacheKey`, `entry_cache.go:52`). The streaming closure (`pageview_conversation.go:50-54`), mail bodies, and other `RenderText` callers stay unchanged.
   - Emit each captured block as the trust-marked `div` of decision (126) and, after `sanitizeReply`, substitute the reply frame placeholder of decision (127): an inert `div.doc-frame` with `data-sandbox` = `frameSandbox`, `data-srcdoc`, and `data-doc` = `data-doc-key` = `reply:<entry key>:<segment>:<ordinal>`, no `data-entry`/`data-topic`, whose document injects `ws-view.css`/`ws-view.js` (plus `mermaid.min.js`/`mermaid-init.js` for `<v:mermaid>`) and carries the inert `<script type="text/ws-view">` payload. Authored `<iframe>`, `<script>`, `data-srcdoc`, and `data-wbref` markers without this render's prefix stay dropped or stripped by `replyDropped` (`sanitize.go:92-94`) and the attribute allow-list. The panel `framedDoc` path keeps its current output. Authored markup inside `<ws:view>` reaches the frame unsanitized by Go and runs under `frameSandbox` with `allow-scripts`, exactly as panel views do: per `261201-feat-ws-whiteboard-view-dsl` decision (89), the opaque-origin sandbox, `ws-view.js`'s own allow-list, and the (128) host message allow-list are the isolation boundary, so add no Go-side sanitizer for view bodies. Put the reply frame builder in a new `wswhiteboard` file rather than growing `render.go` (already over the 40,960 B soft limit of the merge-size guard).
   - `<ws:wref>` inside chat views resolves with the `TextTargets.References` lookup the callers already pass (`page_reader.go:481`, `pageview_session.go:345,393`) through `resolveViewReferences` (`ws_view.go:96`), muted on board-less sessions; confirm `entryCacheKey` (`entry_cache.go:54`, fed by `boardNavigationKey`) also covers references that appear only inside a view block, and extend the dependency collection if it does not.
   - A `<ws:split/>` segment holding `<ws:view>` renders its own frame(s), keyed by its segment index (`SplitReplySegments`, `page_regions.go:214`).
2. **Conversation Frame Runtime, Lazy Mounting & Session Reset (`assets/dashboard-frames.js`, `assets/dashboard-session-reset.js`, CSS):**
   - Generalize `docFrame(win)` and `indexFrames` to conversation frames and route their messages per decision (128). Today `frameNear` returns true for any frame outside a `section.topic` (`dashboard-frames.js:145-150`) and unmounting is topic-scoped (`unmountFrames(t)`, `:247-252`), so conversation frames have no band yet. Keep the `e.source` + `data-doc-key` + `data-doc` check, `data-theme` propagation (`postTheme`), and auto-height resizing (`queueFrameHeight`).
   - Mount conversation frames lazily per the band of decision (129): mount while near the conversation view, unmount far away with the retained height (`unmountFrame`), and mount what history pages (`fetchHistoryPage` → `mergeEntries`), live entry appends, and fold clones insert. Because `mountFrame` and `unmountFrame` replace the node (`dashboard-frames.js:65,312`), the band unobserves the old element and observes its replacement on every placeholder/iframe swap, fold-clone demotion, and `mergeEntries` replacement. `resetSessionDoc` (`dashboard-session-reset.js:69-92`) also disconnects the conversation band observers and drops its pending mounts across warm swaps.
   - Whiteboard-only folds: `frameShown` (`dashboard-frames.js:28-32`) checks only closed `<details>`, and the fold builds clones with `reply.cloneNode(true)` (`dashboard-whiteboard-only.js:198`), which copies an already-mounted `iframe.doc-frame` as a second live frame outside `mountFrame`, `frameWins`, and the band. Treat a `data-wb-folded="1"` original as not shown (unmount it to its placeholder), and turn any cloned iframe back into a placeholder (or clone from placeholders) so clones mount only through `mountFrame` when their turn opens.
   - Scroll ownership: conversation frames bypass the board scroll keepers - `applyFrameHeights`'s `boardKeep(...)` wrap (`dashboard-frames.js:615,643`) and `unmountFrame`'s `wbHistory.keep(f)` (`:303,313`) - so only `ConvoScroll` (decision (129)) adjusts scroll for one conversation height change.
   - File size: `dashboard-frames.js` is ~519 B under the 40,960 B soft limit (Prior Decision 0fe2f453, the merge-size guard), so put the conversation band, routing allow-list, and indexing in a new asset registered in the `pages.go` script list beside `dashboard-frames.js`, keeping only minimal hooks in `dashboard-frames.js`.
   - Size chat view frames per decision (130) in `.msg.fromlead` / `.reply-batch` bubbles (`dashboard-conversation.css`, `dashboard-compact.css`), with `ws-view.css` left unchanged, and check `<ws:view>` narrow-mode popover/dock behavior inside the Companion Brain Messenger frame (default `360px` `.ws-cm-popup`).
3. **Verification (`w5090`):**
   - **Go unit tests:**
     - A finished reply with `ViewKey` produces the reply frame placeholder carrying the inert payload byte-identical to the source except for chip substitution. The same source renders as today in a streaming reply, without `ViewKey`, in a mail body, and inside a code fence.
     - Authored `<iframe>`, `<script>`, `<div data-srcdoc=…>`, and a forged `data-wbref="WSWREFTOKEN…V0"` marker in a reply never yield a frame or a kept attribute, while the compiler-emitted frame survives.
     - Frame keys are unique across two identical views in one reply, across `<ws:split/>` segments, and across two replies, and carry no `data-entry`/`data-topic`.
     - `<v:mermaid>` toggles the Mermaid assets.
     - `<ws:wref>` resolves against the owning session's board, renders a muted label on a board-less session, and a board change that alters a view-only reference re-renders the cached entry.
     - T1: the raw `RingReply` text stays unchanged.
     - `TestWSViewPanelScopeAndAssets` (`ws_view_test.go:89`), which covers panels and non-reply surfaces, keeps passing unchanged.
   - **JS / headless browser tests:**
     - Conversation frames get auto-height resize and `data-theme` sync.
     - Clicking or keyboard-activating a resolved chip inside a chat view jumps through `effectJump`; an unresolved chip does nothing.
     - A `link` message opens the link menu, and the board-only messages (`sel`, `find-*`, `hover`, `wheel`, `middleclick`) from a conversation frame have no effect.
     - Wheel over a conversation frame scrolls the conversation (decision (128)).
     - Lazy mount/unmount across a long history keeps retained height with no reading-anchor jump.
     - Fold and clone frames mount on open, and a folded turn never holds two live frames for one view.
     - The narrow Companion Brain Messenger at the default `360px` popup measures the inner bubble width and shows no clipping or horizontal overflow of the frame, popover, or dock.
     - Repeated warm session swaps leave no conversation frames, observers, or pending mounts.

### Result (398eb4cb0) - 2026-12-01

Range: `40c40b512..024283382`. Completed reply compilation, trusted frames,
reference isolation and lazy lifecycle: `d20a25d5788`; VM fixtures:
`563c903a3`; compact startup/normal restoration: `5614a9b15`;
flowchart activation: `31252a78f`; null-safe composer reset: `a4404b971`;
compatible swap fixture, boot bands and idle snapshots: `398eb4cb0`;
acceptance evidence: `024283382`.

Chromium `TestChatViewProductionBrowser`: PASS (6.97s), including 300px
compact geometry and three warm swaps. Focused Go contracts: both PASS.
`GOOS=windows go vet ./...`: PASS. Node: 825/10/10 and 1250/7/19
pass/fail/skip, zero new failures versus develop. LF/size/CSS/diff
guardrails: PASS. Detailed commands, logs and independent review are below.

Lead verified all four broad short Go failures below as pre-existing on
`40c40b512` and unrelated, and authorized completion. This supersedes
the checkpoint withholding. Raw transcript/T1 behavior is preserved.
Ticket remains ready for lead closure on merge.

## Retry Checkpoint (ebd60a422) - 2026-12-01

- Preserved core checkpoint `d20a25d5788`. `563c903a3` supplies the
  conversation-frame symbols in the eight board-only extracted-function VM
  fixtures, with assertions unchanged. `ebd60a422` adds the disposable
  production-daemon Chromium acceptance fixture and updates the expected
  dashboard asset assembly.
- Verification on macOS ARM64:
  - `env -u WS_PLAYWRIGHT_MODULE go test ./internal/wswhiteboard ./internal/wsdashboard -run 'TestWSView|TestReply|TestWref|TestConversationMarkdown|Test.*Asset.*Source|Test.*DashboardSource|TestFinishedReply|TestStreamingReply' -count=1`:
    both packages pass.
  - `GOOS=windows go vet ./...`: pass (direct invocation, exit 0).
  - Dashboard `env -u WS_PLAYWRIGHT_MODULE node --test *.test.js`:
    825 pass, 10 fail, 10 skip. Dashboard `testdata/*.test.cjs`: 1249
    pass, 7 fail, 19 skip. Both failure sets exactly match `develop`
    `412425e30`, using the inspected baseline source-read shim. Evidence:
    `/tmp/chat-vm-{root,testdata}.log` and
    `/tmp/chat-vm-baseline-{root,testdata}.log`.
  - Whiteboard `env -u WS_PLAYWRIGHT_MODULE node --test testdata/*.test.cjs`:
    26/26 pass.
  - LF-only, byte-size guardrails, zero CSS `:has(` additions, and
    `git diff --check`: pass against merge-base `40c40b512`.
- Chromium executed the production session renderer, sandbox bridge and history
  loader: verified auto-height, theme changes, native conversation wheel
  chaining, pointer/Enter reference navigation through `effectJump`,
  unresolved references, link-message menu, rejected board geometry messages,
  history insertion, bounded lazy bands, retained heights/remount, reading
  anchor preservation, and fold-clone demotion/open with one live frame.
- **Incomplete acceptance / mandatory non-convergence stop:** compact startup
  twice timed out at `load(true)` waiting for `wsCanSwapSession`.
  Diagnostics show `__chatView` exists but `wsCanSwapSession` is undefined.
  Blame is the new test harness: `dashboard-session-swap.js:52-56`
  intentionally disables `swapCapable()` in compact mode. This repeated
  root cause invokes the worker stop rule; no further fix is attempted here.
  Compact popover/dock geometry and repeated warm swaps have not run.
- Retry action: make `load(compact)` await the hook alone for compact and
  require swap capability only in normal mode; load the normal session again
  before warm-swap acceptance. Run the entire acceptance fixture, review any
  independent findings, and only then record the Phase 1 Result and close.
- Failing command (from `agents-plugin-tool/`):
  `WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules/playwright WS_CHAT_VIEW_ARTIFACTS=/tmp/chat-view-acceptance go test ./internal/wsdashboard -run '^TestChatViewProductionBrowser$' -count=1 -v`.
  Full failing output: `/tmp/chat-view-acceptance/browser.log`.
- No Phase Result or closure is claimed. No push, merge, mailbox send, remote
  SSH, sleep, or worktree release was performed.
- omitted: compact geometry, warm swaps, and phase completion because of the
  non-convergence stop; independent review status follows in the next checkpoint.

## Independent Review Checkpoint (ebd60a422) - 2026-12-01

- Fresh allocated lite reviewer independently inspected merge-base
  `40c40b5126904f52e0722db4e37a7f220b1bdb29` through
  `ebd60a422fae887d5340be22c5ee5c2f27253f9a`: clean, no blocking
  correctness, security, or test-integrity findings. Full artifact read:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c28b770d/review-paths/091f5d9b-01-findings.md`.
  The review validates source and test integrity; it makes no runtime pass
  claim for the unfinished compact/warm-swap acceptance.
- Independently rechecked the baseline Node failure-location lists: root
  10/10 and testdata 7/7 exactly equal the `develop` baseline.
- The ticket verifier's sage-review-freshness advisory is accepted for these
  checkpoint-only additions: Decisions, Constraints, Route Facts and Phase 1
  plan remain unchanged. A new design review is unnecessary for recording
  incomplete execution evidence.
- omitted: reviewer runtime execution (parent owned); Phase Result and closure
  (blocked by repeated compact harness failure). No further implementation or
  browser retry occurred after the non-convergence stop.

## Final Harness Retry Checkpoint - 2026-12-01

- Compact startup now waits for the observation hook without requiring the
  deliberately absent swap hook. Normal mode is restored before the three
  warm-swap checks; all compact geometry and swap assertions remain intact.
- On macOS ARM64, the requested production browser command ran twice. Normal
  height/theme/wheel/navigation/routing/history/anchor/fold checks passed,
  and compact startup passed. Both runs then timed out waiting for
  compact `[data-wsv-target="A"]` before opening the geometry popover.
  The second run captured the compact document, including rendered Mermaid
  SVG, in `/tmp/chat-view-final-harness/browser.log`. The temporary
  full-document diagnostic was removed after capture.
- `GOOS=windows go vet ./...`: PASS, exit 0.
- The repeated compact target failure triggers the delegate non-convergence
  stop. No Phase 1 Result or completion is claimed; compact geometry and
  warm swaps still require acceptance. Ticket stays in ready for the lead.
- Follow-up: diagnose why the compact rendered SVG lacks the expected
  interactive target, then rerun the complete production browser fixture.

## Authorized Compact Diagnosis Checkpoint - 2026-12-01

- Owner-authorized autonomous retry resumed from `5614a9b15`.
  Captured compact HTML proves hydration and Mermaid rendering succeed.
  Flowcharts use `.wsv-tile` overlay click handlers; `data-wsv-target`
  is assigned only in the non-flowchart branch. The harness now clicks the
  Alpha tile; all geometry assertions are unchanged.
- Production browser acceptance now passes compact geometry: inner width
  and scrollWidth 300px; conversation width and scrollWidth 360px;
  popover spans x=28.48..271.52 and dock x=51.59..248.41.
- Warm-swap diagnosis found a production failure unrelated to diagram
  hydration: `resetSessionComposer` calls `clearMentions` on history
  pages without a composer. `dashboard-composer-pickers.js` reads
  `ctext.value` at line 57 when ctext is null. The exception occurs during
  reset, forcing full-page fallback and losing the document-identity token.
  Diagnostic output: `/tmp/chat-view-swap-diagnosis/browser.log`.
- Two warm-swap failures invoke the delegate repeated-root-cause stop.
  Temporary swap-error instrumentation and the exploratory band expectation
  change were removed. Original warm-swap assertions remain intact.
- No production code changed in this retry. The prior Windows vet and Node
  baseline evidence remain applicable; no new Node suite runs are claimed.
- Follow-up: make composer reset safe for composer-less history pages,
  verify the complete warm-swap loop, rerun production-code checks if changed,
  and record Phase 1 Result only after end-to-end acceptance passes.

## Composer-Less Reset Checkpoint - 2026-12-01

- Resumed from `31252a78f` with authorization to guard composer reset.
  `clearMentions` now clears state with no text field, `paintMentions`
  skips absent fields, and `grow` skips measurement without a field.
  Sibling image cleanup/render helpers already guard their optional DOM.
- Added `composer-reset-no-input.test.cjs`: PASS (1/1), exercising the
  real mention-clear/paint and grow functions with null ctext and stale
  mention state, asserting no paint or animation scheduling.
- Production browser acceptance ran twice. Compact geometry and all
  preceding checks pass, but the empty-session stats assertion still sees
  `band: false` where it requires true. A session-boot band hook was
  attempted and did not resolve that result; it was removed. Original
  acceptance assertions remain unchanged. Repeated failure invokes the
  delegate stop rule; warm-swap completion is not claimed.
  Evidence: `/tmp/chat-view-reset-success/browser.log`.
- Production-code verification:
  - Root Node suite: 825 pass, 10 fail, 10 skip.
  - Testdata Node suite (before the new isolated regression): 1249 pass,
    7 fail, 19 skip. Both failure-location lists exactly match the
    previously recorded develop baseline logs, with zero new failures.
    Evidence: `/tmp/chat-reset-node-{root,data}.log`.
  - `GOOS=windows go vet ./...`: PASS, exit 0.
  - Requested short Go package suites were started, then terminated at
    the mandatory stop to leave no running jobs; no result is claimed
    (`/tmp/chat-reset-go-short.log` had no output).
- Follow-up: instrument swap completion/error before interpreting the band
  assertion, determine whether another reset helper causes fallback, finish
  full browser and short Go verification, then record Phase 1 Result.
  Ticket stays ready; no phase completion is claimed.

## End-to-End Acceptance Checkpoint (398eb4cb0) - 2026-12-01

- Fixed the final swap fixture: a destination without a saved conversation
  has a different frame kind, correctly returning HTTP 409 and navigating.
  The view-free destination now has plain saved messages, so both pages
  share the production conversation layout. Boot initializes its empty band.
  Idle assertions use the same snapshot that satisfied the wait; all expected
  fields, compact geometry, and document-identity assertions stay intact.
- Requested Chromium command: PASS end-to-end (6.97s test, 7.686s package),
  including all normal checks, compact 300px geometry, and three warm swaps
  with no stale nodes, pending mounts, or page errors. Full output and
  screenshot: `/tmp/chat-view-phase1-pass/`.
- Focused short Go contracts for WSView/Reply/Wref/ConversationMarkdown/
  asset source/finished/streaming paths: both packages PASS (1.781s/1.113s).
- Windows vet: PASS. Root Node: 825 pass/10 fail/10 skip; testdata:
  1250 pass/7 fail/19 skip. Failure locations exactly equal the recorded
  develop baseline; the new null-input regression passes. Logs:
  `/tmp/chat-phase1-node-{root,data}.log`.
- Broad short Go dashboard run FAILS three unrelated tests:
  `TestInlineCapsulesPageAndDraftOwners`,
  `TestPersonaPresetsHaveReplyBubbleTraits`, and
  `TestCSSClassesDoNotCollideAcrossModules`. Their files are unchanged
  from starting head `b21f8690f61`. Output:
  `/tmp/chat-phase1-short.log`. Fixing capsule restore, persona budgets,
  and memo selector ownership would expand this assignment.
- Phase 1 Result is withheld under the lead's explicit all-checks-pass
  prerequisite. Browser acceptance itself is complete. Lead must settle
  the unrelated broad-suite failures before phase recording.

- Broad short Go run completed (exit 1): dashboard 80.919s; whiteboard
  239.794s also fails `TestCodeBlocksScriptReachesEveryPageAndFrame`
  (shared form/code adjacency assertion). That test and its shared-script
  input are unchanged from starting head. No running jobs remain.
- Merge-base LF/size/zero CSS `:has(` checks and `git diff --check` pass;
  ticket verification passes with the checkpoint-only freshness advisory.


## Resolution (2026-12-01)

Phase 1 merged to develop as 8e965f195 (impl/develop/plug-stack-down @ 17bde3b16). Interactive <ws:view> rendering inside chat bubbles, iframe isolation, compact 300px geometry, and warm-swap fixes verified end-to-end via TestChatViewProductionBrowser, focused Go contracts, GOOS=windows go vet, and Node regression checks.
