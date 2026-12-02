---
title: "<ws:view> 가독형 아티클·기본 Markdown 타이포그래피·온디맨드 LaTeX 수식 렌더링"
related:
  261201-feat-ws-whiteboard-view-dsl: "landed <ws:view> capture, allowlist, and frame contract this ticket extends; its decisions (89)/(91) bound the sanitizer and inner-Markdown scope"
  261201-feat-ws-unified-wref-syntax: "landed wref masking/restore contract; inner Markdown and math must keep it intact"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 74ab6a970e109575
sage-review-design-reviewed: 74ab6a970e109575
completed: 2026-12-02
---

# Readable `<ws:view>` Articles, Layer 1 Markdown Typography, and On-Demand LaTeX Math

## Background

Long-form technical explanations across Werkschaft's whiteboard panels, chat replies, and Companion Messenger bubbles currently hit two compounding readability ceilings:

1. **Layer 1 (Base `.md` typography & missing math):** The shared Markdown stylesheet (`agents-plugin-tool/internal/wswhiteboard/assets/page-items.css`, `page.css`, and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.css`) suffers from five bottlenecks:
   - Flat heading hierarchy (`.md h1..h6 { font-size: inherit; margin: 0 0 4px; }` in `page-items.css` flattens every heading to body size).
   - Cramped vertical rhythm (`14px/1.5` body line-height and `6px`/`2px` block/list margins create dense walls of text, especially in Korean/CJK).
   - Unbounded or badly-bounded measure (and a CJK-hostile `ch`-unit trap where Latin `60ch`/`64ch` caps cause premature mid-panel orphan line wraps on CJK text).
   - Missing `word-break: keep-all` on `.md` prose (while `.msg .bub` sets `overflow-wrap: anywhere`, breaking Korean words mid-syllable).
   - Harsh dark-surface contrast and insufficient tonal separation across blockquotes, code blocks, tables, and rules.
   - No native LaTeX math rendering (`$...$` / `$$...$$`), forcing authors into ASCII approximations or fragile manual HTML superscripts.

2. **Layer 2 (`<ws:view>` article primitives & inner Markdown):** `<ws:view>` currently supports interactive diagrams (`<v:mermaid>`, `<v:node>`, `<v:scene>`, `<v:beat>`), layout grids, cards, tabs, popovers, and drawers, but its block parser passes inner content through as raw HTML without Markdown parsing and has no editorial primitives for dyslexia-friendly scannable articles (semantic inline emphasis, compact hover-to-float / click-to-pin term chips, indented collapsible rigor rails with a sticky global depth lock, editorial beats/steps, contrast comparisons, figures, and metrics). In addition, `SplitReplySegments` in `agents-plugin-tool/internal/wswhiteboard/reply_split.go` does not guard `<ws:view>...</ws:view>` blocks against `<ws:split/>`.

This ticket implements the **rendering layer** (Layer 1 base `.md` typography + on-demand KaTeX MathML, and Layer 2 `<ws:view>` article primitives + inner Markdown + `ws-view` convention update) against the owner-approved interactive mockup at `ai-docs/assets/mockups/261202/ws-view-orbital-v2/` (committed at `9be370eb2`).

## Decisions

### Settled Choices (Whiteboard `(149)`–`(157)`)

- **Two-layer rendering upgrade (`(149)=a`).** Upgrade both Layer 1 (base `.md` CSS typography + Goldmark LaTeX math everywhere Markdown renders) and Layer 2 (`<ws:view>` readable article primitives with inner Markdown rendering and seamless coexistence with existing `<ws:view>` diagrams such as `<v:mermaid>`).
  - *Rejected alternative:* Putting readability solely inside `<ws:view>` leaves plain Markdown replies cramped and flat; putting everything in plain Markdown cannot express hover term chips, collapsible rigor rails, or sticky depth locks.
- **Inner Markdown reaches only inside `<v:article>` (`(172)=a`).** Inner Markdown and math render only within `<v:article>` and its descendants (`<v:mermaid>` source, `code`, `pre`, `script`, `style`, and `textarea` stay literal; runs are dedented; indented code blocks are disabled). A view without `<v:article>` stays byte-identical HTML fragments per `261201-feat-ws-whiteboard-view-dsl` decision (91), which this supersedes only inside `<v:article>`.
  - *Rejected:* Markdown in all content tags everywhere (old stored views with literal `*`, `_`, list-like lines, `$`, or indented HTML would re-render); an explicit `md` / `<v:md>` opt-in (an extra token authors must remember).
- **CRITICAL CJK measure rule (`9be370eb2` live visual inspection).** **Never use Latin `ch` units** (such as `60ch` or `64ch`) for prose, card, or rail `max-width`. Because CJK glyphs are roughly 2× the width of ASCII `0`, `ch`-based caps create premature mid-panel orphan wraps and jagged right margins against full-width diagrams. Always use `max-width: 100%` (aligning prose, `<v:deep>` rails, callouts, and diagrams flush across 880px whiteboard, 480px chat, and 320px companion widths) or explicit `px`/`rem` limits where a bounded overlay width is required (e.g., floating popover `width: min(370px, calc(100% - 12px))`).
- **Approved `ws-view-orbital-v2` visual & interaction contract (`(150)=a`, `(156)=a`).** Match the exact DOM structure, CSS tokens, typography metrics, Gestalt vertical spacing, and interaction state machine of the approved reference mockup:
  - HTML: `ai-docs/assets/mockups/261202/ws-view-orbital-v2/index.html`
  - CSS: `ai-docs/assets/mockups/261202/ws-view-orbital-v2/styles.css`
  - Controller & fixtures: `ai-docs/assets/mockups/261202/ws-view-orbital-v2/app.js`, `ai-docs/assets/mockups/261202/ws-view-orbital-v2/mock-api.js`
  - "Exact" (as scoped by `(170)=a` below) binds layout, DOM structure, typography, spacing, radii, tint percentages, and interactions — not the mockup's standalone hex palette.
- **Colors resolve through host tokens (`(170)=a`).** Article primitives take body/muted ink and tonal accents from the existing `--wb-*` / `--wsv-*` host tokens (`--wb-fg`, `--wsv-blue|green|amber|purple|red`, `--wsv-muted-accent`, and their light/dark values), keeping light/dark parity and matching adjacent `<ws:view>` diagrams in the same view. Tint percentages from the mockup (e.g. `color-mix(... 18% ...)`) apply over these tokens. The `<v:em>` dark ink pairs listed in the Design Contract stay literal. The side-by-side capture comparison tolerates hue differences that come from host tokens.
  - *Rejected:* retuning the global `--wsv-*` dark fallbacks to the mockup hexes (shifts every existing `<ws:view>` diagram's colors, a regression against the Backward clause); an article-only token set with the mockup hexes (two accent palettes in one view).
- **On-demand LaTeX math via vendored KaTeX `output: "mathml"` (`(157)=ok`, assumed technical decision).**
  - Vendor a single offline IIFE KaTeX JS bundle (~270 KB, MIT license) under `agents-plugin-tool/internal/wswhiteboard/assets/katex/` with `LICENSE` and `README.md` (mirroring `assets/mermaid/`).
  - Render exclusively with `output: "mathml"`, `trust: false`, `strict: "ignore"`, `throwOnError: false`. Zero `.woff2` font files and zero KaTeX HTML-font CSS are bundled; MathML renders natively in Chromium/Electron/WebKit/Firefox using local system math fonts (`"Cambria Math", "STIX Two Math", Georgia, "Times New Roman", serif`), works completely offline, and requires zero external network requests even inside opaque-origin `srcdoc` iframes.
  - Zero runtime cost on pages/frames without math: emit/load the content-hashed `wb-katex-<12hex>.js` asset on demand only when math nodes are present.
  - Goldmark inline math parser registers at priority `150` (between `codePathParser` at `100` and `NewLinkParser` `200` / `NewRawHTMLParser` `400` / `NewCJKEmphasisParser` `500`). Priority only orders parsers sharing a trigger byte, and `$` shares none with these; what actually keeps `` `$x$` `` a code span and `$a_1*b_2$` one math span is goldmark's left-to-right scan plus the math parser consuming the whole `$...$` span (so `_`/`*` inside it never reach emphasis). The listed tests, not the priority number, are the guarantee. Block math (`$$...$$`) runs after fenced code blocks (`700`) and before blockquotes/paragraphs (`800`/`1000`), e.g. priority `750`.
  - Inline `$...$` follows Pandoc boundary rules to prevent currency false positives (`$5`, `$100`, `$5 and $10`): opening `$` must not be backslash-escaped and must be immediately followed by a non-whitespace byte; closing `$` must be immediately preceded by a non-whitespace byte and must **not** be immediately followed by an ASCII digit (`0-9`).
  - *Rejected alternatives:*
    - KaTeX HTML output (`output: "html"` / `"htmlAndMathml"`) — requires ~20 `.woff2` font files and font URLs that complicate opaque-origin `srcdoc` frames and bloat binary size.
    - MathJax — significantly larger bundle and heavier DOM/startup overhead.
    - External CDN `<script>` / `<link>` — violates offline/zero-network security posture.
- **Compatibility Tier: T1 (display-degraded, patch-safe).**
  - *Forward (new `<ws:view>` article markup and `$...$`/`$$...$$` math -> older binary):*
    - `<ws:view>` capture (`agents-plugin-tool/internal/wswhiteboard/ws_view.go:47-69`) and reference scan (`ws_view.go:108-177`) treat the block as opaque markup without rejecting unknown child tags.
    - Older `ws-view.js` (`agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js:845-849`) unwraps any non-dangerous unknown tag (`!SAFE_TAGS.has(tag)`) into a `DocumentFragment` and compiles its children, so `<v:article>`, `<v:lead>`, `<v:beat>` (outside `<v:mermaid>`), `<v:steps>`, `<v:step>`, `<v:compare>`, `<v:em>`, `<v:term>`, `<v:deep>`, `<v:figure>`, and `<v:metric>` degrade to readable inline/block child content with zero errors or crashes. Attribute-only labels (`label`, `summary`, `badge`) on unknown tags are omitted by the older renderer; stored ring/whiteboard text is untouched.
    - Older Goldmark pipelines (`agents-plugin-tool/internal/wswhiteboard/markdown.go:117-183`) have no math parser, so `$...$` and `$$...$$` render as literal text without modifying stored content.
  - *Host↔frame message `{wbDoc: "viewport"}`:* the dashboard host scripts and the frame scripts (`doc-frame.js`, `ws-view.js`) are embedded assets served by the same daemon binary, so no cross-version pairing arises. A frame that ignores the unknown message type (as current frames do) just leaves the depth-lock bar unstuck, which is display-only.
  - *Reopen (reopening on the new binary):* Because stored whiteboard entries and conversation ring records remain plain Markdown + `<ws:view>` source, reopening on the new binary renders full articles and MathML with zero migration and zero data loss.
  - *Backward (old `<ws:view>` diagrams and plain Markdown -> new binary):* Existing `<v:mermaid>`, `<v:node>`, `<v:scene>`, `<v:beat>` (nested inside `<v:mermaid>`), `<v:split>`, `<v:grid>`, `<v:stack>`, `<v:row>`, `<v:tabs>`, `<v:tab>`, `<v:card>`, `<v:callout>`, `<v:badge>`, `<v:kv>`, `<v:trigger>`, `<v:when>`, `<v:popover>`, `<v:drawer>`, and raw HTML inside `<ws:view>` preserve existing behavior without regressions: stored views contain no `<v:article>`, and inner Markdown/math apply only inside `<v:article>` (`(172)=a`), so their capture stays byte-identical.

## Constraints

### Explicit Out-of-Scope Boundaries
- **No AI writing-style / speaking guidelines ("말하는 방법").** Do **not** edit `lead-workflow-manual.md`, `whiteboard.md`, or lead persona/writing prompts in this ticket. Writing-style guidance is tracked separately after `merge-lead-discuss-into-manual` lands (per `(153)=b`) and owner review.
- **Zero external network calls / zero CDN dependencies.** All KaTeX, CSS, and JS assets must be vendored or generated locally and served by the daemon (including for opaque-origin `srcdoc` frames).
- **Do not break existing `<v:beat>` inside `<v:mermaid>`.** `<v:beat focus="...">` nested inside `<v:mermaid>` remains the Mermaid camera scrollytelling beat; editorial `<v:beat num="..." title="...">` applies only outside `<v:mermaid>`.
- **Do not bloat compact Markdown contexts.** Layer 1 `.md` heading/rhythm upgrades must preserve compact overrides for `.wbupdate-panel-body.md`, `.tk .ctext.md`, and inline `.opt .md` cards.
- **Do not run local Windows `go test`.** Due to AhnLab V3 real-time scanning overhead, run all Go test commands remotely on `w5090` via `D:/sys_lock.sh remote w5090 run "<cmd>"`.

### Applicable Implementation Convention Manuals (`AGENTS.md`)
Read each matching manual before editing files under its paths (`frontend-typescript.md` applies only when authoring new independent TypeScript modules; do not convert legacy classic `.js` files as a side effect):
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/)

### Performance & Security Invariants
- Follow `ai-docs/manuals/performance.md`: zero extra disk I/O per render; cache content-hashed embedded assets in memory (`sync.Once` / `loadAssets()`).
- Follow `ai-docs/manuals/dashboard-style.md`: borderless Material tonal surface ladder, calm dark ink (never pure `#fff`), `color-mix()` washes, `prefers-reduced-motion: reduce`, light + dark theme parity (`:root`, `:root[data-theme="dark"]`, `@media (prefers-color-scheme: dark)`), and `overflow: clip` (never bare `overflow: hidden`) on rounded ancestors of `position: sticky` bars.
- KaTeX must always run with `trust: false` and `output: "mathml"`. `sanitizeReply` (`sanitize.go`, reply/chat surfaces) and the `ws-view.js` allowlist (for `<ws:view>` content, including its inner Markdown output) must reject `<script>`, `<iframe>`, `on*` handlers, unsafe URL schemes, and spoofed attributes. Panel and topic raw bodies keep decision (89) of `261201-feat-ws-whiteboard-view-dsl`: they pass raw HTML (inline scripts included) through the raw pipeline inside `frameSandbox`; add no Go-side sanitizer for them.
- All new UI chrome strings must be added to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`en`, `ko`, `ja`, `zh-Hans`, `zh-Hant`, `de`, `es`, `fr`, `it`, `pt-BR`, `ru`) under `js.wb.*` (so `frameKeyPrefix = "js.wb."` delivers them automatically to opaque-origin frames via `frameI18nFiles[lang]`), passing `wsi18n/keys_test.go`.

