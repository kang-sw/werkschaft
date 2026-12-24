---
title: "새 세션 생성 시 단독 세션 워크플로 모드 선택 및 오버라이드 배지"
related:
  261218-epic-workflow-mode-vanilla-and-registry: extends four-tier workflow.mode config and launch pinning with per-session creation choice and override badge
blocked-by:
  - 261224-refactor-split-wsagent-create-tools-startup-wave2
  - 261224-refactor-split-frontend-ts-wave2-batch3
  - 261224-refactor-split-dashboard-css-ticketmap-board-rail-wave2
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: b004f4bb5f50ae8c
completed: 2026-12-24
---
# Per-Session Workflow Mode Selector at Session Creation and Override Badge

## Background

Werkschaft already implements four-tier `workflow.mode` resolution (`session > project > repo > global > builtin`), single-capture launch pinning, `vanilla` MCP tool hiding with slim manual delivery, `ParentWorkflowMode` deny-only child inheritance, compaction/resume persistence, and per-session key isolation across sibling leads sharing a worktree (`261218-epic-workflow-mode-vanilla-and-registry`).

However, when working inside a `wsflow` repository, a user cannot spin up a single `vanilla` sidecar session (for example, for video production or ad-hoc non-software work) in one step from the New Session modal:
- Neither the New Session modal (`dashboard-new-session.js`) nor the lead-creation endpoints (`POST /agents/leads` and `POST /agents/leads/permission`) accept an optional per-session `workflow_mode`.
- Users have no visual indicator on the session header or left session rail distinguishing a `vanilla` sidecar session from ordinary `wsflow` sessions in the same workspace.
- Worktree Squad Leader election (`internal/wsdashboard/squad.go`) currently ignores `workflow.mode`, allowing a `vanilla` sidecar sitting above a `wsflow` lead in rail order to be elected Squad Leader despite `vanilla` hiding `wsflow` instructions and tools.

This ticket closes those gaps by adding an optional per-session workflow mode selector at session creation, a subtle override badge on the session header and left rail, and `vanilla` exclusion from Squad Leader election.

## Decisions

- **(6987) Per-session workflow mode selector at creation (`a`, user confirmed 2026-12-24):** Add a per-session workflow mode selector (`Follow workspace default (<effective>)` / `wsflow` / `vanilla`) to the New Session modal and accept an optional `workflow_mode` on `POST /agents/leads` and `POST /agents/leads/permission`. When explicitly selected, persist `workflow.mode` in the new session's `session` scope before first launch so turn-1 launch pinning, slim manual delivery, MCP tool hiding, child subagent inheritance, and resume/compaction persistence apply automatically without affecting sibling sessions in the same worktree. When "Follow workspace default" is selected, omit the override so existing `project > repo > global > builtin` inheritance is preserved unchanged.
  - *Rejected:* Broadening scope to add sidecar folder/worktree picking or stronger filesystem/`AGENTS.md` isolation in this ticket (`(6987)=b`); deferring ticket creation (`(6987)=c`).
- **(6988) Modal reset-on-reopen and session override badge (`a`, user confirmed 2026-12-24):**
  - Always reset the New Session modal's workflow mode selector to **"Follow workspace default"** every time the modal opens (matching `label` reset semantics; never persist explicit overrides in `localStorage`) to prevent accidentally creating subsequent development sessions in `vanilla` mode.
  - Display a subtle mode override badge on both the **session header** and the **left session rail row** only when the session's active/effective workflow mode differs from the workspace's default mode (for example, a `vanilla` sidecar inside a `wsflow` workspace, or vice versa).
  - *Rejected:* Remembering the last picked workflow mode in `localStorage` (`(6988)=b`); omitting the session override badge (`(6988)=c`).
- **(6989) Exclude `vanilla` sessions from Squad Leader election (`a`, user confirmed 2026-12-24):** Exclude sessions whose effective/applied workflow mode is `vanilla` from worktree Squad Leader eligibility (`internal/wsdashboard/squad.go`) and suppress `<ws:squad>` leadership injection for them, ensuring a `vanilla` sidecar in a `wsflow` worktree never steals Squad Leader from `wsflow` sessions.
  - *Rejected:* Keeping mode-agnostic rail-order election (`(6989)=b`); deprioritizing `vanilla` below `wsflow` while still electing `vanilla` when alone (`(6989)=c`).
