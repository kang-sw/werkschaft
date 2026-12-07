---
title: 원격 PWA 이미지 뷰 · 파일 업로드 · ws:attach 자동 경로 치환 · 승인 기반 에이전트 간 파일 전송
related:
  261207-feat-remote-daemon-group-room-fanout-and-owner-sync: optional synergy for attachments in daemon-driven group rooms
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 34114b4a19255f69
sage-review-design-reviewed: 34114b4a19255f69
completed: 2026-12-08
---

# Remote PWA Image Viewer, File Upload, `<ws:attach>` Path Rewriting, and Owner-Approved Agent File Transfers

## Background

Remote Chat and `mailbox.send` are currently text-only across the remote boundary: PWA renders plain text/Markdown with no image viewer or file upload composer, `mailbox.send` passes `Content` verbatim without attachment extraction or path rewriting, and there is no way for agents on separate PCs to exchange files or screenshots safely. Meanwhile, the deployed Cloudflare v2 relay enforces a 96 KiB WS frame cap, a 64 KiB decoded ciphertext cap (49,112 bytes effective plaintext under existing client base64url caps), a 20-token burst / 1 msg/sec refill bucket shared with chat traffic, and a 1,000-envelope offline queue (`cf-remote-relay/src/worker.js:9,392,417-419`; `remote-chat/crypto.ts:6,126`). Chunking a 10 MiB file over WS would require 214+ messages (~3.2 minutes), starve chat messages, and evict offline history.

This ticket introduces a unified, zero-knowledge attachment protocol separating the **Control Plane** (existing E2EE message envelopes carrying opaque attachment descriptors) from the **Data Plane** (Cloudflare R2 encrypted blobs), adds `<ws:attach>` mailbox tag parsing and receiver-side local path rewriting into isolated session inbox staging, adds PWA image viewing and file upload, and enforces explicit owner approval for every remote agent-to-agent file transfer.

## Decisions

1. **Cloudflare R2 Zero-Knowledge Encrypted Blob Backend (Confirmed Policy `(2543)=a`):**
   - Extend `agents-plugin-tool/deploy/cf-remote-relay/` with an optional Cloudflare R2 bucket binding and authenticated blob endpoints (`PUT /v1/blobs/:blob_id`, `GET /v1/blobs/:blob_id`) with automatic lifecycle expiry (7 days) and per-object size caps (25 MiB plaintext per file, with the ciphertext object cap derived per Decision 7; align per-message count cap of 8 attachments with existing local dashboard limits in `wsdashboard/inbox_routes.go:69`).
   - Senders encrypt every blob client-side / daemon-side with a fresh random 256-bit CEK and chunked XChaCha20-Poly1305 authenticated encryption (Decision 7) before upload, compute plaintext `sha256`, and place the descriptor `{attach_id, blob_id, cek, nonce, sha256, mime, name, size, kind, thumb_b64?}` strictly inside the existing E2EE message envelope. The relay never sees plaintext bytes, filenames, MIME types, or hashes.
   - Rejected: Chunking binary payloads over the existing WS message channel (`(2543)=b`), which hits 1 msg/sec rate limits and starves chat/replay queues.

2. **Sender `<ws:attach>` Path Containment Boundary (Confirmed Policy `(2544)=a`):**
   - Agents include attachments in `mailbox.send` bodies using self-closing `<ws:attach path="..." name="..."/>` syntax.
   - On any outbound remote transfer (daemon→PWA or daemon→remote daemon), the sender daemon resolves symlinks and validates regular-file identity (reusing `wsdashboard/image_route.go:333` and `wsdashboard/fs_outside.go:108,229,501` sensitive-path denylist blocking `.ssh`, credentials, etc.) and **restricts allowed paths by default to the sending session's worktree plus its session inbox, artifacts, and tracked mockups directories**. Any path escaping those roots or hitting sensitive paths is rejected with a clear structured error to the sending agent.
   - Same-PC local mailbox delivery preserves `<ws:attach>` cleanly without unnecessary remote upload.
   - Rejected: Allowing arbitrary filesystem absolute paths outside the session worktree with only a denylist (`(2544)=b`).

3. **Asymmetric Approval Policy & Atomic Hold for Remote Agent-to-Agent Transfers (Confirmed Policy `(2545)=a`):**
   - **Owner (PWA) → Agent upload:** No extra approval prompt (owner is the sender).
   - **Agent → Owner (PWA) attachment:** Path-containment + sensitive-file guards apply; no extra approval prompt (owner is the viewer and PWA fetches/decrypts on demand).
   - **Remote Agent A → Remote Agent B (`<ws:attach>` over mesh or daemon group room):** **Always requires explicit owner approval.**
   - **TOCTOU-Safe Snapshot-Before-Approve:** Before requesting owner approval, the sender daemon snapshots the exact file bytes into an immutable staging copy and computes `sha256`, `size`, sniffed `mime`, and optional small image thumbnail. Approval is cryptographically/durably bound to `{transfer_id, sha256 (per attachment), recipients[{target_host_id, target_session_id}]}` (one recipient for a direct send; the full remote recipient set for a group room, Decision 8) so post-request file mutation cannot alter the transferred payload.
   - **Atomic Hold (`(2545)=a`):** While approval is pending (durable state `pending_approval`, default 24h expiry), the sender daemon holds the **entire message (text + `<ws:attach>`)** atomically. On owner approval, the frozen snapshot is encrypted, uploaded to R2, and delivered with the text as one coherent message; on denial or expiry, the snapshot is purged and the sending agent receives a clear rejection notice.
   - Rejected: Delivering the text immediately while masking `<ws:attach>` and sending a follow-up message later (`(2545)=b`).

