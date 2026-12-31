---
title: "Canary #135 Track B #2 — 화이트보드·스냅샷 캐시 히트 전 json.Marshal 할당 절감 (T0)"
related:
  261231-refactor-canary135-backend-alloc-and-directory-churn: sibling Track A #1
  261231-refactor-canary135-render-wref-cache-and-region-split: sibling Track A #2
  270101-refactor-canary135-wsmailbox-clone-write-roots: parallel Track B #1
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d77bc0672d12b600
sage-review-completeness-reviewed: d77bc0672d12b600
promoted: 2027-01-01
completed: 2027-01-01
---

# Canary #135 Track B #2: Reduce Pre-Hit json.Marshal Allocations in Whiteboard Revisions and Dashboard Snapshot/Audit Paths (T0)

## Background

Owner-supplied profile observations (not remeasured during this grounding): in Home Mac Canary `#135`–`#137` (`586462cd0c2f`), `encoding/json.Marshal` ranked #2 in cumulative `alloc_space` (`141.58 GiB` in `#136`, `170.84 GiB` in `#137`, ~20% attributed to `wswhiteboard.(*pageData).topicRevision`; and `1.31 GiB` flat / `2.29 GiB` cum in the `+2m` startup profile on `193996d7fb63`).

A read-only audit on `develop @ 193996d7fb63c87e05aaefcaf55e3fcaaf104ea0` verified that after Track A #1 (`193996d7fb63`) and Track A #2 (`cee5de6496d8`), three self-contained pure-Go pre-hit / repeated serialization roots remain:

1. **`wswhiteboard` `topicRevision` and `projectionHash`:** `(*pageData).topicRevision` (`agents-plugin-tool/internal/wswhiteboard/render_topics.go:18-76`, called from `board_projection.go:79`, `render_units.go:99`, `render_topics.go:197`) marshals the full `TopicView` via `json.Marshal(t)` before consulting any topic reuse cache, and `projectionHash` (`board_projection.go:120`) similarly marshals full structures for digesting. Because `EntryView` embeds `Entry` with a promoted custom `Entry.MarshalJSON` (`entry_json.go:33-47`, `stream_view.go:25-42`), a plain `json.NewEncoder(hash).Encode(t)` still constructs an internal whole-value buffer, appends a newline, and allocates per-nested `Entry.MarshalJSON` buffers.
2. **`wsdashboard` `SnapshotCache` idle heartbeat (`agents-plugin-tool/internal/wsdashboard/snapshot_cache.go:127`):** `newLiveSnapshot` marshals the full live snapshot before detecting whether an idle heartbeat represents a canonical no-op.
3. **`wsdashboard` `board_audit.go:85`:** re-marshals audit payloads on reads rather than retaining immutable encoded JSON bytes per revision under the hub mutex.

## Decisions

- **Track B #2 scope (`(10892)=a`, `(10899)=a`):** Deliver three bounded, pure-Go strict-T0 units now in parallel with Track B #1:
  1. **Unit 1 — Byte-identical incremental hashing for `wswhiteboard.topicRevision` and `projectionHash`:** Replace whole-struct `json.Marshal` buffer allocations in `(*pageData).topicRevision` (`render_topics.go:18-76`) and `projectionHash` (`board_projection.go:120`) with byte-identical incremental hashing over bounded subvalues plus exact JSON punctuation (analogous to `boardRevisionHasher`), preserving exact context hash, dependency suffix (Doc/Recap, item fields/options/links, historical item snapshots, folded system entries, `MockupSrc`), promoted custom `Entry.MarshalJSON`, nil-vs-empty JSON semantics, map key sorting, HTML escaping / invalid UTF-8 handling, field order, and existing failure behavior: topicRevision ignores marshal errors, while projectionHash panics on them (render_topics.go:20-27; board_projection.go:119-126). Keep the prior `json.Marshal` implementation as a golden parity test oracle proving byte-for-byte hash equality. Use call-local buffers or capped pools that discard oversized buffers (never retain largest-ever topic buffers globally). Do not alter `TopicView`, `State.boardRevision`, client-visible HTML `Hash`, `bj1` revision, ETag, or wire JSON.
  2. **Unit 2 — Pre-marshal idle heartbeat no-op check in `wsdashboard/snapshot_cache.go`:** Add a pre-marshal canonical comparison / no-op fast path in `snapshot_cache.go` so unchanged idle heartbeats skip full-snapshot `json.Marshal`. Do NOT rely on naive `reflect.DeepEqual(snap, parsed.snap)` as a JSON-equivalence proof (due to `omitempty`, normalization, and map/pointer semantics). Strictly preserve `SnapshotCache` ownership / caller-reuse safety (`snapshot_cache.go:111-112`, no shared mutable alias comparisons), parse normalization including `RecoverEndUnknown` (`:164`), `UpdatedAt` exclusion, `holderId`/`holderSeq` exclusion only from canonical change detection (`:167-170`), `InProcessLive` transitions, evidence folding, and failed-publish preservation of prior state. Any unproven / non-canonical case falls back to the existing canonical marshal/parse path.
  3. **Unit 3 — Per-revision cached immutable JSON bytes in `wsdashboard/board_audit.go`:** Cache encoded JSON bytes on revision updates (`changedLocked`) under the existing hub mutex so `current()` returns immutable bytes and sequence coherently without repeated marshaling; avoid lock inversion or holding mutexes across socket I/O.
