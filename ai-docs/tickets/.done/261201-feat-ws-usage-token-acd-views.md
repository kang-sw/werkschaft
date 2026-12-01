---
title: "사용량 팝오버에 토큰 누적 사용량 3종 보기(매트릭스·35일 히트맵·텔레메트리) 추가"
related:
  261129-feat-ws-werk-v3-responsive-usage-popover-and-3h-buckets: "context: owns the responsive popover layout (`computePopoverLayout`, `data-layout`) this ticket extends without editing `usage-werk.js`"
  261128-feat-ws-usage-popup-unified-2slot-graph-and-slot-hover-preview: "context: owns the progress/timeline mode tabs kept unchanged here"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 162cd1c3fb9f901c
sage-review-design-reviewed: 162cd1c3fb9f901c
completed: 2026-12-01
---

# Add three token cumulative usage views to the Usage popover

## Background

The Plan Usage popover (`.usage-pop`) has two exclusive body modes, `progress`
and `timeline`, selected from the `.up-axis-seg` tabs in the `.up-hd` header.
Commits `5161a7552`, `fc5b2215b` and `4a345cbbb` added a 5-harness 1H×35d token
usage store (wsmeta `harness_token_usage_buckets`, RAM-first in
`planUsageStore.tokenBuckets`) and an additive `tokenMatrix` member on
`/rail/usage?history=1`, rendered as a `.up-tm` block stacked under the
progress/timeline body (`usage-token-matrix.js`). That stacked block crowds the
quota views and cannot show the hourly density or rolling-window telemetry the
owner wants.

The owner approved a visual mockup at
`ai-docs/assets/mockups/261201/usage-token-matrix/` (`index.html`,
`styles.css`, `data.js`, `app.js`) with four variants, and chose variants A, C
and D (not B) as three first-class popover views selected from the header.
This ticket adds the payload those views need, the header selector, and the
three views, and removes the stacked `.up-tm` block.

## Decisions

- **(1995)=a, owner-confirmed.** Present token cumulative usage as views
  selected from the Usage popover header, built from the approved mockup
  variants A, C and D. Variant B (stacked timeline) is excluded.

- **(1997), owner-confirmed.** Keep the existing two mode tabs
  `[ 진행률 % | 타임라인 · 간트 ]` unchanged and place a second, visually
  separate segmented group one gap to their right with three token views:
  `토큰 매트릭스` (variant A), `35일 히트맵` (variant C), `텔레메트리`
  (variant D). The five options form one exclusive mode. Selecting a token view
  replaces the whole popover body (progress/timeline charts, group rows and
  Werk group tabs hidden); selecting progress or timeline restores it. The
  stacked `.up-tm` block is removed from the progress/timeline body.
  - Variant A: 4-card KPI strip (`총 누적 토큰`, `전체 캐시 적중률`,
    `최근 3H 페이스`, `주간 최다 하네스`), 5-harness × 4-window
    (`3H · 24H · 7D · 35D`) tonal matrix with token-composition bars,
    click-to-expand per-model table and 5-week mini bars per harness.
  - Variant C: 35-day × 24-hour (840-bucket) density heatmap with harness
    chips, metric switcher (`총 토큰 · 출력량 · 캐시 읽기`), hover tooltips,
    click-to-pin day summary strip, and five harness cards comparing 3H rolling
    vs 7D cumulative with the cache hit percentage.
  - Variant D: slim 7D trend ribbon with 7 daily mini bars, range pills
    (`3H · 24H · 7D · 35D`), sortable columns (`입력 · 출력 · 캐시 읽기 ·
    캐시 쓰기 · 합계`), expandable model sub-rows, and a zero-usage harness
    visibility toggle.

The items below are auto-confirmed technical decisions settled under the
owner's settlement-autonomy preference (`pref.ticket-settlement-autonomy`,
`pref.discussed-means-ready`).

