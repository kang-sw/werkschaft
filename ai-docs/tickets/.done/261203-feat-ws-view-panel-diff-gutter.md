---
title: "ws:view 패널 업데이트 시 마운트 앵커 수정 및 블록 단위 diff 거터 반영"
related:
  261201-feat-ws-whiteboard-view-dsl: "defines the <ws:view> inert payload capture, sandboxed framedDoc, and ws-view.js allowlist preserved by this ticket"
  261202-feat-ws-view-readable-articles-and-math: "adds <v:article>, <v:beat>, <v:step>, <v:deep>, and inner Markdown rendering inside <ws:view>"
  261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup: "concurrent ready/ work editing ws-view.js/ws-view.css (embeds 3-tier flowchart cards and removes .wsv-depth-sticky)"
  261203-refactor-ws-view-js-modular-ts-bundle: "deferred post-v0.55-canary TS modularization of ws-view.js; coordinate to keep edits modular and preserve 0fef972e0 fullscreen behavior"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 668f325bafe84c5b
sage-review-design-reviewed: 668f325bafe84c5b
completed: 2026-12-04
---

# Fix `<ws:view>` Mount Anchoring and Add Sub-Block Diff Gutters

## Background

Whiteboard panel diff gutters compare the latest panel entry against its immediate prior version (`diffPanel(old, cur)` in `agents-plugin-tool/internal/wswhiteboard/panel_diff.go:25-50`, invoked from `streamView` in `stream_view.go:265-268`). For plain Markdown panels, Go extracts leaf blocks via `bodyUnits` (`changes.go:48-70`), aligns them with `pairBlocks` (`changes.go:165-207`) and `pairGap` (`changes.go:255-318`, `pairThreshold = 0.3` at `changes.go:211`), computes word diffs via `diffWords` (`panel_diff.go:61-116,217-219`), emits `<!--wbpdg:N-->` markers (`changes.go:361-371`) and `<!--wbpdg-data:{json}-->` (`panel_diff.go:231-234`), and `assets/panel-diff.js` marks `comment.nextElementSibling` (`:202-216`), inserts `.pdg-gone` deletions (`:217-234`), and lays out `button.pdg-hit.*` inside `.pdg-layer` (`:159-189`) using `getBoundingClientRect()` (`:167`).

When a panel uses `<ws:view>`, panel diff gutters currently fail in two distinct ways:

1. **Bug 1 — Zero-rect mount anchoring:** `wsViewBlock` (`ws_view.go:27-42`) renders an inert `<script type="text/ws-view" data-wsv-escape="...">` (`ws_view.go:95-107`). In `frameDocument` (`reply_view.go:28-57`), `frameJSFile` (which bundles `panel-diff.js` at `render.go:213`) loads at `reply_view.go:45` *before* `viewJSFile` (`ws-view.js`) loads at `reply_view.go:52-53`. Consequently, `panel-diff.js` binds `item.block` and `pdg-b pdg-mod|pdg-new` onto the `display:none` `<script>` element (`panel-diff.js:203-216`). When `ws-view.js` later inserts `<div class="wsv-mount">` as `source.nextSibling` (`ws-view.js:3292-3298`), `panel-diff.js` `layout()` continues measuring the zero-rect `<script>` (`top: 0, height: 0`), misplacing `button.pdg-hit` at a clamped `12px` stub and never applying compare-mode highlighting to `div.wsv-mount`. No `<ws:view>` panel-diff regression test exists in `panel_diff_test.go` or `testdata/panel-diff.browser.cjs`.
2. **Gap 2 — Whole-view single-block granularity:** `unitKey` treats an entire `wsViewBlock` as a single whitespace-normalized raw-source leaf (`changes.go:116`). Editing one `<v:beat>`, `<v:step>`, `<v:card>`, `<v:callout>`, `<v:deep>`, `<v:mermaid>`, or paragraph inside `<v:article>` marks the whole `<ws:view>` as a single `~1` modified block instead of pointing the reader to the changed units. Because `ws-view.js` strips unrecognized author-supplied `data-*` attributes, with explicit exceptions for validated math and reference-chip metadata (`agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js#L1898-L1933`) and unwraps unknown tags to `DocumentFragment` (`ws-view.js:1892-1896`), sub-block diff metadata cannot be injected into author markup without weakening the sanitizer; it must travel on the server-authored `<script type="text/ws-view">` element (e.g., `data-wsv-diff`) keyed by stable structural identity and be applied onto mounted DOM nodes during `ws-view.js` mount.

## Decisions

- **Combined two-phase Track A ticket (`(69)=a`).** Implement both Phase 1 (mount-anchoring bug fix + browser regression tests) and Phase 2 (sub-block internal diff gutters inside `<ws:view>` panels) in a single sequential two-phase ticket.
  - *Rejected alternatives:* Fixing only mount anchoring leaves multi-section `<ws:view>` panels highlighting the entire panel on a one-line edit; splitting into two separate tickets adds unnecessary handoff overhead for tightly coupled diff-gutter behavior.
