---
title: ws/path.generate 토큰 wsmeta SQLite 단기 TTL 영속화·파일 정체성 재검증 및 세션별 상한 분리
related:
  261121-bug-ws-dogfood-context-routing-gaps: supersedes Decision 1926 RAM-only grant storage
  261127-bug-ws-route-review-path-decision13-alignment: preserves Decision 13 (1704)=a per-key ownership
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 03f046f667f2aa0c
sage-review-completeness-reviewed: 03f046f667f2aa0c
completed: 2026-12-15
---

# Persist ws/path.generate Tokens in wsmeta SQLite with Short TTL, File-Identity Re-verification, and Per-Session Caps

## Background

`ws/path.generate` single-use write grants for cache artifacts (`review-paths`, `report-paths`, `prompt-paths`) currently live only in process-local memory (`processGeneratedWrites` in `agents-plugin-tool/internal/mcp/generated_path_write.go:50-83`). That causes two production failures:

1. **Daemon restart / hot-swap token loss:** Decision 1926 (`generated_path_write.go:80-83`) deliberately kept `processGeneratedWrites` RAM-only. Any daemon hot-swap (`--replace`, dev rebuild, plugin upgrade) or crash/restart clears the map, so active sessions with already-minted `ws/path.generate` paths fail subsequent `ws/path.write` calls with `path was not generated for this session key`.
2. **Broken global 64-entry cap and tombstone eviction:** `maxGeneratedPathGrants = 64` (`generated_path_write.go:76,150-152,181-201`) enforces one global count across all sessions and retains consumed tombstones (`grant.consumed = true` at `generated_path_write.go:216-218`) in the same pool. `evictOldestLocked()` scans all sessions and evicts by `grant.created` regardless of `consumed` or `session_key`, allowing consumed tombstones and high-volume callers in one session to evict live, unconsumed tokens belonging to other sessions.

## Decisions

- **Persist short-TTL `path.generate` grants in `wsmeta` SQLite and split caps (owner `(4176)=a`):**
  Explicitly supersede Decision 1926's RAM-only note (`generated_path_write.go:80-83`) with owner approval.
  - Store `ws/path.generate` single-use write tokens in the existing `wsmeta` SQLite database (`metadata.sqlite`, Type 2 small mutable state per `ai-docs/manuals/performance.md`) with a short TTL (e.g., `24h`, matching `wsstate.GCGrace` in `agents-plugin-tool/internal/wsstate/gc.go:17` while staying well below the `14d` `GCProjTTL` artifact cleanup window), single-use `consumed` state, and persisted OS file-identity metadata (POSIX `(dev, ino)` / Windows `(volume, file index)`).
  - On `ws/path.write` (including after a daemon hot-swap or crash restart), re-verify:
    1. `session_key` equality (preserving Decision 13 `(1704)=a` strict per-key ownership; see `261127-bug-ws-route-review-path-decision13-alignment`),
    2. allowed cache artifact kinds (`review`, `report`, `prompt` under `{review,report,prompt}-paths`; `plan` and `clone` remain excluded),
    3. `Lstat` regular-file / no-symlink check (refusing leaf symlinks and swapped symlinked parent directories via `lstatGeneratedPath` + opened handle identity match), and
    4. OS file-identity match against the persisted token identity (plus live opened handle identity match).
  - Replace the global 64-entry cap (`maxGeneratedPathGrants`) with:
    1. **per-session token caps** with **priority eviction of consumed tombstones** before any unconsumed live token is evicted (so consumed tombstones do not displace live grants and one session's activity never evicts another session's live grants), and
    2. a **separate bounded global open-FD cap on POSIX** (`!windows`, where `holdGeneratedPathGrant = true` in `generated_path_open_other.go:10`), closing excess held `*os.File` descriptors while keeping the durable token valid in `wsmeta` for reopen + OS file-identity verification on `path.write`.
  - **Rejected alternatives:**
    - `(4176)` Option B (shutdown-only 1-shot handoff dump): loses in-flight tokens on daemon crash or `SIGKILL` and adds whole-file shutdown I/O (`performance.md` Rule 2).
    - `(4176)` Option C (RAM-only + cap fix only): fixes cross-session eviction but still drops all minted tokens on daemon hot-swap or restart.
  - Also supersedes commit `e83132777a9b`'s choice to keep consumed tombstones inside the global 64-entry budget; tombstones now live in the per-session budget and are evicted first.

