---
title: "감사 로그 지표 분리(내부 ws/do·이미지·실제 토큰 증감) 및 인코딩 페이로드 접기"
blocked-by:
  261226-bug-audit-call-archive-scan-and-latency-observability: "Shared files (internal/wsdashboard/audit_query.go, audit_routes.go, wsauditstore/read_context.go, dashboard-audit*.js) — land after its full merge so read-side summary and context-lookup edits build on the new bounded scan and RequestPrev index."
related:
  261214-refactor-wsauditstore-metadata-retention-and-timeslice: "Preserves the (3859) T2 boundary by adding only optional Envelope.Meta keys and reusing existing meta.request without changing persisted audit index columns."
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ceddf8f3335741c9
sage-review-completeness-reviewed: ceddf8f3335741c9
promoted: 2026-12-26
completed: 2026-12-27
---

# Separate Audit Metrics and Collapse Encoded Payloads

## Background

A Playground Codex audit (2026-12-26) showed 150 nested `ws/exec.tail` calls (about 9.63M chars) reduced to a short outer text plus 13 `input_image` URLs (about 13.97M chars). The Audit UI headlined a raw `(in+out)/4` estimate and dumped multi-MB Base64 inline, so it looked as if Base64 had flooded the model's `input_text`.

The Owner split the follow-up into two tickets `(8346)`. The first, `261226-bug-ws-do-error-trace-encoded-payload-sanitization` (priority 1, not yet on develop when this was drafted), sanitizes the model-facing `ws/do` error and trace output. That ordering is priority order only, not a hard landing prerequisite: this ticket covers Audit only (capture metadata, separate metrics in query summaries, real token-delta coverage, and collapsing encoded payloads in the UI), and its sole hard `blocked-by:` prerequisite is `261226-bug-audit-call-archive-scan-and-latency-observability` `(9564)`, `(9573)`.

Paths below are relative to `agents-plugin-tool/`. Line numbers are evidence at the drafting HEAD `e034600c4f`; locate code by symbol.

**What is measured today**
- A call row headlines `auEstContextText` (`internal/wsdashboard/assets/dashboard-audit-window.js#L68-L71`, called from `auApplyHydration` at `dashboard-audit.js#L55-L67`, which strips `au-sib`). The real `ctx_before → ctx_after` appears only in the tooltip when an estimate exists. `auTokenGrowthDisplay` (`dashboard-audit-window.js#L43-L58`) already implements the delta and the `·` parallel-sibling rule, but currently has no production caller (only exported as `tokenGrowth` at `dashboard-audit.js#L462` and unit-tested; `frontend-audit.test.js#L741` currently asserts that a parallel sibling shows its own byte estimate).
- Summaries and the event answer report `len(In)`/`len(Out)` (`internal/wsdashboard/audit_query.go#L303`, `#L486`). When the store's configurable 1 MiB default body cap (`internal/wsauditstore/limits.go#L75`, `#L142-L149`) truncated a body, the true size is only in `stored_trunc.<field>.original_bytes` (`BodyTrunc`, `internal/wsaudit/envelope.go#L167-L173`). `TestAuditStoredTruncBodyKeepsItsMarkerAndMiddleOut` (`internal/wsdashboard/audit_routes_test.go#L532-L550`) currently pins `out_bytes == len(stored Out)`.
- Inner `ws/do` events keep 512-byte previews with no original length (`invokeDoTool`, `internal/mcp/do_tool.go#L666-L734`; `doPreview` at `#L658-L664`; the `audit` closure at `#L681-L715` currently receives only text, not response blocks, while `doImages.collect` at `#L325-L352` caps at 4 images / 12 MiB and is not a full count). Curl is the exception: it already records `req_bytes`/`resp_bytes` (`internal/mcp/curl.go#L118-L120`).
- No adapter records image count or size. Codex `codexToolOutput` (`internal/wsagent/audit_codex.go#L290-L316`) drops image blocks when a text block exists (falling through to `compactJSON(it.Result)` at `#L312` when image-only). `claudeResultText` (`internal/wsagent/claude_protocol.go#L302-L320`, called at `audit_claude.go#L417-L421` and `#L478-L483`; a third server-tool result site at `#L387-L392` stores `compactJSON(b.Content)`) and `extractPiRPCToolResultText`/`extractPiRPCContentText` (`internal/wsagent/pirpc_mapper_events.go#L560-L600`, falling back to `compactJSON(ev.Result)`) keep text only when text is present. AGY `acpAuditBody` (`internal/wsagent/acp_wire.go#L135-L145`) prefers `RawOutput` over `Content` (`audit_agy.go#L189`).
- `meta.request` (`internal/wsaudit/request.go#L9-L50`, a map `{id, prev_id?, ctx?}` attached via adapter helper `withRequest` such as `audit_claude.go#L158-L163`) gives `ctx_before`/`ctx_after` for Claude, pirpc and werk. AGY emits `usage_update` without it (`internal/wsagent/audit_agy.go#L139-L145`). Codex `thread/tokenUsage/updated` falls to the generic system event (`audit_codex.go#L142-L146`) and arrives after `item/completed` (`testdata/codex-0.160.0-lead-session.jsonl#L48-L49`; `last.inputTokens` already includes `cachedInputTokens`, matching `codexTokenDelta` at `codex_mapper.go#L993-L1037`).
- Persisted Audit renders bodies inline via `auRenderBodyContent` (`dashboard-audit-window.js#L320-L399`) and `auRenderLinesBlock` (`#L246-L272`; `auPrettyJSON` skips above 262,144 chars at `#L277`, `#L362-L368`), and also routes untruncated/unredacted/unsearched `ws/do` bodies <= 1 MiB through `WsDoInspect` (`dashboard-audit-window-{do,format,interact}.js`) before `auRenderBodyContent` (`dashboard-audit-fetch.js#L514-L516`). `auRenderMetaGrid` (`dashboard-audit-window.js#L405-L463`) currently dumps every extra `ev.meta` key as `meta.<k>` (`#L429-L447`) and renders `Stored bytes` with `|| 0` (`#L449-L454`). Ephemeral Audit renders bodies inline via `appendRedactedLine` and `buildCodeBody` (`frontend/src/lib/ephemeral-audit-popup.ts#L130-L225`).

