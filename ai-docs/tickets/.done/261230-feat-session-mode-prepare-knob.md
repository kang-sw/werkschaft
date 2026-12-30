---
title: "세션 모드 패널 '도구 단계적 해금' (prepare.mode) 2행 컨트롤 추가"
parent: 261226-epic-ws-prepare-intent-tool-selector
related:
  261227-feat-ws-prepare-progressive-unlock-and-proactive-core: runtime prepare.mode semantics and T0 opt-in contract
  261217-feat-unified-session-controls-panel: Layout B left Modes & Workflow column structure
  261218-feat-pre-router-session-controls-mode: per-session Modes & Workflow control precedent
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 113d0e50b704783b
sage-review-completeness-reviewed: 113d0e50b704783b
promoted: 2026-12-30
completed: 2026-12-30
---

# Add 2-Row Progressive Tool Unlock (prepare.mode) Control to Session Controls Panel

## Background

The `prepare.mode` configuration key (`off | shadow | warn | enforce`, default `off`, allowed scopes `session | project | global`) is already declared in the config registry (`internal/mcp/config_registry.go:332-341`, `config_registry_tail.go:245-262`), accepted by `GET /api/config/snapshot`, `POST /api/config/set`, and `POST /api/config/reset` (`internal/wsdashboard/config_routes.go:409-662`), and rendered in the global Settings UI (`internal/wsdashboard/assets/dashboard-settings-catalog.json:49-53`, currently labeled `"Prepare mode"` / `"준비 단계 모드"` at `internal/wsi18n/tables/{en,ko}.json:5114-5115`).

However, the shared Session Controls console (`frontend/src/lib/session-controls-panel.ts`, opened from both the composer popover and the session rail menu) has no per-session `prepare.mode` control. Users who want to enable or toggle progressive tool unlocking for a single live session currently have to navigate away to the Settings page.

Runtime mid-session behavior verified from source:
- Successful dashboard writes increment `webResearchConfigGeneration` through `Changed`, so the gate, `ws/doc` and live `ws/do` discovery re-evaluate the configured mode on the next call. Evidence: `agents-plugin-tool/internal/wsdashboard/config_routes.go#L612-L625`, `agents-plugin-tool/internal/mcp/dashboard_settings_config.go#L284-L296`, `agents-plugin-tool/internal/mcp/prepare_gate.go#L63-L118`.
- `prepareListingFor` latches direct `tools/list` narrowing and the static Code Mode catalog until reconnect; live discovery and call admission are separate. No literal `notifications/tools/list_changed` occurs in `agents-plugin-tool/internal/mcp/*.go` (bounded `rg -n 'notifications/tools/list_changed' agents-plugin-tool/internal/mcp -g '*.go'`, no matches). Evidence: `agents-plugin-tool/internal/mcp/prepare_listing.go#L32-L61`, `agents-plugin-tool/internal/mcp/code_mode_catalog.go#L258-L274`, `agents-plugin-tool/internal/mcp/prepare_listing_test.go#L138-L164`.
- Immediate re-evaluation preserves existing effective-mode eligibility and grace: configured `warn`/`enforce` degrades to `shadow` when Code Mode is off, bypassed or the caller is ineligible; unconfirmed legacy sessions warn instead of blocking until existing compaction/revive confirmation. Stored values remain unchanged. Evidence: `agents-plugin-tool/internal/mcp/prepare_mode.go#L10-L49`, `agents-plugin-tool/internal/mcp/prepare_gate.go#L106-L118`, `ai-docs/tickets/.done/261227-feat-ws-prepare-progressive-unlock-and-proactive-core.md#L397-L405`.
- Config JSON omits false `source_inherited`. An own session override is `source_scope === "session" && source_inherited !== true`; an ancestor-session value has `source_inherited === true`. Reset removes only the selected session override; the next value may inherit from an ancestor session before project/global/builtin. Evidence: `agents-plugin-tool/internal/wsconfigservice/snapshot.go#L24-L45`, `agents-plugin-tool/internal/wsconfigservice/snapshot.go#L241-L247`, `agents-plugin-tool/internal/mcp/dashboard_settings_config.go#L382-L407`, `agents-plugin-tool/internal/wsconfigservice/mutation.go#L201-L216`.

## Decisions