## Design Contract (Literal Reference from `ws-view-orbital-v2`, `9be370eb2`)

The implementing worker must realize the following literal contract without inventing ad-hoc metrics or deviating from `ai-docs/assets/mockups/261202/ws-view-orbital-v2/`:

### 1. `<ws:view>` Article Primitives & Tag API

| Tag | Attributes | Rendered Role & Behavior |
|---|---|---|
| `<v:article>` | `title`, `subtitle`, `eyebrow`, `depth-lock` (`"true"`/`"false"`, auto-enabled if `>= 1` `<v:deep>` exists unless `"false"`) | Editorial root (`.wsv-art-root`), optional header (`.wsv-art-header`: eyebrow, H1 `22px/1.32` `fw:800`, subtitle `14px/1.6`), sticky global depth-lock bar (`.wsv-depth-sticky`), and vertical beat stack (`.wsv-beats-stack`). |
| `<v:lead>` | — | Concept thesis line (`.wsv-beat-lead`: `14.8px`, `fw:600`, `line-height: 1.6`, primary ink), grouped tightly (`5px` gap) with adjacent bullet list inside `.wsv-beat-block`. |
| `<v:beat>` *(outside `<v:mermaid>`)* | `num`, `title`, `id` | Numbered scannable section (`.wsv-beat-section`, `gap: 10px`) with `.wsv-beat-head` (`.wsv-beat-num` mono badge + `.wsv-beat-title` `16px/1.36` `fw:750`) and `.wsv-beat-prose-box` (`gap: 13px`). *(Inside `<v:mermaid>`, `<v:beat focus="...">` retains existing diagram scrollytelling behavior.)* |
| `<v:steps>` / `<v:step>` | `num` (auto-numbered `01`, `02`, ... if omitted), `title`, `tone` | Ordered editorial step sequence sharing `.wsv-beats-stack` / `.wsv-beat-section` visual cadence for procedural explanations. Not drawn in the mockup: `tone` sets the step's number-badge accent through the existing `.wsv-tone-*` → `--wsv-accent` mapping (default `blue`). |
| `<v:em>` | `tone`: `red`, `blue`, `amber`, `green`, `purple` (aliases: `danger`→`red`, `accent`→`blue`, `ok`→`green`, `warn`→`amber`) | Snug semantic inline emphasis (`.wsv-em.wsv-em-<tone>`): `display: inline; padding: 1px 5px; border-radius: 5px; font-weight: 700; box-decoration-break: clone;`. |
| `<v:term>` | `label` (inline chip text), `tone`, `title` (popover heading; defaults to `label`), `tag` (optional pill shown ONLY inside popover header, NEVER inline), `formula` (optional TeX/code block rendered inside popover) | Compact inline knowledge chip button (`.wsv-term-chip`: 5.5px tonal dot + label text ONLY, `padding: 1px 7px`, `border-radius: 6px`, dotted tonal bottom rule, `font-size: 0.87em; font-weight: 650; line-height: 1.4`). Body holds the definition: Markdown inside `<v:article>`, HTML elsewhere (`(172)=a`), plus optional inline SVG/diagram. Never renders `tag` or `formula` inline so chips never become wrap bricks. |
| `<v:deep>` | `summary`, `badge`, `tone`, `open` (presence flag for initial open state) | Indented collapsible rigor rail (`.wsv-deep-rail`): `max-width: 100%; margin-left: 8px; padding-left: 11px; border-left: 2.5px solid ...`, full-width trigger button (caret + summary + optional mono badge), CSS Grid `grid-template-rows: 0fr -> 1fr` (`200ms cubic-bezier(0.2, 0, 0, 1)`) animated body for equations, concise notes, and `<v:kv>` rows. |
| `<v:compare>` | `cols` (default `"1:1"`) | Responsive 2-column contrast grid (`.wsv-compare-grid`: `repeat(2, minmax(0, 1fr))`, `gap: 12px`; collapses to 1 column at `@container wsv (max-width: 560px)`) housing `<v:card>` items. |
| `<v:callout>` | `title`, `tone` (default `blue`) | Full-width (`max-width: 100%`) accent-bar takeaway card (`3px` left accent bar, `0 9px 9px 0` radius, `padding: 11px 14px`, `line-height: 1.68` inside articles) with full inner Markdown support inside `<v:article>` (HTML fragment body elsewhere, `(172)=a`). |
| `<v:figure>` | `title`, `caption`, `tone` | Borderless tonal figure container (`.wsv-figure`: `border-radius: 12px`, `padding: 13px 14px 12px`, recessed surface + specular bevel, optional header/caption) wrapping diagrams, SVGs, or images at `max-width: 100%`. |
| `<v:metric>` | `label`, `value`, `unit`, `delta`, `tone` | Tabular-nums quantitative metric tile (`.wsv-metric`, `font-variant-numeric: tabular-nums`) usable standalone or inside `<v:grid>` / `<v:row>`. Not drawn in the mockup: `delta` is literal text shown after the value, colored by `tone` (the author picks it; no sign inference); `tone` defaults to muted. |

