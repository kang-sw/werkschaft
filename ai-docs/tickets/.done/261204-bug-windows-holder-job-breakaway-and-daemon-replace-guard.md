---
title: "Windows wsholdergo 자식 Job의 breakaway 허용 및 daemon 교체 시 Job 갇힘 방지"
related:
  261202-feat-ws-go-multiplexed-core-holder: prior art (per-child kill-on-close Job, service breakaway fallback)
  261113-bug-ws-daemon-replace-stops-hosted-sessions: related symptom (session loss around daemon replace); not modified here
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: dab5b29e95c29731
sage-review-completeness-reviewed: dab5b29e95c29731
completed: 2026-12-04
---

# Windows holder child Job breakaway and daemon replace lifetime guard

## Background

On Windows, `wsholdergo` puts every hosted child tree (agent CLIs, PTY
terminals) in its own Job Object with only `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`
(`CreateJob` in `internal/wsholdergo/process_windows.go`). A process inside such
a Job that asks for `CREATE_BREAKAWAY_FROM_JOB` is refused with
`ERROR_ACCESS_DENIED`. The callers that deliberately ask for breakaway are the
dashboard daemon starters (`ws-mcp daemon-start`, `ws-mcp daemon-start
--replace`, the stdio `serve` startup hook) and the `wsholdergo` service
bootstrap. Typical trigger: an agent running inside a hosted session runs
`ws-mcp daemon-start --replace` (or a hosted `ws-mcp` serve upgrades the
daemon).

