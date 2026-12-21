---
title: 0.55→0.56 전환 1단계 직접 종료·죽은 레코드 정리·전수 I/O 제거·플로어/타임아웃 안전화
related:
  261221-bug-cutover-remote-lock-409-rescue-and-ack-durability: supersedes 2-stage remote-lock rescue modal and 12-guard snapshot dance via (6443)=a while preserving (6405)=a ack durability and (6406)=a diagnostics redaction
  261221-bug-win-nsis-close-running-app-hardening-and-logging: sibling Windows 0.56 installer hardening (merged)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 66afb4928e92c3fc
sage-review-completeness-reviewed: 66afb4928e92c3fc
completed: 2026-12-22
---

# 0.55 -> 0.56 Cutover: One-Step Direct Stop, Dead-Record Reconciliation, O(Active) SQLite Preflight, and Floor/Timeout Safety

## Background

Live incident counts, timings, dates, database sizes and process observations below are caller-reported; their raw live evidence is unavailable in this worktree. Source mechanisms are independently checkable at the cited paths.

Four sequential Windows 11 live cutover attempts from `0.55.13-dev` to `v0.56.0-canary.4` plus a full end-to-end audit of `origin/develop` (`59c58f3d9366`) and live Office PC state exposed four coupled structural failures across the Desktop + Go `0.55 -> 0.56` cutover pipeline:

1. **Desktop 2-stage remote-lock rescue & 12-guard silent abort (hit live at 18:37 KST):** Initial `POST /shutdown/all` disrupted active sessions and returned HTTP `409` on 10 dead Dec 13-14 remote lock records. After the owner explicitly confirmed the second rescue modal 18s later, `agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:479-563` (`resumeRemoteRescue`) silently collapsed one of 12 strict snapshot-equality guards (with zero per-branch diagnostic logging) into `failureCategory=request-not-sent` ("Nothing was stopped: the background could not be verified before the stop request was sent.").
2. **Go non-modal dead end on crash/force-stop leftover records (hit live at 19:10 KST):** After a clean force-stop of all `0.55.13-dev` processes (`alive=false`), `agents-plugin-tool/internal/wsdashboard/holder_cutover_records.go:163-169` aborted startup before floor advancement with `holder cutover preflight: records: unresolved cutover records remain: holder association ashyaviatorsandbagangelfish has an unresolved host process` because an active `libhbs` Codex child started 3 minutes earlier had a nonzero `HostPID` in `metadata.sqlite`. `ErrCutoverRecordsUnresolved` is a non-modal dead end (`runtime-manager.cjs:449-456`) that neither user consent nor `--cutover-stop-holders` can resolve. The same permanent fail-closed trap exists in `agents-plugin-tool/internal/execjob/hosted_preflight.go#L249-L280` for any stale `running` row in `exec-jobs.db`.
3. **Windows/V3 startup file I/O storm & live-mutation classification flip (measured live at 19:10 KST):** A single `holder_cutover_records.go` preflight executed **53,958 file I/O syscalls** (`lstat=27,317`, `stat=17,759`, `read_file=8,866`) in **65.35 seconds** on Windows/AhnLab V3 cold cache by scanning all ~4,230 `sessions/*/registration.json` files on disk **twice** (`:90`, `:120`), even though both `sessions.db` and `metadata.sqlite` (`session_index` + `agent_records`, `import_state=complete`, `session_index_seeded=1`) already exist since `0.55`. Worse, this census runs 2-3x per launch (`ensure.go:251` preliminary + `daemon_start.go:127/133` under `dashboard.lock` + failure census) across up to 3 Desktop attempts, `holderhub/preflight.go` executes 682 `lstat` calls over 343 stale 0-byte `.owner.lock`/`.start.lock` files, and running the preliminary census while `0.55` is still alive and writing flips `ErrCutoverHoldersActive` (modal) into `ErrCutoverRecordsUnresolved` (dead end) on any concurrent change.
4. **90s timeout self-kill & post-floor quarantine lockout (latent next trap in code):** Desktop launches `daemon-start --desktop-start --start-wait 90s` (`daemon-launch.cjs:91`) with `WS_MCP_DAEMON_START_SERVE=1`. Inside that single 90s post-handoff window, Go must complete `stopPriorMinorHolders` (up to 45s) + recheck census (65.35s measured) + floor bump + `BindSessions` + `wsmeta.Open` (334 MB SQLite) + `LoadForDashboard` + `startAgents`/`StartForPublication` + `writeEndpoint` + `/health`; exceeding 90s causes `agents-plugin-tool/cmd/ws-mcp/proxy.go#L667-L688` to call `os.Exit(1)`, killing the in-process daemon mid-boot. If that timeout or any generic error happens after `updateMinorFloor` (`daemon_start.go:139`, the intentional Row 63 T3 commit boundary), Desktop's generic failure branch (`agents-plugin-tool/desktop/electron/runtime-manager.cjs#L1214-L1239`) quarantines the `0.56` candidate and attempts an impossible rollback to `0.55` LKG (blocked by `daemon-minor-floor=0.56`), locking out the desktop app.

