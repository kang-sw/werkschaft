---
title: "설정 티어 라우터 번들 편집기·글로벌 번들 매트릭스 UX 개편"
related:
  261130-feat-ws-tier-routing-multi-tier-bundles: prior design (bundle schema, Phase 2 bundle UI, decisions (02)-(21))
  261205-feat-settings-tier-routing-graph-visual-encoding-and-caller-unification: prior design (graph visual encoding, destination tokens)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e371c59199473a85
sage-review-completeness-reviewed: e371c59199473a85
completed: 2026-12-07
---

# Settings tier routing: bundle editor modal and Global bundles matrix UX overhaul

## Background

Tier routing bundles (`agent.tier_routing.bundles`) are edited on the
Settings Tier Routing card. Two surfaces exist today:

- **Global bundles matrix** (`bundleMatrix(host, legacy)`,
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js:369-439`):
  six columns `Bundle | S | M | L | XL | Refs`, a mode tag
  (`tag bundle` multi-tier / `tag mine` single-slot, `:403-405`), a shadow
  warning tag (`:409`), and per-slot cells built from a bespoke chip
  (`slotChip`, `:356-362`, `.bm-chip` in `dashboard-settings-tiers.css:191-195`,
  with its own `Cl/Cx/Ag/Wk/Pi/π` codes) plus `slotSummary` text (`:364-367`).
  A single-slot bundle already spans four tier columns in one cell
  (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js#L411-L419`).
- **Bundle inspector** (`bundlePanel`,
  `assets/dashboard-settings-tiers-inspector.js:325-485`), an anchored
  floating panel (`floating`, `:564-640`). Every field change applies
  immediately to the page draft through `host.edit`; rows are built by
  `slotRow` (`:285-323`) and `slotFields` (`:203-283`, harness select,
  `WsSettingsCombobox` model and effort, Werk provider); the preview strip
  reads the daemon's `bundle.routes` (`route.error`, `binding_error`,
  `caller_sink`). Renaming a saved bundle saves the whole page draft at once
  (`renameBundle`, `assets/dashboard-settings-tiers.js:347-349`, through
  `save(rename)`, `:260-294`, which posts `bundle_rename {from, to}`). A new
  bundle is held in `S.bundleDraft` (`newBundle`, `:321-325`). Row operations
  (copy, move, fill) do not exist; the model combobox popup tracks its
  wrapper width with a viewport cap and a 176px minimum (`positionPopup`,
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-combobox.js#L281-L310`),
  which truncates long model IDs.

The same editor also runs outside Settings: the Home tutorial Chapter 4
lazy-loads the `tierRoutingScript` / `tierRoutingCSS` bundle
(`window.wsTierRoutingAssets`, `assets/dashboard.tmpl:554`;
`assets/dashboard-onboarding-routing.js:111-126`) and renders
`WsSettingsTierRouting` editable (`:243`, `:257`). That page loads
`dashboard.css` and the inline `WsHoldConfirm` (`dashboard.tmpl:545`) but not
`dashboard-settings.css`.

The owner approved an interactive mockup (v1) of a redesigned editor and
matrix: `ai-docs/assets/mockups/261207/tier-router-bundle-editor/index.html`
(siblings `app.js`, `styles.css`, `mock-api.js`; commit `b4b536448`). This
ticket implements it in production.

## Decisions

- **Owner (2758)=c - one centered modal for Add and Edit.** A single 840px
  centered modal (`width: min(840px, calc(100vw - 32px))`, mockup
  `styles.css:1039`) opens from a matrix row (Edit) and from `+ Add bundle`
  (New). It replaces the floating bundle inspector for bundles.
- **Owner (2759)=a - readable summaries and a live preview.**
  - A single-model bundle shows in the matrix as one compact line spanning the
    four tier columns: "all tiers" + harness badge + model + effort/provider
    meta (mockup `renderMatrix`, `app.js:741-859`, `colSpan = 4`).
  - A multi-tier bundle shows each tier cell's harness, model and effort
    readably; an unset tier shows the caller fallback
    (`→ caller.<SIZE>`).
  - The editor shows a live preview of what the bundle routes to while it is
    edited (single-model mode: the "S · M · L · XL all → ..." summary bar;
    multi-tier mode: per-row inline status), see (2801).
- **Owner (2760)=a - inter-row operations, Single-Model mode, wider
  dropdowns, scannable preview.**
  - Row operations in multi-tier mode (mockup `renderModalBody`,
    `app.js:1408-1588`; `openCopyMenu`, `app.js:471-567`):
    - `↑` / `↓` swap a row with its neighbour tier; moving into an unset
      neighbour moves the slot.
    - `Copy ▾` menu: copy to the tier directly below / above; fill all tiers,
      models only (an existing effort stays when the new model supports it,
      else it clears); fill all tiers including effort; copy to a specific
      tier. The "supports" check uses the model's own effort list from the
      choices data; do not port the mockup's check (`app.js:1540-1541` via
      `mock-api.js:243` always re-adds the current effort, so it never
      clears).
    - The copy menu mounts inside the open `<dialog>` (as the combobox popup
      does, `dashboard-settings-combobox.js:428`), not on `document.body` as
      the mockup does (`app.js:533`): content under `body` sits below the
      top layer and cannot be clicked.
    - `×` clears a row; an unset row offers `+ copy from <nearest configured
      tier>` and `+ Assign`.
  - **Single-Model Bundle mode is first-class** and stays on the existing
    persisted schema: single-model = legacy single-slot
    `{harness, provider?, model, effort?}`, multi-tier =
    `{slots: {small|medium|large|xlarge: {...}}}` (see the compatibility
    decision). Mode switch (mockup `handleModeSwitch` /
    `renderModeConfirmBanner`, `app.js:1197-1287`): single → multi seeds
    `large` with the single slot; multi → single with more than one configured
    tier shows an inline confirm to pick the kept tier, preselecting `large`
    when it is configured, else the first configured tier in S → XL order
    (2802); with exactly one configured tier it switches directly; with none
    configured it switches to an empty single slot that validation holds
    until harness and model are filled (the mockup seeds an arbitrary `werk`
    slot, `app.js:1225-1227`, which is not carried over).
  - Wider matrix columns and model dropdowns so long model IDs (for example
    `openai-codex/gpt-5.6-luna`) are readable without truncation (mockup
    `.scb-pop { min-width: 380px }`, `styles.css` ~`:1605`), see (2797).
  - The preview is clean and easy to scan.
