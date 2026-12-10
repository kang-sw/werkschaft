---
title: call_user.command 실행 완료 시 1턴 깨우기 넛지 및 압축 윈도우별 원본 본문 포함
related:
  261208-feat-call-user-oneshot-command-action: builds on
  261116-feat-orchestration-profile-foundation: overlaps (its Phase 2 splits lead-workflow-manual.md; whichever lands second rebases the User alerts edit)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8380713a7f5a61b6
sage-review-completeness-reviewed: 8380713a7f5a61b6
completed: 2026-12-10
---

# Wake Lead with One-Turn Nudge on `call_user.command` Execution

## Background

Ticket `261208-feat-call-user-oneshot-command-action` (decision `(2887)=a`) wired one-shot `session.call_user(command: ...)` actions through the exact same composer execution and receipt path as standing `session.register_user_command` cards (`internal/wsdashboard/composer_exec.go`, `internal/wsdashboard/user_alert_command.go`). Because standing user-command cards intentionally never wake an idle lead on short runs (`≤10s`, `ComposerWindow`), a `call_user.command` finishing within 10 seconds hands a passive `<ws-user-exec>` receipt via `Runner.PassiveHand` (`internal/wsagent/composer_exec.go:113-135`, `internal/wsagent/passive_input.go:1-5`) and leaves the lead asleep until some unrelated turn arrives. Conversely, a `>10s` run converts to an async exec job whose completion already wakes the lead via `Runner.AdmitCompletion` (`internal/wsagent/exec_seams.go:358-445`), but without identifying that the command was triggered from a `call_user` alert or restoring the original alert request body if the lead has compacted in the meantime.

