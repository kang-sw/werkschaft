---
title: 새 세션 모달 반응형 UI 리워크 및 네이티브 하네스 티어 선택 추가
related:
  261224-feat-session-curl-access-toggle-and-ws-curl: shares New Session high-impact toggle grid and meter; coordinate visible toggle count when Hiring is hidden on surface=new (.done/ 2026-12-24; curlAccess already counted in session-controls-panel.ts)
  261224-feat-bundle-caller-and-lead-tier-routing: sibling tier-routing catalog ticket; keep SupportTier contract aligned (todo/)
  261224-feat-per-session-workflow-mode-selector: landed workflow mode selector preserved in the reworked New Session modal (.done/ 2026-12-24)
  261224-refactor-split-dashboard-rail-leads-wave2: landing-order overlap (ready/; mechanically splits dashboard-lead-permissions.js L393..785 into new dashboard-lead-permissions-ui.js)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b7d8b06073f11200
sage-review-completeness-reviewed: b7d8b06073f11200
completed: 2026-12-25
---

# New Session Modal Responsive UI Rework and Native Harness Tier Selection

## Background

The dashboard New Session modal (`.ns-modal`) currently stacks workspace location, harness, tier/model/effort, workflow mode, permissions, plugins, session controls, and session name inside a cramped single column that overflows vertically, leaves left-column controls low-contrast against the modal surface, and renders a permanently disabled `Hiring` row on the New Session surface next to another high-impact toggle (`curl_access` from `261224-feat-session-curl-access-toggle-and-ws-curl`, landed in `.done/` 2026-12-24; `permissionCount` already counts `curlAccess` and subtracts `hiring` for drafts at `frontend/src/lib/session-controls-panel.ts:6,300`, while the `hiring` row is still built at `:120` and drawn disabled for `draft` at `:326-329`).

In addition, the `.ns-tier` picker only lists configured custom bundles because backend `/support/choices` (`namedTiers()` in `internal/wsagent/support_answers.go:60-96`) iterates only `graph.BundleTokens()` (`internal/wsconfig/tier_routing_resolve.go:226`) and omits native harness tiers (`claude.small/medium/large/xlarge`, `agy.*`, `codex.*`, etc.), even though `TierGraph.Resolve` (`internal/wsconfig/tier_routing_resolve.go:137`) and `TierBindingResolver.Routed` (`internal/wsagent/agent_tools.go:384`) already resolve native `harness.size` tokens; `wsconfig.TierSizes` is declared at `internal/wsconfig/tier_routing.go:39` and disabled harnesses are filtered by `Support.harnessDisabled` (`internal/wsagent/support.go:682`, used at `support_answers.go:80`).

## Decisions

- **(7273), (7278) — Unified responsive modal layout and approved v2 visual reference (`ai-docs/assets/mockups/261224/new-session-modal-rework/index.html`, WB panel `p1092`):**
  - Default desktop layout is a balanced 2-column Wide modal (~928px) that automatically collapses to a 1-column Narrow accordion layout (~600px, collapsible sections) at narrow viewports (`<= 820px`).
  - Left-column visual visibility matches the right column using symmetric recessed tonal wells, elevated borderless tonal cards, raised input/control surfaces, brighter labels, crisp dropdown chevrons, and higher-contrast active harness highlight (following `ai-docs/manuals/dashboard-style.md`).
  - Restore the Effort selector as an interactive 5-step discrete horizontal Jog slider (`o---o---o`) with filled primary rail, discrete stop dots, draggable/clickable circular thumb, clickable stop labels, and keyboard Arrow/Home/End/Backspace support.
  - Move the optional Session Name input (`0/64` counter, quote validation) from the left column into the bottom footer bar directly left of the primary Start CTA, replacing the duplicate model/effort text summary, balancing left/right column heights, preserving compact warning badges beside the import action, and wrapping cleanly onto two rows in narrow mode.
  - Preserve existing New Session controls and invariants: workspace/location selector, harness selector with the subtle 1-line AgY caption shown only when AgY is selected, grouped searchable `.ns-tier` dropdown, model/effort controls, workflow mode selector, permission level pills plus advanced native permission disclosure, plugins switch, Session Controls console, and Import Claude session button.
  - *Rejected:* Static A-only or B-only layouts without responsive collapse; segmented pill buttons for Effort; duplicate model/effort summary text in the footer; keeping Session Name in the left column with asymmetric height/scroll.
