---
title: "플랜 사용량 팝오버 5개 탭 단일 사이즈 통합"
related:
  261201-feat-ws-usage-token-acd-views: predecessor that introduced Tabs 3-5 at 1080px width
  261128-feat-ws-usage-popup-unified-2slot-graph-and-slot-hover-preview: predecessor quota popover layout
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f4494fcd4a6f480c
sage-review-completeness-reviewed: f4494fcd4a6f480c
completed: 2026-12-03
---

# Plan Usage Popover Unified Single-Size Frame Across All 5 Tabs

## Background

The Plan Usage popover (`.rpop.usage-pop`, anchored to the header or bottom-bar handle) currently jumps in width, height, and horizontal anchor position whenever the user switches among its 5 tabs (`진행률 %`, `타임라인 · 간트`, `토큰 매트릭스`, `35일 히트맵`, `텔레메트리`):

- **Width jumps:** `usage.css` and `usage-token-views.css` switch `.usage-pop` width across `360px` (`data-cols="0"`), `680px` (default quota), `1200px` (`data-layout="wide"`), and `1080px` (`data-layout="token"`), controlled by `computePopoverLayout` (`usage-werk.js`) and `drawPopover` (`usage-popover.js`).
- **Height jumps:** `.usage-pop` defines only `max-height` (no fixed `height`), so every tab grows or shrinks to its content height (e.g., Tab 1 fixed `172px` charts vs Tab 2 lane-count-driven Gantt height vs Tab 3 collapsed `~380px` vs Tab 5 expanded `~800px`).
- **Anchor drift:** `railPopPlace` centers header usage popovers on the handle and right-aligns bottom-bar usage popovers to the handle before viewport clamping; both placements can shift the left edge when width changes (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popovers.js#L433-L474`).
- **Header inconsistency:** `.up-hd` splits `up-axis-seg` (Tabs 1–2) and `up-token-seg` (Tabs 3–5) and can wrap onto two rows on mid-width viewports.

Unifying all 5 tabs into a single viewport-clamped fixed frame with balanced per-tab interior layouts eliminates visual jumping while making every tab look deliberate and proportionate.

## Decisions

- **Single fixed viewport-clamped frame (`(13)=a`):** Lock `.rpop.usage-pop` to one consistent dimension across all 5 tabs and all data layouts:
  - Width: `min(1080px, calc(100vw - 16px))` (or matching clamped viewport inset so the popover stays inside the viewport with zero horizontal overflow).
  - Height: `min(720px, calc(100dvh - 84px))` applied as an explicit `height` (not merely `max-height`), paired with `railPopPlace` viewport clamping for shorter viewports.
  - Keep `.up-hd` single-row with a unified 5-tab segmented strip (`[진행률 % | 타임라인 · 간트] · [토큰 매트릭스 | 35일 히트맵 | 텔레메트리]`), compact sync indicator text below narrow container widths (`~780–900px`), and inner horizontal scrolling on `.up-tabs-unified` at ultra-narrow widths (`<= 559px` / `420px`) so the header stays single-row with zero popover overflow while preserving `.up-axis-seg` / `.up-token-seg` group visibility rules (`261201` Decision `(2012)`).
  - Pin `.up-hd` and each tab's top KPI/filter/range strip as non-scrolling flex items; scroll only inside `.up-scroll`.
  - *Rejected:* Compact `760px` unified width (too cramped for the 10-column Telemetry table and 35-day Heatmap); fixing width only while leaving height content-driven (still jumps vertically across tabs).
- **Per-tab interior layout harmony at `1080×720` (`(14)=a`):**
  - **Tabs 1 & 2 (`진행률 %`, `타임라인 · 간트`) (`(24)=a`):** Render the top 2-column chart grid (`.up-cgrid`) full-width with a harmonized SVG height floor (`~210px`, `.up-cpanel` `min-height: 250px`) so switching Tab 1 ↔ Tab 2 never bounces vertically; below the charts, render a balanced 2-column `.up-bottom-split` with Group ① quota/provider rows on the left and the existing full interactive `drawGroup2()` Werk v3 panel (`usage-werk.js` untouched/frozen) alongside the collapsible `.up-sess` active-sessions drawer on the right. Retire `.up-gtabs` (`① / ②` sub-tabs) in favor of `.up-bottom-split` stacking vertically below `~720px`: because frozen `computePopoverLayout()` (`usage-werk.js#L83-L87`) still returns `"wide"` (`>= 1240px`) and `"tabbed"` (`< 1240px`), `usage-popover.js` treats `"wide"` and `"tabbed"` identically (both Group ① and Group ② visible, `werkGroupTab` ignored, no `< 1240px` layout-flip redraw in `onWinResize`, superseding the "restore previously active `.up-gtabs` tab" clause of `261201` Decision `(2012)`). Handle `single`, `werk-only`, `matrix-only`, and `empty` states gracefully inside the same fixed `1080×720` frame without collapsing frame size.
    - *Rejected (`(24)`):* keeping `.up-gtabs` at `< 1240px` (preserves the abrupt `1240px` layout flip); replacing `drawGroup2()` with the mockup's simplified compact credit card (retires shipped `261129` Werk v3 interactive charts/donut and requires bypassing/splitting `usage-werk.js`).
  - **Tab 3 (`토큰 매트릭스`):** Keep the 4-KPI strip pinned above `.up-scroll`; once per page lifetime on first render with active data (before any user row toggle, preserving `261201` Decision `(2006)` module-memory semantics across redraws and reopens), auto-expand up to the top 2 active harnesses with `35d` total `> 0`, ordered by `35d` total descending with canonical `TM_HARNESSES` order breaking ties (1 active expands 1; 0 expands none), showing their model breakdown and 5-bar trend and superseding `261201` Decision `(2006)`'s start-collapsed rule while remaining user-collapsible/expandable; make table `thead` sticky inside `.up-scroll`.
  - **Tab 4 (`35일 히트맵`) (`(25)=a`):** Pin harness filter chips, existing live metric toggles (`총 토큰` / `출력량` / `캐시 읽기`, i.e., `total` / `output` / `cacheRead`), and scale legend above `.up-scroll`; increase heatmap cell row height from `9px` to `12–14px` (responsive `clamp()` / container-aware sizing) so the 24×35 matrix is proportionate at `1080px` instead of wide and flat; keep the pinned-day strip and 5-card summary row cleanly spaced below.
    - *Rejected (`(25)`):* switching to `토큰`/`턴`/`비용` (the `/rail/usage?history=1` `hourly` payload has no per-hour cost field and adding one would expand scope to Go backend/wire changes) or adding a client-side `턴` toggle (unnecessary i18n churn; keeping live `총 토큰`/`출력량`/`캐시 읽기` preserves `261201 (1997)` and `usage-token-matrix.test.js` as a deliberate data-backed delta from the mockup).
  - **Tab 5 (`텔레메트리`):** Pin the 6-KPI ribbon (with 7-day sparkline) and range/filter toolbar (`3H`/`24H`/`7D`/`35D`, zero-usage toggle) above `.up-scroll`; keep table `thead` and `tfoot` sticky during vertical scroll; preserve inner horizontal scrolling on narrow viewports (`< 760px`) with zero horizontal overflow on `.usage-pop`, `.up-scroll`, or `.up-token-view`.
  - *Rejected:* Expanding only the outer container while leaving Tabs 1–3 at their old compact heights (leaves awkward empty space in Tabs 1 and 3 and wide-flat cells in Tab 4).
- **Approved visual reference (`(15)=a`, `(20)=ok`):** Follow the owner-approved interactive dark-theme visual mockup committed at `ai-docs/assets/mockups/261203/plan-usage-unified-size/index.html` (with sibling `styles.css` and `app.js`, commit `3cc28f31`), with two owner-confirmed deliberate deltas: `(24)=a` (full interactive `drawGroup2()` Werk v3 panel + collapsible `.up-sess` drawer instead of the mockup's simplified compact Werk summary card) and `(25)=a` (live `총 토큰` / `출력량` / `캐시 읽기` heatmap metric toggles instead of the mockup's `토큰` / `턴` / `비용`).
- **Compatibility tier: T0.** Dashboard frontend CSS/JS asset and browser-test update only; no MCP tools, config schemas, store formats, or cross-version wire contracts change.
- **File-size budget & frozen >40 KiB files (`announced`, auto-confirmed):** Per `261201-feat-ws-usage-token-acd-views` Decision `(2009)` and commit `1639522a`, every new or modified JS/CSS file stays strictly below 40,960 B. Keep `usage-werk.js` (61,754 B) and `dashboard-rail-popovers.js` (76,444 B) unmodified: `railPopPlace` (`dashboard-rail-popovers.js#L433-L474`) already computes `left`, `top`, and `maxHeight` from `el.offsetWidth`/`el.offsetHeight`, which stay invariant once `.rpop.usage-pop` locks to a single fixed `width` and `height`. **Supersedes `1639522a` and `261201` Decision `(2007)` for `usage-charts.js` only:** `usage-charts.js` is now 39,493 B (1,467 B headroom below 40,960 B), so its SVG height-floor edit is permitted strictly within that headroom (`< 40,960 B`). *Rejected:* editing `usage-werk.js` or `dashboard-rail-popovers.js` in place (violates the 40,960 B budget and `1639522a` freeze).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Implementation manuals (must be read before editing):**
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`): borderless Material tonal dark surfaces, 10px popover radius, `--wb-shadow-hi`, `--z-popovers: 60`, 12.5px dense rows.
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`): event-driven synchronization and bounded waits in tests.
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`): no extra file I/O or layout thrash on interactive tab switches.
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`): maintain T0 compatibility.
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`): keep any user-facing strings localized across all 11 `wsi18n` tables if new keys are introduced.
- **Retire obsolete variable-width layout code structurally (no patchwork):**
  - Remove/retire `.usage-pop` per-layout width overrides (`data-cols="0"` `360px`, `data-layout="wide"` `1200px`, `680px` quota vs `data-layout="token"` `1080px` width divergence), the obsolete `.up-gtabs` (`① / ②` sub-tab bar, per `(24)=a`), and the split two-segment layout styling between `up-axis-seg` and `up-token-seg` where superseded by the unified 5-tab strip (keeping `.up-axis-seg` / `.up-token-seg` group visibility logic for `werk-only`, `matrix-only`, `single`, and `empty` states).
  - Keep `railPopPlace` viewport clamping intact for narrow/short windows (e.g., `720px`, `420px` widths and short viewports) and ensure bottom-bar popover anchoring continues to fit inside the viewport.
- **Test & verification boundary:**
  - Run routine Go and Playwright verification on `w5090` (per project remote-verification policy; tiny focused Node unit tests may run locally).
  - Update existing tests that asserted old variable widths or `.up-gtabs` (`usage-popover.browser.cjs` asserting `680`/`480`/`360px`, `usage-werk.test.js` asserting `tabbed`/`.up-gtabs` and `1200px` wide layout) to assert the unified frame and `.up-bottom-split` contract, while preserving all Werk v3 chart/donut tests, `usage-token-matrix.test.js` (`total`/`output`/`cacheRead` heatmap metrics), and zero-overflow / viewport-containment assertions in `usage-token-matrix.browser.cjs` (`1080`, `720`, `420`), `usage-agy.browser.cjs`, and `usage-footer.browser.cjs`.

## Prior Decisions

- 3cc28f31 (2026-12-03, commit): "Owner settled (13)=a (fixed 1080x720 viewport-clamped unified frame), (14)=a (harmonized Tabs 1-5 internal layouts), and (15)=a (interactive visual mockup first)." — bearing: supports
- 261201-feat-ws-usage-token-acd-views (2026-12-01, Decisions (2009)): "Every new or modified JS, CSS and Go file stays strictly below 40,960 B." — bearing: constrains
- 1639522a (2026-11-29, commit): "usage-werk.js and usage-charts.js were already >40 KiB; do not modify them." — bearing: constrains (`usage-werk.js` is 61,754 B and stays untouched; explicitly superseded for `usage-charts.js` only, now 39,493 B, strictly <40,960 B)
- fc5b2215 (2026-11-30, commit): "Chose classic-script closure module usage-token-matrix.js concatenated before usage-popover.js in usageScriptFiles instead of a standalone module" — bearing: constrains
- 261128-feat-ws-usage-popup-unified-2slot-graph-and-slot-hover-preview (2026-11-28, Result (d35da3755)): "Hovering or keyboard-focusing an inactive slot pill toggles CSS classes/attributes only" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/usage.css, usage-token-views.css, usage-popover.js, usage-charts.js, token view modules and testdata/usage-*.browser.cjs |
| scope.surface | internal | dashboard asset layout and existing browser tests; no exported API change planned |
| scope.new_public_symbol | no | none in Phase 1 |
| scope.new_type_contract | no | existing DOM layout changes; no payload or persistence changes planned |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/usage*.test.js and testdata/usage-{popover,token-matrix,agy,footer}.browser.cjs exist |
| complexity.reuse_points | confirmed | computePopoverLayout in assets/usage-werk.js#L83-L87; drawPopover in assets/usage-popover.js#L145-L177; railPopPlace in assets/dashboard-rail-popovers.js#L421-L474; existing token renderers |
| complexity.side_effect_risk | moderate | shared positioning and resize paths affect both header and bottom-bar anchors and all data layouts |
| risk.correctness | moderate | explicit height must coexist with anchor-dependent maxHeight and nested scroll containment |
| risk.fit | high | five-tab header, pinned controls and dense tables must fit 420px and short viewports while matching the approved mockup |
| risk.test | high | existing width assertions change and new cross-tab geometry checks must cover both anchors, all layouts and short windows |
| risk.security_or_contract | low | Phase 1 changes frontend layout only; no auth, account-switch payload, network endpoint or persisted data change is proposed |

## Phases

### Phase 1: Unify Plan Usage Popover Frame and Rebalance Tabs 1–5

1. **Unified frame & header (`usage.css`, `usage-werk.css`, `usage-token-views.css`, `usage-popover.js`):**
   - Apply the single fixed viewport-clamped frame (`width: min(1080px, calc(100vw - 16px))`, `height: min(720px, calc(100dvh - 84px))`) to `.rpop.usage-pop` across all 5 tabs and all data states (`wide`, `tabbed`, `single`, `werk-only`, `matrix-only`, `empty`).
   - Retire obsolete `360px` / `680px` / `1200px` width overrides, `data-layout="token"` width flipping, `.up-gtabs` (`① / ②` sub-tabs, per `(24)=a`), and the `< 1240px` `wide`/`tabbed` flip in `usage-popover.js` (`drawPopover` treats `"wide"` and `"tabbed"` identically with both Group ① and Group ② visible and `werkGroupTab` ignored; `onWinResize` no longer redraws on crossing `1240px`); keep `dashboard-rail-popovers.js` (76,444 B) and `usage-werk.js` (61,754 B) untouched while verifying `railPopPlace` does not shift the popover's anchor box when switching tabs.
   - Consolidate the header tab strip into a single unified 5-tab bar (`.up-tabs-unified` wrapping `.up-axis-seg`, divider, and `.up-token-seg` to preserve `261201 (2012)` group visibility) inside a non-wrapping `.up-hd`, compacting the sync status pill at narrow container widths (`~780–900px`) and allowing inner horizontal scroll on `.up-tabs-unified` at ultra-narrow widths (`<= 559px` / `420px`); introduce a pinned non-scrolling header/KPI/toolbar slot above `.up-scroll`.
2. **Per-tab interior layout adaptation (`usage-charts.js`, `usage-popover.js`, `usage-popover-slots.js`, `usage-token-view-a.js`, `usage-token-view-c.js`, `usage-token-view-d.js`, `usage-token-matrix.js`):**
   - **Tabs 1 & 2 (`(24)=a`):** Harmonize SVG chart height floor (`~210px`) and `.up-cpanel` minimum height (`~250px`) across Progress % and Timeline/Gantt (keeping `usage-charts.js` strictly `< 40,960 B`) so Tab 1 ↔ Tab 2 switching has zero vertical bounce; render `.up-cgrid` full-width on top and arrange the lower section into a balanced 2-column `.up-bottom-split` (left: Group ① quota/provider rows; right: full existing `drawGroup2()` Werk v3 panel + collapsible `.up-sess` active-sessions drawer) at desktop/compact widths, stacking vertically below `~720px`.
   - **Tab 3 (Token Matrix):** Pin the 4-KPI strip above `.up-scroll`, auto-expand up to the top 2 active harnesses (`35d` total `> 0`, ordered by `35d` total descending with `TM_HARNESSES` order breaking ties) once per page lifetime on first render before any user toggle (still user-collapsible/expandable, pinned in unit/browser tests), and keep `thead` sticky.
   - **Tab 4 (35-Day Heatmap) (`(25)=a`):** Pin harness chips, existing live metric toggles (`총 토큰` / `출력량` / `캐시 읽기`), and legend above `.up-scroll`; increase cell row height (`12–14px` / responsive clamp) for crisp proportion at `1080px` while retaining clean narrow-viewport reflow.
   - **Tab 5 (Telemetry):** Pin the 6-KPI ribbon + sparkline + range/filter toolbar above `.up-scroll`; keep `thead` and `tfoot` sticky in `.up-scroll`, and restrict horizontal table scrolling to narrow widths without overflowing the popover.
3. **Verification & visual comparison:**
   - Run all usage JS unit tests (`usage.test.js`, `usage-slots.test.js`, `usage-werk.test.js`, `usage-render-perf.test.js`, `usage-axis.test.js`, `usage-trend.test.js`, `usage-token-matrix.test.js`; all under `agents-plugin-tool/internal/wsdashboard/`) and `GOOS=windows go vet ./...` on `w5090`, updating `usage-werk.test.js` for `.up-gtabs` retirement and unified sizing while keeping all Werk v3 visualization tests and modified-file `< 40,960 B` size guards green.
   - Update and run Playwright browser tests (`usage-popover.browser.cjs`, `usage-token-matrix.browser.cjs`, `usage-agy.browser.cjs`, `usage-footer.browser.cjs`) on `w5090`, adding explicit assertions that `.usage-pop` `width`, `height`, `left`, and `top` stay constant (`Δ <= 1px`) across all 5 tabs at desktop (`1440×900`) and clamped viewports (`1120×800`, `720px`, `420px`), with zero horizontal overflow on `.usage-pop`, `.up-scroll`, and `.up-token-view`, and single-row `.up-hd`.
   - Capture screenshots of all 5 live rendered tabs and compare them side-by-side against `ai-docs/assets/mockups/261203/plan-usage-unified-size/index.html` to verify visual alignment with the owner-approved mockup (accounting for the deliberate owner-confirmed deltas `(24)=a` and `(25)=a`).

### Result (b942e3ea) - 2026-12-03

- **What landed:**
  - **Unified fixed frame & single-row header (`a07108a5`):** Locked `.rpop.usage-pop` to `width: min(1080px, calc(100vw - 16px))` and `height: min(720px, calc(100dvh - 84px))` (with `railPopPlace` viewport clamping preserved) across all 5 tabs and data layouts; retired `360px` / `680px` / `1200px` and `[data-layout="token"]` width overrides; wrapped `.up-axis-seg` + `.up-tab-sep` + `.up-token-seg` inside a single-row `.up-tabs-unified` bar with `@container usage-pop` sync label collapse (`<= 820px`) and inner tab horizontal scroll (`<= 559px`); added the non-scrolling `.up-pinned` slot above `.up-scroll`; retired `.up-gtabs` and normalized frozen `computePopoverLayout()` `"tabbed"` → `"wide"` in `usage-popover.js` so `< 1240px` resize no longer flips layout; arranged Tabs 1–2 into top full-width `.up-charts` (harmonized `210px` SVG height floor in `usage-charts.js`, `250px` `.up-cpanel` min-height) over a 2-column `.up-bottom-split` (`.up-col1`/`.up-grp1` left, full interactive `drawGroup2()` Werk v3 panel + collapsible `.up-sess` drawer right per `(24)=a`, stacking below `720px`). Frozen `usage-werk.js` and `dashboard-rail-popovers.js` remained untouched.
  - **Tabs 3–5 interior adaptation (`8be4d37f`):** Wired `.up-pinned` in `usage-token-matrix.js`; Tab 3 pins its 4-KPI strip and header, keeps `thead`/`tfoot` sticky inside `.up-tv-table-wrap`, and performs once-per-page-lifetime auto-expansion of up to the top 2 active harnesses (`35d > 0`, descending, canonical `TM_HARNESSES` tie-break); Tab 4 pins harness chips, preserved live `total`/`output`/`cacheRead` metric toggles (per `(25)=a`), and scale legend while raising heatmap cell row height to `clamp(12px, 1.35cqi, 14px)` (stepping down on narrow containers); Tab 5 pins the 6-KPI ribbon + sparkline + pricing disclaimer + range/filter toolbar above `.up-tv-d-table-wrap` with sticky `thead`/`tfoot` and confined narrow-width horizontal scroll while preserving keyed DOM reuse.
  - **Unit & browser tests (`da89cddb`, `cce1463c`):** Updated unit assertions and added Tab 3 auto-expand coverage (0/1/3+ active, tie-break, lifetime persistence); updated `usage-{popover,agy,footer,token-matrix}.browser.cjs` (including restoring missing `window.WsTextFile` fixture stubs and session liveness fields in source-only harnesses) and added explicit 5-tab cross-geometry (`Δ <= 1px`), viewport/bottom-bar containment, single-row `.up-hd`, `.up-pinned` ownership, and zero-overflow checks across `1440×900`, `1120×800`, `720×800`, `420×800`, and `1280×560`.
  - **Lite review fix (`8f6d5823`, `b942e3ea`):** Resolved the single Important review finding by keeping `.up-grp2`/`.up-col2` visible in the CLI-only `single` layout so the `.up-ph` provider setup placeholder and `.up-w-ghost` account-settings CTA remain visible and clickable, verified in both `usage-werk.test.js` and `usage-token-matrix.browser.cjs`.
- **Verification:**
  - Local Node unit tests (`usage{,-slots,-werk,-axis,-trend,-token-matrix}.test.js`): 58/58 passed; `usage-render-perf.test.js`: 7/8 passed (only pre-existing unrelated `dashboard.css` Bundle A Item 2 fails).
  - Remote `w5090` final gate: `GOOS=windows go vet ./...` exit 0; `go test -race -count=1 -v ./internal/wsdashboard -run "^TestUsageTokenMatrixBrowser$"` PASS (`24.80s`); `go test -race -count=1 ./internal/wsdashboard -run "Usage|Asset"` PASS (`76.79s`); standalone `usage-popover.browser.cjs`, `usage-agy.browser.cjs`, and `usage-footer.browser.cjs` (all 16 theme/width/variant combos) PASS.
  - Visual comparison: captured all 5 live rendered tabs (`1080×720 @ 352,151`, `Δ = 0px` across Tabs 1–5) and inspected side-by-side against `ai-docs/assets/mockups/261203/plan-usage-unified-size/index.html` — match across all 5 tabs accounting for owner-confirmed deltas `(24)=a` and `(25)=a`.
  - Constraints: all 19 modified files strictly `< 40,960 B` (largest: `usage-charts.js` `39,533 B`), LF-only, `git diff --check` clean, no `:has(` in CSS, `usage-werk.js` and `dashboard-rail-popovers.js` untouched.
- **Decisions:**
  - Used explicit `data-split="1|2"` on `.up-bottom-split` instead of CSS `:has()` to preserve the `usage-slots.test.js` selector guard; used canonical `--wb-line` border token.
  - Stubbed `window.WsTextFile` directly inside the three source-only standalone browser fixtures (`usage-{popover,agy,footer}.browser.cjs`) rather than adding a defensive guard in production `dashboard-composer-textfiles.js`.
