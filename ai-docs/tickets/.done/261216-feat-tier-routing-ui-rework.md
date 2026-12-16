---
title: "티어 라우팅 설정 UI 리워크 (번들 1행·드래그 끼워넣기, 크기별 예외 스위치, 구체 하네스 모드)"
related:
  261216-feat-unified-model-selector-and-overlay-expansion: coordinate bundle modal model selector column layout without overlapping overlay implementation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 693d9d45b72082f3
sage-review-completeness-reviewed: 693d9d45b72082f3
completed: 2026-12-16
---

# Tier routing settings UI rework (1-row bundle slots with drag-insert, per-size exception switch, concrete harness mode)

## Background

The tier routing settings UI (Settings > Tiers) has three usability problems:

1. **Bundle editor modal rows are heavy.** Each tier slot (S / M / L / XL) spends a second row on the badge background setting (`bundle default / harness color / custom color`), shows a static "Ready" line under the model dropdown even though it is not a live connectivity check (it is appended unconditionally for a sized row), and uses `↑` / `↓` swap buttons plus a text `Copy ▾` menu for reordering and copying.
2. **Routing slot inspectors always show five pointer rows.** The default (`*`) row plus S / M / L / XL rows are always rendered, although most slots never use per-size overrides. The right-hand size dropdown is fixed at ~104px and truncates `* (requested size)` / `* (요청한 크기)`.
3. **Pointing a slot at one concrete `harness + provider + model + effort` needs a named bundle.** Users must author a bundle by hand even for a one-off pin.

This ticket reworks all three in a single FE-only pass, with no backend schema or resolver change.

Current code anchors (verified in this worktree, `agents-plugin-tool/internal/wsdashboard/`):

