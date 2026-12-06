# ws-remote-relay/v1

A blind, multi-host ciphertext relay. The Go HTTP handler and the Cloudflare
runtime share the executable contract in
[testdata/protocol_vectors.json](testdata/protocol_vectors.json). The relay
does not decrypt or interpret ciphertext, encrypted pairing blobs, or application
events. Deploy behind HTTPS/WSS for remote use.

## Embedding and lifecycle

`NewServer(Config) (*Server, error)` returns an `http.Handler` suitable for
`httptest.NewServer` or a production HTTP server. Configuration:

| Field | Meaning |
|---|---|
| HostToken | Legacy shared deployment secret authorizing host operations; required unless AccountBootstrapToken is set |
| AccountBootstrapToken | One-time secret that may claim an empty account directory (v2); optional |
| Store | Exclusive server-owned Store; nil creates a MemoryStore |
| Now | Concurrent-safe protocol clock; nil uses time.Now |
| MaxEnvelopeBytes | Decoded ciphertext limit; zero defaults to 65,536, valid range 1..65,536 |

`NewMemoryStore()` returns a concurrency-safe in-memory implementation.
`OpenSQLite(path)` returns a concurrency-safe SQLiteStore. `Server.Close()`
stops sockets with 1001, joins workers, and closes its Store; concurrent and
repeated calls are safe. Close the relay explicitly: HTTP server shutdown alone
does not close hijacked WebSockets. `Sweep()` performs deterministic liveness
checks after advancing an injected clock. Production checks run every 60 seconds
while device sockets exist; losing the last device cancels the timer.

The exported Store interface contains atomic slot/pair operations, atomic
pair approval plus slot registration, Append, Queue, Ack, Revoke, Directory,
CommitDirectory, and Close. Directory returns a copied recovery snapshot;
CommitDirectory atomically persists account deltas and their slot/queue removals.
Directory records use additive tables beside the v1 records, with immutable roster
rows and a root pin; cached reads and unchanged deltas perform no SQL operations.
Append returns the stored envelope, whether it was already retained, and an error.
Queue returns envelopes after a cursor, the monotonic head, and earliest retained
sequence (head + 1 if empty). Implementations copy returned state. Revoke removes
both directions' envelopes while keeping queue heads. Store methods are safe for
concurrent callers; a cached Store belongs to one live Server/process.

## HTTP endpoints

Host IDs match `[a-z0-9_-]{8,64}`. Every host route is prefixed with
`/v1/hosts/{hostId}`. HTTP host authentication uses
`Authorization: Bearer <HOST_TOKEN>`. JSON bodies are limited to 96 KiB.
Responses use JSON and `Cache-Control: no-store`; errors use
`{"error":"code"}`. Malformed bodies return 400, invalid authentication 401,
unknown routes/records 404, and unsupported methods 405.

| Method / suffix | Auth | Request / response |
|---|---|---|
| GET /v1/health (absolute) | None | 200: `{"status":"ok","protocol":"ws-remote-relay/v1"}` |
| POST /pair/create | Host | 201: `{"pairing_code","expires_at"}` |
| POST /pair/redeem | None | Body `{"pairing_code","client_blob"}`; 202: `{"status":"pending","redeem_ticket"}` |
| GET /pair/pending | Host | 200: `{"pending":[{"pairing_code","expires_at","status":"pending","client_blob"}]}` |
| POST /pair/approve | Host | Body `{"pairing_code","slot_id","slot_token_hash","host_reply_blob"}`; 200: `{"status":"approved"}` |
| POST /pair/reject | Host | Body `{"pairing_code"}`; 200: `{"status":"rejected"}` |
| GET /pair/status?code=... | Redeem ticket bearer | 200: pending, rejected, or approved result below |
| GET /slots | Host | 200: `{"slots":[{"slot_id"}]}`, sorted by slot ID |
| DELETE /slots/{slotId} | Host | 204, idempotent; revoke, close device with 4001, purge both queues |

Pairing codes and redeem tickets are random 256-bit unpadded base64url values.
The 5-minute lifetime starts at creation; redemption does not extend it.
Redeeming immediately makes the code single-use (409 on a retained replay;
410 at/after expiry). It emits
`{"type":"pair_redeemed","pairing_code","client_blob"}` to the online host.
Pending polling recovers redeemed requests if that notification was missed.

Only a redeemed, unexpired pairing can be approved/rejected (409 otherwise).
Slot IDs and envelope IDs match `[A-Za-z0-9_-]{1,64}`.
`slot_token_hash` is the 64-character hexadecimal SHA-256 of the device's token;
uppercase hex is accepted and normalized. Active slot IDs cannot be replaced
through approval (409). The host encrypts the plaintext slot token into
host_reply_blob; it never sends that plaintext to the relay.

