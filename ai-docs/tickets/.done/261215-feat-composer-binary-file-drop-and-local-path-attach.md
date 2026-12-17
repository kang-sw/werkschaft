---
title: "채팅 입력창 비UTF-8 일반 파일 드래그·드롭 지원(로컬 데스크톱 경로 첨부 + 임시 업로드 폴백)"
related:
  261201-feat-composer-large-text-attachment: "builds on; reuses T0 Entry.Parts transport, attachments directory, shared 8-slot cap, skew guard, and IndexedDB draft recovery"
  261107-feat-ws-dashboard-composer-image-attach: "prior art; send-time attachment upload, attachments directory, refs on cancel, and IndexedDB draft blobs"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 047ec2e85b70cfca
sage-review-completeness-reviewed: 047ec2e85b70cfca
completed: 2026-12-17
---

# Composer Binary / Non-UTF-8 File Drop Support (Local Desktop Path Attach + Temp Upload Fallback)

## Background

Dragging and dropping non-image, non-UTF-8 files (for example `.zip`, `.pdf`, `.xlsx`, `.bin`, or legacy-encoded text such as CP949/EUC-KR) onto the dashboard composer currently fails with UTF-8 validation errors in both the browser (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-textfiles.js:105-110`, `agents-plugin-tool/frontend/src/textfile.ts:194-201`, `js.textfile.notutf8` in `agents-plugin-tool/internal/wsi18n/tables/en.json:5493` and `ko.json:5493`) and the Go daemon (`agents-plugin-tool/internal/wsdashboard/inbox_routes.go:621-623,730-732`, `agents-plugin-tool/internal/wsinbox/textfile.go:366`).

Additionally, `attachDroppedTextFiles` (`dashboard-composer-textfiles.js:101-104`) rejects any non-image file larger than `TEXTFILE_MAX_BYTES` (`10 MiB`) before checking whether the file is binary or whether the composer is running inside the local desktop shell, and calls `readBlobBytes(f)` (`:105`) which buffers the entire file in JS memory. Users need to drop arbitrary binary and non-UTF-8 files into the composer without breaking existing image (PNG/JPEG/GIF/WebP) or NUL-free UTF-8 text (`<textref>` / `<textfile>`) workflows.

## Decisions

- **(4149)=a (Owner-confirmed policy):** Handle dropped or picked non-image files classified as binary under (4332) or invalid UTF-8 via a hybrid mode:
  1. **Local desktop path attach:** When running inside the Electron desktop shell connected to a local loopback daemon (`data-sysopen` + Electron path bridge), attach the local absolute file path directly (zero copy, no `10 MiB` upload cap; Owner accepts the caveat that remote/LAN viewers reading session history see the local path rather than a downloadable blob).
  2. **Temporary attachment blob fallback:** In standard browsers, remote/LAN viewers, or older desktop shells without the path bridge, fall back to uploading the file as a temporary attachment blob (same `24h` sweep age, `10 MiB` per-file cap, and shared max `8` attachments per message cap as images and file-backed text).
  - *Rejected:* `(b)` Always uploading temporary blobs in all environments (hits the `10 MiB` upload cap for large local archives and duplicates local disk data); `(c)` Electron-only local path attachment with no browser upload fallback.

- **Compatibility Tier — `T0 (transparent)`:**
  - `wsinbox.writeEntryJournaled` (`agents-plugin-tool/internal/wsinbox/inbox_store.go:54-58`) and `SteerWithAdmission` (`:259-291`) rewrite `Entry` by marshaling the Go struct, so an older daemon (e.g. `v0.55.8`) silently drops unknown `wsinbox.Entry` fields on steer. Transporting uploaded binary attachment references inside `Entry.Parts` (mirroring `ai-docs/tickets/.done/261201-feat-composer-large-text-attachment.md:214-219,343`) guarantees `Parts` is preserved verbatim across steer and cancel on older daemons.
  - `messageRequest` (`agents-plugin-tool/internal/wsdashboard/inbox_routes.go:87`) ignores unknown JSON fields on older daemons; the page-side send echo check detects daemon skew and cancels/restores the draft safely.
  - `SweepAttachments` (`agents-plugin-tool/internal/wsinbox/attachments_cleanup.go:118`) skips any regular file whose name does not match existing image or `<textfile>` name patterns, so older daemons never prematurely delete `.bin` attachments (at worst leaving an orphaned `.bin` until a newer daemon sweeps it, never causing data loss).

- **(4326)=b (Owner-confirmed policy).** Keep `nodeIntegrationInSubFrames: false` and all Electron preload bridges top-window only (`desktop/electron/main-policy.cjs:33,101-123`, `desktop/test/main.test.cjs:19`, `desktop/electron/preload.cjs:529-550`). The local session composer synchronously calls the same-origin `window.top` path bridge with the original dropped or picked `File`. Follow the top-window relay pattern in `dashboard-native-browser.js:3-6` and `webcard-native.js:40`. Verify the cross-frame call in real Electron.
  - Rejected: enabling iframe preloads broadly (A), which widens execution to unrelated frames. Changing only `initAnswer` and the preload's `isTop()` guard cannot run a preload in a session iframe. A `postMessage` relay would clone the File and risk losing its disk backing.

- **(4327)=ok (Owner-confirmed technical):** **Local-path representation:** Insert dropped local absolute paths at the composer caret as `@path` mentions via existing `wsMention.mentionParts(path).text` (`agents-plugin-tool/internal/wsdashboard/assets/mention.js:15-35`, mirroring `attachExplorerPath` at `dashboard-composer-images.js:164-172`, which handles whitespace, backticks, and Windows paths cleanly with code-span fences and needs zero backend wire change or draft blob persistence).
  - *Rejected:* Inventing a custom local-path chip/wire format, which adds parser, draft, and restore complexity and diverges from in-app explorer drop UX.

- **(4328)=ok (Owner-confirmed technical):** **T0 temp binary upload storage, transport, cleanup, read security, and skew guard:** Mirror the `261201-feat-composer-large-text-attachment` T0 contract:
  - Transport uploaded binary file references inside `Entry.Parts` using the fixed metadata tag in (4331) with NO new `wsinbox.Entry` struct field, because `v0.55.8` steer rewrite at `inbox_store.go:54-58,259-291` drops unknown fields.
  - Store blobs under `sessions/<rid>/inbox/attachments/<16hex>-<k>.bin` (owner-only `0700`/`0600` matching `writeAttachments`, sanitized display name, ignored safely by old `SweepAttachments` at `attachments_cleanup.go:118`), enforce the (4333) serialized byte limit, and extend `entryAttachmentNames` (`attachments_cleanup.go:14-35`) for `24h` sweep and `trimDrained`.
  - Serve on `GET /s/<rid>/attachment/<name>` (`agents-plugin-tool/internal/wsdashboard/attachment_route.go:28-67`) with `Content-Type: application/octet-stream`, `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, and `Content-Security-Policy: default-src 'none'; sandbox` under existing loopback/LAN-token auth.
  - Echo `"files": len(resolvedFiles)` on `POST /s/<rid>/message` with page-side skew cancel/return mirroring `textFiles` (`inbox_routes.go:801`, `dashboard-composer-delivery.js:806-810,924-963`).
  - *Rejected:* Adding a new `wsinbox.Entry` field (violates T0 on `v0.55.8` steer rewrite) or omitting `Content-Disposition: attachment` / sandbox CSP headers.

- **(4329)=ok (Owner-confirmed technical):** **Modular file split & `messageBodyLimit` capacity:** Keep `inbox_routes.go` (`39,734 B`, only `1,226 B` under the `40 KiB` soft limit in `agents-plugin-tool/internal/mcp/git_merge_size.go:14-18`), `dashboard-composer-delivery.js` (`53,328 B`), and `dashboard-drafts.js` (`136,810 B`) from bloating by placing new Go binary-file decoding/storage in new files (`internal/wsinbox/binfile.go`, `internal/wsdashboard/inbox_files.go`) and new FE logic in `agents-plugin-tool/frontend/src/` + a dedicated classic fragment (`assets/dashboard-composer-binfiles.js`) with minimal wiring in existing files. Verify and keep `messageBodyLimit` (`inbox_routes.go:85`), already scaled so up to `8` shared-pool attachments (images + `textFiles` + binary files, `10 MiB` each, base64-encoded plus JSON framing) do not hit HTTP 413.
  - *Rejected:* Growing `inbox_routes.go` past `40 KiB` or leaving `messageBodyLimit` under-provisioned.

- **(4331) Binary wire and cancel grammar (technical).** Pin one contract for both phases, following `inbox_routes.go:147-162,627-670,873-905`. Send `files: [{name, data, n}]` with standard base64 and `fileRefs: [{ref, name, n}]` with a session-local basename. Require unique file numbers 1–9999 across both arrays, each paired with `[File #n]` in prose outside opaque blocks. Keep the file sequence independent of image and text numbers.
  - Serialize one fixed-order, bodyless `<file id="#n" bytes="B"[ name="…"] path="…"/>` per file in Parts. Brackets denote the optional name attribute. Use decimal byte size, `CleanTextFileName` on the supplied label (omit if empty), and the daemon's absolute attachment path with the same attribute restrictions as `TextFileBlock`. Leave malformed or truncated tags literal. Cancel returns the tag in `heldAnswer.text`. Recover the ref from the validated path and retain the marker for re-send.
  - Rejected: independent cancel fields and a variable tag layout. They duplicate the reference or leave the Go and TypeScript parsers without a common fixture.

- **(4330)=a (Owner-confirmed policy).** Keep the existing images/text `accept` hint on `#cfile`. Users can choose “All Files” where the picker offers it. Classify every selected file just like a drop.
  - Rejected: removing the default picker hint, which changes the existing picker experience.

- **(4332)=c (Owner-confirmed policy).** For non-image drops and picks within the read limit, treat a NUL byte anywhere as binary even when the bytes decode as UTF-8. Use the same bounded reads. Files over 10 MiB always take the zero-read branch. Plain paste is unchanged.
  - Rejected: keeping NUL-containing UTF-8 files as text or checking only the first 64 KiB. The latter makes classification depend on the byte position.

- **(4333) Binary tag budget (technical).** Reserve 4096 bytes per binary upload or ref in the 64 KiB text budget, including its two-byte separator. Match `TextFileBlockReserve` in `wsinbox/textfile.go` and `TEXTFILE_BLOCK_RESERVE` in `frontend/src/textfile.ts`. Reject a serialized tag larger than 4094 bytes and clean up newly written files on refusal. Count binary uploads and refs with existing files in `planSendTextBudget` before overflow promotion. Local mentions consume prose bytes only.
  - Rejected: estimating serialized sizes on the page. The daemon generates the absolute path and metadata after submission.

- **(4334) Directory and read failures (technical).** Report the existing read error in either mode for directories or failed reads. A resolved path alone cannot distinguish an unreadable candidate from a directory.
  - Rejected: attaching a path after a read failure. That bypasses classification and can insert a directory where the user expected a file.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Preserved existing paths:**
  - In-app explorer drag-and-drop (`EXPLORER-DROP` at `dashboard-composer-images.js:445-475`) stays untouched.
  - PNG, JPEG, GIF, and WebP image drop/paste (`IMG_TYPES`, `dashboard-composer-images.js:234-253`) and NUL-free UTF-8 text drop/pick plus all existing plain text paste behavior (`<textref>` `<= 4 KiB` and `<textfile>` `> 4 KiB` up to `10 MiB`, `dashboard-composer-textfiles.js:95-125`) stay unchanged.
  - Hidden multi-file picker `#cfile` (`dashboard.tmpl:61`) routes through `addFiles` (`dashboard-composer-textfiles.js:358-364`), so non-image files picked explicitly via "All Files" where available follow the same classification pipeline.
- **Local-only top-window relay (4326).** Require the local composer document's `data-sysopen="1"` (`access.go:316-317`, `dashboard.tmpl:33`) and an eligible session page outside the login gate. Guard access to the same-origin top window, which may be the page itself. Check `WsDesktopCaps.forWindow(window.top).has("folder-drop.v1")` and a callable `window.top.werkschaftFolderDrop.pathFor` there. Pass the original File directly. Never copy bridge globals into the child. Cross-origin or unavailable access, disabled capability, exceptions and empty or non-absolute results all take the bounded fallback below.
- **OOM-safe classification & memory bound (`ai-docs/manuals/performance.md`):**
  - In `addFiles` / non-image classification, check local-path eligibility (`data-sysopen` + desktop path bridge) and `f.size` **before** calling `readBlobBytes(f)` or `decodeUtf8Fatal`:
    - When `f.size > 10 MiB` (`TEXTFILE_MAX_BYTES`): never read file bytes into JS memory. If local-path eligible with a non-empty resolved path, attach the local path immediately (O(1) memory for a `200 MB` `.zip` or archive); otherwise refuse with the `10 MiB` size error.
    - When `f.size <= 10 MiB`: fast-probe a bounded head slice (`f.slice(0, 64 KiB)`, checking for NUL `0x00` or invalid UTF-8 outside at most `3` trailing incomplete multibyte bytes when `f.size > 64 KiB`) before checking the full `<= 10 MiB` buffer for NUL and running `decodeUtf8Fatal`. A NUL at any offset or invalid UTF-8 takes the local path when eligible with a resolved path, otherwise the binary blob fallback. Only NUL-free valid UTF-8 keeps the existing `<textref>`/`<textfile>` path.
  - Reject recognized directories before routing. On probe or full-read failure report a read error per (4334), with no path insertion or upload. Retain zero byte reads above 10 MiB.
- **Stale-path handling in local-path mode:**
  - The daemon does not pre-stat attached/pasted local paths at send time (matching `@` mentions); the agent's read tool reports missing or deleted files cleanly.
- **Opaque tag precedence & server-authoritative metadata:**
  - Temp binary tag parsing/stripping must be opaque alongside `<textref>` and `<textfile>` in `wsinbox` (`Normalize`, `walkSelections`, `ParseSelections`, `Excerpt`, `ParseUserCommands`), server SSR (`pageview_inbox.go`, `mailbox_badge.go`), and client JS (`capsules.js`, `frontend/src/`), and must enforce the `wsinbox.MaxImages` (`8`) shared attachment slot cap across images, `textFiles`, and binary files.
  - Server computes byte size from decoded bytes or the opened regular file on re-send and sanitizes the supplied display name per (4331); page-supplied paths or tags outside `sessions/<rid>/inbox/attachments/` never hydrate as attachments.
- **Drafts, cancel/restore, and outbox:**
  - Pending temp binary blobs persist in IndexedDB (`ws.dashboard.recovery`, `dashboard-drafts.js:852-861,909-929,1054-1061`), with metadata-only `localStorage` projection, `WsRail.emptyDraft` accounting, missing-blob reporting on restore, outbox base64 stripping, and `heldAnswer` (`inbox_routes.go:873-905`) / `dashboard-composer-restore.js:129-131` cancel round-trip back to ref tiles.
- **Asset registration, i18n, CSS, and merge-size guardrails:**
  - Any new classic script fragment (e.g. `dashboard-composer-binfiles.js`) must be registered in `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles`) and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`TestDashboardAssetSourceAssembly`), with generated TS modules checked via `agents-plugin-tool/frontend/build.mjs` and `agents-plugin-tool/scripts/generate-package-assets.py`.
  - Add any new UI strings (e.g. binary file chip title/remove/error/skew notice) across all `11` locale tables in `agents-plugin-tool/internal/wsi18n/tables/` without adding new `:has()` selectors or CSS class collisions (`TestCSSClassesDoNotCollideAcrossModules`).
  - Keep `inbox_routes.go` and other near-threshold files below the `40 KiB` soft limit (`git_merge_size.go:14-18`).