- **Owner (2763)=ok - mockup v1 approved, with a badge directive.** Harness,
  effort, mode and fallback badges reuse the repository's canonical shared
  badge and harness-badge classes and tokens; no bespoke chips. Both dark and
  light themes must match the mockup. The mockup's own `.bm-chip`,
  `.bm-effort-pill` and `.tag.single/.multi/.sink` styles are not carried
  over; the mapping is (2799)/(2800).
- **Approved behavior carried from the mockup** (all under (2763)):
  - Editor header: bundle name with inline rename (validated as below), mode
    segment `Single model | Per tier` (`app.js:1184-1186`), close `×`
    (`renderModalHeader`, `app.js:1087-1195`).
  - Row controls (`buildSlotControls`, `app.js:1289-1406`): harness select;
    a harness change clears model and effort; the Werk provider column shows
    only when some row is `werk` (other rows show `—`); model combobox; effort
    select synced to the model's supported efforts. A stored retired `pi`
    harness keeps its "pi (retired)" option, as today's `slotFields` does
    (`dashboard-settings-tiers-inspector.js:215-216`), so such a bundle
    opens with its harness shown.
  - Validation (`validateModalState`, `app.js:954-988`): the name follows
    today's `slug()` rules (`dashboard-settings-tiers-inspector.js:22-28`;
    mockup `mock-api.js:251-252`), which match the backend's refusals
    (`wsconfig/tier_routing.go:179-180` node/bundle collision,
    `wsconfig/tier_routing_compat.go:45-51` built-in and reserved names): a
    valid slug (`tierSlugPattern`, `tier_routing.go:52`), not a reserved
    tier spelling (`M.RESERVED_TIERS`), not a node name, not another
    bundle's name in the page draft, and not the `from` of a pending staged
    rename held by another bundle (2795; the renamed bundle itself may take
    its `from` back, which cancels the rename). Each configured slot has a model; multi-tier needs at
    least one configured slot. Apply is disabled while invalid, with the
    reason inline (existing `js.settings.tier_routing.name.hint`,
    `name_reserved`, `name_taken` messages).
  - Footer (`renderModalFooter`, `app.js:1590-1684`): references status,
    `Clone`, hold-to-delete (`WsHoldConfirm`, `assets/hold-confirm.js`;
    present wherever the editor runs: SettingsScript prepends it,
    `pages.go:821`, and every dashboard page variant inlines it,
    `dashboard.tmpl:90`, `:161`, `:545`, although `tierRoutingScript`,
    `pages.go:782`, omits it;
    disabled with the reason while inbound references exist, as the current
    inspector refuses), `Cancel`, `Apply` (Edit) / `Add` (New).
  - Matrix: seven columns `Bundle | S | M | L | XL | Refs | Actions`; a row
    click (or Enter/Space) opens Edit; the Actions column has `Edit` and
    `Clone`; the Refs pill opens a hover popover listing inbound references.
  - Clone opens the modal in New mode prefilled from the source, named
    `<name>-copy`, then `<name>-copy-2`, ... (first name that passes the
    validation above) (`openCloneModal`, `app.js:921-942`). Clone from
    inside the Edit modal clones the modal's current state, unapplied edits
    included, and leaves the source bundle unchanged; the mockup discards
    those edits (`app.js:1615-1617`), which would lose work silently. The
    clone name derives from the name in the header field, an unapplied
    rename included, falling back to the original name when the field is
    empty, as the mockup does (`nameGuess`, `app.js:1616`).
  - `Esc` layering, innermost first: an open combobox popup or copy menu
    closes; in Edit mode, `Esc` in the inline rename field reverts the name
    (`app.js:1118-1124`); otherwise `Esc` closes the modal (Cancel).
  - While the bundle dialog is open, the card's capture-phase keydown
    handler (`onKey`, `dashboard-settings-tiers.js:764-776`, registered
    `:798`) does nothing, as it already skips `dialog.settings-transfer`
    (`:766`): otherwise its `Esc` branch unpins the graph and stops the
    event before the dialog sees it, and its Ctrl+Z branch would undo the
    page draft under the modal.
  - Excluded mockup-only controls: the "MOCKUP CONTROLS" preset bar, the
    "simulate graph edit" button, the DAG context strip and the theme toggle
    (`index.html:12-74`).
