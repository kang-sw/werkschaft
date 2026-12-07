---
title: 설정 티어 라우팅 편집 시 하단 중앙 플로팅 저장 바
completed: 2026-12-07
---

# Settings Tier Routing Sticky Floating Save Bar

## Background

The Tier Routing editor card (`.tr-card`) in Settings already declares `position: sticky; bottom: 0; z-index: 30` on `.tr-card .dock` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.css:113`), intending for the trace and Save/Undo/Discard controls to remain accessible while editing a tall graph. However, `[data-settings-view] .sgroup` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.css:393-399`) sets `overflow: hidden`, and `.tr-card.tr-card` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.css:2`) only overrides `overflow-x: clip`, leaving `overflow-y: hidden` active. Because `overflow-y: hidden` creates a scroll/clipping box on `.tr-card`, `position: sticky` is trapped inside `.tr-card` instead of sticking against the outer `section.scontent` scroller (`dashboard-settings.css:314-323`). As a result, when the Tier Routing card is taller than the Settings viewport, the Save/Undo/Discard controls stay buried at the far bottom-right of the card.

## Decisions

- **Settled Decision `(2866)=b` (2026-12-07):** Skip mockup creation and implement directly as a bounded Track B ticket.
- **Compatibility Tier:** `T0` transparent. All changes are client-side CSS, JS, and dashboard tests; no MCP tool/argument, `/mcp` hello, on-disk store shape, tracker event type, or config/i18n schema changes.
- **Unlock sticky via `.tr-card.tr-card { overflow: clip; }` only:** Do **not** alter `[data-settings-view] .sgroup { overflow: hidden; }` in `dashboard-settings.css`, so `TestSettingsModalFlexHeightChainAndNonShrinkingCards` and other `.sgroup` cards remain untouched.
- **Separate `div.trace` from `.dock`:** Move `div.trace` out of `.dock` into `.tr-card` above `.dock` so only the single-line dirty action bar floats when dirty, keeping the floating pill height constant (`0-dH` scroll jitter).
- **Sticky inside `.tr-card`, never `position: fixed`:** Keeping `position: sticky` scoped to `.tr-card` guarantees that scrolling past Tier Routing into another Settings section naturally scrolls the bar out of view with `.tr-card`.

## Constraints

Mandatory `AGENTS.md` Implementation Conventions manuals for the touched paths:

- `agents-plugin-wsflow/`, `agents-plugin-tool/` -> `ai-docs/manuals/shipped-surface-boundary.md`
- `agents-plugin-tool/internal/` -> `ai-docs/manuals/release-compatibility.md`
- `agents-plugin-tool/` -> `ai-docs/manuals/performance.md`
- `agents-plugin-tool/` -> `ai-docs/manuals/testing.md`
- `agents-plugin-tool/internal/wsdashboard/assets/` -> `ai-docs/manuals/dashboard-style.md`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*` -> `ai-docs/manuals/config-settings-ui.md`

Design & test constraints:

- Every selector in `dashboard-settings-tiers.css` must remain scoped under `.tr-card` (enforced by `TestTierRoutingStylesAreScoped`).
- Preserve `.dock .dirty.on`, `.dock .dirty .dinfo`, `.dock .tr-save`, `.tr-undo`, and `.tr-discard` selectors expected by `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing.browser.cjs`.
- Preserve `TestSettingsModalFlexHeightChainAndNonShrinkingCards` (`settings_test.go:51-65`) and `TestTierRoutingGraphScrollsHorizontallyOnly` (`settings_test.go:83-104`).

## Phases

### Phase 1: Sticky Floating Save Pill & Sentinel Docking

#### Goals & Exact Behavior