- **(10750)=a — User-facing knob naming and 4-stage labels:** In the Session Controls panel, title the knob `도구 단계적 해금` (EN: `Progressive tool unlock`) with 4 stage labels `꺼짐 · 관찰 · 경고 · 강제` (EN: `Off · Observe · Warn · Enforce`), while keeping wire/config values `off | shadow | warn | enforce` unchanged (T0 compatibility). Display a 1-line behavior description for the currently selected stage. *Rejected:* `도구 사용 전 준비` / `Tool preparation` (`Require`); exposing internal wire tokens (`shadow`/`warn`/`enforce`) in the UI labels.
- **(10751)=a — Session Controls panel scope, inheritance/reset, and honest mid-session hint:** Add the control in the left `Modes · Workflow` (`모드 · 워크플로우`) column of the shared Session Controls panel with inheritance/override indication and a reset-to-default action, reusing existing `/api/config/*` routes with zero new Go config endpoints. Show a concise 1-line mid-session helper note explaining that gate enforcement updates immediately while direct tool-list narrowing applies on reconnect. Do not expand scope to emit MCP `notifications/tools/list_changed` or unlatch `prepareListingFor`. *Note (code discrepancy verified after (10751)=a):* `prepare.mode` is already live in `dashboard-settings-catalog.json:49-53` and covered by parity tests; whether to align those existing global Settings strings with the new Session Controls wording is aligned per `(10769)=a` below. *Rejected:* adding runtime `tools/list_changed` / unlatching in this ticket.
- **(10752)=a — Skip `/lead-mockup` and adopt Owner's 2-row layout:** Proceed directly to implementation without an interactive mockup, using a **2-row layout** because the control has 4 choices: Row 1 holds the title and `?` help tooltip button (plus override/inheritance indicator), and Row 2 places the 4 choices below it. *Rejected:* single-row cramped horizontal layout; separate `/lead-mockup` phase.
- **(10769)=a — Align global Settings page labels with Session Controls terminology:** Update the existing global Settings `wsi18n` label and description for `prepare.mode` (`internal/wsi18n/tables/{en,ko}.json:5114-5115`, previously `"Prepare mode"` / `"준비 단계 모드"`) to match `Progressive tool unlock` / `도구 단계적 해금` (and `Off · Observe · Warn · Enforce` / `꺼짐 · 관찰 · 경고 · 강제` descriptions), and sync affected Settings UI tests (including `settings-workflow-mode.test.cjs:551-576`) so both surfaces use consistent terminology while keeping `dashboard-settings-catalog.json:49-53` and catalog parity intact. *Rejected:* leaving global Settings with `"Prepare mode"` / `"준비 단계 모드"` while Session Controls uses `"Progressive tool unlock"` / `"도구 단계적 해금"`.
- **(10770)=ok — Trusted worktree ID handoff via existing rail DOM:** Read the existing rail DOM metadata (`data-settings-worktree` / `shell.js` `railWorkspaceInfo`) in the dashboard shell and pass the trusted settings worktree ID into `session-controls-live.ts` so it calls existing `GET /api/config/snapshot`, `POST /api/config/set`, and `POST /api/config/reset` with zero new Go routes (cleanly hiding the knob if rail worktree metadata is absent, e.g. detached/unlisted sessions). Works for both Git worktrees and plain-folder synthetic worktree IDs (`config_routes.go:206-225`). *Rejected:* adding a new Go endpoint or extending the backend `Agent` JSON struct.
- **(10771)=ok — 2-row DOM, CSS, and ARIA contract + draft-popover omission:** Reuse the `.d-sc-workflow` 1-column grid precedent (`session-controls-panel.ts:408-445`, `dashboard-session-controls.css:319-349`) with Row 1 = title + existing `WsInfoTip` `?` help button + inline override/inherited badge, Row 2 = 4-column `repeat(4, minmax(0, 1fr))` `role="radiogroup"` containing 4 `role="radio"` (`aria-checked`) buttons, followed by the 1-line selected-stage description, reset-to-default button (when session-overridden), and 1-line mid-session toggle hint; omit the control on `surface: "new"` (matching live `Workflow`). *Rejected:* `aria-pressed` toggle buttons.
- **(10772)=ok — Compatibility tier, epic linkage, and ticket placement:** T0 transparent compatibility (wire values `off|shadow|warn|enforce`, default `off`, and server routes unchanged), linked under `parent: 261226-epic-ws-prepare-intent-tool-selector`, drafted on isolated branch `docs/session-mode-prepare-knob-ticket-261230`.

