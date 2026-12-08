---
title: "소유자 호출(ws/session.call_user) 일회성 명령 실행 액션 확장"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: b2064406f2d1fce6
sage-review-design-reviewed: b2064406f2d1fce6
completed: 2026-12-08
---

# Owner-called one-shot command action on `ws/session.call_user`

## Background

When a hosted lead calls `ws/session.call_user` to ask the owner to run a
one-off verification, build, or live-source swap command, the owner currently
has to copy the command manually or ask the lead to register a persistent
worktree command card via `ws/session.register_user_command`. Adding an
optional one-shot `command` object to `ws/session.call_user` lets an open
hosted lead attach a single inspectable, one-use bash command directly to the
alert, which the owner can review inline and execute with a 1s press-and-hold
(`WsHoldConfirm`) from either the live alert banner or a silently reopened
alert card from the topbar Alarm History popover.

### Settled baseline contracts

Settled baseline contracts this ticket extends without altering their core guarantees:

- **`user-alert` delivery & replay (`35e79486c`, `de09c0e27`):** `UserAlertRouter` + `LocalDashboardSink` (`agents-plugin-tool/internal/wsdashboard/user_alert.go`) keep a 16-entry / 30m TTL live ring in RAM; `user-alert.ts` (`PLAYED_TTL_MS = 30m`) deduplicates chime and OS notifications across tabs via `BroadcastChannel` and `localStorage`.
- **`alert-history` durable store & read-dismiss coupling (`cc988b8c7`, `7fabe8765`):** `wsalerthistory.Store` (`agents-plugin-tool/internal/wsalerthistory/store.go`) persists up to 200 entries / 30 days in SQLite WAL (`schemaVersion = 1`) with RAM-only `Snapshot()` reads; `POST /api/alerts/read` (`alert_history.go:268-273`) also dismisses any matching live banner in `LocalDashboardSink`.
- **`composer_exec` & dual-scope user commands (`bbdbba130`, `a90139ea3`):** `ComposerExecService` (`agents-plugin-tool/internal/wsdashboard/composer_exec.go`, `agents-plugin-tool/cmd/ws-mcp/composer_exec.go`) runs `OriginUser` shell lines under the lead's bound worktree and `OpenGen` fence with `WsHoldConfirm` 1s press-and-hold, `PassiveHand` inside the 10s `ComposerWindow`, and ordinary async exec completion notices beyond 10s.

## Decisions

### Owner Settled Decisions

- **(2878)=a — inline command preview + 1s press-and-hold (`WsHoldConfirm`):**
  Always render an inline command preview (`line` + resolved `cwd` code
  snippet) visibly on the alert widget (`d-ualert`) and require a **1s
  press-and-hold (`WsHoldConfirm`)** to execute (matching `register_user_command`
  `[▶]` muscle memory and preventing accidental misclicks near "Go to session"
  and "Dismiss").
- **(2879)=a — execute from Alarm History while originating hosted lead is open:**
  Allow executing unexecuted one-shot bundled commands from the topbar **Alarm
  History** popover (`alert-history`) even after the live banner is dismissed
  or past the 30m live TTL (`userAlertTTL = 30 * time.Minute` at
  `agents-plugin-tool/internal/wsdashboard/user_alert.go:144`), **as long as**
  the originating hosted lead is still open at the same `OpenGen` and worktree
  root (otherwise fail closed and show unavailable/expired state).
- **(2887)=a — true parity with `register_user_command` / `ComposerExecService.Launch` (supersedes `(2880)=a`):**
  Keep execution result delivery identical to `register_user_command` /
  `ComposerExecService.Launch` with **zero changes to `execjob`/`wsagent`**:
  - Commands finishing within the 10s `ComposerWindow` are delivered via
    `PassiveHand` (`wsdashboard/composer_exec.go:771-797,935-950` ->
    `cmd/ws-mcp/exec_hosted.go:167-169`; does not auto-wake an idle lead).
  - Commands exceeding 10s convert to async: their `exec_id` is handed
    passively on conversion (`cmd/ws-mcp/composer_exec.go:64-72`), and their
    eventual completion is delivered via the ordinary exec completion notice
    (`wsdashboard/composer_exec.go:766-770,1002-1007` -> `execSessions.Notify`
    -> `Runner.AdmitCompletion` `cmd/ws-mcp/exec_hosted.go:171-172` ->
    `wsagent/exec_seams.go:360-368`), which wakes an idle lead — identical to
    `register_user_command`.
