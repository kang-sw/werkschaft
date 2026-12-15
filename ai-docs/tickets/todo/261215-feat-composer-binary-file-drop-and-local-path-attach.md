---
title: "채팅 입력창 비UTF-8 일반 파일 드래그·드롭 지원(로컬 데스크톱 경로 첨부 + 임시 업로드 폴백)"
related:
  261201-feat-composer-large-text-attachment: "builds on; reuses T0 Entry.Parts transport, attachments directory, shared 8-slot cap, skew guard, and IndexedDB draft recovery"
  261107-feat-ws-dashboard-composer-image-attach: "prior art; send-time attachment upload, attachments directory, refs on cancel, and IndexedDB draft blobs"
---

# Composer Binary / Non-UTF-8 File Drop Support (Local Desktop Path Attach + Temp Upload Fallback)

## Background

Dragging and dropping non-image, non-UTF-8 files (for example `.zip`, `.pdf`, `.xlsx`, `.bin`, or legacy-encoded text such as CP949/EUC-KR) onto the dashboard composer currently fails with UTF-8 validation errors in both the browser (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-textfiles.js:105-110`, `agents-plugin-tool/frontend/src/textfile.ts:194-201`, `js.textfile.notutf8` in `agents-plugin-tool/internal/wsi18n/tables/en.json:5493` and `ko.json:5493`) and the Go daemon (`agents-plugin-tool/internal/wsdashboard/inbox_routes.go:621-623,730-732`, `agents-plugin-tool/internal/wsinbox/textfile.go:366`).

Additionally, `attachDroppedTextFiles` (`dashboard-composer-textfiles.js:101-104`) rejects any non-image file larger than `TEXTFILE_MAX_BYTES` (`10 MiB`) before checking whether the file is binary or whether the composer is running inside the local desktop shell, and calls `readBlobBytes(f)` (`:105`) which buffers the entire file in JS memory. Users need to drop arbitrary binary and non-UTF-8 files into the composer without breaking existing image (PNG/JPEG/GIF/WebP) or valid UTF-8 text (`<textref>` / `<textfile>`) workflows.

## Decisions

- **(4149)=a (Owner-confirmed policy):** Handle dropped non-image, non-UTF-8 files via a hybrid mode:
  1. **Local desktop path attach:** When running inside the Electron desktop shell connected to a local loopback daemon (`data-sysopen` + Electron path bridge), attach the local absolute file path directly (zero copy, no `10 MiB` upload cap; Owner accepts the caveat that remote/LAN viewers reading session history see the local path rather than a downloadable blob).
  2. **Temporary attachment blob fallback:** In standard browsers, remote/LAN viewers, or older desktop shells without the path bridge, fall back to uploading the file as a temporary attachment blob (same `24h` sweep age, `10 MiB` per-file cap, and shared max `8` attachments per message cap as images and file-backed text).
  - *Rejected:* `(b)` Always uploading temporary blobs in all environments (hits the `10 MiB` upload cap for large local archives and duplicates local disk data); `(c)` Electron-only local path attachment with no browser upload fallback.

- **Compatibility Tier — `T0 (transparent)`:**
  - `wsinbox.writeEntryJournaled` (`agents-plugin-tool/internal/wsinbox/inbox_store.go:54-58`) and `SteerWithAdmission` (`:259-291`) rewrite `Entry` by marshaling the Go struct, so an older daemon (e.g. `v0.55.8`) silently drops unknown `wsinbox.Entry` fields on steer. Transporting uploaded binary attachment references inside `Entry.Parts` (mirroring `ai-docs/tickets/.done/261201-feat-composer-large-text-attachment.md:214-219,343`) guarantees `Parts` is preserved verbatim across steer and cancel on older daemons.
  - `messageRequest` (`agents-plugin-tool/internal/wsdashboard/inbox_routes.go:87`) ignores unknown JSON fields on older daemons; the page-side send echo check detects daemon skew and cancels/restores the draft safely.
  - `SweepAttachments` (`agents-plugin-tool/internal/wsinbox/attachments_cleanup.go:118`) skips any regular file whose name does not match existing image or `<textfile>` name patterns, so older daemons never prematurely delete `.bin` attachments (at worst leaving an orphaned `.bin` until a newer daemon sweeps it, never causing data loss).

- **(4326)=ok (Owner-confirmed technical):** **Electron session-frame path bridge:** Widen `agents-plugin-tool/desktop/electron/preload.cjs:529-537` (alongside coordinating the `isMainFrame` gate in `agents-plugin-tool/desktop/electron/main-policy.cjs:101-123` and `main.cjs:683-687`) with a same-origin session frame allowlist matching the `preload.cjs:244` pattern, exposing `werkschaftFolderDrop.pathFor` (`preload.cjs:452-461`) and `folder-drop.v1` capability checks to eligible session subframes without exposing other top-frame desktop bridges. Gate local-path attachment in the composer strictly on BOTH `data-sysopen` (local loopback daemon, `agents-plugin-tool/internal/wsdashboard/access.go:316-317`, `assets/dashboard.tmpl:33`) AND bridge availability (`WsDesktopCaps.has("folder-drop.v1")` / `typeof werkschaftFolderDrop?.pathFor === "function"`), degrading automatically to temporary blob upload on un-updated desktop shells, plain local browsers, and LAN/remote viewers.
  - *Rejected:* Relaying dropped `File` objects through top-frame `postMessage`, because structured-cloned `File` path backing under Electron 45 `webUtils.getPathForFile` is uncertain.

- **(4327)=ok (Owner-confirmed technical):** **Local-path representation:** Insert dropped local absolute paths at the composer caret as `@path` mentions via existing `wsMention.mentionParts(path).text` (`agents-plugin-tool/internal/wsdashboard/assets/mention.js:15-35`, mirroring `attachExplorerPath` at `dashboard-composer-images.js:164-172`, which handles whitespace, backticks, and Windows paths cleanly with code-span fences and needs zero backend wire change or draft blob persistence).
  - *Rejected:* Inventing a custom local-path chip/wire format, which adds parser, draft, and restore complexity and diverges from in-app explorer drop UX.

- **(4328)=ok (Owner-confirmed technical):** **T0 temp binary upload storage, transport, cleanup, read security, and skew guard:** Mirror the `261201-feat-composer-large-text-attachment` T0 contract:
  - Transport uploaded binary file references inside `Entry.Parts` (for example a length/attribute-framed `<file id="#n" bytes="B" ... path="…">` tag with sanitized display name) with NO new `wsinbox.Entry` struct field, because `v0.55.8` steer rewrite at `inbox_store.go:54-58,259-291` drops unknown fields.
  - Store blobs under `sessions/<rid>/inbox/attachments/<16hex>-<k>.bin` (owner-only `0700`/`0600` matching `writeAttachments`, sanitized display name, ignored safely by old `SweepAttachments` at `attachments_cleanup.go:118`), and extend `entryAttachmentNames` (`attachments_cleanup.go:14-35`) for `24h` sweep and `trimDrained`.
  - Serve on `GET /s/<rid>/attachment/<name>` (`agents-plugin-tool/internal/wsdashboard/attachment_route.go:28-67`) with `Content-Type: application/octet-stream`, `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, and `Content-Security-Policy: default-src 'none'; sandbox` under existing loopback/LAN-token auth.
  - Echo `"files": len(resolvedFiles)` on `POST /s/<rid>/message` with page-side skew cancel/return mirroring `textFiles` (`inbox_routes.go:801`, `dashboard-composer-delivery.js:806-810,924-963`).
  - *Rejected:* Adding a new `wsinbox.Entry` field (violates T0 on `v0.55.8` steer rewrite) or omitting `Content-Disposition: attachment` / sandbox CSP headers.

- **(4329)=ok (Owner-confirmed technical):** **Modular file split & `messageBodyLimit` scaling:** Keep `inbox_routes.go` (`39,734 B`, only `1,226 B` under the `40 KiB` soft limit in `agents-plugin-tool/internal/mcp/git_merge_size.go:14-18`), `dashboard-composer-delivery.js` (`53,328 B`), and `dashboard-drafts.js` (`136,810 B`) from bloating by placing new Go binary-file decoding/storage in new files (`internal/wsinbox/binfile.go`, `internal/wsdashboard/inbox_files.go`) and new FE logic in `agents-plugin-tool/frontend/src/` + a dedicated classic fragment (`assets/dashboard-composer-binfiles.js`) with minimal wiring in existing files. Scale `messageBodyLimit` (`inbox_routes.go:85`) so up to `8` shared-pool attachments (images + `textFiles` + binary files, `10 MiB` each, base64-encoded plus JSON framing) do not hit HTTP 413.
  - *Rejected:* Growing `inbox_routes.go` past `40 KiB` or leaving `messageBodyLimit` under-provisioned.

## Constraints

- **Implementation-convention manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
  - `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Preserved existing paths:**
  - In-app explorer drag-and-drop (`EXPLORER-DROP` at `dashboard-composer-images.js:445-475`) stays untouched.
  - PNG, JPEG, GIF, and WebP image drop/paste (`IMG_TYPES`, `dashboard-composer-images.js:234-253`) and valid UTF-8 text drop/paste (`<textref>` `<= 4 KiB` and `<textfile>` `> 4 KiB` up to `10 MiB`, `dashboard-composer-textfiles.js:95-125`) stay unchanged.
  - Hidden multi-file picker `#cfile` (`dashboard.tmpl:61`) routes through `addFiles` (`dashboard-composer-textfiles.js:358-364`), so non-image files picked explicitly via "All Files" follow the same classification pipeline.
- **OOM-safe classification & memory bound (`ai-docs/manuals/performance.md`):**
  - In `addFiles` / non-image classification, check local-path eligibility (`data-sysopen` + desktop path bridge) and `f.size` **before** calling `readBlobBytes(f)` or `decodeUtf8Fatal`:
    - When `f.size > 10 MiB` (`TEXTFILE_MAX_BYTES`): never read file bytes into JS memory. If local-path eligible with a non-empty resolved path, attach the local path immediately (O(1) memory for a `200 MB` `.zip` or archive); otherwise refuse with the `10 MiB` size error.
    - When `f.size <= 10 MiB`: fast-probe a bounded head slice (`f.slice(0, 64 KiB)`, checking for NUL `0x00` or invalid UTF-8 outside at most `3` trailing incomplete multibyte bytes when `f.size > 64 KiB`) before reading the full `<= 10 MiB` buffer for `decodeUtf8Fatal`. If the probe or full UTF-8 check fails, route to local-path attach (when eligible) or temp binary attachment blob; if valid UTF-8, keep the existing `<textref>`/`<textfile>` path.
  - Unreadable entries or directory drops in fallback mode fail cleanly with read error rather than uploading empty/forged blobs.
- **Stale-path handling in local-path mode:**
  - The daemon does not pre-stat attached/pasted local paths at send time (matching `@` mentions); the agent's read tool reports missing or deleted files cleanly.
- **Opaque tag precedence & server-authoritative metadata:**
  - Temp binary tag parsing/stripping must be opaque alongside `<textref>` and `<textfile>` in `wsinbox` (`Normalize`, `walkSelections`, `ParseSelections`, `Excerpt`, `ParseUserCommands`), server SSR (`pageview_inbox.go`, `mailbox_badge.go`), and client JS (`capsules.js`, `frontend/src/`), and must enforce the `wsinbox.MaxImages` (`8`) shared attachment slot cap across images, `textFiles`, and binary files.
  - Server computes byte size and sanitizes display name from the stored `.bin` file; page-supplied paths or tags outside `sessions/<rid>/inbox/attachments/` never hydrate as attachments.
- **Drafts, cancel/restore, and outbox:**
  - Pending temp binary blobs persist in IndexedDB (`ws.dashboard.recovery`, `dashboard-drafts.js:852-861,909-929,1054-1061`), with metadata-only `localStorage` projection, `WsRail.emptyDraft` accounting, missing-blob reporting on restore, outbox base64 stripping, and `heldAnswer` (`inbox_routes.go:873-905`) / `dashboard-composer-restore.js:129-131` cancel round-trip back to ref tiles.
- **Asset registration, i18n, CSS, and merge-size guardrails:**
  - Any new classic script fragment (e.g. `dashboard-composer-binfiles.js`) must be registered in `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles`) and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`TestDashboardAssetSourceAssembly`), with generated TS modules checked via `agents-plugin-tool/frontend/build.mjs` and `agents-plugin-tool/scripts/generate-package-assets.py`.
  - Add any new UI strings (e.g. binary file chip title/remove/error/skew notice) across all `11` locale tables in `agents-plugin-tool/internal/wsi18n/tables/` without adding new `:has()` selectors or CSS class collisions (`TestCSSClassesDoNotCollideAcrossModules`).
  - Keep `inbox_routes.go` and other near-threshold files below the `40 KiB` soft limit (`git_merge_size.go:14-18`).