Audit does not capture the provider's wire `input_text`. The outer `tool_result` byte size is a redacted, adapter-normalized proxy, and every label must say so (tool text/payload bytes, never verbatim provider input).

## Decisions

- **`(8346)` [confirmed, Owner].** Two-ticket split. This ticket covers Audit metrics separation and collapsible encoded payloads, and follows the sanitization ticket.

The items below are inside `(8346)=a`, auto-confirmed on 2026-12-26.

- **`(9560)` [confirmed, technical] Additive capture keys and honest byte counts.**
  - Optional `Envelope.Meta` keys: `orig_in_bytes`, `orig_out_bytes`, `image_count`, `image_bytes`.
  - Outer byte counts use `stored_trunc.<field>.original_bytes` when present.
  - An absent key means unknown. Older events lack the keys, and the 64 KiB metadata bound (`internal/wsauditstore/limits.go:16`) may drop optional keys in key order and record `meta_truncated` (`prepare.go:223-268`). The API and UI show unknown or omit the value, never `0`.
  - `image_bytes` is the sum of the encoded (Base64) payload lengths carried inline. Image keys are written only when at least one image block was seen. When any counted image has no inline payload, `image_bytes` is omitted and `image_count` is kept.
  - Out of scope: `werk` images (`LineToolEnd` carries no image field, `internal/werk/protocol.go:86`; images are injected later in `werk/tool_images.go:85-107`) and user-turn images (`KindUser` is outside `InCaptureScope`, `envelope.go:106-120`).
- **`(9561)` [confirmed, technical] Capture hooks. New events only; no backfill.**
  - Inner `ws/do` (`invokeDoTool`): `orig_in_bytes` is `len(input)` before `doPreview`; `orig_out_bytes` is `len(out)` before `doPreview`; `image_count`/`image_bytes` come from the response's `doContentBlocks` (`do_tool.go:292-313`), passed into the `audit` closure. Curl is skipped and keeps `req_bytes`/`resp_bytes`.
  - Inner images also travel on the outer MCP response. UI and summaries never add inner and outer counts or bytes together.
  - Codex: count image blocks in the `codexToolOutput` result parse before they are dropped, including an image-only result that falls through to `compactJSON(it.Result)`. Check `dynamicToolCall` for `contentItems` defensively; no wire shape for it is verified, so do not invent one.
  - Claude: count image blocks in the raw `b.Content` of both `tool_result` sites (`audit_claude.go:418`, `:480`).
  - AGY: count standard image blocks defensively, if they appear, before `acpAuditBody` (`acp_wire.go:135-145`).
  - pirpc: count image blocks in `toolEnd` (`audit_pirpc.go:436`) before the text extraction strips them.
- **`(9562)` [confirmed, technical] Real token deltas for AGY and Codex.**
  - AGY: advance a `wsaudit.RequestChain` on each `usage_update` with a synthetic ID whose prefix is unique across resume, `ctx = used`; skip `used == 0`. Attach `withRequest` to the usage event and to tool calls. No read-side or index change.
  - Codex, capture: keep one chain per thread. Attach a provisional `meta.request{id, prev_id}` without `ctx` to tool calls, and `meta.request{id, prev_id, ctx}` to `thread/tokenUsage/updated`, with `ctx = tokenUsage.last.inputTokens`. The usage event carries the ID of the calls it closes, and the chain advances after it. Skip `inputTokens == 0` (compaction and resume replay).
  - Codex, reader: summaries resolve `ctx` for a request ID from the event with that ID that carries it, both for `ctx_before` and for the successor behind `ctx_after`. No `Out` JSON scan and no new persisted index column.
  - Two read-side facts the reader change must handle. `summarize` takes `ctx_after` from the first event naming the request as `prev_id` and stops at nil (`audit_query.go:342-350`); for Codex that first event is a provisional call of the next request. `pageContext` (`internal/wsauditstore/read_context.go:55-137`) collects request context only by `RequestPrev`, so the usage event of a selected call's own request is missed unless matching also covers `RequestID`, which `eventIndex` already holds. Any RAM-only index added by the blocking ticket must not rule a segment out of that match.
  - Historical Codex events have no `meta.request` and show the labeled estimate.
  - Out of scope: the Go conversation-row twin (`estContextTokens`, `internal/wsdashboard/page_format.go:332`). Live conversation rows have only byte sums, so its formula and SSR stay unchanged.