- **Module split (lead directive).** `dashboard-settings-tiers.js` is already
  41204 bytes. The modal, the inter-row operations and the matrix helpers go
  into new asset files under `agents-plugin-tool/internal/wsdashboard/assets/`
  (suggested: `dashboard-settings-tiers-bundle-ops.js` - pure, DOM-free slot
  operations; `dashboard-settings-tiers-bundle-modal.js` - the modal;
  `dashboard-settings-tiers-bundle-matrix.js` - the matrix, moved out of
  `dashboard-settings-tiers-graph.js`; matching CSS in a new
  `dashboard-settings-tiers-bundle.css` or the existing
  `dashboard-settings-tiers.css`), registered in the `tierRoutingScript` /
  `tierRoutingCSS` concatenation (`agents-plugin-tool/internal/wsdashboard/pages.go:781-782`)
  and in both SettingsScript/SettingsCSS assemblies
  (`agents-plugin-tool/internal/wsdashboard/pages.go#L820-L821`), in the same
  relative order in both; the assembly test is (2803). Exported namespaces
  follow the existing `window.WsTier*` pattern.
- **(2802) Multi → single kept-tier preselection follows the mockup**
  (`app.js:1235`, `configured.indexOf("large") >= 0 ? "large" :
  configured[0]`): `large` when configured, else the first configured tier
  in S → XL order. Rejected: always `large` - it may name an unset tier.
- **(2795) Modal-local edits; staged single rename.** Edits in the modal
  stay modal-local until Apply; Apply is one `host.edit` (one undo step);
  Cancel discards them. A rename of a saved bundle is staged in the page
  draft and sent at save as the existing single `bundle_rename`:
  - The page draft holds the bundle under `to` with Global node references
    rewritten locally (so the matrix, graph and preview show the new name);
    `save()` inverts the draft to `from` (bundle key and references) and
    posts `bundle_rename {from, to}`.
  - Chained renames of the same saved bundle collapse (`a → b → c` sends
    `a → c`; renaming back to `a` cancels it). A rename of a second,
    different saved bundle while one is pending is refused inline in the
    modal ("save first"). A bundle that is new in the draft renames freely
    (no `bundle_rename`).
  - The pending rename participates in undo, dirty, discard and reset.
    Its `from` counts as taken until save for every other bundle's name
    check (Add, Clone, the rename of a bundle that is new in the draft),
    refused inline with "save first", because the save-time inversion would
    otherwise produce a second key `from` (or `RenameGlobalTierBundle`
    refuses, `wsconfig/tier_routing_scope.go:88`). The renamed bundle itself
    may always take `from` back, which cancels the pending rename.
    Deleting the renamed bundle drops its pending rename.
  Rejected: a `bundle_renames` array API - a new API argument with ordering
  and chain semantics, while the backend accepts one `{from, to}` and
  rewrites references keyed by `from` (`config_routes.go:79-82`,
  `:451-462`, `RenameGlobalTierBundle`); the current immediate whole-draft
  save (`dashboard-settings-tiers.js:347-349`) - it surprises users inside an
  Apply/Cancel modal.
- **(2796) The editor is a native `<dialog>` opened with `showModal()`,
  mounted inside the card's `.tr-card` root** (so `.tr-card`-scoped styles
  and the `--tr-*` tokens apply in the top layer, in Settings and in the
  Home tutorial embed). It gives focus trapping, top-layer stacking and
  `Esc` handling; `WsSettingsCombobox` already mounts its popup inside the
  closest `<dialog>` (`dashboard-settings-combobox.js:338`, `:428-429`);
  precedents `confirm.js`, `tracker-dialogs.js`,
  `dashboard-rail-popovers.js`; the floating panel's outside-click handler
  already ignores dialogs (`dashboard-settings-tiers-inspector.js:598`).
  Rejected: a div backdrop.
- **(2797) Wider model dropdowns through an opt-in popup minimum width** on
  `WsSettingsCombobox.attach(input, opts)` (`dashboard-settings-combobox.js:213`):
  `opts.popupMinWidth`, used by the bundle modal at the mockup's 380px; the
  default is unchanged. Rejected: changing `positionPopup`'s global minimum -
  the `agents.tier` matrix and other settings rows share the combobox.
- **(2798) The same modal serves read-only viewing; the floating
  inspector's bundle panel is retired.** Project scope (read-only Global
  bundles) and non-editable pages open the modal read-only: controls
  disabled, no Apply/Clone/Delete, with the existing "Edit in Global" jump
  (the `EDIT_BUNDLE_KEY` flow, `dashboard-settings-tiers.js:209-237`). A
  legacy Project bundle opens read-only with its existing delete action.
  Retire `bundlePanel`, `slotRow`, `slotFields` from
  `dashboard-settings-tiers-inspector.js` and `S.bundleDraft` / the
  `newbundle` selection from `dashboard-settings-tiers.js`; the inspector
  keeps node panels only. Rejected: keeping the floating panel for
  read-only - two bundle views would drift.
