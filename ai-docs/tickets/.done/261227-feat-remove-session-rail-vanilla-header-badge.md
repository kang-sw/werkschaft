---
title: "세션 레일 프로젝트 헤더 '일반 폴더 · vanilla' 뱃지 제거"
related:
  261218-epic-workflow-mode-vanilla-and-registry: "context - workflow.mode registry and plain-folder vanilla fallback; unchanged"
  261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui: "origin - added the rail header fallback badge (172c7e9b73); its other surfaces stay"
  261224-feat-per-session-workflow-mode-selector: "preserve - session-row override chip `(6988)=a` (d2e098e88a)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: db835aeb200d5a3d
sage-review-completeness-reviewed: db835aeb200d5a3d
promoted: 2026-12-27
completed: 2026-12-27
---

# Remove Project-Header Vanilla Fallback Badge from Session Rail

## Background

The session rail injects a `일반 폴더 · vanilla` badge (`.wsbar > .workflow-mode-fallback`) into the
project header of the active plain-folder workspace. It occupies a second header line
(`padding-block-end: 27px`). The Owner wants the badge gone and that vertical space back.

## Decisions

- `(8347)=a` (Owner, 2026-12-27 00:13 KST; whiteboard topic `session-rail-vanilla-badge`, panel `p574`):
  1. Remove ONLY the client-injected project-header fallback badge (added in `172c7e9b73` under
     `261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui`, `(5541)`/`(5544)`), reclaim
     its ~27px, and retire any dead JS/TS/CSS/test/i18n code that existed solely for that badge.
  2. Preserve the `(6988)=a` per-session override chip on session rows
     (`.chip.wm-rail-badge.wm-ov-<mode>`, `dashboard.tmpl` `rrow`, `dashboard-rail-tree.css:127-129`,
     commit `d2e098e88a`).
  3. Preserve all other workflow-mode surfaces: Home Hub, Settings, New Session modal
     (`dashboard-new-session.js`), and the conversation header override badge (`dashboard.tmpl` `r-head`).
  4. Compatibility: strict **T0** vs `v0.56.2` (client-only UI removal; no wire, API, config, or store
     schema change).
  5. Rejected: `b` — remove both the header badge and the session-row chip (reverses `(6988)=a`);
     `c` — turn the header badge into a tooltip-only indicator.
- `(9620)` (auto-confirmed, technical): Retitle the `workflow-mode-ui.browser.cjs` side-by-side pair
  (`#L1090`) to `Non-Git Fallback Badge (Hub; Rail Badge Removed)` while keeping the full-page capture
  showing the badge-free single-line plain-folder rail alongside the Home Hub fallback badge.
  Rejected: dropping the rail half from the capture or deleting the pair (loses visual proof that the
  plain-folder rail header stays single-line while Home Hub keeps its fallback badge).
- `(9621)` (auto-confirmed, technical): Add an automated `/w/` load assertion to
  `workflow-mode-ui.browser.cjs` verifying that the preserved load-time `railMarks()` microtask in
  `dashboard-shell-controls.js` sets `.wthd.worktree-selected` on initial `/w/` page load.
  Rejected: relying only on the manual visual check (would allow an over-deletion of the microtask to
  pass automated CI/browser suites).

## Constraints

- The fallback wording and `fallbackBadge()` are shared: Home Hub (`renderModeBar`) and Settings
  (`renderWorkflowModeSummary`) render the same `.workflow-mode-fallback` class and
  `js.workflow.mode.fallback` / `fallback_hint` keys. Only the rail-scoped styling and injection go.
- The badge init microtask in `dashboard-shell-controls.js` also runs `railMarks()` on `/w/` pages,
  which applies the selected-worktree (`.wthd.worktree-selected`) mark at load. That on-load mark,
  under the same `data-sysopen` gate, must survive the removal.
- Release compatibility: no `release-compatibility.md` Scenario Sheet row (row-exempt under T0).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Decisions