- **Testing & verification rules:**
  - Follow `ai-docs/manuals/testing.md` (unified wait criteria: `wstestutil.Wait*`, no raw `time.Sleep`/`time.After`/positive `WaitFor`; OS/CI parity via `TestWindowsTestStaticGuards`; no `node`/`esbuild` outside `//go:build browser`).
  - Follow `ai-docs/manuals/frontend-authoring.md` fast-verification-first policy: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `internal/frontendcontract`, fast untagged `go test` / targeted `-run` unit tests via `ws/exec.locked` using `exec.lock_profiles`; never run unfiltered `go test -tags browser` sweeps.
  - **Out of scope:** Changing PNG/JPEG/GIF/WebP or NUL-free UTF-8 `<textref>`/`<textfile>` semantics, server-side binary content inspection (PDF/ZIP/Office text extraction), or in-place binary editing.

## Prior Art

- File-backed `<textfile>` T0 transport, cleanup, skew guard, and lazy client/SSR parity: `ai-docs/tickets/.done/261201-feat-composer-large-text-attachment.md`, `agents-plugin-tool/internal/wsinbox/textfile.go`, `agents-plugin-tool/internal/wsinbox/attachments_cleanup.go`, `agents-plugin-tool/internal/wsdashboard/attachment_route.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-textfiles.js`, `agents-plugin-tool/frontend/src/textfile.ts`.
- Explorer path drop `@path` insertion: `attachExplorerPath` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-images.js:164-172`) and `wsMention.mentionParts` (`agents-plugin-tool/internal/wsdashboard/assets/mention.js:15-35`).
- Electron folder-drop bridge and capability declaration: `installFolderDrop` (`agents-plugin-tool/desktop/electron/preload.cjs:452-461`), `WsDesktopCaps.has("folder-drop.v1")` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-desktop-caps.js:23,62-68`), and `WsDesktopCaps.forWindow` (`dashboard-desktop-caps.js`).

