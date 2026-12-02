---
title: "Go 멀티플렉스 holder 통합: 세션·exec별 Python holder 30-60개를 Core·PTY 두 Go holder로 통합하고 엔드포인트 분리로 안전한 데몬 업데이트 보장"
related:
  261117-feat-ws-single-session-holder: "superseded Python single-holder design; scheduled to be dropped"
  261114-epic-ws-common-session-foundation: "current parent of 261117-feat-ws-single-session-holder; exec started with per-job holders under it"
  261112-research-ws-ade-desktop-shell-and-rename: "origin of (494)=a: port the holder to Go"
  261109-research-windows-code-signing-signpath: "SignPath signing and existing executable trust footprint"
  261116-research-ws-holder-embeddable-python-v3: "interim Python-on-V3 experiment; superseded in direction by (1960)=a"
  261113-bug-ws-only-the-dashboard-daemon-runs-an-exe: "one-executable principle the Go holder packaging must respect"
  261120-research-ws-daemon-supervision-http-attach: "daemon supervision, kept separable from holder consolidation"
  261115-feat-ws-daemon-release-auto-update: "daemon swap path that the separated holder endpoint must survive"
  261127-bug-ws-cutover-floor-downgrade-startup-guard: "evidence that an old daemon ending live holders destroys active state"
  261117-research-ws-daemon-file-touch-map: "file-touch budget the exec path must shrink under"
  261119-epic-ws-daemon-sqlite-storage: "holders/<id>/ descriptor/exit/log files listed as daemon-side storage"
sage-review-design: required
completed: 2026-12-03
---

# Go multiplexed holder consolidation

Accepted backlog epic, captured 2026-12-01. Child A is drafted below.

## Problem & Motivation

Every holder consumer today gets its own detached Python holder process: one
interpreter, one loopback TCP listener, one token/descriptor directory, and its
own pipe/PTY handles. On a working PC this accumulates to roughly 30-60 holder
processes (owner observation, not yet measured; see Open Topics). The cost is
worst on the `exec` path, where even a short synchronous `ws/exec` command
spawns a fresh Python holder: on Windows machines with AhnLab V3 every spawn
of Python plus its child is scanned, so bursts of exec calls become scan
storms.

The per-process model is the right isolation boundary for nothing the holder
actually needs: the holder's job is only to own pipes/PTYs, buffer output, and
outlive daemon replacement. Two long-lived, multiplexed processes can do that for
every consumer, provided daemon updates stay safe for active sessions.

## Confirmed Direction

- **(1959)=b, owner 2026-12-01:** go directly to a multiplexed holder
  architecture instead of 1:1 per-process holders. The per-process socket +
  Python holder + file/handle overhead is clearly excessive. Endpoints are
  separated so that a daemon update or reload stays safe and does not
  interrupt active sessions or workers.
- **(1960)=a, owner 2026-12-01:** build the multiplexed holder in **Go**,
  launched once per daemon launch/lifetime (not per command). This removes
  per-command Python spawn bursts and the V3 scan storms they cause.
- **(494)=a, owner 2026-11-13** (`261112-research-ws-ade-desktop-shell-and-rename`):
  port the holder from Python to Go. (1960)=a applies this direction to the
  multiplexed holder.
- **Connection direction: the holder is the TCP server, the daemon is the
  client (owner, 2026-12-01, relayed by the lead; no item ID).** The daemon
  launches the Go holder, or makes sure one is running, and connects to it as
  a client, on an endpoint/namespace separate from the daemon's own. The
  holder therefore does not depend on any particular daemon process. A daemon
  restart or upgrade drops only the client connection and reconnects, so live
  sessions and workers keep running.
- **Active discovery (owner, 2026-12-01, relayed; no item ID).** On reload or
  restart the daemon actively finds the holders that are already running and
  connects to them. Holders never phone home, and the daemon never waits for
  them to call in.
- **Multi-version holder coexistence (owner, 2026-12-01, relayed; no item
  ID).** When the holder protocol or binary changes incompatibly, the new
  daemon attaches to the older running holders over their older protocol. It
  keeps their existing sessions alive and lets them drain. New sessions and
  exec jobs go to a newly launched Go multiplexed holder that speaks the new
  protocol. Coexistence follows from server-holder plus active discovery: an
  old holder is just one more endpoint the daemon finds and dials with the
  protocol that holder reports.

**How this compares with today and with `261117` (verified 2026-12-01).**
The owner's model keeps today's direction and discovery style and changes
only the fan-out:
- *Direction: same as today.* `holder.py` already listens on loopback
  (`socket.create_server(("127.0.0.1", 0))`, `wsholder/holder.py:1319-1322`;
  accept loop at `:1451`) and records its port and token in
  `holders/<id>/descriptor.json`. The daemon dials it
  (`net.Dialer{Timeout: attachDialTimeout}`, `wsholder/client.go:241`).
- *Discovery: same as today.* After a restart, `Manager.Scan` reads the
  holders directory and attaches to every holder this daemon is not yet
  attached to (`wsholder/manager_scan.go:28-99`, per-entry `scanOne` at
  `:101-146`). This is active discovery, done per process.
