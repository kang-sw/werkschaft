---
title: "대화창 화이트보드 영수증 카드 <ws:view> 시맨틱 요약 미리보기"
related:
  261201-feat-ws-whiteboard-view-dsl: defines the <ws:view> interactive panel DSL (done)
  261202-feat-ws-view-readable-articles-and-math: adds <v:article> and typography primitives to <ws:view> (done)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6f961c559862ea38
sage-review-completeness-reviewed: 6f961c559862ea38
completed: 2026-12-03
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

### Result (5404245e7) - 2026-12-03

- **Landed:**
  - `agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go` (`c09b81032`, `d7049adbb`): added physical-line `<ws:view>` semantic summary extraction (`replacePreviewViews`, `previewViewSummary`, bounded `summaryTextBuf`) running before `preSlicePanelPayload` so nested `<v:article>` (`eyebrow`, `title`, `subtitle`), `<v:lead>` text, and `<v:mermaid title="...">` metadata past the 12-line / 720-rune raw cut survives while keeping `33883b06`'s slicing-before-reference-preparation and allow-list sanitization order intact and leaving panel-diff snapshots untouched.
  - Enforced strict server-side top-snippet bounds (`48/120/160/240` runes for eyebrow/title/subtitle/lead, `120` for diagram title, then shared `panelPreviewMaxNonEmptyLines=12` / `panelPreviewMaxRunes=720`), single-pass HTML/XML entity decoding, Markdown punctuation escaping (preventing metadata from becoming active links, references, or HTML), torn-sentinel trimming across `preSlicePanelPayload`, dangling-backslash cleanup, inline-tag punctuation preservation in `<v:lead>`, compact inline header layout (`[badge] eyebrow · **title**`, localized `Diagram` badge for diagram-only views) fitting `.wbupdate-panel-body`'s 4-line clamp, and zero `ws-view`/Mermaid runtime asset emission.
  - `agents-plugin-tool/internal/wsdashboard/whiteboard_effects_test.go` (`c09b81032`, `d7049adbb`): unit coverage for article/diagram metadata, single-pass entity decoding, mixed prose+view, missing metadata fallback, unclosed/malformed `<ws:view>`, hostile XML/XSS stripping, sentinel-entity neutralization, oversized multi-field and repeated-view caps, code-fence/code-span/indented examples, inline/dropped/block `<v:lead>` spacing, torn-sentinel boundary window (`panelPreviewMaxRunes-16..panelPreviewMaxRunes`), single-newline prose separation, localized diagram badges (`en`/`ko`), and punctuation-heavy truncation.
  - `agents-plugin-tool/internal/wsdashboard/whiteboard_effects_browser_test.go` & `agents-plugin-tool/internal/wsdashboard/testdata/whiteboard-view-preview-browser.cjs` (`c09b81032`, `d7049adbb`, `5404245e7`): isolated Chromium Playwright acceptance entering through the production shell (`/s/boardsession` + `iframe.sframe.on` contentFrame with `fakeTracker`) at `1280px` and `360px` viewports, verifying all four receipt cards (standalone article, mixed prose+view, diagram-only with `Diagram` badge, and 4 KiB ring-cropped oversized article retaining independently truncated `雪…` title and `Lead words…` lead), zero `BODY-SECRET`/raw XML leakage, zero unsafe/heavy elements, zero `ws-view`/Mermaid requests, zero `pageerror`/`console.error`, and zero horizontal overflow.
- **Decisions:**
  - Compacted view header rendering onto the badge paragraph (`<badge> eyebrow · **title**`, using localized `Diagram` badge for diagram-only views) so eyebrow, title, subtitle, and lead all stay legible inside `.wbupdate-panel-body`'s existing 4-line clamp without adding CSS/JS/i18n keys.
  - Entered the Playwright test through the production shell (`/s/boardsession` + `iframe.sframe.on`) rather than top-level `?frame=1` (which intentionally redirects to the shell per `dashboard.js:71`), and wired `o.Tracker = &fakeTracker{}` to match `TestWhiteboardEffectsBrowser`.
- **Verification:**
  - `env -u WS_MCP_NAMESPACE go test -count=1 -short -run 'TestWhiteboard|TestWref' ./internal/wsdashboard` — pass (`1.441s`).
  - `WS_PLAYWRIGHT_MODULE=/private/tmp/ice-pw/node_modules/playwright WS_WHITEBOARD_EFFECTS_ARTIFACTS=/private/tmp/ws-receipt-view-preview go test -count=1 -v -run '^TestWhiteboardEffects(Browser|ViewPreviewBrowser)$' ./internal/wsdashboard` — pass (`TestWhiteboardEffectsBrowser` `11.69s`, `TestWhiteboardEffectsViewPreviewBrowser` `1.45s` at `1280px` and `360px`; screenshots inspected at `/private/tmp/ws-receipt-view-preview/view-preview-1280.png` and `view-preview-360.png`).
  - `env -u WS_MCP_NAMESPACE go test -count=1 -short ./internal/wstestutil` — pass (`3.805s`).
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wsdashboard ./internal/wswhiteboard` — pass.
  - `git diff --check` — clean.
  - Independent `code-review-lite` (`ae0b39df-01-findings.md` over `9d406b05f..5404245e7`) — clean (0 Critical, 0 Important, 0 Minor).
  - Unchanged frontend/package-asset inputs (`c09b81032`): `node frontend/build.mjs --install` and `python3 scripts/generate-package-assets.py` passed; no frontend or wsflow package files changed thereafter.


## Resolution (2026-12-03)

Implemented bounded `<ws:view>` semantic summary extraction in `whiteboardPanelPreview` (pre-slice metadata extraction for `<v:article>`, `<v:lead>`, and `<v:mermaid title="...">`, single-pass entity decoding, Markdown punctuation escaping, torn-sentinel and per-field truncation guards, compact inline header layout, zero `ws-view`/Mermaid asset emission, and panel-diff isolation) with Go unit tests, Chromium Playwright acceptance at 1280px and 360px, and clean independent `code-review-lite` (`ae0b39df-01-findings.md`).