- **`(9563)` [confirmed, technical] Collapse encoded payloads at line-render time only.**
  - Both viewers replace an encoded run with a toggle chip (`base64 · N KB · show/hide`, `N` from the encoded length), styled with the `auRedChipHtml` chip tokens (`dashboard-audit-window.js:128`).
  - The underlying `body` is never mutated, so redaction byte offsets, server search spans, the `Seen` cut, `stored_trunc` numbering and Copy keep exact coordinates. A collapsed run containing a search hit expands automatically.
  - A run that spans a `load more` or `stored_trunc` seam renders cleanly. The pretty-JSON path collapses too.
  - Detection, identical in both viewers: a `data:<mime>[;params];base64,` URL with a payload of 128 chars or more (also inside JSON strings; the prefix stays visible), or a bare Base64 run of 1024 chars or more that contains upper case, lower case and digits. Hex hashes, URLs, paths and identifiers stay expanded.
  - The scan is linear, with no backtracking pattern.
  - The plain JS asset fragment and the TypeScript module each implement the rule; one shared test vector file covers both.
  - Rejected: rewriting the body before rendering, which shifts every offset above.
- **`(9564)` [confirmed, announced] Order.** `blocked-by: 261226-bug-audit-call-archive-scan-and-latency-observability`, because both edit `audit_query.go`, `read_context.go` and `dashboard-audit*.js`.
- **`(9565)` [confirmed, technical] Compatibility tier T0 against `v0.56.2`.**
  - `internal/wsaudit/` and `internal/wsauditstore/` `prepare.go`/`index.go` are unchanged since that tag. `Envelope.Meta` is a free map (`envelope.go:217`) persisted under the metadata bound, and the line decoder reads only `meta.inferred_by` and `meta.request` without rejecting unknown fields (`internal/wsauditstore/read_lines.go:44-47`).
  - New keys are optional, `meta.request` is reused, HTTP response fields are additive `omitempty`, and the rest is client rendering. No `wsauditstore` index or format change, so the `(3859)` T2 boundary is not crossed.
  - Add one T0 scenario row to `ai-docs/manuals/release-compatibility.md` for the new `Meta` keys, the summary fields, the pre-truncation byte counts and the Codex provisional `meta.request`, as earlier additive HTTP fields did (rows 105, 106). At drafting the next unclaimed number is 119 (a ready ticket claims 118); re-check the manual and ready tickets before writing it.
- **`(9566)` [confirmed, technical — auto-confirmed from grounding] Apply `(9563)` collapse inside `WsDoInspect` as well.**
  - `dashboard-audit-fetch.js#L514-L516` dispatches untruncated/unredacted/unsearched `ws/do` bodies <= 1 MiB to `WsDoInspect` (`dashboard-audit-window-{do,format,interact}.js`) before `auRenderBodyContent`.
  - Apply the same line-render collapse helper to `WsDoInspect`'s rendered lines (`renderIn` blobs/code and `renderOut` return value) while leaving `wsdo.code`, `wsdo.blobs`, `wsdo.ret`, and `plainText` unmutated for Copy.
  - Rejected: collapsing only in `auRenderLinesBlock`, which would leave encoded payloads inside `ws/do` inspector views uncollapsed.
- **`(9567)` [confirmed, technical — auto-confirmed from grounding] Count Claude server-tool result blocks defensively too.**
  - Apply the same raw `b.Content` image-block counter defensively to Claude's third result block site (`audit_claude.go#L387-L392`, server-tool results with `b.ToolUseID != ""` stored via `compactJSON(b.Content)`), alongside the two `claudeResultText` `tool_result` sites (`#L417-L421`, `#L478-L483`).
  - Rejected: skipping the third result site, which leaves an unguarded Claude tool-result path if a server tool returns image blocks.
- **`(9568)` [confirmed, Owner (`9568=a`)] Keep `9aa8ed2503`'s uniform per-row byte estimate as the call-row `.au-tok` headline (explicitly labeled) and surface real `ctx_after - ctx_before` in the tooltip and meta grid.**
  - Keep commit `9aa8ed2503`'s uniform per-row `+(in+out)/4` byte estimate on every hydrated call row (including parallel siblings) and keep Go SSR (`page_format.go#L332-L362`, `estContextText`) unchanged per `(9562)` (bare `+N` until hydration).
  - Label the hydrated `.au-tok` headline explicitly as an estimate (`~` / `est.` / `추정` via `wsi18n`) so it is never mistaken for exact model input tokens.
  - Surface real `ctx_after - ctx_before` (covering Claude, pirpc, werk, AGY, and Codex) prominently in the Audit detail meta grid (`auRenderMetaGrid`) and call-row `.au-tok` tooltip (including when a row has real `ctx` with zero or missing byte estimate, fixing `dashboard-audit.js#L62-L67`).
  - Rejected: reversing `9aa8ed2503` to headline hydrated call rows with real `ctx` delta and reverting parallel siblings to `·`, which loses per-call size visibility on parallel siblings and diverges from Go SSR.
