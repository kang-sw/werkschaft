---
title: 홈 Page 0 모드 선택기 · Vanilla 튜토리얼 허브 · 설정 스코프 및 티어 라우팅 필터 UI
parent: 261218-epic-workflow-mode-vanilla-and-registry
blocked-by:
  - 261218-feat-workflow-mode-registry-and-scoped-config
  - 261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker
  - 261218-feat-session-launch-mode-pin-and-forced-rotation-banner
related:
  261203-feat-home-tutorial-hub-and-compaction-ux: context - extends WsSettingsTierRouting shared single source and 7-chapter Tutorial Hub
  261210-chore-hide-deprecated-implementer-playbook-from-discovery: context - tier-routing UI honors hidden stems and graceful degradation
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: accecef4cab6d280
sage-review-design-reviewed: accecef4cab6d280
completed: 2026-12-23
---

# Home Page 0 Mode Selector, Vanilla Tutorial Hub, Non-Git Fallback Badge, Settings `workflow.mode` UI, and Tier Routing Mode Filter Chips

## Background

With Child 1 providing the 7-slot mode registry, 4-tier scoped `workflow.mode`, and plain-folder auto-fallback (pending 261218-feat-workflow-mode-registry-and-scoped-config), and Child 3 exposing additive `modes` metadata on `dashboardTierNode` (pending 261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker), users need a clear, welcoming UI to choose and understand their active workflow mode — especially non-SW teams installing Werkschaft for the first time on Windows PCs.

An interactive mockup covering Home Page 0, big-card global mode selection, adapted Tutorial Hub, non-git fallback badge, and 4-tier scope controls has been approved by the user at `ai-docs/assets/mockups/261217/workflow-mode-page0/index.html` (with sibling `styles.css`, `app.js`, `mock-api.js`). This ticket implements those surfaces in the live Werkschaft dashboard plus mode filter chips in the shared Tier Routing editor (`WsSettingsTierRouting`).

## Decisions

