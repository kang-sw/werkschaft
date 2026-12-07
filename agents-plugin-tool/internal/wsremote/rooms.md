# Daemon-driven group rooms: contract

Ticket: `ai-docs/tickets/*/261207-feat-remote-daemon-group-room-fanout-and-owner-sync.md`.
This file is the spine every implementation leaf builds against. It extends
`mesh.md`; nothing here changes an existing wire member, table or kind.

## Vocabulary

- **Room manifest**: the versioned membership record of one group room.
  `fanout_mode: "daemon"` makes the daemons the forwarding authority;
  `"pwa"` (or no manifest at all) keeps today's PWA broker hub.
- **Origin host**: the daemon hosting the agent session that replied.
- **Owner slot**: a paired device slot that (a) holds a valid account
  certificate — its `SlotID` equals `account.AccountSlotID(ed25519)` of an
  active, non-revoked `device` subject of the verified roster whose
  `X25519Pub` equals the device's stored public key — and (b) advertised the
  `room_sync` feature through `device_capabilities`. Host-scoped (guest) slots
  and the local drawer are never owner slots.
- **Account binding**: the bridge account epoch, account ID, and relay URL scope
  all room manifests, events, pending local work, sync rows, and room reply
  handles. A leave/rejoin advances the epoch even for the same account. The
  mailbox reconciles its durable binding marker before access; cleanup and the
  marker commit together, so a restart between the two SQLite stores retries
  cleanup. Unscoped legacy room rows are cleared and resynchronized by owners.
- **Room client ID**: the reserved `InboundRequest.ClientID` constant
  `RoomClientID = "ws-room"` used for deliveries whose source is another agent
  of the room (peer host or same-host sibling). It never names a device.

## Shared identifiers and validation (`room_wire.go`)

- `roomIDPattern = ^[A-Za-z0-9_.:-]{1,128}$` — `conv_id`, `control_id`,
  `reset_event_id` (empty string allowed only for `reset_event_id`), human
  `event_id`s and `origin_event_id`s. Daemon-generated `origin_event_id`s are
  32 lowercase hex (`NewMeshMailID`).
- `updated_by_device`: `relayIDPattern` (`^[A-Za-z0-9_-]{1,64}$`).
- Member `host_id`: `meshHostPattern`; `session_reply_id`:
  `wsmailbox.IsValidReplyID`; `label`: UTF-8, 1..128 bytes.
- Manifest: `manifest_rev` 1..2^53-1; `title` UTF-8 ≤ 256 bytes; members
  1..64 entries, unique by (`host_id`, `session_reply_id`); `hop_budget`
  0..10000 (`0` = unlimited); `fanout_mode` ∈ {`pwa`, `daemon`}.
- Feature strings: `^[a-z0-9_]{1,64}$`, ≤ 32 entries, unique.

```go
type RoomMember struct {
	HostID         string `json:"host_id"`
	SessionReplyID string `json:"session_reply_id"`
	Label          string `json:"label"`
	Muted          bool   `json:"muted"`
}
type RoomManifest struct {
	ConvID          string       `json:"conv_id"`
	ManifestRev     int64        `json:"manifest_rev"`
	UpdatedByDevice string       `json:"updated_by_device"`
	Title           string       `json:"title"`
	FanoutMode      string       `json:"fanout_mode"`
	Members         []RoomMember `json:"members"`
	HopBudget       int64        `json:"hop_budget"`
	Paused          bool         `json:"paused"`
}
func (m RoomManifest) Validate() error
// RoomManifestNewer reports whether a orders strictly above b by
// (manifest_rev, updated_by_device), lexicographic tie-break (Decision 11).
func RoomManifestNewer(a, b RoomManifest) bool
```

Every JSON member above is always present (no `omitempty`), so the mesh
decoder's exact-member rule applies to nested manifests too.

## Mesh kinds (host ↔ host, inside `MeshPayload`)

Additive kinds; `mail`, `receipt`, `breaker`, `roster_head`, directory kinds are
untouched. Old daemons return `MeshIgnore` for all four.

| kind | member | notes |
|---|---|---|
| `host_capabilities` | `"features":[string…]` (top-level, like `entries`) | `daemon_room_fanout` present only while `mesh_enabled` is ON |
| `room_manifest` | `"manifest":RoomManifest` | replication of a device-authored manifest |
| `room_event` | `"room_event":{"origin_event_id","conv_id","from_session","from_label","text","hop","reset_event_id","manifest"}` | `manifest` is the origin's full current manifest (embedded) |
| `room_control` | `"control":{"conv_id","action","control_id","manifest"}` | `action` ∈ {`pause`,`resume`,`reset_hops`}; `manifest` is always the sender's current manifest (for pause/resume it is the new device-authored revision) |

