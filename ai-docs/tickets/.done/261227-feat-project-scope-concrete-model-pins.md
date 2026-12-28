---
title: 프로젝트 스코프 티어 라우팅 구체 모델 핀(ws-pin-*) 직접 편집 허용
related:
  261216-feat-tier-routing-ui-rework: supersedes D5 Global-only concrete-model authoring deferral for Project scope
  261130-feat-ws-tier-routing-multi-tier-bundles: supersedes Global-only bundle writes for single-slot ws-pin-* only; preserves named and multi-slot Global ownership
  261209-feat-tier-routing-custom-bundle-badges: preserves Global slug-keyed badge ownership
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: bf69d3c4c0d2b722
sage-review-completeness-reviewed: bf69d3c4c0d2b722
promoted: 2026-12-27
completed: 2026-12-28
---

# Allow Project-Scope Concrete Model Pin (ws-pin-*) Authoring in Tier Routing

## Background

Per-pointer concrete model selection (`구체 모델`) in the Tier Routing inspector was introduced in `261216-feat-tier-routing-ui-rework` (D4/D5, Owner decisions `(5022)=a` and `(5023)=a`) by storing each pin as a hidden single-slot bundle (`ws-pin-<id>`) inside `agent.tier_routing.bundles`, avoiding any schema or resolver wire change.

Because `wsconfig/structured.go` (`261130-feat-ws-tier-routing-multi-tier-bundles`) rejects adding or modifying any bundle in Project scope, `261216` D5 deferred Project-local `ws-pin-*` authoring and disabled Concrete mode in Project scope with a hint pointing to Global scope. In practice, once a Project saves its own `agent.tier_routing` override, Project routes replace Global routes wholesale (only Global bundle definitions overlay) and `ws-pin-*` bundles are excluded from Tier pickers (`visibleBundles`), leaving overridden Projects unable to configure per-pointer concrete models even by following the Global-scope hint.

Meanwhile, runtime resolvers (`wsconfig/tier_routing_resolve.go`) in `v0.55.9`, `v0.56.2`, and `v0.57.0-canary.3` already read and resolve Project-scope `bundles` (overlaying Project bundles over Global). Under Owner decisions `(9874)=a` and `(9875)`–`(9879)`, this ticket enables Project-scope direct authoring and editing of Project-local single-slot `ws-pin-*` concrete-model pins for `0.57.1` on `develop`, while keeping named and multi-slot bundles Global-only.

## Decisions

- **D1 — Enable Project-local single-slot `ws-pin-*` concrete-model authoring (`(9874)=a`):** Allow Project scope to author, edit, and remove Project-local single-slot `ws-pin-*` concrete-model pin bundles across the Tier Routing inspector and backend write paths, targeting `0.57.1` on `develop` (`release/0.57.0` untouched). Supersedes the Project-local `ws-pin-*` deferral in `261216-feat-tier-routing-ui-rework` D5 (`(5023)=a`).
  - *Rejected:* Keeping Project scope Global-only without code changes (`(9874)=b`); keeping Global-only with hint/visibility tweaks only (`(9874)=c`); opening all Project named/multi-slot bundles (reopens cross-repo shadowing/duplication and Project bundle-editor/badge UX); introducing a new inline concrete-model pointer schema (T3 breaking change requiring a minor version bump).

- **D2 — Prune saved, unreferenced Project-local `ws-pin-*` pins in UI (`(9875)=a`):** Because every reference to a Project-local `ws-pin-*` lives within that single Project's `agent.tier_routing` value, prune saved Project-local `ws-pin-*` pins in the UI once their Project reference count drops to 0. Never prune non-pin or legacy Project bundles, and keep Global D7 (`(5036)=a`) retention of saved unreferenced Global pins unchanged.
  - *Rejected:* Matching Global D7 to retain saved unreferenced Project pins and pruning only unsaved draft Project pins (`(9875)=b`).

