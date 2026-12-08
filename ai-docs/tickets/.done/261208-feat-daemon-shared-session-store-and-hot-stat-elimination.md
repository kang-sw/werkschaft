---
title: "데몬 공유 sessionStore·Index 직결 및 핫패스 stat·held I/O 제거"
related:
  261128-refactor-ws-daemon-wake-driven-stat-invalidation: "prior daemon stat-reduction pass (done); its Constraint keeps deliveryGate's under-board-lock ReadRegistration re-read, which this ticket preserves, and it deferred whiteboard_nudges discoveryIdentity stats ((2001)=a), which Phase 1 picks up"
  261110-bug-ws-dashboard-daemon-read-storm: "prior immutable-entry cache (done); its Decision 6 kept held inbox entries uncached as mutable, which Phase 2 revises on the write-once evidence in wsinbox"
  261111-bug-ws-dashboard-daemon-idle-cpu-windows: "overlapping scope: its whiteboard-nudge discovery work (whiteboard_nudges.go discovery and identity reads) is the same hot path Phase 1 rebuilds; Phase 1 keeps its metadata-gated discovery cache, its coverage, and its uncached-authority-at-delivery rule, and its Phase 2 drops the discovery candidate once this ticket lands"
  261119-epic-ws-daemon-sqlite-storage: "the deferred T3 sessions/<key>/*.json -> wsmeta cutover belongs to this epic's direction; this ticket stays T0 and changes no store"
  261208-feat-wslive-model-evidence-append-only-ndjson-log: "sibling Axis 1 ticket (T1, (2936)=a); independent, lands in either order"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 709a8d2d89a8dfc6
sage-review-design-reviewed: 709a8d2d89a8dfc6
completed: 2026-12-09
---

# Daemon shared sessionStore and Index fast path, and hot-path stat and held I/O elimination

## Background

Live `file_io_site` telemetry (`wsstate.FileIOCounters`,
`agents-plugin-tool/internal/wsstate/file_io_counts.go:44-56`; the site is the
caller of the `wsstate` wrapper, `:19-28`) on native Windows with AhnLab V3
(daemon PID 71960, `develop @ 2e0fd3301f`) shows sustained hot-path
`stat`/open/read storms after the earlier SQLite migrations and the
`261128-refactor-ws-daemon-wake-driven-stat-invalidation` pass. All paths
below are relative to `agents-plugin-tool/`.

| Site | Live count | Driver |
|---|---|---|
| `wsstate/read_cache.go:39:stat` | 21,523 at T0+3.8m -> 111,257 cumulative (+39/5s) | every `ReadFileCached` call stats (`read_cache.go:37-67`): daemon secrets on every guarded request (`wsdashboard/access.go:98-104,141-151`, `localhost_auth.go:61-62`), read-only session-record loads (`mcp/session_layout.go:245-264`), config layers (`wsconfig/config.go:144`, `repo.go:78`, `transfer.go:43`), endpoint reads (`wsdashboard/endpoint.go:79`) |
| `mcp/whiteboard_nudges.go:142:stat` | 17,291 | `discoveryIdentity` (`:136-148`) on every poke (`discoverTarget`, `:362-385`) and twice per reread in `discoverRecord` (`:217`, after-read check `:251`), plus the 5-minute `discover` pass (`:265-348`, `:27`); `deliveryGate` (`:411-456`) also calls the uncached `identity()` (`:128-131`, `readRecordFile`) twice (`:412`, `:437`) and `ReadRegistration` twice (`:417`, `:441`) |
| `mcp/session_layout.go` reads | 10,090 | `readRecordFile` (`:225-238`, `wsstate.ReadFile` at `:229`) through unshared stores: `newSessionStore()` (`mcp/session_auth.go:254-256`) per MCP server (`mcp/process_env.go:294`), plus separate instances in `DashboardSessionSource` (`mcp/dashboard_sessions.go:1044`) and `AgentKeyStore` (`mcp/agent_keys.go:23`); `resolveSession` reads `key.json` twice per keyed call (`mcp/session_context.go:142-147`) |
| `wsdashboard/registry.go:345:stat` | 7,312 at T0+3.8m -> 17,253 cumulative (+42/5s) | `ReadRegistration` (`registry.go:340-379`) stats on every call, including daemon read-only callers that already hold the row in `Index` RAM |
| `wsstate/paths.go:305:stat` | 10,229 cumulative (+36/5s) | `buildRailViewWith` (`wsdashboard/pageview_rail_build.go:324-328`) calls `ParallelWorktreeMode` per worktree row, which runs `m.Resolve` -> `gitIdentity` (`.git` stat at `paths.go:305`) before it consults `parallelWorktreeCache` (`wsstate/parallel_worktree.go:69-85`) |
| `wsinbox:read_file` | +50/5s (~10/s) | `entryFiles.readHeldComplete` (`wsdashboard/entry_files.go:106-113`) rereads every held entry file on every call; its comments (`:16`, `:98-100`) claim held entries change in place, which `wsinbox` contradicts (`inbox_list.go:303-305`, `inbox_store.go:199-205,236-238`) |

The common root cause: every daemon-internal reader treats the file as the
source of truth on every call, while the daemon already holds the same facts in
RAM (`wsdashboard.Index`, its own writes, its own endpoint) or the files are
write-once. `ai-docs/manuals/performance.md` Rules 1 and 4 require memory as
the read source and no per-call `stat` on a held path.

Sibling: the second Axis 1 ticket
`261208-feat-wslive-model-evidence-append-only-ndjson-log` (T1; in `ready/`
at `77f7a623ee` on branch `impl/develop/ticket-wslive-model-evidence-ndjson`,
not yet merged into this branch) lands independently, in either order.

## Decisions

Owner decisions (settled):

- **`(2934)=a` - scope axis.** Tackle Axis 1 (daemon SQLite/stat/flat-file
  I/O structural cleanup) now. Axis 2 (heap/fragment analysis) waits for the
  5th daemon-reload pprof comparison.
- **`(2936)=a` - split and tier.** Axis 1 is two independent tickets: this one
  (Pure T0) and `261208-feat-wslive-model-evidence-append-only-ndjson-log`
  (T1). The full `sessions/<key>/{key,agenda,todos}.json` -> `wsmeta` SQLite
  cutover is T3: `wsmeta` opens with `PRAGMA locking_mode=EXCLUSIVE`
  (`internal/wsmeta/store.go:162`), which would lock out standalone
  `ws-mcp serve --stdio`, one-shot CLI, and older `0.55.x` binaries that still
  read and write the split files. It is deferred to a future `track/<minor>`,
  only if write I/O stays material after both Axis 1 tickets.
- **`(2937)=a` - shared store freshness.** Hosted sessions use RAM with
  immediate write-through to the split files. External writers (standalone
  `serve --stdio`, CLI, older `0.55.x` processes) stay visible through a short
  bounded TTL (2-5 s) or a `sessions/` directory-mtime fallback, never a
  per-request `stat`. Applied (T1): the bounded TTL, pinned at a 3 s default
  within 2-5 s; the directory-mtime fallback is rejected on the evidence in T1.

