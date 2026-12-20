---
title: "좌측 레일 가상 그룹 뷰 단일 아이콘 토글 전환, 드래그드롭 수정 및 밀도 압축"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 111b3907a05c6f8f
completed: 2026-12-21
---

# Replace Rail Virtual-Groups Pill Switch with `i-tag` Icon Toggle, Fix Drag-and-Drop, and Compact `.vzone` Density

## Background

During live dashboard dogfooding on 2026-12-20, the Owner reported three closely coupled issues in the left session rail's Virtual Groups view (`dashboard.tmpl:638`, `dashboard-rail-virtual.css`, `rail-virtual-groups.ts`):

1. **Oversized pill toggle (`[o ] 끔`/`켬`) cramping the rail header:** `.vtoggle[data-vtoggle]` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:638`, `dashboard-rail-virtual.css:6-21`) renders a wide pill track plus Korean text (`끔`/`켬`) beside compact `24×24px` icon-only `.rref` buttons (`#railsleep`, `.rhist-tog`, `#railref`), breaking toolbar rhythm and causing `"세션"` on the left of `.rhd` to wrap onto two lines while truncating `"+ 새 워크스페..."`. The underlying state is already purely binary (`aria-pressed="false"|"true"`, `localStorage["ws.dashboard.railVirtualView"] = "off"|"on"`).
2. **Physical-to-virtual drag-and-drop broken on HEAD (+ two latent virtual-drag bugs):**
   - *Body-drag collision:* Classic rail drag (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-interactions.js:838-844,1069`) claims mouse/pen drags anywhere on a `.rs` row body (with `RD_SLOP = 5px` click preservation), while `agents-plugin-tool/frontend/src/rail-virtual-groups.ts:861-882,1013` only listens to `.drgrip` (12px wide in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-virtual.css#L55-L58`). Dragging a physical root session by its row body enters classic `rdRowOrLife` (`:699-725`), which recognizes only `.rws` targets and drops over `.vgroup` as `hidden-target` / `noop`.
   - *Hidden `.vrow` grips:* `dashboard.tmpl:683` omits `data-drag="1"` on `.vrow .drgrip`, so `.rail .drgrip:not([data-drag="1"]) { display: none }` (`dashboard-rail.css:231-232`) hides every virtual-row grip (making `.vrow` drag unreachable).
   - *Zero drag threshold:* `rail-virtual-groups.ts:681-785` (`startRowDrag`) and `:787-859` (`startGroupDrag`) spawn `.vghost` immediately without a movement threshold (`agents-plugin-tool/frontend/src/rail-virtual-groups.ts#L694-L699`); their caller `onPointerDown` prevents the default at `#L869` and `#L879`; tapping a `.vrow` grip without moving would post `{ op: "move" }` and jump the row to the end of its group.
   - *Test gap:* `agents-plugin-tool/internal/wsdashboard/testdata/rail-virtual-groups.browser.cjs` only assigns via direct `fetch` and context menus and never simulates a real mouse drag.
3. **Excessive vertical space waste in `.vzone` / `.vgroup` / `.vsep`:** The Owner-reported estimate for a single empty virtual group is ~185–190px above the first physical workspace (`.vzone-intro` ~17px + `8px` gap + `.vgroup` card ~75px + standalone `.addgroup` `32px` row + gaps + `.vsep` ~40px), roughly 2–3× the vertical density of physical `.rws`/`.rwt` rows.

## Decisions