Status polling requires the matching redeem ticket and returns:
`{"status":"pending"}`, `{"status":"rejected"}`, or
`{"status":"approved","slot_id","host_reply_blob"}`.
A terminal fetch consumes the record; later status/redeem calls return 404.
An expired retained record returns 410. Redeem is limited to a host-scoped
10-token bucket refilling at 10/minute (invalid/replay attempts also consume
tokens); exhaustion returns 429 `{"error":"rate_limited"}`.

## WebSocket authentication and frames

Host: `/ws/host?after_seq=N`.
Device: `/ws/device?slot=slotId&after_seq=N`.
The default cursor is zero; invalid unsigned cursors return 400.

A device offers subprotocols
`ws-remote-relay.v1, ws-auth.<base64url(slotToken)>`.
The auth encoding is unpadded base64url of the token's UTF-8 bytes, not its hash.
A host uses either a Bearer header or the same subprotocol carrier containing
HOST_TOKEN. Authentication completes before upgrade; invalid/revoked/missing
credentials return HTTP 401. Tokens in query parameters do not authenticate.
Only `ws-remote-relay.v1` is echoed, never `ws-auth.*`. A native bearer-only
host need not offer a subprotocol.

All application frames are JSON text, except literal text `ping` and `pong`.
Ciphertext is canonical unpadded base64url (including the empty string), limited
to 64 KiB decoded by default. Wire frames over 96 KiB close with 1009.
Binary application frames terminate the connection. Timestamps are UTC RFC3339
with optional fractional seconds.

| Frame | Fields / behavior |
|---|---|
| send (host) | `{"type":"send","slot_id","envelope_id","ciphertext"}` |
| send (device) | `{"type":"send","envelope_id","ciphertext"}`; slot comes from authenticated socket |
| accepted | `{"type":"accepted","envelope_id","seq","slot_id"?}`; slot_id only for receipts to host |
| envelope | `{"type":"envelope","envelope_id","seq","ciphertext","created_at","slot_id"?}`; slot_id only for delivery to host |
| ack | `{"type":"ack","up_to_seq":N}`; prune recipient queue through N, no reply |
| flush_complete | `{"type":"flush_complete","head_seq":N}` |
| gap_detected | `{"type":"gap_detected","earliest_seq":N}` |
| device_online/offline | `{"type":"device_online","slot_id"}` / `{"type":"device_offline","slot_id"}` |
| error | `{"type":"error","code","envelope_id"?,"slot_id"?}`; slot_id only in host send errors |

Direction device_to_host uses one increasing host_seq per host across all slots.
Direction host_to_device uses one increasing device_seq per host/slot.
Both start at 1; watermarks survive ACK, eviction, revocation, slot re-pairing,
and SQLite reopen. An ACK beyond the current head prunes existing data without
advancing or rewinding allocation.

The relay commits an envelope and its sequence watermark before accepted or
delivery. Retrying an envelope_id in the same direction/slot returns the
existing accepted seq and causes no second delivery. This dedupe window lasts
only while the envelope is retained; after ACK, cap, TTL, or revocation pruning,
the same ID allocates a new seq. Clients retain end-to-end event dedupe.

On connect, expired rows are removed, eligible envelopes are sent in ascending
seq order, then flush_complete reports the watermark even if nothing remains.
When N > 0 and N < earliest_seq - 1, gap_detected precedes replay. Empty queues
use earliest_seq = head_seq + 1. Each host inbox and each slot's device inbox
retains at most 1,000 envelopes and expires rows at age >= 7 days.

Upgrade/registration, replay, sends, ACK and revocation are serialized. Live
delivery cannot overtake initial flush. One host and one device socket per
host/slot are current; replacing one closes its predecessor with 1000.
A reconnecting host receives current device_online notices after its flush.

Each slot/direction has its own token bucket: burst 20, refill one/second.
Validation and rate checking precede retained dedupe; duplicate send attempts
also use tokens. Errors payload_too_large, unknown_slot, rate_limited,
invalid_ciphertext, invalid_envelope_id, invalid_frame and store_error are
nonfatal. Shared host connections survive an error for one slot. Error frames
echo supplied envelope_id and, for hosts, slot_id when present.

Devices send literal ping at least every 30 seconds; pong responds and refreshes
their heartbeat. Device attachment/removal emits presence to the host. A sweep
closes a device whose last ping is more than 90 seconds old with 1001 and emits
one device_offline; exactly 90 seconds remains live. Revocation uses 4001.
A bounded socket writer disconnects a slow consumer with 1013; retained envelopes
remain available for replay. Shutdown uses 1001.

## SQLite and file-operation budget

Queues use Type 3 SQLite storage; pairing/slot rows are small mutable records in
the same database. A single held connection uses WAL and synchronous=FULL.
Opening loads records once. Cached reads, authentication, ping/pong, rate checks
and unchanged mutations perform zero application filesystem operations and no
SQL reads. A new send performs one WAL transaction containing one envelope row
upsert, one head upsert and any individual retention deletes. Dedupe writes
nothing unless expiry also prunes rows. ACK/revoke/expiry commit only affected
row deletes; approval commits its pair and slot together. No action rewrites the
whole state or opens/stats a file in application code.