- **(5540, 5542, 5544, 5554) Home Page 0 global big-card mode selector (approved mockup):**
  - Visual & UX reference: `ai-docs/assets/mockups/261217/workflow-mode-page0/index.html` (sibling `styles.css`, `app.js`, `mock-api.js`).
  - Per epic decision (5554), Child 5 is blocked by Child 4 so live mode-change UI controls (Page 0 and Settings `workflow.mode`) are exposed only once session launch-mode pinning and the forced-rotation apply banner are live.
  - First-run entry rule: read Child 1's dedicated `global_workflow_mode` snapshot (distinct from any workspace plain-folder fallback!) (pending 261218-feat-workflow-mode-registry-and-scoped-config). When `dashboard.onboarding_completed == false` AND `global_workflow_mode.source_scope == "builtin"`, Home (`data-mode="index"`) opens on Page 0 first, displaying big visual mode cards generated from the same top-level snapshot `modes` list (per (5559)) (`vanilla` — General / Design / Non-SW; `wsflow` — Software Engineering) with clear feature summaries and one-click selection.
  - Selecting a card persists `workflow.mode` at `global` scope via `/api/config/set` (pending 261218-feat-workflow-mode-registry-and-scoped-config) and immediately transitions into the mode-adapted Tutorial Hub.
  - Existing users (`dashboard.onboarding_completed == true`, or `global_workflow_mode.source_scope == "global"`) (pending 261218-feat-workflow-mode-registry-and-scoped-config) stay on their normal Home / Tutorial Hub with zero interruption; a persistent "Switch Workflow Mode" / Page 0 return action inside the Tutorial Hub header allows any user to reopen Page 0 anytime.
  - LAN read-only viewers continue keeping the plain Home view (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.js#L9-L10`).
- **(5545) Vanilla Tutorial Hub adaptation:**
  - Per (5559): read the per-mode UI metadata from the dashboard config snapshot's top-level `modes` list (5557, derived from ModeSpec by Child 1) — select the entry matching `workspace_workflow_mode.effective_mode` and use its `hidden_tutorial_chapters` and `non_sw_onboarding_copy` fields; prefer this shared registry projection over extra independently resolved snapshot flags or client hardcoding (pending 261218-feat-workflow-mode-registry-and-scoped-config).
  - In `vanilla`:
    - Hide SW-only Advanced chapters: **Worktree Management** (chapter id `worktree`) and **Review & Quality Gates** (chapter id `review-gates`) per (5568) (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.js#L29-L36`), leaving 5 visible vanilla chapters.
    - Keep Basic chapters (**Harnesses**, **Workflow & Whiteboard**, **Companion & Tour**) and general Advanced chapters (**Playbook Tier Routing**, **Compaction**), updating copy/descriptions to non-SW-friendly wording (e.g., documents/folders/procedures instead of git branches/tickets/PRs).
    - Re-number visible chapters cleanly without gaps and keep live completion marks + `/settings?section=...` deep links working.
  - In `wsflow`: all 7 existing chapters render identically to today.
- **(5541) Non-git fallback badge (derived strictly from resolved mode metadata):**
  - Drive the fallback badge exclusively from Child 1's `workspace_workflow_mode` resolved metadata (`fallback: true`, `fallback_reason: "non_git_workspace"`) resolved in the selected workspace/session snapshot context (`agents-plugin-tool/internal/wsdashboard/config_routes.go#L264-L299` per (5568)) (pending 261218-feat-workflow-mode-registry-and-scoped-config), NEVER from `gitbadge` (`agents-plugin-tool/internal/wsdashboard/gitbadge.go#L66-L117`; `agents-plugin-tool/internal/wsdashboard/gitbadge.go#L245-L276`) — on Git-less Windows PCs, missing `git.exe` causes `gitbadge` to report `gitFailed` rather than `gitNoRepo`.
  - When `workspace_workflow_mode.fallback == true`, display a clear, unobtrusive tonal badge indicating `Vanilla (non-Git folder fallback)` with tooltip/detail explaining why `vanilla` is active and that Git repositories still use `wsflow`.
  - Render the badge consistently in the workspace header / Settings `workflow.mode` section and in the Home/Tutorial Hub context bar when viewing a plain-folder workspace.
- **(5540, 5554) Settings `workflow.mode` 4-tier scope UI:**
  - Unhide/enable `workflow.mode` in the Settings `workflow` section (`agents-plugin-tool/internal/mcp/config_registry.go` + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json` + settings renderer) (pending 261218-feat-workflow-mode-registry-and-scoped-config) showing the effective value, source scope pill (`session` / `project` / `repo` / `global` / `builtin`), explicit fallback indicator when `workspace_workflow_mode.fallback == true`, and editable scope selector matching existing Settings scope rules (global/project via `/api/config/set`, session via `SessionWriter`, repo scope via proposal to active lead `/api/config/proposal` per `agents-plugin-tool/internal/wsdashboard/config_proposals.go#L30-L100`).
  - Knock-on from (5556) per `ai-docs/manuals/config-settings-ui.md:67`: Child 1 stages `workflow.mode` with `Unimplemented: true` (which implies the inherited `HideFromDiscovery` gate, omitting the key from `config.list` and `lead-tune`) plus the `dashboard-settings-catalog.json` row with `"surface": "unimplemented"` and the 11-locale label/description keys (pending 261218-feat-workflow-mode-registry-and-scoped-config). When enabling the live controls, Child 5 must clear `Unimplemented` and the inherited `HideFromDiscovery` gate and remove the catalog surface `unimplemented` flag, preserving section/subgroup metadata and locale parity per the convention.
- **(5548) Tier Routing UI mode filter chips (shared single source):**
  - Add top-bar mode filter chips directly in the shared `WsSettingsTierRouting` editor (`assets/dashboard-settings-tiers*.js`, consumed by BOTH `/settings?section=tier_routing` and Tutorial Hub Ch. 4 per `261203-feat-home-tutorial-hub-and-compaction-ux`):
    - Chips: **`Vanilla`**, **`wsflow`**, **`All`** (showing visible role counts per chip).
    - Default selection: the active effective mode (`vanilla` when in `vanilla`, `wsflow` when in `wsflow`).
    - Filtering rules:
      - Role nodes expose `node.modes` from Child 3 (`dashboardTierNode.Modes`) (pending 261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker); untagged nodes (missing/empty `modes`) default to `["wsflow"]`.
      - User-defined custom groups / bundles ALWAYS remain visible regardless of the active mode filter chip so users never lose sight of their custom routing overrides.
      - Stored `agent.tier_routing` configs referencing roles outside the active filter remain intact and degrade gracefully on save/preview (aligning with `261210-chore-hide-deprecated-implementer-playbook-from-discovery`).
- **Compatibility tier — T0 (transparent), patch-safe on `develop`:**
  - Reuses existing `dashboard.onboarding_completed` (`agents-plugin-tool/internal/mcp/dashboard_config.go#L74-L78`) and Child 1's T0 `workflow.mode` config key (pending 261218-feat-workflow-mode-registry-and-scoped-config).
  - Frontend gracefully handles backends omitting `dashboardTierNode.modes` (treating absent `modes` as `["wsflow"]`) and omits Page 0 if mode metadata is absent.
  - All new UI strings added across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` locale files (`de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Authoring semantics (retained): new independent UI/filter logic (Page 0 controller, Tier Routing mode filter helper) is authored in strict TypeScript under `agents-plugin-tool/frontend/src/` with `.test.ts` tests; do not convert unrelated existing classic `.js` modules in the same change.
- Authoring semantics (retained): rebuild Go + package assets whenever new TS entries or `wsi18n` tables are added; follow fast-verification-first FE policy.
- Authoring semantics (retained): no fixed sleeps/timeouts in JS/TS/Playwright tests; condition-based waits only.
- Authoring semantics (retained): dashboard styling follows Werkschaft's borderless Material tonal surface system and canonical CSS tokens across light and dark themes.
- **Approved visual reference:** `ai-docs/assets/mockups/261217/workflow-mode-page0/index.html` (sibling `styles.css`, `app.js`, `mock-api.js`) — final implementation MUST be verified by a side-by-side visual comparison capture against this mockup.

## Prior Decisions

- 261218-epic-workflow-mode-vanilla-and-registry (2026-12-18, Cross-Child Decisions): "**(5544) Approved interactive UI mockup:** Home Page 0, mode cards, adapted Tutorial Hub, fallback badge, and 4-tier scope UX follow the approved mockup" — bearing: supports
- 6409d4914b (2026-12-17, commit): "Adapts Tutorial Hub and covers 4-tier scoped workflow inheritance with plain-folder fallback (tickets 5540-5543)." — bearing: supports
- 261210-chore-hide-deprecated-implementer-playbook-from-discovery (2026-12-10, Constraints L24): "Stored user tier-routing configs that still reference `implementer` must degrade gracefully without breaking settings load/save." — bearing: constrains
- 7b4ddc9477 (2026-12-03, commit): "Update tutorial deep links and legacy profile test clicks to the approved lifecycle sections without growing oversized onboarding fixtures." — bearing: constrains
- 261203-feat-home-tutorial-hub-and-compaction-ux (2026-12-03, Decisions (01) L23): "Expand `.wob` into a 7-chapter interactive Tutorial Hub with 100% single-source `WsSettingsTierRouting` reuse (T0)" — bearing: constrains
- 261130-feat-ws-companion-three-tier-activation (2026-11-30, commit): "Rejected: keeping a staged Save for the level radio. The brief and the mockup call for an immediate write, and every write already goes through ctx.submitConfig at global scope." — bearing: supports
- 261119-feat-ws-named-custom-tiers (2026-11-22, commit): "All resolution, validation, depth, and traces come from the daemon view (GET /api/config/tier-routing, POST .../preview); the client never re-implements resolution" — bearing: constrains
- 261116-feat-orchestration-profile-foundation (2026-11-17, commit): "An unrecognized stored value loads base files instead of failing the call; config.tune's enum already refuses one at write time." — bearing: supports
- 260814-refactor-collapse-tuning-knobs-to-list-tune (2026-08-23, commit): "Registry entries derive RequiresLeadAuthority/GlobalOnly/DefaultScope from wsconfig.GlobalOnly/DefaultScope rather than hand-duplicating a second boolean list" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wsi18n/tables/, ai-docs/assets/mockups/261217/workflow-mode-page0/ |
| scope.surface | cross-module | Config snapshot and registry, dashboard onboarding and settings, Tier Routing API, and 11 locale tables change together |
| scope.new_public_symbol | unknown | Phase 1 names a new Page 0 module and mode-filter helper but does not fix their exported names |
| scope.new_type_contract | no | Child 1 owns workflow.mode snapshot fields and Child 3 owns dashboardTierNode.Modes; Phase 1 consumes both |
| scope.test_surface | new-files | Phase 1 adds a helper .test.ts; existing onboarding and tier-routing UI tests remain |
| complexity.reuse_points | confirmed | WsSettingsTierRouting.render, dashboard-onboarding chapters, Settings scope rules, config proposals, and the approved mockup |
| complexity.side_effect_risk | moderate | Global workflow.mode writes persist across sessions and repo edits use the lead proposal flow |
| risk.correctness | high | Mode filtering, chapter hiding and renumbering, fallback display, and hidden stored routing overrides interact |
| risk.fit | moderate | The approved mockup and shared components fit; the snapshot top-level modes list (5559) supplies per-mode UI metadata |
| risk.test | high | Coverage spans 11 locales, browser behavior, config scope, compatibility fallback, and visual comparison |
| risk.security_or_contract | moderate | Additive T0 config and API fields are consumed through existing session and repo-proposal boundaries |

## Phases

### Phase 1: Implement Home Page 0, Vanilla Tutorial Hub, fallback badge, Settings `workflow.mode` UI, and Tier Routing mode filter chips

1. **Home Page 0 selector & Vanilla Tutorial Hub (`frontend/src/`, `internal/wsdashboard/assets/dashboard-onboarding*.js`):**
   - Implement Page 0 mode-card selector as a new TypeScript module in `frontend/src/` (compiled to `assets/generated/`) matching the approved layout, card hierarchy, tonal tokens, and responsive behavior of `ai-docs/assets/mockups/261217/workflow-mode-page0/index.html`, with global mode cards generated from the dashboard config snapshot's top-level `modes` list (per (5559); pending 261218-feat-workflow-mode-registry-and-scoped-config).
   - Wire first-run entry gating in `dashboard-onboarding.js`: open Page 0 when `!dashboard.onboarding_completed && global_workflow_mode.source_scope === "builtin"` (pending 261218-feat-workflow-mode-registry-and-scoped-config); persist global `workflow.mode` on selection and advance to the adapted Tutorial Hub; refresh the affected snapshots after a successful write (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.js#L321-L356` currently fetches global and project snapshots separately; per (5568)); add the "Switch Workflow Mode" return button to reopen Page 0 anytime.
   - Adapt Tutorial Hub chapters dynamically from the snapshot's top-level `modes` list entry selected by `workspace_workflow_mode.effective_mode` (per (5559); pending 261218-feat-workflow-mode-registry-and-scoped-config): hide the `worktree` and `review-gates` chapters in `vanilla` via `hidden_tutorial_chapters` (registry chapter ids per (5568), leaving 5 visible vanilla chapters), apply non-SW copy for retained Basic + general Advanced chapters via `non_sw_onboarding_copy`, and keep all 7 chapters unchanged in `wsflow`.
2. **Non-git fallback badge & Settings `workflow.mode` 4-tier UI (`agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`):**
   - Enable `workflow.mode` live discovery/UI exposure by unhiding Child 1's pre-pinning gate after Child 4 has landed (pending 261218-feat-session-launch-mode-pin-and-forced-rotation-banner; pending 261218-feat-workflow-mode-registry-and-scoped-config) and complete the Settings `workflow.mode` control with source-scope indicator (`session`/`project`/`repo`/`global`/`builtin`), explicit fallback badge driven from `workspace_workflow_mode.fallback == true` (never `gitbadge`), and repo-scope proposal routing (`/api/config/proposal`). Per (5556) and `ai-docs/manuals/config-settings-ui.md:67`, enabling the live controls also means clearing Child 1's staged `Unimplemented: true` and its inherited `HideFromDiscovery` discovery gate and removing the `dashboard-settings-catalog.json` `"surface": "unimplemented"` flag while preserving section/subgroup metadata and the 11-locale label/description keys (pending 261218-feat-workflow-mode-registry-and-scoped-config).
   - Surface the non-git fallback badge in the workspace header / Home context area from `workspace_workflow_mode.fallback == true` (pending 261218-feat-workflow-mode-registry-and-scoped-config) so it renders accurately even on Git-less Windows hosts where `gitbadge` is `gitFailed`.
3. **Tier Routing mode filter chips (`frontend/src/`, `internal/wsdashboard/assets/dashboard-settings-tiers*.js`):**
   - Add pure TypeScript mode-filtering helper in `frontend/src/` (plus `.test.ts`) implementing default-to-active-mode selection, `vanilla` / `wsflow` / `all` filtering, untagged-node default `["wsflow"]`, and unconditional visibility for user-defined custom groups.
   - Render mode filter chips in the top bar of `WsSettingsTierRouting` so BOTH `/settings?section=tier_routing` and Tutorial Hub Ch. 4 inherit mode filtering automatically, with live role-count badges and zero loss of hidden nodes' stored overrides when saving drafts.
4. **11-locale i18n & asset build (`agents-plugin-tool/internal/wsi18n/tables/*.json`, `agents-plugin-tool/frontend/build.mjs`):**
   - Add all new Page 0, Vanilla Tutorial Hub, fallback badge, Settings `workflow.mode`, and Tier Routing filter chip keys across all 11 locale files (`de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant`).
   - From the repository root, run `node agents-plugin-tool/frontend/build.mjs --install` and `python3 agents-plugin-tool/scripts/generate-package-assets.py`.
5. **Verification & side-by-side visual capture:**
   - Fast quantitative gates first:
     - `node agents-plugin-tool/frontend/build.mjs --install`
     - `npm run --prefix agents-plugin-tool/frontend verify`
     - From the repository root, run `cd agents-plugin-tool && go test ./internal/frontendcontract ./internal/wsi18n ./internal/wsdashboard ./internal/mcp ./internal/wstestutil` (including catalog drift, i18n key parity, `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards`).
   - Visual acceptance: capture live rendered Page 0, Vanilla Tutorial Hub (with SW chapters hidden — assert the 5 visible vanilla chapters per (5568)), non-git fallback badge, and Tier Routing `vanilla` vs `wsflow` filter chips (light & dark themes), and perform a **side-by-side visual comparison** against `ai-docs/assets/mockups/261217/workflow-mode-page0/index.html`, noting any intentional deltas in `### Result`.
   - Fast-verification-first policy: do NOT run unfiltered `go test -tags browser ./internal/wsdashboard`; use targeted `-tags browser -run` only for specific UI verification and record omitted broad browser suites in `### Result`.

### Result (89446bcd15) - 2026-12-23

- Enabled `workflow.mode` in discovery, lead-tune and the Workflow panel. Preserved lead authority and `NoAgentVisible` for agentless sessions. Row 70 records the T0 change. No new persisted keys or cross-version schema changes.
- Home uses the global source and completion flag for first-run entry, then uses the effective workspace registry entry for chapter visibility and copy. Settings reuses the four scope writers including repo proposals. Both Tier Routing mounts filter the display graph and keep custom groups and hidden overrides in the full draft. All 11 locales carry all 76 new keys.
- Visual comparison of `pair-{page0,vanilla-hub,fallback,settings}-{dark,light}.png` in the shared `workflow-mode-ui` capture directory against `ai-docs/assets/mockups/261217/workflow-mode-page0/index.html` matched the controls and hierarchy after fixing the clipped rail badge. The approved mockup is dark and Korean. Live captures use English, the existing Home logo and Settings scope strip, registry display order (wsflow first), and the first unfinished chapter. Compared Vanilla and wsflow side by side in both live themes for the filter chips, which have no mockup counterpart.
- Verified the 99-bundle build, package asset generation and drift check, embedded package tests and `npm run --prefix agents-plugin-tool/frontend verify` (7,646 passed, six unrelated optional or skipped checks). The build emitted one size warning for unchanged `remote-chat.mjs`. The Go and JavaScript wait guards and Windows static guards passed. Removed ten migrated JS timeout exemptions.
- Targeted Chromium runs covered first-run and returning users, five and seven chapters, scope save/reset and proposal discard, plain-folder fallback, Tier Routing drag and scope behavior, hidden overrides after save, rail geometry, onboarding, landing and dependent settings and picker views. Unfiltered browser and race suites omitted per the focused UI policy.
- Two extra browser diagnostics failed identically on base `08693e931a` (`exec_panther-ungraded-sloppily`) and the implementation branch (`exec_product-refried-spoken`). `TestSettingsGearScopeBrowser` fabricates a hosted registration with no agent record at `settings_gear_scope_browser_test.go:101-112`, rejected before UI startup. `TestSettingsProductionBrowser` expects six AGY entries at `testdata/settings-production.browser.cjs:25-26` where base already has seven. Both are outside the mode change.
- Both changed Go modules built. All five planned packages passed with `go test -timeout 35m` after the default ten-minute package limit expired. The integrated run (`exec_boxy-entree-dazzling`) and final frontend and guard rerun (`exec_crafty-decline-educated`) emitted zero warnings. The four final rail, workflow-mode and Tier Routing Chromium tests passed without skips at `89446bcd15` (`exec_ruckus-brownnose-reflector`).
- Full independent correctness, fit, test and performance reviews at large tier recorded clean receipts over `08693e931a..89446bcd15`. Minor observations concerned duplicated test setup, repeated copy selection and localized chip casing. No escalation requested.
