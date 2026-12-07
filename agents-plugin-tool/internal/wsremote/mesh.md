# Agent mesh: daemon contract

This contract covers daemon-to-daemon E2EE mail between hosts of one account;
daemon-driven group room traffic extends the same transport and payload union
(see [rooms.md](rooms.md)).
The relay side (`/v1/mesh/ws`, frames, queues, pause records) is in
`internal/wsremoterelay/README.md` (`## Agent mesh`, `## Mesh pause records`).
Every behavior below is additive:
- a host that is not an account member connects to nothing new, and a host with
  `mesh_enabled` OFF advertises no sessions or room capabilities and sends no
  new agent mail or room fan-out;
- legacy browser remote chat, `pwa`-mode group rooms (and their `max_hops`
  cap), and browser `remote_peers` for ordinary conversations are unchanged;
  daemon-driven group rooms are additive and capability-gated (see
  [rooms.md](rooms.md)).

## Keys and envelopes

- **Peer keys.** A peer's X25519 key comes only from that host's newest valid
  certificate in this daemon's verified roster. A key from a relay frame or a
  payload is never used. The local key is the host identity X25519 key, the
  same key that pairing uses.
- **Directional key.** The key for direction src→dst is
  `sharedKey(own X25519 private, peer X25519 public, salt = account_id + ":" + src_host + ":" + dst_host, info = "ws-remote-mesh-v1/envelope")`.
  Both ends derive the same key for one direction. Swapping the salt order
  gives the other direction. The info string is distinct from every
  `ws-remote-e2e-v1/*`, `ws-remote-pair-v1/*` and `ws-remote-account-v1/*`
  label.
- **AAD.** The canonical JSON
  `{"v":1,"account_id":"…","src_host":"…","dst_host":"…","envelope_id":"…"}`,
  with members in exactly that order (the same technique as `EnvelopeAAD`).
- **Ciphertext.** `sealWire(key, random 24-byte nonce, plaintext, AAD)`, the
  v1 envelope wire form. The envelope ID comes from `RandomEnvelopeID`.
- **Go API (`mesh_crypto.go`).**
  - `DeriveMeshKey(privateKey, peerPublic []byte, accountID, srcHost, dstHost string) ([]byte, error)`
  - `MeshAAD(accountID, srcHost, dstHost, envelopeID string) ([]byte, error)`
  - `SealMesh(...)` and `OpenMesh(...)`
  - Inputs are validated: the account ID is 32 lowercase hex characters, host
    IDs match `[a-z0-9_-]{8,64}`, src ≠ dst, and the envelope ID is valid.
- **Vector.** `testdata/mesh_vectors.json` fixes seeds for hosts A and B, the
  account ID, an envelope ID, a wire nonce and a plaintext. It records the
  per-direction key hex, the AAD and the sealed wire. Go regenerates and
  compares them. Opening fails with the reversed direction and with the AAD's
  `dst_host` swapped.

## Payload (plaintext JSON)

`{"v":1,"kind":"…","sent_at":"<RFC3339 UTC>", …kind member}`. An unknown
`kind` is acknowledged and ignored, for forward compatibility.

| kind | member |
|---|---|
| `directory_snapshot` | `"entries":[SessionDirectoryEntry…]`, the `directory.go` shape, `remote_bound` sessions only |
| `directory_delta` | `"upsert":[SessionDirectoryEntry…],"remove":["<session_reply_id>"…]` |
| `mail` | `"mail":{"mail_id","from_session","from_label","to_session","text","hops"}` |
| `receipt` | `"receipt":{"mail_id","status","reason"}` |
| `roster_head` | `"head":{"seq","hash"}`, the sender's verified roster head |
| `breaker` | `"breaker":{"from_session","to_session","until"}`: the sender opened the loop breaker for its session `from_session` and the receiver's session `to_session` |
| `host_capabilities` | `"features":[string…]`, peer feature flags (e.g. `daemon_room_fanout` while `mesh_enabled` is ON), sent immediately before every `directory_snapshot`; see [rooms.md](rooms.md) |
| `room_manifest` | `"manifest":RoomManifest`, replication of a device-authored group room manifest; see [rooms.md](rooms.md) |
| `room_event` | `"room_event":{"origin_event_id","conv_id","from_session","from_label","text","hop","reset_event_id","manifest"}`, daemon-driven group room delivery with embedded manifest; see [rooms.md](rooms.md) |
| `room_control` | `"control":{"conv_id","action","control_id","manifest"}`, group room control (`pause`, `resume`, `reset_hops`) with embedded manifest; see [rooms.md](rooms.md) |

