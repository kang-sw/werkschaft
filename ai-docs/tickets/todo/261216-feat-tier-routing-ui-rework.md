---
title: "티어 라우팅 설정 UI 리워크 (번들 1행·드래그 끼워넣기, 크기별 예외 스위치, 구체 하네스 모드)"
related:
  261216-feat-unified-model-selector-and-overlay-expansion: coordinate bundle modal model selector column layout without overlapping overlay implementation
---

# Tier routing settings UI rework (1-row bundle slots with drag-insert, per-size exception switch, concrete harness mode)

## Background

The tier routing settings UI (Settings > Tiers) has three usability problems:

1. **Bundle editor modal rows are heavy.** Each tier slot (S / M / L / XL) spends a second row on the badge background setting (`bundle default / harness color / custom color`), shows a static "Ready" line under the model dropdown even though it is not a live connectivity check (it only means harness and model are non-empty), and uses `↑` / `↓` swap buttons plus a text `Copy ▾` menu for reordering and copying.
2. **Routing slot inspectors always show five pointer rows.** The default (`*`) row plus S / M / L / XL rows are always rendered, although most slots never use per-size overrides. The right-hand size dropdown is fixed at ~104px and truncates `* (requested size)` / `* (요청한 크기)`.
3. **Pointing a slot at one concrete `harness + provider + model + effort` needs a named bundle.** Users must author a bundle by hand even for a one-off pin.

This ticket reworks all three in a single FE-only pass, with no backend schema or resolver change.

Current code anchors (verified in this worktree, `agents-plugin-tool/internal/wsdashboard/`):

- `assets/dashboard-settings-tiers-bundle-modal.js` — bundle editor modal. Slot row grid is built around `bm-grid-row` (`:799`, `:817`); the static ready line is `bm-row-status-inline` / `ok-dot` with `js.settings.tier_routing.modal.row_ready` (`:189-191`); `↑` / `↓` call `Ops.swap` (`:871`, `:882`, i18n `modal.move_up` / `modal.move_down`); the copy menu is `openCopyMenu` / `closeCopyMenu` / `bm-copy-pop` (`:293-380`); slot clear is `Ops.clear` (`:920`); the existing mode-switch confirmation banner is `renderModeConfirmBanner` (`:716`).
- `assets/dashboard-settings-tiers-bundle-ops.js` — pure slot operations: `swap`, `copyTo`, `fillAll`, `clear`, `toMulti`, `toSingle`, `validate`, `rewriteBundleRefs`, `applyRenameToRouting`, `invertForSave`.
- `assets/dashboard-settings-tiers-badges.js` — badge state and the modal badge editor: `mount` (`:328`), `seedModal`, `stage`, `tierErrors`, `clearTierSlot` / `clearAllTierSlots`, `stateHarness`.
- `assets/dashboard-settings-tiers-inspector.js` — routing slot inspector. `pointerRow(host, node, selector, primary)` (`:34`) renders one pointer (target select + `sizesel` size select, `:75-78`); the default row is `pointerRow(..., "*", true)` (`:139`) and the S / M / L / XL rows are produced by the `M.SIZES.forEach` loop (`:178-181`); `nodePanel` (`:127`) and `groupPanel` (`:212`) host them.
- `assets/dashboard-settings-tiers-model.js` — pure graph/pointer model: `decode`, `encode`, `setPtr`, `clearSel`, `normalize`, `findBundle`, `findGlobalBundle`, `nodeTargetCheck`, `evalDrop`.
- `assets/dashboard-settings-tiers.js` — entry/state (`edit`, `undo`, `save`, `loadScope`, scope handling).
- CSS: `assets/dashboard-settings-tiers-bundle.css` (`.bm-grid-row` single-slot grids at `:119` / `:121`, `.prow:has(> .tr-ref-badge…)` at `:200`), `assets/dashboard-settings-tiers.css` (`.tr-card .prow { grid-template-columns: minmax(0, 1fr) 104px }` at `:101` — the cause of the size dropdown truncation), `assets/dashboard-settings-tiers-tokens.css`.
- Drag infrastructure for graph edges exists in `assets/dashboard-settings-tiers-drag.js`; the bundle modal slot drag-and-drop is separate and new.
- Onboarding routing editor: `assets/dashboard-onboarding-routing.js` (shares routing editor behavior and must keep working).
- Tests: `testdata/tier-routing-ui.test.cjs`, `tier-routing-ui-harness.cjs`, `tier-routing-bundle-ops.test.cjs`, `tier-routing-badges-ui.test.cjs`, `tier-routing-model.test.cjs`, `tier-routing-scope-ui.test.cjs` (node/DOM), plus `tier-routing-*.browser.cjs` (browser-tagged, targeted opt-in only).

