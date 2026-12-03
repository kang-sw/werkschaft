---
title: "에이전트 사용자 호출(ws/session.call_user) 및 idle 경계 조건 알람(/alarm) 도입"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: eeb293b3ae7d9ed9
sage-review-design-reviewed: eeb293b3ae7d9ed9
completed: 2026-12-04
---

# Agent User Call (ws/session.call_user) and Idle-Boundary Condition Alarm (/alarm)

## Background

Users frequently run long-running or subagent-delegated top-level lead sessions while working in other applications or stepping away from the keyboard. Today's passive dashboard notifications (rail-idle notices, approval waits, and board-question notices) are suppressed whenever the session tab is focused, lack attention-grabbing audio or OS window cues, and cannot monitor a user-specified semantic condition (for example, "wake me if worker tests fail" or "alert me once all background workers finish cleanly").

This feature adds two composable layers:

1. **Layer 1 — Explicit user summons (`ws/session.call_user`) and pluggable `UserAlertRouter` / `UserAlertSink`:** A top-level-lead-only MCP tool that dispatches channel-agnostic `UserAlert` envelopes through a pluggable `UserAlertRouter` + `AlertRoutePolicy` to registered `UserAlertSink` implementations. In v1, the built-in `LocalDashboardSink` (backed by a RAM-only pending alert buffer with replay-on-connect and daemon-side dismiss) delivers native OS notifications, OS attention cues (Windows taskbar flash / macOS dock bounce), WebAudio synthesized chimes/alarms (zero binary audio assets), click-to-focus on the originating session and optional whiteboard topic, and cross-tab/tag deduplication; future `chat` or `email` sinks plug into the router without changing `ws/session.call_user` or alarm logic.
2. **Layer 2 — Idle-boundary condition alarm (`/alarm`):** A user-only dashboard composer slash command (`/alarm <condition>`, `/alarm list`, `/alarm cancel <id>`) that registers one-shot semantic condition watches on a hosted top-level lead. Only after sustained lead idle with new external activity does a single batched `small` read-only `PureOneShot` watcher inspect RAM-only session state and, when a condition appears met, wake the idle lead with a framed `<ws:alarm-check>` verification turn. The lead verifies against full context and calls `ws/session.call_user(alarm_id: ...)` if true (auto-disarming the alarm), or stays quiet/declines if false positive without disturbing the user.

## Decisions

- **Compatibility tier — T0 (transparent):**
  - `ws/session.call_user` is an additive MCP tool (registered in MCP inventory/dispatch and `agents-plugin-wsflow/runtime.json`); existing clients and calls remain unchanged.
  - Daemon HTTP routes (`/api/alerts/<id>/dismiss`, `/internal/user-alert`, `/s/<rid>/alarms`, `/s/<rid>/alarms/<id>`) and live stream events (`user-alert`, `user-alert-dismiss`, `user-alarms`) are additive; older dashboard pages ignore unknown stream events and new pages degrade cleanly on 404/405.
  - Electron IPC extensions are additive: `ws:notify` adds optional `{ urgency, sessionId, topic }` fields ignored by older `parseNotice` implementations (which destructure `{ title, body = '', tag }` within `MAX_MESSAGE`), `werkschaftNotify.notify(title, body, tag, opts)` keeps its existing 3-argument prefix, and `ws:notify-click` (`DASHBOARD.NOTIFY_CLICK`) is a new main-to-page push channel.
  - Alarm persistence uses a standalone lazily-opened SQLite database (`user-alarms.db`) isolated from `wsmeta` (`metadata.sqlite`), so older daemons neither read nor overwrite it.
- **D1 — Layer 1 full local attention-grabbing suite + pluggable `UserAlertRouter` / `UserAlertSink` routing (`(66)=a`, `(74)=b`):**
  - **Pluggable channel-agnostic routing abstraction:** Define a channel-agnostic `UserAlert` envelope (`AlertID`, `ReplyID`, `Title`, `Message`, `Urgency`, `Topic`, `AlarmID`, `CreatedAt`), a `UserAlertSink` interface (`Channel() string`, `Deliver(ctx context.Context, alert UserAlert) (AlertDelivery, error)`), and a `UserAlertRouter` driven by a pluggable `AlertRoutePolicy` (`Select(alert UserAlert, sinks []UserAlertSink) []UserAlertSink`). In v1, the default policy fans out to all registered sinks (initially only `LocalDashboardSink`), while keeping the router/policy boundary loose so future `chat` or `email` sinks can register by channel and route by urgency, presence, or user preference without modifying `ws/session.call_user` or `/alarm` core logic.
  - **Built-in `LocalDashboardSink` with RAM-only pending buffer & daemon-side dismiss (`(74)=b`):**
    - Pushes `event: user-alert` over open rail/shell live streams (and unframed session streams when `!framed`, matching the existing rail-owner notification rule; secondary Electron windows remain silent).
    - Retains unacknowledged alerts in a bounded **RAM-only** pending buffer (cap `16`, TTL `30m`, injectable clock; evicts oldest on overflow and prunes expired entries on read/write; **zero disk I/O** per `performance.md`). Reconnecting or newly opened rail/shell/unframed streams immediately replay pending alerts in chronological order.
    - Exposes a localhost/same-origin (`TrustedWrite`) daemon endpoint `POST /api/alerts/<id>/dismiss` (idempotent) that removes `<id>` from the RAM-only pending buffer and broadcasts `event: user-alert-dismiss` (`{"alert_id": "<id>"}`) to all open streams so every connected window/tab silences and clears the alert and future reconnects do not replay it.
    - `LocalDashboardSink.Deliver` returns `AlertDelivery{ Channel: "local-dashboard", Status: "delivered", DeliveredTo: N }` when `N > 0` live streams receive the push, or `Status: "queued", DeliveredTo: 0` when `N == 0` (retained in the pending buffer for replay).
  - Local attention delivery includes:
    1. Electron native OS notification (`desktop/electron/notify.cjs` extended) with Windows `BrowserWindow.flashFrame(true)` (cleared automatically on window focus or alert dismiss) and macOS `app.dock.bounce('critical' | 'informational')`.
    2. WebAudio synthesized chime/alarm (zero audio asset files): `urgency: "normal"` plays a single soft 2-tone chime (~400ms); `urgency: "alarm"` plays a distinct repeating 3-tone cadence every 4.5s, auto-stopping after 120s or immediately on user dismiss, paired with a prominent dismissible top-level alert bar showing title, message, "Go to session" (and topic link), and "Dismiss".
    3. Click-to-focus: clicking the native OS notification (or browser fallback / banner "Go to session") restores and focuses the main window, navigates to `/s/<sessionId>`, opens/scrolls to `topic` when provided, and dismisses the alert via `POST /api/alerts/<id>/dismiss` + cross-tab broadcast.
    4. Cross-tab & tag deduplication: each alert carries a unique daemon-generated `alert_id` (tag `ws-call-user:<alert_id>`). Multiple open browser tabs coordinate via `BroadcastChannel` (with `localStorage` fallback) so only one tab plays audio/triggers browser notifications. In addition, the frontend records played `alert_id`s in `localStorage` (pruned after the 30m buffer TTL) so an undismissed alert replayed after a page reload or stream reconnect (such as an already-heard `normal` chime or an `alarm` whose 120s cadence auto-stopped) renders visually in the alert bar without replaying WebAudio or duplicate OS notifications. Dismissing in any tab posts `POST /api/alerts/<id>/dismiss` and broadcasts local dismiss so all tabs, windows, and future reconnects stay silenced.
    5. Focus and urgency delivery policy: explicit `call_user` alerts are never silently suppressed by `notifViewed(rid)` — the in-page dismissible alert bar and WebAudio chime/alarm always fire (since the user may be away from the desk). OS-level attention cues (native OS notification, Windows `flashFrame(true)`, and macOS `app.dock.bounce`) fire whenever the main window is unfocused, minimized, or hidden (`urgency: "alarm"` uses critical bounce/urgent notification; `urgency: "normal"` uses informational bounce/standard notification) and are skipped when the main window is already focused and visible.
  - *Rejected:* Hard-coupling `ws/session.call_user` directly to `LocalDashboardSink` without a routing policy; browser-only passive notification without audio or taskbar/dock cues; bundling `.mp3`/`.wav` asset files; coupling v1 directly to external chat/email adapters.