- `assets/dashboard-settings-tiers-bundle-modal.js` — bundle editor modal. Slot row grid is built around `bm-grid-row` (`:799`, `:817`); the static ready line is `bm-row-status-inline` / `ok-dot` with `js.settings.tier_routing.modal.row_ready` (`:189-191`); `↑` / `↓` call `Ops.swap` (`:871`, `:882`, i18n `modal.move_up` / `modal.move_down`); the copy menu is `openCopyMenu` / `closeCopyMenu` / `bm-copy-pop` (`:293-380`); slot clear is `Ops.clear` (`:920`); the existing mode-switch confirmation banner is `renderModeConfirmBanner` (`:716`).
- `assets/dashboard-settings-tiers-bundle-ops.js` — pure slot operations: `swap`, `copyTo`, `fillAll`, `clear`, `toMulti`, `toSingle`, `validate`, `rewriteBundleRefs`, `applyRenameToRouting`, `invertForSave`.
- `assets/dashboard-settings-tiers-badges.js` — badge state and the modal badge editor: `mount` (`:328`), `seedModal`, `stage`, `tierErrors`, `clearTierSlot` / `clearAllTierSlots`, `stateHarness`.
- `assets/dashboard-settings-tiers-inspector.js` — routing slot inspector. `pointerRow(host, node, selector, primary)` (`:34`) renders one pointer (target select + `sizesel` size select, `:75-78`); the default row is `pointerRow(..., "*", true)` (`:139`) and the S / M / L / XL rows are produced by the `M.SIZES.forEach` loop (`:178-181`); `nodePanel` (`:127`) hosts them; `groupPanel` (`:212`) is the new-group creation form, not a pointer-row inspector (`:213-227`).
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
- Remove the static "Ready" line under the model dropdown when the slot is valid. It was never a live connectivity check; the sized-row status is appended unconditionally (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-bundle-modal.js#L185-L192`). Keep the row single-line when valid; show the existing red left accent plus a compact inline validation message only when harness or model is actually missing or invalid.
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
  - Initial state is derived from stored data (T0, no new schema flag): OFF when no S / M / L / XL override is stored; ON when any per-size override exists. Enabling with no overrides uses editor-session-only expansion per D6.
  - OFF renders only the default pointer row, keeping the live trace immediately visible below it.
  - ON expands the four per-size rows below the default row.
  - Turning the switch OFF while any per-size override is set must show an inline confirmation banner (same pattern as the bundle modal clear confirmation) before clearing those overrides. With no overrides set, OFF collapses immediately with no confirmation.
- Fix the truncation of `* (requested size)` / `* (요청한 크기)` in the right-hand size dropdown caused by the fixed ~104px column (`dashboard-settings-tiers.css:101`, `dashboard-settings-tiers-bundle.css:200`): use flexible / auto width so the label stays legible.

*Rejected:* a full segmented mode that hides the default pointer row (`(5000)=b`); a visual-only collapse that keeps hidden overrides while toggled OFF (`(5000)=c`).

### D4 — Concrete Harness Mode stored as `ws-pin-<id>` single-slot Global bundles (owner decision (5022)=a)

Add a **Concrete Harness Mode** option that lets users pick `harness + provider (when applicable) + model + effort` directly, without authoring a named bundle.

- Storage: each concrete pin is an ordinary single-slot Global bundle in the existing `agent.tier_routing.bundles`, named with the reserved sentinel prefix `ws-pin-<id>` (a valid slug such as `ws-pin-<short-slug-or-hash>`).
- **No backend schema, struct, or resolver change.** Compatibility verdict (source-backed: `agents-plugin-tool/internal/wsconfig/tier_routing.go#L61-L100` (bundle shape), `agents-plugin-tool/internal/wsconfig/tier_routing.go#L127-L135` (strict decoder), `agents-plugin-tool/internal/wsconfig/tier_routing.go#L822-L831` (resolved slot fields), `agents-plugin-tool/internal/wsconfig/structured.go#L194-L201` (Project write guard), verified against tag `v0.55.9` as well as this tree, `ai-docs/manuals/release-compatibility.md:53-91,186-190,279-286`): `v0.55.9` already decodes, resolves and executes ordinary Global bundles with exact harness / provider / model / effort values. Fields rejected by `DisallowUnknownFields()` (such as `$internal` metadata or inline pointer objects) would break `v0.55.9` (T3).
- Compatibility tier: T0 execution, T1 display-degraded. In `v0.55.9` (old UI) `ws-pin-*` entries execute identically and show up as ordinary editable Global bundles.
- New UI behavior:
  - Hide recognized concrete pins (prefix plus single-slot structure, per D8) from the user-facing bundle list and bundle picker dropdowns; fallback ordinary bundles remain visible.
  - Reserve the `ws-pin-` prefix: manual bundle creation or rename to a name starting with `ws-pin-` is a validation error.
  - When a concrete pin is switched back to Tier mode or removed, prune unreferenced unsaved draft pins immediately; conservatively retain already-saved Global pins per D7.
  - Degrade gracefully if a `ws-pin-*` bundle was renamed or modified in an older UI: retain concrete recognition while prefix and single-slot structure remain intact; otherwise expose it as an ordinary bundle per D8, never crash, drop data or force an overwrite.

*Rejected:* a native inline pointer object or `$internal` metadata field on bundle / slot structs (T3, needs a minor bump to `track/0.56`); a separate sibling config key (risks stale-pin drift when an older UI edits routing).

### D5 — Independent Tier / Concrete mode per pointer; Global authoring, Project selection (owner decision (5023)=a)

- Mode is chosen independently on the default target (`*`) — `[Tier mode | Concrete harness mode]` — and independently on each S / M / L / XL exception when the exceptions switch is ON — `[Follow default | Tier mode | Concrete harness mode]`. This allows mixed setups such as default `codex.*` with `XL` pinned to a concrete harness / model / effort, or the reverse.
- Scope policy (T0): creating and editing `ws-pin-*` pins is available in **Global** scope, matching `agents-plugin-tool/internal/wsconfig/structured.go#L194-L201`, which enforces Global-only bundle authoring. In **Project** scope users select from existing Global targets and bundles (reusing Global targets must not trigger a Project-local bundle write rejection). Inline creation of new `ws-pin-*` bundles is disabled in Project scope with a clear hint pointing to Global scope, rather than failing at save.

*Rejected:* allowing Project-local `ws-pin-*` bundle writes in this ticket (needs backend write-policy changes and a compatibility boundary review); forcing one mode across an entire routing slot with no per-size mixing.

### D6 — Editor-session-only empty exception expansion (owner decision (5035)=a)

When the user enables per-size exceptions with no overrides filled, keep the switch expanded only in the current open Settings editor session. Do not save empty placeholder entries. Reopening, cancelling or resetting derives expansion from actual saved overrides; no schema flag is introduced.

*Rejected:* persisting empty overrides or a new expansion flag (would change routing data for presentation state); keeping empty expansion across editor sessions (contradicts the confirmed saved-data initialization).

### D7 — Conservative concrete-pin cleanup (owner decision (5036)=a)

When leaving concrete mode, prune unsaved draft pins immediately once unreferenced within the draft. Keep already-saved Global pins conservatively: the editor cannot inspect unopened projects' references. Current displayed references cover Global and the selected Project only (`agents-plugin-tool/internal/mcp/dashboard_tier_routing.go:250-251,401-415`; `agents-plugin-tool/internal/wsconfig/tier_routing_scope.go:64-89`). Do not add backend enumeration or delete saved pins based on the displayed reference count.

*Rejected:* deleting saved pins using only loaded-scope references (could break unopened projects); adding backend/API enumeration in this FE-only ticket.

### D8 — Structural concrete-pin recognition and lossless fallback (owner decision (5037)=a)

Recognize a bundle as concrete mode while both its `ws-pin-` prefix and single-slot structure remain intact, including after valid edits in the old UI. Read its current values. If converted to multi-slot or renamed without the prefix, fall back transparently to an ordinary bundle, visible in ordinary bundle lists and pickers. Preserve routing data and pointers without forced overwrite; surface unresolved-target validation if an older UI left a dangling reference.

*Rejected:* assuming every sentinel-prefixed bundle remains a concrete pin regardless of shape; requiring unavailable older-UI edit provenance; dropping or silently rewriting edited/renamed bundle data.

### D9 — Required frontend logic boundary and fallback acceptance (auto-confirmed technical decisions (5038), (5039))

- **(5038) [technical]:** Required strict-TypeScript implementation for new independent pin logic, with thin existing-JS adapters, over optional TypeScript placement: the mandatory frontend authoring boundary must hold for every implementation path (`ai-docs/manuals/frontend-authoring.md:29-36`).
- **(5039) [technical]:** Explicit dangling-reference acceptance coverage over relying on general renamed-bundle coverage: D8 requires unresolved-target validation and preserved pointer data, which needs a direct regression case.

*Rejected:* optional TypeScript for new independent logic; fallback coverage that omits the dangling-pointer outcome. Both items are auto-confirmed autonomous completeness-review fixes.

### D10 — Source-backed safeguards (auto-confirmed reviewer autonomous items)

- **(5040) [technical]:** Register the new TS module through frontend/build.mjs (IIFE entry, pruneStale keep list, inlined list), script_bundles.go and pages.go, following bundle-badge, rather than relying on an asset-only swap. Rebuild/reload the dev daemon from this worktree before preview. Add an asset-order test and load the module in tier-routing-ui-harness.cjs. This is asset registration, not schema/API change.
- **(5041) [technical]:** Filter recognized pins across every frontend bundle surface, rather than only the palette: graph palette and Project bare picker, bundle matrix, new-group select, New Session picker and companion tier options. Map pin wires/layout/focus/legend to their harness card. Keep findBundle/decode unfiltered and ordinary fallback bundles visible. Agent-facing BundleTokens() lists remain outside this frontend ticket.
- **(5042) [technical]:** Generate fresh collision-checked identities per pointer rather than deduplicating by content hash, to preserve D5 independence. Check nodes, current/saved bundles and pending rename sources. Edit in place only for a single loaded reference; otherwise copy-on-write for the edited pointer. Explain that saved Global in-place edits also affect Project references, as with ordinary Global bundles.
- **(5043) [announced]:** Clear the default override on Concrete-to-Tier transition, rather than substituting explicit caller: 261205-feat-settings-tier-routing-graph-visual-encoding-and-caller-unification (commit 47e8821943) preserves implicit fallthrough versus explicit bare bypass. Follow default clears a size selector; selecting Caller stores explicit @caller.<size|*>. Existing omitted, @caller and @lead pointers display as Tier without rendering/toggling rewrites. Keep bare-bypass noneOk and locked-on behavior.
- **(5044) [technical]:** Keep incomplete concrete inputs and D6 expansion in editor state outside inspector DOM rather than writing invalid routing: graph edits rebuild the inspector. Commit validated pin plus pointer in one undoable host.edit.
- **(5045) [technical]:** Reject reserved prefixes only for new/changed names rather than unchanged fallback bundles, which D8 permits editing. Suggest non-reserved clone names and reserve the prefix for new group names too.
- **(5047) [technical]:** Retire all superseded operations/CSS/translation keys/assertions rather than keeping dormant legacy controls. Retain row_ready while renderSinglePreviewBar uses it, or retire both together.
- **(5048) [technical]:** Compare translation output with its literal key before applying inline fallback rather than passing fallback text as a wsT interpolation argument. Use targeted browser/live visual non-clipping proof plus a CSS contract assertion rather than Node VM geometry.

*Rejected:* asset-only registration; incomplete filtering; content-hash deduplication; generic caller rewrites; invalid routing drafts; blanket unchanged-name rejection; incomplete retirement; interpolation arguments as fallback; Node-only layout proof.

### D11 — Slot and badge move/copy/clear together (owner decision (5046)=a)

Insert shifts the slot and its badge override together, including unset slots. Copy/Paste copies the badge as part of the slot payload; Paste is available on unset rows. Remove clears both slot and badge.

*Rejected:* leaving badges anchored to their size row while moving/copying only slot values.

### D12 — Complete pin presentation and verification contract (auto-confirmed technical decision (5049))

**(5049) [technical]:** Specify shape-aware token filtering, human-readable pin route text, TypeScript unit verification and manual synchronization rather than leaving these consumers implicit; the design review identified concrete existing consumers that otherwise violate D8 or the required frontend verification boundary.

- For token-only New Session/companion bundle lists, filter only bare `ws-pin-<id>` bundle tokens; preserve `ws-pin-<id>:<size>` multi-slot fallback entries. `BundleTokens()` encodes this distinction (`agents-plugin-tool/internal/wsconfig/tier_routing.go:805`). Filter displayed options only; retain saved companion pin values and `valueHarness` resolution (`dashboard-settings-companion-agents.js:239-246`).
- For recognized pins, show harness/model/effort in route chips, hover tooltips, dock trace and inspector live trace instead of raw generated pin ids; ordinary fallback bundles retain ordinary bundle labels.
- Add strict-TypeScript unit tests for the new pin module and run frontend `verify` (typecheck plus unit tests), not only `typecheck`. Update the tier-routing paragraph in `ai-docs/manuals/config-settings-ui.md` to match the module and behavior changes.

*Rejected:* prefix-only filtering of multi-slot fallback tokens; rewriting saved values while filtering options; exposing raw generated ids as route labels; typecheck-only frontend verification; leaving the editor inventory/manual stale.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

- **Manuals to read before editing:** `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/config-settings-ui.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`.
- **Compatibility tier:** T0 execution / T1 display-degraded. No schema, resolver, or Go struct changes; `v0.55.9` executes `ws-pin-*` bundles identically and shows them as normal Global bundles.
- **No Go backend schema or API changes** in this ticket.
- **i18n and live-source asset boundary:** `agents-plugin-tool/internal/wsi18n/tables/*.json` is compiled via `//go:embed tables/*.json` (`internal/wsi18n/i18n.go:31`) and is not refreshed by a live-source asset swap (`live-ui-workflow.md:94-95`). Add every new UI string to all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) under `agents-plugin-tool/internal/wsi18n/tables/`, and make every JS call site compare translation output with the literal key via a helper and supply a sensible inline fallback label so the live-source preview shows no raw i18n keys before a Go daemon rebuild.
- **Live-source mount:** follow `ai-docs/manuals/live-ui-workflow.md` — run `node build.mjs --install` in `agents-plugin-tool/frontend` before the live-source swap, verify live daemon status and HTTP asset/page responses, and preserve the borderless Material tonal surface tokens from `ai-docs/manuals/dashboard-style.md`.
- **Unified test wait criteria:** follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` — no fixed sleeps, no per-test timeout literals; use condition-based waits and inherited harness defaults.
- **Model selector column:** keep it structurally simple (one control per slot row) so the overlay ticket `261216-feat-unified-model-selector-and-overlay-expansion` can replace the dropdown without layout conflict.

## Prior Decisions

- 261205-feat-settings-tier-routing-graph-visual-encoding-and-caller-unification (2026-12-05, commit): "Keep implicit fallthrough distinct from explicit @caller through the secondary bare-bypass checkbox" — bearing: constrains
- 261209-feat-tier-routing-custom-bundle-badges (2026-12-10, commit): "Wave 3 final ticket (261209-feat-tier-routing-custom-bundle-badges) landed cleanly on develop." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Bundle modal, inspector, model, CSS, onboarding, tests and 11 locale tables in Phase 1 |
| scope.surface | cross-module | Shared settings/onboarding editor and Global/Project persisted routing |
| scope.new_public_symbol | no | No backend API or exported Go symbols planned |
| scope.new_type_contract | no | Existing TierBundle and string pointer shape retained |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-*.test.cjs |
| complexity.reuse_points | confirmed | WsTierModel, bundle Ops, badge editor and mode-confirm banner |
| complexity.side_effect_risk | high | Unsaved draft cleanup only; saved Global pins retained per D7 |
| risk.correctness | high | Mixed per-pointer modes, reorder shifts and lossless pin recognition/retention |
| risk.fit | moderate | Coordinated model-picker column and live Owner visual acceptance |
| risk.test | moderate | DOM tests need layout and cross-scope cleanup coverage |
| risk.security_or_contract | moderate | Old UI edits and Project write guard must preserve Global pin data |

## Phases

### Phase 1: Bundle 1-row & DnD insert, per-size exception switch, and ws-pin- concrete harness mode

Implement D1, D3, D4 and D5 together with D6-D12.

**Implementation scope**

- Apply D12 token-only filtering and saved-value resolution preservation in the New Session and companion surfaces; use readable concrete route text across chips/tooltips/dock/inspector traces. Add `frontend/src/**/*.test.ts` coverage for the new pin module and synchronize the tier-routing module/behavior paragraph in `ai-docs/manuals/config-settings-ui.md`.

- Apply every D10 safeguard: wire the module in `agents-plugin-tool/frontend/build.mjs`, `agents-plugin-tool/internal/wsdashboard/script_bundles.go` and `pages.go`; add an order test based on `bundle_badge_asset_test.go` and update `tier-routing-ui-harness.cjs`. Go asset registration is in scope without schema/API changes.
- Apply shared recognized-pin filtering in `dashboard-settings-tiers-graph.js`, `dashboard-settings-tiers-bundle-matrix.js`, inspector new-group select, `dashboard-tier-picker.js` and companion tier options; map wires/layout/focus/legend to harness cards without filtering resolution data.
- Apply per-pointer collision-checked identity/copy-on-write, saved-Global edit explanation, local incomplete-input state, atomic undoable validated writes, pointer transition preservation and reserved-prefix unchanged-name exceptions from D10.
- Apply D11: insert shifts slot and badge together including unset slots; Copy/Paste includes the badge, Paste works on unset rows, and Remove clears both.
- Retire unused `fillAll`, `copyTo`, `swap`, `.bm-copy-*`, `.bm-row-status-inline` and `.bm-tier-badge-editor` paths/styles. Remove unused `modal.copy_*`, `fill_*`, `move_*`, `keep_effort` keys in all 11 tables after checking consumers; retain `row_ready` with single preview or retire both.

- Bundle modal (`dashboard-settings-tiers-bundle-modal.js`, `dashboard-settings-tiers-badges.js`, `dashboard-settings-tiers-bundle-ops.js`, `dashboard-settings-tiers-bundle.css`):
  - 1-row slot layout with the inline badge chip and popover; remove the static ready line; keep the invalid-state accent and compact inline message.
  - Replace `↑` / `↓` and `openCopyMenu` with Copy / Paste / Remove icon buttons; add a pure `Ops` insert operation (shift intermediate slots, no swap) used by drag-and-drop in both directions; retire or repurpose `Ops.swap` if it becomes unused.
  - Keyboard- and screen-reader-reachable alternative for DnD per `frontend-authoring.md`.
- Routing inspector (`dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers.css`):
  - Exceptions ON/OFF switch initialized from stored `S/M/L/XL` pointers, editor-session-only empty expansion per D6, and inline clear-confirmation banner when overrides exist.
  - Size dropdown width fix.
  - Per-pointer mode selector (Tier / Concrete, plus Follow default for per-size rows) and the concrete-pin editor (harness, provider when applicable, model, effort).
- Model layer: author new independent pin generation, recognition, filtering, reserved-prefix validation and draft-cleanup logic in a strict-TypeScript module under `agents-plugin-tool/frontend/src/` per `ai-docs/manuals/frontend-authoring.md#L29-L36`; use thin adapters in existing `dashboard-settings-tiers-model.js` as needed. Apply conservative saved-pin retention per D7 and prefix-plus-single-slot recognition with ordinary-bundle fallback per D8. Keep pure functions free of DOM.
- Shared onboarding routing editor (`dashboard-onboarding-routing.js`): verify it still works with the new inspector pieces and with recognized concrete pins hidden and ordinary fallback bundles visible; adjust only as needed.
- Scope handling (`dashboard-settings-tiers.js`): Project scope offers Global targets only and disables concrete-pin creation with a hint.
- i18n: all new strings in all 11 tables plus inline JS fallbacks (see Constraints).
- Tests under `agents-plugin-tool/internal/wsdashboard/testdata/` (extend `tier-routing-ui.test.cjs`, `tier-routing-bundle-ops.test.cjs`, `tier-routing-badges-ui.test.cjs`, `tier-routing-model.test.cjs`, `tier-routing-scope-ui.test.cjs`, using `tier-routing-ui-harness.cjs`), covering:
  - 1-row badge chip popover (mode and color choice);
  - ready line hidden when valid, invalid accent and message when harness or model is missing;
  - Copy / Paste / Remove actions;
  - DnD always-insert reordering, upward and downward, never a swap;
  - exceptions switch ON/OFF, confirmation banner when OFF with overrides set, no banner when OFF with none; empty expansion lasts only for the open editor session, writes no placeholders, and reopening/cancelling/resetting derives state from saved overrides;
  - size dropdown non-truncation proven through targeted browser or live visual check plus CSS contract assertion (Node VM tests cannot measure real layout);
  - `ws-pin-*` concrete mode: creation/edit, recognized pins hidden from lists and pickers, reserved-prefix rejection on manual create/rename, immediate unreferenced unsaved-draft cleanup, saved-pin retention including a reference in another unopened project; valid older-UI single-slot edits remain concrete, multi-slot or renamed pins become visible ordinary bundles without data loss or forced overwrite; a dangling pointer left by an older UI produces unresolved-target validation while preserving its stored value;
  - independent default + S/M/L/XL mode mixing;
  - Project-scope guard: concrete-pin creation disabled, Global targets selectable without a write rejection.

