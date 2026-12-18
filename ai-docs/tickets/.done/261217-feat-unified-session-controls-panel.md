---
title: "통합 세션 컨트롤 콘솔 UI (시안 B 2단 분할 · 3개 진입점 통합)"
related:
  261216-feat-interrupt-button-hold-guard-and-reject-feedback: landed activation feedback and silent deactivation baseline for both live surfaces
  261216-feat-user-message-ephemeral-pre-router: existing global pre-router explains the hidden per-session slot
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 17b2e8fcbdf59337
completed: 2026-12-18
---

# Unified Session Controls Console UI (Layout B 2-Column Split across 3 Entry Surfaces)

## Background

Session mode and high-impact permission toggles in the Werkschaft Dashboard are currently fragmented across disconnected surfaces:

- Composer bottom-right only exposes a standalone `#wbonly` button (only when `.WhiteboardCapable`) with no access to `whiteboard_sidecar` or high-impact permissions.
- The session rail right-click menu (`dashboard-lead-menu.js`) exposes individual permission cards (`dashboard_control_access`, `conv_history_access`, `ext_chat_access`, `computer_use_access`, `hiring`), but does not expose `whiteboard_only` or `whiteboard_sidecar`.
- The New Session modal (`dashboard-new-session.js`) exposes the whiteboard-only selection (submitted as `whiteboard_first`), `conv_history_access`, and conditional `dashboard_control_access`, while omitting `whiteboard_sidecar`, `ext_chat_access`, and `computer_use_access` even though `POST /agents/leads` already accepts them (`agents-plugin-tool/internal/wsagent/http.go#L178-L196`, `agents-plugin-tool/internal/wsagent/http.go#L285-L312`).

Consolidating these controls into a single shared 2-column split console (Layout B) across all three entry points gives users one consistent mental model: left column for workflow modes (remembered for new sessions), right column for high-impact permissions (always reset to OFF for new sessions).

## Visual References

- **Approved panel layout (Layout B — 2-column split console, Werkschaft dark tonal palette):** `ai-docs/assets/mockups/261217/session-controls-panel-layouts/index.html` (with companion `app.js` and `styles.css`).
- **Approved 3-entry-point integration layout:** `ai-docs/assets/mockups/261217/session-controls-unified/index.html` (with companion `app.js`, `mock-api.js`, and `styles.css`).

## Decisions

- **(5771)=a (policy, confirmed 2026-12-17) — Trigger icon and summary chrome:** Use a slider/tune icon trigger labeled with session mode status, an active indicator dot when `whiteboard_only` is ON, and a permission count badge (`권한 n` / localized equivalent) when one or more high-impact permissions are active, with `aria-expanded` state.
- **(5780)=b (policy, confirmed 2026-12-17) — Layout B (2-column split console):** Adopt Layout B from `ai-docs/assets/mockups/261217/session-controls-panel-layouts/index.html` using Werkschaft's borderless dark tonal surface tokens (`ai-docs/manuals/dashboard-style.md`):
  - **Header:** eyebrow (current session / shared state), title (Session Controls Console), close button.
  - **Summary band:** active-mode chips (or "no active modes") on the left; high-impact permission counter (`n / 5`) and 5-segment meter on the right.
  - **Two columns (`grid-template-columns: repeat(auto-fit, minmax(185px, 1fr))`, desktop popover width ~600px, collapsing cleanly on narrow viewports):**
    - Left column (`모드 · 워크플로`, note `자동 기억`): mode toggles.
    - Right column (`고영향 권한 5종`, note `항상 꺼짐`): high-impact permission toggles (with expandable messenger sub-rows under `ext_chat_access`).
  - **Footer:** reminder stating new sessions remember modes only while high-impact permissions always start OFF.
  - **Rejected:** Layout A (single-column priority stack) and Layout C (tabbed bottom sheet) — rejected because Layout B displays mode-vs-permission persistence differences side-by-side without vertical scrolling in the desktop composer popover while still collapsing responsively on narrow widths.
