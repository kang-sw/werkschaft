---
title: "exec.locked 대기 응답·exec.list 하단에 전체 호스트 큐 건수 요약 1줄 표시 ((8590))"
related:
  261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: remote lock profile and queue UI foundation
  261216-feat-exec-locked-exclusive-yield-and-wait-nudge: waiting launch breakdown and formatHostedLock precedent
  261225-feat-exec-locked-race-group-multi-host: multi-host race_group and (7575)=b caller-side selection boundary
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1e62c499d2a2a2cd
sage-review-completeness-reviewed: 1e62c499d2a2a2cd
promoted: 2026-12-27
---

# Show cross-host queue counts on waiting `exec.locked` replies and `exec.list` footer ((8590))

## Background

When a caller submits an `exec.locked` job that enters the queue, or inspects jobs with `exec.list`, it currently sees only its own job's `lock_state` / `queue_position` (plus `exclusive_wait` when `launch && v.QueuedNormalExclusive()`, `agents-plugin-tool/internal/mcp/server_exec_locked.go:253-306`) and has no visibility into how busy other configured lock hosts (local vs remote `exec.lock_profiles`, e.g., `wsl-build`) are.

Current architecture (explored 2026-12-27):

- `formatHostedLock` (`agents-plugin-tool/internal/mcp/server_exec_locked.go:253-306`) and `formatHostedList` (`agents-plugin-tool/internal/mcp/server_exec_hosted.go:810-833`) both emit MCP text replies via `toolTextResponse` (`agents-plugin-tool/internal/mcp/server_util.go:109-119`). `HostedView.LockQueue` is `json:"-"` (`agents-plugin-tool/internal/execjob/hosted.go:1652-1659`, field at `:1657`). `mcp.Server` accesses `*execjob.Hosted` via `ServerOptions.Exec` (`cmd/ws-mcp/proxy.go:915`), while `HostedOptions` and `wslockview.New("")` are wired in `cmd/ws-mcp/exec_hosted.go:88,112-145,228-230`.
- `wslockview.Projector` (`agents-plugin-tool/internal/wslockview/projector.go:80-131`, `remote.go:72-392`, `queue.go:56-197`) already stores `configuredProfiles map[string]bool` (`projector.go:93,597-620`, `identity.go:24-54`, populated by `wsdashboard` via `SetConfiguredProfiles` at `lock_history.go:156-160` and `lock_identity.go:32-47`), but has no exported census getter, `remoteState()` (`remote.go:85-392`) builds lanes only from tracked current attempts/wakes (`remote.go:241-277`, so external peers vanish once the last tracked attempt ends) rather than all configured `exec.lock_profiles`, and `observePhases` (`watch.go:96-133`) retains attempt-phase `SeenAt` rather than a per-host last-observed timestamp. `Projector` runs no background snapshots (`projector.go:80-83`), empty `exec.list` triggers no `Status` refresh, `Projector` may be nil (`cmd/ws-mcp/exec_hosted.go:112-121`), and `lastErr` may be non-nil.
- Remote observation paths:
  - Remote controllers re-post their retained wake body every 10 s (`wsdashboard/lock_wake_route.go:179-195`, `agents-plugin-tool/cmd/ws-mcp/lock_wake.go:49,145-165`), while the remote worker sends single-lane snapshots only while queued and only when bytes change (`lock_remote_worker_run.go:393-435`), and later transitions retain the last single-lane snapshot (`cmd/ws-mcp/lock_wake.go:425-488`). Thus wake receipt alone is neither full-host nor fresh.
  - Full-host remote lane snapshots arrive on the dashboard telemetry stream (`Frame.Lanes`, `agents-plugin-tool/internal/wsdashboard/lock_telemetry.go:176-185`, ingested via HTTP route `lock_telemetry.go:96-100` and modal stream `lock_metrics_remote.go:139-149`), which runs on dashboard Locks modal demand (`lock_metrics_remote.go:36-98`) and currently forwards only identity/declared lanes (`ObserveRemoteIdentity`, `lock_identity.go:49-89`, called outside the metrics mutex per `lock_telemetry.go:114-116` with a current-fingerprint check at `lock_identity.go:58` and an unchanged-identity early return at `:80-85`) to `Projector`. With the modal closed and extra MCP-render polls forbidden, remote hosts will render `unknown` or `unknown (age=...)` whenever no fresh full-host snapshot exists (matching `(8590)` and `(8740)`).
