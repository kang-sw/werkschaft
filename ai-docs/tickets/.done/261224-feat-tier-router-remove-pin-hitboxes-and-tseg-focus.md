---
title: 티어 라우터 좌·우 이빨(.pin/.ipin/.port) 히트박스 제거 및 중앙 .tseg 단일 티어 호버 포커스 이전
related:
  261220-feat-tier-routing-single-source-fe-integration: "supersedes its tooth-pin expanded hit area (inset -1px -3px) and drag-time pointer bloom of hidden .off input pins per (7477); tooth DOM geometry it ported stays intact"
  261224-feat-bundle-caller-and-lead-tier-routing: "sibling ready ticket that also edits dashboard-settings-tiers-graph-layout.js (bare caller label near :591) and the tier-routing browser suite; disjoint regions, no hard landing order"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 51b49ad299ce660c
sage-review-completeness-reviewed: 51b49ad299ce660c
completed: 2026-12-25
---

# Remove Tier Router Side-Tooth Hitboxes and Move Single-Tier Hover Focus to Center Segments

## Background

In the Settings UI Tier Router (`section.sgroup.tr-card`, implemented under `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers*.{js,css}`), each node and terminal card displays small horizontal interlocking side "teeth" along its left and right edges — outgoing `.opins .pin` (`outputPins`, `dashboard-settings-tiers-graph-layout.js:477-522`), incoming `.ipins .ipin.pin` (`inputPins`, `:523-552`), and bare project-row `.brow > .port` (`dashboard-settings-tiers-graph.js:150-153`, the only `"port"` element created).

The graph already provides dedicated interactive hit surfaces in the center of each card (`tierStrip`, `dashboard-settings-tiers-graph-layout.js:553-569`):
- Outgoing exact-tier drag: `.tstrip.src > .tseg[data-tier-grab]` appears on card hover/focus (`dashboard-settings-tiers-graph.css:127`; base `.tstrip` is `pointer-events: none` at `:122`). It is rendered only for multi-tier nodes (`dashboard-settings-tiers-graph.js:76-77`, `if (!single)`).
- Incoming exact-slot drop: `.tstrip.drop > .tseg[data-drop-slot][data-drop-tier]` becomes interactive only under `.tr-card.dragging` (`dashboard-settings-tiers-graph.css:129`).
- Single-pin nodes (`.pin.single` / `.ipin.single`) and bare project rows (`.brow`) already handle drag initiation, drop targeting, and click selection through the card/row body (`dashboard-settings-tiers-drag.js:107-122` resolves `closest("[data-node]")` / `closest("[data-bare]")`).

Because `.pin` currently overrides its `.opins`/`.ipins` rail (`pointer-events: none`, `dashboard-settings-tiers-graph.css:102`) with `pointer-events: auto; cursor: grab` and expanded hit geometry `.pin::before { inset: -1px -3px }` (`:105-106`), `.port::before { inset: -3px -2px }` expands the bare-row port (`:54`), and `.tr-card.dragging .ipins .pin` blooms back to `pointer-events: auto` during drag (`:240`), the side teeth intercept pointer events redundantly near card edges. Removing their pointer hitboxes while preserving their DOM geometry for wire endpoints (`dashboard-settings-tiers-graph.js:361-368`) and rubber-band snap coordinates (`dashboard-settings-tiers-drag.js:132-155, 216-255`) — and moving single-tier wire hover focus onto center `.tseg` segments — eliminates edge interference without losing outgoing single-tier inspection or exact-tier routing. This supersedes the tooth hit-area and drag-bloom hit-testing part of `261220-feat-tier-routing-single-source-fe-integration` (see `## Prior Decisions`).

## Decisions

- **(7477)** Remove pointer hitboxes from all Tier Router side teeth — outgoing `.opins .pin`, incoming `.ipins .ipin.pin` (both resting and during `.tr-card.dragging`), and bare project-row `.brow > .port` — keeping those DOM elements strictly as visual and geometric wire/snap anchors (`pointer-events: none`, no hit-expanding `::before` pseudo-element, no `cursor: grab`, no drag-time `pointer-events: auto` bloom), AND move single-tier wire hover focus onto center `.tstrip` / `.tseg` segments, updating existing pin-hitbox contract tests to match (Owner `7477=a`).
  - *Rejected:* (b) Removing side-tooth hitboxes without moving single-tier hover focus to `.tseg` (drops card-level single-tier wire highlighting and leaves only direct `.whit` wire hover).
