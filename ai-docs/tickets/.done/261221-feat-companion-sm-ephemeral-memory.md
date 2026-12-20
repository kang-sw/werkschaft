---
title: 컴패니언 상태 머신 에페메랄 메모리(호스트 RAM + 데몬 RAM 미러)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f4d104a07ca0a312
sage-review-completeness-reviewed: f4d104a07ca0a312
completed: 2026-12-21
---

# Companion State Machine Ephemeral Memory (Host RAM + Async Daemon RAM Mirror)

## Background

Pack state machines (for example `avatarsample_m2`) run inside a closed
sandboxed iframe plus Worker: the host frames the bridge with
`sandbox="allow-scripts"` and never `allow-same-origin`
(`agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts:167`),
and the bridge page CSP is
`sandbox allow-scripts; default-src 'none'; script-src 'nonce-…'
blob:; worker-src blob:; connect-src 'none'`
(`agents-plugin-tool/internal/wsdashboard/companion_state_machine_routes.go:53-55`).
Fetch, XHR, WebSocket, and web storage are therefore neutered inside the
Worker, by design. All in-Worker memory is lost on a full browser refresh
or script reload, so any pack state accumulated across ticks (counters,
phases, latch flags, in-progress sequences) resets to cold start.

The Owner settled `(11)=a` on `avatarsample-m2-feedback`: provide ephemeral
state-machine memory backed by host-page RAM plus an async daemon RAM-only
mirror, so the latest accepted snapshot survives a full browser refresh
without disk writes, without weakening the sandbox, and without session
IDs or conversation content. The Owner-confirmed requirements below remain
the authority; the wire, timing, and safety mechanics are technical defaults
implementing those requirements.

Source anchors below identify the existing implementation precedents; the
ephemeral memory API and transport remain planned work. Hold returns are
`null` / `undefined` (`agents-plugin-tool/frontend/src/lib/companion-state-machine/types.ts#L77-L78`;
`agents-plugin-tool/frontend/src/lib/companion-state-machine/mixer-state.ts#L322-L324`).

## Decisions

### Confirmed requirements (Owner `(11)=a`, `avatarsample-m2-feedback`)

1. **Host-page RAM plus async daemon RAM mirror.** The host page holds the
   authoritative in-page snapshot and mirrors it asynchronously to daemon
   RAM, so the latest accepted snapshot survives a full browser refresh.
   In-flight async writes may be lost in a refresh race, and there is no
   daemon-restart persistence guarantee (daemon restart starts empty,
   matching the RAM-only precedents in
   `agents-plugin-tool/internal/wsdashboard/companion_brain_unread.go:12-18`
   and `companion_phone_presence.go:16-18`).
2. **Strictly no disk persistence.** Never touch the
   `companion_memory.go` durable Soul-file/Episodes-SQLite stores
   (`agents-plugin-tool/internal/wsdashboard/companion_memory.go#L22-L34`;
   `agents-plugin-tool/internal/wsdashboard/companion_soul.go#L80-L89`), and never write to `localStorage`, IndexedDB, Cache
   Storage, cookies, or files on this path. The memory path performs zero
   disk I/O.
3. **Sandbox stays closed.** `allow-scripts` without `allow-same-origin` on
   the iframe; `connect-src 'none'` on the bridge CSP; Worker timers,
   fetch, XHR, WebSocket, and storage remain neutered. The pack script gains
   no network or storage capability — only the two new optional `ctx`
   members below, mediated entirely by the trusted host page.
4. **Scoped per local principal plus pack.** The only principal is the
   existing single authenticated loopback `localViewer` (loopback peer plus
   loopback Host,
   `agents-plugin-tool/internal/wsdashboard/access.go:314-318`) together
   with the outer localhost authentication guard. GET requires authenticated
   local-owner `localViewer` (no LAN access); POST/DELETE additionally require
   `TrustedWrite`/same-origin (`access.go:320-334`). GET must not require an
   Origin header: ordinary same-origin refresh fetches need not send one.
   No LAN sharing, no new persistent browser ID, and
   no keying by session IDs or conversation content: the slot key is the
   pack ID only.