- **(1999) Compatibility tier T0, additive payload only.** Phase 1 adds fields
  to the existing `tokenMatrix` member of `/rail/usage?history=1` and changes
  no existing field, wsmeta schema (`SchemaVersion` stays 1), bucket storage or
  retention. The dashboard JS is embedded in the daemon binary
  (`agents-plugin-tool/internal/wsdashboard/pages.go#L32`). An older cached
  page can still read the response and uses only legacy fields
  (`agents-plugin-tool/internal/wsdashboard/assets/usage-token-matrix.js`). Rejected: a new endpoint for hourly data - one more request path and
  poll for the same RAM snapshot.

- **(2000) Rolling windows are hour-bucket aligned and computed server-side.**
  Each harness view gains `rolling` with keys `3h`, `24h`, `7d`, `35d`; each
  entry is `{startMs, endMs, totals, models}` covering exactly N 1H buckets
  ending with the current (partial) hour bucket: `endMs = hourStart + 1H`,
  `startMs = endMs - N·1H`, N = 3, 24, 168, 840. `models` uses the existing
  `tokenMatrixModelAgg.sortedModels` ordering (total desc, model asc,
  `agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go#L398-L415`). All views read window
  totals from `rolling`, never re-summing the hourly grid for them, so A, C and
  D agree to the token. Over client-side summing of `hourly` - per-model
  rolling breakdowns need model detail the compact grid deliberately omits.
  Over the existing reset-aligned `totals7d` for the 7D column - the four
  pills must share one rolling definition; reset-aligned weeks stay only in the
  variant A 5-week mini bars (from `weeklyWindows`, with the existing
  `seven_day`/`utc_week` anchor pill).

- **(2001) Compact sparse hourly grid.** The payload gains top-level
  `hourlyStart` (`hourStart - 839·1H`) and `hourlyCount` (840), and each
  harness view gains `hourly`: an ascending array of
  `[offset, input, output, cacheRead, cacheWrite, turns]` rows with
  `offset = (bucketStart - hourlyStart) / 1H` in `[0, 839]`, summed across
  models and accounts, all-zero buckets omitted, and `[]` for a harness with
  none. The 841st retained bucket that the 35-day retention cutoff can still
  hold is outside the grid and outside `rolling.35d`; existing `totals35d`
  keeps its cutoff semantics unchanged. Over object rows or per-model hourly
  data - the five canonical harnesses contribute up to 5 × 840 positional rows
  on the loopback 5-minute poll. Byte size depends on counter widths and
  any additional payload harnesses
  (`agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go#L47-L53`,
  `agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go#L484-L508`,
  `agents-plugin-tool/internal/wsdashboard/assets/usage-popover.js#L675`).

- **(2002) Canonical roster.** Views render exactly the five canonical
  harnesses in fixed order Claude, Codex, AgY, Werk, Pi (keys `claude`,
  `codex`, `agy`, `werk`, `pi-rpc`, matching the existing `TM_HARNESSES`
  order. Go's `tokenMatrixCanonicalHarnesses` has the same members with Pi
  before Werk
  (`agents-plugin-tool/internal/wsdashboard/assets/usage-token-matrix.js#L5-L11`,
  `agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go#L24-L30`)). Non-canonical harness keys in the
  payload are ignored by the views. Over rendering every payload key - the
  roster is a cross-view invariant and unknown keys have no badge or color.

- **(2003) Local browser timezone for display, UTC buckets on the server.**
  The server keeps UTC epoch 1H buckets. The client maps each `hourly` row to
  the local day and hour of its bucket start (`Date` local getters), so a
  non-hour offset places a bucket in the local hour containing its start and a
  DST fall-back hour sums into the same cell. The heatmap shows the 35 local
  calendar days ending with today (columns) × local hours 0-23 (rows); cells
  outside grid coverage (future hours of today, hours before `hourlyStart`)
  render a distinct no-data state, not zero. A local hour that no UTC bucket
  start maps to (the skipped hour of a DST spring-forward day) also renders
  the no-data state; a covered hour with no usage renders the zero state.
  Variant D's ribbon shows the 7
  local calendar days ending with today. Date and weekday labels use
  `Intl.DateTimeFormat(locale())`. Over a fixed KST offset as in the mockup -
  the dashboard runs in the user's own timezone.