### 2. Typography, Gestalt Vertical Spacing, & Color Tokens

```css
/* Exact Gestalt rhythm & typography metrics from ws-view-orbital-v2/styles.css */
/* (the mockup's selectors are unprefixed — .art-root, .beats-stack, .beat-section, .deep-rail, .term-chip, .depth-sticky, .compare-grid, .v-em — at styles.css#L522, #L562, #L568, #L894, #L701, #L400, #L1369, #L668; the .wsv- prefix below is the production name under .wsv-view) */
/* NEVER use Latin ch units for prose/rail max-width — always max-width: 100% */
.wsv-art-root       { word-break: keep-all; overflow-wrap: break-word; text-align: left; }
.wsv-art-header     { max-width: 100%; margin-bottom: 18px; }
.wsv-art-h1         { font-size: 22px; font-weight: 800; line-height: 1.32; letter-spacing: -0.02em; }
.wsv-art-subtitle   { font-size: 14px; line-height: 1.6; }
.wsv-beats-stack    { display: flex; flex-direction: column; gap: 22px; }   /* Beat-to-beat gap */
.wsv-beat-section   { display: flex; flex-direction: column; gap: 10px; }   /* Beat-to-deep / embed gap */
.wsv-beat-prose-box { max-width: 100%; display: flex; flex-direction: column; gap: 13px; } /* Sub-group gap */
.wsv-beat-block     { display: flex; flex-direction: column; gap: 5px; }    /* Lead-to-bullet gap */
.wsv-beat-lead      { margin: 0; font-size: 14.8px; font-weight: 600; line-height: 1.6; }
.wsv-scannable-list { display: flex; flex-direction: column; gap: 5px; }    /* Sibling bullet gap */
.wsv-scannable-list li { padding-left: 17px; font-size: 14.6px; line-height: 1.6; }
.wsv-deep-rail      { max-width: 100%; margin-left: 8px; padding-left: 11px; border-left-width: 2.5px; }
.wsv-em             { display: inline; padding: 1px 5px; border-radius: 5px; font-weight: 700; box-decoration-break: clone; }

/* Container responsive scale (@container wsv) */
/* <= 600px: h1 19px, subtitle 13.4px, beat-title 15px, lead/li 14px / 1.6 */
/* <= 380px: h1 17.5px, subtitle 12.8px, beat-title 14.2px, lead/li 13.5px / 1.58, deep-rail ml 4px pl 9px */
```

