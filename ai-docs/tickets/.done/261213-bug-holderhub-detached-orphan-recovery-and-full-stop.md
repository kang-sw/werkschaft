---
title: holderhub detached 고아 자식 원자적 복구 및 Full Stop 회수
related:
  261202-feat-ws-holder-pipe-consumers-go-core-cutover: Core holder lifecycle, replay/Ack persistence, and StopAllFenced partial-failure contract
  261212-feat-ws-mcp-dashboard-two-process-consolidation: Protocol v1 recovery and live-child preservation invariants across binary hashes
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: b5711288675d50b9
sage-review-design-reviewed: b5711288675d50b9
completed: 2026-12-13
---

# holderhub Detached Orphan Recovery and Full Stop Reclaim

## Background

During a live incident on 2026-12-13 (09:15:40.400Z), a transient second client connected to the running Go Core holder (`wsholdergo`), attached to ~30 active children (leads, workers, and running `exec` jobs), and closed its socket. Per `wsholdergo` connection-close semantics, closing the transient socket cleared `c.attachment = nil` on those children without killing them or resetting `c.epoch`.

The live dashboard daemon's TCP connection to the Core holder stayed open, and its `holderhub` entered a permanently wedged state for all pre-existing children:
- `holderhub` forwarded the `detached` notification only as `EventAuditDetached` without invalidating local ownership bookkeeping (`attachedClient`).
- Census skipped reattaching based on stale local bookkeeping, and `withEpoch` never reclaimed unattached children on `detached` refusals.
- Eleven `exec` jobs exited on the OS and in `exec-lock-history.db`, but missed their exit events and remained permanently `state='running'` in `exec-jobs.db`, stranding waiting workers.
- `wsagent` `Stop`, `steer`, and `retireHolder` restarts failed permanently with `detached: attachment epoch was replaced`.
- Explicit `Full Stop` (`StopAllFenced`) called the same attachment-gated `Stop`, failed on all 30 orphaned survivors, and aborted before generation shutdown (`0 session(s) stopped, 30 remain`).

The root trigger (unisolated test cache leak in `generation_retirement_test.go`) is fixed separately on `impl/develop/fix-holderhub-test-isolation`. This ticket fixes the permanent lockout and `Full Stop` recovery gap while strictly preserving split-brain fencing against active foreign owners (such as a replacement daemon during upgrade).

## Decisions

- **(04) Atomic server-side orphan-only claim plus `holderhub` ownership invalidation and replay catch-up:**
  - Extend `wsholdergo` with a hello-feature-gated atomic orphan-only attach capability: inside `attachLocked` under the server lock, an orphan-only attach succeeds only when `c.attachment == nil` (unattached/orphaned), and returns the existing `detached` refusal whenever a live foreign connection holds `c.attachment`.
  - When `holderhub` receives a matching `detached` event or a `detached` operation refusal, invalidate its local ownership bookkeeping (`attachedClient`) and schedule/perform atomic orphan-only reclaim **outside** `dispatchEvent` (preserving the no-RPC / no-`transportMu` callback rule).
  - Once reclaimed, reuse the existing `Attach` replay cursor -> retained terminal ring event -> `holderhub` `OnExit` durable persistence -> Core `Ack` pipeline so missed `exec-jobs.db` and `wsagent` exits settle cleanly without bypassing `wsagent` `retireHolder` safety fencing.
  - **Rejected:**
    - Adding only an optional `Attached` field to `Status` followed by unconditional `client.Attach` — introduces a TOCTOU race where a replacement daemon attaches between `Status` and `Attach` and has its ownership stolen.
    - Diagnostic-only reporting without automatic orphan recovery — leaves live sessions and `exec-jobs.db` permanently stranded until manual process termination.

- **(05) Explicit `Full Stop` (`StopAllFenced`) authority — reclaim orphans only, keep foreign owners fenced:**
  - Explicit `Full Stop` (`StopAllFenced`) attempts atomic orphan-only reclaim on `detached` children so orphaned (`c.attachment == nil`) survivors are reattached and stopped through the full `Stop -> replay/persist -> Ack -> inventory proof -> generation shutdown` lifecycle.
  - Children actively owned by another live connection (`c.attachment != nil && c.attachment.conn != conn`) remain fenced and continue to be reported as remaining survivors; `Full Stop` must not bypass persistence/Ack via direct generation shutdown.
  - **Rejected:**
    - Unconditional `Attach` + `Stop` force-stealing foreign-owned children during `Full Stop` — violates active replacement-daemon fencing during concurrent upgrade/cutover.
    - Keeping `Full Stop` strictly non-reclaiming — leaves orphaned sessions unrecoverable via `Full Stop`.

