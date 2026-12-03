---
title: "대화창 화이트보드 영수증 카드 <ws:view> 시맨틱 요약 미리보기"
related:
  261201-feat-ws-whiteboard-view-dsl: defines the <ws:view> interactive panel DSL (done)
  261202-feat-ws-view-readable-articles-and-math: adds <v:article> and typography primitives to <ws:view> (done)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6f961c559862ea38
sage-review-completeness-reviewed: 6f961c559862ea38
---

# Chat whiteboard receipt card <ws:view> semantic summary preview

## Background

Per owner `(57)=a` (from `ws-view-escape-bug`, following code-span XML decode and nested-bullet fixes in `ad3c8b6cd` and matte tonal card polish in `784a53077`), whiteboard update receipt cards in chat (`whiteboardPanelPreview` in `agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go#L128-L177`) currently collapse complete `<ws:view>` blocks to a generic HTML badge; incomplete or pre-sliced blocks (`preSlicePanelPayload` at `whiteboard_preview.go#L216`, `consumeHTMLFragment` at `whiteboard_preview.go#L406`) can leave inner text rather than a semantic summary.

Instead of leaking stripped XML tags or raw inner markup into chat update cards, the preview pipeline should extract a concise semantic summary from the `<ws:view>` payload (using structured view metadata such as `<v:article>` `title`/`subtitle`/`eyebrow` attributes, `<v:lead>` child element text, or `<v:mermaid title="...">`) and render a clean, bounded receipt preview after the v0.55 canary.

## Decisions

- **Post-v0.55-canary scheduling (owner `(57)=a`, 2026-12-03):** Capture as a post-canary feature ticket so preview-sanitizer changes land with dedicated tests outside the canary freeze.
- **`(2082)=a` (Owner confirmed 2026-12-03, with strict bounded top-snippet truncation):** Partially supersede `261201-feat-ws-whiteboard-view-dsl` Decision `(87)`'s "keep today's display of the source text" clause specifically for **chat whiteboard receipt previews (`whiteboardPanelPreview`) only**, while strictly preserving `(87)`'s ban on injecting `ws-view` JS/CSS/Mermaid runtime assets and leaving panel-diff snapshots untouched. Enforce **strict server-side bounded top-snippet truncation** — extracting only structured header/summary metadata (`title`, `subtitle`, `eyebrow`, `lead`, `<v:mermaid title="...">`) under tight per-field and total byte/rune/line caps (`panelPreviewMaxNonEmptyLines` / `panelPreviewMaxRunes`), never copying full `<ws:view>` bodies or heavy DOM into chat receipt cards, so chat view rendering stays completely lightweight regardless of panel payload size.
  - *Rejected:* Keeping Decision `(87)`'s generic badge / raw source display for chat receipt cards; embedding or rendering full `<ws:view>` body content in chat receipt cards.
- **Compatibility tier `T0`:** Server/client display rendering of committed panel payloads only (`ai-docs/manuals/release-compatibility.md`); no store schema, MCP tool, `/mcp` hello, or `<ws:view>` syntax contract change.

## Constraints

- **Sanitization & safety:** Keep `whiteboardPanelPreview` (`agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go`) strict allow-list sanitization (`sanitizePreviewHTML`, `previewKeptHTMLTags`, `previewDroppedHTMLTags`); never emit `<iframe>`, `<script>`, `<style>`, `<svg>`, or unsanitized XML attributes into chat cards, and avoid `html.WithUnsafe()`.
- **Bounded preview budget & lightweight chat view (`(2082)=a`):** Enforce strict server-side bounded top-snippet truncation — extract only top-level structured metadata (`title`, `subtitle`, `eyebrow`, `lead`, `<v:mermaid title="...">`) capped to tight per-field and total rune/line budgets (within existing `panelPreviewMaxNonEmptyLines` / `panelPreviewMaxRunes`), never copy full `<ws:view>` bodies or heavy DOM into chat cards, emit zero `ws-view` JS/CSS/Mermaid runtime assets, leave panel-diff snapshots untouched, and decode XML entities safely (matching `ad3c8b6cd` semantics without double-escaping).
- **Visual style & i18n:** Reuse existing `.wbupdate-preview-*` classes and tonal surfaces per `ai-docs/manuals/dashboard-style.md`; localize any new badge/fallback labels via `wsi18n` tables if added.
- **Tests:** Follow `ai-docs/manuals/testing.md`; cover mixed prose + `<ws:view>`, standalone `<ws:view>` panels, nested `<v:article>` / `<v:mermaid>` titles, and malicious/malformed XML attributes.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

## Prior Decisions