- **(7480)** (technical, auto-confirmed) Synthesize `{ type: "pin", owner, tier, io: "out" }` in `focusTarget` (`dashboard-settings-tiers.js:402-412`) from `.tseg[data-tier-grab]` plus its closest `[data-id]` ancestor (node cards set `dataset.id = "n:" + node.name`, `dashboard-settings-tiers-graph.js:22`, matching the `pinOwner` that `outputPins` writes, `dashboard-settings-tiers-graph-layout.js:487,507`). Keeps `M.litFor` (`dashboard-settings-tiers-model-reach.js:221-243`, already unit-covered for `{type:"pin"}` in `testdata/tier-routing-model.test.cjs:727-743`) unchanged and leaves `[data-tier-pin]` scoped to geometric pin anchors.
  - *Rejected:* Duplicating `data-tier-pin`/`data-pin-owner`/`data-pin-tier`/`data-pin-io` onto `.tseg` in `graph-layout.js` — conflates hit segments with geometric anchors.
  - Correction at promotion: the drafted incoming `.tseg[data-drop-tier]` leg is unreachable for hover focus — `.tstrip.drop` is pointer-enabled only under `.tr-card.dragging` (`dashboard-settings-tiers-graph.css:122,129`) and every `focusTarget` call is gated on `!S.drag` (`dashboard-settings-tiers.js:421,431,434`). See (7484).
- **(7481)** (technical, auto-confirmed) Remove the drag-time `pointer-events: auto` on `.tr-card.dragging .ipins .pin` (`dashboard-settings-tiers-graph.css:240`, keeping its `opacity: 1; transform` visual bloom) and the hover-only `.tr-card.dragging .pin.dz-hot.dz-ok` rule (`:239`, unreachable once teeth cannot be `zoneAt` hits), over adding JS state mirroring from `.tseg.dz-hot` onto side teeth. Center `.tstrip.drop`, `.tseg.dz-ok`/`.dz-hot`/`.dz-no` (`:235-237`), card `dz-hot`/`dz-hot-parent` (`hotParent`/`setHot`, `dashboard-settings-tiers-drag.js:197-215`), and rubber-band snapping to `[data-pin-in]` geometry already provide unambiguous target feedback.
- **(7482)** (technical, auto-confirmed) Keep `[data-pin-out]`, `[data-pin-in]`, and `.port` DOM nodes and layout coordinates intact with `pointer-events: none` (removing `.pin::before` / `.port::before` hit expansion, `cursor: grab`, and the `.pin:hover` scale rules at `dashboard-settings-tiers-graph.css:116,164`) over removing pin DOM attributes — preserves pixel-exact `getBoundingClientRect` wire anchors (`dashboard-settings-tiers-graph.js:361-368`) and drag `sourcePins`/`snapPoint` geometry (`dashboard-settings-tiers-drag.js:132-155, 216-255`).
- **(7483)** (technical, auto-confirmed) Keep `data-drop-slot` on incoming `.ipin` teeth (`dashboard-settings-tiers-graph-layout.js:547`) and the non-hover validity tint rules `.tr-card.dragging .pin.dz-ok` / `.pin.dz-no` (`dashboard-settings-tiers-graph.css:238,241`) over stripping them — `start()` classes every `[data-drop], [data-drop-slot]` with `dz-ok`/`dz-no` at drag start (`dashboard-settings-tiers-drag.js:184-188`), so the teeth keep showing per-slot validity without being hit-testable (existing assertion `testdata/tier-routing-ui.test.cjs:3766-3769`). `zoneAt` resolves zones only via `elementFromPoint` (`dashboard-settings-tiers-drag.js:191-196`), so non-hit-testable teeth can never become `d.hot`.
- **(7484)** (technical, auto-confirmed) Center-segment single-tier hover focus covers outgoing tiers only. Resting per-tier incoming hover focus (today reachable by hovering `.ipin.on`/`.dim` teeth) retires; incoming inspection stays available through card-level `{type:"node"}` / `{type:"terminal"}` focus (`dashboard-settings-tiers.js:410,412`) and `.whit` wire hover/click. Single-source nodes and 1x1 bundles (no `.tstrip.src`) fall back to card focus, which already lights their single route.
  - *Rejected:* Revealing `.tstrip.drop` on resting terminal/node hover — adds a new resting UI surface on terminals (whose click opens the harness modal, `dashboard-settings-tiers.js:442-447`) beyond the (7477) scope.
