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
| HostToken | Required shared deployment secret authorizing host operations |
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
pair approval plus slot registration, Append, Queue, Ack, Revoke, and Close.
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

## CLI

Build/run `go build -o /tmp/ws-remote-relay ./cmd/ws-remote-relay` from the Go
module directory. Configure:

| Environment | Flag | Default |
|---|---|---|
| LISTEN_ADDR | -listen | :8080 |
| HOST_TOKEN | -host-token | Required; prefer environment to command-line exposure |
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
