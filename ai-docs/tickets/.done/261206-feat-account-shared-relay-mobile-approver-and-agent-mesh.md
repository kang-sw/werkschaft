---
title: "1 계정 공용 Relay(CF·셀프호스팅 공통) · 모바일 Approver 계정 페어링 · 원격 에이전트 E2EE 메시"
related:
  261201-epic-ws-companion-remote: "closed parent initiative; its security, outbound-only and T0 invariants bind this ticket, and its browser group-room max_hops stays unchanged"
  261202-feat-ws-remote-relay-v1: "landed ws-remote-relay/v1 contract, Go relay and CF template that Phase 1 extends additively"
  261202-feat-ws-remote-bridge-engine: "landed RemoteTransport, per-device X25519 crypto, ws-pair://v1 pairing and CF auto-deploy that Phases 1-2 extend"
  261202-feat-ws-mailbox-remote-peer: "landed id:remote-<token> virtual peer and remote provenance relations that Phase 3 extends with a mesh peer kind"
  261202-feat-ws-remote-chat-pwa-and-drawer: "landed Shared Core PWA/drawer whose multi-host storage Phase 2 extends"
  261203-feat-ws-remote-cf-verify-and-worker-teardown: "landed per-host Worker verify/teardown that Phase 1 must keep for legacy workers and branch for the shared relay"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 46faad7e59624532
sage-review-design-reviewed: 46faad7e59624532
completed: 2026-12-06
---

# Account-shared relay, Mobile Approver account pairing, and daemon-to-daemon E2EE agent mesh

## Background

Companion Remote (`261201-epic-ws-companion-remote`, closed) ships a blind
ciphertext relay `ws-remote-relay/v1` with two runtimes that share one
executable vector suite: the Cloudflare Worker template
(`agents-plugin-tool/deploy/cf-remote-relay/`) and an embeddable self-hosted Go
relay with CLI (`agents-plugin-tool/internal/wsremoterelay/`,
`agents-plugin-tool/cmd/ws-remote-relay/`), both bound to
`internal/wsremoterelay/testdata/protocol_vectors.json`
(`internal/wsremoterelay/README.md:3-7,167-172`). **A self-hosted relay already
exists**; this ticket extends it, it does not create one.

Three limits of the landed design motivate this ticket:

1. **Per-host Worker sprawl and a deployment-wide secret.** One-click deploy
   names every Worker `ws-remote-relay-<8hex>` from the host ID
   (`internal/wsremote/cf_deploy.go:137-140`), stages the template under that
   name (`cf_deploy.go:405-408,790-805`), and writes one deployment-wide
   `HOST_TOKEN` secret (`cf_deploy.go:426-461`). The Worker authorizes every
   host route with that single secret (`deploy/cf-remote-relay/src/worker.js:182-187,288`),
   and the Go relay takes one `HostToken` for all hosts
   (`internal/wsremoterelay/README.md:14-16,40-41`). A second machine of the same
   owner gets a second Worker; a leaked `HOST_TOKEN` authorizes every host ID on
   that deployment.
2. **Pairing is host-scoped.** A phone pairs one host at a time via
   `ws-pair://v1` and a relay slot inside that host's `RemoteRelayDO`
   (`worker.js:226-271`). The PWA already stores many hosts keyed by `host_id`
   with a per-host `relay_url` (`frontend/src/remote-chat/storage.ts:54,102-103,194`),
   but nothing lets a phone discover the owner's other servers, approve a new
   server, or revoke a device everywhere.
3. **Hosts cannot talk to each other.** Cross-PC rooms are brokered by an open
   browser (`frontend/src/remote-chat/broker.ts`), and the epic forbids any new
   inbound daemon listener (`261201-epic-ws-companion-remote` Non-Scope, line 28).
   Remote mail reaches a session only as a `id:remote-<token>` peer
   (`internal/wsmailbox/address.go:27,69,79-82`) with sanitized relations that
   never inherit project peer authority (`internal/mcp/lead_mail.go:213-223,356`;
   `internal/mcp/mailbox_remote.go:18-23`).

The owner settled the direction on the whiteboard (Decisions 1-4 below) with
zero open policy questions.

## Decisions

Decisions 1-5 are owner whiteboard settlements relayed by the lead on
2026-12-06; Decisions 6-16 are handler-drafted technical or announced choices
reported to the lead with this ticket; Decision 17 is the owner's (2471)=c; Decision 18 is the lead's Phase 3
review-fix settlement relayed on 2026-12-06.

