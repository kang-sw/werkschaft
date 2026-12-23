---
title: "메일 원격 이미지 호스트 중계 프록시, cid 본문 내장 이미지 및 외부 대용량 링크 첨부 보완"
related:
  261221-feat-ext-mail-local-archive-sqlite-and-path-config: archive schema, AttachmentRef, trim, and blob serving
  261221-feat-ext-mail-protocol-triage-html-coauthor-and-demo: mail HTML sanitizer, blocked_images, and protocol contract
  261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs: MailHTMLFrame remote image opt-in and mail reader
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4042700940dcfb27
sage-review-completeness-reviewed: 4042700940dcfb27
completed: 2026-12-23
---

# Mail Remote Image Host Proxy, Inline CID Rendering, and External-Link Attachment Alignment

## Background

Live mail adapter dogfooding on the Mail Extension surfaced three concrete gaps between the host/frontend implementation and real-world email ingestion and viewing:

1. **External-link attachment validator mismatch:** Under prior settled decision `(5473)=a`, external large-file download links are kept as metadata links without downloading payload bytes. `wschat` mail archive ingestion (`importAttachment`) already accepts link-only `{"external_link": true, "url": "..."}` entries, but `wschat` `cache/upsert` schema validation runs first and unconditionally demands non-empty `ext_ref`, `filename`, `mime`, and integer `size_bytes` on every `attachments[]` item, rejecting link-only entries with `-32602` and tripping the mail ingest cursor fence.
2. **Blocked remote image opt-in fails on almost all real mail servers:** Prior decisions `(5491)` and `(6570)=ok` loaded user-approved remote images directly from the browser via `fetch(..., { mode: "cors", credentials: "omit", redirect: "error" })`. Virtually no real external or corporate mail image host sends `Access-Control-Allow-Origin` for the loopback dashboard origin, and legitimate mail/CDN image URLs commonly use `301`/`302` redirects, causing nearly every user-approved remote image load to fail.
3. **Inline `cid:` images are preserved by sanitization but never displayed:** `wschat` mail HTML sanitization preserves validated `src="cid:..."` references and adapters archive inline parts as local mail archive blobs served by the ownership-checked archive blob route, but `attachments[]` carries no `content_id` field and `MailHTMLFrame` does not resolve `cid:` references into validated `data:` URIs inside the sandboxed `srcdoc` frame.

## Decisions

### 1. Host-side message-bound remote image proxy on explicit user opt-in — `(6836)=a` (Owner 2026-12-23)

Supersedes the browser direct CORS fetch mechanism of `(5491)` / `(6570)=ok` while preserving default-blocked external images, zero automatic external network traffic before user click, and unchanged iframe sandbox/CSP isolation:

- **Endpoint & authorization contract:** Expose an authenticated local host route under the existing `extMailArchiveRoute` surface (`Cache-Control: private, no-store`, `localViewer` loopback gating, same `plugin_id` / `workspace_ext_id` / `ext_msg_id` ownership validation as `handleExtMailArchiveBlob`):
  ```text
  GET /api/ext/chat/mail/archive/remote-images/{image_id}?plugin_id=<id>&workspace_ext_id=<id>&ext_msg_id=<id>
  ```
  - Never accept an arbitrary caller-supplied URL. Resolve the target URL exclusively from the owned archived message's server-recorded `blocked_images_json` entry matching `{image_id}` (returning indistinguishable `404 not_found` for missing/cross-owner messages or unknown `{image_id}`, and `400 invalid_params` for malformed owner/ID parameters).
- **Network, redirect, and SSRF guardrails:**
  - Allow only `http://` and `https://` schemes (normalizing protocol-relative `//host/path` entries recorded in `blocked_images_json` to `https://host/path`).
  - Enforce dial-time IP verification (preventing DNS rebinding) on both the initial connection and every redirect hop: always block loopback (`127.0.0.0/8`, `::1`), unspecified (`0.0.0.0/8`, `::`), link-local / cloud metadata (`169.254.0.0/16`, `fe80::/10`), and multicast/broadcast addresses. Permit public and corporate RFC1918 LAN HTTP(S) destinations recorded in the message's `blocked_images_json` so corporate intranet mail images load cleanly.
  - Follow at most `5` HTTP redirects, re-validating scheme and dial-time IP blocklist on every hop.
  - Use a clean HTTP client that sends no dashboard/browser cookies, no `Authorization` header, and no `Referer` header.