- The dashboard (`agents-plugin-tool/internal/wsdashboard/lock_view.go:164-178,316-323,425-473`, `lock_metrics.go:104-111`, `lock_telemetry.go:189-231`) separately materializes all configured profiles and uses `lockMetricsRemoteFresh = 15 * time.Second` (`lock_telemetry.go:189`) for remote telemetry freshness.

## Decisions

- (8590) (Owner WB `(9585)=a`, 2026-12-27 09:35 KST): Add one counts-only summary line showing all configured hosts' queue state (`running`/`waiting`, or `unknown`/age when a host has not been observed or is stale) to a waiting `exec.locked` reply and as a footer on `exec.list`.
  Rejected: `b` (counts line plus automatic host choice — would reopen `(7575)=b`); `c` (no cross-host queue visibility).

- (8736) (Owner Main `(8736)`, WB `(9670)=ok`, confirmed 2026-12-27 10:36 KST): Place this work in `todo/` as `261227-feat-exec-locked-and-list-cross-host-queue-line`. Compatibility tier is T0 (additive text-only MCP reply line; no argument, schema, or stored-shape changes) and behavior is strictly observational (never alters lock routing or host selection, preserving `(7575)=b`).
- (8737) (Owner Main `(8737)`, WB `(9671)=ok`, confirmed 2026-12-27 10:36 KST): Label configured hosts in the summary line using `exec.lock_profiles` profile keys (matching `RemoteProfile.Profile` / dashboard `lockHostView.ID`, plus `local`) over SSH target hostnames (`wslockremote.Profile.Host`). Rejected: SSH target hostnames, because callers pass profile keys to `exec.locked` while target hostnames may be raw IPs or shared across profiles.
- (8738) (Owner Main `(8738)`, WB `(9672)=ok`, confirmed 2026-12-27 10:36 KST): Expose a small read-only all-configured-host summary interface in `wslockview` / `execjob`, wired into `mcp.Server` / `HostedOptions` and seeded from configured `exec.lock_profiles` plus observed `wslockview` state, over reading `wsdashboard.locksView` directly. Rejected: reading `wsdashboard.locksView` directly, because this preserves package boundaries and keeps MCP formatter tests independent of the dashboard package.
- (8739) (Owner Main `(8739)`, WB `(9673)=ok`, confirmed 2026-12-27 10:36 KST): Emit the counts-only line on every waiting/queued `exec.locked` launch reply (not only queued normal-priority exclusive) and as a footer on `exec.list` whenever at least one remote lock profile is configured, including empty job lists, over emitting unconditionally when zero remote profiles are configured. Rejected: emitting unconditionally when zero remote profiles are configured, because this gives callers cross-host visibility before launching while keeping zero-profile unlocked exact-text `exec.list` output (`server_exec_locked_test.go:330-349`) untouched.
- (8740) (Owner Main `(8740)`, WB `(9674)=ok`, confirmed 2026-12-27 10:36 KST): Track a dedicated per-host last-successful-observation timestamp separate from per-attempt phase `SeenAt`, rendering fresh counts within the 15-second telemetry freshness window and `unknown` (or `unknown (age=...)` when previously observed) when absent or stale, over conflating attempt phase age with host telemetry staleness. Rejected: conflating attempt phase age with host telemetry staleness.

## Constraints