**Live-source preview handoff**

Additional regression acceptance: shared-pin edits detach the edited pointer; generated ids avoid nodes/current/saved bundles/pending rename sources; built-in and user-node transitions preserve omitted/explicit caller/lead and bare-bypass behavior; incomplete inputs survive rerenders without losing custom nodes and commit pin plus pointer in one undoable edit. Verify every named frontend picker and graph wires/focus/legend, unchanged-name fallback editing, reserved new/changed/group names and clone suggestions. Cover D11 slot-plus-badge transfer for insert and Copy/Paste including unset rows, plus clearing both on Remove. Update superseded assertions in the named Node suites and `tier-routing.browser.cjs` / `tier-routing-badges.browser.cjs`, add asset-order coverage and translation-helper fallback checks.

After the unit/DOM and asset-order tests pass, build the bundles, rebuild and reload the development daemon from this worktree to register the module, then swap the live source onto the local dev daemon per `live-ui-workflow.md`, verify daemon status and HTTP asset/page responses, and hand the live URL to the Owner for visual verification (bundle modal 1-row layout, DnD feel, exceptions switch, concrete mode in Global and Project scope, onboarding routing editor). Iterate on Owner feedback; land only after Owner sign-off, full verification and review.

**Verification checklist** (host-neutral)

1. `cd agents-plugin-tool/frontend && node build.mjs --install`
2. `npm run --prefix agents-plugin-tool/frontend verify` (typecheck and strict-TypeScript unit tests, including the new pin module).
3. `node --test agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-*.test.cjs` — existing suite to extend with the cases listed under Tests above.
4. `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` (asset parity check from repository root; the script documents `--check` at lines 2-6).
5. Go verification through `ws/exec.locked`: check the local `exec.lock_profiles` via `ws/config.get` / `local-machine-context.local.md`; use a configured remote offload profile when one exists, otherwise run local `ws/exec.locked` omitting `profile`. Command from `agents-plugin-tool/`: `go test ./internal/frontendcontract/... ./internal/wsi18n/... ./internal/wsdashboard/...` (untagged; no unfiltered `-tags browser` sweeps, per the frontend fast-verify policy).
6. Independent full code review per project `review_phase=full`.


