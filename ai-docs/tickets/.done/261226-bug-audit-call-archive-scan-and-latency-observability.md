---
title: "감사 로그 call 조회의 아카이브 무제한 스캔 해소 및 /audit 하위 경로·스캔 지연 계측"
related:
  261212-bug-audit-readpage-archive-storm-and-raw-cap-trap: "Prior ReadPage archive storm fix; set the 64 MiB segment cache contract and RAW-first live tailing this ticket completes."
  261210-bug-audit-raw-cap-stall-storm-and-ring-thrash: "Introduced jobFlushRead; its (3380) writer scope stays unchanged here."
  261214-refactor-wsauditstore-metadata-retention-and-timeslice: "Owns the (3859) boundary: persisted audit index fields are T2 and need their own ticket."
  261214-feat-latency-log-ui-and-server-ring: "Introduced the serverLatency ring and the privacy rules that Phase 1 extends."
  261208-feat-audit-compaction-window-retention-and-compaction-tool-outputs: "Owns (2978): RAW-first audit reads with opt-in archive access."
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: fb1f7db1393bd79a
sage-review-completeness-reviewed: fb1f7db1393bd79a
promoted: 2026-12-26
completed: 2026-12-27
---

# Bound `/audit` Call and Archive Scans and Make Their Latency Observable

## Background

Opening one tool call in the dashboard audit inspector requests `/s/<id>/audit/events?call=<call id>`. That request can inflate every archived segment of the session, even when the call is in the newest segment. The daemon's slow-request ring cannot show this, because every `/audit/*` request is recorded under one label with no scan detail.

Paths below are relative to `agents-plugin-tool/internal/`. Line numbers are evidence at the drafting HEAD `e2266964df`; locate code by symbol.

**Observability gap**
- `latencySessionRoute` (`wsdashboard/latency_log_middleware.go:320-359`) maps every `/audit/<tail>` to `/s/{session}/audit/*`. `audit` is only a `latencySessionFamilies` entry (`:288-293`). `mini-chat` already has the needed pattern, an allowlist of fixed tails (`latencyMiniChatOps`, `:312-315`, `:353-355`). `handleAudit` (`wsdashboard/audit_routes.go`) serves only three tails: `events`, `search` and `event/<id>`.
- `serverLatencyEntry` (`wsdashboard/latency_log.go:35-43`) carries total duration only. `/fragment`, `/board/topics`, the file list and the closed-session history already compute a phase breakdown and send it as a `Server-Timing` header (`wsdashboard/server_timing.go:141-161`), but the ring drops it.
- The Latency Log modal copies ring entries through a whitelist (`sanitizeServerEntry`, `wsdashboard/assets/dashboard-jank-ingest.js:433-446`), so new server fields stay invisible and out of the exports until that whitelist and the Markdown formatter (`dashboard-jank.js:52`) know them.

**Unbounded scans**
- `serveAuditEventsRead` issues the call lookup with no record, byte or scan limit (`wsdashboard/audit_read_routes.go:119`). `auditEventsArchiveFlag` includes archives when the parameter is absent (`:36-51`).
- `pageAttempt` stops a newest-first scan early only when the selection is truncated or an `EventID` lookup has a hit (`wsauditstore/event_page.go:347-350`). A `CallID` query never meets either condition, so it visits every archive.
- `MaxRecords` bounds matches, not work. A missing event ID (`wsdashboard/audit_routes.go:94`, `MaxRecords: 1`), an unknown call ID, or a rare `kinds` filter also visits every archive.
- Two frontend callers send `events?call=` without `include_archived`: the inspector window (`wsdashboard/assets/dashboard-audit-window-events.js:73`) and the inline call preview (`wsdashboard/assets/dashboard-audit-rows-sync.js:215`).

**Hidden amplification in `wsauditstore`**
- **Self-inflicted retry.** When a read learns archive coverage, `memoReadCoverage` publishes it inside `info.changing()` (`read_history.go:69`). That advances `info.gen` twice (`store.go:224-231`). `pageConsistency` then rejects the read that just did the work (`page_cache.go:57`), and `ReadPage` runs a whole second attempt after a backoff.
- **FIFO instead of LRU.** `cachedSegment` returns an entry without updating its `order` (`page_segments.go:40-44`); only insertion sets `order` (`:81-82`). Eviction removes the lowest `order` (`:70-80`), so a hot segment is evicted by age of insertion. The 261212 ticket specified "bounded LRU eviction".
- **No coalescing.** Concurrent identical queries each run a full scan.
- **Second inflate of the same archive.** A cold archive with a match is opened once for metadata (`inspectArchive`, `read_selection.go:172`) and again to decode the selected bodies (`decodeRefs`, `:250-286`). `decodeRefs` itself already groups references, so it opens each archive once.