The non-Electron daemon starter then falls back silently
(`startWindowsDetachedWith` in `internal/wsdashboard/spawn_windows.go`): on
*any* error from the breakaway start it retries without
`CREATE_BREAKAWAY_FROM_JOB`. For a replacement this drains a healthy,
independent daemon and starts its successor inside the hosted child's Job, so
the new daemon (and every session it hosts) dies when that child's Job closes.
The retry also retries unrelated spawn errors (missing executable, bad
working directory), discarding the first error and returning the retry result
(agents-plugin-tool/internal/wsdashboard/spawn_windows.go#L69-L78).

On Unix the same holder children are only process groups; a child that calls
`setsid` deliberately leaves, which 261202 accepted as an OS boundary. Windows
has no equivalent escape for explicit breakaway callers.

The Electron desktop path (`--require-independent-lifetime` /
`--desktop-start`, strict mode) already handles denial explicitly: it prints
the numeric marker `WS_DAEMON_BREAKAWAY_DENIED=5`, fails, and Electron retries
with `WS_MCP_DAEMON_JOB_LIFETIME=1` (`desktop/electron/daemon-launch.cjs`).
That contract is unchanged by this ticket.

## Decisions

- (2135) Track product-level Windows holder Job breakaway and daemon
  `--replace` lifetime safety as this engineering ticket, separate from the
  local dev-script workaround. (Owner, main lead handoff.)
- (2160) Add `JOB_OBJECT_LIMIT_BREAKAWAY_OK` alongside
  `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` on `wsholdergo`'s per-child Windows Job
  (`windowsProcess.CreateJob`). An explicit `CREATE_BREAKAWAY_FROM_JOB` caller
  (daemon starters, holder service bootstrap) escapes the child Job; every
  child that does not ask stays in the Job and is killed on close. This
  restores symmetry with Unix `setsid`. (Owner.)
  - Rejected: `JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK`. It would move every
    descendant out of the Job automatically and void kill-on-close
    containment.
  - Rejected: adding `BREAKAWAY_OK` to the extension adapter Jobs
    (`startManagedProcess` in `internal/wsext/proc_windows.go`). Adapters
    and their descendants must never outlive the daemon; those Jobs stay
    strictly kill-on-close.
- (2161) Remove the silent fallback in the non-Electron daemon starter
  (`internal/wsdashboard/spawn_windows.go`). (Owner.)
  - Retry without breakaway only when the breakaway start fails with
    `windows.ERROR_ACCESS_DENIED` (`errors.Is`). Return every other error
    unchanged, with no retry.
  - `ws-mcp daemon-start --replace` with breakaway denied: fail fast with a
    clear diagnostic error and leave the running healthy daemon alone. Do
    not drain it or replace it with a Job-trapped successor. The explicit
    opt-in `WS_MCP_DAEMON_JOB_LIFETIME=1` permits the in-Job fallback.
  - Cold `ws-mcp daemon-start` (no healthy daemon to replace) with
    breakaway denied: write the stderr warning
    `breakaway denied; daemon starts inside caller's job` and start without
    `CREATE_BREAKAWAY_FROM_JOB`.
  - Rejected: keeping the any-error retry. It hides unrelated spawn failures
    and is the path that traps a replacement daemon.
- (2190) The replace fail-fast of (2161) applies to the shared
  prepared-successor path (`Ensure` → `replaceWithPreparedSuccessor` →
  `PrepareSuccessor` → `PrepareDetachedSuccessor`, non-strict). Every
  non-Electron replacement of a healthy daemon refuses on breakaway denial
  unless `WS_MCP_DAEMON_JOB_LIFETIME=1` is set: explicit `daemon-start
  --replace`, plain `daemon-start` against an older daemon, the stdio `serve`
  startup upgrade (`startDashboard`), and the in-daemon LAN swap
  (`applyLANChange`). The predecessor keeps running. A LAN swap logs "LAN mode
  change did not take" and resets its `replacing` guard, so a later
  connection retries. A serve upgrade logs "ws-mcp: dashboard unavailable"
  with the diagnostic. Cold and unreachable-predecessor starts (`opts.Spawn`
  → `SpawnDetached`) take the cold warn-and-fallback path. A daemon started
  by Electron's job-lifetime retry inherits `WS_MCP_DAEMON_JOB_LIFETIME=1`
  (the starter leaves `exec.Cmd.Env` nil), so its own LAN swap still falls
  back. (Owner.)
  - Rejected: fail fast only for the explicit `--replace` flag. Serve
    upgrades and LAN swaps would keep trapping a replacement daemon through
    the same code path.
- (2191) A breakaway start counts as denied when the new process is still in
  any Job. After a successful `CREATE_BREAKAWAY_FROM_JOB` start in the
  non-strict starter, probe the child with `IsProcessInJob(<child handle>,
  NULL)`, before any predecessor drain. Still in a Job → treat it exactly
  like `ERROR_ACCESS_DENIED`:
  - Replacement: deny the unadmitted successor (close its admission pipe and
    terminate it) and fail fast, unless `WS_MCP_DAEMON_JOB_LIFETIME=1`, in
    which case warn and admit it.
  - Cold start: keep the daemon and write the (2161) warning.
  - A probe error is reported like a denial (fail fast on replacement, warn
    on cold start), never as independence.
  - The Electron strict path gets no probe; its contract is unchanged (see
    Constraints).
  (Owner.)
  - Rejected: treating only `ERROR_ACCESS_DENIED` as denial. Under nested
    Jobs a permitting inner Job (from (2160)) lets the start succeed while a
    denying ancestor still contains the daemon, which silently reproduces
    the trapped replacement that (2161) forbids.

- (2192) Hosted session children never inherit the daemon's
  `WS_MCP_DAEMON_JOB_LIFETIME`. The daemon removes it at its child-env
  boundary: the Go `holderhub` path and the legacy `wsholder` path. Inside a
  hosted session the opt-in is therefore only ever explicit. The daemon
  keeps the variable in its own environment for its own LAN swap ((2190)
  unchanged). Accepted cost: in a job-lifetime install, a hosted
  replacement fails fast even when the successor would only share the
  predecessor's Electron Job. Motivation: a daemon from Electron's
  job-lifetime retry carries the variable, and `holderhub.Hub.Spawn` starts
  children from `os.Environ()`
  (agents-plugin-tool/internal/holderhub/hub.go#L443-L455). Without the
  scrub, a hosted `daemon-start --replace` or `serve` upgrade under a
  holder generation without `BREAKAWAY_OK` would use the inherited opt-in
  to retry without breakaway and trap the successor in the hosted child's
  Job. This mirrors Electron's own `SCRUBBED_ENV` scrub of hosted-session
  variables (`desktop/electron/daemon-launch.cjs`). (Owner.)
  - Rejected: keep inheritance and let the opt-in only admit a probe-detected
    in-Job successor, never retrying without breakaway on replacement. A
    breakaway from the denying Electron Job gets `ERROR_ACCESS_DENIED`, so
    the Electron daemon's own LAN swap would fail fast, contradicting
    (2190).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Electron strict path unchanged: `startElectronDetachedWith` behavior, the
  `WS_DAEMON_BREAKAWAY_DENIED=5` marker line, the retry with
  `WS_MCP_DAEMON_JOB_LIFETIME=1`, and the no-retry rule inside Electron's Job
  keep their current contract.
- `internal/wsext/proc_windows.go` adapter Jobs keep
  `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` only.
- The legacy `internal/wsholder` (Python-holder) spawn and breakaway paths
  and the `wsholdergo` service bootstrap retry (`startWindowsServiceWith`,
  already `ERROR_ACCESS_DENIED`-only) are out of scope. The one exception is
  the (2192) environment scrub on the legacy path.
- Rollout: a running `wsholdergo` service keeps the Job flags it was built
  with. Children get `BREAKAWAY_OK` only from a service of a new
  `BinaryHash` generation (hash and generation are computed in
  agents-plugin-tool/internal/wsholdergo/discovery.go#L50-L73;
  agents-plugin-tool/internal/wsholdergo/service.go#L124-L139 selects the
  generation and #L178-L179 publishes the hash). No
  in-place migration of running holders.
- Breakaway escapes the immediate permitting Job and successive permitting
  ancestors, stopping at the first denying ancestor; full independence requires
  every Job in the chain to permit escape. An inner `BREAKAWAY_OK` can therefore
  free a successor from the child Job while an outer Job still owns it, without
  an access-denied error; (2191) closes this with the post-start
  `IsProcessInJob` probe
  ([Microsoft Nested Jobs](https://learn.microsoft.com/en-us/windows/win32/procthread/nested-jobs);
  agents-plugin-tool/internal/wsholdergo/pty_windows_test.go#L277-L309).
  `restart_safe=false` describes the holder service
  (agents-plugin-tool/internal/wsholdergo/bootstrap_windows.go#L13-L21),
  not a probe of a subsequently spawned dashboard daemon.
- Compatibility: T0 per `ai-docs/manuals/release-compatibility.md`. There is
  no wire, store, config, or MCP surface change. The Job flag is
  process-local, and the replace fail-fast is owner-approved observable CLI
  behavior (2161). The T0 rationale matches the unchanged cross-version
  surfaces criterion (ai-docs/manuals/release-compatibility.md#L53-L88);
  the wider replacement scope of (2190) and the probe of (2191) are
  likewise process-local, owner-approved observable behavior.
- Local rule: no local `go test`. Builds and tests run on the remote per the
  worker notes. Follow `ai-docs/manuals/testing.md` and `performance.md`.

## Prior Decisions

- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, Decisions): "Each Windows child tree has its own Job Object" — bearing: constrains
- 6996d269 (2026-12-02, commit): "A real containing Job without BREAKAWAY_OK exercised native ACCESS_DENIED retry and restart_safe=false." — bearing: supports
- 1632bdc2 (2026-12-02, commit): "only errors.Is(err, windows.ERROR_ACCESS_DENIED) permits one retry without breakaway." — bearing: supports
- 062f291f (2026-11-17, commit): "Electron retries once with identical daemon-start/Ensure arguments plus explicit job-lifetime permission" — bearing: constrains
- 8f59ff63 (2026-11-23, commit): "Wait for real pre-lock initialization before asking the predecessor to drain." — bearing: constrains
- f3e34b9b (2026-11-24, commit): "zero additional file I/O" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsholdergo/process_windows.go; agents-plugin-tool/internal/wsdashboard/spawn_windows.go; spawn.go; cmd/ws-mcp/dashboard.go and proxy.go wiring; (2192) env scrub in agents-plugin-tool/internal/holderhub/hub.go and the legacy internal/wsholder spawn path |
| scope.surface | cross-module | Holder child ownership and dashboard/CLI replacement lifecycle; Electron contract retained |
| scope.new_public_symbol | no | Phase 1 changes existing starters and CreateJob; no new exported symbol specified |
| scope.new_type_contract | yes | Phase 1 proposes explicit mode replacing strict bool across startDetachedWithPipes/startWindowsDetachedWith |
| scope.test_surface | existing | agents-plugin-tool/internal/wsholdergo/pty_windows_test.go; ensure_windows_test.go; agents-plugin-tool/internal/wsdashboard/spawn_electron_windows_test.go; agents-plugin-tool/desktop/test/daemon-launch.test.cjs |
| complexity.reuse_points | confirmed | CreateJob at process_windows.go#L48-L68; prepared-successor guard at agents-plugin-tool/internal/wsdashboard/ensure.go#L275-L313; injected start functions at spawn_windows.go#L54-L78 |
| complexity.side_effect_risk | high | Job escape changes descendant lifetime; successor failure must precede healthy-daemon drain |
| risk.correctness | high | Nested partial breakaway can succeed while an ancestor still contains the daemon; denial alone does not prove independence |
| risk.fit | moderate | Shared replacement policy (2190) spans CLI, serve upgrades and LAN swaps through one prepared-successor seam |
| risk.test | high | Native Job and ConPTY behavior needs Windows execution; cross-compilation cannot establish ownership |
| risk.security_or_contract | high | Explicit breakaway relaxes child containment and changes observable replacement refusal behavior |

## Phases

### Phase 1: Holder Job breakaway and fail-fast daemon replacement

Goals:

1. `windowsProcess.CreateJob` sets
   `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_BREAKAWAY_OK`. No
   other `wsholdergo` Job behavior changes (suspended create, assign before
   resume, completion port).
2. The non-strict Windows daemon starter separates its modes. "Denied"
   means a breakaway start that failed with `ERROR_ACCESS_DENIED`, or one
   that succeeded but whose child `IsProcessInJob(<child>, NULL)` reports
   true or fails (2191).
   - Cold start (`dashboardStarters` spawn → `SpawnDetached`): try
     breakaway. On `ERROR_ACCESS_DENIED`, write the warning
     `breakaway denied; daemon starts inside caller's job` and retry
     without breakaway. On a successful start whose child is still in a
     Job, keep it and write the same warning. Any other start error is
     returned as is.
   - Replacement (non-strict `PrepareDetachedSuccessor`, every caller per
     (2190)): try breakaway. When denied and `WS_MCP_DAEMON_JOB_LIFETIME=1`
     is not set, return a diagnostic error naming the breakaway denial and
     the opt-in; a started but in-Job successor is first denied admission
     and terminated. The error reaches `replaceWithPreparedSuccessor` before
     any `RequestShutdown`, so the predecessor keeps running. With the
     opt-in: warn, then retry without breakaway on `ERROR_ACCESS_DENIED`,
     or admit the in-Job successor.
   - Strict (Electron, `SpawnDetachedStrict` and strict
     `PrepareDetachedSuccessor`): unchanged, no probe.
   Suggested shape: replace the `strict bool` threaded through
   `startDetachedWithPipes` / `startWindowsDetachedWith` with an explicit
   mode, keeping `start` and the in-Job probe injectable so the decision
   logic is unit-testable off-Windows. Open the probe handle by PID with
   `PROCESS_QUERY_LIMITED_INFORMATION` while `exec.Cmd.Process` still holds
   the child's process handle, so the PID cannot be reused. Call
   `IsProcessInJob` the way `bootstrap_windows.go` already does (lazy
   `kernel32` proc). Probe right after the start returns, before waiting
   for the successor's readiness byte. A denied replacement then costs one
   short-lived process and one log line per attempt, which matters because
   a persistent denying Job makes every hosted `serve` startup and every
   LAN-swap retry attempt it again. The Unix `startDetachedWithPipes` keeps
   its signature semantics.
3. (2192) Scrub `WS_MCP_DAEMON_JOB_LIFETIME` from every environment the
   daemon hands to a hosted child. Do it at the handoff, not in each
   harness's env builder, so every harness, exec, and PTY terminal is
   covered:
   - Go path: the final environment `holderhub.Hub.Spawn` sends to Core,
     both the `os.Environ()` base and an explicit `spec.Env`.
   - Legacy path: the `wsholder` spawn request's environment and the legacy
     holder process's own start environment, which a child inherits when
     the request carries no explicit environment. A legacy holder that is
     already running may still carry the variable in its own environment.
     So the daemon always sends an explicit, scrubbed environment on legacy
     spawn requests and never relies on the holder's inherited environment.
   On Windows the match is case-insensitive (environment keys are, as
   `normalizeEnvironment` already handles). The daemon's own process
   environment keeps the variable.
4. Update the `startDetached` comment that currently documents in-Job
   fallback and the `SpawnDetached` comment that describes Windows detachment
   as outside the caller Job when allowed
   (agents-plugin-tool/internal/wsdashboard/spawn_windows.go#L15-L20;
   agents-plugin-tool/internal/wsdashboard/spawn.go#L31-L36).

Verification:

- (a) Windows: a normal child tree started through `wsholdergo` (no
  breakaway flag) is still killed when the child Job closes.
- (b) Windows: a grandchild started with `CREATE_BREAKAWAY_FROM_JOB` from
  inside a `wsholdergo` child Job starts successfully and survives that Job's
  close (then is cleaned up by the test).
- (c) Replacement under a denying Job fails fast. `Ensure` sends no shutdown
  and the predecessor stays healthy. With `WS_MCP_DAEMON_JOB_LIFETIME=1` it
  succeeds via the in-Job fallback.
- (d) Cold start under a denying Job writes the warning line and succeeds.
- (e) A non-`ERROR_ACCESS_DENIED` start error is returned with no retry
  (injected `start` counting calls).
- (g) Partial breakaway (2191): with an injected probe that reports
  "still in a Job" (or a probe error), a replacement denies admission to
  and terminates the successor, fails fast, and `Ensure` sends no shutdown;
  with `WS_MCP_DAEMON_JOB_LIFETIME=1` it admits the successor with the
  warning; a cold start keeps the daemon and warns. Natively on Windows,
  run the starter inside a permitting inner Job nested in a denying outer
  Job (the pattern in `pty_windows_test.go`). The breakaway start succeeds,
  the probe reports in-Job, and the replacement fails fast.
- Native cases (b), (c), (d) and (g) build their own containing Jobs, as
  `pty_windows_test.go` and `ensure_windows_test.go` do, rather than relying
  on the runner's Job state. Each first checks `IsProcessInJob` on the test
  process as a baseline, so a CI runner or host that already runs tests
  inside a Job is reported as an environment condition, not a regression.
- (i) (2192) scrub: with `WS_MCP_DAEMON_JOB_LIFETIME=1` in the daemon
  environment, a hosted child spawned through `holderhub` (with and without
  an explicit `spec.Env`, and with a mixed-case key on Windows) and through
  the legacy `wsholder` path does not see the variable. The daemon's own
  replacement path (its LAN swap) still sees it.
- (h) (2190) wiring: `daemon-start` (without `--replace`) against an older
  daemon, `startDashboard`, and `applyLANChange` all reach the non-strict
  replacement mode. A denied LAN swap logs "did not take" and clears its
  `replacing` guard.
- Existing Electron strict tests (`spawn_electron_windows_test.go`, the
  `daemon-launch` node tests) and `wsext` Job tests pass unchanged.
- (f) Windows smoke, documented in the Result rather than gating: inside a
  `wsholdergo` child, run Playwright/Chromium, a node `detached: true`
  child, and git/bash, close the Job, and record whether any process
  survived because it requested breakaway.
- Gates (never local `go test`):
  1. Cross-compile and non-Windows suite on `w5090` (sys-lock remote
     recipe): `GOOS=windows go test -c ./internal/wsholdergo
     ./internal/wsdashboard` (plus `./cmd/ws-mcp` if touched), and the
     Linux package tests of the touched packages.
  2. Native Windows execution of the `*_windows_test.go` tests and the (f)
     smoke check via the Windows CI lane (GitHub Actions Windows runner,
     .github/workflows/ws-mcp-ci.yml#L86-L100, #L112-L145) and/or a native
     Windows verification host, as in 261202's recorded native run
     (ai-docs/tickets/.done/261202-feat-ws-go-multiplexed-core-holder.md#L834-L849).
     The sys-lock remote recipe has no Windows host. Do not route native
     Windows tests through it.

### Result (0f02c7b93) - 2026-12-04

Landed (fa533b441..0f02c7b93):

- (2160) `windowsProcess.CreateJob` sets `KILL_ON_JOB_CLOSE | BREAKAWAY_OK`
  (05e03da22). `internal/wsext/proc_windows.go` is unchanged.
- (2161/2190/2191) The new `detachMode` (`detachCold`, `detachReplace`,
  `detachStrict`) replaces `strict bool` in `startDetachedWithPipes` on
  both platforms. The non-strict decision lives in the platform-neutral
  `detachedStarter` (`internal/wsdashboard/spawn_detach.go`). On Windows,
  only `ERROR_ACCESS_DENIED` counts as denied. After a successful breakaway
  start, a post-start `IsProcessInJob` probe opens the child by PID with
  `PROCESS_QUERY_LIMITED_INFORMATION`. An in-Job result or a probe error
  is treated as denied.
  - Cold start warns `breakaway denied; daemon starts inside caller's job`.
  - Replacement without `WS_MCP_DAEMON_JOB_LIFETIME=1` kills and reaps the
    successor and returns a diagnostic error. That error reaches
    `replaceWithPreparedSuccessor` before any `RequestShutdown`.
  - Strict keeps `startElectronDetachedWith` with no probe.
  - The exported `PrepareDetachedSuccessor(..., strict bool)` signature is
    unchanged.
  - Comments are updated (fa533b441).
- (2192) The new `internal/childenv.Scrub` removes the opt-in
  (case-insensitive on Windows) at three points:
  - the `holderhub.normalizeEnvironment` Core handoff;
  - the legacy `wsholder.Client.Spawn` request, which now always carries an
    explicit environment (the daemon snapshot when `spec.Env` is nil);
  - both legacy holder `startDetached` environments.
  The daemon's own environment keeps the variable (3c799c273). A lead
  follow-up drops empty-key entries (the hidden Windows `=C:=` drive
  entries) from the explicit legacy env, which `holder.py` would otherwise
  receive as an empty variable name (c2766b11b).

Tests:

- Linux-runnable:
  - (c), (d), (e), (g) policy: `spawn_detach_test.go`.
  - Ensure sends no shutdown on denial:
    `TestEnsureBreakawayDenialLeavesPredecessorServing`.
  - (h) wiring through the `prepareDashboardSuccessor` seam: cmd/ws-mcp
    `dashboard_detach_test.go`.
  - (i) scrub: `holderhub/environment_test.go`,
    `wsholder/environment_test.go`.
- Native Windows, compiled only:
  - `TestDetachedWindowsJobLifetime`: denying outer Job plus permitting
    inner Job; cold, replace and opt-in.
  - `TestWindowsStrictBreakawayDoesNotFallback`: rewritten to the new
    rules.
  - `TestWindowsHolderJobContainsNormalGrandchild` (a): closes the last
    Job handle with no prior terminate.
  - `TestWindowsHolderJobAllowsExplicitBreakawayGrandchild` (b).
- `TestElectronBreakawaySignalAndJobLifetimeMode` is unchanged.

Verification (w5090 sys-lock remote; no local `go test`):

- `go vet` and `GOOS=windows go vet` on wsdashboard, wsholdergo,
  holderhub, wsholder, childenv, wsext and cmd/ws-mcp: ok.
- `GOOS=windows go test -c` of each of those packages: ok.
- `go build ./...`: ok.
- `go test -short -count=1`:
  - wsholdergo, holderhub, wsholder, wsext, cmd/ws-mcp: ok.
  - `TestTestwaitRatchet` (wstestutil): ok.
  - wsdashboard: fails 4 tests that predate this change:
    `TestBoardTopicSkipKeepsHeadsAndSheets`,
    `TestScriptLineStartMetadata`,
    `TestSessionSwapAuditBootstrapComposer`,
    `TestSessionOverlayLayerScale`. They check frontend CSS/JS assets this
    range does not touch.
  - Every new and changed wsdashboard spawn test passes.
- `node --test desktop/test/daemon-launch.test.cjs`: 11 pass, 0 fail.

Not yet run (gate 2): the native Windows `*_windows_test.go` above, the
existing `spawn_electron_windows_test.go`, and the (f) smoke check
(Playwright/Chromium, a node `detached: true` child, and git/bash inside a
`wsholdergo` child, then a Job close). These need the Windows CI lane or an
owner-approved native Windows host. Rollout per Constraints: children get
`BREAKAWAY_OK` only from a new holder `BinaryHash` generation.

Lite review: two Important findings, both in the native (a)/(b) fixtures.
(a) terminated the Job before closing it; (b) let the escaped leaf exit on
pipe EOF. Both are fixed in 0f02c7b93. There are no Critical findings.