These are structural counts, not measured SQLite VFS syscalls. SQLite still
writes/syncs WAL pages and may checkpoint; receipt durability intentionally waits
for that commit. Windows antivirus syscall counts and latency have not been
measured. There was no previous relay implementation to measure as a baseline.

## Shared executable vectors (version 1)

Both runtimes interpret every case in protocol_vectors.json, using its name
only as a test label. Each case starts with empty storage, the initial_time
clock, variables, and HOST_TOKEN = host-secret. No scenario-specific production
or harness branches are permitted.

Steps execute in array order:

| op | Required fields / semantics |
|---|---|
| http | method, path, status; optional token (Bearer), body, expect, capture |
| connect | name, path, token, carrier (bearer/protocol/none), status; check upgrade and protocol echo |
| send | name and frame (JSON text) or text (literal text) |
| receive | name and expect (JSON) or text (literal); consumes exactly the next socket message |
| expect_close | name, code; next socket frame must be close with that code |
| disconnect | name; client closes connection |
| advance | seconds; advance protocol clock only, without implicitly sweeping |
| sweep | active_devices; run liveness sweep, assert remaining device socket count; CF also asserts its alarm is disarmed when zero |
| reopen | Close runtime and sockets, reconstruct over retained backing storage; reconnect in subsequent steps |
| repeat | start, count, steps; run steps for i in [start, start+count), assigning numeric variable i |

