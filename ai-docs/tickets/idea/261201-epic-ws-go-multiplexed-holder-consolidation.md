---
title: "Go 멀티플렉스 holder 통합: 세션·exec별 Python holder 30-60개를 데몬 수명 단위 단일 Go holder로 통합하고 엔드포인트 분리로 안전한 데몬 업데이트 보장"
related:
  261117-feat-ws-single-session-holder: "earlier single-holder design (Python, (17)=a/(19)=a, version coexistence (56)); candidate child whose Python decision (1960)=a supersedes - see Open Topics"
  261114-epic-ws-common-session-foundation: "current parent of 261117-feat-ws-single-session-holder; exec started with per-job holders under it"
  261112-research-ws-ade-desktop-shell-and-rename: "origin of (494)=a: port the holder to Go"
  261109-research-windows-code-signing-signpath: "Certum signing track a Go holder binary needs on V3 machines"
  261116-research-ws-holder-embeddable-python-v3: "interim Python-on-V3 experiment; superseded in direction by (1960)=a"
  261113-bug-ws-only-the-dashboard-daemon-runs-an-exe: "one-executable principle the Go holder packaging must respect"
  261120-research-ws-daemon-supervision-http-attach: "daemon supervision, kept separable from holder consolidation"
  261115-feat-ws-daemon-release-auto-update: "daemon swap path that the separated holder endpoint must survive"
  261127-bug-ws-cutover-floor-downgrade-startup-guard: "evidence that an old daemon ending live holders destroys active state"
  261117-research-ws-daemon-file-touch-map: "file-touch budget the exec path must shrink under"
  261119-epic-ws-daemon-sqlite-storage: "holders/<id>/ descriptor/exit/log files listed as daemon-side storage"
---

# Go multiplexed holder consolidation

Status: `idea/` epic, captured 2026-12-01 for continued discussion. Not
reviewed; no child ticket exists yet.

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
outlive daemon replacement. One long-lived, multiplexed process can do that for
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
- *What changes:* one Go holder per protocol version, instead of one Python
  holder per child, and a separate endpoint namespace for Go holders that old
  daemons' `Scan` never enumerates.

Consequence for existing work: `261117-feat-ws-single-session-holder`
Decision 1 ("one PC-wide **Python** holder process") conflicts with (1960)=a.
Its other decisions are not contradicted: in-memory exec output ring, version
coexistence with N-1 drain, holder listens / daemon dials. Decision 4 is
confirmed again by the owner's coexistence point above. All of these are
candidate inputs here. How that ticket is reconciled is an Open Topic.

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

- One Go holder process per daemon lifetime that multiplexes pipe and PTY
  children for every holder consumer kind (`lead`, `agent-worker`, `exec`,
  `terminal`, `pi-login`).
- A holder endpoint separate from the daemon's, so daemon update/reload
  re-attaches without interrupting running children.
- Migration of each consumer kind off per-process Python holders, and
  retirement of the Python holder once nothing launches it.
- The immediate terminal-holder leak fix, which is independent of the Go
  holder and ships first.

## Non-Scope

- `EphemeralPool` (holds no holder today).
- Daemon supervision and HTTP attach (`261120-research-ws-daemon-supervision-http-attach`).
- Daemon storage format (`261119-epic-ws-daemon-sqlite-storage`), beyond not
  adding new per-child files.
- The `ws/exec` tool surface itself.

## Child Tickets

None created yet. Proposed child workstreams, in tentative order (sequencing
is an Open Topic):

- Planned (A): **terminal holder leak / reap fix.** Stop or reap a terminal
  holder whose shell exited (by policy: on exit, after a grace, or when no
  viewer is attached), and make exited holders eligible for idle cleanup.
  Independent of the Go holder; ships on the Python holder.
