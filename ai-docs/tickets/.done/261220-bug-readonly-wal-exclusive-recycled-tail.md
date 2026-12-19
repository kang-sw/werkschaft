---
title: "0.56 EXCLUSIVE 메타데이터 WAL 재사용 테일·크기 제한 프리플라이트 오탐 수정"
related:
  261217-epic-consolidate-adapter-shards-into-core-holder: first-crossing 0.55 -> 0.56 preflight bug discovered during live dogfood cutover
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 1d8b6be597a2d79b
sage-review-design-reviewed: 1d8b6be597a2d79b
completed: 2026-12-20
---

# Fix 0.56 Read-Only WAL Preflight False Refusal on Recycled EXCLUSIVE Metadata WALs

## Background

During the first live Home Mac `0.55.13-dev -> 0.56.0-dev` cutover attempt on `f79352c522b7` (after cleanly draining all hosted leads via `SleepIdle` to zero visible live sessions and zero Core holder children), the `0.56` native preliminary preflight (`wsdashboard/ensure.go` -> `holder_cutover.go` -> `holder_cutover_records.go` -> `wsmeta.VisitHolderRecords` -> `wssqlite.OpenReadOnlySnapshot`) safely blocked before predecessor replacement with `holder records` + `wal` indicators (leaving `0.55.13-dev` and `daemon-minor-floor=0.55` intact).

Source audit and isolated end-to-end reproductions against both macOS SQLite 3.51.0 and the repository's pinned `modernc.org/sqlite v1.30.2` (SQLite 3.46.0) confirmed two genuine normal-writer WAL layouts produced by `wsmeta/store.go` (identical between `0.55.13-dev` `ff79ace4ab55` and `0.56.0-dev` `f79352c522`) that `wssqlite/readonly_wal.go` currently rejects as malformed/incomplete:

1. **Recycled stale-salt suffix frames after `PASSIVE` checkpoint (no `-shm`):** `wsmeta/store.go` opens `metadata.sqlite` in `EXCLUSIVE` locking mode before enabling WAL (using SQLite's in-memory heap WAL index with no `-shm` file), disables `wal_autocheckpoint`, and runs asynchronous `PASSIVE` checkpoints (`TRUNCATE` runs only on explicit `Checkpoint`/`Close`). After a completed `PASSIVE` checkpoint, the next write (such as `SleepIdle` persisting a slept lead's state) rewinds the WAL to frame 0 with incremented `checkpointSeq` and `salt1` and randomized `salt2`, physically leaving one or more older generations of frames in the tail of `metadata.sqlite-wal`. Because no `-shm` exists, `wssqlite/readonly_wal.go` scans every physical frame and rejects the first older-salt frame with `wssqlite: WAL is malformed: frame %d salt mismatch` (reproduced with both single-generation and multi-generation stale suffixes).
2. **Non-frame-multiple `journal_size_limit` (`16 MiB`) trailing fragment:** `wsmeta/store.go` configures `PRAGMA journal_size_limit = 16777216` (`16 MiB`). When SQLite recycles an oversized WAL, the first commit truncates the file to `max(16777216, currentFrameEnd)` without frame-size alignment. For 4 KiB pages (32-byte WAL header + 4,120-byte frames), `(16777216 - 32) mod 4120 = 544` trailing bytes remain at EOF — including the boundary case where all 4,072 full frames belong to the current committed generation and only the 544-byte partial frame (including its complete 24-byte header) of old frame 4,073 remains at EOF (with zero preceding full stale frames). `wssqlite/readonly_wal.go` unconditionally rejects non-zero frame remainders before inspecting salts with `wssqlite: WAL is incomplete: 544 trailing bytes do not form a frame`.

Any downstream `0.55.x -> 0.56.0` installation whose `metadata.sqlite` has performed a `PASSIVE` checkpoint or retained an oversized WAL at `16 MiB` can hit this first-crossing refusal.

## Decisions