- **(4370) Persistence scope: daemon-hosted servers only; out-of-daemon servers keep a per-session-capped in-memory store (technical, auto-confirmed):**
  Daemon-hosted `mcp.Server` instances (`proxyHost`, `hostedCLI` with `c.host != nil`) persist grants through the daemon's held `wsmeta.Store`. Out-of-daemon servers (`ws-mcp serve --stdio` direct invocation, `hostedCLI{host: nil}` `DirectCall`, standalone `NewServer` tests) use an in-memory implementation of the same `generatedPathTokenStore` interface with identical per-session cap, tombstone-first eviction, TTL check, bounded prune-on-grant, and single-use semantics. The in-memory store is one process-wide instance replacing `processGeneratedWrites` (not one per `mcp.Server`), so it also serves a daemon running without a metadata store (`ErrCutoverUnsupported` legacy fallback at `daemon_start.go:123-130`, or `d.meta = nil` after publication cleanup at `daemon_start.go:548-552`) and keeps today's cross-connection sharing. No new loopback `/meta/*` route is added.
  In-memory over loopback `/meta/*` routes - the reported failure is token loss when the *daemon* process restarts; an out-of-daemon server holds its grants in its own process, which a daemon hot-swap does not touch, so routing it through the daemon would add a daemon-availability dependency and new authenticated routes without fixing any observed failure. Normal launcher invocations (`ws-mcp-launcher.py`) already proxy `mcp`/`cli` into the daemon. `ws-mcp path generate` (`cmd/ws-mcp/hosted_cli.go`) mints no grant and stays unchanged.
  - Rejected: additive `/meta/generated-path/*` loopback routes for out-of-daemon callers (no failure to fix; extra auth surface and `daemonCurlAccessExemptPolicy` classification).

- **(4371) Numeric bounds and TTL pruning trigger (technical, auto-confirmed):**
  - Token TTL `24h` (`generatedPathGrantTTL`), matching `wsstate.GCGrace` and well below the `14d` `GCProjTTL` artifact window, so a live token never outlives its artifact's GC protection.
  - Per-session token cap `64` (`maxGeneratedPathGrantsPerSession`), keeping today's 64-entry budget but scoped per session, so `TestPathGenerateOversizedBatchReturnsAllPathsAndBoundsGrants` keeps its numbers per session.
  - POSIX global held-FD cap `64` (`maxOpenGeneratedPathFDs`), keeping today's worst-case open-descriptor count.
  - TTL pruning runs inside the grant transaction: delete at most `128` expired rows (`generatedPathGrantPruneBatch`) via the `expires_at` index. Prune-on-grant over `Daemon.pruneSessionsTick` / `cacheGCLoop` - self-contained in the store (works for standalone stores and tests, unaffected by `WS_CACHE_GC=off`), and since one grant inserts at most 64 rows while pruning up to 128, expired rows drain faster than they accumulate. Expiry correctness never depends on pruning: consume refuses `expires_at <= now` rows regardless.
  - Rejected: pruning from `Daemon.pruneSessionsTick` (1h) or `cacheGCLoop` (6h, disabled by `WS_CACHE_GC=off`) - adds a daemon hook and leaves standalone stores unpruned.

- **(4372) File-identity encoding: two `INTEGER` columns with `int64(uint64)` bit-cast (technical, auto-confirmed):**
  Store `file_volume` and `file_index` as `INTEGER NOT NULL`, writing `int64(u)` and reading back `uint64(i)`; equality is checked in Go after reading the row.
  Bit-cast `INTEGER` over `TEXT` strings (as `wsmeta/gen_*.go` encode generation tokens) - the identity is two fixed-width numbers compared only for equality, the bit-cast is a lossless bijection, and it avoids `modernc.org/sqlite` rejecting `uint64 > math.MaxInt64` (`wsmeta/import.go`) without string formatting/parsing. Uncertainty: none for correctness; a round-trip test must cover values above `math.MaxInt64`.
  - Rejected: `TEXT` encoding (works, but adds format/parse for no query benefit).