4. **Receiver-Side Isolated Staging & Automatic Path Rewriting (Technical):**
   - Receiving daemons download the encrypted blob, decrypt with `cek`/`nonce`, verify exact plaintext `sha256` (fail-closed on mismatch), and atomically write the file exclusively into the receiving session's isolated inbox attachment directory (`wsinbox` `AttachmentsDir()`: `<sessionInbox>/attachments/<16-hex>-<idx>.<ext>`). Sender-supplied destination paths are never accepted.
   - The receiving daemon rewrites each `<ws:attach .../>` tag in the delivered mailbox body to point to the receiver's local staged path (`<ws:attach path="<local-staged-path>" name="..." mime="..." size="..."/>`) so the receiving agent can immediately inspect the file with standard local file-reading tools.

5. **Compatibility Tier: T0 (Transparent, Patch-Safe):**
   - **Cloudflare v2 Relay (`cf-remote-relay/`):** Adds new `/v1/blobs/*` HTTP routes and optional `BLOBS_R2` binding (feature-detected via `/v1/health` capability flag). Existing `/v1/hosts/*`, `/v1/account/*`, and `/v1/mesh/ws` routes are unchanged; older daemons and PWAs continue operating identically.
   - **Daemon & PWA wire:** Attachment descriptors travel as optional additive `attachments?: AttachmentDescriptor[]` on existing host↔device E2EE `reply` / `message` envelopes, and transfer approval uses new additive host↔device envelope types (`transfer_approval_request`, `transfer_approval_decision`, `transfer_approval_status`). Old PWAs tolerate extra fields on recognized envelopes but reject unknown envelope types before emit, cursor persistence, and ACK (`agents-plugin-tool/frontend/src/remote-chat/adapters.ts` `hostTypes` / `hostEnvelope` and the relay `envelope` receive path), so the socket fails and the envelope replays on reconnect; old daemons ignore unknown mesh kinds but reject unknown fields on recognized mail payloads (`agents-plugin-tool/internal/wsremote/mesh_wire.go` `DecodeMeshPayload` `DisallowUnknownFields`), and ack unknown device→host envelope types while decoding `message` non-strictly (`agents-plugin-tool/internal/wsremote/bridge.go` `admitRemote`). Decision 6 fixes the carriage so none of these paths breaks.
   - **SQLite & IndexedDB:** Pending approval records and blob metadata use isolated additive SQLite tables in `remote-mailbox.sqlite` / `remote-bridge.sqlite`; PWA IndexedDB remains schema version `1` with no new object store; attachment descriptors (including `cek`) persist only as optional `attachments` fields on the existing stored message records so history survives reload (auto-confirmed technical `(2560)`), and decrypted bytes and previews live only in a bounded in-memory object-URL LRU (auto-confirmed technical `(2554)`: over persisted thumbnail rows or Cache API - `storage.ts` has no namespaced-row mechanism, and keeping decrypted bytes out of persistent browser storage preserves the zero-knowledge posture at rest). A descriptor whose blob has expired (relay `GET` returns not-found after the 7-day lifecycle) renders an "attachment expired" card state.

