---
title: "대화창 화이트보드 영수증 카드 <ws:view> 시맨틱 요약 미리보기"
related:
  261201-feat-ws-whiteboard-view-dsl: defines the <ws:view> interactive panel DSL (done)
  261202-feat-ws-view-readable-articles-and-math: adds <v:article> and typography primitives to <ws:view> (done)
---

# Chat whiteboard receipt card <ws:view> semantic summary preview

## Background

Per owner `(57)=a` (from `ws-view-escape-bug`, following code-span XML decode and nested-bullet fixes in `ad3c8b6cd` and matte tonal card polish in `784a53077`), whiteboard update receipt cards in chat (`whiteboardPanelPreview` in `agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go`) currently display raw or awkwardly stripped markup when a committed whiteboard panel contains a `<ws:view>` block.

Instead of leaking stripped XML tags or raw inner markup into chat update cards, the preview pipeline should extract a concise semantic summary from the `<ws:view>` payload (using the view's `title`, `subtitle`, `eyebrow`, `lead`, or `<v:mermaid title="...">`) and render a clean, bounded receipt preview after the v0.55 canary.

## Decisions

- **Post-v0.55-canary scheduling (owner `(57)=a`, 2026-12-03):** Capture as a post-canary feature ticket so preview-sanitizer changes land with dedicated tests outside the canary freeze.
- **Compatibility tier `T0`:** Server/client display rendering of committed panel payloads only (`ai-docs/manuals/release-compatibility.md`); no store schema, MCP tool, `/mcp` hello, or `<ws:view>` syntax contract change.

## Constraints

- **Sanitization & safety:** Keep `whiteboardPanelPreview` (`agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go`) strict allow-list sanitization (`sanitizePreviewHTML`, `previewKeptHTMLTags`, `previewDroppedHTMLTags`); never emit `<iframe>`, `<script>`, `<style>`, `<svg>`, or unsanitized XML attributes into chat cards, and avoid `html.WithUnsafe()`.
- **Bounded preview budget:** Respect existing `panelPreviewMaxNonEmptyLines` / `panelPreviewMaxRunes` bounds and decode XML entities safely (matching `ad3c8b6cd` semantics without double-escaping).
- **Visual style & i18n:** Reuse existing `.wbupdate-preview-*` classes and tonal surfaces per `ai-docs/manuals/dashboard-style.md`; localize any new badge/fallback labels via `wsi18n` tables if added.
- **Tests:** Follow `ai-docs/manuals/testing.md`; cover mixed prose + `<ws:view>`, standalone `<ws:view>` panels, nested `<v:article>` / `<v:mermaid>` titles, and malicious/malformed XML attributes.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

## Phases

### Phase 1: Semantic summary extractor and chat receipt card rendering

Add a `<ws:view>` semantic summary extractor in `agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go` (prioritizing structured view metadata such as `title`, `subtitle`, `eyebrow`, `lead`, or `<v:mermaid>` `title`, with safe XML entity decoding and graceful fallback when attributes are absent) and integrate it into `whiteboardPanelPreview` alongside existing `wbupdate-preview-badge` / `sanitizePreviewHTML` formatting.

Verification:

- Go unit tests in `agents-plugin-tool/internal/wsdashboard/` covering `<ws:view>` panels with `title`/`subtitle`/`eyebrow`/`lead`, `<v:mermaid title="...">`, entity-encoded titles, prose-plus-view panels, malformed/unclosed `<ws:view>`, and XSS attribute stripping.
- Playwright browser test verifying rendered whiteboard receipt cards in chat display the concise semantic summary without raw XML tags or layout overflow.
