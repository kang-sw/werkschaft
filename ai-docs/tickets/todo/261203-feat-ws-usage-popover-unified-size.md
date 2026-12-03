---
title: "플랜 사용량 팝오버 5개 탭 단일 사이즈 통합"
related:
  261201-feat-ws-usage-token-acd-views: predecessor that introduced Tabs 3-5 at 1080px width
  261128-feat-ws-usage-popup-unified-2slot-graph-and-slot-hover-preview: predecessor quota popover layout
---

# Plan Usage Popover Unified Single-Size Frame Across All 5 Tabs

## Background

The Plan Usage popover (`.rpop.usage-pop`, anchored to the header or bottom-bar handle) currently jumps in width, height, and horizontal anchor position whenever the user switches among its 5 tabs (`진행률 %`, `타임라인 · 간트`, `토큰 매트릭스`, `35일 히트맵`, `텔레메트리`):

- **Width jumps:** `usage.css` and `usage-token-views.css` switch `.usage-pop` width across `360px` (`data-cols="0"`), `680px` (default quota), `1200px` (`data-layout="wide"`), and `1080px` (`data-layout="token"`), controlled by `computePopoverLayout` (`usage-werk.js`) and `drawPopover` (`usage-popover.js`).
- **Height jumps:** `.usage-pop` defines only `max-height` (no fixed `height`), so every tab grows or shrinks to its content height (e.g., Tab 1 fixed `172px` charts vs Tab 2 lane-count-driven Gantt height vs Tab 3 collapsed `~380px` vs Tab 5 expanded `~800px`).
- **Anchor drift:** `railPopPlace` (`dashboard-rail-popovers.js`) re-centers `.rpop` on its handle on every redraw, causing the left edge to shift laterally whenever the width changes.
- **Header inconsistency:** `.up-hd` splits `up-axis-seg` (Tabs 1–2) and `up-token-seg` (Tabs 3–5) and can wrap onto two rows on mid-width viewports.

Unifying all 5 tabs into a single viewport-clamped fixed frame with balanced per-tab interior layouts eliminates visual jumping while making every tab look deliberate and proportionate.

## Decisions

- **Single fixed viewport-clamped frame (`(13)=a`):** Lock `.rpop.usage-pop` to one consistent dimension across all 5 tabs and all data layouts:
  - Width: `min(1080px, calc(100vw - 16px))` (or matching clamped viewport inset so the popover stays inside the viewport with zero horizontal overflow).
  - Height: `min(720px, calc(100dvh - 84px))` applied as an explicit `height` (not merely `max-height`), paired with `railPopPlace` viewport clamping for shorter viewports.
  - Keep `.up-hd` single-row with a unified 5-tab segmented strip (`[진행률 % | 타임라인 · 간트] · [토큰 매트릭스 | 35일 히트맵 | 텔레메트리]`) and compact sync indicator text below narrow container widths (`~780–900px`) so the header never wraps.
  - Pin `.up-hd` and each tab's top KPI/filter/range strip as non-scrolling flex items; scroll only inside `.up-scroll`.
  - *Rejected:* Compact `760px` unified width (too cramped for the 10-column Telemetry table and 35-day Heatmap); fixing width only while leaving height content-driven (still jumps vertically across tabs).
- **Per-tab interior layout harmony at `1080×720` (`(14)=a`):**
  - **Tabs 1 & 2 (`진행률 %`, `타임라인 · 간트`):** Render the top 2-column chart grid (`.up-cgrid`) with a harmonized SVG height floor (`~210px`, `.up-cpanel` `min-height: 250px`) so switching Tab 1 ↔ Tab 2 never bounces vertically; below the charts, render a balanced 2-column bottom split (quota/provider rows on one side, Werk/OpenRouter credit summary + active sessions drawer on the other). Handle `single`, `werk-only`, `matrix-only`, and `empty` states gracefully inside the same fixed `1080×720` frame without collapsing frame size.
  - **Tab 3 (`토큰 매트릭스`):** Keep the 4-KPI strip pinned above `.up-scroll`; expand the top 1–2 active harnesses by default (showing their model breakdown and 5-bar trend) so the `1080×720` frame looks well-proportioned on first open instead of leaving an empty void below a collapsed table; make table `thead` sticky inside `.up-scroll`.
  - **Tab 4 (`35일 히트맵`):** Pin harness filter chips, metric toggles (`토큰`/`턴`/`비용`), and scale legend above `.up-scroll`; increase heatmap cell row height from `9px` to `12–14px` (responsive `clamp()` / container-aware sizing) so the 24×35 matrix is proportionate at `1080px` instead of wide and flat; keep the pinned-day strip and 5-card summary row cleanly spaced below.
  - **Tab 5 (`텔레메트리`):** Pin the 6-KPI ribbon (with 7-day sparkline) and range/filter toolbar (`3H`/`24H`/`7D`/`35D`, zero-usage toggle) above `.up-scroll`; keep table `thead` and `tfoot` sticky during vertical scroll; preserve inner horizontal scrolling on narrow viewports (`< 760px`) with zero horizontal overflow on `.usage-pop`, `.up-scroll`, or `.up-token-view`.
  - *Rejected:* Expanding only the outer container while leaving Tabs 1–3 at their old compact heights (leaves awkward empty space in Tabs 1 and 3 and wide-flat cells in Tab 4).