```go
type RoomEvent struct {
	OriginEventID string       `json:"origin_event_id"`
	ConvID        string       `json:"conv_id"`
	FromSession   string       `json:"from_session"`
	FromLabel     string       `json:"from_label"`
	Text          string       `json:"text"`
	Hop           int64        `json:"hop"`
	ResetEventID  string       `json:"reset_event_id"`
	Manifest      RoomManifest `json:"manifest"`
}
type RoomControl struct {
	ConvID    string       `json:"conv_id"`
	Action    string       `json:"action"`
	ControlID string       `json:"control_id"`
	Manifest  RoomManifest `json:"manifest"`
}
// MeshPayload gains: Features []string `json:"features,omitempty"`,
// Manifest *RoomManifest `json:"manifest,omitempty"`,
// RoomEvent *RoomEvent `json:"room_event,omitempty"`,
// Control *RoomControl `json:"control,omitempty"`.
```

Attachment-bearing `room_event` also has the paired `attachments` and
`attachment_recipients` members described in `attachments.md`; plain events
retain the eight-member contract above.

- `room_event.hop` ≥ 1; `text` valid UTF-8; `from_label` 1..128 bytes;
  `manifest.conv_id` == `conv_id`; `room_control.manifest.conv_id` == `conv_id`.
- A sealed room payload that would not fit `MeshSealedPayloadFits` is refused
  at the origin before any write (`invalid_request`,
  `message too large for the agent mesh`).
- Durable outbound room payloads reuse `remote_mesh_outbox` with `kind` =
  `room_event` | `room_manifest` | `room_control`, `mail_id` = the
  `origin_event_id` / a fresh `NewMeshMailID()`, `handle` = `""`,
  `session_reply_id` = origin session (or `""`), `peer_session_id` = `""`.
  Like `receipt`/`breaker`, non-`mail` rows are deleted on relay `accepted`
  (existing `MeshAccepted`). `host_capabilities` is ephemeral
  (`sendPayload`), sent immediately before every `directory_snapshot`.

### `host_capabilities` receive rule (Decision 13)

- On `host_capabilities` from peer P: replace P's feature set (memory +
  `mesh_peer_capabilities`) and mark P "seen since last snapshot".
- On `directory_snapshot` from P with no `host_capabilities` since P's previous
  snapshot: clear P's features (persisted). Then reset the seen mark.
- A peer that becomes inactive loses its features with its directory.
- The engine publishes an immutable `map[host][]string` snapshot (atomic) for
  lock-free reads by the Store (`RoomContext.PeerHasFeature`).

## Host ↔ device envelopes (`room_envelopes.go`, `types.ts`)

Device → host (old daemons ack unknown types without action, `admitRemote`
`default:`):

| type | body |
|---|---|
| `device_capabilities` | `{v:1,type,features:[string…],ts?}` — sent by a new PWA on every relay connect; this ticket's feature is `room_sync` |
| `room_manifest_upsert` | `{v:1,type,manifest:RoomManifest,ts}` |
| `room_control` | `{v:1,type,conv_id,action,control_id,manifest?:RoomManifest,ts}` — `manifest` required for `pause`/`resume` (the new revision with `paused` toggled), omitted for `reset_hops` |

Host → device (emitted **only** to owner slots; never to other slots):

| type | body |
|---|---|
| `room_sync_manifest` | `{v:1,type,event_id,manifest:RoomManifest,ts}` |
| `room_sync_event` | `{v:1,type,event_id,origin_event_id,conv_id,display_only:true,role:"agent"\|"human",origin_host_id,session_reply_id,sender_label,text,hop,manifest_rev,forwarding_stopped,stop_reason,skipped_hosts,ts}` |

- `stop_reason` ∈ {`""`, `paused`, `hop_limit`, `loop_breaker`,
  `peer_unsupported`, `mesh_unavailable`}. `forwarding_stopped` is true when
  no other member received the event; `peer_unsupported` (with
  `skipped_hosts` = host labels) may accompany a partial fan-out.
- Human echoes: `role:"human"`, `origin_event_id` = the PWA message
  `event_id`, `session_reply_id` = `""`, `sender_label` = message `sender`,
  `hop` = 0.