- **2026-12-08 Owner UX Update (Alarm History dogfood) — silent reopen on row click + `Open ↗` button:**
  In the topbar Alarm History popover (`agents-plugin-tool/frontend/src/alert-history.ts`):
  1. **History row body click -> silently reopen the full alert popup (`d-ualert`):**
     Clicking the main body of a history row marks it read (as today) and
     re-surfaces/reopens the full `d-ualert` card **silently** (MUST NOT replay
     the WebAudio chime and MUST NOT trigger an OS desktop notification, via
     `UserAlertController.reopenSilent(alert)` bypassing `receiveAlert`,
     `electAndDeliver`, and `PLAYED_TTL_MS`). Inside that reopened `d-ualert` card, the owner can
     read the full untruncated message and — if the alert carries a bundled
     one-shot `command` (and `OpenGen` + worktree root remain valid per
     `(2879)=a`) — inspect the inline `line` + `cwd` snippet and run it via
     the exact same 1s `WsHoldConfirm` Play button (or see its `running` /
     `succeeded` / `failed` / `unavailable` badge). On the compact history row
     (`.ah-li`) itself, render only a compact command-status indicator chip
     when `command` is present (e.g., `command pending` / `ran` / `failed` /
     `expired`), never a full code block or hold button.
  2. **Direct session jump -> compact bottom-right `Open ↗` (`열기 ↗`) button:**
     Replace the full-row `<button class="ah-it">` navigation behavior with a
     non-nested interactive layout (valid HTML — no `<button>` inside
     `<button>`, e.g., a row body trigger plus a sibling action row/footer
     containing the compact bottom-right `Open ↗` / `열기 ↗` button, while
     preserving the existing `armed` cancel button `.ah-cancel`). Clicking
     `Open ↗` marks the entry read and navigates directly to the alert's
     session/topic.
     (Silent reopen MUST bypass `receiveAlert` / `electAndDeliver` /
     `PLAYED_TTL_MS` completely via a dedicated `UserAlertController.reopenSilent(alert)`
     entrypoint, and reopened history card instances MUST be isolated from
     `user-alert-dismiss` echoes triggered by `POST /api/alerts/read` ->
     `sink.Dismiss` at `alert_history.go:268-273`.)

### Technical Decisions & Compatibility Tiers

- **Open hosted leads only & `session_key` identity match:**
  Bundled `command` on `ws/session.call_user` is admitted only for
  authenticated open hosted leads, mirroring `register_user_command` at
  `agents-plugin-tool/internal/mcp/user_commands.go:20-142` (`s.conversation`
  trusted binding + `host.Lead(s.conversation)`). In
  `agents-plugin-tool/internal/mcp/session_call_user.go:42-48`, before
  admitting a `command` payload, verify that `wsmailbox.ReplyID(key) == s.conversation`
  (rejecting cross-session command injection; raw `session_key` never equals
  `s.conversation`).
  Standalone CLI leads remain allowed for text-only `session.call_user` and
  receive a clear refusal if they pass `command`.
- **Authoritative daemon-side `worktree_root` & `open_gen` derivation:**
  Do **not** resolve or forward authority fields (`worktree_root`, `open_gen`)
  from the MCP layer or trust them from `/internal/user-alert` free JSON
  (`daemon_http.go:205-209`). Hosted leads dispatch via in-process
  `proxyHost.CallUser` (`cmd/ws-mcp/dashboard.go:36-49`), which copies only
  the `Command` payload fields (`label`, `line`, `cwd`, `description`).
  Inside the daemon handler (both in-process `CallUser` and
  `/internal/user-alert`), derive `worktree_root` and `open_gen`
  authoritatively from daemon runner/session state (extending
  `ComposerExecService` at `composer_exec.go:117-136` or reusing
  `Runner.ComposerRoot` at `wsagent/composer_exec.go:63`, just as
  `composer_usercmd.go:345` takes root from `users.Get`), keeping `Launch`-time
  `sameRoot`/`Gen` check as the final fence.
- **Single optional `command` object (not a list):**
  `command?: { label: string; line: string; cwd?: string; description?: string }`
  with the exact `wsusercmd` bounds verified in
  `agents-plugin-tool/internal/wsusercmd/registry.go:32-36,235-268`:
  - `MaxLabel = 64` runes, trimmed, non-empty, valid UTF-8, no control chars
    (`unicode.IsControl`).
  - `MaxDescription = 256` runes, trimmed, valid UTF-8, no control chars.
  - `MaxLine = 4 << 10` (4096 bytes), non-blank UTF-8 (`wsusercmd.ValidateLine`).
  - `MaxCwd = 512` bytes (`wsusercmd.ValidateCwdSyntax`).
  - `wsusercmd.ValidateWorktreeCwd(root, effCwd)`
    (`agents-plugin-tool/internal/wsusercmd/cwd.go:61`) is enforced at **both**
    `call_user` dispatch time (when resolving and recording the originating
    worktree root + `OpenGen`) and click execution time.