- **Testing & verification rules:**
  - Follow `ai-docs/manuals/testing.md` (unified wait criteria: `wstestutil.Wait*`, no raw `time.Sleep`/`time.After`/positive `WaitFor`; OS/CI parity via `TestWindowsTestStaticGuards`; no `node`/`esbuild` outside `//go:build browser`).
  - Follow `ai-docs/manuals/frontend-authoring.md` fast-verification-first policy: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `internal/frontendcontract`, fast untagged `go test` / targeted `-run` unit tests via configured `ws/exec.locked` profiles; never run unfiltered `go test -tags browser` sweeps.
  - **Out of scope:** Changing PNG/JPEG/GIF/WebP or valid UTF-8 `<textref>`/`<textfile>` semantics, server-side binary content inspection (PDF/ZIP/Office text extraction), or in-place binary editing.

## Prior Art

- File-backed `<textfile>` T0 transport, cleanup, skew guard, and lazy client/SSR parity: `ai-docs/tickets/.done/261201-feat-composer-large-text-attachment.md`, `agents-plugin-tool/internal/wsinbox/textfile.go`, `agents-plugin-tool/internal/wsinbox/attachments_cleanup.go`, `agents-plugin-tool/internal/wsdashboard/attachment_route.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-textfiles.js`, `agents-plugin-tool/frontend/src/textfile.ts`.
- Explorer path drop `@path` insertion: `attachExplorerPath` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-images.js:164-172`) and `wsMention.mentionParts` (`agents-plugin-tool/internal/wsdashboard/assets/mention.js:15-35`).
- Electron folder-drop bridge and capability declaration: `installFolderDrop` (`agents-plugin-tool/desktop/electron/preload.cjs:452-461`), `WsDesktopCaps.has("folder-drop.v1")` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-desktop-caps.js:23,62-68`), and `installWindowCamera` route allowlist (`preload.cjs:240-245`).

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `internal/wsinbox`, `internal/wsdashboard`, `internal/wsi18n`, `frontend/src`, `desktop/electron` |
| scope.surface | cross-module | `messageRequest`, attachment storage/route, `Entry.Parts` tag grammar, `WsDesktopCaps` / Electron preload, 11 locale tables |
| scope.new_public_symbol | yes | new `wsinbox` binary attachment validator/tag helpers and TS pure module helpers |
| scope.new_type_contract | yes | `messageRequest` binary upload/ref fields, 200 `"files"` echo, `<file>` tag in `Parts`, Electron subframe bridge policy |
| scope.test_surface | new-files | Go unit/route tests, TS unit tests, `node --test` composer/draft tests, and `desktop/test/` preload/policy tests |
| complexity.reuse_points | confirmed | `writeAttachments`, `SweepAttachments`, `handleAttachment`, `wsMention.mentionParts`, `WsDesktopCaps`, `installFolderDrop`, IndexedDB draft store |
| complexity.side_effect_risk | high | send/cancel/steer paths, attachment sweep deletion safety, `messageBodyLimit`, IndexedDB draft recovery, Electron preload/frame boundary |
| risk.correctness | high | `> 10 MiB` zero-read OOM prevention, non-UTF-8 vs UTF-8 classification, shared `8`-slot accounting, opaque tag parsing across Go/SSR/JS |
| risk.fit | moderate | Electron session subframe `initAnswer`/`preload.cjs` narrowing, keeping `inbox_routes.go` under `40 KiB` |
| risk.test | moderate | `node --test` / `vm` harnesses for IndexedDB, `Blob.slice`, Electron `webUtils.getPathForFile`, and `ws/exec.locked` Go unit/route verification |
| risk.security_or_contract | high | `Content-Disposition: attachment` + sandbox CSP on `.bin` route, `data-sysopen` + bridge dual-gate, T0 compatibility with `v0.55.8` |