- **(10781) [technical] Connect existing global Settings choice translations (auto-confirmed reviewer autonomous issue).** Complete (10750) and (10769) by registering `prepare.mode` in `wsSettingsChoiceLabels` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js#L1-L19`, using the settled four display labels in both dropdown options and layer badges while preserving wire values. Update the exact map assertion in `agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js#L145`; verify EN/KO against the actual locale tables because `settings-workflow-mode.test.cjs#L26-L38` currently uses a small hardcoded label stub. Rejected: translating only the title/description while raw `shadow`/`warn`/`enforce` tokens remain beside them.
- **(10782) [technical] Use existing live-control eligibility and explicit snapshot error handling (auto-confirmed reviewer autonomous issue).** Resolve exact rail settings metadata when either live panel opens, not once at composer initialization. Fetch only for `eligible && !st.companion_role && st.can_control`, reusing the existing top-level live-control predicate. Missing metadata, absent `prepare.mode` or HTTP 404 hides the unavailable control without writes. An unexpected 400, 5xx or transport/read failure leaves it unavailable and surfaces a concise panel warning; do not treat failure as a default `off` snapshot. Evidence: `agents-plugin-tool/frontend/src/lib/session-controls-live.ts#L517-L570`, `agents-plugin-tool/internal/wsdashboard/config_routes.go#L121-L127`, `#L282-L331`, `#L409-L415`. Rejected: fetching on read-only LAN viewers, caching missing rail metadata at `wbInit()`, and silently converting failed reads to an actionable default.
- **(10783) [technical] Extract readable config error messages (auto-confirmed reviewer autonomous issue).** On failed set/reset, roll back optimistic state and pass the JSON envelope's `error.message` (or an existing localized `error.code` mapping) to the panel warning callback, retaining a concise generic fallback for malformed/transport errors. Evidence: `agents-plugin-tool/internal/wsdashboard/config_routes.go#L135-L136`, `agents-plugin-tool/frontend/src/lib/session-controls-live.ts#L133-L145`. Rejected: displaying the raw JSON response envelope.

## Constraints

