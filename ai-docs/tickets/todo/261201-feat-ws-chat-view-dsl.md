---
title: "일반 대화 및 컴패니언 메신저 <ws:view> 렌더링 확장"
blocked-by: 261201-feat-ws-whiteboard-view-dsl#1
related:
  261201-feat-ws-whiteboard-view-dsl: prerequisite (Phase 1 ships the shared <ws:view> inert capture parser, sandboxed framedDoc, and ws-view.js/ws-view.css runtime; kept untouched)
  261201-feat-ws-unified-wref-syntax: prerequisite (Phase 2 supplies the shared <ws:wref> resolver, board cache invalidation, and doc-frame navigation forwarding)
---

# Extend `<ws:view>` Rendering to Dashboard Chat and Companion Brain Messenger

## Background

`261201-feat-ws-whiteboard-view-dsl` Phase 1 introduces the `<ws:view>` interactive panel DSL (`<v:mermaid>`, `<v:node>`, `<v:scene>`, `<v:beat>`, layout/tabs/cards, and reactive `<v:trigger>`/`<v:when>`) scoped strictly to `<wb:panel>` whiteboard frames. Outside the whiteboard, completed assistant replies in normal dashboard conversation streams and in the active Companion Brain Messenger still render Markdown and Mermaid without `<ws:view>` support.

Because the active Companion Brain Messenger embeds the live session page in compact mode (`/s/<replyId>?frame=1&compact=1` inside `<iframe class="ws-cm-frame">`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js:242-248`), extending the shared Go completed-reply renderer and host conversation frame runtime brings interactive `<ws:view>` diagrams and structured views to both normal dashboard chat (lead and worker session pages) and the Companion Brain Messenger from one codebase.

## Decisions

- **Confirmed scope (`(99)=a`):**
  - Extend `<ws:view>` compilation and rendering to:
    1. Completed normal dashboard chat replies (lead and worker session pages rendered through `wswhiteboard.RenderText`, `pageview_conversation.go:36`, `page_regions.go:212-223`), and
    2. Active Companion Brain Messenger (which mounts `/s/<replyId>?frame=1&compact=1` via `mountBrainFrame` at `dashboard-companion-messenger-control.js:242-248` and inherits the same server renderer).
  - **Out of scope / rejected:**
    - Deprecated legacy Companion phone-thread JavaScript renderer (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-md.js`).
    - Streaming/partial replies: matching existing Mermaid behavior (`pageview_conversation.go:23-52`), `<ws:view>` compiles **only** on completed replies (`TextTargets.HTML: true`) so unclosed tags never break or thrash live streaming ticks.
    - Ordinary parent-session mail entries (`dashboard.tmpl:441`, `peermailentry` / `mailline` with escaped body).
    - Modifying `261201-feat-ws-whiteboard-view-dsl` Phase 1 (kept independent in `ready/`).

- **Reuse of `261201-feat-ws-whiteboard-view-dsl` & `261201-feat-ws-unified-wref-syntax` primitives (`(99)=a`):**
  - Reuse the `<ws:view>` inert capture parser, sandboxed `framedDoc` (`allow-scripts allow-popups allow-popups-to-escape-sandbox`, no `allow-same-origin`; `wswhiteboard/render.go`), and `ws-view.js` / `ws-view.css` runtime delivered by `261201-feat-ws-whiteboard-view-dsl` Phase 1.
  - Reuse the shared `<ws:wref>` resolver and cache invalidation from `261201-feat-ws-unified-wref-syntax` Phase 2 inside chat `<ws:view>` blocks: resolve against the **owning session's** board when present, emit muted non-navigating labels for board-less sessions, and never resolve against whichever unrelated board happens to be open in another panel.

- **Compatibility tier — T1 (display-degraded, patch-safe):**
  - Per `ai-docs/manuals/release-compatibility.md`, `wslive` ring records (`RingReply` in `wslive/state.go`, `wslive/ring.go`) persist raw reply markdown unchanged; conversation replay always recompiles from retained reply source (`page_regions.go:212-223`) and never persists derived `<iframe>` HTML.
  - Older binaries without chat `<ws:view>` compilation render retained replies without compiling `<ws:view>`, displaying uncompiled source text without corrupting or rewriting stored transcript data (**T1 display-degraded**).

## Constraints

- **Implementation manuals to consult before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (any shipped text/assets remain downstream-first)
  - `ai-docs/manuals/performance.md` (zero extra file I/O; viewport-based lazy mount/unmount with retained placeholder height so long conversations do not hold unbounded live iframes or cause scroll jumps)
  - `ai-docs/manuals/release-compatibility.md` (T1 display-degraded compatibility; raw reply ring entries preserved unchanged)
  - `ai-docs/manuals/dashboard-style.md` (tonal bubble/surface harmony across standard chat and compact Messenger)
- **Trusted emission outside `sanitizeReply`:** Because `wswhiteboard/sanitize.go:91` (`replyDropped`) strips authored `<iframe>` and `<script>` elements from reply HTML, compiler-generated sandboxed `iframe.doc-frame` placeholders (or equivalent frame mounts) must flow through a trusted placeholder/emission boundary outside `sanitizeReply` so authored `<iframe>`/`<script>` tags inside replies remain blocked while compiler-emitted `<ws:view>` frames survive.
- **Frame ownership, navigation, and session-swap hygiene:**
  - Generalize `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js` beyond `inBoard(f)` (`:389-396`, `:643-657`) to accept conversation-owned frames while preserving `e.source` / `data-doc-key` / `data-doc` verification, auto-height resize, `data-theme` sync, and `data-wb-nav` click forwarding (`wbDoc: "jump"`, `"link"`, `"img"`, etc.).
  - Extend warm session-swap teardown in `dashboard-session-reset.js` (`resetSessionDoc` at `:69-92`) to release conversation-mounted frames, placeholders, and observers cleanly across swaps.
