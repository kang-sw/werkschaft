---
title: "대시보드 제어 액션 N분간 자동 승인(TTL) 및 선제 일괄 권한 요청(daemon.request_permission)"
sage-review-design: completed
sage-review-completeness: completed
related:
  261128-feat-ws-dashboard-control-mcp-api: extends its one-shot confirmation gate and bridge
  261127-feat-ws-companion-layered-agents-and-naming: companion-work dispatch approval gate consumer
sage-review-design-reviewed: e50069590159d5c6
sage-review-completeness-reviewed: e50069590159d5c6
completed: 2026-12-02
---

# Timed Auto-Approval (TTL) for Dashboard Control Actions and Proactive Permission Requests (`daemon.request_permission`)

## Background

Mutating dashboard control operations (`ws/daemon.curl` for non-`GET`/`HEAD` verbs, `ws/daemon.ui` for `click_ref`/`fill_ref`, and non-allowlisted high-impact MCP tools invoked by `companion-work` through `companionWorkApprovalGate`) currently require a one-shot 1-click user confirmation on every single call (`wsdashboard/daemon_bridge.go`, `RequestDaemonConfirmation`). During multi-step dashboard control workflows — such as inspecting state, performing several UI clicks/fills, posting loopback API mutations, and reporting results — repeating the same 1-click banner on every call interrupts both regular opted-in lead sessions and Companion Brain sessions.

This ticket introduces:
1. A unified, pure in-memory TTL auto-approval store keyed strictly by `(callerSessionID, scopeKey)` with exact normalized scopes (no wildcards), backing both reactive timed approval presets (`5m` / `15m`) and a new proactive batch-request MCP tool `daemon.request_permission`.
2. A unified common-chat UI in the top-level dashboard shell (`section[data-daemon-confirm]` + active-TTL grant status pill/strip + scope popover + immediate 1-click Revoke) covering Regular Session panes, Companion Tier-1 Messenger, Companion Tier-2 Brain Messenger, and the shell fallback with zero duplicate `tab_id`s or double-prompts.

Approved visual reference mockup (commit `752d42d2385990ea070c05b1dc6327dd56ed5100`):
- [index.html](ai-docs/assets/mockups/261202/control-action-timed-approval/index.html)
- [styles.css](ai-docs/assets/mockups/261202/control-action-timed-approval/styles.css)
- [mock-api.js](ai-docs/assets/mockups/261202/control-action-timed-approval/mock-api.js)
- [app.js](ai-docs/assets/mockups/261202/control-action-timed-approval/app.js)

> Note: `/api/config/set` shown in the mockup's `mock-api.js` is an illustrative UI placeholder only. Production `isDaemonCurlForbiddenPath` (`agents-plugin-tool/internal/wsdashboard/daemon_curl.go:78-125`) keeps `/api/config` and all other credential/control routes permanently forbidden.

## Decisions

### (165)=a — Timed Grants Supersede the One-Shot Approval Clause (All Three Scope Kinds)

- Timed grants supersede the one-approval-per-request clause of 261128-feat-ws-dashboard-control-mcp-api (1728)=a and 261127-feat-ws-companion-layered-agents-and-naming (1742)/(1750) for `daemon.curl:`, `daemon.ui:`, and `mcp:` scopes: one explicit user approval may cover one exact scope for one session for up to 30 minutes. The (1742) classification — which calls and tools require approval — is unchanged; every gated call without a matching grant still gets a one-shot request-bound confirmation.
- Reason: the motivating workflows (Background) chain several gated calls, including companion-work's gated MCP tools; each grant stays exact per scope and per session (147), visible on every surface (158), and revocable in one click.
- **Rejected:** b) supersede for `daemon.curl:` / `daemon.ui:` only and keep companion-work's `mcp:` tools one-shot (Brain workflows chaining gated tools would still prompt every call).

### (164) — `mcp:` Scopes Only for `companion-work` Callers

- `daemon.request_permission` rejects any `mcp:` scope with `invalid_request` when the caller is not a `companion-work` session, and the reactive single-mode banner offers timed presets for an `mcp:` scope only from `companionWorkApprovalGate` (its sole producer).
- Rejection over accepting inert grants - only `companionWorkApprovalGate` consults `mcp:` scopes, so a lead's `mcp:` grant would show in the banner and pill while authorizing nothing.
- **Rejected:** accepting `mcp:` scopes from leads as documented-inert grants.

### (147)=a — Caller-Session + Exact Normalized Scope Key

Auto-approval grants are keyed strictly by `(callerSessionID, scopeKey)`:
- **`callerSessionID`**: Always derived from the server-bound, unspoofable `s.conversation` (the hosted conversation reply ID on `mcp.Server`), wired into `DaemonCurlRequest.SessionID`, `DaemonUIRequest.SessionID`, `DaemonConfirmRequest.CallerSessionID`, `DaemonPermissionRequest.SessionID`, and `companionWorkApprovalGate`, matching `handleDaemonScreenshot` (`agents-plugin-tool/internal/mcp/daemon_tools.go:229-232`). If `callerSessionID` is empty, TTL grants are never read or written (fail closed to one-shot confirmation).
- **Canonical normalized `scopeKey` grammar (NO wildcards, exact match only):**
  - `daemon.curl:<METHOD>:<normalized_path>` — HTTP method uppercased via `normalizeDaemonCurlMethod` (`daemon_curl.go:127-142`), non-`GET`/`HEAD`; path normalized via `validateDaemonCurlPath` (`daemon_curl.go:144-183`, query string stripped). Hard-forbidden paths rejected by `isDaemonCurlForbiddenPath` (`daemon_curl.go:78-125`, extended to also forbid `/api/daemon/grants` and `/api/daemon/grants/*` beside `DaemonBridgeReplyPath`) remain permanently blocked and cannot be requested, granted, or auto-approved.
  - `daemon.ui:<action>` — strictly `daemon.ui:click_ref` or `daemon.ui:fill_ref`.
  - `mcp:<tool_name>` — exact canonical MCP tool name for non-allowlisted tools gated by `companionWorkApprovalGate` (`agents-plugin-tool/internal/mcp/server_inventory.go:259-285`). Tool names must match non-empty canonical tool syntax with no `*` or whitespace; `daemon.*` tools are rejected under `mcp:` (they must use their dedicated `daemon.curl:` / `daemon.ui:` scope keys); `mcp:` scopes are accepted only from `companion-work` callers (164).
