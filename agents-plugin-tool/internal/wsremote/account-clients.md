# Account clients: pairing, slot grants, discovery and relay moves

This is the contract between the daemon and the PWA for account-level access.
The relay side, including certificates, the roster log, grants and slot import,
is specified in `internal/wsremoterelay/README.md` (ws-remote-relay/v2). Every
behavior below is additive. A host that is not an account member, a host-scoped
pairing and an older PWA all keep today's bytes and flows.

## Device identity (PWA)

A PWA holds one account identity: an Ed25519 key pair (the device ApproverKey
when approver) and an X25519 key pair. It creates the identity lazily, before
its first pairing. Every new pairing then sends the identity X25519 public key
as `device_pub`, replacing a key generated for each attempt. The identity is
stored in the `ws-remote-account` IndexedDB database (below), never in
`ws-remote-chat`.

## Pairing scope (dashboard → daemon)

`POST /api/remote/pair/create` accepts an optional body
`{"scope":"account"|"host","approver":bool}`. An empty body keeps working.

- `scope` defaults to `account` when the host is an active, approver account
  member. Otherwise it defaults to `host`. Requesting `account` on any other
  host is refused with 409 `account_pairing_unavailable`.
- `approver` applies only to `account` scope. It defaults to true when the
  verified roster has no active device subject, and to false otherwise.
- On a member host the response adds
  `"account_pairing":{"scope":"...","approver":bool}`, carrying the effective
  values. On other hosts the response is unchanged.
- The choice is held per pairing code: in memory, plus an additive
  bridge-store row (code, scope, approver, expiry) so that `RecoverPending`
  after a restart applies it. The row is removed when the pairing completes or
  expires. A code without a row is `host` scope (least privilege).

`host` scope is today's flow, byte for byte. Guests and cross-account sharing
use it.

## Pairing client payload

The client plaintext gains an optional member `device_ed25519_pub` (base64url,
32 bytes). New PWAs always send it. Hosts that do not know the member ignore
it. A present but malformed value makes the blob invalid, and the pairing is
rejected.

## Account pairing approval (daemon)

When the code's scope is `account` and the client sent `device_ed25519_pub`:

1. The slot ID and the `PairedDevice.DeviceID` are both
   `acct-<first 16 hex of SHA-256(device Ed25519 public key)>`
   (`wsremoteaccount.AccountSlotID`). An existing paired record with that slot
   ID and the same X25519 key is reused. Otherwise a fresh token is issued for
   that slot ID. The record is persisted before any relay call, as today. On
   409 `slot_exists`, with or without a matching local record, the host mints
   a fresh token for the same slot ID, persists it, deletes the relay slot
   (404 is fine), and approves again once. The reply carries the fresh token.
2. The host signs a device certificate with its account Ed25519 key, with
   members in this order:
   - `v`: 1
   - `type`: `"cert"`
   - `account_id`
   - `kind`: `"device"`
   - `subject_id`: `DeviceID(ed25519)`
   - `label`: the device label, trimmed to 1..128 valid bytes, falling back to
     `device`
   - `x25519_pub`: `device_pub`
   - `ed25519_pub`: `device_ed25519_pub`
   - `approver`: the code's choice
   - `token_hash`: `""`
   - `issuer`: `cert:<record_id of this host's newest valid approver certificate>`

   The host posts the certificate to `/v1/account/certs` (201 and 200 are both
   success) before sealing the reply, then synchronizes its roster.
   `revoked_subject` fails the pairing and rejects the code.
3. The sealed host reply adds one member:
   `"account":{"account_id","root_pub","relay_url","device_cert":{"record":{...},"sig"}}`.
   `relay_url` is the account relay base URL. Without account scope, or when
   the client omitted `device_ed25519_pub` (an older PWA), the reply has no
   `account` member and keeps today's `dev-<random>` slot. The Go marshaling
   uses `omitempty`, so those bytes equal today's.