6. **Capability-Gated Attachment Carriage (Technical, auto-confirmed `(2550)`):**
   - **Host→device:** `reply` envelopes carry additive `attachments`; the daemon replaces each `<ws:attach .../>` tag in the outbound text with a plain `[attachment: <sanitized name>]` placeholder so an old PWA still renders readable text. `transfer_approval_*` envelopes go only to account-certified owner slots that advertised the `attachments` feature through the per-slot `device_capabilities` envelope (shared mechanism `(2546)` in `261207-feat-remote-daemon-group-room-fanout-and-owner-sync`, stored in the shared additive `remote_device_capabilities(slot_id PRIMARY KEY, features_json, updated_at)` table in `remote-bridge.sqlite` (`(2565)`); whichever ticket lands first introduces it, the other adds its feature string). When no eligible owner slot advertises `attachments`, the transfer fails immediately with a structured error to the sending agent instead of holding for 24h.
   - **Device→host:** hosts advertise `attachments: true` in additive directory/host metadata; the PWA enables upload only for hosts that advertise it, because an old daemon decodes `message` non-strictly and would silently drop the files while delivering the text. PWA-composed text carries no `<ws:attach>` tags, so the receiving daemon appends one `<ws:attach path="<local-staged-path>" name="..." mime="..." size="..."/>` line per staged descriptor (matched by `attach_id`) to the delivered body (auto-confirmed technical `(2561)`).
   - **Host→host (mesh):** attachments never ride the existing strict `mail` kind. They travel in a new additive mesh kind (`attach_mail`: the `mail` fields plus descriptors), sent only to peer hosts that advertised attachment support through the additive mesh kind `host_capabilities` (shared contract `(2557)`, defined in `261207-feat-remote-daemon-group-room-fanout-and-owner-sync` Decision 13: sent before every `directory_snapshot`, a snapshot without it clears the peer's features, persisted in `mesh_peer_capabilities` (`(2565)`); whichever ticket lands first introduces it). Old daemons ignore both unknown kinds. A target host without the capability makes the sender fail the send with a structured error before any snapshot or approval request.
   - Over: adding `attachments` to the `mail` payload - every old peer would reject the whole mail; and sending approval envelopes to all slots - an old PWA would wedge on the unknown type.

7. **Plaintext Caps with Derived Ciphertext Cap (Technical, auto-confirmed `(2551)`):**
   - User- and agent-facing limits are plaintext: at most 8 attachments per message and 25 MiB (26,214,400 B) per file, enforced by senders (PWA composer, daemon `<ws:attach>` validator) before encryption. Blobs are sealed as fixed-size chunked XChaCha20-Poly1305 (per-chunk nonce derived from the base nonce and chunk index, final-chunk flag bound as associated data), which keeps the Phase 1 streaming crypto bounded. The worker's `max_blob_bytes` equals the plaintext cap plus that framing's exact overhead, defined once per implementation from shared constants, advertised on `/v1/health`, and enforced on `PUT`.
   - Over: a bare 25 MiB ciphertext cap - senders could not predict which plaintext files fit, and single-shot AEAD over 25 MiB defeats bounded buffering.

8. **Group-Room Approval Scope: One Approval per Held Message, All-or-Nothing (Announced, auto-confirmed `(2552)`):**
   - A daemon-group-room send whose `<ws:attach>` reaches one or more remote-host members produces exactly one `transfer_approval_request` listing every remote recipient (host and session labels) captured at request time. Approval releases the whole room event (text and attachments) to every room recipient, including same-host members and the owner carbon copy; denial or expiry releases it to none and notifies the sender. A manifest change after the request does not widen the bound recipient set.
   - Citation: confirmed policy `(2545)=a` holds the entire message atomically and delivers it as one coherent message; per-recipient partial approval would split that message.

9. **Group-Room Path Lands with the Later Ticket (Technical, auto-confirmed `(2553)`):**
   - Phase 2 covers daemon-group-room recipients only if `261207-feat-remote-daemon-group-room-fanout-and-owner-sync` Phase 1 already has a `### Result` when Phase 2 is implemented; otherwise Phase 2 delivers the direct-mesh and PWA paths and records group-room attachment integration as a deferred follow-up in its Result. That ticket always ships a guard that rejects a daemon-room send carrying `<ws:attach>` toward a remote member (`(2563)`); the group-room path here (or its follow-up) replaces that guard with Decision 10 carriage.
   - Over: a `blocked-by:` between the tickets - each is independently useful (`related:` declares optional synergy only).

10. **Group-Room Attachment Carriage and Release Gating (Technical, auto-confirmed `(2564)`; applies only when Decision 9 brings the group-room path into Phase 2):**
   - Descriptors ride an optional `attachments` field on the group-room ticket's `room_event` (mesh) and `room_sync_event` (owner copy). `room_event` with attachments goes only to member hosts advertising `attachments` in `host_capabilities`; if any remote recipient host lacks it, the send fails with a structured error before snapshot or approval. Owner slots without the `attachments` feature receive the `room_sync_event` with Decision 6 placeholder text and no descriptors. Receivers stage and rewrite exactly as for `attach_mail`, keeping room provenance and `origin_event_id` dedup.
   - When approval releases a held room event, the origin re-evaluates `paused`, the room-wide hop rule, the loop breaker, and peer capabilities at release time as for a fresh send. A gated release still delivers to same-host members and the owner copy with `forwarding_stopped` / `stop_reason`, matching that ticket's Decision 5. The transfer still ends `delivered` because gated forwarding is normal room behavior, not a transfer failure. Blobs are uploaded whenever any recipient or owner slot receives descriptors, and the snapshot is purged after release. The sending agent's outcome notice lists the approved remote recipients that were skipped and the `stop_reason`.
   - Over: sending room attachments as `attach_mail` - it would deliver room messages as direct mail, without room provenance, dedup, or hop accounting.

11. **`mailbox.send` Result During an Approval Hold (Technical, auto-confirmed `(2562)`):**
   - A send that enters `pending_approval` returns success immediately with additive optional result fields `transfer_id` and `transfer_status: "pending_approval"`; existing result fields keep their meaning (`ai-docs/manuals/ws-mcp.md` schema compatibility). The final approved/denied/expired outcome reaches the sending agent as a mailbox notice carrying the same `transfer_id`.
   - Over: blocking the call until decided - the hold can last 24h; and returning an error - the message is accepted, not refused.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

- **Applicable manuals:**
  - `ai-docs/manuals/release-compatibility.md` (T0 compatibility across mixed relay/daemon/PWA versions)
  - `ai-docs/manuals/performance.md` (memory-first metadata, streaming/bounded buffers for blob crypto, LRU cache eviction + `URL.revokeObjectURL` cleanup in PWA, zero per-event file I/O on chat hot paths)
  - `ai-docs/manuals/testing.md` (event-driven synchronization; zero new `time.Sleep` / `time.After` in Go tests)
  - `ai-docs/manuals/ws-mcp.md` (MCP `mailbox.send` schema/behavior compatibility)
  - `ai-docs/manuals/frontend-typescript.md` (TypeScript authoring under `agents-plugin-tool/frontend/src/remote-chat/`; never commit generated bundles)
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-neutral strings and documentation)
- **Security invariants:**
  - Zero-knowledge relay: never send plaintext filenames, MIME types, hashes, or CEKs in HTTP headers or unencrypted metadata to R2/worker.
  - Strict fail-closed verification: verify authenticated decryption AND exact `sha256` before staging or rendering; serve/render images safely without arbitrary HTML/SVG script execution (`PNG`/`JPEG`/`GIF`/`WebP` inline preview; treat `.svg`/other files as download-only cards in PWA).
  - Never allow sender-controlled destination paths on receiver daemons; sanitize filenames for display only.