- **(2799) Harness, mode and fallback badges use existing classes:**
  harness → canonical `.hb[data-h]` (`.hb.sm` in dense cells); multi-tier
  mode → `.tag.bundle`, single-model mode → `.tag.mine`; unset-tier caller
  fallback → `.tr-card .tag.caller-pill`. Retire `.bm-chip` and `slotChip`.
  Citation: owner (2763) directive;
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard.css#L200-L227`
  declares `.hb` "the one definition every harness mark uses" (already used
  by `dashboard-settings-tier-matrix.js:288`, `:313`; loaded on the settings
  page through `FrameCSSFile`, `frame_assets.go:128`, and part of the main
  page CSS the Home tutorial uses); the current matrix already maps mode to
  `tag bundle` / `tag mine` (`dashboard-settings-tiers-graph.js:403-404`);
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.css#L39-L44`
  (base tag 39, mine 40, caller-pill 41, fall 42, bundle 43, proj 44). The
  `d-*` dynamic-route chip variants inside `slotChip` move with it to `.hb`
  where a destination harness exists, else to the existing route text.
- **(2800) Effort renders as the neutral tier-card tag** (`.tr-card .tag`,
  `dashboard-settings-tiers.css:39`) carrying the effort word - no canonical
  effort palette exists, and the directive forbids bespoke chips; the matrix
  currently shows effort as plain text (`dashboard-settings-tiers-graph.js:366`).
  The `.tr-card` base tag rather than Settings' `.tag`
  (`dashboard-settings.css:496-505`) because the Home tutorial embed does not
  load `dashboard-settings.css`. Rejected: per-level colored pills.
- **(2801) The editor preview is computed client-side from the modal draft;
  daemon-resolved route errors appear after Apply.** Single-model: the
  summary bar. Multi-tier: per-row inline status (configured route,
  `→ caller.<SIZE>` for unset rows, validation errors). After Apply, the
  existing page preview refresh (`refresh`, `dashboard-settings-tiers.js:238-259`)
  runs as for any draft edit, and the matrix cells show daemon `route.error`
  / `binding_error` (availability, for example a harness not installed).
  Rejected: a daemon preview POST per modal edit - the modal stays I/O-free
  while typing (performance.md) and the modal draft stays out of the page
  draft until Apply, which (2795) requires.
- **(2803) The new files' assembly is asserted in a `settings_test.go`
  test:** `tierRoutingScript`, `tierRoutingCSS`, `SettingsScript` and
  `SettingsCSS` (`pages.go:781-782`, `:820-821`) each contain the new files,
  in the same relative order. `asset_source_test.go` covers only
  `readDashboardSource` merged assets (`asset_source_test.go:38-54`), and
  the tier routing files are concatenated directly in `pages.go`. Rejected:
  adding a `readDashboardSource` entry for tier routing only to fit that
  test - it changes the asset pipeline for no runtime gain.
- **Compatibility tier: T0 transparent**
  (`ai-docs/manuals/release-compatibility.md` tier table `:62`; "A new tool,
  optional argument, or defaulted field is T0 when legacy calls still work normally",
  `ai-docs/manuals/release-compatibility.md#L76-L79`).
  - No persisted shape changes. The editor writes only the two existing
    bundle shapes, which the strict parser already accepts:
    `TierSlot` / `TierBundle` (`wsconfig/tier_routing.go:63-67`, `:71-76`,
    `Slots ... json:"slots,omitempty"`), read by `ParseTierRouting`
    (`:128-212`) with `dec.DisallowUnknownFields()` (`:135`) and the
    slots-versus-legacy-fields exclusivity check (`:182-186`). A new field
    would break every older binary's read of the shared Global config, so no
    field is added (no "mode" field: mode is derived from the presence of
    `slots`).
  - Save path unchanged: `POST /api/config/set` with `revision`, `value` and
    the existing optional single `bundle_rename {from, to}`
    (`agents-plugin-tool/internal/wsdashboard/config_routes.go:79-82`,
    Global-`set`-only check `:440-443`, rename apply `:451-462`, preconditions
    and `project_references_left` `:499-532`; rewrite in
    `RenameGlobalTierBundle`, `wsconfig/tier_routing_scope.go:86-101`). No
    route or argument is added.
  - The dashboard page and the daemon ship in the same binary.

## Constraints

- `ai-docs/manuals/dashboard-style.md` - borderless Material tonal
  surfaces, canonical CSS tokens only, no light-only hardcoded colors; the
  modal, menus and popovers work in both themes.
- `ai-docs/manuals/config-settings-ui.md` - no settings key or
  catalog row changes here (`agent.tier_routing` keeps its catalog entry);
  every new UI string is a `js.settings.tier_routing.*` key added to all 11
  locale tables under `agents-plugin-tool/internal/wsi18n/tables/`
  (`de en es fr it ja ko pt-BR ru zh-Hans zh-Hant`). Keys must be literal in
  the tier routing script so `tierRoutingI18nExactKeys`
  (`agents-plugin-tool/internal/wsdashboard/frame_assets.go:216`) ships them.
- `ai-docs/manuals/performance.md` - edits inside the modal stay
  in memory; no daemon request per keystroke (see (2801)). Opening the modal
  issues no request beyond the existing choices load used by
  `WsSettingsCombobox`.
- `ai-docs/manuals/testing.md` - browser and vm tests wait on
  conditions with bounded helper budgets, never fixed sub-second sleeps.
- `ai-docs/manuals/release-compatibility.md` - T0 as recorded in
  Decisions; any change that adds a persisted field or an API argument
  reopens this decision.