Technical decisions taken while verifying the sources (each states what it
replaces and why; reviewers may reopen any of them):

- **T1 - share the record cache, not the `sessionStore` struct.** A
  per-cache-root `sessionRecordCache` (RAM read-through, write-through from
  every in-process record write, per-key TTL revalidation per `(2937)=a`:
  default 3 s, pinned to 2-5 s, injectable clock) is injected into every
  `sessionStore` the daemon process builds: every in-daemon
  `NewServerWithOptions` call (`cmd/ws-mcp/proxy.go:307`,
  `cmd/ws-mcp/hosted_cli.go:113`, which serves `ProxyModeCLI` and writes
  todo/agenda parts, `cmd/ws-mcp/dashboard_mini.go:53`,
  `mcp/hosted_render.go:72`, `mcp/lead_mail.go:82`), plus
  `NewDashboardSessionSource`, `NewWhiteboardNudges`, and `NewAgentKeyStore`.
  An in-daemon store left on its own cache would write behind the shared one
  and serve a stale record for up to a TTL window. Only the out-of-daemon
  standalone server (`cmd/ws-mcp/main.go:101`) stays uncached.
  Rejected: a top-level `sessions/` directory-mtime check - an atomic
  `key.json` replace changes the mtime of `sessions/<key>/`, not of
  `sessions/`, and `261111-bug-ws-dashboard-daemon-idle-cpu-windows`
  `## Decisions` already rejects a directory-only stamp as change evidence
  (it misses in-place writes).
  Rejected: one literal shared `*sessionStore` - each MCP server binds
  per-server fields on its store (`doStates = s.existingDoStateStores`,
  `boards` only when `BoardOwner`, `cacheHome` from the caller's environment,
  `mcp/process_env.go:294-305`), and proxy connections resolve their cache
  root from each caller's hello (`cmd/ws-mcp/proxy.go:319-330`), so one struct
  cannot serve every connection. The touch guard (`lastTouched`,
  `mcp/session_auth.go:224-227`, `session_layout.go:604-618`) moves into the
  shared cache, so a new connection no longer re-stats activity marks
  another connection already touched.
  The TTL bounds only writers the daemon cannot hear. A daemon wake signal
  for a session is authoritative: `DashboardSessionSource.invalidateSession`
  (`mcp/dashboard_sessions.go:989-1006`, the `/nudge` path) and
  `ForgetSession` (`:1012-1028`) evict the shared-cache entries of the
  affected keys (`src.byReply[reg.ReplyID]`) together with the `src.records`
  entries they already drop, so an external write followed by a nudge is read
  afresh at once, as `261128-refactor-ws-daemon-wake-driven-stat-invalidation`
  established, instead of after the TTL.
- **T2 - `deliveryGate`'s under-lock revalidation keeps a file-validated
  read.** The initial reads (`identity()` at `whiteboard_nudges.go:412`,
  `ReadRegistration` at `:417`) move to the shared cache and `Index`; the
  `eligible()` closure's re-checks (`:437`, `:441`) stay exactly as today:
  `:437` on the uncached, sharing-violation-retrying `readRecordFile`
  (`mcp/session_layout.go:225-238`), and `:441` on `ReadRegistration`.
  Reason: `261128-refactor-ws-daemon-wake-driven-stat-invalidation`
  `## Constraints` forbids replacing that re-read with `Index` memory
  (external `ws-mcp` writers, PID/`EndedAt` safety), and
  `261111-bug-ws-dashboard-daemon-idle-cpu-windows` keeps authority uncached
  at delivery. The initial reads are pre-lock evidence, not authority: since
  261128's lock-order-safe lazy gate, `deliveryGate` is built only for a board
  that exists and has a due notice or unblocked item, and `eligible()` decides
  under the board lock. A stale initial read is fail-closed (the `:441`
  comparison against `reg` fails and the board retries at recovery cadence,
  `:544-551`), so only the initial reads can safely move.
  Rejected: `ReadFileCached` or `wsstate.ReadFileOnce` at `:437` - on Windows a
  concurrent `key.json` replace can surface as a sharing violation that
  `readRecordFile` retries; failing closed there would push the nudge to the
  retry at `n.interval` (`:544-551`; the 30 s `whiteboardReconcileInterval`,
  `:23`) for no I/O gain on a path that runs once
  per due board.
  Rejected: routing `:441` through `Index` - reverses a confirmed decision
  without new evidence; reopening it is a policy item for the owner.
- **T3 - daemon secrets: bounded revalidation, not a daemon-lifetime cache.**
  `readSecretState` (`wsdashboard/access.go:141-151`) reads `lan-token` and
  `localhost-secret` (`access.go:60`, `localhost_auth.go:21`), not the wscred
  credential file. `ApplyCredentialChange` (`credential_routes.go:241-292`)
  serializes only wscred credential writes under `dashboard.lock`; it never
  writes these secrets. Their documented contract is "deleting the file
  rotates the token without a daemon restart" (`access.go:81-83`,
  `localhost_auth.go:58-60`). So: serve from RAM seeded at `StartDaemon` and
  updated by the daemon's own mint (`persistedSecret`, `access.go:107-121`),
  revalidated by at most one `stat` per secret per 2 s window (fake-clock
  seam). This changes the revocation latency of an external deletion or
  replacement from "the next request" to "within 2 s": a bounded T0
  trade-off (no file, format, or route changes; an old daemon and a new one
  both honor delete-to-rotate, the new one up to 2 s later). The comments
  that promise next-request rotation change in the same commit:
  `access.go:81-83` (`lanToken`), `:92-97` (`persistedSecret`), `:125-136`
  (`readSecret`), and `localhost_auth.go:58-60` (`localhostCookieValue`,
  "rotates the cookie immediately"). Rejected: zero-`stat` daemon-lifetime
  cache - silently breaks delete-to-rotate.
- **T4 - `ReadEndpoint` bypass at hot in-daemon call sites only.**
  `ReadEndpoint` itself (`endpoint.go:76-88`) stays file-backed, because
  `removeEndpointIfOwned` (`endpoint.go:150`) and the ensure/replace flow
  (`ensure.go:203,296,305,375`) read it to detect a successor daemon. The
  per-call readers that run inside the daemon's proxy servers
  (`mcp/worker_forward.go:30`, `mcp/dashboard_sessions.go:833`,
  `mcp/session_hire.go:87`, `mcp/session_call_user.go:144`,
  `mcp/dashboard_config.go:47`, `wsdashboard/meta_client.go:48`) take the
  daemon's own `d.endpoint` (`daemon.go:389`, `Daemon.Endpoint()` at
  `daemon_runtime.go:319`) through a server option when present, and fall back
  to `ReadEndpoint` outside the daemon.
