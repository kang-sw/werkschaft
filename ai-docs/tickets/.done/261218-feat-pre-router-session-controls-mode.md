---
title: "사용자 메시지 프리-라우터 세션 컨트롤 모드 통합"
blocked-by:
  - 261216-feat-user-message-ephemeral-pre-router
  - 261217-feat-unified-session-controls-panel
related:
  261218-feat-session-inplace-clone-and-llm-compaction: "shared createMigratedLead option-copy path; coordinate preservation, no landing prerequisite"
  261216-feat-user-message-ephemeral-pre-router: "prior global pre-router runtime implementation"
  261217-feat-unified-session-controls-panel: "prior unified session controls UI that reserved user_input_router slot"
  261218-feat-workflow-mode-registry-and-scoped-config: "shared config_registry/catalog/i18n surfaces (currently on hold)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 143864a61928708b
sage-review-completeness-reviewed: 143864a61928708b
completed: 2026-12-19
---

# Per-Session User-Message Pre-Router Mode in Unified Session Controls

## Background

`261216-feat-user-message-ephemeral-pre-router` introduced the lightweight ephemeral pre-router behind a global-only boolean setting (`agent.user_message_pre_router`). Its runtime machinery is already per-conversation/lead: `conv.router` (`routerRoster` up to 4 slots in `router_roster.go#L14-L37`, with 10m idle TTL configured in `router.go#L36`) and context sampled from at most 64 pinned-ring tail entries (`agents-plugin-tool/internal/wsagent/router_context.go#L11-L44`) are scoped per lead, and classification (`router_classifier.go:22`) plus admission (`router.go:76`, `router_board.go:204`) re-check the enabled flag dynamically without requiring a session restart.

When `261217-feat-unified-session-controls-panel` consolidated session mode controls into the two-column Unified Session Controls console, decision `(5794)` kept the `user_input_router` slot hidden solely because the backend flag was still global-only. Turning the pre-router on or off per session belongs alongside `whiteboard_only` and `whiteboard_sidecar` in the left **Modes & Workflow** (`모드 · 워크플로`) column of Unified Session Controls and in the New Session modal, rather than forcing every session to share one global switch.

## Decisions

- **(6092)=a — Migrate pre-router on/off completely to Unified Session Controls; keep only the shared `agent.tiny` judgment model in Global Settings:**
  - Single-setting model matching `whiteboard_only` and `whiteboard_sidecar` with zero dual-setting confusion.
  - Runtime gating reads ONLY the per-session flag on the live session `Record`; the legacy global `agent.user_message_pre_router` config value no longer affects routing.
  - To retire the Settings UI toggle cleanly on `0.55.x` as **T0** (without breaking legacy `config.tune` callers or existing config files per `ai-docs/manuals/release-compatibility.md:80-88` and `ai-docs/manuals/config-settings-ui.md:66-67`), set `agent.user_message_pre_router`'s row in `dashboard-settings-catalog.json` to `surface: "deprecated"` (no UI rendered in Settings) while retaining its declared registry entry as a documented runtime no-op. Keep `agent.tiny` visible in Global Settings.
  - *Rejected:*
    - `(6092)=b`: keeping the global toggle as a default with per-session overrides (dual-setting confusion).
    - `(6092)=c`: keeping the global toggle as a master switch gating per-session toggles (dual-setting friction).
    - Hard-deleting `agent.user_message_pre_router` from `config_registry.go` on `0.55.x` (would cause `config.tune: unknown config key` at `internal/mcp/server_dispatch_config.go:65-70`, creating an unnecessary T3 boundary).

- **(6093)=a — Include pre-router in the New Session modal, remember last selection, default OFF on first use:**
  - Include the pre-router toggle in the New Session modal (`ws.dashboard.newSession` draft persistence on successful 201 session creation), matching `whiteboard_only` / `whiteboard_sidecar` and the existing footer copy ("New sessions remember only modes." / "새 세션은 모드만 기억합니다.").
  - Unlike `whiteboard_only` (whose first-use default is ON via `saved.whiteboardOnly !== false`), pre-router MUST default **OFF** on first use (`saved.userMessagePreRouter === true`, or equivalent strict boolean check).
  - *Rejected:*
    - `(6093)=b`: manual toggle inside open sessions only, always starting OFF without remembering the last choice in the New Session modal.