- **(5794)=a (policy, confirmed 2026-12-17) — `user_input_router` reserved as hidden extension slot:** Keep `user_input_router` hidden/unrendered in this ticket and ship only the two backend-backed modes (`whiteboard_only`, `whiteboard_sidecar`). Do not ship a dead toggle.
  - **Rejected:** Option (b), adding a new per-session `user_input_router` backend contract and persistence in this ticket — rejected to avoid coupling UI unification with per-session pre-router backend design (`261216-feat-user-message-ephemeral-pre-router` currently implements a daemon-global opt-in flag only).
- **(5795)=a (policy, confirmed 2026-12-17) — `hiring` stays existing-session-only:** Expose all 5 high-impact permissions (`dashboard_control_access`, `conv_history_access`, `ext_chat_access`, `computer_use_access`, `hiring`) on existing sessions (composer bottom-right popover and session rail right-click menu). Do **not** add a `hiring` field to `POST /agents/leads`; in the New Session modal, show `hiring` as disabled with post-creation hint (or omit create-time toggle) so `session_hire.go` root-session eligibility remains untouched.
  - **Rejected:** Option (b), adding an additive create-time `hiring` field to `POST /agents/leads` — rejected to avoid intertwining hiring metadata initialization and root eligibility checks into session creation.
- **(5796)=ok (technical, confirmed 2026-12-17) — Entry surfaces, hold guard, sidecar guard, restart badge, and T0 orchestration:**
  1. **Three entry surfaces (per `session-controls-unified/index.html`):** (a) Composer bottom-right popover (replacing standalone `#wbonly` in `.cfoot-actions`), (b) Session rail right-click menu (`dashboard-lead-menu.js`), and (c) New Session modal (`dashboard-new-session.js`). No new `.top` header menu is added. Parallel worktree mode remains intentionally excluded.
  2. **Preserve landed `whiteboard_only` hold guards:** Live sessions keep the landed **500ms hold to turn ON** and **1500ms hold to turn OFF** gestures with short-tap rejection feedback on activation only (`261216-feat-interrupt-button-hold-guard-and-reject-feedback`, commit `6662f796075f`), superseding the earlier mockup copy that showed one-click ON. The New Session modal switch remains an instant toggle.
  3. **`whiteboard_sidecar` prerequisite consistency:** Enforce that enabling `whiteboard_sidecar` requires `whiteboard_only` active and an idle/non-rotating session with no active sidecar work in both the UI (shown/enabled as sub-row under `whiteboard_only`, disabled with busy copy when active) and backend `SetWhiteboardSidecar` (`agents-plugin-tool/internal/wsagent/board_sidecar_settings.go`).
  4. **Uniform `재시작 필요` (restart-needed) badge:** Display the pending-restart badge uniformly across every high-impact permission whose persisted value differs from its effective runtime value (`conv_history_access`, `ext_chat_access`, `dashboard_control_access`, `computer_use_access`), matching live `runner_state.go` semantics.
  5. **Strict T0 transparent compatibility & orchestration:** Orchestrate existing per-field endpoints with capability detection — never send unknown fields to strict-decoder endpoints (`/agents/leads/permission`, `/agents/<id>/settings/permission`, `/agents/<id>/settings/dashboard-control`, `wsagent/http.go:391,402,700-760`). Wire create-time `whiteboard_sidecar`, `ext_chat_access`, and `computer_use_access` through permissive `POST /agents/leads` (`wsagent/http.go:178-196,285-312`); live updates through `/s/<rid>/whiteboard-only`, `/agents/<id>/settings` (keeping `whiteboard_sidecar` as its own single-field request per `http.go:501-518`), `/agents/<id>/settings/dashboard-control`, and `/s/<rid>/hiring`. Track `whiteboard_only_rev` via `/s/<rid>/whiteboard-only` response and/or an additive `whiteboard_only_rev` field on session state with old-daemon fallback.