- **Rejected alternatives:**
  - Global or cross-session auto-approval grants (rejected: one opted-in session must never widen another session's authority).
  - Wildcard scopes such as `daemon.curl:POST:*` or `mcp:*` (rejected: violates explicit least-privilege reviewability).
  - Trusting caller-supplied `session_key` without server-bound `s.conversation` binding (rejected: spoofable across keys).

### (148)=a — 1-Click Timed Presets + Active TTL Status Pill/Strip + Immediate Revoke

- Reactive single-action confirmation banner offers: `[ Approve ]` (1x, `ttl_sec: 0`), `[ 5m ]` (`ttl_sec: 300`), `[ 15m ]` (`ttl_sec: 900`), `[ Deny ]`, and `[ × ]` (dismiss). (Korean labels: `승인`, `5분`, `15분`, `거부`, `×`.)
- Active TTL grants render a persistent live countdown status pill/strip (with expiring-soon warning tone at `<= 60s`) opening an upward borderless scope popover listing each granted scope, its source/label, live `MM:SS` remaining countdown, individual `×` revoke button, and 1-click `Revoke all` button (plus an inline `Revoke` action directly on the pill/strip).
- **Rejected alternatives:**
  - Custom free-text duration input inside the reactive banner (rejected: adds clutter and friction on narrow 360px chat surfaces).
  - Silent/hidden active grants without a live status indicator or early revoke button (rejected: user must always see active timed authority and be able to revoke it in 1 click).

### (152)=a — Unified In-Memory TTL Store Backing Proactive `daemon.request_permission` and Reactive Banner

- One unified in-memory TTL grant store owned by `wsdashboard.Daemon` backs both reactive 1-click timed approvals and proactive `daemon.request_permission` batch approvals.
- **New MCP tool `daemon.request_permission`:**
  - Registered in `daemonCoreTools()` -> `daemonControlTools()` (`agents-plugin-tool/internal/mcp/daemon_tools.go:50-54`), automatically inheriting `isLeadOnlyTool` (`server_inventory.go:38`), `daemonControlListedFor` (`daemon_guide.go:130`, `server_inventory.go:353`), `sessionToolAccess` (`server_inventory.go:434`, daemon-tool branch at `:453-460`), and `daemonControlCallRefusal` (`daemon_tools.go:152-188`).
  - Exposed ONLY to top-level hosted leads with persisted & effective `DashboardControlAccess` and `companion-work` sessions — zero exposure to regular workers or `companion-body`.
  - Input schema:
    ```json
    {
      "type": "object",
      "properties": {
        "session_key": { "type": "string", "description": "<sessionKeyPropertyDescription>" },
        "scopes": {
          "type": "array",
          "items": { "type": "string" },
          "minItems": 1,
          "description": "Exact canonical scope keys (no wildcards): daemon.curl:<METHOD>:<normalized_path>, daemon.ui:click_ref, daemon.ui:fill_ref, or mcp:<tool_name> (companion-work callers only)."
        },
        "duration_minutes": {
          "type": "integer",
          "minimum": 1,
          "maximum": 30,
          "description": "Requested auto-approval duration in minutes (1..30)."
        },
        "reason": {
          "type": "string",
          "description": "Concise human-readable explanation of why these permissions are needed."
        }
      },
      "required": ["scopes", "duration_minutes", "reason"]
    }
    ```
  - Server validation & fast-pass semantics:
    - Enforces `duration_minutes` within `1..30` (rejects `< 1` or `> 30` with `invalid_request`); rejects a missing or whitespace-only `reason` and a missing or empty `scopes` array with `invalid_request`.
    - Normalizes and deduplicates `scopes`, rejecting any wildcard (`*`), malformed scope grammar, `GET`/`HEAD` curl scopes (unneeded), `mcp:` scopes from a non-`companion-work` caller (`invalid_request`, (164)), or hard-forbidden curl paths (`forbidden_path`).
    - **Fast-pass:** If every requested scope already has an active grant for `callerSessionID` whose remaining TTL is `>= requestedTTL` (i.e. `expires_at >= now + duration_minutes`), returns immediately as approved without showing a confirmation banner.
    - Otherwise pushes a single `mode: "bundle"` confirmation request over the bridge (`Daemon.DaemonRequestPermission`), pausing `companionPhone` (`BeginApprovalPause`/`EndApprovalPause`) when called by `companion-work`.
    - When the user clicks the requested duration (`requested_ttl_sec`) or shorter preset (`shorter_ttl_sec`, e.g., `300` when `duration_minutes > 5`), all requested scopes are atomically granted for the user-selected `ttl_sec` (extending existing grants via `max(existing.expires_at, now + ttl_sec)`), and any queued single-action pending confirmations for that same `callerSessionID` now covered by those grants auto-approve immediately.
- **Storage (`ai-docs/manuals/performance.md`):** Pure in-memory map protected by mutex — **0 file touches** on grant, check, tick, or revoke; naturally cleared on daemon restart.
- **Instant revocation triggers (all 4 mandatory):**
  1. UI revoke endpoint `POST /api/daemon/grants/revoke` (behind `accessGuard` + `TrustedWrite` + `!crossSiteFetch`).
  2. `setDashboardControlAccess(false)` (`agents-plugin-tool/internal/wsagent/runner_events.go:701-718`, invoked via `Runner.SetDashboardControlAccess` at `runner_operations.go:955`) immediately revokes all active grants for that session's `ReplyID`.
  3. Session close/stop (`conv.finishClose` at `agents-plugin-tool/internal/wsagent/runner_finish_close.go:7-34`) and any process exit of the conversation — crash, stop, or exit of a resumable conversation, hooked in the process-exit path beside `conv.notifyProcessCrash` (`runner_events_process.go:90-94`, whose `OnCompanionClose(..., "crash")` fires for companion roles only; the new revoke hook fires for every session) — immediately revokes all active grants for that session's `ReplyID` (161). A resumed conversation starts with no grants.
  4. Explicit user `deny` on a scope invalidates any active grant for `(callerSessionID, scopeKey)` (and for a denied bundle, invalidates any active grants matching the bundle's scopes for that `callerSessionID`).
- **Companion Brain prompt guidance:** Add one concise bullet line in `companionBrainHeadBody` (`agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go#L29-L63`, guideline bullets at `#L42-L52`; line 47 is the existing Lead-tools bullet) informing Brain that before multi-step dashboard control workflows it can call `ws/daemon.request_permission` proactively to request explicit scoped permissions for N minutes in one confirmation.
- **Rejected alternatives:**
  - Persisting TTL grants to disk or SQLite (rejected: violates zero-I/O performance budget and creates stale cross-restart privilege persistence).
  - Exposing `daemon.request_permission` to regular workers or `companion-body` (rejected: violates lead-only dashboard control authority).
  - Separate stores for reactive vs proactive approvals (rejected: causes inconsistent visibility, double-prompts, and fragmented revocation).

### (154)=a & (155)=ok — Unified Common-Chat Shell UI Blueprint

- Only the top-level shell (`data-shell="1"`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:79,91,172`) owns the single `section[data-daemon-confirm]` and `/rail/events` bridge `tab_id` (`dashboard-stream.js:514-528`). `dcPlace()` (`dashboard-daemon-confirm.js:106-154`) dynamically docks that single live card into `#companion-messenger` (`data-dc-dock="messenger"`), `.dc-pane-host` (`data-dc-dock="pane"`), or shell fallback (no `data-dc-dock`).
- Implementing the unified single/bundle banner and active-TTL grant pill/strip inside the top-level shell controller covers all common chat surfaces — Regular Session (`520px`), Companion Tier-1 Messenger, Companion Tier-2 Brain Messenger (`360px`), and shell fallback — with zero duplicate `tab_id`s or double-prompts.
- Canonical TTL wire field name across backend and frontend: **`ttl_sec`** (integer seconds; `0` = single-shot approval, `300` = 5m, `900` = 15m, up to `1800` = 30m). Used uniformly across `POST /api/daemon/bridge-reply`, `GET /api/daemon/grants`, and `daemon-grant-state` SSE/WS events.

### (156) — Strict `ttl_sec` Validation; Bundle Approve Requires a Bundle Preset

- `handleDaemonBridgeReply` validates `ttl_sec` on `decision: "approve"` against the pending request's mode, before deleting the pending entry (same pattern as the existing `invalid_decision` rejection): single mode accepts only `0`, `300`, `900`; bundle mode accepts only the request's `requested_ttl_sec` or its non-zero `shorter_ttl_sec`. Any other value — including an omitted/`0` `ttl_sec` on a bundle (e.g. an older cached dashboard page that renders the bundle as a plain Approve card) — returns `400 {"error":"invalid_ttl"}` and leaves the request pending until a valid reply or its normal expiry. No clamping. `deny`/`dismiss` ignore `ttl_sec`.
- Fail-closed rejection over reading an omitted bundle `ttl_sec` as deny (the user clicked Approve, so a silent deny misreports intent) or as a grant of the requested/shorter duration (the old page never showed duration presets, so the user gave no explicit consent to a timed grant) - consistent with the server-side fail-closed posture of 261128-feat-ws-dashboard-control-mcp-api (1728) (its one-shot clause is superseded by (165), its fail-closed classification is not).
- **Rejected alternatives:** omitted bundle `ttl_sec` = deny; omitted bundle `ttl_sec` = requested or shorter grant; server-side clamping of out-of-range `ttl_sec`.

### (158)–(163) — Design-Review Clarifications

- **(158) Grant visibility and Revoke-all scope (announced — (148) rejects hidden active grants; approved mockup `app.js:355,500` sends `{ all: true }`):** Every surface (pane pill, messenger strip, shell fallback) shows ALL active grants of every session, not only the surface's own session; the pill/strip count `{N}` and max countdown cover all grants, and the popover lists each grant with its session label. Inline `Revoke` and popover `Revoke all` send `POST /api/daemon/grants/revoke { all: true }` (every session); per-grant `×` sends `{ grant_id }`. `{ all: true, caller_session_id }` stays a valid API shape but the UI does not use it. Grant snapshots and confirm payloads carry an additive `caller_label` (the session's dashboard display title, falling back to its reply ID) so the user can tell which session is asking or holds a grant. The label comes from the same runner-side conversation record the dashboard session list titles the session from, captured once when the confirmation or grant is created (a later title change does not rewrite it; an extend keeps the original). With no session frame and no messenger, the grant indicator docks in the shell-level fallback beside the fallback confirmation card (pill form, popover upward).
- **(159) Grants require a live tab (technical):** In `RequestDaemonConfirmation` the grant check runs after tab selection, not before: with no visible local dashboard tab the call still fails closed `no_active_tab` even when a grant matches, over grant-before-tab-selection — the latter lets mutations run while no pill or revoke button is visible anywhere ((148)). A grant-covered call pushes no banner and does not pause `companionPhone`.
- **(160) `daemon.request_permission` result shape (technical):** Success returns JSON via `toolJSONResponse`: `{ approved: true, fast_pass: bool, granted_ttl_sec: int, scopes: [<normalized scope>], expires_at: <unix ms, earliest across the granted scopes> }` — `granted_ttl_sec` is the preset the user clicked (requested or shorter); on fast-pass it is `0` and `expires_at` is the earliest existing expiry. Every failure goes through `daemonControlErrorResponse` as a `DaemonControlError` reusing existing codes: `invalid_request`, `forbidden_path`, `denied` (deny/dismiss/cancelled), `timeout`, `no_active_tab`, `tab_gone`, over a new tool-specific error vocabulary - callers already handle these codes for `daemon.curl`/`daemon.ui`.
- **(161) Revoke on any process exit (technical):** see revocation trigger 3 — revoking on every process exit over keeping grants across a stop/resume, because a resumed process is a new authority window the user has not seen.
- **(162) No expiry broadcasts (technical):** The store prunes lazily in `Check`/`List`/`HasAllWithMinTTL`; `daemon-grant-state` fires on grant add/extend and revoke only, not on expiry. Clients count down from `expires_at` and drop expired entries locally. Lazy pruning over an earliest-expiry timer - no background timer, and every client already holds `expires_at`.
- **(163) Phase landing (technical):** Phase 1 may land on `develop` before Phase 2: until Phase 2 renders bundle presets, a bundle request can only be denied, dismissed, rejected `invalid_ttl` (156), or expire — it fails closed, never grants. Both phases ship in the same release; Phase 1 alone is not released.

### Compatibility Tier — T0 Transparent (Patch-Safe)

Per `ai-docs/manuals/release-compatibility.md:60-97`:
- **New MCP tool (`daemon.request_permission`):** Added to `daemonCoreTools()` (`agents-plugin-tool/internal/mcp/daemon_tools.go:54-142`), gated by `daemonControlListedFor` (`agents-plugin-tool/internal/mcp/server_inventory.go:353-358`), and dispatched in `callTool` (`agents-plugin-tool/internal/mcp/server_dispatch.go:487-488`). Legacy callers never call it; existing `daemon.curl` and `daemon.ui` schemas and calls are untouched (**T0**).
- **Additive `ttl_sec` on `POST /api/daemon/bridge-reply`:** `handleDaemonBridgeReply` decodes `daemonBridgeReplyRequest` with standard `json.Unmarshal` (`agents-plugin-tool/internal/wsdashboard/daemon_bridge.go:709-716,754-758`, no `DisallowUnknownFields`). Omitted `ttl_sec` defaults to `0` (existing one-shot approval) for single-mode requests; bundle-mode requests are new, so no legacy single-approve reply applies to them and an omitted `ttl_sec` on a bundle is rejected per (156); an older daemon ignores an extra `ttl_sec` field if sent by a newer client (**T0**).
- **Additive local HTTP routes (`GET /api/daemon/grants`, `POST /api/daemon/grants/revoke`):** Registered alongside `DaemonBridgeReplyPath` in `agents-plugin-tool/internal/wsdashboard/daemon_http.go:84`. Older dashboard pages never call them; new pages only talk to the daemon serving their own assets (**T0**).
- **Additive WS/SSE event (`daemon-grant-state`) & additive fields on `daemon-confirm-request`:** `openStream`'s message handler (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js:300-301,600`) dispatches strictly via `Object.prototype.hasOwnProperty.call(on.events, m.event)`, silently ignoring unknown event names, and `showDaemonConfirm` (`dashboard-daemon-confirm.js:361-381`) reads only fields it knows (**T0**).
- **Zero persisted schema changes:** Pure in-memory store (`0` files written or modified). Downgrading or reopening with an older binary loses no stored data and requires no migration (**T0**).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)

Read each `Convention:` manual above before editing files under its declared paths.

### Operational, Security & Testing Guardrails

1. **Zero File I/O (`performance.md`):** The TTL grant store and SSE broadcasts stay strictly in memory (0 file touches on grant, lookup, countdown tick, expiry, or revoke).
2. **Anti-Self-Approval:**
   - Every confirmation card, active grant pill/strip, and popover DOM node MUST carry `data-ws-dom-exclude="1"` so `ws/daemon.dom` / `ws/daemon.ui` never surfaces or targets them (`daemon_dom_ui.go:261-272`).
   - Every approval, deny, dismiss, and revoke click handler MUST enforce `event.isTrusted === true`.
   - `isDaemonCurlForbiddenPath` (`daemon_curl.go:78-125`) MUST forbid `/api/daemon/grants` and `/api/daemon/grants/` (matching `DaemonBridgeReplyPath` at line 87) so no agent can inspect or mutate grants via `daemon.curl`.
   - `GET /api/daemon/grants` and `POST /api/daemon/grants/revoke` MUST enforce `TrustedWrite`-equivalent local viewer checks (`localViewer` for GET, `localViewer && sameOrigin && !crossSiteFetch` for POST) behind `accessGuard`.
3. **Preserve Existing Shell CSS & Asset Tests:** Keep non-shell fallback rules verified by `TestIdeShellDaemonConfirmOverlayCSS` (`agents-plugin-tool/internal/wsdashboard/ide_shell_test.go:514-552`), keep `dashboard-daemon-confirm.css` ordered before `dashboard-daemon-guide.css` and `dashboard-ide-shell.css` (order at `pages.go#L245-L248`; only the ide-shell ordering is asserted, at `ide_shell_test.go#L523-L527` — a search of `asset_source_test.go` and `testdata/daemon-guide.test.cjs` for these css names returned nothing), and update `testdata/daemon-confirm-dock.test.cjs` as needed.
4. **11-Locale i18n Parity:** Update all 11 locale tables in `agents-plugin-tool/internal/wsi18n/tables/` (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`) simultaneously for every new `js.dc.*` key (existing keys sit at lines 803–808 in each table).
5. **Remote `go test` on `w5090`:** Routine `go test` MUST run on `w5090` via `D:/sys_lock.sh remote w5090 run` — never run `go test` locally on Windows (AhnLab V3 interference).

## Embedded Contracts & UI Blueprint

### Wire API & SSE Event Contract

```text
POST /api/daemon/bridge-reply   (TrustedWrite: localViewer && sameOrigin && !crossSiteFetch)
  Request:  { request_id, nonce, tab_id, decision: "approve"|"deny"|"dismiss", ttl_sec?: int }
            // Single mode: ttl_sec = 0 (1x) | 300 (5m) | 900 (15m)
            // Bundle mode: ttl_sec = requested_ttl_sec (60..1800) | shorter_ttl_sec (e.g. 300)
            // Server validates ttl_sec per (156), no clamping: any other value (incl. omitted on a bundle)
            // -> 400 { error: "invalid_ttl" }, request stays pending.
  Response: { ok: true, granted_scopes?: string[], auto_approved_ids?: string[] }

GET /api/daemon/grants          (accessGuard + localViewer, Cache-Control: no-store)
  Query:    ?session_id=<reply_id>   (optional filter; omitted returns all active grants)
  Response: {
    ok: true,
    grants: [
      {
        grant_id: "grant-...",
        caller_session_id: "<reply_id>",
        caller_label: "<session display title, fallback reply_id>",   // (158)
        scope: "daemon.curl:POST:/api/...",
        kind: "curl" | "ui" | "mcp",
        label: "<concise display label>",
        source: "<origin descriptor, e.g. reactive_5m | reactive_15m | bundle_15m>",
        ttl_sec: 900,
        created_at: 1733100000000,
        expires_at: 1733100900000
      }
    ]
  }

POST /api/daemon/grants/revoke  (TrustedWrite: localViewer && sameOrigin && !crossSiteFetch)
  Request:  { grant_id: "grant-..." }  OR  { all: true, caller_session_id?: "<reply_id>" }
            // UI per (158): per-grant × -> { grant_id }; inline Revoke and Revoke all -> { all: true } (every session)
  Response: { ok: true, revoked_count: int, revoked_scopes: string[] }

WS/SSE event: daemon-confirm-request  (additive fields on confirmPushPayload)
  Single mode:
    {
      request_id, nonce, tab_id,
      mode: "single",
      caller_session_id, caller_label,
      tool, kind: "curl"|"ui"|"mcp",
      method?, path?, action?, target_label?, fill_value?,
      scope, scope_label?,
      summary, expires_in_ms
    }
  Bundle mode (daemon.request_permission):
    {
      request_id, nonce, tab_id,
      mode: "bundle",
      caller_session_id, caller_label,
      tool: "daemon.request_permission",
      requested_ttl_sec,       // duration_minutes * 60 (60..1800)
      shorter_ttl_sec,         // 300 when duration_minutes > 5, else 0
      reason,
      scopes: [ { scope, kind: "curl"|"ui"|"mcp", label } ],
      summary, expires_in_ms
    }

WS/SSE event: daemon-grant-state  (broadcast to connected local bridge tabs on grant add/extend/revoke; no expiry broadcast, clients drop expired entries locally per (162))
  {
    grants: [ { grant_id, caller_session_id, caller_label, scope, kind, label, source, ttl_sec, created_at, expires_at } ]
  }
```

### DOM & Dock Contract (Verbatim from Approved Mockup `752d42d23`)

```html
<!-- 1. Unified Confirmation Card (Single & Bundle, Pane & Messenger & Shell Fallback) -->
<section class="daemon-confirm-banner"
         data-daemon-confirm
         data-dc-dock="pane|messenger"        <!-- omitted in shell fallback -->
         data-dc-mode="single|bundle"
         data-request-id="..."
         data-ws-dom-exclude="1">
  <div class="daemon-confirm-copy">
    <div class="daemon-confirm-hd">
      <strong><!-- Title: single vs bundle --></strong>
      <!-- bundle only: --> <span class="dc-ttl-pill"><!-- {N}m --></span>
      <!-- when dcQueue.length > 0: --> <span class="dc-queue-badge"><!-- +{N} queued --></span>
      <span class="daemon-confirm-timer" data-dc-timer="1" data-deadline="..." data-urgent="0|1"><!-- {S}s --></span>
    </div>

    <!-- single mode -->
    <div class="dc-target-row">
      <code class="daemon-confirm-badge"><span class="dc-kind-dot" data-kind="curl|ui|mcp"></span>...</code>
    </div>
    <p class="daemon-confirm-summary">...</p>

    <!-- bundle mode -->
    <p class="dc-reason-box">...</p>
    <div class="dc-scope-list">
      <code class="dc-scope-chip" title="..."><span class="dc-kind-dot" data-kind="curl|ui|mcp"></span>...</code>
    </div>

    <p class="daemon-confirm-error" role="alert" hidden>...</p>
  </div>

  <div class="daemon-confirm-controls">
    <div class="dc-ctl-primary">
      <!-- single: Approve (pri, ttl_sec=0), 5m (ttl, ttl_sec=300), 15m (ttl, ttl_sec=900) -->
      <!-- bundle: Approve {N}m (pri, ttl_sec=requested_ttl_sec), optional 5m only (ttl, ttl_sec=shorter_ttl_sec) -->
    </div>
    <div class="dc-ctl-secondary">
      <span class="dc-ctl-hint"><!-- narrow-dock helper hint --></span>
      <button type="button" class="btn deny" data-daemon-confirm-action="deny">...</button>
      <button type="button" class="btn daemon-confirm-close" data-daemon-confirm-action="dismiss" aria-label="...">×</button>
    </div>
  </div>
</section>

<!-- 2. Regular Session Pane (> 400px): Active-TTL Capsule inside .composer > .cbadges -->
<div class="dc-grant-slot" data-ws-dom-exclude="1">
  <div class="dc-grant-pill" data-grant-summary="pane" data-expiring="0|1" data-ws-dom-exclude="1">
    <button type="button" class="dc-grant-trigger" aria-expanded="false|true" aria-haspopup="dialog">
      <span class="dc-grant-dot"></span>
      <span><!-- Active control --></span>
      <span class="dc-grant-sep">·</span>
      <span><!-- {N} --></span>
      <span class="dc-grant-sep">·</span>
      <span class="dc-grant-time" data-grant-max="1">MM:SS</span>
      <span class="dc-grant-caret">▴</span>
    </button>
    <span class="dc-grant-divider"></span>
    <button type="button" class="dc-grant-revoke"><!-- Revoke --></button>
  </div>
  <!-- When expanded: .dc-grant-pop (upward, right: 0, width: 316px, z-index: 60) -->
</div>

<!-- 3. Companion Messenger (360px): Slim Full-Width Strip directly above .ws-cm-composer -->
<div class="dc-grant-strip-wrap" data-ws-dom-exclude="1">
  <div class="dc-grant-strip" data-grant-summary="messenger" data-expiring="0|1" data-ws-dom-exclude="1">
    <button type="button" class="dc-grant-trigger" aria-expanded="false|true" aria-haspopup="dialog">
      <span class="dc-grant-dot"></span>
      <span><!-- Active control --></span>
      <span class="dc-grant-sep">·</span>
      <span><!-- {N} --></span>
      <span class="dc-grant-sep">·</span>
      <span class="dc-grant-time" data-grant-max="1">MM:SS</span>
      <span class="dc-grant-caret">▴</span>
    </button>
    <button type="button" class="dc-grant-revoke"><!-- Revoke --></button>
  </div>
  <!-- When expanded: .dc-grant-pop (left: 8px; right: 8px; width: auto; bottom: calc(100% + 6px); z-index: 60) -->
</div>

<!-- 4. Borderless Scope Popover (.dc-grant-pop) -->
<div class="dc-grant-pop" role="dialog" aria-label="..." data-ws-dom-exclude="1">
  <div class="dc-pop-hd">
    <span class="dc-pop-title">...</span>
    <span class="dc-pop-count"><!-- {N} --></span>
    <button type="button" class="dc-pop-all-revoke"><!-- Revoke all --></button>
  </div>
  <div class="dc-pop-list">
    <div class="dc-pop-item">
      <div class="dc-pop-item-meta">
        <div class="dc-pop-item-scope"><span class="dc-kind-dot" data-kind="curl|ui|mcp"></span>...</div>
        <div class="dc-pop-item-sub">...</div>
      </div>
      <span class="dc-pop-item-ttl" data-grant-exp="..." data-expiring="0|1">MM:SS</span>
      <button type="button" class="dc-pop-item-revoke" aria-label="...">×</button>
    </div>
  </div>
  <div class="dc-pop-foot">...</div>
</div>
```

### Portable Production CSS Blueprint (PART 4 of `styles.css`, Commit `752d42d23`)

Port these exact tokens, layout rules, and responsive breakpoints into `agents-plugin-tool/internal/wsdashboard/assets/dashboard-daemon-confirm.css` (keeping `html:root` specificity for docked rules and preserving the non-shell fallback rules tested by `TestIdeShellDaemonConfirmOverlayCSS`):

```css
/* Pane host clearance: when grants are active in .cbadges, add 18px bottom clearance
   to the fixed .dc-pane-host overlay so the card never collides with the 25px pill. */
.dc-pane-host {
  position: fixed;
  z-index: var(--z-panels, 40);
  display: flex;
  align-items: flex-end;
  justify-content: center;
  box-sizing: border-box;
  padding: 8px 4px;
  pointer-events: none;
  overflow: hidden;
}
.dc-pane-host[data-has-grants="1"] { padding-bottom: 18px; }

/* Unified docked confirmation card */
html:root .daemon-confirm-banner[data-dc-dock] {
  display: flex;
  flex-direction: column;
  flex-wrap: nowrap;
  align-items: stretch;
  gap: 9px;
  box-sizing: border-box;
  min-width: 0;
  max-width: 100%;
  margin: 0;
  padding: 10px 11px 10px 13px;
  border: 0;
  border-radius: 11px;
  background: color-mix(in srgb, var(--wb-warn) 11%, var(--wb-card));
  box-shadow:
    inset 3px 0 var(--wb-warn),
    inset 0 0 0 1px color-mix(in srgb, var(--wb-warn) 26%, transparent),
    var(--wb-shadow-hi);
  color: var(--wb-fg);
  font-size: 12px;
  pointer-events: auto;
  word-break: keep-all;
}
html:root .daemon-confirm-banner[data-dc-dock="pane"] {
  flex: 0 1 auto;
  width: 100%;
  max-width: 560px;
  max-height: 100%;
  margin: 0 auto;
}
html:root .daemon-confirm-banner[data-dc-dock="messenger"] {
  flex: none;
  margin: 0 8px 8px;
  border-radius: 12px;
  max-height: 54%;
}
html:root .daemon-confirm-banner[data-dc-mode="bundle"] {
  background: color-mix(in srgb, var(--wb-warn) 9%, var(--wb-card));
}

/* Header, pills, queue badge, timer */
.daemon-confirm-copy { flex: 0 1 auto; min-width: 0; min-height: 0; display: flex; flex-direction: column; gap: 6px; overflow-y: auto; overscroll-behavior: contain; }
.daemon-confirm-hd { display: flex; flex-wrap: wrap; align-items: center; gap: 5px 7px; min-width: 0; }
.daemon-confirm-hd strong { font-size: 12.8px; font-weight: 800; letter-spacing: -.01em; color: var(--wb-fg); white-space: nowrap; }
.dc-ttl-pill { display: inline-flex; align-items: center; height: 19px; padding: 0 7px; border-radius: 999px; background: color-mix(in srgb, var(--wb-primary) 18%, var(--wb-card)); color: var(--wb-primary); font-size: 10.5px; font-weight: 800; white-space: nowrap; }
.dc-queue-badge { display: inline-flex; align-items: center; height: 19px; padding: 0 7px; border-radius: 999px; background: color-mix(in srgb, var(--wb-fg) 10%, var(--wb-card)); color: var(--wb-fg); font-size: 10.5px; font-weight: 700; font-variant-numeric: tabular-nums; white-space: nowrap; }
.daemon-confirm-timer { margin-left: auto; font-size: 11px; font-weight: 700; color: var(--wb-muted-fg); font-variant-numeric: tabular-nums; white-space: nowrap; }
.daemon-confirm-timer[data-urgent="1"] { color: var(--wb-warn); }

/* Single target badge & bundle reason/scope chips */
.dc-target-row { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 8px; min-width: 0; }
.daemon-confirm-badge { display: inline-flex; align-items: center; gap: 5px; max-width: 100%; padding: 3px 8px; border-radius: 6px; background: var(--wb-well); color: var(--wb-fg); font: 700 11px/1.35 var(--wb-mono); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.dc-kind-dot { width: 6px; height: 6px; border-radius: 50%; flex: none; background: var(--wb-warn); }
.dc-kind-dot[data-kind="ui"] { background: var(--wb-primary); }
.dc-kind-dot[data-kind="curl"] { background: var(--wb-warn); }
.dc-kind-dot[data-kind="mcp"] { background: var(--wb-ok); }
.dc-reason-box { margin: 0; padding: 7px 9px; border-radius: 8px; background: color-mix(in srgb, var(--wb-well) 82%, transparent); font-size: 11.8px; line-height: 1.48; color: var(--wb-fg); word-break: keep-all; }
.dc-scope-list { display: flex; flex-wrap: wrap; gap: 5px; min-width: 0; }
.dc-scope-chip { display: inline-flex; align-items: center; gap: 5px; max-width: 100%; padding: 3px 8px; border-radius: 6px; background: var(--wb-well); color: var(--wb-fg); font: 600 10.6px/1.35 var(--wb-mono); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }

/* Responsive controls:
   > 400px / [data-dc-dock="pane"]: 1-row bar (.dc-ctl-primary left, .dc-ctl-secondary right)
   <= 400px / [data-dc-dock="messenger"]: 2-row stack */
.daemon-confirm-controls { flex: none; display: flex; align-items: center; justify-content: space-between; gap: 8px; min-width: 0; }
.dc-ctl-primary, .dc-ctl-secondary { display: flex; align-items: center; gap: 6px; min-width: 0; }
.dc-ctl-secondary { margin-left: auto; }
.dc-ctl-hint { display: none; font-size: 10.8px; color: var(--wb-muted-fg); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; min-width: 0; }
.daemon-confirm-controls .btn { display: inline-flex; align-items: center; justify-content: center; min-height: 30px; padding: 0 11px; border: 0; border-radius: 8px; background: var(--wb-muted); color: var(--wb-fg); font: 700 11.8px/1 var(--wb-sans); white-space: nowrap; cursor: pointer; }
.daemon-confirm-controls .btn.pri { background: var(--wb-primary); color: var(--wb-primary-fg); }
.daemon-confirm-controls .btn.ttl { background: color-mix(in srgb, var(--wb-primary) 18%, var(--wb-card)); color: color-mix(in srgb, var(--wb-primary) 86%, var(--wb-fg)); }
.daemon-confirm-controls .btn.ttl:hover:not(:disabled) { background: color-mix(in srgb, var(--wb-primary) 27%, var(--wb-card)); }
.daemon-confirm-controls .btn.deny { background: transparent; color: var(--wb-muted-fg); }
.daemon-confirm-controls .btn.deny:hover:not(:disabled) { background: color-mix(in srgb, var(--wb-fail) 16%, transparent); color: var(--wb-fail); }
.daemon-confirm-controls .btn.daemon-confirm-close { width: 30px; min-width: 30px; padding: 0; background: transparent; color: var(--wb-muted-fg); font-size: 16px; line-height: 1; }

/* Narrow dock (<= 400px pane or [data-dc-dock="messenger"]): 2-row controls */
.daemon-confirm-banner[data-dc-dock="messenger"] .daemon-confirm-controls,
.daemon-confirm-banner[data-dc-narrow="1"] .daemon-confirm-controls { flex-direction: column; align-items: stretch; gap: 6px; }
.daemon-confirm-banner[data-dc-dock="messenger"] .dc-ctl-primary,
.daemon-confirm-banner[data-dc-narrow="1"] .dc-ctl-primary { display: grid; grid-template-columns: 1.35fr 1fr 1fr; gap: 6px; width: 100%; }
.daemon-confirm-banner[data-dc-dock="messenger"][data-dc-mode="bundle"] .dc-ctl-primary,
.daemon-confirm-banner[data-dc-narrow="1"][data-dc-mode="bundle"] .dc-ctl-primary { display: flex; gap: 6px; }
.daemon-confirm-banner[data-dc-dock="messenger"][data-dc-mode="bundle"] .dc-ctl-primary .btn.pri,
.daemon-confirm-banner[data-dc-narrow="1"][data-dc-mode="bundle"] .dc-ctl-primary .btn.pri { flex: 1 1 auto; }
.daemon-confirm-banner[data-dc-dock="messenger"][data-dc-mode="bundle"] .dc-ctl-primary .btn.ttl,
.daemon-confirm-banner[data-dc-narrow="1"][data-dc-mode="bundle"] .dc-ctl-primary .btn.ttl { flex: 0 0 auto; min-width: 78px; }
.daemon-confirm-banner[data-dc-dock="messenger"] .dc-ctl-primary .btn,
.daemon-confirm-banner[data-dc-narrow="1"] .dc-ctl-primary .btn { min-height: 33px; padding: 0 10px; }
.daemon-confirm-banner[data-dc-dock="messenger"] .dc-ctl-secondary,
.daemon-confirm-banner[data-dc-narrow="1"] .dc-ctl-secondary { margin-left: 0; width: 100%; justify-content: flex-end; gap: 4px; padding-top: 2px; }
.daemon-confirm-banner[data-dc-dock="messenger"] .dc-ctl-hint,
.daemon-confirm-banner[data-dc-narrow="1"] .dc-ctl-hint { display: block; margin-right: auto; }
.daemon-confirm-banner[data-dc-dock="messenger"] .dc-ctl-secondary .btn,
.daemon-confirm-banner[data-dc-narrow="1"] .dc-ctl-secondary .btn { min-height: 26px; padding: 0 9px; font-size: 11.4px; }
.daemon-confirm-banner[data-dc-dock="messenger"] .dc-ctl-secondary .btn.daemon-confirm-close,
.daemon-confirm-banner[data-dc-narrow="1"] .dc-ctl-secondary .btn.daemon-confirm-close { width: 26px; min-width: 26px; padding: 0; }

/* Active-TTL Grant Pill (25px in .composer > .cbadges) & Slim Strip (32px above .ws-cm-composer) */
.dc-grant-slot { position: relative; display: inline-flex; align-items: center; flex: none; }
.dc-grant-pill { display: inline-flex; align-items: center; height: 25px; padding: 0 3px 0 0; border-radius: 999px; background: var(--wb-card); box-shadow: inset 0 0 0 1.5px color-mix(in srgb, var(--wb-ok) 46%, transparent), var(--wb-shadow-hi); color: var(--wb-fg); font-size: 11.3px; font-weight: 700; line-height: 1; font-variant-numeric: tabular-nums; }
.dc-grant-pill[data-expiring="1"] { box-shadow: inset 0 0 0 1.5px color-mix(in srgb, var(--wb-warn) 56%, transparent), var(--wb-shadow-hi); }
.dc-grant-strip-wrap { flex: none; position: relative; }
.dc-grant-strip { display: flex; align-items: center; gap: 6px; min-height: 32px; padding: 4px 8px 4px 10px; background: color-mix(in srgb, var(--wb-ok) 9%, var(--ws-cm-header)); box-shadow: inset 0 1px 0 color-mix(in srgb, var(--wb-ok) 22%, transparent); color: var(--wb-fg); font-size: 11.4px; font-weight: 700; font-variant-numeric: tabular-nums; }
.dc-grant-strip[data-expiring="1"] { background: color-mix(in srgb, var(--wb-warn) 11%, var(--ws-cm-header)); box-shadow: inset 0 1px 0 color-mix(in srgb, var(--wb-warn) 26%, transparent); }
.dc-grant-dot { width: 7px; height: 7px; border-radius: 50%; flex: none; background: var(--wb-ok); box-shadow: 0 0 0 2px color-mix(in srgb, var(--wb-ok) 22%, transparent); }
.dc-grant-pill[data-expiring="1"] .dc-grant-dot, .dc-grant-strip[data-expiring="1"] .dc-grant-dot { background: var(--wb-warn); box-shadow: 0 0 0 2px color-mix(in srgb, var(--wb-warn) 26%, transparent); }
.dc-grant-time { font-family: var(--wb-mono); font-size: 11px; font-weight: 700; color: var(--wb-ok); }
.dc-grant-pill[data-expiring="1"] .dc-grant-time, .dc-grant-strip[data-expiring="1"] .dc-grant-time { color: var(--wb-warn); }

/* Upward Borderless Active-Grant Scope Popover (z-index: 60) */
.dc-grant-pop { position: absolute; z-index: var(--z-popovers, 60); bottom: calc(100% + 8px); right: 0; width: 316px; max-width: calc(100vw - 36px); padding: 10px; border-radius: 10px; background: var(--wb-card); color: var(--wb-fg); box-shadow: var(--wb-shadow-hi), inset 0 0 0 1px var(--wb-line); display: flex; flex-direction: column; gap: 8px; }
.dc-grant-strip-wrap .dc-grant-pop { left: 8px; right: 8px; width: auto; bottom: calc(100% + 6px); }
.dc-pop-list { display: flex; flex-direction: column; gap: 4px; max-height: 204px; overflow-y: auto; scrollbar-width: thin; }
.dc-pop-item { display: flex; align-items: center; gap: 8px; padding: 6px 7px; border-radius: 7px; background: var(--wb-well); }
```

## Prior Decisions

- supersedes 261128-feat-ws-dashboard-control-mcp-api (1728)=a and 261127-feat-ws-companion-layered-agents-and-naming (1742)/(1750) one-shot clause ("an approval is one-shot, bound to the request id"): per (165)=a, one approval may cover one exact scope for one session for up to 30 minutes across `daemon.curl:`, `daemon.ui:`, and `mcp:`; the (1742) classification of which calls require approval stays intact.

- 261128-feat-ws-dashboard-control-mcp-api (2026-11-28, Decisions (1728)=a & (1742)): "Shared top-level shell 1-Click Confirmation Gate: server-side fail-closed classification (never model-judged); GET and HEAD on ws/daemon.curl immediate" — bearing: constrains
- 261128-feat-ws-dashboard-control-mcp-api (2026-11-28, aa6a7ac0): "POST /api/daemon/bridge-reply sits behind outer accessGuard + TrustedWrite + constant-time single-use nonce + foreign-tab check + 8 MiB payload cap" — bearing: constrains
- 261127-feat-ws-companion-layered-agents-and-naming (2026-11-28, 4ad0e631): "Auto-granted companion-work top-level sessions access to ws/daemon.{curl,tabs,dom,ui,screenshot} ... while keeping companion-body, worker subagents, and non-opt-in leads strictly blocked." — bearing: supports
- 4ad0e631 (2026-11-28, commit): "Added memory-only CompanionPhoneStore approval pause state (PendingApproval) bridged from RequestDaemonConfirmation(CompanionPause=true) ... (zero disk I/O)." — bearing: constrains
- 261127-feat-ws-companion-layered-agents-and-naming (2026-11-27, Decisions (1750)): "The (1742) gate is enforced at MCP dispatch for the companion-work session, not only on ws/daemon.curl/ws/daemon.ui." — bearing: constrains
- 04039f3f (2026-11-28, commit): "/api/config/* blocked for daemon.curl: Tier B screenshot subrequests to /api/config now fail too" — bearing: constrains
- bc6fa044 (2026-11-23, commit): "The MCP tools take their owner only from the connection's trusted conversation binding (Server.conversation); they are unlisted (filteredTools) unless the runner says that conversation is an open hosted lead." — bearing: supports
- 752d42d2 (2026-12-02, commit): "Created standalone interactive UI mockup for unified control-action timed approval (Approve / 5m / 15m / Deny), proactive daemon.request_permission bundle card, active TTL countdown pill/strip" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsdashboard/daemon_bridge.go, daemon_curl.go, daemon_dom_ui.go, daemon_http.go, companion_brain_prompt.go; mcp/daemon_tools.go, server_inventory.go, server_dispatch.go; wsagent/runner_events.go, runner_finish_close.go; cmd/ws-mcp/dashboard_runner.go; dashboard-daemon-confirm.js/.css, dashboard-stream.js, wsi18n tables (11) |
| scope.surface | cross-module | wsdashboard, mcp, wsagent, cmd/ws-mcp, dashboard frontend assets, wsi18n; new MCP tool and HTTP routes |
| scope.new_public_symbol | yes | daemon.request_permission tool, Daemon.DaemonRequestPermission, Daemon.RevokeDaemonGrantsForSession, GET /api/daemon/grants, POST /api/daemon/grants/revoke (none exist today; search of wsdashboard and mcp found no grant store) |
| scope.new_type_contract | yes | DaemonControlHost gains DaemonRequestPermission (daemon_tools.go#L25-L32); DaemonConfirmRequest, confirmPushPayload and daemonBridgeReplyRequest gain fields; new daemon-grant-state event |
| scope.test_surface | existing | wsdashboard/daemon_bridge_test.go, daemon_curl_test.go, ide_shell_test.go#L514-L552, mcp/daemon_tools_test.go, testdata/daemon-confirm-dock.test.cjs; ticket names no new test file |
| complexity.reuse_points | confirmed | normalizeDaemonCurlMethod, validateDaemonCurlPath, isDaemonCurlForbiddenPath (daemon_curl.go#L78-L183), RequestDaemonConfirmation, BeginApprovalPause/EndApprovalPause, guide.pushTo pattern, dcPlace/showDaemonConfirm all read |
| complexity.side_effect_risk | high | changes the shared approval path used by daemon.curl, daemon.ui and companion-work gate, plus wsagent close and access-revoke hooks |
| risk.correctness | high | concurrent pending-queue auto-approval, TTL expiry and four revocation triggers across daemon, runner and UI |
| risk.fit | moderate | extends existing bridge/confirm design, but touches single-shell dock, 11 locales and spans two phases |
| risk.test | high | needs remote-only Go runs, browser/visual checks at 360px and 520px, and new JS and i18n coverage |
| risk.security_or_contract | high | grants authority to mutating dashboard control; scope normalization, session isolation and anti-self-approval must hold |

## Phases

### Phase 1: Backend In-Memory TTL Grant Store, `daemon.request_permission` MCP Tool, Revocation Hooks & HTTP/SSE Contract

Implement the full server-side timed approval & proactive permission engine with zero disk I/O. This phase may land on `develop` before Phase 2 but ships in the same release (163).

1. **Canonical Scope Normalization & In-Memory TTL Grant Store (`internal/wsdashboard/daemon_grants.go`):**
   - Implement exact scope parser/validator supporting ONLY:
     - `daemon.curl:<METHOD>:<normalized_path>` (reusing `normalizeDaemonCurlMethod`, `validateDaemonCurlPath`, and `isDaemonCurlForbiddenPath`; rejecting `GET`/`HEAD`, wildcards, query strings, and all forbidden paths).
     - `daemon.ui:click_ref` and `daemon.ui:fill_ref`.
     - `mcp:<tool_name>` (non-empty canonical tool name, no wildcards/whitespace, never `daemon.*`; accepted only from `companion-work` callers (164)).
   - Extend `isDaemonCurlForbiddenPath` (`daemon_curl.go:78-125`) to permanently block `/api/daemon/grants` and `/api/daemon/grants/` alongside `DaemonBridgeReplyPath`.
   - Implement pure in-memory `daemonGrantStore` on `Daemon` (mutex-protected map keyed by `(callerSessionID, scopeKey)`, injectable clock for deterministic tests, 0 file touches):
     - `Check(callerSessionID, scopeKey)` (prunes expired entries lazily and checks `expires_at > now`).
     - `HasAllWithMinTTL(callerSessionID, scopes, minTTL)` (fast-pass check for `daemon.request_permission`).
     - `Grant(callerSessionID, items, ttl, source)` (upserts/extends via `max(existing.expires_at, now+ttl)` and broadcasts `daemon-grant-state` to connected bridge tabs).
     - `RevokeGrant(grantID)`, `RevokeScope(callerSessionID, scopeKey)`, `RevokeSession(callerSessionID)`, `RevokeAll()` — each removes matching grants and broadcasts `daemon-grant-state`.
     - `List(optionalSessionID)` (prunes expired entries and returns sorted active grant snapshots, each with `caller_label` (158)).
     - No expiry timer and no expiry broadcast; pruning is lazy (162).
   - Ensure newly connected local bridge tabs receive an initial `daemon-grant-state` push when active grants exist (`daemon_bridge.go` `newStream`/`handleFrame` analogous to `guide.pushTo`).

2. **Wire `s.conversation` Caller Binding & Reactive/Proactive Confirmation Flow:**
   - Add `SessionID string` to `DaemonCurlRequest` (`daemon_curl.go`) and `DaemonUIRequest` (`daemon_dom_ui.go`), and `CallerSessionID`, `CallerLabel` (158), `Scope`, `Kind`, `ScopeLabel`, `Mode`, `RequestedTTLSec`, `ShorterTTLSec`, `Reason`, `Scopes` to `DaemonConfirmRequest` / `confirmPushPayload` (`daemon_bridge.go`).
   - Populate `SessionID: s.conversation` in `handleDaemonCurl`, `handleDaemonUI`, `handleDaemonRequestPermission`, and `CallerSessionID: s.conversation` plus `Scope: "mcp:" + <canonical tool name>` in `companionWorkApprovalGate` (`mcp/daemon_tools.go`, `mcp/server_inventory.go`); `handleDaemonCurl`/`handleDaemonUI` set `Scope` to the normalized `daemon.curl:` / `daemon.ui:` key.
   - In `RequestDaemonConfirmation`:
     - After tab selection (a missing tab still fails closed `no_active_tab`, (159)) and before pushing a banner, if `req.CallerSessionID != ""` and `req.Scope != ""` and the store holds an active grant for `(req.CallerSessionID, req.Scope)`, return `{Approved: true}` immediately (no banner, no `companionPhone` pause).
     - On `approve` with validated `ttl_sec > 0` (`300` or `900` for single mode; requested or shorter preset in `60..1800` for bundle mode), record the grant(s) in `daemonGrantStore` and auto-approve any other queued `pending` single-action confirmations for the same `callerSessionID` whose scope is now covered (sending `daemon-confirm-clear` for auto-approved requests).
     - On `deny`, call `RevokeScope` for that `(callerSessionID, scope)` (or each scope in a denied bundle) so explicit denial immediately revokes any pre-existing grant on that scope.
   - Add `DaemonRequestPermission(ctx, req)` on `wsdashboard.Daemon` (and `DaemonControlHost` interface in `mcp/daemon_tools.go`): validates `1..30` minutes, non-empty `reason`, normalized deduplicated `scopes`, fast-passes if all requested scopes already have `>= duration` remaining TTL, otherwise blocks behind a `mode: "bundle"` confirmation banner (with `CompanionPause` for `companion-work`). The tool returns the (160) result shape: success JSON `{ approved, fast_pass, granted_ttl_sec, scopes, expires_at }`, failures as `DaemonControlError` via `daemonControlErrorResponse`.

3. **MCP Tool Registration (`internal/mcp/daemon_tools.go`, `server_dispatch.go`):**
   - Register `daemon.request_permission` in `daemonCoreTools()` -> `daemonControlTools()` and dispatch it in `handleDaemonTool` / `callTool`.
   - Confirm exposure rules via tests: visible & callable ONLY by opted-in top-level leads (`DashboardControlAccess`) and `companion-work`; hidden and refused for regular workers and `companion-body`.

4. **HTTP Endpoints & Instant Revocation Hooks:**
   - Extend `daemonBridgeReplyRequest` (`daemon_bridge.go:709-716`) with `TTLSec int` (`json:"ttl_sec,omitempty"`), validated per (156) before the pending entry is deleted (`400 invalid_ttl`, request stays pending).
   - Register `GET /api/daemon/grants` and `POST /api/daemon/grants/revoke` in `daemon_http.go` beside `DaemonBridgeReplyPath` (strict local-viewer / `TrustedWrite` + `!crossSiteFetch` guards).
   - Wire instant session revocation callbacks from `wsagent.Runner` to `Daemon.RevokeDaemonGrantsForSession(replyID)`:
     - When `setDashboardControlAccess(false)` executes (`wsagent/runner_events.go:701-718`).
     - When a conversation closes/stops (`wsagent/runner_finish_close.go:7-34`) and on every process exit of the conversation, including crash and stop of a resumable conversation (161; hook in the process-exit path beside `conv.notifyProcessCrash`, `runner_events_process.go:90-94`, but for every session, not only companion roles, and outside its `compactRecoveryHold`/`quitting`/`closed` guard so every exit — including compaction-recovery and idle restarts — revokes; an occasional re-prompt after compaction is expected and accepted as fail-closed), wired through `wsagent.Options` in `cmd/ws-mcp/dashboard_runner.go`.

5. **Companion Brain Prompt Guidance:**
   - Add one concise line in `companionBrainHeadBody` (`agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go#L29-L63`, guideline bullets at `#L42-L52`) noting that before multi-step dashboard control workflows, Brain may call `ws/daemon.request_permission` to request explicit scoped permissions for N minutes in a single prompt.

**Deferred to Phase 2:** Dashboard frontend UI rendering for single/bundle timed presets, active TTL pill/strip + scope popover, and 11-locale i18n updates.

**Phase 1 Verification Boundary:**
- Run on `w5090` via `D:/sys_lock.sh remote w5090 run`, from `agents-plugin-tool/`:
  - `go test ./internal/wsdashboard/... -run "TestDaemon.*|TestCompanionBrainPrompt.*"`
  - `go test ./internal/mcp/... -run "TestDaemon.*|TestCompanionWork.*"`
  - `go test ./internal/wsagent/... -run "Test.*DashboardControlAccess.*|Test.*Close.*"`
- Verify: exact scope normalization & wildcard/forbidden-path rejection (including `/api/daemon/grants*`), caller-session isolation (`sessionA` grant never approves `sessionB`), fast-pass on sufficient remaining TTL, bundle approval granting all listed scopes and auto-approving matching queued confirmations, explicit `deny` revoking existing scope grants, instant revocation on `POST /api/daemon/grants/revoke`, `setDashboardControlAccess(false)`, session close, and process exit/crash (161), a matching grant with no visible tab still failing `no_active_tab` (159), `caller_label` populated on confirm payloads and grant snapshots with reply-ID fallback (158), the (160) tool result shape for fast-pass, shorter-preset approval and each failure code, and T0 backward-compatibility (omitted `ttl_sec` = 1-shot approval in single mode), and `invalid_ttl` rejection leaving the request pending for out-of-preset `ttl_sec` and for an omitted/`0` `ttl_sec` approve on a bundle.

### Result (a61b372b) - 2026-12-02

- **Landed commits:** `f7f78709` (in-memory TTL grant store, scope normalization, `/api/daemon/grants` & `/api/daemon/grants/revoke`, bridge contract, Companion Brain prompt guidance), `ede2d4b7` (`daemon.request_permission` MCP registration, `s.conversation` caller binding, `wsagent` revocation hooks and `AgentRecordSnapshot.Label`, `cmd/ws-mcp` wiring), `813d5114` & `a61b372b` (hardened `RevokeDaemonGrantsForSession` to cancel pending confirmations for the revoked session with lock-safe tab liveness check, documented `/api/daemon/grants*` in `daemon.curl` description, and `gofmt` alignment).
- **Decisions:**
  - `RevokeDaemonGrantsForSession` cancels any still-pending confirmation belonging to the revoked session (`daemon-confirm-clear` + dismissed waiter) so a late approval click after session exit/revocation returns `409 Conflict` and never mints an orphaned grant for a resumed `ReplyID` (Decision 161).
  - Kept `newAgentRunner` and `newAgentRunnerWithHired` signatures unchanged in `cmd/ws-mcp` by threading `OnRevokeDaemonGrants` through `newAgentRunnerWithHooks`.
- **Verification (remote on `w5090`):**
  - `go vet ./...`: PASS
  - `go test -race ./internal/wsdashboard/... -run "TestDaemon.*|TestCompanionBrainPrompt.*|TestIdeShellDaemonConfirmOverlayCSS"`: PASS (25.168s; includes `TestDaemonRevokeSessionCancelsPendingConfirmation`)
  - `go test -race ./internal/mcp/... -run "TestDaemon.*|TestCompanionWork.*|TestListedToolSchemasFitByteCap"`: PASS (4.673s)
  - `go test ./internal/wsagent/... -run "Test.*DashboardControlAccess.*|Test.*Close.*|Test.*RevokeDaemonGrants.*"`: PASS (14.470s)
  - `go test -count=1 -short ./internal/wstestutil`: PASS (3.932s)
  - `go test -c ./cmd/ws-mcp`: PASS

### Phase 2: Unified Common-Chat UI, Active-TTL Pill/Strip & Popover, 11-Locale i18n & Visual Verification

Builds on Phase 1's landed HTTP/SSE/MCP contract to port the approved mockup (`752d42d23`) into production dashboard assets:

1. **Unified Confirmation Banner (`dashboard-daemon-confirm.js`, `dashboard-daemon-confirm.css`):**
   - Extend `showDaemonConfirm` / `renderDaemonConfirm` to handle both `mode: "single"` and `mode: "bundle"` (`daemon.request_permission`) payloads, rendering:
     - `.daemon-confirm-hd` with title, optional `.dc-ttl-pill` (bundle duration), optional `.dc-queue-badge` (`+N queued` whenever `dcQueue.length > 0`, updated dynamically when new requests queue), and urgent-aware (`<= 20s`) live 1-second countdown timer.
     - Single mode: `.dc-target-row` with `.dc-kind-dot[data-kind]` + `.daemon-confirm-badge`, concise `.daemon-confirm-summary`, and controls `[ Approve ]` (`ttl_sec: 0`), `[ 5m ]` (`ttl_sec: 300`), `[ 15m ]` (`ttl_sec: 900`), `[ Deny ]`, `[ × ]`.
     - Bundle mode: `.dc-reason-box`, `.dc-scope-list` of `.dc-scope-chip` pills with kind dots, and controls `[ Approve {N}m ]` (`ttl_sec: requested_ttl_sec`), optional `[ {M}m only ]` (`ttl_sec: shorter_ttl_sec` when `> 0`), `[ Deny ]`, `[ × ]`.
   - Maintain `data-dc-dock="pane|messenger"` (and shell fallback) plus `data-dc-narrow="1"` when docked pane width `<= 400px` so the 1-row (`> 400px`) vs 2-row (`<= 400px` / messenger) breakpoint matches the mockup verbatim.
   - Maintain `data-ws-dom-exclude="1"` on all banner, pane-host, pill, strip, and popover containers, and enforce `event.isTrusted === true` on every decision and revoke button.
   - Preserve non-shell fallback CSS rules asserted by `TestIdeShellDaemonConfirmOverlayCSS` (`ide_shell_test.go:514-552`).

2. **Active-TTL Grant Pill/Strip & Upward Popover (`dashboard-stream.js`, `dashboard-daemon-confirm.js`, `dashboard-daemon-confirm.css`, `dashboard-companion-messenger.js`):**
   - Wire `"daemon-grant-state"` in `dashboard-stream.js:600` (`on.events`) and fetch initial `GET /api/daemon/grants` on shell stream open/reconnect so active grants survive page reload within the same daemon lifetime.
   - Render the active grant indicator from the single top-level shell controller across both chat surfaces:
     - **Regular Session (`520px` pane):** mount `.dc-grant-slot` > `.dc-grant-pill` (`25px` capsule) into the active session frame's `.composer > .cbadges` (or, with no session frame and no messenger, the shell-level fallback dock beside the fallback confirmation card, (158)), and set `data-has-grants="1"` on `.dc-pane-host` for `18px` bottom clearance.
     - **Companion Messenger (`360px`):** mount `.dc-grant-strip-wrap` > `.dc-grant-strip` (`32px`, `flex: none`) inside `#companion-messenger` directly above `.ws-cm-composer` (both Tier-1 and Tier-2 Brain modes), with `dcPlace()` inserting `section[data-daemon-confirm]` above `.dc-grant-strip-wrap` when both are visible.
   - Every surface shows all active grants of every session (158): pill/strip `{N}` and max countdown cover all grants; the popover labels each grant with its `caller_label`, and the confirmation card shows the requesting session's `caller_label`.
   - Upward `.dc-grant-pop` (`role="dialog"`, `z-index: 60`, Escape & outside-click dismissal) displaying active scopes, source/label, live in-place 1-second `MM:SS` countdowns (`data-expiring="1"` at `<= 60s`), individual `×` revoke (`POST /api/daemon/grants/revoke { grant_id }`), and `Revoke all` plus the inline pill/strip `Revoke` (`{ all: true }`, every session, (158)).
   - Drop a grant locally when its `expires_at` passes (no server expiry event, (162)).
   - Clear local grant/banner state on stream drop and refresh cleanly on reconnect.

3. **11-Locale i18n Updates (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add all new `js.dc.*` keys (5m/15m presets, bundle title/duration/shorter/hint, queue badge, active grant pill/strip label, popover title/count/foot/revoke/revoke-all/empty/aria labels) simultaneously across all 11 locale files (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) in alphabetical key order matching existing `js.dc.confirm.*` entries.

**Phase 2 Verification Boundary:**
- All Phase 2 unit, i18n, browser, and visual checks listed in `## Verification` pass.

### Result (1b28a886) - 2026-12-02

- **Landed commits:** `4c567972` (unified single/bundle confirmation banner, active-TTL pane pill / messenger slim strip / shell fallback dock, upward `.dc-grant-pop` popover, SSE `daemon-grant-state` & `GET /api/daemon/grants` hydration in `dashboard-stream.js`, Node unit tests), `d6fd8ba5` (all 21 new `js.dc.confirm.*` and `js.dc.grants.*` keys across all 11 `wsi18n` locale tables), `1b28a886` (narrow caller-badge truncation polish and `data-dc-grant-pop` shell `.frames` lift when the pane grant popover opens inside a session iframe).
- **Decisions:**
  - Secondary timed-preset buttons (`5m`, `15m`, `{M}m only`) use `data-daemon-confirm-action="approve-ttl"` with `data-ttl-sec` while keeping primary approve on `data-daemon-confirm-action="approve"`, preserving existing Playwright strict single-locator compatibility (`[data-daemon-confirm-action="approve"]`).
  - Pane `.dc-grant-slot` mounts inside `.composer > .cbadges > .sbwrap` (falling back to `.cbadges`) to fit the production 2-column `.cbadges` grid cleanly beside `#sbadge`, and opening `.dc-grant-pop` inside a session iframe sets `data-dc-grant-pop` on shell `:root` to lift `.frames` to `z-index: 60` (`var(--z-popovers)`) matching `data-fpopover`.
- **Verification:**
  - Remote on `w5090`: `go test ./internal/wsi18n/...` PASS (6.558s), `TestIdeShellDaemonConfirmOverlayCSS` PASS (inside `wsdashboard` `-race` run), `node --test internal/wsdashboard/testdata/daemon-confirm-dock.test.cjs internal/wsdashboard/testdata/daemon-guide.test.cjs` PASS (28/28, 99.16ms).
  - Headless Chrome side-by-side visual verification (all 4 scenarios on 520px Regular Session pane & 360px Companion Messenger + 360px narrow pane breakpoint, trusted 1-click Revoke & untrusted click rejection; temporary screenshots under `D:/Temp/dc-timed-approval-verify/` deleted after visual inspection): `compared D:/Temp/dc-timed-approval-verify/prod-{pane,msg}-{1..4}.png vs ai-docs/assets/mockups/261202/control-action-timed-approval/index.html: match` (11/11 DOM geometry assertions passed: zero horizontal overflow, 1-row vs 2-row controls, `18px` `.dc-pane-host[data-has-grants="1"]` clearance with `11px` gap above pill, `z-index: 60` upward `.dc-grant-pop`).
  - Independent `code-review-lite` over `9be370eb2..1b28a8867`: clean (0 Critical, 0 Important, 4 Minor; 3 minors addressed in `813d5114`/`a61b372b`).

## Verification

1. **Remote Go & JS Test Suites (run on `w5090` via `D:/sys_lock.sh remote w5090 run` from `agents-plugin-tool/`, never local Windows):**
   - `go test ./internal/wsdashboard/... -run "TestDaemon.*|TestCompanionBrainPrompt.*|TestIdeShellDaemonConfirmOverlayCSS|TestAsset.*"`
   - `go test ./internal/mcp/... -run "TestDaemon.*|TestCompanionWork.*"`
   - `go test ./internal/wsagent/... -run "Test.*DashboardControlAccess.*|Test.*Close.*"`
   - `go test ./internal/wsi18n/...` (all 11 locale tables key parity and format placeholders)
   - Node JS unit tests: `daemon-confirm-dock.test.cjs` and `daemon-guide.test.cjs`, with new assertions for: bundle-mode rendering and its `ttl_sec` buttons, `daemon-grant-state` handling, local drop of a grant past `expires_at` (162), revoke request shapes (`{ grant_id }`, `{ all: true }`, (158)), and `event.isTrusted !== true` clicks sending nothing.
2. **Behavioral & Security Assertions:**
   - Exact scope normalization (`daemon.curl:<METHOD>:<normalized_path>`, `daemon.ui:click_ref|fill_ref`, `mcp:<tool_name>`) with zero wildcards; hard-forbidden curl paths (`isDaemonCurlForbiddenPath`, including `/api/daemon/grants` and `/api/daemon/grants/*`) permanently rejected for both `daemon.curl` and `daemon.request_permission`.
   - Strict `(callerSessionID, scopeKey)` isolation bound to `s.conversation` (grants in session A never auto-approve session B).
   - `daemon.request_permission` from an opted-in lead with an `mcp:` scope fails `invalid_request` (164); from `companion-work` it is accepted.
   - Tool exposure parity: `daemon.request_permission` advertised and callable ONLY to opted-in top-level leads (`DashboardControlAccess`) and `companion-work`; hidden and refused for regular workers and `companion-body`.
   - Instant revocation verified for all 4 triggers: `POST /api/daemon/grants/revoke` (single & all), `setDashboardControlAccess(false)`, session close/stop and any process exit/crash (161), and explicit `deny` on a scope.
   - Grants never apply without a visible tab (`no_active_tab`, (159)); every surface lists all sessions' grants with `caller_label`, and UI `Revoke all` clears every session (158).
   - Zero file touches on grant/check/tick/revoke (`performance.md`); T0 backward compatibility (omitted `ttl_sec` = 1-shot approval in single mode); `400 invalid_ttl` with the request still pending for any out-of-preset `ttl_sec`, including an omitted/`0` `ttl_sec` approve on a bundle (156).
   - Anti-self-approval: `data-ws-dom-exclude="1"` on all banner/pill/strip/popover nodes and `event.isTrusted === true` on all decision/revoke handlers.
3. **Headless Chrome Side-by-Side Visual Verification (Required):**
   - Capture live dashboard screenshots across all 4 approved mockup scenarios — (1) reactive single-action banner on `520px` Regular Session pane & `360px` Companion Messenger, (2) proactive `daemon.request_permission` bundle banner, (3) active-TTL pill (`.composer > .cbadges`) / slim strip (above `.ws-cm-composer`) + expanded upward `.dc-grant-pop` + 1-click Revoke, and (4) queued `+N` badge — and inspect them side-by-side against the approved visual reference mockup at [index.html](ai-docs/assets/mockups/261202/control-action-timed-approval/index.html) (commit `752d42d2385990ea070c05b1dc6327dd56ed5100`) to confirm layout fidelity, zero clipping or overlap at `360px` and `520px`, `18px` `.dc-pane-host` clearance when grants are active, and `z-index: 60` popover stacking.


## Resolution (2026-12-02)

Implemented Phase 1 (in-memory TTL grant store, exact scope normalization, daemon.request_permission MCP tool, HTTP/SSE contract, instant revocation hooks across wsagent and cmd/ws-mcp, Companion Brain prompt guidance) and Phase 2 (unified single/bundle confirmation banner, active-TTL pane pill / messenger slim strip / shell fallback dock, upward scope popover, 11-locale wsi18n tables, headless Chrome side-by-side visual verification matching the approved mockup, and lite code review hardening). All remote Go (-race, go vet, wsi18n, wstestutil) and Node tests pass.