- Directory exposure: `directory_snapshot` from a new daemon always carries
  `daemon_room_fanout: bool` (true iff the host is an account member on a v2
  relay with `mesh_enabled` ON). When that value changes the bridge sends an
  empty `directory_delta` carrying `daemon_room_fanout` to online devices.
  A snapshot without the member means `false` (old daemon); a delta without it
  means "unchanged". Existing positional struct literals keep compiling via a
  wrapper (the `marshalMeshNotice` technique) or explicit field updates.
- Device capabilities persist in `remote-bridge.sqlite`
  `remote_device_capabilities(slot_id PRIMARY KEY, features_json, updated_at)`
  behind `BridgeStore` accessors (memory-first, delta writes); deleted with
  the device. A slot whose set newly gains `room_sync` is sent the current
  `room_sync_manifest` of every daemon-mode room in which this host is a member.

## Store state (`remote-mailbox.sqlite`, additive, `user_version` stays 1)

```sql
CREATE TABLE IF NOT EXISTS remote_room_manifests(
 conv_id TEXT PRIMARY KEY, manifest_rev INTEGER NOT NULL, updated_by_device TEXT NOT NULL,
 title TEXT NOT NULL, fanout_mode TEXT NOT NULL, members_json TEXT NOT NULL,
 hop_budget INTEGER NOT NULL, paused INTEGER NOT NULL, hop_count INTEGER NOT NULL,
 reset_event_id TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS remote_room_events(
 origin_event_id TEXT PRIMARY KEY, conv_id TEXT NOT NULL, origin_host_id TEXT NOT NULL,
 origin_session TEXT NOT NULL, role TEXT NOT NULL, hop INTEGER NOT NULL, status TEXT NOT NULL,
 stop_reason TEXT NOT NULL, pending_json TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS remote_room_sync_outbox(
 seq INTEGER PRIMARY KEY AUTOINCREMENT, device_id TEXT NOT NULL, slot_id TEXT NOT NULL,
 event_id TEXT NOT NULL, conv_id TEXT NOT NULL, kind TEXT NOT NULL, payload_json TEXT NOT NULL,
 created_at TEXT NOT NULL, UNIQUE(device_id, event_id));
```

- Memory-first: restored once at open; every mutation is one delta WAL
  transaction committed before RAM publishes; no network I/O under `s.mu`.
- `hop_count` / `reset_event_id` are runtime state beside the manifest; a newer
  manifest replaces content and preserves both.
- `remote_room_events`: dedupe + audit, keyed by `origin_event_id`; `status` ∈
  {`fanned_out`, `stopped`, `delivered`, `refused`, `human`, `control`}; `pending_json`
  holds the exact `InboundRequest` of every not-yet-admitted local delivery
  (`""` when done), so a replay re-admits byte-identical requests even after
  the manifest changed (`AdmitInbound` refuses a changed request). Retention: 7
  days and 10,000 rows, pruned without touching rows with pending work.
  Applied controls use role/status `control` and `origin_event_id = control_id`,
  committed atomically with their effects. Both ingress paths ignore processed
  IDs. Control IDs are exempt from the row cap until seven days old, covering
  the mesh offline replay window.
- `remote_room_sync_outbox`: one row per (owner device, envelope). `event_id`
  = `NormalizeWireEnvelopeID("room-sync:" + origin_event_id)` for events, a
  fresh `RandomEnvelopeID()` for manifests. `payload_json` is the complete
  host envelope. Deleted on relay `accepted`; rows older than 7 days or for a
  device no longer paired are deleted.
- Room deliveries reuse `AdmitInbound` with `ClientID = RoomClientID`,
  `ConvID = conv_id`, `EventID = origin_event_id`, `ConvKind = Group`,
  `RoomTitle = title`, `Sender = from_label` (peer events:
  `"<host_label> / <from_label>"`), `Members` = member labels joined by
  `", "`. Receipt / `consumed_by_cli` rows are **never** written for
  `RoomClientID` admissions (no device would drain them).
- Disclosed downgrade residual: `remote_peers` / `inbound_dedupe` rows with
  client `ws-room` are inert on an older binary (a reply through such a handle
  on a downgraded binary is not delivered).

### Store seam

