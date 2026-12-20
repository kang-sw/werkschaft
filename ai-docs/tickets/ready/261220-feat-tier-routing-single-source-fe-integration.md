---
title: "티어 라우팅 단일 소스 역할·4핀 그래프·하네스 모드 FE 최종 통합"
blocked-by:
  - 261220-feat-tier-routing-single-source-backend
related:
  261220-feat-tier-routing-single-source-backend: prerequisite - lands decision unification, single_slot/nominal_tier/single_route DTO fields, atomic POST /api/config/harness-tiers, and 11-locale i18n keys
  261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui: context - shared settings catalog and tier UI surface; independent landing
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 1cf28b2adc67b19e
---

# Tier Routing Single-Source Roles, 4-Tooth Pin Graph, and Atomic Harness Mode Frontend Integration

## Background

During Owner-supervised live-source FE prototyping on branch `impl/develop/fe-tier-routing-single-source-and-harness-modal` (final approved tip `231a8b95d9074b251c72ea66fdbf2fcc4ad9e734`, live-source gen 1), the Tier Routing graph and Harness Mode modal UX was iteratively refined and received final Owner visual approval on 2026-12-20 (`"ㅇㅋ 좋습니다. 이걸로 최종 승인. 진행하세요"`).

Because the backend foundation (`261220-feat-tier-routing-single-source-backend`, `(6179)=a`) was intentionally split out to avoid overlapping asset edits while prototyping, the prototype branch currently contains temporary shims and prototype-only artifacts that must NOT land unchanged:

1. `dashboard-settings-tiers-model.js:25-68,371` and `dashboard-settings-tiers-graph.js:559-571` synthesize a read-only `decision` preview node with a hardcoded `DECISION_SMALL_MODEL` fallback (`codex: "luna"`, `agy: "hydrogen"`) and hardcode the 6 single-slot role names instead of consuming the backend's authoritative `/api/config/tier-routing` DTO fields (`single_slot`, `nominal_tier`, `single_route`, `(6186)`).
2. Harness Mode saves in `dashboard-settings-tiers.js:482-530` loop through up to four separate (unchanged slots are skipped; prototype `dashboard-settings-tiers.js#L508-L530`) `/api/config/set` / `/api/config/reset` calls and send `provider: slot.provider || ""` on Werk edits instead of calling the backend's single atomic `POST /api/config/harness-tiers` endpoint (`(6183)`, `(6184)`).
3. The prototype branch added 20 i18n keys only to `en.json` and `ko.json` (which `261220-feat-tier-routing-single-source-backend` lands across all 11 locales), modified unrelated `agents-plugin-tool/frontend/src/lib/session-controls-live.ts` & `.test.ts`, and differs by five absent `ready/` ticket files plus one absent `.done/` ticket relative to `develop` at `d32bfd68755d` (verified with `git diff --name-status d32bfd68755d 231a8b95d9 -- ai-docs/tickets/`).
4. `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-browser-helpers.cjs:517-518` still checks `.pin[data-selector=xlarge]` without distinct singleton pin coverage (`data-pin-tier="single"`).

This ticket cleanly ports the Owner-approved Tier Routing FE assets/tests from `231a8b95d9074b251c72ea66fdbf2fcc4ad9e734` onto post-backend `develop`, retires all prototype shims, wires the authoritative backend DTO and atomic Harness Mode API, reconciles i18n/tests/guards, and verifies full frontend/backend integration.

## Decisions