- **(5820) [technical] Sidecar admission and T0 (auto-confirmed).** Apply (5796) at enable time. Guard a live off-to-on transition on the owning loop after reservation and before persistence or rotation. Reject explicit `whiteboard_first:false` with `whiteboard_sidecar:true` on either creation route before creating a lead. Omitted `whiteboard_first` keeps its existing true default (`wsagent/runner_create.go:466-470`). Preserve existing opt-ins on restore and when whiteboard-only turns off. The idle disable API and idempotent retries remain available under existing eligibility checks. The new conflict affects pre-release callers of the unsupported combination, absent in the two checked tags below.
  - Rejected: clearing the opt-in on load or on whiteboard-only changes would silently rotate or desynchronize prompt and tool authority. Validate old-writer recovery with a reopen test before claiming full-store compatibility.
- **(5821) [announced] Preserve silent OFF cancellation (auto-confirmed).** (5796) preserves the landed gestures. `261216-feat-interrupt-button-hold-guard-and-reject-feedback` (5473), (5493) and `99ee438ddd` limit shake, localized warning and supported vibration to a valid early ON release. Neither early release sends a request.
- **(5822) [technical] Explicit field support on both creation routes (auto-confirmed).** Add optional `whiteboard_sidecar` and `computer_use_access` support booleans to lead entries on `/support/choices` (`wsagent/support.go`, `SupportHarness`). Each true flag certifies field support on both create routes and the matching live settings path, subject to session eligibility. Absent or false flags disable the corresponding new selections and omit those fields. Preserve existing live permission paths on older servers where independently supported. Retain the dashboard-control capability check and external chat plugin discovery. The historical create allowlists below both include `ext_chat_access`.
  - Rejected: probing with a write, relying on an omitted false state value or inferring support from a successful permissive POST could silently lose a selection. Keep common permission selection on its strict route with its preflight and acknowledgement.
- **Compatibility Tier — T0 transparent (target for released clients and stores):**
  - Old daemons ignore additive fields on permissive `POST /agents/leads` (`wsagent/http.go:291`) and `POST /agents/<id>/settings` (`wsagent/http.go:488-577`), while strict routes (`/agents/leads/permission`, `/agents/<id>/settings/permission`, `/agents/<id>/settings/dashboard-control`, `wsagent/http.go:391,402,700-760`) continue receiving only their existing whitelisted fields.
  - Persisted session `Record` fields (`WhiteboardOnly`, `BoardSidecarEnabled`, `ConvHistoryAccess`, `ExtChatAccess`, `ComputerUseAccess`, `DashboardControlAccess` in `agents-plugin-tool/internal/wsagent/record.go#L84-L116`, `agents-plugin-tool/internal/wsagent/record.go#L166-L170`) already exist and require no schema or on-disk store changes.
  - Any additive response field (e.g., `whiteboard_only_rev` on live state) is ignored by old clients and falls back cleanly on old daemons; unsupported controls hide/disable via (5822) and existing capability endpoints (`/support/choices`, `/api/ext/chat/plugins`, `.WhiteboardCapable`).

## Verified Historical Compatibility Evidence

HEAD references below are pinned to the draft base `c8712d31ff`.