- **(6155)=a (Owner-confirmed):** Fix `wssqlite/readonly_wal.go` on `develop` so `0.56` first-crossing holder preflight reads valid recycled `EXCLUSIVE` `metadata.sqlite` WAL files (both older-salt suffix frames and `16 MiB` `journal_size_limit` trailing old-salt fragments) without weakening real corruption detection, without requiring `0.55.x` changes, and without manually truncating WAL files or bypassing the cutover gate.
- **(6156) (Auto-confirmed technical — caller-scoped opt-in):** Scope recycled no-SHM tail acceptance to an explicit opt-in option on `wssqlite.OpenReadOnlySnapshot` (used by `wsmeta/holder_preflight_sql.go` for `EXCLUSIVE` `metadata.sqlite`, passing the known retained journal-size bound as a plain numeric option so `wssqlite` never imports `wsmeta`). Keep the default `OpenReadOnlySnapshot` behavior strict and leave `execjob/hosted_preflight.go` (which mandates paired normal WAL+SHM) untouched. Never fall back from an invalid or mismatched `-shm` to the no-SHM path.
- **(6157) (Auto-confirmed technical — fail-closed recycled-tail witness):** Under the caller-scoped no-SHM recycled-tail mode, accept trailing bytes/frames ONLY when every check below passes:
  1. **Strict committed current prefix:** Validate header, page size, and current-generation frames identically to today (zero page number, rolling checksum, commit page-count bounds, map-entry bound). Transition from current-generation scanning to stale-tail scanning ONLY after at least one valid current commit frame AND zero pending uncommitted current-salt frames. Never apply any suffix page or commit size to the snapshot.
  2. **Affirmative older-generation witness across the entire suffix:** Every full frame after the transition (and any allowed final partial frame header) must satisfy:
     - `age := uint32(headerSalt1 - frameSalt1)` is in `[1, checkpointSeq]` (strictly positive — reject `age == 0` even when `salt2` differs; reject `checkpointSeq == 0`),
     - `age` is non-decreasing across the suffix (multiple generations and skipped ages allowed; returning to a newer or current generation is rejected),
     - Every frame with the same `age` carries the exact same `salt2`,
     - No current-salt frame may appear anywhere after the transition.
  3. **Salt-only corruption guard on the first mismatched full frame:** Because SQLite WAL frame checksums cover only the first 8 frame-header bytes plus the page payload and exclude `salt1`/`salt2`, compute the rolling checksum of the first mismatched full frame as if it continued the current chain. If that checksum still matches the current chain, reject it as suspected salt-only corruption rather than a recycled frame.
  4. **Narrow partial final frame guard:** Remove unconditional rejection of `(walSize - 32) % frameSize != 0` ONLY in the caller-scoped no-SHM mode when `walSize` equals the caller-supplied retained-size bound (e.g. `16 MiB`), at least one valid current commit frame with zero pending frames precedes EOF (with or without intervening complete stale frames), the partial EOF fragment has at least 24 bytes so its full 24-byte frame header is readable, and its `salt1`/`salt2` satisfy the exact same older-generation `age`/`salt2` ordering witness above. Reject truncated current-salt frames, fragments `< 24` bytes, arbitrary unaligned file sizes, and uncommitted current-salt trailing frames.
  5. **Residual ambiguity disclosure:** Without a shared `-shm` index, no reader can cryptographically prove provenance against arbitrary coordinated multi-field corruption; these age/salt2/checksum-mismatch rules are conservative fail-closed witnesses grounded in SQLite's WAL restart/checkpoint writer semantics (`modernc.org/sqlite v1.30.2` / SQLite 3.46.0).