Expectations recursively match object subsets; arrays have exact length and
ordered elements (each element may itself be an object subset); scalar types and
values match exactly. Missing expected fields fail even when the expected value
is empty. Optional absent lists top-level fields that must not exist.
Capture maps variable names to dot-separated paths in the HTTP JSON response
(or a receive's decoded frame).

Strings containing `${variable}` interpolate variables; a string consisting
entirely of one reference preserves its value's JSON type. Thus repeat i can
supply a numeric seq while id-i uses interpolation into a string.
Unknown variables and unknown operations fail. A singleton
`{"$bytes":N}` expands to base64url of N zero bytes;
`{"$text":N}` expands to N ASCII x characters. These constructors exercise
real endpoints with large payloads without storing huge fixture strings.

The Go runner uses actual HTTP and masked RFC6455 clients, deterministic time,
and CI-aware wstestutil deadlines. Memory reopen reconstructs the Server over
the retained in-memory backing Store; SQLite reopen closes and reloads the actual
database, including watermarks, active slots and pending pairing records.
Heartbeat barriers prove duplicate delivery is absent without timed sleeps.
Additional tests gate persistence/replay boundaries to force both race orderings,
exercise concurrent allocation/dedupe, reject failed SQLite writes without cache
publication, and join concurrent Close calls.

# ws-remote-relay/v2 (account directory)

v2 is additive. Every v1 route, frame and vector above is unchanged. A relay
that implements v2 hosts one account directory beside its per-host relay
objects. The directory holds the account roster, per-host token hashes,
pending host enrollments, opaque slot grants and replay nonces. The relay is
untrusted for authenticity: it checks signatures only to gate authorization,
and every client re-verifies the roster against its pinned root key. Relay
code redeploys cannot change any credential, because credentials live in
storage and not in deployment secrets.

## Capability gate

`GET /v1/health` keeps `status` and `protocol` and adds:

```json
{"status":"ok","protocol":"ws-remote-relay/v1","protocols":["ws-remote-relay/v1","ws-remote-relay/v2"],"relay_version":2,"account_claimed":false,"account_id":""}
```

`relay_version` is an integer that increases with each relay code release. A
client uses `/v1/account/*` only when `protocols` contains
`ws-remote-relay/v2`.
An enrolling host takes `account_id` from health on trust (TOFU); the SAS covers
`account_id` so the approver detects a fake root, and after activation the host
fetches the roster and checks `AccountID(root_pub) == enrolled account_id`.

## Encodings

- Keys and signatures: unpadded base64url. Ed25519 and X25519 public keys are
  32 bytes; Ed25519 signatures are 64 bytes. Decoders reject padding,
  non-canonical encodings and wrong lengths.
- Hashes: lowercase hexadecimal SHA-256 (64 characters). `token_hash` is the
  SHA-256 of the host token's UTF-8 bytes, the same construction as
  `slot_token_hash`. Uppercase input is refused in signed records.
- Canonical JSON: compact (no whitespace), members in exactly the order listed
  below for that object, integers as decimal digits without sign, leading
  zeros or exponent (range 0..2^53-1), booleans as `true`/`false`, strings as
  UTF-8 with only `"` and `\` escaped (as `\"` and `\\`). Every string in a
  canonical object must be valid UTF-8 and must not contain U+0000..U+001F,
  U+007F, U+2028 or U+2029. Under that restriction Go's `json.Encoder` with
  `SetEscapeHTML(false)` and JavaScript's `JSON.stringify` on an object built
  in member order produce identical bytes. Records with unknown, missing or
  wrongly typed members are refused. Wire member order is irrelevant: the
  verifier rebuilds canonical bytes from the parsed members.
- `account_id`: lowercase hex of the first 16 bytes of SHA-256 of the Account
  Root Ed25519 public key (32 characters).
- `device_id`: `dev-` followed by the first 16 hex characters of SHA-256 of
  the device's Ed25519 public key. A device certificate's `subject_id` must
  equal this derivation.
- Account slot ID for a device: `acct-` followed by the first 16 hex
  characters of SHA-256 of the device's Ed25519 public key.
- Labels: 1..128 UTF-8 bytes.

## Records

A signed record travels as `{"record":{...},"sig":"<base64url>"}`. The
signature is Ed25519 over the UTF-8 bytes `ws-remote-account-v1/record\n`
followed by the record's canonical bytes. `record_id` is the hex SHA-256 of
the canonical record bytes alone (no prefix, no signature), so a second valid
signature over the same record is the same record.

`issuer` is `root:<base64url root public key>` for the Account Root Key, or
`cert:<record_id>` naming the issuer's certificate record. The signing key is
the root key or that certificate's `ed25519_pub`. A certificate whose
`ed25519_pub` equals the root key is malformed.

Certificate, members in order:

| Member | Value |
|---|---|
| v | 1 |
| type | `"cert"` |
| account_id | account ID |
| kind | `"host"` or `"device"` |
| subject_id | host: host ID (`[a-z0-9_-]{8,64}`); device: derived `device_id` |
| label | host or device label |
| x25519_pub | subject X25519 public key |
| ed25519_pub | subject Ed25519 public key (the subject's ApproverKey when approver) |
| approver | boolean; true lets the subject certify, revoke and resume |
| token_hash | host: host token hash; device: `""` |
| issuer | issuer reference |

Revocation, members in order: `v` (1), `type` (`"revoke"`), `account_id`,
`subject_ed25519_pub`, `mode` (`"retire"` or `"compromised"`),
`since_log_seq` (integer; must be 0 for `retire`), `since_hash` (the roster
entry hash at `since_log_seq`; the zero hash when `since_log_seq` is 0),
`issuer`. `since_hash` commits the revoker's signature to the exact log prefix
it treats as known good, so a relay cannot reorder a later certificate into
that prefix without invalidating the revocation.

Enrollment (unsigned; its canonical bytes feed the enrollment ID and SAS),
members in order: `v` (1), `type` (`"enroll"`), `account_id`, `host_id`,
`host_label`, `x25519_pub`, `ed25519_pub`, `token_hash`. `enrollment_id` is
the hex SHA-256 of these canonical bytes. The 6-digit SAS is the first four
bytes of that SHA-256 read as a big-endian unsigned integer, modulo
1,000,000, zero-padded to six digits. Both sides compute it locally; the relay
never returns a SAS.

## Roster log

The roster is an append-only, hash-chained log. Wire entry:
`{"seq":N,"prev_hash":"<hex>","record":{...},"sig":"<base64url>"}`. Seq starts
at 1. The entry hash is the hex SHA-256 of canonical
`{"seq":N,"prev_hash":"<hex>","record_id":"<hex>"}`. Entry 1 has a
`prev_hash` of 64 zeros; every later entry's `prev_hash` is the previous entry
hash. The head is `{"seq","hash"}` of the last entry; an empty log's head is
seq 0 with the zero hash. Clients verify the chain on every sync and refuse a
roster that does not extend their last verified head.

The entry hash alone is relay-computable, so it protects only the prefix a
client has already verified. A `compromised` revocation's signed `since_hash`
extends that protection to every client: a roster whose entry at
`since_log_seq` does not hash to `since_hash` is refused. A relay can still
withhold a suffix (clients see an older head) but cannot reorder it. A
`retire` revocation assumes the key was not stolen and pins no prefix; a
suspected theft uses `compromised`.

Validity is a pure function of the pinned root key and the log; relay and
clients apply the same rule from the shared vectors:

- `rev_first(k)`: the lowest seq of a revocation whose subject is key k, or
  infinity. `rev_since(k)`: the lowest `since_log_seq` among `compromised`
  revocations of k, or infinity. Accepted revocations are permanent.
- `issuer_ok(e)` for an entry e at seq s: issuer `root:R` holds when R is the
  pinned root key. Issuer `cert:X` holds when X is a certificate entry with
  seq below s, X has `approver: true`, `chain_ok(X)` holds, and for
  X's key k: s < `rev_first(k)` and s ≤ `rev_since(k)`.
- `chain_ok(c)` for a certificate c is `issuer_ok(c)`.
- `valid(c)` is `chain_ok(c)` and c's `ed25519_pub` has no revocation.
- A subject (its Ed25519 key) is active when it has at least one valid
  certificate. Its label, X25519 key and token hash come from its valid
  certificate with the highest seq; it is an approver when any valid
  certificate says so. A host subject with certificates, none valid, and an
  unrevoked key is inactive: its token hash stays in its certificates but
  authorizes nothing until a later valid certificate reactivates it.

Consequences: `retire` invalidates only the subject; certificates it appended
earlier stay valid. `compromised` also invalidates every certificate the key
appended after `since_log_seq`, transitively through what those certify. The
rule applies per issuer link, so a certificate issued by a still-valid
subject after another key's revocation is unaffected by that key. Ordering is
always the log seq, never a claimed time.

## Account endpoints

Account routes are absolute paths under `/v1/account/`. JSON body, response,
`Cache-Control` and error conventions follow v1.

Host token authentication on an account route: the bearer's token hash equals
the token hash of an active host subject; the request is then authenticated
as that host. A legacy HOST_TOKEN never authenticates an account route.

Device-signed requests carry four headers: `X-WS-Device` (device ID),
`X-WS-Timestamp` (decimal Unix seconds), `X-WS-Nonce` (base64url, 16..64
characters of `[A-Za-z0-9_-]`) and `X-WS-Signature`. The signature is Ed25519
by the device's active certificate key over `ws-remote-account-v1/request\n`
followed by canonical
`{"method":"GET","path":"<path and query as sent>","body_sha256":"<hex>","ts":N,"nonce":"..."}`
(`body_sha256` of the exact body bytes; empty body for GET). The relay checks,
in order: the device is active and the signature verifies (else 401
`unauthorized`); `ts` lies within ±120 s of the relay clock (else 401
`stale_request`; accepted when |now − ts| ≤ 120); the nonce has no record for
that device whose relay time t satisfies now − t < 300 s (else 401
`replayed_request`). Records with now − t ≥ 300 s are pruned. The nonce
check and its record form one serialized step with the other directory
operations, and the record is committed before the response; if that commit
fails the request fails with 500 `store_error` and is not served. Only a
successful request records its nonce.

| Method / path | Auth | Request / response |
|---|---|---|
| POST /v1/account/bootstrap | Bearer ACCOUNT_BOOTSTRAP_TOKEN | Body `{"root_pub","host_cert":{"record","sig"}}`; 201 `{"account_id","record_id","seq":1,"head":{"seq","hash"}}` |
| POST /v1/account/enroll | None, rate limited | Body `{"account_id","host_id","host_label","x25519_pub","ed25519_pub","token_hash"}`; 202 `{"enrollment_id","expires_at"}` |
| GET /v1/account/enrollments | Host token or device-signed | 200 `{"enrollments":[{"enrollment_id","expires_at","host_id","host_label","x25519_pub","ed25519_pub","token_hash"}]}` sorted by enrollment ID, unexpired only |
| POST /v1/account/certs | Signature only | Body signed certificate; 201 new or 200 already present: `{"record_id","seq","head":{"seq","hash"}}` |
| POST /v1/account/revocations | Signature only | Body signed revocation; 201 new or 200 already present: `{"record_id","seq","head":{"seq","hash"}}` |
| GET /v1/account/roster?after_seq=N | Host token or device-signed | 200 `{"account_id","root_pub","head":{"seq","hash"},"entries":[...]}` with entries of seq > N ascending; default N is 0 |
| POST /v1/account/grants | Host token | Body `{"grant_id","host_id","device_id","slot_id","nonce","sealed"}`; 201 `{"status":"stored"}` |
| GET /v1/account/grants | Device-signed | 200 `{"grants":[...]}`: only the caller's grants, sorted by host ID |
| POST /v1/hosts/{hostId}/slots/import | Host route auth | Body `{"slot_id","slot_token_hash"}`; 201 `{"status":"imported"}` |

Bootstrap checks, in order: bootstrap bucket (429 `rate_limited`); no
bootstrap token configured (503 `unconfigured`); bearer mismatch (401
`unauthorized`); directory already claimed (409 `already_claimed`); malformed
body or a certificate that is not a host certificate issued by
`root:<root_pub>` (400 `invalid_record`); certificate `account_id` not derived
from `root_pub` (409 `account_mismatch`); bad signature (403
`invalid_signature`). Success pins the root key, appends the certificate as
seq 1 and activates that host's token hash. A claimed directory never accepts
the bootstrap token again.

Enroll checks, in order: enroll bucket (429 `rate_limited`); unclaimed
directory (409 `unclaimed`); malformed body (400 `invalid_record`); wrong
`account_id` (409 `account_mismatch`); revoked key (409 `revoked_subject`);
host ID bound to another unrevoked key (409 `subject_conflict`); token hash
carried by another host subject with an unrevoked key (409 `token_conflict`);
more than 128
unexpired pending enrollments (429 `rate_limited`). A pending enrollment
expires 10 minutes after creation. Re-posting identical unexpired fields
returns the same ID and original expiry. Accepting a certificate for that
host ID and key removes its pending enrollments.

Certificate and revocation posts need no bearer; any presented bearer is
ignored. Checks, in order: unclaimed (409 `unclaimed`); malformed record (400
`invalid_record`); wrong account (409 `account_mismatch`); unknown issuer
certificate (403 `unknown_issuer`); bad signature by the issuer key (403
`invalid_signature`); for a certificate, revoked subject key (409
`revoked_subject`; revocation wins over idempotence). A record ID already in
the log then answers without changing anything: a revocation, or a
certificate whose `chain_ok` still holds, returns 200 with its original seq
and the current head; a certificate whose `chain_ok` no longer holds returns
403 `issuer_invalid`. A new record continues: issuer authority evaluated as if
appended at head seq + 1 (403 `issuer_invalid`). For a certificate: key
already certified under another kind or subject ID, or subject ID held by
another unrevoked key (409 `subject_conflict`); a host `token_hash` carried by
a certificate of another host subject whose key is unrevoked (409
`token_conflict`). For a revocation: key never certified (404
`unknown_subject`); `since_log_seq` above the current head seq (400
`invalid_record`); `since_hash` not equal to the entry hash at
`since_log_seq` (409 `head_mismatch`). Then the record is appended and its
effects applied before the response. Clients apply the same checks, from
`unknown_issuer` on, to every entry they verify.

Effects after every append are computed from the change in active subjects:

- A host becoming active, or changing token hash, makes that token hash
  authorize only that host ID. A host becoming inactive or revoked closes its
  host sockets with 4001, its hash no longer authorizes, and it loses every
  slot of its relay object (device sockets close with 4001, queues purged,
  watermarks kept). Re-certifying an inactive host restores its token; its
  devices then need new slots (account devices receive fresh grants, guests
  pair again).
- A device becoming inactive or revoked loses its account slot on every host
  of the account (device socket 4001, queues purged) and its grants.

Grant post checks: host token (401); `host_id` differs from the authenticated
host (403 `host_mismatch`); malformed (400 `invalid_body`: `grant_id` and
`slot_id` match the v1 ID pattern, `nonce` is 16 base64url bytes, `sealed` is
base64url of at most 8 KiB); `device_id` not an active device (404
`unknown_device`). A grant replaces any earlier grant for the same host and
device. The relay never interprets `sealed`.

Slot import registers `{slot_id, slot_token_hash}` exactly like a pairing
approval but without a pairing record: 400 `invalid_body`, 409 `slot_exists`
for an active slot ID. Re-issue is DELETE then import.

## Host route authentication in v2

Every host-authenticated v1 route and `/ws/host` accept either the legacy
HOST_TOKEN (when configured) or a token whose hash is the active token hash of
that route's host ID, compared in constant time. A per-host token never
authorizes another host ID. 503 `unconfigured` is returned only when no legacy
HOST_TOKEN is configured and the host ID has no certificate with an unrevoked
key; otherwise a mismatch is 401 `unauthorized`. Tokens and hashes are never
logged, echoed in errors or attached to hibernating sockets.

## Rate limits and CORS

Bootstrap and enroll each use one account-wide token bucket of 10 tokens
refilling at 10 per minute, consumed by every attempt. Account routes used by
browsers (`enrollments`, `roster`, `certs`, `revocations`, `grants`,
`mesh-pause`) answer
OPTIONS preflight and carry the v1 CORS headers;
`Access-Control-Allow-Headers` is
`Content-Type, Authorization, X-WS-Device, X-WS-Timestamp, X-WS-Nonce, X-WS-Signature`
on every CORS response.

## Persistence

The root pin, roster log, pending enrollments, grants, recorded nonces, the
current mesh pause record and mesh inboxes with their watermarks survive
SQLite reopen and Durable Object eviction. Effects are applied in the
same commit as the append or are re-derivable from the log on load; a crash
never leaves a token authorizing a subject that the log makes inactive.

## Mesh pause records

The account-wide mesh kill switch is a signed record that is kept beside the
roster, never inside it. A roster entry of type `mesh_pause` stays malformed,
so Phase 1 and 2 clients never meet an unknown roster record. Members, in
order:

| Member | Value |
|---|---|
| v | 1 |
| type | `"mesh_pause"` |
| account_id | account ID |
| pause_seq | integer 1..2^53-1, strictly increasing per account |
| paused | `true` pauses the mesh, `false` resumes it |
| issuer | `cert:<record_id>` of the signer's certificate (`root:` is refused) |

The signature, `record_id` and wire form follow `## Records`. The relay holds
one current record. With no record, the mesh is running and the current
`pause_seq` is 0.

| Method / path | Auth | Request / response |
|---|---|---|
| POST /v1/account/mesh-pause | Signature only | Body: signed record. 201 when stored, 200 when the record ID equals the current record: `{"record_id","pause_seq","paused"}` |
| GET /v1/account/mesh-pause | Host token or device-signed | 200 `{"pause":{"record","sig"}}`, or `{"pause":null}` when no record exists |

POST needs no bearer, and any bearer presented is ignored. Checks, in order:

1. unclaimed (409 `unclaimed`);
2. malformed record (400 `invalid_record`);
3. wrong account (409 `account_mismatch`);
4. unknown issuer certificate (403 `unknown_issuer`);
5. bad signature (403 `invalid_signature`);
6. issuer certificate not valid at the current head, meaning `valid(c)` fails:
   its chain does not hold or its key is revoked (403 `issuer_invalid`);
7. `paused:false` signed under an issuer certificate whose `approver` is false
   (403 `not_approver`);
8. record ID equal to the current record (200, no change);
9. `pause_seq` not above the current `pause_seq` (409 `stale_pause`).

A stored record then replaces the current one, and its effects apply in the
same serialized step, before the response. Any valid member, host or device,
may pause the mesh. Only an approver may resume it.

Clients verify a pause record themselves before acting on it:

- The signature verifies under the issuer certificate's key.
- That certificate is in the client's verified roster and `chain_ok` holds.
- `pause_seq` is above the highest value the client has accepted.
- A resume (`paused:false`) also requires the issuer certificate to be `valid`
  (key unrevoked) and `approver: true`.
- An unknown issuer triggers one roster sync and a retry. A record that still
  fails is ignored, and the client keeps its current state. A pause from a
  since-revoked key still counts, because pausing is the safe direction.

## Agent mesh

Daemons of one account exchange end-to-end encrypted mail through the
destination host's relay object. The relay sees only host IDs, envelope IDs
and ciphertext. Payload crypto is specified in
`internal/wsremote/mesh.md`.

### Connection

`GET /v1/mesh/ws?after=<host_id>:<seq>[,<host_id>:<seq>...]` is a WebSocket
upgrade. The credential carriers are those of `/ws/host`: a Bearer header, or
the subprotocol pair `ws-remote-relay.v1, ws-auth.<base64url(token)>`, of
which only `ws-remote-relay.v1` is echoed.

- **Authentication.** Only an account host token authenticates. Its hash must
  be the active token hash of a host subject, and the socket is then that
  host's mesh socket. A legacy HOST_TOKEN names no host and never
  authenticates `/v1/mesh/ws`. An unclaimed directory returns 503
  `unconfigured`. Any other failure returns 401 `unauthorized`.
- **Cursor.** `after` lists the last processed seq per source host. Sources
  that are omitted default to 0. A malformed list, a host ID that does not
  match `[a-z0-9_-]{8,64}`, a repeated host, or an invalid unsigned integer
  returns 400 `invalid_cursor`.
- **One current socket per host.** A new socket replaces its predecessor,
  which closes with 1000. Mesh sockets and `/ws/host` sockets are independent.
  Literal `ping` is answered with `pong`. There is no presence sweep.

### Replay on connect

1. Expired rows are removed.
2. If a pause record exists, the relay sends `mesh_paused` or `mesh_resumed`
   carrying that record. With no record, no pause frame is sent.
3. For each source host that has a queue for this destination, in ascending
   host ID order:
   - when `after` for that source is N > 0 and N < earliest_seq − 1, the relay
     sends `gap_detected {src_host, earliest_seq}`;
   - it then sends that source's retained envelopes with seq > N, in
     ascending order.
4. One `flush_complete {heads}` follows. `heads` maps every source that has a
   watermark above 0, and every source named in `after`, to its head seq
   (0 when it has none).

Live delivery never overtakes the initial flush.

### Frames

| Frame | Fields / behavior |
|---|---|
| send (host) | `{"type":"send","dst_host","envelope_id","ciphertext"}` |
| accepted | `{"type":"accepted","envelope_id","seq","dst_host"}` |
| envelope | `{"type":"envelope","src_host","envelope_id","seq","ciphertext","created_at"}` |
| ack | `{"type":"ack","src_host","up_to_seq":N}`: prunes this host's inbox from `src_host` through N; no reply; an unknown source is a no-op |
| flush_complete | `{"type":"flush_complete","heads":{"<src_host>":N,...}}` |
| gap_detected | `{"type":"gap_detected","src_host","earliest_seq":N}` |
| mesh_paused / mesh_resumed | `{"type":"mesh_paused","pause":{"record","sig"}}` / `{"type":"mesh_resumed","pause":{"record","sig"}}` |
| error | `{"type":"error","code","envelope_id"?,"dst_host"?}`, which echoes the supplied values |

Ciphertext, envelope ID, frame size, binary-frame and timestamp rules are
those of v1.

**Send checks**, in order:

1. frame shape (`invalid_frame`), envelope ID (`invalid_envelope_id`),
   ciphertext (`invalid_ciphertext`, `payload_too_large`);
2. `dst_host` is not an active host subject of the account, or equals the
   sender (`not_member`);
3. the account is paused (`mesh_paused`);
4. the token bucket of the directed edge (src, dst) is empty
   (`rate_limited`). The bucket allows a burst of 20 and refills one per
   second;
5. retained dedupe on (dst, src, envelope_id) returns the original `accepted`
   seq and causes no second delivery;
6. otherwise the envelope is committed to the destination's inbox for that
   source, `accepted` is returned, and the envelope is delivered live to the
   destination's current mesh socket.

Every error is nonfatal. `store_error` also applies.

### Queues

Each (destination, source) inbox has its own monotonic seq starting at 1. Its
watermark survives ACK, eviction, purge and reopen. Retention, the
1,000-envelope cap, the 7-day TTL and dedupe-only-while-retained are the v1
rules, applied per (destination, source) inbox.

### Effects

- **Host becomes inactive or revoked.** Applied with the existing account
  effects: its mesh socket closes with 4001, its own mesh inbox is purged for
  every source, and every other host's inbox from it is purged. Watermarks
  are kept. Re-activation restores nothing.
- **Stored pause with `paused:true`.** Every mesh inbox of the account is
  purged (watermarks kept), so nothing flushes after a resume. `mesh_paused`
  goes to every connected mesh socket.
- **Stored resume.** `mesh_resumed` goes to every connected mesh socket.

## Shared executable vectors (version 2)

`testdata/protocol_vectors_v2.json` uses the version 1 runner semantics with
these additive fields:

- File and case `config`: `{"host_token": string|null,
  "account_bootstrap_token": string|null}`; a case value overrides the file
  value, null means not configured.
- File `keys`: name to 64-hex 32-byte seed. A seed is an Ed25519 private key
  seed and, separately, an X25519 private scalar (RFC 7748 clamping).
- `http` steps accept `headers` (object of strings).
- Constructors, expanded after `${...}` interpolation, innermost first:
  `{"$ed25519_pub":"name"}`, `{"$x25519_pub":"name"}`,
  `{"$account_id":"name"}` (root key name), `{"$device_id":"name"}`,
  `{"$sha256":"text"}` (hex of UTF-8 bytes),
  `{"$record_id":{record}}`, `{"$sign":{"key":"name","record":{record}}}`
  (expands to the signed wire form), and
  `{"$device_auth":{"key":"name","method":"GET","path":"...","ts":N,"nonce":"..."}}`
  (expands to the four device headers with an empty body).

The cross-runtime record vectors in
`internal/wsremoteaccount/testdata/account_vectors.json` pin canonical bytes,
record IDs, signatures, entry hashes, SAS values and validity outcomes for Go,
the Cloudflare template and the browser client.
`internal/wsremoteaccount/testdata/mesh_pause_vectors.json` does the same
for pause records: canonical bytes, record IDs, signatures and the client
acceptance outcome against a verified roster. Mesh cases live in
`protocol_vectors_v2.json`:
- mesh send and receive between two members;
- refusal for a non-member and for a revoked host;
- a pause that blocks sends, emits `mesh_paused` and drops queued envelopes;
- a pause, then a resume, while the destination is disconnected: on
  reconnect the destination first receives `mesh_resumed` with the newer
  record, then nothing is replayed for the purged envelopes;
- queue replay after reconnect, with per-source `after` and `gap_detected`;
- token isolation: `/v1/mesh/ws` derives the host from the token alone, so
  host A's token reaches only A's inbox. That token gets 401 on host B's
  routes, including `/v1/hosts/B/ws/host`, and A's mesh socket never
  receives an envelope addressed to B.

## CLI

Build/run `go build -o /tmp/ws-remote-relay ./cmd/ws-remote-relay` from the Go
module directory. Configure:

| Environment | Flag | Default |
|---|---|---|
| LISTEN_ADDR | -listen | :8080 |
| HOST_TOKEN | -host-token | Required unless an account bootstrap token is set; prefer environment to command-line exposure |
| ACCOUNT_BOOTSTRAP_TOKEN | -account-bootstrap-token | Optional; enables claiming the v2 account directory |
| DB_PATH | -db | relay.sqlite |
| MAX_ENVELOPE_BYTES | -max-envelope-bytes | 65536 |

Flags override environment. Environment secrets are excluded from flag defaults
and help/error output. Interrupt/SIGTERM closes HTTP and relay resources.
Verify from the module directory:

```sh
go test -race ./internal/wsremoterelay/... ./cmd/ws-remote-relay/...
GOOS=windows go vet ./internal/wsremoterelay/... ./cmd/ws-remote-relay/...
go build -o /tmp/ws-remote-relay ./cmd/ws-remote-relay
```

This is a new isolated T0 surface; it does not modify existing daemon stores,
MCP calls, configuration manifests or launchers.
