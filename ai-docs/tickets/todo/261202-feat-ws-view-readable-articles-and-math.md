---
title: "<ws:view> 가독형 아티클·기본 Markdown 타이포그래피·온디맨드 LaTeX 수식 렌더링"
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
- **CRITICAL CJK measure rule (`9be370eb2` live visual inspection).** **Never use Latin `ch` units** (such as `60ch` or `64ch`) for prose, card, or rail `max-width`. Because CJK glyphs are roughly 2× the width of ASCII `0`, `ch`-based caps create premature mid-panel orphan wraps and jagged right margins against full-width diagrams. Always use `max-width: 100%` (aligning prose, `<v:deep>` rails, callouts, and diagrams flush across 880px whiteboard, 480px chat, and 320px companion widths) or explicit `px`/`rem` limits where a bounded overlay width is required (e.g., floating popover `width: min(370px, calc(100% - 12px))`).
- **Approved `ws-view-orbital-v2` visual & interaction contract (`(150)=a`, `(156)=a`).** Match the exact DOM structure, CSS tokens, typography metrics, Gestalt vertical spacing, and interaction state machine of the approved reference mockup:
  - HTML: `ai-docs/assets/mockups/261202/ws-view-orbital-v2/index.html`
  - CSS: `ai-docs/assets/mockups/261202/ws-view-orbital-v2/styles.css`
  - Controller & fixtures: `ai-docs/assets/mockups/261202/ws-view-orbital-v2/app.js`, `ai-docs/assets/mockups/261202/ws-view-orbital-v2/mock-api.js`
- **On-demand LaTeX math via vendored KaTeX `output: "mathml"` (`(157)=ok`, assumed technical decision).**
  - Vendor a single offline IIFE KaTeX JS bundle (~270 KB, MIT license) under `agents-plugin-tool/internal/wswhiteboard/assets/katex/` with `LICENSE` and `README.md` (mirroring `assets/mermaid/`).
  - Render exclusively with `output: "mathml"`, `trust: false`, `strict: "ignore"`, `throwOnError: false`. Zero `.woff2` font files and zero KaTeX HTML-font CSS are bundled; MathML renders natively in Chromium/Electron/WebKit/Firefox using local system math fonts (`"Cambria Math", "STIX Two Math", Georgia, "Times New Roman", serif`), works completely offline, and requires zero external network requests even inside opaque-origin `srcdoc` iframes.
  - Zero runtime cost on pages/frames without math: emit/load the content-hashed `wb-katex-<12hex>.js` asset on demand only when math nodes are present.
  - Goldmark inline math parser runs at priority `150` (`100 < math < 500`: after `codePathParser` at `100` so backtick code spans always win, and before `NewLinkParser` at `200`, `NewRawHTMLParser` at `400`, and `NewCJKEmphasisParser` at `500` so `_` and `*` inside TeX are never consumed as emphasis). Block math (`$$...$$`) runs after fenced code blocks (`700`) and before blockquotes/paragraphs (`800`/`1000`), e.g. priority `750`.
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
  - *Reopen (reopening on the new binary):* Because stored whiteboard entries and conversation ring records remain plain Markdown + `<ws:view>` source, reopening on the new binary renders full articles and MathML with zero migration and zero data loss.
  - *Backward (old `<ws:view>` diagrams and plain Markdown -> new binary):* Existing `<v:mermaid>`, `<v:node>`, `<v:scene>`, `<v:beat>` (nested inside `<v:mermaid>`), `<v:split>`, `<v:grid>`, `<v:stack>`, `<v:row>`, `<v:tabs>`, `<v:tab>`, `<v:card>`, `<v:callout>`, `<v:badge>`, `<v:kv>`, `<v:trigger>`, `<v:when>`, `<v:popover>`, `<v:drawer>`, and raw HTML inside `<ws:view>` preserve existing behavior without regressions.

## Constraints