- **Released create routes:** At v0.55.0, `agents-plugin-tool/internal/wsagent/http.go#L144-L157`, `#L245-L265`, and `#L593-L629` accept `ext_chat_access` but have no `computer_use_access` or `whiteboard_sidecar` create field. At v0.55.11, the same file `#L161-L179`, `#L267-L285`, and `#L687-L723` adds `computer_use_access` but still lacks `whiteboard_sidecar`. In both tags, native `POST /agents/leads` ignores unknown members, whereas `POST /agents/leads/permission` rejects unknown selection fields. HEAD explicitly adds `whiteboard_sidecar` to both creation paths (`agents-plugin-tool/internal/wsagent/http.go#L178-L196`, `#L285-L312`). Ignoring an unsupported field does not activate its feature.
- **Released sidecar exposure:** Bounded `git grep -n -E 'whiteboard_sidecar|board_sidecar_enabled|SetWhiteboardSidecar|WhiteboardSidecar' v0.55.0 v0.55.11 -- agents-plugin-tool agents-plugin-wsflow` returns no matches (exit 1). Neither checked release exposes this sidecar contract. The HEAD activation commit `69335af0d78b7c6fe854b1e7e809fd22dc2ddd33` is contained in no locally available tag (`git tag --contains <hash>` returns no rows). This establishes the checked-tag boundary; it does not enumerate untagged distributed binaries.
- **Record round trips:** v0.55.0 `agents-plugin-tool/internal/wsagent/record.go#L313-L373` and v0.55.11 `agents-plugin-tool/internal/wsagent/record.go#L355-L425` retain unknown top-level members on decode and merge them back on encode. Thus a HEAD-written top-level `board_sidecar_enabled` member survives these Record read-modify-write paths and remains available to HEAD on reopening (`agents-plugin-tool/internal/wsagent/record.go#L94`). This is source evidence for that member, not an executed full-store downgrade/reopen test.
- **Capability coverage:** HEAD `agents-plugin-tool/internal/wsagent/support.go#L346-L369` advertises permission levels, dashboard control, and harness switching, with no sidecar capability member. A search of that file and shipped dashboard/frontend/plugin callers for `whiteboard_sidecar|board_sidecar_enabled|SetWhiteboardSidecar` returns no matches at either checked release or HEAD. Existing support choices alone therefore do not establish sidecar availability.
- **HEAD admission and callers:** `agents-plugin-tool/internal/wsagent/board_sidecar_settings.go#L12-L65` requires a top-level eligible lead and idle/non-rotating state, reserves executor admission, and does not check `WhiteboardOnly`. This admission contract is absent from both checked releases. The current New Session caller chooses native or selection creation according to permission intent (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-new-session.js#L632-L686`); selection-mode compatibility must account for the historical strict allowlists above.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Also consult `ai-docs/manuals/config-settings-ui.md` as requested in the draft.
- Per frontend-authoring §2, author new independent modules and pure logic in strict TypeScript under `agents-plugin-tool/frontend/src/`. Keep existing classic scripts as integration points.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):** No fixed sleeps (`page.waitForTimeout`, `time.Sleep`, per-test timeout literals, or `node:test { timeout }`); use condition-based waits and inherited harness defaults.
- **Asset bundle ordering & bounded residency:** Adding any new shared JS/CSS asset under `agents-plugin-tool/internal/wsdashboard/assets/` must update the bundle order assertion in `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` and dispose all listeners/timers cleanly on session switch (zero detached DOM or observer leaks).
- **Accessibility:** Preserve `role="dialog"`, `role="switch"`, `aria-checked`, `aria-expanded`, `aria-label`, hold progress feedback, keyboard navigation (Escape to close, focus management), and `aria-live` status notices per `session-controls-panel-layouts/index.html`.
- **Locale parity:** Add/update all new UI strings across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), reusing existing `composer.wbonly`, `js.wbonly.*`, `js.dc.*`, `js.lead.conv_history*`, `js.lead.ext_chat*`, `js.computer_use.*`, `js.lead.wb_only*`, and `js.hire.root.*` keys wherever applicable.

## Prior Decisions

- 69335af0d7 (2026-12-17, commit): "The standalone trusted settings action avoids partial changes on busy rejection" — bearing: constrains
- 99ee438ddd (2026-12-17, commit): "Retain the silent 1500 ms deactivation hold" — bearing: constrains (5821)
- 11850464ba (2026-12-17, commit): "strict T0, off by default" — bearing: supports
- 7429d5d5f7 (2026-12-17, commit): "add unified session controls and toggle panel layout variants" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Dashboard assets, wsagent sidecar settings/state, and 11 locale tables. |
| scope.surface | cross-module | wsagent HTTP settings and wsdashboard composer/rail/modal integration. |
| scope.new_public_symbol | yes | Exported capability fields on wsagent.SupportHarness under (5822). |
| scope.new_type_contract | yes | SupportHarness flags, optional whiteboard_only_rev and the SetWhiteboardSidecar enable guard. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/whiteboard-only.test.cjs and new-session-modal.browser.cjs; dedicated new files remain optional. |
| complexity.reuse_points | confirmed | WsHoldConfirm, WsRail.leadBody, existing per-field HTTP endpoints and effective permission state. |
| complexity.side_effect_risk | high | Permission writes and sidecar harness rotation affect live sessions. |
| risk.correctness | high | State/revision reconciliation spans two live surfaces and independent creation drafts. |
| risk.fit | moderate | Shared console must fit three entry surfaces and narrow viewports. |
| risk.test | high | Hold gestures, busy admission, old-daemon fallback and lifecycle cleanup require browser/backend coverage. |
| risk.security_or_contract | high | Permission admission, strict decoders and the new sidecar prerequisite affect caller-visible contracts. |