- **D3 — Strip identical Global bundles on Global -> Project transfer/import (`(9876)=a`):** When importing a Global-exported `agent.tier_routing` payload into Project scope (`wsconfigservice/transfer.go`), strip bundle entries that are identical to current Global bundles while preserving route pointer references (which resolve via Global overlay). Continue refusing differing bundles or new non-pin Project bundles.
  - *Rejected:* Continuing to refuse any Global -> Project import payload carrying bundle blocks that collide with Global or are non-pin (`(9876)=b`).

- **D4 — Backend write invariants and non-legacy Go projection (`(9877)=ok`):** Introduce a shared Go pin predicate (`^ws-pin-[a-z0-9]+(?:-[a-z0-9]+)*$` with `Slots == nil` and valid single-slot fields normalized via `normalizeTierSlot`) used across `wsconfig/structured.go`, `wsconfigservice/transfer.go`, and `mcp/dashboard_tier_routing.go`:
  1. Refuse any new or changed Project `ws-pin-*` bundle whose name already exists in fresh Global bundles (fail closed if Global is unreadable), while continuing to accept unchanged stored bundles of any shape/name and allowing deletion. (*Rejected:* allowing silent Project shadowing of Global bundles.)
  2. Do not require a new or changed Project `ws-pin-*` bundle to be referenced by a pointer on backend write; orphan cleanup stays in UI pruning (D2). (*Rejected:* rejecting unreferenced backend writes, which would break staged `config.tune` edits.)
  3. Exempt valid Project-local `ws-pin-*` bundles from `transfer.go`'s Global-bundle existence check for Project-referenced bundles while retaining that check for non-pin bundles.
  4. Set `LegacyProject = false` in Go (`dashboard_tier_routing.go`) for valid single-slot Project pins so only genuine legacy non-pin/multi-slot Project bundles remain in the "Legacy Project Bundles" card. (*Rejected:* relaxing TS `isPin` to accept `legacy_project: true`.)

- **D5 — Scope-aware frontend copy-on-write inspector and dead Global-only UI removal (`(9878)=ok`):** Make `concreteRows` and pin pruning scope-aware in `dashboard-settings-tiers-inspector-helpers.js`, `dashboard-settings-tiers-state.js`, and `frontend/src/tier-pins.ts`: union Global + Project bundle names in `taken`; copy-on-write inherited Global pins and multi-ref Project pins into new Project-local `ws-pin-*` pins without mutating Global; omit the "Saved in Global" hint for Project-local pins; prune draft and saved unreferenced Project pins per D2. Remove the now-dead `js.settings.tier_routing.insp.concrete.global_only` key across all 11 locale tables (`wsi18n/tables/*.json`), `SCOPE_HINT_ID`, `aria-describedby`, `.tr-cx-scope`, and the concrete-mode "open Global" button (keeping Concrete disabled only when `!host.editable` or `WsTierPins`/`buildSlotControls` are absent, and keeping the named-bundle matrix "Edit in Global" link), and reword `js.settings.transfer.project_bundle` across all 11 locales.
  - *Rejected:* Leaving dead Global-only concrete hint UI, CSS, and i18n keys behind.

- **D6 — Scope boundaries, prior-contract preservation, and Compatibility Tier T1 (`(9879)=ok`):**
  - Applies exclusively to `project` scope (the only non-global writable Tier Routing scope; `repo`/`session` remain unsupported, `builtin` read-only, onboarding global-only). Named bundle editor, bundle matrix, and Global slug badges remain Global-only.
  - `ws-pin-*` bundles remain hidden from Tier/bundle pickers (`visibleBundles`/`isPinToken`) in both scopes; `'Reset to global'` drops Project pins along with the Project layer (draft Undo covers recovery); Global writes do not retroactively enforce pin shape on `ws-pin-*` names (`261216` D8 `(5037)=a`).
  - Cross-version Compatibility Tier: **Tier T1 (display-degraded)** against the latest release baseline (`v0.56.2` / `v0.57.0`), patch-eligible for `0.57.1` on `develop` (`release/0.57.0` untouched). Older binaries resolve/execute Project pins normally, preserve unchanged saves, reject edits without data loss, and show them as read-only legacy project bundles in old UI. Requires empirical T1 compatibility verification (baseline guard/overlay and fixture round-trip, not source-only inference) plus updates to `ai-docs/manuals/config-settings-ui.md` and `ai-docs/manuals/release-compatibility.md`.