### Explicit Out-of-Scope Boundaries
- **No AI writing-style / speaking guidelines ("말하는 방법").** Do **not** edit `lead-workflow-manual.md`, `whiteboard.md`, or lead persona/writing prompts in this ticket. Writing-style guidance is tracked separately after `merge-lead-discuss-into-manual` lands (per `(153)=b`) and owner review.
- **Zero external network calls / zero CDN dependencies.** All KaTeX, CSS, and JS assets must be vendored or generated locally and served by the daemon (including for opaque-origin `srcdoc` frames).
- **Do not break existing `<v:beat>` inside `<v:mermaid>`.** `<v:beat focus="...">` nested inside `<v:mermaid>` remains the Mermaid camera scrollytelling beat; editorial `<v:beat num="..." title="...">` applies only outside `<v:mermaid>`.
- **Do not bloat compact Markdown contexts.** Layer 1 `.md` heading/rhythm upgrades must preserve compact overrides for `.wbupdate-panel-body.md`, `.tk .ctext.md`, and inline `.opt .md` cards.
- **Do not run local Windows `go test`.** Due to AhnLab V3 real-time scanning overhead, run all Go test commands remotely on `w5090` via `D:/sys_lock.sh remote w5090 run "<cmd>"`.

### Applicable Implementation Convention Manuals (`AGENTS.md`)
Read each matching manual before editing files under its paths:
- `agents-plugin-tool/` -> `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`
- `agents-plugin-tool/internal/` -> `ai-docs/manuals/release-compatibility.md`
- `agents-plugin-tool/internal/wsdoc/conventions/` -> `ai-docs/manuals/skill-authoring.md`
- `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/` -> `ai-docs/manuals/dashboard-style.md`
- `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go` -> `ai-docs/manuals/frontend-typescript.md` (if authoring new independent TypeScript frontend modules; do not convert legacy classic `.js` files as a side effect)

### Performance & Security Invariants
- Follow `ai-docs/manuals/performance.md`: zero extra disk I/O per render; cache content-hashed embedded assets in memory (`sync.Once` / `loadAssets()`).
- Follow `ai-docs/manuals/dashboard-style.md`: borderless Material tonal surface ladder, calm dark ink (never pure `#fff`), `color-mix()` washes, `prefers-reduced-motion: reduce`, light + dark theme parity (`:root`, `:root[data-theme="dark"]`, `@media (prefers-color-scheme: dark)`), and `overflow: clip` (never bare `overflow: hidden`) on rounded ancestors of `position: sticky` bars.
- KaTeX must always run with `trust: false` and `output: "mathml"`. Sanitizer (`sanitize.go`) and `ws-view.js` must reject `<script>`, `<iframe>`, `on*` handlers, unsafe URL schemes, and spoofed attributes across both plain Markdown and `<ws:view>` inner Markdown.
- All new UI chrome strings must be added to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`en`, `ko`, `ja`, `zh-Hans`, `zh-Hant`, `de`, `es`, `fr`, `it`, `pt-BR`, `ru`) under `js.wb.*` (so `frameKeyPrefix = "js.wb."` delivers them automatically to opaque-origin frames via `frameI18nFiles[lang]`), passing `wsi18n/keys_test.go`.

## Design Contract (Literal Reference from `ws-view-orbital-v2`, `9be370eb2`)

The implementing worker must realize the following literal contract without inventing ad-hoc metrics or deviating from `ai-docs/assets/mockups/261202/ws-view-orbital-v2/`:

### 1. `<ws:view>` Article Primitives & Tag API