- **(7485)** (technical, auto-confirmed) Remove pointer branches that become unreachable once teeth/ports are non-hit-testable: the `chip = closest("[data-selector]")` selector fallback (`dashboard-settings-tiers-drag.js:114-115`; `data-selector` is set only on outgoing teeth, `dashboard-settings-tiers-graph-layout.js:502`), the `pending.port` flag and its `e.preventDefault()` (`dashboard-settings-tiers-drag.js:119,121`; `data-port` is set only on outgoing teeth `:488,508` and `.brow .port` `dashboard-settings-tiers-graph.js:151`), the `snapPoint` `.pin` zone branch (`dashboard-settings-tiers-drag.js:225-229`), and native `title` attributes on teeth/port (`dashboard-settings-tiers-graph-layout.js:489,510,517,533,548`; `dashboard-settings-tiers-graph.js:152`). Keep `.tseg` titles; the shared i18n key `js.settings.tier_routing.drop.port` stays used by `.tseg[data-tier-grab]` (`dashboard-settings-tiers-graph-layout.js:559`), so no locale change. Keep `.pin`/`.port` in the pan-blocked selector lists (`dashboard-settings-tiers-actions.js:470`, `testdata/tier-routing.browser.cjs:144`) — harmless, and they stay non-matching.
  - *Rejected:* Leaving dead branches in place — they misdocument the pointer contract.

## Constraints