- **D2 — `ws/session.call_user` authority and contract (`(66)=a`, `(74)=b`):**
  - **Top-level lead only:** List `"session.call_user"` in `isLeadOnlyTool(name)` (`agents-plugin-tool/internal/mcp/server_inventory.go`), refuse `!entry.isTopLevelLead()` (`scope == roleLead && parent == ""`) in `sessionToolAccess` (`server_inventory.go`, matching the `isDaemonControlTool` pattern), and re-check `entry.isTopLevelLead()` in the handler (matching `session_hire.go`). Spawned workers (including workers holding a lead-scoped rendered key with a non-empty `parent`), sub-leads, delegates, and leaves are refused before any alert is sent.
  - **Signature:**
    ```json
    {
      "session_key": "string (required)",
      "message": "string (required, non-empty, trimmed, bounded to 1000 runes)",
      "urgency": "\"normal\" | \"alarm\" (optional, default \"normal\")",
      "title": "string (optional, bounded to 200 runes; defaults to session display label or reply ID)",
      "topic": "string (optional whiteboard topic key/name to focus on click, bounded to 256 bytes)",
      "alarm_id": "string (optional; when supplied, auto-disarms that active alarm on this session)",
      "format": "\"text\" | \"json\" (optional, default \"text\")"
    }
    ```
  - **Response & zero-client contract (`(74)=b`):** Compact readable text by default (`alert_id`, `status`, `delivered_to`, `urgency`, and `alarm_disarmed: true|false` when `alarm_id` was supplied), with structured JSON behind `format: "json"` per `ai-docs/manuals/ws-mcp.md`. `UserAlertRouter.Dispatch` reports `status: "delivered"` when at least one selected sink delivers immediately (`delivered_to > 0`), or `status: "queued"` when `delivered_to == 0` and at least one sink accepted/buffered the alert (e.g. `LocalDashboardSink`'s RAM-only pending buffer for replay on reconnect). Once accepted (`delivered` or `queued`), `alarm_id` is auto-disarmed atomically (if `alarm_id` is unknown or already disarmed, the alert still dispatches and reports `alarm_disarmed: false`). Only when dispatch fails outright (no daemon endpoint available or zero sinks accepted the alert) does `call_user` return an error and keep `alarm_id` armed.
  - **Daemon reachability (hosted & external CLI leads):** Uses the in-process `UserAlertHost` when served by the dashboard daemon; if an external CLI MCP process runs out-of-process, falls back to an authenticated loopback HTTP call (`POST http://127.0.0.1:<port>/internal/user-alert` with `Authorization: Bearer <token>`, discovered via `wsdashboard.ReadEndpoint` matching `readSessionRoster` in `internal/mcp/session_hire.go`). Refuses with an actionable error when no dashboard daemon endpoint is available.
  - *Rejected:* Allowing spawned workers to invoke `call_user`; defaulting to JSON output; failing alert delivery if `alarm_id` was concurrently cancelled; returning `no_client` with no replay buffer (`(74)` alt a) or fire-and-forget silent drops during transient disconnects (`(74)` alt c).
- **D3 — Layer 2 `/alarm` user-only composer command & one-shot lifecycle (`(67)=a`):**
  - Intercepted strictly in the dashboard composer (`dashboard-composer-delivery.js` and `dashboard-composer-pickers.js`, matching the local `/sleep` intercept pattern) — never sent to the LLM as a chat turn.
  - Supported forms (both typed raw and picked via the `/` slash picker):
    - `/alarm <condition>` — registers a new one-shot condition alarm on the current hosted top-level lead session (condition length capped at 500 runes; per-session active alarm count capped at 16).
    - `/alarm list` — displays the session's active alarms (ID, condition, armed time) in the UI without sending a turn.
    - `/alarm cancel <id>` (and `/alarm cancel all`) — cancels the named active alarm(s) immediately.
  - Active alarms also surface as a minimal UI chip/indicator near the composer with inspect/cancel (`×`) controls.
  - **Hosted top-level lead scope:** `/alarm` is available only for open hosted top-level lead sessions (external CLI sessions and child worker sessions have no daemon-managed lead idle boundary and are refused with a clear notice).
  - **Default lifecycle:** One-shot — auto-disarms when the lead calls `ws/session.call_user(alarm_id: <id>)`, when cancelled by the user, or when the session closes/is forgotten.
  - *Rejected:* Passing `/alarm` through to the LLM as a user prompt; recurring alarms in v1.
- **D4 — Memory-first alarm store with lazy delta persistence (`(67)=a`):**
  - Daemon holds active alarms, activity watermarks, and rejection memory in RAM. All reads (HTTP list, idle-boundary check, Stage 1 prompt assembly) read RAM only.
  - Persistence follows Storage Type 2 (`ai-docs/manuals/performance.md`): a standalone SQLite database `user-alarms.db` in the daemon state directory (same pattern as `user-commands.db`), opened at startup only if it already exists or lazily on the first `/alarm` creation, held open until shutdown (`BeforeUnlock` closes it).
  - Writes occur **only** on alarm add, cancel, disarm, or session cleanup (one WAL commit per mutation). Idle-boundary checks, debounce resets, 0-alarm sessions, and false-positive rejection memory incur **zero disk I/O**.
  - *Rejected:* Rewriting JSON files on disk; persisting per-idle-check state; bumping `wsmeta` schema version (T3).
- **D5 — 2-stage anti-false-positive watcher & verified idle-lead wake path (`(67)=a`):**
  - **Idle trigger boundary:** Fired exclusively when a hosted top-level lead enters idle (`!c.turn && !c.compacting && !c.compactCommand && !c.hasPendingKick() && c.rec.Lead && c.rec.Parent == nil` at the end of `finishEndedTurn`). Zero overhead when the session has 0 active alarms or no new external activity since the last evaluation.
  - **Stage 1 (`small` read-only watcher):** Runs one single batched `PureOneShot` call (60s timeout, cancelled immediately on `OnLeadBusy`) over the shared ephemeral pool (`RunWhiteboardAudit` / `EphemeralPool` pattern) covering **all** active alarms for that lead at once. Because `EphemeralPool` validates `ResponseSchema` locally without guaranteeing schema injection into the model prompt (Prior Decision `0a14c785`), the Stage 1 system prompt MUST explicitly spell out the exact JSON reply shape. Inputs are strictly RAM-only:
    1. Bounded recent lead ring tail (`wslive.ReadPinnedRingTail`, newest 30 records, no disk fallback).
    2. Held whiteboard snapshot (`WhiteboardStores.AuditSnapshot(root, replyID, "")`, zero disk open/write; omitted cleanly when no board is loaded).
    3. Compact RAM-only summary of the lead's active children/background exec jobs (count, labels, states) so conditions referencing subagent completion do not false-fire while workers still run.
    4. Active alarms list (ID, condition, armed timestamp) + each alarm's in-memory rejection memory.
    - Enforces a strict JSON response schema:
      ```json
      {
        "suspected": [
          {
            "alarm_id": "string",
            "urgency": "normal | alarm",
            "reason": "string",
            "evidence": "string"
          }
        ]
      }
      ```
    - Empty `suspected` does nothing (lead stays idle).
  - **Stage 2 (lead verification gate):** Only when `suspected` is non-empty, inject a single framed `<ws:alarm-check>` verification turn into the idle hosted lead naming the suspected alarm(s), their original condition text, and Stage 1's brief evidence.
    - **Wake path:** Delivered through the conversation loop via `c.takeSteer` (verified against `internal/wsagent/children.go` and `DeliverWhiteboardAudit`: the `!c.rec.Lead` guard restricts mid-turn live steer only; when a hosted lead is idle, `c.takeSteer` appends to `c.rec.Reports` and calls `c.kick()`, starting a fresh turn cleanly). Delivery verifies under `c.do` that the lead is still open, idle (`!c.turn && !c.hasPendingKick()`), and at the same activity generation; if the lead became busy while Stage 1 ran, the stale result is discarded.
    - The lead verifies against full conversation/workspace context: if confirmed, it calls `ws/session.call_user(alarm_id: ..., message: ..., urgency: ...)` (disarming the alarm); if a false positive, it does not call `ws/session.call_user` and never wakes the user.
  - *Rejected:* Letting Stage 1 summon the user directly; spawning one `PureOneShot` per alarm; waking a busy lead mid-turn.
- **D6 — Mandatory loop-prevention, rejection memory & burst-debounce guards (`(67)=a`):**
  - **Sustained-idle debounce:** Arm a short debounce timer (default `8s`, injectable in tests) on lead idle entry and cancel it immediately on `beginTurn` (`OnLeadBusy`), coalescing rapid bursts of subagent reports into a single Stage 1 call. Any in-flight Stage 1 `PureOneShot` context is also cancelled on `OnLeadBusy`.
  - **External-activity fingerprint (`ActivityFingerprint`) + `alarmCheckOnly` turn provenance:**
    - Per-session, **RAM-only** `ActivityFingerprint { RingTailName string, BoardVersion string }`: `RingTailName` is the newest pinned `RingRecord.Name` (empty if none), and `BoardVersion` is a lightweight non-lease-renewing RAM peek of the held board's `"<instance>:<revision>"` (or empty when no board is held, distinguishing board replacement/reopening without serializing a 64 KB snapshot or renewing the board's idle lease via `activity=false`). Equality comparison (`current != lastEvaluated`) determines whether new activity occurred. Fingerprints are never persisted in `user-alarms.db`; after a daemon restart, sessions with persisted active alarms initialize `lastEvaluated` to their current RAM fingerprint on first observation.
    - Adding an alarm initializes or updates the session's `lastEvaluated` fingerprint to the current RAM fingerprint (when no newer unevaluated activity is pending for existing alarms) so an already-idle lead does not fire on pre-alarm history until new external activity occurs.
    - **Turn provenance classification & internal-turn mutual exclusion:** In `wsagent` (`kickInput`), a turn is tagged `alarmCheckOnly = true` **if and only if** it drained solely the injected `<ws:alarm-check>` report with zero user inbox records, zero queued prompts, zero mailbox deliveries, and zero non-alarm child reports. Any co-drained external input clears `alarmCheckOnly` (`false`), and any external input arriving while an `alarmCheckOnly` turn runs is queued (since hosted leads never mid-turn steer) and starts a subsequent non-alarm turn via `c.kick()`. Furthermore, `<ws:alarm-check>` turns are treated as daemon-internal turns (never re-arming idle compaction nudges such as `261203-feat-idle-compaction-nudge`), and daemon-internal turns (compaction turns, compaction nudges) neither count as new external activity **nor discard already-pending external activity**: a RAM-only per-session `evalPending` flag is set in `OnLeadTurnSettled` whenever any non-alarm, non-internal turn finishes on a session with active alarms and `current != lastEvaluated` (even if `hasPendingKick()` is already true due to a queued compaction or resume), and cleared only when Stage 1 finishes/advances `lastEvaluated`, an `alarmCheckOnly` turn settles, or active alarms become empty. Thus, whether a `DaemonInternal` compaction/nudge turn was already queued before the real turn ended or starts inside the 8s debounce window, its idle exit sees `evalPending == true` and re-arms the debounce timer; only when `!evalPending` does a `DaemonInternal` idle exit advance `lastEvaluated` and fire 0 evaluations.
    - When an `alarmCheckOnly` turn completes in `finishEndedTurn`, **even if queued external input immediately kicks a follow-up turn**, record rejection memory and cooldown for any suspected alarms that were not disarmed during that turn and advance `lastEvaluated` to the post-turn fingerprint; if no follow-up turn kicks (`!c.hasPendingKick()`), do **not** arm another debounce timer — guaranteeing zero `<ws:alarm-check>` → idle → `<ws:alarm-check>` loops and zero lost rejections on mixed/queued transitions.
  - **Rejection memory & cooldown:** When an `<ws:alarm-check>` turn completes without calling `ws/session.call_user` with a suspected alarm's `alarm_id`, record an in-memory rejection entry (`{ fingerprint, at, lead_summary }` clipped to 240 runes of the lead's verification reply) and enforce a 60s per-alarm rejection cooldown (injectable in tests) while passing the rejection summary into future Stage 1 prompts so unrelated subsequent activity does not immediately re-suspect the same rejected condition.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