The PWA accepts the `account` member only when:
- `AccountID(root_pub)` equals `account_id`;
- the certificate's `ed25519_pub` and `x25519_pub` are its own identity keys;
- a device-signed roster sync verifies a chain from the pinned `root_pub` to
  that certificate.

Otherwise it keeps the host-scoped result and ignores the account. The root
key is pinned from the reply, which is authenticated by the host key in the
QR code.

## Slot grants

The daemon issues a grant per account device, using the format below.

- `grant_id`: `g-` followed by 24 lowercase hex characters (12 random bytes).
- `nonce`: 16 random bytes, base64url.
- Sealing uses the pairing host-reply construction:
  - key: `sharedKey(host X25519 private key, device X25519 public key, salt = host_id + ":" + grant_id + ":" + nonce, info = "ws-remote-account-v1/slot-grant")`;
  - `sealed` = `sealWire(key, random 24-byte nonce, plaintext, AAD = info + ":" + host_id + ":" + grant_id + ":" + nonce)`;
  - plaintext: `{"v":1,"host_id","host_name","slot_id","slot_token"}`, the
    pairing reply wire without `account`.
- Go API, in `account_grant.go`:
  - `SealSlotGrant(hostPrivateKey, devicePublicKey []byte, hostID, grantID, nonce string, reply PairHostReply) (string, error)`;
  - `OpenSlotGrant(devicePrivateKey, hostPublicKey []byte, hostID, grantID, nonce, sealed string) (PairHostReply, error)`;
  - validation as for the pairing reply, plus `grant_id` matching
    `bridgeIDPattern` and a 16-byte nonce.
- Vector: `internal/wsremote/testdata/slot_grant_vectors.json`, a
  deterministic seal from fixed seeds and a fixed wire nonce. Go regenerates
  and compares it. TypeScript opens it, and fails to open it under the
  `ws-remote-pair-v1/host-reply` label.

## Roster-driven account slots (daemon)

After every successful member sync, the daemon reconciles. Network calls run
outside store locks, and one reconcile runs at a time.

- **Grant rows.** An additive bridge-store table records
  `(slot_id, device_id, grant_id, nonce, posted)`.
- **Device without a slot.** For an active device subject whose slot
  `acct-…` has no `PairedDevice`, or has one with `posted = false`, or whose
  stored X25519 key differs from the newest valid certificate, the daemon
  issues a grant:
  1. Persist the device record (label from the certificate; a valid
     `PairedDevice.Kind`) together with a grant row with `posted = false`.
  2. `DELETE` the relay slot (404 is fine), then `slots/import` the new token
     hash.
  3. Seal and post the grant, then set `posted = true`.
- **Device paired here.** A record with that slot and no grant row came from
  pairing on this host and is already satisfied.
- **Inactive or revoked device.** For a device subject that is inactive or
  revoked in the verified roster, the daemon revokes its `acct-…` slot
  (404 is fine) and deletes the device record and grant row. Subjects absent
  from the roster are never touched, so an in-flight pairing is safe.
- **Revoked key.** For a revoked device key only (not merely inactive), every
  host-scoped `PairedDevice` whose X25519 key equals an `x25519_pub` in that
  subject's certificates also loses its slot and record. Every other guest
  slot is unaffected.

`AccountManager.Recertify(ctx, ed25519Pub)` signs a new certificate for an
inactive, unrevoked subject. It copies the subject's newest certificate fields
(`kind`, `subject_id`, `label`, both keys, `approver`, `token_hash`), with
this host's newest valid approver certificate as issuer. It refuses with these codes:
- `revoked_subject`;
- `subject_active`;
- `not_approver`, when this host is not an approver;
- `unknown_subject`.

The dashboard route is `POST /api/remote/serve/account/recertify`
`{"ed25519_pub"}`, which returns the account status.

## PWA account storage

`ws-remote-account` is IndexedDB version 1 with these stores:

- `identity` (key path `id`, single row `"device"`): the Ed25519 and X25519
  private and public keys, and `created_at`.