## Phases

### Phase 1: Shared Layout B session controls console across composer, rail menu, and new-session modal

Build the shared Layout B 2-column split session controls console, wire it into all three entry surfaces with unified client state reconciliation and strict T0 backend parity, update all 11 locale tables, and verify via unit, Go, and Playwright browser tests including side-by-side visual verification against the approved Layout B mockup.

#### Intended Behavior

1. **Shared Session Controls Console component & client state coordinator:**
   - Implement a shared controller/renderer producing the Layout B 2-column split console (`ai-docs/assets/mockups/261217/session-controls-panel-layouts/index.html`):
     - Header (eyebrow, title, close button).
     - Summary band: active-mode chips (or empty state) on the left; `n / 5` high-impact permission counter + 5-segment progress meter on the right (in New Session modal where `hiring` is post-creation-only, keep the summary count/meter consistent with active create-time permissions and clearly indicate `hiring` is configured after creation).
     - Left column (`모드 · 워크플로` / `자동 기억`):
       - `whiteboard_only` (only when whiteboard-capable; live sessions use 500ms hold ON / 1500ms hold OFF with progress bar, early ON warning and silent early OFF cancellation; New Session modal uses instant switch).
       - `whiteboard_sidecar` (rendered as dependent sub-row under `whiteboard_only`, shown/enabled only when `whiteboard_only` is ON and top-level interactive lead is idle; disabled with clear busy copy during active turn/compaction/holding/approvals/board work; hidden/disabled when `whiteboard_only` is OFF).
       - `user_input_router` remains unrendered (reserved slot).
     - Right column (`고영향 권한 5종` / `항상 꺼짐`):
       - `dashboard_control_access` (capability-gated via `/support/choices`).
       - `conv_history_access`.
       - `ext_chat_access` (with expandable per-messenger sub-rows loaded from `/api/ext/chat/plugins`).
       - `computer_use_access`.
       - `hiring` (root-session-only on existing sessions via `/s/<rid>/hiring`; disabled with post-creation hint in New Session modal).
     - Uniform `재시작 필요` badge whenever persisted state differs from effective state for `conv_history_access`, `ext_chat_access`, `dashboard_control_access`, or `computer_use_access`, retaining existing stop-now/restart affordances where provided.
     - Footer copy reminding users that new sessions remember modes only while high-impact permissions always reset OFF.
   - Maintain a single optimistic/reconcile state owner per active session so toggling in the composer popover immediately reflects in the rail menu (and vice versa), handling `whiteboard_only_rev` cleanly without race overwrites. Retire the `#wbonly` DOM state read in `dashboard-whiteboard-only.js`. Bind `wbOnlyOn()` and `wbSyncFromServer()` to that owner so `dashboard-composer-delivery.js:404` still sends `whiteboard_first` and `dashboard-board.js:259` still reconciles while the panel is closed.