- **Security & single-shot atomicity:**
  - `POST /api/alerts/{id}/run` is gated by `TrustedWrite(r)` (`localViewer`
    else `404`; `sameOrigin` else `403`, matching
    `alertHistoryAccess` at `agents-plugin-tool/internal/wsdashboard/alert_history.go:170-185`)
    and the `localhostAuthenticated` cookie. Hide the Play button for
    non-`localViewer` browsers (e.g., LAN mode).
  - Atomic server-side CAS transition (`pending -> running -> succeeded | failed | lost`)
    under the `wsalerthistory.Store` / sink mutex before calling
    `ComposerExecService.Launch`
    (`agents-plugin-tool/internal/wsdashboard/composer_exec.go:72-86,128`),
    bound to deterministic `submission_id = "ua-" + alert_id` and `Gen`
    (`OpenGen`) + `Root` (`worktree_root`) fence. Concurrent or duplicate
    requests return `409 Conflict` (including current command status) without
    launching a second process.
  - While `running`, clicking Play does **not** auto-dismiss the live banner.
    Status updates (`running`, `succeeded`, `failed`, `lost`, `expired`, exit
    code, `exec_id`) sync across tabs via SSE (`user-alert-update` /
    `alert-history` rev) and `BroadcastChannel`. Note: `ws:cexec-admitted`
    (`dashboard-composer-exec.js:617-620`, acts only on `origin === "cexec"`)
    and the tree Exec HUD (`exec_hud.go:274`, skips `OriginUser`) do **not**
    display `OriginUser` one-shot runs; Exec HUD integration is out of scope,
    and >10s live progress is shown directly on the `d-ualert` card and Alarm
    History row (`running` badge + `exec_id`, updated on completion via SSE).
- **Compatibility Tiers (per `ai-docs/manuals/release-compatibility.md`):**
  - **T0 (transparent)** on MCP `session.call_user` (optional `command` field
    added to `toolsot/13_session.d.ts:9-24` and `tools_generated.go`; legacy
    text-only callers unaffected) and on `/internal/user-alert` + SSE JSON:
    `agents-plugin-tool/internal/wsdashboard/daemon_http.go:206` decodes
    `UserAlert` without `DisallowUnknownFields`, and
    `agents-plugin-tool/frontend/src/user-alert.ts:145-168` (`normalizeUserAlert`)
    ignores unknown keys.
  - **T1 (display-degraded, patch-safe)** on `alert-history.db`: **DO NOT
    bump `PRAGMA user_version`** (`agents-plugin-tool/internal/wsalerthistory/store.go:32,129-131`
    fails closed with `ErrStoreNewer` when `version > schemaVersion (1)`,
    which would create a T3 boundary). Keep `user_version = 1` and add
    defaulted columns (`cmd_json TEXT NOT NULL DEFAULT ''`,
    `cmd_status TEXT NOT NULL DEFAULT ''`, `cmd_exec_id TEXT NOT NULL DEFAULT ''`,
    `cmd_exit_code INTEGER`, `cmd_error TEXT NOT NULL DEFAULT ''`,
    `cmd_executed_at TEXT NOT NULL DEFAULT ''`,
    `open_gen INTEGER NOT NULL DEFAULT 0`,
    `worktree_root TEXT NOT NULL DEFAULT ''`) via an idempotent
    `ensureExtensions` helper (`PRAGMA table_info(alert_history)` ->
    `ALTER TABLE`), matching `ensureV2Extensions` in
    `agents-plugin-tool/internal/wsusercmd/store.go:185-242`.
    Evidence that old binaries stay T1-safe: `store.go:83` defines explicit
    `columns`, `store.go:142,148` selects and scans only those explicit
    columns, `store.go:291` inserts with explicit column list (new columns
    take SQLite defaults), and `store.go:345` updates only `read_at` and
    `dismissed_at` (`UPDATE alert_history SET read_at=?,dismissed_at=? WHERE alert_id=?`),
    preserving all new columns intact across `MarkRead`/`Dismiss`.
- **Performance (`ai-docs/manuals/performance.md`):**
  Zero extra file touches on idle, SSE replay, banner render, or
  `GET /api/alerts/history` (all served from the in-memory `Snapshot` at
  `wsalerthistory/store.go:228-248`); 1 SQLite WAL write on Play claim
  (`pending -> running`) and 1 SQLite WAL write on completion
  (`running -> succeeded | failed | lost`).
- **Shipped-surface boundary (`AGENTS.md` Rules 4–5, `ai-docs/manuals/shipped-surface-boundary.md`):**
  Update the shipped lead workflow manual
  (`agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:251-273`)
  and `agents-plugin-tool/internal/mcp/toolsot/13_session.d.ts:9-24` (+
  generated MCP docs/goldens) for downstream projects with zero repo-specific
  leaks (no mention of `devenv`, `dev/live-source`, `w5090`, etc.).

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
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

### Applicable `AGENTS.md` Implementation Conventions