- `accounts` (key path `account_id`): `root_pub`, `relay_url`, `device_cert`,
  the verified `head` `{seq, hash}`, verified log `entries`, `synced_at`.
- `grants` (key path `["account_id","host_id"]`): `grant_id`, `slot_id`,
  `applied_at`.

`ws-remote-chat` stays at version 1. Host records gain the optional fields
`account_id` and `grant_id`.

## Discovery (PWA)

These steps run for each account on PWA start, after an account pairing reply,
on foreground resume and after approver actions:

1. Fetch the roster device-signed with `after_seq` set to the pinned head
   seq. Verify the chain locally. Refuse a log that does not extend the pinned
   head.
2. Fetch the grants device-signed. For each grant whose `host_id` is an
   active host subject, open it with the identity X25519 key and that host
   certificate's `x25519_pub`.
3. Merge into the `hosts` store, keyed by `host_id`, so contacts never
   duplicate:
   - **No record yet.** Create one with the account `relay_url`, the host
     certificate key as `host_public_key`, the identity X25519 key pair, the
     grant's slot and token, `account_id` and `grant_id`.
   - **Existing record.** Replace its credentials only when its `account_id`
     matches and the `grant_id` differs (newest grant wins), or when the record
     is revoked or unpaired. A healthy directly paired record is kept.
   - **Inactive or revoked host.** A host subject that is inactive or revoked
     marks its account record revoked.

## Approver actions (PWA and drawer)

These controls show only when the client's own subject is an active approver
in its verified roster. The PWA signs with its device key, with issuer
`cert:<its newest valid certificate record_id>`. The drawer uses the
dashboard routes with the host's key.

- **Approve an enrollment.**
  1. Fetch enrollments device-signed. Compute the SAS locally from the
     enrollment canonical bytes.
  2. The user must enter the matching six digits.
  3. Sign a host certificate with these fields: the enrollment's `host_id`,
     `host_label`, keys and `token_hash`, and `approver` taken from a
     checkbox that defaults to true.
- **Revoke.** The user chooses "Retire" or "Lost/compromised since …".
  - For "compromised", `since_log_seq` defaults to the last log seq at which
    that key appended an entry, and the user can edit it.
  - `since_hash` comes from the verified log.
  - Before posting, the affected subjects are previewed with the same
    evaluation as Go `Affected`.
- **Re-certify.** Available for each affected subject. It signs a new
  certificate copying the subject's newest certificate fields.

## Relay moves (upgrade from a per-host Worker)

- **Legacy relay row.** "Move to account relay" records the current relay URL
  and host token in an additive bridge-store row, then joins the account with
  the Phase 1 enrollment. After activation the daemon:
  1. imports every host-scoped paired slot's token hash into its relay object
     on the account relay (`slots/import`; `slot_exists` is fine);
  2. sends each such slot a move notice over the legacy relay.
- **Notice shape.** The notice is an encrypted host envelope of type
  `directory_delta` with empty `upsert` and `remove` arrays and an additive
  member `"relay_moved":{"relay_url":"<account relay URL>"}`.
  - A new message type is not used: an older PWA throws on an unknown host
    envelope type before it ACKs, so the relay would redeliver it forever.
  - An older PWA applies the empty delta as a no-op and stays on the old
    relay.
  - A new PWA switches that host record's `relay_url`, resets its `last_seq`
    to 0 (the new relay object numbers from scratch), and reconnects.
- **Moved slots.** The bridge keeps a second `RemoteTransport` to the legacy
  relay while the row exists. Outbound envelopes for a slot not yet moved use
  the legacy transport. Inbound frames from either transport are admitted by
  slot. A slot counts as moved, persisted in an additive table, once the
  account transport reports it online or delivers an envelope from it.
- **Ending the window.** The window ends when every slot has moved, or when
  the owner deletes the old relay. Before deletion the Serve tab lists the
  slots that have not moved. Deletion removes those device records and their
  imported slots, and those devices must pair again. Leaving the account also
  ends the window.