2. **Three entry surfaces:**
   - **Composer bottom-right popover (`.cfoot-actions`):** Replace standalone `#wbonly` with the unified slider/tune trigger (`세션 모드` + active whiteboard-only dot + `권한 n` badge when any high-impact permission is enabled + `aria-expanded`), opening the ~600px Layout B popover anchored cleanly above the composer footer without clipping on narrow viewports.
   - **Session rail right-click menu (`dashboard-lead-menu.js`):** Replace fragmented individual permission cards with the unified Layout B session controls console (or embed/open the shared Layout B console cleanly in the session menu) exposing both workflow modes (`whiteboard_only`, `whiteboard_sidecar`) and all 5 high-impact permissions in sync with the composer popover.
   - **New Session modal (`dashboard-new-session.js` + `rail.js` `leadBody`):** Integrate the shared Layout B controls section with an independent draft:
     - Remember mode selections (`whiteboardOnly`, `whiteboardSidecar`) in `localStorage["ws.dashboard.newSession"]` (preserving existing `whiteboardOnly` default behavior and clamping `whiteboardSidecar` to false whenever `whiteboardOnly` is false).
     - Always reset all high-impact permissions (`dashboardControl`, `convHistory`, `extChat`, `computerUse`) to OFF on every modal open.
     - Snapshot the selections in `launchSnap()` and pass `whiteboard_first`, supported `whiteboard_sidecar`, `ext_chat_access` (plugin ID array) and `computer_use_access` through `leadBody` for native `/agents/leads` and common `/agents/leads/permission` per (5822). Recheck the selected harness before dispatch. If support disappears for a requested grant, report it and require a fresh submission. Never downgrade permission intent or retry via another route. Save the submitted modes only on successful creation.
     - Keep `plugin_isolation`, harness/model/effort, and permission level/native mode controls intact in the modal outside the Layout B split console (matching `session-controls-unified/index.html`).

3. **Backend parity (strict T0):**
   - In `SetWhiteboardSidecar` (`agents-plugin-tool/internal/wsagent/board_sidecar_settings.go#L12-L65`, which currently checks lead eligibility and busy/rotation state but does not require `WhiteboardOnly`), enforce that enabling `whiteboard_sidecar` requires `whiteboard_only` to be active on the session (returning a clear conflict error when `whiteboard_only` is off) so direct API callers match UI enforcement.
   - Apply (5820) to both creation paths in shared lead validation. Return the additive flags in (5822) for eligible lead harnesses in `Support.Choices`, covering configured profiles and registry additions. Preserve strict request allowlists.
   - If live session state JSON (`runner_state.go`) needs `whiteboard_only_rev` for multi-surface reconciliation, expose it as an additive optional field while frontend gracefully falls back to `/s/<rid>/whiteboard-only` response and page attributes on older daemons.
   - Preserve strict field whitelists on `/agents/leads/permission`, `/agents/<id>/settings/permission`, and `/agents/<id>/settings/dashboard-control`, and keep `whiteboard_sidecar` sent in its own single-field `POST /agents/<id>/settings` request.

4. **i18n & styling:**
   - Style strictly with Werkschaft borderless dark tonal tokens (`ai-docs/manuals/dashboard-style.md`, matching Layout B mockup CSS tokens and responsive breakpoints).
   - Add/update all required keys across all 11 locale files under `agents-plugin-tool/internal/wsi18n/tables/*.json`.

#### Deferred Scope

- Per-session `user_input_router` backend contract and UI activation (tracked separately if/when per-session pre-router overrides are introduced).
- Create-time `hiring` field on `POST /agents/leads`.
- Any `.top` session header controls menu or parallel worktree mode toggle.

#### Verification Boundary