### Result (69dc3fb031) - 2026-12-16

Implemented D1–D12 on `impl/develop/small-ovary-poem`. Implementation range:
`11412c2fcfe18e749192b221079ddc6316215afc..69dc3fb031ffeefb15842b7651414ab07c2f1eff`.
The continuation changed no implementation or tests; it resolved the remaining verification question and recorded closure.

**Delivered**

- `1eebe6ace3`: strict-TypeScript concrete-pin contract, build/asset registration and unit coverage.
- `bc28b6e96c`: recognized-pin filtering and readable harness/model/effort presentation across graph, picker, matrix and companion surfaces; ordinary fallback bundles and stored selections remain available.
- `955d7a1f0a`: one-line bundle rows, inline badge popover, Copy/Paste/Remove, keyboard-accessible drag-insert, and coupled slot/badge movement.
- `53492905bc`: independent Tier/Concrete pointer modes, confirmed per-size exception clearing, editor-session-only expansion, incomplete-input state, Global-only authoring and Project selection, atomic edits and conservative saved-pin retention.
- `a43ebfa25c`: review repairs for combobox/inspector lifecycle, size-qualified pin labels, translation fallbacks, reduced motion, locale wording and deferred drag geometry.
- `a030404985`: Owner-requested alignment of exception bodies with their mode control; browser assertions cover Tier, Concrete, provider and Project read-only bodies.
- `69dc3fb031`: queue a drop write only after its required geometry read, including an exhausted read budget; identity guards cancel stale measured and unmeasured drags. Added cancellation coverage, removed an unused inspector export and clarified retained-pin documentation.