- **Lock in Owner-approved Tier Routing FE UX from prototype tip `231a8b95d9074b251c72ea66fdbf2fcc4ad9e734` (`(6180)=a`, `(6221)=a`, Owner final approval 2026-12-20):**
  - Preserve the approved visual and interaction design across the Tier Routing assets (`dashboard-settings-tier-matrix.js`, `dashboard-settings-tiers*.js`, `dashboard-settings-tiers*.css`, `settings_test.go` CSS/layout guards):
    - Single-source role presentation (circuit/person icon, 1-target only without per-size exceptions, resolved concrete model readout) and Depth-0 configured tier cubes.
    - Built-in Harnesses matrix row-click launching Harness Mode modal (4 fixed S/M/L/XL slots, identity locked, per-slot reset, Werk per-slot provider hint).
    - Multiplex 4-pin / 5-split drag-and-drop, wildcard fallback center pins, dashed exception wires, visible outer wildcard drop zone.
    - Fixed 2-axis `.gscroll` viewport (`clamp(460px, calc(100dvh - 280px), 760px)`), sticky opaque `.colhd` (z-index 4, excluded from pan), `renderBody` scroll-offset preservation, 2-axis mouse/pen background pan, and phased Read→Compute→Write 4-edge wire-drag auto-pan.
    - Full 4-tooth `S/M/L/XL` edge comb whenever `>= 1` tier exception is mapped (`.on` vivid, `.dim` opacity `.24`, zero-mapped outputs empty, zero-mapped inputs keeping hidden `.off` pins for drag bloom) with borderless `10x4px` horizontal interlocking tooth pins (`1.25px` radius, expanded transparent hit area `inset -1px -3px`, neutral tooth tone for single-slot pins) and exact wire/drag anchor parity.
- **Retire prototype shims and bind exclusively to `261220-feat-tier-routing-single-source-backend` contracts (`(6112)=a`, `(6113)=a`, `(6114)=b`, `(6118)=b`, `(6181)`–`(6187)`):**
  - Remove the synthetic `decision` preview node, hardcoded `DECISION_SMALL_MODEL` table, and hardcoded 6-role name list; drive single-slot rendering, icons, inspector behavior, and concrete-model resolution strictly from backend `/api/config/tier-routing` DTO fields (`single_slot`, `nominal_tier`, `single_route`).
  - Persist `decision` and all single-slot role overrides through `nodes.<role>["*"]` (authoring only `*` while preserving any legacy non-`*` selectors returned/retained by the backend per `(6181)`).
  - Wire Harness Mode modal save/reset to ONE atomic `POST /api/config/harness-tiers` request containing `{ scope, target, context, harness, slots: { small, medium, large, xlarge } }` (`{ action: "set", backend?, model?, effort?, provider? }` or `{ action: "reset" }`), consuming returned `slots.<size>.stored` and `slots.<size>.resolved` per-slot values (backend prerequisite Decision (6183)), preserving Werk inherited/selected `provider` by omitting `provider` on model-only edits rather than sending `""`, and respecting backend-authoritative built-in harness validation/availability.
  - Keep ordinary graph edge edits on `/api/config/set` / `/api/config/reset` and preserve coexistence with the legacy `tiers` (`agents.tier`) settings section.
- **Strict scope hygiene on porting from prototype branch:**
  - Port ONLY the Tier Routing FE assets, Tier Routing CJS test suites, and Tier Routing CSS/layout assertions in `settings_test.go` from `impl/develop/fe-tier-routing-single-source-and-harness-modal` (`231a8b95d9074b251c72ea66fdbf2fcc4ad9e734`).
  - Do **NOT** carry over the prototype branch's unrelated edits to `agents-plugin-tool/frontend/src/lib/session-controls-live.ts` / `.test.ts`, do **NOT** delete any `ai-docs/tickets/` files, and do **NOT** overwrite backend's `dashboard-settings-catalog.json` deprecation rows or 11-locale `wsi18n` tables.
- **Compatibility tier: T0 transparent:**
  - Consumes the additive T0 backend DTO (`single_slot`, `nominal_tier`, `single_route`) and additive `POST /api/config/harness-tiers` endpoint landed by `261220-feat-tier-routing-single-source-backend`; introduces no new on-disk config fields, SQLite schema changes, MCP tool/argument changes, or manifest changes.
  - Fallback handling when rendering against an older daemon lacking `single_slot` degrades safely without crashing.