- **(6094)=ok — Independent toggle card in left `Modes & Workflow` column, immediate live effect, top-level leads only, T0 additive surfaces, component reuse:**
  - Place as an independent toggle card at the bottom of the left `modes` column (`모드 · 워크플로`), below the Whiteboard-only / nested Sidecar block, in both the Unified Session Controls popover/modal and the New Session modal.
  - Works independently of `whiteboard_only`: when pre-router is ON and `whiteboard_only` is OFF, explore routing (`explore_new` / `explore_reuse`) works normally while sidecar linkage remains conditionally active only when `whiteboard_sidecar` (and therefore `whiteboard_only`) is enabled.
  - Immediate effect without session restart (excluded from `RestartKey`; no restart badge or pending-restart prompt).
  - Scoped to top-level interactive conversation leads only (hidden in UI and rejected with 403 for child, companion, or non-lead sessions).
  - Reuse existing Unified Session Controls UI components and `.d-sc-*` styling (no separate HTML mockup required).
  - Update all 11 locale tables (`internal/wsi18n/tables/*.json`) and replace the deferred hidden-slot assertions in `session-controls.browser.cjs:306-307` and `new-session-modal.browser.cjs:132,484`.

- **(6095) [technical] Remove the obsolete global-gate helper (auto-confirmed from fact-populator decision gap):** Remove `wsconfig.UserMessagePreRouterEnabled` after replacing its three runtime callers. Migrate all helper-based test assertions to session state or direct legacy config inspection as appropriate. Keep the declared key, config scalar, registry and catalog for compatibility under (6092). Rejected: retaining an unused routing helper solely for tests, which would invite accidental restoration of global gating.

- **(6096) [announced] Preserve existing Antigravity isolation and fail-open behavior (auto-confirmed from fact-populator decision gap):** Keep the mode and tiny model support available without a harness-specific UI exclusion. Preserve the existing isolated-worker admission guard and fallback to Lead when isolation is unavailable; expanding explorer authority is outside this migration. Citation: `261216-feat-user-message-ephemeral-pre-router` Phase 1 Result and its safety/isolation invariants; `agents-plugin-tool/internal/wsagent/router_silent.go:148-165`. These existing constraints rule out treating the tiny model default alone as proof of safe explore execution.

- **(6097) [technical] Block unsupported Claude import selections (auto-confirmed reviewer autonomous issue):** Extend the existing `session-controls-draft.ts` `importBlocked` guard to include enabled pre-router mode. Rejected: silently dropping the selected mode through the separate import schema. This follows the existing unsupported-mode import guard without extending the import API.

- **(6098) [technical] Preserve the mode through clone and move (auto-confirmed reviewer autonomous issue):** Copy `Record.UserMessagePreRouter` into the `LeadOptions` constructed by `createMigratedLead`. Coordinate with `261218-feat-session-inplace-clone-and-llm-compaction` on that shared path. Rejected: resetting a copied session mode to the first-use default; first-use OFF applies to new unsaved selections, while migration preserves source modes.

- **(6099) [technical] Validate boolean presence on both create schemas (auto-confirmed reviewer autonomous issue):** Use presence-aware raw JSON validation on both creation request types, add the field to the strict permission-create allowlist, and reject it on worker creation. Rejected: decoding a plain boolean directly, which accepts JSON null as false and loses the required type distinction.

- **(6100) [announced] Preserve the existing closed-lead 409 response (auto-confirmed reviewer autonomous issue):** Include and test HTTP 409 for a closed lead in the live toggle contract. Citation: (6094) reuses the existing WhiteboardOnly mutation pattern; `internal/wsagent/whiteboard_only.go` and `internal/wsagent/http.go` `writeAgentHTTPError` preserve its conflict classification. Rejected: omitting the existing closed-session conflict from the documented errors.