- **(9881) [technical, auto-confirmed from autonomous Sage findings] — D3 normalization and retention order:** Compare same-name bundles as normalized `TierBundle` values from `ParseTierRouting` using `reflect.DeepEqual`, rather than raw JSON bytes, so equivalent formatting and optional empty fields do not change import behavior. For a Project destination, first retain a bundle identical to that destination's stored Project bundle, then strip remaining entries identical to fresh Global, then enforce D4 pin and non-pin rules. Compare content independently of the export record's source scope. A shared preparation helper returns the stripped payload to preview and apply, omitting an empty `bundles` member; apply recomputes it using Global read under the existing Global lock. This retains D4's unchanged Project/legacy bundles before D3 normalization.
  - *Rejected:* Raw-byte equality; stripping before unchanged Project retention; using the preview's Global snapshot during apply; changing only validation while persisting the original payload.
- **(9882) [technical, auto-confirmed from autonomous design finding] — Reconcile S3 with D4.1:** Edit a Project pin in place only if it belongs to that Project, has one Project reference, and its name is absent from Global. Otherwise copy-on-write to a fresh name from the union of Global and Project names; D2 prunes the former Project pin after its Project reference count reaches zero. This covers a Project export imported into Global without weakening D4.1.
  - *Rejected:* In-place editing solely from Project reference count, which fails the confirmed Global-name collision guard.

## Constraints

- **Release cutline:** `0.57.1` on `develop` only; never modify `release/0.57.0`.
- **Compatibility boundary:** Cross-version surface (`agent.tier_routing.bundles` in Project scope) must stay within **Tier T1 (display-degraded)** against the release baseline (`v0.56.2`, same guard in `v0.57.0-canary.3`), with zero schema or resolver wire changes (`261216` D4).
- **Preserved prior contracts:**
  - `261216-feat-tier-routing-ui-rework` D4 (ordinary single-slot bundles), D7 `(5036)=a` (retain saved Global pins), D8 `(5037)=a` (prefix + single-slot recognition; never drop hand-made data).
  - `261130-feat-ws-tier-routing-multi-tier-bundles` (Global-only ownership of named/multi-slot bundles; unchanged legacy Project bundles remain readable and removable).
  - `261209-feat-tier-routing-custom-bundle-badges` (badges remain Global slug-keyed; Project pins use the default harness badge).
  - D1 also narrows `261130-feat-ws-tier-routing-multi-tier-bundles` Global-only writes for single-slot `ws-pin-*` only, for per-Project concrete models; named/multi-slot ownership and unchanged legacy retention remain intact.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Audit checks grounded on 2026-12-27; implementation verification remains required:**
  - **Preview/apply parity:** Both paths call `checkTransferRouting` (`agents-plugin-tool/internal/wsconfigservice/transfer.go#L519-L529`, `#L658-L680`); apply runs under `UpdateStoredConfigIf`. Today the check returns only an error and rejects every new/changed Project bundle plus referenced Project bundles absent from Global (`#L389-L441`). No D3 stripping exists: apply persists `r.Value` (`#L741-L745`). D3 therefore requires the stripped payload, not only a passing check, to reach the stored mutation in both paths.
  - **Companion/rename scope:** `agents-plugin-tool/internal/wsconfig/companion_work_routing.go#L9-L53` contains `GuardCompanionWorkRouting`, a Global-only Companion preset guard with an optional rename, not a general bundle-rename helper. Its callers are Global-gated (`wsconfig/structured.go#L290-L300`, `wsconfig/tier_routing_badges_write.go#L89`, `wsconfig/transfer.go#L102-L103`, `wsconfigservice/mutation.go#L241-L245`, all beneath `agents-plugin-tool/internal/`). The actual `RenameGlobalTierBundle` is in `wsconfig/tier_routing_scope.go#L98-L114`; non-Global rename requests are refused in `wsconfigservice/mutation.go#L173-L176`. Preserve these Global companion/named-bundle contracts under D6.
  - **Full-value Project writes:** `config.tune` parses and re-marshals the whole value before `SetStructuredIf` (`agents-plugin-tool/internal/mcp/config_structured.go#L173-L193`); its Project precondition is `CheckProjectTierRoutingWrite` (`mcp/config_tier_routing.go#L138-L154`). Today `wsconfig/structured.go#L196-L203` rejects every new/changed Project bundle, including valid single-slot `ws-pin-*`, while retaining unchanged bundles and allowing deletion. Accepting valid new/changed Project pins is the D1/D4 implementation target. Existing tests: `mcp/config_tier_routing_project_test.go#L218-L251`, `mcp/config_transfer_integration_test.go#L108-L135` (paths beneath `agents-plugin-tool/internal/`).