- **(6251) Older-daemon fallback uses legacy presentation without inference (auto-confirmed technical, populator gap):** Treat absent `single_slot` as legacy multi-tier presentation using existing `size`/`routes` fields; do not infer six role names, synthesize a missing `decision`, or resolve concrete models client-side. For `single_slot:true`, absent/error `single_route` stays unresolved/error using backend evidence, never a guessed model. Ordinary legacy graph writes remain available under existing permissions. If single-slot metadata is absent, keep Harness Mode inspection read-only; if an otherwise supported daemon returns 404/405 for the atomic endpoint, preserve the draft, show unsupported-save feedback, and disable further Harness Mode submission for that context until refreshed. Never fall back to multiple leaf writes.
  - *Rejected:* Reintroducing prototype role/model tables or non-atomic saves; those contradict single-source authority and (6183). Legacy rendering over guessed new semantics preserves older-daemon usability with explicit display degradation.
- **(6252) Retain the two preview translations as compatibility keys (auto-confirmed technical, populator gap):** Preserve `js.settings.tier_routing.single_source.preview` and `js.settings.tier_routing.single_source.preview_note` in all 11 locale tables supplied by the backend prerequisite, while removing their synthetic-preview consumers. Add only those exact two keys to the documented compatibility exceptions in `internal/wsi18n/keys_test.go::TestEveryEnglishKeyIsUsed`; keep all other used-key and locale checks intact. This follows the test's existing narrow retired-UI compatibility pattern and preserves the prerequisite's 20-key contract.
  - *Rejected:* Deleting prerequisite translations, fake live consumers, or broad unused-key suppression; narrow retention avoids a cross-ticket reversal and keeps obsolete preview UI retired.
- **(6253) Four-action normalization preserves selected-layer inheritance (auto-confirmed technical, populator gap):** Retain separate nullable `stored` and effective `resolved` values per slot in the client. Before the first atomic response, obtain selected-layer values from the existing config snapshot and treat an absent selected-layer value as null; never substitute the effective value for stored. On Save emit exactly four actions: explicit reset or untouched null stored -> exactly `{action:"reset"}`; untouched non-null stored -> `set` with that stored leaf's fields; edited slot -> `set` with normalized draft model/effort and harness-locked backend. Remove any stale reset flag when the user edits that slot. Omit Werk provider unless deliberately changed/selected, including model-only edits; an intentional default/empty provider selection sends its explicit value per (6184). Never copy another slot's provider. Retain presence information rather than conflating absent fields, empty values and inherited values.
  - *Rejected:* Sending only changed slots (invalid cardinality), copying all resolved values (pins inherited slots), or adding a keep action (outside the API contract). Selected-layer normalization over effective-value flattening preserves existing scope semantics.
- **(6254) Await atomic save and keep retryable modal state (auto-confirmed technical, populator gap):** Replace the close-before-unawaited-save path. Capture scope/target/context/harness for the request; while pending keep the modal open, mark it busy, and disable Save, slot mutations, and modal dismissal to prevent duplicate/inconsistent submission. On 400/403/409/500 or transport failure keep drafts/reset/provider intent and show the existing backend error envelope or transport error; re-enable editing/retry without publishing local partial slot state. A transport failure does not prove the server rolled back; refresh authoritative state before retry while preserving the user's draft intent. On success replace all four stored/resolved pairs together from `response.slots`, synchronize the existing settings snapshot/`ctx.onSaved` contract (adapt or refresh it rather than passing an incompatible response), update the matrix/graph and legacy tiers view, then close and report success. A refresh failure after a successful POST is reported as saved-but-refresh-failed, not a failed write; prevent stale completions from repainting another selection or disposed host.
  - *Rejected:* Optimistic per-slot mutation or immediate modal closure; awaiting one authoritative result over fire-and-forget preserves atomic errors, user drafts, and the existing shared settings consumers.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_registry_lookup.go`, `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`, `agents-plugin-tool/internal/mcp/computer_use_config.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **No autonomous daemon restart or live-source swap (`live-ui-workflow.md`):** The worker must NOT restart the running daemon or swap/revert the Owner's active live-source gen 1 mount (`blatancy-accurate-outclass`). Live-source revert / embedded-asset reload is coordinated by the lead with the Owner after this ticket lands on `develop`.