## Decisions

### D1 — Bundle modal: 1-row slots, right-side Copy / Paste / Remove, drag-and-drop always-insert (owner decision (4958)=c)

Compress each S / M / L / XL slot row in the bundle editor modal into one clean row:

- The badge background setting (`bundle default / harness color / custom color`) moves out of its own second row into a clickable badge chip (for example `[Wk]`) placed inline beside the `S/M/L/XL` label. Clicking it opens a compact popover to choose badge mode and color.
- Remove the static "Ready" line under the model dropdown when the slot is valid. It was never a live connectivity check, only non-empty harness + model. Keep the row single-line when valid; show the existing red left accent plus a compact inline validation message only when harness or model is actually missing or invalid.
- Replace the `↑` / `↓` swap buttons and the text `Copy ▾` menu with three compact icon buttons on the right: **Copy**, **Paste**, **Remove** (unset / clear to caller default).
- Reordering tiers uses **drag-and-drop with always-insert semantics**: dropping a slot onto another slot shifts the intermediate slots up or down. It never swaps.
- Keep the model selector column clean and uncluttered so `261216-feat-unified-model-selector-and-overlay-expansion` can replace the dropdown with an expansion overlay without conflict. Keep the shared onboarding routing editor working.

*Rejected:* a 2-icon popover combining copy/swap + unset (`(4958)=a`); 3 icons copy / fill-down / unset (`(4958)=b`); keeping the legacy `↑` / `↓` swap buttons.

### D2 — Batched delivery through the FE-first live-source workflow (owner decisions (4959)=a and (5024)=a)

Implement proposals 1, 2 and 3 (D1, D3, D4/D5) together in one cohesive Phase 1 using the FE-first live-source worktree workflow in `ai-docs/manuals/live-ui-workflow.md`: build bundles, swap the live source onto the local dev daemon for Owner visual verification, iterate if needed, and land after Owner sign-off and full verification and review.

*Rejected:* separate piecemeal passes for the bundle modal alone; a static-mockup-only gate before the live mount.

### D3 — Per-size (S / M / L / XL) exceptions ON/OFF switch and truncation fix (owner decision (5000)=a)

- The single default pointer row stays visible at all times.
- Add an ON/OFF switch for per-size exceptions on each routing slot inspector (groups, playbooks, custom groups).
  - State is derived from stored data only (T0, no new schema flag): OFF when no S / M / L / XL override is stored; ON when any per-size override exists or the user enables the switch.
  - OFF renders only the default pointer row, keeping the live trace immediately visible below it.
  - ON expands the four per-size rows below the default row.
  - Turning the switch OFF while any per-size override is set must show an inline confirmation banner (same pattern as the bundle modal clear confirmation) before clearing those overrides. With no overrides set, OFF collapses immediately with no confirmation.
- Fix the truncation of `* (requested size)` / `* (요청한 크기)` in the right-hand size dropdown caused by the fixed ~104px column (`dashboard-settings-tiers.css:101`, `dashboard-settings-tiers-bundle.css:200`): use flexible / auto width so the label stays legible.

*Rejected:* a full segmented mode that hides the default pointer row (`(5000)=b`); a visual-only collapse that keeps hidden overrides while toggled OFF (`(5000)=c`).

### D4 — Concrete Harness Mode stored as `ws-pin-<id>` single-slot Global bundles (owner decision (5022)=a)

Add a **Concrete Harness Mode** option that lets users pick `harness + provider (when applicable) + model + effort` directly, without authoring a named bundle.