- Planned (B): **Go multiplexed holder process and separated endpoint
  protocol.** The Go holder (launched once per daemon lifetime), its
  endpoint/namespace distinct from the v1 per-process holders, the
  multiplexed child protocol (spawn, write, resize, stop, output ring,
  replay-from-seq, exit), and daemon re-attach after a replacement.
  `261117-feat-ws-single-session-holder` is the candidate vehicle or input.
- Planned (C): **pipe-only consumers onto the Go holder:** `exec` first (largest
  spawn-burst win, in-memory output ring per `261117` Decision 2), then `lead`
  and `agent-worker`.
- Planned (D): **PTY consumers onto the Go holder via ConPTY:** `terminal` and
  `pi-login`, plus Certum code-signing alignment for the Go holder binary
  (`261109-research-windows-code-signing-signpath`), then retire `holder.py`.

## Cross-Child Decisions

- (1959)=b: multiplexed holder, not 1:1 per-process holders; endpoints
  separated so daemon updates never interrupt active children.
- (1960)=a / (494)=a: the multiplexed holder is Go and is launched once per
  daemon lifetime, never per command.
- The holder is the TCP server and the daemon is the client. The daemon
  launches or ensures the holder and dials it on a separated endpoint
  namespace. The holder never dials the daemon.
- On reload or restart the daemon actively discovers running holders and
  reconnects to them. The holder lifetime is not tied to the daemon process.
- Multi-version coexistence: the daemon attaches to each running holder with
  the protocol that holder speaks and lets older holders drain. New sessions
  and exec jobs go only to the newest Go holder. Existing v1 Python holders
  are drained the same way, over the N/N-1 protocol
  (`wsholder/holder.go:55-64`). No child forcibly replaces a live old holder.

## Completion Criteria

- Done: every holder consumer kind runs on the Go multiplexed holder; no code
  path launches a per-child Python holder; a daemon replacement re-attaches to
  the Go holder with children intact; terminal holders no longer accumulate
  after their shell exits.
- Dropped: the owner reverses (1959)=b or (1960)=a.
- Deferred: removing Python as a dependency for anything other than the
  holder.

## Open Topics for Continued Discussion

Not decisions; to be settled with the owner (new IDs only, above `(1979)`).

- **Endpoint separation and daemon-update handoff: remaining details.** The
  direction (holder serves, daemon dials), active discovery, and drain-style
  multi-version coexistence are settled above. Still open:
  - the discovery record for Go holders: a descriptor file in a separate
    directory, or a well-known endpoint;
  - the exact meaning of "ensure": a race-free single launch when two
    daemons start at once;
  - when an idle Go holder with no children exits;
  - how deep the coexistence window goes. Today's daemon accepts only N and
    N-1, so a holder two versions old would be unattachable;
  - how an old daemon is kept from ending holders it does not understand
    (cf. `261127-bug-ws-cutover-floor-downgrade-startup-guard`).
- **Fault isolation and restart recovery.** One process now owns every child:
  a holder crash kills all leads, workers, exec jobs and terminals. Options to
  weigh: per-kind holder processes (e.g. lead/worker vs exec vs PTY), a
  supervisor restart with what recovery semantics, and what the daemon shows
  the user.
- **Child-ticket sequencing.** Whether (A) ships immediately on its own;
  whether (B) re-parents and revises `261117-feat-ws-single-session-holder`
  (replacing its Python Decision 1) or absorbs it into a new child with the
  old ticket dropped.
- **Packaging vs the one-executable principle.** Whether the Go holder is the
  `ws` binary in a holder subcommand or a separate binary, given
  `261113-bug-ws-only-the-dashboard-daemon-runs-an-exe` and V3 behavior.
- **Windows local census / measurement.** Count holder processes by consumer
  kind on a real working PC, and measure exec spawn cost and V3 scan load
  before and after, to confirm the 30-60 figure and the terminal-leak share.
- **Compatibility tier.** Confirm the separated namespace/endpoint is T0 (old
  daemons ignore it) and decide whether anything justifies a T3 boundary.