- `ai-docs/manuals/shipped-surface-boundary.md` is declared for all
  `agents-plugin-tool/` paths (`AGENTS.md`, Implementation Conventions); this ticket changes
  dashboard UI assets and strings, without playbook, skill, or MCP text edits.
- The Home tutorial Chapter 4 embed (Background) keeps working: the modal,
  matrix and badges render there from `tierRoutingCSS` plus `dashboard.css`
  alone, so editor styles stay scoped under `.tr-card` in the tier routing
  CSS files and never depend on `dashboard-settings.css`.
- Heavy Go tests and Playwright run on w5090 through the `sys_lock` remote
  recipe; locally only small Node vm tests.
- The two existing tests that slice `slotFields` out of the inspector source
  (`agents-plugin-tool/internal/wsdashboard/frontend-choices-refresh.test.js:106`,
  `frontend-settings.test.js:2828`) must follow the code to its new file, or
  be replaced by equivalent coverage of the modal row controls; coverage
  (Werk provider options, choices refresh) must not drop.
- Out of scope: the routing graph, node inspector, node exceptions, the DAG
  canvas, the `agents.tier` matrix (`dashboard-settings-tier-matrix.js`), and
  any backend change.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- b4b536448 (2026-12-07, commit): "Peer 논의 interactive mockup handoff (4 files under ai-docs/assets/mockups/261207/tier-router-bundle-editor/)." — bearing: supports
- 091832d5e (2026-12-05, commit): "preserve all stored routing data and backend contracts (T0), classifying dynamic routes per route" — bearing: constrains
- 261205-feat-settings-tier-routing-graph-visual-encoding-and-caller-unification (2026-12-05, commit): "Owner approved Option A, the single slim header, caller unification, and simulation removal." — bearing: constrains
- 09411be3c (2026-11-30, commit): "Use the effective bundle set for pointer targets and the Global set for display, preserving Project shadows and read-only ownership." — bearing: constrains
- 65684a5f7 (2026-12-04, commit): "Unified tier routing editor and agents.tier matrix to follow the Settings page scope selection ({scope, target, context})" — bearing: constrains
- 3c637b890 (2026-12-04, commit): "Extracted shared Node fake-DOM harness to testdata/tier-routing-ui-harness.cjs" — bearing: supports
- 4a4b2bd70 (2026-11-22, commit): "Owner-approved item (2172)=a: split dashboard-settings.js cleanly by role with zero behavior change." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Settings tier JS/CSS modules, pages.go, testdata, wsi18n/tables |
| scope.surface | cross-module | Shared WsSettingsCombobox, WsTierGraph exports, asset assembly and locale extraction |
| scope.new_public_symbol | yes | Proposed window.WsTierBundleOps and modal/matrix namespaces |
| scope.new_type_contract | yes | Proposed modalState operations and WsSettingsCombobox.attach popup width option; no persisted schema change |
| scope.test_surface | new-files | Proposed testdata/tier-routing-bundle-ops.test.cjs plus existing UI/browser and source-slicing tests |
| complexity.reuse_points | confirmed | Read WsSettingsCombobox.attach, WsHoldConfirm.attach, host.edit/save, existing bundleMatrix and bundlePanel |
| complexity.side_effect_risk | high | Staged rename changes draft key/reference handling, undo and save pairing |
| risk.correctness | high | Rename inversion, chained renames, mode conversion and effort retention must preserve stored data |
| risk.fit | high | Seven open decisions span modal ownership, shared popup options, badge scoping and preview behavior |
| risk.test | high | Fake DOM lacks hold-confirm; browser acceptance must cover dialogs, keyboard layers, themes and persistence |
| risk.security_or_contract | moderate | Strict persisted parser and single source-keyed bundle_rename contract must remain compatible |

## Phases

### Phase 1: Bundle editor modal, matrix, and row operations

Implement the Decisions above, per the approved mockup.

- **Pure operations module** (DOM-free, `window.WsTierBundleOps` or similar):
  `toPersisted(modalState)` (single → `{harness, provider?, model,
  effort?}`, multi → `{slots: {...}}` with only configured tiers; `provider`
  only for `werk`, `effort` only when set, as mockup `toPersistedBundle`,
  `mock-api.js:303-321`), `fromPersisted(bundle)`, `swap(state, a, b)`,
  `copyTo(state, from, to)`, `fillAll(state, from, {withEffort})`,
  `clear(state, size)`, `nearestConfigured(state, size)`, mode switch
  (`toMulti`, `toSingle(state, keep)`), `cloneName(name, taken)`, and
  `validate(state, ctx)` (ctx: reserved tiers, node names, other bundle
  names, pending-rename `from` with the bundle that holds it, which may
  take it back; the name rules under Validation). Effort retention in `fillAll` models-only
  uses the model's supported-effort list from the choices data.
- **Modal module**: the `<dialog>` editor (2796) with header, mode segment,
  inline mode-switch confirm, rows and row actions, copy menu, preview
  (2801), footer, Clone, hold-to-delete, read-only mode (2798), Apply/Cancel
  semantics and staged rename (2795). Model combobox uses the wider popup
  (2797). New-bundle Apply adds the bundle to the page draft; Delete removes
  it from the draft (dock save persists).
- **Matrix module**: the seven-column matrix with single-model span rows,
  readable multi-tier cells, canonical badges (2799)/(2800), Refs popover,
  Actions (Edit, Clone), `+ Add bundle`, the read-only and shadow tags kept
  from the current matrix; wider columns. The `[data-bundle]` handler
  (`dashboard-settings-tiers.js:750-761`) opens the modal instead of
  selecting the floating panel.
