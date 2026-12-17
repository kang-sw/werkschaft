---
title: "티어 라우팅 '기본 제공값으로 되돌리기' 시 커스텀 번들 유지"
related:
  261216-feat-tier-routing-ui-rework: D7 and D8 define saved-pin retention and ordinary bundle fallback
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 64b37b24364b3788
completed: 2026-12-18
---

# Preserve Custom Bundles on Global Tier Routing Reset

## Background

In the Dashboard Settings Tier Routing editor, the global "Reset to packaged defaults" button (`data-tier-reset="global"`, `js.settings.tier_routing.reset_all`) currently clears the entire `agent.tier_routing` draft to `null` and saves via `POST /api/config/reset`. Because `agent.tier_routing` is a single structured key (`{nodes, bundles, bare}`) with no built-in bundles, clearing the whole key wipes every user-created custom bundle (and its badges via `SyncTierRoutingBadges`), and can also be refused by backend reference guards when a loaded project or `dashboard.companion_work_tier` still references a global bundle.

Users who want to revert tier routes and role/group overrides back to packaged defaults expect their hand-authored custom bundles (and badges) to remain intact.

## Decisions

- **(5790)=a (policy, confirmed 2026-12-17).** Global reset restores packaged routes by clearing built-in group and role overrides, user-defined nodes (`kind: "user"`) and any `bare` entries. Keep custom bundles from the current draft with associated bundle and tier badges. Apply (5793) to concrete pins.
  - **Rejected:** Keeping user-defined nodes would leave a customized route graph.
- **(5791)=ok (technical, confirmed 2026-12-17).** Keep the implementation T0 and frontend-only. Update the dashboard editor (`dashboard-settings-tiers*.js`), all 11 locale tables and frontend unit/browser tests. Retain the existing save, preview, revision, rename and badge protocols. Project reset continues unsetting the project override to inherit Global routing. Apply (5793) to Global save and button eligibility.
- **(5793)=a (policy, confirmed 2026-12-17, refines (5790) and (5791)).** Keep already-saved concrete pins alongside ordinary bundles. Remove only unsaved concrete pins that become unreferenced after clearing routes. A saved pin may be used by a project outside the editor's view.
  - When any bundle survives, including saved pins alone, save with `POST /api/config/set`. Use `POST /api/config/reset` only when none survive. Disable Global Reset if there are no nodes, bare overrides or unsaved pins, even with retained bundles or pending badge edits.
  - **Rejected:** Dropping every recognized pin could strand unopened projects and trigger loaded-project or Companion deletion guards.