1. **Unlock sticky inside `.tr-card`:**
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.css`, replace `overflow-x: clip` on `.tr-card.tr-card` with `overflow: clip;` so `overflow-y` no longer inherits `hidden` from `[data-settings-view] .sgroup`, allowing `.dock` to stick to `section.scontent`.
   - Do not modify `[data-settings-view] .sgroup` in `dashboard-settings.css`.

2. **Three-state save bar strictly bounded to `.tr-card`:**
   - **Clean (`!dirty(S.scope)`):** `.dock` is **not** sticky/floating (`position: static`); it rests flat at the bottom of `.tr-card` showing `"Saved · {scope} · rev {n}"` and disabled action buttons.
   - **Dirty + mid-section (floating pill):** When `dirty(S.scope)` is true AND the natural resting slot at the bottom of `.tr-card` is below the `section.scontent` viewport, `.dock` receives a floating state class (e.g., `.tr-dock-float`) and sticks via `position: sticky; bottom: 14px; z-index: 30` inside `.tr-card`.
     - `.dock` acts as a full-width transparent flex-centering wrapper (`display: flex; justify-content: center; pointer-events: none; background: transparent; box-shadow: none;`) so side margins remain click-through.
     - `.dirty.on` inside the floating `.dock` is styled as an elevated centered Material capsule/pill per `ai-docs/manuals/dashboard-style.md` (`width: fit-content; max-width: calc(100% - 24px); pointer-events: auto; border-radius: 999px; background: var(--wb-card); box-shadow: var(--wb-shadow-hi), inset 0 0 0 1.5px color-mix(in srgb, var(--wb-primary) 42%, transparent); padding: 6px 8px 6px 14px;`).
   - **Dirty + resting bottom (docked):** Place a 1px invisible bottom sentinel (`.tr-dock-sentinel`, `aria-hidden="true"`) immediately after `.dock` at the bottom of `.tr-card`. Observe it with `IntersectionObserver({ root: card.closest(".scontent") || null, threshold: 0 })` (with clean disconnect on re-render and in `dispose()`). When the sentinel is intersecting, remove the floating class so `.dirty.on` docks flat in its natural bottom slot with `0-dH` scroll jitter (no height jump between floating and docked states).
   - **Leaving `.tr-card` bounds:** Because positioning uses CSS `position: sticky` inside `.tr-card` (never `position: fixed`), scrolling past Tier Routing into another Settings section naturally scrolls the bar out of view with `.tr-card`.

3. **Separate `div.trace` from `.dock` & update trace tests:**
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js`, mount `div.trace` directly in `.tr-card` above `.dock` (instead of inside `.dock`), and update `renderTrace()` to query `card.querySelector(".trace")` (or hold a direct `traceEl` reference) so only the single-line dirty bar (`.dirty`: pulse + unsaved count + Undo + Discard + Save) floats inside `.dock`.
   - Update `.dock .trace` assertions in:
     - `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-browser-helpers.cjs` (around line 336: `card.locator('.dock .trace')` -> `card.locator('.trace')`)
     - `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-ui.test.cjs` (around lines 844 and 876: `card.querySelector('.dock .trace')` -> `card.querySelector('.trace')`)
   - Preserve `.dock .dirty.on`, `.dock .dirty .dinfo`, `.dock .tr-save`, `.tr-undo`, and `.tr-discard` for `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing.browser.cjs`.

4. **Toast clearance, narrow-width responsiveness, and selector scoping:**
   - Ensure `.tr-card .toast` (`bottom: calc(var(--dock-h) + 16px)`) maintains clear vertical separation above the floating pill (accounting for the `14px` bottom sticky offset when floating).
   - Ensure the floating pill wraps or truncates `.dinfo` cleanly on narrow containers without causing horizontal overflow on `.tr-card` or `.scontent`.
   - Keep all new CSS rules strictly prefixed with `.tr-card`.

#### Target Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.css`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js`
- `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-browser-helpers.cjs`
- `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-ui.test.cjs`
- `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing.browser.cjs` (add browser assertions for the three-state save bar)

#### Verification Boundary

1. **Local Node unit tests:**
   - Run `node --test agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-ui.test.cjs`.
2. **Remote Go & Chromium browser tests (`w5090`):**
   - Run targeted Go tests:
     - `TestSettingsModalFlexHeightChainAndNonShrinkingCards`
     - `TestTierRoutingStylesAreScoped`
     - `TestTierRoutingGraphScrollsHorizontallyOnly`
     - `TestTierRoutingBundleAssetAssembly`
   - Run Chromium browser acceptance tests on `w5090` (with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set):
     - `TestTierRoutingUIBrowser`
     - `TestTierRoutingScopeBrowser`
   - Assert in `tier-routing.browser.cjs`:
     - Clean state (`!dirty`): `.dock` is not sticky/floating and rests flat at the bottom of `.tr-card`.
     - Dirty + mid-section: `.dock .dirty.on` floats as a centered pill within `section.scontent` bounds, narrower than `.tr-card` (`rect.width < cardRect.width`), and side margins are click-through (`pointer-events: none` on `.dock`, `pointer-events: auto` on `.dirty.on`).
     - Dirty + bottom sentinel intersecting: floating class is removed and `.dirty.on` docks flat in its natural bottom slot without `dH` scroll jitter.
     - Card-bounds containment: scrolling past `.tr-card` into another Settings section scrolls `.dock` out of view with `.tr-card`.

### Result (19fb244ae) - 2026-12-07