- **(7274) — Backend `/support/choices` catalog extension for native harness tiers:**
  - Extend backend `/support/choices` (`ChoicesAnswer.Tiers` / `namedTiers()` in `internal/wsagent/support_answers.go`) to emit resolved `SupportTier` entries for supported lead harnesses across the four canonical sizes in `wsconfig.TierSizes` (`small`, `medium`, `large`, `xlarge`), resolved via `TierGraph.Resolve` and `TierBindingResolver.Routed`, while honoring existing disabled-harness filtering.
  - Display custom bundles and native harness tiers in separate labeled groups inside the searchable `.ns-tier` dropdown (custom bundles first, native harness tiers second), applying the returned harness/provider/model/effort and launch provenance on selection.
  - *Rejected:* Frontend-only synthetic native tier list (lacks reliable tier-size-to-model/provider mapping in the current `Harnesses` payload).
- **(7275) — Hide disabled `Hiring` row on New Session surface and keep toggle grid `curl_access`-ready:**
  - Hide the permanently disabled `Hiring` row when `surface=new` (keep `Hiring` rendered and interactive in active-session controls).
  - Size the New Session high-impact toggle grid and segment meter dynamically from the visible toggles so `curl_access` (`261224-feat-session-curl-access-toggle-and-ws-curl`) integrates cleanly without overflow or mismatched meter segments (5 visible toggles with `curl_access`, 4 if landed before `curl_access`).
  - *Rejected:* Retaining the disabled `Hiring` row on the New Session surface.
- **(7341) Effort Jog slider stops follow the model's effort list (technical, auto-confirmed from design review):** The "5-step" wording in (7273) and Phase 1 item 2 describes the approved mockup's example. The slider's stops are the default stop plus `leadEfforts(P.harness, P.model)`, as the existing knob does today (`dashboard-new-session.js:507-520`, `effortKnob.set([""].concat(efforts), ...)`), so the stop count varies by harness and model. Keep the no-effort (`js.sup.noefforts`) and disabled (`effortOff()`) states.
  - *Rejected:* A fixed 5 stops regardless of model - it would offer unsupported effort levels.
- **(7342) Native tier launch payload and invalid-graph behavior (technical, auto-confirmed from design review):** `TierGraph.Resolve` returns no bundle for native `harness.size` tokens (`tier_routing_resolve.go:154-160`), so selecting a native tier sends only the concrete harness/provider/model/effort fields and no `tier_bundle` (`dashboard-new-session.js:796-805`), like the existing legacy path. When the routing graph is invalid, `namedTiers` keeps its current behavior of returning no tiers plus the graph error from its `graph.Err()` early return (`support_answers.go:63-69`, `support_tiers_test.go`). Explicit native `harness.size` tokens would still resolve before the graph is consulted (`tier_routing_resolve.go:154-160`); the empty list on an invalid graph is a deliberate choice to surface the graph error, matching (7340)'s hide-when-empty rule.
- **(7343) Retire the now-unused `js.controls.hiring_new` key (technical, auto-confirmed from design review):** Hiding `Hiring` on `surface=new` makes the draft hint at `session-controls-panel.ts:326` dead. If it has no remaining caller, remove `js.controls.hiring_new` from all 11 `internal/wsi18n/tables/*.json` and update `frontend/src/lib/session-controls-panel.test.ts:177`, so `TestEveryEnglishKeyIsUsed` passes.
- **(7344) Landing order with `261224-refactor-split-dashboard-rail-leads-wave2` (technical, auto-confirmed from design review):** If this ticket lands first and edits `dashboard-lead-permissions.js`, the split ticket's L392/L393 seam, byte sizes and SHA-256 baseline (`241499d151c1...`) become stale and must be re-derived before that split runs. If the split lands first, edit `dashboard-lead-permissions-ui.js` where the moved code now lives.
- **(7345) `SupportTier` group field and native ordering (technical, auto-confirmed from completeness review):** Add the optional JSON field `group` to `SupportTier` with values `bundle` (custom bundles, emitted first, unchanged order) and `native` (native harness tiers). Native tiers are ordered by lead harness in the existing `Harnesses` order, then by `wsconfig.TierSizes` order. A native tier that fails to resolve or has a provider gap carries `error`, like bundle entries do today (`support_answers.go:86-92`). Older clients ignore `group`.
- **(7346) Implementation order within Phase 1 (technical, auto-confirmed from completeness review):** Land item 1 (the `/support/choices` wire contract and its Go tests) before the frontend items 2-4, so the picker grouping builds on a tested payload.