## Decisions

- **`(7736)=a` (Owner, 2026-12-26).** Fix `/audit` scan cost and add the missing observability in one ticket, observability first. Confirmed scope:
  - **Goal 1, observability (Phase 1, ships first).** Split `/audit/*` into the fixed labels `audit/events`, `audit/events?call`, `audit/event/{id}` and `audit/search`. Extend the ring entry with optional phase timings, where a route emits `Server-Timing`, and with optional audit counters: writer queue wait, attempts, segments visited, archives opened, bytes inflated. Never record raw call IDs, event IDs or search text.
  - **Goal 2, bounded scans.**
    - A `call=` scan stops after finishing the segment that contains the `call` event itself. It must not stop on a `result`-only RAW hit, because the call may be archived while its result is in RAW.
    - `dashboard-audit-window-events.js` asks with `include_archived=0` first and repeats with `include_archived=1` only when the response has no call (`call == null`).
    - The scan budget is separate from `MaxRecords`. Exhausting it returns an explicit optional `incomplete: true`, never a silent miss.
    - `ReadPage` itself guards archive-inclusive queries that carry no explicit scan bound, by rejecting them or by applying a default budget.
  - **Goal 3, amplification fixes.**
    - Publish learned archive coverage without invalidating the read that produced it.
    - Make the segment metadata cache true LRU at its existing 64 MiB / 512-entry limits.
    - Coalesce concurrent identical `ReadPage` queries by `(query, fence)`.
    - Add a lazy, RAM-only, per-session, fenced, byte-bounded `callID`/`parentID` to segment index built from `pageSegment.events`.
    - Avoid opening the same archive twice within one `ReadPage` when feasible, or document the exact remaining scope.
  - Rejected: a short TTL result cache instead of coalescing. It could serve stale data on active sessions.
  - Rejected: stopping at the first RAW hit of any kind. It loses an archived call whose result is still in RAW.
  - Rejected: a persisted `callID` index. It is T2 per `(3859)` and out of scope.
- **Compatibility tier: T0 against `v0.56.2`** (latest release tag on `main`, `c2be2aeadc`), as part of `(7736)=a`.
  - The change adds RAM-only caches and indexes, optional HTTP JSON fields, fixed label strings and internal query bounds. No audit segment, archive, `index-%016d.jsonl` or other on-disk format changes.
  - The `serverLatency` ring and `include_archived` on `/audit/events` are already in `v0.56.2` (`latency_log.go`, `latency_log_middleware.go` and `audit_read_routes.go` are unchanged since that tag), so the ring fields are additive and the RAW-first request is understood by that daemon.
  - `(9240)` The ticket stays T0. One edge is display-only, as in T1: a dashboard tab loaded before the upgrade ignores `incomplete`, so it can show a deep archived call as empty or stop a forward walk early. No data changes and a page reload fixes it. Both tiers allow a patch release.

The items below are technical choices inside `(7736)=a`, auto-confirmed on 2026-12-26.

**Observability**
- `(9241)` **Field names.** The ring uses snake_case: `queue_wait_ms`, `attempts`, `segments_visited`, `archives_opened`, `bytes_inflated`, `phases` (metric name to milliseconds). The modal export uses camelCase: `queueWaitMs`, `attempts`, `segmentsVisited`, `archivesOpened`, `bytesInflated`, `phases`.
- `(9242)` **Counter plumbing.** `handleAudit` attaches a request-local collector to the request context, following the `timingKey` precedent (`server_timing.go:27-32`); without a collector, `ReadPage` counts nothing. `serveTimed` holds only the outer request, so `handleAudit` also hands the collector to the pooled `latencyWriter` (`latency_log_middleware.go:96-128`, reached through `Unwrap`), which clears it before returning to the pool. The collector must not be an exported `EventReadQuery` field, because the marshalled query is the page cache key (`event_page.go:87-88`). The middleware reads `Server-Timing` from the response header only on the slow path, keeps names and durations, and drops `desc`. Counters are totals over the HTTP request. `queue_wait_ms` covers the `flushForRead` wait and the `memoReadCoverage` writer call. A coalesced follower reports its own queue wait and no scan work.