| Tag | Attributes | Rendered Role & Behavior |
|---|---|---|
| `<v:article>` | `title`, `subtitle`, `eyebrow`, `depth-lock` (`"true"`/`"false"`, auto-enabled if `>= 1` `<v:deep>` exists unless `"false"`) | Editorial root (`.wsv-art-root`), optional header (`.wsv-art-header`: eyebrow, H1 `22px/1.32` `fw:800`, subtitle `14px/1.6`), sticky global depth-lock bar (`.wsv-depth-sticky`), and vertical beat stack (`.wsv-beats-stack`). |
| `<v:lead>` | — | Concept thesis line (`.wsv-beat-lead`: `14.8px`, `fw:600`, `line-height: 1.6`, primary ink), grouped tightly (`5px` gap) with adjacent bullet list inside `.wsv-beat-block`. |
| `<v:beat>` *(outside `<v:mermaid>`)* | `num`, `title`, `id` | Numbered scannable section (`.wsv-beat-section`, `gap: 10px`) with `.wsv-beat-head` (`.wsv-beat-num` mono badge + `.wsv-beat-title` `16px/1.36` `fw:750`) and `.wsv-beat-prose-box` (`gap: 13px`). *(Inside `<v:mermaid>`, `<v:beat focus="...">` retains existing diagram scrollytelling behavior.)* |
| `<v:steps>` / `<v:step>` | `num` (auto-numbered `01`, `02`, ... if omitted), `title`, `tone` | Ordered editorial step sequence sharing `.wsv-beats-stack` / `.wsv-beat-section` visual cadence for procedural explanations. |
| `<v:em>` | `tone`: `red`, `blue`, `amber`, `green`, `purple` (aliases: `danger`→`red`, `accent`→`blue`, `ok`→`green`, `warn`→`amber`) | Snug semantic inline emphasis (`.wsv-em.wsv-em-<tone>`): `display: inline; padding: 1px 5px; border-radius: 5px; font-weight: 700; box-decoration-break: clone;`. |
| `<v:term>` | `label` (inline chip text), `tone`, `title` (popover heading; defaults to `label`), `tag` (optional pill shown ONLY inside popover header, NEVER inline), `formula` (optional TeX/code block rendered inside popover) | Compact inline knowledge chip button (`.wsv-term-chip`: 5.5px tonal dot + label text ONLY, `padding: 1px 7px`, `border-radius: 6px`, dotted tonal bottom rule, `font-size: 0.87em; font-weight: 650; line-height: 1.4`). Body holds definition Markdown/HTML (and optional inline SVG/diagram). Never renders `tag` or `formula` inline so chips never become wrap bricks. |
| `<v:deep>` | `summary`, `badge`, `tone`, `open` (presence flag for initial open state) | Indented collapsible rigor rail (`.wsv-deep-rail`): `max-width: 100%; margin-left: 8px; padding-left: 11px; border-left: 2.5px solid ...`, full-width trigger button (caret + summary + optional mono badge), CSS Grid `grid-template-rows: 0fr -> 1fr` (`200ms cubic-bezier(0.2, 0, 0, 1)`) animated body for equations, concise notes, and `<v:kv>` rows. |
| `<v:compare>` | `cols` (default `"1:1"`) | Responsive 2-column contrast grid (`.wsv-compare-grid`: `repeat(2, minmax(0, 1fr))`, `gap: 12px`; collapses to 1 column at `@container wsv (max-width: 560px)`) housing `<v:card>` items. |
| `<v:callout>` | `title`, `tone` (default `blue`) | Full-width (`max-width: 100%`) accent-bar takeaway card (`3px` left accent bar, `0 9px 9px 0` radius, `padding: 11px 14px`, `line-height: 1.68` inside articles) with full inner Markdown support. |
| `<v:figure>` | `title`, `caption`, `tone` | Borderless tonal figure container (`.wsv-figure`: `border-radius: 12px`, `padding: 13px 14px 12px`, recessed surface + specular bevel, optional header/caption) wrapping diagrams, SVGs, or images at `max-width: 100%`. |
| `<v:metric>` | `label`, `value`, `unit`, `delta`, `tone` | Tabular-nums quantitative metric tile (`.wsv-metric`, `font-variant-numeric: tabular-nums`) usable standalone or inside `<v:grid>` / `<v:row>`. |

### 2. Typography, Gestalt Vertical Spacing, & Color Tokens