## Decisions

- **(6443)=a (Owner confirmed 2026-12-21):** Retire the 2-stage remote-lock rescue modal and its 12-guard snapshot-equality verification dance for explicit user `0.55 -> 0.56` cutover. Replace with a **1-step user-confirmed direct stop** that includes active `exec.locked` jobs: best-effort remote fence -> graceful stop -> verified prior-minor PID termination fallback if graceful stop fails or stalls, with transparent per-step logging (no silent error collapsing). Normal same-minor `0.56.x` reloads remain non-disruptive and unchanged.
  - **Rejected:** Patching or loosening individual branches inside `resumeRemoteRescue`'s 12-guard snapshot verification while keeping the 2-stage remote-lock rescue modal (whack-a-mole complexity after the user already gave explicit destructive stop consent).
  - **Supersedes:** The 2-stage rescue modal and `sameEvidence` / `locksViewMatchesPlan` snapshot-equality verification from `261221-bug-cutover-remote-lock-409-rescue-and-ack-durability` (`(6404)=a`, `(6427)=a`). Preserves `(6405)=a` (`remote_cleanup_state="acked"` durability + synchronous terminal wake) and `(6406)=a` (sanitized diagnostics & strict token redaction).
- **(6446)=a (Owner confirmed 2026-12-21):** Consolidate all four coupled `0.55 -> 0.56` cutover structural defects (Desktop 1-step direct stop, Go dead-record reconciliation, O(active) SQLite preflight eliminating the 53,958-I/O scan, and Row 63 recover-forward floor-quarantine + timeout coherence) into one unified structural overhaul ticket rather than iterating incrementally across separate tickets.
  - **Rejected:** Splitting Desktop 1-step simplification and Go preflight/I/O/floor-timeout safety into separate sequential tickets, or deferring ticket authoring.
- **(6447)=a (Owner reconfirmed 2026-12-21 after design review):** Under explicit cutover consent (`--cutover-stop-holders`) and verified zero live prior-minor daemon/holder processes, stage a read-only reconciliation plan -> atomically commit `daemon-minor-floor = 0.56` -> apply idempotent recover-forward reconciliation before `StartForPublication` / endpoint publication. A crash after the floor commit or during reconciliation must finish recovery idempotently on restart before publication. Preserve Row 63's preflight -> floor -> writable-store recovery ordering; no persistent reconciliation during preflight.
  - Only live prior-minor processes, unrecoverable DB corruption, unreadable future schemas, or missing user consent block the consented dead-record recovery path; (6451) defines recoverable record cases. Preserve history, rings, metadata and durable input; log reconciled records without secrets.
  - **Rejected:** Pre-floor writes that supersede Row 63; reconciling only holder bindings while permanently blocking on stale `exec-jobs.db` running rows.
  - **Supersedes:** The earlier (6447) wording that put persistent reconciliation before floor advancement. Retains the landed `261217-feat-adapter-shard-routing-core-holder-cutover` read-only preflight boundary.