When the user clicks Run on a command explicitly requested by the lead via `session.call_user`, the lead needs a single completion-time wake nudge so it can act on the outcome promptly:
- Inside the same compaction window as the original `call_user` dispatch: a concise one-turn wake nudge naming the executed `call_user` command and carrying the result.
- Outside the compaction window (compacted, parked/rehydrated, or daemon restarted between the `call_user` dispatch and the user's Run click): the same nudge plus the original `call_user` request body (`title` and `message`, bounded) so the lead recovers why it asked for the command.

Standing `session.register_user_command` cards must retain their existing no-wake passive receipt behavior.

## Decisions

- **(3417)=a Single completion-time wake per `call_user.command` execution:**
  - Runs finishing within `ComposerWindow` (`≤10s`): wake the lead **once** upon completion with the `call_user` command nudge and execution result (exit status, command, output/output path), instead of relying solely on a passive `<ws-user-exec>` receipt.
  - Runs exceeding `ComposerWindow` (`>10s`, converted to an async exec job): stay silent at click/conversion (keep `OnConvert`'s passive async receipt) and wake the lead **once** upon job completion by enriching the existing `<ws:exec>` completion notice with the `call_user` nudge framing (and original request body when outside the compaction window).
  - Launch refusal, expired command (`OpenGen`/worktree mismatch), and a `≤10s` run lost to a daemon restart remain history-only with no `call_user` wake. A converted (`>10s`) run whose hosted job survives a mid-run daemon restart is governed by `(3420)`: its history row is `lost` and the lead gets the job's ordinary un-enriched completion notice.
  - Supersedes the `≤10s` passive-only clause of `261208-feat-call-user-oneshot-command-action` `(2887)=a` for `call_user.command` runs only; its standing-card behavior and its "no `execjob` changes" scope stand.
  - *Rejected:* waking at click/conversion time in addition to `>10s` completion (burns 2 turns on long runs and wakes blind before short runs finish); waking only on `≤10s` without enriching `>10s` completion notices with out-of-window original request context.
- **(3418)=a Wake idle and parked open leads (respecting `OpenGen`):**
  - Both idle resident leads and auto-parked (rehydratable) open leads with matching `OpenGen` wake automatically when a `call_user.command` completes, matching existing `Runner.AdmitCompletion` semantics (`internal/wsagent/exec_seams.go:358-445`).
  - Closed or reopened leads (`OpenGen` mismatch) remain suppressed/rejected.
  - Because `Runner.CompactionCount(replyID)` returns `(0, false)` for non-resident/parked leads (`internal/wsagent/runner_state.go:292-301`), parked leads fail open as outside the compaction window and include the original `call_user` request body.
  - *Rejected:* waking only RAM-resident leads (breaks the primary Alarm History / post-idle-away workflow).
- **(3419)=ok Scope, durable compaction-window tracking, compatibility tier, and lockstep docs:**
  - **Strict scope discriminator:** gate all wake/enrichment behavior on `sub.alertID != ""` (`internal/wsdashboard/user_alert_command.go:144`) and `alert_history.cmd_exec_id` lookups (which are populated only for `call_user.command` entries). Standing `session.register_user_command` cards and ordinary `exec.*` jobs are unaffected.
  - **Durable compaction-window snapshot (fail-open):** at `prepareAlertCommand` (`internal/wsdashboard/user_alert_command.go:24-64`), capture the daemon-instance epoch (reusing `composerExec`'s existing 12-byte random hex epoch at `internal/wsdashboard/composer_exec.go:193-214`) and `Runner.CompactionCount(replyID)` (storing a sentinel such as `-1` or explicit validity when `!ok`) and persist them on the `wsalerthistory.Entry` row via idempotent `ensureExtensions` (`internal/wsalerthistory/command.go:68-99`).
  - **Window comparison rule (evaluated at delivery time):** treat the lead as **inside the same compaction window** iff `stored_compaction_valid && current_ok && current_daemon_epoch == stored_daemon_epoch && current_compaction_count == stored_compaction_count`. Any mismatch (compaction count changed in either direction, daemon restarted with a new epoch between dispatch and the Run click, lead parked/non-resident, or unavailable stored count) fails open and includes the bounded original `call_user` request body (`title` and `message`, truncated with `composerCut`-style bounds).
  - **No duplicate receipt echo & non-user framing:**
    - Deliver `≤10s` wakes through `Runner.AdmitCompletion` using a trusted daemon-minted `exec:` EventID (e.g., `exec:<execID>:alert-exit`) so both `≤10s` and `>10s` `call_user.command` completions render consistently as `<ws:exec>` (`internal/wsinbox/exec.go:13-29,58-70`) with `background_exit` ring classification (`internal/wsagent/exec_notice.go:42-51`) rather than masquerading as `<ws:user>` input.
    - For `≤10s` alert commands, avoid emitting both a wake nudge and a redundant `<ws-user-exec>` passive receipt on the same turn (suppress `PassiveHand` when `AdmitCompletion` accepts/delivers the wake; `CompletionDeferred` is retried per `(3422)`, while `CompletionSuppressed` respects the closed/reopened `OpenGen` fence).
    - For `>10s` converted alert commands, enrich the completion notice daemon-side in `execSessions.Notify` (`cmd/ws-mcp/exec_hosted.go:141,171-185`) by looking up the exec job ID against the RAM-cached `alert_history` snapshot (`internal/wsalerthistory/store.go:62-66,75-85`) — zero changes to `internal/execjob` or `HostedJobRow` and zero extra SQLite reads on the hot path.
  - **Compatibility tier: T0 wire / T1 display-degraded store (patch-safe):**
    - *Wire JSON:* **T0 transparent** — compaction epoch and count remain daemon-side; no new MCP or `/internal/user-alert` wire fields are required, and existing `/internal/user-alert` decoding (`internal/wsdashboard/daemon_http.go:213-217`) ignores unknown keys regardless.
    - *SQLite `alert_history`:* **T1 display-degraded** — new defaulted columns added via idempotent `ensureExtensions` (`internal/wsalerthistory/command.go:68-99`), keeping `schemaVersion = 1` (`internal/wsalerthistory/store.go:87-106`), identical to the graded pattern in `261208-feat-call-user-oneshot-command-action`. An older binary reading the DB selects explicit columns and updates only its own fields, preserving the added columns on retained rows (`agents-plugin-tool/internal/wsalerthistory/store.go#L137-L155`, `agents-plugin-tool/internal/wsalerthistory/store.go#L350-L390`, `agents-plugin-tool/internal/wsalerthistory/command.go#L243-L250`); reopening on the new binary can read the preserved columns (rows written by an older binary have default sentinel values and fail open to include the original request body).
  - **Lockstep shipped text updates:** update `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (section "User alerts and alarms", line 129) and `agents-plugin-tool/internal/mcp/toolsot/13_session.d.ts` (lines 22-23, plus regenerated `internal/mcp/tools_generated.go`) to state the new completion-time wake behavior accurately while keeping standing `register_user_command` documentation unchanged.
- **(3420)=a A converted run spanning a mid-run daemon restart wakes un-enriched:** `cmd_exec_id` stays RAM-only until completion (keeping commit `6eaf7bf88`'s one-claim/one-completion write budget, `internal/wsalerthistory/command.go:169-172`). After a restart the row's running claim is `lost`, `execSessions.Notify` finds no `cmd_exec_id` row, and the surviving hosted job (`internal/execjob/hosted_test.go:745`) wakes the lead once with its ordinary `[ws exec]` notice, with no `call_user` framing and no original `title`/`message`. The epoch comparison still covers a restart between dispatch and the Run click.
  - *Rejected:* persisting `cmd_exec_id` at conversion - supersedes `6eaf7bf88`'s write budget and restart rule and adds a restart-reconciliation path for a narrow window.
- **(3421) Publish the alert↔exec mapping at conversion, before a notice can be owed (technical):** the `cmd/ws-mcp` composer adapter publishes `cmd_exec_id` (`wsalerthistory.Store.UpdateCommandExec`, RAM-only) from inside `launch.OnConvert`, before its `PassiveHand` receipt, through an optional alert-conversion hook carried on `wsdashboard.ComposerLaunch` (e.g., an `OnConvert func(execID string) error` set by `composerRun` only when `sub.alertID != ""`). `OnConvert` runs before the hosted job can owe its completion notice (`cmd/ws-mcp/composer_exec.go:80-88`), so `execSessions.Notify` always finds the row; `composerRun`'s later `alertCommandJob` call becomes an idempotent same-id no-op (`internal/wsalerthistory/command.go:189-191`). Hook errors (e.g., `ErrCommandConflict`) are logged and never refuse the conversion receipt; `OnConvert` returns an error only for a `PassiveHand` refusal, per execjob's contract that it errs only when nothing reached the owner (`internal/execjob/hosted.go:1059-1063`). A history publication that preceded a refused receipt is harmless: the ordinary notice is then the single delivery and is still enriched.
  - *Rejected:* keeping publication in `composerRun` after `svc.Launch` returns (`internal/wsdashboard/composer_exec.go:787-790`) - a job ending just after conversion reaches `Notify` first, and `AcceptedEvents` dedupe makes the un-enriched notice final; a sub-level map in the adapter - duplicates `alert_history` state.
- **(3422) Retry deferred `≤10s` wakes from the composer settle loop (technical):** on `CompletionDeferred`, re-attempt `AdmitCompletion` with the same `exec:<execID>:alert-exit` EventID on later `composerSettle`/`composerLoop` passes until `Accepted`, `Duplicate`, or `Suppressed`, or until the composer sub is trimmed; after trim the result stays recorded in alert history only (no regression: today's `PassiveHand` loses it in the same state).
  - *Rejected:* falling back to `PassiveHand` - it calls the same `r.open(id)` that fails in the deferred state (`internal/wsagent/exec_seams.go:372-379`, `internal/wsagent/composer_exec.go:117-121`), so the fallback can never deliver.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation Conventions (read before editing matching paths):**
  - `agents-plugin-wsflow/`, `agents-plugin-tool/` → `ai-docs/manuals/shipped-surface-boundary.md` (all shipped prompt/tool/nudge strings must stay strictly downstream-neutral; no repo-specific terms or assumptions).
  - `agents-plugin-wsflow/rsrc/` → `ai-docs/manuals/skill-authoring.md`
  - `agents-plugin-wsflow/` → `ai-docs/manuals/wsflow-mirroring.md`
  - `agents-plugin-tool/internal/mcp/` → `ai-docs/manuals/ws-mcp.md`
  - `agents-plugin-tool/internal/` → `ai-docs/manuals/release-compatibility.md`
  - `agents-plugin-tool/` → `ai-docs/manuals/performance.md` (hot interactive paths must avoid redundant SQLite/file I/O: use the in-memory `wsalerthistory` snapshot for `cmd_exec_id` lookup in `execSessions.Notify`, and write only delta column updates).
  - `agents-plugin-tool/` → `ai-docs/manuals/testing.md` (event-driven synchronization, no wall-clock sleeps).
- **No changes to `internal/execjob` durable job rows (`HostedJobRow`) or `HostedSessions` interface** — alert-command enrichment belongs in the daemon-side adapter (`cmd/ws-mcp/exec_hosted.go` / `internal/wsdashboard`), leaving `execjob` agnostic of `call_user` alerts.
- **No wake on standing cards or ordinary `exec.*` jobs:** `register_user_command` runs (`sub.alertID == ""`) must keep passive `<ws-user-exec>` delivery for `≤10s` runs; ordinary `exec.*` jobs must keep unmodified `[ws exec]` completion notices.
- **No fake `<ws:user>` attribution:** the wake nudge must not enter the ring as user-typed text (`KindUser` / `<ws:user>`).
- **Zero frontend edits expected:** Run click already routes through `POST /api/alerts/<id>/run` (`internal/wsdashboard/user_alert_command.go:88-147`) for both live banners and Alarm History cards.

## Prior Art

- `261208-feat-call-user-oneshot-command-action`: established `alert_history` `ensureExtensions` T1 schema extension (`internal/wsalerthistory/command.go:68-99`), `prepareAlertCommand`/`handleAlertRun` (`internal/wsdashboard/user_alert_command.go:24-239`), and `UpdateCommandExec` (`cmd_exec_id` mapping).
- `internal/wsdashboard/composer_exec.go:156-165,193-214`: existing per-daemon-instance 12-byte random hex `epoch`.
- `internal/mcp/lead_delegation_gate.go:17-19,47-81`: either-direction compaction-counter comparison in disposable daemon RAM; daemon restart clears this gate rather than comparing a persisted counter (`agents-plugin-tool/internal/mcp/lead_delegation_gate.go#L17-L32`, `agents-plugin-tool/internal/mcp/lead_delegation_gate.go#L47-L81`).
- `internal/wsagent/exec_seams.go:358-445`: `Runner.AdmitCompletion` providing `OpenGen` fencing, parked rehydration, idle wake / running steer, and `Record.AcceptedEvents` once-only dedupe.

## Prior Decisions

- 261208-feat-call-user-oneshot-command-action (2026-12-08, Decisions): "Bundled `command` on `ws/session.call_user` is admitted only for authenticated open hosted leads" — bearing: constrains
- 6eaf7bf88 (2026-12-08, commit): "Publish async exec-id conversion from RAM to retain one WAL claim and one completion write." — bearing: constrains
- 261208-feat-call-user-oneshot-command-action (2026-12-08, Decisions): `(2887)=a` `≤10s` `call_user.command` runs hand a passive receipt and do not auto-wake an idle lead — bearing: superseded by (3417) for `call_user.command` only

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsalerthistory/{store,command}.go, internal/wsdashboard/{user_alert_command,composer_exec}.go, cmd/ws-mcp/{exec_hosted,composer_exec}.go, internal/mcp/toolsot/13_session.d.ts; agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md |
| scope.surface | cross-module | Alert history, dashboard composer, runner completion admission, hosted exec adapter, and shipped tool descriptions |
| scope.new_public_symbol | yes | Exported wsalerthistory.Entry.DispatchedDaemonEpoch / DispatchedCompactionCount and Store lookup helper are planned |
| scope.new_type_contract | yes | Defaulted alert_history columns and optional compaction reader adapter are planned; HostedSessions contract remains unchanged |
| scope.test_surface | existing | agents-plugin-tool/internal/wsalerthistory/command_test.go; internal/wsdashboard/user_alert_command_test.go, composer_exec_test.go; cmd/ws-mcp/exec_hosted_test.go, composer_exec_test.go |
| complexity.reuse_points | confirmed | Read ensureExtensions, Store.Snapshot, Runner.CompactionCount, Runner.AdmitCompletion, composerFinalize, and execSessions.Notify |
| complexity.side_effect_risk | high | Completion admission can rehydrate parked leads and start turns; history writes and completion races cross module boundaries |
| risk.correctness | high | Exactly one completion wake must survive conversion races, OpenGen fences, duplicate admission, and unavailable compaction state |
| risk.fit | moderate | Existing completion and RAM snapshot seams fit; new optional readers and daemon adapter wiring must preserve standing-card behavior |
| risk.test | high | Verification spans short/converted completion, parked/closed leads, deferred admission, restart defaults, and shipped generated catalogs |
| risk.security_or_contract | high | Trusted exec EventID attribution, generation fencing, additive SQLite compatibility, and shipped completion semantics must remain consistent |

## Phases

### Phase 1: Durable Compaction Snapshot, Completion-Time Wake Nudge, and Shipped Text Lockstep

#### 1. Durable compaction snapshot in `wsalerthistory` & `wsdashboard`
- Extend `wsalerthistory.Entry` (`internal/wsalerthistory/store.go:41-61`) and `alert_history` (`internal/wsalerthistory/command.go:68-99`) via idempotent `ensureExtensions` (keeping `schemaVersion = 1`) with defaulted columns for:
  - `dispatched_daemon_epoch` (TEXT DEFAULT `''`)
  - `dispatched_compaction_count` (INTEGER DEFAULT `-1`, where `< 0` means unavailable/legacy and always fails open)
- Expose an in-memory lookup helper on `wsalerthistory.Store` (reading the RAM snapshot, no extra SQLite query) to find an entry by `cmd_exec_id` (returning `(Entry, bool)`).
- In `wsdashboard.prepareAlertCommand` (`internal/wsdashboard/user_alert_command.go:24-64`) and `recordDispatchedAlert` (`internal/wsdashboard/alert_history.go:84-115`):
  - Stamp `DispatchedDaemonEpoch` from the daemon's `composerExec` epoch (`internal/wsdashboard/composer_exec.go:193-214`).
  - Query `Runner.CompactionCount(a.ReplyID)` via an optional reader wired onto the daemon/runner adapter; store the integer count when `ok == true`, else `-1`.

#### 2. Formatting the `call_user.command` nudge (inside vs outside compaction window)
- Add a shared daemon-side helper (e.g., in `internal/wsdashboard/user_alert_command.go`) that evaluates whether the lead is still in the same compaction window:
  - `sameWindow = entry.DispatchedCompactionCount >= 0 && entry.DispatchedDaemonEpoch != "" && currentOK && currentEpoch == entry.DispatchedDaemonEpoch && currentCount == entry.DispatchedCompactionCount`.
- Format a concise, downstream-neutral nudge header/context block:
  - Always states that the user executed the `call_user` command (including the command label/line, bounded with `composerCut`).
  - When `!sameWindow` (fail-open: compacted, parked/non-resident, daemon restarted, or legacy row), appends the original `call_user` request `title` and `message` (trimmed and bounded with `composerCut`-style limits).
- Keep the text strictly factual and downstream-neutral (`shipped-surface-boundary.md`), clearly stating it is a daemon notification of the user executing the alert command.

#### 3. Single completion-time wake for `≤10s` and `>10s` `call_user.command` runs
- **`≤10s` runs (`internal/wsdashboard/composer_exec.go`, `cmd/ws-mcp/composer_exec.go`):**
  - When `sub.alertID != ""` and the run finishes within `ComposerWindow`, build the combined `call_user` nudge + execution result (exit status, command, output or saved output path) and admit it through the runner's `AdmitCompletion` seam using a trusted daemon-minted `exec:` EventID (e.g., `exec:<execID>:alert-exit`) and the alert's `OpenGen`.
  - When wake admission succeeds (or is already accepted/deduped), skip `PassiveHand` so the lead does not receive a duplicate `<ws-user-exec>` echo on the same turn.
  - Handle `CompletionDeferred` by retrying from the composer settle loop per `(3422)` (no `PassiveHand` fallback), and honor `CompletionSuppressed` (closed/reopened `OpenGen` mismatch -> no wake, no hand).
  - Standing user-command cards (`sub.alertID == ""`) remain completely unchanged (`hand = true`, `PassiveHand` only, never waking).
- **`>10s` converted runs (`cmd/ws-mcp/exec_hosted.go`):**
  - Keep `OnConvert` passive async receipt unchanged (no wake at click/conversion).
  - Publish the alert↔exec mapping from inside `OnConvert`, before the receipt, per `(3421)` (add the optional hook to `wsdashboard.ComposerLaunch`; no `execjob` changes).
  - In `execSessions.Notify` (`cmd/ws-mcp/exec_hosted.go:171-185`), extract the exec job ID from `exec:<id>:exit` / `exec:<id>:stopped-by-user` and query the `wsalerthistory` RAM snapshot by `cmd_exec_id`.
  - If matched, evaluate the compaction window against the entry's `(DispatchedDaemonEpoch, DispatchedCompactionCount)` and prepend/attach the `call_user` nudge framing (plus bounded original `title`/`message` when `!sameWindow`) to the notice text before passing to `Runner.AdmitCompletion`.
  - Ordinary `exec.*` jobs and standing cards have no `cmd_exec_id` row in `alert_history` and pass through unmodified.

#### 4. Shipped prompt and tool-catalog lockstep
- Update `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (line 129, under "User alerts and alarms"; if `261116-feat-orchestration-profile-foundation` Phase 2 has split the manual first, edit whichever file now holds that section) to reflect that running a `call_user.command` wakes the lead once on completion with the command result (and, when available, the original alert request body if the lead has compacted or the daemon restarted before the user ran the command), while standing `register_user_command` cards remain next-turn passive receipts.
- Update `agents-plugin-tool/internal/mcp/toolsot/13_session.d.ts` (lines 22-23) and regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` via `go generate` so the `session.call_user` tool schema matches.

#### 5. Verification
- Unit & integration tests (run on `w5090` via `ws/exec.locked`, never local `go test` on V3):
  - `internal/wsalerthistory`: `ensureExtensions` idempotency on legacy schema v1 DBs (default `dispatched_daemon_epoch=""`, `dispatched_compaction_count=-1`), persistence round-trip, and RAM-snapshot lookup by `cmd_exec_id`.
  - `internal/wsdashboard/user_alert_command_test.go` & `composer_exec_test.go`:
    - `≤10s` `call_user.command` inside same compaction window → single wake via `AdmitCompletion` with `exec:` EventID, concise nudge + result, NO duplicate `PassiveHand` `<ws-user-exec>` echo.
    - `≤10s` `call_user.command` outside compaction window (compaction count incremented, compaction count reset / daemon epoch changed, or lead parked `(0, false)`) → single wake including bounded original `title` + `message`.
    - `≤10s` `call_user.command` on parked open lead → rehydrates and wakes with original body; on closed/reopened `OpenGen` mismatch → suppressed, no wake.
    - Standing `register_user_command` (`≤10s`) → still uses `PassiveHand` only, zero wake calls.
    - Launch refusal / expired alert / restart-lost → history-only, zero wake calls.
  - `cmd/ws-mcp` (`exec_hosted` / `composer_exec` tests):
    - `>10s` converted `call_user.command` → no wake at conversion; single wake at completion with `<ws:exec>` enriched by `call_user` nudge (concise inside window, original `title`+`message` outside window).
    - Ordinary `exec.*` job completion → notice text untouched.
    - Mid-run daemon restart of a converted `call_user.command` (`(3420)`): the row is `lost`, and the surviving job's completion is admitted once with the ordinary un-enriched notice (no `call_user` framing).
    - Conversion race: a converted `call_user.command` job that ends immediately after conversion still gets the enriched notice (mapping published from `OnConvert` before `Notify`, per `(3421)`).
  - `≤10s` deferred admission: a `CompletionDeferred` outcome is retried from the settle loop and delivers exactly one wake once the record opens; suppressed after a close; no `PassiveHand` fallback call.
  - Shipped surface & tool-catalog verification: `go vet` (Linux + `GOOS=windows`), `internal/mcp` schema/catalog/golden tests, and `agents-plugin-wsflow` packaging/mirror checks.

### Result (95b1fdb961) - 2026-12-10

Landed on `impl/develop/anew-malt-name` (`cc5fd0e348..95b1fdb961`):

- **Durable snapshot:** `wsalerthistory` adds T1 columns `dispatched_daemon_epoch` (TEXT, default `''`) and `dispatched_compaction_count` (INTEGER, default `-1`) through `ensureExtensions`. `schemaVersion` stays 1 and the wire is unchanged (`json:"-"`). `Record` stores an empty epoch as count `-1`. `Lookup(alertID)` and `CommandByExec(execID)` read the RAM snapshot only.
- **Stamping and window:** `prepareAlertCommand` stamps only command alerts, with the composer daemon epoch and the lead's `CompactionCount` from the optional `ComposerCompactionReader`. The count is `-1` when unavailable. Command-less alerts keep zero values, matching `OpenGen` and `WorktreeRoot`. `alertSameWindow` evaluates at delivery and fails open.
- **Nudge text:** `alertCommandNudge` writes a downstream-neutral header. Outside the window it repeats the original title (cut to 512 B) and message (cut to 4096 B). `AlertExecNotice(replyID, execID, text)` checks the owner.
- **Runs of 10s or less:** `composerFinalize` admits one wake through the optional `ComposerWaker`, using `exec:<execID>:alert-exit` and the alert's `OpenGen`, and skips `PassiveHand`.
  - Deferred or failed admissions are owed. Only `composerSettle` retries them, outside `sub.mu`.
  - Suppressed and Duplicate outcomes settle without a hand.
  - Standing cards (`alertID == ""`) are unchanged.
- **Runs over 10s:** the new `ComposerLaunch.OnConvert` hook publishes `cmd_exec_id` in RAM before `PassiveHand`. It skips republishing when the conversion is already published.
  - `execSessions.Notify` enriches `exec:<id>:exit` and `exec:<id>:stopped-by-user` notices through `hostedExecLink.notice = daemon.AlertExecNotice`.
  - Ordinary exec jobs and restart-lost rows pass through untouched (3420).
  - `internal/execjob` has zero changes.
- **`cmd/ws-mcp` adapter:** `composerExec.CompactionCount`, and `composerExec.Wake` mapped onto `Runner.AdmitCompletion` (an error is treated as owed).
- **Shipped text:** updated the lead-workflow-manual sentence under "User alerts and alarms" and the `13_session.d.ts` `command` description. Regenerated `tools_generated.go`, the harness-wording, tool and return-shape goldens, and the wsflow manifest hash. The tool catalog is 29,929 B before and after (budget delta 0).

Verification ran locally on the Mac with `WS_*` and `WERKSCHAFT_*` stripped. `w5090` was not used, per the lead's handoff.

- `go build ./...` passes. `go vet` passes natively and with `GOOS=windows`, 0 warnings.
- `go test ./internal/wsalerthistory` passes (15).
- `go test -race ./internal/wsdashboard -run 'TestUserAlert|TestAlert|TestComposer'` passes: 71 top-level, 1 skip, no races.
- Full `go test ./internal/wsdashboard`: 3041 pass, 30 skip, 1 failure.
  - The failure is `TestDevLiveRigStudioErrors/generated/companion-rig-studio-author.mjs`. That file is gitignored frontend build output and is absent from this worktree. The change does not touch it.
  - The terminal reap/stop failures and the 10m timeout seen under load in an earlier full run pass in isolation and in this run.
- Full `go test ./cmd/ws-mcp` passes (1127 including subtests). The targeted `-race` run passes (66), and the targeted rerun after `95b1fdb961` passes (63).
- Full `go test ./internal/mcp ./cmd/ws-toolgen` passes, including `TestToolCatalogTiersAndBudget` and `TestDocReturnShapeBindings`, with 0 warnings. The generator drift check passes. wsflow tests pass (210, 3 skips).
- Reviews: `code-review-lite` and `code-review-performance:medium` are both clean.

Decisions:

- The optional interface seams (`ComposerWaker`, `ComposerCompactionReader`, `ComposerLaunch.OnConvert`) leave existing composer fakes and other services on the passive path.
- Command-less alerts keep zero-valued dispatch fields so their RAM and wire envelopes stay equal (`95b1fdb961`).
- `AlertExecNotice` loads the history store on each call, because hosted exec opens before alert history.