- **`mail`.**
  - `mail_id`: 32 lowercase hex characters (16 random bytes).
  - `from_session` / `to_session`: session reply IDs.
  - `from_label`: the sender session's label, 1..128 bytes.
  - `text`: the message body.
  - `hops`: integer ≥ 0. It is diagnostics only: one more than the hops of
    the mesh mail most recently delivered to the sending session, or 0. There
    is no cap.
  - The sealed envelope must fit the relay ciphertext limit. A send that would
    not fit is refused before any write, with `invalid_request` and the
    detail `message too large for the agent mesh`.
- **`receipt`.**
  - `status` is one of:
    - `delivered`: admitted to the mailbox;
    - `consumed`: a manual-poll session claimed the mail. This is the mesh
      form of `consumed_by_cli`;
    - `refused`.
  - `reason` is `""` for `delivered` and `consumed`. For `refused` it is one
    of
    `mesh_disabled`, `not_remote_bound`, `unknown_session`,
    `session_unavailable`, `loop_breaker`.
- **`breaker`.**
  - `until` is RFC3339 UTC.
  - The receiver accepts it only when `to_session` is a local session. It
    installs the breaker for the pair (src_host, `from_session`) ↔
    (local, `to_session`) until the earlier of `until` and receipt time +
    `meshBreakerOpen`, so a peer cannot hold a pair closed for longer.
  - It posts the breaker notice and the dashboard and PWA notices only when
    that pair had no open breaker. An already-open pair is left unchanged.
  - No agent mail is delivered.

## Mesh handles (remote-mailbox.sqlite)

- **Handle derivation.** A mesh correspondent is `id:remote-<24 hex>`, where
  the hex is the first 24 characters of SHA-256 of
  `"ws-remote-mesh-v1/handle\n" + owner_session_reply_id + "\n" + peer_host_id + "\n" + peer_session_reply_id`.
  - This fits the existing grammar `^remote-[a-z0-9]{8,24}$`.
  - The handle is stable and computed without writes, so discovery can list
    it.
  - It is owner-scoped: two local sessions get different handles for the
    same remote session.
  - A derived handle equal to an existing `remote_peers` handle is never
    used.
- **Additive tables.** `user_version` stays 1.
  - `remote_mesh_peers(handle PK, session_reply_id, peer_host_id, peer_session_id, peer_host_label, peer_session_label, created_at, updated_at)`
    is written on the first inbound or outbound mesh mail for a handle. Label
    changes are written as row updates.
  - `remote_mesh_dedupe(src_host_id, mail_id, session_reply_id, status, reason, consumed, created_at, delivery_key, request_json, delivery_json, PRIMARY KEY(src_host_id, mail_id))`
    has the same lifecycle and retention as `inbound_dedupe`: 7 days and
    10,000 completed rows.
  - `remote_mesh_outbox(seq INTEGER PRIMARY KEY AUTOINCREMENT, kind, mail_id, handle, session_reply_id, peer_host_id, peer_session_id, payload_json, state, pause_gen, created_at, accepted_at, UNIQUE(kind, peer_host_id, mail_id))`
    holds every durable outbound mesh payload.
    - `kind` is `mail`, `receipt`, `breaker`, `room_manifest`, `room_event`, or
      `room_control` (see [rooms.md](rooms.md) for the room kinds).
    - `state` is `pending` (not yet accepted by the relay) or `accepted`.
      Only `mail` rows use `accepted`, where they wait for a receipt.
      Non-`mail` rows (`receipt`, `breaker`, and room kinds) are deleted once
      the relay accepts them.
    - `pause_gen` is the held `pause_seq` when the row was written.
    - A `receipt` row's `mail_id` is the inbound mail's ID.
  - An older binary never reads these tables. Browser `remote_peers`,
    `inbound_dedupe` and `outbox` never hold mesh rows.
- **Conversation kind.** In memory, a mesh peer is a `PeerRecord` with
  `ConvKind: Mesh` (`"mesh"`), `ClientID: "mesh/<peer_host_id>"` and
  `ConvID: <peer_session_id>`. It is never written to `remote_peers`.

### Store seam (`mesh_peers.go` and companions; cosmetic renames allowed)