```go
type RoomOwnerSlot struct{ DeviceID, SlotID string }
type RoomContext struct {
	HostID         string
	OwnerSlots     func() []RoomOwnerSlot           // lock-free snapshot
	PeerHasFeature func(hostID, feature string) bool // lock-free snapshot
	HostLabel      func(hostID string) string        // lock-free snapshot
	Notify         func()                            // wake the bridge drain
}
func (s *Store) SetRoomContext(RoomContext)
func (s *Store) RoomManifest(convID string) (RoomManifest, bool)
// Device-authored (bridge verified the slot is an account owner slot).
func (s *Store) UpsertRoomManifest(fromSlot string, m RoomManifest) error
func (s *Store) ApplyRoomControl(fromSlot string, c RoomControl) error
func (s *Store) RoomHumanMessage(fromSlot string, m MessageEnvelope) error
// Mesh inbound (engine verified the source host).
func (s *Store) AdmitRoomManifest(srcHost string, m RoomManifest) error
func (s *Store) AdmitRoomControl(srcHost string, c RoomControl) error
func (s *Store) AdmitRoomEvent(ctx context.Context, srcHost string, ev RoomEvent) error
// Owner sync outbox consumer (bridge).
type RoomSyncRow struct {
	Seq                                     int64
	DeviceID, SlotID, EventID, ConvID, Kind string
	PayloadJSON                             json.RawMessage
	CreatedAt                               time.Time
}
func (s *Store) PendingRoomSync(deviceID string, limit int) ([]RoomSyncRow, error)
func (s *Store) RoomSyncAccepted(seq int64) error
func (s *Store) QueueRoomManifestsForSlot(slot RoomOwnerSlot) error
func (s *Store) DeliverPendingRoomLocal(ctx context.Context) error
```

Cosmetic renames are allowed; record them in the leaf's commit.

## Behavior

### Manifest authorship and convergence (Decisions 4, 10, 11)

- Only owner slots author manifests and controls; the bridge drops
  `room_manifest_upsert` / `room_control` from any other slot (ACK, no effect).
- The PWA sends each upsert/control to every member host it is paired with,
  plus hosts removed by the change (so they learn they left).
- `UpsertRoomManifest(fromSlot, m)`: if `m` is strictly newer than the stored
  manifest (or none is stored) → store it; queue `room_manifest` mesh rows to
  every host in (old ∪ new members) except this host; queue
  `room_sync_manifest` to every owner slot except `fromSlot`. Otherwise drop it
  and queue the current manifest as `room_sync_manifest` to `fromSlot` (when it
  is an owner slot).
- `AdmitRoomManifest(src, m)` (mesh): accepted only when `src` is a member in
  the stored or the candidate manifest; applies by the same ordering; never
  re-replicates and never echoes to other slots; a lower-or-equal candidate is
  answered with `room_sync_manifest` to the candidate's `updated_by_device`
  when that slot is an owner slot here.
- `room_event` and `room_control` embed a manifest; the receiver first applies
  it by the same ordering (as `AdmitRoomManifest`), then authorizes against
  the resulting stored manifest.

### Room-wide hop accounting (Decision 5, `(2556)`)

- Default `hop_budget` is 12 (the PWA authors it); `0` = unlimited.
- Origin: `hop = hop_count + 1`; when `hop_budget > 0 && hop > hop_budget`
  skip all member deliveries (`stop_reason: hop_limit`), `hop_count` unchanged.
  When fanned out, `hop_count = hop`.
- Receiver: when `ev.reset_event_id == local reset_event_id`,
  `hop_count = max(hop_count, ev.hop)`; otherwise leave it (event still
  delivered).
- Human message (`RoomHumanMessage`) and `reset_hops` control: `hop_count = 0`,
  `reset_event_id = event_id / control_id`, reset the room's loop detector.
  `resume` also resets the room's loop detector.

### Loop guard (Decision 5)

- One memory-only `MeshLoopDetector` per room (Store-owned, injected clock).
  Edges are (origin host, origin session) → (recipient host, recipient session).
- Origin: `Check` every recipient edge; any open breaker or would-trip →
  skip all member deliveries (`stop_reason: loop_breaker`); a would-trip
  records the observation (opening the breaker). A fanned-out event records
  one observation per recipient edge after its commit.
- Receiver: records one observation per local target edge at the event's first
  admission; an open breaker for that edge refuses that delivery.

### Origin fan-out (`Store.send`, Decision 14)

`send(session, handle, content, "reply")` on a group browser handle with
persisted, currently certified account-owner provenance, or a current-binding
room-client handle, whose `ConvID` has a manifest with
`fanout_mode: "daemon"` becomes origin fan-out (a `system_notice` through such a handle is dropped and logged).
Guest handles and direct-message handles keep the direct reply path even
when their `ConvID` matches a daemon manifest. A browser handle with no daemon
manifest keeps the 1:1 reply path; a `RoomClientID`
handle without a daemon manifest is refused (`peer_unavailable`,
`daemon-driven room is no longer active`). In order, under `s.mu`:

1. The sender must be a member (this host, `session`) of the manifest, else
   `peer_unavailable` / `this session is not a member of the daemon-driven room`.