- 261201-feat-ws-unified-wref-syntax (2026-12-01, commit 33883b06): "Keep preview slicing before shared preparation and authored sanitization before owned chip restoration." — bearing: constrains
- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, Decisions): "server-side panel previews, and panel-diff snapshots keep today's display of the source text and never receive ws-view assets." — bearing: superseded-in-part by `(2082)=a` (chat receipt preview extracts bounded semantic metadata only; asset ban and panel-diff snapshots remain intact)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | whiteboard_preview.go plus Go and browser tests under agents-plugin-tool/internal/wsdashboard/ |
| scope.surface | internal | whiteboardPanelPreview is private; committed receipt rendering only |
| scope.new_public_symbol | no | Phase 1 adds a private preview extractor, no public API requested |
| scope.new_type_contract | no | Existing payload-to-preview pipeline; no new shared signature or persisted type requested |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/whiteboard_effects_test.go; agents-plugin-tool/internal/wsdashboard/whiteboard_effects_browser_test.go |
| complexity.reuse_points | confirmed | Read whiteboardPanelPreview, preSlicePanelPayload, consumeHTMLFragment, sanitizePreviewHTML and existing badge CSS |
| complexity.side_effect_risk | moderate | Shared preview parsing and slicing affect all committed receipt payloads |
| risk.correctness | moderate | Truncation, malformed tags and single-pass entity decoding interact with summary extraction |
| risk.fit | moderate | Article metadata and nested lead content must map to a bounded receipt without changing the DSL |
| risk.test | moderate | Existing receipt tests need new view cases; browser acceptance requires WS_PLAYWRIGHT_MODULE and non-short execution |
| risk.security_or_contract | high | Untrusted XML metadata enters template.HTML receipt output and must retain allow-list sanitization |

## Phases

### Phase 1: Semantic summary extractor and chat receipt card rendering

Add a `<ws:view>` semantic summary extractor in `agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go` that replaces `<ws:view>` blocks **before** `preSlicePanelPayload` (`whiteboard_preview.go#L159, #L216`) — preserving `33883b06`'s slicing-before-preparation order while ensuring nested `<v:article>` (`title`, `subtitle`, `eyebrow` attributes), `<v:lead>` child element text, or `<v:mermaid title="...">` metadata past the 12-line / 720-rune raw cut is not lost — with safe single-pass XML entity decoding, strict server-side bounded top-snippet truncation per `(2082)=a` (output capped by per-field limits and `panelPreviewMaxNonEmptyLines=12` / `panelPreviewMaxRunes=720` so full `<ws:view>` bodies are never copied into chat cards), and graceful fallback when metadata is absent. Integrate it into `whiteboardPanelPreview` alongside existing `wbupdate-preview-badge` / `sanitizePreviewHTML` formatting, emitting zero `ws-view` JS/CSS/Mermaid assets and leaving panel-diff snapshots untouched.

Verification:

- Go unit tests in `agents-plugin-tool/internal/wsdashboard/` covering `<ws:view>` panels with `title`/`subtitle`/`eyebrow`/`lead`, `<v:mermaid title="...">`, entity-encoded titles, prose-plus-view panels, oversized `<ws:view>` payloads (proving strict server-side top-snippet byte/rune/line caps, zero full-body leakage, and zero `ws-view` assets), malformed/unclosed `<ws:view>`, and XSS attribute stripping.
- Playwright browser test verifying rendered whiteboard receipt cards in chat display the concise bounded semantic summary without raw XML tags or layout overflow.

## Implementation checkpoint - 2026-12-03

- Branch: `impl/track/v0.55.1/filth-ooze-yeast`, based on `9d406b05f`.
- Partial implementation: `c09b81032` adds bounded article title/subtitle/eyebrow,
  nested lead text and Mermaid-title extraction before raw slicing, retaining
  the existing reference preparation and sanitizer order. It preserves code
  fences/spans and leaves panel-diff rendering untouched. Per-field limits are
  48/120/160/240 runes (eyebrow/title/subtitle/lead), with 120 for diagram
  titles, then the shared 12-line/720-rune source cap. UTF-8 source bytes
  are consequently bounded by four times that rune cap.
- Contract audit: read-only exploration found one production caller in
  `conversation_presentation.go`, no aliases/re-exports, and separate
  panel-diff consumers. Omitted: none.
- Verification passed: `node frontend/build.mjs --install`;
  `python3 scripts/generate-package-assets.py`;
  `go test -count=1 -short -run 'TestWhiteboard(PanelPreview|Effects)|TestWref' ./internal/wsdashboard`
  (focused unit run before browser fixture additions); `git diff --check`.
  Commands ran from `agents-plugin-tool/` except the git check.
- First focused failure: lead text concatenated around skipped unsafe
  elements; fixed the implementation's spacing. An indented-code assertion
  assumed behavior absent in the existing preview renderer; corrected it to
  verify the new extraction leaves that source unchanged.
- Browser fixture compilation initially used the wrong return type for
  `NewWhiteboardEffects`; fixed test setup to check its boolean result.
- **Blocked, next: retry (non-convergence):** two runtime attempts of
  `WS_PLAYWRIGHT_MODULE=/private/tmp/ice-pw/node_modules/playwright WS_WHITEBOARD_EFFECTS_ARTIFACTS=/private/tmp/ws-receipt-view-preview go test -count=1 -v -run '^TestWhiteboardEffectsViewPreviewBrowser$' ./internal/wsdashboard`
  failed at `testdata/whiteboard-view-preview-browser.cjs:20` with
  `locator.click: Timeout 30000ms exceeded` waiting for
  `[data-tab="convo"]`. The second attempt seeded the ring before daemon
  startup and passed HTTP preflight proving four receipt cards were served;
  the initial stale-page-cache hypothesis is therefore disproven. The
  unresolved failure concerns browser document/frame selection or fixture
  navigation; no receipt assertions or geometry checks ran.
- Retained log: `/private/tmp/ws-receipt-view-preview/view-preview-browser.log`.
  No screenshots were produced; no approved visual reference is linked.
- Independent lite review, broader verification, Phase 1 Result and closure
  remain pending. The Worker Protocol requires a higher-tier retry after the
  second failure with the same root cause. No further fix was attempted.