- 261224-feat-per-session-workflow-mode-selector (2026-12-24, Decisions): "(6988)/(6993): Add additive optional mode-override projection fields to RailRow and SessionView for session header and rail override badges" — bearing: constrains
- 240bd5347b (2026-12-23, commit): "dashboard-shell-host.js exceeded frontend-dump.test.cjs's 40,960-byte cap; moved workflow.mode badge setup, message listener, and deferred init microtask to controls and reused transfer snapshot" — bearing: constrains
- dbf45d635b (2026-12-23, commit): "Taking .workflow-mode-fallback out of flex flow with :has(> .workflow-mode-fallback) padding-block-end: 27px leaves first-line .wsbar flex alignment intact" — bearing: supports
- bffd3370f2 (2026-12-23, commit): "Gated fallback badge init, message listener, and sync behind shell && root.hasAttribute('data-sysopen') so LAN read-only viewers never register listeners or hit 403; hooked railMarks()" — bearing: constrains
- 172c7e9b73 (2026-12-23, commit): "Active workspace fallback badge uses verified snapshots only (reusing Home projectSnapshot and Settings workflow-mode-state pushes via WsShell message kind workflow-mode-state)" — bearing: supports
- 261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui (2026-12-18, Decisions): "(5541) Render the non-git fallback badge in the workspace header, Settings workflow.mode section, and Home/Tutorial Hub context bar (workspace-header part superseded by (8347)=a)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/workflow-mode-ui.ts, lib/workflow-mode-ui-core.ts, workflow-mode-ui.test.ts; internal/wsdashboard/assets/dashboard-shell-controls.js, dashboard-shell-host.js, dashboard-rail.js, dashboard-rail.css, shell.js, dashboard-onboarding.js, dashboard-settings.js, dashboard-settings-sections.js, dashboard-settings-render.js; testdata/settings-workflow-mode.test.cjs, onboarding.test.cjs, settings-transfer-hooks.test.cjs, workflow-mode-ui.browser.cjs |
| scope.surface | internal | Client-only dashboard frontend TypeScript bundle and classic wsdashboard JS/CSS assets; no Go production, MCP, API, config, or store surface changes |
| scope.new_public_symbol | no | Retires unused rail-badge and workflow-mode-state exports only; adds no new exported symbol |
| scope.new_type_contract | no | Retires WorkflowModeStateMessage and controller interfaces; preserves all wire, API, config, and store contracts (T0) |
| scope.test_surface | existing | Updates existing workflow-mode-ui.test.ts, settings-workflow-mode.test.cjs, onboarding.test.cjs, settings-transfer-hooks.test.cjs, and workflow-mode-ui.browser.cjs |
| complexity.reuse_points | confirmed | Retains shared fallbackBadge, isPlainFolderFallback, NON_GIT_FALLBACK_REASON, renderModeBar, renderWorkflowModeSummary, projectSnapshotUrl, mergeWorkflowModeSnapshot, and WsShell.railActiveWorkspace |
| complexity.side_effect_risk | moderate | Removing dashboard-shell-controls.js#L233-L279 must preserve the /w/ load-time railMarks() microtask under data-sysopen; retiring publishWorkflowModeState/projectWorkflowInfo edits shared Settings and Onboarding refresh paths |
| risk.correctness | moderate | Must preserve /w/ load-time worktree-selected marking, Settings/Onboarding snapshot refresh, and preserved surfaces (session-row override chip, Home Hub, Settings, New Session modal, conversation header badge/banner) |
| risk.fit | low | Dead-code removal aligns with existing WsWorkflowModeUI, WsShell, and dashboard-rail.css boundaries while keeping dashboard-shell-host.js under its 40,960-byte cap |
| risk.test | moderate | Updates 5 frontend/VM/browser test files; workflow-mode-ui.browser.cjs replaces rail-badge geometry assertions with single-line height and badge-absence checks |
| risk.security_or_contract | low | Client-only T0 UI removal; preserves data-sysopen LAN read-only gating and leaves wire, API, config, and store schemas unchanged |

## Phases

### Phase 1: Remove the rail header badge and its badge-only plumbing

Paths are under `agents-plugin-tool/`. Line numbers are verified at `5c2648c832` (evidence only; locate edit sites by symbol/selector).

**Retire: rail injection and controller**

- `frontend/src/workflow-mode-ui.ts`: `syncWorkspaceFallbackBadge` (`#L173-L235`),
  `createWorkspaceFallbackBadgeController` (`#L268-L427`), `MAX_WORKSPACE_MODE_CACHE` (`#L237`),
  `WorkspaceFallbackBadgeState` (`#L239`), `FALLBACK_BADGE_SNAPSHOT` (`#L242-L250`),
  `badgeStateFromSnapshot` (`#L252-L257`), `badgeStateFromMessage` (`#L259-L266`), and imports/re-exports
  left unused (including the local `NON_GIT_FALLBACK_REASON` import at `#L52`, `activeWorkspaceKey`,
  `resolveShellWorkspaceContext`, `WorkspaceFallbackBadgeController`, and
  `WorkspaceFallbackBadgeControllerOptions`).