- *Coexistence: today it is per process; the owner's model makes it per
  holder.* The daemon accepts protocol N and N-1 (`wsholder/holder.go:55-64`),
  so an older holder keeps being served. `261117` Decision 4 already set the
  same rule for a single holder: a new-version holder takes new children, the
  old-version holder serves its existing children over N-1 and exits at zero
  children, and the holder listens while the daemon dials. The owner's model
  matches Decision 4. It only replaces "Python" with Go and adds the separated
  namespace, so v1 Python holders and Go holders are discovered as different
  kinds.
- *What changes:* two Go holders (Core and PTY) per protocol version, instead of one Python
  holder per child, and a separate endpoint namespace for Go holders that old
  daemons' `Scan` never enumerates.

Consequence for existing work: `261117-feat-ws-single-session-holder`
Decision 1 ("one PC-wide **Python** holder process") conflicts with (1960)=a.
Its other decisions are not contradicted: in-memory exec output ring, version
coexistence with N-1 drain, holder listens / daemon dials. Decision 4 is
confirmed again by the owner's coexistence point above. These remain design inputs; that Python ticket is superseded and scheduled
to be dropped, with new Go children replacing its implementation scope.

## Current Holder Audit Summary

Codebase audit of `develop`, 2026-12-01. Citations verified against this
branch on the same date unless marked *audit-reported*.

| Consumer | Holders | Lifetime | Evidence |
|---|---|---|---|
| `lead` | 1 pipe holder per hosted lead | idle timeout 0 = never | `wsagent/profile.go:47-49,152-161` ("Lead profiles default to no idle stop") |
| `agent-worker` | 1 pipe holder per running worker | default 600s idle; `waiting`/parked workers hold no process | `wsagent/profile.go:49` `DefaultIdleTimeout = 600 * time.Second` |
| `exec` | 1 Python holder per `ws/exec` job, including short sync commands; async stop on completion | per job | `execjob/hosted.go:18-23` ("one holder per job") |
| `terminal` | 1 PTY holder per browser terminal | see leak below | `wsdashboard/terminals.go:250,264` |
| `pi-login` | temporary PTY holder | max 15m, 5m idle | `wsdashboard/account_pi_login.go:27-28,490` |
| `EphemeralPool` | none (runs the backend directly) | 5m idle | `wsagent/ephemeral_pool.go:35` |

Paths are under `agents-plugin-tool/internal/`.

**Exec per-job cost** (*audit-reported* list; the starred items were verified):
Python interpreter + child process; TCP listener + loopback socket*
(`wsholder/holder.py:1320-1323`); 3 pipe pairs; JobObject + IOCP*
(`holder.py:2050-2053`); script staging `MkdirAll` + `ReadFile`; holder dir
with `descriptor.json` / `holder.log` / `exit.json`, written through atomic
temp renames* (`holder.py:1425,1913`); an `exec-exits/<job>.json` exit copy*
(`execjob/hosted.go:74-76,889`); and 50ms polling (not located in
`execjob/hosted.go`; recheck before citing).