- **Compatibility tier: T0.** Pure dashboard UI CSS/JS and test change; zero MCP tool, store, wire-protocol, config-schema, or locale-catalog impact.
- **Zero wire/snap geometry regression.** All `.pin`, `.ipin`, and `.port` elements must remain mounted in the DOM at their current positions so `drawWires` (`dashboard-settings-tiers-graph.js:361-368`) and rubber-band `sourcePins`/`snapPoint` (`dashboard-settings-tiers-drag.js:132-155, 216-255`) compute identical coordinates.
- **No behavioral loss on center strips, wires, or cards.** Center `.tstrip.src > .tseg[data-tier-grab]` (outgoing exact-tier drag + single-tier hover focus), `.tstrip.drop > .tseg[data-drop-slot][data-drop-tier]` (incoming exact-slot drop), whole-card wildcard drag/drop, card click selection, keyboard focus, smart tooltips, and `.whit` wire hover/click must continue working cleanly.
- **Frontend & file-size discipline.** `dashboard-settings-tiers.js` is 30,167 B, 553 B under the 30 KiB (30,720 B) per-file budget recorded by the tier-routing split (`74c6b05167`); keep the `focusTarget` change compact (or net-negative together with removed branches). Follow `dashboard-style.md` and `frontend-authoring.md`, and introduce no fixed sleeps or timeouts (`testing.md`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

## Prior Decisions

- 261220-feat-tier-routing-single-source-fe-integration (2026-12-20, Phases): "borderless `10x4px` horizontal interlocking tooth pins (`1.25px` radius, expanded transparent hit area `inset -1px -3px` ...) ... zero-mapped inputs keeping hidden `.off` pins for drag bloom" — bearing: contradiction-candidate (hit area and drag hit-bloom superseded by (7477); geometry and visual bloom retained, acknowledged in `related:`)
- 261220-feat-tier-routing-single-source-fe-integration (2026-12-20, Result): "Ported the approved graph, inspector, four-tooth pins, two-axis panning and Harness Mode from `231a8b95d907`." — bearing: constrains
- 8cd5f4ae38 (2026-12-20, commit): "Kept valid interaction coverage via terminal hover/no-pin click, scrolled .gscroll wire hit-point discovery across candidate lanes, wire hover/click pinning" — bearing: supports
- 74c6b05167 (2026-12-24, commit): "Moved reloadModels/onModelReload sync and wsRefreshAfterTransfer into -state.js so all three outputs stay strictly <= 30 KiB (30,720 B) and well under the 35,840 B ceiling" — bearing: constrains
- 10e2b47d38 (2026-12-24, commit): "Extracted standalone IIFE helpers before each parent in dashboardTierRoutingScriptFiles ... graph-layout.js (29,526 B) -> graph.js (28,382 B)" — bearing: constrains
- 47e8821943 (2026-12-05, commit): "Use the card as the draw/focus root because focus state and destination swatches live outside stage-wrap. Hover temporarily takes precedence over the pinned destination" — bearing: constrains
- 2916787dff (2026-11-29, commit): "The editor is split into five modules concatenated in order in pages.go: model, graph, drag, inspector, tiers (all CSS scoped under .tr-card; graph CSS after tiers CSS)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-settings-tiers-graph.css, dashboard-settings-tiers.js, dashboard-settings-tiers-drag.js, dashboard-settings-tiers-graph-layout.js, dashboard-settings-tiers-graph.js, testdata/tier-routing-ui.test.cjs, testdata/tier-routing-browser-helpers.cjs, testdata/tier-routing.browser.cjs |
| scope.surface | internal | dashboard Settings Tier Router assets only; no MCP tool, store, config schema, or locale key change |
| scope.new_public_symbol | no | focusTarget is closure-local in dashboard-settings-tiers.js:402; no window.Ws* export added |
| scope.new_type_contract | no | reuses existing focus shape type pin owner tier io consumed by M.litFor model-reach.js:221-243 |
| scope.test_surface | existing | tier-routing-ui.test.cjs:3700-4027, tier-routing-browser-helpers.cjs:958-987, tier-routing.browser.cjs:288 and 560, tier-routing-model.test.cjs:727-743 |
| complexity.reuse_points | confirmed | tierStrip src tseg data-tier-grab graph-layout.js:556-559; litFor pin focus model-reach.js:225-243; card data-id graph.js:22 |
| complexity.side_effect_risk | moderate | pointer routing shifts for drag start, click selection, hover focus and Playwright endpoint hit-tests helpers.cjs:71-87 across 3 JS modules |
| risk.correctness | moderate | focusTarget synthesis plus removal of drag.js:114-121 and 225-229 branches must keep sourcePins and snapPoint coordinates identical |
| risk.fit | low | follows existing tstrip.src hover surface css:127 and Owner decision 7477; no new UI surface per 7484 |
| risk.test | moderate | fake-DOM unit tests ignore CSS pointer-events and must re-source events from tseg or card; Playwright drags from data-port and pin[data-selector] fail endpoint hit-test |
| risk.security_or_contract | low | T0 dashboard UI only; i18n key drop.port stays used by tseg graph-layout.js:559 |

## Phases

### Phase 1: Disable side-tooth hitboxes, route `.tseg` single-tier hover focus, and update tests

1. **CSS (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.css`):**
   - Set `pointer-events: none` on `.pin` (both `.opins .pin` and `.ipins .ipin.pin`, base rule `:105`) and `.port` (`:53`), remove `cursor: grab`, drop the `.pin::before` (`:106`) and `.port::before` (`:54`) hit-area expansion, and remove the `.pin:hover` scale rules (`:116`, `:164`).
   - Remove `pointer-events: auto` from `.tr-card.dragging .ipins .pin` (`:240`, keep `opacity: 1; transform`) so hidden/visible incoming teeth never capture pointer or `elementFromPoint` hits during drag, while keeping `.tstrip.src` (`:127`) and `.tstrip.drop` (`:129`) interactive as today.
   - Remove now-unreachable hover selectors: `.tr-card.dragging .pin.dz-hot.dz-ok` (`:239`) and the `:not(:has(.pin:hover))` clause of the wildcard outline rule (`:132`). Keep `.pin.dz-ok` / `.pin.dz-no` (`:238`, `:241`) per (7483). Optionally drop the already-dead `.node:hover .port` / `.node.lit .port` selectors (`:55`, `:133`; `.port` exists only inside `.brow`).
2. **Hover focus & drag cleanup (`dashboard-settings-tiers.js`, `dashboard-settings-tiers-drag.js`, `dashboard-settings-tiers-graph-layout.js`, `dashboard-settings-tiers-graph.js`):**
   - Update `focusTarget` (`dashboard-settings-tiers.js:402-412`) so hovering or focusing a center `.tseg[data-tier-grab]` returns `{ type: "pin", owner: <closest [data-id]>, tier: <data-tier-grab>, io: "out" }` to drive `M.litFor` (`dashboard-settings-tiers-model-reach.js:221-243`) for single-tier wire highlighting (7480, 7484). Evaluate the new `.tseg[data-tier-grab]` branch before the `[data-node]` branch (a `.tseg` sits inside `.node`, so `closest("[data-node]")` would otherwise win and yield card-level node focus) and resolve `owner` with `closest("[data-id]")` from the segment. The existing `[data-tier-pin]` branch becomes unreachable through real pointer input and may be dropped.
   - Keep `drag.js` `sourcePins` (`:132-155`) and `snapPoint` (`:216-255`) reading `[data-pin-out]`, `[data-pin-in]`, and `[data-port]` DOM rects for exact anchor geometry; remove the unreachable branches listed in (7485) (`:114-115`, `:119`, `:121`, `:225-229`).
   - Remove the native `title` attributes on teeth and the bare-row port listed in (7485).
3. **Tests (`agents-plugin-tool/internal/wsdashboard/testdata/`):** the fake-DOM harness ignores CSS `pointer-events`, so unit tests must dispatch from the surfaces a real pointer now reaches.
   - `tier-routing-ui.test.cjs`: update CSS contract assertions (`:3707` `:has(.pin:hover)` clause, `:3710` drag `pointer-events: auto`, `:3903` `.pin::before`, `:3908-3911` `.port` / `.pin.dz-*` rules) to assert `pointer-events: none` on `.pin` and `.port`, no `::before` hit expansion, and no drag-time `pointer-events: auto`; re-source the pin-to-pin drag (`:3884-3893`), the dim-tooth cross-tier override drag (`:3932-3970`, via `.tstrip.src .tseg[data-tier-grab="small"]`), and the satellite-pin click/drag cases (`:3994-4015`, via card body or `.tseg`). Keep the drag-start validity tint assertion on `[data-pin-in]` (`:3766-3769`, (7483)).
   - Add unit coverage that `mouseover`/`focusin` on `.tstrip.src > .tseg[data-tier-grab]` produces the `{type:"pin", io:"out"}` focus and lights only that tier's wire(s) via `applyFocus`. `tierStrip("src")` renders all four segments, so also assert the intended result for a tier with no outgoing lane: `litFor` lights only the owner card and no wires (`dashboard-settings-tiers-model-reach.js:226-241`).
   - `tier-routing-browser-helpers.cjs`: `drag()` sources go through `endpoint()` which requires an `elementFromPoint` hit inside the locator (`:71-87`); re-source the bare-row drag (`:971`, `row('large').locator('[data-port]')` → a non-control point of the `.brow` row, since `pointerdown` on `select, option, input, button` is ignored at `dashboard-settings-tiers-drag.js:109` and `endpoint()` picks the box center for non-`.node`/`.term` locators) and the exception-tooth drags (`:981-987`, `.pin[data-selector=small]` → hovered `[data-node=implementer] .tstrip.src .tseg[data-tier-grab=small]`). DOM-presence assertions on teeth (`:693-702`, `:958`) stay valid.
   - `tier-routing.browser.cjs`: re-source `roleHelp.locator('[data-port]').first().hover()` (`:288`, Playwright actionability needs a hit-testable target) and the bare-row drag (`:560`).
   - Add browser assertions that outgoing `.opins .pin`, incoming `.ipins .ipin.pin` (resting and during `.tr-card.dragging`), and `.brow > .port` compute `pointer-events: none` and are never returned by `elementFromPoint` at their centers (assert only that the hit is not `.pin`/`.ipin`/`.port`: `.opins`/`.ipins` sit at `right:-5px`/`left:-5px` with `width: 10px`, `dashboard-settings-tiers-graph.css:102-104`, so a tooth center lies on the card edge and the outer half of each tooth is intentionally dead space under (7477)), while remaining present in the DOM; that a click at a point over the card-side half of a side tooth selects the parent card; that hovering a center `.tstrip.src > .tseg[data-tier-grab]` lights only that tier's wire(s); and that `.tstrip.src` outgoing tier drag and `.tstrip.drop` incoming exact-slot drop snap to the matching `[data-pin-out]` / `[data-pin-in]` coordinates.
   - `agents-plugin-tool/internal/wsdashboard/tier_routing_browser_test.go` hosts the Chromium drivers (`TestTierRoutingUIBrowser` `:162` → `testdata/tier-routing.browser.cjs`, `TestTierRoutingScopeBrowser` `:188`); no Go change is expected unless driver arguments change. `TestTierRoutingUI` (`settings_bundle_client_browser_test.go:25-31`) runs `tier-routing-ui.test.cjs` under the same `browser` tag.
4. **Verification (run from `agents-plugin-tool/`):**
   - `node --test internal/wsdashboard/testdata/tier-routing-ui.test.cjs internal/wsdashboard/testdata/tier-routing-model.test.cjs`
   - `npm run --prefix frontend verify` (via `ws/exec.locked`; includes `test:node` over `tier-routing-ui`)
   - `go test -tags browser -run TestTierRouting ./internal/wsdashboard/` with durable Playwright env (`NODE_PATH`, `WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`, `WS_REQUIRE_FRONTEND_BUILD=1`, via `ws/exec.locked`)
   - `go test ./internal/wstestutil/ -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`
   - `wc -c internal/wsdashboard/assets/dashboard-settings-tiers.js` stays `<= 30720`

### Result (a13d918) - 2026-12-25

Landed in a13d918db7 (base da72242f55):
- CSS: `.pin` (outgoing and incoming) and `.brow > .port` are now `pointer-events: none` geometric anchors. Removed: `cursor: grab`, the `::before` hit expansion, the `.pin:hover` scale, the drag-time `pointer-events: auto` bloom, `.pin.dz-hot.dz-ok`, and the `:not(:has(.pin:hover))` wildcard clause. `.pin.dz-ok` / `.pin.dz-no` tinting stays (7483).
- `focusTarget` now checks `.tseg[data-tier-grab]` before `[data-node]` and returns `{type:"pin", owner, tier, io:"out"}`. The `[data-tier-pin]` branch is dropped. Final `dashboard-settings-tiers.js` size: 30,138 B (limit 30,720; down 29 B).
- Dead pointer branches removed per (7485): the drag.js chip/`[data-selector]` fallback, `pending.port`, the `snapPoint` `.pin` branch, tooth/port native `title`s, and the unreachable `showTip` `[data-port]` clause. `sourcePins` and `snapPoint` geometry is unchanged.
- Beyond the plan text: the `routesFor` pin branch (`dashboard-settings-tiers-model-reach.js`) filters the trace panel to the hovered tier (single-source nodes get `[]`). Without it, hovering a center segment would blank the trace.
- Tests: fake-DOM drags and hovers now start from `.tseg` / `.tstrip.drop` / the card body. CSS contract assertions are rewritten. Coverage added for focus on a center segment and for a tier with no lane. Browser: the 4 hit-test sites are re-sourced, and a new `checkToothHitboxes` checks `pointer-events: none`, `elementFromPoint` misses (resting and during drag), card-side-half click selection, single-tier lane lighting, and rubber-band snap to the `[data-pin-out]` / `[data-pin-in]` centers. `endpoint()` parks the pointer on the card margin before hit-testing `.tstrip` locators.

Verification (at a13d918):
- `node --test tier-routing-ui + tier-routing-model`: 267/267 pass.
- `go test -tags browser -run TestTierRouting ./internal/wsdashboard` (durable Playwright env): PASS. One earlier run flaked in the bundle-modal picker alignment check (`tier-routing-browser-helpers.cjs:570`), which this diff does not touch; it passed on rerun.
- `npm run --prefix frontend verify`: typecheck, test:node, and contract all pass. npm test was 5328/5332: `remote-chat/ui-shell.test.ts:198` timed out under load (an area this diff does not touch) and passes 9/9 in isolation.
- `go test ./internal/frontendcontract/... ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: ok.
- `TestCommonCodeHasNoHarnessNameBranch`: ok.
- `generate-package-assets.py --check`: exit 0.

Review: full 4-lens review at large tier (correctness, fit, test, performance). All four came back clean with receipts over da72242f55..a13d918db7 and no escalation. Minor items not fixed:
- The trace panel lists a `*`-fallback-only tier's route while `litFor` lights no wire for it (accepted by the plan's "owner card only" outcome; not pinned by a test).
- The synthetic `focusin` on a non-focusable `.tseg` exercises a path real input cannot reach.
- `graph.css:158-159` has a double blank line.
- The xpath parent walk in the browser `endpoint()` helper.