- **Payload validation & response:**
  - Enforce a hard `5 MiB` per-image byte cap (`io.LimitReader`) and `20s` per-request deadline.
  - Validate both upstream response `Content-Type` and sniffed magic bytes against the strict raster-only allowlist (`image/png`, `image/jpeg`, `image/gif`, `image/webp`, `image/avif`); reject `image/svg+xml`, HTML, and any non-raster payload.
  - Return the validated raster bytes with `Content-Type: <validated raster mime>`, `X-Content-Type-Options: nosniff`, and `Cache-Control: private, no-store`.
- **Frontend integration (`MailHTMLFrame` / `mail-reader.ts`):**
  - On explicit user opt-in ("Load remote images"), fetch each distinct `blocked_images` entry via the same-origin host proxy route (using `image_id` plus the message's `plugin_id`, `workspace_ext_id`, `ext_msg_id`) instead of direct external browser CORS `fetch`.
  - Keep existing client-side raster decode verification, `data:image/...;base64,...` injection into matching `data-blocked-image-id` placeholders, document-wide 4-concurrency / 256-placement / 16 MiB-total byte / 32M-total decoded pixel bounds, with 64 distinct URLs per message and 5 MiB / 16M decoded pixels per image (agents-plugin-tool/frontend/src/ext-chat/mail-html-frame.ts#L9-L10, #L102-L130), and abort/dispose cleanup.
  - Keep iframe `sandbox="allow-popups allow-popups-to-escape-sandbox"` (never `allow-same-origin`) and iframe CSP `default-src 'none'; style-src 'unsafe-inline'; img-src blob: data:` completely unchanged.
- **Rejected alternatives:**
  - *Option b (per-message opt-in CSP `img-src https: http:` relaxation in iframe):* Rejected because direct browser requests expose client IP/User-Agent to external image servers and bypass server-side raster MIME and byte-size enforcement.
  - *Option c (keep browser direct CORS fetch):* Rejected because real-world mail image hosts almost never grant CORS to loopback dashboard origins and routinely issue 301/302 redirects, leaving the feature non-functional in practice.

### 2. Relax `external_link` attachment schema validation — `(6837)=ok` (Owner 2026-12-23)

Aligned with `(5473)=a` and existing `wschat` archive import logic (`importAttachment`):

- In `wschat` `cache/upsert` attachment validation, treat an `attachments[]` object with `external_link: true` (or a string HTTP(S) `external_link`) as an external large-file link entry:
  ```json
  {"external_link": true, "url": "https://example.com/download/archive.zip"}
  ```
- Require a valid `http://` or `https://` URL resolved from `url`, `external_url`, or string `external_link`.
- Treat `ext_ref`, `filename`, `mime`, and `size_bytes` as optional for `external_link` entries (still type-checking them whenever provided, so adapters populating legacy fields alongside `external_link: true` continue passing without changes).
- Leave non-external-link attachment validation rules unchanged.

### 3. Inline `cid:` image metadata and local archive auto-rendering — `(6838)=ok` (Owner 2026-12-23)

Aligned with `(5473)=a`, `(5474)=ok`, and existing `mail_html.go` inline CID preservation (`normalizeMailInlineRef`):

- **Additive adapter contract (`attachments[]`):**
  ```json
  {
    "ext_ref": "mailarchive:<64-hex-sha256>",
    "filename": "logo.png",
    "mime": "image/png",
    "size_bytes": 12345,
    "content_id": "image001@example.com"
  }
  ```
  - Adapters emit optional bare `"content_id"` strings stripped of surrounding `<...>` and leading `cid:` prefix, `1..256` bytes, ASCII `[A-Za-z0-9._%+\-@=]`.
  - In `wschat` `cache/upsert` validation, reject only non-string `"content_id"` values with `-32602`. During archive ingestion/normalization, trim outer whitespace, defensively strip optional leading `cid:` (case-insensitive) and enclosing `<...>`, validate against `1..256` bytes and `[A-Za-z0-9._%+\-@=]`, and silently drop invalid/oversized strings rather than failing `cache/upsert` and stalling inbox sync with `-32602`.
- **Persistence & trim preservation (T0/T2-safe, zero DDL):**
  - Add `ContentID string` (`json:"content_id,omitempty"`) to `wsmailarchive.AttachmentRef` with unchanged SQLite DDL and `schema_version`.
  - Mirror normalized `content_id -> sha256` mappings inside `mail_meta_json` (e.g., additive `"inline_cids"` map) when ingesting messages with inline CID attachments, and read/merge that mirror on message projection when an `AttachmentRef` lacks `ContentID` (matching by `sha256`). Because an older binary's `wsmailarchive` `trim` re-marshals `attachments_json` through typed `[]AttachmentRef` without `ContentID` while leaving `mail_meta_json` untouched, reopening with the new binary deterministically recovers `content_id` for untouched inline attachments.
- **Duplicate and case-colliding CIDs — `(6839)` (technical):**
  - Exact duplicates are settled once, at ingest: the first attachment in `attachments[]` order keeps the normalized token, and every later attachment repeating that exact token is stored without `ContentID`. Stored tokens are therefore unique per message, and the `inline_cids` map holds the same set as `attachments_json` with nothing lost.
  - Case-insensitive fallback: resolve only when all stored tokens matching case-insensitively name one distinct `sha256`; otherwise leave the reference inert. Example: `Logo`→A and `LOGO`→B leave `cid:logo` inert, while `Logo`→A followed by a second `Logo`→B resolves both `cid:Logo` and `cid:logo` to A.
  - Mirror recovery: for each `sha256`, assign the mirrored tokens that no `AttachmentRef` already carries, in lexicographic order, one per ref of that `sha256` lacking `ContentID`, in attachment order. A ref with no unassigned token stays without `ContentID`, so later exact duplicates are never revived.
  - With the same surviving attachments, every `cid:` reference resolves the same before and after an old-binary trim rewrite.
  - Rejected: last-wins or guessing among case-colliding candidates, because the image shown would depend on map order or could be the wrong one; keeping later duplicates' tokens in `attachments_json`, because the map cannot hold them and recovery would then resolve differently.
- **Projection & frontend auto-rendering:**
  - Project `content_id` (alongside `sha256`, `mime`, `size_bytes`) on archived mail message attachment responses.
  - In the host document (`mail-reader.ts` / `MailHTMLFrame`), automatically resolve sanitized `src="cid:<token>"` references in the rendered message HTML against that message's own archived attachments carrying `content_id` + `sha256`:
    - Apply RFC 2392 percent-decoding (e.g. `%40` -> `@`, graceful fallback on literal `%`), matching exact normalized token first and case-insensitive fallback second.
    - Fetch bytes from the existing ownership-checked local archive route `GET /api/ext/chat/mail/archive/blobs/{sha256}?plugin_id=...&workspace_ext_id=...&ext_msg_id=...` (never from inside `srcdoc`), apply the same raster MIME/size/pixel/placement bounds, and inject validated `data:image/...;base64,...` into matching sanitized `src="cid:..."` elements.
    - Render inline `cid:` images automatically without requiring the "Load remote images" opt-in (zero external network traffic); keep missing/unknown CIDs inert; keep iframe `sandbox` and CSP unchanged.

### 4. Compatibility Tiers (`AGENTS.md` `### Compatibility Tiers`)

- `external_link: true` validation relaxation in `wschat/schema.go`: **T0 transparent** (old binary rejected link-only payloads; new binary accepts both link-only and full legacy payloads).
- Message-bound remote image proxy route `GET /api/ext/chat/mail/archive/remote-images/{image_id}`: **T0 transparent** (additive local dashboard HTTP route; old binary simply does not serve it).
- Additive `content_id` in `attachments[]` / `wsmailarchive.AttachmentRef` + `mail_meta_json` `inline_cids` mirror: **T0 transparent** on normal read/write paths without old-binary trim, and **T2 recoverable overwrite** across old-binary `wsmailarchive` `trim` (old binary's typed `[]AttachmentRef` drops `content_id` on `attachments_json` rewrite, while untouched `mail_meta_json` retains `inline_cids` so reopening with the new binary recovers `content_id` for surviving blobs without data loss). No `schema_version` bump and no T3 boundary required.
- Record source-backed scenario-sheet row(s) for these surfaces in `ai-docs/manuals/release-compatibility.md`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Zero SQLite DDL changes:** Keep `wsmailarchive` and `wschat` `schema_version` unchanged; persist `content_id` and `inline_cids` purely in existing JSON columns (`attachments_json` and `mail_meta_json`).
- **Iframe isolation invariant:** Never add `allow-same-origin` or `allow-scripts` to `MailHTMLFrame`'s `sandbox`, never relax `default-src 'none'; style-src 'unsafe-inline'; img-src blob: data:`, and never place raw host archive URLs directly inside `srcdoc`.
- **No arbitrary URL proxy:** The remote-image proxy endpoint must never accept a raw URL from the request; it resolves target URLs solely from the authenticated, owned message's stored `blocked_images_json` by `image_id`.
- **Unified test wait criteria (`ai-docs/manuals/testing.md` & `ai-docs/manuals/frontend-authoring.md`):** No new `time.Sleep`, raw timers/tickers, `context.WithTimeout` outside permitted short-timeout helpers, or fixed JS/Playwright sleeps or timeout literals; `TestTestwaitRatchet`, `TestJSTestwaitRatchet`, and `TestWindowsTestStaticGuards` must pass.
- **Fast frontend verification policy:** Run `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py --check`, `internal/frontendcontract`, and targeted Go unit tests; do not run unfiltered `go test -tags browser ./internal/wsdashboard`.
- **Corporate AV file-I/O discipline:** Keep remote image proxying strictly in-memory bounded by `5 MiB` per image (no temporary disk files per fetched image).

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/ext_mail_archive_routes.go` (`extMailArchiveRoute`, `handleExtMailArchiveBlob`, `extMailArchiveWriteError`) — exact route wrapper, loopback gating, owner validation, and indistinguishable `404` authorization pattern to mirror for the remote-image proxy route.
- `agents-plugin-tool/internal/wschat/mail_archive.go` (`importAttachment`, `strippedMailMetaJSON`, `BlockedImagesJSON`) and `agents-plugin-tool/internal/wschat/mail_html.go` (`normalizeMailInlineRef`, `classifyMailImageURL`, `BlockedImage`) — existing archive ingest, CID token alphabet (`[A-Za-z0-9._%+\-@=]`, `<= 256` bytes), and blocked-image sanitization.
- `agents-plugin-tool/internal/wsmailarchive/message.go` (`AttachmentRef`, `Message`) and `agents-plugin-tool/internal/wsmailarchive/trim.go` — archive persistence and trim rewrite path.
- `agents-plugin-tool/frontend/src/ext-chat/mail-html-frame.ts` and `mail-reader.ts` — existing sandboxed `srcdoc` frame, raster decode/cap enforcement, `data-blocked-image-id` injection, and abort/dispose lifecycle.

- Verified source anchors: attachment validation is unconditional in agents-plugin-tool/internal/wschat/schema.go#L262-L280; external-link archive import returns without downloading in agents-plugin-tool/internal/wschat/mail_archive.go#L856-L877.
- CID alphabet and 256-byte ceiling: agents-plugin-tool/internal/wschat/mail_html.go#L497-L523. Current AttachmentRef has no ContentID: agents-plugin-tool/internal/wsmailarchive/message.go#L39-L48.
- Current trim marshals surviving typed AttachmentRef values and updates attachments_json without changing mail_meta_json: agents-plugin-tool/internal/wsmailarchive/trim.go#L607-L647. Recovery from the proposed inline_cids mirror remains implementation work.
- Current browser fetch refuses redirects and uses CORS with omitted credentials: agents-plugin-tool/frontend/src/ext-chat/mail-html-frame.ts#L186-L196; sandbox/CSP constants: #L6-L7. Existing archive registration has no remote-images route: agents-plugin-tool/internal/wsdashboard/ext_mail_archive_routes.go#L27-L35.

## Prior Decisions

- 05d688793c (2026-12-22, commit): "Aggregate bytes and pixels must cover loading and retained images across all open" — bearing: constrains
- 13d9417 (2026-12-22, commit): "owner approved transferring opaque sandbox raster data only, with the exact iframe sandbox and CSP values unchanged" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 spans wschat/schema.go, wschat/mail_archive.go, wsmailarchive/message.go, wsmailarchive/trim.go, wsdashboard/ext_mail_archive_routes.go and frontend/src/ext-chat/mail-html-frame.ts under agents-plugin-tool/. |
| scope.surface | cross-module | Adapter cache/upsert attachments, archive JSON, dashboard HTTP and frontend consumers change together. |
| scope.new_public_symbol | yes | Planned exported wsmailarchive.AttachmentRef.ContentID; message-bound remote-images HTTP route. |
| scope.new_type_contract | yes | Optional attachments[].content_id and AttachmentRef.ContentID; additive inline_cids metadata mirror. |
| scope.test_surface | existing | Existing frontend/src/ext-chat/mail-html-frame.test.ts; extend Go package tests for wschat, wsmailarchive and wsdashboard. |
| complexity.reuse_points | confirmed | extMailArchiveRoute and handleExtMailArchiveBlob in agents-plugin-tool/internal/wsdashboard/ext_mail_archive_routes.go#L37-L68 and #L142-L192; rasterInfo and imageBudget in frontend/src/ext-chat/mail-html-frame.ts#L75-L130. |
| complexity.side_effect_risk | high | Opt-in now initiates host network requests, including allowed private LAN destinations; archive JSON writes gain recovery metadata. |
| risk.correctness | high | CID normalization, trim recovery and shared in-flight byte/pixel accounting cross backend and frontend boundaries. |
| risk.fit | moderate | Existing route wrapper and loader are reusable, but a hardened dialer and metadata recovery need integration. |
| risk.test | high | Deterministic redirect and dial-time address tests plus old-binary trim simulation and frontend lifecycle tests are required. |
| risk.security_or_contract | high | Host-side fetch expands network reach; owner checks, redirect validation and unchanged sandbox/CSP are mandatory. |

## Phases

### Phase 1: Host Proxy, Inline CID Pipeline, and External-Link Validation

Implement all three settled fixes end-to-end across `wschat`, `wsmailarchive`, `wsdashboard`, and `frontend/src/ext-chat`, plus `release-compatibility.md` documentation and comprehensive Go + TypeScript tests:

1. **External-link attachment schema alignment (`internal/wschat/schema.go`):**
   - Relax `attachments[]` validation when `external_link: true` or string HTTP(S) `external_link` is present: validate a valid `http://`/`https://` URL (`url`, `external_url`, or string `external_link`) and make `ext_ref`, `filename`, `mime`, and `size_bytes` optional (type-checked if present).
   - Keep existing validation strict for non-external-link attachments.
   - Add unit tests covering link-only payloads, legacy-fields-plus-`external_link` payloads, invalid/non-HTTP(S) URLs (e.g., `javascript:`, `file:`, missing URL), and non-external attachments missing required fields.

2. **Inline `cid:` metadata, T2 trim recovery, and local archive auto-rendering (`wschat`, `wsmailarchive`, `frontend/src/ext-chat`):**
   - Accept optional string `"content_id"` in `wschat/schema.go` (reject non-string with `-32602`).
   - Normalize `content_id` in `wschat/mail_archive.go` (trim, strip optional `cid:` and `<...>`, keep only `1..256`-byte `[A-Za-z0-9._%+\-@=]` tokens; silently drop invalid strings without failing ingest).
   - Add `ContentID string` (`json:"content_id,omitempty"`) to `wsmailarchive.AttachmentRef`, mirror `inline_cids` (`content_id -> sha256`) into `mail_meta_json` on archive write, preserve `ContentID` across `wsmailarchive` `trim`, and recover missing `ContentID` from `mail_meta_json` `inline_cids` on read/projection (for surviving blobs whose `attachments_json` was rewritten by an older binary's trim).
   - Project `content_id` + `sha256` on archived mail message attachment responses.
   - Extend `mail-reader.ts` / `MailHTMLFrame` to automatically resolve sanitized `src="cid:..."` elements via the existing ownership-checked `/api/ext/chat/mail/archive/blobs/{sha256}` route (RFC 2392 `%XX` percent-decoding, exact-then-case-insensitive match, raster MIME/size/pixel/placement bounds, `data:` URI injection inside unchanged `srcdoc` CSP, abort/dispose cleanup, inert fallback for missing/non-raster/unowned CIDs).
   - Add Go unit tests covering normalization, non-string `-32602`, invalid-string silent drop, trim preservation, and simulated old-binary trim rewrite recovery from `mail_meta_json`; add frontend unit tests covering `cid:` auto-rendering, RFC 2392 `%40` decoding, case-insensitive fallback, first-wins duplicate and inert ambiguous case-colliding CIDs, non-raster/SVG rejection, and abort/dispose cleanup. The Go tests also cover several CIDs sharing one `sha256`, exact duplicates (same and different `sha256`) keeping only the first token, and case-colliding tokens, asserting that projected `content_id` values yield the same `cid:` resolution before and after the simulated old-binary trim.

3. **Message-bound host remote-image proxy (`internal/wsdashboard`, `frontend/src/ext-chat`):**
   - Register `GET /api/ext/chat/mail/archive/remote-images/{image_id}` via `extMailArchiveRoute`, requiring `plugin_id`, `workspace_ext_id`, and `ext_msg_id` query parameters and validating message ownership identically to `handleExtMailArchiveBlob`.
   - Look up `{image_id}` in the owned archived message's `blocked_images_json`; normalize protocol-relative `//host/path` to `https://host/path`; reject missing/unowned messages or unknown `image_id` with indistinguishable `404 not_found`.
   - Fetch upstream via a dedicated hardened `http.Client` with dial-time IP guard (blocking loopback, unspecified, link-local/metadata, multicast/broadcast on initial dial and every hop; allowing public & corporate RFC1918 LAN HTTP(S)), max 5 redirects, no cookies/`Authorization`/`Referer`, `20s` timeout, `5 MiB` body cap, and strict raster-only sniff+header allowlist (`image/png`, `image/jpeg`, `image/gif`, `image/webp`, `image/avif`; rejecting `image/svg+xml` and non-raster responses).
   - Return validated bytes with `Content-Type: <validated raster mime>`, `X-Content-Type-Options: nosniff`, and `Cache-Control: private, no-store`.
   - Update `MailHTMLFrame` / `mail-reader.ts` opt-in remote image loading to fetch via the local host proxy route by `image_id` instead of external browser CORS `fetch`, preserving all existing concurrency/byte/pixel/placement caps, error feedback, abort/dispose handling, and unchanged `sandbox`/CSP.
   - Add Go unit tests (with injectable dialer/test HTTP server so tests run deterministically offline without live internet and without hitting loopback-block bypass shortcuts in production) covering: valid PNG/JPEG/WebP/AVIF fetch, 301/302 redirect following up to 5 hops and rejecting >5 hops, redirect-to-loopback/link-local SSRF rejection, dial-time loopback/link-local/unspecified rejection, RFC1918 private LAN acceptance (under test dialer), SVG/HTML rejection, >5 MiB truncation/rejection, stripped Cookie/Authorization/Referer headers, cross-owner/unknown `image_id` indistinguishable `404`, and protocol-relative `//` normalization. Add frontend unit tests verifying opt-in calls the host proxy endpoint with expected query params and injects validated `data:` URIs under unchanged CSP.

4. **Compatibility documentation & verification:**
   - Append source-backed scenario-sheet row(s) in `ai-docs/manuals/release-compatibility.md` documenting the T0/T2 verdicts for `external_link` relaxation, the new remote-image proxy route, and `content_id` + `mail_meta_json` recovery across old-binary trim.
   - Verify with:
     - `go test ./internal/wschat/... ./internal/wsmailarchive/... ./internal/wsdashboard/... ./internal/frontendcontract/...` (plus static wait/OS parity guards `TestTestwaitRatchet`, `TestJSTestwaitRatchet`, `TestWindowsTestStaticGuards`).
     - `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `python scripts/generate-package-assets.py --check`.

### Result (4c5bd68a4a) - 2026-12-23

- The mail reader resolves inline CIDs through owned archive blobs on activation. Remote images load only after opt-in, through the local message and image ID route. Both paths share the existing image limits, keep the iframe sandbox and CSP intact, and release claims on suspension. The proxy checks the actual address on each dial, strips ambient credentials, and validates raster type and size in memory.
- Link-only HTTP(S) attachments now pass validation. A full legacy attachment can still use its HTTP(S) `ext_ref` as the sole target, preserving `internal/wschat/mail_archive_test.go:241`. The archive settles normalized CIDs at its write boundary so reuse and direct writes get the same duplicate handling. The metadata mirror restores IDs after older trim rewrites.
- From `agents-plugin-tool/`, the frontend install/build, package asset generation and `--check`, and `npm run --prefix frontend verify` passed (7,674 passed, six browser skips outside mail). All 67 focused mail tests passed. Offline Chromium `TestExtMailUXBrowser/html` and `/archive` passed, including CID display, no direct CDN request, credential isolation, failed-only retry and cancellation.
- Go tests passed for `./internal/wschat/...`, `./internal/wsmailarchive/...`, `./internal/wsdashboard/...` and `./internal/frontendcontract/...`, plus `TestTestwaitRatchet`, `TestJSTestwaitRatchet` and `TestWindowsTestStaticGuards`. The first dashboard run reported a closed rail stream and reached Go's ten-minute package timeout. The rail test passed alone and in the full rerun with `-timeout 30m` (841s initially and 921s after repair, eight opt-in or fixture skips each time). Final checks emitted zero warnings.
- Full independent review covered `ad3b63c431..e7eee21cd7` and the repair `e7eee21cd7..4c5bd68a4a` with four large reviewers per round. The first round identified an Important issue on legacy messages that generated blocked IDs only at read time. Thread detail now saves both sanitizer outputs together if the owner and source still match. Round 2 confirmed the sequential repair. Correctness reported two Important findings, both explicitly deferred by the lead. The other three reviewers reported no blocking issues.
- The lead deferred two cases in `wschat/mail_threads.go:243-255` and `wsmailarchive/blocked_images.go:119-134`. If two readers first open the same legacy row together, the second reader may lose the image button until reopening. If storage fails during that first read (for example, SQLite reports a full disk), the button stays hidden without a diagnostic or retry control. Reopening after storage recovers retries the save. In both cases the sanitized message remains readable and the proxy still requires stored, owned IDs.
- Minor notes remain on naming the shared raster helper and reusing owner-query and image-tag parsing code. The offline proxy tests check TLS attempts and certificate rejection. They do not cover a successful fetch with a trusted TLS certificate.
- Per the parallel merge plan, Home Main will insert this scenario row in `ai-docs/manuals/release-compatibility.md` at merge time. The proposed number follows row 74 at this branch's base.

```text
| 75 | Mail attachments and opt-in images (`261223-feat-ext-mail-remote-image-proxy-cid-and-external-link`, old = `ad3b63c431`) | **T0** for existing adapters, link validation relaxation and the additive local GET. Old validation requires full attachment fields even for metadata links (`wschat/schema.go:262-280`, `wschat/mail_archive.go:868-877` at old). New validation accepts both full legacy HTTP(S) links and link-only entries, projects a boolean and URL for older readers and never downloads attachment links (`wschat/schema.go:523-577`, `wschat/projection.go:325-376`, `wschat/mail_archive.go:792-832,939-959`). New adapters still need full fields on old hosts. Old dashboard bundles opt into direct CORS loads and older hosts lack the proxy (`frontend/src/ext-chat/mail-html-frame.ts:181-192`, `wsdashboard/ext_mail_archive_routes.go:27-35` at old). The new bundle requests a message-bound image ID on the new host (`frontend/src/ext-chat/mail-reader.ts:43`, `frontend/src/ext-chat/mail-images.ts:44-63,309-328`, `frontend/src/ext-chat/mail-html-frame.ts:310-341`, `wsdashboard/ext_mail_archive_routes.go:31,38-44`, `wsdashboard/ext_mail_remote_images.go:74-105`, `wsmailarchive/blocked_images.go:27-70`). When opening legacy threads, the new host can save sanitizer output and image IDs together in existing columns after checking the source row is unchanged (`wschat/mail_threads.go:222-255,296-318`, `wsmailarchive/blocked_images.go:98-141`). Old readers already use both columns (`wschat/mail_threads.go:255-268` at old). On an old host a failed fetch leaves the placeholder inert and changes no data. **T0** for v1 archives without a trim rewrite. Old rows lack optional IDs. New writes add normalized first-wins `content_id` and mirror the mapping in `mail_meta_json` (`wschat/mail_archive.go:897-921`, `wsmailarchive/message.go:39-49,185,256-257`, `wsmailarchive/inline_cids.go:18-110`). Old typed readers ignore the field (`wsmailarchive/message.go:39-48,630-638` at old). | **T2** across old trim. The old writer reserializes surviving typed attachments without IDs and leaves `mail_meta_json` intact (`wsmailarchive/trim.go:520-529,607-647` at old). New reopen restores unassigned tokens in lexical order per surviving SHA, then projects them with the digest (`wsmailarchive/message.go:660-670`, `wsmailarchive/inline_cids.go:118-184`, `wschat/mail_search.go:243-258`, `wschat/mail_threads.go:342-346`). No recovery of deleted blobs or replacement messages lacking metadata. Both stores remain v1 (`wsmailarchive/schema.go:6`, `wsext/cache.go:30`). Tests in `wsmailarchive/inline_cids_test.go:148-300`. |
```