- **(6283)=a Policy, Owner-confirmed (whiteboard topic `rail-virtual-ws-toggle-button`) — Replace `.vtoggle` pill switch with a single `24×24` `.rref` icon-only toggle using `i-tag`:**
  - Add `<symbol id="i-tag" viewBox="0 0 16 16">` to `agents-plugin-tool/internal/wsdashboard/assets/sprite.svg` matching the existing 16×16 stroke-only `tki-tag` path in `agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js:38` (`M2.6 2.6h5.2l5.8 5.8-5.2 5.2-5.8-5.8z` + pinhole dot), auto-discovered by `pages.go:1080-1084` via `{{icon "tag"}}`.
  - Change `.vtoggle` in `dashboard.tmpl:638` to `<button type="button" class="rref vtoggle" data-vtoggle aria-pressed="false" title="{{t "rail.virtual.toggle"}}" aria-label="{{t "rail.virtual.toggle"}}">{{icon "tag"}}</button>` (removing `.sw`, `.rtog-off`, `.rtog-on`).
  - Style `.rail .vtoggle[aria-pressed="true"]` in `dashboard-rail-virtual.css` identically to `.rail .rhist-tog[aria-expanded="true"]` (`dashboard-rail.css:65`: primary text color + `color-mix(in srgb, var(--wb-primary, var(--accent)) 13%, transparent)` background; keep `.rref` 24×24 sizing, hover, and `:focus-visible` ring).
  - Keep existing `rail.virtual.on` / `rail.virtual.off` i18n keys untouched to avoid unnecessary locale churn and preserve T0 compatibility.
  - *Rejected:* `(b)` reusing `i-layers`, `(c)` separate SVG preview round before ticketing.
- **(6285)=a Policy, Owner-confirmed (whiteboard topic `rail-virtual-ws-toggle-button`) — Combine `(6283)=a` toggle, all 3 drag-and-drop fixes, and `.vzone` compact layout into one T0 ticket:**
  - **Drag-and-drop fix architecture (classic `d.vgroup` delegation mirroring `rdMig` + virtual slop threshold & `.vrow` drag):**
    - In `dashboard-rail-interactions.js`: add `d.vgroup` alongside `d.mig` in `rdrag` (`:858`) and reset in `rdOverAt` (`:791-795`); in `rdRowOrLife`'s active branch (`:715-725`), after `rdMig` fails and before `rdRow`, when `window.WsRailVirtual?.viewOn?.()` is true and the pointer hits `.vgroup[data-vgroup]` with a `data-veligible` dragged row, mark `.drop-target` on the group, compute optional `.vrow[data-vrid]` midpoint ref (`before`/`after`), clear physical drop line/refusal, and on `rdEnd` (`:940-946`, before `rdDrop`) delegate synchronously to a new `window.WsRailVirtual.assignDrop(rid, gid, ref, after)` method (gated on `!WsRailVirtual.busy()`). This preserves sub-5px click-to-select, physical reorder, label-folder drop, worktree migration, and swap-gate release (`postBusy` increments `posting` synchronously before `setTimeout(railRelease, 0)`).
    - Keep the existing surface partition for physical rows while `viewOn` is true (`.drgrip` capture in `rail-virtual-groups.ts` vs row body in classic `rdStart`) so the two drag handlers never double-claim or race; do NOT expand `rail-virtual-groups.ts` to claim physical `.rs` body presses.
    - In `dashboard.tmpl:683`: add `data-drag="1"` to `.vrow .drgrip` so virtual-row grips are visible and draggable.
    - In `rail-virtual-groups.ts`: add an `RD_SLOP = 5` movement threshold to `startRowDrag` and `startGroupDrag` (deferring `.vghost` creation, `preventDefault()`, and click-suppression until pointer travel exceeds 5px, preventing tap-to-reorder and preserving `<a class="vrow-label">` click navigation); allow mouse/pen `.vrow` body drags (excluding `button,input,textarea,select,[contenteditable]`, keeping touch grip-only so touch scroll and long-press row menu at `dashboard-rail-row-menu.js:448-452` remain intact); expose `assignDrop(rid, gid, ref, after)` on `window.WsRailVirtual` (`:1029-1037`) routing through `postBusy`.
  - **Compact `.vzone` / `.vgroup` / `.vsep` layout (~185–190px → ~90–100px, ~45–50% vertical reduction for 1 empty group):**
    - Relocate `.addgroup[data-vgroup-add]` (`+ 새 그룹`) into `.vzone-intro` on the right as a compact `22–24px` button (`dashboard.tmpl:638`) and remove the redundant top-right `.vg-hint` text (`루트 세션을 그룹으로 끌어 놓으세요`) so the narrow rail header never wraps; keep the inline `.newgroup` form rendering cleanly directly below `.vzone-intro`.
    - Tighten spacing in `dashboard-rail-virtual.css`: `.vzone` `gap: 4px` (was `8px`), `.vg-head` `min-height: 26px; padding: 3px 6px` (was `32px; 6px`), `.vg-body` `padding: 2px 4px 3px` (was `2px 6px 6px`, preserving `min-height` drop area), `.vg-empty` `padding: 4px 10px` (was `10px 12px`), `.vsep` `margin: 5px 2px 5px` (was `14px 2px 12px`).
    - Preserve all JS/test selectors: `[data-vtoggle]`, `[data-vzone]`, `[data-vsep]`, `.vgroup[data-vgroup]`, `.vg-head`, `.vg-body[data-vgroup-body]`, `.vg-empty`, `[data-vgroup-add].addgroup`, `[data-vgroup-form]`, `[data-vgroup-name-input]`, `.drop-target`, `.drop-before`, `.vghost`, `data-vmode`.
  - *Rejected:* `(b)` splitting toggle+DnD from layout compaction; `(c)` retaining the top-right hint line in `.vzone-intro`.