- **Hygiene:** Every newly authored or modified source/test file must remain LF-only and strictly `< 40,960 B` (UTF-8 bytes); populate all 11 locales in `frontend/src/remote-chat/ui-strings.ts`.

## Prior Art

- Local dashboard attachment validation, caps (8 attachments, 10 MiB), and session inbox staging: `internal/wsdashboard/inbox_routes.go:69-181`, `internal/wsinbox/inbox.go:142,270`, `internal/wsdashboard/attachment_route.go:10-61`.
- Symlink/regular-file identity check and sensitive-path denylist: `internal/wsdashboard/image_route.go:333`, `internal/wsdashboard/fs_outside.go:108,229,501`.
- Opaque committed `blob_id` reference precedent: `internal/wsdashboard/ext_chat_send.go:27,99-124`.
- Relay worker auth and Wrangler config: `deploy/cf-remote-relay/wrangler.toml`, `src/worker.js`, `src/mesh-directory.js`.
- Existing PWA message renderer, composer, and IndexedDB v1 storage: `frontend/src/remote-chat/ui-chat.ts`, `ui-dom.ts`, `ui-shell.ts`, `storage.ts`, `crypto.ts`.

## Prior Decisions

- e2292b50a (2026-12-07, commit): "Committed to todo/ prior to spawning ticket-handler for fact population, Sage design/completeness review, and ready/ promotion." — bearing: supports
- bf342df7a (2026-12-06, commit): "Unknown payload kinds return MeshIgnore; recognized kinds reject invalid metadata, missing/null members, duplicates, unknown members, malformed Unicode, invalid receipts, and noninteger hops." — bearing: constrains
- 261206-feat-account-shared-relay-mobile-approver-and-agent-mesh (2026-12-06, Decisions): "PWA account state uses a separate IndexedDB database" — bearing: constrains
- 4b9562f67 (2026-12-05, commit): "Implements Art Lead Remote PWA reconnect quickfix approved by owner (2425)=a." — bearing: constrains
- 754c89c7b (2026-12-05, commit): "Use the approved tablet/mobile mockup fixture and new PWA pairing label, URL, cache and expanded directory contracts without removing existing behavioral coverage." — bearing: constrains
- 16244a013 (2026-11-17, commit): "LAN viewers get only images inside the session root." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/deploy/cf-remote-relay/, internal/wsremote/, internal/mcp/, frontend/src/remote-chat/ |
| scope.surface | cross-module | Relay HTTP routes, daemon mailbox delivery, E2EE wire and PWA UI |
| scope.new_public_symbol | yes | AttachmentDescriptor and new /v1/blobs/:blob_id HTTP endpoints |
| scope.new_type_contract | yes | attachments descriptors, transfer approval envelope types and remote_file_transfers schema |
| scope.test_surface | existing | agents-plugin-tool/deploy/cf-remote-relay/test/protocol.test.js, internal/wsremote/mesh_wire_test.go, frontend/src/remote-chat/adapters.test.ts |
| complexity.reuse_points | confirmed | Read openAttachment, outsideDenied, grantOutside, AttachmentsDir, PWA crypto/adapters and ext_chat_send.go |
| complexity.side_effect_risk | high | Persistent snapshots, blob uploads, approval state and mailbox hold/release cross machines |
| risk.correctness | high | Snapshot identity, approval idempotency, hash verification and atomic message delivery |
| risk.fit | high | Existing strict mesh decoding and PWA type allowlist constrain additive compatibility |
| risk.test | high | Multi-device approval, cross-host crypto, filesystem races and browser lifecycle require integration coverage |
| risk.security_or_contract | high | Local file exfiltration boundary, CEK secrecy, account-scoped blob auth and mixed-version wire behavior |

## Phases

### Phase 1: Zero-Knowledge R2 Blob Endpoint (`cf-remote-relay`) & Daemon Blob Client + `<ws:attach>` Staging/Rewriting

Build the encrypted blob data plane and daemon-side `<ws:attach>` parsing, containment, and path-rewriting pipeline:

1. **Cloudflare Relay R2 Blob API (`agents-plugin-tool/deploy/cf-remote-relay/`):**
   - Add optional `BLOBS_R2` R2 binding in `wrangler.toml` (plus deployment/lifecycle documentation for 7-day expiry) and advertise `blobs: true` + `max_blob_bytes` on `/v1/health` when configured.
   - Implement authenticated `PUT /v1/blobs/:blob_id` (upload opaque ciphertext bytes, enforcing size cap, account/host/device bearer auth, and dedicated blob rate limit independent of chat WS token bucket) and `GET /v1/blobs/:blob_id` (authenticated download with `Cache-Control: private, no-store` and `X-Content-Type-Options: nosniff`, scoped to the owning account).
   - Add worker unit tests covering auth isolation across accounts, size limits, missing R2 binding graceful 501/capability-off behavior, and round-trip binary fidelity.