- **Gate.** `SetMeshGate(MeshGate)` installs the bridge's eligibility
  snapshot. `MeshGate` methods read lock-free snapshots and never call into
  the Store.
  - `LocalAllowed(sessionReplyID) error` covers four refusals: the account is
    not a member, `mesh_enabled` is OFF, the mesh is paused, or the session's
    binding is not `remote_bound`.
  - `PeerAllowed(peerHostID) error` refuses when the peer is not an active
    member host, or is this host.
  - `LoopCheck(edge, text) LoopVerdict` evaluates without mutation. It
    reports whether the pair's breaker is open, or whether this message would
    trip it, together with `until`.
  - `LoopRecord(edge, text)` records one observation, and opens the breaker
    when the observation trips it. The engine then posts the notices and
    queues the `breaker` payload.
  - Here `edge` is (src host, src session) → (dst host, dst session).
- **Directory.** `SetMeshDirectory([]MeshPeerSession{HostID, HostLabel, SessionID, SessionLabel})`
  holds the sessions the peers currently expose, in memory, from the engine.
  `MeshPeers(owner) []MeshPeerView{Address, HostLabel, SessionLabel}` serves
  discovery: one entry per exposed session, sorted by host label, then session
  label, then address.
- **`ValidatePeer` / `SendReply`.** A handle missing from `remote_peers`
  resolves through `remote_mesh_peers`, or through the current mesh directory
  derivation. A mesh handle validates only when all of these hold:
  - its owner equals the caller;
  - `LocalAllowed(caller)` passes;
  - `PeerAllowed(peer host)` passes;
  - the pair's breaker is closed.

  Otherwise it is refused before any write.
- **Mesh `SendReply`.** `LoopCheck` runs first.
  - **Breaker open.** The send is refused.
  - **This send would trip the breaker.** The send is refused with the
    breaker refusal and nothing is written. The observation is recorded,
    which opens the breaker, and the trip path runs: a local notice, then
    the `breaker` payload to the peer.
  - **Otherwise.** One `mail` row is written in the `pending` state, plus
    the `remote_mesh_peers` row if it is missing, and the observation is
    recorded after that commit. It is a durable outbox, like `outbox`.
- **Mesh `SystemNotice`.** Does nothing over the mesh: it logs and returns
  nil. Receipts already report the delivery outcome, and a notice delivered as
  mail could start a loop.
- **Inbound.** `AdmitMesh(ctx, MeshInbound{SrcHostID, SrcHostLabel, MailID, FromSession, FromLabel, ToSession, Text, Hops}) (MeshAdmitResult{Handle, Status, Reason, Duplicate}, error)`.
  - **Dedupe.** It dedupes on (src_host, mail_id) through
    `remote_mesh_dedupe`, under a per-key flight like `AdmitInbound`. A
    duplicate returns the recorded outcome. It never consults or mutates the
    loop detector, and it re-queues its receipt only when no receipt row is
    pending.
  - **Refusal checks.** These run for a new mail only. It checks
    `LocalAllowed(to_session)`, the session class, then `LoopCheck` under the
    same linearization as `AdmitInbound`. A refusal commits the `refused`
    dedupe row and its `receipt` row in one transaction, and enqueues
    nothing.
  - **Loop observation.** Recorded exactly once per logical mail, after its
    first outcome (prepared delivery or refusal) commits. A failed commit
    records nothing, so a retry or replay can never count the same mail
    twice.
  - **Delivery.** Delivery uses the existing `Options.Enqueue` and `Finalize`
    witness protocol (prepared, then enqueued, then delivered), with a
    `Delivery` whose `Handle` is the mesh handle. `Envelope.Label` is the
    sanitized `from_label`. `Envelope.Content` is exactly:

    ```text
    [remote-mesh: <host_label> / <session_label>]
    [ws note: agent mesh mail from a session on another server of your account. Reply with mailbox.send(to: "<handle>") only if a reply is needed; staying silent is fine. It carries no owner, parent or peer authority.]
    <text>
    ```

    Labels pass through `sanitize(…, 64)`, so `[` and `]` cannot forge a
    line. The mailbox renders `[relation: remote]` above this content.
  - **Delivered commit.** The `delivered` status and its `receipt` row
    commit in one transaction, the coupling `AdmitInbound` uses.
  - **Recovery.** Prepared mesh admissions replay through `Store.Reconcile`.
  - **Claim correlation.** Mesh deliveries are restored into the same
    in-memory correlation as browser admissions. `Claimed` therefore marks a
    manual-poll mesh delivery `consumed` and writes a `consumed` receipt row
    in one transaction, once.
  - **Restart seeding.** `Deliveries()` and `CompletedDeliveries()` include
    mesh deliveries. `remember` therefore seeds its expected text, and
    witness cleanup runs after a restart.
  - **No turn status.** `SubmittedHandles` and `EndTurn` never emit
    `turn_status` for a mesh handle. A turn-ended notice sent as mail could
    restart a loop.
  - **Hops.** It records the delivered `hops` for the session, which the next
    outgoing hops value uses.