- Storage: each concrete pin is an ordinary single-slot Global bundle in the existing `agent.tier_routing.bundles`, named with the reserved sentinel prefix `ws-pin-<id>` (a valid slug such as `ws-pin-<short-slug-or-hash>`).
- **No backend schema, struct, or resolver change.** Compatibility verdict (source-backed: `agents-plugin-tool/internal/wsconfig/tier_routing.go:61-100`, `agents-plugin-tool/internal/wsconfig/structured.go:175-201`, `ai-docs/manuals/release-compatibility.md:53-91,186-190,279-286`): `v0.55.9` already decodes, resolves and executes ordinary Global bundles with exact harness / provider / model / effort values. Fields rejected by `DisallowUnknownFields()` (such as `$internal` metadata or inline pointer objects) would break `v0.55.9` (T3).
- Compatibility tier: T0 execution, T1 display-degraded. In `v0.55.9` (old UI) `ws-pin-*` entries execute identically and show up as ordinary editable Global bundles.
- New UI behavior:
  - Hide `ws-pin-*` bundles from the user-facing bundle list and from bundle picker dropdowns.
  - Reserve the `ws-pin-` prefix: manual bundle creation or rename to a name starting with `ws-pin-` is a validation error.
  - When a concrete pin is switched back to Tier mode or removed, delete its `ws-pin-*` bundle only if no remaining pointer references it (orphan cleanup).
  - Degrade gracefully if a `ws-pin-*` bundle was renamed or modified in an older UI: treat it as an ordinary bundle or re-resolve cleanly, never crash or drop data.

*Rejected:* a native inline pointer object or `$internal` metadata field on bundle / slot structs (T3, needs a minor bump to `track/0.56`); a separate sibling config key (risks stale-pin drift when an older UI edits routing).

### D5 — Independent Tier / Concrete mode per pointer; Global authoring, Project selection (owner decision (5023)=a)

- Mode is chosen independently on the default target (`*`) — `[Tier mode | Concrete harness mode]` — and independently on each S / M / L / XL exception when the exceptions switch is ON — `[Follow default | Tier mode | Concrete harness mode]`. This allows mixed setups such as default `codex.*` with `XL` pinned to a concrete harness / model / effort, or the reverse.
- Scope policy (T0): creating and editing `ws-pin-*` pins is available in **Global** scope, matching `wsconfig/structured.go:175-201`, which enforces Global-only bundle authoring. In **Project** scope users select from existing Global targets and bundles (reusing Global targets must not trigger a Project-local bundle write rejection). Inline creation of new `ws-pin-*` bundles is disabled in Project scope with a clear hint pointing to Global scope, rather than failing at save.

*Rejected:* allowing Project-local `ws-pin-*` bundle writes in this ticket (needs backend write-policy changes and a compatibility boundary review); forcing one mode across an entire routing slot with no per-size mixing.

## Constraints