- **(6990) Standalone placement, Wave 2 `blocked-by:` sequencing, and T0 compatibility (`ok`, user confirmed 2026-12-24):** Track as standalone `feat` ticket `261224-feat-per-session-workflow-mode-selector` (`related:` `261218-epic-workflow-mode-vanilla-and-registry`), sequenced with `blocked-by:` on the 3 directly overlapping Wave 2 `ready/` file-split tickets (`261224-refactor-split-wsagent-create-tools-startup-wave2`, `261224-refactor-split-frontend-ts-wave2-batch3`, `261224-refactor-split-dashboard-css-ticketmap-board-rail-wave2`), classified T0 per `ai-docs/manuals/release-compatibility.md` Row 70.
- **(6991) API wire contract, daemon capability gating, and atomic `CreateLead` session-scope write with rollback (`ok`, user confirmed 2026-12-24):** Add optional `workflow_mode` (`""`/omitted for workspace default, or `"wsflow"` / `"vanilla"` validated via `wsflowmode.IsValid`) to `POST /agents/leads` and `POST /agents/leads/permission`, gated by an additive daemon capability flag mirroring `user_message_pre_router`. Inside `CreateLead`, write `ItemWorkflowMode` to `ScopeSession` after key record creation (`mintLeadWithLaunchCwd`) and before first launch (`startConvWith`), with explicit compensating rollback (unset the newly written session override and clean up a freshly minted non-migration key/session-dir on downstream `CreateLead` failure; never delete a preallocated migration key).
  - *Rejected:* Adding a parallel `Record` field duplicating `ScopeSession` config; sending `workflow_mode` unconditionally to older strict-allowlist daemons without capability gating.
- **(6992) Workspace default discovery and plain-folder `wsflow` disable in New Session modal (`ok`, user confirmed 2026-12-24):** Read the selected workspace's effective default workflow mode (`project > repo > global > builtin`, including plain-folder fallback to `vanilla`) from the existing workspace config snapshot when opening the New Session modal to display the dynamic default label (`Follow workspace default (<effective>)`), and disable the `wsflow` override choice with an explanatory hint on verified non-Git plain folders where `wsflow` always falls back to `vanilla`.
  - *Rejected:* Allowing users to pick a no-op `wsflow` override on verified non-Git plain folders.
- **(6993) Session header and rail override badge projection and non-duplication (`ok`, user confirmed 2026-12-24):** Add additive optional mode-override projection fields to `RailRow` and `SessionView` computed in RAM / at cold runner boundaries (zero extra hot-path disk I/O per `ai-docs/manuals/performance.md`), rendering a compact borderless tonal badge (`ai-docs/manuals/dashboard-style.md` tokens, reusing existing `js.workflow.mode.<id>.badge` i18n keys) on both `#r-head` and the left rail row only when the session's active/effective mode differs from the workspace's default mode, suppressing duplication with the `stale` mismatch banner or non-Git workspace fallback badge.
  - *Rejected:* Displaying a workflow-mode badge on every ordinary session matching the workspace default.
- **(6994) Pattern-following UI reuse without a standalone `/lead-mockup` prototype (`ok`, user confirmed 2026-12-24):** Reuse existing `.ns-modal` segmented-control styling and existing rail/header tonal badge tokens without creating a separate `/lead-mockup` HTML prototype; validate through fast-verification-first gates and targeted UI smoke.
  - *Rejected:* Authoring a standalone `/lead-mockup` HTML prototype before implementation.