- **Narrow Messenger layout (~290–300px):** Default `.ws-cm-popup` outer drawer width is `360px` (`dashboard-companion-messenger.css:54`, resizable), yielding ~290–300px inner content width inside `.msg.fromlead` bubbles; `<ws:view>` narrow-mode floating popover and control dock must render cleanly at that width without clipping or horizontal overflow.
- **Routine `go test` runs on `w5090`** (do not run routine `go test` locally on Windows due to AhnLab V3).

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/pageview_conversation.go:23-70`: `replyMarkdown` / `replyRenderUnder` distinguishing streaming (`HTML: false, Mermaid: false`) vs completed (`HTML: true, Mermaid: true`) replies, and `SplitReplySegmentsStreaming` / `SplitReplySegments` integration.
- `agents-plugin-tool/internal/wsdashboard/page_regions.go:212-223`: `renderEntries` rendering `wslive.RingReply` segments with segment-indexed salt.
- `agents-plugin-tool/internal/wswhiteboard/sanitize.go:91-95,153`: `replyDropped` and `sanitizeReply` sanitizer boundary.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js:39-137,247-305,389-396,643-657`: `mountFrame`, `unmountFrame`, `docFrame`, and `postMessage` bridge (`data-doc-key`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-reset.js:69-92`: `resetSessionDoc` cleanup of `iframe.doc-frame` and ResizeObservers.

## Phases

### Phase 1: Shared Completed-Reply `<ws:view>` Compilation, Conversation Frame Lifecycle, and Companion Messenger Support

**Goal:** Enable `<ws:view>` rendering in completed dashboard conversation replies (lead and worker sessions) and the active Companion Brain Messenger (`?frame=1&compact=1`), reusing `261201-feat-ws-whiteboard-view-dsl` Phase 1 and `261201-feat-ws-unified-wref-syntax` Phase 2 with lazy viewport mounting and leak-free session swaps.

**Scope & Behavior (open technical nuances such as trusted placeholder token/marker format, conversation lazy-mount observer boundaries, and compact bubble sizing hooks to be finalized at `ready/` promotion):**
1. **Completed-Reply `<ws:view>` Compilation & Sanitizer Boundary (`internal/wswhiteboard/`, `internal/wsdashboard/`):**
   - Enable the `<ws:view>` inert capture parser on completed reply rendering (`wswhiteboard.RenderText` when `TextTargets.HTML` is `true`, leaving streaming `HTML: false` replies and ordinary mail bodies untouched).
   - Emit compiler-generated sandboxed `iframe.doc-frame` placeholders (carrying `framedDoc` with `sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"` and unique `data-doc-key` / `data-doc`) via a trusted post-sanitizer or placeholder-substitution path outside `sanitizeReply`, so raw author-typed `<iframe>`/`<script>` tags remain dropped by `replyDropped` (`wswhiteboard/sanitize.go:91`).
   - Thread the owning session's `<ws:wref>` resolver into chat `<ws:view>` compilation (and ensure `entryCache` invalidates appropriately per `261201-feat-ws-unified-wref-syntax` Phase 2) so references resolve strictly against the owning session's board and degrade to muted non-navigating labels on board-less sessions.
   - Ensure `<ws:split/>` multi-bubble replies (`SplitReplySegments` / `SplitReplySegmentsStreaming` in `pageview_conversation.go:67`, `page_regions.go:214`) compose cleanly when a segment contains `<ws:view>`.
2. **Conversation Frame Runtime, Lazy Mounting & Session Reset (`assets/dashboard-frames.js`, `assets/dashboard-session-reset.js`, CSS):**
   - Generalize `docFrame(win)` and message/link/jump handlers in `dashboard-frames.js` beyond `inBoard(f)` (`:389-396`, `:643-657`) to recognize conversation-owned frames inside `#r-entries` / `.centries` while keeping strict `e.source` + `data-doc-key` + `data-doc` verification, `data-theme` propagation, auto-height resizing, and `data-wb-nav` click forwarding.
   - Support viewport-based lazy mount/unmount (`mountFrame` / `unmountFrame`) with retained placeholder heights across long conversation histories and whiteboard-only folded turns, plus clean teardown of conversation frames, placeholders, and observers in `resetSessionDoc` (`dashboard-session-reset.js:69-92`).
   - Verify `.msg.fromlead` / `.reply-batch` styling (`dashboard-conversation.css`, `dashboard-compact.css`) and `<ws:view>` narrow-mode popover/dock behavior inside the Companion Brain Messenger frame (`~290–300px` inner bubble width at default `360px` `.ws-cm-popup`).
3. **Verification (`w5090`):**
   - **Go unit tests:** `<ws:view>` capture in completed replies (and non-compilation in streaming replies & mail entries), trusted `iframe.doc-frame` emission alongside `sanitizeReply` rejection of authored `<iframe>`/`<script>`, `<ws:wref>` resolution for owning-session board vs muted labels on board-less sessions, and T1 compatibility (raw `RingReply` preservation).
   - **JS / headless browser tests:** Conversation frame auto-height resize, `data-theme` sync, `data-wb-nav` click forwarding, viewport lazy mount/unmount height retention, narrow Companion Brain Messenger (~300px inner width) layout without clipping/overflow, and repeated warm session-swap teardown leak checks.