**Bounded scans**
- `(9243)` **Budget unit and size.** The budget charges only archives that must be opened for metadata; cache hits are free. Before opening another archive, the scan stops if it has already opened 8 archives or inflated 128 MiB. The first archive is therefore always completed. These starting values are unmeasured: 128 MiB is 8 segments at the 16 MiB preferred size (`limits.go:36`). Keep them as named constants, and record the Phase 1 counters that support or change them in the Phase 2 Result. An incomplete page is never stored in the page cache, so a repeated request progresses over warmed metadata. A session whose metadata exceeds the 64 MiB cache may stop progressing in Phase 2. For `call=`, the Phase 3 index resolves this, because segments it rules out are skipped without a charge. `/audit/event/{id}` has no such index; its segment is normally warm, because the lookup that listed the event has just read it.
- `(9244)` **Guard form.** `ReadPage` applies the default budget when the query is archive-inclusive and carries no explicit scan bound. Rejected: refusing the query, which turns a forgotten bound into a user-visible 503.
- `(9245)` **Cursor seek.** The budget is charged only after the `Before` or `After` cursor is found, so deep paging still works on a cold cache. Seek work still appears in the counters. A stale cursor keeps today's cost and its 410 answer.
- `(9246)` **Resuming an incomplete page.** An incomplete newest-first page returns `end: false` and sets `before` to the `EventAddress` of the oldest scanned event, not of the first match. A walker stops with an unknown result, never with "end", when an incomplete page has no cursor or repeats the previous one. `auFetchInterval` derives its floor from returned events (`dashboard-audit-rows.js:399-408`), and `auCoveredFrom` (`:420-422`) reads an empty floor as full coverage; a capped result without a floor must claim no coverage.
- `(9255)` **Forward pages.** An incomplete `after` page mirrors `(9246)`: `after` is the `EventAddress` of the newest scanned event. `walkForward` (`dashboard-audit.js:137-150`) continues only when a page holds 500 events, so it must also continue on `incomplete`.
- `(9257)` **Time-bounded pages.** The initial sync asks for `since=<oldest row>` (`dashboard-audit-rows-sync.js:7`), and today its last page opens every older archive. Once the cursor is found, a query with `Since` skips an archive without opening it when `sealTime()` (`archive_inventory.go:359`) plus a 5-minute clock margin is before `Since`. The seal is stamped at or after the segment's last RAW write, so it bounds the event times inside; tests set it through the store clock or the file time, not from the last event. An archive with a zero seal is never skipped. Queries with the explicit whole-history bound `(9248)` are exempt, so transcript results stay exactly as today. Skipped archives cost no budget and do not make a page incomplete, so the interval ends with `end: true`. Rejected: stopping at the first event older than `Since`, because event times need not be monotonic (`page_prune.go:3-6`).
- `(9247)` **What the viewer sees.** `/audit/event/{id}` answers 404 "event not retained" when nothing is found, which is false if the budget ran out. That 404 adds `incomplete: true`. The inspector then shows its error state with the retry button; today a 404 has none (`dashboard-audit-window.js:499-511`). An incomplete `call=` answer with neither a call nor events does the same instead of showing the empty state. If it has events but no call, the inspector shows them with the same retry.
- `(9248)` **Archived search and transcript readers.** `audit_read_routes.go:267`, `:272`, `:295`, `transcript_audit.go:63-143`, `transcript_search.go:285`, `:365`, `transcript_read.go:235-238`, `transcript_host.go:305`, and everything that reaches the store through `readAuditCursor`, `auditOldest` or `auditFind`, treat an empty page as proof of absence. They pass an explicit named whole-history bound, which keeps today's results and cost. If one ever receives an incomplete page, it returns an error, never end, not-found, oldest or expired. Rejected: the default budget here, because `auditOldest` and archived `EventID` lookups would fail on any cold session with more than 8 archives.
- `(9249)` **Inline preview.** `dashboard-audit-rows-sync.js:215` has the same defect as the inspector window and uses the same RAW-first helper. If the archive request fails or is incomplete after a RAW answer, the preview treats it as today's failed load: it shows nothing from the partial answer, does not cache it, and retries on the next open. Applying the partial answer would set `data-au-preview` and block that retry.
- `(9250)` **Reused call IDs.** Today a `call=` answer merges all occurrences and picks the oldest call event. Stopping early selects the newest occurrence and omits older ones in other segments. This is accepted: the newest generation is the one a viewer opens, and it matches the newest-first `EventID` lookup. When one segment holds several occurrences, today's oldest-first pick stays.