- **Compatibility Tier: T0 (transparent across 0.55.x patch releases):**
  - *Session `Record` / SQLite / `agent.json` & `State` JSON:* Additive top-level `omitempty` JSON fields on `wsagent.Record` (`internal/wsagent/record.go:84-95`, persisted via `runner_meta.go:92-126` & `wsmeta/records.go:270-298`) and `wsagent.State` (`internal/wsagent/runner_state.go:114-122`). Old binaries ignore unknown JSON members; new binaries treat omitted fields as `false` (default OFF).
  - *Live toggle HTTP endpoint:* Dedicated route `POST /s/<id>/pre-router` mirroring `POST /s/<id>/whiteboard-only` (`internal/wsdashboard/whiteboard_only_route.go:1-90`) with `DisallowUnknownFields` rather than mutating existing strict endpoints (`whiteboard_only_route.go:23-38`, POST /agents/leads/permission at `wsagent/http.go:297`). Old clients never call it; new UI talking to an old daemon treats 404/unadvertised capability as unsupported and hides/degrades cleanly.
  - *New Session create HTTP endpoint (`POST /agents/leads`):* Optional additive boolean field `user_message_pre_router` gated on an additive `SupportHarness.UserMessagePreRouter` capability boolean (`internal/wsagent/support.go:347-403`, mirroring `WhiteboardSidecar`). Old daemons omit the capability flag (`false`), so new frontends omit the create field when talking to old daemons (avoiding strict rejection on POST /agents/leads/permission; native POST /agents/leads is permissive: `agents-plugin-tool/internal/wsagent/http.go#L291-L298`, `#L769-L798`), and new daemons default omitted `user_message_pre_router` from old clients to `false`.
  - *Global config key retirement:* Existing config files containing `"agent.user_message_pre_router"` load and preserve unknown keys cleanly (`internal/wsconfig/config.go:41-58`, `ram_snapshot.go:208-219`, `tiny_test.go:176-229`); keeping the key declared in `config_registry.go` with catalog `surface: "deprecated"` keeps old `config.tune` / `config.get` / `config.list` callers working (`server_dispatch_config.go:60-72`, `dashboard_settings_ui_catalog_test.go:192-247`) while removing the toggle from the Settings UI and disabling its runtime effect.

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

- **Implementation Conventions manuals to read before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/config-settings-ui.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Unified test wait criteria:** Every new or modified Go/JS/Playwright test must comply with `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` (no raw `time.Sleep`, fixed `page.waitForTimeout`, or unbaselined waits; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass).
- **Mid-session OFF semantics:** Toggling pre-router OFF mid-session prevents new classifications and rejects any in-flight `Admit()` / `admitBoard()` call so the user message fails open onto the normal Lead path. Do not destructively tear down already-accepted work or add speculative roster-kill side effects beyond the fail-open admission guard.
- **Asset & catalog parity:** After TypeScript edits under `agents-plugin-tool/frontend/src/`, rebuild generated dashboard assets (`node agents-plugin-tool/frontend/build.mjs`) and verify `session_controls_asset_test.go`, `dashboard_settings_ui_catalog_test.go`, `config_transfer_audit_test.go`, `settings_description_digest_test.go`, and `wsi18n/keys_test.go` all pass across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
- **No Antigravity exclusion:** Keep Antigravity supported alongside other harnesses (`wsconfig/tiny.go:92-102` defaults to `gemini-4-hydrogen`). This proves tiny model selection only; explorer admission requires native-tool isolation (`agents-plugin-tool/internal/wsagent/router_silent.go#L147-L161`). The predecessor Phase 1 Result records Agy fail-open to Lead. Preserve that safety boundary under (6096); broader explore execution is out of scope.
- **Migration coordination:** `261218-feat-session-inplace-clone-and-llm-compaction` shares `session_migration_seed.go` and the migrated LeadOptions copy. Preserve the mode when reconciling either landing order under (6098); this is coordination, not a hard landing prerequisite.
- **Shared-file coordination note:** Held workflow-mode tickets (`261218-feat-workflow-mode-registry-and-scoped-config`, `261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui`) touch `config_registry.go`, `dashboard-settings-catalog.json`, `config_transfer_audit_test.go`, and `wsi18n/tables/*.json`; keep edits minimal and localized to `agent.user_message_pre_router` and the new `js.controls.*` keys.