- **(06) Compatibility tier — T0 transparent:**
  - Retain `protocol_version = 1` and gate the atomic orphan-only attach option/operation via existing hello feature negotiation (matching `261202-feat-ws-holder-pipe-consumers-go-core-cutover`).
  - Directional T0 evidence:
    - *Old Core holder + new daemon:* the old Core holder (`wsholdergo/server.go`, `server_transport.go`) does not advertise the orphan-only attach feature and omits any additive status/refusal fields. The new daemon treats omitted fields/features as **unknown** (never as orphaned) and falls back to current conservative refusal rather than issuing unconditional `Attach`.
    - *New Core holder + old daemon:* the old daemon decodes wire replies with standard `json.Unmarshal` (`wsholdergo/client.go`), ignoring additive hello/status fields, and never sends the new attach option; behavior is unchanged.
  - **Rejected:** T3 (`protocol_version` bump) — causes avoidable minor-version plugin session lockouts when additive hello-feature-gated T0 suffices.

- **(07) Ticket placement and scope boundary:**
  - Standalone `bug` ticket in `todo/`, linked to `261202-feat-ws-holder-pipe-consumers-go-core-cutover` and `261212-feat-ws-mcp-dashboard-two-process-consolidation`.
  - **Out of scope:** redesigning `wsholdergo.Discover` (which only authenticates/closes discovery probes and never calls child `Attach`) or `ws-mcp` singleton startup; test cache isolation is delivered separately on `impl/develop/fix-holderhub-test-isolation`.

- **(08) Wire names for the orphan-only attach (technical):**
  - Hello feature string `attach_orphan_only`, advertised in both the pipe and PTY feature lists built in `wsholdergo` `server_transport.go` (`rg 'features := \[\]string' agents-plugin-tool/internal/wsholdergo/`), since exec jobs and `wsagent` children both hit the lockout.
  - Additive request field `OrphanOnly bool` with JSON tag `orphan_only,omitempty` on the existing `attach` op (`request` in `wsholdergo/protocol.go`); no new op.
  - New client method `(*Client).AttachOrphan(ctx, id string, from uint64) (Fence, error)` that refuses locally with `unsupported_feature` when `!c.Supports("attach_orphan_only")`, so callers never send the field to an old Core holder; the existing `Attach` stays unchanged.
  - New field on existing `attach` op over new `attach_orphan` op - reuses the attach/replay input-FIFO path and fence reply unchanged; local `unsupported_feature` gating over a server-side probe - matches the established `Supports` pattern (`CaptureNote`, `Spawn` feature checks).
- **(09) No new `Status` attachment-state field in Phase 1 (technical):**
  - The orphan-only attach reply/refusal is the sole authoritative orphan-vs-foreign signal; recovery and `Full Stop` call `AttachOrphan` directly instead of probing `Status`.
  - Refusal-only signal over an additive `Status` field - a status probe is diagnostic at best and reintroduces the TOCTOU shape (04) rejected; the presence-aware constraint below still binds any later additive field.
- **(10) Displaced entry state routes every reattach through orphan-only attach (technical):**
  - A matching `detached` event or `detached` refusal marks the `holderhub` entry with a distinct displaced state (not a bare `needsReattach`/`attachedClient = nil` reset). Every existing `Attach` call site - census `h.attach` (`rg 'func \(h \*Hub\) attach' agents-plugin-tool/internal/holderhub/`), `replayCore`, `resync`, `ReplayRestored`, `replayPTY` - uses `AttachOrphan` for displaced entries (e.g. an `orphanOnly` flag on `h.attach` that keeps its recovery/replay epoch binding), and skips them when the generation lacks `attach_orphan_only`.
  - Entries needing reattach for other reasons (startup adoption, role-loss reconnect, failed resync) keep today's unconditional `Attach`; only `detached`-displaced entries are orphan-only.
  - A `detached` frame whose `AttachmentEpoch` is older than the epoch this hub itself last attached at is ignored, so a late frame cannot displace an entry after a successful reclaim. Track that epoch in a dedicated hub-owned field (e.g. `ownedEpoch`, set only on a successful `Spawn`/`Attach`/`AttachOrphan`), never `e.status.AttachmentEpoch`: Core `Status`/`List` report the child's current epoch whoever owns it (`statusLocked`), and `updateStatusLocked` max-merges it, so a census or `Status` reply arriving before the `detached` frame would otherwise raise the comparison epoch to the foreign one and drop a genuine frame.
  - Distinct displaced state over reusing `needsReattach` - reusing it feeds census and replay paths that issue unconditional `Attach`, so an old daemon would steal children back from a replacement daemon (split-brain bounce).