**Amplification**
- `(9251)` **Decoded page cache.** `cachedPage` (`page_cache.go:80-88`) has the same missing touch on its 8 MiB / 32-entry cache. Both caches become LRU together.
- `(9252)` **Avoiding the second archive open.** The metadata pass captures the raw lines of matching records in memory for that attempt only, up to the query's `MaxBytes` or 8 MiB when it is unset. Metadata cache hits and overflow fall back to `decodeRefs`. If this complicates error handling for malformed suffixes, keep the second open and document it: at most two opens per matching cold archive.
- `(9253)` **Index contents and limits.** Besides `callID` and `parentID`, the index holds `RequestPrev`, because `pageContext` needs the event that follows the selected call's request to fill `ctx_after` (`read_context.go:67-72`). A segment skipped by the index stays a context source, and the context pass opens it only when the index cannot rule out a match there. One store-wide cap of 16 MiB, charged separately from the 64 MiB metadata cache, drops whole sessions by LRU. A session that alone exceeds the cap is not indexed. The index is a hint: a missing entry never proves absence unless every current segment of the session is indexed.
- `(9254)` **Coalescing mechanics.** `golang.org/x/sync` is not a module dependency, so use a small in-package implementation. The fence is computed after each caller's own `flushForRead`, so read-your-writes holds. The shared scan is cancelled only when no caller is left, and each caller gets its own `clonePage` copy. The scan keeps its own counters and copies them only to the caller that started it, and only if that caller is still waiting, because the scan can outlive that request. `serveAuditEventsRead` fills `Kinds` by ranging over a map (`audit_read_routes.go:154-156`), so sort `Kinds` before building the key; otherwise identical requests miss both the page cache and coalescing.
- `(9256)` **Coverage publication.** `memoReadCoverage` keeps advancing `info.gen`, so concurrent readers and cached pages from the old history are still rejected. Only the read that produced the proof adopts the fence the writer job published, after that job has confirmed that `gen`, `busy` and the session revision are unchanged. The job must also compare `ring.revision` with the read's own fence, which it does not check today. If a live append moved it, the page is returned but not cached. Rejected: publishing without a generation change, which would let a stale `HistoryUnknown` page stay cached.

## Constraints

- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Zero on-disk change.** No new persisted field, file or index entry. `memoReadCoverage` stays RAM-only and creates no files.
- **Privacy.** Labels and ring fields hold fixed strings and numbers only. Unknown `/audit/` tails keep the collapsed `/audit/*` label.
- **Hot path.** Requests under 400 ms keep zero allocations and take no ring lock.
- **Bounded RAM.** Every new cache or index has a byte cap, and eviction does not rescan all entries on each read (`performance.md` Rules 1 and 9).
- **Default API behavior.** `/audit/events` without `include_archived` still includes archives; only the frontend request order changes.
- **Out of scope:**
  - Revisiting `(3380)`, including prioritizing `jobFlushRead` in the writer queue. Deferred until the queue wait counter shows writer wait is a significant share in live traces.
  - A persisted `callID` index, which is T2 per `(3859)`.
  - Warm render reuse for `/fragment`, and hydration batching for `/board/topics` and `/topic`.

## Prior Decisions