## Prior Art

- **Per-session mode persistence & live toggle:** `WhiteboardOnly` / `BoardSidecarEnabled` in `internal/wsagent/record.go:84-95`, `runner_state.go:114-122,298-303`, `runner_conv_state.go:110-118,287-317`, `whiteboard_only.go:112-186`, `board_sidecar_settings.go:12-75`, and `internal/wsdashboard/whiteboard_only_route.go:1-90`.
- **Capability advertisement & create-time options:** `SupportHarness.WhiteboardSidecar` in `internal/wsagent/support.go:347-403`, `LeadOptions` in `runner_create.go:59-153,470-497`, and `POST /agents/leads` handling in `internal/wsagent/http.go:178-196,291-339`.
- **Shared session-controls console & New Session draft:** `frontend/src/lib/session-controls{,-panel,-draft,-live}.ts`, `assets/dashboard-session-controls.css`, `assets/dashboard-new-session.js`, `assets/rail.js:1166-1182`, `assets/dashboard-whiteboard-only.js`, and `assets/dashboard.tmpl:460`.
- **T0 Settings UI key retirement:** `surface: "deprecated"` catalog rule in `ai-docs/manuals/config-settings-ui.md:66-67` and `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go#L192-L247`.

## Verified Retirement Inventory

- `agents-plugin-tool/internal/wsconfig/tiny.go#L20-L25` defines `UserMessagePreRouterEnabled`; the three runtime callers are the Phase 1 cutover sites. Other references are assertions in `internal/mcp/tiny_test.go`, `internal/wsconfig/tiny_test.go`, `internal/wsagent/tiny_test.go`, `internal/wsagent/alarms_lifecycle_test.go`, and `internal/wsagent/alarms_watcher_integration_test.go` (reproduce with `rg -n UserMessagePreRouterEnabled agents-plugin-tool`). Retire the helper under (6095); retain legacy scalar/reopen assertions via direct config inspection, and migrate routing assertions to session state.
- `ItemAgentUserMessagePreRouter` remains declared in `internal/wsconfig/scope.go#L200-L201`, registered global-only at line 400, and cataloged through `internal/mcp/config_registry.go#L282-L289` and `#L817-L826`. These are compatibility surfaces under (6092), separate from live session gating.

## Verified Relations

| stem | relation | status | evidence / constraint |
|---|---|---|---|
| 261216-feat-user-message-ephemeral-pre-router | blocker | done | All three Results present; (6092) supersedes global opt-in; retain isolation and fail-open invariants. |
| 261217-feat-unified-session-controls-panel | blocker | done | Phase 1 Result a5e01a6ada; (6094) supersedes hidden-slot deferral. |
| 261216-feat-whiteboard-sidecar-agent | related | done | Router predecessor blocked-by closure verified; both executor Results present. |
| 261218-feat-session-inplace-clone-and-llm-compaction | related | ready | Shared createMigratedLead option-copy path only; preserve source mode under (6098), coordinate without a hard prerequisite. |
| 261218-feat-workflow-mode-registry-and-scoped-config | related | ready | Shared files only; operational hold is not a directory status. |
| 261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui | related | ready | Shared files only; its prerequisite chain does not block this independent change. |

## Prior Decisions