- **i18n parity & used-keys cleanliness:** Keep all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) passing `go test ./internal/wsi18n/...`; retain the two preview-only keys (`single_source.preview`, `single_source.preview_note`) with only the exact compatibility exceptions in (6252) after retiring the preview consumers.
- **Unified test wait criteria:** All new or modified Go/JS/Playwright tests follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` (no fixed sleeps or per-test timeout literals).

## Verified Integration Facts

Evidence baseline: `develop` at `d32bfd68755d`; prototype references below mean immutable commit `231a8b95d9074b251c72ea66fdbf2fcc4ad9e734`, not a moving branch. This ticket is a draft atop that baseline at `c686cfdaff`.

- Approved visual reference repository paths at that prototype commit: [graph CSS](../../../agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.css), [graph renderer](../../../agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js), [drag interactions](../../../agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-drag.js), and [Harness Mode modal](../../../agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-bundle-modal.js). Pinned evidence: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.css#L28-L40`, `dashboard-settings-tiers-graph.css#L101-L120`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-drag.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-bundle-modal.js`, and `agents-plugin-tool/internal/wsdashboard/settings_test.go`. Render these immutable sources for the required side-by-side comparison capture; do not touch the live mount or daemon.
- Older-daemon fallback is settled by (6251); the missing metadata/endpoint cases must not restore prototype inference or multi-request writes.
- Backend prerequisite status is ready, with no Phase 1 Result. Its six-role DTO, decision runtime semantics, atomic endpoint, catalog deprecations, and all-11-locale additions are pending 261220-feat-tier-routing-single-source-backend. Empty search proof at baseline: `git grep -n -E 'harness-tiers|single_slot|single_route|nominal_tier' d32bfd68755d -- agents-plugin-tool/internal/mcp/dashboard_tier_routing.go agents-plugin-tool/internal/wsdashboard/config_routes.go agents-plugin-tool/internal/wsdashboard/daemon_http.go` returns no matches. Contract references in this ticket describe that prerequisite's approved plan, not landed behavior.
- Atomic success envelope is `{scope,target,context,harness,slots:{small:{stored,resolved},medium:{stored,resolved},large:{stored,resolved},xlarge:{stored,resolved}}}`; each stored value is AgentTier or null and each resolved value is AgentTier. Exactly four set/reset actions are required, with no keep action. Reset accepts no additional fields. Built-ins are claude, codex, agy, werk and pi-rpc, including disabled/unavailable identities for configuration editing; runtime availability remains distinct. Provider omission/presence follows backend Decisions (6183)-(6184) (pending 261220-feat-tier-routing-single-source-backend).
- Prototype `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js#L482-L503` flattens selected-layer or effective values into model/effort/provider/backend and infers source by comparing model/effort with defaults. It does not retain a nullable stored/resolved pair. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-bundle-modal.js#L1399-L1436` hydrates four draft slots/defaults/sources/reset flags; `#L1217-L1223` closes before calling the unawaited save. The prototype alone does not settle payload normalization or save state; (6253)-(6254) supply those integration rules.
- Preview-only keys `js.settings.tier_routing.single_source.preview` and `js.settings.tier_routing.single_source.preview_note` are part of the prerequisite's approved 20-key addition. At baseline, `agents-plugin-tool/internal/wsi18n/keys_test.go#L87-L87`, `#L215-L215`, and `#L233-L233` define usedKeys, TestEveryUsedKeyIsInTheEnglishTable and TestEveryEnglishKeyIsUsed. The latter checks unused English keys, so keeping parity alone does not establish cleanliness after removing preview consumers. Retain these two keys under the narrow compatibility exceptions in (6252); do not overwrite the prerequisite's tables wholesale.
- Existing browser gate is `TestTierRoutingUIBrowser` in `agents-plugin-tool/internal/wsdashboard/tier_routing_browser_test.go#L162-L162`, under the browser build tag; ordinary package tests do not execute it. `WS_TIER_ROUTING_SHOTS` enables captures in that file. Verification commands here are planned gates, not tests already run during fact population.