- Compatibility tier: T0 transparent (wire values `off | shadow | warn | enforce` and default `off` preserved; zero new Go endpoints).
- Keep existing `dashboard-settings-catalog.json:49-53` and `dashboard_settings_ui_catalog_test.go:304-312` parity intact; never remove `prepare.mode` from the catalog.
- Locale JSON is embedded by Go (`agents-plugin-tool/internal/wsi18n/i18n.go#L31`), so locale edits require a Go binary rebuild for live pages; frontend edits require `node frontend/build.mjs --install`. New English keys must exist in all 11 locale tables (`agents-plugin-tool/internal/wsi18n/keys_test.go#L384-L425`); EN/KO wording remains as settled below.
- Follow borderless tonal styling tokens in `dashboard-style.md` and bounded DOM/timer/test-wait rules in `frontend-authoring.md` and `testing.md` (no raw sleeps, no unbounded infinite CSS animations).
- Omit the live-session `prepare.mode` control on `surface: "new"` (new-session draft popover) where no live session reply ID exists.
- Matching manuals (read before editing matching paths):
  - `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `generated_assets.go`)
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/config-settings-ui.md` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`, `wsi18n` Settings strings/tests per `(10769)=a`)

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- cb246816cb0d (2026-12-30, commit): "Preserve listing-only prepare visibility on already-enforce-latched renders" — bearing: constrains
- 23e3a6279d0a (2026-12-29, commit): "off|shadow|warn|enforce in the typed enum, config.tune/config.list choices, dashboard choices and all 11 locales" — bearing: supports
- 6779df02d077 (2026-12-27, commit): "An ancestor mask clips fixed tooltips." — bearing: constrains
- 60a5df9f1fa1 (2026-12-27, commit): "Compatibility T0. This is presentation and local interaction over existing dashboard APIs and retained data." — bearing: supports
- 5d3ab246ea02 (2026-12-29, commit): "Keep codeModeVisibleTools as live inner E because the palette and ws/do bindings consume it." — bearing: constrains
- e43fa3342850 (2026-12-22, commit): "Plain-folder fallback uses only the verified inspection anchor recorded in resolveConfig from trusted settingsTargets rail data" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names shared TypeScript, classic composer/rail callers, CSS, locale tables and existing tests; agents-plugin-tool/frontend/src/lib/session-controls.ts#L74-L127 |
| scope.surface | cross-module | Frontend uses dashboard config HTTP routes and Go-embedded locales; agents-plugin-tool/internal/wsdashboard/config_routes.go#L58-L96; agents-plugin-tool/internal/wsi18n/i18n.go#L31 |
| scope.new_public_symbol | no | Phase 1 extends existing panel/live entry points and config routes; decisions 10770 and 10772 exclude new Go routes and Agent JSON fields |
| scope.new_type_contract | yes | PanelState, PanelOptions and live Hooks need prepare enum/provenance and worktree handoff fields; agents-plugin-tool/frontend/src/lib/session-controls.ts#L74-L127; agents-plugin-tool/frontend/src/lib/session-controls-live.ts#L88-L98 |
| scope.test_surface | existing | Extend session-controls-panel.test.ts, session-controls-live.test.ts, config_routes_test.go, settings-workflow-mode.test.cjs and session-controls.browser.cjs |
| complexity.reuse_points | confirmed | mountMode and help; agents-plugin-tool/frontend/src/lib/session-controls-panel.ts#L190-L197; agents-plugin-tool/frontend/src/lib/session-controls-panel.ts#L408-L459; session-controls-live.ts#L133 request helper |
| complexity.side_effect_risk | moderate | Session set/reset changes live prepare admission; agents-plugin-tool/internal/wsdashboard/config_routes.go#L612-L625; agents-plugin-tool/internal/mcp/prepare_gate.go#L63-L118 |
| risk.correctness | moderate | Exact session/worktree binding, optional provenance field and ancestor-session inheritance affect reset; agents-plugin-tool/internal/wsdashboard/config_routes.go#L282-L325; agents-plugin-tool/internal/wsconfigservice/snapshot.go#L241-L247 |
| risk.fit | moderate | Four-column radios extend two-option workflow layout shared by composer/rail, with draft omission; agents-plugin-tool/frontend/src/lib/session-controls-panel.ts#L230; agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-controls.css#L317-L356 |
| risk.test | moderate | Route tests lack prepare.mode coverage; browser needs browser tag, Playwright and generated assets; agents-plugin-tool/internal/wsdashboard/session_controls_browser_test.go#L1-L42; agents-plugin-tool/internal/wsdashboard/session_controls_asset_test.go#L53-L69 |
| risk.security_or_contract | moderate | Privileged writes require trusted origin and exact live session/worktree membership; agents-plugin-tool/internal/wsdashboard/config_routes.go#L282-L325; agents-plugin-tool/internal/wsdashboard/config_routes.go#L459-L463 |

## Phases

### Phase 1: Add 2-row Progressive tool unlock control to Session Controls panel

Add a per-session `prepare.mode` control to the left `Modes · Workflow` column of the shared Session Controls panel (`frontend/src/lib/session-controls-panel.ts`, `session-controls-live.ts`, `session-controls.ts`, `internal/wsdashboard/assets/dashboard-session-controls.css`, rail/composer wiring in `internal/wsdashboard/assets/dashboard-lead-menu.js` / `dashboard-whiteboard-only.js` / `shell.js`, generated dashboard assets, and `internal/wsi18n/tables/*.json` (11 locales for new keys; settled EN/KO copy below)). Sync the existing global Settings page `wsi18n` strings for `prepare.mode` (`internal/wsi18n/tables/{en,ko}.json:5114-5115`) and Settings UI tests (`internal/wsdashboard/testdata/settings-workflow-mode.test.cjs:551-576`) per `(10769)=a`. Use the settled rail DOM `data-settings-worktree` handoff into `session-controls-live.ts` per `(10770)=ok`, and implement the `role="radiogroup"` / `role="radio"` (`aria-checked`) contract with the `surface: "new"` omission per `(10771)=ok`.

#### Literal 2-Row UI Layout Sketch

```text
Row 1:  도구 단계적 해금  [?]                      [세션 재정의 / 상속됨]
Row 2:  [  꺼짐  ] [  관찰  ] [  경고  ] [  강제  ]
Line 3: <selected-stage 1-line description>                    [기본값 복원]
Line 4: (shown on/after mid-session change) 게이트는 즉시 반영 · 목록 축소는 재연결 시 반영
```

- EN title: `Progressive tool unlock`; 4 choices: `Off` (`off`), `Observe` (`shadow`), `Warn` (`warn`), `Enforce` (`enforce`).
- KO title: `도구 단계적 해금`; 4 choices: `꺼짐` (`off`), `관찰` (`shadow`), `경고` (`warn`), `강제` (`enforce`).
- Selected-stage 1-line behavior descriptions (KO/EN):
  - `off`: `기능을 꺼 두고 추가 검사나 제한 없이 실행합니다.` / `Disabled with no extra checks or tool restrictions.`
  - `shadow`: `도구 준비 이력만 기록하며 호출을 경고하거나 차단하지 않습니다.` / `Records tool preparation without warning or blocking calls.`
  - `warn`: `미준비 도구 호출을 허용하되 응답에 경고 안내를 덧붙입니다.` / `Allows unprepared tool calls and attaches a warning.`
  - `enforce`: `미준비 도구 호출을 차단하고 직접 도구 목록을 축소합니다.` / `Blocks unprepared tool calls and narrows the direct tool list.`
- `?` help tooltip button uses existing `WsInfoTip` (`.lmenu-tip .lmenu-q`) explaining progressive tool unlock and its 4 modes. Keep descriptions and the mid-session hint consistent with the existing effective-mode degradation and legacy-grace facts above; no gate, confirmation or listing semantics change.
- Reset-to-default clears only the selected session's own override (`source_scope === "session" && source_inherited !== true`; false is normally omitted), then renders the returned effective entry. Inheritance can come from an ancestor session before project/global/builtin. An inherited ancestor-session value must not expose an own-override reset. Evidence: `agents-plugin-tool/internal/wsconfigservice/snapshot.go#L24-L31`, `agents-plugin-tool/internal/wsconfigservice/snapshot.go#L241-L247`, `agents-plugin-tool/internal/mcp/dashboard_settings_config.go#L399-L407`.

#### Literal Session Config HTTP Contract (Existing Routes)

```text
GET  /api/config/snapshot?scope=session&target=<reply-id>&worktree=<settings-worktree-id>&session=<reply-id>
     -> entries[].find(e => e.key === "prepare.mode")
        reads: value ("off"|"shadow"|"warn"|"enforce"), source_scope, optional source_inherited, layers[]
        own override: source_scope === "session" && source_inherited !== true

POST /api/config/set
     {"scope":"session","target":"<reply-id>","context":{"session":"<reply-id>","worktree":"<settings-worktree-id>"},"key":"prepare.mode","value":"off|shadow|warn|enforce"}

POST /api/config/reset
     {"scope":"session","target":"<reply-id>","context":{"session":"<reply-id>","worktree":"<settings-worktree-id>"},"key":"prepare.mode"}
     set/reset -> {entry, affected_entries, warnings}; reset must omit value, including null
```

- All requests include the trusted rail-derived `settings-worktree-id` (Git or plain-folder synthetic ID); failed writes roll back optimistic UI state and surface the existing panel warning. Resolve the selected reply ID's own settings gear (`data-settings-target`, `data-settings-worktree`) for each live entry. `railWorkspaceInfo` takes a project target and can fall back to a section's first worktree; it is not a reply-ID lookup. Missing exact metadata hides the knob per (10770). Evidence: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L700`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L812`, `agents-plugin-tool/internal/wsdashboard/assets/shell.js#L437-L470`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-whiteboard-only.js#L142`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-menu.js#L193`.
- Complete the global Settings translation wiring per (10781) in `internal/wsdashboard/assets/dashboard-settings.js` (`wsSettingsChoiceLabels`) and `internal/wsdashboard/frontend-settings.test.js`. The existing choice renderer and layer badges both consume this map; all four `option.value` wire tokens remain unchanged. Test against actual `internal/wsi18n/tables/{en,ko}.json`, rather than allowing the focused test's hardcoded `LABELS` stub to stand in for the copy.
- On each composer/rail panel open, resolve that session's current exact settings gear and apply the existing `eligible && !st.companion_role && st.can_control` guard before snapshot loading. Follow (10782) for missing metadata/entry/404 versus unexpected read failures, and (10783) for readable config error envelopes; keep writes unavailable until a valid snapshot is present.

#### Verification

- Frontend: `cd agents-plugin-tool/frontend && npm run typecheck && npm test && npm run test:node && node build.mjs --install`. Build output is `internal/wsdashboard/assets/generated/`; `internal/wsdashboard/generated_assets.go` is the embed loader, not generated output (`frontend/build.mjs#L29`, `internal/wsdashboard/generated_assets.go#L15-L22`).
  - Unit tests in `session-controls-panel.test.ts` covering 2-row DOM structure, `?` help tooltip, 4 options, selected-stage 1-line description, inherited vs overridden state + reset button, mid-session hint, and `surface: "new"` omission (for both composer and rail surfaces).
  - Unit tests in `session-controls-live.test.ts` covering snapshot provenance, set/reset payloads including `context.{session,worktree}`, exact reply-ID worktree binding on composer/rail, missing worktree hiding, omitted-false provenance, ancestor-session inheritance after reset, late-rendered rail metadata, read-only viewer omission, expected missing/404 availability, diagnostic 400/5xx/transport failures, and readable write-error rollback.
- Go / i18n / Assets / Browser (commands below run from `agents-plugin-tool/`; these are implementation acceptance commands, not promotion test results):
  - `go test ./internal/wsi18n/...` (all 11 locale tables hold new keys, settled EN/KO copy, no duplicates).
  - `go test ./internal/mcp -run '^TestDashboardSettingsUICatalog'` (catalog parity intact).
  - `WS_REQUIRE_FRONTEND_BUILD=1 go test ./internal/wsdashboard -run '^(TestSessionControlsAssetDevRoot|TestSessionControlsAssetBundle|TestSettingsRoutesAuthorizationAndWrites|TestSettingsSnapshotContextAndRedaction|TestSettingsSessionGearBindsContainingFolder)$'`. Extend existing route tests with session-scope `prepare.mode` snapshot/set/reset for Git and plain-folder sessions, omitted-false provenance, ancestor-session reset inheritance, exact worktree membership and failed writes. No existing `TestConfigRoutes` function exists (`config_routes_test.go#L98`, `#L194`, `#L350`).
  - `node --test internal/wsdashboard/testdata/settings-workflow-mode.test.cjs` plus Settings suites discovered by frontend `npm run test:node`; extend the existing four-wire-value test at `#L551-L576` to assert global Settings EN/KO title, description, four option labels and layer-badge translations from `(10769)=a` and (10781), using actual locale tables. Also run `node --test internal/wsdashboard/frontend-settings.test.js` to verify the complete `wsSettingsChoiceLabels` map.
  - `WS_REQUIRE_FRONTEND_BUILD=1 WS_PLAYWRIGHT_MODULE=<installed-playwright-module> PLAYWRIGHT_BROWSERS_PATH=<browser-cache> go test -tags browser ./internal/wsdashboard -run '^TestSessionControlsBrowser$'`, using installed host-specific paths and the permitted browser host. Extend `session-controls.browser.cjs` / `session_controls_browser_test.go` to verify 2-row rendering, both live entry points, exact session binding, set/reset and no overflow on desktop/phone. The Go harness supplies the isolated fixture URL; `.browser.cjs` is not a standalone `node:test` suite (`session_controls_browser_test.go#L37-L42`, `#L94-L100`).

### Result (64849bc2d4) - 2026-12-30

- Added Progressive tool unlock to live composer and rail panels. Both resolve the selected session's exact settings gear at open through the shared TypeScript controller, so the classic callers and `shell.js` needed no edits. The control supports keyboard selection, inherited and own values, reset to the effective value, write rollback and a reconnect hint. Drafts and ineligible sessions omit it.
- Aligned global Settings options and layer badges across 11 locales. T0 under the existing compatibility row 150. The API, Agent JSON, default, four stored values and gate/listing behavior are unchanged.
- Built 111 bundles and passed package asset parity. The build retained two size notices for gallery-scenery and remote-chat. Frontend verify passed typecheck, 5,884 frontend tests, 5,737 and 341 Node tests, and both frontendcontract guards. Six unrelated optional browser cases skipped. Focused controls and Settings passed 180 and 46 tests respectively.
- Go checks passed the wsagent harness guard, all 42 wsi18n tests, three Settings catalog tests, and 58 dashboard Settings, Config and SessionControls tests including Git and plain-folder binding and rejection. The terms notice passed. The CSS animation regression fixtures passed. The budget guard failed only on the pre-existing installer spinner at `dashboard-harness-install.css:51` (M25-C1). Both stylesheet and guard are byte-identical to base 7a222b02c1. This diff adds no animations or ratchet entries.
- Headless TestSessionControlsBrowser passed both desktop and phone with zero unexpected console or page errors. Compared all four Korean dark captures against the two-row sketch. The Warn description and reconnect hint fit one line each. Reset wraps below the description when needed.
- Full independent correctness, fit, test and performance review covered `7a222b02c1..64849bc2d4`. There were no Critical or Important findings. Two minor hover effects remain in `dashboard-session-controls.css`. Hovering the selected radio changes its background, and a blocked Reset can still show an underline. Both keep their selection or disabled behavior.