## Prior Decisions

- 261107-feat-ws-dashboard-composer-image-attach (2026-11-07, Decisions, Result 0801c68dc) requires upload on send, session-confined refs on cancel, removal of newly written files on refusal, and retention while any record references the file. Current sends no longer merge (`inbox_routes.go:674-677,800`).
- 261201-feat-composer-large-text-attachment (2026-12-01, Decisions, Results 4caabd41 and a10f9dfc) establishes the shared picker (1967), opaque tags in Parts, per-block byte budgeting, shared slots, draft blobs and skew recovery.
- a955edfea3 (commit) lowered the inline/file split to 4 KiB while preserving the 64 KiB message cap and preview slice (`dashboard-composer-textrefs.js:10`).

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `internal/wsinbox`, `internal/wsdashboard`, `internal/wsi18n`, `frontend/src`, `desktop/test/acceptance` |
| scope.surface | cross-module | `messageRequest`, attachment storage/route, `Entry.Parts` tag grammar, `WsDesktopCaps` / existing top-window path bridge, 11 locale tables |
| scope.new_public_symbol | yes | new `wsinbox` binary attachment validator/tag helpers and TS pure module helpers |
| scope.new_type_contract | yes | `messageRequest` binary upload/ref fields, 200 `"files"` echo, `<file>` tag in `Parts`, same-origin synchronous file-path relay |
| scope.test_surface | new-files | Go unit/route tests, TS unit tests, `node --test` composer/draft tests, and a real Electron drop test under `desktop/test/acceptance/` |
| complexity.reuse_points | confirmed | `writeAttachments`, `SweepAttachments`, `handleAttachment`, `wsMention.mentionParts`, `WsDesktopCaps`, `installFolderDrop`, IndexedDB draft store |
| complexity.side_effect_risk | high | send/cancel/steer paths, attachment sweep deletion safety, `messageBodyLimit`, IndexedDB draft recovery, same-origin frame boundary |
| risk.correctness | high | `> 10 MiB` zero-read OOM prevention, NUL and UTF-8 classification, shared `8`-slot accounting, opaque tag parsing across Go/SSR/JS |
| risk.fit | moderate | passing disk-backed Files across Electron frames with unchanged preload isolation, keeping `inbox_routes.go` under `40 KiB` |
| risk.test | moderate | `node --test` / `vm` harnesses for IndexedDB, `Blob.slice`, Electron `webUtils.getPathForFile`, and `ws/exec.locked` Go unit/route verification |
| risk.security_or_contract | high | `Content-Disposition: attachment` + sandbox CSP on `.bin` route, `data-sysopen` + bridge dual-gate, T0 compatibility with `v0.55.8` |

