---
title: "스윕 13 S13-P1/P2 수선: rationale.query 후처리 ctx 데드라인 준수 및 초대형 리포 캐시·워밍업 상한"
related:
  261214-feat-rationale-query-bound-and-sqlite-cache: Phase 2 parent ticket whose settled decisions (3843), (3845), (3846), (3928), and (3931)-(3934) govern this Sweep 13 repair
  261215-bug-testmain-scrub-env-isolation-leak: fixes Sweep 13 flaky suite finding S13-F1 independently
---

# Sweep 13 S13-P1/P2 Repair: Enforce Post-Load ctx Deadlines and Repo History/DB Ceilings in Rationale Cache

## Background

Immediate Review Sweep 13 (`8b823baa0b82136d82e525f73543685d31379f65..b85cf4821642031f6a183ac4f1d93757c15c8fda`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f565b575/review-paths/44a5ddde-01-findings.md`) reviewed Phase 2 of `261214-feat-rationale-query-bound-and-sqlite-cache` and returned `outcome: fix` with one open Important finding (`S13-P1`) and one folded Minor finding (`S13-P2`):

1. **Post-load stages ignore `ctx` deadlines (`S13-P1`, violates `(3843)=a`):**
   - `wsrationale.Query` wraps the caller context with `scanTimeout` (`20s`, `agents-plugin-tool/internal/wsrationale/commits.go:16`) and `ws/do` propagates `RemainingBudget` as a tighter context deadline (`(3843)=a`).
   - However, after `queryScan` obtains commits (`agents-plugin-tool/internal/wsrationale/rationale.go:260-268`), `scanTickets(root)` (`tickets.go:61-87`), `buildRecords(commits, tickets)` (`rationale.go:334-368`), `assemble(records, opts, since, until)` (`rationale.go:389-446`), and `newBM25(records)` / `bm25.score` (`bm25.go:44-96`) neither accept `ctx` nor check `ctx.Err()`.
   - Additionally, `wsrationalecache`'s internal scan loops — `revList` scanner loop (`sync.go:173-182`), `loadAll`/`loadSince` decode loops (`store.go:582,622-627`), and `matchedPaths` id collection (`store.go:644-656`) — do not check `ctx.Err()` periodically.
   - If the 20s internal timeout or a tighter `ws/do` deadline expires during ticket scanning, record construction, or BM25 scoring, work runs to completion and `Query` returns a normal `Result` instead of `context.DeadlineExceeded` / `context.Canceled` with the `(3843)` narrowing hint.
2. **Unbounded history and DB growth on oversized clones (`S13-P1` + `S13-P2`, violates `performance.md`):**
   - `revList` (`wsrationalecache/sync.go:169-189`) runs `git rev-list <head>` without `--max-count`; `Warm` / `lazyBackfill` (`wsrationalecache/backfill.go:202-236`) and `rationaleWarm` (`wsdashboard/rationale_warm.go:80-100`) automatically backfill every clone regardless of commit count or SQLite DB size; and `loadAll` (`wsrationalecache/store.go:569-593`) materializes every reachable row including bodies into RAM in the shared daemon process.
   - Because Phase 2 measured ~2.9s per 20k commits for BM25 `buildRecords`+`assemble`, a clone with ~200k+ commits automatically gets a GB-scale SQLite cache during daemon post-boot warm-up and then overruns the 20s deadline and balloons shared daemon memory on every pathless query.

`devenv` itself (~25k commits, 46.4 MiB cache DB) stays well below the ceiling and remains 100% untruncated per `(3845)=a`.

## Decisions

All decisions below preserve settled parent decisions `(3843)=a`, `(3845)=a`, `(3846)=a`, `(3928)`, and `(3931)-(3934)` and `ai-docs/manuals/performance.md`:

- **Enforce `ctx` deadlines through every post-acquisition stage in `internal/wsrationale` (required by `(3843)=a`):**
  - Keep exported `wsrationale.Query(ctx, opts)` signature unchanged.
  - Thread `ctx context.Context` into internal functions:
    ```go
    func scanTickets(ctx context.Context, root string) ([]rawTicket, error)
    func buildRecords(ctx context.Context, commits []rawCommit, tickets []rawTicket) ([]record, error)
    func assemble(ctx context.Context, records []record, opts Options, since, until string) (Result, error)
    func newBM25(ctx context.Context, records []record) (*bm25, error)
    ```
  - Check `ctx.Err()` at entry and periodically inside loops (`ctxCheckStride = 256` for commit/record/BM25 loops, `64` for ticket file reads in `scanTickets`). Update all callers (`queryScan`, `queryPickaxe`, `querySite`, and tests) to pass `ctx`.
  - When any stage returns `ctx.Err()`, `Query` routes it through `classifyScanError` (`rationale.go:166-192`) so internal 20s timeouts return the actionable `since`/`paths` narrowing guidance and caller cancellation / `ws/do` budget expirations preserve `context.Canceled` / `context.DeadlineExceeded`.
  - Preserve exact BM25 scoring parity (if `newBM25` avoids redundant `docTokens()` work by caching tokens per record during a single `assemble` call, scores and tie-breaking must stay numerically identical).
  - Rejected: checking `ctx.Err()` only once after `assemble` finishes (still burns unbounded CPU past the deadline before returning an error).
- **Add history-count and DB-size ceilings in `internal/wsrationalecache` with clean fallback to Phase 1 bounded Git scan (fixes `S13-P1` + `S13-P2` while preserving `(3845)=a`):**
  - Add exported sentinel error and additive `Options` fields in `agents-plugin-tool/internal/wsrationalecache/manager.go`:
    ```go
    var ErrRepoTooLarge = errors.New("wsrationalecache: repository exceeds cache history or size limit")

    // On Options:
    MaxHistoryCommits int   // default 100_000 when <= 0
    MaxDBBytes        int64 // default 256 << 20 (256 MiB) when <= 0
    ```
  - Default `defaultMaxHistoryCommits = 100_000` (4x `devenv`'s ~25k commits, keeping normal repos 100% untruncated per `(3845)=a`, including existing `TestCachedScanHasNoScanCap` at 20,010 commits) and `defaultMaxDBBytes = 256 << 20` (256 MiB, >5x `devenv`'s 46.4 MiB DB).
  - **`revList` cap and `ctx` checks (`sync.go`):** run `git rev-list --max-count=<maxHistoryCommits+1> <head>` via `StreamGit` and check `ctx.Err()` every 256 lines. If yielded OIDs exceed `maxHistoryCommits`, stop streaming with `wsgit.ErrStopStream` and return `ErrRepoTooLarge`.
  - **DB-size and resident-load guards (`store.go`, `sync.go`, `backfill.go`):**
    - Measure on-disk cache footprint (`db` + `-wal` + `-shm` via `os.Stat`, ignoring `os.ErrNotExist`) before opening/loading and before/between backfill chunks; exceeding `MaxDBBytes` returns `ErrRepoTooLarge`.
    - Inside `store.go` (`loadAll`, `loadSince`, `matchedPaths`), check `ctx.Err()` every 256 iterations and enforce both `maxHistoryCommits` row cap and cumulative loaded payload byte cap (`maxDBBytes`) so an externally populated or bloated DB cannot OOM the shared daemon process (`ok = false`, `ErrRepoTooLarge`).
  - **Foreground fallback & bounded oversized memo (`sync.go`, `pool.go`/`manager.go`):**
    - When `commits()` encounters `ErrRepoTooLarge` (from `revList`, DB-size check, or `store.load`), return `(nil, false, nil)` and do **not** start `lazyBackfill`, so `wsrationale.queryScan` falls back seamlessly to the Phase 1 bounded Git scan (`scanCap = 20000`, reporting `truncated at 20000`, explicitly sanctioned by `(3845)=a`).
    - Memoize oversized `(cloneDir, headOID)` entries in a bounded in-memory map (cap `maxNegativeEntries = 64`, TTL `negativeCacheTTL = 10 * time.Minute`, evicting oldest when full) checked right after `resolveHead`: repeated queries against the same oversized `HEAD` return `(nil, false, nil)` immediately without re-running `rev-list`, while switching to a smaller branch (`headOID` change) invalidates immediately.
  - **Background warm-up skip (`backfill.go`, `wsdashboard/rationale_warm.go`):**
    - `Warm()` and `lazyBackfill()` / `fill()` enforce both `MaxHistoryCommits` and `MaxDBBytes` (aborting cleanly without writing `complete_tips`, releasing leases, recording the oversized memo, and returning `ErrRepoTooLarge`).
    - In `wsdashboard/rationale_warm.go`, handle `errors.Is(err, wsrationalecache.ErrRepoTooLarge)` alongside `ErrLeaseHeld` as an expected informational skip (`"dashboard: rationale warm-up %s: repository exceeds cache limit; skipped\n"`), continuing to remaining clones and still calling `EnableLazyBackfill()` after the loop.
  - Rejected: reintroducing a silent 20,000-commit truncation inside the cached path (contradicts `(3845)=a` for repos like `devenv`); introducing a new cached truncation protocol or MCP response field (unnecessary when `(3845)=a` already sanctions Phase 1 bounded fallback with `truncated` reporting).
- **Compatibility tier: T0 transparent.** No MCP tool schema, argument, `/mcp` hello, wire format, or SQLite `schema_version` change. New `Options` fields and `ErrRepoTooLarge` are purely additive Go symbols inside `internal/wsrationalecache` with conservative defaults.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Layering (`(3928)` / `261208-feat-git-commit-provenance-sqlite-and-trailer`): `internal/wsrationale` stays strictly SQLite-free and `gitbatch`-free.
- `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`): every new or modified test must use condition-based waits / `wstestutil` helpers with zero new `time.Sleep`, raw timers, or non-browser `context.WithTimeout` (for deterministic deadline-expiration tests, use an already-expired/canceled context or injected `Now`/hook/fake clock rather than sleeping). `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`).
- Out of scope: the remaining 13 unrelated non-blocking Minor findings from Sweep 13 (`S13-C1..C4`, `S13-T1`, `S13-T3..T5`, `S13-P3`, `S13-P4`, `S13-FIT2`, `S13-FIT3`) stay recorded as review follow-ups; `S13-F1` is handled separately by `261215-bug-testmain-scrub-env-isolation-leak`.

## Phases

### Phase 1: Propagate ctx Deadlines in wsrationale and Enforce Repo History/DB Ceilings in wsrationalecache & Warm-Up

1. **`internal/wsrationale` deadline enforcement (`rationale.go`, `bm25.go`, `tickets.go`):**
   - Pass `ctx` into `scanTickets`, `buildRecords`, `assemble`, and `newBM25` (updating `queryScan`, `queryPickaxe`, `querySite`, and test call sites), checking `ctx.Err()` at entry and periodically inside loops (`64` files in `scanTickets`, `256` items in commit/record/BM25 loops).
   - Ensure `Query` classifies any returned `ctx.Err()` via `classifyScanError` so expired 20s / `ws/do` deadlines and caller cancellations abort promptly with the `(3843)` error contract.
2. **`internal/wsrationalecache` history/DB ceilings & ctx checks (`manager.go`, `pool.go`, `sync.go`, `store.go`, `backfill.go`):**
   - Export `ErrRepoTooLarge` and add `MaxHistoryCommits` (default `100_000`) and `MaxDBBytes` (default `256 << 20`) to `Options`.
   - Cap `revList` with `--max-count=<maxHistoryCommits+1>` + early `wsgit.ErrStopStream` + periodic `ctx.Err()` checks, returning `ErrRepoTooLarge` when exceeded.
   - Add bounded `(cloneDir, headOID)` oversized memo (`<= 64` entries, 10m TTL) so foreground `commits()` returns `(nil, false, nil)` immediately on repeated queries to an oversized `HEAD` without triggering `lazyBackfill`, while branch switches invalidate cleanly.
   - Enforce `MaxDBBytes` (`.db` + `-wal` + `-shm`) before load and before/between `fill()` chunks, and enforce periodic `ctx.Err()` + row/loaded-byte guards inside `store.go` (`loadAll`, `loadSince`, `matchedPaths`).
3. **`internal/wsdashboard/rationale_warm.go` clean skip:**
   - Recognize `errors.Is(err, wsrationalecache.ErrRepoTooLarge)` as a clean informational skip alongside `ErrLeaseHeld`, continuing to remaining clones and still calling `EnableLazyBackfill()`.
4. **Tests & verification:**
   - Add deterministic unit + `-race` tests (no `time.Sleep`, `TestTestwaitRatchet`-clean):
     - `internal/wsrationale`: canceled/expired `ctx` during `scanTickets`, `buildRecords`, and `assemble`/`newBM25` returns classified `(3843)` error instead of a normal `Result`; BM25 parity on non-canceled queries unchanged.
     - `internal/wsrationalecache`: `MaxHistoryCommits` exceeded stops `revList` early (`ErrRepoTooLarge`), `commits()` falls back to Phase 1 bounded Git scan without spawning `lazyBackfill`, oversized `(dir, headOID)` memo skips repeated `rev-list` and invalidates on `HEAD` change; `MaxDBBytes` exceeded before/during `Warm` and during `load` aborts cleanly without recording `complete_tips` and falls back to Phase 1; canceled `ctx` aborts `loadAll`/`loadSince`/`revList`; existing `TestCachedScanHasNoScanCap` (20,010 commits) continues passing under default `100,000` ceiling.
     - `internal/wsdashboard/rationale_warm_test.go`: per-clone `ErrRepoTooLarge` and `ErrLeaseHeld` failures log and continue to subsequent clones and still call `EnableLazyBackfill()` (also covering `S13-T2`).
   - Run `gofmt -l` on touched files, `go vet ./...`, `GOOS=windows go vet ./...`, `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...`, `go test -race -count=1 ./internal/wsrationale ./internal/wsrationalecache ./internal/wsdashboard`, and `env -u WS_MCP_NAMESPACE go test -race -count=1 -run 'TestRationale' ./internal/mcp`.