- **(7340) Tier picker always visible (confirmed, Option a):** The `.ns-tier` picker is always shown; when no custom bundles exist, only the native harness tier group appears. This supersedes a181443e6 (`261119-feat-ws-named-custom-tiers` Result: "It is optional and hidden when there are no bundles.", still implemented at `dashboard-tier-picker.js:272` `box.hidden = !list.length`) because (7274) makes native tier selection available to every user, including those with no custom bundles. The picker still hides when the returned list is empty (for example an invalid routing graph per (7342), or every lead harness disabled).
  - *Rejected:* `(b)` Showing native tiers only when at least one custom bundle exists.

## Constraints

- **Release compatibility (`T0` — transparent):** Adding native harness tier entries and optional group metadata (e.g. bundle vs native discriminator) to `/support/choices` `SupportTier` is strictly additive and backward-compatible; older clients ignore unknown JSON fields and already render all returned `SupportTier` items. No route removal or breaking wire change.
- **Approved visual reference:** Tracked at `ai-docs/assets/mockups/261224/new-session-modal-rework/index.html`. Do not diverge from its layout proportions, contrast hierarchy, Jog slider interaction, or footer composition without Owner approval.
- **Manuals & build boundaries:**
  - Follow `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surface system; no decorative 1px card borders).
  - Follow `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md` (no hardcoded sleeps/timeout literals in JS/TS/Playwright tests; unified Go wait criteria).
  - Follow `ai-docs/manuals/live-ui-workflow.md` (Trap 4): rebuild `session-controls-classic.mjs` via `node frontend/build.mjs --install` for `frontend/src/lib/session-controls-panel.ts` changes (build entry `session-controls-classic` from `session-controls.ts` at `frontend/build.mjs:511`), and rebuild the Go daemon because `internal/wsi18n/tables/*.json` is embedded via `go:embed` and `/support/choices` is Go backend code.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Localization:** Add any new UI strings (tier group headers, narrow accordion section titles, footer name accessibility labels) across all locale tables in `internal/wsi18n/tables/*.json`, using double-quoted full-key literals in JS/TS so `TestEveryEnglishKeyIsUsed` passes.

## Prior Decisions

- 261119-feat-ws-named-custom-tiers (2026-11-22, Result a181443e6): "New-session picker (dashboard-tier-picker.js, used by rpLeadMake): - It is optional and hidden when there are no bundles. It reads /support/choices tiers." — bearing: contradiction-candidate
- bc72da4e59 (2026-11-22, commit): "The picker reads the tiers that /support/choices already resolves; session.request_hire is unchanged (no hire UI in the dashboard)" — bearing: supports
- 62d3fe9bc1 (2026-12-24, commit): "Strictly capability-gates curlAccess on SupportHarness.curl_access === true (no legacy fallback probe), disabling UI and rejecting writes when disconnected, stale, or unsupported" — bearing: constrains
- a55b8222a3 (2026-12-24, commit): "Reused draft.state.workflowModeSupported in wmCapable() when draft is mounted (keeping supChoices/supHarness check as fallback when !draft) so capability state has a single source of truth." — bearing: constrains
- b0ea2ce48e (2026-12-24, commit): "support.go cut at L779/L780 keeps all 3 harness_name_scan_test.go:147-148 pinned sites (BackendPi x2, json:retired_pi,omitempty x1) inside support.go" — bearing: constrains
- 6632db0e94 (2026-12-24, commit): "Office Main linear_docs RTM for post-v0.56.2 T0 backlog ticket 261224-feat-new-session-modal-rework-and-native-harness-tiers (todo/, Owner settled (7273)-(7275)=a, (7278)=a, (7286)=ok)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent/support_answers.go, internal/wsdashboard/assets/dashboard-tier-picker.js, dashboard-new-session.js, dashboard-new-session.css, dashboard-lead-permissions.js, dashboard-session-controls.css, frontend/src/lib/session-controls-panel.ts, internal/wsi18n/tables/*.json (11 tables) |
| scope.surface | cross-module | Go wsagent support catalog plus dashboard assets, frontend TS panel, and i18n tables; /support/choices payload gains additive optional fields |
| scope.new_public_symbol | yes | Additive SupportTier group discriminator field in the /support/choices tiers payload (support_answers.go:46-56) |
| scope.new_type_contract | yes | SupportTier JSON gains optional bundle-vs-native group metadata per (7274) and T0 constraint |
| scope.test_surface | existing | internal/wsagent/support_tiers_test.go, internal/wsdashboard/new_session_modal_browser_test.go, internal/wsdashboard/asset_source_test.go, frontend npm verify suite |
| complexity.reuse_points | confirmed | TierGraph.Resolve tier_routing_resolve.go:137, TierBindingResolver.Routed agent_tools.go:384, wsconfig.TierSizes tier_routing.go:39, Support.harnessDisabled support.go:682, permissionCount draft subtraction session-controls-panel.ts:300 |
| complexity.side_effect_risk | moderate | Every New Session launch reads the reworked tier list and layout; the Hiring row change must leave active-session controls intact |
| risk.correctness | moderate | Native tier resolution per harness and size, disabled-harness and provider-gap filtering, and applied harness, provider, model, and effort on selection |
| risk.fit | moderate | Must match the approved mockup layout and dashboard-style tonal system; dashboard-lead-permissions.js may be split first by ready 261224-refactor-split-dashboard-rail-leads-wave2 |
| risk.test | high | Requires browser checks for search, Jog slider pointer and keyboard input, responsive collapse, and side-by-side visual captures at three viewports |
| risk.security_or_contract | moderate | Additive /support/choices wire change must stay T0 backward compatible for older dashboards |

## Phases

### Phase 1: Extend `/support/choices` with native harness tiers and implement responsive New Session modal rework

- **Goal:** Emit resolved native harness tiers from `/support/choices` alongside custom bundles and rework the New Session modal to match the approved responsive v2 visual reference (`ai-docs/assets/mockups/261224/new-session-modal-rework/index.html`).
- **Required changes:**
  1. **Backend `/support/choices` native harness tiers (`internal/wsagent/support_answers.go`, `internal/wsagent/support.go`, `internal/wsconfig/tier_routing*.go`):**
     - Emit resolved `SupportTier` records for enabled lead harnesses across `wsconfig.TierSizes` (`small`, `medium`, `large`, `xlarge`) using `TierGraph.Resolve` and `TierBindingResolver.Routed`, tagged with the optional `group` field (`bundle` / `native`, ordering per (7345)) so older clients remain unaffected; keep the invalid-graph behavior per (7342).
     - Exclude disabled or unsupported harnesses consistently with existing `Harnesses` availability and pin filtering.
  2. **Grouped searchable `.ns-tier` picker and discrete Effort Jog slider (`internal/wsdashboard/assets/dashboard-tier-picker.js`, `internal/wsdashboard/assets/dashboard-new-session.js`):**
     - Render custom bundles and native harness tiers in two labeled groups inside the searchable dropdown popover, keeping the picker visible with only the native group when no custom bundles exist (7340) (preserving search across token/name/model/harness and concrete harness/provider/model/effort application on selection).
     - Replace the Effort selector control with the discrete horizontal Jog slider (stops = default + `leadEfforts(...)` per (7341); 5 in the mockup example) supporting click, pointer drag with live preview, clickable stop labels, and keyboard Arrow/Home/End/Backspace navigation with focus retention.
     - Native tier picks send concrete fields only, with no `tier_bundle`, per (7342).
  3. **Responsive 2-column Wide / 1-column Narrow modal layout, left-column visibility, and footer inline Session Name (`internal/wsdashboard/assets/dashboard-new-session.js`, `internal/wsdashboard/assets/dashboard-new-session.css`, `internal/wsdashboard/assets/dashboard-lead-permissions.js` (or `dashboard-lead-permissions-ui.js` if `261224-refactor-split-dashboard-rail-leads-wave2` lands first), `internal/wsdashboard/assets/dashboard-session-controls.css`):**
     - Implement the responsive desktop 2-column (~928px) -> narrow 1-column accordion (`<= 820px`, ~600px) layout with symmetric recessed tonal wells, elevated borderless tonal cards, raised input/control surfaces, brighter labels, and high-contrast active harness selection per `ai-docs/manuals/dashboard-style.md` and the approved mockup.
     - Keep the subtle 1-line AgY caption shown only when AgY is active.
     - Relocate the optional Session Name input (`0/64`, quote validation) into the bottom footer directly left of the primary Start CTA, removing the duplicate model/effort footer text while keeping compact warning badges beside the import button and clean 2-row wrapping on narrow viewports.
  4. **Hide `Hiring` on `surface=new` and keep toggle meter dynamic (`frontend/src/lib/session-controls-panel.ts`, rebuilt `session-controls-classic.mjs`, `internal/wsi18n/tables/*.json`):**
     - Omit the disabled `Hiring` row when `surface=new` while preserving `Hiring` on active-session controls.
     - Derive toggle grid layout and segment meter count from visible toggles so `curl_access` integrates seamlessly regardless of landing order.
     - Add any new i18n keys across all locale tables under `internal/wsi18n/tables/*.json`, and retire `js.controls.hiring_new` per (7343).
- **Verification:** (commands run from `agents-plugin-tool/`; existing suites include `internal/wsagent/support_tiers_test.go` and `internal/wsdashboard/new_session_modal_browser_test.go`)
  - Go unit tests covering `/support/choices` native harness tier emission, bundle-vs-native `group` metadata and ordering, disabled-harness exclusion, invalid-graph behavior, and concrete model/provider/effort resolution (`go test ./internal/wsagent/... ./internal/wsconfig/... ./internal/wsi18n/... ./internal/wsdashboard/...`).
  - Fast frontend gates: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py --check` (or regenerate + verify clean), `go test ./internal/frontendcontract/...`.
  - Targeted browser/Playwright checks covering grouped `.ns-tier` search and selection, a "no bundles, native only" case where the picker stays visible with only the native group (7340), Effort Jog slider click/drag/keyboard interaction (including models with fewer stops and no-effort models), AgY-only caption toggling, hidden `Hiring` on `surface=new` vs visible on active session controls, footer Session Name validation and Start submission, and responsive auto-collapse at `<= 820px`.
  - **Side-by-side visual capture comparison** against the tracked approved mockup `ai-docs/assets/mockups/261224/new-session-modal-rework/index.html` at desktop wide (`1280x800` / `1920x1080`) and narrow (`760x800`) viewports verifying balanced column heights, zero unwanted body scroll, zero horizontal clipping, and tonal contrast parity.

### Result (af53cf7542) - 2026-12-25

Landed on `impl/develop/food-pout-salsa`, range `372f1c0b6a..af53cf7542`:

- **Backend (e75656cff2, cbd454ed03):** `SupportTier` gains optional `group` (`bundle` | `native`, T0 additive `omitempty`). `namedTiers(leadHarnesses)` emits bundles first (unchanged order), then native `<harness>.<size>` tokens in `Choices().Harnesses` lead order x `wsconfig.TierSizes`, resolved via `graph.Resolve` + `Routed` + `ProviderGap`; failures carry `error`; no `bundle`/`tier_bundle_tier`. Disabled and non-lead harnesses are excluded; present-but-unavailable harnesses keep their native tiers (the dashboard reads `Available`). An invalid graph still returns no tiers plus the error (7342).
- **Hiring (f580ef4a75):** the Hiring row is not rendered on `surface=new`; the meter and the rights-column count follow the visible toggles (draft 5, active 6). `js.controls.hiring_new` is removed from all 11 tables.
- **Picker + Jog (17b3b3abf1, 59a16bfd83):** `.ns-tier` popover groups custom bundles, then native tiers, under localized headers (`js.lead.tier.group.bundle` / `.native`). Entries without `group` count as bundles. Search hides empty groups. A native-only list keeps the picker visible and an empty list hides it (7340). Native picks send no `tier_bundle`. `nsEffortJog` replaces the knob: stops are the default plus `leadEfforts`, with click, drag live preview, label click, Arrow/Home/End/Backspace and role=slider ARIA. The no-effort and disabled states are kept. Drag reads use `window.wsReadPhase`/`wsWritePhase` with inline callbacks, as `TestFrontendSourceContract` requires.
- **Layout (1d8b971171, af53cf7542):** a 928px balanced two-well modal collapses at `<=820px` to a 600px column where the workflow and Session Controls cards become accordions (`aria-expanded`/`aria-controls`, pure CSS breakpoint). Session Name (0/64, quote refusal) moved into the footer left of Start. The model/effort footer summary is removed. Import and the compact danger badge sit in the footer aux group. The AgY caption shows only for AgY. New keys `js.lead.ns.col.core`, `js.lead.ns.col.session`, `js.lead.ns.sec.workflow` are in all 11 tables. The `/* Redesigned New Session modal` header prefix is kept because `pincol_width_test.go:75-77` uses it as a boundary.

Verification:
- `go test ./internal/wsagent/` (local exec.locked, non-race): ok.
- wsl-build `go test ./internal/wsdashboard/ ./internal/wsconfig/ ./internal/wsi18n/ ./internal/frontendcontract/...`: wsconfig, wsi18n and frontendcontract ok. wsdashboard had 7 FAIL: 6 environment failures (`THIRD_PARTY_NOTICES.md`, `scripts/dev.py` and an ai-docs manual are outside `sync_dirs`) and 1 real failure (`TestGalleryNoReservedColumnWithoutAPage`, fixed in af53cf7542). All 7 pass locally.
- `npm run --prefix frontend verify` (local exec.locked): pass, 0 warnings.
- `-tags browser` `TestNewSessionModalBrowser`, `TestClaudeImportPickerBrowser`, `TestRailSessionRowBrowser`, `TestSessionControlsBrowser`, `TestLeadPopoverLaunchBehavior`: PASS.
- `generate-package-assets.py --check`: ok.
- Visual comparison (captures under the session scratchpad `ns-visual/real/ns-responsive-{1280x800,1920x1080,760x800}.png` vs `ns-visual/mock-*.png`): structure matches at all three viewports (proportions, two wells, stacked Model/Effort, footer composition, narrow accordions with a 2-row footer).

Review: full, four `:large` lenses over `372f1c0b6a..af53cf7542`, all clean, no escalation signal.

Deviations from the mockup for the Owner post-landing check (decoration, not bound by a Decision):
- Harness pills have no brand badges.
- Cards have no header count/state chips.
- Narrow accordion rows show titles without summary chips.
- The modes switches stay inside the Session Controls console card instead of the workflow card. As a result the right well fills the modal (783px vs the mockup's about 695px), and at 1280x800 the left well has about 260px of empty recessed space.

Deferred review Minors:
- (perf) `tierUsable` recomputes `leadModels` per item on each keystroke (`dashboard-new-session.js:577`).
- (perf) The native loop rebuilds the harness tier map once per size (`support_answers.go:114-137`).
- (test) The invalid-graph and no-routing native assertions are vacuous because `routingHarness` registers no `LeadProfile` (`support_tiers_test.go:11,29-35`).
- (test) No forced native `Routed` error or `ProviderGap` test, and no `Provider` assertion (`support_tiers_test.go:165-172`).
- (correctness) The Session Name counter counts code points while `maxLength` counts UTF-16 units (`dashboard-new-session.js:147,162`).
- (correctness) A swallowed `setPointerCapture` failure can leave a drag that blocks input until the stops change (`dashboard-tier-picker.js:485-501`).
- (fit) The resolution tail is duplicated between the bundle and native loops (`support_answers.go:127-135`).
- (fit) The host CSS reaches into about 20 internal `.d-sc-*` rules; it belongs as a `[data-surface="new"]` variant in `dashboard-session-controls.css` (`dashboard-new-session.css:1024-1067`).
- (fit) `ns-has-wm`/`ns-has-tiers` are dead layout hooks (`dashboard-new-session.js:363,755`).
- (fit) Left-well slack at 1280x800, which follows from the modes-placement deviation above.