- 261208-feat-audit-compaction-window-retention-and-compaction-tool-outputs (2026-12-08, Decisions (2978)=ok): "defaults to Hot RAW segments only and exposes an explicit opt-in `include_archived=1` flag for cold streaming" — bearing: supports
- 24473c2fd5 (2026-12-09, commit): "No decompressed files, read caches of archive bodies, temporary files or read-side index writes are created." — bearing: constrains
- 261210-bug-audit-raw-cap-stall-storm-and-ring-thrash (2026-12-10, Decisions (3380)): "the read barrier removes ReadPage's synchronous retention wait only; the writer loop's batch/idle `runRetention()` servicing stays unchanged" — bearing: constrains
- 4a8be8af6e (2026-12-12, commit): "include_archived defaults true only on event pagination. Existing auditArchiveFlag callers retain their false default" — bearing: constrains
- c1f351d1f5 (2026-12-12, commit): "A miss restarts oldest-first archive+RAW selection from fresh state; an r: miss never falls back. Descending selection stays unchanged." — bearing: constrains
- 261212-bug-audit-readpage-archive-storm-and-raw-cap-trap (2026-12-12, Phases): "Raise `segmentCacheBytes` from 8 MiB to 64 MiB (keeping bounded LRU eviction per `performance.md` Rule 1)" — bearing: supports
- 261214-refactor-wsauditstore-metadata-retention-and-timeslice (2026-12-14, Decisions (3859)): "No new `index-%016d.jsonl` fields; compatibility tier T0" — bearing: constrains
- 261214-feat-latency-log-ui-and-server-ring (2026-12-14, Decisions (3846)=ok): "route template/path pattern (never raw query strings), HTTP method, HTTP status code, duration (ms), completion timestamp, and best-effort session label" — bearing: constrains

`(7736)=a` extends the `(3846)` field list with numeric phases and counters; its ban on query strings and raw path segments stays. An unrelated whiteboard ticket also uses the ID `(3859)`, so cite that one with its stem.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsauditstore/event_page.go, page_cache.go, page_segments.go, read_history.go, read_selection.go; wsdashboard/latency_log.go, latency_log_middleware.go, audit_routes.go, audit_read_routes.go, transcript_*.go; five or more files under wsdashboard/assets |
| scope.surface | cross-module | wsauditstore ReadPage, EventReadQuery and EventPage consumed by wsdashboard; optional HTTP JSON fields read by the dashboard assets |
| scope.new_public_symbol | yes | explicit scan bound on EventReadQuery and an incomplete flag on EventPage |
| scope.new_type_contract | yes | optional incomplete on /audit/events and /audit/event/{id}; optional ring entry fields |
| scope.test_surface | existing | wsdashboard/latency_log_test.go, audit_archive_routes_test.go, frontend-audit-rows.test.js, testdata/jank-recorder.test.cjs; wsauditstore/page_raw_first_test.go, page_cache_test.go, page_io_test.go, read_page_barrier_test.go |
| complexity.reuse_points | confirmed | latencyMiniChatOps allowlist, timingKey context collector, clonePage, sessionFence, EventAddress, openGzip test seam |
| complexity.side_effect_risk | moderate | every ReadPage caller shares the changed scan, cache and fence code, including transcript tools |
| risk.correctness | high | early stop, budget exhaustion and index skips can each hide a retained event if wrong |
| risk.fit | moderate | extends existing caches and fences inside wsauditstore; adds one index and one coalescing path |
| risk.test | moderate | needs operation-count and causal-barrier tests for concurrent scans; no elapsed-time assertions |
| risk.security_or_contract | moderate | latency ring privacy rules and additive HTTP fields; no on-disk change |

## Phases

### Phase 1: Sub-route labels and scan counters in the `serverLatency` ring

Land first, so later phases can be measured and tested by operation counts.

- Add the four fixed audit labels: `/s/{session}/audit/events`, `/s/{session}/audit/events?call`, `/s/{session}/audit/event/{id}` and `/s/{session}/audit/search`. The `?call` label is a constant chosen by the presence of the `call` parameter; its value is never read into the label.
- Add the optional phase timings and audit counters to the ring entry, omitted when zero or not applicable `(9241)`, `(9242)`.
- Carry the new fields through `sanitizeServerEntry` and both export formats (`formatJSON`, `serverMarkdownLines`). The whitelist accepts only finite non-negative numbers, and at most 32 phase names of up to 32 characters each; `/fragment` declares 22. The modal's visible rows stay as they are.
- Count scan work inside `ReadPage`: attempts, segments visited (cache hits included), archive opens (metadata, context and decode passes) and decompressed bytes. Tests in later phases read the same counters.

