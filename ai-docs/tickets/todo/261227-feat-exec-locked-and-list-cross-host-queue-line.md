---
title: "exec.locked 대기 응답·exec.list 하단에 전체 호스트 큐 건수 요약 1줄 표시 ((8590))"
related:
  261226-feat-exec-locked-remote-profile-and-sync: remote lock profile foundation
---

# Show cross-host queue counts on waiting `exec.locked` replies and `exec.list` footer ((8590))

## Background

When a caller submits an `exec.locked` job that enters the queue, or inspects jobs with `exec.list`, it currently sees only its own job's `lock_state` / `queue_position` (plus `exclusive_wait` when `launch && v.QueuedNormalExclusive()`, `agents-plugin-tool/internal/mcp/server_exec_locked.go:253-307`) and has no visibility into how busy other configured lock hosts (local vs remote `exec.lock_profiles`, e.g., `wsl-build`) are.

Current architecture (explored 2026-12-27):

- `formatHostedLock` (`agents-plugin-tool/internal/mcp/server_exec_locked.go:253-307`) and `formatHostedList` (`agents-plugin-tool/internal/mcp/server_exec_hosted.go:810-832`) both emit MCP text replies via `toolTextResponse` (`server_util.go:109-118`). `HostedView.LockQueue` is `json:"-"` (`internal/execjob/hosted.go:1651-1659`).
- `wslockview.Projector` (`internal/wslockview/projector.go:66-119`, `remote.go:39-94`, `queue.go:56-197`) tracks observed local and remote queue attempts in memory, but `remoteState()` seeds only declared/observed queue IDs rather than all configured `exec.lock_profiles`, and retains attempt-phase `SeenAt` (`watch.go:98-133`) rather than a per-host last-observed timestamp.
- The dashboard (`internal/wsdashboard/lock_view.go:164-194,425-471`, `lock_metrics.go:98-110`, `lock_telemetry.go:189-230`) separately materializes all configured profiles and uses a 15-second freshness rule for remote telemetry.

## Decisions

- (8590) (Owner WB `(9585)=a`, 2026-12-27 09:35 KST): Add one counts-only summary line showing all configured hosts' queue state (`running`/`waiting`, or `unknown`/age when a host has not been observed or is stale) to a waiting `exec.locked` reply and as a footer on `exec.list`.
  Rejected: `b` (counts line plus automatic host choice — would reopen `(7575)=b`); `c` (no cross-host queue visibility).

## Open Decision Queue

Last ID: (8740)

- (8736) [open] [announced] Place this work in `todo/` as `261227-feat-exec-locked-and-list-cross-host-queue-line`. Compatibility tier is T0 (additive text-only MCP reply line; no argument, schema, or stored-shape changes) and behavior is strictly observational (never alters lock routing or host selection, preserving `(7575)=b`).
- (8737) [open] [technical] Label configured hosts in the summary line using `exec.lock_profiles` profile keys (matching `RemoteProfile.Profile` / dashboard `lockHostView.ID`, plus `local`) over SSH target hostnames (`wslockremote.Profile.Host`) — callers pass profile keys to `exec.locked`, while target hostnames may be raw IPs or shared across profiles.
- (8738) [open] [technical] Expose a small read-only all-configured-host summary interface (in `wslockview` / `execjob`) wired into `mcp.Server` / `HostedOptions` and seeded from configured `exec.lock_profiles` plus observed `wslockview` state, over reading `wsdashboard.locksView` directly — preserves package boundaries and keeps MCP formatter tests independent of the dashboard package.
- (8739) [open] [technical] Emit the counts-only line on every waiting/queued `exec.locked` launch reply (not only queued normal-priority exclusive) and as a footer on `exec.list` whenever at least one remote lock profile is configured (including empty job lists), over emitting unconditionally when zero remote profiles are configured — gives callers cross-host visibility before launching while keeping zero-profile unlocked exact-text `exec.list` output (`server_exec_locked_test.go:330-349`) untouched.
- (8740) [open] [technical] Track a dedicated per-host last-successful-observation timestamp separate from per-attempt phase `SeenAt`, rendering fresh counts within the 15-second telemetry freshness window and `unknown` (or `unknown (age=<d>)` when previously observed) when absent or stale — avoids conflating attempt phase age with host telemetry staleness.

## Constraints

- Compatibility tier T0 (`ai-docs/manuals/release-compatibility.md`): additive text-only line; no MCP schema or stored-data changes; `HostedView.LockQueue` remains `json:"-"`.
- Observational only: must not alter lock placement, `race_group`, or host selection (`(7575)=b`).
- No extra network/SSH polls on MCP render paths (`ai-docs/manuals/performance.md`): read cached projector/configured-profile state only.
- Follow `ai-docs/manuals/testing.md` (no real-clock sleeps; use injected clock / deterministic fixtures for freshness/staleness tests).

## Phases

### Phase 1: All-host counts-only summary provider and MCP formatter line

- Implement the read-only all-configured-host queue census and per-host observation clock in `internal/wslockview` / `internal/execjob`, seeding all configured `exec.lock_profiles` (plus `local`) so unobserved profiles are represented explicitly.
- Plumb the read-only summary source into `internal/mcp` (`Server` / `HostedOptions`) and render one compact counts-only line in `formatHostedLock` (on waiting `exec.locked` launch replies) and in `formatHostedList` footer (`server_exec_locked.go`, `server_exec_hosted.go`).
- Verification:
  - Unit tests covering configured hosts absent from observations (`unknown`), stale observations (`unknown (age=...)`), fresh zero and non-zero counts, waiting `exec.locked` replies, `exec.list` with jobs and with zero jobs when remote profiles are configured, and unchanged unlocked `exec.list` output when no remote profiles are configured (`server_exec_locked_test.go`, `server_exec_locked_remote_test.go`, `hosted_lock_queue_test.go`, `wslockview/queue_test.go`).
  - `go test -count=1 ./internal/wslockview ./internal/execjob ./internal/mcp -run '^(Test.*Lock|Test.*Queue|TestHostedExec)'` and `TestTestwaitRatchet` / `TestWindowsTestStaticGuards` PASS.