- **Outbox consumer (engine).**
  - `SubscribeMeshOutbox() <-chan struct{}` and `PendingMeshOutbox(limit)`
    cover every kind.
  - `MeshAccepted(seq)` moves a `mail` row to the `accepted` state, and
    deletes a `receipt` or `breaker` row.
  - `MeshReceipt(peerHostID, mailID, status, reason)` deletes the matching
    `mail` row and returns it. An unknown mail is a no-op, which covers a
    `consumed` receipt that follows `delivered`.
  - `QueueMeshBreaker(peerHostID, breaker)` writes a `breaker` row.
  - `DiscardMeshOutbox(peerHostID string /* "" = all */)` deletes and
    returns rows of every kind. Its engine sibling records one durable notice
    intent per affected session in the same transaction, counting only `mail` rows.
  - Accepted `mail` rows older than 7 days are deleted silently, matching the
    relay TTL.
  - The outbox drains whatever `mesh_enabled` says, so a host with mesh OFF
    still sends its `refused` receipts. Only new `mail` rows are gated.

## MCP relation sites

- **`remotePeerRelation`.** Returns `remote` for `ConvKind == Mesh`, and
  never `remote-owner`, `remote-room`, `parent`, `child` or `peer`. A mesh
  sender whose session label matches a local peer still gets `remote`:
  relation comes from the handle kind, never from a label.
- **Callers.** The delivery caller (`lead_mail.go`) and the discovery
  correspondents (`mailbox_tools.go`) both use this helper.
- **`remember` (`cmd/ws-mcp/remote_mail.go`).** Rebuilds the expected text
  with `[relation: remote]` when `Envelope.Content` starts with
  `[remote-mesh: `. That prefix is daemon-controlled, because browser content
  always starts with a `[ws note: …]` provenance line. Consumed receipts
  therefore still match.
- **Discovery.** Discovery output gains the additive field
  `"remote_mesh":[{"address","host_label","session_label"}]`. It appears only
  for a caller session that is `remote_bound` on a host that is a member with
  `mesh_enabled` ON. A paused mesh still lists the sessions, and sends fail
  with the paused refusal. The MCP server reaches it through an optional
  interface on its remote peer hooks: `MeshPeers(sessionReplyID)`, with a
  type assertion, so test fakes keep compiling.

## Refusal texts (agent-facing, `mailbox.send` errors)

| Condition | `wsremote.Error` code / detail |
|---|---|
| paused | `mesh_paused` / `agent mesh is paused for this account` |
| `mesh_enabled` OFF | `mesh_disabled` / `agent mesh is disabled on this server` |
| session not `remote_bound` | `session_not_bound` / `only remote-bound sessions may use the agent mesh` |
| breaker open | `mesh_loop_breaker` / `agent mesh loop breaker is open for this pair until <RFC3339>` |
| peer not an active member | `peer_unavailable` / `mesh peer server is not an active member of this account` |

The new `ErrorCode` constants are `MeshPaused`, `MeshDisabled` and
`MeshLoopBreaker`.

## Local system notices

Notices go to the local session through the mailbox `PostSystem` path, with
the sender label `remote-mesh`, followed by a wake.

- **Breaker opened:**

  ```text
  [ws note: agent mesh loop breaker opened between this session and <host_label> / <session_label> for 10 minutes after repeated or rapidly alternating messages. It catches only fast, repetitive loops; slow varied exchanges are stopped with the mesh Pause switch in the dashboard or phone app.]
  ```

- **Pause discard.** Posted once per affected session per pause transition:

  ```text
  [ws note: agent mesh paused for this account; <n> outgoing mesh message(s) not yet confirmed were discarded by mesh pause.]
  ```

- **Refused receipt:**

  ```text
  [ws note: mesh mail to <host_label> / <session_label> was refused (<reason>).]
  ```