Verification:
- Extend `TestLatencyRouteNormalization` and `TestLatencyEntriesCarryNoSecrets` (`wsdashboard/latency_log_test.go`) with audit requests carrying secret call IDs, event IDs and search text. The second test currently forbids any `?` in the ring JSON. Narrow that check so only the exact `?call` label may contain one.
- `TestLatencyFastPathZeroAllocs` stays green. It uses a trivial handler, so it covers the middleware only.
- A slow `/fragment` request records its phases without `desc` text; a slow non-audit request has no audit counters.
- Extend `wsdashboard/testdata/jank-recorder.test.cjs` for the new export fields, including entries from an older daemon that lack them. It pins the exact key set of an entry and drops unknown fields.

### Result (3506eefcd0) - 2026-12-27

Landed in `dca06cc751` (Go) and `3506eefcd0` (front end); cleanup in `9af275bcdf` and `e803e1aede`.

- The slow ring has the four fixed audit labels and the optional fields of `(9241)`. Labels carry no call ID, event ID or search text.
- The counters reach the ring through a request-local collector `(9242)`. Only the caller that starts a shared scan receives its scan counters.
- The modal's JSON and Markdown exports carry the new fields. Its visible rows are unchanged, and entries from an older daemon keep their old key set.
- `queue_wait_ms` covers the flush barrier and the coverage publication, both tested. It does not include the wait for an archive scan slot (Phase 3 Result), because `(9242)` fixes its meaning.

Verification: see the Phase 3 Result, which covers the merged head.

### Phase 2: Bounded `call=` and archive-inclusive scans

Depends on the Phase 1 counters.

- Stop a `call=` scan after the segment that contains the call event. The test for "call event" must match `isAuditCall` (`wsdashboard/audit_query.go:235`), including the subagent tool-use subkinds, and must compare `CallID`, not `ParentID`. `pageContext` already repeats the same kind test (`wsauditstore/read_context.go:55`); share one predicate instead of adding a third copy.
- Add the scan budget, the `incomplete` result and the `ReadPage` guard `(9243)`-`(9246)`, `(9255)`.
- Skip archives sealed before `Since` `(9257)`.
- Give archived search and the transcript readers their explicit whole-history bound `(9248)`.
- Send the RAW-first request from the inspector and the inline preview through one shared helper, with the archive fallback only when `call` is null `(9249)`.
- Handle `incomplete` in the inspector and in both history walkers `(9246)`, `(9247)`, `(9255)`. New user-visible text goes through the locale tables in `wsi18n/tables/`.

Verification, by operation count and never by elapsed time:
- With N archives and the call in the newest segment, archives opened stays constant as N grows.
- An archived call with a RAW result returns both, at the API and through the frontend fallback. A RAW call triggers no second request.
- An unknown call ID stops at the budget and reports `incomplete: true`. The same holds for a missing event ID and a rare `kinds` filter.
- Repeating an incomplete `call=` request over cacheable metadata eventually finds a call deeper than the budget.
- An archive-inclusive `ReadPage` query without a bound cannot scan past the guard.
- A `since` page opens no archive sealed before the interval, however many exist, and ends with `end: true`. An event whose time is out of order inside a later-sealed archive is still returned.
- Deep `before` paging still reaches the oldest event. With a rare `kinds` filter, both `before` and `after` walks return every match across incomplete pages and terminate.
- On a cold session with more archives than the budget, transcript search and read return the same answers as before.
- Extend `TestAuditEventsCallArchiveFlag` (`wsdashboard/audit_archive_routes_test.go`), `wsauditstore/page_raw_first_test.go` and the frontend audit tests. `frontend-audit-rows.test.js:539` and `:1030` pin the inline preview's exact request URLs and count, so they change. Other fixtures also match this URL: `testdata/conv-live-harness.cjs`, `conv-live-call-graft.test.cjs`, `conv-live-call-graft.browser.cjs` and `audit-view.browser.cjs`.

### Result (c25e7d298c) - 2026-12-27

Landed in `87caf4c71c`, `4d53c702af` and `c25e7d298c`; extended after review in `66a6431cdc`, `7897eecf3a`, `5714e16d1d`, `a7a83ad6cc` and `aa320f2633`. Compatibility row 111, tier T0, no on-disk change.