Compatibility remains **T0 execution / T1 display-degraded**: ordinary single-slot Global bundles, no backend schema/API/resolver change. Saved pins are retained because unopened projects may reference them; only unreferenced unsaved draft pins are pruned.

**Visual acceptance**

The continuation handoff explicitly records Owner dark-theme approval (5337) and the requested indentation adjustment, committed as `a030404985`. The recovered preview consists of `01-tiers-overview.png`, `02-bundle-modal-1row.png`, `03-badge-popover.png`, `04-concrete-pin-and-exceptions.png`, and `05-bundle-matrix.png`, retained outside this branch under `ai-docs/assets/mockups/261216/tier-routing-preview/` in the preview checkout. Those captures predate the final repair commits; they are prior visual evidence, not screenshots of final HEAD. The final targeted browser log at `69dc3fb031` confirms pointer-mode/exception/Project geometry checks and bundle/modal/matrix acceptance before the unrelated final graph-card clipping assertion. Owner approval is carried from the authorized handoff, not independently reconstructed from screenshots.

**Independent full review**

`pre_review: full`. Artifact names below identify the external review records; host-specific cache paths are intentionally excluded from tracked text.

| Lens | Round 2 artifact | Exact scope and outcome |
|---|---|---|
| Fit | `8959d4bb-01-findings.md` | `11412c2fcf..a030404985`: clean, Critical 0 / Important 0 / Minor 2. Both minor items (manual wording and unused export) fixed in `69dc3fb031` and inspected in correctness closure. |
| Performance | `56d31257-01-findings.md` | `11412c2fcf..a030404985`: clean, 0/0/0; retained subscriptions closed, bounded lifecycle and read/write scheduling inspected. |
| Test | `986aa167-01-findings.md` | `11412c2fcf..a030404985`: clean, Critical 0 / Important 0 / Minor 1; measured-drag cancellation gap subsequently covered in `69dc3fb031`. |
| Correctness | `2c0f421c-01-findings.md` | `11412c2fcfe18e749192b221079ddc6316215afc..69dc3fb031ffeefb15842b7651414ab07c2f1eff`: clean, 0/0/0; supersedes `87886fef-01-findings.md`, closes the deferred-drop Important and inspects the final repair delta. |