- **`(9569)` [confirmed, technical — auto-confirmed from design review] Live-row `ctx` re-hydration and merge protection.**
  - A live call is summarized before its successor request (or Codex usage event) arrives, so `ctx_after` (and Codex `ctx_before`) starts `null`. `auMergeHydrationEvents` (`dashboard-audit.js#L106-L114`) must replace cached summaries by event ID instead of dropping seen IDs, and live updates must trigger targeted re-reads only for affected calls that carry a `request_id` (with unresolved `ctx`) when a later event or usage update arrives, stopping for rows with no `request_id` (historical Codex calls, reload-split calls, or a session's final call). Do NOT widen `auHasUnhydratedRows`, because that predicate also drives archive-inclusive `walkBackward`.
  - Guard hydrated `.au-tok` cells in `syncCallSummary` (`dashboard-conversation-merge.js#L71-L91`) so fresh SSR cells (whether carrying a title or not) do not overwrite the hydrated explicitly labeled estimate text or its real-`ctx` tooltip with the bare unlabeled SSR `+N` / `ctx`-less title, while ensuring a running call's input-only estimate is not frozen on completion (either carry the fresh completed SSR value into the explicitly labeled form while keeping the hydrated `ctx` tooltip, or trigger a targeted re-read on call completion regardless of `ctx` state).
  - Rejected: widening `auHasUnhydratedRows` (would trigger archive-inclusive `walkBackward` scans), leaving `data-au-hydrated` rows frozen on their initial summary, or letting `syncCallSummary` replace hydrated `.au-tok` cells with bare SSR output.
- **`(9570)` [confirmed, technical — auto-confirmed from design review] Codex synthetic request-ID uniqueness across reload/resume.**
  - Mint Codex synthetic request IDs with a thread-scoped, resume-unique prefix (including `threadId` and an adapter-instance/resume-unique component plus monotonic ordinal, mirroring AGY's resume-unique prefix in `(9562)`), so daemon reload or session resume never collides with an earlier generation's `RequestID` in context lookups.
  - When a call was persisted before a reload and its `thread/tokenUsage/updated` arrives after reload on a fresh adapter, accept omitting real `ctx` (keeping only the labeled byte estimate) rather than deriving an ID from `turnId` (which spans multiple requests).
  - Rejected: an adapter-local ordinal like `pirpc-<session>-<ordinal>` without a resume-unique component, which would attach another generation's `ctx` after reload.
- **`(9571)` [confirmed, technical — auto-confirmed from design review & completeness review] Per-event placement of nested `ws/do` inner bytes.**
  - `invokeDoTool` (`internal/mcp/do_tool.go#L669`) sets `ParentID` only when the caller sends `ws/modelToolCallID` (currently only `werk/mcpclient.go#L411`; empty for Codex and Claude).
  - Show `orig_in_bytes`/`orig_out_bytes` per event as inner bytes on the inner `ws/do` event's own audit window and existing do-group view, and on an outer call window only when `ParentID` correlates; otherwise omit on the outer window. Never add an aggregate inner-bytes field to Phase 1 summaries and never infer outer-to-inner correlation from timestamp or event order.
  - Rejected: aggregating inner bytes onto outer Codex/Claude calls without a `ParentID` link, which cannot be proven from the audit stream.
- **`(9572)` [confirmed, technical — auto-confirmed from design review] Skip unchanged-total Codex `thread/tokenUsage/updated` replays.**
  - In addition to skipping `last.inputTokens == 0`, skip any `thread/tokenUsage/updated` whose `tokenUsage.total` is unchanged for that thread (covering `testdata/codex-0.160.0-resume.jsonl#L15`, where `last.inputTokens` is `16806` with the same totals as `codex-0.160.0-lead-session.jsonl#L384`, preventing a false zero delta on a live chain).
  - Rejected: relying on `inputTokens == 0` alone, which misses non-zero duplicate usage replays on live chains.
- **`(9573)` [confirmed, announced — auto-confirmed from completeness & design review] Sanitization ticket ordering is priority-only, not a hard blocker.**
  - `261226-bug-ws-do-error-trace-encoded-payload-sanitization` (Ticket 1 of `(8346)=a`, not yet on `develop`) scopes model-facing `ws/do` error/trace sanitization only and does not gate Audit capture/query/UI landing; `261226-bug-audit-call-archive-scan-and-latency-observability` is the sole `blocked-by:` prerequisite `(9564)`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Keep every `dashboard-audit*.js` asset fragment below the 40,960 B merge-size guard (`2faede8138`, `internal/mcp/git_merge_size.go`).

## Prior Decisions

- 261226-bug-audit-call-archive-scan-and-latency-observability (2026-12-26, Decisions): "Besides callID and parentID, the index holds RequestPrev, because pageContext needs the event that follows the selected call's request to fill ctx_after" — bearing: constrains
- 2faede8138 (2026-12-24, commit): "Split dashboard-audit-window.js, dashboard-audit.js, dashboard-audit-rows.js, and dashboard-jank.js verbatim into 13 ordered classic-JS fragments (all < 35,840 B)" — bearing: constrains
- 261215-feat-filter-unreadable-thinking-and-noop-hook-audit-rows (2026-12-15, commit): "Keep thinking loss independent of signature and emptiness. Metadata overflow alone cannot establish thought loss. This preserves the T0 schema 1 ring and keeps raw detail accessible." — bearing: supports
- 261214-refactor-wsauditstore-metadata-retention-and-timeslice (2026-12-14, Decisions): "No new index-%016d.jsonl fields; compatibility tier T0" — bearing: constrains
- c1f351d1f5 (2026-12-12, commit): "Pinned edge semantics intentionally prefer the RAW occurrence of duplicate IDs and keep End false when eligible archives were skipped. Context receives only visited RAW sources on the successful RAW" — bearing: constrains
- 24473c2fd5 (2026-12-09, commit): "Archive inspection uses metadata projections and a bounded selected suffix, then decodes selected offsets through cancellable gzip streams. No decompressed files, read caches of archive bodies" — bearing: constrains
- 9aa8ed2503 (2026-11-24, commit): "Estimated context size uses max(1, round((in_bytes + out_bytes) / 4)) uniformly on every tool call row (both Go SSR and JS audit hydration), replacing the middot placeholder on parallel siblings" — bearing: constrains
- 261119-feat-ws-dashboard-audit-view (2026-11-19, Decisions): "(610) Token growth shows as ctx_after - ctx_before of the call's request (query API Decision 1). Parallel calls issued in one request (the same request_id) show the delta on the first call" — bearing: supports

Note on `(610)`: `9aa8ed2503` (retained by `(9568)`) supersedes `(610)`'s row-headline `·` parallel-sibling rule; `(610)` is kept only as the source of the request-level `ctx_after - ctx_before` delta formula.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/{wsaudit,wsauditstore/{read_context,page_prune}.go,mcp/do_tool.go,wsagent/audit_{codex,claude,agy,pirpc}.go,wsdashboard/{audit_query.go,assets/dashboard-audit*.js,assets/dashboard-conversation-merge.js},wsi18n/tables/*.json}, frontend/src/lib/ephemeral-audit-popup.ts, ai-docs/manuals/release-compatibility.md |
| scope.surface | cross-module | Envelope.Meta keys written by mcp and wsagent; RequestID context lookup in wsauditstore consumed by wsdashboard; additive HTTP summary fields consumed by dashboard-audit*.js; shared Base64 vector fixture across JS and TS |
| scope.new_public_symbol | yes | optional exported Meta key constants in wsaudit shared across mcp, wsagent, and wsdashboard; existing HTTP routes and RequestChain reused |
| scope.new_type_contract | yes | additive omitempty JSON fields orig_in_bytes, orig_out_bytes, image_count, image_bytes on auditSummary and Envelope.Meta; pre-truncation in_bytes/out_bytes semantics; provisional Codex meta.request without ctx |
| scope.test_surface | new-files | existing Go/JS/browser suites (do_tool_test.go, wsagent/audit_*_test.go, wsauditstore/page_*_test.go, audit_routes_test.go, frontend-audit*.test.js, audit-view/ephemeral-audit browser tests) plus new shared Base64 vector fixture and unit tests for ephemeral-audit-popup.ts and audit_query |
| complexity.reuse_points | confirmed | wsaudit.RequestChain, wsagent/audit_claude.go withRequest, wsaudit.BodyTrunc/StoredTrunc, dashboard-audit-window.js auEstContextText/auEstContextTitle/auRedChipHtml/auRenderMetaGrid, ephemeral-audit-popup.ts appendRedactedLine |
| complexity.side_effect_risk | moderate | touches wsauditstore pageContext and contextSourceMatches shared by all audit readers, changes in_bytes/out_bytes on truncated events, and updates persisted/ephemeral audit renderers, WsDoInspect, and dashboard-conversation-merge.js |
| risk.correctness | high | Codex provisional meta.request resolution across page/segment boundaries, reload/resume ID uniqueness and replay dedup, blocking-ticket RAM index skips, live-row hydration/merge race, inner vs outer non-summing, and unmutated-body coordinate preservation for redaction offsets, server search spans, Seen cut, and Copy |
| risk.fit | moderate | spans 4 harness adapters, ws/do, wsauditstore context pruning/collection, wsdashboard summaries, plain JS audit fragments under 40,960 B, conversation-merge, TS ephemeral popup, and 11 wsi18n locale tables |
| risk.test | moderate | pinned stored-byte assertions in audit_routes_test.go#L532-L550 and estimate-label assertions in frontend-audit.test.js#L736-L743 must update; frontend-audit.test.js and frontend-audit-spans.test.js run explicitly via node --test; browser checks follow testing.md and live-ui-workflow.md |
| risk.security_or_contract | moderate | T0 contract against v0.56.2 over Envelope.Meta 64 KiB drop order, additive HTTP summary fields, and redaction-coordinate integrity when collapsing encoded runs; no persisted audit index change |

## Phases

### Phase 1: Capture metadata, request-chain plumbing and read-side resolution

Behavior:
- The capture keys of `(9560)`, `(9561)`, and `(9567)` appear on new events.
- AGY and Codex tool calls report `ctx_before`/`ctx_after` per `(9562)`, `(9570)`, and `(9572)`, including across a page or segment boundary. Codex uses thread-scoped, resume-unique synthetic request IDs `(9570)` and skips `thread/tokenUsage/updated` replays whose `last.inputTokens == 0` or whose `tokenUsage.total` is unchanged for that thread `(9572)` (calls persisted before a reload whose usage arrives post-reload omit real `ctx` and keep only the labeled byte estimate). On the read side, widen BOTH `pageContext`'s `collect` (`internal/wsauditstore/read_context.go#L51-L120`, `#L67-L73`) AND `contextSourceMatches` (`internal/wsauditstore/page_prune.go#L33-L48`) to match `RequestID` (already stored in `eventIndex` at `internal/wsauditstore/ring_index.go#L19-L32`), and extend any RAM-only index added by `261226-bug-audit-call-archive-scan-and-latency-observability` so it does not skip segments carrying the selected call's own `RequestID`.
- Summaries (`audit_query.go#L303`) and the event answer (`envelopeAnswer`, `audit_query.go#L485-L500`) report pre-truncation `in_bytes`/`out_bytes` using `stored_trunc.<field>.original_bytes` when present, while keeping `range.total` in stored bytes so chunked `load more` range offsets remain valid. Grounding verified all client consumers of `in_bytes`/`out_bytes` (`dashboard-audit.js#L16-L23`, `dashboard-audit-plan.js#L109-L114,#L243-L245,#L616-L619`, `dashboard-audit-rows.js#L136-L137`, `dashboard-audit-window.js#L450-L454,#L490`; zero hits in `frontend/src`): none uses them as a loaded-length or range bound (`ev.range[part].offset`, `ev.loadedBytes[part]`, and `range.total` own those).
- Summaries carry the four capture values (`orig_in_bytes`, `orig_out_bytes`, `image_count`, `image_bytes`) as additive `omitempty` fields under the same names, so rows need no extra body fetch. No aggregate inner-bytes field is added `(9571)`.
- The T0 compatibility row of `(9565)` is added to `ai-docs/manuals/release-compatibility.md` (all of `internal/wsaudit/` and `internal/wsauditstore/` are unchanged since `v0.56.2`; at promotion, the manual's highest row is 110 and ready tickets claim up to 118, leaving 119 unclaimed — re-check at landing).

Verification:
- Per-adapter fixtures: mixed text and image, image-only, and no image (keys absent), including Claude's two `tool_result` sites and defensive server-tool result site `(9567)`.
- Inner `ws/do`: original sizes larger than the 512-byte preview, full image count/bytes from `doContentBlocks` (not capped by `doImages.collect`), curl unchanged.
- A truncated body reports `original_bytes` in `in_bytes`/`out_bytes` while keeping `range.total` in stored bytes (update the pinned stored-byte assertion in `TestAuditStoredTruncBodyKeepsItsMarkerAndMiddleOut`, `internal/wsdashboard/audit_routes_test.go#L532-L550`, and verify `audit_routes_test.go#L467`, `audit_live_test.go#L163-L173`, `audit_spans_test.go#L172`); an event without the new keys serializes without them.
- AGY: `used == 0` is skipped and IDs do not collide across resume.
- Codex: usage arriving after the calls, parallel calls in one request, a zero `inputTokens` replay (`testdata/codex-0.160.0-hosted-lead.jsonl#L79,#L105`), an unchanged-total non-zero replay (`testdata/codex-0.160.0-resume.jsonl#L15` vs `lead-session.jsonl#L384`, `(9572)`), reload/resume ID collision resistance `(9570)`, historical events without `meta.request`, and the call and its usage event landing in different pages or cached/pruned segments (exercising both `contextSourceMatches` and `pageContext`).
- Claude and pirpc `ctx`: existing non-null `ctx_before`/`ctx_after` values stay unchanged; skipping `ctx`-less successor events uniformly in `summarize` may turn a previously `null` `ctx_after` into a populated value, which is acceptable.

### Result (edf5ed2667) - 2026-12-27

Landed (`16b00e7240`, `6f54079722`, `c546e54000`, `dff67843d5`, `818e04536e`):
- Shared optional `Envelope.Meta` key constants (`orig_in_bytes`, `orig_out_bytes`, `image_count`, `image_bytes`) in `internal/wsaudit/envelope.go` without changing persisted `wsauditstore` index or wire formats (T0).
- Capture hooks: inner `ws/do` pre-preview `orig_in_bytes`/`orig_out_bytes` and uncapped `doContentBlocks` image counts/bytes in `internal/mcp/do_tool.go` (curl unchanged); harness-neutral image-block counter (`internal/wsagent/audit_images.go`, with `"image"` pre-check and first-byte decode dispatch) wired into Codex (`audit_codex.go`), Claude (all three result sites in `audit_claude.go`), AGY (`audit_agy.go`), and pi-rpc (`audit_pirpc.go`).
- Request chains: AGY (`audit_agy.go`) and per-thread Codex (`audit_codex.go`) emit resume-unique synthetic request IDs, skip zero-input and unchanged-total Codex usage replays, and drop unreported open Codex requests on `turn/completed` (restoring `closedChain` without reusing the ordinal).
- Read-side resolution & summaries: `wsauditstore` (`read_context.go`, `page_prune.go`, `call_index.go`) matches `RequestID` alongside `RequestPrev` across pages/segments/RAM call index; `wsdashboard/audit_query.go` reports pre-truncation `in_bytes`/`out_bytes`/`raw_bytes` (keeping `range.total` in stored bytes), adds the four optional `omitempty` summary fields, and resolves `ctx_before`/`ctx_after` across provisional Codex calls.
- Compatibility row 119 (T0 vs `v0.56.2`) added in `ai-docs/manuals/release-compatibility.md` while keeping develop's allocator line untouched.

Verification on integrated head `edf5ed266714`:
- `go vet` across `wsaudit`, `wsauditstore`, `mcp`, `wsagent`, `wsdashboard`, `wsi18n`, `frontendcontract`: pass.
- `go test -count=1 ./internal/wsaudit ./internal/wsauditstore ./internal/wsi18n ./internal/frontendcontract`: pass.
- `go test -count=1 -v ./internal/wsagent -run '^(TestCommonCodeHasNoHarnessNameBranch)$'`: PASS (0.96s, 0 entries).
- Focused `go test -count=1` on `./internal/mcp` (do audit/image/observability), `./internal/wsagent` (audit/image/sleep), and `./internal/wsdashboard` (TestAudit*, TestAsset*, TestDashboardAsset*, TestI18n*, TestFrontend*): pass.

Decisions & known notes:
- `ctx_after` resolves via the first successor request ID's first `ctx` event; an aborted Codex turn's abandoned call carries `prev_id` of the prior closed request so that prior request keeps `ctx_after: null` (unknown, never false).
- `pageContext` scans only segments visited by the page walk (existing ascending `after=` archive limit unchanged).
- `dynamicToolCall` `contentItems` recognizes `image`/`input_image`/`image_url` defensively without inventing an unverified wire shape.

### Phase 2: Persisted and ephemeral Audit UI

Depends on the Phase 1 Result for the summary fields.

Behavior:
- Call-row `.au-tok` headline & tooltip per `(9568)` and `(9569)`: keep `9aa8ed2503`'s uniform per-row `+(in+out)/4` byte estimate in `auApplyHydration` (`dashboard-audit.js#L55-L67`) for every hydrated call row including parallel siblings (do NOT replace siblings with `·` / `au-sib`), and explicitly label the hydrated estimate (`~` / `est.` / `추정` via `wsi18n`) so it is never mistaken for exact model input tokens. Go SSR (`page_format.go#L332-L362`, `estContextText`) stays unchanged (bare `+N` until hydration) per `(9562)` and `(9568)`. Surface real `ctx_after - ctx_before` (for Claude, pirpc, werk, AGY, and Codex) prominently in the call-row `.au-tok` tooltip (including when real `ctx` is present with zero/missing byte estimate, fixing `dashboard-audit.js#L62-L67`) and in the meta grid below, explicitly labeled as request-level / shared across parallel calls so siblings' repeated delta is not read as per-call growth or summed. Apply `(9569)` so live updates trigger targeted re-reads only for affected calls with a `request_id` (and unresolved `ctx`) when a later event or usage update arrives (never widening `auHasUnhydratedRows` into `walkBackward`; stopping when `request_id` is absent; replacing cached summaries by event ID in `auMergeHydrationEvents`), and guard hydrated `.au-tok` cells in `syncCallSummary` (`dashboard-conversation-merge.js#L71-L91`) so fresh SSR cells do not overwrite the labeled hydrated estimate or its real-`ctx` tooltip while still updating a running call's input-only estimate upon completion.
- The meta grid (`auRenderMetaGrid`, `dashboard-audit-window.js#L405-L463`) separates: outer payload bytes; nested `ws/do` inner bytes per `(9571)` (labeled as inner on the inner event's own window and existing do-group view, and on an outer call window only when `ParentID` correlates — never summed into outer, never inferred from time/order); image attachment count and bytes; prominent request-level real `ctx` before/after + delta (`ctx_after - ctx_before`, labeled as shared across parallel calls when applicable) versus the labeled byte estimate. Exclude the four dedicated capture keys from the generic `meta.<k>` loop (`#L429-L447`) so they do not duplicate, and show unknown values as unknown or omitted, never `0` (replacing the `|| 0` fallback at `#L449-L454` when unknown).
- Encoded payloads collapse per `(9563)` and `(9566)` in persisted Audit (`auRenderLinesBlock`, pretty-JSON, and `WsDoInspect` blobs/code/return lines) and ephemeral Audit (`buildCodeBody`/`appendRedactedLine`, `frontend/src/lib/ephemeral-audit-popup.ts#L130-L225`). Ephemeral Audit keeps Copy (`body.text`) and redaction chips; nested-call, image and `ctx` metrics do not apply there.
- Every new user-visible label gets `wsi18n` keys in all 11 `internal/wsi18n/tables/*.json` locales (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), following `js.audit.*` / `js.ep.au.*`.

Verification:
- Shared detection vectors pass in both JS and TypeScript, including negatives (hex SHA, long URL, path, identifier) and the threshold edges (128-char `data:...;base64,`, 1024-char mixed-case+digit bare Base64).
- Search-hit auto-expand, Copy output unchanged (standard viewer, `WsDoInspect`, and ephemeral Audit), redaction chips and `Seen` cut positions unchanged with a collapsed run, and a run crossing a `stored_trunc` or `load more` seam.
- Headline, tooltip, meta grid & live updates: hydrated call rows (including parallel siblings) show their own explicitly labeled byte estimate (`~` / `est.` / `추정`, updating `internal/wsdashboard/frontend-audit.test.js#L736-L743` for the explicit label while keeping the non-dot parallel-sibling assertion); tooltip and meta grid surface request-level real `ctx_after - ctx_before` labeled as shared across parallel calls (including when byte estimate is absent); live test covering (a) a running call transitioning to completed without freezing on its input-only estimate, (b) a call row rendered before its usage event arrives updating its tooltip and detail meta grid via targeted re-read once usage arrives (without widening `auHasUnhydratedRows` / triggering archive `walkBackward`, and stopping for rows without `request_id`), and (c) surviving a subsequent `syncCallSummary` SSR merge `(9569)`.
- Run `frontend-audit.test.js` and `frontend-audit-spans.test.js` explicitly with `node --test` (not wired into `test:node`), plus frontend typecheck, tests, build (`generated_assets.go` sync), and browser checks (`audit-view.browser.cjs`, `ephemeral-audit.browser.cjs`) per `testing.md` and `live-ui-workflow.md`.

### Result (edf5ed2667) - 2026-12-27

Landed (`97aaf883cc`, `f7dc1437af`, `63a0b032e1`, `1c9aa3d7a5`, `dff67843d5`, `edf5ed2667`):
- Linear O(n) encoded-payload collapse (`data:<mime>[;params];base64,` >= 128 chars with visible prefix; mixed-case+digit bare Base64 >= 1024 chars) backed by shared vector fixture `testdata/audit-encoded-payload-vectors.json` (28 cases plus generated ~2 MiB and malformed-header lossless checks) across persisted Audit (`dashboard-audit-window*.js`: standard lines, pretty-JSON, `WsDoInspect` code/blobs/return), ephemeral Audit (`frontend/src/lib/ephemeral-audit-popup.ts`), and `.au-red`-styled toggle chips (`dashboard-audit.css`, focus ring `--wb-primary`). Underlying `body`, `plainText`, and `wsdo.*` stay unmutated for Copy, redaction offsets, server search spans (auto-expanding runs with hits via linear cursor), `Seen` cut, and `stored_trunc`/`load more` seams.
- Audit UI metrics separation (`dashboard-audit.js`, `dashboard-audit-window.js`, `dashboard-audit-fetch.js`, `dashboard-conversation-merge.js`, `dashboard-audit.css`): keeps `9aa8ed2503` uniform per-row `+(in+out)/4` estimate on all hydrated rows (including parallel siblings) labeled explicitly as an estimate (`~` / `est.` / `추정`, `.au-tok` `min-width: 84px`), surfaces request-level real `ctx_after - ctx_before` (labeled shared across parallel calls) in tooltips and meta grid (even when estimate is 0/absent), separates outer payload bytes / inner `ws/do` bytes (explicit `ParentID` or inner/do-group window only, never summed) / image count & bytes / real ctx vs labeled estimate in `auRenderMetaGrid`, and omits unknown values (never falling back to `tool_call` `out_bytes: 0`).
- Event-driven live `ctx` re-hydration without polling (`dashboard-audit.js`, `dashboard-audit-fetch.js`, `dashboard-conversation-merge.js`): `auMergeHydrationEvents` updates summaries in place; `auRefreshPendingCtx` uses `include_archived=0`, caps passive sweeps at newest 8, retires permanently unresolvable reload-split/pre-resume rows once a later distinct request has resolved and a post-resolution sweep makes no progress (`st.ctxSettled`), limits `auOnCallSync` to the named completing call, batches `auApplyHydration` once per wave, refreshes open Meta/Events windows (and fetches newly completed `resultEnvelope`), and guards hydrated `.au-tok` cells in `syncCallSummary`.
- Added all new `js.audit.*` and `js.ep.au.*` keys across all 11 `internal/wsi18n/tables/*.json` locales. All `dashboard-audit*.js` fragments stay strictly `< 40,960` B (largest: `dashboard-audit-window.js` at 37,919 B).

Verification on integrated head `edf5ed266714`:
- `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -v ./internal/wsdashboard -run '^(TestScriptLineStartMetadata|TestBoardJSONGoldenParity|TestCSSClassesDoNotCollideAcrossModules)$'`: all 3 PASS (`TestScriptLineStartMetadata` compact source map: `353156` bytes).
- Frontend `node build.mjs --install`, `npm run typecheck`, `npm test`, `npm run test:node`, and explicit `node --test` (`frontend-audit.test.js`, `frontend-audit-spans.test.js`, `frontend-wsdo-preview.test.js`, `testdata/conv-live-call-graft.test.cjs`, `testdata/wbupdate-virtualstore-perf.test.cjs`): 157/157 pass.
- Headless browser (`-tags browser`, Playwright): `TestAuditViewBrowser`, `TestAuditViewPhase2Browser`, `TestAuditViewPhase3Browser`, `TestConversationRowGrammarBrowser` (1200/760 dark/light), `TestConversationRowOverflowBrowser` (440/1440): all PASS.
- Known/filed browser reds on develop (unrelated to this diff):
  - `TestEphemeralAuditBrowser`: fails on plain develop at `testdata/ephemeral-audit.browser.cjs:282` (trigger position at right end of bottom bar); this branch makes zero bottom-bar changes (only `ephemeral-audit-popup.ts` Base64 collapse inside popup bodies) and does not move the trigger.
  - `TestCompactMessengerSubagentToolRowBrowser`: fails at `compact_messenger_subagent_toolrow_browser_test.go:35` (`testdata/compact-messenger-subagent-toolrow.browser.cjs:131:18`, `AssertionError: idle island is hidden: 'block' !== 'none'`).
  - `TestConvSumiVisualBrowser`: fails at `conv_sumi_visual_browser_test.go:233` (`holder cutover preflight: records: holder association sumivisual has no authoritative agent record`).

Review (`full`, four `:large` lenses over `828803721154c01df5c866c887cd7f4c6dc4f578..edf5ed2667140c823c96f28b6fa2d09cea4a0125`):
- Round 1 (`..dff67843d57c`): Fit clean (7 Minor), Test clean (6 Minor), Correctness non-clean (2 Important, 1 Minor), Performance non-clean (1 Important, 3 Minor).
- Round 2 (`dff67843d57c..edf5ed266714`, after repairs `818e04536e8c` and `edf5ed266714`): Correctness clean (2 Minor), Performance clean (1 Minor); clean receipts recorded on `edf5ed266714`. Zero escalation signals across all reviewer artifacts.