```css
/* Exact Gestalt rhythm & typography metrics from ws-view-orbital-v2/styles.css */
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

Dark-mode tonal inks and accents map onto `ws-view.css` variables (with matching light-mode counterparts):
- Dark body ink: calm off-white (`#d9dde7` / `#e6e8ee` via `--wb-fg`, never pure `#fff`); muted ink `#9aa2b2` / `#767f91`.
- Tonal accents: blue (`--wsv-blue` / `#5b9bf0`), green (`--wsv-green` / `#5cc46a`), amber (`--wsv-amber` / `#e0a84a`), purple (`--wsv-purple` / `#a57bf0`), red (`--wsv-red` / `#f0797e`).
- `<v:em>` dark tint/ink pairs: red `18%` / `#ff9da2`, blue `17%` / `#9dc5ff`, green `16%` / `#8ee09a`, amber `17%` / `#f3c87b`, purple `18%` / `#cfb7ff` (and high-contrast light-mode pairs derived from `--wsv-*` + `var(--wb-fg)`).

### 3. Interaction State Machine

1. **`<v:term>` Floating Hover/Pin Popover & Narrow Fallback:**
   - Constants: `HOVER_OPEN_MS = 100`, `HOVER_CLOSE_MS = 200`, narrow breakpoint `containerWidth <= 360`.
   - Wide (`> 360px`): hovering a `.wsv-term-chip` opens a shared frosted-glass `.wsv-term-popover` (`role="dialog"`) after `100ms`, positioned centered beneath the chip, clamped horizontally within `[4px, hostW - popW - 4px]` (`popW = min(370, max(240, hostW - 16))`), flipping above the chip if it would clip the bottom edge. Moving the pointer from chip to popover cancels the `200ms` close timer (hover-bridge). Clicking a chip pins the popover (`data-pinned="true"`, shows localized "Pinned" pill and Esc hint); clicking the same pinned chip, clicking Close, clicking outside, or pressing `Escape` dismisses it. Keyboard focus + Enter/Space toggles pinned open.
   - Narrow (`<= 360px`, e.g., 320px Companion Messenger): hover open/close is disabled; clicking/tapping a chip inserts/toggles an in-flow `.wsv-term-inline-card` directly under the host `<li>` or block parent (single-column grid).
2. **Sticky Global Depth Lock & `<v:deep>` Synchronization:**
   - Modes: `intuition` ("핵심만" — collapse all `<v:deep>` rails, dim closed rails to `opacity: 0.62` lifting to `1` on hover), `standard` ("설명 펼치기" — selective/individual toggle; if all closed or all open when clicked, opens the first rail or default-open rails), `deep` ("상세" — expand all `<v:deep>` rails).
   - Sticky bar (`.wsv-depth-sticky`, `position: sticky; top: 0; z-index: 35`) displays the lock status badge (`data-locked="collapsed|free|expanded"`), tabular-nums open counter (`openCount/total`), and 3-way segmented control. Toggling an individual `<v:deep>` rail updates the counter and automatically synchronizes the mode (`0` open → `intuition`, all open → `deep`, partial → `standard`).
   - All chrome strings (3 depth buttons, lock badges, counter format, term pinned badge, close label, hover/pin hint, default deep trigger prefix) use `wsT("js.wb.view.*")` with English fallback.

## Prior Art