| paths | manual |
|---|---|
| `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/` | `ai-docs/manuals/skill-authoring.md` |
| `agents-plugin-wsflow/` | `ai-docs/manuals/wsflow-mirroring.md` |
| `agents-plugin-tool/internal/mcp/` | `ai-docs/manuals/ws-mcp.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |
| `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/dashboard-style.md` |
| `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go` | `ai-docs/manuals/frontend-typescript.md` |
| `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/live-ui-workflow.md` |

### Domain Constraints

- **Frontend TypeScript (`ai-docs/manuals/frontend-typescript.md`):**
  Author browser modules in strict ESM TypeScript under
  `agents-plugin-tool/frontend/src/`, spell relative imports with `.ts`,
  keep `erasableSyntaxOnly` compliance (no enums or parameter properties),
  build into git-ignored `assets/generated/` via `node build.mjs [--install]`,
  and verify with `npm run verify` (`tsc` + `node:test`). Never commit
  generated `.mjs` files.
- **Dashboard styling (`ai-docs/manuals/dashboard-style.md`):**
  Use borderless Material tonal surfaces (`--wb-card`, `--wb-muted`,
  `--wb-wash`, `--wb-fg`, `--wb-muted-fg`, `--wb-primary`, `--wb-ok`,
  `--wb-warn`, `--wb-warn-ink`, `--wb-fail`, `--wb-mono`, `--wb-sans`) and
  `color-mix(in srgb, ...)` washes; no boxy `1px solid` outlines around rows
  or buttons, and no pure `#fff` ink on dark surfaces.