## Phases

### Phase 1: Daemon Binary Attachment Storage, Tag Transport, Cleanup, Route, and Body Limit

Implements the `(4328)` and `(4329)` backend contract.

- Implement binary attachment validation, naming (`<16hex>-<k>.bin`), sanitized display name handling, and T0 `Entry.Parts` `<file ...>` tag serialization/parsing/opaque stripping in `internal/wsinbox/binfile.go` (avoiding `wsinbox.Entry` struct additions) and extend `entryAttachmentNames` / `SweepAttachments` / `trimDrained` (`attachments_cleanup.go`).
- Implement binary upload/ref decoding, shared `wsinbox.MaxImages` (`8`) slot enforcement across images + `textFiles` + binary files, `[File #n]` marker pairing, `"files"` response echo, `heldAnswer` integration, and `messageBodyLimit` scaling in `internal/wsdashboard/inbox_files.go` with minimal `inbox_routes.go` wiring.
- Serve `.bin` attachments on `GET /s/<rid>/attachment/<name>` (`attachment_route.go`) with `Content-Type: application/octet-stream`, `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'; sandbox`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-cache`, plus Go SSR hydration parity (`pageview_inbox.go`, `mailbox_badge.go`).
- Verify via configured `ws/exec.locked` profile with focused Go unit/route tests covering tag round-trip, opaque stripping across `Normalize`/`ParseSelections`/`Excerpt`, `<= 10 MiB` acceptance and `> 10 MiB` HTTP 413, shared `8`-slot overflow across images/text/binary, `messageBodyLimit` with `8 × 10 MiB` base64 payloads, cleanup/sweep/drained-trim retention, steer preservation, cancel round-trip, and attachment download/CSP headers and `404` on invalid names.

### Phase 2: Electron Session-Frame Path Bridge, OOM-Safe Composer Routing, Drafts, and UI

Depends on Phase 1's wire/tag contract and implements `(4326)` and `(4327)`.

- Update `agents-plugin-tool/desktop/electron/main-policy.cjs` and `preload.cjs` per `(4326)` so eligible same-origin session subframes receive `folder-drop.v1` / `werkschaftFolderDrop.pathFor` without widening other top-frame-only desktop bridges; add unit tests under `agents-plugin-tool/desktop/test/`.
- Add pure TypeScript binary-tag/classification helpers under `agents-plugin-tool/frontend/src/` and composer binary attachment state/UI/preview/upload handling in `assets/dashboard-composer-binfiles.js` (registered in `pages.go` and `asset_source_test.go`), wired cleanly into `dashboard-composer-images.js`, `dashboard-composer-delivery.js`, `dashboard-composer-restore.js`, `dashboard-drafts.js`, `capsules.js`, `dashboard-stream.js`, and `rail.js`.
- Implement the OOM-safe classification pipeline (`IMG_TYPES` -> image; `> 10 MiB` checks `data-sysopen` + path bridge with zero JS byte reads; `<= 10 MiB` fast-probes head slice then `decodeUtf8Fatal` -> UTF-8 keeps `<textref>`/`<textfile>`, non-UTF-8 routes to local `@path` attach or temp `.bin` upload fallback), skew guard (`res.files`), IndexedDB draft/outbox persistence, cancel restore, and 11-locale i18n strings.
- Verify with `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `node --test` under `desktop/test/` and dashboard JS tests (including `> 10 MiB` local-path drop without `arrayBuffer()`, `<= 10 MiB` CP949/binary fallback, shared `8`-slot refusal, draft/outbox/cancel round-trips, skew cancel/restore, and subframe bridge allowlist), plus targeted Go `internal/wsdashboard` / `internal/wsi18n` / `internal/frontendcontract` checks via configured `ws/exec.locked` profile.