**Terminal accumulation (#1 leak candidate).** The terminal's exit event
handler only marks the terminal exited and forwards an `exit` frame to viewers
(`wsdashboard/terminals.go:371-380`); nothing stops the holder. The holder's
own 24h idle exit requires `attachment is None` (`wsholder/holder.py:1335-1341`),
so an exited-shell terminal holder that the daemon keeps attached is excluded
from idle cleanup and lives until the user closes the terminal. This is the most likely source of steady 30-60 holder accumulation.

**Compatibility surface.** The holder attach protocol is `v1`; the daemon
accepts N and N-1 (`wsholder/holder.go:55-64`). A Go multiplexed holder on a
separate namespace/endpoint that old daemons simply do not see is a T0
candidate; a change that makes old daemons refuse or break would be T3 (minor
bump, explicit owner approval). Final tiers are judged in the child tickets per
`ai-docs/manuals/release-compatibility.md`.

## Scope

- Two Go holders: Core for `lead`, `worker`, `exec`; PTY for `terminal`,
  `pi-login`. They survive daemon replacement and isolate PTY failures.
- A holder endpoint separate from the daemon's, so daemon update/reload
  re-attaches without interrupting running children.
- Migration of each consumer kind off per-process Python holders, and
  retirement of new Python holder spawning while permanently preserving legacy drain.
- The immediate terminal-holder leak fix, which is independent of the Go
  holder and ships first.

## Non-Scope

- `EphemeralPool` (holds no holder today).
- Daemon supervision and HTTP attach (`261120-research-ws-daemon-supervision-http-attach`).
- Daemon storage format (`261119-epic-ws-daemon-sqlite-storage`), beyond not
  adding new per-child files.
- The `ws/exec` tool surface itself.

## Child Tickets

Settled order (44)=a; each child is T0 transparent.

- A: `261201-bug-ws-terminal-holder-reap-on-exit` — independent Python
  terminal-holder reap hotfix; ships immediately before Go migration.
- B (planned): `ws-mcp holder serve --kind=core|pty`, Core implementation,
  separate `<cache>/holders-go/` namespace, race-free ensure, idle exit,
  discovery and reconnect protocol.
- C: `261202-feat-ws-holder-pipe-consumers-go-core-cutover` — migrate pipe
  consumers `exec`, `lead`, `worker` onto the Go Core holder through a
  dual-source adapter; legacy Python pipe holders become drain-only.
- D: `261202-feat-ws-holder-pty-consumers-go-cutover` — migrate PTY
  consumers `terminal`, `pi-login`; retire only
  spawning new `holder.py`. Permanently retain isolated legacy drain client
  and frozen regression tests. Use existing SignPath signing pipeline.

`261117-feat-ws-single-session-holder` is superseded and scheduled to be
dropped; it is not Child B's execution vehicle.

## Cross-Child Decisions

- (1959)=b: multiplexed holder, not 1:1 per-process holders; endpoints
  separated so daemon updates never interrupt active children.
- (1960)=a / (494)=a: the multiplexed holder is Go and is launched once per
  daemon lifetime, never per command.
- Each holder is the TCP server and the daemon is the client. The daemon
  launches or ensures the holder and dials it on a separated endpoint
  namespace. The holder never dials the daemon.
- On reload or restart the daemon actively discovers running holders and
  reconnects to them. The holder lifetime is not tied to the daemon process.
- Multi-version coexistence: the daemon attaches to each running holder with
  the protocol that holder speaks and lets older holders drain. New sessions
  and exec jobs go only to the newest Go holder. Existing v1 Python holders
  remain permanently drainable through their frozen legacy protocol client;
  today’s N/N-1 gate (`wsholder/holder.go:55-64`) does not limit that contract. No child forcibly replaces a live old holder.

- **(42)=a, owner 2026-12-01 — fault isolation:** two Go multiplexed
  holders: Core (`lead` + `worker` + `exec`) and PTY (`terminal` +
  `pi-login`). Reduce the observed 30–60 processes to 2 in steady state;
  older holders may temporarily coexist while draining. Isolate ConPTY/PTY
  crashes from leads and workers. Rejected: one process for every kind
  (shared PTY crash blast radius), and per-child holders (spawn/AV costs).
- **(43)=a — packaging:** subcommand in the existing single `ws-mcp`
  executable: `ws-mcp holder serve --kind=core|pty`. Preserve the updater,
  SignPath signing and V3 AV trust footprint. Rejected: a separately shipped
  holder executable and a new signing identity.
- **(44)=a — sequence:** A ships immediately as an independent T0 fix;
  then B (Core, separate namespace, race-free ensure, idle exit), C (pipe
  consumers), D (PTY consumers and end new Python spawning). Rejected:
  delaying A for Go consolidation or implementing the superseded Python
  single-holder ticket first.
- **Permanent legacy drain-only compatibility, owner directive:** D retires
  ONLY spawning new `holder.py`. Preserve daemon reattach/drain client
  logic for already-running legacy processes permanently, isolated in a
  drain-only module with frozen regression tests. Arbitrary version jumps
  must preserve live legacy sessions with zero-surprise upgrades. All A–D
  remain strictly **T0 transparent**. An empty legacy holder directory has
  zero runtime overhead. Rejected: N/N-1-only legacy retention, timed removal,
  killing live old holders, and compatibility floors requiring T3.
  The current N/N-1 implementation cited above is evidence of today's
  limitation, not the future legacy support contract.

## Completion Criteria

- Done: every holder consumer kind runs on the Go multiplexed holder; no code
  path launches a per-child Python holder; a daemon replacement re-attaches to
  the Go holder with children intact; terminal holders no longer accumulate
  after their shell exits.
- Dropped: the owner reverses (1959)=b or (1960)=a.
- Deferred: removing Python as a dependency for anything other than the
  holder.

## Open Topics for Continued Discussion

Remaining implementation details only; (42), (43), (44), permanent legacy
drain and the T0 requirement are settled above.

- Go discovery record schema, exact ensure coordination mechanism and idle
  timeout value are to be specified in Child B within the accepted namespace,
  race-free ensure and idle-exit contract.
- Future Go protocol coexistence details must preserve T0; the Python legacy
  path remains permanently drainable across arbitrary version jumps.
- Windows local census and before/after spawn cost and V3 scan measurements
  remain verification work; 30–60 is an owner observation.


## Resolution (2026-12-03)

All four child tickets are completed in .done/: 261201-bug-ws-terminal-holder-reap-on-exit (Child A terminal reap-on-exit), 261202-feat-ws-go-multiplexed-core-holder (Child B Go Core multiplexed holder service and discovery), 261202-feat-ws-holder-pipe-consumers-go-core-cutover (Child C pipe consumers onto Core and permanent legacy drain boundary), and 261202-feat-ws-holder-pty-consumers-go-cutover (Child D PTY consumers onto Go PTY holder, ending new production holder.py spawns, owner accepted (60)=ok). All epic completion criteria are met under T0 compatibility.