- `frontend/src/lib/workflow-mode-ui-core.ts`: `WorkspaceFallbackBadgeControllerOptions` (`#L307-L315`),
  `WorkspaceFallbackBadgeController` (`#L317-L325`), `activeWorkspaceKey` (`#L356-L362`), and
  `resolveShellWorkspaceContext` (`#L417-L466`).
- `internal/wsdashboard/assets/dashboard-shell-controls.js` (`#L233-L279`): `shWorkflowModeEnabled`,
  `shWorkflowModeCtrl`, `ensureWorkflowModeCtrl`, `shWorkflowModeSync`, and the `workflow-mode-state`
  message listener (`#L266-L275`). Keep the `/w/` load-time `railMarks()` microtask (`#L276-L277`)
  under the same `shell && root && root.hasAttribute("data-sysopen")` gate (see Constraints).
- `shWorkflowModeSync` call sites: `dashboard-shell-host.js` (`#L230` `settings-closed`, `#L604` `route`),
  `dashboard-rail.js` (`#L232` `rail`).
- `internal/wsdashboard/assets/dashboard-rail.css` (`#L126-L136`): `.rail .wsbar:has(> .workflow-mode-fallback)`,
  `.rail .wsbar .workflow-mode-fallback`, and `.rail .wsbar .workflow-mode-fallback::before`.

**Retire: the `workflow-mode-state` message** (verified: `dashboard-shell-controls.js#L266-L275` is its sole runtime consumer/listener)

- `frontend/src/lib/workflow-mode-ui-core.ts`: `WorkflowModeStateMessage` (`#L286-L296`),
  `workflowModeStatePayload` (`#L483-L501`), `snapshotFromStateMessage` (`#L503-L516`),
  `postWorkflowModeState` (`#L518-L531`), and their imports/re-exports in `frontend/src/workflow-mode-ui.ts`.
- `internal/wsdashboard/assets/shell.js` (`#L162`): the `workflow-mode-state` entry in `KINDS`.
- `internal/wsdashboard/assets/dashboard-onboarding.js` (`#L352`): remove `W.postWorkflowModeState(...)`
  only; keep the `P.projectSnapshot` load (`#L338-L358`).
- Settings: retire `publishWorkflowModeState` in `dashboard-settings.js` (`#L142`, `#L525-L529`, `#L583`),
  `dashboard-settings-sections.js` (`#L11`, `#L345`), and `dashboard-settings-render.js` (`#L10`, `#L335`,
  `#L470`). Verified: `projectWorkflowInfo` then has zero runtime readers; retire its declaration, state
  accessor, and assignments in `dashboard-settings.js` (`#L78`, `#L118`, `#L555`) and
  `dashboard-settings-render.js` (`#L469`, `state.projectWorkflowInfo = wfInfo`). Keep
  `workflowContextInfo`, `effectiveWorkflowSnapshot`, `projectWorkflowRequestUrl`,
  `loadProjectWorkflowSnapshot`, and `refreshWorkflowModeSnapshot` used to render Settings.

**Keep**

- `fallbackBadge`, `isPlainFolderFallback`, `NON_GIT_FALLBACK_REASON` (exported in
  `lib/workflow-mode-ui-core.ts`), `renderModeBar`, `renderWorkflowModeSummary`,
  `resolveActiveProjectInfo`, `projectSnapshotUrl`, `mergeWorkflowModeSnapshot`, and
  `WsShell.railActiveWorkspace` (`shell.js#L478-L486,L555`, consumed by onboarding and settings).
- `.workflow-mode-fallback` rules in `dashboard-settings-sections.css` (`#L501-L520`) and
  `dashboard-onboarding-hub.css` (`#L19-L20`), and `.workflow-mode-fallback-note` (`#L521-L529`).
- All `wsi18n` keys: verified across all 11 `internal/wsi18n/tables/*.json` files (`#L5059-L5060`) that
  `js.workflow.mode.fallback` and `js.workflow.mode.fallback_hint` are shared with Home Hub and Settings;
  no key is exclusive to the rail badge.
- Session-row chip (`.chip.wm-rail-badge.wm-ov-<mode>`, `dashboard.tmpl#L687`,
  `dashboard-rail-tree.css#L127-L129`), New Session modal (`dashboard-new-session.js`), conversation
  header override badge (`dashboard.tmpl#L321`), and the unrelated server-rendered
  `data-workflow-mode-fallback` header attribute read by `workflow-mode-banner.ts`.