- **Server-authored `data-wsv-diff` transport with stable structural identity.** Go computes sub-block diffs for paired `<ws:view>` blocks using the shared `pairBlocks`/`diffWords` machinery and emits JSON metadata in a server-generated `data-wsv-diff` attribute on `<script type="text/ws-view">`, leaving the `<script>` text body byte-clean (preserving `TestWSViewDiffSnapshot` and `capturedView`). `ws-view.js` reads `data-wsv-diff` at mount time and maps entries onto compiled nodes using deterministic structural locators derived from the preprocessed `<ws:view>` tree (such as `id`/`num`/title/typed structural path), never raw post-compile DOM child indices (which shift when `ws-view.js` wraps prose in `.wsv-beat-prose-box`, pairs `<v:lead>+<ul>` in `.wsv-beat-block`, or injects synthetic view chrome).
  - *Rejected alternatives:* Injecting `<!--wbpdg:N-->` comments or `data-*` attributes inside authored `<ws:view>` content (violates pure capture and weakens `ws-view.js`'s attribute allowlist); shipping raw prior `<ws:view>` source to the client and diffing in JavaScript (duplicates matching logic and bloats frame payloads).
- **Track A `ws-view.js` landing timing & coordination (`(71)` `[announced]`).** Owner `(59)=a` (`19398196`, `261203-refactor-ws-view-js-modular-ts-bundle`) deferred the TypeScript modularization refactor of `ws-view.js` past the v0.55 canary to avoid untested structural bundling churn; it does not block Track A bug fixes or scoped feature work on `ws-view.js` (consistent with `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup` in `ready/` and owner `(69)=a` authorizing this Track A ticket). Keep `ws-view.js` edits cleanly isolated and preserve `0fef972e0` fullscreen/zoom behavior, and do not depend on `.wsv-depth-sticky` (retired by `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup` under `(08)=a`).
  - *Rejected alternative:* Deferring this Track A mount-anchoring fix and sub-block diff gutter until after `261203-refactor-ws-view-js-modular-ts-bundle` (contradicts owner `(69)=a` and leaves `<ws:view>` diff gutters broken through the canary).
- **Unified gutter layout via `panel-diff.js` `.pdg-layer`.** Both Phase 1 whole-view anchors and Phase 2 sub-block marks register into `panel-diff.js`'s existing `.pdg-layer` and `ResizeObserver` so all gutter bars align on the same vertical guide (`gx`), respect compare mode (`data-pdg-compare="true"` / `.pdg-diffview`), and recompute cleanly on resize, theme/details toggle, and async `<ws:view>` render completion (such as Mermaid or KaTeX sizing).
  - *Rejected alternative:* Building a second independent gutter layer inside `ws-view.js` (risks guide misalignment, duplicate resize observers, and inconsistent compare-mode styling).
- **Hierarchical non-overlapping sub-block granularity & mixed-edit residue fallback (`(72)` `[technical]`).** When two `<ws:view>` blocks are paired as modified:
  - Transparent layout wrappers (`<ws:view>`, `<v:article>`, `<v:steps>`, `<v:split>`, `<v:grid>`, `<v:stack>`, `<v:row>`, `<v:compare>`, `<v:tabs>`, `<v:tab>`, `<v:when>`, `<v:drawer>`) traverse to their structural children.
  - Atomic structural blocks (`<v:card>`, `<v:callout>`, `<v:deep>`, `<v:mermaid>`, `<v:figure>`, `<v:metric>`, `<v:kv>`, `<v:lead>` anywhere including outside `<v:beat>`, `<v:article>` header attributes mapped to `.wsv-art-header`, and any direct non-wrapper safe-HTML leaf block such as `<p>`, `<div>`, `<ul>`/`<li>`, `<pre>`, `<table>`, `<h1>..<h6>`, `<blockquote>`) diff as self-contained units without recursing into inner SVG or internal sub-elements.
  - Editorial sections (`<v:beat>` outside `<v:mermaid>`, and `<v:step>`) match across versions by stable identity (`id` > `num` > `title` > normalized content similarity): an added section marks the whole `.wsv-beat-section` / `.wsv-step` as `new` (`+1`); a removed section emits one `del` (`−1`); an unchanged section emits no marks; a paired modified section diffs its inner units (`<v:lead>`, rendered Markdown leaf blocks, `<v:card>`, `<v:callout>`, `<v:deep>`, `<v:mermaid>`, `<v:figure>`, `<v:metric>`, `<v:kv>`, and header text changes on `.wsv-beat-head`) so editing one paragraph or card inside a beat does not double-mark the enclosing beat or an unchanged sibling diagram.
  - **Residue fallback (pure and mixed edits):** Track a normalized wrapper-residue signature for each transparent wrapper's own attributes (such as `<v:tabs>`/`<v:tab label/value>`, `<v:split cols>`, `<v:grid cols>`, `<v:when expr>`, `<v:drawer title/when>`, `<v:steps>`, `<v:stack>`, `<v:row>`, `<v:compare>`, `<v:article>`, `<ws:view>` root attributes) plus any unwrapped unknown-tag text/markup that produces no single compiled element (`ws-view.js:1892-1896`). Whenever wrapper or unwrapped residue differs between old and current — **even when recognized sub-block edits are also present in the same view** — emit an additional `mod` mark anchored to that wrapper's compiled header or root element where one exists (`.wsv-tabs` tablist bar for `<v:tabs>`/`<v:tab>` label changes, `.wsv-drawer-title`/`.wsv-drawer` for `<v:drawer>`, `.wsv-split`, `.wsv-grid`, `.wsv-when`, `.wsv-steps`, `.wsv-stack`, `.wsv-row`, `.wsv-compare-grid`, `.wsv-art-root`, falling back to `div.wsv-mount` for root/unwrapped residue) and count it in `.pdg-chip`, so non-whitespace edits are never silently dropped in pure or mixed-edit views (preferring a wrapper's head row when available, while accepting intentional overlap on headerless layout wrappers as a deliberate tradeoff against silently dropping edits).
  - *Rejected alternatives:* Triggering fallback only when zero sub-edits are found (silently drops wrapper/outside edits whenever a recognized unit also changed); flat double-emission of both `<v:beat>` and its children (produces overlapping gutter bars and inflated `~N` chip counts); treating `<v:beat>` as permanently opaque (would mark an entire multi-block beat including an unchanged 540px `<v:mermaid>` canvas when only one paragraph changes).
- **Hidden-container gutter handling & state re-layout (`(73)` `[technical]`).** When a marked unit lives inside a currently hidden transparent container (an inactive `.wsv-tab-panel[hidden]`, a false `.wsv-when[hidden]`, or a closed `.wsv-drawer[data-ws-open="false"]`), its target element has a zero bounding rect (`!r.width && !r.height`) and must never draw a clamped `12px` stub at `top: 0`:
  - During `panel-diff.js` `layout()`, if an item's target element is hidden/zero-rect, redirect its `button.pdg-hit` geometry to the nearest visible enclosing interactive container (`.wsv-tabs-wrap` for an inactive tab panel, or `.wsv-drawer` when closed) if that container has non-zero geometry; otherwise hide the `hit` button (`hit.hidden = true`, e.g., for a false standalone `<v:when>` with no visible shell).
  - Invoke `panel-diff.js` relayout from `ws-view.js` `sync()` whenever tab selection, `<v:when>` expressions, or `<v:drawer>` open state change, snapping each mark between its visible fallback container/hidden state and its exact child rect as soon as the container becomes visible.
  - For side-by-side layouts (`<v:split>` / `<v:grid>`), concurrent changed siblings project onto the shared vertical guide `gx` and are disambiguated visually by their individual compare-mode `.pdg-b` tints.
  - *Rejected alternative:* Leaving zero-rect children unguarded in `layout()` (produces misplaced `12px` gutter stubs at `top: 0`, repeating Bug 1 inside interactive containers).
- **Removed sub-block snapshot format (`(74)` `[announced]`, preserving `261201-feat-ws-whiteboard-view-dsl` decision `(87)`).**
  - Removed structural `<v:*>` sub-blocks (`<v:beat>`, `<v:step>`, `<v:card>`, `<v:callout>`, `<v:deep>`, `<v:mermaid>`, `<v:figure>`, `<v:metric>`, `<v:kv>`) emit HTML-escaped source text inside `<pre>...</pre>` for `.pdg-gone` (matching `panelSnapshot` at `panel_diff.go:134-136`) and are never compiled into live interactive `<ws:view>` widgets on the client.
  - Removed Markdown leaf blocks inside `<v:article>` / `<v:beat>` / `<v:step>` (paragraphs, headings, list items, code blocks, tables, blockquotes, and `<v:lead>` prose) emit server-sanitized HTML via `panelSnapshot` (`sanitizeReply`, stripping `<script>`, `<style>`, `on*`, and unsafe URLs).
  - *Rejected alternative:* Live-compiling deleted `<v:*>` blocks inside `.pdg-gone` (reverses `261201-feat-ws-whiteboard-view-dsl` decision `(87)` and risks duplicate IDs or active listeners inside deleted markup).
- **Compatibility Tier: `T0` (transparent, patch-safe).**
  - *Cross-version / storage / protocol surface:* None of `.board.sqlite`, conversation rings, MCP tools, or `/mcp` hello change; `panelDiff` is a render-only projection over immutable `Entry.Text` versions (`stream_view.go:265-267`, `panel_diff.go:17-18`).
  - *Embedded assets & DOM:* Server HTML and frame assets (`frameJSFile`, `viewJSFile`, `frameCSSFile`, `viewCSSFile`) ship together in the same binary (`render.go:247-252`). Even an older DOM consumer inspecting `<script type="text/ws-view" data-wsv-escape="..." data-wsv-diff="...">` ignores the additive `data-wsv-diff` attribute (`ws-view.js:3292-3298`, `ws_view_test.go:12-44`) and renders the view normally.

## Constraints

### Explicit Out-of-Scope Boundaries
- **`<v:mermaid>` internal SVG/node-level diff is out of scope.** Diff `<v:mermaid>` as a single block unit (`.wsv-canvas-shell`), including its `<v:node>`/`<v:scene>`/`<v:beat>` diagram definitions as part of the mermaid unit's key.
- **Indirect `<ws:wref>` title-resolution changes are out of scope.** When the whitespace-normalized raw `<ws:view>` block key is unchanged (`agents-plugin-tool/internal/wswhiteboard/changes.go#L77-L122`, `agents-plugin-tool/internal/wswhiteboard/panel_diff.go#L25-L38`), panel diff does not synthesize diffs from resolved target title drift.
- **Preserve sandbox and sanitization invariants.** Keep `frameSandbox` (`allow-scripts allow-popups allow-popups-to-escape-sandbox`, never `allow-same-origin`), keep `ws-view.js`'s `DANGEROUS_TAGS` / `SAFE_TAGS` / attribute allowlist (`ws-view.js:1898-1933`) intact, never accept author-supplied `data-wsv-diff` inside `<ws:view>` body content, and ensure all removed/previous snapshots rendered into `.pdg-gone` are server-sanitized (never injecting active `<script>` or `on*` handlers).
- **Preserve pure `<ws:view>` capture.** Never inject `<!--wbpdg:...-->` comments inside `<script type="text/ws-view">` text content (`TestWSViewDiffSnapshot` in `ws_view_test.go:130-150`).
- **Keep diffing cosmetic and bounded.** Respect `maxDiffCells` (`changes.go:34`), never fail panel rendering on malformed `<ws:view>` markup, and add zero extra disk I/O per render (`ai-docs/manuals/performance.md`).

### Applicable Implementation Convention Manuals (`AGENTS.md`)
Read each matching manual before editing files under its paths:
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

### Styling & Test Discipline
- Follow `ai-docs/manuals/dashboard-style.md` for compare-mode highlighting in `assets/page-panel-diff.css` / `assets/ws-view.css`: support both light and dark themes using existing `--pdg-new`/`--pdg-mod`/`--pdg-del` tokens and `color-mix()` washes; ensure `.pdg-b` compare tints remain visible on surface-filled `<ws:view>` blocks (`.wsv-card`, `.wsv-callout`, `.wsv-deep-rail`, `.wsv-canvas-shell`) without colliding with `.wsv-art-root .wsv-card-body > ul > li::before` (`ws-view.css:2009-2010`) or breaking `.wsv-mount` flex sizing under `[data-wb-max]` (`ws-view.css:2335-2340`).
- Follow `ai-docs/manuals/testing.md`: use event-driven / condition-based waits in `testdata/panel-diff.browser.cjs` rather than brittle fixed timeouts.

## Prior Decisions

- c2e4bcf9 (2026-11-16, commit): "Reuse the topic-body block matcher with retained old ranges rather than introduce different panel pairing rules." — bearing: supports
- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, Decisions `(87)`): "panel-diff snapshots keep today's display of the source text and never receive ws-view assets... a change mark placed at a <ws:view> block lands outside the inert container, never inside it." — bearing: constrains (preserved by `(74)`: removed `<v:*>` sub-blocks keep escaped `<pre>` source text, and `<!--wbpdg:...-->` never enters `<script type="text/ws-view">` text content)
- 261202-feat-ws-view-readable-articles-and-math (2026-12-02, Result): "Implemented Layer 2 <ws:view> article primitives" — bearing: supports
- 19398196 (2026-12-03, commit): "Owner (59)=a (2026-12-03) kept ws-view.js (0fef972e0) untouched through v0.55 canary and captured TypeScript modularization in 261203-refactor-ws-view-js-modular-ts-bundle (T0)." — bearing: constrains (defers TS bundling refactor; Track A edits stay modular and preserve 0fef972e0 fullscreen behavior per `(71)` and `(69)=a`)
- 526ce63f (2026-12-03, commit): "Owner settled (06)=a, (07)=a, (08)=a, (09)=a, and (11)=a (Option A Tonal Inset 340px) on ws-view-diagram-cards." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/{panel_diff.go,changes.go,ws_view.go}; assets/{panel-diff.js,ws-view.js,page-panel-diff.css,ws-view.css}; existing Go/browser tests |
| scope.surface | cross-module | Go render metadata consumed by frame JS; shared ws-view.js also serves reply frames via reply_view.go#L28-L57 |
| scope.new_public_symbol | yes | Phase 1 adds a rebind/relayout entry point on window.wbPanelDiff; exact method name remains an implementation choice |
| scope.new_type_contract | yes | Phase 2 introduces server-authored data-wsv-diff JSON and deterministic structural locators consumed by ws-view.js |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/panel_diff_test.go, panel_diff_browser_test.go, ws_view_test.go, testdata/panel-diff.browser.cjs |
| complexity.reuse_points | confirmed | Read pairBlocks/pairGap in changes.go, diffWords/panelSnapshot/renderPanel in panel_diff.go, and layout/initBody/words in assets/panel-diff.js |
| complexity.side_effect_risk | moderate | Shared view compilation and gutter registration affect dynamic frame geometry and compare styling |
| risk.correctness | high | Hierarchical matching and stable locators must agree across Go preprocessing and JS component wrapping without duplicate or lost edits |
| risk.fit | moderate | Existing shared gutter, opaque Mermaid units and article layout must remain coherent with overlapping view UI work |
| risk.test | high | Current panel browser fixtures lack ws:view; new coverage must exercise async geometry, deletion, themes and disclosure reflow |
| risk.security_or_contract | high | New JSON-to-DOM metadata and removed previews must preserve sanitizer, inert capture and opaque-origin sandbox boundaries |

## Phases

### Phase 1: Fix `<ws:view>` Mount Anchoring (`div.wsv-mount`) & Browser Regression Tests

#### Goal
Ensure panel diff gutters attach to and measure the mounted `div.wsv-mount` instead of the `display:none` `<script type="text/ws-view">` element, covering added, modified, and deleted-before-view cases cleanly in both normal and compare modes.

#### Required Behavior
1. **Anchor redirection (`assets/panel-diff.js` + `assets/ws-view.js`):**
   - When `panel-diff.js` binds a `<!--wbpdg:N-->` marker whose resolved target element is `<script type="text/ws-view">`, redirect/transfer the item anchor (`item.block`) and block classes (`pdg-b`, `pdg-new` / `pdg-mod`, and `pdg-end` when it is the last visible block) to the immediately following `div.wsv-mount` once `ws-view.js` mounts it.
   - Expose a clean rebind/relayout entry point on `window.wbPanelDiff` (or call `window.wbPanelDiff` from `ws-view.js` after inserting `div.wsv-mount` and when async view readiness like `view.ready` settles) so `panel-diff.js` never leaves `item.block` pointing at `<script type="text/ws-view">` regardless of script execution order (`reply_view.go:45` vs `:52-53`).
   - Keep `layout()` and `ResizeObserver` re-measuring `div.wsv-mount` so `button.pdg-hit` has non-zero height and top aligned with the mounted view (and for `del` immediately before a `<ws:view>`, the deletion triangle anchors at `div.wsv-mount`'s top edge rather than `0`).
2. **Compare-mode and snapshot hygiene:**
   - Do not run inline `words()` text-node mutation against `<script type="text/ws-view">` or against an un-decomposed whole-view `div.wsv-mount` when the diff is raw `<ws:view>` source (avoiding corrupting rendered component text); preserve `.pdg-b.pdg-new` / `.pdg-b.pdg-mod` compare-mode styling on `div.wsv-mount`.
   - Preserve sanitized `.pdg-gone` presentation when a `<ws:view>` block is removed (whole-view deletion) and keep framed mode free of cross-origin overlays (`panel-diff.js:102`).
3. **Tests:**
   - Extend `agents-plugin-tool/internal/wswhiteboard/panel_diff_test.go` with `<ws:view>` panel-diff cases (added `<ws:view>`, modified `<ws:view>`, removed `<ws:view>`, and mixed Markdown + `<ws:view>`).
   - Extend `agents-plugin-tool/internal/wswhiteboard/panel_diff_browser_test.go` and `testdata/panel-diff.browser.cjs` with a real `<ws:view>` panel fixture verifying in headless Chromium (light + dark themes) that:
     - `div.wsv-mount` receives `.pdg-b.pdg-mod` (or `.pdg-new`) rather than `<script type="text/ws-view">`;
     - `button.pdg-hit` has non-zero geometry matching `div.wsv-mount`'s bounding rect (top within layout tolerance and height matching mounted content, not clamped at `12px` / `top: 0`);
     - toggling compare mode (`.pdg-chip`) applies `.pdg-diffview` cleanly with zero `pageerror`s and intact sandbox attributes.

#### Verification Boundary
- Targeted Go unit tests for `internal/wswhiteboard` (`go test -run 'TestPanelDiff|TestWSView' ./internal/wswhiteboard` on `w5090`).
- Full browser acceptance (`TestPanelDiffBrowser` with `WS_PLAYWRIGHT_MODULE` on `w5090`).

### Result (28e4c3b58) - 2026-12-03
- **What landed:** Redirected `<script type="text/ws-view">` panel-diff anchors onto mounted `div.wsv-mount` nodes regardless of script execution order via `window.wbPanelDiff.{init,rebind,relayout}` in `agents-plugin-tool/internal/wswhiteboard/assets/panel-diff.js` and mount/`sync()` hooks in `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js`. Added `refreshEnd(body)` for `.pdg-end` placement, anchored `del` immediately before a `<ws:view>` to `div.wsv-mount`'s top edge, restricted nested-list height trimming to `LI` blocks, omitted inline `words()` on un-decomposed whole-view `wsViewBlock` diffs in `panel_diff.go`, and added Go (`panel_diff_test.go`) and light+dark headless Chromium (`panel_diff_browser_test.go`, `testdata/panel-diff.browser.cjs`) regression coverage.
- **Decisions:** Used `window.wbPanelDiff.rebind(source, target)` + `relayout(mountTarget)` so pre-mounted and post-mounted script orders converge without extra DOM observers or I/O (`T0`).
- **Verification:** Covered by integrated verification below (`go test -race -count=1 -run 'TestPanelDiff|TestWSView' ./internal/wswhiteboard`, `TestPanelDiffBrowser`, `GOOS=windows go vet ./internal/wswhiteboard/...`).

### Phase 2: Sub-Block Diff Gutters Inside `<ws:view>` Panels

*Depends on Phase 1 (`div.wsv-mount` anchoring, `ws-view.js` ↔ `panel-diff.js` registration hook, and `<ws:view>` browser test harness).*

#### Goal
Upgrade paired `<ws:view>` edits from whole-view `~1` diff marks to unit-level diff gutters inside `<ws:view>` panels, keeping `.pdg-chip` counts, gutter bars, compare-mode highlights, and removed-block indicators accurate at structural sub-block granularity.

#### Required Behavior
1. **Go `<ws:view>` structural decomposition & diffing (`panel_diff.go`, `ws_view.go`, `changes.go`):**
   - When `diffPanel` / `renderPanel` pairs an old and current `wsViewBlock` as `MarkMod`, preprocess both views consistently (using the same `<v:article>` Markdown boundary model without introducing indirect `<ws:wref>` title-only noise when raw source is unchanged) and extract structural units:
     - Editorial sections: `<v:beat>` (outside `<v:mermaid>`, keyed by `id` / `num` / `title` / content) and `<v:step>`.
     - Atomic structural blocks: `<v:card>`, `<v:callout>`, `<v:deep>`, `<v:mermaid>` (single opaque unit; never diff internal SVG/nodes), `<v:figure>`, `<v:metric>`, `<v:kv>`, `<v:lead>` (anywhere, including outside `<v:beat>`), `<v:article>` header (`eyebrow`/`title`/`subtitle` -> `.wsv-art-header`), and direct non-wrapper safe-HTML leaf blocks (`<p>`, `<div>`, `<ul>`/`<li>`, `<pre>`, `<table>`, `<h1>..<h6>`, `<blockquote>`).
     - Rendered Markdown leaf blocks inside `<v:article>` / `<v:beat>` / `<v:step>` (`<v:lead>`, headings, paragraphs, list items excluding nested lists, fenced/code blocks, tables, blockquotes).
   - Run the existing `pairBlocks` (LCS + `pairGap` similarity) and `diffWords` (for modified prose/Markdown leaf blocks) on the decomposed units according to the non-overlapping hierarchical decision `(72)` above (whole-section `+1`/`−1` for added/removed `<v:beat>`/`<v:step>`; inner-unit diffing for paired modified `<v:beat>`/`<v:step>`).
   - **Mixed-edit residue fallback (`(72)`):** Compute a normalized residue signature for transparent wrapper attributes (`<v:tabs>`/`<v:tab label/value>`, `<v:split cols>`, `<v:grid cols>`, `<v:when expr>`, `<v:drawer title/when>`, `<ws:view>` root attributes) and any unwrapped unknown-tag text/markup. Whenever residue differs — whether alone or alongside recognized sub-block edits — emit an additional `mod` entry anchored to that compiled wrapper element (or `div.wsv-mount` for root/unwrapped residue) so no non-whitespace edit is dropped.
   - Update `panelDiff` summary counts (`Added`, `Modified`, `Removed`) so `.pdg-chip` reflects the decomposed sub-block (and any residue fallback) counts rather than a single whole-view `~1`.
   - Emit server-authored sub-block diff metadata as an escaped JSON `data-wsv-diff` attribute on `<script type="text/ws-view">` (keeping `<script>` text content pure and omitting `<!--wbpdg:N-->` whole-view mark for decomposed views so there is no duplicate whole-view bar alongside sub-block bars).
   - **Removed snapshot format (`(74)`):** Emit HTML-escaped source text in `<pre>...</pre>` for removed structural `<v:*>` sub-blocks (preserving `261201-feat-ws-whiteboard-view-dsl` decision `(87)`) and server-sanitized HTML via `panelSnapshot` (`sanitizeReply`) for removed Markdown leaf blocks (stripping `<script>`, `<style>`, `on*`, and unsafe URLs).
2. **Client mount & gutter registration (`assets/ws-view.js`, `assets/panel-diff.js`, `assets/page-panel-diff.css`, `assets/ws-view.css`):**
   - During `ws-view.js` mount, read `source.getAttribute("data-wsv-diff")` from the server-emitted `<script type="text/ws-view">` element (never from author-supplied inner elements), compute the matching deterministic structural locators while compiling elements, and attach `pdg-b pdg-new|pdg-mod` onto the corresponding rendered DOM nodes (`.wsv-beat-section`, `.wsv-step`, `.wsv-card`, `.wsv-callout`, `.wsv-deep-rail`, `.wsv-canvas-shell`, `.wsv-kv`, `.wsv-art-header`, `.wsv-beat-head`, `.wsv-tabs`/`.wsv-drawer-title`/`.wsv-drawer`/`.wsv-split`/`.wsv-grid`/`.wsv-when`/`.wsv-steps`/`.wsv-stack`/`.wsv-row`/`.wsv-compare-grid`/`.wsv-art-root`/`div.wsv-mount` for residue marks, or compiled Markdown/HTML leaf blocks).
   - Apply `panel-diff.js` inline word diffs (`pdg-ins` / `del.pdg-w`) on modified Markdown leaf blocks when text matches `words()`'s exact-text guard; skip cleanly on structural components whose DOM text differs.
   - Insert server-sanitized `.pdg-gone` placeholders at removed sub-block anchor positions (hidden unless `.pdg-diffview` is active) and register every sub-block `new`/`mod`/`del` item with `panel-diff.js`'s `.pdg-layer` and `ResizeObserver` so all bars lay out on the shared guide and update dynamically when `<v:deep>` rails expand/collapse, tabs switch, `<v:when>` / `<v:drawer>` state toggles (`ws-view.js` `sync()`), or `<v:mermaid>` finishes rendering.
   - **Hidden-container handling (`(73)`):** In `panel-diff.js` `layout()`, when a marked element has zero rect (e.g., inside an inactive `.wsv-tab-panel[hidden]`, false `.wsv-when[hidden]`, or closed `.wsv-drawer[data-ws-open="false"]`), redirect its `button.pdg-hit` to the nearest visible enclosing interactive wrapper (`.wsv-tabs-wrap` / `.wsv-drawer`) when non-zero, or set `hit.hidden = true` when no visible container exists; restore exact child geometry automatically when `sync()` triggers relayout upon revealing the container.
   - Preserve `ws-view.js`'s strict author-attribute allowlist (`ws-view.js:1898-1933`) unchanged.
   - Style compare-mode tints in `assets/page-panel-diff.css` / `assets/ws-view.css` so modified/added `.wsv-card`, `.wsv-callout`, `.wsv-deep-rail`, `.wsv-canvas-shell`, `.wsv-beat-section`, and `.wsv-step` nodes have clear, accessible light/dark compare highlighting without breaking bullet `::before` pseudo-elements or `[data-wb-max]` layouts.
3. **Tests:**
   - Go unit tests in `panel_diff_test.go` (and `ws_view_test.go` as appropriate) verifying:
     - Single `<v:beat>` edit (unchanged sibling beats untouched; chip counts accurate);
     - Added and removed `<v:card>`, `<v:step>`, `<v:callout>`, `<v:deep>`, `<v:kv>` units;
     - `<v:article>` Markdown leaf edits (paragraph/list word diffs) and `<v:lead>` outside a `<v:beat>`;
     - `<v:mermaid>` edit diffed as a single block unit (no internal node/SVG sub-marks);
     - Pure and **mixed** residue edits (e.g., editing both a `<v:card>` and a `<v:tab>` label or `<v:split cols>` / `<v:article title>` / unwrapped text produces marks and chip counts for both, never silently dropping the outside edit);
     - Removed snapshot formats: `<pre>` escaped source for removed `<v:*>` structural units (preserving `(87)`) and sanitized HTML for removed Markdown leaves;
     - Pure `<script type="text/ws-view">` capture preserved (`TestWSViewDiffSnapshot`);
     - Security/sanitization: author-injected `data-wsv-diff` inside `<ws:view>` body is stripped/ignored, and `<script>`/`on*` in removed prior sub-blocks are sanitized before reaching `data-wsv-diff`.
   - Browser acceptance tests in `panel_diff_browser_test.go` + `testdata/panel-diff.browser.cjs` verifying in headless Chromium (light + dark):
     - Single-beat edit marks only the edited beat/block with accurate `.pdg-hit` rect alignment while unchanged sibling beats have no `.pdg-b` class;
     - Added/removed cards and steps render accurate `+N ~M −R` chip counts, gutter hits, and compare-mode `.pdg-gone` visibility (escaped `<pre>` for removed `<v:*>` blocks);
     - Mixed edit (e.g., `<v:card>` + wrapper/tab label or `<v:kv>` edit) renders gutter marks for both;
     - Edit inside an inactive `<v:tab>` produces no misplaced zero-rect stub at `top: 0` while inactive (redirects to `.wsv-tabs-wrap` or hides cleanly) and aligns to the exact edited block once the tab is clicked;
     - `<v:article>` Markdown paragraph edit shows inline `.pdg-ins` and compare-mode `del.pdg-w`;
     - `<v:mermaid>` edit renders a single `.pdg-hit.mod` aligned to `.wsv-canvas-shell`;
     - Expanding/collapsing a `<v:deep>` rail reflows downstream `.pdg-hit` positions accurately;
     - Author-supplied `data-wsv-diff` inside `<ws:view>` produces zero spoofed `.pdg-b`/`.pdg-hit` marks and zero `pageerror`s.

#### Verification Boundary
- Go unit tests (`go test -race -run 'TestPanelDiff|TestWSView' ./internal/wswhiteboard` and Node runtime test `TestWSViewRuntime` on `w5090`).
- Full browser acceptance (`TestPanelDiffBrowser` and `TestWSViewBrowser` with `WS_PLAYWRIGHT_MODULE` on `w5090`).

### Result (6a72cd625) - 2026-12-04
- **What landed:**
  - **Server decomposition (`a47a3aede`, `6a72cd625`):** Added `agents-plugin-tool/internal/wswhiteboard/ws_view_diff.go` and `ws_view_diff_test.go` and wired `panel_diff.go` / `ws_view.go` to emit server-authored `data-wsv-diff` JSON (`{items:[{k,loc,after?,cont?,old?,words?,wd?}]}`) exclusively on `<script type="text/ws-view">` while keeping `<script>` text byte-clean (`TestWSViewDiffSnapshot`). Implemented deterministic HTML5 structural locators matching `ws-view.js` preprocessing (Mermaid -> term bodies -> self-closing expansion), identity-aware monotone DP alignment (`id` > `num` > `title` > similarity for `<v:beat>`/`<v:step>`; `value` > `label` for `<v:tab>`), hierarchical non-overlapping diffs, transparent wrapper + list container (`<ul>`/`<ol>`) residue marks for pure and mixed edits (`(72)`), opaque `<v:mermaid>`, reference-neutral count/render agreement, `maxDiffCells`/depth fallback, and server-sanitized/escaped `.pdg-gone` snapshots (`(74)`).
  - **Client gutters, styling, and tests (`1a3e03616`):** Added `assignSourceLocators` + `locatorMap`/`containerBodyMap` + server-only `data-wsv-diff` registration (with reverse-order `mountTarget.__wsvPanelDiff` queueing and `<v:deep>` / `transitionend` / `sync()` relayout) in `assets/ws-view.js`, `registerView` + list-valid `insertViewGone` + hidden-container `resolveVisibleAnchor` (`(73)`: inactive `.wsv-tab-panel[hidden]`, false `.wsv-when[hidden]`, closed `.wsv-drawer[data-ws-open="false"]` with `grid-template-rows: 0fr`) in `assets/panel-diff.js`, and light+dark compare-mode tonal washes in `assets/page-panel-diff.css` and `assets/ws-view.css` (preserving `.wsv-scannable-list > li::before`, `[data-wb-max]` flex sizing, `.wsv-focused` fullscreen behavior, and Option A 340px flowchart cards). Extended `testdata/ws-view.test.cjs`, `panel_diff_browser_test.go`, and `testdata/panel-diff.browser.cjs`.
- **Review & fixes:** Independent `code-review-lite` found 0 Critical, 1 Important, 0 Minor (`ws_view_diff.go:399` flattened `<ul>`/`<ol>` without list kind/attribute residue, dropping `ul`->`ol` in mixed edits under `(72)`). Fixed in `6a72cd625` by treating `<ul>`/`<ol>` as structural list wrapper units (shared `list` similarity prefix, kind+attrs in residue, `<li>` owning nested lists while keeping `omitLists=true` for `<li>` mod/word diffs) with Go regression coverage (`TestWSViewDiffListContainerChanges`).
- **Verification:**
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -race -count=1 -run 'TestPanelDiff|TestWSView' ./internal/wswhiteboard` -> PASS (`3.107s`)
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -v -count=1 -run 'TestWSViewRuntime|TestWSViewDiffSnapshot' ./internal/wswhiteboard` -> PASS (`TestWSViewDiffSnapshot`, `TestWSViewRuntime` 20/20 Node tests)
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE PLAYWRIGHT_BROWSERS_PATH=/Users/kang-sw/Library/Caches/ms-playwright WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright go test -v -count=1 -run 'TestPanelDiffBrowser|TestWSViewBrowser|TestWSViewFullscreenBrowser' ./internal/wswhiteboard` -> PASS (`TestPanelDiffBrowser` 6.70s, `TestWSViewBrowser` 66.70s, `TestWSViewFullscreenBrowser` 3.68s)
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wswhiteboard/...` -> PASS (0 diagnostics)