**What changed**
- A `call=` scan stops after the segment that holds the call. Archive-inclusive page reads stop at the budget and answer `incomplete: true`. A query with `Since` skips archives sealed before it. Archived search and the transcript readers keep whole-history results through an explicit bound.
- The inspector and the inline preview ask RAW first and the archives only when RAW has no call.
- Added after review: an incomplete page also returns `cursor_position`, so a walk keeps its place when generations reuse an event ID. A stale position falls back to the ID alone, except on a forward walk whose archive was deleted: that answers 410, because the fallback could silently skip archives.
- Added by lead decision (2026-12-26T14:27Z): one `call=` answer holds at most 16 MiB of encoded records. The call is always kept, then a contiguous run of the newest other matches. A cut answer carries `incomplete: true` with `truncated: true`, which no retry changes. The inspector is the only place that shows the notice, because the inline preview body is never painted.

**Budget constants (8 archives, 128 MiB)**
- They are not confirmed by live counters: this branch has not run in the live daemon, so there is no Phase 1 ring data to support or change them. They stay the named starting values of `(9243)`.
- The evidence so far is from tests and the benchmark only: opened archives stay constant as the history grows, and the largest call the budget reaches costs 203 MiB of heap growth with 4 readers (Phase 3 Result).
- To do after rollout: read `archives_opened` and `bytes_inflated` of slow `/audit` entries and adjust the constants if real lookups end `incomplete`.

**Accepted limits**
- A call whose events are spread over more uncached archives than the budget can stay `incomplete`.
- Each step of an incomplete walk seeks its cursor again, so a long walk repeats that work.
- Complete pages still hand out bare event IDs; only incomplete pages carry a position.
- A stale backward position costs one extra seek over the history.

Verification: see the Phase 3 Result, which covers the merged head.

### Phase 3: Remove hidden amplification and add the RAM-only call index

Depends on Phase 2's stop rule and budget.

- Publish learned coverage without failing the producing read `(9256)`. That read must itself return the corrected answer: today the second attempt is what turns `HistoryUnknown` false, and `historyAssertUnknownThenInspect` (`wsauditstore/archive_read_test.go`) asserts it. Recompute `HistoryUnknown` and `Cut` after learning. Other readers must never see a mix of old and new history.
- Make eviction LRU in both caches `(9251)`, coalesce identical reads `(9254)`, and add the call index `(9253)`. Replace the current full-map searches for the lowest `order`.
- Use the index to skip segments that cannot match. Archive entries are immutable by name; RAW entries follow the existing generation fence.
- Settle the second archive open per `(9252)`.

Verification:
- The first archive read that learns coverage completes in one attempt with `HistoryUnknown` false. A concurrent reader that started before the publication does not return or cache the old history.
- A frequently read segment survives eviction past capacity (extend `TestSegmentCacheCapsAndLifecycle` in `wsauditstore/page_cache_test.go`). The decoded page cache gets the same check.
- Concurrent identical `ReadPage` calls perform one scan. Cancelling one caller leaves the others successful.
- An append, freeze, delete or reload never lets the index hide a matching event.
- `ctx_after` stays correct when the next request sits in a segment the index skipped, and the context pass opens no archive the index rules out.
- With a small metadata cache override, repeating an incomplete `call=` request still finds the deep call through the index.
- Two requests that list the same `kinds` share one cache key. A live append between the scan and the coverage publication leaves the page uncached.
- Extend `wsauditstore/page_io_test.go` and `wsauditstore/read_page_barrier_test.go`; the barrier test must still show that `ReadPage` runs no retention pass.
- Use `wstestutil` waits and causal barriers, with targeted `-race` runs on the touched concurrency tests.

### Result (aa320f2633) - 2026-12-27

Landed in `9707849b10`, `ce14a7f1f5`, `9bc9514602`, `c494a5ae07` and `6d42a45211`; extended in `7077866fca` and `40a8ae2356`; review repairs up to `aa320f2633`. Develop `c091fb0982` is merged in `4e592f3f68`.

**What changed**
- Both read caches evict by last use. The read that learns archive coverage completes in one attempt.
- Identical concurrent page reads share one scan. A panic inside it becomes an error for every waiter, with the stack in the store log.
- A RAM-only call index skips archives that cannot match. It proves absence only.
- `(9252)`: a cold archive with matches is opened once, because the metadata pass keeps the matching lines and drops each one once it is decoded. Cached metadata and lines over the line limit still take a second open.
- Added: four store-wide slots for page scans that open archives (`page_slots.go`). RAW, live-ring and cached reads never wait. **The limit covers `ReadPage` only**; compaction windows (`CurrentWindow`) and `Store.View` are not limited.