- **Compatibility tier: T0 (transparent) per `ai-docs/manuals/release-compatibility.md`:**
  - The new table and indexes are added to `wsmeta`'s `schema` slice (`agents-plugin-tool/internal/wsmeta/store.go:262-820`) via `CREATE TABLE IF NOT EXISTS` / `CREATE INDEX IF NOT EXISTS`, keeping `wsmeta.SchemaVersion = 1` (`wsmeta/store.go:43`, pinned by `TestDoStateLeavesMetadataUntouched` at `mcp/do_state_test.go:522`).
  - Do **not** add the new table to `keyedTables` (`wsmeta/store.go:824-831`), so legacy reimports never wipe persisted grants.
  - Older schema-1 binaries ignore unknown tables in `metadata.sqlite`, preserve their rows across reads/writes (`wsmeta/store.go:264-265`), and continue treating `path.generate` grants as RAM-only; reopening with the newer binary recovers unconsumed, unexpired tokens whose on-disk targets still match their stored OS file identity.
  - No MCP tool names or argument schemas (`toolsot/11_tickets_review_path.d.ts:432-478`) are changed or removed, and no new loopback `/meta/*` route is added (`(4370)`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- **Implementation Conventions (`AGENTS.md`):** read and satisfy before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/` — ensure no devenv-only text leaks into any tool error/refusal messages),
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`),
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`),
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`),
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`, including `rule.unified-test-wait-criteria` and OS/CI-parity static guards `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
- **Single exclusive `wsmeta.Store` owner:** `wsmeta.Open` opens `metadata.sqlite` with `PRAGMA locking_mode=EXCLUSIVE` (`wsmeta/store.go:18-19,164`), held for the daemon's lifetime by `wsdashboard.Daemon` (`wsdashboard/daemon_start.go:103`). Daemon-hosted `mcp.Server` instances (`cmd/ws-mcp/proxy.go:236`, `cmd/ws-mcp/hosted_cli.go:74-121` when `c.host != nil`, plus catalog-only `cmd/ws-mcp/dashboard_mini.go:53`; `cmd/ws-mcp/dashboard_runner.go:183-193` constructs `mcp.ServerOptions` for allowlist inspection without instantiating `mcp.Server`) must reuse the daemon's held `wsmeta.Store` (`performance.md` Rule 4) via `mcp.ServerOptions` rather than opening a second SQLite handle. Normal `agents-plugin-wsflow/bin/ws-mcp-launcher.py` (`lines 2405-2425,2436-2472,2620-2638`) invocations proxy both `mcp` and `cli` into the daemon; out-of-daemon `ws-mcp` callers occur only on direct binary invocation (`cmd/ws-mcp/main.go:54-56,92-133` `serve --stdio` with `EnsureDaemon` and `main.go:74-89` `hostedCLI{host: nil}` with `DirectCall: true`, plus standalone `NewServer` unit tests), which cannot open `metadata.sqlite` concurrently while a daemon runs; per `(4370)` they never open it and use the in-memory `generatedPathTokenStore` instead.
- **Zero O(N) threshold sweeps (`performance.md` Rule 9):** Never scan all N grants on every `grant`, `write`, or cleanup tick. Use indexed SQLite queries with bounded `LIMIT` clauses for per-session eviction and TTL expiry, and an O(1) tracked open-FD structure for the POSIX FD cap.
- **No-`requireImported` for runtime-only table:** Follow `wsmeta/werk_efforts.go:18-39` rather than legacy-imported tables (`wsmeta/records.go:50-63`) so grant operations do not depend on legacy cutover completion in minimal `wsmeta.Store` tests.
- **Windows path and handle semantics (`generated_path_open_windows.go`):** Keep `holdGeneratedPathGrant = false` on Windows (no held handle between `path.generate` and `path.write` so `MoveFileEx` replace-save continues to work), keep `extendedLengthPath` normalization for `> MAX_PATH` artifacts, and keep `normalizeGeneratedPathKey` slash alignment without resolving `.` / `..`.

## Prior Art

- **Cross-platform OS file identity:**
  - `agents-plugin-tool/internal/wsstate/shared_file.go`, `shared_file_unix.go:18-27` (`syscall.Stat_t` `Dev`/`Ino` -> `FileID{Volume, Index}`), `shared_file_windows.go:68-76` (`windows.GetFileInformationByHandle` `VolumeSerialNumber` + `uint64(FileIndexHigh)<<32 | uint64(FileIndexLow)`).
  - `agents-plugin-tool/internal/wsmeta/gen_darwin.go`, `gen_linux.go`, `gen_unix.go`, `gen_windows.go` (platform file/dir generation tokens).