2. Attachment sends use the approval and carriage path in
   `attachments.md` (`Group rooms`): one held message binds all remote
   recipients, then release re-evaluates the current forwarding gates.
   Raw tagged remote replies without the attachment-aware send seam are
   refused before any write (`attachment_unavailable`).
3. `origin_event_id = NewMeshMailID()`; gating in order: `paused`
   (manifest) or mesh paused → `paused`; `LocalAllowed(session)` fails for a
   room with remote recipients → remote recipients skipped,
   `mesh_unavailable`; hop budget; loop guard.
4. Recipients = non-muted members except the sender. Remote hosts lacking
   `daemon_room_fanout` (or failing `PeerAllowed`) are skipped with
   `peer_unsupported` and their labels in `skipped_hosts`.
5. One transaction: `remote_room_events` row (pending local sibling targets in
   `pending_json`), hop state, one `room_event` mesh row per remote recipient
   host, and one `room_sync_event` row (`display_only`) per owner slot —
   always written, gated or not.
6. After unlock: `DeliverPendingRoomLocal` admits same-host siblings, then
   clears `pending_json`; notify mesh and bridge drains. Once the transaction
   commits, local enqueue errors leave the send accepted. Bridge maintenance
   retries pending sibling deliveries with bounded exponential backoff; it
   resumes the stored event without another hop, mesh row, or owner copy.

Inbound `room_event` (`AdmitRoomEvent`): dedupe by `origin_event_id` (a
duplicate only re-runs pending local deliveries); apply the embedded manifest;
refuse (log `refused`, ACK) unless the manifest is `daemon`, not paused, and
(`src`, `from_session`) is a member; mesh `LocalAllowed` must pass per target;
update hop state; admit each non-muted local member except the sender; **never**
re-fan-out and **never** write owner sync rows. Transient admission errors
return an error so the cursor does not advance.

Inbound human message (bridge `message` from an owner slot whose `conv_id` has
a daemon manifest): after `AdmitInbound` (delivered, duplicate or refused),
`RoomHumanMessage` runs once per `event_id` (room event log dedupe): reset hop
state and loop guard, then queue one `room_sync_event` (`role:"human"`) to
every owner slot except the sender's.

### Bridge drain and push

- The bridge drains `remote_room_sync_outbox` per paired device alongside the
  existing outbox (new file, minimal hooks in `bridge.go`), with its own
  flight/retry bookkeeping; `accepted` → `RoomSyncAccepted`.
- An offline owner slot with a push subscription gets the existing Web Push
  for `room_sync_event` rows with `role:"agent"`.

## PWA (Phase 2)

- `device_capabilities` (`features: ["room_sync"]`) on every relay connect;
  `hostTypes` / `hostEnvelope` accept `room_sync_manifest` and
  `room_sync_event`.
- `ConversationRecord` gains optional `fanout_mode`, `manifest_rev`,
  `updated_by_device` (IndexedDB v1, preserved by backup/import). `ChatMessage`
  gains optional display-only metadata (`origin_event_id`, `display_only`,
  `sender_label`, `forwarding_stopped`, `stop_reason`, `skipped_hosts`,
  `marker`).
- A room is daemon-eligible iff every member host advertises
  `daemon_room_fanout: true` and is reached through an account slot in the same
  non-empty account as every other member host;
  eligibility ignores the owner's other devices (`(2555)=a`).
- Daemon rooms: no broker forwarding waves or flush prompts; `room_sync_event`
  is ingested display-only, deduped by `origin_event_id` (`seen_events`);
  `room_sync_manifest` applies by Decision 11 ordering and creates unknown
  rooms; `gap_detected` from a member host inserts one localized gap marker
  per affected daemon room.

- Room manifests and controls are retained on the conversation in the same
  atomic local update that publishes the edited state. Pending targets flush
  on reconnect using stable control IDs and manifest revisions. Relay-backed
  targets remain pending until `accepted`; disconnects, relay errors, and a
  bounded ACK timeout retry the same IDs. Target account/slot identity is checked
  again before dispatch. Each target removal uses an atomic conversation update.
  Controls retain per-host order. Retained browser manifests with recorded
  `daemon_account_id` matching every current member host also reconcile on
  capability snapshots. Untagged legacy rooms remain local until an explicit
  user action establishes their account; current host bindings alone never
  authorize automatic reconstruction.
- A daemon `hop_limit` stop sets the room's hop-paused banner without enabling
  browser forwarding. Continue sends `reset_hops`; resume/reset clears the
  banner. Mixed-account membership retains or falls back to PWA authority.