- `dashboard-settings-tiers.css`: `.tr-card.tr-card` switches `overflow-x: clip` to `overflow: clip`, unlocking sticky inside the card without touching `[data-settings-view] .sgroup` (per the settled decision). `.dock` becomes the transparent full-bleed wrapper (`position: static; pointer-events: none; margin: 0 -14px; padding: 0 14px 10px; background: transparent; box-shadow: none`); `.dock.tr-dock-float` sticks at `bottom: 14px; z-index: 30`; new `.tr-dock-sentinel` (1px, absolute, bottom, `pointer-events: none`); `.dirty.on` becomes the elevated centered Material capsule (`border-radius: 999px; background: var(--wb-card); box-shadow: var(--wb-shadow-hi), inset 0 0 0 1.5px color-mix(in srgb, var(--wb-primary) 42%, transparent); padding: 6px 8px 6px 14px; width: fit-content; max-width: calc(100% - 24px)`). **Wording deviation:** the wrapper centers the capsule via the capsule's own `flex: 0 0 auto; margin-inline: auto` instead of `justify-content: center` on the wrapper - geometrically identical (section 9a's ±2px scrollport-center assertion passes), but `justify-content: center` let the centered item's automatic minimum size overflow the card by ~12px at viewport 420, which the existing overflow check caught. Clean `.dirty` becomes `flex: 1 1 auto; min-width: 0` (the original full-width stretch, so narrow viewports shrink `.dinfo` exactly as before) and `pointer-events: auto`, because the wrapper's `pointer-events: none` would otherwise inherit over the clean-state Undo/Discard/Save buttons.
- `dashboard-settings-tiers.js`: `traceEl` and an `aria-hidden` `sentinelEl` mount as direct `.tr-card` children above the dock; `renderTrace` holds `traceEl`; `renderDock` hides the trace when the section is unsupported, keeps no inline trace, and calls `updateDockFloat()` before setting `--dock-h`; the float class toggles on `!unsupported && !dock.hidden && dirty(S.scope) && !sentinelVisible`, driven by `IntersectionObserver({ root: card.closest(".scontent") || null, threshold: 0 })` (typeof-guarded; disconnected on re-render and in `dispose()`).
- Tests: `tier-routing-ui-harness.cjs` gains an IntersectionObserver stub (`ioObservers` exposed from `mountEditor`; the fake DOM exposes `parentNode`, not `parentElement`); `tier-routing-ui.test.cjs` updates the `.dock .trace` selectors and adds the float-state test (clean docked / dirty floating / sentinel docks flat) -> **79/79 pass, 0 skipped** locally and on w5090; `tier-routing-browser-helpers.cjs:336` selector fix; `tier-routing.browser.cjs` gains section 9a asserting the three-state save bar - clean docked (static, flat at the card bottom, disabled save), dirty floating pill (sticky, 14px bottom, centered ±2px in the scrollport, narrower than the card, click-through side margins via `elementFromPoint`, transparent wrapper/no shadow), sentinel docking with 0-dH height parity, and the card-bounds scroll-away exit - and it passes on w5090 Chromium.
- Verification: w5090 `go test ./internal/wsdashboard` - `TestSettingsModalFlexHeightChainAndNonShrinkingCards`, `TestTierRoutingStylesAreScoped`, `TestTierRoutingGraphScrollsHorizontallyOnly`, `TestTierRoutingBundleAssetAssembly` (4 subtests) all **PASS**; the horizontal-overflow acceptance check passes; zero console errors.
- **Pre-existing failures, proven on base (not caused by this ticket):** with all changes stashed, clean `e0b75ea6d` reproduces identically - `TestTierRoutingUIBrowser` fails only at `zero truncated names` (packaged node name `ticket-reviewer-completeness` `.nm` scrollWidth 201 > clientWidth 187 at 1440/780, both themes; the name ships in packaged config since `1bb17db20`), and `TestTierRoutingScopeBrowser` fails only at the legacy-notice `waitFor` timeout (`tier-routing-scope.browser.cjs:120`). Both are deterministic across three runs (two with this change, one on base). Follow-up tickets recommended; fixing them is outside this ticket's scope.
- T0 remains transparent: client-side CSS/JS and dashboard tests only, zero MCP/store/wire changes. Independent review and merge remain with the lead; the zero-byte delegate plan stub was excluded as explicitly instructed.


## Resolution (2026-12-07)

Implemented on impl/develop/viral-bash-thus (19fb244ae): three-state sticky floating save bar with sentinel docking, verified green within scope; two pre-existing base failures documented with base-run evidence.
