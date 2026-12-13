---
title: holderhub detached 고아 자식 원자적 복구 및 Full Stop 회수
related:
  261202-feat-ws-holder-pipe-consumers-go-core-cutover: Core holder lifecycle, replay/Ack persistence, and StopAllFenced partial-failure contract
  261212-feat-ws-mcp-dashboard-two-process-consolidation: Protocol v1 recovery and live-child preservation invariants across binary hashes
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

## Phases

### Phase 1: Atomic orphan-only attach, holderhub recovery, and Full Stop reclaim

Deliver T0-compatible atomic orphan-only reclaim across `wsholdergo` and `holderhub`, wire it into normal recovery and `StopAllFenced`, and verify full replay/Ack catch-up and fencing invariants.

- **`wsholdergo` server & client:**
  - Advertise the atomic orphan-only attach capability in Core hello feature negotiation while keeping `protocol_version = 1`.
  - Support atomic orphan-only attach in `attachLocked`: succeed and advance `epoch` only when `c.attachment == nil`; if another live connection holds `c.attachment`, leave that attachment untouched and return the `detached` refusal.
  - Ensure any optional status/refusal visibility distinguishing orphaned vs foreign-owned is presence-aware and additive (T0).
- **`holderhub` recovery & event catch-up:**
  - On matching `detached` event or `detached` refusal, invalidate stale local ownership (`attachedClient`) and trigger off-callback orphan-only reclaim when the generation advertises the feature.
  - When orphan-only reclaim succeeds, replay from the last delivered sequence + 1 through the existing ring replay -> `OnExit` durable persistence -> Core `Ack` path so missed `exec-jobs.db` and `wsagent` exits settle cleanly (including restored `exec` startup recovery gates and retained-ring gaps).
  - When a child is actively owned by a foreign connection, or when connected to an older Core holder without the feature, preserve conservative refusal without issuing unconditional `Attach`.
- **`StopAllFenced` (`Full Stop`):**
  - Reclaim orphaned (`c.attachment == nil`) children via atomic orphan-only attach before `Stop`, then complete normal `Stop -> replay/persist -> Ack -> inventory proof -> generation shutdown`.
  - Keep active foreign-owned children fenced and reported as remaining survivors.
- **Verification:**
  - Race tests (`go test -race -count=1 ./internal/wsholdergo/... ./internal/holderhub/... ./internal/execjob/... ./internal/wsagent/...`) covering:
    1. Live child orphaned by transient foreign client disconnect is atomically reclaimed and accepts subsequent `Input`/`Stop`.
    2. Child that exits while orphaned replays its retained terminal exit on reclaim, settles `exec-jobs.db` / `OnExit`, and sends Core `Ack` (including durable-write retry and retained-ring gap cases).
    3. Child actively owned by another live client still fails with `detached` on normal ops and is reported remaining by `StopAllFenced` (`TestOperationsFollowOwnReattachOnly` remains green).
    4. Concurrent race between orphan-only reclaim and a replacement client attaching proves atomic non-stealing (no split-brain bounce).
    5. Old-holder compatibility test (feature unadvertised / optional field absent) proves conservative refusal fallback with zero unconditional `Attach`.
    6. Regression test confirming `wsholdergo.Discover` leaves existing child attachments and epochs untouched.