- **Compatibility tier: T0 transparent:**
  - Pure dashboard template/SVG/CSS/client-JS/TS interaction and test changes. Zero changes to MCP tools, `/mcp` hello, persisted SQLite/tracker/board stores, virtual-group HTTP API payloads (`rail_virtual_groups.go`), or `localStorage` key/value schema (`ws.dashboard.railVirtualView` = `"on"|"off"`).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- **No double-claiming of physical `.rs` presses:** Classic `dashboard-rail-interactions.js` owns physical `.rs` body drags (delegating drops over `.vgroup` to `WsRailVirtual.assignDrop`), while `rail-virtual-groups.ts` owns `.drgrip` capture when `viewOn`, `.vg-head` group reorder, and `.vrow` drags.
- **Click, touch, and physical-drag preservation:** Sub-5px clicks on `.rs` and `.vrow` must still navigate/select sessions; touch body gestures must still scroll / open long-press row menu; physical reorder, label-folder drop, and worktree migration must keep working while `viewOn` is true.
- **Unified test wait criteria & frontend build gates:** No fixed `page.waitForTimeout` sleeps or per-test timeout literals (`testing.md`, `frontend-authoring.md`). Keep Owner's active live-source worktree (`blatancy-accurate-outclass`) untouched.

- **Measurement boundary:** The reported baseline height and confirmed projected compact height are estimates, not rendered measurements in this promotion. Record same-fixture before/after heights during implementation; preserve the confirmed compact CSS targets. The protected worktree name is an Owner-provided boundary, not a claim about current runtime mount ownership.
- **HEAD source clarifications:** The confirmed targets above remain unchanged. Current `.vg-head` padding is `6px 8px 6px 10px`, not uniform `6px` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-virtual.css#L31`). Current `.rhist-tog[aria-expanded="true"]` uses `var(--wb-primary)` directly, without the `var(--accent)` fallback quoted above (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css#L65`). `startRowDrag` creates the ghost; `onPointerDown` owns `preventDefault()` (`agents-plugin-tool/frontend/src/rail-virtual-groups.ts#L694-L699`, `#L861-L881`).
- **Existing test evidence:** `TestRailVirtualGroupsProjectionAndRender` is at `agents-plugin-tool/internal/wsdashboard/rail_virtual_groups_test.go#L495`; browser wrapper `TestRailVirtualGroupsBrowser` is at `agents-plugin-tool/internal/wsdashboard/rail_virtual_groups_browser_test.go#L17`. Existing mouse down/up sequences in `testdata/rail-virtual-groups.browser.cjs#L133-L145` and `#L168-L180` exercise hold-return, not drag-and-drop; assignment uses direct POST and row menus. The proposed commands name existing build/check flags and tests; they are implementation gates, not completed verification in this sparse checkout.
- **Related landed source:** `261218-feat-rail-virtual-groups-view` is done, with Results for both phases. No blocker or landing-order prerequisite is declared. Open rail snapshot/cache, lifecycle-followup, and Settings swap-test tickets do not declare a prerequisite for this asset/gesture change.