Colors resolve through the host tokens (`(170)=a`): production uses `--wb-fg` for body ink, `--wsv-muted-accent` / `--wb-muted-fg` for muted ink, and `--wsv-*` for tonal accents, with their light and dark values. The mockup hexes below are reference values only:
- Dark body ink: calm off-white, never pure `#fff`. `#d9dde7` / `#e6e8ee` are the mockup's `--fg-body` / `--fg-primary` (ai-docs/assets/mockups/261202/ws-view-orbital-v2/styles.css#L16-L17), not `--wb-fg`: the tree's dark `--wb-fg` is `#e7e7e4` (agents-plugin-tool/internal/wswhiteboard/assets/page.css#L57, ws-view.css#L28); muted ink `#9aa2b2` / `#767f91` are the mockup's `--fg-secondary` / `--fg-muted` (styles.css#L18-L19). The mockup is dark-only (no light-theme rules), so light-mode values derive from host tokens.
- Tonal accents: blue `#5b9bf0`, green `#5cc46a`, amber `#e0a84a`, purple `#a57bf0`, red `#f0797e` are the mockup's `--acc-*` tokens (styles.css#L22-L26); the existing `--wsv-*` variables carry different dark fallbacks (`--wsv-blue` `var(--wb-primary, #7aa2ff)`, `--wsv-purple` `#b59eff`, `--wsv-amber` `var(--wb-warn-ink, #e0a36c)`, `--wsv-red` `var(--wb-fail, #f0797e)`; agents-plugin-tool/internal/wswhiteboard/assets/ws-view.css#L70-L75, #L128-L134). Production keeps the `--wsv-*` values (`(170)=a`).
- `<v:em>` dark tint/ink pairs: red `18%` / `#ff9da2`, blue `17%` / `#9dc5ff`, green `16%` / `#8ee09a`, amber `17%` / `#f3c87b`, purple `18%` / `#cfb7ff` (and high-contrast light-mode pairs derived from `--wsv-*` + `var(--wb-fg)`).

### 3. Interaction State Machine

1. **`<v:term>` Floating Hover/Pin Popover & Narrow Fallback:**
   - Constants: `HOVER_OPEN_MS = 100`, `HOVER_CLOSE_MS = 200`, narrow breakpoint `containerWidth <= 360`.
   - Wide (`> 360px`): hovering a `.wsv-term-chip` opens a shared frosted-glass `.wsv-term-popover` (`role="dialog"`) after `100ms`, positioned centered beneath the chip, clamped horizontally within `[4px, hostW - popW - 4px]` (`popW = min(370, max(240, hostW - 16))`), flipping above the chip if it would clip the bottom edge. Moving the pointer from chip to popover cancels the `200ms` close timer (hover-bridge). Clicking a chip pins the popover (`data-pinned="true"`, shows localized "Pinned" pill and Esc hint); clicking the same pinned chip, clicking Close, clicking outside, or pressing `Escape` dismisses it. Keyboard focus + Enter/Space toggles pinned open.
   - Narrow (`<= 360px`, e.g., 320px Companion Messenger): hover open/close is disabled; clicking/tapping a chip inserts/toggles an in-flow `.wsv-term-inline-card` directly under the host `<li>` or block parent (single-column grid).
2. **Sticky Global Depth Lock & `<v:deep>` Synchronization:**
   - Modes: `intuition` ("핵심만" — collapse all `<v:deep>` rails, dim closed rails to `opacity: 0.62` lifting to `1` on hover), `standard` ("설명 펼치기" — selective/individual toggle; if all closed or all open when clicked, opens the first rail or default-open rails), `deep` ("상세" — expand all `<v:deep>` rails).
   - Stickiness in height-sized frames: chat, Companion, and inline panel frames report their content height (`{wbDoc: "height"}`, `doc-frame.js`) and the host sizes the iframe to fit, so the frame document never scrolls and native `position: sticky` never engages there. In those frames the host relays the iframe's visible-top offset to the frame over the existing host→frame `postMessage` channel (alongside `{wbDoc: "size"}` / `"theme"`; e.g. a new `{wbDoc: "viewport", top}` sent on host scroll/resize, rAF-throttled), and `ws-view.js` offsets the bar to that top, clamped within the `<v:article>` bounds. In self-scrolling panes (maximized panels, the standalone page) native `position: sticky` applies unchanged.
   - Sticky bar (`.wsv-depth-sticky`, `position: sticky; top: 0; z-index: 35`) displays the lock status badge (`data-locked="collapsed|free|expanded"`), tabular-nums open counter (`openCount/total`), and 3-way segmented control. Toggling an individual `<v:deep>` rail updates the counter and automatically synchronizes the mode (`0` open → `intuition`, all open → `deep`, partial → `standard`). The initial mode is `standard` (free) whatever the initial `open` flags, matching the mockup (`app.js#L32` `depthMode: 'standard'`); the sync rule applies from the first toggle on.
   - All chrome strings (3 depth buttons, lock badges, counter format, term pinned badge, close label, hover/pin hint, default deep trigger prefix) use `wsT("js.wb.view.*")` with English fallback.

## Prior Art

- Vendored offline IIFE asset + content-hash serving + opaque-origin `publicAsset` exemption: `MermaidAsset()` in `agents-plugin-tool/internal/wswhiteboard/markdown.go`, `serveMermaid` in `agents-plugin-tool/internal/wsdashboard/page_history_routes.go`, `publicAsset` in `agents-plugin-tool/internal/wsdashboard/access.go`, and lazy host loader in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js`.
- CJK-aware Goldmark inline parser priority registration: `NewCJKEmphasisParser()` in `agents-plugin-tool/internal/wswhiteboard/cjk_emphasis.go` and `inlineParsers()` in `agents-plugin-tool/internal/wswhiteboard/markdown.go`.
- `<ws:view>` block capture, reference resolution, and sandboxed frame assembly: `ws_view.go`, `reply_view.go`, `render.go`, `assets/ws-view.js`, `assets/ws-view.css`.
- Frame-scoped i18n subsets: `frameKeyPrefix = "js.wb."` and `frameI18nFiles` in `agents-plugin-tool/internal/wswhiteboard/render.go` + `agents-plugin-tool/internal/wsi18n/keys_test.go`.

## Prior Decisions

- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, commit 7bdd3bf3): "Capture source is byte-preserving apart from resolved wref chips and collision-free script-closing escapes; no persisted shape changes or additional per-render file operations." — bearing: constrains (outside `<v:article>`); supersedes 261201-feat-ws-whiteboard-view-dsl (91) inside `<v:article>`: `(172)=a` renders inner Markdown + math there, while stored source and persisted shape stay unchanged
- 261201-feat-ws-whiteboard-view-dsl decision (91): "`<v:node>` / `<v:card>` / `<v:beat>` bodies are HTML fragments, not Markdown." — bearing: supersedes, scoped to `<v:article>` descendants only (`(172)=a`); every view without `<v:article>` keeps (91) unchanged
- 261201-feat-ws-whiteboard-view-dsl decision (89): panel bodies keep raw HTML/inline scripts inside `frameSandbox`; no Go-side sanitizer for panel bodies — bearing: constrains
- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, commit 7bdd3bf3): "Extend FrameAsset so existing dashboard public routes serve view assets without adding an API." — bearing: supports
- 0d71755a (2026-12-01, commit): "Fix 5 live ws:view dogfood UX issues: upgrade same-key literal reply rows when server supplies compiled doc-frame, render companion-authored ws:view HTML in sandboxed frames, fill maximized diagram panels..." — bearing: constrains
- 261201-feat-ws-unified-wref-syntax (2026-12-01, commit 5c86032e): "Mask complete tokens before Markdown/HTML, restore only once in HTML text nodes, preserve raw code/pre source, and keep paired labels textual." — bearing: constrains
- c489401a (2026-11-29, commit): "All three renderers build explicit inline lists, so priority-500 replaces the default emphasis parser rather than duplicating it." — bearing: constrains
- 2477a110 (2026-11-09, commit): "Implemented as a thin wrapper over goldmark's code span parser (codePathParser) ... The renderer's existing link path then does all resolution" — bearing: supports
- 261113-bug-ws-release-gate-sweep-fixes (2026-11-13, commit e512d80d): "Ticket #7 / Decision 7 ((533)=b): keep the inline pipeline minus emphasis." — bearing: constrains
- 3ae2ff49 (2026-12-02, commit): "Created v2 dyslexia-friendly synthesis mockup for <ws:view> readable articles ... hover auto-floating knowledge chips (<v:term> with hover-bridge & click-pin + 320px inline f..." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/{markdown.go, ws_view.go, reply_split.go, reply_view.go, render.go, sanitize.go, assets/*}, wsdashboard/{page_routes.go, access.go, pages.go, frame_assets.go, assets/* (incl. viewport-relay senders dashboard-frames.js, dashboard-board-mount.js, dashboard-board-staging.js, cards-sheet.js, dashboard-companion-messenger.js)}, wsdoc/conventions/ws-view.md, wsi18n/tables/*.json (11 files) |
| scope.surface | cross-module | new KaTeXAsset exported from wswhiteboard consumed by wsdashboard (page_routes.go, access.go publicAsset, pages.go); new wsi18n keys; new ws-view tags |
| scope.new_public_symbol | yes | KaTeXAsset() in wswhiteboard (mirrors exported MermaidAsset at markdown.go#L62); window.wbKatexFile; wb-katex-<12hex>.js route |
| scope.new_type_contract | yes | new math AST nodes/parsers/renderers in math.go; pageData.hasMath, replyView.math (replyView is currently {source, mermaid}, reply_view.go#L13); new v:* tag/attribute contract |
| scope.test_surface | existing | wswhiteboard/ws_view_test.go, reply_split_test.go, sanitize_test.go, testdata/ws-view.test.cjs, testdata/ws-view.browser.cjs, ws_view_browser_test.go, wsdashboard/chat_view_browser_test.go, localhost_auth_test.go, wsdoc/ws_view_convention_test.go, wsi18n/keys_test.go; new-file tests also expected (math tests) |
| complexity.reuse_points | confirmed | MermaidAsset/serveMermaid/publicAsset/mermaid-init.js/dashboard-conv-navigation.js#L537 loader, NewCJKEmphasisParser, frameKeyPrefix frame i18n subset (read in tree) |
| complexity.side_effect_risk | high | changes shared .md CSS for every Markdown surface (page-items.css#L128-L132), adds inline/block parsers to all three Markdown pipelines, and rewrites ws:view inner-content handling |
| risk.correctness | high | Pandoc $ boundary vs CJK emphasis and currency text; Markdown preprocessing inside ws:view must keep v:mermaid, code, pre literal and wref masking intact |
| risk.fit | moderate | mockup selectors are unprefixed while the ticket names .wsv- classes; mockup accent hexes differ from ws-view.css --wsv-* fallbacks (settled by (170)=a: host tokens win) |
| risk.test | high | needs w5090-only Go runs, headless-Chrome side-by-side captures at 880/480/320px, and new KaTeX and hover/pin state-machine browser tests |
| risk.security_or_contract | high | sanitizer allowlist gains data-ws-math, KaTeX runs on author TeX, new asset served to opaque-origin frames without cookies, T1 compatibility surface (release-compatibility.md) |

## Phases

### Phase 1: Backend Goldmark Math, `<ws:view>` Inner Markdown & Sanitizer, `SplitReplySegments` Guard, and `ws-view` Convention

**Goals**
1. **Goldmark LaTeX math extension (`agents-plugin-tool/internal/wswhiteboard/math.go`):**
   - Implement inline math (`$...$`) and display/block math (`$$...$$`) AST nodes, parsers, and HTML renderers.
   - Register inline math at priority `150` (`100 < 150 < 500`, after `codePathParser` and before links, raw HTML, and `NewCJKEmphasisParser`) in `inlineParsers()` (both block and inline pipelines where emphasis is enabled; keep `TextInline` literal).
   - Register block math (`$$...$$`) at priority `750` (after `NewFencedCodeBlockParser` at `700`, before blockquotes/paragraphs) in `blockMarkdown()`.
   - Enforce Pandoc `$` boundary rules so currency strings (`$5`, `$100`, `$5 and $10`, `cost $50.`) and escaped `\$` stay literal text while `$E = mc^2$`, `$a_1 + b_2$`, and multi-line `$$...$$` parse cleanly.
   - Emit semantic, XSS-safe placeholders containing HTML-escaped TeX source: `<span class="ws-math ws-math-inline" data-ws-math="inline">...</span>` and `<div class="ws-math ws-math-block" data-ws-math="block">...</div>`, and set a `pageData.hasMath` (and `replyView.math`) boolean flag whenever a math node is emitted.
   - Update `agents-plugin-tool/internal/wswhiteboard/sanitize.go` so `data-ws-math` (restricted to `"inline"` or `"block"` on `span`/`div` carrying `ws-math`) survives `sanitizeReply()` cleanly, and `PlainHTML()` preserves readable TeX text.
   - Update `IsBlock()` in `markdown.go` so block math is treated as block content (never placed inside an inline option `<button>`).
2. **Vendored KaTeX asset plumbing (`output: "mathml"`):**
   - Vendor `katex.min.js` (single-file IIFE build, zero `.woff2` fonts), `LICENSE`, and `README.md` under `agents-plugin-tool/internal/wswhiteboard/assets/katex/`. Use the latest stable KaTeX release's `dist/katex.min.js` as published (it is already a self-contained UMD/IIFE; no rebuild). `README.md` records, like `assets/mermaid/README.md`, the npm package version and `dist/` file, the license, why this build, and the `npm pack katex@<x.y.z>` update procedure.
   - Expose `KaTeXAsset() (name string, data []byte)` (content-hashed `wb-katex-<12hex>.js`) and `math-init.js` (mirroring `MermaidAsset()` + `mermaid-init.js`).
   - Serve `KaTeXAsset()` in `agents-plugin-tool/internal/wsdashboard/page_routes.go` and exempt it in `agents-plugin-tool/internal/wsdashboard/access.go` (`publicAsset`) so opaque-origin `srcdoc` frames load it without cookies.
   - Thread `hasMath` / `viewMath` through `pageData`, `Regions`, `TopicUnit`, `framedDoc`, `replyView`, and `frameDocument` (`render.go`, `reply_view.go`) so frames inject `<script src="<KaTeXFile>"></script><script><mathInit></script>` **only** when math is present, and expose `window.wbKatexFile` on the dashboard host page (`pages.go`, `frame_assets.go`, `dashboard.tmpl`).
3. **`<ws:view>` inner Markdown preprocessing (`ws_view.go`):**
   - Extend `resolveViewReferences` (or add a companion `<ws:view>` preprocessor) to render inner Markdown runs (headings, lists, paragraphs, bold/code, inline/block LaTeX math, `<ws:wref>`) **only inside `<v:article>`** (`(172)=a`): the content of every descendant of `<v:article>` (`<v:lead>`, `<v:beat>`, `<v:steps>`/`<v:step>`, `<v:compare>`, `<v:card>`, `<v:callout>`, `<v:deep>`, `<v:term>`, `<v:figure>`, and any other `<v:*>` nested there), while strictly preserving literal content inside `<v:mermaid>` diagram source, `<code>`, `<pre>`, `<script>`, `<style>`, and `<textarea>`, and preserving all `<v:*>` tags and attributes intact for `ws-view.js`. Each Markdown run is dedented (common leading whitespace stripped) and indented code blocks are disabled inside views, so pretty-printed authoring never turns into code blocks.
   - Outside `<v:article>`, view source is left exactly as decision (91) specifies (HTML fragments, byte-identical apart from wref chips); the existing byte-identical capture tests stay green unchanged.
   - Goldmark's raw-HTML parsers reject tag names containing `:` (decision (91)), so `<v:*>` tags inside a Markdown run (e.g. `text <v:em tone="red">x</v:em> text`, a mid-paragraph `<v:term ...>...</v:term>`) would come out escaped. Mask `<v:*>` open/close tags (and `<ws:wref>` per `5c86032e`) before the Markdown pass and restore them verbatim afterwards, or claim them with a dedicated inline parser; either way they must reach `ws-view.js` as real elements.
   - Math spans stay literal for wref restore: a `<ws:wref>` token inside `$...$` / `$$...$$` is not turned into a chip (math placeholders are excluded from the text-node restore, like `code`/`pre`).
   - Record `viewMath` on `pageData` / `replyView` when `<ws:view>` contains math nodes or `<v:term formula="...">` TeX so the frame loads KaTeX on demand.
   - Preserve exact compatibility with existing HTML-authored `<ws:view>` blocks (`<p>`, `<ul>`, `<b>`, `<code>`, `<ws:wref>`, `<v:mermaid>`): with no `<v:article>` they pass through untouched; inside `<v:article>`, raw HTML blocks still pass through the Markdown pass as HTML. Masked `<v:*>` open/close tags end a Markdown run (each run between them is parsed separately), so a CommonMark HTML block (types 6/7, which run to the next blank line) never swallows the Markdown after a `<v:*>` boundary. Inside one run, an HTML block followed directly by Markdown (`<div>…</div>` then `- item`) still needs a blank line between them; the convention's authoring example states this, and a Phase 1 test covers both the `<v:*>`-boundary case and the blank-line case.
   - Math: `$...$` / `$$...$$` render as math only inside `<v:article>` (and in `<v:term formula="...">`); elsewhere in a view they stay literal text, as today.
4. **`SplitReplySegments` `<ws:view>` guard (`agents-plugin-tool/internal/wswhiteboard/reply_split.go`):**
   - Track `<ws:view>` open/close boundaries at physical line start (matching `wsViewParser` rules, outside code fences and inline backtick spans) in `splitReplySegments` for both finished and streaming modes so `<ws:split/>` inside `<ws:view>...</ws:view>` (or inside an unclosed streaming `<ws:view>`) never splits the block across chat bubbles.
5. **Update `ws-view` convention (`agents-plugin-tool/internal/wsdoc/conventions/ws-view.md`):**
   - Document the new article primitives (`v:article`, `v:lead`, `v:beat` outside `v:mermaid`, `v:steps`/`v:step`, `v:compare`, `v:em`, `v:term`, `v:deep`, `v:figure`, `v:metric`), inner Markdown & LaTeX support scoped to `<v:article>` (replace the convention's "body formatting simple HTML" guidance with "HTML fragments outside `<v:article>`, Markdown inside it"), tone aliases, and a concise low-token authoring example (following `ai-docs/manuals/skill-authoring.md` and `ai-docs/manuals/shipped-surface-boundary.md`).
   - Update `agents-plugin-tool/internal/wsdoc/ws_view_convention_test.go` to cover the new tags.
   - The convention ships in Phase 1 before Phase 2 renders the new tags. Between the two landings, article markup degrades exactly as the T1 Forward clause describes (unknown tags unwrapped to readable children); that window is accepted.

**Verification Boundary (Phase 1)**
- Run Go unit and route tests remotely on `w5090`:
  `D:/sys_lock.sh remote w5090 run "cd agents-plugin-tool && go test ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/wsdoc/..."`
- Cover:
  - Goldmark inline/block math parsing, Pandoc currency non-false-positives (`$5`, `$100`, `$5 and $10`, `\$x$`, `` `$x$` ``), interaction with CJK emphasis (`$a_1 * b_2$`, `**굵게**$x^2$`), `sanitizeReply` preservation + XSS rejection, and `KaTeXAsset` zero-injection when no math is present.
  - `<ws:view>` inner Markdown rendering (lists, headings, `<v:em>`, `<v:term>`, `<v:deep>`, `<v:kv>`, math, `<ws:wref>`) while keeping `<v:mermaid>` source and `<code>`/`<pre>` literal; `<v:em>` / `<v:term>` sitting mid-paragraph survive as elements (not escaped text); a `<ws:wref>` inside `$...$` stays literal TeX; pretty-printed (indented) HTML inside `<v:article>` does not become a code block; a view without `<v:article>` (including the shipped convention example with indented `<p>` in `<v:node>`, and cards holding literal `*`, `_`, `1. `, `$5`) captures byte-identically to today.
  - `SplitReplySegments` & `SplitReplySegmentsStreaming` preserving `<ws:split/>` inside closed and unclosed `<ws:view>` blocks while still splitting outside them.
  - `TestReadConventionWsView` and `publicAsset` / `localhost_auth_test.go` coverage for `wb-katex-*.js`.

### Result (34df86fd1) - 2026-12-02

- **Landed:**
  - `1513ccaac` — Vendored `katex@0.19.1` (`assets/katex/katex.min.js`, `LICENSE`, `README.md`, zero `.woff2`/CSS) and `assets/math-init.js` (`window.WsMath = { render }`, `output: "mathml"`, `trust: false`, `strict: "ignore"`, `throwOnError: false`). Implemented Goldmark inline (`$...$` with Pandoc currency/whitespace boundaries) and block (`$$...$$`) math in `math.go`, `IsBlock()` update, `KaTeXAsset()` (`wb-katex-<12hex>.js`), `sanitize.go` MathML allowlist, `wref.go` math-span literal preservation, on-demand frame script injection (`render.go`, `panel_diff.go`, `reply_view.go`), dashboard serving/templates/LAN public-asset exemption (`page_history_routes.go`, `page_routes.go`, `access.go`, `pages.go`, `frame_assets.go`, `dashboard.tmpl` exposing `window.wbMath` / `window.wbKatexFile`), and `reply_split.go` `<ws:view>` open/close split guard.
  - `34df86fd1` — Added `viewArticleMarkdown()` (`markdown.go` disabling indented code blocks while accepting 4-space indented prose/HTML inside `<v:article>`), optional `refParser` in `wref.go`, `preprocessView` in `ws_view.go` (byte-identical outside `<v:article>` plus `<v:term formula>` math detection; dedented inner Markdown, inline/block LaTeX, and `<v:*>`/`<ws:wref>` masking inside `<v:article>` while preserving `<v:mermaid>`, `<code>`, `<pre>`, `<script>`, `<style>`, and `<textarea>`), updated `wsdoc/conventions/ws-view.md` and `ws_view_convention_test.go`, and added unit tests in `ws_view_test.go`.
- **Verification:** `go vet` and `go test -short -count=1 ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/wsdoc/...` plus targeted math, view, reply-split, and LAN/public-asset tests passed on `w5090`.
- **Decisions:** Used `katex@0.19.1` (latest published release at vendoring time) and disabled indented code blocks inside `<v:article>` via explicit `CanAcceptIndentedLine() == true` paragraph/HTML block wrappers so pretty-printed authoring renders as prose rather than code blocks.

---

### Phase 2: Layer 1 `.md` Typography, Lazy KaTeX MathML Hydration, Layer 2 `<ws:view>` Article Renderer/CSS/Interactions, 11-Locale `wsi18n`, and Side-by-Side Visual Verification

*Depends on Phase 1 landing.*

**Goals**
1. **Layer 1 Base `.md` Typography (`page-items.css`, `page.css`, `dashboard-conversation.css`):**
   - Fix all five `.md` CSS bottlenecks:
     - Distinct `h1`–`h6` typographic scale, weight, tight line-height (`1.3`–`1.4`), and balanced top/bottom margins (replacing `.md h1..h6 { font-size: inherit; }`).
     - Improved vertical rhythm (`line-height: 1.6`, clean paragraph/list/blockquote/code/table spacing) without disturbing compact contexts (`.wbupdate-panel-body.md`, `.tk .ctext.md`, `.opt .md`).
     - CJK-safe full-width alignment (`max-width: 100%`, zero Latin `ch` prose caps) and `word-break: keep-all; overflow-wrap: break-word;` on `.md` prose (overriding `.msg .bub`'s `overflow-wrap: anywhere` inside `.msg .bub.md` prose while keeping `overflow-wrap: anywhere` for long URLs/code).
     - Calm borderless dark-mode surface ladder and ink contrast (never `#fff` body ink) with full light + dark theme parity.
   - Add MathML display/inline styles (`.ws-math`, `.ws-math-block`, `math`) using system math fonts, subtle recessed surface well for display equations, horizontal scroll on narrow viewports, and zero layout shift.
2. **On-Demand KaTeX `output: "mathml"` Hydration:**
   - Implement `math-init.js` (loaded inside frames when math is present) and lazy dashboard host loader in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js` (parallel to `mermaid(roots)`) plus Companion Messenger bubble hydration (`dashboard-companion-messenger.js`) so `.ws-math:not([data-math-rendered])` triggers a single lazy fetch of `window.wbKatexFile` and renders with `{ output: "mathml", displayMode, throwOnError: false, trust: false, strict: "ignore" }`.
   - Zero script fetch and zero runtime overhead when a page or frame has no `.ws-math` elements.
3. **Layer 2 `<ws:view>` Article Renderer, CSS, & Interactions (`ws-view.js`, `ws-view.css`, plus optional pure TS modules under `agents-plugin-tool/frontend/src/` if extracted per `ai-docs/manuals/frontend-typescript.md`):**
   - Extend `ws-view.js` `compileElement` and allowlist:
     - Preserve `.ws-math` / `data-ws-math` nodes and invoke `WsMath.render(viewEl)` after mounting.
     - Implement `<v:article>`, `<v:lead>`, `<v:beat>` (outside `<v:mermaid>`), `<v:steps>`/`<v:step>`, `<v:em>`, `<v:term>`, `<v:deep>`, `<v:compare>`, `<v:callout>` (article alignment), `<v:figure>`, and `<v:metric>` matching the literal Design Contract above.
     - Implement the `<v:term>` hover-open (`100ms`), hover-bridge close (`200ms`), click-pin, outside-click/Escape dismiss, viewport-clamped floating popover, and `<= 360px` inline micro-card fallback.
     - Implement the sticky global depth-lock bar (`intuition` / `standard` / `deep`) synchronized bidirectionally with every `<v:deep>` rail's open state and counter.
     - Implement the host→frame visible-top relay for height-sized frames (Design Contract §3.2): the host senders sit beside the existing `postDoc(f, { wbDoc: "size" })` / `{ wbDoc: "theme" }` senders (search `wbDoc: "size"` and `wbDoc: "theme"` under `agents-plugin-tool/internal/wsdashboard/assets/`). Cover every host of height-sized frames: board/whiteboard panel frames (`dashboard-frames.js`, `dashboard-board-mount.js`, `dashboard-board-staging.js`, `cards-sheet.js`), dashboard chat reply frames, and Companion Messenger bubbles (`dashboard-companion-messenger.js`). The frame side receives it next to the existing `wbDoc` handlers in `doc-frame.js` / `ws-view.js`.
     - Ensure `<v:term>` optional `tag` and `formula` render strictly inside the popover/inline-card header & body (never inline on the chip).
     - Ensure `.wsv-view` article styles in `ws-view.css` match `ai-docs/assets/mockups/261202/ws-view-orbital-v2/styles.css` metrics in both dark and light themes (colors via host tokens per `(170)=a`), with `max-width: 100%` flush alignment alongside `<v:mermaid>`, `<v:compare>`, `<v:figure>`, and `<v:callout>`, and `prefers-reduced-motion: reduce` support.
4. **11-Locale `wsi18n` Chrome Strings (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add `js.wb.view.*` keys across all 11 locales (`en`, `ko`, `ja`, `zh-Hans`, `zh-Hant`, `de`, `es`, `fr`, `it`, `pt-BR`, `ru`) for sticky depth-lock controls (e.g., `ko`: `핵심만` / `설명 펼치기` / `상세`, lock badges, `{0}/{1}` open count, term pinned pill, close button, hover/pin hint, deep rail trigger label/aria-labels).
   - Because `frameKeyPrefix` is `"js.wb."`, opaque-origin frames receive these translations automatically via `frameI18nFiles[lang]`.
5. **Tests & Side-by-Side Visual Verification:**
   - Extend `wswhiteboard/testdata/ws-view.test.cjs` and `wswhiteboard/testdata/ws-view.browser.cjs` (plus `wswhiteboard/ws_view_browser_test.go` and `wsdashboard/chat_view_browser_test.go`) to test:
     - All new `<ws:view>` article primitives, inner Markdown, `<v:mermaid>` coexistence, and T1 unknown-tag safety.
     - `<v:term>` hover-open, hover-bridge, click-pin, Escape dismiss, and 320px narrow inline-card fallback.
     - Sticky depth-lock 3-way toggle (`intuition`/`standard`/`deep`) + individual `<v:deep>` rail bidirectional sync, plus stickiness under host scroll: in height-sized frames of each host (a whiteboard panel frame, a dashboard chat reply frame, and a 320px Companion Messenger bubble frame), scroll the host page past the article top and assert the bar stays at the frame's visible top (clamped to the article); in a maximized self-scrolling pane assert native sticky holds.
     - Layer 1 `.md` CSS assertions: `h1`–`h6` computed sizes strictly descend; no `ch`-unit `max-width` on `.md` prose; `.msg .bub.md` prose computes `word-break: keep-all`; compact contexts (`.wbupdate-panel-body.md`, `.tk .ctext.md`, `.opt .md`) keep their pre-change heading size and margins.
     - KaTeX `output: "mathml"` rendering in plain Markdown chat bubbles, whiteboard frames, and inside `<ws:view>` `<v:deep>`/`<v:term>`, plus verifying zero KaTeX network request on math-free pages and `trust: false` XSS immunity.
   - If any TypeScript files under `agents-plugin-tool/frontend/src/` are added or modified, run `npm run verify` and `node build.mjs` inside `agents-plugin-tool/frontend/`.
   - Run full Go & browser test suites remotely on `w5090`:
     `D:/sys_lock.sh remote w5090 run "cd agents-plugin-tool && go test ./internal/wsi18n/... ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/wsdoc/..."`
   - The mockup's content lives in `mock-api.js` / `app.js` fixtures, not `<ws:view>` markup. Hand-write a `<ws:view>` transcription of the orbital sample (same beats, terms, deep rails, callouts, math) and commit it as test data (e.g. `wswhiteboard/testdata/ws-view-orbital-article.md`) so every capture renders the same content.
   - **Mandatory side-by-side headless Chrome visual comparison:** Render that orbital article sample through the live `<ws:view>` + Layer 1 `.md` + KaTeX MathML pipeline at `880px` (whiteboard), `480px` (chat), and `320px` (companion), capture screenshots, and compare side-by-side against captures of the approved reference mockup `ai-docs/assets/mockups/261202/ws-view-orbital-v2/index.html` (`9be370eb2`) — verifying CJK line wrapping (zero premature `ch`-width breaks), vertical Gestalt rhythm (`5px`/`13px`/`10px`/`22px`), snug `<v:em>` pills, compact single-line `<v:term>` chips + floating popover + 320px inline card, flush full-width `<v:deep>` rails + sticky depth-lock bar, and crisp MathML equations. The mockup is dark-only: compare dark-theme captures against it, tolerating hue differences from host tokens (`(170)=a`), and check light-theme captures for the same layout, rhythm, and legible contrast.

### Result (7c169056f) - 2026-12-02

- **Landed:**
  - `117f99147` — Upgraded Layer 1 `.md` typography, CJK `keep-all`/full-width rules, and MathML styling (`page-items.css`, `dashboard-conversation.css`, `tracker-views.css`, `dashboard-companion-messenger.css`, `css_collision_test.go`) while preserving compact overrides (`.wbupdate-panel-body.md`, `.tk .ctext.md`, `.opt .md`); added lazy KaTeX hydration in `dashboard-conv-navigation.js` (`math(roots)` across all 10 render hooks) and `dashboard-companion-messenger-md.js` / `dashboard-companion-messenger.js` (DOM-only XSS-safe math + tests in `frontend-companion-messenger.test.js`); added all 14 `js.wb.view.*` chrome keys across all 11 `wsi18n` locale tables with English fallback `VIEW_I18N`/`viewT` in `ws-view.js`.
  - `dfc3dcf9a` — Implemented Layer 2 `<ws:view>` article primitives (`<v:article>`, `<v:lead>`, editorial `<v:beat>`, `<v:steps>`/`<v:step>`, `<v:em>`, `<v:term>`, `<v:deep>`, `<v:compare>`, `<v:figure>`, `<v:metric>`, tone aliases, safe SVG allowlist, hover/bridge/pin/Escape/320px inline-card `<v:term>` interactions, bidirectional sticky depth-lock bar) in `ws-view.js` and `ws-view.css` (dark + light host tokens, container breakpoints, maximized scrollable article support), plus rAF-throttled `{wbDoc: "viewport", top}` sticky relay across `doc-frame.js`, `dashboard-frames.js`, `dashboard-board-mount.js`, `dashboard-board-staging.js`, `dashboard-lifecycle.js`, `cards-sheet.js`, and `dashboard-companion-messenger.js`.
  - `b34ee8476` — Added the orbital article fixture (`wswhiteboard/testdata/ws-view-orbital-article.md`), expanded Node unit tests (`ws-view.test.cjs`), extended whiteboard Chromium tests (`ws_view_browser_test.go`, `ws-view.browser.cjs`), and added real multi-host Chromium acceptance (`chat_view_browser_test.go`, `article-math-hosts.browser.cjs`) verifying zero KaTeX requests on math-free pages, host sticky relay + article-end clamping across board, `#convo`, and 320px Companion Messenger, maximized native sticky, compact `.md` CSS, and MathML/currency/XSS checks; fixed lexical `<v:term>` body extraction (preventing HTML5 `<p>` auto-closing), maximized `.doc-body` `padding-top: 0`, and 320px term-header dot alignment.
  - `7c169056f` — Addressed `code-review-lite` findings and hardened sticky layout geometry: made `extractTermBodies` and `expandSelfClosing` in `ws-view.js` quote-aware (`scanTagEnd` + `stripNamedAttr`) so self-closing `<v:term .../>` and `>`-bearing attributes never swallow following terms/prose or accept spoofed `data-wsv-term-idx`, clamped off-screen frame viewport relays to `Math.ceil(fr.height)` in `dashboard-frames.js` and `dashboard-companion-messenger.js`, switched `updateSticky` to layout offset traversal (`docTop`) + non-maximized `.doc-body:has(.wsv-art-root) { overflow: clip; }`, and added Node + Chromium regressions.
- **Verification (on `w5090` via `parallel-run`):**
  - `go vet ./internal/wsi18n/... ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/wsdoc/...`: PASS
  - `go test -short -count=1 ./internal/wsi18n/... ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/wsdoc/...`: PASS (`wsi18n` 6.05s, `wswhiteboard` 98.46s, `wsdashboard` 53.77s, `wsdoc` 4.34s)
  - `go test -count=1 -v -timeout 8m -run "TestWSView|TestMath|TestSplitReply" ./internal/wswhiteboard/...`: PASS (`84.57s`, `TestWSViewBrowser` 84.21s, `TestWSViewRuntime` 11/11)
  - `go test -count=1 -v -timeout 8m -run "TestChatViewProductionBrowser|TestArticleMathAndStickyHostsBrowser|TestCompanionMessengerPolishBrowser" ./internal/wsdashboard/...`: PASS (`32.42s`, `TestArticleMathAndStickyHostsBrowser` 6.08s)
  - `node --test ./internal/wswhiteboard/testdata/ws-view.test.cjs ./internal/wsdashboard/frontend-companion-messenger.test.js`: PASS (`38/38`)
  - `TestTestwaitRatchet`: PASS (`1.35s`)
  - Side-by-side Chromium visual comparison (`880px`, `480px`, `320px`, interactive open `<v:deep>` + pinned `<v:term>`, 320px inline card, scrolled sticky bar; dark live vs `ai-docs/assets/mockups/261202/ws-view-orbital-v2/index.html` plus light live parity): all pairs verified **match** (host-token dark hue differences tolerated per `(170)=a`).
- **Decisions & Notes:** Kept `companionPhoneMaxTextRunes = 2000` (`agents-plugin-tool/internal/wsdashboard/companion_phone.go:43`) unchanged as an out-of-scope phone storage/input contract; Companion Messenger host acceptance exercises a compact `<2000`-rune multi-beat `<ws:view><v:article>` through real `PhoneSend`, while the full orbital fixture runs across board, `#convo`, and 320px whiteboard tests. `code-review-lite` ran one pass: 1 Important fixed (`7c169056f`), Minor #1 fixed (`7c169056f`), Minor #2 (`math.go` inline `$$x$$` outside Pandoc inline grammar) and Minor #3 (Node vs Chromium SVG sanitizer depth) recorded without altering behavior.


## Resolution (2026-12-02)

Completed Phase 1 and Phase 2 on `impl/develop/dairy-race-study` (`e1147fa5a..7c169056f`): vendored KaTeX MathML rendering (`katex@0.19.1`), Goldmark math, `<v:article>` inner Markdown preprocessing, `<ws:view>` split guard, updated `ws-view` convention, Layer 1 `.md` typography & lazy KaTeX loader, Layer 2 `<ws:view>` article primitives/styles/interactions and multi-host sticky viewport relay, 11-locale `wsi18n` chrome strings, orbital fixture with unit/multi-host Chromium acceptance, side-by-side dark/light visual verification matching `ws-view-orbital-v2`, and `code-review-lite` fix pass.
