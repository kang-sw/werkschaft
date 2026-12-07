---
title: 원격 PWA 이미지 뷰 · 파일 업로드 · ws:attach 자동 경로 치환 · 승인 기반 에이전트 간 파일 전송
related:
  261207-feat-remote-daemon-group-room-fanout-and-owner-sync: optional synergy for attachments in daemon-driven group rooms
---

# Remote PWA Image Viewer, File Upload, `<ws:attach>` Path Rewriting, and Owner-Approved Agent File Transfers

## Background

Remote Chat and `mailbox.send` are currently text-only across the remote boundary: PWA renders plain text/Markdown with no image viewer or file upload composer, `mailbox.send` passes `Content` verbatim without attachment extraction or path rewriting, and there is no way for agents on separate PCs to exchange files or screenshots safely. Meanwhile, the deployed Cloudflare v2 relay enforces a 96 KiB WS frame cap, a 64 KiB decoded ciphertext cap (49,112 bytes effective plaintext under existing client base64url caps), a 20-token burst / 1 msg/sec refill bucket shared with chat traffic, and a 1,000-envelope offline queue (`cf-remote-relay/src/worker.js:9,392,417-419`; `remote-chat/crypto.ts:6,126`). Chunking a 10 MiB file over WS would require 214+ messages (~3.2 minutes), starve chat messages, and evict offline history.

This ticket introduces a unified, zero-knowledge attachment protocol separating the **Control Plane** (existing E2EE message envelopes carrying opaque attachment descriptors) from the **Data Plane** (Cloudflare R2 encrypted blobs), adds `<ws:attach>` mailbox tag parsing and receiver-side local path rewriting into isolated session inbox staging, adds PWA image viewing and file upload, and enforces explicit owner approval for every remote agent-to-agent file transfer.

## Decisions

1. **Cloudflare R2 Zero-Knowledge Encrypted Blob Backend (Confirmed Policy `(2543)=a`):**
   - Extend `agents-plugin-tool/deploy/cf-remote-relay/` with an optional Cloudflare R2 bucket binding and authenticated blob endpoints (`PUT /v1/blobs/:blob_id`, `GET /v1/blobs/:blob_id`) with automatic lifecycle expiry (7 days) and per-object size caps (default 25 MiB ciphertext; align per-message count cap of 8 attachments with existing local dashboard limits in `wsdashboard/inbox_routes.go:69`).
   - Senders encrypt every blob client-side / daemon-side with a fresh random 256-bit CEK and authenticated encryption (XChaCha20-Poly1305 / AES-256-GCM) before upload, compute plaintext `sha256`, and place the descriptor `{attach_id, blob_id, cek, nonce, sha256, mime, name, size, kind, thumb_b64?}` strictly inside the existing E2EE message envelope. The relay never sees plaintext bytes, filenames, MIME types, or hashes.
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
   - **TOCTOU-Safe Snapshot-Before-Approve:** Before requesting owner approval, the sender daemon snapshots the exact file bytes into an immutable staging copy and computes `sha256`, `size`, sniffed `mime`, and optional small image thumbnail. Approval is cryptographically/durably bound to `{transfer_id, sha256, target_host_id, target_session_id}` so post-request file mutation cannot alter the transferred payload.
   - **Atomic Hold (`(2545)=a`):** While approval is pending (durable state `pending_approval`, default 24h expiry), the sender daemon holds the **entire message (text + `<ws:attach>`)** atomically. On owner approval, the frozen snapshot is encrypted, uploaded to R2, and delivered with the text as one coherent message; on denial or expiry, the snapshot is purged and the sending agent receives a clear rejection notice.
   - Rejected: Delivering the text immediately while masking `<ws:attach>` and sending a follow-up message later (`(2545)=b`).