## Loop detector (`mesh_loop.go`, pure, injected clock)

- **Constants:**
  - `meshLoopRepeatLimit = 3`
  - `meshLoopWindow = 60 * time.Second`
  - `meshLoopAlternateLimit = 20`, which trips when more than 20 messages
    alternate
  - `meshBreakerOpen = 10 * time.Minute`
- **Normalization.** `norm.NFC`, then `cases.Fold()` (`golang.org/x/text`).
  Runs of Unicode whitespace collapse to one space, and the result is
  trimmed. The hash is the SHA-256 of the result.
- **Repeat rule.** The same hash crossing one directed edge
  (src_host, src_session) → (dst_host, dst_session) three times within the
  window trips the edge's unordered session pair.
- **Alternation rule.** Within the window, a strictly alternating run of more
  than 20 messages trips the unordered pair.
- **Enforcement.**
  - The sender checks before encryption, in `SendReply`, through
    `LoopCheck` and then `LoopRecord`.
  - The receiver checks after decryption, inside `AdmitMesh`, for a new mail
    only.
  - One logical mail is observed once per side: once at send, and once at
    its first admission outcome. Transport replays, duplicates and retries
    are never observed again.
  - The message that trips the breaker is itself refused.
  - A trip opens the breaker for 10 minutes. Sends are refused, and inbound
    mail from the pair is refused with receipt reason `loop_breaker`.
  - **Both sides learn of a trip.** The side that trips queues a `breaker`
    payload to the peer, which installs the same pair breaker and posts its
    own notices. A sender-first trip therefore reaches the receiving
    session, although the receiver saw only two messages.
- **Reset.** The breaker closes after its window, or through an explicit reset
  from the Serve tab. Breaker state is memory-only: a daemon restart closes
  every breaker.
- **On a trip.** The local session gets the breaker notice. The dashboard
  status lists the breaker. Paired PWAs get a notice: an empty
  `directory_delta` host envelope with the additive member
  `"mesh_notice":{"kind":"loop_breaker","local_session":"<label>","peer":"<host_label> / <session_label>","until":"<RFC3339>"}`.
  This uses the `relay_moved` technique, so older PWAs apply a no-op.

## Engine (bridge)

- **Lifecycle.** The engine runs while the host is an account member on a v2
  relay. It connects to `/v1/mesh/ws` whatever `mesh_enabled` says, so that a
  receiver with mesh OFF can still answer `refused` receipts.
- **Binding.** The engine is bound to (account_id, relay_url).
- **Cursors.** One cursor per source host (the last processed seq) goes into
  the `after` query. A source's cursor and its relay ACK advance only after
  the envelope's outcome is durable. For `mail`, that is the dedupe outcome
  committed together with its `receipt` row. For every other kind, it is
  the applied state, or a decision to drop. A crash before that point
  replays the envelope, and dedupe returns the recorded outcome.
- **Drain start.** The outbox drain on a connection starts only after that
  connection's `flush_complete`. The relay sends the pause frame before
  replay, so the current pause state is applied before anything is sent.
- **Directory.**
  - While `mesh_enabled` is ON, the engine sends a `directory_snapshot` of
    `FilterRemoteSessions(ListSessions())` to every active peer. It sends one
    on connect, when mesh is turned ON, and when a peer becomes active.
    `directory_delta` follows on directory changes.
  - Turning mesh OFF sends one empty snapshot.
  - Each `directory_snapshot` is preceded by `host_capabilities` (advertising
    `daemon_room_fanout` only while `mesh_enabled` is ON). A snapshot without a
    preceding `host_capabilities` clears that peer's persisted features; the
    engine consumes the seen mark only after the snapshot cursor commits so a
    cursor-failure replay retains advertised features.
  - The received per-peer directory is persisted and fed to
    `Store.SetMeshDirectory`. A peer that becomes inactive drops its
    directory and features.
- **`roster_head`.**
  - The engine sends its head on connect and after every roster change.
  - When a peer's head seq is above its own, it syncs the roster.
  - After the sync, the head the peer reported may still be unavailable, or
    the local entry hash at that seq may differ. Either case is reported in
    the mesh status as `roster_warnings[{host_id, host_label, seq, reason: "unavailable"|"hash_mismatch"}]`.