- **(2004) View metrics.** Total = input + output + cacheRead + cacheWrite.
  Cache hit % = cacheRead / (cacheRead + cacheWrite + input), shown as
  unavailable when the denominator is 0 (existing `tmCacheHitPercent`
  formula). Variant A pace: rolling 3h total, per-hour rate `3h/3`, delta vs
  `24h/24` as a signed percentage (0 when the 24h rate is 0). Weekly top
  harness: highest `rolling.7d` total with its share of the 7d sum. Variant C
  cards label the cache hit % of `rolling.7d` as the savings figure, and their
  model line shows the top `rolling.7d` model. Token counts use the existing
  compact `formatMatrixTokens`; exact values go to `title` via
  `toLocaleString(locale())`.

- **(2005) Zero-usage harnesses.** All views keep zero-usage harnesses visible
  and dimmed by default. Variant D's toggle hides them; variants A and C have
  no toggle. A zero harness row in A expands to an empty-state line.

- **(2006) Interaction details.** Variant D's sort applies to harness rows and,
  within each harness, to its model sub-rows; default `total` descending,
  clicking the active column flips direction. The model checkbox sets every
  harness's expansion; a harness row click toggles only that harness. Variant
  C's harness chip and card clicks select one harness or return to all;
  clicking a heatmap cell pins its local day (default today). Variant A rows
  start collapsed. View-local state (expansions, pinned day, metric, range,
  sort, zero toggle) lives in module memory for the page lifetime, like the
  existing `mode`; nothing is persisted.

- **(2007) Header semantics and chrome.** The new group reuses the existing
  segmented-pill semantics (`role="tablist"`, buttons `role="tab"` with
  `aria-selected` and `data-v`) so `setMode` drives all five buttons; mode
  values are `progress`, `timeline`, `matrix`, `heatmap`, `telemetry`; the
  default stays `progress`. Over converting both groups to `radiogroup` - it
  would change the shipped tabs' semantics and their tests for no user-visible
  gain. While a token view is active, the legend button is hidden and an open
  legend closes, and `.up-gtabs` stays hidden. When `tokenMatrix` is absent, a
  token view shows the existing `tmEmpty` message. Because the frozen
  `usage-charts.js` and the legend renderer treat any non-`progress` `mode`
  as timeline, every `drawCharts` and `renderLegend` call (from `setMode`,
  `drawPopover` and the ResizeObserver paths) runs only while `mode` is
  `progress` or `timeline`, and a token view hides `.up-col1` and `.up-col2`
  themselves, not only `.up-body-grid`, so the `col1.hidden`-keyed resize
  paths skip chart work. When a refresh leaves no Group ①, Group ② or token
  data, the existing `empty` layout wins: the popover shows its
  `notLoggedIn` state with no header groups, the active mode stays in memory,
  and the token view returns when data does.

- **(2012) Header group visibility across the 261129 layouts.** The 261129
  rule stays for the quota body: the progress/timeline group and legend show
  only where Group ① is visible (`wide`, `single`, `tabbed` with the Group ①
  tab). This ticket adds:
  - The token group shows whenever `hasTokenMatrixData()` is true or a token
    view is active, in every layout except `empty`; with no token data and
    no active token view it is hidden, and the `empty` layout is unchanged
    (see (2007) for an active token view whose data all disappears).
  - While a token view is active, the progress/timeline group shows in every
    layout that has Group ① or Group ② data and is the way back: either
    button restores the quota body with that mode and the previously active
    `.up-gtabs` tab, after which the 261129 rule applies again (in
    `werk-only`, or `tabbed` with the Group ② tab, the group hides).
  - In the `matrix-only` layout (no Group ①/② data, token data present),
    which today shows only `.up-tm`, the effective view is `matrix` whenever
    the stored mode is `progress` or `timeline`; the progress/timeline group
    stays hidden.
  - The selection invariant is one active mode value of the five; at most
    one visible button is selected (none when the quota body shows in a
    layout that hides the progress/timeline group).
  Over always showing the progress/timeline group - it would override the
  landed 261129 contract in `werk-only` and Group ② tabs, where it has no
  effect on the shown body.