4. **Receiver-Side Isolated Staging & Automatic Path Rewriting (Technical):**
   - Receiving daemons download the encrypted blob, decrypt with `cek`/`nonce`, verify exact plaintext `sha256` (fail-closed on mismatch), and atomically write the file exclusively into the receiving session's isolated inbox attachment directory (`wsinbox` `AttachmentsDir()`: `<sessionInbox>/attachments/<16-hex>-<idx>.<ext>`). Sender-supplied destination paths are never accepted.
   - The receiving daemon rewrites each `<ws:attach .../>` tag in the delivered mailbox body to point to the receiver's local staged path (`<ws:attach path="<local-staged-path>" name="..." mime="..." size="..."/>`) so the receiving agent can immediately inspect the file with standard local file-reading tools.

5. **Compatibility Tier: T0 (Transparent, Patch-Safe):**
   - **Cloudflare v2 Relay (`cf-remote-relay/`):** Adds new `/v1/blobs/*` HTTP routes and optional `BLOBS_R2` binding (feature-detected via `/v1/health` capability flag). Existing `/v1/hosts/*`, `/v1/account/*`, and `/v1/mesh/ws` routes are unchanged; older daemons and PWAs continue operating identically.
   - **Daemon & PWA wire:** Attachment descriptors travel as optional additive `attachments?: AttachmentDescriptor[]` on existing E2EE message envelopes, and transfer approval uses new additive host↔device envelope types (`transfer_approval_request`, `transfer_approval_decision`, `transfer_approval_status`). Old PWAs ignore unknown fields/envelope types (`adapters.ts:73-142`) and still render the message text; old daemons ignore unknown mesh kinds (`mesh_wire.go:265-301`).
   - **SQLite & IndexedDB:** Pending approval records and blob metadata use isolated additive SQLite tables in `remote-mailbox.sqlite` / `remote-bridge.sqlite`; PWA IndexedDB remains schema version `1` with namespaced thumbnail/LRU metadata rows (or bounded Cache API / memory object-URL LRU cache).

## Constraints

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

## Phases

### Phase 1: Zero-Knowledge R2 Blob Endpoint (`cf-remote-relay`) & Daemon Blob Client + `<ws:attach>` Staging/Rewriting

Build the encrypted blob data plane and daemon-side `<ws:attach>` parsing, containment, and path-rewriting pipeline:

1. **Cloudflare Relay R2 Blob API (`agents-plugin-tool/deploy/cf-remote-relay/`):**
   - Add optional `BLOBS_R2` R2 binding in `wrangler.toml` (plus deployment/lifecycle documentation for 7-day expiry) and advertise `blobs: true` + `max_blob_bytes` on `/v1/health` when configured.
   - Implement authenticated `PUT /v1/blobs/:blob_id` (upload opaque ciphertext bytes, enforcing size cap, account/host/device bearer auth, and dedicated blob rate limit independent of chat WS token bucket) and `GET /v1/blobs/:blob_id` (authenticated download with `Cache-Control: private, no-store` and `X-Content-Type-Options: nosniff`, scoped to the owning account).
   - Add worker unit tests covering auth isolation across accounts, size limits, missing R2 binding graceful 501/capability-off behavior, and round-trip binary fidelity.
2. **Daemon Zero-Knowledge Blob Client (`internal/wsremote/`):**
   - Implement streaming/bounded CEK encryption (random 256-bit key + nonce, XChaCha20-Poly1305) + SHA-256 verification + authenticated R2 upload/download client with retry/timeout guards.
3. **`<ws:attach>` Parser, Path-Containment Validator, and Receiver Rewriter (`internal/mcp/mailbox*`, `internal/wsremote/`):**
   - Parse self-closing `<ws:attach path="..." name="..."/>` tags cleanly (ignoring tags inside fenced/inline code spans).
   - On outbound remote delivery (daemon→PWA), enforce the `(2544)=a` boundary (session worktree + session inbox/artifacts/mockups + symlink/regular-file check + `fs_outside.go` sensitive-path denylist + count/size caps), snapshot bytes, generate compact WebP/JPEG thumbnail for supported raster images if needed, encrypt & upload blob, and attach opaque descriptors to the outbound E2EE envelope.
   - On inbound remote delivery (PWA→daemon or approved remote agent→daemon), download/decrypt/verify `sha256`, atomically write into `<sessionInbox>/attachments/<16-hex>-<idx>.<ext>`, and rewrite `<ws:attach .../>` tags in the delivered mailbox body to the receiver-local staged path.