5. **Studio isolation.** Rig Studio
   (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sm-session.ts`,
   `sm-panel.ts`) never reads from or writes to the live dashboard daemon
   memory. Studio keeps its own sim-local context (`freshCtx()` at
   `sm-session.ts:203`, reset per pack at `sm-session.ts:575`, loaded via
   its own host at `sm-session.ts:486`) and must keep SM memory
   empty/sim-local — authoring experiments must not pollute, or be polluted
   by, the live companion's slot.
6. **Additive T0 transparent compatibility, degrading to T1 only for newer
   packs relying on optional `ctx.memory` on older hosts** — identical in
   shape to the existing `swapLaptop` precedent
   (`UpdateContext` at
   `agents-plugin-tool/frontend/src/lib/companion-state-machine/types.ts:77`;
   Worker-local capture at `worker-main.ts:130-133,154-171`; epoch-matched
   host commit at `update-host.ts:496,515`). All directions:
   - (i) **Older pack on newer host:** the pack never touches optional
     `ctx.memory` / `ctx.setMemory`; behavior is unchanged (**T0**).
   - (ii) **Newer pack on older host:** the pack guards via
     `ctx.memory` / `ctx.setMemory?.(...)` and does not crash when they are
     absent; a pack that *relies* on memory silently degrades to cold start
     (**T0/T1**, same degradation as an older host without `swapLaptop`).
   - (iii) **Newer browser on older daemon:** a 404 on the additive memory
     route is treated as empty and the page runs host-page RAM only —
     directly following the precedent at
     `companion_brain_unread.go:16-18` ("an older daemon answers that route
     404, which the page ignores") (**T0**).
   - (iv) **Older browser on newer daemon:** the endpoint is simply never
     called; daemon RAM stays empty for that pack (**T0**).
   - (v) **Bridge/host relay:** the bridge relays Worker replies verbatim
     after its type allowlist check
     (`agents-plugin-tool/frontend/src/companion-state-machine-bridge.ts:59-63`),
     and an older host ignores unknown reply keys (it reads only the keys it
     knows, e.g. `data["swapLaptop"]` at `update-host.ts:496`) (**T0**).

### Technical wire, lifecycle, and safety defaults (technical — no new Owner policy)

These mechanics implement the confirmed requirements above; none of them
introduce a new policy choice.

- **Wire shape (literal).** On the update-context (`ctx`) seen by pack
  scripts — `StateMachineContext` at `types.ts:169`, narrowed for update
  scripts as `UpdateContext` at `types.ts:77` — add two optional members:

  ```ts
  ctx.memory?: { schema: 1, value: Record<string, unknown>, savedAtMs: number }
  ctx.setMemory?(payload: { schema: 1, value: Record<string, unknown>, ttlMs?: number } | null): void
  ```

  `savedAtMs` is the host-stamped epoch-ms write time; `ctx.memory` is
  omitted entirely when unset or expired. `setMemory(null)` clears the
  slot. `ttlMs` is optional, must lie in `(0, 1800000]` when present
  (invalid provided values are rejected per validation below), and defaults
  to `1800000` ms (30 minutes).

- **Envelope and validation (3 layers — Worker, Host, Daemon).** `value`
  must be a JSON-serializable plain object: no array at the root, no
  functions/symbols/`undefined` leaves, no `NaN`/`Infinity`, maximum nesting
  depth 4, and rejection of `__proto__` / `constructor` / `prototype` keys
  at any depth. The UTF-8 JSON serialized envelope (the whole
  `{schema, value, ttlMs?}` payload and the stored
  `{schema, value, savedAtMs}` snapshot) must each independently be `<= 1024`
  bytes. Validate both representations before accepting a write, accounting
  for the host-stamped timestamp; an oversized snapshot is warn-dropped
  even when its write envelope fits. The daemon
  enforces this with `http.MaxBytesReader` plus an explicit length check,
  and the Worker/Host layers enforce the same bound before any relay.
  Invalid `setMemory` calls are **warn-dropped without striking or disabling
  the state machine** — mirroring the `gaze` validation precedent: malformed
  values drop only the offending field with a warning, never throw, no
  strike, and the rest of the update survives
  (`ai-docs/manuals/companion-pet-rigging.md:450-455`). The same warn-drop
  rule applies at the host and daemon layers (invalid host-received payload
  → drop + warn; invalid daemon request → 400, slot unchanged).

- **Absolute-expiry transport (6329).** Each accepted host write stamps
  `savedAtMs` once and keeps `expiresAtMs = savedAtMs + (ttlMs ?? 1800000)`
  alongside the snapshot in trusted-page RAM. POST keeps the original
  `{schema, value, ttlMs?}` body and carries the host timestamps in
  `X-Companion-Memory-Saved-At-Ms` and `X-Companion-Memory-Expires-At-Ms`
  headers. GET/POST responses return the snapshot body plus the original
  expiry in `X-Companion-Memory-Expires-At-Ms`. Metadata is not part of the
  pack-visible ctx shape or the 1024-byte JSON representations.
  The daemon validates finite safe-integer epoch milliseconds, a non-future
  saved time, and `savedAtMs < expiresAtMs <= savedAtMs + effectiveTtlMs`;
  missing, invalid, or already-expired metadata yields 400, slot unchanged.
  It preserves both timestamps rather than restamping at receipt. Coalescing,
  delayed writes, failed-mirror retries, and heartbeat retries reuse the same
  original deadline; an expired pending write is dropped, never revived.
  Bootstrap validates the response deadline, drops malformed/expired data,
  and seeds the host with the remaining lifetime without restarting TTL.
  Only the bounded snapshot enters `ctx.memory`; expiry remains host-local
  transport/store metadata. Clearing remains an idempotent DELETE.

- **Synchronous first-update read and non-blocking refresh bootstrap.** In
  `dashboard-companion-state-machine.js` `start()` (`:792-837`, fetchScript
  branch at `:823`), fetch the daemon RAM snapshot in parallel with
  `fetchScript`, bounded by a short timeout (e.g. 500 ms; 404, timeout, or
  network error yields empty and never stalls boot). Seed host-page RAM
  **before** `loadConductor` (`:691-697`) calls `host.load()`, and expose it
  through `getCtx()` (`:628-636`) → `buildContext(rawCtx)` in `dto.ts`
  (`buildContext` at
  `agents-plugin-tool/frontend/src/lib/companion-state-machine/dto.ts:214`)
  so the very first `update()` sees `ctx.memory` synchronously — outside
  the Worker 200 ms init window (`INIT_TIMEOUT_MS = 200` at `types.ts:324`,
  enforced in `host.ts:554-562`). No post-init async memory injection into
  an already-running Worker. Restore and read using the original absolute
  deadline from the response metadata, never the default TTL.

- **Piggyback write path (`swapLaptop` precedent).** Capture
  `ctx.setMemory(...)` inside `worker-main.ts` `callUpdate` (`:128-171`),
  next to the existing `swapRequested` capture (`:130-133`): validate and
  structured-clone the payload Worker-side, attach it to the `update-result`
  reply only on a clean `update()` return, guarded by the existing
  generation/seq/epoch discipline (the `update-result` reply type at
  `types.ts:386-387` gains an optional memory key, exactly as it carries
  `swapLaptop`/`pendingEpoch` today). **Crucial edge case:** if `update()`
  returns `null` / `undefined` (no state, i.e. the current code would emit `alive` or
  nothing at `:157` / `:174-178`) while calling `setMemory(...)`, still emit
  an `update-result` carrying the pending memory write — do not drop
  `setMemory`-only hold ticks, and never emit extra state-machine updates to
  flush a write. Errors, protocol errors, and strikes never commit memory
  writes (only clean returns commit, as with `swap` at `worker-main.ts:154-155`).

- **Change-driven throttling and host-RAM-first commit.** The host page
  updates its in-memory snapshot immediately on each valid accepted write,
  so the next SM tick reads the updated `ctx.memory` synchronously with no
  round-trip. The async daemon mirror (`POST`/`DELETE`) is coalesced:
  mirror only on canonical-JSON change, with a minimum mirror interval of
  `750ms` between requests (preventing 20 Hz HTTP chatter while supporting
  ~300 B peak payloads and a 15 s heartbeat smoothly). Mirror failures are
  swallowed (host RAM remains authoritative for the page lifetime; the next
  accepted change or heartbeat retries with the original timestamps;
  expired pending data is not mirrored).

- **Primary-conductor-only slot isolation (fallback protection).** The
  fallback sandbox loads the default script with
  `packId: att.pack.id` (`dashboard-companion-state-machine.js:665-678`,
  `host.load` at `:677`), i.e. the *same* pack id as the primary conductor.
  Bind memory read/write **only** to the primary pack conductor so the
  fallback default script never reads or clobbers the active pack's slot.
  The host-side memory slot must be inert (empty read, dropped writes) for
  any non-primary conductor.

- **Daemon RAM-only route and caps.** Add an additive route under
  `registerCompanionPackRoutes`
  (`agents-plugin-tool/internal/wsdashboard/companion_pack_routes.go:15-33`,
  which already delegates to `registerCompanionStateMachineRoutes` at
  `:31`): `GET`/`POST`/`DELETE
  /api/companion/packs/{id}/state-machine/memory`, with the exact URL
  pattern aligned to the existing state-machine route registration
  (`companionPacksRoute + "/{id}/state-machine"` at
  `companion_state_machine_routes.go:45-51`;
  `companionPacksRoute = "/api/companion/packs"` at
  `companion_pack_routes.go:13`). Gating: `localViewer` on `GET`;
  `localViewer` + `TrustedWrite` same-origin on `POST` and `DELETE`,
  following `companionTrustedPost`
  (`agents-plugin-tool/internal/wsdashboard/companion_pack_install_routes.go:38-57`)
  — note that helper is POST-only (`:42-46`), so `DELETE` either generalizes
  the helper's *semantics* (local → 404 without it, same-origin → 403
  without it, `access.go:320-329`) or inlines the equivalent check; do not
  weaken either branch. Validate pack membership against the already
  published RAM catalog (`companionPacks.active.Load()` followed by `byID`):
  unknown pack → 404. Do not call `snapshot()` in any memory handler:
  `companion_pack_store.go:116-125` may invoke `load`, which scans disk at
  `:136-170`. When no catalog is published yet, answer 503 without loading
  it; the existing normal catalog/script paths initialize it outside the
  memory request. No eager full-pack startup preload is introduced. This
  does not discard an existing mirror on a cold daemon: restart clears RAM,
  and a mirror cannot have been accepted before its pack was known.
  Install/reload/uninstall publication remains the membership authority;
  handlers read the current atomic catalog so removed packs still get 404.
  Store shape is a process-global, mutex-guarded, in-RAM map keyed by pack
  ID with a bounded slot count (e.g. 64 pack slots, matching
  `companionMessengerPresenceMaxClients` at
  `companion_phone_presence.go:30`), lazy TTL expiry on access (30 min max,
  never extended past the stored deadline), last-writer-wins across local
  tabs (no session IDs), and full clearance on daemon restart. Responses
  use `Cache-Control: private, no-store`; GET/POST carry the original expiry
  metadata described above. Store and expose the exact accepted host
  timestamps, never `daemon receipt time + ttlMs`.

- **Documentation and pack-author contract.** Update
  `ai-docs/manuals/companion-pet-rigging.md` (and
  `optimize-prompt.md` / the reference contract docs if applicable)
  documenting: the optional `ctx.memory` / `ctx.setMemory?.(...)` guards,
  the 1 KiB serialized envelope, the 30 min TTL and invalid-`ttlMs` rejection, the
  host-stamped `savedAtMs`, the no-disk/no-session-content rule, the
  primary-conductor-only binding, Studio isolation, and the T0/T1
  compatibility directions above.

### Settled fact-population gaps

- (6326) Lead-confirmed drafting correction: GET requires authenticated
  local-owner `localViewer`; POST/DELETE additionally require
  `TrustedWrite`/same-origin. Owner `(11)=a` required local principal plus
  pack and no LAN sharing, not an Origin-bearing GET. This matches
  `access.go:314-334` and preserves ordinary refresh bootstrap reads.
- (6327) Both the write envelope and host-stamped snapshot independently
  satisfy the 1024-byte UTF-8 JSON bound. This prevents timestamp overhead
  from producing an unreadable or oversized accepted snapshot.
- (6328) Reject an explicitly provided invalid `ttlMs` (Worker/Host
  warn-drop; daemon 400, slot unchanged); omission uses 1800000 ms.
  Rejection keeps the shared validation predicate and existing invalid-input
  handling consistent across all three enforcement layers.

### Settled autonomous review corrections

- (6329) Explicit host/daemon timestamp headers over reconstructing TTL from
  the default: custom TTLs survive refresh and delayed retries without
  extending the original deadline; the pack-visible snapshot stays additive.
- (6330) A RAM-only current-catalog lookup over `snapshot()` in the memory
  handlers: the latter can scan disk on first use. A cold unpublished catalog
  yields 503; normal catalog/script loading remains outside this path,
  preserving zero memory-request disk I/O and lazy full-pack loading.

### Rejected alternatives

- (6329) **Restarting TTL at bootstrap or daemon receipt:** rejected because
  it extends the original custom-TTL deadline during refresh or retry.
- (6330) **Calling lazy `snapshot()` or eagerly loading every pack at startup:**
  rejected because the former violates zero request-path disk I/O and the
  latter introduces unnecessary cold-asset residency and startup work.
- (6326) **Adding a separate same-origin read check (Option b):** rejected
  by the lead; it is not an Owner requirement and imposes an unnecessary
  browser GET constraint. Keep authenticated local-only reads and origin
  checks for writes.
- (6327) **Checking only the write-envelope size:** rejected because adding
  `savedAtMs` can exceed the snapshot limit.
- (6328) **Clamping invalid provided TTLs:** rejected because it silently
  accepts malformed input and conflicts with the shared validation rule.
- **Disk/SQLite persistence** (including reusing `companion_memory.go`):
  rejected per Owner `(11)=a` — refresh survival is required, daemon-restart
  survival is explicitly not.
- **Weakening the iframe/Worker sandbox or CSP** (e.g. `allow-same-origin`,
  adding `connect-src`, exposing fetch/storage to the pack): rejected per
  `(11)=a`; the sandbox stays closed and all memory mediation happens in the
  trusted host page.
- **Sharing memory across LAN or keying by session IDs / persistent browser
  IDs / conversation content:** rejected per `(11)=a`; scoped to local
  principal + pack only.
- **Striking/disabling the SM on an invalid memory payload:** rejected;
  warn-drop follows the `gaze` precedent
  (`companion-pet-rigging.md:450-455`).
- **Binding memory to the fallback conductor:** rejected; the fallback loads
  under the same pack id (`dashboard-companion-state-machine.js:677`) and
  would clobber the primary slot.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Read and follow every manual whose `AGENTS.md` Implementation Conventions
  `paths` cover the touched files, in particular:
  `ai-docs/manuals/shipped-surface-boundary.md` (any shipped string/contract
  text, including the reference docs and pack-author contract),
  `ai-docs/manuals/release-compatibility.md` (this is a cross-version
  surface: `ctx` shape, bridge reply keys, and a new HTTP route — directional
  T0–T4 analysis per the Decisions above),
  `ai-docs/manuals/performance.md` (zero disk I/O and no file touches on the
  memory path; bounded RAM working set; no per-tick HTTP chatter),
  `ai-docs/manuals/testing.md` (unified test wait criteria; see below),
  `ai-docs/manuals/dashboard-style.md` (any dashboard UI touch),
  `ai-docs/manuals/frontend-authoring.md` (TypeScript/DTO/Worker/host
  authoring contract), and
  `ai-docs/manuals/live-ui-workflow.md` (frontend asset rebuild workflow for
  the generated dashboard/companion modules), plus
  `ai-docs/manuals/companion-pet-rigging.md` (SM contract, `swapLaptop` and
  `gaze` precedents).
- **Strict zero-disk-I/O on the memory path:** no SQLite (`companion_memory.go`
  untouched), no `localStorage`/IndexedDB, no file writes, no cookie-based
  storage — host-page RAM plus daemon RAM only.
- **No session IDs, no conversation content, no persistent browser ID** in
  keys, payloads, logs, or telemetry on this path; slot key is pack ID only.
- **Unified test wait criteria** (`ai-docs/manuals/testing.md`): every new or
  modified Go test uses `wstestutil` positive waits
  (`Wait`/`WaitSignal`/`WaitContext`/`WaitDeadline`) — no new
  `time.Sleep`/`time.After`/raw timers/`WithTimeout` positive budgets;
  timeout-error paths use a fake clock or the short-timeout helpers;
  negative/quiescence checks use a causal barrier or the annotated
  `testwait` escape. No new baseline rows in the wait ratchet.
- The sandbox contract must not regress: iframe `sandbox="allow-scripts"`
  (no `allow-same-origin`), bridge CSP `connect-src 'none'`, Worker
  fetch/XHR/WS/storage/timer neutering all unchanged.
- The memory handlers use only the published RAM catalog and never invoke
  lazy catalog loading; a cold nil catalog answers 503 without file I/O.
- Studio (`sm-session.ts`/`sm-panel.ts`) must not import or call the live
  dashboard memory route or host-RAM slot; add a test that pins this.

## Prior Decisions

- 261206-feat-companion-animgraph-montage-declarative-mixer (2026-12-06, commit): "Keep laptop swap epochs and the first pending deadline." — bearing: constrains
- 7f776ce132 (2026-12-13, commit): "Invalid future gaze shapes warn/drop without striking the pack (T1 cosmetic cap)." — bearing: supports
- 3560677dfc (2026-12-02, commit): "Generated module names: companion-state-machine-bridge.mjs (inlined by Go into the nonce'd bridge HTML) and companion-state-machine.mjs (host, served under /s/)." — bearing: constrains
- 261128-feat-ws-companion-soul-memory-and-pacing (2026-11-28, commit): "261128-feat-ws-companion-soul-memory-and-pacing: Phases 1-3 merged and closed in .done/" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names types.ts, dto.ts, worker-main.ts, update-host.ts, dashboard-companion-state-machine.js and a new daemon route file. |
| scope.surface | cross-module | Pack UpdateContext and Worker relay cross the sandbox, trusted page and daemon HTTP boundary. |
| scope.new_public_symbol | yes | Pack-visible ctx.memory and ctx.setMemory; additive /api/companion/packs/{id}/state-machine/memory route. |
| scope.new_type_contract | yes | Optional memory snapshot and setMemory payload extend UpdateContext and the update-result reply. |
| scope.test_surface | new-files | Phase 1 requires a new memory-route test file plus existing frontend and browser suites. |
| complexity.reuse_points | confirmed | worker-main.ts#L128-L178 capture; update-host.ts#L496-L530 commit; companion_pack_routes.go#L120-L124 known-pack lookup. |
| complexity.side_effect_risk | moderate | Async mirrors and shared local tabs can race with refresh, expiry and primary-conductor replacement. |
| risk.correctness | high | First-update bootstrap, memory-only holds, stale replies, TTL and mirror ordering must agree across three enforcement layers. |
| risk.fit | moderate | Existing swap relay and local route patterns fit; fallback and Studio require separate slot binding. |
| risk.test | high | Refresh survival and Studio isolation require browser coverage alongside Worker and race-tested daemon checks. |
| risk.security_or_contract | high | Untrusted pack payloads cross the closed sandbox into a local authenticated route; validation and origin gates are contractual. |

## Phases

### Phase 1: Companion SM ephemeral memory across sandbox DTO/Worker/Host, live page bootstrap, daemon RAM mirror, Studio isolation, and tests

Implement the full slice in one bounded phase:

- **Contract spine (DTO/types).** Extend `StateMachineContext`
  (`types.ts:169`) / `UpdateContext` (`types.ts:77`) with the optional
  `memory` and `setMemory` members in the literal wire shape above, and add
  the Worker→host memory key to the `update-result` reply type
  (`types.ts:386-387`) mirroring `swapLaptop`/`pendingEpoch`. Teach
  `buildContext` (`dto.ts:214`) to copy a validated `memory` snapshot from
  the raw host context and to never copy functions from raw input (existing
  rule at `dto.ts:211-212` must still hold for the new key).
- **Envelope validation (shared rules, 3 enforcement layers).** One
  validation predicate encoding: plain-object root (no arrays), depth ≤ 4,
  no `__proto__`/`constructor`/`prototype` keys, JSON-serializable leaves
  only (reject functions/symbols/`undefined`/`NaN`/`Infinity`/bigint),
  serialized write envelope and host-stamped snapshot each ≤ 1024 bytes,
  `schema === 1`, `ttlMs` in
  `(0, 1800000]` when present (reject invalid provided values, never clamp). Enforce in the Worker (pre-clone check),
  in the host update path (post-reply, pre-commit; warn-drop only), and in
  the daemon (400 on violation, slot unchanged).
- **Worker capture (`worker-main.ts:128-171`).** In `callUpdate`, alongside
  `swapRequested` (`:130-133`), capture `setMemory` payloads into a pending
  slot (last call in the tick wins; `null` = clear). Attach the cloned,
  validated pending write to `update-result` only on clean return
  (`:154-155` discipline). Emit `update-result` for `setMemory`-only `null` / `undefined`
  ticks (extend the emit condition at `:157` with "pending memory write
  present"); never commit writes on error/protocol-error/strike paths;
  never synthesize extra `update()` calls.
- **Bridge passthrough.** Confirm the bridge reply relay
  (`companion-state-machine-bridge.ts:59-63`) passes the new key verbatim
  via the existing `REPLY_TYPES` allowlist (add/verify the reply type is
  already covered; no per-key filtering in the bridge).
- **Host commit (`update-host.ts`).** On `update-result`, after the
  existing state validation and next to `maybeCommitSwap`
  (`update-host.ts:496,515,525-530`), validate and commit the pending
  memory write into the injected host memory slot: host stamps
  `savedAtMs` and absolute `expiresAtMs` once, applies TTL, and exposes the
  updated snapshot to the next
  tick's `ctx.memory` synchronously. Invalid payloads warn-drop (diagnostic
  warning, no strike, no fallback, state handling unaffected). Hold-reply
  path (`:525-530`) must also commit a memory-only write. Gate the slot to
  the primary conductor only (fallback conductors get empty reads and
  dropped writes).
- **Live page bootstrap (`dashboard-companion-state-machine.js`).** In
  `start()` (`:792-837`), start the daemon-snapshot fetch in parallel with
  `fetchScript` (`:823`) under a bounded (~500 ms) timeout/abort; treat
  404/timeout/error as empty. Seed host-page RAM before `loadConductor`
  (`:691-697`) → `host.load()`, and thread the snapshot through `getCtx()`
  (`:628-636`) so the first `update()` reads `ctx.memory` synchronously.
  Carry/restore the original deadline through the specified HTTP metadata;
  delayed and heartbeat retries never restamp it. Missing/invalid/expired
  response metadata yields empty memory.
  Wire the change-driven mirror: canonical-JSON change detection, ≥750 ms
  minimum interval coalescing, `POST` on set / `DELETE` on clear, swallow
  mirror errors, `credentials: "same-origin"`, `Cache-Control` respected.
  Rebuild the generated frontend assets per `live-ui-workflow.md` (do not
  hand-edit generated bundles beyond the source-driven rebuild).
- **Daemon RAM mirror (new route file, e.g.
  `companion_state_machine_memory_routes.go`).** Register
  `GET`/`POST`/`DELETE /api/companion/packs/{id}/state-machine/memory`
  from `registerCompanionPackRoutes` (`companion_pack_routes.go:15-33`)
  following the pattern at `companion_state_machine_routes.go:45-51`.
  In-RAM store: mutex-guarded map packID → {envelope, expiresAt}, max 64
  slots (evict/reject deterministically past the cap — reject new packs
  with 429/503 rather than evicting live slots), lazy expiry on read,
  LWW across tabs, empty on restart, `http.MaxBytesReader` body bound with
  independent 1024-byte write-envelope and snapshot checks, known-pack
  validation via a RAM-only current `active.Load().byID` lookup (nil → 503;
  unknown → 404; never call lazy `snapshot()` from these handlers), `localViewer` on GET and
  `localViewer` + `TrustedWrite` same-origin on POST/DELETE (404 without
  local, 403 without same-origin, per `access.go:320-329` and the
  `companionTrustedPost` semantics at
  `companion_pack_install_routes.go:38-57`). `GET` returns the stored
  snapshot or 404/empty when unset/expired (page treats both as empty);
  `POST` validates and preserves the host timestamps from the specified
  headers, stores and returns the host-stamped snapshot shape plus original
  expiry metadata; `DELETE` clears and is idempotent.
- **Studio isolation.** Ensure `sm-session.ts` builds ctx only from its
  sim-local raw context (`freshCtx` `:203`, `rawCtx()` `:267`, load at
  `:486`) with no `memory` seeding from the daemon route and no mirror
  writes; `sm-panel.ts` adds no memory UI/transport. A pack script calling
  `ctx.setMemory` in Studio must be harmless (warn-drop or sim-local no-op)
  and must not strike.
- **Pack-author documentation.** Update
  `ai-docs/manuals/companion-pet-rigging.md` (near the `swapLaptop`
  contract at `:418-419` and the `gaze` warn-drop precedent at
  `:450-455`) and any applicable reference/`optimize-prompt.md` contract
  text: optional guards, envelope limits, TTL, `savedAtMs`, no-disk rule,
  primary-conductor binding, Studio isolation, T0/T1 directions.

Verification (all must pass; narrow-first during development, one full
focused pass before handoff):

- **Go tests** (`internal/wsdashboard`, new memory-route test file, following
  the existing companion route test patterns): GET empty → 404/empty;
  POST then GET round-trip per known pack; unknown pack → 404 on GET/POST/
  DELETE; non-local viewer → 404 on GET/POST/DELETE; local but cross-origin
  POST/DELETE → 403; oversized body, >1024-byte write envelope, or a
  write envelope that fits but whose stamped snapshot exceeds 1024 bytes →
  400 with slot unchanged; schema≠1, array root, depth>4, `__proto__` key, NaN/Infinity
  leaves → 400; TTL expiry (fake clock) → GET empty after deadline, invalid `ttlMs`
  rejected without changing the slot; custom TTL and delayed/retried POST
  preserve the original expiry; missing/invalid/expired timestamp metadata
  returns 400 unchanged; cold nil catalog returns 503 without touching files,
  warm known/unknown/removed packs preserve success/404 with zero file touches
  on GET/POST/DELETE (instrument the store opener after setup);
  authenticated local GET without Origin succeeds; DELETE clears and is idempotent; 64-slot cap rejects new
  pack without evicting existing slots; concurrent POSTs from two tabs are
  race-safe LWW (`-race` on the focused package tests); daemon-restart
  emptiness pinned by a fresh-store unit test. Use unified wait criteria — no new sleeps per `testing.md`.
- **Frontend/Node unit tests** (companion-state-machine suites): `dto.ts`
  `buildContext` copies valid `memory`, drops invalid/function-bearing
  memory, omits when unset; `worker-main` captures `setMemory` on clean
  return, emits `update-result` on `setMemory`-only hold, drops writes on
  throw/protocol-error, last-call-wins within a tick, clear via `null`;
  `update-host` commits validated writes with host-stamped `savedAtMs`,
  warn-drops invalid writes with no strike/fallback, commits on hold
  replies, and ignores memory keys from non-primary conductors; envelope
  validator unit cases for every rejection rule above (root array, depth,
  dangerous keys, non-finite numbers, >1024 bytes serialized for either
  representation, and invalid TTL rejection). Host fake-clock checks restore
  custom deadlines and omit expired memory; mirror coalescing and retries
  retain timestamps instead of extending expiry.
- **Browser/asset verification:** rebuild frontend assets per
  `live-ui-workflow.md`; run the focused dashboard companion browser tests
  (sandbox CSP/`allow-scripts` assertions unchanged) plus a refresh-survival
  check: pack writes memory → full page reload → first `update()` receives
  the snapshot synchronously as `ctx.memory` with its original custom-TTL
  deadline; refresh just before expiry must not grant a fresh default TTL,
  and delayed/retried mirrors must not revive expired data; daemon 404 (older daemon
  simulation) boots with empty memory and host-RAM-only operation; Studio
  simulator session shows no daemon memory read/write (network/assertion
  check) and a `setMemory`-calling script runs without strikes.
- **Compatibility spot-checks:** older-pack script (no memory access) runs
  unchanged on the new host; newer-pack script with guarded
  `ctx.setMemory?.(...)` runs on a host build without the feature (simulate
  by omitting the members) without crashing.

### Result (837af7c553) - 2026-12-21

The primary live pack reads a validated snapshot on its first update and
commits changes on clean replies, including holds. The page mirrors changed
values asynchronously at most once per 750 ms per pack. The daemon checks
the published pack catalog without opening files, requires a local viewer
and checks same-origin writes. A cold catalog returns 503 and a known empty
slot returns 204. The 64-slot daemon store rejects overflow with 429.
Refresh can lose writes still waiting to mirror. Restart clears daemon RAM.

The ready memory wire contract is unchanged. `types.ts:77–83,177,396`
keeps data cloneable and the setter local to the Worker. The bridge
already relays the reply at `companion-state-machine-bridge.ts:59–63`.
Older packs and browsers remain T0. New browsers use page RAM with an
older daemon (T0, 404 at `live-memory.ts:286`). Guarded newer packs on older
hosts cold-start with at most T1 cosmetic degradation. The host accepts
positive fractional TTLs. Integer expiry headers use the original stamp
plus the whole milliseconds of lifetime, so sub-ms writes expire before
mirroring. Default conductors and Studio have no live memory binding.

Verification

- Built 95 frontend bundles. One size warning came from the unaffected
  `remote-chat.mjs` entry (1.1 MB, `frontend/build.mjs:178–191,247`).
- `npm run --prefix frontend verify` passed typechecking, 7,291 tests,
  `TestFrontendSourceContract` and `TestJSTestwaitRatchet`. All six
  optional Chromium skips passed separately with Playwright enabled.
- The focused Go race run passed 30 tests, including cold 503, zero
  instrumented pack opens, timestamp and size boundaries, auth,
  capacity, restart and concurrent writes. `TestTestwaitRatchet`,
  `TestWindowsTestStaticGuards` and `TestEveryEnglishKeyIsUsed` passed.
- Browser sandbox/CSP, memory and authority checks passed. Aligned clocks
  proved first-update recovery after reload, original expiry, delayed POST
  rejection, 404 operation and Studio isolation. Package asset generation
  with `--check` and `git diff --check` passed.
- Three older browser failures matched a clean checkout of
  `1012c703f45ee5d8bfd087ad20afd0edc163072a`. From `agents-plugin-tool`,
  `go test -tags browser -v -count=1 ./internal/wsdashboard -run '^TestCompanionStateMachine(Stage|DefaultPackAuthority|Studio)Browser$'`
  exited 1 on that base. `companion-state-machine-stage.browser.cjs:159`
  timed out in `checkDefault` after 15000 ms following preference reset.
  `companion-state-machine-default-pack.browser.cjs:279` failed “phone
  hidden at desk” during `phone_glance`. The “no script, no engine”
  assertion at `companion-state-machine-studio.browser.cjs:136` received
  `active` instead of `undefined`. The lead reserved all three for separate
  follow-up. The baseline checkout was released.

Full independent review covered
`1012c703f45ee5d8bfd087ad20afd0edc163072a..837af7c553dc6d97b7dbe849031e3e42c52a5094`.
Correctness, fit, test and performance recorded clean large-tier receipts.
No reviewer requested escalation. One minor test limitation remains.
`companion-state-machine-memory.browser.cjs:135` counts rendered frames
and cannot establish that a further Worker tick ran. Separate expression
transitions and daemon responses verify expiry and older-daemon behavior.
