---
title: "가상 그룹 삭제 버튼 1초 홀드(radial hold-to-delete) 적용"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: a0d89183d580bf98
completed: 2026-12-22
---

# Virtual Group Delete Button 1-Second Radial Hold

## Background

The session rail's virtual-group delete button (`[data-vgroup-delete]` at `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:638` and `agents-plugin-tool/frontend/src/rail-virtual-groups.ts:630-666, 1071-1075`) currently triggers on a single click: empty groups are deleted immediately (`POST {op:"delete", id, confirm:false}`) with zero confirmation, while non-empty groups pop up a `window.wsConfirm` modal.

This one-shot behavior makes accidental deletion too easy compared to other destructive rail/composer actions that already use the shared `window.WsHoldConfirm` 1-second radial hold controller (e.g., User Commands delete at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-ucmd.js:25, 497-533`). Meanwhile, `rail-virtual-groups.ts:1087-1109` already integrates `WsHoldConfirm` (using the local `HoldConfirmApi` declaration at `agents-plugin-tool/frontend/src/rail-virtual-groups.ts#L18-L36` and Window binding at `#L50-L55`) and radial ring styling (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-virtual.css:61-71`) for the 600ms hold-to-return control.

## Decisions

- **(6453) Unify virtual-group deletion on a 1-second (`1000ms`) radial hold with immediate deletion on completion (confirmed by Owner `6453=a`):**
  - Both empty and non-empty virtual groups require a full `1000ms` hold on `[data-vgroup-delete]` before deleting.
  - Once the 1-second hold completes and releases inside the button (or via keyboard Space/Enter hold), delete/ungroup immediately by sending `POST {op:"delete", id, confirm:true}` without opening a secondary `window.wsConfirm` modal.
  - **Rejected:** `(6453)=b` — keeping a secondary `window.wsConfirm` modal after completing a 1-second hold on non-empty groups (rejected as redundant double-confirmation inconsistent with User Commands delete, since deleting a virtual group only ungroups sessions rather than terminating them).
- **Reuse existing `window.WsHoldConfirm` controller and radial progress styling (announced in `p169`, confirmed with `6453=a`):**
  - Delegate `[data-vgroup-delete]` through the existing local typed API `HoldConfirmApi` in `agents-plugin-tool/frontend/src/rail-virtual-groups.ts#L18-L36` (`window.WsHoldConfirm`, declared at `#L50-L55`) at `duration: 1000` in radial mode, inheriting pointer-leave/pointer-cancel/Escape cancellation, disabled/`aria-disabled` guards, click suppression, and Space/Enter keyboard hold support from `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js#L21-L26` and `#L157-L333`.
  - Add radial hold-progress styling for `.vg-act[data-vgroup-delete]` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-virtual.css` consistent with `.vg-act` and the existing rail radial hold ring (`dashboard-rail-virtual.css:61-71`) / User Commands radial fill (`dashboard-composer-ucmd.css:719-776`).
- **Update localized button label/tooltip across all 11 locale tables (announced in `p169`, confirmed with `6453=a`):**
  - Update `rail.virtual.delete` (title / `aria-label` in `agents-plugin-tool/internal/wsi18n/tables/*.json` across all 11 locales) so hover tooltip and assistive label indicate the 1-second hold action (e.g., Korean `"가상 그룹 삭제 (1초 길게 누르기)"`, English `"Delete virtual group (hold 1s)"`, matching the other 9 locales).
- **Compatibility tier: `T0` transparent:**
  - Pure frontend interaction, CSS, generated assets, and i18n string update. The existing backend delete endpoint contract (`POST {op:"delete", id, confirm:true}`) is untouched.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):**
  - Do not introduce arbitrary fixed sleeps or per-test timeout literals in tests; drive hold progression cleanly (real pointer/keyboard hold semantics or condition-based assertions on `data-hold-state="holding"` / `data-hold-state="ready"` / DOM removal).
- **No residual dead modal path:**
  - Remove the obsolete single-click `[data-vgroup-delete]` branch (`rail-virtual-groups.ts:1071-1075`) and obsolete `window.wsConfirm` prompt flow inside `deleteGroup` (`rail-virtual-groups.ts:630-666`). Verify whether `js.rail.virtual.delete_confirm` i18n keys are referenced anywhere else before removing or keeping them cleanly so i18n parity tests stay green.
- **Asset build sync:**
  - Rebuild frontend bundles into git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/`; `agents-plugin-tool/internal/wsdashboard/generated_assets.go#L15-L24` embeds that directory (it is a handwritten loader, not generated output) per `ai-docs/manuals/frontend-authoring.md`.

## Prior Art

- Approved rail visual reference inherited from `261218-feat-rail-virtual-groups-view` and `261220-feat-rail-virtual-groups-icon-toggle-dnd-and-density`: `ai-docs/assets/mockups/261218/rail-virtual-groups-view/index.html`; preserve surrounding rail layout, with the confirmed (6453) delete gesture replacing the older delete behavior.
- Shared hold controller: `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js:157-435` (`window.WsHoldConfirm`) and the rail-local typed API at `agents-plugin-tool/frontend/src/rail-virtual-groups.ts#L18-L36`; `agents-plugin-tool/frontend/src/lib/hold-confirm.ts#L16-L25` exposes attach only and is not imported by the rail.
- Existing 1000ms destructive delete pattern: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-ucmd.js:25, 497-533` (`UCMD_HOLD_MS = 1000`), CSS `dashboard-composer-ucmd.css:719-776`, tests `testdata/composer-usercmd-compact.test.cjs:570-607`.
- Existing virtual-rail hold integration: `agents-plugin-tool/frontend/src/rail-virtual-groups.ts:1087-1109` (600ms hold-to-return) and radial ring CSS `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-virtual.css:61-71`.

## Prior Decisions

- 261220-feat-rail-virtual-groups-icon-toggle-dnd-and-density (2026-12-21, commit): "Owner decisions (6283)=a and (6285)=a; Compatibility Tier T0 transparent" — bearing: constrains
- 261218-feat-rail-virtual-groups-view (2026-12-18, commit): "Implements ticket 261218-feat-rail-virtual-groups-view (T0 standalone store/API + Virtual Groups rail UI, Phases 1-2 closed to .done)." — bearing: supports
- b9ddacd6a5 (2026-12-18, commit): "Rail swap gate releases after busy POST/drag/hold cancel/group form close, treats open [data-vgroup-form] as editing/busy, and only syncs visible non-collapsed rails." — bearing: constrains
- a9ae7eebfb (2026-12-18, commit): "Client-side t() reads window.wsI18n.t, which only carries js.* keys" — bearing: constrains
- 6ba727877d (2026-12-18, commit): "Round 2 review fixes: Home docked rail bypasses collapsed/narrow visibility checks, reapply no longer calls getClientRects, and data-home-rail is observed for deferred sync." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | rail-virtual-groups.ts; frontend/src/lib/rail-virtual-groups-model.ts; dashboard-rail-virtual.css; internal/wsi18n/tables/*.json; rail-virtual-groups.browser.cjs |
| scope.surface | public-interface | Existing dashboard delete gesture, tooltip and accessibility label change; POST /rail/virtual-groups shape preserved |
| scope.new_public_symbol | no | VIRTUAL_GROUP_DELETE_HOLD_MS is an internal frontend module constant; no new external API |
| scope.new_type_contract | no | Existing HoldConfirmApi delegate and delete request reused; rail-virtual-groups.ts#L18-L36; rail_virtual_groups.go#L643-L660 |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/rail-virtual-groups.browser.cjs#L246-L271 |
| complexity.reuse_points | confirmed | WsHoldConfirm delegate already used by setupHold at rail-virtual-groups.ts#L1087-L1114; UCMD_HOLD_MS = 1000 in dashboard-composer-ucmd.js#L25 |
| complexity.side_effect_risk | moderate | Deletes group membership through existing postBusy; delegate cancellation interacts with rail swap gate |
| risk.correctness | moderate | Short tap and cancelled hold must never post; completed release must post once with confirm true |
| risk.fit | moderate | New delete delegate shares the existing return hold controller lifecycle and radial styles |
| risk.test | moderate | Browser acceptance must distinguish ready state from release and cover pointer and keyboard cancellation |
| risk.security_or_contract | moderate | Destructive UI confirmation changes for populated groups; existing same-origin view-metadata endpoint remains unchanged at rail_virtual_groups_route.go#L10-L31 |

## Phases

### Phase 1: Convert `[data-vgroup-delete]` to 1-second radial hold and update tests & i18n

1. **Frontend controller & handler (`agents-plugin-tool/frontend/src/rail-virtual-groups.ts`, `agents-plugin-tool/frontend/src/lib/rail-virtual-groups-model.ts`):**
   - Define `VIRTUAL_GROUP_DELETE_HOLD_MS = 1000` (alongside the existing return-hold constant in `agents-plugin-tool/frontend/src/lib/rail-virtual-groups-model.ts`).
   - Delegate `[data-vgroup-delete]` through `WsHoldConfirm` in radial mode with `duration: 1000`, registering cleanup alongside the existing rail hold delegate so lifecycle teardown releases listeners cleanly.
   - Remove the plain click dispatch for `[data-vgroup-delete]` (`rail-virtual-groups.ts:1071-1075`) so an ordinary click or short tap never triggers `deleteGroup`.
   - Simplify `deleteGroup` (`rail-virtual-groups.ts:630-666`) so completing the 1-second hold directly posts `{op: "delete", id, confirm: true}` for both empty and non-empty groups without calling `window.wsConfirm`.
2. **Styling (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-virtual.css`):**
   - Style `.vg-act[data-vgroup-delete]` with danger-toned radial hold progress (`data-hold-state="holding"` / `.d-hold-active` and `data-hold-state="ready"` / `.d-hold-ready`) using canonical dashboard CSS tokens (`ai-docs/manuals/dashboard-style.md`) and `var(--d-hold-dur, 1000ms)`.
   - Ensure the button hit target, borderless tonal surface styling, and ready-state visual feedback remain clear in both dark and light themes.
3. **Localization (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Update `rail.virtual.delete` across all 11 locale tables to communicate the 1-second hold interaction (preserving parity across all locale files and keeping `wsi18n` tests green).
   - Audit whether any `js.rail.virtual.delete_confirm` keys become unused; remove them cleanly across all 11 locales only if unreferenced anywhere else, or leave untouched if still referenced.
4. **Generated assets & verification:**
   - Rebuild frontend bundles (`npm run build` / asset generation) and verify `npm run verify` passes cleanly.
   - Update `agents-plugin-tool/internal/wsdashboard/testdata/rail-virtual-groups.browser.cjs` (around `:262-269`) to cover:
     - Single click / early release (< 1000ms) and pointer-leave cancellation do NOT delete either an empty or a non-empty virtual group;
     - Full 1000ms hold + inside release deletes an empty virtual group immediately;
     - Full 1000ms hold + inside release deletes a non-empty virtual group immediately (`confirm: true`, NO `.ws-confirm` modal) and returns its sessions to the rail;
     - Keyboard hold (Enter/Space) completes deletion and Escape cancels cleanly.
   - Capture the implemented delete button in idle, holding, and ready states in dark and light themes. Compare the result side by side with `ai-docs/assets/mockups/261218/rail-virtual-groups-view/index.html` for surrounding rail layout and the existing radial reference at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-virtual.css:61-71` / `dashboard-composer-ucmd.css:719-776` for hold feedback; record the confirmed (6453) gesture change and any accepted deviations.
   - Run `go test ./internal/wsi18n/...` and `go test ./internal/wsdashboard -run TestRailVirtualGroups` separately from `agents-plugin-tool/` (the rail filter does not select i18n tests), then `go test -tags browser ./internal/wsdashboard -run '^TestRailVirtualGroupsBrowser$'` (`agents-plugin-tool/internal/wsdashboard/rail_virtual_groups_browser_test.go#L1-L17`) with Playwright env (`NODE_PATH`, `WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`, `WS_REQUIRE_FRONTEND_BUILD=1`), confirming 0 console/page errors and reviewing the expected ticket implementation diff with `git diff --check`.

### Result (759e84fce3dc) - 2026-12-22

Converted `[data-vgroup-delete]` on the session rail virtual-group header from a single-click / `window.wsConfirm` flow to a `1000ms` radial hold via the existing `window.WsHoldConfirm.delegate` controller, with immediate deletion (`POST {op: "delete", id, confirm: true}`) on completion and release inside the button (or via keyboard `Enter`/`Space`).

- **What landed (`2975999dd6a1..759e84fce3dc`, 18 files, +317 / -87):**
  - `agents-plugin-tool/frontend/src/lib/rail-virtual-groups-model.ts` & `.test.ts`: added `VIRTUAL_GROUP_DELETE_HOLD_MS = 1000` and asserted it in unit tests.
  - `agents-plugin-tool/frontend/src/rail-virtual-groups.ts`: delegated `.vg-act[data-vgroup-delete]` through `WsHoldConfirm.delegate` (`mode: "radial"`, `duration: VIRTUAL_GROUP_DELETE_HOLD_MS`), wired cancellation on `reapply(!viewOn)`, `setViewMode(false)`, and `visibilitychange(hidden)` alongside `holdDelegate`, removed plain click dispatch in `onClick`, and simplified `deleteGroup` to immediately post `{op: "delete", id, confirm: true}` without `window.wsConfirm` / `window.confirm`.
  - `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js` & `testdata/hold-confirm.test.cjs`: extended `startHold` row fallback from `.rs || .vrow` to `.rs || .vrow || .vgroup` so `.vgroup` gets/clears `.d-holding` during delete holds while nested `.vrow` holds keep scoping to `.vrow`; added fake-clock unit test verifying `.vgroup` holding cleanup and `.vrow` precedence.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-virtual.css`: added `position: relative`, `overflow: hidden`, `isolation: isolate`, `touch-action: none`, `user-select: none`, and `opacity: 1` while holding/ready on `.vg-act[data-vgroup-delete]`, reusing the existing danger-toned `--wb-fail` / `d-hold-radial` compositor animation pattern from `.rail .rforget` and `.rail .drstop.d-stop-unsafe` with `prefers-reduced-motion: reduce` static fallback.
  - `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locales): updated `rail.virtual.delete` across all 11 locale tables (`en`: `"Delete virtual group (hold 1s)"`, `ko`: `"가상 그룹 삭제 (1초 길게 누르기)"`, plus localized `ja`, `de`, `es`, `fr`, `it`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), and removed unused `js.rail.virtual.delete_confirm` and `js.rail.virtual.delete` keys across all 11 locales (only referenced by the removed `ask()` modal, and enforced by `wsi18n/keys_test.go`).
  - `agents-plugin-tool/internal/wsdashboard/testdata/rail-virtual-groups.browser.cjs`: replaced the modal delete assertions with full acceptance covering tooltip/`aria-label` in `en` and `ko`, CSS geometry/visibility (`position: relative`, `touch-action: none`, `overflow: hidden`, `opacity: 1`), plain click / early release / pointer-leave cancellation sending zero delete POSTs on both empty and non-empty groups, full 1000ms pointer hold deleting both empty and non-empty groups with `{op: "delete", id, confirm: true}` and no `.ws-confirm` modal (returning `boardsession` to the physical rail), keyboard `Escape` cancel and `Enter`/`Space` completion, and `prefers-reduced-motion: reduce` disabling the radial animation.
- **Verification:**
  - `cd agents-plugin-tool/frontend && node build.mjs && npm run verify`: pass (exit 0; typecheck, unit tests, node suites incl. `hold-confirm.test.cjs`, `TestFrontendSourceContract*`, `TestJSTestwaitRatchet`).
  - `cd agents-plugin-tool && go test -count=1 ./internal/wsi18n/...`: pass (`12.050s`).
  - `cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run TestRailVirtualGroups`: pass (`2.491s`).
  - `WS_REQUIRE_FRONTEND_BUILD=1 WS_RAIL_VIRTUAL_SHOTS=... go test -count=1 -v -tags browser ./internal/wsdashboard -run '^TestRailVirtualGroupsBrowser$'`: pass (`34.12s`, 0 console/page errors).
  - `git diff --check`: clean.
  - Visual comparison: inspected `delete-{idle,holding,ready}-{dark,light}.png` and `rail-virtual-dark.png` (captured under `/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/cardiacboundlessdiametergoldmine/vgroup-del-shots`) against `ai-docs/assets/mockups/261218/rail-virtual-groups-view/index.html` and `.rforget`/`.drstop.d-stop-unsafe` radial fill — match, zero clipping or flicker, clear danger contrast in both dark and light themes; confirmed (6453) hold gesture replaces prior single-click/modal behavior.
- **Review (`full`, range `2975999dd6a1d8ff283ff1f0bb0bc3da74567f64..759e84fce3dc4d984f01ce7743174c0883b182ec`, 0 findings, 0 unresolved escalations):**
  - R1 `fit:medium` (clean): `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/86691b17-01-findings.md`
  - R1 `test:medium` (clean): `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/b8d98ada-01-findings.md`
  - R1 `correctness:medium` (clean, emitted escalation cleared below): `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/cce8b732-01-findings.md`
  - R1 `performance:medium` (clean, emitted escalation cleared below): `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/e39fb2c3-01-findings.md`
  - Uncapped `:large` selective escalation clearance (`outcome: clear`, consolidated `id:unwantedstylusfreightfootpath`): `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/46977ebb-01-findings.md`
    - `correctness:large` clean (`coilpuggardenunquote`, `2026-12-21T15:26:20Z`): `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/0ca8b983-01-findings.md`
    - `performance:large` clean (`nearlysaucinesswheneveruniformed`, `2026-12-21T15:25:54Z`): `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/ea6a4d54-01-findings.md`
- **Decisions:**
  - Compatibility tier `T0` transparent (existing `POST /rail/virtual-groups` `{op: "delete", id, confirm: true}` contract unchanged).
  - Removed both `js.rail.virtual.delete` and `js.rail.virtual.delete_confirm` across all 11 locale tables because neither remained referenced after removing the `wsConfirm` modal and `wsi18n/keys_test.go` forbids unused English keys.