The four-lens review plus final correctness closure cover the implementation through `69dc3fb031`; Fit/Performance/Test were not represented as freshly rerun full-range reviews at that SHA. Reviewers performed source review rather than executing the integrated suite. No open Critical or Important finding remains. The final continuation adds ticket documentation only.

**Verification**

All commands below ran against the implementation at `69dc3fb031`; unchanged-input evidence from the prior integrated run was inspected and reused for asset/Go/browser checks. Builds and test execution used the configured remote build profile; no machine identity is required by the commands.

| Command / surface | Result |
|---|---|
| `cd agents-plugin-tool/frontend && node build.mjs --install` | PASS, exit 0; 84 bundles, 0 warnings. Repeated with verification in the same locked job. |
| `npm run --prefix agents-plugin-tool/frontend verify` | PASS, exit 0 on final rebuilt run: both typechecks; TypeScript 4,274 pass / 0 fail / 3 skip; 171 dashboard Node suites, 2,207 pass / 0 fail / 3 skip; five whiteboard suites, 55 pass; topic-status suite, 1 pass; frontend contract check PASS. Total emitted warnings: 0 (test names mentioning warnings are not diagnostics). |
| `node --test src/remote-chat/ui-attachments.test.ts` from frontend | PASS, 8/8, 0 skipped, 0 warnings. |
| `python3 agents-plugin-tool/scripts/generate-package-assets.py` and `--check` | PASS, exit 0, 0 warnings in prior final integrated run. |
| `go vet ./internal/wsdashboard/ ./internal/wsi18n/ ./internal/frontendcontract/` from tooling package | PASS, exit 0, 0 warnings in prior final integrated run. |
| `go test -count=1 ./internal/frontendcontract/... ./internal/wsi18n/... ./internal/wsdashboard/...` | PASS, all three packages, 0 warnings in prior final integrated run; dashboard 769.321s. |
| Targeted browser selection: `TestNewSessionModalBrowser`, `TestTierRoutingBadgesBrowser`, `TestTierRoutingUIBrowser`, `TestTierRoutingScopeBrowser` | New Session, Badges and Scope PASS. UI reaches all feature assertions and fails only its final pre-existing graph-card clipping check (below); combined command exits 1. 0 emitted warnings. |