- **(6995) Applied-first active mode precedence on launched sessions (`announced`, auto-confirmed from completeness review):** Operationalizing `261218-epic-workflow-mode-vanilla-and-registry` `(5554)` and `workflow_mode_state.go`, use the session's validated `applied` launch mode when started (falling back to `effective` only while never-started pre-launch) for both Squad Leader exclusion and override-badge comparison, so an unapplied config edit never prematurely alters leadership or badge state before rotation.
- **(6996) Per-surface override badge deduplication (`technical`, auto-confirmed from completeness review):** Apply badge-duplication suppression per surface — suppress the `.r-head` / `.tph-id` override badge when the open session's stale mismatch banner (`.bpcard.wmcard`) or workspace fallback state already communicates it, without suppressing the left rail row badge on background sessions solely because another surface shows a banner.
  - *Rejected:* Globally hiding the rail override badge whenever a stale banner is active on the open session.
- **(6997) Hide modal workflow-mode selector when daemon capability is absent and keep additive field naming implementation-scoped (`technical`, auto-confirmed from completeness review):** Hide the New Session modal workflow-mode row (and omit `workflow_mode`) when the daemon `/support/choices` lead catalog does not advertise the capability flag, matching `user_message_pre_router` absence (`dashboard-new-session.js`), rather than rendering an inert disabled control; exact additive JSON/struct identifiers on `SupportHarness`, `AgentSessionMeta`, `RailRow`, and `SessionView` follow surrounding `omitempty`/snake_case conventions during implementation.
  - *Rejected:* Showing a permanently disabled selector row against older daemons lacking the capability.
- **(6998) Restore prior session override on preallocated migration key rollback (`technical`, auto-confirmed from completeness review):** Before writing `ItemWorkflowMode` at `ScopeSession` on a preallocated migration key (`lead.migrationSeed.preallocatedKey`), capture any existing override via `GetOverride`; on downstream `CreateLead` rollback, restore that prior value if present and delete only if previously absent, while never deleting the preallocated key itself.
  - *Rejected:* Unconditionally deleting `ItemWorkflowMode` on a preallocated key that already carried an override.
- **(6999) Direct API `"wsflow"` on plain folders relies on runtime fallback (`announced`, auto-confirmed from completeness review):** Per `261218-epic-workflow-mode-vanilla-and-registry` `(5541)` and `(6992)`, `POST /agents/leads` and `POST /agents/leads/permission` validate `"wsflow"` via `wsflowmode.IsValid` and persist the `ScopeSession` override so existing runtime plain-folder fallback resolves effective mode to `vanilla`; only the New Session modal disables `wsflow` on verified plain folders to avoid no-op UI picks.

## Constraints