**Tests**

- `frontend/src/workflow-mode-ui.test.ts`: drop the rail badge lifecycle/controller tests (`#L589` onward)
  and tests/imports for retired symbols (`activeWorkspaceKey`, `createWorkspaceFallbackBadgeController`,
  `resolveShellWorkspaceContext`, `snapshotFromStateMessage`, `syncWorkspaceFallbackBadge`,
  `workflowModeStatePayload`); keep coverage of kept helpers (`fallbackBadge`, `renderModeBar`,
  `renderWorkflowModeSummary`, etc.).
- `internal/wsdashboard/testdata/`: `settings-workflow-mode.test.cjs` (posted `workflow-mode-state`
  assertions at `#L464-L468`, `#L495-L500`, `#L509-L512`, `#L558-L562`), `onboarding.test.cjs`
  (`#L737-L741`), `settings-transfer-hooks.test.cjs` (`publishWorkflowModeState` spy, `projectWorkflowInfo`
  fixture field, and posted-message assertions at `#L34`, `#L47`, `#L79-L80`, `#L100`, `#L121`, `#L201`,
  `#L206-L218`, `#L289-L295`).
- `internal/wsdashboard/testdata/workflow-mode-ui.browser.cjs`: replace `verifyRailFallbackBadgeGeometry`
  (`#L140-L234`), its call sites (`#L690`, `#L1031`, `#L1041`), the rail-badge wait calls (`#L689`,
  `#L1030`), and the second-line height check (`#L700-L701`, `barHeights.plain > barHeights.git + 12`)
  with causal-barrier-gated assertions (after Home Hub or Settings fallback is visible, per `testing.md`)
  that no rail header shows a `.workflow-mode-fallback` badge and that a plain-folder `.wsbar` has the
  same compact single-line height as a Git one; add a `/w/` initial-load assertion checking
  `.wthd.worktree-selected` per `(9621)`; keep Home Hub (`#L1026`) and Settings (`#L709-L710`) fallback
  assertions; retitle the `#L1090` side-by-side pair to `Non-Git Fallback Badge (Hub; Rail Badge Removed)`
  (updating its subtitle/labels while keeping the full-page capture of the badge-free rail and Home Hub
  per `(9620)`).

**Verification**

- From `agents-plugin-tool/`: `node frontend/build.mjs`; in `agents-plugin-tool/frontend/`:
  `npm run typecheck`, `npm test`, `npm run test:node`, `npm run contract` (or `npm run verify`).
- From `agents-plugin-tool/`: `python3 scripts/generate-package-assets.py --check` parity, per
  `frontend-authoring.md`.
- Untagged Go tests in `agents-plugin-tool/internal/wsdashboard` covering assets, templates, and
  preserved surfaces:
  `go test ./internal/wsdashboard -run '^(TestWorkflowMode|TestRailRowWorkflowMode|TestSettingsPageCarriesWorkflowModeStrings)'`.
- Browser-tagged Go tests (`//go:build browser`) in `agents-plugin-tool/internal/wsdashboard`:
  `go test -tags browser ./internal/wsdashboard -run '^(TestWorkflowModeUIBrowser|TestHomeOnboardingContracts|TestHomeOnboardingTourContracts|TestOnboardingReleaseNotesClient|TestFrontendSettingsBundle|TestSettingsTransferHooks)$'`
  (`npm run test:node` also runs the edited VM suites; `TestFrontendSettingsBundle` covers
  `frontend-settings-bundle.test.js`).
- Visual check per `live-ui-workflow.md` (`(2870)=c`): a live-source swap (`scripts/dev.py live-source swap <path>`
  after building frontend bundles) requires explicit Owner approval and lead go; when live-source swap is
  not authorized, verify against an isolated dashboard server or the `TestWorkflowModeUIBrowser` capture
  instead. Confirm a plain-folder project header is one line with no badge; the session-row chip, Home
  Hub, Settings, New Session, and conversation header surfaces still render; and a `/w/` page shows
  `.wthd.worktree-selected` on load.

### Result (e209533c6d) - 2026-12-27

