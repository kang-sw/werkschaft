---
title: "ws/curl 원본 바이너리(raw) 및 바이트 범위(offset/length) 청크 업로드 지원"
related:
  261228-chore-ws-curl-http-auth-guide-and-compat-baseline: companion docs cleanup
  261228-feat-http-auth-generic-interactive-oauth2: companion (generic interactive OAuth2 for resumable API uploads)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: eb1943e6852cbe76
sage-review-completeness-reviewed: eb1943e6852cbe76
promoted: 2026-12-28
completed: 2026-12-29
---

# `ws/curl` Raw Binary (`as: "raw"`) and Byte-Range (`offset`/`length`) Chunked Upload

## Background

`ws/curl` (`agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts:44`, `internal/wsdashboard/curl_types.go:44-65`, `curl_body.go:53-277`) currently supports file uploads only via `files[].as` modes `"multipart"`, `"data_url"`, and `"base64"`, with a whole-file size cap of 100 MiB (`curlFileCap` in `curl_files.go:15-20`, checked against `before.Size()` at `curl_body.go:~186` before reading).

This blocks common resumable-upload APIs (such as Google/YouTube resumable uploads, S3/GCS multipart parts, and GitHub Release asset uploads) that require:
1. Sending raw binary bytes directly as the HTTP request body (not multipart-wrapped or JSON/base64-encoded), and
2. Uploading files larger than 100 MiB in bounded byte-range chunks (`Content-Range: bytes <start>-<end>/<total>`, which `curl_transfer.go:109-123` already allows callers to set).

A lightweight additive `files[].as = "raw"` mode with optional `offset` and `length` (capped at 100 MiB per slice) reuses the existing workspace/grant path checks (`curl_files.go:38-155`), secret redaction (`curl_redact.go`), and preflight-then-send approval architecture (`curl_approval.go:112-224`, `curl_transfer.go:212-222`) without requiring a full disk-to-socket streaming redesign (redirect retries, TOCTOU across retries, streaming approval-hash changes).

## Decisions