- **Current frontend/projection facts:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-state.js#L240-L257` copies inherited Global routes without bundles and prunes only Global drafts. `frontend/src/tier-pins.ts#L267-L300` already implements collision-checked copy-on-write but retains saved pins. `internal/wsdashboard/assets/dashboard-settings-tiers-inspector-helpers.js#L390-L394` counts/labels saved and shared pins using Global state; `frontend/src/tier-pins.ts#L256-L258` reads Global references first. D5 scope-awareness includes these existing hint/reference inputs. All stored Project bundles currently project as `legacy_project: true` (`internal/mcp/dashboard_tier_routing.go#L563-L573`); the browser double also constructs that flag itself (`internal/wsdashboard/testdata/tier-routing-ui-harness.cjs#L400`, `#L533-L535`). Paths in this bullet are beneath `agents-plugin-tool/`.
- **Historical source evidence and empirical boundary:** `v0.55.9:agents-plugin-tool/internal/wsconfig/tier_routing.go#L1045-L1056`, `v0.56.2:agents-plugin-tool/internal/wsconfig/tier_routing_resolve.go#L498-L509`, and `v0.57.0-canary.3:agents-plugin-tool/internal/wsconfig/tier_routing_resolve.go#L634-L645` overlay Project bundles on Global. Their Project guards reject new/changed bundles (`structured.go#L197`, `#L199`, `#L199`, respectively). This grounding inspected source only; D6's empirical compatibility checks remain implementation acceptance work. Local tags contain `v0.57.0-canary.3`, not final `v0.57.0`. Run the empirical baseline against `v0.56.2`; record canary checks separately, and also verify final `v0.57.0` if tagged before `0.57.1` ships. A canary check is not final-tag empirical evidence.
- **Verification paths/commands:** Run `node frontend/build.mjs` from `agents-plugin-tool/`; generated output under `internal/wsdashboard/assets/generated/` is ignored (repository-root `.gitignore#L30`). Existing tests are `frontend/src/tier-pins.test.ts`, `frontend/src/lib/settings-transfer-model.test.ts`, and `internal/wsdashboard/testdata/tier-routing-scope-ui.test.cjs#L120-L165`. There are 11 JSON locale tables under `internal/wsi18n/tables/`, each with the two D5 translation keys. Paths in this bullet are beneath `agents-plugin-tool/`.

## Prior Decisions