## Prior Decisions

- 3c685721e9 (2026-12-19, commit): "Keep both migration tests, both RailRow field sets, the independent migration and virtual group rail generations and the non-overlapping template additions from both parents." — bearing: constrains
- 261218-feat-rail-virtual-groups-view (2026-12-18, commit): "Rail swap gate releases after busy POST/drag/hold cancel/group form close, treats open [data-vgroup-form] as editing/busy, and only syncs visible non-collapsed rails." — bearing: constrains
- 400ec36c2a (2026-12-18, commit): "Server projects virtual groups/origin data/assigned-empty placeholders into RailView and template; virtual generation in rlist shell forces full rail swaps while physical row updates retain keyed rail" — bearing: constrains
- 6ba727877d (2026-12-18, commit): "Virtual-row Rename edits the visible virtual row inline via the canonical physical session ID, avoiding invisible physical .drinp editors and swap-gate stalls" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 edits agents-plugin-tool/internal/wsdashboard/assets/sprite.svg, dashboard.tmpl, dashboard-rail-virtual.css, dashboard-rail-interactions.js; agents-plugin-tool/frontend/src/rail-virtual-groups.ts; existing Go/browser tests |
| scope.surface | cross-module | Window.WsRailVirtual bridges classic dashboard assets and the frontend TypeScript module |
| scope.new_public_symbol | yes | new window.WsRailVirtual.assignDrop browser bridge in Phase 1; no new MCP or HTTP API |
| scope.new_type_contract | yes | extend Window.WsRailVirtual at agents-plugin-tool/frontend/src/rail-virtual-groups.ts#L56-L62 with assignDrop |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/rail_virtual_groups_test.go; testdata/rail-virtual-groups.browser.cjs; rail_virtual_groups_browser_test.go |
| complexity.reuse_points | confirmed | postBusy at agents-plugin-tool/frontend/src/rail-virtual-groups.ts#L144-L160; classic rdMig/rdRowOrLife; existing rref and rhist-tog styling |
| complexity.side_effect_risk | moderate | shared pointer capture and swap-gate release can affect physical drag and row navigation |
| risk.correctness | high | two drag owners must preserve threshold, cancellation, eligibility, target order, and synchronous posting before swap release |
| risk.fit | moderate | compact markup changes form insertion and existing shared rail CSS specificity |
| risk.test | moderate | real drag, click preservation, keyboard activation, and live density need browser and visual evidence |
| risk.security_or_contract | moderate | new cross-script bridge must preserve root eligibility and existing assign/move request semantics |

## Phases

### Phase 1: Single `i-tag` toggle, physical-to-virtual & `.vrow` drag fixes, compact `.vzone` layout, and browser regression tests

1. **Sprite icon & `.vtoggle` markup/CSS (`agents-plugin-tool/internal/wsdashboard/assets/sprite.svg`, `dashboard.tmpl:638`, `dashboard-rail-virtual.css`):**
   - Add `<symbol id="i-tag" viewBox="0 0 16 16">` to `agents-plugin-tool/internal/wsdashboard/assets/sprite.svg` matching `tracker-mount.js:38` (`tki-tag` 16×16 stroke style).
   - Replace the `.vtoggle` pill switch (`dashboard.tmpl:638`) with `<button type="button" class="rref vtoggle" data-vtoggle aria-pressed="false" title="{{t "rail.virtual.toggle"}}" aria-label="{{t "rail.virtual.toggle"}}">{{icon "tag"}}</button>`.
   - Replace `.vtoggle` / `.sw` / `.rtog-off` / `.rtog-on` pill rules in `dashboard-rail-virtual.css:6-21` with `.rref`-compatible active state `.rail .vtoggle[aria-pressed="true"]` matching `.rhist-tog[aria-expanded="true"]` (`dashboard-rail.css:65`), and clean up obsolete reduced-motion `.sw` references (`:131`).