- **Existing workflow-mode invariants:** Preserve `session > project > repo > global > builtin` precedence, single-capture launch pinning, `ParentWorkflowMode` deny-only child inheritance, compaction/resume persistence, and sibling-session isolation in the same worktree (`261218-epic-workflow-mode-vanilla-and-registry`).
- **Release compatibility:** T0 forward/backward safe per `ai-docs/manuals/release-compatibility.md` (Row 70); omitting `workflow_mode` preserves legacy creation payloads unchanged, and the New Session selector gates transmission on the additive daemon capability flag. Update `ai-docs/manuals/release-compatibility.md` matrix if a new additive wire/capability entry is recorded.
- **Performance:** Follow `ai-docs/manuals/performance.md` — zero extra hot-path disk or SQLite I/O on dashboard or rail reads; derive workspace-default comparison and override projection in RAM / at runner cold boundaries.
- **UI, frontend, and i18n standards:** Follow `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, canonical CSS tokens), `ai-docs/manuals/frontend-authoring.md`, and `wsi18n` locale parity across all shipped locales (`TestEveryEnglishKeyIsUsed`).
- **Testing standards:** Follow `ai-docs/manuals/testing.md` (unified wait criteria, OS/CI parity guards) and fast-verification-first frontend policy (do not run unfiltered `go test -tags browser ./internal/wsdashboard` per ticket).
- **Wave 2 file-split sequencing:** Implementation is `blocked-by:` `261224-refactor-split-wsagent-create-tools-startup-wave2` (`runner_create.go`), `261224-refactor-split-frontend-ts-wave2-batch3` (`workflow-mode-ui.ts`), and `261224-refactor-split-dashboard-css-ticketmap-board-rail-wave2` (`dashboard-rail.css`).
- **Out of scope (confirmed via `(6987)=a`):** Separate sidecar folder/worktree creation inside the New Session modal and suppressing native CLI harness discovery of repository `AGENTS.md` files in the shared worktree.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261224-refactor-split-wsagent-create-tools-startup-wave2 (2026-12-24, Decisions): "Pure mechanical zero-behavior-change same-package split (T0 transparent): runner_create.go splits into runner_create.go and runner_create_flow.go." — bearing: constrains
- 261224-refactor-split-frontend-ts-wave2-batch3 (2026-12-24, Decisions): "workflow-mode-ui.ts splits into frontend/src/lib/workflow-mode-ui-core.ts and workflow-mode-ui.ts preserving all public exports and window.WsWorkflowModeUI." — bearing: constrains
- 261224-refactor-split-dashboard-css-ticketmap-board-rail-wave2 (2026-12-24, Decisions): "Split dashboard-rail.css verbatim at L345/L346 into dashboard-rail.css and dashboard-rail-tree.css (<= 30,720 B each, T0 transparent)." — bearing: constrains
- 28437ee0a5 (2026-12-23, commit): "Capture target at acceptance into durable top-level intent plus PendingCompaction mirror; stage stamps across startOnSlot until settled." — bearing: supports
- 261218-epic-workflow-mode-vanilla-and-registry (2026-12-23, Decisions): "One captured launch target across prompt, tools, and applied stamp (5554); separate plain-folder fallback and git-backed rotation acceptance (5553)." — bearing: constrains
- 261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree (2026-12-14, Decisions): "Index.projectRows stays uncached while reducing per-row cost; preserve zero extra hot-path disk I/O on dashboard rail renders." — bearing: constrains
- 261212-feat-worktree-squad-leader-and-star-deprecation (2026-12-13, commit): "Squad Leader badge renders strictly from authoritative RailRow.SquadLeader in every worktree regardless of Parallel Worktree Mode." — bearing: constrains
- 75844bf69b (2026-12-13, commit): "Elect worktree squad leaders in memory preserving the exported SquadFor, SetSquadChanged, SquadView and SquadAttr spine." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent (http.go, runner_create.go, support.go, support_answers.go, workflow_mode_state.go, squad.go), internal/mcp (agent_keys.go), internal/wsdashboard (squad.go, agent_sessions.go, pageview.go, pageview_rail_row.go, pageview_session.go, page_reader.go, assets/dashboard-new-session.js, rail.js, dashboard.tmpl, dashboard.css, dashboard-rail.css), internal/wsi18n/tables (11 locales), frontend/src (workflow-mode-ui.ts, lib/session-controls-draft.ts), and ai-docs/manuals/release-compatibility.md |
| scope.surface | cross-module | Spans wsagent HTTP lead-creation and launch-pin state, mcp AgentKeyStore session overrides, wsdashboard Squad Leader election and RailRow/SessionView projections, frontend TS/classic JS New Session modal and badges, and wsi18n 11-locale tables |
| scope.new_public_symbol | yes | LeadOptions.WorkflowMode, additive SupportHarness capability field, additive AgentSessionMeta/RailRow/SessionView workflow-mode override fields, and new wsi18n keys |
| scope.new_type_contract | yes | Additive optional workflow_mode field on POST /agents/leads and POST /agents/leads/permission, additive daemon capability flag on /support/choices, and additive optional override projection fields on AgentSessionMeta, RailRow, and SessionView |
| scope.test_surface | existing | Extends existing Go/Node/TS suites in internal/wsagent (permission_http_test.go, support_test.go, workflow_mode_*_test.go, squad_test.go), internal/wsdashboard (squad_test.go, workflow_mode_state_test.go, rail_rows_test.go, new-session.test.js), internal/wsi18n (keys_test.go), internal/frontendcontract, and frontend/src/workflow-mode-ui.test.ts |
| complexity.reuse_points | confirmed | Reuses wsflowmode.IsValid, wsconfig.ItemWorkflowMode/ScopeSession via sessionConfigAdapter, user_message_pre_router SupportHarness capability pattern, WsRail.leadBody, .ns-modal segmented-control CSS, WsWorkflowModeUI snapshot helpers, and js.workflow.mode.<id>.badge i18n keys |
| complexity.side_effect_risk | moderate | CreateLead writes ScopeSession overrides before startConvWith and must roll back freshly minted keys without touching preallocated migration keys; Squad Leader election changes active worktree leadership when vanilla leads sit above wsflow leads |
| risk.correctness | moderate | Coordinating pre-launch session override persistence, rollback safety, plain-folder fallback vs explicit-vanilla modal disabling, RAM-only override projection without hot-path I/O, and non-duplication with stale banner and fallback badge |
| risk.fit | moderate | Intersects 3 Wave 2 file-split tickets (runner_create.go, workflow-mode-ui.ts, dashboard-rail.css) declared in blocked-by plus cross-package wsagent/mcp/wsdashboard/frontend seams |
| risk.test | moderate | Requires deterministic Go HTTP/CreateLead/rollback/squad/projection tests, 11-locale TestEveryEnglishKeyIsUsed parity, frontend verify/contract checks, and targeted New Session / badge UI smoke |
| risk.security_or_contract | moderate | Strict decodeLeadRequest allowlist requires capability-gated wire transmission for T0 compatibility, and CreateLead rollback must never delete preallocated migration keys or leak vanilla mode onto sibling leads |

## Phases

### Phase 1: Per-session workflow mode selection at creation, override badge, and Squad Leader exclusion

1. **Lead creation API, capability flag, and atomic `CreateLead` session-scope persistence:**
   - Advertise an additive daemon capability flag on `SupportHarness` (`agents-plugin-tool/internal/wsagent/support.go`, `support_answers.go`, mirroring `user_message_pre_router`) indicating `POST /agents/leads` and `POST /agents/leads/permission` support optional `workflow_mode`.
   - Accept optional `workflow_mode` in `leadRequest` and `decodeLeadRequest` allowlist (`agents-plugin-tool/internal/wsagent/http.go`, `POST /agents/leads` and `POST /agents/leads/permission`) -> `LeadOptions.WorkflowMode`:
     - `""` (omitted): preserve existing workspace/project/repo/global inheritance unchanged.
     - `"wsflow"` or `"vanilla"`: normalize and validate via `wsflowmode.IsValid`; reject unknown values with HTTP 400 before side effects. Direct API callers passing `"wsflow"` on a plain folder still persist the override and rely on existing runtime fallback to `vanilla` (`(6999)`).
   - Expose `wsconfig.SessionWriter` (`SetOverride`/`DeleteOverride`, delegating to `sessionConfigAdapter`) on `AgentKeyStore` (`agents-plugin-tool/internal/mcp/agent_keys.go`, which currently implements `wsconfig.SessionReader` via `GetOverride`) and wire rollback cleanup as needed.
   - Inside `CreateLead` (`agents-plugin-tool/internal/wsagent/runner_create.go` / post-Wave-2 `runner_create_flow.go`), after the lead key record is minted (`mintLeadWithLaunchCwd` / existing key record) and before first launch (`startConvWith`), capture any prior `ScopeSession` `ItemWorkflowMode` value on a preallocated migration key (`(6998)`), then write `ItemWorkflowMode` at `ScopeSession` for the new session key so turn 1 captures the chosen mode across slim manual delivery, MCP tool hiding/refusal, `ParentWorkflowMode` child inheritance, and resume/compaction provenance while leaving sibling leads in the same worktree unaffected.
   - Add compensating rollback on any `CreateLead` error after writing the session override: restore any prior override value on a preallocated migration key or unset it if newly written (`(6998)`), and clean up a freshly minted non-migration key/session-dir (never delete a preallocated migration key owned by another flow, identified via `lead.migrationSeed.preallocatedKey`).
   - Ensure pre-launch `AgentSessionMeta` / workflow-mode settlement (`workflow_mode_state.go`) reflects the written session override immediately upon creation so header and rail projections are accurate even before the first user message.

2. **Squad Leader exclusion for `vanilla` sessions (`(6989)=a`, `(6995)`):**
   - Update worktree Squad Leader eligibility (`agents-plugin-tool/internal/wsdashboard/squad.go`) to exclude sessions whose active mode — validated `applied` mode once launched, falling back to `effective` pre-launch (`(6995)`) — is `vanilla` (and ensure `<ws:squad>` leadership injection in `agents-plugin-tool/internal/wsagent/squad.go` is not delivered to `vanilla` sessions).
   - Preserve existing `WorkspacePeers` visibility/semantics (`agents-plugin-tool/internal/wsdashboard/session_peers.go`) unless leadership-specific; verify that when a `vanilla` sidecar sits above a `wsflow` lead in the rail, the `wsflow` lead retains Squad Leader, and when only a `vanilla` lead exists in a worktree, no Squad Leader is elected.

3. **New Session modal workflow mode selector (`(6987)=a`, `(6988)=a`, `(6992)`, `(6994)`, `(6997)`):**
   - When opening the New Session modal (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-new-session.js`), read the selected workspace's effective default workflow mode (`project > repo > global > builtin`, including non-Git plain-folder fallback) from the existing workspace config snapshot / `window.WsWorkflowModeUI` (`agents-plugin-tool/frontend/src/workflow-mode-ui.ts` / post-Wave-2 `lib/workflow-mode-ui-core.ts`) state.
   - Render a compact segmented selector row reusing `.ns-modal` / `.ns-hs` styling (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-new-session.css`) with 3 choices:
     - `Follow workspace default (<effective>)` (selected by default on every modal open in `P.open`, matching `labelIn.value = ""` reset semantics; never persisted to `localStorage` `ws.dashboard.newSession`)
     - `wsflow`
     - `vanilla`
   - On verified non-Git plain folders where `wsflow` always falls back to `vanilla`, disable the `wsflow` choice with an explanatory hint/tooltip.
   - Hide the selector row (and omit `workflow_mode` from the POST body) if the daemon does not advertise the capability flag (derived from the `/support/choices` lead catalog via `agents-plugin-tool/frontend/src/lib/session-controls-draft.ts`, `(6997)`).
   - When "Follow workspace default" is selected, omit `workflow_mode` from `WsRail.leadBody` (`agents-plugin-tool/internal/wsdashboard/assets/rail.js`) POST JSON; when an explicit mode is selected, send `workflow_mode: "vanilla" | "wsflow"`.
   - Add localized strings in `agents-plugin-tool/internal/wsi18n/tables/` across all 11 shipped locales (`TestEveryEnglishKeyIsUsed` and `TestWorkflowModeKeysInEveryLocaleTable` in `internal/wsi18n/keys_test.go`).

4. **Session header (`r-head` / `.r-head`) and left rail (`RailRow`) override badge (`(6988)=a`, `(6993)`, `(6995)`, `(6996)`):**
   - Add additive optional (`omitempty`) projection fields to `AgentSessionMeta` (`agents-plugin-tool/internal/wsdashboard/agent_sessions.go`), `RailRow` (`pageview_rail_row.go`, which currently carries no workflow-mode fields), and `SessionView` (`pageview.go`, `pageview_session.go`, `page_reader.go`) derived in RAM / at runner cold boundaries (`workflow_mode_state.go`, zero extra hot-path disk I/O) indicating the session's active mode (`applied` when launched, else `effective` pre-launch per `(6995)`) and whether it overrides/differs from the workspace's default mode (exact additive identifiers follow surrounding conventions per `(6997)`).
   - Render a compact borderless tonal badge (`dashboard-style.md` tokens, reusing `js.workflow.mode.<id>.badge` i18n keys) in both the session header (`r-head` template / `.r-head` `.tph-id` in `dashboard.tmpl` and `dashboard.css`) and the left session rail row (`rrow` in `dashboard.tmpl`, styled in `dashboard-rail.css` / post-Wave-2 `dashboard-rail-tree.css`) ONLY when the session's active mode differs from the workspace's default mode.
   - Suppress badge duplication per surface (`(6996)`): suppress the `.r-head` badge when the open session's `stale` mismatch banner (`workflow-mode-banner.ts`) or workspace fallback indicator already communicates it, and suppress a rail row's badge only on non-Git workspace fallback (`.workflow-mode-fallback` in `workflow-mode-ui.ts`), without hiding rail badges solely because an open session shows a stale banner.
   - Update `ai-docs/manuals/release-compatibility.md` if needed to record the additive T0 capability/wire fields.

5. **Verification boundary:**
   - Go unit & HTTP/runner tests:
     - `POST /agents/leads` and `POST /agents/leads/permission` with `workflow_mode` omitted, `vanilla`, `wsflow`, and invalid values (HTTP 400).
     - Turn-1 `vanilla` capture (slim manual, hidden/blocked `wsflow` MCP tools, `ParentWorkflowMode` child inheritance) while a sibling `wsflow` lead in the same worktree stays `wsflow` and unaffected.
     - `CreateLead` rollback on downstream failure (session override unset, newly minted non-migration key cleaned up, preallocated migration key untouched).
     - `internal/wsdashboard/squad.go` and `internal/wsagent/squad.go` tests: `vanilla` lead above `wsflow` lead does not steal Squad Leader; lone `vanilla` lead is not elected Squad Leader; `<ws:squad>` suppressed for `vanilla` sessions.
     - `AgentSessionMeta`, `RailRow`, and `SessionView` projection tests: override flag true only when active/effective differs from workspace default; zero extra disk I/O on read projection.
   - Frontend, i18n, and contract gates (run from `agents-plugin-tool/`):
     - `node frontend/build.mjs --install`
     - `npm run --prefix frontend verify`
     - `python3 scripts/generate-package-assets.py --check`
     - `go test ./internal/frontendcontract ./internal/wsi18n ./internal/wsdashboard ./internal/wsagent`
     - Targeted UI/DOM verification (`new-session.test.js`, `workflow-mode-ui.test.ts`, targeted DOM checks) confirming modal resets to workspace default on reopen (not saved in `localStorage`), plain-folder `wsflow` option disabled with hint, `workflow_mode` omitted when default and sent when explicit, and override badge shown on `r-head` / `.r-head` and left rail only on workspace-default mismatch without duplicating stale/fallback indicators.

### Result (a55b8222) - 2026-12-24

Implemented per-session workflow mode selection at lead creation, RAM-only session header and left-rail override badges, and `vanilla` exclusion from Squad Leader election across commits `e91d099d`, `1cee3870`, `962ae422`, `d2e098e8`, `651e9e5c`, `fb065848`, and `a55b8222` (`ecbc90af7f54572fdc8aa5b71af06d447e0d0fc6..a55b8222a3899bd28138ada5f781d6019e665c1f`):

- **Lead creation API, daemon capability flag, and atomic `CreateLead` session-scope write with rollback (`e91d099d`, `1cee3870`, `a55b8222`):**
  - Added additive `SupportHarness.WorkflowMode` (`workflow_mode`, `omitempty`) in `internal/wsagent/support.go` and `support_answers.go`.
  - Added optional `workflow_mode` to `leadRequest` and `decodeLeadRequest` strict allowlist on `POST /agents/leads` and `POST /agents/leads/permission` (`internal/wsagent/http.go`) mapping to `LeadOptions.WorkflowMode`, normalizing/validating via `wsflowmode.IsValid` and rejecting invalid or non-string values with HTTP 400 pre-side-effect.
  - Exposed `SetOverride`/`DeleteOverride` (`wsconfig.SessionWriter`) and guarded `DeleteLeadKey` on `mcp.AgentKeyStore` (`internal/mcp/agent_keys.go`, `session_db_keys.go`, `session_layout.go`).
  - Persisted `wsconfig.ItemWorkflowMode` at `ScopeSession` inside `CreateLead` (`internal/wsagent/runner_create_flow.go`) after key mint/ensure and before `startConvWith`, with compensating rollback that restores any prior override on preallocated migration keys (`lead.migrationSeed.preallocatedKey`) without deleting preallocated keys, and cleans up freshly minted non-migration keys/dirs on downstream error.
  - Added applied-first `activeWorkflowMode` (`(6995)`) and conditional workspace-default comparison in `internal/wsagent/workflow_mode_state.go` and `agent_workflow_mode.go`, immediately reflected in pre-launch `AgentSessionMeta`.
- **Squad Leader exclusion for `vanilla` sessions (`1cee3870`, `962ae422`):**
  - Suppressed `<ws:squad>` leadership injection for `vanilla` sessions in `internal/wsagent/squad.go`.
  - Excluded sessions whose active mode (applied-first when launched, else effective pre-launch) is `vanilla` from Squad Leader election in `internal/wsdashboard/squad.go`, with `squadFingerprint` invalidation when mode state changes.
- **New Session modal selector, override badges, and 11-locale i18n (`d2e098e8`, `fb065848`, `a55b8222`):**
  - Added `workflowModeSupported` and `validate(..., workflowMode)` in `frontend/src/lib/session-controls-draft.ts`, `workflow_mode` wire emission in `assets/rail.js`, and the capability-gated 3-way segmented selector in `assets/dashboard-new-session.js` + `dashboard-new-session.css` (always resets to workspace default on `P.open`, never saved to `localStorage`, reads workspace default from `/api/config/snapshot`, disables `wsflow` with hint on verified non-Git plain folders, visibly refuses launch on preflight capability loss instead of silently falling back, and visibly blocks Claude Import while an explicit mode is selected).
  - Projected additive `WorkflowModeActive` and `WorkflowModeOverride` in RAM onto `AgentSessionMeta`, `SessionView`, and `RailRow` (`internal/wsdashboard/agent_sessions.go`, `pageview.go`, `pageview_rail_row.go`, `pageview_session.go`, `page_reader.go`, `meta_routes.go`) with zero extra hot-path disk I/O.
  - Rendered compact borderless tonal override badges in `assets/dashboard.tmpl`, `assets/dashboard.css`, and `assets/dashboard-rail-tree.css` with per-surface deduplication against `.bpcard.wmcard` and non-Git workspace fallback (`(6996)`).
  - Added localized strings across all 11 shipped locales in `internal/wsi18n/tables/` and updated `internal/wsi18n/keys_test.go`.
  - Documented the T0 compatibility contract in `ai-docs/manuals/release-compatibility.md` Row 77 (`651e9e5c`, `a55b8222`).

**Verification:**
- `cd agents-plugin-tool && node frontend/build.mjs --install && npm run --prefix frontend verify`: PASS (exit 0; TS/Node suites + `TestFrontendSourceContract|TestJSTestwaitRatchet`).
- `cd agents-plugin-tool && python3 scripts/generate-package-assets.py --check`: PASS (exit 0).
- `node --test agents-plugin-tool/internal/wsdashboard/new-session.test.js`: PASS (30/30).
- `cd agents-plugin-tool && go test -tags browser -count=1 -run '^TestRailScript$' ./internal/wsdashboard`: PASS (`2.258s`).
- `cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract ./internal/wsi18n ./internal/wstestutil`: PASS.
- `cd agents-plugin-tool && go test -count=1 -run 'TestAgentKeyStore|TestSessionConfig|TestWorkflowMode' ./internal/mcp`: PASS.
- `cd agents-plugin-tool && go test -count=1 -run 'TestSupport|TestCreateLead|TestWorkflowMode|TestSquad|TestLead|TestAgentSessionMeta' ./internal/wsagent`: PASS (`11.196s`; post-repair `TestCreateLead|TestWorkflowMode|TestSupport` PASS `7.699s`).
- `cd agents-plugin-tool && go test -count=1 -timeout 20m ./internal/wsdashboard`: 4,178/4,179 PASS before `fb065848` fixed the single stale plain-folder assertion in `TestRailMarkupHostedSessions`, followed by `TestRailMarkupHostedSessions` PASS (`2.475s`) and post-repair `TestRailMarkup|TestSquad|TestWorkflowMode` PASS (`5.576s`).
- Full 4-lens `:large` independent read-only review (Round 1 -> repair `a55b8222` -> Round 2): all 4 lenses (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance`) returned `clean` receipts over `ecbc90af7f54572fdc8aa5b71af06d447e0d0fc6..a55b8222a3899bd28138ada5f781d6019e665c1f`.
