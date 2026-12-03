# Cloudflare blind relay

[![Deploy to Cloudflare](https://deploy.workers.cloudflare.com/button)](https://deploy.workers.cloudflare.com/?url=https%3A%2F%2Fgithub.com%2Fkang-sw%2Fwerkschaft%2Ftree%2Fmain%2Fagents-plugin-tool%2Fdeploy%2Fcf-remote-relay)

This self-contained ESM Worker implements ws-remote-relay/v1. Each opaque host
ID routes to its own SQLite Durable Object through RELAY_DO.idFromName(hostId).
It retains encrypted envelopes and encrypted pairing blobs without decrypting
them. HOST_TOKEN authorizes all host IDs on this deployment.

## Deploy

Use the button once this directory is published on the source repository's main
branch. It selects this package directory as the application root. After cloning,
set HOST_TOKEN as an encrypted Worker secret in the Cloudflare dashboard under
Settings → Variables and Secrets. Generate a strong random deployment secret and
provide the same value to the PC daemon. Keep it out of URLs and source control.

Alternatively, from this directory with Node 24 and npm available:

```sh
npx wrangler login
npx wrangler deploy
npx wrangler secret put HOST_TOKEN
curl https://ws-remote-relay.<your-subdomain>.workers.dev/v1/health
```

The secret command prompts for the value. Until configured, host routes return
503 unconfigured. Health returns
`{"status":"ok","protocol":"ws-remote-relay/v1"}`.
The Wrangler migration uses new_sqlite_classes for SQLite Durable Objects.
No build step, custom domain, external runtime package, or account write is
needed to run local tests. Wrangler itself is downloaded by npx for deployment.
Usage must stay within your Cloudflare plan's limits; hibernation avoids
continuous duration billing while sockets are idle.

## Protocol

Every host route starts with /v1/hosts/{hostId}, where hostId matches
[a-z0-9_-]{8,64}. HTTP host operations use Authorization: Bearer <HOST_TOKEN>:

| Method | Suffix | Behavior |
|---|---|---|
| POST | /pair/create | Return pairing_code and expires_at (5 minutes) |
| POST | /pair/redeem | Public: pairing_code + client_blob → 202 pending + redeem_ticket |
| GET | /pair/pending | Recover redeemed, unexpired requests |
| POST | /pair/approve | pairing_code, slot_id, slot_token_hash, host_reply_blob → approved |
| POST | /pair/reject | pairing_code → rejected |
| GET | /pair/status?code=... | Redeem-ticket bearer; terminal read consumes record |
| GET | /slots | Active slot IDs |
| DELETE | /slots/{slotId} | Purge both queues, close device with 4001 |

slot_token_hash is hexadecimal SHA-256 of a device token. The host encrypts that
token inside host_reply_blob; the relay stores only its hash. Pairing codes and
redeem tickets are random 256-bit values. Redeem is single-use (409 on replay),
expires at creation + 5 minutes (410), and uses a host-scoped 10/minute bucket.

Host WebSocket: /ws/host?after_seq=N.
Device WebSocket: /ws/device?slot=slotId&after_seq=N.
Browser clients offer ["ws-remote-relay.v1", "ws-auth.<base64url(token)>"].
Only ws-remote-relay.v1 is echoed. Host native clients may use bearer-only auth.
Device bearer headers and token query parameters do not authenticate.
Invalid/revoked credentials return HTTP 401 before upgrade.

Application frames are JSON text. Send uses
{"type":"send","envelope_id":"id","ciphertext":"base64url"}; hosts also supply
slot_id. The relay durably commits before accepted receipts and live envelope
delivery. Host receipts/deliveries include slot_id; device frames omit it.
envelope_id and slot_id match [A-Za-z0-9_-]{1,64}. Ciphertext is canonical,
unpadded base64url including empty, at most 64 KiB decoded. Oversize payloads
return nonfatal payload_too_large; wire messages over 96 KiB close with 1009.
Binary application messages close with 1003.
Sequence and cursor integers preserve the full uint64 range; exhaustion returns
store_error instead of wrapping. Sequences are stored as decimal strings and
emitted as exact JSON number tokens; ACK parsing uses ES2025 JSON source access. HTTP JSON bodies are bounded to
96 KiB. Error bodies/frames contain static codes and never include credentials
or ciphertext. Observability is disabled by default.

Device→host uses one monotonic sequence per host; host→device one per slot.
Reconnect replays seq > after_seq in order, then flush_complete with head_seq.
A cursor behind retained history receives gap_detected with earliest_seq first.
ACK {"type":"ack","up_to_seq":N} prunes the recipient queue through N.
ACK never advances a head. Retained envelope_id retries reuse their seq without
redelivery; that dedupe window ends after ACK, cap eviction, TTL, or revocation.
Queues retain at most 1,000 envelopes for 7 days. Rate buckets are independent
per slot/direction, burst 20 and refill 1/second, including retry attempts.
Per-frame errors preserve the shared host socket. Replacing a host/device
socket closes its predecessor with 1000.

Clients send literal ping at least every 30 seconds; pong is automatic through
the Hibernation API. Device presence uses device_online/device_offline.
A 60-second alarm checks the runtime's last automatic pong timestamp, falling
back to the attachment's connection time, and closes devices stale >90 seconds
with 1001. Exactly 90 seconds stays live. The last device leaving deletes the
alarm. Hibernation recovers identities from socket attachments and rate
buckets, slots, pairing, envelopes and sequence watermarks from SQLite.

## Storage and verification

Storage is Type 3 queues and Type 2 mutable metadata in the platform-owned
SQLite connection. Construction loads rows once. Authentication and queue/rate
reads use memory; heartbeat auto-responses have no SQL or application file I/O.
Changed records use one transactionSync transaction followed by storage.sync
before cache publication or output. New sends change an envelope, head and
bucket plus any individual retention deletes. Dedupe changes only its bucket
(and expiry deletes); unchanged ACK/revoke writes nothing. No whole-state
snapshot is rewritten. Socket lifecycle/message handlers consult the platform's
alarm metadata; they set an alarm only when active and absent, or delete it on
the last device's removal. Fired sweeps rearm once per 60 seconds while active. A failed durability barrier has uncertain outcome:
the object stops accepting store mutations until reconstructed; clients retry
using envelope_id. SQL statement counts are structural, not measured platform
filesystem or Windows antivirus costs.

Run with Node 24:

```sh
node --test
node --check src/worker.js
node --check src/store.js
```

In the source checkout, the generic runner reads the unchanged shared
protocol_vectors.json directly from the Go relay package, executing every case
against the real Worker entrypoint and DO methods. A row-based in-memory SQL
mock implements the actual query subset and transaction rollback; each SQL
statement and resulting row set is independently checked against Node's built-in
SQLite. No npm test dependencies, network, or real-time sleeps are used.
Tests also cover attached-socket hibernation, automatic heartbeat timestamps,
serialization across crypto/body/storage awaits, storage failures and routing.
A package-only clone from the deploy button has no shared vector file; run this
verification from a full source checkout. Cloudflare owns outbound WebSocket buffering; its documented Hibernation API
exposes no drain/backpressure measurement. A send exception detaches with 1013;
stored envelopes remain available for replay. This runtime does not add an
application ACK flow-control protocol. Local mocks do not exercise the
Cloudflare scheduler, network, quota enforcement or deployed storage durability.

Cloudflare references:
[hibernation state API](https://developers.cloudflare.com/durable-objects/api/state/),
[SQLite transactions and sync](https://developers.cloudflare.com/durable-objects/api/sqlite-storage-api/),
[deploy button subdirectories](https://developers.cloudflare.com/workers/platform/deploy-buttons/).