2. **Compact `.vzone` / `.vgroup` / `.vsep` layout (`dashboard.tmpl:638`, `dashboard-rail-virtual.css`):**
   - Relocate `.addgroup[data-vgroup-add]` into `.vzone-intro` right side as a compact button (`22–24px` height) and remove the redundant `.vg-hint` text from `.vzone-intro` and its unused rule (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-virtual.css#L27`); verify `.newgroup` inline create form still appears cleanly beneath `.vzone-intro` (current create branch inserts the form before the add button, so relocating that button also requires adjusting this insertion site: `agents-plugin-tool/frontend/src/rail-virtual-groups.ts#L609-L611`).
   - Tighten `.vzone`, `.vg-head`, `.vg-body`, `.vg-empty`, and `.vsep` paddings/margins per Decisions while preserving all required JS/test selectors and drop-target hit area.
3. **Drag-and-drop fixes (`dashboard.tmpl:683`, `dashboard-rail-interactions.js`, `frontend/src/rail-virtual-groups.ts`):**
   - Add `data-drag="1"` to `.vrow .drgrip` in `dashboard.tmpl:683`.
   - Expose `assignDrop(rid, gid, ref, after)` on `window.WsRailVirtual` (`rail-virtual-groups.ts:1029-1037`; also extend the existing `Window.WsRailVirtual` declaration at `agents-plugin-tool/frontend/src/rail-virtual-groups.ts#L56-L62`), building the same `assign`/`move` request body as `startRowDrag` and going through `postBusy`.
   - Add `d.vgroup` target detection and `.drop-target` highlight in `dashboard-rail-interactions.js` (`rdrag`, `rdOverAt`, `rdRowOrLife` active branch after `rdMig` and before `rdRow`, `rdOver` mark sync, and `rdEnd` dispatch before `rdDrop`), delegating eligible drops to `WsRailVirtual.assignDrop(...)` (and surfacing clean refusal/noop for ineligible non-`data-veligible` rows).
   - Add `RD_SLOP = 5` movement threshold to `rail-virtual-groups.ts` `startRowDrag` and `startGroupDrag` (deferring `.vghost`, `preventDefault()`, and click swallow until movement `> 5px`), and enable mouse/pen `.vrow` body drag (excluding interactive controls; touch remains grip-only).
4. **Tests & visual verification:**
   - Update/add Go server-render assertions in `agents-plugin-tool/internal/wsdashboard/rail_virtual_groups_test.go` verifying `.rref.vtoggle[data-vtoggle][aria-pressed="false"]` with `#i-tag`, `.vrow .drgrip[data-drag="1"]`, relocated `[data-vgroup-add]` inside `.vzone-intro`, and preserved `[data-vzone]`/`[data-vsep]`/`[data-vgroup]` selectors.
   - Extend `agents-plugin-tool/internal/wsdashboard/testdata/rail-virtual-groups.browser.cjs` (`TestRailVirtualGroupsBrowser`) with real Playwright mouse interactions:
     - Physical `.rs` **row body** mouse drag onto an empty `.vgroup` (`.vg-empty`) → asserts `.vrow` appears in group and physical `.rs` is hidden (`display: none`).
     - Physical `.rs` grip drag onto `.vgroup`, and `.vrow` drag (both body and grip) to reorder/move across groups.
     - Sub-5px click on both `.rs` and `.vrow` still selects/navigates cleanly without triggering drag or reorder.
     - OFF → ON → OFF toggle assertion (`aria-pressed` + `localStorage`) and keyboard Enter/Space toggle activation.
     - Physical reorder inside `.rws` while `viewOn` is true remains functional.
   - Capture the implemented rail and compare side by side with the existing approved reference `ai-docs/assets/mockups/261218/rail-virtual-groups-view/index.html` (confirmed variants from `261218-feat-rail-virtual-groups-view`) for preserved origin subline, icon-only hold-return, and physical-workspace placeholder behavior in dark/light themes. The toggle and compact spacing follow Owner-confirmed (6283)/(6285), superseding those portions of the old reference; no new preview round is required.
   - Complete visual peek/look check (`frontend-authoring.md`, `live-ui-workflow.md`) with same-fixture before/after captures and `.vzone` height measurements, confirming `.rhd` no longer wraps `"세션"`, `i-tag` aligns with `.rhist-tog`, and `.vzone` vertical height is visibly compacted.
5. **Verification:**
   - `node agents-plugin-tool/frontend/build.mjs --install` and `npm run --prefix agents-plugin-tool/frontend verify`
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py` (and `--check`)
   - `go -C agents-plugin-tool test -count=1 -run 'TestRailVirtualGroups|TestRailHistory' ./internal/wsdashboard`
   - Playwright browser test via `ws/exec.locked`: `go -C agents-plugin-tool test -tags browser -count=1 -run TestRailVirtualGroupsBrowser ./internal/wsdashboard` (with `WS_PLAYWRIGHT_MODULE`, `NODE_PATH`, `PLAYWRIGHT_BROWSERS_PATH`, `WS_REQUIRE_FRONTEND_BUILD=1`)
   - `go -C agents-plugin-tool test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`
   - `git diff --check`

### Result (47c377e) - 2026-12-20

Replaced `.vtoggle` with the `24×24` `.rref` icon-only toggle using the new `i-tag` sprite symbol, relocated `[data-vgroup-add]` into `.vzone-intro`, removed `.vg-hint`, and compacted `.vzone` density while scoping `.rail .vrow .drgrip` so physical `.rs` grips retain absolute 14px geometry. Same-fixture dark measurements: `.vzone` 145.75px → 88.25px, `.rhd` 42px → 40px with a single title line, toggle 55.95×26px → 24×24px, `.addgroup` height 24px. Captures and metrics under `/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/cardiacboundlessdiametergoldmine/rail-virtual-261220/`.

DnD fixes: exposed `WsRailVirtual.assignDrop`; classic `.rs` body drags over virtual groups highlight `.vgroup` and delegate drops, with sub-5px click preservation and stale highlight cleanup; `.vrow .drgrip[data-drag="1"]` restores virtual grips with `RD_SLOP=5` deferred ghost/click suppression; mouse/pen `.vrow` body drags exclude controls and `.vkids`/`.vkid` children while touch stays grip-only; Escape cancels active virtual row/group drags. Classic virtual target reads/writes coalesce by owner/key through the layout scheduler, and drop-time `rdVGResolveDrop` finalizes the before/after reference before `assignDrop` so release-before-read never defaults to append.

Verification:
- `node agents-plugin-tool/frontend/build.mjs --install` — pass
- `npm --prefix agents-plugin-tool/frontend run verify` (typecheck, test:node, contract) — pass after one transient `board-scroll-controller.test.cjs:134` flake passed on rerun
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` — pass
- `go -C agents-plugin-tool test -count=1 -run 'TestRailVirtualGroups|TestRailHistory' ./internal/wsdashboard` — pass
- `go -C agents-plugin-tool test -count=1 -run 'TestFrontendSourceContract|TestJSTestwaitRatchet' ./internal/frontendcontract` — pass
- `go -C agents-plugin-tool test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil` — pass
- browser `TestRailVirtualGroupsBrowser` via `ws/exec.locked` (Playwright, `WS_REQUIRE_FRONTEND_BUILD=1`) — pass (25.8s), including held-frame classic drop regression
- `git diff --check` — pass
- compared `after/rail-virtual-dark.png` + `after/rail-virtual-light.png` vs `ai-docs/assets/mockups/261218/rail-virtual-groups-view/index.html`: match (origin sublines, icon-only hold-return, physical-workspace assigned placeholder preserved; pill toggle and spacing follow Owner-confirmed (6283)/(6285))

Decisions: compatibility tier T0 transparent (template/SVG/CSS/client-JS/TS only, no store/API/`localStorage` schema change). Review scope `full`: Round 1 (correctness/performance Important, test minor) repaired in `542c5ee`; Round 2 correctness found a classic release-before-queued-read regression, repaired in `47c377ea` with bounded clean closure receipts from correctness and test reviewers.