4. **Verification:**
   - Worker tests (`npm test` in `deploy/cf-remote-relay/` or equivalent), Go unit/race tests (`go test -race ./internal/wsremote/... ./internal/mcp/... ./internal/wsdashboard/...`) covering path-escape/symlink/`.ssh` rejection, SHA-256 tamper rejection, atomic staging, `<ws:attach>` rewriting (including code-span preservation), and `GOOS=windows go vet`.

### Phase 2: Owner-Approval-Gated Agent File Transfers & PWA Image Viewer / File Upload UI

Wire the Snapshot-Before-Approve state machine for remote agent-to-agent transfers and build the PWA image viewer, file uploader, and approval UX:

1. **Daemon Snapshot-Before-Approve State Machine (`internal/wsremote/`):**
   - Add isolated additive SQLite table (`remote_file_transfers`) storing `transfer_id`, `sender_host`, `sender_session`, `target_host`, `target_session`, `conv_id`, `message_text`, frozen attachment snapshot paths, `sha256`, `size`, `mime`, `name`, `status (pending_approval|approved|denied|expired|delivered|failed)`, `created_at`, `expires_at`.
   - When a lead calls `mailbox.send` with `<ws:attach>` targeting a remote agent (direct mesh or daemon group room): validate paths, snapshot immutable bytes immediately, hold the entire message atomically (`(2545)=a`), push `transfer_approval_request` (including sender/target labels, filename, size, MIME, short hash, and optional image preview thumbnail) to all paired owner devices (plus Web Push / `call_user` attention nudge).
   - Process authenticated owner `transfer_approval_decision` (`approve` / `deny`) bound to `{transfer_id, sha256, target_host, target_session}`; on approve, encrypt frozen snapshot, upload to R2, transmit over mesh to target daemon (which stages & rewrites `<ws:attach>`), mark `delivered`, and broadcast `transfer_approval_status` to all owner devices; on deny/expiry, purge snapshot and notify sending agent.
2. **PWA Image Viewer, File Upload, and Approval Cards (`agents-plugin-tool/frontend/src/remote-chat/`):**
   - **Image Viewer & File Cards (`ui-chat.ts`, `ui-dom.ts`, `ui-modals.ts`, `ui-styles.ts`):** Render inline raster image cards (`PNG`/`JPEG`/`GIF`/`WebP` only — never execute SVG inline) with on-demand E2EE blob download + SHA-256 check, click-to-open Lightbox zoom/download, bounded LRU cache + `URL.revokeObjectURL` lifecycle cleanup, and download cards for non-image files.
   - **Composer File/Image Upload (`ui-chat.ts`, `ui-shell.ts`, `broker.ts`, `adapters.ts`):** Add attach button, clipboard image paste, and file drag-and-drop (strictly distinguished from session-rail drag payloads), client-side random-CEK encryption + R2 upload, attachment draft chips with remove button, and count/size validation (8 attachments, 25 MiB cap).
   - **Approval Card UX:** Render interactive owner approval cards (`[승인]` / `[거부]`) with sender/target PC badges, file metadata, thumbnail preview, and SHA-256 fingerprint; sync resolved state across all paired owner devices.
   - Add all new UI strings across all 11 locales in `ui-strings.ts`; keep IndexedDB at version `1`.
3. **Verification:**
   - Go race tests (`go test -race ./internal/wsremote/...`) covering TOCTOU mutation immunity (modifying source file after snapshot does not change delivered bytes), cross-device approve/deny idempotency, expiry cleanup, atomic hold/release, and `GOOS=windows go vet`.
   - Frontend tests (`npm test`, `npm run typecheck`, `npm run build -- --target=site`) covering image/file rendering, SVG non-execution safety, lightbox open/close + Object URL revocation, paste/drop/picker upload, approval card approve/deny sync, 11/11 locale completeness, LF-only, and `< 40,960 B` per file.