- **Retire** (structural replacement): `bundlePanel`, `slotRow`, `slotFields`
  (inspector), `slotChip`, `slotSummary`, `bundleMatrix` (graph, moved),
  `.bm-chip` CSS, `S.bundleDraft` / `newBundle` / immediate `renameBundle`
  (main). `WsTierGraph`'s export list drops what moved. Existing additional consumers
  are inspector preview `G.slotChip`/`G.slotSummary`
  (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-inspector.js#L450-L451`),
  main matrix calls (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js#L604-L605`),
  and inspector dispatch/anchor branches (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-inspector.js#L557-L570`);
  the two source-slicing tests are listed in Constraints. Every code path
  that still sets a `{type: "bundle"}` selection is converted, because
  inspector `render()` sends any non-node selection to `bundlePanel`
  (`dashboard-settings-tiers-inspector.js:557`) and would throw once it is
  gone: the Edit-in-Global landing (`dashboard-settings-tiers.js:229-230`)
  opens the modal for that bundle in Global scope; the reselect after a
  rename save (`:289`) and the selection pruning in `refresh()`
  (`:253-256`) drop bundle selections; the matrix "Edit in Global" pick
  (`dashboard-settings-tiers-graph.js:379`) moves with the matrix and opens
  the jump. Scope-bounded search:
  `rg -n "bundlePanel|slotRow|slotFields|slotChip|slotSummary|bundleMatrix|bundleDraft|newBundle|renameBundle|newbundle" agents-plugin-tool/internal/wsdashboard`.
- **Assets**: register the new files in `pages.go:781-782` (and the
  `tier-routing-ui-harness.cjs` load list, `:508-515`), and the SettingsScript
  and SettingsCSS assemblies (`agents-plugin-tool/internal/wsdashboard/pages.go#L820-L821`).
  The vm harness has no WsHoldConfirm and uses immediate timers
  (`agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-ui-harness.cjs#L443-L464`):
  it needs a controllable `window.WsHoldConfirm.attach(el, opts)` stub with
  returned `sync`, `cancel`, `destroy` methods, triggering `opts.onConfirm`
  only explicitly and respecting disabled controls; the real API is
  `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js#L216-L245`.
  It also needs `HTMLDialogElement` `showModal()` / `close()` fakes (setting
  `open`, firing `close` / `cancel`), as other vm tests stub them
  (`testdata/confirmation.test.cjs`, `testdata/search-palette.test.cjs`).
  Keep real hold timing verification in Chromium. Assembly assertion per
  (2803);
  regenerate packaged assets (`agents-plugin-tool/scripts/generate-package-assets.py`).
- **i18n**: every new key in all 11 tables; unused keys removed.

Verification:

- Node vm unit tests for the operations module (new
  `testdata/tier-routing-bundle-ops.test.cjs` run by a Go wrapper like
  `TestTierRoutingModel`, `settings_bundle_client_test.go:13-19`):
  single ↔ multi round-trip through `toPersisted`/`fromPersisted` for both
  shapes (single never emits `slots`, multi never emits legacy fields,
  `provider` only for werk); swap, move into unset, copy up/down/to-tier,
  fill-all models-only (supported effort kept, unsupported cleared), fill-all
  with effort, clear, nearest-configured, mode switch keep-tier choice
  (including zero and one configured tiers), clone naming, validation
  messages (bad slug, reserved tier spelling, node name, taken bundle name,
  pending-rename `from` refused for another bundle and accepted for the
  bundle holding it).
- `TestTierRoutingUI` / `TestTierRoutingScopeUI` / `TestTierRoutingModel`
  (vm harness) updated: open Edit and New, Apply writes one undo step,
  Cancel leaves the draft unchanged, staged rename sends one
  `bundle_rename {from, to}` with the draft keyed by `from`, chained rename
  collapse, renaming `b → a` back in the same session sends no
  `bundle_rename` and leaves the draft keyed by `a`, second-rename refusal,
  a pending rename's `from` refused for Add, Clone and the rename of a
  draft-new bundle, Clone from an Edit with an unapplied rename names the
  clone from the typed name, deleting a renamed bundle drops its pending rename,
  Clone from Edit carries unapplied edits and leaves the source unchanged,
  Esc layering (copy menu, rename field, modal) with the card `onKey`
  inert while the dialog is open (a pinned destination stays pinned,
  Ctrl+Z in the modal does not undo the page draft), Edit-in-Global landing
  opens the modal, a stored `pi` bundle shows "pi (retired)", read-only
  modal in Project scope, legacy Project bundle delete.
- `TestTierRoutingUIBrowser` / `TestTierRoutingScopeBrowser`
  (`tier_routing_browser_test.go`, `testdata/tier-routing.browser.cjs`,
  `tier-routing-scope.browser.cjs`) updated for the modal on w5090 with
  Playwright: single-model and multi-tier edit → save → reload round-trip
  against the daemon (persisted JSON shape asserted); copy, move and fill-all
  (the copy menu is clickable above the modal);
  rename saved and references rewritten; delete refused with references;
  combobox popup width `>= 380px` and a long model ID not truncated;
  `.hb[data-h]` and `.tag` badges present and no `.bm-chip` in the DOM.
- Visual comparison against the approved mockup: captures
  (`WS_TIER_ROUTING_SHOTS`) of the matrix, the single-model modal and the
  multi-tier modal with the copy menu open, in dark and light themes, placed
  side by side with the mockup `index.html` captures of the same states
  (`edit-single`, `edit-multi`, `matrix` presets) in both themes, attached
  to the Result.
- Home tutorial embed: `testdata/onboarding.test.cjs` and
  `testdata/onboarding.browser.cjs` still pass; the browser run opens the
  bundle modal from the Chapter 4 embed and checks badge styling there.
- `go test ./internal/wsi18n -run 'TestEveryUsedKeyIsInTheEnglishTable|TestEveryEnglishKeyIsUsed'`
  plus locale parity across the 11 tables.
- Existing settings tests: `TestSettings*` asset tests (`settings_test.go`),
  `css_animation_invariant_test.go`, `config_summary_settings_test.go`,
  `frontend-settings.test.js`, `frontend-choices-refresh.test.js`,
  `TestSettingsTierRoutingBundleRenameReferences`.
- `python agents-plugin-tool/scripts/generate-package-assets.py --check` and `GOOS=windows go vet` for
  touched packages.

### Result (2598a4153) - 2026-12-07

Implemented Phase 1 across commits `09cfd37ad..2598a4153` on branch `impl/develop/scope-wispy-gloss` while preserving T0 compatibility (no persisted schema changes and no backend API changes):

- **Pure operations & combobox (`09cfd37ad`):**
  - Added `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-bundle-ops.js` (`window.WsTierBundleOps`) covering `SIZES`, `isMulti`, `cleanSlot`, `emptySlots`, `fromPersisted`, `toPersisted`, `configuredSizes`, `defaultKeepTier`, `swap`, `copyTo`, `fillAll`, `clear`, `nearestConfigured`, `toMulti`, `toSingle`, `cloneName`, `validate`, `rewriteBundleRefs`, `applyRenameToRouting`, `applyRenameState`, `dropRenameOnDelete`, and `invertForSave`.
  - Added opt-in `opts.popupMinWidth` in `dashboard-settings-combobox.js` (`positionPopup()`), keeping the 176px default unchanged for all other callers while clamping to viewport width.
  - Added `testdata/tier-routing-bundle-ops.test.cjs` registered via `TestTierRoutingBundleOps` in `settings_bundle_client_test.go`.
- **Bundle matrix, native modal, scoped CSS, wiring, & i18n (`90f0f35cf`, `f8cdfe408`):**
  - Added `dashboard-settings-tiers-bundle-matrix.js` (`window.WsTierBundleMatrix`, 7-column matrix `Bundle | S | M | L | XL | Refs | Action`, canonical `.hb.sm[data-h]`, `.tag.bundle`/`.tag.mine`, `.tag.caller-pill`, neutral `.tag` effort, dedicated `.bm-refs-tip` hover/focus popover, Edit/View & Clone actions, shadow & staged-rename indicators).
  - Added `dashboard-settings-tiers-bundle-modal.js` (`window.WsTierBundleModal = { create, buildSlotControls }`, native `<dialog class="bm-dialog">` inside `.tr-card`, 840px centered, header inline rename, mode switch + inline confirm preselecting `large` else first configured S..XL, `popupMinWidth: 380`, top-layer `.bm-copy-pop` mounted inside `<dialog>`, `WsHoldConfirm.attach` delete disabled with reason when referenced, innermost-first Esc layering, modal-local edits + atomic Apply/Cancel + staged single rename, read-only Project mode + `Edit in Global` jump, legacy Project delete).
  - Added `.tr-card`-scoped `dashboard-settings-tiers-bundle.css` (borderless Material tonal surfaces, self-contained `.tr-card .d-hold-btn` for Home Chapter 4 without `dashboard-settings.css`, finite reduced-motion-gated animations, zero `.bm-chip`/`.bm-effort-pill`).
  - Retired `bundlePanel`, `slotRow`, `slotFields`, `slotChip`, `slotSummary`, `bundleMatrix` (from `dashboard-settings-tiers-graph.js`), `.bm-chip`, `S.bundleDraft`, `newBundle`, `renameBundle`, `newbundle`, and `{type:"bundle"}` selection paths; registered the new assets in identical relative order across `tierRoutingScript`, `tierRoutingCSS`, `SettingsScript`, and `SettingsCSS` in `pages.go`.
  - Updated all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (+43 keys, -5 retired keys, full parity).
  - Switched `.tr-card .tag.bundle` in `dashboard-settings-tiers.css` from `--wb-technical` (dark container fill `#26385e`) to dual-theme `--tr-d-bundle` with `--wb-primary` fallback after dark-mode visual comparison revealed low dark contrast.
- **Tests, real-browser fixes, & review follow-up (`a7ff930d5`, `a12c26959`, `2598a4153`):**
  - Extended `testdata/tier-routing-ui-harness.cjs` with `HTMLDialogElement` `showModal`/`close`, capture+bubble dispatch, and explicit `WsHoldConfirm` stub; updated `tier-routing-ui.test.cjs` (78 tests), `tier-routing-scope-ui.test.cjs` (9 tests), `frontend-choices-refresh.test.js`, `frontend-settings.test.js`, `settings_test.go` (scoping + Decision 2803 4-assembly parity), `tier-routing-browser-helpers.cjs`, `tier-routing.browser.cjs`, `onboarding.browser.cjs`, and `settings-combobox.browser.cjs`.
  - Fixed a real Chromium interaction bug in `dashboard-settings-tiers-bundle-modal.js` where clicking `Apply` from a focused inline rename input triggered `blur -> renderHeader()` and shifted the centered `<dialog>` between `pointerdown` and `click`; excluded footer targets from the blur redraw and verified direct focused-input Apply in Chromium.
  - Addressed the single Important finding from `code-review-lite` (`C:\Users\user\.cache\ws@kang-sw-devenv\proj\de04b4ac@2bdeb1a2\review-paths\97fbdc9e-01-findings.md`): reserved `global.pendingRename.from` in `dashboard-settings-tiers-inspector.js` `slug()` so Add Group cannot collide with a staged bundle rename's save-time inverted key, with chained rename -> Add Group -> Save regression test in `tier-routing-ui.test.cjs`.

Verification (all Go/Playwright runs on `w5090` via `sys_lock.sh remote w5090 parallel-run`, zero skips):

- `node --test testdata/tier-routing-bundle-ops.test.cjs testdata/tier-routing-model.test.cjs testdata/tier-routing-ui.test.cjs testdata/tier-routing-scope-ui.test.cjs frontend-choices-refresh.test.js`: 122 pass / 0 fail / 0 skipped.
- `go test -v -count=1 ./internal/wsi18n -run "TestEveryUsedKeyIsInTheEnglishTable|TestEveryEnglishKeyIsUsed|Test.*Locale|Test.*Table"`: 11/11 top-level PASS (22 incl. subtests), 0 FAIL, 0 SKIP (4.126s).
- `go test -v -count=1 ./internal/wsdashboard -run "^TestTierRoutingBundleOps$|^TestTierRoutingModel$|^TestTierRoutingUI$|^TestTierRoutingScopeUI$|^TestTierRoutingStylesAreScoped$|^TestTierRoutingAssetAssembly|^TestSettingsTierRouting|^TestCSSInfiniteAnimationBudget$|^TestSettingsComboboxBrowser$|^TestTierRoutingScopeBrowser$|^TestOnboardingWizardBrowser$|^TestOnboardingProjectDegradationBrowser$"`: 16/16 PASS, 0 FAIL, 0 SKIP (52.475s; embedded Node tier tests 116/116 pass, 0 skipped; `TestSettingsComboboxBrowser` PASS 11.28s; `TestTierRoutingScopeBrowser` PASS 12.19s; `TestOnboardingWizardBrowser` PASS 22.79s; `TestOnboardingProjectDegradationBrowser` PASS 2.60s).
- `TestTierRoutingUIBrowser` (`WS_TIER_ROUTING_SHOTS`, `w5090`): logged `acceptance: all bundle/modal/matrix, graph interactions, picker, overflow and console checks passed` (single/multi persistence, row ops, top-layer copy menu, combobox `>= 380px`, non-truncation, hold-delete, staged rename 409/discard/200/2-project-refs, legacy Project hold-delete, picker, `errors=[]`, `overflowCases=[]`), failing only on the pre-existing out-of-scope Linux-font graph-column assertion at `tier-routing.browser.cjs:876` (`ticket-reviewer-completeness` `scrollWidth=201 > clientWidth=187` inside the Option A 232px column, which `## Constraints` excludes from scope and `settings_test.go:127` locks to `232px`).
- Broad `wsdashboard` run (`a12c26959`) also showed 6 unrelated pre-existing Settings browser failures (`TestSettingsGearScopeBrowser`, `TestSettingsSideChatBrowser/messenger`, `TestSettingsAndEmptyRootBrowser`, `TestSettingsInteractionBrowser`, `TestSettingsProductionBrowser`, `TestSettingsIAReorgBrowser`) and 2 unrelated pre-existing companion assertions in direct `frontend-settings.test.js` (47 pass / 2 fail / 0 skipped); none were skipped or weakened.
- `python3 scripts/generate-package-assets.py --check`: exit 0.
- `GOOS=windows go vet ./internal/wsdashboard ./internal/wsi18n ./internal/wspackage`: exit 0.
- Visual comparison (side-by-side in dark and light themes; temporary captures under `D:/Temp/tier-router-bundle-editor/` deleted after inspection):
  - compared `prod-matrix-dark.png` & `prod-matrix-light.png` (`WS_TIER_ROUTING_SHOTS`) vs `ai-docs/assets/mockups/261207/tier-router-bundle-editor/index.html` (`matrix` preset, dark & light): match (canonical `.hb.sm[data-h]` and `.tag.*` badges per Decisions 2799/2800; `.tag.bundle` contrast fixed in `f8cdfe408`).
  - compared `prod-modal-single-dark.png` & `prod-modal-single-light.png` (`WS_TIER_ROUTING_SHOTS`) vs `ai-docs/assets/mockups/261207/tier-router-bundle-editor/index.html` (`edit-single` preset, dark & light): match.
  - compared `prod-modal-multi-copy-dark.png` & `prod-modal-multi-copy-light.png` (`WS_TIER_ROUTING_SHOTS`) vs `ai-docs/assets/mockups/261207/tier-router-bundle-editor/index.html` (`edit-multi` + open `.bm-copy-pop`, dark & light): match.