- **Landed (`c7fe6f9e55..e209533c6d` on `impl/develop/cacti-tweet-pogo`):**
  - `5f0c72453d`: Removed rail fallback badge DOM injection, controller, and `workflow-mode-state` message helpers/types from `agents-plugin-tool/frontend/src/workflow-mode-ui.ts`, `lib/workflow-mode-ui-core.ts`, and `workflow-mode-ui.test.ts` while retaining all shared helpers (`fallbackBadge`, `isPlainFolderFallback`, `NON_GIT_FALLBACK_REASON`, `renderModeBar`, `renderWorkflowModeSummary`, `resolveActiveProjectInfo`, `projectSnapshotUrl`, `mergeWorkflowModeSnapshot`).
  - `05d6f25174`: Removed `shWorkflowMode*` controller/listener wiring in `dashboard-shell-controls.js` (preserving the `/w/` initial-load `railMarks()` microtask under the `data-sysopen` gate), `shWorkflowModeSync` call sites in `dashboard-shell-host.js` (40,754 bytes < 40,960 cap) and `dashboard-rail.js`, rail `.workflow-mode-fallback` CSS rules in `dashboard-rail.css`, `workflow-mode-state` from `shell.js` `KINDS`, `postWorkflowModeState` in `dashboard-onboarding.js`, and `publishWorkflowModeState`/`projectWorkflowInfo` in `dashboard-settings*.js`; updated `onboarding.test.cjs`, `settings-workflow-mode.test.cjs`, and `settings-transfer-hooks.test.cjs`.
  - `7c981fed28`: Replaced rail-badge geometry assertions in `workflow-mode-ui.browser.cjs` with causal-barrier-gated badge-absence and single-line height checks, added the direct `/w/` initial-load `.wthd.worktree-selected` assertion per `(9621)`, retitled the fallback side-by-side comparison pair per `(9620)`, and updated comments in `workflow_mode_ui_browser_test.go`.
  - `e209533c6d`: Removed leftover unused `posted` fixture arrays in `settings-transfer-hooks.test.cjs` and `settings-workflow-mode.test.cjs`.
  - Preserved untouched: `(6988)=a` session-row override chip, Home Hub, Settings, New Session modal, conversation header override badge/banner, `WsShell.railActiveWorkspace`, and all `wsi18n` fallback keys. Zero remaining matches for all 23 retired symbols across `agents-plugin-tool/` and `agents-plugin-wsflow/`.
- **Verification:**
  - `node frontend/build.mjs`: pass (2 pre-existing bundle-size warnings on untouched `gallery-scenery.mjs` and `remote-chat.mjs`).
  - `python3 scripts/generate-package-assets.py --check`: pass.
  - `npm run --prefix frontend typecheck`: pass.
  - `npm test --prefix frontend`: pass (5485 tests: 5482 pass, 0 fail, 3 skipped).
  - `npm run --prefix frontend test:node`: pass (182 wsdashboard suites: 2632 tests / 2629 pass / 0 fail / 3 skipped; 5 wswhiteboard suites: 57/57 pass; 1 topic-status suite: 1/1 pass).
  - `env -u GOTMPDIR go test -count=1 -run '^(TestFrontendSourceContract|TestJSTestwaitRatchet)$' ./internal/frontendcontract`: pass (8.33s).
  - `env -u GOTMPDIR go test -count=1 -v ./internal/wsdashboard -run '^(TestWorkflowMode.*|TestRailRowWorkflowMode.*|TestSettingsPageCarriesWorkflowModeStrings)$'`: pass (15/15, 5.93s).
  - `env -u GOTMPDIR go test -count=1 -v -tags browser ./internal/wsdashboard -run '^(TestWorkflowModeUIBrowser|TestHomeOnboardingContracts|TestHomeOnboardingTourContracts|TestOnboardingReleaseNotesClient|TestFrontendSettingsBundle|TestSettingsTransferHooks)$'` with `WS_WORKFLOW_MODE_SHOTS`: pass (6/6, 22.16s).
  - Visual check (`pair-fallback-dark.png`, `pair-fallback-light.png`, `live-dark-settings.png` from isolated `TestWorkflowModeUIBrowser` capture; live-source swap not authorized): match — plain-folder rail header renders as a single line without badge while Home Hub and Settings fallback badges and 5-chapter Vanilla Hub remain intact.
- **Review (lead-selected `lite` over `c7fe6f9e55..e209533c6d`):**
  - `code-review-lite`: clean (receipt recorded, 0 Critical/Important; 1 optional Minor note on `onboarding.test.cjs:730` checking `target=ws-plain`).
  - `code-review-performance:medium`: clean (receipt recorded, 0 findings).
  - No `escalation:` signal emitted by either reviewer.