## Prior Decisions

- 261220-feat-tier-routing-single-source-backend (2026-12-20, Decisions): "Mark exactly six core roles as single_slot: true in derived runtime/playbook metadata" — bearing: constrains
- 261217-feat-werkschaft-harness-disable-toggle (2026-12-18, Result): "Stored options remain visible and read-only while users can switch away or repair a bundle." — bearing: constrains
- bc28b6e96c (2026-12-16, commit): "preserve backend schema, resolution lookups, legacy bundles and missing-module fallback (T0 execution/T1 display degradation)." — bearing: constrains
- 54e53d70dc (2026-06-12, commit): "Tier flows declaratively: frontmatter tier: is the single source" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Nine changed JS assets, three CSS assets, settings_test.go and five CJS files; plus the exact compatibility-key exceptions in internal/wsi18n/keys_test.go |
| scope.surface | cross-module | Dashboard UI consumes MCP tier-routing DTO and dashboard config HTTP writer |
| scope.new_public_symbol | no | Phase consumes prerequisite endpoint and fields through existing WsSettingsTierRouting and modal helpers |
| scope.new_type_contract | no | Prerequisite owns single-slot DTO and atomic request/response; FE consumes those contracts |
| scope.test_surface | existing | tier-routing-model.test.cjs, tier-routing-ui.test.cjs, tier-routing-badges-ui.test.cjs, browser-helpers.cjs and settings_test.go |
| complexity.reuse_points | confirmed | Approved prototype graph/modal, WsTierModel, existing selectionFor and config snapshot hooks |
| complexity.side_effect_risk | high | Global/project graph and harness model/provider edits persist and affect future runtime model selection |
| risk.correctness | high | Null stored inheritance, four-slot normalization, provider omission and async save state interact |
| risk.fit | moderate | Owner-approved prototype is fixed; DTO migration must preserve its interactions and shared settings consumers |
| risk.test | high | Browser drag/pan, old-daemon fallback, atomic errors, Go guards and 11 locale used-key checks span separate gates |
| risk.security_or_contract | moderate | FE writes persistent config through authenticated backend scope/target/context validation and consumes pending atomic contract |

## Phases

### Phase 1: Port approved Tier Routing FE assets, wire authoritative backend DTO & atomic Harness Mode API, and verify end-to-end