2. **Daemon Zero-Knowledge Blob Client (`internal/wsremote/`):**
   - Implement streaming/bounded CEK encryption (random 256-bit key + base nonce, chunked XChaCha20-Poly1305 framing per Decision 7, shared with the PWA implementation via identical constants and cross-implementation test vectors) + SHA-256 verification + authenticated R2 upload/download client with retry/timeout guards.
   - Advertise `attachments: true` in additive directory/host metadata and in the additive mesh kind `host_capabilities`; record peer capabilities from inbound `host_capabilities` (Decision 6; introduce the kind, its snapshot pairing, and `mesh_peer_capabilities` unless the group-room ticket already did).
   - Handle device→host `device_capabilities` in `admitRemote` per slot (introduce the shared mechanism if `261207-feat-remote-daemon-group-room-fanout-and-owner-sync` has not; otherwise add the `attachments` feature only).
3. **`<ws:attach>` Parser, Path-Containment Validator, and Receiver Rewriter (`internal/mcp/mailbox*`, `internal/wsremote/`):**
   - Parse self-closing `<ws:attach path="..." name="..."/>` tags cleanly (ignoring tags inside fenced/inline code spans).
   - On outbound remote delivery (daemon→PWA), enforce the `(2544)=a` boundary (session worktree + session inbox/artifacts/mockups + symlink/regular-file check + `fs_outside.go` sensitive-path denylist + Decision 7 plaintext count/size caps), snapshot bytes, generate compact WebP/JPEG thumbnail for supported raster images if needed, encrypt & upload blob, attach opaque descriptors to the outbound `reply` envelope, and replace each tag in the text with the `[attachment: <sanitized name>]` placeholder (Decision 6).
   - On inbound remote delivery (PWA→daemon `message` with `attachments`, or approved remote agent→daemon `attach_mail` mesh kind), download/decrypt/verify `sha256`, atomically write into `<sessionInbox>/attachments/<16-hex>-<idx>.<ext>`, rewrite `<ws:attach .../>` tags in the delivered mailbox body to the receiver-local staged path, and append a tag for each descriptor without a matching tag (PWA uploads, `(2561)`).
4. **Verification:**
   - Worker tests (`npm test` in `deploy/cf-remote-relay/` or equivalent), Go unit/race tests (`go test -race ./internal/wsremote/... ./internal/mcp/... ./internal/wsdashboard/...`) covering path-escape/symlink/`.ssh` rejection, SHA-256 tamper rejection, atomic staging, `<ws:attach>` rewriting (including code-span preservation), outbound placeholder text, appended tags for PWA uploads matched by `attach_id`, plaintext cap enforcement and worker `max_blob_bytes` = plaintext cap + framing overhead, chunked-AEAD truncation/reorder rejection, Go/TS test-vector parity, old-daemon decoding of a mesh `mail` unaffected and `attach_mail` / `host_capabilities` ignored, and `GOOS=windows go vet`.

### Result (1f7ed5cc4) - 2026-12-08

- **What landed.**
  - **Contract spine** `internal/wsremote/attachments.md` (c9c20aee7). Amended in 62c561685 for the staged-file naming.
  - **Relay blobs (200f708e0)** in `deploy/cf-remote-relay/`:
    - `src/blobs.js` adds `PUT`/`GET /v1/blobs/:blob_id`, with `blob_id` matching `^[0-9a-f]{32}$`. Bytes stream straight to and from R2 and never pass through DO `serial()`. Device bearer auth goes through the internal `/__internal/blob-auth` DO request.
    - The rate-limit buckets `blob-put/` (32 burst, 0.5/s) and `blob-get/` (120 burst, 2/s) are independent of the chat token bucket.
    - `max_blob_bytes` = 26,220,800, which is the 25 MiB plaintext cap plus 16 B per 64 KiB chunk.
    - GET responses carry `Cache-Control: private, no-store` and `nosniff`. Objects older than 7 days get a lazy 404.
    - `/v1/health` reports `blobs` and `max_blob_bytes`. Without a binding the relay returns 501 `blobs_unavailable`.
    - The `BLOBS_R2` binding is commented out in `wrangler.toml`, and the README documents the bucket and lifecycle setup.
  - **Crypto and client (38db010b8).**
    - `internal/wsblob` provides the chunked XChaCha20-Poly1305 framing from Decision 7, with per-chunk nonce XOR and a final-chunk AAD flag, plus a streaming `Seal`/`Open` and a bounded-retry relay `Client`.
    - `frontend/src/remote-chat/blob-crypto.ts` mirrors it. Both implementations pass the shared vectors in `internal/wsblob/testdata/vectors.json`.
  - **Parsing and staging (793941af2).**
    - `internal/wsattach` provides the `<ws:attach>` parser and rewriter (code-span and fence aware), descriptor validation, and containment through `Resolve`. Containment uses EvalSymlinks, rejects `.git`, applies the sensitive denylist, and checks Lstat, regular-file status and SameFile. It also covers snapshots, MIME sniffing, JPEG thumbnails and atomic `Stage`.
    - `internal/wssensitive` is now the single source of the sensitive-path denylist; `wsdashboard/fs_outside.go` aliases it.
    - `internal/wsinbox/staged_attachments.go` defines the `-r` staged names and a 7-day `SweepStagedAttachments`.
  - **Outbound (84a1d7eaa).**
    - The relay health probe drives the directory `attachments` flag and its deltas, plus the mesh `host_capabilities` feature `attachments`.
    - Certified attachment owner slots are exposed through `Bridge.AttachOwnerSlots`.
    - The strict mesh `attach_mail` kind and the optional `attachments` on `room_event`, `reply`, `message` and `room_sync_event` envelopes.
    - The MCP send seam passes the containment roots and returns the additive `transfer_id`/`transfer_status` result fields.
    - Owner replies run snapshot → seal → upload outside locks → re-validate → one outbox row with descriptors and placeholders. The local drawer gets placeholders only.
  - **Inbound (1f7ed5cc4).**
    - A durable `remote_attach_jobs` queue, mirrored in memory, takes device `message`s and mesh `attach_mail`s that carry attachments. Each is deduplicated and persisted before it is acknowledged.
    - One sequential worker owned by the bridge downloads, checks length, opens, verifies SHA-256, re-sniffs, stages and rewrites or appends receiver tags. It then delivers through `AdmitInbound` or `AdmitMesh`, and dispatches receipts and room echoes on the actor.
    - Failures become rejected, expired, or unavailable-after-24h notices.