- **Compatibility Tier (`release-compatibility.md`):** **T0 transparent.** Strictly private hashing and caching changes with unchanged persisted JSON, rendered HTML, `bj1`/theme revisions, `State.boardRevision`, ETags, SSE framing/resume baselines, MCP schemas, and config/rsrc manifests.
- **Rejected / Explicitly Deferred (`(10899)=a`):**
  - *Dropping `snapshot_cache.go` now (`(10899)` option `b`)* or *holding all of Track B #2 until post-reload pprof (`(10899)` option `c`)*: rejected because all three units are self-contained, strict-T0, non-overlapping with Track B #1 and frontend navigation, and benchmark-verifiable now.
  - *Multi-viewer SSE shared JSON byte cache (`board_json.go`/`sse_stream.go`/`stream_cache.go`/`stream_json_cache.go`)*: explicitly deferred until post-reload `193996d7fb63` steady-state pprof measures multi-viewer encoding share.
  - *Generation-cached `TopicView` digest across `projection.go` / `board_db_display.go` / `mcp/dashboard_*.go`*: explicitly deferred as a separate structural change requiring full writer/dependency inventory.
  - *Unattributed ~80% `json.Marshal` remainder and `MarshalIndent` sites*: explicitly deferred until post-reload `193996d7fb63` steady-state pprof supplies caller stacks.
  - *Plain `json.NewEncoder(hash).Encode(t)` alone*: rejected because `encoding/json` still allocates a full-value internal buffer, appends a newline, and allocates per-nested `Entry.MarshalJSON`.