- 261216-feat-tier-routing-ui-rework (2026-12-16, Decisions): "Storage: each concrete pin is an ordinary single-slot Global bundle in the existing `agent.tier_routing.bundles`" — bearing: constrains
- 1eebe6ace345 (2026-12-16, commit): "Concrete pins are ordinary single-slot Global bundles named ws-pin-<id>; recognition is prefix plus shape, so renamed or multi-slot ones fall back to ordinary bundles." — bearing: constrains
- 0a6a7f998f43 (2026-11-30, commit): "Project routes replace Global routes. Legacy Project bundles and Project nodes shadow Global bundle names." — bearing: constrains
- 161e99bb3817 (2026-12-24, commit): "ResolveDynamicIn validates target/size and calls resolveDynamic with runtime=true, so the dashboard preview and runtime share one hit rule and hop shape" — bearing: supports
- f5064c3d7154 (2026-12-26, commit): "Conversion moved verbatim from mcp.tierRolesFromDeclarations to wsagent.TierRolesFromPlaybooks/TierRoleFromPlaybook; no new import edges (9101)." — bearing: supports

The Global-only pin deferral in predecessor D5 is explicitly superseded by D1. D2 changes Project cleanup only; predecessor D7/D8 remain preserved as recorded above.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 edits wsconfig/structured.go, wsconfigservice/transfer.go, mcp/dashboard_tier_routing.go, frontend/src/tier-pins.ts, dashboard assets, 11 locale tables, and two manuals beneath agents-plugin-tool/ and ai-docs/manuals/ |
| scope.surface | cross-module | Project config authoring via config.tune and /api/config/set, transfer/import, Go view projection, and frontend scope handling; agents-plugin-tool/internal/mcp/config_structured.go#L173-L193 |
| scope.new_public_symbol | yes | Phase 1 shared Go pin predicate in wsconfig must be callable by wsconfigservice and mcp; final exported name is unspecified |
| scope.new_type_contract | no | D4/D6 reuse TierBundle and single-slot normalization without schema or resolver wire changes; agents-plugin-tool/internal/wsconfig/tier_routing.go#L61-L100 |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/tier-pins.test.ts; frontend/src/lib/settings-transfer-model.test.ts; internal/mcp/config_tier_routing_project_test.go#L218-L251; internal/wsdashboard/testdata/tier-routing-scope-ui.test.cjs#L120-L165 |
| complexity.reuse_points | confirmed | agents-plugin-tool/frontend/src/tier-pins.ts#L267-L300 writePin/pruneDraftPins; internal/wsconfig/tier_routing.go#L187-L192 normalizeTierSlot; internal/wsconfigservice/transfer.go#L523 and #L673 shared check |
| complexity.side_effect_risk | high | D2 deletes saved unreferenced Project pins; D3 rewrites imported bundle payloads; D5 preserves Global data during Project copy-on-write; internal/wsdashboard/assets/dashboard-settings-tiers-state.js#L240-L257 beneath agents-plugin-tool/ |
| risk.correctness | high | D4 requires fresh Global collision checks under Project writer locks, unchanged legacy preservation, and preview/apply payload parity; agents-plugin-tool/internal/wsconfig/structured.go#L175-L218 |
| risk.fit | moderate | Existing Global-only inspector/reference hints and Global-gated rename/Companion guards cross the Project authoring change; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-inspector-helpers.js#L390-L394 |
| risk.test | high | Existing tests assert Project refusal; S1-S4 plus empirical baseline fixture execution, refusal atomicity, rendering, and round-trip are required by D6 |
| risk.security_or_contract | high | Persisted Project routing policy changes while named/multi-slot bundles stay Global-only and unreadable Global must fail closed; D4/D6; agents-plugin-tool/internal/wsconfigservice/transfer.go#L419-L441 |

## Phases

### Phase 1: Project-Scope Concrete Model Pin Authoring, Backend Guards, Transfer, Docs, and T1 Verification

Deliver end-to-end Project-scope concrete-model pin (`ws-pin-*`) authoring per D1–D6:

1. **Shared Go pin predicate, backend write guard, transfer, and view projection (D1, D3, D4, D6):**
   - Add a shared Go helper in `wsconfig` matching `^ws-pin-[a-z0-9]+(?:-[a-z0-9]+)*$` with `Slots == nil` and valid single-slot fields normalized via `normalizeTierSlot`.
   - Update `wsconfig/structured.go` Project-scope bundle write validation: allow new/changed Project bundles satisfying the pin predicate whose names are absent from fresh Global bundles (fail closed if Global is unreadable); preserve unchanged stored bundles of any shape/name and allow removal; do not require new Project pins to be referenced on write; do not retroactively enforce pin shape on Global writes.
   - Update `wsconfigservice/transfer.go` (both preview/check and apply paths): apply the same Project-pin predicate; exempt valid Project-local pins from the Global-bundle existence check for Project-referenced bundles while retaining it for non-pin bundles; on Project-destination import, use the shared prepared payload and normalized comparison/retention order in (9881), stripping same-name entries identical to current Global while preserving route references (D3) and continuing to refuse differing collisions or new non-pin bundles. Recompute under the apply lock and persist the prepared value; treat Global read and parse failures as unreadable for the new/changed pin checks while retaining D4 unchanged/removal behavior.
   - Update `mcp/dashboard_tier_routing.go` so valid single-slot Project pins set `LegacyProject = false` while real legacy non-pin/multi-slot Project bundles keep `LegacyProject = true`, and Project bundles never leak into Global views. Keep the existing Project-membership branch (`legacyProject` local variable) and change only the flag passed to `makeBundle`; otherwise a pin is looked up in Global and lost from the Project view.
   - Keep `config.tune` (`mcp/config_tier_routing.go`) and `/api/config/set` aligned through the structured writer, and preserve the audited Global-only Companion guard in `wsconfig/companion_work_routing.go` and the Global rename callers documented in Constraints.

2. **Frontend inspector, copy-on-write, pruning, i18n, and assets (D1, D2, D5, D6):**
   - Enable Concrete mode authoring in Project scope (`dashboard-settings-tiers-inspector-helpers.js`, `dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers-state.js`, `frontend/src/tier-pins.ts`), supporting:
     - **S1 (inheriting Project -> Concrete):** forks Global routes into Project and writes a new Project-local `ws-pin-*` without mutating Global.
     - **S2 (overridden Project editing an inherited Global pin):** copy-on-write to a new Project-local `ws-pin-*` (taking `taken` names across Global + Project) without mutating Global.
     - **S3 (overridden Project re-editing or unassigning a Project-local pin):** updates in place only when Project-owned, single-ref within Project, and absent by name from Global; copies on multi-ref or Global-name collision per (9882), and prunes both draft and saved Project-local `ws-pin-*` pins once Project refs reach 0 (D2), never pruning non-pin/legacy bundles or altering Global D7 retention.
     - **S4 (Global editor with Project loaded):** Project-local pins never leak into Global view or mutate Global pins.
   - Make `concreteRows` scope-aware (omit "Saved in Global" hint for Project-local pins); keep `ws-pin-*` hidden from Tier/bundle pickers (`visibleBundles`/`isPinToken`) and keep named bundle editor, bundle matrix, and Global slug badges Global-only; keep `'Reset to global'` dropping Project pins with the Project layer (draft Undo covers recovery).
   - Remove dead `js.settings.tier_routing.insp.concrete.global_only` from all 11 locale tables (`wsi18n/tables/*.json`), `SCOPE_HINT_ID`, `aria-describedby`, `.tr-cx-scope`, and the concrete-mode "open Global" button (keeping Concrete disabled only when `!host.editable` or `WsTierPins`/`buildSlotControls` are absent, and preserving named-bundle matrix "Edit in Global"); reword `js.settings.transfer.project_bundle` across all 11 locales. Rebuild frontend bundles via `node frontend/build.mjs`.