- **(5811) [announced] Pin identity.** Use `WsTierPins.isPin(name, bundle)` for both eligibility and reset. Keep prefixed multi-slot fallback bundles and their badges as ordinary bundles per `261216-feat-tier-routing-ui-rework` D8 and `agents-plugin-tool/frontend/src/tier-pins.ts#L116-L125`.
- **(5812) [announced] Undo and Discard.** Undo restores the previous draft. Discard drops all unsaved edits in the scope and restores saved data, as required by `dock.undo_hint` and `dock.discard_hint` in `agents-plugin-tool/internal/wsi18n/tables/en.json` and implemented by `dashboard-settings-tiers.js#L129-L159`.
- **Compatibility Tier — T0 transparent:**
  - No config key, JSON schema, HTTP route, or MCP contract changes.
  - **Directional source check: v0.55.11 ↔ HEAD (6ddcfb007e), limited to this frontend reset change.** Both versions use the same routing fields and strict parser (agents-plugin-tool/internal/wsconfig/tier_routing.go#L85-L108, #L123-L140), scope reader (#L945-L967), HTTP mutation handler (agents-plugin-tool/internal/wsdashboard/config_routes.go#L428-L588), and set/reset dispatch (agents-plugin-tool/internal/wsconfigservice/mutation.go#L174-L197). The diff from v0.55.11 to HEAD is empty for config_routes.go, structured.go, mutation.go, tier_routing_scope.go, tier_routing_badges_write.go, tier_routing_badges.go, tier_routing_tier_badges.go, and companion_work_routing.go; tier_routing.go adds only a project executor-target deletion guard after line 1080, outside the global reset path.
  - **Old data → updated frontend/HEAD:** Existing routing and bundle/badge values load through the unchanged readers. The proposed reset produces only the already-supported {bundles} global value, or unsets the key when none survive; bare remains project-only. No new member is presented to the strict v0.55.11 parser.
  - **Updated frontend writes → v0.55.11 → reopen HEAD:** Both versions already accept /api/config/set with routing plus optional badges/tier_badges, store the supplied routing JSON, synchronize retained bundle badges, and validate optional complete badge replacements in one transaction (agents-plugin-tool/internal/wsconfig/tier_routing_badges_write.go#L50-L94; tier_routing_badges.go#L118-L142). Omitted badge payloads retain synchronized raw entries. Reset unsets routing and synchronizes badges (agents-plugin-tool/internal/wsconfig/structured.go#L273-L286). Reopening HEAD reads that same supported persisted subset without migration or recovery. A deliberate reset through the old UI can still delete custom bundles under its existing behavior; those explicitly deleted values have no recovery mechanism, and this T0 claim does not promise to undo an old UI reset.
  - **Reference guards remain effective in both versions:** Keeping a bundle avoids deletion refusal for that name only. Removing a referenced pin can still be refused (agents-plugin-tool/internal/wsdashboard/config_routes.go#L538-L565; agents-plugin-tool/internal/wsconfig/companion_work_routing.go#L13-L52). The T0 verdict adds no lockout, schema migration, or backend contract change.

## Constraints

- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):** No fixed sleeps (`page.waitForTimeout`, per-test timeout literals, or `node:test { timeout }`); use condition-based waits and inherited harness defaults.
- **Locale parity:** All 11 locale JSON tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) must stay key-complete and semantically aligned (keep `reset_project` / `.hint` / `.none` distinct and unchanged in semantics).
- **Backend stability:** Do not modify `/api/config/reset` semantics (`config_routes.go`, `wsconfigservice/mutation.go`, `wsconfig/structured.go`) or MCP `ws/config.tune` reset behavior.
- **Undo / discard / rename integrity:** Global reset remains an undoable staged draft action (no modal confirmation dialog). Undo restores the exact pre-reset draft, including pending edits, pins and badges. Discard restores the saved graph and badges and clears pending rename. Any in-flight bundle rename (`pendingRename`) stays consistent with surviving custom bundles (preserved when the renamed custom bundle survives global reset; cleared on project reset or when no custom bundles survive).

- **Verified scope boundary:** `bare` is project-only (`agents-plugin-tool/internal/wsconfig/tier_routing.go#L104-L109`). Cover defensive handling of an invalid Global draft with a synthetic fixture. Use valid saved data for persistence tests.
- **Verified guard boundary:** Keeping custom bundles prevents deletion refusals for those kept names only. Removing a referenced pin can still be refused by the loaded-project or Companion guard (agents-plugin-tool/internal/wsdashboard/config_routes.go#L538-L565; agents-plugin-tool/internal/wsconfig/companion_work_routing.go#L13-L52).

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261216-feat-tier-routing-ui-rework (2026-12-16, Decisions D7/D8): "Keep already-saved Global pins conservatively" / "If converted to multi-slot or renamed without the prefix, fall back transparently to an ordinary bundle" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-settings-tiers*.js, 11 locale tables, existing frontend tests |
| scope.surface | public-interface | Dashboard global reset button and persistence behavior |
| scope.new_public_symbol | no | No new API/export required; optional helper is internal |
| scope.new_type_contract | no | Existing routing schema and set/reset requests retained |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-ui.test.cjs; tier-routing-badges-ui.test.cjs; tier-routing.browser.cjs |
| complexity.reuse_points | confirmed | M.norm, TB.reconcile, save, undo, preview, WsTierPins.isPin and pruneDraftPins |
| complexity.side_effect_risk | moderate | Clears nodes and unsaved pins while preserving rename and badge state |
| risk.correctness | moderate | Saved pins protect references outside the loaded project |
| risk.fit | moderate | Existing Global and Project controls share a reset handler and history label |
| risk.test | moderate | Draft, badge, rename, scope, persistence, and 11-locale coverage |
| risk.security_or_contract | moderate | Existing reference guards and T0 persistence must remain intact |

## Phases

### Phase 1: Preserve custom bundles on global tier-routing reset

Implement custom-bundle-preserving global reset in the Tier Routing settings UI, update all 11 locale tables, and update/add frontend unit and browser tests.

#### Intended Behavior

1. **Stage a single undoable reset in `dashboard-settings-tiers.js`.**
   - Retire the unconditional whole-scope clear for Global. Keep the saving guard, clear inspector state, push the undo snapshot before mutation, clear selection and label the edit with `edit.reset_scope`.
   - Global starts from a detached copy of the current draft's bundles, without `nodes` or `bare`. Use the existing `WsTierPins.pruneDraftPins` on that copy against `s.saved` (`agents-plugin-tool/frontend/src/tier-pins.ts#L287-L301`). It uses (5811) and saved key membership. Keep current definitions and edits, including newly authored ordinary bundles. Do not restore previously deleted bundles or infer safety from displayed reference counts. Without the pin module, preserve ordinary bundle handling per `config-settings-ui.md`.
   - Set `s.cur` to `{ bundles: keptBundles }` or `null` when empty. Retain `s.pendingRename` only when its `to` key survives. Reconcile via `TB.reconcile(s)` against the new bundle map to keep valid badges and tier badges. These maps are keyed by bundle, with no separate node badges.
   - Project retains the existing whole-scope reset (`s.cur = null`, `s.pendingRename = null`) without touching Global badges or bundles.
   - Call `refresh()`. Dirty drafts preview the resulting routing value (including explicit `null`) via `POST /api/config/tier-routing/preview`. Render badges from local state. If reset returns to the saved state, reuse the base view and keep Save disabled.

2. **Preserve the existing `save()` dispatch and revision checks.**
   - For a dirty scope, `M.norm(s.cur) === null` uses `/api/config/reset` without `value`, `bundle_rename`, `badges` or `tier_badges`.
   - A non-null Global result uses `/api/config/set` with the retained bundles. For a pending rename keep `Ops.invertForSave` and `bundle_rename: { from, to }` so the server applies the rename once. The badge maps use final names.
   - Preserve `TB.saveBody` and `TB.saveTierBody` semantics. Omit each map whose contents match server synchronization to retain unknown fields. Send a complete reconciled map only for independent edits to it, including `{}` for an explicit clear. Retain existing refusal and stale-revision handling.

3. **Share eligibility between the button and the reset handler.**
   - Replace the Global non-null check with (5793). Count node keys (including empty user nodes), bare keys and recognized unsaved pins. A retained-only or empty draft shows the disabled `.none` tooltip. Ineligible clicks must leave the draft and undo history untouched. Keep existing read-only and saving guards.
   - Project keeps `M.norm(sc().cur) !== null`. Keep Save independent of reset eligibility. `dirty()` tracks normalized routing, pending rename and both badge maps. `M.diffCount` counts routing differences and the dock shows at least one change for badge-only edits (`dashboard-settings-tiers.js#L97-L100,L727`).

4. **Copy & i18n updates (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Update all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) for:
     - `js.settings.tier_routing.reset_all` (e.g., EN: `"Reset routes to defaults"`, KO: `"라우팅을 기본값으로 되돌리기"` — or equivalent concise label making clear custom bundles stay)
     - `js.settings.tier_routing.reset_all.hint` (explicitly noting packaged default routes are restored while custom bundles are preserved)
     - `js.settings.tier_routing.reset_all.none` (explicitly noting routes already use packaged defaults)
     - `js.settings.tier_routing.edit.reset_scope` (shared history label accurate for both scopes, e.g. `Reset route overrides`)
   - Keep `reset_project`, `reset_project.hint`, and `reset_project.none` semantics intact.

#### Deferred Scope

- No separate "Delete all custom bundles" bulk action button (users can still delete individual custom bundles from the bundle list).
- No changes to MCP `ws/config.tune` reset or `/api/config/reset` server-side contract.

#### Verification Boundary

1. **DOM tests under `agents-plugin-tool/internal/wsdashboard/testdata/`.** Replace obsolete whole-Global-reset assertions in `tier-routing-ui.test.cjs` (pending rename, pin cleanup) and `tier-routing-badges-ui.test.cjs` (deletion, reset and undo snapshots). Retain coverage of individual bundle deletion.
   - From saved routes, remove built-in overrides, user nodes and unsaved pins. With no survivors verify null preview and reset request omissions. Separately exercise synthetic Global `bare` and unsaved-pin-only eligibility. Reset returning to the saved state needs no write.
   - Mix ordinary bundles, saved pins and unsaved pins with overrides. Verify exact retained definitions, dirty preview, set payload, reload and disabled Reset. Cover saved pins alone surviving route removal, including a pin with no visible references. Keep prefixed multi-slot fallback bundles and their badges. Verify retained-only and empty drafts have disabled no-op Reset.
   - Test staged bundle additions, edits, deletion and rename. Verify the surviving rename's inverted payload, final name after reload and absence of rename when the target is gone. From unsaved edits, check (5812) including pin, rename and badge snapshots. Check Project reset and undo still preserve Global state.
   - Check local badge rendering after preview, omission and raw-field retention for synchronized maps, independent dirty map replacements, pruning for removed bundles, and omission on reset. Verify badge-only edits enable Save with Reset disabled.
2. **Playwright (`tier-routing.browser.cjs`).** Check Global eligibility transitions, preview, undo, save and persisted bundles after reload. Check Project inheritance remains unchanged.
3. **Build and checks.** Build with `node build.mjs --install` in `agents-plugin-tool/frontend`, run `npm run verify` there and check `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` from the repository root. From `agents-plugin-tool`, run `go test ./internal/wsi18n/... ./internal/wsdashboard/... ./internal/frontendcontract/...` and target `go test -tags browser -run '^TestTierRoutingUIBrowser$' ./internal/wsdashboard` with built assets and Playwright. Verify all 11 translations and both scope labels against a build including the embedded locale tables.

### Result (ead4febb38) - 2026-12-17

- Global reset in dashboard-settings-tiers.js now stages a single undoable reset that clears nodes, bare entries and unsaved concrete pins while retaining current-draft ordinary bundles, saved pins and prefixed multi-slot fallback bundles. Eligibility and reset share WsTierPins.isPin saved-membership checks; retained-only/empty drafts disable Reset with the .none tooltip; surviving bundles save through /api/config/set with inverted pendingRename/bundle_rename, zero survivors through /api/config/reset with no payload maps; badges reconcile locally and synchronized maps stay omitted.
- All 11 locale tables updated for reset_all, .hint, .none, and edit.reset_scope; reset_project semantics unchanged. Frontend DOM/browser tests expanded for eligibility, null preview/reset omissions, saved/unsaved pins, fallback bundles, staged add/edit/delete/rename, undo/discard, badges and project inheritance.
- Verification passed: node build.mjs --install && npm run verify (0 warnings); go test ./internal/wsi18n/...; go test ./internal/frontendcontract/...; focused wsdashboard tier-routing/settings suite; TestTierRoutingUIBrowser (76.062s); python3 agents-plugin-tool/scripts/generate-package-assets.py --check; git diff --check. Note: unfiltered full go test ./internal/wsdashboard/... hit the 10m package timeout with unrelated failures outside the changed surface.
- Lead independent review (pre_review: full): R1 findings 190c1e8c-01-findings.md verdict fix with 1 Important (R1-WAIT, fixed in dd9ec190781f by replacing fixed waits with dirtyOn().waitFor({ state: 'detached' })) and 3 lead-accepted deferred Minors (R1-FALLBACK, R1-TITLE, R1-COPY); R2 targeted re-review cec75760-01-findings.md returned clear (open findings: none) over 21d9c771137e61abd1bf3e480905407b7a1da532..dd9ec190781f536bc8d2868f5fc4b45c9f9a32c3.
- Commits: ead4febb38603bf4fc86371a825384aebe938413 (implementation + tests + 11 locales), dd9ec190781f536bc8d2868f5fc4b45c9f9a32c3 (R1-WAIT repair).