- **(6158) (Auto-confirmed technical — writer untouched & Compatibility Tier T0):** Compatibility Tier is **T0 transparent** within the already-approved `0.56` T3 crossing (`ai-docs/manuals/release-compatibility.md`): `wsmeta/store.go`, `execjob/hosted_store.go`, and `go.mod` are identical between `0.55.13-dev` (`ff79ace4ab55`) and `0.56.0-dev` (`f79352c522`). Leave `wsmeta/store.go` unchanged (aligning `journal_size_limit` in `0.56` cannot fix WALs already written by running `0.55.x` daemons, nor stale full frames). The updated `0.56` reader consumes `0.55.x`-written WAL bytes strictly read-only without mutating any file; old binaries see an unchanged on-disk format and require no backport or operator checkpoint.
- **(6159) (Auto-confirmed technical — test coverage & preserved guards):** Retain strict default `wssqlite` rejection tests (updating or splitting `readonly_wal_test.go`'s copied stale-tail test so strict default remains covered alongside the caller-scoped recycled-tail mode), and add live same-writer `EXCLUSIVE` + `PASSIVE` checkpoint + rewrite regression tests using the pinned `modernc.org/sqlite` driver covering multi-generation stale tails, both `16 MiB` `544`-byte layouts, `wsmeta/holder_preflight_test.go` end-to-end recycled WAL with visible durable blocker, and all negative corruption cases.

### Rejected Alternatives

- **Unconditional SQLite `walIndexRecover`-style stop-at-first-mismatch (`break` on any bad salt/checksum/partial frame):** Rejected because live preflight holds no SQLite read locks; stopping silently on arbitrary corruption, pending uncommitted current frames, or truncated active frames would weaken `da7974b016`'s fail-closed integrity guarantee.
- **Unconditionally ignoring trailing bytes `(size - 32) % frameSize`:** Rejected because truncated live current-salt writes or arbitrary EOF corruption must still fail closed.
- **Changing `wsmeta/store.go` `journal_size_limit` or forcing `TRUNCATE` in `0.55.x` / operator manual WAL deletion:** Rejected because running `0.55.x` installations already hold live `EXCLUSIVE` WALs with stale tails and `16 MiB` retention; `0.56` must safely read them as-is without mutating files or weakening `Ensure` preliminary/locked preflight or `daemon-minor-floor`.
- **Falling back to no-SHM mode when `-shm` is invalid/mismatched:** Rejected; SHM validation for paired WAL callers (`execjob/hosted_preflight.go`) must remain strictly fail-closed.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md` — keep O(1) extra scanner state, existing bounded frame-map cap (`262,144` entries), cancellable context checks, zero file copies, zero locks, and zero writes/sidecar mutations.
  - `ai-docs/manuals/testing.md` — follow unified wait criteria, deterministic synchronous `PRAGMA wal_checkpoint(PASSIVE)` / observed completion in tests (no sleeps), OS/CI static guards, and `-race` verification.
- **Preserved gates:** Do NOT weaken `wsdashboard/ensure.go` preliminary preflight, `wsdashboard/daemon_start.go` locked pre-floor recheck, `wsmeta/holder_preflight_sql.go` pre/post file-stamp and rollback-journal checks, or `execjob/hosted_preflight.go` paired WAL+SHM validation.
- **No package cycle:** `internal/wssqlite` must not import `internal/wsmeta`; pass any retained-size bound (e.g. `16 MiB`) via a caller-supplied option struct/functional option on `OpenReadOnlySnapshot`.

## Prior Art

- Commit `da7974b016` intentionally rejected SHM-less WAL frame salt mismatches to fail closed on ambiguous corruption; this fix carves out a narrow, witness-verified exception specifically for `EXCLUSIVE` recycled WALs while preserving fail-closed rejection of ambiguous or corrupted tails.
- Commit `d96c2394dc` established pure live `EXCLUSIVE` WAL snapshot reads (`wsmeta/holder_preflight_test.go`), which lacked a `PASSIVE`-recycled rewrite and `16 MiB` retention case.
- Search anchors:
  - `OpenReadOnlySnapshot` in `agents-plugin-tool/internal/wssqlite/readonly_wal.go`
  - `VisitHolderRecords` in `agents-plugin-tool/internal/wsmeta/holder_preflight.go#L29-L82` / `visitHolderSQLite` in `agents-plugin-tool/internal/wsmeta/holder_preflight_sql.go#L205-L216` (bounded search of `holder_preflight*.go` finds no `readSQLiteHolderRecords`).
  - `journal_size_limit` / `PASSIVE` in `agents-plugin-tool/internal/wsmeta/store.go`
  - `PreflightHostedExec` in `agents-plugin-tool/internal/execjob/hosted_preflight.go`
  - `preflightHolderCutoverRecords` in `agents-plugin-tool/internal/wsdashboard/holder_cutover_records.go`

- Verified against the pinned module source: `agents-plugin-tool/go.mod#L19` pins `modernc.org/sqlite v1.30.2`; `modernc.org/sqlite@v1.30.2/lib/sqlite_darwin_arm64.go#L2837` declares SQLite 3.46.0. In that module, `#L47219-L47232` increments checkpoint sequence and salt1, `#L48782-L48813` randomizes salt2 and restarts the log, `#L49130-L49144` caps the first recycled commit at max(retained bound, frame end), and `#L47474-L47484` truncates without alignment. `#L46202-L46216` checksums only the first 8 frame-header bytes plus page data. These are module-cache source anchors, not repository files.
- Repository evidence: `agents-plugin-tool/internal/wsmeta/store.go#L53-L54`, `#L155-L168`, `#L1085-L1110`, and `#L1147-L1157` establish the 16 MiB constant, EXCLUSIVE-before-WAL setup, asynchronous PASSIVE checkpoint and explicit TRUNCATE paths. `agents-plugin-tool/internal/wssqlite/readonly_wal.go#L480-L528` rejects remainders before salt inspection; `#L532-L567` preserves checksum/map/commit validation. Arithmetic: `16777216 = 32 + 4072 * 4120 + 544`. `git diff ff79ace4ab55 f79352c522 -- agents-plugin-tool/internal/wsmeta/store.go agents-plugin-tool/internal/execjob/hosted_store.go agents-plugin-tool/go.mod` returned no changes.
- Lead/Owner-supplied live observation (2026-12-20 KST; not locally rerun): `.tests/probe-metadata-wal.sh` reported DB 425,857,024 bytes, WAL 10,267,072 bytes (2,492 exact 4,120-byte frames), page size 4096, checkpoint sequence 419, salt1 0x158fbd4a, salt2 0xde839462, SHM and journal absent; exact leaf error: `VisitHolderRecords failed. wssqlite: WAL is malformed: frame 104 salt mismatch.` This corroborates the live stale-tail failure; the 16 MiB boundary remains separate regression scope.

## Prior Decisions

- 261217-epic-consolidate-adapter-shards-into-core-holder (2026-12-17, Decisions): "Retain complete fail-busy preflight, unchanged readable history" — bearing: constrains
- e2adfc3f98 (2026-12-19, commit): "register one process-lifetime read-only snapshot VFS" — bearing: constrains
- 375036e760 (2026-12-19, commit): "requires strictly forward-only daemon cutover" — bearing: constrains
- 261217-feat-adapter-shard-routing-core-holder-cutover (2026-12-19, commit): "durable floor write and verification" — bearing: constrains
- da7974b016 (2026-12-18, commit): "Without a validated SHM index, any salt mismatch still fails closed" — bearing: constrains
- d96c2394dc (2026-12-18, commit): "reads stay bounded and cancellable and source identity/stamps are verified before and after" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wssqlite/readonly_wal.go; agents-plugin-tool/internal/wsmeta/holder_preflight_sql.go; their existing tests |
| scope.surface | cross-module | exported OpenReadOnlySnapshot is shared by wsmeta and execjob; Phase 1 changes only caller-scoped acceptance |
| scope.new_public_symbol | unknown | option mechanism is confirmed by 6156; exact option name/export visibility is unspecified |
| scope.new_type_contract | yes | OpenReadOnlySnapshot gains an explicit option carrying a numeric retained-size bound |
| scope.test_surface | existing | internal/wssqlite/readonly_wal_test.go; internal/wsmeta/holder_preflight_test.go; existing execjob and wsdashboard regressions |
| complexity.reuse_points | confirmed | OpenReadOnlySnapshot overlay/scanner and wsmeta.JournalSizeLimit already exist |
| complexity.side_effect_risk | moderate | read-only path gates predecessor replacement and durable floor advancement |
| risk.correctness | high | distinguishing valid recycled suffixes from corrupt current frames must remain fail-closed |
| risk.fit | moderate | caller-scoped exception must preserve strict default behavior and paired SHM callers under 6156 |
| risk.test | high | real writer multi-generation and exact 16 MiB boundary fixtures plus corruption matrix are required |
| risk.security_or_contract | high | corruption rejection protects credential-bearing snapshots and irreversible cutover admission |

## Phases

### Phase 1: Support Verified Recycled EXCLUSIVE WAL Tails in Read-Only Snapshot Preflight

Implement the caller-scoped recycled-tail witness in `internal/wssqlite` and wire it from `internal/wsmeta`'s read-only holder preflight while preserving all existing strictness for default callers and `internal/execjob`.

#### Scope

1. **`agents-plugin-tool/internal/wssqlite/readonly_wal.go`:**
   - Extend `OpenReadOnlySnapshot` with a clean backwards-compatible option mechanism (or variadic option / config parameter preserving existing callers without breaking `execjob`) enabling no-SHM recycled `EXCLUSIVE` WAL tail acceptance with an explicit caller-supplied retained-size bound (`uint64`/`int64`, e.g. `16 MiB`).
   - Implement the exact fail-closed witness rules from `(6157)`:
     - Keep all header, DB page-size, SHM, bounded-map, context-cancellation, and pre/post source-stamp validations unchanged.
     - Keep all current-generation frame validation unchanged; require `>= 1` valid committed current frame and `0` pending frames before transitioning to stale-tail scanning.
     - On first mismatched full frame, verify its rolling checksum does NOT match the current chain (rejecting salt-only corruption) and validate `age = uint32(headerSalt1 - frameSalt1) in [1, checkpointSeq]`, non-decreasing `age`, and consistent `salt2` per `age` across all remaining full frames.
     - When `walSize == retainedSizeBound` and trailing bytes `>= 24` exist after either the committed current prefix (0 stale full frames) or verified stale full frames, inspect the 24-byte header of the partial final frame against the exact same `age`/`salt2` ordering witness; reject any other unaligned remainder, `< 24`-byte fragment, or current-salt partial header.
     - Never apply suffix pages or suffix commit sizes to the snapshot; keep `WAL is incomplete: %d trailing frames have no commit record` fail-closed for uncommitted current-salt frames.
2. **`agents-plugin-tool/internal/wsmeta/holder_preflight_sql.go` (and `store.go` constant sharing if helpful):**
   - Pass the opt-in recycled-tail option with `wsmeta`'s `16 MiB` `journal_size_limit` constant when calling `wssqlite.OpenReadOnlySnapshot` for `metadata.sqlite`.
   - Keep `wsmeta/store.go`'s writer behavior and all `holder_preflight_sql.go` stamp/journal/schema/integrity checks unchanged.
3. **Regression & negative tests:**
   - `agents-plugin-tool/internal/wssqlite/readonly_wal_test.go`:
     - Preserve strict default rejection of copied stale-tail WAL without opt-in.
     - Add live same-writer `EXCLUSIVE` WAL + synchronous `PRAGMA wal_checkpoint(PASSIVE)` + rewrite tests using pinned `modernc.org/sqlite`: single-generation stale tail, multi-generation stale tail (including skipped ages), latest committed values win + untouched base pages preserved + DB size accurate, zero fixture file mutation.
     - Add real `16 MiB` `journal_size_limit` retention tests covering BOTH 544-byte layouts: (a) with preceding full stale frames, and (b) 4,072 valid committed current frames followed immediately by only the 544-byte partial frame (including its complete 24-byte header) of old frame 4,073.
     - Add negative tests verifying fail-closed rejection of: salt-only corruption on the first frame after a valid commit (checksum still matches current chain), `age == 0` with different `salt2`, `checkpointSeq == 0`, current salt reappearing after stale tail, non-monotonic (decreasing) age, inconsistent `salt2` for the same age, pending uncommitted current frame before stale tail, first-frame salt mismatch, partial current-salt EOF frame, `< 24`-byte trailing garbage, unaligned WAL size not matching retained bound, invalid/mismatched SHM (no fallback), and concurrent sidecar change.
   - `agents-plugin-tool/internal/wsmeta/holder_preflight_test.go`:
     - Add end-to-end test with a real live `EXCLUSIVE` `wsmeta.Store` that has performed `PASSIVE` checkpoint + rewrite (recycled WAL tail), verifying `VisitHolderRecords` reads the latest cursor/deltas, still detects an active durable blocker, and leaves all fixture files untouched.
   - Verify existing `internal/execjob/hosted_preflight_test.go` and `internal/wsdashboard` (`holder_cutover_records_test.go`, `minor_floor_test.go`) continue passing unchanged.

#### Verification

- Run `go test -race` across `./internal/wssqlite/...`, `./internal/wsmeta/...`, `./internal/execjob/...`, and `./internal/wsdashboard/...` (via `ws/exec.locked` per repo policy).
- Confirm zero changes to `wsmeta/store.go` writer semantics or `execjob/hosted_preflight.go` paired-SHM enforcement.
- After landing on `develop` and review clearance, re-stage `0.56.0-dev` on Home Mac and complete the forward-only `0.55.13-dev -> 0.56.0-dev` cutover cleanly.

### Result (5335343394) - 2026-12-20

Only `wsmeta/holder_preflight_sql.go:216-218` opts into recycled EXCLUSIVE tails through `SnapshotOptions.ExclusiveWALRetainedBytes`. The reader uses the last accepted age and salt2 to validate each remaining header in constant extra space. It reads one extra page to reject salt-only damage on the first mismatched full frame. A partial frame requires the exact configured length and a complete older-generation header. The overlay ends at the last current commit. Without SHM, coordinated corruption of multiple fields could mimic this layout.

T0 within the existing 0.56 boundary. The 0.55.13-dev writer at `wsmeta/store.go:53-54,162-168,1098-1110` is unchanged. The 0.56 reader at `wssqlite/readonly_wal.go:83,321,464-680` leaves the same bytes available on reopen. The strict call at `execjob/hosted_preflight.go:73` and both dashboard cutover gates are unchanged.

- Live PASSIVE tests verified skipped generations, both 16 MiB layouts including 4,072 current frames and only a 544-byte old fragment, committed size, unchanged files, and visible current cursor, delta and durable open turn. Corruption, partial-header, SHM and sidecar changes failed closed.
- Darwin arm64 Go 1.26.2 `go test -race -count=1` passed in wssqlite (59), wsmeta (407), execjob (1,068), and wsdashboard (8,470 with `-timeout 40m`). Counts include subtests. Zero warnings. Five execjob skips covered unavailable commands and a shell-only pipeline. The 29 dashboard skips required newer Python, fixture inputs or opt-in runs. None covered the ticket regressions. The dashboard ran against the final production code at `cf64096745`. Only wssqlite and wsmeta tests changed afterwards.
- `go vet ./internal/wssqlite ./internal/wsmeta`, both test wait and Windows parity guards, formatting and diff checks passed.
- Full independent review of `ec7f63451cbe7d1b531363c384fd65fcaf0c9d24..533534339498c6789b74a3ee027f57cd56f27aeb` returned four clean read-only receipts covering correctness, fit, tests and performance.

Home Mac re-staging and the live forward-only cutover remain post-merge operations for the lead. No live daemon or multiplexer settings changed.