- **(10199)=a (drafting direction settled under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`; `ready/` promotion gated on Owner Approval Protocol confirmation) — Draft T0 lightweight `files[].as = "raw"` + `offset`/`length` chunked upload (100 MiB slice cap):**
  - Add `"raw"` to `files[].as` alongside optional `offset` and `length` byte-range fields (effective slice capped at 100 MiB, caller controls `Content-Range` and resumable protocol state).
  - Reuse existing `curl_files.go` path/symlink/hardlink/protected-name/read-grant checks, existing `curl_redact.go` redaction, and existing prepared-bytes approval execution.
  - *Rejected:* Option `b` (full disk-to-socket streaming redesign); Option `c` (dropping raw/chunk upload).
- **(10275)=ok (Owner WB `(10215)=ok`) — Exact `files[].as = "raw"` + `offset` / `length` validation, boundary, MIME, safe-error, and approval-digest contract:**
  - **Shape & exclusivity:** `as: "raw"` permits **exactly one** `files[]` entry and is mutually exclusive with `body`, additional `files[]` entries, `field`, and `placeholder`; optional `mime` is allowed. `offset` and `length` must be non-negative integers and must be explicitly rejected whenever `as != "raw"` (the closed-schema precheck at `internal/mcp/curl.go:321-327` rejects unknown nested keys today; once declared, these fields also need mode-specific payload validation rather than relying on `json.Unmarshal` at `:248`).
  - **Slice cap vs whole-file size:** Enforce the 100 MiB `curlFileCap` (`curl_files.go:15-20`) against the **effective byte-range length**, NOT total file size (`curl_body.go:~186`), reading via seek + `io.LimitReader` with same-file identity/size/mtime verification so files >100 MiB can be uploaded in <=100 MiB chunks.
  - **Boundary semantics:**
    - `offset > fileSize` -> refuse.
    - Explicit `offset + length > fileSize` -> refuse (prevents silently transmitting fewer bytes than the caller's `Content-Range` header declares).
    - Omitted `length` -> read `fileSize - offset`, refusing if that remainder exceeds 100 MiB.
    - Explicit zero-length slice (`length == 0`, or `offset == fileSize` with omitted/`0` length) -> send a deliberate empty body (`ContentLength = 0`, `curl_body.go:277-280`, `curl_transfer.go:277`).
  - **Content-Type without mid-file sniffing:** Do not sniff MIME from arbitrary mid-file chunk bytes; resolve in order: caller `Content-Type` header -> `files[].mime` -> filename extension lookup -> `application/octet-stream`.
  - **Approval digest, facts, & safe errors:** Include `offset` and effective `length` in the per-file approval digest (`curl_body.go:223-224`; request-level digest: `curl_approval.go:207-224`) so approving one byte slice cannot replay another, surface range metadata alongside `FileBytes` in approval facts (`request_approval.go:27-38`, populated at `curl_approval.go:189-197`) if needed (resolved by (10302): keep the existing fact shape, with `FileBytes` equal to effective slice length for raw uploads), and register every new validation error plus the updated mode-list error in `curlSafePayloadErrors` (`curl_host.go:114-172`, `:134`).
  - *Rejected:* Silently clamping `offset + length > fileSize` to EOF; sniffing MIME from arbitrary mid-file chunk bytes.
- **(10276)=ok (Owner WB `(10215)=ok`) — Ticket placement and T0 fail-closed compatibility tier:**
  - Stem `261228-feat-ws-curl-raw-and-byte-range-upload`, standalone actionable `feat` ticket.
  - Compatibility tier **T0** vs `v0.57.1`: additive MCP tool parameters (`files[].as = "raw"`, `files[].offset`, `files[].length`). An older `v0.57.1` daemon refuses `as: "raw"` at the closed-schema enum validation (`internal/mcp/curl.go:321-327`, `tool_arguments.go:323`), before the payload mode check or any request transmission (fails closed cleanly); undeclared `offset`/`length` also fail that schema check. Append a T0 Compat Ledger row in `ai-docs/manuals/release-compatibility.md` (next free row; resolve off-tree reservations at implementation time before assigning a number).
- **(10277)=a (Owner WB `(10216)=a`) — Approval Protocol boundary confirmed; promote to `ready/` immediately for execution via Home Main:**
  - Owner explicitly approved the additive `ws/curl` MCP tool parameters (`raw`/`offset`/`length`), approval-digest/safe-error contract, and immediate `ready/` promotion for execution via Home Main.
  - *Rejected:* Option `b` (parking in `todo/` backlog).

- **(10300) [technical, auto-confirmed from autonomous Sage design finding] — Preserve explicit empty bodies through the transfer layer:** Preserve `http.NoBody` in `curl_transfer.go`'s body-counting and `GetBody` replay paths over relying on `request.ContentLength = 0` alone, because the existing counting wrapper hides the empty-body sentinel. Verify the received zero-length PUT/POST framing. Rejected: treating only the request struct's length as proof of wire framing.
- **(10301) [technical, auto-confirmed from autonomous Sage design finding] — Retain the existing 1450-byte wire-schema cap:** Recover schema space through shorter `@wireDesc` or `@wireOmit` parameter hints while retaining detailed `ws/doc` guidance and the complete raw/range contract, over raising the cap or dropping validation. Rejected: a cap exception; `internal/mcp/tool_schema_size_test.go:17-21` and prior decision `1b8568b627` prescribe the current budget.
- **(10302) [technical, auto-confirmed from autonomous Sage design finding] — Reuse approval byte facts without adding range fact fields:** For raw uploads, `FileBytes` reports effective slice length; the digest binds offset and effective length. Keep the existing fact shape over adding frontend/model/locale surfaces, because (10275) makes separate range metadata conditional and the current fact already counts bytes read. Rejected: new approval range fields in this phase; `curl_body.go:208,281`, `curl_approval.go:194-195`, `frontend/src/http-auth-requests-model.ts:65-73`.
- **(10303) [technical, auto-confirmed from autonomous Sage review finding] — Keep the existing capability-guide note as a deferred follow-up:** Put the post-landing guide mention outside Phase 1 and Verification over making it a completion gate, because the original note says "once landed" and the parallel guide ticket describes only currently shipped modes. Rejected: advertising raw uploads before the implementation lands.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Bound each raw slice to 100 MiB; no unbounded reads.
- Preserve the existing 1450-byte model-visible tool schema cap with no exception (`internal/mcp/tool_schema_size_test.go:17-21`); keep full help in `ws/doc` while fitting wire hints.
- Ledger allocation note from lead (2026-12-28): rows 145–147 are reserved off-tree for Companion, Portable Auto-Updater, and Home Intro. Keep the next-free-row requirement and recheck reservations with the lead at implementation time.
- The capability-guide follow-up is outside Phase 1; publish it only after the raw/range implementation lands.
- Parallel guide/auth tickets remain soft related links. If the guide ticket lands first, rebase and regenerate `tools_generated.go` and `tools_golden.json`, and re-resolve the next free ledger row; it shares those artifacts and `toolsot/22_curl.d.ts`.
- **Strict security parity:** Protected filenames (including `http-auth.json`), hard-link refusal, workspace/read-grant authorization (`curl_files.go:38-155`), forbidden headers (`Host`, `Content-Length`, `Transfer-Encoding` at `curl_transfer.go:109-123`), managed-slot `CheckCaller` (`:124-131`), and body non-echoing in approval facts/audit must apply identically to `as: "raw"`.
- **Single source of truth for MCP schemas:** Edit `internal/mcp/toolsot/22_curl.d.ts`, regenerate `internal/mcp/tools_generated.go` via `go generate ./internal/mcp`, and update `internal/mcp/testdata/tools_golden.json`.

## Prior Art

- MCP schema & decoding: `agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts:3-55`, `server_schemas.go:8`, `tools_generated.go:754`, `testdata/tools_golden.json`, `curl.go:237-282`.
- Payload builder, caps, grants, errors, transfer, approval: `agents-plugin-tool/internal/wsdashboard/curl_types.go:44-65`, `curl_body.go:39-277`, `curl_files.go:15-20,38-155`, `curl_host.go:114-172`, `curl_transfer.go:60,109-131,212-222,277`, `curl_approval.go:112-224`, `curl_redact.go`, `internal/wsagent/curl_approval.go:42,84`.
- Tests: `internal/wsdashboard/curl_body_test.go` (`:140,156`), `curl_files_test.go`, `curl_approval_test.go` (`:338,461`), `curl_host_test.go`; `internal/mcp/curl_test.go:342`, `curl_e2e_test.go`, `curl_approval_e2e_test.go`, `tool_catalog_test.go`, `tool_golden_test.go`.

## Prior Decisions

- de363bdb79 (2026-12-28, commit): "Constraint: a pending, refused, repeated or skipped preflight must leave nothing to send." — bearing: constrains
- 89a54d5309 (2026-12-28, commit): "Constraint: the link comes only from the owner's Settings form or the stored slot." — bearing: constrains
- 261227-feat-ws-curl-async-job-model (2026-12-27, commit): "A lead-bound connection refuses leaf and delegate keys for curl, so a borrowed key cannot act for another conversation." — bearing: constrains
- 261224-feat-ws-curl-domain-auth-store-and-secret-modal (2026-12-26, commit): "Granted reuses curlAccessRecord(), a single-snapshot refactor of curlAccessRefusal" — bearing: supports
- 1b8568b627 (2026-12-24, commit): "Use the existing @wireDesc mechanism to preserve detailed ws/doc guidance while fitting the unchanged 1450-byte schema cap; retain all 11 inputs, bounds, nested schemas, and Tier 2." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names toolsot/22_curl.d.ts, tools_generated.go, curl_types.go, curl_body.go, curl_host.go, curl_approval.go, curl_transfer.go, tests, and release-compatibility.md. |
| scope.surface | cross-module | agents-plugin-tool/internal/mcp/curl.go#L237-L277 decodes CurlRequest; internal/wsdashboard/curl_types.go#L44-L65 defines CurlFile. |
| scope.new_public_symbol | yes | Phase 1 adds exported CurlFile.Offset and CurlFile.Length; agents-plugin-tool/internal/wsdashboard/curl_types.go#L59-L65 has neither field today. |
| scope.new_type_contract | yes | Decision (10275) and Phase 1 extend files[].as and add optional integer offset/length; agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts#L43-L44 contains the current file contract. |
| scope.test_surface | existing | Phase 1 extends existing curl_body_test.go, curl_host_test.go, curl_approval_test.go, curl_transfer_test.go, and internal/mcp curl/catalog/golden/schema-budget tests. |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsdashboard/curl_files.go#L38-L155, curl_body.go#L183-L201, curl_approval.go#L112-L224, curl_transfer.go#L212-L222. |
| complexity.side_effect_risk | moderate | Phase 1 changes bytes sent in outbound HTTP requests; curl_transfer.go#L263-L277 builds the request from the prepared payload. |
| risk.correctness | high | Decision (10275) requires exact EOF and zero-length boundaries and range-bound approval digests; curl_body.go#L183-L224 currently reads whole files and hashes file descriptors/bytes. |
| risk.fit | moderate | Phase 1 spans MCP schemas, Go request decoding, payload preparation, approval digests, and the compatibility ledger; toolsot/22_curl.d.ts and curl_approval.go#L207-L224. |
| risk.test | moderate | Phase 1 adds large-file slice, refusal, MIME, and approval coverage across existing dashboard/MCP fixtures; internal/mcp/tool_golden_test.go#L15-L21 and tool_catalog_test.go#L269 require parity and catalog budgets. |
| risk.security_or_contract | high | Decision (10275) changes file access ranges and exact-request approval identity; curl_files.go#L38-L155 enforces protected names/grants/hard links; curl_host.go#L114-L172 allowlists safe errors. |

## Phases

### Phase 1: Implement `ws/curl` `files[].as = "raw"` and `offset`/`length` Chunked Upload

**Goals:**
1. **MCP schema & Go types (`internal/mcp/toolsot/22_curl.d.ts`, `internal/wsdashboard/curl_types.go`):**
   - Extend `files[]` with `as: "multipart" | "data_url" | "base64" | "raw"` plus optional `offset?: number` (integer >= 0) and `length?: number` (integer >= 0), and matching pointer fields (`Offset *int64`, `Length *int64`) on `CurlFile`.
   - Regenerate `internal/mcp/tools_generated.go` via `go generate ./internal/mcp` and update `internal/mcp/testdata/tools_golden.json` with `WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -run '^TestToolsGoldenParity$'` (module root: `agents-plugin-tool/`; `server_schemas.go:8`, `tool_golden_test.go:11-21`).
   - Update the shipped guidance already in `toolsot/22_curl.d.ts:3,6,43-44` to describe the per-slice cap and raw-mode MIME precedence. Shorten `@wireDesc` or omit wire-only parameter hints as needed to retain the 1450-byte cap, preserving full `ws/doc` help and all fields. Negative ranges must still be refused by payload validation if `minimum: 0` is omitted from the wire schema.
2. **Payload builder, range reading, MIME resolution, safe errors, & empty-body transfer (`curl_body.go`, `curl_host.go`, `curl_transfer.go`):**
   - Implement the `as: "raw"` branch per `(10275)`: single-file exclusivity (rejecting `body`, multiple files, `field`, `placeholder`), rejecting `offset`/`length` on non-`raw` modes, validating `offset >= 0`, `length >= 0`, `offset <= fileSize`, `offset + length <= fileSize`, and `effectiveLength <= curlFileCap` (100 MiB) instead of whole-file `before.Size() <= curlFileCap`.
   - Seek to `offset` and read exactly `effectiveLength` bytes via `io.LimitReader`, retaining same-file/size/mtime rechecks and `CheckOpened` guards, sending deliberate zero-length bodies when `effectiveLength == 0`.
   - Preserve `http.NoBody` when wrapping request bodies for byte counting and in `GetBody` replay (`curl_transfer.go:303-313`), so deliberate zero-length raw PUT/POST bodies retain known-empty HTTP framing. Apply the same preservation to the existing empty string body path.
   - Apply Content-Type precedence (caller `Content-Type` header -> `files[].mime` -> extension lookup -> `application/octet-stream`) without mid-file byte sniffing.
   - Register all new error strings and update the mode-list string in `curlSafePayloadErrors` (`curl_host.go:114-172`).
3. **Approval digest/facts & compatibility ledger (`curl_approval.go`, `curl_body.go`, `release-compatibility.md`):**
   - Include `offset` and effective `length` in the per-file approval digest (`curl_body.go:223-224`; request-level digest: `curl_approval.go:207-224`) so approvals are strictly range-bound; retain the existing facts shape and define `FileBytes` as effective slice length for raw mode per (10302), without echoing raw bytes.
   - Append a T0 Compat Ledger row in `ai-docs/manuals/release-compatibility.md` (next free row).
4. **Tests (`internal/wsdashboard/`, `internal/mcp/`):**
   - Add tests in `curl_body_test.go`, `curl_host_test.go`, and `curl_approval_test.go` covering: raw full-file upload; chunked `offset`/`length` slices from a file larger than 100 MiB (or parameterized cap); `offset > EOF` refusal; `offset + length > EOF` refusal; omitted `length` > 100 MiB refusal; deliberate zero-byte slice (`ContentLength == 0`); `offset`/`length` rejection on `multipart`/`base64`/`data_url`; exclusivity with `body`/multi-file/`field`/`placeholder`; Content-Type precedence without mid-file sniffing; `curlSafePayloadErrors` passthrough; distinct approval digests for distinct `offset`/`length` ranges on the same file; and approval facts asserting `FileBytes == effectiveLength` for raw slices, including a zero-length slice, without adding fact fields.
   - Add negative and fractional `offset`/`length` refusals through the MCP path, a direct payload-builder negative case, and explicit `offset: 0` / `length: 0` presence rejection on every non-raw mode (pointer presence, not only nonzero value).
   - In `curl_transfer_test.go` or the existing HTTP end-to-end fixtures, receive raw PUT/POST requests with `length: 0` and `offset == fileSize`; assert an empty received body, `r.ContentLength == 0`, and empty `r.TransferEncoding`. Cover replay sentinel preservation and regression coverage for `body: ""`.
   - Add/update schema and end-to-end tests in `internal/mcp` (`curl_test.go`, `curl_e2e_test.go`, `curl_approval_e2e_test.go`, `tool_catalog_test.go`, `tool_golden_test.go`).

**Verification:**
- From `agents-plugin-tool/`, targeted Go tests pass: `go test -count=1 ./internal/wsdashboard -run '^TestCurl'` and `go test -count=1 ./internal/mcp -run '^Test(Curl|ToolCatalog|ToolsGolden)'`.
- Run the existing schema-budget gates: `go test -count=1 ./internal/mcp -run '^Test(ListedToolSchemasFitByteCap|AllToolSchemasFitByteCapRatchet)$'`.
- Approval facts retain their existing shape per (10302); the dashboard/MCP approval tests above cover slice byte counts and range-bound digests.

### Result (c6dff1dd9e) - 2026-12-29

- `ws/curl` now accepts one raw file or an exact `offset`/`length` slice. The 100 MiB cap applies to the selected bytes, which are buffered once for replay. Out-of-bounds requests fail before sending. Explicit zero lengths and EOF retain known-empty framing, including replay. Raw content type follows caller header, file MIME, extension, then octet-stream.
- The approval digest includes the effective range and bytes. `FileBytes` uses the slice length with the same facts shape. The T0 entry in compatibility Row 148 records fail-closed behavior against `v0.57.1`. Rows 146–147 remain reserved and 150 is next after the two forward merges.
- Regenerated the MCP schema, tools golden and curl documentation hashes. Full help remains in `ws/doc`. Both schema gates passed with 1,435 bytes for `ws` and 1,439 for `wsflow` against the 1,450-byte cap. The caller manages `Content-Range` and resume state.
- Local verification passed for `go build ./...`, package assets, 107 frontend bundles, 34 tool-generator tests, both static guards, 116 dashboard curl tests, 54 MCP curl/catalog/schema/return-shape tests, and focused race runs (50 dashboard and 37 MCP). The dashboard package passed 4,767 tests with 8 skips. The remaining MCP suite passed 3,868 with 11 skips. Go emitted no warnings. The frontend build and check each flagged the existing gallery and remote-chat bundle sizes.
- Two MCP checks were run separately and also failed with all changed Go sources overlaid from `d3e2e34294be`. `TestVanillaWorkflowModeManualAndContext` exceeded 16,000 bytes on the base (16,386) and the candidate (16,372). `TestAlarmBoardSnapshotNoActivityIO` failed intermittently on the base (4 of 30) and the candidate (3 of 30). Both were reported to the lead outside this ticket.
- Four independent read-only reviews at the large tier of `d3e2e34294be..c6dff1dd9e` found no Critical or Important issues. The lead owns the capability-guide follow-up after landing.

## Follow-ups

- Deferred beyond Phase 1: after implementation lands, coordinate with `261228-chore-ws-curl-http-auth-guide-and-compat-baseline` to update `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md` for `as: "raw"` + `offset`/`length`; if that companion ticket has already closed, return ownership of the follow-up to the lead. Keep shipped docs accurate to merged behavior.