- **T5 - no new `/meta/*` route here.** `(2937)=a` allows (does not require)
  `DirectStdio`/`DirectCall` processes to route through `/meta/*`. The daemon
  serves only `/meta/agent-record`, `/meta/hosted-descendant`,
  `/meta/unregister-check`, `/meta/prune` (`wsdashboard/meta_routes.go:19-22`);
  a session-record route would be a new wire surface with old-daemon fallback,
  outside a Pure T0 ticket. Direct processes keep their current file reads
  unchanged.
- **T6 - TTL relaxations are daemon-only opt-ins.** The `wsconfig` TTL and the
  `gitIdentity` TTL are switched on by the daemon at startup, following the
  `wsmailbox.EnablePersistent()` precedent (`cmd/ws-mcp/dashboard.go:129`).
  Standalone `serve --stdio`, CLI, and tests keep today's stat-per-call
  behavior. Rejected: process-wide TTL - relaxes freshness in processes that
  never asked for it (the same reason `261128` scoped its `wsinbox` fallback to
  the daemon polling site).
  Even with the opt-in, the `wsconfig` TTL serves read-only resolution only.
  A read made while a config file lock is held, or inside a
  `StructuredPrecondition` (`wsconfig/structured.go:125-129`), bypasses the
  TTL and reads the file, as Prior Decision `cae01a2c` requires ("config
  update under lock keep uncached reads"). The concrete case:
  `SetStructuredIf` (`structured.go:135-197`) takes the Global lock before a
  Project-scope `agent.tier_routing` write (`:163-175`), and the precondition
  `CheckProjectTierRoutingWrite` (`wsconfig/tier_routing.go:1084-1085`,
  wired from `mcp/config_tier_routing.go:138-153`) reads Global through
  `LoadTierRoutingRevision`; a TTL-served Global there would validate the
  Project write against a Global value another writer already replaced under
  that lock. `rewriteLocked` (`wsconfig/config.go:903-917`) already reads its
  own target with `wsstate.ReadFileOnce` and is unaffected.
- **T7 - in-process registration write-through.** `WriteRegistration` /
  `RemoveRegistration` (`wsdashboard/registry.go:451`, `:493`) notify an
  optional in-process listener that the daemon's `Index` installs, so every
  in-daemon writer reaches `Index` RAM before any RAM-first reader trusts it.
  This includes `persistHolderExit`, which runs inside the daemon
  (`cmd/ws-mcp/dashboard.go:921`), not in an external process.
  Out-of-process writers keep converging through the `Index`'s existing
  nudge/refresh paths (`Index.Nudge`, `index.go:468-484`; `Index.Refresh`,
  `:322`).
  - **Prune coverage.** The in-daemon prune (`Daemon.PruneRegistrationsFor`,
    `wsdashboard/meta_routes.go:247-258`, serving `/meta/prune` and the cache
    GC at `cache_gc.go:549`) deletes whole session directories through
    `removeSessionDir = os.RemoveAll` (`meta_routes.go:324-325`), never
    through `RemoveRegistration`, and today only schedules an asynchronous
    `d.index.Reread(replyID)` afterwards (`:306-308`; `Index.Reread`,
    `index.go:490-493`). Its `afterRemove` callback must notify the same
    listener (a remove) synchronously, before `Reread` is scheduled, so no
    RAM-first reader sees a pruned row. The package-level
    `PruneRegistrations` (`registry.go:523-560`) stays untouched (legacy tests
    extract it by AST, `meta_routes.go:327-329`).
  - **Ordering.** Every indexed row carries a monotonic per-row sequence.
    The listener stamps each in-process write or remove with the next
    sequence; an `Index` disk read records the row's sequence when it starts
    and applies its result only if no listener event advanced that row since.
    A sweep that read the file before an in-process write therefore cannot
    overwrite the newer listener row (or resurrect a removed one).
- **T8 - held inbox entries are write-once (supersedes
  `261110-bug-ws-dashboard-daemon-read-storm` Decision 6).** That decision kept
  held entries uncached because they "change". Since `c801da2bb`
  (2026-11-15, "feat(wsinbox): hold every send as its own message in two
  queues") every send is its own held entry, `Steer` writes a fresh name, and
  a refused steer restores the same bytes under the same name
  (`wsinbox/inbox_store.go:199-205,236-292`; `inbox_list.go:303-305`). No
  supported `0.55.x` binary predates `c801da2bb`, so no live writer edits a
  held entry in place. Held entries therefore get a name-keyed cache
  (Phase 2). Not superseded: `runner-claims/` stay mutable (`## Constraints`).

## Constraints

- **Compatibility: Pure T0** (`ai-docs/manuals/release-compatibility.md`,
  tier table lines 62-66). No on-disk schema, file layout, wire route, hello
  field, or tool surface changes. Every change is an in-process cache, a
  shared instance, a read routed to RAM the daemon already holds, or a bounded
  revalidation. Old and new binaries read and write the same files
  identically:
  - **Registrations.** Writers replace the file whole under
    `LockRegistration` (`registry.go:189`, `WriteRegistration` `:451`). All
    `LockRegistration`-guarded read-modify-write paths keep `ReadRegistration`
    unchanged: `persistHolderExit` (`cmd/ws-mcp/holder_exit.go:24-79`),
    terminal takeover (`wsagent/handoff.go:135-149`), closed-row repair
    (`wsagent/runner_registration.go:22-28`), `dashboardWriteRow`
    (`mcp/dashboard_sessions.go:510-527`), config proposals
    (`wsdashboard/config_proposals.go:96-101`), the hosted login guard
    (`mcp/hosted_login.go:140-149`), and external-session `Index.Nudge`
    (`index.go:468-484`) / `Refresh`.
  - **Standalone `ws-mcp serve --stdio`** (`cmd/ws-mcp/main.go:80-121`,
    `DirectStdio: true` at `:105`) builds its own `Server` and its own
    `sessionStore`; nothing here changes its code path (T5, T6). Its record
    writes still use the per-key record lock and atomic per-part replace
    (`mcp/session_auth.go:189-193`), which the daemon observes within the
    `(2937)=a` bound.
  - **`runner-claims/`.** `RecordCronClaim` (`wsinbox/inbox_claim.go:133-180`)
    rewrites a claim in place through `AtomicReplaceFile` (`:177`), so
    `readClaimed` (`wsdashboard/entry_files.go:120-122`,
    `PendingClaimsWithin`) keeps its mtime/identity validation unchanged.
    Only held entries (write-once) gain a name-keyed cache.
  - **Config.** The CAS writer re-reads under its lock and refuses a stale
    revision (`wsconfig/transfer.go:83-87`), so a TTL-stale read at most
    yields `ErrConfigStale`, never a lost write. Reads under a config lock and
    inside a `StructuredPrecondition` never use the TTL (T6).
  - **Older `0.55.x` / external writers** of session records, config, and
    registrations become visible within the stated bound (2-5 s session
    records, <= 2 s config, `Index` refresh for registrations), and they read
    files the new daemon wrote exactly as before.
- **Performance** (`ai-docs/manuals/performance.md` Rules 1, 4, 7 and
  `## Measuring`): decide by `FileIOCounters` site counts per user action, with
  Windows as the baseline; no new per-call `stat` in another form (no new
  `SameFile` check on the hot path).
- **Testing** (`ai-docs/manuals/testing.md` `## Synchronization and
  measurement`): TTL and convergence tests use injected clocks (Category B);
  no real-time sleeps as failure windows. Race tests run under `-race` on the
  `w5090` remote lane per the worker notes.
- **MCP** (`ai-docs/manuals/ws-mcp.md`): `internal/mcp` changes keep the
  `resolveSession` refusal and error ordering
  (`mcp/session_context.go:156-160`) and the activity-touch semantics.
- **Shipped surface** (`ai-docs/manuals/shipped-surface-boundary.md`):
  daemon-internal only; no playbook, tool description, or agent-facing string
  changes are expected. If one becomes necessary, that manual applies.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

## Prior Decisions

- 261128-refactor-ws-daemon-wake-driven-stat-invalidation (2026-11-28, Constraints): "Do not replace `deliveryGate`'s `ReadRegistration` with `Index` memory, and keep its re-read under the board lock" — bearing: constrains
- 261110-bug-ws-dashboard-daemon-read-storm (2026-11-10, Decisions): "Held (not drained) inbox entries and the snapshot keep being read each time, since they change." — bearing: constrains
- dac4922e (2026-12-06, commit): "Independent review found that skipped per-file read failures were cached indefinitely under an unchanged inbox generation." — bearing: constrains
- cae01a2c (2026-11-17, commit): "Read-modify-write paths (mutateRecord*, config update under lock, whiteboard_store) keep uncached reads; only read-only loads use the cache" — bearing: constrains
- 09b7e0b8 (2026-11-29, commit): "Plain key = shortHash(canonicalPath(folder)) laid out as a main checkout (ProjectKey == WorktreeKey), per (1896)." — bearing: constrains
- 2702dad6 (2026-11-27, commit): "Hosted daemon servers inject AgentRecordReader directly (zero loopback or disk I/O)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/session_layout.go, session_context.go, whiteboard_nudges.go; internal/wsdashboard/entry_files.go, registry.go, index.go, access.go; internal/wsconfig/; internal/wsstate/paths.go, parallel_worktree.go; cmd/ws-mcp/proxy.go and daemon wiring |
| scope.surface | cross-module | Cache injection and write-through cross mcp, wsdashboard, wsconfig, wsstate and cmd/ws-mcp; existing ServerOptions and Index.Session are package boundaries, without a new wire route |
| scope.new_public_symbol | yes | Phase 1 requires cache injection through ServerOptions and constructors across cmd/ws-mcp and internal/mcp; Phase 3 requires daemon opt-in APIs across packages; exact names remain implementation choices |
| scope.new_type_contract | yes | T1 per-cache-root sessionRecordCache and Phase 1 constructor/options injection; T7 registration write/remove listener; fake-clock and bounded TTL contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/whiteboard_nudges_test.go#L264; whiteboard_nudges_io_test.go; internal/wsdashboard/entry_files.go#L22-L26 test counters; cmd/ws-mcp/holder_exit_test.go; new test-file placement is not required by the phases |
| complexity.reuse_points | confirmed | At source base 2e0fd3301f: internal/mcp/session_layout.go#L240-L264 stat-validated read-only reader; internal/wsdashboard/index.go#L966-L981 RAM lookup; entry_files.go#L56-L96 drained cache; internal/wsinbox/inbox_list.go#L303-L308 held immutability; internal/wsstate/parallel_worktree.go#L16-L42 cache |
| complexity.side_effect_risk | high | Shared write-through caches and TTL invalidation alter daemon-wide freshness and concurrency across multiple stores and externally written files |
| risk.correctness | high | Session identity and touch serialization, ownership revalidation and registration listener ordering must remain coherent during concurrent writes and replacement |
| risk.fit | moderate | Existing caches and Index fit the route, but per-cache-root sharing must preserve per-server doStates, boards and cacheHome bindings in internal/mcp/process_env.go#L294-L305 |
| risk.test | high | Requires deterministic clock, I/O-count, cross-process convergence and race coverage plus Windows syscall acceptance; historical live telemetry cannot be reproduced from the tree |
| risk.security_or_contract | high | Secret deletion/rotation freshness changes in internal/wsdashboard/access.go#L81-L104; deliveryGate identity and PID safety in internal/mcp/whiteboard_nudges.go#L411-L456 must survive cached initial reads |

## Phases

### Phase 1: Shared daemon session-record cache and WhiteboardNudges direct discovery/gating

Goal: one RAM copy of each session record per cache root inside the daemon,
shared by every proxy MCP server, `DashboardSessionSource`,
`WhiteboardNudges`, and `AgentKeyStore`, with no per-request `stat`.

1. **Shared `sessionRecordCache` (T1, `(2937)=a`).**
   - Key: cache root (`wsstate.CacheRoot`, as `sessionStore.dirs`,
     `mcp/session_layout.go:176-193`). Values: parsed `key.json` / part
     records, plus the legacy-vs-split resolution.
   - Read-through: a miss loads once through `loadRecordWith`
     (`session_layout.go:270-272`). Write-through: every in-process write
     (`writeParts`, `:363`; the mint/ensure claim paths) updates or drops the
     entry under the same record lock, before the lock is released.
   - External-write visibility: a per-key TTL, default 3 s, pinned to
     2-5 s, injectable clock; at most one revalidation per key per window,
     never one per request. No top-level `sessions/` directory-mtime check
     (T1).
   - Wake eviction: `DashboardSessionSource.invalidateSession`
     (`mcp/dashboard_sessions.go:989-1006`) and `ForgetSession`
     (`:1012-1028`) evict the shared-cache entries of every key in
     `src.byReply[replyID]`, so the authoritative `ReadSession` that follows
     a nudge reads the file at once (T1).
   - Wiring (T1): the daemon creates the cache once per cache root and passes
     it, via `ServerOptions`, to every server it builds:
     `cmd/ws-mcp/proxy.go:307`, `cmd/ws-mcp/hosted_cli.go:113`,
     `cmd/ws-mcp/dashboard_mini.go:53`, `mcp/hosted_render.go:72`,
     `mcp/lead_mail.go:82`; and to `NewDashboardSessionSource`
     (`cmd/ws-mcp/dashboard.go:124`), `NewWhiteboardNudges` (`:304`), and
     `NewAgentKeyStore` (`cmd/ws-mcp/dashboard_runner.go:54`). Only the
     standalone `serve --stdio` server (`cmd/ws-mcp/main.go:101`), outside
     the daemon, is built without it and keeps today's behavior.
   - `DashboardSessionSource` already caches record files
     (`src.records`, `mcp/dashboard_sessions.go:1056-1064`): that cache reads
     through the shared one, or is replaced by it, so one RAM copy remains.
   - Read-modify-write paths keep reading afresh under the record lock
     (`readRecordFileCached` comment, `session_layout.go:240-244`).
2. **One `key.json` read per keyed call.** `resolveSession`
   (`mcp/session_context.go:139-148`) reads identity through `inspect` and
   then calls `readStateWithError` only for its activity touch. Replace the
   pair with one serialized read (under `s.mu`, as
   `readStateWithError` at `mcp/session_state.go:719-733`) that yields both the
   identity and the touch. This keeps the guarantee the comment at `:139-141`
   states (a concurrent `key.json` writer cannot hide behind the touch
   throttle).
3. **`WhiteboardNudges` on the shared cache.**
   - Pokes: `discoverTarget` (`whiteboard_nudges.go:362-385`) resolves the
     poked `t.key` from the shared cache instead of `discoverRecord`'s
     per-poke `discoveryIdentity` stat (`:136-148`, via `listedIdentity`
     `:171-177`) and its after-read re-stat (`:251`). Where a ReplyID must map
     to keys, the source is `DashboardSessionSource.byReply`
     (`mcp/dashboard_sessions.go:922`) or the shared cache, not `Index`:
     a `wsdashboard.Registration` carries only `ReplyID`, not the ws key.
   - Discovery: the 5-minute pass (`discover`, `:265-348`;
     `whiteboardNudgeRecoveryInterval`, `:27`) keeps its
     `ReadDir(sessions/)` + `ReadDir(keys/)` listings (`:275-276`) and its
     per-key `splitDirStamp` gate (`:191-203`, `:209-216`) with the
     `nudgeFullValidateInterval` bound (`:189`) as the external-writer and
     foreign in-place-edit backstop. Each identity it verifies or rereads
     feeds the shared cache (entry plus its per-key stamp), so the next poke
     on that key is served from RAM.
   - Preserved from `261111-bug-ws-dashboard-daemon-idle-cpu-windows`
     Phase 1: split-over-legacy precedence (`:133-135`), collision
     suppression (`nudgeSuppressCollisions`, `:352-358`), the quiet-period
     rule (`:73-75`) and same-size replacement handling, and
     no-resurrection of a deleted key; a key whose record the cache cannot
     vouch for is not scheduled. Once this phase lands, 261111's Phase 2
     ranks the remaining candidates without whiteboard-nudge discovery.
   - `deliveryGate` (`:411-456`) per T2: initial `identity()` (`:412`) from
     the shared cache, initial registration (`:417`) from `Index.Session(id)`
     (fallback `ReadRegistration` for an un-indexed session); `eligible()`
     keeps `:437` on the sharing-violation-retrying `readRecordFile` and
     `:441` on `ReadRegistration`. `agents.Get` stays before the board lock
     (`:428`), and the gate stays lazy (built only for a due board, per
     `261128`).

Verification:
Syscall assertions in this phase sum `FileIOCounters` over all sites, not
one file's sites, so I/O moved into another wrapper or file still counts.

- `FileIOCounters` test: N daemon-built servers of every wired kind (proxy,
  hosted CLI, mini catalog, hosted render, lead mail) resolving the same keys
  produce one `key.json` read per key per TTL window in total, not N; a keyed
  tool call makes one `key.json` read, not two; a write through any one of
  them is served to the others from RAM with zero further reads.
- Wake acceptance test (fake clock, clock not advanced): an external
  `key.json` replace, then `/nudge` (`invalidateSession`), makes the next
  `ReadSession` read the file and the session fingerprint change at once,
  without waiting out the TTL; `ForgetSession` likewise drops the entry.
- `WhiteboardNudges` test: a poke over K split keys already cached and
  unchanged makes zero file I/O in total; a 5-minute pass over unchanged
  split keys makes no key-file `stat` or read beyond its directory listings
  (the `splitDirStamp` gate) and leaves those keys cached for the next poke;
  existing invariants keep passing
  (`TestWhiteboardNudgeRevalidatesImmediatelyBeforeEnqueue` in
  `whiteboard_nudges_test.go`, and the `internal/mcp/whiteboard_nudges*_test.go`
  suites: `_io`, `_cache`, `_filetouch`, `_burst`, `_cooldown`, `_reconcile`),
  including 261111's same-size replacement, quiet-period, legacy-precedence,
  collision, and no-resurrection coverage.
- Convergence test (fake clock): an external `key.json` replace (separate
  `sessionStore` without the shared cache, standing in for `serve --stdio`) is
  observed by the daemon cache within one TTL window, and no earlier read
  serves a torn record.
- `go test -race` over `./internal/mcp/...` on the remote lane.

### Result (ed5d66d4e) - 2026-12-09

Commits: 3ceac6685, 396c7e4af, 69fbe9281, ed5d66d4e (review fix).

- **Shared cache (item 1).** `internal/mcp/session_record_cache.go` adds
  `SessionRecordCaches`, one `sessionRecordCache` per cache root:
  - Single-flight read-through.
  - Write-through under the record lock.
  - Per-path sequence fences: a slow load cannot overwrite a newer write or
    forget.
  - Only `NotExist` results are cached as negatives.
  - TTL 3 s, clamped to 2-5 s, injectable clock.
  - Shared touch guards.
  - A reply-ID -> keys reverse index (Sage note a), so `invalidateSession` /
    `ForgetSession` also evict keys minted after the dashboard's last scan.
    Review fix ed5d66d4e indexes a path when its load *starts*, so a wake
    during a first load fences that load instead of letting stale bytes
    publish with a fresh TTL.
- **Wiring.** One registry is built at daemon setup
  (`cmd/ws-mcp/dashboard_session_records.go`) and bound to: proxy, hosted
  CLI, mini catalog, hosted-render callbacks, lead mail,
  `DashboardSessionSource`, `WhiteboardNudges`, and `AgentKeyStore`.
  Standalone `serve --stdio` stays unshared. Locked read-modify-write paths
  keep fresh reads.
- **One read per keyed call (item 2).** `resolveSession` takes identity and
  the activity touch from one serialized read under `s.mu`.
- **WhiteboardNudges (item 3).**
  - Pokes resolve through the shared cache's `loadRecordWith`.
  - A cached negative is evicted and re-resolved once before a known identity
    is discarded (Sage note b), so a stale negative cannot hide an external
    create, and a true delete still cannot resurrect a key.
  - Discovery keeps its two listings, the `splitDirStamp` gate, the
    full-validate bound, the quiet period, the same-size replacement rule, and
    collision handling, and feeds the shared cache.
  - `deliveryGate`'s initial identity comes from shared RAM. `eligible()`
    keeps the uncached, sharing-violation-retrying identity read and a fresh
    registration re-check. `agents.Get` stays before the board lock.

Verification (all Go runs with every `WS_*` variable stripped):

- Fake-clock tests count `FileIOCounters` across all sites:
  - 13 warm split-key pokes do 0 file operations.
  - An expired-TTL unchanged recovery does exactly 2 directory listings, and
    later pokes stay I/O-free.
- Wiring tests assert the same registry pointer across every daemon-built
  consumer.
- Channel-controlled wake tests: wake after a load (DashboardWakeAndNewKey),
  and wake during a first load / after a forget (ed5d66d4e). Both see the
  external replacement without advancing the clock.
- Focused mcp `-race` selectors pass. Native and `GOOS=windows` vet pass, and
  `TestTestwaitRatchet` passes.
- Full `./internal/mcp` (no `-short`, 30 m timeout): 27 failing names, all
  within the 29-name pre-existing macOS baseline; no added names.

Decisions:

- Only the record cache is shared. Per-server board, do-state, and
  caller-env bindings stay per server.

Omitted:

- The remote-lane `go test -race ./internal/mcp/...` was not run. Local
  `-race` selectors were run instead.

### Phase 2: Daemon `ReadRegistration` -> `Index.Session(id)` fast path and immutable held-entry cache

Goal: daemon read-only registration lookups come from `Index` RAM; held inbox
entries are parsed once per name.

1. **Write-through first (T7).** Add the in-process write/remove listener on
   `WriteRegistration` / `RemoveRegistration` (`registry.go:451`, `:493`) and
   install it from the daemon's `Index`, so every in-daemon writer, including
   `persistHolderExit` (`cmd/ws-mcp/dashboard.go:921`), updates the indexed
   row before RAM-first readers trust it. The in-daemon prune's
   `afterRemove` (`wsdashboard/meta_routes.go:298-309`) reports each pruned
   row to the listener synchronously, and every indexed row carries the
   monotonic per-row sequence that keeps a disk read begun before a listener
   event from overwriting the newer row (T7).
2. **Route read-only daemon callers through `Index.Session(id)`**
   (`index.go:966-981`), falling back to `ReadRegistration` only when the
   session is not indexed:
   - `WhiteboardNudges.deliveryGate` initial read (`whiteboard_nudges.go:417`)
     only, per T2.
   - `Daemon.guideOwnerLive` (`wsdashboard/daemon_guide.go:322`).
   - `handleHiringFlag` (`wsdashboard/session_hire_routes.go:164`).
   - `Index.readError` (`index.go:926-938`, read at `:933`) once
     `Index.Loaded()` (`:382`): the `readErrors` map already carries pending
     failures, and the comment at `:923-925` scopes the fresh read to
     requests before the first successful sweep.
   - `dashboardTouch`'s pre-write `Hosted` probe
     (`mcp/dashboard_sessions.go:416-421`, read at `:418`) for servers the
     daemon builds, through an injected registration lookup. This branch runs
     for proxied terminal sessions, not hosted ones (hosted keys return at
     `:387-390`), and repeats on every call until this server writes the row
     (for example, a dashboard-disabled session). `Hosted` rows are written
     only by the daemon, so the indexed row is authoritative for this probe.
     Standalone servers keep `ReadRegistration`.
   - `Index` live-only passes (`RereadLive`, `index.go:508-520` ->
     `readAndApplyLaneLocked`, read at `:766`) for sessions the daemon's runner
     owns (`OwnedLive`, `index.go:185-189`; wired at
     `wsdashboard/daemon_start.go:417`): reuse the indexed registration, which
     T7 keeps current. Full passes and non-owned sessions still read the file.
3. **Unchanged on purpose:** every `LockRegistration`-guarded path listed in
   `## Constraints`; `deliveryGate`'s `:441`; `Index.Nudge` / `Refresh` for
   external sessions; `config_proposals.go:89` (its pre-lock read is
   immediately re-checked under the lock at `:101`, so it may optionally use
   `Index` but gains nothing material).
4. **Held-entry cache (T8).** In `entryFiles` (`wsdashboard/entry_files.go`),
   replace the stale comments (`:16`, `:98-100`) and make
   `readHeldComplete` (`:106-113`) mirror `readDrainedComplete` (`:56-96`).
   Plumbing: `readHeld` / `readHeldComplete` (`:101-113`, today `(dir)` only)
   gain a `replyID` parameter, as `readDrained(replyID, dir)` (`:49`) already
   has, every caller passes it, and the name-keyed cache sits in
   `sessionFiles` beside `drained` (`:29-31`). Rejected: a map on
   `entryFiles` keyed by inbox directory - `drop(replyID)` (`:134-145`) could
   not find it, so it would outlive the session. Then:
   list held names (the existing `wsinbox` listing), read only names not
   already cached (`wsinbox.ReadHeld`, `inbox_list.go:303-308`), keep
   unreadable names retryable (`complete=false`), keep `Interrupt` filtering
   and `queueRecords` ordering identical to `wsinbox.HeldComplete`
   (`inbox_list.go:272-284`), and drop names that left the listing. The cache
   lives in the per-session `sessionFiles` and is dropped with it
   (`entry_files.go:134-145`). `heldReads` keeps counting calls, and a new
   counter seam counts actual entry-file reads. `readClaimed` (`:120-122`)
   stays mtime/identity-checked (see `## Constraints`).

Verification:
- `FileIOCounters` test: with K indexed sessions, the routed callers produce
  zero `registry.go:345:stat` sites; an un-indexed session still takes one
  `ReadRegistration`.
- Write-through test: a `persistHolderExit`-style locked write in the daemon
  process is visible through `Index.Session` immediately, with no file read.
- Prune test: a session pruned through `Daemon.PruneRegistrationsFor` is
  absent from `Index.Session` as soon as the call returns, before the
  scheduled `Reread` runs.
- Ordering race test (`-race`, injected read seam): an `Index` disk read that
  starts before an in-process `WriteRegistration` (or `RemoveRegistration`)
  and finishes after it leaves the listener's newer row (or the removal) in
  place.
- External-writer test: a registration written by another process (no
  listener) converges through `Index.Nudge` / `Refresh` exactly as today.
- Held cache test: repeated `readHeldComplete` over an unchanged inbox makes
  zero entry-file reads after the first; `Steer` (new name), drain/cancel
  (name removed), and a refused steer (same name restored) each produce the
  same records as uncached `wsinbox.HeldComplete`.
- Existing `LockRegistration` / holder-exit / downgrade suites pass unchanged
  (`cmd/ws-mcp/holder_exit_test.go`, `cmd/ws-mcp/testdata/werk_0511_downgrade_test.go`).

### Result (56cc1b11a) - 2026-12-09

Commits: 2359af540, 3617f1b50, 55599d5bc, 785f1718b, 56cc1b11a (review fix).

- **T7 listener (item 1).**
  - `WriteRegistration` and `RemoveRegistration` notify the daemon `Index`
    synchronously (`index_registration.go`). Prune's `afterRemove` goes
    through the same path.
  - A generation fence keeps a disk read begun before a listener event from
    overwriting the newer row or the removal. The fence covers reads,
    hydration, retries, and persistence.
  - Refresh collects pending removals and joins unseen listener-touched held
    lanes, so removal hooks (entries / entryFiles / snapshots / ring cleanup)
    finish before Refresh returns (3617f1b50, 55599d5bc).
  - Review fix 56cc1b11a replaces per-row counters with a per-Index
    generation plus a floor for absent rows. A settled record is reclaimed
    only after its removal hooks finish, so fencing state is bounded by live
    sessions instead of every historical session.
- **Routed callers (item 2).** `Index.Registration` / `Daemon.Registration`
  give a raw RAM lookup with a `ReadRegistration` fallback for un-indexed
  sessions. It is used by:
  - `deliveryGate`'s initial read;
  - `guideOwnerLive`;
  - `handleHiringFlag`;
  - `readError` after `Loaded()`;
  - `dashboardTouch`'s Hosted probe, through an injected lookup;
  - `RereadLive` for owned-live sessions.
- **Unchanged on purpose (item 3).** `LockRegistration` paths, `eligible()`'s
  fresh re-check, and external `Nudge` / `Refresh`.
- **Held-entry cache (item 4, T8).** `sessionFiles.held` holds the name-keyed
  cache:
  - `readHeld(replyID, dir)` / `readHeldComplete(replyID, dir)` read only
    uncached names.
  - Unreadable names stay retryable and departed names are dropped.
  - The cache is dropped with the session.
  - Filtering and ordering are shared with `wsinbox.HeldComplete` through the
    new `wsinbox.HeldRecords`.
  - `heldFileReads` counts actual entry reads.

Wave A-2 reconciliation:

- `ReadRegistration`'s 2 s lease and `ReadRegistrationFresh` are kept.
  `eligible()` uses the fresh read, and in-process writes forget the lease
  entry.
- The A-2 held-entry delegation is replaced by the per-session cache.

Verification (`WS_*` stripped):

- Deterministic I/O, listener, prune, stale-read ordering, external-writer,
  daemon touch, and holder-exit tests pass.
- A channel-controlled test parks the real listener drain inside `OnChange`
  and shows Refresh waiting for it.
- New 24-cycle create/remove/settle tests across 4 modes leave registration
  state bounded. New stale-read (ABA) tests cover the snapshot, the floor,
  persistence, and hydration.
- Held-cache tests:
  - Warm reads do 0 entry reads.
  - A Steer adds exactly 1 read; a refused steer adds 0.
  - Removals match uncached output.
  - Unreadable entries are retried.
- Full `wsinbox` passes.
- Full `./internal/wsdashboard` (no `-short`): 47 failing names. That is the
  46 pre-existing baseline names plus `TestCompanionRemoteIdleTimeoutDirectory`,
  a known flake that also fails 2/5 isolated at base. It is an exact match
  with the pre-fix run.
- wsdashboard `-race` selectors: only the baseline
  `TestExtChatAPIInstallUninstallNameIndex` fails; no race reports.
- Full `./cmd/ws-mcp`: 2 failing names, a subset of the 3-name baseline.
  Holder-exit suites pass.

Decisions:

- `config_proposals_test` now simulates an out-of-process registration write,
  because T7 makes in-process writes visible at once.
- `transient_read_test` refreshes after external corruption, because
  `readError` is authoritative once `Loaded()` is true.

### Phase 3: Daemon `ReadFileCached` and `gitIdentity` hot-path stat elimination, plus syscall regression tests

Goal: no `read_cache.go:39` or `paths.go:305` `stat` on per-request or
per-render daemon paths.

1. **Daemon secrets (T3).** `readSecretState` (`wsdashboard/access.go:141-196`)
   serves `lan-token` and `localhost-secret` from RAM seeded at `StartDaemon`
   and updated by `persistedSecret`'s mint (`access.go:107-121`), revalidated
   by at most one `stat` per secret per 2 s window. Keep the Windows
   sharing-violation handling (`:158-195`, `publishedSecretFor` `:198-217`)
   on the revalidation path and the `d.secretRead` test seam (`:143-146`).
   Rewrite the next-request rotation comments to the 2 s bound in the same
   change (`access.go:81-83`, `:92-97`, `:125-136`; `localhost_auth.go:58-60`).
2. **Endpoint (T4).** Daemon-built servers and the daemon's own handlers use
   `d.endpoint`; `ReadEndpoint` (`endpoint.go:76-88`) keeps
   `ReadFileCached` and its invalidation outside the daemon and for
   successor detection.
3. **`wsconfig` (T6).** When the daemon opts in, `loadConfigFile`
   (`wsconfig/config.go:143-156`, read at `:144`), `loadRepoConfig`
   (`repo.go:73-90`, `:78`), and `ReadStoredConfig` (`transfer.go:35-57`,
   `:43`) serve a path from RAM for a bounded window (default 1 s, max 2 s,
   injectable clock), and every in-process `wsconfig` write (the
   `rewriteLocked` paths, `config.tune`, Settings UI routes) invalidates that
   path at once. Reads made under a config file lock or inside a
   `StructuredPrecondition` bypass the TTL (T6), including
   `CheckProjectTierRoutingWrite`'s Global read (`tier_routing.go:1085`)
   under `SetStructuredIf`'s Global lock (`structured.go:163-175`). Without
   the opt-in, behavior is unchanged.
4. **Rail `ParallelWorktreeMode` and `gitIdentity`.**
   - `ParallelWorktreeMode` (`wsstate/parallel_worktree.go:69-85`) checks a
     clean-`repoPath` alias cache before `m.Resolve`, so a rail render
     (`wsdashboard/pageview_rail_build.go:324-328`) makes zero `.git` stats
     per row once warm. The alias is stored only when the clean `repoPath`
     equals the resolved worktree top level, matching `gitIdentity`'s
     top-level-only rule (`paths.go:333`), and it is updated or cleared
     wherever the `WorktreeMeta`-keyed entry is: `setParallelWorktreeCache` /
     `deleteParallelWorktreeCache` (`:21-42`), `ClearParallelWorktreeModeCache`
     (`:46-50`), `InvalidateParallelWorktreeMode` (`:54-63`),
     `ParallelWorktreeModeFresh` (`:90-99`), and `SetParallelWorktreeMode`
     (`:127-186`).
   - `gitIdentity` (`wsstate/paths.go:296-337`): with the daemon opt-in, a
     remembered top-level answer is served without the `.git` stat (`:305`)
     for a bounded window (default 3 s, 2-5 s range, injectable clock), then
     revalidated by the existing `sameDotGit` check (`:306-312`). Explicit
     invalidation from in-daemon `worktree.*` mutations and
     `wsdashboard/railgitinit.go`. The plain-folder promotion check
     (`cachedPlain`, `:313-317`) and the store rule (`:333`) stay unchanged.
5. **Regression tests.** Deterministic `FileIOCounters` tests per hot path,
   following the pattern from
   `261208-feat-daemon-startup-insights-watermark-and-audit-async-scan` Phase 3:
   - N guarded HTTP requests -> at most one `read_cache.go:39` stat per secret
     per window; external deletion of `lan-token` rotates within one window
     (2 s).
   - N in-daemon forwarded calls -> zero endpoint-file stats.
   - N config resolutions in the daemon -> at most one stat per config path
     per window; an in-process write is visible on the next read; an external
     replace is visible within the window; a standalone (no opt-in) process
     still stats per call.
   - Cross-scope race (opt-in on, fake clock not advanced): warm the Global
     entry, replace Global from outside the process, then run a Project-scope
     `agent.tier_routing` `SetStructuredIf`; its precondition validates
     against the replaced Global, not the TTL-served copy, and a write that
     the new Global invalidates is refused.
   - A rail render over W worktrees -> zero `paths.go:305` stats when warm;
     `worktree.*` / `railgitinit` invalidation and a removed-and-re-added
     linked worktree are observed.
   - `go test -race` for `./internal/wsstate/... ./internal/wsconfig/...
     ./internal/wsdashboard/... ./internal/mcp/...` on the remote lane.

Close gate (all phases): a live Windows `FileIOCounters` capture on the same
workload, compared site by site with the table in `## Background`, shows the
six sites flat or reduced to their stated windows.

### Result (86d15291f) - 2026-12-09

Commits: 301517e9f, 0bff6a37f, 86d15291f.

**Item 3 (`wsconfig` T6 TTL) was cleanly delegated to Office Win Wave B-1 to
avoid merge conflict.** Wave B-1 owns `internal/wsconfig/config.go` and
`internal/wsconfig/repo.go` caching, plus the `LoadTierRoutingRevision` /
`SetStructuredIf` fresh-read coherence fix. This branch makes no change under
`internal/wsconfig/`. Item 3's tests (config TTL and the cross-scope
`tier_routing` race) and its `-race ./internal/wsconfig/...` lane belong to
B-1.

- **T3 secrets (item 1, 301517e9f).**
  - `lan-token` and `localhost-secret` are served from RAM, seeded at
    `StartDaemon`, with at most one validation `stat` per 2 s window.
  - Fresh mints are serialized under `tokenMu` with a `ReadFileOnce` recheck.
  - The Windows sharing-violation retries, `publishedSecretFor`, and the
    `d.secretRead` seam are kept.
  - The next-request rotation comments now state the 2 s bound.
  - Three existing tests now advance an injected clock instead of assuming
    next-request rotation: TestCompanionPackIOCounts,
    TestBgExecOutputStreamAvoidsPerSampleAuthIO, and
    TestDaemonCurlValidationForbiddenPathsAndRedaction.
- **T4 endpoint (item 2, 301517e9f).**
  - A late-bound endpoint provider goes through `ServerOptions` to
    daemon-built servers: worker forward, dashboard sessions, session hire,
    `call_user`, dashboard config, metadata and session-peer clients, and
    workspace peers.
  - `ReadEndpoint` goes back to lease 0, reverting the Wave A-2 2 s lease, so
    standalone and successor detection see a replacement at once.
  - These stay file-backed: the proxy daemon-start readers, `lock_wake`, and
    the account/credential readers.
- **Item 4 (0bff6a37f).**
  - `wsstate.EnableGitIdentityWindow` is a daemon-only opt-in
    (`cmd/ws-mcp/daemon_process_caches.go`, enabled beside
    `wsmailbox.EnablePersistent`): 3 s default, 2-5 s range, injectable clock.
    Standalone processes stat `.git` on every call. This reverts the Wave A-2
    unconditional 5 s identity/path TTLs.
  - The `ParallelWorktreeMode` clean-path alias has no TTL and applies to
    exact top levels only. It is evicted with its `WorktreeMeta` entry.
    `WorktreeMeta` is derived from the common-root and worktree paths, so an
    external remove/re-add at the same path keeps its key.
  - Identities and aliases are invalidated on: worktree acquire (add
    completion, errors included, and mint/reuse, through
    `internal/mcp/worktree_identity_runner.go`), release/remove,
    `moveIntoPoolTrash`, and `railgitinit` through `ForgetPlainRoot`.
- **Lead-directed addition (86d15291f), not in the plan text.**
  - `internal/mcp/server_dispatch.go` resolves web-research admission once per
    dispatch instead of at both `:58` and `:188`.
  - A daemon-only 1 s memo (`server_web_research_memo.go`, one bounded slot,
    complete identity/authority key, injectable clock) is invalidated
    process-wide by `config.tune`, session-adapter Set/Delete, and
    `DashboardConfigBackend.Changed` (dashboard/profile/transfer writes).
  - The post-`config.tune` refresh and standalone per-dispatch resolution are
    kept.

Verification (`WS_*` stripped):

- Secrets: 12 guarded requests do 0 file operations inside a mint-populated
  window and 1 validation stat on expiry. External replacement or deletion is
  seen at the next window. A concurrent first mint publishes once.
- Endpoint:
  - 8 rounds of worker/metadata/workspace-peer forwarding do 0 file I/O with
    the provider, against 24 stats standalone.
  - 6 rounds over 5 metadata APIs do 0 with the provider, against 30
    standalone.
  - `ReadEndpoint` sees an external successor immediately.
- Rail renders over 4 real worktrees do 0 warm `FileIOCounters` operations.
  Standalone identity reads stat on every call. Daemon hits do 0 until one
  stat at fake-clock expiry. Invalidation, plain-folder promotion, the
  subdirectory exclusion, and linked remove/re-add are covered.
- Web research: resolution-count tests cover dispatch dedup, TTL expiry,
  cross-server `config.tune` invalidation, and root/role/session/provider/record
  isolation.
- `wsstate` full and `-race` pass.
- Full `./internal/mcp`: 27 names, a subset of the 29-name pre-existing
  baseline. Full `./cmd/ws-mcp`: 2 names, a subset of the 3-name baseline.
  Full `./internal/wsdashboard` matches its 47-name baseline exactly (see
  Phase 2).
- Native and `GOOS=windows` vet pass; `TestTestwaitRatchet` passes.
- Range checks: authored files are LF-only and at most 40,960 B, except the
  pre-existing oversize `session_state.go`, which shrank from 54,655 B to
  54,579 B. No new `time.Sleep` / `time.After`; `git diff --check` is clean.
- Lite review (`code-review-lite` plus `code-review-performance:medium` over
  9dcfe90b3..86d15291f) found 2 Important and no Critical findings. Both were
  fixed in ed5d66d4e (Phase 1) and 56cc1b11a (Phase 2).

Open:

- The live Windows `FileIOCounters` capture (close gate) is not done, so the
  ticket stays in `ready/`.
- The remote-lane `-race` run was replaced by local `-race` selectors.


## Resolution (2026-12-09)

All 3 phases landed on develop (71ede6241c), live-verified on Office Win reload #12 (PID 75200 @ 4f4b0e167a: file_io_stat down to 21.69 ops/s, Dashboard TTFB 32.09ms), Sweep #90 followups S90-I1 (impolite-untying-acuteness) and S90-M1 (veneering-bubbling-alumni) fixed and merged (179b346e6f), and session_record_cache.go:read_file (+1.66 ops/s) audited and confirmed intentional per decision (2937).