### Operational & Architectural Boundaries

- **Zero file I/O on idle hot path (`performance.md`):** Checking whether a lead has active alarms, debouncing, reading the Stage 1 snapshot (`ReadPinnedRingTail` + held `AuditSnapshot`), and recording in-memory rejections MUST perform zero filesystem/SQLite operations.
- **TypeScript authoring rule (`frontend-typescript.md`):** New independent frontend modules (WebAudio alarm chime synthesizer + cross-tab dedupe controller, `/alarm` command parser/formatting if extracted) MUST be authored as strict ESM TypeScript under `agents-plugin-tool/frontend/src/` with `*.test.ts` unit tests, built into git-ignored `internal/wsdashboard/assets/generated/`, and served via `generatedAsset(...)` with a temp-root Go test. Keep edits to existing classic `.js` fragments minimal.
- **Dashboard styling & idle-frame discipline (`dashboard-style.md`, `performance.md`):** Style the dismissible alarm banner and active-alarm chip using borderless Material tonal surfaces and canonical CSS tokens (`--wb-card`, `--wb-muted`, `--wb-warn`, `--wb-primary`, `color-mix()`). Do not leave continuous animations running on idle/hidden screens.
- **Electron IPC contract:** `desktop/electron/ipc-channels.cjs` and `desktop/electron/preload.cjs` MUST keep identical channel lists (`agents-plugin-tool/desktop/test/preload.test.cjs`). Secondary Electron windows (`werkschaftSecondary === true`) MUST NOT play audio or show notifications.
- **Event-driven tests (`testing.md`):** Go tests MUST use injected clocks/timers and channel/condition synchronization rather than real-time `time.Sleep` waits.
- **Shipped text & manifest discipline (`shipped-surface-boundary.md`, `wsflow-mirroring.md`):** Shipped lead guidance MUST remain downstream-neutral and regenerate the `wsrsrc` manifest (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`) whenever `agents-plugin-wsflow/rsrc/` changes.
- **No autonomous live daemon/Electron reload:** Implementers and verifiers MUST NOT restart or reload the live daemon/Electron shell; run unit/integration tests in isolated test fixtures and report landed SHAs only.
- **Out of scope (deferred to future tickets):** External chat / email / webhook `UserAlertSink` implementations and routing-policy UI/config (v2); recurring/cron-style alarms; `/alarm` support for external non-hosted CLI sessions; custom user-uploaded audio files.

## Prior Art

- Live rail broadcast hub: `convRevealHub` and `PublishConvReveal` (`internal/wsdashboard/conv_reveal.go`, `sse.go`, `assets/dashboard-stream.js`).
- Small `PureOneShot` watcher + RAM-only whiteboard snapshot + hosted lead delivery: `RunWhiteboardAudit` / `DeliverWhiteboardAudit` (`internal/wsagent/whiteboard_audit.go`), `BoardAuditBackend` (`internal/wsdashboard/board_audit.go`), `boardAuditAdapter` (`cmd/ws-mcp/dashboard_board_audit.go`), `WhiteboardStores.AuditSnapshot` (`internal/mcp/whiteboard_audit.go`), `BoardDB.AuditSnapshot` (`internal/wswhiteboard/audit_snapshot.go`).
- RAM-only pinned ring tail: `wslive.ReadPinnedRingTail` (`internal/wslive/ring_store.go`).
- Lead authorization and daemon host wiring (user-command tools use the trusted hosted conversation binding, not a supplied session key: `agents-plugin-tool/internal/mcp/user_commands.go#L12-L17`): `session.request_hire` (`internal/mcp/session_hire.go`) and `session.register_user_command` (`internal/mcp/user_commands.go`), `isTopLevelLead()` (`internal/mcp/session_auth.go`), `isLeadOnlyTool` / `sessionToolAccess` (`internal/mcp/server_inventory.go`).
- Standalone T0 SQLite store: `user-commands.db` (`internal/wsusercmd/store.go`).
- Electron notification bridge & browser fallback: `desktop/electron/notify.cjs`, `native-bridges.cjs`, `ipc-channels.cjs`, `preload.cjs`, `main.cjs`, `internal/wsdashboard/assets/dashboard-notifications.js`.
- Local composer slash command intercept: `/sleep` in `internal/wsdashboard/assets/dashboard-composer-delivery.js` and `dashboard-composer-pickers.js`.

## Prior Decisions

- 0a14c785 (2026-12-03, commit): "The response schema is only validated locally by the ephemeral pool (never shown to the model), so boardAuditSystem now spells out the reply shape" — bearing: constrains
- e037e8a0 (2026-12-02, commit): "Keep trigger admission, BoardDB serialization, deduplication, and status/SSE reads in RAM. Read only an already-held board keyed by readable reply ID, never reopen storage or import files." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/, internal/wsagent/, internal/wsdashboard/, desktop/electron/, frontend/; agents-plugin-wsflow/runtime.json and rsrc/lead-workflow-manual/lead-workflow-manual.md |
| scope.surface | cross-module | new MCP tool, daemon HTTP/live events, Electron IPC, shipped lead guidance |
| scope.new_public_symbol | yes | session.call_user; UserAlertSink; UserAlertRouter; AlertRoutePolicy; UserAlertHost; DeliverAlarmCheck |
| scope.new_type_contract | yes | call_user arguments/results, UserAlert, AlertDelivery, AlertDispatchResult, LeadIdleSnapshot, alarm HTTP and watcher JSON schemas |
| scope.test_surface | new-files | planned frontend/src/user-alert.test.ts and alarm-command.test.ts; existing desktop/test/notify.test.cjs and internal/wsagent/whiteboard_audit_test.go |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsagent/whiteboard_audit.go; internal/mcp/whiteboard_audit.go; internal/wslive/ring_store.go; internal/wsdashboard/conv_reveal.go; desktop/electron/notify.cjs |
| complexity.side_effect_risk | high | persistent alarms, asynchronous lead wakeups, cross-tab audio and OS attention |
| risk.correctness | high | stale watcher results, activity provenance, cancellation and rejection-loop invariants span runner and daemon |
| risk.fit | high | new user command, alert policy and watcher orchestration span shipped guidance and multiple clients |
| risk.test | high | concurrent lifecycle and cross-tab/OS behavior require fake-clock and platform regression coverage |
| risk.security_or_contract | high | lead-only summons, untrusted semantic snapshots, same-origin HTTP and additive IPC/MCP contracts |

## Phases

### Phase 1: `UserAlertRouter` / `UserAlertSink` Routing, `ws/session.call_user` MCP Tool & Local Loud Alert Delivery

Build Layer 1 end to end so any top-level lead connected to the dashboard daemon can summon the user loudly and reliably across Electron and browser clients (including across transient reconnects via a RAM-only pending buffer), behind a pluggable channel-agnostic `UserAlertRouter` + `UserAlertSink` abstraction.

#### Deliverables

1. **Daemon `UserAlertRouter`, `UserAlertSink`, `LocalDashboardSink` & RAM-only pending buffer (T0):**
   - Define channel-agnostic `UserAlert` (`AlertID`, `ReplyID`, `Title`, `Message`, `Urgency`, `Topic`, `AlarmID`, `CreatedAt`), `AlertDelivery` (`Channel`, `Status`, `DeliveredTo`), `AlertDispatchResult` (`AlertID`, `Status`, `DeliveredTo`, `Channels`), `UserAlertSink` (`Channel() string`, `Deliver(ctx context.Context, alert UserAlert) (AlertDelivery, error)`), `AlertRoutePolicy` (`Select(alert UserAlert, sinks []UserAlertSink) []UserAlertSink`), and `UserAlertRouter` (sink registry + policy-driven dispatch, defaulting in v1 to fan-out across all registered sinks so future `chat`/`email` sinks plug in cleanly without touching `call_user` or `/alarm`).
   - Implement `LocalDashboardSink` (`Channel() == "local-dashboard"`) combining:
     - A bounded live push hub (matching `convRevealHub`) that publishes `event: user-alert` and `event: user-alert-dismiss` over open rail/shell live streams (and unframed session streams) in `internal/wsdashboard/sse.go`, reporting the live recipient count (`DeliveredTo`).
     - A bounded **RAM-only** pending alert buffer (cap `16`, TTL `30m`, injectable clock; evicts oldest on overflow, prunes expired entries on read/write, zero disk I/O). New or reconnecting rail/shell/unframed streams immediately replay pending alerts in chronological order.
     - Localhost/same-origin (`TrustedWrite`) daemon endpoint `POST /api/alerts/<id>/dismiss` (idempotent) that removes `<id>` from the pending buffer and broadcasts `event: user-alert-dismiss` (`{"alert_id": "<id>"}`) across open streams so every connected window/tab silences the alert and future reconnects do not replay it.
   - Wire a `UserAlertHost` interface from `cmd/ws-mcp/dashboard.go` into `mcp.ServerOptions` (accepting `alarm_id` and returning `{AlertID, Status, DeliveredTo, AlarmDisarmed}`; Phase 1 returns `AlarmDisarmed: false` until Phase 2 wires the alarm store).
2. **`ws/session.call_user` MCP tool (T0):**
   - Register tool schema and dispatch in `internal/mcp/server_inventory.go`, `server_dispatch.go`, and a dedicated handler file (e.g. `internal/mcp/session_call_user.go`).
   - List `"session.call_user"` in `isLeadOnlyTool(name)` (`server_inventory.go`), enforce `!entry.isTopLevelLead()` refusal in `sessionToolAccess` (`server_inventory.go`), and re-check `entry.isTopLevelLead()` in the handler so spawned workers, sub-leads, delegates, and leaves are refused before touching the daemon host.
   - Route through the in-process `UserAlertHost` when served by the dashboard daemon, with an authenticated loopback HTTP fallback (`POST /internal/user-alert` via `wsdashboard.ReadEndpoint`, matching `readSessionRoster`) for out-of-process external CLI leads; refuse cleanly when no daemon endpoint exists.
   - Validate arguments (`message` required non-empty <= 1000 runes; `urgency` defaults to `"normal"`, accepts `"normal" | "alarm"`; `title` optional <= 200 runes; `topic` optional <= 256 bytes; `alarm_id` optional; `format` `"text" | "json"`, default `"text"`). Return compact text by default (JSON under `format: "json"`) with `alert_id`, `status` (`"delivered"` when `delivered_to > 0`, `"queued"` when buffered with `delivered_to == 0`), `delivered_to`, `urgency`, and `alarm_disarmed` when `alarm_id` was supplied.
   - Add `"session.call_user": ">=0.54.1-dev <0.55.0"` to `agents-plugin-wsflow/runtime.json`.
3. **Electron native attention cues & click-to-focus (T0):**
   - Extend `desktop/electron/notify.cjs` (`parseNotice` and `show`) to accept optional additive `{ urgency, sessionId, topic }` fields within `MAX_MESSAGE`, preserve existing 3-arg compatibility, and pass platform-appropriate urgency options to Electron `Notification`.
   - Extend `desktop/electron/native-bridges.cjs`, `ipc-channels.cjs`, `preload.cjs`, and `main.cjs`:
     - Add `NOTIFY_CLICK: 'ws:notify-click'` to both `ipc-channels.cjs` and `preload.cjs` (keeping both channel maps identical).
     - Expose `werkschaftNotify.notify(title, body, tag, opts)` and `werkschaftNotify.onClick(cb)` + `werkschaftNotify.clearAttention()` in `preload.cjs`.
     - When the main window is unfocused, minimized, or hidden, call `window.flashFrame(true)` on `win32` and `app.dock.bounce(urgency === 'alarm' ? 'critical' : 'informational')` on `darwin`; skip redundant OS flash/bounce when the main window is already focused and visible; clear `window.flashFrame(false)` automatically on main window `focus` and on `clearAttention()`.
     - On native notification click, call `reveal()` and push `DASHBOARD.NOTIFY_CLICK` (`{ tag, sessionId, topic }`) to the pinned dashboard top frame.
4. **Frontend WebAudio alarm chime, cross-tab dedupe & dismissible alert banner:**
   - Author a strict TypeScript module `agents-plugin-tool/frontend/src/user-alert.ts` (and `user-alert.test.ts`), compiled to `generated/user-alert.mjs` and served via `generatedAsset("user-alert.mjs")` with a temp-root Go asset test:
     - Zero-asset WebAudio synthesizer: `normal` plays a single 2-tone chime (~400ms); `alarm` plays a repeating 3-tone cadence every 4.5s, auto-stopping after 120s or immediately on user dismiss. Unlocks `AudioContext` on user gesture and degrades silently to visual-only if audio is blocked/unavailable.
     - Cross-tab deduplication via `BroadcastChannel("ws-user-alerts")` with `localStorage` fallback: claims `alert_id` with a short lease so only one tab plays audio/shows browser notification; records played `alert_id`s in `localStorage` (pruned after the 30m TTL) so undismissed alerts replayed on page reload or stream reconnect render visually in the alert bar without replaying WebAudio or duplicate OS notifications; broadcasts `{ type: "dismiss", alertId }` locally while posting `POST /api/alerts/<id>/dismiss` to clear daemon replay state across windows and reconnects.
   - Wire `user-alert` and `user-alert-dismiss` SSE event handling in `dashboard-stream.js` and `dashboard-notifications.js` (non-framed / shell pages only; ignored on `werkschaftSecondary === true`):
     - On `user-alert`: trigger WebAudio chime/alarm + borderless tonal dismissible top-level alert bar (title, message, "Go to session" + topic jump, "Dismiss" button) + Electron `werkschaftNotify.notify(..., { urgency, sessionId, topic })` (or browser `Notification` fallback).
     - On `user-alert-dismiss`: immediately stop audio, hide the banner for that `alert_id`, and call `werkschaftNotify.clearAttention()` when no alerts remain.
     - Handle `werkschaftNotify.onClick` (and banner/browser click) to navigate via `notifGo(sessionId)`, focus/open `topic` when non-empty, and dismiss the alert (`POST /api/alerts/<id>/dismiss` + cross-tab broadcast).

#### Deferred Scope

`/alarm` slash command, session alarm store, idle-boundary watcher, and `alarm_id` disarm execution are deferred to Phase 2.

#### Verification

- Go unit tests: `UserAlertRouter` policy selection and multi-sink dispatch (including custom `AlertRoutePolicy` routing to mock `chat`/`email`/`local-dashboard` sinks); `LocalDashboardSink` live push, zero-client `status: "queued"`, RAM-only pending buffer cap (16) and TTL (30m) eviction with fake clock, replay-on-connect over SSE, and `POST /api/alerts/<id>/dismiss` idempotency + `user-alert-dismiss` broadcast; `ws/session.call_user` schema, default text + JSON output (`delivered` vs `queued`, `delivered_to`), argument bounds, loopback HTTP fallback, and top-level-lead-only gate (top-level lead passes; delegate, leaf, and spawned worker holding a lead-scoped key with non-empty `parent` are refused); `generatedAssetFrom` test for `user-alert.mjs`; `runtime.json` contract test.
- Electron Node tests (`node --test` under `agents-plugin-tool/desktop/test/` (existing suites: `agents-plugin-tool/desktop/test/notify.test.cjs`, `agents-plugin-tool/desktop/test/native-bridges.test.cjs`, `agents-plugin-tool/desktop/test/preload.test.cjs`)): `preload.test.cjs` channel parity; `notify.cjs` & `native-bridges.cjs` tests covering backward-compatible 3-arg notify, additive `{ urgency, sessionId, topic }`, `flashFrame(true)` / focus clear, `dock.bounce`, and `NOTIFY_CLICK` push on click.
- Frontend TS tests (`npm run verify` under `agents-plugin-tool/frontend/`): `user-alert.test.ts` covering `normal` vs `alarm` WebAudio synthesis scheduling, autoplay-blocked fallback, cross-tab claim dedupe, played-`alert_id` `localStorage` memory (TTL pruning + visual-only replay on reload/reconnect without replaying audio), and dismiss broadcast + daemon dismiss call.

### Result (1e92d6ce) - 2026-12-04

- **Landed:** `fabd0dcb`, `9ad32b5d`, `35e79486`, `91f5c2ff`, `1e92d6ce`, plus `code-review-lite` follow-up `76c8e398`.
  - Backend: `UserAlertRouter`, `AlertRoutePolicy`/`FanOutAlertPolicy`, `UserAlertSink`, RAM-only `LocalDashboardSink` (cap `16`, TTL `30m`, zero disk I/O, SSE/WS replay + live push), `POST /api/alerts/<id>/dismiss` (`TrustedWrite`), `POST /internal/user-alert` (`accessExempt` loopback+bearer+empty `Origin`, explicit `daemonCurlAccessExemptPolicy` `false`), `ws/session.call_user` MCP tool (`toolsot/13_session.d.ts`, top-level-lead-only gate, loopback HTTP fallback, `agents-plugin-wsflow/runtime.json`, 159-tool codegen/golden sync).
  - Electron: additive `{ urgency, sessionId, topic }` in `desktop/electron/{ipc-channels,preload,notify,native-bridges,main}.cjs`, `NOTIFY_CLICK` + `NOTIFY_CLEAR_ATTENTION`, `flashFrame(true)` / `app.dock.bounce`, focus & dismiss clearing, secondary-window silence.
  - Frontend: strict ESM TS `frontend/src/user-alert.ts` + `user-alert.test.ts` (zero-asset WebAudio normal chime & 4.5s/120s alarm cadence, exclusive `navigator.locks` + deterministic `CLAIM_SETTLE_MS` BroadcastChannel/localStorage cross-tab election & late-claim loser yield, 30m played-`alert_id` replay memory, focus/urgency OS notify policy, borderless `.d-ualert-*` banner with `role="alert"` and Escape dismiss), `/s/user-alert-<hash>.mjs` (`user_alert_asset.go`), `dashboard-stream.js` / `dashboard-notifications.js` + `#ws-topic=` jump, and 5 `js.alert.*` keys across all 11 locale tables.
- **Decisions / deviations:** `daemonCurlAccessExemptPolicy` explicitly excludes `/internal/user-alert`; `code-review-lite` finding on non-atomic cross-tab claim races resolved in `76c8e398` by serializing election via Web Locks + settle-window fallbacks and deferred-delivery concurrent tests.
- **Verification:** Go `-race` suites (`internal/mcp`, `internal/wsdashboard`, `cmd/ws-mcp`, `internal/wsi18n`), Electron `node --test` (`43/43`), and frontend `npm run verify && node build.mjs --check` (`685/685`, 21 bundles) all pass.

---

### Phase 2: `/alarm` User Slash Command, Memory-First Alarm Store & Idle-Boundary 2-Stage Watcher

Depends on Phase 1 (`ws/session.call_user` and `UserAlertRouter` / `UserAlertSink`).

Build Layer 2 end to end: user-only `/alarm` composer command, memory-first alarm store with lazy standalone SQLite persistence, daemon HTTP routes, hosted lead idle-boundary hooks, and the debounced 2-stage watcher with all loop-prevention and rejection-memory guards.

#### Deliverables

1. **Memory-first alarm store (`internal/wsalarm/` or `internal/wsdashboard/`):**
   - Persisted data model per active alarm: `{ id, reply_id, condition, created_at }`. Per-session `ActivityFingerprint { RingTailName, BoardVersion }` (`lastEvaluated`) and per-alarm rejection history (`{ fingerprint, rejected_at, lead_summary }` + 60s cooldown timestamp) live **strictly in RAM** (never persisted to SQLite, since board instance tokens do not survive daemon restarts).
   - Standalone SQLite persistence (`user-alarms.db` in daemon state dir): opened at startup only if file exists, or lazily on first `Add`; held open until daemon shutdown (`BeforeUnlock` closes it). On restart reload, sessions with persisted active alarms initialize their RAM `lastEvaluated` fingerprint to the current RAM fingerprint on first observation. All reads (`List`, `HasActive`, `SnapshotForSession`) hit RAM only. Writes perform one WAL commit strictly on `Add`, `Cancel`, `Disarm`, and `PurgeSession` (zero writes on idle checks or false-positive rejections).
   - Enforce per-session cap of 16 active alarms and condition length cap of 500 runes.
   - Wire `UserAlertHost.CallUser` from Phase 1 to disarm `alarm_id` atomically once `UserAlertRouter.Dispatch` accepts the alert (`status: "delivered"` or `"queued"`) and report `alarm_disarmed: true` (keeping `alarm_id` armed only on dispatch failure).
   - Hook `SessionForgotten` / conversation close to clean up alarms belonging to closed/forgotten sessions.
2. **Daemon HTTP endpoints & live revision event (T0):**
   - Add localhost-only (`TrustedWrite` / same-origin for writes, localhost read guard matching `user-commands`) routes under `/s/<rid>/alarms`:
     - `GET /s/<rid>/alarms` — returns `{ alarms: [...], rev: N }` from RAM.
     - `POST /s/<rid>/alarms` — body `{ condition }` (validates hosted top-level lead session; captures the session's current RAM `ActivityFingerprint { RingTailName, BoardVersion }` when initializing/updating the session baseline; returns created alarm + updated list/rev).
     - `DELETE /s/<rid>/alarms/<id>` (and `DELETE /s/<rid>/alarms` for cancel-all) — cancels alarm(s) and returns updated list/rev.
   - Push lightweight `event: user-alarms` (`{"rev": N}`) on the session's SSE/WS stream on mutation so multiple tabs or UI chips stay in sync without polling.
3. **Frontend `/alarm` composer intercept & active-alarm UI:**
   - Author pure `/alarm` subcommand parser in TypeScript (`agents-plugin-tool/frontend/src/alarm-command.ts` + `alarm-command.test.ts`, or alongside `user-alert.ts`): parses `/alarm <condition>`, `/alarm list`, `/alarm cancel <id>`, `/alarm cancel all`, rejecting empty conditions with usage hints.
   - Intercept `/alarm` in `dashboard-composer-delivery.js` (before `sendCommand` / message outbox, matching `/sleep`) and advertise `/alarm` in `dashboard-composer-pickers.js` for open hosted top-level lead sessions only.
   - Render a minimal borderless tonal active-alarm chip/badge near the composer showing active count when `> 0`; clicking opens a lightweight popover listing each alarm's ID, condition text, armed time, and a compact cancel (`×`) button. `/alarm list` opens/focuses that popover (or shows an informative notice when 0 alarms are active).
4. **`wsagent` idle-boundary hooks & `alarmCheckOnly` turn tracking:**
   - Expose narrow callbacks on `wsagent.Runner` options (`OnLeadTurnSettled(replyID, snap LeadTurnSnapshot)`, `OnLeadIdle(replyID, snap LeadIdleSnapshot)`, and `OnLeadBusy(replyID)`), invoked only for hosted top-level leads (`c.rec.Lead && c.rec.Parent == nil`):
     - `OnLeadBusy` fires in `beginTurn`.
     - `OnLeadTurnSettled` fires in `finishEndedTurn` whenever any hosted top-level lead turn completes (even if queued input or a queued compaction immediately kicks a follow-up turn via `hasPendingKick()`), carrying `{ AlarmCheckOnly bool, DaemonInternal bool, TurnReply string, RingDir string, Root string }`, so both `alarmCheckOnly` rejection/cooldown recording and ordinary-turn `evalPending` marking happen regardless of whether `OnLeadIdle` fires immediately.
     - `OnLeadIdle` fires at the end of `finishEndedTurn` when `!c.turn && !c.compacting && !c.compactCommand && !c.hasPendingKick()`, carrying `{ AlarmCheckOnly bool, DaemonInternal bool, TurnReply string, RingDir string, Root string, Harness string }`.
   - Track `alarmCheckOnly` on `conv`: set to `true` in `kickInput` if and only if the turn drained solely the injected `<ws:alarm-check>` report with zero user inbox records, zero queued prompts, zero mailbox deliveries, and zero non-alarm child reports; `false` for any mixed or ordinary turn. Mark `<ws:alarm-check>` turns as daemon-internal so they do not re-arm idle compaction nudges, and set `DaemonInternal: true` for compaction/nudge turns so they do not trigger Stage 1 alarm evaluation.
   - Expose a RAM-only `Runner` helper to deliver `<ws:alarm-check>` safely to an idle hosted lead (`DeliverAlarmCheck(replyID, expectedGen, text)` — checks `!c.closed && !c.turn && !c.hasPendingKick()` under `c.do`, marks the pending alarm-check turn, calls `c.takeSteer(text, 0)`), and a RAM-only helper returning compact active-child summaries for that lead.
5. **Debounced 2-stage alarm watcher coordinator:**
   - Add a lightweight RAM-only board version peek on `WhiteboardStores` (e.g. `AuditVersion(root, replyID string) string` using `withHeldBoard(root, replyID, false, ...)` — `activity=false`, zero idle-lease renewal, zero JSON serialization, zero disk I/O) for fast-path `ActivityFingerprint` checks. Reserve full `WhiteboardStores.AuditSnapshot(root, replyID, "")` for when the debounce timer actually fires.
   - On `OnLeadBusy(rid)`: cancel any pending debounce timer and cancel any in-flight Stage 1 `PureOneShot` context for `rid`.
   - On `OnLeadTurnSettled(rid, snap)`:
     - Fast-path return if `!store.HasActive(rid)` (clearing `evalPending`).
     - If `snap.AlarmCheckOnly`: clear `evalPending`, advance `lastEvaluated` to the current RAM `ActivityFingerprint { RingTailName, BoardVersion }`, and record in-memory rejection entries (with clipped 240-rune `snap.TurnReply` and 60s cooldown timestamp) for any alarms suspected in that check that are still active (not disarmed via `call_user`).
     - If `!snap.AlarmCheckOnly && !snap.DaemonInternal`: when the current RAM `ActivityFingerprint { RingTailName, BoardVersion }` differs from `lastEvaluated`, set `evalPending = true` so a queued compaction or subsequent `DaemonInternal` turn cannot swallow the real turn's activity before `OnLeadIdle` runs.
     - If `snap.DaemonInternal`: leave `evalPending` unchanged.
   - On `OnLeadIdle(rid, snap)`:
     - Fast-path return (zero allocations/I/O) if `!store.HasActive(rid)` (clearing `evalPending`) or `snap.AlarmCheckOnly`.
     - If `snap.DaemonInternal`: when `!evalPending`, advance `lastEvaluated` to the current RAM `ActivityFingerprint` and return immediately (zero Stage 1 calls); when `evalPending`, keep `evalPending` set and re-arm the sustained-idle debounce timer so pending real activity interrupted by a compaction/nudge turn is never silently dropped.
     - Otherwise (non-internal, non-alarm turn): compare current RAM-only `ActivityFingerprint { RingTailName, BoardVersion }` against `lastEvaluated`; if equal and `!evalPending`, return immediately; otherwise set `evalPending = true` and arm/reset the sustained-idle debounce timer (`8s` default, injectable clock/timer for tests).
   - When debounce fires:
     - Re-verify active alarms and idle state; assemble bounded RAM-only Stage 1 prompt from `wslive.ReadPinnedRingTail` (newest 30 records), `WhiteboardStores.AuditSnapshot(root, rid, "")`, active child summary, active alarms, and rejection memory, with the exact JSON reply schema spelled out in the system prompt (Prior Decision `0a14c785`).
     - Execute **one** batched `PureOneShot` call (60s timeout) on the `small` tier (`Attribution.Role = "alarm-watcher"`).
     - Parse strict JSON schema; if `suspected` is empty (or all suspected alarms are filtered out by cooldown/cancellation), clear `evalPending`, advance `lastEvaluated` to the snapshotted `ActivityFingerprint`, and stop.
     - If `suspected` is non-empty after filtering, clear `evalPending` only upon successful `DeliverAlarmCheck` (if the lead became busy before delivery, keep `evalPending = true` so the next idle boundary re-evaluates), format the framed `<ws:alarm-check>` message (explicitly instructing the lead to verify against full context, call `ws/session.call_user` **passing the matching `alarm_id`** only if genuinely met, and stay quiet without calling `call_user` if false positive), and deliver via `DeliverAlarmCheck`.

#### Deferred Scope

Full end-to-end invariant stress tests and shipped lead manual guidance are completed in Phase 3.

#### Verification

- Go unit tests: alarm store CRUD, caps, lazy SQLite open/reload, zero-I/O read path, one-shot disarm via `CallUser`; HTTP route tests (localhost/same-origin checks, hosted-only refusal, SSE `user-alarms` rev bump); `wsagent` `OnLeadIdle`/`OnLeadBusy`/`alarmCheckOnly` tests; watcher unit tests with fake `SupervisorPool` and fake clock verifying debounce, batching, and cancellation on busy.
- Frontend TS & Node tests: `/alarm` parser unit tests (`npm run verify`) and composer intercept regression test verifying `/alarm` never hits the message outbox.

### Result (d2de44da) - 2026-12-04

- **Landed:** `33eafc88`, `b5b08438`, `fb7fb818`, `f4c4a491`, `0ae5e1e0`, `6242c083`, `25dd941e`, `6183d65e`, `55fb1bc6`, `d2de44da`.
  - Alarm store & HTTP/SSE: memory-first Storage Type 2 SQLite `internal/wsalarm/store.go` (`user-alarms.db`, lazy open, single-tx schema+first insert, `Ops()` counter, 16-alarm & 500-rune caps, RAM-only `ActivityFingerprint` + rejection memory & 60s cooldown + `evalPending`), `WhiteboardStores.AuditVersion` (`activity=false`), `wsagent.TopLevelLeadTarget` (resident-only), `/s/<rid>/alarms` (`GET`, `POST`, `DELETE`, `DELETE /<id>`), `event: user-alarms` (`{"rev": N}`), atomic `SetAlarmDisarmer` on `CallUser` dispatch acceptance, and `SessionForgotten` / `BeforeUnlock` teardown.
  - Watcher & `wsagent` hooks: `internal/wsalarm/watcher.go` (8s injectable debounce, `OnLeadBusy` timer + Stage 1 ctx cancellation, `evalPending` preservation across `DaemonInternal` turns and cancelled runs, 30-record pinned ring + held board snapshot + RAM-only active child/exec summary, explicit JSON reply schema in system prompt, `<ws:alarm-check>` delivery requiring matching `alarm_id`, post-turn rejection recording & delivery finalization race guard) and `internal/wsagent/` (`OnLeadBusy`, `OnLeadTurnSettled`, `OnLeadIdle`, `OnLeadClosed`, `alarmCheckOnly`/`DaemonInternal` provenance across native compaction & pooled rotation boundaries, `DeliverAlarmCheck`, `ActiveChildrenSummary`, `RunAlarmWatcher` on `small` `PureOneShot`).
  - Frontend `/alarm`: strict ESM TS `frontend/src/alarm-command.ts` + `alarm-command.test.ts`, `/s/alarm-command-<hash>.mjs` (`alarm_command_asset.go`), synchronous `/alarm` intercept before outbox/sendCommand (`dashboard-composer-delivery.js`, `dashboard-composer-pickers.js`), borderless `.d-ualarm-*` chip & accessible popover, `user-alarms` SSE sync & session reset isolation, 18 `js.alarm.*` keys across all 11 locale tables, and `testdata/composer-alarm.test.cjs`.
- **Decisions / deviations:** Alarm-only turns queue external inbox/mail steering so incoming real activity gets a separate turn; native auto-compaction inside an ordinary turn retains external provenance while daemon-triggered compaction/nudge/pooled rotations carry `DaemonInternal: true`; watcher shutdown joins before closing boards, alarm store, and ephemeral pool.
- **Verification:** `internal/wsalarm` `-race` PASS; targeted `internal/wsagent`, `internal/wsdashboard`, `cmd/ws-mcp`, `internal/wsi18n` `-race` PASS; `frontend` `npm run verify && node build.mjs --check` PASS (`685/685`); `TestFrontendComposerAlarmContracts` (`8/8`) & `TestFrontendComposerSleepContracts` (`9/9`) PASS; `TestTestwaitRatchet` PASS; `GOOS=windows go vet ./...` PASS.

---

### Phase 3: End-to-End Guard Verification, Shipped Lead Guidance & Operational Polish

Depends on Phase 1 and Phase 2.

Lock down all safety invariants with comprehensive end-to-end tests, add concise downstream-neutral lead guidance, and ensure all package/manifest contracts pass cleanly.

#### Deliverables

1. **Comprehensive end-to-end Go test matrix (`testing.md` compliant, event-driven, zero real-time sleeps):**
   - **Loop prevention:** `<ws:alarm-check>` turn produces no external activity and does not call `call_user` → post-turn settlement advances `ActivityFingerprint` and fires **0** subsequent Stage 1 evaluations.
   - **False-positive rejection memory & non-retrigger (including queued-input exit):** Lead rejects a suspected alarm (both when transitioning directly to idle AND when queued external input immediately kicks a follow-up turn) → rejection summary & 60s cooldown recorded in RAM via `OnLeadTurnSettled` → unrelated activity within cooldown does not re-wake lead; subsequent Stage 1 prompt receives the rejection summary; genuine new evidence after cooldown can re-suspect and succeed.
   - **Burst debounce coalescing & daemon-internal interruption:** Rapid sequence of 5 back-to-back child completion turns within the debounce window produces exactly **1** Stage 1 `PureOneShot` call after sustained idle. Additionally, both (a) a real turn going idle followed by a compaction/compaction-nudge (`DaemonInternal`) turn starting inside the 8s debounce window, and (b) a real turn that ends with a compaction already queued (`hasPendingKick() == true`, skipping `OnLeadIdle` until compaction finishes), preserve `evalPending` via `OnLeadTurnSettled` and produce exactly **1** Stage 1 call once idle settles; conversely, a standalone `DaemonInternal` turn with `!evalPending` produces **0** Stage 1 calls.
   - **In-flight cancellation:** Lead becomes busy while Stage 1 `PureOneShot` is in flight → Stage 1 context is cancelled and any late reply is discarded without injecting `<ws:alarm-check>`.
   - **Multi-alarm batching:** 4 active alarms on one lead are evaluated in **1** single `PureOneShot` call.
   - **One-shot auto-disarm & zero-client replay:** Lead confirms and calls `ws/session.call_user(alarm_id: a1)` → alert dispatched through `UserAlertRouter` (`status: "delivered"` with live stream, or `status: "queued"` with 0 streams and replayed upon stream connect until `POST /api/alerts/<id>/dismiss`), `a1` removed from active alarms, remaining alarms stay armed; dispatch failure leaves `a1` armed.
   - **Pluggable alert routing:** Custom `AlertRoutePolicy` routes alerts selectively across mock `local-dashboard`, `chat`, and `email` `UserAlertSink` channels without altering `ws/session.call_user` or alarm disarm semantics.
   - **Top-level-lead-only gate:** Spawned worker (both delegate key and rendered lead-scoped key with `parent != ""`) calling `ws/session.call_user` is refused and emits 0 alerts.
   - **Zero-file-I/O idle invariant:** Measure file/SQLite operations across idle-boundary checks (0 alarms, unchanged `ActivityFingerprint` via `AuditVersion` with `activity=false`, debounce, Stage 1 snapshot read, false-positive rejection) and assert **0** file touches and **0** held-board idle-lease renewals on the fast path.
   - **Session lifecycle cleanup:** Closing/forgetting a session purges its active alarms and cancels pending debounce timers.
2. **Electron & frontend regression polish:**
   - Verify keyboard/screen-reader accessibility (`role="alert"`, focus-safe dismiss button) on the dismissible alert banner and active-alarm popover.
   - Verify Electron `flashFrame(false)` clears cleanly on both window focus and in-page dismiss; verify topic navigation when clicking a `call_user` alert carrying `topic`.
3. **Shipped lead guidance & manifest regeneration:**
   - Add a concise section in `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (downstream-neutral per `shipped-surface-boundary.md` and `skill-authoring.md`) explaining:
     - When and how a top-level lead uses `{{.McpNamespace}}/session.call_user` (`urgency: "normal" | "alarm"`, optional `topic`, `alarm_id`).
     - How to handle a `<ws:alarm-check>` verification turn: check full context, call `{{.McpNamespace}}/session.call_user` **with the matching `alarm_id` required** only if the condition is genuinely satisfied (so the one-shot alarm auto-disarms rather than recording a false-positive rejection), and otherwise respond briefly or stay quiet without calling `call_user` so the user is not disturbed.
   - Regenerate the resource manifest (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`) and verify all `wsrsrc` and `wsflow` contract tests pass.

#### Verification

- Run targeted Go packages with `-race` (on `w5090` per build policy): `./internal/mcp/...`, `./internal/wsagent/...`, `./internal/wsdashboard/...`, `./internal/wsalarm/...` (if added), `./internal/wsrsrc/...`, `./cmd/ws-mcp/...`.
- Run `npm run verify` and `node build.mjs --check` in `agents-plugin-tool/frontend/`.
- Run Electron `node --test` suites in `agents-plugin-tool/desktop/test/`.
- Confirm `WSRSRC_REGEN=1` produces a clean, zero-drift resource manifest and `runtime.json` passes all contract tests.

### Result (76c8e398) - 2026-12-04

- **Landed:** `5966b2c1`, `93ca5dcba`, `0f88a770`, `dc6726cc`, `b2c6e456`, `f72d7fdc`, `c8905a20`, `76c8e398`.
  - End-to-end invariant matrix: `cmd/ws-mcp/useralarms_e2e_test.go`, `internal/wsagent/alarms_watcher_integration_test.go`, and `internal/mcp/whiteboard_audit_version_test.go` covering all 10 invariants with real `Runner`, `Store`, `Watcher`, `WhiteboardStores`, pinned ring, `Daemon`, `UserAlertRouter`, `LocalDashboardSink`, HTTP/SSE, and MCP `session.call_user` (loop prevention, direct & queued-input rejection + 240-rune summary + 60s cooldown, real 5-child burst coalescing + debounce/queued/standalone `DaemonInternal` compaction interruption, in-flight Stage 1 cancellation & late-reply discard, 4-alarm single-call batching, one-shot disarm + queued zero-client replay + dismiss + dispatch-failure retention, pluggable local/chat/email `AlertRoutePolicy`, delegate & parented lead-scoped worker refusal, zero-file-I/O & zero-board-lease-renewal measurement, and session close/forget cleanup).
  - Hardening fixes discovered during Phase 3 & `code-review-lite`: added non-renewing `AuditSnapshotNoActivity` for background alarm snapshots (preserving user-triggered `AuditSnapshot` lease renewal), wired `sessionForgotten` to invalidate active watcher timers/in-flight runs, hardened focus restoration on banner/popover dismissal, and serialized cross-tab user-alert election before playback (`76c8e398`).
  - Shipped guidance & contracts: added downstream-neutral `session.call_user` and `<ws:alarm-check>` guidance to `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`, regenerated `agents-plugin-wsflow/rsrc/manifest.json` (`WSRSRC_REGEN=1`), and verified `generate-package-assets.py --check`.
- **Decisions / deviations:** Split the 10-invariant E2E matrix across `cmd/ws-mcp`, `internal/wsagent`, and `internal/mcp` to assert package-private zero-I/O and lease-due counters without exposing test-only hooks; used canonical `rec.Root` in E2E tests for macOS `/var` symlink parity; existing Electron focus/attention-clear and topic-navigation regressions already passed (`43/43`) without desktop edits.
- **Verification (post-review HEAD `76c8e398`):**
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsalarm/... ./internal/wsrsrc/...` — PASS (`wsalarm` 1.781s, `wsrsrc` 5.701s).
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout 25m -run 'Test(UserAlarm|UserAlert|LocalDashboardSink|DaemonDispatchUserAlert|InternalUserAlert|SessionCallUser|WhiteboardAuditVersion|AuditVersion|Alarm|LeadIdle|LeadBusy|LeadTurnSettled|DeliverAlarmCheck|RunAlarmWatcher|ActiveChildren|TopLevelLeadTarget|RuntimeManifest|Rsrc|GeneratedAsset|AlarmCommand|FrontendComposerSleep|FrontendComposerAlarm)' ./internal/mcp/... ./internal/wsagent/... ./internal/wsdashboard/... ./cmd/ws-mcp/...` — PASS (`mcp` 5.082s, `wsagent` 6.675s, `wsdashboard` 11.054s, `cmd/ws-mcp` 6.347s).
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsi18n/... -run 'TestOtherTables|TestPlaceholders|TestDuplicate|TestTable|TestI18n'` — PASS (2.290s).
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -short -count=1 -run TestTestwaitRatchet ./internal/wstestutil` — PASS (1.082s).
  - `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` — PASS (0 diagnostics).
  - `cd agents-plugin-tool/frontend && npm run verify && node build.mjs --check` — PASS (`685/685`, 21 bundles).
  - `cd agents-plugin-tool/desktop && node --test test/notify.test.cjs test/native-bridges.test.cjs test/preload.test.cjs` — PASS (`43/43`).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` — PASS.
  - `python3 -m unittest discover -s agents-plugin-wsflow/tests` — 206 tests, 3 skipped, only pre-existing unrelated baseline failure (`internal/wschat/schema.go:165,174`); zero new failures.
  - `git diff --check` — PASS.