- **(6448)=b with explicit pre-SQLite fallback (Owner reconfirmed 2026-12-21 after design review):** When `metadata.sqlite` exists with `import_state=complete`, enforce strict O(active) file I/O: query `agent_records` + `session_index` and call `ReadRegistrationFresh` only for active/candidate IDs. Retire the full `sessions/*/registration.json` orphan-registration rejection check, including when an orphan display registration has no `agent_records` counterpart. Seed/import flags do not make the display index authoritative for durable work; durable agent payloads come from SQLite.
  - Confirmed authority: `registration.json` contains display/liveness state, not `durable_turn`, `durable_steers`, mail or `turn_open`; wsagent startup reads `metaSnap.Records` from SQLite, Dashboard Index reconciles crash-left display registrations asynchronously after boot, and independent OS process/socket checks establish zero live prior-minor processes. Do not reinstate an orphan-display census as a preflight prerequisite.
  - Mandatory fallback: if `metadata.sqlite` is absent OR `import_state != complete`, use exactly one safe `sessions/*` disk scan so pre-SQLite sessions survive. Never double-scan. Skip preliminary disk census while a live predecessor runs (return `cutover_holders_active`), and remove redundant stale zero-byte holder lock namespace scans.
  - Verify >= 5,000 inactive historical sessions with strict O(active) registration file I/O on the complete-SQLite path, plus a pre-SQLite/incomplete-import single-pass preservation test.
  - **Rejected:** Option (a), retaining a full registration census on every cutover to hunt orphan display registrations; repeated double full-disk TOCTOU scans.
- **(6449)=a (Owner reconfirmed 2026-12-21 after design review):** Preserve Row 63 and (6447)'s ordering. Re-read `daemon-minor-floor` before Desktop's generic quarantine/rollback path. Protect the committed first-crossing candidate from quarantine and offer forward recovery/retry ONLY when no eligible LKG at or above the floor exists (for example, only a `0.55.x` LKG after the `0.56` floor commit). Never launch a below-floor LKG. Preserve ordinary quarantine and rollback whenever an eligible LKG >= floor exists, including `0.56.1 -> 0.56.0`.
  - Decouple cutover stop/reconciliation duration from post-handoff `--start-wait` readiness budgeting, and prevent in-process starter `os.Exit(1)` (`cmd/ws-mcp/proxy.go`, `WS_MCP_DAEMON_START_SERVE=1`) from killing a progressing post-floor daemon mid-boot.
  - **Rejected:** Blanket forward-only retry that suppresses eligible same-minor rollback; moving `updateMinorFloor` after writable startup/store opening or publication.
- **(6450)=ok (Owner acknowledged 2026-12-21):** Compatibility tier is **T3 within the existing `0.56.0` minor boundary** (per `ai-docs/manuals/release-compatibility.md` Row 63; no extra minor bump). Ticket `261221-bug-cutover-one-step-reconcile-io-and-floor-safety` was authored on `ticket/261221-bug-cutover-one-step-reconcile-io-and-floor-safety` off `origin/develop`; the Owner authorized its subsequent promotion to `ready/` via `ticket-handler` and dispatch via RTM to Home Mac Main Slot 2. Promotion and dispatch are authorized next steps, not completed execution.