- 261217-feat-unified-session-controls-panel (2026-12-18, commit): "unify session controls panel across rail, composer, and hiring" — bearing: supports
- 261216-feat-user-message-ephemeral-pre-router (2026-12-17, commit): "strict T0, off by default" — bearing: constrains
- d610b5b290 (2026-12-17, commit): "Keep the original inbox path authoritative on uncertainty." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsagent, wsdashboard, mcp, frontend/src/lib/session-controls*.ts and eleven locale tables under agents-plugin-tool. |
| scope.surface | cross-module | Record, State, SupportHarness, HTTP create/toggle contracts and dashboard controls. |
| scope.new_public_symbol | yes | UserMessagePreRouter fields and SetUserMessagePreRouter in Phase 1. |
| scope.new_type_contract | yes | Optional user_message_pre_router and revision JSON, capability advertisement and POST /s/<id>/pre-router. |
| scope.test_surface | existing | Existing router tests, frontend/src/lib/session-controls-{panel,draft,live}.test.ts and internal/wsdashboard/testdata/session-controls.browser.cjs; new filenames not mandated. |
| complexity.reuse_points | confirmed | SetWhiteboardOnlyState, parseWhiteboardOnlyRequest, SupportHarness.WhiteboardSidecar, panel/draft/live modules and deprecated catalog pattern in internal/mcp/dashboard_settings_ui_catalog_test.go#L192-L247. |
| complexity.side_effect_risk | high | Live flag changes classification and admission while input and sidecar work may be in flight. |
| risk.correctness | high | Persistence, OFF fail-open, revisions and capability-gated creates must agree. |
| risk.fit | moderate | Independent mode card reuses split console across composer, rail and New Session modal. |
| risk.test | high | Admission races, legacy round trips, browser synchronization and eleven locales require coverage. |
| risk.security_or_contract | high | Lead eligibility, explorer isolation, strict permission creates and legacy config calls must remain compatible. |

## Phases

### Phase 1: Migrate Pre-Router Toggle to Per-Session Mode Across Backend, Console UI, New Session Modal, and Global Settings Retirement

Implement the end-to-end migration from global `agent.user_message_pre_router` to a per-session mode across persistence, runtime gating, HTTP APIs, Unified Session Controls, New Session modal, Settings UI retirement, 11-locale translations, and verification suites.

#### 1. Backend persistence, state projection, and runtime gating

- **Record & State additive fields (T0):**
  ```go
  // internal/wsagent/record.go (on Record)
  UserMessagePreRouter bool `json:"user_message_pre_router,omitempty"`

  // internal/wsagent/runner_state.go (on State)
  UserMessagePreRouter    bool  `json:"user_message_pre_router,omitempty"`
  UserMessagePreRouterRev int64 `json:"user_message_pre_router_rev,omitempty"`
  ```
  Project into `AgentRecordSnapshot` (`runner_meta.go`), `wsdashboard` page view / template attributes (`pageview.go`, `pageview_session.go`, `page_reader.go`, `agent_sessions.go`, `registry.go`, `assets/dashboard.tmpl`), and `SupportHarness`:
  ```go
  // internal/wsagent/support.go (on SupportHarness, populated for lead registrations)
  UserMessagePreRouter bool `json:"user_message_pre_router,omitempty"`
  ```
- **Live mutation operation (mirroring `SetWhiteboardOnly`):**
  - Add a runner operation (`SetUserMessagePreRouter` / `commitUserMessagePreRouter` with monotonic revision counter) guarded identically to `whiteboard_only.go:162-166`: allow only top-level interactive conversation leads (reject non-lead, companion, or child sessions with 403; unknown session with 404, closed lead with 409), persist via existing `writeRecord` -> `persistAgentRecord` path, bump rev, and trigger UI republication (`changed(false)`).
- **Dedicated HTTP toggle route (mirroring `/s/<id>/whiteboard-only`):**
  ```text
  POST /s/<id>/pre-router
  Request:  {"user_message_pre_router": true | false}   // DisallowUnknownFields + single-field + trailing-data check
  Response: 200 {"user_message_pre_router": <bool>, "user_message_pre_router_rev": <int64>}
  Errors:   400 (malformed / extra / missing field), 403 (non-top-level-lead / companion / child), 404 (unknown session), 405 (non-POST), 409 (closed lead)
  ```
  Wire in `internal/wsdashboard/page_routes.go` alongside `/s/<id>/whiteboard-only`.