- **Verification.** Leaf runs, full output read:
  - `npm test` in `deploy/cf-remote-relay`: 205/205.
  - TS blob-crypto vectors: 9/9.
  - `go build ./...`: PASS.
  - `GOOS=windows go vet ./...`: PASS.
  - `go test -race ./internal/wsremote/... -count=1`: PASS (67.4 s).
  - Filtered race tests for `cmd/ws-mcp` and `internal/mcp` (`^Test(Remote|Mailbox|MailRelation|LeadMailbox|CompanionRemote)`): PASS.
  - `go test -race ./internal/wsattach/... ./internal/wsinbox/... ./internal/wsblob/...`: PASS.
  - `go test -race ./internal/wsdashboard/ -run Remote`: PASS.
  - `go test ./internal/wstestutil/... -short`: PASS.
  - `gofmt`: clean. `git diff --check`: clean. Every authored file is LF-only and under 40,960 B.
  - Known unrelated baseline failures in the unfiltered `wsdashboard` suite: `TestSelectionComposerPopupImagesAndOwnership` (missing capsule init, reproduces on the original code) and a port race in `TestFSMockLANAuthAndExistingCapRoutesUnchanged`.
- **Decisions.**
  - Staged files are named `<16 hex>-r<idx>.<ext>`, not `<16 hex>-<idx>.<ext>`, so the dashboard's 24-hour unreferenced-image sweep cannot delete them. They get their own 7-day sweep.
  - The containment roots are the worktree, the session inbox, and the Review, Report and Prompt artifact directories. Whiteboard mockups are SQLite blobs with no filesystem directory, so there is no mockup root.
  - WebP thumbnails are omitted because `x/image` is not a dependency. JPEG, PNG and GIF sources get JPEG thumbnails.
  - The generated `internal/mcp/tools_generated.go` was regenerated with the generator and is exempt from the size cap for authored files.
  - Final rewritten text is persisted before admission, because `AdmitInbound` rejects changed content on a prepared request.
  - Room-event staging and group-room carriage are deferred to Phase 2, following Decisions 8–10.
- **Deployment (not run here; for the owner or lead):**
  - `npx wrangler r2 bucket create ws-remote-blobs`
  - `npx wrangler r2 bucket lifecycle add ws-remote-blobs attachments-seven-days --expire-days 7`
  - Uncomment the `[[r2_buckets]] binding = "BLOBS_R2"` block in `deploy/cf-remote-relay/wrangler.toml`.
  - `npx wrangler deploy`

### Phase 2: Owner-Approval-Gated Agent File Transfers & PWA Image Viewer / File Upload UI

Wire the Snapshot-Before-Approve state machine for remote agent-to-agent transfers and build the PWA image viewer, file uploader, and approval UX:

1. **Daemon Snapshot-Before-Approve State Machine (`internal/wsremote/`):**
   - Add isolated additive SQLite table (`remote_file_transfers`) storing `transfer_id`, `sender_host`, `sender_session`, `recipients_json` (`[{target_host, target_session}]`, Decision 8), `conv_id`, `message_text`, frozen attachment snapshot paths, `sha256`, `size`, `mime`, `name`, `status (pending_approval|approved|denied|expired|delivered|failed)`, `created_at`, `expires_at`.
   - When a lead calls `mailbox.send` with `<ws:attach>` targeting a remote agent (direct mesh or daemon group room): validate paths, snapshot immutable bytes immediately, hold the entire message atomically (`(2545)=a`), push `transfer_approval_request` (including sender/target labels, filename, size, MIME, short hash, and optional image preview thumbnail) to every account-certified owner slot advertising `attachments` (plus Web Push / `call_user` attention nudge); fail immediately with a structured error when the target host lacks `host_capabilities` attachment support or no owner slot can receive the request (Decision 6). Return the Decision 11 pending result to the caller. For a daemon group room, follow Decisions 8-10 (and remove the group-room ticket's `<ws:attach>` guard).
   - Process authenticated owner `transfer_approval_decision` (`approve` / `deny`) bound to `{transfer_id, sha256 list, recipients}`; on approve, encrypt frozen snapshot, upload to R2, transmit as `attach_mail` over mesh to each target daemon (which stages & rewrites `<ws:attach>`), mark `delivered`, and broadcast `transfer_approval_status` to all eligible owner slots; on deny/expiry, purge snapshot and notify sending agent.
2. **PWA Image Viewer, File Upload, and Approval Cards (`agents-plugin-tool/frontend/src/remote-chat/`):**
   - **Image Viewer & File Cards (`ui-chat.ts`, `ui-dom.ts`, `ui-modals.ts`, `ui-styles.ts`, `storage.ts`):** Persist descriptors as optional `attachments` on stored message records (`(2560)`), render an expired-card state when the blob is gone, and render inline raster image cards (`PNG`/`JPEG`/`GIF`/`WebP` only — never execute SVG inline) with on-demand E2EE blob download + SHA-256 check, click-to-open Lightbox zoom/download, bounded LRU cache + `URL.revokeObjectURL` lifecycle cleanup, and download cards for non-image files.
   - **Composer File/Image Upload (`ui-chat.ts`, `ui-shell.ts`, `broker.ts`, `adapters.ts`):** Add attach button, clipboard image paste, and file drag-and-drop (strictly distinguished from session-rail drag payloads), client-side random-CEK encryption + R2 upload, attachment draft chips with remove button, and count/size validation (8 attachments, 25 MiB cap).
   - **Approval Card UX:** Render interactive owner approval cards (`[승인]` / `[거부]`) with sender/target PC badges, file metadata, thumbnail preview, and SHA-256 fingerprint; sync resolved state across all paired owner devices.
   - **Capability Wiring (`adapters.ts`, `broker.ts`):** send `device_capabilities` with the `attachments` feature on every relay connect, accept `transfer_approval_request` / `transfer_approval_status` in `hostTypes` / `hostEnvelope`, and enable the composer upload controls only for hosts advertising `attachments: true` (Decision 6).
   - Add all new UI strings across all 11 locales in `ui-strings.ts`; keep IndexedDB at version `1`.
3. **Verification:**
   - Go race tests (`go test -race ./internal/wsremote/...`) covering TOCTOU mutation immunity (modifying source file after snapshot does not change delivered bytes), cross-device approve/deny idempotency, expiry cleanup, atomic hold/release, approval requests never sent to slots without the `attachments` feature, immediate structured failure for incapable target hosts or no eligible owner slot, group-room single approval bound to the recipient set captured at request time plus `room_event` / `room_sync_event` attachment carriage and release-time pause/hop re-evaluation, including a gated release ending `delivered` with skipped recipients listed in the sender's notice (when Decision 9 applies), `mailbox.send` pending result carrying `transfer_id` and the final outcome notice, and `GOOS=windows go vet`.
   - Frontend tests (`npm test`, `npm run typecheck`, `npm run build -- --target=site`) covering image/file rendering, SVG non-execution safety, lightbox open/close + Object URL revocation, paste/drop/picker upload, upload disabled for hosts without `attachments`, `device_capabilities` sent on each connect, descriptors surviving reload with expired-blob card state, approval card approve/deny sync, 11/11 locale completeness, LF-only, and `< 40,960 B` per file.

### Result (31fa3de27) - 2026-12-08

- **What landed.**
  - **Direct mesh approval transfers (03d53ca23).** The `internal/wsremote/transfer_{store,wire,request,release,worker,notices}.go` files add:
    - the additive `remote_file_transfers` table, with snapshots under `<store dir>/transfers/<id>/`;
    - strict `transfer_approval_request`, `transfer_approval_decision` and `transfer_approval_status` envelopes, queued through `remote_room_sync_outbox` only to attachment owner slots, with Web Push to offline slots.
  - **Direct send behaviour.**
    - A direct `mailbox.send` with `<ws:attach>` to a mesh handle snapshots the files before approval. It returns success at once with `transfer_id` and `transfer_status: "pending_approval"`.
    - It fails immediately with `attachment_unavailable` when the target host lacks `attachments` or no attachment owner slot exists.
    - A decision binds only when the hash order and the recipient set match; the first binding decision wins.
    - After approval, a background worker seals and uploads the snapshot, re-checks the fresh mesh gates, and atomically commits one `attach_mail` together with the `delivered` status and the terminal notice.
    - Deny, expiry (`ExpireTransfers`) and failure purge the snapshot and notify the sending session (`[ws transfer <id>] <status>: ...`).
    - On restart, `approved` rows resume and overdue pending rows expire.
  - **Group rooms (6fbdfb302), per Decisions 8–10.**
    - The `(2563)` guard is replaced.
    - With no remote recipient, nothing needs approval. Owner copies carry descriptors only to attachment owner slots, and same-host members get the original tags.
    - With remote recipients, one room transfer binds the recipient set captured at request time. Release re-runs the pause, hop, loop and capability gates against the current manifest restricted to that set. A gated release still ends `delivered`, with skipped recipients and the stop reason in the status and the sender's notice.
    - Received `room_event` attachments are staged through the job queue with per-session inbox isolation and `origin_event_id` dedupe.
    - The owner's own room uploads are echoed to their other devices without re-uploading.
  - **PWA logic (9169fd618)** in `frontend/src/remote-chat/`:
    - new modules `attachments-{types,model,relay,transfer,cache,viewer}.ts`, `transfer-approvals.ts` and `adapters-attachments.ts`;
    - the strict new host envelope types; invalid descriptors are dropped while the text is kept;
    - `device_capabilities` now sends `["room_sync","attachments"]` on every connect;
    - descriptors persist on message records through the existing atomic writes (IndexedDB v1, no `putConversation` overwrite), and `reply` and `room_sync_event` descriptors are kept;
    - the zero-secret backup strips attachments, because the CEK is a secret;
    - approval records persist in the keyed `vapid` store as `transfer:<host>:<id>`;
    - uploads are validated at 8 files and 25 MiB, are allowed only when every target host advertises `attachments`, and go once to each distinct relay;
    - downloads check length and SHA-256 and fail closed; inline display is limited to raster images;
    - object URLs live in a bounded LRU and are revoked on eviction and teardown.
  - **PWA UI (e3ee35f2b):**
    - attachment cards for image, file, expired, rejected and unavailable states, with SVG always shown as a download card;
    - a lightbox with zoom, download and close, which revokes its URLs;
    - composer file picker, paste and file drag-and-drop, kept separate from session-rail drags, with draft chips and localized validation;
    - approval banner and cards (승인 and 거부 in Korean) with PC badges, file metadata, thumbnail, short and full SHA-256, expiry, a deciding state, and resolution synced across devices;
    - 41 strings in all 11 locales (`ui-strings-attachments.ts`) and `ui-styles-attachments.ts`.
  - **Review fixes (31fa3de27), lite review with 2 Important findings, both fixed.**
    - `wsattach.Resolve` containment now uses `os.SameFile` on the target's ancestors instead of Darwin case folding, which had let case-variant siblings through on case-sensitive volumes.
    - `wsblob.Client.Put` verifies a `409` that follows an ambiguous earlier attempt by GET and byte comparison, so a committed upload whose response was lost no longer fails and purges an approved transfer.
    - The spine was aligned in ad91dcc2a.
- **Verification (full output read).**
  - Integrated runs before the fixes (e3ee35f2b):
    - `go build ./...`, `GOOS=windows go vet ./...` and `go vet` on the touched packages: PASS.
    - `go test -race ./internal/wsremote/... ./internal/wsattach/... ./internal/wsblob/... ./internal/wsinbox/... ./internal/wssensitive/... -count=1`: PASS (`wsremote` 77.6 s).
    - Filtered race tests for `cmd/ws-mcp` and `internal/mcp` (`^Test(Remote|Mailbox|MailRelation|LeadMailbox|CompanionRemote)`): PASS (109.6 s and 42.4 s).
    - `go test -race ./internal/wsdashboard/ -run 'Remote|Asset'`: PASS.
    - `go test ./internal/wstestutil/... -short`: PASS.
    - Frontend `npm run typecheck`: PASS. `npm test`: 2671 tests, 2668 pass, 0 fail, 3 skipped. `npm run build -- --target=site`: PASS, with no generated output tracked.
    - `deploy/cf-remote-relay` `npm test`: 205/205.
  - After the fixes (31fa3de27):
    - From the fix leaf: `go build ./...`, `GOOS=windows go vet ./...`, `go test -race ./internal/wsattach/... ./internal/wsblob/... ./internal/wsremote/... -count=1` and `go test -race ./internal/wsdashboard/ -run Remote`: all PASS.
    - Lead rerun, all PASS: `go build ./...`, `GOOS=windows go vet ./...`, the filtered `cmd/ws-mcp` and `internal/mcp` race tests (109.3 s and 40.1 s), and `go test -race ./internal/wsattach/... ./internal/wsblob/... -count=1`.
  - Hygiene: `git diff --check 5e005005f..HEAD` is clean. No `*.mjs`, `site/remote/app.mjs`, `inventory.json` or generated assets are committed. No new `time.Sleep` or `time.After` appears in Go tests. Every authored file is LF-only and under 40,960 B; the only larger file is the pre-existing generated `internal/mcp/tools_generated.go`, which was regenerated and is exempt.
- **Decisions.**
  - `transfer_approval_status` has no new `stop_reason` member; the stop reason goes in `reason`, and the sender's notice names it.
  - Terminal notices use a new additive `remote_transfer_notices` queue rather than a new kind in `remote_mesh_notices`. An older binary that meets an unknown kind there would post a wrong `account_left` notice and delete the row.
  - Skipped recipients survive restart through the additive `remote_room_transfer_results` table.
  - An attachment-bearing mesh `room_event` carries a paired `attachment_recipients` list (strictly 8 or 10 members, gated on the `attachments` capability). A receiving host delivers it only to the listed sessions, so a later manifest change never widens the held message to new sessions on a host that was already bound.
  - Human room attachments keep the PWA's per-host message path. The daemon echoes descriptors only to the owner's other attachment slots, and does not carry them over the mesh.
  - The raw `SendReply` call, which has no containment roots, refuses `<ws:attach>` toward a room's remote members with `attachment_unavailable`. `SendReplyAttachments` is the supported path.
  - In the PWA, file cards decrypt only when the download is requested. The composer rejects 0-byte files and allows sending with empty text when files are attached.
- **Open.**
  - The case-variant sibling regression is skipped on this machine's case-insensitive temp volume. It runs on any case-sensitive volume.
  - Drag-and-drop and paste were tested only with fixture events, not on a real device or browser.
  - The Wrangler R2 setup from the Phase 1 Result is still to be done by the owner.


## Resolution (2026-12-08)

Both phases landed: zero-knowledge R2 blob API, daemon attachment crypto/staging/rewriting, approval-gated mesh and group-room transfers, PWA viewer/upload/approval UI; lite review fixes applied.