1. **Go & backend unit tests:**
   - `SetWhiteboardSidecar` tests verifying `whiteboard_only`-off rejection on new enable, busy/active rejection, no partial writes, unchanged existing opt-ins, idempotence and idle disable. Test both creation paths with explicit false, true and omitted `whiteboard_first` under (5820).
   - Exercise the v0.55.0 and v0.55.11 allowlists above, absent/false/true support flags, old clients reading new responses and new clients using old responses. Verify a stored opt-in through legacy read, unrelated rewrite and new-version reopen, extending `TestBoardSidecarQueuedInputLegacyRewrite` in `wsagent/board_sidecar_inputs_test.go` with a store round trip. Record the tested versions and results.
   - `agents-plugin-tool/internal/wsi18n/...` locale parity tests across all 11 tables.
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`, `whiteboard_only_route_test.go`, `railscript_test.go`, and session-controls HTTP route tests verifying strict T0 decoders are never violated.
2. **Frontend unit/DOM & Playwright browser tests:**
   - Update and expand `whiteboard-only.test.cjs`, `hold-confirm.test.cjs`, `lead-popover.test.cjs`, `new-session-modal.browser.cjs`, `permission-controls.test.cjs`, `ext-chat-lead-menu.browser.cjs`, `daemon-control.browser.cjs`, `conv-history-ui.browser.cjs`, `computer-use.browser.cjs`, and `session-hire-capture.browser.cjs` (or add dedicated unified console unit + browser tests) covering:
     - All 3 entry surfaces rendering Layout B and sharing synchronized live state (composer <-> rail menu).
     - `whiteboard_only` 500ms hold ON / 1500ms hold OFF with early ON feedback, silent OFF cancellation, no short-tap POST and correct closed-panel message delivery in both live surfaces, instant switch in New Session modal.
     - `whiteboard_sidecar` visibility/gating under `whiteboard_only` and busy state.
     - `user_input_router` absent; `hiring` active on existing sessions and post-creation-disabled in New Session modal.
     - New Session mode-only persistence vs high-impact always-OFF reset, and `leadBody` submission of supported `whiteboard_sidecar`, `ext_chat_access`, `computer_use_access` on both routes. Cover capability loss during confirmation and absence of unknown fields even when false.
     - Uniform `재시작 필요` badges across all 4 restart-sensitive permissions.
     - Zero detached DOM / listener leaks across session switches.
3. **Visual acceptance (side-by-side comparison against approved mockup):**
   - Capture Playwright screenshots of the rendered Layout B console (composer popover desktop ~600px + narrow responsive collapse, rail menu, and New Session modal) and perform a side-by-side comparison against `ai-docs/assets/mockups/261217/session-controls-panel-layouts/index.html` (Layout B) and `ai-docs/assets/mockups/261217/session-controls-unified/index.html` verifying tonal surfaces, 2-column alignment, summary band + 5-segment meter, trigger dot/count badge, and contrast/spacing parity.

### Result (a5e01a6ada) - 2026-12-18

- Implemented Layout B in the composer, rail menu and New Session modal across all 11 locales. The composer and rail share live state, including whiteboard-only revisions and delivery while closed. The shell handles early frame startup. New Session keeps a separate draft, remembers modes after successful creation, resets grants on open and rechecks harness support before submitting.
- Kept the strict permission decoders and separate sidecar write. Both create routes and live settings enforce whiteboard-only for new sidecar opt-ins. T0 checks covered additive capability flags and legacy records. Isolated v0.55.0 and v0.55.11 readers and writers preserved both mode fields through an unrelated label edit and current-version reopen.
- Frontend build, package asset check, whitespace check and final frontend verification passed (7,017 tests, three opt-in skips covered separately). Chromium passed 92/92 in integration and 21/21 on the repair checks. The build reported one existing size warning for `remote-chat.mjs` (1.1 MB).
- Integrated Go checks passed for all locales, 93 focused dashboard tests including asset assembly, 58 agent race tests, 13 MCP tests, 14 static checks and 48 browser checks. Repair verification passed 78 frontend contract and test utility checks including both wait ratchets and Windows guards, the LAN route regression and 17/17 affected browser checks.
- Three other browser failures reproduced on pristine `e25a336ea3` and remain outside this change. They affect the compact glass popover in `TestChatViewProductionBrowser`, jump flash in `TestConvHistoryUIBrowser` and settings scope after HTTP 500 in `TestDaemonControlBrowser`.
- Compared the Korean dark desktop and narrow composer, rail and New Session captures against both approved mockups. Layout B matched the tonal surfaces, split and stacked layouts, meter and trigger indicators. The four panel captures stayed byte-identical after repair. Full-page changes were limited to dynamic clocks, metrics and paths.
- Independent full review covered correctness, fit, tests and performance in R1 (`e25a336ea307..f6f9a5e5604f`) and targeted R2 (`f6f9a5e5604f..a5e01a6ada0e`). R2 verified SC-001 (LAN whiteboard-only holds with host-only grants still restricted) and SC-002 (badge geometry on both sides of the 360px footer threshold). All four lenses cleared with no open findings.