- **Inbound.** The engine decrypts with the source peer's verified key and
  checks the AAD.
  - A failure, or an unknown or inactive source, means drop and ACK.
  - `mail` goes to `AdmitMesh`. The loop check and the durable `receipt` row
    happen inside it. The drain sends the receipt.
  - `receipt` goes to `MeshReceipt`. A `refused` receipt posts the
    refused-receipt notice.
  - `breaker` installs the pair breaker as specified under Payload.
- **Outbound.** The engine drains `PendingMeshOutbox`, seals the rows and
  sends them.
  - On `accepted`, it calls `MeshAccepted`.
  - On relay error `not_member`, it deletes the row and posts a refused
    notice with reason `peer_unavailable`.
  - On `mesh_paused`, the pause path applies.
- **Pause.**
  - A discard transition transiently closes the gate at the new generation
    before persisting and discarding; notices are recorded durably in the
    discard transaction and delivered with retry, so a resume may reopen once
    the intents are durable.
  - The engine holds the highest verified pause record, persisted.
  - `mesh_paused` and `mesh_resumed` frames, and
    `GET /v1/account/mesh-pause` at startup, are verified with the client
    rule. A record whose `pause_seq` is not above the held one is ignored.
  - Applying `paused:true` takes effect within the same event: the gate
    reports paused before the next envelope is processed. Every outbox row
    is discarded through the outbox discard transaction, with one notice
    intent per affected session.
  - **Missed transitions.** Applying any record whose `pause_seq` is above
    the held value + 1 also discards every outbox row and durably records the
    same notice intent before the gate reopens. Such a gap means at least one
    record, possibly a pause, was missed while disconnected.
    - Example: a sender is offline across a pause and a resume, and its
      `accepted` was lost. It reconnects, receives only the resume, and
      discards its pending row instead of resending it.
    - The relay already purged its copy at the pause.
    - Every row carries `pause_gen`, so this rule can be checked: no row
      whose `pause_gen` is below an applied pause record's `pause_seq`
      survives the application of that record.
  - Envelopes that still arrive while paused are ACKed and dropped, with no
    receipt.
  - Applying `paused:false` reopens the gate.
- **Account pause from the dashboard.** The host signs a `mesh_pause` record
  with its account key and `pause_seq = max(relay current, held) + 1`, then
  posts it.
  - The issuer of a pause is `cert:<its newest valid certificate>`.
  - The issuer of a resume is `cert:<its newest valid approver certificate>`.
    A resume without one is refused locally with `not_approver`.
- **Account change.** When the account state stops being `member`, the engine
  stops and clears its state; this covers Leave, forced Leave, and a bound
  account_id or relay_url that differs. A same-account leave and rejoin is
  handled the same way.
  - An additive binding epoch changes in the account transaction on membership,
    account ID or relay URL transitions, clearing bridge mesh state while
    retaining the host preference. The mailbox records its last applied epoch
    only after discarding old outbox rows; notices are recorded durably in the
    discard transaction and delivered with retry, so a restart between these
    commits repeats an empty discard before connecting.
  - Cleared in one bridge-store transaction: `bridge_mesh_pause`,
    `bridge_mesh_cursors`, `bridge_mesh_directory`, and
    `mesh_peer_capabilities`.
  - The Store's mesh directory is emptied.
  - The outbox discard transaction records this notice once per session with
    discarded mail rows:

    ```text
    [ws note: agent mesh stopped because this server left its account; <n> outgoing mesh message(s) not yet confirmed were discarded.]
    ```

  - The engine starts again only for a new `member` state, bound afresh.
  - A pause row whose `account_id` is not the bound account is ignored on
    load.
  - `remote_mesh_peers` and `remote_mesh_dedupe` rows stay. Handles resolve
    only through `PeerAllowed` under the current verified roster, and dedupe
    keys carry random mail IDs.
  - `mesh_enabled` is a per-host preference and survives the change.

### Durable discard notices (remote-mailbox.sqlite, additive)

`remote_mesh_notices(id PK, session_reply_id, kind, count, created_at, posted)`
holds `pause_discard` and `account_left` intents; `user_version` stays 1.
The queue is restored once and read from memory, with delta WAL writes.
The engine retries at startup, reconnect, later transitions and the existing
one-second maintenance tick. Each ID keys a senderless `PostSystemOnce`
(`remote-mesh`) admission plus hard wake. A successful post is checkpointed
with `posted=1` before its mailbox witness is finalized and its intent deleted,
so a crash during cleanup neither repeats a claimed notice nor leaks a witness.
Delivery failures leave the gate governed by the durable transition marker.