1. **Cleanly port Owner-approved Tier Routing FE assets onto post-backend `develop`:**
   - Start from post-backend `develop` (after `261220-feat-tier-routing-single-source-backend` lands) and bring over ONLY the approved Tier Routing FE assets, `settings_test.go` Tier Routing layout guards, and `testdata/tier-routing-*` suites from `impl/develop/fe-tier-routing-single-source-and-harness-modal` (`231a8b95d9074b251c72ea66fdbf2fcc4ad9e734`):
     - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tier-matrix.js`
     - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers*.js` (8 changed files matching this glob plus the separately listed tier-matrix file = 9 changed JS files; the glob itself matches 10 files at the prototype tip, including unchanged badges and bundle-ops)
     - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers*.css` (3 changed files: bundle, graph, main; the glob also matches unchanged tokens CSS)
     - `agents-plugin-tool/internal/wsdashboard/settings_test.go` (Tier Routing CSS/viewport/column-budget guards only)
     - `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-*.cjs` (5 changed files: badges-ui.test, browser-helpers, model.test, ui-harness, ui.test; the glob matches 9 files at the prototype tip)
   - Verify `session-controls-live.ts` / `.test.ts`, `ai-docs/tickets/`, and backend `dashboard-settings-catalog.json` deprecation rows are untouched from post-backend `develop`.
2. **Retire prototype shims and wire authoritative `/api/config/tier-routing` DTO (`(6186)`, `(6181)`):** (pending 261220-feat-tier-routing-single-source-backend)
   - Remove the synthetic read-only `decision` preview node, `DECISION_SMALL_MODEL` hardcoded map, and hardcoded 6-role name list from `dashboard-settings-tiers-model.js` and `dashboard-settings-tiers-graph.js`.
   - Drive single-source role classification, circuit/person icon selection, single-target inspector controls, and resolved concrete model display directly from backend DTO fields `single_slot`, `nominal_tier`, and `single_route`.
   - Enable editable `decision` routing (persisting `nodes.decision["*"]` via `/api/config/set` / `/api/config/reset`, authoring only `*` for single-slot overrides while leaving legacy non-`*` selectors preserved by the backend).
   - Keep both preview-only keys in all 11 locale tables and add their exact documented compatibility exceptions to `internal/wsi18n/keys_test.go::TestEveryEnglishKeyIsUsed` per (6252). Apply legacy/missing-metadata rendering and unsupported-atomic-write behavior from (6251).
3. **Wire Harness Mode modal to atomic `POST /api/config/harness-tiers` (`(6183)`, `(6184)`):** (pending 261220-feat-tier-routing-single-source-backend)
   - Replace the up-to-four-call `/api/config/set` / `/api/config/reset` loop in `dashboard-settings-tiers.js` (and modal payload assembly in `dashboard-settings-tiers-bundle-modal.js`) with a single `POST /api/config/harness-tiers` payload carrying `scope`, `target`, `context`, `harness`, and all four slots (`small`, `medium`, `large`, `xlarge`) using `{ action: "set", ... }` or `{ action: "reset" }`.
   - Update UI state directly from the response's `slots.<size>.stored` and `slots.<size>.resolved` members (backend prerequisite Decision (6183)) for all four slots, surface backend validation/error messages cleanly on 400/403/409/500 without partial local mutation, and respect backend-authoritative built-in harness availability/identity.
   - Implement selected-layer four-action normalization and the awaited pending/error/retry/success lifecycle in (6253)-(6254), replacing flattened snapshot provenance and close-before-save paths.
   - For `werk` slots, omit `provider` when unchanged during model-only edits (rather than sending `""`) so backend preserves the inherited/selected provider per `(6184)`; send explicit `provider` only when changed or intentionally selected.
4. **Test helper cleanup, asset regeneration, and full verification:**
   - Update `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-browser-helpers.cjs:517-518` so `.pin[data-selector=xlarge]` explicitly targets multi-tier output pins and add dedicated singleton pin selector coverage (`data-pin-tier="single"`).
   - Expand `testdata/tier-routing-model.test.cjs`, `testdata/tier-routing-ui.test.cjs`, and `testdata/tier-routing-badges-ui.test.cjs` to test authoritative `single_slot`/`nominal_tier`/`single_route` DTO rendering, editable `decision` (`*`), atomic `POST /api/config/harness-tiers` request/response/error handling, Werk provider preservation on model-only edit, and the approved 4-tooth interlocking comb & 2-axis pan/auto-pan interactions. Include missing metadata/decision/atomic endpoint, unresolved single-route errors, untouched null/non-null stored slots, mixed reset/edit, deliberate empty provider, duplicate-submit prevention, pending dismissal, failed-save draft retention, retry after ambiguous transport failure, saved-but-refresh-failed reporting, and stale completion/legacy snapshot synchronization cases from (6251)-(6254).
   - Run frontend & package build/verification gates:
     - `node frontend/build.mjs --install` and `npm run --prefix frontend verify` (build entry: `agents-plugin-tool/frontend/build.mjs#L23-L32`) (from `agents-plugin-tool/`)
     - `python3 scripts/generate-package-assets.py` (confirm generated asset parity)
     - `go test -count=1 ./internal/frontendcontract/... ./internal/wsi18n/... ./internal/wsdashboard/...`
     - Targeted `-race` runs via `ws/exec.locked` on `./internal/wsdashboard/...`
     - Targeted Playwright/Chromium browser verification for Tier Routing settings (recording any omitted broad browser suites under `omitted:` per `frontend-authoring.md`) and visual capture side-by-side verification confirming parity with the Owner-approved `231a8b95d9` prototype.