- Compatibility tier T0 (`ai-docs/manuals/release-compatibility.md`): additive text-only line; no MCP schema or stored-data changes; `HostedView.LockQueue` remains `json:"-"`.
- Observational only: must not alter lock placement, `race_group`, or host selection (`(7575)=b`).
- No extra network/SSH polls on MCP render paths (`ai-docs/manuals/performance.md`): read cached projector/configured-profile state only.
- Follow `ai-docs/manuals/testing.md` (no real-clock sleeps; use injected clock / deterministic fixtures for freshness/staleness tests).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261225-feat-exec-locked-race-group-multi-host (2026-12-25, Decisions): "(7575)=b (Caller-side race_group parameter on exec.locked, superseding prior (7570)=a): Add one optional session-scoped string field race_group to exec.locked" — bearing: constrains
- 261216-feat-exec-locked-exclusive-yield-and-wait-nudge (2026-12-17, commit): "T0 additive reply text only. HostedView.LockQueue stays in memory and the launch flag keeps tail, stop, list and the empty reason hint independent. No MCP schema, lock wire, persistence, or timer changes." — bearing: supports
- 45e4b7c13e (2026-12-17, commit): "Root cause: remoteState used the reporter's wake sequence as lane snapshot freshness, so a phase-only wake carrying retained identical lane bytes looked newer than another reporter's queued snapshot" — bearing: constrains
- 41d16ada12 (2026-12-24, commit): "Compatibility remains T0: additive plain-text advisory only; no MCP inputs, shared response types, persisted data or protocol changes." — bearing: supports
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-07, commit): "Hosted and dashboard share the daemon process; GET history and configured host names read RAM only" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslockview/, internal/execjob/, internal/mcp/ (server_exec_locked.go, server_exec_hosted.go), internal/wsdashboard/ (lock_telemetry.go, lock_metrics_remote.go, lock_identity.go), cmd/ws-mcp/exec_hosted.go, and tests |
| scope.surface | cross-module | read-only all-host queue census across wslockview, execjob, cmd/ws-mcp, mcp formatters, and wsdashboard telemetry-frame forwarding into Projector (mcp/execjob never import wsdashboard) |
| scope.new_public_symbol | yes | exported read-only all-configured-host census type/method and full-host remote snapshot observer method on wslockview and execjob |
| scope.new_type_contract | yes | new Go summary struct/interface between wslockview, execjob, and mcp (in-memory only; no wire or persisted schema change) |
| scope.test_surface | existing | server_exec_locked_test.go, server_exec_locked_remote_test.go, hosted_lock_queue_test.go, wslockview/queue_test.go, wsdashboard lock telemetry/identity tests |
| complexity.reuse_points | confirmed | reuses Projector.configuredProfiles (projector.go:93,597-620), CachedLockQueue/queueTally (queue.go:56-197), wsdashboard Frame.Lanes ingestion (lock_telemetry.go:176-185), formatHostedLock (server_exec_locked.go:253-306), formatHostedList (server_exec_hosted.go:810-833) |
| complexity.side_effect_risk | low | strictly observational in-memory read from projector/configured profiles; no SSH/network polls or lock routing changes |
| risk.correctness | moderate | full-host snapshot vs partial/replayed wake freshness, 15s staleness boundary, nil/errored Projector local fallback, concurrent projector reads, and distinguishing unobserved vs idle 0/0 hosts |
| risk.fit | moderate | cross-package wiring across wsdashboard -> wslockview <- execjob <- mcp preserving dependency boundaries and zero-profile exact-text output |
| risk.test | low | deterministic unit tests with injected clock covering fresh, stale, unobserved, replayed-wake, partial-wake, nil-projector, empty-list, and zero-profile cases plus wstestutil guards |
| risk.security_or_contract | moderate | MCP text reply contract for exec.locked and exec.list callers; must remain strict T0 and keep zero-profile exact bytes intact |

## Phases

### Phase 1: All-host counts-only summary provider and MCP formatter line

