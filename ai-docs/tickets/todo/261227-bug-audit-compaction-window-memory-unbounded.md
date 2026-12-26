---
title: "감사 로그: 큰 압축 구간을 동시에 읽으면 메모리를 많이 씀"
related:
  261226-bug-audit-call-archive-scan-and-latency-observability: landed the page scan slots this ticket extends; its Phase 3 Result holds the measurements
  261226-feat-audit-metrics-separation-and-base64-collapse: changes the same store; start after it lands
---

# Concurrent large compaction-window reads have no memory limit

## Background

`261226-bug-audit-call-archive-scan-and-latency-observability` (landed as
`e2ba257c88`) limits page reads that open archives to four store-wide slots
(`agents-plugin-tool/internal/wsauditstore/page_slots.go#L8-L56`). The limit
covers `ReadPage` only. `CurrentWindow` (`window_read.go#L81-L201`), which reads
the events since the last compaction, and `Store.View` (`store_view.go#L61-L98`)
have no limit.

Grounded at HEAD `f5ade41063` (after
`261226-feat-audit-metrics-separation-and-base64-collapse` merged): `f5ade41063`
modified `call_index.go`, `page_prune.go`, `read_context.go`, and
`internal/wsdashboard/audit_query.go`, and did not touch `page_slots.go`,
`window_read.go`, or `store_view.go` or add any caller of `CurrentWindow` or
`Store.View`.

Measured in the earlier ticket's Phase 3 fixture (`BenchmarkArchiveReadPeakHeap`
in `agents-plugin-tool/internal/wsauditstore/page_peak_heap_bench_test.go#L38`)
on the Mac, four rounds, heap growth with four concurrent readers:

- Four 80 MiB compaction windows (`window-80MiB`): about 380-430 MiB, the same
  before and after that change.
- Archived search with 1 MiB bodies (`capped/search`): heap growth level with
  the base, but the memory held from the OS was higher on the branch (521 and
  522 MiB against 503 and 464 MiB). The reason was not looked into.

The numbers come from a small test heap, not from the live daemon.

Grounded codebase facts conflicting with the initial draft:

- `window-80MiB` (`page_peak_heap_bench_test.go#L95,#L352-L353`) has zero
  archives (`archives: 0`) and `CurrentWindow` serves it purely from loaded RAW
  rings (`window_read.go#L129-L131,#L203-L263`). `ReadPage`'s `archiveScanSlots`
  is `4` (`page_slots.go#L8`), taken lazily only at the first archive open, and
  `measurePeak` (`page_peak_heap_bench_test.go#L184-L244`) sets barrier
  `parties = min(readers, cap(s.archiveSlots))`. Under a constraint that RAW
  reads never wait, `window-80MiB` never takes a slot; even if RAW reads waited
  on 4 slots, 4 readers would all run concurrently; and a smaller slot limit
  requires updating `measurePeak`'s barrier parties.
- Every production caller of `CurrentWindow` (`internal/wsagent/`) already
  passes a `WindowReadLimits` bound or summary flag: `64 MiB` off-actor
  (`readRotationSpan` `compaction_evidence.go#L211-L214`,
  `session_migration_snapshot.go#L570-L571`,
  `werk_compaction_summary.go#L135-L137`); `4 MiB` / `512` records
  (`captureRotationEvidence` `compaction_evidence.go#L155-L169`, called on the
  actor with a 2s timeout at `compaction_rotate.go#L49`, plus
  `captureCompactionEvidence` / `recovery_evidence.go#L29-L37`, handling
  `Truncated` as partial evidence at `compaction_evidence.go#L76-L77`);
  `MaxRecords: 1` (`captureRotationBound` `compaction_evidence.go#L190-L207`,
  called on the actor with a 2s timeout at `pooled_compaction.go#L543`); and
  `summaryOnly` (`LatestCompaction` `window_read.go#L87-L103`).