- **Additive T0 `wsmeta` tables & bounded expiry:**
  - `agents-plugin-tool/internal/wsmeta/werk_efforts.go` (independent Type 2 table without `requireImported`), `bootstrap_dismissal.go`, `session_archive_expiry.go` (indexed keyset/bounded `LIMIT` candidate queries).
- **Daemon-hosted store with standalone fallback:**
  - `agents-plugin-tool/internal/mcp/do_state.go` (shared daemon store via `ServerOptions` with lazy/standalone fallback).

## Prior Decisions

- 615b223240ae (2026-12-13, commit): "Verified path.write does not consume the write token on preflight missing-path rejection (generated_path_write.go:218)." — bearing: constrains
- e83132777a9b (2026-12-09, commit): "Keep consumed path grants as tombstones inside the existing global 64-entry budget rather than add an unbounded history or filesystem probes; descriptors close after the first attempt." — bearing: constrains
- 261210-feat-session-shared-scratchpad-dir (2026-12-10, Decisions): "(3397)=a (confirmed): Keep existing ws/path.generate and ws/path.write completely independent: review/report/prompt use proj/<worktreeKey>/{review,report,prompt}-paths/..." — bearing: constrains
- 261127-bug-ws-route-review-path-decision13-alignment (2026-11-27, Prior Decisions): "(12) Per-key path grants stay; the refusal names the remedy. ... Rejected: letting a descendant write an ancestor-minted path" — bearing: supports
- 261121-bug-ws-dogfood-tool-surprises (2026-11-22, Result): "Write authority: report paths are path.write-eligible like review and prompt, but only for sessions whose profile already carries path.write." — bearing: constrains
- 261121-bug-ws-dogfood-context-routing-gaps (2026-11-21, Decisions): "(1926) Read-only reviewer artifact write: Add the harness-neutral ws MCP tool path.write(path, content). It writes only to a ws-cache path that the same session key previously minted through path.generate" — bearing: constrains
- 2ec394916b73 (2026-12-08, commit): "Keep SQLite SchemaVersion=1 with an additive watermark table so prior schema-1 writers preserve recovery state (T0)." — bearing: supports
- 73434818ee21 (2026-11-22, commit): "locking_mode=EXCLUSIVE precedes journal_mode=WAL so no -shm is created and a successor cannot open while the predecessor holds it... live record/cursor writes commit at synchronous=NORMAL" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsmeta/`, `internal/mcp/`, `internal/wsdashboard/`, `cmd/ws-mcp/` |
| scope.surface | cross-module | `wsmeta.Store` grant/consume/prune API, `mcp.ServerOptions` store wiring from `wsdashboard`/`cmd/ws-mcp` hosts |
| scope.new_public_symbol | yes | `wsmeta.Store` grant/consume/prune methods and `mcp.ServerOptions` token-store option |
| scope.new_type_contract | yes | `generated_path_grants` SQLite table and `generatedPathTokenStore` / `ServerOptions` contract |
| scope.test_surface | existing | `agents-plugin-tool/internal/mcp/generated_path_write_test.go`, `generated_path_open_windows_test.go`, `internal/wsmeta/` |
| complexity.reuse_points | confirmed | `wsmeta/store.go`, `wsmeta/werk_efforts.go`, `wsstate/shared_file*.go`, `mcp/do_state.go` |
| complexity.side_effect_risk | moderate | Replaces RAM-only grant map with `wsmeta` SQLite persistence, POSIX FD cap, and OS file-identity re-verification |
| risk.correctness | high | Atomic one-shot consume under concurrency, per-session eviction order, `uint64` > `MaxInt64` SQLite encoding, and restart recovery |
| risk.fit | moderate | Single-owner `wsmeta` `locking_mode=EXCLUSIVE` wiring across `proxyHost` and `hostedCLI`, plus in-memory fallback for out-of-daemon `ws-mcp` |
| risk.test | high | Restart persistence, concurrent consume races, POSIX FD-cap reopen, TTL pruning, and Windows `GOOS=windows` checks |
| risk.security_or_contract | high | Per-session capability ownership, symlink/parent-swap refusal, and `locking_mode=EXCLUSIVE` safety |

## Phases

### Phase 1: Persist path.generate tokens in wsmeta with TTL, file-identity re-verification, and per-session + FD caps

1. **Additive `wsmeta` table, indexes, and bounded store methods (`internal/wsmeta/`):**
   - Add an additive table (e.g., `generated_path_grants`) in `wsmeta/store.go`'s `schema` slice keeping `SchemaVersion = 1` and excluded from `keyedTables`, keyed by `(session_key, path)` with columns for `kind` (`review`/`report`/`prompt`), OS file-identity fields (`file_volume` and `file_index` `INTEGER NOT NULL`, bit-cast `int64(uint64)` per `(4372)`; `path.generate` refuses a target whose `file_index` (POSIX `ino` / Windows `FileIndex`) is zero, while a zero `file_volume` is accepted, since some Windows volumes report serial `0`), `created_at` (epoch ns/ms), `expires_at`, `consumed` (`0`/`1`), and `consumed_at`.
   - Add covering/composite indexes:
     - `(session_key, consumed, created_at, path)` for O(k log N) per-session priority eviction of consumed tombstones (`consumed DESC, created_at ASC, path ASC LIMIT ?`) before live tokens,
     - `(expires_at, session_key, path)` for O(batch log N) bounded TTL pruning (`LIMIT batch`) without full-table scans (`performance.md` Rule 9).
   - Provide `wsmeta.Store` methods using `s.write(ctx, relaxed, ...)` / `s.read(ctx, ...)`:
     - **Grant upsert + per-session bounded eviction:** inside one transaction, upsert the validated batch (capped to `maxGeneratedPathGrantsPerSession` (`64`, `(4371)`) newest eligible entries if a single legacy batch exceeds it, preserving `TestPathGenerateOversizedBatchReturnsAllPathsAndBoundsGrants` semantics per session), count/evict only `session_key`'s excess rows via the `(session_key, consumed, created_at, path)` index (`consumed = 1` evicted first, oldest `created_at` first), never touching other sessions' rows.
     - **Atomic single-use consume:** inside one transaction, run a conditional `UPDATE` matching `(session_key, path)` where `consumed = 0 AND expires_at > now`, setting `consumed = 1, consumed_at = now` and returning the stored `kind` and OS file-identity metadata (or, when 0 rows updated, querying that single `(session_key, path)` row to distinguish missing/expired -> `"not generated for this session key..."` from already consumed -> `"one-shot path was already consumed..."`). Marking `consumed = 1` atomically on the matching attempt preserves `TestPathWriteFailedMatchingAttemptConsumesToken` and prevents concurrent `path.write` races from double-writing.
     - **Bounded TTL cleanup (`(4371)`):** inside the same grant transaction, delete at most `generatedPathGrantPruneBatch` (`128`) rows with `expires_at <= now` via the `(expires_at, session_key, path)` index; no daemon maintenance hook and no full-table sweep.

2. **Cross-platform OS file-identity capture and re-verification (`internal/mcp/`):**
   - Extract platform helpers in `generated_path_open_other.go` (`!windows`) and `generated_path_open_windows.go` (`windows`):
     - **macOS/Linux (`!windows`):** extract `(uint64(st.Dev), uint64(st.Ino))` from `syscall.Stat_t` on both the `lstatGeneratedPath` `os.FileInfo` and the opened `*os.File`'s `Stat()`, failing closed if `!ok` or `ino == 0` (a zero `dev` is accepted, matching Phase 1.1).
     - **Windows (`windows`):** extract `(uint64(info.VolumeSerialNumber), uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow))` via `syscall.GetFileInformationByHandle` / `windows.GetFileInformationByHandle` on the opened handle (avoiding Go stdlib `os.Lstat`'s lazy/zero file-ID trap before `os.SameFile`), and pair `lstatGeneratedPath` + reopened `openGeneratedPathGrant` + `os.SameFile(pathInfo, fileInfo)` on `path.write`.
   - On `path.generate`: validate `item.Created != nil`, `lstatGeneratedPath`, `IsRegular()`, `openGeneratedPathGrant`, `file.Stat()`, and `os.SameFile` checks *before* committing the `wsmeta` grant or evicting existing grants (`TestPathGenerateRefusedGrantDoesNotEvictExistingGrants`).
   - On `path.write`: atomically claim/consume the token in the store (verifying `session_key` match, allowed `kind` in `{review, report, prompt}`, and `now < expires_at`), then re-verify on disk:
     - `lstatGeneratedPath(path)` succeeds and `pathInfo.Mode().IsRegular()` (refusing leaf symlinks),
     - obtain the target `*os.File` (use the cached held FD if present and still matching, otherwise open via `openGeneratedPathGrant(path)` — covering daemon restarts, FD-cap evictions, and Windows),
     - verify `fileInfo.Mode().IsRegular()`, `os.SameFile(pathInfo, fileInfo)` (catching parent-directory symlink swaps and concurrent unlink/recreate races), and exact OS file-identity match against the persisted `(volume/dev, index/ino)` from `wsmeta`.

3. **Separate bounded global open-FD cap on POSIX and daemon/standalone wiring (`internal/mcp/`, `internal/wsdashboard/`, `cmd/ws-mcp/`):**
   - Decouple the process-local held `*os.File` cache (`!windows` only) from grant authority: maintain an O(1) bounded LRU/ring or queue of held FDs capped at a global FD limit (`maxOpenGeneratedPathFDs = 64`, `(4371)`), closing the oldest cached `*os.File` on overflow without removing or invalidating its persisted `wsmeta` token.
   - Wire `wsmeta.Store` (via a narrow `generatedPathTokenStore` interface on `mcp.ServerOptions`) from `wsdashboard.Daemon` (`daemon_runtime.go:368`) / `proxyHost` (`cmd/ws-mcp/proxy.go:50`) / `hostedCLI` (`cmd/ws-mcp/hosted_cli.go:29`; `miniChatWiring` in `cmd/ws-mcp/dashboard_mini.go:33,53` is catalog-only) so all daemon-hosted connections share the single `wsmeta.Store` and process FD cache; when no store is injected (out-of-daemon `serve --stdio`, `hostedCLI{host: nil}`, standalone `NewServer` tests), fall back to the single process-wide in-memory `generatedPathTokenStore` (replacing `processGeneratedWrites`) with the same per-session cap, tombstone-first eviction, TTL, single-use semantics, and bounded prune-on-grant (e.g. an expiry-ordered queue draining at most `128` expired entries per grant) (`(4370)`); no `/meta/*` route is added.
   - Held-FD cache invalidation: besides LRU overflow, drop and close the cached `*os.File` for a `(session_key, path)` when its token is evicted by the per-session cap, pruned by TTL, re-granted, or consumed; always close after the first `path.write` attempt (per `e83132777a9b`). Retire the global `maxGeneratedPathGrants`, `grantCountLocked`, and cross-session `evictOldestLocked` scan, and replace the Decision 1926 RAM-only comment on `processGeneratedWrites` with one documenting the residual POSIX inode-reuse window after restart or FD-cap eviction (bounded by the 24h TTL and the session's own cache path).

4. **Verification:**
   - Add/update tests in `internal/wsmeta/` and `internal/mcp/generated_path_write_test.go` (plus `generated_path_open_windows_test.go`) covering:
     - persistence across store close/reopen (simulating daemon hot-swap and crash restart) with OS file-identity re-verification passing for unmodified files and refusing renamed/replaced/symlinked targets (build replacement as create-new-then-rename-over so the old inode stays allocated; unlink+recreate can reuse the inode number on ext4/tmpfs),
     - zero `file_index` refused at `path.generate` and zero `file_volume` accepted, on both OS helper paths,
     - TTL expiry refusing expired tokens without full-table O(N) sweeps,
     - concurrent `path.write` calls against the same token allowing at most one write,
     - per-session cap isolation (Session A's 64+ grants or consumed tombstones never evict Session B's live grants) and priority eviction of consumed tombstones before live tokens within a session,
     - POSIX global open-FD cap closing excess held FDs while keeping those tokens writable via reopen + file-identity verification,
     - file-identity `int64(uint64)` round-trip through `wsmeta` for values above `math.MaxInt64` (`(4372)`),
     - bounded prune-on-grant deleting at most `128` expired rows per grant (`(4371)`),
     - the in-memory fallback store (no injected `wsmeta.Store`) enforcing the same per-session cap, tombstone-first eviction, TTL, and single-use semantics (`(4370)`).
   - All new/modified tests comply with `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`).
   - Run targeted tests: `go test -race -count=1 ./internal/wsmeta/...` and `go test -race -count=1 ./internal/mcp/... -run 'TestPathWrite|TestPathGenerate|TestOpenGeneratedPath|TestExtendedLengthPath|TestGeneratedPath|TestDoStateLeavesMetadataUntouched'`, plus Windows cross-compile verification `GOOS=windows go vet ./internal/mcp/... ./internal/wsmeta/... ./internal/wsdashboard/... ./cmd/ws-mcp/...` and `GOOS=windows go test -c ./internal/mcp` / `GOOS=windows go build ./...`.

### Result (03b89d2ebe) - 2026-12-15

Landed on `impl/develop/urban-gory-plod` (`a3adf2a114..03b89d2ebe`):

- **wsmeta store (`internal/wsmeta/generated_path_store.go`):** additive `generated_path_grants` table with `SchemaVersion = 1` and outside `keyedTables`. It has the `(session_key, consumed, created_at, path)` and `(expires_at, session_key, path)` indexes. One grant transaction upserts the batch, evicts only that session's excess rows (consumed tombstones first, oldest first) and prunes expired rows. Expired cap victims and the TTL prune share a single 128-row expiry budget. Consume is an atomic conditional `UPDATE` that tells missing/expired apart from already consumed. File identity round-trips as bit-cast `int64(uint64)`.
- **In-memory fallback (`internal/mcp/generated_path_memory.go`):** the process-wide `generatedPathTokenStore` used when no wsmeta store is injected. It keeps the same per-session cap, tombstone-first eviction, TTL, single-use semantics and shared 128-entry expiry budget, all under one mutex.
- **File identity (`generated_path_open_{other,windows}.go`):** POSIX takes `(dev, ino)` from `Stat_t`. Windows takes `(volume serial, file index)` from `GetFileInformationByHandle` through a validator that is tested on its own. A zero index is refused and a zero volume is accepted. `path.generate` validates every target before it commits or evicts anything.
- **path.write binding (`generated_path_write.go`, I-1):** the immediate parent is pinned with a no-follow directory handle (`openGeneratedPathParent`), which must be `SameFile` with the validated lstat. Leaf lookup and reopen go only through that handle (`generatedPathMatchesAt` / `openGeneratedPathAt`). Just before truncating, write re-checks that the parent pathname is still exactly the pinned directory (`Mode().Type() == ModeDir`, so Windows junctions are also refused) and that the leaf still matches the grant's identity. This holds in both held-FD and reopened modes.
- **FD cache and wiring:** the POSIX held-FD cache is a separate bounded cache (64 entries) that is dropped on eviction, prune, re-grant or consume. The daemon, `proxyHost` and `hostedCLI` share the daemon's `wsmeta.Store`. The global `maxGeneratedPathGrants` scan was removed.

Verification (at `03b89d2ebe`):
- `go test -race -count=1 ./internal/mcp/... -run 'TestPathWrite|TestPathGenerate|TestOpenGeneratedPath|TestExtendedLengthPath|TestGeneratedPath|TestDoStateLeavesMetadataUntouched'`: ok
- `TestGeneratedPathDurableSwapAfterParentPinRefused` (parent symlink and leaf replace × held/restart, using the `afterParentPinned` barrier): 4/4 PASS with no skips on darwin
- `go test -race -count=1 ./internal/wsmeta/`: ok (88s)
- `TestTestwaitRatchet`, `TestWindowsTestStaticGuards` (`./internal/wstestutil`): PASS
- `GOOS=windows go vet ./internal/mcp/... ./internal/wsmeta/... ./internal/wsdashboard/... ./cmd/ws-mcp/...`: ok. `GOOS=windows go test -c ./internal/mcp`: ok. `GOOS=windows go build ./...`: ok
- native `go vet ./internal/mcp/ ./internal/wsmeta/` and `go build ./...`: ok
- Lead delta reviews: performance `b51888c3` CLEAN. Lite `67a9be71` left only I-1 open; it is now fixed, and the second delta lite review `e4d66f88` at `03b89d2ebe` is CLEAN.

Decisions:
- Write re-checks the parent binding before mutating rather than refusing at leaf access, because a swap after pinning still leaves the authorized inode reachable through the handle. That re-check is the barrier tests' refusal point.
- `generatedPathFileID` on write receives the descriptor's own `fileInfo` for both arguments, because the leaf name is already bound to `grant.ID` through the pinned parent.
- Residual: a window between the final re-check and `Truncate` is inherent. Intermediate ancestors above the immediate parent are resolved by pathname, which matches the ticket's immediate-parent scope.