- Implement the read-only all-configured-host queue census and dedicated per-host observation clock in `internal/wslockview` / `internal/execjob`, seeding all configured `exec.lock_profiles` (plus `local`) so unobserved profiles are represented explicitly:
  - **Remote full-host snapshots & freshness rule:** Keep full-host remote lane snapshots on `Projector` separately from per-attempt `remoteState()` entries. Forward `Frame.Lanes` into `Projector` after releasing the metrics mutex on both ingestion paths — the HTTP route (`internal/wsdashboard/lock_telemetry.go:96-100`) and the modal stream (`internal/wsdashboard/lock_metrics_remote.go:139-149`), matching `lock_telemetry.go:114-116` / `lock_identity.go:49-51` — keeping the current-fingerprint check (`lock_identity.go:58`) so an old connection cannot populate a reconfigured profile, and executing outside `observeLockIdentity`'s unchanged-identity early return (`lock_identity.go:80-85`), preserving the existing `wsdashboard -> wslockview` direction so `mcp`/`execjob` still never import `wsdashboard`. Every received telemetry frame carrying a valid non-nil `Lanes` payload (including an explicit empty `{}`) advances that host's observation timestamp even when its bytes are unchanged, so an idle or steady host stays fresh while frames arrive. By contrast, replayed or phase-only controller wakes carrying retained single-lane bytes (`cmd/ws-mcp/lock_wake.go:49,145-165,425-488`) must never advance the host observation clock (same replay guard as `45e4b7c13e`), and partial/single-lane wake-only evidence without a fresh full-host snapshot renders as `unknown` (or `unknown (age=...)` if a prior full-host snapshot aged past 15 s) rather than a partial or misleading `0/0` total.
  - **Local host freshness & error fallback:** Derive `local` counts from `Projector`'s local projection (refreshing only via existing local disk projection or applying the same 15 s freshness window to cached local state; never network/SSH). Supply configured remote profile names independently of `Projector` (e.g., reading `exec.lock_profiles` / `ProfilesConfigKey` as in `server_exec_locked.go:310`) so when `Projector` is nil and at least one remote profile is configured, the gate still fires and renders `local unknown, <profile> unknown`; similarly when `lastErr != nil` or local projection is absent/stale, render `local unknown` (or `unknown (age=...)` when stale) rather than `0/0` or dropping the line.
  - **Count definition, gating & line format:** Sum `running` and `waiting` counts across all lanes of each host (including the caller's own queued job so waiting `exec.locked` replies and `exec.list` footers report identical host totals). Emit the counts-only line on waiting/queued `exec.locked` launch replies AND as an `exec.list` footer (including empty lists) ONLY when at least one remote lock profile is configured (`(8739)`), keeping zero-remote-profile output byte-identical on both surfaces. Order hosts `local` first, then configured remote profile keys sorted alphabetically — e.g. `lock_hosts: local 1 running / 2 waiting, wsl-build 0 running / 0 waiting` or `lock_hosts: local 1 running / 0 waiting, wsl-build unknown (age=42s)` (or `unknown` if never observed).
- Plumb the read-only summary source into `internal/mcp` (`Server` / `HostedOptions` / `execjob.Hosted`) and render the single counts-only line in `formatHostedLock` (on waiting `exec.locked` launch replies) and in `formatHostedList` footer (`server_exec_locked.go`, `server_exec_hosted.go`).
- Verification:
  - Unit tests (named under `Test*Lock*` / `Test*Queue*` so the `-run` filter below executes every new test) covering: configured hosts absent from observations (`unknown`); stale full-host observations past 15 s (`unknown (age=...)`); repeated identical valid telemetry frames (including empty `{}`) keeping an idle/steady host fresh past 15 s; fresh zero and non-zero multi-lane summed counts (including caller's own queued job); replayed/phase-only wake with retained identical lane bytes NOT advancing the host observation clock; partial/single-lane wake-only evidence rendering `unknown` instead of partial or `0/0` counts; `wsdashboard` forwarding `Frame.Lanes` into `Projector` after metrics-mutex unlock on both HTTP and modal-stream paths (with unchanged identity and rejecting stale profile fingerprints); nil or errored `Projector` with configured remote profiles still gating on and rendering `local unknown`; waiting `exec.locked` replies and `exec.list` (with jobs and empty) when remote profiles are configured; and unchanged byte-identical waiting `exec.locked` and unlocked `exec.list` output when zero remote profiles are configured (`server_exec_locked_test.go`, `server_exec_locked_remote_test.go`, `hosted_lock_queue_test.go`, `wslockview/queue_test.go`, plus `wsdashboard` lock telemetry/identity tests).
  - `go test -count=1 ./internal/wslockview ./internal/execjob ./internal/mcp ./internal/wsdashboard -run '^(Test.*Lock|Test.*Queue|TestHostedExec|TestExclusiveWait)'` (confirming all new tests match and execute) and `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` PASS.