3. **Documentation & verification boundary (D6):**
   - Update `ai-docs/manuals/config-settings-ui.md`, `ai-docs/manuals/release-compatibility.md` (new T1 row), code comments (`wsconfig/tier_routing.go`, `frontend/src/tier-pins.ts`), and shipped MCP tool text (`mcp/config_tier_routing.go` per `shipped-surface-boundary.md`).
   - Verification must pass:
     - Go unit/integration tests across `internal/wsconfig`, `internal/wsconfigservice`, `internal/mcp`, `internal/wsdashboard`, `internal/wsagent`, and `internal/wsi18n` (updating existing project-scope tier-routing & transfer tests for pin vs non-pin semantics).
     - Frontend build (`node frontend/build.mjs`), TS tests (`tier-pins.test.ts`, `settings-transfer-model.test.ts`), and `internal/wsdashboard/testdata/tier-routing-*.test.cjs` (rewriting `tier-routing-scope-ui.test.cjs` to cover S1–S4, D2 pruning, non-pin legacy preservation, and the S3 single-ref name-collision case after Project -> Global import). Transfer tests cover normalized-equal payloads from either export scope, unchanged Project shadows retained before stripping, differing collisions refused, preview/apply prepared-payload parity, fresh Global rechecks, and removal of an empty `bundles` member.
     - Empirical **Tier T1** compatibility tests verifying baseline (`v0.56.2`, plus final `v0.57.0` if tagged before `0.57.1` ships; canary evidence recorded separately) resolver execution, unchanged-save preservation, edit refusal with file unchanged, read-only legacy view rendering without error, and new-binary round-trip on a fixture Project config containing a `ws-pin-*` bundle.

### Result (bc5db26d27) - 2026-12-28

Implemented D1–D6 for `0.57.1` on `develop` under the Owner handoff
(9874)–(9880) recorded in `25c55c8403` and Sage refinements (9881) and
(9882). The inspector, `config.tune` and `/api/config/set` support
Project-local single-slot pins. The writer checks fresh Global names under
lock. Import preview and apply retain unchanged Project entries first,
strip normalized matches to Global, and validate the rest. Apply repeats
the checks under lock. Named and multi-slot authoring stays in Global.

Project edits copy inherited, shared or colliding pins and prune unreferenced
local pins. Global keeps saved pins. The matrix still identifies shadowed
Global bundles. Updated both manuals and all 11 locale tables, including
`js.settings.transfer.project_bundle`. Full independent review covered
`8087396f1f..ea5618edec` and the repair `ea5618edec..bc5db26d27`.
The repair preserves inherited routes when editing before a Reset, Undo or
clear preview arrives, including after preview failure. All four reviewers
recorded clean receipts at `bc5db26d27`. No Critical or Important items remain.

**Compatibility.** T1, Row 133, next row 134. No schema or resolver changes.
Verified both `c3180e88ec` and the repaired `bc5db26d27` against source built
from `v0.56.2` (`c2be2aeadc`) and final `v0.57.0` (`a485216eb4`), using a
separate fixture for each tag. Both old versions resolved the Project pin
and Global bundle for four sizes and two callers, preserved an unchanged
save byte for byte, refused edits and additions without changing the file,
and kept the pin through an unrelated edit. Each tag's Node VM UI rendered
the old Go view as read-only legacy. The new build reopened the old save,
edited and resolved the pin, and showed Concrete active. Global stayed
byte-identical. Checked the `v0.57.0-canary.3` revision separately. It has
the same commit as the final tag.

**Local verification.** All checks passed with zero warnings.

- Targeted Go race tests passed in `wsconfig` and `wsconfigservice` (101
  combined), `wsagent` (9), `mcp` (59), `wsdashboard` (24) and `wsi18n`
  (24). Full `wsi18n` passed 42 tests and the settings and manifest checks
  passed 31. Both `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`
  passed without baseline changes.
- `node frontend/build.mjs --install` produced 106 bundles. Frontend
  `verify` passed both typechecks, 8,576 TS and Node tests,
  `TestFrontendSourceContract` and `TestJSTestwaitRatchet`. The three
  excluded composer cases passed separately in headless Chromium. All
  three Go browser tests for tier routing, scope and badges passed,
  including Project save, reload and reset.
- Package asset generation `--check`, `go vet` across all six packages,
  `gofmt -l` on changed Go files, `git diff --check` and ticket verification
  passed.
