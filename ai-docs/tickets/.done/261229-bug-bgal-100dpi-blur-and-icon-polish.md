---
title: Windows 100% DPI 고정 갤러리(#bgal) 흐림 현상 개선 및 아이콘·버튼 정돈
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a8527ed448e1cbde
sage-review-completeness-reviewed: a8527ed448e1cbde
promoted: 2026-12-29
completed: 2026-12-29
---

# Fix Windows 100% DPI Blur and Polish Icons/Buttons in Fixed Gallery (#bgal)

## Background

On Windows 100% DPI (1x) monitors, the fixed gallery rail (`#bgal`) renders icons, active indicators, and the `+` button noticeably blurry while Retina (2x) displays look crisp. Static code inspection identified four overlapping causes:

1. **Excessive downscaling of 24px vector icons:** Global buttons (Tracker / Task Manager) render 24px SVG icons at `13px` and system buttons render at `14px`, shrinking strokes to ~0.98–1.05px off the 1x pixel grid (with an additional 0.5px centering offset for `13px` icons inside a `22px` box).
2. **Hover/focus scale transforms:** `.gal-dot:hover, :focus-visible` applies `transform: scale(1.08)` and `.gal-dot.sys:hover, :focus-visible` applies `transform: scale(1.06)`, rasterizing buttons, borders, and icons at fractional pixel sizes (e.g., `22px -> 23.76px`, `13px -> 14.04px`).
3. **Active border/halo leakage on global buttons:** `.gal-dot.global` inherits `.gal-dot`'s `1.5px` base border and `3px` active outer `box-shadow` halo instead of using a light tonal ring.
4. **Blurry small dashed circle on `+` button:** `.gal-dot.empty` draws a `1.5px dashed` CSS border with text `"+"` on a `22px` circle, producing heavy antialiasing artifacts at 1x DPI.

GPU layer blur, backdrop filters, and horizontal rail subpixel misalignment were ruled out.

## Visual Reference

- Approved interactive 1:1 comparison mockup (default Option A state: `scaleOff: "on"`, `globalRing: "thin1"`, `iconPreset: "1x-rec"`, `plusMode: "solid"`):
  - `ai-docs/assets/mockups/261229/bgal-100dpi-blur/index.html` (with sibling `styles.css` and `app.js`).
  - Exception: `(10399)=b` replaces only the mockup's `1px solid` `.gal-dot.empty` border with `2px dashed`. All other mockup styling (16px icons, thin `1px` tonal active ring, vector `+` glyph, hover scale removal) stays authoritative.

## Decisions

- **CSS cleanup + 1x icon alignment + `+` polish via mockup first (`(10328)=a`):** Remove hover/focus scale transforms, eliminate global-button border/halo leakage, enlarge 1x icons to `16px` with pixel-aligned strokes, and clean up the `+` button while preserving HiDPI (2x) crispness.
  - *Rejected:* Authoring bespoke 16×16 pixel-grid SVG assets for every gallery icon (ongoing per-panel asset maintenance); skipping mockup with minimal even-size tweak only (leaves 24px downscale softness).
- **1x icon sizing and stroke width (`(10371)=a`):** Render gallery icons at `16px` with `stroke-width: 1.75` at 100% DPI (1x), while preserving `14px` (mockup `2x-ret` baseline: `14px`, `stroke-width: 1.8`) on HiDPI (2x Retina) displays.
  - *Rejected:* `16px` with lighter `stroke-width: 1.65`; keeping `14px` / `1.8` across both 1x and 2x without 1x enlargement.
- **Global button thin `1px` tonal active ring (`(10372)=a`):** Remove the leaked `1.5px` base border and `3px` outer shadow halo on `.gal-dot.global` (Tracker / Task Manager) and adopt the approved mockup's literal tonal styling:
  ```css
  /* Rest */
  border: 1px solid transparent;
  background: transparent;
  color: var(--wb-muted-fg);
  box-shadow: none;

  /* Hover / focus-visible */
  border-color: color-mix(in srgb, var(--wb-primary) 45%, var(--wb-line));
  background: color-mix(in srgb, var(--wb-primary) 10%, var(--wb-muted));
  color: var(--wb-fg);

  /* Active / on (thin1) */
  border-color: color-mix(in srgb, var(--wb-primary) 62%, transparent);
  background: color-mix(in srgb, var(--wb-primary) 16%, var(--wb-card));
  color: var(--wb-primary);
  box-shadow: none;
  ```
  - *Rejected:* `2px` outer shadow ring matching legacy system buttons; borderless tonal fill only without a ring.
- **New panel `+` button (`(10373)=a`, border updated by `(10399)=b`):** Keep `.gal-dot.empty` as a dashed add/drop slot, as `261128-feat-ws-dashboard-always-open-gallery-and-ticketmap` decided, with a thicker `2px dashed` border instead of the half-pixel `1.5px dashed` one. Replace the text `"+"` with a vector SVG `+` glyph matching the approved mockup:
  ```css
  /* Rest */
  border: 2px dashed color-mix(in srgb, var(--wb-muted-fg) 48%, transparent);
  background: transparent;

  /* Hover */
  border-color: color-mix(in srgb, var(--wb-primary) 65%, transparent);
  background: color-mix(in srgb, var(--wb-primary) 10%, var(--wb-card));
  ```
  ```html
  <svg class="gal-plus-svg" viewBox="0 0 24 24" aria-hidden="true">
    <path d="M5 12h14"/><path d="M12 5v14"/>
  </svg>
  ```
  Rendered with `fill: none; stroke: currentColor; stroke-linecap: round; stroke-linejoin: round; display: block; pointer-events: none;` inside the `22px` button. `.gal-dot.empty.active` keeps its solid border style, colors, and `24px` height at the same `2px` width.
  - `(10399)=b` supersedes only the `.gal-dot.empty` border style of the tracked mockup `ai-docs/assets/mockups/261229/bgal-100dpi-blur/`, which previews `1px solid`; the colors above and all other mockup styling stay authoritative.
  - *Rejected:* The mockup's `1px solid` circle (would replace the dashed add/drop slot); tuned SVG dashed circle + vector `+`; keeping the existing `1.5px dashed` border + text `"+"`.
- **Hover/focus scale removal (`(10328)=a`):** Remove `transform: scale(1.08)` on `.gal-dot:hover, :focus-visible` and `transform: scale(1.06)` on `.gal-dot.sys:hover, :focus-visible`, and drop `transform` from resting `.gal-dot` transitions (`background .12s, border-color .12s, color .12s, height .14s`); retain color/background hover feedback and explicit keyboard `:focus-visible` outline.

- **1x/2x DPI breakpoint, `#bgal` scoping, `.sys.active` ring alignment, `+` glyph sizing, focus outline, and test helper update (`(10382)=ok`):** Use default `16px / stroke-width: 1.75` below `2dppx` with `@media (min-resolution: 2dppx)` restoring `14px / stroke-width: 1.8` so Windows 100%–150% displays stay crisp while Retina 2x+ stays at 14px; scope base `.gal-dot` blur edits to `#bgal` so conversation strip `.conv-strip` is unaffected; unify `.gal-dot.sys.active` to the same thin `1px` tonal ring as `.gal-dot.global.active` (matching the approved mockup); keep `.gal-plus-svg` at `14px` inside the `22px` `.gal-dot.empty` circle and `outline: 2px solid var(--wb-primary); outline-offset: 1px` on `:focus-visible` (as visually approved in the mockup); explicitly preserve `.gal-dot.page.active` and `.gal-dot.empty.active` specificity; update `cards_contracts_2_test.go` `dotTexts()` to derive `"+"` from `.empty` once the button renders an SVG child.
  - *Rejected:* `@media (max-resolution: 1dppx)` (would miss 125%–150% Windows displays); unscoped `.gal-dot` edits (would affect `.conv-strip`); keeping `.gal-dot.sys.active` on its legacy `2px` shadow.
- **Ticket placement, approved mockup tracking, and compatibility tier (`(10383)=ok`, `(10384)=a`):** Standalone `bug` ticket `261229-bug-bgal-100dpi-blur-and-icon-polish` on branch `impl/develop/ticket-bgal-100dpi-blur`, tracking approved mockup files `ai-docs/assets/mockups/261229/bgal-100dpi-blur/{index.html,styles.css,app.js}` alongside the ticket; T0 compatibility tier (`ai-docs/manuals/release-compatibility.md`); approved for Sage verification, `ready/` promotion, and immediate execution handoff to Home Mac.
- **Mockup-literal base border, page-dot rest border, and `+` stroke (`(10408)`, announced: approved mockup `styles.css#L783-L787`, `#L989-L1008`):** Every `#bgal` dot except `.gal-dot.empty` (`2px dashed` per `(10399)`) uses a `1px` base border instead of `1.5px`; a resting `.gal-dot.page` uses `border-color: color-mix(in srgb, var(--wb-muted-fg) 56%, transparent)` and `var(--wb-primary)` on hover; `.gal-plus-svg` uses the same `stroke-width` as the icons (`1.75` below `2dppx`, `1.8` at `2dppx` and above). `.gal-dot.page.active` keeps its current `var(--wb-primary)` border color, fill, and `2px` halo.
- **`#bgal` scope covers `.sys`, `.global`, `.empty`, and `.gal-dot-icon` edits (`(10409)`, announced: `(10382)` keeps `.conv-strip` unaffected):** `#conv-right-group` inside `.conv-strip` copies the rail buttons' classes and inner HTML, and `#conv-tab-add` is a `.gal-dot.empty`, so unscoped edits to these variants would also restyle the strip.
- **Targeted `browser`-tagged contract run (`(10410)`, technical):** Run `TestBoardGallery` alone with `-tags browser`, because `cards_contracts_2_test.go` is a `//go:build browser` file that runs under Node with a minimal DOM and never compiles in an untagged run.
  - *Rejected:* Untagged tests only, which would leave the updated `dotTexts()` helper unexecuted.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Classic asset ownership:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery.css`, `dashboard-gallery-global.css`, and `cards-gallery.js` are hand-edited classic CSS/JS assets (do not migrate to TypeScript). Preserve CSS load order pinned in `asset_source_test.go`.
- **Preserved selectors and invariants:**
  - Keep `.gal-dot.empty` class (queried via `closest()` by `frontend/src/ext-chat/hub.ts`, `frontend/src/tasks/drawer.ts`, and `assets/tracker-mount.js`).
  - Keep exact class sequence and hooks verified by `cards_contracts_2_test.go` (`gal-dot main active`, `gal-dot empty`, `gal-sep`, `gal-group-global`, `gal-sep gal-sep-sys`, `gal-group-sys`, `.gal-rail`, `.gal-dots`, `.gal-dot[data-pos]`), `#bgal .gal-dot.sys[data-sys="workpanel"]` (`frontend-workpanel.test.js`), `.gal-dot.global[data-global]` (`preview_*_browser_test.go`), and `.wait::after` (`1.5px` ring allowlisted in `css_animation_invariant_test.go` and `frontend-workpanel.test.js`).
  - Do not introduce new animations or paint-heavy transitions forbidden by `frontend-idle.test.js`.
  - Keep `.gal-dot.drop`, `.spring`, and `.pull-target` drag-feedback `scale(1.16)` intact, and preserve `.gal-dot.page.active` and `.gal-dot.empty.active` states (avoiding the mockup's `#after-panel` specificity override bug).
  - A `#bgal`-prefixed rule outranks the class-only state rules it sits beside: `#bgal .gal-dot:hover` beats `.gal-dot.drop` / `.spring` / `.pull-target` (`transform`, `box-shadow`), and `#bgal .gal-dot.page` / `.empty` beat `.gal-dot.page.active` / `.gal-dot.empty.active`. The scoped rules must leave those states' computed styles intact except for the border widths from `(10408)` (`1px`) and `(10399)` (`2px` on `.gal-dot.empty`), including while the pointer hovers a lit drop target.
  - Ensure SVG `+` rendering in `cards-gallery.js` is idempotent across repeated paints (replacing per-paint `b.textContent = "+"` without recreating DOM nodes unnecessarily).
- **Compatibility tier:** T0 (transparent, client UI-only; no MCP tool, `/mcp` hello, durable store, tracker event, or manifest surface changes).

## Prior Decisions

- 261204-feat-unified-card-dashboard-and-gallery-scroll-conversation (2026-12-04, Constraints): "Keep `.gal-dot` horizontal overrides scoped under `.conv-strip` so the vertical right-hand `.gal-rail` remains clean" — bearing: supports
- 261204-feat-pinned-gallery-new-panel-and-3-section-rail (2026-12-04, body): "a dashed `+` rail button (`.gal-dot.empty`" — bearing: supports
- 261128-feat-ws-dashboard-always-open-gallery-and-ticketmap (2026-11-28, Decisions): "`.gal-dot.empty` dashed add/drop slot" — bearing: supports
- 261128-feat-ws-dashboard-always-open-gallery-and-ticketmap (2026-11-28, Decisions): "`.gal-dot.sys` inside `.gal-group-sys`, subtle `8px` squircles inside a low-contrast tonal capsule" — bearing: constrains
- 93a11e0c79 (2026-12-06, commit): "Preserve indicator state across class rewrites and avoid redundant DOM writes or new polling." — bearing: constrains
- 9b3a332cc3 (2026-11-24, commit): "added pointer-events: none to .gal-dot-icon/.gal-dot-more so paintGallery() icon rebuilds do not fire a synthetic pointerover" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery.css`, `dashboard-gallery-global.css`, `cards-gallery.js`, `agents-plugin-tool/internal/wsdashboard/cards_contracts_2_test.go` |
| scope.surface | internal | dashboard CSS and rail markup only; no MCP, HTTP, store, or manifest surface |
| scope.new_public_symbol | no | none; `.gal-plus-svg` is a private CSS class with no current match in `agents-plugin-tool/internal/wsdashboard` |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | `cards_contracts_2_test.go#L51` `dotTexts()` inside `TestBoardGallery` (`//go:build browser`) |
| complexity.reuse_points | confirmed | create-once `innerHTML` for system dots at `cards-gallery.js#L392-L396`; href-guarded `innerHTML` at `cards-gallery-global-panels.js#L217-L221` |
| complexity.side_effect_risk | moderate | `.gal-dot` classes are shared with `.conv-strip`, and `cards-convo-strip.js#L183-L189` copies rail classes and markup |
| risk.correctness | moderate | `#bgal`-scoped rules can outrank `.drop`, `.page.active`, and `.empty.active` at `dashboard-gallery.css#L64-L113` |
| risk.fit | low | edits stay in the existing owning assets and follow the approved mockup |
| risk.test | moderate | 1x and 2x crispness needs visual captures; the contract test covers DOM text and classes only |
| risk.security_or_contract | low | T0 client-only styling; static SVG markup with no user input |

## Phases

### Phase 1: Fix `#bgal` 100% DPI blur and align fixed gallery chrome with the approved mockup

Apply the confirmed CSS and SVG updates across the `#bgal` gallery assets (`dashboard-gallery.css`, `dashboard-gallery-global.css`, `cards-gallery.js`) and reconcile contract tests (`cards_contracts_2_test.go`) per the settled `(10382)`, `(10383)`, `(10399)`, and `(10408)`–`(10410)`:

- Remove hover/focus `scale(1.08)` / `scale(1.06)` transforms and drop `transform` from resting dot transitions while keeping color/background hover feedback and explicit keyboard `:focus-visible` outline.
- Apply `16px / stroke-width: 1.75` for 1x icons while retaining `14px / stroke-width: 1.8` at 2x Retina per the settled media-query rule.
- Replace `.gal-dot.global` leaked `1.5px` border and `3px` active halo with the settled `1px` transparent rest border and thin `1px` tonal active ring (and align `.gal-dot.sys.active` per settled `(10382)`).
- Replace `.gal-dot.empty` `1.5px dashed` border and per-paint `textContent = "+"` with the settled `2px dashed` circle (`(10399)=b`) and idempotent vector `.gal-plus-svg` glyph, preserving `.gal-dot.empty` and `.gal-dot.empty.active`.
- Set the `#bgal` base dot border to `1px` (except `.gal-dot.empty`) and the resting page-dot border color per `(10408)`, with every blur edit scoped per `(10409)`.
- Preserve `.gal-dot.page.active`, drag-feedback `scale(1.16)`, `.wait::after`, and all existing gallery contract hooks.

**Verification:**
- Fast quantitative gates: `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify` (includes `internal/frontendcontract`), `python scripts/generate-package-assets.py` (from `agents-plugin-tool/`), targeted untagged Go tests (from `agents-plugin-tool/`: `go test ./internal/wsdashboard -run "TestDashboardAssetSource|TestGalleryCloseControls|TestCSS|TestConvoGallery|TestGalleryFreeze|TestTicketMap"`), the `browser`-tagged Node-DOM contract that owns `dotTexts()` (`go test -tags browser ./internal/wsdashboard -run "^TestBoardGallery$"`, without `-short`, per `(10410)`), and the JS contract checks `frontend-idle.test.js` and `frontend-workpanel.test.js` in `agents-plugin-tool/internal/wsdashboard/` (already run by `verify` through `test:node`; rerun alone with `node --test <path>`). Do not run unfiltered `-tags browser` suites; record omitted broad browser suites in `### Result`.
- Visual verification: capture live `#bgal` at 1x DPI (100%) and 2x DPI (Retina) in dark and light themes across rest, hover, `:focus-visible`, active page, active global, active system, `+` rest/hover/active, and lit drop-target (`.drop`, also while hovered) states, confirm `.conv-strip` renders the same as before the change, and perform a side-by-side comparison against `ai-docs/assets/mockups/261229/bgal-100dpi-blur/index.html` with one expected difference: `(10399)=b` supersedes the mockup's `1px solid` `.gal-dot.empty` border, so production must show `2px dashed` there (specifically checking 16-unit vs 24-unit `<use>` page-dot stroke legibility; keep the settled `(10371)` and `(10382)` values and record any legibility concern in `### Result` as a follow-up).

### Result (292904b500) - 2026-12-29

Landed in `df824d68e7` (implementation) and `292904b500` (test harness repair from review).

- **What landed:** `#bgal`-scoped overrides in `dashboard-gallery-global.css` (no hover/focus scale, `16px / 1.75` icons with `14px / 1.8` at `2dppx`, `1px` base borders, thin tonal global/system active ring, `2px dashed` empty slot); `cards-gallery.js` creates the `.gal-plus-svg` once instead of writing `+` text on each paint; `dotTexts()` and `gallery.browser.cjs` `dots()` read the glyph.
- **Verification:** `build.mjs --install`; frontend `verify` (0 failures, 3 skipped, no warning lines); `generate-package-assets.py`; targeted untagged Go tests; `go vet` for Darwin, Linux, Windows and `-tags browser`; `frontend-idle` and `frontend-workpanel` 18/18; `-tags browser ^TestBoardGallery$` PASS at the final content. 1x/2x dark and light captures: icons `16px / 1.75` at integer offsets at 1x and `14px / 1.8` at 2x, `2px dashed` slot with a `14px` glyph, no hover scale, `.conv-strip` unchanged from base apart from `#conv-tab-add` mid-transition jitter.
- **Decisions:** overrides live in the global stylesheet because `dashboard-gallery.css` plus the dock sheet are capped below 40960 bytes (`gallery-unheld-asks.test.cjs`); the SVG is built inside `paintGallery` because a panel-freeze test extracts that function; a hovered system drop target now scales `1.16` (previously `1.06`, through the removed system hover scale).
- **Follow-ups:** 16-unit `i-st` glyphs render heavier (`1.75px`) than 24-unit icons (about `1.17px`) but stay legible; the rail sits at a fractional position, as on base. No executable check covers the `#bgal` specificity invariant (accepted test-only gap).
- **Omitted:** unfiltered `-tags browser` suites. A `Gallery|ConvoCrossZone|GlobalDocking|BoardSnapDeck` subset had six failures (`TestBoardSnapDeck0512Browser`, `TestBoardSnapDeckP2Browser`, `TestBoardSnapDeckFeelBrowser`, `TestGalleryBrowser`, `TestGalleryLaunchBrowser`, `TestGalleryViewStateBrowser`) that all fail on base `4d1e9ce5bd` too. `TestGalleryBrowser` stops at `gallery.browser.cjs:1043` on both, so its later assertions are unexercised.
- **Review:** full pre-review (correctness, fit, test, performance) at `medium` over `4d1e9ce5bd..df824d68e7`; the one Important finding was fixed and a test-lens re-review of `df824d68e7..292904b500` is clean.