- `Store.View`'s only production caller is
  `internal/wsdashboard/audit_routes.go#L80-L91` (`/audit/search` without
  `include_archived`); `Store.View` reads the loaded ring (`ring_index.go#L63`)
  or cold RAW replay (4-entry cache <= 1 MiB encoded) and never opens gzip
  archives.
- No HTTP `/audit` route calls `CurrentWindow`
  (`internal/wsdashboard/audit_routes.go#L75-L101`), and `CurrentWindow` records
  no `ReadStats` (`window_read.go#L170,#L346,#L373`), so slow `/audit` entries
  in `GET /api/self/latency-log` (`latency_log.go#L14-L52`, auth-gated via
  `localhost_auth.go#L95-L133` and `access.go#L245-L250`) never reflect
  `CurrentWindow` sizes (that Phase 2 follow-up was for `ReadPage`'s
  8-archive / 128 MiB budget).

## Decisions

Technical items settled by the lead under the Owner's standing low-risk autonomy.

- (8651) Limit concurrent large `CurrentWindow` reads with store-wide waiting
  slots, instead of lowering caller byte caps further. A reader over the limit
  waits; the answer stays intact up to each caller's existing `WindowReadLimits`
  bound.
  Rejected: lowering callers' existing byte limits (production callers already
  pass `64 MiB` off-actor, `4 MiB` / `512` records with `Truncated` handling,
  `MaxRecords: 1`, or `summaryOnly`), so further cutting would shrink the
  already-bounded window content rather than bounding concurrent readers.
- (8666) Gate implementation on live-daemon heap-profile evidence rather than
  `/audit` latency-log counters: since `2026-12-26T16:58:57Z`, the live daemon
  automatically saves heap profiles on a memory step under
  `<cache-root>/dashboard/profiles/` (baseline, step, and follow-up with a JSON
  sidecar; see `ai-docs/manuals/ws-mcp.md#L112-L128`). Require at least one
  step profile, or a `pprof` heap taken during a step, that shows
  `CurrentWindow` or its readers (`window_read.go`) as a relevant part of the
  growth. If the profiles of one normal working week show none, close this
  ticket as dropped. The benchmark alone (~380-430 MiB with four concurrent
  readers) proves the spike can happen, not that it happens in practice.
  Rejected: reading `archives_opened` and `bytes_inflated` of slow `/audit`
  entries (copied from `ReadPage`'s Phase 2 follow-up; no HTTP `/audit` route
  calls `CurrentWindow` and `CurrentWindow` records no `ReadStats`).

## Constraints

- RAW, live-ring and cached reads never wait for a slot (revisit scope for
  large RAW `CurrentWindow` reads under `(8665)` once `(8666)` evidence exists).
- A waiting reader must stop waiting when its request is cancelled, and must not
  hold a slot while it waits for another one.
- No on-disk or API change (T0).
- Pre-change evidence gate (`(8666)`): do not start implementation until at
  least one live-daemon memory-step heap profile
  (`<cache-root>/dashboard/profiles/`, or a `pprof` heap captured during a
  step) shows `CurrentWindow` / `window_read.go` as a relevant share of heap
  growth. If one normal working week of profiles shows none, close this ticket
  as dropped.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Open Decision Queue

Last ID: (8666)

- (8665) [open] [technical] Preferred direction (lead to settle once `(8666)` heap-profile evidence exists): gate large `CurrentWindow` reads (`MaxBytes == 0 || MaxBytes > 4 MiB`, covering both RAW and archive reads, while exempting small/summary/actor-thread reads with `MaxBytes <= 4 MiB`, `MaxRecords == 1`, or `summaryOnly`, and keeping `ReadPage`'s RAW/live-ring/cache exemption unchanged) with a dedicated smaller store-wide window slot limit (1 or 2 slots, distinct from `ReadPage`'s 4 archive slots) and update `measurePeak`'s barrier parties in `page_peak_heap_bench_test.go` to match OVER keeping `CurrentWindow` strictly archive-only (which leaves RAW `window-80MiB` ungated at ~380-430 MiB and requires replacing the `window-80MiB` verification fixture with an archive-backed window). Grounding basis: `window-80MiB` has `archives: 0` (RAW rings only), `ReadPage`'s `archiveScanSlots = 4` admits all 4 benchmark readers at once, and `captureRotationBound`/`captureRotationEvidence` run on the `wsagent` actor with 2s timeouts.