1. **(2460)=a — One account, one shared relay with an account directory.**
   New and upgraded enrollments use a single account-wide Worker named exactly
   `ws-remote-relay` (the template's own name, `deploy/cf-remote-relay/wrangler.toml:1`)
   that hosts one `AccountDirectoryDO` (host roster, account-device roster,
   signed certificate and revocation log, pending enrollments, mesh pause
   state) beside the existing per-host `RemoteRelayDO` instances. Each host
   authenticates with its **own token bound to its `host_id`**; a host token
   never authorizes another host ID's routes, account administration, or
   another host's mesh inbox. Existing `ws-remote-relay-<8hex>` Workers and
   legacy `HOST_TOKEN` authorization keep working unchanged (T0). A second or
   third server enrolling into an already-deployed `ws-remote-relay` never
   rewrites that script's secrets.
   - Rejected: keeping per-host Workers for new enrollments (sprawl, no account
     view); one shared deployment secret for all hosts (blast radius the owner
     asked to remove).
2. **(2468)=a — Account-level pairing with a zero-trust Mobile Approver.**
   - The first phone/PWA pairing on any enrolled server offers
     `[✓] Grant Approver Authority (manage/approve new servers & devices)`,
     default ON for the account's first paired device and default OFF for
     later (secondary/guest) devices.
   - Approver devices and approved servers each hold their own Ed25519
     **ApproverKey**, certified by the Account Root Key or by another
     non-revoked approver. A new server (e.g. an office PC) that enrolls while
     every other server is asleep is approved from the phone in one tap,
     confirmed by QR or a 6-digit SAS: the phone signs the new server's
     certificate (its X25519 and Ed25519 public keys) and posts it to
     `AccountDirectoryDO`.
   - Every host and device verifies every certificate and revocation locally
     against the pinned Account Root public key; the relay and the Cloudflare
     account are untrusted for authenticity (a compromised relay can withhold
     log entries but cannot forge them).
   - A phone paired once auto-discovers every existing and future server of
     the account; one action revokes a device or host across all servers.
   - Existing host-scoped pairing slots (guests, cross-account single-host
     sharing) keep working unchanged (T0).
   - Rejected: per-host pairing as the only path; approval that requires an
     already-online server; trusting relay-supplied keys without signatures.
3. **Self-hosted transparent parity (part of the (2468)=a round).** The new
   `/v1/account/*` and `/v1/mesh/*` endpoints form a transport-agnostic HTTP and
   WebSocket **Relay Protocol v2**. The Cloudflare Worker implements it on
   SQLite Durable Objects, and the existing Go relay
   (`internal/wsremoterelay/`, `cmd/ws-remote-relay/`) implements the exact same
   endpoints on its Store/SQLite, so daemons, PWA, approver certificates and the
   mesh behave identically with zero Cloudflare dependency. Both runtimes run
   one shared v2 vector file, exactly as v1 does today.
   - Rejected: a CF-only v2; a second, separate self-hosted relay binary
     (duplicates the landed one).
4. **(2461)=c — Autonomous daemon-to-daemon E2EE agent mesh.**
   - Daemons of the same account exchange X25519 end-to-end encrypted mail
     through their relay with no browser `RemoteChatBroker` open. Transport
     stays outbound-only from every daemon (epic Non-Scope line 28).
   - Each host exposes its existing `remote_bound` sessions
     (`internal/wsremote/directory.go:36-44`) to its account mesh peers only
     while its per-host `mesh_enabled` setting is on.
   - A mesh sender is tagged `[remote-mesh: <host_label> / <session_label>]`
     (the first content line after the relation line) and carries the existing
     relation literal `remote`; it never inherits local parent, child or
     peer-lead authority (`lead_mail.go:215-217` invariant). Decision 13 records
     why no new relation literal is added.
   - Hops between trusted own-account servers are **unlimited**. Guards:
     (a) a duplicate / fast ping-pong loop detector with a content-hash sliding
     window and a circuit breaker that posts a clear notice; (b) an emergency
     kill switch — one action pauses the whole account mesh from the Dashboard
     or the PWA — plus the per-host `mesh_enabled` toggle.
   - The browser group-room `max_hops` cap (default 4, epic Cross-Child
     Decisions line 57) is a different surface and stays unchanged.
   - Rejected: browser-brokered cross-host mail only; a fixed hop cap for mesh.
5. **T0 compatibility verdict.** Every cross-version surface below stays T0
   (`ai-docs/manuals/release-compatibility.md:60-66,76-91`); see
   `## Constraints → Compatibility`. No hello, protocol, schema-version or tool
   removal boundary is crossed.

Technical decisions (chosen on technical grounds; reasoning stated):

6. **Certificate chain.** Account Root Key (Ed25519) is generated by the
   bootstrapping host and never leaves it; it certifies that host and the
   first approver devices. Any non-revoked ApproverKey may certify hosts,
   devices and further approvers. A certificate names its issuer by the
   issuer's certificate record ID (SHA-256 of its canonical bytes; the root by
   its pinned key), not by key, so re-certifying an invalidated subject never
   silently restores the certificates it issued - each affected subject is
   re-certified on its own (Decision 17's affected list). Verification walks
   issuer links to the pinned root; a revoked subject is invalid, and the
   effect of an issuer's revocation on certificates it issued earlier follows
   Decision 17. A revoked subject key can never be certified again. Certificates and
   revocations are canonical JSON with fixed field order (the same technique
   as `EnvelopeAAD`, `internal/wsremote/crypto.go:89-101`) signed with Ed25519,
   signature base64url. Go uses `crypto/ed25519`; the PWA reuses the already
   vendored `@noble/curves` (`frontend/package.json` devDependencies;
   `frontend/src/remote-chat/crypto.ts:2`). Over WebCrypto Ed25519 - browser
   support is uneven and the dependency is already bundled. Over a single
   root-only signer - the owner requires approval while the root host sleeps.
   Root rotation and recovery after loss of the root host are out of scope;
   existing approvers keep approving after root loss.
7. **Bootstrap claim.** The first host that deploys `ws-remote-relay` writes a
   one-time `ACCOUNT_BOOTSTRAP_TOKEN` secret at deploy time; only that token can
   claim an empty `AccountDirectoryDO` (`POST /v1/account/bootstrap`, pinning the
   root public key). Once claimed, the bootstrap token is never accepted again
   and later hosts never need or write any secret. The Go relay takes the same
   value from `-account-bootstrap-token` / `ACCOUNT_BOOTSTRAP_TOKEN`. Over
   unauthenticated trust-on-first-use - a scanner that finds the workers.dev URL
   first could claim the account.
8. **Mesh transport rides the destination host's relay object.** Each host's
   `RemoteRelayDO` gains a mesh inbox per source host with the v1 queue
   semantics (monotonic seq, ACK, flush, dedupe only while retained, ending on ACK/cap/TTL/revocation pruning, 1,000-envelope cap,
   7-day TTL; `internal/wsremoterelay/README.md:113-129`). A sender's frame
   names `dst_host`; the relay forwards only when the directory lists both
   hosts as approved, non-revoked members of one account and the mesh is not
   paused. Over a central mesh-router object - a single hot object for all
   traffic; over direct daemon connections - violates the outbound-only rule.
9. **Mesh identities reuse the remote peer grammar but not its tables.** A mesh
   correspondent is an `id:remote-<token>` handle (existing grammar
   `^remote-[a-z0-9]{8,24}$`, `address.go:27`) recorded in a new additive
   `remote_mesh_peers` table of `remote-mailbox.sqlite`, so older binaries never
   read a new conversation kind from `remote_peers`. Over a new address
   grammar - old dispatchers would refuse it; over new rows in `remote_peers` -
   an older binary would load an unknown `conv_kind`.
10. **Per-host settings live in the bridge store.** `mesh_enabled` (default
    OFF) and the cached account state live in additive `remote-bridge.sqlite`
    tables, like `bridge_cf_deploy` and `bridge_pwa_config`
    (`agents-plugin-tool/internal/wsremote/bridge_store.go#L175-L182`, `agents-plugin-tool/internal/wsremote/bridge_store.go#L212-L225`), and are edited in the
    dashboard Serve tab. No remote setting exists in `config.json`/the settings
    catalog today, so none is added.
11. **PWA account state uses a separate IndexedDB database**
    (`ws-remote-account`), leaving the existing `ws-remote-chat` database at version 1
    (`agents-plugin-tool/frontend/src/remote-chat/storage.ts#L97-L106`), so a cached older PWA never hits a `VersionError`.
12. **Loop-detector defaults.** Per directed edge (source host+session →
    destination session): trip when the same SHA-256 of normalized content
    (Unicode NFC, case-folded, whitespace runs collapsed, trimmed) crosses the edge 3 times within 60 s, or when a session pair exchanges more
    than 20 messages within 60 s while strictly alternating; the breaker opens
    that pair for 10 minutes. Both sender (before encrypt) and receiver (after
    decrypt) enforce it, so one patched peer cannot bypass it. Values are named
    constants; making them user settings is out of scope.
13. **Mesh provenance reuses the `remote` relation literal (announced).** The
    owner's T0 requirement (Decision 5) decides it: an older binary strips only
    the relation literals it knows (`lead_mail.go:354-367`), so a new
    `[relation: remote-mesh]` line would survive in a held text's body after a
    downgrade — a display-only degradation that the manual grades T1
    (`release-compatibility.md:62-63`). `remote` is already the no-authority
    remote provenance (`lead_mail.go:215-217`), and the mesh identity is carried
    by the sender tag line. The discovery output's `relation` value for mesh
    correspondents is likewise `remote`. Rejected: a new `remote-mesh` relation
    literal (T1).
14. **Account request authentication and replay.**
    - Certificates, revocations and pause records are self-authenticating:
      the relay accepts them on signature-chain validity alone, whichever
      bearer presented them. Re-posting an accepted record is an idempotent
      200 no-op (record ID = SHA-256 of its canonical bytes). A certificate
      whose subject key is revoked, or that Decision 17 invalidates for its
      issuer (appended after the issuer's revocation, or after a
      `compromised` revocation's `since_log_seq`), is refused, so replaying an
      old certificate never resurrects a revoked subject (revocation wins).
    - Pause/resume records carry a monotonic `pause_seq`; relay and clients
      accept only a sequence above the current one.
    - Read endpoints (`enrollments`, `roster`) accept an approved host token
      or a device-signed request: headers carrying the device ID and an
      Ed25519 signature over canonical `{method, path, body_sha256, ts, nonce}`;
      `ts` must lie within ±120 s of the relay clock and a nonce is refused if
      seen for that device within the last 5 minutes (stored in the directory
      object, pruned by the existing alarm pattern).
    - A host token authorizes only its own `/v1/hosts/{host_id}/*` routes, its
      own `/v1/mesh/ws`, and the two read endpoints. It never authorizes
      bootstrap, another host's routes or mesh inbox, or any account state
      change without a valid signature.
    - Over bearer-only device credentials — a stolen device bearer would allow
      replay without the device key. Over relay-held sessions — adds relay
      state with no gain over signed requests.
15. **The shared relay holds no long-lived secret.** Per-host token hashes,
    the pinned root key and the roster live in Durable Object (or Go Store)
    storage, not Worker secrets; `ACCOUNT_BOOTSTRAP_TOKEN` matters only until
    the claim. Code redeploys therefore cannot clobber any credential,
    whatever Wrangler does with secrets. Later hosts never run `secret put`.
    Over per-host Worker secrets — each enrollment would rewrite the script's
    secrets, the clobbering the owner ruled out.
16. **Discovered-server access through host-issued sealed slot grants.** A
    device certificate carries `{device_id, device_label, x25519_pub,
    ed25519_pub, approver}`. When a host verifies a new account device
    certificate in the roster, it creates a slot itself: slot ID
    `acct-<first 16 hex of SHA-256(device ed25519_pub)>`, a fresh slot token
    registered by hash through `slots/import`, and the token sealed to the
    device's X25519 key with the `SealHostReplyBlob` construction used for the
    pairing host reply (`internal/wsremote/pairing.go:465`), with the grant ID
    in place of the pairing code, a fresh 16-byte nonce in place of the client
    nonce, and its own HKDF info label `ws-remote-account-v1/slot-grant` (never
    the pairing reply's `ws-remote-pair-v1/host-reply`, `pairing.go:21`, so the
    two message types stay domain-separated). It is posted as an opaque grant
    `{grant_id, host_id, device_id, slot_id, nonce, sealed}`; `grant_id` and
    the slot ID both match `bridgeIDPattern`. Re-issue (a host crashed
    between import and grant, or a device was re-certified): the host deletes
    the slot through the existing `DELETE /v1/hosts/{id}/slots/{slot}` route
    (`worker.js:212-221`), imports a fresh token, and posts a new grant; the
    device uses the newest grant per host. The device opens the grant,
    connects with v1 device auth, and derives v1 per-device keys
    (`crypto.go:56-71`) with the host X25519 key taken from that host's
    verified certificate. The relay never sees slot tokens or keys. Over
    directory-minted device credentials - would make the untrusted relay an
    authority; over a device-signed WebSocket connect - changes the v1 device
    auth path that guests and old PWAs use.
17. **(2471)=c — Issuer revocation mode is chosen at revoke time (owner,
    relayed by the lead 2026-12-06).** A revocation record carries
    `mode: "retire" | "compromised"` and, for `compromised`, `since_log_seq`.
    - `retire`: only the subject key becomes invalid; certificates it appended
      to the roster log earlier stay valid.
    - `compromised`: the subject key becomes invalid and so does every
      certificate that key appended to the log after `since_log_seq`,
      transitively through certificates those certify. Certificates it
      appended at or before `since_log_seq` stay valid. The UI defaults
      `since_log_seq` to the key's last known-good use and lists the
      affected subjects, each with a one-tap re-certify by another approver.
    - Under both modes, any certificate appended to the log after the
      revocation entry with that key in its issuer chain is refused.
    - Ordering is the roster log seq, never claimed timestamps (no trusted
      time). The relay and every client apply this one rule from the shared
      vectors, so they agree on who is active.
    - The roster log is a hash chain: each entry is `{seq, prev_hash, record}`
      with `prev_hash` = SHA-256 of the previous entry's canonical bytes.
      Clients verify the chain on every sync and refuse a roster that does not
      extend their last verified head (seq + hash), so a relay cannot renumber
      a thief's certificates to at or below `since_log_seq` for any client that
      has synced; hosts also compare heads over the mesh (Phase 3
      `roster_head`). This keeps Decision 2's "can withhold but cannot forge"
      for the log-position rule.
    - Invalidation keeps a host's token hash, marked inactive; a later valid
      certificate for the same (non-revoked) host key reactivates it, so a
      one-tap re-certify restores the host without re-enrollment. A revoked
      subject key's token hash is deleted.
    - Rejected: (a) full cascade — revoking a lost phone would take every server
      it approved offline; (b) subject-only as the sole mode — a thief's
      pre-revocation certificates would survive.

18. **Phase 3 discard notices are durable; delivery does not hold the gate.**
    `remote_mesh_notices` is an additive Type 3 SQLite queue in
    `remote-mailbox.sqlite`, with `user_version` still 1. Pause/gap-resume and
    account-epoch cleanup record one intent per affected session (mail rows
    only) in the outbox deletion transaction. The applied generation may
    advance and a gap-resume may reopen once those intents are durable.
    Delivery retries on engine start, reconnect, later transitions and the
    existing one-second tick. Stable random notice IDs key senderless
    `PostSystemOnce(remote-mesh)` admission witnesses and hard wakes; a durable
    `posted` checkpoint precedes witness finalization and intent deletion.
    This covers crashes after mailbox claims and during cleanup without
    duplicate delivery or orphaned witnesses. Rejected: logging failed posts
    after deleting the only source rows; waiting for delivery before reopening.
    **T0 both ways:** the new writer adds only the notice table
    (`mesh_store.go:46-47`, `mesh_outbox.go:167-186`); the schema-1 opener
    accepts version 1 and restores named tables (`store.go:92-108`), and the
    older `restore`/browser writers leave additions untouched, as exercised by
    `TestMeshLegacyRestoreLeavesAdditions`. Re-upgrade restores remaining
    intents from `mesh_notices.go:42-56` and retries them. Mailbox witnesses
    reuse existing queue maps (`wsmailbox/remote_admission.go:24-62`).
    Reads use memory and unchanged/empty retries perform no SQL; each new intent
    shares the discard WAL commit, with one posted update and one delete on
    successful delivery. No new process, file handle or polling sleep is added.
    Windows scanner file-operation/latency measurement is unavailable in this
    macOS run; transaction boundaries and memory-only reads are covered by
    failure/reopen tests.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/)

### Compatibility (all T0)

| Surface | Old/new behavior | Evidence |
|---|---|---|
| CF Worker v1 routes `/v1/hosts/{id}/*`, frames, vectors | Unchanged; per-host Workers keep `HOST_TOKEN`; the shared Worker accepts a per-host token **or** a configured `HOST_TOKEN`, and returns `unconfigured` only when neither exists for that host | `worker.js:52-56,182-187,288`; `protocol_vectors.json` stays green unchanged |
| `/v1/health` | Keeps `"protocol":"ws-remote-relay/v1"`; adds `protocols` and `relay_version` fields only | `worker.js:70-75`; `CheckRelayHealth` checks both `status == ok` and `protocol == ws-remote-relay/v1`; the JSON decoder accepts extra fields (`agents-plugin-tool/internal/wsremote/transport.go#L350-L356`, `agents-plugin-tool/internal/wsremote/transport.go#L435-L453`) |
| New `/v1/account/*`, `/v1/mesh/*` | Additive; old daemons never call them; new daemons capability-gate on `protocols` before use | release-compatibility.md:76-79 |
| `wrangler.toml` migrations | Tag `v1` untouched; new tag `v2` adds `new_sqlite_classes = ["AccountDirectoryDO"]`; redeploying a per-host Worker with it adds an unused class | `wrangler.toml:10-12` |
| Shared Worker redeploy | Code upload only; no `secret put` when the script exists; bundled `relay_version` newer than the deployed one is the only redeploy trigger. Credentials live in DO storage (Decision 15), so correctness does not depend on Wrangler's secret handling | Today's per-host flow writes `HOST_TOKEN` after every deploy (`cf_deploy.go:447-461`); the shared path drops that step |
| `remote-bridge.sqlite` | Additive `CREATE TABLE IF NOT EXISTS` tables; `user_version` stays 1 because a value above 1 is refused by older binaries | `bridge_store.go:159-182,209` |
| `remote-mailbox.sqlite` | Additive `remote_mesh_peers` (and mesh dedupe) tables; `user_version` stays 1 | Versions above 1 are refused (`agents-plugin-tool/internal/wsremote/store.go#L91-L101`); schema stays 1 (`agents-plugin-tool/internal/wsremote/store.go#L114-L134`); restore scans `conv_kind` directly into its string alias without enum validation (`agents-plugin-tool/internal/wsremote/store.go#L170-L185`, `agents-plugin-tool/internal/wsremote/contracts.go#L50-L55`) |
| MCP `mailbox.send` | No new tool or argument; mesh replies use the existing `id:remote-<token>` grammar | `address.go:72-93`; `mailbox_tools.go:153-163,220-233` |
| MCP discovery output | Additive JSON field (`remote_mesh`) on the existing peers/correspondents output; legacy callers ignore it | `mailbox_tools.go:540-561` |
| Mesh relation line | Reuses the existing `[relation: remote]` literal, which older binaries already strip; no new literal (Decision 13) | `lead_mail.go:354-376` |
| Pairing reply blob / snapshot backup | Additive JSON fields are accepted; the host-reply parser selects known fields, while backup import preserves some nested extra fields | `agents-plugin-tool/frontend/src/remote-chat/crypto.ts#L302-L315`; `agents-plugin-tool/frontend/src/remote-chat/storage.ts#L216-L242` |
| Config manifest / settings catalog | Unchanged (Decision 10) | — |

### Security

- Outbound-only daemons; no new daemon listener and no reuse of dashboard,
  LAN, MCP or provider-auth privileges (epic Non-Scope line 28, Cross-Child
  Decisions lines 59-61).
- The relay stays blind: it stores public keys, signatures, token hashes and
  ciphertext only. Host tokens are stored as SHA-256 hashes, compared in
  constant time (`worker.js:29-34` pattern), and never logged, attached to
  hibernating sockets (`worker.js:95`), or echoed in errors.
- Relay-side signature checks gate authorization only; clients re-verify every
  certificate and revocation themselves before trusting a key or showing a
  server/device. Mesh keys come only from verified certificates.
- Mesh AEAD keys are per host pair and direction, derived with HKDF info
  strings distinct from `ws-remote-e2e-v1/*` (`crypto.go:56-71`), with AAD binding
  account ID, source host, destination host and envelope ID.
- Unauthenticated endpoints (`bootstrap` with its token, `enroll`) are rate
  limited with the existing token-bucket pattern (`worker.js:240-244`).

### Engineering

- Source files stay under 40,960 bytes. `worker.js` (19,881 B), `cf_deploy.go`
  (29,284 B), `bridge.go` (35,711 B), `mailbox_tools.go` (30,958 B),
  `broker.ts` (33,386 B), `adapters.ts` (32,782 B) and `ui-serve.ts`
  (32,919 B) take only thin wiring; new logic goes in new files (for example
  `src/account.js`, `src/mesh.js`, `internal/wsremoterelay/account.go`,
  `internal/wsremote/account*.go`, `internal/wsremote/mesh*.go`). Tests that
  already exceed the limit (`cf_deploy_test.go` 41,709 B, `bridge_test.go`
  77,429 B, `remote_chat_routes_test.go` 54,235 B) are not grown; new tests go in
  new files.
- `ai-docs/manuals/performance.md`: memory-first account/mesh caches, delta
  row writes, no network I/O under store locks, no per-request subprocesses.
- `ai-docs/manuals/testing.md`: event-driven synchronization and CI-aware
  bounded waits; no timed sleeps (reuse `wstestutil` deadlines as the v1 runner
  does, README lines 204-211).
- `ai-docs/manuals/frontend-typescript.md`: PWA/drawer changes are TypeScript
  under `frontend/src/remote-chat/`, built by `build.mjs`.
- `ai-docs/manuals/shipped-surface-boundary.md` applies to every new
  agent-facing string (relation line, mesh sender tag, notices).

### Out of scope

- Account Root Key rotation or recovery after root-host loss.
- Making loop-detector thresholds user settings.
- Non-HTTP transports, encrypted file push, `<ws:view>` in the PWA (epic
  deferrals).
- Cross-account mesh; guests stay host-scoped.
- Removing per-host Workers or legacy `HOST_TOKEN` support.

## Prior Art

- v1 relay contract and shared vector runner: `internal/wsremoterelay/README.md`,
  `deploy/cf-remote-relay/test/harness.js`, `internal/wsremoterelay/vectors_test.go`.
- Per-device crypto and AAD canonical JSON: `internal/wsremote/crypto.go`;
  PWA mirror `frontend/src/remote-chat/crypto.ts`.
- Pairing and slots: `internal/wsremote/pairing.go`, `worker.js:189-271`.
- CF deploy/verify/teardown runner: `internal/wsremote/cf_deploy.go`
  (`deploy` 385-467, `Teardown` 607-696).
- Remote peer validation and outbox: `internal/wsremote/hooks.go:22-62,223-265`;
  `PeerHooks` contract `internal/wsremote/contracts.go:144-148`.
- Session directory snapshot/delta envelopes: `internal/wsremote/directory.go:46-66,156-169`.

## Prior Decisions

- 0ac6538df (2026-12-05, commit): "Preserve crypto, relay, flush, push, zero-secret backup/import, DnD and revocation checks while adapting mobile utilities to Settings and directory groups to collapsed defaults." — bearing: constrains
- 003456c26 (2026-12-03, commit): "Cloudflare secret rollout is asynchronous: verify immediately, then progressive backoff under a 45-second context budget." — bearing: constrains
- c3da4ec5b (2026-12-03, commit): "Verification uses per-probe contexts capped at 15 seconds and injected clock/backoff hooks; static diagnostic codes and phrases prevent reflected token, CLI output, and relay error leakage." — bearing: constrains
- 4170fea5a (2026-12-03, commit): "Both public health and authenticated slots must succeed before promotion and OnConnect." — bearing: constrains
- e7355ff84 (2026-12-03, commit): "Use standard crypto/ecdh X25519 plus official x/crypto HKDF and XChaCha20-Poly1305; separate direction subkeys and fixed JSON AAD prevent reflection or metadata swaps" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsremote/, agents-plugin-tool/internal/wsremoterelay/, agents-plugin-tool/deploy/cf-remote-relay/, agents-plugin-tool/frontend/src/remote-chat/ |
| scope.surface | cross-module | Relay endpoints, daemon mailbox integration and PWA |
| scope.new_public_symbol | yes | AccountDirectoryDO export and new account/mesh endpoints |
| scope.new_type_contract | yes | Signed certificates/revocations, v2 frames and additive store tables |
| scope.test_surface | new-files | protocol_vectors_v2.json and new test files required by phases |
| complexity.reuse_points | confirmed | Read RemoteRelayDO, Store, BridgeStore, PeerHooks, EnvelopeAAD and IndexedDBStore |
| complexity.side_effect_risk | high | Deployment secrets, revocation, durable queues and autonomous cross-host delivery |
| risk.correctness | high | Certificate chains, token isolation, dedupe and loop termination span both runtimes |
| risk.fit | high | Account authority and mesh must preserve guests and browser hop limits |
| risk.test | high | Cross-runtime vectors, offline approval and downgrade fixtures required |
| risk.security_or_contract | high | Untrusted relay, delegated signing authority and claimed T0 compatibility |

## Phases

### Phase 1: Relay Protocol v2 account directory, per-host tokens, shared relay deploy (CF + Go parity)

Goal: one `ws-remote-relay` per account with an account directory, per-host
tokens and host-to-host approval, identical on the CF Worker and the Go relay;
v1 untouched.

Scope:
- **Protocol v2 account endpoints** on both runtimes (exact paths and bodies
  are fixed by the v2 vector file this phase adds):
  - `POST /v1/account/bootstrap` — bootstrap token; pins root public key,
    registers the bootstrapping host certificate and its token hash; 409 once
    claimed.
  - `POST /v1/account/enroll` — unauthenticated, rate limited; a pending host
    enrollment `{host_id, host_label, x25519_pub, ed25519_pub, token_hash}`
    with a 10-minute expiry; response carries the enrollment ID. The 6-digit SAS
    is derived client-side from SHA-256 of the canonical enrollment bytes.
  - `GET /v1/account/enrollments` — an approved host token or a
    device-signed request (Decision 14); pending list.
  - `POST /v1/account/certs` — a signed certificate (host, device, approver
    grant); the relay verifies the chain against the pinned root and the
    revocation log, then activates the subject (a host's token hash becomes
    valid for that host only).
  - `POST /v1/account/revocations` — a signed revocation with its mode
    (Decision 17); immediately invalidates the token, sockets (4001),
    slots and mesh queues of the subject and, for `compromised`, of every
    subject it invalidates transitively.
  - `GET /v1/account/roster` — same authentication as `enrollments`; the
    append-only signed log (certs and revocations with a monotonic log seq,
    hash-chained per Decision 17) for local verification.
  - Certificate, revocation and (Phase 3) pause posts follow Decision 14:
    signature-authorized, idempotent by record ID, revocation wins. The relay
    applies exactly the chain and revocation rule the clients apply (same
    vectors), so relay and clients never disagree on who is active.
  - `POST /v1/account/grants` (host token) / `GET /v1/account/grants`
    (device-signed, returns only that device's grants) — opaque per-device
    slot grants used by Phase 2 discovery (Decision 16); the relay stores the
    sealed blob and never sees the slot token.
  - `POST /v1/hosts/{id}/slots/import` (that host's token) — registers
    `{slot_id, slot_token_hash}` without a pairing record; used by Phase 2
    discovery and the upgrade path. 409 for an existing slot ID; re-issue is
    delete-then-import (Decision 16).
  - `/v1/health` adds `account_claimed` (bool) besides `protocols` and
    `relay_version`.
  - CORS: the device-facing account routes (`enrollments`, `roster`, `certs`,
    `revocations`, `grants` GET, pause) gain the `withCORS` treatment
    (`worker.js:57-68`; WebSocket upgrades need none), with the device-signature
    headers added to `Access-Control-Allow-Headers`; the Go relay matches
    (`internal/wsremoterelay/cors_test.go` pattern).
- **Per-host tokens** on `/v1/hosts/{id}/*`: the host token is checked
  against that host's registered hash; legacy `HOST_TOKEN` still authorizes
  when configured. The Go relay's `Config.HostToken` becomes optional when an
  account bootstrap token is configured (README Config table).
- **Wrangler**: `src/account.js` exports `AccountDirectoryDO`; `wrangler.toml`
  adds the `ACCOUNT_DIR` binding and migration tag `v2`. Internal DO-to-DO calls
  use paths the public fetch handler never forwards.
- **Daemon (`internal/wsremote/`)**:
  - Account state in bridge-store tables (root public key, own host cert,
    own ApproverKey, roster cache with log seq, account relay URL).
  - Shared deploy path in a new file: if no Worker named `ws-remote-relay`
    answers v2 health in the signed-in account, deploy it, `secret put`
    `ACCOUNT_BOOTSTRAP_TOKEN` once, bootstrap. Bootstrap retries with the
    existing verify-then-progressive-backoff pattern under its 45-second
    budget (Prior Decision 003456c26), because secret rollout is asynchronous.
    If it exists and reports `account_claimed: true`, never write any secret;
    upload code only when the bundled `relay_version` is newer; enroll as
    pending and show the SAS.
  - Unclaimed shared relay (`account_claimed: false`, e.g. the first host
    failed between `secret put` and bootstrap): the host that holds the
    bootstrap token retries bootstrap; any other host shows "finish setup"
    in the Serve tab and may, only while the directory is unclaimed, write a
    fresh `ACCOUNT_BOOTSTRAP_TOKEN` and bootstrap itself. No credential exists
    before the claim, so nothing is clobbered (Decision 15). Enrollment is
    refused (409 `unclaimed`) until the claim.
  - Approval from an approved host's dashboard Serve tab (SAS compare →
    sign → `POST /v1/account/certs`).
  - Teardown of a shared-relay host revokes its own host certificate and
    deregisters; it never runs `wrangler delete` on `ws-remote-relay`. Deleting
    the shared Worker stays a separate explicit action. Per-host Worker teardown
    (`cf_deploy.go:607-696`) is unchanged.
  - Advanced direct-URL setup accepts a v2 Go relay URL and follows the same
    bootstrap/enroll flow.
- **Self-hosted Go relay**: `internal/wsremoterelay` implements every v2
  endpoint on its Store (MemoryStore and SQLite, additive tables);
  `cmd/ws-remote-relay` gains `-account-bootstrap-token` /
  `ACCOUNT_BOOTSTRAP_TOKEN`; README documents v2 beside v1.

Verification:
- New `testdata/protocol_vectors_v2.json` interpreted by both the Go runner and
  the CF harness with the existing op set (`http`, `connect`, `advance`,
  `reopen`, …); no scenario-specific branches. Covers bootstrap single-claim,
  enrollment expiry, chain verification (valid, unknown issuer, revoked
  issuer), Decision 17 revocation modes (`retire` keeps a host certified
  earlier by the revoked approver; `compromised` with `since_log_seq` keeps
  certificates at or before that seq, invalidates later ones transitively and
  closes their sockets; a certificate appended after either revocation is
  refused; re-certifying an invalidated host reactivates its inactive token
  hash while the certificates it issued stay invalid until re-certified one by
  one; re-certifying a revoked key is refused), roster hash-chain continuity
  (each entry's `prev_hash`), slot re-issue by delete-then-import, per-host token isolation (host A's token → 401 on host B's
  `/v1/hosts/B/*` routes and on bootstrap — the mesh-inbox isolation case is
  added with the Phase 3 vectors; an unsigned or
  wrongly signed cert/revocation post → refused whatever bearer is presented;
  A's token → 200 on `enrollments`/`roster`), device-signed request
  acceptance plus stale-`ts` and reused-nonce refusal, idempotent re-post of an
  accepted cert, refusal of a replayed cert whose subject was revoked, revocation closing sockets with 4001, legacy
  `HOST_TOKEN` still authorizing, `unconfigured` only when neither credential
  exists, `account_claimed` before/after bootstrap and `unclaimed` enroll
  refusal, grant post/read isolation (device X reads only X's grants), slot
  import then v1 device connect with that slot token, CORS preflight on the
  account routes with the signature headers, and SQLite reopen preserving the
  roster and grants.
- Existing `protocol_vectors.json` passes unchanged in both runtimes.
- Go unit tests: canonical cert bytes, chain walk, revocation precedence, SAS
  derivation vectors shared with TypeScript (`testdata` file).
- `cf_deploy` tests (new file): existing shared script → no `secret put`
  call and no redeploy at equal `relay_version`; fresh account → exactly one
  bootstrap-secret write; bootstrap retried after a first 401 under injected
  backoff hooks; unclaimed relay → secret write allowed, claimed relay →
  never; shared teardown never invokes `delete`.
- Bridge-store tests: additive tables on a v1 store, `user_version` still 1,
  reopen restores account state.
- `go test -race ./internal/wsremoterelay/... ./cmd/ws-remote-relay/... ./internal/wsremote/...`,
  `GOOS=windows go vet` on the same packages, and `npm test` in
  `deploy/cf-remote-relay`.

### Result (a59bf2a5a) - 2026-12-06

Landed on `impl/develop/lingo-other-pond` (`0ac3a1b9b..a59bf2a5a`):
- Spine: Relay Protocol v2 contract in `internal/wsremoterelay/README.md`
  (`b2547f631`, spine-review fixes `2e21aa49c`: `since_hash`, `token_conflict`,
  revoked-subject precedence, inactive hosts lose slots, nonce atomicity).
- `internal/wsremoteaccount` shared pure package (canonical JSON, enrollment
  ID/SAS, IDs, token hash, domain-prefixed Ed25519 sign/verify, signed
  requests, hash-chained roster with revocation/affected evaluation) plus
  `testdata/account_vectors.json` shared with TypeScript (`a60dd2cf0`).
- Go relay v2 account directory, per-host tokens, grants, slot import, health
  `account_claimed`/`account_id`, `protocol_vectors_v2.json`, cmd flag
  (`585544d6f..636f884de`); CF Worker `AccountDirectoryDO` parity and harness
  (`dc95a6009..80f57a580`).
- Daemon `AccountManager` (bootstrap/enroll/poll/approve/revoke/affected/
  leave/sync, additive bridge-store tables, `user_version` 1)
  (`5b77a52ae`, `63f74b8ee`); guarded shared `ws-remote-relay` deploy and
  account teardown plus `/api/remote/serve/account/*` routes (`d2d807ff8`,
  `e28927655`); Serve tab account card (`d74bde601`).
- Lite review (0 Critical, 5 Important) fixed: F1 bootstrap-secret retry via an
  installed-token marker, F2 Leave/rejoin roster reconciliation, F3 legacy
  mutations refused with 409 `account_member` while enrolling/member
  (`db2891e78`); F3 UI hiding legacy controls, F4 forced local Leave after any
  failed Leave or on `auth_lost`, F5 parent Serve refresh on activation
  (`a59bf2a5a`).

Verification:
- `go test -race ./internal/wsremote/... ./internal/wsremoterelay/...
  ./cmd/ws-remote-relay/... ./internal/wsremoteaccount/...`: PASS.
- `go test -race -run 'Remote|Serve|Pair|Account' ./internal/wsdashboard/...`:
  PASS. Full wsdashboard suite has pre-existing unrelated Node-fixture failures
  (`syncUnheldAsks`, `ResizeObserver`, `C.vrmSentinels`, phone-grip
  `leftUpperArm`) and a timeout in `TestPagesRenderTheThemeCookieOnTheRoot`.
- `GOOS=windows go vet` on the same packages, `go build ./...`, `gofmt -l`:
  clean.
- `npm test` in `deploy/cf-remote-relay`: 152/152 (v1 12/12, v2 9/9,
  account 89/89); existing `protocol_vectors.json` unchanged.
- `npm run verify` in `frontend`: 1334 pass / 2 skipped / 0 fail;
  `node build.mjs` built all bundles. No UI screenshots (no browser tooling in
  this run).

Decisions:
- Shared package `internal/wsremoteaccount` instead of `account*.go` in the
  relay package; certificates use generic `kind`/`subject_id`/`label` fields;
  host certificates carry `token_hash`; issuer revocation evaluated per link.
- Health adds `account_id` (trust on first use, bound by the SAS, re-verified
  after activation).
- Existing 120 s relay verify budget reused instead of 45 s.
- A host refused with 401/503 reports `auth_lost`; it never infers its own
  revocation without a verified roster record.
- Leave: approver self-revokes; non-approver gets `needs_approver_revoke`;
  `force` clears locally and names the still-active certificate.
- Shared deploy keeps unversioned `npx wrangler`; discovery is known URL →
  `wrangler triggers deploy` URL parse → not-found means fresh; an ambiguous
  probe fails closed (no upload, no secret) and suggests direct-URL join.
- Phase 3 pause rule fixed now: any valid member may pause, resume needs an
  approver.
- Observation: the 6-digit SAS can be ground by an active malicious relay
  (~1e6 key generations); the QR full-fingerprint path resists this.

### Phase 2: Account-level pairing, Mobile Approver, auto-discovery, global revoke, upgrade path

Depends on Phase 1 (directory, certs, per-host tokens).

Scope:
- **Pairing opt-in**: during `ws-pair://v1` approval on an account host, the
  dashboard shows `Grant Approver Authority`, default ON when the account has no
  device yet, OFF otherwise. The encrypted host reply carries the account
  root public key, the device certificate (and the approver grant when
  checked), and the account relay URL. Without an account the flow is the
  current host-scoped flow, byte for byte (T0).
- **PWA (`frontend/src/remote-chat/`)**: device Ed25519 key via
  `@noble/curves`; `ws-remote-account` IndexedDB database (root key, own certs,
  roster cache); roster sync and local chain verification; auto-discovered
  servers appear in the address book with their sessions, connecting per host
  through the slot grant each host issues (Decision 16; no extra pairing).
- **Approver UI (PWA and drawer)**: pending-enrollment card with host label
  and 6-digit SAS (or QR scan of the new server's enrollment fingerprint) →
  one tap signs and posts the certificate. Device/host list with one action to
  revoke anywhere (signed revocation) that asks "Retire" or "Lost/compromised
  since …" (Decision 17), previews the affected subjects for the chosen
  log point, and offers one-tap re-certify for each. Non-approver devices see
  no approval controls.
- **Daemon**: consumes roster changes — revoked devices lose slots on this host,
  newly certified account devices get slots without pairing (slot import +
  sealed grant, Decision 16); host-scoped guest
  slots are unaffected by account revocations unless the same device was
  revoked.
- **Upgrade path for a per-host-Worker host (opt-in)**: the Serve tab offers
  "Move to account relay"; the daemon enrolls (Phase 1), imports existing
  slot-token hashes into its new `RemoteRelayDO` through an authenticated v2
  host route, sends each paired device an encrypted `relay_moved` control
  envelope over the old relay, and keeps the old Worker until the owner
  deletes it. PWAs that understand `relay_moved` switch `relay_url` and are
  routed through the account relay from their first envelope there. During the
  migration window the bridge keeps a second, legacy `RelayWSTransport` to the
  old Worker and routes each not-yet-moved slot through it (today `Bridge`
  holds one transport, `bridge.go:279-315`; the per-slot routing lives in a new
  file). The window ends when every slot has moved or the owner deletes the
  old Worker; remaining devices then need re-pairing, and the Serve tab lists
  them before deletion.

Verification:
- TypeScript tests: cert canonical bytes and signatures against the shared Go
  vectors; roster verification rejects forged, unknown-issuer and revoked
  chains and a log whose `prev_hash` breaks or that does not extend the
  pinned head; a slot grant opens only under the `slot-grant` label;
  discovery merges into existing host records without duplicating
  contacts; the separate IndexedDB database leaves the existing version
  unchanged; approver controls hidden for non-approvers.
- Go tests: pairing reply with and without account (no-account bytes equal to
  today's); approver grant defaults; roster-driven slot add/remove; guest slot
  survives an unrelated account revocation; `relay_moved` and slot import;
  after migration a device that ignores `relay_moved` (older PWA fixture)
  still exchanges envelopes in both directions through the old per-host
  Worker (Go relay stand-in with legacy `HOST_TOKEN`), while a migrated
  device does so through the account relay.
- Two-host integration test over the Go relay (`httptest`): host A bootstraps,
  device pairs with approver grant, host B enrolls while A is closed, the
  device approves, B verifies the chain locally and the device discovers B
  and connects through B's sealed grant. Then (Decision 17) a `retire`
  revoke of the device removes it from both hosts while B stays certified
  and connected; in a second run, a `compromised` revoke with `since_log_seq`
  before B's approval invalidates B as well, both hosts and the remaining
  devices show B in the affected list, and a one-tap re-certify by host A's
  ApproverKey restores B (its inactive token hash reactivates, Decision 17).
- `npm run verify` in `frontend`, Go race tests as in Phase 1.

### Result (a282b2310) - 2026-12-06

Landed on `impl/develop/lingo-other-pond` (`737fb42f3..a282b2310`; Phase 3
spine commits `b6b2e6779`, `4ee78b1e0` interleave and are excluded):
- Spine: daemon↔PWA contract `internal/wsremote/account-clients.md`
  (`c92e92b0d`).
- Go pairing scope (`account`/`host`, persisted per code), account pairing
  approval with signed device certificate and `acct-` slot, sealed slot grants
  plus `testdata/slot_grant_vectors.json` (`c92e92b0d..3a14c443d`);
  roster-driven slot reconcile (grant rows, revoked-key guest cleanup),
  `Recertify` and its dashboard route (`3a14c443d..5dfd39d5d`).
- TypeScript account core (canonical records, roster verify/affected, SAS,
  signed requests, grant open) against the shared vectors
  (`5dfd39d5d..5ae193b0a`); PWA `ws-remote-account` v1 storage, identity,
  discovery merge, approver service, `relay_moved` handling
  (`5ae193b0a..b697e8c74`); approver UI in PWA and drawer, Serve pairing scope
  controls (`b697e8c74..24d085aef`).
- Move to account relay: legacy relay row, slot import, `relay_moved` notice,
  dual transport, legacy deletion with unmoved list (Go
  `24d085aef..ee696319a`; Serve UI `ee696319a..ffdec8dd4`).
- Two-host integration test over the Go relay (`ffdec8dd4..e853b786b`).
- Lite review (0 Critical, 1 Important) fixed: account certificates and
  recertifications are issued from the host's newest valid approver
  certificate (`a282b2310`).

Verification:
- `go test -race ./internal/wsremote/... ./internal/wsremoteaccount/...
  ./internal/wsremoterelay/...`: PASS (each Go leaf and the fix);
  `go test -race -run TwoHost -count=3 ./internal/wsremote/...`: PASS.
- `go test -race -run 'Remote|Pair|Account|PWA' ./internal/wsdashboard/...`:
  PASS. `TestFirstPaintStyleInServedPageHeads` fails only under `-race` on a
  heavily loaded machine (500 ms client timeout) and passes without `-race`;
  full-suite Node-fixture failures are pre-existing as in Phase 1.
- `GOOS=windows go vet`, `go build ./...`, `gofmt -l`: clean.
- `npm run verify` in `frontend`: 1484 pass / 2 skipped (pre-existing);
  `node build.mjs` built 32 bundles. No UI screenshots (no browser tooling).

Decisions:
- `POST /api/remote/pair/create` takes `{scope, approver}`; host scope keeps
  today's bytes; a code without a persisted row is host scope.
- One PWA identity (Ed25519 + X25519) is reused as `device_pub` for every new
  pairing; companion structs/functions keep existing pairing bytes.
- Account slot `slot_exists`: rotate the token for the same `acct-` ID,
  persist, DELETE, retry once.
- `relay_moved` is an additive member on an empty `directory_delta` (older
  PWAs throw before ACK on unknown host envelope types); the PWA resets
  `last_seq` to 0 on a move.
- Dual transport keeps separate ACK cursors; a slot counts as moved once the
  account transport reports it online or delivers from it; one notice per
  legacy connection; old Worker deletion clears CF metadata only.
- `AccountStatus` adds `head_seq`, `subjects[].last_appended_seq`, and
  `migration`.
- Not implemented: QR scan of the enrollment fingerprint (the SAS path
  satisfies the scope's "or"). The migration card title stays after legacy
  deletion; no `ui-serve.test.ts` case for its per-host wiring.

### Phase 3: Daemon-to-daemon X25519 E2EE agent mesh with loop breaker and kill switch

Depends on Phases 1-2 (certificates for keys; roster for membership; PWA
surface for the kill switch).

Scope:
- **Relay**: `/v1/mesh/ws` (host token) carries `send {dst_host, envelope_id,
  ciphertext}`, `accepted`, `envelope {src_host, …}`, `ack`, `flush_complete`,
  `gap_detected`, `error` with v1 semantics per source host (Decision 8);
  `mesh_paused` / `mesh_resumed` frames when the account pause flag changes;
  sends are refused (`mesh_paused`, `not_member`) while paused or when either
  host is not an approved member. Identical on both runtimes, covered by v2
  vectors.
- **Daemon mesh engine (new files)**: per-peer keys from verified certs;
  encrypted payload kinds `directory_snapshot`/`directory_delta` (reusing the
  `directory.go` shapes, `remote_bound` sessions only, sent only while
  `mesh_enabled`), `mail`, `receipt`, `roster_head` (each peer's verified log
  seq and hash, so withheld revocations are detected and reported).
- **Mailbox routing**: inbound mesh mail to a `remote_bound` session is
  admitted through the existing durable-input/outbox path with a
  `remote_mesh_peers` handle (Decision 9); `ValidatePeer`/`SendReply` resolve mesh
  handles so `mailbox.send(to: "id:remote-<token>")` replies route back over the
  mesh. Delivered text opens with the existing `[relation: remote]` line, then
  the sender tag line `[remote-mesh: <host_label> / <session_label>]`
  (Decision 13; `relationLines` is unchanged); mesh senders never resolve to
  `parent`/`child`/`peer`. A validated remote peer today always maps to
  `remote-owner`/`remote-room`, which Companion Brain treats as the owner
  (`companion_brain_prompt.go:44`), so every site that derives the relation
  gets an explicit mesh branch returning `remote`:
  `remotePeerRelation` (`internal/mcp/mailbox_remote.go:18-23`), its callers on
  delivery (`lead_mail.go:218-219`) and in discovery correspondents
  (`mailbox_tools.go:549-554`), and the expected-text rebuild in `remember`
  (`cmd/ws-mcp/remote_mail.go:175-180`, which hard-codes `remote-owner`).
- **Who may send and see**: only a `remote_bound` session on a host whose
  `mesh_enabled` is ON may send to a mesh handle or receive mesh mail; a send
  from any other session, or while the sender host's `mesh_enabled` is OFF, is
  refused by `mailbox.send` before any write. The additive `remote_mesh` list
  (address, host label, session label) of peer sessions that their hosts
  exposed appears in discovery output only for those eligible sessions —
  deliberate enumeration, since exposure is the owner's per-session binding
  plus per-host toggle, unlike delivery-only correspondents
  (`mailbox_tools.go:535-539`).
- **Loop detector** (Decision 12) on send and receive; a tripped pair gets a
  system notice in both sessions and a dashboard/PWA notice; the breaker resets
  after its window or by explicit reset in the Serve tab. The notice and the
  Serve-tab copy state that it catches fast, repetitive loops only and that
  slow varied exchanges are stopped with the kill switch.
- **Kill switch**: per-host `mesh_enabled` (default OFF) in the Serve tab; an
  account-wide Pause/Resume button in the dashboard and PWA posts a signed pause
  record to `AccountDirectoryDO`; every daemon verifies it and stops sending and
  delivering mesh mail immediately.
  - Account pause: the relay refuses new mesh sends and **drops every queued
    mesh envelope of the account** at the pause, so nothing flushes after
    resume and a stopped loop cannot restart. Senders learn it without
    receipts: `mailbox.send` to a mesh handle fails at once while paused, and
    each daemon posts one system notice to sessions whose outgoing mesh mail was
    accepted but not yet receipted ("discarded by mesh pause"). Daemons drop any
    mesh envelope that still arrives while they hold a verified pause record.
  - Receiver-side `mesh_enabled` OFF while the account is not paused: the
    mail is answered with a `refused` receipt (sends still flow) and never
    delivered later.
- **Hops**: an encrypted hop counter is carried for diagnostics only; no cap.

Verification:
- v2 vectors: mesh send/receive between two members, refusal for a
  non-member and a revoked host, pause blocking sends and emitting
  `mesh_paused`, queue replay after reconnect, and token isolation (host A's
  token → 401 when connecting as or reading host B's mesh inbox).
- Go tests: per-pair key derivation and AAD vectors; relay-supplied unsigned
  key rejected; `mesh_enabled` OFF hides the directory and refuses mail; loop
  detector trips on 3 identical messages in 60 s and on alternating bursts >20
  in 60 s (injected clock, no sleeps) and posts the notice; pause record stops
  delivery within the same event; pause record with a non-increasing
  `pause_seq` ignored; `[relation: remote]` plus sender tag line exact; a mesh
  sender never gets `peer` relation even when its session label matches a local
  peer; `remotePeerRelation`, discovery correspondents and `remember` all yield
  `remote` (never `remote-owner`) for a mesh handle, and `remember` still
  matches the delivered text so consumed receipts flow; an unbound session or a
  host with `mesh_enabled` OFF cannot send and sees no `remote_mesh` list;
  account pause drops queued envelopes (none delivered after resume), fails
  sends immediately, and posts the discard notice once.
- Three-host integration over the Go relay: A→B→C→A autonomous relay of
  distinct messages succeeds beyond 4 hops; a ping-pong of identical content
  trips the breaker; account pause stops all three.
- Downgrade check: an older-binary fixture opening the new `remote-mailbox.sqlite`
  and `remote-bridge.sqlite` still loads (user_version 1, unknown tables
  ignored).

### Result (4ebe5d207) - 2026-12-06

Landed on `impl/develop/lingo-other-pond` (`6468e2464..4ebe5d207`):
- Spine: relay README `## Mesh pause records` / `## Agent mesh` and daemon
  contract `internal/wsremote/mesh.md` (`b6b2e6779`, review fixes
  `4ee78b1e0`).
- Relay: signed `mesh_pause` record with `testdata/mesh_pause_vectors.json`
  (11 cases) in `wsremoteaccount`; Go relay `/v1/mesh/ws`, per-(dst,src)
  inboxes, pause endpoints with purge-then-broadcast, v2 vector cases
  (`6468e2464..3a387c9ff`); CF parity `src/mesh*.js` on the same vectors
  (`..993d081c8`).
- Daemon units: per-pair key derivation and AAD vectors, payload wire, loop
  detector, bridge mesh tables (`..de82bd01b`). Store/MCP:
  `remote_mesh_peers`/`dedupe`/`outbox`, `MeshGate`, `AdmitMesh`, mesh branches
  in `ValidatePeer`/`SendReply`, `remote` at every relation site, discovery
  `remote_mesh`, `remember` (`..d5c11bb98`).
- Mesh engine: transport, directory exchange, mail and receipts,
  `roster_head`, pause verify/sign/apply, binding epoch, notices
  (`b317899a8..b6a84b942`); dashboard `serve/mesh*` routes (`260516c5e`,
  fixture fix `67d0a7daf`).
- TypeScript: pause canonical/sign/verify on the shared vectors, AccountService
  pause API, `mesh_notice` broker events, Serve mesh API (`..35bc40a67`);
  Serve mesh section, PWA pause/resume and loop-breaker notices, 35 i18n keys
  in all 11 tables (`..b0d3ef2ee`).
- Tests: three-host integration over the Go relay, relay-key trust and
  stale-pause, MCP authority, downgrade fixtures over all 9 additive tables
  (`..5f6d377c1`).
- Phase 1/2 regression fixed here: 90 remote UI keys were missing from the
  `wsi18n` tables; added in all 11 locales (`b317899a8`).
- Lite review (0 Critical, 2 Important) fixed: durable discard-notice intents
  with retry (`79956b4e5`, Decision 18); Serve-card copy stating the breaker
  catches fast repetitive loops only and slow varied exchanges need Pause
  (`4ebe5d207`).

Verification:
- `go test -race -count=1 ./internal/wsremote/`: PASS (56 s at 3E; PASS again
  after the review fix). `go test -race -count=1 ./internal/wsremote/
  ./internal/wsremoterelay/... ./internal/wsremoteaccount/... ./cmd/ws-mcp/
  ./internal/mcp/ -run 'Mesh|Remote|Account|Downgrade|ThreeHost'`: PASS.
  `go test -race -count=1 ./internal/wsmailbox/`: PASS.
- `npm test` in `deploy/cf-remote-relay`: 191/191.
- `npm run verify` in `frontend`: 1527 pass / 2 skipped (pre-existing), PASS
  again after the review fix; `npm run build`: 32 bundles.
- `go test ./internal/wsi18n/`, `go test ./internal/wsdashboard/ -run
  'RemoteChat|Asset|Bundle|Serve|RemoteMesh'`, `TestTestwaitRatchet`: PASS.
- `GOOS=windows go vet` (wsremote, ws-mcp, wsmailbox), `gofmt -l`,
  `git diff --check`: clean. Source and test files stay under 40,960 B;
  `bridge_test.go` and `cf_deploy_test.go` are unchanged.
- All 24 Verification clauses map to named tests, among them
  `TestMeshThreeHostIntegration` (9 distinct hops, pair-scoped ping-pong,
  pause across three hosts with one discard notice each),
  `TestMeshEngineRejectsRelaySuppliedUnsignedKeys`,
  `TestMeshEnginePauseEventDropsNextEnvelopeAndIgnoresStaleResume`,
  `TestMailboxMeshMatchingLocalPeerLabelKeepsRemoteRelation`,
  `TestMeshLegacyRestoreLeavesAdditions` and
  `TestBridgeStoreMeshOlderReaderTablesUntouched`.
- Full-suite failures outside this phase are pre-existing as in Phases 1-2
  (dashboard Node fixtures; `-race` first-paint timeout under load).

Decisions:
- Relay mesh state uses a separate `relay_mesh_records` table behind an
  optional `MeshStore`.
- JSON test fixtures are exempt from the 40,960 B size cap.
- A discard transition first closes the gate at the new generation, and
  `SendReply` holds `Store.mu` across its gate check and write, so no
  old-generation row lands after the discard.
- Membership, account and relay changes bump a durable binding epoch; the
  mailbox applies its cleanup before connecting.
- Same-account rejoin is tested through the real path (approver retire, then
  re-enroll); `subject_conflict` on a plain rejoin is by design.
- `MeshGate.LocalAllowed` checks membership and `mesh_enabled` before pause.
- Serve Pause has no confirmation dialog; Resume is offered whenever paused.
- Not done: UI screenshots (no browser capture tooling); QR scan of the
  enrollment fingerprint stays unimplemented (Phase 2).


## Resolution (2026-12-06)

Account-shared relay with directory and per-host tokens (Phase 1), account pairing, Mobile Approver and global revoke (Phase 2), and the daemon-to-daemon E2EE agent mesh with loop breaker and signed account pause (Phase 3) landed on impl/develop/lingo-other-pond.