The initial final `npm run verify` stopped with 4,273 pass / 1 fail / 3 skip at unchanged `frontend/src/remote-chat/ui-attachments.test.ts:66`, assertion `image resolves`. Its bounded 2,000-`setImmediate` helper exhausted while waiting for attachment resolution. Neither this file nor the remote-chat implementation changed in the ticket. The isolated suite passed 8/8 and full TypeScript reruns passed 4,274/4,274 (3 skips); the final complete verify also passed. This is recorded as a transient pre-existing wait flake, not a routing repair; no timeout or test expectation was weakened.

The first continuation verify rerun reached Node suites without generated assets following incremental sync and failed with missing generated modules. Rebuilding and verifying in one locked job restored the required harness inputs and yielded the complete PASS above. That intermediate run is not counted as a product regression or a successful full verification.

**Baseline comparison and remaining unrelated failures**

Base for prior comparisons: `11412c2fcfe18e749192b221079ddc6316215afc`. Baseline attribution below comes from the authorized continuation handoff and implementation commit records; the continuation inspected final/intermediate logs but did not independently rerun base or certify the older comparison jobs. The Fit/Test reviewers likewise did not certify baseline runs.

| Check | Prior baseline evidence | Branch / final evidence | Disposition |
|---|---|---|---|
| `TestTierRoutingUIBrowser` | `53492905bc` records identical `ticket-reviewer-completeness` clipping at base: 201px required in 187px. `a43ebfa25c` records identical final zero-truncation failure at base and prior head. | Final log at `69dc3fb031` repeats 201/187 at 1440 and 780, dark and light. All preceding bundle/modal/matrix, pointer, scope and console checks pass. | Existing graph-card width issue outside this ticket; browser command remains red and is not reported as an overall pass. |
| `TestCompanionSettingsBrowser` | `a43ebfa25c` records the same gear-hover timeout / dock placement at base and prior head. | Earlier integrated log confirms gear-hover timeout; not included in the final four-test selection. | Existing browser harness/layout issue; no hover assertion weakened. |
| `TestSettingsComboboxBrowser` | `a43ebfa25c` records the same settings-iframe wait failure at base and prior head. | Prior-worker baseline comparison carried forward; not included in final selection. | Existing iframe readiness failure, not independently rerun during continuation. |
| `TestTransientReadRegistrationRetainedButMismatchRemoved` | Prior handoff calls it intermittent; no independent base reproduction recovered. It is an untagged Go test, not a browser test. | Earlier integrated log fails at `transient_read_test.go:135`, registration I/O error removed session; final complete untagged dashboard package PASS. | Earlier intermittent failure disclosed; final package pass supersedes it for this handoff. No unsupported claim of a certified base reproduction. |

**Decisions, omissions and workflow observations**

- Reused passing integrated asset/Go/browser evidence only because code, tests, dependency/build inputs and generated-source inputs remained unchanged; the closing commits modify only this ticket.
- Broad unfiltered browser-tagged dashboard/whiteboard suites and unrelated backend race suites omitted under the frontend verification policy. Targeted browser runs and the untagged affected packages supply the applicable coverage. The unrelated baseline failures above remain disclosed.
- No merge or push performed; the lead owns integration and publication.
- `tickets.acquire` reported origin unreachable and recorded a pending local lease without an override; implementation and closure remained on the routed branch.
- Dogfood observations: incremental remote sync removed ignored generated build outputs, so verification must rebuild them within the same job; the read-only evidence delegate could not inspect remote logs because remote execution requires write authority, so the worker inspected them directly. Prior review also reported `rationale.query` pickaxe/path incompatibility and an unscoped historical query timeout; exact diff/export inspection supplied the needed evidence. Non-descendant transcript and cache-parent read restrictions limited recovery to the review artifacts and directly readable logs. No out-of-scope tooling change was folded into this frontend delivery.