- **Manuals to read before editing:** `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/config-settings-ui.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`.
- **Compatibility tier:** T0 execution / T1 display-degraded. No schema, resolver, or Go struct changes; `v0.55.9` executes `ws-pin-*` bundles identically and shows them as normal Global bundles.
- **No Go backend schema or API changes** in this ticket.
- **i18n and live-source asset boundary:** `agents-plugin-tool/internal/wsi18n/tables/*.json` is compiled via `//go:embed tables/*.json` (`internal/wsi18n/i18n.go:31`) and is not refreshed by a live-source asset swap (`live-ui-workflow.md:94-95`). Add every new UI string to all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) under `agents-plugin-tool/internal/wsi18n/tables/`, and make every JS call site supply a sensible inline fallback label so the live-source preview shows no raw i18n keys before a Go daemon rebuild.
- **Live-source mount:** follow `ai-docs/manuals/live-ui-workflow.md` — run `node build.mjs --install` in `agents-plugin-tool/frontend` before the live-source swap, verify live daemon status and HTTP asset/page responses, and preserve the borderless Material tonal surface tokens from `ai-docs/manuals/dashboard-style.md`.
- **Unified test wait criteria:** follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` — no fixed sleeps, no per-test timeout literals; use condition-based waits and inherited harness defaults.
- **Model selector column:** keep it structurally simple (one control per slot row) so the overlay ticket `261216-feat-unified-model-selector-and-overlay-expansion` can replace the dropdown without layout conflict.

## Phases

### Phase 1: Bundle 1-row & DnD insert, per-size exception switch, and ws-pin- concrete harness mode

Implement D1, D3, D4 and D5 together.

**Implementation scope**

- Bundle modal (`dashboard-settings-tiers-bundle-modal.js`, `dashboard-settings-tiers-badges.js`, `dashboard-settings-tiers-bundle-ops.js`, `dashboard-settings-tiers-bundle.css`):
  - 1-row slot layout with the inline badge chip and popover; remove the static ready line; keep the invalid-state accent and compact inline message.
  - Replace `↑` / `↓` and `openCopyMenu` with Copy / Paste / Remove icon buttons; add a pure `Ops` insert operation (shift intermediate slots, no swap) used by drag-and-drop in both directions; retire or repurpose `Ops.swap` if it becomes unused.
  - Keyboard- and screen-reader-reachable alternative for DnD per `frontend-authoring.md`.
- Routing inspector (`dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers.css`):
  - Exceptions ON/OFF switch derived from stored `S/M/L/XL` pointers, with the inline clear-confirmation banner when overrides exist.
  - Size dropdown width fix.
  - Per-pointer mode selector (Tier / Concrete, plus Follow default for per-size rows) and the concrete-pin editor (harness, provider when applicable, model, effort).
- Model layer (`dashboard-settings-tiers-model.js` and, if cleaner, a small new helper next to it): `ws-pin-` slug generation, detection, hide-from-lists filtering, reserved-prefix validation, reference counting for orphan cleanup, fallback on renamed / modified pins. Keep pure functions free of DOM.
- Shared onboarding routing editor (`dashboard-onboarding-routing.js`): verify it still works with the new inspector pieces and with hidden `ws-pin-*` bundles; adjust only as needed.
- Scope handling (`dashboard-settings-tiers.js`): Project scope offers Global targets only and disables concrete-pin creation with a hint.
- i18n: all new strings in all 11 tables plus inline JS fallbacks (see Constraints).
- Tests under `agents-plugin-tool/internal/wsdashboard/testdata/` (extend `tier-routing-ui.test.cjs`, `tier-routing-bundle-ops.test.cjs`, `tier-routing-badges-ui.test.cjs`, `tier-routing-model.test.cjs`, `tier-routing-scope-ui.test.cjs`, using `tier-routing-ui-harness.cjs`), covering:
  - 1-row badge chip popover (mode and color choice);
  - ready line hidden when valid, invalid accent and message when harness or model is missing;
  - Copy / Paste / Remove actions;
  - DnD always-insert reordering, upward and downward, never a swap;
  - exceptions switch ON/OFF, confirmation banner when OFF with overrides set, no banner when OFF with none;
  - size dropdown non-truncation layout (label not clipped at its width);
  - `ws-pin-*` concrete mode: creation, edit, hidden from the bundle list and pickers, reserved-prefix rejection on create and rename, orphan cleanup, fallback when a pin bundle was renamed;
  - independent default + S/M/L/XL mode mixing;
  - Project-scope guard: concrete-pin creation disabled, Global targets selectable without a write rejection.

**Live-source preview handoff**

After the unit/DOM tests pass, build the bundles, swap the live source onto the local dev daemon per `live-ui-workflow.md`, verify daemon status and HTTP asset/page responses, and hand the live URL to the Owner for visual verification (bundle modal 1-row layout, DnD feel, exceptions switch, concrete mode in Global and Project scope, onboarding routing editor). Iterate on Owner feedback; land only after Owner sign-off, full verification and review.

**Verification checklist** (host-neutral)

1. `cd agents-plugin-tool/frontend && node build.mjs --install`
2. `npm run --prefix agents-plugin-tool/frontend typecheck`
3. `node --test agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-*.test.cjs` — covers every case listed under Tests above.
4. `python3 scripts/generate-package-assets.py` (asset parity check).
5. Go verification through `ws/exec.locked`: check the local `exec.lock_profiles` via `ws/config.get` / `local-machine-context.local.md`; use a configured remote offload profile when one exists, otherwise run local `ws/exec.locked` omitting `profile`. Command: `go test ./internal/frontendcontract/... ./internal/wsi18n/... ./internal/wsdashboard/...` (untagged; no unfiltered `-tags browser` sweeps, per the frontend fast-verify policy).
6. Independent full code review per project `review_phase=full`.