**Added resident memory, worst case:** 16 MiB for the call index and 0.1-0.2 MiB of cache bookkeeping. While an index is being built, its scratch can briefly exceed the 16 MiB.

**Peak heap growth, 4 concurrent cold readers.** Fixture `wsauditstore/page_peak_heap_bench_test.go`, branch `aa320f2633` against develop `aa8a2ef165`, alternating on the Mac under other load (load average 12-34). Each entry is median/max in MiB of one round of 5 samples:

| Case | Branch | Develop |
|---|---|---|
| Largest call within the budget | 203/210 | 555/589 |
| Large call | 172/179 | 242/244 |
| Small-records filtered page | 172/180, 159/168 | 199/239, 170/171 |
| Default page, mixed data | 25/26 | 21/31 |
| Rare-kind page, mixed data | 45/48 | 70/100 |
| Archived search, mixed data | 59/63 | 60/112 |
| Default page, 1 MiB bodies | 688/762, 664/693 | 684/699, 668/679 |
| Archived search, 1 MiB bodies | 487/515, 479/537 | 511/642, 471/506 |
| 80 MiB compaction window | 385/420, 405/430, 385/414, 390/393 | 384/401, 381/408, 407/420, 401/412 |

- No median is above develop beyond the spread between rounds. The mixed-data and call cases have one round on this host.
- Earlier runs on `wsl-build` are a separate series and not comparable by value. Before the 16 MiB limit and the early line release, the branch was above develop there: largest call 616 against 566, archived search with 1 MiB bodies 824 against 467. After both changes the largest call was 174-188 against 550-573. An apparent window gap there (423 against 380) did not persist in the four rounds above.
- In the 1 MiB archived search, memory held from the OS was higher on the branch (521 and 522 against 503 and 464 MiB) while heap growth was level. The reason was not looked into.
- These numbers assume a small live heap (5 MiB, 23 MiB for the window case). The repository sets no GOGC or GOMEMLIMIT, so garbage grows with the live heap: in one test, 256 MiB of live data raised the growth from 268 to 468 MiB.

**Above the 256 MiB goal, not changed here**
- Default pages and archived search with 1 MiB bodies, as on develop.
- Four 80 MiB compaction windows, about 380-430 MiB. Follow-up candidate: a limit for `CurrentWindow`, with the `window-80MiB` case of the fixture above as its measure.
- Whole-history scans can take all four slots, so a page that needs an archive can wait behind them.

**Verification on the merged head `4e592f3f68`**
- Front-end build, `go build ./...`, `go vet` (also with the `browser` tag): pass, 0 warnings.
- `wsauditstore` full: 633 pass. Targeted `-race` on flights, stats, call index, call selection, slots and line capture: 87 pass. `wsi18n` full: 61 pass. `wsdashboard` audit, transcript, latency, self-metrics, board JSON and CSS class tests: 247 pass.
- Front end: typecheck and contract pass; `npm test` 5539 pass, 3 skipped; `test:node` 2688 pass, 3 skipped; audit, jank-recorder and session-swap suites 197 pass.
- Headless Chromium: `TestAuditViewBrowser`, `TestAuditViewPhase2Browser` and `TestAuditViewPhase3Browser` pass.
- Red, and red in the same way on plain develop `c091fb0982` (2 of 2 runs) and `aa8a2ef165`: `TestAuditRowsBoundBrowser` (224 of 225 rows visible) and `TestEphemeralAuditBrowser` (trigger not at the right end of the bottom bar).
- Randomized walk test, 900 seeds: pass on `9af275bcdf`. It ran as an overlay and is not committed.
- Not run: Linux checks of the final head, because `wsl-build` is closed; the unfiltered `wsdashboard` package.

**Review:** four lenses at large on `aa8a2ef165..9af275bcdf`, all clean. Round 2 (correctness, performance, test) on `9af275bcdf..5714e16d1d` found one Important fault, older matches kept behind a cut; fixed in `aa320f2633`, re-check clean. Join review of `4e592f3f68`: clean.