## Phases

### Phase 1: Daemon Binary Attachment Storage, Tag Transport, Cleanup, Route, and Body Limit

Implements the backend contracts in (4328), (4329), (4331) and (4333). The current `messageBodyLimit` already includes eight base64-encoded 10 MiB payloads plus `inboxBodyLimit` and `webBodyAllowance` (`inbox_routes.go:66-85`). The separate body check, count check and command refusal at `:480-490,552` know only images and text files.

- Implement binary attachment validation, naming (`<16hex>-<k>.bin`), sanitized display name handling, and T0 `Entry.Parts` `<file ...>` tag serialization/parsing/opaque stripping in `internal/wsinbox/binfile.go` (avoiding `wsinbox.Entry` struct additions) and extend `entryAttachmentNames` / `SweepAttachments` / `trimDrained` (`attachments_cleanup.go`).
- Implement `files` / `fileRefs` decoding per (4331), shared `wsinbox.MaxImages` (`8`) slot enforcement across images + `textFiles` + binary files, `[File #n]` marker pairing, `"files"` response echo, `heldAnswer` integration, and the existing body-size and slash-command gates in `internal/wsdashboard/inbox_files.go` with minimal `inbox_routes.go` wiring.
- Serve `.bin` attachments on `GET /s/<rid>/attachment/<name>` (`attachment_route.go`) with `Content-Type: application/octet-stream`, `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'; sandbox`, `Referrer-Policy: no-referrer`, and `Cache-Control: no-cache`, plus Go SSR hydration parity (`pageview_inbox.go`, `mailbox_badge.go`).
- Verify via `ws/exec.locked` using `exec.lock_profiles` with focused Go unit/route tests covering the exact (4331) fixture, missing and duplicate numbers, malformed tags, 4094/4095-byte tag boundaries and refusal cleanup, opaque stripping across `Normalize`/`ParseSelections`/`Excerpt`, `<= 10 MiB` acceptance and `> 10 MiB` HTTP 413, shared `8`-slot overflow across images/text/binary, `messageBodyLimit` with `8 × 10 MiB` base64 payloads, binary-only requests above the text-only limit, slash-command refusal for uploads and refs, cleanup/sweep/drained-trim retention, steer preservation, cancel round-trip, and attachment download/CSP headers and `404` on invalid names.