## Prior Decisions

- 261226-bug-audit-call-archive-scan-and-latency-observability (2026-12-27, ticket): "Added: four store-wide slots for page scans that open archives (`page_slots.go`). RAW, live-ring and cached reads never wait. The limit covers `ReadPage` only" — bearing: supports
- ad3674acf8 (2026-12-27, commit): "Governing constraint: the call lookup limit was sized for the largest call within the scan budget, so the committed benchmark has to contain that case; benchmark only, no bound asserted." — bearing: supports
- 7077866fca (2026-12-26, commit): "The slot is taken lazily at the first archive open and held until the attempt ends, because captured lines and index scratch live that long. One slot per attempt and no lock held while waiting" — bearing: constrains
- 261208-feat-audit-compaction-window-retention-and-compaction-tool-outputs (2026-12-09, commit): "Loaded windows select kind/encoded-size offsets newest-first before decoding; selected RAW handles outlive freeze/unload/delete... No decompressed files, read caches of archive bodies" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsauditstore/{page_slots.go,window_read.go,store.go,store_view.go,page_peak_heap_bench_test.go}` and tests |
| scope.surface | internal | Internal `wsauditstore` read concurrency limiting; no API or on-disk format changes (T0) |
| scope.new_public_symbol | no | `CurrentWindow` (`window_read.go#L81`) and `Store.View` (`store_view.go#L61`) already accept `context.Context` |
| scope.new_type_contract | no | No new public types, wire formats, or persisted columns (T0) |
| scope.test_surface | existing | Existing `internal/wsauditstore/{page_slots_test.go,window_read_test.go,view_test.go,page_peak_heap_bench_test.go}` |
| complexity.reuse_points | confirmed | `archiveSlot` pattern (`page_slots.go#L1-L56`), slot test helpers (`page_slots_test.go#L20-L52`), `BenchmarkArchiveReadPeakHeap` (`page_peak_heap_bench_test.go#L38`) |
| complexity.side_effect_risk | moderate | Waiting on `CurrentWindow` must never hold `s.mu`, must respect `ctx.Done()`/`Store.Close`, and must not stall actor-thread 2s callers (`compaction_rotate.go#L49`, `pooled_compaction.go#L543`) |
| risk.correctness | moderate | Slot acquisition/release across cancellation, `Store.Close`, and actor vs off-actor callers |
| risk.fit | moderate | Must reconcile `page_slots.go` invariants, `measurePeak` barrier assumptions, and existing caller `WindowReadLimits` bounds |
| risk.test | moderate | Deterministic slot/cancellation counting tests (no elapsed-time assertions) plus `BenchmarkArchiveReadPeakHeap` base comparison |
| risk.security_or_contract | low | T0 internal read throttling; no external API, auth, or durable-store format change |

## Phases

### Phase 1: Limit concurrent large window reads

- Find who calls `CurrentWindow` and `Store.View`, and how large real windows get.
- Apply the slot rule of (8651) to `CurrentWindow`; state for `Store.View` whether
  it needs the same.
- Find out why the 1 MiB archived search holds more memory from the OS than before,
  or record that it could not be reproduced.

Verification:

- The `window-80MiB` case of the Phase 3 fixture is the measure: heap growth with
  four concurrent readers falls clearly below 380 MiB, compared with the base in
  the same run.
- Tests count slots and operations, never elapsed time.
- Cancelling a waiting reader frees nothing twice and leaves the other readers
  successful.