- **(6451)=b (Owner confirmed 2026-12-21):** Recover dead-holder durable work and association inconsistencies after the floor commit through existing lifecycle recovery, without adding permanent fail-closed cases.
  - Durable `durable_turn`, `durable_steers`, `Queued`, `Mail`, `Reports`, and `UnansweredInputs`: never hand-zero/discard payloads or fabricate completion/Ack. Clear only dead prior-minor holder bindings (`HolderID`, `HostPID`, `HolderSeq`, matching `processGone` in `internal/wsagent/runner_events_process.go:120-159`) through/in coordination with startup recovery. Preserve the `checkReattach -> processGone -> processEnded -> kick -> resumeDurableTurn` lifecycle: `processEnded` does not issue `TurnFailed` for a retained `DurableTurn`; unconfirmed steers requeue via `requeueSteered`; durable input resumes through `internal/wsagent/durable_turn.go:243-302`. Do not clear identity early in a way that bypasses required lifecycle settlement/replay.
  - Ordinary open `turn_open` without `durable_turn`: use existing `processGone` / `interrupted()` settlement; clear dead binding, mark `TurnInterrupted`, send `ChildMail` to a surviving parent for a child, or orphan-close if the parent is closed. Never fabricate completion.
  - Missing stopped evidence (`!reg.stopped()`), stale `reg.HostPID`, `shared_holder_id` mismatch, or missing/conflicting association with zero live prior-minor processes: structured audit plus dead-binding reconciliation, marking `host_stopped` with a cutover audit reason or letting `processGone` rewrite; preserve all `agent_records` and conversation history. These cases must not dead-end cutover.
  - Stale `exec-jobs.db` `running` rows whose holders are dead: use `execjob`'s existing `HostedLost` + pending owner notice path (`internal/execjob/hosted.go`) after the floor commit.
  - **Rejected:** Option (a), expanding the fail-closed rejection list for recoverable dead-holder payloads/association inconsistencies; hand-zeroing durable input/steer journals/queued payloads or fabricating completion/Ack.
  - **Supersedes:** Preflight rejection of these recoverable record conditions in the narrow consented, zero-live-prior-minor cutover path; same-minor and unconsented startup behavior remains unchanged.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation conventions manuals (read before editing):**
  - `ai-docs/manuals/release-compatibility.md` (Row 63 T3 `0.56.0` boundary and preflight -> atomic floor write -> post-floor startup ordering invariant)
  - `ai-docs/manuals/performance.md` (bounded hot caches, O(active) startup paths, Windows/AhnLab V3 file I/O discipline)
  - `ai-docs/manuals/testing.md` (unified `wstestutil.Wait*` criteria, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`; no new `time.Sleep`, raw timers, or ad-hoc timeout loops)
  - `ai-docs/manuals/ws-mcp.md` and `ai-docs/manuals/shipped-surface-boundary.md`
- **Strict secret redaction:** Never read, display, or log `Info.Session` capability/cancel tokens, `endpoint.json` tokens, or localhost cookies in modals, `full-stop-diagnostics.cjs`, `shell.log`, or `dashboard.log`.
- **Non-disruptive same-minor reloads:** Normal `0.56.x` same-minor reloads and restarts must NOT stop active `exec.locked` jobs or hosted agent sessions, and must NOT run first-crossing cutover reconciliation.
- **Process verification safety:** Any fallback direct PID termination during 1-step cutover stop MUST verify that target PIDs belong to prior-minor (`< 0.56`) Werkschaft daemon/holder processes before termination (never kill unrelated processes or `0.56` processes).
- **Multiplexer defaults untouched:** Keep `agy.acp_multiplexer=false` and `codex.app_server_multiplexer=false`.
- **Legacy `0.55.x` interoperability:** Desktop must still cleanly stop already-shipped frozen `0.55.7` / `0.55.12` / `0.55.13-dev` binaries (which cannot be modified retroactively) during the `0.55 -> 0.56` upgrade.

## Prior Decisions

- 261221-bug-cutover-remote-lock-409-rescue-and-ack-durability (2026-12-21, commit): "Owner-confirmed (6404)=a, (6405)=a, (6406)=a, (6411)=ok, and (6427)=a" — bearing: constrains
- 35b3e4cc0263 (2026-12-21, commit): "Governing assignment: ticket 261221 Phase 1 R2, decision (6427)=a superseding (6407) (Owner-confirmed)." — bearing: constrains
- 261221-feat-056-cutover-modal-and-holder-stop (2026-12-21, commit): "T3 Rows 62-63 forward-only floor preserved" — bearing: constrains
- 261217-feat-adapter-shard-routing-core-holder-cutover (2026-12-18, commit): "Failed preflight, floor write, init, or publication never lowers the fence" — bearing: constrains
- 261127-bug-ws-cutover-floor-downgrade-startup-guard (2026-11-27, Decisions): "Irreversible store fencing (`!cutover-fenced`) is a **T3** surface" — bearing: constrains
- 6059c13890bf (2026-12-21, commit): "cold OpenRouter key histories must stay out of startup and RAM; keep wsmeta.Store.Load semantics 100% unchanged" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names Desktop electron/test files, internal/wsdashboard, holderhub, wsmeta, execjob, and cmd/ws-mcp/proxy.go. |
| scope.surface | cross-module | Desktop consent/launch crosses daemon startup, holder termination, SQLite records and minor-floor enforcement. |
| scope.new_public_symbol | unknown | No exported symbol name is specified in Phase 1; reconciliation helper visibility is unspecified. |
| scope.new_type_contract | yes | Confirmed consent-gated reconciliation changes persisted host_pid, turn_open and exec_jobs state semantics across startup modules. |
| scope.test_surface | existing | All nine named desktop/test/*.test.cjs files exist; existing Go cutover and wstestutil guards cover the named packages. New regression file placement is unspecified. |
| complexity.reuse_points | confirmed | resumeRemoteRescue, stopPriorMinorHolders, preflightHolderCutoverRecords, wsmeta.VisitHolderRecords and the updateFloor hook exist at the named sites. |
| complexity.side_effect_risk | high | Consented stop terminates prior-minor processes; read-only preflight precedes irreversible floor advancement and idempotent persisted recovery follows it. |
| risk.correctness | high | Process identity, live-write races, stale records and post-floor failures must preserve conversation history and recover-forward startup. |
| risk.fit | high | Four coupled workstreams must preserve Row 63 ordering, same-minor continuity and the explicitly retained durability/redaction contracts. |
| risk.test | high | Requires legacy binaries, Windows I/O scaling, process termination and post-floor timeout/failure scenarios. |
| risk.security_or_contract | high | Prior-minor PID verification, authenticated destructive requests, secret redaction and T3 floor enforcement are safety boundaries. |

## Phases

### Phase 1: Unified 0.55 -> 0.56 Cutover Simplification, O(Active) Preflight, and Recover-Forward Safety

Implement the unified Desktop + Go cutover overhaul atomically under confirmed (6443), (6446)-(6451), keeping the following workstreams and verification coherent.

1. **Workstream A — Desktop 1-step direct stop & obsolete 2-stage rescue retirement (`(6443)=a`):**
   - Affected files: `agents-plugin-tool/desktop/electron/{runtime-manager.cjs,daemon-endpoint.cjs,daemon-connect.cjs,daemon-launch.cjs,daemon-notice.cjs,main.cjs,preload.cjs,local-preload.cjs,remote-lock-rescue.cjs,full-stop-diagnostics.cjs}` and corresponding tests under `agents-plugin-tool/desktop/test/`.
   - Retire the 2-stage remote-lock rescue modal and `inspectRemoteRescue` / `resumeRemoteRescue` snapshot-equality verification and UI/IPC wiring for the prior-minor cutover path. Preserve ordinary Full Quit's separate rescue and incomplete-stop contract; shared helpers may remain where that flow still uses them.
   - Show one explicit confirmation that active `0.55.x` sessions and `exec.locked` jobs will stop for the `0.56` upgrade.
   - After confirmation, log each step without silent error collapsing: best-effort remote fence / graceful `POST /shutdown/all`, with `POST /shutdown` fallback for `409` / frozen legacy handlers -> bounded exit wait -> verified prior-minor daemon/holder PID termination if graceful stop fails/stalls -> launch `0.56` with `--cutover-stop-holders`. Verify process identity before termination; never target unrelated/current-minor PIDs.
   - Preserve `(6405)=a` durable `remote_cleanup_state="acked"` and synchronous terminal wake, and `(6406)=a` sanitized diagnostics.

2. **Workstream B — Read-only preflight and post-floor recovery (`(6447)=a`, `(6448)=b` with fallback, `(6451)=b`):**
   - Affected files: `agents-plugin-tool/internal/wsdashboard/{holder_cutover.go,holder_cutover_records.go,holder_cutover_start.go,holder_cutover_stop.go,ensure.go,daemon_start.go}`, `internal/holderhub/{preflight.go,cutover_stop.go}`, `internal/wsmeta/{holder_preflight.go,holder_preflight_sql.go}`, `internal/execjob/{hosted_preflight.go,hosted.go}`, and existing recovery seams in `internal/wsagent/` (all internal paths beneath `agents-plugin-tool/`).
   - While a live predecessor runs, skip preliminary disk census and return `cutover_holders_active` to request consent. Under `dashboard.lock`, independently verify zero live prior-minor processes/sockets and stage the reconciliation plan read-only.
   - When `metadata.sqlite` exists with `import_state=complete`, query `agent_records` + `session_index`, read fresh registrations only for active/candidate IDs, and enforce O(active) file I/O. Retire both repeated disk scans and the full orphan-registration-without-agent-record rejection check. Registration-only display leftovers are not durable-work authority; Dashboard Index reconciles them asynchronously after boot.
   - If SQLite is absent OR import is incomplete, perform exactly one safe `sessions/*` scan preserving pre-SQLite sessions. Remove redundant stale zero-byte `.owner.lock` / `.start.lock` namespace scans.
   - After atomic floor commitment, execute (6451)'s idempotent per-case recovery before publication: preserve durable turns, steer journals and all queued payloads; reconcile only dead bindings while invoking/preserving existing lifecycle settlement and replay; settle ordinary interrupted turns through `processGone` / `interrupted()`; audit and reconcile stale registration/association evidence; mark dead-holder running exec jobs `HostedLost` with pending owner notices. Never bypass lifecycle replay by prematurely dropping holder identity, hand-zero payloads, or fabricate completion/Ack.
   - Dead-holder durable work, missing stopped proof and association inconsistencies do not permanently block this consented recovery path. Its blocking conditions are live prior-minor processes, unrecoverable DB corruption, unreadable future schema, or missing consent. Keep same-minor and unconsented startup behavior unchanged.

3. **Workstream C — Row 63 recover-forward lifetime and rollback safety (`(6447)=a`, `(6449)=a`):**
   - Affected files: `agents-plugin-tool/desktop/electron/{runtime-manager.cjs,daemon-launch.cjs,daemon-connect.cjs,daemon-lifecycle.cjs}`, `agents-plugin-tool/cmd/ws-mcp/proxy.go`, `agents-plugin-tool/internal/wsdashboard/{ensure.go,daemon_start.go,minor_floor.go,holder_cutover_stop.go}`.
   - Keep read-only preflight -> atomic `updateMinorFloor` -> writable/idempotent reconciliation and normal startup -> `StartForPublication` / endpoint publication. Crash recovery must resume/finish reconciliation after a committed floor before publication; do not lower the floor or require a fresh minor crossing to finish interrupted recovery.
   - Before generic quarantine/rollback, re-read floor and check eligible LKG versions. Protect the first-crossing candidate and surface actionable retry/forward recovery only if no eligible LKG >= floor exists. Preserve ordinary quarantine and valid same-minor LKG rollback; never launch a below-floor LKG.
   - Decouple stop/reconcile duration from the readiness budget; ensure a progressing post-floor in-process daemon cannot be killed by starter `os.Exit(1)` when the old combined startup window expires.

4. **Verification expectations:**
   - Desktop: `npm test` from `agents-plugin-tool/desktop`, including `test/{daemon-cutover,daemon-connect,daemon-endpoint,daemon-launch,lkg,main,preload,remote-lock-cutover,runtime-manager}.test.cjs`. Cover one consent, cancel/no destructive action, frozen `0.55.7 / 0.55.12 / 0.55.13-dev` graceful/409/stall cases and verified PID fallback, explicit failure diagnostics, unrelated/current-minor PID protection, and unchanged ordinary Full Quit.
   - Go: targeted `go test` from `agents-plugin-tool/` across `internal/wsdashboard`, `internal/holderhub`, `internal/wsmeta`, `internal/execjob`, `internal/wsagent`, and `cmd/ws-mcp`; run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` in `internal/wstestutil`. Use unified waits and targeted browser selectors only if required.
   - **Crash/order recovery:** prove preflight has no persistent reconciliation writes, floor precedes writes, no publication precedes completed reconciliation, and restart idempotently completes at crash points after the floor commit, mid-reconciliation and before publication without duplicate settlement/replay/notices.
   - **Per-case preserved work:** dead-holder `durable_turn` + unconfirmed steers replay through existing lifecycle without fabricated completion/Ack; preserve `Queued/Mail/Reports/UnansweredInputs`; ordinary open turns become interrupted with correct parent mail/orphan-close; stale/missing/conflicting association and missing stopped evidence recover with audit logs; dead-holder running exec rows become `HostedLost` with pending owner notice. Live processes, unrecoverable corruption, unreadable future schema and absent consent still refuse.
   - **I/O scaling and fallback:** seed >= 5,000 inactive historical sessions plus complete SQLite; count registration reads and filesystem operations to prove O(active), including a crash-left orphan display registration absent from agent records/index without a full orphan census. Test absent SQLite AND incomplete import with exactly one safe scan and preserved sessions; no double scan. Record implementation-time before/after I/O counts and timings, including Windows/V3 evidence; caller-reported incident figures are not substitute measurements.
   - **Rollback/lifetime:** inject post-floor timeout and generic failure with only below-floor LKG (candidate retained, actionable forward retry, no downgrade); with eligible same-minor LKG (normal quarantine/rollback retained); and verify no starter self-kill during progressing post-floor boot.
   - **Continuity/durability/redaction:** prove ordinary same-minor reload leaves active sessions and locked jobs intact and does not run first-crossing reconciliation; preserve remote-fence ack durability and synchronous terminal wake success/failure behavior; ensure no capability/session token or cookie appears in diagnostics.

### Result (da06f5637b) - 2026-12-22

Desktop now requests one confirmation for the 0.55 to 0.56 upgrade, including
active sessions and locked jobs. It attempts the remote fence and graceful
shutdown before verified fallback. A listener closed during teardown requires
positive evidence of vacancy plus the original process identity, endpoint and
floor checks. The holder retry reconnects before reclaiming orphan attachments.
Ordinary Full Quit keeps its separate rescue flow.

The locked successor stages a read-only recovery plan, records intent and
commits the T3 floor before writable reconciliation. A restart with committed
intent resumes recovery before publication. Agent recovery preserves durable
work and settles ordinary interrupted turns. Lost exec jobs retain pending
notices. Recovery creates no acknowledgement. The startup observer budgets
cutover separately and leaves admitted boot work running. Desktop rechecks the
floor before launch and rollback, retaining the candidate for forward retry
when no eligible fallback remains. Same-minor reloads keep the ordinary path.

Verification on macOS arm64 with Go 1.23.12

- Unit and race suites passed for holderhub, wsholdergo, wsholder, wsmeta,
  execjob, wsagent, wsdashboard and cmd/ws-mcp. The agent unit rerun used
  `-parallel=4`. Both agent suites emitted seven expected compaction warnings
  each. Earlier intermittent expiry, stop-tree, ephemeral gate and AppImage
  failures passed on rerun. After review repairs, holderhub passed both full
  suites, and the affected agent, dashboard and CLI unit and race selectors
  passed 788 checks. The durable replay test passed ten race runs.
- Desktop `npm test` with Chromium passed 1,088 tests with five native Windows
  skips. The three Go, JS and Windows static guards passed. All eight Go test
  packages compiled for Windows amd64. Native Windows 11 and AhnLab V3
  acceptance stays with the lead after merge and before v0.56.0-canary.5.
- Warm Apple M3 Max, `BenchmarkPreflightHolderCutoverRecordsCompleteSQLite`
  with `-tags timing -benchtime=1x`, 6,000 historical sessions and four
  already-stopped associations. Baseline 4506cbbc7d measured 452.2 ms,
  72,082 tracked file operations and 12,008 registration reads. The revised
  path measured 85.4 ms, 30 operations and zero registration reads.
  A separate 5,000-history fixture needed three fresh reads for three
  candidates and no directory enumeration. SQLite still visits historical
  rows. Absent and incomplete imports passed one-traversal preservation checks.
- Full review covered 7286786df4..c42568b086 and the repairs through
  da06f5637b. All four independent large reviewers recorded clean final
  receipts. The optional merge-loop reuse suggestion remains a refactoring
  opportunity.