- **i18n (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
  Add every new UI string key across all 11 locales (`de.json`, `en.json`,
  `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`,
  `ru.json`, `zh-Hans.json`, `zh-Hant.json`).
- **Testing (`ai-docs/manuals/testing.md`):**
  Use event-driven synchronization or `wstestutil.Wait`/`WaitFor` in Go tests;
  no raw `time.Sleep` or sub-second `time.After` (`TestTestwaitRatchet`).
  Note: remote builds/tests run on `w5090` per project notes.

## Prior Decisions

- 073a59310 (2026-12-07, commit): "Use held SQLite WAL recovery storage with explicit columns and delta transactions; immutable atomic snapshots avoid waiting behind writes and filter age in RAM." — bearing: constrains
- bbdbba130 (2026-11-24, commit): "Keep storeSchemaVersion=2 (T0/T1 patch-safe) by adding root_user_commands table and idempotent ALTER TABLE user_commands ADD COLUMN prompt/cwd instead of bumping schema version." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `internal/mcp/session_call_user.go`, `toolsot/13_session.d.ts`, `wsalerthistory/store.go`, `wsdashboard/user_alert.go`, `alert_history.go`, `frontend/src/user-alert.ts`, `alert-history.ts`, 11 `wsi18n/tables/*.json`, `lead-workflow-manual.md` |
| scope.surface | cross-module | MCP `session.call_user` -> `/internal/user-alert` -> `wsalerthistory` + `ComposerExecService` + SSE -> `user-alert.ts` & `alert-history.ts` |
| scope.new_public_symbol | yes | `wsalerthistory.Store` command CAS methods (`ClaimCommand`, `CompleteCommand`), `wsalerthistory.Entry` command fields, `UserAlert` command fields |
| scope.new_type_contract | yes | Optional `command` on `session.call_user` (T0), `POST /api/alerts/{id}/run`, `user-alert-update` SSE, `alert-history.db` v1 additive columns (T1) |
| scope.test_surface | existing | Existing `session_call_user_test.go`, `user_alert_test.go`, `wsalerthistory` tests, `user-alert-render.test.ts`, `alert-history.browser.cjs`, plus new CAS/run/E2E tests |
| complexity.reuse_points | confirmed | Reuses `wsusercmd` bounds & `ValidateWorktreeCwd`, `ensureV2Extensions` pattern, `TrustedWrite`, `ComposerExecService.Launch`/`Hand`, `WsHoldConfirm` |
| complexity.side_effect_risk | moderate | One-shot command execution spawns a shell under the lead's worktree and writes a `PassiveHand` receipt; guarded by `TrustedWrite`, `OpenGen` fence, `WsHoldConfirm`, and CAS |
| risk.correctness | moderate | Concurrent `/run` deduplication (`409 Conflict`), `OpenGen` + `worktree_root` fence, and silent Alert History reopen without audio/OS notification |
| risk.fit | low | All extension points (`wsusercmd`, `wsalerthistory`, `ComposerExecService`, `WsHoldConfirm`, `dashboard-notifications.js`) verified in current tree |
| risk.test | moderate | Requires Go unit/race tests, `frontend` `npm run verify` + build, `wsi18n` 11-locale parity, and Playwright browser E2E tests |
| risk.security_or_contract | high | Executes shell commands from browser click; requires `TrustedWrite(r)` + `localhostAuthenticated`, `ValidateWorktreeCwd`, `OpenGen` fence, atomic CAS, and T0/T1 compatibility |

## Phases

### Phase 1: Backend MCP `call_user` command, `wsalerthistory` v1 extensions, atomic `/run` route, and SSE sync

- **MCP schema, validation & host dispatch:**
  - Extend `ws.session.call_user` in
    `agents-plugin-tool/internal/mcp/toolsot/13_session.d.ts:9-24` with
    optional `command?: { label: string; line: string; cwd?: string; description?: string }`,
    and regenerate `tools_generated.go` / golden files (`tools_golden.json`,
    `return-shapes/baseline.json`).
  - In `agents-plugin-tool/internal/mcp/session_call_user.go`, parse and
    validate `command` using `wsusercmd` bounds (`MaxLabel=64`,
    `MaxDescription=256`, `MaxLine=4096`, `MaxCwd=512`, no control chars in
    `label`/`description`, valid non-blank UTF-8 `line`, valid `cwd` syntax).
  - Gate bundled `command` to authenticated open hosted leads (mirroring
    `agents-plugin-tool/internal/mcp/user_commands.go:20-142`) and verify that
    `wsmailbox.ReplyID(key) == s.conversation` (`session_call_user.go:42-48`);
    refuse standalone CLI leads or cross-session keys with a clear error when
    `command` is supplied while preserving text-only `call_user` for all
    top-level leads.
  - Update `proxyHost.CallUser` (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:36-49`)
    to copy the `Command` payload fields (`label`, `line`, `cwd`,
    `description`) without forwarding authority fields from MCP.
  - Inside the daemon dispatch path (both in-process `CallUser` and
    `/internal/user-alert`), derive `worktree_root` and `open_gen`
    authoritatively from daemon runner/session state (via extended
    `ComposerExecService` at `composer_exec.go:117-136` / `Runner.ComposerRoot`
    at `wsagent/composer_exec.go:63`), validate
    `wsusercmd.ValidateWorktreeCwd(root, effCwd)` synchronously at dispatch
    time, and store the resolved `cwd`, `worktree_root`, and `open_gen`.
- **Durable `wsalerthistory` v1 additive schema & CAS transitions:**
  - In `agents-plugin-tool/internal/wsalerthistory/store.go`, keep
    `schemaVersion = 1` and add `ensureExtensions(ctx, tx)` (checking
    `PRAGMA table_info(alert_history)` before `ALTER TABLE`) for `cmd_json`,
    `cmd_status`, `cmd_exec_id`, `cmd_exit_code`, `cmd_error`,
    `cmd_executed_at`, `open_gen`, and `worktree_root`.
  - On `Store.Open()`, reconcile any leftover `cmd_status = 'running'` rows to
    `'lost'` (since composer cards and replay fences are in-memory only and
    lost across daemon restart, `composer_exec.go:147-161`).
  - Extend `Entry` and `Snapshot` reads (RAM-only) and add atomic CAS
    methods on `Store` (`ClaimCommand(alertID)` transitioning
    `pending -> running` under `s.mu`, `CompleteCommand(alertID, ...)`
    transitioning `running -> succeeded | failed | lost | expired | pending`),
    performing 1 WAL write per transition and emitting `s.onChange()`.
- **Atomic `POST /api/alerts/{id}/run`, `ComposerExecService`, and SSE sync:**
  - Add `POST /api/alerts/{id}/run` gated by `TrustedWrite(r)` (`localViewer`
    else `404`; `sameOrigin` else `403`) + `localhostAuthenticated` cookie.
  - Verify the originating hosted lead is still open (`ComposerExecService.Open(replyID)`)
    at the recorded `open_gen` and `worktree_root`, re-run
    `wsusercmd.ValidateWorktreeCwd(root, effCwd)`, atomically claim
    `pending -> running` (returning `409 Conflict` with current status on
    duplicate/concurrent requests), and invoke `ComposerExecService.Launch`
    with deterministic `submission_id = "ua-" + alert_id` and `ComposerWindow`
    (supplying `d.composer.token()` server-side inside the route or using a
    dedicated CAS-backed admit path where `ClaimCommand` replaces the browser
    page-token anti-replay role required by `composerAdmitSlot` at
    `composer_exec.go:674`).
  - Handle synchronous `Launch` refusal after `ClaimCommand`: because
    `composerAnswer` returns `202` and invokes `Launch` in a goroutine
    (`composer_exec.go:555-572`), a synchronous `Launch` refusal surfaces as
    `job.ExecID == ""` inside `composerRun` (`composer_exec.go:771-777`),
    outside `composerFinalize`/`composerSettle`. Hook the `expired`-vs-`pending`
    rollback in `composerRun`, classifying `OpenGen`/worktree-root mismatch
    by re-checking `Open`/`ComposerRoot` rather than string-matching
    `errors.New`, and rolling back to `'pending'` on transient admit error —
    never leave the row stuck in `'running'` or mark it `'succeeded'`.
  - Wire `CompleteCommand` into **both** `composerFinalize` (<=10s in-window
    and >10s async completion) and the `composerSettle` error/pruned-job path
    (`composer_exec.go:1063-1067`, mapping pruned/lost job to `'lost'` or
    `'failed'`).
  - Keep `ComposerExecService.Launch` completion delivery unchanged per `(2887)=a`:
    `PassiveHand` within `ComposerWindow` (no wake), and passive `exec_id`
    hand-off on >10s conversion + ordinary exec completion notice via
    `execSessions.Notify` / `Runner.AdmitCompletion` (waking idle lead).
  - Broadcast command state updates (`running`, `succeeded`, `failed`, `lost`,
    `expired`, `exec_id`, `exit_code`, `error`) via `user-alert-update` +
    `alert-history` SSE events and expose availability metadata on
    `GET /api/alerts/history` (without extra file I/O).
- **Verification (Phase 1):**
  - Go unit/integration tests for `session.call_user` validation,
    `wsmailbox.ReplyID(key) == s.conversation` identity match & hosted-lead
    gating, `wsalerthistory` v1 migration + startup `'running' -> 'lost'`
    recovery + old-binary T1 compatibility, concurrent `POST /api/alerts/{id}/run`
    `409` atomicity, `composerRun` `Launch` refusal rollback/expiry,
    `composerFinalize` + `composerSettle` completion hooks, `OpenGen`/worktree
    fence, `(2887)=a` `PassiveHand` / async notice parity, and SSE
    `user-alert-update` / `alert-history` rev emission.

### Result (f20ef48) - 2026-12-08

- Implemented the optional validated command payload and hosted-lead identity
  gate, input-only proxy copy, authoritative daemon root/generation derivation,
  dispatch/run cwd checks, trusted local authenticated `/run`, deterministic
  composer submission, durable single-winner CAS, refusal rollback, completion
  and lost-job settlement, and command SSE/history updates.
- Kept SQLite schema version 1 with the eight defaulted extension columns;
  startup reconciles running commands to lost. Snapshots deep-copy command
  state and remain RAM-only. Legacy explicit-column read/dismiss updates retain
  command data. Normal execution adds one claim and one completion WAL write;
  async exec-id publication stays in RAM. `execjob` and `wsagent` are unchanged.
- Independent `code-review-lite` reviewed `develop...faee8f9`: no Critical and
  one Important finding (unordered cross-tab updates). Fixed in `f20ef48`:
  authoritative command revisions travel in SSE/history/tab messages and are
  persisted in existing `cmd_json` within the same transition writes. Even
  durable revisions reserve the next odd revision for async conversion;
  restart recovery advances beyond both. A stale publisher cannot regress the
  live ring. This adds no schema column or version boundary (T0 JSON, T1 store).
- Verification ran only on w5090 through `sys_lock.sh remote w5090 parallel-run`
  with sync inside the slot and both Playwright environment variables set:
  - `go test -v ./internal/mcp -run 'TestSessionCallUser|TestToolsGeneratedFreshness|TestToolsGoldenParity|TestListedToolSchemasFitByteCap|TestDocReturnShapePreservesExistingSurfaces|TestHarnessWordingGolden' -count=1`:
    PASS, 0 FAIL / 0 SKIP; includes codegen/golden parity and 1450-byte schema cap.
  - `go test -v ./cmd/ws-mcp -run 'Test.*Composer|Test.*UserAlert|Test.*CallUser' -count=1`:
    PASS, 0 FAIL / 0 SKIP; exercises proxy and in-window/async receipt behavior.
  - Final post-review `go test -race -v ./internal/wsalerthistory ./internal/wsdashboard -run 'Test.*Alert|Test.*CallUser' -count=1`:
    PASS (1.333s / 25.553s), 0 FAIL / 0 SKIP, no race reports. Includes CAS,
    migration/legacy writer, revision rollback/conversion/restart persistence,
    access/cwd/generation fences, refusal, completion/pruned settlement, SSE,
    RAM-only reads, and Chromium `TestAlertHistoryBrowser` (12.13s).
- Broader requested five-package Go run was attempted: MCP, history, and i18n
  passed; dashboard timed out at 600s amid unrelated board/audit browser
  failures, and cmd fixtures failed on rsync's missing `libpopt.so.0` and lock
  inspection timeouts. Its platform/opt-in skips are not counted as targeted
  passes. The parent explicitly directed completion using the ticket's
  targeted gates, leaving unrelated failures outside this change.
- Commits: `e04598bb4759dff519d380fddaef892224f47a14` (ticket metadata),
  `6eaf7bf88767da1b804969c8ba7a20e3efb0a441` (implementation),
  `d788fb9544508bace36b04042b3c40716c8abeff` (generated contracts), and
  `f20ef48145b5ba811ad9908b1451ccb9812bbe17` (review fix).
- Omitted: independent reviewer test execution (read-only review); no second
  review round, as required by the lite allocation. No feature finding remains.

### Phase 2: Frontend alert banner & history popover UI, 11-locale i18n, tests, and shipped lead guidance

- **Live alert card (`user-alert.ts` + `lib/user-alert-address.ts` + `dashboard.css`):**
  - Extend `UserAlertPayload` / `NormalizedUserAlert` in
    `agents-plugin-tool/frontend/src/user-alert.ts` with optional `command`
    status/metadata fields (`label`, `line`, `cwd`, `description`, `status`,
    `exec_id`, `exit_code`, `error`, `available`).
  - Render an inline command preview (`line` + resolved `cwd` code snippet
    plus optional `description`) visibly inside `d-ualert` (`dashboard-style.md`
    tonal surface tokens) and attach **1s press-and-hold (`WsHoldConfirm`)** to
    the Play button (`POST /api/alerts/{id}/run`). Hide the Play button for
    non-`localViewer` browsers.
  - Keep the live banner open while `running` (do not auto-dismiss on Play),
    show live `running` (with `exec_id` for >10s runs) / `succeeded` /
    `failed` / `lost` / `expired` / `unavailable` status badges + exit code,
    and sync updates across tabs via `user-alert-update` SSE +
    `BroadcastChannel`.
  - Add a dedicated `UserAlertController.reopenSilent(alert)` entrypoint that
    renders the `d-ualert` card directly, completely bypassing `receiveAlert`,
    `electAndDeliver`, `PLAYED_TTL_MS` (`user-alert.ts:115-118,391-423`),
    `commitAndPlay`, WebAudio chime, and OS Notification API regardless of
    alert age.
  - Isolate silently reopened history card instances from live-banner
    `user-alert-dismiss` teardown (track reopened history cards separately from
    live `activeAlerts` or ignore remote `user-alert-dismiss` echoes for a
    locally-reopened history card instance so `POST /api/alerts/read` ->
    `sink.Dismiss` at `alert_history.go:268-273` -> `handleRemoteDismiss` at
    `user-alert.ts:851-864` does not tear down the reopened card).
- **Topbar Alarm History popover (`alert-history.ts` + `lib/alert-history-model.ts` + `dashboard-alert-history.css` + `dashboard-notifications.js`):**
  - Replace the full-row `<button class="ah-it">` navigation behavior with a
    valid non-nested interactive layout:
    - Clicking the row body marks the entry read and calls `reopenSilent` (via
      `dashboard-notifications.js` bridge) to open the full `d-ualert` card
      so the owner can read the full untruncated message and inspect/hold-to-run
      any bundled `command` using the single `d-ualert` UI.
    - On `.ah-li`, show only a compact command-status indicator chip when
      `command` is present (`pending` / `running` / `ran` / `failed` /
      `lost` / `expired`), never a full code snippet or hold button.
    - Add a compact bottom-right `Open ↗` (`열기 ↗`) sibling action button on
      each history row that marks read and navigates directly to the alert's
      session/topic, keeping the existing `.ah-cancel` button for `armed` rows
      intact.
- **11-locale i18n, frontend build & tests:**
  - Add all new i18n keys (command status chips, Play/hold tooltip,
    unavailable/expired reason, `Open ↗` button label) across all 11 files in
    `agents-plugin-tool/internal/wsi18n/tables/*.json`.
  - Run `npm run verify` and `node build.mjs` in `agents-plugin-tool/frontend/`.
  - Add/update TypeScript unit tests (`user-alert-render.test.ts`,
    `alert-history-model.test.ts`) and Playwright browser E2E tests verifying
    inline command preview, 1s `WsHoldConfirm` execution, banner retention while
    running, >10s `running` + `exec_id` SSE completion update, cross-tab status
    sync, unread live alert within 30m TTL row click -> marks read -> server
    `user-alert-dismiss` -> reopened `d-ualert` stays open and ready for
    hold-to-run without chime/OS notification, `Open ↗` direct jump, and
    `OpenGen`/closed lead unavailability.
- **Shipped lead guidance (`shipped-surface-boundary.md` compliant):**
  - Update `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`
    (`### User alerts and alarms`) to document when a hosted lead should
    bundle a one-shot `command` on `call_user` vs. `register_user_command`
    (reusable worktree command card), with zero repo-specific leaks, and
    update affected `harness-wording` golden tests.

### Result (f20ef48) - 2026-12-08

- Added the inline command/working-directory preview, optional description,
  local-viewer-only 1s `WsHoldConfirm` Play action, live status/exec-id/exit/error
  display, and SSE/BroadcastChannel synchronization. Running does not dismiss
  the card. Missing hold controls fail closed.
- History row bodies now silently reopen full cards through `reopenSilent`,
  isolated from live read/dismiss echoes and delivery TTL/audio/OS notification
  paths. Compact history rows show status chips; sibling `Open` actions retain
  direct session/topic navigation and armed cancel actions without nested buttons.
- Added all strings to 11 locales, downstream-neutral one-shot versus reusable
  command guidance to the canonical manual, refreshed its manifest/harness
  goldens, and regenerated MCP artifacts. No generated `.mjs` changes were
  committed. Removed the temporary retry plan and Execution Checkpoint notes.
- Fixed the lite review's Important cross-tab ordering finding in `f20ef48`.
  The controller rejects older authoritative revisions across SSE, tab echoes,
  POST responses, history reopening, and live replay; its bounded command cache
  retains state before a card opens. A newer running-to-pending refusal rollback
  remains valid. The deterministic two-tab test queues old running broadcasts
  until both tabs have already processed terminal SSE, then proves terminal
  status and exit code survive delivery.
- Verification on w5090 (full logs inspected):
  - Final `node build.mjs`: PASS, 45 bundles. Final `npm run verify`: PASS,
    2741 tests, 0 FAIL / 0 SKIP, including both strict TypeScript configurations
    and the delayed cross-tab regression test.
  - Final race run listed in Phase 1 includes Chromium `TestAlertHistoryBrowser`:
    PASS, 0 SKIP. Covers inline preview, click refusal/1s keyboard hold, running
    retention/exec id, two-tab completion, silent unread-live history reopening
    through read/dismiss echoes, direct Open, older-than-30m command availability,
    and reopened-generation/closed-lead unavailability.
  - `go test -v ./internal/wsi18n -count=1`: PASS, 0 FAIL / 0 SKIP;
    all 11 locale tables match keys and placeholders, with no unused keys.
  - Focused wsflow mirror tests (`test_skill_dispatch_contracts`,
    `test_wsflow_skill_bundle`, and
    `test_shipped_surfaces_downstream_neutral.ShippedSurfacesDownstreamNeutralTest.test_text_trees_downstream_neutral`):
    PASS, 29 tests, 0 SKIP. The sync-only checkout used a disposable Git index
    of the exact 12270 local tracked paths for the guard; all helper metadata
    and temporary files were removed.
  - `go generate ./internal/mcp`, manifest regeneration via
    `WSRSRC_REGEN=1 go test -v ./internal/wsrsrc -run TestGenerateRealManifest -count=1`,
    harness-wording regeneration, and `generate-package-assets.py --check` ran
    on w5090; generated freshness, harness and schema parity subsequently PASS.
- Broader mirror checks exposed an existing guard false positive on the
  functional `filepath.Join(path, "agents-plugin-tool")` literal in unchanged
  `dev_swap.go:38`, plus environment/platform-only checks. The parent explicitly
  directed leaving that unrelated file untouched. Broader Go limitations are
  recorded in Phase 1; all ticket-specific targeted browser/Go gates have zero skips.
- Review artifact:
  `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@6c551ccf/review-paths/e57048fa-01-findings.md`.
  One Important fixed, no Critical; no re-review per lite policy.
- Commits: shared implementation/contracts above, plus
  `faee8f961d75006fd2f159a01c86803eee2fbede` (explicit translation references,
  generation/closed-lead browser coverage and retry cleanup) and
  `f20ef48145b5ba811ad9908b1451ccb9812bbe17` (revision ordering fix).
- Omitted: visual reference comparison (none linked), exhaustive linguistic
  review of translations, and unrelated suite repairs as directed by the parent.

## Verification

- **Go backend & i18n (on `w5090` per project notes, from `agents-plugin-tool/`):**
  - `go test ./internal/mcp ./internal/wsalerthistory ./internal/wsdashboard ./internal/wsi18n ./cmd/ws-mcp -count=1`
  - `go test -race ./internal/wsalerthistory ./internal/wsdashboard -run 'Test.*Alert|Test.*CallUser' -count=1`
- **Frontend TypeScript & bundle (from `agents-plugin-tool/frontend/`):**
  - `npm run verify` (`tsc` on `tsconfig.json` and `tsconfig.test.json` + `node:test` unit suites)
  - `node build.mjs` (or `node build.mjs --check` in CI)
- **Browser E2E & shipped-surface checks:**
  - Playwright browser tests covering live banner inline preview + 1s `WsHoldConfirm`, >10s `running` + `exec_id` SSE completion, cross-tab status sync, Alarm History row click -> silent `d-ualert` reopen (even on unread live alert within 30m TTL with `user-alert-dismiss`), `Open ↗` direct jump, and `OpenGen`/closed-lead unavailability.
  - `ws/tickets.verify` and `harness-wording` / `wsflow` mirror tests pass with zero repo-specific leaks.


## Resolution (2026-12-08)

Completed Phases 1 and 2, targeted w5090 verification and independent lite review; fixed the cross-tab revision ordering finding. Broader unrelated verification failures are recorded in the phase Results.