- **(11) Capped-backoff reclaim retry loop (technical):**
  - Core sends `detached` to the previous owner while the foreign connection still holds `c.attachment`, and `serverConn.close` sets `attachment = nil` without emitting any event. So the first reclaim is usually refused, and nothing else fires later for a child that exited while orphaned.
  - `holderhub` runs one off-callback reclaim loop per generation/role (modeled on the demux reconnect loop in `events.go`, `rg 'needsReattach' agents-plugin-tool/internal/holderhub/events.go`). It retries refused `AttachOrphan` for displaced entries with capped exponential backoff (for example 250ms doubling to a 30s cap). A displaced entry leaves the loop on successful reclaim (after which its exit, if any, is delivered and `Ack`ed through the normal replay path), on Core reporting it already `Ack`ed or gone (`not_found`, `Acked` in inventory), on entry removal, generation retirement, or hub close. Core reporting `state: exited` through census/`Status` does not remove an entry from the loop, because `persistExit` needs the replayed `exit` frame delivered (`e.exitSeen`) before `OnExit` and `Ack`; the loop exits when no displaced entry remains. A child that a replacement daemon owns for good keeps being polled at the cap for the generation's lifetime; this is intended and bounded. Log each displaced entry's first refusal and state transitions (displaced -> reclaimed/exited), not every capped retry.
  - Retry loop over stop-on-first-refusal - stopping leaves an orphaned exited exec job `running` in `exec-jobs.db` forever, which is the incident itself. Retry loop over a new server "orphaned" event - Core does not track prior owners, and a new event type widens the T0 surface for no gain over a capped poll of the few displaced children.

## Constraints