- **(10907) Technical verification clarification — field coverage (auto-confirmed from design review autonomous issue):** Add reflection-backed field-coverage checks that fail when a JSON-visible field or nested shape used by the Unit 1 hashing or Unit 2 comparator is unaccounted for. Exercise accounted fields against the legacy JSON oracle, respecting custom MarshalJSON boundaries. Rejected: relying only on hand-picked parity fixtures, which can leave newly added fields untested. This verifies the existing byte-identity and conservative-fallback commitments.
- **(10908) Technical verification clarification — legacy failure and normalization edges (auto-confirmed from design review autonomous issue):** Explicitly test topicRevision's marshal-failure result (context plus reference suffix, no partial topic JSON) and the raw-document distinction hidden by RecoverEndUnknown in held.snap. Preserve the already-required legacy behavior and fallback; introduce no new output or error contract.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Binding manuals: `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`.
- Zero frontend JS/TS/CSS/template changes and zero edits to `TopicView`, `view.go`, `board_nodes`, footer, or navigation (zero overlap with `270101-feat-wb-topic-nav-bottom-anchor` and Track B #1 `wsmailbox`/`mcp`).
- Published `BoardProjection` and nested maps remain immutable (`board_projection.go:27,45-46`); parsed snapshots remain immutable/shared with per-publish wrappers (`snapshot_cache.go:100-108,313-337`); hosted `Publish` checks owner identity under `d.live.mu` and publishes the daemon cache plus a valid LiveSnapshot to an available LiveSnapshotHolder before wake (`live_hosted.go:241-265`).
- Any scratch/pool buffer in Unit 1 must enforce an explicit max retained byte cap and discard oversized buffers (`performance.md`); Unit 3 retains only the single active revision's immutable bytes.
- Run mandatory final-head `TestCommonCodeHasNoHarnessNameBranch` per `rule.wsagent-harness-name-guard` for `internal/wsdashboard` edits.
- Follow `rule.unified-test-wait-criteria` (`testing.md`) and `policy.worker-race-test-scope` (targeted `-race -run`, not mega-package `-race`).

Grounded on `develop @ 193996d7fb63c87e05aaefcaf55e3fcaaf104ea0`; the ticket branch's production tree matches that base. Paths below are relative to `agents-plugin-tool/internal/` unless fully qualified.

- `wswhiteboard/render_topics.go#L18-L76` hashes the JSON-visible TopicView representation, not every Go field: embedded Entry's promoted marshaler omits EntryView's extra display fields (`stream_view.go#L25-L42`, `entry_json.go#L33-L47`). Keep that exact representation. `projectionHash` also serves TopicProjection, fragment, context and dependency-wrapper callers (`board_projection.go#L111-L134`, `board_nodes.go#L307`, `board_node_keys.go#L16-L30`); the dependency wrapper contains Data any.
- `wsdashboard/snapshot_cache.go#L119-L143` currently compares exact beat bytes after zeroing UpdatedAt; holder fields remain in those bytes. Only canonical change detection excludes holderId/holderSeq (`#L159-L174`). Per-publish wrappers, output-rate updates and usageSeq still run on heartbeats (`#L315-L337`); `InProcessLive` is separate from wire JSON (`wslive/snapshot.go#L222`).
- `wsdashboard/board_audit.go#L62-L86` creates idle revision zero without calling changedLocked; changedLocked is called at lines 105, 194 and 241. `sse_stream.go#L376-L386` calls current before sequence deduplication. The state-response paths also marshal at `board_audit.go#L173-L195`; the Notify reply at line 218 is a separate payload. Existing current returns independently encoded bytes per call; cached-byte sharing is an implementation acceptance requirement.
- Local Go 1.26.2 `/opt/homebrew/Cellar/go/1.26.2/libexec/src/encoding/json/stream.go#L204-L238` encodes the whole value before writing it, including its newline. Repository analogy: `wswhiteboard/board_revision.go#L171-L208` strips that newline from encoded subvalues.
- The historical pprof ranks, sizes and attribution above remain Owner-supplied context; no profile artifacts were inspected here. Future byte identity, allocation reduction and concurrency safety require the phase's tests and benchmarks.

## Prior Decisions

- 6f99d236acfb (2027-01-01, commit): "Cache unresolved authored plans rather than live target values so board changes still invalidate only referenced destinations." — bearing: constrains
- 93cad9af414d (2026-12-26, commit): "Invariant: LiveSnapshot.parsed is never written after publication." — bearing: constrains
- dc5b814eada4 (2026-12-26, commit): "TestLiveShareFailedPublish now drives a real marshal failure (NaN output rate) as well as a parse failure, and checks that neither wakes the live stream." — bearing: constrains
- 7916c06ce1c9 (2026-12-12, commit): "Heartbeat reuse publishes a new shallow parsedSnapshot wrapper, preserving retained readers across setLive with zero extra parses." — bearing: constrains
- f1ec5da5d2ab (2026-12-11, commit): "Content hashes and projections remain unthemed and immutable; ThemeFragment returns a themed value without changing canonical hashes." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Decisions and Phase 1 name wswhiteboard/render_topics.go, board_projection.go and wsdashboard/snapshot_cache.go, board_audit.go. |
| scope.surface | cross-module | Phase 1 spans wswhiteboard and wsdashboard; existing hashes and snapshot publication feed board JSON and SSE. |
| scope.new_public_symbol | no | Decisions constrain this to private hashing and caching changes; topicRevision, projectionHash, newLiveSnapshot and boardAuditRecord are private. |
| scope.new_type_contract | no | Decisions preserve TopicView, wire JSON, SnapshotCache ownership and existing observable contracts; private caches retain current data. |
| scope.test_surface | existing | Existing wref_board_test.go, render_cache_bench_test.go, snapshot_cache_beat_test.go, snapshot_cache_share_test.go and board_audit_test.go; new cases and golden oracles are required in Phase 1. |
| complexity.reuse_points | confirmed | wswhiteboard/board_revision.go#L171-L208; wsdashboard/snapshot_cache.go#L119-L143 and #L315-L337; board_audit.go#L62-L86. |
| complexity.side_effect_risk | moderate | Shared snapshot wrappers, liveMu, hub mutex, seq and wake channels are existing publication state; snapshot_cache.go#L284-L337 and board_audit.go#L47-L86. |
| risk.correctness | high | Exact existing JSON hash bytes include promoted MarshalJSON, nil/empty values and dependency suffixes; render_topics.go#L18-L76 and entry_json.go#L33-L47. |
| risk.fit | moderate | Three private units in two packages; projectionHash also accepts dependency-wrapper Data any, board_node_keys.go#L16-L30. |
| risk.test | moderate | Existing heartbeat/share/audit tests cover behavior; direct topic/projection golden parity, marshal-count and cached-byte concurrency coverage are planned additions. |
| risk.security_or_contract | high | Phase 1 must preserve hashes, ETags, SSE framing/resume, immutable publication and caller isolation; Decisions specifies strict T0 and snapshot_cache.go#L111-L114 documents ownership. |

## Phases

### Phase 1: Byte-identical incremental topic/projection hashing, pre-marshal snapshot heartbeat no-op, and cached board audit bytes

Implement Units 1 (`wswhiteboard` `topicRevision` + `projectionHash` incremental byte-identical hashing), 2 (`wsdashboard/snapshot_cache.go` pre-marshal idle heartbeat no-op check), and 3 (`wsdashboard/board_audit.go` per-revision cached immutable JSON bytes) in one pure-Go strict-T0 phase.

**Verification boundary:**
- **Field coverage (10907):** Cover the JSON-visible fields and nested shapes of TopicView, TopicProjection, projectionHash dependency inputs and wslive.Snapshot with reflection-backed checks; fail tests on unaccounted fields and compare exercised hash cases against the legacy oracle. Respect Entry's promoted MarshalJSON boundary rather than treating EntryView display-only fields as serialized data. Verify that comparator field mutations cannot silently reuse stale state; canonical exclusions and any unproven cases retain the existing equality/fallback behavior.
- **Unit 1 (`internal/wswhiteboard`):** Golden oracle parity tests verifying byte-identical hashes against the legacy `json.Marshal` oracle across normal topics, folded history (`TestWrefTopicCacheTracksFoldedHistoryDependencies`), custom `Entry.MarshalJSON`, nil-vs-empty slices/maps, HTML escaping (`<`, `>`, `&`), invalid UTF-8, sorted map keys, `MockupSrc` / reference dependency changes, and error paths, including a topic marshal failure that leaves no partial topic bytes in the context-plus-reference hash; plus matched before/after `-bench -benchmem` benchmarks for warm topic keys and projection hashing.
- **Unit 2 (`internal/wsdashboard`):** Existing `snapshot_cache_beat_test.go` and `snapshot_cache_share_test.go` plus new tests for pre-marshal idle heartbeat no-op, caller-mutation/reuse isolation, `RecoverEndUnknown` normalization, `UpdatedAt`/`holderId`/`holderSeq` canonical exclusion, `InProcessLive` transitions, evidence folding, failed-publish state preservation, and `omitempty`/map/pointer edge cases. Include an ended agy-native agent published first without endUnknown and then with endUnknown true: normalization of held.snap must not hide the raw-document canonical change; use the existing marshal/parse path when equality is unproven. Add field-coverage cases for this comparator; plus matched before/after `-bench -benchmem` heartbeat benchmarks.
- **Unit 3 (`internal/wsdashboard`):** `board_audit` hub tests verifying single marshal per revision, immutable slice safety across concurrent `current()` readers, and revision invalidation.
- Run from `agents-plugin-tool/`: `go test ./internal/wswhiteboard/... ./internal/wsdashboard/...`; targeted concurrent coverage `go test -race ./internal/wsdashboard -run '^(TestLiveShareConcurrentReaders|TestLiveShareFoldIsolation|TestLiveShareFailedPublish|TestBoardAuditDedupCleanAndSessionIsolation|TestBoardAuditDiscardsMutatedInFlightResults|TestBoardAuditStreamHydratesAndPushes)$'`, extended with exact names of new concurrent cache tests; and mandatory final-head `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'` (`harness_name_scan_test.go:614`).
- Existing heartbeat baselines: `go test ./internal/wsdashboard -run '^$' -bench '^(BenchmarkSetLiveIdleHeartbeat|BenchmarkPublishTwoCaches)$' -benchmem`. `BenchmarkRenderCacheDependencyKey` in `wswhiteboard/render_cache_bench_test.go` is supporting projectionHash coverage; direct warm topic-key and projection-hash fixtures/golden oracles are new work. Run matched baseline/final fixtures with identical inputs and settings. Package and benchmark runs use local non-exclusive `exec.locked` while remote hosts remain offline.

### Result (7d2ae02f63c4) - 2027-01-01

- Streamed the JSON for topic and projection hashes in field order with call-local scratch. Legacy marshal oracles and reflection checks cover promoted entry encoding, map ordering, nil and empty inputs, reference suffixes and marshal failures. The forward merge of `735f90cbf7a3` added `LatestMessageEntry` to the topic node key and the strict test inventory now checks it.
- A heartbeat can skip marshaling only when the held parse matched its own input and the incoming values match that owned parse. Any uncertainty, including recovery of a missing end marker, keeps the prior encode path. Audit records publish immutable JSON together with the sequence and wake channel under the hub lock. Readers retain old revisions safely and perform I/O after unlocking.
- T0 transparent against `v0.57.1`. No wire, persistence, frontend, manifest or compatibility manual changes.

**Verification**

- Full `go test -count=1` passed for `./internal/wswhiteboard/...` with 1,251 top-level tests, 8,581 passes including subtests, 6 skips and 0 failures. All four formerly failing latest-message cases passed.
- The initial dashboard run exhausted the default 10-minute package budget. The full `./internal/wsdashboard/...` rerun with `-timeout 35m` passed 4,938 top-level tests, 12,281 including subtests, with 8 skips and one failure. `TestStreamAndHistoryFollowTheCookie` passed on rerun. `TestSessionPagesCarryScriptHooks` failed identically on `735f90cbf7a3` with all 14 changed paths restored via Go overlay. The unchanged expectation at `pages_render_test.go:123` omits the intervening `rsbadges` element in `assets/dashboard.tmpl:436`. Home Main accepted separate handling under Dogfood #691.
- Targeted race checks passed 13 top-level tests and 35 including subtests. All three guards passed (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestCommonCodeHasNoHarnessNameBranch`). `go vet` passed for Darwin, Linux and Windows on both packages. Zero warnings. Whitespace and local identity scans passed.
- Four independent large reviews cleared `735f90cbf7a3..7d2ae02f63c4` for correctness, fit, tests and performance. Fit noted optional cleanup of the input aliases, heartbeat wrapper and hasher documentation. No review repairs were required.

**Matched benchmarks**

Each cell gives median ns/op, B/op and allocs/op on Go 1.26.2 darwin/arm64 under a single non-exclusive local lock. All three builds used the same benchmark files with Go overlays and `-benchmem -cpu=2 -benchtime=300ms -count=3`.

| Benchmark | Original `49c1e7218840` | Review base `735f90cbf7a3` | Candidate `7d2ae02f63c4` |
|---|---:|---:|---:|
| RenderCacheDependencyKey | 63110 / 61845 / 978 | 66865 / 61792 / 978 | 63450 / 48622 / 982 |
| TopicRevisionWarm/medium | 151607 / 95844 / 1392 | 158704 / 96058 / 1392 | 129360 / 42565 / 1317 |
| TopicRevisionWarm/large | 497941 / 335739 / 4867 | 556852 / 338444 / 4867 | 409130 / 146038 / 4589 |
| ProjectionHashTopic | 40462 / 33689 / 224 | 44097 / 33690 / 224 | 44615 / 3456 / 22 |
| ProjectionHashFragment | 32105 / 33096 / 4 | 35777 / 33133 / 4 | 33444 / 608 / 8 |
| BoardAuditCurrent | 3352 / 4240 / 2 | 3540 / 4240 / 2 | 8.985 / 0 / 0 |
| SetLiveIdleHeartbeat | 15219 / 8257 / 20 | 16843 / 8258 / 20 | 2488 / 1056 / 5 |
| PublishTwoCaches/content/small | 185362 / 115042 / 2260 | 223716 / 115020 / 2260 | 196039 / 115059 / 2260 |
| PublishTwoCaches/content/large | 888199 / 568333 / 7818 | 994960 / 566800 / 7818 | 1186384 / 568208 / 7818 |
| PublishTwoCaches/heartbeat/small | 16796 / 9315 / 25 | 16043 / 9379 / 25 | 5718 / 2176 / 10 |
| PublishTwoCaches/heartbeat/large | 72053 / 52395 / 25 | 73280 / 52465 / 25 | 10528 / 2176 / 10 |

The dependency key and fragment hash each added four allocations while reducing bytes. Large changing-content publish time varied across runs. Alternating the candidate and review base in ABBA order for six one-second samples per build gave medians of 910,031 ns/op on the base and 926,267.5 ns/op on the candidate, both at 7,818 allocations/op. These measurements cover synthetic fixtures only.