- **Approved visual reference (`(15)=a`, `(20)=ok`):** Follow the owner-approved interactive dark-theme visual mockup committed at `ai-docs/assets/mockups/261203/plan-usage-unified-size/index.html` (with sibling `styles.css` and `app.js`, commit `3cc28f31`).
- **Compatibility tier: T0.** Dashboard frontend CSS/JS asset and browser-test update only; no MCP tools, config schemas, store formats, or cross-version wire contracts change.

## Constraints

- **Implementation manuals (must be read before editing):**
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`): borderless Material tonal dark surfaces, 10px popover radius, `--wb-shadow-hi`, `--z-popovers: 60`, 12.5px dense rows.
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`): event-driven synchronization and bounded waits in tests.
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`): no extra file I/O or layout thrash on interactive tab switches.
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`): maintain T0 compatibility.
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`): keep any user-facing strings localized across all 11 `wsi18n` tables if new keys are introduced.
- **Retire obsolete variable-width layout code structurally (no patchwork):**
  - Remove/retire `.usage-pop` per-layout width overrides (`data-cols="0"` `360px`, `data-layout="wide"` `1200px`, `680px` quota vs `data-layout="token"` `1080px` width divergence) and the split two-segment visibility dance between `up-axis-seg` and `up-token-seg` where superseded by the unified 5-tab strip.
  - Keep `railPopPlace` viewport clamping intact for narrow/short windows (e.g., `720px`, `420px` widths and short viewports) and ensure bottom-bar popover anchoring continues to fit inside the viewport.
- **Test & verification boundary:**
  - Run routine Go and Playwright verification on `w5090` (per project remote-verification policy; tiny focused Node unit tests may run locally).
  - Existing browser tests that asserted old variable widths (`usage-popover.browser.cjs` asserting `680`/`480`/`360px`) must be updated to assert the unified frame contract, while preserving zero-overflow and viewport-containment assertions in `usage-token-matrix.browser.cjs` (`1080`, `720`, `420`), `usage-agy.browser.cjs`, and `usage-footer.browser.cjs`.

## Phases

### Phase 1: Unify Plan Usage Popover Frame and Rebalance Tabs 1–5

1. **Unified frame & header (`usage.css`, `usage-werk.css`, `usage-token-views.css`, `usage-popover.js`, `usage-werk.js`, `dashboard-rail-popovers.js`):**
   - Apply the single fixed viewport-clamped frame (`width: min(1080px, calc(100vw - 16px))`, `height: min(720px, calc(100dvh - 84px))`) to `.rpop.usage-pop` across all 5 tabs and all data states (`wide`, `tabbed`, `single`, `werk-only`, `matrix-only`, `empty`).
   - Retire obsolete `360px` / `680px` / `1200px` width overrides and `data-layout="token"` width flipping; ensure `railPopPlace` does not shift the popover's anchor box when switching tabs.
   - Consolidate the header tab strip into a single unified 5-tab bar inside a non-wrapping `.up-hd`, compacting the sync status pill at narrow container widths, and introduce a pinned non-scrolling header/KPI/toolbar slot above `.up-scroll`.
2. **Per-tab interior layout adaptation (`usage-charts.js`, `usage-popover.js`, `usage-popover-slots.js`, `usage-token-view-a.js`, `usage-token-view-c.js`, `usage-token-view-d.js`, `usage-token-matrix.js`):**
   - **Tabs 1 & 2:** Harmonize SVG chart height floor (`~210px`) and `.up-cpanel` minimum height (`~250px`) across Progress % and Timeline/Gantt so Tab 1 ↔ Tab 2 switching has zero vertical bounce; arrange the lower section into a balanced 2-column split (quota/provider rows + Werk/active sessions) at desktop width, stacking cleanly on narrow viewports.
   - **Tab 3 (Token Matrix):** Pin the 4-KPI strip above `.up-scroll`, default-expand the top 1–2 active harnesses on initial render (still user-collapsible/expandable), and keep `thead` sticky.
   - **Tab 4 (35-Day Heatmap):** Pin harness chips, metric toggles, and legend above `.up-scroll`; increase cell row height (`12–14px` / responsive clamp) for crisp proportion at `1080px` while retaining clean narrow-viewport reflow.
   - **Tab 5 (Telemetry):** Pin the 6-KPI ribbon + sparkline + range/filter toolbar above `.up-scroll`; keep `thead` and `tfoot` sticky in `.up-scroll`, and restrict horizontal table scrolling to narrow widths without overflowing the popover.
3. **Verification & visual comparison:**
   - Run all usage JS unit tests (`usage.test.js`, `usage-slots.test.js`, `usage-werk.test.js`, `usage-render-perf.test.js`, `usage-axis.test.js`) and `GOOS=windows go vet ./...` on `w5090`.
   - Update and run Playwright browser tests (`usage-popover.browser.cjs`, `usage-token-matrix.browser.cjs`, `usage-agy.browser.cjs`, `usage-footer.browser.cjs`) on `w5090`, adding explicit assertions that `.usage-pop` `width`, `height`, `left`, and `top` stay constant (`Δ <= 1px`) across all 5 tabs at desktop (`1440×900`) and clamped viewports (`1120×800`, `720px`, `420px`), with zero horizontal overflow on `.usage-pop`, `.up-scroll`, and `.up-token-view`, and single-row `.up-hd`.
   - Capture screenshots of all 5 live rendered tabs and compare them side-by-side against `ai-docs/assets/mockups/261203/plan-usage-unified-size/index.html` to verify visual alignment with the owner-approved mockup.