- **Required manuals** (per `AGENTS.md` `### Implementation Conventions` for `agents-plugin-tool/internal/`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Foreign-owner fencing invariants:** preserve `TestOperationsFollowOwnReattachOnly`, `TestCensusAttachKeepsSpawnAttachment`, and `TestConcurrentScanSpawnWriteKeepsAttachment` (find via `rg 'TestOperationsFollowOwnReattachOnly|TestCensusAttachKeepsSpawnAttachment' agents-plugin-tool/internal/holderhub/`). Never steal a child actively attached to another live connection.
- **Reader-callback safety:** `holderhub` `dispatchEvent` must not issue RPCs, invoke sinks, or acquire `transportMu`; off-callback recovery loops must own reclaim RPCs.
- **Process and persistence safety:** preserve `wsagent` `retireHolder` refusal to spawn a replacement while the previous holder child cannot be stopped, and preserve `261202` `StopAllFenced` partial-failure contract (persist and `Ack` exits before generation shutdown; never bypass via direct generation shutdown).
- **Presence-aware compatibility:** if any optional attachment-state field is added to status or refusal payloads, use a presence-aware representation (e.g. pointer/tri-state) so older Core holders omitting the field are treated as unknown, never default-`false` orphaned.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Rollout expectation:** Core holder generations outlive daemon swaps (`261212`). Generations already running when the new daemon lands do not advertise `attach_orphan_only` and keep the conservative-refusal fallback until Core itself is replaced; this is expected, not a regression.

## Prior Decisions

- 261202-feat-ws-holder-pty-consumers-go-cutover (2026-12-03, ticket): "The review-fix inputs were also run and read: macOS full holderhub race 29.577s; Linux holderhub race 24.420s with the exact three-test exclusion; dashboard stop/reap/Pi/reconnect/orphan/durability selectors ..." — bearing: supports
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-07, commit 32338600): "fix(exec): fence detached locked holders and report domain survivors — new production execs use holderhub Go Core; wsholder.Manager is retained Python draining" — bearing: constrains
- 1678a94c (2026-12-13, commit): "Attach/replay and stop join an existing input FIFO; empty-queue attach/replay remain inline and stop remains on its worker." — bearing: constrains
- 9cf74bab (2026-12-13, commit): "Preserve terminal output priority, ack/attach ordering, live ordinal order, per-child trimming first, PTY unacknowledged protection, detach and accounting side effects." — bearing: constrains
- 30f00c06 (2026-12-13, commit): "Verify lazy single-dial setup, exact session-kind fallback at actual admission, immutable child roles, PTY harness-only ownership, census adoption, legacy single-connection attach/input/events with dual-role Hub" — bearing: constrains
- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, commit b4d9b4c7): "mutation disconnects are uncertain and never automatically replayed." — bearing: constrains
- 261110-feat-ws-dashboard-session-holder (2026-11-10, ticket): "Discovery and orphan handling (technical, (25)). Each holder registers its PID, its attach socket, and its session descriptor in a state directory. On start the daemon scans the directory and reattaches." — bearing: supports

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsholdergo/{server_transport,child,client,protocol}.go, internal/holderhub/{events,operations,hub}.go |
| scope.surface | cross-module | wsholdergo hello features + attach request shared with holderhub, execjob, wsagent |
| scope.new_public_symbol | yes | `(*Client).AttachOrphan` per (08); existing Client.Attach at wsholdergo/client.go#L353 |
| scope.new_type_contract | yes | additive hello feature `attach_orphan_only` and attach request field `orphan_only` per (08); no Status field per (09) (wsholdergo/protocol.go) |
| scope.test_surface | existing | holderhub/isolation_test.go (TestOperationsFollowOwnReattachOnly#L316), holderhub/generation_retirement_test.go; new race tests also needed |
| complexity.reuse_points | confirmed | attachLocked (server_transport.go#L173), needsReattach recovery (holderhub/events.go), OnExit/Ack replay path (events.go#L722) |
| complexity.side_effect_risk | high | attachLocked unconditionally replaces attachments (detachLocked); a wrong orphan check steals foreign ownership |
| risk.correctness | high | atomic orphan-only claim versus a concurrent replacement client, replay/Ack catch-up |
| risk.fit | moderate | must stay outside dispatchEvent (events.go#L376) and keep v1 hello feature gating |
| risk.test | high | multi-connection race and old-holder fallback scenarios needed |
| risk.security_or_contract | high | split-brain fencing and T0 wire compatibility with old holders and daemons |

## Phases

### Phase 1: Atomic orphan-only attach, holderhub recovery, and Full Stop reclaim

Deliver T0-compatible atomic orphan-only reclaim across `wsholdergo` and `holderhub`, wire it into normal recovery and `StopAllFenced`, and verify full replay/Ack catch-up and fencing invariants.

- **`wsholdergo` server & client:**
  - Advertise the atomic orphan-only attach capability in Core hello feature negotiation while keeping `protocol_version = 1`.
  - Support atomic orphan-only attach in `attachLocked`: succeed and advance `epoch` only when `c.attachment == nil`; if another live connection holds `c.attachment`, leave that attachment untouched and return the `detached` refusal.
  - Use the (08) wire names; add no `Status` attachment-state field (09). Any additive refusal detail stays presence-aware (T0).
- **`holderhub` recovery & event catch-up:**
  - On matching `detached` event or `detached` refusal (stale-epoch frames ignored), mark the entry displaced per (10) and hand it to the (11) reclaim loop when the generation advertises the feature.
  - When orphan-only reclaim succeeds, replay from the last delivered sequence + 1 through the existing ring replay -> `OnExit` durable persistence -> Core `Ack` path so missed `exec-jobs.db` and `wsagent` exits settle cleanly. This includes the hosted exec recovery gate that holds restored exec jobs until their durable write precedes `Ack` (`TestHostedExecRecoveryBeforeDurableAck`) and replay `gap` events where the retained ring no longer covers the cursor (`rg 'ev.Op == "gap"' agents-plugin-tool/internal/holderhub/`).
  - When a child is actively owned by a foreign connection, or when connected to an older Core holder without the feature, preserve conservative refusal without issuing unconditional `Attach` for displaced entries.
- **`StopAllFenced` (`Full Stop`):**
  - Reclaim orphaned (`c.attachment == nil`) children via atomic orphan-only attach before `Stop`, then complete normal `Stop -> replay/persist -> Ack -> inventory proof -> generation shutdown`. Make one `AttachOrphan` attempt per displaced child per `Full Stop` call, without waiting on the (11) backoff; a refused child is reported as a remaining survivor under the existing partial-failure contract. A child whose `detached` frame has not been delivered yet (or was dropped by event-queue overflow) is first seen as displaced through `Stop`'s own `detached` refusal. Inside `StopAllFenced` that refusal marks the entry displaced, makes the one `AttachOrphan` attempt, and on success retries `Stop` once.
  - Keep active foreign-owned children fenced and reported as remaining survivors.
- **Verification:**
  - Race tests, one `ws/exec.locked` run per package with an explicit timeout (`go test -race -count=1 -timeout 20m ./internal/<pkg>/...` from `agents-plugin-tool/` for each of `wsholdergo`, `holderhub`, `execjob`, `wsagent`), covering:
    1. Live child orphaned by a transient foreign client, in this order with no caller operation after the first refusal: foreign attaches -> hub receives `detached` -> reclaim refused -> foreign closes -> the (11) loop reclaims -> child accepts subsequent `Input`/`Stop`.
    2. Child that exits while orphaned replays its retained terminal exit on reclaim, settles `exec-jobs.db` / `OnExit`, and sends Core `Ack`. This includes a child that exits while the foreign client is still attached and is reclaimed only after that client closes (census reporting `exited` in between must not drop the entry from the (11) loop), plus the durable-write retry case (pattern of `TestExitDurableBeforeAckAndRetry`) and the retained-ring `gap` case (pattern of `TestPTYReplayGapAndExitReturnBarrier`).
    3. Child actively owned by another live client still fails with `detached` on normal ops, is not reattached by census/replay paths, and is reported remaining by `StopAllFenced` (`TestOperationsFollowOwnReattachOnly` remains green).
    4. Concurrent race between orphan-only reclaim and a replacement client attaching proves atomic non-stealing (no split-brain bounce), and a stale-epoch `detached` frame arriving after a successful reclaim does not displace the entry. A genuine `detached` frame is still honored when a census/`Status` reply carrying the foreign epoch lands between the foreign attach and the frame's delivery.
    5. Old-holder compatibility test (feature unadvertised) proves conservative refusal fallback with zero unconditional `Attach` for displaced entries.
    6. Regression test confirming `wsholdergo.Discover` leaves existing child attachments and epochs untouched.
    7. `StopAllFenced` with an orphaned child whose `detached` frame was never delivered: `Stop`'s `detached` refusal triggers one `AttachOrphan`, the retried `Stop` succeeds, and the child is not reported remaining.
  - **Done when:** cases 1-7 pass in the four per-package race runs above, and `TestOperationsFollowOwnReattachOnly`, `TestCensusAttachKeepsSpawnAttachment`, and `TestConcurrentScanSpawnWriteKeepsAttachment` stay green.

### Result (d6ef4c3cb5) - 2026-12-13

Landed on `impl/develop/flap-kabob-heap`, range `e142708abf..d6ef4c3cb5` (T0; `protocol_version` stays 1, no store or `Status` shape change):

- `0eca43a2b7` (`wsholdergo`): hello feature `attach_orphan_only` on pipe and PTY holders; additive `orphan_only` (`omitempty`) on the `attach` request; `attach` refuses an orphan-only claim with pre-admission `detached` when another connection holds the child, inside the same `Service.mu` section that would claim it; `(*Client).AttachOrphan` returns a local `unsupported_feature` refusal without sending a frame when the hello lacks the feature.
- `0514efb91a` (`holderhub`, new `reclaim.go`): entries track a hub-owned `ownedEpoch` (set only by successful `Spawn`/`Attach`/`AttachOrphan`) and `detachedEpoch`. `dispatchEvent` only records detach evidence; `settleDetachLocked` turns it into the distinct `displaced` state only under `transportMu` + `Hub.mu`, so this hub's own re-attach frames are ignored and stale frames cannot displace after a reclaim. Every own-attach site goes through `attachRPC`, which uses `AttachOrphan` for displaced entries. Census, resync and replay never set `needsReattach` or `incomplete` for a displaced failure, and the demux reconnect loop ignores displaced entries. One reclaim loop per generation/role retries with 250ms->30s capped backoff and is woken only by a new displacement. `withEpoch` settles `detached` refusals. `StopAllFenced` uses `stopReclaiming`: at most one `AttachOrphan` per displaced child, then one `Stop` retry. Old holders: entries are parked fenced, with no loop and no unconditional `Attach`. Logging goes through new `Options.Log`, never under `Hub.mu`, and `cmd/ws-mcp/dashboard.go` wires `Log: logw`. `TestRoleCensusAdoptionAndLegacyCompatibility` had a stale expectation (it stole a child from a still-connected legacy client, which (05)/(10) forbid); it now closes the legacy client and waits for the reclaim loop.
- `b30e7d71a2`, `d6ef4c3cb5`: during `StopAllFenced` (`h.stopping`), the pre-stop census leaves displaced entries to `stopReclaiming` and the reclaim loop skips its rounds, so Full Stop makes exactly one orphan claim per child. `release-compatibility.md` gains row 59 (T0).
- Tests: `49807b36c5` `wsholdergo/orphan_attach_test.go` (case 6 `TestDiscoverPreservesExistingChildAttachmentAndEpoch`, plus claim semantics, the concurrent no-steal race, exit-while-orphaned replay/gap/Ack, feature negotiation with old-holder fallback, wire T0). `5ac5884552` `holderhub/orphan_reclaim_test.go` and `orphan_fence_test.go`: case 1 `TestOrphanReclaimLoopReclaimsAfterForeignOwnerCloses`; case 2 `TestOrphanReclaimSettlesExitedExecIntoHostedStore` (`exec-jobs.db`), `TestOrphanReclaimSurvivesExitedCensusWhileForeignOwns`, `TestOrphanReclaimRetriesDurableExitBeforeAck`, `TestOrphanReclaimReplaysRetainedRingGap`; case 3 `TestLiveForeignOwnerStaysFencedAcrossOperations`; case 4 `TestOrphanReclaimRacesReplacementAttachWithoutSplitBrain`, `TestStaleDetachedFrameAfterReclaimDoesNotDisplace`, `TestDetachedFrameHonoredAfterForeignEpochStatus`; case 5 `TestOldHolderWithoutOrphanAttachStaysFenced`; case 7 `TestFullStopReclaimsOnOwnDetachedRefusal`.

Verification (from `agents-plugin-tool/`, `WS_MCP_NAMESPACE` unset, one `ws/exec.locked` run per package):
- `go test -race -count=1 -timeout 20m` passed for `./internal/holderhub/...` (14.8s, at `d6ef4c3cb5`), `./internal/wsholdergo/...` (133.0s), `./internal/execjob/...` (123.8s) and `./internal/wsagent/...` (620.9s, 0 data races).
- Earlier runs that failed in code this branch does not touch, all passing when re-run:
  - `wsholdergo` `TestParityLegacyReadBatches`: its Python fixture was killed by the 5s test deadline under load.
  - `wsagent` `TestAgyFrameTraceMarkerFollowsTheRunningHolder`: `git rev-parse` failed in the rig, next to a ThreadSanitizer runtime `CHECK failed`.
  - A `wsagent` run with race reports in six hosted-page, inbox and reopen tests: they ran clean alone and in the later full run.
- `GOMAXPROCS=2 go test -race -count=5` on the case 1, 3, 4 and 7 tests passed.
- `go build ./...`, `go vet` (native and `GOOS=windows`) on `holderhub`/`wsholdergo`/`cmd/ws-mcp`, `gofmt -l` and `TestTestwaitRatchet` were all clean, with 0 warnings.
- `TestOperationsFollowOwnReattachOnly`, `TestCensusAttachKeepsSpawnAttachment` and `TestConcurrentScanSpawnWriteKeepsAttachment` stay green.
- Review: `code-review-lite` and `code-review-performance:medium` found no Critical or Important issues. Accepted Minors:
  - census still makes an orphan claim on each `Scan`, as (10) specifies (`Scan` runs only at startup, on retire retry and on demux reconnect);
  - reclaim-loop attempts are serial;
  - `attachRPC` records success without re-checking the role client, which is self-healing.


## Resolution (2026-12-13)

Atomic orphan-only attach (attach_orphan_only, T0) plus holderhub displacement settle, capped-backoff reclaim loop and single-claim Full Stop reclaim landed on impl/develop/flap-kabob-heap (e142708abf..d6ef4c3cb5).