- Vendored offline IIFE asset + content-hash serving + opaque-origin `publicAsset` exemption: `MermaidAsset()` in `agents-plugin-tool/internal/wswhiteboard/markdown.go`, `serveMermaid` in `agents-plugin-tool/internal/wsdashboard/page_history_routes.go`, `publicAsset` in `agents-plugin-tool/internal/wsdashboard/access.go`, and lazy host loader in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js`.
- CJK-aware Goldmark inline parser priority registration: `NewCJKEmphasisParser()` in `agents-plugin-tool/internal/wswhiteboard/cjk_emphasis.go` and `inlineParsers()` in `agents-plugin-tool/internal/wswhiteboard/markdown.go`.
- `<ws:view>` block capture, reference resolution, and sandboxed frame assembly: `ws_view.go`, `reply_view.go`, `render.go`, `assets/ws-view.js`, `assets/ws-view.css`.
- Frame-scoped i18n subsets: `frameKeyPrefix = "js.wb."` and `frameI18nFiles` in `agents-plugin-tool/internal/wswhiteboard/render.go` + `agents-plugin-tool/internal/wsi18n/keys_test.go`.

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
   - Vendor `katex.min.js` (single-file IIFE build, zero `.woff2` fonts), `LICENSE`, and `README.md` under `agents-plugin-tool/internal/wswhiteboard/assets/katex/`.
   - Expose `KaTeXAsset() (name string, data []byte)` (content-hashed `wb-katex-<12hex>.js`) and `math-init.js` (mirroring `MermaidAsset()` + `mermaid-init.js`).
   - Serve `KaTeXAsset()` in `agents-plugin-tool/internal/wsdashboard/page_routes.go` and exempt it in `agents-plugin-tool/internal/wsdashboard/access.go` (`publicAsset`) so opaque-origin `srcdoc` frames load it without cookies.
   - Thread `hasMath` / `viewMath` through `pageData`, `Regions`, `TopicUnit`, `framedDoc`, `replyView`, and `frameDocument` (`render.go`, `reply_view.go`) so frames inject `<script src="<KaTeXFile>"></script><script><mathInit></script>` **only** when math is present, and expose `window.wbKatexFile` on the dashboard host page (`pages.go`, `frame_assets.go`, `dashboard.tmpl`).
3. **`<ws:view>` inner Markdown preprocessing (`ws_view.go`):**
   - Extend `resolveViewReferences` (or add a companion `<ws:view>` preprocessor) to render inner Markdown runs (headings, lists, paragraphs, bold/code, inline/block LaTeX math, `<ws:wref>`) inside article and content tags (`<v:article>`, `<v:beat>` outside `<v:mermaid>`, `<v:steps>`, `<v:step>`, `<v:lead>`, `<v:compare>`, `<v:card>`, `<v:callout>`, `<v:deep>`, `<v:term>`, `<v:figure>`, `<v:node>`, `<v:drawer>`, `<v:popover>`, `<v:tab>`) while strictly preserving literal content inside `<v:mermaid>` diagram source, `<code>`, `<pre>`, `<script>`, `<style>`, and `<textarea>`, and preserving all `<v:*>` tags and attributes intact for `ws-view.js`.
   - Record `viewMath` on `pageData` / `replyView` when `<ws:view>` contains math nodes or `<v:term formula="...">` TeX so the frame loads KaTeX on demand.
   - Preserve exact compatibility with existing HTML-authored `<ws:view>` blocks (`<p>`, `<ul>`, `<b>`, `<code>`, `<ws:wref>`, `<v:mermaid>`).
4. **`SplitReplySegments` `<ws:view>` guard (`agents-plugin-tool/internal/wswhiteboard/reply_split.go`):**
   - Track `<ws:view>` open/close boundaries at physical line start (matching `wsViewParser` rules, outside code fences and inline backtick spans) in `splitReplySegments` for both finished and streaming modes so `<ws:split/>` inside `<ws:view>...</ws:view>` (or inside an unclosed streaming `<ws:view>`) never splits the block across chat bubbles.
5. **Update `ws-view` convention (`agents-plugin-tool/internal/wsdoc/conventions/ws-view.md`):**
   - Document the new article primitives (`v:article`, `v:lead`, `v:beat` outside `v:mermaid`, `v:steps`/`v:step`, `v:compare`, `v:em`, `v:term`, `v:deep`, `v:figure`, `v:metric`), inner Markdown & LaTeX support, tone aliases, and a concise low-token authoring example (following `ai-docs/manuals/skill-authoring.md` and `ai-docs/manuals/shipped-surface-boundary.md`).
   - Update `agents-plugin-tool/internal/wsdoc/ws_view_convention_test.go` to cover the new tags.

**Verification Boundary (Phase 1)**
- Run Go unit and route tests remotely on `w5090`:
  `D:/sys_lock.sh remote w5090 run "cd agents-plugin-tool && go test ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/wsdoc/..."`
- Cover:
  - Goldmark inline/block math parsing, Pandoc currency non-false-positives (`$5`, `$100`, `$5 and $10`, `\$x$`, `` `$x$` ``), interaction with CJK emphasis (`$a_1 * b_2$`, `**굵게**$x^2$`), `sanitizeReply` preservation + XSS rejection, and `KaTeXAsset` zero-injection when no math is present.
  - `<ws:view>` inner Markdown rendering (lists, headings, `<v:em>`, `<v:term>`, `<v:deep>`, `<v:kv>`, math, `<ws:wref>`) while keeping `<v:mermaid>` source and `<code>`/`<pre>` literal.
  - `SplitReplySegments` & `SplitReplySegmentsStreaming` preserving `<ws:split/>` inside closed and unclosed `<ws:view>` blocks while still splitting outside them.
  - `TestReadConventionWsView` and `publicAsset` / `localhost_auth_test.go` coverage for `wb-katex-*.js`.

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
     - Ensure `<v:term>` optional `tag` and `formula` render strictly inside the popover/inline-card header & body (never inline on the chip).
     - Ensure `.wsv-view` article styles in `ws-view.css` match `ai-docs/assets/mockups/261202/ws-view-orbital-v2/styles.css` in both dark and light themes, with `max-width: 100%` flush alignment alongside `<v:mermaid>`, `<v:compare>`, `<v:figure>`, and `<v:callout>`, and `prefers-reduced-motion: reduce` support.
4. **11-Locale `wsi18n` Chrome Strings (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add `js.wb.view.*` keys across all 11 locales (`en`, `ko`, `ja`, `zh-Hans`, `zh-Hant`, `de`, `es`, `fr`, `it`, `pt-BR`, `ru`) for sticky depth-lock controls (e.g., `ko`: `핵심만` / `설명 펼치기` / `상세`, lock badges, `{0}/{1}` open count, term pinned pill, close button, hover/pin hint, deep rail trigger label/aria-labels).
   - Because `frameKeyPrefix` is `"js.wb."`, opaque-origin frames receive these translations automatically via `frameI18nFiles[lang]`.
5. **Tests & Side-by-Side Visual Verification:**
   - Extend `wswhiteboard/testdata/ws-view.test.cjs` and `wswhiteboard/testdata/ws-view.browser.cjs` (plus `wswhiteboard/ws_view_browser_test.go` and `wsdashboard/chat_view_browser_test.go`) to test:
     - All new `<ws:view>` article primitives, inner Markdown, `<v:mermaid>` coexistence, and T1 unknown-tag safety.
     - `<v:term>` hover-open, hover-bridge, click-pin, Escape dismiss, and 320px narrow inline-card fallback.
     - Sticky depth-lock 3-way toggle (`intuition`/`standard`/`deep`) + individual `<v:deep>` rail bidirectional sync.
     - KaTeX `output: "mathml"` rendering in plain Markdown chat bubbles, whiteboard frames, and inside `<ws:view>` `<v:deep>`/`<v:term>`, plus verifying zero KaTeX network request on math-free pages and `trust: false` XSS immunity.
   - If any TypeScript files under `agents-plugin-tool/frontend/src/` are added or modified, run `npm run verify` and `node build.mjs` inside `agents-plugin-tool/frontend/`.
   - Run full Go & browser test suites remotely on `w5090`:
     `D:/sys_lock.sh remote w5090 run "cd agents-plugin-tool && go test ./internal/wsi18n/... ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/wsdoc/..."`
   - **Mandatory side-by-side headless Chrome visual comparison:** Render the orbital article sample through the live `<ws:view>` + Layer 1 `.md` + KaTeX MathML pipeline at `880px` (whiteboard), `480px` (chat), and `320px` (companion), capture screenshots, and compare side-by-side against captures of the approved reference mockup `ai-docs/assets/mockups/261202/ws-view-orbital-v2/index.html` (`9be370eb2`) — verifying CJK line wrapping (zero premature `ch`-width breaks), vertical Gestalt rhythm (`5px`/`13px`/`10px`/`22px`), snug `<v:em>` pills, compact single-line `<v:term>` chips + floating popover + 320px inline card, flush full-width `<v:deep>` rails + sticky depth-lock bar, and crisp MathML equations in both dark and light themes.