- **(2008) Popover width.** A token view sets `data-layout="token"` on the
  popover from `usage-popover.js` after `computePopoverLayout` runs, with width
  `min(1080px, calc(100vw - 16px))`. Inner layouts adapt through the existing
  `usage-pop` container (`container-type: inline-size`) with queries at 720px,
  559px and 420px so no view overflows horizontally; the variant D table
  scrolls horizontally inside its own wrapper below 559px rather than the
  popover. Over editing `computePopoverLayout` - it lives in `usage-werk.js`,
  frozen by `1639522a`.

- **(2009) Module and file layout under the 40 KiB budget.** Every new or
  modified JS, CSS and Go file stays strictly below 40,960 B. `usage-werk.js`
  (already above it) stays untouched. `usage.css` (48,675 B before this
  ticket) is modified, so it must end strictly below 40,960 B: deleting the
  `.up-tm*` block alone leaves about 41.4 KB, so the Werk v3 block
  (`/* ---- Group 2 Werk v3 Visualization (.up-w-*) ... */`, which becomes the
  file's tail once the token block is gone) moves verbatim into a new
  `usage-werk.css` concatenated immediately after `usage.css`, preserving the
  cascade order exactly. Over a shrink-only exemption for `usage.css` - the
  owner's budget names every modified file, and moving the tail block is
  order-preserving and mechanical.
  `usage-token-matrix.js` keeps the shared token helpers (roster, totals math,
  formatting, cache hit, tooltip positioning) and gains the view shell
  (payload adapters, active-view dispatch, empty state); its `.up-tm` chart
  and table renderer is deleted. Each view is its own classic-script closure
  file - `usage-token-view-a.js`, `usage-token-view-c.js`,
  `usage-token-view-d.js` - inserted in `usageScriptFiles` after
  `usage-token-matrix.js` and before `usage-popover.js`, and mirrored in the
  `jank_sourcemap_test.go` list. View CSS lives in a new
  `usage-token-views.css` (split further, e.g. `usage-token-views-c.css`, if it
  nears the budget), concatenated after `usage-werk.css`. Wire the usage
  stylesheets like `dashboardStyleFiles`: a `usageStyleFiles` list
  (`usage.css`, `usage-werk.css`, `usage-token-views.css`, ...) resolved by
  `readDashboardSource` for the name `usage.css`, so the `pages.go` CSS
  assembly and every reader of `usage.css` get the joined bundle; extend the
  `//go:embed` pattern to the new `usage-*.css` files; and add the
  `'wsdashboard/usage.css': ['pages.go', 'usageStyleFiles']` mapping in
  `testdata/asset-source.cjs` so `readAssetSource('wsdashboard', 'usage.css')`
  fixtures load the bundle. Node tests that read `assets/usage.css` directly
  (`usage-werk.test.js`, `usage-render-perf.test.js`, `usage.test.js`'s `:has(`
  guard) switch to the joined bundle so their transition and `:has(` guards
  cover the new files. The shell keeps `hasTokenMatrixData()`, which
  `computePopoverLayout` in the frozen `usage-werk.js` calls, and replaces the
  `drawTokenMatrix`, `flushTokenMatrixCharts` and `tmPeriodMode` references
  in `usage-popover.js` with the shell's draw and flush entry points. The `.up-tm*` rules are
  deleted from `usage.css`; any token color custom properties they define
  (`--tm-cr`, `--tm-cw`, `--tm-in`, `--tm-out`) move to the new CSS. View
  i18n key maps live in the view files (calling `window.wsT` directly), not in
  `usage.js`, which gains only the three mode labels. Locale tables under
  `internal/wsi18n/tables/` are data files outside the size guard's
  extensions and take additive keys. Over one large token-view file - it
  would cross 40 KiB.

- **(2010) Performance.** `/rail/usage` keeps reading `tokenMatrix` from RAM
  with zero disk I/O; Phase 1 adds no store, file or flush. On the client, a
  data refresh while the popover is hidden or showing progress/timeline builds
  no token-view DOM; the active token view draws on selection, on popover open
  and on refresh while visible. The heatmap uses one delegated pointer handler
  on its grid (not one per cell), rAF-coalesced, with `translate3d` tooltip
  placement; control changes inside a view rebuild only that view's body.
  Styling follows `ai-docs/manuals/dashboard-style.md`: borderless tonal
  surfaces, `--wb-*` tokens and `color-mix()` washes, no `:has(` selector, no
  continuous animation.

- **(2011) i18n.** Every user-visible string in the header group and the three
  views is a `js.usage.*` key present in all 11 locale tables (`de`, `en`,
  `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), reusing
  existing `tm_*` keys where the text matches. `ko` uses the mockup's Korean
  text, except labels that contradict a decision here: the variant A 7D
  column reads as a rolling window (e.g. `7D (최근 7일)`), not the mockup's
  `7D (현재 주간)`, per (2000).

## Constraints

- Out of scope: mockup variant B; removing or changing existing `tokenMatrix`
  fields (`buckets3h`, `totals7d`, `models7d`, `weeklyWindows`, ...) even where
  the new views stop reading them; changes to the token store, retention,
  flush or harness normalization; persisting view selection; editing
  `usage-werk.js` or `usage-charts.js`.
- The progress and timeline views must render exactly as before apart from
  the removed `.up-tm` block.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 03ba3fcd8 (2026-12-01, commit): "Merged 4-variant visual mockup for usage-token-matrix (ai-docs/assets/mockups/261201/usage-token-matrix/*) after Art Lead CLEAR so it can be mounted live on the whiteboard via wb:panel src=." — bearing: supports
- fc5b2215b (2026-11-30, commit): "Chose classic-script closure module usage-token-matrix.js concatenated before usage-popover.js in usageScriptFiles instead of a standalone module" — bearing: supports
- 5161a7552 (2026-11-30, commit): "/rail/usage?history=1 reads tokenMatrix strictly from RAM with zero disk I/O." — bearing: constrains
- 1639522a9 (2026-11-29, commit): "Popover split: new usage-popover-slots.js between usage-werk.js and usage-popover.js in usageScriptFiles (pages.go, jank_sourcemap_test.go list)." — bearing: constrains
- 28640f50a (2026-11-29, commit): "wide >=1240px 2-column 1200px, tabbed <1240px 680px, single CLI-only 680px with recessed Group 2 setup card, werk-only 680px, empty 360px" — bearing: constrains
- a7d3b91d8 (2026-11-28, commit): "inactive slot hover/focus cached preview with zero-re-render class toggling and zero live probing" — bearing: constrains
- 261129-feat-ws-werk-v3-responsive-usage-popover-and-3h-buckets (2026-11-29, Phase 2): "Scope Group ① header controls (`[Progress % | Timeline]` and `?` legend) to views where Group ① is visible" — bearing: constrains; kept for the quota body, extended for token views by (2012)
- 4a345cbbb (2026-11-30, commit): "Owner approved ((10)=a, (11)=a) 5-harness (claude/codex/agy/pi-rpc/werk) 1H x 35d token usage matrix ... with 7D weekly 4-5w default + 3H rolling toggle in Plan Usage popover" — bearing: the store and payload stand; its stacked `.up-tm` 7D/3H toggle UI is superseded by owner decision (1997)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `plan_usage_token_matrix.go`, `assets/usage-popover.js`, three new view scripts, CSS, i18n tables and tests |
| scope.surface | cross-module | Additive `/rail/usage?history=1` fields consumed by the classic dashboard usage bundle |
| scope.new_public_symbol | no | The plan adds JSON fields and closure-local renderers, with no new exported Go or JavaScript symbol |
| scope.new_type_contract | yes | `rolling` entries and positional `hourly` rows extend the Go-to-JavaScript JSON contract |
| scope.test_surface | existing | `plan_usage_token_matrix_test.go`, `usage-token-matrix.test.js`, `usage_token_matrix_browser_test.go` and its fixture |
| complexity.reuse_points | confirmed | `tokenMatrixModelAgg.sortedModels`, `formatMatrixTokens`, `tmCacheHitPercent`, `computePopoverLayout`, `usageScriptFiles` |
| complexity.side_effect_risk | moderate | The existing locked aggregation and shared popover draw lifecycle both gain work |
| risk.correctness | high | Inclusion boundaries, sparse offsets and local day/hour mapping across DST must agree with server totals |
| risk.fit | high | Five exclusive modes must fit the existing responsive header, empty layouts and classic-script bundle |
| risk.test | high | Existing Go, Node and opt-in Chromium fixtures must cover boundaries, timezone cases, layouts and visibility |
| risk.security_or_contract | moderate | Preserve all legacy wire members and omission behavior while adding JSON shapes and asset wiring |

## Phases

### Phase 1: Additive rolling-window and hourly-grid payload

Extend `tokenMatrixView` in
`agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go` (or a new
sibling file if the file would near 40 KiB) per (2000) and (2001): compute the
current hour bucket with `wsmeta.FloorHarnessBucketStart(nowMs)`, add
`rolling` and `hourly` to `tokenMatrixHarnessView` and `hourlyStart` /
`hourlyCount` to `tokenMatrixPayload`, under the existing lock. Extend the
per-harness aggregation pass and preserve the single scan of the RAM
`tokenBuckets` map that groups active buckets
(`agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go#L479-L545`). Canonical harnesses with no buckets get zero
`rolling` entries with empty `models` and `hourly: []`. The `tokenMatrix`
omission rule (no active buckets → omitted) is unchanged.

Verification: extend `plan_usage_token_matrix_test.go` to cover rolling window
boundaries (a bucket at `hourStart - (N-1)·1H` is in, one hour earlier is
out, for each N), per-window model sorting, sparse offsets and zero-bucket
omission, the 841st retained bucket excluded from `hourly` and `rolling.35d`
while still counted in `totals35d`, canonical harnesses present with empty
arrays, and the JSON field names. Run the wsdashboard and wsmeta Go suites.

### Result (208ae3578) - 2026-12-01

- Added the T0 RAM projection for rolling 3H, 24H, 7D and 35D totals and models,
  plus sparse hourly offsets over 840 UTC buckets. The existing locked scan
  supplies the projection and keeps the extra retained bucket in legacy totals.
- The Go boundary test covers window membership, model order, sparse and zero
  offsets, omitted empty payloads, canonical empty arrays and JSON field names.
  The targeted dashboard suite and full `wsmeta` suite passed with `-race`
  on macOS ARM64. The full dashboard run failed `TestBoardExportHandoffContracts`
  and reached its 10-minute timeout during tracker daemon setup. The board-export
  assertion also failed in Node on the starting commit.

### Phase 2: Header view selector, token view shell and variant A

Depends on Phase 1. In `usage-popover.js`, add the second header group per
(1997) and (2007). The group renders one button per registered token view,
so after this phase it holds only `matrix`; `setMode` accepts a token mode
only when its view is registered, and an unregistered value is ignored like
any unknown mode today. Hide the progress/
timeline body, `.up-gtabs` and legend while a token view is active, apply
the group visibility of (2012) including the `matrix-only` layout, apply
(2008), and remove the `.up-tm` mount. In `usage-token-matrix.js`, delete the
`.up-tm` renderer and add the shell per (2009) and (2010). Add
`usage-token-view-a.js` implementing variant A against the mockup's
`renderVariantA`, using `rolling` for the four columns and KPI cards and
`weeklyWindows` for the 5-week bars. Add `usage-token-views.css` with its
bundle wiring, delete the `.up-tm*` rules from `usage.css`, move the Werk v3
tail block verbatim into `usage-werk.css` per (2009), and add the header and
variant A keys per (2011).

Verification: update `usage-token-matrix.test.js`,
`testdata/usage-token-matrix.browser.cjs` and
`usage_token_matrix_browser_test.go` (and any progress/timeline or layout
tests that asserted `.up-tm` or the `matrix-only` body, e.g. `usage.test.js`,
`usage-werk.test.js`) to cover: three header buttons (`progress`,
`timeline` | `matrix`) in two groups with at most one selected, no
`heatmap` or `telemetry` button rendered, and clicking through the rendered
buttons keeping that invariant (observable behavior; `setMode` stays
closure-local); group visibility per (2012) in `wide`, `tabbed` (both
tabs), `single`, `werk-only`, `matrix-only` and `empty`, including the return
path from a token view to the previously active Group tab; selecting `matrix`
hides the progress/timeline body and shows variant A, and back; `.up-tm`
absent in every mode; no `drawCharts` or `renderLegend` call while a token
mode is active, including on resize; a refresh that empties all data while
`matrix` is active shows the `empty` state and restores `matrix` when data
returns; the Werk v3 visuals render unchanged after the CSS move (existing
Werk suites pass, with `readAssetSource('wsdashboard', 'usage.css')` and the
direct-read Node tests loading the joined bundle); KPI and column values
equal the fixture's `rolling` values; row expand shows models and 5 week bars;
no horizontal overflow at popover widths 1080, 720 and 420; no token DOM built
while hidden. Capture variant A at 1080 and 720 and compare it side by side
with mockup variant A (`index.html`, `넓게 1080` / `기본 720`), recording
deliberate deviations (at least the rolling 7D column label per (2011)). Check `wc -c` < 40,960 for each new or modified
JS/CSS/Go file, `usage.css` included, and no `:has(` in the new CSS/JS. Run the
`TestUsageTokenMatrixBrowser`, `Test.*Usage`, `TestJank` and Node usage
suites.

### Result (44557d329) - 2026-12-01

- Added the second header selector and lazy token view shell, registered Matrix
  and removed the stacked `.up-tm` renderer. The stylesheet bundle loads the
  moved Werk v3 styles from `usage-werk.css`.
- Independent review follow-up `14b3669a3` clears quota focus on token selection
  and restricts quota focus handlers to the visible quota column. Tests count
  quota draws before selecting Matrix and check that selection, refresh and
  resize leave those counts unchanged. The quota slot cases and Werk fixtures
  moved to smaller files while retaining their coverage.
- All 57 usage Node cases passed with `WS_PLAYWRIGHT_MODULE` unset. Chromium
  verified exclusive selection, matrix expansion, first-Escape dismissal after
  quota lock, and layout at 1080, 720 and 420 px. The dashboard usage and jank
  tests passed with `-race`.
- The visual comparison uses the live 2+3 selector, rolling 7D label and live
  fixture values. Matrix starts collapsed. The captures expand Claude to
  compare the details and show calendar dates on the weekly bars.
  - Compared `/tmp/ws-261201-usage-captures/actual-matrix-1080.png` vs
    `/tmp/ws-261201-usage-captures/mockup-matrix-1080.png`: match with the differences recorded here.
  - Compared `/tmp/ws-261201-usage-captures/actual-matrix-720.png` vs
    `/tmp/ws-261201-usage-captures/mockup-matrix-720.png`: match with the differences recorded here.

### Phase 3: Variants C and D

Depends on Phase 2. Add `usage-token-view-c.js` (against the mockup's
`renderVariantC`) and `usage-token-view-d.js` (against `renderVariantD`) per
(2003)-(2006) and (2010), registering them so the token group gains the
`heatmap` and `telemetry` buttons in that order after `matrix` (five header
buttons in total), their CSS in `usage-token-views.css` or a split sibling
per (2009), and their keys per (2011).

Verification: Node tests for the local-time mapping run under at least `TZ=UTC`,
`TZ=Asia/Kolkata` (+5:30) and `TZ=America/New_York` across a DST change,
asserting cell placement, no-data cells (including the spring-forward hour)
and day sums; heatmap cell count 840 (35 local days × 24 hours),
metric switch, pin summary (total, turns, peak hour) and card values; variant
D sort order and direction for harness and model rows, per-row and global
expansion, zero toggle default and effect, range pills reading `rolling`, and
ribbon daily bars. Browser tests: five header buttons in the (1997) order
with at most one selected, select `heatmap` and `telemetry`, hover a
cell shows the tooltip, no overflow at 1080, 720 and 420. Capture variants C
and D at 1080 and 720 and compare each side by side with mockup variants C and
D, recording deliberate deviations. Repeat the size, `:has(` and suite checks
from Phase 2.

### Result (aded69b4d) - 2026-12-01

- Registered the 35-day heatmap and compact telemetry table after Matrix to
  complete the five exclusive header modes. Heatmap cells use local calendar
  days and distinguish uncovered hours from covered zeroes. Telemetry model
  rows start expanded as in the mockup and can collapse individually or together.
- Follow-up `14b3669a3` repositions the popover after height-changing interactions.
  Chromium verified full viewport bounds at 1080, 720 and 420 px, including
  after expanding Matrix, and exercised heatmap pinning and telemetry controls. Node passed in UTC, Asia/Kolkata and
  America/New_York, with both DST transitions covered.
- Heatmap captures show live local dates and striped uncovered cells. Telemetry
  keeps share and cache hit visible at 720 px and scrolls the table internally
  at 420 px. Both use the real header selector and live fixture values.
  - Compared `/tmp/ws-261201-usage-captures/actual-heatmap-1080.png` vs
    `/tmp/ws-261201-usage-captures/mockup-heatmap-1080.png`: match with the differences recorded here.
  - Compared `/tmp/ws-261201-usage-captures/actual-heatmap-720.png` vs
    `/tmp/ws-261201-usage-captures/mockup-heatmap-720.png`: match with the differences recorded here.
  - Compared `/tmp/ws-261201-usage-captures/actual-telemetry-1080.png` vs
    `/tmp/ws-261201-usage-captures/mockup-telemetry-1080.png`: match with the differences recorded here.
  - Compared `/tmp/ws-261201-usage-captures/actual-telemetry-720.png` vs
    `/tmp/ws-261201-usage-captures/mockup-telemetry-720.png`: match with the differences recorded here.
- On macOS ARM64, `go build ./...`, native and Windows-targeted `go vet ./...`,
  targeted dashboard tests with `-race`, and full `wsmeta` and `wsi18n` with
  `-race` passed. The full dashboard Node command
  `env -u WS_PLAYWRIGHT_MODULE node --test *.test.js testdata/*.test.cjs`
  reported 21 failures that all reproduced on `d08c58a653`.
- The independent review covered P1–P3. The follow-up and these results address
  all four findings. All modified JS, CJS, CSS and Go files are below 40,960
  bytes, with zero CR bytes, zero added CSS `:has(` selectors and a clean
  `git diff --check`. All 11 locale tables match on 39 added keys and placeholders.