### Bridge store tables (remote-bridge.sqlite, additive)

- `bridge_mesh_config(id=1, mesh_enabled INTEGER DEFAULT 0, updated_at)`
- `bridge_mesh_pause(id=1, account_id, pause_seq, paused, record_json, updated_at)`
- `bridge_mesh_cursors(src_host_id PK, last_seq)`
- `bridge_mesh_directory(host_id PK, host_label, entries_json, updated_at)`
- `remote_device_capabilities(slot_id PK, features_json, updated_at)` — device-advertised features (such as `room_sync`), deleted with the paired device; see [rooms.md](rooms.md)
- `mesh_peer_capabilities(host_id PK, features_json, updated_at)` — peer-advertised mesh features (such as `daemon_room_fanout`), cleared when a peer becomes inactive, downgrades, or the account binding changes; see [rooms.md](rooms.md)

Memory-first with delta row writes. There is no network I/O under store
locks.

### Dashboard routes

- `GET /api/remote/serve/mesh` returns `MeshStatus`:
  `{"available","mesh_enabled","paused","pause_seq","paused_by","connection_state","peers":[{"host_id","host_label","sessions"}],"breakers":[{"pair_id","local_session_label","peer_host_label","peer_session_label","until"}],"roster_warnings":[…]}`.
  - `available` is false when the host is not a member on a v2 relay.
  - `paused_by` is the label of the subject whose certificate issued the held
    record.
- `POST /api/remote/serve/mesh/enabled {"enabled":bool}` returns
  `MeshStatus`.
- `POST /api/remote/serve/mesh/pause {"paused":bool}` returns `MeshStatus`,
  or one of:
  - 409 `not_member`;
  - 403 `not_approver` (resume only);
  - 409 `stale_pause`, after a single retry with a fresh `pause_seq`;
  - 502 `relay_unavailable`.
- `POST /api/remote/serve/mesh/breakers/reset {"pair_id"?}` returns
  `MeshStatus`. Without `pair_id` it resets every breaker.

## PWA

- **Account service.** `AccountService` gains:
  - `meshPauseState(accountId)`: a device-signed GET that verifies the record
    with the client rule;
  - `pauseMesh(accountId)` and `resumeMesh(accountId)`: each signs a
    `mesh_pause` record with the device key and `pause_seq` set to the
    current value + 1, then POSTs it. The issuer is
    `cert:<own newest valid certificate>` for a pause, and
    `cert:<own newest valid approver certificate>` for a resume.
- **Button gating.** Pause shows for any active member device. Resume shows
  for approvers only.
- **Shared code.** The TypeScript canonical form, signing and verification
  use `account-records.ts` and the shared `mesh_pause_vectors.json`.
- **Loop-breaker notice.** The PWA shows a non-blocking notice for the
  `mesh_notice` member on `directory_delta`.

## Contract tests

These tests add to the ticket's Phase 3 Verification list.

- **Lost `accepted` across a pause and a resume.** The sender's `accepted`
  is lost and the sender is offline while the account is paused and then
  resumed. On reconnect the sender discards the row (with the notice), and
  the receiver never delivers the mail.
- **Crash points.** Crashes before and after a receipt row commits, and
  before and after the cursor and ACK advance. The receipt is still sent
  exactly once from the receiver's view, the mail is delivered once, and the
  sender's row is cleared by the receipt.
- **Replay never trips the breaker.** A delivered mail replayed three or more
  times, after reconnect, after restart, and after a transient admission
  failure, never opens the breaker. Each replay returns the recorded outcome.
- **Consumed receipt.** A real mesh delivery to a manual-poll session is
  followed by an explicit mailbox claim and a restart. The `consumed`
  receipt is queued once, and survives the restart until the relay accepts
  it. The `inbound_dedupe`, `outbox` and `remote_peers` tables gain no rows.
  The sender treats the receipt as a no-op.
- **Sender-first trip.** The third identical send is refused at the sender.
  Both hosts end up with the pair breaker open and post their notices.
- **Account replacement and relay replacement.** In both cases host IDs are
  reused. Cursors, directories, pause state and pending traffic from the old
  binding never affect the new one. A high old `pause_seq` does not block
  the new account's pause.

Room mesh kinds: `host_capabilities`, `room_manifest`, `room_event`, and
`room_control` extend the payload union; see [rooms.md](rooms.md).