- **Create-time option on `POST /agents/leads` and `POST /agents/leads/permission`:**
  - Add the optional `user_message_pre_router` field to both creation request types (`leadRequest` and `leadPermissionRequest`) and the strict permission-create allowlist. Parse with presence-aware `json.RawMessage` validation (mirroring `whiteboard_sidecar` at `internal/wsagent/http.go:97-109`): omitted means false; explicit null, strings, numbers, arrays, and objects return 400. Pass the validated bool into `LeadOptions.UserMessagePreRouter`; reject this field on worker creation under (6099).
  - Default to `false` when omitted; reject on non-top-level / worker creates (403/400 matching `whiteboard_sidecar` rules at `runner_create.go:141-153` and `http.go:325-339`).
  - Initialize `rec.UserMessagePreRouter = lead.UserMessagePreRouter` in `runner_create.go:470-497`.
  - Allow independent creation with `whiteboard_first: false` and `user_message_pre_router: true` (unlike `whiteboard_sidecar`, pre-router does NOT require `whiteboard_only`).
- **Clone/move preservation:** In `internal/wsagent/session_migration_seed.go` `createMigratedLead`, copy `src.UserMessagePreRouter` into the explicitly constructed `LeadOptions` under (6098). Verify both ON and OFF survive clone and move, coordinating with the related in-place-clone ticket.
- **Runtime gating cutover:**
  - Replace all three `wsconfig.UserMessagePreRouterEnabled(...)` checks with live per-session `Record.UserMessagePreRouter` reads:
    1. `internal/wsagent/router_classifier.go:22` (`classify()` — read from the target conversation/lead's live record)
    2. `internal/wsagent/router.go:76` (`pageRoute.Admit()` — re-check `p.c` live record)
    3. `internal/wsagent/router_board.go:204` (`admitBoard()` — re-check `b.lead` live record)
  - Remove obsolete `wsconfig.UserMessagePreRouterEnabled` from `internal/wsconfig/tiny.go` under (6095), migrate every remaining helper-based assertion listed in Verified Retirement Inventory, and verify `rg -n UserMessagePreRouterEnabled agents-plugin-tool` finds no remaining references. Preserve declared legacy config surfaces and direct read/write/reopen tests.
  - Preserve the isolated-worker admission guard and Lead fallback under (6096); test Antigravity mode visibility/tiny selection independently of explorer isolation availability.
  - Verify `exploreTargets` runs independently of `WhiteboardOnly` while `boardTargets` remains gated on `lead.BoardSidecarEnabled` (`router_board.go:92-95`).
  - Update existing Go router/tiny/alarm tests (`wsagent/router_test.go`, `wsagent/tiny_test.go`, `wsagent/alarms_*_test.go`, `mcp/router_explore_test.go`, `mcp/whiteboard_router_test.go`, `mcp/tiny_test.go`, `wsconfig/tiny_test.go`) to configure per-session `UserMessagePreRouter` where they test routing behavior, while keeping legacy config-file preservation tests intact.

#### 2. Global Settings UI retirement (T0)

- In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`: change the `agent.user_message_pre_router` entry (`:44`) to `"surface": "deprecated"` so the Settings UI no longer renders a global pre-router toggle. Keep `agent.tiny` (`:45`) visible unchanged.
- In `agents-plugin-tool/internal/mcp/config_registry.go` (`:282-289,817-826`): keep `agent.user_message_pre_router` declared so old `config.tune`/`config.get`/`config.list` callers and existing config files stay strictly T0, and update its description to document that it is deprecated and superseded by per-session Session Controls (no runtime effect). Keep `config_transfer_audit_test.go`, `dashboard_settings_ui_catalog_test.go`, and `settings_description_digest_test.go` synchronized and green.

#### 3. Unified Session Controls UI, New Session modal, and 11 locales

- **Layout sketch (reusing existing `.d-sc-*` components, no separate HTML mockup):**
  ```text
  Left column: Modes & Workflow (모드 · 워크플로)
  ┌──────────────────────────────────────────────────────┐
  │ [toggle] Whiteboard only                             │
  │   └─ [toggle] Whiteboard sidecar (nested sub-row)    │
  ├──────────────────────────────────────────────────────┤
  │ [toggle] User-message pre-router   (independent card)│
  │          Hint: fast classify & explore routing;      │
  │          sidecar link activates when sidecar is on   │
  └──────────────────────────────────────────────────────┘
  ```
- **Shared TypeScript console (`agents-plugin-tool/frontend/src/lib/session-controls*.ts`):**
  - Add `userMessagePreRouter` to `Selections` and `ControlKey` (`session-controls.ts:3-14`), and **exclude** it from `RestartKey` (`Exclude<ControlKey, "whiteboardOnly" | "whiteboardSidecar" | "userMessagePreRouter" | "hiring">`) so toggling never triggers a restart badge or pending-restart banner.
  - Render the independent toggle card (`data-control="user_input_router"` or `data-control="userMessagePreRouter"` — pick one canonical attribute and cover it consistently in panel/browser tests) at the bottom of the left `modes` column in `session-controls-panel.ts`, hidden when the session is not a top-level interactive lead or when `SupportHarness.UserMessagePreRouter` is false.
  - Keep toggling completely independent of `whiteboardOnly` (never clamp pre-router off when `whiteboardOnly` turns off).
  - In `session-controls-draft.ts`: initialize `userMessagePreRouter: saved.userMessagePreRouter === true` (strict default **OFF** on first use), persist in `ws.dashboard.newSession` on successful 201 create (`assets/dashboard-new-session.js:792-799`), and include in `WsRail.leadBody` (`assets/rail.js:1166-1182`) only when capability is advertised (or omit on unsupported daemons for T0 safety).
  - Extend `session-controls-draft.ts` `importBlocked` to reject Claude import while `userMessagePreRouter` is enabled under (6097). Preserve the selection and show the existing unsupported-import feedback; do not silently omit it or widen the Claude import API.
  - In `session-controls-live.ts`: wire optimistic toggle + rev reconciliation against `POST /s/<id>/pre-router` (mirroring `whiteboard-only` at `:199-253`), syncing across composer popover, rail menu, and session state updates without restart.
- **Translations & bundle build:**
  - Add localized label and hint strings for the new Session Controls toggle across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), keeping any deprecated settings description digest in sync.
  - Compare desktop/narrow composer, rail and New Session captures side by side against existing approved references `ai-docs/assets/mockups/261217/session-controls-panel-layouts/index.html` and `ai-docs/assets/mockups/261217/session-controls-unified/index.html` (predecessor Visual References and Result), recording the intended added-card delta. No new mockup under (6094).
  - Rebuild `assets/generated/` via `node agents-plugin-tool/frontend/build.mjs`.

#### 4. Verification

- **Go unit, route, HTTP, catalog, i18n, and compatibility tests:**
  - `wsagent`: Record persistence/reload, State projection, `SetUserMessagePreRouter` top-level/403 guards, both creation routes omitted/true/false/null/non-boolean and worker-rejected cases, clone/move ON/OFF mode preservation, `SupportHarness` forward/backward JSON T0 decode tests, and router runtime tests (`classify`, `Admit`, `admitBoard`) covering ON with `whiteboard_only=false` (explore-only), ON with `whiteboard_sidecar=true` (explore + sidecar), and mid-session OFF fail-open behavior.
  - `wsdashboard`: `POST /s/<id>/pre-router` route tests (200/400/403/404/405/409 + `DisallowUnknownFields`) and `session_controls_asset_test.go`.
  - `mcp`: `dashboard_settings_ui_catalog_test.go` (`surface: "deprecated"` hidden from Settings UI while `agent.tiny` stays visible) and `settings_description_digest_test.go`.
  - `mcp` & `wsconfig` & `wsi18n`: `config_transfer_audit_test.go`, legacy `config.tune` / config-file T0 preservation tests and `wsi18n/keys_test.go`. Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` in `internal/wstestutil` (`testwait_guard_test.go:98`, `wstestutil_test.go:206`).
- **Frontend & Playwright browser verification:**
  - TypeScript unit tests (`frontend/src/lib/session-controls-{panel,draft,live}.test.ts`) and `wsdashboard/new-session.test.js` + `npm run --prefix agents-plugin-tool/frontend verify` (`agents-plugin-tool/frontend/package.json`).
  - Browser tests (`session-controls.browser.cjs`, `new-session-modal.browser.cjs`, `session_controls_browser_test.go`, `new_session_modal_browser_test.go`): replace the prior deferred hidden-slot assertions (`session-controls.browser.cjs:306-307`, `new-session-modal.browser.cjs:132,484`) with active assertions verifying card placement in left `modes` column, independent toggling when `whiteboard_only` is OFF, zero restart prompt, New Session modal default-OFF and last-choice persistence, Claude import blocked when the selected pre-router is ON with the selection retained, hidden state for non-lead/unsupported daemons, and absence of the global toggle in Settings UI.

### Result (bac19a7e35) - 2026-12-19

Phase 1 landed in `ea967fea00473f3b4a112247db550a6f746b5b59..bac19a7e350b7a19053dce920f18746eb8e22116`
(16 commits, 77 files, +2778/-247).

The pre-router defaults off for each top-level interactive lead. Clone and move
preserve the choice. The composer and rail share live updates without a restart
or a whiteboard-only dependency. New Session remembers the choice after a
successful create and retains it when blocking an unsupported Claude import.
All 11 locales include the control and its guidance.

- The toggle requires a local viewer and a same-origin request because it can
  dispatch workers. It has its own revision and leaves LAN whiteboard controls
  unchanged. Opting out before admission preserves the original input for the
  lead. Already accepted work can finish.
- Exploration works with whiteboard-only off. Board requests require both
  whiteboard-only and the sidecar because the stored sidecar flag can outlive
  whiteboard-only mode.
- Global Settings hides `agent.user_message_pre_router`. The deprecated T0
  scalar remains readable and writable for legacy clients with no runtime
  effect. `agent.tiny` remains visible.

**Verification**

- 291 Go tests passed across seven packages, including the wait ratchet and
  Windows static guards. All 20 focused `wsagent -race` tests passed. The
  projection test now inspects the rendered trigger and live region separately
  to exclude attribute names in inline JavaScript.
- The frontend build produced 93 bundles, with one existing size warning for
  `remote-chat.mjs` (1.1 MB). Package generation and
  `python3 scripts/generate-package-assets.py --check` passed.
- `npm run --prefix frontend verify` passed, including the JS wait ratchet.
  All three compact Chromium cases excluded by the Node runner passed
  separately with Playwright enabled.
- All three Go browser suites passed (`TestSessionControlsBrowser`,
  `TestNewSessionModalBrowser`, `TestPreRouterSettingsBrowser`). The separate
  Settings test verifies the row and search result are absent and
  `agent.tiny` remains visible. The baseline-identical
  `settings-production.browser.cjs` still has stale adapter counts and
  expects the deprecated `workflow.profile` control.
- Six side-by-side comparisons of desktop and narrow composer, rail and New
  Session captures matched [Layout B](../../assets/mockups/261217/session-controls-panel-layouts/index.html)
  and the [unified controls](../../assets/mockups/261217/session-controls-unified/index.html)
  with the intended independent mode card, hint and active chip. At 390 × 844,
  the rail control was visible after scrolling the menu.

**Review**

Lead-independent R1 was CLEAR in `0c60bbb1-01-findings.md`. The uncapped
`:large` correctness, fit, test and performance reviewers recorded four clean
read-only receipts for the exact code range above. No Critical or Important
findings remain. The lead accepted two Minor test follow-ups.

- **PR-T01** — In `frontend/src/lib/session-controls-pre-router.test.ts:224`,
  assert that an older read carrying a newer mode revision updates the mode
  and revision while unrelated stale fields remain ignored.
- **PR-T02** — In `internal/wsdashboard/testdata/pre-router-settings.browser.cjs:8`,
  call the shared `applyDefaultTimeouts(page)` after creating the page.


## Resolution (2026-12-19)

Phase 1 implemented, verified, and cleared by lead-independent uncapped 4-lens :large review (ea967fea00473f3b4a112247db550a6f746b5b59..bac19a7e350b7a19053dce920f18746eb8e22116, 4 clean read-only receipts; Minor follow-ups PR-T01 and PR-T02 recorded).
