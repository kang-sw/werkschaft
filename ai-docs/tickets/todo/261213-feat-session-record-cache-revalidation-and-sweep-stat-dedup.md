---
title: "세션 레코드 캐시 메타데이터 재검증·상한 도입 및 정기 스윕 중복 stat·무조건 무효화 제거 (T0)"
related:
  261212-feat-session-index-hot-archive-buckets-and-lazy-load: "Sibling Track A (disjoint seams): removes 5-minute all-history ReadDir sweeps and introduces hot/archive buckets; explicitly leaves hot-path sessionRecordCache blind TTL and per-sweep invalidation outside its scope."
  261212-bug-daemon-hotpath-cache-alloc-and-tracker-poll: "Dropped prior-art ticket that diagnosed the 3s blind TTL and established T0 metadata-revalidation and touch-guard contracts ((3639), (3647))."
---
# Session Record Cache Metadata Revalidation, Bounds, and Periodic Sweep Stat/Invalidation Deduplication

## Background

An authenticated live `/api/self/metrics` probe on Home Mac daemon PID `26305` (`70303296f1`, `0.55.6-dev`, ~46 minutes steady-state uptime, ~8,291 registered sessions) confirmed steady-state File I/O (`45.6 ops/s`) and CPU (`7.9%` ps avg) are stable, but surfaced three concrete, unowned File Access and memory hotspots (File Access is the #1 performance priority under `ai-docs/manuals/performance.md`):

1. **`mcp/session_record_cache.go:202:read_file` — `26,251` misses vs `14,591` hits (`35.7%` hit rate) and unbounded map growth:**
   - `sessionRecordCache` (`agents-plugin-tool/internal/mcp/session_record_cache.go`) has **no entry or byte cap and no eviction policy**, allowing resident entries to accumulate unboundedly as historical sessions are touched (contributing to daemon RSS growth from `1.47 GiB` to `1.91 GiB` / `942 MiB` heap alloc over 46 minutes).
   - Entries expire after a blind 3-second TTL (clamped 2–5s) and immediately increment `record_cache_misses` and call `wsstate.ReadFile` + `json.Unmarshal` without checking file metadata (`stat`/mtime/size) first, bypassing the stat-aware `wsdashboard.FileCache` fallback whenever shared `SessionRecordCaches` is active.
2. **`wsdashboard/registry.go:365:stat` — `67,540` cumulative `stat` calls (#1 file-I/O site, ~8.15 stats/session over 46m):**
   - `readRegistrationListedDetail` (`agents-plugin-tool/internal/wsdashboard/registry_listed.go`) already loads and parses a row's `Registration` during `Index.Refresh`, yet `refreshListed` -> full lane read (`index_persistence.go`, `index.go`) immediately calls `readRegistration(..., 0)` -> `ReadRegistrationFresh`, bypassing the 2s lease and executing a duplicate `wsstate.Stat` at `registry.go:365` on the very same sweep.
3. **Unconditional cache invalidation before periodic 5-minute safety sweep reads (`wsdashboard/file_cache.go:154:stat` `14,344` calls + forced `sessionRecordCache` misses):**
   - Non-live dashboard full reads unconditionally invoke `invalidateSession` (`agents-plugin-tool/internal/mcp/dashboard_sessions_sweep.go`, deleting shared `sessionRecordCache` entries via `forgetReply`/`forgetKey` and clearing `FileCache`) and `SnapshotCache.Invalidate` (`agents-plugin-tool/internal/wsdashboard/agent_sessions.go`, calling `FileCache.InvalidateUnder`) before reading — even during periodic 5-minute safety sweeps on unchanged rows.

Sibling ready ticket `261212-feat-session-index-hot-archive-buckets-and-lazy-load` removes the 5-minute all-history `ReadDir` sweep, but explicitly leaves hot-path cache mechanics outside its ownership boundary. Prior hot-path ticket `261212-bug-daemon-hotpath-cache-alloc-and-tracker-poll` was dropped after partial landing for re-evaluation from live measurements; this ticket captures the live-measured, unowned T0 subset cleanly.

## Decisions

- `(3784)=a` (Owner confirmed): Create a dedicated T0 hot-path File I/O ticket disjoint from `261212-feat-session-index-hot-archive-buckets-and-lazy-load`, promote it to `ready/`, and implement promptly covering (1) `sessionRecordCache` metadata revalidation, bounds, and telemetry, (2) same-sweep duplicate registration `stat` elimination, and (3) gating periodic safety-sweep invalidation away from unchanged rows.
  - Rejected: `(3784)=b` (park in `todo/` until `261212` lands) and `(3784)=c` (close probe topic without creating a ticket).
- **Compatibility Tier — T0 transparent:** Pure process-local cache revalidation/eviction, in-process sweep parameter passing, and additive `/api/self/metrics` fields. Zero on-disk format changes (`key.json`, `agenda.json`, `todos.json`, `whiteboard.json`, `registration.json`), zero SQLite schema changes, zero MCP tool/argument or `/mcp` hello changes, and zero manifest/config schema changes. Old binaries read and write the exact same files with no degradation or overwrite loss.
- `(3786)` (technical, auto-confirmed): **`sessionRecordCache` metadata revalidation on TTL expiry (carrying forward verified contracts from `(3639)` and `(3647)`).**
  - When a resident entry in `sessionRecordCache.readShared` (`agents-plugin-tool/internal/mcp/session_record_cache.go`) is past its TTL (default 3s, clamped 2–5s), perform one `wsstate.Stat` and compare file metadata using `wsstate.SameFileMetadata` (treating timestamps inside the `fileCacheRacyWindow` as potentially changed).
  - If unchanged, renew the entry's TTL in place without calling `wsstate.ReadFile` or `json.Unmarshal`.
  - If changed (or stat/file identity differs, or within the racy window), capture metadata with the read and recheck after reading (matching `whiteboard_nudges.go` `discoverRecord` / `wsdashboard.FileCache`) so an atomic replace between stat and read cannot pin stale bytes.
  - Negative-cached missing entries also revalidate via `wsstate.Stat` after TTL: if still `os.ErrNotExist`, renew without a read; if now present, load and cache.
  - Callers that already bypass the shared cache for authoritative reads (`261128` prior decision) keep uncached reads. Own-process `touch` (`Chtimes` on the activity mark) keeps no metadata write-through (`touchGuardWindow` bounds rereads to at most 1 per key per hour per process, avoiding stamping an external same-size replacement as cached bytes).
  - Rejected: lengthening the blind TTL without `stat` (delays visibility of external standalone `ws-mcp` CLI writes); relying on root `sessions/` directory mtime alone (nested `sessions/<key>/key.json` atomic replaces do not move the parent `sessions/` mtime).
- `(3787)` (technical, auto-confirmed): **Bounded `sessionRecordCache` residency + additive `/api/self/metrics` counters.**
  - Bound `sessionRecordCache` by **both entry count and total resident bytes** (default caps: `2,048` entries and `16 MiB` total cached payload bytes, evicting least-recently-used entries on insertion so active working-set records remain hot while 8,000+ cold sessions cannot grow heap/RSS unboundedly). Keep caps configurable via internal options for deterministic unit tests.
  - Expose additive T0 counters in `/api/self/metrics` (`record_cache_revalidated`, `record_cache_entries`, `record_cache_bytes`, `record_cache_evictions`, `record_cache_invalidations`) alongside existing `record_cache_hits` and `record_cache_misses`. Preserve existing counter names and semantics: a TTL expiry that revalidates unchanged via `stat` without `ReadFile` counts as a hit and increments `record_cache_revalidated` (not `record_cache_misses`).
  - Rejected: leaving `sessionRecordCache` unbounded (violates `ai-docs/manuals/performance.md` bounded-cache requirement and contributes to daemon RSS drift); renaming or changing the meaning of existing `record_cache_hits` / `record_cache_misses` counters.
- `(3788)` (technical, auto-confirmed): **Same-sweep duplicate registration `stat` elimination (`wsdashboard`).**
  - Pass the parsed `Registration` already produced by `readRegistrationListedDetail` (`agents-plugin-tool/internal/wsdashboard/registry_listed.go`) into that same serialized full lane read (`index_persistence.go` / `index.go` `refreshListed`) when the row's directory stamp is unchanged and not flagged for forced revalidation, removing the duplicate `ReadRegistrationFresh` (`wsstate.Stat` at `registry.go:365`) on that sweep.
  - Retain `ReadRegistrationFresh` unconditionally on every authoritative or change-driven path: changed/revalidation-flagged rows, HTTP `/nudge`, `session_hire` validation/settlement, `config_proposals` double-checks, `insights_backfill`, and retention pruning (`/meta/prune`, `PruneRegistrations`).
  - Rejected: extending `ReadRegistration`'s 2s lease globally (weakens freshness guarantees for `/nudge` and authorization double-checks); modifying directory-stamp or cold-membership scheduling owned by `261212-feat-session-index-hot-archive-buckets-and-lazy-load`.
- `(3789)` (technical, auto-confirmed): **Separate periodic safety-sweep reads from explicit/wake invalidation.**
  - Retain immediate `invalidateSession` (`dashboard_sessions_sweep.go`) and `SnapshotCache.Invalidate` (`agent_sessions.go`) on every explicit/change-driven full read (`/nudge`, in-process writer notifications, explicit refresh/authorization paths).
  - For periodic 5-minute safety-sweep reads (`Index.Refresh` backstop on unchanged/unflagged rows), skip pre-read blanket cache deletion and let `sessionRecordCache`'s 3s metadata revalidation (`(3786)`) and `FileCache`'s 5s metadata validation verify file metadata on disk. Because the 5-minute sweep interval far exceeds both 3s and 5s TTLs, external disk edits are still caught by metadata `stat` on the sweep without forcing redundant `ReadFile`/JSON decode or double `stat` on unchanged rows.
  - Rejected: disabling invalidation on `/nudge` or writer notifications (would delay live dashboard/whiteboard freshness after writes); modifying the 5-minute sweep cadence or cold archival lifecycle owned by `261212-feat-session-index-hot-archive-buckets-and-lazy-load`.

## Constraints

Copy of applicable `AGENTS.md` `### Implementation Conventions` rows for this ticket's scope:

| paths | manual |
|---|---|
| `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-tool/internal/mcp/` | `ai-docs/manuals/ws-mcp.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |

- **Disjoint boundary with `261212-feat-session-index-hot-archive-buckets-and-lazy-load`:** Do not touch archive/bucket directory layouts, SQLite schema/tables, rail Load More pagination, or the 5-minute sweep's cold-membership lifecycle. Confine edits to `internal/mcp` (`session_record_cache.go`, `dashboard_sessions_sweep.go`, `dashboard_sessions.go`, telemetry wiring) and `internal/wsdashboard` (`registry_listed.go`, `index_persistence.go`, `index.go`, `agent_sessions.go`, `/api/self/metrics` projection) plus focused tests.
- **Immutability & race safety:** Any cached bytes/records shared across goroutines or returned from `sessionRecordCache` must be immutable or safely copied before caller mutation; eviction and metadata revalidation must be race-free under `go test -race`.
- **External CLI visibility & Windows NTFS safety:** External standalone `ws-mcp` writes via `writeFileAtomic` (temp+rename) and in-place edits must remain visible on the next TTL metadata revalidation, respecting `fileCacheRacyWindow` and `wsstate.SameFileMetadata` semantics across macOS, Linux, and Windows.
- **Testing discipline:** Follow `ai-docs/manuals/testing.md` (event-driven/fake-clock synchronization, no flaky wall-clock sleeps). Follow `ai-docs/manuals/performance.md` (measure before/after file-operation counts on a multi-session sweep fixture and record exact counts in `### Result`).

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/file_cache.go` — `FileCache` per-file metadata revalidation (`wsstate.SameFileMetadata`) and `fileCacheRacyWindow` race guard.
- `agents-plugin-tool/internal/mcp/whiteboard_nudges.go` — `discoverRecord` read-and-recheck stamp pattern preventing stale-byte pinning on concurrent atomic replace.
- `agents-plugin-tool/internal/wsdashboard/index_persistence.go` & `registry_listed.go` — `DirStamp` skipping and `readRegistrationListedDetail` parsing during `Index.Refresh`.
- `agents-plugin-tool/internal/wsdashboard/self_metrics.go` (or equivalent `/api/self/metrics` handler) — existing `record_cache_hits` / `record_cache_misses` telemetry projection.

## Phases

### Phase 1: Metadata-Revalidated Bounded `sessionRecordCache`, Same-Sweep Registration Reuse, and Sweep Invalidation Gating (T0)

1. **`sessionRecordCache` metadata revalidation, bounded LRU cap, and telemetry (`agents-plugin-tool/internal/mcp/session_record_cache.go` and metrics wiring):**
   - Replace blind post-TTL `wsstate.ReadFile` in `readShared` with `wsstate.Stat` + `wsstate.SameFileMetadata` revalidation (respecting `fileCacheRacyWindow` and post-read metadata recheck on load) for both present and negative-cached missing entries (`(3786)`).
   - Add bounded entry-count and byte-size caps (`2,048` entries / `16 MiB` defaults, overridable in tests) with LRU eviction preserving active working-set entries (`(3787)`).
   - Expose additive `/api/self/metrics` counters: `record_cache_revalidated`, `record_cache_entries`, `record_cache_bytes`, `record_cache_evictions`, `record_cache_invalidations` while keeping existing `record_cache_hits` and `record_cache_misses` compatible (`(3787)`).
2. **Same-sweep registration reuse (`agents-plugin-tool/internal/wsdashboard/registry_listed.go`, `index_persistence.go`, `index.go`):**
   - Thread the already-parsed `Registration` from `readRegistrationListedDetail` into that same serialized full lane read when the listed row is unchanged and not flagged for forced revalidation, eliminating the duplicate `ReadRegistrationFresh` (`registry.go:365:stat`) on unchanged sweep rows while keeping `ReadRegistrationFresh` on all changed, `/nudge`, authorization, backfill, and prune paths (`(3788)`).
3. **Gate periodic safety-sweep invalidation (`agents-plugin-tool/internal/mcp/dashboard_sessions_sweep.go`, `agents-plugin-tool/internal/wsdashboard/agent_sessions.go`, `index.go`):**
   - Keep immediate `invalidateSession` and `SnapshotCache.Invalidate` on `/nudge`, writer notifications, and explicit refresh/auth paths.
   - Skip pre-read blanket cache invalidation on periodic 5-minute safety-sweep reads of unchanged/unflagged rows so `sessionRecordCache` metadata revalidation and `FileCache`'s 5s metadata validation verify disk state without forcing redundant `ReadFile`/decode or double `stat` (`(3789)`).

Verification:

- Go tests with `-race` and `go vet`:
  - Focused and package `-race` tests across `./internal/mcp/...` (remember `-timeout 40m` for full `./internal/mcp/...`) and `./internal/wsdashboard/...`, plus `go vet ./internal/mcp/... ./internal/wsdashboard/...` and `git diff --check`.
- Required unit/regression tests (deterministic fake clock, no wall-clock sleeps):
  1. **Metadata revalidation (`internal/mcp`):** After advancing the fake clock past TTL (>3s) on unchanged `key.json` and optional part files, `readShared` executes 1 `stat` and **0** `ReadFile` calls, increments `record_cache_revalidated`, and leaves `record_cache_misses` at 0; an external `writeFileAtomic` edit (including same-size replace or write inside `fileCacheRacyWindow`) triggers a reread and returns new contents; a concurrent replace ordered between stat and read does not pin stale bytes; a negative-cached missing file revalidates via `stat` and observes subsequent creation; own-process `touch` preserves `(3647)` behavior.
  2. **Bounded cache & telemetry (`internal/mcp` + `internal/wsdashboard`):** Inserting entries past either the entry cap or byte cap evicts cold entries while retaining recently accessed active entries; `record_cache_entries`, `record_cache_bytes`, `record_cache_evictions`, `record_cache_revalidated`, and `record_cache_invalidations` match exact counts and appear in `/api/self/metrics` without breaking `record_cache_hits` / `record_cache_misses`.
  3. **Same-sweep registration dedup (`internal/wsdashboard`):** On a multi-session `Index.Refresh` fixture with unchanged listed rows, `registration.json` `wsstate.Stat` count drops by 1 per full-read row (no redundant `ReadRegistrationFresh`), while `/nudge`, changed rows, `session_hire`, `config_proposals`, and prune paths still invoke fresh reads.
  4. **Sweep vs nudge invalidation (`internal/mcp` + `internal/wsdashboard`):** A periodic safety sweep over unchanged sessions performs **0** redundant `ReadFile` calls on unchanged session records and avoids pre-read `FileCache.InvalidateUnder` while still detecting external disk mutations via metadata `stat`; `/nudge` and explicit writer notifications continue to invalidate immediately and reflect changes without waiting for TTL.
  5. **Per-action file-op measurement (`performance.md`):** Measure before vs after `stat` and `read_file` counts on a multi-session sweep fixture and record exact numbers, executed tests, skips, and warnings in `### Result`.