### Result (0023213725) - 2026-12-17

- The daemon validates `files` and `fileRefs`, pairs markers with attachments, echoes accepted files and enforces eight shared slots and 10 MiB per upload. The existing body limit accepts eight full-size uploads. Extracting the handlers into `inbox_files.go` kept `inbox_routes.go` at 32,696 bytes.
- Binary tags travel in `Entry.Parts` under the T0 contract in (4328). A v0.55.8 steer rewrite retains this field. The implementation covers opaque parsing, cancel and resend, held and delivered rendering, session-scoped access, sandboxed downloads, cache guards, sweep and trim.
- Focused Go checks covered malformed tags, limits, refusal cleanup, command restrictions, steer, cancel, retention and download headers. At `99abfd0b96`, 600 tests and subtests passed across wsinbox, wsdashboard, mcp, wstestutil, wsi18n and frontendcontract, including `TestBinFileFullCapacity` with eight 10 MiB uploads.

### Phase 2: Electron Top-Window Path Relay, OOM-Safe Composer Routing, Drafts, and UI

Depends on Phase 1's wire/tag contract and implements (4326), (4327) and (4330)–(4334).

- Implement (4326) in the dashboard composer with a synchronous call to the top-window bridge. Leave Electron window policy, IPC and preloads unchanged. Unit-test File identity, local eligibility, cross-origin access, login, capability denial, empty and throwing bridge results, and fallback paths. Extend the real Electron acceptance setup in `desktop/test/acceptance/window-camera.electron.cjs:223` to drop a disk-backed binary file in the live `iframe.sframe.on` composer and assert the non-empty expected absolute path appears as a mention without upload.
- Add pure TypeScript binary-tag/classification helpers under `agents-plugin-tool/frontend/src/` and composer binary attachment state/UI/preview/upload handling in `assets/dashboard-composer-binfiles.js` (registered in `pages.go` and `asset_source_test.go`), wired cleanly into `dashboard-composer-images.js`, `dashboard-composer-delivery.js`, `dashboard-composer-restore.js`, `dashboard-drafts.js`, `capsules.js`, `dashboard-stream.js`, and `rail.js`.
- Implement the OOM-safe classification pipeline (`IMG_TYPES` -> image; `> 10 MiB` checks `data-sysopen` + path bridge with zero JS byte reads; `<= 10 MiB` probes the head then checks the full buffer for NUL and invalid UTF-8 per (4332) -> NUL-free UTF-8 keeps `<textref>`/`<textfile>`, binary routes to local `@path` attach or temp `.bin` upload fallback), the (4333) binary reserve in `planSendTextBudget`, skew guard (`res.files`), IndexedDB draft/outbox persistence, cancel restore, and 11-locale i18n strings.
- Verify with `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `node --test` under `desktop/test/` and dashboard JS tests (including `> 10 MiB` local-path drop without `arrayBuffer()`, `<= 10 MiB` CP949/binary fallback, retained picker hint and drop/pick parity for NUL at offsets 0, 65535, 65536 and the last byte beyond the probe, valid multibyte UTF-8 across the probe boundary, unchanged plain paste, directory and failed-read refusal with and without a usable local path, mixed text/binary budgets at and one byte past 64 KiB with draft retention on refusal, shared `8`-slot refusal, draft/outbox/cancel round-trips, the same (4331) fixture as Go, cancel-to-`fileRefs` re-send, skew cancel/restore, and top-window relay eligibility), run the real Electron acceptance check above, and perform targeted Go `internal/wsdashboard` / `internal/wsi18n` / `internal/frontendcontract` checks via `ws/exec.locked` using `exec.lock_profiles`.

### Result (df33b76070) - 2026-12-17

- The composer classifies dropped and picked files with bounded reads. Eligible local Electron sessions use the synchronous top-window bridge for absolute path mentions. Binary uploads use numbered chips, shared send budgets, lazy downloads, IndexedDB recovery and the daemon echo check. Electron policy, IPC and preloads are unchanged.
- BIN-1 Option A restores whole messages in queue order. The browser draft records the first deferred ID in `cancelDeferred`. Replay waits for send or clear and checks again after asynchronous work. Removing one of five files leaves the second four-file message queued through reload. Answer `a` stays with the first draft and `b` restores with the second. BIN-2 through BIN-5 preserve literal local outbox tags, restore daemon references, localize file refusals, consolidate shell checks and move UTF-16 marker renumbering into strict TypeScript.
- DRAFT-CAP (4329) keeps the pre-ticket 136,810-byte ceiling. `dashboard-drafts.js` finished at 129,690 bytes.
- At `df33b76070`, the frontend build installed 86 bundles, package asset generation and verification passed, and `npm run --prefix frontend verify` passed 6,788 checks with three optional Chromium skips. Node VM passed 218/218 including voice input and recovery. Targeted Go passed 144 tests and subtests including `TestJSTestwaitRatchet`, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`. All 19 selected browser checks passed including capture cancellation, session swap, newest-answer ordering, outbox, toast and draft recovery. All 11 locales matched 8,378 keys and retained both progress placeholders. No diagnostic warnings were emitted. The build retained one pre-existing size advisory for `remote-chat.mjs`.
- At `99abfd0b96`, 67/67 selected browser checks passed. Desktop passed 766 tests with five native Windows skips on macOS. Real Electron 45.3.2 passed `TestComposerFileDropElectronAcceptance` with the exact absolute mention, zero chips and zero uploads. The dedicated test isolates file drop from the camera suite's native focus prerequisite.
- The lead tracks three reproduced baseline groups separately. BASE-BROWSER covers `TestCompactComposerBrowser`, `TestSessionSwapSafeGateBrowser` and `TestSessionSwapBrowser`. BASE-I18N covers `TestEveryUsedKeyIsInTheEnglishTable` and `TestPlaybookDescriptions` for whiteboard-executor. BASE-BANG covers two shell-history fixtures missing the user origin. Both timed out on the base and passed in isolated corrected copies.
- The lead's independent full reviews covered correctness, fit, tests and performance. R1 reviewed `19f17cbae1..44564e16c1`, R2 reviewed repairs through `99abfd0b96`, and R3 cleared `99abfd0b96..df33b76070` in `7271912a-01-findings.md`. BIN-1 through BIN-5 are resolved with zero Critical or Important findings. Optional Minor follow-ups are a permanent Send variant (BIN-6, independently probed) and clear-helper reuse (BIN-7).
